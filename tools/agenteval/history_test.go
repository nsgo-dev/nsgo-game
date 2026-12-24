package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReportMetadataIncludesSHAHashesMCPToolsAndAgentVersion(t *testing.T) {
	root := testRepoRoot(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fixedTime := time.Date(2026, 12, 1, 4, 0, 0, 0, time.UTC)
	report, err := RunSuite(ctx, RunOptions{
		RepoRoot:         root,
		TasksDir:         filepath.Join(root, "tools", "agenteval", "tasks"),
		Mode:             ModeReference,
		TaskFilter:       []string{"add-menu"},
		MinScoreOverride: 100,
		Timeout:          2 * time.Minute,
		Now:              func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("RunSuite(reference): %v", err)
	}
	if report.Timestamp != "2026-12-01T04:00:00Z" {
		t.Fatalf("Timestamp = %q, want 2026-12-01T04:00:00Z", report.Timestamp)
	}
	if len(report.CommitSHA) < 40 {
		t.Fatalf("CommitSHA = %q, want full git commit SHA", report.CommitSHA)
	}
	if len(report.ContextHash) != 64 {
		t.Fatalf("ContextHash = %q, want 64-char sha256 hex", report.ContextHash)
	}
	if len(report.MCPToolsHash) != 64 {
		t.Fatalf("MCPToolsHash = %q, want 64-char sha256 hex", report.MCPToolsHash)
	}
	runtimeTools := report.MCPTools["nsgo-game"]
	editorTools := report.MCPTools["nsgo-game-editor"]
	if !slices.Contains(runtimeTools, "game_scenes_list") || !slices.Contains(runtimeTools, "game_input_pointer") {
		t.Fatalf("nsgo-game MCP tools missing expected runtime tools: %v", runtimeTools)
	}
	if !slices.Contains(editorTools, "scene_edit") || !slices.Contains(editorTools, "game_check") {
		t.Fatalf("nsgo-game-editor MCP tools missing expected editor tools: %v", editorTools)
	}

	// Skipped reports also record provenance so skipped runs in history carry commit SHA and hashes.
	skipped, err := RunSuite(ctx, RunOptions{
		RepoRoot:           root,
		TasksDir:           filepath.Join(root, "tools", "agenteval", "tasks"),
		Mode:               ModeAgent,
		SkipIfUnconfigured: true,
		Getenv:             mapGetenv(map[string]string{"AGENT_EVAL_AGENT_VERSION": "custom-cli/2.1"}),
		Now:                func() time.Time { return fixedTime },
	})
	if err != nil {
		t.Fatalf("RunSuite(skipped): %v", err)
	}
	if !skipped.Skipped || skipped.CommitSHA == "" || len(skipped.ContextHash) != 64 || len(skipped.MCPToolsHash) != 64 {
		t.Fatalf("skipped report missing metadata: %+v", skipped)
	}
	if skipped.AgentVersion != "custom-cli/2.1" {
		t.Fatalf("skipped AgentVersion = %q, want custom-cli/2.1", skipped.AgentVersion)
	}
}

func TestContextHashAndMCPToolsHashDeterminism(t *testing.T) {
	dir := t.TempDir()
	stagedDoc := filepath.Join(dir, "guide", "mcp.md")
	unrelatedDoc := filepath.Join(dir, "guide", "unrelated.md")
	skillFile := filepath.Join(dir, "skills", "nsgo-game", "SKILL.md")
	for _, f := range []string{stagedDoc, unrelatedDoc, skillFile} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(stagedDoc, []byte("mcp doc v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unrelatedDoc, []byte("unrelated v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skillFile, []byte("skill v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tasks := []*Task{{ID: "t1", ContextDocs: []string{"guide/mcp.md"}}}
	h1 := computeContextHash(dir, tasks)
	h2 := computeContextHash(dir, tasks)
	if len(h1) != 64 || h1 != h2 {
		t.Fatalf("computeContextHash not deterministic: %q vs %q", h1, h2)
	}

	// Editing an unstaged file must not change the staged context hash.
	if err := os.WriteFile(unrelatedDoc, []byte("unrelated v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if h3 := computeContextHash(dir, tasks); h3 != h1 {
		t.Fatalf("unstaged file changed context hash: %q vs %q", h3, h1)
	}

	// Editing a staged doc or skill file must change the hash.
	if err := os.WriteFile(stagedDoc, []byte("mcp doc v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h4 := computeContextHash(dir, tasks)
	if h4 == h1 {
		t.Fatal("editing staged doc did not change context hash")
	}

	if err := os.WriteFile(skillFile, []byte("skill v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if h5 := computeContextHash(dir, tasks); h5 == h4 {
		t.Fatal("editing skill file did not change context hash")
	}

	// MCP tool list hash is order-independent and sensitive to tool additions.
	m1 := hashMCPTools(map[string][]string{"b": {"z", "a"}, "a": {"x", "y"}})
	m2 := hashMCPTools(map[string][]string{"a": {"y", "x"}, "b": {"a", "z"}})
	m3 := hashMCPTools(map[string][]string{"a": {"y", "x", "w"}, "b": {"a", "z"}})
	if len(m1) != 64 || m1 != m2 || m1 == m3 {
		t.Fatalf("hashMCPTools mismatch: m1=%q m2=%q m3=%q", m1, m2, m3)
	}
}

func TestCheckPassRateDropRollingMedianAndCommits(t *testing.T) {
	// Create a real temporary git repo with two commits to verify commit-range listing.
	repoDir := t.TempDir()
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repoDir}, args...)...)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "baseline commit")
	baseSHA := runGit("rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "docs: tweak mcp reference")
	midSHA := runGit("rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "feat(mcp): adjust scene tool schema")
	headSHA := runGit("rev-parse", "HEAD")

	makeRun := func(mode, model, sha string, passRate float64, buildsPassed bool) SuiteReport {
		return SuiteReport{
			Version:      CurrentTaskVersion,
			Mode:         mode,
			Model:        model,
			CommitSHA:    sha,
			ContextHash:  "ctx-old",
			MCPToolsHash: "mcp-old",
			Tasks: []TaskReport{{
				ID:        "add-menu",
				PassRate:  passRate,
				MeanScore: passRate * 100,
				Criteria:  []CriterionResult{{Name: "builds_cleanly", Passed: buildsPassed}},
			}},
		}
	}

	history := []SuiteReport{
		makeRun(ModeAgent, "model-a", "000000000001", 1.0, true),
		makeRun(ModeAgent, "model-a", "000000000002", 0.67, true),
		makeRun(ModeAgent, "model-a", "000000000003", 1.0, true),
		// Noise from another model and a skipped run must be ignored.
		makeRun(ModeAgent, "model-b", "000000000004", 0.0, false),
		{Version: CurrentTaskVersion, Mode: ModeAgent, Model: "model-a", Skipped: true, Passed: true},
		makeRun(ModeAgent, "model-a", baseSHA, 1.0, true),
	}

	dropped := makeRun(ModeAgent, "model-a", headSHA, 0.33, false)
	dropped.ContextHash = "ctx-new"
	dropped.MCPToolsHash = "mcp-new"

	alert := CheckPassRateDrop(dropped, history, DropCheckOptions{
		Window:   7,
		Margin:   0.20,
		MinRuns:  3,
		Repo:     "nsgo-dev/nsgo-game",
		RepoRoot: repoDir,
		RunURL:   "https://github.com/nsgo-dev/nsgo-game/actions/runs/999",
	})
	if !alert.Dropped {
		t.Fatalf("expected drop alert, got %+v", alert)
	}
	if len(alert.Tasks) != 1 || alert.Tasks[0].TaskID != "add-menu" {
		t.Fatalf("unexpected dropped tasks: %+v", alert.Tasks)
	}
	if alert.Tasks[0].MedianPassRate != 1.0 || !(math.Abs(alert.Tasks[0].Drop-0.67) <= 1e-9) || alert.Tasks[0].BaselineRuns != 4 {
		t.Fatalf("unexpected drop stats: %+v", alert.Tasks[0])
	}
	if len(alert.ChangedCriteria) != 1 || alert.ChangedCriteria[0].Criterion != "builds_cleanly" {
		t.Fatalf("unexpected changed criteria: %+v", alert.ChangedCriteria)
	}
	wantCompare := "https://github.com/nsgo-dev/nsgo-game/compare/" + baseSHA + "..." + headSHA
	if alert.CompareURL != wantCompare {
		t.Fatalf("CompareURL = %q, want %q", alert.CompareURL, wantCompare)
	}
	if len(alert.Commits) != 2 || alert.Commits[0].SHA != headSHA || alert.Commits[1].SHA != midSHA {
		t.Fatalf("Commits = %+v, want [%s, %s]", alert.Commits, headSHA, midSHA)
	}

	md := alert.RenderMarkdown()
	for _, want := range []string{
		TrackerMarker,
		"`add-menu`",
		wantCompare,
		"feat(mcp): adjust scene tool schema",
		"docs: tweak mcp reference",
		"Staged docs/skill hash changed",
		"MCP tool list hash changed",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("alert markdown missing %q:\n%s", want, md)
		}
	}

	// Small drop within margin must not alert.
	smallDrop := makeRun(ModeAgent, "model-a", headSHA, 0.85, true)
	if a := CheckPassRateDrop(smallDrop, history, DropCheckOptions{Window: 7, Margin: 0.20, MinRuns: 3}); a.Dropped {
		t.Fatalf("small drop should not trigger alert: %+v", a)
	}

	// Skipped run must never alert.
	if a := CheckPassRateDrop(SuiteReport{Mode: ModeAgent, Model: "model-a", Skipped: true}, history, DropCheckOptions{MinRuns: 1}); a.Dropped {
		t.Fatalf("skipped run triggered alert: %+v", a)
	}

	// Insufficient prior runs must not alert.
	if a := CheckPassRateDrop(dropped, history[:2], DropCheckOptions{Window: 7, Margin: 0.20, MinRuns: 3}); a.Dropped {
		t.Fatalf("insufficient baseline runs triggered alert: %+v", a)
	}
}

func TestAppendHistoryRenderREADMEAndCLISubcommands(t *testing.T) {
	dir := t.TempDir()
	histPath := filepath.Join(dir, "history.jsonl")
	readmePath := filepath.Join(dir, "README.md")
	rep1Path := filepath.Join(dir, "rep1.json")
	rep2Path := filepath.Join(dir, "rep2.json")
	rep3Path := filepath.Join(dir, "rep3.json")
	alertJSON := filepath.Join(dir, "alert.json")
	alertMD := filepath.Join(dir, "alert.md")

	rep1 := SuiteReport{
		Version:      CurrentTaskVersion,
		Timestamp:    "2026-11-29T04:00:00Z",
		Mode:         ModeAgent,
		Provider:     ProviderAnthropic,
		Model:        "claude-test",
		AgentVersion: "builtin/go1.27",
		CommitSHA:    "1111111111111111111111111111111111111111",
		ContextHash:  strings.Repeat("a", 64),
		MCPToolsHash: strings.Repeat("b", 64),
		PassedTasks:  1,
		TotalTasks:   1,
		AverageScore: 100,
		Passed:       true,
		Tasks: []TaskReport{{
			ID:          "add-menu",
			Score:       100,
			MaxScore:    100,
			MinScore:    80,
			Passed:      true,
			Trials:      3,
			PassRate:    1.0,
			MeanScore:   100,
			AgentOutput: "very verbose output that should be stripped from history.jsonl",
		}},
	}
	rep2 := SuiteReport{
		Version:      CurrentTaskVersion,
		Timestamp:    "2026-11-30T04:00:00Z",
		Mode:         ModeAgent,
		Model:        "claude-test",
		CommitSHA:    "2222222222222222222222222222222222222222",
		Skipped:      true,
		SkipReason:   "coding agent is not configured",
		Passed:       true,
		Tasks:        []TaskReport{},
		ContextHash:  strings.Repeat("a", 64),
		MCPToolsHash: strings.Repeat("b", 64),
	}
	rep3 := rep1
	rep3.Timestamp = "2026-12-01T04:00:00Z"
	rep3.CommitSHA = "3333333333333333333333333333333333333333"
	rep3.PassedTasks = 0
	rep3.AverageScore = 50
	rep3.Passed = false
	rep3.Tasks = []TaskReport{{
		ID:        "add-menu",
		Score:     50,
		MaxScore:  100,
		MinScore:  80,
		Passed:    false,
		Trials:    3,
		PassRate:  0.33,
		MeanScore: 50,
	}}

	for _, pair := range []struct {
		p string
		r SuiteReport
	}{{rep1Path, rep1}, {rep2Path, rep2}, {rep3Path, rep3}} {
		if err := pair.r.WriteJSON(pair.p); err != nil {
			t.Fatal(err)
		}
	}

	if err := runCLI([]string{"history", "append", "-history", histPath, "-report", rep1Path, "-readme", readmePath}); err != nil {
		t.Fatalf("history append rep1: %v", err)
	}
	if err := runCLI([]string{"history", "append", "-history", histPath, "-report", rep2Path, "-readme", readmePath}); err != nil {
		t.Fatalf("history append rep2: %v", err)
	}
	// Check drop before appending rep3 (with min-runs=1 to verify CLI wiring).
	if err := runCLI([]string{
		"history", "check-drop",
		"-history", histPath,
		"-report", rep3Path,
		"-min-runs", "1",
		"-margin", "0.20",
		"-repo", "nsgo-dev/nsgo-game",
		"-out", alertJSON,
		"-markdown-out", alertMD,
	}); err != nil {
		t.Fatalf("history check-drop: %v", err)
	}

	rawAlert, err := os.ReadFile(alertJSON)
	if err != nil {
		t.Fatal(err)
	}
	var parsedAlert DropAlert
	if err := json.Unmarshal(rawAlert, &parsedAlert); err != nil {
		t.Fatal(err)
	}
	if !parsedAlert.Dropped || len(parsedAlert.Tasks) != 1 || parsedAlert.Tasks[0].TaskID != "add-menu" {
		t.Fatalf("unexpected CLI drop alert: %+v", parsedAlert)
	}
	if _, err := os.Stat(alertMD); err != nil {
		t.Fatalf("expected alert markdown file: %v", err)
	}

	if err := runCLI([]string{"history", "append", "-history", histPath, "-report", rep3Path, "-readme", readmePath}); err != nil {
		t.Fatalf("history append rep3: %v", err)
	}

	rawHist, err := os.ReadFile(histPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawHist), "very verbose output") {
		t.Fatalf("CompactForHistory failed to strip agent_output from history.jsonl")
	}

	readme1, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"# Agent Eval History",
		"## Per-Task Trends",
		"`agent / claude-test` (2 runs)",
		"100% → 33%",
		"| `2026-11-30T04:00:00Z` | `222222222222` | `agent` | `claude-test` | SKIPPED |",
	} {
		if !strings.Contains(string(readme1), want) {
			t.Errorf("history README missing %q:\n%s", want, readme1)
		}
	}

	// Render again via render-readme and assert byte-for-byte determinism.
	readme2Path := filepath.Join(dir, "README2.md")
	if err := runCLI([]string{"history", "render-readme", "-history", histPath, "-out", readme2Path}); err != nil {
		t.Fatalf("history render-readme: %v", err)
	}
	readme2, err := os.ReadFile(readme2Path)
	if err != nil {
		t.Fatal(err)
	}
	if string(readme1) != string(readme2) {
		t.Fatalf("RenderHistoryREADME is not deterministic")
	}
}

func TestScrubSecretsPatterns(t *testing.T) {
	in := strings.Join([]string{
		"key1=sk-ant-api03-abcdefghijklmnop1234",
		"key2=sk-proj-abcdefghijklmnopqrstuvwxyz1234",
		"gh=ghp_1234567890abcdefghij1234567890",
		"pat=github_pat_1234567890abcdefghij1234567890",
		"Authorization: Bearer supersecrettokenvalue123",
		"x-api-key: my-header-key-999",
		"custom=MY_CUSTOM_SECRET_VALUE",
		"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQEF\n-----END PRIVATE KEY-----",
	}, "\n")

	got := scrubSecrets(in, []string{"MY_CUSTOM_SECRET_VALUE"})
	for _, forbidden := range []string{
		"sk-ant-api03",
		"sk-proj-abcdef",
		"ghp_123456",
		"github_pat_123456",
		"supersecrettokenvalue123",
		"my-header-key-999",
		"MY_CUSTOM_SECRET_VALUE",
		"MIIEvQIBADANBgkqhkiG9w0BAQEF",
	} {
		if strings.Contains(got, forbidden) {
			t.Errorf("scrubSecrets leaked %q in:\n%s", forbidden, got)
		}
	}
	if !strings.Contains(got, "Bearer [REDACTED]") || !strings.Contains(got, "x-api-key: [REDACTED]") {
		t.Errorf("scrubSecrets did not preserve header prefix with [REDACTED]:\n%s", got)
	}
}

func TestFailingTranscriptCapturesToolCallsAndScrubsSecrets(t *testing.T) {
	root := testRepoRoot(t)
	turn := 0
	const testAPIKey = "sk-ant-api03-verysecretapikey987654321"
	const leakedToken = "ghp_secretleakedtoken1234567890abcdef"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		turn++
		w.Header().Set("Content-Type", "application/json")
		if turn == 1 {
			resp := map[string]any{
				"id":          "msg_1",
				"stop_reason": "tool_use",
				"usage":       map[string]any{"input_tokens": 10, "output_tokens": 20},
				"content": []map[string]any{
					{"type": "text", "text": "Checking workspace with token " + leakedToken},
					{
						"type":  "tool_use",
						"id":    "call_1",
						"name":  "run_command",
						"input": map[string]any{"command": "echo stdout-" + testAPIKey + " && echo Bearer topsecretjwtvalue999"},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		resp := map[string]any{
			"id":          "msg_2",
			"stop_reason": "end_turn",
			"usage":       map[string]any{"input_tokens": 15, "output_tokens": 10},
			"content": []map[string]any{
				{"type": "text", "text": "Done without editing starter"},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	report, err := RunSuite(ctx, RunOptions{
		RepoRoot: root,
		TasksDir: filepath.Join(root, "tools", "agenteval", "tasks"),
		Mode:     ModeAgent,
		Agent: AgentConfig{
			Provider:     ProviderAnthropic,
			Model:        "claude-test",
			BaseURL:      srv.URL,
			APIKey:       testAPIKey,
			MaxTurns:     5,
			RetryBackoff: -1,
		},
		Getenv:           mapGetenv(map[string]string{"ANTHROPIC_API_KEY": testAPIKey}),
		TaskFilter:       []string{"add-menu"},
		MinScoreOverride: 100,
		Timeout:          2 * time.Minute,
		AgentTimeout:     1 * time.Minute,
	})
	if err != nil {
		t.Fatalf("RunSuite: %v", err)
	}
	if report.Passed {
		t.Fatal("expected untouched starter to fail grading")
	}

	transcriptsDir := filepath.Join(t.TempDir(), "transcripts")
	written, err := report.WriteFailingTranscripts(transcriptsDir)
	if err != nil {
		t.Fatalf("WriteFailingTranscripts: %v", err)
	}
	if len(written) != 1 {
		t.Fatalf("written transcripts = %v, want 1", written)
	}
	raw, err := os.ReadFile(written[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, secret := range []string{testAPIKey, leakedToken, "topsecretjwtvalue999"} {
		if strings.Contains(text, secret) {
			t.Fatalf("failing transcript leaked secret %q:\n%s", secret, text)
		}
	}
	var tr Transcript
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatalf("unmarshal transcript: %v", err)
	}
	if tr.TaskID != "add-menu" || tr.Trial != 1 || tr.Passed {
		t.Fatalf("unexpected transcript header: %+v", tr)
	}
	var sawCall, sawResult bool
	for _, e := range tr.Entries {
		if e.Kind == "tool_call" && e.ToolName == "run_command" && strings.Contains(e.Arguments, "[REDACTED]") {
			sawCall = true
		}
		if e.Kind == "tool_result" && e.ToolName == "run_command" && strings.Contains(e.Result, "[REDACTED]") {
			sawResult = true
		}
	}
	if !sawCall || !sawResult {
		t.Fatalf("expected scrubbed tool_call and tool_result in transcript entries: %+v", tr.Entries)
	}
}

func TestWriteFailingTranscriptsRejectsTraversalTaskIDs(t *testing.T) {
	dir := t.TempDir()
	for _, badID := range []string{"", "../escape", "sub/dir", `sub\dir`, "..", "bad id"} {
		rep := SuiteReport{
			Tasks: []TaskReport{{
				ID:                badID,
				failingTranscript: &Transcript{TaskID: badID, Trial: 1, Mode: ModeAgent},
			}},
		}
		if _, err := rep.WriteFailingTranscripts(dir); err == nil {
			t.Errorf("WriteFailingTranscripts accepted unsafe task ID %q, want error", badID)
		}
	}
}

func TestHistoryEdgeCasesAppendNoTrailingNewlineAndBadSHAsAndNaNMargin(t *testing.T) {
	dir := t.TempDir()
	histPath := filepath.Join(dir, "history.jsonl")

	// Existing history without trailing newline must not concatenate lines on append.
	first, err := json.Marshal(SuiteReport{Version: CurrentTaskVersion, Mode: ModeAgent, Model: "m1", CommitSHA: "aaaa1111aaaa"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(histPath, first, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := AppendHistory(histPath, SuiteReport{Version: CurrentTaskVersion, Mode: ModeAgent, Model: "m1", CommitSHA: "bbbb2222bbbb"}); err != nil {
		t.Fatalf("AppendHistory: %v", err)
	}
	loaded, err := LoadReports(histPath)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("LoadReports after append without trailing newline = (%d, %v), want 2", len(loaded), err)
	}

	// Non-hex / option-like commit SHAs must not build compare URLs or invoke git log with flags.
	baseline := []SuiteReport{
		{Mode: ModeAgent, Model: "m1", CommitSHA: "--upload-pack=evil", Tasks: []TaskReport{{ID: "add-menu", PassRate: 1.0}}},
		{Mode: ModeAgent, Model: "m1", CommitSHA: "--upload-pack=evil", Tasks: []TaskReport{{ID: "add-menu", PassRate: 1.0}}},
		{Mode: ModeAgent, Model: "m1", CommitSHA: "--upload-pack=evil", Tasks: []TaskReport{{ID: "add-menu", PassRate: 1.0}}},
	}
	curr := SuiteReport{Mode: ModeAgent, Model: "m1", CommitSHA: "deadbeef1234", Tasks: []TaskReport{{ID: "add-menu", PassRate: 0.0}}}
	alert := CheckPassRateDrop(curr, baseline, DropCheckOptions{
		Margin:   math.NaN(),
		Repo:     "nsgo-dev/nsgo-game",
		RepoRoot: testRepoRoot(t),
	})
	if !alert.Dropped {
		t.Fatalf("expected drop alert with NaN margin falling back to default: %+v", alert)
	}
	if alert.Margin != DefaultDropMargin {
		t.Fatalf("alert.Margin = %v, want DefaultDropMargin (%v)", alert.Margin, DefaultDropMargin)
	}
	if alert.CompareURL != "" || len(alert.Commits) != 0 {
		t.Fatalf("expected non-hex SHA to be ignored for CompareURL/Commits, got %+v", alert)
	}

	// Basic auth header is scrubbed while ordinary prose containing "basic" is untouched.
	scrubbed := scrubSecrets("Authorization: Basic dXNlcjpzZWNyZXQ= and basic configuration", nil)
	if strings.Contains(scrubbed, "dXNlcjpzZWNyZXQ=") {
		t.Fatalf("Authorization Basic token leaked: %q", scrubbed)
	}
	if !strings.Contains(scrubbed, "Authorization: Basic [REDACTED]") || !strings.Contains(scrubbed, "basic configuration") {
		t.Fatalf("unexpected Basic scrubbing result: %q", scrubbed)
	}
}

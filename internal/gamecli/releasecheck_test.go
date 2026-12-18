package gamecli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"go.yaml.in/yaml/v3"
)

func TestMCPReleaseSelftestWritesStrictDeterministicReport(t *testing.T) {
	mcpEndpoints(t)
	dir := writeMCPFixture(t)
	out := filepath.Join(t.TempDir(), "release-check.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mcp", "selftest", "-project", dir, "-output", out}, a); code != 0 {
		t.Fatalf("selftest exit %d (stdout %s, stderr %s)", code, stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var got releaseCheckReport
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if got.Version != releaseCheckVersion || !got.Passed || len(got.Checks) == 0 {
		t.Fatalf("report = %+v", got)
	}
	encoded, err := yaml.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, encoded) {
		t.Fatalf("report is not deterministic:\n%s\nencoded:\n%s", data, encoded)
	}
	if _, err := decodeReleaseCheckReport([]byte("version: 1\nunknown: true\n")); err == nil {
		t.Fatal("unknown report field decoded successfully")
	}
	for _, name := range []string{"release-check-mcp.txt", "release-check-game-check.txt"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(out), name)); !os.IsNotExist(err) {
			t.Fatalf("success must leave no %s, stat err = %v", name, err)
		}
	}
}

func TestMCPReleaseSelftestFailsAndReportsMissingTool(t *testing.T) {
	saved := documentedMCPTools
	documentedMCPTools = append(slices.Clone(saved), "release_selftest_missing_tool")
	t.Cleanup(func() { documentedMCPTools = saved })
	dir := writeMCPFixture(t)
	out := filepath.Join(t.TempDir(), "release-check.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mcp", "selftest", "-project", dir, "-output", out}, a); code == 0 {
		t.Fatalf("selftest passed with a missing documented tool (stdout %s, stderr %s)", stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("a failed selftest wrote no report: %v", err)
	}
	got, err := decodeReleaseCheckReport(data)
	if err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if got.Passed {
		t.Fatalf("report passed with a missing documented tool:\n%s", data)
	}
	i := slices.IndexFunc(got.Checks, func(c releaseCheck) bool { return c.Name == "documented-tools" })
	if i < 0 || got.Checks[i].Status != "fail" || !strings.Contains(got.Checks[i].Error, "release_selftest_missing_tool") {
		t.Fatalf("documented-tools check = %+v, want a failure naming the missing tool\n%s", got.Checks, data)
	}
	transcript, err := os.ReadFile(filepath.Join(filepath.Dir(out), "release-check-mcp.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"method":"tools/list"`, `"name":"game_check"`, `No problems.`} {
		if !bytes.Contains(transcript, []byte(want)) {
			t.Errorf("MCP transcript lacks %q", want)
		}
	}
	checkOutput, err := os.ReadFile(filepath.Join(filepath.Dir(out), "release-check-game-check.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(checkOutput, []byte("1 scene")) || !bytes.Contains(checkOutput, []byte("game check exit status: 0")) {
		t.Errorf("expected the CLI's check summary and exit status, got %q", checkOutput)
	}
}

func TestMCPReleaseSelftestRejectsBrokenSceneRoundTrip(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "broken-undo"}, nil)
	const before = "- id: original"
	scene := before
	schema := map[string]any{"type": "object"}
	server.AddTool(&mcp.Tool{Name: editormcp.ToolSceneEdit, InputSchema: schema}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		scene += "\n- id: __release_selftest__"
		return &mcp.CallToolResult{}, nil
	})
	server.AddTool(&mcp.Tool{Name: editormcp.ToolSceneRead, InputSchema: schema}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: scene}}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "release-selftest"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	// The editor reports an added object, but this undo leaves it in the scene.
	err = checkSelftestSceneEdit(client, before, func() {})
	if err == nil || !strings.Contains(err.Error(), "undo did not restore scene_read output") {
		t.Fatalf("broken scene edit round trip returned %v", err)
	}
}

func TestMCPReleaseSelftestWritesReportWhenProjectRootFails(t *testing.T) {
	out := filepath.Join(t.TempDir(), "release-check.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mcp", "selftest", "-project", filepath.Join(t.TempDir(), "missing"), "-output", out}, a); code == 0 {
		t.Fatalf("selftest passed for a missing project (stdout %s, stderr %s)", stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("a missing project wrote no report: %v", err)
	}
	report, err := decodeReleaseCheckReport(data)
	if err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if report.Passed || len(report.Checks) != 1 || report.Checks[0].Name != "project" || report.Checks[0].Status != "fail" {
		t.Fatalf("report = %+v, want one failed project check", report)
	}
}

func TestMCPReleaseSelftestWritesReportWhenEndpointTempDirectoryFails(t *testing.T) {
	dir := writeMCPFixture(t)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", blocked)
	t.Setenv("TMP", blocked)
	t.Setenv("TEMP", blocked)
	out := filepath.Join(t.TempDir(), "release-check.yaml")
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"mcp", "selftest", "-project", dir, "-output", out}, a); code == 0 {
		t.Fatalf("selftest passed when its endpoint temp directory was unavailable (stdout %s, stderr %s)", stdout, stderr)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("an endpoint setup failure wrote no report: %v", err)
	}
	report, err := decodeReleaseCheckReport(data)
	if err != nil {
		t.Fatalf("decode report: %v\n%s", err, data)
	}
	if report.Passed || len(report.Checks) != 1 || report.Checks[0].Name != "endpoint" || report.Checks[0].Status != "fail" {
		t.Fatalf("report = %+v, want one failed endpoint check", report)
	}
}

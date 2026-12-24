package editor_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const agentSpendSettingsYAML = `version: 1
language: system
appearance: system
agent:
  weeklySpendLimitUSD: 2.5
  requestSpendLimitUSD: 0.25
  toolCallLimit: 24
  usage:
    weekStart: "2026-11-23"
    inputTokens: 100
    cachedInputTokens: 25
    outputTokens: 40
    estimatedCostUSD: 1.25
`

func TestAgentSpendSettingsRoundTrip(t *testing.T) {
	s, err := editor.ParseEditorSettings([]byte(agentSpendSettingsYAML))
	if err != nil {
		t.Fatal(err)
	}
	a := s.Agent
	if a == nil || a.WeeklySpendLimitUSD == nil || *a.WeeklySpendLimitUSD != 2.5 || a.RequestSpendLimitUSD == nil || *a.RequestSpendLimitUSD != 0.25 || a.ToolCallLimit == nil || *a.ToolCallLimit != 24 {
		t.Fatalf("caps = %+v", a)
	}
	if u := a.Usage; u == nil || u.InputTokens != 100 || u.CachedInputTokens != 25 || u.OutputTokens != 40 || u.EstimatedCostUSD != 1.25 {
		t.Fatalf("usage = %+v", a.Usage)
	}
	out, err := editor.EncodeEditorSettings(s)
	if err != nil {
		t.Fatal(err)
	}
	again, err := editor.ParseEditorSettings(out)
	if err != nil {
		t.Fatal(err)
	}
	out2, err := editor.EncodeEditorSettings(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("round trip changed output:\n%s\n---\n%s", out, out2)
	}
	for _, field := range []string{"weeklySpendLimitUSD: 2.5", "requestSpendLimitUSD: 0.25", "toolCallLimit: 24", "inputTokens: 100", "cachedInputTokens: 25", "outputTokens: 40", "estimatedCostUSD: 1.25"} {
		if !bytes.Contains(out, []byte(field)) {
			t.Fatalf("encoded settings miss %q:\n%s", field, out)
		}
	}
}

func TestAgentSpendCapAloneSurvivesEncode(t *testing.T) {
	s, err := editor.ParseEditorSettings([]byte("version: 1\nlanguage: system\nappearance: system\nagent:\n  toolCallLimit: 8\n"))
	if err != nil {
		t.Fatal(err)
	}
	out, err := editor.EncodeEditorSettings(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("toolCallLimit: 8")) {
		t.Fatalf("encoded settings dropped toolCallLimit:\n%s", out)
	}
}

func TestAgentSpendSettingsRejectInvalidValues(t *testing.T) {
	for _, tc := range []struct{ yaml, field string }{
		{"  weeklySpendLimitUSD: -1\n", "agent.weeklySpendLimitUSD"},
		{"  weeklySpendLimitUSD: .nan\n", "agent.weeklySpendLimitUSD"},
		{"  requestSpendLimitUSD: .inf\n", "agent.requestSpendLimitUSD"},
		{"  toolCallLimit: -2\n", "agent.toolCallLimit"},
		{"  usage:\n    outputTokens: -5\n", "agent.usage.outputTokens"},
		{"  usage:\n    estimatedCostUSD: -0.5\n", "agent.usage.estimatedCostUSD"},
	} {
		_, err := editor.ParseEditorSettings([]byte("version: 1\nlanguage: system\nappearance: system\nagent:\n" + tc.yaml))
		if err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("%q: err = %v, want mention of %s", tc.yaml, err, tc.field)
		}
	}
}

func TestRecordAgentSpendWeeklyCapAndRollover(t *testing.T) {
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC) // Thursday
	ed.Now = func() time.Time { return now }
	s, err := editor.ParseEditorSettings([]byte("version: 1\nlanguage: system\nappearance: system\nagent:\n  weeklySpendLimitUSD: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.ApplySettings(*s); err != nil {
		t.Fatal(err)
	}

	ed.RecordAgentRequest(3)
	ed.RecordAgentSpend(10, 4, 6, 0.75)
	if got := ed.AgentUsage(); got.WeeklyRequests != 3 || got.InputTokens != 10 || got.CachedInputTokens != 4 || got.OutputTokens != 6 || got.EstimatedCostUSD != 0.75 {
		t.Fatalf("usage = %+v", got)
	}
	if ed.AgentSpendCapReached() {
		t.Fatal("cap reached at $0.75 of $1")
	}
	ed.RecordAgentSpend(-1, -1, -1, -1)
	if got := ed.AgentUsage(); got.InputTokens != 10 || got.EstimatedCostUSD != 0.75 {
		t.Fatalf("negative usage was recorded: %+v", got)
	}
	ed.RecordAgentSpend(0, 0, 0, 0.25)
	if !ed.AgentSpendCapReached() {
		t.Fatal("cap not reached at $1 of $1")
	}

	now = now.AddDate(0, 0, 7)
	if got := ed.AgentUsage(); got.WeeklyRequests != 0 || got.InputTokens != 0 || got.CachedInputTokens != 0 || got.OutputTokens != 0 || got.EstimatedCostUSD != 0 {
		t.Fatalf("usage after the weekly reset = %+v", got)
	}
	if ed.AgentSpendCapReached() {
		t.Fatal("cap still reached after the weekly reset")
	}
	ed.RecordAgentRequest(1)
	if got := ed.AgentUsage(); got.WeeklyRequests != 1 || got.EstimatedCostUSD != 0 || got.InputTokens != 0 {
		t.Fatalf("a request in the new week kept last week's spend: %+v", got)
	}
}

func TestAgentSpendInvalidCostAndDisabledCap(t *testing.T) {
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.RecordAgentSpend(10, 5, 4, 0.5)
	ed.RecordAgentSpend(1, 1, 1, 0.25)
	if got := ed.AgentUsage(); got.InputTokens != 11 || got.CachedInputTokens != 6 || got.OutputTokens != 5 || got.EstimatedCostUSD != 0.75 {
		t.Fatalf("usage=%+v", got)
	}
	ed.RecordAgentSpend(99, 99, 99, math.NaN())
	if got := ed.AgentUsage(); got.InputTokens != 110 || got.CachedInputTokens != 105 || got.OutputTokens != 104 || got.EstimatedCostUSD != 0.75 {
		t.Fatalf("a NaN cost changed the cost total or dropped the tokens: %+v", got)
	}
	if ed.AgentSpendCapReached() {
		t.Fatal("disabled weekly cap reported reached")
	}
}

type spendTestToolExecutor struct {
	specs []editor.AgentToolSpec
	calls atomic.Int32
}

func (f *spendTestToolExecutor) ListTools(context.Context) ([]editor.AgentToolSpec, error) {
	return slices.Clone(f.specs), nil
}

func (f *spendTestToolExecutor) CallTool(_ context.Context, name string, _ json.RawMessage) (editor.AgentToolCallResult, error) {
	f.calls.Add(1)
	return editor.AgentToolCallResult{Text: "ok:" + name}, nil
}

// #1746 Acceptance: usage totals across a multi-iteration built-in run, including cached tokens,
// request payload cache_control markers, and tool schema trimming by enabled set and task kind.
func TestBuiltInMultiIterationUsageCachedTokensAndCacheMarkers(t *testing.T) {
	var (
		mu       sync.Mutex
		payloads []map[string]any
		callNum  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		mu.Lock()
		callNum++
		n := callNum
		payloads = append(payloads, body)
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_1",
				"model":       editor.DefaultBuiltInFastModel,
				"stop_reason": "tool_use",
				"content": []map[string]any{
					{"type": "tool_use", "id": "tu_1", "name": "scene_read", "input": map[string]any{}},
				},
				"usage": map[string]int{
					"input_tokens":                1000,
					"cache_creation_input_tokens": 500,
					"cache_read_input_tokens":     0,
					"output_tokens":               200,
				},
			})
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_2",
				"model":       editor.DefaultBuiltInFastModel,
				"stop_reason": "tool_use",
				"content": []map[string]any{
					{"type": "tool_use", "id": "tu_2", "name": "scene_edit", "input": map[string]any{}},
				},
				"usage": map[string]int{
					"input_tokens":            200,
					"cache_read_input_tokens": 1500,
					"output_tokens":           150,
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_3",
				"model":       editor.DefaultBuiltInFastModel,
				"stop_reason": "end_turn",
				"content": []map[string]any{
					{"type": "text", "text": "Updated the slime speed."},
				},
				"usage": map[string]int{
					"input_tokens":            100,
					"cache_read_input_tokens": 2000,
					"output_tokens":           50,
				},
			})
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.Now = func() time.Time { return now }
	ed.SettingsPath = filepath.Join(dir, "editor.yaml")
	ed.UsagePath = filepath.Join(dir, "usage.yaml")
	ed.BuiltInAgentEndpoint = srv.URL
	ed.BuiltInHTTPClient = srv.Client()
	ed.AgentSecretStore = editor.NewMemorySecretStore(map[string]string{
		editor.AgentAPIKeySecretAccount: "sk-ant-cache-test",
	})
	ed.OpenConnectDialogForMode(editor.AgentModeAPIKey)
	ed.CompleteConnectDialog()

	// Disable selection_get to verify enabled-set filtering, and include unrelated built-in tools
	// (release_notes_draft, tile_paint) plus a custom plugin tool to verify task-kind trimming.
	if err := ed.SetMCPToolEnabled("selection_get", false); err != nil {
		t.Fatal(err)
	}
	exec := &spendTestToolExecutor{
		specs: []editor.AgentToolSpec{
			{Name: "release_notes_draft", Description: "release notes"},
			{Name: "tile_paint", Description: "paint tiles"},
			{Name: "selection_get", Description: "disabled tool"},
			{Name: "scene_edit", Description: "edit scene"},
			{Name: "scene_read", Description: "read scene"},
			{Name: "custom_plugin_tool", Description: "custom tool"},
		},
	}
	ed.AgentTools = exec

	// Override price for DefaultBuiltInFastModel in usage.yaml to verify custom price table calculation.
	// $2/MTok input, $0.20/MTok cached input, $10/MTok output.
	if err := ed.SetModelPrice(editor.DefaultBuiltInFastModel, editor.ModelPrice{
		InputPerMTok:       2.0,
		CachedInputPerMTok: 0.2,
		OutputPerMTok:      10.0,
	}); err != nil {
		t.Fatal(err)
	}

	// Route ask_in_place to Anthropic API · fast and submit a multi-iteration request.
	if err := ed.SetAgentTaskRoute(string(editor.AgentTaskAskInPlace), "Anthropic API · fast"); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 800))
	var submitErr error
	app.Post(func() {
		submitErr = ed.SubmitAgentTaskPrompt(editor.AgentTaskAskInPlace, "Make the slime faster")
	})
	app.Settle()
	if submitErr != nil {
		t.Fatalf("SubmitAgentTaskPrompt: %v", submitErr)
	}

	app.WaitUntil(5*time.Second, func() bool {
		turn, ok := ed.LatestAgentTurn()
		return ok && turn.Done
	})

	var (
		turn   editor.AgentTurn
		ok     bool
		weekly editor.AgentUsageStats
		tu     editor.UsageTotals
	)
	app.Post(func() {
		turn, ok = ed.LatestAgentTurn()
		weekly = ed.AgentUsage()
		tu = ed.ThreadUsage(turn.ThreadID)
	})
	app.Settle()
	if !ok || !turn.Done {
		t.Fatalf("turn did not finish: %+v", turn)
	}
	if turn.Error != "" {
		t.Fatalf("unexpected turn error: %s", turn.Error)
	}

	// 1. Verify request payloads carry cache_control markers on system prompt and last tool,
	//    and that tools were trimmed to enabled set + AgentTaskAskInPlace + custom tools.
	mu.Lock()
	reqs := slices.Clone(payloads)
	mu.Unlock()
	if len(reqs) != 3 {
		t.Fatalf("got %d model HTTP calls, want 3", len(reqs))
	}
	for i, body := range reqs {
		sysBlocks, ok := body["system"].([]any)
		if !ok || len(sysBlocks) == 0 {
			t.Fatalf("call %d: system = %#v, want non-empty block array", i+1, body["system"])
		}
		sysCC, _ := sysBlocks[0].(map[string]any)["cache_control"].(map[string]any)
		if sysCC["type"] != "ephemeral" {
			t.Fatalf("call %d: system cache_control = %#v, want ephemeral", i+1, sysCC)
		}
		toolsRaw, ok := body["tools"].([]any)
		if !ok || len(toolsRaw) == 0 {
			t.Fatalf("call %d: tools = %#v, want non-empty tool list", i+1, body["tools"])
		}
		var names []string
		for _, raw := range toolsRaw {
			m := raw.(map[string]any)
			names = append(names, m["name"].(string))
		}
		wantNames := []string{"custom_plugin_tool", "scene_edit", "scene_read"}
		if !slices.Equal(names, wantNames) {
			t.Fatalf("call %d: trimmed tools = %v, want %v", i+1, names, wantNames)
		}
		lastTool := toolsRaw[len(toolsRaw)-1].(map[string]any)
		toolCC, _ := lastTool["cache_control"].(map[string]any)
		if toolCC["type"] != "ephemeral" {
			t.Fatalf("call %d: last tool cache_control = %#v, want ephemeral", i+1, toolCC)
		}
	}

	// 2. Verify summed token totals across all 3 iterations:
	//    Uncached input = (1000+500) + 200 + 100 = 1800
	//    Cached input   = 0 + 1500 + 2000        = 3500
	//    Output         = 200 + 150 + 50         = 400
	//    Cost           = (1800*2 + 3500*0.2 + 400*10) / 1e6 = (3600 + 700 + 4000)/1e6 = 0.0083
	const wantIn, wantCached, wantOut = 1800, 3500, 400
	const wantCost = 0.0083
	if turn.InputTokens != wantIn || turn.CachedInputTokens != wantCached || turn.OutputTokens != wantOut {
		t.Fatalf("turn tokens = (%d, %d, %d), want (%d, %d, %d)",
			turn.InputTokens, turn.CachedInputTokens, turn.OutputTokens, wantIn, wantCached, wantOut)
	}
	if !(math.Abs(turn.EstimatedCostUSD-wantCost) <= 1e-6) {
		t.Fatalf("turn EstimatedCostUSD = %v, want %v", turn.EstimatedCostUSD, wantCost)
	}

	if weekly.WeeklyRequests != 1 || weekly.InputTokens != wantIn || weekly.CachedInputTokens != wantCached || weekly.OutputTokens != wantOut {
		t.Fatalf("weekly usage = %+v", weekly)
	}
	if !(math.Abs(weekly.EstimatedCostUSD-wantCost) <= 1e-6) {
		t.Fatalf("weekly EstimatedCostUSD = %v, want %v", weekly.EstimatedCostUSD, wantCost)
	}

	// 3. Verify usage.yaml persisted per-turn, per-thread, and weekly totals and reloads cleanly.
	loaded, err := editor.LoadUsageFile(ed.UsagePath)
	if err != nil {
		t.Fatalf("LoadUsageFile: %v", err)
	}
	if loaded.Week == nil || loaded.Week.InputTokens != wantIn || loaded.Week.CachedInputTokens != wantCached || loaded.Week.OutputTokens != wantOut {
		t.Fatalf("usage.yaml week = %+v", loaded.Week)
	}
	if len(loaded.Turns) != 1 || loaded.Turns[0].ID != turn.ID || loaded.Turns[0].CachedInputTokens != wantCached {
		t.Fatalf("usage.yaml turns = %+v", loaded.Turns)
	}
	if tu.InputTokens != wantIn || tu.CachedInputTokens != wantCached || tu.OutputTokens != wantOut {
		t.Fatalf("ThreadUsage(%q) = %+v", turn.ThreadID, tu)
	}
}

func TestBuiltInPerRequestToolCallAndSpendCaps(t *testing.T) {
	t.Run("tool-call ceiling stops multi-tool loop", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_loop",
				"model":       editor.DefaultBuiltInModel,
				"stop_reason": "tool_use",
				"content": []map[string]any{
					{"type": "tool_use", "id": "tu_a", "name": "scene_read", "input": map[string]any{}},
					{"type": "tool_use", "id": "tu_b", "name": "scene_read", "input": map[string]any{}},
				},
				"usage": map[string]int{"input_tokens": 100, "output_tokens": 20},
			})
		}))
		defer srv.Close()

		ed, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		ed.BuiltInAgentEndpoint = srv.URL
		ed.BuiltInHTTPClient = srv.Client()
		ed.AgentSecretStore = editor.NewMemorySecretStore(map[string]string{
			editor.AgentAPIKeySecretAccount: "sk-ant-cap",
		})
		ed.OpenConnectDialogForMode(editor.AgentModeAPIKey)
		ed.CompleteConnectDialog()
		exec := &spendTestToolExecutor{specs: []editor.AgentToolSpec{{Name: "scene_read"}}}
		ed.AgentTools = exec
		if err := ed.SetToolCallLimit(1); err != nil {
			t.Fatal(err)
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1200, 800))
		var submitErr error
		app.Post(func() {
			submitErr = ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "Read scene repeatedly")
		})
		app.Settle()
		if submitErr != nil {
			t.Fatal(submitErr)
		}
		app.WaitUntil(5*time.Second, func() bool {
			turn, ok := ed.LatestAgentTurn()
			return ok && turn.Done
		})
		var turn editor.AgentTurn
		app.Post(func() { turn, _ = ed.LatestAgentTurn() })
		app.Settle()
		if !strings.Contains(turn.Error, "tool-call limit") {
			t.Fatalf("turn.Error = %q, want mention of tool-call limit", turn.Error)
		}
		if exec.calls.Load() != 1 {
			t.Fatalf("tool calls executed = %d, want 1", exec.calls.Load())
		}
	})

	t.Run("per-request spend cap stops between iterations and weekly spend cap queues next request", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "msg_spend",
				"model":       editor.DefaultBuiltInModel,
				"stop_reason": "tool_use",
				"content": []map[string]any{
					{"type": "tool_use", "id": "tu_1", "name": "scene_read", "input": map[string]any{}},
				},
				// 100k input tokens at $3/MTok = $0.30, exceeding both $0.25 request cap and $0.20 weekly cap.
				"usage": map[string]int{"input_tokens": 100000, "output_tokens": 1000},
			})
		}))
		defer srv.Close()

		ed, err := editor.New(nil, testResolver())
		if err != nil {
			t.Fatal(err)
		}
		ed.BuiltInAgentEndpoint = srv.URL
		ed.BuiltInHTTPClient = srv.Client()
		ed.AgentSecretStore = editor.NewMemorySecretStore(map[string]string{
			editor.AgentAPIKeySecretAccount: "sk-ant-spend-cap",
		})
		ed.OpenConnectDialogForMode(editor.AgentModeAPIKey)
		ed.CompleteConnectDialog()
		ed.AgentTools = &spendTestToolExecutor{specs: []editor.AgentToolSpec{{Name: "scene_read"}}}
		if err := ed.SetRequestSpendLimitUSD(0.25); err != nil {
			t.Fatal(err)
		}
		if err := ed.SetWeeklySpendLimitUSD(0.20); err != nil {
			t.Fatal(err)
		}
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return editor.EditorView(cx, ed)
		}, nsgotest.Size(1200, 800))
		var submitErr error
		app.Post(func() {
			submitErr = ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "Expensive prompt")
		})
		app.Settle()
		if submitErr != nil {
			t.Fatal(submitErr)
		}
		app.WaitUntil(5*time.Second, func() bool {
			turn, ok := ed.LatestAgentTurn()
			return ok && turn.Done
		})
		var (
			turn         editor.AgentTurn
			spendReached bool
			capReached   bool
			queued       []editor.AgentQueuedRequest
			sendErr      error
		)
		app.Post(func() {
			turn, _ = ed.LatestAgentTurn()
			spendReached = ed.AgentSpendCapReached()
			capReached = ed.AgentCapReached()
			submitErr = ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "Queued prompt")
			queued = ed.AgentQueuedRequests()
			if len(queued) > 0 {
				sendErr = ed.SendQueuedAgentRequest(queued[0].ID)
			}
		})
		app.Settle()
		if !strings.Contains(turn.Error, "per-request agent spend cap") {
			t.Fatalf("turn.Error = %q, want mention of per-request spend cap", turn.Error)
		}
		if calls.Load() != 1 {
			t.Fatalf("HTTP calls = %d, want 1", calls.Load())
		}
		if !spendReached || !capReached {
			t.Fatalf("expected weekly spend cap reached (usage=%+v)", ed.AgentUsage())
		}
		if submitErr != nil {
			t.Fatalf("SubmitAgentTaskPrompt at cap: %v", submitErr)
		}
		if len(queued) != 1 || queued[0].CapReason != "weekly_spend" {
			t.Fatalf("queued = %+v, want 1 weekly_spend item", queued)
		}
		if !errors.Is(sendErr, editor.ErrAgentSpendCapReached) {
			t.Fatalf("SendQueuedAgentRequest at cap err = %v, want ErrAgentSpendCapReached", sendErr)
		}
	})
}

func TestParseClaudeAndCodexCachedTokensAndTotalCostUSD(t *testing.T) {
	claudeLine := `{"type":"result","result":"Done","total_cost_usd":0.0425,"usage":{"input_tokens":400,"cache_creation_input_tokens":100,"cache_read_input_tokens":2400,"output_tokens":180}}`
	evs, ok := editor.ParseClaudeStreamLine([]byte(claudeLine))
	if !ok || len(evs) != 2 || evs[0].Kind != editor.AgentEventUsage {
		t.Fatalf("claude result = %+v (ok=%v)", evs, ok)
	}
	if evs[0].InputTokens != 500 || evs[0].CachedInputTokens != 2400 || evs[0].OutputTokens != 180 || !(math.Abs(evs[0].CostUSD-0.0425) <= 1e-6) {
		t.Fatalf("claude usage event = %+v", evs[0])
	}

	codexLine := `{"type":"turn.completed","total_cost_usd":0.015,"usage":{"input_tokens":1500,"cached_input_tokens":900,"output_tokens":120}}`
	evs, ok = editor.ParseCodexStreamLine([]byte(codexLine))
	if !ok || len(evs) != 2 || evs[0].Kind != editor.AgentEventUsage {
		t.Fatalf("codex result = %+v (ok=%v)", evs, ok)
	}
	if evs[0].InputTokens != 600 || evs[0].CachedInputTokens != 900 || evs[0].OutputTokens != 120 || !(math.Abs(evs[0].CostUSD-0.015) <= 1e-6) {
		t.Fatalf("codex usage event = %+v", evs[0])
	}
}

// #1746 Acceptance: an automation at the cap is queued and recorded, not run,
// and allowed automation runs count against weekly limits, spend, and daily caps.
func TestAutomationCountsAgainstLimitsAndQueuesAtCap(t *testing.T) {
	dir := t.TempDir()
	sceneDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	levelPath := filepath.Join(sceneDir, "level_01.scene.yaml")
	if err := os.WriteFile(levelPath, []byte("version: 1\nname: Level 01\nlayers:\n  - name: world\n    space: world\n    order: 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "Dungeon Run",
		ID:         "dev.nsgo.dungeonrun",
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 640, Height: 360},
		Autoload: &project.Autoload{
			Scenes:    []project.Entry{{Name: "level_01", Path: "scenes/level_01.scene.yaml"}},
			MainScene: "level_01",
		},
	}
	pdata, err := project.Encode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.FileName), pdata, 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)
	ed.Now = func() time.Time { return now }
	ed.SettingsPath = filepath.Join(t.TempDir(), "editor.yaml")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	var runnerCalls atomic.Int32
	var seenMaxBudget atomic.Uint64
	ed.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
		runnerCalls.Add(1)
		seenMaxBudget.Store(math.Float64bits(req.MaxBudgetUSD))
		emit(editor.AgentEvent{
			Kind:              editor.AgentEventUsage,
			InputTokens:       500,
			CachedInputTokens: 1200,
			OutputTokens:      100,
			CostUSD:           0.05,
			Model:             editor.DefaultBuiltInModel,
		})
		emit(editor.AgentEvent{Kind: editor.AgentEventDone, Text: "Checked level."})
		return nil
	})
	if err := ed.SetRequestSpendLimitUSD(0.4); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetAutomationDailyRunLimit(1); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetWeeklyRequestLimit(10); err != nil {
		t.Fatal(err)
	}

	// First save runs level-check, counts against WeeklyRequests, passes MaxBudgetUSD, and records per-automation spend.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 800))
	app.Post(func() { ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml") })
	app.Settle()
	app.WaitUntil(5*time.Second, func() bool {
		return ed.AutomationRunningCount() == 0 && ed.AgentUsage().EstimatedCostUSD > 0
	})
	if runnerCalls.Load() != 1 {
		t.Fatalf("runnerCalls = %d, want 1", runnerCalls.Load())
	}
	if got := math.Float64frombits(seenMaxBudget.Load()); !(math.Abs(got-0.4) <= 1e-6) {
		t.Fatalf("automation MaxBudgetUSD = %v, want 0.4", got)
	}
	if got := ed.AgentUsage(); got.WeeklyRequests != 1 || got.CachedInputTokens != 1200 || !(math.Abs(got.EstimatedCostUSD-0.05) <= 1e-6) {
		t.Fatalf("weekly usage after automation = %+v", got)
	}
	autoUsage := ed.AutomationUsage("level-check")
	if autoUsage.Requests != 1 || autoUsage.TodayRuns != 1 || autoUsage.CachedInputTokens != 1200 || !(math.Abs(autoUsage.EstimatedCostUSD-0.05) <= 1e-6) {
		t.Fatalf("AutomationUsage(level-check) = %+v", autoUsage)
	}

	// Second save hits per-automation daily run cap (1/day): queued and recorded, NOT run.
	var (
		queued  []editor.AgentQueuedRequest
		sendErr error
	)
	app.Post(func() {
		ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml")
		queued = ed.AgentQueuedRequests()
		if len(queued) > 0 {
			sendErr = ed.SendQueuedAgentRequest(queued[0].ID)
		}
	})
	app.Settle()
	if runnerCalls.Load() != 1 {
		t.Fatalf("automation ran past daily cap: runnerCalls=%d", runnerCalls.Load())
	}
	if len(queued) != 1 || queued[0].AutomationID != "level-check" || queued[0].CapReason != "automation_daily" {
		t.Fatalf("queued = %+v, want 1 automation_daily queued item", queued)
	}
	if got := ed.AutomationUsage("level-check").QueuedByCap; got != 1 {
		t.Fatalf("QueuedByCap = %d, want 1", got)
	}
	if !errors.Is(sendErr, editor.ErrAutomationDailyLimitReached) {
		t.Fatalf("SendQueuedAgentRequest at daily cap = %v, want ErrAutomationDailyLimitReached", sendErr)
	}

	// Raising daily cap allows dispatching the queued automation; then hitting weekly spend cap queues the next one.
	app.Post(func() {
		if err := ed.SetAutomationDailyRunLimit(5); err != nil {
			t.Errorf("SetAutomationDailyRunLimit: %v", err)
		}
		sendErr = ed.SendQueuedAgentRequest(queued[0].ID)
	})
	app.Settle()
	if sendErr != nil {
		t.Fatalf("SendQueuedAgentRequest after raising daily cap: %v", sendErr)
	}
	app.WaitUntil(5*time.Second, func() bool {
		return ed.AutomationRunningCount() == 0 && ed.AgentUsage().EstimatedCostUSD >= 0.10
	})
	if runnerCalls.Load() != 2 {
		t.Fatalf("runnerCalls after dispatch = %d, want 2", runnerCalls.Load())
	}

	// Weekly spend is now $0.10; setting weekly spend cap to $0.10 queues the next automation trigger.
	app.Post(func() {
		if err := ed.SetWeeklySpendLimitUSD(0.10); err != nil {
			t.Errorf("SetWeeklySpendLimitUSD: %v", err)
		}
		ed.NotifyAutomationFileChanged("scenes/level_01.scene.yaml")
		queued = ed.AgentQueuedRequests()
	})
	app.Settle()
	if runnerCalls.Load() != 2 {
		t.Fatalf("automation ran past weekly spend cap: runnerCalls=%d", runnerCalls.Load())
	}
	if len(queued) != 1 || queued[0].CapReason != "weekly_spend" {
		t.Fatalf("queued at weekly spend cap = %+v", queued)
	}
	if got := ed.AutomationUsage("level-check").QueuedByCap; got != 2 {
		t.Fatalf("QueuedByCap = %d, want 2", got)
	}

	// Verify usage.yaml on disk under .nsgo/usage.yaml captured the automation totals and queued count.
	diskUsage, err := editor.LoadUsageFile(filepath.Join(dir, ".nsgo", "usage.yaml"))
	if err != nil {
		t.Fatalf("LoadUsageFile(.nsgo/usage.yaml): %v", err)
	}
	if rec := diskUsage.Automations["level-check"]; rec.Requests != 2 || rec.QueuedByCap != 2 || rec.CachedInputTokens != 2400 {
		t.Fatalf("disk usage.yaml automations[level-check] = %+v", rec)
	}
}

func TestUsageYouOnlyGuardsAndUIReadouts(t *testing.T) {
	dir := t.TempDir()
	sceneDir := filepath.Join(dir, "scenes")
	if err := os.MkdirAll(sceneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sceneDir, "level_01.scene.yaml"), []byte("version: 1\nname: Level 01\nlayers:\n  - name: world\n    space: world\n    order: 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pf := &project.File{
		Version:    project.CurrentVersion,
		Name:       "Dungeon Run",
		ID:         "dev.nsgo.dungeonrun",
		AppVersion: "0.1.0",
		Window:     project.Window{Width: 640, Height: 360},
		Autoload: &project.Autoload{
			Scenes:    []project.Entry{{Name: "level_01", Path: "scenes/level_01.scene.yaml"}},
			MainScene: "level_01",
		},
	}
	pdata, err := project.Encode(pf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, project.FileName), pdata, 0o644); err != nil {
		t.Fatal(err)
	}

	ed := newTestEditor(t)
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	ed.Now = func() time.Time { return now }
	ed.SettingsPath = filepath.Join(t.TempDir(), "editor.yaml")
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}

	// Agent actor cannot mutate any cap or model price.
	err = ed.WithAgentActor(func() error {
		if e := ed.SetWeeklySpendLimitUSD(10); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("SetWeeklySpendLimitUSD as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		if e := ed.SetRequestSpendLimitUSD(1); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("SetRequestSpendLimitUSD as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		if e := ed.SetToolCallLimit(5); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("SetToolCallLimit as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		if e := ed.SetAutomationDailyRunLimit(5); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("SetAutomationDailyRunLimit as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		if e := ed.SetModelPrice("claude-sonnet-4-6", editor.ModelPrice{InputPerMTok: 1, OutputPerMTok: 2}); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("SetModelPrice as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		if e := ed.ResetModelPrices(); !errors.Is(e, editor.ErrAgentSettingsYouOnly) {
			t.Errorf("ResetModelPrices as agent = %v, want ErrAgentSettingsYouOnly", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Large-request warning triggers when estimated tokens exceed threshold.
	ed.SetAgentTokenUsage(editor.AgentTokenUsage{Limit: 128000, OpenScene: 28000, Conversation: 8000})
	if warn := ed.ComposerLargeRequestWarning(); warn == "" {
		t.Fatal("expected non-empty ComposerLargeRequestWarning for 36k token request")
	}
	ed.SetAgentTokenUsage(editor.AgentTokenUsage{Limit: 128000, OpenScene: 1000})
	if warn := ed.ComposerLargeRequestWarning(); warn != "" {
		t.Fatalf("unexpected ComposerLargeRequestWarning for small request: %q", warn)
	}

	// Verify Usage & privacy UI controls and weekly spend card.
	ed.RecordAgentSpend(5000, 12000, 1000, 1.25)
	if err := ed.SetWeeklySpendLimitUSD(2.5); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))
	app.Post(func() { ed.OpenSettingsPage(editor.SettingsPageUsage) })
	app.Settle()

	if !app.Exists("id:settings-usage-page") {
		t.Fatal("Usage and privacy page did not render")
	}
	if !app.Exists("id:settings-usage-spend-card") || !app.Exists("id:settings-usage-spend-value") {
		t.Fatalf("weekly spend card did not render on Usage and privacy (card=%v val=%v bar=%v)",
			app.Exists("id:settings-usage-spend-card"),
			app.Exists("id:settings-usage-spend-value"),
			app.Exists("id:settings-usage-spend-bar"))
	}
	if !app.Exists("id:settings-usage-prices-section") || !app.Exists("id:settings-usage-prices-table") {
		t.Fatal("model price table did not render on Usage and privacy")
	}
	app.Clear("id:settings-usage-spend-limit-input")
	app.Type("id:settings-usage-spend-limit-input", "5")
	app.Press("id:settings-usage-spend-limit-apply")
	app.Settle()
	if ed.WeeklySpendLimitUSD() != 5 {
		t.Fatalf("WeeklySpendLimitUSD = %v, want 5", ed.WeeklySpendLimitUSD())
	}
}

func TestUsageSecurityConcurrencyOverflowAndNegativeZero(t *testing.T) {
	dir := t.TempDir()
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.SettingsPath = filepath.Join(dir, "custom-settings", "editor.yaml")
	ed.Now = func() time.Time { return time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC) }

	// Fallback usage.yaml beside SettingsPath (when UsagePath == "" and no project open) must be YouOnlyUsage.
	fallbackUsage := ed.UsageFilePath()
	if dom, ok := ed.CheckYouOnlyTarget(fallbackUsage); !ok || dom != editor.YouOnlyUsage {
		t.Fatalf("CheckYouOnlyTarget(%q) = (%q, %v), want (%q, true)", fallbackUsage, dom, ok, editor.YouOnlyUsage)
	}
	// LoadUsage must refuse agent actors.
	if err := ed.RunAsAgent(func() error {
		return ed.LoadUsage(filepath.Join(dir, "other.yaml"))
	}); !errors.Is(err, editor.ErrAgentSettingsYouOnly) {
		t.Fatalf("agent LoadUsage = %v, want ErrAgentSettingsYouOnly", err)
	}

	// Negative rates on ModelPrice must never produce a positive cost.
	badPrice := editor.ModelPrice{InputPerMTok: -10, OutputPerMTok: 100}
	if cost := badPrice.EstimateCost(1000, 0, 1000); cost != 0 {
		t.Fatalf("EstimateCost with negative input rate = %v, want 0", cost)
	}

	// -0.0 must never encode as -0 in canonical YAML.
	negZero := math.Copysign(0, -1)
	raw, err := editor.EncodeUsageFile(&editor.UsageFile{
		Version: editor.UsageFileVersion,
		Prices:  map[string]editor.ModelPrice{"m": {InputPerMTok: negZero, OutputPerMTok: 1}},
		Week:    &editor.WeeklyUsageRecord{WeekStart: "2026-11-23", Requests: 1, EstimatedCostUSD: negZero},
	})
	if err != nil {
		t.Fatalf("EncodeUsageFile(-0.0): %v", err)
	}
	if bytes.Contains(raw, []byte("-0")) {
		t.Fatalf("EncodeUsageFile emitted negative zero:\n%s", raw)
	}

	// Token summing must saturate at math.MaxInt instead of overflowing negative.
	big := editor.UsageTotals{InputTokens: math.MaxInt - 5, CachedInputTokens: 100, OutputTokens: 100}
	if got := big.TotalTokens(); got != math.MaxInt {
		t.Fatalf("TotalTokens overflow = %d, want %d", got, math.MaxInt)
	}
	ed.RecordAgentSpend(math.MaxInt-10, 0, 0, 0)
	ed.RecordAgentSpend(100, 0, 0, 0)
	if got := ed.AgentUsage().InputTokens; got != math.MaxInt {
		t.Fatalf("RecordAgentSpend overflow = %d, want %d", got, math.MaxInt)
	}

	// Concurrent ModelPriceFor reads + SetModelPrice writes must be race-free.
	ed.UsagePath = filepath.Join(dir, "usage.yaml")
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 40 {
				_, _ = ed.ModelPriceFor("claude-sonnet-4-6")
				_, _ = ed.ModelPriceFor("custom-model")
			}
		}()
	}
	for i := range 20 {
		_ = ed.SetModelPrice("custom-model", editor.ModelPrice{
			InputPerMTok:  float64(i) + 1,
			OutputPerMTok: float64(i) + 2,
		})
	}
	wg.Wait()
}

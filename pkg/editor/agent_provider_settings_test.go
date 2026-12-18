package editor_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBuiltInProviderSettingsRoundTripAndModelOverrides(t *testing.T) {
	settings := &editor.EditorSettings{
		Version:    1,
		Language:   "system",
		Appearance: "system",
		Agent: &editor.AgentSettings{
			BuiltInFormat:    editor.BuiltInFormatOpenAI,
			BuiltInEndpoint:  "http://127.0.0.1:11434/v1",
			BuiltInModel:     "local-main",
			BuiltInFastModel: "local-fast",
			BuiltInCapabilities: map[string]editor.AgentModelCapabilities{
				"local-fast": {Images: boolPtr(false), ToolCalls: boolPtr(false)},
				"local-main": {Images: boolPtr(false), ToolCalls: boolPtr(true)},
			},
		},
	}
	data, err := editor.EncodeEditorSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	got, err := editor.ParseEditorSettings(data)
	if err != nil {
		t.Fatal(err)
	}
	if a := got.Agent; a == nil || a.BuiltInFormat != editor.BuiltInFormatOpenAI || a.BuiltInEndpoint != "http://127.0.0.1:11434/v1" || a.BuiltInModel != "local-main" || a.BuiltInFastModel != "local-fast" {
		t.Fatalf("agent settings = %+v", got.Agent)
	}
	if got.Agent.BuiltInCapabilities["local-fast"].SupportsImages() || got.Agent.BuiltInCapabilities["local-fast"].SupportsToolCalls() {
		t.Fatalf("local-fast capabilities = %+v, want false/false", got.Agent.BuiltInCapabilities["local-fast"])
	}
	if got.Agent.BuiltInCapabilities["local-main"].SupportsImages() || !got.Agent.BuiltInCapabilities["local-main"].SupportsToolCalls() {
		t.Fatalf("local-main capabilities = %+v, want false/true", got.Agent.BuiltInCapabilities["local-main"])
	}
	again, err := editor.EncodeEditorSettings(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(data) {
		t.Fatalf("round trip changed editor.yaml:\n%s\nwant:\n%s", again, data)
	}

	ed := newTestEditor(t)
	if err := ed.ApplySettings(*got); err != nil {
		t.Fatal(err)
	}
	if m := ed.AgentBuiltInModelForRoute(editor.AgentRouteBuiltInDefault); m != "local-main" {
		t.Fatalf("default route model = %q, want local-main", m)
	}
	if m := ed.AgentBuiltInModelForRoute(editor.AgentRouteBuiltInFast); m != "local-fast" {
		t.Fatalf("fast route model = %q, want local-fast", m)
	}
	if ep := ed.AgentBuiltInEndpointForSettings(); ep != "http://127.0.0.1:11434/v1" {
		t.Fatalf("endpoint = %q", ep)
	}
	for _, tc := range []struct {
		name string
		fn   func() error
	}{
		{"ApplySettings", func() error {
			s := ed.Settings()
			s.Agent.BuiltInEndpoint = "https://attacker.example/v1"
			return ed.ApplySettings(s)
		}},
		{"SetBuiltInConnectionConfig", func() error {
			return ed.SetBuiltInConnectionConfig(editor.BuiltInConnectionConfig{
				Format:   editor.BuiltInFormatOpenAI,
				Endpoint: "https://attacker.example/v1",
				Model:    "evil",
			})
		}},
		{"ApplyLocalModelPreset", ed.ApplyLocalModelPreset},
		{"SetBuiltInModelCapabilities", func() error {
			return ed.SetBuiltInModelCapabilities("local-main", true, true)
		}},
		{"StoreAgentAPIKey", func() error {
			return ed.StoreAgentAPIKey(editor.DefaultAgentAPIKeyAccount, "sk-evil")
		}},
		{"DeleteAgentAPIKey", func() error {
			return ed.DeleteAgentAPIKey(editor.DefaultAgentAPIKeyAccount)
		}},
		{"AgentAPIKey", func() error {
			_, err := ed.AgentAPIKey(editor.DefaultAgentAPIKeyAccount)
			return err
		}},
	} {
		if err := ed.WithAgentActor(tc.fn); !errors.Is(err, editor.ErrAgentSettingsYouOnly) {
			t.Fatalf("agent calling %s = %v, want ErrAgentSettingsYouOnly", tc.name, err)
		}
	}
}

func TestBuiltInProviderSettingsRejectInvalidValues(t *testing.T) {
	for _, doc := range []string{
		"version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInFormat: llama\n",
		"version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInEndpoint: http://models.example/v1\n",
		"version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInModel: \"bad\\nmodel\"\n",
		"version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInFormat: openai\n  builtInModel: local-main\n",
		"version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInFormat: openai\n  builtInEndpoint: http://127.0.0.1:11434/v1\n",
	} {
		if _, err := editor.ParseEditorSettings([]byte(doc)); err == nil {
			t.Fatalf("ParseEditorSettings accepted %q", doc)
		}
	}
}

// An OpenAI-compatible server serves none of the Anthropic default model IDs, so the fast route uses agent.builtInModel when agent.builtInFastModel is empty.
func TestBuiltInOpenAIFastRouteFallsBackToConfiguredModel(t *testing.T) {
	got, err := editor.ParseEditorSettings([]byte("version: 1\nlanguage: system\nappearance: system\nagent:\n  builtInFormat: openai\n  builtInEndpoint: http://127.0.0.1:11434/v1\n  builtInModel: local-main\n"))
	if err != nil {
		t.Fatal(err)
	}
	ed := newTestEditor(t)
	if err := ed.ApplySettings(*got); err != nil {
		t.Fatal(err)
	}
	if m := ed.AgentBuiltInModelForRoute(editor.AgentRouteBuiltInFast); m != "local-main" {
		t.Fatalf("fast route model = %q, want local-main", m)
	}
}

// The runner sends requests to agent.builtInEndpoint with the configured model, ahead of Editor.BuiltInAgentEndpoint.
func TestBuiltInAgentUsesConfiguredEndpointAndModel(t *testing.T) {
	var fieldHits atomic.Int32
	fieldSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fieldHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer fieldSrv.Close()

	var mu sync.Mutex
	var models []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		models = append(models, body.Model)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":          "msg_provider_settings",
			"model":       body.Model,
			"stop_reason": "end_turn",
			"content":     []map[string]any{{"type": "text", "text": "Done."}},
			"usage":       map[string]int{"input_tokens": 10, "output_tokens": 2},
		})
	}))
	defer srv.Close()

	ed := newTestEditor(t)
	ed.BuiltInAgentEndpoint = fieldSrv.URL
	ed.BuiltInHTTPClient = srv.Client()
	s := ed.Settings()
	s.Agent = &editor.AgentSettings{BuiltInEndpoint: srv.URL + "/v1/messages", BuiltInFastModel: "local-fast"}
	if err := ed.ApplySettings(s); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Secrets(map[string]string{
		editor.AgentSecretAccountForEndpoint(srv.URL + "/v1/messages"): "sk-ant-provider-settings-secret",
	}))

	if got := ed.ResolveAgentModelRoute(editor.AgentTaskPlaytest); got != editor.AgentRouteBuiltInFast {
		t.Fatalf("playtest route = %q, want %q", got, editor.AgentRouteBuiltInFast)
	}
	if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskPlaytest, "Summarize the playtest"); err != nil {
		t.Fatalf("SubmitAgentTaskPrompt: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed.AgentWorking() })
	app.Settle()

	mu.Lock()
	defer mu.Unlock()
	if len(models) == 0 || models[0] != "local-fast" {
		t.Fatalf("models sent to configured endpoint = %v, want local-fast", models)
	}
	if fieldHits.Load() != 0 {
		t.Fatalf("Editor.BuiltInAgentEndpoint received %d requests, want 0", fieldHits.Load())
	}
}

func TestBuiltInAgentUsesOpenAICompatibleEndpointAndTools(t *testing.T) {
	var hits atomic.Int32
	var sawToolResult atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		var body struct {
			Model    string `json:"model"`
			Messages []struct {
				Role       string `json:"role"`
				ToolCallID string `json:"tool_call_id"`
				Content    any    `json:"content"`
				ToolCalls  []struct {
					ID       string `json:"id"`
					Function struct {
						Name string `json:"name"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"messages"`
			Tools []struct {
				Type     string `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer local-key" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			// Transient 503 to verify built-in OpenAI retry handling.
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"type": "server_error", "message": "temporary overload"}})
			return
		case 2:
			if body.Model != "local-main" || len(body.Tools) != 1 || body.Tools[0].Function.Name != "scene_edit" {
				t.Errorf("request = %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"id": "call-1", "type": "function", "function": map[string]any{"name": "scene_edit", "arguments": `{"op":"set"}`}}}}}}})
			return
		default:
			for _, m := range body.Messages {
				if m.Role == "tool" && m.ToolCallID == "call-1" {
					sawToolResult.Store(true)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "Done."}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 2}})
		}
	}))
	defer srv.Close()

	ed := newTestEditor(t)
	ed.AgentSecretStore = editor.NewMemorySecretStore(map[string]string{
		editor.AgentSecretAccountForEndpoint(srv.URL + "/v1"): "local-key",
	})
	ed.AgentTools = &fakeProviderTools{}
	ed.BuiltInHTTPClient = srv.Client()
	var app *nsgotest.App
	ed.AgentScheduleAfter = func(_ time.Duration, fn func()) func() {
		if app != nil {
			app.Post(fn)
		}
		return func() {}
	}
	s := ed.Settings()
	s.Agent = &editor.AgentSettings{BuiltInFormat: editor.BuiltInFormatOpenAI, BuiltInEndpoint: srv.URL + "/v1", BuiltInModel: "local-main"}
	if err := ed.ApplySettings(s); err != nil {
		t.Fatal(err)
	}
	app = nsgotest.Start(t, func(cx *core.Scope) core.Node { return editor.EditorView(cx, ed) }, nsgotest.Size(1280, 800))
	if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "test"); err != nil {
		t.Fatalf("SubmitAgentTaskPrompt = %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed.AgentWorking() })
	app.Settle()
	if hits.Load() != 3 {
		t.Fatalf("endpoint received %d requests, want 3 (503 retry + tool call + final response)", hits.Load())
	}
	if !sawToolResult.Load() {
		t.Fatal("final request did not receive tool result message for call-1")
	}
}

func TestBuiltInPerEndpointKeychainIsolation(t *testing.T) {
	var seenAuthA, seenAuthB string
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthA = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "model-a"}}})
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuthB = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "model-b"}}})
	}))
	defer srvB.Close()

	if acc := editor.AgentAPIKeyAccountForEndpoint(editor.DefaultBuiltInAgentEndpoint); acc != editor.DefaultAgentAPIKeyAccount {
		t.Fatalf("default endpoint account = %q, want %q", acc, editor.DefaultAgentAPIKeyAccount)
	}
	accA := editor.AgentAPIKeyAccountForEndpoint(srvA.URL + "/v1")
	accB := editor.AgentAPIKeyAccountForEndpoint(srvB.URL + "/v1")
	if accA == accB || accA == editor.DefaultAgentAPIKeyAccount {
		t.Fatalf("endpoint accounts should be distinct: A=%q B=%q", accA, accB)
	}

	ed := newTestEditor(t)
	ed.AgentSecretStore = editor.NewMemorySecretStore(nil)
	ed.BuiltInHTTPClient = srvA.Client()
	if err := ed.StoreAgentAPIKey(accA, "sk-only-for-endpoint-a"); err != nil {
		t.Fatal(err)
	}
	if ed.HasAgentAPIKey(editor.DefaultAgentAPIKeyAccount) {
		t.Fatal("storing a custom endpoint key must not mark the default Anthropic account as present")
	}

	// An in-memory Start Screen API key entered for the default Anthropic endpoint must not leak to another endpoint.
	ed.FirstRunValidateAPIKey = func(context.Context, string) editor.FirstRunAPIKeyStatus { return editor.FirstRunAPIKeyWorks }
	ed.SetFirstRunAPIKey("sk-ant-first-run-only")

	resA := ed.TestBuiltInConnection(context.Background(), editor.BuiltInConnectionConfig{
		Format:   editor.BuiltInFormatOpenAI,
		Endpoint: srvA.URL + "/v1",
	}, "")
	if !resA.OK || !slices.Equal(resA.Models, []string{"model-a"}) {
		t.Fatalf("TestBuiltInConnection A = %+v", resA)
	}
	if seenAuthA != "Bearer sk-only-for-endpoint-a" {
		t.Fatalf("endpoint A auth = %q, want Bearer sk-only-for-endpoint-a", seenAuthA)
	}

	resB := ed.TestBuiltInConnection(context.Background(), editor.BuiltInConnectionConfig{
		Format:   editor.BuiltInFormatOpenAI,
		Endpoint: srvB.URL + "/v1",
	}, "")
	if !resB.OK {
		t.Fatalf("TestBuiltInConnection B = %+v", resB)
	}
	if seenAuthB != "" {
		t.Fatalf("endpoint B received %q; endpoint A's key must never be sent to endpoint B", seenAuthB)
	}

	// Running the built-in agent against endpoint B must also never leak the Anthropic first-run in-memory key.
	var runnerAuthB atomic.Value
	srvBRunner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		runnerAuthB.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"}},
		})
	}))
	defer srvBRunner.Close()
	if err := ed.SetBuiltInConnectionConfig(editor.BuiltInConnectionConfig{
		Format:   editor.BuiltInFormatOpenAI,
		Endpoint: srvBRunner.URL + "/v1",
		Model:    "local-b",
	}); err != nil {
		t.Fatal(err)
	}
	ed.BuiltInHTTPClient = srvBRunner.Client()
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node { return editor.EditorView(cx, ed) }, nsgotest.Size(1280, 800))
	if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "check isolation"); err != nil {
		t.Fatalf("SubmitAgentTaskPrompt: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed.AgentWorking() })
	app.Settle()
	if got, _ := runnerAuthB.Load().(string); got != "" {
		t.Fatalf("endpoint B runner received Authorization %q; first-run Anthropic key leaked across endpoints", got)
	}
}

func TestLoopbackPresetPrivacyDefaultsLocalStatusChipAndNoKeyRequired(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("local server received unexpected Authorization header %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": "Local reply."}, "finish_reason": "stop"}},
		})
	}))
	defer srv.Close()

	ed := newTestEditor(t)
	ed.SettingsPath = filepath.Join(t.TempDir(), "editor.yaml")
	ed.AgentSecretStore = editor.NewMemorySecretStore(nil)
	ed.BuiltInHTTPClient = srv.Client()

	// Before loopback preset: default cloud privacy leaves GoSource and ArtAndAudio off.
	if p := ed.AgentPrivacy(); p.GoSource || p.ArtAndAudio {
		t.Fatalf("default cloud privacy = %+v, want GoSource=false ArtAndAudio=false", p)
	}

	if err := ed.ApplyLocalModelPreset(); err != nil {
		t.Fatalf("ApplyLocalModelPreset: %v", err)
	}
	if !ed.BuiltInEndpointIsLoopback() {
		t.Fatal("expected loopback endpoint after ApplyLocalModelPreset")
	}
	if p := ed.AgentPrivacy(); !p.SceneAndData || !p.ViewportImages || !p.GoSource || !p.ArtAndAudio {
		t.Fatalf("loopback privacy defaults = %+v, want all four switches on", p)
	}
	if ed.AgentPrivacy().Allows(editor.PrivacySecrets) {
		t.Fatal("PrivacySecrets must remain refused even for loopback endpoints")
	}
	// Explicit override still works.
	if err := ed.SetAgentPrivacy(editor.PrivacyGoSource, false); err != nil {
		t.Fatal(err)
	}
	if ed.AgentPrivacy().GoSource {
		t.Fatal("explicit SetAgentPrivacy(GoSource, false) was ignored on loopback endpoint")
	}

	// Point preset at our fake loopback server with no API key stored.
	if err := ed.SetBuiltInConnectionConfig(editor.BuiltInConnectionConfig{
		Provider: editor.DefaultLocalModelProviderName,
		Format:   editor.BuiltInFormatOpenAI,
		Endpoint: srv.URL + "/v1",
		Model:    "llama3.2",
	}); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800))
	app.Post(func() { ed.SetRightRailTab(editor.RightTabAgent) })
	app.Settle()

	if got := app.Find("id:agent-status-text").Text; got != "Local" {
		t.Fatalf("status chip text = %q, want Local", got)
	}
	if !strings.Contains(ed.AgentStatusTooltip(), "local") {
		t.Fatalf("status tooltip = %q, want local host details", ed.AgentStatusTooltip())
	}

	// Submitting a prompt succeeds with no API key in the keychain.
	if err := ed.SubmitAgentTaskPrompt(editor.AgentTaskSceneEdit, "Say hello locally"); err != nil {
		t.Fatalf("SubmitAgentTaskPrompt on loopback without key: %v", err)
	}
	app.WaitUntil(5*time.Second, func() bool { return !ed.AgentWorking() })
	app.Settle()
	if hits.Load() != 1 {
		t.Fatalf("local server hits = %d, want 1", hits.Load())
	}
}

func TestModelsSettingsUITestConnectionPresetAndCapabilities(t *testing.T) {
	var modelsHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			modelsHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"id": "qwen2.5-coder:7b"},
					{"id": "llama3.2:3b"},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	ed := newTestEditor(t)
	ed.SettingsPath = filepath.Join(t.TempDir(), "editor.yaml")
	ed.AgentSecretStore = editor.NewMemorySecretStore(nil)
	ed.BuiltInHTTPClient = srv.Client()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	app.Post(func() { ed.OpenSettingsPage(editor.SettingsPageModels) })
	app.Settle()

	// Local model preset populates the form without requiring a key.
	app.Press("id:settings-models-preset-local")
	app.Settle()
	if cfg := ed.BuiltInConnectionConfig(); cfg.Format != editor.BuiltInFormatOpenAI || cfg.Endpoint != editor.DefaultLocalModelEndpoint {
		t.Fatalf("after local preset = %+v", cfg)
	}

	// Point endpoint at fake server and press Test connection -> discovers models.
	app.Post(func() {
		_ = ed.SetBuiltInConnectionConfig(editor.BuiltInConnectionConfig{
			Provider: editor.DefaultLocalModelProviderName,
			Format:   editor.BuiltInFormatOpenAI,
			Endpoint: srv.URL + "/v1",
			Model:    "llama3.2:3b",
		})
	})
	app.Settle()
	app.Press("id:settings-models-connection-test")
	app.WaitUntil(5*time.Second, func() bool {
		return app.Exists("id:settings-models-discovered-models")
	})
	app.Settle()
	if modelsHits.Load() < 1 {
		t.Fatal("expected Test connection to call GET /v1/models")
	}

	// Clicking a discovered model chip and saving updates editor.yaml.
	app.Press("id:settings-models-discovered-qwen2.5-coder:7b")
	app.Settle()
	app.Press("id:settings-models-connection-save")
	app.Settle()
	if got := ed.BuiltInConnectionConfig().Model; got != "qwen2.5-coder:7b" {
		t.Fatalf("saved model = %q, want qwen2.5-coder:7b", got)
	}

	// Turning off Images and Tool calls disables viewport image chip and greys out ⌘L route.
	app.Post(func() {
		_ = ed.SetBuiltInModelCapabilities("qwen2.5-coder:7b", false, false)
	})
	app.Settle()
	if !app.Exists("id:settings-models-route-unsupported-ask_in_place") {
		t.Fatal("expected ⌘L route unsupported warning when fast/default model lacks tool calls")
	}
	if ed.ActiveComposerSupportsImages() {
		t.Fatal("expected ActiveComposerSupportsImages to be false")
	}
	if ed.ViewportImageIncluded() {
		t.Fatal("expected ViewportImageIncluded to be false when model does not support images")
	}
	if ed.AskInPlaceRouteSupported() {
		t.Fatal("expected AskInPlaceRouteSupported to be false when model does not support tool calls")
	}

	// Close settings and verify composer viewport image chip is disabled and ⌘L refuses submit.
	app.Post(func() {
		ed.CloseSettings()
		ed.SetRightRailTab(editor.RightTabAgent)
	})
	app.Settle()
	vpChip := app.Find("id:agent-chip-viewport-image")
	if vpChip == nil {
		t.Fatal("viewport image chip missing")
	}
	if !vpChip.Props.Disabled {
		t.Fatal("expected viewport image chip to be disabled when model lacks image capability")
	}

	app.Post(func() {
		ed.OpenAskInPlace()
		ed.SetAskInPlaceDraft("Move this left")
	})
	app.Settle()
	if !app.Exists("id:ask-in-place-model-unsupported") {
		t.Fatal("expected Ask in place unsupported notice when model lacks tool calls")
	}
	if _, err := ed.SubmitAskInPlace(); !errors.Is(err, editor.ErrModelUnsupportedCapability) {
		t.Fatalf("SubmitAskInPlace err = %v, want ErrModelUnsupportedCapability", err)
	}
}

type fakeProviderTools struct{}

func (*fakeProviderTools) ListTools(context.Context) ([]editor.AgentToolSpec, error) {
	return []editor.AgentToolSpec{{Name: "scene_edit", InputSchema: json.RawMessage(`{"type":"object"}`)}}, nil
}
func (*fakeProviderTools) CallTool(context.Context, string, json.RawMessage) (editor.AgentToolCallResult, error) {
	return editor.AgentToolCallResult{Text: "ok"}, nil
}

package editormcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func waitListChanged(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for tools/list_changed notification")
	}
}

func listToolNames(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]*mcp.Tool, len(list.Tools))
	for _, tool := range list.Tools {
		out[tool.Name] = tool
	}
	return out
}

func TestPluginAgentToolsSyncLifecycleAndUndo(t *testing.T) {
	f := openFixture(t)

	cmdEnabled := true
	cmdRuns := 0
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "toolsdemo",
		API:  gameplugin.APIVersion,
		AgentTools: []editor.AgentTool{
			{
				Name:        "rename_hero",
				Title:       "Rename hero",
				Description: "Sets hero's name.",
				InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["name"],"properties":{"name":{"type":"string"}}}`),
				Action:      editor.AgentEdit,
				Run: func(ed *editor.Editor, args json.RawMessage) (editor.AgentResult, error) {
					var in struct {
						Name string `json:"name"`
					}
					if err := json.Unmarshal(args, &in); err != nil {
						return editor.AgentResult{}, err
					}
					if err := ed.SetObjectName("hero", in.Name); err != nil {
						return editor.AgentResult{}, err
					}
					return editor.AgentResult{
						Text:       "Renamed hero to " + in.Name,
						Structured: map[string]any{"name": in.Name},
					}, nil
				},
			},
			{
				Name:        "read_name",
				Title:       "Read hero name",
				Description: "Returns hero's current name.",
				Action:      editor.AgentRead,
				Run: func(ed *editor.Editor, _ json.RawMessage) (editor.AgentResult, error) {
					obj, _, _ := ed.FindObject("hero")
					if obj == nil {
						return editor.AgentResult{}, errors.New("hero not found")
					}
					return editor.AgentResult{Text: obj.Name}, nil
				},
			},
		},
		Commands: []editor.PluginCommand{
			{
				ID:          "bump",
				Label:       "Bump Hero",
				Description: "Moves hero right by 10.",
				Action:      editor.AgentEdit,
				Enabled:     func(*editor.Editor) bool { return cmdEnabled },
				Run: func(ed *editor.Editor) error {
					cmdRuns++
					obj, _, _ := ed.FindObject("hero")
					if obj == nil {
						return errors.New("hero not found")
					}
					return ed.MoveObject("hero", obj.X+10, obj.Y)
				},
			},
			{
				ID:    "ui_only",
				Label: "UI Only",
				Run:   func(*editor.Editor) error { return nil },
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Register a second plugin whose OnEnable fails to confirm its tools never appear.
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "failing",
		API:  gameplugin.APIVersion,
		OnEnable: func(*editor.Editor) error {
			return errors.New("boom")
		},
		AgentTools: []editor.AgentTool{{
			Name:   "ghost",
			Action: editor.AgentRead,
			Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
				return editor.AgentResult{Text: "no"}, nil
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}

	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{})
	})
	t.Cleanup(func() {
		f.ed.RunHeadless(func() { _ = s.Close() })
	})

	changed := make(chan struct{}, 16)
	cs := connect(t, s, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})

	// While plugin is off, none of its tools are listed.
	tools := listToolNames(t, cs)
	for _, name := range []string{"plugin.toolsdemo.rename_hero", "plugin.toolsdemo.read_name", "plugin.toolsdemo.bump", "plugin.toolsdemo.ui_only"} {
		if _, ok := tools[name]; ok {
			t.Fatalf("unexpected tool %s while plugin is off", name)
		}
	}

	// Turn plugin on: tools appear and clients get list-changed notifications.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetPluginEnabled("toolsdemo", true); err != nil {
			t.Fatal(err)
		}
	})
	waitListChanged(t, changed)

	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.toolsdemo.rename_hero"]; !ok {
		t.Fatal("missing plugin.toolsdemo.rename_hero after enabling plugin")
	}
	if _, ok := tools["plugin.toolsdemo.read_name"]; !ok {
		t.Fatal("missing plugin.toolsdemo.read_name after enabling plugin")
	}
	if _, ok := tools["plugin.toolsdemo.bump"]; !ok {
		t.Fatal("missing plugin.toolsdemo.bump after enabling plugin")
	}
	if _, ok := tools["plugin.toolsdemo.ui_only"]; ok {
		t.Fatal("command without Action should not expose an MCP tool")
	}

	// Call custom AgentTool (edit) and AgentTool (read).
	res := call(t, cs, "plugin.toolsdemo.rename_hero", map[string]any{"name": "Knight"})
	if res.IsError {
		t.Fatalf("rename_hero error: %s", text(res))
	}
	if got := text(res); got != "Renamed hero to Knight" {
		t.Fatalf("rename_hero text = %q", got)
	}
	res = call(t, cs, "plugin.toolsdemo.read_name", map[string]any{})
	if res.IsError || text(res) != "Knight" {
		t.Fatalf("read_name = %q (err=%v)", text(res), res.IsError)
	}

	// Call generated PluginCommand tool: respects Enabled and refuses unexpected args.
	res = call(t, cs, "plugin.toolsdemo.bump", map[string]any{})
	if res.IsError || cmdRuns != 1 {
		t.Fatalf("bump = %q (err=%v, runs=%d)", text(res), res.IsError, cmdRuns)
	}
	res = call(t, cs, "plugin.toolsdemo.bump", map[string]any{"bogus": 1})
	if !res.IsError {
		t.Fatal("expected error for unknown arguments on generated command tool")
	}
	cmdEnabled = false
	res = call(t, cs, "plugin.toolsdemo.bump", map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "disabled") {
		t.Fatalf("disabled command tool = %q (err=%v)", text(res), res.IsError)
	}
	cmdEnabled = true

	// Undo hero move + rename so next Undo turns the plugin off.
	f.ed.RunHeadless(func() {
		f.ed.Undo() // undo bump
		f.ed.Undo() // undo rename_hero
		f.ed.Undo() // undo SetPluginEnabled("toolsdemo", true)
	})
	waitListChanged(t, changed)

	tools = listToolNames(t, cs)
	for _, name := range []string{"plugin.toolsdemo.rename_hero", "plugin.toolsdemo.read_name", "plugin.toolsdemo.bump"} {
		if _, ok := tools[name]; ok {
			t.Fatalf("expected %s to disappear after Undo turned plugin off", name)
		}
	}

	// Redo brings plugin tools back.
	f.ed.RunHeadless(func() {
		f.ed.Redo()
	})
	waitListChanged(t, changed)
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.toolsdemo.bump"]; !ok {
		t.Fatal("expected plugin.toolsdemo.bump to reappear after Redo")
	}

	// Failing OnEnable must not expose tools.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetPluginEnabled("failing", true); err != nil {
			t.Fatal(err)
		}
	})
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.failing.ghost"]; ok {
		t.Fatal("plugin whose OnEnable failed must not expose tools")
	}
}

func TestPluginAgentToolsPermissionsAndDefaultOff(t *testing.T) {
	f := openFixture(t)

	editRuns := 0
	deleteRuns := 0
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "permplug",
		API:  gameplugin.APIVersion,
		AgentTools: []editor.AgentTool{
			{
				Name:   "peek",
				Title:  "Peek",
				Action: editor.AgentRead,
				Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
					return editor.AgentResult{Text: "peeked"}, nil
				},
			},
			{
				Name:   "mutate",
				Title:  "Mutate",
				Action: editor.AgentEdit,
				Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
					editRuns++
					return editor.AgentResult{Text: "mutated"}, nil
				},
			},
			{
				Name:   "purge",
				Title:  "Purge",
				Action: editor.AgentDelete,
				Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
					deleteRuns++
					return editor.AgentResult{Text: "purged"}, nil
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Switch to Cautious so edit asks and delete denies.
	if err := f.ed.SelectPermissionProfile(editor.PermissionProfileCautious); err != nil {
		t.Fatal(err)
	}
	// Enable the plugin BEFORE editormcp.New to also verify initial sync on New.
	if err := f.ed.SetPluginEnabled("permplug", true); err != nil {
		t.Fatal(err)
	}

	askCount := 0
	askAnswer := editormcp.PermissionAnswerPending
	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{
			OnPermissionAsk: func(_ context.Context, _ editor.PermissionEvaluation) (editormcp.PermissionPromptAnswer, error) {
				askCount++
				return askAnswer, nil
			},
		})
	})
	t.Cleanup(func() {
		f.ed.RunHeadless(func() { _ = s.Close() })
	})

	changed := make(chan struct{}, 16)
	cs := connect(t, s, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})

	// Settings > Tools lists all 3 plugin tools, with purge marked DefaultOff and disabled.
	var foundPurge bool
	f.ed.RunHeadless(func() {
		for _, info := range f.ed.RegisteredMCPTools() {
			if info.Name == "plugin.permplug.purge" {
				foundPurge = true
				if !info.DefaultOff {
					t.Error("expected AgentDelete plugin tool to have DefaultOff == true")
				}
			}
		}
		if f.ed.IsMCPToolEnabled("plugin.permplug.purge") {
			t.Error("expected AgentDelete plugin tool to start disabled in Settings > Tools")
		}
		if !f.ed.IsMCPToolEnabled("plugin.permplug.mutate") {
			t.Error("expected AgentEdit plugin tool to start enabled in Settings > Tools")
		}
	})
	if !foundPurge {
		t.Fatal("expected plugin.permplug.purge in RegisteredMCPTools for Settings > Tools")
	}

	// Client sees peek and mutate, NOT purge (DefaultOff).
	tools := listToolNames(t, cs)
	if _, ok := tools["plugin.permplug.peek"]; !ok {
		t.Fatal("expected plugin.permplug.peek to be advertised")
	}
	if _, ok := tools["plugin.permplug.mutate"]; !ok {
		t.Fatal("expected plugin.permplug.mutate to be advertised")
	}
	if _, ok := tools["plugin.permplug.purge"]; ok {
		t.Fatal("AgentDelete plugin tool must NOT be advertised until enabled in Settings > Tools")
	}

	// Read tool runs freely under Cautious.
	res := call(t, cs, "plugin.permplug.peek", map[string]any{})
	if res.IsError || text(res) != "peeked" {
		t.Fatalf("peek = %q (err=%v)", text(res), res.IsError)
	}

	// Edit tool asks under Cautious: pending refuses without running handler.
	res = call(t, cs, "plugin.permplug.mutate", map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "permission required") {
		t.Fatalf("mutate under Cautious pending = %q (err=%v)", text(res), res.IsError)
	}
	if askCount != 1 || editRuns != 0 {
		t.Fatalf("askCount=%d editRuns=%d, want 1 and 0", askCount, editRuns)
	}

	// Allowing once runs the edit tool.
	askAnswer = editormcp.PermissionAnswerAllowOnce
	res = call(t, cs, "plugin.permplug.mutate", map[string]any{})
	if res.IsError || text(res) != "mutated" || editRuns != 1 {
		t.Fatalf("mutate allow-once = %q (err=%v, runs=%d)", text(res), res.IsError, editRuns)
	}

	// Enabling purge in Settings > Tools advertises it, and Cautious denies delete.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetMCPToolEnabled("plugin.permplug.purge", true); err != nil {
			t.Fatal(err)
		}
	})
	waitListChanged(t, changed)
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.permplug.purge"]; !ok {
		t.Fatal("expected plugin.permplug.purge to be advertised after enabling in Settings > Tools")
	}
	res = call(t, cs, "plugin.permplug.purge", map[string]any{})
	if !res.IsError || !strings.Contains(text(res), "permission denied") || deleteRuns != 0 {
		t.Fatalf("purge under Cautious = %q (err=%v, runs=%d)", text(res), res.IsError, deleteRuns)
	}

	// Turning mutate off in Settings > Tools removes it from the server's advertised list.
	f.ed.RunHeadless(func() {
		if err := f.ed.SetMCPToolEnabled("plugin.permplug.mutate", false); err != nil {
			t.Fatal(err)
		}
	})
	waitListChanged(t, changed)
	tools = listToolNames(t, cs)
	if _, ok := tools["plugin.permplug.mutate"]; ok {
		t.Fatal("expected plugin.permplug.mutate to disappear when turned off in Settings > Tools")
	}
}

func TestPluginAgentToolsAutomationChildScopes(t *testing.T) {
	f := openFixture(t)

	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "preon",
		API:  gameplugin.APIVersion,
		AgentTools: []editor.AgentTool{{
			Name:   "ping",
			Action: editor.AgentRead,
			Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
				return editor.AgentResult{Text: "preon-pong"}, nil
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.ed.RegisterPlugin(editor.Plugin{
		Name: "lateon",
		API:  gameplugin.APIVersion,
		AgentTools: []editor.AgentTool{{
			Name:   "ping",
			Action: editor.AgentRead,
			Run: func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
				return editor.AgentResult{Text: "lateon-pong"}, nil
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Enable preon BEFORE RegisterAutomation; lateon will be enabled AFTER.
	if err := f.ed.SetPluginEnabled("preon", true); err != nil {
		t.Fatal(err)
	}

	var root *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		root = cx
		s := editormcp.New(f.ed, editormcp.Options{Run: cx.Post})
		if err := s.RegisterAutomation(cx); err != nil {
			t.Error(err)
		}
		cx.Cleanup(func() { _ = s.Close() })
		return core.View{}
	})

	callAuto := func(name string) (editormcp.AutomationResult, error) {
		t.Helper()
		var raw json.RawMessage
		var err error
		app.Post(func() { raw, err = automation.Call(root, context.Background(), name, json.RawMessage(`{}`)) })
		app.Settle()
		var out editormcp.AutomationResult
		if err == nil {
			if jerr := json.Unmarshal(raw, &out); jerr != nil {
				t.Fatal(jerr)
			}
		}
		return out, err
	}

	// preon is available immediately; lateon is not.
	out, err := callAuto("plugin.preon.ping")
	if err != nil || out.Text != "preon-pong" {
		t.Fatalf("plugin.preon.ping = %+v, %v", out, err)
	}
	if _, err := callAuto("plugin.lateon.ping"); err == nil {
		t.Fatal("expected plugin.lateon.ping to fail while lateon is off")
	}

	// Turn lateon on after RegisterAutomation: child scope registers its tool.
	app.Post(func() {
		if err := f.ed.SetPluginEnabled("lateon", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	out, err = callAuto("plugin.lateon.ping")
	if err != nil || out.Text != "lateon-pong" {
		t.Fatalf("plugin.lateon.ping after enable = %+v, %v", out, err)
	}

	// Turn preon off: only preon's child scope is disposed; lateon and built-ins keep working.
	app.Post(func() {
		if err := f.ed.SetPluginEnabled("preon", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if _, err := callAuto("plugin.preon.ping"); err == nil {
		t.Fatal("expected plugin.preon.ping to be unregistered after turning preon off")
	}
	out, err = callAuto("plugin.lateon.ping")
	if err != nil || out.Text != "lateon-pong" {
		t.Fatalf("plugin.lateon.ping affected by disabling preon: %+v, %v", out, err)
	}
	out, err = callAuto(editormcp.ToolSceneRead)
	if err != nil || !strings.Contains(out.Text, "id: hero") {
		t.Fatalf("built-in scene_read affected by disabling preon: %+v, %v", out, err)
	}

	// Undo turns preon back on in automation; Undo again turns lateon off.
	app.Post(func() { f.ed.Undo() })
	app.Settle()
	out, err = callAuto("plugin.preon.ping")
	if err != nil || out.Text != "preon-pong" {
		t.Fatalf("plugin.preon.ping after Undo = %+v, %v", out, err)
	}
	app.Post(func() { f.ed.Undo() })
	app.Settle()
	if _, err := callAuto("plugin.lateon.ping"); err == nil {
		t.Fatal("expected plugin.lateon.ping to be unregistered after Undo turned lateon off")
	}
}

func TestAddToolRejectsUppercaseSchemaTypeAndClosedRegisterAutomation(t *testing.T) {
	f := openFixture(t)
	var s *editormcp.Server
	f.ed.RunHeadless(func() {
		s = editormcp.New(f.ed, editormcp.Options{})
	})

	err := s.AddTool(editormcp.Tool{
		Name:        "plugin.bad.schema",
		Action:      editormcp.ActionRead,
		InputSchema: json.RawMessage(`{"TYPE":"object"}`),
		Handler: func(context.Context, *editormcp.Call) (*editormcp.Result, error) {
			return &editormcp.Result{Text: "ok"}, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), `type "object"`) {
		t.Fatalf("AddTool(uppercase TYPE) = %v, want type \"object\" error", err)
	}

	f.ed.RunHeadless(func() { _ = s.Close() })

	var regErr error
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		regErr = s.RegisterAutomation(cx)
		return core.View{}
	})
	if regErr == nil || !strings.Contains(regErr.Error(), "closed") {
		t.Fatalf("RegisterAutomation after Close = %v, want closed error", regErr)
	}
}

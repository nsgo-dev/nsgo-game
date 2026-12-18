package editor_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestRegisterPluginAgentToolsValidation(t *testing.T) {
	noopRun := func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
		return editor.AgentResult{Text: "ok"}, nil
	}
	noopCmd := func(*editor.Editor) error { return nil }

	cases := []struct {
		name   string
		plugin editor.Plugin
		want   string
	}{
		{
			name: "missing tool name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Action: editor.AgentRead, Run: noopRun}},
			},
			want: "has no Name",
		},
		{
			name: "invalid tool name characters",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: "bad/name", Action: editor.AgentRead, Run: noopRun}},
			},
			want: "cannot form a valid tool name",
		},
		{
			// The plugin name rule (manifest.ValidateName) refuses a name that could not form a valid tool name before the tool name check runs.
			name: "plugin name cannot form valid tool name",
			plugin: editor.Plugin{
				Name: "bad:plugin", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: "ok", Action: editor.AgentRead, Run: noopRun}},
			},
			want: "must be 1 to 64 lower-case letters",
		},
		{
			name: "full tool name exceeds 128 chars",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: strings.Repeat("a", 125), Action: editor.AgentRead, Run: noopRun}},
			},
			want: "cannot form a valid tool name",
		},
		{
			name: "empty action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: "inspect", Run: noopRun}},
			},
			want: "valid Action",
		},
		{
			name: "unknown action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: "inspect", Action: editor.AgentAction("mutate"), Run: noopRun}},
			},
			want: "valid Action",
		},
		{
			name: "nil Run",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{Name: "inspect", Action: editor.AgentRead}},
			},
			want: "has no Run",
		},
		{
			name: "invalid JSON schema",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{
					Name:        "inspect",
					Action:      editor.AgentRead,
					InputSchema: json.RawMessage(`{not json`),
					Run:         noopRun,
				}},
			},
			want: "input schema",
		},
		{
			name: "non-object JSON schema",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{
					Name:        "inspect",
					Action:      editor.AgentRead,
					InputSchema: json.RawMessage(`{"type":"array"}`),
					Run:         noopRun,
				}},
			},
			want: `type "object"`,
		},
		{
			name: "uppercase TYPE JSON schema key rejected",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{
					Name:        "inspect",
					Action:      editor.AgentRead,
					InputSchema: json.RawMessage(`{"TYPE":"object"}`),
					Run:         noopRun,
				}},
			},
			want: `type "object"`,
		},
		{
			name: "duplicate AgentTool name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{
					{Name: "dup", Action: editor.AgentRead, Run: noopRun},
					{Name: "dup", Action: editor.AgentEdit, Run: noopRun},
				},
			},
			want: "duplicate agent tool name",
		},
		{
			name: "command with Action invalid ID for tool name",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				Commands: []editor.PluginCommand{{
					ID: "bad:id", Label: "Bad", Action: editor.AgentEdit, Run: noopCmd,
				}},
			},
			want: "cannot form a valid tool name",
		},
		{
			name: "command with invalid Action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				Commands: []editor.PluginCommand{{
					ID: "ok", Label: "Bad Action", Action: editor.AgentAction("bogus"), Run: noopCmd,
				}},
			},
			want: "valid Action",
		},
		{
			name: "AgentTool collides with PluginCommand with Action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				Commands: []editor.PluginCommand{{
					ID: "same", Label: "Same", Action: editor.AgentEdit, Run: noopCmd,
				}},
				AgentTools: []editor.AgentTool{{
					Name: "same", Action: editor.AgentEdit, Run: noopRun,
				}},
			},
			want: "duplicate agent tool name",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ed, err := editor.New(nil, sceneformat.AtlasMap{})
			if err != nil {
				t.Fatal(err)
			}
			err = ed.RegisterPlugin(tc.plugin)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RegisterPlugin() = %v, want substring %q", err, tc.want)
			}
		})
	}

	// A command with empty Action keeps accepting IDs with non-MCP characters like ':'.
	t.Run("command without Action allows colon ID", func(t *testing.T) {
		ed, err := editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		err = ed.RegisterPlugin(editor.Plugin{
			Name: "p", API: gameplugin.APIVersion,
			Commands: []editor.PluginCommand{{
				ID: "group:action", Label: "Group Action", Run: noopCmd,
			}},
		})
		if err != nil {
			t.Fatalf("RegisterPlugin() unexpected error: %v", err)
		}
	})

	// A cross-plugin MCP tool name collision needs a plugin name with '.', which the plugin name rule refuses, so "plugin.a.b.c" can only come from plugin "a".
	t.Run("cross-plugin tool name collision", func(t *testing.T) {
		ed, err := editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		err = ed.RegisterPlugin(editor.Plugin{
			Name: "a.b", API: gameplugin.APIVersion,
			AgentTools: []editor.AgentTool{{Name: "c", Action: editor.AgentRead, Run: noopRun}},
		})
		if err == nil || !strings.Contains(err.Error(), "must be 1 to 64 lower-case letters") {
			t.Fatalf("RegisterPlugin dotted name = %v, want the plugin name rule", err)
		}
		if err := ed.RegisterPlugin(editor.Plugin{
			Name: "a", API: gameplugin.APIVersion,
			AgentTools: []editor.AgentTool{{Name: "b.c", Action: editor.AgentRead, Run: noopRun}},
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestPluginAgentToolsAndLifecycleSubscription(t *testing.T) {
	dir := writePluginProject(t)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	cmdEnabled := true
	cmdCalls := 0
	schema := json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "demo",
		API:  gameplugin.APIVersion,
		Commands: []editor.PluginCommand{
			{
				ID:          "run_cmd",
				Label:       "Run Demo",
				Description: "Runs the demo command.",
				Action:      editor.AgentEdit,
				Enabled:     func(*editor.Editor) bool { return cmdEnabled },
				Run: func(*editor.Editor) error {
					cmdCalls++
					return nil
				},
			},
			{
				ID:    "no_tool",
				Label: "UI Only",
				Run:   func(*editor.Editor) error { return nil },
			},
		},
		AgentTools: []editor.AgentTool{{
			Name:        "inspect",
			Title:       "Inspect Demo",
			Description: "Reads demo state.",
			InputSchema: schema,
			Action:      editor.AgentRead,
			Run: func(_ *editor.Editor, args json.RawMessage) (editor.AgentResult, error) {
				return editor.AgentResult{Text: "args=" + string(args)}, nil
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	// Mutating caller's schema slice after RegisterPlugin must not affect stored plugin.
	schema[0] = 'X'

	var events []string
	unsub := ed.SubscribePluginLifecycle(func(name string, enabled bool) {
		state := "off"
		if enabled {
			state = "on"
		}
		events = append(events, name+":"+state)
	})
	defer unsub()

	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if got := ed.PluginAgentTools("demo"); len(got) != 0 {
		t.Fatalf("inactive plugin returned tools: %+v", got)
	}

	if err := ed.SetPluginEnabled("demo", true); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(events, ","), "demo:on"; got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}

	tools := ed.PluginAgentTools("demo")
	if len(tools) != 2 {
		t.Fatalf("PluginAgentTools len = %d, want 2 (%+v)", len(tools), tools)
	}
	if tools[0].Name != "plugin.demo.inspect" || string(tools[0].InputSchema)[0] != '{' {
		t.Fatalf("tools[0] = %+v (schema %q)", tools[0], string(tools[0].InputSchema))
	}
	if tools[1].Name != "plugin.demo.run_cmd" || tools[1].Title != "Run Demo" || tools[1].Action != editor.AgentEdit {
		t.Fatalf("tools[1] = %+v", tools[1])
	}

	// Command tool rejects unknown arguments, trailing tokens, and respects Enabled.
	if _, err := tools[1].Run(ed, json.RawMessage(`{"extra":1}`)); err == nil {
		t.Fatal("expected error for unexpected arguments on command tool")
	}
	if _, err := tools[1].Run(ed, json.RawMessage(`{} ]`)); err == nil {
		t.Fatal("expected error for trailing bracket on command tool")
	}
	if _, err := tools[1].Run(ed, json.RawMessage(`{} {}`)); err == nil {
		t.Fatal("expected error for multiple JSON values on command tool")
	}
	cmdEnabled = false
	if _, err := tools[1].Run(ed, json.RawMessage(`{}`)); !errors.Is(err, editor.ErrCommandDisabled) {
		t.Fatalf("disabled command tool err = %v, want ErrCommandDisabled", err)
	}
	cmdEnabled = true
	res, err := tools[1].Run(ed, json.RawMessage(`{}`))
	if err != nil || cmdCalls != 1 || !strings.Contains(res.Text, "Run Demo") {
		t.Fatalf("enabled command tool = %+v, %v (calls=%d)", res, err, cmdCalls)
	}

	// Undo disables plugin; Redo re-enables; Close disables.
	ed.Undo()
	ed.Redo()
	_ = ed.Close()
	if got, want := strings.Join(events, ","), "demo:on,demo:off,demo:on,demo:off"; got != want {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestSubscribePluginLifecycleReentrantUnsubscribe(t *testing.T) {
	dir := writePluginProject(t)
	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "reent",
		API:  gameplugin.APIVersion,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	var unsubSecond func()
	secondCalls := 0
	unsubFirst := ed.SubscribePluginLifecycle(func(_ string, _ bool) {
		if unsubSecond != nil {
			unsubSecond()
		}
	})
	defer unsubFirst()
	unsubSecond = ed.SubscribePluginLifecycle(func(_ string, _ bool) {
		secondCalls++
	})
	if err := ed.SetPluginEnabled("reent", true); err != nil {
		t.Fatal(err)
	}
	if secondCalls != 0 {
		t.Fatalf("unsubscribed second listener was called %d times, want 0", secondCalls)
	}
}

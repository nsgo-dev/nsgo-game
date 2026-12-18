package editor_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestContextTargetValidAndString(t *testing.T) {
	cases := []struct {
		target editor.ContextTarget
		valid  bool
		str    string
	}{
		{editor.TargetObject, true, "object"},
		{editor.TargetComponent, true, "component"},
		{editor.TargetFile, true, "file"},
		{editor.TargetLayer, true, "layer"},
		{editor.ContextTarget(-1), false, "ContextTarget(-1)"},
		{editor.ContextTarget(99), false, "ContextTarget(99)"},
	}
	for _, tc := range cases {
		if got := tc.target.Valid(); got != tc.valid {
			t.Errorf("ContextTarget(%d).Valid() = %v, want %v", int(tc.target), got, tc.valid)
		}
		if got := tc.target.String(); got != tc.str {
			t.Errorf("ContextTarget(%d).String() = %q, want %q", int(tc.target), got, tc.str)
		}
	}
}

func TestRegisterPluginContextActionsValidation(t *testing.T) {
	noopCtx := func(*editor.Editor, editor.ContextRef) error { return nil }
	noopCmd := func(*editor.Editor) error { return nil }
	noopTool := func(*editor.Editor, json.RawMessage) (editor.AgentResult, error) {
		return editor.AgentResult{Text: "ok"}, nil
	}

	cases := []struct {
		name   string
		plugin editor.Plugin
		want   string
	}{
		{
			name: "missing ID",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					Label: "Heal", Target: editor.TargetObject, Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "has no ID",
		},
		{
			name: "space in ID",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "bad id", Label: "Heal", Target: editor.TargetObject, Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "must have no spaces or control characters",
		},
		{
			name: "control char in ID",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "bad\nid", Label: "Heal", Target: editor.TargetObject, Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "must have no spaces or control characters",
		},
		{
			name: "missing label",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "heal", Target: editor.TargetObject, Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "has no label",
		},
		{
			name: "invalid target",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "heal", Label: "Heal", Target: editor.ContextTarget(7), Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "unknown target",
		},
		{
			name: "missing action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "heal", Label: "Heal", Target: editor.TargetObject, Run: noopCtx,
				}},
			},
			want: "valid Action",
		},
		{
			name: "unknown action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "heal", Label: "Heal", Target: editor.TargetObject, Action: editor.AgentAction("bogus"), Run: noopCtx,
				}},
			},
			want: "valid Action",
		},
		{
			name: "nil Run",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "heal", Label: "Heal", Target: editor.TargetObject, Action: editor.AgentEdit,
				}},
			},
			want: "has no Run",
		},
		{
			name: "invalid ID chars for MCP tool",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "bad/id", Label: "Bad", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
				}},
			},
			want: "cannot form a valid tool name",
		},
		{
			// The plugin name rule (manifest.ValidateName) refuses a name that could not form a valid tool name before the tool name check runs.
			name: "plugin name invalid for MCP tool",
			plugin: editor.Plugin{
				Name: "bad:plugin", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: "ok", Label: "OK", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
				}},
			},
			want: "must be 1 to 64 lower-case letters",
		},
		{
			name: "full tool name exceeds 128 chars",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{{
					ID: strings.Repeat("a", 125), Label: "Long", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
				}},
			},
			want: "cannot form a valid tool name",
		},
		{
			name: "duplicate context action ID",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				ContextActions: []editor.ContextAction{
					{ID: "dup", Label: "One", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx},
					{ID: "dup", Label: "Two", Target: editor.TargetFile, Action: editor.AgentRead, Run: noopCtx},
				},
			},
			want: "two context actions have ID",
		},
		{
			name: "collides with command without Action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				Commands: []editor.PluginCommand{{
					ID: "same", Label: "Cmd", Run: noopCmd,
				}},
				ContextActions: []editor.ContextAction{{
					ID: "same", Label: "Ctx", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
				}},
			},
			want: "collides with command",
		},
		{
			name: "collides with command with Action",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				Commands: []editor.PluginCommand{{
					ID: "same", Label: "Cmd", Action: editor.AgentEdit, Run: noopCmd,
				}},
				ContextActions: []editor.ContextAction{{
					ID: "same", Label: "Ctx", Target: editor.TargetObject, Action: editor.AgentEdit, Run: noopCtx,
				}},
			},
			want: "collides with command",
		},
		{
			name: "collides with AgentTool",
			plugin: editor.Plugin{
				Name: "p", API: gameplugin.APIVersion,
				AgentTools: []editor.AgentTool{{
					Name: "same", Action: editor.AgentRead, Run: noopTool,
				}},
				ContextActions: []editor.ContextAction{{
					ID: "same", Label: "Ctx", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
				}},
			},
			want: "collides with agent tool",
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

	// A cross-plugin MCP tool name collision needs a plugin name with '.', which the plugin name rule refuses, so "plugin.a.b.c" can only come from plugin "a".
	t.Run("cross-plugin MCP tool name collision", func(t *testing.T) {
		ed, err := editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		err = ed.RegisterPlugin(editor.Plugin{
			Name: "a.b", API: gameplugin.APIVersion,
			ContextActions: []editor.ContextAction{{
				ID: "c", Label: "One", Target: editor.TargetObject, Action: editor.AgentRead, Run: noopCtx,
			}},
		})
		if err == nil || !strings.Contains(err.Error(), "must be 1 to 64 lower-case letters") {
			t.Fatalf("RegisterPlugin dotted name = %v, want the plugin name rule", err)
		}
		if err := ed.RegisterPlugin(editor.Plugin{
			Name: "a", API: gameplugin.APIVersion,
			ContextActions: []editor.ContextAction{{
				ID: "b.c", Label: "Two", Target: editor.TargetLayer, Action: editor.AgentRead, Run: noopCtx,
			}},
		}); err != nil {
			t.Fatal(err)
		}
	})
}

func writeContextMenuTestProject(t *testing.T, plugins []string) string {
	t.Helper()
	dir := t.TempDir()
	var plugYAML string
	if len(plugins) > 0 {
		plugYAML = "editor:\n  plugins:\n"
		for _, p := range plugins {
			plugYAML += "    - " + p + "\n"
		}
	}
	files := map[string]string{
		"game.yaml": fmt.Sprintf(`version: 1
name: Context Menu Test
id: dev.example.contextmenutest
appVersion: 1.0.0
window:
  width: 640
  height: 360
autoload:
  mainScene: main
  scenes:
    - name: main
      path: scenes/main.scene.yaml
%s`, plugYAML),
		"atlases/actors.json": `{
  "frames": {
    "hero": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}, "sourceSize": {"w": 16, "h": 16}}
  },
  "meta": {"image": "actors.png", "size": {"w": 16, "h": 16}}
}
`,
		"scenes/base.scene.yaml": `version: 2
name: Base
virtualWidth: 640
virtualHeight: 360
layers:
  - name: base_layer
    objects:
      - id: inherited_hero
        name: Inherited Hero
        x: 100
        y: 120
        components:
          health:
            hp: 4
            max: 10
`,
		"scenes/main.scene.yaml": `version: 2
name: Main
inherits: scenes/base.scene.yaml
virtualWidth: 640
virtualHeight: 360
layers:
  - name: actors
    objects:
      - id: hero
        name: Hero
        x: 320
        y: 180
        sprite:
          atlas: actors
          frame: hero
        components:
          health:
            hp: 5
            max: 10
          patrol:
            speed: 40
      - id: crate
        name: Crate
        x: 420
        y: 180
      - id: box3d
        name: Box 3D
        x: 0
        y: 0
        z: 0
        mesh: box
        components:
          health:
            hp: 3
            max: 10
`,
	}
	for rel, content := range files {
		abs := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 120, G: 200, B: 120, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "atlases", "actors.png"), pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newContextMenuTestEditor(t *testing.T, plugins []string) (*editor.Editor, string) {
	t.Helper()
	dir := writeContextMenuTestProject(t, plugins)
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.ProjectAssets = true
	return ed, dir
}

func TestPluginObjectContextMenuAllTriggersGroupingAndUndo(t *testing.T) {
	ed, dir := newContextMenuTestEditor(t, []string{"alpha", "beta"})

	var gotInspected string
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "alpha",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "heal",
				Label:  "Heal Object",
				Target: editor.TargetObject,
				Action: editor.AgentEdit,
				Applies: func(ed *editor.Editor, ref editor.ContextRef) bool {
					o, _ := ed.FindResolvedObject(ref.ObjectID)
					return o != nil && o.Components != nil && o.Components["health"] != nil
				},
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.SetComponentField(ref.ObjectID, "health", "hp", 10)
				},
			},
			{
				ID:     "inspect",
				Label:  "Inspect Health",
				Target: editor.TargetObject,
				Group:  "Health",
				Action: editor.AgentRead,
				Applies: func(ed *editor.Editor, ref editor.ContextRef) bool {
					o, _ := ed.FindResolvedObject(ref.ObjectID)
					return o != nil && o.Components != nil && o.Components["health"] != nil
				},
				Run: func(_ *editor.Editor, ref editor.ContextRef) error {
					gotInspected = ref.ObjectID + "@" + ref.Layer
					return nil
				},
			},
			{
				ID:     "reset",
				Label:  "Reset Health",
				Target: editor.TargetObject,
				Group:  "Health",
				Danger: true,
				Action: editor.AgentDelete,
				Applies: func(ed *editor.Editor, ref editor.ContextRef) bool {
					o, _ := ed.FindResolvedObject(ref.ObjectID)
					return o != nil && o.Components != nil && o.Components["health"] != nil
				},
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return errors.New("cannot reset now")
				},
			},
			{
				ID:      "never",
				Label:   "Hidden Action",
				Target:  editor.TargetObject,
				Action:  editor.AgentRead,
				Applies: func(*editor.Editor, editor.ContextRef) bool { return false },
				Run:     func(*editor.Editor, editor.ContextRef) error { return nil },
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "beta",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{{
			ID:     "tag",
			Label:  "Tag Object",
			Target: editor.TargetObject,
			Action: editor.AgentEdit,
			Run: func(ed *editor.Editor, ref editor.ContextRef) error {
				return ed.SetObjectName(ref.ObjectID, "Tagged "+ref.ObjectID)
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. 2D viewport RightClick on hero shows alpha (with submenu) + beta items, omitting "never".
	app.Post(func() {
		ed.SelectObject("hero")
		ed.FrameSelection2D()
	})
	app.Settle()
	app.RightClick("id:editor-viewport")
	if !ed.ObjectContextMenuOpen() || ed.ObjectContextMenuTarget() != "hero" {
		t.Fatalf("2D viewport RightClick did not open menu for hero (open=%v target=%q)", ed.ObjectContextMenuOpen(), ed.ObjectContextMenuTarget())
	}
	if !app.Exists("id:context-menu-plugin-alpha-heal") ||
		!app.Exists("id:context-menu-plugin-alpha-group-health") ||
		!app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("missing expected plugin object context menu items on hero")
	}
	if app.Exists("id:context-menu-plugin-alpha-never") {
		t.Fatal("action with Applies=false must be omitted")
	}
	// Open submenu Health and run Inspect Health (AgentRead).
	app.Press("id:context-menu-plugin-alpha-group-health")
	if !app.Exists("id:context-menu-plugin-alpha-inspect") || !app.Exists("id:context-menu-plugin-alpha-reset") {
		t.Fatal("Health submenu missing grouped plugin items")
	}
	app.Press("id:context-menu-plugin-alpha-inspect")
	if gotInspected != "hero@actors" {
		t.Fatalf("gotInspected = %q, want hero@actors", gotInspected)
	}

	// 2. Keyboard Shift+F10 triggers Heal and ONE Undo restores scene byte-for-byte.
	app.Key("shift+f10")
	app.Press("id:context-menu-plugin-alpha-heal")
	v, ok := ed.ComponentField("hero", "health", "hp")
	if !ok || v != 10 {
		t.Fatalf("hero hp after Heal = %v (%v), want 10", v, ok)
	}
	app.Key("meta+z")
	afterUndo, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterUndo, before) {
		t.Fatalf("ONE Undo did not restore scene byte-for-byte:\n%s\nwant:\n%s", afterUndo, before)
	}

	// 3. Error returned by Run is reported via Status.
	app.Key("shift+f10")
	app.Press("id:context-menu-plugin-alpha-group-health")
	app.Press("id:context-menu-plugin-alpha-reset")
	if !strings.Contains(ed.Status, "cannot reset now") {
		t.Fatalf("Status after failing Run = %q, want error message", ed.Status)
	}

	// 4. Scene Tree row RightClick on crate (no health component) omits alpha items and keeps beta.
	app.RightClick("id:scene-tree-row-crate")
	if app.Exists("id:context-menu-plugin-alpha-heal") || app.Exists("id:context-menu-plugin-alpha-group-health") {
		t.Fatal("crate without health must omit alpha plugin items")
	}
	if !app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("crate menu missing beta tag item")
	}
	app.Key("escape")

	// 5. 3D viewport RightClick on box3d also exposes plugin object items.
	app.Post(func() {
		ed.SetViewMode(editor.ViewMode3D)
		ed.SelectObject("box3d")
		ed.FrameSelection()
	})
	app.Settle()
	app.RightClick("id:editor-viewport")
	if !ed.ObjectContextMenuOpen() || ed.ObjectContextMenuTarget() != "box3d" {
		t.Fatalf("3D viewport RightClick did not open menu for box3d (open=%v target=%q)", ed.ObjectContextMenuOpen(), ed.ObjectContextMenuTarget())
	}
	if !app.Exists("id:context-menu-plugin-alpha-heal") || !app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("3D viewport menu missing plugin items for box3d")
	}
}

func TestPluginObjectContextMenuGuardsAndLiveDigest(t *testing.T) {
	ed, dir := newContextMenuTestEditor(t, []string{"alpha", "beta"})

	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "alpha",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "heal",
				Label:  "Heal",
				Target: editor.TargetObject,
				Action: editor.AgentEdit,
				Run:    func(ed *editor.Editor, ref editor.ContextRef) error { return nil },
			},
			{
				ID:     "peek",
				Label:  "Peek",
				Target: editor.TargetObject,
				Action: editor.AgentRead,
				Run:    func(ed *editor.Editor, ref editor.ContextRef) error { return nil },
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "beta",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{{
			ID:     "tag",
			Label:  "Tag",
			Target: editor.TargetObject,
			Action: editor.AgentEdit,
			Run:    func(ed *editor.Editor, ref editor.ContextRef) error { return nil },
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. Foreign object: mutating action disabled, read action enabled.
	app.Post(func() {
		ed.SelectObject("inherited_hero")
		ed.OpenObjectContextMenu("inherited_hero")
	})
	app.Settle()
	if app.Enabled("id:context-menu-plugin-alpha-heal") {
		t.Fatal("mutating plugin action should be disabled on foreign object")
	}
	if !app.Enabled("id:context-menu-plugin-alpha-peek") {
		t.Fatal("read plugin action should remain enabled on foreign object")
	}
	app.Post(func() { ed.CloseObjectContextMenu() })
	app.Settle()

	// 2. Agent-touched object: mutating action disabled, read action enabled.
	app.Post(func() {
		ed.SelectObject("hero")
		ed.BeginAgentStep([]string{"hero"}, "editing hero")
		ed.OpenObjectContextMenu("hero")
	})
	app.Settle()
	if app.Enabled("id:context-menu-plugin-alpha-heal") {
		t.Fatal("mutating plugin action should be disabled while agent is touching object")
	}
	if !app.Enabled("id:context-menu-plugin-alpha-peek") {
		t.Fatal("read plugin action should remain enabled while agent is touching object")
	}
	app.Post(func() { ed.EndAgentStep() })
	app.Settle()
	if !app.Enabled("id:context-menu-plugin-alpha-heal") {
		t.Fatal("mutating plugin action should re-enable after agent step finishes")
	}

	// 3. Open menu digest: unrelated rev ticks do NOT remount; toggling plugin off/on DOES update open menu.
	titleBefore := app.Find("id:context-menu-title")
	app.Post(func() {
		ed.SetShowGrid(true)
		ed.SetShowGrid(false)
	})
	app.Settle()
	if titleAfter := app.Find("id:context-menu-title"); titleAfter.ID != titleBefore.ID {
		t.Fatalf("unrelated rev ticks remounted open menu: %d -> %d", titleBefore.ID, titleAfter.ID)
	}
	if !app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("expected beta-tag in open menu before disabling beta")
	}
	app.Post(func() {
		if err := ed.SetPluginEnabled("beta", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("disabling beta should remove beta-tag from already-open menu")
	}
	app.Post(func() {
		if err := ed.SetPluginEnabled("beta", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if !app.Exists("id:context-menu-plugin-beta-tag") {
		t.Fatal("enabling beta should restore beta-tag to already-open menu")
	}

	// 4. Play closes open object context menu and blocks reopening.
	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if ed.ObjectContextMenuOpen() {
		t.Fatal("Play should close open object context menu")
	}
	if ed.OpenObjectContextMenu("hero") {
		t.Fatal("OpenObjectContextMenu should be blocked while playing")
	}
	app.Post(func() { _ = ed.Stop() })
	app.Settle()
}

func TestPluginComponentContextMenuKebabRightClickAndGuards(t *testing.T) {
	ed, dir := newContextMenuTestEditor(t, []string{"compkit"})
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "health",
		Fields: []sceneformat.Field{
			{Name: "hp", Kind: sceneformat.FieldInt, Default: 10},
			{Name: "max", Kind: sceneformat.FieldInt, Default: 10},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "patrol",
		Fields: []sceneformat.Field{
			{Name: "speed", Kind: sceneformat.FieldFloat, Default: 10.0},
		},
	})
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatal(err)
	}

	var readGot string
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "compkit",
		API:  gameplugin.APIVersion,
		ContextActions: []editor.ContextAction{
			{
				ID:     "max_hp",
				Label:  "Max HP",
				Target: editor.TargetComponent,
				Action: editor.AgentEdit,
				Applies: func(_ *editor.Editor, ref editor.ContextRef) bool {
					return ref.Component == "health"
				},
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					return ed.SetComponentField(ref.ObjectID, ref.Component, "hp", 10)
				},
			},
			{
				ID:     "inspect_comp",
				Label:  "Inspect Component",
				Target: editor.TargetComponent,
				Action: editor.AgentRead,
				Run: func(_ *editor.Editor, ref editor.ContextRef) error {
					readGot = ref.ObjectID + "." + ref.Component + "@" + ref.Layer
					return nil
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.Post(func() { ed.SelectObject("hero") })
	app.Settle()

	// 1. Kebab button on health component opens menu with Remove + both plugin items; patrol omits Max HP.
	app.Press("id:inspector-comp-health-menu")
	if !app.Exists("id:inspector-comp-health-menu-remove") ||
		!app.Exists("id:inspector-comp-menu-plugin-compkit-max_hp") ||
		!app.Exists("id:inspector-comp-menu-plugin-compkit-inspect_comp") {
		t.Fatal("health kebab menu missing expected items")
	}
	app.Press("id:inspector-comp-menu-plugin-compkit-max_hp")
	if v, ok := ed.ComponentField("hero", "health", "hp"); !ok || v != 10 {
		t.Fatalf("hero health.hp = %v (%v), want 10", v, ok)
	}
	app.Key("meta+z")
	afterUndo, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterUndo, before) {
		t.Fatalf("ONE Undo did not restore component edit byte-for-byte:\n%s\nwant:\n%s", afterUndo, before)
	}

	// 2. Right-clicking component section header opens the same component menu.
	app.RightClick("id:inspector-section-comp-patrol")
	if !app.Exists("id:inspector-comp-patrol-menu-remove") ||
		!app.Exists("id:inspector-comp-menu-plugin-compkit-inspect_comp") {
		t.Fatal("patrol header right-click menu missing expected items")
	}
	if app.Exists("id:inspector-comp-menu-plugin-compkit-max_hp") {
		t.Fatal("patrol component menu must omit health-only Max HP action")
	}
	app.Press("id:inspector-comp-menu-plugin-compkit-inspect_comp")
	if readGot != "hero.patrol@actors" {
		t.Fatalf("readGot = %q, want hero.patrol@actors", readGot)
	}

	// 3. Built-in Remove inside component menu removes the component and ONE Undo puts it back.
	app.Press("id:inspector-comp-patrol-menu")
	app.Press("id:inspector-comp-patrol-menu-remove")
	if app.Exists("id:inspector-section-comp-patrol") {
		t.Fatal("patrol section still exists after menu Remove")
	}
	app.Key("meta+z")
	if !app.Exists("id:inspector-section-comp-patrol") {
		t.Fatal("ONE Undo did not restore removed component")
	}

	// 4. Foreign object component menu disables mutating actions and keeps AgentRead enabled.
	app.Post(func() { ed.SelectObject("inherited_hero") })
	app.Settle()
	app.Press("id:inspector-comp-health-menu")
	if app.Enabled("id:inspector-comp-menu-plugin-compkit-max_hp") {
		t.Fatal("mutating component action should be disabled on foreign object")
	}
	if !app.Enabled("id:inspector-comp-menu-plugin-compkit-inspect_comp") {
		t.Fatal("read component action should remain enabled on foreign object")
	}
	app.Key("escape")

	// 5. Playing disables mutating component actions and keeps AgentRead enabled.
	app.Post(func() {
		ed.SelectObject("hero")
		_ = ed.Play()
	})
	app.Settle()
	app.Press("id:inspector-comp-health-menu")
	if app.Enabled("id:inspector-comp-menu-plugin-compkit-max_hp") {
		t.Fatal("mutating component action should be disabled while playing")
	}
	if !app.Enabled("id:inspector-comp-menu-plugin-compkit-inspect_comp") {
		t.Fatal("read component action should remain enabled while playing")
	}
	app.Post(func() { _ = ed.Stop() })
	app.Settle()
}

func TestPluginFileAndLayerContextMenusAndL10n(t *testing.T) {
	ed, dir := newContextMenuTestEditor(t, []string{"kit"})

	var gotFile, gotLayer string
	enYAML := []byte("version: 1\nlocale: en\nstrings:\n  ctx.group: Tools\n  ctx.file: Inspect File\n  ctx.layer: Rename To Tagged\n")
	zhYAML := []byte("version: 1\nlocale: zh\nstrings:\n  ctx.group: 工具\n  ctx.file: 检查文件\n  ctx.layer: 重命名为已标记\n")

	if err := ed.RegisterPlugin(editor.Plugin{
		Name:       "kit",
		API:        gameplugin.APIVersion,
		LocaleYAML: [][]byte{enYAML, zhYAML},
		ContextActions: []editor.ContextAction{
			{
				ID:       "inspect_file",
				Label:    "Inspect File",
				LabelKey: "ctx.file",
				Group:    "Tools",
				GroupKey: "ctx.group",
				Target:   editor.TargetFile,
				Action:   editor.AgentRead,
				Applies: func(_ *editor.Editor, ref editor.ContextRef) bool {
					return strings.HasSuffix(ref.File, ".scene.yaml")
				},
				Run: func(_ *editor.Editor, ref editor.ContextRef) error {
					gotFile = ref.File
					return nil
				},
			},
			{
				ID:       "rename_layer",
				Label:    "Rename To Tagged",
				LabelKey: "ctx.layer",
				Target:   editor.TargetLayer,
				Action:   editor.AgentEdit,
				Run: func(ed *editor.Editor, ref editor.ContextRef) error {
					gotLayer = ref.Layer
					return ed.RenameLayer(ref.Layer, ref.Layer+"_tagged")
				},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()

	before, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	// 1. Files panel: game.yaml omits scene-only action; scenes/main.scene.yaml shows localized submenu & item.
	openFileBrowserInUI(app, ed)
	app.RightClick("id:files-row-game.yaml")
	if app.Exists("id:files-ctx-plugin-kit-group-tools") || app.Exists("id:files-ctx-plugin-kit-inspect_file") {
		t.Fatal("game.yaml should omit scene-only TargetFile plugin action")
	}
	app.Key("escape")

	app.RightClick("id:files-row-scenes/main.scene.yaml")
	if !app.Exists("id:files-ctx-plugin-kit-group-tools") {
		t.Fatal("scenes/main.scene.yaml missing localized Tools submenu")
	}
	app.Press("id:files-ctx-plugin-kit-group-tools")
	if !app.Exists("id:files-ctx-plugin-kit-inspect_file") {
		t.Fatal("Tools submenu missing inspect_file")
	}
	app.Press("id:files-ctx-plugin-kit-inspect_file")
	if gotFile != "scenes/main.scene.yaml" {
		t.Fatalf("gotFile = %q, want scenes/main.scene.yaml", gotFile)
	}

	// Switch to zh and verify localized group and label in Files menu.
	app.Post(func() { _ = ed.SetLanguage("zh") })
	app.Settle()
	app.RightClick("id:files-row-scenes/main.scene.yaml")
	if got := allText(app.Find("id:files-ctx-plugin-kit-group-工具")); !strings.Contains(got, "工具") {
		t.Fatalf("zh group text = %q, want 工具", got)
	}
	app.Press("id:files-ctx-plugin-kit-group-工具")
	if got := allText(app.Find("id:files-ctx-plugin-kit-inspect_file")); !strings.Contains(got, "检查文件") {
		t.Fatalf("zh item text = %q, want 检查文件", got)
	}
	app.Key("escape")
	app.Post(func() { _ = ed.SetLanguage("en") })
	app.Settle()

	// 2. Layers panel: RightClick layer row runs TargetLayer action and ONE Undo reverts it.
	openLayersPanelInUI(app, ed)
	app.RightClick("id:layers-row-actors")
	if !app.Exists("id:layers-ctx-plugin-kit-rename_layer") {
		t.Fatal("layers menu missing layers-ctx-plugin-kit-rename_layer")
	}
	app.Press("id:layers-ctx-plugin-kit-rename_layer")
	if gotLayer != "actors" {
		t.Fatalf("gotLayer = %q, want actors", gotLayer)
	}
	if !app.Exists("id:layers-row-actors_tagged") {
		t.Fatal("layer was not renamed to actors_tagged")
	}
	app.Key("meta+z")
	afterUndo, err := ed.SaveYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterUndo, before) {
		t.Fatalf("ONE Undo did not restore layer rename byte-for-byte:\n%s\nwant:\n%s", afterUndo, before)
	}

	// 3. Playing disables mutating layer action; disabling plugin removes items from both menus.
	app.Post(func() { _ = ed.Play() })
	app.Settle()
	app.RightClick("id:layers-row-actors")
	if app.Enabled("id:layers-ctx-plugin-kit-rename_layer") {
		t.Fatal("mutating layer action should be disabled while playing")
	}
	app.Key("escape")
	app.Post(func() {
		_ = ed.Stop()
		if err := ed.SetPluginEnabled("kit", false); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	app.RightClick("id:layers-row-actors")
	if app.Exists("id:layers-ctx-plugin-kit-rename_layer") {
		t.Fatal("disabled plugin should not show layer context menu item")
	}
	app.Key("escape")
	app.RightClick("id:files-row-scenes/main.scene.yaml")
	if app.Exists("id:files-ctx-plugin-kit-group-tools") {
		t.Fatal("disabled plugin should not show file context menu item")
	}
}

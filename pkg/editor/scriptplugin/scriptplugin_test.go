package scriptplugin_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/scriptplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const gameYAML = `version: 2
name: Demo
id: dev.example.demo
appVersion: 1.0.0
window:
  width: 640
  height: 360
autoload:
  mainScene: room
  scenes:
    - name: room
      path: scenes/room.yaml
`

func sceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Room",
		VirtualWidth:  160,
		VirtualHeight: 120,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Name: "Hero", X: 13, Y: 21, Components: map[string]any{"health": map[string]any{"hp": 3}}},
				{ID: "slime", X: 30, Y: 2},
			},
		}},
	}
}

// writeProject writes a project whose game.yaml turns on the named plugins, and returns its directory.
func writeProject(t *testing.T, plugins ...string) string {
	t.Helper()
	dir := t.TempDir()
	scene, err := sceneformat.Encode(sceneDoc())
	if err != nil {
		t.Fatal(err)
	}
	data := gameYAML
	if len(plugins) > 0 {
		data += "plugins:\n"
		for _, p := range plugins {
			data += "  - name: " + p + "\n    module: dev.example/demo\n"
		}
	}
	files := map[string]string{
		project.FileName:     data,
		project.NSGoFileName: "name: Demo\nid: dev.example.demo\nversion: 1.0.0\ndev:\n  target: native\n",
		"scenes/room.yaml":   string(scene),
	}
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// manifest returns a version 2 editor-target mod.yaml with capabilities.
func manifest(id, caps string) string {
	return "manifestVersion: 2\nid: " + id + "\nname: " + id + "\nversion: 1.0.0\ntarget: editor\nentry: plugin.ts\ncapabilities: [" + caps + "]\n"
}

const tidyScript = `import { registerCommand, registerContextAction, selection, object, component, setComponentField, moveObject } from "editor";

registerCommand("snap", "Snap to grid", () => {
	for (const id of selection()) {
		const o = object(id);
		moveObject(id, Math.round(o.x / 8) * 8, Math.round(o.y / 8) * 8);
	}
});

registerCommand("heal", "Heal", () => {
	for (const id of selection()) {
		const c = component(id, "health");
		if (c) setComponentField(id, "health", "hp", c.hp + 1);
	}
});

registerContextAction("object", "home", "Move home", (ref) => {
	moveObject(ref.objectId, 0, 0);
});
`

type fixture struct {
	app  *nsgotest.App
	ed   *editor.Editor
	host *scriptplugin.Host
	err  error
}

// start opens a project listing plugins and loads the script plugins of fsys into its editor; view, when set, renders the editor.
func start(t *testing.T, fsys fstest.MapFS, view bool, plugins ...string) *fixture {
	t.Helper()
	f := &fixture{}
	dir := writeProject(t, plugins...)
	opts := []nsgotest.Option{}
	if view {
		opts = append(opts, nsgotest.Size(1400, 900))
	}
	f.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ed, err := editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		f.ed = ed
		f.host = scriptplugin.New(cx, ed, scriptplugin.Options{})
		f.err = f.host.Load(fsys)
		if view {
			return editor.EditorView(cx, ed)
		}
		return core.View{}
	}, opts...)
	return f
}

// do runs fn on the engine's goroutine and waits for it.
func (f *fixture) do(fn func()) {
	f.app.Post(fn)
	f.app.Settle()
}

func position(t *testing.T, ed *editor.Editor, id string) (float32, float32) {
	t.Helper()
	obj, _ := ed.FindResolvedObject(id)
	if obj == nil {
		t.Fatalf("object %q is missing", id)
	}
	return obj.X, obj.Y
}

func TestCommandsEditThroughOneUndoableStep(t *testing.T) {
	f := start(t, fstest.MapFS{
		"tidy/mod.yaml":  {Data: []byte(manifest("dev.example.tidy", "editor.command, editor.contextAction, scene.read, scene.edit"))},
		"tidy/plugin.ts": {Data: []byte(tidyScript)},
	}, false, "tidy")
	if f.err != nil {
		t.Fatalf("Load: %v", f.err)
	}
	if got := f.host.Plugins(); !reflect.DeepEqual(got, []string{"tidy"}) {
		t.Fatalf("Plugins = %v", got)
	}
	f.do(func() {
		if got := f.ed.ActivePlugins(); !reflect.DeepEqual(got, []string{"tidy"}) {
			t.Fatalf("ActivePlugins = %v, want [tidy]", got)
		}
		cmd, ok := f.ed.Command("plugin.tidy.snap")
		if !ok || cmd.Label != "Snap to grid" {
			t.Fatalf("Command(plugin.tidy.snap) = %+v, %v", cmd, ok)
		}
		f.ed.SelectObjects([]string{"hero", "slime"})
		before := f.ed.History.Len()
		if err := f.ed.ExecuteCommand("plugin.tidy.snap"); err != nil {
			t.Fatal(err)
		}
		if x, y := position(t, f.ed, "hero"); x != 16 || y != 24 {
			t.Fatalf("hero at %v,%v, want 16,24", x, y)
		}
		if x, y := position(t, f.ed, "slime"); x != 32 || y != 0 {
			t.Fatalf("slime at %v,%v, want 32,0", x, y)
		}
		if got := f.ed.History.Len(); got != before+1 {
			t.Fatalf("the command added %d history entries, want 1", got-before)
		}
		if !f.ed.Undo() {
			t.Fatal("Undo returned false")
		}
		if x, y := position(t, f.ed, "hero"); x != 13 || y != 21 {
			t.Fatalf("after Undo hero at %v,%v, want 13,21", x, y)
		}
		if x, y := position(t, f.ed, "slime"); x != 30 || y != 2 {
			t.Fatalf("after Undo slime at %v,%v, want 30,2", x, y)
		}
		if !f.ed.Redo() {
			t.Fatal("Redo returned false")
		}
		if x, _ := position(t, f.ed, "slime"); x != 32 {
			t.Fatalf("after Redo slime x = %v, want 32", x)
		}

		f.ed.SelectObjects([]string{"hero"})
		if err := f.ed.ExecuteCommand("plugin.tidy.heal"); err != nil {
			t.Fatal(err)
		}
		if v, _ := f.ed.ComponentField("hero", "health", "hp"); v != float64(4) && v != int64(4) && v != 4 {
			t.Fatalf("hero hp = %#v, want 4", v)
		}

		actions := f.ed.PluginContextActions("tidy")
		if len(actions) != 1 || actions[0].Target != editor.TargetObject || actions[0].Action != editor.AgentEdit {
			t.Fatalf("context actions = %+v", actions)
		}
		if err := actions[0].Run(f.ed, editor.ContextRef{ObjectID: "slime", Layer: "actors"}); err != nil {
			t.Fatal(err)
		}
		if x, y := position(t, f.ed, "slime"); x != 0 || y != 0 {
			t.Fatalf("slime at %v,%v after the context action, want 0,0", x, y)
		}
		f.ed.Undo()
		if x, _ := position(t, f.ed, "slime"); x != 32 {
			t.Fatalf("after Undo slime x = %v, want 32", x)
		}
	})
}

func TestComponentReturnsACopyAReadOnlyPluginCannotWrite(t *testing.T) {
	f := start(t, fstest.MapFS{
		"peek/mod.yaml": {Data: []byte(manifest("dev.example.peek", "editor.command, scene.read"))},
		"peek/plugin.ts": {Data: []byte(`import { registerCommand, component } from "editor";

registerCommand("zero", "Zero", () => {
	const c = component("hero", "health");
	c.hp = 0;
	c.extra = 1;
});
`)},
	}, false, "peek")
	if f.err != nil {
		t.Fatalf("Load: %v", f.err)
	}
	f.do(func() {
		before := f.ed.History.Len()
		if err := f.ed.ExecuteCommand("plugin.peek.zero"); err != nil {
			t.Fatal(err)
		}
		if v, _ := f.ed.ComponentField("hero", "health", "hp"); v != float64(3) && v != int64(3) && v != 3 {
			t.Fatalf("hero hp = %#v after a scene.read plugin wrote to component(), want 3", v)
		}
		if v, ok := f.ed.ComponentField("hero", "health", "extra"); ok {
			t.Fatalf("hero health gained extra = %#v from a scene.read plugin", v)
		}
		if got := f.ed.History.Len(); got != before {
			t.Fatalf("the command added %d history entries, want 0", got-before)
		}
	})
}

func TestFaultingScriptTurnsOnlyItsPluginOff(t *testing.T) {
	f := start(t, fstest.MapFS{
		"tidy/mod.yaml":  {Data: []byte(manifest("dev.example.tidy", "editor.command, editor.contextAction, scene.read, scene.edit"))},
		"tidy/plugin.ts": {Data: []byte(tidyScript)},
		"boom/mod.yaml":  {Data: []byte(manifest("dev.example.boom", "editor.command, scene.edit"))},
		"boom/plugin.ts": {Data: []byte(`import { registerCommand, moveObject } from "editor";
registerCommand("go", "Go", () => {
	moveObject("hero", 100, 100);
	throw new Error("kaboom");
});
`)},
		"peek/mod.yaml": {Data: []byte(manifest("dev.example.peek", "editor.command, scene.read"))},
		"peek/plugin.ts": {Data: []byte(`import { registerCommand, moveObject } from "editor";
registerCommand("go", "Go", () => moveObject("hero", 1, 1));
`)},
	}, false, "tidy", "boom", "peek")
	if f.err != nil {
		t.Fatalf("Load: %v", f.err)
	}
	f.do(func() {
		before := f.ed.History.Len()
		err := f.ed.ExecuteCommand("plugin.boom.go")
		if err == nil || !strings.Contains(err.Error(), "kaboom") {
			t.Fatalf("ExecuteCommand(plugin.boom.go) = %v, want the script's error", err)
		}
		if x, y := position(t, f.ed, "hero"); x != 13 || y != 21 {
			t.Fatalf("the faulting command's edit stayed: hero at %v,%v", x, y)
		}
		if f.ed.History.Len() != before {
			t.Fatal("the faulting command left a history entry")
		}
		if f.ed.PluginEnabled("boom") {
			t.Fatal("the faulting plugin is still on")
		}
		if !strings.Contains(f.ed.Status, "kaboom") {
			t.Fatalf("Status = %q, want the script's error", f.ed.Status)
		}
		if f.host.Err("boom") == nil {
			t.Fatal("Err(boom) = nil")
		}
		if f.ed.Project.FindPlugin("boom") == nil {
			t.Fatal("the fault removed the plugin from game.yaml")
		}

		// A plugin without scene.edit cannot move objects: the call throws and faults that plugin alone.
		err = f.ed.ExecuteCommand("plugin.peek.go")
		if err == nil || !errors.Is(err, modding.ErrPermission) && !strings.Contains(err.Error(), "scene.edit") {
			t.Fatalf("ExecuteCommand(plugin.peek.go) = %v, want a scene.edit permission error", err)
		}
		if f.ed.PluginEnabled("peek") {
			t.Fatal("the plugin that was refused scene.edit is still on")
		}

		if got := f.ed.ActivePlugins(); !reflect.DeepEqual(got, []string{"tidy"}) {
			t.Fatalf("ActivePlugins = %v, want [tidy]", got)
		}
		f.ed.SelectObjects([]string{"hero"})
		if err := f.ed.ExecuteCommand("plugin.tidy.snap"); err != nil {
			t.Fatalf("a healthy plugin stopped working: %v", err)
		}
	})
}

func TestReloadReplacesContributionsAndRetriesAFailedScript(t *testing.T) {
	fsys := fstest.MapFS{
		"tidy/mod.yaml":  {Data: []byte(manifest("dev.example.tidy", "editor.command, scene.read, scene.edit"))},
		"tidy/plugin.ts": {Data: []byte(`import { registerCommand, moveObject } from "editor"; registerCommand("one", "One", () => moveObject("hero", 1, 1));`)},
	}
	f := start(t, fsys, false, "tidy")
	if f.err != nil {
		t.Fatalf("Load: %v", f.err)
	}
	f.do(func() {
		if err := f.ed.MoveObject("slime", 5, 5); err != nil {
			t.Fatal(err)
		}
		entries := f.ed.History.Len()

		fsys["tidy/plugin.ts"] = &fstest.MapFile{Data: []byte(`import { registerCommand, moveObject } from "editor"; registerCommand("two", "Two", () => moveObject("hero", 2, 2));`)}
		if err := f.host.Reload("tidy"); err != nil {
			t.Fatal(err)
		}
		if _, ok := f.ed.Command("plugin.tidy.one"); ok {
			t.Fatal("the removed command is still registered")
		}
		if err := f.ed.ExecuteCommand("plugin.tidy.two"); err != nil {
			t.Fatal(err)
		}
		if x, _ := position(t, f.ed, "hero"); x != 2 {
			t.Fatalf("hero x = %v, want 2", x)
		}
		if f.ed.History.Len() != entries+1 {
			t.Fatalf("history has %d entries, want the %d before the reload and the command's", f.ed.History.Len(), entries)
		}

		// A script that fails to load leaves the plugin registered, off and empty, until a reload succeeds.
		fsys["tidy/plugin.ts"] = &fstest.MapFile{Data: []byte(`throw new Error("broken");`)}
		if err := f.host.Reload("tidy"); err == nil {
			t.Fatal("Reload of a broken script succeeded")
		}
		if f.ed.PluginEnabled("tidy") {
			t.Fatal("the broken plugin is on")
		}
		if _, ok := f.ed.Command("plugin.tidy.two"); ok {
			t.Fatal("the broken plugin kept its command")
		}

		// A mod.yaml that no longer validates is refused and the running version stays.
		fsys["tidy/plugin.ts"] = &fstest.MapFile{Data: []byte(`import { registerCommand } from "editor"; registerCommand("three", "Three", () => {});`)}
		if err := f.host.Reload("tidy"); err != nil {
			t.Fatal(err)
		}
		if !f.ed.PluginEnabled("tidy") || f.host.Err("tidy") != nil {
			t.Fatalf("a fixed script did not turn the plugin back on: %v", f.host.Err("tidy"))
		}
		fsys["tidy/mod.yaml"] = &fstest.MapFile{Data: []byte(manifest("dev.example.tidy", "editor.command") + "bogus: 1\n")}
		if err := f.host.Reload("tidy"); err == nil {
			t.Fatal("Reload accepted an unknown mod.yaml field")
		}
		if _, ok := f.ed.Command("plugin.tidy.three"); !ok || !f.ed.PluginEnabled("tidy") {
			t.Fatal("a refused mod.yaml stopped the running version")
		}
	})
}

func TestLoadRefusesBadPluginsAlone(t *testing.T) {
	f := start(t, fstest.MapFS{
		"tidy/mod.yaml":       {Data: []byte(manifest("dev.example.tidy", "editor.command"))},
		"tidy/plugin.ts":      {Data: []byte(`import { registerCommand } from "editor"; registerCommand("ok", "OK", () => {});`)},
		"game-mod/mod.yaml":   {Data: []byte("manifestVersion: 2\nid: dev.example.gamemod\nname: Game\nversion: 1.0.0\nentry: mod.ts\n")},
		"game-mod/mod.ts":     {Data: []byte(``)},
		"Bad_Name/mod.yaml":   {Data: []byte(manifest("dev.example.badname", "editor.command"))},
		"Bad_Name/plugin.ts":  {Data: []byte(``)},
		"eager/mod.yaml":      {Data: []byte(manifest("dev.example.eager", "scene.edit"))},
		"eager/plugin.ts":     {Data: []byte(`import { deleteObject } from "editor"; deleteObject("hero");`)},
		"dock/mod.yaml":       {Data: []byte(manifest("dev.example.dock", "editor.panel"))},
		"dock/plugin.ts":      {Data: []byte(`import { registerPanel } from "editor"; registerPanel("p", "P", "top", () => null);`)},
		"ungranted/mod.yaml":  {Data: []byte(manifest("dev.example.ungranted", "scene.read"))},
		"ungranted/plugin.ts": {Data: []byte(`import { registerCommand } from "editor"; registerCommand("x", "X", () => {});`)},
	}, false, "tidy", "game-mod", "eager", "dock", "ungranted")
	if f.err == nil {
		t.Fatal("Load reported no failures")
	}
	for _, want := range []string{"Bad_Name", "targets game", "eager", "top", "editor.command"} {
		if !strings.Contains(f.err.Error(), want) {
			t.Errorf("Load error does not mention %q:\n%v", want, f.err)
		}
	}
	if !errors.Is(f.err, modding.ErrWrongTarget) {
		t.Errorf("Load error does not match ErrWrongTarget: %v", f.err)
	}
	f.do(func() {
		if got := f.ed.ActivePlugins(); !reflect.DeepEqual(got, []string{"tidy"}) {
			t.Fatalf("ActivePlugins = %v, want only the healthy plugin", got)
		}
		if x, _ := position(t, f.ed, "hero"); x != 13 {
			t.Fatal("a script edited the scene while it loaded")
		}
		for _, name := range []string{"game-mod", "eager", "dock", "ungranted"} {
			if f.host.Err(name) == nil {
				t.Errorf("Err(%s) = nil", name)
			}
			if !slices.Contains(f.ed.RegisteredPlugins(), name) {
				t.Errorf("failed plugin %s is not registered, so game.yaml would report it missing", name)
			}
		}
		if err := f.host.Load(fstest.MapFS{}); err == nil {
			t.Fatal("a second Load succeeded")
		}
	})
}

func TestPanelRendersTheScriptView(t *testing.T) {
	f := start(t, fstest.MapFS{
		"tidy/mod.yaml": {Data: []byte(strings.Replace(manifest("dev.example.tidy", "editor.panel, scene.read"), "plugin.ts", "plugin.tsx", 1))},
		"tidy/plugin.tsx": {Data: []byte(`import { Text } from "nsgo";
import { registerPanel, selection } from "editor";
registerPanel("info", "Info", "right", () => <Text testID="tidy-info">{"selected " + selection().length}</Text>);
`)},
	}, true, "tidy")
	if f.err != nil {
		t.Fatalf("Load: %v", f.err)
	}
	f.app.Settle()
	if !f.app.Exists("id:plugin-panel-tidy-info") {
		t.Fatal("the script's panel is not docked")
	}
	if got := f.app.Find("id:tidy-info").Text; got != "selected 0" {
		t.Fatalf("panel text = %q, want selected 0", got)
	}
	f.do(func() { f.ed.SelectObjects([]string{"hero", "slime"}) })
	if got := f.app.Find("id:tidy-info").Text; got != "selected 2" {
		t.Fatalf("panel text after selecting = %q, want selected 2", got)
	}
}

func TestWriteDTSDeclaresTheEditorModule(t *testing.T) {
	dir := t.TempDir()
	if err := scriptplugin.WriteDTS(dir); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "editor.d.ts"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"registerPanel", "registerCommand", "registerContextAction", "selection", "object", "component", "setComponentField", "moveObject", "deleteObject", "scene.edit"} {
		if !strings.Contains(string(data), name) {
			t.Errorf("editor.d.ts does not declare %s:\n%s", name, data)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "game.d.ts")); err != nil {
		t.Fatal(err)
	}
}

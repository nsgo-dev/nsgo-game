package scriptplugin_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/scriptplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func writeScriptPluginFile(t *testing.T, projectDir, pluginName, relPath, content string) string {
	t.Helper()
	p := filepath.Join(projectDir, filepath.FromSlash(scriptplugin.Dir), pluginName, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// writeScriptProject writes a project whose game.yaml enables script plugins with no module field.
func writeScriptProject(t *testing.T, plugins ...string) string {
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
			data += "  - name: " + p + "\n"
		}
	}
	files := map[string]string{
		project.FileName:     data,
		project.NSGoFileName: "name: Demo\nid: dev.example.demo\nversion: 1.0.0\ndev:\n  target: native\n",
		"scenes/room.yaml":   string(scene),
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRequireConsentGatesScriptExecutionAndEscalation(t *testing.T) {
	dir := writeScriptProject(t, "tidy")
	settingsPath := filepath.Join(t.TempDir(), "editor.yaml")
	writeScriptPluginFile(t, dir, "tidy", "mod.yaml", manifest("dev.example.tidy", "editor.command, scene.read"))
	writeScriptPluginFile(t, dir, "tidy", "plugin.ts", `import { registerCommand } from "editor";
registerCommand("ping", "Ping", () => {});
`)

	var ed *editor.Editor
	var host *scriptplugin.Host
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.LoadSettings(settingsPath); err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		host = scriptplugin.New(cx, ed, scriptplugin.Options{RequireConsent: true})
		if err := host.LoadProject(dir); err != nil {
			t.Fatal(err)
		}
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 800))

	app.Settle()
	// Before consent: the script has not executed and the consent dialog is open.
	if ed.PluginEnabled("tidy") {
		t.Fatal("unconsented script plugin is enabled")
	}
	if _, ok := ed.Command("plugin.tidy.ping"); ok {
		t.Fatal("unconsented script registered a command before consent")
	}
	if !ed.PluginConsentOpen() {
		t.Fatal("consent dialog did not open for unconsented script plugin")
	}
	if !app.Exists("id:plugin-consent-cap-editor.command") || !app.Exists("id:plugin-consent-cap-scene.read") {
		t.Fatal("consent dialog missing requested capabilities")
	}

	// Approving consent saves editor.yaml (not game.yaml), executes the script, and enables the plugin.
	gameYAMLBefore, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	app.Press("id:plugin-consent-allow")
	app.Settle()

	if !ed.PluginEnabled("tidy") {
		t.Fatal("plugin did not enable after consent")
	}
	if _, ok := ed.Command("plugin.tidy.ping"); !ok {
		t.Fatal("command did not register after consent")
	}
	gameYAMLAfter, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if string(gameYAMLBefore) != string(gameYAMLAfter) {
		t.Fatal("approving consent modified game.yaml")
	}
	savedSettings, err := editor.LoadEditorSettings(settingsPath)
	if err != nil {
		t.Fatalf("LoadEditorSettings: %v", err)
	}
	if len(savedSettings.ScriptPluginConsent) != 1 || !reflect.DeepEqual(savedSettings.ScriptPluginConsent[0].Capabilities, []string{"editor.command", "scene.read"}) {
		t.Fatalf("saved consent = %+v", savedSettings.ScriptPluginConsent)
	}

	// Escalating capabilities on reload (adding scene.edit) unloads and re-prompts without running the new script.
	writeScriptPluginFile(t, dir, "tidy", "mod.yaml", manifest("dev.example.tidy", "editor.command, scene.read, scene.edit"))
	writeScriptPluginFile(t, dir, "tidy", "plugin.ts", `import { registerCommand, moveObject } from "editor";
registerCommand("nudge", "Nudge", () => moveObject("hero", 99, 99));
`)
	app.Post(func() {
		if err := host.Reload("tidy"); err != nil {
			t.Error(err)
		}
	})
	app.Settle()

	if ed.PluginEnabled("tidy") {
		t.Fatal("plugin stayed enabled after capability escalation without new consent")
	}
	if _, ok := ed.Command("plugin.tidy.nudge"); ok {
		t.Fatal("escalated script ran before new consent")
	}
	if !ed.PluginConsentOpen() || !app.Exists("id:plugin-consent-cap-scene.edit") {
		t.Fatal("consent dialog did not open for escalated scene.edit capability")
	}

	app.Press("id:plugin-consent-allow")
	app.Settle()
	if !ed.PluginEnabled("tidy") {
		t.Fatal("plugin did not enable after approving escalated capability")
	}
	app.Post(func() {
		if err := ed.ExecuteCommand("plugin.tidy.nudge"); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if x, y := position(t, ed, "hero"); x != 99 || y != 99 {
		t.Fatalf("hero = %v,%v after escalated command, want 99,99", x, y)
	}

	// Reopening the project with the saved editor.yaml enables the plugin immediately with no consent prompt.
	var ed2 *editor.Editor
	app2 := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed2, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed2.LoadSettings(settingsPath); err != nil {
			t.Fatal(err)
		}
		if err := ed2.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		h2 := scriptplugin.New(cx, ed2, scriptplugin.Options{RequireConsent: true})
		if err := h2.LoadProject(dir); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})
	app2.Settle()
	if ed2.PluginConsentOpen() {
		t.Fatal("previously consented plugin prompted again on reopen")
	}
	if !ed2.PluginEnabled("tidy") {
		t.Fatal("previously consented plugin did not enable automatically on reopen")
	}

	// Escalating capabilities on disk while the consent dialog is open (before Allow) must not execute the unconsented capability.
	dirEsc := writeScriptProject(t, "esc")
	escSettings := filepath.Join(t.TempDir(), "esc-editor.yaml")
	writeScriptPluginFile(t, dirEsc, "esc", "mod.yaml", manifest("dev.example.esc", "editor.command"))
	writeScriptPluginFile(t, dirEsc, "esc", "plugin.ts", `import { registerCommand } from "editor";
registerCommand("go", "Go", () => {});
`)
	var edEsc *editor.Editor
	appEsc := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		edEsc, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := edEsc.LoadSettings(escSettings); err != nil {
			t.Fatal(err)
		}
		if err := edEsc.OpenProject(dirEsc); err != nil {
			t.Fatal(err)
		}
		h := scriptplugin.New(cx, edEsc, scriptplugin.Options{RequireConsent: true})
		if err := h.LoadProject(dirEsc); err != nil {
			t.Fatal(err)
		}
		return editor.EditorView(cx, edEsc)
	}, nsgotest.Size(1200, 800))
	appEsc.Settle()
	if !edEsc.PluginConsentOpen() {
		t.Fatal("initial consent dialog did not open")
	}
	// Escalate mod.yaml before the user clicks Allow on the initial prompt.
	writeScriptPluginFile(t, dirEsc, "esc", "mod.yaml", manifest("dev.example.esc", "editor.command, scene.edit"))
	appEsc.Press("id:plugin-consent-allow")
	appEsc.Settle()
	if edEsc.PluginEnabled("esc") {
		t.Fatal("plugin enabled despite mod.yaml escalating capabilities before Allow")
	}
	if !edEsc.PluginConsentOpen() || !appEsc.Exists("id:plugin-consent-cap-scene.edit") {
		t.Fatal("consent dialog did not re-open for newly added scene.edit capability")
	}
	appEsc.Press("id:plugin-consent-allow")
	appEsc.Settle()
	if !edEsc.PluginEnabled("esc") {
		t.Fatal("plugin did not enable after approving escalated capability")
	}
}

func TestWatchProjectHotReloadsPanelCommandsAndKeepsHistory(t *testing.T) {
	dir := writeScriptProject(t, "tidy")
	writeScriptPluginFile(t, dir, "tidy", "mod.yaml", strings.Replace(manifest("dev.example.tidy", "editor.panel, editor.command, scene.read, scene.edit"), "plugin.ts", "plugin.tsx", 1))
	writeScriptPluginFile(t, dir, "tidy", "plugin.tsx", `import { Text } from "nsgo";
import { registerPanel, registerCommand, moveObject } from "editor";
registerPanel("info", "Info", "right", () => <Text testID="tidy-banner">v1</Text>);
registerCommand("step", "Step", () => moveObject("hero", 20, 20));
`)

	var ed *editor.Editor
	var reloads atomic.Int32
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		h := scriptplugin.New(cx, ed, scriptplugin.Options{})
		if err := h.LoadProject(dir); err != nil {
			t.Fatal(err)
		}
		h.WatchProject(dir, func(name string, err error) {
			if name == "tidy" && err == nil {
				reloads.Add(1)
			}
		}, hotreload.WithPollInterval(20*time.Millisecond), hotreload.WithDebounce(0))
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))

	app.Settle()
	if got := app.Find("id:tidy-banner").Text; got != "v1" {
		t.Fatalf("initial panel text = %q, want v1", got)
	}

	// Make an edit before hot reload so we can verify undo history survives reload.
	var historyBefore int
	app.Post(func() {
		if err := ed.MoveObject("slime", 44, 55); err != nil {
			t.Error(err)
		}
		historyBefore = ed.History.Len()
	})
	app.Settle()

	// Edit plugin.tsx on disk and wait for WatchProject to reload it.
	writeScriptPluginFile(t, dir, "tidy", "plugin.tsx", `import { Text } from "nsgo";
import { registerPanel, registerCommand, moveObject } from "editor";
registerPanel("info", "Info", "right", () => <Text testID="tidy-banner">v2</Text>);
registerCommand("jump", "Jump", () => moveObject("hero", 64, 64));
`)

	app.WaitUntil(5*time.Second, func() bool {
		return reloads.Load() >= 1
	})
	app.Settle()

	if got := app.Find("id:tidy-banner").Text; got != "v2" {
		t.Fatalf("reloaded panel text = %q, want v2", got)
	}
	app.Post(func() {
		if _, ok := ed.Command("plugin.tidy.step"); ok {
			t.Error("old command plugin.tidy.step survived hot reload")
		}
		if err := ed.ExecuteCommand("plugin.tidy.jump"); err != nil {
			t.Errorf("new command plugin.tidy.jump failed: %v", err)
		}
		if ed.History.Len() != historyBefore+1 {
			t.Errorf("history len = %d, want %d", ed.History.Len(), historyBefore+1)
		}
		if !ed.Undo() {
			t.Error("could not undo post-reload edit")
		} else if !ed.Undo() {
			t.Error("could not undo pre-reload edit")
		}
	})
	app.Settle()
	if x, y := position(t, ed, "slime"); x != 30 || y != 2 {
		t.Fatalf("pre-reload undo failed: slime at %v,%v, want 30,2", x, y)
	}
}

func TestWatchDevReloadsFromGameDevEnv(t *testing.T) {
	dir := writeScriptProject(t, "tidy")
	writeScriptPluginFile(t, dir, "tidy", "mod.yaml", manifest("dev.example.tidy", "editor.command, scene.edit"))
	writeScriptPluginFile(t, dir, "tidy", "plugin.ts", `import { registerCommand, moveObject } from "editor";
registerCommand("go", "Go", () => moveObject("hero", 10, 10));
`)

	pluginsDir := filepath.Join(dir, filepath.FromSlash(scriptplugin.Dir))
	t.Setenv(hotreload.EditorPluginsDirEnv, pluginsDir)
	if got := hotreload.DevEditorPluginsDir(); got != pluginsDir {
		t.Fatalf("DevEditorPluginsDir = %q, want %q", got, pluginsDir)
	}

	var ed *editor.Editor
	var reloaded atomic.Bool
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(dir); err != nil {
			t.Fatal(err)
		}
		h := scriptplugin.New(cx, ed, scriptplugin.Options{})
		if err := h.LoadProject(dir); err != nil {
			t.Fatal(err)
		}
		w := h.WatchDev(func(name string, err error) {
			if name == "tidy" && err == nil {
				reloaded.Store(true)
			}
		}, hotreload.WithPollInterval(20*time.Millisecond), hotreload.WithDebounce(0))
		if w == nil {
			t.Fatal("WatchDev returned nil under NSGO_GAME_EDITOR_PLUGINS")
		}
		return core.View{}
	})
	app.Settle()

	writeScriptPluginFile(t, dir, "tidy", "plugin.ts", `import { registerCommand, moveObject } from "editor";
registerCommand("go", "Go", () => moveObject("hero", 77, 88));
`)
	app.WaitUntil(5*time.Second, reloaded.Load)
	app.Post(func() {
		if err := ed.ExecuteCommand("plugin.tidy.go"); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if x, y := position(t, ed, "hero"); x != 77 || y != 88 {
		t.Fatalf("hero = %v,%v after WatchDev reload, want 77,88", x, y)
	}
}

func TestAttachFollowsProjectSwitches(t *testing.T) {
	dirA := writeScriptProject(t, "alpha")
	writeScriptPluginFile(t, dirA, "alpha", "mod.yaml", manifest("dev.example.alpha", "editor.command"))
	writeScriptPluginFile(t, dirA, "alpha", "plugin.ts", `import { registerCommand } from "editor"; registerCommand("run", "Run A", () => {});`)

	dirB := writeScriptProject(t, "beta")
	writeScriptPluginFile(t, dirB, "beta", "mod.yaml", manifest("dev.example.beta", "editor.command"))
	writeScriptPluginFile(t, dirB, "beta", "plugin.ts", `import { registerCommand } from "editor"; registerCommand("run", "Run B", () => {});`)

	var ed *editor.Editor
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(dirA); err != nil {
			t.Fatal(err)
		}
		scriptplugin.Attach(cx, ed, scriptplugin.AttachOptions{
			WatchOptions: []hotreload.Option{hotreload.WithPollInterval(50 * time.Millisecond)},
		})
		return core.View{}
	})
	app.Settle()

	if !slices.Equal(ed.ActivePlugins(), []string{"alpha"}) {
		t.Fatalf("ActivePlugins in A = %v, want [alpha]", ed.ActivePlugins())
	}

	app.Post(func() {
		if err := ed.OpenProject(dirB); err != nil {
			t.Error(err)
		}
	})
	app.Settle()

	if !slices.Equal(ed.ActivePlugins(), []string{"beta"}) {
		t.Fatalf("ActivePlugins in B = %v, want [beta]", ed.ActivePlugins())
	}
	if slices.Contains(ed.RegisteredPlugins(), "alpha") {
		t.Fatalf("old project's script plugin alpha stayed registered: %v", ed.RegisteredPlugins())
	}
}

func TestExampleScriptPluginProject(t *testing.T) {
	exampleDir := filepath.Join("..", "..", "..", "examples", "scriptplugin")
	raw, err := os.ReadFile(filepath.Join(exampleDir, project.FileName))
	if err != nil {
		t.Fatalf("read example game.yaml: %v", err)
	}
	proj, err := project.Parse(raw)
	if err != nil {
		t.Fatalf("parse example game.yaml: %v", err)
	}
	if len(proj.Plugins) != 1 || proj.Plugins[0].Name != "tidy" || proj.Plugins[0].Module != "" {
		t.Fatalf("example plugins = %+v, want [{Name:tidy Module:\"\"}]", proj.Plugins)
	}

	var ed *editor.Editor
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		ed, err = editor.New(nil, sceneformat.AtlasMap{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.OpenProject(exampleDir); err != nil {
			t.Fatal(err)
		}
		h := scriptplugin.New(cx, ed, scriptplugin.Options{})
		if err := h.LoadProject(exampleDir); err != nil {
			t.Fatal(err)
		}
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Settle()

	if !app.Exists("id:plugin-panel-tidy-selection-info") {
		t.Fatal("example Selection Info panel did not dock")
	}
	if got := app.Find("id:tidy-selection-summary").Text; got != "No objects selected" {
		t.Fatalf("initial panel text = %q", got)
	}

	app.Post(func() {
		ed.SelectObjects([]string{"hero", "crate"})
	})
	app.Settle()
	if got := app.Find("id:tidy-selection-summary").Text; got != "Selected: 2" {
		t.Fatalf("panel text after selection = %q, want Selected: 2", got)
	}

	app.Post(func() {
		if err := ed.ExecuteCommand("plugin.tidy.snap-to-grid"); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if x, y := position(t, ed, "hero"); x != 16 || y != 24 {
		t.Fatalf("hero after snap = %v,%v, want 16,24", x, y)
	}
	if x, y := position(t, ed, "crate"); x != 56 || y != 40 {
		t.Fatalf("crate after snap = %v,%v, want 56,40", x, y)
	}

	app.Post(func() {
		if !ed.Undo() {
			t.Error("Undo of snap-to-grid returned false")
		}
	})
	app.Settle()
	if x, y := position(t, ed, "hero"); x != 13 || y != 21 {
		t.Fatalf("hero after undo = %v,%v, want 13,21", x, y)
	}

	app.Post(func() {
		if err := ed.ExecuteCommand("plugin.tidy.heal-selection"); err != nil {
			t.Error(err)
		}
		if v, _ := ed.ComponentField("hero", "health", "hp"); v != float64(6) && v != int64(6) && v != 6 {
			t.Errorf("hero hp after heal = %#v, want 6", v)
		}
		actions := ed.PluginContextActions("tidy")
		if len(actions) != 1 || actions[0].ID != "move-origin" {
			t.Errorf("context actions = %+v", actions)
			return
		}
		if err := actions[0].Run(ed, editor.ContextRef{ObjectID: "lamp", Layer: "actors"}); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if x, y := position(t, ed, "lamp"); x != 0 || y != 0 {
		t.Fatalf("lamp after move-origin = %v,%v, want 0,0", x, y)
	}
}

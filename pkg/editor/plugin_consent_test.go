package editor_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEditorSettingsScriptPluginConsentRoundTripAndValidation(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/editor-settings.v1.json
version: 1
language: system
appearance: system
scriptPluginConsent:
  - project: /workspace/game-a
    plugin: tidy
    capabilities: [editor.command, scene.edit, scene.read]
  - project: /workspace/game-b
    plugin: notes
`
	s, err := editor.ParseEditorSettings([]byte(raw))
	if err != nil {
		t.Fatalf("ParseEditorSettings: %v", err)
	}
	if len(s.ScriptPluginConsent) != 2 {
		t.Fatalf("ScriptPluginConsent = %+v, want 2 entries", s.ScriptPluginConsent)
	}
	out, err := editor.EncodeEditorSettings(s)
	if err != nil {
		t.Fatalf("EncodeEditorSettings: %v", err)
	}
	if !bytes.Equal(out, []byte(raw)) {
		t.Fatalf("round trip changed settings:\ngot:\n%s\nwant:\n%s", out, raw)
	}

	migrated, err := editor.MigrateEditorSettings(s)
	if err != nil {
		t.Fatalf("MigrateEditorSettings: %v", err)
	}
	if !reflect.DeepEqual(migrated.ScriptPluginConsent, s.ScriptPluginConsent) {
		t.Fatalf("MigrateEditorSettings dropped consent: got %+v, want %+v", migrated.ScriptPluginConsent, s.ScriptPluginConsent)
	}

	const head = "version: 1\nlanguage: system\nappearance: system\n"
	bad := map[string]string{
		"empty project":     head + "scriptPluginConsent: [{project: '', plugin: tidy}]\n",
		"control project":   head + "scriptPluginConsent: [{project: \"a\\nb\", plugin: tidy}]\n",
		"bad plugin name":   head + "scriptPluginConsent: [{project: /p, plugin: Bad_Name}]\n",
		"duplicate entry":   head + "scriptPluginConsent: [{project: /p, plugin: tidy}, {project: /p, plugin: tidy}]\n",
		"duplicate cap":     head + "scriptPluginConsent: [{project: /p, plugin: tidy, capabilities: [scene.read, scene.read]}]\n",
		"invalid cap space": head + "scriptPluginConsent: [{project: /p, plugin: tidy, capabilities: ['scene read']}]\n",
		"unknown field":     head + "scriptPluginConsent: [{project: /p, plugin: tidy, extra: true}]\n",
	}
	for name, src := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := editor.ParseEditorSettings([]byte(src)); err == nil {
				t.Fatalf("ParseEditorSettings accepted %s", name)
			}
		})
	}
}

func TestSetPluginEnabledScriptPluginOmitsModule(t *testing.T) {
	dir := writePluginProject(t)
	ed := newTestEditor(t)
	if err := ed.RegisterPlugin(editor.Plugin{
		Name:   "tidy",
		API:    gameplugin.APIVersion,
		Script: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPluginEnabled("tidy", true); err != nil {
		t.Fatal(err)
	}
	if len(ed.Project.Plugins) != 1 || ed.Project.Plugins[0].Name != "tidy" || ed.Project.Plugins[0].Module != "" {
		t.Fatalf("Project.Plugins = %+v, want [{Name:tidy Module:\"\"}]", ed.Project.Plugins)
	}
	if err := ed.SaveProject(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "module:") {
		t.Fatalf("saved game.yaml wrote module for a script plugin:\n%s", raw)
	}
	parsed, err := project.Parse(raw)
	if err != nil {
		t.Fatalf("re-parse saved game.yaml: %v", err)
	}
	if len(parsed.Plugins) != 1 || parsed.Plugins[0].Name != "tidy" || parsed.Plugins[0].Module != "" {
		t.Fatalf("re-parsed plugins = %+v", parsed.Plugins)
	}
}

func TestPluginConsentDialogAndUserSettingsPersistence(t *testing.T) {
	dirA := writePluginProject(t)
	dirB := writePluginProject(t)
	settingsPath := filepath.Join(t.TempDir(), "editor.yaml")

	ed := newTestEditor(t)
	if err := ed.LoadSettings(settingsPath); err != nil {
		t.Fatal(err)
	}
	var enabledCount int
	var disabledCount int
	var consentedCount int
	if err := ed.RegisterPlugin(editor.Plugin{
		Name:           "tidy",
		API:            gameplugin.APIVersion,
		Script:         true,
		RequireConsent: true,
		Capabilities: []editor.PluginCapability{
			{Name: "editor.command", Doc: "Add commands."},
			{Name: "scene.edit", Doc: "Edit the open scene."},
		},
		OnConsent: func(e *editor.Editor) error {
			consentedCount++
			return e.ReplacePlugin(editor.Plugin{
				Name:           "tidy",
				API:            gameplugin.APIVersion,
				Script:         true,
				RequireConsent: true,
				Capabilities: []editor.PluginCapability{
					{Name: "editor.command", Doc: "Add commands."},
					{Name: "scene.edit", Doc: "Edit the open scene."},
				},
				OnEnable: func(*editor.Editor) error {
					enabledCount++
					return nil
				},
				OnDisable: func(*editor.Editor) {
					disabledCount++
				},
			})
		},
		OnEnable: func(*editor.Editor) error {
			enabledCount++
			return nil
		},
		OnDisable: func(*editor.Editor) {
			disabledCount++
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dirA); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1200, 800))

	// Turning the script plugin on adds it to game.yaml (without module) and opens the consent dialog without enabling it yet.
	app.Post(func() {
		if err := ed.SetPluginEnabled("tidy", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()

	if ed.PluginEnabled("tidy") {
		t.Fatal("plugin turned on before user consented")
	}
	if enabledCount != 0 || consentedCount != 0 {
		t.Fatalf("callbacks ran before consent: enabled=%d consented=%d", enabledCount, consentedCount)
	}
	if !ed.PluginConsentOpen() {
		t.Fatal("consent dialog did not open")
	}
	if !app.Exists("id:plugin-consent-cap-editor.command") || !app.Exists("id:plugin-consent-cap-scene.edit") {
		t.Fatal("consent dialog does not list requested capabilities")
	}

	// Declining keeps the plugin off and writes nothing to editor.yaml.
	app.Press("id:plugin-consent-decline")
	app.Settle()
	if ed.PluginConsentOpen() || ed.PluginEnabled("tidy") {
		t.Fatalf("after decline: open=%v enabled=%v", ed.PluginConsentOpen(), ed.PluginEnabled("tidy"))
	}
	if _, err := os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("declining wrote editor.yaml: %v", err)
	}

	// Turning it on again re-opens the consent dialog.
	app.Post(func() {
		if err := ed.SetPluginEnabled("tidy", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if !ed.PluginConsentOpen() {
		t.Fatal("re-enabling after decline did not re-open consent dialog")
	}

	// Allowing records consent in editor.yaml (not game.yaml) and enables the plugin.
	app.Press("id:plugin-consent-allow")
	app.Settle()
	if ed.PluginConsentOpen() {
		t.Fatal("consent dialog stayed open after Allow")
	}
	if !ed.PluginEnabled("tidy") || consentedCount != 1 || enabledCount != 1 {
		t.Fatalf("after Allow: enabled=%v consented=%d enabledCount=%d", ed.PluginEnabled("tidy"), consentedCount, enabledCount)
	}
	savedSettings, err := editor.LoadEditorSettings(settingsPath)
	if err != nil {
		t.Fatalf("LoadEditorSettings: %v", err)
	}
	if len(savedSettings.ScriptPluginConsent) != 1 || savedSettings.ScriptPluginConsent[0].Plugin != "tidy" {
		t.Fatalf("saved consent = %+v", savedSettings.ScriptPluginConsent)
	}
	if want := []string{"editor.command", "scene.edit"}; !reflect.DeepEqual(savedSettings.ScriptPluginConsent[0].Capabilities, want) {
		t.Fatalf("saved capabilities = %v, want %v", savedSettings.ScriptPluginConsent[0].Capabilities, want)
	}

	// Revoking consent disables the active plugin (running OnDisable) and removes the persisted entry.
	app.Post(func() {
		if err := ed.RevokeScriptPluginConsent("tidy"); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if ed.PluginEnabled("tidy") || disabledCount != 1 {
		t.Fatalf("after revoke: enabled=%v disabledCount=%d, want false and 1", ed.PluginEnabled("tidy"), disabledCount)
	}
	if ed.ScriptPluginConsented("tidy", []string{"editor.command"}) {
		t.Fatal("consent remained after RevokeScriptPluginConsent")
	}

	// Re-granting consent via SetPluginEnabled + Allow re-enables and runs OnEnable again.
	app.Post(func() {
		if err := ed.SetPluginEnabled("tidy", true); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if !ed.PluginConsentOpen() {
		t.Fatal("re-enabling after revoke did not open consent dialog")
	}
	app.Press("id:plugin-consent-allow")
	app.Settle()
	if !ed.PluginEnabled("tidy") || enabledCount != 2 {
		t.Fatalf("after re-allow: enabled=%v enabledCount=%d, want true and 2", ed.PluginEnabled("tidy"), enabledCount)
	}

	// Project B does NOT inherit consent granted for Project A.
	app.Post(func() {
		if err := ed.OpenProject(dirB); err != nil {
			t.Error(err)
		}
	})
	app.Settle()
	if ed.ScriptPluginConsented("tidy", []string{"editor.command"}) {
		t.Fatal("project B inherited consent from project A")
	}

	// UnregisterPlugin removes the plugin cleanly.
	app.Post(func() { ed.UnregisterPlugin("tidy") })
	app.Settle()
	if len(ed.RegisteredPlugins()) != 0 {
		t.Fatalf("RegisteredPlugins after UnregisterPlugin = %v", ed.RegisteredPlugins())
	}
}

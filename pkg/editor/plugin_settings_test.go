package editor_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// settingsPlugin is a plugin with per-project settings and nothing else.
func settingsPlugin() editor.Plugin {
	return editor.Plugin{
		Name: "healthkit",
		API:  gameplugin.APIVersion,
		Settings: &editor.PluginSettings{
			Title:    "Health Kit",
			Keywords: []string{"hitpoints"},
			Fields: []sceneformat.Field{
				{Name: "maxHP", Kind: sceneformat.FieldInt, Default: 100, Min: sceneformat.Float64(1), Max: sceneformat.Float64(999), Doc: "Most hit points an object can have"},
				{Name: "showWardOverlay", Kind: sceneformat.FieldBool},
				{Name: "mode", Kind: sceneformat.FieldString, Enum: []string{"easy", "hard"}, Default: "easy"},
				{Name: "label", Kind: sceneformat.FieldString},
				{Name: "tags", Kind: sceneformat.FieldStringList},
			},
		},
	}
}

// writeSettingsProject writes the editor test project with plugins, the YAML of its plugins: list, appended to game.yaml.
func writeSettingsProject(t *testing.T, plugins string) string {
	t.Helper()
	dir := writeEditorProject(t)
	if err := os.WriteFile(filepath.Join(dir, project.FileName), []byte(projectYAML+plugins), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// newSettingsEditor opens the project in dir in an editor with settingsPlugin registered.
func newSettingsEditor(t *testing.T, dir string) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(settingsPlugin()); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	return ed
}

const healthkitEntry = `plugins:
  - name: healthkit
    module: example.com/healthkit
    settings:
      maxHP: 120
`

func TestPluginSettingsDefaultsSetResetUndoAndSave(t *testing.T) {
	dir := writeSettingsProject(t, healthkitEntry)
	ed := newSettingsEditor(t, dir)
	if !ed.PluginEnabled("healthkit") {
		t.Fatalf("healthkit is off; status %q", ed.Status)
	}
	if got := ed.PluginSettingsPages(); !reflect.DeepEqual(got, []string{"healthkit"}) {
		t.Fatalf("PluginSettingsPages = %v", got)
	}

	// Values come from game.yaml where it sets them and from the fields' defaults in memory otherwise.
	for key, want := range map[string]any{"maxHP": 120, "showWardOverlay": false, "mode": "easy", "label": "", "tags": []string(nil)} {
		got, ok := ed.PluginSetting("healthkit", key)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("PluginSetting(%s) = %#v, %v; want %#v", key, got, ok, want)
		}
	}
	if _, ok := ed.PluginSetting("healthkit", "absent"); ok {
		t.Fatal("PluginSetting of an undeclared key reported true")
	}
	if !ed.PluginSettingSet("healthkit", "maxHP") || ed.PluginSettingSet("healthkit", "mode") {
		t.Fatal("PluginSettingSet does not follow game.yaml")
	}

	// Setting a value stores it normalized as one undoable step; a []string is stored as a YAML list.
	if err := ed.SetPluginSetting("healthkit", "maxHP", 250); err != nil {
		t.Fatal(err)
	}
	if got := ed.Project.PluginSettings("healthkit")["maxHP"]; got != 250 {
		t.Fatalf("stored maxHP = %#v, want 250", got)
	}
	if got := ed.History.UndoLabel(); got != "Set healthkit setting maxHP" {
		t.Fatalf("UndoLabel = %q", got)
	}
	if err := ed.SetPluginSetting("healthkit", "tags", []string{"boss", "elite"}); err != nil {
		t.Fatal(err)
	}
	if got := ed.Project.PluginSettings("healthkit")["tags"]; !reflect.DeepEqual(got, []any{"boss", "elite"}) {
		t.Fatalf("stored tags = %#v", got)
	}
	ed.Undo()
	if _, set := ed.Project.PluginSettings("healthkit")["tags"]; set {
		t.Fatal("Undo kept tags")
	}
	ed.Undo()
	if got, _ := ed.PluginSetting("healthkit", "maxHP"); got != 120 {
		t.Fatalf("maxHP after Undo = %#v, want 120", got)
	}
	ed.Redo()
	if got, _ := ed.PluginSetting("healthkit", "maxHP"); got != 250 {
		t.Fatalf("maxHP after Redo = %#v, want 250", got)
	}

	// Setting what game.yaml already holds adds no step.
	before := ed.History.UndoLabel()
	if err := ed.SetPluginSetting("healthkit", "maxHP", 250); err != nil {
		t.Fatal(err)
	}
	if ed.History.UndoLabel() != before {
		t.Fatal("setting an unchanged value added an undo step")
	}

	// Edits the fields refuse change nothing.
	for _, tc := range []struct {
		key   string
		value any
		want  string
	}{
		{"maxHP", 0, "below the minimum"},
		{"maxHP", "many", "want int"},
		{"mode", "nightmare", "must be one of easy, hard"},
		{"absent", 1, "has no setting"},
	} {
		err := ed.SetPluginSetting("healthkit", tc.key, tc.value)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("SetPluginSetting(%s, %#v) = %v, want an error holding %q", tc.key, tc.value, err, tc.want)
		}
	}
	if got, _ := ed.PluginSetting("healthkit", "maxHP"); got != 250 {
		t.Fatalf("a refused edit changed maxHP to %#v", got)
	}

	// Resetting drops the key, so the default applies and saving writes only what was set.
	if err := ed.SetPluginSetting("healthkit", "showWardOverlay", true); err != nil {
		t.Fatal(err)
	}
	if err := ed.ResetPluginSetting("healthkit", "maxHP"); err != nil {
		t.Fatal(err)
	}
	if got, _ := ed.PluginSetting("healthkit", "maxHP"); got != 100 {
		t.Fatalf("maxHP after reset = %#v, want the default 100", got)
	}
	if err := ed.SaveProject(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, project.FileName))
	if err != nil {
		t.Fatal(err)
	}
	if want := "plugins:\n  - name: healthkit\n    module: example.com/healthkit\n    settings:\n      showWardOverlay: true\n"; !strings.Contains(string(data), want) {
		t.Fatalf("saved game.yaml:\n%s\nwant it to hold\n%s", data, want)
	}

	// Resetting the last key clears settings; turning the plugin off refuses further edits.
	if err := ed.ResetPluginSetting("healthkit", "showWardOverlay"); err != nil {
		t.Fatal(err)
	}
	if ed.Project.FindPlugin("healthkit").Settings != nil {
		t.Fatalf("settings after resetting every key = %#v, want nil", ed.Project.FindPlugin("healthkit").Settings)
	}
	if err := ed.SetPluginEnabled("healthkit", false); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPluginSetting("healthkit", "maxHP", 5); err == nil || !strings.Contains(err.Error(), "is off") {
		t.Fatalf("SetPluginSetting of a plugin that is off = %v", err)
	}
	if got := ed.PluginSettingsPages(); got != nil {
		t.Fatalf("PluginSettingsPages after turning the plugin off = %v", got)
	}
}

func TestSetPluginSettingToAWholeFloatGameYAMLHoldsAddsNoStep(t *testing.T) {
	dir := writeSettingsProject(t, `plugins:
  - name: speedkit
    module: example.com/speedkit
    settings:
      speed: 2
      tags: [boss]
`)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.RegisterPlugin(editor.Plugin{
		Name: "speedkit",
		API:  gameplugin.APIVersion,
		Settings: &editor.PluginSettings{Fields: []sceneformat.Field{
			{Name: "speed", Kind: sceneformat.FieldFloat, Default: 1.0},
			{Name: "tags", Kind: sceneformat.FieldStringList},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	// game.yaml decodes speed: 2 as an int; setting the float 2 is the same value.
	if err := ed.SetPluginSetting("speedkit", "speed", 2.0); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPluginSetting("speedkit", "tags", []string{"boss"}); err != nil {
		t.Fatal(err)
	}
	if ed.History.CanUndo() {
		t.Fatalf("setting values game.yaml already holds added the undo step %q", ed.History.UndoLabel())
	}
}

func TestPluginSettingsAreRefusedWhilePlayingOrWithoutAProject(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.RegisterPlugin(settingsPlugin()); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetPluginSetting("healthkit", "maxHP", 5); !errors.Is(err, editor.ErrNoProject) {
		t.Fatalf("SetPluginSetting without a project = %v, want ErrNoProject", err)
	}
	if err := ed.ResetPluginSetting("healthkit", "maxHP"); !errors.Is(err, editor.ErrNoProject) {
		t.Fatalf("ResetPluginSetting without a project = %v, want ErrNoProject", err)
	}
	ed = newSettingsEditor(t, writeSettingsProject(t, healthkitEntry))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Press("id:toolbar-play")
	if !ed.Playing() {
		t.Fatal("Play did not start")
	}
	if err := ed.SetPluginSetting("healthkit", "maxHP", 5); !errors.Is(err, editor.ErrPlaying) {
		t.Fatalf("SetPluginSetting while playing = %v, want ErrPlaying", err)
	}
	if err := ed.ResetPluginSetting("healthkit", "maxHP"); !errors.Is(err, editor.ErrPlaying) {
		t.Fatalf("ResetPluginSetting while playing = %v, want ErrPlaying", err)
	}
	app.Press("id:toolbar-play")
}

func TestInvalidPluginSettingsKeepThePluginOffWithTheirPosition(t *testing.T) {
	entries := `plugins:
  - name: healthkit
    module: example.com/healthkit
    settings:
      maxHP: 120
      shield: 3
`
	ed := newSettingsEditor(t, writeSettingsProject(t, entries))
	if ed.PluginEnabled("healthkit") {
		t.Fatal("a plugin whose settings hold an unknown key is on")
	}
	err := ed.PluginSettingsError("healthkit")
	le, ok := loaderr.As(err)
	if !ok || le.Field != "plugins[0].settings.shield" || le.Line != 19 || le.Column != 7 || !strings.HasSuffix(le.File, project.FileName) {
		t.Fatalf("PluginSettingsError = %#v (%v), want plugins[0].settings.shield at 19:7 of game.yaml", le, err)
	}
	if !strings.Contains(ed.Status, "plugin healthkit:") || !strings.Contains(ed.Status, `has no setting "shield"`) {
		t.Fatalf("status = %q", ed.Status)
	}

	entries = strings.Replace(entries, "      shield: 3\n", "", 1)
	entries = strings.Replace(entries, "maxHP: 120", "maxHP: 5000", 1)
	ed = newSettingsEditor(t, writeSettingsProject(t, entries))
	le, ok = loaderr.As(ed.PluginSettingsError("healthkit"))
	if !ok || le.Field != "plugins[0].settings.maxHP" || le.Line != 18 || !strings.Contains(le.Problem, "maxHP") {
		t.Fatalf("PluginSettingsError of an out-of-range value = %#v", le)
	}
	if ed.PluginEnabled("healthkit") {
		t.Fatal("a plugin whose setting is out of range is on")
	}

	// Saving keeps the refused settings as they are, for the author to fix.
	if err := ed.SetProjectName("Renamed"); err != nil {
		t.Fatal(err)
	}
	if got := ed.Project.PluginSettings("healthkit"); !reflect.DeepEqual(got, map[string]any{"maxHP": 5000}) {
		t.Fatalf("settings after another edit = %#v", got)
	}
}

func TestMissingPluginSettingsArePreservedVerbatim(t *testing.T) {
	entries := `plugins:
  - name: terrain
    module: example.com/terrain
    settings:
      tile: {w: 16, h: 16}
      biomes: [desert, snow]
      erosion: 0.25
`
	dir := writeSettingsProject(t, entries)
	ed := newSettingsEditor(t, dir)
	want := map[string]any{"tile": map[string]any{"w": 16, "h": 16}, "biomes": []any{"desert", "snow"}, "erosion": 0.25}
	if got := ed.Project.PluginSettings("terrain"); !reflect.DeepEqual(got, want) {
		t.Fatalf("settings of a missing plugin = %#v", got)
	}
	if err := ed.PluginSettingsError("terrain"); err != nil {
		t.Fatalf("PluginSettingsError of a missing plugin = %v", err)
	}
	if got := ed.PluginSettingsPages(); !reflect.DeepEqual(got, []string{"terrain"}) {
		t.Fatalf("PluginSettingsPages = %v", got)
	}
	if err := ed.SetPluginSetting("terrain", "erosion", 0.5); err == nil {
		t.Fatal("SetPluginSetting of a plugin this editor lacks succeeded")
	}
	if err := ed.SetProjectName("Renamed"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SaveProject(); err != nil {
		t.Fatal(err)
	}
	f, err := project.Check(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.PluginSettings("terrain"); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved settings of a missing plugin = %#v, want %#v", got, want)
	}
}

func TestRegisterPluginRefusesInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings editor.PluginSettings
		want     string
	}{
		{"no fields", editor.PluginSettings{}, "no fields"},
		{"point", editor.PluginSettings{Fields: []sceneformat.Field{{Name: "spawn", Kind: sceneformat.FieldPoint}}}, "settings may be"},
		{"duplicate", editor.PluginSettings{Fields: []sceneformat.Field{{Name: "a", Kind: sceneformat.FieldInt}, {Name: "a", Kind: sceneformat.FieldInt}}}, "duplicate"},
		{"default out of range", editor.PluginSettings{Fields: []sceneformat.Field{{Name: "a", Kind: sceneformat.FieldInt, Default: 9, Max: sceneformat.Float64(1)}}}, "a"},
		{"empty keyword", editor.PluginSettings{Fields: []sceneformat.Field{{Name: "a", Kind: sceneformat.FieldBool}}, Keywords: []string{" "}}, "keyword"},
	} {
		ed := newTestEditor(t)
		s := tc.settings
		err := ed.RegisterPlugin(editor.Plugin{Name: "bad", API: gameplugin.APIVersion, Settings: &s})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: RegisterPlugin = %v, want an error holding %q", tc.name, err, tc.want)
		}
	}
}

func TestPluginSettingsPageInProjectSettings(t *testing.T) {
	entries := healthkitEntry + `  - name: terrain
    module: example.com/terrain
    settings:
      erosion: 0.25
`
	ed := newSettingsEditor(t, writeSettingsProject(t, entries))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 900))
	runEditorCommand(t, app, ed, editor.CmdProjectSettings)
	app.Settle()

	// Each plugin with settings gets a tab; the registered one shows a row per field.
	tab := "id:project-settings-tab-" + string(editor.ProjectPluginSettingsSection("healthkit"))
	if !app.Exists(tab) || !app.Exists("id:project-settings-tab-"+string(editor.ProjectPluginSettingsSection("terrain"))) {
		t.Fatal("Project Settings lacks a tab per plugin with settings")
	}
	if got := allText(app.Find(tab)); !strings.Contains(got, "Health Kit") {
		t.Fatalf("tab label = %q, want the page's title", got)
	}
	app.Press(tab)
	app.Settle()
	for _, f := range []string{"maxHP", "showWardOverlay", "mode", "label", "tags"} {
		if !app.Exists("id:project-settings-plugin-setting-healthkit-" + f) {
			t.Fatalf("the generated page lacks a control for %s", f)
		}
	}

	// A text setting commits on submit as one undoable step, and its reset button drops it again.
	app.Clear("id:project-settings-plugin-setting-healthkit-label")
	app.Type("id:project-settings-plugin-setting-healthkit-label", "Hero")
	app.Submit("id:project-settings-plugin-setting-healthkit-label")
	app.Settle()
	if got, _ := ed.PluginSetting("healthkit", "label"); got != "Hero" {
		t.Fatalf("label after typing = %#v", got)
	}
	app.Press("id:project-settings-plugin-setting-healthkit-label-reset")
	app.Settle()
	if ed.PluginSettingSet("healthkit", "label") {
		t.Fatal("the reset button left label set")
	}
	undoInUI(app, ed)
	if got, _ := ed.PluginSetting("healthkit", "label"); got != "Hero" {
		t.Fatalf("label after undoing the reset = %#v", got)
	}

	// The page of a plugin this editor lacks shows its settings as read-only YAML.
	app.Press("id:project-settings-tab-" + string(editor.ProjectPluginSettingsSection("terrain")))
	app.Settle()
	if got := allText(app.Find("id:project-settings-plugin-settings-yaml-terrain")); !strings.Contains(got, "erosion: 0.25") {
		t.Fatalf("read-only settings = %q", got)
	}

	// Settings search finds a page by its keywords and opens it.
	if ed.SetProjectSettingsSection(editor.ProjectPluginSettingsSection("absent")); ed.ProjectSettingsSection() != editor.ProjectPluginSettingsSection("terrain") {
		t.Fatalf("SetProjectSettingsSection accepted a plugin without a page: %q", ed.ProjectSettingsSection())
	}
	app.Clear("id:settings-search")
	app.Type("id:settings-search", "hitpoints")
	app.Submit("id:settings-search")
	app.Settle()
	if got := ed.ProjectSettingsSection(); got != editor.ProjectPluginSettingsSection("healthkit") {
		t.Fatalf("section after searching a page's keyword = %q", got)
	}
}

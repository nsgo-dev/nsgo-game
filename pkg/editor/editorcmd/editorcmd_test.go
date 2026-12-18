package editorcmd_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

const gameYAML = "version: 2\nname: Demo\nid: dev.example.demo\nappVersion: 1.0.0\nwindow:\n  width: 320\n  height: 180\nautoload:\n  mainScene: room\n  scenes:\n    - name: room\n      path: scenes/room.scene.yaml\n"

// writeProject writes files into a new directory and returns it.
func writeProject(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// healthComponents registers health, with an hp field.
func healthComponents() *sceneformat.ComponentRegistry {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "health", Fields: []sceneformat.Field{{Name: "hp", Kind: sceneformat.FieldInt, Default: 1}}})
	return reg
}

func TestOpenChecksTheProjectsComponents(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"game.yaml":              gameYAML,
		"scenes/room.scene.yaml": "version: 2\nname: Room\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        components:\n          health: {hp: 3}\n",
		"scenes/bad.scene.yaml":  "version: 2\nname: Bad\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        components:\n          health: {armor: 3}\n",
	})
	ed, err := editorcmd.New(editorcmd.Options{Components: healthComponents(), AppName: "Demo Editor"})
	if err != nil {
		t.Fatal(err)
	}
	if !ed.ProjectAssets || ed.AppName != "Demo Editor" || ed.ComponentRegistry() == nil {
		t.Fatalf("New = ProjectAssets %t, AppName %q, registry %v", ed.ProjectAssets, ed.AppName, ed.ComponentRegistry())
	}
	if err := editorcmd.Open(ed, []string{filepath.Join(dir, "scenes", "bad.scene.yaml")}); err == nil || !strings.Contains(err.Error(), `"armor"`) {
		t.Fatalf("Open of a scene with an unregistered field = %v, want it refused", err)
	}
	if err := editorcmd.Open(ed, []string{filepath.Join(dir, "game.yaml")}); err != nil {
		t.Fatalf("Open(game.yaml): %v", err)
	}
	if ed.Doc.Name != "Room" || ed.ScenePath != "scenes/room.scene.yaml" {
		t.Fatalf("opened %q at %q", ed.Doc.Name, ed.ScenePath)
	}

	// The game's registry is checked together with the built-in physics components, which the registry itself need not register.
	body := filepath.Join(dir, "scenes", "body.scene.yaml")
	if err := os.WriteFile(body, []byte("version: 2\nname: Body\nlayers:\n  - name: main\n    objects:\n      - id: crate\n        components:\n          health: {hp: 2}\n          body2d: {kind: static}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := editorcmd.Open(ed, []string{body}); err != nil {
		t.Fatalf("Open of a scene with a physics body: %v", err)
	}
	if _, ok := ed.ComponentRegistry().Lookup("body2d"); !ok {
		t.Fatalf("registry %v lacks body2d", ed.ComponentRegistry().Names())
	}
	game := healthComponents()
	if _, err := editorcmd.New(editorcmd.Options{Components: game}); err != nil {
		t.Fatal(err)
	}
	if names := game.Names(); len(names) != 1 {
		t.Fatalf("New changed the game's registry to %v", names)
	}

	// Without a registry, components are free-form.
	free, err := editorcmd.New(editorcmd.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := editorcmd.Open(free, []string{filepath.Join(dir, "scenes", "bad.scene.yaml")}); err != nil {
		t.Fatalf("Open without a registry: %v", err)
	}
	if free.Project == nil || free.ScenePath != "scenes/bad.scene.yaml" {
		t.Fatalf("a scene in the project opened without it: project %v, ScenePath %q", free.Project != nil, free.ScenePath)
	}
}

func TestOpenASceneOutsideAnyProject(t *testing.T) {
	dir := writeProject(t, map[string]string{"room.scene.yaml": "version: 2\nname: Loose\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        sprite: {atlas: actors, frame: hero}\n"})
	ed, err := editorcmd.New(editorcmd.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := editorcmd.Open(ed, []string{filepath.Join(dir, "room.scene.yaml")}); err != nil {
		t.Fatal(err)
	}
	if ed.Project != nil || ed.ScenePath != "" || ed.Doc.Name != "Loose" || ed.BuildErr == nil {
		t.Fatalf("opened %q with project %v, ScenePath %q, build error %v; want it alone, its atlas unresolved", ed.Doc.Name, ed.Project != nil, ed.ScenePath, ed.BuildErr)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := writeProject(t, map[string]string{"game.yaml": gameYAML, "scenes/room.scene.yaml": "version: 2\nname: Empty\nlayers: []\n"})
	ed, err := editorcmd.New(editorcmd.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"a", "b", "c", "d"}, "at most"},
		{[]string{filepath.Join(dir, "missing.scene.yaml")}, "open "},
		{[]string{dir, filepath.Join(dir, "hop.animation.yaml")}, "has no object to play it on"},
	} {
		if err := editorcmd.Open(ed, tc.args); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Open(%q) = %v, want an error containing %q", tc.args, err, tc.want)
		}
	}
	if err := editorcmd.Open(ed, nil); err != nil {
		t.Errorf("Open(nil) = %v", err)
	}
}

func TestProjectRoot(t *testing.T) {
	dir := writeProject(t, map[string]string{"game.yaml": gameYAML, "scenes/deep/room.scene.yaml": "", "plain/notes.txt": "", "mod/go.mod": "module mod\n", "mod/room.scene.yaml": "", "app/nsgo.yaml": "", "app/scenes/room.scene.yaml": ""})
	alone := writeProject(t, map[string]string{"room.scene.yaml": ""})
	for _, tc := range []struct {
		path, root string
		ok         bool
	}{
		{dir, dir, true},
		{filepath.Join(dir, "game.yaml"), dir, true},
		{filepath.Join(dir, "scenes", "deep", "room.scene.yaml"), dir, true},
		{filepath.Join(dir, "scenes", "deep", "new.scene.yaml"), dir, true},
		{filepath.Join(dir, "plain"), filepath.Join(dir, "plain"), false},
		{filepath.Join(alone, "room.scene.yaml"), "", false},
		// A Go module or NSGo app of its own is the root of its files, so they do not open with the project above it.
		{filepath.Join(dir, "mod", "room.scene.yaml"), "", false},
		{filepath.Join(dir, "app", "scenes", "room.scene.yaml"), "", false},
	} {
		root, ok := editorcmd.ProjectRoot(tc.path)
		if ok != tc.ok || ok && root != tc.root {
			t.Errorf("ProjectRoot(%s) = %q, %t; want %q, %t", tc.path, root, ok, tc.root, tc.ok)
		}
	}
}

func TestRunOpensTheWorkingDirectorysProjectAndShowsIt(t *testing.T) {
	dir := writeProject(t, map[string]string{"game.yaml": gameYAML, "scenes/room.scene.yaml": "version: 2\nname: Room\nlayers:\n  - name: main\n    objects:\n      - id: hero\n        components:\n          health: {}\n"})
	t.Chdir(dir)
	var shown *editor.Editor
	var stderr bytes.Buffer
	if err := editorcmd.Run(nil, editorcmd.Options{Components: healthComponents()}, &stderr, func(ed *editor.Editor) { shown = ed }); err != nil {
		t.Fatalf("Run: %v (stderr %s)", err, &stderr)
	}
	if shown == nil || shown.Doc.Name != "Room" || shown.ComponentRegistry() == nil {
		t.Fatalf("Run showed %+v", shown)
	}
	if v, ok := shown.ComponentField("hero", "health", "hp"); !ok || v != 1 {
		t.Fatalf("hero's hp = %v, %t; want the registered default 1", v, ok)
	}

	// The window shows the project's scene.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, shown)
	}, nsgotest.Size(1120, 680))
	app.Find("id:editor-viewport")
	if !strings.Contains(shown.WindowTitle(), "scenes/room.scene.yaml") {
		t.Fatalf("WindowTitle = %q, want the scene's path in the project", shown.WindowTitle())
	}
}

func TestRunUsageErrors(t *testing.T) {
	for _, args := range [][]string{{"-bogus"}, {"a", "b", "c", "d"}} {
		var stderr bytes.Buffer
		err := editorcmd.Run(args, editorcmd.Options{}, &stderr, func(*editor.Editor) { t.Error("shown") })
		if err == nil || !strings.Contains(stderr.String(), "usage: editor") {
			t.Errorf("Run(%q) = %v, stderr %q; want a usage error", args, err, &stderr)
		}
	}
	var stderr bytes.Buffer
	if err := editorcmd.Run([]string{"-h"}, editorcmd.Options{}, &stderr, nil); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("Run(-h) = %v, want flag.ErrHelp", err)
	}
	if err := editorcmd.Run([]string{filepath.Join(t.TempDir(), "missing.scene.yaml")}, editorcmd.Options{}, &stderr, nil); err == nil || errors.Is(err, flag.ErrHelp) {
		t.Errorf("Run on a missing scene = %v", err)
	}
}

func TestRunRequirePluginsRefusesAProjectListingPluginsItLacks(t *testing.T) {
	dir := writeProject(t, map[string]string{"game.yaml": gameYAML + "plugins:\n  - name: terrain\n    module: example.com/terrain\n", "scenes/room.scene.yaml": "version: 2\nname: Room\nlayers: []\n"})
	var stderr bytes.Buffer
	err := editorcmd.Run([]string{dir}, editorcmd.Options{RequirePlugins: true}, &stderr, func(*editor.Editor) { t.Error("shown") })
	if err == nil || !strings.Contains(err.Error(), "terrain") {
		t.Fatalf("Run with RequirePlugins = %v, want an error naming terrain", err)
	}
	var shown *editor.Editor
	if err := editorcmd.Run([]string{dir}, editorcmd.Options{}, &stderr, func(ed *editor.Editor) { shown = ed }); err != nil || shown == nil {
		t.Fatalf("Run without RequirePlugins = %v, showed %v", err, shown)
	}
}

func TestRunRequirePluginsRefusesAPIMismatchAndExposesPluginProblems(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"game.yaml":              gameYAML + "plugins:\n  - name: stale\n    module: example.com/stale\n  - name: terrain\n    module: example.com/terrain\n",
		"scenes/room.scene.yaml": "version: 2\nname: Room\nlayers: []\n",
	})
	stale := editor.Plugin{
		Name:   "stale",
		Module: "example.com/stale",
		API:    gameplugin.APIVersion + 1,
	}
	var stderr bytes.Buffer
	err := editorcmd.Run([]string{dir}, editorcmd.Options{
		Plugins:        []editor.Plugin{stale},
		RequirePlugins: true,
	}, &stderr, func(*editor.Editor) { t.Error("shown") })
	if err == nil || !strings.Contains(err.Error(), "stale") || !strings.Contains(err.Error(), "API") || !strings.Contains(err.Error(), "terrain") {
		t.Fatalf("Run with RequirePlugins = %v, want error naming stale API mismatch and missing terrain", err)
	}

	var shown *editor.Editor
	if err := editorcmd.Run([]string{dir}, editorcmd.Options{
		Plugins: []editor.Plugin{stale},
	}, &stderr, func(ed *editor.Editor) { shown = ed }); err != nil || shown == nil {
		t.Fatalf("Run without RequirePlugins = %v, showed %v", err, shown)
	}
	probs := shown.PluginProblems()
	if len(probs) != 2 || probs[0].Kind != editor.PluginProblemAPIMismatch || probs[1].Kind != editor.PluginProblemMissing {
		t.Fatalf("PluginProblems = %+v, want [APIMismatch, Missing]", probs)
	}
}

func TestRunSchemaFlagWritesSceneSchemaWithoutWindow(t *testing.T) {
	reg := healthComponents()
	// Also override a physics component name to confirm game's type wins in withPhysicsComponents.
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "body2d",
		Doc:    "Custom body2d.",
		Fields: []sceneformat.Field{{Name: "customMass", Kind: sceneformat.FieldFloat, Default: 2.0}},
	})

	var stdout, stderr bytes.Buffer
	opts := editorcmd.Options{Components: reg, Stdout: &stdout}
	if err := editorcmd.Run([]string{"-schema"}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called when -schema was passed")
	}); err != nil {
		t.Fatalf("Run(-schema): %v (stderr: %s)", err, &stderr)
	}

	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON from -schema: %v\n%s", err, &stdout)
	}
	defs := doc["definitions"].(map[string]any)
	comps := defs["Components"].(map[string]any)
	props := comps["properties"].(map[string]any)
	for _, want := range []string{"health", "body2d", "collider2d", "skeletal"} {
		if _, ok := props[want]; !ok {
			t.Errorf("-schema missing component %q", want)
		}
	}
	bodyProps := props["body2d"].(map[string]any)["properties"].(map[string]any)
	if _, ok := bodyProps["customMass"]; !ok {
		t.Errorf("body2d did not keep game's custom type: %#v", bodyProps)
	}
	if comps["additionalProperties"] != false {
		t.Errorf("Components.additionalProperties = %v, want false", comps["additionalProperties"])
	}

	// Deterministic output across repeated runs.
	var second bytes.Buffer
	if err := editorcmd.Run([]string{"-schema"}, editorcmd.Options{Components: reg, Stdout: &second}, &stderr, func(*editor.Editor) {
		t.Error("launch called")
	}); err != nil {
		t.Fatalf("second Run(-schema): %v", err)
	}
	if !bytes.Equal(stdout.Bytes(), second.Bytes()) {
		t.Fatal("-schema output is not deterministic")
	}

	// Nil Components produces the built-in free-form schema.
	var builtin bytes.Buffer
	if err := editorcmd.Run([]string{"-schema"}, editorcmd.Options{Stdout: &builtin}, &stderr, func(*editor.Editor) {
		t.Error("launch called")
	}); err != nil {
		t.Fatalf("Run(-schema) with nil Components: %v", err)
	}
	var builtinDoc map[string]any
	if err := json.Unmarshal(builtin.Bytes(), &builtinDoc); err != nil {
		t.Fatalf("invalid JSON from builtin -schema: %v", err)
	}
	builtinComps := builtinDoc["definitions"].(map[string]any)["Components"].(map[string]any)
	if _, isMap := builtinComps["additionalProperties"].(map[string]any); !isMap {
		t.Errorf("builtin Components.additionalProperties = %#v, want empty object", builtinComps["additionalProperties"])
	}

	// Extra arguments with -schema return a usage error.
	stderr.Reset()
	if err := editorcmd.Run([]string{"-schema", "extra"}, editorcmd.Options{Stdout: &builtin}, &stderr, func(*editor.Editor) {
		t.Error("launch called")
	}); err == nil || !strings.Contains(stderr.String(), "-schema takes no arguments") {
		t.Fatalf("Run(-schema extra) = %v, stderr %q; want usage error", err, &stderr)
	}
}

func TestRunCheckFlagChecksConnectionsAndBuiltins(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "button",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Handlers: []sceneformat.Handler{{
			Name:   "open",
			Params: []sceneformat.Field{{Name: "speed", Kind: sceneformat.FieldFloat, Default: 1.0, Min: sceneformat.Float64(0)}},
		}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})

	pairScene := `version: 2
layers:
  - name: actors
    objects:
      - id: button
        components:
          button: {}
      - id: door
        components:
          door: {}
          body2d: {kind: static}
connections:
  - from: button
    event: pressed
    to: door
    handler: open
`
	levelScene := `version: 2
layers:
  - name: actors
    objects:
      - id: west
        scene: scenes/pair.scene.yaml
      - id: lever
        components:
          button: {}
connections:
  - from: lever
    event: pressed
    to: west/door
    handler: open
    args:
      speed: 2
`
	derivedScene := `version: 2
inherits: scenes/pair.scene.yaml
layers:
  - name: actors
    objects:
      - id: lever
        components:
          button: {}
connections:
  - from: lever
    event: pressed
    to: door
    handler: open
`

	dir := writeProject(t, map[string]string{
		"game.yaml":                 gameYAML,
		"scenes/room.scene.yaml":    "version: 2\nname: Room\nlayers: []\n",
		"scenes/pair.scene.yaml":    pairScene,
		"scenes/level.scene.yaml":   levelScene,
		"scenes/derived.scene.yaml": derivedScene,
	})

	// Clean project passes, prints summary to stdout, and never launches a window.
	var stdout, stderr bytes.Buffer
	if err := editorcmd.Run([]string{"-check", dir}, editorcmd.Options{Components: reg, Stdout: &stdout}, &stderr, func(*editor.Editor) {
		t.Error("launch called when -check was passed")
	}); err != nil {
		t.Fatalf("Run(-check) clean: %v (stderr: %s)", err, &stderr)
	}
	if !strings.Contains(stdout.String(), "4 scenes, 0 maps, 0 tilesets, 0 atlases: no problems") {
		t.Fatalf("stdout = %q, want summary", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr not empty on clean check: %q", stderr.String())
	}

	// Missing event, missing handler, unknown handler argument, and an override breaking a brought connection all fail with file and line.
	badPair := strings.Replace(pairScene, "handler: open", "handler: slam", 1)
	badLevel := strings.Replace(levelScene, "event: pressed", "event: held", 1)
	badDerived := strings.Replace(derivedScene, "handler: open\n", "handler: open\n    args:\n      force: 2\n", 1)
	badOverride := `version: 2
inherits: scenes/pair.scene.yaml
overrides:
  button:
    components:
      switch: {}
`
	badDir := writeProject(t, map[string]string{
		"game.yaml":                  gameYAML,
		"scenes/room.scene.yaml":     "version: 2\nname: Room\nlayers: []\n",
		"scenes/pair.scene.yaml":     pairScene,
		"scenes/own.scene.yaml":      badPair,
		"scenes/level.scene.yaml":    badLevel,
		"scenes/derived.scene.yaml":  badDerived,
		"scenes/override.scene.yaml": badOverride,
	})
	stdout.Reset()
	stderr.Reset()
	err := editorcmd.Run([]string{"-check", badDir}, editorcmd.Options{Components: reg, Stdout: &stdout}, &stderr, func(*editor.Editor) {
		t.Error("launch called when -check was passed")
	})
	if err == nil || err.Error() != "4 problems" {
		t.Fatalf("Run(-check) bad = %v, want 4 problems (stderr: %s)", err, &stderr)
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout not empty on failed check: %q", stdout.String())
	}
	got := stderr.String()
	for _, want := range []string{
		filepath.Join(badDir, "scenes", "own.scene.yaml") + `:16: sceneformat: connection 0 ("button" pressed -> "door" slam): no registered component of object "door" declares handler "slam"`,
		filepath.Join(badDir, "scenes", "level.scene.yaml") + `:12: sceneformat: connection 0 ("lever" held -> "west/door" open): no registered component of object "lever" declares event "held"`,
		filepath.Join(badDir, "scenes", "derived.scene.yaml") + `:15: sceneformat: connection 0 ("lever" pressed -> "door" open) argument "force": unknown argument`,
		filepath.Join(badDir, "scenes", "override.scene.yaml") + `:4: sceneformat: the override of object "button" breaks connection ("button" pressed -> "door" open)`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("stderr missing %q:\n%s", want, got)
		}
	}

	// Usage and path errors.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-schema", "-check", dir}, "cannot be used together"},
		{[]string{"-check", dir, "extra"}, "-check takes no extra arguments"},
		{[]string{"-check", filepath.Join(dir, "game.yaml")}, "is not a directory"},
	} {
		stderr.Reset()
		err := editorcmd.Run(tc.args, editorcmd.Options{Components: reg, Stdout: &stdout}, &stderr, func(*editor.Editor) {
			t.Error("launch called")
		})
		if err == nil || (!strings.Contains(err.Error(), tc.want) && !strings.Contains(stderr.String(), tc.want)) {
			t.Errorf("Run(%q) = %v, stderr %q; want %q", tc.args, err, &stderr, tc.want)
		}
	}
}

func TestDataTableRegistryInCheckAndGrid(t *testing.T) {
	type enemy struct {
		HP int `table:"hp"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[enemy](reg, "data/enemy.yaml"); err != nil {
		t.Fatal(err)
	}
	dir := writeProject(t, map[string]string{
		"data/enemy.yaml": "version: 1\nrows:\n  - hp: many\n",
	})
	var stdout, stderr bytes.Buffer
	opts := editorcmd.Options{DataTables: reg, Stdout: &stdout}
	err := editorcmd.Run([]string{"-check", dir}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -check")
	})
	if err == nil || err.Error() != "1 problem" || stdout.Len() != 0 {
		t.Fatalf("Run(-check) = %v, stdout %q, stderr %q", err, stdout.String(), stderr.String())
	}
	want := filepath.Join(dir, "data", "enemy.yaml") + `:3:5: row 1, field "hp"`
	if !strings.HasPrefix(stderr.String(), want) {
		t.Fatalf("stderr = %q, want prefix %q", stderr.String(), want)
	}

	ed, err := editorcmd.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if got := ed.DataTableRowTypeFor("data/enemy.yaml"); got != reg.Match("data/enemy.yaml") {
		t.Fatal("editor did not use its command's row type")
	}
	if err := editor.RegisterDataTableType[enemy](ed, "other.yaml"); err != nil {
		t.Fatal(err)
	}
	if reg.Match("other.yaml") != nil {
		t.Fatal("editor registration changed the command's registry")
	}
}

func TestRunCheckAndRenameTextKeyWithDataTables(t *testing.T) {
	type item struct {
		ID   string   `table:"id,key"`
		Name string   `table:"name,textkey"`
		Tags []string `table:"tags,textkey"`
	}
	type shopOffer struct {
		ID    string `table:"id,key"`
		Label string `table:"label,textkey"`
	}
	reg := datatable.NewRegistry()
	if err := datatable.RegisterRowType[item](reg, "data/items.yaml"); err != nil {
		t.Fatal(err)
	}
	if err := datatable.RegisterRowType[shopOffer](reg, "data/shop.yaml"); err != nil {
		t.Fatal(err)
	}

	dir := writeProject(t, map[string]string{
		"screens/hud.screen.yaml": "version: 1\nname: hud\ndesignWidth: 640\ndesignHeight: 360\nnodes:\n  - id: title\n    type: label\n    width: 240\n    height: 32\n    textKey: item.potion.small\n",
		"locales/en.yaml":         "version: 1\nlocale: en\nstrings:\n  item.potion.small: Small Potion\n  item.tag.heal: Heal\n",
		"locales/ja.yaml":         "version: 1\nlocale: ja\nstrings:\n  item.potion.small: 小ポーション\n",
		"data/items.yaml":         "version: 1\nrows:\n  - id: potion\n    name: item.potion.small\n    tags: [item.tag.heal]\n",
		"data/shop.yaml":          "version: 1\nrows:\n  - id: pack\n    label: item.potion.small\n",
	})

	// -check catches missing textkey in ja with file, line, column, and screen-check wording.
	var stdout, stderr bytes.Buffer
	opts := editorcmd.Options{DataTables: reg, Stdout: &stdout}
	err := editorcmd.Run([]string{"-check", dir}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -check")
	})
	if err == nil {
		t.Fatalf("Run(-check) succeeded, want missing locale problem")
	}
	wantCheck := filepath.Join(dir, "data", "items.yaml") + `:5:12: row 1 (locale "ja"): tags "item.tag.heal" is missing from locale "ja"`
	if !strings.Contains(stderr.String(), wantCheck) {
		t.Fatalf("stderr = %q, want %q", stderr.String(), wantCheck)
	}

	// -rename-text-key -dry-run lists screen, string tables, and both data tables without modifying disk.
	stdout.Reset()
	stderr.Reset()
	if err := editorcmd.Run([]string{"-rename-text-key", dir, "-dry-run", "--", "item.potion.small", "item.potion.minor"}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -rename-text-key")
	}); err != nil {
		t.Fatalf("Run(-rename-text-key -dry-run): %v (stderr: %s)", err, stderr.String())
	}
	dryOut := stdout.String()
	for _, want := range []string{
		filepath.Join(dir, "data", "items.yaml") + `:4: update data table text key "item.potion.small"`,
		filepath.Join(dir, "data", "shop.yaml") + `:4: update data table text key "item.potion.small"`,
		filepath.Join(dir, "locales", "en.yaml") + `:4: update string key "item.potion.small"`,
		filepath.Join(dir, "locales", "ja.yaml") + `:4: update string key "item.potion.small"`,
		filepath.Join(dir, "screens", "hud.screen.yaml") + `:10: update text key "item.potion.small"`,
		"write " + filepath.Join(dir, "data", "items.yaml"),
		"write " + filepath.Join(dir, "data", "shop.yaml"),
	} {
		if !strings.Contains(dryOut, want) {
			t.Errorf("dry-run stdout missing %q:\n%s", want, dryOut)
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "data", "items.yaml")); !strings.Contains(string(raw), "name: item.potion.small") {
		t.Fatalf("dry-run modified data/items.yaml:\n%s", raw)
	}

	// -rename-text-key applies all rewrites across screen, string tables, and both data tables.
	stdout.Reset()
	stderr.Reset()
	if err := editorcmd.Run([]string{"-rename-text-key", dir, "--", "item.potion.small", "item.potion.minor"}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -rename-text-key")
	}); err != nil {
		t.Fatalf("Run(-rename-text-key): %v (stderr: %s)", err, stderr.String())
	}
	for _, rel := range []string{"data/items.yaml", "data/shop.yaml", "locales/en.yaml", "locales/ja.yaml", "screens/hud.screen.yaml"} {
		raw, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "item.potion.minor") || strings.Contains(string(raw), "item.potion.small") {
			t.Errorf("%s not rewritten cleanly:\n%s", rel, raw)
		}
	}

	// Flag validation errors.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-dry-run"}, "-dry-run requires -rename-text-key"},
		{[]string{"-check", dir, "-rename-text-key", dir, "a", "b"}, "cannot be used together"},
		{[]string{"-rename-text-key", dir, "only_one"}, "old text key and new text key"},
	} {
		stderr.Reset()
		err := editorcmd.Run(tc.args, opts, &stderr, func(*editor.Editor) {
			t.Error("launch called")
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Run(%q) = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestRunAssetsDataTablesAndCheckSkipsOutputDir(t *testing.T) {
	type drop struct {
		ID     string  `table:"id,key" schema:"required"`
		Item   string  `table:"item" schema:"required"`
		Weight float64 `table:"weight,server" schema:"required,minimum=0"`
		Note   string  `table:"note,client"`
	}
	reg := datatable.NewRegistry()
	// Register with a basename pattern so we also verify -check skips build/client/data!
	if err := datatable.RegisterRowType[drop](reg, "drops.yaml"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	files := map[string]string{
		"game.yaml": `version: 2
name: Drops
id: dev.example.drops
appVersion: 0.1.0
window:
  width: 640
  height: 360
assets:
  dataTables:
    - in: data
      out: build/client/data
      side: client
`,
		"data/drops.yaml": `version: 1
rows:
  - id: d1
    item: sword
    weight: 0.25
    note: Rare blade
`,
	}
	for rel, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	gameYAML := filepath.Join(dir, "game.yaml")
	var stdout, stderr bytes.Buffer
	opts := editorcmd.Options{DataTables: reg, Stdout: &stdout}

	// Build via -assets.
	if err := editorcmd.Run([]string{"-assets", gameYAML}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -assets")
	}); err != nil {
		t.Fatalf("Run(-assets): %v (stderr: %s)", err, stderr.String())
	}
	if want := "built datatable build/client/data\n1 built, 0 up to date\n"; stdout.String() != want {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}

	// Verify stripped output has no server column and loads with full row type.
	clientBytes, err := os.ReadFile(filepath.Join(dir, "build", "client", "data", "drops.yaml"))
	if err != nil {
		t.Fatalf("read stripped drops.yaml: %v", err)
	}
	if strings.Contains(string(clientBytes), "weight") {
		t.Fatalf("stripped drops.yaml leaked server column weight:\n%s", clientBytes)
	}
	loaded, err := datatable.LoadYAML[drop]("drops.yaml", clientBytes)
	if err != nil || len(loaded) != 1 || loaded[0].Weight != 0 || loaded[0].Note != "Rare blade" {
		t.Fatalf("LoadYAML[drop] = (%+v, %v)", loaded, err)
	}

	// -assets-check reports up to date.
	stdout.Reset()
	stderr.Reset()
	if err := editorcmd.Run([]string{"-assets", gameYAML, "-assets-check"}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -assets -assets-check")
	}); err != nil {
		t.Fatalf("Run(-assets -assets-check): %v (stderr: %s)", err, stderr.String())
	}
	if want := "1 up to date\n"; stdout.String() != want {
		t.Fatalf("-assets-check stdout = %q, want %q", stdout.String(), want)
	}

	// -check skips generated build/client/data even with basename pattern "drops.yaml"
	// (otherwise required server column `weight` would fail on the stripped file!).
	stdout.Reset()
	stderr.Reset()
	if err := editorcmd.Run([]string{"-check", dir}, opts, &stderr, func(*editor.Editor) {
		t.Error("launch called on -check")
	}); err != nil {
		t.Fatalf("Run(-check) after -assets failed: %v (stderr: %s)", err, stderr.String())
	}

	// Unregistered table under data/ causes -assets to fail.
	if err := os.WriteFile(filepath.Join(dir, "data", "unknown.yaml"), []byte("version: 1\nrows: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := editorcmd.Run([]string{"-assets", gameYAML}, opts, &stderr, nil); err == nil || !strings.Contains(err.Error(), "matches no registered data table row type") {
		t.Fatalf("Run(-assets) with unregistered table = %v, want unregistered table error", err)
	}

	// Flag validation errors for -assets.
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-force"}, "-force, -assets-check, and -resources require -assets"},
		{[]string{"-assets-check"}, "-force, -assets-check, and -resources require -assets"},
		{[]string{"-resources"}, "-force, -assets-check, and -resources require -assets"},
		{[]string{"-assets", gameYAML, "-force", "-assets-check"}, "-force and -assets-check cannot be used together"},
		{[]string{"-assets", gameYAML, "-check", dir}, "cannot be used together"},
		{[]string{"-assets", gameYAML, "extra"}, "-assets takes no extra arguments"},
	} {
		stderr.Reset()
		err := editorcmd.Run(tc.args, opts, &stderr, func(*editor.Editor) {
			t.Error("launch called")
		})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("Run(%q) = %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestNewWiresDefaultAgentDrafters(t *testing.T) {
	ed, err := editorcmd.New(editorcmd.Options{})
	if err != nil {
		t.Fatalf("editorcmd.New: %v", err)
	}
	if ed.MergeSuggester == nil {
		t.Fatal("editorcmd.New left MergeSuggester nil")
	}
	if ed.CommitMessageDrafter == nil {
		t.Fatal("editorcmd.New left CommitMessageDrafter nil")
	}
	if ed.AutomationDrafter == nil {
		t.Fatal("editorcmd.New left AutomationDrafter nil")
	}

	// With no agent connected, drafting falls back quietly to rule-based attribution.
	draft, err := ed.DraftAutomationFromWords("Before iOS export, check frame time on a phone profile")
	if err != nil {
		t.Fatalf("DraftAutomationFromWords (no agent): %v", err)
	}
	if draft.Source != "rule" || draft.FallbackNote != "" {
		t.Fatalf("no-agent draft = (source=%q, note=%q), want (rule, empty)", draft.Source, draft.FallbackNote)
	}

	// With a connected scripted agent runner, the wired drafter uses the agent's JSON reply.
	ed.AgentRunner = editor.AgentRunnerFunc(func(ctx context.Context, req editor.AgentRequest, emit func(editor.AgentEvent)) error {
		emit(editor.AgentEvent{
			Kind: editor.AgentEventMessage,
			Text: `{"id":"ios-perf-gate","name":"Before iOS export","enabled":true,"trigger":{"event":"before_export","platform":"ios"},"instruction":"checks frame budget on iPhone SE profile"}`,
		})
		emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		return nil
	})
	draft, err = ed.DraftAutomationFromWords("Before iOS export, check frame time on a phone profile")
	if err != nil {
		t.Fatalf("DraftAutomationFromWords (scripted agent): %v", err)
	}
	if draft.Source != "agent" || draft.Rule.ID != "ios-perf-gate" {
		t.Fatalf("agent draft = (source=%q, id=%q), want (agent, ios-perf-gate)", draft.Source, draft.Rule.ID)
	}
}

func TestAttachScriptPluginsAndRequirePluginsWithScriptPlugin(t *testing.T) {
	dir := writeProject(t, map[string]string{
		"game.yaml":                    gameYAML + "plugins:\n  - name: tidy\n",
		"scenes/room.scene.yaml":       "version: 2\nname: Room\nlayers: []\n",
		"editor/plugins/tidy/mod.yaml": "manifestVersion: 2\nid: dev.example.tidy\nname: Tidy\nversion: 1.0.0\ntarget: editor\nentry: plugin.ts\ncapabilities: [editor.command]\n",
		"editor/plugins/tidy/plugin.ts": `import { registerCommand } from "editor";
registerCommand("hello", "Hello", () => {});
`,
	})
	var stderr bytes.Buffer
	var shown *editor.Editor
	if err := editorcmd.Run([]string{dir}, editorcmd.Options{RequirePlugins: true}, &stderr, func(ed *editor.Editor) { shown = ed }); err != nil || shown == nil {
		t.Fatalf("Run with RequirePlugins for script plugin = %v, shown=%v", err, shown)
	}

	// Missing script plugin under editor/plugins/ is still refused by RequirePlugins.
	missingDir := writeProject(t, map[string]string{
		"game.yaml":              gameYAML + "plugins:\n  - name: absent\n",
		"scenes/room.scene.yaml": "version: 2\nname: Room\nlayers: []\n",
	})
	if err := editorcmd.Run([]string{missingDir}, editorcmd.Options{RequirePlugins: true}, &stderr, func(*editor.Editor) { t.Error("shown") }); err == nil || !strings.Contains(err.Error(), "absent") {
		t.Fatalf("Run with missing script plugin = %v, want error naming absent", err)
	}

	// AttachScriptPlugins enforces capability consent and enables the plugin once approved.
	settingsPath := filepath.Join(t.TempDir(), "editor.yaml")
	if err := shown.LoadSettings(settingsPath); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		editorcmd.AttachScriptPlugins(cx, shown, &stderr)
		return editor.EditorView(cx, shown)
	}, nsgotest.Size(1200, 800))
	app.Settle()

	if shown.PluginEnabled("tidy") {
		t.Fatal("AttachScriptPlugins enabled script plugin before consent")
	}
	if !shown.PluginConsentOpen() {
		t.Fatal("AttachScriptPlugins did not open consent dialog")
	}
	app.Press("id:plugin-consent-allow")
	app.Settle()

	if !shown.PluginEnabled("tidy") {
		t.Fatalf("script plugin did not enable after consent (stderr: %s)", stderr.String())
	}
	if _, ok := shown.Command("plugin.tidy.hello"); !ok {
		t.Fatal("script plugin command not registered after consent")
	}
}

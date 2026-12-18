package editor_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTypedFieldsDefaultInspectorControls(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", "version: 1\nname: TypedTest\nid: dev.nsgo.game.typedtest\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: room\n  scenes:\n    - name: room\n      path: scenes/room.scene.yaml\n")
	write("nsgo.yaml", "name: TypedTest\nid: dev.nsgo.game.typedtest\nversion: 0.1.0\n")
	write("curves/door.curve.yaml", "type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n  - time: 1\n    value: 1\n")
	write("materials/wood.material.yaml", "type: material\nversion: 1\n")
	write("scenes/enemy.scene.yaml", "version: 2\nlayers:\n  - name: actors\n    objects:\n      - id: slime\n")
	write("scenes/room.scene.yaml", `version: 2
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            tint: "#ffcc00"
      - id: switch_2
        components:
          switch: {}
`)

	reg := sceneformat.NewComponentRegistry()
	// None of these fields set Field.Editor — they get rich pickers automatically from their FieldKind.
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve"},
			{Name: "spawnScene", Kind: sceneformat.FieldScene},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	ed.SelectObject("door_1")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 1600))
	app.WaitUntil(5*time.Second, func() bool { return !ed.CheckingProblems() })
	app.Settle()

	// 1. FieldColor gets a ColorWell + color input automatically and refuses a value that is not a CSS color.
	if !app.Exists("id:inspector-comp-door-tint-well") {
		t.Fatal("FieldColor did not render default ColorWell control")
	}
	app.Clear("id:inspector-comp-door-tint")
	app.Type("id:inspector-comp-door-tint", "notacolor")
	app.Submit("id:inspector-comp-door-tint")
	app.Settle()
	if got, _ := ed.ComponentField("door_1", "door", "tint"); got != "#ffcc00" {
		t.Fatalf("FieldColor accepted 'notacolor', tint=%q", got)
	}
	app.Clear("id:inspector-comp-door-tint")
	app.Type("id:inspector-comp-door-tint", "#112233aa")
	app.Submit("id:inspector-comp-door-tint")
	app.Settle()
	if got, _ := ed.ComponentField("door_1", "door", "tint"); got != "#112233aa" {
		t.Fatalf("FieldColor after hex edit = %q, want #112233aa", got)
	}

	// 2. FieldObject gets an object picker listing scene object IDs.
	app.Press("id:inspector-comp-door-target")
	if !app.Exists("role:option switch_2") {
		t.Fatal("FieldObject default control missing switch_2 option")
	}
	app.Press("role:option switch_2")
	app.Settle()
	if got, _ := ed.ComponentField("door_1", "door", "target"); got != "switch_2" {
		t.Fatalf("FieldObject target = %q, want switch_2", got)
	}

	// 3. FieldResource with ResourceKind: "curve" filters project files to *.curve.yaml.
	app.Press("id:inspector-comp-door-openCurve")
	if !app.Exists("role:option curves/door.curve.yaml") {
		t.Fatal("FieldResource(curve) missing curves/door.curve.yaml")
	}
	if app.Exists("role:option materials/wood.material.yaml") {
		t.Fatal("FieldResource(curve) listed non-curve material file")
	}
	app.Press("role:option curves/door.curve.yaml")
	app.Settle()
	if got, _ := ed.ComponentField("door_1", "door", "openCurve"); got != "curves/door.curve.yaml" {
		t.Fatalf("FieldResource openCurve = %q, want curves/door.curve.yaml", got)
	}

	// 4. FieldScene filters project files to *.scene.yaml.
	app.Press("id:inspector-comp-door-spawnScene")
	if !app.Exists("role:option scenes/enemy.scene.yaml") {
		t.Fatal("FieldScene missing scenes/enemy.scene.yaml")
	}
	if app.Exists("role:option curves/door.curve.yaml") {
		t.Fatal("FieldScene listed non-scene curve file")
	}
	app.Press("role:option scenes/enemy.scene.yaml")
	app.Settle()
	if got, _ := ed.ComponentField("door_1", "door", "spawnScene"); got != "scenes/enemy.scene.yaml" {
		t.Fatalf("FieldScene spawnScene = %q, want scenes/enemy.scene.yaml", got)
	}
}

func TestSetObjectIDRewritesFieldObjectReferencesWithUndoRedo(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "label", Kind: sceneformat.FieldString},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	doc, err := sceneformat.ParseWith([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: switch_2
        components:
          switch: {}
      - id: door_1
        components:
          door:
            target: switch_2
            label: switch_2
        children:
          - id: latch
            components:
              door:
                target: switch_2
      - id: kit_a
        scene: scenes/kit.scene.yaml
        overrides:
          inner_door:
            components:
              door:
                target: switch_2
      - id: external_door
        components:
          door:
            target: kit_a/inner_switch
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	kitDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: inner_door
        components:
          door: {}
      - id: inner_switch
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}

	res := testSceneAssetResolver{
		AtlasMap: sceneformat.AtlasMap{},
		scenes:   map[string]*sceneformat.SceneDoc{"scenes/kit.scene.yaml": kitDoc},
	}
	ed, err := editor.New(doc, res)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}

	// Rename switch_2 -> floor_pad: rewrites door_1.target, latch.target, and kit_a's override target,
	// while leaving plain FieldString door_1.label untouched.
	steps := ed.History.Index()
	if err := ed.SetObjectID("switch_2", "floor_pad"); err != nil {
		t.Fatalf("SetObjectID(switch_2 -> floor_pad): %v", err)
	}
	if ed.History.Index() != steps+1 {
		t.Fatalf("SetObjectID pushed %d steps, want 1", ed.History.Index()-steps)
	}
	if got, _ := ed.ComponentField("door_1", "door", "target"); got != "floor_pad" {
		t.Fatalf("door_1.target = %q, want floor_pad", got)
	}
	if got, _ := ed.ComponentField("door_1", "door", "label"); got != "switch_2" {
		t.Fatalf("door_1.label (FieldString) = %q, want unchanged switch_2", got)
	}
	if got, _ := ed.ComponentField("latch", "door", "target"); got != "floor_pad" {
		t.Fatalf("latch.target = %q, want floor_pad", got)
	}
	kitObj, _, _ := ed.FindObject("kit_a")
	if got := kitObj.Overrides["inner_door"].Components["door"].(map[string]any)["target"]; got != "floor_pad" {
		t.Fatalf("kit_a override target = %q, want floor_pad", got)
	}

	// Undo restores all FieldObject references in the same single undo step.
	if !ed.Undo() {
		t.Fatal("Undo returned false")
	}
	if got, _ := ed.ComponentField("door_1", "door", "target"); got != "switch_2" {
		t.Fatalf("after Undo door_1.target = %q, want switch_2", got)
	}
	if got, _ := ed.ComponentField("latch", "door", "target"); got != "switch_2" {
		t.Fatalf("after Undo latch.target = %q, want switch_2", got)
	}
	kitObj, _, _ = ed.FindObject("kit_a")
	if got := kitObj.Overrides["inner_door"].Components["door"].(map[string]any)["target"]; got != "switch_2" {
		t.Fatalf("after Undo kit_a override target = %q, want switch_2", got)
	}

	// Redo reapplies all rewrites.
	if !ed.Redo() {
		t.Fatal("Redo returned false")
	}
	if got, _ := ed.ComponentField("door_1", "door", "target"); got != "floor_pad" {
		t.Fatalf("after Redo door_1.target = %q, want floor_pad", got)
	}

	// Renaming an instancing object (kit_a -> airlock) rewrites prefixed FieldObject targets (kit_a/inner_switch -> airlock/inner_switch).
	if err := ed.SetObjectID("kit_a", "airlock"); err != nil {
		t.Fatalf("SetObjectID(kit_a -> airlock): %v", err)
	}
	if got, _ := ed.ComponentField("external_door", "door", "target"); got != "airlock/inner_switch" {
		t.Fatalf("external_door.target = %q, want airlock/inner_switch", got)
	}
	if !ed.Undo() {
		t.Fatal("Undo instance rename returned false")
	}
	if got, _ := ed.ComponentField("external_door", "door", "target"); got != "kit_a/inner_switch" {
		t.Fatalf("after Undo external_door.target = %q, want kit_a/inner_switch", got)
	}
}

func TestMoveFileRewritesComponentSceneAndResourceFieldsInEditor(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("game.yaml", "version: 1\nname: MoveTest\nid: dev.nsgo.game.movetest\nappVersion: 0.1.0\nwindow:\n  width: 960\n  height: 540\nautoload:\n  mainScene: room\n  scenes:\n    - name: room\n      path: scenes/room.scene.yaml\n")
	write("nsgo.yaml", "name: MoveTest\nid: dev.nsgo.game.movetest\nversion: 0.1.0\n")
	write("curves/door.curve.yaml", "type: curve\nversion: 1\nkeys:\n  - time: 0\n    value: 0\n  - time: 1\n    value: 1\n")
	write("scenes/enemy.scene.yaml", "version: 2\nlayers:\n  - name: actors\n    objects:\n      - id: slime\n")
	write("scenes/room.scene.yaml", `version: 2
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
`)

	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve"},
			{Name: "spawnScene", Kind: sceneformat.FieldScene},
		},
	})

	ed, err := editor.New(nil, sceneformat.AtlasMap{})
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}

	if err := ed.MoveFile("curves/door.curve.yaml", "curves/heavy_door.curve.yaml"); err != nil {
		t.Fatalf("MoveFile curve: %v", err)
	}
	if got, _ := ed.ComponentField("door_1", "door", "openCurve"); got != "curves/heavy_door.curve.yaml" {
		t.Fatalf("in-memory openCurve = %q, want curves/heavy_door.curve.yaml", got)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, "scenes/room.scene.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "openCurve: curves/heavy_door.curve.yaml") {
		t.Fatalf("on-disk room.scene.yaml did not rewrite openCurve:\n%s", onDisk)
	}

	if !ed.Undo() {
		t.Fatal("Undo MoveFile returned false")
	}
	if got, _ := ed.ComponentField("door_1", "door", "openCurve"); got != "curves/door.curve.yaml" {
		t.Fatalf("after Undo in-memory openCurve = %q, want curves/door.curve.yaml", got)
	}
}

type testSceneAssetResolver struct {
	sceneformat.AtlasMap
	scenes map[string]*sceneformat.SceneDoc
}

func (r testSceneAssetResolver) Scene(path string) (*sceneformat.SceneDoc, error) {
	if doc, ok := r.scenes[path]; ok {
		return doc, nil
	}
	return nil, os.ErrNotExist
}

func TestPlayPrefixesInstancedFieldObjectAndReportsComponentErrors(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "door",
		Fields: []sceneformat.Field{{Name: "target", Kind: sceneformat.FieldObject}},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})
	kit := func(target string) *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: inner_door
        components:
          door:
            target: ` + target + `
      - id: inner_switch
        components:
          switch: {}
`))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	room := []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: kit_a
        scene: scenes/kit.scene.yaml
`)
	play := func(t *testing.T, kitDoc *sceneformat.SceneDoc) *editor.Editor {
		t.Helper()
		doc, err := sceneformat.Parse(room)
		if err != nil {
			t.Fatal(err)
		}
		ed, err := editor.New(doc, testSceneAssetResolver{
			AtlasMap: sceneformat.AtlasMap{},
			scenes:   map[string]*sceneformat.SceneDoc{"scenes/kit.scene.yaml": kitDoc},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := ed.SetComponentRegistry(reg); err != nil {
			t.Fatalf("SetComponentRegistry: %v", err)
		}
		nsgotest.Start(t, func(cx *core.Scope) core.Node {
			if err := ed.PlayIn(cx); err != nil {
				t.Fatalf("PlayIn: %v", err)
			}
			return core.View{}
		})
		t.Cleanup(func() { _ = ed.Stop() })
		return ed
	}

	t.Run("prefixes relative IDs", func(t *testing.T) {
		ed := play(t, kit("inner_switch"))
		if got, _ := ed.ComponentField("kit_a/inner_door", "door", "target"); got != "kit_a/inner_switch" {
			t.Fatalf("play kit_a/inner_door.target = %q, want kit_a/inner_switch", got)
		}
	})

	t.Run("reports a refused component and still plays", func(t *testing.T) {
		ed := play(t, kit("no_such_switch"))
		if !ed.Playing() {
			t.Fatal("Play did not start")
		}
		found := false
		for _, entry := range ed.OutputEntries() {
			if strings.Contains(entry.Text, "no_such_switch") {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("Play dropped the component error; output = %+v", ed.OutputEntries())
		}
	})
}

func TestEditorInstancedFieldObjectOverridesPlaceObjectAndConnections(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
		},
		Handlers: []sceneformat.Handler{{Name: "open"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "tagger",
		Fields: []sceneformat.Field{
			{Name: "note", Kind: sceneformat.FieldString},
		},
	})

	kitDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            target: switch_2
            tint: "#ffcc00"
      - id: switch_2
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	levelDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: actors
    objects:
      - id: main_switch
        components:
          switch: {}
      - id: airlock
        scene: scenes/kit.scene.yaml
`))
	if err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(levelDoc, testSceneAssetResolver{
		AtlasMap: sceneformat.AtlasMap{},
		scenes:   map[string]*sceneformat.SceneDoc{"scenes/kit.scene.yaml": kitDoc},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(reg); err != nil {
		t.Fatalf("SetComponentRegistry: %v", err)
	}

	// 1. Rebuild resolves instanced FieldObject IDs so the inspector shows the prefixed ID.
	if got, ok := ed.ComponentField("airlock/door", "door", "target"); !ok || got != "airlock/switch_2" {
		t.Fatalf("airlock/door.target = (%#v, %v), want (airlock/switch_2, true)", got, ok)
	}

	// 2. Editing an unrelated field (tint) on an instanced object keeps the prefixed FieldObject target and validates cleanly.
	if err := ed.SetComponentField("airlock/door", "door", "tint", "#00ff88"); err != nil {
		t.Fatalf("SetComponentField(airlock/door, tint): %v", err)
	}
	if got, _ := ed.ComponentField("airlock/door", "door", "tint"); got != "#00ff88" {
		t.Fatalf("airlock/door.tint = %#v, want #00ff88", got)
	}
	if got, _ := ed.ComponentField("airlock/door", "door", "target"); got != "airlock/switch_2" {
		t.Fatalf("airlock/door.target after tint edit = %#v, want airlock/switch_2", got)
	}

	// 3. PlaceObject accepts FieldObject targeting an existing local or instanced object, and refuses a missing target.
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "outer_door",
		Components: map[string]any{
			"door": map[string]any{"target": "main_switch"},
		},
	}); err != nil {
		t.Fatalf("PlaceObject targeting existing local object: %v", err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "airlock_link",
		Components: map[string]any{
			"door": map[string]any{"target": "airlock/switch_2"},
		},
	}); err != nil {
		t.Fatalf("PlaceObject targeting existing instanced object: %v", err)
	}
	if _, err := ed.PlaceObject("actors", sceneformat.ObjectDoc{
		ID: "broken_door",
		Components: map[string]any{
			"door": map[string]any{"target": "no_such_switch"},
		},
	}); err == nil || !strings.Contains(err.Error(), "no_such_switch") {
		t.Fatalf("PlaceObject targeting missing object = %v, want unknown object error", err)
	}

	// 4. AddConnection and AddComponent succeed in a scene with instanced FieldObject references.
	if _, err := ed.AddConnection(sceneformat.ConnectionDoc{
		From:    "airlock/switch_2",
		Event:   "pressed",
		To:      "airlock/door",
		Handler: "open",
	}); err != nil {
		t.Fatalf("AddConnection: %v", err)
	}
	if err := ed.AddComponent("main_switch", "tagger"); err != nil {
		t.Fatalf("AddComponent: %v", err)
	}
}

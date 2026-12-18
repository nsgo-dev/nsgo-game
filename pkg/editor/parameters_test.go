package editor_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPromoteFieldToParameterOneUndoRemovesBoth(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Enemy",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "body",
						Components: map[string]any{
							"mover": map[string]any{"speed": 3.5},
						},
					},
				},
			},
		},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}

	beforeResolved := ed.Built.Doc.Clone()
	beforeResolved.Parameters = nil

	binding := sceneformat.ParameterBinding{
		Object:    "body",
		Component: "mover",
		Field:     "speed",
	}
	paramName, err := ed.PromoteFieldToParameter(binding, "", "Movement speed")
	if err != nil {
		t.Fatalf("PromoteFieldToParameter: %v", err)
	}
	if paramName != "speed" {
		t.Fatalf("paramName = %q, want %q", paramName, "speed")
	}
	if len(ed.Doc.Parameters) != 1 {
		t.Fatalf("len(Parameters) = %d, want 1", len(ed.Doc.Parameters))
	}
	p := ed.Doc.Parameters[0]
	if p.Name != "speed" || p.Type != sceneformat.ParameterFloat || p.Default != 3.5 {
		t.Fatalf("declared parameter = %+v, want float speed=3.5", p)
	}
	if !reflect.DeepEqual(p.Bind, []sceneformat.ParameterBinding{binding}) {
		t.Fatalf("parameter bind = %+v, want [%+v]", p.Bind, binding)
	}

	// Resolved objects must remain unchanged after promoting.
	afterResolved := ed.Built.Doc.Clone()
	afterResolved.Parameters = nil
	if !reflect.DeepEqual(beforeResolved, afterResolved) {
		t.Fatalf("promoting field changed resolved scene:\nbefore=%+v\nafter=%+v", beforeResolved, afterResolved)
	}

	// Editing the bound parameter default updates both Default and the bound field.
	if err := ed.SetSceneParameterDefault("speed", 6.25); err != nil {
		t.Fatalf("SetSceneParameterDefault: %v", err)
	}
	if ed.Doc.Parameters[0].Default != 6.25 {
		t.Fatalf("parameter default = %v, want 6.25", ed.Doc.Parameters[0].Default)
	}
	obj, _, _ := ed.FindObject("body")
	mover, _ := obj.Components["mover"].(map[string]any)
	if mover["speed"] != 6.25 {
		t.Fatalf("bound field speed = %v, want 6.25", mover["speed"])
	}

	// Undo default edit -> back to 3.5.
	ed.Undo()
	if ed.Doc.Parameters[0].Default != 3.5 {
		t.Fatalf("after undo default edit: default = %v, want 3.5", ed.Doc.Parameters[0].Default)
	}

	// One Undo removes both the parameter declaration and its binding.
	ed.Undo()
	if len(ed.Doc.Parameters) != 0 {
		t.Fatalf("after one Undo: len(Parameters) = %d, want 0", len(ed.Doc.Parameters))
	}
	if _, bound := ed.ParameterBindingFor("body", "mover", "", "speed"); bound {
		t.Fatal("binding still reported after Undo")
	}

	// Redo restores the declaration and binding.
	ed.Redo()
	if len(ed.Doc.Parameters) != 1 || ed.Doc.Parameters[0].Name != "speed" {
		t.Fatalf("after Redo: Parameters = %+v", ed.Doc.Parameters)
	}

	// Renaming inner object "body" updates the parameter binding in one undo step.
	if err := ed.SetObjectID("body", "chassis"); err != nil {
		t.Fatalf("SetObjectID: %v", err)
	}
	if got := ed.Doc.Parameters[0].Bind[0].Object; got != "chassis" {
		t.Fatalf("after rename: binding object = %q, want chassis", got)
	}
	ed.Undo()
	if got := ed.Doc.Parameters[0].Bind[0].Object; got != "body" {
		t.Fatalf("after rename Undo: binding object = %q, want body", got)
	}
}

func TestSetInstanceParameterAndMissingDeclarationProblem(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("game.yaml", "version: 2\nid: dev.example.params\nname: Params\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")
	writeFile("scenes/enemy.scene.yaml", `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    description: Move speed
    bind:
      - object: body
        component: mover
        field: speed
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`)
	writeFile("scenes/level.scene.yaml", `version: 4
layers:
  - name: main
    objects:
      - id: e1
        scene: scenes/enemy.scene.yaml
      - id: e2
        scene: scenes/enemy.scene.yaml
`)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectAssets = true
	t.Cleanup(ed.WaitForProblems)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenScene("scenes/level.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}

	if err := ed.SetInstanceParameter("e1", "speed", 8.0); err != nil {
		t.Fatalf("SetInstanceParameter e1: %v", err)
	}
	if err := ed.SetInstanceParameter("e1", "bogus", 1.0); err == nil {
		t.Fatal("expected error for unknown parameter name")
	}
	if err := ed.SetInstanceParameter("e1", "speed", "fast"); err == nil {
		t.Fatal("expected error for wrong parameter type")
	}

	e1Body, _ := ed.FindResolvedObject("e1/body")
	e2Body, _ := ed.FindResolvedObject("e2/body")
	if e1Body == nil || e2Body == nil {
		t.Fatalf("resolved bodies missing: e1=%v e2=%v", e1Body, e2Body)
	}
	if got := e1Body.Components["mover"].(map[string]any)["speed"]; got != 8.0 {
		t.Fatalf("e1/body.mover.speed = %#v, want 8.0", got)
	}
	if got := e2Body.Components["mover"].(map[string]any)["speed"]; got != 3.5 {
		t.Fatalf("e2/body.mover.speed = %#v, want 3.5 (default)", got)
	}

	// Clearing parameter returns instance to default.
	if err := ed.SetInstanceParameter("e1", "speed", nil); err != nil {
		t.Fatalf("clear parameter: %v", err)
	}
	e1Body, _ = ed.FindResolvedObject("e1/body")
	if got := e1Body.Components["mover"].(map[string]any)["speed"]; got != 3.5 {
		t.Fatalf("after clear: e1/body.mover.speed = %#v, want 3.5", got)
	}

	// Missing parameter declaration in reused scene is reported as a problem.
	writeFile("scenes/broken_level.scene.yaml", `version: 4
layers:
  - name: main
    objects:
      - id: e1
        scene: scenes/enemy.scene.yaml
        parameters:
          removedParam: 5.0
`)
	ed.CheckProblems()
	ed.WaitForProblems()
	foundProblem := false
	for _, p := range ed.Problems() {
		if p.File == "scenes/broken_level.scene.yaml" && strings.Contains(p.Message, `unknown parameter "removedParam"`) {
			foundProblem = true
			break
		}
	}
	if !foundProblem {
		t.Fatalf("expected missing parameter declaration problem, got %+v", ed.Problems())
	}
}

func TestInspectorPromoteActionAndInstanceParametersUI(t *testing.T) {
	dir := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("game.yaml", "version: 2\nid: dev.example.ui\nname: UI\nappVersion: 0.1.0\nwindow:\n  width: 640\n  height: 360\n")
	writeFile("scenes/enemy.scene.yaml", `version: 4
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`)

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.ProjectAssets = true
	t.Cleanup(ed.WaitForProblems)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	if err := ed.OpenScene("scenes/enemy.scene.yaml"); err != nil {
		t.Fatalf("OpenScene: %v", err)
	}
	ed.SelectObject("body")

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800))

	if app.Find("inspector-promote-comp-mover-speed") == nil {
		t.Fatal("expected promote button inspector-promote-comp-mover-speed on local component field")
	}
	app.Press("inspector-promote-comp-mover-speed")
	app.Settle()

	if len(ed.Doc.Parameters) != 1 || ed.Doc.Parameters[0].Name != "speed" {
		t.Fatalf("expected speed parameter after clicking promote, got %+v", ed.Doc.Parameters)
	}
	if app.Find("inspector-param-chip-speed") == nil {
		t.Fatal("expected bound parameter chip inspector-param-chip-speed after promote")
	}

	// Save enemy.scene.yaml and open a level instancing it: instance inspector lists parameters.
	if err := ed.Save(); err != nil {
		t.Fatalf("Save enemy: %v", err)
	}
	writeFile("scenes/level.scene.yaml", `version: 4
layers:
  - name: main
    objects:
      - id: enemy_1
        scene: scenes/enemy.scene.yaml
`)
	app.Post(func() {
		if err := ed.OpenScene("scenes/level.scene.yaml"); err != nil {
			t.Errorf("OpenScene level: %v", err)
		}
		ed.SelectObject("enemy_1")
	})
	app.Settle()

	if app.Find("inspector-instance-parameters") == nil {
		t.Fatal("expected inspector-instance-parameters section on scene instance")
	}
	if app.Find("inspector-param-speed") == nil {
		t.Fatal("expected inspector-param-speed control on scene instance")
	}
}

func TestSetSceneParameterDefaultTypedVecAndScrubUpdatesDefault(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Enemy",
		Parameters: []sceneformat.SceneParameter{
			{
				Name:    "pos",
				Type:    sceneformat.ParameterVec2,
				Default: []any{1.0, 2.0},
				Bind:    []sceneformat.ParameterBinding{{Object: "body", Field: "position"}},
			},
			{
				Name:    "angle",
				Type:    sceneformat.ParameterFloat,
				Default: 1.5,
				Bind:    []sceneformat.ParameterBinding{{Object: "body", Field: "rotation"}},
			},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "body", X: 1, Y: 2, Rotation: 1.5},
				},
			},
		},
	}
	ed, err := editor.New(doc, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Passing a typed []float64 vector to SetSceneParameterDefault must not panic and must update the object.
	if err := ed.SetSceneParameterDefault("pos", []float64{10.5, 20.25}); err != nil {
		t.Fatalf("SetSceneParameterDefault([]float64): %v", err)
	}
	body, _ := ed.FindResolvedObject("body")
	if body == nil || body.X != 10.5 || body.Y != 20.25 {
		t.Fatalf("body position after vec default edit = (%v, %v), want (10.5, 20.25)", body.X, body.Y)
	}

	// Scrubbing a parameter-bound object field updates the parameter default (so Resolve keeps the edit).
	if err := ed.BeginInspectorScrub(editor.InspectorScrubField{ObjectID: "body", Field: "rotation", Step: 0.5}); err != nil {
		t.Fatalf("BeginInspectorScrub: %v", err)
	}
	if _, err := ed.UpdateInspectorScrub(40, false); err != nil {
		t.Fatalf("UpdateInspectorScrub: %v", err)
	}
	if !ed.EndInspectorScrub() {
		t.Fatal("EndInspectorScrub returned false, want true")
	}
	if got := ed.Doc.Parameters[1].Default; got == 1.5 {
		t.Fatalf("angle parameter Default did not update after scrubbing bound field: %v", got)
	}
	body, _ = ed.FindResolvedObject("body")
	if float64(body.Rotation) != ed.Doc.Parameters[1].Default.(float64) {
		t.Fatalf("resolved body.Rotation = %v, want parameter Default %v", body.Rotation, ed.Doc.Parameters[1].Default)
	}
}

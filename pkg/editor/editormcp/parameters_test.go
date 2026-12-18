package editormcp_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

func openParameterProject(t *testing.T, mainScene string) (*editor.Editor, string) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"game.yaml": `version: 2
name: Parameter Demo
id: dev.nsgo.parameters
appVersion: 0.1.0
window:
  width: 640
  height: 360
autoload:
  mainScene: ` + mainScene + `
  scenes:
    - name: enemy
      path: scenes/enemy.scene.yaml
    - name: level
      path: scenes/level.scene.yaml
`,
		"scenes/enemy.scene.yaml": `version: 4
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
  - name: actors
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
        properties:
          hp: 10
`,
		"scenes/level.scene.yaml": `version: 4
layers:
  - name: actors
    objects:
      - id: enemy_1
        scene: scenes/enemy.scene.yaml
      - id: enemy_2
        scene: scenes/enemy.scene.yaml
        parameters:
          speed: 7.5
`,
	}
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ed.ProjectAssets = true
	t.Cleanup(ed.WaitForProblems)
	writeNoAutomations(t, dir)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	return ed, dir
}

func TestSceneEditSetParameterAndSceneReadReportsValues(t *testing.T) {
	ed, _ := openParameterProject(t, "level")
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Read open scene with objects: reports instance parameter values and declared parameters.
	var before editormcp.FileText
	structured(t, call(t, cs, editormcp.ToolSceneRead, map[string]any{"objects": true}), &before)
	if got := before.InstanceParameters["enemy_2"]["speed"]; got != 7.5 {
		t.Fatalf("before InstanceParameters[enemy_2][speed] = %#v, want 7.5", got)
	}
	var foundEnemy1 bool
	for _, o := range before.Objects {
		if o.ID == "enemy_1" {
			foundEnemy1 = true
			if len(o.DeclaredParameters) != 1 || o.DeclaredParameters[0].Name != "speed" {
				t.Fatalf("enemy_1 DeclaredParameters = %+v, want [speed]", o.DeclaredParameters)
			}
		}
	}
	if !foundEnemy1 {
		t.Fatal("enemy_1 missing from scene_read objects")
	}

	// set_parameter changes enemy_1's speed and resolves enemy_1/body.mover.speed.
	var editRes editormcp.EditResult
	structured(t, call(t, cs, editormcp.ToolSceneEdit, map[string]any{
		"edits": []map[string]any{
			{"op": "set_parameter", "id": "enemy_1", "name": "speed", "value": 9.25},
		},
	}), &editRes)
	if !editRes.Changed {
		t.Fatalf("set_parameter Changed = false, want true (%+v)", editRes)
	}

	var after editormcp.FileText
	structured(t, call(t, cs, editormcp.ToolSceneRead, map[string]any{"objects": true}), &after)
	if got := after.InstanceParameters["enemy_1"]["speed"]; got != 9.25 {
		t.Fatalf("after InstanceParameters[enemy_1][speed] = %#v, want 9.25", got)
	}
	for _, o := range after.Objects {
		if o.ID == "enemy_1" && o.Parameters["speed"] != 9.25 {
			t.Fatalf("after Objects[enemy_1].Parameters = %+v, want speed=9.25", o.Parameters)
		}
	}
	body, _ := ed.FindResolvedObject("enemy_1/body")
	if body == nil || body.Components["mover"].(map[string]any)["speed"] != 9.25 {
		t.Fatalf("resolved enemy_1/body mover.speed = %#v, want 9.25", body)
	}

	// Unknown parameter name and wrong type are refused without modifying the scene.
	badName := call(t, cs, editormcp.ToolSceneEdit, map[string]any{
		"edits": []map[string]any{
			{"op": "set_parameter", "id": "enemy_1", "name": "bogus", "value": 1},
		},
	})
	if !badName.IsError {
		t.Fatalf("expected error for unknown parameter, got %s", text(badName))
	}
	badType := call(t, cs, editormcp.ToolSceneEdit, map[string]any{
		"edits": []map[string]any{
			{"op": "set_parameter", "id": "enemy_1", "name": "speed", "value": "fast"},
		},
	})
	if !badType.IsError {
		t.Fatalf("expected error for wrong parameter type, got %s", text(badType))
	}
}

func TestSceneEditPromoteParameterAndReadDeclaration(t *testing.T) {
	ed, _ := openParameterProject(t, "enemy")
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	var editRes editormcp.EditResult
	structured(t, call(t, cs, editormcp.ToolSceneEdit, map[string]any{
		"edits": []map[string]any{
			{
				"op":          "promote_parameter",
				"id":          "body",
				"property":    "hp",
				"field":       "hp",
				"name":        "health",
				"description": "Starting hit points",
			},
		},
	}), &editRes)
	if !editRes.Changed {
		t.Fatalf("promote_parameter Changed = false, want true (%+v)", editRes)
	}

	var readRes editormcp.FileText
	structured(t, call(t, cs, editormcp.ToolSceneRead, map[string]any{}), &readRes)
	if len(readRes.Parameters) != 2 {
		t.Fatalf("Parameters = %+v, want 2 parameters", readRes.Parameters)
	}
	if p := readRes.Parameters[1]; p.Name != "health" || p.Default != float64(10) && p.Default != 10 {
		t.Fatalf("promoted parameter = %+v, want health=10", p)
	}

	// One Undo removes the promoted parameter.
	ed.Undo()
	if len(ed.Doc.Parameters) != 1 {
		t.Fatalf("after Undo: len(Parameters) = %d, want 1", len(ed.Doc.Parameters))
	}
}

func TestSceneEditSetParameterOnInheritingSceneWithOwnDeclaration(t *testing.T) {
	ed, dir := openParameterProject(t, "enemy")
	childPath := filepath.Join(dir, "scenes", "elite.scene.yaml")
	childYAML := `version: 4
inherits: scenes/enemy.scene.yaml
parameters:
  - name: aura
    type: float
    default: 0.5
    bind:
      - object: shield
        field: alpha
layers:
  - name: actors
    objects:
      - id: shield
        alpha: 0.5
`
	if err := os.WriteFile(childPath, []byte(childYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenScene("scenes/elite.scene.yaml"); err != nil {
		t.Fatalf("OpenScene elite: %v", err)
	}
	s := editormcp.New(ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Set inherited base parameter "speed" (updates ParameterValues) and own declared parameter "aura" (updates Parameters[0].Default).
	var res editormcp.EditResult
	structured(t, call(t, cs, editormcp.ToolSceneEdit, map[string]any{
		"edits": []map[string]any{
			{"op": "set_parameter", "name": "speed", "value": 8.0},
			{"op": "set_parameter", "name": "aura", "value": 0.75},
		},
	}), &res)
	if !res.Changed {
		t.Fatalf("Changed = false, want true (%+v)", res)
	}
	if got := ed.Doc.ParameterValues["speed"]; got != 8.0 {
		t.Fatalf("ParameterValues[speed] = %#v, want 8.0", got)
	}
	if got := ed.Doc.Parameters[0].Default; got != 0.75 {
		t.Fatalf("Parameters[0].Default = %#v, want 0.75", got)
	}
}

package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckPartitionDiagnostics(t *testing.T) {
	t.Run("undeclared data layer reports exact line", func(t *testing.T) {
		scene := `version: 4
dataLayers:
  - name: night
layers:
  - name: world
    objects:
      - id: lantern
        x: 10
        y: 10
        dataLayers:
          - mystery_layer
`
		report, err := assetcheck.Check(fstest.MapFS{
			"scenes/level.scene.yaml": {Data: []byte(scene)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Problems) != 1 {
			t.Fatalf("got %d problems, want 1: %v", len(report.Problems), report.Problems)
		}
		p := report.Problems[0]
		if p.File != "scenes/level.scene.yaml" || p.Line != 11 {
			t.Fatalf("problem location = %s:%d, want scenes/level.scene.yaml:11 (%s)", p.File, p.Line, p.Message)
		}
		if !strings.Contains(p.Message, "undeclared data layer") {
			t.Fatalf("message = %q, want undeclared data layer", p.Message)
		}
	})

	t.Run("over-budget cell and cross-cell connection report exact lines", func(t *testing.T) {
		scene := `version: 4
partition:
  cellSize: 100
  loadRadius: 1
  unloadRadius: 2
  maxObjectsPerCell: 2
layers:
  - name: world
    objects:
      - id: a
        x: 10
        y: 10
      - id: b
        x: 20
        y: 10
      - id: c
        x: 30
        y: 10
      - id: far_target
        x: 250
        y: 10
      - id: always_target
        x: 500
        y: 10
        alwaysLoaded: true
connections:
  - from: a
    event: pressed
    to: always_target
    handler: open
  - from: a
    event: pressed
    to: far_target
    handler: open
`
		report, err := assetcheck.Check(fstest.MapFS{
			"scenes/world.scene.yaml": {Data: []byte(scene)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Problems) != 2 {
			t.Fatalf("got %d problems, want 2: %v", len(report.Problems), report.Problems)
		}
		budgetFound := false
		crossFound := false
		for _, p := range report.Problems {
			if p.File != "scenes/world.scene.yaml" {
				t.Errorf("unexpected file %q", p.File)
			}
			if strings.Contains(p.Message, "maxObjectsPerCell budget") {
				budgetFound = true
				if p.Line != 6 {
					t.Errorf("budget problem line = %d, want 6 (%s)", p.Line, p.Message)
				}
			}
			if strings.Contains(p.Message, "crosses partition cells") {
				crossFound = true
				if p.Line != 33 {
					t.Errorf("cross-cell problem line = %d, want 33 (%s)", p.Line, p.Message)
				}
				if p.Object != "a" {
					t.Errorf("cross-cell problem object = %q, want a", p.Object)
				}
			}
		}
		if !budgetFound || !crossFound {
			t.Fatalf("missing expected problems (budget=%v cross=%v): %v", budgetFound, crossFound, report.Problems)
		}
	})

	t.Run("same-cell and alwaysLoaded connections pass cleanly", func(t *testing.T) {
		scene := `version: 4
partition:
  cellSize: 100
  loadRadius: 1
  unloadRadius: 2
  maxObjectsPerCell: 4
layers:
  - name: world
    objects:
      - id: btn
        x: 10
        y: 10
      - id: door
        x: 50
        y: 10
      - id: hud
        x: 500
        y: 10
        alwaysLoaded: true
connections:
  - from: btn
    event: pressed
    to: door
    handler: open
  - from: btn
    event: pressed
    to: hud
    handler: notify
`
		report, err := assetcheck.Check(fstest.MapFS{
			"scenes/clean.scene.yaml": {Data: []byte(scene)},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Problems) != 0 {
			t.Fatalf("unexpected problems: %v", report.Problems)
		}
	})
}

func TestCheckPartitionSizesModelObjects(t *testing.T) {
	scene := `version: 4
partition:
  cellSize: 32
  loadRadius: 1
  unloadRadius: 2
  plane: xz
  maxObjectsPerCell: 1
  grids:
    - name: far
      cellSize: 128
      loadRadius: 1
      unloadRadius: 2
layers:
  - name: world
    objects:
      - id: castle
        x: 16
        posZ: 16
        model: models/castle.obj
      - id: rock
        x: 10
        posZ: 10
`
	// The castle is 96 units square, so it goes to the far grid and leaves the rock alone in its 32-unit cell.
	report, err := assetcheck.Check(fstest.MapFS{
		"scenes/world.scene.yaml": {Data: []byte(scene)},
		"models/castle.obj":       {Data: []byte("o Castle\nv -48 0 -48\nv 48 0 -48\nv 48 20 48\nv -48 20 48\nf 1 2 3\nf 1 3 4\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 0 {
		t.Fatalf("problems = %v, want none", report.Problems)
	}

	// A model that does not load is reported once, by the model check, and its object is placed by its pivot.
	report, err = assetcheck.Check(fstest.MapFS{
		"scenes/world.scene.yaml": {Data: []byte(scene)},
		"models/castle.obj":       {Data: []byte("o Castle\nf 1 2 3\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	var model, budget int
	for _, p := range report.Problems {
		switch {
		case p.File == "models/castle.obj":
			model++
		case strings.Contains(p.Message, "maxObjectsPerCell"):
			budget++
		default:
			t.Errorf("unexpected problem %s:%d: %s", p.File, p.Line, p.Message)
		}
	}
	if model != 1 || budget != 1 {
		t.Fatalf("problems = %v, want one against the model and one over-budget cell", report.Problems)
	}

	// A modelNode the model lacks is reported once, by the model check, and the budgets are still checked with the object at its pivot.
	report, err = assetcheck.Check(fstest.MapFS{
		"scenes/world.scene.yaml": {Data: []byte(strings.Replace(scene, "model: models/castle.obj\n", "model: models/castle.obj\n        modelNode: Gate\n", 1))},
		"models/castle.obj":       {Data: []byte("o Castle\nv -48 0 -48\nv 48 0 -48\nv 48 20 48\nv -48 20 48\nf 1 2 3\nf 1 3 4\n")},
	})
	if err != nil {
		t.Fatal(err)
	}
	var node int
	budget = 0
	for _, p := range report.Problems {
		switch {
		case strings.Contains(p.Message, `modelNode "Gate"`):
			node++
		case strings.Contains(p.Message, "maxObjectsPerCell"):
			budget++
		default:
			t.Errorf("unexpected problem %s:%d: %s", p.File, p.Line, p.Message)
		}
	}
	if node != 1 || budget != 1 {
		t.Fatalf("problems = %v, want one against the modelNode and one over-budget cell", report.Problems)
	}
}

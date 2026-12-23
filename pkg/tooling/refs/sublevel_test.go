package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndCheckSubLevelDataLayers(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte(gameHead)},
		"levels/root.scene.yaml": {Data: []byte(`version: 4
name: Courtyard
dataLayers:
  - name: geo
    file: levels/geo.scene.yaml
  - name: lighting
    file: levels/lighting.layer.yaml
layers:
  - name: main
    objects:
      - id: player
`)},
		"levels/geo.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: wall
        material: materials/stone.material.yaml
`)},
		"levels/lighting.layer.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: lamp
`)},
		"materials/stone.material.yaml": {Data: []byte("version: 1\nkind: material\n")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := proj.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}

	// Verify both sub-level references and transitive material reference were recorded.
	var sawGeo, sawLighting, sawMat bool
	for _, r := range proj.Refs {
		if r.File == "levels/root.scene.yaml" && r.Field == refs.FieldDataLayer && r.Target == "levels/geo.scene.yaml" {
			sawGeo = true
		}
		if r.File == "levels/root.scene.yaml" && r.Field == refs.FieldDataLayer && r.Target == "levels/lighting.layer.yaml" {
			sawLighting = true
		}
		if r.File == "levels/geo.scene.yaml" && r.Field == refs.FieldMaterial && r.Target == "materials/stone.material.yaml" {
			sawMat = true
		}
	}
	if !sawGeo || !sawLighting || !sawMat {
		t.Fatalf("refs missing expected entries: geo=%v lighting=%v mat=%v (all=%+v)", sawGeo, sawLighting, sawMat, proj.Refs)
	}

	// PlanMove on a sub-level file rewrites dataLayers[*].file in root.scene.yaml.
	plan, err := refs.PlanMove(fsys, "levels/lighting.layer.yaml", "levels/env/lighting.layer.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	var rewroteRoot bool
	for _, w := range plan.Writes {
		if w.Path == "levels/root.scene.yaml" && strings.Contains(string(w.Data), "file: levels/env/lighting.layer.yaml") {
			rewroteRoot = true
		}
	}
	if !rewroteRoot {
		t.Fatalf("PlanMove did not rewrite dataLayers[*].file in root.scene.yaml: %+v", plan.Writes)
	}
}

func TestCheckReportsMissingSubLevelFile(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte(gameHead)},
		"levels/root.scene.yaml": {Data: []byte(`version: 4
dataLayers:
  - name: audio
    file: levels/missing_audio.layer.yaml
`)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	probs := proj.Check()
	if len(probs) != 1 {
		t.Fatalf("Check problems = %v, want 1", probs)
	}
	if probs[0].File != "levels/root.scene.yaml" || probs[0].Line != 4 || !strings.Contains(probs[0].Message, "levels/missing_audio.layer.yaml") {
		t.Fatalf("unexpected problem: %+v", probs[0])
	}
}

package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanAndPlanMoveSceneTerrain(t *testing.T) {
	fsys := fstest.MapFS{
		"scenes/island.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/island.terrain.yaml
`)},
		"scenes/variant.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/island.scene.yaml
overrides:
  ground:
    terrain: worlds/island.terrain.yaml
`)},
		"worlds/island.terrain.yaml": {Data: []byte(`version: 1
name: Island
heightmap: worlds/island_height.png
macro:
  enabled: true
  variationAlbedo: textures/macro_albedo.png
  variationNormal: textures/macro_normal.png
layers:
  - name: grass
    albedo: textures/grass.png
`)},
		"worlds/island_height.png":  {Data: []byte("h")},
		"textures/grass.png":        {Data: []byte("g")},
		"textures/macro_albedo.png": {Data: []byte("ma")},
		"textures/macro_normal.png": {Data: []byte("mn")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var sawSceneRef, sawOverrideRef, sawHeightmap, sawMacroAlb, sawMacroNorm bool
	for _, r := range proj.Refs {
		if r.File == "scenes/island.scene.yaml" && r.Field == refs.FieldTerrain && r.Target == "worlds/island.terrain.yaml" {
			sawSceneRef = true
		}
		if r.File == "scenes/variant.scene.yaml" && r.Field == refs.FieldTerrain && r.Target == "worlds/island.terrain.yaml" {
			sawOverrideRef = true
		}
		if r.File == "worlds/island.terrain.yaml" && r.Field == refs.FieldTerrainHeightmap && r.Target == "worlds/island_height.png" {
			sawHeightmap = true
		}
		if r.File == "worlds/island.terrain.yaml" && r.Field == refs.FieldTerrainTexture && r.Target == "textures/macro_albedo.png" {
			sawMacroAlb = true
		}
		if r.File == "worlds/island.terrain.yaml" && r.Field == refs.FieldTerrainTexture && r.Target == "textures/macro_normal.png" {
			sawMacroNorm = true
		}
	}
	if !sawSceneRef || !sawOverrideRef || !sawHeightmap || !sawMacroAlb || !sawMacroNorm {
		t.Fatalf("missing refs: sawSceneRef=%v sawOverrideRef=%v sawHeightmap=%v sawMacroAlb=%v sawMacroNorm=%v refs=%+v",
			sawSceneRef, sawOverrideRef, sawHeightmap, sawMacroAlb, sawMacroNorm, proj.Refs)
	}

	moveMacro, err := refs.PlanMove(fsys, "textures/macro_albedo.png", "textures/macro_tint.png")
	if err != nil {
		t.Fatalf("PlanMove macro variationAlbedo: %v", err)
	}
	rewroteMacro := false
	for _, w := range moveMacro.Writes {
		if w.Path == "worlds/island.terrain.yaml" && strings.Contains(string(w.Data), "variationAlbedo: textures/macro_tint.png") {
			rewroteMacro = true
		}
	}
	if !rewroteMacro {
		t.Fatalf("PlanMove did not rewrite macro.variationAlbedo: writes=%+v", moveMacro.Writes)
	}

	plan, err := refs.PlanMove(fsys, "worlds/island.terrain.yaml", "worlds/coast.terrain.yaml")
	if err != nil {
		t.Fatalf("PlanMove terrain: %v", err)
	}
	var rewroteScene, rewroteVariant bool
	for _, w := range plan.Writes {
		if w.Path == "scenes/island.scene.yaml" && strings.Contains(string(w.Data), "terrain: worlds/coast.terrain.yaml") {
			rewroteScene = true
		}
		if w.Path == "scenes/variant.scene.yaml" && strings.Contains(string(w.Data), "terrain: worlds/coast.terrain.yaml") {
			rewroteVariant = true
		}
	}
	if !rewroteScene || !rewroteVariant {
		t.Fatalf("PlanMove did not rewrite terrain refs: scene=%v variant=%v writes=%+v", rewroteScene, rewroteVariant, plan.Writes)
	}
}

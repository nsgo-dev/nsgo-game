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
layers:
  - name: grass
    albedo: textures/grass.png
`)},
		"worlds/island_height.png": {Data: []byte("h")},
		"textures/grass.png":       {Data: []byte("g")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	var sawSceneRef, sawOverrideRef, sawHeightmap bool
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
	}
	if !sawSceneRef || !sawOverrideRef || !sawHeightmap {
		t.Fatalf("missing refs: sawSceneRef=%v sawOverrideRef=%v sawHeightmap=%v refs=%+v", sawSceneRef, sawOverrideRef, sawHeightmap, proj.Refs)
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

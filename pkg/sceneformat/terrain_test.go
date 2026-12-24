package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestTerrainObjectReferenceValidatesAndRoundTrips(t *testing.T) {
	src := `version: 4
name: Island
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/island.terrain.yaml
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse valid terrain scene: %v", err)
	}
	if got := doc.Layers[0].Objects[0].Terrain; got != "worlds/island.terrain.yaml" {
		t.Fatalf("Terrain = %q, want worlds/island.terrain.yaml", got)
	}

	encoded1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	parsed2, err := sceneformat.Parse(encoded1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	encoded2, err := sceneformat.Encode(parsed2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded1, encoded2)
	}

	// .terrain.yml extension is also accepted.
	if _, err := sceneformat.Parse([]byte("version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    terrain: worlds/island.terrain.yml\n")); err != nil {
		t.Fatalf(".terrain.yml rejected: %v", err)
	}

	// Exclusivity with mesh, model, and gridMap.
	badCases := []struct {
		name string
		yaml string
	}{
		{
			name: "terrain with mesh",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    mesh: box\n    terrain: worlds/island.terrain.yaml\n",
		},
		{
			name: "terrain with model",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    model: models/crate.glb\n    terrain: worlds/island.terrain.yaml\n",
		},
		{
			name: "terrain with gridMap",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    gridMap: levels/keep.gridmap.yaml\n    terrain: worlds/island.terrain.yaml\n",
		},
		{
			name: "terrain before version 4",
			yaml: "version: 3\nlayers:\n- name: world\n  objects:\n  - id: ground\n    terrain: worlds/island.terrain.yaml\n",
		},
		{
			name: "terrain override before version 4",
			yaml: "version: 3\ninherits: scenes/base.scene.yaml\noverrides:\n  ground:\n    terrain: worlds/island.terrain.yaml\n",
		},
		{
			name: "terrain bad extension",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    terrain: worlds/island.yaml\n",
		},
		{
			name: "terrain traversal path",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    terrain: ../island.terrain.yaml\n",
		},
		{
			name: "terrain absolute path",
			yaml: "version: 4\nlayers:\n- name: world\n  objects:\n  - id: ground\n    terrain: /worlds/island.terrain.yaml\n",
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected Parse error for %s", tc.name)
			}
		})
	}
}

func TestTerrainOverrideResolveAndConflict(t *testing.T) {
	base, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/a.terrain.yaml
`))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	child, err := sceneformat.Parse([]byte(`version: 4
inherits: scenes/base.scene.yaml
overrides:
  ground:
    terrain: worlds/b.terrain.yaml
`))
	if err != nil {
		t.Fatalf("Parse child: %v", err)
	}
	scenes := newMemScenes(map[string]string{
		"scenes/base.scene.yaml": `version: 4
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/a.terrain.yaml
`,
	})
	_ = base
	resolved, err := sceneformat.Resolve(child, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got := resolved.Layers[0].Objects[0].Terrain; got != "worlds/b.terrain.yaml" {
		t.Fatalf("resolved Terrain = %q, want worlds/b.terrain.yaml", got)
	}

	// Overriding mesh onto an object that still has terrain must fail validation.
	conflict, err := sceneformat.Parse([]byte(`version: 4
inherits: scenes/base.scene.yaml
overrides:
  ground:
    mesh: box
`))
	if err != nil {
		t.Fatalf("Parse conflict: %v", err)
	}
	if _, err := sceneformat.Resolve(conflict, scenes); err == nil {
		t.Fatal("expected conflict error when override adds mesh to a terrain object")
	}
}

type testTerrainResolver struct {
	sceneformat.AtlasMap
	hm    *world3d.Heightmap
	calls int
}

func (r *testTerrainResolver) Terrain(path string) (*world3d.Heightmap, error) {
	r.calls++
	return r.hm, nil
}

func TestHeightfieldColliderUsesObjectTerrain(t *testing.T) {
	hm := world3d.NewHeightmap(5, 5, 2, 10)
	for i := range hm.Heights {
		hm.Heights[i] = 0.25 // world Y = 2.5
	}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	terrainYAML := `version: 1
name: Meadow
cellSize: 2
heightScale: 10
heightmap: worlds/meadow_height.png
layers:
  - name: grass
`
	fsys := fstest.MapFS{
		"worlds/meadow_height.png":   {Data: hmPNG},
		"worlds/meadow.terrain.yaml": {Data: []byte(terrainYAML)},
	}
	loadedHM, _, err := world3d.LoadTerrainFS(fsys, "worlds/meadow.terrain.yaml")
	if err != nil {
		t.Fatalf("LoadTerrainFS: %v", err)
	}

	// Collider3D omits its own terrain path and inherits ObjectDoc.Terrain.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "ground",
					Terrain: "worlds/meadow.terrain.yaml",
					Components: map[string]any{
						"collider3d": map[string]any{"version": 1, "shape": "heightfield"},
					},
				},
				{
					ID:   "ball",
					X:    4,
					Y:    6,
					PosZ: 4,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.5},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	res := &testTerrainResolver{hm: loadedHM}
	ps, err := sceneformat.BuildPhysics(built, nil, res)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if res.calls != 1 {
		t.Fatalf("TerrainResolver calls = %d, want 1", res.calls)
	}
	if ps.Heightfields3D["ground"] == nil {
		t.Fatal("expected Heightfields3D[\"ground\"] to be created from ObjectDoc.Terrain")
	}
	for range 120 {
		ps.Step(time.Second / 60)
	}
	ball := ps.Bodies3D["ball"]
	// Height is ~2.5, radius is 0.5 -> resting center Y ~3.0.
	if !(math.Abs(float64(ball.Pos.Y-3.0)) <= 0.15) {
		t.Fatalf("ball resting Y = %.3f, want ~3.0 (terrain height 2.5 + radius 0.5)", ball.Pos.Y)
	}

	// Verify an object with neither collider.terrain nor ObjectDoc.Terrain still fails.
	badDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "orphan",
				Components: map[string]any{
					"collider3d": map[string]any{"version": 1, "shape": "heightfield"},
				},
			}},
		}},
	}
	badBuilt, err := sceneformat.Build(badDoc, nil)
	if err != nil {
		t.Fatalf("sceneformat.Build bad: %v", err)
	}
	if _, err := sceneformat.BuildPhysics(badBuilt, nil, res); err == nil || !strings.Contains(err.Error(), "terrain") {
		t.Fatalf("expected error for heightfield without terrain path, got %v", err)
	}
}

func TestHeightfieldColliderPreservesHolesAndDiagonal(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2, 10)
	for r := range hm.Rows {
		for c := range hm.Cols {
			// Steep alternating saddle heights on solid cells, flat 5.0 around the hole.
			if (c+r)%2 == 0 {
				hm.Heights[r*hm.Cols+c] = 0.2
			} else {
				hm.Heights[r*hm.Cols+c] = 0.8
			}
		}
	}
	// Carve a 2x2 hole in cells (3,3)-(4,4) -> world X,Z in [6, 10].
	for r := 3; r <= 4; r++ {
		for c := 3; c <= 4; c++ {
			hm.SetHole(c, r, true)
		}
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:      "ground",
					Terrain: "worlds/cave.terrain.yaml",
					Components: map[string]any{
						"collider3d": map[string]any{"version": 1, "shape": "heightfield"},
					},
				},
				{
					ID:   "ball_hole",
					X:    8,
					Y:    10,
					PosZ: 8,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
				{
					ID:   "ball_solid",
					X:    3,
					Y:    10,
					PosZ: 3,
					Components: map[string]any{
						"body3d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
						"collider3d": map[string]any{"version": 1, "shape": "sphere", "radius": 0.4},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, &testTerrainResolver{hm: hm})
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	hf := ps.Heightfields3D["ground"]
	if hf == nil {
		t.Fatal("missing built Heightfields3D[\"ground\"]")
	}
	if hf.Diagonal != physics3d.HeightfieldDiagonalAnti {
		t.Fatalf("built heightfield Diagonal = %v, want HeightfieldDiagonalAnti", hf.Diagonal)
	}
	if !hf.IsHole(3, 3) || !hf.IsHole(4, 4) || hf.IsHole(1, 1) {
		t.Fatalf("built heightfield did not preserve holes: (3,3)=%v (4,4)=%v (1,1)=%v", hf.IsHole(3, 3), hf.IsHole(4, 4), hf.IsHole(1, 1))
	}

	// Steep saddle parity check between visual Heightmap and built physics HeightfieldCollider.
	vy, vok := hm.HeightAt(3.0, 3.0)
	py, pok := hf.HeightAt(3.0, 3.0)
	if !vok || !pok || !(math.Abs(float64(vy-py)) <= 1e-4) {
		t.Fatalf("saddle HeightAt(3,3) mismatch: visual=(%v,%v) physics=(%v,%v)", vy, vok, py, pok)
	}
	if _, ok := hf.HeightAt(8.0, 8.0); ok {
		t.Fatal("built heightfield HeightAt inside carved hole returned ok=true")
	}

	for range 120 {
		ps.Step(time.Second / 60)
	}
	if y := ps.Bodies3D["ball_hole"].Pos.Y; !(y <= 0) {
		t.Fatalf("ball over carved hole did not fall through: Y=%v", y)
	}
	if y := ps.Bodies3D["ball_solid"].Pos.Y; !(y >= 2.0) {
		t.Fatalf("ball over solid saddle fell through: Y=%v", y)
	}
}

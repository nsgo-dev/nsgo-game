package gamecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestPlacementRun2DAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 1\nname: demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "village.scene.yaml")
	placementPath := filepath.Join(dir, "placements", "village.placement.yaml")
	if err := os.MkdirAll(filepath.Dir(scenePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(placementPath), 0o755); err != nil {
		t.Fatal(err)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "village",
		VirtualWidth:  40,
		VirtualHeight: 30,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{ID: "house", X: 20, Y: 15, Prefab: "house"},
					{
						ID: "road",
						X:  0,
						Y:  10,
						Components: map[string]any{
							sceneformat.Path2DComponentName: map[string]any{
								"version": 1,
								"points": []sceneformat.PathPoint2D{
									{X: 0, Y: 0},
									{X: 30, Y: 0},
								},
							},
						},
					},
				},
			},
		},
	}
	sceneYAML, err := sceneformat.Encode(sceneDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scenePath, sceneYAML, 0o644); err != nil {
		t.Fatal(err)
	}

	placementYAML := `version: 1
seed: 12
steps:
  - id: lamps
    sampler: path
    path: road
    spacing: 10
    offset: 2
    prefab: lamp
  - id: scatter
    sampler: poisson
    minDistance: 6
  - id: trees
    filter: subtract
    input: scatter
    shapes:
      - circle: {x: 20, y: 15, radius: 6}
    prefab: tree
`
	if err := os.WriteFile(placementPath, []byte(placementYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Dry run leaves the scene untouched.
	var stdout, stderr bytes.Buffer
	code := run([]string{"placement", "-in", dir, "-dry-run", "run", placementPath, scenePath}, &app{stdout: &stdout, stderr: &stderr})
	if code != 0 {
		t.Fatalf("dry-run exit %d: %s", code, stderr.String())
	}
	afterDry, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterDry) != string(sceneYAML) {
		t.Fatal("dry-run modified scene file")
	}

	// Real run writes the generated group into the scene.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"placement", "-in", dir, "run", placementPath, scenePath}, &app{stdout: &stdout, stderr: &stderr})
	if code != 0 {
		t.Fatalf("run exit %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "placement_village") {
		t.Errorf("stdout = %q, want placement_village", stdout.String())
	}
	firstBytes, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := sceneformat.Parse(firstBytes)
	if err != nil {
		t.Fatalf("Parse updated scene: %v", err)
	}
	if len(updated.Layers[0].Objects) != 3 {
		t.Fatalf("expected 3 top-level objects, got %d", len(updated.Layers[0].Objects))
	}
	gen := &updated.Layers[0].Objects[2]
	if !sceneformat.IsGeneratedPlacementGroup(gen) || len(gen.Children) == 0 {
		t.Fatalf("expected populated generated group, got %+v", gen)
	}

	// Rerun must produce byte-identical YAML.
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"placement", "-in", dir, "run", placementPath, scenePath}, &app{stdout: &stdout, stderr: &stderr})
	if code != 0 {
		t.Fatalf("second run exit %d: %s", code, stderr.String())
	}
	secondBytes, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(secondBytes) != string(firstBytes) {
		t.Fatal("rerun did not produce byte-identical scene output")
	}
}

func TestPlacementRun3DTerrainOutFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 1\nname: demo3d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"worlds", "scenes", "placements"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	hm := world3d.NewHeightmap(9, 9, 2, 4)
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worlds", "valley.png"), hmPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	tYAML, err := world3d.EncodeTerrain(&world3d.TerrainDoc{
		Version:     world3d.TerrainFormatVersion,
		Name:        "valley",
		Heightmap:   "worlds/valley.png",
		CellSize:    2,
		HeightScale: 4,
		Layers:      []world3d.TerrainLayerDoc{{Name: "grass"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "worlds", "valley.terrain.yaml"), tYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "valley.scene.yaml")
	outPath := filepath.Join(dir, "scenes", "valley_placed.scene.yaml")
	sYAML, err := sceneformat.Encode(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "valley",
		Layers: []sceneformat.LayerDoc{
			{
				Name:    "world",
				Space:   sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{{ID: "terrain", Terrain: "worlds/valley.terrain.yaml"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scenePath, sYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	placementPath := filepath.Join(dir, "placements", "trees.placement.yaml")
	if err := os.WriteFile(placementPath, []byte("version: 1\nseed: 3\nsteps:\n  - id: trees\n    sampler: surface\n    density: 0.1\n    alignToNormal: 0.5\n    mesh: box\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"placement", "-in", dir, "-out", outPath, "run", placementPath, scenePath}, &app{stdout: &stdout, stderr: &stderr})
	if code != 0 {
		t.Fatalf("3D placement run exit %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Layers[0].Objects) != 2 || !sceneformat.IsGeneratedPlacementGroup(&doc.Layers[0].Objects[1]) {
		t.Fatalf("expected generated group in outPath, got %+v", doc.Layers[0].Objects)
	}
}

func TestPlacementUsageErrors(t *testing.T) {
	cases := [][]string{
		{"placement"},
		{"placement", "unknown"},
		{"placement", "run"},
		{"placement", "run", "a.yaml"},
		{"placement", "run", "-out", "x", "a.yaml", "b.yaml"},
		{"placement", "-cell-scale", "NaN", "run", "a.yaml", "b.yaml"},
		{"placement", "-cell-scale", "Inf", "run", "a.yaml", "b.yaml"},
	}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		if code := run(args, &app{stdout: &stdout, stderr: &stderr}); code != 2 {
			t.Errorf("args %v exit = %d, want 2 (stderr: %s)", args, code, stderr.String())
		}
	}
}

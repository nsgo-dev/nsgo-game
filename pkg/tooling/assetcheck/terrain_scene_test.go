package assetcheck_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func testTerrainPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestTerrainInSceneValidationFileAndLine(t *testing.T) {
	sceneYAML := `version: 4
name: Island
layers:
  - name: world
    objects:
      - id: ground
        terrain: worlds/island.terrain.yaml
`
	terrainYAML := `version: 1
name: Island
cellSize: 2
heightScale: 16
heightmap: worlds/island_height.png
splatMaps:
  - worlds/island_splat0.png
layers:
  - name: grass
    albedo: textures/grass.png
`
	fsys := fstest.MapFS{
		"scenes/island.scene.yaml":   {Data: []byte(sceneYAML)},
		"worlds/island.terrain.yaml": {Data: []byte(terrainYAML)},
		"worlds/island_height.png":   {Data: testTerrainPNG(t, 8, 8)},
		"worlds/island_splat0.png":   {Data: testTerrainPNG(t, 4, 4)},
		"textures/grass.png":         {Data: testTerrainPNG(t, 4, 4)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check valid: %v", err)
	}
	if len(report.Problems) != 0 {
		t.Fatalf("valid scene terrain reported problems: %+v", report.Problems)
	}
	if report.Terrains != 1 {
		t.Fatalf("report.Terrains = %d, want 1", report.Terrains)
	}

	// Missing terrain file referenced by scene reports exact scene file and line.
	delete(fsys, "worlds/island.terrain.yaml")
	reportMissing, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check missing terrain: %v", err)
	}
	foundSceneErr := false
	for _, pr := range reportMissing.Problems {
		if pr.File == "scenes/island.scene.yaml" && pr.Line == 7 && strings.Contains(pr.Message, "worlds/island.terrain.yaml") {
			foundSceneErr = true
		}
	}
	if !foundSceneErr {
		t.Fatalf("expected missing terrain problem at scenes/island.scene.yaml:7, got %+v", reportMissing.Problems)
	}

	// Missing terrain override reports the override line.
	fsys["scenes/child.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
inherits: scenes/island.scene.yaml
overrides:
  ground:
    terrain: worlds/missing_override.terrain.yaml
`)}
	fsys["worlds/island.terrain.yaml"] = &fstest.MapFile{Data: []byte(terrainYAML)}
	reportOv, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check missing override terrain: %v", err)
	}
	foundOvErr := false
	for _, pr := range reportOv.Problems {
		if pr.File == "scenes/child.scene.yaml" && pr.Line == 5 && strings.Contains(pr.Message, "worlds/missing_override.terrain.yaml") {
			foundOvErr = true
		}
	}
	if !foundOvErr {
		t.Fatalf("expected missing override terrain problem at scenes/child.scene.yaml:5, got %+v", reportOv.Problems)
	}
}

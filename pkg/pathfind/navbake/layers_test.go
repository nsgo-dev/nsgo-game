package navbake_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind/navbake"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestFromTilemapLayersPerTilePolygonsAndAreas(t *testing.T) {
	// 3x3 grid of 16x16 tiles:
	//   row 0: road (area 1), road (area 1), road (area 1)
	//   row 1: road (area 1), mud  (area 3), bridge (area 2, narrow 8px walkway)
	//   row 2: road (area 1), mud  (area 3), road (area 1)
	// A path from bottom-left (col 0, row 2) to bottom-right (col 2, row 2):
	// - With default unit cost, shortest path cuts straight across mud (col 1, row 2).
	// - With high mud cost (AreaCosts[3] = 20), path detours north along road -> bridge -> bottom-right!
	yamlSrc := `# yaml-language-server: $schema=https://nsgo.games/schemas/tileset.v2.json
version: 2
name: nav_tiles
tileWidth: 16
tileHeight: 16
image: tiles/nav.png
columns: 4
tileCount: 4
navigationLayers:
  - name: ground
    flags: 1
tiles:
  - id: 0
    name: road
    navigation:
      ground:
        polygon: [[0, 0], [16, 0], [16, 16], [0, 16]]
        area: 1
  - id: 1
    name: mud
    navigation:
      ground:
        polygon: [[0, 0], [16, 0], [16, 16], [0, 16]]
        area: 3
  - id: 2
    name: bridge
    navigation:
      ground:
        polygon: [[4, 0], [12, 0], [12, 16], [4, 16]]
        area: 2
`
	doc, err := tilemap.ParseTileset([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("ParseTileset: %v", err)
	}
	m := tilemap.New(3, 3, 16, 16)
	if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
		t.Fatalf("AddTilesetDoc: %v", err)
	}
	// Layer 0: base floor (road + mud). Layer 1: bridge overlay on (2, 1).
	base := []uint32{
		1, 1, 1,
		1, 2, 0, // (2, 1) has no base ground (e.g. water), bridge sits on layer 1!
		1, 2, 1,
	}
	overlay := []uint32{
		0, 0, 0,
		0, 0, 3, // bridge at (2, 1)
		0, 0, 0,
	}
	m.Layers = append(m.Layers,
		tilemap.NewTileLayer("base", 3, 3, base),
		tilemap.NewTileLayer("bridges", 3, 3, overlay),
	)

	src, err := navbake.FromTilemapLayers(m, "ground")
	if err != nil {
		t.Fatalf("FromTilemapLayers: %v", err)
	}
	if len(src.Regions) != 9 {
		t.Fatalf("got %d regions, want 9", len(src.Regions))
	}

	for _, radius := range []float32{0, 1.5} {
		mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker", Radius: radius}, navbake.Options{})
		if err != nil {
			t.Fatalf("Bake(radius=%v): %v", radius, err)
		}
		if len(mesh.PolygonAreas) != len(mesh.Polygons) {
			t.Fatalf("radius=%v: PolygonAreas len %d != Polygons len %d", radius, len(mesh.PolygonAreas), len(mesh.Polygons))
		}
		// Verify YAML round-trip preserves PolygonAreas and PolygonFlags deterministically.
		enc1, err := mesh.Encode()
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		parsed, err := navbake.Parse(enc1)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		enc2, err := parsed.Encode()
		if err != nil {
			t.Fatalf("re-Encode: %v", err)
		}
		if !bytes.Equal(enc1, enc2) {
			t.Fatalf("YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
		}

		nav := parsed.NavMesh()
		start := core.Point{X: 8, Y: 40} // (0, 2) road
		goal := core.Point{X: 40, Y: 40} // (2, 2) road

		// Unit costs: goes directly across mud (row 2, Y around 40).
		directPath, directOK := nav.FindPathWithFilter(start, goal, pathfind.DefaultNavFilter())
		if !directOK {
			t.Fatalf("radius=%v: direct path not found", radius)
		}
		minDirectY := float32(100)
		for _, p := range directPath {
			minDirectY = min(minDirectY, float32(p.Y))
		}
		if minDirectY < 28 {
			t.Fatalf("radius=%v: unit-cost path unexpectedly detoured north: %+v", radius, directPath)
		}

		// High mud cost: detours north through road (row 0, Y < 16) and down through the bridge (col 2, row 1)!
		filter := pathfind.DefaultNavFilter()
		filter.AreaCosts = map[pathfind.NavArea]float64{
			pathfind.NavAreaMud: 20,
		}
		detourPath, detourOK := nav.FindPathWithFilter(start, goal, filter)
		if !detourOK {
			t.Fatalf("radius=%v: detour path not found", radius)
		}
		minDetourY := float32(100)
		for _, p := range detourPath {
			minDetourY = min(minDetourY, float32(p.Y))
		}
		if minDetourY > 20 {
			t.Fatalf("radius=%v: high-mud-cost path should detour north over road+bridge, got path=%+v", radius, detourPath)
		}

		// Also verify TiledNavMesh preserves the areas identically.
		tiled := parsed.TiledNavMesh(32)
		if _, ok := tiled.FindPathWithFilter(start, goal, filter); !ok {
			t.Fatalf("radius=%v: TiledNavMesh detour path not found", radius)
		}
	}
}

func TestFromTilemapLayersIsometricAndHex(t *testing.T) {
	t.Run("isometric", func(t *testing.T) {
		m := tilemap.New(3, 1, 32, 16)
		m.Orientation = tilemap.OrientationIsometric
		ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "iso.png"}, 32, 16, 2, 2)
		ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground"}}
		ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
			0: {"ground": {
				Polygon: []core.Point{{X: 16, Y: 0}, {X: 32, Y: 8}, {X: 16, Y: 16}, {X: 0, Y: 8}},
				Area:    uint8(pathfind.NavAreaRoad),
			}},
		}
		m.Tilesets = append(m.Tilesets, ts)
		m.Layers = append(m.Layers, tilemap.NewTileLayer("iso", 3, 1, []uint32{1, 1, 1}))

		src, err := navbake.FromTilemapLayers(m)
		if err != nil {
			t.Fatalf("FromTilemapLayers iso: %v", err)
		}
		mesh, err := navbake.Bake(src, navbake.Agent{Name: "iso"}, navbake.Options{})
		if err != nil {
			t.Fatalf("Bake iso: %v", err)
		}
		nav := mesh.NavMesh()
		start := m.TileToWorld(0, 0)
		goal := m.TileToWorld(2, 0)
		if _, ok := nav.FindPath(start, goal); !ok {
			t.Fatalf("iso path from %v to %v not found", start, goal)
		}
		if len(mesh.PolygonAreas) == 0 || mesh.PolygonAreas[0] != pathfind.NavAreaRoad {
			t.Fatalf("iso PolygonAreas = %v, want NavAreaRoad", mesh.PolygonAreas)
		}
	})

	t.Run("hexagonal", func(t *testing.T) {
		m := tilemap.New(3, 1, 32, 32)
		m.Orientation = tilemap.OrientationHexagonal
		m.StaggerAxis = tilemap.StaggerY
		m.StaggerIndex = tilemap.StaggerOdd
		ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "hex.png"}, 32, 32, 2, 2)
		ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground"}}
		ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
			0: {"ground": {
				Polygon: []core.Point{
					{X: 16, Y: 0}, {X: 32, Y: 8}, {X: 32, Y: 24},
					{X: 16, Y: 32}, {X: 0, Y: 24}, {X: 0, Y: 8},
				},
				Area: uint8(pathfind.NavAreaGrass),
			}},
		}
		m.Tilesets = append(m.Tilesets, ts)
		m.Layers = append(m.Layers, tilemap.NewTileLayer("hex", 3, 1, []uint32{1, 1, 1}))

		src, err := navbake.FromTilemapLayers(m)
		if err != nil {
			t.Fatalf("FromTilemapLayers hex: %v", err)
		}
		mesh, err := navbake.Bake(src, navbake.Agent{Name: "hex"}, navbake.Options{})
		if err != nil {
			t.Fatalf("Bake hex: %v", err)
		}
		nav := mesh.NavMesh()
		start := m.TileToWorld(0, 0)
		goal := m.TileToWorld(2, 0)
		if _, ok := nav.FindPath(start, goal); !ok {
			t.Fatalf("hex path from %v to %v not found", start, goal)
		}
		if len(mesh.PolygonAreas) == 0 || mesh.PolygonAreas[0] != pathfind.NavAreaGrass {
			t.Fatalf("hex PolygonAreas = %v, want NavAreaGrass", mesh.PolygonAreas)
		}
	})
}

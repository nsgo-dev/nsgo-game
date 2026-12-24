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
		if !(minDirectY >= 28) {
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
		if !(minDetourY <= 20) {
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

func TestFromTilemapSparseChunkedAndNegativeCoords(t *testing.T) {
	t.Run("empty sparse map errors", func(t *testing.T) {
		m := tilemap.NewInfinite(16, 16)
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
		if _, err := navbake.FromTilemap(m, tilemap.TileSolid); err == nil {
			t.Fatal("expected error for sparse tilemap with no loaded chunks")
		}
	})

	t.Run("orthogonal negative and positive chunks with seam and gap", func(t *testing.T) {
		m := tilemap.NewInfinite(16, 16)
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
		m.SetFlags(1, tilemap.TileSolid)
		m.SetFlags(2, 0) // walkable floor tile

		// Load chunk (-1, 0) covering cols [-4, 0) and chunk (0, 0) covering cols [0, 4),
		// plus a disconnected island chunk (4, 0) covering cols [16, 20).
		cNeg := tilemap.NewChunk(tilemap.ChunkCoord{X: -1, Y: 0}, 4)
		cNeg.SetTile(2, 1, 1) // obstacle at col -2, row 1
		cNeg.SetTile(2, 2, 1) // obstacle at col -2, row 2
		cPos := tilemap.NewChunk(tilemap.ChunkCoord{X: 0, Y: 0}, 4)
		cPos.SetTile(0, 0, 2)
		cIsland := tilemap.NewChunk(tilemap.ChunkCoord{X: 4, Y: 0}, 4)
		cIsland.SetTile(0, 0, 2)
		for _, ch := range []*tilemap.Chunk{cNeg, cPos, cIsland} {
			if err := m.PutChunk(0, ch); err != nil {
				t.Fatalf("PutChunk: %v", err)
			}
		}

		src, err := navbake.FromTilemap(m, tilemap.TileSolid)
		if err != nil {
			t.Fatalf("FromTilemap sparse: %v", err)
		}
		mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker", Radius: 1}, navbake.Options{})
		if err != nil {
			t.Fatalf("Bake sparse: %v", err)
		}
		nav := mesh.NavMesh()

		// Path from negative chunk (-4, 1) across the x=0 seam into positive chunk (2, 1) must succeed and avoid (-2, 1..2).
		start := core.Point{X: -56, Y: 24} // col -4, row 1
		goal := core.Point{X: 40, Y: 24}   // col 2, row 1
		path, ok := nav.FindPath(start, goal)
		if !ok || len(path) <= 2 {
			t.Fatalf("expected detour path across negative-to-positive seam, got ok=%v path=%v", ok, path)
		}

		// Point inside the unloaded gap (col 8 -> X=136) or on disconnected island (col 17 -> X=280) is unreachable from start.
		if _, ok := nav.FindPath(start, core.Point{X: 280, Y: 24}); ok {
			t.Fatal("unexpected path across unloaded chunk gap to disconnected island")
		}
	})

	t.Run("isometric and hexagonal sparse chunks at negative coords", func(t *testing.T) {
		for _, orient := range []tilemap.Orientation{tilemap.OrientationIsometric, tilemap.OrientationHexagonal} {
			m := tilemap.NewInfinite(32, 16)
			m.Orientation = orient
			if orient == tilemap.OrientationHexagonal {
				m.TileHeight = 32
				m.StaggerAxis = tilemap.StaggerY
				m.StaggerIndex = tilemap.StaggerOdd
			}
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
			m.SetFlags(1, tilemap.TileSolid)
			ch := tilemap.NewChunk(tilemap.ChunkCoord{X: -1, Y: -1}, 4)
			ch.SetTile(1, 1, 1) // obstacle at (-3, -3)
			if err := m.PutChunk(0, ch); err != nil {
				t.Fatalf("PutChunk: %v", err)
			}
			src, err := navbake.FromTilemap(m, tilemap.TileSolid)
			if err != nil {
				t.Fatalf("FromTilemap(orient=%v): %v", orient, err)
			}
			mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker"}, navbake.Options{})
			if err != nil {
				t.Fatalf("Bake(orient=%v): %v", orient, err)
			}
			nav := mesh.NavMesh()
			if _, ok := nav.FindPath(m.TileToWorld(-4, -4), m.TileToWorld(-1, -1)); !ok {
				t.Fatalf("orient=%v: expected path across negative chunk around obstacle", orient)
			}
		}
	})
}

func TestFromTilemapLayersSparseChunkedAndAlternativeFlips(t *testing.T) {
	// Tile 0 has a walkable navigation polygon covering ONLY its right half [8, 0]..[16, 16] (Area 1).
	// Alt 1 applies FlipHorizontal -> covers ONLY left half [0, 0]..[8, 16].
	// Alt 2 applies FlipDiagonal | FlipHorizontal (90 deg CW) -> covers ONLY bottom half [0, 8]..[16, 16].
	ts := tilemap.NewGridTileset(1, core.ImageSource{}, 16, 16, 2, 1)
	ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground", Flags: 1}}
	ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
		0: {
			"ground": {
				Polygon: []core.Point{{X: 8, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 8, Y: 16}},
				Area:    uint8(pathfind.NavAreaRoad),
			},
		},
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {
			1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal},
			2: {Alt: 2, FlipFlags: tilemap.FlipDiagonal | tilemap.FlipHorizontal},
		},
	}

	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("nav", 8)}

	// Place across negative and positive chunks so two halves meet across x=0:
	// (-1, 0): base tile -> right half [-8, 0] x [0, 16]
	// (0, 0):  Alt 1 (FlipH) -> left half [0, 8] x [0, 16] (connects seamlessly across x=0!)
	// (-2, 0): Alt 1 + cell FlipH -> cancels to right half [-24, -16] x [0, 16] (isolated from [-8, 0])
	// (0, 1):  Alt 2 (90 deg CW) -> bottom half [0, 16] x [24, 32]
	m.SetTileAlt(0, -1, 0, 1, 0)
	m.SetTileAlt(0, 0, 0, 1, 1)
	m.SetTileAlt(0, -2, 0, 1|tilemap.FlipHorizontal, 1)
	m.SetTileAlt(0, 0, 1, 1, 2)

	src, err := navbake.FromTilemapLayers(m, "ground")
	if err != nil {
		t.Fatalf("FromTilemapLayers sparse: %v", err)
	}
	if len(src.Regions) != 4 {
		t.Fatalf("got %d regions, want 4", len(src.Regions))
	}

	mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker"}, navbake.Options{})
	if err != nil {
		t.Fatalf("Bake sparse layers: %v", err)
	}
	nav := mesh.NavMesh()

	// (-1, 0) right half [-8, 0] and (0, 0) Alt 1 left half [0, 8] touch at x=0 -> connected!
	if _, ok := nav.FindPath(core.Point{X: -4, Y: 8}, core.Point{X: 4, Y: 8}); !ok {
		t.Fatal("expected connected path from (-1,0) base right half to (0,0) Alt 1 flipped left half")
	}
	// Right half of (0, 0) [8, 16] is NOT walkable because Alt 1 flipped it to [0, 8].
	if _, ok := nav.FindPath(core.Point{X: 4, Y: 8}, core.Point{X: 12, Y: 8}); ok {
		t.Fatal("unwalkable right half of (0,0) Alt 1 unexpectedly connected")
	}
	// Left half of (-1, 0) [-16, -8] is NOT walkable, separating (-2, 0) (Alt 1 + cell FlipH = right half [-24, -16]) from (-1, 0).
	if _, ok := nav.FindPath(core.Point{X: -20, Y: 8}, core.Point{X: -4, Y: 8}); ok {
		t.Fatal("(-2,0) Alt 1 + cell FlipH should be separated from (-1,0) by (-1,0)'s empty left half")
	}
	// Inside (-2, 0)'s right half [-24, -16] IS walkable (Alt 1 + cell FlipH cancelled to base right half).
	if _, ok := nav.FindPath(core.Point{X: -22, Y: 4}, core.Point{X: -18, Y: 12}); !ok {
		t.Fatal("(-2,0) Alt 1 + cell FlipH right half should be walkable")
	}
	// (0, 1) Alt 2 rotated 90 deg CW covers bottom half [0, 16] x [24, 32], NOT top half [0, 16] x [16, 24].
	if _, ok := nav.FindPath(core.Point{X: 4, Y: 28}, core.Point{X: 12, Y: 28}); !ok {
		t.Fatal("(0,1) Alt 2 bottom half should be walkable")
	}
	if _, ok := nav.FindPath(core.Point{X: 4, Y: 28}, core.Point{X: 4, Y: 20}); ok {
		t.Fatal("(0,1) Alt 2 top half should NOT be walkable")
	}
}

func TestFromTilemapAndLayersHonourNonZeroOrigin(t *testing.T) {
	origin := core.Point{X: 120, Y: -80}

	t.Run("FromTilemap bounded and sparse with Origin", func(t *testing.T) {
		for _, sparse := range []bool{false, true} {
			var m *tilemap.Tilemap
			if sparse {
				m = tilemap.NewInfinite(16, 16)
				m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
				ch := tilemap.NewChunk(tilemap.ChunkCoord{X: 0, Y: 0}, 4)
				ch.SetTile(1, 1, 1) // obstacle at (1, 1)
				ch.SetTile(1, 2, 1) // obstacle at (1, 2)
				if err := m.PutChunk(0, ch); err != nil {
					t.Fatalf("PutChunk: %v", err)
				}
			} else {
				m = tilemap.New(4, 4, 16, 16)
				data := make([]uint32, 16)
				data[1*4+1] = 1
				data[2*4+1] = 1
				m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("world", 4, 4, data)}
			}
			m.Origin = origin
			m.SetFlags(1, tilemap.TileSolid)

			src, err := navbake.FromTilemap(m, tilemap.TileSolid)
			if err != nil {
				t.Fatalf("sparse=%v FromTilemap: %v", sparse, err)
			}
			mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker", Radius: 1}, navbake.Options{})
			if err != nil {
				t.Fatalf("sparse=%v Bake: %v", sparse, err)
			}
			nav := mesh.NavMesh()

			// Path between origin-shifted cells (0,1) and (3,1) must succeed and detour around obstacle (1,1..2).
			start := m.TileToWorld(0, 1)
			goal := m.TileToWorld(3, 1)
			path, ok := nav.FindPath(start, goal)
			if !ok || len(path) <= 2 {
				t.Fatalf("sparse=%v expected detour path in origin-shifted world (%v -> %v), got ok=%v path=%v", sparse, start, goal, ok, path)
			}
			// Unshifted (0,1)->(3,1) coordinates lie outside the shifted map.
			if _, ok := nav.FindPath(core.Point{X: 8, Y: 24}, core.Point{X: 56, Y: 24}); ok {
				t.Fatalf("sparse=%v unshifted coordinates unexpectedly walkable when Origin=%v", sparse, origin)
			}
		}
	})

	t.Run("FromTilemapLayers sparse with Origin and flipped alternative", func(t *testing.T) {
		ts := tilemap.NewGridTileset(1, core.ImageSource{}, 16, 16, 1, 1)
		ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground", Flags: 1}}
		ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
			0: {"ground": {
				Polygon: []core.Point{{X: 8, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 8, Y: 16}},
				Area:    uint8(pathfind.NavAreaRoad),
			}},
		}
		ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
			0: {1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal}},
		}

		m := tilemap.NewInfinite(16, 16, ts)
		m.Origin = origin
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("nav", 8)}
		m.SetTileAlt(0, -1, 0, 1, 0) // right half of (-1,0) -> X in [origin.X-8, origin.X]
		m.SetTileAlt(0, 0, 0, 1, 1)  // left half of (0,0)   -> X in [origin.X, origin.X+8]

		src, err := navbake.FromTilemapLayers(m, "ground")
		if err != nil {
			t.Fatalf("FromTilemapLayers: %v", err)
		}
		mesh, err := navbake.Bake(src, navbake.Agent{Name: "walker"}, navbake.Options{})
		if err != nil {
			t.Fatalf("Bake: %v", err)
		}
		nav := mesh.NavMesh()
		if _, ok := nav.FindPath(core.Point{X: origin.X - 4, Y: origin.Y + 8}, core.Point{X: origin.X + 4, Y: origin.Y + 8}); !ok {
			t.Fatal("expected connected path across Origin-shifted (-1,0) base and (0,0) Alt 1")
		}
		if _, ok := nav.FindPath(core.Point{X: -4, Y: 8}, core.Point{X: 4, Y: 8}); ok {
			t.Fatal("unshifted coordinates unexpectedly walkable when Origin is non-zero")
		}
	})
}

package tileshape

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSparseIncrementalRebuildOnlyTouchesDirtyChunks(t *testing.T) {
	m := tilemap.NewInfinite(16, 16)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	m.SetFlags(1, tilemap.TileSolid)

	// Load three chunks: (0,0), adjacent (1,0), and distant (10,10).
	c00 := tilemap.NewChunk(tilemap.ChunkCoord{X: 0, Y: 0}, 16)
	c00.SetTile(0, 0, 1)
	c00.SetTile(15, 0, 1)
	c10 := tilemap.NewChunk(tilemap.ChunkCoord{X: 1, Y: 0}, 16)
	c10.SetTile(0, 0, 1)
	cFar := tilemap.NewChunk(tilemap.ChunkCoord{X: 10, Y: 10}, 16)
	cFar.SetTile(5, 5, 1)

	for _, ch := range []*tilemap.Chunk{c00, c10, cFar} {
		if err := m.PutChunk(0, ch); err != nil {
			t.Fatalf("PutChunk(%v): %v", ch.Coord, err)
		}
	}

	v := New(m, Options{})
	_ = v.Outline()
	_ = v.Occluders()

	assertClean := func(label string, coord tilemap.ChunkCoord) {
		t.Helper()
		ch := v.sparseChunks[coord]
		if ch == nil || !ch.cellsOK || !ch.geomOK {
			t.Fatalf("%s: chunk %v expected clean (cellsOK=true, geomOK=true), got %+v", label, coord, ch)
		}
	}
	assertDirtyGeom := func(label string, coord tilemap.ChunkCoord, wantCellsOK bool) {
		t.Helper()
		ch := v.sparseChunks[coord]
		if ch == nil || ch.cellsOK != wantCellsOK || ch.geomOK {
			t.Fatalf("%s: chunk %v expected cellsOK=%v geomOK=false, got %+v", label, coord, wantCellsOK, ch)
		}
	}

	// 1. Interior SetTile in (0,0) only dirties (0,0); neither (1,0) nor (10,10) is touched.
	m.SetTile(0, 5, 5, 1)
	if !v.sync() {
		t.Fatal("sync returned false")
	}
	assertDirtyGeom("interior SetTile", tilemap.ChunkCoord{X: 0, Y: 0}, false)
	assertClean("interior SetTile", tilemap.ChunkCoord{X: 1, Y: 0})
	assertClean("interior SetTile", tilemap.ChunkCoord{X: 10, Y: 10})
	_ = v.Outline()

	// 2. PutChunk at (-1,0) dirties (-1,0) cells+geom and immediate neighbor (0,0) geom only; (1,0) and (10,10) stay clean!
	cNeg := tilemap.NewChunk(tilemap.ChunkCoord{X: -1, Y: 0}, 16)
	cNeg.SetTile(15, 0, 1) // touches (0,0) across x=0
	if err := m.PutChunk(0, cNeg); err != nil {
		t.Fatalf("PutChunk(-1,0): %v", err)
	}
	if !v.sync() {
		t.Fatal("sync returned false after PutChunk")
	}
	assertDirtyGeom("PutChunk(-1,0)", tilemap.ChunkCoord{X: -1, Y: 0}, false)
	assertDirtyGeom("PutChunk(-1,0)", tilemap.ChunkCoord{X: 0, Y: 0}, true)
	assertClean("PutChunk(-1,0)", tilemap.ChunkCoord{X: 1, Y: 0})
	assertClean("PutChunk(-1,0)", tilemap.ChunkCoord{X: 10, Y: 10})

	out := v.Outline()
	fresh := New(m, Options{})
	if !slices.Equal(out, fresh.Outline()) || !slices.Equal(v.Boxes(), fresh.Boxes()) {
		t.Fatal("after PutChunk(-1,0) incremental View differs from fresh View")
	}

	// 3. RemoveChunk at (-1,0) dirties (-1,0) cells+geom and neighbor (0,0) geom only, keeps (1,0) and (10,10) clean, and prunes (-1,0) on rebuild!
	if m.RemoveChunk(0, tilemap.ChunkCoord{X: -1, Y: 0}) == nil {
		t.Fatal("RemoveChunk(-1,0) returned nil")
	}
	if !v.sync() {
		t.Fatal("sync returned false after RemoveChunk")
	}
	assertDirtyGeom("RemoveChunk(-1,0)", tilemap.ChunkCoord{X: -1, Y: 0}, false)
	assertDirtyGeom("RemoveChunk(-1,0)", tilemap.ChunkCoord{X: 0, Y: 0}, true)
	assertClean("RemoveChunk(-1,0)", tilemap.ChunkCoord{X: 1, Y: 0})
	assertClean("RemoveChunk(-1,0)", tilemap.ChunkCoord{X: 10, Y: 10})

	out = v.Outline()
	if _, stillPresent := v.sparseChunks[tilemap.ChunkCoord{X: -1, Y: 0}]; stillPresent {
		t.Fatal("unloaded empty chunk (-1,0) was not pruned from sparseChunks")
	}
	fresh = New(m, Options{})
	if !slices.Equal(out, fresh.Outline()) || !slices.Equal(v.Boxes(), fresh.Boxes()) {
		t.Fatal("after RemoveChunk(-1,0) incremental View differs from fresh View")
	}
}

func TestSparseRandomizedOperationsMatchFreshView(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{}, 16, 16, 2, 1)
	ts.Shapes = map[uint32][]tilemap.TileShape{
		1: {{Shape: tilemap.ObjectPolygon, Points: []core.Point{{X: 0, Y: 16}, {X: 16, Y: 0}, {X: 16, Y: 16}}}},
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		1: {
			1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal},
			2: {Alt: 2, Shapes: []tilemap.TileShape{{Shape: tilemap.ObjectRect, Points: []core.Point{{X: 0, Y: 8}, {X: 16, Y: 8}, {X: 16, Y: 16}, {X: 0, Y: 16}}}}},
		},
	}

	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	m.SetFlags(1, tilemap.TileSolid)
	v := New(m, Options{})
	_ = v.Outline()

	rng := rand.New(rand.NewPCG(4337, 99))
	gids := []uint32{0, 1, 2, 2 | tilemap.FlipHorizontal, 2 | tilemap.FlipVertical}
	for i := range 160 {
		switch i % 8 {
		case 0:
			coord := tilemap.ChunkCoord{X: rng.IntN(3) - 1, Y: rng.IntN(3) - 1}
			ch := tilemap.NewChunk(coord, 16)
			for range 12 {
				ch.SetTile(rng.IntN(16), rng.IntN(16), gids[rng.IntN(len(gids))])
			}
			_ = m.PutChunk(0, ch)
		case 4:
			coord := tilemap.ChunkCoord{X: rng.IntN(3) - 1, Y: rng.IntN(3) - 1}
			m.RemoveChunk(0, coord)
		default:
			col := rng.IntN(36) - 18
			row := rng.IntN(36) - 18
			gid := gids[rng.IntN(len(gids))]
			alt := rng.IntN(3)
			if gid&tilemap.TileIDMask == 2 {
				m.SetTileAlt(0, col, row, gid, alt)
			} else {
				m.SetTile(0, col, row, gid)
			}
		}
		if i%20 != 0 {
			continue
		}
		fresh := New(m, Options{})
		if !slices.Equal(v.Outline(), fresh.Outline()) {
			t.Fatalf("step %d: incremental Outline differs from fresh View", i)
		}
		if !slices.Equal(v.Slopes(), fresh.Slopes()) {
			t.Fatalf("step %d: incremental Slopes differ from fresh View", i)
		}
		if !slices.Equal(v.Boxes(), fresh.Boxes()) {
			t.Fatalf("step %d: incremental Boxes differ from fresh View", i)
		}
		for row := -20; row <= 20; row++ {
			for col := -20; col <= 20; col++ {
				if v.TileFlagsAt(col, row) != fresh.TileFlagsAt(col, row) {
					t.Fatalf("step %d: TileFlagsAt(%d,%d) differs: got %v want %v", i, col, row, v.TileFlagsAt(col, row), fresh.TileFlagsAt(col, row))
				}
			}
		}
	}
}

func TestSparseSyncFallbackAfterSetFlagsAndRingOverflow(t *testing.T) {
	m := tilemap.NewInfinite(16, 16)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	m.SetFlags(1, tilemap.TileSolid)
	m.SetTile(0, -1, -1, 1)
	m.SetTile(0, 20, 20, 2) // initially non-solid

	v := New(m, Options{})
	if len(v.Boxes()) != 1 {
		t.Fatalf("initial Boxes = %v, want 1", v.Boxes())
	}

	// 1. SetFlags forces TileRectChangesSince ok=false -> seedSparseChunks() fallback.
	m.SetFlags(2, tilemap.TileSolid)
	fresh := New(m, Options{})
	if !slices.Equal(v.Outline(), fresh.Outline()) || !slices.Equal(v.Boxes(), fresh.Boxes()) {
		t.Fatal("after SetFlags fallback incremental View differs from fresh View")
	}
	if v.TileFlagsAt(20, 20) != fresh.TileFlagsAt(20, 20) || v.TileFlagsAt(-1, -1) != fresh.TileFlagsAt(-1, -1) {
		t.Fatal("after SetFlags fallback TileFlagsAt differs from fresh View")
	}

	// 2. >1024 SetTile edits overflow tileEditLog -> TileRectChangesSince ok=false -> seedSparseChunks() fallback.
	for i := range 1100 {
		col := -40 + (i % 80)
		row := -40 + (i / 80)
		gid := uint32(1)
		if i%3 == 0 {
			gid = 0
		}
		m.SetTile(0, col, row, gid)
	}
	fresh = New(m, Options{})
	if !slices.Equal(v.Outline(), fresh.Outline()) || !slices.Equal(v.Boxes(), fresh.Boxes()) {
		t.Fatal("after ring-overflow fallback incremental View differs from fresh View")
	}
	for row := -40; row < -24; row++ {
		for col := -40; col < 40; col++ {
			if v.TileFlagsAt(col, row) != fresh.TileFlagsAt(col, row) {
				t.Fatalf("after ring-overflow fallback TileFlagsAt(%d,%d) differs", col, row)
			}
		}
	}
}

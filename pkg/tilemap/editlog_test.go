package tilemap_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestTileEditLogSetTileAndFillRect(t *testing.T) {
	m := tilemap.New(64, 64, 16, 16)
	m.Layers = append(m.Layers, tilemap.NewTileLayer("ground", 64, 64, nil))

	if rev := m.TileRevision(); rev != 0 {
		t.Fatalf("initial TileRevision = %d, want 0", rev)
	}
	if cur, ok := m.TileChangesSince(0, func(int, int) { t.Fatal("unexpected callback") }); cur != 0 || !ok {
		t.Fatalf("TileChangesSince(0) = (%d, %v), want (0, true)", cur, ok)
	}

	// Out-of-bounds and no-op edits do not advance TileRevision.
	m.SetTile(0, -1, 0, 1)
	m.SetTile(0, 0, 0, 0)
	if rev := m.TileRevision(); rev != 0 {
		t.Fatalf("TileRevision after no-op = %d, want 0", rev)
	}

	// Single SetTile records exact cell.
	m.SetTile(0, 3, 5, 2)
	m.SetTile(0, 7, 9, 4)
	var got [][2]int
	cur, ok := m.TileChangesSince(0, func(col, row int) {
		got = append(got, [2]int{col, row})
	})
	if !ok || cur != 2 {
		t.Fatalf("TileChangesSince(0) = (%d, %v), want (2, true)", cur, ok)
	}
	want := [][2]int{{3, 5}, {7, 9}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("changed cells = %v, want %v", got, want)
	}

	// Querying at current revision yields 0 callbacks.
	if cur2, ok2 := m.TileChangesSince(cur, func(int, int) { t.Fatal("unexpected callback at current rev") }); !ok2 || cur2 != cur {
		t.Fatalf("TileChangesSince(%d) = (%d, %v), want (%d, true)", cur, cur2, ok2, cur)
	}

	// Small FillRect records individual cells.
	m.FillRect(0, 10, 10, 2, 2, 5)
	got = got[:0]
	cur, ok = m.TileChangesSince(cur, func(col, row int) {
		got = append(got, [2]int{col, row})
	})
	if !ok || len(got) != 4 {
		t.Fatalf("after 2x2 FillRect: ok=%v, cells=%v, want ok=true with 4 cells", ok, got)
	}

	// Bulk FillRect larger than ring capacity signals full rebuild (ok=false).
	m.FillRect(0, 0, 0, 64, 64, 9)
	cur2, ok2 := m.TileChangesSince(cur, func(int, int) { t.Fatal("bulk overflow should not replay cells") })
	if ok2 || cur2 <= cur {
		t.Fatalf("after bulk FillRect: (%d, %v), want (rev>%d, false)", cur2, ok2, cur)
	}

	// Ring overflow from >1024 individual SetTile calls also signals ok=false.
	startRev := cur2
	for i := range 1100 {
		m.SetTile(0, i%64, (i/64)%64, uint32(10+i%5))
	}
	cur3, ok3 := m.TileChangesSince(startRev, nil)
	if ok3 || cur3 <= startRev {
		t.Fatalf("after ring overflow: (%d, %v), want (rev>%d, false)", cur3, ok3, startRev)
	}
}

func TestTileRectChangesSincePutRemoveChunkAndBulkFill(t *testing.T) {
	m := tilemap.NewInfinite(16, 16)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}

	rev := m.TileRevision()
	m.SetTile(0, -1, -2, 1)
	ch := tilemap.NewChunk(tilemap.ChunkCoord{X: -2, Y: 1}, 16)
	ch.SetTile(0, 0, 1)
	if err := m.PutChunk(0, ch); err != nil {
		t.Fatalf("PutChunk: %v", err)
	}
	if removed := m.RemoveChunk(0, tilemap.ChunkCoord{X: -2, Y: 1}); removed == nil {
		t.Fatal("RemoveChunk returned nil")
	}

	// Cell-level TileChangesSince must still signal full rebuild after PutChunk/RemoveChunk.
	if _, ok := m.TileChangesSince(rev, func(int, int) { t.Fatal("unexpected cell callback after chunk edit") }); ok {
		t.Fatal("TileChangesSince returned ok=true after PutChunk/RemoveChunk, want false")
	}

	// TileRectChangesSince replays the single cell and both chunk rectangles incrementally.
	type rect struct{ col, row, w, h int }
	var got []rect
	nextRev, ok := m.TileRectChangesSince(rev, func(col, row, w, h int) {
		got = append(got, rect{col, row, w, h})
	})
	if !ok || nextRev != rev+3 {
		t.Fatalf("TileRectChangesSince = (%d, %v), want (%d, true)", nextRev, ok, rev+3)
	}
	want := []rect{
		{-1, -2, 1, 1},
		{-32, 16, 16, 16},
		{-32, 16, 16, 16},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("TileRectChangesSince rects = %v, want %v", got, want)
	}

	// Non-16 chunk size (32) records exact 32x32 bounding rectangle.
	m.Layers = append(m.Layers, tilemap.NewChunkedTileLayer("big", 32))
	rev = nextRev
	bigCh := tilemap.NewChunk(tilemap.ChunkCoord{X: 1, Y: -1}, 32)
	bigCh.SetTile(3, 4, 2)
	if err := m.PutChunk(1, bigCh); err != nil {
		t.Fatalf("PutChunk(32): %v", err)
	}
	got = got[:0]
	nextRev, ok = m.TileRectChangesSince(rev, func(col, row, w, h int) {
		got = append(got, rect{col, row, w, h})
	})
	if !ok || !slices.Equal(got, []rect{{32, -32, 32, 32}}) {
		t.Fatalf("PutChunk(32) rects = (%v, %v), want ([{32 -32 32 32}], true)", got, ok)
	}

	// Large FillRect records one bounding rectangle for TileRectChangesSince while TileChangesSince signals ok=false.
	rev = nextRev
	m.FillRect(0, -10, -10, 40, 40, 3)
	if _, cellOK := m.TileChangesSince(rev, nil); cellOK {
		t.Fatal("TileChangesSince returned ok=true after 40x40 FillRect")
	}
	got = got[:0]
	nextRev, ok = m.TileRectChangesSince(rev, func(col, row, w, h int) {
		got = append(got, rect{col, row, w, h})
	})
	if !ok || !slices.Equal(got, []rect{{-10, -10, 40, 40}}) {
		t.Fatalf("large FillRect rects = (%v, %v), want ([{-10 -10 40 40}], true)", got, ok)
	}

	// SetFlags invalidates every reader (both TileRectChangesSince and TileChangesSince return ok=false).
	rev = nextRev
	m.SetFlags(1, tilemap.TileSolid)
	if _, rectOK := m.TileRectChangesSince(rev, func(int, int, int, int) { t.Fatal("unexpected callback after SetFlags") }); rectOK {
		t.Fatal("TileRectChangesSince returned ok=true after SetFlags")
	}

	// Ring-buffer overflow (>1024 edits) also causes TileRectChangesSince to return ok=false without replaying entries.
	overflowStart := m.TileRevision()
	for i := range 1100 {
		m.SetTile(0, -64+(i%64), -64+(i/64), uint32(1+i%4))
	}
	overflowCur, overflowOK := m.TileRectChangesSince(overflowStart, func(int, int, int, int) {
		t.Fatal("unexpected callback after ring-buffer overflow")
	})
	if overflowOK || overflowCur <= overflowStart {
		t.Fatalf("TileRectChangesSince after ring overflow = (%d, %v), want (rev>%d, false)", overflowCur, overflowOK, overflowStart)
	}
}

func TestTileCellPhysicsNavigationAndForEachCellFlags(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{}, 16, 16, 2, 1)
	ts.PhysicsLayers = []tilemap.TilesetPhysicsLayer{{Name: "world"}}
	ts.TilePhysics = map[uint32]map[string]tilemap.TilePhysics{
		0: {
			"world": {
				Shapes:          []tilemap.TileShape{{Shape: tilemap.ObjectPolygon, Points: []core.Point{{X: 0, Y: 16}, {X: 16, Y: 0}, {X: 16, Y: 16}}}},
				VelocityX:       40,
				VelocityY:       10,
				AngularVelocity: 2,
			},
		},
	}
	ts.NavigationLayers = []tilemap.TilesetNavigationLayer{{Name: "ground", Flags: 1}}
	ts.TileNavigation = map[uint32]map[string]tilemap.TileNavigation{
		0: {
			"ground": {
				Polygon: []core.Point{{X: 8, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 8, Y: 16}},
				Area:    2,
			},
		},
	}
	ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
		0: {
			1: {Alt: 1, FlipFlags: tilemap.FlipHorizontal},
			2: {
				Alt:       2,
				FlipFlags: tilemap.FlipDiagonal | tilemap.FlipHorizontal, // 90 deg CW
				Shapes:    []tilemap.TileShape{{Shape: tilemap.ObjectRect, Points: []core.Point{{X: 0, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 8}, {X: 0, Y: 8}}}},
			},
		},
	}
	m := tilemap.NewInfinite(16, 16, ts)

	// Alt 1 flips physics shape, reverses VelocityX, negates AngularVelocity, and flips navigation polygon to left half.
	tp1, ok := m.TileCellPhysics(tilemap.TileCell{GID: 1, Alt: 1}, "world")
	if !ok {
		t.Fatal("TileCellPhysics(alt=1) not found")
	}
	if tp1.VelocityX != -40 || tp1.VelocityY != 10 || tp1.AngularVelocity != -2 {
		t.Fatalf("TileCellPhysics(alt=1) vel=(%v,%v,%v), want (-40,10,-2)", tp1.VelocityX, tp1.VelocityY, tp1.AngularVelocity)
	}
	wantFlipTri := []core.Point{{X: 16, Y: 16}, {X: 0, Y: 0}, {X: 0, Y: 16}}
	if !slices.Equal(tp1.Shapes[0].Points, wantFlipTri) {
		t.Fatalf("TileCellPhysics(alt=1) shape = %v, want %v", tp1.Shapes[0].Points, wantFlipTri)
	}

	// Alt 1 composed with cell FlipHorizontal cancels back to identity.
	tpCancel, ok := m.TileCellPhysics(tilemap.TileCell{GID: 1 | tilemap.FlipHorizontal, Alt: 1}, "world")
	if !ok || tpCancel.VelocityX != 40 || tpCancel.AngularVelocity != 2 {
		t.Fatalf("TileCellPhysics(alt=1 + cell FlipH) = %+v, %v", tpCancel, ok)
	}

	// Alt 2 overrides shapes and rotates 90 deg CW (det = +1 so AngularVelocity sign stays +2; top half becomes right half).
	tp2, ok := m.TileCellPhysics(tilemap.TileCell{GID: 1, Alt: 2}, "world")
	if !ok || len(tp2.Shapes) != 1 {
		t.Fatalf("TileCellPhysics(alt=2) = %+v, %v", tp2, ok)
	}
	if tp2.VelocityX != -10 || tp2.VelocityY != 40 || tp2.AngularVelocity != 2 {
		t.Fatalf("TileCellPhysics(alt=2) vel=(%v,%v,%v), want (-10,40,2)", tp2.VelocityX, tp2.VelocityY, tp2.AngularVelocity)
	}
	wantRotRect := []core.Point{{X: 16, Y: 0}, {X: 16, Y: 16}, {X: 8, Y: 16}, {X: 8, Y: 0}}
	if !slices.Equal(tp2.Shapes[0].Points, wantRotRect) {
		t.Fatalf("TileCellPhysics(alt=2) shape = %v, want %v", tp2.Shapes[0].Points, wantRotRect)
	}

	// Navigation polygon flips with Alt 1 (left half) and cancels when combined with cell FlipH.
	tn1, ok := m.TileCellNavigation(tilemap.TileCell{GID: 1, Alt: 1}, "ground")
	if !ok {
		t.Fatal("TileCellNavigation(alt=1) not found")
	}
	wantNavLeft := []core.Point{{X: 8, Y: 0}, {X: 0, Y: 0}, {X: 0, Y: 16}, {X: 8, Y: 16}}
	if !slices.Equal(tn1.Polygon, wantNavLeft) {
		t.Fatalf("TileCellNavigation(alt=1) = %v, want %v", tn1.Polygon, wantNavLeft)
	}
	tnCancel, ok := m.TileCellNavigation(tilemap.TileCell{GID: 1 | tilemap.FlipHorizontal, Alt: 1}, "ground")
	if !ok || !slices.Equal(tnCancel.Polygon, ts.TileNavigation[0]["ground"].Polygon) {
		t.Fatalf("TileCellNavigation(alt=1 + cell FlipH) = %v, %v", tnCancel.Polygon, ok)
	}

	// ForEachCellFlags yields overrides in deterministic (row, col) order including negative coordinates.
	m.SetCellFlags(5, 2, tilemap.TileSolid)
	m.SetCellFlags(-3, -4, tilemap.TileOneWay)
	m.SetCellFlags(1, -4, tilemap.TileSolid)
	type cf struct {
		col, row int
		flags    tilemap.TileFlags
	}
	var gotCF []cf
	m.ForEachCellFlags(func(col, row int, flags tilemap.TileFlags) {
		gotCF = append(gotCF, cf{col, row, flags})
	})
	wantCF := []cf{
		{-3, -4, tilemap.TileOneWay},
		{1, -4, tilemap.TileSolid},
		{5, 2, tilemap.TileSolid},
	}
	if !slices.Equal(gotCF, wantCF) {
		t.Fatalf("ForEachCellFlags = %v, want %v", gotCF, wantCF)
	}
}

package tilemap_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	tileHazard tilemap.TileFlags = 1 << 2
	tileWater  tilemap.TileFlags = 1 << 3
)

func makeQueryMap() *tilemap.Tilemap {
	// 5x5 map of 16x16 tiles ([0, 80) x [0, 80)).
	// Tile 1 = TileSolid
	// Tile 2 = TileOneWay
	// Tile 3 = tileHazard
	// Tile 4 = TileSolid | tileHazard
	m := tilemap.New(5, 5, 16, 16)
	m.SetFlags(1, tilemap.TileSolid)
	m.SetFlags(2, tilemap.TileOneWay)
	m.SetFlags(3, tileHazard)
	m.SetFlags(tilemap.FlipHorizontal|4, tilemap.TileSolid|tileHazard)

	// Layer 0 layout (5x5):
	// row 0: 0 0 1 0 0
	// row 1: 0 2 0 1 0
	// row 2: 1 0 0 0 3
	// row 3: 0 0 4 0 0
	// row 4: 0 0 0 0 1
	m.Layers = []tilemap.TileLayer{
		tilemap.NewTileLayer("base", 5, 5, []uint32{
			0, 0, 1, 0, 0,
			0, 2, 0, 1, 0,
			1, 0, 0, 0, 3,
			0, 0, tilemap.FlipVertical | 4, 0, 0,
			0, 0, 0, 0, 1,
		}),
	}
	return m
}

func TestTileFlagsAndCellOverrides(t *testing.T) {
	m := makeQueryMap()
	// Add a second layer placing a water tile on top of the solid tile at (2, 0).
	m.SetFlags(5, tileWater)
	overlay := tilemap.NewTileLayer("overlay", 5, 5, nil)
	overlay.Data[0*5+2] = 5
	m.Layers = append(m.Layers, overlay)

	// Combined flags across layers.
	if got := m.FlagsAt(2, 0); got != tilemap.TileSolid|tileWater {
		t.Fatalf("FlagsAt(2,0) = %v, want TileSolid|tileWater", got)
	}
	// Flipped tile GID still inherits its tile ID's flags.
	if got := m.FlagsAt(2, 3); got != tilemap.TileSolid|tileHazard {
		t.Fatalf("FlagsAt(2,3) = %v, want TileSolid|tileHazard", got)
	}
	if got := m.FlagsAt(1, 1); got != tilemap.TileOneWay {
		t.Fatalf("FlagsAt(1,1) = %v, want TileOneWay", got)
	}
	if got := m.FlagsAt(4, 2); got != tileHazard {
		t.Fatalf("FlagsAt(4,2) = %v, want tileHazard", got)
	}
	// Out of bounds returns 0.
	if got := m.FlagsAt(-1, 0); got != 0 {
		t.Fatalf("FlagsAt(-1,0) = %v, want 0", got)
	}
	if got := m.FlagsAt(5, 0); got != 0 {
		t.Fatalf("FlagsAt(5,0) = %v, want 0", got)
	}

	// Cell override takes precedence, including clearing a solid cell to 0 or marking an empty cell solid.
	m.SetCellFlags(2, 0, 0)
	if got := m.FlagsAt(2, 0); got != 0 {
		t.Fatalf("after SetCellFlags(2,0,0): FlagsAt = %v, want 0", got)
	}
	m.ClearCellFlags(2, 0)
	if got := m.FlagsAt(2, 0); got != tilemap.TileSolid|tileWater {
		t.Fatalf("after ClearCellFlags(2,0): FlagsAt = %v, want TileSolid|tileWater", got)
	}
	m.SetCellFlags(0, 0, tilemap.TileSolid)
	if got := m.FlagsAt(0, 0); got != tilemap.TileSolid {
		t.Fatalf("empty cell override FlagsAt(0,0) = %v, want TileSolid", got)
	}
}

func TestTilesInRectEdgesCornersNegativeAndOutOfBounds(t *testing.T) {
	// 4x4 fully populated solid map ([0, 64) x [0, 64)).
	m := tilemap.New(4, 4, 16, 16)
	m.SetFlags(1, tilemap.TileSolid)
	m.SetFlags(2, tilemap.TileOneWay)
	data := make([]uint32, 16)
	for i := range data {
		data[i] = 1
	}
	data[1*4+1] = 2 // (1, 1) is one-way
	m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("grid", 4, 4, data)}

	type cell struct{ col, row int }
	gotCells := func(hits []tilemap.TileHit) []cell {
		out := make([]cell, len(hits))
		for i, h := range hits {
			out[i] = cell{h.Col, h.Row}
		}
		return out
	}
	assertCells := func(name string, got []tilemap.TileHit, want []cell) {
		t.Helper()
		gc := gotCells(got)
		if len(gc) != len(want) {
			t.Fatalf("%s: got %v, want %v", name, gc, want)
		}
		for i := range want {
			if gc[i] != want[i] {
				t.Fatalf("%s: got %v, want %v", name, gc, want)
			}
		}
	}

	// Exact single tile [16, 32) x [16, 32) must NOT include adjacent edge/corner tiles.
	exactOne := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 16, Y: 16},
		Size:   core.Size{Width: 16, Height: 16},
	}, 0)
	assertCells("exact single tile", exactOne, []cell{{1, 1}})
	wantBounds := core.Bounds{Origin: core.Point{X: 16, Y: 16}, Size: core.Size{Width: 16, Height: 16}}
	if exactOne[0].Bounds != wantBounds || exactOne[0].Flags != tilemap.TileOneWay || exactOne[0].TileID != 2 {
		t.Fatalf("exact single tile hit = %+v, want bounds=%+v oneway id=2", exactOne[0], wantBounds)
	}

	// Exact single tile filtered by TileSolid misses the TileOneWay cell at (1, 1).
	assertCells("exact single tile solid filter", m.TilesInRect(wantBounds, tilemap.TileSolid), nil)

	// Spanning corner (16, 16) hits all 4 surrounding tiles in row-major order.
	cornerHits := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 15, Y: 15},
		Size:   core.Size{Width: 2, Height: 2},
	}, 0)
	assertCells("spanning corner (16,16)", cornerHits, []cell{{0, 0}, {1, 0}, {0, 1}, {1, 1}})

	// Spanning corner filtered to TileSolid skips (1, 1).
	cornerSolid := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 15, Y: 15},
		Size:   core.Size{Width: 2, Height: 2},
	}, tilemap.TileSolid)
	assertCells("spanning corner solid", cornerSolid, []cell{{0, 0}, {1, 0}, {0, 1}})

	// Touching outer left edge [-16, 0) x [0, 16) -> empty.
	assertCells("touching left edge outside", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -16, Y: 0},
		Size:   core.Size{Width: 16, Height: 16},
	}, 0), nil)

	// Touching outer right edge [64, 80) x [0, 16) -> empty.
	assertCells("touching right edge outside", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 64, Y: 0},
		Size:   core.Size{Width: 16, Height: 16},
	}, 0), nil)

	// Completely negative rect -> empty.
	assertCells("completely negative", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -64, Y: -64},
		Size:   core.Size{Width: 32, Height: 32},
	}, 0), nil)

	// Negative coords overlapping top-left tile [-8, 8) x [-8, 8) -> (0, 0).
	assertCells("partial negative overlap", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -8, Y: -8},
		Size:   core.Size{Width: 16, Height: 16},
	}, 0), []cell{{0, 0}})

	// Extending past bottom-right [56, 120) x [56, 120) -> (3, 3).
	assertCells("partial bottom-right overflow", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 56, Y: 56},
		Size:   core.Size{Width: 64, Height: 64},
	}, 0), []cell{{3, 3}})

	// Zero-size rect returns nil.
	assertCells("zero width", m.TilesInRect(core.Bounds{
		Origin: core.Point{X: 8, Y: 8},
		Size:   core.Size{Width: 0, Height: 16},
	}, 0), nil)
}

func TestRaycastSolidOneWayNormalsFractionsAndMisses(t *testing.T) {
	m := makeQueryMap()

	checkHit := func(name string, from, to core.Point, mask tilemap.TileFlags,
		wantCol, wantRow int, wantID uint32, wantFlags tilemap.TileFlags,
		wantPt, wantNorm core.Point, wantT float32) {
		t.Helper()
		hit, ok := m.Raycast(from, to, mask)
		if !ok {
			t.Fatalf("%s: expected hit, got miss", name)
		}
		if hit.Col != wantCol || hit.Row != wantRow || hit.TileID != wantID || hit.Flags != wantFlags {
			t.Fatalf("%s: cell=(%d,%d) id=%d flags=%v, want (%d,%d) id=%d flags=%v",
				name, hit.Col, hit.Row, hit.TileID, hit.Flags, wantCol, wantRow, wantID, wantFlags)
		}
		if !nearPt(hit.Point, wantPt, 1e-3) {
			t.Fatalf("%s: point=%+v, want %+v", name, hit.Point, wantPt)
		}
		if !nearPt(hit.Normal, wantNorm, 1e-3) {
			t.Fatalf("%s: normal=%+v, want %+v", name, hit.Normal, wantNorm)
		}
		if !(math.Abs(float64(hit.T-wantT)) <= 1e-4) {
			t.Fatalf("%s: T=%g, want %g", name, hit.T, wantT)
		}
	}

	// Horizontal left-to-right hitting solid tile (2, 0) at x=32.
	checkHit("horizontal L->R solid",
		core.Point{X: 8, Y: 8}, core.Point{X: 56, Y: 8}, tilemap.TileSolid,
		2, 0, 1, tilemap.TileSolid,
		core.Point{X: 32, Y: 8}, core.Point{X: -1, Y: 0}, 0.5)

	// Horizontal right-to-left hitting solid tile (2, 0) at x=48.
	checkHit("horizontal R->L solid",
		core.Point{X: 72, Y: 8}, core.Point{X: 24, Y: 8}, tilemap.TileSolid,
		2, 0, 1, tilemap.TileSolid,
		core.Point{X: 48, Y: 8}, core.Point{X: 1, Y: 0}, 0.5)

	// Vertical top-to-bottom hitting one-way platform (1, 1) at y=16.
	checkHit("vertical T->B one-way",
		core.Point{X: 24, Y: 0}, core.Point{X: 24, Y: 64}, tilemap.TileOneWay,
		1, 1, 2, tilemap.TileOneWay,
		core.Point{X: 24, Y: 16}, core.Point{X: 0, Y: -1}, 0.25)

	// Same vertical ray with TileSolid passes through (1, 1) one-way and misses completely.
	if hit, ok := m.Raycast(core.Point{X: 24, Y: 0}, core.Point{X: 24, Y: 64}, tilemap.TileSolid); ok {
		t.Fatalf("TileSolid ray unexpectedly hit %+v through one-way platform", hit)
	}

	// Vertical bottom-to-top hitting solid+hazard tile (2, 3) at y=64.
	checkHit("vertical B->T solid+hazard",
		core.Point{X: 40, Y: 80}, core.Point{X: 40, Y: 32}, tilemap.TileSolid,
		2, 3, 4, tilemap.TileSolid|tileHazard,
		core.Point{X: 40, Y: 64}, core.Point{X: 0, Y: 1}, float32(16.0/48.0))

	// Diagonal ray from (0, 8) to (64, 40) (slope 1/2): crosses x=16 at y=16 (entering (1,1) one-way)
	// and with TileSolid continues to x=48, y=32? Let's trace: at x=48, y=32 (just below (3,1) [48,64)x[16,32)).
	// Aim directly at (3, 1) left face: from (8, 8) to (56, 32) -> at x=48, t=40/48=5/6, y=8+24*5/6=28 in [16,32).
	checkHit("diagonal hits left face of (3,1)",
		core.Point{X: 8, Y: 8}, core.Point{X: 56, Y: 32}, tilemap.TileSolid,
		3, 1, 1, tilemap.TileSolid,
		core.Point{X: 48, Y: 28}, core.Point{X: -1, Y: 0}, float32(40.0/48.0))

	// Custom flag filter hits hazard tile (4, 2) at x=64, ignoring solid tile (0, 2) behind/on other side.
	checkHit("custom flag hazard",
		core.Point{X: 32, Y: 40}, core.Point{X: 80, Y: 40}, tileHazard,
		4, 2, 3, tileHazard,
		core.Point{X: 64, Y: 40}, core.Point{X: -1, Y: 0}, float32(32.0/48.0))

	// Ray entering map from negative X hits solid border tile (0, 2) at x=0.
	checkHit("enter map from negative X",
		core.Point{X: -16, Y: 40}, core.Point{X: 16, Y: 40}, tilemap.TileSolid,
		0, 2, 1, tilemap.TileSolid,
		core.Point{X: 0, Y: 40}, core.Point{X: -1, Y: 0}, 0.5)

	// Ray starting on the exact right face of solid (0, 2) moving right into empty (1, 2) must MISS.
	if hit, ok := m.Raycast(core.Point{X: 16, Y: 40}, core.Point{X: 48, Y: 40}, tilemap.TileSolid); ok {
		t.Fatalf("ray moving away from solid boundary spuriously hit %+v", hit)
	}

	// Ray starting on exact right face of solid (0, 2) moving left INTO (0, 2) hits at T=0 with Normal=(+1,0).
	checkHit("start on face moving into solid",
		core.Point{X: 16, Y: 40}, core.Point{X: 0, Y: 40}, tilemap.TileSolid,
		0, 2, 1, tilemap.TileSolid,
		core.Point{X: 16, Y: 40}, core.Point{X: 1, Y: 0}, 0)

	// Ray ending exactly on solid face hits at T=1.
	checkHit("end exactly on face",
		core.Point{X: 16, Y: 8}, core.Point{X: 32, Y: 8}, tilemap.TileSolid,
		2, 0, 1, tilemap.TileSolid,
		core.Point{X: 32, Y: 8}, core.Point{X: -1, Y: 0}, 1)

	// Misses: too short, completely outside map, and grazing outer corner without entering interior.
	for _, tc := range []struct {
		name     string
		from, to core.Point
	}{
		{"segment stops before wall", core.Point{X: 8, Y: 8}, core.Point{X: 31, Y: 8}},
		{"completely outside map", core.Point{X: -40, Y: -40}, core.Point{X: -10, Y: -10}},
		{"above map", core.Point{X: 0, Y: -8}, core.Point{X: 80, Y: -8}},
		{"zero length on empty cell", core.Point{X: 8, Y: 8}, core.Point{X: 8, Y: 8}},
	} {
		if hit, ok := m.Raycast(tc.from, tc.to, tilemap.TileSolid); ok {
			t.Fatalf("%s: expected miss, got %+v", tc.name, hit)
		}
	}

	// Grazing corner (0, 0) of a map where (0, 0) is solid must MISS.
	cornerMap := tilemap.New(2, 2, 16, 16)
	cornerMap.SetFlags(1, tilemap.TileSolid)
	cornerMap.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 2, 2, []uint32{
		1, 0,
		0, 1,
	})}
	if hit, ok := cornerMap.Raycast(core.Point{X: -16, Y: 16}, core.Point{X: 16, Y: -16}, tilemap.TileSolid); ok {
		t.Fatalf("grazing outer corner unexpectedly hit %+v", hit)
	}

	// Exact corner crossing into diagonal tile (1, 1) from empty (0, 0) gives diagonal normal.
	diagMap := tilemap.New(2, 2, 16, 16)
	diagMap.SetFlags(1, tilemap.TileSolid)
	diagMap.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 2, 2, []uint32{
		0, 0,
		0, 1,
	})}
	inv := core.Points(-float32(1 / math.Sqrt2))
	hit, ok := diagMap.Raycast(core.Point{X: 0, Y: 0}, core.Point{X: 32, Y: 32}, tilemap.TileSolid)
	if !ok || hit.Col != 1 || hit.Row != 1 || !nearPt(hit.Point, core.Point{X: 16, Y: 16}, 1e-3) ||
		!nearPt(hit.Normal, core.Point{X: inv, Y: inv}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("diagonal corner hit = %+v (ok=%v), want (1,1) at (16,16) norm (%g,%g) T=0.5", hit, ok, inv, inv)
	}

	// Diagonal wall (both orthogonal neighbors solid) blocks diagonal ray instead of tunneling through seam.
	seamMap := tilemap.New(2, 2, 16, 16)
	seamMap.SetFlags(1, tilemap.TileSolid)
	seamMap.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 2, 2, []uint32{
		0, 1,
		1, 0,
	})}
	if hit, ok := seamMap.Raycast(core.Point{X: 0, Y: 0}, core.Point{X: 32, Y: 32}, tilemap.TileSolid); !ok || !nearPt(hit.Point, core.Point{X: 16, Y: 16}, 1e-3) {
		t.Fatalf("diagonal seam should block at (16,16), got hit=%+v ok=%v", hit, ok)
	}
}

type projectionCase struct {
	name         string
	orientation  tilemap.Orientation
	staggerAxis  tilemap.StaggerAxis
	staggerIndex tilemap.StaggerIndex
	tw, th, side float32
}

var allNonOrthoProjectionCases = []projectionCase{
	{"iso_64x32", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32, 0},
	{"iso_48x30", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 48, 30, 0},
	{"stag_y_odd", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32, 0},
	{"stag_y_even", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerEven, 64, 32, 0},
	{"stag_x_odd", tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerOdd, 64, 32, 0},
	{"stag_x_even", tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerEven, 64, 32, 0},
	{"hex_pointy_odd_default", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36, 0},
	{"hex_pointy_even_short", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerEven, 32, 36, 10},
	{"hex_pointy_odd_long", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36, 26},
	{"hex_flat_odd_default", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerOdd, 36, 32, 0},
	{"hex_flat_even_short", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 36, 32, 10},
	{"hex_flat_odd_long", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerOdd, 36, 32, 26},
	{"hex_pointy_brick", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 32, 32},
	{"hex_flat_brick", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 32, 32, 32},
}

func cellPolygonWorld(m *tilemap.Tilemap, col, row int) [][2]float64 {
	o := m.TileOrigin(col, row)
	ox, oy := float64(o.X), float64(o.Y)
	tw, th := float64(m.TileWidth), float64(m.TileHeight)
	switch m.Orientation {
	case tilemap.OrientationIsometric, tilemap.OrientationStaggered:
		return [][2]float64{
			{ox + tw/2, oy},
			{ox + tw, oy + th/2},
			{ox + tw/2, oy + th},
			{ox, oy + th/2},
		}
	case tilemap.OrientationHexagonal:
		s := float64(m.HexSideLength)
		if m.StaggerAxis == tilemap.StaggerX {
			if s <= 0 {
				s = tw / 2
			}
			s = min(s, tw)
			dx := (tw - s) / 2
			return [][2]float64{
				{ox + dx, oy},
				{ox + tw - dx, oy},
				{ox + tw, oy + th/2},
				{ox + tw - dx, oy + th},
				{ox + dx, oy + th},
				{ox, oy + th/2},
			}
		}
		if s <= 0 {
			s = th / 2
		}
		s = min(s, th)
		dy := (th - s) / 2
		return [][2]float64{
			{ox + tw/2, oy},
			{ox + tw, oy + dy},
			{ox + tw, oy + th - dy},
			{ox + tw/2, oy + th},
			{ox, oy + th - dy},
			{ox, oy + dy},
		}
	default:
		return [][2]float64{{ox, oy}, {ox + tw, oy}, {ox + tw, oy + th}, {ox, oy + th}}
	}
}

func rectOverlapsConvexPolyOracle(r core.Bounds, poly [][2]float64) bool {
	minX := float64(r.Origin.X)
	maxX := minX + float64(r.Size.Width)
	minY := float64(r.Origin.Y)
	maxY := minY + float64(r.Size.Height)
	rectVerts := [4][2]float64{{minX, minY}, {maxX, minY}, {maxX, maxY}, {minX, maxY}}

	axes := make([][2]float64, 0, len(poly)+2)
	axes = append(axes, [2]float64{1, 0}, [2]float64{0, 1})
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		ex, ey := b[0]-a[0], b[1]-a[1]
		l := math.Hypot(ex, ey)
		if l <= 1e-12 {
			continue
		}
		axes = append(axes, [2]float64{ey / l, -ex / l})
	}
	for _, ax := range axes {
		rMin, rMax := math.Inf(1), math.Inf(-1)
		for _, v := range rectVerts {
			p := v[0]*ax[0] + v[1]*ax[1]
			rMin = min(rMin, p)
			rMax = max(rMax, p)
		}
		pMin, pMax := math.Inf(1), math.Inf(-1)
		for _, v := range poly {
			p := v[0]*ax[0] + v[1]*ax[1]
			pMin = min(pMin, p)
			pMax = max(pMax, p)
		}
		const tol = 1e-7
		if rMax <= pMin+tol || pMax <= rMin+tol {
			return false
		}
	}
	return true
}

func raycastConvexPolyOracle(from, to core.Point, poly [][2]float64) (tHit float64, norm [2]float64, ok bool) {
	fx, fy := float64(from.X), float64(from.Y)
	dx, dy := float64(to.X)-fx, float64(to.Y)-fy
	tIn, tOut := math.Inf(-1), math.Inf(1)
	var entryNormals [][2]float64
	const eps = 1e-9

	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		ex, ey := b[0]-a[0], b[1]-a[1]
		l := math.Hypot(ex, ey)
		if l <= 1e-12 {
			continue
		}
		nx, ny := ey/l, -ex/l
		num := (a[0]-fx)*nx + (a[1]-fy)*ny
		denom := dx*nx + dy*ny
		if math.Abs(denom) <= 1e-12 {
			if num < -eps {
				return 0, [2]float64{}, false
			}
			continue
		}
		t := num / denom
		if denom < 0 {
			if t > tIn+eps {
				tIn = t
				entryNormals = entryNormals[:0]
				entryNormals = append(entryNormals, [2]float64{nx, ny})
			} else if math.Abs(t-tIn) <= eps {
				entryNormals = append(entryNormals, [2]float64{nx, ny})
			}
		} else if t < tOut {
			tOut = t
		}
	}
	if tIn >= tOut-eps {
		return 0, [2]float64{}, false
	}
	if tOut <= eps || tIn > 1+eps {
		return 0, [2]float64{}, false
	}
	if tIn < -eps {
		return 0, [2]float64{}, true
	}
	var nx, ny float64
	for _, en := range entryNormals {
		nx += en[0]
		ny += en[1]
	}
	if l := math.Hypot(nx, ny); l > 0 {
		nx /= l
		ny /= l
	}
	return max(0.0, min(1.0, tIn)), [2]float64{nx, ny}, true
}

func makeProjectedTestMap(pc projectionCase, chunked bool, origin core.Point) (*tilemap.Tilemap, int, int, int, int) {
	var m *tilemap.Tilemap
	minC, minR, maxC, maxR := 0, 0, 5, 5
	if chunked {
		m = tilemap.NewInfinite(pc.tw, pc.th)
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
		minC, minR, maxC, maxR = -4, -4, 3, 3
	} else {
		m = tilemap.New(6, 6, pc.tw, pc.th)
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("world", 6, 6, make([]uint32, 36))}
	}
	m.Orientation = pc.orientation
	m.StaggerAxis = pc.staggerAxis
	m.StaggerIndex = pc.staggerIndex
	m.HexSideLength = pc.side
	m.Origin = origin
	m.SetFlags(1, tilemap.TileSolid)
	m.SetFlags(2, tilemap.TileOneWay)
	m.SetFlags(3, tileHazard)

	for r := minR; r <= maxR; r++ {
		for c := minC; c <= maxC; c++ {
			v := ((c*7+r*13)%5 + 5) % 5
			switch v {
			case 0:
				m.SetTile(0, c, r, 1)
			case 1:
				m.SetTile(0, c, r, 2)
			case 2:
				m.SetTile(0, c, r, 3)
			}
		}
	}
	// Also test a per-cell flag override.
	m.SetCellFlags(minC+1, minR+1, tilemap.TileSolid)
	return m, minC, minR, maxC, maxR
}

func TestTilesInRectProjectedExactAndOracle(t *testing.T) {
	origins := []core.Point{{X: 0, Y: 0}, {X: -125.5, Y: 83.25}}
	for _, pc := range allNonOrthoProjectionCases {
		for _, chunked := range []bool{false, true} {
			for _, origin := range origins {
				mode := "dense"
				if chunked {
					mode = "chunked"
				}
				name := pc.name + "/" + mode
				if origin.X != 0 {
					name += "/offset"
				}
				t.Run(name, func(t *testing.T) {
					m, minC, minR, maxC, maxR := makeProjectedTestMap(pc, chunked, origin)
					wb := m.WorldBounds()

					// Query rectangles covering single-cell centers, multi-cell spans, AABB corners, and outside bounds.
					cMid := m.TileToWorld(minC+2, minR+2)
					oMid := m.TileOrigin(minC+2, minR+2)
					rects := []core.Bounds{
						{Origin: core.Point{X: cMid.X - 2, Y: cMid.Y - 2}, Size: core.Size{Width: 4, Height: 4}},
						{Origin: core.Point{X: cMid.X - core.Points(pc.tw), Y: cMid.Y - core.Points(pc.th)}, Size: core.Size{Width: core.Points(pc.tw * 2.2), Height: core.Points(pc.th * 2.1)}},
						// Small box sitting in the top-left corner of cell's AABB (outside diamond/pointy-hex/flat-hex interior).
						{Origin: core.Point{X: oMid.X + 0.5, Y: oMid.Y + 0.5}, Size: core.Size{Width: 2, Height: 2}},
						// Full map world bounds.
						wb,
						// Completely outside map.
						{Origin: core.Point{X: wb.Origin.X - 200, Y: wb.Origin.Y - 200}, Size: core.Size{Width: 50, Height: 50}},
					}

					for ri, qr := range rects {
						for _, mask := range []tilemap.TileFlags{0, tilemap.TileSolid, tilemap.TileOneWay} {
							got := m.TilesInRect(qr, mask)

							// Verify row-major order and exact TileOrigin-based Bounds.
							for i, h := range got {
								wantOrigin := m.TileOrigin(h.Col, h.Row)
								wantBounds := core.Bounds{
									Origin: wantOrigin,
									Size:   core.Size{Width: core.Points(pc.tw), Height: core.Points(pc.th)},
								}
								if h.Bounds != wantBounds {
									t.Fatalf("rect %d mask %v hit %d (%d,%d): bounds=%+v, want %+v", ri, mask, i, h.Col, h.Row, h.Bounds, wantBounds)
								}
								if i > 0 {
									prev := got[i-1]
									if h.Row < prev.Row || (h.Row == prev.Row && h.Col <= prev.Col) {
										t.Fatalf("rect %d mask %v: hits not row-major: (%d,%d) after (%d,%d)", ri, mask, h.Col, h.Row, prev.Col, prev.Row)
									}
								}
							}

							// Brute-force polygon SAT oracle across all cells.
							type cell struct{ c, r int }
							var want []cell
							for r := minR; r <= maxR; r++ {
								for c := minC; c <= maxC; c++ {
									flags := m.FlagsAt(c, r)
									if mask == 0 {
										if m.TileAt(0, c, r) == 0 && flags == 0 {
											continue
										}
									} else if flags&mask == 0 {
										continue
									}
									if rectOverlapsConvexPolyOracle(qr, cellPolygonWorld(m, c, r)) {
										want = append(want, cell{c, r})
									}
								}
							}
							if len(got) != len(want) {
								t.Fatalf("rect %d mask %v: got %d hits %+v, want %d %+v", ri, mask, len(got), got, len(want), want)
							}
							for i := range want {
								if got[i].Col != want[i].c || got[i].Row != want[i].r {
									t.Fatalf("rect %d mask %v: hit[%d]=(%d,%d), want (%d,%d)", ri, mask, i, got[i].Col, got[i].Row, want[i].c, want[i].r)
								}
							}
						}
					}
				})
			}
		}
	}
}

func TestTilesInRectProjectedTouchingEdgesExcluded(t *testing.T) {
	// Diamond isometric single solid tile at (0, 0) with 64x32 tiles, origin (10, 20).
	// Vertices: Top (42, 20), Right (74, 36), Bottom (42, 52), Left (10, 36).
	// Top-left edge midpoint: (26, 28).
	iso := tilemap.New(1, 1, 64, 32)
	iso.Orientation = tilemap.OrientationIsometric
	iso.Origin = core.Point{X: 10, Y: 20}
	iso.SetFlags(1, tilemap.TileSolid)
	iso.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 1, 1, []uint32{1})}

	// Rect [10, 26) x [20, 28) sits in the AABB corner and touches only the midpoint (26, 28) of the top-left diamond edge -> must MISS.
	if hits := iso.TilesInRect(core.Bounds{
		Origin: core.Point{X: 10, Y: 20},
		Size:   core.Size{Width: 16, Height: 8},
	}, tilemap.TileSolid); len(hits) != 0 {
		t.Fatalf("corner-touching rect on diamond unexpectedly hit %+v", hits)
	}
	// Expanding by 0.5 crosses into the diamond interior -> must HIT (0, 0).
	if hits := iso.TilesInRect(core.Bounds{
		Origin: core.Point{X: 10, Y: 20},
		Size:   core.Size{Width: 16.5, Height: 8.5},
	}, tilemap.TileSolid); len(hits) != 1 || hits[0].Col != 0 || hits[0].Row != 0 {
		t.Fatalf("slightly overlapping rect on diamond = %+v, want [(0,0)]", hits)
	}

	// Pointy-top hex single solid tile at (0, 0) with 32x36 tiles, HexSideLength=18, origin (5, 7).
	// Left vertical edge at x=5, y in [16, 34]; top-left edge from (5, 16) to (21, 7).
	hex := tilemap.New(1, 1, 32, 36)
	hex.Orientation = tilemap.OrientationHexagonal
	hex.StaggerAxis = tilemap.StaggerY
	hex.HexSideLength = 18
	hex.Origin = core.Point{X: 5, Y: 7}
	hex.SetFlags(1, tilemap.TileSolid)
	hex.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 1, 1, []uint32{1})}

	// Rect touching left edge from outside [0, 5) x [16, 34) -> must MISS.
	if hits := hex.TilesInRect(core.Bounds{
		Origin: core.Point{X: 0, Y: 16},
		Size:   core.Size{Width: 5, Height: 18},
	}, tilemap.TileSolid); len(hits) != 0 {
		t.Fatalf("outside-edge-touching rect on hex unexpectedly hit %+v", hits)
	}
	// Rect sitting strictly in top-left triangle outside hex [5, 11) x [7, 10) -> must MISS.
	if hits := hex.TilesInRect(core.Bounds{
		Origin: core.Point{X: 5, Y: 7},
		Size:   core.Size{Width: 6, Height: 3},
	}, tilemap.TileSolid); len(hits) != 0 {
		t.Fatalf("AABB-corner rect outside hex unexpectedly hit %+v", hits)
	}
}

func TestRaycastProjectedExactEdgesAndNormals(t *testing.T) {
	// 1. Isometric diamond (64x32) with non-zero origin (100, 50), solid cell at (1, 1).
	// TileOrigin(1, 1) = (100 + 0, 50 + 32) = (100, 82).
	// Vertices: Top (132, 82), Right (164, 98), Bottom (132, 114), Left (100, 98).
	// Outward edge normals: (±32, ±64) / hypot(64, 32) = (±1/sqrt(5), ±2/sqrt(5)).
	iso := tilemap.New(3, 3, 64, 32)
	iso.Orientation = tilemap.OrientationIsometric
	iso.Origin = core.Point{X: 100, Y: 50}
	iso.SetFlags(1, tilemap.TileSolid)
	iso.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	iso.SetTile(0, 1, 1, 1)

	inv5 := float32(1 / math.Sqrt(5))
	nx, ny := core.Points(inv5), core.Points(2*inv5)

	isoCases := []struct {
		name     string
		from, to core.Point
		wantPt   core.Point
		wantNorm core.Point
		wantT    float32
	}{
		// Hit top-left edge at midpoint (116, 90): horizontal ray from (100, 90) to (132, 90) -> T=0.5.
		{"top-left face", core.Point{X: 100, Y: 90}, core.Point{X: 132, Y: 90},
			core.Point{X: 116, Y: 90}, core.Point{X: -nx, Y: -ny}, 0.5},
		// Hit top-right edge at midpoint (148, 90): horizontal ray from (164, 90) to (132, 90) -> T=0.5.
		{"top-right face", core.Point{X: 164, Y: 90}, core.Point{X: 132, Y: 90},
			core.Point{X: 148, Y: 90}, core.Point{X: nx, Y: -ny}, 0.5},
		// Hit bottom-right edge at midpoint (148, 106): horizontal ray from (164, 106) to (132, 106) -> T=0.5.
		{"bottom-right face", core.Point{X: 164, Y: 106}, core.Point{X: 132, Y: 106},
			core.Point{X: 148, Y: 106}, core.Point{X: nx, Y: ny}, 0.5},
		// Hit bottom-left edge at midpoint (116, 106): horizontal ray from (100, 106) to (132, 106) -> T=0.5.
		{"bottom-left face", core.Point{X: 100, Y: 106}, core.Point{X: 132, Y: 106},
			core.Point{X: 116, Y: 106}, core.Point{X: -nx, Y: ny}, 0.5},
		// Hit exact top vertex (132, 82) straight down: normal (0, -1).
		{"top vertex", core.Point{X: 132, Y: 66}, core.Point{X: 132, Y: 98},
			core.Point{X: 132, Y: 82}, core.Point{X: 0, Y: -1}, 0.5},
		// Hit exact left vertex (100, 98) moving right: normal (-1, 0).
		{"left vertex", core.Point{X: 68, Y: 98}, core.Point{X: 132, Y: 98},
			core.Point{X: 100, Y: 98}, core.Point{X: -1, Y: 0}, 0.5},
		// Start strictly inside at center (132, 98): T=0, normal=(0, 0).
		{"start inside", core.Point{X: 132, Y: 98}, core.Point{X: 164, Y: 98},
			core.Point{X: 132, Y: 98}, core.Point{X: 0, Y: 0}, 0},
		// Start on exact top-left face midpoint (116, 90) moving INTO diamond -> T=0, outward face normal.
		{"start on face inward", core.Point{X: 116, Y: 90}, core.Point{X: 132, Y: 90},
			core.Point{X: 116, Y: 90}, core.Point{X: -nx, Y: -ny}, 0},
		// End exactly on top-left face midpoint (116, 90) -> T=1.
		{"end on face", core.Point{X: 100, Y: 90}, core.Point{X: 116, Y: 90},
			core.Point{X: 116, Y: 90}, core.Point{X: -nx, Y: -ny}, 1},
	}
	for _, tc := range isoCases {
		hit, ok := iso.Raycast(tc.from, tc.to, tilemap.TileSolid)
		if !ok || hit.Col != 1 || hit.Row != 1 {
			t.Fatalf("iso %s: got (%+v, %v), want hit at (1,1)", tc.name, hit, ok)
		}
		if !nearPt(hit.Point, tc.wantPt, 1e-3) || !nearPt(hit.Normal, tc.wantNorm, 1e-3) || !(math.Abs(float64(hit.T-tc.wantT)) <= 1e-4) {
			t.Fatalf("iso %s: pt=%+v norm=%+v T=%g, want pt=%+v norm=%+v T=%g",
				tc.name, hit.Point, hit.Normal, hit.T, tc.wantPt, tc.wantNorm, tc.wantT)
		}
	}
	// Start on exact top-left face midpoint moving AWAY from diamond -> must MISS.
	if hit, ok := iso.Raycast(core.Point{X: 116, Y: 90}, core.Point{X: 80, Y: 90}, tilemap.TileSolid); ok {
		t.Fatalf("iso moving away from face unexpectedly hit %+v", hit)
	}
	// Zero-length ray inside solid vs empty.
	if hit, ok := iso.Raycast(core.Point{X: 132, Y: 98}, core.Point{X: 132, Y: 98}, tilemap.TileSolid); !ok || hit.Col != 1 || hit.Row != 1 || hit.T != 0 {
		t.Fatalf("iso zero-length inside solid = (%+v, %v)", hit, ok)
	}
	if hit, ok := iso.Raycast(core.Point{X: 105, Y: 84}, core.Point{X: 105, Y: 84}, tilemap.TileSolid); ok {
		t.Fatalf("iso zero-length in empty AABB corner unexpectedly hit %+v", hit)
	}

	// 2. Pointy-top hex (32x36, custom HexSideLength=12) with Origin=(-40, 20), solid at (1, 1).
	// rowH = (36+12)/2 = 24. StaggerOdd: row 1 is shifted right by 16.
	// TileOrigin(1, 1) = (-40 + 32 + 16, 20 + 24) = (8, 44).
	// Center = (24, 62). dy = (36-12)/2 = 12, hw = 16 -> diagLen = hypot(12, 16) = 20!
	// Slanted outward normals are exact (±12/20, ±16/20) = (±0.6, ±0.8)!
	hexP := tilemap.New(3, 3, 32, 36)
	hexP.Orientation = tilemap.OrientationHexagonal
	hexP.StaggerAxis = tilemap.StaggerY
	hexP.StaggerIndex = tilemap.StaggerOdd
	hexP.HexSideLength = 12
	hexP.Origin = core.Point{X: -40, Y: 20}
	hexP.SetFlags(1, tilemap.TileSolid)
	hexP.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	hexP.SetTile(0, 1, 1, 1)

	hexPCases := []struct {
		name     string
		from, to core.Point
		wantPt   core.Point
		wantNorm core.Point
		wantT    float32
	}{
		// Left vertical edge at x=8, y in [56, 68].
		{"left face", core.Point{X: -8, Y: 62}, core.Point{X: 24, Y: 62},
			core.Point{X: 8, Y: 62}, core.Point{X: -1, Y: 0}, 0.5},
		// Right vertical edge at x=40, y in [56, 68].
		{"right face", core.Point{X: 56, Y: 62}, core.Point{X: 24, Y: 62},
			core.Point{X: 40, Y: 62}, core.Point{X: 1, Y: 0}, 0.5},
		// Upper-left slanted edge from (8, 56) to (24, 44), midpoint (16, 50), normal (-0.6, -0.8).
		{"upper-left face", core.Point{X: 16, Y: 38}, core.Point{X: 16, Y: 62},
			core.Point{X: 16, Y: 50}, core.Point{X: -0.6, Y: -0.8}, 0.5},
		// Upper-right slanted edge from (24, 44) to (40, 56), midpoint (32, 50), normal (0.6, -0.8).
		{"upper-right face", core.Point{X: 32, Y: 38}, core.Point{X: 32, Y: 62},
			core.Point{X: 32, Y: 50}, core.Point{X: 0.6, Y: -0.8}, 0.5},
		// Lower-right slanted edge from (40, 68) to (24, 80), midpoint (32, 74), normal (0.6, 0.8).
		{"lower-right face", core.Point{X: 32, Y: 86}, core.Point{X: 32, Y: 62},
			core.Point{X: 32, Y: 74}, core.Point{X: 0.6, Y: 0.8}, 0.5},
		// Lower-left slanted edge from (24, 80) to (8, 68), midpoint (16, 74), normal (-0.6, 0.8).
		{"lower-left face", core.Point{X: 16, Y: 86}, core.Point{X: 16, Y: 62},
			core.Point{X: 16, Y: 74}, core.Point{X: -0.6, Y: 0.8}, 0.5},
	}
	for _, tc := range hexPCases {
		hit, ok := hexP.Raycast(tc.from, tc.to, tilemap.TileSolid)
		if !ok || hit.Col != 1 || hit.Row != 1 {
			t.Fatalf("hexP %s: got (%+v, %v), want hit at (1,1)", tc.name, hit, ok)
		}
		if !nearPt(hit.Point, tc.wantPt, 1e-3) || !nearPt(hit.Normal, tc.wantNorm, 1e-3) || !(math.Abs(float64(hit.T-tc.wantT)) <= 1e-4) {
			t.Fatalf("hexP %s: pt=%+v norm=%+v T=%g, want pt=%+v norm=%+v T=%g",
				tc.name, hit.Point, hit.Normal, hit.T, tc.wantPt, tc.wantNorm, tc.wantT)
		}
	}

	// 3. Flat-top hex (36x32, custom HexSideLength=12) with Origin=(20, -30), solid at (1, 1).
	// colW = (36+12)/2 = 24. StaggerOdd: col 1 shifted down by 16.
	// TileOrigin(1, 1) = (20 + 24, -30 + 32 + 16) = (44, 18).
	// Center = (62, 34). dx = (36-12)/2 = 12, hh = 16 -> diagLen = hypot(16, 12) = 20!
	// Slanted outward normals are exact (±16/20, ±12/20) = (±0.8, ±0.6)!
	hexF := tilemap.New(3, 3, 36, 32)
	hexF.Orientation = tilemap.OrientationHexagonal
	hexF.StaggerAxis = tilemap.StaggerX
	hexF.StaggerIndex = tilemap.StaggerOdd
	hexF.HexSideLength = 12
	hexF.Origin = core.Point{X: 20, Y: -30}
	hexF.SetFlags(1, tilemap.TileSolid)
	hexF.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	hexF.SetTile(0, 1, 1, 1)

	// Top horizontal edge y=18, x in [56, 68].
	if hit, ok := hexF.Raycast(core.Point{X: 62, Y: 2}, core.Point{X: 62, Y: 34}, tilemap.TileSolid); !ok ||
		hit.Col != 1 || hit.Row != 1 || !nearPt(hit.Point, core.Point{X: 62, Y: 18}, 1e-3) || !nearPt(hit.Normal, core.Point{X: 0, Y: -1}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("hexF top face = (%+v, %v)", hit, ok)
	}
	// Upper-left slanted edge from (44, 34) to (56, 18), midpoint (50, 26), normal (-0.8, -0.6).
	if hit, ok := hexF.Raycast(core.Point{X: 38, Y: 26}, core.Point{X: 62, Y: 26}, tilemap.TileSolid); !ok ||
		hit.Col != 1 || hit.Row != 1 || !nearPt(hit.Point, core.Point{X: 50, Y: 26}, 1e-3) || !nearPt(hit.Normal, core.Point{X: -0.8, Y: -0.6}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("hexF upper-left face = (%+v, %v)", hit, ok)
	}

	// 4. Diagonal seam blocking on isometric and shared-edge seam blocking on hexagonal maps.
	isoSeam := tilemap.New(2, 2, 64, 32)
	isoSeam.Orientation = tilemap.OrientationIsometric
	isoSeam.SetFlags(1, tilemap.TileSolid)
	isoSeam.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 2, 2, []uint32{
		1, 0,
		0, 1,
	})}
	// Shared vertex between (0,0) and (1,1) is (32, 32); horizontal ray through (32, 32) from left to right must block at (32, 32).
	if hit, ok := isoSeam.Raycast(core.Point{X: 0, Y: 32}, core.Point{X: 64, Y: 32}, tilemap.TileSolid); !ok || !nearPt(hit.Point, core.Point{X: 32, Y: 32}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("iso diagonal seam should block at (32,32), got (%+v, %v)", hit, ok)
	}

	hexSeam := tilemap.New(3, 3, 32, 36)
	hexSeam.Orientation = tilemap.OrientationHexagonal
	hexSeam.StaggerAxis = tilemap.StaggerY
	hexSeam.StaggerIndex = tilemap.StaggerOdd
	hexSeam.HexSideLength = 18
	hexSeam.SetFlags(1, tilemap.TileSolid)
	hexSeam.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	// Solid neighbors (0, 1) and (1, 1) share the vertical seam at x=48, y in [36, 54]; vertical ray from empty (1, 0) center (48, 18) down along x=48 must block at y=36.
	hexSeam.SetTile(0, 0, 1, 1)
	hexSeam.SetTile(0, 1, 1, 1)
	if hit, ok := hexSeam.Raycast(core.Point{X: 48, Y: 18}, core.Point{X: 48, Y: 54}, tilemap.TileSolid); !ok || !nearPt(hit.Point, core.Point{X: 48, Y: 36}, 1e-3) || !nearPt(hit.Normal, core.Point{X: 0, Y: -1}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("hex shared-edge seam should block at (48,36) norm (0,-1) T=0.5, got (%+v, %v)", hit, ok)
	}
}

func TestRaycastProjectedOracleAcrossOrientationsChunksAndOrigins(t *testing.T) {
	origins := []core.Point{{X: 0, Y: 0}, {X: -75.25, Y: 42.5}}
	// 12 non-axis-aligned / varied angles to thoroughly cover every face, diagonal, and vertex neighborhood.
	angles := []float64{0.07, 0.41, 0.79, 1.13, 1.52, 2.01, 2.57, 3.09, 3.63, 4.21, 4.91, 5.73}

	for _, pc := range allNonOrthoProjectionCases {
		for _, chunked := range []bool{false, true} {
			for _, origin := range origins {
				mode := "dense"
				if chunked {
					mode = "chunked"
				}
				name := pc.name + "/" + mode
				if origin.X != 0 {
					name += "/offset"
				}
				t.Run(name, func(t *testing.T) {
					m, minC, minR, maxC, maxR := makeProjectedTestMap(pc, chunked, origin)
					wb := m.WorldBounds()
					// Offset center slightly from exact grid vertices so symmetric rays avoid 4-way diagonal seams
					// that a per-polygon oracle does not treat as walls (diagonal seams are tested explicitly above).
					cx := float64(wb.Origin.X) + float64(wb.Size.Width)/2 + 1.13
					cy := float64(wb.Origin.Y) + float64(wb.Size.Height)/2 - 0.71
					radius := math.Hypot(float64(wb.Size.Width), float64(wb.Size.Height)) * 0.65

					type rayPair struct{ from, to core.Point }
					rays := make([]rayPair, 0, len(angles)*3)
					for _, ang := range angles {
						dx := math.Cos(ang) * radius
						dy := math.Sin(ang) * radius
						// Outside-to-outside across center, shifted rays, and inside-to-outside.
						rays = append(rays,
							rayPair{
								core.Point{X: core.Points(cx - dx), Y: core.Points(cy - dy)},
								core.Point{X: core.Points(cx + dx), Y: core.Points(cy + dy)},
							},
							rayPair{
								core.Point{X: core.Points(cx - dx + 13.7), Y: core.Points(cy - dy - 9.3)},
								core.Point{X: core.Points(cx + dx + 13.7), Y: core.Points(cy + dy - 9.3)},
							},
							rayPair{
								core.Point{X: core.Points(cx + 5.2), Y: core.Points(cy - 3.7)},
								core.Point{X: core.Points(cx + dx), Y: core.Points(cy + dy)},
							},
						)
					}

					for ri, rp := range rays {
						got, gotOK := m.Raycast(rp.from, rp.to, tilemap.TileSolid)

						// Brute-force polygon raycast oracle over all solid cells.
						bestOK := false
						bestT := math.Inf(1)
						bestCol, bestRow := 0, 0
						var bestNorm [2]float64
						for r := minR; r <= maxR; r++ {
							for c := minC; c <= maxC; c++ {
								if m.FlagsAt(c, r)&tilemap.TileSolid == 0 {
									continue
								}
								th, norm, ok := raycastConvexPolyOracle(rp.from, rp.to, cellPolygonWorld(m, c, r))
								if ok && (!bestOK || th < bestT) {
									bestOK = true
									bestT = th
									bestCol, bestRow = c, r
									bestNorm = norm
								}
							}
						}

						if gotOK != bestOK {
							t.Fatalf("ray %d (%+v -> %+v): gotOK=%v (%+v), wantOK=%v (cell (%d,%d) T=%g)",
								ri, rp.from, rp.to, gotOK, got, bestOK, bestCol, bestRow, bestT)
						}
						if !gotOK {
							continue
						}
						if got.Col != bestCol || got.Row != bestRow {
							t.Fatalf("ray %d (%+v -> %+v): got cell (%d,%d) T=%g, want (%d,%d) T=%g",
								ri, rp.from, rp.to, got.Col, got.Row, got.T, bestCol, bestRow, bestT)
						}
						if !(math.Abs(float64(got.T)-bestT) <= 1e-3) {
							t.Fatalf("ray %d: T=%g, want %g", ri, got.T, bestT)
						}
						wantPt := core.Point{
							X: core.Points(float64(rp.from.X) + bestT*float64(rp.to.X-rp.from.X)),
							Y: core.Points(float64(rp.from.Y) + bestT*float64(rp.to.Y-rp.from.Y)),
						}
						if !nearPt(got.Point, wantPt, 2e-2) {
							t.Fatalf("ray %d: point=%+v, want %+v", ri, got.Point, wantPt)
						}
						wantNorm := core.Point{X: core.Points(bestNorm[0]), Y: core.Points(bestNorm[1])}
						if !nearPt(got.Normal, wantNorm, 1e-2) {
							t.Fatalf("ray %d: normal=%+v, want %+v", ri, got.Normal, wantNorm)
						}
					}
				})
			}
		}
	}
}

func TestRaycastProjectedDistantSparseChunk(t *testing.T) {
	// Verify distant negative sparse chunk coordinates (like -10000) work cleanly on isometric, staggered, and hex maps.
	for _, pc := range []projectionCase{
		{"iso", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32, 0},
		{"staggered", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerEven, 64, 32, 0},
		{"hex", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36, 18},
	} {
		t.Run(pc.name, func(t *testing.T) {
			m := tilemap.NewInfinite(pc.tw, pc.th)
			m.Orientation = pc.orientation
			m.StaggerAxis = pc.staggerAxis
			m.StaggerIndex = pc.staggerIndex
			m.HexSideLength = pc.side
			m.Origin = core.Point{X: 35, Y: -25}
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("far", 16)}
			m.SetFlags(1, tilemap.TileSolid)

			const targetCol, targetRow = -1000, -1000
			m.SetTile(0, targetCol, targetRow, 1)
			center := m.TileToWorld(targetCol, targetRow)

			// TilesInRect around target center hits exactly (targetCol, targetRow).
			hits := m.TilesInRect(core.Bounds{
				Origin: core.Point{X: center.X - 2, Y: center.Y - 2},
				Size:   core.Size{Width: 4, Height: 4},
			}, tilemap.TileSolid)
			if len(hits) != 1 || hits[0].Col != targetCol || hits[0].Row != targetRow {
				t.Fatalf("distant TilesInRect = %+v, want [(%d,%d)]", hits, targetCol, targetRow)
			}

			// Raycast from left of center to center hits (targetCol, targetRow) with outward normal facing left.
			from := core.Point{X: center.X - core.Points(pc.tw*2), Y: center.Y}
			hit, ok := m.Raycast(from, center, tilemap.TileSolid)
			if !ok || hit.Col != targetCol || hit.Row != targetRow || !(hit.Normal.X < 0) {
				t.Fatalf("distant Raycast = (%+v, %v), want (%d,%d) with Normal.X < 0", hit, ok, targetCol, targetRow)
			}
		})
	}
}

func TestRaycastHexBrickWallCorners(t *testing.T) {
	// Pointy-top brick wall (32x32, HexSideLength=32): row 0 unshifted, row 1 shifted right by 16.
	// Cell (1, 1) has TileOrigin = (48, 32), center = (64, 48), corners (48,32), (80,32), (80,64), (48,64).
	// Rays from (64, 48) -> (32, 16) exit top-left corner (48, 32) where edges 0, 4, 5 all tie.
	// Rays from (64, 48) -> (32, 80) exit bottom-left corner (48, 64) where edges 2, 3, 4 all tie.
	pointy := tilemap.New(4, 4, 32, 32)
	pointy.Orientation = tilemap.OrientationHexagonal
	pointy.StaggerAxis = tilemap.StaggerY
	pointy.StaggerIndex = tilemap.StaggerOdd
	pointy.HexSideLength = 32
	pointy.SetFlags(1, tilemap.TileSolid)
	pointy.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 4, 4, make([]uint32, 16))}
	// Place solid bricks diagonally beyond the 4 corners of empty cell (1, 1):
	// (1, 0) spans [32,64)x[0,32) (top-left of (1,1) meets its bottom edge at (48,32));
	// (2, 0) spans [64,96)x[0,32) (top-right of (1,1) meets its bottom edge at (80,32));
	// (1, 2) spans [32,64)x[64,96) (bottom-left of (1,1) meets its top edge at (48,64));
	// (2, 2) spans [64,96)x[64,96) (bottom-right of (1,1) meets its top edge at (80,64)).
	pointy.SetTile(0, 1, 0, 1)
	pointy.SetTile(0, 2, 0, 1)
	pointy.SetTile(0, 1, 2, 1)
	pointy.SetTile(0, 2, 2, 1)

	for _, tc := range []struct {
		name     string
		from, to core.Point
		wantCol  int
		wantRow  int
		wantPt   core.Point
		wantNorm core.Point
		wantT    float32
	}{
		{"pointy top-left corner repro", core.Point{X: 64, Y: 48}, core.Point{X: 32, Y: 16},
			1, 0, core.Point{X: 48, Y: 32}, core.Point{X: 0, Y: 1}, 0.5},
		{"pointy bottom-left corner repro", core.Point{X: 64, Y: 48}, core.Point{X: 32, Y: 80},
			1, 2, core.Point{X: 48, Y: 64}, core.Point{X: 0, Y: -1}, 0.5},
		{"pointy top-right corner", core.Point{X: 64, Y: 48}, core.Point{X: 96, Y: 16},
			2, 0, core.Point{X: 80, Y: 32}, core.Point{X: 0, Y: 1}, 0.5},
		{"pointy bottom-right corner", core.Point{X: 64, Y: 48}, core.Point{X: 96, Y: 80},
			2, 2, core.Point{X: 80, Y: 64}, core.Point{X: 0, Y: -1}, 0.5},
	} {
		hit, ok := pointy.Raycast(tc.from, tc.to, tilemap.TileSolid)
		if !ok || hit.Col != tc.wantCol || hit.Row != tc.wantRow ||
			!nearPt(hit.Point, tc.wantPt, 1e-3) || !nearPt(hit.Normal, tc.wantNorm, 1e-3) ||
			!(math.Abs(float64(hit.T-tc.wantT)) <= 1e-4) {
			t.Fatalf("%s: got (%+v, %v), want (%d,%d) pt=%+v norm=%+v T=%g",
				tc.name, hit, ok, tc.wantCol, tc.wantRow, tc.wantPt, tc.wantNorm, tc.wantT)
		}
	}

	// Flat-top brick wall (32x32, HexSideLength=32): col 1 shifted down by 16.
	// Cell (1, 1) has TileOrigin = (32, 48), center = (48, 64), corners (32,48), (64,48), (64,80), (32,80).
	flat := tilemap.New(4, 4, 32, 32)
	flat.Orientation = tilemap.OrientationHexagonal
	flat.StaggerAxis = tilemap.StaggerX
	flat.StaggerIndex = tilemap.StaggerOdd
	flat.HexSideLength = 32
	flat.SetFlags(1, tilemap.TileSolid)
	flat.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 4, 4, make([]uint32, 16))}
	// (0, 1) spans [0,32)x[32,64); (0, 2) spans [0,32)x[64,96);
	// (2, 1) spans [64,96)x[32,64); (2, 2) spans [64,96)x[64,96).
	flat.SetTile(0, 0, 1, 1)
	flat.SetTile(0, 0, 2, 1)
	flat.SetTile(0, 2, 1, 1)
	flat.SetTile(0, 2, 2, 1)

	for _, tc := range []struct {
		name     string
		from, to core.Point
		wantCol  int
		wantRow  int
		wantPt   core.Point
		wantNorm core.Point
		wantT    float32
	}{
		{"flat top-left corner", core.Point{X: 48, Y: 64}, core.Point{X: 16, Y: 32},
			0, 1, core.Point{X: 32, Y: 48}, core.Point{X: 1, Y: 0}, 0.5},
		{"flat bottom-left corner", core.Point{X: 48, Y: 64}, core.Point{X: 16, Y: 96},
			0, 2, core.Point{X: 32, Y: 80}, core.Point{X: 1, Y: 0}, 0.5},
		{"flat top-right corner", core.Point{X: 48, Y: 64}, core.Point{X: 80, Y: 32},
			2, 1, core.Point{X: 64, Y: 48}, core.Point{X: -1, Y: 0}, 0.5},
		{"flat bottom-right corner", core.Point{X: 48, Y: 64}, core.Point{X: 80, Y: 96},
			2, 2, core.Point{X: 64, Y: 80}, core.Point{X: -1, Y: 0}, 0.5},
	} {
		hit, ok := flat.Raycast(tc.from, tc.to, tilemap.TileSolid)
		if !ok || hit.Col != tc.wantCol || hit.Row != tc.wantRow ||
			!nearPt(hit.Point, tc.wantPt, 1e-3) || !nearPt(hit.Normal, tc.wantNorm, 1e-3) ||
			!(math.Abs(float64(hit.T-tc.wantT)) <= 1e-4) {
			t.Fatalf("%s: got (%+v, %v), want (%d,%d) pt=%+v norm=%+v T=%g",
				tc.name, hit, ok, tc.wantCol, tc.wantRow, tc.wantPt, tc.wantNorm, tc.wantT)
		}
	}
}

func TestRaycastDiamondExitFaceOutwardMiss(t *testing.T) {
	// 1x1 isometric and staggered maps with non-power-of-two tile size 70x35 so (45, 30) evaluates to
	// a0 = 10/70 + 30/35 = 1 - 1.11e-16 (within eps inside the exit face a=1) while moving outward (da > 0).
	for _, orient := range []tilemap.Orientation{tilemap.OrientationIsometric, tilemap.OrientationStaggered} {
		m := tilemap.New(1, 1, 70, 35)
		m.Orientation = orient
		m.SetFlags(1, tilemap.TileSolid)
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 1, 1, []uint32{1})}

		// Exiting bottom-right face a=1 (a0 = 1 - 1.11e-16, da > 0) must MISS.
		if hit, ok := m.Raycast(core.Point{X: 45, Y: 30}, core.Point{X: 80, Y: 40}, tilemap.TileSolid); ok {
			t.Fatalf("orient=%d exit a=1 outward spuriously hit %+v", orient, hit)
		}
		// Exiting bottom-left face b=1: (25, 30) gives b0 = 30/35 - (-10)/70 = 1 - 1.11e-16, moving down-left (db > 0) must MISS.
		if hit, ok := m.Raycast(core.Point{X: 25, Y: 30}, core.Point{X: 0, Y: 40}, tilemap.TileSolid); ok {
			t.Fatalf("orient=%d exit b=1 outward spuriously hit %+v", orient, hit)
		}
		// Exiting top-left face a=0: (25, 5) gives a0 = -10/70 + 5/35 = 0, moving up-left (da < 0) must MISS.
		if hit, ok := m.Raycast(core.Point{X: 25, Y: 5}, core.Point{X: 0, Y: -5}, tilemap.TileSolid); ok {
			t.Fatalf("orient=%d exit a=0 outward spuriously hit %+v", orient, hit)
		}
		// Exiting top-right face b=0: (45, 5) gives b0 = 5/35 - 10/70 = 0, moving up-right (db < 0) must MISS.
		if hit, ok := m.Raycast(core.Point{X: 45, Y: 5}, core.Point{X: 80, Y: -5}, tilemap.TileSolid); ok {
			t.Fatalf("orient=%d exit b=0 outward spuriously hit %+v", orient, hit)
		}
		// Moving INWARD from (45, 30) into (0, 0) must HIT at T=0 with bottom-right outward normal.
		if hit, ok := m.Raycast(core.Point{X: 45, Y: 30}, core.Point{X: 35, Y: 17.5}, tilemap.TileSolid); !ok || hit.Col != 0 || hit.Row != 0 || hit.T != 0 || !(hit.Normal.X > 0) || !(hit.Normal.Y > 0) {
			t.Fatalf("orient=%d inward from exit face = (%+v, %v), want T=0 hit with (+,+) normal", orient, hit, ok)
		}
	}
}

func TestRaycastHexOversizedSideLength(t *testing.T) {
	// Oversized HexSideLength > TileHeight (pointy) / TileWidth (flat) creates empty gaps between rows/columns.
	oversizedCases := []projectionCase{
		{"hex_pointy_odd_oversized", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36, 56},
		{"hex_pointy_even_oversized", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerEven, 32, 36, 60},
		{"hex_flat_odd_oversized", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerOdd, 36, 32, 56},
		{"hex_flat_even_oversized", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 36, 32, 60},
	}
	angles := []float64{0.05, 0.37, 0.79, 1.21, 1.57, 2.09, 2.61, 3.14, 3.71, 4.33, 5.01, 5.82}

	for _, pc := range oversizedCases {
		for _, chunked := range []bool{false, true} {
			name := pc.name
			if chunked {
				name += "/chunked"
			}
			t.Run(name, func(t *testing.T) {
				m, minC, minR, maxC, maxR := makeProjectedTestMap(pc, chunked, core.Point{X: -30, Y: 15})
				wb := m.WorldBounds()

				// 1. Explicit gap tests: ray starting in gap between row minR and minR+1 (or col minC and minC+1).
				o0 := m.TileOrigin(minC, minR)
				o1 := m.TileOrigin(minC, minR+1)
				if pc.staggerAxis == tilemap.StaggerX {
					o1 = m.TileOrigin(minC+1, minR)
					// Horizontal gap sits at x in (o0.X + tw, o1.X).
					gapX := (o0.X + core.Points(pc.tw) + o1.X) / 2
					// Vertical ray strictly inside the gap must MISS.
					if hit, ok := m.Raycast(core.Point{X: gapX, Y: wb.Origin.Y - 20}, core.Point{X: gapX, Y: wb.Origin.Y + wb.Size.Height + 20}, tilemap.TileSolid); ok {
						t.Fatalf("vertical ray in flat-top gap unexpectedly hit %+v", hit)
					}
					// Ray starting inside gap and stopping inside gap must MISS.
					if hit, ok := m.Raycast(core.Point{X: gapX, Y: o0.Y + 4}, core.Point{X: gapX + 1, Y: o0.Y + 8}, tilemap.TileSolid); ok {
						t.Fatalf("short ray inside flat-top gap unexpectedly hit %+v", hit)
					}
				} else {
					// Vertical gap sits at y in (o0.Y + th, o1.Y).
					gapY := (o0.Y + core.Points(pc.th) + o1.Y) / 2
					// Horizontal ray strictly inside the gap must MISS.
					if hit, ok := m.Raycast(core.Point{X: wb.Origin.X - 20, Y: gapY}, core.Point{X: wb.Origin.X + wb.Size.Width + 20, Y: gapY}, tilemap.TileSolid); ok {
						t.Fatalf("horizontal ray in pointy-top gap unexpectedly hit %+v", hit)
					}
					// Ray starting inside gap and stopping inside gap must MISS.
					if hit, ok := m.Raycast(core.Point{X: o0.X + 4, Y: gapY}, core.Point{X: o0.X + 8, Y: gapY + 1}, tilemap.TileSolid); ok {
						t.Fatalf("short ray inside pointy-top gap unexpectedly hit %+v", hit)
					}
				}

				// 2. Full brute-force polygon oracle sweep (including rays starting inside gaps and inside solid tiles).
				cx := float64(wb.Origin.X) + float64(wb.Size.Width)/2 + 1.3
				cy := float64(wb.Origin.Y) + float64(wb.Size.Height)/2 - 0.9
				radius := math.Hypot(float64(wb.Size.Width), float64(wb.Size.Height)) * 0.65
				for ai, ang := range angles {
					dx := math.Cos(ang) * radius
					dy := math.Sin(ang) * radius
					pairs := [][2]core.Point{
						{{X: core.Points(cx - dx), Y: core.Points(cy - dy)}, {X: core.Points(cx + dx), Y: core.Points(cy + dy)}},
						{{X: core.Points(cx), Y: core.Points(cy)}, {X: core.Points(cx + dx), Y: core.Points(cy + dy)}},
					}
					for pi, rp := range pairs {
						got, gotOK := m.Raycast(rp[0], rp[1], tilemap.TileSolid)
						bestOK := false
						bestT := math.Inf(1)
						bestCol, bestRow := 0, 0
						var bestNorm [2]float64
						for r := minR; r <= maxR; r++ {
							for c := minC; c <= maxC; c++ {
								if m.FlagsAt(c, r)&tilemap.TileSolid == 0 {
									continue
								}
								th, norm, ok := raycastConvexPolyOracle(rp[0], rp[1], cellPolygonWorld(m, c, r))
								if ok && (!bestOK || th < bestT) {
									bestOK = true
									bestT = th
									bestCol, bestRow = c, r
									bestNorm = norm
								}
							}
						}
						if gotOK != bestOK {
							t.Fatalf("ang %d pair %d (%+v -> %+v): gotOK=%v (%+v), wantOK=%v (cell (%d,%d) T=%g)",
								ai, pi, rp[0], rp[1], gotOK, got, bestOK, bestCol, bestRow, bestT)
						}
						if !gotOK {
							continue
						}
						if got.Col != bestCol || got.Row != bestRow || !(math.Abs(float64(got.T)-bestT) <= 1e-3) {
							t.Fatalf("ang %d pair %d: got (%d,%d) T=%g, want (%d,%d) T=%g",
								ai, pi, got.Col, got.Row, got.T, bestCol, bestRow, bestT)
						}
						wantNorm := core.Point{X: core.Points(bestNorm[0]), Y: core.Points(bestNorm[1])}
						if !nearPt(got.Normal, wantNorm, 1e-2) {
							t.Fatalf("ang %d pair %d: normal=%+v, want %+v", ai, pi, got.Normal, wantNorm)
						}
					}
				}
			})
		}
	}
}

func TestRaycastHexSharedEdgeIntoSolidVertex(t *testing.T) {
	// Pointy-top hex (32x36, HexSideLength=18, StaggerOdd):
	// Row 1 is shifted right by 16 -> (0, 1) and (1, 1) are empty and share the vertical edge x=48, y in [36, 54].
	// Below that shared edge at (48, 54) sits the TOP VERTEX V0 of solid hex (1, 2) (origin (32, 54), center (48, 72)).
	// A downward ray along x=48 from (48, 38) to (48, 70) must hit (1, 2) at (48, 54) with exact vertex normal (0, -1).
	hexP := tilemap.New(3, 3, 32, 36)
	hexP.Orientation = tilemap.OrientationHexagonal
	hexP.StaggerAxis = tilemap.StaggerY
	hexP.StaggerIndex = tilemap.StaggerOdd
	hexP.HexSideLength = 18
	hexP.SetFlags(1, tilemap.TileSolid)
	hexP.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	hexP.SetTile(0, 1, 2, 1)

	if hit, ok := hexP.Raycast(core.Point{X: 48, Y: 38}, core.Point{X: 48, Y: 70}, tilemap.TileSolid); !ok ||
		hit.Col != 1 || hit.Row != 2 || !nearPt(hit.Point, core.Point{X: 48, Y: 54}, 1e-3) ||
		!nearPt(hit.Normal, core.Point{X: 0, Y: -1}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("pointy shared-edge into vertex = (%+v, %v), want (1,2) pt=(48,54) norm=(0,-1) T=0.5", hit, ok)
	}

	// Flat-top hex (36x32, HexSideLength=18, StaggerOdd):
	// Col 1 is shifted down by 16 -> (1, 0) and (1, 1) are empty and share horizontal edge y=48, x in [36, 54].
	// To the right at (54, 48) sits the LEFT VERTEX V5 of solid hex (2, 1) (origin (54, 32), center (72, 48)).
	hexF := tilemap.New(3, 3, 36, 32)
	hexF.Orientation = tilemap.OrientationHexagonal
	hexF.StaggerAxis = tilemap.StaggerX
	hexF.StaggerIndex = tilemap.StaggerOdd
	hexF.HexSideLength = 18
	hexF.SetFlags(1, tilemap.TileSolid)
	hexF.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, make([]uint32, 9))}
	hexF.SetTile(0, 2, 1, 1)

	if hit, ok := hexF.Raycast(core.Point{X: 38, Y: 48}, core.Point{X: 70, Y: 48}, tilemap.TileSolid); !ok ||
		hit.Col != 2 || hit.Row != 1 || !nearPt(hit.Point, core.Point{X: 54, Y: 48}, 1e-3) ||
		!nearPt(hit.Normal, core.Point{X: -1, Y: 0}, 1e-3) || !(math.Abs(float64(hit.T-0.5)) <= 1e-4) {
		t.Fatalf("flat shared-edge into vertex = (%+v, %v), want (2,1) pt=(54,48) norm=(-1,0) T=0.5", hit, ok)
	}
}

func TestRaycastHexTinySideLength(t *testing.T) {
	// Degenerate tiny HexSideLength (1e-12) pinches vertical/horizontal hex edges to zero length,
	// exercising >=3-edge vertex tie resolution via clipRay against neighbors.
	for _, axis := range []tilemap.StaggerAxis{tilemap.StaggerY, tilemap.StaggerX} {
		m := tilemap.New(4, 4, 32, 32)
		m.Orientation = tilemap.OrientationHexagonal
		m.StaggerAxis = axis
		m.StaggerIndex = tilemap.StaggerOdd
		m.HexSideLength = 1e-12
		m.SetFlags(1, tilemap.TileSolid)
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 4, 4, make([]uint32, 16))}
		m.SetTile(0, 2, 1, 1)
		m.SetTile(0, 1, 2, 1)

		c0 := m.TileToWorld(0, 1)
		cTarget := m.TileToWorld(2, 1)
		hit, ok := m.Raycast(c0, cTarget, tilemap.TileSolid)
		if !ok || hit.Col != 2 || hit.Row != 1 {
			t.Fatalf("tiny hex axis=%d horizontal ray = (%+v, %v), want hit at (2,1)", axis, hit, ok)
		}
		cTop := m.TileToWorld(1, 0)
		cBot := m.TileToWorld(1, 2)
		hit2, ok2 := m.Raycast(cTop, cBot, tilemap.TileSolid)
		if !ok2 || hit2.Col != 1 || hit2.Row != 2 {
			t.Fatalf("tiny hex axis=%d vertical ray = (%+v, %v), want hit at (1,2)", axis, hit2, ok2)
		}
	}
}

func TestQueriesNonFiniteAndDegenerateInputs(t *testing.T) {
	nan := core.Points(float32(math.NaN()))
	posInf := core.Points(float32(math.Inf(1)))
	negInf := core.Points(float32(math.Inf(-1)))

	orientations := []tilemap.Orientation{
		tilemap.OrientationOrthogonal,
		tilemap.OrientationIsometric,
		tilemap.OrientationStaggered,
		tilemap.OrientationHexagonal,
	}
	for _, orient := range orientations {
		m := tilemap.New(3, 3, 32, 32)
		m.Orientation = orient
		m.SetFlags(1, tilemap.TileSolid)
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", 3, 3, []uint32{1, 1, 1, 1, 1, 1, 1, 1, 1})}

		badRects := []core.Bounds{
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 0, Height: 10}},
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 10, Height: 0}},
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: -5, Height: 10}},
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: 10, Height: -5}},
			{Origin: core.Point{X: nan, Y: 10}, Size: core.Size{Width: 10, Height: 10}},
			{Origin: core.Point{X: 10, Y: posInf}, Size: core.Size{Width: 10, Height: 10}},
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: nan, Height: 10}},
			{Origin: core.Point{X: 10, Y: 10}, Size: core.Size{Width: posInf, Height: 10}},
		}
		for i, r := range badRects {
			if hits := m.TilesInRect(r, 0); len(hits) != 0 {
				t.Fatalf("orient=%d badRect[%d]=%+v returned %+v, want nil", orient, i, r, hits)
			}
		}

		badRays := [][2]core.Point{
			{{X: nan, Y: 16}, {X: 48, Y: 16}},
			{{X: 16, Y: 16}, {X: 48, Y: nan}},
			{{X: posInf, Y: 16}, {X: 48, Y: 16}},
			{{X: 16, Y: 16}, {X: negInf, Y: 16}},
		}
		for i, rp := range badRays {
			if hit, ok := m.Raycast(rp[0], rp[1], 0); ok {
				t.Fatalf("orient=%d badRay[%d]=%+v returned hit %+v, want miss", orient, i, rp, hit)
			}
		}
	}
}

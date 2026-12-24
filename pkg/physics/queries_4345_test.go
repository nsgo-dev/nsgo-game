package physics_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo/core"
)

func TestShapeCastAllShapesAndChainGhostVertices(t *testing.T) {
	// 1. Capsule swept against rotated Polygon (45-degree diamond at x=80, y=0, size 20x20 -> leftmost x = 80 - 10*sqrt(2)).
	// Vertical capsule centered at x=0, r=5 -> rightmost x=5. Travel = (80 - 10*sqrt(2)) - 5 = 75 - 10*sqrt(2).
	capMoving := physics.CapsuleShape(physics.Capsule{X1: 0, Y1: -10, X2: 0, Y2: 10, R: 5})
	diamond := physics.PolygonShape(physics.NewBoxPolygon(80, 0, 20, 20, float32(math.Pi/4)))
	wantFrac := float32((75.0 - 10.0*math.Sqrt2) / 100.0)
	h, ok := physics.ShapeCastShape(capMoving, 100, 0, diamond)
	if !ok {
		t.Fatal("capsule vs rotated polygon missed")
	}
	if !nearF32(h.Fraction, wantFrac, 1e-4) {
		t.Fatalf("capsule vs rotated polygon frac = %v, want %v", h.Fraction, wantFrac)
	}
	nLen := float32(math.Hypot(float64(h.NormalX), float64(h.NormalY)))
	if !nearF32(nLen, 1, 1e-4) || !(h.NormalX < -0.9) {
		t.Fatalf("capsule vs rotated polygon normal = (%v,%v) len=%v", h.NormalX, h.NormalY, nLen)
	}
	if !nearF32(float32(h.Point.X), float32(80-10*math.Sqrt2), 1e-3) {
		t.Fatalf("capsule vs rotated polygon point = %+v", h.Point)
	}

	// 2. Capsule swept against Capsule: x=0 r=5 moving right by 50 toward x=30 r=5 -> stops at x=20 -> frac=0.4.
	capTarget := physics.CapsuleShape(physics.Capsule{X1: 30, Y1: -10, X2: 30, Y2: 10, R: 5})
	h, ok = physics.ShapeCastShape(capMoving, 50, 0, capTarget)
	if !ok || !nearF32(h.Fraction, 0.4, 1e-4) || !nearF32(h.NormalX, -1, 1e-4) || !nearF32(h.NormalY, 0, 1e-4) {
		t.Fatalf("capsule vs capsule = (%+v, %v), want frac=0.4 normal=(-1,0)", h, ok)
	}

	// 3. Polygon swept against Segment: box-polygon [-10..10]x[-10..10] moving right by 100 into vertical segment at x=50 -> travel 40 -> frac=0.4.
	polyMoving := physics.PolygonShape(physics.NewBoxPolygon(0, 0, 20, 20, 0))
	segTarget := physics.SegmentShape(physics.Segment{X1: 50, Y1: -30, X2: 50, Y2: 30})
	h, ok = physics.ShapeCastShape(polyMoving, 100, 0, segTarget)
	if !ok || !nearF32(h.Fraction, 0.4, 1e-4) || !nearF32(h.NormalX, -1, 1e-4) || !nearF32(float32(h.Point.X), 50, 1e-3) {
		t.Fatalf("polygon vs segment = (%+v, %v), want frac=0.4 normal=(-1,0) x=50", h, ok)
	}

	// 4. Rounded Polygon swept against rotated Polygon (45-deg diamond leftmost vertex at x = 80 - 10*sqrt(2), y = 0;
	// triangle right edge runs from (0, -10) to (10, 10), so at y=0 its core point is (5, 0) with outward normal (2/sqrt(5), -1/sqrt(5)),
	// and horizontally its rightmost x at y=0 is 5 + 2*sqrt(5)/2? Exact travel hits the angled face at (80-10*sqrt(2), 0)).
	triPts := []core.Point{{X: -10, Y: 10}, {X: 10, Y: 10}, {X: 0, Y: -10}}
	tri, valid := physics.NewPolygon(triPts, 2)
	if !valid {
		t.Fatal("NewPolygon failed")
	}
	h, ok = physics.ShapeCastShape(physics.PolygonShape(tri), 100, 0, diamond)
	if !ok || !(h.Fraction > 0.5) || !(h.Fraction < 0.7) {
		t.Fatalf("rounded polygon vs diamond = (%+v, %v), want hit in (0.5, 0.7)", h, ok)
	}
	nLen = float32(math.Hypot(float64(h.NormalX), float64(h.NormalY)))
	if !nearF32(nLen, 1, 1e-4) || !(h.NormalX < -0.7) || !nearF32(float32(h.Point.X), float32(80-10*math.Sqrt2), 1.5) {
		t.Fatalf("rounded polygon vs diamond normal/point = (%v,%v) len=%v pt=%+v", h.NormalX, h.NormalY, nLen, h.Point)
	}

	// 5. Sweeping Segment and Chain against solid shapes (symmetric reverse sweep).
	segMoving := physics.SegmentShape(physics.Segment{X1: 0, Y1: -20, X2: 0, Y2: 20})
	boxTarget := physics.BoxShape(physics.Box{X: 40, Y: -10, W: 20, H: 20})
	h, ok = physics.ShapeCastShape(segMoving, 100, 0, boxTarget)
	if !ok || !nearF32(h.Fraction, 0.4, 1e-4) || !nearF32(h.NormalX, -1, 1e-4) || !nearF32(float32(h.Point.X), 40, 1e-3) {
		t.Fatalf("segment vs box = (%+v, %v), want frac=0.4 normal=(-1,0) x=40", h, ok)
	}

	chainMoving := physics.ChainShape([]core.Point{{X: 0, Y: -20}, {X: 0, Y: 0}, {X: 0, Y: 20}}, false)
	h, ok = physics.ShapeCastShape(chainMoving, 100, 0, physics.CircleShape(physics.Circle{X: 50, Y: 0, R: 10}))
	if !ok || !nearF32(h.Fraction, 0.4, 1e-4) || !nearF32(h.NormalX, -1, 1e-4) || !nearF32(float32(h.Point.X), 40, 1e-3) {
		t.Fatalf("chain vs circle = (%+v, %v), want frac=0.4 normal=(-1,0) x=40", h, ok)
	}

	// Segment vs Segment / Chain misses cleanly (no area on either side).
	if h, ok := physics.ShapeCastShape(segMoving, 100, 0, segTarget); ok {
		t.Fatalf("segment vs segment unexpectedly hit: %+v", h)
	}
	if h, ok := physics.ShapeCastShape(chainMoving, 100, 0, segTarget); ok {
		t.Fatalf("chain vs segment unexpectedly hit: %+v", h)
	}

	// 6. Chain ghost-vertex filtering: flat horizontal chain floor with internal vertices at x=50 and x=100,
	// plus a vertical wall at x=150.
	chainFloor := physics.ChainShape([]core.Point{
		{X: 0, Y: 100},
		{X: 50, Y: 100},
		{X: 100, Y: 100},
		{X: 150, Y: 100},
		{X: 150, Y: 40},
	}, false)

	// Capsule gliding flush on top of y=100 (bottom = 95 + 5 = 100) rightward by 200 must NOT snag at x=50 or x=100,
	// and must hit the wall at x=150 (capsule right starts at 15 -> travel 135 -> frac = 135/200 = 0.675).
	glideCap := physics.CapsuleShape(physics.Capsule{X1: 10, Y1: 75, X2: 10, Y2: 95, R: 5})
	h, ok = physics.ShapeCastShape(glideCap, 200, 0, chainFloor)
	if !ok || !nearF32(h.Fraction, 0.675, 1e-3) || !nearF32(h.NormalX, -1, 1e-3) || !nearF32(h.NormalY, 0, 1e-3) {
		t.Fatalf("capsule gliding over chain vertices = (%+v, %v), want wall hit at frac=0.675 normal=(-1,0)", h, ok)
	}

	// Polygon gliding flush on top of y=100 rightward by 200 must also reach the wall at x=150 without snagging.
	glidePoly := physics.PolygonShape(physics.NewBoxPolygon(10, 90, 20, 20, 0)) // right=20, bottom=100 -> travel 130 -> frac=0.65
	h, ok = physics.ShapeCastShape(glidePoly, 200, 0, chainFloor)
	if !ok || !nearF32(h.Fraction, 0.65, 1e-3) || !nearF32(h.NormalX, -1, 1e-3) {
		t.Fatalf("polygon gliding over chain vertices = (%+v, %v), want wall hit at frac=0.65 normal=(-1,0)", h, ok)
	}

	// Sweeping down onto an interior chain vertex hits with upward floor normal (0, -1).
	aboveVertex := physics.CapsuleShape(physics.Capsule{X1: 50, Y1: 50, X2: 50, Y2: 70, R: 5}) // bottom=75 -> travel 25 / 50 = 0.5
	h, ok = physics.ShapeCastShape(aboveVertex, 0, 50, chainFloor)
	if !ok || !nearF32(h.Fraction, 0.5, 1e-3) || !nearF32(h.NormalX, 0, 1e-3) || !nearF32(h.NormalY, -1, 1e-3) {
		t.Fatalf("capsule falling on interior chain vertex = (%+v, %v), want frac=0.5 normal=(0,-1)", h, ok)
	}

	// 7. RigidWorld ShapeCast against rotated Polygon, Capsule, Segment, Chain, and Compound rigid bodies.
	rw := &physics.RigidWorld{}
	rotPoly := physics.NewStaticRigidBody(physics.PolygonShape(physics.NewBoxPolygon(80, 0, 20, 20, 0)))
	rotPoly.Angle = float32(math.Pi / 4)
	rotPoly.Layer = physics.LayerBit(0)

	rotCap := physics.NewStaticRigidBody(physics.CapsuleShape(physics.Capsule{X1: 120, Y1: -15, X2: 120, Y2: 15, R: 6}))
	rotCap.Angle = float32(math.Pi / 6)
	rotCap.Layer = physics.LayerBit(1)

	rotSeg := physics.NewStaticRigidBody(physics.SegmentShape(physics.Segment{X1: 160, Y1: -20, X2: 160, Y2: 20}))
	rotSeg.Layer = physics.LayerBit(2)

	rotChain := physics.NewStaticRigidBody(physics.ChainShape([]core.Point{
		{X: 180, Y: -30},
		{X: 180, Y: 0},
		{X: 180, Y: 30},
	}, false))
	rotChain.Layer = physics.LayerBit(3)

	rotComp := physics.NewStaticRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: -10, Y: -10, W: 20, H: 20}), OffsetX: 190},
	))
	rotComp.Layer = physics.LayerBit(4)

	rw.AddBody(rotPoly, rotCap, rotSeg, rotChain, rotComp)

	h, ok = rw.ShapeCast(capMoving, 200, 0, physics.LayerBit(0))
	if !ok || h.RigidBody != rotPoly || !nearF32(h.Fraction, float32((75.0-10.0*math.Sqrt2)/200.0), 1e-3) {
		t.Fatalf("RigidWorld rotated polygon = (%+v, %v), want rotPoly", h, ok)
	}
	h, ok = rw.ShapeCast(capMoving, 200, 0, physics.LayerBit(1))
	// rotCap is centered at (120,0) rotated 30 deg with half-len 15, r=6; capMoving rightmost x=5.
	// Contact happens well before x=120 with leftward normal pointing from rotCap toward capMoving.
	if !ok || h.RigidBody != rotCap || !(h.Fraction > 0.4) || !(h.Fraction < 0.65) || !(h.NormalX < -0.7) || !(float32(h.Point.X) > 95) || !(float32(h.Point.X) < 120) {
		t.Fatalf("RigidWorld rotated capsule = (%+v, %v), want rotCap with valid frac/point/normal", h, ok)
	}
	h, ok = rw.ShapeCast(capMoving, 200, 0, physics.LayerBit(2))
	if !ok || h.RigidBody != rotSeg || !nearF32(h.Fraction, float32(155.0/200.0), 1e-3) {
		t.Fatalf("RigidWorld segment = (%+v, %v), want rotSeg at frac=0.775", h, ok)
	}
	h, ok = rw.ShapeCast(capMoving, 200, 0, physics.LayerBit(3))
	if !ok || h.RigidBody != rotChain || !nearF32(h.Fraction, float32(175.0/200.0), 1e-3) || !nearF32(h.NormalX, -1, 1e-3) {
		t.Fatalf("RigidWorld chain = (%+v, %v), want rotChain at frac=0.875 normal=(-1,0)", h, ok)
	}
	h, ok = rw.ShapeCast(capMoving, 200, 0, physics.LayerBit(4))
	if !ok || h.RigidBody != rotComp || !nearF32(h.Fraction, float32(175.0/200.0), 1e-3) || !nearF32(h.NormalX, -1, 1e-3) {
		t.Fatalf("RigidWorld compound = (%+v, %v), want rotComp at frac=0.875 normal=(-1,0)", h, ok)
	}

	// 8. Zero displacement & NaN/Inf/degenerate shapes.
	if h, ok := physics.ShapeCastShape(capMoving, 0, 0, capTarget); ok {
		t.Fatalf("separated zero-displacement hit: %+v", h)
	}
	overlapCap := physics.CapsuleShape(physics.Capsule{X1: 28, Y1: -10, X2: 28, Y2: 10, R: 5})
	if h, ok := physics.ShapeCastShape(overlapCap, 0, 0, capTarget); !ok || h.Fraction != 0 {
		t.Fatalf("overlapping zero-displacement = (%+v, %v), want Fraction=0", h, ok)
	}
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	badShapes := []physics.Shape{
		physics.CapsuleShape(physics.Capsule{X1: nan, Y1: 0, X2: 10, Y2: 0, R: 5}),
		physics.CapsuleShape(physics.Capsule{X1: 0, Y1: 0, X2: 10, Y2: 0, R: -1}),
		physics.SegmentShape(physics.Segment{X1: 5, Y1: 5, X2: 5, Y2: 5}),
		physics.SegmentShape(physics.Segment{X1: inf, Y1: 0, X2: 10, Y2: 0}),
		physics.ChainShape([]core.Point{{X: 0, Y: 0}}, false),
		physics.ChainShape([]core.Point{{X: core.Points(nan), Y: 0}, {X: 10, Y: 0}}, false),
		physics.PolygonShape(physics.Polygon{Count: 3, Vertices: [physics.MaxPolygonVertices]core.Point{{X: core.Points(nan)}, {X: 10}, {X: 10, Y: 10}}}),
	}
	for i, bs := range badShapes {
		if h, ok := physics.ShapeCastShape(bs, 50, 0, boxTarget); ok {
			t.Fatalf("badShapes[%d] unexpectedly hit: %+v", i, h)
		}
		if h, ok := physics.ShapeCastShape(capMoving, 50, 0, bs); ok {
			t.Fatalf("badShapes[%d] as target unexpectedly hit: %+v", i, h)
		}
	}
	if _, ok := physics.ShapeCastShape(capMoving, inf, 0, boxTarget); ok {
		t.Fatal("Inf displacement should miss")
	}
}

func TestQueriesTileLayersWorldAndRigidWorld(t *testing.T) {
	const (
		layerTerrain  = physics.LayerMask(1 << 0)
		layerHazard   = physics.LayerMask(1 << 1)
		layerPlatform = physics.LayerMask(1 << 2)
		layerCellOnly = physics.LayerMask(1 << 3)
	)

	// Base Tiles: solid wall at col 8 (x=128..144).
	baseTiles := physics.NewGrid(12, 8, 16, 16)
	baseTiles.FillRect(8, 0, 1, 8, physics.TileSolid)

	// Layer 1: hazard solid wall at col 4 (x=64..80) on layerHazard.
	hazardGrid := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(12, 8, 16, 16),
		layer: layerHazard,
		mask:  physics.LayerAll,
	}
	hazardGrid.FillRect(4, 0, 1, 8, physics.TileSolid)

	// Layer 2: one-way platform row 4 (y=64..80) on layerPlatform, plus cell-level override at (2, 2) on layerCellOnly.
	// Deliberately omit layerCellOnly from the grid-level layer so TileGridCellLayers override outside the grid's layer is verified!
	platGrid := &layeredSurfaceGrid{
		Grid:       physics.NewGrid(12, 8, 16, 16),
		layer:      layerPlatform,
		mask:       physics.LayerAll,
		cellLayers: map[[2]int][2]physics.LayerMask{},
	}
	platGrid.FillRect(0, 4, 6, 1, physics.TileOneWay)
	for col := range 6 {
		platGrid.cellLayers[[2]int{col, 4}] = [2]physics.LayerMask{layerPlatform, physics.LayerAll}
	}
	platGrid.Set(2, 2, physics.TileSolid)
	platGrid.cellLayers[[2]int{2, 2}] = [2]physics.LayerMask{layerCellOnly, physics.LayerAll}

	w := &physics.World{
		Tiles:      baseTiles,
		TileLayers: []physics.TileGrid{hazardGrid, platGrid},
	}
	rw := &physics.RigidWorld{
		Tiles:      baseTiles,
		TileLayers: []physics.TileGrid{hazardGrid, platGrid},
	}

	// 1. QueryOverlap: probe over col 4 row 0 (hazard) hits on layerHazard, misses hazard on layerTerrain.
	hazardProbe := physics.BoxShape(physics.Box{X: 66, Y: 2, W: 10, H: 10})
	if hits := w.QueryOverlapLayer(hazardProbe, physics.QueryTiles, layerHazard); len(hits) != 1 || !hits[0].Tile || hits[0].Col != 4 {
		t.Fatalf("World.QueryOverlapLayer(layerHazard) = %+v, want col 4", hits)
	}
	if hits := w.QueryOverlapLayer(hazardProbe, physics.QueryTiles, layerTerrain); len(hits) != 0 {
		t.Fatalf("World.QueryOverlapLayer(layerTerrain) = %+v, want empty", hits)
	}
	if hits := rw.QueryOverlap(hazardProbe, physics.QueryTiles, layerHazard); len(hits) != 1 || !hits[0].Tile || hits[0].Col != 4 {
		t.Fatalf("RigidWorld.QueryOverlap(layerHazard) = %+v, want col 4", hits)
	}
	if hits := rw.QueryOverlap(hazardProbe, physics.QueryTiles, layerTerrain); len(hits) != 0 {
		t.Fatalf("RigidWorld.QueryOverlap(layerTerrain) = %+v, want empty", hits)
	}

	// Cell-level layer filter at (2, 2): hits on layerCellOnly, skipped on layerPlatform.
	cellProbe := physics.BoxShape(physics.Box{X: 34, Y: 34, W: 8, H: 8})
	if hits := rw.QueryOverlap(cellProbe, physics.QueryTiles, layerCellOnly); len(hits) != 1 || hits[0].Col != 2 || hits[0].Row != 2 {
		t.Fatalf("RigidWorld.QueryOverlap(cellOnly) = %+v, want (2,2)", hits)
	}
	if hits := rw.QueryOverlap(cellProbe, physics.QueryTiles, layerPlatform); len(hits) != 0 {
		t.Fatalf("RigidWorld.QueryOverlap(layerPlatform) should skip cellOnly tile, got %+v", hits)
	}

	// 2. Raycast & RaycastFirst across Tiles and TileLayers on both World and RigidWorld.
	from, to := core.Point{X: 8, Y: 20}, core.Point{X: 160, Y: 20}
	// With layerHazard: hits hazard col 4 at x=64 before baseTiles col 8 at x=128.
	rh, ok := rw.RaycastFirst(from, to, physics.QueryTiles, layerHazard)
	if !ok || !rh.Tile || rh.Col != 4 {
		t.Fatalf("RigidWorld.RaycastFirst(layerHazard) = (%+v, %v), want col 4", rh, ok)
	}
	rhAll := rw.Raycast(from, to, physics.QueryTiles, layerHazard)
	if len(rhAll) != 2 || rhAll[0].Col != 4 || rhAll[1].Col != 8 {
		t.Fatalf("RigidWorld.Raycast(layerHazard) = %+v, want cols [4, 8]", rhAll)
	}
	// World.Raycast / RaycastFirst / RaycastWith against TileLayers.
	if wh, ok := w.RaycastFirstLayer(from, to, physics.QueryTiles, layerHazard); !ok || !wh.Tile || wh.Col != 4 {
		t.Fatalf("World.RaycastFirstLayer(layerHazard) = (%+v, %v), want col 4", wh, ok)
	}
	if whAll := w.RaycastLayer(from, to, physics.QueryTiles, layerHazard); len(whAll) != 2 || whAll[0].Col != 4 || whAll[1].Col != 8 {
		t.Fatalf("World.RaycastLayer(layerHazard) = %+v, want cols [4, 8]", whAll)
	}
	if wh, ok := w.RaycastFirstWith(core.Point{X: 16, Y: 40}, core.Point{X: 16, Y: 90}, physics.RaycastOptions{QueryMask: physics.QueryOneWay, LayerMask: layerPlatform}); !ok || !wh.Tile || wh.Row != 4 || wh.TileFlags != physics.TileOneWay {
		t.Fatalf("World downward one-way TileLayers = (%+v, %v), want row 4", wh, ok)
	}
	if wh, ok := w.RaycastFirstWith(core.Point{X: 16, Y: 90}, core.Point{X: 16, Y: 40}, physics.RaycastOptions{QueryMask: physics.QueryOneWay, LayerMask: layerPlatform}); ok {
		t.Fatalf("World upward one-way TileLayers unexpectedly hit: %+v", wh)
	}
	// With layerTerrain: skips hazard col 4, hits baseTiles col 8.
	rh, ok = rw.RaycastFirst(from, to, physics.QueryTiles, layerTerrain)
	if !ok || !rh.Tile || rh.Col != 8 {
		t.Fatalf("RigidWorld.RaycastFirst(layerTerrain) = (%+v, %v), want col 8", rh, ok)
	}

	// Base w.Tiles with explicit TileLayer filters consistently across World and RigidWorld queries.
	wLayered := &physics.World{Tiles: baseTiles, TileLayer: layerTerrain}
	rwLayered := &physics.RigidWorld{Tiles: baseTiles, TileLayer: layerTerrain}
	if _, ok := wLayered.RaycastFirstLayer(from, to, physics.QueryTiles, layerHazard); ok {
		t.Fatal("World.Tiles with TileLayer=layerTerrain should be skipped by layerHazard raycast")
	}
	if _, ok := wLayered.ShapeCastLayer(physics.BoxShape(physics.Box{X: 8, Y: 16, W: 12, H: 12}), 160, 0, physics.QueryTiles, layerHazard); ok {
		t.Fatal("World.Tiles with TileLayer=layerTerrain should be skipped by layerHazard shapecast")
	}
	if hits := wLayered.QueryOverlapLayer(physics.BoxShape(physics.Box{X: 130, Y: 4, W: 8, H: 8}), physics.QueryTiles, layerHazard); len(hits) != 0 {
		t.Fatalf("World.Tiles with TileLayer=layerTerrain should be skipped by layerHazard overlap, got %+v", hits)
	}
	if _, ok := rwLayered.RaycastFirst(from, to, physics.QueryTiles, layerHazard); ok {
		t.Fatal("RigidWorld.Tiles with TileLayer=layerTerrain should be skipped by layerHazard raycast")
	}
	if _, ok := rwLayered.ShapeCast(physics.BoxShape(physics.Box{X: 8, Y: 16, W: 12, H: 12}), 160, 0, layerHazard); ok {
		t.Fatal("RigidWorld.Tiles with TileLayer=layerTerrain should be skipped by layerHazard shapecast")
	}
	if hits := rwLayered.QueryOverlap(physics.BoxShape(physics.Box{X: 130, Y: 4, W: 8, H: 8}), physics.QueryTiles, layerHazard); len(hits) != 0 {
		t.Fatalf("RigidWorld.Tiles with TileLayer=layerTerrain should be skipped by layerHazard overlap, got %+v", hits)
	}

	// One-way tile in TileLayers: downward ray hits, upward ray misses!
	if h, ok := rw.RaycastFirst(core.Point{X: 16, Y: 40}, core.Point{X: 16, Y: 90}, physics.QueryOneWay, layerPlatform); !ok || !h.Tile || h.Row != 4 || h.TileFlags != physics.TileOneWay {
		t.Fatalf("RigidWorld downward one-way TileLayers = (%+v, %v), want row 4", h, ok)
	}
	if h, ok := rw.RaycastFirst(core.Point{X: 16, Y: 90}, core.Point{X: 16, Y: 40}, physics.QueryOneWay, layerPlatform); ok {
		t.Fatalf("RigidWorld upward one-way TileLayers unexpectedly hit: %+v", h)
	}

	// 3. ShapeCast & ShapeCastAll on both World and RigidWorld against TileLayers.
	castBox := physics.BoxShape(physics.Box{X: 8, Y: 16, W: 12, H: 12})
	if h, ok := w.ShapeCastLayer(castBox, 160, 0, physics.QueryTiles, layerHazard); !ok || !h.Tile || h.Col != 4 {
		t.Fatalf("World.ShapeCastLayer(layerHazard) = (%+v, %v), want col 4", h, ok)
	}
	if h, ok := w.ShapeCastLayer(castBox, 160, 0, physics.QueryTiles, layerTerrain); !ok || !h.Tile || h.Col != 8 {
		t.Fatalf("World.ShapeCastLayer(layerTerrain) = (%+v, %v), want col 8", h, ok)
	}
	if hits := w.ShapeCastAllLayer(castBox, 160, 0, physics.QueryTiles, layerHazard); len(hits) != 2 || hits[0].Col != 4 || hits[1].Col != 8 {
		t.Fatalf("World.ShapeCastAllLayer(layerHazard) = %+v, want cols [4, 8]", hits)
	}

	if h, ok := rw.ShapeCastWith(castBox, 160, 0, physics.ShapeCastOptions{QueryMask: physics.QueryTiles, LayerMask: layerHazard}); !ok || !h.Tile || h.Col != 4 {
		t.Fatalf("RigidWorld.ShapeCastWith(layerHazard) = (%+v, %v), want col 4", h, ok)
	}
	if h, ok := rw.ShapeCastWith(castBox, 160, 0, physics.ShapeCastOptions{QueryMask: physics.QueryTiles, LayerMask: layerTerrain}); !ok || !h.Tile || h.Col != 8 {
		t.Fatalf("RigidWorld.ShapeCastWith(layerTerrain) = (%+v, %v), want col 8", h, ok)
	}
	if hits := rw.ShapeCastAllWith(castBox, 160, 0, physics.ShapeCastOptions{QueryMask: physics.QueryTiles, LayerMask: layerHazard}); len(hits) != 2 || hits[0].Col != 4 || hits[1].Col != 8 {
		t.Fatalf("RigidWorld.ShapeCastAllWith(layerHazard) = %+v, want cols [4, 8]", hits)
	}

	// One-way TileLayers in ShapeCast: falling from above hits, rising from below misses.
	dropBox := physics.BoxShape(physics.Box{X: 8, Y: 40, W: 12, H: 12})
	if h, ok := rw.ShapeCastWith(dropBox, 0, 40, physics.ShapeCastOptions{QueryMask: physics.QueryOneWay, LayerMask: layerPlatform}); !ok || !h.Tile || h.Row != 4 || h.NormalY != -1 {
		t.Fatalf("RigidWorld.ShapeCastWith downward one-way TileLayers = (%+v, %v), want row 4", h, ok)
	}
	riseBox := physics.BoxShape(physics.Box{X: 8, Y: 88, W: 12, H: 12})
	if h, ok := rw.ShapeCastWith(riseBox, 0, -40, physics.ShapeCastOptions{QueryMask: physics.QueryOneWay, LayerMask: layerPlatform}); ok {
		t.Fatalf("RigidWorld.ShapeCastWith upward one-way TileLayers unexpectedly hit: %+v", h)
	}
}

func TestQueryOptionsHitFromInsideAndExclusions(t *testing.T) {
	// 1. HitFromInside on all solid shape kinds (Box, Circle, sharp Polygon, rounded Polygon, Capsule, Compound) and Tiles.
	w := &physics.World{}
	bBox := physics.NewBoxBody(0, 0, 20, 20)
	bBox.Tag = "box"
	bWall := physics.NewBoxBody(60, 0, 20, 20)
	bWall.Tag = "wall"
	w.Add(bBox, bWall)

	origin := core.Point{X: 10, Y: 10}
	target := core.Point{X: 100, Y: 10}

	// Existing RaycastFirst preserves HitFromInside: true (hits bBox at T=0).
	if h, ok := w.RaycastFirst(origin, target, physics.QueryBodies); !ok || h.Body != bBox || h.T != 0 {
		t.Fatalf("RaycastFirst = (%+v, %v), want bBox at T=0", h, ok)
	}
	// RaycastFirstWith default (HitFromInside: false) skips bBox and hits bWall at x=60 (T = 50/90).
	h, ok := w.RaycastFirstWith(origin, target, physics.RaycastOptions{QueryMask: physics.QueryBodies})
	if !ok || h.Body != bWall || !nearF32(h.T, float32(50.0/90.0), 1e-4) || h.NormalX != -1 {
		t.Fatalf("RaycastFirstWith(HitFromInside=false) = (%+v, %v), want bWall", h, ok)
	}
	// RaycastFirstWith(HitFromInside: true) hits bBox at T=0.
	if h, ok := w.RaycastFirstWith(origin, target, physics.RaycastOptions{QueryMask: physics.QueryBodies, HitFromInside: true}); !ok || h.Body != bBox || h.T != 0 {
		t.Fatalf("RaycastFirstWith(HitFromInside=true) = (%+v, %v), want bBox at T=0", h, ok)
	}

	// Test every shape kind via RaycastShapeWith.
	sharpPoly := physics.PolygonShape(physics.NewBoxPolygon(10, 10, 20, 20, 0))
	roundedPoly, _ := physics.NewPolygon([]core.Point{{X: 2, Y: 2}, {X: 18, Y: 2}, {X: 18, Y: 18}, {X: 2, Y: 18}}, 2)
	shapes := []struct {
		name  string
		shape physics.Shape
	}{
		{"box", physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})},
		{"circle", physics.CircleShape(physics.Circle{X: 10, Y: 10, R: 12})},
		{"sharpPolygon", sharpPoly},
		{"roundedPolygon", physics.PolygonShape(roundedPoly)},
		{"capsule", physics.CapsuleShape(physics.Capsule{X1: 10, Y1: 4, X2: 10, Y2: 16, R: 6})},
		{"compound", physics.CompoundShape(physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 10, Y: 10, R: 12})})},
	}
	for _, tc := range shapes {
		if h, ok := physics.RaycastShapeWith(origin, target, tc.shape, physics.RaycastOptions{HitFromInside: false}); ok {
			t.Fatalf("%s: HitFromInside=false unexpectedly hit: %+v", tc.name, h)
		}
		if h, ok := physics.RaycastShapeWith(origin, target, tc.shape, physics.RaycastOptions{HitFromInside: true}); !ok || h.T != 0 {
			t.Fatalf("%s: HitFromInside=true = (%+v, %v), want T=0", tc.name, h, ok)
		}
		// Zero-length ray inside shape.
		if h, ok := physics.RaycastShapeWith(origin, origin, tc.shape, physics.RaycastOptions{HitFromInside: false}); ok {
			t.Fatalf("%s: zero-length HitFromInside=false hit: %+v", tc.name, h)
		}
	}

	// Contiguous solid tiles: cols 0 and 1 are solid, col 2 is air, col 3 is solid.
	// Ray from inside col 0 (x=8) to x=80 with HitFromInside=false must pass through cols 0 & 1 and hit col 3 at x=48!
	grid := physics.NewGrid(6, 2, 16, 16)
	grid.Set(0, 0, physics.TileSolid)
	grid.Set(1, 0, physics.TileSolid)
	grid.Set(3, 0, physics.TileSolid)
	tw := &physics.World{Tiles: grid}
	th, ok := tw.RaycastFirstWith(core.Point{X: 8, Y: 8}, core.Point{X: 80, Y: 8}, physics.RaycastOptions{QueryMask: physics.QueryTiles, HitFromInside: false})
	if !ok || !th.Tile || th.Col != 3 || th.NormalX != -1 || !nearF32(float32(th.Point.X), 48, 1e-3) {
		t.Fatalf("tiles HitFromInside=false = (%+v, %v), want col 3 at x=48", th, ok)
	}
	if th, ok := tw.RaycastFirstWith(core.Point{X: 8, Y: 8}, core.Point{X: 80, Y: 8}, physics.RaycastOptions{QueryMask: physics.QueryTiles, HitFromInside: true}); !ok || !th.Tile || th.Col != 0 || th.T != 0 {
		t.Fatalf("tiles HitFromInside=true = (%+v, %v), want col 0 at T=0", th, ok)
	}

	// 2. Multi-body exclusions across World and RigidWorld queries (RaycastWith, QueryOverlapWith, QueryPointWith, ShapeCastWith).
	b1 := physics.NewBoxBody(20, 0, 10, 10)
	b2 := physics.NewBoxBody(40, 0, 10, 10)
	b3 := physics.NewBoxBody(60, 0, 10, 10)
	wEx := &physics.World{}
	wEx.Add(b1, b2, b3)

	if h, ok := wEx.RaycastFirstWith(core.Point{X: 0, Y: 5}, core.Point{X: 100, Y: 5}, physics.RaycastOptions{
		ExcludeBodies: []*physics.Body{b1, b2},
	}); !ok || h.Body != b3 {
		t.Fatalf("World.RaycastFirstWith ExcludeBodies = (%+v, %v), want b3", h, ok)
	}
	if hits := wEx.QueryOverlapWith(physics.BoxShape(physics.Box{X: 0, Y: 0, W: 80, H: 10}), physics.QueryOptions{
		ExcludeBodies: []*physics.Body{b1, b3},
	}); len(hits) != 1 || hits[0].Body != b2 {
		t.Fatalf("World.QueryOverlapWith ExcludeBodies = %+v, want [b2]", hits)
	}
	if pts := wEx.QueryPointWith(25, 5, physics.QueryOptions{ExcludeBodies: []*physics.Body{b1}}); len(pts) != 0 {
		t.Fatalf("World.QueryPointWith ExcludeBodies = %+v, want empty", pts)
	}
	if h, ok := wEx.ShapeCastWith(physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10}), 100, 0, physics.ShapeCastOptions{
		ExcludeBodies: []*physics.Body{b1, b2},
	}); !ok || h.Body != b3 {
		t.Fatalf("World.ShapeCastWith ExcludeBodies = (%+v, %v), want b3", h, ok)
	}
	// IgnoreInitialOverlap on ShapeCastOptions skips b1 when starting inside b1, hitting b2 instead.
	if h, ok := wEx.ShapeCastWith(b1.Shape, 100, 0, physics.ShapeCastOptions{
		IgnoreInitialOverlap: true,
	}); !ok || h.Body != b2 || !nearF32(h.Fraction, 0.1, 1e-4) {
		t.Fatalf("World.ShapeCastWith IgnoreInitialOverlap = (%+v, %v), want b2 at frac=0.1", h, ok)
	}

	// RigidWorld exclusions & HitFromInside.
	rw := &physics.RigidWorld{}
	rb1 := physics.NewStaticRigidBox(25, 5, 10, 10)
	rb2 := physics.NewStaticRigidBox(45, 5, 10, 10)
	rb3 := physics.NewStaticRigidBox(65, 5, 10, 10)
	rw.AddBody(rb1, rb2, rb3)

	if h, ok := rw.RaycastFirstWith(core.Point{X: 25, Y: 5}, core.Point{X: 100, Y: 5}, physics.RaycastOptions{
		HitFromInside: false,
	}); !ok || h.RigidBody != rb2 {
		t.Fatalf("RigidWorld.RaycastFirstWith HitFromInside=false = (%+v, %v), want rb2", h, ok)
	}
	if h, ok := rw.RaycastFirstWith(core.Point{X: 0, Y: 5}, core.Point{X: 100, Y: 5}, physics.RaycastOptions{
		ExcludeRigidBodies: []*physics.RigidBody{rb1, rb2},
	}); !ok || h.RigidBody != rb3 {
		t.Fatalf("RigidWorld.RaycastFirstWith ExcludeRigidBodies = (%+v, %v), want rb3", h, ok)
	}
	if hits := rw.QueryOverlapWith(physics.BoxShape(physics.Box{X: 0, Y: 0, W: 80, H: 10}), physics.QueryOptions{
		ExcludeRigidBodies: []*physics.RigidBody{rb1, rb3},
	}); len(hits) != 1 || hits[0].RigidBody != rb2 {
		t.Fatalf("RigidWorld.QueryOverlapWith ExcludeRigidBodies = %+v, want [rb2]", hits)
	}
	if pts := rw.QueryPointWith(25, 5, physics.QueryOptions{ExcludeRigidBodies: []*physics.RigidBody{rb1}}); len(pts) != 0 {
		t.Fatalf("RigidWorld.QueryPointWith ExcludeRigidBodies = %+v, want empty", pts)
	}
	if h, ok := rw.ShapeCastWith(physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10}), 100, 0, physics.ShapeCastOptions{
		ExcludeRigidBodies: []*physics.RigidBody{rb1, rb2},
	}); !ok || h.RigidBody != rb3 {
		t.Fatalf("RigidWorld.ShapeCastWith ExcludeRigidBodies = (%+v, %v), want rb3", h, ok)
	}
}

func TestWorldTestMotionAndMoveAndCollide(t *testing.T) {
	// Setup world with a wall body, one-way platform body, static rigid body, Tiles, and TileLayers.
	tileLayer := &layeredSurfaceGrid{
		Grid:  physics.NewGrid(12, 8, 16, 16),
		layer: physics.LayerBit(1),
		mask:  physics.LayerAll,
	}
	tileLayer.Set(6, 1, physics.TileSolid) // x=[96,112], y=[16,32]

	rw := &physics.RigidWorld{}
	staticWall := physics.NewStaticRigidBox(140, 24, 16, 40)
	rw.AddBody(staticWall)

	w := &physics.World{
		TileLayers: []physics.TileGrid{tileLayer},
		RigidWorld: rw,
	}

	wall := physics.NewBoxBody(60, 0, 16, 60)
	wall.Tag = "wall"
	oneWay := physics.NewBoxBody(0, 80, 50, 8)
	oneWay.OneWay = true
	w.Add(wall, oneWay)

	// 1. Diagonal sweep into vertical wall: TestMotion leaves body unmodified (including floor/wall flags);
	// MoveAndCollide stops at first contact WITHOUT sliding and leaves velocity and flags unchanged.
	mover := physics.NewBoxBody(10, 10, 10, 10)
	mover.VX = 99
	mover.VY = 77
	mover.Grounded = true
	mover.OnCeiling = true
	mover.OnLeftWall = true
	mover.OnRightWall = true
	w.Add(mover)
	origShape := mover.Shape

	tmRes, tmHit := w.TestMotion(mover, 80, 40)
	if mover.Shape != origShape || mover.VX != 99 || mover.VY != 77 ||
		!mover.Grounded || !mover.OnCeiling || !mover.OnLeftWall || !mover.OnRightWall {
		t.Fatalf("TestMotion mutated body: shape=%+v vel=(%v,%v) flags=(%v,%v,%v,%v)",
			mover.Shape, mover.VX, mover.VY, mover.Grounded, mover.OnCeiling, mover.OnLeftWall, mover.OnRightWall)
	}
	if !tmHit || !tmRes.Hit || tmRes.Body != wall {
		t.Fatalf("TestMotion = (%+v, %v), want hit wall", tmRes, tmHit)
	}
	// Right edge starts at 20, wall left is 60 -> dx needed is 40 -> frac = 40/80 = 0.5 -> Travel=(40, 20), Remainder=(40, 20).
	if !nearF32(tmRes.UnsafeFraction, 0.5, 1e-4) || !nearF32(tmRes.SafeFraction, 0.5, 1e-4) {
		t.Fatalf("TestMotion fractions = (%v, %v), want (0.5, 0.5)", tmRes.SafeFraction, tmRes.UnsafeFraction)
	}
	if !nearF32(float32(tmRes.Travel.X), 40, 1e-3) || !nearF32(float32(tmRes.Travel.Y), 20, 1e-3) ||
		!nearF32(float32(tmRes.Remainder.X), 40, 1e-3) || !nearF32(float32(tmRes.Remainder.Y), 20, 1e-3) {
		t.Fatalf("TestMotion travel/rem = %+v / %+v, want (40,20)/(40,20)", tmRes.Travel, tmRes.Remainder)
	}
	if tmRes.NormalX != -1 || tmRes.NormalY != 0 {
		t.Fatalf("TestMotion normal = (%v,%v), want (-1,0)", tmRes.NormalX, tmRes.NormalY)
	}

	mcRes, mcHit := w.MoveAndCollide(mover, 80, 40)
	if mcHit != tmHit || mcRes != tmRes {
		t.Fatalf("MoveAndCollide (%+v, %v) != TestMotion (%+v, %v)", mcRes, mcHit, tmRes, tmHit)
	}
	// Body moved by (40, 20) to (50, 30) and did NOT slide down to y=50, velocity and flags untouched!
	if !nearF32(mover.Shape.Box.X, 50, 1e-3) || !nearF32(mover.Shape.Box.Y, 30, 1e-3) {
		t.Fatalf("MoveAndCollide final pos = (%v,%v), want (50,30)", mover.Shape.Box.X, mover.Shape.Box.Y)
	}
	if mover.VX != 99 || mover.VY != 77 ||
		!mover.Grounded || !mover.OnCeiling || !mover.OnLeftWall || !mover.OnRightWall {
		t.Fatalf("MoveAndCollide unexpectedly mutated velocity/flags: (%v,%v) (%v,%v,%v,%v)",
			mover.VX, mover.VY, mover.Grounded, mover.OnCeiling, mover.OnLeftWall, mover.OnRightWall)
	}

	// 2. SafeMargin stops short of wall by margin.
	marginMover := physics.NewBoxBody(10, 10, 10, 10)
	w.Add(marginMover)
	resM, hitM := w.TestMotion(marginMover, 80, 0, physics.MoveOptions{SafeMargin: 2})
	if !hitM || !nearF32(resM.UnsafeFraction, 0.5, 1e-4) || !nearF32(float32(resM.Travel.X), 38, 1e-3) || !nearF32(float32(resM.Remainder.X), 42, 1e-3) {
		t.Fatalf("SafeMargin TestMotion = (%+v, %v), want unsafe=0.5 travel.X=38 rem.X=42", resM, hitM)
	}
	resMC, hitMC := w.MoveAndCollide(marginMover, 80, 0, physics.MoveOptions{SafeMargin: 2})
	if hitMC != hitM || resMC != resM || !nearF32(marginMover.Shape.Box.Right(), 58, 1e-3) {
		t.Fatalf("SafeMargin MoveAndCollide = (%+v, %v) right=%v", resMC, hitMC, marginMover.Shape.Box.Right())
	}

	// 3. Recovery from initial overlap + RecoveryAsCollision (placed at Y=42 clear of other movers).
	stuck := physics.NewBoxBody(55, 42, 10, 10) // overlaps wall [60..76]x[0..60] by 5 px on the left
	w.Add(stuck)
	recRes, recHit := w.TestMotion(stuck, -10, 0)
	if recHit || !recRes.Recovered || !nearF32(float32(recRes.Recovery.X), -5, 1e-3) || !nearF32(float32(recRes.Travel.X), -10, 1e-3) {
		t.Fatalf("recovery away from wall = (%+v, %v), want recovered=-5 travel=-10 no hit", recRes, recHit)
	}
	recAsCol, recAsColHit := w.TestMotion(stuck, -10, 0, physics.MoveOptions{RecoveryAsCollision: true})
	if !recAsColHit || !recAsCol.Recovered || recAsCol.Body != wall || !nearF32(recAsCol.Depth, 5, 1e-3) {
		t.Fatalf("RecoveryAsCollision = (%+v, %v), want wall hit depth=5", recAsCol, recAsColHit)
	}

	// Wedged between marginMover [48..58] and wall [60..76] (gap is 2 px < mover width 10 px): recovery cannot free it.
	wedged := physics.NewBoxBody(55, 10, 10, 10)
	if wRes, wHit := w.TestMotion(wedged, 10, 0); !wHit || wRes.SafeFraction != 0 || !(wRes.Depth > 0) {
		t.Fatalf("wedged TestMotion = (%+v, %v), want Hit=true SafeFraction=0 Depth>0", wRes, wHit)
	}

	// 4. IgnoreCollision lets mover pass through wall and hit TileLayers cell (6, 1) at x=96!
	ghost := physics.NewBoxBody(10, 18, 10, 10)
	ghost.Mask = physics.LayerAll
	w.Add(ghost)
	w.IgnoreCollision(ghost, wall)
	w.IgnoreCollision(ghost, mover)
	w.IgnoreCollision(ghost, marginMover)
	w.IgnoreCollision(ghost, stuck)
	tileRes, tileHit := w.TestMotion(ghost, 120, 0)
	if !tileHit || !tileRes.Tile || tileRes.Col != 6 || tileRes.Row != 1 || !nearF32(float32(tileRes.Travel.X), 76, 1e-3) {
		t.Fatalf("TestMotion TileLayers hit = (%+v, %v), want tile (6,1) travel.X=76", tileRes, tileHit)
	}

	// 4b. Static RigidBody hit via w.RigidWorld (staticWall at x=[132..148], y=[4..44]).
	rigidProbe := physics.NewBoxBody(114, 18, 10, 10) // right edge 124 -> travel 8 to x=132
	if rbRes, rbHit := w.TestMotion(rigidProbe, 40, 0); !rbHit || rbRes.RigidBody != staticWall || !nearF32(float32(rbRes.Travel.X), 8, 1e-3) || rbRes.NormalX != -1 {
		t.Fatalf("TestMotion static RigidBody hit = (%+v, %v), want staticWall travel.X=8 normal=(-1,0)", rbRes, rbHit)
	}

	// 5. OneWay body: falling from above hits; rising from below passes through; grazing overlap reports Depth > 0.
	jumper := physics.NewBoxBody(10, 60, 10, 10) // bottom=70, above oneWay top=80
	if owRes, owHit := w.TestMotion(jumper, 0, 30); !owHit || owRes.Body != oneWay || !nearF32(float32(owRes.Travel.Y), 10, 1e-3) {
		t.Fatalf("TestMotion downward one-way = (%+v, %v), want oneWay travel.Y=10", owRes, owHit)
	}
	// Grazing one-way top by 0.0005 px (< slideOneWayEps=1e-3) recovers upward and reports Depth > 0.
	graze := physics.NewBoxBody(10, 70.0005, 10, 10)
	if gzRes, gzHit := w.TestMotion(graze, 0, 10); !gzHit || gzRes.Body != oneWay || !gzRes.Recovered || !(gzRes.Depth > 0) {
		t.Fatalf("TestMotion grazing one-way = (%+v, %v), want Hit=true Recovered=true Depth>0", gzRes, gzHit)
	}
	below := physics.NewBoxBody(10, 95, 10, 10)
	if owRes, owHit := w.TestMotion(below, 0, -30); owHit {
		t.Fatalf("TestMotion upward through one-way unexpectedly hit: %+v", owRes)
	}

	// 6. Compound mover with a sensor child ignores the sensor child and collides with its solid child only.
	compMover := &physics.Body{
		Shape: physics.CompoundShape(
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 10, Y: 10, W: 10, H: 10})},
			physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 40, Y: 10, W: 10, H: 10}), Sensor: true},
		),
	}
	w2 := &physics.World{}
	w2.Add(wall, compMover)
	cRes, cHit := w2.TestMotion(compMover, 80, 0)
	if !cHit || cRes.Body != wall || !nearF32(float32(cRes.Travel.X), 40, 1e-3) {
		t.Fatalf("compound TestMotion = (%+v, %v), want travel.X=40 (sensor child ignored)", cRes, cHit)
	}

	// 7. Invalid inputs (NaN, +/-Inf, negative SafeMargin) never panic or mutate body.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	beforePos := mover.Shape
	if _, ok := w.MoveAndCollide(mover, nan, 0); ok || mover.Shape != beforePos {
		t.Fatal("MoveAndCollide should reject NaN displacement without mutating body")
	}
	if _, ok := w.MoveAndCollide(mover, inf, 0); ok || mover.Shape != beforePos {
		t.Fatal("MoveAndCollide should reject +Inf displacement without mutating body")
	}
	if _, ok := w.TestMotion(mover, 10, 0, physics.MoveOptions{SafeMargin: -1}); ok {
		t.Fatal("TestMotion should reject negative SafeMargin")
	}
	if _, ok := w.TestMotion(mover, 10, 0, physics.MoveOptions{SafeMargin: nan}); ok {
		t.Fatal("TestMotion should reject NaN SafeMargin")
	}
	if _, ok := w.TestMotion(mover, 10, 0, physics.MoveOptions{SafeMargin: inf}); ok {
		t.Fatal("TestMotion should reject +Inf SafeMargin")
	}

	// 8. Zero displacement (0, 0): separated vs overlapping.
	freeBox := physics.NewBoxBody(0, 0, 10, 10)
	if zRes, zHit := w.TestMotion(freeBox, 0, 0); zHit || zRes.Recovered || zRes.SafeFraction != 1 || zRes.UnsafeFraction != 1 {
		t.Fatalf("zero-displacement separated = (%+v, %v), want no hit, fracs=1", zRes, zHit)
	}
	// stuck is at (55, 42), overlapping wall [60..76] by 5 px.
	if zRes, zHit := w.TestMotion(stuck, 0, 0); zHit || !zRes.Recovered || !nearF32(float32(zRes.Recovery.X), -5, 1e-3) {
		t.Fatalf("zero-displacement overlapping (RecoveryAsCollision=false) = (%+v, %v)", zRes, zHit)
	}
	if zRes, zHit := w.TestMotion(stuck, 0, 0, physics.MoveOptions{RecoveryAsCollision: true}); !zHit || !zRes.Recovered || zRes.Body != wall || !nearF32(zRes.Depth, 5, 1e-3) {
		t.Fatalf("zero-displacement overlapping (RecoveryAsCollision=true) = (%+v, %v)", zRes, zHit)
	}
}

func TestWorldTriggerToTriggerAreaOverlapAndSnapshot(t *testing.T) {
	const (
		layerHitbox  = physics.LayerMask(1 << 0)
		layerHurtbox = physics.LayerMask(1 << 1)
		layerOther   = physics.LayerMask(1 << 2)
	)

	var cbLog []string
	hitbox := &physics.Trigger{
		ID:             1,
		Tag:            "hitbox",
		Shape:          physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20}),
		Layer:          layerHitbox,
		Mask:           layerHurtbox,
		OnTriggerEnter: func(o *physics.Trigger) { cbLog = append(cbLog, "hitbox:enter:"+o.Tag) },
		OnTriggerStay:  func(o *physics.Trigger) { cbLog = append(cbLog, "hitbox:stay:"+o.Tag) },
		OnTriggerExit:  func(o *physics.Trigger) { cbLog = append(cbLog, "hitbox:exit:"+o.Tag) },
	}
	hurtbox := &physics.Trigger{
		ID:             2,
		Tag:            "hurtbox",
		Shape:          physics.BoxShape(physics.Box{X: 50, Y: 0, W: 20, H: 20}),
		Layer:          layerHurtbox,
		Mask:           layerHitbox,
		OnTriggerEnter: func(o *physics.Trigger) { cbLog = append(cbLog, "hurtbox:enter:"+o.Tag) },
		OnTriggerStay:  func(o *physics.Trigger) { cbLog = append(cbLog, "hurtbox:stay:"+o.Tag) },
		OnTriggerExit:  func(o *physics.Trigger) { cbLog = append(cbLog, "hurtbox:exit:"+o.Tag) },
	}
	ignored := &physics.Trigger{
		ID:    3,
		Tag:   "ignored",
		Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 100, H: 100}),
		Layer: layerOther,
		Mask:  layerOther,
	}

	w := &physics.World{}
	w.AddTrigger(hitbox, hurtbox, ignored)

	// Step 1: disjoint -> no events.
	w.StepTriggers()
	if len(w.TriggerAreaEvents()) != 0 || len(cbLog) != 0 {
		t.Fatalf("step 1 unexpected events: %+v %v", w.TriggerAreaEvents(), cbLog)
	}

	// Step 2: move hitbox to overlap hurtbox -> TriggerEnter (canonical order hitbox, hurtbox).
	hitbox.Shape = physics.BoxShape(physics.Box{X: 45, Y: 0, W: 20, H: 20})
	w.StepTriggers()
	ev := w.TriggerAreaEvents()
	if len(ev) != 1 || ev[0].Kind != physics.TriggerEnter || ev[0].TriggerA != hitbox || ev[0].TriggerB != hurtbox {
		t.Fatalf("step 2 events = %+v, want [enter(hitbox, hurtbox)]", ev)
	}
	if want := []string{"hitbox:enter:hurtbox", "hurtbox:enter:hitbox"}; !reflect.DeepEqual(cbLog, want) {
		t.Fatalf("step 2 cbLog = %v, want %v", cbLog, want)
	}

	// Save snapshot while overlapping!
	snap := w.Save()
	if snap.Version != physics.SnapshotVersion || len(snap.TriggerAreaActive) != 1 {
		t.Fatalf("snapshot = version %d active %+v, want version %d len 1", snap.Version, snap.TriggerAreaActive, physics.SnapshotVersion)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal WorldSnapshot: %v", err)
	}
	var decoded physics.WorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal WorldSnapshot: %v", err)
	}

	// Step 3: stay overlapping -> TriggerStay.
	cbLog = nil
	w.StepTriggers()
	ev = w.TriggerAreaEvents()
	if len(ev) != 1 || ev[0].Kind != physics.TriggerStay || ev[0].TriggerA != hitbox || ev[0].TriggerB != hurtbox {
		t.Fatalf("step 3 events = %+v, want [stay(hitbox, hurtbox)]", ev)
	}

	// Step 4: separate -> TriggerExit.
	cbLog = nil
	hitbox.Shape = physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})
	w.StepTriggers()
	ev = w.TriggerAreaEvents()
	if len(ev) != 1 || ev[0].Kind != physics.TriggerExit || ev[0].TriggerA != hitbox || ev[0].TriggerB != hurtbox {
		t.Fatalf("step 4 events = %+v, want [exit(hitbox, hurtbox)]", ev)
	}
	if want := []string{"hitbox:exit:hurtbox", "hurtbox:exit:hitbox"}; !reflect.DeepEqual(cbLog, want) {
		t.Fatalf("step 4 cbLog = %v, want %v", cbLog, want)
	}

	// Restore snapshot taken at step 2 -> in-place callbacks preserved, next step fires TriggerStay (NOT TriggerEnter)!
	if err := w.Restore(decoded); err != nil {
		t.Fatalf("World.Restore: %v", err)
	}
	cbLog = nil
	w.StepTriggers()
	ev = w.TriggerAreaEvents()
	if len(ev) != 1 || ev[0].Kind != physics.TriggerStay || ev[0].TriggerA != hitbox || ev[0].TriggerB != hurtbox {
		t.Fatalf("post-restore events = %+v, want [stay(hitbox, hurtbox)]", ev)
	}
	if want := []string{"hitbox:stay:hurtbox", "hurtbox:stay:hitbox"}; !reflect.DeepEqual(cbLog, want) {
		t.Fatalf("post-restore cbLog = %v, want %v", cbLog, want)
	}

	// Remove hitbox while overlapping -> hurtbox gets OnTriggerExit, hitbox does NOT, and TriggerAreaEvents reports TriggerExit.
	cbLog = nil
	w.RemoveTrigger(hitbox)
	w.StepTriggers()
	ev = w.TriggerAreaEvents()
	if len(ev) != 1 || ev[0].Kind != physics.TriggerExit || ev[0].TriggerA != hitbox || ev[0].TriggerB != hurtbox {
		t.Fatalf("post-remove events = %+v, want [exit(hitbox, hurtbox)]", ev)
	}
	if want := []string{"hurtbox:exit:hitbox"}; !reflect.DeepEqual(cbLog, want) {
		t.Fatalf("post-remove cbLog = %v, want %v", cbLog, want)
	}
}

func TestRigidWorldDetectSensorsAndSnapshotCompatibility(t *testing.T) {
	const dt = time.Second / 60

	// 1. Default DetectSensors=false: overlapping sensors emit no SensorEvents.
	rw := &physics.RigidWorld{}
	s1 := physics.NewStaticRigidBox(50, 50, 20, 20)
	s1.ID = 1
	s1.Sensor = true
	s2 := physics.NewStaticRigidBox(55, 50, 20, 20)
	s2.ID = 2
	s2.Sensor = true
	rw.AddBody(s1, s2)
	rw.Step(dt)
	if evs := rw.SensorEvents(); len(evs) != 0 {
		t.Fatalf("DetectSensors=false unexpectedly emitted %+v", evs)
	}

	// 2. Enable DetectSensors on s1 only -> single ContactBegin{Sensor: s1, Visitor: s2}.
	s1.DetectSensors = true
	rw.Step(dt)
	evs := rw.SensorEvents()
	if len(evs) != 1 || evs[0].Kind != physics.ContactBegin || evs[0].Sensor != s1 || evs[0].Visitor != s2 {
		t.Fatalf("s1.DetectSensors=true begin = %+v, want [begin(s1, s2)]", evs)
	}
	// Continuing overlap emits no duplicate begin.
	rw.Step(dt)
	if evs := rw.SensorEvents(); len(evs) != 0 {
		t.Fatalf("continuing overlap = %+v, want empty", evs)
	}

	// 3. Snapshot round-trip preserves DetectSensors and active sensing state bit-identically.
	snap := rw.Save()
	wantHash := rw.Checksum()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("marshal RigidWorldSnapshot: %v", err)
	}
	var decoded physics.RigidWorldSnapshot
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal RigidWorldSnapshot: %v", err)
	}
	rw2 := &physics.RigidWorld{}
	if err := rw2.Restore(decoded); err != nil {
		t.Fatalf("Restore v9 snapshot: %v", err)
	}
	if !rw2.Bodies[0].DetectSensors || rw2.Bodies[1].DetectSensors {
		t.Fatalf("restored DetectSensors = (%v, %v), want (true, false)", rw2.Bodies[0].DetectSensors, rw2.Bodies[1].DetectSensors)
	}
	if gotHash := rw2.Checksum(); gotHash != wantHash {
		t.Fatalf("restored checksum = %#016x, want %#016x", gotHash, wantHash)
	}
	// Separating in rw2 emits ContactEnd without re-emitting ContactBegin.
	rw2.Bodies[1].X = 200
	rw2.Step(dt)
	evs = rw2.SensorEvents()
	if len(evs) != 1 || evs[0].Kind != physics.ContactEnd || evs[0].Sensor != rw2.Bodies[0] || evs[0].Visitor != rw2.Bodies[1] {
		t.Fatalf("post-restore separation = %+v, want [end(s1, s2)]", evs)
	}

	// 4. Both DetectSensors=true -> deterministic pair order (s1, s2) and (s2, s1).
	s2.DetectSensors = true
	rw.Step(dt)
	evs = rw.SensorEvents()
	if len(evs) != 1 || evs[0].Kind != physics.ContactBegin || evs[0].Sensor != s2 || evs[0].Visitor != s1 {
		t.Fatalf("s2.DetectSensors=true begin = %+v, want [begin(s2, s1)]", evs)
	}
	// IgnoreCollision ends both overlaps.
	rw.IgnoreCollision(s1, s2)
	rw.Step(dt)
	evs = rw.SensorEvents()
	if len(evs) != 2 || evs[0].Kind != physics.ContactEnd || evs[1].Kind != physics.ContactEnd {
		t.Fatalf("IgnoreCollision end = %+v, want 2 ContactEnd events", evs)
	}
	// AllowCollision + ShouldCollide false still suppresses.
	rw.AllowCollision(s1, s2)
	rw.ShouldCollide = func(a, b *physics.RigidBody) bool { return false }
	rw.Step(dt)
	if evs := rw.SensorEvents(); len(evs) != 0 {
		t.Fatalf("ShouldCollide=false emitted %+v", evs)
	}
	rw.ShouldCollide = nil
	rw.Step(dt)
	evs = rw.SensorEvents()
	if len(evs) != 2 || evs[0].Sensor != s1 || evs[0].Visitor != s2 || evs[1].Sensor != s2 || evs[1].Visitor != s1 {
		t.Fatalf("both DetectSensors=true begin = %+v, want [(s1,s2), (s2,s1)]", evs)
	}

	// 5. Compound body with sensor child + DetectSensors=true detects pure sensor body.
	rwComp := &physics.RigidWorld{}
	comp := physics.NewStaticRigidBody(physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})},
		physics.CompoundChild{Shape: physics.CircleShape(physics.Circle{X: 30, Y: 10, R: 12}), Sensor: true},
	))
	comp.DetectSensors = true
	otherSensor := physics.NewStaticRigidCircle(32, 10, 6)
	otherSensor.Sensor = true
	rwComp.AddBody(comp, otherSensor)
	rwComp.Step(dt)
	evs = rwComp.SensorEvents()
	if len(evs) != 1 || evs[0].Kind != physics.ContactBegin || evs[0].Sensor != comp || evs[0].Visitor != otherSensor {
		t.Fatalf("compound DetectSensors = %+v, want [begin(comp, otherSensor)]", evs)
	}

	// 6. Backwards compatibility: v1 through v8 snapshots still restore cleanly with DetectSensors=false.
	for v := 1; v <= 8; v++ {
		oldSnap := physics.RigidWorldSnapshot{
			Version: v,
			Bodies: []physics.RigidBodySnapshot{{
				ID:     1,
				Shape:  physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10}),
				X:      5,
				Y:      5,
				Static: true,
				Sensor: true,
			}},
		}
		var dst physics.RigidWorld
		if err := dst.Restore(oldSnap); err != nil {
			t.Fatalf("Restore v%d RigidWorldSnapshot failed: %v", v, err)
		}
		if len(dst.Bodies) != 1 || dst.Bodies[0].DetectSensors {
			t.Fatalf("v%d restored body unexpected: %+v", v, dst.Bodies)
		}
	}
}

func TestShapeCastCompoundIgnoreInitialOverlapAndTileSeams(t *testing.T) {
	// 1. Compound target with child 0 initially overlapping mover and child 1 ahead:
	// IgnoreInitialOverlap: true must skip the entire compound target (NOT hit child 1).
	mover := physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10})
	compTarget := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 5, Y: 0, W: 10, H: 10}), Layer: physics.LayerBit(0)},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 40, Y: 0, W: 10, H: 10}), Layer: physics.LayerBit(1)},
	)

	// World.ShapeCastWith on compound World.Body.
	w := &physics.World{}
	compBody := &physics.Body{Shape: compTarget}
	w.Add(compBody)
	if h, ok := w.ShapeCastWith(mover, 80, 0, physics.ShapeCastOptions{IgnoreInitialOverlap: true}); ok {
		t.Fatalf("World.ShapeCastWith IgnoreInitialOverlap=true hit compound target: %+v", h)
	}
	// When the overlapping child is filtered out by LayerMask, the remaining child ahead IS hit!
	if h, ok := w.ShapeCastWith(mover, 80, 0, physics.ShapeCastOptions{
		LayerMask:            physics.LayerBit(1),
		IgnoreInitialOverlap: true,
	}); !ok || h.Body != compBody || !nearF32(h.Fraction, float32(30.0/80.0), 1e-4) {
		t.Fatalf("World.ShapeCastWith filtered compound = (%+v, %v), want child 1 at frac=0.375", h, ok)
	}

	// RigidWorld.ShapeCastWith on compound RigidBody.
	rw := &physics.RigidWorld{}
	rbComp := physics.NewStaticRigidBody(compTarget)
	rw.AddBody(rbComp)
	if h, ok := rw.ShapeCastWith(mover, 80, 0, physics.ShapeCastOptions{IgnoreInitialOverlap: true}); ok {
		t.Fatalf("RigidWorld.ShapeCastWith IgnoreInitialOverlap=true hit compound rigid body: %+v", h)
	}
	if h, ok := rw.ShapeCastWith(mover, 80, 0, physics.ShapeCastOptions{
		LayerMask:            physics.LayerBit(1),
		IgnoreInitialOverlap: true,
	}); !ok || h.RigidBody != rbComp || !nearF32(h.Fraction, float32(30.0/80.0), 1e-4) {
		t.Fatalf("RigidWorld.ShapeCastWith filtered compound = (%+v, %v), want child 1 at frac=0.375", h, ok)
	}

	// Compound mover vs compound target symmetry.
	compMover := physics.CompoundShape(
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10})},
		physics.CompoundChild{Shape: physics.BoxShape(physics.Box{X: 0, Y: 30, W: 10, H: 10})},
	)
	if h, ok := w.ShapeCastWith(compMover, 80, 0, physics.ShapeCastOptions{IgnoreInitialOverlap: true}); ok {
		t.Fatalf("compound mover vs compound target IgnoreInitialOverlap=true hit: %+v", h)
	}

	// 2. Tile interior seam occlusion at Fraction == 0 when IgnoreInitialOverlap == true:
	// Contiguous solid tiles (0, 0) and (1, 0) (16x16), with air at (2, 0) and a wall at (3, 0).
	// A box overlapping (0, 0) and flush against the interior seam x=16 of (1, 0) moving right with
	// IgnoreInitialOverlap: true must NOT snag on the occluded left face of (1, 0) at Fraction == 0.
	grid := physics.NewGrid(5, 2, 16, 16)
	grid.Set(0, 0, physics.TileSolid)
	grid.Set(1, 0, physics.TileSolid)
	grid.Set(3, 0, physics.TileSolid)
	wt := &physics.World{Tiles: grid}
	flushSeamBox := physics.BoxShape(physics.Box{X: 6, Y: 3, W: 10, H: 10}) // right edge flush at x=16, overlapping (0,0)
	h, ok := wt.ShapeCastWith(flushSeamBox, 60, 0, physics.ShapeCastOptions{
		QueryMask:            physics.QueryTiles,
		IgnoreInitialOverlap: true,
	})
	if !ok || !h.Tile || h.Col != 3 || !nearF32(h.Fraction, float32(32.0/60.0), 1e-4) {
		t.Fatalf("ShapeCastWith flush interior tile seam = (%+v, %v), want col 3 at frac=32/60", h, ok)
	}
	allHits := wt.ShapeCastAllWith(flushSeamBox, 60, 0, physics.ShapeCastOptions{
		QueryMask:            physics.QueryTiles,
		IgnoreInitialOverlap: true,
	})
	if len(allHits) != 1 || allHits[0].Col != 3 {
		t.Fatalf("ShapeCastAllWith flush interior tile seam = %+v, want only col 3", allHits)
	}
}

func TestRaycastHitFromInsideExactBoundariesAndTileSeams(t *testing.T) {
	// 1. Contiguous solid tiles (0,0) and (1,0), air at (2,0), solid at (3,0) (16x16).
	// Ray starting on the interior seam (16, 8) going right or left with HitFromInside=false must NOT report T==0.
	grid := physics.NewGrid(5, 2, 16, 16)
	grid.Set(0, 0, physics.TileSolid)
	grid.Set(1, 0, physics.TileSolid)
	grid.Set(3, 0, physics.TileSolid)
	wt := &physics.World{Tiles: grid}

	// Going right from interior seam (16, 8) -> skips (1, 0), crosses air (2, 0), hits (3, 0) at x=48.
	rh, ok := wt.RaycastFirstWith(core.Point{X: 16, Y: 8}, core.Point{X: 80, Y: 8}, physics.RaycastOptions{
		QueryMask:     physics.QueryTiles,
		HitFromInside: false,
	})
	if !ok || !rh.Tile || rh.Col != 3 || rh.NormalX != -1 || !nearF32(float32(rh.Point.X), 48, 1e-3) {
		t.Fatalf("interior seam ray right HitFromInside=false = (%+v, %v), want col 3 at x=48", rh, ok)
	}
	// Going left from interior seam (16, 8) -> skips (0, 0) and exits grid with no hit.
	if rh, ok := wt.RaycastFirstWith(core.Point{X: 16, Y: 8}, core.Point{X: -16, Y: 8}, physics.RaycastOptions{
		QueryMask:     physics.QueryTiles,
		HitFromInside: false,
	}); ok {
		t.Fatalf("interior seam ray left HitFromInside=false unexpectedly hit: %+v", rh)
	}
	// Starting on exact exterior boundary (48, 8) of tile (3, 0) moving inward -> skipped when HitFromInside=false.
	if rh, ok := wt.RaycastFirstWith(core.Point{X: 48, Y: 8}, core.Point{X: 80, Y: 8}, physics.RaycastOptions{
		QueryMask:     physics.QueryTiles,
		HitFromInside: false,
	}); ok {
		t.Fatalf("exterior tile boundary inward HitFromInside=false unexpectedly hit: %+v", rh)
	}

	// 2. Exact surface boundary on every solid shape kind (matching physics3d HitFromInside=false contract):
	// Each shape has its left surface passing through (-1, 0) and extends rightward to +1.
	roundedBox, ok := physics.NewPolygon([]core.Point{
		{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5},
	}, 0.5)
	if !ok {
		t.Fatal("NewPolygon failed")
	}
	cases := []struct {
		name  string
		shape physics.Shape
	}{
		{"box", physics.BoxShape(physics.Box{X: -1, Y: -1, W: 2, H: 2})},
		{"circle", physics.CircleShape(physics.Circle{X: 0, Y: 0, R: 1})},
		{"sharp_polygon", physics.PolygonShape(physics.NewBoxPolygon(0, 0, 2, 2, 0))},
		{"rounded_polygon", physics.PolygonShape(roundedBox)},
		{"capsule", physics.CapsuleShape(physics.Capsule{X1: 0, Y1: -1, X2: 0, Y2: 1, R: 1})},
	}
	start := core.Point{X: -1, Y: 0}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if h, ok := physics.RaycastShapeWith(start, core.Point{X: 3, Y: 0}, tc.shape, physics.RaycastOptions{HitFromInside: false}); ok {
				t.Fatalf("inward boundary ray HitFromInside=false hit: %+v", h)
			}
			if h, ok := physics.RaycastShapeWith(start, core.Point{X: -5, Y: 0}, tc.shape, physics.RaycastOptions{HitFromInside: false}); ok {
				t.Fatalf("outward boundary ray HitFromInside=false hit: %+v", h)
			}
			if h, ok := physics.RaycastShapeWith(start, start, tc.shape, physics.RaycastOptions{HitFromInside: false}); ok {
				t.Fatalf("zero-length boundary ray HitFromInside=false hit: %+v", h)
			}
			if h, ok := physics.RaycastShapeWith(start, core.Point{X: 3, Y: 0}, tc.shape, physics.RaycastOptions{HitFromInside: true}); !ok || h.T != 0 {
				t.Fatalf("inward boundary ray HitFromInside=true = (%+v, %v), want T=0", h, ok)
			}
			if h, ok := physics.RaycastShapeWith(start, start, tc.shape, physics.RaycastOptions{HitFromInside: true}); !ok || h.T != 0 {
				t.Fatalf("zero-length boundary ray HitFromInside=true = (%+v, %v), want T=0", h, ok)
			}
		})
	}
}

func TestTestMotionSafeMarginMonotonicityAndCorridorRecovery(t *testing.T) {
	// 1. Monotonicity across dx = 37, 38, 39, 40, 80 with SafeMargin = 2 against wall at x = 60.
	w := &physics.World{}
	wall := physics.NewBoxBody(60, 0, 16, 60)
	mover := physics.NewBoxBody(10, 10, 10, 10) // right edge = 20, gap to wall = 40
	w.Add(wall, mover)

	opt := physics.MoveOptions{SafeMargin: 2}
	prevTravel := float32(-1)
	for _, dx := range []float32{37, 38, 39, 40, 80} {
		res, hit := w.TestMotion(mover, dx, 0, opt)
		trX := float32(res.Travel.X)
		if !(trX >= prevTravel-1e-4) {
			t.Fatalf("SafeMargin non-monotonic at dx=%v: travel=%v < prev=%v", dx, trX, prevTravel)
		}
		prevTravel = trX
		if !(trX <= 38+1e-3) {
			t.Fatalf("SafeMargin violated at dx=%v: travel=%v > 38 (right edge %v > 58)", dx, trX, 20+trX)
		}
		if !(dx < 39) && (!hit || !nearF32(trX, 38, 1e-3)) {
			t.Fatalf("dx=%v with SafeMargin=2 = (%+v, %v), want Hit=true Travel.X=38", dx, res, hit)
		}
	}
	// Specifically verify dx=39 stops at 38 with UnsafeFraction=1 (uninflated didn't reach wall).
	res39, hit39 := w.TestMotion(mover, 39, 0, opt)
	if !hit39 || !nearF32(res39.SafeFraction, float32(38.0/39.0), 1e-4) || !nearF32(res39.UnsafeFraction, 1, 1e-4) {
		t.Fatalf("dx=39 SafeMargin=2 = (%+v, %v), want SafeFrac=38/39 UnsafeFrac=1", res39, hit39)
	}

	// 2. Corridor recovery without oscillation or false wedging:
	// 10 px box inside a 12 px corridor (left wall x=[-20..0], right wall x=[12..32]), SafeMargin = 3.
	// Box starts at x=-1 (overlapping left wall by 1 px); x=0 is completely free!
	wc := &physics.World{}
	leftWall := physics.NewBoxBody(-20, -20, 20, 100)
	rightWall := physics.NewBoxBody(12, -20, 20, 100)
	corridorBox := physics.NewBoxBody(-1, 10, 10, 10)
	wc.Add(leftWall, rightWall, corridorBox)

	cRes, cHit := wc.TestMotion(corridorBox, 0, 20, physics.MoveOptions{SafeMargin: 3})
	if cHit || !cRes.Recovered || !nearF32(float32(cRes.Recovery.X), 1, 1e-3) || !nearF32(float32(cRes.Travel.Y), 20, 1e-3) {
		t.Fatalf("corridor recovery + vertical motion = (%+v, %v), want Recovered=true Recovery.X=1 Travel.Y=20 Hit=false", cRes, cHit)
	}
}

func TestQueryPointWithMaskAndNaN(t *testing.T) {
	poly := physics.PolygonShape(physics.NewBoxPolygon(10, 10, 20, 20, 0))
	w := &physics.World{}
	b := &physics.Body{Shape: poly}
	w.Add(b)

	// World.QueryPointWith must honor QueryMask: QueryTiles excludes bodies.
	if hits := w.QueryPointWith(10, 10, physics.QueryOptions{QueryMask: physics.QueryTiles}); len(hits) != 0 {
		t.Fatalf("World.QueryPointWith(QueryTiles) = %+v, want empty", hits)
	}
	if hits := w.QueryPointWith(10, 10, physics.QueryOptions{QueryMask: physics.QueryBodies}); len(hits) != 1 || hits[0] != b {
		t.Fatalf("World.QueryPointWith(QueryBodies) = %+v, want [b]", hits)
	}

	// NaN / Inf point must never match Polygon.Contains, World.QueryPointWith, or RigidWorld.QueryPointWith.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	if poly.Contains(nan, 10) || poly.Contains(10, nan) || poly.Contains(inf, 10) {
		t.Fatal("Polygon.Contains matched NaN/Inf")
	}
	if hits := w.QueryPointWith(nan, 10, physics.QueryOptions{}); len(hits) != 0 {
		t.Fatalf("World.QueryPointWith(NaN) = %+v, want empty", hits)
	}
	rw := &physics.RigidWorld{}
	rb := physics.NewStaticRigidBody(poly)
	rw.AddBody(rb)
	if hits := rw.QueryPointWith(nan, 10, physics.QueryOptions{}); len(hits) != 0 {
		t.Fatalf("RigidWorld.QueryPointWith(NaN) = %+v, want empty", hits)
	}
	if hits := rw.QueryPointWith(10, 10, physics.QueryOptions{QueryMask: physics.QueryTiles}); len(hits) != 0 {
		t.Fatalf("RigidWorld.QueryPointWith(QueryTiles) = %+v, want empty", hits)
	}
}

func TestStepTriggersMutationsReorderSnapshotDedupAndChecksum(t *testing.T) {
	// 1. Reordering triggers while overlapping still emits TriggerStay (never exit+enter).
	t1 := &physics.Trigger{ID: 1, Tag: "t1", Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})}
	t2 := &physics.Trigger{ID: 2, Tag: "t2", Shape: physics.BoxShape(physics.Box{X: 10, Y: 0, W: 20, H: 20})}
	w := &physics.World{}
	w.AddTrigger(t1, t2)

	// World.Checksum distinguishes active vs inactive triggerAreaActive.
	hashBefore := w.Checksum()
	w.StepTriggers()
	hashAfter := w.Checksum()
	if hashBefore == hashAfter {
		t.Fatalf("World.Checksum did not change after trigger-to-trigger overlap began: %#016x", hashBefore)
	}

	// Reorder triggers while overlapping -> must emit TriggerStay (not exit+enter).
	w.Triggers = []*physics.Trigger{t2, t1}
	w.StepTriggers()
	evs := w.TriggerAreaEvents()
	if len(evs) != 1 || evs[0].Kind != physics.TriggerStay || evs[0].TriggerA != t2 || evs[0].TriggerB != t1 {
		t.Fatalf("reordered overlap events = %+v, want single TriggerStay(t2, t1)", evs)
	}

	// 2. Callback mutating w.Triggers (removing a trigger and adding a new one inside OnTriggerStay) is safe.
	t3 := &physics.Trigger{ID: 3, Tag: "t3", Shape: physics.BoxShape(physics.Box{X: 5, Y: 0, W: 20, H: 20})}
	mutated := false
	t2.OnTriggerStay = func(*physics.Trigger) {
		if !mutated {
			mutated = true
			w.RemoveTrigger(t1)
			w.AddTrigger(t3)
		}
	}
	w.StepTriggers()
	if !mutated {
		t.Fatal("OnTriggerStay callback was not invoked")
	}
	// Next step sees (t2, t3) enter and (t2, t1) exit.
	w.StepTriggers()
	evs = w.TriggerAreaEvents()
	if len(evs) != 2 || evs[0].Kind != physics.TriggerEnter || evs[1].Kind != physics.TriggerExit {
		t.Fatalf("post-mutation events = %+v, want [enter(t2,t3), exit(t2,t1)]", evs)
	}

	// 3. Removing ALL triggers while overlapping emits TriggerExit in TriggerAreaEvents.
	w.Triggers = nil
	w.StepTriggers()
	evs = w.TriggerAreaEvents()
	if len(evs) != 1 || evs[0].Kind != physics.TriggerExit {
		t.Fatalf("remove-all-triggers events = %+v, want single TriggerExit", evs)
	}

	// 4. WorldSnapshot v1..v8 compatibility.
	for v := 1; v <= 8; v++ {
		oldSnap := physics.WorldSnapshot{
			Version: v,
			Triggers: []physics.TriggerSnapshot{{
				ID:    1,
				Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 10, H: 10}),
			}},
		}
		var dst physics.World
		if err := dst.Restore(oldSnap); err != nil {
			t.Fatalf("Restore v%d WorldSnapshot failed: %v", v, err)
		}
		if len(dst.Triggers) != 1 {
			t.Fatalf("v%d restored triggers = %d, want 1", v, len(dst.Triggers))
		}
	}

	// 5. Duplicate TriggerAreaActive pairs ([0,1] and [1,0]) in WorldSnapshot are deduplicated on Restore
	// so StepTriggers never emits both TriggerStay and TriggerExit for the same pair.
	dupSnap := physics.WorldSnapshot{
		Version: physics.SnapshotVersion,
		Triggers: []physics.TriggerSnapshot{
			{ID: 1, Shape: physics.BoxShape(physics.Box{X: 0, Y: 0, W: 20, H: 20})},
			{ID: 2, Shape: physics.BoxShape(physics.Box{X: 10, Y: 0, W: 20, H: 20})},
		},
		TriggerAreaActive: []physics.WorldTriggerAreaActiveSnapshot{
			{TriggerAIndex: 0, TriggerBIndex: 1},
			{TriggerAIndex: 1, TriggerBIndex: 0},
		},
	}
	var wDup physics.World
	if err := wDup.Restore(dupSnap); err != nil {
		t.Fatalf("Restore duplicate TriggerAreaActive failed: %v", err)
	}
	wDup.StepTriggers()
	evs = wDup.TriggerAreaEvents()
	if len(evs) != 1 || evs[0].Kind != physics.TriggerStay {
		t.Fatalf("post-dedup StepTriggers = %+v, want single TriggerStay", evs)
	}
}

func TestDetectSensorsToggleSleepAndLayerMask(t *testing.T) {
	const dt = time.Second / 60

	// 1. Toggling DetectSensors true -> false emits ContactEnd cleanly.
	rw := &physics.RigidWorld{}
	s1 := physics.NewStaticRigidBox(50, 50, 20, 20)
	s1.Sensor = true
	s1.DetectSensors = true
	s2 := physics.NewStaticRigidBox(55, 50, 20, 20)
	s2.Sensor = true
	rw.AddBody(s1, s2)
	rw.Step(dt)
	if evs := rw.SensorEvents(); len(evs) != 1 || evs[0].Kind != physics.ContactBegin {
		t.Fatalf("initial begin = %+v", evs)
	}
	s1.DetectSensors = false
	rw.Step(dt)
	if evs := rw.SensorEvents(); len(evs) != 1 || evs[0].Kind != physics.ContactEnd || evs[0].Sensor != s1 || evs[0].Visitor != s2 {
		t.Fatalf("toggle DetectSensors true->false = %+v, want ContactEnd(s1, s2)", evs)
	}

	// 2. Sensor-vs-sensor Layer/Mask filtering: incompatible masks emit no event even with DetectSensors=true.
	rwLayer := &physics.RigidWorld{}
	la := physics.NewStaticRigidBox(50, 50, 20, 20)
	la.Sensor = true
	la.DetectSensors = true
	la.Layer = physics.LayerBit(0)
	la.Mask = physics.LayerBit(0)
	lb := physics.NewStaticRigidBox(55, 50, 20, 20)
	lb.Sensor = true
	lb.DetectSensors = true
	lb.Layer = physics.LayerBit(1)
	lb.Mask = physics.LayerBit(1)
	rwLayer.AddBody(la, lb)
	rwLayer.Step(dt)
	if evs := rwLayer.SensorEvents(); len(evs) != 0 {
		t.Fatalf("incompatible Layer/Mask sensors emitted %+v, want empty", evs)
	}

	// 3. Sleeping dynamic sensor pair with DetectSensors=true retains overlap without spurious ContactEnd
	// and reports ContactEnd cleanly when separated.
	rwSleep := &physics.RigidWorld{GravityY: 0, TimeToSleep: 0.1}
	d1 := physics.NewRigidBox(50, 50, 20, 20, 1)
	d1.Sensor = true
	d1.DetectSensors = true
	d2 := physics.NewRigidBox(55, 50, 20, 20, 1)
	d2.Sensor = true
	d2.DetectSensors = true
	rwSleep.AddBody(d1, d2)

	rwSleep.Step(dt)
	if evs := rwSleep.SensorEvents(); len(evs) != 2 || evs[0].Kind != physics.ContactBegin || evs[1].Kind != physics.ContactBegin {
		t.Fatalf("dynamic sensors initial begin = %+v, want 2 ContactBegin", evs)
	}
	for range 30 {
		rwSleep.Step(dt)
		if evs := rwSleep.SensorEvents(); len(evs) != 0 {
			t.Fatalf("unexpected sensor events while dynamic sensors sleep: %+v", evs)
		}
	}
	if !d1.Sleeping() || !d2.Sleeping() {
		t.Fatalf("expected both dynamic sensors to sleep: d1=%v d2=%v", d1.Sleeping(), d2.Sleeping())
	}
	d2.X = 200
	rwSleep.Step(dt)
	if evs := rwSleep.SensorEvents(); len(evs) != 2 || evs[0].Kind != physics.ContactEnd || evs[1].Kind != physics.ContactEnd {
		t.Fatalf("separated sleeping dynamic sensors = %+v, want 2 ContactEnd", evs)
	}
}

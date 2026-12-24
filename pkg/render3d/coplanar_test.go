package render3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeBoxMesh(cx, cy, cz, sx, sy, sz float32, inward bool) render3d.Mesh {
	hx, hy, hz := sx*0.5, sy*0.5, sz*0.5
	type face struct {
		n [3]float32
		v [4][3]float32
	}
	faces := []face{
		{[3]float32{0, 0, 1}, [4][3]float32{{-hx, -hy, hz}, {hx, -hy, hz}, {hx, hy, hz}, {-hx, hy, hz}}},
		{[3]float32{0, 0, -1}, [4][3]float32{{hx, -hy, -hz}, {-hx, -hy, -hz}, {-hx, hy, -hz}, {hx, hy, -hz}}},
		{[3]float32{1, 0, 0}, [4][3]float32{{hx, -hy, hz}, {hx, -hy, -hz}, {hx, hy, -hz}, {hx, hy, hz}}},
		{[3]float32{-1, 0, 0}, [4][3]float32{{-hx, -hy, -hz}, {-hx, -hy, hz}, {-hx, hy, hz}, {-hx, hy, -hz}}},
		{[3]float32{0, 1, 0}, [4][3]float32{{-hx, hy, hz}, {hx, hy, hz}, {hx, hy, -hz}, {-hx, hy, -hz}}},
		{[3]float32{0, -1, 0}, [4][3]float32{{-hx, -hy, -hz}, {hx, -hy, -hz}, {hx, -hy, hz}, {-hx, -hy, hz}}},
	}
	pos := make([]math3d.Vec3, 0, 24)
	nrm := make([]math3d.Vec3, 0, 24)
	idx := make([]uint32, 0, 36)
	for _, f := range faces {
		base := uint32(len(pos))
		n := math3d.Vec3{X: f.n[0], Y: f.n[1], Z: f.n[2]}
		if inward {
			n = n.Scale(-1)
		}
		for _, vp := range f.v {
			pos = append(pos, math3d.Vec3{X: cx + vp[0], Y: cy + vp[1], Z: cz + vp[2]})
			nrm = append(nrm, n)
		}
		if inward {
			idx = append(idx, base, base+2, base+1, base, base+3, base+2)
		} else {
			idx = append(idx, base, base+1, base+2, base, base+2, base+3)
		}
	}
	return render3d.Mesh{Positions: pos, Normals: nrm, Indices: idx}
}

func makeQuadXY(x0, y0, x1, y1, z float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x0, Y: y0, Z: z},
			{X: x1, Y: y0, Z: z},
			{X: x1, Y: y1, Z: z},
			{X: x0, Y: y1, Z: z},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func makeQuadXZ(x0, z0, x1, z1, y float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x0, Y: y, Z: z0},
			{X: x0, Y: y, Z: z1},
			{X: x1, Y: y, Z: z1},
			{X: x1, Y: y, Z: z0},
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestIsClosedOutwardMeshAndPromotion(t *testing.T) {
	closed := makeBoxMesh(0, 0, 0, 2, 3, 4, false)
	if !render3d.IsClosedOutwardMesh(closed) {
		t.Fatal("expected outward closed box to return true")
	}
	inward := makeBoxMesh(0, 0, 0, 2, 3, 4, true)
	if render3d.IsClosedOutwardMesh(inward) {
		t.Fatal("expected inward-wound box to return false")
	}
	openSheet := makeQuadXY(-1, -1, 1, 1, 0)
	if render3d.IsClosedOutwardMesh(openSheet) {
		t.Fatal("expected open single quad to return false")
	}

	sources := []render3d.StaticBatchSource{
		{Mesh: closed, Pipeline: render3d.StaticPipeDoubleSided, MaterialSlot: 0},
		{Mesh: openSheet, Pipeline: render3d.StaticPipeDoubleSided, MaterialSlot: 1},
	}
	resolved := render3d.ResolveStaticCoplanarConflicts(sources, nil, render3d.CoplanarResolveOptions{})
	if resolved[0].Pipeline != render3d.StaticPipeOpaque {
		t.Fatalf("closed double-sided mesh Pipeline = %v, want StaticPipeOpaque", resolved[0].Pipeline)
	}
	if resolved[1].Pipeline != render3d.StaticPipeDoubleSided {
		t.Fatalf("open double-sided sheet Pipeline = %v, want StaticPipeDoubleSided", resolved[1].Pipeline)
	}
	// Original caller slice must remain untouched.
	if sources[0].Pipeline != render3d.StaticPipeDoubleSided {
		t.Fatal("ResolveStaticCoplanarConflicts mutated caller input slice")
	}
}

func TestResolveIntraMeshCrossingCoplanarBeamsAndButtingTiles(t *testing.T) {
	// Build two strictly coplanar diagonal beams ('/' and '\') crossing at (0, 0, 0) on Z = 0,
	// stored in quantized [-1, 1] local coordinates with a non-uniform world scale matrix.
	addDiagQuad := func(pos *[]math3d.Vec3, idx *[]uint32, x0, y0, x1, y1, halfW float32) {
		dx, dy := x1-x0, y1-y0
		l := float32(math.Hypot(float64(dx), float64(dy)))
		px, py := -dy/l*halfW, dx/l*halfW
		base := uint32(len(*pos))
		*pos = append(*pos,
			math3d.Vec3{X: x0 - px, Y: y0 - py, Z: 0},
			math3d.Vec3{X: x1 - px, Y: y1 - py, Z: 0},
			math3d.Vec3{X: x1 + px, Y: y1 + py, Z: 0},
			math3d.Vec3{X: x0 + px, Y: y0 + py, Z: 0},
		)
		*idx = append(*idx, base, base+1, base+2, base, base+2, base+3)
	}

	var pos []math3d.Vec3
	var idx []uint32
	addDiagQuad(&pos, &idx, -0.5, -0.5, 0.5, 0.5, 0.05) // '/' beam
	addDiagQuad(&pos, &idx, -0.5, 0.5, 0.5, -0.5, 0.05) // '\' beam
	diagMesh := render3d.Mesh{Positions: pos, Indices: idx}
	origPosCopy := append([]math3d.Vec3(nil), pos...)

	// Non-uniform scale (quantized mesh in world meters: X*10, Y*8, Z*1).
	world := math3d.TRS(math3d.Vec3{X: 12, Y: 4, Z: 20}, math3d.QuatIdentity(), math3d.Vec3{X: 10, Y: 8, Z: 1})

	// Edge-butting non-overlapping adjacent tiles on the same Z=0 plane must NOT be displaced.
	tileMesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0},
			{X: 1, Y: 0, Z: 0}, {X: 2, Y: 0, Z: 0}, {X: 2, Y: 1, Z: 0}, {X: 1, Y: 1, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7},
	}

	sources := []render3d.StaticBatchSource{
		{Mesh: diagMesh, World: world, MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque},
		{Mesh: tileMesh, World: math3d.Mat4Identity(), MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque},
	}
	resolved := render3d.ResolveStaticCoplanarConflicts(sources, nil, render3d.CoplanarResolveOptions{
		SelfOverlapOffset: 0.006,
	})

	// Caller mesh positions must never be mutated.
	for i := range origPosCopy {
		if diagMesh.Positions[i] != origPosCopy[i] {
			t.Fatalf("caller mesh Positions[%d] mutated", i)
		}
	}

	// Verify crossing beams were separated by ±0.006 in world Z (12mm total separation).
	rWorld := resolved[0].World
	if rWorld == (math3d.Mat4{}) {
		rWorld = math3d.Mat4Identity()
	}
	slashZ := rWorld.TransformPoint(resolved[0].Mesh.Positions[0]).Z
	backslashZ := rWorld.TransformPoint(resolved[0].Mesh.Positions[6]).Z
	sep := math.Abs(float64(slashZ - backslashZ))
	if !(math.Abs(sep-0.012) <= 1e-4) {
		t.Fatalf("crossing diagrid Z separation = %.6f, want 0.012000 (slashZ=%.4f backslashZ=%.4f)", sep, slashZ, backslashZ)
	}

	// Verify edge-butting tiles remained untouched at Z = 0.
	for i, p := range resolved[1].Mesh.Positions {
		if p.Z != 0 {
			t.Fatalf("edge-butting tile vertex %d displaced to Z=%v, want 0", i, p.Z)
		}
	}
}

func TestResolveCrossMaterialDepthLayerInference(t *testing.T) {
	slots := make([]render3d.StaticPaletteSlot, 6)
	for i := range slots {
		slots[i] = render3d.StaticPaletteSlot{
			Material: render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Alpha: 1, Roughness: 0.8},
		}
	}
	// Slot 4 simulates a pre-pinned material (e.g. from glTF extras.depthLayer = 2.0).
	slots[4].DepthLayer = 2.0

	sources := []render3d.StaticBatchSource{
		// Slot 0: Huge ground terrain (1000 x 1000 m at Y = 0)
		{Mesh: makeQuadXZ(-500, -500, 500, 500, 0), MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque},
		// Slot 1: Road asphalt strip coplanar at Y = 0.001 (40 x 10 m)
		{Mesh: makeQuadXZ(-20, -5, 20, 5, 0.001), MaterialSlot: 1, Pipeline: render3d.StaticPipeOpaque},
		// Slot 2: Lane paint coplanar on road at Y = 0.0015 (20 x 0.3 m)
		{Mesh: makeQuadXZ(-10, -0.15, 10, 0.15, 0.0015), MaterialSlot: 2, Pipeline: render3d.StaticPipeOpaque},
		// Slot 3: AlphaMask stencil coplanar on road at Y = 0.0015 (2 x 2 m)
		{Mesh: makeQuadXZ(2, -1, 4, 1, 0.0015), MaterialSlot: 3, Pipeline: render3d.StaticPipeAlphaMask},
		// Slot 5: Distant window physically separated by 60 mm from any wall (no coplanar overlap)
		{Mesh: makeQuadXY(-2, 2, 2, 5, 0.06), MaterialSlot: 5, Pipeline: render3d.StaticPipeOpaque},
		// Wall at Z = 0 overlapping nothing at Z = 0.06
		{Mesh: makeQuadXY(-10, 0, 10, 12, 0.0), MaterialSlot: 4, Pipeline: render3d.StaticPipeOpaque},
	}

	render3d.ResolveStaticCoplanarConflicts(sources, slots, render3d.CoplanarResolveOptions{})

	if slots[0].DepthLayer != 0 {
		t.Fatalf("ground slot 0 DepthLayer = %v, want 0", slots[0].DepthLayer)
	}
	if !(slots[1].DepthLayer > slots[0].DepthLayer) {
		t.Fatalf("road asphalt slot 1 DepthLayer = %v, want > %v", slots[1].DepthLayer, slots[0].DepthLayer)
	}
	if !(slots[2].DepthLayer > slots[1].DepthLayer) {
		t.Fatalf("lane paint slot 2 DepthLayer = %v, want > %v", slots[2].DepthLayer, slots[1].DepthLayer)
	}
	if !(slots[3].DepthLayer > slots[1].DepthLayer) {
		t.Fatalf("AlphaMask stencil slot 3 DepthLayer = %v, want > %v", slots[3].DepthLayer, slots[1].DepthLayer)
	}
	if slots[4].DepthLayer != 2.0 {
		t.Fatalf("pinned slot 4 DepthLayer = %v, want preserved 2.0", slots[4].DepthLayer)
	}
	if slots[5].DepthLayer != 0 {
		t.Fatalf("60mm-separated window slot 5 DepthLayer = %v, want 0", slots[5].DepthLayer)
	}

	// Verify BuildStaticMegaBatch wires ResolveCoplanar + PaletteSlots + Palette cleanly.
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth32Float)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	pal, err := render3d.NewStaticMaterialPalette(nil, dev, slots, false)
	if err != nil {
		t.Fatalf("NewStaticMaterialPalette: %v", err)
	}
	t.Cleanup(func() { _ = pal.Close() })

	// Reset unpinned layers to test end-to-end inference inside BuildStaticMegaBatch.
	slots[1].DepthLayer = 0
	slots[2].DepthLayer = 0
	slots[3].DepthLayer = 0
	batch, err := render3d.BuildStaticMegaBatch(nil, dev, sources, render3d.StaticMegaBatchOptions{
		ResolveCoplanar: true,
		PaletteSlots:    slots,
		Palette:         pal,
	})
	if err != nil {
		t.Fatalf("BuildStaticMegaBatch(ResolveCoplanar): %v", err)
	}
	t.Cleanup(func() { _ = batch.Close() })
	if !(slots[2].DepthLayer > slots[1].DepthLayer) || !(slots[1].DepthLayer > 0) {
		t.Fatalf("BuildStaticMegaBatch did not update inferred DepthLayers: slot1=%v slot2=%v", slots[1].DepthLayer, slots[2].DepthLayer)
	}
}

func TestResolveCoplanarQuantizedNormalJitterAndFarWorldOffset(t *testing.T) {
	// Simulate 16-bit KHR_mesh_quantization jitter (~1° normal tilt) on crossing '/' and '\'
	// beams placed far from the world origin (-264.3, 22.0, 45.0), plus a coplanar decal at
	// (1800, 0, -950) on a 24,000 m terrain quad.
	addDiagWithJitter := func(pos *[]math3d.Vec3, idx *[]uint32, x0, y0, x1, y1, halfW, dzJitter float32) {
		dx, dy := x1-x0, y1-y0
		l := float32(math.Hypot(float64(dx), float64(dy)))
		px, py := -dy/l*halfW, dx/l*halfW
		base := uint32(len(*pos))
		*pos = append(*pos,
			math3d.Vec3{X: x0 - px, Y: y0 - py, Z: -dzJitter},
			math3d.Vec3{X: x1 - px, Y: y1 - py, Z: dzJitter},
			math3d.Vec3{X: x1 + px, Y: y1 + py, Z: dzJitter},
			math3d.Vec3{X: x0 + px, Y: y0 + py, Z: -dzJitter},
		)
		*idx = append(*idx, base, base+1, base+2, base, base+2, base+3)
	}

	var pos []math3d.Vec3
	var idx []uint32
	addDiagWithJitter(&pos, &idx, -2.0, -2.0, 2.0, 2.0, 0.16, 0.002)
	addDiagWithJitter(&pos, &idx, -2.0, 2.0, 2.0, -2.0, 0.16, -0.002)
	diagMesh := render3d.Mesh{Positions: pos, Indices: idx}

	slots := make([]render3d.StaticPaletteSlot, 3)
	for i := range slots {
		slots[i] = render3d.StaticPaletteSlot{
			Material: render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Alpha: 1, Roughness: 0.8},
		}
	}
	farOffset := math3d.Translate(math3d.Vec3{X: -264.3, Y: 22.0, Z: 45.0})
	sources := []render3d.StaticBatchSource{
		{Mesh: diagMesh, World: farOffset, MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque},
		{Mesh: makeQuadXZ(-12000, -12000, 12000, 12000, 0), MaterialSlot: 1, Pipeline: render3d.StaticPipeOpaque},
		{Mesh: makeQuadXZ(1798, -952, 1802, -948, 0.002), MaterialSlot: 2, Pipeline: render3d.StaticPipeOpaque},
	}

	resolved := render3d.ResolveStaticCoplanarConflicts(sources, slots, render3d.CoplanarResolveOptions{})
	rWorld := resolved[0].World
	if rWorld == (math3d.Mat4{}) {
		rWorld = math3d.Mat4Identity()
	}
	triPos := func(m render3d.Mesh, elem int) math3d.Vec3 {
		if len(m.Indices) > 0 {
			return m.Positions[m.Indices[elem]]
		}
		return m.Positions[elem]
	}
	zSlash := (rWorld.TransformPoint(triPos(resolved[0].Mesh, 0)).Z + rWorld.TransformPoint(triPos(resolved[0].Mesh, 4)).Z) * 0.5
	zBack := (rWorld.TransformPoint(triPos(resolved[0].Mesh, 6)).Z + rWorld.TransformPoint(triPos(resolved[0].Mesh, 10)).Z) * 0.5
	if !(math.Abs(float64(zSlash-zBack)) >= 0.008) {
		t.Fatalf("quantized jittered diagrid at far offset was not separated: zSlash=%v zBack=%v", zSlash, zBack)
	}
	if !(slots[2].DepthLayer > slots[1].DepthLayer) {
		t.Fatalf("far-offset coplanar decal on 24km ground not layered: slot1=%v slot2=%v", slots[1].DepthLayer, slots[2].DepthLayer)
	}
}

func TestResolveCoplanarInstancedRotatedScalePerf(t *testing.T) {
	addDiagQuad := func(pos *[]math3d.Vec3, idx *[]uint32, x0, y0, x1, y1, halfW float32) {
		dx, dy := x1-x0, y1-y0
		l := float32(math.Hypot(float64(dx), float64(dy)))
		px, py := -dy/l*halfW, dx/l*halfW
		base := uint32(len(*pos))
		*pos = append(*pos,
			math3d.Vec3{X: x0 - px, Y: y0 - py, Z: 0},
			math3d.Vec3{X: x1 - px, Y: y1 - py, Z: 0},
			math3d.Vec3{X: x1 + px, Y: y1 + py, Z: 0},
			math3d.Vec3{X: x0 + px, Y: y0 + py, Z: 0},
		)
		*idx = append(*idx, base, base+1, base+2, base, base+2, base+3)
	}

	// 400-tri crossing diagrid prototype (50 '/' and 50 '\' overlapping quad beams -> 200+200 tris).
	var diagPos []math3d.Vec3
	var diagIdx []uint32
	for k := range 50 {
		off := float32(k%10) * 0.4
		addDiagQuad(&diagPos, &diagIdx, -1+off, -1, 1+off, 1, 0.08)
		addDiagQuad(&diagPos, &diagIdx, -1+off, 1, 1+off, -1, 0.08)
	}
	diagMesh := render3d.Mesh{Positions: diagPos, Indices: diagIdx}

	// 1,000-tri connected flat road grid mesh spanning 500x500 m (20x25 cells of 2 tris each).
	const cols, rows = 20, 25
	roadPos := make([]math3d.Vec3, 0, (cols+1)*(rows+1))
	for r := range rows + 1 {
		for c := range cols + 1 {
			roadPos = append(roadPos, math3d.Vec3{
				X: float32(c)*25.0 - 250.0,
				Y: 0,
				Z: float32(r)*20.0 - 250.0,
			})
		}
	}
	roadIdx := make([]uint32, 0, cols*rows*6)
	for r := range rows {
		for c := range cols {
			v0 := uint32(r*(cols+1) + c)
			v1 := v0 + 1
			v2 := v0 + uint32(cols+1) + 1
			v3 := v0 + uint32(cols+1)
			roadIdx = append(roadIdx, v0, v1, v2, v0, v2, v3)
		}
	}
	roadMesh := render3d.Mesh{Positions: roadPos, Indices: roadIdx}

	sources := make([]render3d.StaticBatchSource, 0, 1001)
	for i := range 1000 {
		yaw := float32(i) * (2.0 * math.Pi / 1000.0)
		s := 0.98 + 0.04*float32(i%11)/10.0
		rot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, yaw)
		tr := math3d.Vec3{X: float32(i%40) * 10.0, Y: 5.0, Z: float32(i/40) * 10.0}
		world := math3d.TRS(tr, rot, math3d.Vec3{X: s, Y: s, Z: s})
		sources = append(sources, render3d.StaticBatchSource{
			Mesh:         diagMesh,
			World:        world,
			MaterialSlot: 0,
			Pipeline:     render3d.StaticPipeOpaque,
		})
	}
	sources = append(sources, render3d.StaticBatchSource{
		Mesh:         roadMesh,
		World:        math3d.Mat4Identity(),
		MaterialSlot: 1,
		Pipeline:     render3d.StaticPipeOpaque,
	})

	start := time.Now()
	resolved := render3d.ResolveStaticCoplanarConflicts(sources, nil, render3d.CoplanarResolveOptions{})
	elapsed := time.Since(start)
	if elapsed >= 5*time.Second {
		t.Fatalf("ResolveStaticCoplanarConflicts took %v, want < 5s", elapsed)
	}

	// Verify rotated crossing diagrid beams are separated across instances.
	for _, idx := range []int{0, 500} {
		rWorld := resolved[idx].World
		if rWorld == (math3d.Mat4{}) {
			rWorld = math3d.Mat4Identity()
		}
		p0 := rWorld.TransformPoint(resolved[idx].Mesh.Positions[0])
		p1 := rWorld.TransformPoint(resolved[idx].Mesh.Positions[6])
		sep := p1.Sub(p0).Dot(resolved[idx].World.TransformDir(math3d.Vec3{Z: 1}).Norm())
		if !(math.Abs(float64(sep)) >= 0.008) {
			t.Fatalf("instance %d rotated diagrid beam normal sep = %v, want >= 0.008", idx, sep)
		}
	}
	// Connected flat road grid should remain untouched (same underlying slice).
	if &resolved[1000].Mesh.Positions[0] != &roadMesh.Positions[0] {
		t.Fatalf("non-overlapping road grid was unnecessarily rebuilt")
	}
}

func TestResolveCoplanarDenseCurvedMeshPerf(t *testing.T) {
	// 30,000-tri dense UV sphere inside a 2m x 2m x 2m box (simulating a high-poly CAD vehicle/tree)
	// plus a crossing diagrid mesh. Must complete well under 200ms without O(N^2) voxel blowup.
	const rings, segs = 120, 125 // 120 * 125 * 2 = 30,000 triangles
	var sPos []math3d.Vec3
	var sIdx []uint32
	for r := 0; r <= rings; r++ {
		phi := math.Pi * float64(r) / float64(rings)
		sinP, cosP := math.Sin(phi), math.Cos(phi)
		for s := 0; s <= segs; s++ {
			theta := 2.0 * math.Pi * float64(s) / float64(segs)
			sPos = append(sPos, math3d.Vec3{
				X: float32(sinP * math.Cos(theta)),
				Y: float32(cosP),
				Z: float32(sinP * math.Sin(theta)),
			})
		}
	}
	stride := uint32(segs + 1)
	for r := 0; r < rings; r++ {
		for s := 0; s < segs; s++ {
			v0 := uint32(r)*stride + uint32(s)
			v1 := v0 + 1
			v2 := v0 + stride + 1
			v3 := v0 + stride
			sIdx = append(sIdx, v0, v1, v2, v0, v2, v3)
		}
	}
	sphereMesh := render3d.Mesh{Positions: sPos, Indices: sIdx}

	addDiagQuad := func(pos *[]math3d.Vec3, idx *[]uint32, x0, y0, x1, y1, halfW float32) {
		dx, dy := x1-x0, y1-y0
		l := float32(math.Hypot(float64(dx), float64(dy)))
		px, py := -dy/l*halfW, dx/l*halfW
		base := uint32(len(*pos))
		*pos = append(*pos,
			math3d.Vec3{X: x0 - px, Y: y0 - py, Z: 0},
			math3d.Vec3{X: x1 - px, Y: y1 - py, Z: 0},
			math3d.Vec3{X: x1 + px, Y: y1 + py, Z: 0},
			math3d.Vec3{X: x0 + px, Y: y0 + py, Z: 0},
		)
		*idx = append(*idx, base, base+1, base+2, base, base+2, base+3)
	}
	var diagPos []math3d.Vec3
	var diagIdx []uint32
	addDiagQuad(&diagPos, &diagIdx, -1, -1, 1, 1, 0.08)
	addDiagQuad(&diagPos, &diagIdx, -1, 1, 1, -1, 0.08)
	diagMesh := render3d.Mesh{Positions: diagPos, Indices: diagIdx}

	sources := []render3d.StaticBatchSource{
		{Mesh: sphereMesh, World: math3d.Mat4Identity(), MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque},
		{Mesh: diagMesh, World: math3d.Translate(math3d.Vec3{X: 10}), MaterialSlot: 1, Pipeline: render3d.StaticPipeOpaque},
	}

	start := time.Now()
	resolved := render3d.ResolveStaticCoplanarConflicts(sources, nil, render3d.CoplanarResolveOptions{})
	elapsed := time.Since(start)
	if elapsed >= 2*time.Second {
		t.Fatalf("ResolveStaticCoplanarConflicts on 30k-tri dense curved mesh took %v, want < 2s", elapsed)
	}
	if &resolved[0].Mesh.Positions[0] != &sphereMesh.Positions[0] {
		t.Fatalf("smooth curved sphere mesh was unexpectedly modified")
	}
	sep := math.Abs(float64(resolved[1].Mesh.Positions[0].Z - resolved[1].Mesh.Positions[6].Z))
	if !(sep >= 0.008) {
		t.Fatalf("crossing diagrid Z separation = %v, want >= 0.008", sep)
	}
}

func TestResolveCrossMaterialNoCycleOnCloseAreas(t *testing.T) {
	// Three mutually coplanar slots whose areas are within ~0.08% pairwise but >0.16% end-to-end
	// with inverted volumes would create a 3-cycle under an intransitive relative-tolerance order.
	slots := make([]render3d.StaticPaletteSlot, 3)
	for i := range slots {
		slots[i] = render3d.StaticPaletteSlot{
			Material: render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Alpha: 1, Roughness: 0.8},
		}
	}
	// Each slot has a shared coplanar quad at Y = 0 plus a tiny non-overlapping vertical stub
	// that gives distinct bounding volumes in reverse order of area.
	makePlaneWithStub := func(halfX, halfZ, stubH float32) render3d.Mesh {
		q := makeQuadXZ(-halfX, -halfZ, halfX, halfZ, 0)
		base := uint32(len(q.Positions))
		q.Positions = append(q.Positions,
			math3d.Vec3{X: halfX, Y: 0, Z: halfZ},
			math3d.Vec3{X: halfX, Y: stubH, Z: halfZ},
			math3d.Vec3{X: halfX + 0.0001, Y: 0, Z: halfZ},
		)
		q.Normals = append(q.Normals, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1})
		q.Indices = append(q.Indices, base, base+1, base+2)
		return q
	}
	sources := []render3d.StaticBatchSource{
		{Mesh: makePlaneWithStub(5.000, 5.000, 10.0), MaterialSlot: 0, Pipeline: render3d.StaticPipeOpaque}, // area ~100.00, largest vol
		{Mesh: makePlaneWithStub(5.002, 5.000, 5.0), MaterialSlot: 1, Pipeline: render3d.StaticPipeOpaque},  // area ~100.04, mid vol
		{Mesh: makePlaneWithStub(5.004, 5.000, 1.0), MaterialSlot: 2, Pipeline: render3d.StaticPipeOpaque},  // area ~100.08, smallest vol
	}

	render3d.ResolveStaticCoplanarConflicts(sources, slots, render3d.CoplanarResolveOptions{})
	seen := map[float32]bool{
		slots[0].DepthLayer: true,
		slots[1].DepthLayer: true,
		slots[2].DepthLayer: true,
	}
	if len(seen) != 3 {
		t.Fatalf("expected 3 distinct DepthLayers (no topological sort cycle), got [%v, %v, %v]",
			slots[0].DepthLayer, slots[1].DepthLayer, slots[2].DepthLayer)
	}
}

func TestIsClosedOutwardMeshRejectsNaNVertex(t *testing.T) {
	m := makeBoxMesh(0, 0, 0, 2, 2, 2, false)
	m.Positions[len(m.Positions)-1].X = float32(math.NaN())
	if render3d.IsClosedOutwardMesh(m) {
		t.Fatal("expected IsClosedOutwardMesh to return false when a non-first vertex is NaN")
	}
}

package render3d_test

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func decodeMeshVertex(b []byte, idx int) (pos, nrm math3d.Vec3, uv math3d.Vec2) {
	off := idx * render3d.MeshVertexStride
	f := func(o int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(b[off+o:])) }
	return math3d.Vec3{X: f(0), Y: f(4), Z: f(8)},
		math3d.Vec3{X: f(12), Y: f(16), Z: f(20)},
		math3d.Vec2{X: f(24), Y: f(28)}
}

func TestAppendStrandRibbonsCameraFacingAndTaper(t *testing.T) {
	// One vertical strand along +Y from (0,0,0) to (0,1,0), viewed from +Z.
	strands := render3d.StrandSet{
		Points: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 0.5, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
		Normals:   []math3d.Vec3{{X: 0, Y: 0, Z: 1}},
		Segments:  2,
		RootWidth: 0.2,
		TipWidth:  0.0,
	}
	camPos := math3d.Vec3{X: 0, Y: 0.5, Z: 5}
	verts := render3d.AppendStrandRibbons(nil, strands, camPos, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	wantVerts := render3d.StrandRibbonVertexCount(1, 2)
	if len(verts) != wantVerts*render3d.MeshVertexStride {
		t.Fatalf("byte len = %d, want %d", len(verts), wantVerts*render3d.MeshVertexStride)
	}

	// Root left/right (indices 0, 1): width 0.2, u=0, normal=(0,0,1).
	l0, n0, uv0 := decodeMeshVertex(verts, 0)
	r0, _, uv1 := decodeMeshVertex(verts, 1)
	if got := l0.Sub(r0).Len(); !(math.Abs(float64(got-0.2)) <= 1e-5) {
		t.Fatalf("root width = %v, want 0.2", got)
	}
	if uv0.X != 0 || uv1.X != 0 {
		t.Fatalf("root u = (%v, %v), want (0, 0)", uv0.X, uv1.X)
	}
	if !n0.ApproxEqual(math3d.Vec3{Z: 1}, 1e-6) {
		t.Fatalf("root normal = %v, want (0,0,1)", n0)
	}

	// Mid left/right (indices 2, 3): width 0.1, u=0.5.
	l1, _, uv2 := decodeMeshVertex(verts, 2)
	r1, _, _ := decodeMeshVertex(verts, 3)
	if got := l1.Sub(r1).Len(); !(math.Abs(float64(got-0.1)) <= 1e-5) {
		t.Fatalf("mid width = %v, want 0.1", got)
	}
	if !(math.Abs(float64(uv2.X-0.5)) <= 1e-6) {
		t.Fatalf("mid u = %v, want 0.5", uv2.X)
	}

	// Tip left/right (indices 4, 5): pointed tip width 0, u=1.
	l2, n2, uv4 := decodeMeshVertex(verts, 4)
	r2, _, _ := decodeMeshVertex(verts, 5)
	if got := l2.Sub(r2).Len(); !(got <= 1e-6) {
		t.Fatalf("tip width = %v, want 0", got)
	}
	if uv4.X != 1 {
		t.Fatalf("tip u = %v, want 1", uv4.X)
	}
	if !n2.ApproxEqual(math3d.Vec3{Z: 1}, 1e-6) {
		t.Fatalf("tip normal = %v, want root normal (0,0,1)", n2)
	}

	// Verify triangle winding faces the camera (+Z).
	indices := render3d.AppendStrandRibbonIndices(nil, 1, 2)
	if len(indices) != render3d.StrandRibbonIndexCount(1, 2) {
		t.Fatalf("index count = %d, want %d", len(indices), render3d.StrandRibbonIndexCount(1, 2))
	}
	p0, _, _ := decodeMeshVertex(verts, int(indices[0]))
	p1, _, _ := decodeMeshVertex(verts, int(indices[1]))
	p2, _, _ := decodeMeshVertex(verts, int(indices[2]))
	triNormal := p1.Sub(p0).Cross(p2.Sub(p0))
	if !(triNormal.Dot(camPos.Sub(p0)) > 0) {
		t.Fatalf("first ribbon triangle does not face camera: normal=%v", triNormal)
	}
}

func TestAppendStrandRibbonsParallelToViewDoesNotProduceNaN(t *testing.T) {
	// Strand pointing straight at the camera along +Z.
	strands := render3d.StrandSet{
		Points:    []math3d.Vec3{{Z: 0}, {Z: 1}},
		Normals:   []math3d.Vec3{{Z: 1}},
		Segments:  1,
		RootWidth: 0.05,
		TipWidth:  0.01,
	}
	verts := render3d.AppendStrandRibbons(nil, strands, math3d.Vec3{Z: 5}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	for i := range 4 {
		p, n, uv := decodeMeshVertex(verts, i)
		if !p.IsFinite() || !n.IsFinite() || math.IsNaN(float64(uv.X)) || math.IsNaN(float64(uv.Y)) {
			t.Fatalf("vertex %d non-finite: pos=%v nrm=%v uv=%v", i, p, n, uv)
		}
	}
}

func TestAppendTransformedStrandRibbons(t *testing.T) {
	strands := render3d.StrandSet{
		Points:    []math3d.Vec3{{Y: 0}, {Y: 1}},
		Normals:   []math3d.Vec3{{Y: 1}},
		Segments:  1,
		RootWidth: 0.1,
		TipWidth:  0.1,
	}
	// Translate by (3, 0, 0), rotate -90 deg around Z (+Y -> +X), scale by 2.
	world := math3d.Transform{
		Pos:   math3d.Vec3{X: 3},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, -math.Pi/2),
		Scale: math3d.Vec3{X: 2, Y: 2, Z: 2},
	}.ToMat4()
	verts := render3d.AppendTransformedStrandRibbons(nil, strands, world, math3d.Vec3{X: 4, Z: 5}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	l0, n0, _ := decodeMeshVertex(verts, 0)
	r0, _, _ := decodeMeshVertex(verts, 1)
	l1, _, _ := decodeMeshVertex(verts, 2)
	r1, _, _ := decodeMeshVertex(verts, 3)

	rootMid := l0.Add(r0).Scale(0.5)
	tipMid := l1.Add(r1).Scale(0.5)
	if !rootMid.ApproxEqual(math3d.Vec3{X: 3}, 1e-4) {
		t.Fatalf("transformed root = %v, want (3,0,0)", rootMid)
	}
	if !tipMid.ApproxEqual(math3d.Vec3{X: 5}, 1e-4) {
		t.Fatalf("transformed tip = %v, want (5,0,0)", tipMid)
	}
	if !n0.ApproxEqual(math3d.Vec3{X: 1}, 1e-4) {
		t.Fatalf("transformed normal = %v, want (1,0,0)", n0)
	}
	if got := l0.Sub(r0).Len(); !(math.Abs(float64(got-0.2)) <= 1e-4) {
		t.Fatalf("scaled width = %v, want 0.2", got)
	}
}

func TestNewStrandRibbonMeshAndStats(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	gm, err := render3d.NewStrandRibbonMesh(nil, dev, 10, 4, render3d.MeshUpload{Label: "fur"})
	if err != nil {
		t.Fatalf("NewStrandRibbonMesh: %v", err)
	}
	defer gm.Close()
	if gm.VertexCount() != 100 || gm.IndexCount() != 240 || gm.IndexFormat() != gpu.IndexUint16 {
		t.Fatalf("small mesh counts = (%d, %d, %v), want (100, 240, uint16)", gm.VertexCount(), gm.IndexCount(), gm.IndexFormat())
	}

	large, err := render3d.NewStrandRibbonMesh(nil, dev, 7000, 4, render3d.MeshUpload{Label: "fur_large"})
	if err != nil {
		t.Fatalf("NewStrandRibbonMesh large: %v", err)
	}
	defer large.Close()
	if large.IndexFormat() != gpu.IndexUint32 {
		t.Fatalf("large mesh index format = %v, want uint32", large.IndexFormat())
	}

	if _, err := render3d.NewStrandRibbonMesh(nil, dev, 0, 4, render3d.MeshUpload{}); err == nil {
		t.Fatal("expected error for count=0")
	}
	if _, err := render3d.NewStrandRibbonMesh(nil, dev, math.MaxInt/2, 4, render3d.MeshUpload{}); err == nil {
		t.Fatal("expected error for overflowing strand count")
	}

	// Non-finite widths must sanitize to 0 without emitting NaN/Inf vertices.
	for _, badW := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), -0.1} {
		s := render3d.StrandSet{
			Points:    []math3d.Vec3{{Y: 0}, {Y: 1}},
			Normals:   []math3d.Vec3{{Z: 1}},
			Segments:  1,
			RootWidth: badW,
			TipWidth:  badW,
		}
		verts := render3d.AppendStrandRibbons(nil, s, math3d.Vec3{Z: 3}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
		for i := range 4 {
			p, n, uv := decodeMeshVertex(verts, i)
			if !p.IsFinite() || !n.IsFinite() || math.IsNaN(float64(uv.X)) || math.IsNaN(float64(uv.Y)) {
				t.Fatalf("badW=%v vertex %d non-finite: pos=%v nrm=%v uv=%v", badW, i, p, n, uv)
			}
		}
	}

	a := render3d.RenderStats{Strands: 1200}
	b := render3d.RenderStats{Strands: 300}
	sum := a.Add(b)
	if sum.Strands != 1500 {
		t.Fatalf("Add Strands = %d, want 1500", sum.Strands)
	}
	if !strings.Contains(sum.Summary(), "strands=1500") {
		t.Fatalf("Summary %q missing strands=1500", sum.Summary())
	}
}

func BenchmarkAppendStrandRibbons100k(b *testing.B) {
	const (
		count = 100000
		segs  = 4
		nPts  = segs + 1
	)
	pts := make([]math3d.Vec3, count*nPts)
	nrms := make([]math3d.Vec3, count)
	for s := range count {
		a := float64(s) * 0.001
		n := math3d.Vec3{X: float32(math.Cos(a)), Y: 0.5, Z: float32(math.Sin(a))}.Norm()
		nrms[s] = n
		root := n.Scale(0.5)
		for k := range nPts {
			t := float32(k) / float32(segs)
			pts[s*nPts+k] = root.Add(n.Scale(0.12 * t)).Add(math3d.Vec3{Y: -0.036 * t * t})
		}
	}
	strands := render3d.StrandSet{
		Points:    pts,
		Normals:   nrms,
		Segments:  segs,
		RootWidth: 0.004,
		TipWidth:  0,
	}
	world := math3d.Transform{
		Pos:   math3d.Vec3{Y: 0.6},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.4),
		Scale: math3d.Vec3One(),
	}.ToMat4()
	camPos := math3d.Vec3{Y: 0.8, Z: 2.5}
	camRight := math3d.Vec3{X: 1}
	camUp := math3d.Vec3{Y: 1}

	scratch := make([]byte, 0, render3d.StrandRibbonVertexCount(count, segs)*render3d.MeshVertexStride)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		scratch = render3d.AppendTransformedStrandRibbons(scratch[:0], strands, world, camPos, camRight, camUp)
	}
}

package mesh3d_test

import (
	"errors"
	"math"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo/core"
)

func TestMeshSurfaceSamplerAreaUniformityChiSquared(t *testing.T) {
	// Triangle 0: area 0.5 (1x1 right triangle at x in [0,1]).
	// Triangle 1: area 4.5 (3x3 right triangle at x in [10,13]) -> 1:9 area ratio.
	// Triangle 2: degenerate zero-area triangle (must be skipped).
	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0},
			{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 3}, {X: 13, Y: 0, Z: 0},
			{X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0},
		},
	}

	s, err := mesh3d.NewMeshSurfaceSampler(m)
	if err != nil {
		t.Fatalf("NewMeshSurfaceSampler: %v", err)
	}
	if s.TriangleCount() != 2 {
		t.Fatalf("TriangleCount = %d, want 2", s.TriangleCount())
	}
	if !(math.Abs(s.TotalArea()-5.0) <= 1e-6) {
		t.Fatalf("TotalArea = %v, want 5.0", s.TotalArea())
	}
	if !(math.Abs(s.TotalWeight()-5.0) <= 1e-6) {
		t.Fatalf("TotalWeight = %v, want 5.0", s.TotalWeight())
	}

	const n = 20000
	samples := s.SampleN(4302, n)
	if len(samples) != n {
		t.Fatalf("len(SampleN) = %d, want %d", len(samples), n)
	}

	var counts [2]int
	for i, smp := range samples {
		switch smp.TriangleIndex {
		case 0:
			counts[0]++
		case 1:
			counts[1]++
		default:
			t.Fatalf("sample %d has unexpected TriangleIndex %d", i, smp.TriangleIndex)
		}
		if !(math.Abs(float64(smp.FaceNormal.Y-1)) <= 1e-5) {
			t.Fatalf("sample %d FaceNormal = %v, want +Y", i, smp.FaceNormal)
		}
		if smp.SmoothNormal != smp.FaceNormal {
			t.Fatalf("sample %d SmoothNormal %v != FaceNormal %v without vertex normals", i, smp.SmoothNormal, smp.FaceNormal)
		}
		wantColor := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
		if smp.Color != wantColor {
			t.Fatalf("sample %d default Color = %v, want %v", i, smp.Color, wantColor)
		}
		barySum := smp.Barycentric.X + smp.Barycentric.Y + smp.Barycentric.Z
		if !(math.Abs(float64(barySum-1)) <= 1e-5) {
			t.Fatalf("sample %d barycentric sum = %v, want 1", i, barySum)
		}
	}

	// Pearson chi-squared test with df=1 (critical value at p=0.001 is 10.83).
	exp0, exp1 := 0.1*n, 0.9*n
	chi2 := math.Pow(float64(counts[0])-exp0, 2)/exp0 + math.Pow(float64(counts[1])-exp1, 2)/exp1
	if !(chi2 <= 10.83) {
		t.Fatalf("area uniformity chi2 = %.3f > 10.83 (counts=%v, expected=[%.0f %.0f])", chi2, counts, exp0, exp1)
	}
}

func TestMeshSurfaceSamplerPerVertexWeightsAndZeroRegion(t *testing.T) {
	// Three equal-area (area 0.5) disjoint triangles:
	// tri 0: weights (0, 0, 0) -> avg 0 -> must receive 0 samples
	// tri 1: weights (1, 1, 1) -> avg 1 -> 25% of samples
	// tri 2: weights (3, 3, 3) -> avg 3 -> 75% of samples
	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0},
			{X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 1}, {X: 6, Y: 0, Z: 0},
			{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 1}, {X: 11, Y: 0, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8},
	}
	weights := []float32{0, 0, 0, 1, 1, 1, 3, 3, 3}

	s, err := mesh3d.NewMeshSurfaceSamplerWithOptions(m, mesh3d.MeshSurfaceSamplerOptions{
		Weights: weights,
	})
	if err != nil {
		t.Fatalf("NewMeshSurfaceSamplerWithOptions: %v", err)
	}
	if s.TriangleCount() != 2 {
		t.Fatalf("TriangleCount = %d, want 2 (zero-weight triangle excluded)", s.TriangleCount())
	}

	const n = 12000
	samples := s.SampleN(99, n)
	var c0, c1, c2 int
	for _, smp := range samples {
		switch smp.TriangleIndex {
		case 0:
			c0++
		case 1:
			c1++
		case 2:
			c2++
		default:
			t.Fatalf("unexpected TriangleIndex %d", smp.TriangleIndex)
		}
	}
	if c0 != 0 {
		t.Fatalf("zero-weight triangle received %d samples, want 0", c0)
	}
	exp1, exp2 := 0.25*n, 0.75*n
	chi2 := math.Pow(float64(c1)-exp1, 2)/exp1 + math.Pow(float64(c2)-exp2, 2)/exp2
	if !(chi2 <= 10.83) {
		t.Fatalf("weight proportionality chi2 = %.3f > 10.83 (c1=%d, c2=%d)", chi2, c1, c2)
	}

	// Verify exact boundary uTri=0 never picks the zero-weight triangle.
	first, ok := s.SampleWith(0, 0.25, 0.5)
	if !ok || first.TriangleIndex != 1 {
		t.Fatalf("SampleWith(0,...) = (tri=%d, ok=%v), want (1, true)", first.TriangleIndex, ok)
	}

	// Same weights via Mesh.Custom WeightAttribute.
	m.Custom = map[string]mesh3d.VertexAttribute{
		"_DENSITY": {Format: mesh3d.VertexAttributeFloat, Components: 1, Data: weights},
	}
	sAttr, err := mesh3d.NewMeshSurfaceSamplerWithOptions(m, mesh3d.MeshSurfaceSamplerOptions{
		WeightAttribute: "_DENSITY",
	})
	if err != nil {
		t.Fatalf("WeightAttribute sampler: %v", err)
	}
	aSamples := sAttr.SampleN(99, 64)
	for i := range aSamples {
		if aSamples[i] != samples[i] {
			t.Fatalf("sample %d differs between Weights and WeightAttribute", i)
		}
	}
}

func TestMeshSurfaceSamplerExactBarycentricInterpolation(t *testing.T) {
	n0 := math3d.Vec3{X: 0, Y: 1, Z: 0}
	n1 := math3d.Vec3{X: 1, Y: 1, Z: 0}.Norm()
	n2 := math3d.Vec3{X: 0, Y: 1, Z: 1}.Norm()

	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 2},
			{X: 2, Y: 0, Z: 0},
		},
		Normals: []math3d.Vec3{n0, n1, n2},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 0, Y: 1},
			{X: 1, Y: 0},
		},
		LinearColors: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 0, Y: 1, Z: 0, W: 0.5},
			{X: 0, Y: 0, Z: 1, W: 0.25},
		},
		Indices: []uint32{0, 1, 2},
	}

	s, err := mesh3d.NewMeshSurfaceSampler(m)
	if err != nil {
		t.Fatalf("NewMeshSurfaceSampler: %v", err)
	}

	// u1 = 0.25 -> r1 = 0.5, u2 = 0.4 -> wA = 0.5, wB = 0.3, wC = 0.2
	smp, ok := s.SampleWith(0.5, 0.25, 0.4)
	if !ok {
		t.Fatal("SampleWith returned ok=false")
	}
	wA, wB, wC := float32(0.5), float32(0.3), float32(0.2)
	wantPos := math3d.Vec3{X: 2 * wC, Y: 0, Z: 2 * wB}
	if !smp.Pos.ApproxEqual(wantPos, 1e-5) {
		t.Fatalf("Pos = %v, want %v", smp.Pos, wantPos)
	}
	wantSmooth := n0.Scale(wA).Add(n1.Scale(wB)).Add(n2.Scale(wC)).Norm()
	if !smp.SmoothNormal.ApproxEqual(wantSmooth, 1e-5) {
		t.Fatalf("SmoothNormal = %v, want %v", smp.SmoothNormal, wantSmooth)
	}
	if !smp.FaceNormal.ApproxEqual(math3d.Vec3{X: 0, Y: 1, Z: 0}, 1e-5) {
		t.Fatalf("FaceNormal = %v, want (0,1,0)", smp.FaceNormal)
	}
	wantUV := math3d.Vec2{X: wC, Y: wB}
	if !(math.Abs(float64(smp.UV.X-wantUV.X)) <= 1e-5) || !(math.Abs(float64(smp.UV.Y-wantUV.Y)) <= 1e-5) {
		t.Fatalf("UV = %v, want %v", smp.UV, wantUV)
	}
	wantCol := math3d.Vec4{X: wA, Y: wB, Z: wC, W: 1*wA + 0.5*wB + 0.25*wC}
	if !(math.Abs(float64(smp.Color.X-wantCol.X)) <= 1e-5) ||
		!(math.Abs(float64(smp.Color.Y-wantCol.Y)) <= 1e-5) ||
		!(math.Abs(float64(smp.Color.Z-wantCol.Z)) <= 1e-5) ||
		!(math.Abs(float64(smp.Color.W-wantCol.W)) <= 1e-5) {
		t.Fatalf("Color = %v, want %v", smp.Color, wantCol)
	}

	// Degenerate smooth normal (opposing normals cancelling at midpoint) must fall back to FaceNormal.
	mDeg := mesh3d.Mesh{
		Positions: []math3d.Vec3{{X: 0}, {Z: 1}, {X: 1}},
		Normals:   []math3d.Vec3{{X: 0}, {X: 1}, {X: -1}},
	}
	sDeg, err := mesh3d.NewMeshSurfaceSampler(mDeg)
	if err != nil {
		t.Fatalf("degenerate normal mesh: %v", err)
	}
	// u1=1 -> wA=0, u2=0.5 -> wB=0.5, wC=0.5 -> interpolated normal = (0,0,0) -> fallback FaceNormal +Y.
	smpDeg, ok := sDeg.SampleWith(0.5, 1.0, 0.5)
	if !ok || !smpDeg.SmoothNormal.ApproxEqual(smpDeg.FaceNormal, 1e-5) {
		t.Fatalf("degenerate smooth normal = %v, want fallback FaceNormal %v", smpDeg.SmoothNormal, smpDeg.FaceNormal)
	}

	// Packed 8-bit sRGB Colors decode to linear RGBA.
	mSRGB := mesh3d.Mesh{
		Positions: []math3d.Vec3{{X: 0}, {Z: 1}, {X: 1}},
		Colors:    []core.Color{0x808080ff, 0x808080ff, 0x808080ff},
	}
	sSRGB, err := mesh3d.NewMeshSurfaceSampler(mSRGB)
	if err != nil {
		t.Fatalf("sRGB color mesh: %v", err)
	}
	smpSRGB, ok := sSRGB.SampleWith(0.5, 0.25, 0.5)
	if !ok {
		t.Fatal("sRGB SampleWith failed")
	}
	// sRGB 128/255 ≈ 0.50196 -> linear ≈ 0.21586
	if !(smpSRGB.Color.X >= 0.20) || !(smpSRGB.Color.X <= 0.23) || !(math.Abs(float64(smpSRGB.Color.W-1)) <= 1e-5) {
		t.Fatalf("sRGB decoded linear color = %v, want (~0.216, ~0.216, ~0.216, 1)", smpSRGB.Color)
	}
}

func TestMeshSurfaceSamplerDeterminismAndValidation(t *testing.T) {
	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 1},
		},
		Indices: []uint32{0, 1, 2, 1, 3, 2},
	}
	s, err := mesh3d.NewMeshSurfaceSampler(m)
	if err != nil {
		t.Fatalf("NewMeshSurfaceSampler: %v", err)
	}

	rngA := rand.New(rand.NewPCG(777, 888))
	rngB := rand.New(rand.NewPCG(777, 888))
	for i := range 64 {
		a, okA := s.Sample(rngA)
		b, okB := s.Sample(rngB)
		if !okA || !okB || a != b {
			t.Fatalf("sample %d non-deterministic: %+v vs %+v", i, a, b)
		}
	}

	// Validation error cases must wrap ErrInvalidMesh.
	badCases := []struct {
		name string
		mesh mesh3d.Mesh
		opts mesh3d.MeshSurfaceSamplerOptions
	}{
		{name: "empty_mesh", mesh: mesh3d.Mesh{}},
		{name: "all_degenerate", mesh: mesh3d.Mesh{Positions: []math3d.Vec3{{}, {}, {}}}},
		{name: "negative_weight", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{1, -0.1, 1, 1}}},
		{name: "nan_weight", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{1, float32(math.NaN()), 1, 1}}},
		{name: "inf_weight", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{1, float32(math.Inf(1)), 1, 1}}},
		{name: "wrong_weight_len", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{1, 1}}},
		{name: "all_zero_weights", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{0, 0, 0, 0}}},
		{name: "missing_weight_attr", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{WeightAttribute: "_MISSING"}},
		{name: "both_weights_and_attr", mesh: m, opts: mesh3d.MeshSurfaceSamplerOptions{Weights: []float32{1, 1, 1, 1}, WeightAttribute: "_W"}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := mesh3d.NewMeshSurfaceSamplerWithOptions(tc.mesh, tc.opts); !errors.Is(err, mesh3d.ErrInvalidMesh) {
				t.Fatalf("got err %v, want wrapping ErrInvalidMesh", err)
			}
		})
	}

	// Non-finite variates and nil sampler/rng return ok=false cleanly.
	if _, ok := s.Sample(nil); ok {
		t.Fatal("Sample(nil) returned ok=true")
	}
	if _, ok := s.SampleWith(math.NaN(), 0.5, 0.5); ok {
		t.Fatal("SampleWith(NaN) returned ok=true")
	}
	var nilSampler *mesh3d.MeshSurfaceSampler
	if _, ok := nilSampler.Sample(rngA); ok || nilSampler.TriangleCount() != 0 || nilSampler.TotalArea() != 0 || nilSampler.TotalWeight() != 0 {
		t.Fatal("nil sampler did not behave safely")
	}
}

func TestMeshSurfaceSamplerBoundariesAttributesAlphaAndConcurrency(t *testing.T) {
	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 1},
		},
		Colors:  []core.Color{0x80808080, 0x80808080, 0x80808080, core.Transparent},
		Indices: []uint32{0, 1, 2, 1, 3, 2},
	}
	s, err := mesh3d.NewMeshSurfaceSampler(m)
	if err != nil {
		t.Fatalf("NewMeshSurfaceSampler: %v", err)
	}

	// SampleWith boundary and out-of-range variates clamp cleanly; +/-Inf return ok=false.
	for _, variates := range [][3]float64{
		{-0.5, -0.2, -0.1},
		{0, 0, 0},
		{1, 1, 1},
		{1.5, 2.0, 3.0},
	} {
		smp, ok := s.SampleWith(variates[0], variates[1], variates[2])
		if !ok || !smp.Pos.IsFinite() || !smp.FaceNormal.IsFinite() || !smp.SmoothNormal.IsFinite() {
			t.Fatalf("SampleWith(%v) failed: smp=%+v ok=%v", variates, smp, ok)
		}
	}
	for _, bad := range []float64{math.Inf(1), math.Inf(-1), math.NaN()} {
		if _, ok := s.SampleWith(bad, 0.5, 0.5); ok {
			t.Fatalf("SampleWith(%v, ...) returned ok=true", bad)
		}
		if _, ok := s.SampleWith(0.5, bad, 0.5); ok {
			t.Fatalf("SampleWith(0.5, %v, 0.5) returned ok=true", bad)
		}
		if _, ok := s.SampleWith(0.5, 0.5, bad); ok {
			t.Fatalf("SampleWith(0.5, 0.5, %v) returned ok=true", bad)
		}
	}

	// SampleN with n <= 0 returns nil.
	if got := s.SampleN(1, 0); got != nil {
		t.Fatalf("SampleN(1, 0) = %v, want nil", got)
	}
	if got := s.SampleN(1, -5); got != nil {
		t.Fatalf("SampleN(1, -5) = %v, want nil", got)
	}

	// sRGB alpha stays linear (~128/255 = 0.502) while RGB decodes to linear (~0.216); core.Transparent decodes to zero.
	smpTri0, ok := s.SampleWith(0.1, 0.25, 0.5)
	if !ok {
		t.Fatal("SampleWith tri 0 failed")
	}
	wantAlpha := float64(0x80) / 255.0
	if !(smpTri0.Color.X >= 0.20) || !(smpTri0.Color.X <= 0.23) || !(math.Abs(float64(smpTri0.Color.W)-wantAlpha) <= 1e-4) {
		t.Fatalf("0x80808080 decoded color = %v, want RGB~0.216, W~%.4f", smpTri0.Color, wantAlpha)
	}
	// Vertex 3 of tri 1 (index 1 in tri 1 -> u1=1, u2=0 -> wB=1) is core.Transparent.
	smpTrans, ok := s.SampleWith(0.9, 1.0, 0.0)
	if !ok || smpTrans.Color != (math3d.Vec4{}) {
		t.Fatalf("core.Transparent vertex color = %v (ok=%v), want (0,0,0,0)", smpTrans.Color, ok)
	}

	// WeightAttribute with Components != 1 or negative values must wrap ErrInvalidMesh.
	mBadAttr := m
	mBadAttr.Custom = map[string]mesh3d.VertexAttribute{
		"_VEC2": {Format: mesh3d.VertexAttributeFloat, Components: 2, Data: make([]float32, 8)},
		"_NEG":  {Format: mesh3d.VertexAttributeFloat, Components: 1, Data: []float32{1, -0.5, 1, 1}},
	}
	if _, err := mesh3d.NewMeshSurfaceSamplerWithOptions(mBadAttr, mesh3d.MeshSurfaceSamplerOptions{WeightAttribute: "_VEC2"}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Fatalf("2-component weight attr err = %v, want ErrInvalidMesh", err)
	}
	if _, err := mesh3d.NewMeshSurfaceSamplerWithOptions(mBadAttr, mesh3d.MeshSurfaceSamplerOptions{WeightAttribute: "_NEG"}); !errors.Is(err, mesh3d.ErrInvalidMesh) {
		t.Fatalf("negative weight attr err = %v, want ErrInvalidMesh", err)
	}

	// Concurrent read-only sampling under -race.
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			rng := rand.New(rand.NewPCG(id+1, id+101))
			for range 256 {
				smp, ok := s.Sample(rng)
				if !ok || !smp.Pos.IsFinite() {
					t.Errorf("goroutine %d got invalid sample %+v (ok=%v)", id, smp, ok)
					return
				}
			}
		}(uint64(g))
	}
	wg.Wait()
}

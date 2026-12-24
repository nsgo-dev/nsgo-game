package lightbake_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// assertNoChartOverlapAndPadding checks that every chart rect lies inside [padding, W-padding] x [padding, H-padding]
// and every pair of distinct chart rects is separated by at least padding texels horizontally or vertically.
func assertNoChartOverlapAndPadding(t *testing.T, name string, res lightbake.UnwrapResult, padding int) {
	t.Helper()
	if len(res.Charts) == 0 {
		t.Fatalf("%s: expected at least 1 chart", name)
	}
	for i, c := range res.Charts {
		rc := c.Rect
		if rc.W <= 0 || rc.H <= 0 {
			t.Fatalf("%s: chart %d has non-positive rect %+v", name, i, rc)
		}
		if rc.X < padding || rc.Y < padding || rc.X+rc.W > res.Width-padding || rc.Y+rc.H > res.Height-padding {
			t.Errorf("%s: chart %d rect %+v violates border padding %d inside %dx%d", name, i, rc, padding, res.Width, res.Height)
		}
		for j := i + 1; j < len(res.Charts); j++ {
			o := res.Charts[j].Rect
			sepX := rc.X+rc.W+padding <= o.X || o.X+o.W+padding <= rc.X
			sepY := rc.Y+rc.H+padding <= o.Y || o.Y+o.H+padding <= rc.Y
			if !sepX && !sepY {
				t.Errorf("%s: charts %d (%+v) and %d (%+v) violate padding %d (overlap or too close)", name, i, rc, j, o, padding)
			}
		}
	}
	for i, uv := range res.UV2 {
		if math.IsNaN(float64(uv.X)) || math.IsNaN(float64(uv.Y)) || !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
			t.Fatalf("%s: UV2[%d] = %v out of [0, 1]", name, i, uv)
		}
	}
}

func TestUV2UnwrapNoOverlapAndPaddingRespected(t *testing.T) {
	const padding = 3
	shapes := []string{"box", "plane", "sphere", "cylinder", "capsule"}
	for _, shape := range shapes {
		t.Run(shape, func(t *testing.T) {
			m, err := scenemodel.PrimitiveMesh(shape)
			if err != nil {
				t.Fatalf("PrimitiveMesh(%s): %v", shape, err)
			}
			world := math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2})
			res1, err := lightbake.UnwrapMesh(m, world, 8, padding, 256)
			if err != nil {
				t.Fatalf("UnwrapMesh(%s): %v", shape, err)
			}
			assertNoChartOverlapAndPadding(t, shape, res1, padding)

			// Determinism: a second run must produce bit-identical UV2s and chart rects.
			res2, err := lightbake.UnwrapMesh(m, world, 8, padding, 256)
			if err != nil {
				t.Fatalf("UnwrapMesh(%s) second: %v", shape, err)
			}
			if res1.Width != res2.Width || res1.Height != res2.Height || res1.PerCorner != res2.PerCorner {
				t.Fatalf("%s: non-deterministic grid/PerCorner", shape)
			}
			if !slices.Equal(res1.UV2, res2.UV2) {
				t.Fatalf("%s: UV2 output is not deterministic", shape)
			}
			if len(res1.Charts) != len(res2.Charts) {
				t.Fatalf("%s: chart count mismatch %d vs %d", shape, len(res1.Charts), len(res2.Charts))
			}
			for i := range res1.Charts {
				if res1.Charts[i].Rect != res2.Charts[i].Rect {
					t.Fatalf("%s: chart %d rect mismatch %+v vs %+v", shape, i, res1.Charts[i].Rect, res2.Charts[i].Rect)
				}
			}
		})
	}
}

func TestUV2UnwrapSharedVertexCubeSplitsSeams(t *testing.T) {
	// 8-vertex indexed cube where every corner vertex is shared by 3 perpendicular faces -> must split seams (PerCorner=true).
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: -1}, {X: 1, Y: -1, Z: -1}, {X: 1, Y: 1, Z: -1}, {X: -1, Y: 1, Z: -1},
			{X: -1, Y: -1, Z: 1}, {X: 1, Y: -1, Z: 1}, {X: 1, Y: 1, Z: 1}, {X: -1, Y: 1, Z: 1},
		},
		Indices: []uint32{
			4, 5, 6, 4, 6, 7, // +Z
			1, 0, 3, 1, 3, 2, // -Z
			5, 1, 2, 5, 2, 6, // +X
			0, 4, 7, 0, 7, 3, // -X
			7, 6, 2, 7, 2, 3, // +Y
			0, 1, 5, 0, 5, 4, // -Y
		},
	}
	res, err := lightbake.UnwrapMesh(m, math3d.Mat4Identity(), 8, 2, 128)
	if err != nil {
		t.Fatalf("UnwrapMesh: %v", err)
	}
	if !res.PerCorner {
		t.Fatalf("expected PerCorner=true for 8-vertex shared cube, got false")
	}
	if len(res.UV2) != len(m.Indices) {
		t.Fatalf("len(UV2) = %d, want %d", len(res.UV2), len(m.Indices))
	}
	if len(res.Charts) != 6 {
		t.Fatalf("expected 6 face charts for cube, got %d", len(res.Charts))
	}
	assertNoChartOverlapAndPadding(t, "shared-cube", res, 2)
}

func TestBakeValidationBoundsPathConfinementAndNonSquareSamples(t *testing.T) {
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 1}, {X: 1, Y: 0, Z: -1}, {X: -1, Y: 0, Z: -1}},
		Normals:   []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1}},
		UV2s:      []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{{
			Object:   "floor",
			Mesh:     quad,
			World:    math3d.Mat4Identity(),
			Material: lightbake.Material{BaseColor: math3d.Vec3One(), Roughness: 1},
			HasUV2:   true,
		}},
		Sky: lightbake.Sky{Enabled: true, SolidColor: math3d.Vec3One(), Intensity: 1},
	}

	nan32 := float32(math.NaN())
	inf32 := float32(math.Inf(1))
	badOpts := []struct {
		name string
		mod  func(*lightbake.Options)
	}{
		{"nan_tpu", func(o *lightbake.Options) { o.TexelsPerUnit = nan32 }},
		{"inf_tpu", func(o *lightbake.Options) { o.TexelsPerUnit = inf32 }},
		{"nan_ao_radius", func(o *lightbake.Options) { o.AORadius = nan32 }},
		{"nan_ao_strength", func(o *lightbake.Options) { o.AOStrength = nan32 }},
		{"neg_ao_samples", func(o *lightbake.Options) { o.AOSamples = -1 }},
		{"nan_rgbm", func(o *lightbake.Options) { o.RGBMMaxRange = nan32 }},
		{"neg_denoise_iters", func(o *lightbake.Options) { o.DenoiseIterations = -1 }},
		{"huge_denoise_iters", func(o *lightbake.Options) { o.DenoiseIterations = 32 }},
		{"huge_dilation", func(o *lightbake.Options) { o.Dilation = 500 }},
		{"huge_samples", func(o *lightbake.Options) { o.Samples = 1 << 20 }},
		{"huge_bounces", func(o *lightbake.Options) { o.Bounces = 64 }},
		{"overflow_probe_counts", func(o *lightbake.Options) { o.ProbeCounts = [3]int{1000, 1000, 1000} }},
	}
	for _, tc := range badOpts {
		opts := lightbake.DefaultOptions()
		opts.Resolution = 16
		opts.Samples = 4
		tc.mod(&opts)
		if _, err := lightbake.Bake(scene, opts); err == nil {
			t.Errorf("Bake(%s): expected error, got nil", tc.name)
		}
	}

	// Invalid mesh with HasUV2=true must fail validation cleanly instead of panicking.
	badMeshScene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{{
			Object: "bad",
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
				UV2s:      []math3d.Vec2{{}, {X: 1}, {Y: 1}},
				Indices:   []uint32{0, 1, 99},
			},
			HasUV2: true,
		}},
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 16
	opts.Samples = 4
	if _, err := lightbake.Bake(badMeshScene, opts); err == nil {
		t.Error("expected error for out-of-range mesh index with HasUV2=true")
	}

	// Non-finite world transform in UnwrapMesh must fail cleanly.
	nanWorld := math3d.Mat4Identity()
	nanWorld[12] = nan32
	if _, err := lightbake.UnwrapMesh(quad, nanWorld, 8, 2, 64); err == nil {
		t.Error("expected error for NaN world transform in UnwrapMesh")
	}

	// Non-square sample count (Samples=10) must be unbiased on a uniform sky and deterministic across worker counts.
	nsOpts := lightbake.Options{
		Resolution:    32,
		TexelsPerUnit: 8,
		Padding:       2,
		Samples:       10,
		Bounces:       1,
		Denoise:       lightbake.DenoiseNone,
		Dilation:      1,
		Seed:          17,
		Workers:       4,
	}
	res4, err := lightbake.Bake(scene, nsOpts)
	if err != nil {
		t.Fatalf("Bake non-square samples (4 workers): %v", err)
	}
	nsOpts1 := nsOpts
	nsOpts1.Workers = 1
	res1, err := lightbake.Bake(scene, nsOpts1)
	if err != nil {
		t.Fatalf("Bake non-square samples (1 worker): %v", err)
	}
	if !slices.Equal(res4.Atlases[0].Irradiance, res1.Atlases[0].Irradiance) {
		t.Fatal("non-square sample bake is not deterministic across worker counts")
	}
	// Uniform white sky (L=1) over open horizontal quad must yield irradiance/pi == (1, 1, 1).
	bo := res4.Objects[0]
	a := &res4.Atlases[bo.AtlasIndex]
	cx := int((0.5*bo.Scale[0] + bo.Offset[0]) * float32(a.Width))
	cy := int((0.5*bo.Scale[1] + bo.Offset[1]) * float32(a.Height))
	got := a.Irradiance[cy*a.Width+cx]
	if !(math.Abs(float64(got.X-1)) <= 1e-3) || !(math.Abs(float64(got.Y-1)) <= 1e-3) || !(math.Abs(float64(got.Z-1)) <= 1e-3) {
		t.Errorf("open sky irradiance with Samples=10 = %v, want (1, 1, 1)", got)
	}
}

// makeSmoothSurfaceGrid builds a gently curved N x N quad grid (2*N*N triangles)
// whose normals stay within ~10 degrees of +Y, so UnwrapMesh grows a single chart.
func makeSmoothSurfaceGrid(n int) render3d.Mesh {
	vertsPerSide := n + 1
	positions := make([]math3d.Vec3, vertsPerSide*vertsPerSide)
	inv := float64(10) / float64(n)
	for iz := range vertsPerSide {
		z := float64(iz) * inv
		cz := math.Cos(z * 0.5)
		for ix := range vertsPerSide {
			x := float64(ix) * inv
			y := 0.25 * math.Sin(x*0.5) * cz
			positions[iz*vertsPerSide+ix] = math3d.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
		}
	}
	indices := make([]uint32, 0, n*n*6)
	for iz := range n {
		for ix := range n {
			i00 := uint32(iz*vertsPerSide + ix)
			i10 := i00 + 1
			i01 := i00 + uint32(vertsPerSide)
			i11 := i01 + 1
			indices = append(indices, i00, i01, i10, i10, i01, i11)
		}
	}
	return render3d.Mesh{Positions: positions, Indices: indices}
}

func TestUV2UnwrapLargeSmoothMesh(t *testing.T) {
	// 128x128 quads = 32,768 triangles in a single chart; quadratic overlap checks
	// previously took ~1.85 s here, whereas the spatial hash finishes in tens of milliseconds.
	m := makeSmoothSurfaceGrid(128)
	res, err := lightbake.UnwrapMesh(m, math3d.Mat4Identity(), 8, 2, 512)
	if err != nil {
		t.Fatalf("UnwrapMesh(32k): %v", err)
	}
	if len(res.Charts) != 1 {
		t.Fatalf("expected 1 chart for smooth surface grid, got %d", len(res.Charts))
	}
	if len(res.Charts[0].Triangles) != 128*128*2 {
		t.Fatalf("chart triangle count = %d, want %d", len(res.Charts[0].Triangles), 128*128*2)
	}
	if res.PerCorner {
		t.Fatal("expected PerCorner=false for single-chart indexed grid")
	}
	assertNoChartOverlapAndPadding(t, "smooth-32k", res, 2)
}

func BenchmarkUnwrapMeshSmoothChart(b *testing.B) {
	sizes := []struct {
		name string
		n    int
	}{
		{"2k_tris", 32},
		{"8k_tris", 64},
		{"32k_tris", 128},
		{"64k_tris", 180},
	}
	for _, tc := range sizes {
		m := makeSmoothSurfaceGrid(tc.n)
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				res, err := lightbake.UnwrapMesh(m, math3d.Mat4Identity(), 8, 2, 512)
				if err != nil {
					b.Fatal(err)
				}
				if len(res.Charts) != 1 {
					b.Fatalf("expected 1 chart, got %d", len(res.Charts))
				}
			}
		})
	}
}

// TestUV2UnwrapIndependentOfMeshScale checks that a mesh unwraps to the same charts and layout at any unit scale once texelsPerUnit is scaled inversely, so a millimetre-sized part is not cut into a chart per triangle (#3887).
func TestUV2UnwrapIndependentOfMeshScale(t *testing.T) {
	sphere, err := scenemodel.PrimitiveMesh("sphere")
	if err != nil {
		t.Fatalf("PrimitiveMesh(sphere): %v", err)
	}
	meshes := []struct {
		name   string
		mesh   render3d.Mesh
		charts int
	}{
		{"grid", makeSmoothSurfaceGrid(32), 1},
		{"sphere", sphere, 0},
	}
	for _, tc := range meshes {
		t.Run(tc.name, func(t *testing.T) {
			var want lightbake.UnwrapResult
			for i, s := range []float32{1, 0.01, 0.001} {
				world := math3d.Scale(math3d.Vec3{X: s, Y: s, Z: s})
				got, err := lightbake.UnwrapMesh(tc.mesh, world, 8/s, 2, 512)
				if err != nil {
					t.Fatalf("UnwrapMesh at scale %v: %v", s, err)
				}
				assertNoChartOverlapAndPadding(t, tc.name, got, 2)
				if i == 0 {
					want = got
					if tc.charts > 0 && len(got.Charts) != tc.charts {
						t.Fatalf("got %d charts, want %d", len(got.Charts), tc.charts)
					}
					continue
				}
				if got.Width != want.Width || got.Height != want.Height || got.PerCorner != want.PerCorner || len(got.Charts) != len(want.Charts) {
					t.Fatalf("scale %v: %dx%d, %d charts, PerCorner %v; scale 1: %dx%d, %d charts, PerCorner %v", s, got.Width, got.Height, len(got.Charts), got.PerCorner, want.Width, want.Height, len(want.Charts), want.PerCorner)
				}
				for c := range got.Charts {
					if got.Charts[c].Rect != want.Charts[c].Rect || !slices.Equal(got.Charts[c].Triangles, want.Charts[c].Triangles) {
						t.Fatalf("scale %v: chart %d is %+v with %d triangles, at scale 1 %+v with %d", s, c, got.Charts[c].Rect, len(got.Charts[c].Triangles), want.Charts[c].Rect, len(want.Charts[c].Triangles))
					}
				}
				for v := range got.UV2 {
					if d := got.UV2[v].Sub(want.UV2[v]); !(math.Abs(float64(d.X)) <= 1e-4) || !(math.Abs(float64(d.Y)) <= 1e-4) {
						t.Fatalf("scale %v: UV2[%d] = %v, at scale 1 %v", s, v, got.UV2[v], want.UV2[v])
					}
				}
			}
		})
	}
}

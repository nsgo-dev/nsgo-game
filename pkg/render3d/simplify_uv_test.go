package render3d

import (
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// uvMapping gives the UV a chart has at x, z.
type uvMapping func(x, z float64) (u, v float64)

// makeChartedSheet builds an n by n grid of unit cells. chart picks the chart of the cell with the given center, and a vertex is shared by all charts that map it to one UV.
func makeChartedSheet(n int, height func(x, z float64) float64, charts []uvMapping, chart func(x, z float64) int) Mesh {
	var m Mesh
	ids := make(map[[4]float64]uint32)
	for i := range n {
		for j := range n {
			uv := charts[chart(float64(i)+0.5, float64(j)+0.5)]
			var q [4]uint32
			for k, c := range [4][2]int{{0, 0}, {0, 1}, {1, 1}, {1, 0}} {
				x, z := float64(i+c[0]), float64(j+c[1])
				u, v := uv(x, z)
				key := [4]float64{x, z, u, v}
				id, ok := ids[key]
				if !ok {
					id = uint32(len(m.Positions))
					ids[key] = id
					m.Positions = append(m.Positions, math3d.Vec3{X: float32(x), Y: float32(height(x, z)), Z: float32(z)})
					m.UVs = append(m.UVs, math3d.Vec2{X: float32(u), Y: float32(v)})
				}
				q[k] = id
			}
			m.Indices = append(m.Indices, q[0], q[1], q[2], q[0], q[2], q[3])
		}
	}
	return m
}

// worstSlide returns how far, in cells of the source grid, the picture is off at the center of any triangle.
func worstSlide(m Mesh, charts []uvMapping, chart func(x, z float64) int) (worst float64) {
	for i := 0; i+2 < len(m.Indices); i += 3 {
		var x, z, u, v float64
		for _, k := range m.Indices[i : i+3] {
			x += float64(m.Positions[k].X) / 3
			z += float64(m.Positions[k].Z) / 3
			u += float64(m.UVs[k].X) / 3
			v += float64(m.UVs[k].Y) / 3
		}
		wu, wv := charts[chart(x, z)](x, z)
		worst = max(worst, math.Hypot(u-wu, v-wv))
	}
	return worst
}

func flatGround(x, z float64) float64 { return 0 }

// seamCases are flat sheets of 16 by 16 cells whose seams end or meet inside.
var seamCases = []struct {
	name   string
	charts []uvMapping
	chart  func(x, z float64) int
}{
	{"corner", []uvMapping{plainUV, shiftedUV(40)}, quarter},
	{"slit", []uvMapping{plainUV, func(x, z float64) (float64, float64) { return x + 0.5*(8-z), z }}, quarter},
	{"wide slit", []uvMapping{plainUV, func(x, z float64) (float64, float64) { return x + 2.5*(8-z), z }}, quarter},
	{"three charts", []uvMapping{plainUV, shiftedUV(40), shiftedUV(80)}, func(x, z float64) int {
		switch {
		case x < 8:
			return 0
		case z < 8:
			return 1
		}
		return 2
	}},
}

func plainUV(x, z float64) (u, v float64) { return x, z }

func shiftedUV(d float64) uvMapping {
	return func(x, z float64) (u, v float64) { return x + d, z }
}

func quarter(x, z float64) int {
	if x > 8 && z < 8 {
		return 1
	}
	return 0
}

// TestSimplifyMeshSeamEnds checks that the picture stays where it is on the surface around the end of a seam and where seams meet, though every collapse on a flat sheet is free for the surface.
func TestSimplifyMeshSeamEnds(t *testing.T) {
	for _, tc := range seamCases {
		t.Run(tc.name, func(t *testing.T) {
			src := makeChartedSheet(16, flatGround, tc.charts, tc.chart)
			for _, target := range []int{256, 128, 64, 32, 24} {
				out, err := SimplifyMesh(src, SimplifyOptions{TargetTriangles: target})
				if err != nil {
					t.Fatal(err)
				}
				if got := len(out.Indices) / 3; got > target {
					t.Errorf("target %d: %d triangles", target, got)
				}
				if off := worstSlide(out, tc.charts, tc.chart); !(off <= 1) {
					t.Errorf("target %d: the picture is off by %.2f cells", target, off)
				}
			}
		})
	}
}

// TestSimplifyMeshAffineUVsCostNothing checks that a mapping which is affine across the surface changes nothing about which triangles are left, also in a sheet whose every edge is hard.
func TestSimplifyMeshAffineUVsCostNothing(t *testing.T) {
	tilted := func(x, z float64) float64 { return 0.3*x - 0.7*z }
	turned := func(x, z float64) (u, v float64) { return 3 + 0.11*x - 0.02*z, 0.05*x + 0.07*z - 1 }
	textured := makeChartedSheet(24, tilted, []uvMapping{turned}, func(x, z float64) int { return 0 })
	plain := textured
	plain.UVs = nil
	faceted := textured
	if err := faceted.GenerateNormals(false, 0); err != nil {
		t.Fatal(err)
	}
	// Give the triangles normals of their own, as those of a plane all agree.
	for i := range faceted.Normals {
		faceted.Normals[i] = math3d.Vec3{X: float32(i / 3 % 7), Y: 9, Z: float32(i / 3 % 5)}.Norm()
	}
	for _, target := range []int{600, 200, 50} {
		opts := SimplifyOptions{TargetTriangles: target, MaxError: 0.01}
		got, err := SimplifyMesh(textured, opts)
		if err != nil {
			t.Fatal(err)
		}
		want, err := SimplifyMesh(plain, opts)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Positions, want.Positions) || !slices.Equal(got.Indices, want.Indices) {
			t.Errorf("target %d: %d triangles with UVs differ from the %d without", target, len(got.Indices)/3, len(want.Indices)/3)
		}
		split, err := SimplifyMesh(faceted, opts)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(split.Indices) / 3; n > target {
			t.Errorf("target %d: the faceted sheet keeps %d triangles", target, n)
		}
		for _, m := range []Mesh{got, split} {
			for i, p := range m.Positions {
				u, v := turned(float64(p.X), float64(p.Z))
				if d := math.Hypot(float64(m.UVs[i].X)-u, float64(m.UVs[i].Y)-v); !(d < 1e-5) {
					t.Fatalf("target %d: UV %v at %v, want %v %v", target, m.UVs[i], p, u, v)
				}
			}
		}
	}
}

// TestSimplifyMeshBoundsSlide checks that MaxError bounds how far the picture slides on a surface that has no error of its own, and that no triangle turns over in the texture.
func TestSimplifyMeshBoundsSlide(t *testing.T) {
	warped := func(x, z float64) (u, v float64) { return x + 1.5*math.Sin(z*0.6), z + 1.2*math.Sin(x*0.5) }
	charts, chart := []uvMapping{warped}, func(x, z float64) int { return 0 }
	src := makeChartedSheet(32, flatGround, charts, chart)
	last := len(src.Indices) / 3
	for _, bound := range []float32{0.03, 0.1, 0.3} {
		out, err := SimplifyMesh(src, SimplifyOptions{TargetTriangles: 1, MaxError: bound})
		if err != nil {
			t.Fatal(err)
		}
		n := len(out.Indices) / 3
		if n >= last || n < 8 {
			t.Errorf("max error %v: %d triangles, want fewer than %d and more than the outline's", bound, n, last)
		}
		last = n
		if off := worstSlide(out, charts, chart); !(off <= 4*float64(bound)) {
			t.Errorf("max error %v: the picture is off by %.3f", bound, off)
		}
	}
	for _, target := range []int{500, 100, 30, 8} {
		out, err := SimplifyMesh(src, SimplifyOptions{TargetTriangles: target})
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i+2 < len(out.Indices); i += 3 {
			var uv [3][2]float64
			for k := range 3 {
				p := out.UVs[out.Indices[i+k]]
				uv[k] = [2]float64{float64(p.X), float64(p.Y)}
			}
			if c := uvCross(&uv); !(c <= 0) {
				t.Fatalf("target %d: triangle %d is turned over in the texture", target, i/3)
			}
		}
	}
}

// TestSimplifyMeshSlideDeterminism checks that a dense mesh with several charts comes out the same for any number of workers.
func TestSimplifyMeshSlideDeterminism(t *testing.T) {
	warped := func(shift float64) uvMapping {
		return func(x, z float64) (u, v float64) { return shift + x + 2*math.Sin(z*0.1), z + 2*math.Sin(x*0.07) }
	}
	hills := func(x, z float64) float64 { return 3 * math.Sin(x*0.11) * math.Cos(z*0.13) }
	src := makeChartedSheet(120, hills, []uvMapping{warped(0), warped(200)}, func(x, z float64) int { return int(x/30+math.Floor(z/40)) % 2 })
	if n := len(src.Indices) / 3; n < simplifyParallelMinTris {
		t.Fatalf("setup: %d triangles stay on the single-pass path", n)
	}
	in := simplifyInput{positions: src.Positions, uvs: src.UVs, indices: src.Indices}
	for _, opts := range []SimplifyOptions{{Ratio: 0.1}, {Ratio: 0.01, MaxError: 0.2}} {
		ref, err := simplifyCoreWithWorkers(in, opts, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, workers := range []int{2, 4, 8} {
			got, err := simplifyCoreWithWorkers(in, opts, workers)
			if err != nil {
				t.Fatal(err)
			}
			assertSimplifyOutputsEqual(t, fmt.Sprintf("%+v, %d workers", opts, workers), ref, got)
		}
	}
}

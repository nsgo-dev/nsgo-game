package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// patchMesh returns n by n quads, each of two triangles with corners of their own, over at(u, v) for u and v from 0 to 1.
func patchMesh(n int, at func(u, v float64) (x, y, z float64)) render3d.Mesh {
	var m render3d.Mesh
	corner := func(i, j int) math3d.Vec3 {
		x, y, z := at(float64(i)/float64(n), float64(j)/float64(n))
		return math3d.Vec3{X: float32(x), Y: float32(y), Z: float32(z)}
	}
	for j := range n {
		for i := range n {
			a, b, c, d := corner(i, j), corner(i+1, j), corner(i+1, j+1), corner(i, j+1)
			for _, t := range [][3]math3d.Vec3{{a, b, c}, {a, c, d}} {
				normal := t[1].Sub(t[0]).Cross(t[2].Sub(t[0])).Norm()
				for _, p := range t {
					m.Indices = append(m.Indices, uint32(len(m.Positions)))
					m.Positions = append(m.Positions, p)
					m.Normals = append(m.Normals, normal)
				}
			}
		}
	}
	return m
}

func flatPatch(half float64) func(u, v float64) (x, y, z float64) {
	return func(u, v float64) (x, y, z float64) { return half * (2*u - 1), half * (2*v - 1), 0 }
}

// TestBlendedSheetsMeetRaysOnce shoots rays through finely divided surfaces, none of which may meet one side of a sheet twice, and counts the sheets, which convex surfaces should need few of.
func TestBlendedSheetsMeetRaysOnce(t *testing.T) {
	const tau = 2 * math.Pi
	for _, tc := range []struct {
		name string
		mesh render3d.Mesh
		most int
	}{
		{"pane", patchMesh(24, flatPatch(1)), 1},
		{"dome", patchMesh(24, func(u, v float64) (x, y, z float64) {
			r := math.Sin(0.02 + v)
			return r * math.Cos(tau*u), r * math.Sin(tau*u), math.Cos(0.02+v) - 0.5
		}), 10},
		{"sphere", patchMesh(20, func(u, v float64) (x, y, z float64) {
			r := math.Sin(math.Pi * (0.01 + 0.98*v))
			return r * math.Cos(tau*u), r * math.Sin(tau*u), -math.Cos(math.Pi * (0.01 + 0.98*v))
		}), 8},
		{"waves", patchMesh(24, func(u, v float64) (x, y, z float64) {
			x, y, _ = flatPatch(1)(u, v)
			return x, y, 0.3 * math.Sin(9*x) * math.Cos(7*y)
		}), 24 * 24},
		{"torus", patchMesh(24, func(u, v float64) (x, y, z float64) {
			r := 0.7 + 0.3*math.Cos(tau*v)
			return r * math.Cos(tau*u), r * math.Sin(tau*u), 0.3 * math.Sin(tau*v)
		}), 24 * 24},
		{"spiral", patchMesh(32, func(u, v float64) (x, y, z float64) {
			r := 0.2 + 0.8*u
			return r * math.Cos(3*tau*u), r * math.Sin(3*tau*u), 2*v - 1
		}), 32 * 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tris []bvhTriangle
			forEachWorldTriangle(tc.mesh, math3d.Mat4Identity(), false, func(_ int, _ [3]uint32, tri bvhTriangle) {
				tri.origIdx, tri.doubleSided = len(tris), true
				tris = append(tris, tri)
			})
			td := cameraTriData{sheets: blendedSheets(tris, []Material{{AlphaMode: render3d.AlphaBlend, Alpha: 0.5}})}
			if len(td.sheets) != len(tris) {
				t.Fatalf("%d triangles have sheets, want %d", len(td.sheets), len(tris))
			}
			sheets := map[uint32]int{}
			for _, s := range td.sheets {
				sheets[s]++
			}
			t.Logf("%d triangles in %d sheets", len(tris), len(sheets))
			if len(sheets) > tc.most {
				t.Errorf("%d triangles make %d sheets, want at most %d", len(tris), len(sheets), tc.most)
			}
			rng := newTexelRNG(7, 0, 0, 0)
			point := func() math3d.Vec3 {
				return math3d.Vec3{X: 2*rng.float32() - 1, Y: 2*rng.float32() - 1, Z: 2*rng.float32() - 1}
			}
			met, twice := 0, 0
			for range 4000 {
				to := point()
				from := point().Norm().Scale(4)
				ray := Ray{Origin: from, Dir: to.Sub(from).Norm()}
				seen := map[uint32]bool{}
				for i := range tris {
					if _, u, v, _, hit := intersectTriangleDoubleSided(&tris[i], ray, 0, 100); hit && u > 1e-3 && v > 1e-3 && u+v < 1-1e-3 {
						met++
						key := td.coverageKey(&tris[i], &ray)
						if seen[key] {
							twice++
						}
						seen[key] = true
					}
				}
			}
			t.Logf("%d of %d times a ray met the same side of a sheet again", twice, met)
			if met < 500 {
				t.Fatalf("the rays met only %d triangles", met)
			}
			// A ray that grazes a dent may.
			if twice > met/200 {
				t.Errorf("%d of %d times a ray met the same side of a sheet again", twice, met)
			}
		})
	}
	if s := blendedSheets([]bvhTriangle{{}}, []Material{{}}); s != nil {
		t.Errorf("an opaque scene has sheets %v", s)
	}
}

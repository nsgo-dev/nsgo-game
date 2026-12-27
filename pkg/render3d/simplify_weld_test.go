package render3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// addSpannedFace appends an n by n grid from o along u and v with vertices of its own, each at o + u*i/n + v*j/n, so faces that meet at an edge but start from opposite ends of it disagree there in the last bits.
func addSpannedFace(m *Mesh, n int, o, u, v math3d.Vec3) {
	base := uint32(len(m.Positions))
	normal := u.Cross(v).Norm()
	for j := range n + 1 {
		for i := range n + 1 {
			s, t := float32(i)/float32(n), float32(j)/float32(n)
			m.Positions = append(m.Positions, o.Add(u.Scale(s)).Add(v.Scale(t)))
			m.Normals = append(m.Normals, normal)
			m.UVs = append(m.UVs, math3d.Vec2{X: s, Y: t})
		}
	}
	for j := range n {
		for i := range n {
			a := base + uint32(j*(n+1)+i)
			b, c, d := a+1, a+uint32(n+1)+1, a+uint32(n+1)
			m.Indices = append(m.Indices, a, b, c, a, c, d)
		}
	}
}

// makeSpannedBox builds the unit box around c from six spanned faces.
func makeSpannedBox(n int, c math3d.Vec3) Mesh {
	var m Mesh
	for _, f := range [][3]math3d.Vec3{
		{{X: -0.5, Y: -0.5, Z: -0.5}, {X: 1}, {Z: 1}},
		{{X: 0.5, Y: -0.5, Z: 0.5}, {Z: -1}, {Y: 1}},
		{{X: -0.5, Y: -0.5, Z: -0.5}, {Z: 1}, {Y: 1}},
		{{X: -0.5, Y: -0.5, Z: 0.5}, {X: 1}, {Y: 1}},
		{{X: 0.5, Y: -0.5, Z: -0.5}, {X: -1}, {Y: 1}},
		{{X: -0.5, Y: 0.5, Z: 0.5}, {X: 1}, {Z: -1}},
	} {
		addSpannedFace(&m, n, c.Add(f[0]), f[1], f[2])
	}
	return m
}

func meshVolume(m Mesh, c math3d.Vec3) float64 {
	volume := 0.0
	for i := 0; i+2 < len(m.Indices); i += 3 {
		p, q, r := vec3ToD(m.Positions[m.Indices[i]].Sub(c)), vec3ToD(m.Positions[m.Indices[i+1]].Sub(c)), vec3ToD(m.Positions[m.Indices[i+2]].Sub(c))
		volume += p.dot(q.cross(r)) / 6
	}
	return volume
}

// TestSimplifyMeshWeldsRounding holds a box whose faces disagree in the last bits of their shared edges to reaching 12 triangles as an exactly welded one does. Taken for two, such vertices leave slits that cannot collapse, and the box used to give up its corners in their place: 32 triangles and 55% of its volume.
func TestSimplifyMeshWeldsRounding(t *testing.T) {
	for _, tc := range []struct {
		name string
		n    int
		at   math3d.Vec3
	}{
		{"small", 6, math3d.Vec3{}},
		{"off the origin", 6, math3d.Vec3{X: 0.3, Y: -0.1, Z: 0.7}},
		{"clustered", 48, math3d.Vec3{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := makeSpannedBox(tc.n, tc.at)
			differ := make(map[posKey]struct{})
			for _, p := range m.Positions {
				differ[makePosKey(p)] = struct{}{}
			}
			if welded := 6*tc.n*tc.n + 2; len(differ) <= welded {
				t.Fatalf("%d distinct positions, want more than the %d of a welded box, or the test shows nothing", len(differ), welded)
			}
			for _, target := range []int{len(m.Indices) / 6, 60, 32, 12} {
				out, err := SimplifyMesh(m, SimplifyOptions{TargetTriangles: target})
				if err != nil {
					t.Fatal(err)
				}
				if got := len(out.Indices) / 3; got > target {
					t.Errorf("target %d: kept %d triangles", target, got)
				}
				if v := meshVolume(out, tc.at); !(math.Abs(v-1) <= 1e-4) {
					t.Errorf("target %d: volume %.5f, want 1", target, v)
				}
			}
		})
	}
}

// TestSimplifyMeshKeepsCloseSheetsApart holds two sheets a small but real distance apart to staying two.
func TestSimplifyMeshKeepsCloseSheetsApart(t *testing.T) {
	var m Mesh
	const gap = 1e-5
	addSpannedFace(&m, 8, math3d.Vec3{}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1})
	addSpannedFace(&m, 8, math3d.Vec3{Y: gap}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1})
	out, err := SimplifyMesh(m, SimplifyOptions{TargetTriangles: 4})
	if err != nil {
		t.Fatal(err)
	}
	if got := len(out.Indices) / 3; got != 4 {
		t.Fatalf("kept %d triangles, want 4", got)
	}
	upper := 0
	for _, p := range out.Positions {
		if p.Y == gap {
			upper++
		} else if p.Y != 0 {
			t.Errorf("vertex at height %g", p.Y)
		}
	}
	if upper != 4 || len(out.Positions) != 8 {
		t.Errorf("%d of %d vertices on the upper sheet, want 4 of 8", upper, len(out.Positions))
	}
}

// TestSimplifyMeshKeepsPositionsExact holds a mesh whose vertices already agree to keeping their bits.
func TestSimplifyMeshKeepsPositionsExact(t *testing.T) {
	m := makeHardBoxes(9)
	source := make(map[posKey]struct{})
	for _, p := range m.Positions {
		source[makePosKey(p)] = struct{}{}
	}
	welder := newPositionWelder(m.Positions)
	var welded []vec3d
	for _, p := range m.Positions {
		if id := welder.find(p, welded); int(id) == len(welded) {
			welded = append(welded, vec3ToD(p))
		}
	}
	if len(welded) != len(source) {
		t.Errorf("%d welded positions, want all %d kept apart", len(welded), len(source))
	}
}

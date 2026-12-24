package render3d_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// makeMirroredUVSheet builds a gently curved 4 by 2 sheet facing +Z whose left half maps U along +X and whose right half mirrors it, U along -X, meeting at x = 0 on vertices duplicated per half, as glTF exporters write mirrored UVs. V runs down the image, toward -Y.
func makeMirroredUVSheet() render3d.Mesh {
	var m render3d.Mesh
	const cols, rows = 4, 2
	vertex := func(x, y, u float32) uint32 {
		z := 0.25 * float32(math.Cos(float64(x))*math.Sin(float64(y)))
		dzdx := -0.25 * float32(math.Sin(float64(x))*math.Sin(float64(y)))
		dzdy := 0.25 * float32(math.Cos(float64(x))*math.Cos(float64(y)))
		m.Positions = append(m.Positions, math3d.Vec3{X: x, Y: y, Z: z})
		m.Normals = append(m.Normals, math3d.Vec3{X: -dzdx, Y: -dzdy, Z: 1}.Norm())
		m.UVs = append(m.UVs, math3d.Vec2{X: u, Y: 1 - y/rows})
		return uint32(len(m.Positions) - 1)
	}
	for half := range 2 {
		var ids [cols/2 + 1][rows + 1]uint32
		for c := 0; c <= cols/2; c++ {
			x := float32(c - cols/2 + half*cols/2) // -2..0 on the left, 0..2 on the right
			u := (x + 2) / 2
			if half == 1 {
				u = (2 - x) / 2
			}
			for r := 0; r <= rows; r++ {
				ids[c][r] = vertex(x, float32(r), u)
			}
		}
		for c := 0; c < cols/2; c++ {
			for r := 0; r < rows; r++ {
				a, b, cc, d := ids[c][r], ids[c+1][r], ids[c+1][r+1], ids[c][r+1]
				m.Indices = append(m.Indices, a, b, cc, a, cc, d)
			}
		}
	}
	return m
}

// loadMikkReference reads tangents the reference mikktspace.c wrote for a mesh, as a baker such as Blender runs it: on UVs with V flipped up the image, with its sign as W.
func loadMikkReference(t *testing.T, name string) []math3d.Vec4 {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "mikktspace", name))
	if err != nil {
		t.Fatal(err)
	}
	var raw [][4]float32
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	out := make([]math3d.Vec4, len(raw))
	for i, r := range raw {
		out[i] = math3d.Vec4{X: r[0], Y: r[1], Z: r[2], W: r[3]}
	}
	return out
}

// mikkReferenceCases are the meshes testdata/mikktspace holds reference tangents for: <name>.mesh is the mesh as text, which `go test -run TestMikkReferenceInputs -update-golden` writes, and <name>.json what testdata/mikktspace/refgen.c, built against the reference mikktspace.c, writes from it.
var mikkReferenceCases = []struct {
	name string
	mesh func() render3d.Mesh
}{
	{"uv_sphere", func() render3d.Mesh { return makeUVSphere(8, 6, 1) }},
	{"mirrored_sheet", makeMirroredUVSheet},
}

// formatMikkInput writes m as refgen.c reads it: the vertex and triangle counts, then per vertex its position, normal and UV, then per triangle its indices, every float in the shortest form that reads back exactly.
func formatMikkInput(m render3d.Mesh) []byte {
	var b strings.Builder
	f := func(v float32) string { return strconv.FormatFloat(float64(v), 'g', -1, 32) }
	fmt.Fprintf(&b, "%d %d\n", len(m.Positions), len(m.Indices)/3)
	for i, p := range m.Positions {
		n, uv := m.Normals[i], m.UVs[i]
		fmt.Fprintf(&b, "%s %s %s %s %s %s %s %s\n", f(p.X), f(p.Y), f(p.Z), f(n.X), f(n.Y), f(n.Z), f(uv.X), f(uv.Y))
	}
	for i := 0; i < len(m.Indices); i += 3 {
		fmt.Fprintf(&b, "%d %d %d\n", m.Indices[i], m.Indices[i+1], m.Indices[i+2])
	}
	return []byte(b.String())
}

// TestMikkReferenceInputs checks that the meshes the reference tangents were generated from are the meshes the tests generate.
func TestMikkReferenceInputs(t *testing.T) {
	for _, tc := range mikkReferenceCases {
		path := filepath.Join("testdata", "mikktspace", tc.name+".mesh")
		got := formatMikkInput(tc.mesh())
		if gametest.ShouldUpdateGolden() {
			if err := os.WriteFile(path, got, 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !sameMikkInput(got, want) {
			t.Errorf("%s differs from the mesh the test builds; regenerate it with -update-golden and its reference with refgen.c", path)
		}
	}
}

// sameMikkInput reports whether two formatMikkInput files hold the same counts and indices and floats within a few float32 ulps. The sphere's sines, cosines and normals round differently where arm64 fuses a multiply and an add that amd64 does not, so the files written on one architecture differ in the last digit on the other.
func sameMikkInput(a, b []byte) bool {
	fa, fb := strings.Fields(string(a)), strings.Fields(string(b))
	if len(fa) != len(fb) {
		return false
	}
	for i := range fa {
		x, errA := strconv.ParseFloat(fa[i], 64)
		y, errB := strconv.ParseFloat(fb[i], 64)
		if errA != nil || errB != nil || math.Abs(x-y) > 1e-6*math.Max(1, math.Abs(y)) {
			return false
		}
	}
	return true
}

func TestGenerateMikkTSpaceTangentsMatchesReference(t *testing.T) {
	for _, tc := range mikkReferenceCases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.mesh()
			if err := m.GenerateMikkTSpaceTangents(); err != nil {
				t.Fatal(err)
			}
			ref := loadMikkReference(t, tc.name+".json")
			if len(ref) != len(m.Tangents) {
				t.Fatalf("%d tangents, reference has %d", len(m.Tangents), len(ref))
			}
			used := make([]bool, len(m.Positions))
			for _, i := range m.Indices {
				used[i] = true
			}
			for i, got := range m.Tangents {
				if !used[i] {
					continue // the reference writes only triangle corners
				}
				want := ref[i]
				if !(math.Abs(float64(got.X-want.X)) <= 1e-4) || !(math.Abs(float64(got.Y-want.Y)) <= 1e-4) || !(math.Abs(float64(got.Z-want.Z)) <= 1e-4) || got.W != want.W {
					t.Errorf("vertex %d tangent = %v, reference %v", i, got, want)
				}
			}
		})
	}
}

func TestGenerateMikkTSpaceTangentsFrame(t *testing.T) {
	m := makeMirroredUVSheet()
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	for i, tg := range m.Tangents {
		tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		if d := tan.Dot(m.Normals[i]); !(math.Abs(float64(d)) <= 1e-5) || !(math.Abs(float64(tan.Len()-1)) <= 1e-5) {
			t.Errorf("vertex %d tangent %v is not a unit vector orthogonal to normal %v", i, tg, m.Normals[i])
		}
		// U runs along +X on the left half (x < 0, and its side of the seam) and along -X on the mirrored right half.
		left := m.Positions[i].X < 0 || m.Positions[i].X == 0 && i < len(m.Positions)/2
		wantW, wantX := float32(1), float32(1)
		if !left {
			wantW, wantX = -1, -1
		}
		if tg.W != wantW || !(tan.X*wantX >= .9) {
			t.Errorf("vertex %d at %v: tangent %v, want X sign %v and W = %v", i, m.Positions[i], tg, wantX, wantW)
		}
	}
}

// TestGenerateMikkTSpaceTangentsReproducesBakedNormals bakes object-space normals into a tangent-space normal map with the reference MikkTSpace frame, as a baker does, then decodes each texel on the same mesh without tangents with generated tangents the way the normal-mapped shaders do, and checks the source normals come back.
func TestGenerateMikkTSpaceTangentsReproducesBakedNormals(t *testing.T) {
	m := makeUVSphere(8, 6, 1)
	ref := loadMikkReference(t, "uv_sphere.json")
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	for _, i := range m.Indices {
		n := m.Normals[i]
		// A bumpy detail normal, tilted from the surface normal by a pattern over the sphere.
		p := m.Positions[i]
		src := n.Add(math3d.Vec3{X: 0.3 * p.Y, Y: 0.2 * p.Z, Z: -0.25 * p.X}).Norm()

		// Bake: the texel holds src in the baker's frame, tangent, sign * cross(normal, tangent) and normal.
		rt := math3d.Vec3{X: ref[i].X, Y: ref[i].Y, Z: ref[i].Z}
		rb := n.Cross(rt).Scale(ref[i].W)
		texel := math3d.Vec3{X: src.Dot(rt), Y: src.Dot(rb), Z: src.Dot(n)}

		// Shade: orthogonalize the tangent against the normal and rebuild the bitangent from W.
		tg := m.Tangents[i]
		tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		tan = tan.Sub(n.Scale(n.Dot(tan))).Norm()
		bit := n.Cross(tan).Scale(tg.W)
		got := tan.Scale(texel.X).Add(bit.Scale(texel.Y)).Add(n.Scale(texel.Z)).Norm()
		if !(got.Sub(src).Len() <= 1e-3) {
			t.Fatalf("vertex %d decodes the baked normal %v as %v", i, src, got)
		}
	}
}

func TestGenerateMikkTSpaceTangentsWeldsUnindexedMesh(t *testing.T) {
	indexed := makeUVSphere(8, 6, 1)
	if err := indexed.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	var flat render3d.Mesh
	for _, i := range indexed.Indices {
		flat.Positions = append(flat.Positions, indexed.Positions[i])
		flat.Normals = append(flat.Normals, indexed.Normals[i])
		flat.UVs = append(flat.UVs, indexed.UVs[i])
	}
	if err := flat.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	for c, i := range indexed.Indices {
		if flat.Tangents[c] != indexed.Tangents[i] {
			t.Fatalf("corner %d: unindexed tangent %v, indexed %v", c, flat.Tangents[c], indexed.Tangents[i])
		}
	}
}

func TestGenerateMikkTSpaceTangentsFallbacks(t *testing.T) {
	// Vertex 3 is used by no triangle and the triangle's UVs are degenerate: every vertex gets a unit tangent orthogonal to its normal with W = +1.
	m := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 5, Y: 5, Z: 5}},
		UVs:       make([]math3d.Vec2, 4),
		Indices:   []uint32{0, 1, 2},
	}
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	for i, tg := range m.Tangents {
		tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		if d := tan.Dot(m.Normals[i]); !(math.Abs(float64(d)) <= 1e-5) || !(math.Abs(float64(tan.Len()-1)) <= 1e-5) || tg.W != 1 {
			t.Errorf("fallback tangent %d = %v, want a unit vector orthogonal to %v with W = 1", i, tg, m.Normals[i])
		}
	}
	noUV := render3d.Mesh{Positions: m.Positions[:3]}
	if err := noUV.GenerateMikkTSpaceTangents(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("mesh without UVs: error %v, want ErrInvalidMesh", err)
	}
	var nilMesh *render3d.Mesh
	if err := nilMesh.GenerateMikkTSpaceTangents(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("nil mesh: error %v, want ErrInvalidMesh", err)
	}
}

// BenchmarkGenerateMikkTSpaceTangents measures a character-sized mesh (about 20k vertices, 40k triangles), which morphing normal-mapped parts regenerate every frame their weights change; BenchmarkGenerateTangents is the fast path for comparison.
func BenchmarkGenerateMikkTSpaceTangents(b *testing.B) {
	src := makeUVSphere(200, 100, 1)
	b.ReportAllocs()
	for b.Loop() {
		m := src
		if err := m.GenerateMikkTSpaceTangents(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkGenerateTangents(b *testing.B) {
	src := makeUVSphere(200, 100, 1)
	b.ReportAllocs()
	for b.Loop() {
		m := src
		if err := m.GenerateTangents(); err != nil {
			b.Fatal(err)
		}
	}
}

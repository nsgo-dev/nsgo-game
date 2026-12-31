package mesh3d_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

// facedStrip returns a quad and a pentagon in the plane y=0 that share an edge, as five triangles with UVs and normals.
func facedStrip() mesh3d.Mesh {
	m := mesh3d.Mesh{
		Positions: []math3d.Vec3{{}, {Z: 1}, {X: 1, Z: 1}, {X: 1}, {X: 2, Z: 1}, {X: 2.5, Z: 0.5}, {X: 2}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3, 3, 2, 4, 3, 4, 5, 3, 5, 6},
		Faces:     []uint32{4, 5},
	}
	for _, p := range m.Positions {
		m.Normals = append(m.Normals, math3d.Vec3{Y: 1})
		m.UVs = append(m.UVs, math3d.Vec2{X: p.X, Y: p.Z})
	}
	return m
}

func TestFacesValid(t *testing.T) {
	unindexed := facedStrip().ToNonIndexed()
	for _, tc := range []struct {
		name  string
		mesh  mesh3d.Mesh
		faces []uint32
		want  bool
	}{
		{"none", facedStrip(), nil, false},
		{"quad and pentagon", facedStrip(), []uint32{4, 5}, true},
		{"triangles", facedStrip(), []uint32{3, 3, 3, 3, 3}, true},
		{"one polygon", facedStrip(), []uint32{7}, true},
		{"too few triangles", facedStrip(), []uint32{4, 4}, false},
		{"too many triangles", facedStrip(), []uint32{4, 5, 3}, false},
		{"an edge", facedStrip(), []uint32{2, 4, 5}, false},
		{"no corners", facedStrip(), []uint32{0, 4, 5}, false},
		{"sum past 32 bits", facedStrip(), []uint32{1<<32 - 1, 1<<32 - 1, 11}, false},
		{"not indexed", unindexed, []uint32{4, 5}, true},
		{"not indexed, too few", unindexed, []uint32{4}, false},
		{"empty mesh", mesh3d.Mesh{}, nil, false},
	} {
		tc.mesh.Faces = tc.faces
		if got := tc.mesh.FacesValid(); got != tc.want {
			t.Errorf("%s: FacesValid = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Operations that change vertices but keep the triangle list in its order keep the faces it has.
func TestFacesKept(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(m *mesh3d.Mesh) error
	}{
		{"flat normals", func(m *mesh3d.Mesh) error { return m.GenerateNormals(false, 0) }},
		{"smooth normals", func(m *mesh3d.Mesh) error { return m.GenerateNormals(true, 0.5) }},
		{"weld", func(m *mesh3d.Mesh) error { return m.WeldVertices(1e-5) }},
		{"weld that collapses triangles", func(m *mesh3d.Mesh) error { return m.WeldVertices(0.8) }},
		{"tangents", func(m *mesh3d.Mesh) error { return m.GenerateTangents() }},
		{"MikkTSpace tangents", func(m *mesh3d.Mesh) error { return m.GenerateMikkTSpaceTangents() }},
		{"transform", func(m *mesh3d.Mesh) error { return m.Transform(math3d.Scale(math3d.Vec3{X: -1, Y: 2, Z: 1})) }},
		{"flip winding", func(m *mesh3d.Mesh) error { m.FlipWinding(); return nil }},
		{"center", func(m *mesh3d.Mesh) error { m.Center(); return nil }},
		{"not indexed", func(m *mesh3d.Mesh) error { *m = m.ToNonIndexed(); return nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := facedStrip()
			before := m.ToNonIndexed().Positions
			if err := tc.edit(&m); err != nil {
				t.Fatal(err)
			}
			if !m.FacesValid() || !slices.Equal(m.Faces, []uint32{4, 5}) {
				t.Fatalf("Faces = %v with %d triangles, want [4 5] with 5", m.Faces, len(m.ToNonIndexed().Positions)/3)
			}
			if len(m.ToNonIndexed().Positions) != len(before) {
				t.Fatal("the triangle count changed")
			}
		})
	}
}

func TestToNonIndexedCopiesFaces(t *testing.T) {
	m := facedStrip()
	out := m.ToNonIndexed()
	out.Faces[0] = 9
	again := out.ToNonIndexed()
	again.Faces[0] = 8
	if m.Faces[0] != 4 || out.Faces[0] != 9 {
		t.Fatal("the copy shares Faces with its source")
	}
}

func TestSubdivideDropsFaces(t *testing.T) {
	out, err := facedStrip().Subdivide(1)
	if err != nil {
		t.Fatal(err)
	}
	if out.Faces != nil {
		t.Fatalf("Faces = %v, want none", out.Faces)
	}
}

func TestMergeMeshesJoinsFaces(t *testing.T) {
	faced := facedStrip()
	plain := facedStrip()
	plain.Faces = nil
	stale := facedStrip()
	stale.Faces = []uint32{4, 4}
	for _, tc := range []struct {
		name   string
		meshes []mesh3d.Mesh
		want   []uint32
	}{
		{"one", []mesh3d.Mesh{faced}, []uint32{4, 5}},
		{"both", []mesh3d.Mesh{faced, faced}, []uint32{4, 5, 4, 5}},
		{"with a mesh without faces", []mesh3d.Mesh{plain, faced}, []uint32{3, 3, 3, 3, 3, 4, 5}},
		{"with stale faces", []mesh3d.Mesh{faced, stale}, []uint32{4, 5, 3, 3, 3, 3, 3}},
		{"with a mesh that is not indexed", []mesh3d.Mesh{faced.ToNonIndexed(), faced}, []uint32{4, 5, 4, 5}},
		{"none", []mesh3d.Mesh{plain, plain}, nil},
		{"none valid", []mesh3d.Mesh{plain, stale}, nil},
	} {
		out, err := mesh3d.MergeMeshes(tc.meshes, true)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !slices.Equal(out.Faces, tc.want) || out.FacesValid() != (tc.want != nil) {
			t.Errorf("%s: Faces = %v, want %v", tc.name, out.Faces, tc.want)
		}
	}
}

func TestMarchingCubesReuseDropsFaces(t *testing.T) {
	const n = 6
	vals := make([]float32, n*n*n)
	for k := range n {
		for j := range n {
			for i := range n {
				p := math3d.Vec3{X: float32(i) - 2.5, Y: float32(j) - 2.5, Z: float32(k) - 2.5}
				vals[(k*n+j)*n+i] = p.Len() - 1.7
			}
		}
	}
	bounds := math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	for _, unindexed := range []bool{false, true} {
		dst := facedStrip()
		var mc mesh3d.MarchingCubes
		if err := mc.ExtractInto(&dst, n, n, n, vals, bounds, mesh3d.MarchingCubesOptions{NonIndexed: unindexed}); err != nil {
			t.Fatal(err)
		}
		if len(dst.Positions) == 0 || dst.Faces != nil {
			t.Fatalf("%d vertices with Faces %v, want a surface without", len(dst.Positions), dst.Faces)
		}
	}
}

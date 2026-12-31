package render3d_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// quadGrid returns n x n quads in the plane y=0, one unit each, with their Faces.
func quadGrid(n int) render3d.Mesh {
	var m render3d.Mesh
	for z := range n + 1 {
		for x := range n + 1 {
			m.Positions = append(m.Positions, math3d.Vec3{X: float32(x), Z: float32(z)})
			m.Normals = append(m.Normals, math3d.Vec3{Y: 1})
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(x), Y: float32(z)})
		}
	}
	for z := range n {
		for x := range n {
			a := uint32(z*(n+1) + x)
			d := a + uint32(n+1)
			m.Indices = append(m.Indices, a, d, d+1, a, d+1, a+1)
			m.Faces = append(m.Faces, 4)
		}
	}
	return m
}

// Deformations keep the faces of a mesh whose triangles they leave whole.
func TestDeformKeepsFaces(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(m render3d.Mesh) (render3d.Mesh, error)
	}{
		{"twist", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.TwistMesh(m, render3d.TwistOptions{Axis: render3d.DeformAxisX, Angle: 1, Slices: 1})
		}},
		{"bend", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.BendMesh(m, render3d.BendOptions{Axis: render3d.DeformAxisX, Angle: 1, Slices: 1})
		}},
		{"slice along the edges", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.SliceMesh(m, render3d.DeformAxisX, 1)
		}},
		{"slice past the mesh", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.SliceMesh(m, render3d.DeformAxisX, 9)
		}},
		{"tessellate with no pass", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.TessellateMesh(m, 10, 4)
		}},
	} {
		m := quadGrid(2)
		out, err := tc.run(m)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !out.FacesValid() || !slices.Equal(out.Faces, m.Faces) {
			t.Errorf("%s: Faces = %v, want %v", tc.name, out.Faces, m.Faces)
			continue
		}
		out.Faces[0] = 9
		if m.Faces[0] != 4 {
			t.Errorf("%s: the result shares Faces with its source", tc.name)
		}
	}
}

// Operations that split, drop or reorder triangles leave no faces behind that would describe others.
func TestRetriangulationDropsFaces(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(m render3d.Mesh) (render3d.Mesh, error)
	}{
		{"slice", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.SliceMesh(m, render3d.DeformAxisX, 0.5)
		}},
		{"twist with cuts", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.TwistMesh(m, render3d.TwistOptions{Axis: render3d.DeformAxisX, Angle: 1, Slices: 7})
		}},
		{"tessellate", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.TessellateMesh(m, 0.6, 4)
		}},
		{"simplify", func(m render3d.Mesh) (render3d.Mesh, error) {
			return render3d.SimplifyMesh(m, render3d.SimplifyOptions{Ratio: 0.5})
		}},
		{"split spatially", func(m render3d.Mesh) (render3d.Mesh, error) {
			b := m.Bounds()
			chunks := render3d.SplitMeshSpatialXZ(m, b.Min, b.Max, 2, 1)
			if len(chunks) < 2 {
				t.Fatalf("%d chunks, want several", len(chunks))
			}
			return chunks[0].Mesh, nil
		}},
	} {
		out, err := tc.run(quadGrid(6))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(out.Indices) == 0 || out.Faces != nil {
			t.Errorf("%s: %d indices with Faces %v, want triangles without", tc.name, len(out.Indices), out.Faces)
		}
	}
}

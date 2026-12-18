package csg_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// redToBlue colors a vertex by its X in [-1, 1]: red at -1, blue at 1, with alpha 1.
func redToBlue(p math3d.Vec3) math3d.Vec4 {
	t := (p.X + 1) / 2
	return math3d.Vec4{X: 1 - t, Z: t, W: 1}
}

// coloredBoxMesh is a 2-unit box mesh with redToBlue vertex colors.
func coloredBoxMesh(t *testing.T) render3d.Mesh {
	t.Helper()
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	m := box.ToMesh().Mesh
	if m.LinearColors != nil {
		t.Fatalf("a box built without colors has %d colors", len(m.LinearColors))
	}
	m.LinearColors = make([]math3d.Vec4, len(m.Positions))
	for i, p := range m.Positions {
		m.LinearColors[i] = redToBlue(p)
	}
	return m
}

func near(a, b math3d.Vec4) bool {
	const eps = 1e-5
	return math.Abs(float64(a.X-b.X)) < eps && math.Abs(float64(a.Y-b.Y)) < eps && math.Abs(float64(a.Z-b.Z)) < eps && math.Abs(float64(a.W-b.W)) < eps
}

func TestFromMeshKeepsVertexColorsThroughBooleans(t *testing.T) {
	colored, err := csg.FromMesh(coloredBoxMesh(t), 0)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	plain = plain.Transform(math3d.Translate(math3d.Vec3{Y: 1.2}))
	cutter, err := csg.Box(math3d.Vec3{X: 0.5, Y: 4, Z: 4})
	if err != nil {
		t.Fatal(err)
	}
	union, err := colored.Union(plain.WithMaterial(1))
	if err != nil {
		t.Fatal(err)
	}
	cut, err := union.Subtract(cutter.WithMaterial(2))
	if err != nil {
		t.Fatal(err)
	}
	res := cut.ToMesh()
	if err := res.Mesh.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if len(res.Mesh.LinearColors) != len(res.Mesh.Positions) {
		t.Fatalf("%d colors for %d positions", len(res.Mesh.LinearColors), len(res.Mesh.Positions))
	}
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	byMat := map[int]int{}
	for ti, mid := range res.MaterialIDs {
		byMat[mid]++
		for k := range 3 {
			i := res.Mesh.Indices[ti*3+k]
			p, c := res.Mesh.Positions[i], res.Mesh.LinearColors[i]
			var want math3d.Vec4
			switch mid {
			case 0:
				// The colored box keeps its colors, interpolated where the cutter split its faces.
				want = redToBlue(p)
			default:
				// Faces of the uncolored box and the cutter are opaque white.
				want = white
			}
			if !near(c, want) {
				t.Fatalf("material %d vertex %v has color %v, want %v", mid, p, c, want)
			}
		}
	}
	if byMat[0] == 0 || byMat[1] == 0 || byMat[2] == 0 {
		t.Fatalf("triangles per material %v, want faces from all three solids", byMat)
	}

	for _, sm := range res.SubMeshes() {
		if len(sm.Mesh.LinearColors) != len(sm.Mesh.Positions) {
			t.Fatalf("submesh %d has %d colors for %d positions", sm.MaterialID, len(sm.Mesh.LinearColors), len(sm.Mesh.Positions))
		}
	}
	for _, mode := range []csg.ShadingMode{csg.ShadingFlat, csg.ShadingSmooth} {
		shaded := res.Shade(mode, 0)
		if len(shaded.Mesh.LinearColors) != len(shaded.Mesh.Positions) {
			t.Fatalf("Shade(%v) left %d colors for %d positions", mode, len(shaded.Mesh.LinearColors), len(shaded.Mesh.Positions))
		}
	}
}

func TestToMeshWithoutColorsIsUnchanged(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	sphere, err := csg.Sphere(1.2, 16, 8)
	if err != nil {
		t.Fatal(err)
	}
	cut, err := box.Subtract(sphere)
	if err != nil {
		t.Fatal(err)
	}
	m := cut.ToMesh().Mesh
	if m.LinearColors != nil {
		t.Fatalf("a solid without colors returned %d colors", len(m.LinearColors))
	}
	// White colors are no colors: the mesh welds and returns exactly as without them.
	white := m
	white.LinearColors = make([]math3d.Vec4, len(m.Positions))
	for i := range white.LinearColors {
		white.LinearColors[i] = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	}
	a, err := csg.FromMesh(m, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, err := csg.FromMesh(white, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ra, rb := a.ToMesh(), b.ToMesh(); !reflect.DeepEqual(ra, rb) {
		t.Fatal("a mesh with opaque white colors does not triangulate as the same mesh without colors")
	}
}

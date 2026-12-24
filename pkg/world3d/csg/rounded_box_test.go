package csg_test

import (
	"bytes"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// roundedBoxVolume returns the exact volume of a box of size x, y, z with edges and corners rounded at radius r.
func roundedBoxVolume(x, y, z, r float64) float64 {
	a, b, c := x-2*r, y-2*r, z-2*r
	return a*b*c + 2*r*(a*b+b*c+c*a) + math.Pi*r*r*(a+b+c) + 4.0/3.0*math.Pi*r*r*r
}

// chamferedBoxVolume returns the exact volume of a box of size x, y, z with its edges cut by 45-degree chamfers of leg r.
func chamferedBoxVolume(x, y, z, r float64) float64 {
	a, b, c := x-2*r, y-2*r, z-2*r
	return a*b*c + 2*r*(a*b+b*c+c*a) + 2*r*r*(a+b+c) + 4.0/3.0*r*r*r
}

// A rounded box is watertight, a chamfer has the exact chamfered volume, and a rounded box's volume lies between the chamfered and the exact rounded volume, within a tolerance that shrinks with the segment count.
func TestRoundedBoxWatertightAndVolume(t *testing.T) {
	for _, tc := range []struct {
		size     math3d.Vec3
		bevel    float32
		segments int
		tol      float64
	}{
		{math3d.Vec3{X: 1, Y: 1, Z: 1}, 0.15, 1, 1e-5},
		{math3d.Vec3{X: 1, Y: 1, Z: 1}, 0.15, 4, 1e-2},
		{math3d.Vec3{X: 2, Y: 1, Z: 3}, 0.4, 2, 3e-1},
		{math3d.Vec3{X: 2, Y: 1, Z: 3}, 0.4, 8, 3e-2},
		{math3d.Vec3{X: 0.5, Y: 4, Z: 1}, 0.24, 0, 3e-2},
	} {
		s, err := csg.RoundedBox(tc.size, tc.bevel, tc.segments)
		if err != nil {
			t.Fatalf("RoundedBox(%v, %v, %d): %v", tc.size, tc.bevel, tc.segments, err)
		}
		x, y, z, r := float64(tc.size.X), float64(tc.size.Y), float64(tc.size.Z), float64(tc.bevel)
		want := roundedBoxVolume(x, y, z, r)
		if tc.segments == 1 {
			want = chamferedBoxVolume(x, y, z, r)
		}
		res := s.ToMesh()
		assertValidMesh(t, res)
		assertApprox(t, "solid volume", s.Volume(), want, tc.tol)
		assertApprox(t, "mesh volume", res.Volume(), want, tc.tol)
		if tc.segments != 1 && (!(s.Volume() > chamferedBoxVolume(x, y, z, r)) || !(s.Volume() < want)) {
			t.Errorf("segments %d: volume %v not between the chamfered and the exact rounded volume %v", tc.segments, s.Volume(), want)
		}
		if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != 2 {
			t.Errorf("segments %d: euler=%d boundary=%d nonManifold=%d, want 2/0/0", tc.segments, euler, boundary, nonManifold)
		}
	}
}

func TestRoundedBoxInvalidInput(t *testing.T) {
	unit := math3d.Vec3{X: 1, Y: 1, Z: 1}
	for _, tc := range []struct {
		name     string
		size     math3d.Vec3
		bevel    float32
		segments int
	}{
		{"negative bevel", unit, -0.1, 0},
		{"NaN bevel", unit, float32(math.NaN()), 0},
		{"infinite bevel", unit, float32(math.Inf(1)), 0},
		{"bevel at half the size", math3d.Vec3{X: 1, Y: 0.4, Z: 1}, 0.2, 0},
		{"bevel above half the size", unit, 0.6, 0},
		{"negative segments", unit, 0.1, -1},
		{"zero size", math3d.Vec3{X: 0, Y: 1, Z: 1}, 0.1, 0},
		{"zero size without bevel", math3d.Vec3{X: 0, Y: 1, Z: 1}, 0, 0},
	} {
		if _, err := csg.RoundedBox(tc.size, tc.bevel, tc.segments); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", tc.name, err)
		}
	}
}

// Booleans with a rounded box at the maximum bevelSegments stay within the polygon budget and come out watertight.
func TestRoundedBoxBooleansAtMaxSegments(t *testing.T) {
	body, err := csg.RoundedBox(math3d.Vec3{X: 1, Y: 1, Z: 1}, 0.15, 1000)
	if err != nil {
		t.Fatal(err)
	}
	hole, err := csg.Cylinder(0.2, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	hole = hole.Transform(math3d.RotateX(math.Pi / 2)).WithMaterial(1)
	other, err := csg.RoundedBox(math3d.Vec3{X: 1, Y: 1, Z: 1}, 0.15, 1000)
	if err != nil {
		t.Fatal(err)
	}
	other = other.Transform(math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.3, Z: 0.2}))
	for _, tc := range []struct {
		op    csg.Op
		b     *csg.Solid
		euler int
	}{
		{csg.OpSubtract, hole, 0},
		{csg.OpUnion, other, 2},
		{csg.OpIntersection, other, 2},
		{csg.OpUnion, hole, 2},
	} {
		out, err := csg.Apply(tc.op, body, tc.b)
		if err != nil {
			t.Fatalf("%v: %v", tc.op, err)
		}
		res := out.ToMesh()
		assertValidMesh(t, res)
		if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != tc.euler {
			t.Errorf("%v: euler=%d boundary=%d nonManifold=%d, want %d/0/0", tc.op, euler, boundary, nonManifold, tc.euler)
		}
	}
}

func TestRoundedBoxGLBDeterministic(t *testing.T) {
	var first []byte
	for i := range 3 {
		s, err := csg.RoundedBox(math3d.Vec3{X: 1, Y: 2, Z: 1}, 0.25, 5)
		if err != nil {
			t.Fatal(err)
		}
		glb, err := csg.EncodeGLB(s.ToMesh(), csg.GLBOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = glb
		} else if !bytes.Equal(glb, first) {
			t.Fatalf("run %d: GLB differs from the first run", i)
		}
	}
}

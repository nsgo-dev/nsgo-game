package csg_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

type testPlane struct {
	n math3d.Vec3
	w float64
}

// meshPlanes returns the geometric supporting plane of every triangle of res.
func meshPlanes(res csg.Result) []testPlane {
	m := res.Mesh
	out := make([]testPlane, 0, len(m.Indices)/3)
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]
		n := b.Sub(a).Cross(c.Sub(a)).Norm()
		out = append(out, testPlane{n: n, w: float64(n.Dot(a))})
	}
	return out
}

// assertWallThickness checks that every triangle of shell lies either on a face plane of outer, facing the same way, or on a face plane of outer moved inward by thickness, facing the other way, so the wall is thickness thick along each face normal.
func assertWallThickness(t *testing.T, outer *csg.Solid, shell csg.Result, thickness float64) {
	t.Helper()
	outerPlanes := meshPlanes(outer.ToMesh())
	const tol = 2e-3
	inner := 0
	for i, tp := range meshPlanes(shell) {
		ok := false
		for _, op := range outerPlanes {
			d := float64(tp.n.Dot(op.n))
			switch {
			case d > 1-1e-4 && math.Abs(tp.w-op.w) < tol:
				ok = true
			case d < -1+1e-4 && math.Abs(-tp.w-(op.w-thickness)) < tol:
				ok = true
				inner++
			}
			if ok {
				break
			}
		}
		if !ok {
			t.Fatalf("triangle %d (normal %v, w %.5f) lies on no outer face plane and no plane %.3f inside one", i, tp.n, tp.w, thickness)
		}
	}
	if inner == 0 {
		t.Fatal("shell has no inner wall")
	}
}

// capArea sums the area of the triangles of res on the plane y = at whose normal points along +Y (up) or -Y.
func capArea(res csg.Result, at float32, up bool) float64 {
	m := res.Mesh
	var area float64
	for i := 0; i+2 < len(m.Indices); i += 3 {
		a, b, c := m.Positions[m.Indices[i]], m.Positions[m.Indices[i+1]], m.Positions[m.Indices[i+2]]
		cr := b.Sub(a).Cross(c.Sub(a))
		if math.Abs(float64(a.Y-at)) > 1e-4 || math.Abs(float64(b.Y-at)) > 1e-4 || math.Abs(float64(c.Y-at)) > 1e-4 {
			continue
		}
		if (cr.Y > 0) == up {
			area += float64(cr.Len()) / 2
		}
	}
	return area
}

func TestConvexShellBoxVolumeTopologyAndOpenCaps(t *testing.T) {
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 3, Z: 4})
	if err != nil {
		t.Fatal(err)
	}
	const th = 0.25
	rim := 2*4 - 1.5*3.5
	tests := []struct {
		name                string
		top, bottom         bool
		wantVol             float64
		wantEuler           int
		wantTop, wantBottom float64
	}{
		{"closed", false, false, 24 - 1.5*2.5*3.5, 4, 8, 8},
		{"open top", true, false, 24 - 1.5*2.75*3.5, 2, rim, 8},
		{"open top and bottom", true, true, 24 - 1.5*3*3.5, 0, rim, rim},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, err := box.ConvexShell(th, tc.top, tc.bottom)
			if err != nil {
				t.Fatalf("ConvexShell: %v", err)
			}
			res := s.ToMesh()
			assertValidMesh(t, res)
			assertApprox(t, "volume", res.Volume(), tc.wantVol, 1e-3)
			_, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
			if boundary != 0 || nonManifold != 0 || euler != tc.wantEuler {
				t.Errorf("topology: euler=%d boundary=%d nonManifold=%d, want %d/0/0", euler, boundary, nonManifold, tc.wantEuler)
			}
			assertApprox(t, "top face area", capArea(res, 1.5, true), tc.wantTop, 1e-3)
			assertApprox(t, "bottom face area", capArea(res, -1.5, false), tc.wantBottom, 1e-3)
			assertWallThickness(t, box, res, th)
		})
	}
}

func TestConvexShellRoundPrimitivesKeepUniformWalls(t *testing.T) {
	const th = 0.1
	tests := []struct {
		name        string
		build       func() (*csg.Solid, error)
		top, bottom bool
		wantEuler   int
	}{
		{"sphere", func() (*csg.Solid, error) { return csg.Sphere(1, 24, 12) }, false, false, 4},
		{"cylinder", func() (*csg.Solid, error) { return csg.Cylinder(0.5, 1, 32) }, false, false, 4},
		{"cylinder open top", func() (*csg.Solid, error) { return csg.Cylinder(0.5, 1, 32) }, true, false, 2},
		{"cylinder 64 segments open top", func() (*csg.Solid, error) { return csg.Cylinder(0.5, 1, 64) }, true, false, 2},
		{"sphere 32 x 16", func() (*csg.Solid, error) { return csg.Sphere(1, 32, 16) }, false, false, 4},
		{"cone", func() (*csg.Solid, error) { return csg.Cone(1, 2, 24) }, false, false, 4},
		{"cone open bottom", func() (*csg.Solid, error) { return csg.Cone(1, 2, 24) }, false, true, 2},
		{"frustum", func() (*csg.Solid, error) { return csg.CylinderCone(1, 0.4, 1.5, 24) }, false, false, 4},
		{"frustum open top and bottom", func() (*csg.Solid, error) { return csg.CylinderCone(1, 0.4, 1.5, 24) }, true, true, 0},
		{"capsule", func() (*csg.Solid, error) { return csg.Capsule(0.5, 2, 16, 4) }, false, false, 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outer, err := tc.build()
			if err != nil {
				t.Fatal(err)
			}
			s, err := outer.ConvexShell(th, tc.top, tc.bottom)
			if err != nil {
				t.Fatalf("ConvexShell: %v", err)
			}
			res := s.ToMesh()
			assertValidMesh(t, res)
			_, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
			if boundary != 0 || nonManifold != 0 || euler != tc.wantEuler {
				t.Errorf("topology: euler=%d boundary=%d nonManifold=%d, want %d/0/0", euler, boundary, nonManifold, tc.wantEuler)
			}
			if v := res.Volume(); !(v > 0) || !(v < outer.Volume()) {
				t.Errorf("volume %.5f, want between 0 and the solid's %.5f", v, outer.Volume())
			}
			assertWallThickness(t, outer, res, th)
		})
	}
}

func TestConvexShellCylinderVolumeMatchesInnerPrism(t *testing.T) {
	const r, h, th, n = 0.5, 1.0, 0.05, 32
	outer, err := csg.Cylinder(r, h, n)
	if err != nil {
		t.Fatal(err)
	}
	s, err := outer.ConvexShell(th, true, false)
	if err != nil {
		t.Fatal(err)
	}
	// The inner prism has the outer polygon's apothem less th, and the open top leaves its height at h - th.
	apothem := r*math.Cos(math.Pi/n) - th
	innerArea := n * apothem * apothem * math.Tan(math.Pi/n)
	assertApprox(t, "volume", s.Volume(), outer.Volume()-innerArea*(h-th), 1e-4)
}

func TestConvexShellRejectsInvalidInput(t *testing.T) {
	box, _ := csg.Box(math3d.Vec3{X: 1, Y: 1, Z: 1})
	cone, _ := csg.Cone(1, 2, 16)
	torus, _ := csg.Torus(1, 0.3, 16, 8)
	tests := []struct {
		name        string
		s           *csg.Solid
		th          float64
		top, bottom bool
		want        error
	}{
		{"zero thickness", box, 0, false, false, csg.ErrInvalidInput},
		{"negative thickness", box, -0.1, false, false, csg.ErrInvalidInput},
		{"NaN thickness", box, math.NaN(), false, false, csg.ErrInvalidInput},
		{"too thick", box, 0.5, false, false, csg.ErrShellTooThick},
		{"empty", csg.Empty(), 0.1, false, false, csg.ErrInvalidInput},
		{"not convex", torus, 0.05, false, false, csg.ErrInvalidInput},
		{"pointed cone open top", cone, 0.05, true, false, csg.ErrInvalidInput},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.s.ConvexShell(tc.th, tc.top, tc.bottom)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

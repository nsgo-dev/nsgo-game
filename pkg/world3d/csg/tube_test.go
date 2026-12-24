package csg_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

// straightZ is a straight 6-unit path from the origin along -Z.
func straightZ() math3d.Curve3D {
	return math3d.NewCubicBezier3D(
		math3d.Vec3{X: 0, Y: 0, Z: 0},
		math3d.Vec3{X: 0, Y: 0, Z: -2},
		math3d.Vec3{X: 0, Y: 0, Z: -4},
		math3d.Vec3{X: 0, Y: 0, Z: -6},
	)
}

func TestTubeOpenPathRadialNormalsAndCaps(t *testing.T) {
	const radius, segments = 0.5, 12
	for _, rot := range []csg.PathRotation{csg.PathRotationPath, csg.PathRotationPathFollow, csg.PathRotationPolygon} {
		solid, err := csg.Tube{Path: straightZ(), Radius: radius, Segments: segments, Interval: 1, Rotation: rot}.Build()
		if err != nil {
			t.Fatalf("rotation %d: %v", rot, err)
		}
		res := solid.ToMesh()
		assertValidMesh(t, res)
		v, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
		// 6 steps of interval 1 give 7 rings; the caps reuse the end rings' positions.
		if v != 7*segments || euler != 2 || boundary != 0 || nonManifold != 0 {
			t.Errorf("rotation %d topology: V=%d euler=%d boundary=%d nonManifold=%d, want V=%d and a closed sphere-like solid", rot, v, euler, boundary, nonManifold, 7*segments)
		}
		// A regular 12-gon of circumradius r has area 3r^2.
		assertApprox(t, "tube volume", res.Volume(), 3*radius*radius*6, 1e-2)

		var side, startCap, endCap int
		for i, p := range res.Mesh.Positions {
			n := res.Mesh.Normals[i]
			if math.Abs(float64(n.Z)) > 0.5 {
				// Cap normals point back along the path at its start (+Z) and forward at its end (-Z).
				switch {
				case math.Abs(float64(p.Z)) < 1e-4 && n.Z > 0.999:
					startCap++
				case math.Abs(float64(p.Z)+6) < 1e-4 && n.Z < -0.999:
					endCap++
				default:
					t.Errorf("rotation %d: cap vertex %v has normal %v", rot, p, n)
				}
				continue
			}
			side++
			l := math.Hypot(float64(p.X), float64(p.Y))
			want := math3d.Vec3{X: float32(float64(p.X) / l), Y: float32(float64(p.Y) / l)}
			if d := math.Abs(float64(n.X-want.X)) + math.Abs(float64(n.Y-want.Y)) + math.Abs(float64(n.Z)); !(d <= 1e-4) {
				t.Errorf("rotation %d: side vertex %v has normal %v, want radial %v", rot, p, n, want)
			}
		}
		if side == 0 || startCap == 0 || endCap == 0 {
			t.Errorf("rotation %d: side=%d startCap=%d endCap=%d vertices, want all present", rot, side, startCap, endCap)
		}
	}
}

func TestTubeUVs(t *testing.T) {
	solid, err := csg.Tube{Path: straightZ(), Radius: 0.5, Segments: 8, Interval: 1}.Build()
	if err != nil {
		t.Fatal(err)
	}
	res := solid.ToMesh()
	for i, uv := range res.Mesh.UVs {
		if !(uv.X >= -1e-6) || !(uv.X <= 1+1e-6) || !(uv.Y >= -1e-6) || !(uv.Y <= 1+1e-6) {
			t.Fatalf("UV %d = %v, want both in [0, 1]", i, uv)
		}
	}
}

func TestTubeJoinedClosedPathHasNoCaps(t *testing.T) {
	loop := math3d.NewCatmullRom3D([]math3d.Vec3{
		{X: 3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: 3},
		{X: -3, Y: 0, Z: 0},
		{X: 0, Y: 0, Z: -3},
	}, true)
	const segments = 10
	solid, err := csg.Tube{Path: loop, Radius: 0.4, Segments: segments, Interval: 0.5, Rotation: csg.PathRotationPathFollow, Joined: true}.Build()
	if err != nil {
		t.Fatal(err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	if !(res.Volume() > 0) {
		t.Errorf("joined tube volume = %v, want > 0", res.Volume())
	}
	v, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh)
	// A torus-like closed tube: no seam gap (no boundary edges) and no caps (genus 1).
	if euler != 0 || boundary != 0 || nonManifold != 0 || v%segments != 0 {
		t.Errorf("joined tube topology: V=%d euler=%d boundary=%d nonManifold=%d, want V a multiple of %d and 0/0/0", v, euler, boundary, nonManifold, segments)
	}
}

func TestTubeDefaultsAndErrors(t *testing.T) {
	solid, err := csg.Tube{Path: straightZ(), Radius: 0.5}.Build()
	if err != nil {
		t.Fatalf("default segments: %v", err)
	}
	// 16 default path steps give 17 rings of the 24 default segments.
	if v, _, _, _, _, _ := meshTopology(solid.ToMesh().Mesh); v != 17*24 {
		t.Errorf("default tube V = %d, want %d", v, 17*24)
	}
	for _, tc := range []struct {
		name string
		tube csg.Tube
	}{
		{"zero radius", csg.Tube{Path: straightZ(), Radius: 0}},
		{"negative radius", csg.Tube{Path: straightZ(), Radius: -1}},
		{"NaN radius", csg.Tube{Path: straightZ(), Radius: float32(math.NaN())}},
		{"nil path", csg.Tube{Radius: 1}},
		{"bad rotation", csg.Tube{Path: straightZ(), Radius: 1, Rotation: csg.PathRotation(99)}},
	} {
		if _, err := tc.tube.Build(); !errors.Is(err, csg.ErrInvalidInput) {
			t.Errorf("%s: err = %v, want ErrInvalidInput", tc.name, err)
		}
	}
}

func TestTubeBooleansWithBox(t *testing.T) {
	tube, err := csg.Tube{Path: straightZ(), Radius: 0.5, Segments: 16, Interval: 1}.Build()
	if err != nil {
		t.Fatal(err)
	}
	box, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 2})
	if err != nil {
		t.Fatal(err)
	}
	box = box.Transform(math3d.Translate(math3d.Vec3{Z: -3}))
	tubeVol := tube.ToMesh().Volume()
	for _, tc := range []struct {
		name string
		op   func() (*csg.Solid, error)
		want float64
	}{
		// The tube runs through the box's full 2-unit depth, so the overlap is a third of the tube.
		{"union", func() (*csg.Solid, error) { return box.Union(tube) }, 8 + tubeVol*2/3},
		{"subtract", func() (*csg.Solid, error) { return box.Subtract(tube) }, 8 - tubeVol/3},
	} {
		s, err := tc.op()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		res := s.ToMesh()
		assertValidMesh(t, res)
		assertApprox(t, tc.name+" volume", res.Volume(), tc.want, 2e-2)
		if _, _, _, _, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 {
			t.Errorf("%s: boundary=%d nonManifold=%d, want a closed solid", tc.name, boundary, nonManifold)
		}
	}
}

// TestTubeFlippedWindingKeepsOutwardNormals covers PathRotationPolygon along +Z, where the sweep flips its winding: the tube's side normals still point away from the path.
func TestTubeFlippedWindingKeepsOutwardNormals(t *testing.T) {
	plusZ := math3d.NewCubicBezier3D(math3d.Vec3{}, math3d.Vec3{Z: 2}, math3d.Vec3{Z: 4}, math3d.Vec3{Z: 6})
	solid, err := csg.Tube{Path: plusZ, Radius: 0.5, Segments: 8, Interval: 1, Rotation: csg.PathRotationPolygon}.Build()
	if err != nil {
		t.Fatal(err)
	}
	res := solid.ToMesh()
	assertValidMesh(t, res)
	if !(res.Volume() > 0) {
		t.Fatalf("volume = %v, want > 0", res.Volume())
	}
	for i, p := range res.Mesh.Positions {
		n := res.Mesh.Normals[i]
		if math.Abs(float64(n.Z)) > 0.5 {
			continue
		}
		if dot := float64(n.X*p.X + n.Y*p.Y); !(dot > 0) {
			t.Fatalf("side vertex %v has normal %v pointing inward", p, n)
		}
	}
}

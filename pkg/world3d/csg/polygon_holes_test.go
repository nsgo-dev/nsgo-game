package csg_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/world3d/csg"
)

// square returns the axis-aligned square of half-size r centered on (cx, cy), wound clockwise or counter-clockwise.
func square(cx, cy, r float32, ccw bool) []math3d.Vec2 {
	pts := []math3d.Vec2{{X: cx - r, Y: cy - r}, {X: cx + r, Y: cy - r}, {X: cx + r, Y: cy + r}, {X: cx - r, Y: cy + r}}
	if !ccw {
		pts[1], pts[3] = pts[3], pts[1]
	}
	return pts
}

func assertClosed(t *testing.T, label string, res csg.Result, wantEuler int) {
	t.Helper()
	assertValidMesh(t, res)
	if _, _, _, euler, boundary, nonManifold := meshTopology(res.Mesh); boundary != 0 || nonManifold != 0 || euler != wantEuler {
		t.Errorf("%s topology: euler=%d boundary=%d nonManifold=%d, want %d/0/0", label, euler, boundary, nonManifold, wantEuler)
	}
}

func TestPolygonHolesDepth(t *testing.T) {
	for _, tc := range []struct {
		name      string
		points    []math3d.Vec2
		holes     [][]math3d.Vec2
		area      float64
		wantEuler int
	}{
		{"washer", square(0, 0, 2, true), [][]math3d.Vec2{square(0, 0, 1, true)}, 16 - 4, 0},
		{"hole wound like the outline", square(0, 0, 2, false), [][]math3d.Vec2{square(0, 0, 1, false)}, 16 - 4, 0},
		{"two holes", square(0, 0, 2, true), [][]math3d.Vec2{square(-1, 0, 0.5, true), square(1, 0, 0.5, false)}, 16 - 2, -2},
		{"three holes in a row on one line", square(0, 0, 3, true), [][]math3d.Vec2{square(-2, 0, 0.5, true), square(0, 0, 0.5, true), square(2, 0, 0.5, true)}, 36 - 3, -4},
		{"concave outline", []math3d.Vec2{{X: 0, Y: 0}, {X: 4, Y: 0}, {X: 4, Y: 4}, {X: 3, Y: 4}, {X: 3, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 4}, {X: 0, Y: 4}}, [][]math3d.Vec2{square(3.5, 2.5, 0.25, true), square(0.5, 2.5, 0.25, true)}, 16 - 6 - 0.5, -2},
		{"triangle hole", square(0, 0, 2, true), [][]math3d.Vec2{{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 0, Y: 1}}}, 16 - 2, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := csg.Polygon{Points: tc.points, Holes: tc.holes, Depth: 0.5}.Build()
			if err != nil {
				t.Fatal(err)
			}
			res := s.ToMesh()
			assertClosed(t, tc.name, res, tc.wantEuler)
			assertApprox(t, "volume", res.Volume(), tc.area*0.5, 1e-4)
		})
	}
}

// TestPolygonHoleWallsFaceTheHole pins that a hole's side walls face into the hole, away from the solid.
func TestPolygonHoleWallsFaceTheHole(t *testing.T) {
	s, err := csg.Polygon{Points: square(0, 0, 2, true), Holes: [][]math3d.Vec2{square(0, 0, 1, true)}, Depth: 1}.Build()
	if err != nil {
		t.Fatal(err)
	}
	m := s.ToMesh().Mesh
	walls := 0
	for i, p := range m.Positions {
		n := m.Normals[i]
		if math.Abs(float64(n.Z)) > 1e-3 || math.Abs(float64(p.X)) > 1.001 || math.Abs(float64(p.Y)) > 1.001 {
			continue
		}
		walls++
		if n.X*p.X+n.Y*p.Y >= 0 {
			t.Errorf("hole wall vertex %v has normal %v pointing away from the hole center", p, n)
		}
	}
	if walls == 0 {
		t.Fatal("no hole wall vertices found")
	}
}

func TestPolygonHolesSpin(t *testing.T) {
	// Profile [1,3]x[-1,1] minus [1.5,2.5]x[-0.5,0.5]: area 3, centroid X 2.
	outline, holes := square(2, 0, 1, true), [][]math3d.Vec2{square(2, 0, 0.5, true)}
	full, err := csg.Polygon{Points: outline, Holes: holes, Mode: csg.PolygonSpin, SpinDegrees: 360, SpinSides: 64}.Build()
	if err != nil {
		t.Fatal(err)
	}
	fullRes := full.ToMesh()
	// A hollow ring: two nested torus-shaped surfaces, each with Euler 0.
	assertClosed(t, "spin 360", fullRes, 0)
	assertApprox(t, "spin 360 volume", fullRes.Volume(), 2*math.Pi*2*3, 0.1)

	half, err := csg.Polygon{Points: outline, Holes: holes, Mode: csg.PolygonSpin, SpinDegrees: 180, SpinSides: 32}.Build()
	if err != nil {
		t.Fatal(err)
	}
	halfRes := half.ToMesh()
	// A bent tube with capped ends has genus 1.
	assertClosed(t, "spin 180", halfRes, 0)
	assertApprox(t, "spin 180 volume", halfRes.Volume(), math.Pi*2*3, 0.1)
}

func TestPolygonHolesPath(t *testing.T) {
	outline, holes := square(0, 0, 0.5, true), [][]math3d.Vec2{square(0, 0, 0.25, true)}
	straight := math3d.NewCubicBezier3D(math3d.Vec3{}, math3d.Vec3{Z: -2}, math3d.Vec3{Z: -4}, math3d.Vec3{Z: -6})
	for _, rot := range []csg.PathRotation{csg.PathRotationPath, csg.PathRotationPathFollow, csg.PathRotationPolygon} {
		s, err := csg.Polygon{Points: outline, Holes: holes, Mode: csg.PolygonPath, Path: straight, Interval: 1, Rotation: rot}.Build()
		if err != nil {
			t.Fatalf("rotation %d: %v", rot, err)
		}
		res := s.ToMesh()
		assertClosed(t, "open pipe", res, 0)
		assertApprox(t, "open pipe volume", res.Volume(), (1-0.25)*6, 1e-2)
	}
	loop := math3d.NewCatmullRom3D([]math3d.Vec3{{X: 3}, {Z: 3}, {X: -3}, {Z: -3}}, true)
	s, err := csg.Polygon{Points: outline, Holes: holes, Mode: csg.PolygonPath, Path: loop, Interval: 0.5, Rotation: csg.PathRotationPathFollow, Joined: true}.Build()
	if err != nil {
		t.Fatal(err)
	}
	res := s.ToMesh()
	assertClosed(t, "joined pipe", res, 0)
	if res.Volume() <= 0 {
		t.Errorf("joined pipe volume = %v, want > 0", res.Volume())
	}
}

// TestPolygonHolesInBooleans pins that a holed polygon is a valid boolean operand whose result matches the same solid built by subtracting each hole.
func TestPolygonHolesInBooleans(t *testing.T) {
	washer, err := csg.Polygon{Points: square(0, 0, 2, true), Holes: [][]math3d.Vec2{square(0, 0, 1, true)}, Depth: 1}.Build()
	if err != nil {
		t.Fatal(err)
	}
	slab, err := csg.Box(math3d.Vec3{X: 4, Y: 4, Z: 1})
	if err != nil {
		t.Fatal(err)
	}
	plug, err := csg.Polygon{Points: square(0, 0, 1, true), Depth: 2}.Build()
	if err != nil {
		t.Fatal(err)
	}
	subtracted, err := slab.Subtract(plug)
	if err != nil {
		t.Fatal(err)
	}
	assertApprox(t, "washer vs subtracted slab", washer.ToMesh().Volume(), subtracted.ToMesh().Volume(), 1e-3)

	bar, err := csg.Box(math3d.Vec3{X: 6, Y: 0.5, Z: 0.5})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		op   func(a, b *csg.Solid) (*csg.Solid, error)
		want float64
	}{
		// The bar crosses the washer along X: 6*0.25 of bar, of which 2*2*0.25 overlaps the washer's two arms.
		{"union", (*csg.Solid).Union, 12 + 6*0.25 - 2*0.5*0.25*2},
		{"intersection", (*csg.Solid).Intersect, 2 * 1 * 0.5 * 0.5},
		{"subtract", (*csg.Solid).Subtract, 12 - 2*1*0.5*0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.op(washer, bar)
			if err != nil {
				t.Fatal(err)
			}
			res := got.ToMesh()
			assertValidMesh(t, res)
			assertApprox(t, "volume", res.Volume(), tc.want, 1e-3)
		})
	}
}

func TestValidatePolygonHoles(t *testing.T) {
	outline := square(0, 0, 2, true)
	for _, tc := range []struct {
		name      string
		holes     [][]math3d.Vec2
		wantHole  int // -1: valid; -2: an error about the holes as a whole
		wantIndex int
		complex   bool
	}{
		{"valid", [][]math3d.Vec2{square(0, 0, 1, true)}, -1, 0, false},
		{"point outside", [][]math3d.Vec2{{{X: 0, Y: 0}, {X: 3, Y: 0}, {X: 0, Y: 1}}}, 0, 1, false},
		{"point on the outline", [][]math3d.Vec2{{{X: -2, Y: 0}, {X: 0, Y: -1}, {X: 0, Y: 1}}}, 0, 0, false},
		{"self-intersecting", [][]math3d.Vec2{{{X: -1, Y: -1}, {X: 1, Y: 1}, {X: 1, Y: -1}, {X: -1, Y: 1}}}, 0, -1, false},
		{"zero area", [][]math3d.Vec2{{{X: -1, Y: 0}, {X: 0, Y: 0}, {X: 1, Y: 0}}}, 0, -1, false},
		{"not finite", [][]math3d.Vec2{{{X: -1, Y: 0}, {X: float32(math.NaN()), Y: 0}, {X: 0, Y: 1}}}, 0, 1, false},
		{"holes overlap", [][]math3d.Vec2{square(-0.5, 0, 0.75, true), square(0.5, 0, 0.75, true)}, 1, -1, false},
		{"holes touch", [][]math3d.Vec2{square(-0.5, 0, 0.5, true), square(0.5, 0, 0.5, true)}, 1, -1, false},
		{"hole inside a hole", [][]math3d.Vec2{square(0, 0, 0.25, true), square(0, 0, 1, true)}, 1, -1, false},
		{"too many points", [][]math3d.Vec2{make([]math3d.Vec2, 2045)}, -2, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := csg.ValidatePolygonHoles(outline, tc.holes, csg.PolygonDepth)
			_, buildErr := csg.Polygon{Points: outline, Holes: tc.holes, Depth: 1}.Build()
			if tc.wantHole == -1 {
				if err != nil || buildErr != nil {
					t.Fatalf("ValidatePolygonHoles = %v, Build = %v, want both nil", err, buildErr)
				}
				return
			}
			if err == nil || buildErr == nil || err.Error() != buildErr.Error() {
				t.Fatalf("ValidatePolygonHoles = %v, Build = %v, want the same error", err, buildErr)
			}
			if tc.complex {
				if !errors.Is(err, csg.ErrComplexityLimit) {
					t.Fatalf("err = %v, want ErrComplexityLimit", err)
				}
				return
			}
			if !errors.Is(err, csg.ErrInvalidInput) {
				t.Fatalf("err = %v, want ErrInvalidInput", err)
			}
			var he *csg.PolygonHoleError
			if !errors.As(err, &he) {
				t.Fatalf("err = %T %v, want *PolygonHoleError", err, err)
			}
			if he.Hole != tc.wantHole || he.Index != tc.wantIndex {
				t.Fatalf("PolygonHoleError{Hole: %d, Index: %d}, want {%d, %d}", he.Hole, he.Index, tc.wantHole, tc.wantIndex)
			}
		})
	}
	// An outline error is reported as it is without holes.
	var pe *csg.PolygonPointError
	if err := csg.ValidatePolygonHoles(vec2s([2]float32{1, 0}, [2]float32{-1, 0}, [2]float32{1, 1}), [][]math3d.Vec2{{{X: 0.5, Y: 0.2}, {X: 0.8, Y: 0.2}, {X: 0.8, Y: 0.6}}}, csg.PolygonSpin); !errors.As(err, &pe) || pe.Index != 1 {
		t.Fatalf("spin outline error = %v, want a PolygonPointError at point 1", err)
	}
}

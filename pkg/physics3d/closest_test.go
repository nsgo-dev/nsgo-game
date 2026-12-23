package physics3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

const closestTol = 1e-4

func vec(x, y, z float32) physics3d.Vec3 { return physics3d.Vec3{X: x, Y: y, Z: z} }

func nearPt(a, b physics3d.Vec3) bool { return a.Sub(b).Len() <= closestTol }

func TestClosestPointsSeparated(t *testing.T) {
	unit := vec(1, 1, 1)
	rotZ45 := physics3d.QuatFromAxisAngle(vec(0, 0, 1), math.Pi/4)
	rotatedBox := physics3d.BoxShape(physics3d.Box{HalfExtents: unit})
	rotatedBox.Rot = rotZ45
	sqrt2 := float32(math.Sqrt2)

	tests := []struct {
		name   string
		a, b   physics3d.Shape
		dist   float32
		pa, pb *physics3d.Vec3
	}{
		{
			name: "sphere sphere",
			a:    physics3d.SphereShape(physics3d.Sphere{Radius: 1}),
			b:    physics3d.SphereShape(physics3d.Sphere{Center: vec(5, 0, 0), Radius: 1.5}),
			dist: 2.5, pa: &physics3d.Vec3{X: 1}, pb: &physics3d.Vec3{X: 3.5},
		},
		{
			name: "sphere box",
			a:    physics3d.SphereShape(physics3d.Sphere{Radius: 1}),
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(3, 0, 0), HalfExtents: vec(0.5, 0.5, 0.5)}),
			dist: 1.5, pa: &physics3d.Vec3{X: 1}, pb: &physics3d.Vec3{X: 2.5},
		},
		{
			name: "box box corner to corner",
			a:    physics3d.BoxShape(physics3d.Box{HalfExtents: unit}),
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(4, 5, 6), HalfExtents: unit}),
			dist: float32(math.Sqrt(29)), pa: &physics3d.Vec3{X: 1, Y: 1, Z: 1}, pb: &physics3d.Vec3{X: 3, Y: 4, Z: 5},
		},
		{
			name: "rotated box edge sphere",
			a:    rotatedBox,
			b:    physics3d.SphereShape(physics3d.Sphere{Center: vec(5, 0, 0), Radius: 1}),
			dist: 4 - sqrt2, pa: &physics3d.Vec3{X: sqrt2}, pb: &physics3d.Vec3{X: 4},
		},
		{
			name: "rotated box box face",
			a:    rotatedBox,
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(0, 0, 3), HalfExtents: unit}),
			dist: 1,
		},
		{
			name: "capsule capsule skew",
			a:    physics3d.CapsuleShape(physics3d.Capsule{A: vec(-1, 0, 0), B: vec(1, 0, 0), Radius: 0.5}),
			b:    physics3d.CapsuleShape(physics3d.Capsule{A: vec(0, 3, -1), B: vec(0, 3, 1), Radius: 0.25}),
			dist: 2.25, pa: &physics3d.Vec3{Y: 0.5}, pb: &physics3d.Vec3{Y: 2.75},
		},
		{
			name: "hull sphere",
			a:    physics3d.ConvexHullShape(cubeHull(t, 1)),
			b:    physics3d.SphereShape(physics3d.Sphere{Center: vec(0, 4, 0), Radius: 1}),
			dist: 2, pa: &physics3d.Vec3{Y: 1}, pb: &physics3d.Vec3{Y: 3},
		},
		{
			name: "hull box corner",
			a:    physics3d.ConvexHullShape(cubeHull(t, 1)),
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(-4, -5, -6), HalfExtents: unit}),
			dist: float32(math.Sqrt(29)), pa: &physics3d.Vec3{X: -1, Y: -1, Z: -1}, pb: &physics3d.Vec3{X: -3, Y: -4, Z: -5},
		},
		{
			name: "cylinder side sphere",
			a:    physics3d.CylinderShape(physics3d.Cylinder{A: vec(0, -1, 0), B: vec(0, 1, 0), Radius: 1}),
			b:    physics3d.SphereShape(physics3d.Sphere{Center: vec(3, 0, 0), Radius: 0.5}),
			dist: 1.5, pa: &physics3d.Vec3{X: 1}, pb: &physics3d.Vec3{X: 2.5},
		},
		{
			name: "cylinder rim capsule",
			a:    physics3d.CylinderShape(physics3d.Cylinder{A: vec(0, -1, 0), B: vec(0, 1, 0), Radius: 1}),
			b:    physics3d.CapsuleShape(physics3d.Capsule{A: vec(4, 5, -1), B: vec(4, 5, 1), Radius: 1}),
			dist: 4, pa: &physics3d.Vec3{X: 1, Y: 1}, pb: &physics3d.Vec3{X: 3.4, Y: 4.2},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pa, pb, dist, overlap := physics3d.ClosestPoints(tc.a, tc.b)
			if overlap {
				t.Fatalf("overlap = true for separated shapes")
			}
			if !(math.Abs(float64(dist-tc.dist)) <= closestTol) {
				t.Fatalf("dist = %v, want %v", dist, tc.dist)
			}
			if got := pa.Sub(pb).Len(); !(math.Abs(float64(got-dist)) <= closestTol) {
				t.Fatalf("|pa-pb| = %v, want dist %v", got, dist)
			}
			if tc.pa != nil && !nearPt(pa, *tc.pa) {
				t.Fatalf("pa = %v, want %v", pa, *tc.pa)
			}
			if tc.pb != nil && !nearPt(pb, *tc.pb) {
				t.Fatalf("pb = %v, want %v", pb, *tc.pb)
			}
			if c := physics3d.TestShapes(tc.a, tc.b); c.Hit {
				t.Fatalf("TestShapes reports a hit for a separated pair")
			}
			// Swapping the shapes swaps the points and keeps the distance.
			qb, qa, d2, o2 := physics3d.ClosestPoints(tc.b, tc.a)
			if o2 || !(math.Abs(float64(d2-dist)) <= closestTol) || !nearPt(qa, pa) || !nearPt(qb, pb) {
				t.Fatalf("swapped = (%v, %v, %v, %v), want (%v, %v, %v, false)", qb, qa, d2, o2, pb, pa, dist)
			}
			// The same inputs always give the same answer.
			ra, rb, rd, ro := physics3d.ClosestPoints(tc.a, tc.b)
			if ra != pa || rb != pb || rd != dist || ro != overlap {
				t.Fatalf("second call = (%v, %v, %v, %v), first (%v, %v, %v, %v)", ra, rb, rd, ro, pa, pb, dist, overlap)
			}
		})
	}
}

func TestClosestPointsTouching(t *testing.T) {
	unit := vec(1, 1, 1)
	tests := []struct {
		name string
		a, b physics3d.Shape
		at   *physics3d.Vec3
	}{
		{
			name: "spheres",
			a:    physics3d.SphereShape(physics3d.Sphere{Radius: 1}),
			b:    physics3d.SphereShape(physics3d.Sphere{Center: vec(2, 0, 0), Radius: 1}),
			at:   &physics3d.Vec3{X: 1},
		},
		{
			name: "boxes face to face",
			a:    physics3d.BoxShape(physics3d.Box{HalfExtents: unit}),
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(2, 0, 0), HalfExtents: unit}),
		},
		{
			name: "boxes corner to corner",
			a:    physics3d.BoxShape(physics3d.Box{HalfExtents: unit}),
			b:    physics3d.BoxShape(physics3d.Box{Center: vec(2, 2, 2), HalfExtents: unit}),
			at:   &physics3d.Vec3{X: 1, Y: 1, Z: 1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pa, pb, dist, overlap := physics3d.ClosestPoints(tc.a, tc.b)
			if overlap || dist != 0 {
				t.Fatalf("got dist %v overlap %v, want 0 and false", dist, overlap)
			}
			if !nearPt(pa, pb) {
				t.Fatalf("pa %v and pb %v differ for touching shapes", pa, pb)
			}
			if tc.at != nil && !nearPt(pa, *tc.at) {
				t.Fatalf("pa = %v, want %v", pa, *tc.at)
			}
		})
	}
}

func TestClosestPointsOverlapAgreesWithTestShapes(t *testing.T) {
	unit := vec(1, 1, 1)
	rotated := physics3d.BoxShape(physics3d.Box{Center: vec(1.5, 0, 0), HalfExtents: unit})
	rotated.Rot = physics3d.QuatFromAxisAngle(vec(0, 1, 0), 0.3)
	pairs := []struct {
		name string
		a, b physics3d.Shape
	}{
		{"spheres", physics3d.SphereShape(physics3d.Sphere{Radius: 1}), physics3d.SphereShape(physics3d.Sphere{Center: vec(1.5, 0, 0), Radius: 1})},
		{"concentric spheres", physics3d.SphereShape(physics3d.Sphere{Radius: 1}), physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})},
		{"boxes", physics3d.BoxShape(physics3d.Box{HalfExtents: unit}), physics3d.BoxShape(physics3d.Box{Center: vec(1.5, 0.5, 0), HalfExtents: unit})},
		{"oriented box", physics3d.BoxShape(physics3d.Box{HalfExtents: unit}), rotated},
		{"capsule box", physics3d.CapsuleShape(physics3d.Capsule{A: vec(0, -2, 0), B: vec(0, 2, 0), Radius: 0.5}), physics3d.BoxShape(physics3d.Box{Center: vec(1.2, 0, 0), HalfExtents: unit})},
		{"hull cylinder", physics3d.ConvexHullShape(cubeHull(t, 1)), physics3d.CylinderShape(physics3d.Cylinder{A: vec(0, 0.5, 0), B: vec(0, 2.5, 0), Radius: 0.5})},
	}
	for _, tc := range pairs {
		t.Run(tc.name, func(t *testing.T) {
			c := physics3d.TestShapes(tc.a, tc.b)
			if !c.Hit {
				t.Fatalf("TestShapes reports no hit; the pair must overlap")
			}
			pa, pb, dist, overlap := physics3d.ClosestPoints(tc.a, tc.b)
			if !overlap || dist != 0 || pa != c.Point || pb != c.Point {
				t.Fatalf("got (%v, %v, %v, %v), want (%v, %v, 0, true)", pa, pb, dist, overlap, c.Point, c.Point)
			}
		})
	}
}

func TestClosestPointsCompound(t *testing.T) {
	ball := physics3d.SphereShape(physics3d.Sphere{Radius: 0.5})
	compound := physics3d.CompoundShape(
		physics3d.CompoundChild{Shape: ball, Offset: vec(-5, 0, 0)},
		physics3d.CompoundChild{Shape: ball, Offset: vec(2, 0, 0)},
	)
	target := physics3d.SphereShape(physics3d.Sphere{Center: vec(5, 0, 0), Radius: 1})
	pa, pb, dist, overlap := physics3d.ClosestPoints(compound, target)
	if overlap || !(math.Abs(float64(dist-1.5)) <= closestTol) || !nearPt(pa, vec(2.5, 0, 0)) || !nearPt(pb, vec(4, 0, 0)) {
		t.Fatalf("got (%v, %v, %v, %v), want ((2.5,0,0), (4,0,0), 1.5, false)", pa, pb, dist, overlap)
	}
	qa, qb, d2, _ := physics3d.ClosestPoints(target, compound)
	if !(math.Abs(float64(d2-1.5)) <= closestTol) || !nearPt(qa, pb) || !nearPt(qb, pa) {
		t.Fatalf("swapped got (%v, %v, %v)", qa, qb, d2)
	}

	inside := physics3d.SphereShape(physics3d.Sphere{Center: vec(2.2, 0, 0), Radius: 0.5})
	if _, _, d, o := physics3d.ClosestPoints(compound, inside); !o || d != 0 || !physics3d.TestShapes(compound, inside).Hit {
		t.Fatalf("overlapping child: dist %v overlap %v", d, o)
	}
}

func TestClosestPointsNothingToMeasure(t *testing.T) {
	ball := physics3d.SphereShape(physics3d.Sphere{Radius: 1})
	for name, s := range map[string]physics3d.Shape{
		"empty compound":   physics3d.CompoundShape(),
		"flat cylinder":    physics3d.CylinderShape(physics3d.Cylinder{A: vec(0, 0, 0), B: vec(0, 0, 0), Radius: 1}),
		"thin cylinder":    physics3d.CylinderShape(physics3d.Cylinder{A: vec(0, 0, 0), B: vec(0, 1, 0)}),
		"hull with no geo": physics3d.ConvexHullShape(physics3d.ConvexHull{}),
	} {
		pa, pb, dist, overlap := physics3d.ClosestPoints(s, ball)
		if !math.IsInf(float64(dist), 1) || overlap || pa != (physics3d.Vec3{}) || pb != (physics3d.Vec3{}) {
			t.Errorf("%s: got (%v, %v, %v, %v), want zero points, +Inf, false", name, pa, pb, dist, overlap)
		}
	}
}

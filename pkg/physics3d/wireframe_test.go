package physics3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func TestMat4DegenerateInputs(t *testing.T) {
	if got := physics3d.Mat4Perspective(0, 1, 0.1, 10); got != physics3d.Mat4Identity() {
		t.Fatalf("zero fov perspective = %v, want identity", got)
	}
	if got := physics3d.Mat4Perspective(1, 1, 10, 5); got != physics3d.Mat4Identity() {
		t.Fatalf("near >= far perspective = %v, want identity", got)
	}
	if got := physics3d.Mat4Ortho(1, 1, -1, 1, 0.1, 10); got != physics3d.Mat4Identity() {
		t.Fatalf("degenerate ortho = %v, want identity", got)
	}
	// Camera looking straight down along -Y with world up +Y must stay finite.
	view := physics3d.Mat4LookAt(
		physics3d.Vec3{X: 0, Y: 10, Z: 0},
		physics3d.Vec3{X: 0, Y: 0, Z: 0},
		physics3d.Vec3{X: 0, Y: 1, Z: 0},
	)
	for i, v := range view {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("top-down LookAt[%d] = %v", i, v)
		}
	}
}

func TestBoxEdges(t *testing.T) {
	b := physics3d.Box{
		Center:      physics3d.Vec3{X: 1, Y: 2, Z: -3},
		HalfExtents: physics3d.Vec3{X: 0.5, Y: 1.5, Z: 2},
	}
	edges := physics3d.BoxEdges(b)
	mn, mx := b.Min(), b.Max()

	seen := make(map[[2]physics3d.Vec3]bool, 12)
	cornerCount := make(map[physics3d.Vec3]int, 8)
	for i, e := range edges {
		for _, p := range e {
			if (p.X != mn.X && p.X != mx.X) || (p.Y != mn.Y && p.Y != mx.Y) || (p.Z != mn.Z && p.Z != mx.Z) {
				t.Fatalf("edge %d endpoint %v is not a box corner (min=%v max=%v)", i, p, mn, mx)
			}
			cornerCount[p]++
		}
		diffs := 0
		if e[0].X != e[1].X {
			diffs++
		}
		if e[0].Y != e[1].Y {
			diffs++
		}
		if e[0].Z != e[1].Z {
			diffs++
		}
		if diffs != 1 {
			t.Fatalf("edge %d (%v -> %v) differs in %d axes, want 1", i, e[0], e[1], diffs)
		}
		if seen[e] || seen[[2]physics3d.Vec3{e[1], e[0]}] {
			t.Fatalf("duplicate box edge %d: %v", i, e)
		}
		seen[e] = true
	}
	if len(cornerCount) != 8 {
		t.Fatalf("got %d unique corners, want 8", len(cornerCount))
	}
	for c, n := range cornerCount {
		if n != 3 {
			t.Fatalf("corner %v has degree %d, want 3", c, n)
		}
	}
}

func TestSphereEdges(t *testing.T) {
	s := physics3d.Sphere{Center: physics3d.Vec3{X: 2, Y: -1, Z: 4}, Radius: 1.5}
	edges := physics3d.SphereEdges(s, 16)
	if len(edges) != 48 {
		t.Fatalf("got %d sphere edges, want 48", len(edges))
	}
	for i, e := range edges {
		for _, p := range e {
			if !approx(p.Dist(s.Center), s.Radius, 1e-4) {
				t.Fatalf("sphere edge %d vertex %v distance %v, want %v", i, p, p.Dist(s.Center), s.Radius)
			}
		}
	}
	var xy, xz, yz int
	for _, e := range edges {
		if approx(e[0].Z, s.Center.Z, 1e-5) && approx(e[1].Z, s.Center.Z, 1e-5) {
			xy++
		}
		if approx(e[0].Y, s.Center.Y, 1e-5) && approx(e[1].Y, s.Center.Y, 1e-5) {
			xz++
		}
		if approx(e[0].X, s.Center.X, 1e-5) && approx(e[1].X, s.Center.X, 1e-5) {
			yz++
		}
	}
	if xy != 16 || xz != 16 || yz != 16 {
		t.Fatalf("great circle counts XY=%d XZ=%d YZ=%d, want 16 each", xy, xz, yz)
	}
	if got := physics3d.SphereEdges(physics3d.Sphere{Radius: 0}, 16); got != nil {
		t.Fatalf("zero-radius sphere edges = %v, want nil", got)
	}
}

func TestCapsuleEdgesVerticalAndTilted(t *testing.T) {
	distToSeg := func(a, b, p physics3d.Vec3) float32 {
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 == 0 {
			return p.Dist(a)
		}
		t := p.Sub(a).Dot(ab) / l2
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		return p.Dist(a.Add(ab.Scale(t)))
	}

	cases := []struct {
		name string
		cap  physics3d.Capsule
	}{
		{"vertical", physics3d.VerticalCapsule(physics3d.Vec3{X: 1, Y: 2, Z: -1}, 0.5, 2.5)},
		{"tilted", physics3d.Capsule{A: physics3d.Vec3{X: -1, Y: 0, Z: 2}, B: physics3d.Vec3{X: 2, Y: 3, Z: 1}, Radius: 0.75}},
		{"horizontal_x", physics3d.Capsule{A: physics3d.Vec3{X: -2}, B: physics3d.Vec3{X: 2}, Radius: 0.4}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			edges := physics3d.CapsuleEdges(tc.cap, 16)
			if len(edges) != 68 {
				t.Fatalf("got %d capsule edges, want 68", len(edges))
			}
			axis := tc.cap.B.Sub(tc.cap.A).Norm()
			apexA := tc.cap.A.Sub(axis.Scale(tc.cap.Radius))
			apexB := tc.cap.B.Add(axis.Scale(tc.cap.Radius))
			sawApexA, sawApexB := false, false
			for i, e := range edges {
				for _, p := range e {
					if d := distToSeg(tc.cap.A, tc.cap.B, p); !approx(d, tc.cap.Radius, 1e-4) {
						t.Fatalf("edge %d vertex %v dist to segment = %v, want %v", i, p, d, tc.cap.Radius)
					}
					if approxVec(p, apexA, 1e-4) {
						sawApexA = true
					}
					if approxVec(p, apexB, 1e-4) {
						sawApexB = true
					}
				}
			}
			if !sawApexA || !sawApexB {
				t.Fatalf("capsule wireframe missing hemisphere apexes (A=%v B=%v)", sawApexA, sawApexB)
			}
		})
	}

	deg := physics3d.Capsule{A: physics3d.Vec3{Y: 1}, B: physics3d.Vec3{Y: 1}, Radius: 0.5}
	if got := physics3d.CapsuleEdges(deg, 12); len(got) != 36 {
		t.Fatalf("degenerate capsule edges = %d, want 36 (sphere)", len(got))
	}
}

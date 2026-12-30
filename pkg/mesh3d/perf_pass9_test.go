package mesh3d

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestMikkAcos32Precision(t *testing.T) {
	if got := mikkAcos32(1); got != 0 {
		t.Fatalf("mikkAcos32(1) = %g, want 0", got)
	}
	if got := mikkAcos32(-1); got != float32(math.Pi) {
		t.Fatalf("mikkAcos32(-1) = %g, want %g", got, float32(math.Pi))
	}
	var maxErr float64
	const steps = 20000
	for i := 0; i <= steps; i++ {
		c := float32(-1.0 + 2.0*float64(i)/steps)
		got := mikkAcos32(c)
		want := float32(math.Acos(float64(c)))
		err := math.Abs(float64(got - want))
		if math.IsNaN(err) || err > maxErr {
			maxErr = err
		}
	}
	if !(maxErr <= 3e-7) {
		t.Fatalf("mikkAcos32 max abs error = %g, want <= 3e-7", maxErr)
	}
}

func TestMikkTSpaceSubdividedSphereOrthonormal(t *testing.T) {
	m := makeMikkBenchSphere(64, 48)
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	if len(m.Tangents) != len(m.Positions) {
		t.Fatalf("tangents = %d, want %d", len(m.Tangents), len(m.Positions))
	}
	for i, tg := range m.Tangents {
		n := m.Normals[i]
		tan := math3d.Vec3{X: tg.X, Y: tg.Y, Z: tg.Z}
		if d := math.Abs(float64(tan.Dot(n))); !(d <= 1e-5) {
			t.Fatalf("vertex %d: dot(T, N) = %g, want <= 1e-5", i, d)
		}
		if l := math.Abs(float64(tan.Len() - 1)); !(l <= 1e-5) {
			t.Fatalf("vertex %d: |T| = %g, want 1", i, tan.Len())
		}
		if tg.W != 1 && tg.W != -1 {
			t.Fatalf("vertex %d: W = %g, want +-1", i, tg.W)
		}
	}
}

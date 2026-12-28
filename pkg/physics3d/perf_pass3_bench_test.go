package physics3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func BenchmarkOrientedBoxBox(b *testing.B) {
	boxA := physics3d.Box{Center: physics3d.Vec3{X: 0, Y: 0, Z: 0}, HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	boxB := physics3d.Box{Center: physics3d.Vec3{X: 0.4, Y: 0.3, Z: 0.2}, HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	rotA := physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 0, Y: 1, Z: 0}, 0.4)
	rotB := physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1, Y: 0.5, Z: 0.2}.Norm(), 0.7)
	b.ReportAllocs()
	for b.Loop() {
		c := physics3d.TestOrientedBoxBox(boxA, rotA, boxB, rotB)
		if !c.Hit {
			b.Fatal("expected hit")
		}
	}
}

func BenchmarkWorldStaticHeavySubstep(b *testing.B) {
	w := physics3d.NewWorld()
	w.DisableSleep = true
	w.Workers = 1
	floor := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 100, Y: 0.5, Z: 100}})
	w.AddBody(physics3d.NewStaticBody(floor, physics3d.Vec3{Y: -0.5}))
	// 2,000 static props + 20 active dynamic bodies (realistic game level ratio).
	prop := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	for i := range 2000 {
		x := float32(i%50) * 3.0
		z := float32(i/50) * 3.0
		w.AddBody(physics3d.NewStaticBody(prop, physics3d.Vec3{X: x, Y: 0.5, Z: z}))
	}
	for i := range 20 {
		w.AddBody(physics3d.NewDynamicBody(prop, physics3d.Vec3{X: float32(i)*2.0 + 1.5, Y: 0.5, Z: 1.5}, 1))
	}
	for range 5 {
		w.Step(perfStep3D)
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

package physics3d_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

const perfStep3D = time.Second / 60

// boxPile3DScene builds colsX*colsZ*rows unit cubes arranged in independent
// columns on a wide static floor.
func boxPile3DScene(colsX, colsZ, rows int, disableSleep bool, workers int) *physics3d.World {
	w := physics3d.NewWorld()
	w.DisableSleep = disableSleep
	w.Workers = workers
	spanX := float32(colsX) * 1.2
	spanZ := float32(colsZ) * 1.2
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: spanX + 10, Y: 0.5, Z: spanZ + 10}}),
		physics3d.Vec3{X: spanX * 0.5, Y: -0.5, Z: spanZ * 0.5},
	))
	cube := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	for r := range rows {
		y := 0.5 + float32(r)*1.0
		for cz := range colsZ {
			z := float32(cz) * 1.2
			for cx := range colsX {
				x := float32(cx) * 1.2
				w.AddBody(physics3d.NewDynamicBody(cube, physics3d.Vec3{X: x, Y: y, Z: z}, 1))
			}
		}
	}
	return w
}

// BenchmarkWorld2000Boxes measures a 2,000-cube active pile (20x20x5) on one core.
func BenchmarkWorld2000Boxes(b *testing.B) {
	w := boxPile3DScene(20, 20, 5, true, 1)
	for range 5 {
		w.Step(perfStep3D)
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

// BenchmarkWorld2000BoxesWorkers8 measures the same 2,000-cube active pile solved across 8 worker goroutines.
func BenchmarkWorld2000BoxesWorkers8(b *testing.B) {
	w := boxPile3DScene(20, 20, 5, true, 8)
	for range 5 {
		w.Step(perfStep3D)
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

// BenchmarkWorld10000Boxes measures a 10,000-cube active pile (50x40x5) on one core.
func BenchmarkWorld10000Boxes(b *testing.B) {
	w := boxPile3DScene(50, 40, 5, true, 1)
	for range 2 {
		w.Step(perfStep3D)
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

// BenchmarkWorld10000Sparse measures 10,000 awake non-overlapping dynamic cubes in a sparse 3D field.
func BenchmarkWorld10000Sparse(b *testing.B) {
	w := physics3d.NewWorld()
	w.Gravity = physics3d.Vec3{}
	w.DisableSleep = true
	cube := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
	for i := range 10000 {
		x := float32(i%100) * 10
		z := float32(i/100) * 10
		w.AddBody(physics3d.NewDynamicBody(cube, physics3d.Vec3{X: x, Y: 5, Z: z}, 1))
	}
	for range 2 {
		w.Step(perfStep3D)
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

// BenchmarkWorldSleeping measures a settled sleeping world of 2,000 cubes resting on a static floor.
func BenchmarkWorldSleeping(b *testing.B) {
	w := boxPile3DScene(25, 20, 4, false, 1)
	for range 60 {
		w.Step(perfStep3D)
	}
	for _, body := range w.Bodies() {
		if !body.Static && !body.Sleeping {
			b.Fatalf("body %d did not settle to sleep before benchmark", body.ID)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		w.Step(perfStep3D)
	}
}

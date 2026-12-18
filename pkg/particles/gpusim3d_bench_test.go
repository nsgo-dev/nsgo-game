package particles

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const bench200kStep = 16 * time.Millisecond

func bench200kConfig() Emitter3DConfig {
	return Emitter3DConfig{
		Simulation:    SimulationGPU,
		MaxParticles:  200_000,
		Rate:          100_000,
		LifetimeMin:   1500 * time.Millisecond,
		LifetimeMax:   2500 * time.Millisecond,
		Shape:         Box(40, 1, 40),
		SpeedMin:      1,
		SpeedMax:      3,
		Spread:        0.3,
		Gravity:       math3d.Vec3{Y: -9.8},
		Drag:          0.4,
		SizeMin:       0.02,
		SizeMax:       0.05,
		SizeCurve:     FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.5}},
		AlphaCurve:    FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		ColorCurve:    ColorCurve{{T: 0, Color: core.RGBA(0xa0c8ff, 1)}, {T: 1, Color: core.RGBA(0x6080c0, 1)}},
		Seed:          1639,
		RotationCurve: FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 1}},
	}
}

// BenchmarkEmitter3D200kStepAndPack is the engine goroutine's cost per frame for a 200,000-particle rain effect on the CPU path: stepping every particle and packing every instance for upload.
func BenchmarkEmitter3D200kStepAndPack(b *testing.B) {
	e := NewEmitter3D(bench200kConfig())
	for range 180 {
		e.Step(bench200kStep)
	}
	buf := e.AppendInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		e.Step(bench200kStep)
		buf = e.AppendInstances(buf[:0], math3d.Vec3Right(), math3d.Vec3Up())
	}
	b.ReportMetric(float64(e.Count()), "particles")
}

// BenchmarkGPUEmitter3D200kStep is the engine goroutine's cost per frame for the same effect on a GPUEmitter3D: emitting the new particles and keeping their slots, with the queue Simulate would upload dropped each frame. The GPU's own time needs a real device and is not measured here.
func BenchmarkGPUEmitter3D200kStep(b *testing.B) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := NewGPUEmitter3D(nil, sr.Device(), bench200kConfig(), GPUEmitter3DOptions{})
	if err != nil {
		b.Fatal(err)
	}
	defer g.Close()
	step := func() {
		g.Step(bench200kStep)
		g.dropQueue()
	}
	for range 180 {
		step()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		step()
	}
	b.ReportMetric(float64(g.Count()), "particles")
}

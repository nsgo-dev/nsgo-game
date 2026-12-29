package camera_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func BenchmarkDirectorStep2DWithImpulse(b *testing.B) {
	cam := &tilemap.Camera{Width: 1280, Height: 720, Zoom: 1}
	d := camera.NewDirector2D(cam)
	v := camera.NewFixed2D("main", 100, 50, 1)
	d.Add(v, 10)
	d.Snap()
	src := &camera.ImpulseSource{
		Profile: camera.ImpulseProfile{
			PositionAmplitude: math3d.Vec3{X: 16, Y: 16, Z: 0},
			RotationAmplitude: math3d.Vec3{X: 0, Y: 0, Z: 0.08},
			Frequency:         12,
			Decay:             0.0001,
		},
		Seed: 42,
	}
	d.Impulse(src, 1.0)
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i&1023 == 0 {
			d.ClearImpulses()
			d.Impulse(src, 1.0)
		}
		d.Step(dt)
	}
}

func BenchmarkDirectorStep3DWithImpulse(b *testing.B) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	d := camera.NewDirector3D(cam)
	v := camera.NewFixed3D("main", math3d.Vec3{Z: 5}, math3d.QuatIdentity())
	d.Add(v, 10)
	d.Snap()
	src := &camera.ImpulseSource{
		Profile: camera.ImpulseProfile{
			PositionAmplitude: math3d.Vec3{X: 0.35, Y: 0.35, Z: 0.15},
			RotationAmplitude: math3d.Vec3{X: 0.03, Y: 0.03, Z: 0.04},
			Frequency:         18,
			Decay:             0.0001,
		},
		Seed: 42,
	}
	d.Impulse(src, 1.0)
	const dt = time.Second / 60
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if i&1023 == 0 {
			d.ClearImpulses()
			d.Impulse(src, 1.0)
		}
		d.Step(dt)
	}
}

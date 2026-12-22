package particles

import (
	"bytes"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestEmitter3DReturnsToTrailFreeKernelsAfterTrailsFade checks that removing a 3D trail drops the per-particle trail slots, so a 40000-particle emitter steps like one that never had a trail (#4578).
func TestEmitter3DReturnsToTrailFreeKernelsAfterTrailsFade(t *testing.T) {
	const n = 40000
	cfg := Emitter3DConfig{
		MaxParticles: n, LifetimeMin: 10 * time.Second, LifetimeMax: 10 * time.Second,
		SpeedMin: 1, SpeedMax: 3, Spread: 1, Gravity: math3d.Vec3{Y: -9.8}, Seed: 4578,
		Trail: &Trail3DConfig{MaxPoints: 4, Lifetime: 100 * time.Millisecond},
	}
	for _, remove := range []struct {
		name string
		fn   func(e *Emitter3D)
	}{
		{"DetachTrail3D", func(e *Emitter3D) { e.DetachTrail3D() }},
		{"ReloadConfig", func(e *Emitter3D) {
			c := e.Config()
			c.Trail = nil
			e.ReloadConfig(c)
		}},
		{"Trail field", func(e *Emitter3D) { e.Trail = nil }},
	} {
		t.Run(remove.name, func(t *testing.T) {
			e := NewEmitter3D(cfg)
			e.Burst(n)
			for range 3 {
				e.Step(time.Second / 60)
			}
			if e.TrailCount() != n {
				t.Fatalf("TrailCount = %d, want %d", e.TrailCount(), n)
			}
			remove.fn(e)
			for e.TrailCount() > 0 {
				e.Step(time.Second / 60)
			}
			if len(e.particleTrails) != 0 || len(e.fadingTrails) != 0 {
				t.Fatalf("after the trails faded particleTrails has %d slots and fadingTrails %d, want both empty", len(e.particleTrails), len(e.fadingTrails))
			}

			// A never-trailed emitter in the same state steps to the same bytes.
			plain := NewEmitter3D(Emitter3DConfig{MaxParticles: n, Gravity: cfg.Gravity, Seed: cfg.Seed})
			plain.count = e.count
			plain.pos = slices.Clone(e.pos)
			plain.vel = slices.Clone(e.vel)
			plain.age = slices.Clone(e.age)
			plain.life = slices.Clone(e.life)
			plain.invLife = slices.Clone(e.invLife)
			plain.baseSize = slices.Clone(e.baseSize)
			plain.initRot = slices.Clone(e.initRot)
			plain.rotSpeed = slices.Clone(e.rotSpeed)
			plain.size = slices.Clone(e.size)
			plain.rot = slices.Clone(e.rot)
			plain.alpha = slices.Clone(e.alpha)
			plain.color = slices.Clone(e.color)
			plain.orient = slices.Clone(e.orient)
			plain.angVel = slices.Clone(e.angVel)
			plain.frameStart = slices.Clone(e.frameStart)
			plain.frameIdx = slices.Clone(e.frameIdx)
			plain.simTime = e.simTime
			e.Step(time.Second / 60)
			plain.Step(time.Second / 60)
			camRight, camUp := math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}
			if !bytes.Equal(e.AppendInstances(nil, camRight, camUp), plain.AppendInstances(nil, camRight, camUp)) {
				t.Fatal("formerly trailed emitter stepped to different particles than a never-trailed one")
			}
			if len(e.particleTrails) != 0 {
				t.Fatalf("Step regrew %d trail slots without a Trail", len(e.particleTrails))
			}
		})
	}
}

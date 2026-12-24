package particles_test

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

func Test3DCollisionLifetimeLoss(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Position:     math3d.Vec3{Y: 10},
		MaxParticles: 16,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Gravity:      math3d.Vec3{Y: -40},
		Colliders: []particles.Collider3D{
			{
				Kind:         particles.Collider3DPlane,
				Position:     math3d.Vec3{},
				Normal:       math3d.Vec3Up(),
				Mode:         particles.CollideBounce,
				Bounce:       0.8,
				LifetimeLoss: 0.5,
			},
		},
		SubEmitters: []particles.SubEmitterRule3D{
			{
				Mode:   particles.SubEmitterAtCollision,
				Amount: 1,
				Config: particles.Emitter3DConfig{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
			{
				Mode:   particles.SubEmitterAtEnd,
				Amount: 1,
				Config: particles.Emitter3DConfig{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
		},
	}
	em := particles.NewEmitter3D(cfg)
	em.Burst(1)

	for range 300 {
		em.Step(time.Second / 60)
		if em.Count() == 0 {
			break
		}
	}
	if em.Count() != 0 {
		t.Fatalf("particle still alive after 300 steps, want dead on 2nd collision")
	}
	// 2 collision bursts (1st bounce + 2nd fatal impact) + 1 death burst = 3 total child particles.
	if total := em.TotalCount(); total != 3 {
		t.Fatalf("TotalCount = %d, want 3 (2 collision + 1 death)", total)
	}
}

func Test3DCollisionMinKillSpeed(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Position:     math3d.Vec3{Y: 25},
		MaxParticles: 16,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Gravity:      math3d.Vec3{Y: -500},
		Colliders: []particles.Collider3D{
			{
				Kind:         particles.Collider3DPlane,
				Position:     math3d.Vec3{},
				Normal:       math3d.Vec3Up(),
				Mode:         particles.CollideBounce,
				Bounce:       0.5,
				MinKillSpeed: 50,
			},
		},
		SubEmitters: []particles.SubEmitterRule3D{
			{
				Mode:   particles.SubEmitterAtCollision,
				Amount: 1,
				Config: particles.Emitter3DConfig{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
			{
				Mode:   particles.SubEmitterAtEnd,
				Amount: 1,
				Config: particles.Emitter3DConfig{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
		},
	}
	// Impact 1 speed ~= sqrt(2*500*25) ~= 158.1 -> outgoing ~= 79.1 (>= 50, survives).
	// Impact 2 outgoing ~= 39.5 (< 50, killed on 2nd impact).
	em := particles.NewEmitter3D(cfg)
	em.Burst(1)

	for range 300 {
		em.Step(time.Second / 60)
		if em.Count() == 0 {
			break
		}
	}
	if em.Count() != 0 {
		t.Fatal("3D particle should have been killed once outgoing speed dropped below 50")
	}
	// 2 collision sub-emitter bursts + 1 death sub-emitter burst = 3.
	if total := em.TotalCount(); total != 3 {
		t.Fatalf("TotalCount = %d, want 3 (2 collision + 1 death)", total)
	}
}

func Test3DCollisionStickWorldAndLocal(t *testing.T) {
	t.Run("world space sticks, reports 1 collision, runs curves", func(t *testing.T) {
		cfg := particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 5},
			MaxParticles: 16,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Gravity:      math3d.Vec3{Y: -40},
			SizeMin:      1,
			SizeMax:      1,
			SizeCurve: particles.FloatCurve{
				{T: 0, Value: 1},
				{T: 1, Value: 3},
			},
			ColorCurve: particles.ColorCurve{
				{T: 0, Color: core.Color(0xff0000ff)},
				{T: 1, Color: core.Color(0x0000ffff)},
			},
			Colliders: []particles.Collider3D{
				{
					Kind:     particles.Collider3DPlane,
					Position: math3d.Vec3{},
					Normal:   math3d.Vec3Up(),
					Mode:     particles.CollideStick,
				},
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{
					Mode:   particles.SubEmitterAtCollision,
					Amount: 1,
					Config: particles.Emitter3DConfig{
						MaxParticles: 16,
						LifetimeMin:  10 * time.Second,
						LifetimeMax:  10 * time.Second,
					},
				},
			},
		}
		em := particles.NewEmitter3D(cfg)
		em.Burst(1)

		for range 60 {
			em.Step(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p1 := em.Particle(0)
		if !(math.Abs(float64(p1.Position.Y)) <= 0.01) {
			t.Fatalf("stuck Y = %g, want 0", p1.Position.Y)
		}
		if p1.Velocity != (math3d.Vec3{}) {
			t.Fatalf("stuck vel = %v, want 0", p1.Velocity)
		}
		sizeAt1s := p1.Size
		colorAt1s := p1.Color

		for range 30 {
			em.Step(time.Second / 60)
		}
		p2 := em.Particle(0)
		if p2.Position != p1.Position {
			t.Fatalf("stuck position drifted from %v to %v", p1.Position, p2.Position)
		}
		if !(p2.Size > sizeAt1s+0.2) {
			t.Fatalf("size curve did not advance while stuck: 1s=%g, 1.5s=%g", sizeAt1s, p2.Size)
		}
		if p2.Color == colorAt1s {
			t.Fatalf("color curve did not advance while stuck: %#x", p2.Color)
		}
		// 1 live parent + 1 collision sub-emitter child = 2.
		if total := em.TotalCount(); total != 2 {
			t.Fatalf("TotalCount = %d, want 2 (1 parent + 1 collision child)", total)
		}
	})

	t.Run("local space keeps local contact point when emitter moves", func(t *testing.T) {
		cfg := particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: 2, Y: 5, Z: 3},
			Space:        particles.SpaceLocal,
			MaxParticles: 16,
			LifetimeMin:  3 * time.Second,
			LifetimeMax:  3 * time.Second,
			Gravity:      math3d.Vec3{Y: -40},
			Colliders: []particles.Collider3D{
				{
					Kind:     particles.Collider3DPlane,
					Position: math3d.Vec3{},
					Normal:   math3d.Vec3Up(),
					Mode:     particles.CollideStick,
				},
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{
					Mode:   particles.SubEmitterAtCollision,
					Amount: 1,
					Config: particles.Emitter3DConfig{
						MaxParticles: 16,
						LifetimeMin:  10 * time.Second,
						LifetimeMax:  10 * time.Second,
					},
				},
			},
		}
		em := particles.NewEmitter3D(cfg)
		em.Burst(1)

		for range 60 {
			em.Step(time.Second / 60)
		}
		pBefore := em.Particle(0)
		if !(math.Abs(float64(pBefore.Position.Y-(-5))) <= 0.01) {
			t.Fatalf("local stuck Y = %g, want -5", pBefore.Position.Y)
		}

		em.Position = math3d.Vec3{X: 100, Y: 200, Z: 300}
		for range 30 {
			em.Step(time.Second / 60)
		}
		pAfter := em.Particle(0)
		if pAfter.Position != pBefore.Position {
			t.Fatalf("local stuck position changed from %v to %v", pBefore.Position, pAfter.Position)
		}
		if total := em.TotalCount(); total != 2 {
			t.Fatalf("TotalCount = %d, want 2 (1 parent + 1 collision child)", total)
		}
	})
}

func Test3DCollisionStopAndLegacyKillYAML(t *testing.T) {
	t.Run("mode stop zeroes velocity at contact", func(t *testing.T) {
		cfg, err := particles.UnmarshalConfig3DYAML([]byte(`version: 1
position:
  y: 5
maxParticles: 16
lifetimeMin: 3s
lifetimeMax: 3s
gravity:
  y: -40
colliders:
  - kind: plane
    normal:
      y: 1
    mode: stop
`))
		if err != nil {
			t.Fatalf("UnmarshalConfig3DYAML: %v", err)
		}
		em := particles.NewEmitter3D(cfg)
		em.Burst(1)
		for range 60 {
			em.Step(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p := em.Particle(0)
		if !(math.Abs(float64(p.Position.Y)) <= 0.01) {
			t.Fatalf("stop Y = %g, want 0", p.Position.Y)
		}
		if p.Velocity != (math3d.Vec3{}) {
			t.Fatalf("stop vel = %v, want 0", p.Velocity)
		}
	})

	t.Run("legacy kill: true loads, round-trips, and kills on impact", func(t *testing.T) {
		src := []byte(`version: 1
position:
  y: 5
space: world
shape:
  kind: point
billboard: spherical
blend: alpha
maxParticles: 16
lifetimeMin: 3s
lifetimeMax: 3s
gravity:
  y: -40
colliders:
  - kind: plane
    normal:
      y: 1
    kill: true
`)
		cfg, err := particles.UnmarshalConfig3DYAML(src)
		if err != nil {
			t.Fatalf("UnmarshalConfig3DYAML: %v", err)
		}
		out, err := particles.MarshalConfig3DYAML(cfg)
		if err != nil {
			t.Fatalf("MarshalConfig3DYAML: %v", err)
		}
		if !bytes.Equal(out, src) {
			t.Fatalf("legacy kill round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
		}
		em := particles.NewEmitter3D(cfg)
		em.Burst(1)
		for range 60 {
			em.Step(time.Second / 60)
		}
		if em.Count() != 0 {
			t.Fatalf("legacy kill: true did not kill particle, count = %d", em.Count())
		}
	})

	t.Run("3D new fields round-trip and validation", func(t *testing.T) {
		src := []byte(`version: 1
space: world
shape:
  kind: point
billboard: spherical
blend: alpha
maxParticles: 16
lifetimeMin: 2s
lifetimeMax: 2s
colliders:
  - kind: plane
    normal:
      y: 1
    mode: stick
    lifetimeLoss: 0.25
    minKillSpeed: 10
`)
		cfg, err := particles.UnmarshalConfig3DYAML(src)
		if err != nil {
			t.Fatalf("UnmarshalConfig3DYAML: %v", err)
		}
		out, err := particles.MarshalConfig3DYAML(cfg)
		if err != nil {
			t.Fatalf("MarshalConfig3DYAML: %v", err)
		}
		if !bytes.Equal(out, src) {
			t.Fatalf("3D round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, src)
		}

		for _, bad := range []string{
			"version: 1\ncolliders:\n  - kind: plane\n    mode: none\n",
			"version: 1\ncolliders:\n  - kind: plane\n    mode: bounce\n    kill: true\n",
			"version: 1\ncolliders:\n  - kind: plane\n    lifetimeLoss: 1.2\n",
			"version: 1\ncolliders:\n  - kind: plane\n    minKillSpeed: -1\n",
		} {
			if _, err := particles.UnmarshalConfig3DYAML([]byte(bad)); err == nil {
				t.Fatalf("expected error for invalid 3D YAML:\n%s", bad)
			}
		}
	})
}

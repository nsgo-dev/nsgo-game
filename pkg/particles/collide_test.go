package particles_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

func TestTileGridColliderModes(t *testing.T) {
	// Solid floor at row >= 2 (Y >= 32) and right wall at col >= 4 (X >= 64), 16x16 tiles.
	grid := &particles.TileGridCollider{
		TileSize: 16,
		SolidAt: func(col, row int) bool {
			return row >= 2 || col >= 4
		},
	}

	t.Run("BounceWithRestitutionAndFriction", func(t *testing.T) {
		e := &particles.Emitter{
			X:           16,
			Y:           28,
			SpeedMin:    float32(math.Hypot(100, 100)),
			SpeedMax:    float32(math.Hypot(100, 100)),
			AngleMin:    math.Pi / 4, // VX=100, VY=100
			AngleMax:    math.Pi / 4,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideBounce,
				Bounce:   0.8,
				Friction: 0.25,
				Radius:   0,
				Collider: grid,
			},
		}
		e.Burst(1)
		// 100ms step moves to (26, 38) -> hits floor at Y=32 with normal (0, -1).
		e.Update(100 * time.Millisecond)
		if e.Count() != 1 {
			t.Fatalf("Count = %d, want 1", e.Count())
		}
		p := e.Particles()[0]
		if !near(p.Y, 32) {
			t.Fatalf("Y after floor hit = %v, want 32", p.Y)
		}
		// Normal velocity reversed & scaled by Bounce (0.8): VY = -80.
		// Tangential velocity damped by (1 - Friction = 0.75): VX = 75.
		if !near(p.VX, 75) || !near(p.VY, -80) {
			t.Fatalf("vel after bounce = (%v, %v), want (75, -80)", p.VX, p.VY)
		}
	})

	t.Run("BounceWithRadiusAndSeamSliding", func(t *testing.T) {
		// Slide horizontally across tile seam at X=16 while slightly pressing into floor Y=32 with radius=4.
		hit, hx, hy, nx, ny := grid.ResolveParticle(15, 28, 17, 29, 4)
		if !hit {
			t.Fatal("expected hit with floor tile")
		}
		if !near(hy, 28) || !near(nx, 0) || !near(ny, -1) {
			t.Fatalf("seam hit = pos(%v,%v) norm(%v,%v), want y=28 norm=(0,-1)", hx, hy, nx, ny)
		}

		// Inside corner between floor (Y=32) and right wall (X=64) with radius=4 -> pushed to (60, 28).
		hit, hx, hy, nx, ny = grid.ResolveParticle(58, 26, 62, 30, 4)
		if !hit {
			t.Fatal("expected corner hit")
		}
		if !near(hx, 60) || !near(hy, 28) {
			t.Fatalf("corner resolved pos = (%v, %v), want (60, 28)", hx, hy)
		}
		if !(nx < -0.5 && ny < -0.5) {
			t.Fatalf("corner normal = (%v, %v), expected diagonal (-0.707, -0.707)", nx, ny)
		}
	})

	t.Run("Stop", func(t *testing.T) {
		e := &particles.Emitter{
			X:           10,
			Y:           24,
			SpeedMin:    100,
			SpeedMax:    100,
			AngleMin:    math.Pi / 2,
			AngleMax:    math.Pi / 2,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Radius:   2,
				Collider: grid,
			},
		}
		e.Burst(1)
		e.Update(100 * time.Millisecond)
		if e.Count() != 1 {
			t.Fatalf("Count = %d, want 1", e.Count())
		}
		p := e.Particles()[0]
		if !near(p.Y, 30) || p.VX != 0 || p.VY != 0 {
			t.Fatalf("stopped particle = pos(%v,%v) vel(%v,%v), want y=30 vel=(0,0)", p.X, p.Y, p.VX, p.VY)
		}
	})

	t.Run("Kill", func(t *testing.T) {
		e := &particles.Emitter{
			X:           10,
			Y:           24,
			SpeedMin:    100,
			SpeedMax:    100,
			AngleMin:    math.Pi / 2,
			AngleMax:    math.Pi / 2,
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideKill,
				Collider: grid,
			},
		}
		e.Burst(3)
		e.Update(100 * time.Millisecond)
		if e.Count() != 0 {
			t.Fatalf("Count after CollideKill = %d, want 0", e.Count())
		}
	})

	t.Run("NegativeOrigin", func(t *testing.T) {
		negGrid := &particles.TileGridCollider{
			TileSize: 10,
			OriginX:  -20,
			OriginY:  -20,
			SolidAt: func(col, row int) bool {
				return col == 0 && row == 0 // [-20, -10] x [-20, -10]
			},
		}
		hit, hx, hy, nx, ny := negGrid.ResolveParticle(-25, -15, -18, -15, 0)
		if !hit || !near(hx, -20) || !near(hy, -15) || !near(nx, -1) || !near(ny, 0) {
			t.Fatalf("negOrigin hit=(%v) pos=(%v,%v) norm=(%v,%v), want true (-20,-15) (-1,0)", hit, hx, hy, nx, ny)
		}
	})
}

func TestRectAndCircleAndMultiColliders(t *testing.T) {
	// Thin vertical wall at X in [50, 52], fast particle moving from X=10 to X=100 (swept anti-tunneling).
	wall := &particles.RectCollider{X: 50, Y: 0, W: 2, H: 100}
	hit, hx, hy, nx, ny := wall.ResolveParticle(10, 50, 100, 50, 2)
	if !hit || !near(hx, 48) || !near(hy, 50) || !near(nx, -1) || !near(ny, 0) {
		t.Fatalf("swept rect hit=%v pos=(%v,%v) norm=(%v,%v), want true (48,50) (-1,0)", hit, hx, hy, nx, ny)
	}

	// Circle collider at (100, 50) radius 10; particle hits top-left at radius 2.
	circle := &particles.CircleCollider{X: 100, Y: 50, Radius: 10}
	hit, hx, hy, nx, ny = circle.ResolveParticle(100, 20, 100, 42, 2)
	if !hit || !near(hx, 100) || !near(hy, 38) || !near(nx, 0) || !near(ny, -1) {
		t.Fatalf("circle hit=%v pos=(%v,%v) norm=(%v,%v), want true (100,38) (0,-1)", hit, hx, hy, nx, ny)
	}

	// Swept anti-tunneling through circle.
	hit, hx, hy, nx, ny = circle.ResolveParticle(70, 50, 130, 50, 0)
	if !hit || !near(hx, 90) || !near(hy, 50) || !near(nx, -1) || !near(ny, 0) {
		t.Fatalf("swept circle hit=%v pos=(%v,%v) norm=(%v,%v), want true (90,50) (-1,0)", hit, hx, hy, nx, ny)
	}

	// MultiCollider picks the earliest collider along the path (wall at X=50 before circle at X=100).
	multi := particles.MultiCollider{circle, wall}
	hit, hx, hy, nx, ny = multi.ResolveParticle(10, 50, 130, 50, 0)
	if !hit || !near(hx, 50) || !near(nx, -1) {
		t.Fatalf("multi collider hit=%v pos=(%v,%v) norm=(%v,%v), want wall at x=50", hit, hx, hy, nx, ny)
	}

	// Bounce off CircleCollider via Emitter.
	e := &particles.Emitter{
		X:           100,
		Y:           25,
		SpeedMin:    100,
		SpeedMax:    100,
		AngleMin:    math.Pi / 2,
		AngleMax:    math.Pi / 2,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Collision: particles.CollisionConfig{
			Enabled:  true,
			Mode:     particles.CollideBounce,
			Bounce:   1.0,
			Radius:   2,
			Collider: circle,
		},
	}
	e.Burst(1)
	e.Update(200 * time.Millisecond)
	p := e.Particles()[0]
	if !near(p.Y, 38) || !near(p.VY, -100) {
		t.Fatalf("circle bounce particle = pos(%v,%v) vel(%v,%v), want y=38 vy=-100", p.X, p.Y, p.VX, p.VY)
	}
}

func TestCollisionInLocalSpace(t *testing.T) {
	floor := &particles.RectCollider{X: 0, Y: 100, W: 200, H: 20}
	e := &particles.Emitter{
		X:           50,
		Y:           80,
		Space:       particles.SpaceLocal,
		SpeedMin:    100,
		SpeedMax:    100,
		AngleMin:    math.Pi / 2, // down (+Y)
		AngleMax:    math.Pi / 2,
		LifetimeMin: time.Second,
		LifetimeMax: time.Second,
		Collision: particles.CollisionConfig{
			Enabled:  true,
			Mode:     particles.CollideBounce,
			Bounce:   1.0,
			Collider: floor,
		},
	}
	e.Burst(1)
	// World start (50, 80), moves 30px down -> hits floor at world Y=100 (local Y=20) and bounces to VY=-100.
	e.Update(300 * time.Millisecond)
	p := e.Particles()[0]
	if !near(p.Y, 20) || !near(p.VY, -100) {
		t.Fatalf("local-space bounce = local(%v,%v) vel(%v,%v), want y=20 vy=-100", p.X, p.Y, p.VX, p.VY)
	}
}

func TestRestingParticleCollisionContact2D(t *testing.T) {
	const step = time.Second / 60
	floor := &particles.RectCollider{X: -100, Y: 10, W: 200, H: 20}
	subCfg := particles.Config{
		MaxParticles: 256,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
	}

	t.Run("CollideStop", func(t *testing.T) {
		collisions := 0
		e := &particles.Emitter{
			X:           0,
			Y:           0,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Collider: floor,
			},
			SubEmitters: []particles.SubEmitterRule{
				{Trigger: particles.TriggerOnCollision, Config: subCfg, BurstCount: 2},
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					collisions++
				}
			},
		}
		e.Burst(1)
		for range 120 {
			e.Update(step)
		}
		if collisions != 1 {
			t.Fatalf("collision events over 2s = %d, want 1", collisions)
		}
		if len(e.Children()) != 1 || e.Children()[0] == nil || e.Children()[0].Count() != 2 {
			t.Fatalf("TriggerOnCollision child count = %d, want 2 (1 firing)", e.TotalCount()-e.Count())
		}
		if e.Count() != 1 {
			t.Fatalf("Count = %d, want 1", e.Count())
		}
		p := e.Particles()[0]
		if !near(p.Y, 10) || p.VX != 0 || p.VY != 0 {
			t.Fatalf("resting particle = pos(%v,%v) vel(%v,%v), want y=10 vel=(0,0)", p.X, p.Y, p.VX, p.VY)
		}
	})

	for _, tc := range []struct {
		name   string
		radius float32
		wantY  float32
	}{
		{name: "CollideBounceZeroRadius0", radius: 0, wantY: 10},
		{name: "CollideBounceZeroRadius3", radius: 3, wantY: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			collisions := 0
			e := &particles.Emitter{
				X:           0,
				Y:           0,
				GravityY:    500,
				LifetimeMin: 5 * time.Second,
				LifetimeMax: 5 * time.Second,
				Collision: particles.CollisionConfig{
					Enabled:  true,
					Mode:     particles.CollideBounce,
					Bounce:   0,
					Radius:   tc.radius,
					Collider: floor,
				},
				SubEmitters: []particles.SubEmitterRule{
					{Trigger: particles.TriggerOnCollision, Config: subCfg, BurstCount: 2},
				},
				OnParticleEvent: func(ev particles.ParticleEvent) {
					if ev.Kind == particles.ParticleEventCollision {
						collisions++
					}
				},
			}
			e.Burst(1)
			for range 120 {
				e.Update(step)
			}
			if collisions != 1 {
				t.Fatalf("collision events over 2s = %d, want 1", collisions)
			}
			if e.TotalCount()-e.Count() != 2 {
				t.Fatalf("TriggerOnCollision child count = %d, want 2", e.TotalCount()-e.Count())
			}
			p := e.Particles()[0]
			if !near(p.Y, tc.wantY) {
				t.Fatalf("resting Y = %v, want %v", p.Y, tc.wantY)
			}
		})
	}

	t.Run("CollideBounceHalfSettles", func(t *testing.T) {
		collisions := 0
		e := &particles.Emitter{
			X:           0,
			Y:           0,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideBounce,
				Bounce:   0.5,
				Collider: floor,
			},
			SubEmitters: []particles.SubEmitterRule{
				{Trigger: particles.TriggerOnCollision, Config: subCfg, BurstCount: 1},
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					collisions++
				}
			},
		}
		e.Burst(1)
		// Step 2s so the particle bounces repeatedly and settles.
		liftedSinceHit := true
		for range 120 {
			before := collisions
			e.Update(step)
			p := e.Particles()[0]
			if collisions > before {
				if collisions-before != 1 {
					t.Fatalf("step reported %d collisions, want 1", collisions-before)
				}
				if !liftedSinceHit {
					t.Fatalf("collision fired without lifting off since previous hit (posY=%v, velY=%v)", p.Y, p.VY)
				}
				liftedSinceHit = false
			} else if p.Y < 10 {
				liftedSinceHit = true
			}
		}
		if collisions < 2 {
			t.Fatalf("expected multiple bounces before settling, got %d collisions", collisions)
		}
		if e.TotalCount()-e.Count() != collisions {
			t.Fatalf("sub-emitter children = %d, want %d", e.TotalCount()-e.Count(), collisions)
		}
		// Step another 1s while settled: zero new collisions and particle stays on surface.
		settledCount := collisions
		for range 60 {
			e.Update(step)
			if !near(e.Particles()[0].Y, 10) {
				t.Fatalf("settled particle drifted to Y=%v, want 10", e.Particles()[0].Y)
			}
		}
		if collisions != settledCount {
			t.Fatalf("settled particle reported %d extra collisions", collisions-settledCount)
		}
	})

	t.Run("LiftOffAndReLand", func(t *testing.T) {
		collisions := 0
		e := &particles.Emitter{
			X:           0,
			Y:           0,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideBounce,
				Bounce:   0,
				Collider: floor,
			},
			SubEmitters: []particles.SubEmitterRule{
				{Trigger: particles.TriggerOnCollision, Config: subCfg, BurstCount: 1},
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					collisions++
				}
			},
		}
		e.Burst(1)
		for range 60 {
			e.Update(step)
		}
		if collisions != 1 || !near(e.Particles()[0].Y, 10) {
			t.Fatalf("after initial landing: collisions=%d y=%v, want 1 and 10", collisions, e.Particles()[0].Y)
		}

		// Lift the resting particle off the collider with an upward wind attractor.
		e.Attractors = []particles.Attractor2D{
			particles.BoxWindAttractor2D(0, 0, 200, 200, 0, -1, 2000, 0),
		}
		for range 10 {
			e.Update(step)
		}
		if !(e.Particles()[0].Y < 5) {
			t.Fatalf("expected particle lifted off floor, y=%v", e.Particles()[0].Y)
		}

		// Remove attractor and let it fall back and rest on the floor again.
		e.Attractors = nil
		for range 90 {
			e.Update(step)
		}
		if collisions != 2 {
			t.Fatalf("collisions after lift-off and re-land = %d, want 2", collisions)
		}
		if e.TotalCount()-e.Count() != 2 {
			t.Fatalf("sub-emitter children = %d, want 2", e.TotalCount()-e.Count())
		}
		if !near(e.Particles()[0].Y, 10) {
			t.Fatalf("re-landed Y = %v, want 10", e.Particles()[0].Y)
		}
	})

	t.Run("DtZeroPreservesContact", func(t *testing.T) {
		collisions := 0
		e := &particles.Emitter{
			X:           0,
			Y:           0,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Collider: floor,
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					collisions++
				}
			},
		}
		e.Burst(1)
		for range 30 {
			e.Update(step)
		}
		if collisions != 1 {
			t.Fatalf("initial collisions = %d, want 1", collisions)
		}
		e.Update(0)
		e.Update(-step)
		for range 30 {
			e.Update(step)
		}
		if collisions != 1 {
			t.Fatalf("collisions after dt<=0 and resting = %d, want 1", collisions)
		}
	})

	t.Run("CompactionAndKillAndReset", func(t *testing.T) {
		collisions := 0
		e := &particles.Emitter{
			X:           0,
			Y:           8,
			GravityY:    500,
			LifetimeMin: 200 * time.Millisecond,
			LifetimeMax: 200 * time.Millisecond,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Collider: floor,
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					collisions++
				}
			},
		}
		// Particle 0 lands quickly and rests with short lifetime.
		e.Burst(1)
		for range 10 {
			e.Update(step)
		}
		if collisions != 1 {
			t.Fatalf("particle 0 landing collisions = %d, want 1", collisions)
		}

		// Spawn particle 1 high above with long lifetime; particle 0 will expire while particle 1 is still airborne.
		e.Y = -200
		e.LifetimeMin = 5 * time.Second
		e.LifetimeMax = 5 * time.Second
		e.Burst(1)
		for range 90 {
			e.Update(step)
		}
		if e.Count() != 1 || collisions != 2 {
			t.Fatalf("after particle 0 expired and particle 1 landed: count=%d collisions=%d, want 1 and 2", e.Count(), collisions)
		}

		// Clear resets particle storage; a newly spawned particle reports its landing normally.
		e.Clear()
		e.Y = 0
		e.Burst(1)
		for range 60 {
			e.Update(step)
		}
		if collisions != 3 {
			t.Fatalf("collisions after Clear and re-emit = %d, want 3", collisions)
		}

		// CollideKill removes colliding particle cleanly without suppressing surviving airborne particle.
		killCollisions, killDeaths := 0, 0
		ek := &particles.Emitter{
			X:           0,
			Y:           8,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideKill,
				Collider: floor,
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				switch ev.Kind {
				case particles.ParticleEventCollision:
					killCollisions++
				case particles.ParticleEventDeath:
					killDeaths++
				}
			},
		}
		ek.Burst(1)
		ek.Y = -100
		ek.Burst(1)
		for range 90 {
			ek.Update(step)
		}
		if ek.Count() != 0 || killCollisions != 2 || killDeaths != 2 {
			t.Fatalf("CollideKill two particles: count=%d collisions=%d deaths=%d, want 0, 2, 2", ek.Count(), killCollisions, killDeaths)
		}
	})

	t.Run("RuntimeMutationsAndReverseCompaction", func(t *testing.T) {
		// (a) Toggling Collision.Enabled or Collider off clears contact so re-enabling fires once again.
		collisions, deaths := 0, 0
		e := &particles.Emitter{
			X:           0,
			Y:           0,
			GravityY:    500,
			LifetimeMin: 5 * time.Second,
			LifetimeMax: 5 * time.Second,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Collider: floor,
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				switch ev.Kind {
				case particles.ParticleEventCollision:
					collisions++
				case particles.ParticleEventDeath:
					deaths++
				}
			},
		}
		e.Burst(1)
		for range 30 {
			e.Update(step)
		}
		if collisions != 1 {
			t.Fatalf("initial landing collisions = %d, want 1", collisions)
		}

		e.Collision.Enabled = false
		e.Update(step)
		e.Collision.Enabled = true
		for range 15 {
			e.Update(step)
		}
		if collisions != 2 {
			t.Fatalf("collisions after Enabled toggle = %d, want 2", collisions)
		}

		e.Collision.Collider = nil
		e.Update(step)
		e.Collision.Collider = floor
		for range 15 {
			e.Update(step)
		}
		if collisions != 3 {
			t.Fatalf("collisions after Collider nil toggle = %d, want 3", collisions)
		}

		// (b) Switching a resting CollideStop particle's mode to CollideKill fires collision + death once and removes it.
		e.Collision.Mode = particles.CollideKill
		e.Update(step)
		if e.Count() != 0 || collisions != 4 || deaths != 1 {
			t.Fatalf("after switching resting particle to CollideKill: count=%d collisions=%d deaths=%d, want 0, 4, 1", e.Count(), collisions, deaths)
		}

		// (c) Reverse compaction: airborne slot 0 expires while resting slot 1 compacts into slot 0 without re-firing.
		revCollisions := 0
		er := &particles.Emitter{
			X:           0,
			Y:           -500,
			GravityY:    500,
			LifetimeMin: 200 * time.Millisecond,
			LifetimeMax: 200 * time.Millisecond,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStop,
				Collider: floor,
			},
			OnParticleEvent: func(ev particles.ParticleEvent) {
				if ev.Kind == particles.ParticleEventCollision {
					revCollisions++
				}
			},
		}
		er.Burst(1) // slot 0: airborne, expires before reaching floor
		er.Y = 8
		er.LifetimeMin = 5 * time.Second
		er.LifetimeMax = 5 * time.Second
		er.Burst(1) // slot 1: lands immediately and rests
		for range 60 {
			er.Update(step)
		}
		if er.Count() != 1 || revCollisions != 1 {
			t.Fatalf("reverse compaction: count=%d collisions=%d, want 1 and 1", er.Count(), revCollisions)
		}
	})
}

func TestCollisionZeroAllocs(t *testing.T) {
	grid := &particles.TileGridCollider{
		TileSize: 16,
		SolidAt: func(col, row int) bool {
			return row >= 10 || col <= 0 || col >= 20
		},
	}
	multi := particles.MultiCollider{
		grid,
		&particles.RectCollider{X: 0, Y: 160, W: 320, H: 16},
		&particles.CircleCollider{X: 160, Y: 100, Radius: 20},
	}

	e := &particles.Emitter{
		X:            160,
		Y:            60,
		Shape:        particles.Circle(30),
		MaxParticles: 256,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		SpeedMin:     40,
		SpeedMax:     120,
		AngleMin:     0,
		AngleMax:     2 * math.Pi,
		GravityY:     200,
		Seed:         42,
		Collision: particles.CollisionConfig{
			Enabled:  true,
			Mode:     particles.CollideBounce,
			Bounce:   0.8,
			Friction: 0.1,
			Radius:   2,
			Collider: multi,
		},
	}
	e.Burst(256)
	step := time.Second / 60
	for range 10 {
		e.Update(step)
	}

	allocs := testing.AllocsPerRun(100, func() {
		e.Update(step)
	})
	if allocs != 0 {
		t.Fatalf("colliding Update allocated %v times per step, want 0", allocs)
	}
}

func BenchmarkParticles5000Collide(b *testing.B) {
	const count = 5000
	grid := &particles.TileGridCollider{
		TileSize: 16,
		SolidAt: func(col, row int) bool {
			return row >= 20 || row < 0 || col < 0 || col >= 40
		},
	}

	e := &particles.Emitter{
		X:            320,
		Y:            160,
		Shape:        particles.Rect(500, 200),
		MaxParticles: count,
		LifetimeMin:  time.Hour,
		LifetimeMax:  time.Hour,
		SpeedMin:     60,
		SpeedMax:     240,
		AngleMin:     0,
		AngleMax:     2 * math.Pi,
		GravityY:     300,
		Seed:         2026,
		Collision: particles.CollisionConfig{
			Enabled:  true,
			Mode:     particles.CollideBounce,
			Bounce:   0.85,
			Friction: 0.05,
			Radius:   2,
			Collider: grid,
		},
	}
	e.Burst(count)
	step := time.Second / 60
	// Warm up into steady bouncing state.
	for range 30 {
		e.Update(step)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		e.Update(step)
	}
}

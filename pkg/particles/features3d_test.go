package particles_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEmitter3DSubEmittersAllModesAndCaps(t *testing.T) {
	t.Run("atStart_atEnd_atCollision_constant", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 2},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 16,
			LifetimeMin:  600 * time.Millisecond,
			LifetimeMax:  600 * time.Millisecond,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.5, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{
					Mode:   particles.SubEmitterAtStart,
					Amount: 2,
					Config: particles.Emitter3DConfig{MaxParticles: 32, LifetimeMin: 2 * time.Second, LifetimeMax: 2 * time.Second},
				},
				{
					Mode:            particles.SubEmitterAtCollision,
					Amount:          3,
					InheritVelocity: 0.5,
					Config:          particles.Emitter3DConfig{MaxParticles: 32, LifetimeMin: 2 * time.Second, LifetimeMax: 2 * time.Second},
				},
				{
					Mode:   particles.SubEmitterAtEnd,
					Amount: 4,
					Config: particles.Emitter3DConfig{MaxParticles: 32, LifetimeMin: 2 * time.Second, LifetimeMax: 2 * time.Second},
				},
				{
					Mode:      particles.SubEmitterConstant,
					Amount:    1,
					Frequency: 10, // every 100ms
					Config:    particles.Emitter3DConfig{MaxParticles: 32, LifetimeMin: 2 * time.Second, LifetimeMax: 2 * time.Second},
				},
			},
			Seed: 101,
		})

		// Burst 1 parent particle -> triggers atStart immediately (2 children).
		e.Burst(1)
		if e.Count() != 1 {
			t.Fatalf("parent count = %d, want 1", e.Count())
		}
		if got := e.Children()[0].Count(); got != 2 {
			t.Fatalf("atStart child count = %d, want 2", got)
		}

		// Step 100ms -> constant fires once (1 child), parent moves to y=1.5 (no collision yet).
		e.Step(100 * time.Millisecond)
		if got := e.Children()[3].Count(); got != 1 {
			t.Fatalf("constant child count after 100ms = %d, want 1", got)
		}

		// Step 400ms (4x100ms) -> parent hits plane y=0 around t=400ms -> atCollision fires (3 children).
		for range 4 {
			e.Step(100 * time.Millisecond)
		}
		if got := e.Children()[1].Count(); got < 3 {
			t.Fatalf("atCollision child count = %d, want >= 3", got)
		}

		// Step 200ms -> parent reaches age >= 600ms and dies -> atEnd fires (4 children).
		e.Step(200 * time.Millisecond)
		if e.Count() != 0 {
			t.Fatalf("parent count after expiry = %d, want 0", e.Count())
		}
		if !e.Active() {
			t.Fatal("Active() = false while sub-emitter children are still alive")
		}
		if got := e.Children()[2].Count(); got != 4 {
			t.Fatalf("atEnd child count = %d, want 4", got)
		}
		if e.TotalCount() <= 0 {
			t.Fatal("TotalCount() = 0, want > 0")
		}
	})

	t.Run("recursion_depth_and_budget_caps", func(t *testing.T) {
		// Build a 6-level deep chain of atStart sub-emitters trying to cause an exponential bomb.
		makeLevel := func(child *particles.Emitter3DConfig) particles.Emitter3DConfig {
			cfg := particles.Emitter3DConfig{
				MaxParticles: 1000,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
			}
			if child != nil {
				cfg.SubEmitters = []particles.SubEmitterRule3D{{
					Mode:   particles.SubEmitterAtStart,
					Amount: 5,
					Config: *child,
				}}
			}
			return cfg
		}
		lvl6 := makeLevel(nil)
		lvl5 := makeLevel(&lvl6)
		lvl4 := makeLevel(&lvl5)
		lvl3 := makeLevel(&lvl4)
		lvl2 := makeLevel(&lvl3)
		lvl1 := makeLevel(&lvl2)
		lvl1.MaxTotalParticles = 50

		e := particles.NewEmitter3D(lvl1)
		e.Burst(5)
		if e.TotalCount() > 50 {
			t.Fatalf("TotalCount = %d, exceeded MaxTotalParticles=50", e.TotalCount())
		}

		// Without explicit MaxTotalParticles, depth cap (4) stops depth 5+.
		lvl1.MaxTotalParticles = 0
		lvl1.MaxParticles = 10000
		e2 := particles.NewEmitter3D(lvl1)
		e2.Burst(1)
		// Walk down children; depth 4 child must have no spawned children.
		cur := e2
		depth := 0
		for len(cur.Children()) > 0 && cur.Children()[0] != nil {
			cur = cur.Children()[0]
			depth++
			if depth > 5 {
				t.Fatalf("sub-emitter depth exceeded cap: %d", depth)
			}
		}
		if depth > 4 {
			t.Fatalf("spawned sub-emitter depth = %d, want <= 4", depth)
		}
	})

	t.Run("space_local_preserves_trigger_anchors", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: 0, Y: 0, Z: 0},
			MaxParticles: 8,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			SubEmitters: []particles.SubEmitterRule3D{{
				Mode:   particles.SubEmitterAtStart,
				Amount: 1,
				Config: particles.Emitter3DConfig{
					Space:        particles.SpaceLocal,
					MaxParticles: 8,
					LifetimeMin:  time.Second,
					LifetimeMax:  time.Second,
				},
			}},
			Seed: 7,
		})
		e.Burst(1)
		ch := e.Children()[0]
		firstPos := ch.ParticleWorldPos(0)

		e.Position = math3d.Vec3{X: 10, Y: 5, Z: -3}
		e.Burst(1)
		if got := ch.ParticleWorldPos(0); got != firstPos {
			t.Fatalf("first local-space child moved from %v to %v on second trigger", firstPos, got)
		}
		if got := ch.ParticleWorldPos(1); got != (math3d.Vec3{X: 10, Y: 5, Z: -3}) {
			t.Fatalf("second local-space child world pos = %v, want (10, 5, -3)", got)
		}
	})
}

type mockHeightField struct {
	h float32
	n math3d.Vec3
}

func (m mockHeightField) HeightAt(x, z float32) (float32, bool) { return m.h, true }
func (m mockHeightField) NormalAt(x, z float32) math3d.Vec3     { return m.n }

func TestEmitter3DCollisionsAllKindsAndSafety(t *testing.T) {
	t.Run("plane_bounce_and_friction", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: 0, Y: 1, Z: 0},
			Direction:    math3d.Vec3{X: 1, Y: -1, Z: 0},
			SpeedMin:     float32(math.Sqrt2 * 4),
			SpeedMax:     float32(math.Sqrt2 * 4),
			MaxParticles: 4,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.5, 0.25),
			},
		})
		e.Burst(1)
		e.Step(500 * time.Millisecond) // crosses y=0 from y=1 with vy=-4, vx=4
		p := e.Particle(0)
		if !(p.Position.Y >= -1e-4) {
			t.Fatalf("particle penetrated plane: y=%v", p.Position.Y)
		}
		if !(math.Abs(float64(p.Velocity.Y-2.0)) <= 1e-3) {
			t.Fatalf("bounced vy = %v, want 2.0", p.Velocity.Y)
		}
		if !(math.Abs(float64(p.Velocity.X-3.0)) <= 1e-3) {
			t.Fatalf("friction vx = %v, want 3.0", p.Velocity.X)
		}
	})

	t.Run("plane_kill", func(t *testing.T) {
		col := particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0)
		col.Kill = true
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.5},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Colliders:    []particles.Collider3D{col},
		})
		e.Burst(1)
		e.Step(200 * time.Millisecond)
		if e.Count() != 0 {
			t.Fatalf("Count = %d after Kill collider hit, want 0", e.Count())
		}
	})

	t.Run("box_and_rotated_box", func(t *testing.T) {
		box := particles.BoxCollider3D(math3d.Vec3{Y: -1}, math3d.Vec3{X: 4, Y: 2, Z: 4}, 0.8, 0)
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 1},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Colliders:    []particles.Collider3D{box},
		})
		e.Burst(1)
		e.Step(300 * time.Millisecond) // moves y: 1 -> -0.5, hits box top y=0
		p := e.Particle(0)
		if !(p.Position.Y >= -1e-4) {
			t.Fatalf("particle inside box: y=%v", p.Position.Y)
		}
		if !(p.Velocity.Y > 0) {
			t.Fatalf("expected upward bounce off box, got vy=%v", p.Velocity.Y)
		}
	})

	t.Run("sphere", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 2},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     6,
			SpeedMax:     6,
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Colliders: []particles.Collider3D{
				particles.SphereCollider3D(math3d.Vec3{}, 1, 1.0, 0),
			},
		})
		e.Burst(1)
		e.Step(250 * time.Millisecond) // y: 2 -> 0.5, hits sphere at y=1
		p := e.Particle(0)
		if !(p.Position.Len() >= 0.99) {
			t.Fatalf("particle inside sphere: r=%v", p.Position.Len())
		}
		if !(p.Velocity.Y > 0) {
			t.Fatalf("expected upward bounce off sphere, got vy=%v", p.Velocity.Y)
		}
	})

	t.Run("sdf_func_and_sdf_grid", func(t *testing.T) {
		// Analytic SDF sphere of radius 1 at origin.
		eFunc := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 2},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     6,
			SpeedMax:     6,
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Colliders: []particles.Collider3D{
				particles.SDFCollider3D(func(p math3d.Vec3) float32 { return p.Len() - 1 }, 0.7, 0),
			},
		})
		eFunc.Burst(1)
		eFunc.Step(250 * time.Millisecond)
		if !(eFunc.Particle(0).Velocity.Y > 0) {
			t.Fatalf("SDF func collider failed to bounce particle: vel=%v", eFunc.Particle(0).Velocity)
		}

		// Grid SDF representing half-space y <= 0 (distance = y) over [-2, 2]^3.
		grid := &particles.SDFGrid3D{
			Min:       math3d.Vec3{X: -2, Y: -2, Z: -2},
			Max:       math3d.Vec3{X: 2, Y: 2, Z: 2},
			SizeX:     3,
			SizeY:     3,
			SizeZ:     3,
			Distances: make([]float32, 27),
		}
		for z := range 3 {
			for y := range 3 {
				wy := -2 + float32(y)*2
				for x := range 3 {
					grid.Distances[(z*3+y)*3+x] = wy
				}
			}
		}
		eGrid := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 1},
			Direction:    math3d.Vec3{Y: -1},
			SpeedMin:     5,
			SpeedMax:     5,
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Colliders:    []particles.Collider3D{particles.SDFGridCollider3D(grid, 0.9, 0)},
		})
		eGrid.Burst(1)
		eGrid.Step(300 * time.Millisecond)
		if !(eGrid.Particle(0).Velocity.Y > 0) {
			t.Fatalf("SDF grid collider failed to bounce particle: vel=%v", eGrid.Particle(0).Velocity)
		}
	})

	t.Run("heightfield_grid_and_interface", func(t *testing.T) {
		hg := &particles.HeightGrid3D{
			Origin:      math3d.Vec3{X: -2, Y: 0, Z: -2},
			CellSize:    2,
			HeightScale: 1,
			Cols:        3,
			Rows:        3,
			Heights:     []float32{0, 0, 0, 0, 0, 0, 0, 0, 0},
		}
		for _, col := range []particles.Collider3D{
			particles.HeightFieldCollider3D(hg, 0.6, 0.1),
			particles.HeightFieldCollider3D(mockHeightField{h: 0, n: math3d.Vec3Up()}, 0.6, 0.1),
		} {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Position:     math3d.Vec3{Y: 1},
				Direction:    math3d.Vec3{Y: -1},
				SpeedMin:     5,
				SpeedMax:     5,
				MaxParticles: 4,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
				Colliders:    []particles.Collider3D{col},
			})
			e.Burst(1)
			e.Step(300 * time.Millisecond)
			p := e.Particle(0)
			if !(p.Position.Y >= -1e-4) || !(p.Velocity.Y > 0) {
				t.Fatalf("heightfield collider failed: pos=%v vel=%v", p.Position, p.Velocity)
			}
		}
	})

	t.Run("raycast_callback_and_nan_degenerate_safety", func(t *testing.T) {
		nan := float32(math.NaN())
		inf := float32(math.Inf(1))
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:        math3d.Vec3{Y: 1},
			Direction:       math3d.Vec3{Y: -1},
			SpeedMin:        4,
			SpeedMax:        4,
			MaxParticles:    4,
			LifetimeMin:     time.Second,
			LifetimeMax:     time.Second,
			CollisionRadius: nan,
			Colliders: []particles.Collider3D{
				particles.BoxCollider3D(math3d.Vec3{}, math3d.Vec3{X: -1, Y: 0, Z: nan}, 0.5, 0),
				particles.SphereCollider3D(math3d.Vec3{X: inf}, -2, 0.5, 0),
				particles.SDFCollider3D(func(math3d.Vec3) float32 { return nan }, 0.5, 0),
				particles.RaycastCollider3D(func(from, to math3d.Vec3, radius float32) (bool, math3d.Vec3, math3d.Vec3) {
					if to.Y <= 0 {
						return true, math3d.Vec3{X: to.X, Y: 0, Z: to.Z}, math3d.Vec3Up()
					}
					return false, to, math3d.Vec3{}
				}, 0.8, 0),
			},
		})
		e.Burst(1)
		e.Step(500 * time.Millisecond)
		p := e.Particle(0)
		if !p.Position.IsFinite() || !p.Velocity.IsFinite() {
			t.Fatalf("non-finite particle after degenerate colliders: pos=%v vel=%v", p.Position, p.Velocity)
		}
		if !(p.Velocity.Y > 0) {
			t.Fatalf("raycast collider did not bounce particle: vel=%v", p.Velocity)
		}
	})
}

func TestEmitter3DRestingParticleCollisionContact(t *testing.T) {
	const step = time.Second / 60
	subCfg := particles.Emitter3DConfig{
		MaxParticles: 256,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
	}

	for _, tc := range []struct {
		name   string
		radius float32
	}{
		{name: "plane_bounce_zero", radius: 0},
		{name: "plane_bounce_zero_with_radius", radius: 0.25},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Position:        math3d.Vec3{Y: 1},
				Gravity:         math3d.Vec3{Y: -9.8},
				CollisionRadius: tc.radius,
				MaxParticles:    16,
				LifetimeMin:     5 * time.Second,
				LifetimeMax:     5 * time.Second,
				Colliders: []particles.Collider3D{
					particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0),
				},
				SubEmitters: []particles.SubEmitterRule3D{
					{Mode: particles.SubEmitterAtCollision, Amount: 2, Config: subCfg},
				},
				Seed: 42,
			})
			e.Burst(1)
			for range 120 {
				e.Step(step)
			}
			if e.Count() != 1 {
				t.Fatalf("Count = %d, want 1", e.Count())
			}
			if got := e.Children()[0].Count(); got != 2 {
				t.Fatalf("atCollision child count over 2s = %d, want 2 (1 firing)", got)
			}
			if !(math.Abs(float64(e.Particle(0).Position.Y-tc.radius)) <= 1e-3) {
				t.Fatalf("resting Y = %v, want %v", e.Particle(0).Position.Y, tc.radius)
			}
		})
	}

	t.Run("plane_bounce_half_settles", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 1},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.5, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 43,
		})
		e.Burst(1)
		liftedSinceHit := true
		childCount := func() int {
			if len(e.Children()) == 0 || e.Children()[0] == nil {
				return 0
			}
			return e.Children()[0].Count()
		}
		for range 180 {
			before := childCount()
			e.Step(step)
			after := childCount()
			p := e.Particle(0)
			if after > before {
				if after-before != 1 {
					t.Fatalf("step spawned %d collision children, want 1", after-before)
				}
				if !liftedSinceHit {
					t.Fatalf("atCollision fired without lifting off since previous hit (pos=%v, vel=%v)", p.Position, p.Velocity)
				}
				liftedSinceHit = false
			} else if p.Position.Y > 0 {
				liftedSinceHit = true
			}
		}
		if got := childCount(); got < 2 {
			t.Fatalf("expected multiple bounces before settling, got %d", got)
		}
		settledCount := childCount()
		for range 60 {
			e.Step(step)
			if !(math.Abs(float64(e.Particle(0).Position.Y)) <= 1e-3) {
				t.Fatalf("settled particle drifted to Y=%v, want 0", e.Particle(0).Position.Y)
			}
		}
		if got := childCount(); got != settledCount {
			t.Fatalf("settled particle spawned %d extra collision children", got-settledCount)
		}
	})

	t.Run("lift_off_and_re_land", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 1},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 44,
		})
		e.Burst(1)
		for range 60 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 1 {
			t.Fatalf("initial landing children = %d, want 1", got)
		}

		// Lift particle off plane with an overhead sphere attractor.
		e.Attractors = []particles.Attractor3D{
			particles.SphereAttractor3D(math3d.Vec3{Y: 5}, 10, 40, 0),
		}
		for range 15 {
			e.Step(step)
		}
		if !(e.Particle(0).Position.Y >= 0.2) {
			t.Fatalf("expected particle lifted off plane, y=%v", e.Particle(0).Position.Y)
		}

		// Remove attractor and let particle fall back and rest.
		e.Attractors = nil
		for range 150 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 2 {
			t.Fatalf("children after lift-off and re-land = %d, want 2", got)
		}
		if !(math.Abs(float64(e.Particle(0).Position.Y)) <= 1e-3) {
			t.Fatalf("re-landed Y = %v, want 0", e.Particle(0).Position.Y)
		}
	})

	t.Run("dt_zero_preserves_contact", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.2},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 45,
		})
		e.Burst(1)
		for range 30 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 1 {
			t.Fatalf("initial landing children = %d, want 1", got)
		}
		e.Step(0)
		e.Step(-step)
		for range 30 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 1 {
			t.Fatalf("children after dt<=0 and resting = %d, want 1", got)
		}
	})

	t.Run("swap_remove_expiry_and_kill_preserve_contact", func(t *testing.T) {
		// Case 1: resting particle 0 expires while airborne particle 1 is swap-removed into slot 0.
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.05},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  250 * time.Millisecond,
			LifetimeMax:  250 * time.Millisecond,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 46,
		})
		e.Burst(1) // slot 0: lands quickly, short life
		for range 10 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 1 {
			t.Fatalf("slot 0 landing children = %d, want 1", got)
		}
		e.Position = math3d.Vec3{Y: 3}
		e.LifetimeMin = 5 * time.Second
		e.LifetimeMax = 5 * time.Second
		e.Burst(1) // slot 1: airborne, long life
		for range 90 {
			e.Step(step)
		}
		if e.Count() != 1 || e.Children()[0].Count() != 2 {
			t.Fatalf("after slot 0 expiry and slot 1 landing: count=%d children=%d, want 1 and 2", e.Count(), e.Children()[0].Count())
		}

		// Case 2: airborne particle 0 expires while resting particle 1 is swap-removed into slot 0 (must stay in contact).
		e2 := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 10},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  300 * time.Millisecond,
			LifetimeMax:  300 * time.Millisecond,
			Colliders: []particles.Collider3D{
				particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0),
			},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 47,
		})
		e2.Burst(1) // slot 0: high up, expires before hitting plane
		e2.Position = math3d.Vec3{Y: 0.05}
		e2.LifetimeMin = 5 * time.Second
		e2.LifetimeMax = 5 * time.Second
		e2.Burst(1) // slot 1: lands immediately and rests
		for range 60 {
			e2.Step(step)
		}
		if e2.Count() != 1 || e2.Children()[0].Count() != 1 {
			t.Fatalf("after airborne slot 0 expired and resting slot 1 moved to slot 0: count=%d children=%d, want 1 and 1", e2.Count(), e2.Children()[0].Count())
		}

		// Case 3: Kill collider swap-removes survivor cleanly.
		killBox := particles.BoxCollider3D(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 2, Y: 0.2, Z: 2}, 0, 0)
		killBox.Kill = true
		floorPlane := particles.PlaneCollider3D(math3d.Vec3{Y: -1}, math3d.Vec3Up(), 0, 0)
		ek := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: 0, Y: 0.3, Z: 0},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			Colliders:    []particles.Collider3D{killBox, floorPlane},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 48,
		})
		ek.Burst(1) // slot 0: falls onto killBox
		ek.Position = math3d.Vec3{X: 5, Y: 0.5, Z: 0}
		ek.Burst(1) // slot 1: misses killBox, lands on floorPlane and rests
		for range 90 {
			ek.Step(step)
		}
		if ek.Count() != 1 || ek.Children()[0].Count() != 2 {
			t.Fatalf("Kill swap-remove survivor: count=%d children=%d, want 1 and 2", ek.Count(), ek.Children()[0].Count())
		}

		// Case 4: Clear resets contact state for recycled slots.
		ek.Clear()
		ek.Position = math3d.Vec3{X: 5, Y: -0.8, Z: 0}
		ek.Burst(1)
		for range 30 {
			ek.Step(step)
		}
		if ek.Count() != 1 || ek.Children()[0].Count() != 1 {
			t.Fatalf("after Clear and re-emit: count=%d children=%d, want 1 and 1", ek.Count(), ek.Children()[0].Count())
		}
	})

	t.Run("runtime_mutations_and_kill_switch", func(t *testing.T) {
		plane := particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0, 0)

		// (a) Dynamically attaching Colliders (direct assignment and ReloadConfig) after particles are already live with inContact == nil.
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.2},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
				{Mode: particles.SubEmitterAtEnd, Amount: 1, Config: subCfg},
			},
			Seed: 49,
		})
		e.Burst(1)
		e.Step(step) // live particle while Colliders == nil (inContact == nil)
		e.Colliders = []particles.Collider3D{plane}
		for range 30 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 1 {
			t.Fatalf("direct Colliders attach after Burst: children=%d, want 1", got)
		}

		eReload := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.2},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 50,
		})
		eReload.Burst(1)
		cfgWithCol := eReload.Config()
		cfgWithCol.Colliders = []particles.Collider3D{plane}
		eReload.ReloadConfig(cfgWithCol)
		for range 30 {
			eReload.Step(step)
		}
		if got := eReload.Children()[0].Count(); got != 1 {
			t.Fatalf("ReloadConfig attaching Colliders after Burst: children=%d, want 1", got)
		}

		// (b) Removing Colliders clears inContact on both slow path (with SubEmitters) and fast path (without SubEmitters, including expiry).
		e.Colliders = nil
		e.Step(step) // slow path (hasSubs == true, hasColliders == false)
		e.Colliders = []particles.Collider3D{plane}
		for range 15 {
			e.Step(step)
		}
		if got := e.Children()[0].Count(); got != 2 {
			t.Fatalf("slow-path Colliders toggle re-entry: children=%d, want 2", got)
		}

		// Fast path: 2 resting particles, one short-lived that expires on fast path while Colliders == nil and SubEmitters == nil.
		ef := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.05},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 16,
			LifetimeMin:  200 * time.Millisecond,
			LifetimeMax:  200 * time.Millisecond,
			Colliders:    []particles.Collider3D{plane},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 51,
		})
		ef.Burst(1) // slot 0: short-lived
		ef.LifetimeMin = 5 * time.Second
		ef.LifetimeMax = 5 * time.Second
		ef.Burst(1) // slot 1: long-lived
		for range 10 {
			ef.Step(step) // both land and rest (inContact = [true, true])
		}
		if got := ef.Children()[0].Count(); got != 2 {
			t.Fatalf("fast-path setup initial children = %d, want 2", got)
		}
		savedSubs := ef.SubEmitters
		ef.Colliders = nil
		ef.SubEmitters = nil
		for range 10 {
			ef.Step(step) // fast path: slot 0 expires, dead tail slot 1 must also be cleared
		}
		if ef.Count() != 1 {
			t.Fatalf("fast-path expected 1 survivor, got %d", ef.Count())
		}
		ef.Colliders = []particles.Collider3D{plane}
		ef.SubEmitters = savedSubs
		// Spawn a new particle into recycled slot 1; both survivor (cleared on fast path) and new particle fire once on contact entry.
		ef.Position = math3d.Vec3{Y: 0.2}
		ef.Burst(1)
		for range 30 {
			ef.Step(step)
		}
		if got := ef.Children()[0].Count(); got != 4 {
			t.Fatalf("after fast-path clear + re-attach + recycled slot: children=%d, want 4", got)
		}

		// (c) ReloadConfig shrinking MaxParticles while resting clears dropped slots for future re-emission.
		es := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{Y: 0.05},
			Gravity:      math3d.Vec3{Y: -9.8},
			MaxParticles: 4,
			LifetimeMin:  5 * time.Second,
			LifetimeMax:  5 * time.Second,
			Colliders:    []particles.Collider3D{plane},
			SubEmitters: []particles.SubEmitterRule3D{
				{Mode: particles.SubEmitterAtCollision, Amount: 1, Config: subCfg},
			},
			Seed: 52,
		})
		es.Burst(3)
		for range 15 {
			es.Step(step)
		}
		if es.Count() != 3 || es.Children()[0].Count() != 3 {
			t.Fatalf("shrink setup: count=%d children=%d, want 3 and 3", es.Count(), es.Children()[0].Count())
		}
		shrunk := es.Config()
		shrunk.MaxParticles = 1
		es.ReloadConfig(shrunk)
		if es.Count() != 1 {
			t.Fatalf("count after shrink = %d, want 1", es.Count())
		}
		grown := es.Config()
		grown.MaxParticles = 4
		es.ReloadConfig(grown)
		es.Position = math3d.Vec3{Y: 0.2}
		es.Burst(2) // reuses truncated slots 1 and 2
		for range 30 {
			es.Step(step)
		}
		if es.Count() != 3 || es.Children()[0].Count() != 5 {
			t.Fatalf("after shrink + regrow + re-emit: count=%d children=%d, want 3 and 5", es.Count(), es.Children()[0].Count())
		}

		// (d) Resting particle switched to a Kill: true collider fires atCollision + atEnd once and dies cleanly.
		killPlane := plane
		killPlane.Kill = true
		e.Colliders = []particles.Collider3D{killPlane}
		e.Step(step)
		if e.Count() != 0 {
			t.Fatalf("resting particle switched to Kill collider: count=%d, want 0", e.Count())
		}
		if got := e.Children()[0].Count(); got != 3 {
			t.Fatalf("atCollision count after switching resting particle to Kill = %d, want 3", got)
		}
		if got := e.Children()[1].Count(); got != 1 {
			t.Fatalf("atEnd count after switching resting particle to Kill = %d, want 1", got)
		}
	})
}

func TestEmitter3DAttractorsAndTurbulence(t *testing.T) {
	t.Run("sphere_box_vectorfield_attractors", func(t *testing.T) {
		// Sphere attractor at (5, 0, 0) pulls particle starting at (0, 0, 0) toward +X.
		es := particles.NewEmitter3D(particles.Emitter3DConfig{
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Attractors: []particles.Attractor3D{
				particles.SphereAttractor3D(math3d.Vec3{X: 5}, 10, 8, 1),
			},
		})
		es.Burst(1)
		es.Step(200 * time.Millisecond)
		if !(es.Particle(0).Velocity.X > 0) {
			t.Fatalf("sphere attractor did not pull toward +X: vel=%v", es.Particle(0).Velocity)
		}

		// Box attractor with negative strength repels particle away from center.
		eb := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: 1},
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Attractors: []particles.Attractor3D{
				particles.BoxAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 10, Y: 10, Z: 10}, -6, 0),
			},
		})
		eb.Burst(1)
		eb.Step(200 * time.Millisecond)
		if !(eb.Particle(0).Velocity.X > 0) {
			t.Fatalf("repelling box attractor did not push toward +X: vel=%v", eb.Particle(0).Velocity)
		}

		// Vector-field grid pushing toward +Z.
		vf := &particles.VectorField3D{
			Min:     math3d.Vec3{X: -5, Y: -5, Z: -5},
			Max:     math3d.Vec3{X: 5, Y: 5, Z: 5},
			SizeX:   2,
			SizeY:   2,
			SizeZ:   2,
			Vectors: make([]math3d.Vec3, 8),
		}
		for i := range vf.Vectors {
			vf.Vectors[i] = math3d.Vec3{Z: 1}
		}
		ev := particles.NewEmitter3D(particles.Emitter3DConfig{
			MaxParticles: 4,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Attractors: []particles.Attractor3D{
				particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 10, Y: 10, Z: 10}, vf, 5),
			},
		})
		ev.Burst(1)
		ev.Step(200 * time.Millisecond)
		if !(ev.Particle(0).Velocity.Z > 0) {
			t.Fatalf("vector field attractor did not push toward +Z: vel=%v", ev.Particle(0).Velocity)
		}
	})

	t.Run("turbulence_deterministic_seeded", func(t *testing.T) {
		cfg := particles.Emitter3DConfig{
			Shape:        particles.Sphere(2),
			MaxParticles: 32,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Turbulence: particles.Turbulence3D{
				Strength: 4,
				Scale:    0.75,
				Speed:    0.5,
				Seed:     99,
			},
			Seed: 42,
		}
		a := particles.NewEmitter3D(cfg)
		b := particles.NewEmitter3D(cfg)
		a.Burst(16)
		b.Burst(16)
		for range 10 {
			a.Step(16 * time.Millisecond)
			b.Step(16 * time.Millisecond)
		}
		moved := false
		for i := range a.Count() {
			pa, pb := a.Particle(i), b.Particle(i)
			if pa.Position != pb.Position || pa.Velocity != pb.Velocity {
				t.Fatalf("turbulence non-deterministic at %d: %+v vs %+v", i, pa, pb)
			}
			if pa.Velocity.LenSq() > 1e-6 {
				moved = true
			}
		}
		if !moved {
			t.Fatal("turbulence produced zero velocity across all particles")
		}
	})
}

func TestEmitter3DVelocityOverLifeCurves(t *testing.T) {
	t.Run("orbit_velocity_preserves_radius", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:     math3d.Vec3Up(),
			Shape:         particles.Points3D([]math3d.Vec3{{X: 2, Y: 0, Z: 0}}),
			MaxParticles:  4,
			LifetimeMin:   2 * time.Second,
			LifetimeMax:   2 * time.Second,
			OrbitVelocity: particles.FloatCurve{{T: 0, Value: math.Pi}}, // pi rad/s
		})
		e.Burst(1)
		// 500ms at pi rad/s rotates 90 deg around +Y: (2, 0, 0) -> (0, 0, -2)
		e.Step(500 * time.Millisecond)
		p := e.Particle(0)
		r := float32(math.Hypot(float64(p.Position.X), float64(p.Position.Z)))
		if !(math.Abs(float64(r-2.0)) <= 1e-3) {
			t.Fatalf("orbit radius = %v, want 2.0 (pos=%v)", r, p.Position)
		}
		if !(math.Abs(float64(p.Position.Z+2.0)) <= 1e-2) {
			t.Fatalf("orbit pos = %v, want ~(0, 0, -2)", p.Position)
		}
	})

	t.Run("radial_and_tangential_accel", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:       math3d.Vec3Up(),
			Shape:           particles.Points3D([]math3d.Vec3{{X: 2, Y: 0, Z: 0}}),
			MaxParticles:    4,
			LifetimeMin:     2 * time.Second,
			LifetimeMax:     2 * time.Second,
			RadialAccel:     particles.FloatCurve{{T: 0, Value: 4}},
			TangentialAccel: particles.FloatCurve{{T: 0, Value: 6}},
		})
		e.Burst(1)
		e.Step(500 * time.Millisecond)
		v := e.Particle(0).Velocity
		if !(math.Abs(float64(v.X-2.0)) <= 1e-3) {
			t.Fatalf("radial vx = %v, want 2.0", v.X)
		}
		// Y × (+X) = -Z, so tangential acceleration 6 * 0.5 = -3 along Z.
		if !(math.Abs(float64(v.Z+3.0)) <= 1e-3) {
			t.Fatalf("tangential vz = %v, want -3.0", v.Z)
		}
	})

	t.Run("damping_stops_without_reversing", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:    math3d.Vec3Right(),
			SpeedMin:     4,
			SpeedMax:     4,
			MaxParticles: 4,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Damping:      particles.FloatCurve{{T: 0, Value: 10}},
		})
		e.Burst(1)
		e.Step(100 * time.Millisecond) // 4 -> 3
		if !(math.Abs(float64(e.Particle(0).Velocity.X-3.0)) <= 1e-3) {
			t.Fatalf("damped vx = %v, want 3.0", e.Particle(0).Velocity.X)
		}
		e.Step(500 * time.Millisecond) // 3 - 5 -> clamped to 0
		if e.Particle(0).Velocity != (math3d.Vec3{}) {
			t.Fatalf("over-damped vel = %v, want zero", e.Particle(0).Velocity)
		}
	})
}

func TestEmitter3DTrailsRibbonAndTubeLifecycle(t *testing.T) {
	for _, mode := range []particles.Trail3DMode{particles.Trail3DRibbon, particles.Trail3DTube} {
		t.Run(mode.String(), func(t *testing.T) {
			e := particles.NewEmitter3D(particles.Emitter3DConfig{
				Direction:    math3d.Vec3Right(),
				SpeedMin:     5,
				SpeedMax:     5,
				MaxParticles: 8,
				LifetimeMin:  200 * time.Millisecond,
				LifetimeMax:  200 * time.Millisecond,
				Trail: &particles.Trail3DConfig{
					Mode:           mode,
					MaxPoints:      4,
					Lifetime:       300 * time.Millisecond,
					Width:          0.4,
					RadialSegments: 6,
					Color:          core.RGBA(0x33ccff, 1),
				},
			})
			e.Burst(2)
			for range 6 {
				e.Step(25 * time.Millisecond)
			}
			if e.TrailCount() != 2 {
				t.Fatalf("TrailCount = %d, want 2", e.TrailCount())
			}
			verts := e.AppendTrailVertices(nil, math3d.Vec3{Z: 10}, math3d.Vec3Right(), math3d.Vec3Up())
			if len(verts) == 0 || len(verts)%particles.Trail3DVertexStride != 0 {
				t.Fatalf("invalid trail vertex byte len %d", len(verts))
			}
			// Bounded max points = 4 -> at most 3 segments per particle.
			maxSegsPerParticle := 3
			vertsPerSeg := 6
			if mode == particles.Trail3DTube {
				vertsPerSeg = 6 * 6
			}
			maxBytes := 2 * maxSegsPerParticle * vertsPerSeg * particles.Trail3DVertexStride
			if len(verts) > maxBytes {
				t.Fatalf("trail bytes = %d exceeded bounded max %d", len(verts), maxBytes)
			}

			// Expire parent particles -> trails move cleanly to fading and eventually release.
			e.Step(100 * time.Millisecond)
			if e.Count() != 0 {
				t.Fatalf("expected particles expired, count=%d", e.Count())
			}
			if e.TrailCount() != 2 {
				t.Fatalf("expected 2 fading trails right after particle death, got %d", e.TrailCount())
			}
			for range 20 {
				e.Step(50 * time.Millisecond)
			}
			if e.TrailCount() != 0 {
				t.Fatalf("expected fading trails released after lifetime, got %d", e.TrailCount())
			}

			// Clear / Reset clean up active trails.
			e.Burst(2)
			e.Step(50 * time.Millisecond)
			e.Clear()
			if e.TrailCount() != 0 {
				t.Fatalf("TrailCount after Clear = %d, want 0", e.TrailCount())
			}
		})
	}
}

func TestEmitter3DFlipbookAndMeshInstances(t *testing.T) {
	t.Run("flipbook_fps_loop_offset_and_lifetime", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			MaxParticles: 4,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			Flipbook: particles.Flipbook3D{
				Columns: 2,
				Rows:    2,
				FPS:     4,
				Offset:  1,
				Loop:    true,
			},
		})
		e.Burst(1)
		if f := e.Particle(0).Frame; f != 1 {
			t.Fatalf("initial frame = %d, want 1", f)
		}
		u0, v0, us, vs := e.FrameUV(0)
		if u0 != 0.5 || v0 != 0 || us != 0.5 || vs != 0.5 {
			t.Fatalf("frame 1 UV = (%v,%v,%v,%v), want (0.5,0,0.5,0.5)", u0, v0, us, vs)
		}
		// +750ms at 4 fps = +3 frames: (1 + 3) % 4 = 0.
		e.Step(750 * time.Millisecond)
		if f := e.Particle(0).Frame; f != 0 {
			t.Fatalf("wrapped frame = %d, want 0", f)
		}

		// Non-looping clamps at last frame (3).
		e.Flipbook.Loop = false
		e.Step(500 * time.Millisecond)
		if f := e.Particle(0).Frame; f != 3 {
			t.Fatalf("clamped frame = %d, want 3", f)
		}

		buf := e.AppendFlipbookInstances(nil, math3d.Vec3Right(), math3d.Vec3Up())
		if len(buf) != particles.ParticleFlipbookInstanceStride {
			t.Fatalf("flipbook instance bytes = %d, want %d", len(buf), particles.ParticleFlipbookInstanceStride)
		}
		gotU := math.Float32frombits(binary.LittleEndian.Uint32(buf[40:]))
		gotV := math.Float32frombits(binary.LittleEndian.Uint32(buf[44:]))
		if gotU != 0.5 || gotV != 0.5 {
			t.Fatalf("packed frame 3 UV offset = (%v,%v), want (0.5,0.5)", gotU, gotV)
		}
	})

	t.Run("mesh_instances_84_byte_layout", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:           math3d.Vec3{X: 1, Y: 2, Z: 3},
			MaxParticles:       4,
			LifetimeMin:        time.Second,
			LifetimeMax:        time.Second,
			SizeMin:            2,
			SizeMax:            2,
			AngularVelocityMin: math3d.Vec3{Y: math.Pi},
			AngularVelocityMax: math3d.Vec3{Y: math.Pi},
			Color:              core.RGBA(0x112233, 1),
		})
		e.Burst(1)
		e.Step(250 * time.Millisecond)
		buf := e.AppendMeshInstances(nil)
		if len(buf) != particles.ParticleMeshInstanceStride {
			t.Fatalf("mesh instance bytes = %d, want %d", len(buf), particles.ParticleMeshInstanceStride)
		}
		// Translation column (indices 12, 13, 14 in column-major Mat4).
		tx := math.Float32frombits(binary.LittleEndian.Uint32(buf[12*4:]))
		ty := math.Float32frombits(binary.LittleEndian.Uint32(buf[13*4:]))
		tz := math.Float32frombits(binary.LittleEndian.Uint32(buf[14*4:]))
		if tx != 1 || ty != 2 || tz != 3 {
			t.Fatalf("mesh instance translation = (%v,%v,%v), want (1,2,3)", tx, ty, tz)
		}
		if buf[64] != 0x11 || buf[65] != 0x22 || buf[66] != 0x33 || buf[67] != 0xff {
			t.Fatalf("mesh instance RGBA = (%x,%x,%x,%x), want (11,22,33,ff)", buf[64], buf[65], buf[66], buf[67])
		}
	})
}

func TestEmitter3DPointsAndMeshSurfaceShapes(t *testing.T) {
	t.Run("points_with_normals_and_empty_safety", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape: particles.PointsWithNormals3D(
				[]math3d.Vec3{{X: 1, Y: 0, Z: 0}, {X: -1, Y: 0, Z: 0}},
				[]math3d.Vec3{{X: 1, Y: 0, Z: 0}, {X: -1, Y: 0, Z: 0}},
			),
			SpeedMin:     2,
			SpeedMax:     2,
			MaxParticles: 64,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         5,
		})
		e.Burst(32)
		for i := range e.Count() {
			p := e.Particle(i)
			if p.Position.X != 1 && p.Position.X != -1 {
				t.Fatalf("unexpected point spawn pos %v", p.Position)
			}
			if !(p.Position.X*p.Velocity.X > 0) {
				t.Fatalf("velocity %v does not follow point normal at %v", p.Velocity, p.Position)
			}
		}

		// Empty and NaN points safely emit at origin.
		empty := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.Points3D([]math3d.Vec3{{X: float32(math.NaN())}}),
			MaxParticles: 4,
		})
		empty.Burst(2)
		if !empty.Particle(0).Position.IsFinite() {
			t.Fatal("non-finite position from NaN point set")
		}
	})

	t.Run("mesh_surface_area_weighted_and_degenerate_safe", func(t *testing.T) {
		// Triangle 0: area = 0.5 (x in [0,1], z in [0,1], at y=0, normal = -Y or +Y).
		// Triangle 1: area = 4.5 (3x3 right triangle, 9x larger than triangle 0, shifted to x >= 10).
		positions := []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0}, // tri 0: area 0.5, normal +Y
			{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 3}, {X: 13, Y: 0, Z: 0}, // tri 1: area 4.5, normal +Y
			{X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, {X: 5, Y: 0, Z: 0}, // degenerate zero-area tri (ignored)
		}
		surf := particles.NewMeshSurface3D(positions, nil)
		if surf.TriangleCount() != 2 {
			t.Fatalf("TriangleCount = %d, want 2", surf.TriangleCount())
		}
		if !(math.Abs(surf.TotalArea()-5.0) <= 1e-5) {
			t.Fatalf("TotalArea = %v, want 5.0", surf.TotalArea())
		}

		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.MeshSurface(surf),
			SpeedMin:     1,
			SpeedMax:     1,
			MaxParticles: 4000,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         2026,
		})
		e.Burst(4000)
		bigCount := 0
		for i := range e.Count() {
			p := e.Particle(i)
			if p.Position.X >= 10 {
				bigCount++
			}
			if !(math.Abs(float64(p.Velocity.Y-1.0)) <= 1e-4) {
				t.Fatalf("expected emission along +Y face normal, got vel=%v", p.Velocity)
			}
		}
		// Expect ~90% on big triangle (4.5 / 5.0 = 0.90).
		frac := float64(bigCount) / 4000.0
		if !(frac >= 0.87) || !(frac <= 0.93) {
			t.Fatalf("area-weighted fraction on 9x triangle = %.3f, want ~0.90", frac)
		}

		// Empty / NaN / out-of-range indices safely fall back to origin.
		badSurf := particles.NewMeshSurface3D(
			[]math3d.Vec3{{X: float32(math.NaN())}},
			[]uint32{0, 1, 99},
		)
		eBad := particles.NewEmitter3D(particles.Emitter3DConfig{
			Shape:        particles.MeshSurface(badSurf),
			MaxParticles: 4,
		})
		eBad.Burst(2)
		if !eBad.Particle(0).Position.IsFinite() {
			t.Fatal("non-finite spawn from degenerate mesh")
		}
	})
}

func TestEmitter3DFullFeaturesDeterminismAndDtGuards(t *testing.T) {
	cfg := particles.Emitter3DConfig{
		Position:           math3d.Vec3{Y: 2},
		Direction:          math3d.Vec3Up(),
		Shape:              particles.Sphere(0.5),
		Rate:               60,
		MaxParticles:       256,
		MaxTotalParticles:  512,
		LifetimeMin:        300 * time.Millisecond,
		LifetimeMax:        600 * time.Millisecond,
		SpeedMin:           1,
		SpeedMax:           4,
		Spread:             0.6,
		Gravity:            math3d.Vec3{Y: -9.8},
		OrbitVelocity:      particles.FloatCurve{{T: 0, Value: 1.5}, {T: 1, Value: 0.2}},
		RadialAccel:        particles.FloatCurve{{T: 0, Value: 0.5}},
		TangentialAccel:    particles.FloatCurve{{T: 0, Value: 0.8}},
		Damping:            particles.FloatCurve{{T: 0, Value: 0.3}},
		AngularVelocityMin: math3d.Vec3{X: -2, Y: -2, Z: -2},
		AngularVelocityMax: math3d.Vec3{X: 2, Y: 2, Z: 2},
		Flipbook:           particles.Flipbook3D{Columns: 4, Rows: 4, FPS: 12, Loop: true, RandomStart: true},
		Colliders:          []particles.Collider3D{particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.6, 0.2)},
		Attractors:         []particles.Attractor3D{particles.SphereAttractor3D(math3d.Vec3{X: 1, Y: 1}, 6, 3, 1)},
		Turbulence:         particles.Turbulence3D{Strength: 2, Scale: 0.5, Speed: 0.4, Seed: 7},
		Trail:              &particles.Trail3DConfig{Mode: particles.Trail3DRibbon, MaxPoints: 8, Lifetime: 300 * time.Millisecond, Width: 0.1},
		SubEmitters: []particles.SubEmitterRule3D{
			{Mode: particles.SubEmitterAtCollision, Amount: 2, Config: particles.Emitter3DConfig{MaxParticles: 128, LifetimeMin: 200 * time.Millisecond, LifetimeMax: 200 * time.Millisecond}},
			{Mode: particles.SubEmitterAtEnd, Amount: 2, Config: particles.Emitter3DConfig{MaxParticles: 128, LifetimeMin: 200 * time.Millisecond, LifetimeMax: 200 * time.Millisecond}},
		},
		Seed: 1377,
	}

	a := particles.NewEmitter3D(cfg)
	b := particles.NewEmitter3D(cfg)

	// Guard dt <= 0 does nothing.
	a.Step(0)
	a.Step(-time.Millisecond)
	if a.TotalCount() != 0 {
		t.Fatalf("dt<=0 spawned particles: %d", a.TotalCount())
	}

	for range 45 {
		a.Step(16 * time.Millisecond)
		b.Step(16 * time.Millisecond)
	}

	camPos := math3d.Vec3{Z: 10}
	camRight, camUp := math3d.Vec3Right(), math3d.Vec3Up()
	if !bytes.Equal(a.AppendInstances(nil, camRight, camUp), b.AppendInstances(nil, camRight, camUp)) {
		t.Fatal("quad instances diverged between identical seeded runs")
	}
	if !bytes.Equal(a.AppendFlipbookInstances(nil, camRight, camUp), b.AppendFlipbookInstances(nil, camRight, camUp)) {
		t.Fatal("flipbook instances diverged between identical seeded runs")
	}
	if !bytes.Equal(a.AppendMeshInstances(nil), b.AppendMeshInstances(nil)) {
		t.Fatal("mesh instances diverged between identical seeded runs")
	}
	if !bytes.Equal(a.AppendTrailVertices(nil, camPos, camRight, camUp), b.AppendTrailVertices(nil, camPos, camRight, camUp)) {
		t.Fatal("trail vertices diverged between identical seeded runs")
	}
}

func TestEmitter3D10kSteadyStateZeroAllocs(t *testing.T) {
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:        math3d.Vec3{Y: 2},
		Shape:           particles.Sphere(2),
		MaxParticles:    2000,
		LifetimeMin:     time.Hour,
		LifetimeMax:     time.Hour,
		SpeedMin:        1,
		SpeedMax:        3,
		Gravity:         math3d.Vec3{Y: -9.8},
		OrbitVelocity:   particles.FloatCurve{{T: 0, Value: 1}},
		RadialAccel:     particles.FloatCurve{{T: 0, Value: 0.5}},
		TangentialAccel: particles.FloatCurve{{T: 0, Value: 0.5}},
		Damping:         particles.FloatCurve{{T: 0, Value: 0.1}},
		Flipbook:        particles.Flipbook3D{Columns: 4, Rows: 4, FPS: 12, Loop: true},
		Colliders:       []particles.Collider3D{particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.7, 0.1)},
		Attractors:      []particles.Attractor3D{particles.SphereAttractor3D(math3d.Vec3{Y: 1}, 10, 2, 1)},
		Turbulence:      particles.Turbulence3D{Strength: 1.5, Scale: 0.5, Speed: 0.3},
		Seed:            99,
	})
	e.Burst(2000)
	e.Step(16 * time.Millisecond)
	quadBuf := make([]byte, 0, 2000*particles.ParticleFlipbookInstanceStride)
	meshBuf := make([]byte, 0, 2000*particles.ParticleMeshInstanceStride)

	allocs := testing.AllocsPerRun(5, func() {
		e.Step(16 * time.Millisecond)
		quadBuf = e.AppendFlipbookInstances(quadBuf[:0], math3d.Vec3Right(), math3d.Vec3Up())
		meshBuf = e.AppendMeshInstances(meshBuf[:0])
	})
	if !(allocs <= 0) {
		t.Fatalf("steady-state allocs = %v, want 0", allocs)
	}
}

func benchmarkEmitter3D10kFeature(b *testing.B, cfg particles.Emitter3DConfig, meshMode bool) {
	cfg.MaxParticles = 10000
	cfg.LifetimeMin = time.Hour
	cfg.LifetimeMax = time.Hour
	cfg.Seed = 1377
	e := particles.NewEmitter3D(cfg)
	e.Burst(10000)
	var buf []byte
	if meshMode {
		buf = make([]byte, 0, 10000*particles.ParticleMeshInstanceStride)
	} else {
		buf = make([]byte, 0, 10000*particles.ParticleFlipbookInstanceStride)
	}
	e.Step(16 * time.Millisecond)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.Step(16 * time.Millisecond)
		if meshMode {
			buf = e.AppendMeshInstances(buf[:0])
		} else {
			buf = e.AppendFlipbookInstances(buf[:0], math3d.Vec3Right(), math3d.Vec3Up())
		}
	}
}

func BenchmarkEmitter3D10kWithCollision(b *testing.B) {
	benchmarkEmitter3D10kFeature(b, particles.Emitter3DConfig{
		Position:  math3d.Vec3{Y: 2},
		Shape:     particles.Sphere(1.5),
		Gravity:   math3d.Vec3{Y: -9.8},
		Colliders: []particles.Collider3D{particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), 0.7, 0.1)},
	}, false)
}

func BenchmarkEmitter3D10kWithAttractors(b *testing.B) {
	benchmarkEmitter3D10kFeature(b, particles.Emitter3DConfig{
		Shape:      particles.Sphere(3),
		Attractors: []particles.Attractor3D{particles.SphereAttractor3D(math3d.Vec3{}, 8, 4, 1)},
	}, false)
}

func BenchmarkEmitter3D10kWithTurbulence(b *testing.B) {
	benchmarkEmitter3D10kFeature(b, particles.Emitter3DConfig{
		Shape:      particles.Sphere(3),
		Turbulence: particles.Turbulence3D{Strength: 3, Scale: 0.5, Speed: 0.4},
	}, false)
}

func BenchmarkEmitter3D10kWithVelocityCurves(b *testing.B) {
	benchmarkEmitter3D10kFeature(b, particles.Emitter3DConfig{
		Shape:           particles.Sphere(3),
		OrbitVelocity:   particles.FloatCurve{{T: 0, Value: 1}},
		RadialAccel:     particles.FloatCurve{{T: 0, Value: 1}},
		TangentialAccel: particles.FloatCurve{{T: 0, Value: 1}},
		Damping:         particles.FloatCurve{{T: 0, Value: 0.5}},
	}, false)
}

func BenchmarkEmitter3D10kWithFlipbookAndMesh(b *testing.B) {
	benchmarkEmitter3D10kFeature(b, particles.Emitter3DConfig{
		Shape:              particles.Sphere(3),
		AngularVelocityMin: math3d.Vec3{X: -1, Y: -1, Z: -1},
		AngularVelocityMax: math3d.Vec3{X: 1, Y: 1, Z: 1},
		Flipbook:           particles.Flipbook3D{Columns: 4, Rows: 4, FPS: 16, Loop: true},
	}, true)
}

func TestEmitter3DEdgeCasesAndHardening(t *testing.T) {
	t.Run("attach_trail_after_burst_and_transparent_black_tail", func(t *testing.T) {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Direction:    math3d.Vec3Right(),
			SpeedMin:     2,
			SpeedMax:     2,
			MaxParticles: 16,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			Seed:         11,
		})
		e.Burst(4)
		// Enabling Trail after particles are already live must not panic on Step.
		e.AttachTrail3D(particles.Trail3DConfig{
			Mode:     particles.Trail3DRibbon,
			Lifetime: 500 * time.Millisecond,
			Width:    0.2,
			ColorCurve: particles.ColorCurve{
				{T: 0, Color: core.RGBA(0xff8800, 1)},
				{T: 1, Color: core.RGBA(0x000000, 0)},
			},
		})
		e.Step(50 * time.Millisecond)
		e.Step(50 * time.Millisecond)
		verts := e.AppendTrailVertices(nil, math3d.Vec3{Z: 5}, math3d.Vec3Right(), math3d.Vec3Up())
		if len(verts) == 0 || len(verts)%particles.Trail3DVertexStride != 0 {
			t.Fatalf("trail vertex bytes = %d, want non-empty multiple of %d", len(verts), particles.Trail3DVertexStride)
		}
		// Verify tail vertex at u=1 kept transparent black (0x00000000) rather than turning opaque white.
		foundTransparentBlack := false
		for off := 0; off < len(verts); off += particles.Trail3DVertexStride {
			if verts[off+32] == 0 && verts[off+33] == 0 && verts[off+34] == 0 && verts[off+35] == 0 {
				foundTransparentBlack = true
				break
			}
		}
		if !foundTransparentBlack {
			t.Fatal("trail ColorCurve fading to #00000000 was overwritten instead of staying transparent black")
		}

		// Also verify direct e.Trail assignment and ReloadConfig after Burst with no pre-allocated trail slice.
		e2 := particles.NewEmitter3D(particles.Emitter3DConfig{MaxParticles: 8, SpeedMin: 1, SpeedMax: 1, LifetimeMin: time.Second, LifetimeMax: time.Second})
		e2.Burst(3)
		e2.Trail = &particles.Trail3DConfig{Mode: particles.Trail3DTube, Width: 0.1}
		e2.Step(50 * time.Millisecond)
		if e2.TrailCount() != 3 {
			t.Fatalf("TrailCount after direct Trail assignment = %d, want 3", e2.TrailCount())
		}
	})

	t.Run("cyclic_sub_emitter_config_does_not_stack_overflow", func(t *testing.T) {
		rules := make([]particles.SubEmitterRule3D, 1)
		cfg := particles.Emitter3DConfig{
			MaxParticles:      8,
			MaxTotalParticles: 32,
			LifetimeMin:       100 * time.Millisecond,
			LifetimeMax:       100 * time.Millisecond,
			SubEmitters:       rules,
			Seed:              13,
		}
		rules[0] = particles.SubEmitterRule3D{
			Mode:   particles.SubEmitterAtStart,
			Amount: 1,
			Config: cfg,
		}
		e := particles.NewEmitter3D(cfg)
		e.Burst(2)
		e.Step(16 * time.Millisecond)
		if e.TotalCount() > 32 {
			t.Fatalf("cyclic sub-emitter exceeded budget: %d > 32", e.TotalCount())
		}
		_ = e.Config()
	})

	t.Run("grid_dimension_overflow_rejected_safely", func(t *testing.T) {
		halfMax := math.MaxInt/2 + 2
		hg := &particles.HeightGrid3D{
			CellSize: 1,
			Cols:     halfMax,
			Rows:     2,
		}
		if _, ok := hg.HeightAt(0, 0); ok {
			t.Fatal("overflowing HeightGrid3D must not be valid")
		}
		if n := hg.NormalAt(0, 0); !n.IsFinite() {
			t.Fatalf("HeightGrid3D.NormalAt returned non-finite %v", n)
		}

		sdf := &particles.SDFGrid3D{
			Min:   math3d.Vec3{X: -1, Y: -1, Z: -1},
			Max:   math3d.Vec3{X: 1, Y: 1, Z: 1},
			SizeX: halfMax,
			SizeY: 2,
			SizeZ: 2,
		}
		if _, ok := sdf.Sample(math3d.Vec3{}); ok {
			t.Fatal("overflowing SDFGrid3D must not be valid")
		}

		vf := &particles.VectorField3D{
			Min:   math3d.Vec3{X: -1, Y: -1, Z: -1},
			Max:   math3d.Vec3{X: 1, Y: 1, Z: 1},
			SizeX: halfMax,
			SizeY: 2,
			SizeZ: 2,
		}
		if _, ok := vf.Sample(math3d.Vec3{}); ok {
			t.Fatal("overflowing VectorField3D must not be valid")
		}
	})

	t.Run("anisotropic_sdf_normal_accurate", func(t *testing.T) {
		// Linear plane SDF d(x, y, z) = (x + y)/sqrt(2) sampled on a 10:1 anisotropic box.
		// Exact gradient normal is (1/sqrt(2), 1/sqrt(2), 0), regardless of grid spacing.
		sdf := &particles.SDFGrid3D{
			Min:       math3d.Vec3{X: -10, Y: -1, Z: -1},
			Max:       math3d.Vec3{X: 10, Y: 1, Z: 1},
			SizeX:     3,
			SizeY:     3,
			SizeZ:     3,
			Distances: make([]float32, 27),
		}
		invSqrt2 := float32(1 / math.Sqrt2)
		for z := range 3 {
			for y := range 3 {
				py := float32(-1 + y)
				for x := range 3 {
					px := float32(-10 + 10*x)
					sdf.Distances[(z*3+y)*3+x] = (px + py) * invSqrt2
				}
			}
		}
		n := sdf.Normal(math3d.Vec3{})
		if !(math.Abs(float64(n.X-invSqrt2)) <= 1e-3) || !(math.Abs(float64(n.Y-invSqrt2)) <= 1e-3) || !(math.Abs(float64(n.Z)) <= 1e-3) {
			t.Fatalf("anisotropic SDF normal = %v, want (%v, %v, 0)", n, invSqrt2, invSqrt2)
		}
	})

	t.Run("flipbook_and_turbulence_large_inputs", func(t *testing.T) {
		fb := particles.Flipbook3D{Columns: 4, Rows: 4, FPS: 1e12, Loop: false}
		if got := fb.FrameIndex(1e12, 0.5, 0); got != 15 {
			t.Fatalf("non-looping flipbook with huge age*FPS = %d, want 15", got)
		}
		fbLoop := particles.Flipbook3D{Columns: 4, Rows: 4, FPS: 1e12, Loop: true}
		if got := fbLoop.FrameIndex(1e12, 0.5, 0); got < 0 || got >= 16 {
			t.Fatalf("looping flipbook with huge age*FPS = %d, want in [0, 15]", got)
		}
		if got := fb.FrameIndex(float32(math.NaN()), 0.5, 0); got != 0 {
			t.Fatalf("flipbook with NaN age = %d, want 0", got)
		}

		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:    math3d.Vec3{X: 1e12, Y: -1e12, Z: 1e20},
			Turbulence:  particles.Turbulence3D{Strength: 5, Scale: 1, Speed: 100},
			LifetimeMin: time.Second,
			LifetimeMax: time.Second,
			Seed:        7,
		})
		e.Burst(4)
		e.Step(16 * time.Millisecond)
		for i := range e.Count() {
			p := e.Particle(i)
			if !p.Position.IsFinite() || !p.Velocity.IsFinite() {
				t.Fatalf("turbulence at huge coords produced non-finite particle %d: pos=%v vel=%v", i, p.Position, p.Velocity)
			}
		}
	})
}

func TestMeshSurface3DDelegationParityAndDeterminism(t *testing.T) {
	positions := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}, {X: 1, Y: 0, Z: 0},
		{X: 10, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 3}, {X: 13, Y: 0, Z: 0},
	}
	indices := []uint32{0, 1, 2, 3, 4, 5}

	surf := particles.NewMeshSurface3D(positions, indices)
	direct, err := mesh3d.NewMeshSurfaceSampler(mesh3d.Mesh{Positions: positions, Indices: indices})
	if err != nil {
		t.Fatalf("mesh3d.NewMeshSurfaceSampler: %v", err)
	}
	if surf.TriangleCount() != direct.TriangleCount() {
		t.Fatalf("TriangleCount = %d, want %d", surf.TriangleCount(), direct.TriangleCount())
	}
	if !(math.Abs(surf.TotalArea()-direct.TotalArea()) <= 1e-9) {
		t.Fatalf("TotalArea = %v, want %v", surf.TotalArea(), direct.TotalArea())
	}

	eA := particles.NewEmitter3D(particles.Emitter3DConfig{
		Shape:         particles.MeshSurface(surf),
		DirectionMode: particles.DirectionModeShapeNormal,
		SpeedMin:      2,
		SpeedMax:      2,
		MaxParticles:  128,
		LifetimeMin:   time.Second,
		LifetimeMax:   time.Second,
		Seed:          4302,
	})
	eB := particles.NewEmitter3D(particles.Emitter3DConfig{
		Shape:         particles.EmitFromTriangles(positions, indices),
		DirectionMode: particles.DirectionModeShapeNormal,
		SpeedMin:      2,
		SpeedMax:      2,
		MaxParticles:  128,
		LifetimeMin:   time.Second,
		LifetimeMax:   time.Second,
		Seed:          4302,
	})
	eA.Burst(128)
	eB.Burst(128)
	for i := range 128 {
		pA, pB := eA.Particle(i), eB.Particle(i)
		if pA.Position != pB.Position || pA.Velocity != pB.Velocity {
			t.Fatalf("particle %d mismatch: %+v vs %+v", i, pA, pB)
		}
	}
}

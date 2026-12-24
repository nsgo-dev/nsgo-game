package particles_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

func Test2DFileCollidersPlaneRectCircleEffectAndSubEmitter(t *testing.T) {
	t.Run("plane stops particle at y=100", func(t *testing.T) {
		cfg, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: plane
      point: [0, 100]
      normal: [0, -1]
`))
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML: %v", err)
		}
		em := particles.NewEmitter(cfg)
		em.Burst(1)
		for range 120 {
			em.Update(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p := em.Particles()[0]
		if !(math.Abs(float64(p.Y-100)) <= 0.01) {
			t.Fatalf("particle Y = %g, want 100", p.Y)
		}
		if p.VY != 0 {
			t.Fatalf("particle VY = %g, want 0", p.VY)
		}
	})

	t.Run("rect stops particle at top edge y=100", func(t *testing.T) {
		cfg, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: rect
      x: -50
      y: 100
      width: 100
      height: 20
`))
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML: %v", err)
		}
		em := particles.NewEmitter(cfg)
		em.Burst(1)
		for range 120 {
			em.Update(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p := em.Particles()[0]
		if !(math.Abs(float64(p.Y-100)) <= 0.01) {
			t.Fatalf("particle Y = %g, want 100", p.Y)
		}
	})

	t.Run("circle stops particle at top y=100", func(t *testing.T) {
		cfg, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: circle
      x: 0
      y: 120
      radius: 20
`))
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML: %v", err)
		}
		em := particles.NewEmitter(cfg)
		em.Burst(1)
		for range 120 {
			em.Update(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p := em.Particles()[0]
		if !(math.Abs(float64(p.Y-100)) <= 0.05) {
			t.Fatalf("particle Y = %g, want 100", p.Y)
		}
	})

	t.Run("effect inline emitter collides without Go collider", func(t *testing.T) {
		fx, err := particles.UnmarshalEffectYAML([]byte(`version: 1
emitters:
  - config:
      maxParticles: 16
      lifetimeMin: 5s
      lifetimeMax: 5s
      gravityY: 600
      bursts:
        - time: 0s
          count: 1
      collision:
        enabled: true
        mode: stop
        colliders:
          - kind: plane
            point: [0, 100]
            normal: [0, -1]
    events:
      collision: true
`))
		if err != nil {
			t.Fatalf("UnmarshalEffectYAML: %v", err)
		}
		player, err := particles.NewEffectPlayer(&fx, particles.EffectFiles{})
		if err != nil {
			t.Fatalf("NewEffectPlayer: %v", err)
		}
		collisions := 0
		var hitY float32
		player.OnEvent(func(ev particles.Event) {
			if ev.Kind == particles.EventCollision {
				collisions++
				hitY = ev.Y
			}
		})
		player.Play(0, 0)
		for range 120 {
			player.Update(time.Second / 60)
		}
		if collisions != 1 {
			t.Fatalf("effect collision events = %d, want 1", collisions)
		}
		if !(math.Abs(float64(hitY-100)) <= 0.01) {
			t.Fatalf("effect hitY = %g, want 100", hitY)
		}
	})

	t.Run("sub-emitter config collides without Go collider", func(t *testing.T) {
		cfg, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 50ms
lifetimeMax: 50ms
subEmitters:
  - trigger: death
    burstCount: 1
    config:
      maxParticles: 16
      lifetimeMin: 5s
      lifetimeMax: 5s
      gravityY: 600
      collision:
        enabled: true
        mode: kill
        colliders:
          - kind: plane
            point: [0, 100]
            normal: [0, -1]
`))
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML: %v", err)
		}
		em := particles.NewEmitter(cfg)
		em.Burst(1)
		// Step 100ms: parent dies at 50ms, spawning 1 child that has not yet reached y=100.
		for range 6 {
			em.Update(time.Second / 60)
		}
		if em.TotalCount() != 1 {
			t.Fatalf("after parent death, TotalCount = %d, want 1 child", em.TotalCount())
		}
		// Step 120 frames (~2s): child falls onto y=100 and is killed by its own file collider.
		for range 120 {
			em.Update(time.Second / 60)
		}
		if em.TotalCount() != 0 {
			t.Fatalf("after falling onto sub-emitter plane, TotalCount = %d, want 0", em.TotalCount())
		}
	})
}

func Test2DFileCollidersRoundTripAndValidation(t *testing.T) {
	src := []byte(`version: 1
space: world
shape:
  kind: point
maxParticles: 32
lifetimeMin: 2s
lifetimeMax: 2s
gravityY: 400
collision:
  enabled: true
  mode: stick
  bounce: 0.5
  friction: 0.25
  radius: 4
  lifetimeLoss: 0.5
  minKillSpeed: 25
  colliders:
    - kind: plane
      point: [0, 100]
      normal: [0, -1]
    - kind: rect
      x: 10
      y: 20
      width: 100
      height: 20
    - kind: circle
      x: 50
      y: 80
      radius: 15
`)
	cfg, err := particles.UnmarshalConfigYAML(src)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	out1, err := particles.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	if !bytes.Equal(out1, src) {
		t.Fatalf("YAML round-trip mismatch:\ngot:\n%s\nwant:\n%s", out1, src)
	}
	cfg2, err := particles.UnmarshalConfigYAML(out1)
	if err != nil {
		t.Fatalf("second UnmarshalConfigYAML: %v", err)
	}
	out2, err := particles.MarshalConfigYAML(cfg2)
	if err != nil {
		t.Fatalf("second MarshalConfigYAML: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Fatalf("second round-trip not byte-identical:\n1:\n%s\n2:\n%s", out1, out2)
	}

	// JSON round-trip.
	jdata, err := particles.MarshalConfigJSON(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigJSON: %v", err)
	}
	jcfg, err := particles.UnmarshalConfigJSON(jdata)
	if err != nil {
		t.Fatalf("UnmarshalConfigJSON: %v", err)
	}
	outJ, err := particles.MarshalConfigYAML(jcfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML(from JSON): %v", err)
	}
	if !bytes.Equal(outJ, src) {
		t.Fatalf("JSON->YAML round-trip mismatch:\ngot:\n%s\nwant:\n%s", outJ, src)
	}

	badCases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "unknown key in collider",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: plane
      normal: [0, -1]
      bogus: 1
`,
			wantField: "",
		},
		{
			name: "zero-length plane normal",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: plane
      point: [0, 100]
      normal: [0, 0]
`,
			wantField: "collision.colliders[0].normal",
		},
		{
			name: "non-finite plane point",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: plane
      point: [.nan, 100]
      normal: [0, -1]
`,
			wantField: "collision.colliders[0].point",
		},
		{
			name: "non-finite rect width",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: rect
      width: .inf
      height: 10
`,
			wantField: "collision.colliders[0]",
		},
		{
			name: "non-positive circle radius",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: circle
      radius: 0
`,
			wantField: "collision.colliders[0].radius",
		},
		{
			name: "unknown collider kind",
			yaml: `version: 1
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: triangle
`,
			wantField: "collision.colliders[0].kind",
		},
		{
			name: "lifetimeLoss out of range",
			yaml: `version: 1
collision:
  enabled: true
  mode: bounce
  lifetimeLoss: 1.5
`,
			wantField: "collision.lifetimeLoss",
		},
		{
			name: "negative minKillSpeed",
			yaml: `version: 1
collision:
  enabled: true
  mode: bounce
  minKillSpeed: -5
`,
			wantField: "collision.minKillSpeed",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
			if tc.wantField != "" {
				var le *loaderr.Error
				if !loaderrAs(err, &le) || !strings.Contains(le.Field, tc.wantField) {
					t.Fatalf("error = %v (field=%q), want field containing %q", err, func() string {
						if le != nil {
							return le.Field
						}
						return ""
					}(), tc.wantField)
				}
			}
		})
	}
}

func loaderrAs(err error, target **loaderr.Error) bool {
	if le, ok := err.(*loaderr.Error); ok {
		*target = le
		return true
	}
	return false
}

func Test2DReloadConfigFileVsRuntimeCollider(t *testing.T) {
	fileWithPlane := func(y float32) particles.Config {
		cfg, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
collision:
  enabled: true
  mode: stop
  colliders:
    - kind: plane
      point: [0, 100]
      normal: [0, -1]
`))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Collision.Collider = particles.MultiCollider{&particles.PlaneCollider{X: 0, Y: y, NX: 0, NY: -1}}
		return cfg
	}
	fileNoColliders, err := particles.UnmarshalConfigYAML([]byte(`version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
collision:
  enabled: true
  mode: stop
`))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("runtime collider preserved when reloaded config has none", func(t *testing.T) {
		em := particles.NewEmitter(fileNoColliders)
		runtimeCol := &particles.TileGridCollider{
			TileSize: 32,
			SolidAt:  func(col, row int) bool { return row >= 3 },
		}
		em.Collision.Collider = runtimeCol
		em.ReloadConfig(fileNoColliders)
		if em.Collision.Collider != runtimeCol {
			t.Fatal("ReloadConfig lost runtime collider when file defined none")
		}
	})

	t.Run("file collider updated and cleared on reload", func(t *testing.T) {
		em := particles.NewEmitter(fileWithPlane(100))
		if em.Collision.Collider == nil {
			t.Fatal("expected initial file collider")
		}
		// Update file collider to y=50.
		em.ReloadConfig(fileWithPlane(50))
		em.Burst(1)
		for range 120 {
			em.Update(time.Second / 60)
		}
		if !(math.Abs(float64(em.Particles()[0].Y-50)) <= 0.01) {
			t.Fatalf("after reload to y=50, particle Y = %g, want 50", em.Particles()[0].Y)
		}
		// Remove colliders from file -> cleared.
		em.ReloadConfig(fileNoColliders)
		if em.Collision.Collider != nil {
			t.Fatalf("expected file collider to be cleared when removed from config, got %T", em.Collision.Collider)
		}
	})
}

func Test2DCollisionLifetimeLoss(t *testing.T) {
	var deathEvents, colEvents int
	var deathSubSpawns, colSubSpawns int

	cfg := particles.Config{
		MaxParticles: 16,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		GravityY:     600,
		Collision: particles.CollisionConfig{
			Enabled:      true,
			Mode:         particles.CollideBounce,
			Bounce:       0.8,
			LifetimeLoss: 0.5,
			Collider:     &particles.PlaneCollider{X: 0, Y: 50, NX: 0, NY: -1},
		},
		SubEmitters: []particles.SubEmitterRule{
			{
				Trigger:    particles.TriggerOnDeath,
				BurstCount: 1,
				Config: particles.Config{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
			{
				Trigger:    particles.TriggerOnCollision,
				BurstCount: 1,
				Config: particles.Config{
					MaxParticles: 16,
					LifetimeMin:  10 * time.Second,
					LifetimeMax:  10 * time.Second,
				},
			},
		},
	}
	em := particles.NewEmitter(cfg)
	em.OnParticleEvent = func(ev particles.ParticleEvent) {
		switch ev.Kind {
		case particles.ParticleEventDeath:
			deathEvents++
		case particles.ParticleEventCollision:
			colEvents++
		}
	}
	em.Burst(1)

	// Step until the particle dies on its second collision.
	for step := range 300 {
		em.Update(time.Second / 60)
		if em.Count() == 0 {
			if step == 0 {
				t.Fatal("particle died on step 0")
			}
			break
		}
	}
	if em.Count() != 0 {
		t.Fatalf("particle still alive after 300 steps, want dead on second collision")
	}
	if colEvents != 2 {
		t.Fatalf("collision events = %d, want 2 (1st bounce + 2nd fatal impact)", colEvents)
	}
	if deathEvents != 1 {
		t.Fatalf("death events = %d, want 1", deathEvents)
	}
	// TotalCount includes only the live sub-emitter particles (1 death + 2 collision = 3).
	// Verify child counts directly via TotalCount: death sub-emitter fired once (1) + collision sub-emitter fired twice (2).
	if total := em.TotalCount(); total != 3 {
		t.Fatalf("sub-emitter TotalCount = %d, want 3 (1 death + 2 collision)", total)
	}
	_ = deathSubSpawns
	_ = colSubSpawns
}

func Test2DCollisionMinKillSpeed(t *testing.T) {
	var colEvents, deathEvents int
	cfg := particles.Config{
		MaxParticles: 16,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		GravityY:     500,
		Collision: particles.CollisionConfig{
			Enabled:      true,
			Mode:         particles.CollideBounce,
			Bounce:       0.5,
			MinKillSpeed: 50,
			Collider:     &particles.PlaneCollider{X: 0, Y: 25, NX: 0, NY: -1},
		},
	}
	// Dropping from y=0 to y=25 under g=500: impact speed = sqrt(2*500*25) ~= 158.1.
	// Bounce 1 outgoing speed ~= 79.1 (>= 50 -> survives).
	// Bounce 2 outgoing speed ~= 39.5 (< 50 -> killed on 2nd impact!).
	em := particles.NewEmitter(cfg)
	em.OnParticleEvent = func(ev particles.ParticleEvent) {
		switch ev.Kind {
		case particles.ParticleEventCollision:
			colEvents++
		case particles.ParticleEventDeath:
			deathEvents++
		}
	}
	em.Burst(1)

	for range 300 {
		em.Update(time.Second / 60)
		if em.Count() == 0 {
			break
		}
	}
	if em.Count() != 0 {
		t.Fatal("particle should have been killed once outgoing speed dropped below 50")
	}
	if colEvents != 2 {
		t.Fatalf("collision events = %d, want 2 (survived impact 1, killed on impact 2)", colEvents)
	}
	if deathEvents != 1 {
		t.Fatalf("death events = %d, want 1", deathEvents)
	}
}

func Test2DCollisionStickWorldAndLocal(t *testing.T) {
	t.Run("world space sticks, reports 1 collision, runs curves", func(t *testing.T) {
		colEvents := 0
		cfg := particles.Config{
			MaxParticles: 16,
			LifetimeMin:  2 * time.Second,
			LifetimeMax:  2 * time.Second,
			GravityY:     600,
			SizeCurve: particles.FloatCurve{
				{T: 0, Value: 1},
				{T: 1, Value: 3},
			},
			ColorCurve: particles.ColorCurve{
				{T: 0, Color: core.Color(0xff0000ff)},
				{T: 1, Color: core.Color(0x0000ffff)},
			},
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStick,
				Collider: &particles.PlaneCollider{X: 0, Y: 50, NX: 0, NY: -1},
			},
		}
		em := particles.NewEmitter(cfg)
		em.OnParticleEvent = func(ev particles.ParticleEvent) {
			if ev.Kind == particles.ParticleEventCollision {
				colEvents++
			}
		}
		em.Burst(1)

		// Step 60 frames (~1s): hits plane around ~0.4s and sticks.
		for range 60 {
			em.Update(time.Second / 60)
		}
		if em.Count() != 1 {
			t.Fatalf("count = %d, want 1", em.Count())
		}
		p1 := em.Particles()[0]
		if !(math.Abs(float64(p1.Y-50)) <= 0.01) {
			t.Fatalf("stuck Y = %g, want 50", p1.Y)
		}
		if p1.VX != 0 || p1.VY != 0 {
			t.Fatalf("stuck vel = (%g, %g), want (0, 0)", p1.VX, p1.VY)
		}
		sizeAt1s := p1.Size
		colorAt1s := p1.Color

		// Step another 30 frames (to ~1.5s): position unchanged, curves keep advancing.
		for range 30 {
			em.Update(time.Second / 60)
		}
		p2 := em.Particles()[0]
		if p2.X != p1.X || p2.Y != p1.Y {
			t.Fatalf("stuck position drifted from (%g,%g) to (%g,%g)", p1.X, p1.Y, p2.X, p2.Y)
		}
		if !(p2.Size > sizeAt1s+0.2) {
			t.Fatalf("size curve did not advance while stuck: at 1s=%g, at 1.5s=%g", sizeAt1s, p2.Size)
		}
		if p2.Color == colorAt1s {
			t.Fatalf("color curve did not advance while stuck: %#x", p2.Color)
		}
		if colEvents != 1 {
			t.Fatalf("collision events = %d, want exactly 1", colEvents)
		}
	})

	t.Run("local space keeps local contact point when emitter moves", func(t *testing.T) {
		colEvents := 0
		cfg := particles.Config{
			X:            10,
			Y:            20,
			Space:        particles.SpaceLocal,
			MaxParticles: 16,
			LifetimeMin:  3 * time.Second,
			LifetimeMax:  3 * time.Second,
			GravityY:     600,
			Collision: particles.CollisionConfig{
				Enabled:  true,
				Mode:     particles.CollideStick,
				Collider: &particles.PlaneCollider{X: 0, Y: 70, NX: 0, NY: -1},
			},
		}
		em := particles.NewEmitter(cfg)
		em.OnParticleEvent = func(ev particles.ParticleEvent) {
			if ev.Kind == particles.ParticleEventCollision {
				colEvents++
			}
		}
		em.Burst(1)

		for range 60 {
			em.Update(time.Second / 60)
		}
		pBefore := em.Particles()[0]
		if !(math.Abs(float64(pBefore.Y-50)) <= 0.01) {
			t.Fatalf("local stuck Y = %g, want 50 (world 70 - emitter Y 20)", pBefore.Y)
		}

		// Move the emitter and continue stepping.
		em.X = 200
		em.Y = 300
		for range 30 {
			em.Update(time.Second / 60)
		}
		pAfter := em.Particles()[0]
		if pAfter.X != pBefore.X || pAfter.Y != pBefore.Y {
			t.Fatalf("local stuck position changed from (%g,%g) to (%g,%g)", pBefore.X, pBefore.Y, pAfter.X, pAfter.Y)
		}
		if colEvents != 1 {
			t.Fatalf("local stick collision events = %d, want 1", colEvents)
		}
	})
}

func TestPlaneColliderNonFiniteInputsReturnNoHit(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cases := []struct {
		name              string
		c                 *particles.PlaneCollider
		px, py, x, y, rad float32
	}{
		{"nan origin X", &particles.PlaneCollider{X: nan, Y: 0, NX: 0, NY: -1}, 0, 0, 0, 10, 0},
		{"nan normal", &particles.PlaneCollider{X: 0, Y: 0, NX: nan, NY: -1}, 0, 0, 0, 10, 0},
		{"inf normal", &particles.PlaneCollider{X: 0, Y: 0, NX: inf, NY: -1}, 0, 0, 0, 10, 0},
		{"nan radius", &particles.PlaneCollider{X: 0, Y: 0, NX: 0, NY: -1}, 0, 0, 0, 10, nan},
		{"nan particle y", &particles.PlaneCollider{X: 0, Y: 0, NX: 0, NY: -1}, 0, 0, 0, nan, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hit, _, _, _, _ := tc.c.ResolveParticle(tc.px, tc.py, tc.x, tc.y, tc.rad)
			if hit {
				t.Fatalf("expected hit=false for %s", tc.name)
			}
		})
	}
}

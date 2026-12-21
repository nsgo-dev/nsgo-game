package particles_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
)

const contactStep = time.Second / 60

// contactEmitter2D drops one particle from (0, 0) at rest onto the top face (Y = 10) of a wide floor rect, counting collision events per step and TriggerOnCollision firings through a long-lived child.
type contactEmitter2D struct {
	e      *particles.Emitter
	steps  int
	events []int // step index of every ParticleEventCollision
}

func newContactEmitter2D(cc particles.CollisionConfig) *contactEmitter2D {
	cc.Enabled = true
	cc.Collider = &particles.RectCollider{X: -100, Y: 10, W: 200, H: 20}
	c := &contactEmitter2D{}
	c.e = &particles.Emitter{
		GravityY:    400,
		LifetimeMin: 5 * time.Second,
		LifetimeMax: 5 * time.Second,
		Seed:        4559,
		Collision:   cc,
		SubEmitters: []particles.SubEmitterRule{{
			Trigger:    particles.TriggerOnCollision,
			BurstCount: 1,
			Config:     particles.Config{MaxParticles: 1024, LifetimeMin: 10 * time.Second, LifetimeMax: 10 * time.Second},
		}},
		OnParticleEvent: func(ev particles.ParticleEvent) {
			if ev.Kind == particles.ParticleEventCollision {
				c.events = append(c.events, c.steps)
			}
		},
	}
	c.e.Burst(1)
	return c
}

func (c *contactEmitter2D) run(t *testing.T, steps int) {
	t.Helper()
	for range steps {
		c.steps++
		c.e.Update(contactStep)
	}
	if c.e.Count() != 1 {
		t.Fatalf("parent Count = %d, want 1", c.e.Count())
	}
}

func (c *contactEmitter2D) childCount() int {
	ch := c.e.Children()
	if len(ch) == 0 || ch[0] == nil {
		return 0
	}
	return ch[0].Count()
}

func TestEmitterRestingParticleReportsCollisionOnce(t *testing.T) {
	cases := []struct {
		name string
		cc   particles.CollisionConfig
	}{
		{"Stop", particles.CollisionConfig{Mode: particles.CollideStop}},
		{"BounceZero", particles.CollisionConfig{Mode: particles.CollideBounce, Bounce: 0}},
		{"StopRadius", particles.CollisionConfig{Mode: particles.CollideStop, Radius: 2}},
		{"BounceZeroRadius", particles.CollisionConfig{Mode: particles.CollideBounce, Bounce: 0, Radius: 2}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newContactEmitter2D(tc.cc)
			c.run(t, 120)
			if len(c.events) != 1 {
				t.Fatalf("collision events = %d at steps %v, want 1", len(c.events), c.events)
			}
			if got := c.childCount(); got != 1 {
				t.Fatalf("TriggerOnCollision children = %d, want 1", got)
			}
			// Resolution is unchanged: the resting particle stays on the (radius-expanded) top face.
			p := c.e.Particles()[0]
			if want := 10 - tc.cc.Radius; !near(p.Y, want) {
				t.Fatalf("resting Y = %v, want %v", p.Y, want)
			}
		})
	}
}

func TestEmitterBouncingParticleReportsEachBounceUntilSettled(t *testing.T) {
	c := newContactEmitter2D(particles.CollisionConfig{Mode: particles.CollideBounce, Bounce: 0.5})
	c.run(t, 180)
	if len(c.events) < 3 {
		t.Fatalf("collision events = %d at steps %v, want one per bounce (>= 3)", len(c.events), c.events)
	}
	for i := 1; i < len(c.events); i++ {
		if c.events[i]-c.events[i-1] < 2 {
			t.Fatalf("collision events on consecutive steps %v: a particle still in contact was reported again", c.events)
		}
	}
	if last := c.events[len(c.events)-1]; last > 120 {
		t.Fatalf("collision event at step %d after the particle settled (events %v)", last, c.events)
	}
	if got := c.childCount(); got != len(c.events) {
		t.Fatalf("TriggerOnCollision children = %d, want %d (one per reported collision)", got, len(c.events))
	}
	if p := c.e.Particles()[0]; math.Abs(float64(p.Y-10)) > 0.5 {
		t.Fatalf("settled Y = %v, want on the floor face (10)", p.Y)
	}
}

func TestEmitterLiftedRestingParticleReportsNewLanding(t *testing.T) {
	c := newContactEmitter2D(particles.CollisionConfig{Mode: particles.CollideStop})
	c.run(t, 60)
	if len(c.events) != 1 {
		t.Fatalf("first landing events = %d (%v), want 1", len(c.events), c.events)
	}
	// Lift the resting particle off the floor with an upward pull, then let it fall back.
	c.e.Attractors = []particles.Attractor2D{particles.PointAttractor2D(0, -1000, 5000, 1200, 0)}
	c.run(t, 15)
	if p := c.e.Particles()[0]; !(p.Y < 10) {
		t.Fatalf("attractor did not lift the particle off the floor: Y = %v", p.Y)
	}
	if len(c.events) != 1 {
		t.Fatalf("events while lifted = %d (%v), want 1", len(c.events), c.events)
	}
	c.e.Attractors = nil
	c.run(t, 90)
	if len(c.events) != 2 {
		t.Fatalf("collision events after landing again = %d (%v), want 2", len(c.events), c.events)
	}
	if got := c.childCount(); got != 2 {
		t.Fatalf("TriggerOnCollision children = %d, want 2", got)
	}
}

// newContactEmitter3D drops one particle at rest from 1 m onto a ground plane, counting atCollision firings through a long-lived child.
func newContactEmitter3D(bounce float32) *particles.Emitter3D {
	e := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Y: 1},
		Gravity:      math3d.Vec3{Y: -9.8},
		MaxParticles: 4,
		LifetimeMin:  5 * time.Second,
		LifetimeMax:  5 * time.Second,
		Colliders:    []particles.Collider3D{particles.PlaneCollider3D(math3d.Vec3{}, math3d.Vec3Up(), bounce, 0)},
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:   particles.SubEmitterAtCollision,
			Amount: 1,
			Config: particles.Emitter3DConfig{MaxParticles: 1024, LifetimeMin: 10 * time.Second, LifetimeMax: 10 * time.Second},
		}},
		Seed: 4559,
	})
	e.Burst(1)
	return e
}

func atCollisionCount(e *particles.Emitter3D) int {
	ch := e.Children()
	if len(ch) == 0 || ch[0] == nil {
		return 0
	}
	return ch[0].Count()
}

// stepContact3D steps e and returns the step indices (counting from start) on which atCollision fired.
func stepContact3D(t *testing.T, e *particles.Emitter3D, start, steps int) []int {
	t.Helper()
	var fired []int
	for i := range steps {
		before := atCollisionCount(e)
		e.Step(contactStep)
		if atCollisionCount(e) > before {
			fired = append(fired, start+i)
		}
	}
	if e.Count() != 1 {
		t.Fatalf("parent Count = %d, want 1", e.Count())
	}
	return fired
}

func TestEmitter3DRestingParticleFiresAtCollisionOnce(t *testing.T) {
	e := newContactEmitter3D(0)
	if fired := stepContact3D(t, e, 0, 120); len(fired) != 1 {
		t.Fatalf("atCollision fired on steps %v, want once", fired)
	}
	if y := e.Particle(0).Position.Y; math.Abs(float64(y)) > 1e-4 {
		t.Fatalf("resting Y = %v, want on the plane (0)", y)
	}
}

func TestEmitter3DBouncingParticleFiresEachBounceUntilSettled(t *testing.T) {
	e := newContactEmitter3D(0.5)
	fired := stepContact3D(t, e, 0, 180)
	if len(fired) < 3 {
		t.Fatalf("atCollision fired on steps %v, want one per bounce (>= 3)", fired)
	}
	for i := 1; i < len(fired); i++ {
		if fired[i]-fired[i-1] < 2 {
			t.Fatalf("atCollision fired on consecutive steps %v: a particle still in contact fired again", fired)
		}
	}
	if last := fired[len(fired)-1]; last > 120 {
		t.Fatalf("atCollision fired at step %d after the particle settled (steps %v)", last, fired)
	}
	if y := e.Particle(0).Position.Y; math.Abs(float64(y)) > 0.05 {
		t.Fatalf("settled Y = %v, want on the plane (0)", y)
	}
}

func TestEmitter3DLiftedRestingParticleFiresAtCollisionAgain(t *testing.T) {
	e := newContactEmitter3D(0)
	if fired := stepContact3D(t, e, 0, 60); len(fired) != 1 {
		t.Fatalf("first landing fired on steps %v, want once", fired)
	}
	// Lift the resting particle off the plane with an upward pull, then let it fall back.
	e.Attractors = []particles.Attractor3D{particles.SphereAttractor3D(math3d.Vec3{Y: 100}, 1000, 30, 0)}
	if fired := stepContact3D(t, e, 60, 15); len(fired) != 0 {
		t.Fatalf("atCollision fired while lifted on steps %v", fired)
	}
	if y := e.Particle(0).Position.Y; !(y > 0) {
		t.Fatalf("attractor did not lift the particle off the plane: Y = %v", y)
	}
	e.Attractors = nil
	if fired := stepContact3D(t, e, 75, 90); len(fired) != 1 {
		t.Fatalf("second landing fired on steps %v, want once", fired)
	}
}

func TestEmitter3DContactResetsAfterCollidersRemoved(t *testing.T) {
	e := newContactEmitter3D(0)
	if fired := stepContact3D(t, e, 0, 60); len(fired) != 1 {
		t.Fatalf("first landing fired on steps %v, want once", fired)
	}
	// Removing the colliders drops the resting particle through; restoring them must report the new contact.
	colliders := e.Colliders
	e.Colliders = nil
	stepContact3D(t, e, 60, 1)
	e.Colliders = colliders
	if fired := stepContact3D(t, e, 61, 30); len(fired) != 1 {
		t.Fatalf("contact after restoring colliders fired on steps %v, want once", fired)
	}
}

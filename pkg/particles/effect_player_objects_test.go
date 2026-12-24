package particles_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func newTestEffectPlayer(t *testing.T, data string) *particles.EffectPlayer {
	t.Helper()
	e, err := particles.UnmarshalEffectYAML([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func dotAtlas(w, h float32) *sprite.Atlas {
	return &sprite.Atlas{
		Image:  core.ImageSource{URI: "asset:fx.png"},
		Frames: map[string]sprite.Frame{"dot": {Name: "dot", W: w, H: h, Width: w, Height: h}},
	}
}

var testView = core.Bounds{Size: core.Size{Width: 100, Height: 100}}

func TestEffectPlayerRotates3DEmitters(t *testing.T) {
	p := newTestEffectPlayer(t, `version: 1
emitters3d:
  - config:
      space: world
      position: {x: 0, y: 0, z: 4}
      rate: 10
    offsetX: 10
`)
	p.Play(0, 0)
	p.SetTransform(0, 0, math.Pi/2)
	em := p.Emitters3D()[0]
	want := math3d.Vec3{X: 0, Y: 10, Z: 4}
	if d := em.Position.Sub(want).Len(); !(d <= 1e-4) {
		t.Fatalf("3D emitter at %+v after a quarter turn, want %+v", em.Position, want)
	}
	turn := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	if !em.Rotation.ApproxEqual(turn, 1e-5) {
		t.Fatalf("3D emitter rotation = %+v, want a quarter turn about Z %+v", em.Rotation, turn)
	}
	p.SetTransform(5, 6, 0)
	if want := (math3d.Vec3{X: 15, Y: 6, Z: 4}); !(em.Position.Sub(want).Len() <= 1e-4) || em.Rotation != (math3d.Quat{}) {
		t.Fatalf("3D emitter unturned at %+v rotation %+v, want %+v and its config rotation", em.Position, em.Rotation, want)
	}
}

func TestEffectPlayerCullKeepsStretchedStreaksInView(t *testing.T) {
	p := newTestEffectPlayer(t, `version: 1
emitters:
  - config:
      space: world
      rate: 100
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 400
      speedMax: 400
      velocityStretch: 0.5
      frameNames: [dot]
`)
	if err := p.SetAtlas(dotAtlas(4, 4)); err != nil {
		t.Fatal(err)
	}
	// Particles fly right from x=-300; at 400 pt/s each streak is 4*(1+400*0.5) = 804 pt wide, so it reaches past x=0.
	p.Play(-300, 50)
	p.Update(50 * time.Millisecond)
	if p.TotalCount() == 0 {
		t.Fatal("effect emitted no particles")
	}
	p.SetCull(particles.EffectCull{View: testView})
	if p.Culled() {
		t.Fatal("an effect whose stretched streaks reach into the view was culled")
	}
	elapsed := p.Elapsed()
	p.Update(10 * time.Millisecond)
	if p.Elapsed() == elapsed {
		t.Fatal("a visible stretched effect stopped updating")
	}
	p.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 2000}, Size: core.Size{Width: 100, Height: 100}}})
	if !p.Culled() {
		t.Fatal("an effect drawn entirely outside the view was not culled")
	}
}

func TestEffectPlayerCullKeepsTrailsInView(t *testing.T) {
	p := newTestEffectPlayer(t, `version: 1
emitters:
  - config:
      space: world
      bursts:
        - time: 0s
          count: 1
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 400
      speedMax: 400
      trail:
        lifetime: 2
        width: 2
`)
	p.Play(50, 50)
	for range 25 {
		p.Update(20 * time.Millisecond)
	}
	if p.TotalCount() != 1 {
		t.Fatalf("effect has %d particles, want the one burst particle", p.TotalCount())
	}
	// The particle is near x=250, its trail runs back to x=50, and the effect's origin moves off to x=1000.
	p.SetTransform(1000, 50, 0)
	p.SetCull(particles.EffectCull{View: testView})
	if p.Culled() {
		t.Fatal("an effect whose trail lies in the view was culled")
	}
	p.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 2000}, Size: core.Size{Width: 100, Height: 100}}})
	if !p.Culled() {
		t.Fatal("an effect drawn entirely outside the view was not culled")
	}
}

func TestEffectPlayerCullKeeps3DParticlesInView(t *testing.T) {
	p := newTestEffectPlayer(t, `version: 1
emitters3d:
  - config:
      space: world
      rate: 100
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 0
      speedMax: 0
`)
	p.Play(50, 50)
	p.Update(100 * time.Millisecond)
	if p.Emitters3D()[0].Count() == 0 {
		t.Fatal("3D emitter emitted no particles")
	}
	// The emitter moves away; its world-space particles stay at (50, 50).
	p.SetTransform(1000, 50, 0)
	p.SetCull(particles.EffectCull{View: testView})
	if p.Culled() {
		t.Fatal("an effect whose 3D particles lie in the view was culled")
	}
	elapsed := p.Elapsed()
	p.Update(10 * time.Millisecond)
	if p.Elapsed() == elapsed {
		t.Fatal("a visible 3D effect stopped updating")
	}
	p.SetCull(particles.EffectCull{View: core.Bounds{Origin: core.Point{X: 0, Y: 2000}, Size: core.Size{Width: 100, Height: 100}}})
	if !p.Culled() {
		t.Fatal("a 3D effect entirely outside the view was not culled")
	}
}

func TestEffectPlayerReloadFileKeepsParticles(t *testing.T) {
	files := particles.EffectFiles{Particle2D: func(string) (particles.Config, error) {
		return particles.Config{Rate: 100, LifetimeMin: time.Second, LifetimeMax: time.Second}, nil
	}}
	e, err := particles.UnmarshalEffectYAML([]byte("version: 1\nemitters:\n  - file: fx/spark.particles.yaml\n    offsetX: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&e, files)
	if err != nil {
		t.Fatal(err)
	}
	p.Play(100, 100)
	p.Update(100 * time.Millisecond)
	before := p.TotalCount()
	if before == 0 {
		t.Fatal("effect emitted no particles")
	}
	if p.ReloadFile("fx/other.particles.yaml", particles.Config{Rate: 7}) {
		t.Fatal("ReloadFile reported a file the effect does not name")
	}
	if !p.ReloadFile("fx/spark.particles.yaml", particles.Config{Rate: 7, X: 3, LifetimeMin: time.Second, LifetimeMax: time.Second}) {
		t.Fatal("ReloadFile did not find the effect's file emitter")
	}
	em := p.Emitters()[0]
	if em.Rate != 7 || p.TotalCount() != before {
		t.Fatalf("after reload rate %v count %d, want rate 7 and the %d live particles kept", em.Rate, p.TotalCount(), before)
	}
	if em.X != 108 || em.Y != 100 {
		t.Fatalf("reloaded emitter at (%v, %v), want (108, 100)", em.X, em.Y)
	}
}

package scenemodel

import (
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestBuildParticles3DInheritsProjectGravity(t *testing.T) {
	emitterYAML := `version: 1
gravity: {y: -2}
gravityScale: 0.5
lifetimeMin: "2s"
lifetimeMax: "2s"
bursts:
  - time: "0s"
    count: 1
`
	runWithGameYAML := func(gameYAML string) float32 {
		t.Helper()
		assets := NewAssets(fstest.MapFS{
			"game.yaml":                  {Data: []byte(gameYAML)},
			"fx/sparks.particles3d.yaml": {Data: []byte(emitterYAML)},
		})
		built, err := Build(particles3DScene(true), scene3d.NewNode("root"), assets)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		em := built.Emitter3D("sparks")
		if em == nil || em.Emitter == nil {
			t.Fatal("expected built 3D emitter")
		}
		// Step 1 fires burst at t=0; step 2 accelerates the live particle for 0.1s.
		built.StepParticles(time.Second / 10)
		built.StepParticles(time.Second / 10)
		if em.Emitter.Count() != 1 {
			t.Fatalf("expected 1 live 3D particle, got %d", em.Emitter.Count())
		}
		p := em.Emitter.Particle(0)
		return p.Velocity.Y
	}

	vy1 := runWithGameYAML("version: 2\nphysics:\n  gravity3D: {x: 0, y: -20, z: 0}\n")
	// Expected acceleration = -2 + 0.5*(-20) = -12; after 0.1s => VY = -1.2.
	if math.Abs(float64(vy1-(-1.2))) > 1e-3 {
		t.Fatalf("with gravity3D=-20: VY = %v, want -1.2", vy1)
	}

	// Changing game.yaml changes emitter acceleration without editing the emitter file.
	vy2 := runWithGameYAML("version: 2\nphysics:\n  gravity3D: {x: 0, y: -8, z: 0}\n")
	// Expected acceleration = -2 + 0.5*(-8) = -6; after 0.1s => VY = -0.6.
	if math.Abs(float64(vy2-(-0.6))) > 1e-3 {
		t.Fatalf("with gravity3D=-8: VY = %v, want -0.6", vy2)
	}
}

package sceneformat_test

import (
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestBuildParticles2DInheritsProjectGravity(t *testing.T) {
	emitterYAML := `version: 1
gravityY: 10
gravityScale: 0.5
lifetimeMin: "2s"
lifetimeMax: "2s"
bursts:
  - time: "0s"
    count: 1
`
	sceneYAML := `version: 4
layers:
  - name: main
    objects:
      - id: sparks
        x: 0
        y: 0
        particles:
          file: fx/sparks.particles.yaml
          autostart: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	runWithGameYAML := func(gameYAML string) float32 {
		t.Helper()
		fsys := fstest.MapFS{
			"game.yaml":                {Data: []byte(gameYAML)},
			"fx/sparks.particles.yaml": {Data: []byte(emitterYAML)},
		}
		built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		bo := built.Objects["sparks"]
		if bo == nil || bo.Emitter == nil {
			t.Fatal("expected built 2D emitter")
		}
		// Step 1 fires burst at t=0; step 2 accelerates the live particle for 0.1s.
		built.Update(time.Second / 10)
		built.Update(time.Second / 10)
		ps := bo.Emitter.Particles()
		if len(ps) != 1 {
			t.Fatalf("got %d particles, want 1", len(ps))
		}
		return ps[0].VY
	}

	vy1 := runWithGameYAML("version: 2\nphysics:\n  gravity2D: {x: 0, y: 980}\n")
	// Expected acceleration = 10 + 0.5*980 = 500; after 0.1s => VY = 50.
	if !(math.Abs(float64(vy1-50.0)) <= 1e-3) {
		t.Fatalf("with gravity2D=980: VY = %v, want 50.0", vy1)
	}

	// Changing game.yaml changes emitter acceleration without editing the emitter file.
	vy2 := runWithGameYAML("version: 2\nphysics:\n  gravity2D: {x: 0, y: 200}\n")
	// Expected acceleration = 10 + 0.5*200 = 110; after 0.1s => VY = 11.
	if !(math.Abs(float64(vy2-11.0)) <= 1e-3) {
		t.Fatalf("with gravity2D=200: VY = %v, want 11.0", vy2)
	}
}

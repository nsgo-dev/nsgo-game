package sceneformat_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSceneParticlesTilemapCollision(t *testing.T) {
	tilesetYAML := `version: 1
name: floor
tileWidth: 16
tileHeight: 16
image: tiles/floor.png
columns: 2
tileCount: 2
tiles:
  - id: 0
    solid: true
`
	stopEmitterYAML := `version: 1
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
`
	bounceEmitterYAML := `version: 1
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
gravityY: 600
bursts:
  - time: 0s
    count: 1
collision:
  enabled: true
  mode: bounce
  bounce: 0.8
`
	effectYAML := `version: 1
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
    events:
      collision: true
`
	// Row 4 (y = 64..80) is solid. Emitter spawns at (24, 16) and falls onto y = 64.
	sceneYAML := `version: 2
name: TilemapParticles
virtualWidth: 128
virtualHeight: 128
layers:
  - name: ground
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 4
      height: 5
      tilesetFile: tilesets/floor.tileset.yaml
      tileLayers:
        - name: solids
          rows:
            - . . . .
            - . . . .
            - . . . .
            - . . . .
            - 0 0 0 0
  - name: fx
    objects:
      - id: stopper
        x: 24
        y: 16
        particles:
          file: fx/stop.particles.yaml
          collision:
            tilemap: ground
      - id: bouncer
        x: 24
        y: 16
        particles:
          file: fx/bounce.particles.yaml
          collision:
            tilemap: ground
      - id: effect_stopper
        x: 24
        y: 16
        particles:
          effect: fx/stop.effect.yaml
          collision:
            tilemap: ground
`
	fsys := fstest.MapFS{
		"tilesets/floor.tileset.yaml": {Data: []byte(tilesetYAML)},
		"fx/stop.particles.yaml":      {Data: []byte(stopEmitterYAML)},
		"fx/bounce.particles.yaml":    {Data: []byte(bounceEmitterYAML)},
		"fx/stop.effect.yaml":         {Data: []byte(effectYAML)},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Verify YAML round-trip preserves particles.collision.tilemap.
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	assets := &imageAssets{FSAssets: sceneformat.FSAssets{FS: fsys}}
	built, err := sceneformat.Build(doc2, assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	stopper := built.Object("stopper")
	bouncer := built.Object("bouncer")
	fxObj := built.Object("effect_stopper")
	if stopper == nil || stopper.Emitter == nil || bouncer == nil || bouncer.Emitter == nil || fxObj == nil || fxObj.Effect == nil {
		t.Fatal("expected stopper, bouncer, and effect_stopper objects")
	}

	fxCollisions := 0
	var fxHitY float32
	fxObj.Effect.OnEvent(func(ev particles.Event) {
		if ev.Kind == particles.EventCollision {
			fxCollisions++
			fxHitY = ev.Y
		}
	})

	bouncedUp := false
	for range 120 {
		built.Update(time.Second / 60)
		if bouncer.Emitter.Count() == 1 && bouncer.Emitter.Particles()[0].VY < 0 {
			bouncedUp = true
		}
	}

	if stopper.Emitter.Count() != 1 {
		t.Fatalf("stopper count = %d, want 1", stopper.Emitter.Count())
	}
	if gotY := stopper.Emitter.Particles()[0].Y; !(math.Abs(float64(gotY-64)) <= 0.01) {
		t.Fatalf("stopper Y = %g, want 64 (top of solid row 4)", gotY)
	}
	if !bouncedUp {
		t.Fatal("bouncer particle never bounced upward off solid tile row")
	}
	if bouncer.Emitter.Count() != 1 || !(bouncer.Emitter.Particles()[0].Y <= 64.01) {
		t.Fatalf("bouncer particle passed through solid tile row: %+v", bouncer.Emitter.Particles())
	}
	if fxCollisions != 1 || !(math.Abs(float64(fxHitY-64)) <= 0.01) {
		t.Fatalf("effect collision events = %d (hitY=%g), want 1 at y=64", fxCollisions, fxHitY)
	}
}

func TestSceneParticlesTilemapCollisionErrors(t *testing.T) {
	emitterYAML := `version: 1
maxParticles: 8
lifetimeMin: 1s
lifetimeMax: 1s
collision:
  enabled: true
  mode: stop
`
	tilesetYAML := `version: 1
name: floor
tileWidth: %d
tileHeight: %d
image: tiles/floor.png
columns: 1
tileCount: 1
tiles:
  - id: 0
    solid: true
`
	fsys := fstest.MapFS{
		"fx/stop.particles.yaml":       {Data: []byte(emitterYAML)},
		"tilesets/square.tileset.yaml": {Data: fmt.Appendf(nil, tilesetYAML, 16, 16)},
		"tilesets/wide.tileset.yaml":   {Data: fmt.Appendf(nil, tilesetYAML, 16, 8)},
	}
	assets := &imageAssets{FSAssets: sceneformat.FSAssets{FS: fsys}}

	// gridScene is a 2 by 2 solid grid named ground; %s is the extra tilemap fields, %d the tile size, %s the tileset.
	const gridScene = `version: 4
name: Grid
layers:
  - name: ground
    tilemap:
%s      tileWidth: %d
      tileHeight: %d
      width: 2
      height: 2
      tilesetFile: tilesets/%s.tileset.yaml
      data: [1, 1, 1, 1]
  - name: fx
    objects:
      - id: p1
        particles:
          file: fx/stop.particles.yaml
          collision:
            tilemap: ground
`
	for _, tc := range []struct {
		name, fields string
		tw, th       int
		tileset      string
		want         string
	}{
		{"isometric", "      orientation: isometric\n", 16, 16, "square", `layer "ground" is not orthogonal`},
		{"staggered", "      orientation: staggered\n", 16, 16, "square", `layer "ground" is not orthogonal`},
		{"hexagonal", "      orientation: hexagonal\n", 16, 16, "square", `layer "ground" is not orthogonal`},
		{"non-square tiles", "", 16, 8, "wide", `layer "ground" has 16x8 tiles`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse(fmt.Appendf(nil, gridScene, tc.fields, tc.tw, tc.th, tc.tileset))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = sceneformat.Build(doc, assets)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want error containing %q", err, tc.want)
			}
		})
	}

	t.Run("missing layer", func(t *testing.T) {
		doc, err := sceneformat.Parse([]byte(`version: 2
name: MissingLayer
layers:
  - name: fx
    objects:
      - id: p1
        particles:
          file: fx/stop.particles.yaml
          collision:
            tilemap: nonexistent
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = sceneformat.Build(doc, assets)
		if err == nil || !strings.Contains(err.Error(), "nonexistent") {
			t.Fatalf("Build error = %v, want error naming nonexistent layer", err)
		}
	})

	t.Run("layer without tilemap", func(t *testing.T) {
		doc, err := sceneformat.Parse([]byte(`version: 2
name: NoTilemap
layers:
  - name: empty
  - name: fx
    objects:
      - id: p1
        particles:
          file: fx/stop.particles.yaml
          collision:
            tilemap: empty
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = sceneformat.Build(doc, assets)
		if err == nil || !strings.Contains(err.Error(), "empty") {
			t.Fatalf("Build error = %v, want error naming layer without tilemap", err)
		}
	})
}

func TestSceneResolveDeepClonesParticlesCollision(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Base",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "sparks",
						Particles: &sceneformat.ParticlesRef{
							File:      "fx/sparks.particles.yaml",
							Collision: &sceneformat.ParticlesCollisionRef{Tilemap: "ground"},
						},
					},
				},
			},
		},
	}
	child := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Name:     "Child",
		Inherits: "base.scene.yaml",
	}
	resolved, err := sceneformat.Resolve(child, docSceneResolver{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	got := resolved.Layers[0].Objects[0].Particles
	if got == nil || got.Collision == nil || got.Collision.Tilemap != "ground" {
		t.Fatalf("resolved particles = %+v, want collision.tilemap=ground", got)
	}
	if got.Collision == base.Layers[0].Objects[0].Particles.Collision {
		t.Fatal("Resolve aliased ParticlesRef.Collision pointer with base scene")
	}
}

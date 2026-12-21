package sceneformat_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestLightmapSceneHashDeterminismAndSensitivity(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
        lightmap:
          static: true
          texelScale: 1
      - id: lamp
        y: 2.5
        light:
          kind: point
          color: "#ffeedd"
          intensity: 4
          range: 8
          bake: static
      - id: player
        y: 1
        mesh: sphere
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	h1 := sceneformat.LightmapSceneHash(doc)
	h2 := sceneformat.LightmapSceneHash(doc.Clone())
	if !strings.HasPrefix(h1, "sha256:") || len(h1) != len("sha256:")+64 {
		t.Fatalf("unexpected hash format %q", h1)
	}
	if h1 != h2 {
		t.Fatalf("hash not deterministic: %q vs %q", h1, h2)
	}

	// Changing non-lighting fields (e.g. moving a dynamic object or setting scene.Lightmaps) must NOT change the hash.
	dNoChange := doc.Clone()
	dNoChange.Lightmaps = "scenes/level.lightmaps.yaml"
	dNoChange.Layers[0].Objects[2].X = 3.5
	if got := sceneformat.LightmapSceneHash(dNoChange); got != h1 {
		t.Fatalf("moving dynamic object or setting Lightmaps changed hash: %q vs %q", got, h1)
	}

	// Moving a static object MUST change the hash.
	dMovedStatic := doc.Clone()
	dMovedStatic.Layers[0].Objects[0].X = 1.0
	if got := sceneformat.LightmapSceneHash(dMovedStatic); got == h1 {
		t.Fatal("moving static object did not change hash")
	}

	// Changing texelScale MUST change the hash.
	dTexel := doc.Clone()
	dTexel.Layers[0].Objects[0].Lightmap.TexelScale = 2
	if got := sceneformat.LightmapSceneHash(dTexel); got == h1 {
		t.Fatal("changing texelScale did not change hash")
	}

	// Changing light bake mode or intensity MUST change the hash.
	dLight := doc.Clone()
	dLight.Layers[0].Objects[1].Light.Bake = "dynamic"
	if got := sceneformat.LightmapSceneHash(dLight); got == h1 {
		t.Fatal("changing light bake mode did not change hash")
	}
}

func TestLightmapSceneHashCoversMorphWeights(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: statue
        model: models/statue.glb
        lightmap:
          static: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plain := sceneformat.LightmapSceneHash(doc)

	posed := doc.Clone()
	posed.Layers[0].Objects[0].MorphWeights = map[string]float32{"smile": 1, "blink": 0.5}
	h := sceneformat.LightmapSceneHash(posed)
	if h == plain {
		t.Fatal("setting morph weights on a static model did not change the hash")
	}
	if got := sceneformat.LightmapSceneHash(posed.Clone()); got != h {
		t.Fatalf("hash with morph weights not deterministic: %q vs %q", got, h)
	}
	reposed := posed.Clone()
	reposed.Layers[0].Objects[0].MorphWeights["smile"] = 0.25
	if got := sceneformat.LightmapSceneHash(reposed); got == h {
		t.Fatal("changing a morph weight on a static model did not change the hash")
	}
}

func TestLightmapSceneHashCoversDeform(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: column
        mesh: box
        lightmap:
          static: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plain := sceneformat.LightmapSceneHash(doc)

	twisted := doc.Clone()
	twisted.Layers[0].Objects[0].Deform = []sceneformat.DeformDoc{{Kind: "twist", Angle: 90}}
	h := sceneformat.LightmapSceneHash(twisted)
	if h == plain {
		t.Fatal("adding a deform to a static mesh did not change the hash")
	}
	if got := sceneformat.LightmapSceneHash(twisted.Clone()); got != h {
		t.Fatalf("hash with a deform not deterministic: %q vs %q", got, h)
	}
	for name, edit := range map[string]func(*sceneformat.DeformDoc){
		"kind":   func(d *sceneformat.DeformDoc) { d.Kind = "bend" },
		"axis":   func(d *sceneformat.DeformDoc) { d.Axis = "x" },
		"angle":  func(d *sceneformat.DeformDoc) { d.Angle = 45 },
		"factor": func(d *sceneformat.DeformDoc) { d.Factor = -0.5 },
		"limits": func(d *sceneformat.DeformDoc) { d.Limits = &[2]float32{0, 0.5} },
		"slices": func(d *sceneformat.DeformDoc) { d.Slices = 4 },
	} {
		changed := twisted.Clone()
		edit(&changed.Layers[0].Objects[0].Deform[0])
		if got := sceneformat.LightmapSceneHash(changed); got == h {
			t.Errorf("changing the deform's %s did not change the hash", name)
		}
	}
}

func TestLightmapSceneHashCoversSubdivide(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: blob
        mesh: box
        lightmap:
          static: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plain := sceneformat.LightmapSceneHash(doc)

	smooth := doc.Clone()
	smooth.Layers[0].Objects[0].Subdivide = &sceneformat.SubdivideDoc{Levels: 1}
	h := sceneformat.LightmapSceneHash(smooth)
	if h == plain {
		t.Fatal("subdividing a static mesh did not change the hash")
	}
	smoother := smooth.Clone()
	smoother.Layers[0].Objects[0].Subdivide.Levels = 3
	if got := sceneformat.LightmapSceneHash(smoother); got == h {
		t.Fatal("changing the subdivision levels of a static mesh did not change the hash")
	}
}

func TestLightmapSceneHashCoversSpotProjector(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        lightmap:
          static: true
      - id: spot
        y: 3
        rotX: -1.5707963
        light:
          kind: spot
          color: "#ffffff"
          intensity: 12
          outerCone: 45
          bake: static
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	plain := sceneformat.LightmapSceneHash(doc)

	empty := doc.Clone()
	empty.Layers[0].Objects[1].Light.Projector = ""
	if got := sceneformat.LightmapSceneHash(empty); got != plain {
		t.Fatalf("explicit empty projector changed hash: %q vs %q", got, plain)
	}

	withWindow := doc.Clone()
	withWindow.Layers[0].Objects[1].Light.Projector = "textures/window.png"
	h1 := sceneformat.LightmapSceneHash(withWindow)
	if h1 == plain {
		t.Fatal("setting spot projector did not change LightmapSceneHash")
	}
	if got := sceneformat.LightmapSceneHash(withWindow.Clone()); got != h1 {
		t.Fatalf("hash with spot projector not deterministic: %q vs %q", got, h1)
	}

	withGobo := withWindow.Clone()
	withGobo.Layers[0].Objects[1].Light.Projector = "textures/gobo.png"
	h2 := sceneformat.LightmapSceneHash(withGobo)
	if h2 == h1 || h2 == plain {
		t.Fatalf("changing spot projector did not change LightmapSceneHash: plain=%q h1=%q h2=%q", plain, h1, h2)
	}
}

func TestLightmapSceneHashCoversSkyAtmosphere(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky:
    kind: physical
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        lightmap:
          static: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	earth := sceneformat.LightmapSceneHash(doc)
	climbed := doc.Clone()
	climbed.Environment.Sky.Atmosphere = &sceneformat.SkyAtmosphereDoc{ObserverAltitude: sceneformat.Float32(5000)}
	h := sceneformat.LightmapSceneHash(climbed)
	if h == earth {
		t.Fatal("setting the sky's observer altitude did not change the hash")
	}
	hazier := climbed.Clone()
	hazier.Environment.Sky.Atmosphere.OzoneAbsorption = &[3]float32{6.5e-7, 1.881e-6, 8.5e-8}
	if got := sceneformat.LightmapSceneHash(hazier); got == h {
		t.Fatal("setting the sky's ozone absorption did not change the hash")
	}
	if got := sceneformat.LightmapSceneHash(climbed.Clone()); got != h {
		t.Fatalf("hash with an atmosphere not deterministic: %q vs %q", got, h)
	}
}

package sceneformat_test

import (
	"math"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func effectObjectAssets() sceneformat.FSAssets {
	return sceneformat.FSAssets{
		FS: fstest.MapFS{
			"fx/spark.particles.yaml": {Data: []byte("version: 1\nspace: world\nrate: 100\nlifetimeMin: 1s\nlifetimeMax: 1s\nx: 40\nframeNames:\n  - spark\n")},
			"fx/spark.effect.yaml":    {Data: []byte("version: 1\nemitters:\n  - file: fx/spark.particles.yaml\n")},
			"fx/hit.effect.yaml":      {Data: []byte("version: 1\nemitters:\n  - config:\n      space: world\n      rate: {param: rate}\n      lifetimeMin: 1s\n      lifetimeMax: 1s\n      frameNames:\n        - spark\nparams:\n  rate:\n    type: float\n    float: 30\n")},
		},
		Atlases: sceneformat.AtlasMap{
			"fx": &sprite.Atlas{
				Image:  core.ImageSource{URI: "asset:fx.png"},
				Frames: map[string]sprite.Frame{"spark": {Name: "spark", W: 4, H: 4, Width: 4, Height: 4}},
			},
		},
	}
}

func parseScene(t *testing.T, yaml string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, yaml)
	}
	return doc
}

func TestInstantiateEffectObjectMatchesBuild(t *testing.T) {
	assets := effectObjectAssets()
	const prefab = `version: 4
layers:
  - name: root
    objects:
      - id: hit
        z: 3
        particles:
          effect: fx/hit.effect.yaml
          atlas: fx
          params:
            rate: 90
`
	ref, err := sceneformat.Build(parseScene(t, prefab), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := ref.Object("hit").Effect.Emitters()[0]

	built, err := sceneformat.Build(parseScene(t, "version: 4\nvirtualWidth: 320\nvirtualHeight: 180\nlayers:\n  - name: fx\n"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SetParticleQuality(quality.Medium)
	inst, err := built.Instantiate(parseScene(t, prefab), assets, sceneformat.InstanceOptions{Layer: "fx", X: 100, Y: 60})
	if err != nil {
		t.Fatalf("Instantiate of an effect object: %v", err)
	}
	hit := built.Object(inst.Prefix + "/hit")
	if hit == nil || hit.Effect == nil {
		t.Fatalf("instanced object has no effect player: %+v", hit)
	}
	layer := built.Layer("fx")
	if !slices.Contains(layer.Effects, hit) {
		t.Fatal("instanced effect object is not registered in the layer's Effects")
	}
	got := hit.Effect.Emitters()[0]
	if got.Rate != want.Rate || got.Atlas != want.Atlas || got.Z != want.Z || got.Rate != 90 || hit.WorldZ != 3 {
		t.Fatalf("instanced emitter rate %v atlas %p z %d, want Build's rate %v atlas %p z %d", got.Rate, got.Atlas, got.Z, want.Rate, want.Atlas, want.Z)
	}
	if got.X != 100 || got.Y != 60 {
		t.Fatalf("instanced effect at (%v, %v), want (100, 60)", got.X, got.Y)
	}
	if hit.Effect.Quality() != quality.Medium {
		t.Fatalf("instanced effect quality = %v, want the scene's %v", hit.Effect.Quality(), quality.Medium)
	}

	built.Update(100 * time.Millisecond)
	if hit.Effect.TotalCount() == 0 {
		t.Fatal("BuiltScene.Update did not step the instanced effect")
	}
	var d core.Drawing
	built.Draw(&d)
	if len(d.Vertices) == 0 {
		t.Fatal("a layer holding only an effect object drew nothing")
	}

	if !built.Free(inst.Prefix) {
		t.Fatal("Free of the instance failed")
	}
	if slices.Contains(layer.Effects, hit) {
		t.Fatal("a freed effect object stays in the layer's Effects")
	}
	var after core.Drawing
	built.Draw(&after)
	if len(after.Vertices) != 0 {
		t.Fatalf("a freed effect object still draws %d vertices", len(after.Vertices))
	}
}

func TestEffectObjectsFollowModulateLikeFileEmitters(t *testing.T) {
	cases := []struct {
		name, layer, object string
		hidden              bool
	}{
		{name: "layer tint and opacity", layer: "    tint: \"#ff0000\"\n    opacity: 0.5\n"},
		{name: "object modulate and alpha", object: "        modulate: \"#00ff00\"\n        alpha: 0.5\n"},
		{name: "object alpha zero", object: "        alpha: 0\n", hidden: true},
		{name: "layer opacity zero", layer: "    opacity: 0\n", hidden: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			draw := func(particles string) (core.Drawing, *sceneformat.BuiltObject) {
				t.Helper()
				yaml := "version: 4\nvirtualWidth: 320\nvirtualHeight: 180\nlayers:\n  - name: fx\n" + tc.layer +
					"    objects:\n      - id: o\n        x: 50\n        y: 50\n" + tc.object + "        particles:\n          " + particles + "\n          atlas: fx\n"
				built, err := sceneformat.Build(parseScene(t, yaml), effectObjectAssets())
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				built.Update(100 * time.Millisecond)
				var d core.Drawing
				built.Draw(&d)
				return d, built.Object("o")
			}
			fileDraw, file := draw("file: fx/spark.particles.yaml")
			effectDraw, effect := draw("effect: fx/spark.effect.yaml")
			if file.Emitter.Count() == 0 || effect.Effect.TotalCount() == 0 {
				t.Fatal("emitters did not emit")
			}
			if tc.hidden {
				if len(fileDraw.Vertices) != 0 || len(effectDraw.Vertices) != 0 {
					t.Fatalf("hidden objects drew %d file and %d effect vertices", len(fileDraw.Vertices), len(effectDraw.Vertices))
				}
				return
			}
			if len(fileDraw.Vertices) == 0 || len(effectDraw.Vertices) == 0 {
				t.Fatalf("file emitter drew %d vertices and effect drew %d", len(fileDraw.Vertices), len(effectDraw.Vertices))
			}
			fileColor := fileDraw.Vertices[0].Color
			if fileColor == 0xffffffff {
				t.Fatal("the file emitter was not tinted")
			}
			for i, v := range effectDraw.Vertices {
				if v.Color != fileColor {
					t.Fatalf("effect vertex %d color %#x, want the file emitter's %#x", i, v.Color, fileColor)
				}
			}
		})
	}
}

func TestSceneEmitterConfigOffsetMatchesEffect(t *testing.T) {
	assets := effectObjectAssets()
	const objects = `version: 4
layers:
  - name: fx
    objects:
      - id: file
        x: 100
        y: 100
        particles:
          file: fx/spark.particles.yaml
      - id: effect
        x: 100
        y: 100
        particles:
          effect: fx/spark.effect.yaml
`
	check := func(t *testing.T, built *sceneformat.BuiltScene, prefix string, wantX, wantY float32) {
		t.Helper()
		file, effect := built.Object(prefix+"file"), built.Object(prefix+"effect")
		fe, ee := file.Emitter, effect.Effect.Emitters()[0]
		if !(math.Abs(float64(fe.X-wantX)) <= 1e-3) || !(math.Abs(float64(fe.Y-wantY)) <= 1e-3) {
			t.Fatalf("file emitter at (%v, %v), want (%v, %v)", fe.X, fe.Y, wantX, wantY)
		}
		if !(math.Abs(float64(ee.X-fe.X)) <= 1e-3) || !(math.Abs(float64(ee.Y-fe.Y)) <= 1e-3) || !(math.Abs(float64(ee.Rotation-fe.Rotation)) <= 1e-6) {
			t.Fatalf("effect emitter at (%v, %v) rot %v, file emitter at (%v, %v) rot %v", ee.X, ee.Y, ee.Rotation, fe.X, fe.Y, fe.Rotation)
		}
	}

	built, err := sceneformat.Build(parseScene(t, objects), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	check(t, built, "", 140, 100)
	for _, id := range []string{"file", "effect"} {
		bo := built.Object(id)
		bo.Doc.X, bo.Doc.Rotation = 200, math.Pi/2
		bo.Sync()
	}
	check(t, built, "", 200, 140)

	host, err := sceneformat.Build(parseScene(t, "version: 4\nlayers:\n  - name: fx\n"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	inst, err := host.Instantiate(parseScene(t, objects), assets, sceneformat.InstanceOptions{Layer: "fx"})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	check(t, host, inst.Prefix+"/", 140, 100)
}

func TestInstantiateParticlesFollowAutostart(t *testing.T) {
	assets := effectObjectAssets()
	const prefab = `version: 4
layers:
  - name: root
    objects:
      - id: file
        particles:
          file: fx/spark.particles.yaml
          atlas: fx
      - id: idle
        particles:
          effect: fx/hit.effect.yaml
          atlas: fx
          autostart: false
`
	built, err := sceneformat.Build(parseScene(t, "version: 4\nlayers:\n  - name: fx\n"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	inst, err := built.Instantiate(parseScene(t, prefab), assets, sceneformat.InstanceOptions{Layer: "fx"})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	file, idle := built.Object(inst.Prefix+"/file"), built.Object(inst.Prefix+"/idle")
	built.Update(100 * time.Millisecond)
	if file.Emitter.Count() == 0 {
		t.Fatal("an instanced emitter file that autostarts emitted nothing")
	}
	if n := idle.Effect.TotalCount(); n != 0 {
		t.Fatalf("an instanced effect with autostart: false emitted %d particles before StartParticles", n)
	}
	if !built.StartParticles(idle.ID) {
		t.Fatal("StartParticles of the instanced effect failed")
	}
	built.Update(100 * time.Millisecond)
	if idle.Effect.TotalCount() == 0 {
		t.Fatal("the instanced effect emitted nothing after StartParticles")
	}
}

func TestReloadParticlesFileMovesEmitterToNewOffsetAndKeepsIt(t *testing.T) {
	built, err := sceneformat.Build(parseScene(t, `version: 4
layers:
  - name: fx
    objects:
      - id: file
        x: 100
        y: 100
        rotation: 1.5707963
        particles:
          file: fx/spark.particles.yaml
      - id: effect
        x: 100
        y: 100
        rotation: 1.5707963
        particles:
          effect: fx/spark.effect.yaml
`), effectObjectAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cfg := built.Object("file").Emitter.Config()
	cfg.X, cfg.Y, cfg.Z = 0, 10, 3
	for _, id := range []string{"file", "effect"} {
		if !built.Object(id).ReloadParticlesFile("fx/spark.particles.yaml", cfg) {
			t.Fatalf("ReloadParticlesFile(%s) = false", id)
		}
	}
	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-3 }
	fe, ee := built.Object("file").Emitter, built.Object("effect").Effect.Emitters()[0]
	// The object turns the file's (0, 10) offset by 90 degrees to (-10, 0).
	if !near(fe.X, 90) || !near(fe.Y, 100) || fe.Z != 3 {
		t.Fatalf("reloaded file emitter at (%v, %v) z %d, want (90, 100) z 3", fe.X, fe.Y, fe.Z)
	}
	if !near(ee.X, fe.X) || !near(ee.Y, fe.Y) {
		t.Fatalf("reloaded effect emitter at (%v, %v), file emitter at (%v, %v)", ee.X, ee.Y, fe.X, fe.Y)
	}
	built.Object("file").Sync()
	if !near(fe.X, 90) || !near(fe.Y, 100) {
		t.Fatalf("file emitter after Sync at (%v, %v), want the reloaded offset (90, 100)", fe.X, fe.Y)
	}
}

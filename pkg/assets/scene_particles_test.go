package assets_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// sceneTestEmbers3DYAML is a 3D emitter file using keys the 2D emitter schema refuses (simulation, direction, billboard, a cone shape).
const sceneTestEmbers3DYAML = `simulation: gpu
fallbackMaxParticles: 256
version: 1
direction:
  y: 1
space: world
shape:
  kind: cone
  radius: 0.18
  angle: 0.25
billboard: spherical
blend: additive
rate: 38
maxParticles: 512
lifetimeMin: 900ms
lifetimeMax: 1.8s
speedMin: 0.8
speedMax: 1.9
`

// sceneTestEffectYAML has one inline emitter, one file-backed 2D emitter and one file-backed 3D emitter.
const sceneTestEffectYAML = `version: 1
emitters:
  - config:
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
emitters3d:
  - file: fx/smoke.particles3d.yaml
`

const sceneTestSmoke3DYAML = `version: 1
direction:
  y: 1
shape:
  kind: sphere
  radius: 0.5
rate: 12
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 2s
`

const sceneTestFXYAML = `version: 4
name: fx
layers:
  - name: world
    objects:
      - id: embers
        particles3d: {file: fx/embers.particles3d.yaml}
      - id: boom
        particles: {effect: fx/explosion.effect.yaml}
`

func sceneParticleTestFiles() fstest.MapFS {
	return fstest.MapFS{
		"scenes/fx.scene.yaml":       &fstest.MapFile{Data: []byte(sceneTestFXYAML)},
		"fx/embers.particles3d.yaml": &fstest.MapFile{Data: []byte(sceneTestEmbers3DYAML)},
		"fx/explosion.effect.yaml":   &fstest.MapFile{Data: []byte(sceneTestEffectYAML)},
		"fx/sparks.particles.yaml":   &fstest.MapFile{Data: []byte(sceneTestParticlesYAML)},
		"fx/smoke.particles3d.yaml":  &fstest.MapFile{Data: []byte(sceneTestSmoke3DYAML)},
	}
}

func loadParticleScene(t *testing.T, files fstest.MapFS) (*nsgotest.App, *assets.Manager, *assets.Group) {
	t.Helper()
	var (
		mgr   *assets.Manager
		group *assets.Group
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = assets.NewManager(cx, assets.WithFS(files))
		group = mgr.Group("fx").AddScene("fx", "scenes/fx.scene.yaml", nil)
		return core.View{}
	})
	doneCh := make(chan error, 1)
	app.Post(func() { group.Load(func(err error) { doneCh <- err }) })
	app.WaitUntil(2*time.Second, func() bool { return group.Done() || group.Err() != nil })
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Load callback")
	}
	return app, mgr, group
}

func TestGroupAddSceneParticles3DFile(t *testing.T) {
	files := sceneParticleTestFiles()
	app, _, group := loadParticleScene(t, files)

	var (
		built *sceneformat.BuiltScene
		data  []byte
		ok    bool
	)
	app.Post(func() {
		built, _ = group.Scene("fx")
		data, ok = group.Bytes("fx/embers.particles3d.yaml")
	})
	app.Settle()
	if built == nil || built.Object("embers") == nil || built.Object("embers").Doc.Particles3D == nil {
		t.Fatalf("built scene lacks the particles3d object: %v", built)
	}
	// The 3D file is preloaded as raw bytes for the scene model's 3D particle loader, not decoded as a 2D emitter.
	if !ok || !bytes.Equal(data, []byte(sceneTestEmbers3DYAML)) {
		t.Fatalf("group.Bytes(embers) = (%q, %v), want the 3D file", data, ok)
	}
	cfg, err := particles.UnmarshalConfig3DYAML(data)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML(preloaded): %v", err)
	}
	if cfg.Direction.Y != 1 || cfg.Rate != 38 || cfg.Simulation != "gpu" {
		t.Fatalf("preloaded 3D config = %+v", cfg)
	}
}

func TestGroupAddSceneParticleEffectFiles(t *testing.T) {
	files := sceneParticleTestFiles()
	// Only the effect object, so nothing but the effect and the emitter files it names has to be preloaded.
	files["scenes/fx.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
name: fx
layers:
  - name: world
    objects:
      - id: boom
        particles: {effect: fx/explosion.effect.yaml}
`)}
	app, _, group := loadParticleScene(t, files)

	var built *sceneformat.BuiltScene
	app.Post(func() { built, _ = group.Scene("fx") })
	app.Settle()
	boom := built.Object("boom")
	if boom == nil || boom.Effect == nil {
		t.Fatalf("boom effect missing: %+v", boom)
	}
	ems := boom.Effect.Emitters()
	if len(ems) != 2 || ems[0].Config().Rate != 45 || ems[1].Config().Rate != 10 {
		t.Fatalf("effect 2D emitters = %d, want inline (rate 45) and fx/sparks.particles.yaml (rate 10)", len(ems))
	}
	ems3D := boom.Effect.Emitters3D()
	if len(ems3D) != 1 || ems3D[0].Config().Rate != 12 {
		t.Fatalf("effect 3D emitters = %d, want fx/smoke.particles3d.yaml (rate 12)", len(ems3D))
	}
}

func TestReloadSceneParticleEffectAndParticles3DFiles(t *testing.T) {
	files := sceneParticleTestFiles()
	app, mgr, group := loadParticleScene(t, files)

	sceneState := func() (*sceneformat.BuiltScene, int) {
		var (
			sc  *sceneformat.BuiltScene
			rev int
		)
		app.Post(func() {
			sc, _ = group.Scene("fx")
			rev = mgr.Revision()
		})
		app.Settle()
		return sc, rev
	}
	reload := func(path string, data string) {
		t.Helper()
		files[path] = &fstest.MapFile{Data: []byte(data)}
		var (
			names []string
			err   error
		)
		app.Post(func() { names, err = mgr.Reload("asset:"+path, []byte(data)) })
		app.Settle()
		if err != nil || !slices.Equal(names, []string{"fx"}) {
			t.Fatalf("Reload(%s) = (%v, %v), want [fx], nil", path, names, err)
		}
	}
	firstRate := func(sc *sceneformat.BuiltScene) float32 { return sc.Object("boom").Effect.Emitters()[0].Config().Rate }
	sparksRate := func(sc *sceneformat.BuiltScene) float32 { return sc.Object("boom").Effect.Emitters()[1].Config().Rate }
	smokeRate := func(sc *sceneformat.BuiltScene) float32 {
		return sc.Object("boom").Effect.Emitters3D()[0].Config().Rate
	}

	sc, rev := sceneState()
	if rev != 0 || firstRate(sc) != 45 {
		t.Fatalf("initial: rev=%d inline rate=%v", rev, firstRate(sc))
	}

	// The effect file itself.
	reload("fx/explosion.effect.yaml", strings.Replace(sceneTestEffectYAML, "rate: 45", "rate: 90", 1))
	sc, rev = sceneState()
	if rev != 1 || firstRate(sc) != 90 {
		t.Fatalf("after effect reload: rev=%d inline rate=%v, want 1, 90", rev, firstRate(sc))
	}

	// A 2D emitter file the effect names.
	reload("fx/sparks.particles.yaml", strings.Replace(sceneTestParticlesYAML, "rate: 10", "rate: 20", 1))
	sc, rev = sceneState()
	if rev != 2 || sparksRate(sc) != 20 {
		t.Fatalf("after 2D emitter reload: rev=%d sparks rate=%v, want 2, 20", rev, sparksRate(sc))
	}

	// A 3D emitter file the effect names.
	reload("fx/smoke.particles3d.yaml", strings.Replace(sceneTestSmoke3DYAML, "rate: 12", "rate: 24", 1))
	sc, rev = sceneState()
	if rev != 3 || smokeRate(sc) != 24 {
		t.Fatalf("after 3D emitter reload: rev=%d smoke rate=%v, want 3, 24", rev, smokeRate(sc))
	}

	// The particles3d file an object names directly.
	embersV2 := strings.Replace(sceneTestEmbers3DYAML, "rate: 38", "rate: 76", 1)
	reload("fx/embers.particles3d.yaml", embersV2)
	var data []byte
	app.Post(func() { data, _ = group.Bytes("fx/embers.particles3d.yaml") })
	app.Settle()
	if _, rev = sceneState(); rev != 4 || string(data) != embersV2 {
		t.Fatalf("after particles3d reload: rev=%d bytes=%q", rev, data)
	}

	// An effect edit that names a new emitter file preloads it for the rebuild.
	files["fx/trail.particles.yaml"] = &fstest.MapFile{Data: []byte(strings.Replace(sceneTestParticlesYAML, "rate: 10", "rate: 7", 1))}
	reload("fx/explosion.effect.yaml", strings.Replace(sceneTestEffectYAML, "emitters3d:\n", "  - file: fx/trail.particles.yaml\nemitters3d:\n", 1))
	sc, _ = sceneState()
	if ems := sc.Object("boom").Effect.Emitters(); len(ems) != 3 || ems[2].Config().Rate != 7 {
		t.Fatalf("after adding fx/trail.particles.yaml: %d 2D emitters, want 3 with the new one at rate 7", len(ems))
	}
}

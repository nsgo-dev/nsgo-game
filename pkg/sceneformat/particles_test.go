package sceneformat_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestParticlesObjectBuildUpdateDrawAndRoundTrip(t *testing.T) {
	emitterYAML := `version: 1
space: world
shape:
  kind: point
rate: 60
maxParticles: 64
lifetimeMin: 500ms
lifetimeMax: 500ms
speedMin: 20
speedMax: 20
frameNames:
  - spark
`
	fsys := fstest.MapFS{
		"fx/fire.particles.yaml": &fstest.MapFile{Data: []byte(emitterYAML)},
	}
	atlases := sceneformat.AtlasMap{
		"fx": &sprite.Atlas{
			Image: core.ImageSource{URI: "asset:fx.png"},
			Frames: map[string]sprite.Frame{
				"spark": {Name: "spark", X: 0, Y: 0, W: 8, H: 8, Width: 8, Height: 8},
			},
		},
	}

	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Torch Room",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "torch",
						X:  100,
						Y:  50,
						Z:  5,
						Particles: &sceneformat.ParticlesRef{
							File:  "fx/fire.particles.yaml",
							Atlas: "fx",
						},
					},
				},
			},
		},
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, encoded)
	}
	again, err := sceneformat.Encode(parsed)
	if err != nil || string(again) != string(encoded) {
		t.Fatalf("round-trip changed bytes (%v):\n%s\n---\n%s", err, encoded, again)
	}

	built, err := sceneformat.Build(parsed, sceneformat.FSAssets{FS: fsys, Atlases: atlases})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	torch := built.Object("torch")
	if torch == nil || torch.Emitter == nil {
		t.Fatalf("built torch object has nil Emitter: %+v", torch)
	}
	if torch.Emitter.X != 100 || torch.Emitter.Y != 50 || torch.Emitter.Z != 5 {
		t.Fatalf("emitter transform = (%v, %v, z=%d), want (100, 50, z=5)", torch.Emitter.X, torch.Emitter.Y, torch.Emitter.Z)
	}

	// Stepping BuiltScene advances the placed emitter and spawns particles.
	built.Update(100 * time.Millisecond)
	if torch.Emitter.Count() == 0 {
		t.Fatal("expected BuiltScene.Update to emit particles on placed emitter")
	}

	// Drawing BuiltScene draws into a core.Drawing cleanly.
	var d core.Drawing
	built.Draw(&d)
	if len(d.Ops) == 0 {
		t.Fatal("expected BuiltScene.Draw to emit draw ops for placed particle emitter")
	}

	// Sync updates emitter position when the object moves.
	torch.Doc.X = 140
	torch.Doc.Y = 75
	if !torch.Sync() {
		t.Fatal("Sync returned false")
	}
	if torch.Emitter.X != 140 || torch.Emitter.Y != 75 {
		t.Fatalf("emitter pos after Sync = (%v, %v), want (140, 75)", torch.Emitter.X, torch.Emitter.Y)
	}
}

func TestParticlesEffectObjectBuildParamsUpdateAndSync(t *testing.T) {
	effectYAML := `version: 1
emitters:
  - config:
      space: world
      rate: {param: rate}
      lifetimeMin: 500ms
      lifetimeMax: 500ms
      speedMin: 20
      speedMax: 20
    duration: 500ms
params:
  rate:
    type: float
    float: 30
`
	fsys := fstest.MapFS{
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Effect Room",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{{
			Name: "fx",
			Objects: []sceneformat.ObjectDoc{{
				ID: "blast",
				X:  100,
				Y:  50,
				Z:  5,
				Particles: &sceneformat.ParticlesRef{
					Effect: "fx/explosion.effect.yaml",
					Params: map[string]any{"rate": 90},
				},
			}, {
				ID: "second",
				X:  200,
				Y:  50,
				Particles: &sceneformat.ParticlesRef{
					Effect: "fx/explosion.effect.yaml",
					Params: map[string]any{"rate": 30},
				},
			}},
		}},
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, encoded)
	}
	again, err := sceneformat.Encode(parsed)
	if err != nil || string(again) != string(encoded) {
		t.Fatalf("round-trip changed bytes (%v):\n%s\n---\n%s", err, encoded, again)
	}
	built, err := sceneformat.Build(parsed, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	blast := built.Object("blast")
	if blast == nil || blast.Effect == nil {
		t.Fatalf("built blast object has nil Effect: %+v", blast)
	}
	em := blast.Effect.Emitters()[0]
	if em.Rate != 90 {
		t.Fatalf("emitter rate = %v, want the scene param 90", em.Rate)
	}
	if second := built.Object("second"); second == nil || second.Effect == nil || second.Effect.Emitters()[0].Rate != 30 {
		t.Fatalf("second object's effect params leaked: %+v", second)
	}
	if em.X != 100 || em.Y != 50 {
		t.Fatalf("effect emitter at (%v, %v), want (100, 50)", em.X, em.Y)
	}
	built.Update(100 * time.Millisecond)
	if blast.Effect.TotalCount() == 0 {
		t.Fatal("BuiltScene.Update did not emit effect particles")
	}
	built.SetParticleQuality(quality.Low)
	blast.Doc.X = 140
	blast.Doc.Y = 75
	if !blast.Sync() {
		t.Fatal("Sync returned false")
	}
	if em.X != 140 || em.Y != 75 {
		t.Fatalf("effect emitter after Sync = (%v, %v), want (140, 75)", em.X, em.Y)
	}
}

func TestParticlesEffectValidationAndParams(t *testing.T) {
	// Both file and effect are refused.
	both := objectScene("2", "particles: {file: fx/fire.particles.yaml, effect: fx/explosion.effect.yaml}")
	if _, err := sceneformat.Parse([]byte(both)); err == nil || !strings.Contains(err.Error(), "exactly one of file and effect") {
		t.Fatalf("Parse with file and effect = %v", err)
	}
	// Params without effect are refused.
	params := objectScene("2", "particles: {file: fx/fire.particles.yaml, params: {rate: 2}}")
	if _, err := sceneformat.Parse([]byte(params)); err == nil || !strings.Contains(err.Error(), "params need effect") {
		t.Fatalf("Parse with params and file = %v", err)
	}
	// An escaping effect path is refused.
	badPath := objectScene("2", "particles: {effect: ../explosion.effect.yaml}")
	if _, err := sceneformat.Parse([]byte(badPath)); err == nil || !strings.Contains(err.Error(), "particles effect") {
		t.Fatalf("Parse bad effect path = %v", err)
	}
	// An unknown param and a wrong type are refused by Build with the effect's error.
	fsys := fstest.MapFS{
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte("version: 1\nemitters:\n  - config:\n      rate: 10\nparams:\n  rate: {type: float, float: 10}\n")},
	}
	doc, err := sceneformat.Parse([]byte(objectScene("2", "particles: {effect: fx/explosion.effect.yaml, params: {missing: 3}}")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), "unknown param") {
		t.Fatalf("Build with unknown param = %v", err)
	}
	doc2, err := sceneformat.Parse([]byte(objectScene("2", "particles: {effect: fx/explosion.effect.yaml, params: {rate: nope}}")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Build(doc2, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), "needs a number") {
		t.Fatalf("Build with a string rate = %v", err)
	}
}

func TestParticlesValidationAndErrors(t *testing.T) {
	// Version 1 refuses particles.
	v1 := objectScene("1", "particles: {file: fx/fire.particles.yaml}")
	if _, err := sceneformat.Parse([]byte(v1)); err == nil || !strings.Contains(err.Error(), "need version 2") && !strings.Contains(err.Error(), "needs version 2") {
		t.Fatalf("Parse v1 with particles = %v, want version 2 error", err)
	}

	// Escaping path is refused.
	badPath := objectScene("2", "particles: {file: ../fire.particles.yaml}")
	if _, err := sceneformat.Parse([]byte(badPath)); err == nil || !strings.Contains(err.Error(), "particles file") {
		t.Fatalf("Parse bad particles path = %v", err)
	}

	// Missing frame in named atlas fails Build.
	fsys := fstest.MapFS{
		"fx/fire.particles.yaml": &fstest.MapFile{Data: []byte("version: 1\nrate: 10\nframeNames:\n  - missing_frame\n")},
	}
	atlases := sceneformat.AtlasMap{
		"fx": &sprite.Atlas{Frames: map[string]sprite.Frame{"spark": {Name: "spark", W: 8, H: 8}}},
	}
	doc, err := sceneformat.Parse([]byte(objectScene("2", "particles: {file: fx/fire.particles.yaml, atlas: fx}")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys, Atlases: atlases}); err == nil || !strings.Contains(err.Error(), "missing_frame") {
		t.Fatalf("Build with missing frame = %v, want error naming missing_frame", err)
	}

	// Missing flipbook frame is rejected against the atlas too.
	fbFS := fstest.MapFS{
		"fx/fb.particles.yaml": {Data: []byte("version: 1\nflipbook:\n  frameNames:\n    - spark\n    - missing_fb_frame\n")},
	}
	docFB, err := sceneformat.Parse([]byte(objectScene("2", "particles: {file: fx/fb.particles.yaml, atlas: fx}")))
	if err != nil {
		t.Fatalf("Parse flipbook scene: %v", err)
	}
	if _, err := sceneformat.Build(docFB, sceneformat.FSAssets{FS: fbFS, Atlases: atlases}); err == nil || !strings.Contains(err.Error(), "missing_fb_frame") {
		t.Fatalf("Build with missing flipbook frame = %v, want error naming missing_fb_frame", err)
	}

	// Custom ParticlesResolver is supported without FileResolver.
	doc2, err := sceneformat.Parse([]byte(objectScene("2", "particles: {file: fx/custom.yaml}")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc2, customParticlesResolver{
		AtlasMap: atlases,
		cfg:      particles.Config{Rate: 30, LifetimeMin: time.Second},
	})
	if err != nil {
		t.Fatalf("Build with ParticlesResolver: %v", err)
	}
	built.Update(100 * time.Millisecond)
	if built.Object("o").Emitter.Count() == 0 {
		t.Fatal("expected ParticlesResolver emitter to spawn particles")
	}
}

type customParticlesResolver struct {
	sceneformat.AtlasMap
	cfg particles.Config
}

func (r customParticlesResolver) Particles(string) (particles.Config, error) {
	return r.cfg, nil
}

func TestParticlesEffect3DEmittersLoadPointCaches(t *testing.T) {
	const pcache = "pcache\nformat ascii 1.0\nelements 2\nproperty float position.x\nproperty float position.y\nproperty float position.z\nproperty uchar color.r\nproperty uchar color.g\nproperty uchar color.b\nend_header\n1 0 0 255 0 0\n2 0 0 0 0 255\n"
	const shape = "shape: {kind: points, pointCache: fx/embers.pcache}"
	fsys := fstest.MapFS{
		"fx/embers.pcache":           &fstest.MapFile{Data: []byte(pcache)},
		"fx/embers.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\n" + shape + "\n")},
		"fx/burst.effect.yaml":       &fstest.MapFile{Data: []byte("version: 1\nemitters3d:\n  - file: fx/embers.particles3d.yaml\n  - config:\n      " + shape + "\n")},
	}
	doc, err := sceneformat.Parse([]byte(objectScene("2", "particles: {effect: fx/burst.effect.yaml}")))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	o := built.Object("o")
	if o == nil || o.Effect == nil || len(o.Effect.Emitters3D()) != 2 {
		t.Fatalf("built object %+v has no effect with two 3D emitters", o)
	}
	for i, em := range o.Effect.Emitters3D() {
		if got := em.Shape.PointColors(); len(got) != 2 || got[0] != 0xff0000ff || got[1] != 0x0000ffff {
			t.Fatalf("3D emitter %d point colors = %v, want the cache's", i, got)
		}
	}

	delete(fsys, "fx/embers.pcache")
	if _, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys}); err == nil || !strings.Contains(err.Error(), "fx/embers.pcache") {
		t.Fatalf("Build without the cache: err = %v, want one naming fx/embers.pcache", err)
	}
}

func TestParticlesAutostartFalseStartStopRestartAndFinishedSignal(t *testing.T) {
	const effectYAML = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 40ms
      lifetimeMax: 40ms
    duration: 100ms
`
	fsys := fstest.MapFS{
		"fx/hit.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
	}
	reg := sceneformat.NewComponentRegistry()
	finishedCalls := 0
	if err := reg.Register(sceneformat.ComponentType{
		Name: "trigger",
		Events: []sceneformat.Event{
			{Name: "go"},
		},
		Handlers: []sceneformat.Handler{
			{Name: "on_done", Func: func(sceneformat.Call) { finishedCalls++ }},
		},
	}); err != nil {
		t.Fatalf("Register: %v", err)
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Particles Lifecycle",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:         "btn",
						Components: map[string]any{"trigger": map[string]any{}},
					},
					{
						ID: "hit",
						Particles: &sceneformat.ParticlesRef{
							Effect:    "fx/hit.effect.yaml",
							Autostart: sceneformat.Bool(false),
						},
					},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "btn", Event: "go", To: "hit", Handler: "start"},
			{From: "hit", Event: "finished", To: "btn", Handler: "on_done"},
		},
	}

	// Round-trip check for autostart: false.
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.ParseWith(encoded, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v\n%s", err, encoded)
	}
	again, err := sceneformat.Encode(parsed)
	if err != nil || string(again) != string(encoded) {
		t.Fatalf("round-trip mismatch (%v)", err)
	}

	built, err := sceneformat.Build(parsed, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sigs

	hit := built.Object("hit")
	if hit == nil || hit.Effect == nil {
		t.Fatal("missing built hit effect")
	}

	// With autostart: false, stepping leaves it empty.
	built.Update(100 * time.Millisecond)
	if hit.Effect.TotalCount() != 0 || hit.Effect.Playing() {
		t.Fatalf("autostart:false should stay empty: count=%d playing=%v", hit.Effect.TotalCount(), hit.Effect.Playing())
	}

	// Emitting trigger.go invokes hit's start handler.
	if err := sigs.Emit("btn", "go", nil); err != nil {
		t.Fatalf("Emit go: %v", err)
	}
	built.Update(30 * time.Millisecond)
	if hit.Effect.TotalCount() == 0 || !hit.Effect.Playing() {
		t.Fatalf("after start: count=%d playing=%v, want >0 true", hit.Effect.TotalCount(), hit.Effect.Playing())
	}

	// Step past duration + lifetime: finished signal fires once.
	for range 30 {
		built.Update(10 * time.Millisecond)
	}
	if !hit.Effect.Finished() || finishedCalls != 1 {
		t.Fatalf("after completion: Finished=%v finishedCalls=%d, want true 1", hit.Effect.Finished(), finishedCalls)
	}

	// Extra updates do not re-fire finished.
	built.Update(50 * time.Millisecond)
	if finishedCalls != 1 {
		t.Fatalf("finishedCalls = %d after extra Update, want 1", finishedCalls)
	}

	// Triggering again plays a second time and fires finished once more.
	if err := sigs.Emit("btn", "go", nil); err != nil {
		t.Fatalf("second Emit go: %v", err)
	}
	for range 30 {
		built.Update(10 * time.Millisecond)
	}
	if finishedCalls != 2 {
		t.Fatalf("finishedCalls after second play = %d, want 2", finishedCalls)
	}
}

func TestParticlesOnFinishedDestroyDisableHide(t *testing.T) {
	const effectYAML = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 30ms
      lifetimeMax: 30ms
    duration: 50ms
`
	fsys := fstest.MapFS{
		"fx/oneshot.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "OnFinished Actions",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "destroy_fx",
						Particles: &sceneformat.ParticlesRef{
							Effect:     "fx/oneshot.effect.yaml",
							OnFinished: "destroy",
						},
					},
					{
						ID: "disable_fx",
						Particles: &sceneformat.ParticlesRef{
							Effect:     "fx/oneshot.effect.yaml",
							OnFinished: "disable",
						},
					},
					{
						ID: "hide_fx",
						Particles: &sceneformat.ParticlesRef{
							Effect:     "fx/oneshot.effect.yaml",
							OnFinished: "hide",
						},
					},
				},
			},
		},
	}

	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(parsed, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	for range 20 {
		built.Update(10 * time.Millisecond)
	}

	// destroy_fx was freed and removed from the layer.
	if built.Object("destroy_fx") != nil {
		t.Fatal("destroy_fx should be removed after completion")
	}
	for _, bo := range built.Layers[0].Effects {
		if bo.ID == "destroy_fx" {
			t.Fatal("destroy_fx should be removed from BuiltLayer.Effects")
		}
	}

	// disable_fx is inactive.
	dis := built.Object("disable_fx")
	if dis == nil || dis.Active() {
		t.Fatalf("disable_fx should remain present and inactive, got %+v", dis)
	}

	// hide_fx is hidden.
	hid := built.Object("hide_fx")
	if hid == nil || hid.WorldVisible || hid.Doc.Visible == nil || *hid.Doc.Visible {
		t.Fatalf("hide_fx should be hidden after completion, got visible=%v worldVisible=%v", hid.Doc.Visible, hid.WorldVisible)
	}
}

func TestParticlesStopIdempotentAndUnstartedNoSpuriousFinished(t *testing.T) {
	const emitterYAML = `version: 1
rate: 60
lifetimeMin: 50ms
lifetimeMax: 50ms
`
	fsys := fstest.MapFS{
		"fx/sparks.particles.yaml": &fstest.MapFile{Data: []byte(emitterYAML)},
	}
	reg := sceneformat.NewComponentRegistry()
	finCount := 0
	if err := reg.Register(sceneformat.ComponentType{
		Name:     "obs",
		Handlers: []sceneformat.Handler{{Name: "done", Func: func(sceneformat.Call) { finCount++ }}},
	}); err != nil {
		t.Fatal(err)
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Stop Idempotent",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{ID: "watcher", Components: map[string]any{"obs": map[string]any{}}},
					{
						ID: "sparks",
						Particles: &sceneformat.ParticlesRef{
							File:       "fx/sparks.particles.yaml",
							Autostart:  sceneformat.Bool(false),
							OnFinished: "destroy",
						},
					},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "sparks", Event: "finished", To: "watcher", Handler: "done"},
		},
	}

	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sigs

	// Stopping an unstarted emitter must not fire finished or destroy the object.
	built.StopParticles("sparks")
	built.StopParticles("sparks")
	built.Update(20 * time.Millisecond)
	if finCount != 0 || built.Object("sparks") == nil {
		t.Fatalf("unstarted stop: finCount=%d obj=%v, want 0 non-nil", finCount, built.Object("sparks"))
	}

	// Start then stop immediately (before any particles spawn): fires finished once, and a second StopParticles does not fire again.
	built.StartParticles("sparks")
	built.StopParticles("sparks")
	built.StopParticles("sparks")
	if finCount != 1 {
		t.Fatalf("after start+double stop: finCount=%d, want 1", finCount)
	}
}

func TestParticlesReentrantRestartSkipsOnFinishedDestroy(t *testing.T) {
	const effectYAML = `version: 1
emitters:
  - config:
      rate: 100
      lifetimeMin: 30ms
      lifetimeMax: 30ms
    duration: 50ms
`
	fsys := fstest.MapFS{
		"fx/hit.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
	}
	reg := sceneformat.NewComponentRegistry()

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Reentrant Restart",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hit",
						Particles: &sceneformat.ParticlesRef{
							Effect:     "fx/hit.effect.yaml",
							OnFinished: "destroy",
						},
					},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "hit", Event: "finished", To: "hit", Handler: "restart", Once: true},
		},
	}

	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sigs, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sigs

	// First play finishes around 80ms; the once connection restarts it instead of destroying it.
	for range 12 {
		built.Update(10 * time.Millisecond)
	}
	hit := built.Object("hit")
	if hit == nil || !hit.Effect.Playing() {
		t.Fatalf("reentrant restart should keep object alive and playing, got %+v", hit)
	}

	// Second play completes with no restart connection left -> now destroyed.
	for range 20 {
		built.Update(10 * time.Millisecond)
	}
	if built.Object("hit") != nil {
		t.Fatal("object should be destroyed after second play finishes")
	}
}

func TestParticlesBareHandlerRuleValidation(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Bare Handler Rules",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "fx",
				Objects: []sceneformat.ObjectDoc{
					{ID: "src"},
					{ID: "fx1", Particles: &sceneformat.ParticlesRef{File: "fx/a.particles.yaml"}},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "src", Event: "scene.go", To: "fx1", Handler: "start", Args: map[string]any{"bogus": 1}},
		},
	}
	err := sceneformat.ValidateConnectionsWith(doc, nil, sceneformat.ConnectOptions{
		Vars: &flow.Vars{},
	})
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("expected error rejecting bogus arg on bare particles start handler, got %v", err)
	}
}

func TestParticlesEffectObjectTakesObjectAndLayerModulate(t *testing.T) {
	effectYAML := `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: point
      rate: 60
      lifetimeMin: 1s
      lifetimeMax: 1s
      speedMin: 200
      speedMax: 200
      frameNames:
        - spark
      trail:
        minDistance: 0.1
        width: 4
        colorGradient:
          - t: 0
            color: "#ff0000ff"
          - t: 1
            color: "#0000ffff"
`
	fsys := fstest.MapFS{"fx/streak.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)}}
	atlases := sceneformat.AtlasMap{"fx": &sprite.Atlas{
		Image:  core.ImageSource{URI: "asset:fx.png"},
		Frames: map[string]sprite.Frame{"spark": {Name: "spark", W: 8, H: 8, Width: 8, Height: 8}},
	}}
	for _, lit := range []bool{false, true} {
		name := "unlit"
		if lit {
			name = "z_range_lit"
		}
		t.Run(name, func(t *testing.T) {
			objects := []sceneformat.ObjectDoc{{
				ID:        "streak",
				X:         100,
				Y:         50,
				Alpha:     sceneformat.Float32(0.5),
				Particles: &sceneformat.ParticlesRef{Effect: "fx/streak.effect.yaml", Atlas: "fx"},
			}}
			doc := &sceneformat.SceneDoc{
				Version:       sceneformat.CurrentVersion,
				VirtualWidth:  320,
				VirtualHeight: 180,
			}
			if lit {
				// A light with a Z range routes the layer through the per-Z draw path.
				doc.AmbientColor = "#ffffff"
				doc.Lighting2D = &sceneformat.Lighting2DDoc{Mode: sceneformat.Lighting2DMultiply}
				objects = append(objects, sceneformat.ObjectDoc{ID: "sun", X: 100, Y: 50, Components: map[string]any{
					"light2d": map[string]any{"version": 2, "kind": "directional", "color": "#ffffff", "energy": 1.0, "castShadows": false, "rangeZMin": -10, "rangeZMax": 10},
				}})
			}
			doc.Layers = []sceneformat.LayerDoc{{Name: "fx", Opacity: sceneformat.Float32(0.5), Objects: objects}}
			built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys, Atlases: atlases})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if lit && (built.Lights2D == nil || !built.Lights2D.HasZRangeBounds()) {
				t.Fatal("lit scene has no Z-ranged light")
			}
			streak := built.Object("streak")
			if streak == nil || streak.Effect == nil {
				t.Fatalf("built streak object has nil Effect: %+v", streak)
			}
			if streak.Effect.Tint != 0xffffff80 {
				t.Fatalf("effect Tint = %#08x, want the object's alpha as 0xffffff80", uint32(streak.Effect.Tint))
			}
			for range 10 {
				built.Update(time.Second / 60)
			}
			d := core.NewDrawing(nil)
			built.Draw(d)
			verts, gradients := 0, 0
			var walk func(dr *core.Drawing)
			walk = func(dr *core.Drawing) {
				for i := range dr.Ops {
					op := &dr.Ops[i]
					switch op.Kind {
					case core.DrawVertices:
						for _, v := range dr.MeshVertices(op) {
							verts++
							if a := v.Color & 0xff; a > 0x40 {
								t.Fatalf("particle vertex alpha = %#02x, want at most 0x40 from object alpha times layer opacity", uint32(a))
							}
						}
					case core.DrawFillGradient:
						gradients++
						for _, s := range dr.OpGradient(op).Stops {
							if a := s.Color & 0xff; a > 0x40 {
								t.Fatalf("trail gradient stop alpha = %#02x, want at most 0x40", uint32(a))
							}
						}
					}
				}
				for _, img := range dr.Images {
					if img.Offscreen != nil && img.Offscreen.Drawing != nil {
						walk(img.Offscreen.Drawing)
					}
				}
			}
			walk(d)
			if verts == 0 || gradients == 0 {
				t.Fatalf("scene drew %d particle vertices and %d trail gradients, want both", verts, gradients)
			}
			if streak.Effect.Tint != 0xffffff80 {
				t.Fatalf("effect Tint after Draw = %#08x, want it restored to 0xffffff80", uint32(streak.Effect.Tint))
			}

			streak.Doc.Alpha = sceneformat.Float32(1)
			if !streak.Sync() {
				t.Fatal("Sync returned false")
			}
			if streak.Effect.Tint != 0 {
				t.Fatalf("effect Tint after Sync to full alpha = %#08x, want 0", uint32(streak.Effect.Tint))
			}
		})
	}
}

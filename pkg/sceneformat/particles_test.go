package sceneformat_test

import (
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

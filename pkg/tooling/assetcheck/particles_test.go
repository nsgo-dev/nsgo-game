package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckSceneParticles(t *testing.T) {
	atlasJSON := `{"frames":{"spark":{"frame":{"x":0,"y":0,"w":4,"h":4},"sourceSize":{"w":4,"h":4}}},"meta":{"image":"fx.png","size":{"w":4,"h":4}}}`
	imgBytes := pngBytes(t, 4, 4)

	validFS := fstest.MapFS{
		"fx.png":  &fstest.MapFile{Data: imgBytes},
		"fx.json": &fstest.MapFile{Data: []byte(atlasJSON)},
		"fx/fire.particles.yaml": &fstest.MapFile{Data: []byte(`version: 1
space: world
shape:
  kind: point
rate: 20
frameNames:
  - spark
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: torch
        particles:
          file: fx/fire.particles.yaml
          atlas: fx
`)},
	}
	rep, err := assetcheck.Check(validFS)
	if err != nil {
		t.Fatalf("Check(valid): %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected no problems for valid particles scene, got: %v", rep.Problems)
	}

	// Missing frame in atlas is reported.
	badFrameFS := fstest.MapFS{
		"fx.png":  &fstest.MapFile{Data: imgBytes},
		"fx.json": &fstest.MapFile{Data: []byte(atlasJSON)},
		"fx/fire.particles.yaml": &fstest.MapFile{Data: []byte(`version: 1
rate: 20
frameNames:
  - nonexistent
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: torch
        particles:
          file: fx/fire.particles.yaml
          atlas: fx
`)},
	}
	rep, err = assetcheck.Check(badFrameFS)
	if err != nil {
		t.Fatalf("Check(badFrame): %v", err)
	}
	if rep.OK() || !strings.Contains(rep.Problems[0].Message, "nonexistent") {
		t.Fatalf("expected problem naming nonexistent frame, got: %v", rep.Problems)
	}

	// Invalid emitter YAML is reported against the emitter file.
	badYAMLFS := fstest.MapFS{
		"fx/broken.particles.yaml": &fstest.MapFile{Data: []byte("version: 99\n")},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: torch
        particles:
          file: fx/broken.particles.yaml
`)},
	}
	rep, err = assetcheck.Check(badYAMLFS)
	if err != nil {
		t.Fatalf("Check(badYAML): %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "fx/broken.particles.yaml" {
		t.Fatalf("expected problem on fx/broken.particles.yaml, got: %v", rep.Problems)
	}
}

func TestCheckSceneParticleEffects(t *testing.T) {
	effectYAML := `version: 1
emitters:
  - config:
      space: world
      rate: {param: rate}
      frameNames:
        - spark
params:
  rate:
    type: float
    float: 20
`
	sceneYAML := `version: 2
layers:
  - name: fx
    objects:
      - id: blast
        particles:
          effect: fx/explosion.effect.yaml
          atlas: fx
          params:
            rate: 40
`
	atlasJSON := `{"frames":{"spark":{"frame":{"x":0,"y":0,"w":4,"h":4},"sourceSize":{"w":4,"h":4}}},"meta":{"image":"fx.png","size":{"w":4,"h":4}}}`
	imgBytes := pngBytes(t, 4, 4)
	validFS := fstest.MapFS{
		"fx.png":                   &fstest.MapFile{Data: imgBytes},
		"fx.json":                  &fstest.MapFile{Data: []byte(atlasJSON)},
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
		"scenes/level.scene.yaml":  &fstest.MapFile{Data: []byte(sceneYAML)},
	}
	rep, err := assetcheck.Check(validFS)
	if err != nil {
		t.Fatalf("Check(valid effect): %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected no problems for a valid effect scene, got: %v", rep.Problems)
	}

	// A binding to an undeclared param is refused by game check on the effect file.
	badBindingFS := fstest.MapFS{
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(`version: 1
emitters:
  - config:
      rate: {param: missing}
params:
  rate:
    type: float
    float: 20
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(sceneYAML)},
	}
	rep, err = assetcheck.Check(badBindingFS)
	if err != nil {
		t.Fatalf("Check(bad binding): %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "fx/explosion.effect.yaml" || !strings.Contains(rep.Problems[0].Message, "unknown param") {
		t.Fatalf("expected an unknown param problem on the effect file, got: %v", rep.Problems)
	}

	// A scene param naming no declared param is reported against the scene.
	badParamFS := fstest.MapFS{
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(effectYAML)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: blast
        particles:
          effect: fx/explosion.effect.yaml
          params:
            missing: 3
`)},
	}
	rep, err = assetcheck.Check(badParamFS)
	if err != nil {
		t.Fatalf("Check(bad param): %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "scenes/level.scene.yaml" || !strings.Contains(rep.Problems[0].Message, "unknown param") {
		t.Fatalf("expected an unknown param problem on the scene, got: %v", rep.Problems)
	}

	// A file-backed emitter the effect names must exist.
	missingEmitterFS := fstest.MapFS{
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte("version: 1\nemitters:\n  - file: fx/sparks.particles.yaml\n")},
		"scenes/level.scene.yaml":  &fstest.MapFile{Data: []byte(sceneYAML)},
	}
	rep, err = assetcheck.Check(missingEmitterFS)
	if err != nil {
		t.Fatalf("Check(missing emitter): %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "fx/explosion.effect.yaml" || !strings.Contains(rep.Problems[0].Message, "sparks") {
		t.Fatalf("expected a missing emitter problem on the effect file, got: %v", rep.Problems)
	}

	// A file-backed 2D or 3D emitter with broken YAML is reported even when the scene sets no atlas.
	brokenBackedFS := fstest.MapFS{
		"fx/broken2d.particles.yaml": &fstest.MapFile{Data: []byte("version: 99\n")},
		"fx/broken3d.particles.yaml": &fstest.MapFile{Data: []byte("version: 99\n")},
		"fx/explosion.effect.yaml": &fstest.MapFile{Data: []byte(`version: 1
emitters:
  - file: fx/broken2d.particles.yaml
emitters3d:
  - file: fx/broken3d.particles.yaml
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: fx
    objects:
      - id: blast
        particles:
          effect: fx/explosion.effect.yaml
`)},
	}
	rep, err = assetcheck.Check(brokenBackedFS)
	if err != nil {
		t.Fatalf("Check(broken backed): %v", err)
	}
	var saw2D, saw3D bool
	for _, pr := range rep.Problems {
		if pr.File == "fx/broken2d.particles.yaml" {
			saw2D = true
		}
		if pr.File == "fx/broken3d.particles.yaml" {
			saw3D = true
		}
	}
	if !saw2D || !saw3D {
		t.Fatalf("expected problems on both broken2d and broken3d files, got: %v", rep.Problems)
	}
}

func TestCheckSceneParticles3D(t *testing.T) {
	valid3D := `version: 1
direction: {y: 1}
space: world
shape: {kind: cone, radius: 0.3, angle: 0.4}
blend: additive
rate: 120
maxParticles: 512
seed: 7
`
	validFS := fstest.MapFS{
		"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(valid3D)},
		"scenes/campfire.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d:
          file: fx/sparks.particles3d.yaml
          autostart: true
`)},
	}
	rep, err := assetcheck.Check(validFS)
	if err != nil {
		t.Fatalf("Check(valid3D): %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected no problems for valid particles3d scene, got: %v", rep.Problems)
	}

	// Missing particles3d file reports at the scene field.
	missingFS := fstest.MapFS{
		"scenes/campfire.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d:
          file: fx/missing.particles3d.yaml
`)},
	}
	rep, err = assetcheck.Check(missingFS)
	if err != nil {
		t.Fatalf("Check(missing3D): %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "scenes/campfire.scene.yaml" || rep.Problems[0].Line != 7 {
		t.Fatalf("expected missing file problem at scenes/campfire.scene.yaml:7, got: %v", rep.Problems)
	}

	// Invalid referenced *.particles3d.yaml reports at the scene field.
	invalidFS := fstest.MapFS{
		"fx/broken.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nunknownField: 123\n")},
		"scenes/campfire.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d:
          file: fx/broken.particles3d.yaml
          autostart: true
`)},
	}
	rep, err = assetcheck.Check(invalidFS)
	if err != nil {
		t.Fatalf("Check(invalid3D): %v", err)
	}
	if rep.OK() {
		t.Fatal("expected problem for invalid particles3d file")
	}
	pr := rep.Problems[0]
	if pr.File != "scenes/campfire.scene.yaml" || pr.Line != 7 || pr.Object != "sparks" || !strings.Contains(pr.Message, "fx/broken.particles3d.yaml") {
		t.Fatalf("got problem %+v, want scenes/campfire.scene.yaml:7 object sparks naming fx/broken.particles3d.yaml", pr)
	}

	// Override setting an invalid *.particles3d.yaml reports at the override scene field.
	overrideInvalidFS := fstest.MapFS{
		"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(valid3D)},
		"fx/bad.particles3d.yaml":    &fstest.MapFile{Data: []byte("version: 99\n")},
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sparks
        particles3d: {file: fx/sparks.particles3d.yaml}
`)},
		"scenes/child.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
inherits: scenes/base.scene.yaml
overrides:
  sparks:
    particles3d:
      file: fx/bad.particles3d.yaml
`)},
	}
	rep, err = assetcheck.Check(overrideInvalidFS)
	if err != nil {
		t.Fatalf("Check(overrideInvalid3D): %v", err)
	}
	if rep.OK() {
		t.Fatal("expected problem for invalid override particles3d file")
	}
	pr = rep.Problems[0]
	if pr.File != "scenes/child.scene.yaml" || pr.Line != 6 || pr.Object != "sparks" {
		t.Fatalf("got override problem %+v, want scenes/child.scene.yaml:6 object sparks", pr)
	}
}

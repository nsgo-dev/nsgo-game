package assetcheck_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckSoundConcurrencyGroups(t *testing.T) {
	const baseGame = `version: 2
name: SoundCheck
id: dev.nsgo.soundcheck
appVersion: 0.1.0
window: {width: 640, height: 360}
audio:
  concurrency:
    - name: impacts
      max: 4
      resolve: quietest
`
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte(baseGame)},
		"sounds/hit.sound.yaml": {Data: []byte(`type: sound
version: 1
bus: sfx
concurrency: impacts
priority: 10
`)},
		"sounds/bad.sound.yaml": {Data: []byte(`type: sound
version: 1
bus: sfx
concurrency: explosions
priority: 5
`)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if report.Sounds != 2 {
		t.Fatalf("report.Sounds = %d, want 2", report.Sounds)
	}
	got := make([]string, len(report.Problems))
	for i, p := range report.Problems {
		got[i] = p.String()
	}
	want := []string{
		`sounds/bad.sound.yaml:4: sound concurrency group "explosions" is not declared in game.yaml audio.concurrency`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems = %v, want %v", got, want)
	}
}

func TestCheckSceneSoundEmitterPathsAndResources(t *testing.T) {
	validFS := fstest.MapFS{
		"audio/water.wav": {Data: []byte("RIFF")},
		"sounds/waterfall.sound.yaml": {Data: []byte(`type: sound
version: 1
bus: ambient
doppler: true
variants:
  - source: audio/water.wav
spatial:
  near: 10
  far: 300
  farCutoffHz: 800
`)},
		"scenes/level.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: wf_comp
        components:
          sound:
            sound: sounds/waterfall.sound.yaml
            autoplay: true
            loop: true
            far: 300
      - id: wf_doc
        sound:
          sound: sounds/waterfall.sound.yaml
          autoplay: true
          loop: true
          far: 300
`)},
	}
	rep, err := assetcheck.Check(validFS)
	if err != nil {
		t.Fatalf("Check valid: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected 0 problems for valid sound scene, got: %v", rep.Problems)
	}

	// Missing sound path in components.sound and sound: reports exact file & line.
	missingFS := fstest.MapFS{
		"scenes/level.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: wf_comp
        components:
          sound:
            sound: sounds/missing_comp.sound.yaml
            autoplay: true
      - id: wf_doc
        sound:
          sound: sounds/missing_doc.sound.yaml
`)},
	}
	rep, err = assetcheck.Check(missingFS)
	if err != nil {
		t.Fatalf("Check missing: %v", err)
	}
	if len(rep.Problems) != 2 {
		t.Fatalf("expected 2 problems, got %d: %v", len(rep.Problems), rep.Problems)
	}
	if rep.Problems[0].File != "scenes/level.scene.yaml" || rep.Problems[0].Line != 8 {
		t.Fatalf("problem[0] = %s (line %d), want scenes/level.scene.yaml line 8", rep.Problems[0], rep.Problems[0].Line)
	}
	if rep.Problems[1].File != "scenes/level.scene.yaml" || rep.Problems[1].Line != 12 {
		t.Fatalf("problem[1] = %s (line %d), want scenes/level.scene.yaml line 12", rep.Problems[1], rep.Problems[1].Line)
	}

	// Invalid .sound.yaml resource referenced by scene reports parse/validation error on the .sound.yaml file.
	brokenFS := fstest.MapFS{
		"sounds/broken.sound.yaml": {Data: []byte(`type: sound
version: 1
variants:
  - source: audio/water.wav
spatial:
  near: 10
  far: 100
  farCutoffHz: -5
`)},
		"scenes/level.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: wf
        components:
          sound:
            sound: sounds/broken.sound.yaml
`)},
	}
	rep, err = assetcheck.Check(brokenFS)
	if err != nil {
		t.Fatalf("Check broken: %v", err)
	}
	if rep.OK() || rep.Problems[0].File != "sounds/broken.sound.yaml" {
		t.Fatalf("expected problem on sounds/broken.sound.yaml, got: %v", rep.Problems)
	}

	// Null components.sound value is caught and reported.
	nullCompFS := fstest.MapFS{
		"scenes/level.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: wf
        components:
          sound: null
`)},
	}
	rep, err = assetcheck.Check(nullCompFS)
	if err != nil {
		t.Fatalf("Check null comp: %v", err)
	}
	if rep.OK() {
		t.Fatal("expected problem for null components.sound, got 0 problems")
	}
}

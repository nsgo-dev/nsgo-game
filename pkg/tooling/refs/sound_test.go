package refs_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestPlanMoveRewritesSceneSoundEmitterPaths(t *testing.T) {
	fsys := fstest.MapFS{
		"sounds/waterfall.sound.yaml": {Data: []byte("type: sound\nversion: 1\nvariants:\n  - source: audio/water.wav\n")},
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
`)},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	matched := 0
	for _, r := range proj.Refs {
		if r.File == "scenes/level.scene.yaml" && r.Field == refs.FieldSound && r.Target == "sounds/waterfall.sound.yaml" {
			matched++
		}
	}
	if matched != 2 {
		t.Fatalf("matched sound refs = %d (all refs=%+v), want 2", matched, proj.Refs)
	}

	plan, err := refs.PlanMove(fsys, "sounds/waterfall.sound.yaml", "audio/ambience/waterfall.sound.yaml")
	if err != nil {
		t.Fatalf("PlanMove: %v", err)
	}
	var sceneData string
	for _, w := range plan.Writes {
		if w.Path == "scenes/level.scene.yaml" {
			sceneData = string(w.Data)
		}
	}
	if sceneData == "" {
		t.Fatalf("expected rewrite for scenes/level.scene.yaml; writes = %+v", plan.Writes)
	}
	if strings.Contains(sceneData, "sounds/waterfall.sound.yaml") {
		t.Fatalf("old sound path still present after PlanMove:\n%s", sceneData)
	}
	if strings.Count(sceneData, "audio/ambience/waterfall.sound.yaml") != 2 {
		t.Fatalf("expected 2 rewritten sound paths, got:\n%s", sceneData)
	}
}

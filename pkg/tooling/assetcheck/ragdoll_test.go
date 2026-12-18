package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const ragdollCheckGameYAML = `version: 2
name: RagdollCheck
id: dev.nsgo.test.ragdollcheck
appVersion: 0.1.0
window:
  width: 640
  height: 360
physics:
  layers:
    - name: world
      bit: 0
    - name: ragdoll
      bit: 1
`

const ragdollCheckValidScene = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        components:
          body3d: { kind: static }
          collider3d: { shape: box, layer: world }
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            swingLimit: 0.8
            twistLimit: 0.4
            layer: ragdoll
            mask: [world]
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
                components:
                  ragdollBone3d:
                    radius: 0.12
              - id: sword
                x: 0.3
                scaleX: 0.05
                scaleY: 1.0
                scaleZ: 0.05
                mesh: box
                components:
                  ragdollBone3d:
                    exclude: true
`

const ragdollCheckValidCutscene = `version: 2
kind: timeline
scene: scenes/fall.scene.yaml
length: 4s
tracks:
  - id: collapse
    kind: ragdoll
    target: hips
    clips:
      - start: 1s
        duration: 3s
        easeIn: 150ms
        velocity: [0, 0, -1.5]
        hold: true
`

func TestCheckRagdollSceneAndCutsceneValid(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml":                    {Data: []byte(ragdollCheckGameYAML)},
		"scenes/fall.scene.yaml":       {Data: []byte(ragdollCheckValidScene)},
		"cutscenes/fall.cutscene.yaml": {Data: []byte(ragdollCheckValidCutscene)},
	}
	for _, tc := range []struct {
		name string
		opts assetcheck.Options
	}{
		{name: "without registry", opts: assetcheck.Options{}},
		{name: "with physics registry", opts: assetcheck.Options{Components: sceneformat.PhysicsComponentRegistry()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := assetcheck.CheckWith(fsys, tc.opts)
			if err != nil {
				t.Fatalf("CheckWith: %v", err)
			}
			if len(rep.Problems) != 0 {
				t.Fatalf("unexpected problems: %v", rep.Problems)
			}
		})
	}
}

func TestCheckRagdollReportsLayerScaleAndOrphanBoneWithFileLineCol(t *testing.T) {
	t.Run("unknown layer name", func(t *testing.T) {
		badScene := strings.Replace(ragdollCheckValidScene, "layer: ragdoll", "layer: missing_layer", 1)
		fsys := fstest.MapFS{
			"game.yaml":              {Data: []byte(ragdollCheckGameYAML)},
			"scenes/fall.scene.yaml": {Data: []byte(badScene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("problems = %v, want 1", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "scenes/fall.scene.yaml" || p.Line <= 0 || p.Column <= 0 {
			t.Fatalf("problem location = %q (line=%d col=%d), want file:line:col", p.Location(), p.Line, p.Column)
		}
		if !strings.Contains(p.Message, `unknown physics layer "missing_layer"`) {
			t.Fatalf("message = %q", p.Message)
		}
	})

	t.Run("non-uniform bone scale", func(t *testing.T) {
		badScene := strings.Replace(ragdollCheckValidScene, "- id: spine\n            y: 0.35", "- id: spine\n            y: 0.35\n            scaleX: 2.0", 1)
		fsys := fstest.MapFS{
			"game.yaml":              {Data: []byte(ragdollCheckGameYAML)},
			"scenes/fall.scene.yaml": {Data: []byte(badScene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("problems = %v, want 1", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "scenes/fall.scene.yaml" || p.Line <= 0 || p.Column <= 0 {
			t.Fatalf("problem location = %q (line=%d col=%d), want file:line:col", p.Location(), p.Line, p.Column)
		}
		if !strings.Contains(p.Message, "non-uniform scale") {
			t.Fatalf("message = %q", p.Message)
		}
	})

	t.Run("ragdollBone3d outside ragdoll hierarchy", func(t *testing.T) {
		badScene := `version: 4
layers:
  - name: world
    objects:
      - id: orphan
        mesh: capsule
        components:
          ragdollBone3d:
            radius: 0.1
`
		fsys := fstest.MapFS{
			"game.yaml":                {Data: []byte(ragdollCheckGameYAML)},
			"scenes/orphan.scene.yaml": {Data: []byte(badScene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("problems = %v, want 1", rep.Problems)
		}
		p := rep.Problems[0]
		if p.File != "scenes/orphan.scene.yaml" || p.Line != 8 || p.Column <= 0 {
			t.Fatalf("problem location = %q (line=%d col=%d), want scenes/orphan.scene.yaml:8:>0", p.Location(), p.Line, p.Column)
		}
		if !strings.Contains(p.Message, "ragdollBone3d must be inside a ragdoll3d hierarchy") {
			t.Fatalf("message = %q", p.Message)
		}
	})

	t.Run("cutscene missing or non-ragdoll target", func(t *testing.T) {
		badCutMissing := strings.Replace(ragdollCheckValidCutscene, "target: hips", "target: nope", 1)
		fsys := fstest.MapFS{
			"game.yaml":                    {Data: []byte(ragdollCheckGameYAML)},
			"scenes/fall.scene.yaml":       {Data: []byte(ragdollCheckValidScene)},
			"cutscenes/fall.cutscene.yaml": {Data: []byte(badCutMissing)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Message, `has no object "nope"`) {
			t.Fatalf("problems = %v, want missing target nope", rep.Problems)
		}

		badCutNonRag := strings.Replace(ragdollCheckValidCutscene, "target: hips", "target: floor", 1)
		fsys["cutscenes/fall.cutscene.yaml"] = &fstest.MapFile{Data: []byte(badCutNonRag)}
		rep, err = assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Message, `has no ragdoll3d component`) {
			t.Fatalf("problems = %v, want non-ragdoll target floor", rep.Problems)
		}
	})
}

package assetcheck_test

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func typedCheckRegistry() *sceneformat.ComponentRegistry {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve"},
			{Name: "icon", Kind: sceneformat.FieldResource, ResourceKind: "image"},
			{Name: "spawnScene", Kind: sceneformat.FieldScene},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})
	return reg
}

func tinyPNGBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

const validCurveYAML = `type: curve
version: 1
keys:
  - time: 0
    value: 0
  - time: 1
    value: 1
`

const validMaterialYAML = `type: material
version: 1
`

const validEnemySceneYAML = `version: 1
name: Enemy
layers:
  - name: actors
    objects:
      - id: slime
`

func TestCheckTypedComponentFieldsClean(t *testing.T) {
	reg := typedCheckRegistry()
	fsys := fstest.MapFS{
		"curves/door.curve.yaml":  &fstest.MapFile{Data: []byte(validCurveYAML)},
		"art/door.png":            &fstest.MapFile{Data: tinyPNGBytes(t)},
		"scenes/enemy.scene.yaml": &fstest.MapFile{Data: []byte(validEnemySceneYAML)},
		"scenes/kit.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            target: switch_1
            openCurve: curves/door.curve.yaml
            icon: art/door.png
            spawnScene: scenes/enemy.scene.yaml
            tint: "#ffcc00aa"
      - id: switch_1
        components:
          switch: {}
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: main_switch
        components:
          switch: {}
      - id: gate
        scene: scenes/kit.scene.yaml
        overrides:
          door:
            components:
              door:
                target: main_switch
                openCurve: curves/door.curve.yaml
                icon: art/door.png
                spawnScene: scenes/enemy.scene.yaml
                tint: "#00ff88"
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected clean report, got problems:\n%v", rep.Problems)
	}
}

func TestCheckTypedComponentFieldsReportsFileLineAndField(t *testing.T) {
	reg := typedCheckRegistry()
	fsys := fstest.MapFS{
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(validMaterialYAML)},
		"curves/door.curve.yaml":        &fstest.MapFile{Data: []byte(validCurveYAML)},
		"scenes/bad_target.scene.yaml":  &fstest.MapFile{Data: []byte("version: 999\n")},
		"scenes/room.scene.yaml": &fstest.MapFile{Data: []byte(`version: 1
layers:
  - name: actors
    objects:
      - id: door_missing_obj
        components:
          door:
            target: nonexistent_switch
      - id: door_missing_file
        components:
          door:
            openCurve: curves/missing.curve.yaml
            spawnScene: scenes/missing.scene.yaml
      - id: door_wrong_kind
        components:
          door:
            openCurve: materials/stone.material.yaml
            icon: curves/door.curve.yaml
            spawnScene: scenes/bad_target.scene.yaml
      - id: door_bad_color
        components:
          door:
            tint: "not-hex"
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}

	wantProblems := []struct {
		file     string
		line     int
		object   string
		contains string
	}{
		{"scenes/room.scene.yaml", 8, "door_missing_obj", `unknown object "nonexistent_switch"`},
		{"scenes/room.scene.yaml", 12, "door_missing_file", `curves/missing.curve.yaml`},
		{"scenes/room.scene.yaml", 13, "door_missing_file", `scenes/missing.scene.yaml`},
		{"scenes/room.scene.yaml", 17, "door_wrong_kind", `is a material, want curve`},
		{"scenes/room.scene.yaml", 18, "door_wrong_kind", `is not an image`},
		{"scenes/room.scene.yaml", 19, "door_wrong_kind", `does not parse as a scene`},
		{"scenes/room.scene.yaml", 23, "door_bad_color", `invalid color`},
	}

	roomProblems := 0
	for _, p := range rep.Problems {
		if p.File == "scenes/room.scene.yaml" {
			roomProblems++
		}
	}
	if roomProblems != len(wantProblems) {
		t.Fatalf("got %d problems in scenes/room.scene.yaml, want %d (no duplicates):\n%v", roomProblems, len(wantProblems), rep.Problems)
	}
	for _, want := range wantProblems {
		found := false
		for _, p := range rep.Problems {
			if p.File == want.file && p.Line == want.line && p.Object == want.object && strings.Contains(p.Message, want.contains) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected problem (%s:%d obj=%q containing %q); got:\n%v", want.file, want.line, want.object, want.contains, rep.Problems)
		}
	}
}

func TestCheckTypedComponentFieldsInInheritedOverride(t *testing.T) {
	reg := typedCheckRegistry()
	fsys := fstest.MapFS{
		"curves/door.curve.yaml":        &fstest.MapFile{Data: []byte(validCurveYAML)},
		"materials/stone.material.yaml": &fstest.MapFile{Data: []byte(validMaterialYAML)},
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            target: switch_1
      - id: switch_1
        components:
          switch: {}
`)},
		"scenes/derived.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
inherits: scenes/base.scene.yaml
overrides:
  door:
    components:
      door:
        target: missing_in_derived
        openCurve: materials/stone.material.yaml
        tint: "nope"
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	wantLines := []struct {
		line     int
		contains string
	}{
		{7, `unknown object "missing_in_derived"`},
		{8, `is a material, want curve`},
		{9, `invalid color`},
	}
	if len(rep.Problems) != len(wantLines) {
		t.Fatalf("got %d problems, want %d (no duplicates):\n%v", len(rep.Problems), len(wantLines), rep.Problems)
	}
	for _, w := range wantLines {
		found := false
		for _, p := range rep.Problems {
			if p.File == "scenes/derived.scene.yaml" && p.Line == w.line && strings.Contains(p.Message, w.contains) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing problem at derived.scene.yaml:%d containing %q; got:\n%v", w.line, w.contains, rep.Problems)
		}
	}
}

func TestCheckTypedComponentSkeletonAndEffectResources(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "visual",
		Fields: []sceneformat.Field{
			{Name: "rig", Kind: sceneformat.FieldResource, ResourceKind: "skeleton"},
			{Name: "fx", Kind: sceneformat.FieldResource, ResourceKind: "effect"},
		},
	})

	validSkel := `version: 1
bones:
  - name: root
`
	validEffect := `version: 1
emitters:
  - file: fx/sparks.particles.yaml
`
	validParticles := `version: 1
maxParticles: 16
`
	fsys := fstest.MapFS{
		"rigs/hero.skel.yaml":      &fstest.MapFile{Data: []byte(validSkel)},
		"fx/boom.effect.yaml":      &fstest.MapFile{Data: []byte(validEffect)},
		"fx/sparks.particles.yaml": &fstest.MapFile{Data: []byte(validParticles)},
		"curves/door.curve.yaml":   &fstest.MapFile{Data: []byte(validCurveYAML)},
		"scenes/ok.scene.yaml": &fstest.MapFile{Data: []byte(`version: 1
layers:
  - name: actors
    objects:
      - id: hero
        components:
          visual:
            rig: rigs/hero.skel.yaml
            fx: fx/boom.effect.yaml
`)},
		"scenes/bad.scene.yaml": &fstest.MapFile{Data: []byte(`version: 1
layers:
  - name: actors
    objects:
      - id: broken
        components:
          visual:
            rig: curves/door.curve.yaml
            fx: curves/door.curve.yaml
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	for _, p := range rep.Problems {
		if p.File == "scenes/ok.scene.yaml" {
			t.Errorf("unexpected problem in ok.scene.yaml: %v", p)
		}
	}
	wantBad := []struct {
		line     int
		contains string
	}{
		{8, "does not parse as skeleton"},
		{9, "does not parse as effect"},
	}
	for _, w := range wantBad {
		found := false
		for _, p := range rep.Problems {
			if p.File == "scenes/bad.scene.yaml" && p.Line == w.line && p.Object == "broken" && strings.Contains(p.Message, w.contains) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected problem at bad.scene.yaml:%d containing %q; got:\n%v", w.line, w.contains, rep.Problems)
		}
	}
}

func TestCheckInstancedSceneWithFieldObjectAndConnectionsClean(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
		},
		Handlers: []sceneformat.Handler{{Name: "open"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "switch",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})

	fsys := fstest.MapFS{
		"scenes/kit.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            target: switch_1
      - id: switch_1
        components:
          switch: {}
`)},
		"scenes/level.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: gate
        scene: scenes/kit.scene.yaml
connections:
  - from: gate/switch_1
    event: pressed
    to: gate/door
    handler: open
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	if !rep.OK() {
		t.Fatalf("expected clean report for instanced scene with FieldObject and connections, got:\n%v", rep.Problems)
	}
}

func TestCheckOverrideWithTypedAndNonTypedErrorsReportsEachOnce(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
			{Name: "weight", Kind: sceneformat.FieldInt, Min: sceneformat.Float64(0)},
		},
	})

	fsys := fstest.MapFS{
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            tint: "#ffcc00"
            weight: 10
`)},
		"scenes/derived.scene.yaml": &fstest.MapFile{Data: []byte(`version: 2
inherits: scenes/base.scene.yaml
overrides:
  door:
    components:
      door:
        tint: "nope"
        weight: -5
`)},
	}

	rep, err := assetcheck.CheckWith(fsys, assetcheck.Options{Components: reg})
	if err != nil {
		t.Fatalf("CheckWith: %v", err)
	}
	want := []struct {
		line     int
		contains string
	}{
		{7, "invalid color"},
		{8, "below the minimum"},
	}
	if len(rep.Problems) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%v", len(rep.Problems), len(want), rep.Problems)
	}
	for _, w := range want {
		found := false
		for _, p := range rep.Problems {
			if p.File == "scenes/derived.scene.yaml" && p.Line == w.line && strings.Contains(p.Message, w.contains) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing problem at line %d containing %q; got:\n%v", w.line, w.contains, rep.Problems)
		}
	}
}

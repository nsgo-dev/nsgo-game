package sceneformat_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestSceneParametersRoundTripAndTypeValidation(t *testing.T) {
	raw := []byte("# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json\nversion: 4\nparameters:\n  - name: speed\n    type: float\n    default: 3.5\n    description: Move speed\n    bind:\n      - object: body\n        component: mover\n        field: speed\nlayers:\n  - name: main\n    objects:\n      - id: body\n        components:\n          mover:\n            speed: 3.5\n")
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("round trip changed scene:\n%s\nwant:\n%s", encoded, raw)
	}
}

func TestSceneParametersRoundTripAllTypesAndInstances(t *testing.T) {
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
parameters:
  - name: speed
    type: float
    default: 2.0
    description: Movement speed
    bind:
      - object: body
        component: mover
        field: speed
  - name: lives
    type: int
    default: 3
    bind:
      - object: body
        property: lives
        field: lives
  - name: flipped
    type: bool
    default: true
    bind:
      - object: body
        field: flipX
  - name: title
    type: string
    default: Scout
    bind:
      - object: body
        field: name
  - name: glow
    type: color
    default: '#ff8800'
    bind:
      - object: lamp
        field: light.color
  - name: start
    type: vec2
    default:
      - 1.0
      - 2.5
    bind:
      - object: body
        field: position
  - name: scale
    type: vec3
    default:
      - 1.0
      - 2.0
      - 3.0
    bind:
      - object: body
        field: scale
  - name: meshFile
    type: asset
    default: models/bot.glb
    bind:
      - object: body
        field: model
layers:
  - name: main
    objects:
      - id: body
        name: Scout
        model: models/bot.glb
        flipX: true
        components:
          mover:
            speed: 2
        properties:
          lives: 3
      - id: lamp
        light:
          kind: point
          color: '#ff8800'
          range: 5
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, raw) {
		t.Fatalf("round trip changed scene:\n%s\nwant:\n%s", encoded, raw)
	}

	// Instance and inheriting scene round-trip byte-identically too.
	instRaw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
inherits: scenes/enemy.scene.yaml
parameterValues:
  speed: 6.0
layers:
  - name: main
    objects:
      - id: e1
        parameters:
          lives: 5
          speed: 8.0
        scene: scenes/enemy.scene.yaml
`)
	instDoc, err := sceneformat.Parse(instRaw)
	if err != nil {
		t.Fatal(err)
	}
	instEnc, err := sceneformat.Encode(instDoc)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(instEnc, instRaw) {
		t.Fatalf("instance round trip changed scene:\n%s\nwant:\n%s", instEnc, instRaw)
	}
}

func TestSceneParametersResolvePerInstanceAndDefault(t *testing.T) {
	enemyYAML := `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    description: Move speed
    bind:
      - object: body
        component: mover
        field: speed
  - name: tint
    type: color
    default: "#ff0000"
    bind:
      - object: lamp
        field: light.color
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
      - id: lamp
        light:
          kind: point
          color: "#ff0000"
          range: 4
`
	levelYAML := `version: 4
layers:
  - name: main
    objects:
      - id: fast
        scene: scenes/enemy.scene.yaml
        parameters:
          speed: 9.5
          tint: "#00ff00"
      - id: slow
        scene: scenes/enemy.scene.yaml
        parameters:
          speed: 1.25
      - id: normal
        scene: scenes/enemy.scene.yaml
`
	levelDoc, err := sceneformat.ParseWith([]byte(levelYAML), sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := sceneformat.Resolve(levelDoc, newMemScenes(map[string]string{
		"scenes/enemy.scene.yaml": enemyYAML,
	}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}

	byID := map[string]*sceneformat.ObjectDoc{}
	for li := range resolved.Layers {
		sceneformat.WalkObjects(resolved.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	checkSpeed := func(id string, want float64) {
		t.Helper()
		o := byID[id]
		if o == nil {
			t.Fatalf("missing resolved object %q", id)
		}
		mover, _ := o.Components["mover"].(map[string]any)
		if got, ok := mover["speed"].(float64); !ok || got != want {
			t.Errorf("%s.mover.speed = %#v, want %v", id, mover["speed"], want)
		}
	}
	checkSpeed("fast/body", 9.5)
	checkSpeed("slow/body", 1.25)
	checkSpeed("normal/body", 3.5)

	if got := byID["fast/lamp"].Light.Color; got != "#00ff00" {
		t.Errorf("fast/lamp.light.color = %q, want #00ff00", got)
	}
	if got := byID["slow/lamp"].Light.Color; got != "#ff0000" {
		t.Errorf("slow/lamp.light.color = %q, want #ff0000", got)
	}
	if got := byID["normal/lamp"].Light.Color; got != "#ff0000" {
		t.Errorf("normal/lamp.light.color = %q, want #ff0000", got)
	}
}

func TestSceneParametersExplicitOverrideWins(t *testing.T) {
	enemyYAML := `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`
	levelYAML := `version: 4
layers:
  - name: main
    objects:
      - id: boss
        scene: scenes/enemy.scene.yaml
        parameters:
          speed: 7.0
        overrides:
          body:
            components:
              mover:
                speed: 12.5
`
	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := sceneformat.Resolve(doc, newMemScenes(map[string]string{
		"scenes/enemy.scene.yaml": enemyYAML,
	}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var body *sceneformat.ObjectDoc
	sceneformat.WalkObjects(resolved.Layers[0].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
		if o.ID == "boss/body" {
			body = o
			return false
		}
		return true
	})
	if body == nil {
		t.Fatal("missing boss/body")
	}
	mover, _ := body.Components["mover"].(map[string]any)
	if got := mover["speed"]; got != 12.5 {
		t.Fatalf("boss/body mover.speed = %#v, want 12.5 (explicit override wins)", got)
	}

	// Same rule for inheriting scene: SceneDoc.Overrides wins over SceneDoc.ParameterValues.
	inheritYAML := `version: 4
inherits: scenes/enemy.scene.yaml
parameterValues:
  speed: 7.0
overrides:
  body:
    components:
      mover:
        speed: 15.0
`
	inhDoc, err := sceneformat.Parse([]byte(inheritYAML))
	if err != nil {
		t.Fatal(err)
	}
	inhResolved, err := sceneformat.Resolve(inhDoc, newMemScenes(map[string]string{
		"scenes/enemy.scene.yaml": enemyYAML,
	}))
	if err != nil {
		t.Fatalf("Resolve inherit: %v", err)
	}
	inhMover, _ := inhResolved.Layers[0].Objects[0].Components["mover"].(map[string]any)
	if got := inhMover["speed"]; got != 15.0 {
		t.Fatalf("inherited body mover.speed = %#v, want 15.0 (explicit override wins)", got)
	}
}

func TestSceneParametersRejectUnknownWrongTypeAndMissingBindingObject(t *testing.T) {
	cases := map[string]struct {
		raw      string
		wantLine int
	}{
		"unknown type": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: duration\n    default: 1\n    bind:\n      - object: body\n        field: x\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 4,
		},
		"wrong type": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: float\n    default: fast\n    bind:\n      - object: body\n        field: x\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 5,
		},
		"bad color": {
			raw:      "version: 4\nparameters:\n  - name: tint\n    type: color\n    default: notacolor\n    bind:\n      - object: body\n        field: light.color\nlayers:\n  - name: main\n    objects:\n      - id: body\n        light:\n          kind: point\n",
			wantLine: 5,
		},
		"bad asset path": {
			raw:      "version: 4\nparameters:\n  - name: art\n    type: asset\n    default: ../outside.glb\n    bind:\n      - object: body\n        field: model\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 5,
		},
		"bad asset kind": {
			raw:      "version: 4\nparameters:\n  - name: art\n    type: asset\n    default: sprites/hero.png\n    bind:\n      - object: body\n        field: model\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 5,
		},
		"missing object": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: float\n    default: 1\n    bind:\n      - object: missing\n        field: x\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 7,
		},
		"missing component": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: float\n    default: 1\n    bind:\n      - object: body\n        component: mover\n        field: speed\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 8,
		},
		"missing component field": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: float\n    default: 1\n    bind:\n      - object: body\n        component: mover\n        field: missing\nlayers:\n  - name: main\n    objects:\n      - id: body\n        components:\n          mover:\n            speed: 1\n",
			wantLine: 9,
		},
		"unknown object field": {
			raw:      "version: 4\nparameters:\n  - name: speed\n    type: float\n    default: 1\n    bind:\n      - object: body\n        field: bogus\nlayers:\n  - name: main\n    objects:\n      - id: body\n",
			wantLine: 8,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.raw), sceneformat.ParseOptions{File: "scenes/bad.scene.yaml"})
			if err == nil {
				t.Fatalf("%s: ParseWith succeeded", name)
			}
			var field *sceneformat.FieldError
			if !errors.As(err, &field) || !strings.Contains(err.Error(), "parameter") {
				t.Fatalf("%s: error = %v, want parameter FieldError", name, err)
			}
			loaderrtest.Expect(t, err, "scenes/bad.scene.yaml", tc.wantLine)
		})
	}
}

func TestSceneParametersInstanceErrorsHaveFileAndLine(t *testing.T) {
	enemyYAML := `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`
	cases := map[string]struct {
		levelYAML string
		wantLine  int
		wantSub   string
	}{
		"unknown parameter name": {
			levelYAML: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: e1\n        scene: scenes/enemy.scene.yaml\n        parameters:\n          turbo: 10\n",
			wantLine:  8,
			wantSub:   `unknown parameter "turbo"`,
		},
		"wrong parameter type": {
			levelYAML: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: e1\n        scene: scenes/enemy.scene.yaml\n        parameters:\n          speed: fast\n",
			wantLine:  8,
			wantSub:   "wrong type for float",
		},
		"inheriting unknown parameter": {
			levelYAML: "version: 4\ninherits: scenes/enemy.scene.yaml\nparameterValues:\n  turbo: 5\n",
			wantLine:  4,
			wantSub:   `unknown parameter "turbo"`,
		},
		"inheriting wrong parameter type": {
			levelYAML: "version: 4\ninherits: scenes/enemy.scene.yaml\nparameterValues:\n  speed: nope\n",
			wantLine:  4,
			wantSub:   "wrong type for float",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			raw := []byte(tc.levelYAML)
			doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{File: "scenes/level.scene.yaml"})
			if err != nil {
				t.Fatalf("ParseWith: %v", err)
			}
			_, err = sceneformat.Resolve(doc, newMemScenes(map[string]string{
				"scenes/enemy.scene.yaml": enemyYAML,
			}))
			if err == nil {
				t.Fatal("Resolve succeeded, want error")
			}
			located := sceneformat.LocateError(err, "scenes/level.scene.yaml", raw)
			le, ok := loaderr.As(located)
			if !ok {
				t.Fatalf("LocateError returned %T (%v), want *loaderr.Error", located, located)
			}
			if le.File != "scenes/level.scene.yaml" || le.Line != tc.wantLine {
				t.Fatalf("got %s:%d, want scenes/level.scene.yaml:%d (%v)", le.File, le.Line, tc.wantLine, le)
			}
			if !strings.Contains(le.Problem, tc.wantSub) {
				t.Fatalf("problem = %q, want %q", le.Problem, tc.wantSub)
			}
		})
	}
}

func TestSceneParametersCloneAndMerge(t *testing.T) {
	base, err := sceneformat.Parse([]byte(`version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`))
	if err != nil {
		t.Fatal(err)
	}
	cp := base.Clone()
	cp.Parameters[0].Default = 9.0
	cp.Parameters[0].Bind[0].Field = "other"
	if base.Parameters[0].Default != 3.5 || base.Parameters[0].Bind[0].Field != "speed" {
		t.Fatalf("Clone aliased Parameters: %+v", base.Parameters[0])
	}

	ours := base.Clone()
	ours.Parameters[0].Default = 5.0
	theirs := base.Clone()
	theirs.Name = "Enemy"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Name != "Enemy" || res.Doc.Parameters[0].Default != 5.0 {
		t.Fatalf("merged doc = %+v", res.Doc)
	}

	// Diverging edits to Parameters conflict.
	theirs2 := base.Clone()
	theirs2.Parameters[0].Default = 8.0
	res2, err := sceneformat.Merge(base, ours, theirs2)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.HasConflicts() || res2.Conflicts[0].Field != "parameters" {
		t.Fatalf("expected parameters conflict, got %+v", res2.Conflicts)
	}
}

func TestSceneParametersInheritedOverridePreservedWhenInstancedOrInherited(t *testing.T) {
	baseYAML := `version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`
	bossYAML := `version: 4
inherits: scenes/base.scene.yaml
overrides:
  body:
    components:
      mover:
        speed: 99.0
`
	grandchildYAML := `version: 4
inherits: scenes/boss.scene.yaml
`
	levelYAML := `version: 4
layers:
  - name: main
    objects:
      - id: boss_default
        scene: scenes/boss.scene.yaml
      - id: boss_custom
        scene: scenes/boss.scene.yaml
        parameters:
          speed: 12.5
`
	files := newMemScenes(map[string]string{
		"scenes/base.scene.yaml": baseYAML,
		"scenes/boss.scene.yaml": bossYAML,
	})

	gcDoc, err := sceneformat.Parse([]byte(grandchildYAML))
	if err != nil {
		t.Fatal(err)
	}
	gcRes, err := sceneformat.Resolve(gcDoc, files)
	if err != nil {
		t.Fatalf("Resolve grandchild: %v", err)
	}
	if got := gcRes.Layers[0].Objects[0].Components["mover"].(map[string]any)["speed"]; got != 99.0 {
		t.Fatalf("grandchild body.mover.speed = %#v, want 99.0 (base override preserved)", got)
	}

	levelDoc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatal(err)
	}
	levelRes, err := sceneformat.Resolve(levelDoc, files)
	if err != nil {
		t.Fatalf("Resolve level: %v", err)
	}
	byID := map[string]*sceneformat.ObjectDoc{}
	for li := range levelRes.Layers {
		sceneformat.WalkObjects(levelRes.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	if got := byID["boss_default/body"].Components["mover"].(map[string]any)["speed"]; got != 99.0 {
		t.Fatalf("boss_default/body.mover.speed = %#v, want 99.0 (boss override preserved)", got)
	}
	if got := byID["boss_custom/body"].Components["mover"].(map[string]any)["speed"]; got != 12.5 {
		t.Fatalf("boss_custom/body.mover.speed = %#v, want 12.5 (explicit instance parameter)", got)
	}
}

func TestSceneParametersCloneTypedSlicesAndIntOverflow(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Parameters: []sceneformat.SceneParameter{
			{
				Name:    "pos",
				Type:    sceneformat.ParameterVec2,
				Default: []float64{1.0, 2.0},
				Bind:    []sceneformat.ParameterBinding{{Object: "body", Field: "position"}},
			},
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "body"}},
			},
		},
	}
	cp := doc.Clone()
	cp.Parameters[0].Default.([]float64)[0] = 99.0
	if got := doc.Parameters[0].Default.([]float64)[0]; got != 1.0 {
		t.Fatalf("Clone aliased []float64 Default: got %v, want 1.0", got)
	}

	// 2^63 as float64 overflows int64 and must be rejected as ParameterInt.
	if err := sceneformat.ValidateParameterValue(sceneformat.ParameterInt, float64(1<<63)); err == nil {
		t.Fatal("expected ValidateParameterValue(ParameterInt, 2^63) to fail")
	}
}

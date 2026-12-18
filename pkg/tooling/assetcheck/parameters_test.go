package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckSceneParametersReportsMissingDeclarationAndAsset(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 2\nname: Demo\n")},
		"scenes/enemy.scene.yaml": {Data: []byte(`version: 4
parameters:
  - name: speed
    type: float
    default: 3.5
    bind:
      - object: body
        component: mover
        field: speed
  - name: meshFile
    type: asset
    default: models/missing_default.glb
    bind:
      - object: body
        field: model
layers:
  - name: main
    objects:
      - id: body
        components:
          mover:
            speed: 3.5
`)},
		"scenes/level.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: e1
        scene: scenes/enemy.scene.yaml
        parameters:
          unknownParam: 10
`)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var sawMissingDefault, sawUnknownParam bool
	for _, p := range report.Problems {
		if p.File == "scenes/enemy.scene.yaml" && strings.Contains(p.Message, "models/missing_default.glb") && p.Line == 12 {
			sawMissingDefault = true
		}
		if p.File == "scenes/level.scene.yaml" && strings.Contains(p.Message, `unknown parameter "unknownParam"`) && p.Line == 8 && p.Object == "e1" {
			sawUnknownParam = true
		}
	}
	if !sawMissingDefault {
		t.Errorf("expected missing asset default problem on scenes/enemy.scene.yaml:12, got %+v", report.Problems)
	}
	if !sawUnknownParam {
		t.Errorf("expected unknown parameter problem on scenes/level.scene.yaml:8 (object e1), got %+v", report.Problems)
	}
}

func TestCheckInheritingBrokenBaseParameterPointsToInheritsLine(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 2\nname: Demo\n")},
		"scenes/base.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: main
    objects:
      - id: body
`)},
		"scenes/broken_mid.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/base.scene.yaml
parameters:
  - name: bad
    type: float
    default: 1.0
    bind:
      - object: missing_obj
        field: x
`)},
		"scenes/child.scene.yaml": {Data: []byte(`version: 4
inherits: scenes/broken_mid.scene.yaml
parameters:
  - name: localParam
    type: float
    default: 2.0
    bind:
      - object: own_obj
        field: x
layers:
  - name: main
    objects:
      - id: own_obj
`)},
	}

	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	var sawMid, sawChild bool
	for _, p := range report.Problems {
		if p.File == "scenes/broken_mid.scene.yaml" && p.Line == 8 {
			sawMid = true
		}
		if p.File == "scenes/child.scene.yaml" && p.Line == 2 {
			sawChild = true
		}
	}
	if !sawMid {
		t.Errorf("expected broken_mid.scene.yaml problem at line 8, got %+v", report.Problems)
	}
	if !sawChild {
		t.Errorf("expected child.scene.yaml problem at inherits line 2 (not own parameters line 8), got %+v", report.Problems)
	}
}

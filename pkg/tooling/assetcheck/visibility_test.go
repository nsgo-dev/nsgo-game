package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckSceneVisibilityLayersAgainstGameYAML(t *testing.T) {
	gameYAML := `version: 2
name: VisCheck
id: dev.nsgo.test.vischeck
appVersion: 0.1.0
window:
  width: 640
  height: 360
visibilityLayers:
  - name: p1
    bit: 0
  - name: p2
    bit: 1
`
	validScene := `version: 4
layers:
  - name: p1_markers
    visibilityLayers: [p1]
    objects:
      - id: arrow
        visibilityLayers: [p1, p2]
`
	invalidScene := `version: 4
layers:
  - name: world
    objects:
      - id: arrow
        visibilityLayers: [p3]
`
	t.Run("valid", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":               {Data: []byte(gameYAML)},
			"scenes/valid.scene.yaml": {Data: []byte(validScene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	t.Run("unknown layer", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml":                 {Data: []byte(gameYAML)},
			"scenes/invalid.scene.yaml": {Data: []byte(invalidScene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 {
			t.Fatalf("problems = %v, want 1", rep.Problems)
		}
		got := rep.Problems[0].String()
		if !strings.Contains(got, "scenes/invalid.scene.yaml:6:") || !strings.Contains(got, `unknown visibility layer "p3"`) {
			t.Fatalf("problem = %q, want file/line 6 and unknown visibility layer p3", got)
		}
	})
}

package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckSceneObjectLimits(t *testing.T) {
	gameYAML := `version: 2
name: LimitsCheck
id: dev.nsgo.test.limitscheck
appVersion: 0.1.0
window:
  width: 640
  height: 360
`
	t.Run("valid limits", func(t *testing.T) {
		scene := `version: 4
name: Limits
layers:
  - name: level
    objects:
      - id: crate
        mesh: box
        limits:
          x: {min: -2, max: 2}
          rotY: {max: 0.8}
`
		fsys := fstest.MapFS{
			"game.yaml":                {Data: []byte(gameYAML)},
			"scenes/limits.scene.yaml": {Data: []byte(scene)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("unexpected problems: %v", rep.Problems)
		}
	})

	cases := []struct {
		name     string
		scene    string
		wantText string
	}{
		{
			name: "unknown limit key",
			scene: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          bogus: {min: 0, max: 1}
`,
			wantText: `unknown property "bogus"`,
		},
		{
			name: "min exceeds max",
			scene: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: 4, max: 1}
`,
			wantText: `exceeds max`,
		},
		{
			name: "non-finite bound",
			scene: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          rotY: {max: .inf}
`,
			wantText: `must be finite`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"game.yaml":             {Data: []byte(gameYAML)},
				"scenes/bad.scene.yaml": {Data: []byte(tc.scene)},
			}
			rep, err := assetcheck.Check(fsys)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if len(rep.Problems) != 1 {
				t.Fatalf("problems = %v, want 1", rep.Problems)
			}
			got := rep.Problems[0].String()
			if !strings.Contains(got, "scenes/bad.scene.yaml:") || !strings.Contains(got, tc.wantText) {
				t.Fatalf("problem = %q, want file and %q", got, tc.wantText)
			}
		})
	}
}

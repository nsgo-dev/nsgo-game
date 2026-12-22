package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

const validTestIES = `IESNA:LM-63-2002
TILT=NONE
1 1000 1.0 3 1 1 2 0 0 0
1.0 1.0 10.0
0 45 90
0
1000 500 0
`

func TestCheckLightProjectors(t *testing.T) {
	t.Run("valid-spot-point-and-ies", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/ok.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: spot_ok
        light:
          kind: spot
          projector: lights/gobo.png
      - id: point_strip
        light:
          kind: point
          projector: lights/cube_strip.png
      - id: point_ies
        light:
          kind: point
          projector: lights/downlight.ies
`)},
			"lights/gobo.png":       {Data: pngBytes(t, 32, 32)},
			"lights/cube_strip.png": {Data: pngBytes(t, 96, 16)}, // 6x1 cubemap strip
			"lights/downlight.ies":  {Data: []byte(validTestIES)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("Check valid projectors reported problems: %+v", rep.Problems)
		}
	})

	cases := []struct {
		name        string
		fsys        fstest.MapFS
		wantSubstr  string
	}{
		{
			name: "missing-projector",
			fsys: fstest.MapFS{
				"scenes/bad.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp
        light:
          kind: point
          projector: lights/missing.png
`)},
			},
			wantSubstr: "lights/missing.png",
		},
		{
			name: "point-non-cubemap-square-png",
			fsys: fstest.MapFS{
				"scenes/bad.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp
        light:
          kind: point
          projector: lights/square.png
`)},
				"lights/square.png": {Data: pngBytes(t, 32, 32)},
			},
			wantSubstr: "cubemap",
		},
		{
			name: "spot-rejects-ies",
			fsys: fstest.MapFS{
				"scenes/bad.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp
        light:
          kind: spot
          projector: lights/downlight.ies
`)},
				"lights/downlight.ies": {Data: []byte(validTestIES)},
			},
			wantSubstr: "only supported on point lights",
		},
		{
			name: "invalid-ies-body",
			fsys: fstest.MapFS{
				"scenes/bad.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: lamp
        light:
          kind: point
          projector: lights/broken.ies
`)},
				"lights/broken.ies": {Data: []byte("not an ies file")},
			},
			wantSubstr: "lights/broken.ies",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := assetcheck.Check(tc.fsys)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if len(rep.Problems) == 0 {
				t.Fatalf("%s: expected problem containing %q, got none", tc.name, tc.wantSubstr)
			}
			found := false
			for _, p := range rep.Problems {
				if strings.Contains(p.Message, tc.wantSubstr) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: problems = %+v, want message containing %q", tc.name, rep.Problems, tc.wantSubstr)
			}
		})
	}
}

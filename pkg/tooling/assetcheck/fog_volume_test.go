package assetcheck_test

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCheckFogVolumeDensityGrids(t *testing.T) {
	validRaw := make([]byte, 2*2*2*4)
	for i := range 8 {
		binary.LittleEndian.PutUint32(validRaw[i*4:], math.Float32bits(0.5))
	}

	t.Run("valid raw density grid passes", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: FogOK\nid: dev.example.fogok\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/main.scene.yaml": {Data: []byte(`version: 4
name: main
layers:
  - name: world
    objects:
      - id: cloud
        fogVolume:
          densityGrid:
            path: volumes/cloud.raw
            resolution: [2, 2, 2]
`)},
			"volumes/cloud.raw": {Data: validRaw},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 0 {
			t.Fatalf("unexpected problems: %+v", rep.Problems)
		}
	})

	t.Run("missing density grid reports problem", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: FogMissing\nid: dev.example.fogmiss\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/main.scene.yaml": {Data: []byte(`version: 4
name: main
layers:
  - name: world
    objects:
      - id: cloud
        fogVolume:
          densityGrid:
            path: volumes/missing.vdb
`)},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) == 0 {
			t.Fatal("expected problem for missing densityGrid file")
		}
	})

	t.Run("malformed raw density grid reports problem", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: FogBad\nid: dev.example.fogbad\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/main.scene.yaml": {Data: []byte(`version: 4
name: main
layers:
  - name: world
    objects:
      - id: cloud
        fogVolume:
          densityGrid:
            path: volumes/short.raw
            resolution: [2, 2, 2]
`)},
			"volumes/short.raw": {Data: []byte{1, 2, 3}},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0].Message, "want 32") {
			t.Fatalf("problems = %+v, want byte-size mismatch error", rep.Problems)
		}
	})

	t.Run("malformed temperatureGrid and flameGrid report their own YAML line", func(t *testing.T) {
		sceneYAML := `version: 4
name: main
layers:
  - name: world
    objects:
      - id: fire-temp
        fogVolume:
          densityGrid:
            path: volumes/ok.raw
            resolution: [2, 2, 2]
          temperatureGrid:
            path: volumes/bad_temp.raw
            resolution: [2, 2, 2]
      - id: fire-flame
        fogVolume:
          densityGrid:
            path: volumes/ok.raw
            resolution: [2, 2, 2]
          flameGrid:
            path: volumes/bad_flame.raw
            resolution: [2, 2, 2]
`
		fsys := fstest.MapFS{
			"game.yaml":              {Data: []byte("version: 2\nname: FogLines\nid: dev.example.foglines\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/main.scene.yaml": {Data: []byte(sceneYAML)},
			"volumes/ok.raw":         {Data: validRaw},
			"volumes/bad_temp.raw":   {Data: []byte{1, 2, 3}},
			"volumes/bad_flame.raw":  {Data: []byte{4, 5}},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 2 {
			t.Fatalf("got %d problems, want 2: %+v", len(rep.Problems), rep.Problems)
		}
		// Line 12 is temperatureGrid.path; line 20 is flameGrid.path (densityGrid.path is lines 9 and 17).
		if rep.Problems[0].Line != 12 || !strings.Contains(rep.Problems[0].Message, "temperatureGrid") {
			t.Fatalf("problem[0] = %+v, want line 12 for temperatureGrid", rep.Problems[0])
		}
		if rep.Problems[1].Line != 20 || !strings.Contains(rep.Problems[1].Message, "flameGrid") {
			t.Fatalf("problem[1] = %+v, want line 20 for flameGrid", rep.Problems[1])
		}
	})

	t.Run("scene override with malformed fogVolume grid reports problem", func(t *testing.T) {
		fsys := fstest.MapFS{
			"game.yaml": {Data: []byte("version: 2\nname: FogOv\nid: dev.example.fogov\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
			"scenes/base.scene.yaml": {Data: []byte(`version: 4
name: base
layers:
  - name: world
    objects:
      - id: cloud
        fogVolume:
          densityGrid:
            path: volumes/ok.raw
            resolution: [2, 2, 2]
`)},
			"scenes/child.scene.yaml": {Data: []byte(`version: 4
name: child
inherits: scenes/base.scene.yaml
overrides:
  cloud:
    fogVolume:
      densityGrid:
        path: volumes/bad_ov.raw
        resolution: [2, 2, 2]
`)},
			"volumes/ok.raw":     {Data: validRaw},
			"volumes/bad_ov.raw": {Data: []byte{9}},
		}
		rep, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if len(rep.Problems) != 1 || rep.Problems[0].File != "scenes/child.scene.yaml" || rep.Problems[0].Line != 8 {
			t.Fatalf("problems = %+v, want 1 problem on scenes/child.scene.yaml line 8", rep.Problems)
		}
	})
}

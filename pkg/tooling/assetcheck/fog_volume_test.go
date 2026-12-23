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
}

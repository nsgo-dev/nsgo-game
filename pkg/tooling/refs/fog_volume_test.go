package refs_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanFogVolumeGridRefs(t *testing.T) {
	if !refs.IsAssetPath("volumes/cloud.vdb") {
		t.Fatal("IsAssetPath(volumes/cloud.vdb) = false, want true")
	}
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 2\nname: FogRefs\nid: dev.example.fog\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
		"scenes/main.scene.yaml": {Data: []byte(`version: 4
name: main
layers:
  - name: world
    objects:
      - id: fire-vol
        fogVolume:
          densityGrid:
            path: volumes/fire.vdb
          temperatureGrid:
            path: volumes/temp.raw.gz
            resolution: [4, 4, 4]
          flameGrid:
            path: volumes/flame.raw
            format: raw_u8
            resolution: [4, 4, 4]
`)},
		"volumes/fire.vdb":    {Data: []byte("stub")},
		"volumes/temp.raw.gz": {Data: []byte("stub")},
		"volumes/flame.raw":   {Data: []byte("stub")},
	}
	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]bool{
		"volumes/fire.vdb":    true,
		"volumes/temp.raw.gz": true,
		"volumes/flame.raw":   true,
	}
	for _, r := range proj.Refs {
		if r.Field == refs.FieldFogVolumeGrid {
			delete(want, r.Target)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing FieldFogVolumeGrid refs: %v (got %+v)", want, proj.Refs)
	}
}

package refs_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

func TestScanLightmapSidecarRefs(t *testing.T) {
	fsys := fstest.MapFS{
		"game.yaml": {Data: []byte("version: 2\nname: LM\nid: dev.example.lm\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n")},
		"scenes/room.scene.yaml": {Data: []byte(`version: 4
lightmaps: scenes/room.lightmaps.yaml
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        lightmap: {static: true}
`)},
		"scenes/room.lightmaps.yaml": {Data: []byte(`version: 1
sceneHash: sha256:0000
probeGrid: scenes/room.probes.yaml
atlases:
  - id: atlas0
    path: scenes/room.lightmap_0.png
    directionalPath: scenes/room.lightmap_0_dir.png
    width: 64
    height: 64
    encoding: rgbm
objects:
  - object: floor
    atlas: atlas0
    scale: [1, 1]
    offset: [0, 0]
    intensity: 1
    uv2:
      source: bin
      buffer: scenes/room.uv2.bin
      byteOffset: 0
      vertexCount: 4
`)},
		"scenes/room.lightmap_0.png":     {Data: []byte{}},
		"scenes/room.lightmap_0_dir.png": {Data: []byte{}},
		"scenes/room.uv2.bin":            {Data: []byte{}},
		"scenes/room.probes.yaml":        {Data: []byte("version: 1\n")},
	}

	proj, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	want := map[string]string{
		refs.FieldLightmaps:           "scenes/room.lightmaps.yaml",
		refs.FieldLightProbeGrid:      "scenes/room.probes.yaml",
		refs.FieldLightmapAtlas:       "scenes/room.lightmap_0.png",
		refs.FieldLightmapDirectional: "scenes/room.lightmap_0_dir.png",
		refs.FieldLightmapUV2Buffer:   "scenes/room.uv2.bin",
	}
	got := make(map[string]string)
	for _, r := range proj.Refs {
		got[r.Field] = r.Target
	}
	for field, wantTarget := range want {
		if got[field] != wantTarget {
			t.Errorf("ref %q = %q, want %q (all refs: %+v)", field, got[field], wantTarget, proj.Refs)
		}
	}
}

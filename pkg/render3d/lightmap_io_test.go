package render3d_test

import (
	"bytes"
	"errors"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestLightmapSidecarPath(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"scenes/level.scene.yaml", "scenes/level.lightmaps.yaml"},
		{"scenes/level.scene.yml", "scenes/level.lightmaps.yaml"},
		{"level.yaml", "level.lightmaps.yaml"},
		{"level.yml", "level.lightmaps.yaml"},
		{"levels/room.SCENE.YAML", "levels/room.lightmaps.yaml"},
		{"", "scene.lightmaps.yaml"},
		{".", "scene.lightmaps.yaml"},
		{"/", "scene.lightmaps.yaml"},
	}
	for _, tc := range cases {
		if got := render3d.LightmapSidecarPath(tc.in); got != tc.want {
			t.Errorf("LightmapSidecarPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestLightmapSidecarCodecAndValidation(t *testing.T) {
	doc := &render3d.LightmapSidecarDoc{
		Version:     render3d.LightmapSidecarVersion,
		SceneHash:   "sha256:abcdef",
		Directional: true,
		ProbeGrid:   "scenes/room.probes.yaml",
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:              "atlas0",
			Path:            "scenes/room.lightmap_0.png",
			DirectionalPath: "scenes/room.lightmap_0_dir.png",
			Width:           256,
			Height:          256,
			Encoding:        "rgbm",
			RGBMMaxRange:    8,
		}},
		Objects: []render3d.LightmapObjectDoc{
			{
				Object:    "floor",
				Atlas:     "atlas0",
				Scale:     render3d.LightmapVec2{0.5, 0.5},
				Offset:    render3d.LightmapVec2{0, 0},
				Intensity: 1,
				UV2: render3d.LightmapUV2Doc{
					Source:      render3d.LightmapUV2Bin,
					Buffer:      "scenes/room.uv2.bin",
					ByteOffset:  0,
					VertexCount: 4,
				},
			},
			{
				Object:    "wall",
				Part:      1,
				Atlas:     "atlas0",
				Scale:     render3d.LightmapVec2{0.5, 0.5},
				Offset:    render3d.LightmapVec2{0.5, 0},
				Intensity: 1,
				Encoding:  "rgbm",
				UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2TexCoord1},
			},
		},
	}

	raw1, err := render3d.EncodeLightmapSidecar(doc)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	parsed, err := render3d.ParseLightmapSidecar(raw1)
	if err != nil {
		t.Fatalf("ParseLightmapSidecar: %v", err)
	}
	raw2, err := render3d.EncodeLightmapSidecar(parsed)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar round-trip: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip mismatch:\n--- first ---\n%s\n--- second ---\n%s", raw1, raw2)
	}

	fsys := fstest.MapFS{"scenes/room.lightmaps.yaml": {Data: raw1}}
	loaded, err := render3d.LoadLightmapSidecarFS(fsys, "scenes/room.lightmaps.yaml")
	if err != nil {
		t.Fatalf("LoadLightmapSidecarFS: %v", err)
	}
	if loaded.SceneHash != doc.SceneHash || len(loaded.Objects) != 2 || loaded.ProbeGrid != doc.ProbeGrid {
		t.Fatalf("loaded = %+v", loaded)
	}

	// Refused cases: unknown field, wrong version, unknown atlas, bad uv2 offset, backslash path, oversized atlas.
	badCases := []string{
		"version: 2\nsceneHash: abc\natlases: []\nobjects: []\n",
		"version: 1\nsceneHash: abc\nunknownField: 1\natlases: []\nobjects: []\n",
		"version: 1\nsceneHash: abc\natlases: []\nobjects:\n  - object: a\n    atlas: missing\n    scale: [1, 1]\n    offset: [0, 0]\n    intensity: 1\n    uv2:\n      source: texcoord1\n",
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects:\n  - object: a\n    atlas: a0\n    scale: [1, 1]\n    offset: [0, 0]\n    intensity: 1\n    uv2:\n      source: bin\n      buffer: a.bin\n      byteOffset: 4\n      vertexCount: 3\n",
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: 'scenes\\a.png'\n    width: 16\n    height: 16\n    encoding: rgbm\nobjects: []\n",
		"version: 1\nsceneHash: abc\natlases:\n  - id: a0\n    path: a.png\n    width: 99999\n    height: 16\n    encoding: rgbm\nobjects: []\n",
	}
	for i, src := range badCases {
		if _, err := render3d.ParseLightmapSidecar([]byte(src)); !errors.Is(err, render3d.ErrInvalidLightmap) {
			t.Errorf("bad case %d err = %v, want ErrInvalidLightmap", i, err)
		}
	}
}

func TestUV2BufferRoundTrip(t *testing.T) {
	in := []math3d.Vec2{{X: 0, Y: 0}, {X: 0.25, Y: 0.5}, {X: 1, Y: 1}}
	buf, err := render3d.EncodeUV2Buffer(in)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	if len(buf) != 24 {
		t.Fatalf("len(buf) = %d, want 24", len(buf))
	}
	got, err := render3d.DecodeUV2Buffer(buf, 0, len(in))
	if err != nil {
		t.Fatalf("DecodeUV2Buffer: %v", err)
	}
	for i := range in {
		if got[i] != in[i] {
			t.Fatalf("uv[%d] = %v, want %v", i, got[i], in[i])
		}
	}
	if _, err := render3d.EncodeUV2Buffer([]math3d.Vec2{{X: float32(math.NaN())}}); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("EncodeUV2Buffer(NaN) = %v, want ErrInvalidLightmap", err)
	}
	if _, err := render3d.DecodeUV2Buffer(buf, 8, 3); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("DecodeUV2Buffer overflow = %v, want ErrInvalidLightmap", err)
	}
	if _, err := render3d.DecodeUV2Buffer(buf, 0, math.MaxInt); !errors.Is(err, render3d.ErrInvalidLightmap) {
		t.Errorf("DecodeUV2Buffer MaxInt vertexCount = %v, want ErrInvalidLightmap", err)
	}
}

func TestLightmapSidecarFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*render3d.LightmapSidecarDoc]{
		Decode:     render3d.ParseLightmapSidecar,
		Encode:     render3d.EncodeLightmapSidecar,
		Files:      []string{"testdata/room.lightmaps.yaml"},
		Doc:        "render3d#lightmaps",
		MaxVersion: render3d.LightmapSidecarVersion,
	})
}

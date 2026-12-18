package render3d_test

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func FuzzDecodeCubemapHDR(f *testing.F) {
	if raw52, err := hex.DecodeString(issue1552HeaderHex); err == nil {
		f.Add(raw52)
	}
	f.Add([]byte{})
	f.Add([]byte("#?RADIANCE\n"))
	// Seed a valid 6x1 cubemap strip produced by EncodeCubemapHDR.
	if cm, err := render3d.NewHDRCubemap(4); err == nil {
		for face := range 6 {
			for y := range 4 {
				for x := range 4 {
					cm.Faces[face][y*4+x] = [3]float32{float32(face) * 0.25, float32(x) * 0.5, float32(y) * 0.5}
				}
			}
		}
		var buf bytes.Buffer
		if err := render3d.EncodeCubemapHDR(&buf, cm); err == nil {
			f.Add(buf.Bytes())
		}
	}
	// Seed a valid equirectangular HDR image.
	if eq, err := render3d.NewHDRImage(16, 8); err == nil {
		eq.Set(0, 0, [3]float32{1.5, 0.75, 0.25})
		var buf bytes.Buffer
		if err := render3d.EncodeHDR(&buf, eq); err == nil {
			f.Add(buf.Bytes())
		}
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			cm  *render3d.HDRCubemap
			err error
		)
		fuzztest.CheckAlloc(t, "DecodeCubemapHDR", len(data), 1024, 16<<20, func() {
			cm, err = render3d.DecodeCubemapHDR(bytes.NewReader(data))
		})
		if err != nil {
			return
		}
		if cm == nil {
			t.Fatal("DecodeCubemapHDR returned nil cubemap with nil error")
		}
		if err := cm.Validate(); err != nil {
			t.Fatalf("DecodeCubemapHDR returned invalid cubemap: %v", err)
		}
	})
}

func FuzzParseLightProbeGrid(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/room.probes.yaml")
	f.Add([]byte(""))
	f.Add([]byte("version: 1\nboundsMin: [-1, -1, -1]\nboundsMax: [1, 1, 1]\ncounts: [1, 1, 1]\nprobes:\n  - sh:\n      - [-0.0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n      - [0, 0, 0]\n"))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzztest.RoundTripYAML(
			t,
			"ParseLightProbeGrid",
			data,
			fuzztest.DefaultAllocMult,
			fuzztest.DefaultAllocFloor,
			render3d.ParseLightProbeGrid,
			render3d.EncodeLightProbeGrid,
		)
	})
}

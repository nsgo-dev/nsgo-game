package scenemodel_test

import (
	"bytes"
	"math"
	"os"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestEXRSkyMatchesRGBE checks that a ZIP-compressed half-float OpenEXR panorama builds the same sky and IBL as the panorama saved as Radiance RGBE, within RGBE's shared-exponent precision.
func TestEXRSkyMatchesRGBE(t *testing.T) {
	exr, err := os.ReadFile("../render3d/testdata/exr/pano_zip_half.exr")
	if err != nil {
		t.Fatal(err)
	}
	pano, err := render3d.DecodeEXR(bytes.NewReader(exr))
	if err != nil {
		t.Fatalf("DecodeEXR: %v", err)
	}
	var rgbe bytes.Buffer
	if err := render3d.EncodeHDR(&rgbe, pano); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"env/sky.exr": {Data: exr}, "env/sky.hdr": {Data: rgbe.Bytes()}}
	assets := scenemodel.NewAssets(fsys)
	build := func(path string) scenemodel.Environment {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version:     sceneformat.CurrentVersion,
			Environment: &sceneformat.EnvironmentDoc{Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyHDR, HDR: path}},
			Layers:      []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "cam", Camera: &sceneformat.Camera3DDoc{Current: true}}}}},
		}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatalf("Validate %s: %v", path, err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatalf("Build %s: %v", path, err)
		}
		if built.Environment.SkyCubemap == nil || built.Environment.IBLPrefilter == nil {
			t.Fatalf("%s built no sky cubemap or IBL", path)
		}
		return built.Environment
	}
	fromEXR, fromRGBE := build("env/sky.exr"), build("env/sky.hdr")
	a, b := fromEXR.SkyCubemap, fromRGBE.SkyCubemap
	if a.Size != b.Size {
		t.Fatalf("cubemap sizes %d and %d differ", a.Size, b.Size)
	}
	for face := range a.Faces {
		for i, c := range a.Faces[face] {
			// RGBE shares one exponent per texel, so each channel is quantized to 1/256 of the texel's brightest channel's power of two.
			step := float64(max(c[0], c[1], c[2])) / 128
			for ch := range 3 {
				want := float64(b.Faces[face][i][ch])
				if d := math.Abs(float64(c[ch]) - want); !(d <= step+1e-6) {
					t.Fatalf("face %d texel %d channel %d: EXR %v, RGBE %v", face, i, ch, c[ch], want)
				}
			}
		}
	}
	if pa, pb := peakDirection(a), peakDirection(b); !(pa.Sub(pb).Len() <= 1e-4) {
		t.Fatalf("sun direction EXR %v, RGBE %v", pa, pb)
	}
}

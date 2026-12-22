package scenemodel_test

import (
	"image"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestBuildEnvironmentForwardsExtendedColorAdjustAnd3DLLUT(t *testing.T) {
	// 2x2x2 10-bit identity .3dl LUT.
	lut3dl := "0 1023\n" +
		"0 0 0\n0 0 1023\n0 1023 0\n0 1023 1023\n" +
		"1023 0 0\n1023 0 1023\n1023 1023 0\n1023 1023 1023\n"

	assets := scenemodel.NewAssets(fstest.MapFS{
		"luts/look.3dl": &fstest.MapFile{Data: []byte(lut3dl)},
	})

	doc := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Tonemapping: sceneformat.TonemapACES,
			Adjustments: &sceneformat.ColorAdjustDoc{
				Brightness:  1.1,
				Contrast:    1.15,
				Saturation:  0.9,
				Temperature: 0.4,
				Tint:        -0.15,
				Lift:        [3]float32{0.02, 0.0, -0.02},
				Gamma:       [3]float32{0.1, -0.05, 0.0},
				Gain:        [3]float32{0.2, 0.0, -0.1},
				HueShift:    18,
				LUT:         "luts/look.3dl",
				LUTStrength: sceneformat.Float32(0.75),
			},
		},
	}

	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	env := built.Environment
	if !env.RequiresToneMapPass() {
		t.Fatal("RequiresToneMapPass = false, want true")
	}
	if env.LUTImage == nil || env.LUTImage.Bounds().Dx() != 4 || env.LUTImage.Bounds().Dy() != 2 {
		t.Fatalf("unexpected .3dl LUTImage: %v", env.LUTImage)
	}
	for _, adj := range []struct {
		name string
		got  struct {
			temp, tint, hue  float32
			lift, gam, gain  [3]float32
		}
	}{
		{"ColorAdjust", struct {
			temp, tint, hue float32
			lift, gam, gain [3]float32
		}{env.ColorAdjust.Temperature, env.ColorAdjust.Tint, env.ColorAdjust.HueShift, env.ColorAdjust.Lift, env.ColorAdjust.Gamma, env.ColorAdjust.Gain}},
		{"ToneMap.Adjust", struct {
			temp, tint, hue float32
			lift, gam, gain [3]float32
		}{env.ToneMap.Adjust.Temperature, env.ToneMap.Adjust.Tint, env.ToneMap.Adjust.HueShift, env.ToneMap.Adjust.Lift, env.ToneMap.Adjust.Gamma, env.ToneMap.Adjust.Gain}},
	} {
		if adj.got.temp != 0.4 || adj.got.tint != -0.15 || adj.got.hue != 18 ||
			adj.got.lift != ([3]float32{0.02, 0.0, -0.02}) ||
			adj.got.gam != ([3]float32{0.1, -0.05, 0.0}) ||
			adj.got.gain != ([3]float32{0.2, 0.0, -0.1}) {
			t.Errorf("%s did not forward extended grading fields: %+v", adj.name, adj.got)
		}
	}
}

type imageOnlyResolver struct {
	called bool
}

func (r *imageOnlyResolver) Model(string) (*gltf.Document, error) { return nil, nil }
func (r *imageOnlyResolver) Image(string) (image.Image, error) {
	r.called = true
	return image.NewNRGBA(image.Rect(0, 0, 4, 2)), nil
}

func TestResolveEnvironment3DLLUTRequiresLUTResolver(t *testing.T) {
	res := &imageOnlyResolver{}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Environment: &sceneformat.EnvironmentDoc{
			Adjustments: &sceneformat.ColorAdjustDoc{
				LUT: "luts/look.3dl",
			},
		},
	}
	_, err := scenemodel.Build(doc, scene3d.NewNode("root"), res)
	if err == nil || !strings.Contains(err.Error(), "LUTResolver") {
		t.Fatalf("Build(.3dl without LUTResolver) err = %v, want missing LUTResolver error", err)
	}
	if res.called {
		t.Fatal("resolveEnvironmentLUT fell back to ImageResolver for a .3dl LUT")
	}
}

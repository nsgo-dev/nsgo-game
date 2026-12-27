package scenemodel_test

import (
	"bytes"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestKeepImagesPacked checks that a model whose pictures stay packed looks and exports like one whose pictures are decoded by Build.
func TestKeepImagesPacked(t *testing.T) {
	jpg := encodeEncodedTextureTestJPEG(t, 16, 16, color.RGBA{R: 210, G: 80, B: 40, A: 255})
	normal := encodeTestUncompressedPNG(t, 8, 8, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
	glb := exportBytes(t, makeEncodedTextureBuilt(t,
		&scenemodel.Texture{Name: "albedo", Encoded: &scenemodel.EncodedImage{Bytes: jpg, MimeType: "image/jpeg"}, Sampler: render3d.SamplerLinearRepeat()},
		nil,
		&scenemodel.Texture{Name: "normal", Encoded: &scenemodel.EncodedImage{Bytes: normal, MimeType: "image/png"}, Sampler: render3d.SamplerLinearRepeat()},
	), scenemodel.ExportOptions{})
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "prop", Model: "models/prop.glb"}}}}}
	build := func(assets *scenemodel.Assets) *scenemodel.Built {
		t.Helper()
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	files := fstest.MapFS{"models/prop.glb": {Data: glb}}
	plain, packed := build(scenemodel.NewAssets(files)), build(scenemodel.NewAssets(files).KeepImagesPacked())
	m := packed.Drawables[0].Parts[0].Material
	for name, tex := range map[string]*scenemodel.Texture{"color": m.BaseColorTexture, "normal": m.NormalTexture} {
		if _, ok := tex.Image.(*render3d.EncodedImage); !ok {
			t.Errorf("%s picture is a %T after Build", name, tex.Image)
		}
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.4, Y: 1.2, Z: 1.8}, .8, 1, .1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if a, b := renderSceneWithCamera(t, plain, 96, 96, cam), renderSceneWithCamera(t, packed, 96, 96, cam); !bytes.Equal(a.Pix, b.Pix) {
		t.Error("the packed pictures draw another image")
	}
	if !bytes.Equal(exportBytes(t, plain, scenemodel.ExportOptions{}), exportBytes(t, packed, scenemodel.ExportOptions{})) {
		t.Error("the packed pictures export another file")
	}
}

// TestDamagedPackedImageFailsTheRenderer checks that damage behind a picture's header, which Build does not see, is an error of NewRenderer.
func TestDamagedPackedImageFailsTheRenderer(t *testing.T) {
	png := encodeTestUncompressedPNG(t, 16, 16, color.NRGBA{R: 40, G: 180, B: 90, A: 255})
	cut, err := render3d.NewEncodedImage(png[:len(png)/2])
	if err != nil {
		t.Fatal(err)
	}
	built := makeEncodedTextureBuilt(t, &scenemodel.Texture{Name: "albedo", Image: cut, Sampler: render3d.SamplerLinearRepeat()}, nil, nil)
	r, err := scenemodel.NewRenderer(nil, gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus).Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err == nil || !strings.Contains(err.Error(), "albedo") {
		t.Errorf("NewRenderer returned %v, want an error that names the texture", err)
	}
	if r != nil {
		_ = r.Close()
	}
}

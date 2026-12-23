package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func TestRenderImageUsesSceneRenderDefaultsAndOverrides(t *testing.T) {
	doc := renderImageDoc(false)
	doc.Render = &sceneformat.RenderDoc{
		Resolution:  &[2]int{64, 48},
		PixelAspect: sceneformat.Float32(2.0),
		FPS:         sceneformat.Float32(24),
	}

	// Default options use SceneDoc.Render's resolution and pixel aspect.
	gotDefault, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{})
	if err != nil {
		t.Fatalf("RenderImage default: %v", err)
	}
	if b := gotDefault.Bounds(); b.Dx() != 64 || b.Dy() != 48 {
		t.Fatalf("default RenderImage size = %dx%d, want 64x48", b.Dx(), b.Dy())
	}

	// Verify pixelAspect: 2.0 produced the exact same frame as an explicit camera with aspect = 64*2.0/48.
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Render == nil || built.Render.EffectivePixelAspect() != 2.0 {
		t.Fatalf("Built.Render = %+v, want pixelAspect 2.0", built.Render)
	}
	// NewImageRenderer with zero Width/Height defaults to Built.Render's resolution and pixelAspect.
	irDefault, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{})
	if err != nil {
		t.Fatalf("NewImageRenderer default: %v", err)
	}
	defer irDefault.Close()
	gotIRDefault, err := irDefault.RenderSceneCamera()
	if err != nil {
		t.Fatalf("irDefault.RenderSceneCamera: %v", err)
	}
	if b := gotIRDefault.Bounds(); b.Dx() != 64 || b.Dy() != 48 {
		t.Fatalf("irDefault bounds = %dx%d, want 64x48", b.Dx(), b.Dy())
	}
	if !bytes.Equal(gotIRDefault.Pix, gotDefault.Pix) {
		t.Fatal("NewImageRenderer with default options differs from RenderImage default")
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 64, Height: 48})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	camAnamorphic, ok := built.ActiveCamera(float32(64) * 2.0 / float32(48))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	wantAnamorphic, err := ir.Render(camAnamorphic)
	if err != nil {
		t.Fatalf("ir.Render(camAnamorphic): %v", err)
	}
	if !bytes.Equal(gotDefault.Pix, wantAnamorphic.Pix) {
		t.Fatal("RenderImage default output differs from explicit camera with aspect = w*pixelAspect/h")
	}

	// Explicit PixelAspect: 1.0 overrides the scene's pixelAspect: 2.0 and changes the horizontal framing.
	gotSquare, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 64, Height: 48, PixelAspect: 1.0})
	if err != nil {
		t.Fatalf("RenderImage square override: %v", err)
	}
	if bytes.Equal(gotDefault.Pix, gotSquare.Pix) {
		t.Fatal("pixelAspect 2.0 and pixelAspect 1.0 produced identical images")
	}

	// Explicit Width/Height overrides SceneDoc.Render.Resolution while preserving SceneDoc.Render.PixelAspect.
	gotSmall, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 40, Height: 30})
	if err != nil {
		t.Fatalf("RenderImage size override: %v", err)
	}
	if b := gotSmall.Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Fatalf("size override bounds = %dx%d, want 40x30", b.Dx(), b.Dy())
	}
	irSmall, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 40, Height: 30})
	if err != nil {
		t.Fatalf("NewImageRenderer small: %v", err)
	}
	defer irSmall.Close()
	camSmall, ok := built.ActiveCamera(float32(40) * 2.0 / float32(30))
	if !ok {
		t.Fatal("ActiveCamera small returned none")
	}
	wantSmall, err := irSmall.Render(camSmall)
	if err != nil {
		t.Fatalf("irSmall.Render: %v", err)
	}
	if !bytes.Equal(gotSmall.Pix, wantSmall.Pix) {
		t.Fatal("size override without PixelAspect override did not preserve scene pixelAspect")
	}

	// Region validation uses the scene's effective resolution when Width/Height are omitted.
	if _, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Region: image.Rect(0, 0, 100, 100)}); err == nil {
		t.Fatal("Region outside scene render.resolution succeeded, want error")
	}

	// Invalid PixelAspect overrides are refused.
	for _, bad := range []float32{-1, float32(math.NaN()), float32(math.Inf(1))} {
		if _, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{PixelAspect: bad}); err == nil {
			t.Errorf("RenderImage accepted PixelAspect=%v", bad)
		}
	}
}

func TestRenderImageOrthoUsesPixelAspect(t *testing.T) {
	doc := renderImageDoc(false)
	doc.Render = &sceneformat.RenderDoc{
		Resolution:  &[2]int{64, 48},
		PixelAspect: sceneformat.Float32(2.0),
	}
	for i := range doc.Layers[0].Objects {
		if doc.Layers[0].Objects[i].ID == "cam_main" {
			doc.Layers[0].Objects[i].Camera = &sceneformat.Camera3DDoc{
				Projection:  sceneformat.ProjectionOrthographic,
				OrthoHeight: sceneformat.Float32(6),
				Current:     true,
			}
		}
	}

	gotDefault, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{})
	if err != nil {
		t.Fatalf("RenderImage ortho default: %v", err)
	}
	if b := gotDefault.Bounds(); b.Dx() != 64 || b.Dy() != 48 {
		t.Fatalf("ortho default size = %dx%d, want 64x48", b.Dx(), b.Dy())
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build ortho: %v", err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{})
	if err != nil {
		t.Fatalf("NewImageRenderer ortho: %v", err)
	}
	defer ir.Close()
	camAnamorphic, ok := built.ActiveCamera(float32(64) * 2.0 / float32(48))
	if !ok {
		t.Fatal("ActiveCamera ortho returned none")
	}
	wantAnamorphic, err := ir.Render(camAnamorphic)
	if err != nil {
		t.Fatalf("ir.Render ortho: %v", err)
	}
	if !bytes.Equal(gotDefault.Pix, wantAnamorphic.Pix) {
		t.Fatal("ortho RenderImage default output differs from explicit camera with aspect = w*pixelAspect/h")
	}

	gotSquare, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{PixelAspect: 1.0})
	if err != nil {
		t.Fatalf("RenderImage ortho square: %v", err)
	}
	if bytes.Equal(gotDefault.Pix, gotSquare.Pix) {
		t.Fatal("ortho pixelAspect 2.0 and pixelAspect 1.0 produced identical images")
	}
}

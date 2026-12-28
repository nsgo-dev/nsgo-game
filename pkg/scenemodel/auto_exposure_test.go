package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

const aeW, aeH = 64, 36

// autoExposureDoc is renderImageDoc lit dimly (bright false) or about 40 times brighter (bright true), with ae as its environment.autoExposure.
func autoExposureDoc(bright bool, ae *sceneformat.AutoExposureDoc) *sceneformat.SceneDoc {
	doc := renderImageDoc(false)
	doc.Environment.Tonemapping = sceneformat.TonemapACES
	doc.Environment.AutoExposure = ae
	sun, ambient, sky := float32(0.25), float32(0.01), "#101830"
	if bright {
		sun, ambient, sky = 10, 0.4, "#a0c0ff"
	}
	doc.Environment.Sky.Color = sky
	doc.Environment.AmbientIntensity = sceneformat.Float32(ambient)
	doc.Layers[0].Objects[0].Light.Intensity = sceneformat.Float32(sun)
	return doc
}

// wideAutoExposure adapts over [-8, 8] EV, wide enough for both autoExposureDoc scenes to reach their targets.
func wideAutoExposure() *sceneformat.AutoExposureDoc {
	return &sceneformat.AutoExposureDoc{MinEV: -8, MaxEV: 8, Speed: 1.5}
}

func TestRenderImageAutoExposureConvergesDarkAndBrightScenes(t *testing.T) {
	opts := scenemodel.RenderImageOptions{Width: aeW, Height: aeH}
	darkFixed := renderImage(t, autoExposureDoc(false, nil), nil, opts)
	brightFixed := renderImage(t, autoExposureDoc(true, nil), nil, opts)
	dark := renderImage(t, autoExposureDoc(false, wideAutoExposure()), nil, opts)
	bright := renderImage(t, autoExposureDoc(true, wideAutoExposure()), nil, opts)

	fixedGap := math.Abs(meanLuma(brightFixed) - meanLuma(darkFixed))
	autoGap := math.Abs(meanLuma(bright) - meanLuma(dark))
	t.Logf("mean luma (of 255) fixed dark %.3f bright %.3f, auto dark %.3f bright %.3f", meanLuma(darkFixed), meanLuma(brightFixed), meanLuma(dark), meanLuma(bright))
	if !(fixedGap >= 75) {
		t.Fatalf("fixed exposure mean luma gap %.3f: the scenes should differ widely without auto exposure", fixedGap)
	}
	if !(autoGap <= 6) {
		t.Errorf("auto exposure mean luma gap %.3f, want at most 6 of 255 (fixed gap %.3f)", autoGap, fixedGap)
	}
	if !(meanLuma(dark) > meanLuma(darkFixed)) || !(meanLuma(bright) < meanLuma(brightFixed)) {
		t.Error("auto exposure should brighten the dark scene and darken the bright one")
	}

	// One call gives a stable frame: repeating it, or rendering through a reused ImageRenderer, gives the same pixels.
	if again := renderImage(t, autoExposureDoc(false, wideAutoExposure()), nil, opts); !bytes.Equal(again.Pix, dark.Pix) {
		t.Error("RenderImage with auto exposure is not deterministic")
	}
	ir, err := scenemodel.NewImageRenderer(buildDoc(t, autoExposureDoc(false, wideAutoExposure()), nil), opts)
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	for i := range 3 {
		frame, err := ir.RenderSceneCamera()
		if err != nil {
			t.Fatalf("RenderSceneCamera: %v", err)
		}
		if !bytes.Equal(frame.Pix, dark.Pix) {
			t.Fatalf("ImageRenderer frame %d differs from RenderImage: each frame should converge on its own", i)
		}
	}
	assertReference(t, gametest.GoldenPath("", "render_image_auto_exposure_dark"), dark)
}

func TestRenderImageAutoExposureDisabledIsUnchanged(t *testing.T) {
	opts := scenemodel.RenderImageOptions{Width: aeW, Height: aeH}
	off := false
	for _, bright := range []bool{false, true} {
		plain := renderImage(t, autoExposureDoc(bright, nil), nil, opts)
		disabled := renderImage(t, autoExposureDoc(bright, &sceneformat.AutoExposureDoc{Enabled: &off, MinEV: -8, MaxEV: 8}), nil, opts)
		if !bytes.Equal(plain.Pix, disabled.Pix) {
			t.Errorf("bright=%v: autoExposure {enabled: false} changed the render", bright)
		}
	}
	// On the HDR path a scene takes for its grade, a disabled block changes nothing either.
	plain := renderImage(t, gradedDoc(reproAdjust()), nil, scenemodel.RenderImageOptions{})
	graded := gradedDoc(reproAdjust())
	graded.Environment.AutoExposure = &sceneformat.AutoExposureDoc{Enabled: &off}
	if got := renderImage(t, graded, nil, scenemodel.RenderImageOptions{}); !bytes.Equal(plain.Pix, got.Pix) {
		t.Error("autoExposure {enabled: false} changed a graded HDR render")
	}
	built := buildDoc(t, autoExposureDoc(false, &sceneformat.AutoExposureDoc{Enabled: &off}), nil)
	if built.Environment.RequiresToneMapPass() {
		t.Error("a disabled autoExposure block should not require a tone map pass")
	}
	if !buildDoc(t, autoExposureDoc(false, wideAutoExposure()), nil).Environment.RequiresToneMapPass() {
		t.Error("an enabled autoExposure block should require a tone map pass")
	}
}

func TestRenderImageAutoExposureRegionUsesFullFrameExposure(t *testing.T) {
	doc := autoExposureDoc(true, wideAutoExposure())
	full := renderImage(t, doc, nil, scenemodel.RenderImageOptions{Width: aeW, Height: aeH})
	// The top-left tile is mostly sky, so metering it alone would expose it differently from the full frame.
	region := image.Rect(0, 0, aeW/2, aeH/3)
	tile := renderImage(t, autoExposureDoc(true, wideAutoExposure()), nil, scenemodel.RenderImageOptions{Width: aeW, Height: aeH, Region: region})
	want := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	for y := range region.Dy() {
		for x := range region.Dx() {
			want.SetRGBA(x, y, full.RGBAAt(region.Min.X+x, region.Min.Y+y))
		}
	}
	if d, x, y := maxChannelDiff(tile, want); d > 1 {
		t.Errorf("region tile differs from the full frame by %d at (%d, %d), want at most 1", d, x, y)
	}
}

// TestPostTargetAutoExposureAdaptsAtSceneSpeed meters two uniform HDR textures through a scene's PostTarget and checks each step against render3d.AutoExposure.AdaptEV with the scene's speed.
func TestPostTargetAutoExposureAdaptsAtSceneSpeed(t *testing.T) {
	built := buildDoc(t, autoExposureDoc(false, wideAutoExposure()), nil)
	if !built.Environment.HasAutoExposure {
		t.Fatal("HasAutoExposure is false")
	}
	cfg := built.Environment.AutoExposure
	const w, h = 16, 16
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("NewPostTarget: %v", err)
	}
	t.Cleanup(func() { _ = post.Close() })
	if !post.HasAutoExposure() || post.ToneMap().AutoExposure != post.AutoExposure() {
		t.Fatal("PostTarget does not own and resolve with an auto exposure pass")
	}

	// uniform returns a w x h RGBA16Float texture whose every channel holds the half-float bits.
	uniform := func(bits uint16) *gpu.Texture {
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{Width: w, Height: h, MipLevels: 1, Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst})
		if err != nil {
			t.Fatalf("CreateTexture: %v", err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		pix := make([]byte, w*h*8)
		for i := 0; i < len(pix); i += 2 {
			pix[i], pix[i+1] = byte(bits), byte(bits>>8)
		}
		dev.WriteTextureMip(tex, 0, 0, pix, w*8)
		return tex
	}
	// 0x251F is about 0.02 and 0x3E00 is 1.5 in IEEE 754 binary16.
	darkTex, brightTex := uniform(0x251F), uniform(0x3E00)
	step := func(src *gpu.Texture, dt float32, converge bool) float32 {
		t.Helper()
		enc := dev.BeginEncoder()
		if converge {
			err = post.ConvergeAutoExposure(enc, src)
		} else {
			err = post.ApplyAutoExposure(enc, src, dt)
		}
		if err != nil {
			t.Fatalf("auto exposure: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		st, err := post.AutoExposure().ReadState(dev)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		return st.EV
	}
	brightEV := step(brightTex, 0, true)
	darkEV := step(darkTex, 0, true)
	if want := cfg.TargetEV(0.02); !(math.Abs(float64(darkEV-want)) <= 0.05) {
		t.Errorf("converged dark EV %v, want about %v", darkEV, want)
	}
	if want := cfg.TargetEV(1.5); !(math.Abs(float64(brightEV-want)) <= 0.05) {
		t.Errorf("converged bright EV %v, want about %v", brightEV, want)
	}
	// Walking from the bright exposure into the dark scene follows the configured speed frame by frame.
	ev := step(brightTex, 0, true)
	for i, dt := range []float32{1.0 / 30, 0.1, 0.25, 0.5} {
		want := cfg.AdaptEV(ev, darkEV, dt)
		got := step(darkTex, dt, false)
		if !(math.Abs(float64(got-want)) <= 0.002) {
			t.Errorf("frame %d (dt %v): EV %v, want %v", i, dt, got, want)
		}
		ev = got
	}
	if !(ev > brightEV) || !(ev < darkEV) {
		t.Errorf("adapted EV %v should lie between %v and %v after 0.88 s at speed %v", ev, brightEV, darkEV, cfg.Speed)
	}
}

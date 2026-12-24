package render3d_test

import (
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestPostComposerHDRSurfaceToneMapThenLDRPass checks that a ColorSpaceAuto tone map followed by a display-referred pass on an HDR surface keeps SDR in the intermediate and encodes only the final write into the destination's color space (#4282).
func TestPostComposerHDRSurfaceToneMapThenLDRPass(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("checks headless software swapchain ColorSpaceAuto adaptation")
	}

	// Every channel stays below the HDR shoulder knee (0.5) so the HDR tone curve equals the SDR one and the SDR intermediate loses nothing but quantization.
	inColor := math3d.Vec3{X: 0.45, Y: 0.2, Z: 0.08}
	cases := []struct {
		name   string
		reqCS  gpu.ColorSpace
		wantCS render3d.ColorSpace
		ldrFmt gpu.TextureFormat
		tol    float64
	}{
		{"scRGB/RGBA8Unorm", gpu.ColorSpaceExtendedLinearSRGB, render3d.ColorSpaceExtendedLinearSRGB, gpu.FormatRGBA8Unorm, 0.01},
		{"scRGB/RGBA16Float", gpu.ColorSpaceExtendedLinearSRGB, render3d.ColorSpaceExtendedLinearSRGB, gpu.FormatRGBA16Float, 0.005},
		{"PQ/RGBA8Unorm", gpu.ColorSpaceHDR10PQ, render3d.ColorSpaceHDR10PQ, gpu.FormatRGBA8Unorm, 6.0 / 1023.0},
		{"PQ/RGBA16Float", gpu.ColorSpaceHDR10PQ, render3d.ColorSpaceHDR10PQ, gpu.FormatRGBA16Float, 3.0 / 1023.0},
		{"HLG/RGBA16Float", gpu.ColorSpaceHDR10HLG, render3d.ColorSpaceHDR10HLG, gpu.FormatRGBA16Float, 3.0 / 1023.0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const w, h = 16, 16
			opts := render3d.ToneMapOptions{Operator: render3d.ToneMapACES, Exposure: 1, PaperWhiteNits: 203, MaxLuminanceNits: 1000}
			var (
				surfFmt   gpu.TextureFormat
				surfCS    gpu.ColorSpace
				pixel     [4]float32
				renderErr error
				ready     bool
			)
			nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:     "post-hdr-" + tc.name,
					ColorSpace: tc.reqCS,
					Style:      core.Style{FlexGrow: 1},
					OnReady: func(dev *gpu.Device) {
						ready = true
						surfFmt, surfCS = dev.SurfaceFormat(), dev.SurfaceColorSpace()
						renderErr = renderToneMapThenFXAA(cx, dev, w, h, inColor, opts, tc.ldrFmt, surfFmt, &pixel)
					},
				})
			}, nsgotest.Size(w, h))

			if !ready {
				t.Fatal("device never became ready")
			}
			if renderErr != nil {
				t.Fatalf("render: %v", renderErr)
			}
			if surfCS != tc.reqCS {
				t.Fatalf("SurfaceColorSpace() = %v, want %v", surfCS, tc.reqCS)
			}
			want := opts
			want.OutputColorSpace = tc.wantCS
			wantPx := render3d.ApplyToneMap(inColor, want)
			got := [3]float32{pixel[0], pixel[1], pixel[2]}
			for i, wv := range [3]float32{wantPx.X, wantPx.Y, wantPx.Z} {
				if d := float64(got[i] - wv); !(d <= tc.tol) || !(d >= -tc.tol) {
					t.Fatalf("%s output on %v = %v, want %v encoded for %v (tol %.4f)", tc.name, surfFmt, got, wantPx, tc.wantCS, tc.tol)
				}
			}
		})
	}
}

func renderToneMapThenFXAA(cx *core.Scope, dev *gpu.Device, w, h uint32, color math3d.Vec3, opts render3d.ToneMapOptions, ldrFmt, dstFmt gpu.TextureFormat, out *[4]float32) error {
	scene, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "post.hdr.scene",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureRenderAttachment,
	})
	if err != nil {
		return err
	}
	texels := make([]byte, 0, w*h*8)
	for range w * h {
		for _, v := range [4]float32{color.X, color.Y, color.Z, 1} {
			texels = binary.LittleEndian.AppendUint16(texels, float32ToHalf(v))
		}
	}
	dev.WriteTextureMip(scene, 0, 0, texels, w*8)

	dst, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "post.hdr.dst",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    dstFmt,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
	})
	if err != nil {
		return err
	}
	composer, err := render3d.NewPostComposer(cx, dev, render3d.PostComposerOptions{
		Width:        w,
		Height:       h,
		HDRFormat:    gpu.FormatRGBA16Float,
		LDRFormat:    ldrFmt,
		OutputFormat: dstFmt,
	})
	if err != nil {
		return err
	}
	tm, err := render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{TargetFormat: ldrFmt})
	if err != nil {
		return err
	}
	fxaa, err := render3d.NewFXAAPass(cx, dev, render3d.FXAAPassDesc{TargetFormat: ldrFmt})
	if err != nil {
		return err
	}
	if err := composer.AddPass(render3d.NewToneMapPostPass(tm, opts)); err != nil {
		return err
	}
	if err := composer.AddPass(render3d.NewFXAAPostPass(fxaa)); err != nil {
		return err
	}

	enc := dev.BeginEncoder()
	composer.BeginFrame()
	if err := composer.Execute(dev, enc, render3d.PostFrameInputs{SceneColor: scene, DstColor: dst}); err != nil {
		return err
	}
	dev.Submit(enc.Finish())

	var readErr error
	dev.ReadTexture(dst, gpu.TextureRegion{Width: w, Height: h}, func(px []byte, err error) {
		if err != nil {
			readErr = err
			return
		}
		switch dstFmt {
		case gpu.FormatRGBA16Float:
			*out = decodeRGBA16FloatPixel(px, int(w/2), int(h/2), int(w))
		case gpu.FormatRGB10A2Unorm:
			*out = decodeRGB10A2Pixel(px, int(w/2), int(h/2), int(w))
		default:
			off := (int(h/2)*int(w) + int(w/2)) * 4
			*out = [4]float32{float32(px[off]) / 255, float32(px[off+1]) / 255, float32(px[off+2]) / 255, float32(px[off+3]) / 255}
		}
	})
	return readErr
}

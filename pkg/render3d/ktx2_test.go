package render3d_test

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// encodeKTX2 encodes img as game assets does, with filter under the filter key unless it is empty.
func encodeKTX2(t *testing.T, img image.Image, format ktx2.Format, mipmaps, srgb bool, filter string) []byte {
	t.Helper()
	opts := ktx2.Options{Format: format, Mipmaps: mipmaps, SRGB: srgb}
	if filter != "" {
		opts.KVD = map[string]string{importsettings.FilterKey: filter}
	}
	data, err := ktx2.Encode(img, opts)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestKTX2FilterKeyIsTheImportSettingsKey(t *testing.T) {
	if render3d.KTX2FilterKey != importsettings.FilterKey {
		t.Fatalf("KTX2FilterKey = %q, importsettings.FilterKey = %q", render3d.KTX2FilterKey, importsettings.FilterKey)
	}
}

func TestKTX2Sampler(t *testing.T) {
	img := fourColorImage()
	base := render3d.SamplerLinearRepeat()
	base.MaxAnisotropy = 8
	base.Label = "kept"

	got, err := render3d.KTX2Sampler(encodeKTX2(t, img, ktx2.FormatRGBA8, false, false, "nearest"), base)
	if err != nil {
		t.Fatal(err)
	}
	want := render3d.SamplerNearestRepeat()
	want.Label = "kept"
	if got != want {
		t.Fatalf("nearest: %+v, want %+v", got, want)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("nearest sampler is invalid: %v", err)
	}

	got, err = render3d.KTX2Sampler(encodeKTX2(t, img, ktx2.FormatRGBA8, false, false, "linear"), render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatal(err)
	}
	if got != render3d.SamplerLinearClamp() {
		t.Fatalf("linear: %+v, want %+v", got, render3d.SamplerLinearClamp())
	}

	got, err = render3d.KTX2Sampler(encodeKTX2(t, img, ktx2.FormatRGBA8, false, false, ""), base)
	if err != nil || got != base {
		t.Fatalf("no filter: %+v, %v; want base unchanged", got, err)
	}

	for name, data := range map[string][]byte{
		"unknown filter": encodeKTX2(t, img, ktx2.FormatRGBA8, false, false, "cubic"),
		"not KTX2":       []byte("not a texture at all, but long enough to hold a header of eighty bytes or so ......"),
		"truncated":      encodeKTX2(t, img, ktx2.FormatRGBA8, false, false, "nearest")[:40],
	} {
		if _, err := render3d.KTX2Sampler(data, base); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("%s: error %v, want ErrInvalidTexture", name, err)
		}
	}
}

// drawKTX2 loads data with LoadKTX2 on dev and draws it over the whole size x size target, sampled through the sampler LoadKTX2 returns.
func drawKTX2(t *testing.T, sr *gpu.SoftwareRenderer, data []byte) (*render3d.GPUTexture, *image.RGBA) {
	t.Helper()
	dev := sr.Device()
	layout, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	pipe := clipTexturedPipeline(t, nil, dev, layout, "fs_main", gpu.FormatUndefined)
	tex, opts, err := render3d.LoadKTX2(nil, dev, data, render3d.KTX2Upload{Label: "ktx2", Sampler: render3d.SamplerLinearClamp()})
	if err != nil {
		t.Fatalf("LoadKTX2: %v", err)
	}
	samp, err := render3d.NewGPUSampler(nil, dev, opts)
	if err != nil {
		t.Fatal(err)
	}
	bg, err := render3d.BindTexture(nil, dev, layout, tex, samp)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-1, -1, 1, 1, 0, 0, 1, 1), render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	gm.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	return tex, sr.Image()
}

// TestLoadKTX2DrawsWithItsFilter holds what an image's filter setting is for: the same texture draws sharp with nearest and blended with linear.
func TestLoadKTX2DrawsWithItsFilter(t *testing.T) {
	const size = 32
	for _, tc := range []struct {
		filter string
		sharp  bool
	}{{"nearest", true}, {"linear", false}} {
		t.Run(tc.filter, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, encodeKTX2(t, fourColorImage(), ktx2.FormatRGBA8, false, false, tc.filter))
			if tex.Format() != gpu.FormatRGBA8Unorm || tex.Width() != 2 || tex.MipLevels() != 1 {
				t.Fatalf("texture = %s %dx%d, %d levels", tex.Format(), tex.Width(), tex.Height(), tex.MipLevels())
			}
			// Just off the center, nearest picks one texel and linear blends all four.
			c := img.RGBAAt(size/2-2, size/2-2)
			pure := func(v uint8) bool { return v < 8 || v > 247 }
			if sharp := pure(c.R) && pure(c.G) && pure(c.B); sharp != tc.sharp {
				t.Fatalf("pixel near the center = %v; sharp %v, want %v", c, sharp, tc.sharp)
			}
		})
	}
}

func TestLoadKTX2CompressedNativeOrDecoded(t *testing.T) {
	const size = 16
	solid := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for i := range solid.Pix {
		solid.Pix[i] = []uint8{40, 160, 220, 255}[i%4]
	}
	noCompression := func() *gpu.SoftwareRenderer {
		f := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
		features := f.Device().Features()
		f.Close()
		features.TextureCompressionBC, features.TextureCompressionETC2, features.TextureCompressionASTC = false, false, false
		return gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(features)})
	}
	for _, tc := range []struct {
		name   string
		format ktx2.Format
		srgb   bool
		sr     func() *gpu.SoftwareRenderer
		want   gpu.TextureFormat
		color  color.RGBA
	}{
		{"bc1 native", ktx2.FormatBC1, false, func() *gpu.SoftwareRenderer { return gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined) }, gpu.FormatBC1RGBAUnorm, color.RGBA{R: 40, G: 160, B: 220, A: 255}},
		{"bc3 native srgb", ktx2.FormatBC3, true, func() *gpu.SoftwareRenderer { return gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined) }, gpu.FormatBC3RGBAUnormSRGB, color.RGBA{R: 5, G: 91, B: 181, A: 255}},
		{"etc2 native", ktx2.FormatETC2, false, func() *gpu.SoftwareRenderer { return gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined) }, gpu.FormatETC2RGB8Unorm, color.RGBA{R: 40, G: 160, B: 220, A: 255}},
		{"etc2 native srgb", ktx2.FormatETC2, true, func() *gpu.SoftwareRenderer { return gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined) }, gpu.FormatETC2RGB8UnormSRGB, color.RGBA{R: 5, G: 91, B: 181, A: 255}},
		{"bc1 decoded", ktx2.FormatBC1, false, noCompression, gpu.FormatRGBA8Unorm, color.RGBA{R: 40, G: 160, B: 220, A: 255}},
		{"etc2 decoded", ktx2.FormatETC2, false, noCompression, gpu.FormatRGBA8Unorm, color.RGBA{R: 40, G: 160, B: 220, A: 255}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := tc.sr()
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, encodeKTX2(t, solid, tc.format, true, tc.srgb, "nearest"))
			if tex.Format() != tc.want || tex.MipLevels() != 4 || tex.SRGB() != tc.srgb {
				t.Fatalf("texture = %s with %d levels, sRGB %v; want %s with 4 levels", tex.Format(), tex.MipLevels(), tex.SRGB(), tc.want)
			}
			// Block compression is lossy, so the color is compared within a few steps.
			got := img.RGBAAt(size/2, size/2)
			near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 10 }
			if !near(got.R, tc.color.R) || !near(got.G, tc.color.G) || !near(got.B, tc.color.B) {
				t.Fatalf("center = %v, want about %v", got, tc.color)
			}
		})
	}
}

func TestLoadKTX2Refuses(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	good := encodeKTX2(t, fourColorImage(), ktx2.FormatRGBA8, false, false, "")
	// BC1 without alpha samples its punch-through texels as opaque black, which an RGBA BC1 upload would draw transparent, so it is refused.
	bc1RGB := encodeKTX2(t, fourColorImage(), ktx2.FormatBC1, false, false, "")
	binary.LittleEndian.PutUint32(bc1RGB[12:16], 131)
	for name, data := range map[string][]byte{
		"bc1 rgb":   bc1RGB,
		"empty":     nil,
		"truncated": good[:len(good)-2],
		"filter":    encodeKTX2(t, fourColorImage(), ktx2.FormatRGBA8, false, false, "smooth"),
	} {
		if _, _, err := render3d.LoadKTX2(nil, sr.Device(), data, render3d.KTX2Upload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("%s: error %v, want ErrInvalidTexture", name, err)
		}
	}
	if _, _, err := render3d.LoadKTX2(nil, nil, good, render3d.KTX2Upload{}); !errors.As(err, new(gpu.Error)) {
		t.Errorf("nil device: error %v, want a gpu.Error", err)
	}
	// A linear float 2D file has no upload path: decoding it to RGBA8 would clamp its range and, forced to sRGB, darken it.
	for _, format := range []ktx2.Format{ktx2.FormatRGBA16F, ktx2.FormatRGBA32F} {
		img := ktx2.NewFloatImage(4, 4)
		for i := range img.Pix {
			img.Pix[i] = 0.5
		}
		data, err := ktx2.EncodeFloat([]*ktx2.FloatImage{img}, ktx2.FloatOptions{Format: format})
		if err != nil {
			t.Fatalf("EncodeFloat %s: %v", format, err)
		}
		for _, cs := range []render3d.KTX2ColorSpace{render3d.KTX2ColorSpaceAuto, render3d.KTX2ColorSpaceSRGB} {
			if _, _, err := render3d.LoadKTX2(nil, sr.Device(), data, render3d.KTX2Upload{ColorSpace: cs}); !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Errorf("LoadKTX2 %s (color space %d): error %v, want ErrInvalidTexture", format, cs, err)
			}
			if _, err := render3d.StartLoadKTX2(nil, sr.Device(), data, render3d.KTX2Upload{ColorSpace: cs}); !errors.Is(err, render3d.ErrInvalidTexture) {
				t.Errorf("StartLoadKTX2 %s (color space %d): error %v, want ErrInvalidTexture", format, cs, err)
			}
		}
	}
}

// quadrantImage is a size x size image with a different solid color in each quadrant, so every 4x4 block of it is one color and every block codec keeps the colors within a step or two.
func quadrantImage(size int, alpha uint8) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	colors := [4]color.NRGBA{{R: 230, G: 30, B: 30, A: alpha}, {R: 30, G: 200, B: 40, A: alpha}, {R: 40, G: 60, B: 220, A: alpha}, {R: 240, G: 220, B: 30, A: alpha}}
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, colors[(y/(size/2))*2+x/(size/2)])
		}
	}
	return img
}

// features returns the software renderer's default features with only the named block compression families on.
func features(bc, etc2, astc bool) gpu.Features {
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	f := sr.Device().Features()
	sr.Close()
	f.TextureCompressionBC, f.TextureCompressionETC2, f.TextureCompressionASTC = bc, etc2, astc
	return f
}

// assertSameQuadrants checks that got shows the four quadrant colors of want, within tol per channel, at each quadrant's center.
func assertSameQuadrants(t *testing.T, got, want *image.RGBA, tol uint8) {
	t.Helper()
	b := want.Bounds()
	for _, p := range []image.Point{{b.Dx() / 4, b.Dy() / 4}, {3 * b.Dx() / 4, b.Dy() / 4}, {b.Dx() / 4, 3 * b.Dy() / 4}, {3 * b.Dx() / 4, 3 * b.Dy() / 4}} {
		g, w := got.RGBAAt(p.X, p.Y), want.RGBAAt(p.X, p.Y)
		near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= tol }
		if !near(g.R, w.R) || !near(g.G, w.G) || !near(g.B, w.B) || !near(g.A, w.A) {
			t.Errorf("pixel %v = %v, want about %v", p, g, w)
		}
	}
}

// TestLoadKTX2TranscodesUASTC holds what UASTC is for: one file draws on a BC, an ETC2, an ASTC and an uncompressed device, transcoded to the best block format each supports.
func TestLoadKTX2TranscodesUASTC(t *testing.T) {
	const size = 32
	ref := func(srgb bool) *image.RGBA {
		sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
		t.Cleanup(sr.Close)
		_, img := drawKTX2(t, sr, encodeKTX2(t, quadrantImage(16, 255), ktx2.FormatRGBA8, false, srgb, "nearest"))
		return img
	}
	linear, srgb := ref(false), ref(true)
	for _, tc := range []struct {
		name     string
		features gpu.Features
		srgb     bool
		alpha    uint8
		want     gpu.TextureFormat
	}{
		{"bc opaque", features(true, false, false), false, 255, gpu.FormatBC7RGBAUnorm},
		{"bc srgb", features(true, false, false), true, 255, gpu.FormatBC7RGBAUnormSRGB},
		{"etc2 opaque", features(false, true, false), false, 255, gpu.FormatETC2RGB8Unorm},
		{"etc2 alpha", features(false, true, false), false, 200, gpu.FormatETC2RGBA8Unorm},
		{"etc2 srgb", features(false, true, false), true, 255, gpu.FormatETC2RGB8UnormSRGB},
		{"astc opaque", features(false, false, true), false, 255, gpu.FormatASTC4x4Unorm},
		{"astc srgb", features(false, false, true), true, 255, gpu.FormatASTC4x4UnormSRGB},
		{"none decoded", features(false, false, false), false, 255, gpu.FormatRGBA8Unorm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(tc.features)})
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, encodeKTX2(t, quadrantImage(16, tc.alpha), ktx2.FormatUASTC, true, tc.srgb, "nearest"))
			if tex.Format() != tc.want || tex.MipLevels() != 5 {
				t.Fatalf("texture = %s with %d levels, want %s with 5", tex.Format(), tex.MipLevels(), tc.want)
			}
			if tc.alpha == 255 {
				want, tol := linear, uint8(4)
				if tc.srgb {
					want = srgb
				}
				if tc.srgb && tc.want == gpu.FormatETC2RGB8UnormSRGB {
					// ETC2's block error lands in sRGB space, and decoding to linear about doubles it for bright channels.
					tol = 8
				}
				assertSameQuadrants(t, img, want, tol)
			}
		})
	}
}

func TestLoadKTX2BlockFormatsNativeOrDecoded(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	_, want := drawKTX2(t, sr, encodeKTX2(t, quadrantImage(16, 255), ktx2.FormatRGBA8, false, false, "nearest"))
	for _, tc := range []struct {
		format ktx2.Format
		native gpu.TextureFormat
		f      gpu.Features
	}{
		{ktx2.FormatBC7, gpu.FormatBC7RGBAUnorm, features(true, false, false)},
		{ktx2.FormatETC2RGBA, gpu.FormatETC2RGBA8Unorm, features(false, true, false)},
		{ktx2.FormatASTC4x4, gpu.FormatASTC4x4Unorm, features(false, false, true)},
	} {
		data := encodeKTX2(t, quadrantImage(16, 255), tc.format, true, false, "nearest")
		t.Run(string(tc.format)+" native", func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(tc.f)})
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, data)
			if tex.Format() != tc.native {
				t.Fatalf("texture = %s, want %s", tex.Format(), tc.native)
			}
			assertSameQuadrants(t, img, want, 4)
		})
		t.Run(string(tc.format)+" decoded", func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(features(false, false, false))})
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, data)
			if tex.Format() != gpu.FormatRGBA8Unorm {
				t.Fatalf("texture = %s, want RGBA8", tex.Format())
			}
			assertSameQuadrants(t, img, want, 4)
		})
	}
}

func TestLoadKTX2ForceRGBA8OddSizeAndZLIB(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	uastc := encodeKTX2(t, quadrantImage(16, 255), ktx2.FormatUASTC, true, false, "")
	if tex, _, err := render3d.LoadKTX2(nil, dev, uastc, render3d.KTX2Upload{ForceRGBA8: true}); err != nil || tex.Format() != gpu.FormatRGBA8Unorm {
		t.Fatalf("ForceRGBA8: texture %v, error %v; want RGBA8", tex.Format(), err)
	}
	odd := encodeKTX2(t, image.NewNRGBA(image.Rect(0, 0, 13, 7)), ktx2.FormatUASTC, true, false, "")
	if tex, _, err := render3d.LoadKTX2(nil, dev, odd, render3d.KTX2Upload{}); err != nil || tex.Format() != gpu.FormatRGBA8Unorm || tex.MipLevels() != 4 {
		t.Fatalf("13x7 UASTC: texture %v, error %v; want RGBA8 with 4 levels", tex, err)
	}
	zlib, err := ktx2.Encode(quadrantImage(16, 255), ktx2.Options{Format: ktx2.FormatUASTC, Mipmaps: true, Supercompression: ktx2.SupercompressionZLIB})
	if err != nil {
		t.Fatal(err)
	}
	if tex, _, err := render3d.LoadKTX2(nil, dev, zlib, render3d.KTX2Upload{}); err != nil || tex.Format() != gpu.FormatBC7RGBAUnorm || tex.MipLevels() != 5 {
		t.Fatalf("ZLIB UASTC: texture %v, error %v; want BC7 with 5 levels", tex, err)
	}
}

func readRefFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "ktx2", "testdata", "ref", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestLoadKTX2TranscodesETC1S verifies that a real basisu BasisLZ/ETC1S KTX2 file loads and draws
// on BC, ETC2, ASTC, and uncompressed devices, including sRGB and alpha-slice ETC1S textures.
func TestLoadKTX2TranscodesETC1S(t *testing.T) {
	const size = 32
	srRef := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(srRef.Close)
	_, wantQuad := drawKTX2(t, srRef, encodeKTX2(t, quadrantImage(16, 255), ktx2.FormatRGBA8, false, false, "nearest"))

	quadETC1S := readRefFixture(t, "etc1s_quad_linear.ktx2")
	for _, tc := range []struct {
		name     string
		features gpu.Features
		want     gpu.TextureFormat
	}{
		{"bc", features(true, false, false), gpu.FormatBC7RGBAUnorm},
		{"etc2", features(false, true, false), gpu.FormatETC2RGB8Unorm},
		{"astc", features(false, false, true), gpu.FormatASTC4x4Unorm},
		{"uncompressed", features(false, false, false), gpu.FormatRGBA8Unorm},
	} {
		t.Run("quad_"+tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(tc.features)})
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, quadETC1S)
			if tex.Format() != tc.want || tex.MipLevels() != 5 {
				t.Fatalf("texture = %s with %d levels, want %s with 5", tex.Format(), tex.MipLevels(), tc.want)
			}
			assertSameQuadrants(t, img, wantQuad, 6)
		})
	}

	// Also verify basisu sRGB opaque and sRGB alpha-slice ETC1S textures across all profiles.
	for _, tc := range []struct {
		name     string
		fixture  string
		features gpu.Features
		want     gpu.TextureFormat
	}{
		{"opaque_srgb_bc", "etc1s_opaque_srgb.ktx2", features(true, false, false), gpu.FormatBC7RGBAUnormSRGB},
		{"opaque_srgb_etc2", "etc1s_opaque_srgb.ktx2", features(false, true, false), gpu.FormatETC2RGB8UnormSRGB},
		{"opaque_srgb_astc", "etc1s_opaque_srgb.ktx2", features(false, false, true), gpu.FormatASTC4x4UnormSRGB},
		{"opaque_srgb_uncompressed", "etc1s_opaque_srgb.ktx2", features(false, false, false), gpu.FormatRGBA8UnormSRGB},
		{"alpha_srgb_bc", "etc1s_alpha_srgb.ktx2", features(true, false, false), gpu.FormatBC7RGBAUnormSRGB},
		{"alpha_srgb_etc2", "etc1s_alpha_srgb.ktx2", features(false, true, false), gpu.FormatETC2RGBA8UnormSRGB},
		{"alpha_srgb_astc", "etc1s_alpha_srgb.ktx2", features(false, false, true), gpu.FormatASTC4x4UnormSRGB},
		{"alpha_srgb_uncompressed", "etc1s_alpha_srgb.ktx2", features(false, false, false), gpu.FormatRGBA8UnormSRGB},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(tc.features)})
			t.Cleanup(sr.Close)
			tex, _, err := render3d.LoadKTX2(nil, sr.Device(), readRefFixture(t, tc.fixture), render3d.KTX2Upload{Label: tc.name})
			if err != nil {
				t.Fatalf("LoadKTX2(%s): %v", tc.fixture, err)
			}
			if tex.Format() != tc.want || tex.Width() != 32 || tex.Height() != 32 || tex.MipLevels() != 6 {
				t.Fatalf("texture = %s %dx%d %d mips, want %s 32x32 6 mips", tex.Format(), tex.Width(), tex.Height(), tex.MipLevels(), tc.want)
			}
		})
	}
}

// TestLoadKTX2AstcencOnNonASTCDevice verifies that multi-partition, dual-plane astcenc ASTC 4x4 KTX2 files
// decode on the CPU and load cleanly on a device without ASTC support.
func TestLoadKTX2AstcencOnNonASTCDevice(t *testing.T) {
	const size = 32
	for _, tc := range []struct {
		name    string
		fixture string
		want    gpu.TextureFormat
		srgb    bool
	}{
		{"opaque_linear", "astc4x4_opaque_linear.ktx2", gpu.FormatRGBA8Unorm, false},
		{"alpha_srgb", "astc4x4_alpha_srgb.ktx2", gpu.FormatRGBA8UnormSRGB, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRendererFromConfig(size, size, gpu.SoftwareRendererConfig{Features: new(features(false, false, false))})
			t.Cleanup(sr.Close)
			tex, img := drawKTX2(t, sr, readRefFixture(t, tc.fixture))
			if tex.Format() != tc.want || tex.SRGB() != tc.srgb || tex.Width() != 32 || tex.Height() != 32 {
				t.Fatalf("texture = %s sRGB=%v %dx%d, want %s sRGB=%v 32x32", tex.Format(), tex.SRGB(), tex.Width(), tex.Height(), tc.want, tc.srgb)
			}
			// Top-left 8x8 of astc4x4_opaque_linear is solid {42, 187, 99, 255}; verify it actually rendered.
			if !tc.srgb {
				got := img.RGBAAt(4, 4)
				near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= 2 }
				if !near(got.R, 42) || !near(got.G, 187) || !near(got.B, 99) {
					t.Fatalf("top-left pixel = %v, want about {42 187 99 255}", got)
				}
			}
		})
	}
}

func TestStartLoadKTX2IncrementalAndAssetsGroup(t *testing.T) {
	// 128x128 UASTC has 1024 blocks in mip 0, requiring multiple incremental steps when budget=0.
	data := encodeKTX2(t, quadrantImage(128, 255), ktx2.FormatUASTC, true, false, "nearest")

	t.Run("stepped loader matches LoadKTX2", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
		t.Cleanup(sr.Close)
		dev := sr.Device()

		loader, err := render3d.StartLoadKTX2(nil, dev, data, render3d.KTX2Upload{
			Label:   "stepped",
			Sampler: render3d.SamplerLinearClamp(),
		})
		if err != nil {
			t.Fatalf("StartLoadKTX2: %v", err)
		}
		if _, _, err := loader.Texture(); err == nil {
			t.Fatal("Texture() succeeded before Step completed")
		}
		steps := 0
		prevProg := -1.0
		for {
			done := loader.Step(0)
			steps++
			p := loader.Progress()
			if !(p >= prevProg) || !(p >= 0) || !(p <= 1) {
				t.Fatalf("step %d: invalid progress %v (prev %v)", steps, p, prevProg)
			}
			prevProg = p
			if done {
				break
			}
			if steps > 1000 {
				t.Fatal("KTX2Loader did not finish")
			}
		}
		if steps < 5 {
			t.Fatalf("expected >= 5 incremental steps on 128x128 UASTC, got %d", steps)
		}
		tex, samp, err := loader.Texture()
		if err != nil {
			t.Fatalf("Texture(): %v", err)
		}
		defer tex.Close()
		if tex.Format() != gpu.FormatBC7RGBAUnorm || tex.Width() != 128 || tex.MipLevels() != 8 {
			t.Fatalf("loaded %s %dx%d %d mips, want BC7 128x128 8 mips", tex.Format(), tex.Width(), tex.Height(), tex.MipLevels())
		}
		if samp.MinFilter != gpu.FilterNearest {
			t.Fatalf("sampler filter = %v, want nearest", samp.MinFilter)
		}
	})

	t.Run("assets.Group AddStepped loads KTX2 incrementally", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(features(false, false, true))})
		t.Cleanup(sr.Close)
		dev := sr.Device()

		var grp *assets.Group
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr := assets.NewManager(cx,
				assets.WithStepBudget(0),
				assets.WithReadAsset(func(_ context.Context, _ string) ([]byte, error) {
					return data, nil
				}),
			)
			grp = mgr.Group("scene").AddStepped("albedo", "asset:albedo.ktx2", func(_ context.Context, raw []byte) (assets.Stepper, error) {
				return render3d.StartLoadKTX2(cx, dev, raw, render3d.KTX2Upload{
					Label:   "albedo",
					Sampler: render3d.SamplerLinearRepeat(),
				})
			}, func(v any) {
				if a, ok := v.(*render3d.KTX2Asset); ok && a.Texture != nil {
					_ = a.Texture.Close()
				}
			})
			grp.Load(nil)
			return core.View{}
		})

		app.WaitUntil(3*time.Second, func() bool { return grp.Done() })
		if err := grp.Err(); err != nil {
			t.Fatalf("group load error: %v", err)
		}
		rawVal, ok := grp.Get("albedo")
		if !ok {
			t.Fatal("albedo missing from group")
		}
		asset, ok := rawVal.(*render3d.KTX2Asset)
		if !ok || asset.Texture == nil {
			t.Fatalf("unexpected asset %T", rawVal)
		}
		if asset.Texture.Format() != gpu.FormatASTC4x4Unorm {
			t.Fatalf("format = %s, want ASTC4x4Unorm", asset.Texture.Format())
		}
		if asset.Sampler.MinFilter != gpu.FilterNearest {
			t.Fatalf("sampler filter = %v, want nearest", asset.Sampler.MinFilter)
		}
	})

	t.Run("loader Close lifecycle and idempotency", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
		t.Cleanup(sr.Close)
		dev := sr.Device()

		// Close before completion -> Step returns true, Texture/Result report closed, second Close is no-op.
		l1, err := render3d.StartLoadKTX2(nil, dev, data, render3d.KTX2Upload{Label: "cancel"})
		if err != nil {
			t.Fatalf("StartLoadKTX2: %v", err)
		}
		_ = l1.Step(0)
		if err := l1.Close(); err != nil {
			t.Fatalf("first Close: %v", err)
		}
		if err := l1.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if !l1.Step(0) {
			t.Fatal("Step after Close should return true")
		}
		if _, _, err := l1.Texture(); err == nil {
			t.Fatal("Texture after Close should error")
		}

		// Close after completion without claiming releases the uploaded texture cleanly.
		l2, err := render3d.StartLoadKTX2(nil, dev, data, render3d.KTX2Upload{Label: "unclaimed"})
		if err != nil {
			t.Fatalf("StartLoadKTX2: %v", err)
		}
		for !l2.Step(time.Second) {
		}
		if err := l2.Close(); err != nil {
			t.Fatalf("Close unclaimed: %v", err)
		}
		if _, err := l2.Result(); err == nil {
			t.Fatal("Result after Close should error")
		}
	})
}

func TestLoadKTX2ColorSpaceOverrideAndGLTFBasisU(t *testing.T) {
	img := quadrantImage(16, 255)
	linearData := encodeKTX2(t, img, ktx2.FormatUASTC, true, false, "")
	srgbData := encodeKTX2(t, img, ktx2.FormatUASTC, true, true, "")

	t.Run("ColorSpace override in LoadKTX2 and StartLoadKTX2", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
		t.Cleanup(sr.Close)
		dev := sr.Device()

		texSRGB, _, err := render3d.LoadKTX2(nil, dev, linearData, render3d.KTX2Upload{
			Label:      "force-srgb",
			ColorSpace: render3d.KTX2ColorSpaceSRGB,
		})
		if err != nil {
			t.Fatalf("LoadKTX2(SRGB): %v", err)
		}
		defer texSRGB.Close()
		if !texSRGB.SRGB() || texSRGB.Format() != gpu.FormatBC7RGBAUnormSRGB {
			t.Fatalf("forced sRGB format = %s (srgb=%v), want BC7RGBAUnormSRGB", texSRGB.Format(), texSRGB.SRGB())
		}

		texLinear, _, err := render3d.LoadKTX2(nil, dev, srgbData, render3d.KTX2Upload{
			Label:      "force-linear",
			ColorSpace: render3d.KTX2ColorSpaceLinear,
		})
		if err != nil {
			t.Fatalf("LoadKTX2(Linear): %v", err)
		}
		defer texLinear.Close()
		if texLinear.SRGB() || texLinear.Format() != gpu.FormatBC7RGBAUnorm {
			t.Fatalf("forced linear format = %s (srgb=%v), want BC7RGBAUnorm", texLinear.Format(), texLinear.SRGB())
		}

		loader, err := render3d.StartLoadKTX2(nil, dev, linearData, render3d.KTX2Upload{
			Label:      "stepped-srgb",
			ColorSpace: render3d.KTX2ColorSpaceSRGB,
		})
		if err != nil {
			t.Fatalf("StartLoadKTX2: %v", err)
		}
		defer loader.Close()
		for !loader.Step(time.Second) {
		}
		stex, _, err := loader.Texture()
		if err != nil {
			t.Fatalf("loader.Texture: %v", err)
		}
		defer stex.Close()
		if !stex.SRGB() {
			t.Fatalf("StartLoadKTX2 forced sRGB format = %s, want sRGB", stex.Format())
		}

		if _, _, err := render3d.LoadKTX2(nil, dev, linearData, render3d.KTX2Upload{ColorSpace: render3d.KTX2ColorSpace(99)}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("invalid ColorSpace error = %v, want ErrInvalidTexture", err)
		}
	})

	t.Run("UploadGLTFMaterials and UploadGLTFUnlitMaterial with KHR_texture_basisu", func(t *testing.T) {
		uri0 := "data:image/ktx2;base64," + base64.StdEncoding.EncodeToString(srgbData)
		uri1 := "data:image/ktx2;base64," + base64.StdEncoding.EncodeToString(linearData)
		src := []byte(`{
			"asset":{"version":"2.0"},
			"extensionsUsed":["KHR_texture_basisu","KHR_materials_unlit"],
			"extensionsRequired":["KHR_texture_basisu"],
			"images":[
				{"name":"albedo","uri":"` + uri0 + `","mimeType":"image/ktx2"},
				{"name":"normal","uri":"` + uri1 + `","mimeType":"image/ktx2"}
			],
			"textures":[
				{"extensions":{"KHR_texture_basisu":{"source":0}}},
				{"extensions":{"KHR_texture_basisu":{"source":1}}}
			],
			"materials":[
				{
					"name":"PBRBasis",
					"pbrMetallicRoughness":{
						"baseColorTexture":{"index":0},
						"metallicRoughnessTexture":{"index":1}
					},
					"normalTexture":{"index":1},
					"emissiveTexture":{"index":0}
				},
				{
					"name":"UnlitBasis",
					"pbrMetallicRoughness":{"baseColorTexture":{"index":0}},
					"extensions":{"KHR_materials_unlit":{}}
				}
			]
		}`)
		doc, err := gltf.Load(src, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(features(true, false, false))})
		t.Cleanup(sr.Close)
		dev := sr.Device()
		defs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatal(err)
		}
		defer defs.Close()

		set, err := render3d.UploadGLTFMaterials(nil, dev, defs, doc, render3d.GLTFMaterialUpload{Label: "basisu"})
		if err != nil {
			t.Fatalf("UploadGLTFMaterials: %v", err)
		}
		defer set.Close()

		info, ok := set.Info(0)
		if !ok {
			t.Fatal("Info(0) missing")
		}
		if !info.BaseColor.Present || !info.BaseColor.Texture.SRGB() {
			t.Fatalf("BaseColor texture = %v (srgb=%v), want present sRGB", info.BaseColor.Texture, info.BaseColor.Texture.SRGB())
		}
		if !info.Emissive.Present || !info.Emissive.Texture.SRGB() {
			t.Fatalf("Emissive texture = %v, want present sRGB", info.Emissive.Texture)
		}
		if !info.Normal.Present || info.Normal.Texture.SRGB() {
			t.Fatalf("Normal texture = %v (srgb=%v), want present linear", info.Normal.Texture, info.Normal.Texture.SRGB())
		}
		if !info.MetallicRoughness.Present || info.MetallicRoughness.Texture.SRGB() {
			t.Fatalf("MetallicRoughness texture = %v (srgb=%v), want present linear", info.MetallicRoughness.Texture, info.MetallicRoughness.Texture.SRGB())
		}

		unlitMat, err := render3d.UploadGLTFUnlitMaterial(nil, dev, defs, doc, 1, render3d.GLTFMaterialUpload{Label: "unlit-basisu"})
		if err != nil {
			t.Fatalf("UploadGLTFUnlitMaterial: %v", err)
		}
		defer unlitMat.Close()
		if unlitMat.ByteSize() == 0 {
			t.Fatal("UploadGLTFUnlitMaterial ByteSize = 0")
		}
	})
}

func FuzzLoadKTX2(f *testing.F) {
	for _, format := range []ktx2.Format{ktx2.FormatUASTC, ktx2.FormatBC7, ktx2.FormatASTC4x4} {
		data, err := ktx2.Encode(quadrantImage(8, 255), ktx2.Options{Format: format, Mipmaps: true})
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	for _, name := range []string{"etc1s_quad_linear.ktx2", "astc4x4_opaque_linear.ktx2"} {
		if raw, err := os.ReadFile(filepath.Join("..", "ktx2", "testdata", "ref", name)); err == nil {
			f.Add(raw)
		}
	}
	f.Add([]byte{})
	f.Add(ktx2.Identifier[:])
	sr := gpu.NewSoftwareRendererFromConfig(4, 4, gpu.SoftwareRendererConfig{Features: new(features(false, false, false))})
	f.Cleanup(sr.Close)
	f.Fuzz(func(t *testing.T, data []byte) {
		tex, _, err := render3d.LoadKTX2(nil, sr.Device(), data, render3d.KTX2Upload{})
		if err != nil {
			if !errors.Is(err, render3d.ErrInvalidTexture) && !errors.As(err, new(gpu.Error)) {
				t.Fatalf("error %v wraps neither ErrInvalidTexture nor a gpu.Error", err)
			}
			return
		}
		_ = tex.Close()
	})
}

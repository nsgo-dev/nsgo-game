package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// dataRenderer is the part of gpu.SoftwareRenderer and gpu.HardwareRenderer the data texture tests drive.
type dataRenderer interface {
	Device() *gpu.Device
	WaitIdle()
	LastError() error
}

// dataTextureRenderers returns the software renderer and, when the host has one, the hardware renderer.
func dataTextureRenderers(t *testing.T) map[string]dataRenderer {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	out := map[string]dataRenderer{"software": sr}
	if hw, err := gpu.NewHardwareRenderer(4, 4, gpu.FormatUndefined); err == nil {
		t.Cleanup(hw.Close)
		out["hardware"] = hw
	} else {
		t.Logf("no hardware renderer: %v", err)
	}
	return out
}

// sampleDataWGSL writes the texel a full-screen quad samples from data at each pixel, unchanged, so a float target holds exactly what the shader read.
const sampleDataWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(data, data_sampler, in.uv);
}
`

// fullScreenQuad covers clip space with UVs running left to right and top to bottom.
func fullScreenQuad() render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0.5}, {X: 1, Y: -1, Z: 0.5}, {X: 1, Y: 1, Z: 0.5}, {X: -1, Y: 1, Z: 0.5}},
		Normals:   []math3d.Vec3{n, n, n, n},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
}

// shaderReadback draws tex through a custom WGSL material into a w x h target of format and returns the RGBA samples the shader wrote, row by row.
func shaderReadback(t *testing.T, r dataRenderer, tex *render3d.GPUTexture, w, h int, format gpu.TextureFormat) [][4]float32 {
	t.Helper()
	dev := r.Device()
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer samp.Close()
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:       "data",
		Language:    render3d.ShaderWGSL,
		Source:      sampleDataWGSL,
		Params:      []render3d.ShaderParamDesc{{Name: "data", Kind: render3d.ParamTexture}},
		ColorFormat: format,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	defer mat.Close()
	if err := mat.SetTexture("data", tex, samp); err != nil {
		t.Fatalf("SetTexture: %v", err)
	}
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	quad, err := render3d.UploadMesh(nil, dev, fullScreenQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer quad.Close()
	target, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "target",
		Dimension: gpu.Dim2D,
		Width:     uint32(w),
		Height:    uint32(h),
		MipLevels: 1,
		Format:    format,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture(target): %v", err)
	}
	defer target.Close()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: target, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.Transparent}},
	})
	mat.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	var raw []byte
	var readErr error
	dev.ReadTexture(target, gpu.TextureRegion{Width: uint32(w), Height: uint32(h)}, func(b []byte, err error) {
		raw, readErr = append([]byte(nil), b...), err
	})
	r.WaitIdle()
	if err := r.LastError(); err != nil {
		t.Fatalf("device: %v", err)
	}
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	out := make([][4]float32, w*h)
	for i := range out {
		for c := range 4 {
			switch format {
			case gpu.FormatRGBA16Float:
				out[i][c] = render3d.HalfToFloat32(binary.LittleEndian.Uint16(raw[i*8+c*2:]))
			case gpu.FormatRGBA32Float:
				out[i][c] = math.Float32frombits(binary.LittleEndian.Uint32(raw[i*16+c*4:]))
			default:
				t.Fatalf("unsupported target format %s", format)
			}
		}
	}
	return out
}

// TestSixteenBitGradientReachesShaderWithMoreThan256Levels uploads a 512-texel 16-bit gradient through PixelBufferFromImage and checks that a custom shader reads 512 distinct, increasing levels on every available backend, where an 8-bit upload would give at most 256.
func TestSixteenBitGradientReachesShaderWithMoreThan256Levels(t *testing.T) {
	const w = 512
	grad := image.NewNRGBA64(image.Rect(0, 0, w, 1))
	for x := range w {
		v := uint16(x * 0xffff / (w - 1))
		grad.SetNRGBA64(x, 0, color.NRGBA64{R: v, G: 0xffff - v, B: v / 2, A: 0xffff})
	}
	buf, err := render3d.PixelBufferFromImage(grad)
	if err != nil {
		t.Fatalf("PixelBufferFromImage: %v", err)
	}
	if buf.Format != gpu.FormatRGBA32Float {
		t.Fatalf("buffer format = %s, want RGBA32Float", buf.Format)
	}
	for name, r := range dataTextureRenderers(t) {
		t.Run(name, func(t *testing.T) {
			dev := r.Device()
			tex, err := render3d.UploadTexturePixels(nil, dev, buf, render3d.TextureUpload{Label: "gradient"})
			if err != nil {
				t.Fatalf("UploadTexturePixels: %v", err)
			}
			defer tex.Close()
			if tex.RequestedFormat() != gpu.FormatRGBA32Float {
				t.Errorf("RequestedFormat = %s, want RGBA32Float", tex.RequestedFormat())
			}
			if want := gpu.FormatRGBA32Float; !dev.SupportsFormat(want) {
				want = gpu.FormatRGBA16Float
				if tex.Format() != want {
					t.Errorf("Format = %s on a device without RGBA32Float, want the %s fallback", tex.Format(), want)
				}
			} else if tex.Format() != want {
				t.Errorf("Format = %s, want %s", tex.Format(), want)
			}
			got := shaderReadback(t, r, tex, w, 1, gpu.FormatRGBA16Float)
			levels := map[float32]bool{}
			for x, px := range got {
				levels[px[0]] = true
				if x > 0 && !(px[0] > got[x-1][0]) {
					t.Fatalf("level %d = %v does not increase from %v", x, px[0], got[x-1][0])
				}
				// The image rounds down to 16 bits, and a GPU may round down again to the target's half float, whose steps are 1/2048 near one.
				if want := float32(x) / (w - 1); !(math.Abs(float64(px[0]-want)) <= 1.0/2048+1.0/0xffff) {
					t.Fatalf("texel %d red = %v, want %v", x, px[0], want)
				}
			}
			if len(levels) <= 256 {
				t.Fatalf("shader read %d distinct levels, want more than 256", len(levels))
			}
		})
	}
}

// TestFloatTextureReachesCustomShaderUnchanged checks that negative and above-1 samples of a float texture reach a custom WGSL shader exactly: in float32 on the software GPU, and as the half floats every backend stores.
func TestFloatTextureReachesCustomShaderUnchanged(t *testing.T) {
	// Every value is exact in half precision, so the RGBA16Float fallback keeps it too.
	halfExact := [][4]float32{{-3.5, 2.25, 1000.5, -0.125}, {0, -1, 1.5, 65504}, {-65504, 0.5, 3, 7.75}}
	img := render3d.NewFloatImage(image.Rect(0, 0, len(halfExact), 1))
	for x, px := range halfExact {
		copy(img.Pix[img.PixOffset(x, 0):], px[:])
	}
	for name, r := range dataTextureRenderers(t) {
		t.Run(name, func(t *testing.T) {
			tex, err := render3d.UploadTexture(nil, r.Device(), img, render3d.TextureUpload{Precision: render3d.TexturePrecisionFloat})
			if err != nil {
				t.Fatalf("UploadTexture: %v", err)
			}
			defer tex.Close()
			got := shaderReadback(t, r, tex, len(halfExact), 1, gpu.FormatRGBA16Float)
			for x, want := range halfExact {
				if got[x] != want {
					t.Errorf("texel %d = %v, want %v", x, got[x], want)
				}
			}
		})
	}

	t.Run("software float32", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
		defer sr.Close()
		exact := [][4]float32{{-1.0001, 1.0001, 123456.78, -1e-7}, {0.1, -0.2, 2.5e9, 1}}
		pix := make([]byte, len(exact)*16)
		for i, px := range exact {
			for c, v := range px {
				binary.LittleEndian.PutUint32(pix[i*16+c*4:], math.Float32bits(v))
			}
		}
		tex, err := render3d.UploadTexturePixels(nil, sr.Device(), render3d.PixelBuffer{Width: len(exact), Height: 1, Format: gpu.FormatRGBA32Float, Pixels: pix}, render3d.TextureUpload{})
		if err != nil {
			t.Fatalf("UploadTexturePixels: %v", err)
		}
		defer tex.Close()
		got := shaderReadback(t, sr, tex, len(exact), 1, gpu.FormatRGBA32Float)
		for x, want := range exact {
			if got[x] != want {
				t.Errorf("texel %d = %v, want %v", x, got[x], want)
			}
		}
	})
}

// TestPixelBufferFromImageKeepsSixteenBits checks the exact float values PixelBufferFromImage produces for each 16-bit image type and a FloatImage sub-image, and that PixelBufferFromImageRGBA8 still rounds them to the RGBA8 bytes draw.Draw produces.
func TestPixelBufferFromImageKeepsSixteenBits(t *testing.T) {
	f32 := func(buf render3d.PixelBuffer, i int) float32 {
		return math.Float32frombits(binary.LittleEndian.Uint32(buf.Pixels[i*4:]))
	}

	nrgba := image.NewNRGBA64(image.Rect(0, 0, 3, 2))
	nrgba.SetNRGBA64(1, 1, color.NRGBA64{R: 1, G: 0x8000, B: 0xfffe, A: 0x0101})
	sub := nrgba.SubImage(image.Rect(1, 1, 3, 2))
	buf, err := render3d.PixelBufferFromImage(sub)
	if err != nil {
		t.Fatalf("NRGBA64: %v", err)
	}
	if buf.Format != gpu.FormatRGBA32Float || buf.Width != 2 || buf.Height != 1 || buf.Stride != 32 || buf.Validate() != nil {
		t.Fatalf("NRGBA64 buffer = %s %dx%d stride %d", buf.Format, buf.Width, buf.Height, buf.Stride)
	}
	for c, v := range []uint16{1, 0x8000, 0xfffe, 0x0101} {
		if got, want := f32(buf, c), float32(float64(v)/0xffff); got != want {
			t.Errorf("NRGBA64 channel %d = %v, want %v", c, got, want)
		}
	}
	for c := range 4 {
		if got := f32(buf, 4+c); got != 0 {
			t.Errorf("NRGBA64 second pixel channel %d = %v, want 0", c, got)
		}
	}

	premul := image.NewRGBA64(image.Rect(0, 0, 3, 1))
	premul.SetRGBA64(0, 0, color.RGBA64{R: 0x4000, G: 0x2000, B: 0, A: 0x8000})
	premul.SetRGBA64(1, 0, color.RGBA64{R: 0x1234, G: 0x5678, B: 0x9abc, A: 0xffff})
	premul.SetRGBA64(2, 0, color.RGBA64{R: 7, G: 7, B: 7, A: 0})
	buf, err = render3d.PixelBufferFromImage(premul)
	if err != nil {
		t.Fatalf("RGBA64: %v", err)
	}
	want := []float32{0.5, 0.25, 0, float32(float64(0x8000) / 0xffff), float32(float64(0x1234) / 0xffff), float32(float64(0x5678) / 0xffff), float32(float64(0x9abc) / 0xffff), 1, 0, 0, 0, 0}
	for i, w := range want {
		if got := f32(buf, i); got != w {
			t.Errorf("RGBA64 sample %d = %v, want %v", i, got, w)
		}
	}

	gray := image.NewGray16(image.Rect(0, 0, 2, 1))
	gray.SetGray16(1, 0, color.Gray16{Y: 0x0102})
	buf, err = render3d.PixelBufferFromImage(gray)
	if err != nil {
		t.Fatalf("Gray16: %v", err)
	}
	if buf.Format != gpu.FormatR32Float || buf.Stride != 8 || buf.BytesPerPixel() != 4 {
		t.Fatalf("Gray16 buffer = %s stride %d", buf.Format, buf.Stride)
	}
	if got, w := f32(buf, 1), float32(float64(0x0102)/0xffff); got != w || f32(buf, 0) != 0 {
		t.Errorf("Gray16 = [%v %v], want [0 %v]", f32(buf, 0), got, w)
	}

	fimg := render3d.NewFloatImage(image.Rect(-1, -1, 2, 1))
	copy(fimg.Pix[fimg.PixOffset(0, 0):], []float32{-2.5, 3, 0.25, 7})
	buf, err = render3d.PixelBufferFromImage(fimg.SubImage(image.Rect(0, 0, 1, 1)))
	if err != nil {
		t.Fatalf("FloatImage: %v", err)
	}
	if buf.Format != gpu.FormatRGBA32Float || buf.Width != 1 || buf.Height != 1 {
		t.Fatalf("FloatImage buffer = %s %dx%d", buf.Format, buf.Width, buf.Height)
	}
	for i, w := range []float32{-2.5, 3, 0.25, 7} {
		if got := f32(buf, i); got != w {
			t.Errorf("FloatImage sample %d = %v, want %v", i, got, w)
		}
	}
	if got := fimg.At(0, 0); got != (color.NRGBA64{R: 0, G: 0xffff, B: 0x4000, A: 0xffff}) {
		t.Errorf("FloatImage.At = %v, want the samples clamped to [0, 1]", got)
	}
	if got := fimg.At(5, 5); got != (color.NRGBA64{}) {
		t.Errorf("FloatImage.At outside = %v, want transparent", got)
	}

	// Every other image keeps the 8-bit conversion, and PixelBufferFromImageRGBA8 rounds 16-bit images as draw.Draw does.
	for _, img := range []image.Image{fourColorImage(), image.NewGray(image.Rect(0, 0, 3, 3)), premul, nrgba, gray} {
		b := img.Bounds()
		ref := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(ref, ref.Rect, img, b.Min, draw.Src)
		got, err := render3d.PixelBufferFromImageRGBA8(img)
		if err != nil {
			t.Fatalf("PixelBufferFromImageRGBA8(%T): %v", img, err)
		}
		if got.Format != gpu.FormatRGBA8Unorm || !bytes.Equal(got.Pixels, ref.Pix) {
			t.Errorf("PixelBufferFromImageRGBA8(%T) differs from draw.Draw", img)
		}
		if _, ok := img.(*image.NRGBA); ok {
			if full, _ := render3d.PixelBufferFromImage(img); !bytes.Equal(full.Pixels, got.Pixels) || full.Format != got.Format {
				t.Errorf("PixelBufferFromImage(%T) differs from PixelBufferFromImageRGBA8", img)
			}
		}
	}
}

// TestFloatTextureFallsBackAndMipmapsInFloat uploads float buffers to a software device without extended formats: R32Float falls back to RGBA16Float sampled as (r, 0, 0, 1), the mip chain averages in float, and updates in the requested format are converted.
func TestFloatTextureFallsBackAndMipmapsInFloat(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(4, 4, gpu.SoftwareRendererConfig{Features: &gpu.Features{}})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	if dev.SupportsFormat(gpu.FormatR32Float) {
		t.Fatal("device without ExtendedFormats supports R32Float")
	}
	r32 := func(vals ...float32) render3d.PixelBuffer {
		pix := make([]byte, len(vals)*4)
		for i, v := range vals {
			binary.LittleEndian.PutUint32(pix[i*4:], math.Float32bits(v))
		}
		return render3d.PixelBuffer{Width: 2, Height: len(vals) / 2, Format: gpu.FormatR32Float, Pixels: pix}
	}
	tex, err := render3d.UploadTexturePixels(nil, dev, r32(-4, 2, 6, 0.5), render3d.TextureUpload{Mipmaps: true})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	if tex.Format() != gpu.FormatRGBA16Float || tex.RequestedFormat() != gpu.FormatR32Float || tex.MipLevels() != 2 {
		t.Fatalf("texture = %s (requested %s) with %d levels, want RGBA16Float (requested R32Float) with 2", tex.Format(), tex.RequestedFormat(), tex.MipLevels())
	}
	if tex.ByteSize() != 4*8+8 {
		t.Errorf("ByteSize = %d, want %d", tex.ByteSize(), 4*8+8)
	}
	halves := func(raw []byte) []float32 {
		out := make([]float32, len(raw)/2)
		for i := range out {
			out[i] = render3d.HalfToFloat32(binary.LittleEndian.Uint16(raw[i*2:]))
		}
		return out
	}
	wantBase := []float32{-4, 0, 0, 1, 2, 0, 0, 1, 6, 0, 0, 1, 0.5, 0, 0, 1}
	if got := halves(readTextureSync(t, dev, sr, tex.Texture(), 0)); !floatsEqual(got, wantBase) {
		t.Errorf("level 0 = %v, want %v", got, wantBase)
	}
	if got, want := halves(readTextureSync(t, dev, sr, tex.Texture(), 1)), []float32{1.125, 0, 0, 1}; !floatsEqual(got, want) {
		t.Errorf("level 1 = %v, want the float average %v", got, want)
	}

	if err := tex.UpdatePixels(dev, r32(1, 2, 3, 5)); err != nil {
		t.Fatalf("UpdatePixels(R32Float): %v", err)
	}
	if got, want := halves(readTextureSync(t, dev, sr, tex.Texture(), 1)), []float32{2.75, 0, 0, 1}; !floatsEqual(got, want) {
		t.Errorf("updated level 1 = %v, want %v", got, want)
	}
	g16 := image.NewGray16(image.Rect(0, 0, 2, 2))
	g16.SetGray16(1, 1, color.Gray16{Y: 0xffff})
	if err := tex.UpdateImage(dev, g16); err != nil {
		t.Fatalf("UpdateImage(Gray16): %v", err)
	}
	if got, want := halves(readTextureSync(t, dev, sr, tex.Texture(), 0)), []float32{0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 1, 0, 0, 1}; !floatsEqual(got, want) {
		t.Errorf("UpdateImage level 0 = %v, want %v", got, want)
	}
	if err := tex.UpdatePixels(dev, render3d.PixelBuffer{Width: 2, Height: 2, Pixels: make([]byte, 16)}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("UpdatePixels(RGBA8) on a float texture = %v, want ErrInvalidTexture", err)
	}
}

// TestFloatTextureRegionAndMipWritesAfterFallback checks that GPU mipmaps, region, sub-image and single-mip updates, and caller-supplied mip chains store R32Float data in the RGBA16Float texture a device without R32Float falls back to, as UploadTexturePixels does.
func TestFloatTextureRegionAndMipWritesAfterFallback(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(4, 4, gpu.SoftwareRendererConfig{Features: &gpu.Features{MipmapGeneration: true}})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r32 := func(w int, vals ...float32) render3d.PixelBuffer {
		pix := make([]byte, len(vals)*4)
		for i, v := range vals {
			binary.LittleEndian.PutUint32(pix[i*4:], math.Float32bits(v))
		}
		return render3d.PixelBuffer{Width: w, Height: len(vals) / w, Format: gpu.FormatR32Float, Pixels: pix}
	}
	level := func(tex *render3d.GPUTexture, mip uint32) []float32 {
		raw := readTextureSync(t, dev, sr, tex.Texture(), mip)
		out := make([]float32, len(raw)/2)
		for i := range out {
			out[i] = render3d.HalfToFloat32(binary.LittleEndian.Uint16(raw[i*2:]))
		}
		return out
	}
	// red returns RGBA texels holding vals in red, as the GPU samples R32Float.
	red := func(vals ...float32) []float32 {
		out := make([]float32, 0, len(vals)*4)
		for _, v := range vals {
			out = append(out, v, 0, 0, 1)
		}
		return out
	}
	expect := func(what string, tex *render3d.GPUTexture, mip uint32, want []float32) {
		t.Helper()
		if got := level(tex, mip); !floatsEqual(got, want) {
			t.Errorf("%s: level %d = %v, want %v", what, mip, got, want)
		}
	}

	tex, err := render3d.UploadTexturePixels(nil, dev, r32(2, -4, 2, 6, 0.5), render3d.TextureUpload{GPUMipmaps: true})
	if err != nil {
		t.Fatalf("UploadTexturePixels(GPUMipmaps): %v", err)
	}
	if tex.Format() != gpu.FormatRGBA16Float || tex.RequestedFormat() != gpu.FormatR32Float || tex.MipLevels() != 2 {
		t.Fatalf("texture = %s (requested %s) with %d levels, want RGBA16Float (requested R32Float) with 2", tex.Format(), tex.RequestedFormat(), tex.MipLevels())
	}
	expect("GPU mipmaps", tex, 0, red(-4, 2, 6, 0.5))
	expect("GPU mipmaps", tex, 1, red(1.125))

	if err := tex.UpdateRegion(dev, 1, 0, r32(1, 3)); err != nil {
		t.Fatalf("UpdateRegion(R32Float): %v", err)
	}
	expect("UpdateRegion", tex, 0, red(-4, 3, 6, 0.5))
	expect("UpdateRegion", tex, 1, red(1.375))

	one := image.NewGray16(image.Rect(0, 0, 1, 1))
	one.SetGray16(0, 0, color.Gray16{Y: 0xffff})
	if err := tex.UpdateSubImage(dev, 0, 1, one); err != nil {
		t.Fatalf("UpdateSubImage(Gray16): %v", err)
	}
	expect("UpdateSubImage", tex, 0, red(-4, 3, 1, 0.5))

	if err := tex.UpdateMip(dev, 1, r32(1, -7)); err != nil {
		t.Fatalf("UpdateMip(R32Float): %v", err)
	}
	expect("UpdateMip", tex, 1, red(-7))

	rgba32 := render3d.PixelBuffer{Width: 1, Height: 1, Format: gpu.FormatRGBA32Float, Pixels: make([]byte, 16)}
	if err := tex.UpdateRegion(dev, 0, 0, rgba32); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("UpdateRegion(RGBA32Float) on an R32Float texture = %v, want ErrInvalidTexture", err)
	}

	chain, err := render3d.UploadTextureMips(nil, dev, []render3d.PixelBuffer{r32(2, 1, 2, 3, 4), r32(1, 10)}, render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTextureMips(R32Float): %v", err)
	}
	if chain.Format() != gpu.FormatRGBA16Float || chain.RequestedFormat() != gpu.FormatR32Float {
		t.Fatalf("UploadTextureMips = %s (requested %s), want RGBA16Float (requested R32Float)", chain.Format(), chain.RequestedFormat())
	}
	expect("UploadTextureMips", chain, 0, red(1, 2, 3, 4))
	expect("UploadTextureMips", chain, 1, red(10))
	if _, err := render3d.UploadTextureMips(nil, dev, []render3d.PixelBuffer{r32(2, 1, 2, 3, 4)}, render3d.TextureUpload{Projector: true}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("UploadTextureMips float projector = %v, want ErrInvalidTexture", err)
	}
}

// TestVirtualTileProviderConvertsSixteenBitImagesToRGBA8 checks that a virtual texture built from a 16-bit image holds the texels of that image at 8 bits, since its tiles are RGBA8.
func TestVirtualTileProviderConvertsSixteenBitImagesToRGBA8(t *testing.T) {
	wide := image.NewNRGBA64(image.Rect(0, 0, 8, 8))
	for i := range wide.Pix {
		wide.Pix[i] = byte(i * 37)
	}
	narrow := image.NewNRGBA(wide.Bounds())
	draw.Draw(narrow, narrow.Rect, wide, image.Point{}, draw.Src)
	tile := func(img image.Image) []byte {
		t.Helper()
		p, err := render3d.NewImageVirtualTileProvider(img, 8, false)
		if err != nil {
			t.Fatalf("NewImageVirtualTileProvider(%T): %v", img, err)
		}
		dst := make([]byte, 8*8*4)
		if err := p.ReadTile(0, 0, 0, 8, 0, dst); err != nil {
			t.Fatalf("ReadTile(%T): %v", img, err)
		}
		return dst
	}
	if !bytes.Equal(tile(wide), tile(narrow)) {
		t.Error("tile of a 16-bit image differs from the tile of the same image at 8 bits")
	}
}

func floatsEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestTexturePrecisionSelectsImageUpload checks which format UploadTexture gives a 16-bit image at each precision, that 8-bit images stay RGBA8 at every precision, and the errors for an unknown precision, sRGB float data and float projectors.
func TestTexturePrecisionSelectsImageUpload(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	wide := image.NewNRGBA64(image.Rect(0, 0, 4, 4))
	wide.SetNRGBA64(1, 2, color.NRGBA64{R: 0x0102, G: 0xfffe, B: 0x8001, A: 0xffff})
	for _, tc := range []struct {
		img       image.Image
		precision render3d.TexturePrecision
		want      gpu.TextureFormat
	}{
		{wide, render3d.TexturePrecision8, gpu.FormatRGBA8Unorm},
		{wide, render3d.TexturePrecisionHalf, gpu.FormatRGBA16Float},
		{wide, render3d.TexturePrecisionFloat, gpu.FormatRGBA32Float},
		{image.NewGray16(image.Rect(0, 0, 4, 4)), render3d.TexturePrecisionFloat, gpu.FormatR32Float},
		{image.NewGray16(image.Rect(0, 0, 4, 4)), render3d.TexturePrecisionHalf, gpu.FormatRGBA16Float},
		{fourColorImage(), render3d.TexturePrecisionFloat, gpu.FormatRGBA8Unorm},
		{fourColorImage(), render3d.TexturePrecisionHalf, gpu.FormatRGBA8Unorm},
	} {
		tex, err := render3d.UploadTexture(nil, dev, tc.img, render3d.TextureUpload{Precision: tc.precision, Mipmaps: true})
		if err != nil {
			t.Fatalf("UploadTexture(%T, %s): %v", tc.img, tc.precision, err)
		}
		if tex.Format() != tc.want || tex.RequestedFormat() != tc.want {
			t.Errorf("UploadTexture(%T, %s) = %s (requested %s), want %s", tc.img, tc.precision, tex.Format(), tex.RequestedFormat(), tc.want)
		}
		if err := tex.UpdateImage(dev, tc.img); err != nil {
			t.Errorf("UpdateImage(%T) at %s: %v", tc.img, tc.precision, err)
		}
		_ = tex.Close()
	}

	half, err := render3d.UploadTexture(nil, dev, wide, render3d.TextureUpload{Precision: render3d.TexturePrecisionHalf})
	if err != nil {
		t.Fatalf("UploadTexture(half): %v", err)
	}
	px := readTextureSync(t, dev, sr, half.Texture(), 0)[(2*4+1)*8:]
	for c, v := range []uint16{0x0102, 0xfffe, 0x8001, 0xffff} {
		got := render3d.HalfToFloat32(binary.LittleEndian.Uint16(px[c*2:]))
		if want := float64(v) / 0xffff; !(math.Abs(float64(got)-want) <= want/2048) {
			t.Errorf("half channel %d = %v, want %v within half precision", c, got, want)
		}
	}

	if _, err := render3d.UploadTexture(nil, dev, wide, render3d.TextureUpload{Precision: 9}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("unknown precision = %v, want ErrInvalidTexture", err)
	}
	if _, err := render3d.UploadTexture(nil, dev, wide, render3d.TextureUpload{Precision: render3d.TexturePrecisionFloat, SRGB: true}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("sRGB float = %v, want ErrInvalidTexture", err)
	}
	if _, err := render3d.UploadTexture(nil, dev, wide, render3d.TextureUpload{SRGB: true}); err != nil {
		t.Errorf("sRGB 16-bit image at 8-bit precision: %v", err)
	}
	if _, err := render3d.UploadTexture(nil, dev, wide, render3d.TextureUpload{Precision: render3d.TexturePrecisionHalf, Projector: true}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("float projector = %v, want ErrInvalidTexture", err)
	}
	if got := render3d.TexturePrecisionHalf.String(); got != "half" {
		t.Errorf("String = %q, want half", got)
	}
}

// encodeTestEXR writes an uncompressed scanline OpenEXR file holding chans (each a full plane of FLOAT samples), in the alphabetical channel order OpenEXR requires.
func encodeTestEXR(w, h int, names []string, planes [][]float32) []byte {
	var b bytes.Buffer
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.Write([]byte{0x76, 0x2f, 0x31, 0x01})
	le(uint32(2))
	var ch bytes.Buffer
	for _, n := range names {
		ch.WriteString(n)
		ch.WriteByte(0)
		_ = binary.Write(&ch, binary.LittleEndian, []int32{2, 0, 1, 1})
	}
	ch.WriteByte(0)
	attr := func(name, typ string, v []byte) {
		b.WriteString(name + "\x00" + typ + "\x00")
		le(int32(len(v)))
		b.Write(v)
	}
	attr("channels", "chlist", ch.Bytes())
	attr("compression", "compression", []byte{0})
	var win bytes.Buffer
	_ = binary.Write(&win, binary.LittleEndian, []int32{0, 0, int32(w - 1), int32(h - 1)})
	attr("dataWindow", "box2i", win.Bytes())
	b.WriteByte(0)
	tableAt := b.Len()
	lineBytes := w * 4 * len(names)
	for y := range h {
		le(uint64(tableAt + h*8 + y*(8+lineBytes)))
	}
	for y := range h {
		le(int32(y))
		le(int32(lineBytes))
		for _, p := range planes {
			le(p[y*w : (y+1)*w])
		}
	}
	return b.Bytes()
}

// TestDecodeEXRImageKeepsDataValues decodes an EXR data texture with negative and large samples and a missing alpha channel, and refuses one with no usable channel or a NaN sample.
func TestDecodeEXRImageKeepsDataValues(t *testing.T) {
	data := encodeTestEXR(2, 2, []string{"B", "G", "R"}, [][]float32{
		{0.5, -0.5, 3, 4},
		{-100, 200, 1e6, -1e-6},
		{-1.25, 2.5, 0, 9},
	})
	img, err := render3d.DecodeEXRImage(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeEXRImage: %v", err)
	}
	want := []float32{-1.25, -100, 0.5, 1, 2.5, 200, -0.5, 1, 0, 1e6, 3, 1, 9, -1e-6, 4, 1}
	if img.Rect != image.Rect(0, 0, 2, 2) || !floatsEqual(img.Pix, want) {
		t.Fatalf("DecodeEXRImage = %v %v, want %v", img.Rect, img.Pix, want)
	}
	buf, err := render3d.PixelBufferFromImage(img)
	if err != nil || buf.Format != gpu.FormatRGBA32Float {
		t.Fatalf("PixelBufferFromImage(EXR) = %s, %v", buf.Format, err)
	}

	alphaOnly, err := render3d.DecodeEXRImage(bytes.NewReader(encodeTestEXR(1, 1, []string{"A"}, [][]float32{{-2}})))
	if err != nil || !floatsEqual(alphaOnly.Pix, []float32{0, 0, 0, -2}) {
		t.Errorf("alpha-only EXR = %v, %v", alphaOnly, err)
	}
	if _, err := render3d.DecodeEXRImage(bytes.NewReader(encodeTestEXR(1, 1, []string{"Z"}, [][]float32{{1}}))); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("depth-only EXR = %v, want ErrInvalidTexture", err)
	}
	nan := float32(math.NaN())
	if _, err := render3d.DecodeEXRImage(bytes.NewReader(encodeTestEXR(1, 1, []string{"R"}, [][]float32{{nan}}))); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("NaN EXR = %v, want ErrInvalidTexture", err)
	}
	// DecodeEXR keeps reading the same file as radiance, clamping negatives to 0.
	hdr, err := render3d.DecodeEXR(bytes.NewReader(data))
	if err != nil || hdr.At(0, 0) != [3]float32{0, 0, 0.5} || hdr.At(1, 1) != [3]float32{9, 0, 4} {
		t.Errorf("DecodeEXR = %v, %v", hdr, err)
	}
}

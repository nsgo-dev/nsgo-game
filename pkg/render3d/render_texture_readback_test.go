package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const rtFlatQuadWGSL = `
struct QuadColor {
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> quad: QuadColor;

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VertexOut {
	var out: VertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return quad.color;
}
`

const rtSample2DWGSL = `
@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var src_samp: sampler;

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VertexOut {
	var out: VertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(src_tex, src_samp, in.uv);
}
`

const rtSample2DLevelWGSL = `
struct LodParams {
	lod: f32,
	pad0: f32,
	pad1: f32,
	pad2: f32,
}

@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var src_samp: sampler;
@group(0) @binding(2) var<uniform> params: LodParams;

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VertexOut {
	var out: VertexOut;
	var x: f32 = -1.0;
	var y: f32 = -1.0;
	if (vid == 1u) {
		x = 3.0;
	} else if (vid == 2u) {
		y = 3.0;
	}
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>((x + 1.0) * 0.5, (1.0 - y) * 0.5);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(src_tex, src_samp, in.uv, params.lod);
}
`

func newFlatColorPipeline(t *testing.T, dev *gpu.Device, format, depthFmt gpu.TextureFormat, samples int) (*gpu.BindGroupLayout, *gpu.Pipeline) {
	t.Helper()
	layout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	mod := gpu.MustCompileWGSL(rtFlatQuadWGSL)
	desc := gpu.PipelineDesc{
		Layouts:     []*gpu.BindGroupLayout{layout},
		Vertex:      gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:    gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:     []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
		SampleCount: samples,
	}
	if depthFmt != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{Format: depthFmt, DepthWrite: false, DepthCompare: gpu.CompareAlways}
	}
	pipe, err := dev.CreatePipeline(nil, desc)
	if err != nil {
		t.Fatalf("CreatePipeline flat: %v", err)
	}
	return layout, pipe
}

func makeFlatColorBG(t *testing.T, dev *gpu.Device, layout *gpu.BindGroupLayout, r, g, b, a float32) (*gpu.Buffer, *gpu.BindGroup) {
	t.Helper()
	buf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  viewportColorBytes(r, g, b, a),
	})
	if err != nil {
		t.Fatalf("CreateBuffer color: %v", err)
	}
	bg, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout:  layout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc color: %v", err)
	}
	return buf, bg
}

func drawFourQuadrants(t *testing.T, dev *gpu.Device, pass *gpu.RenderPass, layout *gpu.BindGroupLayout, pipe *gpu.Pipeline, w, h int, tl, tr, bl, br [4]float32) func() {
	t.Helper()
	halfW, halfH := int32(w/2), int32(h/2)
	type quad struct {
		x, y, qw, qh int32
		col          [4]float32
	}
	quads := []quad{
		{0, 0, halfW, halfH, tl},
		{halfW, 0, int32(w) - halfW, halfH, tr},
		{0, halfH, halfW, int32(h) - halfH, bl},
		{halfW, halfH, int32(w) - halfW, int32(h) - halfH, br},
	}
	var cleanups []func()
	pass.SetPipeline(pipe)
	for _, q := range quads {
		buf, bg := makeFlatColorBG(t, dev, layout, q.col[0], q.col[1], q.col[2], q.col[3])
		cleanups = append(cleanups, func() { _ = bg.Close(); _ = buf.Close() })
		pass.SetScissor(q.x, q.y, q.qw, q.qh)
		pass.SetBindGroup(0, bg)
		pass.Draw(3, 0)
	}
	pass.SetScissor(0, 0, int32(w), int32(h))
	return func() {
		for _, fn := range cleanups {
			fn()
		}
	}
}

func assertNRGBANear(t *testing.T, img *image.NRGBA, x, y int, want color.NRGBA, tol uint8) {
	t.Helper()
	got := img.NRGBAAt(x, y)
	diff := func(a, b uint8) uint8 {
		if a > b {
			return a - b
		}
		return b - a
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol || diff(got.A, want.A) > tol {
		t.Errorf("pixel (%d, %d) = %v, want %v (tol %d)", x, y, got, want, tol)
	}
}

func assertFloat4Near(t *testing.T, pix []float32, w, x, y int, want [4]float32, tol float64) {
	t.Helper()
	off := (y*w + x) * 4
	got := [4]float32{pix[off], pix[off+1], pix[off+2], pix[off+3]}
	for c := range 4 {
		if !(math.Abs(float64(got[c]-want[c])) <= tol) {
			t.Errorf("float pixel (%d, %d) = %v, want %v (tol %g)", x, y, got, want, tol)
			return
		}
	}
}

func TestRenderTextureMipmapsNativeAndShaderFallback(t *testing.T) {
	modes := []struct {
		name      string
		nativeMip bool
	}{
		{"native", true},
		{"shader_fallback", false},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
			feats.MipmapGeneration = mode.nativeMip
			sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
			defer sr.Close()
			dev := sr.Device()

			rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:           "mip_rt_" + mode.name,
				Width:           8,
				Height:          8,
				ColorFormat:     gpu.FormatRGBA8Unorm,
				GenerateMipmaps: true,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture: %v", err)
			}
			defer rt.Close()

			if rt.MipLevels() != 4 || rt.GPUTexture().MipLevels() != 4 {
				t.Fatalf("MipLevels = %d / GPUTexture=%d, want 4", rt.MipLevels(), rt.GPUTexture().MipLevels())
			}
			if rt.Layers() != 1 || rt.GPUTexture().Layers() != 1 {
				t.Fatalf("Layers = %d / GPUTexture=%d, want 1", rt.Layers(), rt.GPUTexture().Layers())
			}
			if mw, mh := rt.MipSize(2); mw != 2 || mh != 2 {
				t.Fatalf("MipSize(2) = %dx%d, want 2x2", mw, mh)
			}

			layout, pipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
			defer pipe.Close()
			defer layout.Close()

			// Render 4 distinct quadrants into mip 0: TL=Red, TR=Green, BL=Blue, BR=White.
			enc := dev.BeginEncoder()
			pass := rt.BeginPass(enc, core.RGB(0x000000))
			cleanup := drawFourQuadrants(t, dev, pass, layout, pipe, 8, 8,
				[4]float32{1, 0, 0, 1},
				[4]float32{0, 1, 0, 1},
				[4]float32{0, 0, 1, 1},
				[4]float32{1, 1, 1, 1},
			)
			pass.End()
			dev.Submit(enc.Finish())
			cleanup()

			if err := rt.GenerateMipmaps(dev); err != nil {
				t.Fatalf("GenerateMipmaps (%s): %v", mode.name, err)
			}
			if err := sr.LastError(); err != nil {
				t.Fatalf("LastError after GenerateMipmaps: %v", err)
			}

			// Verify mip 0 (8x8), mip 1 (4x4), mip 2 (2x2), and mip 3 (1x1).
			mip1, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 1})
			if err != nil {
				t.Fatalf("ReadPixels mip 1: %v", err)
			}
			if mip1.Bounds().Dx() != 4 || mip1.Bounds().Dy() != 4 {
				t.Fatalf("mip 1 bounds = %v, want 4x4", mip1.Bounds())
			}
			assertNRGBANear(t, mip1, 0, 0, color.NRGBA{255, 0, 0, 255}, 1)
			assertNRGBANear(t, mip1, 3, 0, color.NRGBA{0, 255, 0, 255}, 1)
			assertNRGBANear(t, mip1, 0, 3, color.NRGBA{0, 0, 255, 255}, 1)
			assertNRGBANear(t, mip1, 3, 3, color.NRGBA{255, 255, 255, 255}, 1)

			mip2, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 2})
			if err != nil {
				t.Fatalf("ReadPixels mip 2: %v", err)
			}
			if mip2.Bounds().Dx() != 2 || mip2.Bounds().Dy() != 2 {
				t.Fatalf("mip 2 bounds = %v, want 2x2", mip2.Bounds())
			}
			assertNRGBANear(t, mip2, 0, 0, color.NRGBA{255, 0, 0, 255}, 1)
			assertNRGBANear(t, mip2, 1, 0, color.NRGBA{0, 255, 0, 255}, 1)
			assertNRGBANear(t, mip2, 0, 1, color.NRGBA{0, 0, 255, 255}, 1)
			assertNRGBANear(t, mip2, 1, 1, color.NRGBA{255, 255, 255, 255}, 1)

			mip3, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 3})
			if err != nil {
				t.Fatalf("ReadPixels mip 3: %v", err)
			}
			if mip3.Bounds().Dx() != 1 || mip3.Bounds().Dy() != 1 {
				t.Fatalf("mip 3 bounds = %v, want 1x1", mip3.Bounds())
			}
			// Average of (1,0,0), (0,1,0), (0,0,1), (1,1,1) = (0.5, 0.5, 0.5, 1.0) -> (128, 128, 128, 255).
			assertNRGBANear(t, mip3, 0, 0, color.NRGBA{128, 128, 128, 255}, 2)

			// Verify rt.Sampler(dev) uses linear mipmap filtering and minification samples mip > 0 cleanly.
			samp, err := rt.Sampler(dev)
			if err != nil {
				t.Fatalf("rt.Sampler: %v", err)
			}
			if samp.Options().MipmapFilter != gpu.FilterLinear {
				t.Fatalf("rt.Sampler MipmapFilter = %v, want FilterLinear", samp.Options().MipmapFilter)
			}
			sampleLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				},
			})
			if err != nil {
				t.Fatalf("CreateBindGroupLayoutDesc sample: %v", err)
			}
			defer sampleLayout.Close()
			lodData := make([]byte, 16)
			binary.LittleEndian.PutUint32(lodData[0:], math.Float32bits(3.0))
			lodBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: lodData})
			if err != nil {
				t.Fatalf("CreateBuffer lod: %v", err)
			}
			defer lodBuf.Close()
			sampleBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
				Layout: sampleLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: rt.Texture()},
					{Binding: 1, Sampler: samp.Sampler()},
					{Binding: 2, Buffer: lodBuf, Size: 16},
				},
			})
			if err != nil {
				t.Fatalf("CreateBindGroupDesc sample: %v", err)
			}
			defer sampleBG.Close()

			sampleMod := gpu.MustCompileWGSL(rtSample2DLevelWGSL)
			samplePipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Layouts:   []*gpu.BindGroupLayout{sampleLayout},
				Vertex:    gpu.ShaderStage{Module: sampleMod, EntryPoint: "vs_main"},
				Fragment:  gpu.ShaderStage{Module: sampleMod, EntryPoint: "fs_main"},
				Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:   []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
			})
			if err != nil {
				t.Fatalf("CreatePipeline sample: %v", err)
			}
			defer samplePipe.Close()

			outRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 2, Height: 2})
			if err != nil {
				t.Fatalf("NewRenderTexture out: %v", err)
			}
			defer outRT.Close()

			enc2 := dev.BeginEncoder()
			p2 := outRT.BeginPass(enc2, core.RGB(0x000000))
			p2.SetPipeline(samplePipe)
			p2.SetBindGroup(0, sampleBG)
			p2.Draw(3, 0)
			p2.End()
			dev.Submit(enc2.Finish())

			sampled, err := outRT.ReadPixels(dev)
			if err != nil {
				t.Fatalf("ReadPixels sampled mip 3: %v", err)
			}
			assertNRGBANear(t, sampled, 0, 0, color.NRGBA{128, 128, 128, 255}, 2)

			// Resize updates MipLevels automatically when GenerateMipmaps: true and MipLevels: 0.
			resized, err := rt.Resize(dev, 16, 16)
			if err != nil || !resized {
				t.Fatalf("Resize(16,16) = (%v, %v), want (true, nil)", resized, err)
			}
			if rt.MipLevels() != 5 || rt.GPUTexture().MipLevels() != 5 {
				t.Fatalf("MipLevels after resize to 16x16 = %d / %d, want 5", rt.MipLevels(), rt.GPUTexture().MipLevels())
			}
		})
	}
}

func TestRenderTextureArrayLayersAndMipmaps(t *testing.T) {
	modes := []struct {
		name      string
		nativeMip bool
	}{
		{"native", true},
		{"shader_fallback", false},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
			feats.MipmapGeneration = mode.nativeMip
			sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
			defer sr.Close()
			dev := sr.Device()

			rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:           "array_rt_" + mode.name,
				Width:           4,
				Height:          4,
				ColorFormat:     gpu.FormatRGBA8Unorm,
				DepthFormat:     gpu.FormatDepth24Plus,
				Layers:          3,
				GenerateMipmaps: true,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture array: %v", err)
			}
			defer rt.Close()

			if rt.Layers() != 3 || rt.GPUTexture().Layers() != 3 {
				t.Fatalf("Layers = %d / %d, want 3", rt.Layers(), rt.GPUTexture().Layers())
			}
			if rt.MipLevels() != 3 || rt.GPUTexture().MipLevels() != 3 {
				t.Fatalf("MipLevels = %d / %d, want 3", rt.MipLevels(), rt.GPUTexture().MipLevels())
			}

			layerColors := [3]core.Color{
				core.RGB(0xFF0000), // layer 0: red
				core.RGB(0x00FF00), // layer 1: green
				core.RGB(0x0000FF), // layer 2: blue
			}
			wantNRGBA := [3]color.NRGBA{
				{255, 0, 0, 255},
				{0, 255, 0, 255},
				{0, 0, 255, 255},
			}

			enc := dev.BeginEncoder()
			for layer := range uint32(3) {
				desc, err := rt.PassDescFor(0, layer, "", layerColors[layer], 1)
				if err != nil {
					t.Fatalf("PassDescFor(0, %d): %v", layer, err)
				}
				if desc.DepthStencil == nil {
					t.Fatalf("PassDescFor(0, %d) omitted DepthStencil on mip 0", layer)
				}
				p := enc.BeginRenderPass(desc)
				p.End()
			}
			dev.Submit(enc.Finish())

			if err := rt.GenerateMipmaps(dev); err != nil {
				t.Fatalf("GenerateMipmaps array (%s): %v", mode.name, err)
			}
			if err := sr.LastError(); err != nil {
				t.Fatalf("LastError: %v", err)
			}

			for layer := range uint32(3) {
				for mip := range uint32(3) {
					img, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: mip, ArrayLayer: layer})
					if err != nil {
						t.Fatalf("ReadPixels(mip=%d, layer=%d): %v", mip, layer, err)
					}
					mw, mh := rt.MipSize(mip)
					if img.Bounds().Dx() != int(mw) || img.Bounds().Dy() != int(mh) {
						t.Fatalf("mip %d layer %d bounds = %v, want %dx%d", mip, layer, img.Bounds(), mw, mh)
					}
					assertNRGBANear(t, img, 0, 0, wantNRGBA[layer], 1)
				}
			}

			// Verify PassDescFor on mip > 0 omits depth attachment (no size mismatch) and writes cleanly.
			mipDesc, err := rt.PassDescFor(1, 1, "mip1-layer1", core.RGB(0xFFFF00), 1)
			if err != nil {
				t.Fatalf("PassDescFor(1, 1): %v", err)
			}
			if mipDesc.DepthStencil != nil {
				t.Fatalf("PassDescFor(mip > 0) must omit full-res DepthStencil attachment")
			}
			enc2 := dev.BeginEncoder()
			p := enc2.BeginRenderPass(mipDesc)
			p.End()
			dev.Submit(enc2.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("LastError rendering mip 1: %v", err)
			}
			imgM1L1, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 1, ArrayLayer: 1})
			if err != nil {
				t.Fatalf("ReadPixels(1, 1): %v", err)
			}
			assertNRGBANear(t, imgM1L1, 0, 0, color.NRGBA{255, 255, 0, 255}, 1)
		})
	}
}

func TestRenderTextureReadPixelsRGBA8AndRGBA16FloatAndAsync(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// 1. FormatRGBA8Unorm full + sub-rect + async readback.
	rt8, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "readback_rgba8",
		Width:       8,
		Height:      8,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture RGBA8: %v", err)
	}
	defer rt8.Close()

	layout8, pipe8 := newFlatColorPipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer pipe8.Close()
	defer layout8.Close()

	enc := dev.BeginEncoder()
	p := rt8.BeginPass(enc, core.RGB(0x000000))
	cleanup := drawFourQuadrants(t, dev, p, layout8, pipe8, 8, 8,
		[4]float32{200.0 / 255.0, 40.0 / 255.0, 20.0 / 255.0, 1},
		[4]float32{30.0 / 255.0, 210.0 / 255.0, 50.0 / 255.0, 1},
		[4]float32{10.0 / 255.0, 60.0 / 255.0, 220.0 / 255.0, 1},
		[4]float32{240.0 / 255.0, 230.0 / 255.0, 120.0 / 255.0, 1},
	)
	p.End()
	dev.Submit(enc.Finish())
	cleanup()

	full8, err := rt8.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels full RGBA8: %v", err)
	}
	if full8.Bounds().Dx() != 8 || full8.Bounds().Dy() != 8 {
		t.Fatalf("full bounds = %v, want 8x8", full8.Bounds())
	}
	assertNRGBANear(t, full8, 1, 1, color.NRGBA{200, 40, 20, 255}, 1)
	assertNRGBANear(t, full8, 6, 1, color.NRGBA{30, 210, 50, 255}, 1)
	assertNRGBANear(t, full8, 1, 6, color.NRGBA{10, 60, 220, 255}, 1)
	assertNRGBANear(t, full8, 6, 6, color.NRGBA{240, 230, 120, 255}, 1)

	// Sub-rectangle spanning the boundary between all 4 quadrants: (3, 3, 2, 2).
	sub8, err := rt8.ReadPixels(dev, render3d.ReadPixelsRegion{X: 3, Y: 3, Width: 2, Height: 2})
	if err != nil {
		t.Fatalf("ReadPixels sub-rect RGBA8: %v", err)
	}
	if sub8.Bounds().Dx() != 2 || sub8.Bounds().Dy() != 2 {
		t.Fatalf("sub bounds = %v, want 2x2", sub8.Bounds())
	}
	assertNRGBANear(t, sub8, 0, 0, color.NRGBA{200, 40, 20, 255}, 1)
	assertNRGBANear(t, sub8, 1, 0, color.NRGBA{30, 210, 50, 255}, 1)
	assertNRGBANear(t, sub8, 0, 1, color.NRGBA{10, 60, 220, 255}, 1)
	assertNRGBANear(t, sub8, 1, 1, color.NRGBA{240, 230, 120, 255}, 1)

	// Zero width/height reads to right/bottom edge from (4, 4).
	edge8, err := rt8.ReadPixels(dev, render3d.ReadPixelsRegion{X: 4, Y: 4})
	if err != nil {
		t.Fatalf("ReadPixels edge RGBA8: %v", err)
	}
	if edge8.Bounds().Dx() != 4 || edge8.Bounds().Dy() != 4 {
		t.Fatalf("edge bounds = %v, want 4x4", edge8.Bounds())
	}
	assertNRGBANear(t, edge8, 0, 0, color.NRGBA{240, 230, 120, 255}, 1)

	// 2. FormatRGBA16Float full + sub-rect preserving unclamped HDR (> 1.0) and negative values.
	rt16, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "readback_rgba16f",
		Width:       8,
		Height:      8,
		ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture RGBA16Float: %v", err)
	}
	defer rt16.Close()

	layout16, pipe16 := newFlatColorPipeline(t, dev, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	defer pipe16.Close()
	defer layout16.Close()

	hdrTL := [4]float32{2.5, 0.25, -0.5, 1.0}
	hdrTR := [4]float32{0.125, 4.0, 1.5, 0.5}
	hdrBL := [4]float32{-1.0, 0.5, 3.25, 1.0}
	hdrBR := [4]float32{6.0, 0.75, 0.0, 0.25}

	enc16 := dev.BeginEncoder()
	p16 := rt16.BeginPass(enc16, core.RGB(0x000000))
	cleanup16 := drawFourQuadrants(t, dev, p16, layout16, pipe16, 8, 8, hdrTL, hdrTR, hdrBL, hdrBR)
	p16.End()
	dev.Submit(enc16.Finish())
	cleanup16()

	fFull, fw, fh, err := rt16.ReadPixelsFloat32(dev)
	if err != nil {
		t.Fatalf("ReadPixelsFloat32 full: %v", err)
	}
	if fw != 8 || fh != 8 || len(fFull) != 8*8*4 {
		t.Fatalf("ReadPixelsFloat32 dims=%dx%d len=%d", fw, fh, len(fFull))
	}
	assertFloat4Near(t, fFull, fw, 1, 1, hdrTL, 1e-3)
	assertFloat4Near(t, fFull, fw, 6, 1, hdrTR, 1e-3)
	assertFloat4Near(t, fFull, fw, 1, 6, hdrBL, 1e-3)
	assertFloat4Near(t, fFull, fw, 6, 6, hdrBR, 1e-3)

	// Sub-rectangle at (3, 3, 2, 2) hits all 4 HDR quadrants.
	fSub, sw, sh, err := rt16.ReadPixelsFloat32(dev, render3d.ReadPixelsRegion{X: 3, Y: 3, Width: 2, Height: 2})
	if err != nil {
		t.Fatalf("ReadPixelsFloat32 sub-rect: %v", err)
	}
	if sw != 2 || sh != 2 || len(fSub) != 2*2*4 {
		t.Fatalf("ReadPixelsFloat32 sub dims=%dx%d len=%d", sw, sh, len(fSub))
	}
	assertFloat4Near(t, fSub, sw, 0, 0, hdrTL, 1e-3)
	assertFloat4Near(t, fSub, sw, 1, 0, hdrTR, 1e-3)
	assertFloat4Near(t, fSub, sw, 0, 1, hdrBL, 1e-3)
	assertFloat4Near(t, fSub, sw, 1, 1, hdrBR, 1e-3)

	// RGBA8 readback of RGBA16Float clamps negative to 0 and >1 to 255.
	img16Clamped, err := rt16.ReadPixels(dev, render3d.ReadPixelsRegion{X: 3, Y: 3, Width: 2, Height: 2})
	if err != nil {
		t.Fatalf("ReadPixels RGBA16Float clamped: %v", err)
	}
	assertNRGBANear(t, img16Clamped, 0, 0, color.NRGBA{255, 64, 0, 255}, 1)
	assertNRGBANear(t, img16Clamped, 1, 0, color.NRGBA{32, 255, 255, 128}, 1)

	// 3. Pipelined (asynchronous) ReadPixelsAsync & ReadPixelsFloat32Async.
	srPipe := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	srPipe.SetPipelined(true)
	defer srPipe.Close()
	devPipe := srPipe.Device()

	rtAsync, err := render3d.NewRenderTexture(nil, devPipe, render3d.RenderTextureDesc{Width: 4, Height: 4})
	if err != nil {
		t.Fatalf("NewRenderTexture async: %v", err)
	}
	defer rtAsync.Close()

	encA := devPipe.BeginEncoder()
	pA := rtAsync.BeginPass(encA, core.RGB(0x336699))
	pA.End()
	devPipe.Submit(encA.Finish())

	// Synchronous ReadPixels on a pipelined device returns an error cleanly (race-free).
	if _, err := rtAsync.ReadPixels(devPipe); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("sync ReadPixels on pipelined device = %v, want ErrInvalidRenderTexture", err)
	}
	srPipe.WaitIdle()

	var (
		asyncImg *image.NRGBA
		asyncErr error
		asyncHit bool
	)
	rtAsync.ReadPixelsAsync(devPipe, render3d.ReadPixelsRegion{X: 1, Y: 1, Width: 2, Height: 2}, func(img *image.NRGBA, err error) {
		asyncImg, asyncErr, asyncHit = img, err, true
	})
	srPipe.WaitIdle()
	if !asyncHit || asyncErr != nil || asyncImg == nil {
		t.Fatalf("ReadPixelsAsync pipelined hit=%v err=%v img=%v", asyncHit, asyncErr, asyncImg)
	}
	assertNRGBANear(t, asyncImg, 0, 0, color.NRGBA{0x33, 0x66, 0x99, 255}, 1)

	var (
		asyncF32 []float32
		afw, afh int
		afErr    error
		afHit    bool
	)
	rtAsync.ReadPixelsFloat32Async(devPipe, render3d.ReadPixelsRegion{}, func(pix []float32, w, h int, err error) {
		asyncF32, afw, afh, afErr, afHit = pix, w, h, err, true
	})
	srPipe.WaitIdle()
	if !afHit || afErr != nil || afw != 4 || afh != 4 {
		t.Fatalf("ReadPixelsFloat32Async pipelined hit=%v err=%v %dx%d", afHit, afErr, afw, afh)
	}
	assertFloat4Near(t, asyncF32, afw, 0, 0, [4]float32{0x33 / 255.0, 0x66 / 255.0, 0x99 / 255.0, 1}, 1e-2)
}

func TestFramebufferSnapshotMidFramePassOrderingAndResize(t *testing.T) {
	baseTex, baseBuf := render3d.ResourceTotals()

	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	rtA, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "target_a",
		Width:       8,
		Height:      8,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture A: %v", err)
	}
	rtB, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "target_b",
		Width:       8,
		Height:      8,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture B: %v", err)
	}

	snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{
		Label: "midframe_snap",
	})
	if err != nil {
		t.Fatalf("NewFramebufferSnapshot: %v", err)
	}

	// Build a simple fullscreen sampler pipeline to draw snap.Texture() into target B.
	texLayout, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("TextureBindingLayout: %v", err)
	}
	defer texLayout.Close()
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer samp.Close()
	sampleMod := gpu.MustCompileWGSL(rtSample2DWGSL)
	samplePipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Layouts:   []*gpu.BindGroupLayout{texLayout},
		Vertex:    gpu.ShaderStage{Module: sampleMod, EntryPoint: "vs_main"},
		Fragment:  gpu.ShaderStage{Module: sampleMod, EntryPoint: "fs_main"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline sample: %v", err)
	}
	defer samplePipe.Close()

	// Single encoder:
	//   Pass 1: clear target A to RED
	//   Snapshot: snap.CaptureRenderTexture(enc, rtA)  (must capture RED!)
	//   Pass 2: overwrite target A with BLUE
	//   Pass 3: sample snap.Texture() into target B
	enc := dev.BeginEncoder()

	p1 := rtA.BeginPass(enc, core.RGB(0xFF0000))
	p1.End()

	if err := snap.CaptureRenderTexture(enc, rtA); err != nil {
		t.Fatalf("CaptureRenderTexture: %v", err)
	}
	if snap.Generation() != 1 || snap.Texture() == nil || snap.Width() != 8 || snap.Height() != 8 || snap.Format() != gpu.FormatRGBA8Unorm {
		t.Fatalf("unexpected snapshot state: gen=%d tex=%v %dx%d %s", snap.Generation(), snap.Texture(), snap.Width(), snap.Height(), snap.Format())
	}

	p2 := rtA.BeginPass(enc, core.RGB(0x0000FF))
	p2.End()

	snapBG, err := render3d.BindTexture(nil, dev, texLayout, snap.Texture(), samp)
	if err != nil {
		t.Fatalf("BindTexture(snap.Texture()): %v", err)
	}
	defer snapBG.Close()

	p3 := rtB.BeginPass(enc, core.RGB(0x000000))
	p3.SetPipeline(samplePipe)
	p3.SetBindGroup(0, snapBG)
	p3.Draw(3, 0)
	p3.End()

	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}

	imgA, err := rtA.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels A: %v", err)
	}
	imgB, err := rtB.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels B: %v", err)
	}
	assertNRGBANear(t, imgA, 4, 4, color.NRGBA{0, 0, 255, 255}, 1)
	assertNRGBANear(t, imgB, 4, 4, color.NRGBA{255, 0, 0, 255}, 1)

	// Re-capturing same size and format keeps Generation unchanged.
	encSame := dev.BeginEncoder()
	if err := snap.CaptureRenderTexture(encSame, rtA); err != nil {
		t.Fatalf("CaptureRenderTexture same size: %v", err)
	}
	dev.Submit(encSame.Finish())
	if snap.Generation() != 1 {
		t.Fatalf("Generation changed on same size/format: got %d, want 1", snap.Generation())
	}

	// Resizing source triggers automatic snapshot recreation and increments Generation.
	if _, err := rtA.Resize(dev, 12, 6); err != nil {
		t.Fatalf("rtA.Resize: %v", err)
	}
	encResize := dev.BeginEncoder()
	pr := rtA.BeginPass(encResize, core.RGB(0x00FF00))
	pr.End()
	if err := snap.CaptureRenderTexture(encResize, rtA); err != nil {
		t.Fatalf("CaptureRenderTexture resized: %v", err)
	}
	dev.Submit(encResize.Finish())
	if snap.Generation() != 2 || snap.Width() != 12 || snap.Height() != 6 {
		t.Fatalf("after resize: gen=%d %dx%d, want gen=2 12x6", snap.Generation(), snap.Width(), snap.Height())
	}

	// Switching source format to RGBA16Float recreates snapshot with HDR format and preserves unclamped values > 1.0.
	rtHDR, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Width:       12,
		Height:      6,
		ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture HDR: %v", err)
	}
	hdrLayout, hdrPipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	defer hdrPipe.Close()
	defer hdrLayout.Close()
	hdrBuf, hdrBG := makeFlatColorBG(t, dev, hdrLayout, 3.5, 0.5, 0.25, 1.0)
	defer hdrBG.Close()
	defer hdrBuf.Close()

	encHDR := dev.BeginEncoder()
	pHDR := rtHDR.BeginPass(encHDR, core.RGB(0x000000))
	pHDR.SetPipeline(hdrPipe)
	pHDR.SetBindGroup(0, hdrBG)
	pHDR.Draw(3, 0)
	pHDR.End()
	if err := snap.CaptureRenderTexture(encHDR, rtHDR); err != nil {
		t.Fatalf("CaptureRenderTexture HDR: %v", err)
	}
	dev.Submit(encHDR.Finish())

	if snap.Generation() != 3 || snap.Format() != gpu.FormatRGBA16Float {
		t.Fatalf("after format switch: gen=%d fmt=%s, want gen=3 RGBA16Float", snap.Generation(), snap.Format())
	}
	var hdrRaw []byte
	var hdrReadErr error
	dev.ReadTexture(snap.Texture().Texture(), gpu.TextureRegion{Width: 1, Height: 1}, func(b []byte, err error) {
		hdrRaw, hdrReadErr = b, err
	})
	if hdrReadErr != nil || len(hdrRaw) < 8 {
		t.Fatalf("ReadTexture HDR snapshot: len=%d err=%v", len(hdrRaw), hdrReadErr)
	}
	if rVal := render3d.HalfToFloat32(binary.LittleEndian.Uint16(hdrRaw[0:2])); !(math.Abs(float64(rVal-3.5)) <= 1e-2) {
		t.Fatalf("HDR snapshot R = %v, want 3.5", rVal)
	}

	// Idempotent Close and safety after Close.
	if err := snap.Close(); err != nil {
		t.Fatalf("snap.Close: %v", err)
	}
	if err := snap.Close(); err != nil {
		t.Fatalf("snap.Close second time: %v", err)
	}
	if snap.Valid() || snap.Texture() != nil || snap.Width() != 0 || snap.ByteSize() != 0 {
		t.Fatalf("snapshot not cleared after Close")
	}
	encClosed := dev.BeginEncoder()
	if err := snap.CaptureRenderTexture(encClosed, rtA); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("Capture after Close = %v, want ErrInvalidRenderTexture", err)
	}
	_ = encClosed.Finish()

	_ = rtHDR.Close()
	_ = rtB.Close()
	_ = rtA.Close()

	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != baseTex || afterBuf != baseBuf {
		t.Fatalf("GPU resource leak: before=(%d, %d) after=(%d, %d)", baseTex, baseBuf, afterTex, afterBuf)
	}
}

func TestFramebufferSnapshotScaledMipmapsMSAAAndCopyColorSubresource(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// 1. 4x MSAA RenderTexture mid-frame snapshot with 0.5 scale + mipmaps.
	rtMSAA, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "msaa_src",
		Width:       8,
		Height:      8,
		SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture MSAA: %v", err)
	}
	defer rtMSAA.Close()

	snapMip, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{
		Label:           "scaled_mip_snap",
		Scale:           0.5,
		Filter:          gpu.FilterLinear,
		GenerateMipmaps: true,
	})
	if err != nil {
		t.Fatalf("NewFramebufferSnapshot scaled mip: %v", err)
	}
	defer snapMip.Close()

	enc := dev.BeginEncoder()
	passDesc := rtMSAA.PassDesc("msaa_clear", core.RGB(0x40C080), 1)
	p := enc.BeginRenderPass(passDesc)
	p.End()
	if err := snapMip.CapturePassDesc(enc, passDesc); err != nil {
		t.Fatalf("CapturePassDesc MSAA: %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError MSAA snap: %v", err)
	}
	if snapMip.Width() != 4 || snapMip.Height() != 4 || snapMip.MipLevels() != 3 {
		t.Fatalf("scaled mip snap = %dx%d mips=%d, want 4x4 mips=3", snapMip.Width(), snapMip.Height(), snapMip.MipLevels())
	}
	var mip2Bytes []byte
	dev.ReadTexture(snapMip.Texture().Texture(), gpu.TextureRegion{MipLevel: 2, Width: 1, Height: 1}, func(b []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture snap mip 2: %v", err)
		}
		mip2Bytes = b
	})
	if len(mip2Bytes) < 4 || mip2Bytes[0] < 0x3E || mip2Bytes[0] > 0x42 || mip2Bytes[1] < 0xBE || mip2Bytes[1] > 0xC2 {
		t.Fatalf("scaled mip 2 pixel = %v, want ~[64 192 128 255]", mip2Bytes)
	}

	// 2. CopyColorPass.CopySubresource from Dim2DArray (mip 1, layer 2) into a 2D target.
	arrRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Width:           4,
		Height:          4,
		Layers:          3,
		GenerateMipmaps: true,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture array: %v", err)
	}
	defer arrRT.Close()

	dstRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 2, Height: 2})
	if err != nil {
		t.Fatalf("NewRenderTexture dst: %v", err)
	}
	defer dstRT.Close()

	cp, err := render3d.NewCopyColorPass(nil, dev, render3d.CopyColorPassOptions{Label: "sub_copy"})
	if err != nil {
		t.Fatalf("NewCopyColorPass: %v", err)
	}
	defer cp.Close()

	enc2 := dev.BeginEncoder()
	d2, err := arrRT.PassDescFor(1, 2, "arr_m1_l2", core.RGB(0xCC3399), 1)
	if err != nil {
		t.Fatalf("PassDescFor(1, 2): %v", err)
	}
	p2 := enc2.BeginRenderPass(d2)
	p2.End()
	if err := cp.CopySubresource(enc2, arrRT.Texture(), 1, 2, render3d.CopyColorTarget{Texture: dstRT.Texture()}); err != nil {
		t.Fatalf("CopySubresource: %v", err)
	}
	dev.Submit(enc2.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError CopySubresource: %v", err)
	}
	gotDst, err := dstRT.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels dstRT: %v", err)
	}
	assertNRGBANear(t, gotDst, 0, 0, color.NRGBA{0xCC, 0x33, 0x99, 255}, 1)

	// Same-texture copy is refused.
	encBad := dev.BeginEncoder()
	if err := cp.Copy(encBad, dstRT.Texture(), dstRT.Texture()); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("same-texture Copy = %v, want ErrInvalidRenderTexture", err)
	}
	_ = encBad.Finish()
}

func TestRenderTextureNewValidationAndErrorPaths(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Descriptor validation errors.
	badDescs := []struct {
		name string
		desc render3d.RenderTextureDesc
	}{
		{"mip levels exceed max", render3d.RenderTextureDesc{Width: 4, Height: 4, MipLevels: 4}},
		{"array with 4x MSAA", render3d.RenderTextureDesc{Width: 4, Height: 4, Layers: 2, SampleCount: 4}},
		{"invalid sampler", render3d.RenderTextureDesc{Width: 4, Height: 4, Sampler: &render3d.SamplerOptions{MinFilter: gpu.FilterMode(99)}}},
	}
	for _, tc := range badDescs {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.desc.Validate(); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
				t.Fatalf("Validate = %v, want ErrInvalidRenderTexture", err)
			}
		})
	}

	// Layers exceeding device limit rejected.
	maxLayers := dev.Limits().MaxTextureArrayLayers
	if maxLayers > 0 {
		if _, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 4, Height: 4, Layers: maxLayers + 1}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
			t.Fatalf("NewRenderTexture layers > limit = %v, want ErrInvalidRenderTexture", err)
		}
	}

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 4, Height: 4, MipLevels: 2, Layers: 2})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}

	// Out-of-bounds PassDescFor & ReadPixels checks.
	if _, err := rt.PassDescFor(2, 0, "", 0, 1); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("PassDescFor mip OOB = %v, want ErrInvalidRenderTexture", err)
	}
	if _, err := rt.PassDescFor(0, 2, "", 0, 1); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("PassDescFor layer OOB = %v, want ErrInvalidRenderTexture", err)
	}
	badRegions := []render3d.ReadPixelsRegion{
		{X: -1, Y: 0, Width: 1, Height: 1},
		{X: 0, Y: -1, Width: 1, Height: 1},
		{X: 0, Y: 0, Width: -1, Height: 1},
		{X: 0, Y: 0, Width: 5, Height: 1},
		{X: 4, Y: 0, Width: 1, Height: 1},
		{X: 1, Y: 0, Width: math.MaxInt, Height: 1},
		{X: 0, Y: 1, Width: 1, Height: math.MaxInt},
		{X: 2, Y: 0, Width: 1, Height: 1, MipLevel: 1}, // mip 1 is 2x2 so X=2 is OOB
		{MipLevel: 2},
		{ArrayLayer: 2},
	}
	for _, r := range badRegions {
		if _, err := rt.ReadPixels(dev, r); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
			t.Errorf("ReadPixels(%+v) = %v, want ErrInvalidRenderTexture", r, err)
		}
	}
	if _, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{}, render3d.ReadPixelsRegion{}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("ReadPixels with 2 regions = %v, want ErrInvalidRenderTexture", err)
	}
	if _, err := rt.ReadPixels(nil); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("ReadPixels(nil dev) = %v, want ErrDeviceLost", err)
	}

	// CopyColorPass rejects depth/stencil textures as source.
	rtDepth, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 4, Height: 4, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderTexture depth: %v", err)
	}
	defer rtDepth.Close()
	cp, err := render3d.NewCopyColorPass(nil, dev, render3d.CopyColorPassOptions{})
	if err != nil {
		t.Fatalf("NewCopyColorPass: %v", err)
	}
	defer cp.Close()
	encDepth := dev.BeginEncoder()
	if err := cp.Copy(encDepth, rtDepth.DepthTexture(), rtDepth.ColorTexture()); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("CopyColorPass.Copy(depth src) = %v, want ErrInvalidRenderTexture", err)
	}
	_ = encDepth.Finish()

	// Closed RenderTexture rejects ReadPixels and GenerateMipmaps.
	_ = rt.Close()
	if _, err := rt.ReadPixels(dev); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("ReadPixels(closed) = %v, want ErrInvalidRenderTexture", err)
	}
	if err := rt.GenerateMipmaps(dev); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("GenerateMipmaps(closed) = %v, want ErrInvalidRenderTexture", err)
	}

	// FramebufferSnapshot validation, self-capture protection (Scale < 1), and nil checks.
	if _, err := render3d.NewFramebufferSnapshot(nil, nil, render3d.FramebufferSnapshotOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Errorf("NewFramebufferSnapshot(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{Scale: -0.5}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("NewFramebufferSnapshot(negative scale) = %v, want ErrInvalidRenderTexture", err)
	}
	if _, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{Scale: 2.0}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("NewFramebufferSnapshot(scale > 1) = %v, want ErrInvalidRenderTexture", err)
	}
	snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{Scale: 0.5})
	if err != nil {
		t.Fatalf("NewFramebufferSnapshot: %v", err)
	}
	defer snap.Close()
	var nilEnc *gpu.Encoder
	if err := snap.Capture(nilEnc, nil); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Errorf("Capture(typed nil encoder) = %v, want ErrInvalidDescriptor", err)
	}
	enc := dev.BeginEncoder()
	if err := snap.Capture(enc, nil); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("Capture(nil src) = %v, want ErrInvalidRenderTexture", err)
	}
	// Self-capture with Scale < 1 must fail BEFORE reallocating/destroying the existing snapshot texture.
	srcRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 8, Height: 8})
	if err != nil {
		t.Fatalf("NewRenderTexture srcRT: %v", err)
	}
	defer srcRT.Close()
	if err := snap.CaptureRenderTexture(enc, srcRT); err != nil {
		t.Fatalf("initial CaptureRenderTexture: %v", err)
	}
	origTex := snap.Texture()
	origGen := snap.Generation()
	if err := snap.Capture(enc, origTex.Texture()); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Errorf("self Capture(snap.Texture) = %v, want ErrInvalidRenderTexture", err)
	}
	if snap.Texture() != origTex || !snap.Texture().Valid() || snap.Width() != 4 || snap.Height() != 4 || snap.Generation() != origGen {
		t.Errorf("self Capture corrupted existing snapshot: texSame=%v valid=%v %dx%d gen=%d", snap.Texture() == origTex, snap.Texture().Valid(), snap.Width(), snap.Height(), snap.Generation())
	}
	_ = enc.Finish()
}

func TestRenderTextureSRGBMipmapsAndLinearFloat32Readback(t *testing.T) {
	feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
	feats.MipmapGeneration = false // exercise shader-fallback mipmap generation on sRGB
	sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
	defer sr.Close()
	dev := sr.Device()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:           "srgb_mip_rt",
		Width:           4,
		Height:          4,
		ColorFormat:     gpu.FormatRGBA8UnormSRGB,
		GenerateMipmaps: true,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture sRGB: %v", err)
	}
	defer rt.Close()

	layout, pipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA8UnormSRGB, gpu.FormatUndefined, 1)
	defer pipe.Close()
	defer layout.Close()
	// Draw linear (0.5, 0.25, 0.125, 0.5) into sRGB target.
	buf, bg := makeFlatColorBG(t, dev, layout, 0.5, 0.25, 0.125, 0.5)
	defer bg.Close()
	defer buf.Close()

	enc := dev.BeginEncoder()
	p := rt.BeginPass(enc, core.RGB(0x000000))
	p.SetPipeline(pipe)
	p.SetBindGroup(0, bg)
	p.Draw(3, 0)
	p.End()
	dev.Submit(enc.Finish())

	if err := rt.GenerateMipmaps(dev); err != nil {
		t.Fatalf("GenerateMipmaps sRGB shader fallback: %v", err)
	}
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}

	// Verify both mip 0 and mip 2 (1x1): ReadPixels returns sRGB-encoded bytes (~188, 137, 98, 128),
	// while ReadPixelsFloat32 decodes sRGB back to linear light (~0.5, 0.25, 0.125, 0.5).
	for _, mip := range []uint32{0, 2} {
		img, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: mip})
		if err != nil {
			t.Fatalf("ReadPixels sRGB mip %d: %v", mip, err)
		}
		assertNRGBANear(t, img, 0, 0, color.NRGBA{188, 137, 98, 128}, 2)

		f32, w, _, err := rt.ReadPixelsFloat32(dev, render3d.ReadPixelsRegion{MipLevel: mip})
		if err != nil {
			t.Fatalf("ReadPixelsFloat32 sRGB mip %d: %v", mip, err)
		}
		assertFloat4Near(t, f32, w, 0, 0, [4]float32{0.5, 0.25, 0.125, 0.5}, 0.015)
	}
}

func TestRenderTextureOddDimensionMipmapsNativeAndShaderFallback(t *testing.T) {
	cases := []struct {
		name string
		w, h uint32
		mips uint32
	}{
		{"5x5", 5, 5, 3}, // 5x5 -> 2x2 -> 1x1
		{"7x3", 7, 3, 3}, // 7x3 -> 3x1 -> 1x1
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			run := func(nativeMip bool) []*image.NRGBA {
				feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
				feats.MipmapGeneration = nativeMip
				sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
				defer sr.Close()
				dev := sr.Device()

				rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
					Width:           tc.w,
					Height:          tc.h,
					ColorFormat:     gpu.FormatRGBA8Unorm,
					GenerateMipmaps: true,
				})
				if err != nil {
					t.Fatalf("NewRenderTexture(%dx%d): %v", tc.w, tc.h, err)
				}
				defer rt.Close()
				if rt.MipLevels() != tc.mips {
					t.Fatalf("MipLevels = %d, want %d", rt.MipLevels(), tc.mips)
				}

				layout, pipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
				defer pipe.Close()
				defer layout.Close()

				enc := dev.BeginEncoder()
				p := rt.BeginPass(enc, core.RGB(0x000000))
				cleanup := drawFourQuadrants(t, dev, p, layout, pipe, int(tc.w), int(tc.h),
					[4]float32{1, 0, 0, 1},
					[4]float32{0, 1, 0, 1},
					[4]float32{0, 0, 1, 1},
					[4]float32{1, 1, 0, 1},
				)
				p.End()
				dev.Submit(enc.Finish())
				cleanup()

				if err := rt.GenerateMipmaps(dev); err != nil {
					t.Fatalf("GenerateMipmaps(native=%v): %v", nativeMip, err)
				}
				if err := sr.LastError(); err != nil {
					t.Fatalf("LastError(native=%v): %v", nativeMip, err)
				}

				out := make([]*image.NRGBA, tc.mips)
				for mip := range tc.mips {
					img, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: mip})
					if err != nil {
						t.Fatalf("ReadPixels mip %d: %v", mip, err)
					}
					out[mip] = img
				}
				return out
			}

			nativeImgs := run(true)
			shaderImgs := run(false)
			for mip := range tc.mips {
				b := nativeImgs[mip].Bounds()
				if shaderImgs[mip].Bounds() != b {
					t.Fatalf("mip %d bounds mismatch: native=%v shader=%v", mip, b, shaderImgs[mip].Bounds())
				}
				for y := range b.Dy() {
					for x := range b.Dx() {
						assertNRGBANear(t, shaderImgs[mip], x, y, nativeImgs[mip].NRGBAAt(x, y), 2)
					}
				}
			}
		})
	}
}

func TestRenderTextureMSAA4xMipmaps(t *testing.T) {
	for _, nativeMip := range []bool{true, false} {
		name := "native"
		if !nativeMip {
			name = "shader_fallback"
		}
		t.Run(name, func(t *testing.T) {
			feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
			feats.MipmapGeneration = nativeMip
			sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
			defer sr.Close()
			dev := sr.Device()

			rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:           "msaa_mip_" + name,
				Width:           8,
				Height:          8,
				ColorFormat:     gpu.FormatRGBA8Unorm,
				DepthFormat:     gpu.FormatDepth24Plus,
				SampleCount:     4,
				GenerateMipmaps: true,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture 4x MSAA mip: %v", err)
			}
			defer rt.Close()

			if rt.MipLevels() != 4 || rt.GPUTexture().MipLevels() != 4 {
				t.Fatalf("MipLevels = %d / %d, want 4", rt.MipLevels(), rt.GPUTexture().MipLevels())
			}

			layout, pipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 4)
			defer pipe.Close()
			defer layout.Close()

			enc := dev.BeginEncoder()
			p := rt.BeginPass(enc, core.RGB(0x000000))
			cleanup := drawFourQuadrants(t, dev, p, layout, pipe, 8, 8,
				[4]float32{1, 0, 0, 1},
				[4]float32{0, 1, 0, 1},
				[4]float32{0, 0, 1, 1},
				[4]float32{1, 1, 1, 1},
			)
			p.End()
			dev.Submit(enc.Finish())
			cleanup()

			if err := rt.GenerateMipmaps(dev); err != nil {
				t.Fatalf("GenerateMipmaps 4x MSAA (%s): %v", name, err)
			}
			if err := sr.LastError(); err != nil {
				t.Fatalf("LastError: %v", err)
			}

			mip3, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 3})
			if err != nil {
				t.Fatalf("ReadPixels mip 3: %v", err)
			}
			assertNRGBANear(t, mip3, 0, 0, color.NRGBA{128, 128, 128, 255}, 2)

			// Direct rendering into mip > 0 on a 4x MSAA RenderTexture targets the single-sampled resolve texture with no depth attachment.
			mipDesc, err := rt.PassDescFor(2, 0, "msaa_mip2", core.RGB(0x10A0E0), 1)
			if err != nil {
				t.Fatalf("PassDescFor(2, 0): %v", err)
			}
			if mipDesc.DepthStencil != nil || mipDesc.ColorAttachments[0].ResolveTarget != nil {
				t.Fatalf("PassDescFor(mip > 0) on MSAA must omit DepthStencil and ResolveTarget")
			}
			enc2 := dev.BeginEncoder()
			p2 := enc2.BeginRenderPass(mipDesc)
			p2.End()
			dev.Submit(enc2.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("LastError mip 2 write: %v", err)
			}
			mip2, err := rt.ReadPixels(dev, render3d.ReadPixelsRegion{MipLevel: 2})
			if err != nil {
				t.Fatalf("ReadPixels mip 2: %v", err)
			}
			assertNRGBANear(t, mip2, 0, 0, color.NRGBA{0x10, 0xA0, 0xE0, 255}, 1)
		})
	}
}

func TestFramebufferSnapshotAndCopyColorOrientation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	srcRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 8, Height: 8})
	if err != nil {
		t.Fatalf("NewRenderTexture src: %v", err)
	}
	defer srcRT.Close()
	dstCopyRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 8, Height: 8})
	if err != nil {
		t.Fatalf("NewRenderTexture dstCopy: %v", err)
	}
	defer dstCopyRT.Close()

	layout, pipe := newFlatColorPipeline(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	defer pipe.Close()
	defer layout.Close()

	snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{Label: "orient_snap"})
	if err != nil {
		t.Fatalf("NewFramebufferSnapshot: %v", err)
	}
	defer snap.Close()
	cp, err := render3d.NewCopyColorPass(nil, dev, render3d.CopyColorPassOptions{Label: "orient_copy"})
	if err != nil {
		t.Fatalf("NewCopyColorPass: %v", err)
	}
	defer cp.Close()

	enc := dev.BeginEncoder()
	p := srcRT.BeginPass(enc, core.RGB(0x000000))
	cleanup := drawFourQuadrants(t, dev, p, layout, pipe, 8, 8,
		[4]float32{1, 0, 0, 1}, // TL = red
		[4]float32{0, 1, 0, 1}, // TR = green
		[4]float32{0, 0, 1, 1}, // BL = blue
		[4]float32{1, 1, 1, 1}, // BR = white
	)
	p.End()
	if err := snap.CaptureRenderTexture(enc, srcRT); err != nil {
		t.Fatalf("CaptureRenderTexture: %v", err)
	}
	if err := cp.Copy(enc, srcRT.Texture(), dstCopyRT.Texture()); err != nil {
		t.Fatalf("CopyColorPass.Copy: %v", err)
	}
	dev.Submit(enc.Finish())
	cleanup()
	if err := sr.LastError(); err != nil {
		t.Fatalf("LastError: %v", err)
	}

	// Verify CopyColorPass preserved exact 4-quadrant orientation (no Y-flip).
	copyImg, err := dstCopyRT.ReadPixels(dev)
	if err != nil {
		t.Fatalf("ReadPixels dstCopyRT: %v", err)
	}
	assertNRGBANear(t, copyImg, 1, 1, color.NRGBA{255, 0, 0, 255}, 1)
	assertNRGBANear(t, copyImg, 6, 1, color.NRGBA{0, 255, 0, 255}, 1)
	assertNRGBANear(t, copyImg, 1, 6, color.NRGBA{0, 0, 255, 255}, 1)
	assertNRGBANear(t, copyImg, 6, 6, color.NRGBA{255, 255, 255, 255}, 1)

	// Verify FramebufferSnapshot preserved exact 4-quadrant orientation (no Y-flip).
	var snapRaw []byte
	dev.ReadTexture(snap.Texture().Texture(), gpu.TextureRegion{Width: 8, Height: 8}, func(b []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture snap: %v", err)
		}
		snapRaw = b
	})
	snapImg := &image.NRGBA{Pix: snapRaw, Stride: 8 * 4, Rect: image.Rect(0, 0, 8, 8)}
	assertNRGBANear(t, snapImg, 1, 1, color.NRGBA{255, 0, 0, 255}, 1)
	assertNRGBANear(t, snapImg, 6, 1, color.NRGBA{0, 255, 0, 255}, 1)
	assertNRGBANear(t, snapImg, 1, 6, color.NRGBA{0, 0, 255, 255}, 1)
	assertNRGBANear(t, snapImg, 6, 6, color.NRGBA{255, 255, 255, 255}, 1)
}

func TestRenderTextureMipDownsamplerAndSnapshotMipResourceLeaks(t *testing.T) {
	baseTex, baseBuf := render3d.ResourceTotals()

	feats := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined).Device().Features()
	feats.MipmapGeneration = false
	sr := gpu.NewSoftwareRendererFromConfig(8, 8, gpu.SoftwareRendererConfig{Features: new(feats)})
	defer sr.Close()
	dev := sr.Device()

	// 1. RenderTexture shader-fallback mipDownsampler + Resize + Close.
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:           "leak_mip_rt",
		Width:           8,
		Height:          8,
		GenerateMipmaps: true,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	enc := dev.BeginEncoder()
	p := rt.BeginPass(enc, core.RGB(0x804020))
	p.End()
	dev.Submit(enc.Finish())
	if err := rt.GenerateMipmaps(dev); err != nil {
		t.Fatalf("GenerateMipmaps 8x8: %v", err)
	}
	if _, err := rt.Resize(dev, 16, 16); err != nil {
		t.Fatalf("Resize 16x16: %v", err)
	}
	enc2 := dev.BeginEncoder()
	p2 := rt.BeginPass(enc2, core.RGB(0x204080))
	p2.End()
	dev.Submit(enc2.Finish())
	if err := rt.GenerateMipmaps(dev); err != nil {
		t.Fatalf("GenerateMipmaps 16x16: %v", err)
	}

	// 2. FramebufferSnapshot with GenerateMipmaps: true + Resize + Close.
	snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{
		Label:           "leak_mip_snap",
		GenerateMipmaps: true,
	})
	if err != nil {
		t.Fatalf("NewFramebufferSnapshot: %v", err)
	}
	enc3 := dev.BeginEncoder()
	if err := snap.CaptureRenderTexture(enc3, rt); err != nil {
		t.Fatalf("CaptureRenderTexture 16x16: %v", err)
	}
	dev.Submit(enc3.Finish())
	if _, err := rt.Resize(dev, 8, 8); err != nil {
		t.Fatalf("Resize back to 8x8: %v", err)
	}
	enc4 := dev.BeginEncoder()
	if err := snap.CaptureRenderTexture(enc4, rt); err != nil {
		t.Fatalf("CaptureRenderTexture 8x8: %v", err)
	}
	dev.Submit(enc4.Finish())

	if err := snap.Close(); err != nil {
		t.Fatalf("snap.Close: %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("rt.Close: %v", err)
	}

	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != baseTex || afterBuf != baseBuf {
		t.Fatalf("GPU resource leak after mipDownsampler & mipmapped snapshot Close: before=(%d, %d) after=(%d, %d)", baseTex, baseBuf, afterTex, afterBuf)
	}
}

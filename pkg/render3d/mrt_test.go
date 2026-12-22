package render3d_test

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const mrtFullscreenWrite3WGSL = `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

struct MRTOut {
	@location(0) hdr_albedo: vec4<f32>,
	@location(1) normal_id: vec4<f32>,
	@location(2) scalar_data: vec4<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = vec4<f32>(pos.xy, pos.z, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> MRTOut {
	var out: MRTOut;
	out.hdr_albedo = material.hdr_val;
	out.normal_id = material.norm_val;
	out.scalar_data = vec4<f32>(material.scalar_val, 0.0, 0.0, 1.0);
	return out;
}
`

const mrtFullscreenWrite2WGSL = `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

struct MRTOut {
	@location(0) out0: vec4<f32>,
	@location(1) out1: vec4<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = vec4<f32>(pos.xy, pos.z, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> MRTOut {
	var out: MRTOut;
	out.out0 = material.color0;
	out.out1 = material.color1;
	return out;
}
`

const mrtComposite3WGSL = `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = vec4<f32>(pos.xy, pos.z, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	let c0 = textureSampleLevel(tex0, tex0_sampler, in.uv, 0.0);
	let c1 = textureSampleLevel(tex1, tex1_sampler, in.uv, 0.0);
	let c2 = textureSampleLevel(tex2, tex2_sampler, in.uv, 0.0);
	// Combine distinct channels from all three MRT attachments:
	// R from attachment 0 (HDR value scaled by 0.25 so 2.0 -> 0.5)
	// G from attachment 1 green channel
	// B from attachment 2 R32Float scalar
	return vec4<f32>(c0.r * 0.25, c1.g, c2.r, 1.0);
}
`

const mrtComposite2WGSL = `
struct VSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.pos = vec4<f32>(pos.xy, pos.z, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	let c0 = textureSampleLevel(tex0, tex0_sampler, in.uv, 0.0);
	let c1 = textureSampleLevel(tex1, tex1_sampler, in.uv, 0.0);
	return vec4<f32>(c0.r, c1.g, c0.b * 0.5 + c1.b * 0.5, 1.0);
}
`

func mrtFullscreenQuadMesh(z float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: z},
			{X: 1, Y: -1, Z: z},
			{X: 1, Y: 1, Z: z},
			{X: -1, Y: 1, Z: z},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func mrtAssertCloseU8(t *testing.T, label string, got, want uint8, tol int) {
	t.Helper()
	diff := int(got) - int(want)
	if diff < 0 {
		diff = -diff
	}
	if diff > tol {
		t.Fatalf("%s = %d, want %d (+/- %d)", label, got, want, tol)
	}
}

func mrtReadR32FloatPixel(t *testing.T, dev *gpu.Device, tex *gpu.Texture, x, y uint32) float32 {
	t.Helper()
	var got float32
	var readOK bool
	dev.ReadTexture(tex, gpu.TextureRegion{X: x, Y: y, Width: 1, Height: 1}, func(raw []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture R32Float: %v", err)
		}
		if len(raw) < 4 {
			t.Fatalf("ReadTexture R32Float len = %d, want >= 4", len(raw))
		}
		got = math.Float32frombits(binary.LittleEndian.Uint32(raw[:4]))
		readOK = true
	})
	if !readOK {
		t.Fatal("ReadTexture R32Float did not invoke callback inline")
	}
	return got
}

func mrtReadRGBA8Pixel(t *testing.T, dev *gpu.Device, tex *gpu.Texture, x, y uint32) color.RGBA {
	t.Helper()
	var got color.RGBA
	var readOK bool
	dev.ReadTexture(tex, gpu.TextureRegion{X: x, Y: y, Width: 1, Height: 1}, func(raw []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture RGBA8: %v", err)
		}
		if len(raw) < 4 {
			t.Fatalf("ReadTexture RGBA8 len = %d, want >= 4", len(raw))
		}
		got = color.RGBA{R: raw[0], G: raw[1], B: raw[2], A: raw[3]}
		readOK = true
	})
	if !readOK {
		t.Fatal("ReadTexture RGBA8 did not invoke callback inline")
	}
	return got
}

func mrtFloat16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	frac := uint32(h) & 0x3ff
	switch exp {
	case 0:
		if frac == 0 {
			return math.Float32frombits(sign << 31)
		}
		f := float32(frac) * float32(math.Pow(2, -24))
		if sign != 0 {
			return -f
		}
		return f
	case 0x1f:
		if frac == 0 {
			if sign != 0 {
				return float32(math.Inf(-1))
			}
			return float32(math.Inf(1))
		}
		return float32(math.NaN())
	default:
		bits := (sign << 31) | ((exp + 112) << 23) | (frac << 13)
		return math.Float32frombits(bits)
	}
}

func mrtReadRGBA16FloatPixel(t *testing.T, dev *gpu.Device, tex *gpu.Texture, x, y uint32) [4]float32 {
	t.Helper()
	var got [4]float32
	var readOK bool
	dev.ReadTexture(tex, gpu.TextureRegion{X: x, Y: y, Width: 1, Height: 1}, func(raw []byte, err error) {
		if err != nil {
			t.Fatalf("ReadTexture RGBA16Float: %v", err)
		}
		if len(raw) < 8 {
			t.Fatalf("ReadTexture RGBA16Float len = %d, want >= 8", len(raw))
		}
		for ch := range 4 {
			got[ch] = mrtFloat16ToFloat32(binary.LittleEndian.Uint16(raw[ch*2:]))
		}
		readOK = true
	})
	if !readOK {
		t.Fatal("ReadTexture RGBA16Float did not invoke callback inline")
	}
	return got
}

func TestMRTValidationAndLimits(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	maxAtts := int(dev.Limits().MaxColorAttachments)
	if maxAtts < 4 {
		t.Fatalf("SoftwareRenderer MaxColorAttachments = %d, want >= 4", maxAtts)
	}

	// Reject combining ColorFormat and ColorAttachments.
	if _, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA8Unorm,
		ColorAttachments: []render3d.RenderAttachmentDesc{
			{Format: gpu.FormatRGBA8Unorm},
		},
	}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("ColorFormat + ColorAttachments = %v, want ErrInvalidRenderTexture", err)
	}

	// Reject exceeding MaxColorAttachments.
	tooMany := make([]render3d.RenderAttachmentDesc, maxAtts+1)
	for i := range tooMany {
		tooMany[i] = render3d.RenderAttachmentDesc{Format: gpu.FormatRGBA8Unorm}
	}
	if _, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Width:            16,
		Height:           16,
		ColorAttachments: tooMany,
	}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("len(ColorAttachments) > MaxColorAttachments = %v, want ErrInvalidRenderTexture", err)
	}

	// Reject depth-only, compressed, import-only, and unknown formats in ColorAttachments.
	badFormats := []gpu.TextureFormat{
		gpu.FormatDepth24Plus,
		gpu.FormatDepth32Float,
		gpu.FormatStencil8,
		gpu.FormatBC1RGBAUnorm,
		gpu.FormatR16Unorm,
		gpu.FormatRG16Unorm,
		gpu.TextureFormat(250),
	}
	for _, f := range badFormats {
		if _, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Width:  16,
			Height: 16,
			ColorAttachments: []render3d.RenderAttachmentDesc{
				{Format: gpu.FormatRGBA8Unorm},
				{Format: f},
			},
		}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
			t.Fatalf("bad color format %v = %v, want ErrInvalidRenderTexture", f, err)
		}
	}

	// Reject exceeding MaxTextureDimension2D.
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 {
		if _, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Width:  maxDim + 1,
			Height: 16,
			ColorAttachments: []render3d.RenderAttachmentDesc{
				{Format: gpu.FormatRGBA8Unorm},
				{Format: gpu.FormatRGBA16Float},
			},
		}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
			t.Fatalf("exceeding MaxTextureDimension2D = %v, want ErrInvalidRenderTexture", err)
		}
	}

	// Reject nil device and disposed scope.
	if _, err := render3d.NewRenderTexture(nil, nil, render3d.RenderTextureDesc{
		Width:            16,
		Height:           16,
		ColorAttachments: []render3d.RenderAttachmentDesc{{Format: gpu.FormatRGBA8Unorm}},
	}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device = %v, want gpu.ErrDeviceLost", err)
	}
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.NewRenderTexture(disposed, dev, render3d.RenderTextureDesc{
		Width:            16,
		Height:           16,
		ColorAttachments: []render3d.RenderAttachmentDesc{{Format: gpu.FormatRGBA8Unorm}},
	}); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("disposed scope = %v, want ErrInvalidRenderTexture", err)
	}

	// Nil receiver safety.
	var nilRT *render3d.RenderTexture
	if nilRT.ColorCount() != 0 || nilRT.ColorTextureAt(0) != nil || nilRT.ColorAttachmentTexture(0) != nil ||
		nilRT.ColorGPUTexture(0) != nil || nilRT.ColorFormatAt(0) != gpu.FormatUndefined ||
		nilRT.ColorLabelAt(0) != "" || nilRT.ColorTargets() != nil ||
		nilRT.BeginClearPass(nil, nil, 1) != nil || nilRT.BeginLoadPass(nil) != nil {
		t.Fatal("nil RenderTexture MRT methods did not return safe zero values")
	}
	nilRT.BeginFrame()
}

func TestMRTAllocationResizeRetirementAndVRAMTracking(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	before := render3d.ResourceSummary()

	nearest := render3d.SamplerNearestClamp()
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "gbuffer",
		Width:       16,
		Height:      8,
		DepthFormat: gpu.FormatDepth32Float,
		ColorAttachments: []render3d.RenderAttachmentDesc{
			{Label: "gbuf.albedo", Format: gpu.FormatRGBA16Float},
			{Label: "gbuf.normal", Format: gpu.FormatRGBA8Unorm, Sampler: &nearest},
			{Label: "gbuf.depth_lin", Format: gpu.FormatR32Float},
			{Format: gpu.FormatRG8Unorm}, // default label "gbuffer.color3"
		},
	})
	if err != nil {
		t.Fatalf("NewRenderTexture MRT: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	if rt.ColorCount() != 4 {
		t.Fatalf("ColorCount() = %d, want 4", rt.ColorCount())
	}
	if rt.ColorLabelAt(0) != "gbuf.albedo" || rt.ColorLabelAt(3) != "gbuffer.color3" {
		t.Fatalf("labels = %q, %q", rt.ColorLabelAt(0), rt.ColorLabelAt(3))
	}
	if rt.ColorFormatAt(0) != gpu.FormatRGBA16Float || rt.ColorFormatAt(1) != gpu.FormatRGBA8Unorm ||
		rt.ColorFormatAt(2) != gpu.FormatR32Float || rt.ColorFormatAt(3) != gpu.FormatRG8Unorm {
		t.Fatalf("unexpected attachment formats: %v %v %v %v",
			rt.ColorFormatAt(0), rt.ColorFormatAt(1), rt.ColorFormatAt(2), rt.ColorFormatAt(3))
	}
	if rt.ColorTextureAt(-1) != nil || rt.ColorTextureAt(4) != nil ||
		rt.ColorGPUTexture(-1) != nil || rt.ColorGPUTexture(4) != nil ||
		rt.ColorAttachmentTexture(4) != nil {
		t.Fatal("out-of-range attachment accessors must return nil")
	}
	if rt.ColorTextureAt(0) != rt.Texture() || rt.ColorGPUTexture(0) != rt.GPUTexture() {
		t.Fatal("attachment 0 accessors must match single-target Texture/GPUTexture")
	}
	if rt.DepthTexture() == nil || !rt.DepthTexture().Valid() {
		t.Fatal("expected valid depth texture")
	}

	// Verify non-owning GPUTexture wrappers do not close underlying textures when Close() is called.
	for i := range rt.ColorCount() {
		gt := rt.ColorGPUTexture(i)
		if gt == nil || !gt.Valid() || gt.Owned() {
			t.Fatalf("ColorGPUTexture(%d) invalid or unexpectedly owned", i)
		}
		if err := gt.Close(); err != nil {
			t.Fatalf("non-owning ColorGPUTexture(%d).Close: %v", i, err)
		}
		if !rt.ColorTextureAt(i).Valid() {
			t.Fatalf("closing non-owning ColorGPUTexture(%d) closed underlying gpu.Texture", i)
		}
	}

	// Verify exact VRAM tracking: RGBA16F (8B) + RGBA8 (4B) + R32F (4B) + RG8 (2B) + Depth32F (4B) = 22 B/px.
	wantBytes16x8 := uint64(16 * 8 * (8 + 4 + 4 + 2 + 4))
	if rt.ByteSize() != wantBytes16x8 {
		t.Fatalf("ByteSize(16x8) = %d, want %d", rt.ByteSize(), wantBytes16x8)
	}
	afterAlloc := render3d.ResourceSummary()
	if got := afterAlloc.TextureBytes - before.TextureBytes; got != wantBytes16x8 {
		t.Fatalf("Resources() texture bytes delta = %d, want %d", got, wantBytes16x8)
	}
	if got := afterAlloc.TextureCount - before.TextureCount; got != 5 {
		t.Fatalf("Resources() texture count delta = %d, want 5 (4 color + 1 depth)", got)
	}

	// Per-attachment sampler overrides.
	if opts := rt.ColorSamplerOptions(1); opts.MinFilter != gpu.FilterNearest || opts.MagFilter != gpu.FilterNearest {
		t.Fatalf("attachment 1 sampler = %+v, want nearest", opts)
	}
	samp1, err := rt.ColorSampler(dev, 1)
	if err != nil || samp1 == nil || !samp1.Valid() {
		t.Fatalf("ColorSampler(1) = (%v, %v)", samp1, err)
	}

	// Failed Resize must be transactional and preserve all existing attachments and generation.
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 {
		if resized, err := rt.Resize(dev, maxDim+1, 8); err == nil || resized {
			t.Fatalf("oversized Resize = (%v, %v), want error", resized, err)
		}
	}
	if !rt.Valid() || rt.Width() != 16 || rt.Height() != 8 || rt.Generation() != 1 {
		t.Fatal("failed Resize corrupted MRT state")
	}

	// Record a pass into rt, then call Resize mid-encoder BEFORE Finish/Submit!
	// Old textures must stay valid until BeginFrame() so the recorded pass executes without error.
	enc := dev.BeginEncoder()
	pass1 := rt.BeginClearPass(enc, []core.Color{core.RGB(0xff0000), core.RGB(0x00ff00)}, 1.0)
	if pass1 == nil {
		t.Fatal("BeginClearPass returned nil")
	}
	pass1.End()

	oldTex0 := rt.ColorTextureAt(0)
	oldTex2 := rt.ColorTextureAt(2)
	oldDepth := rt.DepthTexture()
	oldGPUTex1 := rt.ColorGPUTexture(1)

	resized, err := rt.Resize(dev, 32, 16)
	if err != nil || !resized {
		t.Fatalf("mid-encoder Resize(32,16) = (%v, %v), want (true, nil)", resized, err)
	}
	if rt.Generation() != 2 || rt.Width() != 32 || rt.Height() != 16 {
		t.Fatalf("after Resize: gen=%d size=%dx%d", rt.Generation(), rt.Width(), rt.Height())
	}
	if !oldTex0.Valid() || !oldTex2.Valid() || !oldDepth.Valid() || !oldGPUTex1.Valid() {
		t.Fatal("mid-encoder Resize closed old textures before BeginFrame")
	}
	if rt.ColorTextureAt(0) == oldTex0 || rt.ColorGPUTexture(1) == oldGPUTex1 {
		t.Fatal("Resize did not replace attachment textures and GPUTexture wrappers")
	}
	if rt.ColorGPUTexture(1).Width() != 32 || rt.ColorGPUTexture(1).Height() != 16 {
		t.Fatalf("resized ColorGPUTexture(1) dims = %dx%d, want 32x16", rt.ColorGPUTexture(1).Width(), rt.ColorGPUTexture(1).Height())
	}

	// Record a second pass on the resized target in the same encoder and submit.
	pass2 := rt.BeginClearPass(enc, []core.Color{core.RGB(0x0000ff)}, 1.0)
	if pass2 == nil {
		t.Fatal("second BeginClearPass returned nil")
	}
	pass2.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("GPU error after mid-encoder MRT Resize: %v", err)
	}

	// During the frame, both active and retired textures are tracked; BeginFrame drains retired ones.
	wantBytes32x16 := uint64(32 * 16 * (8 + 4 + 4 + 2 + 4))
	duringFrame := render3d.ResourceSummary()
	if got := duringFrame.TextureBytes - before.TextureBytes; got != wantBytes16x8+wantBytes32x16 {
		t.Fatalf("during-frame TextureBytes delta = %d, want %d (active + retired)", got, wantBytes16x8+wantBytes32x16)
	}

	rt.BeginFrame()
	if oldTex0.Valid() || oldTex2.Valid() || oldDepth.Valid() {
		t.Fatal("BeginFrame did not release retired textures")
	}
	afterBeginFrame := render3d.ResourceSummary()
	if got := afterBeginFrame.TextureBytes - before.TextureBytes; got != wantBytes32x16 {
		t.Fatalf("after BeginFrame TextureBytes delta = %d, want %d", got, wantBytes32x16)
	}
	if got := afterBeginFrame.TextureCount - before.TextureCount; got != 5 {
		t.Fatalf("after BeginFrame TextureCount delta = %d, want 5", got)
	}

	// Close must leave zero leaked resources.
	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if rt.Valid() || rt.ColorCount() != 0 || rt.ColorTextureAt(0) != nil || rt.ColorGPUTexture(0) != nil || rt.ByteSize() != 0 {
		t.Fatal("RenderTexture still reports live state after Close")
	}
	afterClose := render3d.ResourceSummary()
	if afterClose.TextureBytes != before.TextureBytes || afterClose.TextureCount != before.TextureCount {
		t.Fatalf("VRAM leak after Close: before=%+v after=%+v", before, afterClose)
	}
}

func TestMRTMSAAResolveAndVRAM(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	if !dev.Features().MSAA4x {
		t.Skip("device does not support 4x MSAA")
	}

	before := render3d.ResourceSummary()

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "mrt-msaa",
		Width:       16,
		Height:      16,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 4,
		ColorAttachments: []render3d.RenderAttachmentDesc{
			{Label: "msaa.hdr", Format: gpu.FormatRGBA16Float},
			{Label: "msaa.albedo", Format: gpu.FormatRGBA8Unorm},
		},
	})
	if err != nil {
		t.Fatalf("NewRenderTexture 4x MSAA MRT: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	if rt.SampleCount() != 4 || rt.ColorCount() != 2 {
		t.Fatalf("SampleCount=%d ColorCount=%d, want 4 and 2", rt.SampleCount(), rt.ColorCount())
	}
	for i := range 2 {
		if rt.ColorAttachmentTexture(i) == nil || rt.ColorTextureAt(i) == nil {
			t.Fatalf("attachment %d missing MSAA or resolve texture", i)
		}
		if rt.ColorAttachmentTexture(i) == rt.ColorTextureAt(i) {
			t.Fatalf("attachment %d MSAA texture must be distinct from single-sampled resolve texture", i)
		}
		if rt.ColorGPUTexture(i).Texture() != rt.ColorTextureAt(i) {
			t.Fatalf("ColorGPUTexture(%d) must wrap the single-sampled resolve texture", i)
		}
	}

	// Expected VRAM:
	// att0 RGBA16F (8B/px): 4x MSAA + 1x resolve = 5 * 16 * 16 * 8
	// att1 RGBA8   (4B/px): 4x MSAA + 1x resolve = 5 * 16 * 16 * 4
	// depth24Plus  (4B/px): 4x MSAA              = 4 * 16 * 16 * 4
	wantBytes := uint64(16*16) * (5*8 + 5*4 + 4*4)
	if rt.ByteSize() != wantBytes {
		t.Fatalf("MSAA MRT ByteSize = %d, want %d", rt.ByteSize(), wantBytes)
	}
	afterAlloc := render3d.ResourceSummary()
	if got := afterAlloc.TextureBytes - before.TextureBytes; got != wantBytes {
		t.Fatalf("MSAA MRT Resources() delta = %d, want %d", got, wantBytes)
	}

	// Render into the 4x MSAA MRT with a multi-target CustomMaterial and verify both resolved textures.
	mrtMat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "mrt-msaa-writer",
		Language:     render3d.ShaderWGSL,
		Source:       mrtFullscreenWrite2WGSL,
		ColorTargets: rt.ColorTargets(),
		DepthFormat:  rt.DepthFormat(),
		SampleCount:  4,
		Params: []render3d.ShaderParamDesc{
			{Name: "color0", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 2.0, Y: 0.5, Z: 0.25, W: 1.0}},
			{Name: "color1", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 0.2, Y: 0.8, Z: 0.6, W: 1.0}},
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial MSAA MRT: %v", err)
	}
	t.Cleanup(func() { _ = mrtMat.Close() })

	quad, err := render3d.UploadMesh(nil, dev, mrtFullscreenQuadMesh(0.5), render3d.MeshUpload{Label: "mrt-msaa-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	enc := dev.BeginEncoder()
	pass := rt.BeginClearPass(enc, []core.Color{core.Transparent, core.Transparent}, 1.0)
	mrtMat.Draw(pass, quad)
	pass.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("MSAA MRT GPU error: %v", err)
	}

	p0 := mrtReadRGBA16FloatPixel(t, dev, rt.ColorTextureAt(0), 8, 8)
	if math.Abs(float64(p0[0]-2.0)) > 0.05 || math.Abs(float64(p0[1]-0.5)) > 0.05 || math.Abs(float64(p0[2]-0.25)) > 0.05 {
		t.Fatalf("resolved MSAA att0 HDR pixel = %v, want ~(2.0, 0.5, 0.25, 1.0)", p0)
	}
	p1 := mrtReadRGBA8Pixel(t, dev, rt.ColorTextureAt(1), 8, 8)
	mrtAssertCloseU8(t, "resolved MSAA att1.R", p1.R, 51, 3)
	mrtAssertCloseU8(t, "resolved MSAA att1.G", p1.G, 204, 3)
	mrtAssertCloseU8(t, "resolved MSAA att1.B", p1.B, 153, 3)

	_ = mrtMat.Close()
	_ = quad.Close()
	_ = rt.Close()
	afterClose := render3d.ResourceSummary()
	if afterClose.TextureBytes != before.TextureBytes || afterClose.TextureCount != before.TextureCount {
		t.Fatalf("MSAA MRT VRAM leak: before=%+v after=%+v", before, afterClose)
	}
}

func TestCustomMaterialMRTValidationAndCompileCheck(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Cross-backend CompileCheckDesc for 3-target mixed-format MRT WGSL shader.
	desc := render3d.CustomShaderDesc{
		Label:       "mrt-compile-check",
		Language:    render3d.ShaderWGSL,
		Source:      mrtFullscreenWrite3WGSL,
		DepthFormat: gpu.FormatDepth24Plus,
		ColorTargets: []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA16Float},
			{Format: gpu.FormatRGBA8Unorm, Blend: gpu.BlendAlpha(), WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatR32Float},
		},
		Params: []render3d.ShaderParamDesc{
			{Name: "hdr_val", Kind: render3d.ParamVec4},
			{Name: "norm_val", Kind: render3d.ParamVec4},
			{Name: "scalar_val", Kind: render3d.ParamFloat},
		},
	}
	if err := render3d.CompileCheckDesc(desc); err != nil {
		t.Fatalf("CompileCheckDesc(3-target MRT): %v", err)
	}

	// Verify Clone deep-copies ColorTargets and Blend pointers.
	cloned := desc.Clone()
	cloned.ColorTargets[1].Format = gpu.FormatR8Unorm
	cloned.ColorTargets[1].Blend.Color.SrcFactor = gpu.BlendZero
	if desc.ColorTargets[1].Format != gpu.FormatRGBA8Unorm || desc.ColorTargets[1].Blend.Color.SrcFactor != gpu.BlendSrcAlpha {
		t.Fatal("CustomShaderDesc.Clone aliased ColorTargets or Blend pointer")
	}

	// Reject combining ColorTargets with ColorFormat or Blend.
	conflictFmt := desc.Clone()
	conflictFmt.ColorFormat = gpu.FormatRGBA8Unorm
	if err := conflictFmt.Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("ColorFormat + ColorTargets = %v, want ErrInvalidCustomMaterial", err)
	}
	conflictBlend := desc.Clone()
	conflictBlend.Blend = gpu.BlendOpaque()
	if err := conflictBlend.Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("Blend + ColorTargets = %v, want ErrInvalidCustomMaterial", err)
	}

	// Reject Kage with > 1 ColorTargets.
	kageMRT := render3d.CustomShaderDesc{
		Label:    "kage-mrt",
		Language: render3d.ShaderKage,
		Source:   "func Surface(uv vec2) vec4 { return vec4(1, 0, 0, 1) }",
		ColorTargets: []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA8Unorm},
			{Format: gpu.FormatRGBA8Unorm},
		},
	}
	if err := kageMRT.Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("ShaderKage MRT = %v, want ErrInvalidCustomMaterial", err)
	}

	// Reject depth/compressed/import-only formats and invalid WriteMask in ColorTargets.
	badTarget := desc.Clone()
	badTarget.ColorTargets[2].Format = gpu.FormatDepth32Float
	if err := badTarget.Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("depth format in ColorTargets = %v, want ErrInvalidCustomMaterial", err)
	}
	badMask := desc.Clone()
	badMask.ColorTargets[0].WriteMask = gpu.ColorWriteMask(0x80)
	if err := badMask.Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("invalid WriteMask in ColorTargets = %v, want ErrInvalidCustomMaterial", err)
	}

	// Reject exceeding MaxColorAttachments on device.
	maxAtts := int(dev.Limits().MaxColorAttachments)
	tooMany := desc.Clone()
	tooMany.ColorTargets = make([]gpu.ColorTargetState, maxAtts+1)
	for i := range tooMany.ColorTargets {
		tooMany.ColorTargets[i] = gpu.ColorTargetState{Format: gpu.FormatRGBA8Unorm}
	}
	if _, err := render3d.NewCustomMaterial(nil, dev, tooMany); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("NewCustomMaterial > MaxColorAttachments = %v, want ErrInvalidCustomMaterial", err)
	}
}

func TestMRTCustomMaterialEndToEndSoftwareRenderer(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Allocate 3-attachment mixed-format MRT + depth:
	//   @location(0): RGBA16Float (HDR > 1.0)
	//   @location(1): RGBA8Unorm
	//   @location(2): R32Float
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "gbuf-3",
		Width:       32,
		Height:      32,
		DepthFormat: gpu.FormatDepth24Plus,
		ColorAttachments: []render3d.RenderAttachmentDesc{
			{Label: "hdr", Format: gpu.FormatRGBA16Float},
			{Label: "norm", Format: gpu.FormatRGBA8Unorm},
			{Label: "scalar", Format: gpu.FormatR32Float},
		},
	})
	if err != nil {
		t.Fatalf("NewRenderTexture MRT: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })

	// Pass 1 writer material targeting all 3 attachments.
	writer, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "mrt-writer",
		Language:     render3d.ShaderWGSL,
		Source:       mrtFullscreenWrite3WGSL,
		ColorTargets: rt.ColorTargets(),
		DepthFormat:  rt.DepthFormat(),
		Params: []render3d.ShaderParamDesc{
			{Name: "hdr_val", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 3.2, Y: 0.25, Z: 0.1, W: 1.0}},
			{Name: "norm_val", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 0.1, Y: 0.6, Z: 0.9, W: 1.0}},
			{Name: "scalar_val", Kind: render3d.ParamFloat, Default: float32(0.4)},
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial writer: %v", err)
	}
	t.Cleanup(func() { _ = writer.Close() })

	if writer.ColorTargetCount() != 3 || len(writer.ColorTargets()) != 3 {
		t.Fatalf("writer ColorTargetCount = %d, want 3", writer.ColorTargetCount())
	}

	// Pass 2 consumer material binding all 3 MRT attachments via ColorGPUTexture(0..2).
	consumer, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:       "mrt-consumer",
		Language:    render3d.ShaderWGSL,
		Source:      mrtComposite3WGSL,
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		Params: []render3d.ShaderParamDesc{
			{Name: "tex0", Kind: render3d.ParamTexture},
			{Name: "tex1", Kind: render3d.ParamTexture},
			{Name: "tex2", Kind: render3d.ParamTexture},
		},
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial consumer: %v", err)
	}
	t.Cleanup(func() { _ = consumer.Close() })

	nearestSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	t.Cleanup(func() { _ = nearestSamp.Close() })

	if err := consumer.SetTexture("tex0", rt.ColorGPUTexture(0), nearestSamp); err != nil {
		t.Fatalf("SetTexture tex0: %v", err)
	}
	if err := consumer.SetTexture("tex1", rt.ColorGPUTexture(1), nearestSamp); err != nil {
		t.Fatalf("SetTexture tex1: %v", err)
	}
	if err := consumer.SetTexture("tex2", rt.ColorGPUTexture(2), nearestSamp); err != nil {
		t.Fatalf("SetTexture tex2: %v", err)
	}
	if err := consumer.Sync(dev); err != nil {
		t.Fatalf("consumer.Sync: %v", err)
	}

	quad, err := render3d.UploadMesh(nil, dev, mrtFullscreenQuadMesh(0.5), render3d.MeshUpload{Label: "mrt-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	// Also verify ClearPassDesc defaults missing clears to transparent black, and LoadPassDesc preserves prior contents.
	clearDesc := rt.ClearPassDesc("mrt-pass", []core.Color{core.RGB(0x102030)}, 1.0)
	if len(clearDesc.ColorAttachments) != 3 {
		t.Fatalf("ClearPassDesc attachments = %d, want 3", len(clearDesc.ColorAttachments))
	}
	if clearDesc.ColorAttachments[1].ClearColor != core.Transparent || clearDesc.ColorAttachments[2].ClearColor != core.Transparent {
		t.Fatalf("missing clears should default to transparent, got %v %v",
			clearDesc.ColorAttachments[1].ClearColor, clearDesc.ColorAttachments[2].ClearColor)
	}

	enc := dev.BeginEncoder()
	p1 := enc.BeginRenderPass(clearDesc)
	writer.Draw(p1, quad)
	p1.End()

	// Continuation pass with LoadPassDesc (no draws) must preserve all 3 MRT attachments.
	pLoad := rt.BeginLoadPass(enc)
	pLoad.End()

	// Pass 2: sample all 3 MRT attachments into main swapchain.
	p2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "composite",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	consumer.Draw(p2, quad)
	p2.End()
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("MRT software GPU error: %v", err)
	}

	// Verify each attachment directly.
	hdrPx := mrtReadRGBA16FloatPixel(t, dev, rt.ColorTextureAt(0), 16, 16)
	if math.Abs(float64(hdrPx[0]-3.2)) > 0.05 || math.Abs(float64(hdrPx[1]-0.25)) > 0.05 {
		t.Fatalf("att0 HDR pixel = %v, want ~(3.2, 0.25, 0.1, 1.0)", hdrPx)
	}
	normPx := mrtReadRGBA8Pixel(t, dev, rt.ColorTextureAt(1), 16, 16)
	mrtAssertCloseU8(t, "att1.R", normPx.R, 26, 3)
	mrtAssertCloseU8(t, "att1.G", normPx.G, 153, 3)
	mrtAssertCloseU8(t, "att1.B", normPx.B, 230, 3)
	scalarVal := mrtReadR32FloatPixel(t, dev, rt.ColorTextureAt(2), 16, 16)
	if math.Abs(float64(scalarVal-0.4)) > 0.01 {
		t.Fatalf("att2 R32Float pixel = %v, want ~0.4", scalarVal)
	}

	// Verify Pass 2 composited output on swapchain:
	// R = 3.2 * 0.25 = 0.8 (204), G = 0.6 (153), B = 0.4 (102).
	img := sr.Image()
	px := img.RGBAAt(16, 16)
	mrtAssertCloseU8(t, "composite.R", px.R, 204, 4)
	mrtAssertCloseU8(t, "composite.G", px.G, 153, 4)
	mrtAssertCloseU8(t, "composite.B", px.B, 102, 4)
	mrtAssertCloseU8(t, "composite.A", px.A, 255, 1)
}

func TestMRTRetainedDeviceLossAndView(t *testing.T) {
	const size = 24
	var (
		rt       *render3d.RenderTexture
		writer   *render3d.CustomMaterial
		consumer *render3d.CustomMaterial
		quad     *render3d.GPUMesh
		samp     *render3d.GPUSampler
		frames   int
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "retained-mrt",
			Style:  core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			OnReady: func(dev *gpu.Device) {
				if rt != nil {
					return
				}
				var err error
				rt, err = render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
					Label:       "view-mrt",
					Width:       size,
					Height:      size,
					DepthFormat: gpu.FormatDepth24Plus,
					Retained:    true,
					ColorAttachments: []render3d.RenderAttachmentDesc{
						{Label: "albedo", Format: gpu.FormatRGBA16Float},
						{Label: "extra", Format: gpu.FormatRGBA8Unorm},
					},
				})
				if err != nil {
					t.Fatalf("NewRenderTexture MRT: %v", err)
				}
				writer, err = render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
					Label:        "view-mrt-writer",
					Language:     render3d.ShaderWGSL,
					Source:       mrtFullscreenWrite2WGSL,
					ColorTargets: rt.ColorTargets(),
					DepthFormat:  rt.DepthFormat(),
					Retained:     true,
					Params: []render3d.ShaderParamDesc{
						{Name: "color0", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 0.8, Y: 0.0, Z: 0.4, W: 1.0}},
						{Name: "color1", Kind: render3d.ParamVec4, Default: math3d.Vec4{X: 0.0, Y: 0.6, Z: 0.8, W: 1.0}},
					},
				})
				if err != nil {
					t.Fatalf("NewCustomMaterial writer: %v", err)
				}
				consumer, err = render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
					Label:       "view-mrt-consumer",
					Language:    render3d.ShaderWGSL,
					Source:      mrtComposite2WGSL,
					ColorFormat: dev.SurfaceFormat(),
					Retained:    true,
					Params: []render3d.ShaderParamDesc{
						{Name: "tex0", Kind: render3d.ParamTexture},
						{Name: "tex1", Kind: render3d.ParamTexture},
					},
				})
				if err != nil {
					t.Fatalf("NewCustomMaterial consumer: %v", err)
				}
				sampOpts := render3d.SamplerNearestClamp()
				sampOpts.Retained = true
				samp, err = render3d.NewGPUSampler(cx, dev, sampOpts)
				if err != nil {
					t.Fatalf("NewGPUSampler: %v", err)
				}
				if err := consumer.SetTexture("tex0", rt.ColorGPUTexture(0), samp); err != nil {
					t.Fatalf("SetTexture tex0: %v", err)
				}
				if err := consumer.SetTexture("tex1", rt.ColorGPUTexture(1), samp); err != nil {
					t.Fatalf("SetTexture tex1: %v", err)
				}
				if err := consumer.Sync(dev); err != nil {
					t.Fatalf("consumer.Sync: %v", err)
				}
				quad, err = render3d.UploadMesh(cx, dev, mrtFullscreenQuadMesh(0.5), render3d.MeshUpload{
					Label:    "view-mrt-quad",
					Retained: true,
				})
				if err != nil {
					t.Fatalf("UploadMesh: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				frames++
				rt.BeginFrame()
				writer.BeginFrame()
				consumer.BeginFrame()

				// Pass 1: write distinct outputs to @location(0) and @location(1).
				p1 := frame.BeginRenderPass(rt.ClearPassDesc("mrt-pass", []core.Color{core.Transparent, core.Transparent}, 1.0))
				writer.Draw(p1, quad)
				p1.End()

				// Pass 2: sample both ColorGPUTexture(0) and ColorGPUTexture(1) onto main surface.
				p2 := frame.BeginRenderPass(gpu.RenderPassDesc{
					Label: "present",
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000000),
					}},
				})
				consumer.Draw(p2, quad)
				p2.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	checkFrame := func() {
		t.Helper()
		before := frames
		app.Advance(16 * time.Millisecond)
		if frames == before {
			t.Fatal("OnFrame did not run")
		}
		img, err := app.GPUReadPixels("id:retained-mrt")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		// Expected: R = 0.8 (204), G = 0.6 (153), B = 0.5*0.4 + 0.5*0.8 = 0.6 (153).
		px := img.RGBAAt(size/2, size/2)
		mrtAssertCloseU8(t, "view.R", px.R, 204, 4)
		mrtAssertCloseU8(t, "view.G", px.G, 153, 4)
		mrtAssertCloseU8(t, "view.B", px.B, 153, 4)
	}

	checkFrame()
	firstRT, firstWriter, firstConsumer := rt, writer, consumer

	app.TriggerGPUDeviceLost("id:retained-mrt", nsgotest.GPULostContextLost, "context lost")
	if firstRT.Valid() || firstWriter.Valid() || firstConsumer.Valid() {
		t.Fatalf("resources still valid while device lost: rt=%v writer=%v consumer=%v",
			firstRT.Valid(), firstWriter.Valid(), firstConsumer.Valid())
	}

	app.RestoreGPUDevice("id:retained-mrt")
	if rt != firstRT || !firstRT.Valid() || !firstRT.ColorGPUTexture(0).Valid() || !firstRT.ColorGPUTexture(1).Valid() {
		t.Fatalf("retained MRT RenderTexture not restored: same=%v valid=%v", rt == firstRT, firstRT.Valid())
	}
	if writer != firstWriter || !firstWriter.Valid() || consumer != firstConsumer || !firstConsumer.Valid() {
		t.Fatalf("retained MRT CustomMaterials not restored: writer=%v consumer=%v", firstWriter.Valid(), firstConsumer.Valid())
	}
	checkFrame()
}

func TestMRTSurvivesReactiveEffectReruns(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	var (
		tick = core.NewSignal(root, 0)
		rt   *render3d.RenderTexture
	)
	root.Effect(func() {
		_ = tick.Get()
		if rt == nil {
			var err error
			rt, err = render3d.NewRenderTexture(root, dev, render3d.RenderTextureDesc{
				Label:       "reactive-mrt",
				Width:       16,
				Height:      16,
				DepthFormat: gpu.FormatDepth24Plus,
				ColorAttachments: []render3d.RenderAttachmentDesc{
					{Label: "albedo", Format: gpu.FormatRGBA16Float},
					{Label: "normal", Format: gpu.FormatRGBA8Unorm},
				},
			})
			if err != nil {
				t.Fatalf("NewRenderTexture inside Effect: %v", err)
			}
		}
	})

	// Re-running the Effect disposes the previous Effect child scope, but rt must
	// remain alive because runInScope/ownedChildScope bound ownership to root.
	tick.Set(1)
	if !rt.Valid() || !rt.ColorTextureAt(0).Valid() || !rt.ColorTextureAt(1).Valid() {
		t.Fatal("MRT RenderTexture was prematurely disposed by reactive Effect rerun")
	}
	if resized, err := rt.Resize(dev, 32, 32); err != nil || !resized {
		t.Fatalf("Resize after Effect rerun = (%v, %v), want (true, nil)", resized, err)
	}
	tick.Set(2)
	if !rt.Valid() || rt.Width() != 32 || !rt.ColorGPUTexture(1).Valid() {
		t.Fatal("resized MRT RenderTexture did not survive subsequent Effect rerun")
	}

	root.Dispose()
	if rt.Valid() {
		t.Fatal("MRT RenderTexture remained valid after root scope disposal")
	}
}

package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// RenderPassTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame], allowing pass-ordered helpers ([FramebufferSnapshot], [CopyColorPass], and [RenderTexture.GenerateMipmapsPass]) to record render passes into either a headless encoder or a live gpu.View frame.
type RenderPassTarget interface {
	BeginRenderPass(desc gpu.RenderPassDesc) *gpu.RenderPass
}

func isNilPassTarget(t RenderPassTarget) bool {
	if t == nil {
		return true
	}
	switch v := t.(type) {
	case *gpu.Encoder:
		return v == nil
	case *gpu.Frame:
		return v == nil
	default:
		return false
	}
}

const copyColor2DWGSL = `
@group(0) @binding(0) var copy_src_tex: texture_2d<f32>;
@group(0) @binding(1) var copy_src_samp: sampler;

struct CopyVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_copy(@builtin(vertex_index) vid: u32) -> CopyVertexOut {
	var out: CopyVertexOut;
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
fn fs_copy(in: CopyVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(copy_src_tex, copy_src_samp, in.uv, 0.0);
}
`

const copyColor2DMipWGSL = `
struct CopySubresourceParams {
	lod: f32,
	layer: i32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var copy_src_tex: texture_2d<f32>;
@group(0) @binding(1) var copy_src_samp: sampler;
@group(0) @binding(2) var<uniform> copy_params: CopySubresourceParams;

struct CopyVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_copy(@builtin(vertex_index) vid: u32) -> CopyVertexOut {
	var out: CopyVertexOut;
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
fn fs_copy(in: CopyVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(copy_src_tex, copy_src_samp, in.uv, copy_params.lod);
}
`

const copyColor2DArrayWGSL = `
struct CopySubresourceParams {
	lod: f32,
	layer: i32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var copy_src_tex: texture_2d_array<f32>;
@group(0) @binding(1) var copy_src_samp: sampler;
@group(0) @binding(2) var<uniform> copy_params: CopySubresourceParams;

struct CopyVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_copy(@builtin(vertex_index) vid: u32) -> CopyVertexOut {
	var out: CopyVertexOut;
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
fn fs_copy(in: CopyVertexOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(copy_src_tex, copy_src_samp, in.uv, copy_params.layer, copy_params.lod);
}
`

const mipDownsample2DWGSL = `
struct MipDownsampleParams {
	src_size: vec2<f32>,
	dst_size: vec2<f32>,
	layer: i32,
	pad0: i32,
	pad1: i32,
	pad2: i32,
}

@group(0) @binding(0) var mip_src_tex: texture_2d<f32>;
@group(0) @binding(1) var mip_src_samp: sampler;
@group(0) @binding(2) var<uniform> mip_params: MipDownsampleParams;

struct MipVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_mip(@builtin(vertex_index) vid: u32) -> MipVertexOut {
	var out: MipVertexOut;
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
fn fs_mip(in: MipVertexOut) -> @location(0) vec4<f32> {
	let dst_xy = floor(in.uv * mip_params.dst_size);
	let max_src = mip_params.src_size - vec2<f32>(1.0, 1.0);
	let sx0 = min(dst_xy.x * 2.0, max_src.x);
	let sy0 = min(dst_xy.y * 2.0, max_src.y);
	let sx1 = min(sx0 + 1.0, max_src.x);
	let sy1 = min(sy0 + 1.0, max_src.y);
	let u0 = (sx0 + 0.5) / mip_params.src_size.x;
	let u1 = (sx1 + 0.5) / mip_params.src_size.x;
	let v0 = (sy0 + 0.5) / mip_params.src_size.y;
	let v1 = (sy1 + 0.5) / mip_params.src_size.y;
	let c00 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u0, v0), 0.0);
	let c10 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u1, v0), 0.0);
	let c01 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u0, v1), 0.0);
	let c11 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u1, v1), 0.0);
	return (c00 + c10 + c01 + c11) * 0.25;
}
`

const mipDownsample2DArrayWGSL = `
struct MipDownsampleParams {
	src_size: vec2<f32>,
	dst_size: vec2<f32>,
	layer: i32,
	pad0: i32,
	pad1: i32,
	pad2: i32,
}

@group(0) @binding(0) var mip_src_tex: texture_2d_array<f32>;
@group(0) @binding(1) var mip_src_samp: sampler;
@group(0) @binding(2) var<uniform> mip_params: MipDownsampleParams;

struct MipVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_mip(@builtin(vertex_index) vid: u32) -> MipVertexOut {
	var out: MipVertexOut;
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
fn fs_mip(in: MipVertexOut) -> @location(0) vec4<f32> {
	let dst_xy = floor(in.uv * mip_params.dst_size);
	let max_src = mip_params.src_size - vec2<f32>(1.0, 1.0);
	let sx0 = min(dst_xy.x * 2.0, max_src.x);
	let sy0 = min(dst_xy.y * 2.0, max_src.y);
	let sx1 = min(sx0 + 1.0, max_src.x);
	let sy1 = min(sy0 + 1.0, max_src.y);
	let u0 = (sx0 + 0.5) / mip_params.src_size.x;
	let u1 = (sx1 + 0.5) / mip_params.src_size.x;
	let v0 = (sy0 + 0.5) / mip_params.src_size.y;
	let v1 = (sy1 + 0.5) / mip_params.src_size.y;
	let c00 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u0, v0), mip_params.layer, 0.0);
	let c10 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u1, v0), mip_params.layer, 0.0);
	let c01 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u0, v1), mip_params.layer, 0.0);
	let c11 = textureSampleLevel(mip_src_tex, mip_src_samp, vec2<f32>(u1, v1), mip_params.layer, 0.0);
	return (c00 + c10 + c01 + c11) * 0.25;
}
`

var (
	copyColor2DOnce        sync.Once
	copyColor2DMod         *gpu.ShaderModule
	copyColor2DErr         error
	copyColor2DMipOnce     sync.Once
	copyColor2DMipMod      *gpu.ShaderModule
	copyColor2DMipErr      error
	copyColor2DArrayOnce   sync.Once
	copyColor2DArrayMod    *gpu.ShaderModule
	copyColor2DArrayErr    error
	mipDownsample2DOnce    sync.Once
	mipDownsample2DMod     *gpu.ShaderModule
	mipDownsample2DErr     error
	mipDownsample2DArrOnce sync.Once
	mipDownsample2DArrMod  *gpu.ShaderModule
	mipDownsample2DArrErr  error
)

func getCopyColor2DShader() (*gpu.ShaderModule, error) {
	copyColor2DOnce.Do(func() {
		copyColor2DMod, copyColor2DErr = gpu.CompileWGSL(copyColor2DWGSL)
	})
	return copyColor2DMod, copyColor2DErr
}

func getCopyColor2DMipShader() (*gpu.ShaderModule, error) {
	copyColor2DMipOnce.Do(func() {
		copyColor2DMipMod, copyColor2DMipErr = gpu.CompileWGSL(copyColor2DMipWGSL)
	})
	return copyColor2DMipMod, copyColor2DMipErr
}

func getCopyColor2DArrayShader() (*gpu.ShaderModule, error) {
	copyColor2DArrayOnce.Do(func() {
		copyColor2DArrayMod, copyColor2DArrayErr = gpu.CompileWGSL(copyColor2DArrayWGSL)
	})
	return copyColor2DArrayMod, copyColor2DArrayErr
}

func getMipDownsample2DShader() (*gpu.ShaderModule, error) {
	mipDownsample2DOnce.Do(func() {
		mipDownsample2DMod, mipDownsample2DErr = gpu.CompileWGSL(mipDownsample2DWGSL)
	})
	return mipDownsample2DMod, mipDownsample2DErr
}

func getMipDownsample2DArrayShader() (*gpu.ShaderModule, error) {
	mipDownsample2DArrOnce.Do(func() {
		mipDownsample2DArrMod, mipDownsample2DArrErr = gpu.CompileWGSL(mipDownsample2DArrayWGSL)
	})
	return mipDownsample2DArrMod, mipDownsample2DArrErr
}

const mipDownsampleUniformSize = 32

// mipDownsampler generates mip levels 1..MipLevels-1 via pass-ordered 2x2 box-downsample passes routed through per-mip scratch textures so the target texture is never bound simultaneously as sampled input and render attachment.
type mipDownsampler struct {
	cx       *core.Scope
	label    string
	owner    string
	retained bool

	dev       *gpu.Device
	devEpoch  uint32
	srcTex    *gpu.Texture
	width     uint32
	height    uint32
	mipLevels uint32
	layers    uint32
	format    gpu.TextureFormat
	isArray   bool
	align     uint64

	samp          *gpu.Sampler
	downLayout    *gpu.BindGroupLayout
	copyLayout    *gpu.BindGroupLayout
	pipe2D        *gpu.Pipeline
	pipeArray     *gpu.Pipeline
	pipeCopy      *gpu.Pipeline
	paramBuf      *gpu.Buffer
	scratch       []*gpu.Texture
	srcMip0BG     *gpu.BindGroup
	scratchDownBG []*gpu.BindGroup
	scratchCopyBG []*gpu.BindGroup
	tracked       trackedResourceSet
}

func newMipDownsampler(cx *core.Scope, label, owner string, retained bool) *mipDownsampler {
	if label == "" {
		label = "render3d.mipgen"
	}
	if owner == "" {
		owner = "render_target"
	}
	return &mipDownsampler{
		cx:       cx,
		label:    label,
		owner:    owner,
		retained: retained,
	}
}

func (m *mipDownsampler) reset() error {
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	m.tracked.release()
	for _, bg := range m.scratchCopyBG {
		if bg != nil {
			record(bg.Close())
		}
	}
	m.scratchCopyBG = nil
	for _, bg := range m.scratchDownBG {
		if bg != nil {
			record(bg.Close())
		}
	}
	m.scratchDownBG = nil
	if m.srcMip0BG != nil {
		record(m.srcMip0BG.Close())
		m.srcMip0BG = nil
	}
	for _, s := range m.scratch {
		if s != nil {
			record(s.Close())
		}
	}
	m.scratch = nil
	if m.paramBuf != nil {
		record(m.paramBuf.Close())
		m.paramBuf = nil
	}
	if m.pipeCopy != nil {
		record(m.pipeCopy.Close())
		m.pipeCopy = nil
	}
	if m.pipeArray != nil {
		record(m.pipeArray.Close())
		m.pipeArray = nil
	}
	if m.pipe2D != nil {
		record(m.pipe2D.Close())
		m.pipe2D = nil
	}
	if m.copyLayout != nil {
		record(m.copyLayout.Close())
		m.copyLayout = nil
	}
	if m.downLayout != nil {
		record(m.downLayout.Close())
		m.downLayout = nil
	}
	if m.samp != nil {
		record(m.samp.Close())
		m.samp = nil
	}
	m.dev = nil
	m.devEpoch = 0
	m.srcTex = nil
	m.width, m.height, m.mipLevels, m.layers = 0, 0, 0, 0
	m.format = gpu.FormatUndefined
	m.isArray = false
	m.align = 0
	return first
}

func (m *mipDownsampler) Close() error {
	if m == nil {
		return nil
	}
	return m.reset()
}

func (m *mipDownsampler) ensure(dev *gpu.Device, tex *gpu.Texture) error {
	td := tex.Desc()
	if !samplerReadsFormat(dev, td.Format) {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers cannot read format %s to generate mipmaps on this device", td.Format)}
	}
	mips := max(td.MipLevels, 1)
	layers := max(td.Layers, 1)
	isArray := td.Dimension == gpu.Dim2DArray
	if m.dev == dev && m.devEpoch == dev.Epoch() && m.srcTex == tex &&
		m.width == td.Width && m.height == td.Height && m.mipLevels == mips &&
		m.layers == layers && m.format == td.Format && m.isArray == isArray &&
		m.pipe2D.Valid() && m.pipeCopy.Valid() && (!isArray || m.pipeArray.Valid()) &&
		m.srcMip0BG.Valid() {
		allValid := len(m.scratch) == int(mips-1)
		for _, s := range m.scratch {
			if !s.Valid() {
				allValid = false
				break
			}
		}
		if allValid {
			return nil
		}
	}
	_ = m.reset()

	var err error
	fail := func(e error) error {
		_ = m.reset()
		return e
	}

	m.samp, err = dev.CreateSampler(m.cx, gpu.SamplerDesc{
		Label:        m.label + ".sampler",
		MinFilter:    gpu.FilterNearest,
		MagFilter:    gpu.FilterNearest,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     m.retained,
	})
	if err != nil {
		return fail(err)
	}
	m.downLayout, err = dev.CreateBindGroupLayoutDesc(m.cx, gpu.BindGroupLayoutDesc{
		Label: m.label + ".down.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
		},
		Retained: m.retained,
	})
	if err != nil {
		return fail(err)
	}
	m.copyLayout, err = dev.CreateBindGroupLayoutDesc(m.cx, gpu.BindGroupLayoutDesc{
		Label: m.label + ".copy.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: m.retained,
	})
	if err != nil {
		return fail(err)
	}

	mod2D, err := getMipDownsample2DShader()
	if err != nil {
		return fail(err)
	}
	m.pipe2D, err = dev.CreatePipeline(m.cx, gpu.PipelineDesc{
		Label:     m.label + ".down2d",
		Layouts:   []*gpu.BindGroupLayout{m.downLayout},
		Vertex:    gpu.ShaderStage{Module: mod2D, EntryPoint: "vs_mip"},
		Fragment:  gpu.ShaderStage{Module: mod2D, EntryPoint: "fs_mip"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: td.Format, WriteMask: gpu.ColorWriteAll}},
		Retained:  m.retained,
	})
	if err != nil {
		return fail(err)
	}
	if isArray {
		modArr, err := getMipDownsample2DArrayShader()
		if err != nil {
			return fail(err)
		}
		m.pipeArray, err = dev.CreatePipeline(m.cx, gpu.PipelineDesc{
			Label:     m.label + ".down2darray",
			Layouts:   []*gpu.BindGroupLayout{m.downLayout},
			Vertex:    gpu.ShaderStage{Module: modArr, EntryPoint: "vs_mip"},
			Fragment:  gpu.ShaderStage{Module: modArr, EntryPoint: "fs_mip"},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: td.Format, WriteMask: gpu.ColorWriteAll}},
			Retained:  m.retained,
		})
		if err != nil {
			return fail(err)
		}
	}
	modCopy, err := getCopyColor2DShader()
	if err != nil {
		return fail(err)
	}
	m.pipeCopy, err = dev.CreatePipeline(m.cx, gpu.PipelineDesc{
		Label:     m.label + ".copy",
		Layouts:   []*gpu.BindGroupLayout{m.copyLayout},
		Vertex:    gpu.ShaderStage{Module: modCopy, EntryPoint: "vs_copy"},
		Fragment:  gpu.ShaderStage{Module: modCopy, EntryPoint: "fs_copy"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: td.Format, WriteMask: gpu.ColorWriteAll}},
		Retained:  m.retained,
	})
	if err != nil {
		return fail(err)
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	extraMips := uint32(0)
	if mips > 2 {
		extraMips = mips - 2
	}
	slotCount := uint64(layers) + uint64(extraMips)
	bufBytes := make([]byte, slotCount*align)
	writeSlot := func(slot uint64, srcW, srcH, dstW, dstH uint32, layer int32) {
		off := slot * align
		binary.LittleEndian.PutUint32(bufBytes[off+0:], math.Float32bits(float32(srcW)))
		binary.LittleEndian.PutUint32(bufBytes[off+4:], math.Float32bits(float32(srcH)))
		binary.LittleEndian.PutUint32(bufBytes[off+8:], math.Float32bits(float32(dstW)))
		binary.LittleEndian.PutUint32(bufBytes[off+12:], math.Float32bits(float32(dstH)))
		binary.LittleEndian.PutUint32(bufBytes[off+16:], uint32(layer))
	}
	mip1W, mip1H := gpu.MipSize(td.Width, td.Height, 1)
	for l := range layers {
		writeSlot(uint64(l), td.Width, td.Height, mip1W, mip1H, int32(l))
	}
	for mip := uint32(2); mip < mips; mip++ {
		sw, sh := gpu.MipSize(td.Width, td.Height, mip-1)
		dw, dh := gpu.MipSize(td.Width, td.Height, mip)
		writeSlot(uint64(layers)+uint64(mip-2), sw, sh, dw, dh, 0)
	}
	m.paramBuf, err = dev.CreateBuffer(m.cx, gpu.BufferDesc{
		Label:    m.label + ".params",
		Size:     uint64(len(bufBytes)),
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     bufBytes,
		Retained: m.retained,
	})
	if err != nil {
		return fail(err)
	}
	m.tracked.add(m.cx, GPUResource{
		Label: m.label + ".params",
		Kind:  GPUResourceBuffer,
		Bytes: uint64(len(bufBytes)),
		Owner: m.owner,
	})

	m.scratch = make([]*gpu.Texture, mips-1)
	m.scratchCopyBG = make([]*gpu.BindGroup, mips-1)
	if extraMips > 0 {
		m.scratchDownBG = make([]*gpu.BindGroup, extraMips)
	}
	var scratchBytes uint64
	for mip := uint32(1); mip < mips; mip++ {
		mw, mh := gpu.MipSize(td.Width, td.Height, mip)
		sTex, sErr := dev.CreateTexture(m.cx, gpu.TextureDesc{
			Label:     fmt.Sprintf("%s.scratch.mip%d", m.label, mip),
			Dimension: gpu.Dim2D,
			Width:     mw,
			Height:    mh,
			Layers:    1,
			MipLevels: 1,
			Format:    td.Format,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
			Retained:  m.retained,
		})
		if sErr != nil {
			return fail(sErr)
		}
		m.scratch[mip-1] = sTex
		scratchBytes += td.Format.ByteSize(mw, mh)

		copyBG, cErr := dev.CreateBindGroupDesc(m.cx, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.copy.mip%d", m.label, mip),
			Layout: m.copyLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: sTex},
				{Binding: 1, Sampler: m.samp},
			},
		})
		if cErr != nil {
			return fail(cErr)
		}
		m.scratchCopyBG[mip-1] = copyBG

		if mip < mips-1 {
			downBG, dErr := dev.CreateBindGroupDesc(m.cx, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.down.mip%d", m.label, mip),
				Layout: m.downLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: sTex},
					{Binding: 1, Sampler: m.samp},
					{Binding: 2, Buffer: m.paramBuf, Size: mipDownsampleUniformSize},
				},
			})
			if dErr != nil {
				return fail(dErr)
			}
			m.scratchDownBG[mip-1] = downBG
		}
	}
	m.tracked.add(m.cx, GPUResource{
		Label:  m.label + ".scratch",
		Kind:   GPUResourceTexture,
		Bytes:  scratchBytes,
		Format: td.Format.String(),
		Owner:  m.owner,
	})

	m.srcMip0BG, err = dev.CreateBindGroupDesc(m.cx, gpu.BindGroupDesc{
		Label:  m.label + ".src0",
		Layout: m.downLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Texture: tex},
			{Binding: 1, Sampler: m.samp},
			{Binding: 2, Buffer: m.paramBuf, Size: mipDownsampleUniformSize},
		},
	})
	if err != nil {
		return fail(err)
	}

	m.dev = dev
	m.devEpoch = dev.Epoch()
	m.srcTex = tex
	m.width = td.Width
	m.height = td.Height
	m.mipLevels = mips
	m.layers = layers
	m.format = td.Format
	m.isArray = isArray
	m.align = align
	return nil
}

func (m *mipDownsampler) Record(dev *gpu.Device, target RenderPassTarget, tex *gpu.Texture) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: mipmap target texture is not valid", ErrInvalidRenderTexture)
	}
	td := tex.Desc()
	if td.MipLevels <= 1 {
		return nil
	}
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: cannot generate mipmaps on multisampled texture", ErrInvalidRenderTexture)
	}
	if td.Dimension != gpu.Dim2D && td.Dimension != gpu.Dim2DArray {
		return fmt.Errorf("%w: mipmap shader fallback supports Dim2D and Dim2DArray textures", ErrInvalidRenderTexture)
	}
	if td.Usage&gpu.TextureSampled == 0 || td.Usage&gpu.TextureRenderAttachment == 0 {
		return fmt.Errorf("%w: texture requires TextureSampled and TextureRenderAttachment usage for mipmap generation", ErrInvalidRenderTexture)
	}
	if err := m.ensure(dev, tex); err != nil {
		return err
	}
	for layer := range m.layers {
		for mip := uint32(1); mip < m.mipLevels; mip++ {
			scratchTex := m.scratch[mip-1]
			downPass := target.BeginRenderPass(gpu.RenderPassDesc{
				Label: fmt.Sprintf("%s.down.l%d.m%d", m.label, layer, mip),
				ColorAttachments: []gpu.ColorAttachment{{
					Texture: scratchTex,
					LoadOp:  gpu.LoadClear,
					StoreOp: gpu.StoreStore,
				}},
			})
			if downPass == nil {
				return fmt.Errorf("%w: failed to begin mipmap downsample pass", ErrInvalidRenderTexture)
			}
			if mip == 1 {
				if m.isArray {
					downPass.SetPipeline(m.pipeArray)
				} else {
					downPass.SetPipeline(m.pipe2D)
				}
				downPass.SetBindGroup(0, m.srcMip0BG, uint32(uint64(layer)*m.align))
			} else {
				downPass.SetPipeline(m.pipe2D)
				downPass.SetBindGroup(0, m.scratchDownBG[mip-2], uint32((uint64(m.layers)+uint64(mip-2))*m.align))
			}
			downPass.Draw(3, 0)
			downPass.End()

			copyPass := target.BeginRenderPass(gpu.RenderPassDesc{
				Label: fmt.Sprintf("%s.copy.l%d.m%d", m.label, layer, mip),
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    tex,
					MipLevel:   mip,
					ArrayLayer: layer,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
				}},
			})
			if copyPass == nil {
				return fmt.Errorf("%w: failed to begin mipmap copy pass", ErrInvalidRenderTexture)
			}
			copyPass.SetPipeline(m.pipeCopy)
			copyPass.SetBindGroup(0, m.scratchCopyBG[mip-1])
			copyPass.Draw(3, 0)
			copyPass.End()
		}
	}
	return nil
}

// CopyColorPassOptions configures [NewCopyColorPass].
type CopyColorPassOptions struct {
	// Label names GPU resources and passes in capture tools.
	Label string
	// Filter selects the sampling filter used when blitting from source to destination. Zero ([gpu.FilterNearest]) performs exact 1:1 copies; use [gpu.FilterLinear] for scaled blits.
	Filter gpu.FilterMode
	// Retained opts into automatic GPU resource recreation after device loss.
	Retained bool
}

// CopyColorTarget selects a destination color attachment and subresource for [CopyColorPass.CopySubresource].
type CopyColorTarget struct {
	Texture    *gpu.Texture
	MipLevel   uint32
	ArrayLayer uint32
	LoadOp     gpu.LoadOp
}

type copyPipeKey struct {
	format gpu.TextureFormat
	kind   uint8 // 0 = 2D mip 0, 1 = 2D explicit mip, 2 = 2DArray explicit mip+layer
}

type copyParamKey struct {
	mip   uint32
	layer uint32
}

type copyBGKey struct {
	tex   *gpu.Texture
	param *gpu.Buffer // nil for fast-path 2D mip 0
}

// CopyColorPass copies a sampleable color [*gpu.Texture] into a renderable color attachment via a fullscreen render pass inside the active [*gpu.Encoder] or [*gpu.Frame].
//
// It runs in render-pass order between the passes recorded before and after it, and unlike [gpu.Encoder.CopyTextureToTexture] it can change format and size and needs only a sampled source.
type CopyColorPass struct {
	cx       *core.Scope
	dev      *gpu.Device
	devEpoch uint32
	label    string
	filter   gpu.FilterMode
	retained bool

	samp        *gpu.Sampler
	fastLayout  *gpu.BindGroupLayout
	paramLayout *gpu.BindGroupLayout
	pipes       map[copyPipeKey]*gpu.Pipeline
	paramBufs   map[copyParamKey]*gpu.Buffer
	bindGroups  map[copyBGKey]*gpu.BindGroup
	closed      bool
}

// NewCopyColorPass creates a pass-ordered color blit helper on dev, scoped to cx.
func NewCopyColorPass(cx *core.Scope, dev *gpu.Device, opts CopyColorPassOptions) (*CopyColorPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !validFilterMode(opts.Filter) {
		return nil, fmt.Errorf("%w: invalid copy filter mode %d", ErrInvalidRenderTexture, opts.Filter)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.copy_color"
	}
	p := &CopyColorPass{
		cx:       cx,
		dev:      dev,
		devEpoch: dev.Epoch(),
		label:    label,
		filter:   opts.Filter,
		retained: opts.Retained,
	}
	if err := p.initBase(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *CopyColorPass) initBase(dev *gpu.Device) error {
	var err error
	p.samp, err = dev.CreateSampler(p.cx, gpu.SamplerDesc{
		Label:        p.label + ".sampler",
		MinFilter:    p.filter,
		MagFilter:    p.filter,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     p.retained,
	})
	if err != nil {
		return err
	}
	p.fastLayout, err = dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".fast.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.paramLayout, err = dev.CreateBindGroupLayoutDesc(p.cx, gpu.BindGroupLayoutDesc{
		Label: p.label + ".param.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		},
		Retained: p.retained,
	})
	if err != nil {
		return err
	}
	p.pipes = make(map[copyPipeKey]*gpu.Pipeline, 4)
	p.paramBufs = make(map[copyParamKey]*gpu.Buffer, 4)
	p.bindGroups = make(map[copyBGKey]*gpu.BindGroup, 8)
	p.dev = dev
	p.devEpoch = dev.Epoch()
	return nil
}

func (p *CopyColorPass) resetResources() error {
	var first error
	record := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for _, bg := range p.bindGroups {
		record(bg.Close())
	}
	p.bindGroups = nil
	for _, buf := range p.paramBufs {
		if buf != nil {
			record(buf.Close())
		}
	}
	p.paramBufs = nil
	for _, pipe := range p.pipes {
		if pipe != nil {
			record(pipe.Close())
		}
	}
	p.pipes = nil
	if p.paramLayout != nil {
		record(p.paramLayout.Close())
		p.paramLayout = nil
	}
	if p.fastLayout != nil {
		record(p.fastLayout.Close())
		p.fastLayout = nil
	}
	if p.samp != nil {
		record(p.samp.Close())
		p.samp = nil
	}
	return first
}

// SetDevice rebinds p to a new [*gpu.Device] (for example after GPU device loss and restore), clearing stale cached pipelines and bind groups.
func (p *CopyColorPass) SetDevice(dev *gpu.Device) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: copy color pass is closed", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if p.dev == dev && p.devEpoch == dev.Epoch() && p.samp.Valid() && p.fastLayout.Valid() && p.paramLayout.Valid() {
		return nil
	}
	_ = p.resetResources()
	return p.initBase(dev)
}

// Valid reports whether p is open and its GPU resources belong to a live device.
func (p *CopyColorPass) Valid() bool {
	return p != nil && !p.closed && p.dev != nil && !p.dev.IsLost() && p.samp.Valid() && p.fastLayout.Valid() && p.paramLayout.Valid()
}

// Close releases all GPU pipelines, layouts, samplers, uniform buffers, and bind groups owned by p. It is safe to call on a nil receiver or more than once.
func (p *CopyColorPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	err := p.resetResources()
	p.dev = nil
	return err
}

func (p *CopyColorPass) ensurePipeline(format gpu.TextureFormat, kind uint8) (*gpu.Pipeline, error) {
	key := copyPipeKey{format: format, kind: kind}
	if pipe, ok := p.pipes[key]; ok && pipe.Valid() {
		return pipe, nil
	}
	var (
		mod    *gpu.ShaderModule
		layout *gpu.BindGroupLayout
		err    error
	)
	switch kind {
	case 0:
		mod, err = getCopyColor2DShader()
		layout = p.fastLayout
	case 1:
		mod, err = getCopyColor2DMipShader()
		layout = p.paramLayout
	default:
		mod, err = getCopyColor2DArrayShader()
		layout = p.paramLayout
	}
	if err != nil {
		return nil, err
	}
	pipe, err := p.dev.CreatePipeline(p.cx, gpu.PipelineDesc{
		Label:     fmt.Sprintf("%s.pipe.%s.%d", p.label, format, kind),
		Layouts:   []*gpu.BindGroupLayout{layout},
		Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_copy"},
		Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_copy"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
		Retained:  p.retained,
	})
	if err != nil {
		return nil, err
	}
	if old := p.pipes[key]; old != nil {
		_ = old.Close()
	}
	p.pipes[key] = pipe
	return pipe, nil
}

func (p *CopyColorPass) ensureParamBuffer(mip, layer uint32) (*gpu.Buffer, error) {
	key := copyParamKey{mip: mip, layer: layer}
	if buf, ok := p.paramBufs[key]; ok && buf.Valid() {
		return buf, nil
	}
	var data [16]byte
	binary.LittleEndian.PutUint32(data[0:], math.Float32bits(float32(mip)))
	binary.LittleEndian.PutUint32(data[4:], layer)
	buf, err := p.dev.CreateBuffer(p.cx, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.params.m%d.l%d", p.label, mip, layer),
		Size:     16,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Data:     data[:],
		Retained: p.retained,
	})
	if err != nil {
		return nil, err
	}
	if old := p.paramBufs[key]; old != nil {
		_ = old.Close()
	}
	p.paramBufs[key] = buf
	return buf, nil
}

func (p *CopyColorPass) ensureBindGroup(src *gpu.Texture, paramBuf *gpu.Buffer) (*gpu.BindGroup, error) {
	key := copyBGKey{tex: src, param: paramBuf}
	if bg, ok := p.bindGroups[key]; ok && bg.Valid() {
		return bg, nil
	}
	// Prune bind groups whose source texture or parameter buffer is gone so repeated resizes do not keep them.
	for k, existing := range p.bindGroups {
		if !k.tex.Valid() || (k.param != nil && !k.param.Valid()) || !existing.Valid() {
			_ = existing.Close()
			delete(p.bindGroups, k)
		}
	}
	var (
		layout  *gpu.BindGroupLayout
		entries []gpu.BindGroupEntry
	)
	if paramBuf == nil {
		layout = p.fastLayout
		entries = []gpu.BindGroupEntry{
			{Binding: 0, Texture: src},
			{Binding: 1, Sampler: p.samp},
		}
	} else {
		layout = p.paramLayout
		entries = []gpu.BindGroupEntry{
			{Binding: 0, Texture: src},
			{Binding: 1, Sampler: p.samp},
			{Binding: 2, Buffer: paramBuf, Size: 16},
		}
	}
	bg, err := p.dev.CreateBindGroupDesc(p.cx, gpu.BindGroupDesc{
		Label:   p.label + ".group",
		Layout:  layout,
		Entries: entries,
	})
	if err != nil {
		return nil, err
	}
	p.bindGroups[key] = bg
	return bg, nil
}

// Copy records a pass-ordered fullscreen blit from src (mip 0, layer 0) into dst (mip 0, layer 0) on target.
func (p *CopyColorPass) Copy(target RenderPassTarget, src, dst *gpu.Texture) error {
	return p.CopySubresource(target, src, 0, 0, CopyColorTarget{Texture: dst})
}

// CopySubresource records a pass-ordered fullscreen blit from (srcMip, srcLayer) of src into dst on target.
//
// src must be a single-sampled [gpu.Dim2D] or [gpu.Dim2DArray] texture with [gpu.TextureSampled] usage; dst.Texture must be a distinct single-sampled color texture with [gpu.TextureRenderAttachment] usage.
func (p *CopyColorPass) CopySubresource(target RenderPassTarget, src *gpu.Texture, srcMip, srcLayer uint32, dst CopyColorTarget) error {
	if !p.Valid() {
		return fmt.Errorf("%w: copy color pass is not valid", ErrInvalidRenderTexture)
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if src == nil || !src.Valid() {
		return fmt.Errorf("%w: copy source texture is not valid", ErrInvalidRenderTexture)
	}
	if dst.Texture == nil || !dst.Texture.Valid() {
		return fmt.Errorf("%w: copy destination texture is not valid", ErrInvalidRenderTexture)
	}
	if src == dst.Texture {
		return fmt.Errorf("%w: copy source and destination textures must be distinct", ErrInvalidRenderTexture)
	}
	sd := src.Desc()
	dd := dst.Texture.Desc()
	if sd.Width == 0 || sd.Height == 0 || dd.Width == 0 || dd.Height == 0 {
		return fmt.Errorf("%w: copy texture dimensions must be positive", ErrInvalidRenderTexture)
	}
	if sd.Usage&gpu.TextureSampled == 0 || sd.SampleCount > 1 || sd.Format.IsDepthStencil() {
		return fmt.Errorf("%w: copy source texture must be a single-sampled color texture with TextureSampled usage", ErrInvalidRenderTexture)
	}
	if !samplerReadsFormat(p.dev, sd.Format) {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers on this device cannot read copy source format %s", sd.Format)}
	}
	if sd.Dimension != gpu.Dim2D && sd.Dimension != gpu.Dim2DArray {
		return fmt.Errorf("%w: copy source texture dimension must be Dim2D or Dim2DArray", ErrInvalidRenderTexture)
	}
	srcMips := max(sd.MipLevels, 1)
	srcLayers := max(sd.Layers, 1)
	if srcMip >= srcMips {
		return fmt.Errorf("%w: copy source mip %d out of range [0, %d)", ErrInvalidRenderTexture, srcMip, srcMips)
	}
	if srcLayer >= srcLayers {
		return fmt.Errorf("%w: copy source layer %d out of range [0, %d)", ErrInvalidRenderTexture, srcLayer, srcLayers)
	}
	if dd.Usage&gpu.TextureRenderAttachment == 0 || dd.SampleCount > 1 || dd.Format.IsDepthStencil() {
		return fmt.Errorf("%w: copy destination texture must be a single-sampled color render attachment", ErrInvalidRenderTexture)
	}
	dstMips := max(dd.MipLevels, 1)
	dstLayers := max(dd.Layers, 1)
	if dst.MipLevel >= dstMips {
		return fmt.Errorf("%w: copy destination mip %d out of range [0, %d)", ErrInvalidRenderTexture, dst.MipLevel, dstMips)
	}
	if dst.ArrayLayer >= dstLayers {
		return fmt.Errorf("%w: copy destination layer %d out of range [0, %d)", ErrInvalidRenderTexture, dst.ArrayLayer, dstLayers)
	}

	var (
		kind     uint8
		paramBuf *gpu.Buffer
		err      error
	)
	if sd.Dimension == gpu.Dim2DArray {
		kind = 2
		paramBuf, err = p.ensureParamBuffer(srcMip, srcLayer)
		if err != nil {
			return err
		}
	} else if srcMip > 0 {
		kind = 1
		paramBuf, err = p.ensureParamBuffer(srcMip, 0)
		if err != nil {
			return err
		}
	}
	pipe, err := p.ensurePipeline(dd.Format, kind)
	if err != nil {
		return err
	}
	bg, err := p.ensureBindGroup(src, paramBuf)
	if err != nil {
		return err
	}

	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label,
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    dst.Texture,
			MipLevel:   dst.MipLevel,
			ArrayLayer: dst.ArrayLayer,
			LoadOp:     dst.LoadOp,
			StoreOp:    gpu.StoreStore,
		}},
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin copy color render pass", ErrInvalidRenderTexture)
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.Draw(3, 0)
	pass.End()
	return nil
}

// FramebufferSnapshotOptions configures [NewFramebufferSnapshot].
type FramebufferSnapshotOptions struct {
	// Label names the snapshot texture and copy pass in GPU capture tools.
	Label string
	// Scale scales the snapshot texture dimensions relative to the captured source in (0, 1]. Zero defaults to 1.0 (full resolution).
	Scale float32
	// GenerateMipmaps allocates a full mipmap chain on the snapshot texture and populates mip levels via pass-ordered downsampling inside Capture.
	GenerateMipmaps bool
	// Filter selects the sampling filter used during Capture. Zero ([gpu.FilterNearest]) copies 1:1 texels at full resolution; use [gpu.FilterLinear] when Scale < 1.
	Filter gpu.FilterMode
	// Retained opts into automatic GPU resource recreation after device loss.
	Retained bool
}

// Validate checks that o specifies a valid scale (0 or in (0, 1]) and filter mode. Every error wraps [ErrInvalidRenderTexture].
func (o FramebufferSnapshotOptions) Validate() error {
	if o.Scale != 0 && (!finite(o.Scale) || o.Scale <= 0 || o.Scale > 1) {
		return fmt.Errorf("%w: snapshot scale %v must be 0 or in (0, 1]", ErrInvalidRenderTexture, o.Scale)
	}
	if !validFilterMode(o.Filter) {
		return fmt.Errorf("%w: invalid snapshot filter mode %d", ErrInvalidRenderTexture, o.Filter)
	}
	return nil
}

// FramebufferSnapshot manages a reusable, sampleable mid-frame color copy texture populated by a pass-ordered fullscreen blit inside the active [*gpu.Encoder] or [*gpu.Frame].
//
// FramebufferSnapshot uses a fullscreen render pass, which can scale the copy, so subsequent passes in the SAME encoder (refraction, heat haze, water distortion, feedback shaders) sample the exact pixels rendered up to the point [FramebufferSnapshot.Capture] was called.
type FramebufferSnapshot struct {
	cx              *core.Scope
	owner           *core.Scope
	dev             *gpu.Device
	label           string
	scale           float32
	generateMipmaps bool
	filter          gpu.FilterMode
	retained        bool

	copyPass   *CopyColorPass
	mipGen     *mipDownsampler
	tex        *gpu.Texture
	gpuTex     *GPUTexture
	width      uint32
	height     uint32
	mipLevels  uint32
	format     gpu.TextureFormat
	generation uint64
	trackID    uint64
	closed     bool
}

// NewFramebufferSnapshot creates a reusable [FramebufferSnapshot] helper on dev, scoped to cx.
func NewFramebufferSnapshot(cx *core.Scope, dev *gpu.Device, opts FramebufferSnapshotOptions) (*FramebufferSnapshot, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	label := opts.Label
	if label == "" {
		label = "render3d.framebuffer_snapshot"
	}
	scale := opts.Scale
	if scale == 0 {
		scale = 1
	}
	cp, err := NewCopyColorPass(cx, dev, CopyColorPassOptions{
		Label:    label + ".copy",
		Filter:   opts.Filter,
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	return &FramebufferSnapshot{
		cx:              cx,
		dev:             dev,
		label:           label,
		scale:           scale,
		generateMipmaps: opts.GenerateMipmaps,
		filter:          opts.Filter,
		retained:        opts.Retained,
		copyPass:        cp,
	}, nil
}

// SetDevice updates s to target a restored [*gpu.Device] after GPU device loss.
func (s *FramebufferSnapshot) SetDevice(dev *gpu.Device) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: framebuffer snapshot is closed", ErrInvalidRenderTexture)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if err := s.copyPass.SetDevice(dev); err != nil {
		return err
	}
	if s.dev != dev {
		s.releaseSnapshotTexture()
		s.dev = dev
	}
	return nil
}

func (s *FramebufferSnapshot) releaseSnapshotTexture() {
	if s.mipGen != nil {
		_ = s.mipGen.Close()
		s.mipGen = nil
	}
	untrackGPUResource(s.trackID)
	s.trackID = 0
	if s.tex != nil {
		_ = s.tex.Close()
		s.tex = nil
	}
	s.gpuTex = nil
	disposeScope(s.owner)
	s.owner = nil
	s.width, s.height, s.mipLevels = 0, 0, 0
	s.format = gpu.FormatUndefined
}

func (s *FramebufferSnapshot) ensureTexture(srcW, srcH uint32, format gpu.TextureFormat) error {
	dstW := max(uint32(math.Round(float64(srcW)*float64(s.scale))), 1)
	dstH := max(uint32(math.Round(float64(srcH)*float64(s.scale))), 1)
	mips := uint32(1)
	if s.generateMipmaps {
		mips = gpu.MaxMipLevels(dstW, dstH)
	}
	if s.tex != nil && s.tex.Valid() && s.width == dstW && s.height == dstH && s.format == format && s.mipLevels == mips {
		return nil
	}
	if s.cx != nil && s.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidRenderTexture)
	}
	nextOwner := childScope(s.cx)
	tex, err := s.dev.CreateTexture(nextOwner, gpu.TextureDesc{
		Label:     s.label,
		Dimension: gpu.Dim2D,
		Width:     dstW,
		Height:    dstH,
		Layers:    1,
		MipLevels: mips,
		Format:    format,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
		Retained:  s.retained,
	})
	if err != nil {
		disposeScope(nextOwner)
		return err
	}
	gpuTex := &GPUTexture{
		tex:       tex,
		width:     dstW,
		height:    dstH,
		mipLevels: mips,
		layers:    1,
		format:    format,
		label:     s.label,
		nonOwning: true,
	}
	trackID := trackGPUResource(nextOwner, GPUResource{
		Label:  s.label,
		Kind:   GPUResourceTexture,
		Bytes:  gpuTex.ByteSize(),
		Format: format.String(),
		Owner:  "framebuffer_snapshot",
	})

	oldOwner, oldTex, oldTrack, oldMipGen := s.owner, s.tex, s.trackID, s.mipGen
	s.owner = nextOwner
	s.tex = tex
	s.gpuTex = gpuTex
	s.width = dstW
	s.height = dstH
	s.mipLevels = mips
	s.format = format
	s.trackID = trackID
	s.mipGen = nil
	s.generation++

	untrackGPUResource(oldTrack)
	if oldMipGen != nil {
		_ = oldMipGen.Close()
	}
	if oldTex != nil {
		_ = oldTex.Close()
	}
	disposeScope(oldOwner)
	return nil
}

// Capture copies src into s's internal sampleable texture via a pass-ordered fullscreen blit inside target (a [*gpu.Encoder] or [*gpu.Frame]).
//
// src must be a single-sampled [gpu.Dim2D] texture with [gpu.TextureSampled] usage (for a 4x MSAA target, pass its resolve texture or call [FramebufferSnapshot.CaptureRenderTexture] / [FramebufferSnapshot.CapturePassDesc]). If src's dimensions or format change, s reallocates its snapshot texture and increments [FramebufferSnapshot.Generation]. When [FramebufferSnapshotOptions.GenerateMipmaps] is enabled, mip levels 1..MipLevels-1 are also generated in pass order inside target.
func (s *FramebufferSnapshot) Capture(target RenderPassTarget, src *gpu.Texture) error {
	if s == nil || s.closed {
		return fmt.Errorf("%w: framebuffer snapshot is closed", ErrInvalidRenderTexture)
	}
	if s.dev == nil || s.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if src == nil || !src.Valid() {
		return fmt.Errorf("%w: snapshot source texture is not valid", ErrInvalidRenderTexture)
	}
	td := src.Desc()
	if td.Width == 0 || td.Height == 0 {
		return fmt.Errorf("%w: snapshot source dimensions %dx%d must be positive", ErrInvalidRenderTexture, td.Width, td.Height)
	}
	if td.Usage&gpu.TextureSampled == 0 || td.SampleCount > 1 {
		return fmt.Errorf("%w: snapshot source texture must be single-sampled with TextureSampled usage", ErrInvalidRenderTexture)
	}
	if td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: snapshot source texture must be Dim2D", ErrInvalidRenderTexture)
	}
	if td.Format.IsDepthStencil() {
		return fmt.Errorf("%w: snapshot source format %s must be a color format", ErrInvalidRenderTexture, td.Format)
	}
	if src == s.tex {
		return fmt.Errorf("%w: snapshot source must not be the snapshot's own texture", ErrInvalidRenderTexture)
	}
	if !samplerReadsFormat(s.dev, td.Format) {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: samplers on this device cannot read snapshot source format %s", td.Format)}
	}
	if err := s.ensureTexture(td.Width, td.Height, td.Format); err != nil {
		return err
	}
	if err := s.copyPass.Copy(target, src, s.tex); err != nil {
		return err
	}
	if s.generateMipmaps && s.mipLevels > 1 {
		if s.mipGen == nil {
			s.mipGen = newMipDownsampler(s.owner, s.label+".mipgen", "framebuffer_snapshot", s.retained)
		}
		if err := s.mipGen.Record(s.dev, target, s.tex); err != nil {
			return err
		}
	}
	return nil
}

// CaptureRenderTexture copies rt's sampleable color output (its resolve texture when MSAA is active, otherwise its color texture) into s in pass order inside target.
func (s *FramebufferSnapshot) CaptureRenderTexture(target RenderPassTarget, rt *RenderTexture) error {
	if rt == nil || !rt.Valid() {
		return fmt.Errorf("%w: render texture is not valid", ErrInvalidRenderTexture)
	}
	return s.Capture(target, rt.Texture())
}

// CapturePassDesc copies the first color attachment's resolve target (when present) or color texture from desc into s in pass order inside target.
func (s *FramebufferSnapshot) CapturePassDesc(target RenderPassTarget, desc gpu.RenderPassDesc) error {
	if len(desc.ColorAttachments) == 0 {
		return fmt.Errorf("%w: render pass descriptor has no color attachments", ErrInvalidRenderTexture)
	}
	src := desc.ColorAttachments[0].Texture
	if desc.ColorAttachments[0].ResolveTarget != nil {
		src = desc.ColorAttachments[0].ResolveTarget
	}
	return s.Capture(target, src)
}

// Texture returns the sampleable [*GPUTexture] holding the most recent snapshot, or nil before the first [FramebufferSnapshot.Capture] or after [FramebufferSnapshot.Close].
//
// The returned handle is owned by s; do not close it independently. Whenever [FramebufferSnapshot.Generation] increments, re-fetch Texture and rebuild any [BindTexture] bind groups referencing it.
func (s *FramebufferSnapshot) Texture() *GPUTexture {
	if s == nil || s.closed {
		return nil
	}
	return s.gpuTex
}

// Width returns the snapshot texture width in pixels, or zero before first capture or for a nil/closed snapshot.
func (s *FramebufferSnapshot) Width() uint32 {
	if s == nil || s.closed {
		return 0
	}
	return s.width
}

// Height returns the snapshot texture height in pixels, or zero before first capture or for a nil/closed snapshot.
func (s *FramebufferSnapshot) Height() uint32 {
	if s == nil || s.closed {
		return 0
	}
	return s.height
}

// Format returns the snapshot texture color format, or [gpu.FormatUndefined] before first capture or for a nil/closed snapshot.
func (s *FramebufferSnapshot) Format() gpu.TextureFormat {
	if s == nil || s.closed {
		return gpu.FormatUndefined
	}
	return s.format
}

// MipLevels returns the mipmap level count of the snapshot texture, or zero before first capture or for a nil/closed snapshot.
func (s *FramebufferSnapshot) MipLevels() uint32 {
	if s == nil || s.closed {
		return 0
	}
	return s.mipLevels
}

// Generation returns a monotonic counter that increments whenever s allocates or recreates its internal snapshot texture.
func (s *FramebufferSnapshot) Generation() uint64 {
	if s == nil {
		return 0
	}
	return s.generation
}

// ByteSize returns the approximate GPU memory occupied by s's snapshot texture, or zero when none is allocated.
func (s *FramebufferSnapshot) ByteSize() uint64 {
	if s == nil || s.closed || s.gpuTex == nil {
		return 0
	}
	return s.gpuTex.ByteSize()
}

// Valid reports whether s is open and backed by a live device.
func (s *FramebufferSnapshot) Valid() bool {
	return s != nil && !s.closed && s.copyPass.Valid()
}

// Close releases all GPU resources owned by s (its snapshot texture, mipmap helper, and copy pass). It is safe to call on a nil receiver or more than once.
func (s *FramebufferSnapshot) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	s.releaseSnapshotTexture()
	var err error
	if s.copyPass != nil {
		err = errors.Join(err, s.copyPass.Close())
		s.copyPass = nil
	}
	s.dev = nil
	return err
}

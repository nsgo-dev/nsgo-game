package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidGPUPMREM is wrapped by validation and lifecycle errors returned by
// [NewGPUPMREMGenerator] and [GPUPMREMGenerator].
var ErrInvalidGPUPMREM = errors.New("render3d: invalid GPU PMREM generator")

const (
	gpuPMREMOwner                = "gpu_pmrem"
	gpuPMREMParamsSize           = 32
	gpuPMREMDefaultSamples       = 64
	gpuPMREMMaxSamples           = 1024
	gpuPMREMInitialRingSlots     = 64
	gpuPMREMUnframedMaxRingSlots = 256
	gpuPMREMUnframedRetiredCap   = 64
)

// GPUPMREMOptions configures [NewGPUPMREMGenerator].
type GPUPMREMOptions struct {
	// Label prefixes debug labels on GPU buffers, pipelines, layouts, and
	// [Resources] entries.
	Label string
	// SampleCount sets the number of Hammersley GGX importance samples per
	// texel for roughness > 0 mip levels. Non-positive defaults to 64; values
	// above 1024 are clamped to 1024.
	SampleCount int
	// Retained opts allocated GPU pipelines, layouts, and uniform buffers into
	// automatic restoration across GPU device loss.
	Retained bool
}

type pmremParams struct {
	face        uint32
	sampleCount uint32
	roughness   float32
	srcSize     float32
	srcMaxLOD   float32
}

func (p pmremParams) encode(dst []byte) {
	binary.LittleEndian.PutUint32(dst[0:4], p.face)
	binary.LittleEndian.PutUint32(dst[4:8], p.sampleCount)
	binary.LittleEndian.PutUint32(dst[8:12], 0)
	binary.LittleEndian.PutUint32(dst[12:16], 0)
	binary.LittleEndian.PutUint32(dst[16:20], math.Float32bits(p.roughness))
	binary.LittleEndian.PutUint32(dst[20:24], math.Float32bits(p.srcSize))
	binary.LittleEndian.PutUint32(dst[24:28], math.Float32bits(p.srcMaxLOD))
	binary.LittleEndian.PutUint32(dst[28:32], 0)
}

type pmremRetiredRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
}

type pmremRetiredBG struct {
	scope *core.Scope
	bg    *gpu.BindGroup
}

type pmremCachedBG struct {
	scope  *core.Scope
	srcTex *gpu.Texture
	srcSmp *gpu.Sampler
	buf    *gpu.Buffer
	bg     *gpu.BindGroup
}

// GPUPMREMGenerator prefilters a source [*GPUCubemap] into a split-sum GGX
// specular mip chain inside a [*CubeRenderTarget] using a portable fragment
// shader across every mip level and cubemap face via
// [gpu.ColorAttachment]{MipLevel, ArrayLayer}.
//
// Because it uses only standard fragment render passes (no compute shaders or
// storage textures), it runs identically across Metal, Vulkan, D3D12, WebGPU,
// WebGL 2 / GLES 3.0, and NSGo's software GPU renderer. It supports both full
// prefiltering ([GPUPMREMGenerator.Prefilter]) and 1-slice-per-frame amortized
// incremental prefiltering ([GPUPMREMGenerator.PrefilterNext]).
//
// Prefilter methods never call [gpu.Device.Submit] or [gpu.Device.ReadTexture].
// Call [GPUPMREMGenerator.BeginFrame] once per frame after submitting the
// previous frame's commands to reset the dynamic uniform ring cursor and flush
// any retired buffers or bind groups.
type GPUPMREMGenerator struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	label       string
	sampleCount uint32
	retained    bool
	align       uint64
	closed      bool

	layout       *gpu.BindGroupLayout
	pipes        map[gpu.TextureFormat]*gpu.Pipeline
	pipeTrackIDs []uint64

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringTrackID  uint64
	ringSlots    uint32
	ringCursor   uint32
	frameStarted bool
	scratch      [gpuPMREMParamsSize]byte

	cachedBG pmremCachedBG

	retiredRings []pmremRetiredRing
	retiredBGs   []pmremRetiredBG

	// Incremental prefilter cursor across [0 .. 6*mipLevels - 1].
	incMip  uint32
	incFace uint32
}

// pmremPrefilterWGSL is a portable fragment-shader Karis (2013) GGX specular
// environment prefilter without exp/exp2/log/log2 builtins so NSGo's software
// GPU VM and all hardware backends evaluate identically.
const pmremPrefilterWGSL = `
struct PMREMParams {
	face: u32,
	sample_count: u32,
	_pad0: u32,
	_pad1: u32,
	roughness: f32,
	src_size: f32,
	src_max_lod: f32,
	_pad2: f32,
}

@group(0) @binding(0) var<uniform> params: PMREMParams;
@group(0) @binding(1) var src_cube: texture_cube<f32>;
@group(0) @binding(2) var src_sampler: sampler;

struct PMREMVSOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) st: vec2<f32>,
}

@vertex
fn vs_pmrem(@builtin(vertex_index) vid: u32) -> PMREMVSOut {
	var ndc = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		ndc = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		ndc = vec2<f32>(-1.0, 3.0);
	}
	var out: PMREMVSOut;
	out.pos = vec4<f32>(ndc, 0.0, 1.0);
	// WebGPU/Metal/D3D/software NDC: x in [-1, 1] -> s = x, y in [-1, 1] (+Y up) -> t = -y (top row t = -1).
	out.st = vec2<f32>(ndc.x, -ndc.y);
	return out;
}

fn pmrem_face_dir(face: u32, s: f32, t: f32) -> vec3<f32> {
	var d = vec3<f32>(1.0, -t, -s);
	if (face == 1u) {
		d = vec3<f32>(-1.0, -t, s);
	} else if (face == 2u) {
		d = vec3<f32>(s, 1.0, t);
	} else if (face == 3u) {
		d = vec3<f32>(s, -1.0, -t);
	} else if (face == 4u) {
		d = vec3<f32>(s, -t, 1.0);
	} else if (face == 5u) {
		d = vec3<f32>(-s, -t, -1.0);
	}
	let len2 = dot(d, d);
	if (len2 < 1e-12) {
		return vec3<f32>(1.0, 0.0, 0.0);
	}
	return d / sqrt(max(len2, 1e-12));
}

fn pmrem_sanitize_f32(x: f32) -> f32 {
	if (!(x > 0.0)) {
		return 0.0;
	}
	return min(x, 65504.0);
}

fn pmrem_sanitize_rgb(c: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		pmrem_sanitize_f32(c.x),
		pmrem_sanitize_f32(c.y),
		pmrem_sanitize_f32(c.z),
	);
}

fn pmrem_radical_inverse_vdc(bits_in: u32) -> f32 {
	var bits = (bits_in << 16u) | (bits_in >> 16u);
	bits = ((bits & 0x55555555u) << 1u) | ((bits & 0xAAAAAAAAu) >> 1u);
	bits = ((bits & 0x33333333u) << 2u) | ((bits & 0xCCCCCCCCu) >> 2u);
	bits = ((bits & 0x0F0F0F0Fu) << 4u) | ((bits & 0xF0F0F0F0u) >> 4u);
	bits = ((bits & 0x00FF00FFu) << 8u) | ((bits & 0xFF00FF00u) >> 8u);
	return f32(bits) * 2.3283064365386963e-10;
}

fn pmrem_log2(v_in: f32) -> f32 {
	var m = clamp(v_in, 1e-6, 1e6);
	var e: f32 = 0.0;
	if (m >= 65536.0) { m = m * 1.5258789e-5; e = e + 16.0; }
	if (m >= 256.0)   { m = m * 0.00390625;   e = e + 8.0; }
	if (m >= 16.0)    { m = m * 0.0625;       e = e + 4.0; }
	if (m >= 4.0)     { m = m * 0.25;         e = e + 2.0; }
	if (m >= 2.0)     { m = m * 0.5;          e = e + 1.0; }
	if (m < 1.5258789e-5) { m = m * 65536.0;  e = e - 16.0; }
	if (m < 0.00390625)   { m = m * 256.0;    e = e - 8.0; }
	if (m < 0.0625)       { m = m * 16.0;     e = e - 4.0; }
	if (m < 0.25)         { m = m * 4.0;      e = e - 2.0; }
	if (m < 0.5)          { m = m * 2.0;      e = e - 1.0; }
	if (m < 1.0)          { m = m * 2.0;      e = e - 1.0; }
	if (m >= 1.41421356)  { m = m * 0.5;      e = e + 1.0; }
	let t = (m - 1.0) / (m + 1.0);
	let t2 = t * t;
	let poly = 1.0 + t2 * (0.33333334 + t2 * (0.2 + t2 * 0.14285715));
	return e + 2.88539008 * t * poly;
}

@fragment
fn fs_pmrem(in: PMREMVSOut) -> @location(0) vec4<f32> {
	let n = pmrem_face_dir(params.face, in.st.x, in.st.y);
	let rough = clamp(params.roughness, 0.0, 1.0);
	if (rough <= 1e-4) {
		let direct = pmrem_sanitize_rgb(textureSampleLevel(src_cube, src_sampler, n, 0.0).rgb);
		return vec4<f32>(direct, 1.0);
	}

	var up = vec3<f32>(0.0, 0.0, 1.0);
	if (abs(n.z) >= 0.999) {
		up = vec3<f32>(1.0, 0.0, 0.0);
	}
	let raw_t = cross(up, n);
	let tangent = raw_t / sqrt(max(dot(raw_t, raw_t), 1e-12));
	let bitangent = cross(n, tangent);

	let count = max(min(params.sample_count, 1024u), 1u);
	let inv_count = 1.0 / f32(count);
	let a = rough * rough;
	let a2 = a * a;
	let a2m1 = a2 - 1.0;
	let sa_texel = 4.0 * 3.14159265 / max(6.0 * params.src_size * params.src_size, 1.0);

	var accum = vec3<f32>(0.0, 0.0, 0.0);
	var total_weight: f32 = 0.0;

	for (var i: u32 = 0u; i < count; i = i + 1u) {
		let xi1 = f32(i) * inv_count;
		let xi2 = pmrem_radical_inverse_vdc(i);
		let phi = 6.28318530 * xi1;
		let cos_theta = sqrt(max((1.0 - xi2) / max(1.0 + a2m1 * xi2, 1e-6), 0.0));
		let sin_theta = sqrt(max(1.0 - cos_theta * cos_theta, 0.0));

		let hx = cos(phi) * sin_theta;
		let hy = sin(phi) * sin_theta;
		let hz = cos_theta;

		let h_raw = tangent * hx + bitangent * hy + n * hz;
		let h = h_raw / sqrt(max(dot(h_raw, h_raw), 1e-12));
		let v_dot_h = dot(n, h);
		let l_raw = h * (2.0 * v_dot_h) - n;
		let l = l_raw / sqrt(max(dot(l_raw, l_raw), 1e-12));
		let n_dot_l = dot(n, l);
		if (n_dot_l > 0.0) {
			let n_dot_h = max(dot(n, h), 0.0);
			let h_dot_v = max(v_dot_h, 0.0);
			let denom_t = n_dot_h * n_dot_h * a2m1 + 1.0;
			let d_ggx = a2 / max(3.14159265 * denom_t * denom_t, 1e-12);
			let pdf = d_ggx * n_dot_h / max(4.0 * h_dot_v, 1e-6) + 1e-4;
			let sa_sample = 1.0 / (f32(count) * pdf + 1e-4);
			var lod: f32 = 0.0;
			if (params.src_max_lod > 0.0) {
				lod = clamp(0.5 * pmrem_log2(sa_sample / sa_texel), 0.0, params.src_max_lod);
			}
			let sample_rgb = pmrem_sanitize_rgb(textureSampleLevel(src_cube, src_sampler, l, lod).rgb);
			accum = accum + sample_rgb * n_dot_l;
			total_weight = total_weight + n_dot_l;
		}
	}

	if (total_weight <= 1e-6) {
		let fallback = pmrem_sanitize_rgb(textureSampleLevel(src_cube, src_sampler, n, 0.0).rgb);
		return vec4<f32>(fallback, 1.0);
	}
	return vec4<f32>(accum / total_weight, 1.0);
}
`

// NewGPUPMREMGenerator creates a [GPUPMREMGenerator] on dev, scoped to cx.
// Pipelines per destination format are compiled lazily on first prefilter into
// that format, while the bind group layout and bounded dynamic-offset uniform
// ring buffer are allocated immediately and tracked in [Resources] under owner
// "gpu_pmrem".
func NewGPUPMREMGenerator(cx *core.Scope, dev *gpu.Device, opts GPUPMREMOptions) (*GPUPMREMGenerator, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidGPUPMREM)
	}
	samples := opts.SampleCount
	if samples <= 0 {
		samples = gpuPMREMDefaultSamples
	}
	if samples > gpuPMREMMaxSamples {
		samples = gpuPMREMMaxSamples
	}
	label := opts.Label
	if label == "" {
		label = "render3d.gpu_pmrem"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}

	g := &GPUPMREMGenerator{
		cx:          cx,
		baseScope:   ownedChildScope(cx),
		dev:         dev,
		label:       label,
		sampleCount: uint32(samples),
		retained:    opts.Retained,
		align:       align,
		pipes:       make(map[gpu.TextureFormat]*gpu.Pipeline),
	}

	fail := func(err error) (*GPUPMREMGenerator, error) {
		_ = g.Close()
		return nil, err
	}

	var err error
	runInScope(g.baseScope, func() {
		g.layout, err = dev.CreateBindGroupLayoutDesc(g.baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
	})
	if err != nil {
		return fail(err)
	}

	if err := g.allocateRing(gpuPMREMInitialRingSlots, false); err != nil {
		return fail(err)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = g.Close()
			})
		})
	}
	return g, nil
}

func (g *GPUPMREMGenerator) allocateRing(slots uint32, deferRelease bool) error {
	if slots == 0 {
		slots = gpuPMREMInitialRingSlots
	}
	byteSize := uint64(slots) * g.align
	if maxBuf := g.dev.Limits().MaxBufferSize; maxBuf > 0 && byteSize > maxBuf {
		return fmt.Errorf("%w: PMREM uniform ring size %d exceeds MaxBufferSize %d", ErrInvalidGPUPMREM, byteSize, maxBuf)
	}

	sc := ownedChildScope(g.cx)
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	runInScope(sc, func() {
		buf, err = g.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    g.label + ".ring",
			Size:     byteSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: g.retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUResource(sc, GPUResource{
			Label: g.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: gpuPMREMOwner,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}

	if g.ringBuf != nil {
		old := pmremRetiredRing{
			scope:   g.ringScope,
			buf:     g.ringBuf,
			trackID: g.ringTrackID,
		}
		if deferRelease {
			g.retiredRings = append(g.retiredRings, old)
			g.trimUnframedRetired()
		} else {
			untrackGPUResource(old.trackID)
			_ = old.buf.Close()
			disposeScope(old.scope)
		}
	}
	if g.cachedBG.bg != nil {
		oldBG := pmremRetiredBG{scope: g.cachedBG.scope, bg: g.cachedBG.bg}
		if deferRelease {
			g.retiredBGs = append(g.retiredBGs, oldBG)
			g.trimUnframedRetired()
		} else {
			_ = oldBG.bg.Close()
			disposeScope(oldBG.scope)
		}
		g.cachedBG = pmremCachedBG{}
	}

	g.ringScope = sc
	g.ringBuf = buf
	g.ringTrackID = trackID
	g.ringSlots = slots
	g.ringCursor = 0
	return nil
}

func (g *GPUPMREMGenerator) ensurePipeline(format gpu.TextureFormat) (*gpu.Pipeline, error) {
	if p, ok := g.pipes[format]; ok && p != nil && p.Valid() {
		return p, nil
	}
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(g.baseScope, func() {
		var mod *gpu.ShaderModule
		mod, err = compileCachedWGSL(pmremPrefilterWGSL)
		if err != nil {
			err = fmt.Errorf("%w: compile PMREM shader: %w", ErrInvalidGPUPMREM, err)
			return
		}
		pipeLabel := fmt.Sprintf("%s.pipe.%s", g.label, format)
		pipe, err = g.dev.CreatePipeline(g.baseScope, gpu.PipelineDesc{
			Label:     pipeLabel,
			Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_pmrem"},
			Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_pmrem"},
			Layouts:   []*gpu.BindGroupLayout{g.layout},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
			Retained:  g.retained,
		})
		if err != nil {
			return
		}
		trackID = trackGPUPipeline(g.baseScope, pipeLabel, gpuPMREMOwner)
	})
	if err != nil {
		return nil, err
	}
	g.pipes[format] = pipe
	g.pipeTrackIDs = append(g.pipeTrackIDs, trackID)
	return pipe, nil
}

// writeParams writes p into the next aligned slot of g's dynamic-offset uniform
// ring buffer and returns the bind group for src paired with the ring buffer
// and the dynamic byte offset for SetBindGroup.
func (g *GPUPMREMGenerator) writeParams(dev *gpu.Device, src *GPUCubemap, p pmremParams) (*gpu.BindGroup, uint32, error) {
	if g.ringCursor >= g.ringSlots {
		if !g.frameStarted && g.ringSlots >= gpuPMREMUnframedMaxRingSlots {
			g.ringCursor = 0
		} else {
			nextSlots := g.ringSlots * 2
			if nextSlots < gpuPMREMInitialRingSlots {
				nextSlots = gpuPMREMInitialRingSlots
			}
			if !g.frameStarted && nextSlots > gpuPMREMUnframedMaxRingSlots {
				nextSlots = gpuPMREMUnframedMaxRingSlots
			}
			if err := g.allocateRing(nextSlots, true); err != nil {
				return nil, 0, err
			}
		}
	}

	offset := uint64(g.ringCursor) * g.align
	p.encode(g.scratch[:])
	dev.WriteBuffer(g.ringBuf, offset, g.scratch[:])
	g.ringCursor++

	srcTex := src.Texture()
	srcSmp := src.Sampler()
	if g.cachedBG.bg != nil && g.cachedBG.bg.Valid() &&
		g.cachedBG.srcTex == srcTex && g.cachedBG.srcSmp == srcSmp && g.cachedBG.buf == g.ringBuf {
		return g.cachedBG.bg, uint32(offset), nil
	}

	sc := ownedChildScope(g.cx)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  g.label + ".bg",
			Layout: g.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.ringBuf, Size: gpuPMREMParamsSize},
				{Binding: 1, Texture: srcTex},
				{Binding: 2, Sampler: srcSmp},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, 0, err
	}
	if g.cachedBG.bg != nil {
		g.retiredBGs = append(g.retiredBGs, pmremRetiredBG{scope: g.cachedBG.scope, bg: g.cachedBG.bg})
		g.trimUnframedRetired()
	}
	g.cachedBG = pmremCachedBG{
		scope:  sc,
		srcTex: srcTex,
		srcSmp: srcSmp,
		buf:    g.ringBuf,
		bg:     bg,
	}
	return bg, uint32(offset), nil
}

func (g *GPUPMREMGenerator) trimUnframedRetired() {
	if g.frameStarted {
		return
	}
	if excess := len(g.retiredBGs) - gpuPMREMUnframedRetiredCap; excess > 0 {
		for i := range excess {
			if g.retiredBGs[i].bg != nil {
				_ = g.retiredBGs[i].bg.Close()
			}
			disposeScope(g.retiredBGs[i].scope)
			g.retiredBGs[i] = pmremRetiredBG{}
		}
		copy(g.retiredBGs, g.retiredBGs[excess:])
		for i := len(g.retiredBGs) - excess; i < len(g.retiredBGs); i++ {
			g.retiredBGs[i] = pmremRetiredBG{}
		}
		g.retiredBGs = g.retiredBGs[:len(g.retiredBGs)-excess]
	}
	if excess := len(g.retiredRings) - gpuPMREMUnframedRetiredCap; excess > 0 {
		for i := range excess {
			untrackGPUResource(g.retiredRings[i].trackID)
			if g.retiredRings[i].buf != nil {
				_ = g.retiredRings[i].buf.Close()
			}
			disposeScope(g.retiredRings[i].scope)
			g.retiredRings[i] = pmremRetiredRing{}
		}
		copy(g.retiredRings, g.retiredRings[excess:])
		for i := len(g.retiredRings) - excess; i < len(g.retiredRings); i++ {
			g.retiredRings[i] = pmremRetiredRing{}
		}
		g.retiredRings = g.retiredRings[:len(g.retiredRings)-excess]
	}
}

func (g *GPUPMREMGenerator) releaseRetired() error {
	var err error
	for i := range g.retiredBGs {
		if g.retiredBGs[i].bg != nil {
			err = errors.Join(err, g.retiredBGs[i].bg.Close())
		}
		disposeScope(g.retiredBGs[i].scope)
		g.retiredBGs[i] = pmremRetiredBG{}
	}
	g.retiredBGs = g.retiredBGs[:0]

	for i := range g.retiredRings {
		untrackGPUResource(g.retiredRings[i].trackID)
		if g.retiredRings[i].buf != nil {
			err = errors.Join(err, g.retiredRings[i].buf.Close())
		}
		disposeScope(g.retiredRings[i].scope)
		g.retiredRings[i] = pmremRetiredRing{}
	}
	g.retiredRings = g.retiredRings[:0]
	return err
}

// Valid reports whether g is open, its owning scope is live, and its GPU
// device, layout, and uniform ring buffer are valid.
func (g *GPUPMREMGenerator) Valid() bool {
	if g == nil || g.closed || g.dev == nil || g.dev.IsLost() {
		return false
	}
	if g.cx != nil && g.cx.Disposed() {
		return false
	}
	return g.layout != nil && g.layout.Valid() && g.ringBuf != nil && g.ringBuf.Valid()
}

// SampleCount returns the GGX importance sample count per texel.
func (g *GPUPMREMGenerator) SampleCount() int {
	if g == nil {
		return 0
	}
	return int(g.sampleCount)
}

// BeginFrame marks the start of a new frame, resets the dynamic uniform ring
// cursor to 0, and releases any buffers or bind groups retired during prior
// frames. Keep calling BeginFrame once per frame before recording prefilter
// passes.
func (g *GPUPMREMGenerator) BeginFrame() {
	if g == nil || g.closed {
		return
	}
	g.frameStarted = true
	g.ringCursor = 0
	_ = g.releaseRetired()
}

// ResetIncremental resets the incremental prefilter cursor back to mip 0, face
// [gpu.CubeFacePosX].
func (g *GPUPMREMGenerator) ResetIncremental() {
	if g == nil {
		return
	}
	g.incMip = 0
	g.incFace = 0
}

// IncrementalProgress returns the number of face/mip slices completed in the
// current incremental sweep and the total slices (6 * dst.MipLevels()).
func (g *GPUPMREMGenerator) IncrementalProgress(dst *CubeRenderTarget) (completed, total int) {
	if g == nil || !dst.Valid() {
		return 0, 0
	}
	mips := dst.MipLevels()
	total = int(mips) * ProbeCubeFaceCount
	if g.incMip >= mips {
		return 0, total
	}
	completed = int(g.incMip)*ProbeCubeFaceCount + int(g.incFace)
	return completed, total
}

func (g *GPUPMREMGenerator) validateCall(dev *gpu.Device, enc RenderPassTarget, src *GPUCubemap, dst *CubeRenderTarget) (*gpu.Device, error) {
	if g == nil || g.closed {
		return nil, fmt.Errorf("%w: GPU PMREM generator is closed", ErrInvalidGPUPMREM)
	}
	if dev != nil && dev != g.dev {
		return nil, fmt.Errorf("%w: device does not match generator device", ErrInvalidGPUPMREM)
	}
	if dev == nil {
		dev = g.dev
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if g.cx != nil && g.cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidGPUPMREM)
	}
	if !g.Valid() {
		return nil, fmt.Errorf("%w: GPU PMREM generator resources are invalid", ErrInvalidGPUPMREM)
	}
	if isNilPassTarget(enc) {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if !src.Valid() {
		return nil, fmt.Errorf("%w: source cubemap is nil or invalid", ErrInvalidGPUPMREM)
	}
	if !dst.Valid() {
		return nil, fmt.Errorf("%w: destination cube render target is nil or invalid", ErrInvalidGPUPMREM)
	}
	if src.Texture() == dst.ColorTexture() {
		return nil, fmt.Errorf("%w: source and destination cubemap textures must be distinct", ErrInvalidGPUPMREM)
	}
	return dev, nil
}

func (g *GPUPMREMGenerator) recordSlice(
	dev *gpu.Device,
	enc RenderPassTarget,
	pipe *gpu.Pipeline,
	src *GPUCubemap,
	dst *CubeRenderTarget,
	face gpu.CubeFace,
	mip uint32,
) error {
	mips := dst.MipLevels()
	var roughness float32
	if mips > 1 {
		roughness = float32(mip) / float32(mips-1)
	}
	mw, mh := gpu.MipSize(dst.Size(), dst.Size(), mip)
	bg, offset, err := g.writeParams(dev, src, pmremParams{
		face:        uint32(face),
		sampleCount: g.sampleCount,
		roughness:   roughness,
		srcSize:     float32(max(src.Size(), 1)),
		srcMaxLOD:   src.MaxLOD(),
	})
	if err != nil {
		return err
	}
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: fmt.Sprintf("%s.mip%d.face%d", g.label, mip, face),
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    dst.ColorTexture(),
			MipLevel:   mip,
			ArrayLayer: uint32(face),
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
		}},
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin PMREM render pass for mip %d face %d", ErrInvalidGPUPMREM, mip, face)
	}
	pass.SetViewport(0, 0, float32(mw), float32(mh), 0, 1)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg, offset)
	pass.Draw(3, 0)
	pass.End()
	return nil
}

// Prefilter records portable fragment-shader GGX specular prefilter passes for
// all 6 faces and every mip level of dst from src into enc. It never calls
// [gpu.Device.Submit] or [gpu.Device.ReadTexture].
func (g *GPUPMREMGenerator) Prefilter(dev *gpu.Device, enc RenderPassTarget, src *GPUCubemap, dst *CubeRenderTarget) error {
	activeDev, err := g.validateCall(dev, enc, src, dst)
	if err != nil {
		return err
	}
	pipe, err := g.ensurePipeline(dst.ColorFormat())
	if err != nil {
		return err
	}
	mips := dst.MipLevels()
	for mip := range mips {
		for f := range ProbeCubeFaceCount {
			if err := g.recordSlice(activeDev, enc, pipe, src, dst, gpu.CubeFace(f), mip); err != nil {
				return err
			}
		}
	}
	g.incMip = 0
	g.incFace = 0
	return nil
}

// PrefilterSlice records a single (face, mip) GGX prefilter render pass from
// src into dst inside enc.
func (g *GPUPMREMGenerator) PrefilterSlice(dev *gpu.Device, enc RenderPassTarget, src *GPUCubemap, dst *CubeRenderTarget, face gpu.CubeFace, mip uint32) error {
	activeDev, err := g.validateCall(dev, enc, src, dst)
	if err != nil {
		return err
	}
	if face >= ProbeCubeFaceCount {
		return fmt.Errorf("%w: face %d out of range [0, 5]", ErrInvalidGPUPMREM, face)
	}
	if mip >= dst.MipLevels() {
		return fmt.Errorf("%w: mip %d out of range [0, %d)", ErrInvalidGPUPMREM, mip, dst.MipLevels())
	}
	pipe, err := g.ensurePipeline(dst.ColorFormat())
	if err != nil {
		return err
	}
	return g.recordSlice(activeDev, enc, pipe, src, dst, face, mip)
}

// PrefilterNext records up to sliceCount face/mip slices of dst from src into
// enc, advancing g's incremental cursor across (mip 0..MipLevels-1, face 0..5).
// When the sweep reaches the last face of the coarsest mip, done is true and
// the cursor wraps back to (mip=0, face=0) for the next sweep.
func (g *GPUPMREMGenerator) PrefilterNext(dev *gpu.Device, enc RenderPassTarget, src *GPUCubemap, dst *CubeRenderTarget, sliceCount int) (done bool, processed int, err error) {
	activeDev, err := g.validateCall(dev, enc, src, dst)
	if err != nil {
		return false, 0, err
	}
	if sliceCount <= 0 {
		return false, 0, nil
	}
	mips := dst.MipLevels()
	totalSlices := int(mips) * ProbeCubeFaceCount
	if sliceCount > totalSlices {
		sliceCount = totalSlices
	}
	if g.incMip >= mips {
		g.incMip = 0
		g.incFace = 0
	}
	pipe, err := g.ensurePipeline(dst.ColorFormat())
	if err != nil {
		return false, 0, err
	}
	for range sliceCount {
		if err := g.recordSlice(activeDev, enc, pipe, src, dst, gpu.CubeFace(g.incFace), g.incMip); err != nil {
			return false, processed, err
		}
		processed++
		g.incFace++
		if g.incFace >= ProbeCubeFaceCount {
			g.incFace = 0
			g.incMip++
			if g.incMip >= mips {
				g.incMip = 0
				done = true
				break
			}
		}
	}
	return done, processed, nil
}

// Close releases all GPU resources owned by g (including pipelines, layouts,
// uniform rings, and any retired objects) immediately. Safe to call on nil or
// more than once.
func (g *GPUPMREMGenerator) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	g.frameStarted = false

	var err error
	err = errors.Join(err, g.releaseRetired())

	if g.cachedBG.bg != nil {
		err = errors.Join(err, g.cachedBG.bg.Close())
	}
	disposeScope(g.cachedBG.scope)
	g.cachedBG = pmremCachedBG{}

	untrackGPUResource(g.ringTrackID)
	g.ringTrackID = 0
	if g.ringBuf != nil {
		err = errors.Join(err, g.ringBuf.Close())
		g.ringBuf = nil
	}
	disposeScope(g.ringScope)
	g.ringScope = nil

	for _, id := range g.pipeTrackIDs {
		untrackGPUResource(id)
	}
	g.pipeTrackIDs = nil
	for k, p := range g.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(g.pipes, k)
	}
	if g.layout != nil {
		err = errors.Join(err, g.layout.Close())
		g.layout = nil
	}
	disposeScope(g.baseScope)
	g.baseScope = nil
	return err
}

// UpdateGPUCubemapHDR writes src's faces (and optional mip chain) in-place into
// an existing [GPUCubemap] of matching base size without reallocating the GPU
// texture or invalidating bound bind groups.
func UpdateGPUCubemapHDR(dev *gpu.Device, dst *GPUCubemap, src *HDRCubemap) error {
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !dst.Valid() {
		return fmt.Errorf("%w: destination GPUCubemap is nil or invalid", ErrInvalidCubemap)
	}
	if err := src.Validate(); err != nil {
		return err
	}
	if uint32(src.Size) != dst.Size() {
		return fmt.Errorf("%w: source cubemap size %d does not match destination size %d", ErrInvalidCubemap, src.Size, dst.Size())
	}
	format := dst.Format()
	switch format {
	case gpu.FormatRGBA16Float, gpu.FormatRGBA32Float, gpu.FormatRGBA8Unorm:
	default:
		return fmt.Errorf("%w: unsupported in-place HDR update format %s", ErrInvalidCubemap, format)
	}

	tex := dst.Texture()
	dstMips := int(dst.MipLevels())
	for face := range gpu.CubeFace(ProbeCubeFaceCount) {
		data, bpr := encodeHDRFaceBytes(src.Faces[face], src.Size, format)
		dev.WriteTextureMip(tex, 0, uint32(face), data, bpr)
	}
	if dstMips <= 1 {
		return nil
	}
	writtenMips := 0
	if len(src.Mips) > 0 {
		limit := min(dstMips-1, len(src.Mips))
		for m := range limit {
			mw, _ := gpu.MipSize(dst.Size(), dst.Size(), uint32(m+1))
			for face := range gpu.CubeFace(ProbeCubeFaceCount) {
				data, bpr := encodeHDRFaceBytes(src.Mips[m][face], int(mw), format)
				dev.WriteTextureMip(tex, uint32(m+1), uint32(face), data, bpr)
			}
		}
		writtenMips = limit
		if writtenMips >= dstMips-1 {
			return nil
		}
	}
	pyr := buildLinearHDRCubemapPyramid(src)
	limit := min(dstMips, len(pyr.levels))
	for l := writtenMips + 1; l < limit; l++ {
		lv := pyr.levels[l]
		pix := make([][3]float32, lv.size*lv.size)
		for face := range gpu.CubeFace(ProbeCubeFaceCount) {
			for i, c := range lv.faces[face] {
				pix[i] = [3]float32{float32(c[0]), float32(c[1]), float32(c[2])}
			}
			data, bpr := encodeHDRFaceBytes(pix, lv.size, format)
			dev.WriteTextureMip(tex, uint32(l), uint32(face), data, bpr)
		}
	}
	return nil
}

// --- Lightweight L2 Spherical Harmonics irradiance reduction helpers ---

// IrradianceSHFromFaceAverages computes L2 diffuse spherical harmonic
// irradiance from the six linear RGB cubemap face averages (+X, -X, +Y, -Y, +Z,
// -Z) using exact 1x1-per-face cubemap solid angles (4*pi / 6 per face) and
// Ramamoorthi-Hanrahan cosine-lobe convolution weights.
func IrradianceSHFromFaceAverages(faceRGB [6][3]float32) IrradianceSH {
	cm := &HDRCubemap{Size: 1}
	for f := range ProbeCubeFaceCount {
		c := faceRGB[f]
		for ch := range 3 {
			if !finite(c[ch]) || c[ch] < 0 {
				c[ch] = 0
			}
		}
		cm.Faces[f] = [][3]float32{c}
	}
	sh, _ := ComputeIrradianceSHHDR(cm)
	return sh
}

// ReadIrradianceSH asynchronously reads back a single small mip level (such as
// the coarsest 1x1..4x4 mip of a prefiltered [CubeRenderTarget]) across all 6
// faces and integrates L2 [IrradianceSH] irradiance in onDone without stalling
// the caller on a full-resolution readback.
//
// Note that sampling a high-roughness (for example roughness 1.0) GGX
// prefiltered mip applies a specular pre-blur before cosine-lobe SH projection,
// which attenuates L1/L2 directional contrast compared to integrating mip 0.
func ReadIrradianceSH(dev *gpu.Device, cube *CubeRenderTarget, mipLevel uint32, onDone func(IrradianceSH, error)) {
	finish := func(sh IrradianceSH, err error) {
		if onDone != nil {
			onDone(sh, err)
		}
	}
	if dev == nil || dev.IsLost() {
		finish(IrradianceSH{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"})
		return
	}
	if !cube.Valid() {
		finish(IrradianceSH{}, fmt.Errorf("%w: cube render target is nil or invalid", ErrInvalidGPUPMREM))
		return
	}
	if mipLevel >= cube.MipLevels() {
		mipLevel = cube.MipLevels() - 1
	}
	mwU, _ := gpu.MipSize(cube.Size(), cube.Size(), mipLevel)
	mw := int(mwU)
	format := cube.ColorFormat()
	tex := cube.ColorTexture()

	cm, err := NewHDRCubemap(mw)
	if err != nil {
		finish(IrradianceSH{}, err)
		return
	}

	var (
		firstErr  error
		remaining = ProbeCubeFaceCount
	)
	for f := range ProbeCubeFaceCount {
		faceIdx := f
		dev.ReadTexture(tex, gpu.TextureRegion{
			MipLevel:   mipLevel,
			ArrayLayer: uint32(faceIdx),
			Width:      mwU,
			Height:     mwU,
		}, func(raw []byte, readErr error) {
			if readErr != nil {
				if firstErr == nil {
					firstErr = readErr
				}
			} else if decErr := decodeCubeMipFaceToHDR(cm.Faces[faceIdx], raw, mw, format); decErr != nil {
				if firstErr == nil {
					firstErr = decErr
				}
			}
			remaining--
			if remaining > 0 {
				return
			}
			if firstErr != nil {
				finish(IrradianceSH{}, firstErr)
				return
			}
			sh, shErr := ComputeIrradianceSHHDR(cm)
			finish(sh, shErr)
		})
	}
}

func decodeCubeMipFaceToHDR(dst [][3]float32, raw []byte, size int, format gpu.TextureFormat) error {
	n := size * size
	if len(dst) < n {
		return fmt.Errorf("%w: face buffer too small (%d < %d)", ErrInvalidGPUPMREM, len(dst), n)
	}
	clampHDR := func(v float32) float32 {
		if !finite(v) || v <= 0 {
			return 0
		}
		if v > maxHDRChannel {
			return maxHDRChannel
		}
		return v
	}
	switch format {
	case gpu.FormatRGBA16Float:
		want := n * 8
		if len(raw) < want {
			return fmt.Errorf("%w: RGBA16Float readback returned %d bytes, want %d", ErrInvalidGPUPMREM, len(raw), want)
		}
		for i := range n {
			off := i * 8
			dst[i] = [3]float32{
				clampHDR(HalfToFloat32(binary.LittleEndian.Uint16(raw[off+0:]))),
				clampHDR(HalfToFloat32(binary.LittleEndian.Uint16(raw[off+2:]))),
				clampHDR(HalfToFloat32(binary.LittleEndian.Uint16(raw[off+4:]))),
			}
		}
		return nil
	case gpu.FormatRGBA8UnormSRGB:
		want := n * 4
		if len(raw) < want {
			return fmt.Errorf("%w: RGBA8UnormSRGB readback returned %d bytes, want %d", ErrInvalidGPUPMREM, len(raw), want)
		}
		ensureSRGBLUTs()
		for i := range n {
			off := i * 4
			dst[i] = [3]float32{
				float32(srgbToLinearLUT[raw[off+0]]),
				float32(srgbToLinearLUT[raw[off+1]]),
				float32(srgbToLinearLUT[raw[off+2]]),
			}
		}
		return nil
	default:
		want := n * 4
		if len(raw) < want {
			return fmt.Errorf("%w: RGBA8Unorm readback returned %d bytes, want %d", ErrInvalidGPUPMREM, len(raw), want)
		}
		for i := range n {
			off := i * 4
			dst[i] = [3]float32{
				float32(raw[off+0]) / 255.0,
				float32(raw[off+1]) / 255.0,
				float32(raw[off+2]) / 255.0,
			}
		}
		return nil
	}
}

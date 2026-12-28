package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidHiZ is wrapped by validation and lifecycle errors returned by
// [NewHiZPyramid] and [HiZPyramid].
var ErrInvalidHiZ = errors.New("render3d: invalid Hi-Z pyramid")

const (
	hizResourceOwner   = "hiz"
	hizParamsByteSize  = 32
	hizWorkgroupSizeXY = 8
)

// HiZPyramidOptions configures [NewHiZPyramid].
type HiZPyramidOptions struct {
	// Label prefixes debug labels on GPU textures, buffers, pipelines, and
	// render3d.Resources() entries.
	Label string
	// Width and Height specify the level-0 dimensions of the depth pyramid in
	// texels (matching the scene depth buffer passed to [HiZPyramid.Build]).
	Width  uint32
	Height uint32
	// ReversedZ selects reversed [1, 0] depth (near -> 1, far -> 0), using
	// conservative MIN reduction across child texels instead of conservative MAX
	// reduction used for forward [0, 1] depth.
	ReversedZ bool
	// ForceFragmentFallback forces the fullscreen fragment-shader mip-chain
	// builder even when dev.SupportsCompute() is true, enabling deterministic
	// testing of the WebGL 2 / GLES 3.0 fallback path on compute-capable devices.
	ForceFragmentFallback bool
	// Retained opts allocated GPU resources into automatic restoration across
	// GPU device loss.
	Retained bool
}

// hiZCopyTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame].
type hiZCopyTarget interface {
	CopyTextureToTexture(src, dst gpu.TextureCopy, width, height, layers uint32)
}

// hiZComputeTarget is implemented by both [*gpu.Encoder] and [*gpu.Frame].
type hiZComputeTarget interface {
	RenderPassTarget
	hiZCopyTarget
	BeginComputePass() *gpu.ComputePass
}

type hizRetiredLevels struct {
	scope      *core.Scope
	pyramidTex *gpu.Texture
	mipTex     []*gpu.Texture
	paramBuf   *gpu.Buffer
	reduceBGs  []*gpu.BindGroup
	blitBGs    []*gpu.BindGroup
	depthBG    *gpu.BindGroup
	depthScope *core.Scope
	trackIDs   []uint64
}

type hizRetiredBG struct {
	scope *core.Scope
	bg    *gpu.BindGroup
}

// runInScope executes fn with sc as the active NSGo scope owner when sc is
// non-nil, ensuring Scope.Child, Scope.Cleanup, dev.Create*, and
// trackGPUResource bind to sc rather than any transient enclosing reactive
// Effect scope.
func runInScope(sc *core.Scope, fn func()) {
	if sc == nil {
		fn()
		return
	}
	sc.Run(fn)
}

// ownedChildScope creates a child scope explicitly owned by parent even when
// called from inside an active reactive core.Effect.
func ownedChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

// HiZPyramid builds and maintains a conservative hierarchical-Z (Hi-Z) depth
// mip pyramid in [gpu.FormatR32Float] from a single-sampled scene depth texture.
//
// In forward-Z [0, 1] mode, each coarser mip stores the conservative MAX depth
// of its parent footprint; in reversed-Z [1, 0] mode, it stores the
// conservative MIN depth. Whenever a parent mip dimension is odd and greater
// than 1, the reduction includes the extra 3rd column and/or 3rd row so border
// and shared texels are never dropped and visible silhouettes are never falsely
// occluded.
//
// HiZPyramid runs on WGSL compute shaders when dev.SupportsCompute() and
// storage textures are available, and automatically falls back to fullscreen
// fragment render passes otherwise (or when ForceFragmentFallback is set).
// Build never calls dev.Submit. Call [HiZPyramid.BeginFrame] once per frame
// (after submitting the previous frame's commands) to flush any textures or
// bind groups retired by mid-frame [HiZPyramid.Resize] or sceneDepth swaps.
//
// Use HiZPyramid from the engine goroutine, like the [gpu.Device] it came from.
type HiZPyramid struct {
	cx          *core.Scope
	baseScope   *core.Scope // owns pipelines and layouts
	dev         *gpu.Device
	label       string
	retained    bool
	reversedZ   bool
	useCompute  bool
	align       uint64
	width       uint32
	height      uint32
	mipCount    uint32
	generation  uint64
	usedInFrame bool
	closed      bool

	// Shared layouts & pipelines (live for the lifetime of HiZPyramid).
	copyDepthLayout *gpu.BindGroupLayout
	reduceLayout    *gpu.BindGroupLayout
	blitLayout      *gpu.BindGroupLayout

	csCopyDepthPipe *gpu.ComputePipeline
	csReducePipe    *gpu.ComputePipeline

	fsCopyDepthPipe *gpu.Pipeline
	fsReducePipe    *gpu.Pipeline
	fsBlitPipe      *gpu.Pipeline

	// Resolution-dependent resources (replaced atomically on Resize).
	levelScope *core.Scope
	pyramidTex *gpu.Texture
	mipTex     []*gpu.Texture
	paramBuf   *gpu.Buffer
	reduceBGs  []*gpu.BindGroup // indexed by mip level [1..mipCount-1]
	blitBGs    []*gpu.BindGroup // indexed by mip level [0..mipCount-1] (fragment mode without CopyTextureToTexture)
	trackIDs   []uint64

	// Cached bind group for the most recent sceneDepth texture.
	depthScope *core.Scope
	depthSrc   *gpu.Texture
	depthBG    *gpu.BindGroup

	// Deferred retirements freed in BeginFrame or Close so earlier passes in
	// the same encoder never reference closed objects.
	retiredLevels []hizRetiredLevels
	retiredBGs    []hizRetiredBG
}

const hizComputeCopyDepthWGSL = `
@group(0) @binding(0) var depth_tex: texture_depth_2d;
@group(0) @binding(1) var out_tex: texture_storage_2d<r32float, write>;

@compute @workgroup_size(8, 8, 1)
fn cs_copy_depth(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(depth_tex, 0);
	if (gid.x >= dims.x || gid.y >= dims.y) {
		return;
	}
	let d = textureLoad(depth_tex, vec2<i32>(i32(gid.x), i32(gid.y)), 0);
	textureStore(out_tex, vec2<i32>(i32(gid.x), i32(gid.y)), vec4<f32>(d, 0.0, 0.0, 1.0));
}
`

const hizComputeReduceWGSL = `
struct HiZParams {
	src_size: vec2<u32>,
	dst_size: vec2<u32>,
	reversed_z: u32,
	pad0: u32,
	pad1: u32,
	pad2: u32,
}

@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var out_tex: texture_storage_2d<r32float, write>;
@group(0) @binding(2) var<uniform> params: HiZParams;

fn combine_depth(a: f32, b: f32, rev: u32) -> f32 {
	if (rev != 0u) {
		return min(a, b);
	}
	return max(a, b);
}

@compute @workgroup_size(8, 8, 1)
fn cs_reduce(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dst_size.x || gid.y >= params.dst_size.y) {
		return;
	}
	let max_c = vec2<i32>(i32(params.src_size.x) - 1, i32(params.src_size.y) - 1);
	let sx0 = min(i32(gid.x * 2u), max_c.x);
	let sy0 = min(i32(gid.y * 2u), max_c.y);
	let sx1 = min(sx0 + 1, max_c.x);
	let sy1 = min(sy0 + 1, max_c.y);

	let rev = params.reversed_z;
	let d00 = textureLoad(src_tex, vec2<i32>(sx0, sy0), 0).x;
	let d10 = textureLoad(src_tex, vec2<i32>(sx1, sy0), 0).x;
	let d01 = textureLoad(src_tex, vec2<i32>(sx0, sy1), 0).x;
	let d11 = textureLoad(src_tex, vec2<i32>(sx1, sy1), 0).x;
	var res = combine_depth(combine_depth(d00, d10, rev), combine_depth(d01, d11, rev), rev);

	let odd_x = (params.src_size.x > 1u) && ((params.src_size.x & 1u) != 0u);
	let odd_y = (params.src_size.y > 1u) && ((params.src_size.y & 1u) != 0u);
	let sx2 = min(sx0 + 2, max_c.x);
	let sy2 = min(sy0 + 2, max_c.y);

	if (odd_x) {
		let d20 = textureLoad(src_tex, vec2<i32>(sx2, sy0), 0).x;
		let d21 = textureLoad(src_tex, vec2<i32>(sx2, sy1), 0).x;
		res = combine_depth(res, combine_depth(d20, d21, rev), rev);
	}
	if (odd_y) {
		let d02 = textureLoad(src_tex, vec2<i32>(sx0, sy2), 0).x;
		let d12 = textureLoad(src_tex, vec2<i32>(sx1, sy2), 0).x;
		res = combine_depth(res, combine_depth(d02, d12, rev), rev);
	}
	if (odd_x && odd_y) {
		let d22 = textureLoad(src_tex, vec2<i32>(sx2, sy2), 0).x;
		res = combine_depth(res, d22, rev);
	}

	textureStore(out_tex, vec2<i32>(i32(gid.x), i32(gid.y)), vec4<f32>(res, 0.0, 0.0, 1.0));
}
`

const hizFullscreenVS = `
struct HiZVSOut {
	@builtin(position) pos: vec4<f32>,
}

@vertex
fn vs_hiz(@builtin(vertex_index) vid: u32) -> HiZVSOut {
	var out: HiZVSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	return out;
}
`

const hizFragCopyDepthWGSL = hizFullscreenVS + `
@group(0) @binding(0) var depth_tex: texture_depth_2d;

@fragment
fn fs_copy_depth(in: HiZVSOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(depth_tex, 0);
	let cx = clamp(i32(in.pos.x), 0, i32(dims.x) - 1);
	let cy = clamp(i32(in.pos.y), 0, i32(dims.y) - 1);
	let d = textureLoad(depth_tex, vec2<i32>(cx, cy), 0);
	return vec4<f32>(d, 0.0, 0.0, 1.0);
}
`

const hizFragReduceWGSL = hizFullscreenVS + `
struct HiZParams {
	src_size: vec2<u32>,
	dst_size: vec2<u32>,
	reversed_z: u32,
	pad0: u32,
	pad1: u32,
	pad2: u32,
}

@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var<uniform> params: HiZParams;

fn combine_depth(a: f32, b: f32, rev: u32) -> f32 {
	if (rev != 0u) {
		return min(a, b);
	}
	return max(a, b);
}

@fragment
fn fs_reduce(in: HiZVSOut) -> @location(0) vec4<f32> {
	let dx = clamp(u32(in.pos.x), 0u, params.dst_size.x - 1u);
	let dy = clamp(u32(in.pos.y), 0u, params.dst_size.y - 1u);
	let max_c = vec2<i32>(i32(params.src_size.x) - 1, i32(params.src_size.y) - 1);
	let sx0 = min(i32(dx * 2u), max_c.x);
	let sy0 = min(i32(dy * 2u), max_c.y);
	let sx1 = min(sx0 + 1, max_c.x);
	let sy1 = min(sy0 + 1, max_c.y);

	let rev = params.reversed_z;
	let d00 = textureLoad(src_tex, vec2<i32>(sx0, sy0), 0).x;
	let d10 = textureLoad(src_tex, vec2<i32>(sx1, sy0), 0).x;
	let d01 = textureLoad(src_tex, vec2<i32>(sx0, sy1), 0).x;
	let d11 = textureLoad(src_tex, vec2<i32>(sx1, sy1), 0).x;
	var res = combine_depth(combine_depth(d00, d10, rev), combine_depth(d01, d11, rev), rev);

	let odd_x = (params.src_size.x > 1u) && ((params.src_size.x & 1u) != 0u);
	let odd_y = (params.src_size.y > 1u) && ((params.src_size.y & 1u) != 0u);
	let sx2 = min(sx0 + 2, max_c.x);
	let sy2 = min(sy0 + 2, max_c.y);

	if (odd_x) {
		let d20 = textureLoad(src_tex, vec2<i32>(sx2, sy0), 0).x;
		let d21 = textureLoad(src_tex, vec2<i32>(sx2, sy1), 0).x;
		res = combine_depth(res, combine_depth(d20, d21, rev), rev);
	}
	if (odd_y) {
		let d02 = textureLoad(src_tex, vec2<i32>(sx0, sy2), 0).x;
		let d12 = textureLoad(src_tex, vec2<i32>(sx1, sy2), 0).x;
		res = combine_depth(res, combine_depth(d02, d12, rev), rev);
	}
	if (odd_x && odd_y) {
		let d22 = textureLoad(src_tex, vec2<i32>(sx2, sy2), 0).x;
		res = combine_depth(res, d22, rev);
	}

	return vec4<f32>(res, 0.0, 0.0, 1.0);
}
`

const hizFragBlitWGSL = hizFullscreenVS + `
@group(0) @binding(0) var src_tex: texture_2d<f32>;

@fragment
fn fs_blit(in: HiZVSOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_tex, 0);
	let cx = clamp(i32(in.pos.x), 0, i32(dims.x) - 1);
	let cy = clamp(i32(in.pos.y), 0, i32(dims.y) - 1);
	let d = textureLoad(src_tex, vec2<i32>(cx, cy), 0).x;
	return vec4<f32>(d, 0.0, 0.0, 1.0);
}
`

// NewHiZPyramid allocates a [HiZPyramid] of opts.Width x opts.Height on dev,
// scoped to cx. All GPU textures and buffers are tracked in [Resources] under
// owner "hiz" and released cleanly on [HiZPyramid.Close] or scope disposal.
func NewHiZPyramid(cx *core.Scope, dev *gpu.Device, opts HiZPyramidOptions) (*HiZPyramid, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidHiZ)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidHiZ, opts.Width, opts.Height)
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (opts.Width > maxDim || opts.Height > maxDim) {
		return nil, fmt.Errorf("%w: dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidHiZ, opts.Width, opts.Height, maxDim)
	}
	if !dev.SupportsFormat(gpu.FormatR32Float) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: HiZPyramid requires FormatR32Float"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.hiz"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	useCompute := !opts.ForceFragmentFallback && dev.SupportsCompute() && dev.Capabilities().Features.StorageTextures
	if !useCompute && !dev.SupportsFormatUsage(gpu.FormatR32Float, gpu.FormatUsageSampled|gpu.FormatUsageRenderable) {
		return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: HiZPyramid without compute draws to FormatR32Float, which the device cannot"}
	}

	h := &HiZPyramid{
		cx:         cx,
		baseScope:  ownedChildScope(cx),
		dev:        dev,
		label:      label,
		retained:   opts.Retained,
		reversedZ:  opts.ReversedZ,
		useCompute: useCompute,
		align:      align,
	}

	fail := func(err error) (*HiZPyramid, error) {
		_ = h.Close()
		return nil, err
	}

	if err := h.createPipelines(); err != nil {
		return fail(err)
	}
	if err := h.allocateLevels(opts.Width, opts.Height, false); err != nil {
		return fail(err)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = h.Close()
			})
		})
	}
	return h, nil
}

func (h *HiZPyramid) createPipelines() error {
	dev, sc := h.dev, h.baseScope
	var err error
	runInScope(sc, func() {
		if h.useCompute {
			h.copyDepthLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
				Label: h.label + ".cs_copy.layout",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
					{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
				},
				Retained: h.retained,
			})
			if err != nil {
				return
			}
			h.reduceLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
				Label: h.label + ".cs_reduce.layout",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
					{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
					{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
				},
				Retained: h.retained,
			})
			if err != nil {
				return
			}
			var copyMod *gpu.ShaderModule
			copyMod, err = gpu.CompileWGSL(hizComputeCopyDepthWGSL)
			if err != nil {
				err = fmt.Errorf("%w: compile copy depth compute shader: %w", ErrInvalidHiZ, err)
				return
			}
			h.csCopyDepthPipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
				Label:    h.label + ".cs_copy",
				Compute:  gpu.ShaderStage{Module: copyMod, EntryPoint: "cs_copy_depth"},
				Layouts:  []*gpu.BindGroupLayout{h.copyDepthLayout},
				Retained: h.retained,
			})
			if err != nil {
				return
			}
			var redMod *gpu.ShaderModule
			redMod, err = gpu.CompileWGSL(hizComputeReduceWGSL)
			if err != nil {
				err = fmt.Errorf("%w: compile reduce compute shader: %w", ErrInvalidHiZ, err)
				return
			}
			h.csReducePipe, err = dev.CreateComputePipeline(sc, gpu.ComputePipelineDesc{
				Label:    h.label + ".cs_reduce",
				Compute:  gpu.ShaderStage{Module: redMod, EntryPoint: "cs_reduce"},
				Layouts:  []*gpu.BindGroupLayout{h.reduceLayout},
				Retained: h.retained,
			})
			return
		}

		// Fragment-shader fallback path (WebGL 2 / GLES 3.0 / NoGPUCompute).
		// fsBlitPipe and blitLayout are created lazily only when a bare
		// RenderPassTarget without CopyTextureToTexture is passed to Build.
		h.copyDepthLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
			Label: h.label + ".fs_copy.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			},
			Retained: h.retained,
		})
		if err != nil {
			return
		}
		h.reduceLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
			Label: h.label + ".fs_reduce.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
			},
			Retained: h.retained,
		})
		if err != nil {
			return
		}

		var copyMod *gpu.ShaderModule
		copyMod, err = gpu.CompileWGSL(hizFragCopyDepthWGSL)
		if err != nil {
			err = fmt.Errorf("%w: compile copy depth fragment shader: %w", ErrInvalidHiZ, err)
			return
		}
		h.fsCopyDepthPipe, err = dev.CreatePipeline(sc, gpu.PipelineDesc{
			Label:     h.label + ".fs_copy",
			Vertex:    gpu.ShaderStage{Module: copyMod, EntryPoint: "vs_hiz"},
			Fragment:  gpu.ShaderStage{Module: copyMod, EntryPoint: "fs_copy_depth"},
			Layouts:   []*gpu.BindGroupLayout{h.copyDepthLayout},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: gpu.FormatR32Float, WriteMask: gpu.ColorWriteAll}},
			Retained:  h.retained,
		})
		if err != nil {
			return
		}

		var redMod *gpu.ShaderModule
		redMod, err = gpu.CompileWGSL(hizFragReduceWGSL)
		if err != nil {
			err = fmt.Errorf("%w: compile reduce fragment shader: %w", ErrInvalidHiZ, err)
			return
		}
		h.fsReducePipe, err = dev.CreatePipeline(sc, gpu.PipelineDesc{
			Label:     h.label + ".fs_reduce",
			Vertex:    gpu.ShaderStage{Module: redMod, EntryPoint: "vs_hiz"},
			Fragment:  gpu.ShaderStage{Module: redMod, EntryPoint: "fs_reduce"},
			Layouts:   []*gpu.BindGroupLayout{h.reduceLayout},
			Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			Targets:   []gpu.ColorTargetState{{Format: gpu.FormatR32Float, WriteMask: gpu.ColorWriteAll}},
			Retained:  h.retained,
		})
	})
	return err
}

func (h *HiZPyramid) ensureBlitFallback() error {
	var err error
	if h.fsBlitPipe == nil || !h.fsBlitPipe.Valid() {
		dev, sc := h.dev, h.baseScope
		runInScope(sc, func() {
			if h.blitLayout == nil || !h.blitLayout.Valid() {
				h.blitLayout, err = dev.CreateBindGroupLayoutDesc(sc, gpu.BindGroupLayoutDesc{
					Label: h.label + ".fs_blit.layout",
					Entries: []gpu.BindGroupLayoutEntry{
						{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					},
					Retained: h.retained,
				})
				if err != nil {
					return
				}
			}
			var blitMod *gpu.ShaderModule
			blitMod, err = gpu.CompileWGSL(hizFragBlitWGSL)
			if err != nil {
				err = fmt.Errorf("%w: compile blit fragment shader: %w", ErrInvalidHiZ, err)
				return
			}
			h.fsBlitPipe, err = dev.CreatePipeline(sc, gpu.PipelineDesc{
				Label:     h.label + ".fs_blit",
				Vertex:    gpu.ShaderStage{Module: blitMod, EntryPoint: "vs_hiz"},
				Fragment:  gpu.ShaderStage{Module: blitMod, EntryPoint: "fs_blit"},
				Layouts:   []*gpu.BindGroupLayout{h.blitLayout},
				Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:   []gpu.ColorTargetState{{Format: gpu.FormatR32Float, WriteMask: gpu.ColorWriteAll}},
				Retained:  h.retained,
			})
		})
		if err != nil {
			return err
		}
	}
	if len(h.blitBGs) == int(h.mipCount) {
		allValid := true
		for _, bg := range h.blitBGs {
			if bg == nil || !bg.Valid() {
				allValid = false
				break
			}
		}
		if allValid {
			return nil
		}
	}
	bgs := make([]*gpu.BindGroup, h.mipCount)
	runInScope(h.levelScope, func() {
		for lvl := range h.mipCount {
			var bg *gpu.BindGroup
			bg, err = h.dev.CreateBindGroupDesc(h.levelScope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.blit.bg.%d", h.label, lvl),
				Layout: h.blitLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: h.mipTex[lvl]},
				},
			})
			if err != nil {
				return
			}
			bgs[lvl] = bg
		}
	})
	if err != nil {
		for _, bg := range bgs {
			if bg != nil {
				_ = bg.Close()
			}
		}
		return err
	}
	h.blitBGs = bgs
	return nil
}

func (h *HiZPyramid) allocateLevels(w, hgt uint32, deferRelease bool) error {
	dev := h.dev
	mipCount := gpu.MaxMipLevels(w, hgt)
	sc := ownedChildScope(h.cx)

	var (
		pyramidTex *gpu.Texture
		mipTex     = make([]*gpu.Texture, mipCount)
		paramBuf   *gpu.Buffer
		reduceBGs  []*gpu.BindGroup
		trackIDs   []uint64
	)

	rollback := func(err error) error {
		for _, id := range trackIDs {
			untrackGPUResource(id)
		}
		for _, bg := range reduceBGs {
			if bg != nil {
				_ = bg.Close()
			}
		}
		if paramBuf != nil {
			_ = paramBuf.Close()
		}
		for _, t := range mipTex {
			if t != nil {
				_ = t.Close()
			}
		}
		if pyramidTex != nil {
			_ = pyramidTex.Close()
		}
		disposeScope(sc)
		return err
	}

	var err error
	runInScope(sc, func() {
		pyramidTex, err = dev.CreateTexture(sc, gpu.TextureDesc{
			Label:     h.label + ".pyramid",
			Dimension: gpu.Dim2D,
			Width:     w,
			Height:    hgt,
			Layers:    1,
			MipLevels: mipCount,
			Format:    gpu.FormatR32Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc | gpu.TextureRenderAttachment,
			Retained:  h.retained,
		})
		if err != nil {
			return
		}
		var pyramidBytes uint64
		for lvl := range mipCount {
			mw, mh := gpu.MipSize(w, hgt, lvl)
			pyramidBytes += gpu.FormatR32Float.ByteSize(mw, mh)
		}
		trackIDs = append(trackIDs, trackGPUResource(sc, GPUResource{
			Label:  h.label + ".pyramid",
			Kind:   GPUResourceTexture,
			Bytes:  pyramidBytes,
			Format: gpu.FormatR32Float.String(),
			Owner:  hizResourceOwner,
		}))

		mipUsage := gpu.TextureSampled | gpu.TextureCopySrc | gpu.TextureRenderAttachment
		if h.useCompute {
			mipUsage = gpu.TextureSampled | gpu.TextureCopySrc | gpu.TextureStorageBinding
		}
		var mipTotalBytes uint64
		for lvl := range mipCount {
			mw, mh := gpu.MipSize(w, hgt, lvl)
			var t *gpu.Texture
			t, err = dev.CreateTexture(sc, gpu.TextureDesc{
				Label:     fmt.Sprintf("%s.mip%d", h.label, lvl),
				Dimension: gpu.Dim2D,
				Width:     mw,
				Height:    mh,
				Layers:    1,
				MipLevels: 1,
				Format:    gpu.FormatR32Float,
				Usage:     mipUsage,
				Retained:  h.retained,
			})
			if err != nil {
				return
			}
			mipTex[lvl] = t
			mipTotalBytes += gpu.FormatR32Float.ByteSize(mw, mh)
		}
		trackIDs = append(trackIDs, trackGPUResource(sc, GPUResource{
			Label:  h.label + ".mips",
			Kind:   GPUResourceTexture,
			Bytes:  mipTotalBytes,
			Format: gpu.FormatR32Float.String(),
			Owner:  hizResourceOwner,
		}))

		// Pre-populate dynamic-offset uniform slots for levels 1..mipCount-1 for
		// BOTH forward-Z (slots 0..mipCount-2) and reversed-Z (slots mipCount-1..2*(mipCount-1)-1),
		// so Build needs zero per-frame WriteBuffer calls and SetReversedZ never
		// clobbers earlier Build calls in the same encoder.
		if mipCount > 1 {
			perMode := uint64(mipCount - 1)
			bufBytes := make([]byte, perMode*2*h.align)
			for mode := range uint64(2) {
				rev := uint32(mode)
				for lvl := uint32(1); lvl < mipCount; lvl++ {
					sw, sh := gpu.MipSize(w, hgt, lvl-1)
					dw, dh := gpu.MipSize(w, hgt, lvl)
					off := (mode*perMode + uint64(lvl-1)) * h.align
					binary.LittleEndian.PutUint32(bufBytes[off+0:], sw)
					binary.LittleEndian.PutUint32(bufBytes[off+4:], sh)
					binary.LittleEndian.PutUint32(bufBytes[off+8:], dw)
					binary.LittleEndian.PutUint32(bufBytes[off+12:], dh)
					binary.LittleEndian.PutUint32(bufBytes[off+16:], rev)
				}
			}
			paramBuf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
				Label:    h.label + ".params",
				Size:     uint64(len(bufBytes)),
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     bufBytes,
				Retained: h.retained,
			})
			if err != nil {
				return
			}
			trackIDs = append(trackIDs, trackGPUResource(sc, GPUResource{
				Label: h.label + ".params",
				Kind:  GPUResourceBuffer,
				Bytes: paramBuf.Size(),
				Owner: hizResourceOwner,
			}))

			reduceBGs = make([]*gpu.BindGroup, mipCount)
			for lvl := uint32(1); lvl < mipCount; lvl++ {
				var entries []gpu.BindGroupEntry
				if h.useCompute {
					entries = []gpu.BindGroupEntry{
						{Binding: 0, Texture: mipTex[lvl-1]},
						{Binding: 1, Texture: mipTex[lvl]},
						{Binding: 2, Buffer: paramBuf, Size: hizParamsByteSize},
					}
				} else {
					entries = []gpu.BindGroupEntry{
						{Binding: 0, Texture: mipTex[lvl-1]},
						{Binding: 1, Buffer: paramBuf, Size: hizParamsByteSize},
					}
				}
				var bg *gpu.BindGroup
				bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
					Label:   fmt.Sprintf("%s.reduce.bg.%d", h.label, lvl),
					Layout:  h.reduceLayout,
					Entries: entries,
				})
				if err != nil {
					return
				}
				reduceBGs[lvl] = bg
			}
		}
	})
	if err != nil {
		return rollback(err)
	}

	// Swap in new levels; retire or release old levels safely.
	if h.pyramidTex != nil {
		old := hizRetiredLevels{
			scope:      h.levelScope,
			pyramidTex: h.pyramidTex,
			mipTex:     h.mipTex,
			paramBuf:   h.paramBuf,
			reduceBGs:  h.reduceBGs,
			blitBGs:    h.blitBGs,
			depthBG:    h.depthBG,
			depthScope: h.depthScope,
			trackIDs:   h.trackIDs,
		}
		if deferRelease {
			h.retiredLevels = append(h.retiredLevels, old)
		} else {
			_ = closeRetiredHiZLevels(&old)
		}
	}

	h.levelScope = sc
	h.pyramidTex = pyramidTex
	h.mipTex = mipTex
	h.paramBuf = paramBuf
	h.reduceBGs = reduceBGs
	h.blitBGs = nil
	h.trackIDs = trackIDs
	h.depthScope = nil
	h.depthSrc = nil
	h.depthBG = nil
	h.width = w
	h.height = hgt
	h.mipCount = mipCount
	h.generation++
	return nil
}

func closeRetiredHiZLevels(r *hizRetiredLevels) error {
	var err error
	for _, id := range r.trackIDs {
		untrackGPUResource(id)
	}
	if r.depthBG != nil {
		err = errors.Join(err, r.depthBG.Close())
	}
	disposeScope(r.depthScope)
	for _, bg := range r.reduceBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	for _, bg := range r.blitBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	if r.paramBuf != nil {
		err = errors.Join(err, r.paramBuf.Close())
	}
	for _, t := range r.mipTex {
		if t != nil {
			err = errors.Join(err, t.Close())
		}
	}
	if r.pyramidTex != nil {
		err = errors.Join(err, r.pyramidTex.Close())
	}
	disposeScope(r.scope)
	*r = hizRetiredLevels{}
	return err
}

func (h *HiZPyramid) releaseRetired() error {
	var err error
	for i := range h.retiredLevels {
		err = errors.Join(err, closeRetiredHiZLevels(&h.retiredLevels[i]))
	}
	h.retiredLevels = h.retiredLevels[:0]
	for i := range h.retiredBGs {
		if h.retiredBGs[i].bg != nil {
			err = errors.Join(err, h.retiredBGs[i].bg.Close())
		}
		disposeScope(h.retiredBGs[i].scope)
		h.retiredBGs[i] = hizRetiredBG{}
	}
	h.retiredBGs = h.retiredBGs[:0]
	return err
}

// Valid reports whether h is open, its owning scope has not been disposed, and
// its underlying GPU device and textures are live.
func (h *HiZPyramid) Valid() bool {
	if h == nil || h.closed || h.dev == nil || h.dev.IsLost() {
		return false
	}
	if h.cx != nil && h.cx.Disposed() {
		return false
	}
	return h.pyramidTex != nil && h.pyramidTex.Valid()
}

// Width returns the level-0 width in texels.
func (h *HiZPyramid) Width() uint32 {
	if h == nil {
		return 0
	}
	return h.width
}

// Height returns the level-0 height in texels.
func (h *HiZPyramid) Height() uint32 {
	if h == nil {
		return 0
	}
	return h.height
}

// MipCount returns the number of mip levels in the Hi-Z pyramid.
func (h *HiZPyramid) MipCount() uint32 {
	if h == nil {
		return 0
	}
	return h.mipCount
}

// MipSize returns the width and height in texels of mip level, or (0, 0) if
// out of range.
func (h *HiZPyramid) MipSize(level uint32) (uint32, uint32) {
	if h == nil || level >= h.mipCount || h.width == 0 || h.height == 0 {
		return 0, 0
	}
	return gpu.MipSize(h.width, h.height, level)
}

// ReversedZ reports whether h reduces using conservative MIN (reversed [1, 0]
// depth) instead of conservative MAX (forward [0, 1] depth).
func (h *HiZPyramid) ReversedZ() bool {
	return h != nil && h.reversedZ
}

// SetReversedZ switches between forward-Z [0, 1] conservative MAX reduction and
// reversed-Z [1, 0] conservative MIN reduction without reallocating GPU
// resources.
func (h *HiZPyramid) SetReversedZ(reversed bool) {
	if h == nil {
		return
	}
	h.reversedZ = reversed
}

// UsesCompute reports whether h builds its mip chain via WGSL compute shaders.
func (h *HiZPyramid) UsesCompute() bool {
	return h.Valid() && h.useCompute
}

// UsesFragmentFallback reports whether h builds its mip chain via fullscreen
// fragment render passes.
func (h *HiZPyramid) UsesFragmentFallback() bool {
	return h.Valid() && !h.useCompute
}

// Texture returns the single mipmapped [gpu.FormatR32Float] texture containing
// all [HiZPyramid.MipCount] conservative depth levels, or nil if invalid.
// Sample it using textureLoad or [SamplerNearestClamp] (never FilterLinear).
func (h *HiZPyramid) Texture() *gpu.Texture {
	if !h.Valid() {
		return nil
	}
	return h.pyramidTex
}

// MipTexture returns the single-mip [gpu.FormatR32Float] texture for mip level,
// or nil if h is invalid or level >= MipCount().
func (h *HiZPyramid) MipTexture(level uint32) *gpu.Texture {
	if !h.Valid() || level >= h.mipCount {
		return nil
	}
	return h.mipTex[level]
}

// Generation returns a monotonic counter starting at 1 that increments on every
// [HiZPyramid.Resize] that reallocates textures.
func (h *HiZPyramid) Generation() uint64 {
	if h == nil {
		return 0
	}
	return h.generation
}

// ByteSize returns the GPU memory held by h's active textures and parameter
// uniform buffer in bytes.
func (h *HiZPyramid) ByteSize() uint64 {
	if !h.Valid() {
		return 0
	}
	var total uint64
	for lvl := range h.mipCount {
		mw, mh := gpu.MipSize(h.width, h.height, lvl)
		// Both pyramidTex and per-mip scratch mipTex[lvl] store R32Float.
		total += 2 * gpu.FormatR32Float.ByteSize(mw, mh)
	}
	if h.paramBuf != nil {
		total += h.paramBuf.Size()
	}
	return total
}

// BeginFrame marks the start of a new GPU frame/encoder and releases any
// textures or bind groups retired during the previous frame.
func (h *HiZPyramid) BeginFrame() {
	if h == nil || h.closed {
		return
	}
	h.usedInFrame = false
	_ = h.releaseRetired()
}

// Resize reallocates the Hi-Z mip chain for w x h. It is a no-op when h is
// already w x h. If [HiZPyramid.Build] has already recorded commands in the
// current frame, prior textures are deferred for release in
// [HiZPyramid.BeginFrame] so in-flight passes never see closed resources.
func (h *HiZPyramid) Resize(w, hgt uint32) error {
	if h == nil || h.closed {
		return fmt.Errorf("%w: Hi-Z pyramid is closed", ErrInvalidHiZ)
	}
	if h.dev == nil || h.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if h.cx != nil && h.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidHiZ)
	}
	if w == 0 || hgt == 0 {
		return fmt.Errorf("%w: dimensions %dx%d must be positive", ErrInvalidHiZ, w, hgt)
	}
	if maxDim := h.dev.Limits().MaxTextureDimension2D; maxDim > 0 && (w > maxDim || hgt > maxDim) {
		return fmt.Errorf("%w: dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidHiZ, w, hgt, maxDim)
	}
	if h.width == w && h.height == hgt && h.pyramidTex != nil && h.pyramidTex.Valid() {
		return nil
	}
	return h.allocateLevels(w, hgt, h.usedInFrame)
}

func (h *HiZPyramid) depthBindGroup(sceneDepth *gpu.Texture) (*gpu.BindGroup, error) {
	if h.depthSrc == sceneDepth && h.depthBG != nil && h.depthBG.Valid() {
		return h.depthBG, nil
	}
	sc := ownedChildScope(h.cx)
	var entries []gpu.BindGroupEntry
	if h.useCompute {
		entries = []gpu.BindGroupEntry{
			{Binding: 0, Texture: sceneDepth},
			{Binding: 1, Texture: h.mipTex[0]},
		}
	} else {
		entries = []gpu.BindGroupEntry{
			{Binding: 0, Texture: sceneDepth},
		}
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = h.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   h.label + ".depth.bg",
			Layout:  h.copyDepthLayout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if h.depthBG != nil {
		if h.usedInFrame {
			h.retiredBGs = append(h.retiredBGs, hizRetiredBG{scope: h.depthScope, bg: h.depthBG})
		} else {
			_ = h.depthBG.Close()
			disposeScope(h.depthScope)
		}
	}
	h.depthScope = sc
	h.depthSrc = sceneDepth
	h.depthBG = bg
	return bg, nil
}

// Build records the conservative Hi-Z depth pyramid passes into target (a
// [*gpu.Encoder] or [*gpu.Frame]) reading from single-sampled sceneDepth.
// Build never calls dev.Submit.
//
// sceneDepth must be a live, single-sampled (SampleCount <= 1), 2D (Dim2D,
// Layers <= 1), sampled (TextureSampled) depth/stencil texture matching
// h.Width() x h.Height().
func (h *HiZPyramid) Build(target RenderPassTarget, sceneDepth *gpu.Texture) error {
	if h == nil || h.closed {
		return fmt.Errorf("%w: Hi-Z pyramid is closed", ErrInvalidHiZ)
	}
	if h.dev == nil || h.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if h.cx != nil && h.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidHiZ)
	}
	if !h.Valid() {
		return fmt.Errorf("%w: Hi-Z pyramid textures are not valid", ErrInvalidHiZ)
	}
	if isNilPassTarget(target) {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if sceneDepth == nil || !sceneDepth.Valid() {
		return fmt.Errorf("%w: sceneDepth texture is nil or invalid", ErrInvalidHiZ)
	}
	td := sceneDepth.Desc()
	if td.SampleCount > 1 {
		return fmt.Errorf("%w: sceneDepth must be single-sampled, got SampleCount=%d", ErrInvalidHiZ, td.SampleCount)
	}
	if td.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: sceneDepth must be Dim2D, got %v", ErrInvalidHiZ, td.Dimension)
	}
	if td.Layers > 1 {
		return fmt.Errorf("%w: sceneDepth must have a single layer, got Layers=%d", ErrInvalidHiZ, td.Layers)
	}
	if !td.Format.IsDepthStencil() {
		return fmt.Errorf("%w: sceneDepth format %s is not a depth/stencil format", ErrInvalidHiZ, td.Format)
	}
	if td.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: sceneDepth lacks TextureSampled usage", ErrInvalidHiZ)
	}
	if td.Width != h.width || td.Height != h.height {
		return fmt.Errorf("%w: sceneDepth dimensions %dx%d do not match HiZPyramid %dx%d (call Resize first)", ErrInvalidHiZ, td.Width, td.Height, h.width, h.height)
	}

	var ct hiZComputeTarget
	if h.useCompute {
		var ok bool
		ct, ok = target.(hiZComputeTarget)
		if !ok {
			return fmt.Errorf("%w: compute HiZPyramid requires *gpu.Encoder or *gpu.Frame target", ErrInvalidHiZ)
		}
	}

	var blitNeeded bool
	if !h.useCompute {
		if _, ok := target.(hiZCopyTarget); !ok {
			blitNeeded = true
			if err := h.ensureBlitFallback(); err != nil {
				return err
			}
		}
	}

	depthBG, err := h.depthBindGroup(sceneDepth)
	if err != nil {
		return err
	}
	h.usedInFrame = true

	var modeBase uint64
	if h.reversedZ && h.mipCount > 1 {
		modeBase = uint64(h.mipCount-1) * h.align
	}

	if h.useCompute {
		// Level 0: load depth_tex -> mipTex[0].
		cp := ct.BeginComputePass()
		if cp == nil {
			return fmt.Errorf("%w: failed to begin Hi-Z copy compute pass", ErrInvalidHiZ)
		}
		cp.SetPipeline(h.csCopyDepthPipe)
		cp.SetBindGroup(0, depthBG)
		gx0 := (h.width + hizWorkgroupSizeXY - 1) / hizWorkgroupSizeXY
		gy0 := (h.height + hizWorkgroupSizeXY - 1) / hizWorkgroupSizeXY
		if err := cp.Dispatch(gx0, gy0, 1); err != nil {
			cp.End()
			return fmt.Errorf("render3d: Hi-Z copy depth dispatch failed: %w", err)
		}
		cp.End()

		// Levels 1..mipCount-1: conservative 2x2 (+ odd border) reduction.
		for lvl := uint32(1); lvl < h.mipCount; lvl++ {
			mw, mh := gpu.MipSize(h.width, h.height, lvl)
			cp := ct.BeginComputePass()
			if cp == nil {
				return fmt.Errorf("%w: failed to begin Hi-Z reduce compute pass for mip %d", ErrInvalidHiZ, lvl)
			}
			cp.SetPipeline(h.csReducePipe)
			dynOff := uint32(modeBase + uint64(lvl-1)*h.align)
			cp.SetBindGroup(0, h.reduceBGs[lvl], dynOff)
			gx := (mw + hizWorkgroupSizeXY - 1) / hizWorkgroupSizeXY
			gy := (mh + hizWorkgroupSizeXY - 1) / hizWorkgroupSizeXY
			if err := cp.Dispatch(gx, gy, 1); err != nil {
				cp.End()
				return fmt.Errorf("render3d: Hi-Z reduce mip %d dispatch failed: %w", lvl, err)
			}
			cp.End()
		}

		// Copy each per-mip R32Float texture into the combined mipmapped pyramidTex.
		for lvl := range h.mipCount {
			mw, mh := gpu.MipSize(h.width, h.height, lvl)
			ct.CopyTextureToTexture(
				gpu.TextureCopy{Texture: h.mipTex[lvl]},
				gpu.TextureCopy{Texture: h.pyramidTex, MipLevel: lvl},
				mw, mh, 1,
			)
		}
		return nil
	}

	// Fragment-shader fallback path.
	rp0 := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: h.label + ".fs_copy",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: h.mipTex[0],
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	if rp0 == nil {
		return fmt.Errorf("%w: failed to begin Hi-Z copy render pass", ErrInvalidHiZ)
	}
	rp0.SetViewport(0, 0, float32(h.width), float32(h.height), 0, 1)
	rp0.SetPipeline(h.fsCopyDepthPipe)
	rp0.SetBindGroup(0, depthBG)
	rp0.Draw(3, 0)
	rp0.End()

	for lvl := uint32(1); lvl < h.mipCount; lvl++ {
		mw, mh := gpu.MipSize(h.width, h.height, lvl)
		rp := target.BeginRenderPass(gpu.RenderPassDesc{
			Label: fmt.Sprintf("%s.fs_reduce.mip%d", h.label, lvl),
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: h.mipTex[lvl],
				LoadOp:  gpu.LoadClear,
				StoreOp: gpu.StoreStore,
			}},
		})
		if rp == nil {
			return fmt.Errorf("%w: failed to begin Hi-Z reduce render pass for mip %d", ErrInvalidHiZ, lvl)
		}
		rp.SetViewport(0, 0, float32(mw), float32(mh), 0, 1)
		rp.SetPipeline(h.fsReducePipe)
		dynOff := uint32(modeBase + uint64(lvl-1)*h.align)
		rp.SetBindGroup(0, h.reduceBGs[lvl], dynOff)
		rp.Draw(3, 0)
		rp.End()
	}

	if !blitNeeded {
		copyTarget := target.(hiZCopyTarget)
		for lvl := range h.mipCount {
			mw, mh := gpu.MipSize(h.width, h.height, lvl)
			copyTarget.CopyTextureToTexture(
				gpu.TextureCopy{Texture: h.mipTex[lvl]},
				gpu.TextureCopy{Texture: h.pyramidTex, MipLevel: lvl},
				mw, mh, 1,
			)
		}
		return nil
	}

	// Render-pass blit fallback for custom RenderPassTarget implementations.
	for lvl := range h.mipCount {
		mw, mh := gpu.MipSize(h.width, h.height, lvl)
		rp := target.BeginRenderPass(gpu.RenderPassDesc{
			Label: fmt.Sprintf("%s.fs_blit.mip%d", h.label, lvl),
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:  h.pyramidTex,
				MipLevel: lvl,
				LoadOp:   gpu.LoadClear,
				StoreOp:  gpu.StoreStore,
			}},
		})
		if rp == nil {
			return fmt.Errorf("%w: failed to begin Hi-Z blit render pass for mip %d", ErrInvalidHiZ, lvl)
		}
		rp.SetViewport(0, 0, float32(mw), float32(mh), 0, 1)
		rp.SetPipeline(h.fsBlitPipe)
		rp.SetBindGroup(0, h.blitBGs[lvl])
		rp.Draw(3, 0)
		rp.End()
	}
	return nil
}

// Close releases all GPU resources owned by h (including any retired resources)
// immediately rather than waiting for scope disposal. Safe to call more than
// once.
func (h *HiZPyramid) Close() error {
	if h == nil || h.closed {
		return nil
	}
	h.closed = true
	h.usedInFrame = false

	var err error
	err = errors.Join(err, h.releaseRetired())

	cur := hizRetiredLevels{
		scope:      h.levelScope,
		pyramidTex: h.pyramidTex,
		mipTex:     h.mipTex,
		paramBuf:   h.paramBuf,
		reduceBGs:  h.reduceBGs,
		blitBGs:    h.blitBGs,
		depthBG:    h.depthBG,
		depthScope: h.depthScope,
		trackIDs:   h.trackIDs,
	}
	err = errors.Join(err, closeRetiredHiZLevels(&cur))
	h.levelScope = nil
	h.pyramidTex = nil
	h.mipTex = nil
	h.paramBuf = nil
	h.reduceBGs = nil
	h.blitBGs = nil
	h.depthBG = nil
	h.depthScope = nil
	h.depthSrc = nil
	h.trackIDs = nil

	for _, p := range []*gpu.ComputePipeline{h.csCopyDepthPipe, h.csReducePipe} {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range []*gpu.Pipeline{h.fsCopyDepthPipe, h.fsReducePipe, h.fsBlitPipe} {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, l := range []*gpu.BindGroupLayout{h.copyDepthLayout, h.reduceLayout, h.blitLayout} {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
	}
	h.csCopyDepthPipe, h.csReducePipe = nil, nil
	h.fsCopyDepthPipe, h.fsReducePipe, h.fsBlitPipe = nil, nil, nil
	h.copyDepthLayout, h.reduceLayout, h.blitLayout = nil, nil, nil

	disposeScope(h.baseScope)
	h.baseScope = nil
	return err
}

// reduceHiZLevelCPU computes one conservative Hi-Z mip level on the CPU using
// the exact same 2x2 (+ odd border column/row) reduction as the GPU shaders.
func reduceHiZLevelCPU(src []float32, srcW, srcH uint32, reversedZ bool) ([]float32, uint32, uint32) {
	dstW, dstH := gpu.MipSize(srcW, srcH, 1)
	dst := make([]float32, int(dstW)*int(dstH))
	oddX := srcW > 1 && (srcW&1) != 0
	oddY := srcH > 1 && (srcH&1) != 0
	maxX := int(srcW) - 1
	maxY := int(srcH) - 1
	sw := int(srcW)

	combine := func(a, b float32) float32 {
		if reversedZ {
			if b < a {
				return b
			}
			return a
		}
		if b > a {
			return b
		}
		return a
	}

	for y := range int(dstH) {
		sy0 := min(y*2, maxY)
		sy1 := min(sy0+1, maxY)
		sy2 := min(sy0+2, maxY)
		for x := range int(dstW) {
			sx0 := min(x*2, maxX)
			sx1 := min(sx0+1, maxX)
			sx2 := min(sx0+2, maxX)

			d00 := src[sy0*sw+sx0]
			d10 := src[sy0*sw+sx1]
			d01 := src[sy1*sw+sx0]
			d11 := src[sy1*sw+sx1]
			v := combine(combine(d00, d10), combine(d01, d11))
			if oddX {
				v = combine(v, combine(src[sy0*sw+sx2], src[sy1*sw+sx2]))
			}
			if oddY {
				v = combine(v, combine(src[sy2*sw+sx0], src[sy2*sw+sx1]))
			}
			if oddX && oddY {
				v = combine(v, src[sy2*sw+sx2])
			}
			dst[y*int(dstW)+x] = v
		}
	}
	return dst, dstW, dstH
}

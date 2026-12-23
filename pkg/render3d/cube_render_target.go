package render3d

import (
	"errors"
	"fmt"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidCubeRenderTarget is wrapped by validation and lifecycle errors
// returned by [NewCubeRenderTarget], [CubeRenderTarget], and [CubeCamera].
var ErrInvalidCubeRenderTarget = errors.New("render3d: invalid cube render target")

const (
	cubeRTOwner              = "cube_rt"
	cubeRTUnframedRetiredCap = 4

	defaultCubeCameraNear float32 = 0.05
	defaultCubeCameraFar  float32 = 100
)

// CubeRenderTargetOptions configures [NewCubeRenderTarget].
type CubeRenderTargetOptions struct {
	// Label prefixes debug labels on GPU textures, samplers, pipelines, and
	// [Resources] entries.
	Label string
	// Size is the edge length of each cubemap face in texels (must be positive
	// and within the device's MaxTextureDimension2D).
	Size uint32
	// ColorFormat selects the cubemap color texture format:
	// [gpu.FormatRGBA16Float], [gpu.FormatRGBA8Unorm], or
	// [gpu.FormatRGBA8UnormSRGB]. [gpu.FormatUndefined] picks
	// [gpu.FormatRGBA16Float] when supported by the device, falling back to
	// [gpu.FormatRGBA8Unorm].
	ColorFormat gpu.TextureFormat
	// DepthFormat selects the shared square depth attachment format:
	// [gpu.FormatDepth24Plus], [gpu.FormatDepth24PlusStencil8],
	// [gpu.FormatDepth32Float], or [gpu.FormatUndefined] for a color-only
	// cubemap target (such as a [GPUPMREMGenerator] destination).
	DepthFormat gpu.TextureFormat
	// MipLevels sets the number of mip levels allocated for the cubemap color
	// texture. Zero defaults to 1; values must not exceed
	// [gpu.MaxMipLevels](Size, Size).
	MipLevels uint32
	// ReversedZ marks this target as using reversed [1, 0] depth (near -> 1,
	// far -> 0), making [CubeRenderTarget.DefaultClearDepth] return 0 instead
	// of 1.
	ReversedZ bool
	// Retained opts allocated GPU textures, samplers, and pipelines into
	// automatic restoration across GPU device loss.
	Retained bool
}

type cubeRTRetired struct {
	scope       *core.Scope
	colorTex    *gpu.Texture
	depthTex    *gpu.Texture
	faceScratch *gpu.Texture
	flipBG      *gpu.BindGroup
	trackIDs    []uint64
}

// CubeRenderTarget owns a 6-face [gpu.DimCube] color texture (with optional mip
// chain) and an optional shared square depth buffer for GPU-native cubemap
// rendering and PMREM prefiltering with zero [gpu.Device.ReadTexture] stalls.
//
// Each face renders directly into its cubemap [gpu.ColorAttachment.ArrayLayer]
// (and [gpu.ColorAttachment.MipLevel]) inside a single command encoder. Call
// [CubeRenderTarget.GPUCubemap] to obtain a non-owning [*GPUCubemap] handle for
// [SkyboxPipeline.BindCubemap], [NewGPUIBLBuffer], [NewProbeIBLUniform], or
// [GPUPMREMGenerator] without risking double-closes.
//
// Call [CubeRenderTarget.BeginFrame] once per frame after submitting prior
// commands so textures retired by mid-frame [CubeRenderTarget.Resize] are
// released safely. Use CubeRenderTarget from the engine goroutine, like the
// [gpu.Device] it came from.
type CubeRenderTarget struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	colorFormat  gpu.TextureFormat
	depthFormat  gpu.TextureFormat
	size         uint32
	reqMips      uint32
	mipLevels    uint32
	reversedZ    bool
	retained     bool
	frameStarted bool
	closed       bool

	sampler         *gpu.Sampler
	flipLayout      *gpu.BindGroupLayout
	flipPipe        *gpu.Pipeline
	flipPipeTrackID uint64

	levelScope     *core.Scope
	colorTex       *gpu.Texture
	depthTex       *gpu.Texture
	faceScratch    *gpu.Texture
	flipBG         *gpu.BindGroup
	cubeView       *GPUCubemap
	trackIDs       []uint64
	scratchTrackID uint64

	retired []cubeRTRetired
}

const cubeFlipYWGSL = `
struct CubeFlipVSOut {
	@builtin(position) pos: vec4<f32>,
}

@vertex
fn vs_cube_flip(@builtin(vertex_index) vid: u32) -> CubeFlipVSOut {
	var out: CubeFlipVSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	return out;
}

@group(0) @binding(0) var src_face: texture_2d<f32>;

@fragment
fn fs_cube_flip(in: CubeFlipVSOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_face, 0);
	let max_x = max(i32(dims.x) - 1, 0);
	let max_y = max(i32(dims.y) - 1, 0);
	let cx = clamp(i32(in.pos.x), 0, max_x);
	let cy = clamp(max_y - i32(in.pos.y), 0, max_y);
	return textureLoad(src_face, vec2<i32>(cx, cy), 0);
}
`

// NewCubeRenderTarget allocates a [CubeRenderTarget] on dev, scoped to cx.
// All GPU textures are tracked in [Resources] under owner "cube_rt" and
// released on [CubeRenderTarget.Close] or scope disposal.
func NewCubeRenderTarget(cx *core.Scope, dev *gpu.Device, opts CubeRenderTargetOptions) (*CubeRenderTarget, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidCubeRenderTarget)
	}
	if opts.Size == 0 {
		return nil, fmt.Errorf("%w: face size must be positive", ErrInvalidCubeRenderTarget)
	}
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && opts.Size > maxDim {
		return nil, fmt.Errorf("%w: face size %d exceeds MaxTextureDimension2D %d", ErrInvalidCubeRenderTarget, opts.Size, maxDim)
	}
	colorFmt, err := resolveCubeRTColorFormat(dev, opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	if err := validateCubeRTDepthFormat(dev, opts.DepthFormat); err != nil {
		return nil, err
	}
	maxMips := gpu.MaxMipLevels(opts.Size, opts.Size)
	reqMips := opts.MipLevels
	mipLevels := reqMips
	if mipLevels == 0 {
		mipLevels = 1
	}
	if mipLevels > maxMips {
		return nil, fmt.Errorf("%w: mip levels %d exceed maximum %d for face size %d", ErrInvalidCubeRenderTarget, mipLevels, maxMips, opts.Size)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.cube_rt"
	}

	rt := &CubeRenderTarget{
		cx:          cx,
		baseScope:   ownedChildScope(cx),
		dev:         dev,
		label:       label,
		colorFormat: colorFmt,
		depthFormat: opts.DepthFormat,
		reqMips:     reqMips,
		reversedZ:   opts.ReversedZ,
		retained:    opts.Retained,
	}

	fail := func(err error) (*CubeRenderTarget, error) {
		_ = rt.Close()
		return nil, err
	}

	runInScope(rt.baseScope, func() {
		rt.sampler, err = dev.CreateSampler(rt.baseScope, gpu.SamplerDesc{
			Label:        label + ".sampler",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
	})
	if err != nil {
		return fail(err)
	}
	if err := rt.allocateTargets(opts.Size, mipLevels, false); err != nil {
		return fail(err)
	}

	if cx != nil {
		runInScope(cx, func() {
			cx.Cleanup(func() {
				_ = rt.Close()
			})
		})
	}
	return rt, nil
}

func resolveCubeRTColorFormat(dev *gpu.Device, requested gpu.TextureFormat) (gpu.TextureFormat, error) {
	switch requested {
	case gpu.FormatUndefined:
		if dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return gpu.FormatRGBA16Float, nil
		}
		return gpu.FormatRGBA8Unorm, nil
	case gpu.FormatRGBA16Float:
		if !dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return gpu.FormatUndefined, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: CubeRenderTarget FormatRGBA16Float is not supported by this device"}
		}
		return gpu.FormatRGBA16Float, nil
	case gpu.FormatRGBA8Unorm, gpu.FormatRGBA8UnormSRGB:
		return requested, nil
	default:
		return gpu.FormatUndefined, fmt.Errorf("%w: unsupported color format %s (expected RGBA16Float, RGBA8Unorm, or RGBA8UnormSRGB)", ErrInvalidCubeRenderTarget, requested)
	}
}

func validateCubeRTDepthFormat(dev *gpu.Device, format gpu.TextureFormat) error {
	switch format {
	case gpu.FormatUndefined, gpu.FormatDepth24Plus, gpu.FormatDepth24PlusStencil8:
		return nil
	case gpu.FormatDepth32Float:
		if !dev.SupportsFormat(gpu.FormatDepth32Float) {
			return gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: CubeRenderTarget FormatDepth32Float is not supported by this device"}
		}
		return nil
	default:
		return fmt.Errorf("%w: unsupported depth format %s (expected Depth24Plus, Depth24PlusStencil8, Depth32Float, or FormatUndefined)", ErrInvalidCubeRenderTarget, format)
	}
}

func (rt *CubeRenderTarget) allocateTargets(size, mipLevels uint32, deferRelease bool) error {
	dev := rt.dev
	sc := ownedChildScope(rt.cx)

	var (
		colorTex *gpu.Texture
		depthTex *gpu.Texture
		trackIDs []uint64
		err      error
	)

	rollback := func(err error) error {
		for _, id := range trackIDs {
			untrackGPUResource(id)
		}
		if depthTex != nil {
			_ = depthTex.Close()
		}
		if colorTex != nil {
			_ = colorTex.Close()
		}
		disposeScope(sc)
		return err
	}

	runInScope(sc, func() {
		colorTex, err = dev.CreateTexture(sc, gpu.TextureDesc{
			Label:     rt.label + ".color",
			Dimension: gpu.DimCube,
			Width:     size,
			Height:    size,
			Layers:    ProbeCubeFaceCount,
			MipLevels: mipLevels,
			Format:    rt.colorFormat,
			Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureCopyDst,
			Retained:  rt.retained,
		})
		if err != nil {
			return
		}
		var colorBytes uint64
		for lvl := range mipLevels {
			mw, mh := gpu.MipSize(size, size, lvl)
			colorBytes += ProbeCubeFaceCount * rt.colorFormat.ByteSize(mw, mh)
		}
		trackIDs = append(trackIDs, trackGPUResource(sc, GPUResource{
			Label:  rt.label + ".color",
			Kind:   GPUResourceTexture,
			Bytes:  colorBytes,
			Format: rt.colorFormat.String(),
			Owner:  cubeRTOwner,
		}))

		if rt.depthFormat != gpu.FormatUndefined {
			depthTex, err = dev.CreateTexture(sc, gpu.TextureDesc{
				Label:     rt.label + ".depth",
				Dimension: gpu.Dim2D,
				Width:     size,
				Height:    size,
				Layers:    1,
				MipLevels: 1,
				Format:    rt.depthFormat,
				Usage:     gpu.TextureRenderAttachment,
				Retained:  rt.retained,
			})
			if err != nil {
				return
			}
			trackIDs = append(trackIDs, trackGPUResource(sc, GPUResource{
				Label:  rt.label + ".depth",
				Kind:   GPUResourceTexture,
				Bytes:  rt.depthFormat.ByteSize(size, size),
				Format: rt.depthFormat.String(),
				Owner:  cubeRTOwner,
			}))
		}
	})
	if err != nil {
		return rollback(err)
	}

	if rt.colorTex != nil {
		oldIDs := rt.trackIDs
		if rt.scratchTrackID != 0 {
			oldIDs = append(oldIDs, rt.scratchTrackID)
		}
		old := cubeRTRetired{
			scope:       rt.levelScope,
			colorTex:    rt.colorTex,
			depthTex:    rt.depthTex,
			faceScratch: rt.faceScratch,
			flipBG:      rt.flipBG,
			trackIDs:    oldIDs,
		}
		if deferRelease {
			rt.retired = append(rt.retired, old)
			rt.trimUnframedRetired()
		} else {
			_ = closeCubeRTRetired(&old)
		}
	}

	rt.levelScope = sc
	rt.colorTex = colorTex
	rt.depthTex = depthTex
	rt.faceScratch = nil
	rt.flipBG = nil
	rt.size = size
	rt.mipLevels = mipLevels
	rt.trackIDs = trackIDs
	rt.scratchTrackID = 0
	rt.cubeView = newNonOwningGPUCubemap(colorTex, rt.sampler, size, mipLevels, rt.colorFormat)
	return nil
}

func (rt *CubeRenderTarget) ensureCaptureScratch() error {
	if !rt.Valid() {
		return fmt.Errorf("%w: cube render target is closed or invalid", ErrInvalidCubeRenderTarget)
	}
	var err error
	if rt.flipPipe == nil || !rt.flipPipe.Valid() {
		if rt.flipPipeTrackID != 0 {
			untrackGPUResource(rt.flipPipeTrackID)
			rt.flipPipeTrackID = 0
		}
		if rt.flipPipe != nil {
			_ = rt.flipPipe.Close()
			rt.flipPipe = nil
		}
		runInScope(rt.baseScope, func() {
			if rt.flipLayout == nil || !rt.flipLayout.Valid() {
				rt.flipLayout, err = rt.dev.CreateBindGroupLayoutDesc(rt.baseScope, gpu.BindGroupLayoutDesc{
					Label: rt.label + ".flip.layout",
					Entries: []gpu.BindGroupLayoutEntry{
						{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					},
					Retained: rt.retained,
				})
				if err != nil {
					return
				}
			}
			var mod *gpu.ShaderModule
			mod, err = compileCachedWGSL(cubeFlipYWGSL)
			if err != nil {
				return
			}
			pipeLabel := rt.label + ".flip"
			rt.flipPipe, err = rt.dev.CreatePipeline(rt.baseScope, gpu.PipelineDesc{
				Label:     pipeLabel,
				Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_cube_flip"},
				Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_cube_flip"},
				Layouts:   []*gpu.BindGroupLayout{rt.flipLayout},
				Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				Targets:   []gpu.ColorTargetState{{Format: rt.colorFormat, WriteMask: gpu.ColorWriteAll}},
				Retained:  rt.retained,
			})
			if err != nil {
				return
			}
			rt.flipPipeTrackID = trackGPUPipeline(rt.baseScope, pipeLabel, cubeRTOwner)
		})
		if err != nil {
			return err
		}
	}
	if rt.faceScratch == nil || !rt.faceScratch.Valid() || rt.flipBG == nil || !rt.flipBG.Valid() {
		var (
			scratch *gpu.Texture
			bg      *gpu.BindGroup
			trackID uint64
		)
		runInScope(rt.levelScope, func() {
			scratch, err = rt.dev.CreateTexture(rt.levelScope, gpu.TextureDesc{
				Label:     rt.label + ".face_scratch",
				Dimension: gpu.Dim2D,
				Width:     rt.size,
				Height:    rt.size,
				Layers:    1,
				MipLevels: 1,
				Format:    rt.colorFormat,
				Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
				Retained:  rt.retained,
			})
			if err != nil {
				return
			}
			bg, err = rt.dev.CreateBindGroupDesc(rt.levelScope, gpu.BindGroupDesc{
				Label:  rt.label + ".flip.bg",
				Layout: rt.flipLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: scratch},
				},
			})
			if err != nil {
				_ = scratch.Close()
				scratch = nil
				return
			}
			trackID = trackGPUResource(rt.levelScope, GPUResource{
				Label:  rt.label + ".face_scratch",
				Kind:   GPUResourceTexture,
				Bytes:  rt.colorFormat.ByteSize(rt.size, rt.size),
				Format: rt.colorFormat.String(),
				Owner:  cubeRTOwner,
			})
		})
		if err != nil {
			return err
		}
		if rt.faceScratch != nil || rt.flipBG != nil || rt.scratchTrackID != 0 {
			var staleIDs []uint64
			if rt.scratchTrackID != 0 {
				staleIDs = []uint64{rt.scratchTrackID}
			}
			rt.retired = append(rt.retired, cubeRTRetired{
				faceScratch: rt.faceScratch,
				flipBG:      rt.flipBG,
				trackIDs:    staleIDs,
			})
			rt.trimUnframedRetired()
		}
		rt.faceScratch = scratch
		rt.flipBG = bg
		rt.scratchTrackID = trackID
	}
	return nil
}

func (rt *CubeRenderTarget) trimUnframedRetired() {
	if rt.frameStarted {
		return
	}
	if excess := len(rt.retired) - cubeRTUnframedRetiredCap; excess > 0 {
		for i := range excess {
			_ = closeCubeRTRetired(&rt.retired[i])
		}
		copy(rt.retired, rt.retired[excess:])
		for i := len(rt.retired) - excess; i < len(rt.retired); i++ {
			rt.retired[i] = cubeRTRetired{}
		}
		rt.retired = rt.retired[:len(rt.retired)-excess]
	}
}

func closeCubeRTRetired(r *cubeRTRetired) error {
	var err error
	for _, id := range r.trackIDs {
		untrackGPUResource(id)
	}
	if r.flipBG != nil {
		err = errors.Join(err, r.flipBG.Close())
	}
	if r.faceScratch != nil {
		err = errors.Join(err, r.faceScratch.Close())
	}
	if r.depthTex != nil {
		err = errors.Join(err, r.depthTex.Close())
	}
	if r.colorTex != nil {
		err = errors.Join(err, r.colorTex.Close())
	}
	disposeScope(r.scope)
	*r = cubeRTRetired{}
	return err
}

func (rt *CubeRenderTarget) releaseRetired() error {
	var err error
	for i := range rt.retired {
		err = errors.Join(err, closeCubeRTRetired(&rt.retired[i]))
	}
	rt.retired = rt.retired[:0]
	return err
}

// Valid reports whether rt is open, its owning scope is live, and its GPU
// device, cubemap color texture, and sampler are valid.
func (rt *CubeRenderTarget) Valid() bool {
	if rt == nil || rt.closed || rt.dev == nil || rt.dev.IsLost() {
		return false
	}
	if rt.cx != nil && rt.cx.Disposed() {
		return false
	}
	return rt.colorTex != nil && rt.colorTex.Valid() && rt.sampler != nil && rt.sampler.Valid()
}

// ColorTexture returns the underlying 6-layer [gpu.DimCube] color texture, or
// nil if rt is invalid.
func (rt *CubeRenderTarget) ColorTexture() *gpu.Texture {
	if !rt.Valid() {
		return nil
	}
	return rt.colorTex
}

// DepthTexture returns the shared square 2D depth attachment texture, or nil
// when rt was created without a depth format or is invalid.
func (rt *CubeRenderTarget) DepthTexture() *gpu.Texture {
	if !rt.Valid() {
		return nil
	}
	return rt.depthTex
}

// Sampler returns the trilinear clamp-to-edge sampler created for the cubemap.
func (rt *CubeRenderTarget) Sampler() *gpu.Sampler {
	if !rt.Valid() {
		return nil
	}
	return rt.sampler
}

// GPUCubemap returns a non-owning [*GPUCubemap] view backed by rt's color
// texture and sampler, suitable for [SkyboxPipeline.BindCubemap],
// [NewGPUIBLBuffer], [NewProbeIBLUniform], or [GPUPMREMGenerator]. Calling
// Close on the returned handle is a safe no-op. Returns nil when rt is invalid.
func (rt *CubeRenderTarget) GPUCubemap() *GPUCubemap {
	if !rt.Valid() {
		return nil
	}
	return rt.cubeView
}

// Size returns the base mip edge length of each cubemap face in texels.
func (rt *CubeRenderTarget) Size() uint32 {
	if rt == nil {
		return 0
	}
	return rt.size
}

// MipLevels returns the number of mip levels allocated in the cubemap color
// texture.
func (rt *CubeRenderTarget) MipLevels() uint32 {
	if rt == nil {
		return 0
	}
	return rt.mipLevels
}

// ColorFormat returns the color texture format.
func (rt *CubeRenderTarget) ColorFormat() gpu.TextureFormat {
	if rt == nil {
		return gpu.FormatUndefined
	}
	return rt.colorFormat
}

// DepthFormat returns the depth texture format, or [gpu.FormatUndefined] when
// rt has no depth buffer.
func (rt *CubeRenderTarget) DepthFormat() gpu.TextureFormat {
	if rt == nil {
		return gpu.FormatUndefined
	}
	return rt.depthFormat
}

// ReversedZ reports whether rt is configured for reversed [1, 0] depth.
func (rt *CubeRenderTarget) ReversedZ() bool {
	return rt != nil && rt.reversedZ
}

// DefaultClearDepth returns 0.0 when ReversedZ is true and 1.0 otherwise.
func (rt *CubeRenderTarget) DefaultClearDepth() float32 {
	if rt != nil && rt.reversedZ {
		return 0
	}
	return 1
}

// ByteSize returns the GPU memory occupied by rt's active color cubemap,
// optional depth buffer, and optional face scratch texture.
func (rt *CubeRenderTarget) ByteSize() uint64 {
	if !rt.Valid() {
		return 0
	}
	var total uint64
	for lvl := range rt.mipLevels {
		mw, mh := gpu.MipSize(rt.size, rt.size, lvl)
		total += ProbeCubeFaceCount * rt.colorFormat.ByteSize(mw, mh)
	}
	if rt.depthTex != nil {
		total += rt.depthFormat.ByteSize(rt.size, rt.size)
	}
	if rt.faceScratch != nil {
		total += rt.colorFormat.ByteSize(rt.size, rt.size)
	}
	return total
}

func coreColorFromRGBA(c color.RGBA) core.Color {
	hex := (uint32(c.R) << 16) | (uint32(c.G) << 8) | uint32(c.B)
	return core.RGBA(hex, float32(c.A)/255.0)
}

// RenderPassDesc returns a [gpu.RenderPassDesc] that clears and renders
// directly into face (0..5, matching [gpu.CubeFacePosX]..[gpu.CubeFaceNegZ]) of
// mip level 0 of rt's [gpu.DimCube] color texture, pairing it with rt's shared
// depth buffer when present.
//
// Pass clearDepth = 1.0 for standard [0, 1] depth or 0.0 for reversed [1, 0]
// depth (or use [CubeRenderTarget.DefaultClearDepth]). Returns an empty
// descriptor when rt is invalid or face is out of [0, 5].
func (rt *CubeRenderTarget) RenderPassDesc(face int, clearColor color.RGBA, clearDepth float32) gpu.RenderPassDesc {
	return rt.RenderPassDescMip(face, 0, coreColorFromRGBA(clearColor), clearDepth)
}

// RenderPassDescMip returns a [gpu.RenderPassDesc] targeting (face, mipLevel)
// of rt's [gpu.DimCube] color texture directly. DepthStencil is attached only
// on mipLevel 0 when rt has a depth buffer (since the depth buffer matches mip
// 0 dimensions). Returns an empty descriptor when rt is invalid or face or
// mipLevel is out of range.
func (rt *CubeRenderTarget) RenderPassDescMip(face int, mipLevel uint32, clearColor core.Color, clearDepth float32) gpu.RenderPassDesc {
	if !rt.Valid() || face < 0 || face >= ProbeCubeFaceCount || mipLevel >= rt.mipLevels {
		return gpu.RenderPassDesc{}
	}
	desc := gpu.RenderPassDesc{
		Label: fmt.Sprintf("%s.face%d.mip%d", rt.label, face, mipLevel),
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.colorTex,
			MipLevel:   mipLevel,
			ArrayLayer: uint32(face),
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clearColor,
		}},
	}
	if mipLevel == 0 && rt.depthTex != nil {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			Texture:      rt.depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
		}
	}
	return desc
}

// BeginFrame marks the start of a new GPU frame/encoder and releases any
// textures retired by earlier [CubeRenderTarget.Resize] calls.
func (rt *CubeRenderTarget) BeginFrame() {
	if rt == nil || rt.closed {
		return
	}
	rt.frameStarted = true
	_ = rt.releaseRetired()
}

// Resize reallocates rt's cubemap color texture (and depth buffer when present)
// to size x size per face. It is a no-op when rt is already size x size. Prior
// textures are always deferred for release in [CubeRenderTarget.BeginFrame] or
// [CubeRenderTarget.Close] (and capped when BeginFrame is never used) so
// earlier passes in the same encoder that rendered to or sampled rt never
// reference closed objects.
func (rt *CubeRenderTarget) Resize(size uint32) error {
	if rt == nil || rt.closed {
		return fmt.Errorf("%w: cube render target is closed", ErrInvalidCubeRenderTarget)
	}
	if rt.dev == nil || rt.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if rt.cx != nil && rt.cx.Disposed() {
		return fmt.Errorf("%w: owning scope is disposed", ErrInvalidCubeRenderTarget)
	}
	if size == 0 {
		return fmt.Errorf("%w: face size must be positive", ErrInvalidCubeRenderTarget)
	}
	if maxDim := rt.dev.Limits().MaxTextureDimension2D; maxDim > 0 && size > maxDim {
		return fmt.Errorf("%w: face size %d exceeds MaxTextureDimension2D %d", ErrInvalidCubeRenderTarget, size, maxDim)
	}
	if rt.size == size && rt.colorTex != nil && rt.colorTex.Valid() {
		return nil
	}
	maxMips := gpu.MaxMipLevels(size, size)
	mips := rt.reqMips
	if mips == 0 {
		mips = 1
	}
	if mips > maxMips {
		mips = maxMips
	}
	return rt.allocateTargets(size, mips, true)
}

// Close releases all GPU resources owned by rt (including any retired textures)
// immediately rather than waiting for scope disposal. Safe to call on nil or
// more than once.
func (rt *CubeRenderTarget) Close() error {
	if rt == nil || rt.closed {
		return nil
	}
	rt.closed = true
	rt.frameStarted = false

	var err error
	err = errors.Join(err, rt.releaseRetired())

	curIDs := rt.trackIDs
	if rt.scratchTrackID != 0 {
		curIDs = append(curIDs, rt.scratchTrackID)
	}
	cur := cubeRTRetired{
		scope:       rt.levelScope,
		colorTex:    rt.colorTex,
		depthTex:    rt.depthTex,
		faceScratch: rt.faceScratch,
		flipBG:      rt.flipBG,
		trackIDs:    curIDs,
	}
	err = errors.Join(err, closeCubeRTRetired(&cur))
	rt.levelScope = nil
	rt.colorTex = nil
	rt.depthTex = nil
	rt.faceScratch = nil
	rt.flipBG = nil
	rt.cubeView = nil
	rt.trackIDs = nil
	rt.scratchTrackID = 0

	untrackGPUResource(rt.flipPipeTrackID)
	rt.flipPipeTrackID = 0
	if rt.flipPipe != nil {
		err = errors.Join(err, rt.flipPipe.Close())
		rt.flipPipe = nil
	}
	if rt.flipLayout != nil {
		err = errors.Join(err, rt.flipLayout.Close())
		rt.flipLayout = nil
	}
	if rt.sampler != nil {
		err = errors.Join(err, rt.sampler.Close())
		rt.sampler = nil
	}
	disposeScope(rt.baseScope)
	rt.baseScope = nil
	return err
}

func (rt *CubeRenderTarget) recordCaptureFace(
	enc RenderPassTarget,
	face gpu.CubeFace,
	clearColor core.Color,
	clearDepth float32,
	cam CameraUniform,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) error {
	if err := rt.ensureCaptureScratch(); err != nil {
		return err
	}

	// Pass 1: render the 3D scene with right-handed ProbeFaceViewProj (preserving
	// CCW triangle winding so standard FrontCCW + CullBack pipelines work
	// unmodified) into the reusable 1-face scratch color target + shared depth.
	sceneDesc := gpu.RenderPassDesc{
		Label: fmt.Sprintf("%s.capture.face%d", rt.label, face),
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.faceScratch,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clearColor,
		}},
	}
	if rt.depthTex != nil {
		sceneDesc.DepthStencil = &gpu.DepthStencilAttachment{
			Texture:      rt.depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   clearDepth,
		}
	}
	pass := enc.BeginRenderPass(sceneDesc)
	if pass == nil {
		return fmt.Errorf("%w: failed to begin capture render pass for face %d", ErrInvalidCubeRenderTarget, face)
	}
	pass.SetViewport(0, 0, float32(rt.size), float32(rt.size), 0, 1)
	drawFace(pass, face, cam)
	pass.End()

	// Pass 2: GPU-native lossless vertical flip from faceScratch into the target
	// cubemap ArrayLayer so sampled world directions match CubeFaceDirection
	// (+Y up, canonical handedness) with zero ReadTexture stalls.
	flipPass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: fmt.Sprintf("%s.commit.face%d", rt.label, face),
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.colorTex,
			MipLevel:   0,
			ArrayLayer: uint32(face),
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
		}},
	})
	if flipPass == nil {
		return fmt.Errorf("%w: failed to begin cubemap commit render pass for face %d", ErrInvalidCubeRenderTarget, face)
	}
	flipPass.SetViewport(0, 0, float32(rt.size), float32(rt.size), 0, 1)
	flipPass.SetPipeline(rt.flipPipe)
	flipPass.SetBindGroup(0, rt.flipBG)
	flipPass.Draw(3, 0)
	flipPass.End()
	return nil
}

// --- CubeCamera ---

// CubeCameraOptions configures [NewCubeCamera].
type CubeCameraOptions struct {
	// Position is the world-space capture origin.
	Position math3d.Vec3
	// Near and Far set the 90-degree cubemap face clip planes. Non-positive or
	// non-finite Near defaults to 0.05; Far <= Near or non-finite defaults to
	// Near + 100.
	Near float32
	Far  float32
	// ReversedZ selects reversed [1, 0] depth via
	// [math3d.PerspectiveReversedZO] instead of standard [0, 1] depth.
	ReversedZ bool
}

// CubeCamera manages the six 90-degree cubemap face cameras at a world position
// for capturing dynamic environment reflections into a [CubeRenderTarget].
//
// Face orientations match [ProbeFaceViewProj] (preserving right-handed CCW
// winding so standard [gpu.FrontCCW] + [gpu.CullBack] pipelines render
// unmodified), and [CubeCamera.Update] / [CubeCamera.CaptureAll] /
// [CubeCamera.UpdateNextFace] / [CubeCamera.CaptureFaces] automatically perform
// a GPU-native vertical flip into each cubemap [gpu.ColorAttachment.ArrayLayer]
// inside the caller's command encoder so the resulting [CubeRenderTarget]
// samples identically to [GPUCubemap] / [CubeFaceDirection] with zero
// [gpu.Device.ReadTexture] stalls.
//
// When capturing multiple faces inside one command encoder, supply a distinct
// camera uniform binding (for example six [CameraBuffer]s or a dynamic-offset
// camera uniform) per face so earlier face passes do not observe a later face's
// [gpu.Device.WriteBuffer] overwrite.
type CubeCamera struct {
	pos       math3d.Vec3
	near      float32
	far       float32
	reversedZ bool
	nextFace  int
}

// NewCubeCamera creates a [CubeCamera] configured by opts.
func NewCubeCamera(opts CubeCameraOptions) *CubeCamera {
	c := &CubeCamera{
		reversedZ: opts.ReversedZ,
	}
	c.SetPosition(opts.Position)
	c.SetClipPlanes(opts.Near, opts.Far)
	return c
}

// Position returns the camera's world-space capture origin.
func (c *CubeCamera) Position() math3d.Vec3 {
	if c == nil {
		return math3d.Vec3Zero()
	}
	return c.pos
}

// SetPosition updates the camera's world-space capture origin. Non-finite
// positions are ignored.
func (c *CubeCamera) SetPosition(pos math3d.Vec3) {
	if c == nil || !finite3(pos) {
		return
	}
	c.pos = pos
}

// Near returns the near clip plane distance.
func (c *CubeCamera) Near() float32 {
	if c == nil {
		return defaultCubeCameraNear
	}
	return c.near
}

// Far returns the far clip plane distance.
func (c *CubeCamera) Far() float32 {
	if c == nil {
		return defaultCubeCameraNear + defaultCubeCameraFar
	}
	return c.far
}

// SetClipPlanes updates the near and far clip planes, sanitizing non-positive
// or non-finite values to safe defaults.
func (c *CubeCamera) SetClipPlanes(near, far float32) {
	if c == nil {
		return
	}
	if !finite(near) || near <= 0 {
		near = defaultCubeCameraNear
	}
	if !finite(far) || far <= near {
		far = near + defaultCubeCameraFar
	}
	c.near = near
	c.far = far
}

// ReversedZ reports whether c builds reversed [1, 0] depth projections.
func (c *CubeCamera) ReversedZ() bool {
	return c != nil && c.reversedZ
}

// SetReversedZ toggles reversed [1, 0] depth projection.
func (c *CubeCamera) SetReversedZ(reversed bool) {
	if c == nil {
		return
	}
	c.reversedZ = reversed
}

// NextFace returns the cubemap face that [CubeCamera.UpdateNextFace] will
// capture next.
func (c *CubeCamera) NextFace() gpu.CubeFace {
	if c == nil {
		return gpu.CubeFacePosX
	}
	return gpu.CubeFace(c.nextFace % ProbeCubeFaceCount)
}

// ResetFaceCursor resets the amortized capture cursor back to
// [gpu.CubeFacePosX].
func (c *CubeCamera) ResetFaceCursor() {
	if c == nil {
		return
	}
	c.nextFace = 0
}

// FaceTargetUp returns the canonical right-handed look direction and up vector
// for face ([gpu.CubeFacePosX]..[gpu.CubeFaceNegZ]), matching
// [ProbeFaceViewProj].
func FaceTargetUp(face gpu.CubeFace) (target, up math3d.Vec3) {
	switch face {
	case gpu.CubeFacePosX:
		return math3d.Vec3{X: 1}, math3d.Vec3{Y: -1}
	case gpu.CubeFaceNegX:
		return math3d.Vec3{X: -1}, math3d.Vec3{Y: -1}
	case gpu.CubeFacePosY:
		return math3d.Vec3{Y: 1}, math3d.Vec3{Z: 1}
	case gpu.CubeFaceNegY:
		return math3d.Vec3{Y: -1}, math3d.Vec3{Z: -1}
	case gpu.CubeFacePosZ:
		return math3d.Vec3{Z: 1}, math3d.Vec3{Y: -1}
	case gpu.CubeFaceNegZ:
		return math3d.Vec3{Z: -1}, math3d.Vec3{Y: -1}
	default:
		return math3d.Vec3{X: 1}, math3d.Vec3{Y: -1}
	}
}

// FaceViewProj returns the 90-degree square view and projection matrices for
// face from c's current position, using [math3d.PerspectiveReversedZO] when
// ReversedZ is true and [math3d.Perspective] otherwise.
func (c *CubeCamera) FaceViewProj(face gpu.CubeFace) (view, proj math3d.Mat4) {
	pos := c.Position()
	near, far := c.Near(), c.Far()
	target, up := FaceTargetUp(face)
	view = math3d.LookAt(pos, pos.Add(target), up)
	if c.ReversedZ() {
		proj = math3d.PerspectiveReversedZO(math.Pi/2, 1, near, far)
	} else {
		proj = math3d.Perspective(math.Pi/2, 1, near, far)
	}
	return view, proj
}

// FaceCamera returns the [CameraUniform] for rendering face from c's current
// position.
func (c *CubeCamera) FaceCamera(face gpu.CubeFace) CameraUniform {
	view, proj := c.FaceViewProj(face)
	pos := c.Position()
	return CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      pos.Vec4(1),
	}
}

// FaceSceneCamera builds a [*scene3d.Camera] configured for face from c's
// current position, clip planes, and ReversedZ mode, matching
// [CubeCamera.FaceViewProj].
func (c *CubeCamera) FaceSceneCamera(face gpu.CubeFace) *scene3d.Camera {
	pos := c.Position()
	target, up := FaceTargetUp(face)
	cam := scene3d.NewPerspectiveCamera(pos, math.Pi/2, 1, c.Near(), c.Far())
	cam.Projection.ReversedZ = c.ReversedZ()
	cam.LookAt(pos.Add(target), up)
	return cam
}

// Update captures all 6 cubemap faces into rt inside enc with zero
// [gpu.Device.ReadTexture] or [gpu.Device.Submit] calls. It is an alias for
// [CubeCamera.CaptureAll].
func (c *CubeCamera) Update(
	enc RenderPassTarget,
	rt *CubeRenderTarget,
	clearColor color.RGBA,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) error {
	return c.CaptureAll(enc, rt, clearColor, drawFace)
}

// CaptureAll captures all 6 cubemap faces ([gpu.CubeFacePosX]..[gpu.CubeFaceNegZ])
// into rt inside enc in canonical order with zero [gpu.Device.ReadTexture] or
// [gpu.Device.Submit] calls.
func (c *CubeCamera) CaptureAll(
	enc RenderPassTarget,
	rt *CubeRenderTarget,
	clearColor color.RGBA,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) error {
	if c == nil {
		return fmt.Errorf("%w: nil cube camera", ErrInvalidCubeRenderTarget)
	}
	c.nextFace = 0
	_, err := c.CaptureFaces(enc, rt, ProbeCubeFaceCount, clearColor, drawFace)
	return err
}

// UpdateNextFace captures a single cubemap face (starting at [CubeCamera.NextFace]
// and advancing modulo 6) into rt inside enc for 1-face-per-frame amortization.
func (c *CubeCamera) UpdateNextFace(
	enc RenderPassTarget,
	rt *CubeRenderTarget,
	clearColor color.RGBA,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) (gpu.CubeFace, error) {
	if c == nil {
		return gpu.CubeFacePosX, fmt.Errorf("%w: nil cube camera", ErrInvalidCubeRenderTarget)
	}
	face := c.NextFace()
	_, err := c.CaptureFaces(enc, rt, 1, clearColor, drawFace)
	return face, err
}

// CaptureFaces captures up to count cubemap faces (clamped to [0, 6]) starting
// from [CubeCamera.NextFace] into rt inside enc, advancing the face cursor
// modulo 6 for each captured face. It never calls [gpu.Device.Submit] or
// [gpu.Device.ReadTexture].
func (c *CubeCamera) CaptureFaces(
	enc RenderPassTarget,
	rt *CubeRenderTarget,
	count int,
	clearColor color.RGBA,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) (int, error) {
	return c.CaptureFacesCore(enc, rt, count, coreColorFromRGBA(clearColor), drawFace)
}

// CaptureFacesCore is [CubeCamera.CaptureFaces] taking a [core.Color] clear
// value directly.
func (c *CubeCamera) CaptureFacesCore(
	enc RenderPassTarget,
	rt *CubeRenderTarget,
	count int,
	clearColor core.Color,
	drawFace func(pass *gpu.RenderPass, face gpu.CubeFace, cam CameraUniform),
) (int, error) {
	if c == nil {
		return 0, fmt.Errorf("%w: nil cube camera", ErrInvalidCubeRenderTarget)
	}
	if isNilPassTarget(enc) {
		return 0, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil render pass target"}
	}
	if !rt.Valid() {
		return 0, fmt.Errorf("%w: cube render target is nil or invalid", ErrInvalidCubeRenderTarget)
	}
	if drawFace == nil {
		return 0, fmt.Errorf("%w: nil drawFace callback", ErrInvalidCubeRenderTarget)
	}
	if count <= 0 {
		return 0, nil
	}
	if count > ProbeCubeFaceCount {
		count = ProbeCubeFaceCount
	}
	clearDepth := float32(1)
	if c.reversedZ || rt.ReversedZ() {
		clearDepth = 0
	}
	captured := 0
	for range count {
		face := gpu.CubeFace(c.nextFace % ProbeCubeFaceCount)
		cam := c.FaceCamera(face)
		if err := rt.recordCaptureFace(enc, face, clearColor, clearDepth, cam, drawFace); err != nil {
			return captured, err
		}
		c.nextFace = (c.nextFace + 1) % ProbeCubeFaceCount
		captured++
	}
	return captured, nil
}

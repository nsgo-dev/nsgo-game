package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Scope helpers adhering to NSGo's core.Scope owner-capture rule: child scopes,
// GPU resources, cleanups, and resource tracking always execute inside the owning scope.
func postChildScope(parent *core.Scope) *core.Scope {
	if parent == nil {
		return nil
	}
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func postRunInScope(s *core.Scope, fn func()) {
	if s != nil {
		s.Run(fn)
		return
	}
	fn()
}

// ============================================================================
// PostPass Interface, Input Masks, and Context
// ============================================================================

// PostInputMask declares optional frame buffers read by a [PostPass] from [PostContext].
// [PostComposer] inspects the union of masks across enabled passes so optional resources
// such as previous-frame history are allocated and populated only when requested.
type PostInputMask uint32

const (
	// PostInputNone indicates the pass only reads PostContext.SrcColor.
	PostInputNone PostInputMask = 0
	// PostInputDepth indicates the pass samples PostContext.Depth (texture_depth_2d).
	PostInputDepth PostInputMask = 1 << iota
	// PostInputNormals indicates the pass samples PostContext.Normals (view normal / roughness or G-buffer).
	PostInputNormals
	// PostInputVelocity indicates the pass samples PostContext.Velocity (screen-space motion vectors).
	PostInputVelocity
	// PostInputPrevColor indicates the pass samples PostContext.PrevColor (previous-frame color history).
	// PrevColor captures the composer's final post-processed frame output (in HDRFormat when the final
	// pass outputs HDR, or LDRFormat when the final pass outputs display-referred LDR; cleared to
	// transparent black on frame 0).
	PostInputPrevColor
)

// PostColorSpace indicates the color space a [PostPass] outputs so [PostComposer]
// selects HDR (FormatRGBA16Float) or LDR (FormatRGBA8Unorm) intermediate targets.
type PostColorSpace uint8

const (
	// PostColorSpaceInherit preserves the incoming space (HDR before tone mapping, LDR after).
	PostColorSpaceInherit PostColorSpace = iota
	// PostColorSpaceHDR indicates the pass outputs linear HDR color.
	PostColorSpaceHDR
	// PostColorSpaceLDR indicates the pass outputs display-referred LDR color (e.g. ToneMapPass).
	PostColorSpaceLDR
)

// PostCameraUniforms holds camera matrices, clip planes, and frame timing exposed to
// post-processing passes (including custom WGSL [ShaderPass] shaders).
type PostCameraUniforms struct {
	View           math3d.Mat4
	Proj           math3d.Mat4
	InvProj        math3d.Mat4
	UnjitteredProj math3d.Mat4
	JitterNDC      math3d.Vec2
	Near           float32
	Far            float32
	ReversedZ      bool
	Ortho          bool
	Time           float32
	DeltaTime      float32
	FrameIndex     uint32
}

// PostCameraUniformsFromCamera extracts view, projection, inverse projection, unjittered
// projection, region-scaled NDC jitter offset, and clip planes from cam.
func PostCameraUniformsFromCamera(cam *scene3d.Camera) PostCameraUniforms {
	if cam == nil {
		return PostCameraUniforms{
			View:           math3d.Mat4Identity(),
			Proj:           math3d.Mat4Identity(),
			InvProj:        math3d.Mat4Identity(),
			UnjitteredProj: math3d.Mat4Identity(),
			Near:           0.1,
			Far:            1000,
		}
	}
	view := cam.ViewMatrix()
	proj := cam.ProjMatrix()
	invProj, ok := proj.Inverse()
	if !ok {
		invProj = math3d.Mat4Identity()
	}
	unjitProj, jitterNDC := unjitteredCameraProjection(cam)
	nearZ, farZ, ortho, revZ := postClipPlanes(unjitProj)
	return PostCameraUniforms{
		View:           view,
		Proj:           proj,
		InvProj:        invProj,
		UnjitteredProj: unjitProj,
		JitterNDC:      jitterNDC,
		Near:           nearZ,
		Far:            farZ,
		ReversedZ:      revZ,
		Ortho:          ortho,
	}
}

// PostContext carries per-frame inputs, render targets, camera metadata, and
// instrumentation passed to [PostPass.Execute] by [PostComposer].
type PostContext struct {
	// Device is the active GPU device.
	Device *gpu.Device
	// SrcColor is the current ping-pong input color texture for this stage.
	SrcColor *gpu.Texture
	// DstColor is the destination color texture for this stage (nil writes to the swapchain).
	DstColor *gpu.Texture
	// SceneColor is the original HDR scene color texture submitted to PostComposer.
	SceneColor *gpu.Texture
	// Depth is the optional single-sampled scene depth texture (texture_depth_2d).
	Depth *gpu.Texture
	// Normals is the optional view-space normal (+ roughness/class in alpha) texture.
	Normals *gpu.Texture
	// Velocity is the optional screen-space motion vector texture.
	Velocity *gpu.Texture
	// PrevColor is the optional previous-frame color history texture (non-nil when an enabled pass requests PostInputPrevColor).
	// It stores the previous frame's final composer output (in HDRFormat if the final pass outputs HDR,
	// or LDRFormat if the final pass outputs display-referred LDR; transparent black on frame 0).
	PrevColor *gpu.Texture
	// AnimeDepth optionally overrides Depth for AnimePostPass (for example a 1x G-buffer depth alongside MSAA scene color).
	AnimeDepth *gpu.Texture
	// Camera carries optional camera matrices, clip planes, and frame timing.
	Camera PostCameraUniforms
	// Width and Height are the active render target dimensions in physical pixels.
	Width  uint32
	Height uint32
	// OutputFormat is the pixel format of DstColor (or the swapchain when DstColor is nil).
	OutputFormat gpu.TextureFormat
	// LinearOutput reports whether the final target expects linear RGB rather than display-encoded sRGB.
	LinearOutput bool
	// DeltaTime is the elapsed frame time in seconds.
	DeltaTime float32
	// FrameIndex is the monotonic frame counter.
	FrameIndex uint32
	// Timer is the optional GPU pass timer attached to the composer.
	Timer *GPUTimer
	// Capture is the optional frame capture attached to the composer.
	Capture *FrameCapture

	// intermediate reports that DstColor is a composer ping-pong or history target rather than the frame's destination.
	intermediate bool
}

// PostPass is one composable stage executed by [PostComposer].
type PostPass interface {
	// Name returns a stable identifier used for debug groups, GPU timing, and frame capture.
	Name() string
	// Enabled reports whether the pass executes when scheduled in a [PostComposer].
	Enabled() bool
	// SetEnabled toggles whether the pass executes without removing it from the composer.
	SetEnabled(enabled bool)
	// RequiredInputs declares optional textures read from [PostContext].
	RequiredInputs() PostInputMask
	// Resize updates resolution-dependent GPU resources to w x h.
	Resize(dev *gpu.Device, w, h uint32) error
	// Execute records GPU passes onto rec reading ctx.SrcColor and writing ctx.DstColor (or swapchain when nil).
	Execute(rec RenderPassRecorder, ctx *PostContext) error
	// Close releases GPU resources owned by the pass.
	Close() error
}

// Optional companion interfaces checked by [PostComposer].
type postFrameBeginPass interface {
	BeginFrame()
}

type postSpacePass interface {
	OutputColorSpace() PostColorSpace
}

type postReadOnlyPass interface {
	ReadsOnly() bool
}

type postCameraPass interface {
	ApplyCamera(cam *scene3d.Camera) error
}

type postFormatCapablePass interface {
	supportsOutputFormat(format gpu.TextureFormat) (supported bool, fallbackFormat gpu.TextureFormat)
}

// ============================================================================
// Custom WGSL ShaderPass
// ============================================================================

const (
	// PostFrameUniformSize is the byte size of the built-in PostFrameUniforms block
	// bound at @group(0) @binding(0) in [ShaderPass] (3*mat4 + 3*vec4 = 240 bytes).
	PostFrameUniformSize = 240

	shaderPassDefaultRingCap = 16
	shaderPassMaxCachedBG0   = 8
	shaderPassMaxUnframedRet = 32
)

// PostShaderHeaderWGSL is the built-in fullscreen vertex stage and Group 0 binding prelude
// prepended by [ShaderPass] when using [ShaderPassDesc.FragmentBody], and exported so authors
// writing full [ShaderPassDesc.Source] modules can share the exact same Group 0 layout.
//
// Group 0 bindings:
//   - @binding(0): var<uniform> post_frame: PostFrameUniforms (dynamic offset)
//   - @binding(1): var src_color: texture_2d<f32>
//   - @binding(2): var src_sampler: sampler (linear clamp-to-edge)
//   - @binding(3): var depth_tex: texture_depth_2d
//   - @binding(4): var depth_sampler: sampler (nearest clamp-to-edge)
//   - @binding(5): var normal_tex: texture_2d<f32>
//   - @binding(6): var velocity_tex: texture_2d<f32>
//   - @binding(7): var prev_color: texture_2d<f32>
const PostShaderHeaderWGSL = `struct PostFrameUniforms {
	view: mat4x4<f32>,
	proj: mat4x4<f32>,
	inv_proj: mat4x4<f32>,
	screen: vec4<f32>, // x=width, y=height, z=1/width, w=1/height
	camera: vec4<f32>, // x=near, y=far, z=reversed_z (0 or 1), w=ortho (0 or 1)
	timing: vec4<f32>, // x=time, y=delta_time, z=frame_index, w=linear_output (0 or 1)
}

@group(0) @binding(0) var<uniform> post_frame: PostFrameUniforms;
@group(0) @binding(1) var src_color: texture_2d<f32>;
@group(0) @binding(2) var src_sampler: sampler;
@group(0) @binding(3) var depth_tex: texture_depth_2d;
@group(0) @binding(4) var depth_sampler: sampler;
@group(0) @binding(5) var normal_tex: texture_2d<f32>;
@group(0) @binding(6) var velocity_tex: texture_2d<f32>;
@group(0) @binding(7) var prev_color: texture_2d<f32>;

struct PostVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_post(@builtin(vertex_index) vid: u32) -> PostVertexOut {
	var out: PostVertexOut;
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
`

// ShaderPassTextureBinding describes one optional extra 2D texture (and its sampler)
// exposed to a custom WGSL [ShaderPass] in bind group 1.
type ShaderPassTextureBinding struct {
	// Name is the WGSL identifier emitted in template mode (for example "noise_tex");
	// its paired sampler is emitted as Name + "_sampler". Required when using FragmentBody.
	Name string
	// Texture is the initial texture bound to this slot (may be nil to bind a 1x1 fallback until SetTexture is called).
	Texture *gpu.Texture
	// Sampler optionally overrides the pass's built-in clamp-to-edge sampler.
	Sampler *gpu.Sampler
	// Nearest selects nearest-neighbor filtering when Sampler is nil.
	Nearest bool
}

// ShaderPassDesc configures [NewShaderPass].
type ShaderPassDesc struct {
	// Name identifies this pass in GPU debug groups, GPUTimer, FrameCapture, and PostComposer.FindPass.
	Name string
	// FragmentBody is the body of `fn fs_post(in: PostVertexOut) -> @location(0) vec4<f32> { ... }`
	// wrapped automatically with [PostShaderHeaderWGSL] and Group 1 user uniform/texture bindings.
	// Set either FragmentBody or Source, not both.
	FragmentBody string
	// HelperWGSL optionally inserts helper WGSL functions/constants before fs_post in FragmentBody mode.
	HelperWGSL string
	// Source is a complete WGSL module (vertex + fragment). Must bind Group 0 compatible with [PostShaderHeaderWGSL]
	// and Group 1 matching UniformSize and ExtraTextures (when either is non-zero).
	Source string
	// VertexEntry overrides the vertex entry point when Source is set (defaults to "vs_post").
	VertexEntry string
	// FragmentEntry overrides the fragment entry point when Source is set (defaults to "fs_post").
	FragmentEntry string
	// UniformStruct optionally declares the WGSL struct for user params at `@group(1) @binding(0) var<uniform> params: <UniformTypeName>;`
	// in FragmentBody mode (for example `struct Params { tint: vec4<f32>, strength: f32, _p0: f32, _p1: f32, _p2: f32, }`).
	// When empty and UniformSize > 0, a default `struct Params { data: array<vec4<f32>, N>, }` is emitted.
	UniformStruct string
	// UniformTypeName sets the WGSL type name of `params` in FragmentBody mode (defaults to "Params").
	UniformTypeName string
	// UniformSize is the byte size of the user uniform block at @group(1) @binding(0) (0 disables user uniforms;
	// must be a multiple of 16 bytes when > 0 and within device MaxUniformBufferSize).
	UniformSize uint32
	// InitialUniforms optionally initializes the user uniform block (len must equal UniformSize).
	InitialUniforms []byte
	// ExtraTextures declares optional extra sampled textures bound in Group 1 after the user uniform binding.
	ExtraTextures []ShaderPassTextureBinding
	// RequiredInputs declares optional PostContext textures (depth, normals, velocity, prev_color) this shader reads.
	RequiredInputs PostInputMask
	// OutputSpace optionally declares that this pass transitions to HDR or LDR color space (default PostColorSpaceInherit).
	OutputSpace PostColorSpace
	// TargetFormat optionally pre-warms a pipeline for this target format.
	TargetFormat gpu.TextureFormat
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
}

type shaderPassPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type shaderPassBG0Key struct {
	src      *gpu.Texture
	srcEpoch uint32
	depth    *gpu.Texture
	depEpoch uint32
	normals  *gpu.Texture
	nrmEpoch uint32
	vel      *gpu.Texture
	velEpoch uint32
	prev     *gpu.Texture
	prvEpoch uint32
	frameBuf *gpu.Buffer
}

type shaderPassBG0Entry struct {
	key   shaderPassBG0Key
	group *gpu.BindGroup
	scope *core.Scope
}

type shaderPassRetired struct {
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
	bytes uint64
}

type shaderPassRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	trackID uint64
	align   uint64
	size    uint64
	cap     int
	cursor  int
}

// ShaderPass executes a user-authored WGSL fullscreen fragment shader inside [PostComposer]
// (or standalone via [ShaderPass.Apply]). It supports built-in frame/camera uniforms, scene
// color, depth, normals, velocity, previous-frame color history, typed/byte user uniforms
// backed by dynamic-offset ring buffers, and optional extra user textures with zero
// steady-state heap allocations.
type ShaderPass struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	name         string
	passLabel    string
	frameUniLbl  string
	userUniLbl   string
	retained     bool
	enabled      bool
	reqInputs    PostInputMask
	outputSpace  PostColorSpace
	vertexEntry  string
	fragEntry    string
	wgslSource   string
	shaderMod    *gpu.ShaderModule
	hasGroup1    bool
	userUniSize  uint32
	userUniBytes []byte
	userScratch  []byte

	linearSamp        *gpu.Sampler
	nearestSamp       *gpu.Sampler
	fallbackTex       *gpu.Texture
	fallbackDep       *gpu.Texture
	fallbackRT        *gpu.RenderTarget
	fallbackDepInited bool
	fallbackDepEpoch  uint32
	fallbackClearLbl  string
	fallbackColorAtt  [1]gpu.ColorAttachment
	fallbackDepthAtt  gpu.DepthStencilAttachment

	layout0 *gpu.BindGroupLayout
	layout1 *gpu.BindGroupLayout
	pipes   []shaderPassPipeEntry

	frameRing    shaderPassRing
	userRing     shaderPassRing
	frameStarted bool

	bg0Cache []shaderPassBG0Entry

	extraTextures []*gpu.Texture
	extraSamplers []*gpu.Sampler
	extraNearest  []bool
	extraBound    []*gpu.Texture
	extraEpochs   []uint32
	bg1           *gpu.BindGroup
	bg1Scope      *core.Scope
	bg1Dirty      bool

	retired        []shaderPassRetired
	retiredBytes   uint64
	retiredTrackID uint64
	trackedBase    trackedResourceSet

	frameScratch    [PostFrameUniformSize]byte
	frameSlot0      [PostFrameUniformSize]byte
	frameSlot0Dev   *gpu.Device
	frameSlot0Buf   *gpu.Buffer
	frameSlot0Epoch uint32
	frameSlot0Valid bool
	userSlot0       []byte
	userSlot0Dev    *gpu.Device
	userSlot0Buf    *gpu.Buffer
	userSlot0Epoch  uint32
	userSlot0Valid  bool
	dynOff0         [1]uint32
	dynOff1         [1]uint32
	colorAtt        [1]gpu.ColorAttachment
	closed          bool
}

// NewShaderPass compiles the WGSL fullscreen shader described by desc and allocates
// its scope-owned GPU resources on dev.
func NewShaderPass(cx *core.Scope, dev *gpu.Device, desc ShaderPassDesc) (*ShaderPass, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if desc.FragmentBody != "" && desc.Source != "" {
		return nil, fmt.Errorf("%w: ShaderPassDesc must set either FragmentBody or Source, not both", ErrInvalidPostProcess)
	}
	if desc.FragmentBody == "" && desc.Source == "" {
		return nil, fmt.Errorf("%w: ShaderPassDesc requires FragmentBody or Source", ErrInvalidPostProcess)
	}
	if desc.UniformSize > 0 {
		if desc.UniformSize%16 != 0 {
			return nil, fmt.Errorf("%w: ShaderPass UniformSize %d must be a multiple of 16 bytes", ErrInvalidPostProcess, desc.UniformSize)
		}
		maxUni := dev.Limits().MaxUniformBufferSize
		if maxUni > 0 && uint64(desc.UniformSize) > maxUni {
			return nil, fmt.Errorf("%w: ShaderPass UniformSize %d exceeds device MaxUniformBufferSize %d", ErrInvalidPostProcess, desc.UniformSize, maxUni)
		}
	}
	if len(desc.InitialUniforms) > 0 && len(desc.InitialUniforms) != int(desc.UniformSize) {
		return nil, fmt.Errorf("%w: ShaderPass InitialUniforms length %d does not match UniformSize %d", ErrInvalidPostProcess, len(desc.InitialUniforms), desc.UniformSize)
	}
	name := desc.Name
	if name == "" {
		name = "shader"
	}
	for i, et := range desc.ExtraTextures {
		if desc.FragmentBody != "" && strings.TrimSpace(et.Name) == "" {
			return nil, fmt.Errorf("%w: ShaderPass ExtraTextures[%d] requires a non-empty WGSL Name in FragmentBody mode", ErrInvalidPostProcess, i)
		}
		if err := postValidateExtraTexture(name, i, et.Texture); err != nil {
			return nil, err
		}
	}

	var (
		wgslSource  string
		vertexEntry string
		fragEntry   string
	)
	if desc.Source != "" {
		wgslSource = desc.Source
		vertexEntry = desc.VertexEntry
		if vertexEntry == "" {
			vertexEntry = "vs_post"
		}
		fragEntry = desc.FragmentEntry
		if fragEntry == "" {
			fragEntry = "fs_post"
		}
	} else {
		wgslSource = buildShaderPassWGSL(desc)
		vertexEntry = "vs_post"
		fragEntry = "fs_post"
	}

	mod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label:  "render3d.post." + name,
		Source: wgslSource,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: compile ShaderPass %q WGSL: %v", ErrInvalidPostProcess, name, err)
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	frameAlign := ((PostFrameUniformSize + minAlign - 1) / minAlign) * minAlign

	label := "render3d.post." + name
	baseScope := postChildScope(cx)
	p := &ShaderPass{
		cx:               cx,
		baseScope:        baseScope,
		dev:              dev,
		name:             name,
		passLabel:        label,
		frameUniLbl:      label + ".frame_uni",
		userUniLbl:       label + ".params",
		fallbackClearLbl: label + ".fallback_depth_init",
		retained:         desc.Retained,
		enabled:          true,
		reqInputs:        desc.RequiredInputs,
		outputSpace:      desc.OutputSpace,
		vertexEntry:      vertexEntry,
		fragEntry:        fragEntry,
		wgslSource:       wgslSource,
		shaderMod:        mod,
		hasGroup1:        desc.UniformSize > 0 || len(desc.ExtraTextures) > 0,
		userUniSize:      desc.UniformSize,
		bg1Dirty:         true,
	}
	if desc.UniformSize > 0 {
		p.userUniBytes = make([]byte, desc.UniformSize)
		p.userScratch = make([]byte, desc.UniformSize)
		p.userSlot0 = make([]byte, desc.UniformSize)
		copy(p.userUniBytes, desc.InitialUniforms)
	}
	if len(desc.ExtraTextures) > 0 {
		p.extraTextures = make([]*gpu.Texture, len(desc.ExtraTextures))
		p.extraSamplers = make([]*gpu.Sampler, len(desc.ExtraTextures))
		p.extraNearest = make([]bool, len(desc.ExtraTextures))
		p.extraBound = make([]*gpu.Texture, len(desc.ExtraTextures))
		p.extraEpochs = make([]uint32, len(desc.ExtraTextures))
		for i, et := range desc.ExtraTextures {
			p.extraTextures[i] = et.Texture
			p.extraSamplers[i] = et.Sampler
			p.extraNearest[i] = et.Nearest
		}
	}

	postRunInScope(baseScope, func() {
		p.linearSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     label + ".linear",
			MinFilter: gpu.FilterLinear,
			MagFilter: gpu.FilterLinear,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  desc.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	postRunInScope(baseScope, func() {
		p.nearestSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     label + ".nearest",
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  desc.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	// 1x1 fallback color texture (transparent black) and 1x1 fallback depth texture (1.0).
	postRunInScope(baseScope, func() {
		p.fallbackTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".fallback_color",
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  desc.Retained,
		})
		if err == nil {
			p.trackedBase.add(baseScope, GPUResource{
				Label:  label + ".fallback_color",
				Kind:   GPUResourceTexture,
				Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
				Format: gpu.FormatRGBA8Unorm.String(),
				Owner:  "post_shader",
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	zeroPixel := [4]byte{0, 0, 0, 0}
	dev.WriteTextureMip(p.fallbackTex, 0, 0, zeroPixel[:], 4)

	postRunInScope(baseScope, func() {
		p.fallbackRT, err = dev.CreateRenderTarget(baseScope, gpu.RenderTargetDesc{
			Label:       label + ".fallback_depth",
			Width:       1,
			Height:      1,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			Retained:    desc.Retained,
		})
		if err == nil {
			p.trackedBase.addRenderTarget(baseScope, label+".fallback_depth", "post_shader", 1, 1, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, 1)
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	p.fallbackDep = p.fallbackRT.Depth

	// Group 0 layout: built-in post frame uniform + standard post textures.
	postRunInScope(baseScope, func() {
		p.layout0, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout0",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			},
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev, &p.frameRing, label+".frame_uni", PostFrameUniformSize, frameAlign); err != nil {
		_ = p.Close()
		return nil, err
	}

	if p.hasGroup1 {
		entries := make([]gpu.BindGroupLayoutEntry, 0, 1+len(desc.ExtraTextures)*2)
		nextBinding := uint32(0)
		if desc.UniformSize > 0 {
			entries = append(entries, gpu.BindGroupLayoutEntry{
				Binding:          nextBinding,
				Visibility:       gpu.StageVertex | gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			})
			nextBinding++
			userAlign := ((uint64(desc.UniformSize) + minAlign - 1) / minAlign) * minAlign
			if err := p.initRing(dev, &p.userRing, label+".params", uint64(desc.UniformSize), userAlign); err != nil {
				_ = p.Close()
				return nil, err
			}
		}
		for range desc.ExtraTextures {
			entries = append(entries,
				gpu.BindGroupLayoutEntry{Binding: nextBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: nextBinding + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			)
			nextBinding += 2
		}
		postRunInScope(baseScope, func() {
			p.layout1, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
				Label:   label + ".layout1",
				Entries: entries,
			})
		})
		if err != nil {
			_ = p.Close()
			return nil, err
		}
	}

	if desc.TargetFormat != gpu.FormatUndefined {
		if _, err := p.pipelineForFormat(dev, desc.TargetFormat); err != nil {
			_ = p.Close()
			return nil, err
		}
	}

	if baseScope != nil {
		postRunInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func buildShaderPassWGSL(desc ShaderPassDesc) string {
	var b strings.Builder
	b.WriteString(PostShaderHeaderWGSL)
	nextBinding := 0
	if desc.UniformSize > 0 {
		typeName := desc.UniformTypeName
		if typeName == "" {
			typeName = "Params"
		}
		if desc.UniformStruct != "" {
			b.WriteString("\n")
			b.WriteString(desc.UniformStruct)
			b.WriteString("\n")
		} else {
			vecCount := (desc.UniformSize + 15) / 16
			fmt.Fprintf(&b, "\nstruct %s {\n\tdata: array<vec4<f32>, %d>,\n}\n", typeName, vecCount)
		}
		fmt.Fprintf(&b, "@group(1) @binding(%d) var<uniform> params: %s;\n", nextBinding, typeName)
		nextBinding++
	}
	for _, et := range desc.ExtraTextures {
		fmt.Fprintf(&b, "@group(1) @binding(%d) var %s: texture_2d<f32>;\n", nextBinding, et.Name)
		fmt.Fprintf(&b, "@group(1) @binding(%d) var %s_sampler: sampler;\n", nextBinding+1, et.Name)
		nextBinding += 2
	}
	if desc.HelperWGSL != "" {
		b.WriteString("\n")
		b.WriteString(desc.HelperWGSL)
		b.WriteString("\n")
	}
	b.WriteString("\n@fragment\nfn fs_post(in: PostVertexOut) -> @location(0) vec4<f32> {\n")
	b.WriteString(desc.FragmentBody)
	b.WriteString("\n}\n")
	return b.String()
}

func (p *ShaderPass) initRing(dev *gpu.Device, r *shaderPassRing, label string, elemSize, align uint64) error {
	r.align = align
	r.size = elemSize
	r.cap = shaderPassDefaultRingCap
	r.cursor = 0
	r.scope = postChildScope(p.baseScope)
	total := uint64(r.cap) * align
	var err error
	postRunInScope(r.scope, func() {
		r.buf, err = dev.CreateBuffer(r.scope, gpu.BufferDesc{
			Label:    label,
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(r.scope)
		r.scope = nil
		return err
	}
	postRunInScope(p.baseScope, func() {
		r.trackID = trackGPUResource(p.baseScope, GPUResource{
			Label: label,
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: "post_shader",
		})
	})
	return nil
}

func (p *ShaderPass) allocRingSlot(dev *gpu.Device, r *shaderPassRing, label string, isGroup1 bool) (uint32, error) {
	if r.cursor >= r.cap {
		if !p.frameStarted && r.cap >= 256 {
			r.cursor = 0
		} else {
			if err := p.growRing(dev, r, label, isGroup1); err != nil {
				return 0, err
			}
		}
	}
	off := uint32(uint64(r.cursor) * r.align)
	r.cursor++
	return off, nil
}

func (p *ShaderPass) growRing(dev *gpu.Device, r *shaderPassRing, label string, isGroup1 bool) error {
	newCap := r.cap * 2
	if newCap < shaderPassDefaultRingCap {
		newCap = shaderPassDefaultRingCap
	}
	newBytes := uint64(newCap) * r.align
	nextScope := postChildScope(p.baseScope)
	var (
		nextBuf *gpu.Buffer
		err     error
	)
	postRunInScope(nextScope, func() {
		nextBuf, err = dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    label,
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	oldBytes := uint64(r.cap) * r.align
	p.retire(shaderPassRetired{buf: r.buf, scope: r.scope, bytes: oldBytes})
	if isGroup1 {
		if p.bg1 != nil {
			p.retire(shaderPassRetired{group: p.bg1, scope: p.bg1Scope})
			p.bg1 = nil
			p.bg1Scope = nil
		}
		p.bg1Dirty = true
	} else {
		for i := range p.bg0Cache {
			p.retire(shaderPassRetired{group: p.bg0Cache[i].group, scope: p.bg0Cache[i].scope})
			p.bg0Cache[i] = shaderPassBG0Entry{}
		}
		p.bg0Cache = p.bg0Cache[:0]
	}
	r.scope = nextScope
	r.buf = nextBuf
	r.cap = newCap
	r.cursor = 0
	updateGPUResource(r.trackID, GPUResource{
		Label: label,
		Kind:  GPUResourceBuffer,
		Bytes: newBytes,
		Owner: "post_shader",
	})
	return nil
}

// Name implements [PostPass].
func (p *ShaderPass) Name() string {
	if p == nil {
		return "shader"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *ShaderPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *ShaderPass) SetEnabled(enabled bool) {
	if p == nil {
		return
	}
	p.enabled = enabled
}

// RequiredInputs implements [PostPass].
func (p *ShaderPass) RequiredInputs() PostInputMask {
	if p == nil {
		return PostInputNone
	}
	return p.reqInputs
}

// OutputColorSpace reports the configured output color space of p.
func (p *ShaderPass) OutputColorSpace() PostColorSpace {
	if p == nil {
		return PostColorSpaceInherit
	}
	return p.outputSpace
}

// WGSL returns the compiled WGSL shader source (including generated wrapper code in FragmentBody mode).
func (p *ShaderPass) WGSL() string {
	if p == nil {
		return ""
	}
	return p.wgslSource
}

// Resize implements [PostPass]. Custom fullscreen shaders read resolution via PostFrameUniforms.screen.
func (p *ShaderPass) Resize(_ *gpu.Device, w, h uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	return postValidateSize(w, h)
}

// Valid reports whether p's core GPU resources are open and live.
func (p *ShaderPass) Valid() bool {
	if p == nil || p.closed || !p.layout0.Valid() || !p.frameRing.buf.Valid() || !p.linearSamp.Valid() || !p.nearestSamp.Valid() {
		return false
	}
	if p.userUniSize > 0 && !p.userRing.buf.Valid() {
		return false
	}
	if p.hasGroup1 && !p.layout1.Valid() {
		return false
	}
	return true
}

// BeginFrame resets dynamic uniform ring cursors and releases any buffers or bind groups
// retired during earlier frames.
func (p *ShaderPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.frameRing.cursor = 0
	p.userRing.cursor = 0
	_ = p.drainRetired()
}

// SetUniforms copies raw little-endian uniform bytes into the pass's staging buffer with
// zero heap allocations. len(data) must equal UniformSize.
func (p *ShaderPass) SetUniforms(data []byte) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if p.userUniSize == 0 {
		return fmt.Errorf("%w: shader pass %q has no user uniform block", ErrInvalidPostProcess, p.name)
	}
	if len(data) != int(p.userUniSize) {
		return fmt.Errorf("%w: shader pass %q uniform size mismatch: got %d, want %d", ErrInvalidPostProcess, p.name, len(data), p.userUniSize)
	}
	copy(p.userUniBytes, data)
	return nil
}

// SetUniformFloat4 writes a vec4<f32> into slot (16-byte aligned index) of the user uniform block with zero allocations.
func (p *ShaderPass) SetUniformFloat4(slot int, x, y, z, w float32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if slot < 0 || slot >= len(p.userUniBytes)/16 {
		return fmt.Errorf("%w: shader pass %q uniform float4 slot %d out of range", ErrInvalidPostProcess, p.name, slot)
	}
	off := slot * 16
	postPutFloat32(p.userUniBytes, off+0, x)
	postPutFloat32(p.userUniBytes, off+4, y)
	postPutFloat32(p.userUniBytes, off+8, z)
	postPutFloat32(p.userUniBytes, off+12, w)
	return nil
}

// WriteUniforms invokes fn with the pass's internal uniform staging slice so callers can
// pack custom structs directly with zero allocations.
func (p *ShaderPass) WriteUniforms(fn func(dst []byte)) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if p.userUniSize == 0 {
		return fmt.Errorf("%w: shader pass %q has no user uniform block", ErrInvalidPostProcess, p.name)
	}
	if fn != nil {
		fn(p.userUniBytes)
	}
	return nil
}

// SetShaderPassParams encodes a fixed-size Go struct or array v in little-endian layout
// atomically into p's user uniform staging buffer (leaving prior values untouched on error).
func SetShaderPassParams[T any](p *ShaderPass, v T) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if p.userUniSize == 0 {
		return fmt.Errorf("%w: shader pass %q has no user uniform block", ErrInvalidPostProcess, p.name)
	}
	sz := binary.Size(v)
	if sz < 0 {
		return fmt.Errorf("%w: encode ShaderPass %q params: non-fixed-size value %T", ErrInvalidPostProcess, p.name, v)
	}
	if uint32(sz) != p.userUniSize {
		return fmt.Errorf("%w: encoded params size %d does not match UniformSize %d", ErrInvalidPostProcess, sz, p.userUniSize)
	}
	n, err := binary.Encode(p.userScratch, binary.LittleEndian, v)
	if err != nil {
		return fmt.Errorf("%w: encode ShaderPass %q params: %v", ErrInvalidPostProcess, p.name, err)
	}
	if uint32(n) != p.userUniSize {
		return fmt.Errorf("%w: encoded params size %d does not match UniformSize %d", ErrInvalidPostProcess, n, p.userUniSize)
	}
	copy(p.userUniBytes, p.userScratch)
	return nil
}

func postTextureSampleableDepth(t *gpu.Texture) bool {
	if t == nil || !t.Valid() {
		return false
	}
	d := t.Desc()
	return d.SampleCount <= 1 && d.Usage&gpu.TextureSampled != 0 && d.Format.IsDepthStencil()
}

func postTextureSampleableColor(t *gpu.Texture) bool {
	if t == nil || !t.Valid() {
		return false
	}
	d := t.Desc()
	return d.SampleCount <= 1 && d.Usage&gpu.TextureSampled != 0 && !d.Format.IsDepthStencil()
}

func postValidateExtraTexture(passName string, index int, tex *gpu.Texture) error {
	if tex == nil {
		return nil
	}
	if !tex.Valid() {
		return fmt.Errorf("%w: shader pass %q invalid extra texture at index %d", ErrInvalidPostProcess, passName, index)
	}
	if !postTextureSampleableColor(tex) {
		return fmt.Errorf("%w: shader pass %q extra texture at index %d must be a single-sampled sampled color texture", ErrInvalidPostProcess, passName, index)
	}
	return nil
}

// SetTexture updates extra texture binding index (0-based into ExtraTextures).
// Replaced bind groups are retired safely until BeginFrame/Close.
func (p *ShaderPass) SetTexture(index int, tex *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if index < 0 || index >= len(p.extraTextures) {
		return fmt.Errorf("%w: shader pass %q extra texture index %d out of range [0, %d)", ErrInvalidPostProcess, p.name, index, len(p.extraTextures))
	}
	if err := postValidateExtraTexture(p.name, index, tex); err != nil {
		return err
	}
	if p.extraTextures[index] == tex {
		return nil
	}
	p.extraTextures[index] = tex
	p.bg1Dirty = true
	return nil
}

func (p *ShaderPass) pipelineForFormat(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = dev.SurfaceFormat()
		if dstFmt == gpu.FormatUndefined {
			dstFmt = gpu.FormatRGBA8Unorm
		}
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt && p.pipes[i].pipe.Valid() {
			return p.pipes[i].pipe, nil
		}
	}
	layouts := []*gpu.BindGroupLayout{p.layout0}
	if p.hasGroup1 {
		layouts = append(layouts, p.layout1)
	}
	pipeLabel := "render3d.post." + p.name + ".pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	postRunInScope(p.baseScope, func() {
		pipe, err = dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:       pipeLabel,
			Vertex:      gpu.ShaderStage{Module: p.shaderMod, EntryPoint: p.vertexEntry},
			Fragment:    gpu.ShaderStage{Module: p.shaderMod, EntryPoint: p.fragEntry},
			Layouts:     layouts,
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    p.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, "post_shader")
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt {
			untrackGPUResource(p.pipes[i].trackID)
			p.pipes[i] = shaderPassPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, shaderPassPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *ShaderPass) bindGroup0For(dev *gpu.Device, src, depth, normals, vel, prev *gpu.Texture) (*gpu.BindGroup, error) {
	if !postTextureSampleableColor(src) {
		return nil, fmt.Errorf("%w: shader pass %q source color must be a single-sampled sampled color texture", ErrInvalidPostProcess, p.name)
	}
	if !postTextureSampleableDepth(depth) {
		if depth != nil && p.reqInputs&PostInputDepth != 0 {
			return nil, fmt.Errorf("%w: shader pass %q depth input must be a single-sampled sampled depth texture", ErrInvalidPostProcess, p.name)
		}
		depth = p.fallbackDep
	}
	if !postTextureSampleableColor(normals) {
		if normals != nil && p.reqInputs&PostInputNormals != 0 {
			return nil, fmt.Errorf("%w: shader pass %q normals input must be a single-sampled sampled color texture", ErrInvalidPostProcess, p.name)
		}
		normals = p.fallbackTex
	}
	if !postTextureSampleableColor(vel) {
		if vel != nil && p.reqInputs&PostInputVelocity != 0 {
			return nil, fmt.Errorf("%w: shader pass %q velocity input must be a single-sampled sampled color texture", ErrInvalidPostProcess, p.name)
		}
		vel = p.fallbackTex
	}
	if !postTextureSampleableColor(prev) {
		if prev != nil && p.reqInputs&PostInputPrevColor != 0 {
			return nil, fmt.Errorf("%w: shader pass %q previous color input must be a single-sampled sampled color texture", ErrInvalidPostProcess, p.name)
		}
		prev = p.fallbackTex
	}
	key := shaderPassBG0Key{
		src:      src,
		srcEpoch: src.Epoch(),
		depth:    depth,
		depEpoch: depth.Epoch(),
		normals:  normals,
		nrmEpoch: normals.Epoch(),
		vel:      vel,
		velEpoch: vel.Epoch(),
		prev:     prev,
		prvEpoch: prev.Epoch(),
		frameBuf: p.frameRing.buf,
	}
	for i := range p.bg0Cache {
		if p.bg0Cache[i].key == key && p.bg0Cache[i].group.Valid() {
			return p.bg0Cache[i].group, nil
		}
	}
	bgScope := postChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  "render3d.post." + p.name + ".bg0",
			Layout: p.layout0,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.frameRing.buf, Size: PostFrameUniformSize},
				{Binding: 1, Texture: src},
				{Binding: 2, Sampler: p.linearSamp},
				{Binding: 3, Texture: depth},
				{Binding: 4, Sampler: p.nearestSamp},
				{Binding: 5, Texture: normals},
				{Binding: 6, Texture: vel},
				{Binding: 7, Texture: prev},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(p.bg0Cache) >= shaderPassMaxCachedBG0 {
		evicted := p.bg0Cache[0]
		copy(p.bg0Cache, p.bg0Cache[1:])
		p.bg0Cache[len(p.bg0Cache)-1] = shaderPassBG0Entry{key: key, group: bg, scope: bgScope}
		p.retire(shaderPassRetired{group: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bg0Cache = append(p.bg0Cache, shaderPassBG0Entry{key: key, group: bg, scope: bgScope})
	return bg, nil
}

func (p *ShaderPass) bindGroup1(dev *gpu.Device) (*gpu.BindGroup, error) {
	if !p.hasGroup1 {
		return nil, nil
	}
	if !p.bg1Dirty && p.bg1 != nil && p.bg1.Valid() {
		stale := false
		for i, tex := range p.extraTextures {
			want := tex
			if !postTextureSampleableColor(want) {
				want = p.fallbackTex
			}
			if p.extraBound[i] != want || p.extraEpochs[i] != want.Epoch() {
				stale = true
				break
			}
		}
		if !stale {
			return p.bg1, nil
		}
	}
	entries := make([]gpu.BindGroupEntry, 0, 1+len(p.extraTextures)*2)
	nextBinding := uint32(0)
	if p.userUniSize > 0 {
		entries = append(entries, gpu.BindGroupEntry{
			Binding: nextBinding,
			Buffer:  p.userRing.buf,
			Size:    uint64(p.userUniSize),
		})
		nextBinding++
	}
	for i := range p.extraTextures {
		tex := p.extraTextures[i]
		if !postTextureSampleableColor(tex) {
			tex = p.fallbackTex
		}
		samp := p.extraSamplers[i]
		if samp == nil || !samp.Valid() {
			if p.extraNearest[i] {
				samp = p.nearestSamp
			} else {
				samp = p.linearSamp
			}
		}
		entries = append(entries,
			gpu.BindGroupEntry{Binding: nextBinding, Texture: tex},
			gpu.BindGroupEntry{Binding: nextBinding + 1, Sampler: samp},
		)
		nextBinding += 2
	}
	bgScope := postChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:   "render3d.post." + p.name + ".bg1",
			Layout:  p.layout1,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if p.bg1 != nil {
		p.retire(shaderPassRetired{group: p.bg1, scope: p.bg1Scope})
	}
	for i := range p.extraTextures {
		tex := p.extraTextures[i]
		if !postTextureSampleableColor(tex) {
			tex = p.fallbackTex
		}
		p.extraBound[i] = tex
		p.extraEpochs[i] = tex.Epoch()
	}
	p.bg1 = bg
	p.bg1Scope = bgScope
	p.bg1Dirty = false
	return bg, nil
}

func (p *ShaderPass) encodeFrameUniforms(ctx *PostContext) {
	cam := ctx.Camera
	view := cam.View
	proj := cam.Proj
	invProj := cam.InvProj
	if view == (math3d.Mat4{}) {
		view = math3d.Mat4Identity()
	}
	if proj == (math3d.Mat4{}) {
		proj = math3d.Mat4Identity()
	}
	if invProj == (math3d.Mat4{}) {
		invProj = math3d.Mat4Identity()
	}
	w := float32(ctx.Width)
	h := float32(ctx.Height)
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	var revZ, ortho, linOut float32
	if cam.ReversedZ {
		revZ = 1
	}
	if cam.Ortho {
		ortho = 1
	}
	if ctx.LinearOutput {
		linOut = 1
	}
	dt := ctx.DeltaTime
	if dt == 0 {
		dt = cam.DeltaTime
	}
	frameIdx := ctx.FrameIndex
	if frameIdx == 0 {
		frameIdx = cam.FrameIndex
	}

	buf := p.frameScratch[:]
	postPutMat4(buf, 0, view)
	postPutMat4(buf, 64, proj)
	postPutMat4(buf, 128, invProj)
	postPutFloat32(buf, 192, w)
	postPutFloat32(buf, 196, h)
	postPutFloat32(buf, 200, 1.0/w)
	postPutFloat32(buf, 204, 1.0/h)
	postPutFloat32(buf, 208, cam.Near)
	postPutFloat32(buf, 212, cam.Far)
	postPutFloat32(buf, 216, revZ)
	postPutFloat32(buf, 220, ortho)
	postPutFloat32(buf, 224, cam.Time)
	postPutFloat32(buf, 228, dt)
	postPutFloat32(buf, 232, float32(frameIdx))
	postPutFloat32(buf, 236, linOut)
}

// Execute implements [PostPass].
func (p *ShaderPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: shader pass is not valid", ErrInvalidPostProcess)
	}
	if ctx == nil || ctx.Device == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if ctx.SrcColor == nil || !ctx.SrcColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if ctx.DstColor != nil && !ctx.DstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if ctx.DstColor != nil && ctx.DstColor == ctx.SrcColor {
		return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: shader pass GPU resources are not valid"}
	}

	dev := ctx.Device
	p.dev = dev
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = dev.SurfaceFormat()
			if dstFmt == gpu.FormatUndefined {
				dstFmt = gpu.FormatRGBA8Unorm
			}
		}
	}
	pipe, err := p.pipelineForFormat(dev, dstFmt)
	if err != nil {
		return err
	}

	frameOff, err := p.allocRingSlot(dev, &p.frameRing, p.frameUniLbl, false)
	if err != nil {
		return err
	}
	p.encodeFrameUniforms(ctx)
	epoch := dev.Epoch()
	if frameOff != 0 || !p.frameSlot0Valid || p.frameSlot0Dev != dev || p.frameSlot0Buf != p.frameRing.buf || p.frameSlot0Epoch != epoch || p.frameSlot0 != p.frameScratch {
		dev.WriteBuffer(p.frameRing.buf, uint64(frameOff), p.frameScratch[:])
		if frameOff == 0 {
			p.frameSlot0 = p.frameScratch
			p.frameSlot0Dev = dev
			p.frameSlot0Buf = p.frameRing.buf
			p.frameSlot0Epoch = epoch
			p.frameSlot0Valid = true
		}
	}

	bg0, err := p.bindGroup0For(dev, ctx.SrcColor, ctx.Depth, ctx.Normals, ctx.Velocity, ctx.PrevColor)
	if err != nil {
		return err
	}

	// Lazily initialize the 1x1 fallback depth texture to 1.0 on the active command encoder
	// (no dev.Submit inside Execute; re-runs only if the retained texture epoch changes).
	if p.fallbackRT != nil && p.fallbackRT.Valid() && p.fallbackDep != nil && p.fallbackDep.Valid() {
		depEpoch := p.fallbackDep.Epoch()
		if !p.fallbackDepInited || p.fallbackDepEpoch != depEpoch {
			p.fallbackColorAtt[0] = gpu.ColorAttachment{
				Texture:    p.fallbackRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0x000000, 0),
			}
			p.fallbackDepthAtt = gpu.DepthStencilAttachment{
				Texture:      p.fallbackDep,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			}
			clearPass := rec.BeginRenderPass(gpu.RenderPassDesc{
				Label:            p.fallbackClearLbl,
				ColorAttachments: p.fallbackColorAtt[:],
				DepthStencil:     &p.fallbackDepthAtt,
			})
			if clearPass != nil {
				clearPass.End()
				p.fallbackDepInited = true
				p.fallbackDepEpoch = depEpoch
			}
		}
	}

	var (
		bg1     *gpu.BindGroup
		userOff uint32
	)
	if p.hasGroup1 {
		if p.userUniSize > 0 {
			userOff, err = p.allocRingSlot(dev, &p.userRing, p.userUniLbl, true)
			if err != nil {
				return err
			}
			sameUser := userOff == 0 && p.userSlot0Valid && p.userSlot0Dev == dev && p.userSlot0Buf == p.userRing.buf && p.userSlot0Epoch == epoch && bytesEqual(p.userSlot0, p.userUniBytes)
			if !sameUser {
				dev.WriteBuffer(p.userRing.buf, uint64(userOff), p.userUniBytes)
				if userOff == 0 {
					copy(p.userSlot0, p.userUniBytes)
					p.userSlot0Dev = dev
					p.userSlot0Buf = p.userRing.buf
					p.userSlot0Epoch = epoch
					p.userSlot0Valid = true
				}
			}
		}
		bg1, err = p.bindGroup1(dev)
		if err != nil {
			return err
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: ctx.DstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.passLabel,
		ColorAttachments: p.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin shader render pass %q", ErrInvalidPostProcess, p.name)
	}
	pushPassDebugGroup(pass, p.passLabel)
	pass.SetPipeline(pipe)
	p.dynOff0[0] = frameOff
	pass.SetBindGroup(0, bg0, p.dynOff0[:]...)
	if p.hasGroup1 {
		if p.userUniSize > 0 {
			p.dynOff1[0] = userOff
			pass.SetBindGroup(1, bg1, p.dynOff1[:]...)
		} else {
			pass.SetBindGroup(1, bg1)
		}
	}
	pass.Draw(3, 0)
	popPassDebugGroup(pass)
	pass.End()
	return nil
}

func bytesEqual(a, b []byte) bool {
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

// Apply is a convenience helper for running [ShaderPass] standalone without a [PostComposer].
func (p *ShaderPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	var w, h uint32
	var outFmt gpu.TextureFormat
	if srcColor != nil {
		d := srcColor.Desc()
		w, h = d.Width, d.Height
	}
	if dstColor != nil {
		outFmt = dstColor.Desc().Format
	} else if dev != nil {
		outFmt = dev.SurfaceFormat()
	}
	ctx := PostContext{
		Device:       dev,
		SrcColor:     srcColor,
		DstColor:     dstColor,
		SceneColor:   srcColor,
		Width:        w,
		Height:       h,
		OutputFormat: outFmt,
	}
	return p.Execute(rec, &ctx)
}

func (p *ShaderPass) retire(r shaderPassRetired) {
	if r.buf == nil && r.group == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if r.bytes > 0 {
		p.retiredBytes += r.bytes
		if p.retiredTrackID == 0 {
			postRunInScope(p.baseScope, func() {
				p.retiredTrackID = trackGPUResource(p.baseScope, GPUResource{
					Label: "render3d.post." + p.name + ".retired",
					Kind:  GPUResourceBuffer,
					Bytes: p.retiredBytes,
					Owner: "post_shader",
				})
			})
		} else {
			updateGPUResource(p.retiredTrackID, GPUResource{
				Label: "render3d.post." + p.name + ".retired",
				Kind:  GPUResourceBuffer,
				Bytes: p.retiredBytes,
				Owner: "post_shader",
			})
		}
	}
	if !p.frameStarted && len(p.retired) > shaderPassMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			p.closeRetiredEntry(p.retired[i])
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = shaderPassRetired{}
		}
		p.retired = p.retired[:rem]
		p.syncRetiredTracking()
	}
}

func (p *ShaderPass) closeRetiredEntry(r shaderPassRetired) {
	if r.group != nil {
		_ = r.group.Close()
	}
	if r.buf != nil {
		_ = r.buf.Close()
	}
	disposeScope(r.scope)
	if r.bytes > 0 {
		if r.bytes >= p.retiredBytes {
			p.retiredBytes = 0
		} else {
			p.retiredBytes -= r.bytes
		}
	}
}

func (p *ShaderPass) syncRetiredTracking() {
	if p.retiredTrackID == 0 {
		return
	}
	if p.retiredBytes == 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
		return
	}
	updateGPUResource(p.retiredTrackID, GPUResource{
		Label: "render3d.post." + p.name + ".retired",
		Kind:  GPUResourceBuffer,
		Bytes: p.retiredBytes,
		Owner: "post_shader",
	})
}

func (p *ShaderPass) drainRetired() error {
	var err error
	for i := range p.retired {
		r := p.retired[i]
		if r.group != nil {
			err = errors.Join(err, r.group.Close())
		}
		if r.buf != nil {
			err = errors.Join(err, r.buf.Close())
		}
		disposeScope(r.scope)
		p.retired[i] = shaderPassRetired{}
	}
	p.retired = p.retired[:0]
	p.retiredBytes = 0
	p.syncRetiredTracking()
	return err
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *ShaderPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bg0Cache {
		if p.bg0Cache[i].group != nil {
			err = errors.Join(err, p.bg0Cache[i].group.Close())
		}
		disposeScope(p.bg0Cache[i].scope)
		p.bg0Cache[i] = shaderPassBG0Entry{}
	}
	p.bg0Cache = nil
	if p.bg1 != nil {
		err = errors.Join(err, p.bg1.Close())
		p.bg1 = nil
	}
	disposeScope(p.bg1Scope)
	p.bg1Scope = nil
	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
	}
	p.pipes = nil
	untrackGPUResource(p.frameRing.trackID)
	p.frameRing.trackID = 0
	if p.frameRing.buf != nil {
		err = errors.Join(err, p.frameRing.buf.Close())
		p.frameRing.buf = nil
	}
	disposeScope(p.frameRing.scope)
	p.frameRing.scope = nil
	untrackGPUResource(p.userRing.trackID)
	p.userRing.trackID = 0
	if p.userRing.buf != nil {
		err = errors.Join(err, p.userRing.buf.Close())
		p.userRing.buf = nil
	}
	disposeScope(p.userRing.scope)
	p.userRing.scope = nil
	p.trackedBase.release()
	if p.layout1 != nil {
		err = errors.Join(err, p.layout1.Close())
		p.layout1 = nil
	}
	if p.layout0 != nil {
		err = errors.Join(err, p.layout0.Close())
		p.layout0 = nil
	}
	if p.fallbackRT != nil {
		err = errors.Join(err, p.fallbackRT.Close())
		p.fallbackRT = nil
		p.fallbackDep = nil
	}
	if p.fallbackTex != nil {
		err = errors.Join(err, p.fallbackTex.Close())
		p.fallbackTex = nil
	}
	if p.nearestSamp != nil {
		err = errors.Join(err, p.nearestSamp.Close())
		p.nearestSamp = nil
	}
	if p.linearSamp != nil {
		err = errors.Join(err, p.linearSamp.Close())
		p.linearSamp = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

// ============================================================================
// Built-in PostPass Adapters
// ============================================================================

func postCheckExecArgs(rec RenderPassRecorder, ctx *PostContext) error {
	if ctx == nil || rec == nil {
		return fmt.Errorf("%w: nil context or render pass recorder", ErrInvalidPostProcess)
	}
	if ctx.Device == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	return nil
}

// SSAOPostPass adapts [*SSAOPass] to [PostPass].
type SSAOPostPass struct {
	pass    *SSAOPass
	name    string
	enabled bool
	owns    bool
}

// NewSSAOPostPass wraps pass as a composable [PostPass].
func NewSSAOPostPass(pass *SSAOPass) *SSAOPostPass {
	return &SSAOPostPass{pass: pass, name: "ssao", enabled: true, owns: true}
}

// Pass returns the wrapped [*SSAOPass].
func (a *SSAOPostPass) Pass() *SSAOPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *SSAOPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *SSAOPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *SSAOPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *SSAOPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *SSAOPostPass) RequiredInputs() PostInputMask { return PostInputDepth }

// Resize resizes the wrapped pass's resolution-dependent GPU resources to w x h.
func (a *SSAOPostPass) Resize(dev *gpu.Device, w, h uint32) error {
	if a == nil || a.pass == nil {
		return nil
	}
	return a.pass.Resize(dev, w, h)
}

// ApplyCamera copies cam's projection matrix into the wrapped pass's config.
func (a *SSAOPostPass) ApplyCamera(cam *scene3d.Camera) error {
	if a == nil || a.pass == nil || cam == nil {
		return nil
	}
	cfg := a.pass.Config()
	cfg.ProjMatrix = cam.ProjMatrix()
	cfg.InvProjMatrix = math3d.Mat4{}
	return a.pass.SetConfig(cfg)
}
func (a *SSAOPostPass) supportsOutputFormat(format gpu.TextureFormat) (bool, gpu.TextureFormat) {
	if a == nil || a.pass == nil {
		return true, format
	}
	if format == a.pass.colorFormat || format == a.pass.outputFormat {
		return true, format
	}
	return false, a.pass.colorFormat
}

// Execute records the wrapped pass from ctx.SrcColor and ctx.Depth into ctx.DstColor; it fails when ctx.Depth is nil.
func (a *SSAOPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil SSAO pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Depth == nil {
		return fmt.Errorf("%w: SSAOPostPass requires Depth texture", ErrInvalidPostProcess)
	}
	if err := a.pass.ensureLive(ctx.Device); err != nil {
		return err
	}
	return a.pass.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.DstColor, ctx.OutputFormat)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *SSAOPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// SSRPostPass adapts [*SSRPass] to [PostPass].
type SSRPostPass struct {
	pass    *SSRPass
	name    string
	enabled bool
	owns    bool
}

// NewSSRPostPass wraps pass as a composable [PostPass].
func NewSSRPostPass(pass *SSRPass) *SSRPostPass {
	return &SSRPostPass{pass: pass, name: "ssr", enabled: true, owns: true}
}

// Pass returns the wrapped [*SSRPass].
func (a *SSRPostPass) Pass() *SSRPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *SSRPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *SSRPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *SSRPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *SSRPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *SSRPostPass) RequiredInputs() PostInputMask { return PostInputDepth | PostInputNormals }

// Resize resizes the wrapped pass's resolution-dependent GPU resources to w x h.
func (a *SSRPostPass) Resize(dev *gpu.Device, w, h uint32) error {
	if a == nil || a.pass == nil {
		return nil
	}
	return a.pass.Resize(dev, w, h)
}

// ApplyCamera copies cam's projection matrix into the wrapped pass's config.
func (a *SSRPostPass) ApplyCamera(cam *scene3d.Camera) error {
	if a == nil || a.pass == nil || cam == nil {
		return nil
	}
	cfg := a.pass.Config()
	cfg.ProjMatrix = cam.ProjMatrix()
	cfg.InvProjMatrix = math3d.Mat4{}
	return a.pass.SetConfig(cfg)
}
func (a *SSRPostPass) supportsOutputFormat(format gpu.TextureFormat) (bool, gpu.TextureFormat) {
	if a == nil || a.pass == nil {
		return true, format
	}
	if format == a.pass.colorFormat || format == a.pass.outputFormat {
		return true, format
	}
	return false, a.pass.colorFormat
}

// Execute records the wrapped pass from ctx.SrcColor, ctx.Depth and ctx.Normals into ctx.DstColor; it fails when ctx.Depth is nil.
func (a *SSRPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil SSR pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Depth == nil {
		return fmt.Errorf("%w: SSRPostPass requires Depth texture", ErrInvalidPostProcess)
	}
	if err := a.pass.ensureLive(ctx.Device); err != nil {
		return err
	}
	return a.pass.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.Normals, ctx.DstColor, ctx.OutputFormat)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *SSRPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// DepthOfFieldPostPass adapts [*DepthOfFieldPass] to [PostPass].
type DepthOfFieldPostPass struct {
	pass    *DepthOfFieldPass
	name    string
	enabled bool
	owns    bool
}

// NewDepthOfFieldPostPass wraps pass as a composable [PostPass].
func NewDepthOfFieldPostPass(pass *DepthOfFieldPass) *DepthOfFieldPostPass {
	return &DepthOfFieldPostPass{pass: pass, name: "dof", enabled: true, owns: true}
}

// Pass returns the wrapped [*DepthOfFieldPass].
func (a *DepthOfFieldPostPass) Pass() *DepthOfFieldPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *DepthOfFieldPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *DepthOfFieldPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *DepthOfFieldPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *DepthOfFieldPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *DepthOfFieldPostPass) RequiredInputs() PostInputMask { return PostInputDepth }

// Resize resizes the wrapped pass's resolution-dependent GPU resources to w x h.
func (a *DepthOfFieldPostPass) Resize(dev *gpu.Device, w, h uint32) error {
	if a == nil || a.pass == nil {
		return nil
	}
	return a.pass.Resize(dev, w, h)
}

// ApplyCamera copies cam's near and far planes, projection kind and depth direction into the wrapped pass's config.
func (a *DepthOfFieldPostPass) ApplyCamera(cam *scene3d.Camera) error {
	if a == nil || a.pass == nil || cam == nil {
		return nil
	}
	cfg := a.pass.Config()
	cfg.Near, cfg.Far, cfg.Orthographic, cfg.ReversedZ = postClipPlanes(cam.ProjMatrix())
	return a.pass.SetConfig(cfg)
}
func (a *DepthOfFieldPostPass) supportsOutputFormat(format gpu.TextureFormat) (bool, gpu.TextureFormat) {
	if a == nil || a.pass == nil {
		return true, format
	}
	if format == a.pass.colorFormat || format == a.pass.outputFormat {
		return true, format
	}
	return false, a.pass.colorFormat
}

// Execute records the wrapped pass from ctx.SrcColor and ctx.Depth into ctx.DstColor; it fails when ctx.Depth is nil.
func (a *DepthOfFieldPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil DepthOfField pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Depth == nil {
		return fmt.Errorf("%w: DepthOfFieldPostPass requires Depth texture", ErrInvalidPostProcess)
	}
	if err := a.pass.ensureLive(ctx.Device); err != nil {
		return err
	}
	return a.pass.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.DstColor, ctx.OutputFormat)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *DepthOfFieldPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// BloomPostPass adapts [*BloomPass] to [PostPass].
type BloomPostPass struct {
	pass    *BloomPass
	name    string
	enabled bool
	owns    bool
}

// NewBloomPostPass wraps pass as a composable [PostPass].
func NewBloomPostPass(pass *BloomPass) *BloomPostPass {
	return &BloomPostPass{pass: pass, name: "bloom", enabled: true, owns: true}
}

// Pass returns the wrapped [*BloomPass].
func (a *BloomPostPass) Pass() *BloomPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *BloomPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *BloomPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *BloomPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *BloomPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *BloomPostPass) RequiredInputs() PostInputMask { return PostInputNone }

// Resize resizes the wrapped pass's resolution-dependent GPU resources to w x h.
func (a *BloomPostPass) Resize(dev *gpu.Device, w, h uint32) error {
	if a == nil || a.pass == nil {
		return nil
	}
	return a.pass.Resize(dev, w, h)
}

// BeginFrame tells the wrapped pass a new frame has started.
func (a *BloomPostPass) BeginFrame() {
	if a == nil || a.pass == nil {
		return
	}
	a.pass.BeginFrame()
}
func (a *BloomPostPass) supportsOutputFormat(format gpu.TextureFormat) (bool, gpu.TextureFormat) {
	if a == nil || a.pass == nil {
		return true, format
	}
	if format == a.pass.colorFormat || format == a.pass.outputFormat {
		return true, format
	}
	return false, a.pass.colorFormat
}

// Execute records the wrapped pass from ctx.SrcColor into ctx.DstColor.
func (a *BloomPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil Bloom pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if err := a.pass.ensureLive(ctx.Device); err != nil {
		return err
	}
	return a.pass.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.DstColor, ctx.OutputFormat)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *BloomPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// AnimeComposerPass adapts [*AnimePostPass] to [PostPass].
type AnimeComposerPass struct {
	pass    *AnimePostPass
	name    string
	enabled bool
	owns    bool
}

// NewAnimeComposerPass wraps pass as a composable [PostPass].
func NewAnimeComposerPass(pass *AnimePostPass) *AnimeComposerPass {
	return &AnimeComposerPass{pass: pass, name: "anime", enabled: true, owns: true}
}

// Pass returns the wrapped [*AnimePostPass].
func (a *AnimeComposerPass) Pass() *AnimePostPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *AnimeComposerPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *AnimeComposerPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *AnimeComposerPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *AnimeComposerPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *AnimeComposerPass) RequiredInputs() PostInputMask { return PostInputDepth | PostInputNormals }

// Resize resizes the wrapped pass's resolution-dependent GPU resources to w x h.
func (a *AnimeComposerPass) Resize(dev *gpu.Device, w, h uint32) error {
	if a == nil || a.pass == nil {
		return nil
	}
	return a.pass.Resize(dev, w, h)
}

// ApplyCamera copies cam's projection matrix, near and far planes and projection kind into the wrapped pass's config.
func (a *AnimeComposerPass) ApplyCamera(cam *scene3d.Camera) error {
	if a == nil || a.pass == nil || cam == nil {
		return nil
	}
	cfg := a.pass.Config()
	proj := cam.ProjMatrix()
	cfg.ProjMatrix = proj
	cfg.InvProjMatrix = math3d.Mat4{}
	cfg.Near, cfg.Far, cfg.Orthographic, _ = postClipPlanes(proj)
	return a.pass.SetConfig(cfg)
}
func (a *AnimeComposerPass) supportsOutputFormat(format gpu.TextureFormat) (bool, gpu.TextureFormat) {
	if a == nil || a.pass == nil {
		return true, format
	}
	if format == a.pass.colorFormat || format == a.pass.outputFormat {
		return true, format
	}
	return false, a.pass.colorFormat
}

// Execute records the wrapped pass from ctx.SrcColor, ctx.AnimeDepth (ctx.Depth when it is nil) and ctx.Normals into ctx.DstColor; it fails when both depth textures are nil.
func (a *AnimeComposerPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil AnimePostPass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	depth := ctx.Depth
	if ctx.AnimeDepth != nil {
		depth = ctx.AnimeDepth
	}
	if depth == nil {
		return fmt.Errorf("%w: AnimeComposerPass requires Depth texture", ErrInvalidPostProcess)
	}
	if err := a.pass.ensureLive(ctx.Device); err != nil {
		return err
	}
	return a.pass.applyTo(ctx.Device, rec, ctx.SrcColor, depth, ctx.Normals, ctx.DstColor, ctx.OutputFormat)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *AnimeComposerPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// AutoExposurePostPass adapts [*AutoExposurePass] to [PostPass]. It measures the incoming
// HDR color without replacing it, so [PostComposer] routes the same texture to the next stage.
type AutoExposurePostPass struct {
	pass     *AutoExposurePass
	name     string
	enabled  bool
	owns     bool
	converge bool
}

// NewAutoExposurePostPass wraps pass as a composable read-only [PostPass].
func NewAutoExposurePostPass(pass *AutoExposurePass) *AutoExposurePostPass {
	return &AutoExposurePostPass{pass: pass, name: "auto_exposure", enabled: true, owns: true}
}

// Pass returns the wrapped [*AutoExposurePass].
func (a *AutoExposurePostPass) Pass() *AutoExposurePass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *AutoExposurePostPass) SetOwnsPass(owns bool) { a.owns = owns }

// SetConverge sets whether Execute resets the exposure adaptation every frame instead of adapting over time.
func (a *AutoExposurePostPass) SetConverge(converge bool) {
	if a != nil {
		a.converge = converge
	}
}

// Converge reports whether Execute resets the exposure adaptation every frame.
func (a *AutoExposurePostPass) Converge() bool { return a != nil && a.converge }

// ReadsOnly reports true: the pass measures its input without writing an output, so [PostComposer] routes the same texture to the next stage.
func (a *AutoExposurePostPass) ReadsOnly() bool { return true }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *AutoExposurePostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *AutoExposurePostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *AutoExposurePostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *AutoExposurePostPass) RequiredInputs() PostInputMask { return PostInputNone }

// Resize validates w x h; the adapter keeps no resolution-dependent resources.
func (a *AutoExposurePostPass) Resize(_ *gpu.Device, w, h uint32) error {
	return postValidateSize(w, h)
}

// Execute measures ctx.SrcColor and adapts the wrapped pass's exposure over ctx.DeltaTime, or resets it and measures with no elapsed time while Converge is true; it writes no output.
func (a *AutoExposurePostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil AutoExposure pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	dt := ctx.DeltaTime
	if a.converge {
		a.pass.Reset()
		dt = 0
	}
	return a.pass.Apply(ctx.Device, rec, ctx.SrcColor, dt)
}

// Close closes the wrapped pass when the adapter owns it.
func (a *AutoExposurePostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// ToneMapPostPass adapts [*ToneMapPass] to [PostPass] and declares [PostColorSpaceLDR]
// output so [PostComposer] switches intermediate ping-pong targets to LDR for downstream passes.
type ToneMapPostPass struct {
	pass      *ToneMapPass
	opts      ToneMapOptions
	name      string
	passLabel string
	enabled   bool
	owns      bool
	colorAtt  [1]gpu.ColorAttachment
}

// NewToneMapPostPass wraps pass with initial opts as a composable [PostPass].
func NewToneMapPostPass(pass *ToneMapPass, opts ToneMapOptions) *ToneMapPostPass {
	return &ToneMapPostPass{pass: pass, opts: opts, name: "tonemap", passLabel: "render3d.post.tonemap", enabled: true, owns: true}
}

// Pass returns the wrapped [*ToneMapPass].
func (a *ToneMapPostPass) Pass() *ToneMapPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *ToneMapPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Options returns the tone mapping options Execute applies.
func (a *ToneMapPostPass) Options() ToneMapOptions { return a.opts }

// SetOptions replaces the tone mapping options Execute applies.
func (a *ToneMapPostPass) SetOptions(opts ToneMapOptions) {
	if a != nil {
		a.opts = opts
	}
}

// OutputColorSpace reports [PostColorSpaceLDR]: the pass writes display-referred color.
func (a *ToneMapPostPass) OutputColorSpace() PostColorSpace { return PostColorSpaceLDR }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *ToneMapPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *ToneMapPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *ToneMapPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *ToneMapPostPass) RequiredInputs() PostInputMask { return PostInputNone }

// Resize validates w x h; the adapter keeps no resolution-dependent resources.
func (a *ToneMapPostPass) Resize(_ *gpu.Device, w, h uint32) error {
	return postValidateSize(w, h)
}

// Execute tone-maps ctx.SrcColor into ctx.DstColor with Options.
func (a *ToneMapPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil ToneMap pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	a.colorAtt[0] = gpu.ColorAttachment{
		Texture: ctx.DstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            a.passLabel,
		ColorAttachments: a.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin tonemap render pass", ErrInvalidPostProcess)
	}
	opts := a.opts
	if ctx.LinearOutput {
		opts.LinearOutput = true
	}
	if ctx.intermediate && opts.Normalized().OutputColorSpace == ColorSpaceAuto && ResolveOutputColorSpace(opts, ctx.Device, ctx.OutputFormat).IsHDR() {
		// Display-referred passes read this intermediate, so tone-map to SDR sRGB; PostComposer encodes the final write for the HDR destination.
		opts.OutputColorSpace = ColorSpaceSRGB
	}
	err := a.pass.drawRegionToFormat(pass, ctx.Device, ctx.SrcColor, opts, fullToneMapRegion, ctx.OutputFormat, true)
	pass.End()
	return err
}

// Close closes the wrapped pass when the adapter owns it.
func (a *ToneMapPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// FXAAPostPass adapts [*FXAAPass] to [PostPass].
type FXAAPostPass struct {
	pass      *FXAAPass
	name      string
	passLabel string
	enabled   bool
	owns      bool
	colorAtt  [1]gpu.ColorAttachment
}

// NewFXAAPostPass wraps pass as a composable [PostPass].
func NewFXAAPostPass(pass *FXAAPass) *FXAAPostPass {
	return &FXAAPostPass{pass: pass, name: "fxaa", passLabel: "render3d.post.fxaa", enabled: true, owns: true}
}

// Pass returns the wrapped [*FXAAPass].
func (a *FXAAPostPass) Pass() *FXAAPass { return a.pass }

// SetOwnsPass sets whether Close also closes the wrapped pass; a new adapter owns it.
func (a *FXAAPostPass) SetOwnsPass(owns bool) { a.owns = owns }

// Name returns the identifier used for debug groups, GPU timing and frame capture.
func (a *FXAAPostPass) Name() string { return a.name }

// Enabled reports whether the pass is enabled and wraps a non-nil pass.
func (a *FXAAPostPass) Enabled() bool { return a != nil && a.enabled && a.pass != nil }

// SetEnabled toggles whether the pass executes without removing it from the composer.
func (a *FXAAPostPass) SetEnabled(enabled bool) {
	if a != nil {
		a.enabled = enabled
	}
}

// RequiredInputs declares the optional [PostContext] textures the pass reads.
func (a *FXAAPostPass) RequiredInputs() PostInputMask { return PostInputNone }

// Resize validates w x h; the adapter keeps no resolution-dependent resources.
func (a *FXAAPostPass) Resize(_ *gpu.Device, w, h uint32) error {
	return postValidateSize(w, h)
}

// Execute anti-aliases ctx.SrcColor into ctx.DstColor.
func (a *FXAAPostPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if a == nil || a.pass == nil {
		return fmt.Errorf("%w: nil FXAA pass", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	a.pass.SetDevice(ctx.Device)
	a.colorAtt[0] = gpu.ColorAttachment{
		Texture: ctx.DstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            a.passLabel,
		ColorAttachments: a.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin fxaa render pass", ErrInvalidPostProcess)
	}
	err := a.pass.drawToFormat(pass, ctx.SrcColor, ctx.OutputFormat)
	pass.End()
	return err
}

// Close closes the wrapped pass when the adapter owns it.
func (a *FXAAPostPass) Close() error {
	if a == nil || !a.owns || a.pass == nil {
		return nil
	}
	return a.pass.Close()
}

// ============================================================================
// PostComposer
// ============================================================================

// PostComposerOptions configures [NewPostComposer].
type PostComposerOptions struct {
	Label string
	// Width and Height are the initial render dimensions in physical pixels (must be > 0).
	Width  uint32
	Height uint32
	// HDRFormat sets the intermediate HDR ping-pong format (defaults to PreferredHDRFormat(dev)).
	HDRFormat gpu.TextureFormat
	// LDRFormat sets the intermediate LDR ping-pong format used after tone mapping when further passes follow (defaults to gpu.FormatRGBA8Unorm).
	LDRFormat gpu.TextureFormat
	// OutputFormat sets the swapchain format targeted when DstColor is nil (defaults to dev.SurfaceFormat() or gpu.FormatRGBA8Unorm).
	OutputFormat gpu.TextureFormat
	// Retained opts offscreen targets and pipelines into automatic recreation after device loss.
	Retained bool
}

// PostFrameInputs supplies per-frame textures, output destination, camera uniforms, and timing to [PostComposer.Execute].
type PostFrameInputs struct {
	SceneColor   *gpu.Texture
	Depth        *gpu.Texture
	Normals      *gpu.Texture
	Velocity     *gpu.Texture
	AnimeDepth   *gpu.Texture
	DstColor     *gpu.Texture // nil writes to the swapchain in OutputFormat
	Camera       PostCameraUniforms
	DeltaTime    float32
	FrameIndex   uint32
	LinearOutput bool
}

type composerBlitPipe struct {
	format       gpu.TextureFormat
	srgbToLinear bool
	encode       bool
	pipe         *gpu.Pipeline
	trackID      uint64
}

type composerBlitBG struct {
	src   *gpu.Texture
	epoch uint32
	group *gpu.BindGroup
	scope *core.Scope
}

type composerRetired struct {
	rt    *gpu.RenderTarget
	group *gpu.BindGroup
	scope *core.Scope
	ids   [2]uint64
}

const composerBlitWGSL = `
@group(0) @binding(0) var src_tex: texture_2d<f32>;
@group(0) @binding(1) var src_samp: sampler;
// x = HDR encode mode (0 scRGB, 1 HDR10 PQ, 2 HDR10 HLG), y = Rec.2020 scale before the PQ/HLG OETF, z = power-law display gamma (0 selects the sRGB EOTF), w = 1 when the source holds display-encoded values to linearize.
@group(0) @binding(2) var<uniform> encode_params: vec4<f32>;

struct BlitOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_blit(@builtin(vertex_index) vid: u32) -> BlitOut {
	var out: BlitOut;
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

fn blit_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_blit(in: BlitOut) -> @location(0) vec4<f32> {
	return textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
}

@fragment
fn fs_blit_srgb_to_linear(in: BlitOut) -> @location(0) vec4<f32> {
	let c = textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
	if (c.a > 0.0) {
		let a = clamp(c.a, 0.0, 1.0);
		let rgb = clamp(c.rgb / max(c.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
		let lin = vec3<f32>(
			blit_srgb_to_linear(rgb.r),
			blit_srgb_to_linear(rgb.g),
			blit_srgb_to_linear(rgb.b),
		);
		return vec4<f32>(lin * a, a);
	}
	let lin = vec3<f32>(
		blit_srgb_to_linear(c.r),
		blit_srgb_to_linear(c.g),
		blit_srgb_to_linear(c.b),
	);
	return vec4<f32>(lin, 0.0);
}

fn blit_decode_display(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (encode_params.w < 0.5) {
		return c;
	}
	if (encode_params.z > 0.0) {
		if (c <= 0.0) {
			return 0.0;
		}
		return pow(c, encode_params.z);
	}
	return blit_srgb_to_linear(c);
}

fn blit_linear_srgb_to_rec2020(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		0.62740390 * rgb.x + 0.32928304 * rgb.y + 0.04331307 * rgb.z,
		0.06909729 * rgb.x + 0.91954040 * rgb.y + 0.01136232 * rgb.z,
		0.01639144 * rgb.x + 0.08801331 * rgb.y + 0.89559525 * rgb.z,
	);
}

fn blit_linear_to_pq(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.0) {
		return 0.0;
	}
	let ym1 = pow(c, 0.1593017578125);
	let num = 0.8359375 + 18.8515625 * ym1;
	let den = 1.0 + 18.6875 * ym1;
	return clamp(pow(num / den, 78.84375), 0.0, 1.0);
}

fn blit_linear_to_hlg(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.0) {
		return 0.0;
	}
	if (c <= 0.083333336) {
		return clamp(sqrt(3.0 * c), 0.0, 1.0);
	}
	return clamp(0.17883277 * log(max(12.0 * c - 0.28466892, 0.000001)) + 0.55991073, 0.0, 1.0);
}

// fs_blit_encode re-encodes display-referred SDR post output for an HDR destination, matching the scRGB, PQ and HLG branches of [ToneMapWGSL] for tone-mapped values in [0, 1].
@fragment
fn fs_blit_encode(in: BlitOut) -> @location(0) vec4<f32> {
	let c = textureSampleLevel(src_tex, src_samp, in.uv, 0.0);
	let lin = vec3<f32>(
		blit_decode_display(c.r),
		blit_decode_display(c.g),
		blit_decode_display(c.b),
	);
	if (encode_params.x < 0.5) {
		return vec4<f32>(lin, c.a);
	}
	let r2020 = clamp(blit_linear_srgb_to_rec2020(lin) * encode_params.y, vec3<f32>(0.0), vec3<f32>(1.0));
	if (encode_params.x < 1.5) {
		return vec4<f32>(blit_linear_to_pq(r2020.x), blit_linear_to_pq(r2020.y), blit_linear_to_pq(r2020.z), c.a);
	}
	return vec4<f32>(blit_linear_to_hlg(r2020.x), blit_linear_to_hlg(r2020.y), blit_linear_to_hlg(r2020.z), c.a);
}
`

type composerEntry struct {
	pass       PostPass
	timerLabel string
}

// PostComposer manages an extensible, ordered list of [PostPass] stages with lazy HDR and LDR
// ping-pong render targets, lazy previous-frame history, [GPUTimer] and [FrameCapture]
// instrumentation, resize handling, and zero steady-state allocations.
//
// Passes added via [PostComposer.AddPass] or [PostComposer.InsertPass] are closed when
// [PostComposer.Close] runs; [PostComposer.RemovePass] detaches a pass without closing it.
type PostComposer struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	blitLabel    string
	finalBlitLbl string
	histInitLbl  string
	histCopyLbl  string
	histPresLbl  string
	width        uint32
	height       uint32
	hdrFormat    gpu.TextureFormat
	ldrFormat    gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool

	passes []composerEntry
	active []composerEntry // reusable per-frame scratch

	// Lazy ping-pong targets: allocated only when an enabled multi-pass chain needs them.
	hdrPing      [2]*gpu.RenderTarget
	hdrPingScope [2]*core.Scope
	hdrPingTrack [2]uint64
	ldrPing      [2]*gpu.RenderTarget
	ldrPingScope [2]*core.Scope
	ldrPingTrack [2]uint64

	// Lazy previous-frame history: allocated only when an enabled pass requests PostInputPrevColor.
	historyRT      [2]*gpu.RenderTarget
	historyScope   [2]*core.Scope
	historyTrack   [2]uint64
	historyFormat  gpu.TextureFormat
	historyPrevIdx int
	historyInited  bool

	// Lazy blit resources (only created when blitting is needed: 0 active passes, history copy, or format fallback).
	blitMod    *gpu.ShaderModule
	blitSamp   *gpu.Sampler
	blitLayout *gpu.BindGroupLayout
	blitPipes  []composerBlitPipe
	blitBGs    []composerBlitBG
	// blitParams holds the fs_blit_encode parameters; every blit bind group binds it so encode and plain blits share one layout.
	blitParams      *gpu.Buffer
	blitParamsTrack uint64

	// encodeCS is the HDR space this frame's SDR post output must be encoded to on its way into the destination ([ColorSpaceAuto] when none), and encodeOpts are the normalized tone-map options that chose it.
	encodeCS   ColorSpace
	encodeOpts ToneMapOptions
	encodeBuf  [16]byte

	retired      []composerRetired
	frameStarted bool

	gpuTimer *GPUTimer
	timedRec timedPassRecorder
	capture  *FrameCapture
	ctx      PostContext
	colorAtt [1]gpu.ColorAttachment
	closed   bool
}

// NewPostComposer creates a scope-owned [PostComposer] on dev without eagerly allocating
// intermediate ping-pong or history render targets.
func NewPostComposer(cx *core.Scope, dev *gpu.Device, opts PostComposerOptions) (*PostComposer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	hdrFmt := opts.HDRFormat
	if hdrFmt == gpu.FormatUndefined {
		hdrFmt = PreferredHDRFormat(dev)
	} else {
		var err error
		if hdrFmt, err = postResolveColorFormat(hdrFmt); err != nil {
			return nil, err
		}
	}
	ldrFmt := opts.LDRFormat
	if ldrFmt == gpu.FormatUndefined {
		ldrFmt = gpu.FormatRGBA8Unorm
	} else {
		var err error
		if ldrFmt, err = postResolveColorFormat(ldrFmt); err != nil {
			return nil, err
		}
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "render3d.composer"
	}

	baseScope := postChildScope(cx)
	c := &PostComposer{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		label:        label,
		blitLabel:    label + ".blit",
		finalBlitLbl: label + ".final_blit",
		histInitLbl:  label + ".history.init",
		histCopyLbl:  label + ".history.copy",
		histPresLbl:  label + ".history.present",
		width:        opts.Width,
		height:       opts.Height,
		hdrFormat:    hdrFmt,
		ldrFormat:    ldrFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
	}
	if baseScope != nil {
		postRunInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = c.Close()
			})
		})
	}
	return c, nil
}

// Width returns the composer's current render width in pixels.
func (c *PostComposer) Width() uint32 {
	if c == nil {
		return 0
	}
	return c.width
}

// Height returns the composer's current render height in pixels.
func (c *PostComposer) Height() uint32 {
	if c == nil {
		return 0
	}
	return c.height
}

// HDRFormat returns the intermediate HDR ping-pong color format.
func (c *PostComposer) HDRFormat() gpu.TextureFormat {
	if c == nil {
		return gpu.FormatUndefined
	}
	return c.hdrFormat
}

// LDRFormat returns the intermediate LDR ping-pong color format.
func (c *PostComposer) LDRFormat() gpu.TextureFormat {
	if c == nil {
		return gpu.FormatUndefined
	}
	return c.ldrFormat
}

// OutputFormat returns the final swapchain output format used when DstColor is nil.
func (c *PostComposer) OutputFormat() gpu.TextureFormat {
	if c == nil {
		return gpu.FormatUndefined
	}
	return c.outputFormat
}

// Valid reports whether c is open.
func (c *PostComposer) Valid() bool {
	return c != nil && !c.closed
}

// SetGPUTimer attaches an optional [GPUTimer] so [PostComposer.Execute] times each active pass.
func (c *PostComposer) SetGPUTimer(t *GPUTimer) {
	if c != nil {
		c.gpuTimer = t
	}
}

// GPUTimer returns the attached [GPUTimer], or nil.
func (c *PostComposer) GPUTimer() *GPUTimer {
	if c == nil {
		return nil
	}
	return c.gpuTimer
}

// SetFrameCapture attaches an optional [FrameCapture] so [PostComposer.Execute] records each active pass.
func (c *PostComposer) SetFrameCapture(fc *FrameCapture) {
	if c != nil {
		c.capture = fc
	}
}

// FrameCapture returns the attached [FrameCapture], or nil.
func (c *PostComposer) FrameCapture() *FrameCapture {
	if c == nil {
		return nil
	}
	return c.capture
}

// Len returns the number of passes registered in c (both enabled and disabled).
func (c *PostComposer) Len() int {
	if c == nil {
		return 0
	}
	return len(c.passes)
}

// Pass returns the pass at index i, or nil if out of range.
func (c *PostComposer) Pass(i int) PostPass {
	if c == nil || i < 0 || i >= len(c.passes) {
		return nil
	}
	return c.passes[i].pass
}

// Passes returns a shallow copy of the ordered pass slice.
func (c *PostComposer) Passes() []PostPass {
	if c == nil || len(c.passes) == 0 {
		return nil
	}
	out := make([]PostPass, len(c.passes))
	for i := range c.passes {
		out[i] = c.passes[i].pass
	}
	return out
}

// FindPass returns the first registered pass with the given Name, or nil.
func (c *PostComposer) FindPass(name string) PostPass {
	if c == nil {
		return nil
	}
	for i := range c.passes {
		if c.passes[i].pass != nil && c.passes[i].pass.Name() == name {
			return c.passes[i].pass
		}
	}
	return nil
}

// AddPass appends pass to the end of the pipeline.
func (c *PostComposer) AddPass(pass PostPass) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	return c.InsertPass(len(c.passes), pass)
}

// InsertPass inserts pass at index in [0, Len()].
func (c *PostComposer) InsertPass(index int, pass PostPass) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	if pass == nil {
		return fmt.Errorf("%w: cannot add nil PostPass", ErrInvalidPostProcess)
	}
	if index < 0 || index > len(c.passes) {
		return fmt.Errorf("%w: insert index %d out of range [0, %d]", ErrInvalidPostProcess, index, len(c.passes))
	}
	for i := range c.passes {
		if c.passes[i].pass == pass {
			return fmt.Errorf("%w: pass %q is already in PostComposer", ErrInvalidPostProcess, pass.Name())
		}
	}
	if c.dev != nil {
		if err := pass.Resize(c.dev, c.width, c.height); err != nil {
			return err
		}
	}
	c.passes = append(c.passes, composerEntry{})
	copy(c.passes[index+1:], c.passes[index:])
	c.passes[index] = composerEntry{pass: pass, timerLabel: "post." + pass.Name()}
	return nil
}

// RemovePass detaches and returns the pass at index without closing it.
func (c *PostComposer) RemovePass(index int) (PostPass, error) {
	if c == nil || c.closed {
		return nil, fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	if index < 0 || index >= len(c.passes) {
		return nil, fmt.Errorf("%w: remove index %d out of range [0, %d)", ErrInvalidPostProcess, index, len(c.passes))
	}
	removed := c.passes[index].pass
	copy(c.passes[index:], c.passes[index+1:])
	c.passes[len(c.passes)-1] = composerEntry{}
	c.passes = c.passes[:len(c.passes)-1]
	return removed, nil
}

// RemovePassByName detaches and returns the first pass matching name without closing it.
func (c *PostComposer) RemovePassByName(name string) (PostPass, bool) {
	if c == nil || c.closed {
		return nil, false
	}
	for i := range c.passes {
		if c.passes[i].pass != nil && c.passes[i].pass.Name() == name {
			removed, _ := c.RemovePass(i)
			return removed, true
		}
	}
	return nil, false
}

// MovePass moves the pass at index from to index to without allocating.
func (c *PostComposer) MovePass(from, to int) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	n := len(c.passes)
	if from < 0 || from >= n || to < 0 || to >= n {
		return fmt.Errorf("%w: MovePass(%d, %d) out of range [0, %d)", ErrInvalidPostProcess, from, to, n)
	}
	if from == to {
		return nil
	}
	moved := c.passes[from]
	if from < to {
		copy(c.passes[from:to], c.passes[from+1:to+1])
	} else {
		copy(c.passes[to+1:from+1], c.passes[to:from])
	}
	c.passes[to] = moved
	return nil
}

// Clear detaches all passes from c without closing them.
func (c *PostComposer) Clear() {
	if c == nil {
		return
	}
	for i := range c.passes {
		c.passes[i] = composerEntry{}
	}
	c.passes = c.passes[:0]
}

// SetCamera propagates camera projection and clip planes to all camera-aware passes in c.
func (c *PostComposer) SetCamera(cam *scene3d.Camera) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return fmt.Errorf("%w: nil camera", ErrInvalidPostProcess)
	}
	for i := range c.passes {
		if cp, ok := c.passes[i].pass.(postCameraPass); ok {
			if err := cp.ApplyCamera(cam); err != nil {
				return err
			}
		}
	}
	return nil
}

// BeginFrame resets dynamic uniform rings on all passes that support it and releases any
// intermediate targets or bind groups retired during previous frames.
func (c *PostComposer) BeginFrame() {
	if c == nil || c.closed {
		return
	}
	c.frameStarted = true
	_ = c.drainRetired()
	for i := range c.passes {
		if bf, ok := c.passes[i].pass.(postFrameBeginPass); ok {
			bf.BeginFrame()
		}
	}
}

// Resize updates the composer dimensions, retires existing intermediate targets for lazy
// reallocation at the new size, and resizes all registered passes transactionally (if any
// pass fails to resize, prior passes are rolled back and composer dimensions/targets stay intact).
func (c *PostComposer) Resize(dev *gpu.Device, width, height uint32) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = c.dev
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	oldW, oldH := c.width, c.height
	for i := range c.passes {
		if err := c.passes[i].pass.Resize(dev, width, height); err != nil {
			for j := i - 1; j >= 0; j-- {
				_ = c.passes[j].pass.Resize(dev, oldW, oldH)
			}
			return err
		}
	}
	c.dev = dev
	if oldW != width || oldH != height {
		c.width, c.height = width, height
		c.retireTargets()
	}
	return nil
}

func (c *PostComposer) retireTargets() {
	for i := range 2 {
		if c.hdrPing[i] != nil {
			c.retireEntry(composerRetired{rt: c.hdrPing[i], scope: c.hdrPingScope[i], ids: [2]uint64{c.hdrPingTrack[i]}})
			c.hdrPing[i], c.hdrPingScope[i], c.hdrPingTrack[i] = nil, nil, 0
		}
		if c.ldrPing[i] != nil {
			c.retireEntry(composerRetired{rt: c.ldrPing[i], scope: c.ldrPingScope[i], ids: [2]uint64{c.ldrPingTrack[i]}})
			c.ldrPing[i], c.ldrPingScope[i], c.ldrPingTrack[i] = nil, nil, 0
		}
		if c.historyRT[i] != nil {
			c.retireEntry(composerRetired{rt: c.historyRT[i], scope: c.historyScope[i], ids: [2]uint64{c.historyTrack[i]}})
			c.historyRT[i], c.historyScope[i], c.historyTrack[i] = nil, nil, 0
		}
	}
	for i := range c.blitBGs {
		c.retireEntry(composerRetired{group: c.blitBGs[i].group, scope: c.blitBGs[i].scope})
		c.blitBGs[i] = composerBlitBG{}
	}
	c.blitBGs = c.blitBGs[:0]
	c.historyInited = false
	c.historyFormat = gpu.FormatUndefined
}

func (c *PostComposer) retireEntry(r composerRetired) {
	if r.rt == nil && r.group == nil && r.scope == nil {
		return
	}
	if !c.frameStarted {
		// Still defer so Resize between two draws in an unframed encoder doesn't destroy live targets,
		// bounded by draining oldest entries only if many accumulate.
		c.retired = append(c.retired, r)
		if len(c.retired) > 32 {
			drain := len(c.retired) / 2
			for i := range drain {
				c.closeRetired(c.retired[i])
			}
			rem := copy(c.retired, c.retired[drain:])
			for i := rem; i < len(c.retired); i++ {
				c.retired[i] = composerRetired{}
			}
			c.retired = c.retired[:rem]
		}
		return
	}
	c.retired = append(c.retired, r)
}

func (c *PostComposer) closeRetired(r composerRetired) error {
	var err error
	for _, id := range r.ids {
		untrackGPUResource(id)
	}
	if r.group != nil {
		err = errors.Join(err, r.group.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	disposeScope(r.scope)
	return err
}

func (c *PostComposer) drainRetired() error {
	var err error
	for i := range c.retired {
		err = errors.Join(err, c.closeRetired(c.retired[i]))
		c.retired[i] = composerRetired{}
	}
	c.retired = c.retired[:0]
	return err
}

func (c *PostComposer) ensurePingTarget(dev *gpu.Device, hdr bool, slot int) (*gpu.RenderTarget, error) {
	rts := &c.ldrPing
	scopes := &c.ldrPingScope
	tracks := &c.ldrPingTrack
	format := c.ldrFormat
	tag := "ldr"
	if hdr {
		rts = &c.hdrPing
		scopes = &c.hdrPingScope
		tracks = &c.hdrPingTrack
		format = c.hdrFormat
		tag = "hdr"
	}
	if rts[slot] != nil && rts[slot].Valid() && rts[slot].Width == c.width && rts[slot].Height == c.height {
		return rts[slot], nil
	}
	sc := postChildScope(c.baseScope)
	lbl := fmt.Sprintf("%s.%s_ping.%d", c.label, tag, slot)
	var (
		rt      *gpu.RenderTarget
		trackID uint64
		err     error
	)
	postRunInScope(sc, func() {
		rt, err = dev.CreateRenderTarget(sc, gpu.RenderTargetDesc{
			Label:       lbl,
			Width:       c.width,
			Height:      c.height,
			ColorFormat: format,
			Retained:    c.retained,
		})
		if err == nil {
			trackID, _ = trackRenderTargetAttachments(sc, lbl, "post_composer", c.width, c.height, format, gpu.FormatUndefined, 1)
		}
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if rts[slot] != nil {
		c.retireEntry(composerRetired{rt: rts[slot], scope: scopes[slot], ids: [2]uint64{tracks[slot]}})
	}
	rts[slot] = rt
	scopes[slot] = sc
	tracks[slot] = trackID
	return rt, nil
}

func (c *PostComposer) ensureHistoryTargets(dev *gpu.Device, format gpu.TextureFormat) error {
	if format == gpu.FormatUndefined {
		format = c.hdrFormat
	}
	if c.historyRT[0] != nil && c.historyRT[1] != nil &&
		c.historyRT[0].Valid() && c.historyRT[1].Valid() &&
		c.historyRT[0].Width == c.width && c.historyRT[0].Height == c.height &&
		c.historyFormat == format {
		return nil
	}
	var (
		newRT    [2]*gpu.RenderTarget
		newScope [2]*core.Scope
		newTrack [2]uint64
	)
	for i := range 2 {
		sc := postChildScope(c.baseScope)
		lbl := fmt.Sprintf("%s.history.%d", c.label, i)
		var (
			rt      *gpu.RenderTarget
			trackID uint64
			err     error
		)
		postRunInScope(sc, func() {
			rt, err = dev.CreateRenderTarget(sc, gpu.RenderTargetDesc{
				Label:       lbl,
				Width:       c.width,
				Height:      c.height,
				ColorFormat: format,
				Retained:    c.retained,
			})
			if err == nil {
				trackID, _ = trackRenderTargetAttachments(sc, lbl, "post_composer", c.width, c.height, format, gpu.FormatUndefined, 1)
			}
		})
		if err != nil {
			disposeScope(sc)
			for j := range i {
				untrackGPUResource(newTrack[j])
				if newRT[j] != nil {
					_ = newRT[j].Close()
				}
				disposeScope(newScope[j])
			}
			return err
		}
		newRT[i] = rt
		newScope[i] = sc
		newTrack[i] = trackID
	}
	for i := range 2 {
		if c.historyRT[i] != nil {
			c.retireEntry(composerRetired{rt: c.historyRT[i], scope: c.historyScope[i], ids: [2]uint64{c.historyTrack[i]}})
		}
		c.historyRT[i] = newRT[i]
		c.historyScope[i] = newScope[i]
		c.historyTrack[i] = newTrack[i]
	}
	c.historyFormat = format
	c.historyPrevIdx = 0
	c.historyInited = false
	return nil
}

func (c *PostComposer) ensureBlitResources(dev *gpu.Device, dstFmt gpu.TextureFormat, srgbToLinear, encode bool) (*gpu.Pipeline, error) {
	var err error
	if c.blitMod == nil {
		if c.blitMod, err = compileCachedWGSL(composerBlitWGSL); err != nil {
			return nil, fmt.Errorf("render3d: compile composer blit shader: %w", err)
		}
	}
	if !c.blitSamp.Valid() {
		postRunInScope(c.baseScope, func() {
			c.blitSamp, err = dev.CreateSampler(c.baseScope, gpu.SamplerDesc{
				Label:     c.label + ".blit.samp",
				MinFilter: gpu.FilterLinear,
				MagFilter: gpu.FilterLinear,
				AddressU:  gpu.AddressClampToEdge,
				AddressV:  gpu.AddressClampToEdge,
				Retained:  c.retained,
			})
		})
		if err != nil {
			return nil, err
		}
	}
	if !c.blitParams.Valid() {
		postRunInScope(c.baseScope, func() {
			c.blitParams, err = dev.CreateBuffer(c.baseScope, gpu.BufferDesc{
				Label:    c.label + ".blit.params",
				Size:     uint64(len(c.encodeBuf)),
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: c.retained,
			})
			if err == nil {
				c.blitParamsTrack = trackGPUResource(c.baseScope, GPUResource{
					Label: c.label + ".blit.params",
					Kind:  GPUResourceBuffer,
					Bytes: uint64(len(c.encodeBuf)),
				})
			}
		})
		if err != nil {
			return nil, err
		}
	}
	if !c.blitLayout.Valid() {
		postRunInScope(c.baseScope, func() {
			c.blitLayout, err = dev.CreateBindGroupLayoutDesc(c.baseScope, gpu.BindGroupLayoutDesc{
				Label: c.label + ".blit.layout",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				},
			})
		})
		if err != nil {
			return nil, err
		}
	}
	if dstFmt == gpu.FormatUndefined {
		dstFmt = c.outputFormat
	}
	for i := range c.blitPipes {
		if c.blitPipes[i].format == dstFmt && c.blitPipes[i].srgbToLinear == srgbToLinear && c.blitPipes[i].encode == encode && c.blitPipes[i].pipe.Valid() {
			return c.blitPipes[i].pipe, nil
		}
	}
	fragEntry := "fs_blit"
	pipeLabel := c.label + ".blit." + dstFmt.String()
	switch {
	case encode:
		fragEntry = "fs_blit_encode"
		pipeLabel += ".hdrencode"
	case srgbToLinear:
		fragEntry = "fs_blit_srgb_to_linear"
		pipeLabel += ".srgb2lin"
	}
	var (
		pipe    *gpu.Pipeline
		trackID uint64
	)
	postRunInScope(c.baseScope, func() {
		pipe, err = dev.CreatePipeline(c.baseScope, gpu.PipelineDesc{
			Label:       pipeLabel,
			Vertex:      gpu.ShaderStage{Module: c.blitMod, EntryPoint: "vs_blit"},
			Fragment:    gpu.ShaderStage{Module: c.blitMod, EntryPoint: fragEntry},
			Layouts:     []*gpu.BindGroupLayout{c.blitLayout},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    c.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(c.baseScope, pipeLabel, "post_composer")
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range c.blitPipes {
		if c.blitPipes[i].format == dstFmt && c.blitPipes[i].srgbToLinear == srgbToLinear && c.blitPipes[i].encode == encode {
			untrackGPUResource(c.blitPipes[i].trackID)
			c.blitPipes[i] = composerBlitPipe{format: dstFmt, srgbToLinear: srgbToLinear, encode: encode, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	c.blitPipes = append(c.blitPipes, composerBlitPipe{format: dstFmt, srgbToLinear: srgbToLinear, encode: encode, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (c *PostComposer) blitBindGroupFor(dev *gpu.Device, src *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := src.Epoch()
	for i := range c.blitBGs {
		if c.blitBGs[i].src == src && c.blitBGs[i].epoch == epoch && c.blitBGs[i].group.Valid() {
			return c.blitBGs[i].group, nil
		}
	}
	sc := postChildScope(c.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  c.label + ".blit.bg",
			Layout: c.blitLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: src},
				{Binding: 1, Sampler: c.blitSamp},
				{Binding: 2, Buffer: c.blitParams},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if len(c.blitBGs) >= 8 {
		evicted := c.blitBGs[0]
		copy(c.blitBGs, c.blitBGs[1:])
		c.blitBGs[len(c.blitBGs)-1] = composerBlitBG{src: src, epoch: epoch, group: bg, scope: sc}
		c.retireEntry(composerRetired{group: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	c.blitBGs = append(c.blitBGs, composerBlitBG{src: src, epoch: epoch, group: bg, scope: sc})
	return bg, nil
}

func (c *PostComposer) blit(dev *gpu.Device, rec RenderPassRecorder, label string, src, dst *gpu.Texture, dstFmt gpu.TextureFormat) error {
	return c.blitWith(dev, rec, label, src, dst, dstFmt, false)
}

// blitToDst copies the frame's final post output into the destination, encoding it for [PostComposer.encodeCS] when display-referred passes followed the tone map on an HDR destination.
func (c *PostComposer) blitToDst(dev *gpu.Device, rec RenderPassRecorder, label string, src, dst *gpu.Texture, dstFmt gpu.TextureFormat) error {
	return c.blitWith(dev, rec, label, src, dst, dstFmt, c.encodeCS.IsHDR())
}

func (c *PostComposer) blitWith(dev *gpu.Device, rec RenderPassRecorder, label string, src, dst *gpu.Texture, dstFmt gpu.TextureFormat, encode bool) error {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = c.outputFormat
	}
	srcFmt := src.Desc().Format
	srgbToLinear := !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB()
	pipe, err := c.ensureBlitResources(dev, dstFmt, srgbToLinear, encode)
	if err != nil {
		return err
	}
	if encode {
		c.writeEncodeParams(dev, srcFmt)
	}
	bg, err := c.blitBindGroupFor(dev, src)
	if err != nil {
		return err
	}
	c.colorAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: c.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin blit render pass", ErrInvalidPostProcess)
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.Draw(3, 0)
	pass.End()
	return nil
}

func (c *PostComposer) writeEncodeParams(dev *gpu.Device, srcFmt gpu.TextureFormat) {
	n := c.encodeOpts
	var mode, scale float32
	switch c.encodeCS {
	case ColorSpaceHDR10PQ:
		mode, scale = 1, n.PaperWhiteNits/pqMaxLuminanceNits
	case ColorSpaceHDR10HLG:
		peakRatio := n.MaxLuminanceNits / n.PaperWhiteNits
		if !(peakRatio >= 1.0) || isInf32(peakRatio) {
			peakRatio = 1.0
		}
		mode, scale = 2, 1.0/peakRatio
	}
	var decode float32
	if !srcFmt.IsSRGB() {
		decode = 1
	}
	binary.LittleEndian.PutUint32(c.encodeBuf[0:], math.Float32bits(mode))
	binary.LittleEndian.PutUint32(c.encodeBuf[4:], math.Float32bits(scale))
	binary.LittleEndian.PutUint32(c.encodeBuf[8:], math.Float32bits(n.Gamma))
	binary.LittleEndian.PutUint32(c.encodeBuf[12:], math.Float32bits(decode))
	dev.WriteBuffer(c.blitParams, 0, c.encodeBuf[:])
}

// resolveFrameEncode decides whether this frame's SDR post output needs HDR encoding on its way into the destination: an enabled [ToneMapPostPass] resolves [ColorSpaceAuto] to an HDR space for finalFmt, and the chain ends display-referred. [ToneMapPostPass] then tone-maps intermediates to SDR sRGB so FXAA, lens and custom passes see display-encoded values, and only the final write carries the HDR encoding (#4282).
func (c *PostComposer) resolveFrameEncode(dev *gpu.Device, inputs PostFrameInputs, finalFmt gpu.TextureFormat, finalSpace PostColorSpace) {
	c.encodeCS = ColorSpaceAuto
	c.encodeOpts = ToneMapOptions{}
	if finalSpace != PostColorSpaceLDR {
		return
	}
	var tm *ToneMapPostPass
	for i := range c.active {
		if p, ok := c.active[i].pass.(*ToneMapPostPass); ok {
			tm = p
		}
	}
	if tm == nil {
		return
	}
	opts := tm.opts
	if inputs.LinearOutput {
		opts.LinearOutput = true
	}
	n := opts.Normalized()
	if n.OutputColorSpace != ColorSpaceAuto {
		return
	}
	if cs := resolveColorSpaceForTarget(n, dev.SurfaceColorSpace(), finalFmt); cs.IsHDR() {
		c.encodeCS = cs
		c.encodeOpts = n
	}
}

// Apply is a convenience wrapper around [PostComposer.Execute] for callers supplying
// scene color, optional depth, and optional destination texture.
func (c *PostComposer) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, dstColor *gpu.Texture) error {
	return c.Execute(dev, rec, PostFrameInputs{
		SceneColor: srcColor,
		Depth:      depthTex,
		DstColor:   dstColor,
	})
}

func (c *PostComposer) pickPingSlot(useHDR bool, cur *gpu.Texture) int {
	if useHDR {
		if c.hdrPing[0] != nil && cur == c.hdrPing[0].Color {
			return 1
		}
		return 0
	}
	if c.ldrPing[0] != nil && cur == c.ldrPing[0].Color {
		return 1
	}
	return 0
}

func (c *PostComposer) selectCompatiblePingPool(passName string, fc postFormatCapablePass, fallbackFmt gpu.TextureFormat) (bool, error) {
	switch {
	case fallbackFmt == c.hdrFormat:
		return true, nil
	case fallbackFmt == c.ldrFormat:
		return false, nil
	}
	if okHDR, _ := fc.supportsOutputFormat(c.hdrFormat); okHDR {
		return true, nil
	}
	if okLDR, _ := fc.supportsOutputFormat(c.ldrFormat); okLDR {
		return false, nil
	}
	return false, fmt.Errorf("%w: pass %q output format %s is incompatible with composer formats (HDR=%s, LDR=%s)",
		ErrInvalidPostProcess, passName, fallbackFmt, c.hdrFormat, c.ldrFormat)
}

// Execute runs all enabled passes in order, lazily allocating HDR/LDR ping-pong targets
// and previous-frame history only when actually needed, and writing the final stage directly
// into inputs.DstColor (or the swapchain when inputs.DstColor is nil). When an enabled pass
// requests [PostInputPrevColor], PrevColor holds the previous frame's final post-processed
// output (in HDRFormat if the final pass outputs HDR, or LDRFormat if the final pass outputs
// display-referred LDR; cleared to transparent black on frame 0).
func (c *PostComposer) Execute(dev *gpu.Device, rec RenderPassRecorder, inputs PostFrameInputs) error {
	if c == nil || c.closed {
		return fmt.Errorf("%w: post composer is not valid", ErrInvalidPostProcess)
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if inputs.SceneColor == nil || !inputs.SceneColor.Valid() {
		return fmt.Errorf("%w: invalid source color texture", ErrInvalidPostProcess)
	}
	if inputs.Depth != nil && !inputs.Depth.Valid() {
		return fmt.Errorf("%w: invalid depth texture", ErrInvalidPostProcess)
	}
	if inputs.Normals != nil && !inputs.Normals.Valid() {
		return fmt.Errorf("%w: invalid normals texture", ErrInvalidPostProcess)
	}
	if inputs.Velocity != nil && !inputs.Velocity.Valid() {
		return fmt.Errorf("%w: invalid velocity texture", ErrInvalidPostProcess)
	}
	if inputs.AnimeDepth != nil && !inputs.AnimeDepth.Valid() {
		return fmt.Errorf("%w: invalid anime depth texture", ErrInvalidPostProcess)
	}
	if inputs.DstColor != nil && !inputs.DstColor.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
	}
	if err := postCheckInputs(c.width, c.height, inputs.SceneColor, inputs.Depth, inputs.DstColor); err != nil {
		return err
	}
	extraInputs := [3]struct {
		name string
		tex  *gpu.Texture
	}{
		{"normals", inputs.Normals},
		{"velocity", inputs.Velocity},
		{"anime depth", inputs.AnimeDepth},
	}
	for _, in := range extraInputs {
		if in.tex == nil {
			continue
		}
		if d := in.tex.Desc(); d.Width != c.width || d.Height != c.height {
			return fmt.Errorf("%w: %s texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, in.name, d.Width, d.Height, c.width, c.height)
		}
		if inputs.DstColor != nil && inputs.DstColor == in.tex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}
	c.dev = dev

	finalFmt := c.outputFormat
	if inputs.DstColor != nil {
		finalFmt = inputs.DstColor.Desc().Format
	}

	// Collect enabled passes and union required inputs without allocating.
	c.active = c.active[:0]
	var reqMask PostInputMask
	lastColorIdx := -1
	for i := range c.passes {
		entry := c.passes[i]
		p := entry.pass
		if p == nil || !p.Enabled() {
			continue
		}
		c.active = append(c.active, entry)
		reqMask |= p.RequiredInputs()
		if ro, ok := p.(postReadOnlyPass); !ok || !ro.ReadsOnly() {
			lastColorIdx = len(c.active) - 1
		}
	}

	// Determine color space of the final pass output (used to size history format if requested).
	curSpace := PostColorSpaceLDR
	if inputs.SceneColor.Desc().Format.IsFloat() {
		curSpace = PostColorSpaceHDR
	}
	finalSpace := curSpace
	for i := range c.active {
		if sp, ok := c.active[i].pass.(postSpacePass); ok {
			if out := sp.OutputColorSpace(); out != PostColorSpaceInherit {
				finalSpace = out
			}
		}
	}

	c.resolveFrameEncode(dev, inputs, finalFmt, finalSpace)

	// Lazily allocate previous-frame history ONLY if an enabled pass requests PostInputPrevColor.
	needHistory := reqMask&PostInputPrevColor != 0
	var prevTex *gpu.Texture
	if needHistory {
		histFmt := c.ldrFormat
		if finalSpace == PostColorSpaceHDR {
			histFmt = c.hdrFormat
		}
		if err := c.ensureHistoryTargets(dev, histFmt); err != nil {
			return err
		}
		if !c.historyInited {
			// Clear initial history target to transparent black once so frame 0 sees deterministic 0s.
			c.colorAtt[0] = gpu.ColorAttachment{
				Texture:    c.historyRT[c.historyPrevIdx].Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGBA(0x000000, 0),
			}
			clearPass := rec.BeginRenderPass(gpu.RenderPassDesc{
				Label:            c.histInitLbl,
				ColorAttachments: c.colorAtt[:],
			})
			if clearPass != nil {
				clearPass.End()
			}
			c.historyInited = true
		}
		prevTex = c.historyRT[c.historyPrevIdx].Color
	}

	// Fast path: no color-producing pass enabled (0 passes or only read-only passes like AutoExposure).
	if lastColorIdx < 0 {
		for i := range c.active {
			if err := c.runPass(dev, rec, c.active[i], inputs, inputs.SceneColor, nil, finalFmt, prevTex); err != nil {
				return err
			}
		}
		if inputs.DstColor != inputs.SceneColor {
			if err := c.runBlitInstrumented(dev, rec, "post.blit", inputs.SceneColor, inputs.DstColor, finalFmt); err != nil {
				return err
			}
		}
		if needHistory {
			nextIdx := 1 - c.historyPrevIdx
			if err := c.blit(dev, rec, c.histCopyLbl, inputs.SceneColor, c.historyRT[nextIdx].Color, c.historyFormat); err != nil {
				return err
			}
			c.historyPrevIdx = nextIdx
		}
		return nil
	}

	pushDebugGroup(rec, c.label)
	defer popDebugGroup(rec)

	cur := inputs.SceneColor
	space := curSpace

	// When history is requested and final destination cannot be sampled (swapchain nil, lacks
	// TextureSampled, or is hardware sRGB while history stores non-sRGB display-encoded bytes),
	// render the last color pass into historyRT[nextIdx] and blit it to the final destination.
	nextHistIdx := 1 - c.historyPrevIdx
	dstSampleable := inputs.DstColor != nil && inputs.DstColor.Desc().Usage&gpu.TextureSampled != 0
	redirectFinalToHistory := needHistory && (!dstSampleable || (inputs.DstColor.Desc().Format.IsSRGB() && !c.historyFormat.IsSRGB() && !c.historyFormat.IsFloat()))
	hasTrailingReadOnly := lastColorIdx < len(c.active)-1
	// If a ReadsOnly pass follows lastColorIdx and the final destination cannot be sampled
	// (e.g. swapchain nil), route lastColorIdx through a sampleable ping target first and
	// blit to inputs.DstColor after trailing read-only passes finish.
	needsTrailingSampleable := hasTrailingReadOnly && !redirectFinalToHistory && !dstSampleable
	var deferFinalBlit bool
	// preEncode is the display-referred texture blitToDst encoded into the destination, which history must copy instead of the HDR-encoded destination.
	var preEncode *gpu.Texture

	for i := range c.active {
		entry := c.active[i]
		p := entry.pass
		if ro, ok := p.(postReadOnlyPass); ok && ro.ReadsOnly() {
			if err := c.runPass(dev, rec, entry, inputs, cur, nil, finalFmt, prevTex); err != nil {
				return err
			}
			continue
		}

		outSpace := space
		if sp, ok := p.(postSpacePass); ok {
			if s := sp.OutputColorSpace(); s != PostColorSpaceInherit {
				outSpace = s
			}
		}

		isLast := i == lastColorIdx
		var (
			target    *gpu.Texture
			targetFmt gpu.TextureFormat
			needsBlit bool
		)
		if isLast && !needsTrailingSampleable {
			_, isToneMap := p.(*ToneMapPostPass)
			switch {
			case redirectFinalToHistory:
				target = c.historyRT[nextHistIdx].Color
				targetFmt = c.historyFormat
			case c.encodeCS.IsHDR() && !isToneMap:
				// Display-referred output bound for an HDR destination: render into an LDR ping target so blitToDst can encode it.
				slot := c.pickPingSlot(false, cur)
				rt, err := c.ensurePingTarget(dev, false, slot)
				if err != nil {
					return err
				}
				target = rt.Color
				targetFmt = rt.Color.Desc().Format
				needsBlit = true
			default:
				target = inputs.DstColor
				targetFmt = finalFmt
			}
			if fc, ok := p.(postFormatCapablePass); ok {
				if supported, fallbackFmt := fc.supportsOutputFormat(targetFmt); !supported {
					// Pass cannot directly target targetFmt; render into a compatible ping-pong target then blit.
					useHDR, err := c.selectCompatiblePingPool(p.Name(), fc, fallbackFmt)
					if err != nil {
						return err
					}
					slot := c.pickPingSlot(useHDR, cur)
					rt, err := c.ensurePingTarget(dev, useHDR, slot)
					if err != nil {
						return err
					}
					target = rt.Color
					targetFmt = rt.Color.Desc().Format
					needsBlit = true
				}
			}
		} else {
			useHDR := outSpace == PostColorSpaceHDR
			preferredFmt := c.ldrFormat
			if useHDR {
				preferredFmt = c.hdrFormat
			}
			if fc, ok := p.(postFormatCapablePass); ok {
				if supported, fallbackFmt := fc.supportsOutputFormat(preferredFmt); !supported {
					var err error
					useHDR, err = c.selectCompatiblePingPool(p.Name(), fc, fallbackFmt)
					if err != nil {
						return err
					}
				}
			}
			slot := c.pickPingSlot(useHDR, cur)
			rt, err := c.ensurePingTarget(dev, useHDR, slot)
			if err != nil {
				return err
			}
			target = rt.Color
			targetFmt = rt.Color.Desc().Format
			if isLast && needsTrailingSampleable {
				deferFinalBlit = true
			}
		}

		if err := c.runPass(dev, rec, entry, inputs, cur, target, targetFmt, prevTex); err != nil {
			return err
		}
		if needsBlit {
			if redirectFinalToHistory {
				if err := c.blit(dev, rec, c.finalBlitLbl, target, c.historyRT[nextHistIdx].Color, c.historyFormat); err != nil {
					return err
				}
				cur = c.historyRT[nextHistIdx].Color
			} else {
				if err := c.blitToDst(dev, rec, c.finalBlitLbl, target, inputs.DstColor, finalFmt); err != nil {
					return err
				}
				preEncode = target
				cur = inputs.DstColor
			}
		} else {
			cur = target
		}
		space = outSpace
	}

	if deferFinalBlit {
		if err := c.blitToDst(dev, rec, c.finalBlitLbl, cur, inputs.DstColor, finalFmt); err != nil {
			return err
		}
	}

	if needHistory {
		if redirectFinalToHistory {
			if err := c.blitToDst(dev, rec, c.histPresLbl, c.historyRT[nextHistIdx].Color, inputs.DstColor, finalFmt); err != nil {
				return err
			}
		} else {
			// Copy final output into historyRT[nextHistIdx] for the next frame.
			histSrc := inputs.DstColor
			if preEncode != nil && c.encodeCS.IsHDR() {
				histSrc = preEncode
			}
			if err := c.blit(dev, rec, c.histCopyLbl, histSrc, c.historyRT[nextHistIdx].Color, c.historyFormat); err != nil {
				return err
			}
		}
		c.historyPrevIdx = nextHistIdx
	}

	return nil
}

func (c *PostComposer) runPass(
	dev *gpu.Device,
	rec RenderPassRecorder,
	entry composerEntry,
	inputs PostFrameInputs,
	src *gpu.Texture,
	dst *gpu.Texture,
	dstFmt gpu.TextureFormat,
	prevColor *gpu.Texture,
) error {
	p := entry.pass
	passName := entry.timerLabel
	passRec := rec
	if c.gpuTimer != nil {
		c.timedRec = timedPassRecorder{rec: rec, timer: c.gpuTimer, label: passName}
		passRec = &c.timedRec
	}

	shouldDraw := true
	if c.capture != nil && c.capture.Active() {
		c.capture.BeginPass(passName, "post", CapturedTarget{
			Label:       c.label + "." + p.Name(),
			Width:       int(c.width),
			Height:      int(c.height),
			ColorFormat: dstFmt.String(),
			SampleCount: 1,
			LoadColor:   "clear",
		}, dst, false)
		shouldDraw = c.capture.RecordDraw(CapturedDraw{
			ObjectName:    passName,
			Mesh:          "fullscreen_triangle",
			Material:      passName,
			Shader:        passName,
			PipelineKey:   passName + ":" + dstFmt.String(),
			BlendState:    "opaque",
			DepthState:    "disabled",
			InstanceCount: 1,
			Triangles:     1,
			Vertices:      3,
		})
	}

	dt := inputs.DeltaTime
	if dt == 0 {
		dt = inputs.Camera.DeltaTime
	}
	frameIdx := inputs.FrameIndex
	if frameIdx == 0 {
		frameIdx = inputs.Camera.FrameIndex
	}

	c.ctx = PostContext{
		Device:       dev,
		SrcColor:     src,
		DstColor:     dst,
		SceneColor:   inputs.SceneColor,
		Depth:        inputs.Depth,
		Normals:      inputs.Normals,
		Velocity:     inputs.Velocity,
		PrevColor:    prevColor,
		AnimeDepth:   inputs.AnimeDepth,
		Camera:       inputs.Camera,
		Width:        c.width,
		Height:       c.height,
		OutputFormat: dstFmt,
		LinearOutput: inputs.LinearOutput,
		DeltaTime:    dt,
		FrameIndex:   frameIdx,
		Timer:        c.gpuTimer,
		Capture:      c.capture,
		intermediate: dst != inputs.DstColor,
	}
	c.ctx.Camera.DeltaTime = dt
	c.ctx.Camera.FrameIndex = frameIdx

	var err error
	if shouldDraw {
		err = p.Execute(passRec, &c.ctx)
	}
	if c.capture != nil && c.capture.Active() {
		c.capture.EndPass()
	}
	return err
}

func (c *PostComposer) runBlitInstrumented(dev *gpu.Device, rec RenderPassRecorder, passName string, src, dst *gpu.Texture, dstFmt gpu.TextureFormat) error {
	passRec := rec
	if c.gpuTimer != nil {
		c.timedRec = timedPassRecorder{rec: rec, timer: c.gpuTimer, label: passName}
		passRec = &c.timedRec
	}
	shouldDraw := true
	if c.capture != nil && c.capture.Active() {
		c.capture.BeginPass(passName, "post", CapturedTarget{
			Label:       c.blitLabel,
			Width:       int(c.width),
			Height:      int(c.height),
			ColorFormat: dstFmt.String(),
			SampleCount: 1,
			LoadColor:   "clear",
		}, dst, false)
		shouldDraw = c.capture.RecordDraw(CapturedDraw{
			ObjectName:    "fullscreen_blit",
			Mesh:          "fullscreen_triangle",
			Material:      passName,
			Shader:        passName,
			PipelineKey:   passName + ":" + dstFmt.String(),
			BlendState:    "opaque",
			DepthState:    "disabled",
			InstanceCount: 1,
			Triangles:     1,
			Vertices:      3,
		})
	}
	var err error
	if shouldDraw {
		err = c.blit(dev, passRec, c.blitLabel, src, dst, dstFmt)
	}
	if c.capture != nil && c.capture.Active() {
		c.capture.EndPass()
	}
	return err
}

// Close releases all GPU resources owned by c and closes every registered pass.
// Safe to call on nil or more than once.
func (c *PostComposer) Close() error {
	if c == nil || c.closed {
		return nil
	}
	c.closed = true
	var err error
	for i := range c.passes {
		if c.passes[i].pass != nil {
			err = errors.Join(err, c.passes[i].pass.Close())
		}
	}
	c.passes = nil
	c.active = nil
	err = errors.Join(err, c.drainRetired())
	for i := range 2 {
		untrackGPUResource(c.hdrPingTrack[i])
		untrackGPUResource(c.ldrPingTrack[i])
		untrackGPUResource(c.historyTrack[i])
		c.hdrPingTrack[i], c.ldrPingTrack[i], c.historyTrack[i] = 0, 0, 0
		if c.hdrPing[i] != nil {
			err = errors.Join(err, c.hdrPing[i].Close())
			c.hdrPing[i] = nil
		}
		disposeScope(c.hdrPingScope[i])
		c.hdrPingScope[i] = nil
		if c.ldrPing[i] != nil {
			err = errors.Join(err, c.ldrPing[i].Close())
			c.ldrPing[i] = nil
		}
		disposeScope(c.ldrPingScope[i])
		c.ldrPingScope[i] = nil
		if c.historyRT[i] != nil {
			err = errors.Join(err, c.historyRT[i].Close())
			c.historyRT[i] = nil
		}
		disposeScope(c.historyScope[i])
		c.historyScope[i] = nil
	}
	for i := range c.blitBGs {
		if c.blitBGs[i].group != nil {
			err = errors.Join(err, c.blitBGs[i].group.Close())
		}
		disposeScope(c.blitBGs[i].scope)
	}
	c.blitBGs = nil
	for i := range c.blitPipes {
		untrackGPUResource(c.blitPipes[i].trackID)
		if c.blitPipes[i].pipe != nil {
			err = errors.Join(err, c.blitPipes[i].pipe.Close())
		}
	}
	c.blitPipes = nil
	untrackGPUResource(c.blitParamsTrack)
	c.blitParamsTrack = 0
	if c.blitParams != nil {
		err = errors.Join(err, c.blitParams.Close())
		c.blitParams = nil
	}
	if c.blitLayout != nil {
		err = errors.Join(err, c.blitLayout.Close())
		c.blitLayout = nil
	}
	if c.blitSamp != nil {
		err = errors.Join(err, c.blitSamp.Close())
		c.blitSamp = nil
	}
	disposeScope(c.baseScope)
	c.baseScope = nil
	return err
}

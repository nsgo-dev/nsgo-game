package render3d

import (
	"encoding"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// MaxGPGPUStorageBuffers is the portable per-compute-stage storage buffer
	// limit enforced across WebGPU (default maxStorageBuffersPerShaderStage),
	// Direct3D 11 cs_5_0 (8 UAVs), and OpenGL 4.3 (minimum 8 SSBOs).
	MaxGPGPUStorageBuffers = 8

	// MaxGPGPUStorageTextures is the portable per-compute-stage storage texture
	// limit matching WebGPU's default maxStorageTexturesPerShaderStage.
	MaxGPGPUStorageTextures = 4

	// MaxGPGPUBindingsPerPass is the maximum number of @group(0) bindings
	// supported on a single ComputePass (one parity bit per binding in the
	// bind-group cache key).
	MaxGPGPUBindingsPerPass = 64

	gpgpuDefaultMaxWorkgroupDim = 65535
)

// ErrInvalidGPGPU is wrapped by every validation or lifecycle error returned by
// [NewGPGPURunner], [GPGPURunner], and [ComputePass].
var ErrInvalidGPGPU = errors.New("render3d: invalid gpgpu configuration")

// GPGPUFullscreenVertexWGSL is the bufferless fullscreen-triangle vertex shader
// automatically prepended to a [ComputePassDesc.FragmentWGSL] source when it
// declares no @vertex entry point.
//
// Fragment shaders paired with this vertex stage receive GPGPUVertexOut:
//   - @builtin(position) clip: vec4<f32>
//   - @location(0) uv: vec2<f32> in [0, 1]^2 (top-left origin matching texture UV)
const GPGPUFullscreenVertexWGSL = `struct GPGPUVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn gpgpu_vs_main(@builtin(vertex_index) vid: u32) -> GPGPUVertexOut {
	var out: GPGPUVertexOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
`

// GPGPUVariableKind identifies the backing GPU resource kind of a named
// [GPGPURunner] simulation variable.
type GPGPUVariableKind uint8

const (
	// GPGPUVarBuffer is a storage buffer variable (single or ping-pong pair).
	GPGPUVarBuffer GPGPUVariableKind = iota
	// GPGPUVarTexture2D is a 2D float or RGBA8 texture variable (single or
	// ping-pong pair), usable from compute passes and 2D fragment-shader
	// ping-pong fallbacks.
	GPGPUVarTexture2D
	// GPGPUVarTexture3D is a 3D volume variable backed by 256-byte-row-aligned
	// ping-pong storage buffers and a sampleable gpu.Dim3D GPUTexture synced via
	// Encoder.CopyBufferToTexture (nsgo-dev/nsgo#5317).
	GPGPUVarTexture3D
)

// String returns the canonical lowercase name of k.
func (k GPGPUVariableKind) String() string {
	switch k {
	case GPGPUVarBuffer:
		return "buffer"
	case GPGPUVarTexture2D:
		return "texture2d"
	case GPGPUVarTexture3D:
		return "texture3d"
	default:
		return fmt.Sprintf("GPGPUVariableKind(%d)", k)
	}
}

// Valid reports whether k is a recognized variable kind.
func (k GPGPUVariableKind) Valid() bool {
	return k <= GPGPUVarTexture3D
}

// GPGPUBindingAccess describes how a [ComputePass] binds a named variable,
// uniform block, or sampler at a @group(0) @binding slot.
type GPGPUBindingAccess uint8

const (
	// GPGPUBindUniform binds a declared [GPGPUUniformDesc] as gpu.BindingUniform.
	GPGPUBindUniform GPGPUBindingAccess = iota
	// GPGPUBindRead reads the current ping-pong slot of a variable:
	//   - GPGPUVarBuffer / GPGPUVarTexture3D: gpu.BindingStorageRead
	//   - GPGPUVarTexture2D: gpu.BindingTexture (texture_2d<f32>)
	GPGPUBindRead
	// GPGPUBindWrite writes the next ping-pong slot (or slot 0 if SingleBuffered)
	// and flips the ping-pong index when the pass finishes:
	//   - GPGPUVarBuffer: gpu.BindingStorage
	//   - GPGPUVarTexture2D: gpu.BindingStorageTexture on compute passes, or a
	//     render-pass ColorAttachment (@location(0..N)) on fragment fallbacks
	//   - GPGPUVarTexture3D: gpu.BindingStorage followed by CopyBufferToTexture
	//     into the sampleable Dim3D GPUTexture
	GPGPUBindWrite
	// GPGPUBindReadWrite binds a GPGPUVarBuffer's current slot as
	// gpu.BindingStorage for in-place read-modify-write without swapping slots.
	GPGPUBindReadWrite
	// GPGPUBindSampledTexture binds a GPGPUVarTexture2D (current slot) or
	// GPGPUVarTexture3D (synced Dim3D texture) as gpu.BindingTexture.
	GPGPUBindSampledTexture
	// GPGPUBindSampler binds a gpu.BindingSampler. When Name refers to a texture
	// variable, that variable's sampler is bound; when Name is empty, the
	// runner's default linear-clamp sampler is bound.
	GPGPUBindSampler
)

// String returns the canonical lowercase name of a.
func (a GPGPUBindingAccess) String() string {
	switch a {
	case GPGPUBindUniform:
		return "uniform"
	case GPGPUBindRead:
		return "read"
	case GPGPUBindWrite:
		return "write"
	case GPGPUBindReadWrite:
		return "read_write"
	case GPGPUBindSampledTexture:
		return "sampled_texture"
	case GPGPUBindSampler:
		return "sampler"
	default:
		return fmt.Sprintf("GPGPUBindingAccess(%d)", a)
	}
}

// Valid reports whether a is a recognized binding access mode.
func (a GPGPUBindingAccess) Valid() bool {
	return a <= GPGPUBindSampler
}

// GPGPUVariableDesc declares one named GPU simulation variable owned by a
// [GPGPURunner].
type GPGPUVariableDesc struct {
	// Name uniquely identifies the variable within the runner.
	Name string
	// Kind selects storage buffer, 2D texture, or 3D volume storage.
	Kind GPGPUVariableKind

	// Size is the byte capacity for GPGPUVarBuffer. When zero and InitialData is
	// non-empty, len(InitialData) is used. Allocated sizes are padded up to a
	// 4-byte multiple as WebGPU requires for storage buffers.
	Size uint64
	// ExtraUsage adds optional buffer usage flags (such as gpu.UsageVertex,
	// gpu.UsageIndex, or gpu.UsageIndirect) to a GPGPUVarBuffer alongside
	// UsageStorage | UsageCopyDst | UsageCopySrc.
	ExtraUsage gpu.BufferUsage

	// Width, Height, and Depth specify texture dimensions in texels. Width and
	// Height are required for GPGPUVarTexture2D and GPGPUVarTexture3D; Depth is
	// required (> 0) for GPGPUVarTexture3D.
	Width  uint32
	Height uint32
	Depth  uint32

	// Format selects the texel format for GPGPUVarTexture2D and
	// GPGPUVarTexture3D. Supported formats are FormatRGBA16Float (default when
	// FormatUndefined), FormatRGBA32Float, FormatR32Float, and FormatRGBA8Unorm.
	Format gpu.TextureFormat

	// Sampler configures an optional GPUSampler associated with a texture
	// variable when referenced by GPGPUBindSampler. Nil uses the runner's
	// default SamplerLinearClamp() sampler.
	Sampler *SamplerOptions

	// SingleBuffered allocates one buffer or texture instead of a double-buffered
	// ping-pong pair.
	SingleBuffered bool

	// InitialData optionally populates slot 0 on creation. For GPGPUVarTexture2D
	// it must be tightly packed (Width * Height * bpp bytes). For
	// GPGPUVarTexture3D it may be either tightly packed (Width * Height * Depth *
	// bpp) or 256-byte-row-aligned (alignUp256(Width * bpp) * Height * Depth).
	InitialData []byte
}

// GPGPUUniformDesc declares one named uniform block owned by a [GPGPURunner].
type GPGPUUniformDesc struct {
	// Name uniquely identifies the uniform block within the runner.
	Name string
	// Size is the uniform block byte size. When zero and InitialData is
	// non-empty, len(InitialData) is used. The allocated GPU buffer is rounded up
	// to a 16-byte multiple for std140/WGSL compatibility.
	Size uint64
	// InitialData optionally initializes the uniform block bytes on creation.
	InitialData []byte
}

// GPGPUBinding connects one @group(0) @binding slot of a [ComputePass] to a
// declared variable, uniform block, or sampler.
type GPGPUBinding struct {
	Binding uint32
	Name    string
	Access  GPGPUBindingAccess
}

// ComputePassDesc declares one simulation stage inside a [GPGPURunner].
type ComputePassDesc struct {
	// Name uniquely identifies the pass within the runner and is referenced by
	// other passes' Dependencies.
	Name string

	// WGSL is the compute shader source. Required when running on the compute
	// path; may be omitted when ForceFragmentFallback is true and FragmentWGSL is
	// provided.
	WGSL string
	// EntryPoint names the @compute function in WGSL (defaults to "cs_main").
	EntryPoint string
	// WorkgroupSize declares the @workgroup_size(x, y, z) used to auto-derive
	// workgroup dispatch counts when Dispatch is zero. Zero components default to
	// [8, 8, 1] for 2D texture targets, [4, 4, 4] for 3D volume targets, or
	// [64, 1, 1] for buffer targets.
	WorkgroupSize [3]uint32
	// Dispatch explicitly sets the (x, y, z) workgroup counts passed to
	// ComputePass.Dispatch. When all zero, counts are derived automatically from
	// the first written texture/volume variable's dimensions and WorkgroupSize
	// (and updated automatically on Resize). For buffer-only passes, Dispatch[0]
	// must be positive (zero Y/Z default to 1).
	Dispatch [3]uint32

	// Bindings lists the @group(0) resource bindings for this pass.
	Bindings []GPGPUBinding

	// Dependencies lists names of passes in the same runner that must execute
	// before this pass in every Step.
	Dependencies []string

	// FragmentWGSL provides an optional 2D fragment-shader fallback (Three.js
	// GPUComputationRenderer style) used when !dev.SupportsCompute() or when
	// GPGPURunnerDesc.ForceFragmentFallback is true. If FragmentWGSL declares no
	// @vertex function, [GPGPUFullscreenVertexWGSL] is prepended automatically.
	FragmentWGSL string
	// FragmentEntry names the @fragment entry point in FragmentWGSL (defaults to
	// "fs_main").
	FragmentEntry string
	// VertexEntry names the @vertex entry point in FragmentWGSL. When empty,
	// defaults to "gpgpu_vs_main" if [GPGPUFullscreenVertexWGSL] was prepended,
	// or "vs_main" if FragmentWGSL declares its own @vertex function.
	VertexEntry string
	// FragmentBindings optionally overrides Bindings on the fragment fallback
	// path. When empty, Bindings is reused directly with GPGPUBindWrite entries
	// routed to render-pass ColorAttachments (@location(0..N)) instead of
	// @group(0).
	FragmentBindings []GPGPUBinding
}

// GPGPURunnerDesc configures [NewGPGPURunner].
type GPGPURunnerDesc struct {
	// Label prefixes debug labels on GPU buffers, textures, pipelines, and
	// render3d.Resources() entries.
	Label string
	// Variables lists all named storage buffers, 2D textures, and 3D volumes
	// managed by the runner.
	Variables []GPGPUVariableDesc
	// Uniforms lists all named typed uniform blocks managed by the runner.
	Uniforms []GPGPUUniformDesc
	// Passes lists the compute/fragment stages to validate, topologically sort,
	// and execute in each Step.
	Passes []ComputePassDesc
	// ForceFragmentFallback forces the 2D fragment-shader ping-pong fallback path
	// even when dev.SupportsCompute() is true, enabling deterministic testing of
	// WebGL 2 / GLES 3.0 fallback shaders on compute-capable devices.
	ForceFragmentFallback bool
	// Retained opts allocated GPU buffers, textures, samplers, layouts, and
	// pipelines into automatic restoration across GPU device loss.
	Retained bool
}

type gpgpuUniform struct {
	name    string
	size    uint64 // 16-byte aligned buffer size
	buf     *gpu.Buffer
	trackID uint64
	scratch []byte
	dirty   bool
}

type gpgpuVariable struct {
	name           string
	kind           GPGPUVariableKind
	singleBuffered bool

	// Buffer state (GPGPUVarBuffer and GPGPUVarTexture3D backing storage buffers).
	bufSize    uint64
	extraUsage gpu.BufferUsage
	buf        [2]*gpu.Buffer
	bufTrackID [2]uint64
	cur        int // active slot (0 or 1); always 0 when singleBuffered

	// Texture state (GPGPUVarTexture2D and GPGPUVarTexture3D).
	width       uint32
	height      uint32
	depth       uint32
	format      gpu.TextureFormat
	bpp         uint32
	bytesPerRow uint32 // 256-byte aligned row stride for GPGPUVarTexture3D staging buffers

	tex2D        [2]*gpu.Texture
	tex2DTrackID [2]uint64
	gpuTex2D     [2]*GPUTexture

	tex3D        *gpu.Texture
	tex3DTrackID uint64
	gpuTex3D     *GPUTexture

	samplerOpts *SamplerOptions
	sampler     *GPUSampler
}

func (v *gpgpuVariable) readSlot() int {
	return v.cur
}

func (v *gpgpuVariable) writeSlot() int {
	if v.singleBuffered {
		return 0
	}
	return 1 - v.cur
}

func (v *gpgpuVariable) flip() {
	if !v.singleBuffered {
		v.cur = 1 - v.cur
	}
}

type gpgpuCachedBG struct {
	key uint64
	bg  *gpu.BindGroup
}

// ComputePass is one compiled simulation pass owned by a [GPGPURunner].
type ComputePass struct {
	runner *GPGPURunner
	name   string
	deps   []string

	fragmentMode  bool
	workgroupSize [3]uint32
	dispatch      [3]uint32
	autoDispatch  bool
	autoTargetVar *gpgpuVariable

	// Active bindings used for @group(0) bind group creation.
	groupBindings []GPGPUBinding
	// Variables written by this pass (in declaration order; also color attachment
	// order in fragment fallback mode).
	writeVars []*gpgpuVariable
	// 3D volume variables written by this pass that require CopyBufferToTexture
	// after dispatch.
	writeVolumes []*gpgpuVariable

	layout      *gpu.BindGroupLayout
	computePipe *gpu.ComputePipeline
	renderPipe  *gpu.Pipeline
	bgCache     []gpgpuCachedBG
}

// Name returns the unique name of p.
func (p *ComputePass) Name() string {
	if p == nil {
		return ""
	}
	return p.name
}

// Dependencies returns a copy of p's declared pass dependency names.
func (p *ComputePass) Dependencies() []string {
	if p == nil || len(p.deps) == 0 {
		return nil
	}
	return slices.Clone(p.deps)
}

// WorkgroupSize returns the compute workgroup size (x, y, z) configured for p.
func (p *ComputePass) WorkgroupSize() [3]uint32 {
	if p == nil {
		return [3]uint32{}
	}
	return p.workgroupSize
}

// DispatchSize returns the active (x, y, z) workgroup dispatch counts for p.
// Returns zeroes when p executes on the 2D fragment-shader fallback path.
func (p *ComputePass) DispatchSize() [3]uint32 {
	if p == nil || p.fragmentMode {
		return [3]uint32{}
	}
	return p.dispatch
}

// SetDispatchSize overrides p's (x, y, z) workgroup dispatch counts on the
// compute path and disables automatic Resize-driven dispatch recomputation for
// p. Returns an error wrapping [ErrInvalidGPGPU] when closed, on the fragment
// fallback path, or when any count is zero or exceeds
// Limits.MaxComputeWorkgroupsPerDim.
func (p *ComputePass) SetDispatchSize(x, y, z uint32) error {
	if p == nil || p.runner == nil || p.runner.closed {
		return fmt.Errorf("%w: compute pass is closed", ErrInvalidGPGPU)
	}
	if p.fragmentMode {
		return fmt.Errorf("%w: pass %q runs on fragment fallback and does not use compute dispatch counts", ErrInvalidGPGPU, p.name)
	}
	if err := p.runner.validateDispatch(p.name, [3]uint32{x, y, z}); err != nil {
		return err
	}
	p.dispatch = [3]uint32{x, y, z}
	p.autoDispatch = false
	return nil
}

// UsesFragmentFallback reports whether p runs as a 2D fullscreen fragment
// render pass rather than a compute shader pass.
func (p *ComputePass) UsesFragmentFallback() bool {
	return p != nil && p.fragmentMode
}

// GPGPURunner orchestrates named ping-pong storage buffers, float 2D textures,
// 3D volumes, typed uniform blocks, and dependency-ordered compute (or 2D
// fragment-shader fallback) passes on an NSGo [gpu.Device].
//
// All allocated GPU buffers and textures are tracked in [Resources] under owner
// "gpgpu", updated cleanly on [GPGPURunner.Resize], and released idempotently
// on [GPGPURunner.Close] or scope disposal.
//
// Use GPGPURunner from the engine goroutine, like the [gpu.Device] it came from.
type GPGPURunner struct {
	cx       *core.Scope
	dev      *gpu.Device
	label    string
	retained bool

	fragmentMode        bool
	maxWorkgroupsPerDim uint32
	stepIndex           uint64
	closed              bool

	defaultSampler *GPUSampler

	vars      []*gpgpuVariable
	varByName map[string]*gpgpuVariable

	uniforms      []*gpgpuUniform
	uniformByName map[string]*gpgpuUniform

	passes     []*ComputePass // stored in resolved topological execution order
	passByName map[string]*ComputePass
}

// NewGPGPURunner validates desc, resolves pass dependencies in deterministic
// topological order, allocates ping-pong buffers/textures and uniform buffers
// tracked in [Resources], compiles compute (or 2D fragment-fallback) pipelines,
// and returns a ready [GPGPURunner] scoped to cx.
//
// When !dev.SupportsCompute() or desc.ForceFragmentFallback is true, every pass
// must provide FragmentWGSL and every referenced variable must be a
// [GPGPUVarTexture2D].
func NewGPGPURunner(cx *core.Scope, dev *gpu.Device, desc GPGPURunnerDesc) (*GPGPURunner, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if len(desc.Passes) == 0 {
		return nil, fmt.Errorf("%w: at least one pass is required", ErrInvalidGPGPU)
	}

	label := desc.Label
	if label == "" {
		label = "render3d.gpgpu"
	}

	fragmentMode := desc.ForceFragmentFallback || !dev.SupportsCompute()
	if !fragmentMode {
		caps := dev.Capabilities()
		if !caps.Features.StorageBuffers {
			return nil, gpu.Error{Code: gpu.ErrUnsupported, Message: "render3d: gpgpu compute requires storage buffer support"}
		}
	}

	maxWG := dev.Limits().MaxComputeWorkgroupsPerDim
	if maxWG == 0 {
		maxWG = gpgpuDefaultMaxWorkgroupDim
	}

	r := &GPGPURunner{
		cx:                  cx,
		dev:                 dev,
		label:               label,
		retained:            desc.Retained,
		fragmentMode:        fragmentMode,
		maxWorkgroupsPerDim: maxWG,
		varByName:           make(map[string]*gpgpuVariable, len(desc.Variables)),
		uniformByName:       make(map[string]*gpgpuUniform, len(desc.Uniforms)),
		passByName:          make(map[string]*ComputePass, len(desc.Passes)),
	}

	cleanup := func(err error) (*GPGPURunner, error) {
		_ = r.Close()
		return nil, err
	}

	// 1. Validate variables and uniform names for duplicates and mode constraints
	// before allocating any GPU resources.
	if err := r.validateAndCreateResources(desc); err != nil {
		return cleanup(err)
	}

	// 2. Validate pass graph and compute deterministic topological order.
	order, err := topoSortComputePasses(desc.Passes)
	if err != nil {
		return cleanup(err)
	}

	// 3. Validate and compile each pass in resolved execution order.
	r.passes = make([]*ComputePass, 0, len(order))
	for _, idx := range order {
		p, err := r.buildPass(desc.Passes[idx])
		if err != nil {
			return cleanup(err)
		}
		r.passes = append(r.passes, p)
		r.passByName[p.name] = p
	}

	return r, nil
}

func (r *GPGPURunner) validateAndCreateResources(desc GPGPURunnerDesc) error {
	dev, cx := r.dev, r.cx
	limits := dev.Limits()
	caps := dev.Capabilities()

	// Create default linear-clamp sampler lazily only if needed, or eagerly when
	// any pass/variable uses a sampler. Creating it upfront is cheap (zero memory
	// bytes in Resources) and avoids error paths during pass construction.
	needDefaultSampler := false
	for _, p := range desc.Passes {
		for _, b := range p.Bindings {
			if b.Access == GPGPUBindSampler && b.Name == "" {
				needDefaultSampler = true
			}
		}
		for _, b := range p.FragmentBindings {
			if b.Access == GPGPUBindSampler && b.Name == "" {
				needDefaultSampler = true
			}
		}
	}
	for _, v := range desc.Variables {
		if (v.Kind == GPGPUVarTexture2D || v.Kind == GPGPUVarTexture3D) && v.Sampler == nil {
			needDefaultSampler = true
		}
	}
	if needDefaultSampler {
		sOpts := SamplerLinearClamp()
		sOpts.Label = r.label + ".default_sampler"
		sOpts.Retained = r.retained
		samp, err := NewGPUSampler(cx, dev, sOpts)
		if err != nil {
			return err
		}
		r.defaultSampler = samp
	}

	// Validate & allocate uniforms.
	for _, ud := range desc.Uniforms {
		if ud.Name == "" {
			return fmt.Errorf("%w: uniform name must not be empty", ErrInvalidGPGPU)
		}
		if _, dup := r.uniformByName[ud.Name]; dup {
			return fmt.Errorf("%w: duplicate uniform name %q", ErrInvalidGPGPU, ud.Name)
		}
		rawSize := ud.Size
		if rawSize == 0 {
			rawSize = uint64(len(ud.InitialData))
		}
		if rawSize == 0 {
			return fmt.Errorf("%w: uniform %q size must be positive", ErrInvalidGPGPU, ud.Name)
		}
		alignedSize := gpgpuAlignUpU64(rawSize, 16)
		if limits.MaxUniformBufferSize > 0 && alignedSize > limits.MaxUniformBufferSize {
			return fmt.Errorf("%w: uniform %q aligned size %d exceeds MaxUniformBufferSize %d", ErrInvalidGPGPU, ud.Name, alignedSize, limits.MaxUniformBufferSize)
		}
		if uint64(len(ud.InitialData)) > alignedSize {
			return fmt.Errorf("%w: uniform %q InitialData (%d bytes) exceeds aligned size %d", ErrInvalidGPGPU, ud.Name, len(ud.InitialData), alignedSize)
		}

		scratch := make([]byte, alignedSize)
		copy(scratch, ud.InitialData)
		uLabel := fmt.Sprintf("%s.uniform.%s", r.label, ud.Name)
		buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    uLabel,
			Size:     alignedSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     scratch,
			Retained: r.retained,
		})
		if err != nil {
			return err
		}
		tid := trackGPUResource(cx, GPUResource{
			Label: uLabel,
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: "gpgpu",
		})
		u := &gpgpuUniform{
			name:    ud.Name,
			size:    alignedSize,
			buf:     buf,
			trackID: tid,
			scratch: scratch,
		}
		r.uniforms = append(r.uniforms, u)
		r.uniformByName[ud.Name] = u
	}

	// Validate & allocate variables.
	for _, vd := range desc.Variables {
		if vd.Name == "" {
			return fmt.Errorf("%w: variable name must not be empty", ErrInvalidGPGPU)
		}
		if _, dup := r.varByName[vd.Name]; dup {
			return fmt.Errorf("%w: duplicate variable name %q", ErrInvalidGPGPU, vd.Name)
		}
		if !vd.Kind.Valid() {
			return fmt.Errorf("%w: variable %q has invalid kind %s", ErrInvalidGPGPU, vd.Name, vd.Kind)
		}
		if r.fragmentMode && vd.Kind != GPGPUVarTexture2D {
			return fmt.Errorf("%w: variable %q of kind %s is not supported in 2D fragment fallback mode (only GPGPUVarTexture2D is supported)", ErrInvalidGPGPU, vd.Name, vd.Kind)
		}

		v := &gpgpuVariable{
			name:           vd.Name,
			kind:           vd.Kind,
			singleBuffered: vd.SingleBuffered,
			extraUsage:     vd.ExtraUsage,
		}

		switch vd.Kind {
		case GPGPUVarBuffer:
			rawSize := vd.Size
			if rawSize == 0 {
				rawSize = uint64(len(vd.InitialData))
			}
			if rawSize == 0 {
				return fmt.Errorf("%w: buffer variable %q size must be positive", ErrInvalidGPGPU, vd.Name)
			}
			allocSize := gpgpuAlignUpU64(rawSize, 4)
			if limits.MaxBufferSize > 0 && allocSize > limits.MaxBufferSize {
				return fmt.Errorf("%w: buffer variable %q size %d exceeds MaxBufferSize %d", ErrInvalidGPGPU, vd.Name, allocSize, limits.MaxBufferSize)
			}
			if limits.MaxStorageBufferBindingSize > 0 && allocSize > limits.MaxStorageBufferBindingSize {
				return fmt.Errorf("%w: buffer variable %q size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPGPU, vd.Name, allocSize, limits.MaxStorageBufferBindingSize)
			}
			if uint64(len(vd.InitialData)) > allocSize {
				return fmt.Errorf("%w: buffer variable %q InitialData (%d bytes) exceeds size %d", ErrInvalidGPGPU, vd.Name, len(vd.InitialData), allocSize)
			}
			v.bufSize = allocSize
			usage := gpu.UsageStorage | gpu.UsageCopyDst | gpu.UsageCopySrc | vd.ExtraUsage
			slots := 2
			if v.singleBuffered {
				slots = 1
			}
			for s := range slots {
				var initData []byte
				if s == 0 && len(vd.InitialData) > 0 {
					if uint64(len(vd.InitialData)) == allocSize {
						initData = vd.InitialData
					} else {
						initData = make([]byte, allocSize)
						copy(initData, vd.InitialData)
					}
				}
				bLabel := fmt.Sprintf("%s.buf.%s[%d]", r.label, vd.Name, s)
				b, err := dev.CreateBuffer(cx, gpu.BufferDesc{
					Label:    bLabel,
					Size:     allocSize,
					Usage:    usage,
					Data:     initData,
					Retained: r.retained,
				})
				if err != nil {
					r.vars = append(r.vars, v)
					return err
				}
				v.buf[s] = b
				v.bufTrackID[s] = trackGPUResource(cx, GPUResource{
					Label: bLabel,
					Kind:  GPUResourceBuffer,
					Bytes: b.Size(),
					Owner: "gpgpu",
				})
			}

		case GPGPUVarTexture2D:
			if vd.Width == 0 || vd.Height == 0 {
				return fmt.Errorf("%w: 2D texture variable %q dimensions %dx%d must be positive", ErrInvalidGPGPU, vd.Name, vd.Width, vd.Height)
			}
			if limits.MaxTextureDimension2D > 0 && (vd.Width > limits.MaxTextureDimension2D || vd.Height > limits.MaxTextureDimension2D) {
				return fmt.Errorf("%w: 2D texture variable %q dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidGPGPU, vd.Name, vd.Width, vd.Height, limits.MaxTextureDimension2D)
			}
			format, bpp, err := resolveGPGPUTextureFormat(dev, vd.Name, vd.Format)
			if err != nil {
				return err
			}
			if !r.fragmentMode && !caps.Features.StorageTextures {
				return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: 2D storage texture variable %q requires Features.StorageTextures", vd.Name)}
			}
			tightBytes := uint64(vd.Width) * uint64(vd.Height) * uint64(bpp)
			if len(vd.InitialData) > 0 && uint64(len(vd.InitialData)) != tightBytes {
				return fmt.Errorf("%w: 2D texture variable %q InitialData has %d bytes, want %d (%dx%d x %d B/texel)", ErrInvalidGPGPU, vd.Name, len(vd.InitialData), tightBytes, vd.Width, vd.Height, bpp)
			}

			v.width = vd.Width
			v.height = vd.Height
			v.format = format
			v.bpp = bpp
			if vd.Sampler != nil {
				sOpts := *vd.Sampler
				if sOpts.Label == "" {
					sOpts.Label = fmt.Sprintf("%s.sampler.%s", r.label, vd.Name)
				}
				sOpts.Retained = sOpts.Retained || r.retained
				samp, err := NewGPUSampler(cx, dev, sOpts)
				if err != nil {
					return err
				}
				v.samplerOpts = &sOpts
				v.sampler = samp
			}

			if err := r.allocateTexture2DSlots(v, vd.Width, vd.Height, vd.InitialData); err != nil {
				r.vars = append(r.vars, v)
				return err
			}

		case GPGPUVarTexture3D:
			if !dev.SupportsTexture3D() {
				return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: 3D volume variable %q requires Features.Texture3D", vd.Name)}
			}
			if vd.Width == 0 || vd.Height == 0 || vd.Depth == 0 {
				return fmt.Errorf("%w: 3D volume variable %q dimensions %dx%dx%d must be positive", ErrInvalidGPGPU, vd.Name, vd.Width, vd.Height, vd.Depth)
			}
			if limits.MaxTextureDimension3D > 0 && (vd.Width > limits.MaxTextureDimension3D || vd.Height > limits.MaxTextureDimension3D || vd.Depth > limits.MaxTextureDimension3D) {
				return fmt.Errorf("%w: 3D volume variable %q dimensions %dx%dx%d exceed MaxTextureDimension3D %d", ErrInvalidGPGPU, vd.Name, vd.Width, vd.Height, vd.Depth, limits.MaxTextureDimension3D)
			}
			format, bpp, err := resolveGPGPUTextureFormat(dev, vd.Name, vd.Format)
			if err != nil {
				return err
			}
			bpr := gpgpuAlignUp256(vd.Width * bpp)
			alignedBytes := uint64(bpr) * uint64(vd.Height) * uint64(vd.Depth)
			tightBytes := uint64(vd.Width) * uint64(vd.Height) * uint64(vd.Depth) * uint64(bpp)
			if limits.MaxBufferSize > 0 && alignedBytes > limits.MaxBufferSize {
				return fmt.Errorf("%w: 3D volume variable %q staging buffer size %d exceeds MaxBufferSize %d", ErrInvalidGPGPU, vd.Name, alignedBytes, limits.MaxBufferSize)
			}
			if limits.MaxStorageBufferBindingSize > 0 && alignedBytes > limits.MaxStorageBufferBindingSize {
				return fmt.Errorf("%w: 3D volume variable %q staging buffer size %d exceeds MaxStorageBufferBindingSize %d", ErrInvalidGPGPU, vd.Name, alignedBytes, limits.MaxStorageBufferBindingSize)
			}

			var initAligned []byte
			if len(vd.InitialData) > 0 {
				switch uint64(len(vd.InitialData)) {
				case alignedBytes:
					initAligned = vd.InitialData
				case tightBytes:
					initAligned = packVolumeRows256(vd.InitialData, vd.Width, vd.Height, vd.Depth, bpp, bpr)
				default:
					return fmt.Errorf("%w: 3D volume variable %q InitialData has %d bytes, want %d (tight) or %d (256-byte row aligned)", ErrInvalidGPGPU, vd.Name, len(vd.InitialData), tightBytes, alignedBytes)
				}
			}

			v.width = vd.Width
			v.height = vd.Height
			v.depth = vd.Depth
			v.format = format
			v.bpp = bpp
			v.bytesPerRow = bpr
			v.bufSize = alignedBytes

			if vd.Sampler != nil {
				sOpts := *vd.Sampler
				if sOpts.Label == "" {
					sOpts.Label = fmt.Sprintf("%s.sampler.%s", r.label, vd.Name)
				}
				sOpts.Retained = sOpts.Retained || r.retained
				samp, err := NewGPUSampler(cx, dev, sOpts)
				if err != nil {
					return err
				}
				v.samplerOpts = &sOpts
				v.sampler = samp
			}

			// NSGo v0.7.0 rejects TextureStorageBinding on Dim3D textures
			// (https://github.com/nsgo-dev/nsgo/issues/5317), so 3D volume variables
			// simulate in 256-byte-row-aligned storage buffers and sync into a
			// sampleable Dim3D texture via Encoder.CopyBufferToTexture.
			slots := 2
			if v.singleBuffered {
				slots = 1
			}
			for s := range slots {
				var data []byte
				if s == 0 {
					data = initAligned
				}
				bLabel := fmt.Sprintf("%s.volbuf.%s[%d]", r.label, vd.Name, s)
				b, err := dev.CreateBuffer(cx, gpu.BufferDesc{
					Label:    bLabel,
					Size:     alignedBytes,
					Usage:    gpu.UsageStorage | gpu.UsageCopyDst | gpu.UsageCopySrc | vd.ExtraUsage,
					Data:     data,
					Retained: r.retained,
				})
				if err != nil {
					r.vars = append(r.vars, v)
					return err
				}
				v.buf[s] = b
				v.bufTrackID[s] = trackGPUResource(cx, GPUResource{
					Label: bLabel,
					Kind:  GPUResourceBuffer,
					Bytes: b.Size(),
					Owner: "gpgpu",
				})
			}

			tLabel := fmt.Sprintf("%s.vol3d.%s", r.label, vd.Name)
			tex3D, err := dev.CreateTexture(cx, gpu.TextureDesc{
				Label:     tLabel,
				Dimension: gpu.Dim3D,
				Width:     vd.Width,
				Height:    vd.Height,
				Depth:     vd.Depth,
				MipLevels: 1,
				Format:    format,
				Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
				Retained:  r.retained,
			})
			if err != nil {
				r.vars = append(r.vars, v)
				return err
			}
			if len(initAligned) > 0 {
				dev.WriteTextureRegion(gpu.TextureWrite{
					Texture: tex3D,
					Width:   vd.Width,
					Height:  vd.Height,
					Depth:   vd.Depth,
				}, initAligned, gpu.DataLayout{
					BytesPerRow:  bpr,
					RowsPerImage: vd.Height,
				})
			}
			v.tex3D = tex3D
			v.tex3DTrackID = trackGPUResource(cx, GPUResource{
				Label:  tLabel,
				Kind:   GPUResourceTexture,
				Bytes:  format.ByteSize(vd.Width, vd.Height) * uint64(vd.Depth),
				Format: format.String(),
				Owner:  "gpgpu",
			})
			v.gpuTex3D = &GPUTexture{
				tex:       tex3D,
				width:     vd.Width,
				height:    vd.Height,
				mipLevels: 1,
				format:    format,
			}
		}

		r.vars = append(r.vars, v)
		r.varByName[v.name] = v
	}

	return nil
}

func (r *GPGPURunner) texture2DUsage() gpu.TextureUsage {
	if r.fragmentMode {
		return gpu.TextureSampled | gpu.TextureRenderAttachment | gpu.TextureCopyDst | gpu.TextureCopySrc
	}
	return gpu.TextureSampled | gpu.TextureStorageBinding | gpu.TextureCopyDst | gpu.TextureCopySrc
}

func (r *GPGPURunner) allocateTexture2DSlots(v *gpgpuVariable, width, height uint32, initialData []byte) error {
	slots := 2
	if v.singleBuffered {
		slots = 1
	}
	usage := r.texture2DUsage()
	for s := range slots {
		tLabel := fmt.Sprintf("%s.tex2d.%s[%d]", r.label, v.name, s)
		tex, err := r.dev.CreateTexture(r.cx, gpu.TextureDesc{
			Label:     tLabel,
			Dimension: gpu.Dim2D,
			Width:     width,
			Height:    height,
			MipLevels: 1,
			Format:    v.format,
			Usage:     usage,
			Retained:  r.retained,
		})
		if err != nil {
			return err
		}
		if s == 0 && len(initialData) > 0 {
			r.dev.WriteTextureRegion(gpu.TextureWrite{
				Texture: tex,
				Width:   width,
				Height:  height,
			}, initialData, gpu.DataLayout{
				BytesPerRow:  width * v.bpp,
				RowsPerImage: height,
			})
		}
		v.tex2D[s] = tex
		v.tex2DTrackID[s] = trackGPUResource(r.cx, GPUResource{
			Label:  tLabel,
			Kind:   GPUResourceTexture,
			Bytes:  v.format.ByteSize(width, height),
			Format: v.format.String(),
			Owner:  "gpgpu",
		})
		v.gpuTex2D[s] = &GPUTexture{
			tex:       tex,
			width:     width,
			height:    height,
			mipLevels: 1,
			format:    v.format,
		}
	}
	return nil
}

func topoSortComputePasses(passes []ComputePassDesc) ([]int, error) {
	n := len(passes)
	idxByName := make(map[string]int, n)
	for i, p := range passes {
		if p.Name == "" {
			return nil, fmt.Errorf("%w: pass at index %d has an empty name", ErrInvalidGPGPU, i)
		}
		if _, dup := idxByName[p.Name]; dup {
			return nil, fmt.Errorf("%w: duplicate pass name %q", ErrInvalidGPGPU, p.Name)
		}
		idxByName[p.Name] = i
	}

	inDegree := make([]int, n)
	dependents := make([][]int, n)
	for i, p := range passes {
		seenDep := make(map[int]struct{}, len(p.Dependencies))
		for _, depName := range p.Dependencies {
			depIdx, ok := idxByName[depName]
			if !ok {
				return nil, fmt.Errorf("%w: pass %q depends on unknown pass %q", ErrInvalidGPGPU, p.Name, depName)
			}
			if depIdx == i {
				return nil, fmt.Errorf("%w: pass %q cannot depend on itself", ErrInvalidGPGPU, p.Name)
			}
			if _, dup := seenDep[depIdx]; dup {
				continue
			}
			seenDep[depIdx] = struct{}{}
			dependents[depIdx] = append(dependents[depIdx], i)
			inDegree[i]++
		}
	}

	// Ready queue kept sorted by declaration index so independent passes run in
	// exact declaration order.
	ready := make([]int, 0, n)
	for i, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, i)
		}
	}

	order := make([]int, 0, n)
	for len(ready) > 0 {
		u := ready[0]
		ready = ready[1:]
		order = append(order, u)
		for _, v := range dependents[u] {
			inDegree[v]--
			if inDegree[v] == 0 {
				// Insert v maintaining ascending declaration order.
				pos, _ := slices.BinarySearch(ready, v)
				ready = slices.Insert(ready, pos, v)
			}
		}
	}

	if len(order) != n {
		return nil, fmt.Errorf("%w: cyclic pass dependency graph detected", ErrInvalidGPGPU)
	}
	return order, nil
}

func (r *GPGPURunner) buildPass(pd ComputePassDesc) (*ComputePass, error) {
	activeBindings := pd.Bindings
	if r.fragmentMode && len(pd.FragmentBindings) > 0 {
		activeBindings = pd.FragmentBindings
	}
	if len(activeBindings) > MaxGPGPUBindingsPerPass {
		return nil, fmt.Errorf("%w: pass %q declares %d bindings (max %d)", ErrInvalidGPGPU, pd.Name, len(activeBindings), MaxGPGPUBindingsPerPass)
	}

	p := &ComputePass{
		runner:       r,
		name:         pd.Name,
		deps:         slices.Clone(pd.Dependencies),
		fragmentMode: r.fragmentMode,
	}

	seenSlot := make(map[uint32]struct{}, len(activeBindings))
	writtenSet := make(map[*gpgpuVariable]struct{})
	readSet := make(map[*gpgpuVariable]struct{})

	storageBufCount := 0
	storageTexCount := 0
	rwStorageBufCount := 0

	var layoutEntries []gpu.BindGroupLayoutEntry
	var groupBindings []GPGPUBinding

	for _, b := range activeBindings {
		if !b.Access.Valid() {
			return nil, fmt.Errorf("%w: pass %q binding %d has invalid access %s", ErrInvalidGPGPU, pd.Name, b.Binding, b.Access)
		}

		// In fragment fallback mode, GPGPUBindWrite targets become render-pass
		// ColorAttachments rather than @group(0) bindings.
		if !(r.fragmentMode && b.Access == GPGPUBindWrite) {
			if _, dup := seenSlot[b.Binding]; dup {
				return nil, fmt.Errorf("%w: pass %q has duplicate @binding(%d)", ErrInvalidGPGPU, pd.Name, b.Binding)
			}
			seenSlot[b.Binding] = struct{}{}
		}

		switch b.Access {
		case GPGPUBindUniform:
			if _, ok := r.uniformByName[b.Name]; !ok {
				return nil, fmt.Errorf("%w: pass %q binding %d references unknown uniform %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
			}
			vis := gpu.StageCompute
			if r.fragmentMode {
				vis = gpu.StageVertex | gpu.StageFragment
			}
			layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
				Binding:    b.Binding,
				Visibility: vis,
				Type:       gpu.BindingUniform,
			})
			groupBindings = append(groupBindings, b)

		case GPGPUBindSampler:
			if b.Name != "" {
				v, ok := r.varByName[b.Name]
				if !ok {
					return nil, fmt.Errorf("%w: pass %q binding %d sampler references unknown variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
				}
				if v.kind != GPGPUVarTexture2D && v.kind != GPGPUVarTexture3D {
					return nil, fmt.Errorf("%w: pass %q binding %d sampler references non-texture variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
				}
			} else if r.defaultSampler == nil {
				return nil, fmt.Errorf("%w: pass %q binding %d requires default sampler", ErrInvalidGPGPU, pd.Name, b.Binding)
			}
			vis := gpu.StageCompute
			if r.fragmentMode {
				vis = gpu.StageFragment
			}
			layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
				Binding:    b.Binding,
				Visibility: vis,
				Type:       gpu.BindingSampler,
			})
			groupBindings = append(groupBindings, b)

		case GPGPUBindRead:
			v, ok := r.varByName[b.Name]
			if !ok {
				return nil, fmt.Errorf("%w: pass %q binding %d references unknown variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
			}
			readSet[v] = struct{}{}
			switch v.kind {
			case GPGPUVarBuffer, GPGPUVarTexture3D:
				storageBufCount++
				layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
					Binding:    b.Binding,
					Visibility: gpu.StageCompute,
					Type:       gpu.BindingStorageRead,
				})
			case GPGPUVarTexture2D:
				vis := gpu.StageCompute
				if r.fragmentMode {
					vis = gpu.StageFragment
				}
				layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
					Binding:    b.Binding,
					Visibility: vis,
					Type:       gpu.BindingTexture,
				})
			}
			groupBindings = append(groupBindings, b)

		case GPGPUBindSampledTexture:
			v, ok := r.varByName[b.Name]
			if !ok {
				return nil, fmt.Errorf("%w: pass %q binding %d references unknown variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
			}
			if v.kind != GPGPUVarTexture2D && v.kind != GPGPUVarTexture3D {
				return nil, fmt.Errorf("%w: pass %q binding %d GPGPUBindSampledTexture requires a texture variable, got %s", ErrInvalidGPGPU, pd.Name, b.Binding, v.kind)
			}
			readSet[v] = struct{}{}
			vis := gpu.StageCompute
			if r.fragmentMode {
				vis = gpu.StageFragment
			}
			layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
				Binding:    b.Binding,
				Visibility: vis,
				Type:       gpu.BindingTexture,
			})
			groupBindings = append(groupBindings, b)

		case GPGPUBindWrite:
			v, ok := r.varByName[b.Name]
			if !ok {
				return nil, fmt.Errorf("%w: pass %q binding %d references unknown variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
			}
			if _, dup := writtenSet[v]; dup {
				return nil, fmt.Errorf("%w: pass %q writes variable %q more than once", ErrInvalidGPGPU, pd.Name, b.Name)
			}
			writtenSet[v] = struct{}{}
			p.writeVars = append(p.writeVars, v)

			if r.fragmentMode {
				if v.kind != GPGPUVarTexture2D {
					return nil, fmt.Errorf("%w: pass %q fragment fallback can only write GPGPUVarTexture2D, got %s", ErrInvalidGPGPU, pd.Name, v.kind)
				}
				// Routed to ColorAttachments, not @group(0).
				continue
			}

			switch v.kind {
			case GPGPUVarBuffer:
				storageBufCount++
				rwStorageBufCount++
				layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
					Binding:    b.Binding,
					Visibility: gpu.StageCompute,
					Type:       gpu.BindingStorage,
				})
			case GPGPUVarTexture2D:
				storageTexCount++
				layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
					Binding:    b.Binding,
					Visibility: gpu.StageCompute,
					Type:       gpu.BindingStorageTexture,
				})
			case GPGPUVarTexture3D:
				storageBufCount++
				rwStorageBufCount++
				p.writeVolumes = append(p.writeVolumes, v)
				layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
					Binding:    b.Binding,
					Visibility: gpu.StageCompute,
					Type:       gpu.BindingStorage,
				})
			}
			groupBindings = append(groupBindings, b)

		case GPGPUBindReadWrite:
			v, ok := r.varByName[b.Name]
			if !ok {
				return nil, fmt.Errorf("%w: pass %q binding %d references unknown variable %q", ErrInvalidGPGPU, pd.Name, b.Binding, b.Name)
			}
			if v.kind != GPGPUVarBuffer {
				return nil, fmt.Errorf("%w: pass %q binding %d GPGPUBindReadWrite is only valid for GPGPUVarBuffer, got %s", ErrInvalidGPGPU, pd.Name, b.Binding, v.kind)
			}
			if _, dup := writtenSet[v]; dup {
				return nil, fmt.Errorf("%w: pass %q binds variable %q for multiple write accesses", ErrInvalidGPGPU, pd.Name, b.Name)
			}
			writtenSet[v] = struct{}{}
			storageBufCount++
			rwStorageBufCount++
			layoutEntries = append(layoutEntries, gpu.BindGroupLayoutEntry{
				Binding:    b.Binding,
				Visibility: gpu.StageCompute,
				Type:       gpu.BindingStorage,
			})
			groupBindings = append(groupBindings, b)
		}
	}

	// Prevent reading and writing the exact same single-buffered texture in one pass.
	for v := range writtenSet {
		if v.singleBuffered && v.kind == GPGPUVarTexture2D {
			if _, alsoRead := readSet[v]; alsoRead {
				return nil, fmt.Errorf("%w: pass %q cannot both read and write single-buffered 2D texture %q in the same pass", ErrInvalidGPGPU, pd.Name, v.name)
			}
		}
	}

	if !r.fragmentMode {
		if storageBufCount > MaxGPGPUStorageBuffers {
			return nil, fmt.Errorf("%w: pass %q binds %d storage buffers, exceeding portable per-stage limit %d", ErrInvalidGPGPU, pd.Name, storageBufCount, MaxGPGPUStorageBuffers)
		}
		if storageTexCount > MaxGPGPUStorageTextures {
			return nil, fmt.Errorf("%w: pass %q binds %d storage textures, exceeding portable per-stage limit %d", ErrInvalidGPGPU, pd.Name, storageTexCount, MaxGPGPUStorageTextures)
		}
		if rwStorageBufCount+storageTexCount > MaxGPGPUStorageBuffers {
			return nil, fmt.Errorf("%w: pass %q binds %d writable storage resources (UAVs), exceeding portable per-stage limit %d", ErrInvalidGPGPU, pd.Name, rwStorageBufCount+storageTexCount, MaxGPGPUStorageBuffers)
		}
	}

	p.groupBindings = groupBindings

	var err error
	p.layout, err = r.dev.CreateBindGroupLayoutDesc(r.cx, gpu.BindGroupLayoutDesc{
		Label:    fmt.Sprintf("%s.pass.%s.layout", r.label, pd.Name),
		Entries:  layoutEntries,
		Retained: r.retained,
	})
	if err != nil {
		return nil, err
	}

	if r.fragmentMode {
		if err := r.buildFragmentPass(p, pd); err != nil {
			_ = p.close()
			return nil, err
		}
		return p, nil
	}

	if err := r.buildComputePass(p, pd); err != nil {
		_ = p.close()
		return nil, err
	}
	return p, nil
}

func (r *GPGPURunner) buildComputePass(p *ComputePass, pd ComputePassDesc) error {
	if strings.TrimSpace(pd.WGSL) == "" {
		return fmt.Errorf("%w: pass %q requires WGSL compute shader source", ErrInvalidGPGPU, pd.Name)
	}
	entry := pd.EntryPoint
	if entry == "" {
		entry = "cs_main"
	}

	// Pick auto-dispatch target variable if any (first written texture/volume).
	var targetVar *gpgpuVariable
	for _, v := range p.writeVars {
		if v.kind == GPGPUVarTexture2D || v.kind == GPGPUVarTexture3D {
			targetVar = v
			break
		}
	}

	wg := pd.WorkgroupSize
	if wg == ([3]uint32{}) {
		switch {
		case targetVar != nil && targetVar.kind == GPGPUVarTexture2D:
			wg = [3]uint32{8, 8, 1}
		case targetVar != nil && targetVar.kind == GPGPUVarTexture3D:
			wg = [3]uint32{4, 4, 4}
		default:
			wg = [3]uint32{64, 1, 1}
		}
	} else {
		if wg[0] == 0 {
			wg[0] = 1
		}
		if wg[1] == 0 {
			wg[1] = 1
		}
		if wg[2] == 0 {
			wg[2] = 1
		}
	}
	p.workgroupSize = wg

	if pd.Dispatch == ([3]uint32{}) {
		if targetVar == nil {
			return fmt.Errorf("%w: pass %q has no 2D/3D texture target to infer Dispatch from; specify Dispatch explicitly", ErrInvalidGPGPU, pd.Name)
		}
		p.autoDispatch = true
		p.autoTargetVar = targetVar
		p.dispatch = computeAutoDispatch(targetVar, wg)
	} else {
		d := pd.Dispatch
		if d[0] == 0 {
			return fmt.Errorf("%w: pass %q Dispatch.X must be positive", ErrInvalidGPGPU, pd.Name)
		}
		if d[1] == 0 {
			d[1] = 1
		}
		if d[2] == 0 {
			d[2] = 1
		}
		p.dispatch = d
	}

	if err := r.validateDispatch(pd.Name, p.dispatch); err != nil {
		return err
	}

	mod, err := gpu.CompileWGSL(pd.WGSL)
	if err != nil {
		return fmt.Errorf("%w: pass %q compile WGSL: %w", ErrInvalidGPGPU, pd.Name, err)
	}
	pipe, err := r.dev.CreateComputePipeline(r.cx, gpu.ComputePipelineDesc{
		Label:    fmt.Sprintf("%s.pass.%s", r.label, pd.Name),
		Compute:  gpu.ShaderStage{Module: mod, EntryPoint: entry},
		Layouts:  []*gpu.BindGroupLayout{p.layout},
		Retained: r.retained,
	})
	if err != nil {
		return fmt.Errorf("%w: pass %q create compute pipeline: %w", ErrInvalidGPGPU, pd.Name, err)
	}
	p.computePipe = pipe
	return nil
}

func (r *GPGPURunner) buildFragmentPass(p *ComputePass, pd ComputePassDesc) error {
	if strings.TrimSpace(pd.FragmentWGSL) == "" {
		return fmt.Errorf("%w: pass %q requires FragmentWGSL for 2D fragment fallback mode", ErrInvalidGPGPU, pd.Name)
	}
	if len(p.writeVars) == 0 {
		return fmt.Errorf("%w: pass %q must declare at least one GPGPUBindWrite 2D texture target in fragment fallback mode", ErrInvalidGPGPU, pd.Name)
	}
	maxCA := int(r.dev.Limits().MaxColorAttachments)
	if maxCA <= 0 {
		maxCA = 1
	}
	if len(p.writeVars) > maxCA {
		return fmt.Errorf("%w: pass %q writes %d color attachments, exceeding device limit %d", ErrInvalidGPGPU, pd.Name, len(p.writeVars), maxCA)
	}

	w0, h0 := p.writeVars[0].width, p.writeVars[0].height
	targets := make([]gpu.ColorTargetState, len(p.writeVars))
	for i, v := range p.writeVars {
		if v.width != w0 || v.height != h0 {
			return fmt.Errorf("%w: pass %q fragment fallback targets must share dimensions (%q is %dx%d, %q is %dx%d)", ErrInvalidGPGPU, pd.Name, p.writeVars[0].name, w0, h0, v.name, v.width, v.height)
		}
		targets[i] = gpu.ColorTargetState{Format: v.format}
	}

	src := pd.FragmentWGSL
	vsEntry := pd.VertexEntry
	if !strings.Contains(src, "@vertex") {
		src = GPGPUFullscreenVertexWGSL + "\n" + src
		if vsEntry == "" {
			vsEntry = "gpgpu_vs_main"
		}
	} else if vsEntry == "" {
		vsEntry = "vs_main"
	}
	fsEntry := pd.FragmentEntry
	if fsEntry == "" {
		fsEntry = "fs_main"
	}

	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return fmt.Errorf("%w: pass %q compile FragmentWGSL: %w", ErrInvalidGPGPU, pd.Name, err)
	}
	pipe, err := r.dev.CreatePipeline(r.cx, gpu.PipelineDesc{
		Label:    fmt.Sprintf("%s.pass.%s.frag", r.label, pd.Name),
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: vsEntry},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: fsEntry},
		Layouts:  []*gpu.BindGroupLayout{p.layout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Targets:  targets,
		Retained: r.retained,
	})
	if err != nil {
		return fmt.Errorf("%w: pass %q create fragment pipeline: %w", ErrInvalidGPGPU, pd.Name, err)
	}
	p.renderPipe = pipe
	return nil
}

func (r *GPGPURunner) validateDispatch(passName string, d [3]uint32) error {
	if d[0] == 0 || d[1] == 0 || d[2] == 0 {
		return fmt.Errorf("%w: pass %q dispatch (%d, %d, %d) must be positive", ErrInvalidGPGPU, passName, d[0], d[1], d[2])
	}
	if d[0] > r.maxWorkgroupsPerDim || d[1] > r.maxWorkgroupsPerDim || d[2] > r.maxWorkgroupsPerDim {
		return fmt.Errorf("%w: pass %q dispatch (%d, %d, %d) exceeds MaxComputeWorkgroupsPerDim %d", ErrInvalidGPGPU, passName, d[0], d[1], d[2], r.maxWorkgroupsPerDim)
	}
	return nil
}

func computeAutoDispatch(v *gpgpuVariable, wg [3]uint32) [3]uint32 {
	dx := (v.width + wg[0] - 1) / wg[0]
	dy := (v.height + wg[1] - 1) / wg[1]
	dz := uint32(1)
	if v.kind == GPGPUVarTexture3D {
		dz = (v.depth + wg[2] - 1) / wg[2]
	}
	return [3]uint32{max(dx, 1), max(dy, 1), max(dz, 1)}
}

// Valid reports whether r is non-nil and has not been closed.
func (r *GPGPURunner) Valid() bool {
	return r != nil && !r.closed && r.dev != nil
}

// UsesCompute reports whether r executes WGSL compute pipelines (true) or falls
// back to 2D fullscreen fragment render passes (false).
func (r *GPGPURunner) UsesCompute() bool {
	return r.Valid() && !r.fragmentMode
}

// UsesFragmentFallback reports whether r executes on the 2D fragment-shader
// ping-pong fallback path.
func (r *GPGPURunner) UsesFragmentFallback() bool {
	return r.Valid() && r.fragmentMode
}

// StepIndex returns the number of completed [GPGPURunner.Step] iterations.
func (r *GPGPURunner) StepIndex() uint64 {
	if r == nil {
		return 0
	}
	return r.stepIndex
}

// Pass returns the compiled [ComputePass] named name, or nil if unknown or closed.
func (r *GPGPURunner) Pass(name string) *ComputePass {
	if !r.Valid() {
		return nil
	}
	return r.passByName[name]
}

// Passes returns a slice of all compiled [ComputePass] stages in resolved
// topological execution order, or nil if closed.
func (r *GPGPURunner) Passes() []*ComputePass {
	if !r.Valid() {
		return nil
	}
	return slices.Clone(r.passes)
}

// PassOrder returns the names of all passes in resolved topological execution
// order, or nil if closed.
func (r *GPGPURunner) PassOrder() []string {
	if !r.Valid() {
		return nil
	}
	out := make([]string, len(r.passes))
	for i, p := range r.passes {
		out[i] = p.name
	}
	return out
}

// SetUniformBytes updates the named uniform block from raw bytes without
// allocating. Trailing padding up to the 16-byte-aligned buffer size is zeroed
// deterministically, and the updated bytes are uploaded before the next
// dispatch.
func (r *GPGPURunner) SetUniformBytes(name string, data []byte) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	u, ok := r.uniformByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown uniform %q", ErrInvalidGPGPU, name)
	}
	if len(data) == 0 {
		return fmt.Errorf("%w: uniform %q data must not be empty", ErrInvalidGPGPU, name)
	}
	if uint64(len(data)) > u.size {
		return fmt.Errorf("%w: uniform %q data (%d bytes) exceeds buffer size %d", ErrInvalidGPGPU, name, len(data), u.size)
	}
	copy(u.scratch, data)
	clear(u.scratch[len(data):])
	u.dirty = true
	return nil
}

// SetUniform encodes value (a []byte, encoding.BinaryMarshaler, or any
// fixed-size Go value/struct/array/slice accepted by [binary.Encode]) into the
// named uniform block in little-endian byte order with zero steady-state heap
// allocations for fixed-size values.
func (r *GPGPURunner) SetUniform(name string, value any) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	u, ok := r.uniformByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown uniform %q", ErrInvalidGPGPU, name)
	}
	if value == nil {
		return fmt.Errorf("%w: uniform %q value is nil", ErrInvalidGPGPU, name)
	}
	if raw, ok := value.([]byte); ok {
		return r.SetUniformBytes(name, raw)
	}
	if bm, ok := value.(encoding.BinaryMarshaler); ok {
		raw, err := bm.MarshalBinary()
		if err != nil {
			return fmt.Errorf("%w: marshal uniform %q: %w", ErrInvalidGPGPU, name, err)
		}
		return r.SetUniformBytes(name, raw)
	}
	sz := binary.Size(value)
	if sz < 0 {
		return fmt.Errorf("%w: uniform %q value type %T is not a fixed-size binary value", ErrInvalidGPGPU, name, value)
	}
	if sz == 0 {
		return fmt.Errorf("%w: uniform %q value has zero byte size", ErrInvalidGPGPU, name)
	}
	if uint64(sz) > u.size {
		return fmt.Errorf("%w: uniform %q value (%d bytes) exceeds buffer size %d", ErrInvalidGPGPU, name, sz, u.size)
	}
	if _, err := binary.Encode(u.scratch[:sz], binary.LittleEndian, value); err != nil {
		return fmt.Errorf("%w: encode uniform %q: %w", ErrInvalidGPGPU, name, err)
	}
	clear(u.scratch[sz:])
	u.dirty = true
	return nil
}

func (r *GPGPURunner) flushUniforms() {
	for _, u := range r.uniforms {
		if u.dirty {
			r.dev.WriteBuffer(u.buf, 0, u.scratch)
			u.dirty = false
		}
	}
}

// WriteBuffer writes data at byte offset into the current slot of a
// [GPGPUVarBuffer] variable (or the staging buffer of a [GPGPUVarTexture3D]
// variable).
func (r *GPGPURunner) WriteBuffer(name string, offset uint64, data []byte) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	v, ok := r.varByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown variable %q", ErrInvalidGPGPU, name)
	}
	if v.kind != GPGPUVarBuffer && v.kind != GPGPUVarTexture3D {
		return fmt.Errorf("%w: variable %q is %s, not a buffer", ErrInvalidGPGPU, name, v.kind)
	}
	if offset > v.bufSize || uint64(len(data)) > v.bufSize-offset {
		return fmt.Errorf("%w: WriteBuffer on %q range [%d, %d) exceeds size %d", ErrInvalidGPGPU, name, offset, offset+uint64(len(data)), v.bufSize)
	}
	if len(data) == 0 {
		return nil
	}
	r.dev.WriteBuffer(v.buf[v.readSlot()], offset, data)
	return nil
}

// WriteTexture2D uploads tightly packed texel bytes (Width * Height * bpp) to
// the current slot of a [GPGPUVarTexture2D] variable.
func (r *GPGPURunner) WriteTexture2D(name string, data []byte) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	v, ok := r.varByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown variable %q", ErrInvalidGPGPU, name)
	}
	if v.kind != GPGPUVarTexture2D {
		return fmt.Errorf("%w: variable %q is %s, not GPGPUVarTexture2D", ErrInvalidGPGPU, name, v.kind)
	}
	want := uint64(v.width) * uint64(v.height) * uint64(v.bpp)
	if uint64(len(data)) != want {
		return fmt.Errorf("%w: WriteTexture2D on %q got %d bytes, want %d", ErrInvalidGPGPU, name, len(data), want)
	}
	r.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: v.tex2D[v.readSlot()],
		Width:   v.width,
		Height:  v.height,
	}, data, gpu.DataLayout{
		BytesPerRow:  v.width * v.bpp,
		RowsPerImage: v.height,
	})
	return nil
}

// WriteTexture3D uploads tightly packed (Width * Height * Depth * bpp) or
// 256-byte-row-aligned (BytesPerRow * Height * Depth) volume data to both the
// current staging storage buffer and the sampleable Dim3D texture of a
// [GPGPUVarTexture3D] variable.
func (r *GPGPURunner) WriteTexture3D(name string, data []byte) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	v, ok := r.varByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown variable %q", ErrInvalidGPGPU, name)
	}
	if v.kind != GPGPUVarTexture3D {
		return fmt.Errorf("%w: variable %q is %s, not GPGPUVarTexture3D", ErrInvalidGPGPU, name, v.kind)
	}
	tight := uint64(v.width) * uint64(v.height) * uint64(v.depth) * uint64(v.bpp)
	var aligned []byte
	switch uint64(len(data)) {
	case v.bufSize:
		aligned = data
	case tight:
		aligned = packVolumeRows256(data, v.width, v.height, v.depth, v.bpp, v.bytesPerRow)
	default:
		return fmt.Errorf("%w: WriteTexture3D on %q got %d bytes, want %d (tight) or %d (256-byte row aligned)", ErrInvalidGPGPU, name, len(data), tight, v.bufSize)
	}
	r.dev.WriteBuffer(v.buf[v.readSlot()], 0, aligned)
	r.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: v.tex3D,
		Width:   v.width,
		Height:  v.height,
		Depth:   v.depth,
	}, aligned, gpu.DataLayout{
		BytesPerRow:  v.bytesPerRow,
		RowsPerImage: v.height,
	})
	return nil
}

// CurrentBuffer returns the active [*gpu.Buffer] for a [GPGPUVarBuffer] or
// [GPGPUVarTexture3D] variable (plugging directly into vertex buffers,
// instancing, or custom shaders with zero CPU readbacks), or nil if unknown,
// closed, or a 2D texture variable.
func (r *GPGPURunner) CurrentBuffer(name string) *gpu.Buffer {
	if !r.Valid() {
		return nil
	}
	v, ok := r.varByName[name]
	if !ok || (v.kind != GPGPUVarBuffer && v.kind != GPGPUVarTexture3D) {
		return nil
	}
	return v.buf[v.readSlot()]
}

// PreviousBuffer returns the back-side ping-pong [*gpu.Buffer] (or the sole
// buffer for SingleBuffered variables), or nil if unknown, closed, or a 2D
// texture variable.
func (r *GPGPURunner) PreviousBuffer(name string) *gpu.Buffer {
	if !r.Valid() {
		return nil
	}
	v, ok := r.varByName[name]
	if !ok || (v.kind != GPGPUVarBuffer && v.kind != GPGPUVarTexture3D) {
		return nil
	}
	return v.buf[v.writeSlot()]
}

// CurrentTexture returns the live [*GPUTexture] for the current ping-pong slot
// of a [GPGPUVarTexture2D] variable or the synced Dim3D [*GPUTexture] of a
// [GPGPUVarTexture3D] variable. It performs zero allocations per swap and plugs
// directly into [Material] and [CustomMaterial] texture slots.
func (r *GPGPURunner) CurrentTexture(name string) *GPUTexture {
	if !r.Valid() {
		return nil
	}
	v, ok := r.varByName[name]
	if !ok {
		return nil
	}
	switch v.kind {
	case GPGPUVarTexture2D:
		return v.gpuTex2D[v.readSlot()]
	case GPGPUVarTexture3D:
		return v.gpuTex3D
	default:
		return nil
	}
}

// PreviousTexture returns the [*GPUTexture] for the previous ping-pong slot of
// a [GPGPUVarTexture2D] variable (or slot 0 if SingleBuffered), or the synced
// Dim3D [*GPUTexture] of a [GPGPUVarTexture3D] variable.
func (r *GPGPURunner) PreviousTexture(name string) *GPUTexture {
	if !r.Valid() {
		return nil
	}
	v, ok := r.varByName[name]
	if !ok {
		return nil
	}
	switch v.kind {
	case GPGPUVarTexture2D:
		return v.gpuTex2D[v.writeSlot()]
	case GPGPUVarTexture3D:
		return v.gpuTex3D
	default:
		return nil
	}
}

// VolumeLayout returns the 256-byte-row-aligned staging buffer stride
// (bytesPerRow, rowsPerImage, depth) for a [GPGPUVarTexture3D] variable so
// compute shaders can index voxel (x, y, z) directly.
func (r *GPGPURunner) VolumeLayout(name string) (bytesPerRow, rowsPerImage, depth uint32, ok bool) {
	if !r.Valid() {
		return 0, 0, 0, false
	}
	v, exists := r.varByName[name]
	if !exists || v.kind != GPGPUVarTexture3D {
		return 0, 0, 0, false
	}
	return v.bytesPerRow, v.height, v.depth, true
}

// Step records one full execution of all passes in topological dependency order
// into enc. Each pass's written ping-pong variables flip immediately after that
// pass so downstream dependent passes in the same step read freshly written
// outputs. Written 3D volume variables are copied into their Dim3D textures via
// Encoder.CopyBufferToTexture.
func (r *GPGPURunner) Step(enc *gpu.Encoder) error {
	return r.StepCount(enc, 1)
}

// StepCount records n sequential steps into enc. When n == 0 it returns nil
// without recording commands; n < 0 returns [ErrInvalidGPGPU].
func (r *GPGPURunner) StepCount(enc *gpu.Encoder, n int) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	if n < 0 {
		return fmt.Errorf("%w: negative step count %d", ErrInvalidGPGPU, n)
	}
	if n == 0 {
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil encoder"}
	}

	r.flushUniforms()

	if r.fragmentMode {
		for range n {
			for _, p := range r.passes {
				if err := r.executeFragmentPass(enc, p); err != nil {
					return err
				}
			}
			r.stepIndex++
		}
		return nil
	}

	var cp *gpu.ComputePass
	endCompute := func() {
		if cp != nil {
			cp.End()
			cp = nil
		}
	}
	defer endCompute()

	for range n {
		for _, p := range r.passes {
			if cp == nil {
				cp = enc.BeginComputePass()
			}
			if err := r.dispatchComputePass(cp, p); err != nil {
				return err
			}
			for _, v := range p.writeVars {
				v.flip()
			}
			if len(p.writeVolumes) > 0 {
				endCompute()
				for _, v := range p.writeVolumes {
					enc.CopyBufferToTexture(
						gpu.BufferCopy{
							Buffer: v.buf[v.readSlot()],
							Layout: gpu.DataLayout{
								BytesPerRow:  v.bytesPerRow,
								RowsPerImage: v.height,
							},
						},
						gpu.TextureCopy{Texture: v.tex3D},
						v.width, v.height, v.depth,
					)
				}
			}
		}
		r.stepIndex++
	}
	return nil
}

// RunPass records a single named pass into enc, flipping any ping-pong
// variables it writes (and copying any written 3D volume into its Dim3D
// texture).
func (r *GPGPURunner) RunPass(enc *gpu.Encoder, name string) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: nil encoder"}
	}
	p, ok := r.passByName[name]
	if !ok {
		return fmt.Errorf("%w: unknown pass %q", ErrInvalidGPGPU, name)
	}
	r.flushUniforms()

	if r.fragmentMode {
		return r.executeFragmentPass(enc, p)
	}

	cp := enc.BeginComputePass()
	err := r.dispatchComputePass(cp, p)
	cp.End()
	if err != nil {
		return err
	}
	for _, v := range p.writeVars {
		v.flip()
	}
	for _, v := range p.writeVolumes {
		enc.CopyBufferToTexture(
			gpu.BufferCopy{
				Buffer: v.buf[v.readSlot()],
				Layout: gpu.DataLayout{
					BytesPerRow:  v.bytesPerRow,
					RowsPerImage: v.height,
				},
			},
			gpu.TextureCopy{Texture: v.tex3D},
			v.width, v.height, v.depth,
		)
	}
	return nil
}

func (r *GPGPURunner) dispatchComputePass(cp *gpu.ComputePass, p *ComputePass) error {
	bg, err := p.bindGroupForCurrentState()
	if err != nil {
		return err
	}
	cp.SetPipeline(p.computePipe)
	cp.SetBindGroup(0, bg)
	if err := cp.Dispatch(p.dispatch[0], p.dispatch[1], p.dispatch[2]); err != nil {
		return fmt.Errorf("render3d: gpgpu pass %q dispatch failed: %w", p.name, err)
	}
	return nil
}

func (r *GPGPURunner) executeFragmentPass(enc *gpu.Encoder, p *ComputePass) error {
	bg, err := p.bindGroupForCurrentState()
	if err != nil {
		return err
	}
	attachments := make([]gpu.ColorAttachment, len(p.writeVars))
	for i, v := range p.writeVars {
		attachments[i] = gpu.ColorAttachment{
			Texture: v.tex2D[v.writeSlot()],
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}
	}
	w := float32(p.writeVars[0].width)
	h := float32(p.writeVars[0].height)
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            fmt.Sprintf("%s.pass.%s.frag", r.label, p.name),
		ColorAttachments: attachments,
	})
	rp.SetViewport(0, 0, w, h, 0, 1)
	rp.SetPipeline(p.renderPipe)
	rp.SetBindGroup(0, bg)
	rp.Draw(3, 0)
	rp.End()
	for _, v := range p.writeVars {
		v.flip()
	}
	return nil
}

func (p *ComputePass) bindGroupForCurrentState() (*gpu.BindGroup, error) {
	var key uint64
	for i, b := range p.groupBindings {
		var bit uint64
		switch b.Access {
		case GPGPUBindRead, GPGPUBindReadWrite, GPGPUBindSampledTexture:
			v := p.runner.varByName[b.Name]
			if v.kind != GPGPUVarTexture3D || b.Access != GPGPUBindSampledTexture {
				bit = uint64(v.readSlot() & 1)
			}
		case GPGPUBindWrite:
			v := p.runner.varByName[b.Name]
			bit = uint64(v.writeSlot() & 1)
		}
		key |= bit << uint(i)
	}

	for _, c := range p.bgCache {
		if c.key == key && c.bg.Valid() {
			return c.bg, nil
		}
	}

	entries := make([]gpu.BindGroupEntry, len(p.groupBindings))
	for i, b := range p.groupBindings {
		e := gpu.BindGroupEntry{Binding: b.Binding}
		switch b.Access {
		case GPGPUBindUniform:
			u := p.runner.uniformByName[b.Name]
			e.Buffer = u.buf
			e.Size = u.size
		case GPGPUBindSampler:
			samp := p.runner.defaultSampler
			if b.Name != "" {
				if v := p.runner.varByName[b.Name]; v != nil && v.sampler != nil {
					samp = v.sampler
				}
			}
			e.Sampler = samp.Sampler()
		case GPGPUBindRead:
			v := p.runner.varByName[b.Name]
			switch v.kind {
			case GPGPUVarBuffer, GPGPUVarTexture3D:
				e.Buffer = v.buf[v.readSlot()]
			case GPGPUVarTexture2D:
				e.Texture = v.tex2D[v.readSlot()]
			}
		case GPGPUBindSampledTexture:
			v := p.runner.varByName[b.Name]
			switch v.kind {
			case GPGPUVarTexture2D:
				e.Texture = v.tex2D[v.readSlot()]
			case GPGPUVarTexture3D:
				e.Texture = v.tex3D
			}
		case GPGPUBindWrite:
			v := p.runner.varByName[b.Name]
			switch v.kind {
			case GPGPUVarBuffer, GPGPUVarTexture3D:
				e.Buffer = v.buf[v.writeSlot()]
			case GPGPUVarTexture2D:
				e.Texture = v.tex2D[v.writeSlot()]
			}
		case GPGPUBindReadWrite:
			v := p.runner.varByName[b.Name]
			e.Buffer = v.buf[v.readSlot()]
		}
		entries[i] = e
	}

	bg, err := p.runner.dev.CreateBindGroupDesc(p.runner.cx, gpu.BindGroupDesc{
		Label:   fmt.Sprintf("%s.pass.%s.bg.%x", p.runner.label, p.name, key),
		Layout:  p.layout,
		Entries: entries,
	})
	if err != nil {
		return nil, err
	}
	p.bgCache = append(p.bgCache, gpgpuCachedBG{key: key, bg: bg})
	return bg, nil
}

// Resize recreates every [GPGPUVarTexture2D] ping-pong texture pair at
// (width, height), clears cached bind groups, recomputes auto-derived compute
// dispatch dimensions, releases old GPU textures, and updates [Resources]
// accounting transactionally. If allocation fails, existing resources remain
// intact with zero leaks.
func (r *GPGPURunner) Resize(width, height uint32) error {
	if !r.Valid() {
		return fmt.Errorf("%w: runner is closed", ErrInvalidGPGPU)
	}
	if width == 0 || height == 0 {
		return fmt.Errorf("%w: Resize dimensions %dx%d must be positive", ErrInvalidGPGPU, width, height)
	}
	if maxDim := r.dev.Limits().MaxTextureDimension2D; maxDim > 0 && (width > maxDim || height > maxDim) {
		return fmt.Errorf("%w: Resize dimensions %dx%d exceed MaxTextureDimension2D %d", ErrInvalidGPGPU, width, height, maxDim)
	}

	type pending2D struct {
		v       *gpgpuVariable
		tex     [2]*gpu.Texture
		trackID [2]uint64
		gpuTex  [2]*GPUTexture
	}

	var created []pending2D
	rollback := func(err error) error {
		for _, c := range created {
			for s := range 2 {
				if c.trackID[s] != 0 {
					untrackGPUResource(c.trackID[s])
				}
				if c.tex[s] != nil {
					_ = c.tex[s].Close()
				}
			}
		}
		return err
	}

	// Validate new auto-derived dispatch limits before creating any GPU objects.
	for _, p := range r.passes {
		if !p.fragmentMode && p.autoDispatch && p.autoTargetVar != nil && p.autoTargetVar.kind == GPGPUVarTexture2D {
			dx := max((width+p.workgroupSize[0]-1)/p.workgroupSize[0], 1)
			dy := max((height+p.workgroupSize[1]-1)/p.workgroupSize[1], 1)
			if err := r.validateDispatch(p.name, [3]uint32{dx, dy, 1}); err != nil {
				return err
			}
		}
	}

	usage := r.texture2DUsage()
	for _, v := range r.vars {
		if v.kind != GPGPUVarTexture2D {
			continue
		}
		if v.width == width && v.height == height {
			continue
		}
		slots := 2
		if v.singleBuffered {
			slots = 1
		}
		entry := pending2D{v: v}
		for s := range slots {
			tLabel := fmt.Sprintf("%s.tex2d.%s[%d]", r.label, v.name, s)
			tex, err := r.dev.CreateTexture(r.cx, gpu.TextureDesc{
				Label:     tLabel,
				Dimension: gpu.Dim2D,
				Width:     width,
				Height:    height,
				MipLevels: 1,
				Format:    v.format,
				Usage:     usage,
				Retained:  r.retained,
			})
			if err != nil {
				created = append(created, entry)
				return rollback(err)
			}
			entry.tex[s] = tex
			entry.trackID[s] = trackGPUResource(r.cx, GPUResource{
				Label:  tLabel,
				Kind:   GPUResourceTexture,
				Bytes:  v.format.ByteSize(width, height),
				Format: v.format.String(),
				Owner:  "gpgpu",
			})
			entry.gpuTex[s] = &GPUTexture{
				tex:       tex,
				width:     width,
				height:    height,
				mipLevels: 1,
				format:    v.format,
			}
		}
		created = append(created, entry)
	}

	if len(created) == 0 {
		return nil
	}

	// Commit swap: release cached bind groups first, then swap and release old
	// textures.
	for _, p := range r.passes {
		p.clearBindGroupCache()
	}
	for _, c := range created {
		v := c.v
		for s := range 2 {
			if v.tex2DTrackID[s] != 0 {
				untrackGPUResource(v.tex2DTrackID[s])
			}
			if v.tex2D[s] != nil {
				_ = v.tex2D[s].Close()
			}
		}
		v.tex2D = c.tex
		v.tex2DTrackID = c.trackID
		v.gpuTex2D = c.gpuTex
		v.width = width
		v.height = height
		v.cur = 0
	}
	for _, p := range r.passes {
		if !p.fragmentMode && p.autoDispatch && p.autoTargetVar != nil && p.autoTargetVar.kind == GPGPUVarTexture2D {
			p.dispatch = computeAutoDispatch(p.autoTargetVar, p.workgroupSize)
		}
	}
	return nil
}

func (p *ComputePass) clearBindGroupCache() {
	for i := range p.bgCache {
		if p.bgCache[i].bg != nil {
			_ = p.bgCache[i].bg.Close()
		}
	}
	p.bgCache = p.bgCache[:0]
}

func (p *ComputePass) close() error {
	if p == nil {
		return nil
	}
	var err error
	for i := range p.bgCache {
		if p.bgCache[i].bg != nil {
			err = errors.Join(err, p.bgCache[i].bg.Close())
		}
	}
	p.bgCache = nil
	if p.computePipe != nil {
		err = errors.Join(err, p.computePipe.Close())
		p.computePipe = nil
	}
	if p.renderPipe != nil {
		err = errors.Join(err, p.renderPipe.Close())
		p.renderPipe = nil
	}
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	return err
}

// Close releases every GPU buffer, texture, sampler, bind group, bind group
// layout, and pipeline owned by r and removes every allocation from
// [Resources]. Calling Close on a nil receiver or more than once is safe and
// returns nil.
func (r *GPGPURunner) Close() error {
	if r == nil || r.closed {
		return nil
	}
	r.closed = true

	var err error
	for _, p := range r.passes {
		err = errors.Join(err, p.close())
	}
	r.passes = nil
	r.passByName = nil

	for _, v := range r.vars {
		for s := range 2 {
			if v.bufTrackID[s] != 0 {
				untrackGPUResource(v.bufTrackID[s])
				v.bufTrackID[s] = 0
			}
			if v.buf[s] != nil {
				err = errors.Join(err, v.buf[s].Close())
				v.buf[s] = nil
			}
			if v.tex2DTrackID[s] != 0 {
				untrackGPUResource(v.tex2DTrackID[s])
				v.tex2DTrackID[s] = 0
			}
			if v.tex2D[s] != nil {
				err = errors.Join(err, v.tex2D[s].Close())
				v.tex2D[s] = nil
			}
			v.gpuTex2D[s] = nil
		}
		if v.tex3DTrackID != 0 {
			untrackGPUResource(v.tex3DTrackID)
			v.tex3DTrackID = 0
		}
		if v.tex3D != nil {
			err = errors.Join(err, v.tex3D.Close())
			v.tex3D = nil
		}
		v.gpuTex3D = nil
		if v.sampler != nil {
			err = errors.Join(err, v.sampler.Close())
			v.sampler = nil
		}
	}
	r.vars = nil
	r.varByName = nil

	for _, u := range r.uniforms {
		if u.trackID != 0 {
			untrackGPUResource(u.trackID)
			u.trackID = 0
		}
		if u.buf != nil {
			err = errors.Join(err, u.buf.Close())
			u.buf = nil
		}
	}
	r.uniforms = nil
	r.uniformByName = nil

	if r.defaultSampler != nil {
		err = errors.Join(err, r.defaultSampler.Close())
		r.defaultSampler = nil
	}

	return err
}

func resolveGPGPUTextureFormat(dev *gpu.Device, varName string, format gpu.TextureFormat) (gpu.TextureFormat, uint32, error) {
	if format == gpu.FormatUndefined {
		format = gpu.FormatRGBA16Float
	}
	var bpp uint32
	switch format {
	case gpu.FormatRGBA8Unorm:
		bpp = 4
	case gpu.FormatR32Float:
		bpp = 4
	case gpu.FormatRGBA16Float:
		bpp = 8
	case gpu.FormatRGBA32Float:
		bpp = 16
	default:
		return gpu.FormatUndefined, 0, fmt.Errorf("%w: variable %q unsupported GPGPU texture format %s (supported: RGBA16Float, RGBA32Float, R32Float, RGBA8Unorm)", ErrInvalidGPGPU, varName, format)
	}
	if !dev.SupportsFormat(format) {
		return gpu.FormatUndefined, 0, gpu.Error{
			Code:    gpu.ErrUnsupported,
			Message: fmt.Sprintf("render3d: variable %q texture format %s is not supported on this device", varName, format),
		}
	}
	return format, bpp, nil
}

func packVolumeRows256(tight []byte, width, height, depth, bpp, bytesPerRow uint32) []byte {
	rowBytes := int(width * bpp)
	out := make([]byte, int(bytesPerRow)*int(height)*int(depth))
	for z := range int(depth) {
		for y := range int(height) {
			srcOff := (z*int(height) + y) * rowBytes
			dstOff := (z*int(height) + y) * int(bytesPerRow)
			copy(out[dstOff:dstOff+rowBytes], tight[srcOff:srcOff+rowBytes])
		}
	}
	return out
}

func gpgpuAlignUpU64(n, align uint64) uint64 {
	if align == 0 {
		return n
	}
	rem := n % align
	if rem == 0 {
		return n
	}
	return n + (align - rem)
}

func gpgpuAlignUp256(n uint32) uint32 {
	if n == 0 {
		return 256
	}
	return (n + 255) &^ 255
}

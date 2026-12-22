package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// LensUniformSize is the byte size of the uniform block read by [LensWGSL] (5 vec4<f32> = 80 bytes).
	LensUniformSize = 80

	lensMaxCoeff         = 16.0
	lensMinScale         = 1.0 / 16.0
	lensMaxScale         = 16.0
	lensGrainFrameWrap   = 1 << 24
	lensDefaultParamCap  = 16
	lensMaxCachedBGs     = 8
	lensMaxUnframedRet   = 32
)

// LensConfig configures the native 3D GPU [LensPass] (radial Brown-Conrady distortion,
// radial chromatic aberration, smooth vignette, and deterministic zero-mean film grain).
// It operates on display-referred (post-tonemap) LDR premultiplied color, matching pkg/postfx
// and scenemodel.Lens so GPU output matches CPU reference rendering within tight tolerance.
type LensConfig struct {
	// DistortionK1 is the quadratic radial distortion coefficient (positive = barrel, negative = pincushion).
	// Clamped to [-16, 16]; non-finite values fail Validate and normalize to 0.
	DistortionK1 float32
	// DistortionK2 is the quartic radial distortion coefficient. Clamped to [-16, 16].
	DistortionK2 float32
	// DistortionScale zooms the distorted sample coordinates (>1 zooms in to crop transparent corners; <1 zooms out).
	// Zero defaults to 1.0; positive values clamp to [1/16, 16].
	DistortionScale float32

	// ChromaticAberration is the radial red/blue channel offset as a fraction of the half-diagonal at the corners.
	ChromaticAberration float32
	// ChromaticCenter is the normalized optical center in [0, 1]^2. (0, 0) defaults to (0.5, 0.5).
	ChromaticCenter math3d.Vec2

	// VignetteStrength controls how far corners blend toward VignetteColor, in [0, 1].
	VignetteStrength float32
	// VignetteRadius is the normalized distance from center (0 at center, 1 at corners) where vignette starts.
	VignetteRadius float32
	// VignetteSoftness is the normalized distance over which vignette eases in.
	VignetteSoftness float32
	// VignetteColor is the display sRGB RGB color corners blend toward (default black).
	VignetteColor math3d.Vec3

	// GrainStrength is the zero-mean luminance noise amplitude in [0, 1].
	GrainStrength float32
	// GrainSize is the grain cell size in frame pixels (<= 0 defaults to 1).
	GrainSize float32
	// GrainSeed selects the deterministic noise pattern.
	GrainSeed int
	// GrainFrame advances the deterministic grain pattern per frame (wrapped modulo 2^24).
	GrainFrame int
	// UseContextFrame uses PostContext.FrameIndex instead of GrainFrame when executed through [PostComposer].
	UseContextFrame bool
}

// Active reports whether any of the four lens effects is currently enabled by c.
func (c LensConfig) Active() bool {
	hasDist := c.DistortionK1 != 0 || c.DistortionK2 != 0 || (c.DistortionScale > 0 && c.DistortionScale != 1)
	hasCA := c.ChromaticAberration != 0
	hasVig := c.VignetteStrength > 0
	hasGrain := c.GrainStrength > 0
	return hasDist || hasCA || hasVig || hasGrain
}

// Validate checks that all numeric fields in c are finite and within valid ranges.
// Errors wrap [ErrInvalidPostProcess].
func (c LensConfig) Validate() error {
	if !finite(c.DistortionK1) {
		return fmt.Errorf("%w: lens DistortionK1 %v must be finite", ErrInvalidPostProcess, c.DistortionK1)
	}
	if !finite(c.DistortionK2) {
		return fmt.Errorf("%w: lens DistortionK2 %v must be finite", ErrInvalidPostProcess, c.DistortionK2)
	}
	if !finite(c.DistortionScale) || c.DistortionScale < 0 {
		return fmt.Errorf("%w: lens DistortionScale %v must be finite and >= 0", ErrInvalidPostProcess, c.DistortionScale)
	}
	if !finite(c.ChromaticAberration) {
		return fmt.Errorf("%w: lens ChromaticAberration %v must be finite", ErrInvalidPostProcess, c.ChromaticAberration)
	}
	if !finite(c.ChromaticCenter.X) || !finite(c.ChromaticCenter.Y) {
		return fmt.Errorf("%w: lens ChromaticCenter %v must be finite", ErrInvalidPostProcess, c.ChromaticCenter)
	}
	if !finite(c.VignetteStrength) || c.VignetteStrength < 0 || c.VignetteStrength > 1 {
		return fmt.Errorf("%w: lens VignetteStrength %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.VignetteStrength)
	}
	if !finite(c.VignetteRadius) {
		return fmt.Errorf("%w: lens VignetteRadius %v must be finite", ErrInvalidPostProcess, c.VignetteRadius)
	}
	if !finite(c.VignetteSoftness) || c.VignetteSoftness < 0 {
		return fmt.Errorf("%w: lens VignetteSoftness %v must be finite and >= 0", ErrInvalidPostProcess, c.VignetteSoftness)
	}
	if !finite3(c.VignetteColor) {
		return fmt.Errorf("%w: lens VignetteColor %v must be finite", ErrInvalidPostProcess, c.VignetteColor)
	}
	if !finite(c.GrainStrength) || c.GrainStrength < 0 || c.GrainStrength > 1 {
		return fmt.Errorf("%w: lens GrainStrength %v must be finite and in [0, 1]", ErrInvalidPostProcess, c.GrainStrength)
	}
	if !finite(c.GrainSize) || c.GrainSize < 0 {
		return fmt.Errorf("%w: lens GrainSize %v must be finite and >= 0", ErrInvalidPostProcess, c.GrainSize)
	}
	return nil
}

func (c LensConfig) normalized() LensConfig {
	clampCoeff := func(k float32) float32 {
		if !finite(k) {
			return 0
		}
		if k < -lensMaxCoeff {
			return -lensMaxCoeff
		}
		if k > lensMaxCoeff {
			return lensMaxCoeff
		}
		return k
	}
	c.DistortionK1 = clampCoeff(c.DistortionK1)
	c.DistortionK2 = clampCoeff(c.DistortionK2)
	if !finite(c.DistortionScale) || c.DistortionScale <= 0 {
		c.DistortionScale = 1.0
	} else if c.DistortionScale < lensMinScale {
		c.DistortionScale = lensMinScale
	} else if c.DistortionScale > lensMaxScale {
		c.DistortionScale = lensMaxScale
	}
	if !finite(c.ChromaticAberration) {
		c.ChromaticAberration = 0
	}
	if !finite(c.ChromaticCenter.X) || !finite(c.ChromaticCenter.Y) ||
		math.Abs(float64(c.ChromaticCenter.X)) >= 1e6 || math.Abs(float64(c.ChromaticCenter.Y)) >= 1e6 ||
		(c.ChromaticCenter.X == 0 && c.ChromaticCenter.Y == 0) {
		c.ChromaticCenter = math3d.Vec2{X: 0.5, Y: 0.5}
	}
	c.VignetteStrength = clamp01(c.VignetteStrength)
	if !finite(c.VignetteRadius) {
		c.VignetteRadius = 0.5
	}
	if !finite(c.VignetteSoftness) || c.VignetteSoftness < 0 {
		c.VignetteSoftness = 0
	}
	c.VignetteColor = math3d.Vec3{
		X: clamp01(c.VignetteColor.X),
		Y: clamp01(c.VignetteColor.Y),
		Z: clamp01(c.VignetteColor.Z),
	}
	c.GrainStrength = clamp01(c.GrainStrength)
	if !finite(c.GrainSize) || c.GrainSize <= 0 || c.GrainSize >= 1e30 {
		c.GrainSize = 1.0
	} else if c.GrainSize < 0.001 {
		c.GrainSize = 0.001
	}
	return c
}

// LensWGSL is the portable vertexless fullscreen WGSL shader used by [LensPass].
// It fuses radial Brown-Conrady distortion, radial chromatic aberration, smooth vignette,
// and deterministic integer-safe film grain in one pass matching pkg/postfx.
const LensWGSL = `struct LensParams {
	distortion: vec4<f32>, // x=k1, y=k2, z=scale, w=has_distortion
	chroma: vec4<f32>,     // x=amount, y=center_x, z=center_y, w=has_chroma
	vignette: vec4<f32>,   // x=strength, y=radius, z=softness, w=encode_linear_for_srgb
	vig_color: vec4<f32>,  // rgb=color, w=has_vignette
	grain: vec4<f32>,      // x=strength, y=size, z=seed, w=frame
}

@group(0) @binding(0) var<uniform> u: LensParams;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

struct LensVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> LensVertexOut {
	var out: LensVertexOut;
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

fn lens_mod(x: f32, m: f32) -> f32 {
	return x - m * floor(x / m);
}

fn lens_grain_mix(h_in: f32) -> f32 {
	var h = lens_mod(h_in * 1669.0 + 1013.0, 4096.0);
	var hi = floor(h / 64.0);
	var lo = h - hi * 64.0;
	var nlo = lens_mod(hi + lo * lo * 7.0 + lo * 19.0 + 11.0, 64.0);
	h = lo * 64.0 + nlo;
	h = lens_mod(h * 2893.0 + 1361.0, 4096.0);
	hi = floor(h / 64.0);
	lo = h - hi * 64.0;
	nlo = lens_mod(hi + lo * lo * 13.0 + lo * 29.0 + 23.0, 64.0);
	return lo * 64.0 + nlo;
}

fn lens_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn lens_sample_base(p: vec2<f32>, size: vec2<f32>) -> vec4<f32> {
	if (!(p.x >= 0.0 && p.x < size.x && p.y >= 0.0 && p.y < size.y)) {
		return vec4<f32>(0.0, 0.0, 0.0, 0.0);
	}
	return textureSampleLevel(src_tex, src_samp, p / size, 0.0);
}

fn lens_sample_distorted(p: vec2<f32>, size: vec2<f32>, half_diag: f32) -> vec4<f32> {
	if (u.distortion.w < 0.5) {
		return lens_sample_base(p, size);
	}
	let center = size * 0.5;
	let d = p - center;
	let r = length(d) / half_diag;
	let r2 = r * r;
	let factor = (1.0 + u.distortion.x * r2 + u.distortion.y * r2 * r2) / u.distortion.z;
	return lens_sample_base(center + d * factor, size);
}

@fragment
fn fs_main(in: LensVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src_tex);
	let size = vec2<f32>(max(f32(dims.x), 1.0), max(f32(dims.y), 1.0));
	let pos = in.uv * size;
	let half_diag = max(length(size) * 0.5, 0.0001);

	var c = lens_sample_distorted(pos, size, half_diag);

	if (u.chroma.w > 0.5) {
		let ca_center = u.chroma.yz * size;
		let d = pos - ca_center;
		let r = length(d) / half_diag;
		let shift = clamp(u.chroma.x * r * r, -1e6, 1e6);
		let cr = lens_sample_distorted(pos + d * shift, size, half_diag);
		let cb = lens_sample_distorted(pos - d * shift, size, half_diag);
		let a = clamp(c.a, 0.0, 1.0);
		c = vec4<f32>(clamp(cr.r, 0.0, a), clamp(c.g, 0.0, a), clamp(cb.b, 0.0, a), a);
	}

	if (u.vig_color.w > 0.5) {
		let d = length(pos - size * 0.5) / half_diag;
		let t = clamp((d - u.vignette.y) / max(u.vignette.z, 0.0001), 0.0, 1.0);
		let k = t * t * (3.0 - 2.0 * t) * clamp(u.vignette.x, 0.0, 1.0);
		let vc = clamp(u.vig_color.rgb, vec3<f32>(0.0), vec3<f32>(1.0));
		c = c + (vec4<f32>(vc * c.a, c.a) - c) * k;
	}

	if (u.grain.x > 0.0 && c.a > 0.0) {
		let cell = max(u.grain.y, 0.001);
		var qx = floor(pos.x / cell);
		if (!(abs(qx) < 16777216.0)) {
			qx = 0.0;
		}
		var qy = floor(pos.y / cell);
		if (!(abs(qy) < 16777216.0)) {
			qy = 0.0;
		}
		let cx = lens_mod(qx, 4096.0);
		let cy = lens_mod(qy, 4096.0);
		var seed = u.grain.z;
		if (!(abs(seed) < 16777216.0)) {
			seed = 0.0;
		}
		var frame = u.grain.w;
		if (!(abs(frame) < 16777216.0)) {
			frame = 0.0;
		}
		let s0 = lens_mod(floor(seed), 4096.0);
		let s1 = lens_mod(floor(seed / 4096.0), 4096.0);
		let f0 = lens_mod(floor(frame), 4096.0);
		let f1 = lens_mod(floor(frame / 4096.0), 4096.0);
		var h = lens_grain_mix(cx);
		h = lens_grain_mix(lens_mod(h + cy, 4096.0));
		h = lens_grain_mix(lens_mod(h + s0, 4096.0));
		h = lens_grain_mix(lens_mod(h + f0, 4096.0));
		if (s1 != 0.0 || f1 != 0.0) {
			h = lens_grain_mix(lens_mod(h + s1, 4096.0));
			h = lens_grain_mix(lens_mod(h + f1, 4096.0));
		}
		let n = (h + 0.5) / 2048.0 - 1.0;
		let a = clamp(c.a, 0.0, 1.0);
		let rgb = clamp(c.rgb / max(c.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
		let out_rgb = clamp(rgb + vec3<f32>(n * u.grain.x), vec3<f32>(0.0), vec3<f32>(1.0));
		c = vec4<f32>(out_rgb * a, a);
	}

	if (u.vignette.w > 0.5) {
		if (c.a > 0.0) {
			let a = clamp(c.a, 0.0, 1.0);
			let rgb = clamp(c.rgb / max(c.a, 1e-6), vec3<f32>(0.0), vec3<f32>(1.0));
			let lin = vec3<f32>(
				lens_srgb_to_linear(rgb.r),
				lens_srgb_to_linear(rgb.g),
				lens_srgb_to_linear(rgb.b),
			);
			return vec4<f32>(lin * a, a);
		}
		let lin = vec3<f32>(
			lens_srgb_to_linear(c.r),
			lens_srgb_to_linear(c.g),
			lens_srgb_to_linear(c.b),
		);
		return vec4<f32>(lin, 0.0);
	}
	return c;
}
`

// LensPassOptions configures [NewLensPass].
type LensPassOptions struct {
	// Label names GPU resources and debug groups (defaults to "lens").
	Label string
	// TargetFormat optionally pre-warms the render pipeline for this target format.
	// Pipelines for additional formats are compiled lazily on demand.
	TargetFormat gpu.TextureFormat
	// NearestFilter selects nearest-neighbor sampling instead of bilinear filtering
	// (matching pkg/postfx's CPU Reference pixel-for-pixel even across 1-pixel step edges).
	NearestFilter bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config sets the initial lens parameters.
	Config LensConfig
}

type lensPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type lensBGEntry struct {
	src   *gpu.Texture
	epoch uint32
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
}

type lensRetiredResource struct {
	buf   *gpu.Buffer
	group *gpu.BindGroup
	scope *core.Scope
	bytes uint64
}

// LensPass executes radial lens distortion, chromatic aberration, vignette, and film grain
// natively on the GPU in a single WGSL fullscreen pass on display-referred LDR (post-tonemap)
// color. It implements [PostPass] and uses a dynamic-offset uniform ring buffer so multiple
// draws within the same command encoder never overwrite each other and steady-state execution
// performs zero heap allocations.
type LensPass struct {
	cx            *core.Scope
	baseScope     *core.Scope
	dev           *gpu.Device
	label         string
	debugLabel    string
	retained      bool
	nearestFilter bool
	enabled       bool
	cfg           LensConfig

	shaderMod *gpu.ShaderModule
	sampler   *gpu.Sampler
	layout    *gpu.BindGroupLayout
	pipes     []lensPipeEntry

	paramScope   *core.Scope
	paramBuf     *gpu.Buffer
	paramTrackID uint64
	paramAlign   uint64
	paramCap     int
	paramCursor  int
	frameStarted bool

	bgCache        []lensBGEntry
	retired        []lensRetiredResource
	retiredBytes   uint64
	retiredTrackID uint64

	scratch     [LensUniformSize]byte
	slot0Bytes  [LensUniformSize]byte
	slot0Dev    *gpu.Device
	slot0Buf    *gpu.Buffer
	slot0Epoch  uint32
	slot0Valid  bool
	dynOff      [1]uint32
	colorAtt    [1]gpu.ColorAttachment
	closed      bool
}

// NewLensPass creates a native GPU WGSL [LensPass] on dev scoped to cx.
func NewLensPass(cx *core.Scope, dev *gpu.Device, opts LensPassOptions) (*LensPass, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if err := opts.Config.Validate(); err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(LensWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile lens shader: %w", err)
	}
	label := opts.Label
	if label == "" {
		label = "lens"
	}

	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((LensUniformSize + align - 1) / align) * align

	baseScope := postChildScope(cx)
	paramScope := postChildScope(baseScope)

	p := &LensPass{
		cx:            cx,
		baseScope:     baseScope,
		dev:           dev,
		label:         label,
		debugLabel:    "render3d.post." + label,
		retained:      opts.Retained,
		nearestFilter: opts.NearestFilter,
		enabled:       true,
		cfg:           opts.Config.normalized(),
		shaderMod:     mod,
		paramScope:    paramScope,
		paramAlign:    align,
		paramCap:      lensDefaultParamCap,
	}

	filter := gpu.FilterLinear
	if opts.NearestFilter {
		filter = gpu.FilterNearest
	}
	postRunInScope(baseScope, func() {
		p.sampler, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:     label + ".sampler",
			MinFilter: filter,
			MagFilter: filter,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
			Retained:  opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	postRunInScope(baseScope, func() {
		p.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	paramBytes := uint64(p.paramCap) * p.paramAlign
	postRunInScope(paramScope, func() {
		p.paramBuf, err = dev.CreateBuffer(paramScope, gpu.BufferDesc{
			Label:    label + ".params",
			Size:     paramBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	postRunInScope(baseScope, func() {
		p.paramTrackID = trackGPUResource(baseScope, GPUResource{
			Label: label + ".params",
			Kind:  GPUResourceBuffer,
			Bytes: paramBytes,
			Owner: "post_lens",
		})
	})

	if opts.TargetFormat != gpu.FormatUndefined {
		if _, err := p.pipelineForFormat(dev, opts.TargetFormat); err != nil {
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

// Name returns the pass label used by [PostComposer] for debug groups, GPU timing, and frame capture.
func (p *LensPass) Name() string {
	if p == nil {
		return "lens"
	}
	return p.label
}

// Enabled reports whether p executes when scheduled in a [PostComposer].
func (p *LensPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled toggles whether p executes when scheduled in a [PostComposer].
func (p *LensPass) SetEnabled(enabled bool) {
	if p == nil {
		return
	}
	p.enabled = enabled
}

// RequiredInputs returns [PostInputNone] because [LensPass] only samples SrcColor.
func (p *LensPass) RequiredInputs() PostInputMask {
	return PostInputNone
}

// Resize is a no-op for [LensPass] because the shader reads texture dimensions dynamically.
func (p *LensPass) Resize(_ *gpu.Device, w, h uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: lens pass is not valid", ErrInvalidPostProcess)
	}
	return postValidateSize(w, h)
}

// Config returns the active normalized [LensConfig].
func (p *LensPass) Config() LensConfig {
	if p == nil {
		return LensConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the lens parameters with zero heap allocations.
func (p *LensPass) SetConfig(cfg LensConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: lens pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// SetGrainFrame updates the film grain frame counter (wrapped modulo 2^24 to preserve float32 precision).
func (p *LensPass) SetGrainFrame(frame int) {
	if p == nil {
		return
	}
	p.cfg.GrainFrame = frame % lensGrainFrameWrap
}

// Valid reports whether p's core GPU resources are open and live.
func (p *LensPass) Valid() bool {
	return p != nil && !p.closed && p.sampler.Valid() && p.layout.Valid() && p.paramBuf.Valid()
}

// BeginFrame resets the dynamic uniform ring cursor and releases any buffers or bind groups
// retired during earlier frames.
func (p *LensPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.paramCursor = 0
	p.drainRetired()
}

func (p *LensPass) pipelineForFormat(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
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
	pipeLabel := p.label + ".pipeline." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	postRunInScope(p.baseScope, func() {
		pipe, err = dev.CreatePipeline(p.baseScope, gpu.PipelineDesc{
			Label:       pipeLabel,
			Vertex:      gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "vs_main"},
			Fragment:    gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "fs_main"},
			Layouts:     []*gpu.BindGroupLayout{p.layout},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			Targets:     []gpu.ColorTargetState{{Format: dstFmt, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    p.retained,
		})
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, "post_lens")
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt {
			untrackGPUResource(p.pipes[i].trackID)
			p.pipes[i] = lensPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, lensPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *LensPass) allocUniformSlot(dev *gpu.Device) (uint32, error) {
	if p.paramCursor >= p.paramCap {
		if !p.frameStarted && p.paramCap >= 256 {
			// Unframed caller: wrap ring rather than growing unboundedly.
			p.paramCursor = 0
		} else {
			if err := p.growParamRing(dev); err != nil {
				return 0, err
			}
		}
	}
	off := uint32(uint64(p.paramCursor) * p.paramAlign)
	p.paramCursor++
	return off, nil
}

func (p *LensPass) growParamRing(dev *gpu.Device) error {
	newCap := p.paramCap * 2
	if newCap < lensDefaultParamCap {
		newCap = lensDefaultParamCap
	}
	newBytes := uint64(newCap) * p.paramAlign
	nextScope := postChildScope(p.baseScope)
	var (
		nextBuf *gpu.Buffer
		err     error
	)
	postRunInScope(nextScope, func() {
		nextBuf, err = dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".params",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(nextScope)
		return err
	}
	oldBytes := uint64(p.paramCap) * p.paramAlign
	p.retireResource(lensRetiredResource{buf: p.paramBuf, scope: p.paramScope, bytes: oldBytes})
	// Retire cached bind groups referencing the old uniform buffer without closing mid-encoder.
	for i := range p.bgCache {
		p.retireResource(lensRetiredResource{group: p.bgCache[i].group, scope: p.bgCache[i].scope})
		p.bgCache[i] = lensBGEntry{}
	}
	p.bgCache = p.bgCache[:0]

	p.paramScope = nextScope
	p.paramBuf = nextBuf
	p.paramCap = newCap
	p.paramCursor = 0
	updateGPUResource(p.paramTrackID, GPUResource{
		Label: p.label + ".params",
		Kind:  GPUResourceBuffer,
		Bytes: newBytes,
		Owner: "post_lens",
	})
	return nil
}

func (p *LensPass) bindGroupFor(dev *gpu.Device, src *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := src.Epoch()
	for i := range p.bgCache {
		e := &p.bgCache[i]
		if e.src == src && e.epoch == epoch && e.buf == p.paramBuf && e.group.Valid() {
			return e.group, nil
		}
	}
	bgScope := postChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	postRunInScope(bgScope, func() {
		bg, err = dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  p.label + ".bg",
			Layout: p.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.paramBuf, Size: LensUniformSize},
				{Binding: 1, Texture: src},
				{Binding: 2, Sampler: p.sampler},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	// Replace stale entry for same src or prune dead entries.
	for i := range p.bgCache {
		if p.bgCache[i].src == src {
			p.retireResource(lensRetiredResource{group: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = lensBGEntry{src: src, epoch: epoch, buf: p.paramBuf, group: bg, scope: bgScope}
			return bg, nil
		}
	}
	if len(p.bgCache) >= lensMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = lensBGEntry{src: src, epoch: epoch, buf: p.paramBuf, group: bg, scope: bgScope}
		p.retireResource(lensRetiredResource{group: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, lensBGEntry{src: src, epoch: epoch, buf: p.paramBuf, group: bg, scope: bgScope})
	return bg, nil
}

func (p *LensPass) retireResource(r lensRetiredResource) {
	if r.buf == nil && r.group == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if r.bytes > 0 {
		p.retiredBytes += r.bytes
		if p.retiredTrackID == 0 {
			postRunInScope(p.baseScope, func() {
				p.retiredTrackID = trackGPUResource(p.baseScope, GPUResource{
					Label: p.label + ".retired",
					Kind:  GPUResourceBuffer,
					Bytes: p.retiredBytes,
					Owner: "post_lens",
				})
			})
		} else {
			updateGPUResource(p.retiredTrackID, GPUResource{
				Label: p.label + ".retired",
				Kind:  GPUResourceBuffer,
				Bytes: p.retiredBytes,
				Owner: "post_lens",
			})
		}
	}
	if !p.frameStarted && len(p.retired) > lensMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			p.closeRetiredEntry(p.retired[i])
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = lensRetiredResource{}
		}
		p.retired = p.retired[:rem]
		p.syncRetiredTracking()
	}
}

func (p *LensPass) closeRetiredEntry(r lensRetiredResource) {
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

func (p *LensPass) syncRetiredTracking() {
	if p.retiredTrackID == 0 {
		return
	}
	if p.retiredBytes == 0 {
		untrackGPUResource(p.retiredTrackID)
		p.retiredTrackID = 0
		return
	}
	updateGPUResource(p.retiredTrackID, GPUResource{
		Label: p.label + ".retired",
		Kind:  GPUResourceBuffer,
		Bytes: p.retiredBytes,
		Owner: "post_lens",
	})
}

func (p *LensPass) drainRetired() error {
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
		p.retired[i] = lensRetiredResource{}
	}
	p.retired = p.retired[:0]
	p.retiredBytes = 0
	p.syncRetiredTracking()
	return err
}

func (p *LensPass) encodeUniforms(frame int, encodeLinearForSRGB bool) {
	c := p.cfg
	var hasDist, hasCA, hasVig, encLin float32
	if c.DistortionK1 != 0 || c.DistortionK2 != 0 || c.DistortionScale != 1.0 {
		hasDist = 1.0
	}
	if c.ChromaticAberration != 0 {
		hasCA = 1.0
	}
	if c.VignetteStrength > 0 {
		hasVig = 1.0
	}
	if encodeLinearForSRGB {
		encLin = 1.0
	}
	wrappedFrame := frame % lensGrainFrameWrap
	vals := [20]float32{
		c.DistortionK1, c.DistortionK2, c.DistortionScale, hasDist,
		c.ChromaticAberration, c.ChromaticCenter.X, c.ChromaticCenter.Y, hasCA,
		c.VignetteStrength, c.VignetteRadius, c.VignetteSoftness, encLin,
		c.VignetteColor.X, c.VignetteColor.Y, c.VignetteColor.Z, hasVig,
		c.GrainStrength, c.GrainSize, float32(c.GrainSeed), float32(wrappedFrame),
	}
	for i, v := range vals {
		binary.LittleEndian.PutUint32(p.scratch[i*4:], math.Float32bits(v))
	}
}

// Execute implements [PostPass], recording the GPU lens pass from ctx.SrcColor into ctx.DstColor.
func (p *LensPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: lens pass is not valid", ErrInvalidPostProcess)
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
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: lens pass GPU resources are not valid"}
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
	off, err := p.allocUniformSlot(dev)
	if err != nil {
		return err
	}
	bg, err := p.bindGroupFor(dev, ctx.SrcColor)
	if err != nil {
		return err
	}

	frame := p.cfg.GrainFrame
	if p.cfg.UseContextFrame {
		frame = int(ctx.FrameIndex % lensGrainFrameWrap)
	}
	// When reading display-encoded non-sRGB LDR color and writing to a hardware sRGB target,
	// convert the final display RGB back to linear so hardware sRGB encodes once without double gamma.
	srcFmt := ctx.SrcColor.Desc().Format
	encodeLinearForSRGB := dstFmt.IsSRGB() && !srcFmt.IsSRGB() && !srcFmt.IsFloat()
	p.encodeUniforms(frame, encodeLinearForSRGB)
	epoch := dev.Epoch()
	if off != 0 || !p.slot0Valid || p.slot0Dev != dev || p.slot0Buf != p.paramBuf || p.slot0Epoch != epoch || p.slot0Bytes != p.scratch {
		dev.WriteBuffer(p.paramBuf, uint64(off), p.scratch[:])
		if off == 0 {
			p.slot0Bytes = p.scratch
			p.slot0Dev = dev
			p.slot0Buf = p.paramBuf
			p.slot0Epoch = epoch
			p.slot0Valid = true
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: ctx.DstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.label,
		ColorAttachments: p.colorAtt[:],
	})
	if pass == nil {
		return fmt.Errorf("%w: failed to begin lens render pass", ErrInvalidPostProcess)
	}
	pushPassDebugGroup(pass, p.debugLabel)
	pass.SetPipeline(pipe)
	p.dynOff[0] = off
	pass.SetBindGroup(0, bg, p.dynOff[:]...)
	pass.Draw(3, 0)
	popPassDebugGroup(pass)
	pass.End()
	return nil
}

// Apply is a standalone helper that runs [LensPass] directly from srcColor to dstColor
// (or the swapchain when dstColor is nil) without requiring a [PostComposer].
func (p *LensPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, dstColor *gpu.Texture) error {
	var outFmt gpu.TextureFormat
	var w, h uint32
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

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *LensPass) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.drainRetired())
	for i := range p.bgCache {
		if p.bgCache[i].group != nil {
			err = errors.Join(err, p.bgCache[i].group.Close())
		}
		disposeScope(p.bgCache[i].scope)
		p.bgCache[i] = lensBGEntry{}
	}
	p.bgCache = nil
	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
	}
	p.pipes = nil
	untrackGPUResource(p.paramTrackID)
	p.paramTrackID = 0
	if p.paramBuf != nil {
		err = errors.Join(err, p.paramBuf.Close())
		p.paramBuf = nil
	}
	disposeScope(p.paramScope)
	p.paramScope = nil
	if p.layout != nil {
		err = errors.Join(err, p.layout.Close())
		p.layout = nil
	}
	if p.sampler != nil {
		err = errors.Join(err, p.sampler.Close())
		p.sampler = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

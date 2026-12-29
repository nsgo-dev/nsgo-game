package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Variance Shadow Map (VSM) constants (#4270).
const (
	// VSMShadowUniformSize is the byte size of [VSMShadowUniforms.Encode] and the WGSL VSMShadowUniforms struct: light_view_proj (64) + to_light (16) + vsm_params (16) = 96 bytes.
	VSMShadowUniformSize = 96

	defaultVSMMinVariance         float32 = 1e-4
	defaultVSMLightBleedReduction float32 = 0.2
	defaultVSMBlurRadius          float32 = 1.5
)

// vsmMomentCasterWGSL writes depth moments (d, d*d) where d = clamp(clip.z / clip.w, 0, 1) into a FormatRGBA16Float moment target.
const vsmMomentCasterWGSL = `
struct VSMCasterUniform {
	light_mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> caster: VSMCasterUniform;

struct VSMVertexIn {
	@location(0) position: vec3<f32>,
}

struct VSMVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) depth: f32,
}

@vertex
fn vs_vsm_caster(in: VSMVertexIn) -> VSMVertexOut {
	var out: VSMVertexOut;
	let clip = caster.light_mvp * vec4<f32>(in.position, 1.0);
	out.clip = clip;
	out.depth = clip.z / max(clip.w, 1e-6);
	return out;
}

@fragment
fn fs_vsm_caster(in: VSMVertexOut) -> @location(0) vec4<f32> {
	let d = clamp(in.depth, 0.0, 1.0);
	return vec4<f32>(d, d * d, 0.0, 1.0);
}
`

// vsmBlurWGSL performs a 9-tap separable Gaussian blur over the RG moment channels of a FormatRGBA16Float moment map.
const vsmBlurWGSL = `
struct VSMBlurUniform {
	step_uv: vec4<f32>,
}

@group(0) @binding(0) var<uniform> blur: VSMBlurUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_sampler: sampler;

struct VSMBlurOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_vsm_blur(@builtin(vertex_index) vid: u32) -> VSMBlurOut {
	var pos = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		pos = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		pos = vec2<f32>(-1.0, 3.0);
	}
	var out: VSMBlurOut;
	out.clip = vec4<f32>(pos, 0.0, 1.0);
	out.uv = vec2<f32>(pos.x * 0.5 + 0.5, 0.5 - pos.y * 0.5);
	return out;
}

@fragment
fn fs_vsm_blur(in: VSMBlurOut) -> @location(0) vec4<f32> {
	let s = blur.step_uv.xy;
	let w0: f32 = 0.22702703;
	let w1: f32 = 0.19459459;
	let w2: f32 = 0.12162162;
	let w3: f32 = 0.05405405;
	let w4: f32 = 0.01621622;
	var acc = textureSampleLevel(src_tex, src_sampler, in.uv, 0.0).rg * w0;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv + s * 1.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w1;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv - s * 1.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w1;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv + s * 2.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w2;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv - s * 2.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w2;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv + s * 3.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w3;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv - s * 3.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w3;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv + s * 4.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w4;
	acc = acc + textureSampleLevel(src_tex, src_sampler, clamp(in.uv - s * 4.0, vec2<f32>(0.0), vec2<f32>(1.0)), 0.0).rg * w4;
	return vec4<f32>(acc.x, acc.y, 0.0, 1.0);
}
`

// vsmShadowStructWGSL declares the uniform block shared by [VSMShadowWGSL] and [VSMShadowWGSLForGroup].
const vsmShadowStructWGSL = `struct VSMShadowUniforms {
	light_view_proj: mat4x4<f32>,
	to_light: vec4<f32>,
	vsm_params: vec4<f32>,
}
`

// vsmShadowSampleFnWGSL holds Chebyshev upper-bound visibility evaluation with light-bleed reduction.
const vsmShadowSampleFnWGSL = `
fn sample_vsm_shadow(world_pos: vec3<f32>, world_normal: vec3<f32>) -> f32 {
	let strength = clamp(vsm_shadow.to_light.w, 0.0, 1.0);
	if (strength <= 0.0) {
		return 1.0;
	}
	var n = vec3<f32>(0.0, 0.0, 0.0);
	let n_len = length(world_normal);
	if (n_len > 0.000001) {
		n = world_normal / n_len;
	}
	let l_len = length(vsm_shadow.to_light.xyz);
	var ndotl: f32 = 1.0;
	if (l_len > 0.000001 && n_len > 0.000001) {
		ndotl = max(dot(n, vsm_shadow.to_light.xyz / l_len), 0.0);
	}
	let slope_scale = 1.0 - ndotl;
	let biased_pos = world_pos + n * (vsm_shadow.vsm_params.x * (0.25 + 0.75 * slope_scale));
	let clip = vsm_shadow.light_view_proj * vec4<f32>(biased_pos, 1.0);
	if (clip.w <= 0.00001) {
		return 1.0;
	}
	let ndc = clip.xyz / clip.w;
	let uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
		return 1.0;
	}
	let d = clamp(ndc.z - vsm_shadow.vsm_params.w, 0.0, 1.0);
	let moments = textureSampleLevel(vsm_shadow_map, vsm_shadow_sampler, uv, 0.0).rg;
	var vis: f32 = 1.0;
	if (d > moments.x) {
		let variance = max(moments.y - moments.x * moments.x, vsm_shadow.vsm_params.y);
		let diff = d - moments.x;
		let p_max = variance / (variance + diff * diff);
		let bleed = clamp(vsm_shadow.vsm_params.z, 0.0, 0.99);
		vis = clamp((p_max - bleed) / max(1.0 - bleed, 0.0001), 0.0, 1.0);
	}
	return mix(1.0, vis, strength);
}
`

// VSMShadowWGSL declares the VSM uniform block, RGBA16Float moment texture and linear sampler at [ShadowGroup] (@group(3)), and sample_vsm_shadow(world_pos, world_normal) -> f32.
const VSMShadowWGSL = vsmShadowStructWGSL + `
@group(3) @binding(0) var<uniform> vsm_shadow: VSMShadowUniforms;
@group(3) @binding(1) var vsm_shadow_map: texture_2d<f32>;
@group(3) @binding(2) var vsm_shadow_sampler: sampler;
` + vsmShadowSampleFnWGSL

// VSMShadowWGSLForGroup returns [VSMShadowWGSL] with its bindings placed at @group(group).
func VSMShadowWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> vsm_shadow: VSMShadowUniforms;
@group(%[2]d) @binding(1) var vsm_shadow_map: texture_2d<f32>;
@group(%[2]d) @binding(2) var vsm_shadow_sampler: sampler;
%[3]s`, vsmShadowStructWGSL, group, vsmShadowSampleFnWGSL)
}

// LitPBRVSMShadowWGSL is [LitPBRWGSL] with a directional Variance Shadow Map at [ShadowGroup].
const LitPBRVSMShadowWGSL = litPBRPreludeWGSL + VSMShadowWGSL + litPBRVSMShadowFragmentHeadWGSL + litPBRSRGBEndingWGSL

// litPBRVSMShadowLinearWGSL is [LitPBRVSMShadowWGSL] writing linear color without sRGB encoding.
const litPBRVSMShadowLinearWGSL = litPBRPreludeWGSL + VSMShadowWGSL + litPBRVSMShadowFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

const litPBRVSMShadowFragmentHeadWGSL = litPBRFragmentPreambleWGSL + `	let vis = sample_vsm_shadow(in.world_pos, shade_n);
	let lit = shade_pbr_clearcoat_layered_shadows(
		in.world_pos,
		shade_n,
		shade_n,
		view_dir,
		pbr_draw.base_color.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		vec3<f32>(vis, vis, vis),
		vec4<f32>(1.0, 1.0, 1.0, 1.0),
		vec4<f32>(1.0, 1.0, 1.0, 1.0),
		pbr_draw.visibility.x,
		1.0,
	) + pbr_draw.emissive.rgb;
`

// NewLitPBRVSMShadowPipeline compiles [LitPBRVSMShadowWGSL] and creates a pipeline configured like [NewLitPBRPipeline] with vsmLayout ([VSMShadowMap.Layout]) added at [ShadowGroup].
func NewLitPBRVSMShadowPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, vsmLayout *gpu.BindGroupLayout, depthFormat gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: disposed scope"}
	}
	if vsmLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: NewLitPBRVSMShadowPipeline requires a VSM shadow bind group layout"}
	}
	return NewLitPBRPipelineWithOptions(cx, dev, camLayout, lightLayout, drawLayout, LitPBRPipelineOptions{VSMShadowLayout: vsmLayout, DepthFormat: depthFormat})
}

// VSMShadowConfig configures [NewVSMShadowMap].
type VSMShadowConfig struct {
	// Label prefixes GPU resources in capture tools.
	Label string
	// Resolution is the moment map width and height in texels (power of two in [MinShadowResolution, MaxShadowResolution]). Zero defaults to [DefaultShadowResolution].
	Resolution uint32
	// DepthBias subtracts a constant NDC [0, 1] bias during Chebyshev depth comparison.
	DepthBias float32
	// NormalBias offsets the shaded world position along its surface normal before light-space projection.
	NormalBias float32
	// BlurRadius scales the separable 9-tap Gaussian blur step size in texels. Zero defaults to 1.5; negative disables the blur pass.
	BlurRadius float32
	// MinVariance clamps the moment variance floor to prevent numerical noise on flat lit surfaces. Zero defaults to 1e-4.
	MinVariance float32
	// LightBleedReduction applies linear linstep cut-off in [0, 0.99] to the Chebyshev upper bound to suppress light bleeding across overlapping casters. Negative disables reduction; zero defaults to 0.2.
	LightBleedReduction float32
	// Strength controls shadow darkening in [0, 1]. Zero defaults to 1.
	Strength float32
	// CullMode sets face culling during the moment caster pass.
	CullMode gpu.CullMode
	// MaxCasters is the maximum number of [VSMShadowMap.DrawCaster] calls per shadow pass. Zero defaults to [DefaultShadowMaxCasters].
	MaxCasters uint32
	// Retained keeps resources alive across GPU device loss.
	Retained bool
}

// DefaultVSMShadowConfig returns a ready-to-use 1024x1024 VSM configuration with separable Gaussian blur and Chebyshev light-bleed reduction.
func DefaultVSMShadowConfig() VSMShadowConfig {
	return VSMShadowConfig{
		Resolution:          DefaultShadowResolution,
		DepthBias:           0.001,
		NormalBias:          0.02,
		BlurRadius:          defaultVSMBlurRadius,
		MinVariance:         defaultVSMMinVariance,
		LightBleedReduction: defaultVSMLightBleedReduction,
		Strength:            1,
		CullMode:            gpu.CullBack,
		MaxCasters:          DefaultShadowMaxCasters,
	}
}

func (c VSMShadowConfig) normalized() VSMShadowConfig {
	if c.Resolution == 0 {
		c.Resolution = DefaultShadowResolution
	}
	if c.MaxCasters == 0 {
		c.MaxCasters = DefaultShadowMaxCasters
	}
	if c.MinVariance == 0 {
		c.MinVariance = defaultVSMMinVariance
	}
	if c.BlurRadius == 0 {
		c.BlurRadius = defaultVSMBlurRadius
	}
	if c.LightBleedReduction == 0 {
		c.LightBleedReduction = defaultVSMLightBleedReduction
	}
	if c.Strength == 0 {
		c.Strength = 1
	}
	return c
}

// Validate checks that every field of c is valid. Errors wrap [ErrInvalidShadow].
func (c VSMShadowConfig) Validate() error {
	n := c.normalized()
	if err := validateShadowResolution(n.Resolution); err != nil {
		return err
	}
	if !finite(n.DepthBias) || n.DepthBias < 0 {
		return fmt.Errorf("%w: VSM DepthBias %v must be finite and non-negative", ErrInvalidShadow, n.DepthBias)
	}
	if !finite(n.NormalBias) || n.NormalBias < 0 {
		return fmt.Errorf("%w: VSM NormalBias %v must be finite and non-negative", ErrInvalidShadow, n.NormalBias)
	}
	if !finite(n.BlurRadius) {
		return fmt.Errorf("%w: VSM BlurRadius %v must be finite", ErrInvalidShadow, n.BlurRadius)
	}
	if !finite(n.MinVariance) || n.MinVariance < 0 {
		return fmt.Errorf("%w: VSM MinVariance %v must be finite and non-negative", ErrInvalidShadow, n.MinVariance)
	}
	if !finite(c.LightBleedReduction) || c.LightBleedReduction > 0.99 {
		return fmt.Errorf("%w: VSM LightBleedReduction %v must be finite and <= 0.99", ErrInvalidShadow, c.LightBleedReduction)
	}
	if !finite(c.Strength) || c.Strength < 0 || c.Strength > 1 {
		return fmt.Errorf("%w: VSM Strength %v must be in [0, 1]", ErrInvalidShadow, c.Strength)
	}
	if n.CullMode != gpu.CullNone && n.CullMode != gpu.CullFront && n.CullMode != gpu.CullBack {
		return fmt.Errorf("%w: invalid VSM CullMode %d", ErrInvalidShadow, n.CullMode)
	}
	return nil
}

// VSMShadowUniforms holds the packed uniform data matching VSMShadowUniforms in [VSMShadowWGSL].
type VSMShadowUniforms struct {
	LightViewProj       math3d.Mat4
	ToLight             math3d.Vec3
	Strength            float32
	NormalBias          float32
	MinVariance         float32
	LightBleedReduction float32
	DepthBias           float32
}

// Encode writes u into dst in the little-endian layout declared by [VSMShadowWGSL] and returns dst[:VSMShadowUniformSize].
func (u *VSMShadowUniforms) Encode(dst []byte) []byte {
	if len(dst) < VSMShadowUniformSize {
		panic("render3d: VSMShadowUniforms.Encode: dst shorter than VSMShadowUniformSize")
	}
	dst = dst[:VSMShadowUniformSize]
	for i, f := range u.LightViewProj {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(f))
	}
	putVec4(dst[64:], math3d.Vec4{X: u.ToLight.X, Y: u.ToLight.Y, Z: u.ToLight.Z, W: clamp01f(finiteOrZero(u.Strength))})
	minVar := max(finiteOrZero(u.MinVariance), 1e-6)
	bleed := localShadowClamp(finiteOrZero(u.LightBleedReduction), 0, 0.99)
	putVec4(dst[80:], math3d.Vec4{
		X: max(finiteOrZero(u.NormalBias), 0),
		Y: minVar,
		Z: bleed,
		W: max(finiteOrZero(u.DepthBias), 0),
	})
	return dst
}

// VSMShadowMap renders depth moments (d, d*d) into a portable [gpu.FormatRGBA16Float] render target, applies a separable 9-tap Gaussian blur via [VSMShadowMap.RecordBlur], and exposes Chebyshev shadow sampling at [ShadowGroup].
type VSMShadowMap struct {
	label               string
	resolution          uint32
	maxCasters          uint32
	casterAlign         uint64
	blurAlign           uint64
	blurRadius          float32
	depthBias           float32
	normalBias          float32
	minVariance         float32
	lightBleedReduction float32
	strength            float32

	momentRT        *gpu.RenderTarget
	blurTempRT      *gpu.RenderTarget
	casterPipe      *gpu.Pipeline
	casterPipeDS    *gpu.Pipeline
	mirror          *mirroredCasterPipeline
	colored         *coloredCasterPipelines
	custom          *shadowCustomCasters
	casterBuf       *gpu.Buffer
	casterLayout    *gpu.BindGroupLayout
	casterBG        *gpu.BindGroup
	blurPipe        *gpu.Pipeline
	blurLayout      *gpu.BindGroupLayout
	blurBuf         *gpu.Buffer
	blurHBG         *gpu.BindGroup
	blurVBG         *gpu.BindGroup
	uniformBuf      *gpu.Buffer
	sampleLayout    *gpu.BindGroupLayout
	sampler         *gpu.Sampler
	sampleBG        *gpu.BindGroup
	uniforms        VSMShadowUniforms
	passDev         *gpu.Device
	casterSlot      uint32
	curPipe         *gpu.Pipeline
	uniformBytes    [VSMShadowUniformSize]byte
	casterScratch   [ShadowCasterUniformSize]byte
	blurStepScratch [16]byte
	tracked         trackedResourceSet
}

// NewVSMShadowMap validates cfg and allocates GPU resources for Variance Shadow Mapping on dev, scoped to cx.
func NewVSMShadowMap(cx *core.Scope, dev *gpu.Device, cfg VSMShadowConfig) (*VSMShadowMap, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: disposed scope"}
	}
	n := cfg.normalized()
	if lim := dev.Limits().MaxTextureDimension2D; lim > 0 && n.Resolution > lim {
		return nil, fmt.Errorf("%w: VSM resolution %d exceeds device MaxTextureDimension2D %d", ErrInvalidShadow, n.Resolution, lim)
	}
	label := n.Label
	if label == "" {
		label = "render3d.vsm_shadow"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	casterBufSize := uint64(n.MaxCasters) * align
	if lim := dev.Limits().MaxBufferSize; lim > 0 && casterBufSize > lim {
		return nil, fmt.Errorf("%w: VSM MaxCasters %d requires %d bytes, exceeding MaxBufferSize %d", ErrInvalidShadow, n.MaxCasters, casterBufSize, lim)
	}
	bleed := n.LightBleedReduction
	if cfg.LightBleedReduction < 0 {
		bleed = 0
	}
	blurRadius := n.BlurRadius
	if cfg.BlurRadius < 0 {
		blurRadius = 0
	}

	m := &VSMShadowMap{
		label:               label,
		resolution:          n.Resolution,
		maxCasters:          n.MaxCasters,
		casterAlign:         align,
		blurAlign:           align,
		blurRadius:          blurRadius,
		depthBias:           n.DepthBias,
		normalBias:          n.NormalBias,
		minVariance:         n.MinVariance,
		lightBleedReduction: bleed,
		strength:            n.Strength,
	}
	ok := false
	defer func() {
		if !ok {
			_ = m.Close()
		}
	}()

	var err error
	m.momentRT, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       label + ".moments",
		Width:       n.Resolution,
		Height:      n.Resolution,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
		Retained:    n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.blurTempRT, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       label + ".blur_temp",
		Width:       n.Resolution,
		Height:      n.Resolution,
		ColorFormat: gpu.FormatRGBA16Float,
		Retained:    n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.sampler, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + ".sampler",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		AddressW:  gpu.AddressClampToEdge,
		Retained:  n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.casterBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".casters",
		Size:     casterBufSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.blurBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".blur_uniforms",
		Size:     2 * align,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.uniformBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".uniform",
		Size:     VSMShadowUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.tracked.addRenderTarget(cx, label+".moments", "shadow_map", n.Resolution, n.Resolution, gpu.FormatRGBA16Float, gpu.FormatDepth32Float, 1)
	m.tracked.addRenderTarget(cx, label+".blur_temp", "shadow_map", n.Resolution, n.Resolution, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	m.tracked.add(cx, GPUResource{Label: label + ".casters", Kind: GPUResourceBuffer, Bytes: m.casterBuf.Size(), Owner: "shadow_map"})
	m.tracked.add(cx, GPUResource{Label: label + ".blur_uniforms", Kind: GPUResourceBuffer, Bytes: m.blurBuf.Size(), Owner: "shadow_map"})
	m.tracked.add(cx, GPUResource{Label: label + ".uniform", Kind: GPUResourceBuffer, Bytes: m.uniformBuf.Size(), Owner: "shadow_map"})

	m.casterLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".caster_layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		return nil, err
	}
	m.casterBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".caster_bg",
		Layout: m.casterLayout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  m.casterBuf,
			Size:    ShadowCasterUniformSize,
		}},
	})
	if err != nil {
		return nil, err
	}
	casterMod, err := compileCachedWGSL(vsmMomentCasterWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile VSM caster shader: %w", err)
	}
	casterPipeDesc := gpu.PipelineDesc{
		Label:    label + ".caster_pipe",
		Vertex:   gpu.ShaderStage{Module: casterMod, EntryPoint: "vs_vsm_caster"},
		Fragment: gpu.ShaderStage{Module: casterMod, EntryPoint: "fs_vsm_caster"},
		Layouts:  []*gpu.BindGroupLayout{m.casterLayout},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride:   MeshVertexStride,
			StepMode: gpu.StepVertex,
			Attributes: []gpu.VertexAttribute{{
				Format:   gpu.VertexFloat32x3,
				Offset:   MeshPositionOffset,
				Location: MeshPositionLocation,
			}},
		}},
		Targets: []gpu.ColorTargetState{{
			Format:    gpu.FormatRGBA16Float,
			WriteMask: gpu.ColorWriteAll,
		}},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  n.CullMode,
		},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
		Retained: n.Retained,
	}
	m.casterPipe, err = dev.CreatePipeline(cx, casterPipeDesc)
	if err != nil {
		return nil, err
	}
	if n.CullMode != gpu.CullNone {
		dsDesc := casterPipeDesc
		dsDesc.Label = label + ".caster_pipe_ds"
		dsDesc.Primitive.CullMode = gpu.CullNone
		m.casterPipeDS, err = dev.CreatePipeline(cx, dsDesc)
		if err != nil {
			return nil, err
		}
		m.mirror = newMirroredCasterPipeline(cx, casterPipeDesc)
	}
	m.colored = newColoredCasterPipelines(cx, casterPipeDesc)
	m.custom = newShadowCustomCasters(cx, label, m.casterBuf, casterPipeDesc)

	m.blurLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".blur_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return nil, err
	}
	m.blurHBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".blur_h_bg",
		Layout: m.blurLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: m.blurBuf, Offset: 0, Size: 16},
			{Binding: 1, Texture: m.momentRT.Color},
			{Binding: 2, Sampler: m.sampler},
		},
	})
	if err != nil {
		return nil, err
	}
	m.blurVBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".blur_v_bg",
		Layout: m.blurLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: m.blurBuf, Offset: align, Size: 16},
			{Binding: 1, Texture: m.blurTempRT.Color},
			{Binding: 2, Sampler: m.sampler},
		},
	})
	if err != nil {
		return nil, err
	}
	blurMod, err := compileCachedWGSL(vsmBlurWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile VSM blur shader: %w", err)
	}
	m.blurPipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:    label + ".blur_pipe",
		Vertex:   gpu.ShaderStage{Module: blurMod, EntryPoint: "vs_vsm_blur"},
		Fragment: gpu.ShaderStage{Module: blurMod, EntryPoint: "fs_vsm_blur"},
		Layouts:  []*gpu.BindGroupLayout{m.blurLayout},
		Targets: []gpu.ColorTargetState{{
			Format:    gpu.FormatRGBA16Float,
			WriteMask: gpu.ColorWriteAll,
		}},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullNone,
		},
		Retained: n.Retained,
	})
	if err != nil {
		return nil, err
	}

	m.sampleLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".sample_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		return nil, err
	}
	m.sampleBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".sample_bg",
		Layout: m.sampleLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: m.uniformBuf, Size: VSMShadowUniformSize},
			{Binding: 1, Texture: m.momentRT.Color},
			{Binding: 2, Sampler: m.sampler},
		},
	})
	if err != nil {
		return nil, err
	}

	m.writeBlurSteps(dev)
	ok = true
	return m, nil
}

func (m *VSMShadowMap) writeBlurSteps(dev *gpu.Device) {
	if m == nil || dev == nil || dev.IsLost() || m.blurBuf == nil {
		return
	}
	step := m.blurRadius / float32(m.resolution)
	putVec4(m.blurStepScratch[:], math3d.Vec4{X: step, Y: 0})
	dev.WriteBuffer(m.blurBuf, 0, m.blurStepScratch[:])
	putVec4(m.blurStepScratch[:], math3d.Vec4{X: 0, Y: step})
	dev.WriteBuffer(m.blurBuf, m.blurAlign, m.blurStepScratch[:])
}

// SetBlurRadius updates the separable Gaussian blur step scale in texels (<= 0 disables blurring during [VSMShadowMap.RecordBlur]).
func (m *VSMShadowMap) SetBlurRadius(dev *gpu.Device, radius float32) {
	if m == nil || !finite(radius) {
		return
	}
	if radius < 0 {
		radius = 0
	}
	if m.blurRadius == radius {
		return
	}
	m.blurRadius = radius
	if dev != nil && !dev.IsLost() && m.Valid() {
		m.writeBlurSteps(dev)
	}
}

// BlurRadius returns the current separable Gaussian blur step scale in texels.
func (m *VSMShadowMap) BlurRadius() float32 {
	if m == nil {
		return 0
	}
	return m.blurRadius
}

// Update computes the directional light orthographic projection from light and cfg and uploads [VSMShadowUniforms] to dev.
func (m *VSMShadowMap) Update(dev *gpu.Device, light DirectionalLight, cfg DirectionalShadowConfig) (VSMShadowUniforms, error) {
	if m == nil || !m.Valid() {
		return VSMShadowUniforms{}, fmt.Errorf("%w: VSM shadow map is closed or invalid", ErrInvalidShadow)
	}
	if dev == nil || dev.IsLost() {
		return VSMShadowUniforms{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	cfg.Resolution = m.resolution
	if light.Direction.LenSq() > 1e-12 {
		cfg.Direction = light.Direction
	}
	lvp, err := cfg.LightViewProj()
	if err != nil {
		return VSMShadowUniforms{}, err
	}
	return m.applyDirectionalUniforms(dev, cfg.Uniforms(lvp), cfg), nil
}

// UpdateBounds computes the directional light orthographic projection fitting bounds and uploads [VSMShadowUniforms] to dev.
func (m *VSMShadowMap) UpdateBounds(dev *gpu.Device, light DirectionalLight, bounds math3d.AABB, cfg DirectionalShadowConfig) (VSMShadowUniforms, error) {
	if m == nil || !m.Valid() {
		return VSMShadowUniforms{}, fmt.Errorf("%w: VSM shadow map is closed or invalid", ErrInvalidShadow)
	}
	if dev == nil || dev.IsLost() {
		return VSMShadowUniforms{}, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	cfg.Resolution = m.resolution
	if light.Direction.LenSq() > 1e-12 {
		cfg.Direction = light.Direction
	}
	su, err := cfg.UniformsForBounds(bounds)
	if err != nil {
		return VSMShadowUniforms{}, err
	}
	return m.applyDirectionalUniforms(dev, su, cfg), nil
}

func (m *VSMShadowMap) applyDirectionalUniforms(dev *gpu.Device, su ShadowUniforms, cfg DirectionalShadowConfig) VSMShadowUniforms {
	strength := m.strength
	if su.Strength >= 0 && su.Strength <= 1 {
		strength = su.Strength
	}
	normalBias := m.normalBias
	if cfg.NormalBias > 0 {
		normalBias = cfg.NormalBias
	}
	depthBias := m.depthBias
	if cfg.DepthBias > 0 {
		depthBias = cfg.DepthBias
	}
	u := VSMShadowUniforms{
		LightViewProj:       su.LightViewProj,
		ToLight:             su.LightDirection.Neg(),
		Strength:            strength,
		NormalBias:          normalBias,
		MinVariance:         m.minVariance,
		LightBleedReduction: m.lightBleedReduction,
		DepthBias:           depthBias,
	}
	m.WriteUniforms(dev, u)
	return u
}

// WriteUniforms uploads precomputed [VSMShadowUniforms] directly to dev.
func (m *VSMShadowMap) WriteUniforms(dev *gpu.Device, u VSMShadowUniforms) {
	if m == nil || dev == nil || dev.IsLost() || !m.Valid() {
		return
	}
	m.uniforms = u
	dev.WriteBuffer(m.uniformBuf, 0, m.uniforms.Encode(m.uniformBytes[:]))
}

// BeginShadowPass begins the VSM moment-writing render pass on target, clearing moments to (1, 1, 0, 1) (depth = 1.0) and depth to 1.0.
func (m *VSMShadowMap) BeginShadowPass(dev *gpu.Device, target ShadowPassTarget) *gpu.RenderPass {
	if m == nil || dev == nil || dev.IsLost() || target == nil || !m.Valid() {
		return nil
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: m.label + ".pass",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    m.momentRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0xffff00, 1.0),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      m.momentRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	if pass == nil {
		return nil
	}
	insertPassDebugMarker(pass, "render3d.shadow.vsm")
	m.passDev = dev
	m.casterSlot = 0
	m.curPipe = m.casterPipe
	pass.SetPipeline(m.casterPipe)
	return pass
}

// DrawCaster records one opaque moment caster draw into the active VSM pass.
func (m *VSMShadowMap) DrawCaster(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4) bool {
	return m.DrawCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawCasterWithMode records one moment caster draw honoring mode.
func (m *VSMShadowMap) DrawCasterWithMode(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode) bool {
	return m.DrawCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawCasterWithWinding records one moment caster draw with explicit winding flag mirrored.
func (m *VSMShadowMap) DrawCasterWithWinding(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if m == nil || pass == nil || m.passDev == nil || m.passDev.IsLost() || !m.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	if m.casterSlot >= m.maxCasters {
		return false
	}
	pipe := casterPipeline(m.passDev, m.casterPipe, m.casterPipeDS, m.mirror, mode, mirrored)
	if pipe == nil {
		return false
	}
	if pipe != m.curPipe {
		pass.SetPipeline(pipe)
		m.curPipe = pipe
	}
	lightMVP := m.uniforms.LightViewProj.Mul(model)
	for i, f := range lightMVP {
		binary.LittleEndian.PutUint32(m.casterScratch[i*4:], math.Float32bits(f))
	}
	offset := uint64(m.casterSlot) * m.casterAlign
	m.passDev.WriteBuffer(m.casterBuf, offset, m.casterScratch[:])
	pass.SetBindGroup(0, m.casterBG, uint32(offset))
	mesh.Draw(pass)
	m.casterSlot++
	return true
}

// DrawColoredCaster records one opaque moment caster draw for a [GPUColoredMesh] into the active VSM pass.
func (m *VSMShadowMap) DrawColoredCaster(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4) bool {
	return m.DrawColoredCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawColoredCasterWithMode records one moment caster draw for a [GPUColoredMesh] honoring mode.
func (m *VSMShadowMap) DrawColoredCasterWithMode(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode) bool {
	return m.DrawColoredCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawColoredCasterWithWinding is [VSMShadowMap.DrawCasterWithWinding] for a [GPUColoredMesh], reading positions directly from its 48-byte stride vertex buffer without requiring a separate uncolored [GPUMesh].
func (m *VSMShadowMap) DrawColoredCasterWithWinding(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if m == nil || pass == nil || m.passDev == nil || m.passDev.IsLost() || !m.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	if m.casterSlot >= m.maxCasters {
		return false
	}
	pipe := m.colored.pipeline(m.passDev, mode, mirrored)
	if pipe == nil {
		return false
	}
	if pipe != m.curPipe {
		pass.SetPipeline(pipe)
		m.curPipe = pipe
	}
	lightMVP := m.uniforms.LightViewProj.Mul(model)
	for i, f := range lightMVP {
		binary.LittleEndian.PutUint32(m.casterScratch[i*4:], math.Float32bits(f))
	}
	offset := uint64(m.casterSlot) * m.casterAlign
	m.passDev.WriteBuffer(m.casterBuf, offset, m.casterScratch[:])
	pass.SetBindGroup(0, m.casterBG, uint32(offset))
	mesh.Draw(pass)
	m.casterSlot++
	return true
}

// DrawCustomCaster records c.Mesh as a moment caster drawn through c.Material's shadow entry ([CustomMaterial.ShadowEntry]), so a material whose vertex stage displaces vertices casts the shadow of the displaced shape (#4247). It binds the light at group 0 as [CustomShaderDesc].ShadowEntry describes, with c.Frame's frame block when the material reads one, the material's (or c.Instance's) parameters at group 1 and c.Inputs at [VertexInputSlot]; the caller binds groups 2 and 3 when the material was created with DrawLayout or ExtraLayout, as for the main pass. The moments are written from the fragment depth. mode and mirrored select face culling as for [VSMShadowMap.DrawCasterWithWinding], and the light takes one of the pass's caster slots. It returns false and draws nothing when an argument is invalid (see [CustomCaster]), the slots are exhausted, or the pipeline cannot be created.
func (m *VSMShadowMap) DrawCustomCaster(pass *gpu.RenderPass, c CustomCaster, mode ShadowMode, mirrored bool) bool {
	if m == nil || pass == nil || m.passDev == nil || m.passDev.IsLost() || !m.Valid() || !customCasterArgsValid(c, mode) {
		return false
	}
	if m.casterSlot >= m.maxCasters {
		return false
	}
	offset := uint64(m.casterSlot) * m.casterAlign
	cam := lightCamera(m.uniforms.LightViewProj, directionalLightEye(m.uniforms.ToLight.Neg()))
	if !m.custom.bind(m.passDev, pass, &m.curPipe, c, mode, mirrored, offset, cam) {
		return false
	}
	m.casterSlot++
	drawMeshWithInputs(pass, c.Mesh, c.Inputs)
	return true
}

// RecordBlur records the horizontal and vertical separable 9-tap Gaussian blur passes over the moment texture on target. Call after ending the moment caster pass and before the lit render pass; it does not submit.
func (m *VSMShadowMap) RecordBlur(dev *gpu.Device, target ShadowPassTarget) {
	if m == nil || dev == nil || dev.IsLost() || target == nil || !m.Valid() || m.blurRadius <= 0 {
		return
	}
	passH := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: m.label + ".blur_h",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    m.blurTempRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0xffff00, 1.0),
		}},
	})
	if passH != nil {
		insertPassDebugMarker(passH, "render3d.shadow.vsm.blur_h")
		passH.SetPipeline(m.blurPipe)
		passH.SetBindGroup(0, m.blurHBG)
		passH.Draw(3, 1)
		passH.End()
	}
	passV := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: m.label + ".blur_v",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    m.momentRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0xffff00, 1.0),
		}},
	})
	if passV != nil {
		insertPassDebugMarker(passV, "render3d.shadow.vsm.blur_v")
		passV.SetPipeline(m.blurPipe)
		passV.SetBindGroup(0, m.blurVBG)
		passV.Draw(3, 1)
		passV.End()
	}
}

// Resolution returns the moment map width and height in texels.
func (m *VSMShadowMap) Resolution() uint32 {
	if m == nil {
		return 0
	}
	return m.resolution
}

// MomentTexture returns the blurred RGBA16Float moment texture.
func (m *VSMShadowMap) MomentTexture() *gpu.Texture {
	if m == nil || m.momentRT == nil {
		return nil
	}
	return m.momentRT.Color
}

// DepthTexture returns the Depth32Float texture written during the VSM caster pass.
func (m *VSMShadowMap) DepthTexture() *gpu.Texture {
	if m == nil || m.momentRT == nil {
		return nil
	}
	return m.momentRT.Depth
}

// Sampler returns the linear clamp-to-edge [gpu.Sampler] bound in [VSMShadowMap.BindGroup].
func (m *VSMShadowMap) Sampler() *gpu.Sampler {
	if m == nil {
		return nil
	}
	return m.sampler
}

// Layout returns the bind group layout for sampling this VSM shadow map.
func (m *VSMShadowMap) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.sampleLayout
}

// BindGroup returns the bind group to set at [ShadowGroup] during the lit render pass.
func (m *VSMShadowMap) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.sampleBG
}

// UniformBuffer returns the GPU uniform buffer holding [VSMShadowUniforms].
func (m *VSMShadowMap) UniformBuffer() *gpu.Buffer {
	if m == nil {
		return nil
	}
	return m.uniformBuf
}

// Uniforms returns the last [VSMShadowUniforms] uploaded.
func (m *VSMShadowMap) Uniforms() VSMShadowUniforms {
	if m == nil {
		return VSMShadowUniforms{}
	}
	return m.uniforms
}

// ByteSize returns the GPU memory held by both RGBA16Float moment targets, the depth attachment, and uniform buffers.
func (m *VSMShadowMap) ByteSize() uint64 {
	if m == nil || !m.Valid() {
		return 0
	}
	texels := uint64(m.resolution) * uint64(m.resolution)
	return texels*8*2 + texels*4 + m.casterBuf.Size() + m.blurBuf.Size() + m.uniformBuf.Size()
}

// Valid reports whether all underlying GPU resources are open and live.
func (m *VSMShadowMap) Valid() bool {
	return m != nil &&
		m.momentRT != nil && m.momentRT.Valid() &&
		m.blurTempRT != nil && m.blurTempRT.Valid() &&
		m.casterPipe != nil && m.casterPipe.Valid() &&
		m.blurPipe != nil && m.blurPipe.Valid() &&
		m.casterBuf != nil && m.casterBuf.Valid() &&
		m.blurBuf != nil && m.blurBuf.Valid() &&
		m.uniformBuf != nil && m.uniformBuf.Valid() &&
		m.sampleBG != nil && m.sampleBG.Valid()
}

// Close releases all GPU resources owned by m. It is safe to call on a nil receiver or more than once.
func (m *VSMShadowMap) Close() error {
	if m == nil {
		return nil
	}
	m.passDev = nil
	m.curPipe = nil
	m.tracked.release()
	var firstErr error
	record := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if m.sampleBG != nil {
		record(m.sampleBG.Close())
		m.sampleBG = nil
	}
	if m.sampleLayout != nil {
		record(m.sampleLayout.Close())
		m.sampleLayout = nil
	}
	if m.blurHBG != nil {
		record(m.blurHBG.Close())
		m.blurHBG = nil
	}
	if m.blurVBG != nil {
		record(m.blurVBG.Close())
		m.blurVBG = nil
	}
	if m.blurLayout != nil {
		record(m.blurLayout.Close())
		m.blurLayout = nil
	}
	if m.blurPipe != nil {
		record(m.blurPipe.Close())
		m.blurPipe = nil
	}
	if m.casterBG != nil {
		record(m.casterBG.Close())
		m.casterBG = nil
	}
	if m.casterLayout != nil {
		record(m.casterLayout.Close())
		m.casterLayout = nil
	}
	if m.mirror != nil && m.mirror.pipe != nil {
		record(m.mirror.pipe.Close())
		m.mirror.pipe = nil
	}
	m.mirror = nil
	record(m.colored.close())
	m.colored = nil
	record(m.custom.close())
	if m.casterPipeDS != nil {
		record(m.casterPipeDS.Close())
		m.casterPipeDS = nil
	}
	if m.casterPipe != nil {
		record(m.casterPipe.Close())
		m.casterPipe = nil
	}
	if m.uniformBuf != nil {
		record(m.uniformBuf.Close())
		m.uniformBuf = nil
	}
	if m.blurBuf != nil {
		record(m.blurBuf.Close())
		m.blurBuf = nil
	}
	if m.casterBuf != nil {
		record(m.casterBuf.Close())
		m.casterBuf = nil
	}
	if m.sampler != nil {
		record(m.sampler.Close())
		m.sampler = nil
	}
	if m.blurTempRT != nil {
		record(m.blurTempRT.Close())
		m.blurTempRT = nil
	}
	if m.momentRT != nil {
		record(m.momentRT.Close())
		m.momentRT = nil
	}
	return firstErr
}

// DecodeVSMMoments decodes tightly packed little-endian RGBA16Float texels from [gpu.Device.ReadTexture] on [VSMShadowMap.MomentTexture] into (m1, m2) moment pairs.
func DecodeVSMMoments(raw []byte) [][2]float32 {
	n := len(raw) / 8
	out := make([][2]float32, n)
	for i := range n {
		out[i][0] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8:]))
		out[i][1] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8+2:]))
	}
	return out
}

func vsmFloat16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign << 31)
		}
		for (mant & 0x400) == 0 {
			mant <<= 1
			exp--
		}
		exp++
		mant &= 0x3ff
		return math.Float32frombits((sign << 31) | ((exp + 112) << 23) | (mant << 13))
	case 31:
		return math.Float32frombits((sign << 31) | 0x7f800000 | (mant << 13))
	default:
		return math.Float32frombits((sign << 31) | ((exp + 112) << 23) | (mant << 13))
	}
}

// EvaluateVSMShadow is the CPU reference of sample_vsm_shadow in [VSMShadowWGSL]: the directional visibility in [0, 1] at worldPos against a row-major res x res moment buffer decoded by [DecodeVSMMoments].
func EvaluateVSMShadow(u VSMShadowUniforms, moments [][2]float32, res uint32, worldPos, worldNormal math3d.Vec3) float32 {
	strength := clamp01f(finiteOrZero(u.Strength))
	if strength <= 0 || res == 0 || len(moments) < int(res)*int(res) {
		return 1
	}
	var n math3d.Vec3
	nLen := worldNormal.Len()
	if nLen > 1e-6 {
		n = worldNormal.Scale(1 / nLen)
	}
	ndotl := float32(1)
	if lLen := u.ToLight.Len(); lLen > 1e-6 && nLen > 1e-6 {
		ndotl = max(n.Dot(u.ToLight.Scale(1/lLen)), 0)
	}
	biased := worldPos.Add(n.Scale(max(finiteOrZero(u.NormalBias), 0) * (0.25 + 0.75*(1-ndotl))))
	clip := u.LightViewProj.MulVec4(biased.Vec4(1))
	if clip.W <= 1e-5 {
		return 1
	}
	invW := 1 / clip.W
	ndcX, ndcY, ndcZ := clip.X*invW, clip.Y*invW, clip.Z*invW
	uvX := ndcX*0.5 + 0.5
	uvY := 0.5 - ndcY*0.5
	if uvX < 0 || uvX > 1 || uvY < 0 || uvY > 1 || ndcZ < 0 || ndcZ > 1 {
		return 1
	}
	d := localShadowClamp(ndcZ-max(finiteOrZero(u.DepthBias), 0), 0, 1)
	w := int(res)
	fx := uvX*float32(w) - 0.5
	fy := uvY*float32(w) - 0.5
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	fetch := func(x, y int) [2]float32 {
		x = min(max(x, 0), w-1)
		y = min(max(y, 0), w-1)
		return moments[y*w+x]
	}
	m00, m10 := fetch(x0, y0), fetch(x0+1, y0)
	m01, m11 := fetch(x0, y0+1), fetch(x0+1, y0+1)
	m1 := (m00[0]*(1-tx)+m10[0]*tx)*(1-ty) + (m01[0]*(1-tx)+m11[0]*tx)*ty
	m2 := (m00[1]*(1-tx)+m10[1]*tx)*(1-ty) + (m01[1]*(1-tx)+m11[1]*tx)*ty
	vis := float32(1)
	if d > m1 {
		minVar := max(finiteOrZero(u.MinVariance), 1e-6)
		variance := max(m2-m1*m1, minVar)
		diff := d - m1
		pMax := variance / (variance + diff*diff)
		bleed := localShadowClamp(finiteOrZero(u.LightBleedReduction), 0, 0.99)
		vis = localShadowClamp((pMax-bleed)/max(1-bleed, 1e-4), 0, 1)
	}
	return 1 + (vis-1)*strength
}

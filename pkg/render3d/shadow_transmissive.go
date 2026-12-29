package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Transmissive (colored) shadow map constants (#4270).
const (
	// TransmissiveShadowUniformSize is the byte size of [TransmissiveShadowUniforms.Encode] and the WGSL TransmissiveShadowUniforms struct: light_view_proj (64) + params (16) = 80 bytes.
	TransmissiveShadowUniformSize = 80
	// transmissiveCasterUniformSize is light_mvp (64) + color_alpha (16) + tint_transmission (16) = 96 bytes.
	transmissiveCasterUniformSize = 96
)

// transmissiveShadowCasterWGSL renders a transmissive or colored transparent caster's RGB transmittance and caster NDC depth into a FormatRGBA16Float target using multiplicative RGB blending and min-depth alpha blending.
const transmissiveShadowCasterWGSL = `
struct TransmissiveCasterUniform {
	light_mvp: mat4x4<f32>,
	color_alpha: vec4<f32>,
	tint_transmission: vec4<f32>,
}

@group(0) @binding(0) var<uniform> caster: TransmissiveCasterUniform;

struct TransmissiveVertexIn {
	@location(0) position: vec3<f32>,
}

struct TransmissiveVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) depth: f32,
}

@vertex
fn vs_trans_shadow(in: TransmissiveVertexIn) -> TransmissiveVertexOut {
	var out: TransmissiveVertexOut;
	let clip = caster.light_mvp * vec4<f32>(in.position, 1.0);
	out.clip = clip;
	out.depth = clip.z / max(clip.w, 1e-6);
	return out;
}

@fragment
fn fs_trans_shadow(in: TransmissiveVertexOut) -> @location(0) vec4<f32> {
	let base_rgb = clamp(caster.color_alpha.rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	let alpha = clamp(caster.color_alpha.a, 0.0, 1.0);
	let atten = clamp(caster.tint_transmission.rgb, vec3<f32>(0.0), vec3<f32>(1.0));
	let trans = clamp(caster.tint_transmission.w, 0.0, 1.0);
	let pass_factor = max(trans, 1.0 - alpha);
	let filtered = clamp(base_rgb * atten, vec3<f32>(0.0), vec3<f32>(1.0)) * pass_factor;
	let coverage = max(alpha, trans);
	let transmittance = clamp(mix(vec3<f32>(1.0), filtered, coverage), vec3<f32>(0.0), vec3<f32>(1.0));
	return vec4<f32>(transmittance, clamp(in.depth, 0.0, 1.0));
}
`

// transmissiveShadowStructWGSL declares the uniform block shared by [TransmissiveShadowWGSL] and [TransmissiveShadowWGSLForGroup].
const transmissiveShadowStructWGSL = `struct TransmissiveShadowUniforms {
	light_view_proj: mat4x4<f32>,
	params: vec4<f32>,
}
`

// transmissiveShadowSampleFnWGSL samples the RGBA16Float transmittance map via manual bilinear textureLoad (0 extra samplers!) with exact per-texel depth testing so casters behind a receiver never tint it.
const transmissiveShadowSampleFnWGSL = `
fn sample_transmissive_shadow(world_pos: vec3<f32>, world_normal: vec3<f32>) -> vec3<f32> {
	let strength = clamp(trans_shadow.params.w, 0.0, 1.0);
	let res = trans_shadow.params.z;
	if (strength <= 0.0 || res < 1.0) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	var n = vec3<f32>(0.0, 0.0, 0.0);
	let n_len = length(world_normal);
	if (n_len > 0.000001) {
		n = world_normal / n_len;
	}
	let biased_pos = world_pos + n * trans_shadow.params.y;
	let clip = trans_shadow.light_view_proj * vec4<f32>(biased_pos, 1.0);
	if (clip.w <= 0.00001) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let ndc = clip.xyz / clip.w;
	let uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let ref_depth = clamp(ndc.z - trans_shadow.params.x, 0.0, 1.0);
	let max_c = i32(res) - 1;
	let f = uv * res - vec2<f32>(0.5, 0.5);
	let i0 = vec2<i32>(floor(f));
	let frac = f - vec2<f32>(i0);
	let x0 = clamp(i0.x, 0, max_c);
	let y0 = clamp(i0.y, 0, max_c);
	let x1 = clamp(i0.x + 1, 0, max_c);
	let y1 = clamp(i0.y + 1, 0, max_c);
	let t00 = textureLoad(trans_shadow_map, vec2<i32>(x0, y0), 0);
	let t10 = textureLoad(trans_shadow_map, vec2<i32>(x1, y0), 0);
	let t01 = textureLoad(trans_shadow_map, vec2<i32>(x0, y1), 0);
	let t11 = textureLoad(trans_shadow_map, vec2<i32>(x1, y1), 0);
	var c00 = vec3<f32>(1.0, 1.0, 1.0);
	if (t00.a <= ref_depth) {
		c00 = t00.rgb;
	}
	var c10 = vec3<f32>(1.0, 1.0, 1.0);
	if (t10.a <= ref_depth) {
		c10 = t10.rgb;
	}
	var c01 = vec3<f32>(1.0, 1.0, 1.0);
	if (t01.a <= ref_depth) {
		c01 = t01.rgb;
	}
	var c11 = vec3<f32>(1.0, 1.0, 1.0);
	if (t11.a <= ref_depth) {
		c11 = t11.rgb;
	}
	let top = mix(c00, c10, frac.x);
	let bot = mix(c01, c11, frac.x);
	let tint = mix(top, bot, frac.y);
	return mix(vec3<f32>(1.0, 1.0, 1.0), tint, strength);
}
`

// TransmissiveShadowWGSL declares the transmissive shadow uniform block and RGBA16Float transmittance texture at [ShadowGroup] (@group(3)) and sample_transmissive_shadow(world_pos, world_normal) -> vec3<f32>. It uses textureLoad with manual bilinear filtering so it requires zero samplers.
const TransmissiveShadowWGSL = transmissiveShadowStructWGSL + `
@group(3) @binding(0) var<uniform> trans_shadow: TransmissiveShadowUniforms;
@group(3) @binding(1) var trans_shadow_map: texture_2d<f32>;
` + transmissiveShadowSampleFnWGSL

// TransmissiveShadowWGSLForGroup returns [TransmissiveShadowWGSL] with its bindings placed at @group(group).
func TransmissiveShadowWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> trans_shadow: TransmissiveShadowUniforms;
@group(%[2]d) @binding(1) var trans_shadow_map: texture_2d<f32>;
%[3]s`, transmissiveShadowStructWGSL, group, transmissiveShadowSampleFnWGSL)
}

// TransmissiveShadowWGSLAt returns [TransmissiveShadowWGSL] with its uniform and texture at custom (group, uniformBinding, textureBinding) indices for embedding into composite scene bind groups.
func TransmissiveShadowWGSLAt(group, uniformBinding, textureBinding uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(%[3]d) var<uniform> trans_shadow: TransmissiveShadowUniforms;
@group(%[2]d) @binding(%[4]d) var trans_shadow_map: texture_2d<f32>;
%[5]s`, transmissiveShadowStructWGSL, group, uniformBinding, textureBinding, transmissiveShadowSampleFnWGSL)
}

// TransmissiveShadowConfig configures [NewTransmissiveShadowMap].
type TransmissiveShadowConfig struct {
	// Label prefixes GPU resources in capture tools.
	Label string
	// Resolution is the transmittance map width and height in texels (power of two in [MinShadowResolution, MaxShadowResolution]). Zero defaults to 512.
	Resolution uint32
	// DepthBias subtracts a constant NDC [0, 1] bias when testing receiver depth against the transmissive caster's stored depth. Zero defaults to 0.003.
	DepthBias float32
	// NormalBias offsets the shaded world position along its surface normal before light-space projection.
	NormalBias float32
	// CullMode sets face culling for the transmittance caster pass (default gpu.CullNone so thin glass panes cast shadows from either side).
	CullMode gpu.CullMode
	// MaxCasters is the maximum number of [TransmissiveShadowMap.DrawCaster] calls per pass. Zero defaults to [DefaultShadowMaxCasters].
	MaxCasters uint32
	// Retained keeps resources alive across GPU device loss.
	Retained bool
}

// DefaultTransmissiveShadowConfig returns a ready-to-use 512x512 colored shadow configuration.
func DefaultTransmissiveShadowConfig() TransmissiveShadowConfig {
	return TransmissiveShadowConfig{
		Resolution: 512,
		DepthBias:  0.003,
		NormalBias: 0.01,
		CullMode:   gpu.CullNone,
		MaxCasters: DefaultShadowMaxCasters,
	}
}

func (c TransmissiveShadowConfig) normalized() TransmissiveShadowConfig {
	if c.Resolution == 0 {
		c.Resolution = 512
	}
	if c.DepthBias == 0 {
		c.DepthBias = 0.003
	}
	if c.MaxCasters == 0 {
		c.MaxCasters = DefaultShadowMaxCasters
	}
	return c
}

// Validate checks that every field of c is valid. Errors wrap [ErrInvalidShadow].
func (c TransmissiveShadowConfig) Validate() error {
	n := c.normalized()
	if err := validateShadowResolution(n.Resolution); err != nil {
		return err
	}
	if !finite(n.DepthBias) || n.DepthBias < 0 {
		return fmt.Errorf("%w: transmissive DepthBias %v must be finite and non-negative", ErrInvalidShadow, n.DepthBias)
	}
	if !finite(n.NormalBias) || n.NormalBias < 0 {
		return fmt.Errorf("%w: transmissive NormalBias %v must be finite and non-negative", ErrInvalidShadow, n.NormalBias)
	}
	if n.CullMode != gpu.CullNone && n.CullMode != gpu.CullFront && n.CullMode != gpu.CullBack {
		return fmt.Errorf("%w: invalid transmissive CullMode %d", ErrInvalidShadow, n.CullMode)
	}
	return nil
}

// TransmissiveShadowCaster describes the optical transmittance properties of one colored transparent or transmissive shadow caster.
type TransmissiveShadowCaster struct {
	// Color is the linear RGB base color of the glass or tinted surface in [0, 1].
	Color math3d.Vec3
	// Alpha is the surface opacity in [0, 1] (for alpha-blended colored glass; ignored if Transmission is higher).
	Alpha float32
	// Transmission is the PBR transmission factor in [0, 1] (for refractive / stained glass materials).
	Transmission float32
	// AttenuationColor optionally tints transmitted light further (default white (1, 1, 1) when HasAttenuation is false).
	AttenuationColor math3d.Vec3
	// HasAttenuation enables AttenuationColor multiplication.
	HasAttenuation bool
}

// TransmittanceRGB returns the linear RGB transmittance in [0, 1]^3 that c lets through, matching fs_trans_shadow in [TransmissiveShadowMap].
func (c TransmissiveShadowCaster) TransmittanceRGB() math3d.Vec3 {
	base := math3d.Vec3{
		X: clamp01f(finiteOrZero(c.Color.X)),
		Y: clamp01f(finiteOrZero(c.Color.Y)),
		Z: clamp01f(finiteOrZero(c.Color.Z)),
	}
	atten := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if c.HasAttenuation {
		atten = math3d.Vec3{
			X: clamp01f(finiteOrZero(c.AttenuationColor.X)),
			Y: clamp01f(finiteOrZero(c.AttenuationColor.Y)),
			Z: clamp01f(finiteOrZero(c.AttenuationColor.Z)),
		}
	}
	alpha := clamp01f(finiteOrZero(c.Alpha))
	trans := clamp01f(finiteOrZero(c.Transmission))
	passFactor := max(trans, 1-alpha)
	filtered := math3d.Vec3{
		X: clamp01f(base.X*atten.X) * passFactor,
		Y: clamp01f(base.Y*atten.Y) * passFactor,
		Z: clamp01f(base.Z*atten.Z) * passFactor,
	}
	cov := max(alpha, trans)
	return math3d.Vec3{
		X: clamp01f(1 + (filtered.X-1)*cov),
		Y: clamp01f(1 + (filtered.Y-1)*cov),
		Z: clamp01f(1 + (filtered.Z-1)*cov),
	}
}

// TransmissiveShadowUniforms holds the packed uniform data matching TransmissiveShadowUniforms in [TransmissiveShadowWGSL].
type TransmissiveShadowUniforms struct {
	LightViewProj math3d.Mat4
	DepthBias     float32
	NormalBias    float32
	Resolution    float32
	Strength      float32
}

// Encode writes u into dst in the little-endian layout declared by [TransmissiveShadowWGSL] and returns dst[:TransmissiveShadowUniformSize].
func (u *TransmissiveShadowUniforms) Encode(dst []byte) []byte {
	if len(dst) < TransmissiveShadowUniformSize {
		panic("render3d: TransmissiveShadowUniforms.Encode: dst shorter than TransmissiveShadowUniformSize")
	}
	dst = dst[:TransmissiveShadowUniformSize]
	for i, f := range u.LightViewProj {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(f))
	}
	putVec4(dst[64:], math3d.Vec4{
		X: max(finiteOrZero(u.DepthBias), 0),
		Y: max(finiteOrZero(u.NormalBias), 0),
		Z: max(finiteOrZero(u.Resolution), 0),
		W: clamp01f(finiteOrZero(u.Strength)),
	})
	return dst
}

// TransmissiveShadowMap renders an optional RGB transmittance + minimum-depth shadow map for transmissive and colored transparent casters so direct lighting is multiplied by RGB shadow transmittance when enabled.
type TransmissiveShadowMap struct {
	label       string
	resolution  uint32
	maxCasters  uint32
	casterAlign uint64
	depthBias   float32
	normalBias  float32

	rt               *gpu.RenderTarget
	pipeNoDepth      *gpu.Pipeline
	pipeWithDepth    *gpu.Pipeline
	pipeNoDepthDS    *gpu.Pipeline
	pipeDepthDS      *gpu.Pipeline
	coloredNoDepth   *coloredCasterPipelines
	coloredWithDepth *coloredCasterPipelines
	casterBuf        *gpu.Buffer
	casterLayout     *gpu.BindGroupLayout
	casterBG         *gpu.BindGroup
	uniformBuf       *gpu.Buffer
	sampleLayout     *gpu.BindGroupLayout
	sampleBG         *gpu.BindGroup
	uniforms         TransmissiveShadowUniforms
	passDev          *gpu.Device
	passHasDepth     bool
	casterSlot       uint32
	curPipe          *gpu.Pipeline
	uniformBytes     [TransmissiveShadowUniformSize]byte
	casterScratch    [transmissiveCasterUniformSize]byte
	tracked          trackedResourceSet
}

// NewTransmissiveShadowMap validates cfg and allocates GPU resources for RGB transmissive shadow mapping on dev, scoped to cx.
func NewTransmissiveShadowMap(cx *core.Scope, dev *gpu.Device, cfg TransmissiveShadowConfig) (*TransmissiveShadowMap, error) {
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
		return nil, fmt.Errorf("%w: transmissive shadow resolution %d exceeds device MaxTextureDimension2D %d", ErrInvalidShadow, n.Resolution, lim)
	}
	label := n.Label
	if label == "" {
		label = "render3d.transmissive_shadow"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	casterBufSize := uint64(n.MaxCasters) * align
	if lim := dev.Limits().MaxBufferSize; lim > 0 && casterBufSize > lim {
		return nil, fmt.Errorf("%w: transmissive MaxCasters %d requires %d bytes, exceeding MaxBufferSize %d", ErrInvalidShadow, n.MaxCasters, casterBufSize, lim)
	}

	m := &TransmissiveShadowMap{
		label:       label,
		resolution:  n.Resolution,
		maxCasters:  n.MaxCasters,
		casterAlign: align,
		depthBias:   n.DepthBias,
		normalBias:  n.NormalBias,
	}
	ok := false
	defer func() {
		if !ok {
			_ = m.Close()
		}
	}()

	var err error
	m.rt, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       label + ".target",
		Width:       n.Resolution,
		Height:      n.Resolution,
		ColorFormat: gpu.FormatRGBA16Float,
		Retained:    n.Retained,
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
	m.uniformBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".uniform",
		Size:     TransmissiveShadowUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: n.Retained,
	})
	if err != nil {
		return nil, err
	}
	m.tracked.addRenderTarget(cx, label+".target", "shadow_map", n.Resolution, n.Resolution, gpu.FormatRGBA16Float, gpu.FormatUndefined, 1)
	m.tracked.add(cx, GPUResource{Label: label + ".casters", Kind: GPUResourceBuffer, Bytes: m.casterBuf.Size(), Owner: "shadow_map"})
	m.tracked.add(cx, GPUResource{Label: label + ".uniform", Kind: GPUResourceBuffer, Bytes: m.uniformBuf.Size(), Owner: "shadow_map"})

	m.casterLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".caster_layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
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
			Size:    transmissiveCasterUniformSize,
		}},
	})
	if err != nil {
		return nil, err
	}

	mod, err := compileCachedWGSL(transmissiveShadowCasterWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile transmissive shadow caster shader: %w", err)
	}
	blend := &gpu.BlendState{
		Color: gpu.BlendComponent{SrcFactor: gpu.BlendDst, DstFactor: gpu.BlendZero, Operation: gpu.BlendAdd},
		Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendOne, Operation: gpu.BlendMin},
	}
	baseDesc := gpu.PipelineDesc{
		Label:    label + ".pipe",
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_trans_shadow"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_trans_shadow"},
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
			Blend:     blend,
			WriteMask: gpu.ColorWriteAll,
		}},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  n.CullMode,
		},
		Retained: n.Retained,
	}
	m.pipeNoDepth, err = dev.CreatePipeline(cx, baseDesc)
	if err != nil {
		return nil, err
	}
	depthDesc := baseDesc
	depthDesc.Label = label + ".pipe_depth"
	depthDesc.DepthStencil = &gpu.DepthStencilState{
		Format:       gpu.FormatDepth32Float,
		DepthWrite:   false,
		DepthCompare: gpu.CompareLessEqual,
	}
	m.pipeWithDepth, err = dev.CreatePipeline(cx, depthDesc)
	if err != nil {
		return nil, err
	}
	if n.CullMode != gpu.CullNone {
		dsNoDepth := baseDesc
		dsNoDepth.Label = label + ".pipe_ds"
		dsNoDepth.Primitive.CullMode = gpu.CullNone
		m.pipeNoDepthDS, err = dev.CreatePipeline(cx, dsNoDepth)
		if err != nil {
			return nil, err
		}
		dsDepth := depthDesc
		dsDepth.Label = label + ".pipe_depth_ds"
		dsDepth.Primitive.CullMode = gpu.CullNone
		m.pipeDepthDS, err = dev.CreatePipeline(cx, dsDepth)
		if err != nil {
			return nil, err
		}
	}
	m.coloredNoDepth = newColoredCasterPipelines(cx, baseDesc)
	m.coloredWithDepth = newColoredCasterPipelines(cx, depthDesc)

	m.sampleLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".sample_layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		},
	})
	if err != nil {
		return nil, err
	}
	m.sampleBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".sample_bg",
		Layout: m.sampleLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: m.uniformBuf, Size: TransmissiveShadowUniformSize},
			{Binding: 1, Texture: m.rt.Color},
		},
	})
	if err != nil {
		return nil, err
	}

	ok = true
	return m, nil
}

// Update uploads the light projection, biases, and shadow strength to dev.
func (m *TransmissiveShadowMap) Update(dev *gpu.Device, lightViewProj math3d.Mat4, strength float32) {
	if m == nil || dev == nil || dev.IsLost() || !m.Valid() {
		return
	}
	m.uniforms = TransmissiveShadowUniforms{
		LightViewProj: lightViewProj,
		DepthBias:     m.depthBias,
		NormalBias:    m.normalBias,
		Resolution:    float32(m.resolution),
		Strength:      clamp01f(finiteOrZero(strength)),
	}
	dev.WriteBuffer(m.uniformBuf, 0, m.uniforms.Encode(m.uniformBytes[:]))
}

// WriteUniforms uploads prebuilt [TransmissiveShadowUniforms] directly to dev.
func (m *TransmissiveShadowMap) WriteUniforms(dev *gpu.Device, u TransmissiveShadowUniforms) {
	if m == nil || dev == nil || dev.IsLost() || !m.Valid() {
		return
	}
	if u.Resolution <= 0 {
		u.Resolution = float32(m.resolution)
	}
	m.uniforms = u
	dev.WriteBuffer(m.uniformBuf, 0, m.uniforms.Encode(m.uniformBytes[:]))
}

// BeginPass begins the RGB transmittance shadow pass on target, clearing transmittance to white (1, 1, 1) and caster depth to 1.0. When opaqueDepth is non-nil and matches m's resolution, it is attached read-only so transmissive casters occluded by opaque geometry are rejected by hardware depth testing.
func (m *TransmissiveShadowMap) BeginPass(dev *gpu.Device, target ShadowPassTarget, opaqueDepth *gpu.Texture) *gpu.RenderPass {
	if m == nil || dev == nil || dev.IsLost() || target == nil || !m.Valid() {
		return nil
	}
	desc := gpu.RenderPassDesc{
		Label: m.label + ".pass",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    m.rt.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0xffffff, 1.0),
		}},
	}
	useDepth := opaqueDepth != nil && opaqueDepth.Valid() &&
		opaqueDepth.Desc().Format == gpu.FormatDepth32Float &&
		opaqueDepth.Desc().Width == m.resolution && opaqueDepth.Desc().Height == m.resolution
	if useDepth {
		desc.DepthStencil = &gpu.DepthStencilAttachment{
			Texture:      opaqueDepth,
			DepthLoadOp:  gpu.LoadLoad,
			DepthStoreOp: gpu.StoreStore,
		}
	}
	pass := target.BeginRenderPass(desc)
	if pass == nil {
		return nil
	}
	insertPassDebugMarker(pass, "render3d.shadow.transmissive")
	m.passDev = dev
	m.passHasDepth = useDepth
	m.casterSlot = 0
	pipe := m.pipeNoDepth
	if useDepth {
		pipe = m.pipeWithDepth
	}
	m.curPipe = pipe
	pass.SetPipeline(pipe)
	return pass
}

// DrawCaster records one colored transmissive shadow caster draw into the active pass.
func (m *TransmissiveShadowMap) DrawCaster(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, caster TransmissiveShadowCaster, mode ShadowMode) bool {
	if m == nil || pass == nil || m.passDev == nil || m.passDev.IsLost() || !m.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	if m.casterSlot >= m.maxCasters {
		return false
	}
	pipe := m.pipeNoDepth
	if m.passHasDepth {
		pipe = m.pipeWithDepth
		if mode.DoubleSided() && m.pipeDepthDS != nil {
			pipe = m.pipeDepthDS
		}
	} else if mode.DoubleSided() && m.pipeNoDepthDS != nil {
		pipe = m.pipeNoDepthDS
	}
	m.bindCasterWithPipe(pass, pipe, model, caster)
	mesh.Draw(pass)
	m.casterSlot++
	return true
}

// DrawColoredCaster is [TransmissiveShadowMap.DrawCaster] for a [GPUColoredMesh], reading positions directly from its 48-byte stride vertex buffer without requiring a separate uncolored [GPUMesh].
func (m *TransmissiveShadowMap) DrawColoredCaster(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, caster TransmissiveShadowCaster, mode ShadowMode) bool {
	if m == nil || pass == nil || m.passDev == nil || m.passDev.IsLost() || !m.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	if m.casterSlot >= m.maxCasters {
		return false
	}
	cp := m.coloredNoDepth
	if m.passHasDepth {
		cp = m.coloredWithDepth
	}
	pipe := cp.pipeline(m.passDev, mode, false)
	if pipe == nil {
		return false
	}
	m.bindCasterWithPipe(pass, pipe, model, caster)
	mesh.Draw(pass)
	m.casterSlot++
	return true
}

func (m *TransmissiveShadowMap) bindCasterWithPipe(pass *gpu.RenderPass, pipe *gpu.Pipeline, model math3d.Mat4, caster TransmissiveShadowCaster) {
	if pipe != m.curPipe {
		pass.SetPipeline(pipe)
		m.curPipe = pipe
	}
	lightMVP := m.uniforms.LightViewProj.Mul(model)
	for i, f := range lightMVP {
		binary.LittleEndian.PutUint32(m.casterScratch[i*4:], math.Float32bits(f))
	}
	putVec4(m.casterScratch[64:], math3d.Vec4{
		X: clamp01f(finiteOrZero(caster.Color.X)),
		Y: clamp01f(finiteOrZero(caster.Color.Y)),
		Z: clamp01f(finiteOrZero(caster.Color.Z)),
		W: clamp01f(finiteOrZero(caster.Alpha)),
	})
	atten := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if caster.HasAttenuation {
		atten = math3d.Vec3{
			X: clamp01f(finiteOrZero(caster.AttenuationColor.X)),
			Y: clamp01f(finiteOrZero(caster.AttenuationColor.Y)),
			Z: clamp01f(finiteOrZero(caster.AttenuationColor.Z)),
		}
	}
	putVec4(m.casterScratch[80:], math3d.Vec4{
		X: atten.X,
		Y: atten.Y,
		Z: atten.Z,
		W: clamp01f(finiteOrZero(caster.Transmission)),
	})
	offset := uint64(m.casterSlot) * m.casterAlign
	m.passDev.WriteBuffer(m.casterBuf, offset, m.casterScratch[:])
	pass.SetBindGroup(0, m.casterBG, uint32(offset))
}

// Resolution returns the transmittance map width and height in texels.
func (m *TransmissiveShadowMap) Resolution() uint32 {
	if m == nil {
		return 0
	}
	return m.resolution
}

// Texture returns the RGBA16Float transmittance+depth texture.
func (m *TransmissiveShadowMap) Texture() *gpu.Texture {
	if m == nil || m.rt == nil {
		return nil
	}
	return m.rt.Color
}

// UniformBuffer returns the GPU uniform buffer holding [TransmissiveShadowUniforms].
func (m *TransmissiveShadowMap) UniformBuffer() *gpu.Buffer {
	if m == nil {
		return nil
	}
	return m.uniformBuf
}

// Uniforms returns the last [TransmissiveShadowUniforms] uploaded.
func (m *TransmissiveShadowMap) Uniforms() TransmissiveShadowUniforms {
	if m == nil {
		return TransmissiveShadowUniforms{}
	}
	return m.uniforms
}

// Layout returns the bind group layout for sampling this transmissive shadow map.
func (m *TransmissiveShadowMap) Layout() *gpu.BindGroupLayout {
	if m == nil {
		return nil
	}
	return m.sampleLayout
}

// BindGroup returns the bind group to set at [ShadowGroup] during a lit render pass.
func (m *TransmissiveShadowMap) BindGroup() *gpu.BindGroup {
	if m == nil {
		return nil
	}
	return m.sampleBG
}

// ByteSize returns the GPU memory held by the transmittance target and uniform buffers.
func (m *TransmissiveShadowMap) ByteSize() uint64 {
	if m == nil || !m.Valid() {
		return 0
	}
	return uint64(m.resolution)*uint64(m.resolution)*8 + m.casterBuf.Size() + m.uniformBuf.Size()
}

// Valid reports whether all underlying GPU resources are open and live.
func (m *TransmissiveShadowMap) Valid() bool {
	return m != nil &&
		m.rt != nil && m.rt.Valid() &&
		m.pipeNoDepth != nil && m.pipeNoDepth.Valid() &&
		m.pipeWithDepth != nil && m.pipeWithDepth.Valid() &&
		m.casterBuf != nil && m.casterBuf.Valid() &&
		m.uniformBuf != nil && m.uniformBuf.Valid() &&
		m.sampleBG != nil && m.sampleBG.Valid()
}

// Close releases all GPU resources owned by m. It is safe to call on a nil receiver or more than once.
func (m *TransmissiveShadowMap) Close() error {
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
	if m.casterBG != nil {
		record(m.casterBG.Close())
		m.casterBG = nil
	}
	if m.casterLayout != nil {
		record(m.casterLayout.Close())
		m.casterLayout = nil
	}
	record(m.coloredWithDepth.close())
	m.coloredWithDepth = nil
	record(m.coloredNoDepth.close())
	m.coloredNoDepth = nil
	if m.pipeDepthDS != nil {
		record(m.pipeDepthDS.Close())
		m.pipeDepthDS = nil
	}
	if m.pipeNoDepthDS != nil {
		record(m.pipeNoDepthDS.Close())
		m.pipeNoDepthDS = nil
	}
	if m.pipeWithDepth != nil {
		record(m.pipeWithDepth.Close())
		m.pipeWithDepth = nil
	}
	if m.pipeNoDepth != nil {
		record(m.pipeNoDepth.Close())
		m.pipeNoDepth = nil
	}
	if m.uniformBuf != nil {
		record(m.uniformBuf.Close())
		m.uniformBuf = nil
	}
	if m.casterBuf != nil {
		record(m.casterBuf.Close())
		m.casterBuf = nil
	}
	if m.rt != nil {
		record(m.rt.Close())
		m.rt = nil
	}
	return firstErr
}

// DecodeTransmissiveShadowRGBA16F decodes tightly packed little-endian RGBA16Float texels from [gpu.Device.ReadTexture] on [TransmissiveShadowMap.Texture] into (R, G, B, minDepth) tuples.
func DecodeTransmissiveShadowRGBA16F(raw []byte) [][4]float32 {
	n := len(raw) / 8
	out := make([][4]float32, n)
	for i := range n {
		out[i][0] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8:]))
		out[i][1] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8+2:]))
		out[i][2] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8+4:]))
		out[i][3] = vsmFloat16ToFloat32(binary.LittleEndian.Uint16(raw[i*8+6:]))
	}
	return out
}

// EvaluateTransmissiveShadow is the CPU reference of sample_transmissive_shadow in [TransmissiveShadowWGSL], returning the RGB transmittance multiplier in [0, 1]^3 at worldPos against a row-major res x res RGBA16F buffer decoded by [DecodeTransmissiveShadowRGBA16F].
func EvaluateTransmissiveShadow(u TransmissiveShadowUniforms, texels [][4]float32, res uint32, worldPos, worldNormal math3d.Vec3) math3d.Vec3 {
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	strength := clamp01f(finiteOrZero(u.Strength))
	if strength <= 0 || res == 0 || len(texels) < int(res)*int(res) {
		return white
	}
	var n math3d.Vec3
	if worldNormal.LenSq() > 1e-12 {
		n = worldNormal.Norm()
	}
	biased := worldPos.Add(n.Scale(max(finiteOrZero(u.NormalBias), 0)))
	clip := u.LightViewProj.MulVec4(biased.Vec4(1))
	if clip.W <= 1e-5 {
		return white
	}
	invW := 1 / clip.W
	ndcX, ndcY, ndcZ := clip.X*invW, clip.Y*invW, clip.Z*invW
	uvX := ndcX*0.5 + 0.5
	uvY := 0.5 - ndcY*0.5
	if uvX < 0 || uvX > 1 || uvY < 0 || uvY > 1 || ndcZ < 0 || ndcZ > 1 {
		return white
	}
	refDepth := localShadowClamp(ndcZ-max(finiteOrZero(u.DepthBias), 0), 0, 1)
	w := int(res)
	maxC := w - 1
	fx := uvX*float32(w) - 0.5
	fy := uvY*float32(w) - 0.5
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	fetch := func(x, y int) math3d.Vec3 {
		x = min(max(x, 0), maxC)
		y = min(max(y, 0), maxC)
		t := texels[y*w+x]
		if t[3] <= refDepth {
			return math3d.Vec3{X: t[0], Y: t[1], Z: t[2]}
		}
		return white
	}
	c00, c10 := fetch(x0, y0), fetch(x0+1, y0)
	c01, c11 := fetch(x0, y0+1), fetch(x0+1, y0+1)
	mix3 := func(a, b math3d.Vec3, t float32) math3d.Vec3 {
		return math3d.Vec3{
			X: a.X + (b.X-a.X)*t,
			Y: a.Y + (b.Y-a.Y)*t,
			Z: a.Z + (b.Z-a.Z)*t,
		}
	}
	tint := mix3(mix3(c00, c10, tx), mix3(c01, c11, tx), ty)
	return mix3(white, tint, strength)
}

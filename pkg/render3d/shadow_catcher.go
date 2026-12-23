package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidShadowCatcher is wrapped by validation and lifecycle errors returned by
// [ShadowCatcherMaterial.Validate], [ShadowCatcherShadows.Validate],
// [NewShadowCatcherPipeline], and [ShadowCatcherPipeline].
var ErrInvalidShadowCatcher = errors.New("render3d: invalid shadow catcher")

const (
	// ShadowCatcherDrawGroup is the bind group index [ShadowCatcherWGSL] reserves for
	// per-draw transform and shadow-catcher material uniforms (after [CameraGroup]).
	ShadowCatcherDrawGroup = 1
	// ShadowCatcherShadowsGroup is the bind group index [ShadowCatcherWGSL] reserves
	// for directional/CSM, spot/spot-atlas, and point shadow bindings.
	ShadowCatcherShadowsGroup = 2

	shadowCatcherResourceOwner        = "shadow_catcher"
	shadowCatcherDrawUniformSize      = 176
	shadowCatcherRingDefaultCap       = 64
	shadowCatcherRingUnframedMaxSlots = 256
	shadowCatcherRingMaxSlots         = 16384
	shadowCatcherBGCacheLimit         = 64
	shadowCatcherUnframedRetiredCap   = 16

	shadowCatcherFlagDirectional uint32 = 1 << 0
	shadowCatcherFlagCSM         uint32 = 1 << 1
	shadowCatcherFlagSpot        uint32 = 1 << 2
	shadowCatcherFlagSpotAtlas   uint32 = 1 << 3
	shadowCatcherFlagPoint       uint32 = 1 << 4
	shadowCatcherFlagPointAtlas  uint32 = 1 << 5
)

// ShadowCatcherMaterial configures a transparent shadow-receiving surface
// (analogous to Three.js ShadowMaterial) that is fully transparent where lit and
// outputs vec4(ShadowColor, (1 - combinedVisibility) * ShadowOpacity) where
// directional/CSM, spot, or point shadows fall (#4269).
type ShadowCatcherMaterial struct {
	// ShadowColor is the linear RGB color of cast shadows (non-negative finite
	// channels; zero is black).
	ShadowColor [3]float32
	// ShadowOpacity is the maximum opacity in [0, 1] for fully occluded fragments.
	// [DefaultShadowCatcherMaterial] sets 1.
	ShadowOpacity float32
	// DepthWrite optionally overrides depth writes; nil defaults to false.
	DepthWrite *bool
	// DoubleSided disables face culling and flips normals on back faces when true.
	DoubleSided bool
	// NoDepthTest disables depth testing (CompareAlways) when true.
	NoDepthTest bool
	// AlphaBlend optionally overrides alpha blending; nil defaults to true
	// (straight-alpha [gpu.BlendAlpha] over transparent or skybox backdrops).
	AlphaBlend *bool
}

// DefaultShadowCatcherMaterial returns a [ShadowCatcherMaterial] with black
// shadows ([0, 0, 0]), full shadow opacity (1.0), alpha blending enabled, and
// depth writes disabled.
func DefaultShadowCatcherMaterial() ShadowCatcherMaterial {
	return ShadowCatcherMaterial{
		ShadowColor:   [3]float32{0, 0, 0},
		ShadowOpacity: 1,
	}
}

// Validate checks that every channel of ShadowColor is finite and non-negative
// and ShadowOpacity is finite in [0, 1]. Every error wraps [ErrInvalidShadowCatcher].
func (m ShadowCatcherMaterial) Validate() error {
	for i, c := range m.ShadowColor {
		if !finite(c) || c < 0 {
			return fmt.Errorf("%w: ShadowColor[%d] = %v must be finite and >= 0", ErrInvalidShadowCatcher, i, c)
		}
	}
	if !finite(m.ShadowOpacity) || m.ShadowOpacity < 0 || m.ShadowOpacity > 1 {
		return fmt.Errorf("%w: ShadowOpacity = %v must be finite in [0, 1]", ErrInvalidShadowCatcher, m.ShadowOpacity)
	}
	return nil
}

func (m ShadowCatcherMaterial) effectiveAlphaBlend() bool {
	if m.AlphaBlend != nil {
		return *m.AlphaBlend
	}
	return true
}

func (m ShadowCatcherMaterial) effectiveDepthWrite() bool {
	if m.DepthWrite != nil {
		return *m.DepthWrite
	}
	return false
}

// EvaluateShadowCatcher is the pure-Go CPU reference matching [ShadowCatcherWGSL].
// It returns linear RGBA [ShadowColor.r, ShadowColor.g, ShadowColor.b,
// (1 - clamp(combinedVisibility, 0, 1)) * clamp(shadowOpacity, 0, 1)].
func EvaluateShadowCatcher(shadowColor [3]float32, shadowOpacity, combinedVisibility float32) [4]float32 {
	vis := clamp01(finiteOrZero(combinedVisibility))
	op := clamp01(finiteOrZero(shadowOpacity))
	alpha := clamp01((1 - vis) * op)
	return [4]float32{
		max(finiteOrZero(shadowColor[0]), 0),
		max(finiteOrZero(shadowColor[1]), 0),
		max(finiteOrZero(shadowColor[2]), 0),
		alpha,
	}
}

// ShadowCatcherShadows bundles the active shadow maps evaluated by
// [ShadowCatcherPipeline.Draw] and [ShadowCatcherPipeline.DrawColored].
//
// Any combination of directional (Directional or CSM), spot (Spot or SpotAtlas),
// and Point shadow maps may be supplied simultaneously. Nil maps are skipped
// (contributing visibility 1.0); setting all fields to nil leaves the catcher
// completely transparent (alpha 0).
type ShadowCatcherShadows struct {
	// Directional evaluates a single [DirectionalShadowMap]. Mutually exclusive with CSM.
	Directional *DirectionalShadowMap
	// CSM evaluates a [CascadedShadowMap]. Mutually exclusive with Directional.
	CSM *CascadedShadowMap
	// CSMStrength scales CSM shadow darkness in [0, 1]; zero defaults to 1 when CSM is non-nil.
	CSMStrength float32
	// Spot evaluates a single [SpotShadowMap]. Mutually exclusive with SpotAtlas.
	Spot *SpotShadowMap
	// SpotAtlas evaluates up to [MaxShadowedSpotLights] tiles of a [SpotShadowAtlas].
	// Mutually exclusive with Spot.
	SpotAtlas *SpotShadowAtlas
	// Point evaluates a [PointShadowMap]. Mutually exclusive with PointAtlas.
	Point *PointShadowMap
	// PointAtlas evaluates up to [MaxShadowedPointLights] tiles of a [PointShadowAtlas].
	// Mutually exclusive with Point.
	PointAtlas *PointShadowAtlas

	// DirectionalUniforms optionally overrides the uniform buffer bound for Directional
	// (e.g., when a higher-level renderer applies scene-level bias/softness scaling).
	DirectionalUniforms *gpu.Buffer
	// DirectionalSampler optionally overrides the comparison sampler bound for Directional.
	DirectionalSampler *gpu.Sampler
	// SpotAtlasUniforms optionally overrides the uniform buffer bound for SpotAtlas.
	SpotAtlasUniforms *gpu.Buffer
	// PointUniforms optionally overrides the uniform buffer bound for Point.
	PointUniforms *gpu.Buffer
	// PointAtlasUniforms optionally overrides the uniform buffer bound for PointAtlas.
	PointAtlasUniforms *gpu.Buffer
}

// Validate verifies that mutually exclusive shadow sources are not both set,
// CSMStrength is finite in [0, 1], and every non-nil GPU handle is live.
func (s ShadowCatcherShadows) Validate() error {
	if s.Directional != nil && s.CSM != nil {
		return fmt.Errorf("%w: Directional and CSM cannot both be set", ErrInvalidShadowCatcher)
	}
	if s.Spot != nil && s.SpotAtlas != nil {
		return fmt.Errorf("%w: Spot and SpotAtlas cannot both be set", ErrInvalidShadowCatcher)
	}
	if s.Point != nil && s.PointAtlas != nil {
		return fmt.Errorf("%w: Point and PointAtlas cannot both be set", ErrInvalidShadowCatcher)
	}
	if !finite(s.CSMStrength) || s.CSMStrength < 0 || s.CSMStrength > 1 {
		return fmt.Errorf("%w: CSMStrength = %v must be finite in [0, 1]", ErrInvalidShadowCatcher, s.CSMStrength)
	}
	if s.Directional != nil && !s.Directional.Valid() {
		return fmt.Errorf("%w: Directional shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.CSM != nil && !s.CSM.Valid() {
		return fmt.Errorf("%w: CSM shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.Spot != nil && !s.Spot.Valid() {
		return fmt.Errorf("%w: Spot shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.SpotAtlas != nil && !s.SpotAtlas.Valid() {
		return fmt.Errorf("%w: SpotAtlas shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.Point != nil && !s.Point.Valid() {
		return fmt.Errorf("%w: Point shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.PointAtlas != nil && !s.PointAtlas.Valid() {
		return fmt.Errorf("%w: PointAtlas shadow map is not valid", ErrInvalidShadowCatcher)
	}
	if s.DirectionalUniforms != nil && !s.DirectionalUniforms.Valid() {
		return fmt.Errorf("%w: DirectionalUniforms buffer is not valid", ErrInvalidShadowCatcher)
	}
	if s.DirectionalSampler != nil && !s.DirectionalSampler.Valid() {
		return fmt.Errorf("%w: DirectionalSampler is not valid", ErrInvalidShadowCatcher)
	}
	if s.SpotAtlasUniforms != nil && !s.SpotAtlasUniforms.Valid() {
		return fmt.Errorf("%w: SpotAtlasUniforms buffer is not valid", ErrInvalidShadowCatcher)
	}
	if s.PointUniforms != nil && !s.PointUniforms.Valid() {
		return fmt.Errorf("%w: PointUniforms buffer is not valid", ErrInvalidShadowCatcher)
	}
	if s.PointAtlasUniforms != nil && !s.PointAtlasUniforms.Valid() {
		return fmt.Errorf("%w: PointAtlasUniforms buffer is not valid", ErrInvalidShadowCatcher)
	}
	return nil
}

// ShadowCatcherPipelineOptions configures [NewShadowCatcherPipeline].
type ShadowCatcherPipelineOptions struct {
	// Label prefixes GPU resources in capture tools (defaults to "render3d.shadow_catcher").
	Label string
	// ColorFormat sets the render target color format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when not [gpu.FormatUndefined].
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count (resolved via [ClampSampleCount]).
	SampleCount int
	// LinearOutput skips manual linear-to-sRGB encoding in the fragment shader.
	// When ColorFormat.IsSRGB() is true, hardware sRGB encoding is active and linear
	// output is used automatically to avoid double-gamma.
	LinearOutput bool
	// ReversedZ selects [gpu.CompareGreater] depth comparison for reversed [1, 0] depth buffers.
	ReversedZ bool
	// BlendState optionally overrides alpha blending when AlphaBlend is active; nil uses [gpu.BlendAlpha].
	BlendState *gpu.BlendState
	// CullFront culls front faces instead of back faces when DoubleSided is false.
	CullFront bool
	// Mirrored flips base front-face winding to clockwise (composed with negative-determinant models).
	Mirrored bool
	// Retained keeps GPU resources recoverable across GPU device loss.
	Retained bool
}

// ShadowCatcherWGSL is the portable WGSL shader module compiled by
// [NewShadowCatcherPipeline]. It reads [CameraWGSL] at @group(0), a per-draw
// uniform block at [ShadowCatcherDrawGroup] (@group(1)), and directional/CSM,
// spot/spot-atlas, and point shadow bindings at [ShadowCatcherShadowsGroup] (@group(2)),
// outputting vec4(shadowColor, (1 - combinedVisibility) * shadowOpacity).
var ShadowCatcherWGSL = buildShadowCatcherWGSL()

func buildShadowCatcherWGSL() string {
	csmFns := strings.ReplaceAll(csmSampleFnWGSL, "csm_shadow_map", "shadow_map")
	csmFns = strings.ReplaceAll(csmFns, "csm_shadow_sampler", "shadow_sampler")
	spotAtlasFns := strings.ReplaceAll(spotShadowAtlasSampleFnWGSL, "spot_shadow_atlas_map", "spot_shadow_map")
	spotAtlasFns = strings.ReplaceAll(spotAtlasFns, "spot_shadow_atlas_sampler", "spot_shadow_sampler")
	pointAtlasFns := strings.ReplaceAll(pointShadowAtlasSampleFnWGSL, "point_shadow_atlas_map", "point_shadow_map")
	pointAtlasFns = strings.ReplaceAll(pointAtlasFns, "point_shadow_atlas_sampler", "point_shadow_sampler")

	return CameraWGSL + "\n" +
		linearToSRGBWGSL + "\n" +
		shadowStructWGSL + "\n" +
		csmStructWGSL + "\n" +
		spotShadowStructWGSL + "\n" +
		spotShadowAtlasStructWGSL + "\n" +
		pointShadowStructWGSL + "\n" +
		pointShadowAtlasStructWGSL + "\n" + `
struct ShadowCatcherDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	shadow_color_opacity: vec4<f32>,
	params: vec4<f32>,
	flags: vec4<u32>,
}

@group(1) @binding(0) var<uniform> sc_draw: ShadowCatcherDrawUniform;

@group(2) @binding(0) var<uniform> shadow: ShadowUniforms;
@group(2) @binding(1) var<uniform> csm: CSMUniforms;
@group(2) @binding(2) var shadow_map: texture_depth_2d;
@group(2) @binding(3) var shadow_sampler: sampler_comparison;
@group(2) @binding(4) var<uniform> spot_shadow: SpotShadow;
@group(2) @binding(5) var<uniform> spot_shadow_atlas: SpotShadowAtlas;
@group(2) @binding(6) var spot_shadow_map: texture_depth_2d;
@group(2) @binding(7) var spot_shadow_sampler: sampler_comparison;
@group(2) @binding(8) var<uniform> point_shadow: PointShadow;
@group(2) @binding(9) var point_shadow_map: texture_depth_2d;
@group(2) @binding(10) var point_shadow_sampler: sampler_comparison;
@group(2) @binding(11) var<uniform> point_shadow_atlas: PointShadowAtlas;
` + shadowSampleFnWGSL + "\n" +
		csmFns + "\n" +
		spotShadowSampleFnWGSL + "\n" +
		spotAtlasFns + "\n" +
		pointShadowSampleFnWGSL + "\n" +
		pointAtlasFns + `
struct ShadowCatcherVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
}

struct ShadowCatcherVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
}

@vertex
fn vs_main(in: ShadowCatcherVertexIn) -> ShadowCatcherVertexOut {
	var out: ShadowCatcherVertexOut;
	let world = sc_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = (sc_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}

@fragment
fn fs_main(in: ShadowCatcherVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let n_len = length(in.world_normal);
	if (n_len > 0.000001) {
		n = in.world_normal / n_len;
	}
	if (sc_draw.flags.x != 0u && !front_facing) {
		n = -n;
	}
	let mask = sc_draw.flags.z;
	var dir_vis: f32 = 1.0;
	if ((mask & 2u) != 0u) {
		dir_vis = mix(1.0, sample_csm_shadow(in.world_pos, n), clamp(sc_draw.params.x, 0.0, 1.0));
	} else if ((mask & 1u) != 0u) {
		dir_vis = sample_directional_shadow(in.world_pos, n);
	}
	var spot_vis: f32 = 1.0;
	if ((mask & 8u) != 0u) {
		let sv = sample_spot_shadow_atlas(in.world_pos, n);
		spot_vis = sv.x * sv.y * sv.z * sv.w;
	} else if ((mask & 4u) != 0u) {
		spot_vis = sample_spot_shadow(in.world_pos, n);
	}
	var pt_vis: f32 = 1.0;
	if ((mask & 32u) != 0u) {
		let pv = sample_point_shadow_atlas(in.world_pos, n);
		pt_vis = pv.x * pv.y * pv.z * pv.w;
	} else if ((mask & 16u) != 0u) {
		pt_vis = sample_point_shadow(in.world_pos, n);
	}
	let combined_vis = clamp(dir_vis * spot_vis * pt_vis, 0.0, 1.0);
	let alpha = clamp((1.0 - combined_vis) * clamp(sc_draw.shadow_color_opacity.a, 0.0, 1.0), 0.0, 1.0);
	var rgb = sc_draw.shadow_color_opacity.rgb;
	if (sc_draw.flags.y == 0u) {
		rgb = linear_to_srgb(rgb);
	}
	return vec4<f32>(rgb, alpha);
}
`
}

type shadowCatcherPipeKey struct {
	alphaBlend  bool
	doubleSided bool
	cullFront   bool
	mirrored    bool
	depthWrite  bool
	noDepthTest bool
	colored     bool
}

type shadowCatcherBGKey struct {
	dirBuf       *gpu.Buffer
	csmBuf       *gpu.Buffer
	dirTex       *gpu.Texture
	dirSamp      *gpu.Sampler
	spotBuf      *gpu.Buffer
	spotAtlasBuf *gpu.Buffer
	spotTex      *gpu.Texture
	spotSamp     *gpu.Sampler
	ptBuf        *gpu.Buffer
	ptAtlasBuf   *gpu.Buffer
	ptTex        *gpu.Texture
	ptSamp       *gpu.Sampler
}

type shadowCatcherBGEntry struct {
	scope *core.Scope
	group *gpu.BindGroup
}

type shadowCatcherRetired struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

// ShadowCatcherPipeline renders meshes with [ShadowCatcherMaterial] against any
// combination of directional/CSM, spot/spot-atlas, and point shadow maps (#4269).
//
// Call [ShadowCatcherPipeline.BeginFrame] once per submitted frame/encoder to
// reset its dynamic uniform ring and flush retired GPU handles, then call
// [ShadowCatcherPipeline.Draw] or [ShadowCatcherPipeline.DrawColored] inside a
// render pass where [CameraGroup] is bound.
type ShadowCatcherPipeline struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	label       string
	colorFmt    gpu.TextureFormat
	depthFmt    gpu.TextureFormat
	sampleCount int
	linearOut   bool
	reversedZ   bool
	blendState  *gpu.BlendState
	cullFront   bool
	mirrored    bool
	retained    bool

	mod           *gpu.ShaderModule
	drawLayout    *gpu.BindGroupLayout
	shadowsLayout *gpu.BindGroupLayout

	dummyDepth        *gpu.Texture
	dummyCompSamp     *gpu.Sampler
	dummyDirBuf       *gpu.Buffer
	dummyCSMBuf       *gpu.Buffer
	dummySpotBuf      *gpu.Buffer
	dummySpotAtlasBuf *gpu.Buffer
	dummyPtBuf        *gpu.Buffer
	dummyPtAtlasBuf   *gpu.Buffer
	dummyTrackIDs     [7]uint64

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringTrackID  uint64
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	pinnedSlot   int
	frameStarted bool

	pipes        map[shadowCatcherPipeKey]*gpu.Pipeline
	pipeTrackIDs []uint64
	bgCache      map[shadowCatcherBGKey]shadowCatcherBGEntry
	bgOrder      []shadowCatcherBGKey
	retired      []shadowCatcherRetired

	scratch [shadowCatcherDrawUniformSize]byte
	closed  bool
}

// NewShadowCatcherPipeline creates a scope-owned [ShadowCatcherPipeline] on dev
// compatible with camLayout ([CameraBuffer.Layout]) at [CameraGroup].
func NewShadowCatcherPipeline(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts ShadowCatcherPipelineOptions) (*ShadowCatcherPipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidShadowCatcher)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidShadowCatcher)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.shadow_catcher"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := ClampSampleCount(dev, opts.SampleCount)
	if sampleCount < 1 {
		sampleCount = 1
	}

	mod, err := compileCachedWGSL(ShadowCatcherWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile shadow catcher shader: %v", ErrInvalidShadowCatcher, err)
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	align := alignUpU64(shadowCatcherDrawUniformSize, minAlign)

	baseScope := ownedChildScope(cx)
	var blendCopy *gpu.BlendState
	if opts.BlendState != nil {
		bc := *opts.BlendState
		blendCopy = &bc
	}
	p := &ShadowCatcherPipeline{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		camLayout:   camLayout,
		label:       label,
		colorFmt:    colorFmt,
		depthFmt:    opts.DepthFormat,
		sampleCount: sampleCount,
		linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
		reversedZ:   opts.ReversedZ,
		blendState:  blendCopy,
		cullFront:   opts.CullFront,
		mirrored:    opts.Mirrored,
		retained:    opts.Retained,
		mod:         mod,
		ringAlign:   align,
		ringCap:     shadowCatcherRingDefaultCap,
		pinnedSlot:  -1,
	}

	var initErr error
	runInScope(baseScope, func() {
		p.drawLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".draw.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex | gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		})
		if initErr != nil {
			return
		}
		p.shadowsLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".shadows.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 9, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 10, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				{Binding: 11, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			},
		})
		if initErr != nil {
			return
		}

		p.dummyDepth, initErr = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:    label + ".dummy.depth",
			Width:    1,
			Height:   1,
			Format:   gpu.FormatDepth32Float,
			Usage:    gpu.TextureRenderAttachment | gpu.TextureSampled,
			Retained: opts.Retained,
		})
		if initErr != nil {
			return
		}
		p.dummyTrackIDs[0] = trackGPUResource(baseScope, GPUResource{
			Label:  label + ".dummy.depth",
			Kind:   GPUResourceTexture,
			Bytes:  4,
			Format: gpu.FormatDepth32Float.String(),
			Owner:  shadowCatcherResourceOwner,
		})

		p.dummyCompSamp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".dummy.comp_sampler",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Compare:      gpu.CompareLessEqual,
			Retained:     opts.Retained,
		})
		if initErr != nil {
			return
		}

		makeDummyBuf := func(slot int, suffix string, size uint64) (*gpu.Buffer, error) {
			b, bErr := dev.CreateBuffer(baseScope, gpu.BufferDesc{
				Label:    label + ".dummy." + suffix,
				Size:     size,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Data:     make([]byte, size),
				Retained: opts.Retained,
			})
			if bErr != nil {
				return nil, bErr
			}
			p.dummyTrackIDs[slot] = trackGPUResource(baseScope, GPUResource{
				Label: label + ".dummy." + suffix,
				Kind:  GPUResourceBuffer,
				Bytes: size,
				Owner: shadowCatcherResourceOwner,
			})
			return b, nil
		}
		if p.dummyDirBuf, initErr = makeDummyBuf(1, "dir", ShadowUniformSize); initErr != nil {
			return
		}
		if p.dummyCSMBuf, initErr = makeDummyBuf(2, "csm", CSMUniformSize); initErr != nil {
			return
		}
		if p.dummySpotBuf, initErr = makeDummyBuf(3, "spot", SpotShadowUniformSize); initErr != nil {
			return
		}
		if p.dummySpotAtlasBuf, initErr = makeDummyBuf(4, "spot_atlas", SpotShadowAtlasUniformSize); initErr != nil {
			return
		}
		if p.dummyPtBuf, initErr = makeDummyBuf(5, "point", PointShadowUniformSize); initErr != nil {
			return
		}
		if p.dummyPtAtlasBuf, initErr = makeDummyBuf(6, "point_atlas", PointShadowAtlasUniformSize); initErr != nil {
			return
		}
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.initRing(); err != nil {
		_ = p.Close()
		return nil, err
	}

	// Pre-create the default alpha-blended, depth-write-off pipeline so shader/layout mismatches fail eagerly.
	if _, err := p.pipelineFor(shadowCatcherPipeKey{
		alphaBlend: true,
		cullFront:  opts.CullFront,
		mirrored:   opts.Mirrored,
	}); err != nil {
		_ = p.Close()
		return nil, err
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *ShadowCatcherPipeline) initRing() error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		buf, err = p.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: shadowCatcherDrawUniformSize},
			},
		})
	})
	if err != nil {
		if bg != nil {
			_ = bg.Close()
		}
		if buf != nil {
			_ = buf.Close()
		}
		disposeScope(sc)
		return err
	}
	runInScope(sc, func() {
		p.ringTrackID = trackGPUResource(sc, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: shadowCatcherResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringBG = bg
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *ShadowCatcherPipeline) allocUniformSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() || p.ringBG == nil || !p.ringBG.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: shadow catcher uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= shadowCatcherRingUnframedMaxSlots {
			p.ringCursor = 0
			if p.pinnedSlot == 0 && p.ringCap > 1 {
				p.ringCursor = 1
			}
		} else {
			newCap := p.ringCap * 2
			if newCap < shadowCatcherRingDefaultCap {
				newCap = shadowCatcherRingDefaultCap
			}
			if !p.frameStarted && newCap > shadowCatcherRingUnframedMaxSlots {
				newCap = shadowCatcherRingUnframedMaxSlots
			}
			if newCap > shadowCatcherRingMaxSlots {
				return nil, 0, fmt.Errorf("%w: draw uniform ring exceeded %d slots in one frame", ErrInvalidShadowCatcher, shadowCatcherRingMaxSlots)
			}
			if err := p.growRing(newCap); err != nil {
				return nil, 0, err
			}
		}
	}
	slot := p.ringCursor
	p.ringCursor++
	if p.pinnedSlot < 0 {
		p.pinnedSlot = slot
	}
	return p.ringBG, uint32(uint64(slot) * p.ringAlign), nil
}

func (p *ShadowCatcherPipeline) growRing(newCap int) error {
	nextScope := ownedChildScope(p.baseScope)
	newBytes := uint64(newCap) * p.ringAlign
	var (
		nextBuf     *gpu.Buffer
		nextBG      *gpu.BindGroup
		nextTrackID uint64
		err         error
	)
	runInScope(nextScope, func() {
		nextBuf, err = p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		nextBG, err = p.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: nextBuf, Size: shadowCatcherDrawUniformSize},
			},
		})
		if err != nil {
			return
		}
		nextTrackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: newBytes,
			Owner: shadowCatcherResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(nextTrackID)
		if nextBG != nil {
			_ = nextBG.Close()
		}
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}
	p.retire(shadowCatcherRetired{scope: p.ringScope, buf: p.ringBuf, group: p.ringBG, trackID: p.ringTrackID})
	p.ringScope = nextScope
	p.ringBuf = nextBuf
	p.ringBG = nextBG
	p.ringTrackID = nextTrackID
	p.ringCap = newCap
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *ShadowCatcherPipeline) retire(r shadowCatcherRetired) {
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > shadowCatcherUnframedRetiredCap {
		drop := len(p.retired) - shadowCatcherUnframedRetiredCap
		for i := range drop {
			p.releaseRetired(p.retired[i])
			p.retired[i] = shadowCatcherRetired{}
		}
		p.retired = p.retired[drop:]
	}
}

func (p *ShadowCatcherPipeline) releaseRetired(r shadowCatcherRetired) {
	untrackGPUResource(r.trackID)
	if r.group != nil {
		_ = r.group.Close()
	}
	if r.buf != nil {
		_ = r.buf.Close()
	}
	disposeScope(r.scope)
}

func (p *ShadowCatcherPipeline) flushRetired() {
	for i := range p.retired {
		p.releaseRetired(p.retired[i])
		p.retired[i] = shadowCatcherRetired{}
	}
	p.retired = p.retired[:0]
}

// BeginFrame resets the dynamic uniform ring cursor and releases any GPU buffers
// or bind groups retired during earlier frames. Call once per submitted frame/encoder.
func (p *ShadowCatcherPipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	p.pinnedSlot = -1
	p.flushRetired()
}

func (p *ShadowCatcherPipeline) pipelineFor(key shadowCatcherPipeKey) (*gpu.Pipeline, error) {
	if p.pipes != nil {
		if existing := p.pipes[key]; existing != nil {
			if existing.Valid() {
				return existing, nil
			}
			delete(p.pipes, key)
		}
	}
	cull := gpu.CullBack
	if key.doubleSided {
		cull = gpu.CullNone
	} else if key.cullFront {
		cull = gpu.CullFront
	}
	frontFace := gpu.FrontCCW
	if key.mirrored {
		frontFace = gpu.FrontCW
	}
	vbuf := MeshVertexLayout()
	if key.colored {
		vbuf = ColoredVertexLayout()
	}
	target := gpu.ColorTargetState{Format: p.colorFmt, WriteMask: gpu.ColorWriteAll}
	if key.alphaBlend {
		if p.blendState != nil {
			bc := *p.blendState
			target.Blend = &bc
		} else {
			target.Blend = gpu.BlendAlpha()
		}
	}
	desc := gpu.PipelineDesc{
		Label:         p.label + ".pipe",
		Vertex:        gpu.ShaderStage{Module: p.mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: p.mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{p.camLayout, p.drawLayout, p.shadowsLayout},
		VertexBuffers: []gpu.VertexBufferLayout{vbuf},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: frontFace,
			CullMode:  cull,
		},
		Targets:     []gpu.ColorTargetState{target},
		SampleCount: p.sampleCount,
		Retained:    p.retained,
	}
	if p.depthFmt != gpu.FormatUndefined {
		ds := DepthStencilState(p.depthFmt, key.depthWrite, p.reversedZ)
		if key.noDepthTest {
			ds.DepthCompare = gpu.CompareAlways
		}
		desc.DepthStencil = ds
	}
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, desc)
		if err != nil {
			return
		}
		trackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".pipe",
			Kind:  GPUResourcePipeline,
			Owner: shadowCatcherResourceOwner,
		})
	})
	if err != nil {
		return nil, err
	}
	if p.pipes == nil {
		p.pipes = make(map[shadowCatcherPipeKey]*gpu.Pipeline)
	}
	p.pipes[key] = pipe
	p.pipeTrackIDs = append(p.pipeTrackIDs, trackID)
	return pipe, nil
}

func (p *ShadowCatcherPipeline) shadowsBindGroup(s ShadowCatcherShadows) (*gpu.BindGroup, uint32, float32, error) {
	key := shadowCatcherBGKey{
		dirBuf:       p.dummyDirBuf,
		csmBuf:       p.dummyCSMBuf,
		dirTex:       p.dummyDepth,
		dirSamp:      p.dummyCompSamp,
		spotBuf:      p.dummySpotBuf,
		spotAtlasBuf: p.dummySpotAtlasBuf,
		spotTex:      p.dummyDepth,
		spotSamp:     p.dummyCompSamp,
		ptBuf:        p.dummyPtBuf,
		ptAtlasBuf:   p.dummyPtAtlasBuf,
		ptTex:        p.dummyDepth,
		ptSamp:       p.dummyCompSamp,
	}
	var activeMask uint32
	var csmStrength float32

	if s.CSM != nil {
		activeMask |= shadowCatcherFlagCSM
		key.csmBuf = s.CSM.UniformBuffer()
		key.dirTex = s.CSM.DepthTexture()
		key.dirSamp = s.CSM.Sampler()
		csmStrength = s.CSMStrength
		if csmStrength == 0 {
			csmStrength = 1
		}
	} else if s.Directional != nil {
		activeMask |= shadowCatcherFlagDirectional
		if s.DirectionalUniforms != nil {
			key.dirBuf = s.DirectionalUniforms
		} else {
			key.dirBuf = s.Directional.UniformBuffer()
		}
		key.dirTex = s.Directional.DepthTexture()
		if s.DirectionalSampler != nil {
			key.dirSamp = s.DirectionalSampler
		} else if s.Directional.activeFilter == ShadowFilterPCF3x3 && s.Directional.linearSamp != nil {
			key.dirSamp = s.Directional.linearSamp
		} else if s.Directional.nearestSamp != nil {
			key.dirSamp = s.Directional.nearestSamp
		}
	}

	if s.SpotAtlas != nil {
		activeMask |= shadowCatcherFlagSpotAtlas
		if s.SpotAtlasUniforms != nil {
			key.spotAtlasBuf = s.SpotAtlasUniforms
		} else {
			key.spotAtlasBuf = s.SpotAtlas.res.uniformBuf
		}
		key.spotTex = s.SpotAtlas.DepthTexture()
		key.spotSamp = s.SpotAtlas.Sampler()
	} else if s.Spot != nil {
		activeMask |= shadowCatcherFlagSpot
		key.spotBuf = s.Spot.res.uniformBuf
		key.spotTex = s.Spot.DepthTexture()
		key.spotSamp = s.Spot.Sampler()
	}

	if s.PointAtlas != nil {
		activeMask |= shadowCatcherFlagPointAtlas
		if s.PointAtlasUniforms != nil {
			key.ptAtlasBuf = s.PointAtlasUniforms
		} else {
			key.ptAtlasBuf = s.PointAtlas.res.uniformBuf
		}
		key.ptTex = s.PointAtlas.DepthTexture()
		key.ptSamp = s.PointAtlas.Sampler()
	} else if s.Point != nil {
		activeMask |= shadowCatcherFlagPoint
		if s.PointUniforms != nil {
			key.ptBuf = s.PointUniforms
		} else {
			key.ptBuf = s.Point.res.uniformBuf
		}
		key.ptTex = s.Point.DepthTexture()
		key.ptSamp = s.Point.Sampler()
	}

	if p.bgCache != nil {
		if entry, ok := p.bgCache[key]; ok {
			if entry.group != nil && entry.group.Valid() {
				return entry.group, activeMask, csmStrength, nil
			}
			delete(p.bgCache, key)
			p.bgOrder = slices.DeleteFunc(p.bgOrder, func(k shadowCatcherBGKey) bool { return k == key })
			p.retire(shadowCatcherRetired{scope: entry.scope, group: entry.group})
		}
	}

	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".shadows.bg",
			Layout: p.shadowsLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: key.dirBuf, Size: ShadowUniformSize},
				{Binding: 1, Buffer: key.csmBuf, Size: CSMUniformSize},
				{Binding: 2, Texture: key.dirTex},
				{Binding: 3, Sampler: key.dirSamp},
				{Binding: 4, Buffer: key.spotBuf, Size: SpotShadowUniformSize},
				{Binding: 5, Buffer: key.spotAtlasBuf, Size: SpotShadowAtlasUniformSize},
				{Binding: 6, Texture: key.spotTex},
				{Binding: 7, Sampler: key.spotSamp},
				{Binding: 8, Buffer: key.ptBuf, Size: PointShadowUniformSize},
				{Binding: 9, Texture: key.ptTex},
				{Binding: 10, Sampler: key.ptSamp},
				{Binding: 11, Buffer: key.ptAtlasBuf, Size: PointShadowAtlasUniformSize},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, 0, 0, err
	}

	if p.bgCache == nil {
		p.bgCache = make(map[shadowCatcherBGKey]shadowCatcherBGEntry)
	}
	if len(p.bgOrder) >= shadowCatcherBGCacheLimit {
		evictKey := p.bgOrder[0]
		p.bgOrder = p.bgOrder[1:]
		if old, ok := p.bgCache[evictKey]; ok {
			delete(p.bgCache, evictKey)
			p.retire(shadowCatcherRetired{scope: old.scope, group: old.group})
		}
	}
	p.bgCache[key] = shadowCatcherBGEntry{scope: sc, group: bg}
	p.bgOrder = append(p.bgOrder, key)
	return bg, activeMask, csmStrength, nil
}

func (p *ShadowCatcherPipeline) encodeDrawUniform(model math3d.Mat4, mat ShadowCatcherMaterial, activeMask uint32, csmStrength float32) []byte {
	nm4 := math3d.Mat4Identity()
	if nm, ok := math3d.NormalMatrix(model); ok {
		nm4 = math3d.Mat4{
			nm[0], nm[1], nm[2], 0,
			nm[3], nm[4], nm[5], 0,
			nm[6], nm[7], nm[8], 0,
			0, 0, 0, 1,
		}
	}
	dst := p.scratch[:]
	putMat4(dst[0:64], &model)
	putMat4(dst[64:128], &nm4)
	putF32(dst[128:132], mat.ShadowColor[0])
	putF32(dst[132:136], mat.ShadowColor[1])
	putF32(dst[136:140], mat.ShadowColor[2])
	putF32(dst[140:144], mat.ShadowOpacity)
	putF32(dst[144:148], csmStrength)
	putF32(dst[148:152], 0)
	putF32(dst[152:156], 0)
	putF32(dst[156:160], 0)
	var dsFlag, linFlag uint32
	if mat.DoubleSided {
		dsFlag = 1
	}
	if p.linearOut {
		linFlag = 1
	}
	binary.LittleEndian.PutUint32(dst[160:164], dsFlag)
	binary.LittleEndian.PutUint32(dst[164:168], linFlag)
	binary.LittleEndian.PutUint32(dst[168:172], activeMask)
	binary.LittleEndian.PutUint32(dst[172:176], 0)
	return dst
}

func shadowCatcherDet3(m math3d.Mat4) float32 {
	c0 := math3d.Vec3{X: m[0], Y: m[1], Z: m[2]}
	c1 := math3d.Vec3{X: m[4], Y: m[5], Z: m[6]}
	c2 := math3d.Vec3{X: m[8], Y: m[9], Z: m[10]}
	return c0.Cross(c1).Dot(c2)
}

func (p *ShadowCatcherPipeline) prepareDraw(pass *gpu.RenderPass, model math3d.Mat4, mat ShadowCatcherMaterial, shadows ShadowCatcherShadows, colored bool) (*gpu.Pipeline, *gpu.BindGroup, uint32, *gpu.BindGroup, error) {
	if p == nil || p.closed || !p.Valid() {
		return nil, nil, 0, nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: shadow catcher pipeline is not valid"}
	}
	if pass == nil {
		return nil, nil, 0, nil, fmt.Errorf("%w: nil render pass", ErrInvalidShadowCatcher)
	}
	if err := mat.Validate(); err != nil {
		return nil, nil, 0, nil, err
	}
	if err := shadows.Validate(); err != nil {
		return nil, nil, 0, nil, err
	}
	for _, f := range model {
		if !finite(f) {
			return nil, nil, 0, nil, fmt.Errorf("%w: model matrix contains non-finite value", ErrInvalidShadowCatcher)
		}
	}
	shadowBG, activeMask, csmStrength, err := p.shadowsBindGroup(shadows)
	if err != nil {
		return nil, nil, 0, nil, err
	}
	mirrored := p.mirrored != (shadowCatcherDet3(model) < 0)
	key := shadowCatcherPipeKey{
		alphaBlend:  mat.effectiveAlphaBlend(),
		doubleSided: mat.DoubleSided,
		cullFront:   p.cullFront,
		mirrored:    mirrored,
		depthWrite:  mat.effectiveDepthWrite(),
		noDepthTest: mat.NoDepthTest,
		colored:     colored,
	}
	pipe, err := p.pipelineFor(key)
	if err != nil {
		return nil, nil, 0, nil, err
	}
	ringBG, off, err := p.allocUniformSlot()
	if err != nil {
		return nil, nil, 0, nil, err
	}
	data := p.encodeDrawUniform(model, mat, activeMask, csmStrength)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), data)
	return pipe, ringBG, off, shadowBG, nil
}

// Draw records a shadow-catcher draw for mesh with world transform model,
// material mat, and active shadow maps shadows into pass. [CameraGroup] must
// already be bound on pass.
func (p *ShadowCatcherPipeline) Draw(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mat ShadowCatcherMaterial, shadows ShadowCatcherShadows) error {
	if mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid mesh", ErrInvalidShadowCatcher)
	}
	pipe, ringBG, off, shadowBG, err := p.prepareDraw(pass, model, mat, shadows, false)
	if err != nil {
		return err
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(ShadowCatcherDrawGroup, ringBG, off)
	pass.SetBindGroup(ShadowCatcherShadowsGroup, shadowBG)
	mesh.Draw(pass)
	return nil
}

// DrawColored records a shadow-catcher draw for a vertex-colored [GPUColoredMesh]
// with world transform model, material mat, and active shadow maps shadows into pass.
// [CameraGroup] must already be bound on pass.
func (p *ShadowCatcherPipeline) DrawColored(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mat ShadowCatcherMaterial, shadows ShadowCatcherShadows) error {
	if mesh == nil || !mesh.Valid() {
		return fmt.Errorf("%w: invalid colored mesh", ErrInvalidShadowCatcher)
	}
	pipe, ringBG, off, shadowBG, err := p.prepareDraw(pass, model, mat, shadows, true)
	if err != nil {
		return err
	}
	pass.SetPipeline(pipe)
	pass.SetBindGroup(ShadowCatcherDrawGroup, ringBG, off)
	pass.SetBindGroup(ShadowCatcherShadowsGroup, shadowBG)
	mesh.Draw(pass)
	return nil
}

// Valid reports whether p and its core GPU resources are open on a live device.
func (p *ShadowCatcherPipeline) Valid() bool {
	return p != nil &&
		!p.closed &&
		p.dev != nil && !p.dev.IsLost() &&
		p.drawLayout != nil && p.drawLayout.Valid() &&
		p.shadowsLayout != nil && p.shadowsLayout.Valid() &&
		p.ringBuf != nil && p.ringBuf.Valid() &&
		p.ringBG != nil && p.ringBG.Valid() &&
		p.dummyDepth != nil && p.dummyDepth.Valid() &&
		p.dummyCompSamp != nil && p.dummyCompSamp.Valid()
}

// Close releases every GPU resource owned by p. Safe to call on nil or more than once.
func (p *ShadowCatcherPipeline) Close() error {
	if p == nil {
		return nil
	}
	p.closed = true
	p.flushRetired()

	var err error
	for k, entry := range p.bgCache {
		if entry.group != nil {
			err = errors.Join(err, entry.group.Close())
		}
		disposeScope(entry.scope)
		delete(p.bgCache, k)
	}
	p.bgOrder = p.bgOrder[:0]

	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	if p.ringBG != nil {
		err = errors.Join(err, p.ringBG.Close())
		p.ringBG = nil
	}
	if p.ringBuf != nil {
		err = errors.Join(err, p.ringBuf.Close())
		p.ringBuf = nil
	}
	disposeScope(p.ringScope)
	p.ringScope = nil

	for _, id := range p.pipeTrackIDs {
		untrackGPUResource(id)
	}
	p.pipeTrackIDs = nil
	for k, pipe := range p.pipes {
		if pipe != nil {
			err = errors.Join(err, pipe.Close())
		}
		delete(p.pipes, k)
	}

	for i := range p.dummyTrackIDs {
		untrackGPUResource(p.dummyTrackIDs[i])
		p.dummyTrackIDs[i] = 0
	}
	if p.dummyPtAtlasBuf != nil {
		err = errors.Join(err, p.dummyPtAtlasBuf.Close())
		p.dummyPtAtlasBuf = nil
	}
	if p.dummyPtBuf != nil {
		err = errors.Join(err, p.dummyPtBuf.Close())
		p.dummyPtBuf = nil
	}
	if p.dummySpotAtlasBuf != nil {
		err = errors.Join(err, p.dummySpotAtlasBuf.Close())
		p.dummySpotAtlasBuf = nil
	}
	if p.dummySpotBuf != nil {
		err = errors.Join(err, p.dummySpotBuf.Close())
		p.dummySpotBuf = nil
	}
	if p.dummyCSMBuf != nil {
		err = errors.Join(err, p.dummyCSMBuf.Close())
		p.dummyCSMBuf = nil
	}
	if p.dummyDirBuf != nil {
		err = errors.Join(err, p.dummyDirBuf.Close())
		p.dummyDirBuf = nil
	}
	if p.dummyCompSamp != nil {
		err = errors.Join(err, p.dummyCompSamp.Close())
		p.dummyCompSamp = nil
	}
	if p.dummyDepth != nil {
		err = errors.Join(err, p.dummyDepth.Close())
		p.dummyDepth = nil
	}
	if p.shadowsLayout != nil {
		err = errors.Join(err, p.shadowsLayout.Close())
		p.shadowsLayout = nil
	}
	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

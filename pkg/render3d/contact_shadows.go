package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidContactShadow is wrapped by validation and lifecycle errors returned by
// [ContactShadowConfig.Validate], [ContactShadowOptions.Validate],
// [NewContactShadowPass], and [ContactShadowPass].
var ErrInvalidContactShadow = errors.New("render3d: invalid contact shadow")

const (
	// DefaultContactShadowResolution is the default square texture resolution for [ContactShadowConfig].
	DefaultContactShadowResolution uint32 = 256
	// MinContactShadowResolution is the smallest resolution accepted by [ContactShadowConfig.Validate].
	MinContactShadowResolution uint32 = 16
	// MaxContactShadowResolution is the largest resolution accepted by [ContactShadowConfig.Validate].
	MaxContactShadowResolution uint32 = 2048

	// DefaultContactShadowWidth is the default X extent of the ground plane in world units.
	DefaultContactShadowWidth float32 = 10
	// DefaultContactShadowDepth is the default Z extent of the ground plane in world units.
	DefaultContactShadowDepth float32 = 10
	// DefaultContactShadowFar is the default upward capture height above the ground plane in world units.
	DefaultContactShadowFar float32 = 4
	// DefaultContactShadowBlur is the default separable Gaussian blur radius scale in texels.
	DefaultContactShadowBlur float32 = 2.0
	// DefaultContactShadowDarkness is the default depth-to-alpha darkness multiplier.
	DefaultContactShadowDarkness float32 = 1.0
	// DefaultContactShadowOpacity is the default maximum shadow quad opacity.
	DefaultContactShadowOpacity float32 = 1.0
	// DefaultContactShadowDepthBias is the default upward vertical offset of the projected ground quad.
	DefaultContactShadowDepthBias float32 = 0.002

	contactShadowResourceOwner        = "contact_shadows"
	contactShadowCasterUniformSize    = 64 // mat4x4<f32> mvp
	contactShadowConvertUniformSize   = 16 // vec4<f32>(darkness, 0, 0, 0)
	contactShadowBlurUniformSize      = 16 // vec4<f32>(dirX, dirY, 0, 0)
	contactShadowQuadUniformSize      = 64 // center_bias(16) + half_extents(16) + color_opacity(16) + flags(16)
	contactShadowCasterDefaultCap     = 128
	contactShadowCasterUnframedCap    = 512
	contactShadowCasterMaxSlots       = 16384
	contactShadowSmallRingDefaultCap  = 16
	contactShadowSmallRingUnframedCap = 64
	contactShadowSmallRingMaxSlots    = 4096
	contactShadowUnframedRetiredCap   = 16
)

// ContactShadowConfig configures the orthographic ground-plane capture volume,
// separable blur, appearance, and static/dynamic bake mode of a [ContactShadowPass] (#4269).
type ContactShadowConfig struct {
	// Center is the world-space center of the horizontal ground plane (Y is the plane elevation).
	Center math3d.Vec3
	// Width is the full X extent of the ground plane in world units (0 defaults to [DefaultContactShadowWidth]).
	Width float32
	// Depth is the full Z extent of the ground plane in world units (0 defaults to [DefaultContactShadowDepth]).
	Depth float32
	// Far is the upward capture height above Center.Y in world units (0 defaults to [DefaultContactShadowFar]).
	Far float32
	// Resolution is the square shadow-map and blur texture resolution in texels
	// (power of two in [MinContactShadowResolution, MaxContactShadowResolution];
	// 0 defaults to [DefaultContactShadowResolution]).
	Resolution uint32
	// Blur scales the separable 9-tap Gaussian blur radius in texels (0 disables blur,
	// producing crisp depth-to-alpha contact shadows). Must be finite and >= 0.
	Blur float32
	// Darkness multiplies (1 - normalizedHeight) during depth-to-alpha conversion
	// (0 defaults to [DefaultContactShadowDarkness]). Higher values keep shadows darker
	// farther above the ground.
	Darkness float32
	// Opacity scales the final ground quad alpha in [0, 1] (0 makes the quad fully transparent).
	// [DefaultContactShadowConfig] sets 1.
	Opacity float32
	// Color is the linear RGB shadow tint (non-negative finite channels; zero is black).
	Color [3]float32
	// Static enables bake-once mode: the depth and blur passes run once (or Frames times
	// when Frames > 0) and then skip re-rendering on subsequent frames until
	// [ContactShadowPass.Invalidate] or [ContactShadowPass.Bake] is called.
	Static bool
	// Frames limits how many frames the depth and blur passes execute before pausing
	// (matching Three.js ContactShadows frames):
	//   - Frames <= 0 and !Static: dynamic per-frame updates every frame.
	//   - Static == true and Frames <= 0: bake once (1 frame).
	//   - Frames > 0: bake for Frames frames then pause until Invalidate/Bake.
	Frames int
	// DepthBias lifts the projected ground quad slightly along +Y above Center.Y to avoid
	// Z-fighting with a coplanar floor mesh. Must be finite and >= 0.
	DepthBias float32
	// ReversedZ selects [gpu.CompareGreater] depth testing when projecting the ground quad
	// into a reversed [1, 0] depth main pass.
	ReversedZ bool
}

// DefaultContactShadowConfig returns balanced studio defaults for [ContactShadowPass]:
// 10x10 ground plane at the origin, Far = 4, 256x256 resolution, Blur = 2.0,
// Darkness = 1.0, Opacity = 1.0, black tint, dynamic updates, and DepthBias = 0.002.
func DefaultContactShadowConfig() ContactShadowConfig {
	return ContactShadowConfig{
		Width:      DefaultContactShadowWidth,
		Depth:      DefaultContactShadowDepth,
		Far:        DefaultContactShadowFar,
		Resolution: DefaultContactShadowResolution,
		Blur:       DefaultContactShadowBlur,
		Darkness:   DefaultContactShadowDarkness,
		Opacity:    DefaultContactShadowOpacity,
		DepthBias:  DefaultContactShadowDepthBias,
	}
}

func (c ContactShadowConfig) normalized() ContactShadowConfig {
	out := c
	if out.Width == 0 {
		out.Width = DefaultContactShadowWidth
	}
	if out.Depth == 0 {
		out.Depth = DefaultContactShadowDepth
	}
	if out.Far == 0 {
		out.Far = DefaultContactShadowFar
	}
	if out.Resolution == 0 {
		out.Resolution = DefaultContactShadowResolution
	}
	if out.Darkness == 0 {
		out.Darkness = DefaultContactShadowDarkness
	}
	return out
}

// Validate checks that every field of c is finite and within valid ranges.
// Every error wraps [ErrInvalidContactShadow].
func (c ContactShadowConfig) Validate() error {
	if !finite3(c.Center) {
		return fmt.Errorf("%w: Center %v must be finite", ErrInvalidContactShadow, c.Center)
	}
	if !finite(c.Width) || c.Width < 0 {
		return fmt.Errorf("%w: Width %v must be finite and >= 0", ErrInvalidContactShadow, c.Width)
	}
	if !finite(c.Depth) || c.Depth < 0 {
		return fmt.Errorf("%w: Depth %v must be finite and >= 0", ErrInvalidContactShadow, c.Depth)
	}
	if !finite(c.Far) || c.Far < 0 {
		return fmt.Errorf("%w: Far %v must be finite and >= 0", ErrInvalidContactShadow, c.Far)
	}
	n := c.normalized()
	if n.Resolution < MinContactShadowResolution || n.Resolution > MaxContactShadowResolution {
		return fmt.Errorf("%w: Resolution %d out of range [%d, %d]", ErrInvalidContactShadow, n.Resolution, MinContactShadowResolution, MaxContactShadowResolution)
	}
	if !isPowerOfTwoU32(n.Resolution) {
		return fmt.Errorf("%w: Resolution %d must be a power of two", ErrInvalidContactShadow, n.Resolution)
	}
	if !finite(c.Blur) || c.Blur < 0 {
		return fmt.Errorf("%w: Blur %v must be finite and >= 0", ErrInvalidContactShadow, c.Blur)
	}
	if !finite(c.Darkness) || c.Darkness < 0 {
		return fmt.Errorf("%w: Darkness %v must be finite and >= 0", ErrInvalidContactShadow, c.Darkness)
	}
	if !finite(c.Opacity) || c.Opacity < 0 || c.Opacity > 1 {
		return fmt.Errorf("%w: Opacity %v must be finite in [0, 1]", ErrInvalidContactShadow, c.Opacity)
	}
	for i, ch := range c.Color {
		if !finite(ch) || ch < 0 {
			return fmt.Errorf("%w: Color[%d] = %v must be finite and >= 0", ErrInvalidContactShadow, i, ch)
		}
	}
	if c.Frames < 0 {
		return fmt.Errorf("%w: Frames %d must be >= 0", ErrInvalidContactShadow, c.Frames)
	}
	if !finite(c.DepthBias) || c.DepthBias < 0 {
		return fmt.Errorf("%w: DepthBias %v must be finite and >= 0", ErrInvalidContactShadow, c.DepthBias)
	}
	return nil
}

// LightViewProj returns the upward-looking orthographic [0, 1]-depth view-projection
// matrix capturing geometry in [Center.Y, Center.Y + Far] over [Center.X +/- Width/2]
// and [Center.Z +/- Depth/2].
func (c ContactShadowConfig) LightViewProj() math3d.Mat4 {
	n := c.normalized()
	eye := n.Center
	target := math3d.Vec3{X: n.Center.X, Y: n.Center.Y + 1, Z: n.Center.Z}
	// Up = +Z yields right = +X and viewY = +Z so ground quad UVs map 1:1 with zero flip.
	view := math3d.LookAt(eye, target, math3d.Vec3{Z: 1})
	hw := n.Width * 0.5
	hd := n.Depth * 0.5
	// Pull near slightly below 0 so casters resting exactly on y = Center.Y are never near-plane clipped.
	nearPad := -min(float32(0.001), n.Far*0.001)
	proj := math3d.OrthoZO(-hw, hw, -hd, hd, nearPad, n.Far)
	return proj.Mul(view)
}

func (c ContactShadowConfig) targetBakeFrames() int {
	if c.Frames > 0 {
		return c.Frames
	}
	if c.Static {
		return 1
	}
	return 0 // dynamic
}

// ContactShadowOptions configures [NewContactShadowPass].
type ContactShadowOptions struct {
	// Label prefixes GPU resources and render passes in capture tools (defaults to "render3d.contact_shadows").
	Label string
	// Config sets the initial ground plane capture volume, blur, appearance, and bake mode.
	Config ContactShadowConfig
	// ColorFormat sets the main pass color attachment format; [gpu.FormatUndefined] defaults to dev.SurfaceFormat().
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing on the projected ground quad when not [gpu.FormatUndefined].
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count of the main pass where [ContactShadowPass.Draw] is called.
	SampleCount int
	// LinearOutput skips manual linear-to-sRGB encoding on the projected ground quad.
	// Automatically enabled when ColorFormat.IsSRGB() is true to prevent double-gamma.
	LinearOutput bool
	// Retained keeps GPU resources recoverable across GPU device loss.
	Retained bool
}

// Validate checks opts.Config and returns an error wrapping [ErrInvalidContactShadow] if invalid.
func (o ContactShadowOptions) Validate() error {
	return o.Config.Validate()
}

const contactShadowDepthWGSL = `struct ContactCasterUniform {
	mvp: mat4x4<f32>,
}

@group(0) @binding(0) var<uniform> caster: ContactCasterUniform;

struct ContactDepthVertexIn {
	@location(0) pos: vec3<f32>,
}

@vertex
fn vs_contact_depth(in: ContactDepthVertexIn) -> @builtin(position) vec4<f32> {
	return caster.mvp * vec4<f32>(in.pos, 1.0);
}
`

const contactShadowFullscreenVertWGSL = `struct ContactFSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_fullscreen(@builtin(vertex_index) vid: u32) -> ContactFSOut {
	var pos = vec2<f32>(-1.0, -1.0);
	var uv = vec2<f32>(0.0, 1.0);
	if (vid == 1u) {
		pos = vec2<f32>(3.0, -1.0);
		uv = vec2<f32>(2.0, 1.0);
	} else if (vid == 2u) {
		pos = vec2<f32>(-1.0, 3.0);
		uv = vec2<f32>(0.0, -1.0);
	}
	var out: ContactFSOut;
	out.clip = vec4<f32>(pos, 0.0, 1.0);
	out.uv = uv;
	return out;
}
`

const contactShadowConvertWGSL = contactShadowFullscreenVertWGSL + `
struct ContactConvertUniform {
	params: vec4<f32>, // x = darkness
}

@group(0) @binding(0) var<uniform> u: ContactConvertUniform;
@group(0) @binding(1) var depth_tex: texture_depth_2d;
@group(0) @binding(2) var depth_samp: sampler;

@fragment
fn fs_convert(in: ContactFSOut) -> @location(0) vec4<f32> {
	let d = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	var occ: f32 = 0.0;
	if (d < 0.9999) {
		occ = clamp((1.0 - clamp(d, 0.0, 1.0)) * u.params.x, 0.0, 1.0);
	}
	return vec4<f32>(occ, occ, occ, occ);
}
`

const contactShadowBlurWGSL = contactShadowFullscreenVertWGSL + `
struct ContactBlurUniform {
	dir: vec4<f32>, // xy = texel step along blur axis
}

@group(0) @binding(0) var<uniform> u: ContactBlurUniform;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;

fn contact_blur_tap(uv: vec2<f32>) -> f32 {
	if (uv.x < 0.0 || uv.x > 1.0 || uv.y < 0.0 || uv.y > 1.0) {
		return 0.0;
	}
	return textureSampleLevel(src_tex, src_samp, uv, 0.0).r;
}

@fragment
fn fs_blur(in: ContactFSOut) -> @location(0) vec4<f32> {
	let step = u.dir.xy;
	var sum = contact_blur_tap(in.uv) * 0.20416369;
	sum = sum + (contact_blur_tap(in.uv + step * 1.0) + contact_blur_tap(in.uv - step * 1.0)) * 0.18017382;
	sum = sum + (contact_blur_tap(in.uv + step * 2.0) + contact_blur_tap(in.uv - step * 2.0)) * 0.12383154;
	sum = sum + (contact_blur_tap(in.uv + step * 3.0) + contact_blur_tap(in.uv - step * 3.0)) * 0.06628225;
	sum = sum + (contact_blur_tap(in.uv + step * 4.0) + contact_blur_tap(in.uv - step * 4.0)) * 0.02763055;
	let v = clamp(sum, 0.0, 1.0);
	return vec4<f32>(v, v, v, v);
}
`

const contactShadowQuadWGSL = CameraWGSL + "\n" + linearToSRGBWGSL + `
struct ContactQuadUniform {
	center_bias: vec4<f32>,   // xyz = center, w = depth_bias
	half_extents: vec4<f32>,  // x = width*0.5, y = depth*0.5
	color_opacity: vec4<f32>, // rgb = linear color, a = opacity
	flags: vec4<u32>,         // x = linear_output
}

@group(1) @binding(0) var<uniform> quad: ContactQuadUniform;
@group(1) @binding(1) var shadow_tex: texture_2d<f32>;
@group(1) @binding(2) var shadow_samp: sampler;

struct ContactQuadOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_quad(@builtin(vertex_index) vid: u32) -> ContactQuadOut {
	let cx = quad.center_bias.x;
	let cy = quad.center_bias.y + quad.center_bias.w;
	let cz = quad.center_bias.z;
	let hw = quad.half_extents.x;
	let hd = quad.half_extents.y;
	var world = vec3<f32>(cx - hw, cy, cz + hd);
	var uv = vec2<f32>(0.0, 0.0);
	if (vid == 1u) {
		world = vec3<f32>(cx + hw, cy, cz + hd);
		uv = vec2<f32>(1.0, 0.0);
	} else if (vid == 2u || vid == 4u) {
		world = vec3<f32>(cx + hw, cy, cz - hd);
		uv = vec2<f32>(1.0, 1.0);
	} else if (vid == 5u) {
		world = vec3<f32>(cx - hw, cy, cz - hd);
		uv = vec2<f32>(0.0, 1.0);
	}
	var out: ContactQuadOut;
	out.clip = camera.view_proj * vec4<f32>(world, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_quad(in: ContactQuadOut) -> @location(0) vec4<f32> {
	let occ = textureSampleLevel(shadow_tex, shadow_samp, in.uv, 0.0).r;
	let alpha = clamp(occ * clamp(quad.color_opacity.a, 0.0, 1.0), 0.0, 1.0);
	var rgb = quad.color_opacity.rgb;
	if (quad.flags.x == 0u) {
		rgb = linear_to_srgb(rgb);
	}
	return vec4<f32>(rgb, alpha);
}
`

type contactShadowRetired struct {
	scope   *core.Scope
	rt      *RenderTexture
	target  *gpu.RenderTarget
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	pipe    *gpu.Pipeline
	trackID uint64
}

type contactUniformRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	bg      *gpu.BindGroup
	trackID uint64
	align   uint64
	elemSz  uint64
	cap     int
	cursor  int
	pinned  int
}

// ContactShadowPass renders orthographic ground-plane contact shadows from an
// upward-looking camera beneath the ground plane into a depth-only [RenderTexture],
// converts depth to height-attenuated shadow alpha, applies a separable Gaussian
// blur ping-pong pass, and projects a soft, alpha-blended ground quad into the
// main scene render pass (#4269).
//
// It works in IBL-only scenes with zero directional lights, supports both static
// bake-once mode ([ContactShadowConfig.Static] / [ContactShadowConfig.Frames])
// and dynamic per-frame updates, and uses dynamic-offset uniform rings reset in
// [ContactShadowPass.BeginFrame].
type ContactShadowPass struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	label       string
	cfg         ContactShadowConfig
	colorFmt    gpu.TextureFormat
	depthFmt    gpu.TextureFormat
	sampleCount int
	linearOut   bool
	retained    bool

	depthMod   *gpu.ShaderModule
	convertMod *gpu.ShaderModule
	blurMod    *gpu.ShaderModule
	quadMod    *gpu.ShaderModule

	casterLayout  *gpu.BindGroupLayout
	convertLayout *gpu.BindGroupLayout
	blurLayout    *gpu.BindGroupLayout
	quadLayout    *gpu.BindGroupLayout

	depthPipe        *gpu.Pipeline
	depthColoredPipe *gpu.Pipeline
	convertPipe      *gpu.Pipeline
	blurPipe         *gpu.Pipeline
	quadPipe         *gpu.Pipeline
	quadReversedZ    bool
	pipeTrackIDs     [5]uint64

	nearestSamp *gpu.Sampler
	linearSamp  *gpu.Sampler

	targetScope *core.Scope
	depthRT     *RenderTexture
	pingRT      *gpu.RenderTarget
	pongRT      *gpu.RenderTarget
	pingTrackID uint64
	pongTrackID uint64
	targetRes   uint32

	casterRing  contactUniformRing
	convertRing contactUniformRing
	blurRing    contactUniformRing
	quadRing    contactUniformRing

	// Bind groups tied to current ring buffers and targets (rebuilt cleanly on resize or ring growth).
	convertBGScope *core.Scope
	convertBG      *gpu.BindGroup
	blurHBGScope   *core.Scope
	blurHBG        *gpu.BindGroup
	blurVBGScope   *core.Scope
	blurVBG        *gpu.BindGroup
	quadBGScope    *core.Scope
	quadBG         *gpu.BindGroup

	frameStarted bool
	retired      []contactShadowRetired

	lightVP     math3d.Mat4
	passActive  bool
	bakedFrames int
	dirty       bool
	updateCount uint64

	casterScratch [contactShadowCasterUniformSize]byte
	smallScratch  [contactShadowQuadUniformSize]byte
	closed        bool
}

// NewContactShadowPass validates opts and allocates all GPU resources for
// orthographic ground contact shadows on dev, scoped to cx.
func NewContactShadowPass(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts ContactShadowOptions) (*ContactShadowPass, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidContactShadow)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, fmt.Errorf("%w: invalid camera bind group layout", ErrInvalidContactShadow)
	}

	cfg := opts.Config.normalized()
	if lim := dev.Limits().MaxTextureDimension2D; lim > 0 && cfg.Resolution > lim {
		return nil, fmt.Errorf("%w: Resolution %d exceeds device MaxTextureDimension2D %d", ErrInvalidContactShadow, cfg.Resolution, lim)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.contact_shadows"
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

	depthMod, err := compileCachedWGSL(contactShadowDepthWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile depth shader: %v", ErrInvalidContactShadow, err)
	}
	convertMod, err := compileCachedWGSL(contactShadowConvertWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile convert shader: %v", ErrInvalidContactShadow, err)
	}
	blurMod, err := compileCachedWGSL(contactShadowBlurWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile blur shader: %v", ErrInvalidContactShadow, err)
	}
	quadMod, err := compileCachedWGSL(contactShadowQuadWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile quad shader: %v", ErrInvalidContactShadow, err)
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}

	baseScope := ownedChildScope(cx)
	p := &ContactShadowPass{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		camLayout:   camLayout,
		label:       label,
		cfg:         cfg,
		colorFmt:    colorFmt,
		depthFmt:    opts.DepthFormat,
		sampleCount: sampleCount,
		linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
		retained:    opts.Retained,
		depthMod:    depthMod,
		convertMod:  convertMod,
		blurMod:     blurMod,
		quadMod:     quadMod,
		lightVP:     cfg.LightViewProj(),
		dirty:       true,
		casterRing: contactUniformRing{
			align:  alignUpU64(contactShadowCasterUniformSize, minAlign),
			elemSz: contactShadowCasterUniformSize,
			cap:    contactShadowCasterDefaultCap,
			pinned: -1,
		},
		convertRing: contactUniformRing{
			align:  alignUpU64(contactShadowConvertUniformSize, minAlign),
			elemSz: contactShadowConvertUniformSize,
			cap:    contactShadowSmallRingDefaultCap,
			pinned: -1,
		},
		blurRing: contactUniformRing{
			align:  alignUpU64(contactShadowBlurUniformSize, minAlign),
			elemSz: contactShadowBlurUniformSize,
			cap:    contactShadowSmallRingDefaultCap,
			pinned: -1,
		},
		quadRing: contactUniformRing{
			align:  alignUpU64(contactShadowQuadUniformSize, minAlign),
			elemSz: contactShadowQuadUniformSize,
			cap:    contactShadowSmallRingDefaultCap,
			pinned: -1,
		},
	}

	var initErr error
	runInScope(baseScope, func() {
		p.casterLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".caster.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		})
		if initErr != nil {
			return
		}
		p.convertLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".convert.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if initErr != nil {
			return
		}
		p.blurLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".blur.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if initErr != nil {
			return
		}
		p.quadLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".quad.layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		})
		if initErr != nil {
			return
		}

		p.nearestSamp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if initErr != nil {
			return
		}
		p.linearSamp, initErr = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".linear",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if initErr != nil {
			return
		}

		mkDepthPipe := func(suffix string, vbuf gpu.VertexBufferLayout, slot int) (*gpu.Pipeline, error) {
			pipe, pErr := dev.CreatePipeline(baseScope, gpu.PipelineDesc{
				Label:         label + ".depth" + suffix,
				Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_contact_depth"},
				Layouts:       []*gpu.BindGroupLayout{p.casterLayout},
				VertexBuffers: []gpu.VertexBufferLayout{vbuf},
				Primitive: gpu.PrimitiveState{
					Topology:  gpu.TopologyTriangleList,
					FrontFace: gpu.FrontCCW,
					CullMode:  gpu.CullNone,
				},
				DepthStencil: &gpu.DepthStencilState{
					Format:       gpu.FormatDepth32Float,
					DepthWrite:   true,
					DepthCompare: gpu.CompareLess,
				},
				SampleCount: 1,
				Retained:    opts.Retained,
			})
			if pErr != nil {
				return nil, pErr
			}
			p.pipeTrackIDs[slot] = trackGPUResource(baseScope, GPUResource{
				Label: label + ".depth" + suffix,
				Kind:  GPUResourcePipeline,
				Owner: contactShadowResourceOwner,
			})
			return pipe, nil
		}
		if p.depthPipe, initErr = mkDepthPipe("", MeshVertexLayout(), 0); initErr != nil {
			return
		}
		if p.depthColoredPipe, initErr = mkDepthPipe(".colored", ColoredVertexLayout(), 1); initErr != nil {
			return
		}

		p.convertPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    label + ".convert",
			Vertex:   gpu.ShaderStage{Module: convertMod, EntryPoint: "vs_fullscreen"},
			Fragment: gpu.ShaderStage{Module: convertMod, EntryPoint: "fs_convert"},
			Layouts:  []*gpu.BindGroupLayout{p.convertLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:     []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    opts.Retained,
		})
		if initErr != nil {
			return
		}
		p.pipeTrackIDs[2] = trackGPUResource(baseScope, GPUResource{
			Label: label + ".convert",
			Kind:  GPUResourcePipeline,
			Owner: contactShadowResourceOwner,
		})

		p.blurPipe, initErr = dev.CreatePipeline(baseScope, gpu.PipelineDesc{
			Label:    label + ".blur",
			Vertex:   gpu.ShaderStage{Module: blurMod, EntryPoint: "vs_fullscreen"},
			Fragment: gpu.ShaderStage{Module: blurMod, EntryPoint: "fs_blur"},
			Layouts:  []*gpu.BindGroupLayout{p.blurLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:     []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
			SampleCount: 1,
			Retained:    opts.Retained,
		})
		if initErr != nil {
			return
		}
		p.pipeTrackIDs[3] = trackGPUResource(baseScope, GPUResource{
			Label: label + ".blur",
			Kind:  GPUResourcePipeline,
			Owner: contactShadowResourceOwner,
		})
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.buildQuadPipeline(cfg.ReversedZ); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.initRing(&p.casterRing, p.casterLayout, ".caster.ring"); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.initRing(&p.convertRing, nil, ".convert.ring"); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.initRing(&p.blurRing, nil, ".blur.ring"); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.initRing(&p.quadRing, nil, ".quad.ring"); err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocTargets(cfg.Resolution); err != nil {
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

func (p *ContactShadowPass) buildQuadPipeline(reversedZ bool) error {
	desc := gpu.PipelineDesc{
		Label:    p.label + ".quad",
		Vertex:   gpu.ShaderStage{Module: p.quadMod, EntryPoint: "vs_quad"},
		Fragment: gpu.ShaderStage{Module: p.quadMod, EntryPoint: "fs_quad"},
		Layouts:  []*gpu.BindGroupLayout{p.camLayout, p.quadLayout},
		Primitive: gpu.PrimitiveState{
			Topology:  gpu.TopologyTriangleList,
			FrontFace: gpu.FrontCCW,
			CullMode:  gpu.CullBack,
		},
		Targets: []gpu.ColorTargetState{{
			Format:    p.colorFmt,
			Blend:     gpu.BlendAlpha(),
			WriteMask: gpu.ColorWriteAll,
		}},
		SampleCount: p.sampleCount,
		Retained:    p.retained,
	}
	if p.depthFmt != gpu.FormatUndefined {
		desc.DepthStencil = DepthStencilState(p.depthFmt, false, reversedZ)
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
			Label: p.label + ".quad",
			Kind:  GPUResourcePipeline,
			Owner: contactShadowResourceOwner,
		})
	})
	if err != nil {
		return err
	}
	if p.quadPipe != nil {
		p.retire(contactShadowRetired{pipe: p.quadPipe, trackID: p.pipeTrackIDs[4]})
	}
	p.quadPipe = pipe
	p.pipeTrackIDs[4] = trackID
	p.quadReversedZ = reversedZ
	return nil
}

func (p *ContactShadowPass) initRing(r *contactUniformRing, soloLayout *gpu.BindGroupLayout, suffix string) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(r.cap) * r.align
	var (
		buf     *gpu.Buffer
		bg      *gpu.BindGroup
		trackID uint64
		err     error
	)
	runInScope(sc, func() {
		buf, err = p.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + suffix,
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		if soloLayout != nil {
			bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
				Label:  p.label + suffix + ".bg",
				Layout: soloLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: buf, Size: r.elemSz},
				},
			})
			if err != nil {
				return
			}
		}
		trackID = trackGPUResource(sc, GPUResource{
			Label: p.label + suffix,
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: contactShadowResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(trackID)
		if bg != nil {
			_ = bg.Close()
		}
		if buf != nil {
			_ = buf.Close()
		}
		disposeScope(sc)
		return err
	}
	r.scope = sc
	r.buf = buf
	r.bg = bg
	r.trackID = trackID
	r.cursor = 0
	r.pinned = -1
	return nil
}

func (p *ContactShadowPass) allocRingSlot(r *contactUniformRing, soloLayout *gpu.BindGroupLayout, suffix string, defaultCap, unframedCap, maxCap int) (uint32, bool, error) {
	if r.buf == nil || !r.buf.Valid() {
		return 0, false, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: contact shadow uniform ring is not valid"}
	}
	grew := false
	if r.cursor >= r.cap {
		if !p.frameStarted && r.cap >= unframedCap {
			r.cursor = 0
			if r.pinned == 0 && r.cap > 1 {
				r.cursor = 1
			}
		} else {
			newCap := r.cap * 2
			if newCap < defaultCap {
				newCap = defaultCap
			}
			if !p.frameStarted && newCap > unframedCap {
				newCap = unframedCap
			}
			if newCap > maxCap {
				return 0, false, fmt.Errorf("%w: %s uniform ring exceeded %d slots in one frame", ErrInvalidContactShadow, suffix, maxCap)
			}
			next := contactUniformRing{align: r.align, elemSz: r.elemSz, cap: newCap, pinned: -1}
			if err := p.initRing(&next, soloLayout, suffix); err != nil {
				return 0, false, err
			}
			p.retire(contactShadowRetired{scope: r.scope, buf: r.buf, group: r.bg, trackID: r.trackID})
			*r = next
			grew = true
		}
	}
	slot := r.cursor
	r.cursor++
	if r.pinned < 0 {
		r.pinned = slot
	}
	return uint32(uint64(slot) * r.align), grew, nil
}

func (p *ContactShadowPass) allocTargets(res uint32) error {
	sc := ownedChildScope(p.baseScope)
	var (
		depthRT     *RenderTexture
		pingRT      *gpu.RenderTarget
		pongRT      *gpu.RenderTarget
		pingTrackID uint64
		pongTrackID uint64
		err         error
	)
	runInScope(sc, func() {
		depthRT, err = NewRenderTexture(sc, p.dev, RenderTextureDesc{
			Label:       p.label + ".depth",
			Width:       res,
			Height:      res,
			DepthFormat: gpu.FormatDepth32Float,
			DepthOnly:   true,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		pingRT, err = p.dev.CreateRenderTarget(sc, gpu.RenderTargetDesc{
			Label:       p.label + ".ping",
			Width:       res,
			Height:      res,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		pingTrackID = trackGPUResource(sc, GPUResource{
			Label:  p.label + ".ping",
			Kind:   GPUResourceTexture,
			Bytes:  uint64(res) * uint64(res) * 4,
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  contactShadowResourceOwner,
		})
		pongRT, err = p.dev.CreateRenderTarget(sc, gpu.RenderTargetDesc{
			Label:       p.label + ".pong",
			Width:       res,
			Height:      res,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		pongTrackID = trackGPUResource(sc, GPUResource{
			Label:  p.label + ".pong",
			Kind:   GPUResourceTexture,
			Bytes:  uint64(res) * uint64(res) * 4,
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  contactShadowResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(pongTrackID)
		untrackGPUResource(pingTrackID)
		if pongRT != nil {
			_ = pongRT.Close()
		}
		if pingRT != nil {
			_ = pingRT.Close()
		}
		if depthRT != nil {
			_ = depthRT.Close()
		}
		disposeScope(sc)
		return err
	}

	// Transactional swap: retire old targets and dependent bind groups cleanly.
	if p.targetScope != nil {
		p.retire(contactShadowRetired{rt: p.depthRT})
		p.retire(contactShadowRetired{target: p.pingRT, trackID: p.pingTrackID})
		p.retire(contactShadowRetired{target: p.pongRT, trackID: p.pongTrackID})
		p.retire(contactShadowRetired{scope: p.targetScope})
	}
	p.retireDependentBindGroups()

	p.targetScope = sc
	p.depthRT = depthRT
	p.pingRT = pingRT
	p.pongRT = pongRT
	p.pingTrackID = pingTrackID
	p.pongTrackID = pongTrackID
	p.targetRes = res

	return p.rebuildDependentBindGroups()
}

func (p *ContactShadowPass) retireDependentBindGroups() {
	if p.convertBG != nil || p.convertBGScope != nil {
		p.retire(contactShadowRetired{scope: p.convertBGScope, group: p.convertBG})
		p.convertBG = nil
		p.convertBGScope = nil
	}
	if p.blurHBG != nil || p.blurHBGScope != nil {
		p.retire(contactShadowRetired{scope: p.blurHBGScope, group: p.blurHBG})
		p.blurHBG = nil
		p.blurHBGScope = nil
	}
	if p.blurVBG != nil || p.blurVBGScope != nil {
		p.retire(contactShadowRetired{scope: p.blurVBGScope, group: p.blurVBG})
		p.blurVBG = nil
		p.blurVBGScope = nil
	}
	if p.quadBG != nil || p.quadBGScope != nil {
		p.retire(contactShadowRetired{scope: p.quadBGScope, group: p.quadBG})
		p.quadBG = nil
		p.quadBGScope = nil
	}
}

func (p *ContactShadowPass) rebuildConvertBG() error {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".convert.bg",
			Layout: p.convertLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.convertRing.buf, Size: contactShadowConvertUniformSize},
				{Binding: 1, Texture: p.depthRT.DepthTexture()},
				{Binding: 2, Sampler: p.nearestSamp},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	if p.convertBG != nil || p.convertBGScope != nil {
		p.retire(contactShadowRetired{scope: p.convertBGScope, group: p.convertBG})
	}
	p.convertBGScope = sc
	p.convertBG = bg
	return nil
}

func (p *ContactShadowPass) rebuildBlurBGs() error {
	scH := ownedChildScope(p.baseScope)
	scV := ownedChildScope(p.baseScope)
	var (
		bgH *gpu.BindGroup
		bgV *gpu.BindGroup
		err error
	)
	runInScope(scH, func() {
		bgH, err = p.dev.CreateBindGroupDesc(scH, gpu.BindGroupDesc{
			Label:  p.label + ".blur.h.bg",
			Layout: p.blurLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.blurRing.buf, Size: contactShadowBlurUniformSize},
				{Binding: 1, Texture: p.pingRT.Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		disposeScope(scH)
		disposeScope(scV)
		return err
	}
	runInScope(scV, func() {
		bgV, err = p.dev.CreateBindGroupDesc(scV, gpu.BindGroupDesc{
			Label:  p.label + ".blur.v.bg",
			Layout: p.blurLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.blurRing.buf, Size: contactShadowBlurUniformSize},
				{Binding: 1, Texture: p.pongRT.Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		_ = bgH.Close()
		disposeScope(scH)
		disposeScope(scV)
		return err
	}
	if p.blurHBG != nil || p.blurHBGScope != nil {
		p.retire(contactShadowRetired{scope: p.blurHBGScope, group: p.blurHBG})
	}
	if p.blurVBG != nil || p.blurVBGScope != nil {
		p.retire(contactShadowRetired{scope: p.blurVBGScope, group: p.blurVBG})
	}
	p.blurHBGScope = scH
	p.blurHBG = bgH
	p.blurVBGScope = scV
	p.blurVBG = bgV
	return nil
}

func (p *ContactShadowPass) rebuildQuadBG() error {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".quad.bg",
			Layout: p.quadLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: p.quadRing.buf, Size: contactShadowQuadUniformSize},
				{Binding: 1, Texture: p.pingRT.Color},
				{Binding: 2, Sampler: p.linearSamp},
			},
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	if p.quadBG != nil || p.quadBGScope != nil {
		p.retire(contactShadowRetired{scope: p.quadBGScope, group: p.quadBG})
	}
	p.quadBGScope = sc
	p.quadBG = bg
	return nil
}

func (p *ContactShadowPass) rebuildDependentBindGroups() error {
	if err := p.rebuildConvertBG(); err != nil {
		return err
	}
	if err := p.rebuildBlurBGs(); err != nil {
		return err
	}
	return p.rebuildQuadBG()
}

func (p *ContactShadowPass) retire(r contactShadowRetired) {
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > contactShadowUnframedRetiredCap {
		drop := len(p.retired) - contactShadowUnframedRetiredCap
		for i := range drop {
			p.releaseRetired(p.retired[i])
			p.retired[i] = contactShadowRetired{}
		}
		p.retired = p.retired[drop:]
	}
}

func (p *ContactShadowPass) releaseRetired(r contactShadowRetired) {
	untrackGPUResource(r.trackID)
	if r.group != nil {
		_ = r.group.Close()
	}
	if r.buf != nil {
		_ = r.buf.Close()
	}
	if r.pipe != nil {
		_ = r.pipe.Close()
	}
	if r.target != nil {
		_ = r.target.Close()
	}
	if r.rt != nil {
		_ = r.rt.Close()
	}
	disposeScope(r.scope)
}

func (p *ContactShadowPass) flushRetired() {
	for i := range p.retired {
		p.releaseRetired(p.retired[i])
		p.retired[i] = contactShadowRetired{}
	}
	p.retired = p.retired[:0]
}

// BeginFrame resets all dynamic uniform ring cursors and releases any GPU
// resources retired by earlier resizes or ring growth. Call once per submitted
// frame/encoder before recording depth/blur passes or drawing the ground quad.
func (p *ContactShadowPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.casterRing.cursor = 0
	p.casterRing.pinned = -1
	p.convertRing.cursor = 0
	p.convertRing.pinned = -1
	p.blurRing.cursor = 0
	p.blurRing.pinned = -1
	p.quadRing.cursor = 0
	p.quadRing.pinned = -1
	p.flushRetired()
}

// Config returns the active normalized [ContactShadowConfig].
func (p *ContactShadowPass) Config() ContactShadowConfig {
	if p == nil {
		return ContactShadowConfig{}
	}
	return p.cfg
}

// SetConfig updates p's configuration. Changing Resolution reallocates internal
// render targets transactionally; changing capture geometry, Blur, Darkness, or
// Static/Frames marks a static bake dirty so the next [ContactShadowPass.Record]
// or [ContactShadowPass.BeginDepthPass] re-bakes cleanly.
func (p *ContactShadowPass) SetConfig(cfg ContactShadowConfig) error {
	if p == nil || p.closed || !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: contact shadow pass is not valid"}
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	n := cfg.normalized()
	if lim := p.dev.Limits().MaxTextureDimension2D; lim > 0 && n.Resolution > lim {
		return fmt.Errorf("%w: Resolution %d exceeds device MaxTextureDimension2D %d", ErrInvalidContactShadow, n.Resolution, lim)
	}
	if n.Resolution != p.targetRes {
		if err := p.allocTargets(n.Resolution); err != nil {
			return err
		}
		p.dirty = true
		p.bakedFrames = 0
	}
	if n.ReversedZ != p.quadReversedZ {
		if err := p.buildQuadPipeline(n.ReversedZ); err != nil {
			return err
		}
	}
	captureChanged := n.Center != p.cfg.Center ||
		n.Width != p.cfg.Width ||
		n.Depth != p.cfg.Depth ||
		n.Far != p.cfg.Far ||
		n.Blur != p.cfg.Blur ||
		n.Darkness != p.cfg.Darkness ||
		n.Static != p.cfg.Static ||
		n.Frames != p.cfg.Frames
	p.cfg = n
	p.lightVP = n.LightViewProj()
	if captureChanged {
		p.dirty = true
		p.bakedFrames = 0
	}
	return nil
}

// Invalidate marks the baked contact shadow dirty so the next [ContactShadowPass.BeginDepthPass]
// or [ContactShadowPass.Record] re-renders depth and blur even in static/framed bake mode.
func (p *ContactShadowPass) Invalidate() {
	if p == nil {
		return
	}
	p.dirty = true
	p.bakedFrames = 0
}

// Bake is an alias for [ContactShadowPass.Invalidate] that schedules a fresh bake
// on the next capture pass.
func (p *ContactShadowPass) Bake() {
	p.Invalidate()
}

// NeedsUpdate reports whether the depth capture and blur passes will run on the
// next [ContactShadowPass.BeginDepthPass] or [ContactShadowPass.Record] call.
// Dynamic mode always returns true; static/framed mode returns true while dirty
// or until the frame budget has been satisfied.
func (p *ContactShadowPass) NeedsUpdate() bool {
	if p == nil || p.closed || !p.Valid() {
		return false
	}
	target := p.cfg.targetBakeFrames()
	if target <= 0 {
		return true
	}
	return p.dirty || p.bakedFrames < target
}

// UpdateCount returns how many times the depth-capture and blur passes have executed.
func (p *ContactShadowPass) UpdateCount() uint64 {
	if p == nil {
		return 0
	}
	return p.updateCount
}

// LightViewProj returns the active upward-looking orthographic view-projection matrix.
func (p *ContactShadowPass) LightViewProj() math3d.Mat4 {
	if p == nil {
		return math3d.Mat4Identity()
	}
	return p.lightVP
}

// ShadowTexture returns the blurred contact-shadow alpha texture (RGBA8Unorm, occlusion in R/G/B/A),
// or nil when p is closed or invalid.
func (p *ContactShadowPass) ShadowTexture() *gpu.Texture {
	if p == nil || p.closed || p.pingRT == nil {
		return nil
	}
	return p.pingRT.Color
}

// DepthTexture returns the depth-only orthographic capture texture (Depth32Float),
// or nil when p is closed or invalid.
func (p *ContactShadowPass) DepthTexture() *gpu.Texture {
	if p == nil || p.closed || p.depthRT == nil {
		return nil
	}
	return p.depthRT.DepthTexture()
}

// BeginDepthPass begins the upward-looking orthographic depth pass when
// [ContactShadowPass.NeedsUpdate] is true and returns the active render pass.
//
// In static/framed bake mode when already clean, BeginDepthPass returns nil so
// callers skip submitting casters cleanly with zero GPU work.
func (p *ContactShadowPass) BeginDepthPass(target ShadowPassTarget) *gpu.RenderPass {
	if p == nil || target == nil || p.closed || !p.Valid() || !p.NeedsUpdate() {
		return nil
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label + ".depth",
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      p.depthRT.DepthTexture(),
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	if pass == nil {
		return nil
	}
	p.passActive = true
	return pass
}

func (p *ContactShadowPass) drawCasterInternal(pass *gpu.RenderPass, pipe *gpu.Pipeline, model math3d.Mat4) (uint32, bool) {
	if p == nil || pass == nil || pipe == nil || p.closed || !p.passActive || !p.Valid() {
		return 0, false
	}
	for _, f := range model {
		if !finite(f) {
			return 0, false
		}
	}
	off, _, err := p.allocRingSlot(&p.casterRing, p.casterLayout, ".caster.ring", contactShadowCasterDefaultCap, contactShadowCasterUnframedCap, contactShadowCasterMaxSlots)
	if err != nil {
		return 0, false
	}
	mvp := p.lightVP.Mul(model)
	putMat4(p.casterScratch[:], &mvp)
	p.dev.WriteBuffer(p.casterRing.buf, uint64(off), p.casterScratch[:])
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, p.casterRing.bg, off)
	return off, true
}

// DrawCaster records mesh into an active pass started by [ContactShadowPass.BeginDepthPass].
func (p *ContactShadowPass) DrawCaster(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4) {
	if mesh == nil || !mesh.Valid() {
		return
	}
	if _, ok := p.drawCasterInternal(pass, p.depthPipe, model); !ok {
		return
	}
	mesh.Draw(pass)
}

// DrawColoredCaster records a vertex-colored [GPUColoredMesh] into an active
// pass started by [ContactShadowPass.BeginDepthPass].
func (p *ContactShadowPass) DrawColoredCaster(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4) {
	if mesh == nil || !mesh.Valid() {
		return
	}
	if _, ok := p.drawCasterInternal(pass, p.depthColoredPipe, model); !ok {
		return
	}
	mesh.Draw(pass)
}

// EndDepthPass ends the depth pass started by [ContactShadowPass.BeginDepthPass],
// runs the depth-to-alpha conversion pass, applies separable horizontal+vertical
// Gaussian blur ping-pong passes when Blur > 0, and advances the bake counter.
func (p *ContactShadowPass) EndDepthPass(target ShadowPassTarget, pass *gpu.RenderPass) error {
	if pass != nil {
		pass.End()
	}
	if p == nil || !p.passActive {
		return nil
	}
	p.passActive = false
	if target == nil || p.closed || !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: contact shadow pass is not valid"}
	}

	// 1. Convert orthographic Depth32Float to height-attenuated shadow alpha in pingRT.
	convOff, convGrew, err := p.allocRingSlot(&p.convertRing, nil, ".convert.ring", contactShadowSmallRingDefaultCap, contactShadowSmallRingUnframedCap, contactShadowSmallRingMaxSlots)
	if err != nil {
		return err
	}
	if convGrew || p.convertBG == nil || !p.convertBG.Valid() {
		if err := p.rebuildConvertBG(); err != nil {
			return err
		}
	}
	putF32(p.smallScratch[0:4], p.cfg.Darkness)
	putF32(p.smallScratch[4:8], 0)
	putF32(p.smallScratch[8:12], 0)
	putF32(p.smallScratch[12:16], 0)
	p.dev.WriteBuffer(p.convertRing.buf, uint64(convOff), p.smallScratch[:contactShadowConvertUniformSize])

	if convPass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: p.label + ".convert",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    p.pingRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0, 0),
		}},
	}); convPass != nil {
		convPass.SetPipeline(p.convertPipe)
		convPass.SetBindGroup(0, p.convertBG, convOff)
		convPass.Draw(3, 0)
		convPass.End()
	}

	// 2. Separable 2-pass Gaussian blur (ping -> pong horizontal, pong -> ping vertical).
	if p.cfg.Blur > 0 {
		invRes := 1.0 / float32(p.targetRes)
		runBlurPair := func(radius float32) error {
			step := invRes * radius * 0.5
			hOff, hGrew, bErr := p.allocRingSlot(&p.blurRing, nil, ".blur.ring", contactShadowSmallRingDefaultCap, contactShadowSmallRingUnframedCap, contactShadowSmallRingMaxSlots)
			if bErr != nil {
				return bErr
			}
			if hGrew || p.blurHBG == nil || !p.blurHBG.Valid() || p.blurVBG == nil || !p.blurVBG.Valid() {
				if err := p.rebuildBlurBGs(); err != nil {
					return err
				}
			}
			putF32(p.smallScratch[0:4], step)
			putF32(p.smallScratch[4:8], 0)
			putF32(p.smallScratch[8:12], 0)
			putF32(p.smallScratch[12:16], 0)
			p.dev.WriteBuffer(p.blurRing.buf, uint64(hOff), p.smallScratch[:contactShadowBlurUniformSize])
			if hPass := target.BeginRenderPass(gpu.RenderPassDesc{
				Label: p.label + ".blur.h",
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    p.pongRT.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGBA(0, 0),
				}},
			}); hPass != nil {
				hPass.SetPipeline(p.blurPipe)
				hPass.SetBindGroup(0, p.blurHBG, hOff)
				hPass.Draw(3, 0)
				hPass.End()
			}

			vOff, vGrew, bErr := p.allocRingSlot(&p.blurRing, nil, ".blur.ring", contactShadowSmallRingDefaultCap, contactShadowSmallRingUnframedCap, contactShadowSmallRingMaxSlots)
			if bErr != nil {
				return bErr
			}
			if vGrew || p.blurVBG == nil || !p.blurVBG.Valid() {
				if err := p.rebuildBlurBGs(); err != nil {
					return err
				}
			}
			putF32(p.smallScratch[0:4], 0)
			putF32(p.smallScratch[4:8], step)
			putF32(p.smallScratch[8:12], 0)
			putF32(p.smallScratch[12:16], 0)
			p.dev.WriteBuffer(p.blurRing.buf, uint64(vOff), p.smallScratch[:contactShadowBlurUniformSize])
			if vPass := target.BeginRenderPass(gpu.RenderPassDesc{
				Label: p.label + ".blur.v",
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    p.pingRT.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGBA(0, 0),
				}},
			}); vPass != nil {
				vPass.SetPipeline(p.blurPipe)
				vPass.SetBindGroup(0, p.blurVBG, vOff)
				vPass.Draw(3, 0)
				vPass.End()
			}
			return nil
		}
		if p.cfg.Blur > 2.5 {
			if err := runBlurPair(p.cfg.Blur * 0.5); err != nil {
				return err
			}
			if err := runBlurPair(p.cfg.Blur); err != nil {
				return err
			}
		} else {
			if err := runBlurPair(p.cfg.Blur); err != nil {
				return err
			}
		}
	}

	p.updateCount++
	if targetFrames := p.cfg.targetBakeFrames(); targetFrames > 0 {
		p.bakedFrames++
		if p.bakedFrames >= targetFrames {
			p.dirty = false
		}
	} else {
		p.dirty = false
	}
	return nil
}

// Record runs [ContactShadowPass.BeginDepthPass], invokes drawCasters if an
// update is needed, and finishes with [ContactShadowPass.EndDepthPass].
// In static/framed bake mode when already clean, drawCasters is not invoked.
func (p *ContactShadowPass) Record(target ShadowPassTarget, drawCasters func(pass *gpu.RenderPass)) error {
	if p == nil || target == nil || p.closed || !p.Valid() {
		return nil
	}
	pass := p.BeginDepthPass(target)
	if pass == nil {
		return nil
	}
	if drawCasters != nil {
		drawCasters(pass)
	}
	return p.EndDepthPass(target, pass)
}

// Draw projects the blurred contact-shadow ground quad into pass using cam
// (when non-nil, binds cam at [CameraGroup]; when nil, assumes [CameraGroup]
// is already bound on pass). It renders alpha-blended with depth writes disabled.
func (p *ContactShadowPass) Draw(pass *gpu.RenderPass, cam *CameraBuffer) error {
	if p == nil || p.closed || !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: contact shadow pass is not valid"}
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidContactShadow)
	}
	if p.cfg.Opacity <= 0 {
		return nil
	}
	quadOff, quadGrew, err := p.allocRingSlot(&p.quadRing, nil, ".quad.ring", contactShadowSmallRingDefaultCap, contactShadowSmallRingUnframedCap, contactShadowSmallRingMaxSlots)
	if err != nil {
		return err
	}
	if quadGrew || p.quadBG == nil || !p.quadBG.Valid() {
		if err := p.rebuildQuadBG(); err != nil {
			return err
		}
	}
	dst := p.smallScratch[:contactShadowQuadUniformSize]
	putF32(dst[0:4], p.cfg.Center.X)
	putF32(dst[4:8], p.cfg.Center.Y)
	putF32(dst[8:12], p.cfg.Center.Z)
	putF32(dst[12:16], p.cfg.DepthBias)
	putF32(dst[16:20], p.cfg.Width*0.5)
	putF32(dst[20:24], p.cfg.Depth*0.5)
	putF32(dst[24:28], 0)
	putF32(dst[28:32], 0)
	putF32(dst[32:36], p.cfg.Color[0])
	putF32(dst[36:40], p.cfg.Color[1])
	putF32(dst[40:44], p.cfg.Color[2])
	putF32(dst[44:48], p.cfg.Opacity)
	var linFlag uint32
	if p.linearOut {
		linFlag = 1
	}
	binary.LittleEndian.PutUint32(dst[48:52], linFlag)
	binary.LittleEndian.PutUint32(dst[52:56], 0)
	binary.LittleEndian.PutUint32(dst[56:60], 0)
	binary.LittleEndian.PutUint32(dst[60:64], 0)
	p.dev.WriteBuffer(p.quadRing.buf, uint64(quadOff), dst)

	if cam != nil && cam.BindGroup() != nil && cam.BindGroup().Valid() {
		pass.SetBindGroup(CameraGroup, cam.BindGroup())
	}
	pass.SetPipeline(p.quadPipe)
	pass.SetBindGroup(1, p.quadBG, quadOff)
	pass.Draw(6, 0)
	return nil
}

// Valid reports whether p and its internal GPU targets and pipelines are open on a live device.
func (p *ContactShadowPass) Valid() bool {
	return p != nil &&
		!p.closed &&
		p.dev != nil && !p.dev.IsLost() &&
		p.depthRT != nil && p.depthRT.Valid() &&
		p.pingRT != nil && p.pingRT.Valid() &&
		p.pongRT != nil && p.pongRT.Valid() &&
		p.depthPipe != nil && p.depthPipe.Valid() &&
		p.convertPipe != nil && p.convertPipe.Valid() &&
		p.blurPipe != nil && p.blurPipe.Valid() &&
		p.quadPipe != nil && p.quadPipe.Valid()
}

// Close releases every GPU resource owned by p. Safe to call on nil or more than once.
func (p *ContactShadowPass) Close() error {
	if p == nil {
		return nil
	}
	p.closed = true
	p.passActive = false
	p.flushRetired()

	var err error
	closeBG := func(bg **gpu.BindGroup, sc **core.Scope) {
		if *bg != nil {
			err = errors.Join(err, (*bg).Close())
			*bg = nil
		}
		disposeScope(*sc)
		*sc = nil
	}
	closeBG(&p.convertBG, &p.convertBGScope)
	closeBG(&p.blurHBG, &p.blurHBGScope)
	closeBG(&p.blurVBG, &p.blurVBGScope)
	closeBG(&p.quadBG, &p.quadBGScope)

	closeRing := func(r *contactUniformRing) {
		untrackGPUResource(r.trackID)
		r.trackID = 0
		if r.bg != nil {
			err = errors.Join(err, r.bg.Close())
			r.bg = nil
		}
		if r.buf != nil {
			err = errors.Join(err, r.buf.Close())
			r.buf = nil
		}
		disposeScope(r.scope)
		r.scope = nil
	}
	closeRing(&p.casterRing)
	closeRing(&p.convertRing)
	closeRing(&p.blurRing)
	closeRing(&p.quadRing)

	untrackGPUResource(p.pongTrackID)
	p.pongTrackID = 0
	untrackGPUResource(p.pingTrackID)
	p.pingTrackID = 0
	if p.pongRT != nil {
		err = errors.Join(err, p.pongRT.Close())
		p.pongRT = nil
	}
	if p.pingRT != nil {
		err = errors.Join(err, p.pingRT.Close())
		p.pingRT = nil
	}
	if p.depthRT != nil {
		err = errors.Join(err, p.depthRT.Close())
		p.depthRT = nil
	}
	disposeScope(p.targetScope)
	p.targetScope = nil

	for i := range p.pipeTrackIDs {
		untrackGPUResource(p.pipeTrackIDs[i])
		p.pipeTrackIDs[i] = 0
	}
	for _, pipe := range []*gpu.Pipeline{p.quadPipe, p.blurPipe, p.convertPipe, p.depthColoredPipe, p.depthPipe} {
		if pipe != nil {
			err = errors.Join(err, pipe.Close())
		}
	}
	p.quadPipe = nil
	p.blurPipe = nil
	p.convertPipe = nil
	p.depthColoredPipe = nil
	p.depthPipe = nil

	if p.linearSamp != nil {
		err = errors.Join(err, p.linearSamp.Close())
		p.linearSamp = nil
	}
	if p.nearestSamp != nil {
		err = errors.Join(err, p.nearestSamp.Close())
		p.nearestSamp = nil
	}
	for _, l := range []*gpu.BindGroupLayout{p.quadLayout, p.blurLayout, p.convertLayout, p.casterLayout} {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
	}
	p.quadLayout = nil
	p.blurLayout = nil
	p.convertLayout = nil
	p.casterLayout = nil

	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

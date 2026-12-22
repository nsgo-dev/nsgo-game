package render3d

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	motionBlurResourceOwner  = "post_motion_blur"
	motionBlurMinSamples     = 3
	motionBlurMaxSamples     = 32
	motionBlurDefaultSamples = 9
	motionBlurDefaultMaxVel  = float32(32.0)
	motionBlurDefaultMinVel  = float32(0.5)
	motionBlurDefaultSoftZ   = float32(0.15)
	motionBlurUniformSize    = 3*64 + 6*16 // 288 bytes
	motionBlurRingDefaultCap = 32
	motionBlurMaxUnframedRet = 32
	motionBlurMaxCachedBGs   = 12
)

// MotionBlurConfig configures [MotionBlurPass] directional velocity gather and
// depth-aware foreground/background bilateral weighting (#4280).
type MotionBlurConfig struct {
	// Intensity scales screen-space velocity (shutter scale) in [0, 4].
	// 0 produces a clean passthrough without blurring. Default: 1.0.
	Intensity float32
	// SampleCount is the number of directional gather taps along per-pixel velocity
	// in [3, 32]. 0 defaults to 9.
	SampleCount int
	// MaxVelocityPixels clamps per-pixel blur length in pixels (> 0). 0 defaults to 32.
	MaxVelocityPixels float32
	// MinVelocityPixels skips blurring for pixels whose velocity magnitude is below
	// this threshold (>= 0). 0 defaults to 0.5 unless DisableMinVelocity is true.
	MinVelocityPixels float32
	// DisableMinVelocity allows MinVelocityPixels == 0 (blurs arbitrarily small velocities).
	DisableMinVelocity bool
	// DepthSoftness controls bilateral depth-comparison softness (> 0) preventing
	// moving background pixels from bleeding onto stationary foreground silhouettes.
	// 0 defaults to 0.15.
	DepthSoftness float32
	// IgnoreCameraMotionBlur ignores [scene3d.Camera.MotionBlur] when [MotionBlurPass.ApplyCamera]
	// is called (default false: when ApplyCamera sees Camera.MotionBlur == false, the pass runs as
	// a clean passthrough).
	IgnoreCameraMotionBlur bool
}

// DefaultMotionBlurConfig returns balanced defaults for depth-aware directional motion blur.
func DefaultMotionBlurConfig() MotionBlurConfig {
	return MotionBlurConfig{
		Intensity:         1.0,
		SampleCount:       motionBlurDefaultSamples,
		MaxVelocityPixels: motionBlurDefaultMaxVel,
		MinVelocityPixels: motionBlurDefaultMinVel,
		DepthSoftness:     motionBlurDefaultSoftZ,
	}
}

// Validate checks every field of c and returns an error wrapping [ErrInvalidPostProcess] on invalid values.
func (c MotionBlurConfig) Validate() error {
	if !finite(c.Intensity) || c.Intensity < 0 || c.Intensity > 4 {
		return fmt.Errorf("%w: motion blur Intensity %v must be finite and in [0, 4]", ErrInvalidPostProcess, c.Intensity)
	}
	if c.SampleCount != 0 && (c.SampleCount < motionBlurMinSamples || c.SampleCount > motionBlurMaxSamples) {
		return fmt.Errorf("%w: motion blur SampleCount %d must be 0 or in [%d, %d]", ErrInvalidPostProcess, c.SampleCount, motionBlurMinSamples, motionBlurMaxSamples)
	}
	if !finite(c.MaxVelocityPixels) || c.MaxVelocityPixels < 0 {
		return fmt.Errorf("%w: motion blur MaxVelocityPixels %v must be finite and >= 0", ErrInvalidPostProcess, c.MaxVelocityPixels)
	}
	if !finite(c.MinVelocityPixels) || c.MinVelocityPixels < 0 {
		return fmt.Errorf("%w: motion blur MinVelocityPixels %v must be finite and >= 0", ErrInvalidPostProcess, c.MinVelocityPixels)
	}
	if !finite(c.DepthSoftness) || c.DepthSoftness < 0 {
		return fmt.Errorf("%w: motion blur DepthSoftness %v must be finite and >= 0", ErrInvalidPostProcess, c.DepthSoftness)
	}
	return nil
}

func (c MotionBlurConfig) normalized() MotionBlurConfig {
	if c.SampleCount == 0 {
		c.SampleCount = motionBlurDefaultSamples
	}
	if c.MaxVelocityPixels == 0 {
		c.MaxVelocityPixels = motionBlurDefaultMaxVel
	}
	if c.MinVelocityPixels == 0 && !c.DisableMinVelocity {
		c.MinVelocityPixels = motionBlurDefaultMinVel
	}
	if c.DepthSoftness == 0 {
		c.DepthSoftness = motionBlurDefaultSoftZ
	}
	return c
}

// MotionBlurPassOptions configures [NewMotionBlurPass].
type MotionBlurPassOptions struct {
	// Label prefixes GPU debug labels and Resources() entries.
	Label string
	// Width and Height specify the target dimensions in physical pixels (both > 0).
	Width  uint32
	Height uint32
	// TargetFormat selects the default output format when drawing to the swapchain (nil dstColor).
	// FormatUndefined defaults to dev.SurfaceFormat() or FormatRGBA8Unorm.
	TargetFormat gpu.TextureFormat
	// ReversedZ enables reversed [1, 0] depth (near -> 1, far -> 0) for bilateral soft-Z
	// foreground protection even when ApplyCamera is not called (e.g. standalone callers
	// supplying an explicit VelocityPass texture).
	ReversedZ bool
	// Retained opts GPU resources into automatic recreation after device loss.
	Retained bool
	// Config configures shutter intensity, sample count, velocity clamp, and depth softness.
	// A zero-valued Config defaults to [DefaultMotionBlurConfig].
	Config MotionBlurConfig
}

const motionBlurWGSL = postFullscreenVertexWGSL + `
struct MotionBlurUniform {
	inv_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	curr_view: mat4x4<f32>,
	metrics: vec4<f32>,   // x=1/w, y=1/h, z=w, w=h
	params0: vec4<f32>,   // x=intensity, y=max_vel_px, z=min_vel_px, w=depth_softness
	params1: vec4<f32>,   // x=sample_count, y=srgb_to_linear, z=active (0/1), w=0
	flags0: vec4<f32>,    // x=has_depth, y=has_velocity, z=vel_encoded_u8, w=has_reproj
	flags1: vec4<f32>,    // x=reversed_z, y=is_ortho, z=has_view, w=0
	uv_bounds: vec4<f32>, // xy=uv_min, zw=uv_max
}

@group(0) @binding(0) var<uniform> u: MotionBlurUniform;
@group(0) @binding(1) var src_color: texture_2d<f32>;
@group(0) @binding(2) var depth_tex: texture_depth_2d;
@group(0) @binding(3) var velocity_tex: texture_2d<f32>;
@group(0) @binding(4) var linear_samp: sampler;
@group(0) @binding(5) var nearest_samp: sampler;

fn mb_scrub(c: vec4<f32>) -> vec4<f32> {
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	let a = select(1.0, c.a, c.a >= -1e20 && c.a < 1e20);
	return vec4<f32>(r, g, b, clamp(a, 0.0, 1.0));
}

fn mb_srgb_to_linear(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

fn mb_finish(c: vec4<f32>, srgb_to_lin: bool) -> vec4<f32> {
	if (srgb_to_lin) {
		return vec4<f32>(
			mb_srgb_to_linear(c.r),
			mb_srgb_to_linear(c.g),
			mb_srgb_to_linear(c.b),
			c.a,
		);
	}
	return c;
}

fn mb_sample_vel_tex(uv: vec2<f32>, encoded_u8: bool) -> vec2<f32> {
	var raw = textureSampleLevel(velocity_tex, nearest_samp, uv, 0.0).xy;
	if (encoded_u8) {
		raw = (raw - vec2<f32>(128.0 / 255.0, 128.0 / 255.0)) * (255.0 / 127.0);
	}
	return vec2<f32>(
		select(0.0, raw.x, raw.x > -10.0 && raw.x < 10.0),
		select(0.0, raw.y, raw.y > -10.0 && raw.y < 10.0),
	);
}

fn mb_cam_vel_from_depth(uv: vec2<f32>, d: f32, is_rev: bool, is_ortho: bool) -> vec2<f32> {
	let is_sky = select(d >= 0.999999, d <= 1e-7, is_rev);
	if (is_sky && is_ortho) {
		return vec2<f32>(0.0, 0.0);
	}
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let world_h = u.inv_view_proj * ndc;
	var reproj_h = world_h;
	if (is_sky && abs(world_h.w) >= 1e-6) {
		let eye_h = u.inv_view_proj * vec4<f32>(0.0, 0.0, 1.0, 0.0);
		if (abs(eye_h.w) > 1e-6) {
			reproj_h = vec4<f32>(world_h.xyz / world_h.w - eye_h.xyz / eye_h.w, 0.0);
		} else {
			return vec2<f32>(0.0, 0.0);
		}
	}
	let prev_clip = u.prev_view_proj * reproj_h;
	if (prev_clip.w <= 1e-5) {
		return vec2<f32>(0.0, 0.0);
	}
	let prev_ndc = prev_clip.xy / prev_clip.w;
	let prev_uv = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
	let v = uv - prev_uv;
	return vec2<f32>(
		select(0.0, v.x, v.x > -10.0 && v.x < 10.0),
		select(0.0, v.y, v.y > -10.0 && v.y < 10.0),
	);
}

fn mb_depth_metric(uv: vec2<f32>, d: f32, is_rev: bool, is_ortho: bool, has_reproj: bool, has_view: bool) -> f32 {
	let is_sky = select(d >= 0.999999, d <= 1e-7, is_rev);
	if (has_reproj && has_view) {
		if (is_sky) {
			return 65000.0;
		}
		let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
		let wh = u.inv_view_proj * ndc;
		var w = wh.w;
		if (abs(w) < 1e-12) {
			w = select(-1e-12, 1e-12, w >= 0.0);
		}
		let vp = (u.curr_view * vec4<f32>(wh.xyz / w, 1.0)).xyz;
		if (is_ortho) {
			return clamp(-vp.z, -65000.0, 65000.0);
		}
		return clamp(-vp.z, 1e-4, 65000.0);
	}
	return select(d, 1.0 - d, is_rev);
}

fn mb_clamp_vel(vel: vec2<f32>, size: vec2<f32>, max_px: f32) -> vec2<f32> {
	let vpx = vel * size;
	let mag = length(vpx);
	if (mag > max_px && mag > 1e-5) {
		return vel * (max_px / mag);
	}
	return vel;
}

fn mb_soft_depth(za: f32, zb: f32, softness: f32) -> f32 {
	return clamp(1.0 - (za - zb) / max(softness, 1e-5), 0.0, 1.0);
}

fn mb_cone(dist: f32, speed: f32, min_vel: f32) -> f32 {
	if (speed < min_vel || speed < 1e-4) {
		return 0.0;
	}
	return clamp(1.0 - dist / speed, 0.0, 1.0);
}

fn mb_cylinder(dist: f32, speed: f32, min_vel: f32) -> f32 {
	if (speed < min_vel || speed < 1e-4) {
		return 0.0;
	}
	let e0 = 0.95 * speed;
	let e1 = max(1.05 * speed, e0 + 1e-4);
	return 1.0 - smoothstep(e0, e1, dist);
}

@fragment
fn fs_motion_blur(in: PostVertexOut) -> @location(0) vec4<f32> {
	let uv_min = u.uv_bounds.xy;
	let uv_max = u.uv_bounds.zw;
	let uv = clamp(in.uv, uv_min, uv_max);
	let inv = u.metrics.xy;
	let size = u.metrics.zw;

	let intensity = u.params0.x;
	let max_vel_px = max(u.params0.y, 1.0);
	let min_vel_px = max(u.params0.z, 0.0);
	let depth_soft = max(u.params0.w, 1e-4);
	let sample_count = clamp(i32(u.params1.x + 0.5), 3, 32);
	let srgb_to_lin = u.params1.y > 0.5;
	let active = u.params1.z > 0.5;

	let has_depth = u.flags0.x > 0.5;
	let has_velocity = u.flags0.y > 0.5;
	let vel_encoded_u8 = u.flags0.z > 0.5;
	let has_reproj = u.flags0.w > 0.5;

	let is_rev = u.flags1.x > 0.5;
	let is_ortho = u.flags1.y > 0.5;
	let has_view = u.flags1.z > 0.5;

	let c0 = mb_scrub(textureSampleLevel(src_color, linear_samp, uv, 0.0));
	if (!active || intensity <= 1e-4 || (!has_velocity && !(has_depth && has_reproj))) {
		return mb_finish(c0, srgb_to_lin);
	}

	var d_c: f32 = 1.0;
	var z_c: f32 = 1.0;
	if (has_depth) {
		d_c = textureSampleLevel(depth_tex, nearest_samp, uv, 0);
		z_c = mb_depth_metric(uv, d_c, is_rev, is_ortho, has_reproj, has_view);
	}

	var vel_c = vec2<f32>(0.0, 0.0);
	if (has_velocity) {
		vel_c = mb_sample_vel_tex(uv, vel_encoded_u8) * intensity;
	} else {
		vel_c = mb_cam_vel_from_depth(uv, d_c, is_rev, is_ortho) * intensity;
	}
	vel_c = mb_clamp_vel(vel_c, size, max_vel_px);
	let speed_c = length(vel_c * size);

	// For stationary pixels, probe a small neighborhood in velocity_tex so moving
	// foreground objects can streak across their silhouette onto stationary backgrounds,
	// while stationary foreground objects remain protected by soft-Z depth weights.
	var v_search = vel_c;
	if (has_velocity && speed_c < max(min_vel_px, 0.5)) {
		let step_px = clamp(max_vel_px * 0.25, 2.0, 8.0);
		let step_uv = step_px * inv;
		var best_v = vel_c;
		var best_m2 = dot(vel_c * size, vel_c * size);
		for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
			for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
				if (dx == 0 && dy == 0) {
					continue;
				}
				let p_uv = clamp(uv + vec2<f32>(f32(dx) * step_uv.x, f32(dy) * step_uv.y), uv_min, uv_max);
				let pv = mb_clamp_vel(mb_sample_vel_tex(p_uv, vel_encoded_u8) * intensity, size, max_vel_px);
				let pm2 = dot(pv * size, pv * size);
				if (pm2 > best_m2) {
					best_m2 = pm2;
					best_v = pv;
				}
			}
		}
		v_search = best_v;
	}

	let search_speed = length(v_search * size);
	if (search_speed < max(min_vel_px, 1e-3)) {
		return mb_finish(c0, srgb_to_lin);
	}

	var soft_z = depth_soft;
	if (has_reproj && has_view) {
		soft_z = depth_soft * max(abs(z_c), 0.25);
	}

	let center_w = select(1.0 / max(speed_c, 1.0), 1.0, speed_c < max(min_vel_px, 0.5));
	var acc = c0 * center_w;
	var wsum = center_w;

	let denom_i = f32(sample_count - 1);
	for (var i: i32 = 0; i < 32; i = i + 1) {
		if (i >= sample_count) {
			break;
		}
		let t = f32(i) / denom_i - 0.5;
		if (abs(t) < 1e-5) {
			continue;
		}
		let tap_uv = clamp(uv + v_search * t, uv_min, uv_max);
		let tap_col = mb_scrub(textureSampleLevel(src_color, linear_samp, tap_uv, 0.0));
		let dist = abs(t) * search_speed;

		var f_w: f32 = 1.0;
		var b_w: f32 = 1.0;
		var d_s: f32 = d_c;
		if (has_depth) {
			d_s = textureSampleLevel(depth_tex, nearest_samp, tap_uv, 0);
			let z_s = mb_depth_metric(tap_uv, d_s, is_rev, is_ortho, has_reproj, has_view);
			f_w = mb_soft_depth(z_s, z_c, soft_z);
			b_w = mb_soft_depth(z_c, z_s, soft_z);
		}

		var vel_s = vel_c;
		if (has_velocity) {
			vel_s = mb_clamp_vel(mb_sample_vel_tex(tap_uv, vel_encoded_u8) * intensity, size, max_vel_px);
		} else if (has_depth && has_reproj) {
			vel_s = mb_clamp_vel(mb_cam_vel_from_depth(tap_uv, d_s, is_rev, is_ortho) * intensity, size, max_vel_px);
		}
		let speed_s = length(vel_s * size);

		let eff_min = max(min_vel_px, 1e-3);
		let w = f_w * mb_cone(dist, speed_s, eff_min) +
			b_w * mb_cone(dist, speed_c, eff_min) +
			mb_cylinder(dist, speed_s, eff_min) * mb_cylinder(dist, speed_c, eff_min);

		acc = acc + tap_col * w;
		wsum = wsum + w;
	}

	let res = acc / max(wsum, 1e-5);
	return mb_finish(vec4<f32>(res.rgb, clamp(res.a, 0.0, 1.0)), srgb_to_lin);
}
`

type motionBlurPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type motionBlurBGKey struct {
	src   *gpu.Texture
	srcEp uint32
	dep   *gpu.Texture
	depEp uint32
	vel   *gpu.Texture
	velEp uint32
	buf   *gpu.Buffer
	bufEp uint32
}

type motionBlurBGEntry struct {
	key   motionBlurBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

type motionBlurRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	bg    *gpu.BindGroup
}

// MotionBlurPass performs depth-aware directional gather motion blur along per-pixel
// screen-space velocity vectors (from an optional [VelocityPass] texture or automatic
// homogeneous depth reprojection from camera matrices) (#4280).
//
// Bilateral soft-Z foreground/background weighting prevents moving background pixels from
// bleeding onto sharp stationary foreground silhouettes while allowing moving foreground
// objects and camera motion to blur cleanly. Implements [PostPass] for [PostComposer]
// (including [MotionBlurPass.ApplyCamera] honoring [scene3d.Camera.MotionBlur]) and
// supports standalone execution via [MotionBlurPass.Apply].
type MotionBlurPass struct {
	cx             *core.Scope
	baseScope      *core.Scope
	dev            *gpu.Device
	label          string
	name           string
	passLabel      string
	bgLabel        string
	fallbackClrLbl string
	width          uint32
	height         uint32
	targetFormat   gpu.TextureFormat
	retained       bool
	enabled        bool
	cfg            MotionBlurConfig

	vb                *gpu.Buffer
	linearSamp        *gpu.Sampler
	nearestSamp       *gpu.Sampler
	fallbackTex       *gpu.Texture
	fallbackRT        *gpu.RenderTarget
	fallbackDep       *gpu.Texture
	fallbackDepInited bool
	fallbackDepEpoch  uint32

	layout *gpu.BindGroupLayout
	mod    *gpu.ShaderModule
	pipes  []motionBlurPipeEntry

	ringScope       *core.Scope
	ringBuf         *gpu.Buffer
	ringTrackID     uint64
	ringAlign       uint64
	ringCap         int
	ringCursor      int
	ringShadow      []byte
	ringShadowValid []bool
	ringShadowEpoch uint32
	frameStarted    bool

	currViewProj   math3d.Mat4
	prevViewProj   math3d.Mat4
	invViewProj    math3d.Mat4
	currView       math3d.Mat4
	reversedZ      bool
	isOrtho        bool
	hasCamera      bool
	hasPrevCam     bool
	hasView        bool
	camApplied     bool
	hasCamMBFlag   bool
	camMBEnabled   bool

	bgCache    []motionBlurBGEntry
	retired    []motionBlurRetired
	baseTrk    trackedResourceSet
	uScratch   [motionBlurUniformSize]byte
	dynOff     [1]uint32
	colorAtt   [1]gpu.ColorAttachment
	fbAtt      [1]gpu.ColorAttachment
	fbDepthAtt gpu.DepthStencilAttachment
	closed     bool
}

// NewMotionBlurPass compiles the motion blur WGSL shader and allocates scope-owned
// GPU resources on dev scoped to cx.
func NewMotionBlurPass(cx *core.Scope, dev *gpu.Device, opts MotionBlurPassOptions) (*MotionBlurPass, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidPostProcess)
	}
	if err := postValidateSize(opts.Width, opts.Height); err != nil {
		return nil, err
	}
	cfg := opts.Config
	if cfg == (MotionBlurConfig{}) {
		cfg = DefaultMotionBlurConfig()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	targetFmt, err := postResolveOutputFormat(dev, opts.TargetFormat)
	if err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(motionBlurWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile motion blur shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.motion_blur"
	}
	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	ringAlign := ((motionBlurUniformSize + minAlign - 1) / minAlign) * minAlign

	baseScope := ownedChildScope(cx)
	p := &MotionBlurPass{
		cx:             cx,
		baseScope:      baseScope,
		dev:            dev,
		label:          label,
		name:           "motion_blur",
		passLabel:      label + ".apply",
		bgLabel:        label + ".bg",
		fallbackClrLbl: label + ".fallback_depth_init",
		width:          opts.Width,
		height:         opts.Height,
		targetFormat:   targetFmt,
		retained:       opts.Retained,
		reversedZ:      opts.ReversedZ,
		enabled:        true,
		cfg:            cfg.normalized(),
		mod:            mod,
		ringAlign:      ringAlign,
		ringCap:        motionBlurRingDefaultCap,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: motionBlurResourceOwner})

		p.linearSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".linear",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterLinear,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.nearestSamp, err = dev.CreateSampler(baseScope, gpu.SamplerDesc{
			Label:        label + ".nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}

		p.fallbackTex, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".fallback_color",
			Dimension: gpu.Dim2D,
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{
			Label:  label + ".fallback_color",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  motionBlurResourceOwner,
		})
		zeroPx := [4]byte{128, 128, 0, 255}
		dev.WriteTextureMip(p.fallbackTex, 0, 0, zeroPx[:], 4)

		p.fallbackRT, err = dev.CreateRenderTarget(baseScope, gpu.RenderTargetDesc{
			Label:       label + ".fallback_depth",
			Width:       1,
			Height:      1,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth32Float,
			Retained:    opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrk.addRenderTarget(baseScope, label+".fallback_depth", motionBlurResourceOwner, 1, 1, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, 1)
		p.fallbackDep = p.fallbackRT.Depth

		p.layout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.pipelineFor(dev, targetFmt); err != nil {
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

func (p *MotionBlurPass) initRing(dev *gpu.Device) error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		err error
	)
	runInScope(sc, func() {
		buf, err = dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
	})
	if err != nil {
		disposeScope(sc)
		return err
	}
	runInScope(p.baseScope, func() {
		p.ringTrackID = trackGPUResource(p.baseScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: motionBlurResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	p.ringShadow = make([]byte, total)
	p.ringShadowValid = make([]bool, p.ringCap)
	p.ringShadowEpoch = buf.Epoch()
	return nil
}

func (p *MotionBlurPass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, int, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: motion blur uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < motionBlurRingDefaultCap {
				newCap = motionBlurRingDefaultCap
			}
			newBytes := uint64(newCap) * p.ringAlign
			nextSc := ownedChildScope(p.baseScope)
			var (
				nextBuf *gpu.Buffer
				err     error
			)
			runInScope(nextSc, func() {
				nextBuf, err = dev.CreateBuffer(nextSc, gpu.BufferDesc{
					Label:    p.label + ".ring",
					Size:     newBytes,
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Retained: p.retained,
				})
			})
			if err != nil {
				disposeScope(nextSc)
				return nil, 0, 0, err
			}
			p.retire(motionBlurRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(motionBlurRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = motionBlurBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			p.ringShadow = make([]byte, newBytes)
			p.ringShadowValid = make([]bool, newCap)
			p.ringShadowEpoch = nextBuf.Epoch()
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: motionBlurResourceOwner,
			})
		}
	}
	if ep := p.ringBuf.Epoch(); ep != p.ringShadowEpoch {
		clear(p.ringShadowValid)
		p.ringShadowEpoch = ep
	}
	slot := p.ringCursor
	off := uint32(uint64(slot) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, slot, nil
}

func (p *MotionBlurPass) writeRingSlot(dev *gpu.Device, buf *gpu.Buffer, off uint32, slot int, data []byte) {
	base := uint64(slot) * p.ringAlign
	end := base + uint64(len(data))
	if slot < len(p.ringShadowValid) && p.ringShadowValid[slot] && bytes.Equal(p.ringShadow[base:end], data) {
		return
	}
	dev.WriteBuffer(buf, uint64(off), data)
	if slot < len(p.ringShadowValid) && end <= uint64(len(p.ringShadow)) {
		copy(p.ringShadow[base:end], data)
		p.ringShadowValid[slot] = true
	}
}

func (p *MotionBlurPass) pipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.targetFormat
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt && p.pipes[i].pipe.Valid() {
			return p.pipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.mod, "fs_motion_blur", p.layout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, motionBlurResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].format == dstFmt {
			untrackGPUResource(p.pipes[i].trackID)
			if p.pipes[i].pipe != nil {
				_ = p.pipes[i].pipe.Close()
			}
			p.pipes[i] = motionBlurPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, motionBlurPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *MotionBlurPass) lookupBG(key motionBlurBGKey) (*gpu.BindGroup, int) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, -1
			}
			return nil, i
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	return nil, staleIdx
}

func (p *MotionBlurPass) storeBG(dev *gpu.Device, key motionBlurBGKey, staleIdx int, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   p.bgLabel,
			Layout:  p.layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = motionBlurBGEntry{key: key, group: bg, scope: sc}
		p.retire(motionBlurRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= motionBlurMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = motionBlurBGEntry{key: key, group: bg, scope: sc}
		p.retire(motionBlurRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, motionBlurBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *MotionBlurPass) retire(r motionBlurRetired) {
	if r.buf == nil && r.bg == nil && r.scope == nil {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > motionBlurMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeMotionBlurRetired(&p.retired[i])
			p.retired[i] = motionBlurRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = motionBlurRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeMotionBlurRetired(r *motionBlurRetired) error {
	var err error
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *MotionBlurPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeMotionBlurRetired(&p.retired[i]))
		p.retired[i] = motionBlurRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

// Name implements [PostPass].
func (p *MotionBlurPass) Name() string {
	if p == nil {
		return "motion_blur"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *MotionBlurPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *MotionBlurPass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *MotionBlurPass) RequiredInputs() PostInputMask {
	return PostInputDepth | PostInputVelocity
}

// OutputColorSpace reports [PostColorSpaceInherit] for [PostComposer].
func (p *MotionBlurPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// BeginFrame resets the dynamic uniform ring cursor and drains deferred GPU retirements.
func (p *MotionBlurPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// ResetHistory clears previous-frame camera tracking (e.g. after a camera cut).
func (p *MotionBlurPass) ResetHistory() {
	if p == nil {
		return
	}
	p.hasCamera = false
	p.hasPrevCam = false
	p.hasView = false
	p.camApplied = false
}

// SetDevice updates the active device pointer after a retained device-loss restoration.
func (p *MotionBlurPass) SetDevice(dev *gpu.Device) {
	if p != nil && dev != nil {
		p.dev = dev
	}
}

// Config returns the current normalized [MotionBlurConfig].
func (p *MotionBlurPass) Config() MotionBlurConfig {
	if p == nil {
		return DefaultMotionBlurConfig()
	}
	return p.cfg
}

// SetConfig validates and updates the motion blur parameters.
func (p *MotionBlurPass) SetConfig(cfg MotionBlurConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// ApplyCamera updates p's unjittered camera matrices for depth-reprojection fallback
// and mirrors [scene3d.Camera.MotionBlur] (causing a clean passthrough when false unless
// [MotionBlurConfig.IgnoreCameraMotionBlur] is set). Implements [PostComposer]'s camera hook.
func (p *MotionBlurPass) ApplyCamera(cam *scene3d.Camera) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if cam == nil {
		return nil
	}
	proj, _ := unjitteredCameraProjection(cam)
	view := cam.ViewMatrix()
	vp := proj.Mul(view)
	invVP, ok := vp.Inverse()
	if !ok {
		return fmt.Errorf("%w: camera view-projection matrix is singular", ErrInvalidPostProcess)
	}
	_, _, ortho, revZ := postClipPlanes(proj)
	if p.hasCamera {
		p.prevViewProj = p.currViewProj
	} else {
		p.prevViewProj = vp
	}
	p.currViewProj = vp
	p.invViewProj = invVP
	p.currView = view
	p.reversedZ = revZ
	p.isOrtho = ortho
	p.hasCamera = true
	p.hasPrevCam = true
	p.hasView = true
	p.camApplied = true
	p.hasCamMBFlag = true
	p.camMBEnabled = cam.MotionBlur
	return nil
}

// SetCameraMatrices explicitly sets unjittered camera matrices for depth-reprojection
// fallback without modifying the [scene3d.Camera.MotionBlur] toggle.
func (p *MotionBlurPass) SetCameraMatrices(currViewProj, prevViewProj, currView math3d.Mat4, reversedZ bool) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if !finiteMat4(currViewProj) || !finiteMat4(prevViewProj) {
		return fmt.Errorf("%w: motion blur camera matrix contains non-finite value", ErrInvalidPostProcess)
	}
	invVP, ok := currViewProj.Inverse()
	if !ok {
		return fmt.Errorf("%w: current view-projection matrix is singular", ErrInvalidPostProcess)
	}
	p.currViewProj = currViewProj
	p.prevViewProj = prevViewProj
	p.invViewProj = invVP
	p.currView = currView
	p.reversedZ = reversedZ
	p.isOrtho = currViewProj[3] == 0 && currViewProj[7] == 0 && currViewProj[11] == 0 && currViewProj[15] != 0
	p.hasCamera = true
	p.hasPrevCam = true
	p.hasView = currView != (math3d.Mat4{})
	p.camApplied = true
	return nil
}

// Width returns the pass width in pixels.
func (p *MotionBlurPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the pass height in pixels.
func (p *MotionBlurPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *MotionBlurPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.ringBuf.Valid() &&
		p.fallbackTex.Valid() && p.fallbackRT.Valid()
}

// Resize updates the pass dimensions to width x height.
func (p *MotionBlurPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if err := postValidateSize(width, height); err != nil {
		return err
	}
	if dev == nil {
		dev = p.dev
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	p.dev = dev
	p.width = width
	p.height = height
	return nil
}

func (p *MotionBlurPass) ensureFallbackDepthInit(rec RenderPassRecorder) {
	if p.fallbackDep == nil {
		return
	}
	ep := p.fallbackDep.Epoch()
	if p.fallbackDepInited && p.fallbackDepEpoch == ep {
		return
	}
	p.fbAtt[0] = gpu.ColorAttachment{
		Texture: p.fallbackRT.Color,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	p.fbDepthAtt = gpu.DepthStencilAttachment{
		Texture:      p.fallbackDep,
		DepthLoadOp:  gpu.LoadClear,
		DepthStoreOp: gpu.StoreStore,
		ClearDepth:   1.0,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.fallbackClrLbl,
		ColorAttachments: p.fbAtt[:],
		DepthStencil:     &p.fbDepthAtt,
	})
	pass.End()
	p.fallbackDepInited = true
	p.fallbackDepEpoch = ep
}

// Apply executes directional depth-aware motion blur reading srcColor, optional depthTex,
// and optional velocityTex, writing the result to dstColor (nil writes to the swapchain).
func (p *MotionBlurPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, velocityTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt := p.targetFormat
	if dstColor != nil {
		if !dstColor.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
		}
		dstFmt = dstColor.Desc().Format
	}
	return p.applyTo(dev, rec, srcColor, depthTex, velocityTex, dstColor, dstFmt)
}

func (p *MotionBlurPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, velocityTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.motion_blur")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: motion blur pass GPU resources are not valid"}
	}
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateColorTex("source color", srcColor, p.width, p.height, false); err != nil {
		return err
	}
	if depthTex != nil {
		if err := gtaoValidateDepthTex(depthTex, p.width, p.height); err != nil {
			return err
		}
	}
	if velocityTex != nil {
		if err := gtaoValidateColorTex("velocity", velocityTex, p.width, p.height, false); err != nil {
			return err
		}
		if velocityTex.Desc().Format.IsSRGB() {
			return fmt.Errorf("%w: velocity texture must not use sRGB format %s", ErrInvalidPostProcess, velocityTex.Desc().Format)
		}
	}
	if dstColor != nil {
		if err := gtaoValidateColorTex("destination", dstColor, p.width, p.height, true); err != nil {
			return err
		}
		if dstColor == srcColor || dstColor == velocityTex {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}

	pipe, err := p.pipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}
	ringBuf, dynOff, slot, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}

	boundDepth := depthTex
	hasDepth := float32(1)
	if boundDepth == nil {
		p.ensureFallbackDepthInit(rec)
		boundDepth = p.fallbackDep
		hasDepth = 0
	}
	boundVel := velocityTex
	hasVel := float32(1)
	velEncodedU8 := float32(0)
	if boundVel == nil {
		boundVel = p.fallbackTex
		hasVel = 0
	} else if !boundVel.Desc().Format.IsFloat() {
		velEncodedU8 = 1
	}

	active := float32(1)
	if p.cfg.Intensity <= 0 || (p.hasCamMBFlag && !p.camMBEnabled && !p.cfg.IgnoreCameraMotionBlur) {
		active = 0
	}

	var srgbToLin, hasReproj, revFlag, orthoFlag, hasView float32
	srcFmt := srcColor.Desc().Format
	if !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB() {
		srgbToLin = 1
	}
	if p.hasCamera && p.hasPrevCam {
		hasReproj = 1
	}
	if p.reversedZ {
		revFlag = 1
	}
	if p.isOrtho {
		orthoFlag = 1
	}
	if p.hasView {
		hasView = 1
	}

	invW := float32(1.0) / float32(p.width)
	invH := float32(1.0) / float32(p.height)
	uvMinX := 0.5 * invW
	uvMinY := 0.5 * invH
	uvMaxX := max(uvMinX, 1.0-uvMinX)
	uvMaxY := max(uvMinY, 1.0-uvMinY)

	postPutMat4(p.uScratch[:], 0, p.invViewProj)
	postPutMat4(p.uScratch[:], 64, p.prevViewProj)
	postPutMat4(p.uScratch[:], 128, p.currView)
	postPutFloat32(p.uScratch[:], 192, invW)
	postPutFloat32(p.uScratch[:], 196, invH)
	postPutFloat32(p.uScratch[:], 200, float32(p.width))
	postPutFloat32(p.uScratch[:], 204, float32(p.height))
	postPutFloat32(p.uScratch[:], 208, p.cfg.Intensity)
	postPutFloat32(p.uScratch[:], 212, p.cfg.MaxVelocityPixels)
	postPutFloat32(p.uScratch[:], 216, p.cfg.MinVelocityPixels)
	postPutFloat32(p.uScratch[:], 220, p.cfg.DepthSoftness)
	postPutFloat32(p.uScratch[:], 224, float32(p.cfg.SampleCount))
	postPutFloat32(p.uScratch[:], 228, srgbToLin)
	postPutFloat32(p.uScratch[:], 232, active)
	postPutFloat32(p.uScratch[:], 236, 0)
	postPutFloat32(p.uScratch[:], 240, hasDepth)
	postPutFloat32(p.uScratch[:], 244, hasVel)
	postPutFloat32(p.uScratch[:], 248, velEncodedU8)
	postPutFloat32(p.uScratch[:], 252, hasReproj)
	postPutFloat32(p.uScratch[:], 256, revFlag)
	postPutFloat32(p.uScratch[:], 260, orthoFlag)
	postPutFloat32(p.uScratch[:], 264, hasView)
	postPutFloat32(p.uScratch[:], 268, 0)
	postPutFloat32(p.uScratch[:], 272, uvMinX)
	postPutFloat32(p.uScratch[:], 276, uvMinY)
	postPutFloat32(p.uScratch[:], 280, uvMaxX)
	postPutFloat32(p.uScratch[:], 284, uvMaxY)
	p.writeRingSlot(dev, ringBuf, dynOff, slot, p.uScratch[:])

	key := motionBlurBGKey{
		src: srcColor, srcEp: srcColor.Epoch(),
		dep: boundDepth, depEp: boundDepth.Epoch(),
		vel: boundVel, velEp: boundVel.Epoch(),
		buf: ringBuf, bufEp: ringBuf.Epoch(),
	}
	bg, staleIdx := p.lookupBG(key)
	if bg == nil {
		bg, err = p.storeBG(dev, key, staleIdx, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: ringBuf, Size: motionBlurUniformSize},
			{Binding: 1, Texture: srcColor},
			{Binding: 2, Texture: boundDepth},
			{Binding: 3, Texture: boundVel},
			{Binding: 4, Sampler: p.linearSamp},
			{Binding: 5, Sampler: p.nearestSamp},
		})
		if err != nil {
			return err
		}
	}

	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dstColor,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            p.passLabel,
		ColorAttachments: p.colorAtt[:],
	})
	pass.SetPipeline(pipe)
	p.dynOff[0] = dynOff
	pass.SetBindGroup(0, bg, p.dynOff[:]...)
	pass.SetVertexBuffer(0, p.vb, 0)
	pass.Draw(3, 0)
	pass.End()
	p.camApplied = false
	return nil
}

// Execute implements [PostPass] so [MotionBlurPass] plugs directly into [PostComposer].
func (p *MotionBlurPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: motion blur pass is not valid", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Width > 0 && ctx.Height > 0 && (ctx.Width != p.width || ctx.Height != p.height) {
		if err := p.Resize(ctx.Device, ctx.Width, ctx.Height); err != nil {
			return err
		}
	}
	if !p.camApplied && ctx.Camera.View != (math3d.Mat4{}) {
		proj := ctx.Camera.UnjitteredProj
		if proj == (math3d.Mat4{}) {
			proj = ctx.Camera.Proj
		}
		if proj != (math3d.Mat4{}) {
			vp := proj.Mul(ctx.Camera.View)
			if invVP, ok := vp.Inverse(); ok {
				if p.hasCamera {
					p.prevViewProj = p.currViewProj
				} else {
					p.prevViewProj = vp
				}
				p.currViewProj = vp
				p.invViewProj = invVP
				p.currView = ctx.Camera.View
				p.reversedZ = ctx.Camera.ReversedZ
				p.isOrtho = ctx.Camera.Ortho
				p.hasCamera = true
				p.hasPrevCam = true
				p.hasView = true
			}
		}
	}
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = p.targetFormat
		}
	}
	return p.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.Velocity, ctx.DstColor, dstFmt)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *MotionBlurPass) Close() error {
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
		p.bgCache[i] = motionBlurBGEntry{}
	}
	p.bgCache = nil
	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
	}
	p.pipes = nil
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	err = errors.Join(err, postCloseAll(
		p.ringBuf,
		p.layout,
		p.fallbackRT, p.fallbackTex,
		p.linearSamp, p.nearestSamp, p.vb,
	))
	p.ringBuf = nil
	p.layout = nil
	p.fallbackRT = nil
	p.fallbackDep = nil
	p.fallbackTex = nil
	p.linearSamp = nil
	p.nearestSamp = nil
	p.vb = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

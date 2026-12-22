package render3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	gtaoResourceOwner       = "post_gtao"
	gtaoMinSlices           = 1
	gtaoMaxSlices           = 8
	gtaoDefaultSlices       = 3
	gtaoMinStepsPerSlice    = 1
	gtaoMaxStepsPerSlice    = 8
	gtaoDefaultSteps        = 4
	gtaoMaxBlurRadius       = 4
	gtaoDefaultBlurRadius   = 2
	gtaoDefaultDepthThresh  = float32(0.2)
	gtaoDefaultNormalThresh = float32(4.0)

	gtaoEvalUniformSize  = 64 + 64 + 16 + 16 + 16 // 176 bytes
	gtaoBlurUniformSize  = 64 + 16 + 16           // 96 bytes
	gtaoCompUniformSize  = 64 + 16 + 16           // 96 bytes
	gtaoMaxUniformSize   = gtaoEvalUniformSize
	gtaoRingDefaultCap   = 32
	gtaoMaxUnframedRet   = 32
	gtaoMaxCachedBGs     = 8
)

// GTAOConfig tunes Ground Truth Ambient Occlusion (Jimenez et al., SIGGRAPH 2016)
// with optional view-space normal input, multi-bounce colored AO approximation,
// and depth/normal-aware joint bilateral half-resolution upsampling (#4284).
type GTAOConfig struct {
	// Radius is the world/view-space horizon search radius (> 0). Default: 0.75.
	Radius float32
	// Intensity scales the occlusion darkening strength in [0, 4]. 0 leaves the scene unchanged. Default: 1.0.
	Intensity float32
	// Power raises visibility (ao^Power) to adjust crevice contrast (> 0). Default: 1.0.
	Power float32
	// Bias offsets the ray origin along the surface normal in view-space units (>= 0) to suppress self-occlusion on sloped surfaces. Default: 0.02.
	Bias float32
	// FalloffStart is the fraction of Radius in [0, 1) where horizon distance attenuation begins. Default: 0.2.
	FalloffStart float32
	// SliceCount is the number of horizon slices per pixel in [1, 8]. 0 defaults to 3.
	SliceCount int
	// StepsPerSlice is the number of horizon march steps per half-slice in [1, 8]. 0 defaults to 4.
	StepsPerSlice int
	// HalfRes evaluates GTAO and bilateral denoise at half width/height and composites via depth/normal-aware joint bilateral upsampling.
	HalfRes bool
	// BlurRadius is the bilateral denoise half-width in texels in [0, 4]. 0 disables spatial denoise.
	BlurRadius int
	// DepthThreshold is the view-space depth tolerance for bilateral denoise and half-res upsampling (> 0; 0 defaults to 0.2).
	DepthThreshold float32
	// NormalThreshold controls normal-angle weight sharpness for normal-aware bilateral denoise and upsampling (>= 0; 0 defaults to 4.0).
	NormalThreshold float32
	// MultiBounce applies Jimenez's multi-bounce colored ambient occlusion approximation using the scene color albedo.
	MultiBounce bool
	// ReversedZ indicates reversed [1, 0] depth (near -> 1, far -> 0). Automatically inferred from ProjMatrix when ProjMatrix is non-zero.
	ReversedZ bool
	// Near and Far are fallback perspective clip planes used when ProjMatrix is zero. Far may be +Inf when ReversedZ is true.
	Near float32
	Far  float32
	// ProjMatrix is the camera's [0, 1] NDC depth projection matrix (e.g. cam.ProjMatrix()).
	ProjMatrix math3d.Mat4
	// InvProjMatrix optionally supplies ProjMatrix.Inverse(); computed from ProjMatrix when zero.
	InvProjMatrix math3d.Mat4
}

// DefaultGTAOConfig returns balanced defaults for normal-aware GTAO.
func DefaultGTAOConfig() GTAOConfig {
	return GTAOConfig{
		Radius:          0.75,
		Intensity:       1.0,
		Power:           1.0,
		Bias:            0.02,
		FalloffStart:    0.2,
		SliceCount:      gtaoDefaultSlices,
		StepsPerSlice:   gtaoDefaultSteps,
		BlurRadius:      gtaoDefaultBlurRadius,
		DepthThreshold:  gtaoDefaultDepthThresh,
		NormalThreshold: gtaoDefaultNormalThresh,
		Near:            0.1,
		Far:             100.0,
	}
}

// GTAOConfigFromCamera initializes a [GTAOConfig] from cam's projection matrix and clip planes.
func GTAOConfigFromCamera(cam *scene3d.Camera) GTAOConfig {
	cfg := DefaultGTAOConfig()
	if cam != nil {
		cfg.ProjMatrix = cam.ProjMatrix()
		nearZ, farZ, ortho, revZ := postClipPlanes(cfg.ProjMatrix)
		cfg.ReversedZ = revZ
		if !ortho {
			cfg.Near, cfg.Far = nearZ, farZ
		}
	}
	return cfg
}

// Validate checks every field of c and returns an error wrapping [ErrInvalidPostProcess] on invalid values.
func (c GTAOConfig) Validate() error {
	if !finite(c.Radius) || c.Radius <= 0 {
		return fmt.Errorf("%w: gtao Radius %v must be finite and > 0", ErrInvalidPostProcess, c.Radius)
	}
	if !finite(c.Intensity) || c.Intensity < 0 || c.Intensity > 4 {
		return fmt.Errorf("%w: gtao Intensity %v must be finite and in [0, 4]", ErrInvalidPostProcess, c.Intensity)
	}
	if !finite(c.Power) || c.Power <= 0 {
		return fmt.Errorf("%w: gtao Power %v must be finite and > 0", ErrInvalidPostProcess, c.Power)
	}
	if !finite(c.Bias) || c.Bias < 0 {
		return fmt.Errorf("%w: gtao Bias %v must be finite and >= 0", ErrInvalidPostProcess, c.Bias)
	}
	if !finite(c.FalloffStart) || c.FalloffStart < 0 || c.FalloffStart >= 1 {
		return fmt.Errorf("%w: gtao FalloffStart %v must be finite and in [0, 1)", ErrInvalidPostProcess, c.FalloffStart)
	}
	if c.SliceCount != 0 && (c.SliceCount < gtaoMinSlices || c.SliceCount > gtaoMaxSlices) {
		return fmt.Errorf("%w: gtao SliceCount %d must be 0 or in [%d, %d]", ErrInvalidPostProcess, c.SliceCount, gtaoMinSlices, gtaoMaxSlices)
	}
	if c.StepsPerSlice != 0 && (c.StepsPerSlice < gtaoMinStepsPerSlice || c.StepsPerSlice > gtaoMaxStepsPerSlice) {
		return fmt.Errorf("%w: gtao StepsPerSlice %d must be 0 or in [%d, %d]", ErrInvalidPostProcess, c.StepsPerSlice, gtaoMinStepsPerSlice, gtaoMaxStepsPerSlice)
	}
	if c.BlurRadius < 0 || c.BlurRadius > gtaoMaxBlurRadius {
		return fmt.Errorf("%w: gtao BlurRadius %d must be in [0, %d]", ErrInvalidPostProcess, c.BlurRadius, gtaoMaxBlurRadius)
	}
	if !finite(c.DepthThreshold) || c.DepthThreshold < 0 {
		return fmt.Errorf("%w: gtao DepthThreshold %v must be finite and >= 0", ErrInvalidPostProcess, c.DepthThreshold)
	}
	if !finite(c.NormalThreshold) || c.NormalThreshold < 0 {
		return fmt.Errorf("%w: gtao NormalThreshold %v must be finite and >= 0", ErrInvalidPostProcess, c.NormalThreshold)
	}
	if c.ProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.ProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: gtao ProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
		if c.InvProjMatrix == (math3d.Mat4{}) {
			if _, ok := c.ProjMatrix.Inverse(); !ok {
				return fmt.Errorf("%w: gtao ProjMatrix is singular", ErrInvalidPostProcess)
			}
		}
	} else {
		if !finite(c.Near) || c.Near <= 0 {
			return fmt.Errorf("%w: gtao requires invertible ProjMatrix or finite Near > 0 (got Near=%v)", ErrInvalidPostProcess, c.Near)
		}
		infRevZ := c.ReversedZ && math.IsInf(float64(c.Far), 1)
		if !infRevZ && (!finite(c.Far) || c.Far <= c.Near) {
			return fmt.Errorf("%w: gtao requires Far > Near (or +Inf with ReversedZ) (got Near=%v, Far=%v)", ErrInvalidPostProcess, c.Near, c.Far)
		}
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		for _, f := range c.InvProjMatrix {
			if !finite(f) {
				return fmt.Errorf("%w: gtao InvProjMatrix contains non-finite value", ErrInvalidPostProcess)
			}
		}
	}
	return nil
}

func (c GTAOConfig) normalized() GTAOConfig {
	if c.SliceCount == 0 {
		c.SliceCount = gtaoDefaultSlices
	}
	if c.StepsPerSlice == 0 {
		c.StepsPerSlice = gtaoDefaultSteps
	}
	if c.DepthThreshold == 0 {
		c.DepthThreshold = gtaoDefaultDepthThresh
	}
	if c.NormalThreshold == 0 {
		c.NormalThreshold = gtaoDefaultNormalThresh
	}
	return c
}

func (c GTAOConfig) resolveMatrices(w, h uint32) (proj, invProj math3d.Mat4, revZ bool) {
	if c.ProjMatrix != (math3d.Mat4{}) {
		proj = c.ProjMatrix
		_, _, _, revZ = postClipPlanes(proj)
	} else {
		aspect := float32(w) / float32(max(h, 1))
		fov := math3d.DegToRad(60)
		if c.ReversedZ {
			revZ = true
			proj = math3d.PerspectiveReversedZO(fov, aspect, c.Near, c.Far)
		} else {
			proj = math3d.Perspective(fov, aspect, c.Near, c.Far)
		}
	}
	if c.InvProjMatrix != (math3d.Mat4{}) {
		invProj = c.InvProjMatrix
	} else if inv, ok := proj.Inverse(); ok {
		invProj = inv
	} else {
		invProj = math3d.Mat4Identity()
	}
	return proj, invProj, revZ
}

// GTAO evaluation shader: horizon-angle cosine-weighted integration (Jimenez 2016)
// with optional view-space normal texture (falling back to edge-preserving depth
// finite differences when absent). Never passes texture_depth_2d as a function param.
const gtaoEvalWGSL = postFullscreenVertexWGSL + `
struct GTAOEvalUniform {
	proj: mat4x4<f32>,
	inv_proj: mat4x4<f32>,
	params0: vec4<f32>, // x=radius, y=bias, z=intensity, w=power
	params1: vec4<f32>, // x=1/aoW, y=1/aoH, z=slice_count, w=steps_per_slice
	params2: vec4<f32>, // x=falloff_start, y=has_normals (0/1), z=reversed_z (0/1), w=ortho (0/1)
}

@group(0) @binding(0) var<uniform> u: GTAOEvalUniform;
@group(0) @binding(1) var depth_tex: texture_depth_2d;
@group(0) @binding(2) var normal_tex: texture_2d<f32>;
@group(0) @binding(3) var depth_samp: sampler;

fn gtao_view_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = select(-1e-6, 1e-6, w >= 0.0);
	}
	return vh.xyz / w;
}

fn gtao_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let len2 = dot(v, v);
	if (len2 > 1e-10) {
		return v / sqrt(len2);
	}
	return fallback;
}

@fragment
fn fs_gtao(in: PostVertexOut) -> @location(0) vec4<f32> {
	let is_rev = u.params2.z > 0.5;
	let dC = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
	if (select(dC >= 0.999999, dC <= 1e-6, is_rev)) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}
	let intensity = u.params0.z;
	if (intensity <= 0.0) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}

	let is_ortho = u.params2.w > 0.5;
	let pC = gtao_view_pos(in.uv, dC);
	let V = select(gtao_safe_norm(-pC, vec3<f32>(0.0, 0.0, 1.0)), vec3<f32>(0.0, 0.0, 1.0), is_ortho);
	let tx = u.params1.x;
	let ty = u.params1.y;

	var N = vec3<f32>(0.0, 0.0, 1.0);
	var have_norm = false;
	if (u.params2.y > 0.5) {
		let ns = textureSampleLevel(normal_tex, depth_samp, in.uv, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (dot(ns, ns) > 1e-4) {
			N = gtao_safe_norm(ns, vec3<f32>(0.0, 0.0, 1.0));
			have_norm = true;
		}
	}
	if (!have_norm) {
		let uvR = vec2<f32>(min(in.uv.x + tx, 1.0), in.uv.y);
		let uvL = vec2<f32>(max(in.uv.x - tx, 0.0), in.uv.y);
		let uvU = vec2<f32>(in.uv.x, max(in.uv.y - ty, 0.0));
		let uvD = vec2<f32>(in.uv.x, min(in.uv.y + ty, 1.0));

		let pR = gtao_view_pos(uvR, textureSampleLevel(depth_tex, depth_samp, uvR, 0));
		let pL = gtao_view_pos(uvL, textureSampleLevel(depth_tex, depth_samp, uvL, 0));
		let pU = gtao_view_pos(uvU, textureSampleLevel(depth_tex, depth_samp, uvU, 0));
		let pD = gtao_view_pos(uvD, textureSampleLevel(depth_tex, depth_samp, uvD, 0));

		var dx = pR - pC;
		if (abs(pC.z - pL.z) < abs(pR.z - pC.z)) {
			dx = pC - pL;
		}
		var dy = pU - pC;
		if (abs(pC.z - pD.z) < abs(pU.z - pC.z)) {
			dy = pC - pD;
		}
		N = gtao_safe_norm(cross(dx, dy), vec3<f32>(0.0, 0.0, 1.0));
	}
	if (dot(N, V) < 0.0) {
		N = -N;
	}

	let radius = u.params0.x;
	let bias = u.params0.y;
	let power = u.params0.w;
	let falloff_start = clamp(u.params2.x, 0.0, 0.99);
	let falloff_inv = 1.0 / max(1.0 - falloff_start, 0.01);

	var uv_rad: vec2<f32>;
	if (is_ortho) {
		uv_rad = vec2<f32>(radius * abs(u.proj[0][0]) * 0.5, radius * abs(u.proj[1][1]) * 0.5);
	} else {
		let inv_z = 1.0 / max(abs(pC.z), 0.001);
		uv_rad = vec2<f32>(radius * abs(u.proj[0][0]) * 0.5 * inv_z, radius * abs(u.proj[1][1]) * 0.5 * inv_z);
	}
	uv_rad = clamp(uv_rad, vec2<f32>(tx * 1.5, ty * 1.5), vec2<f32>(0.25, 0.25));

	// Deterministic 4x4 spatial rotation & step jitter (integer-safe, portable across all backends).
	let ix = i32(floor(in.pos.x));
	let iy = i32(floor(in.pos.y));
	let mx = ((ix % 4) + 4) % 4;
	let my = ((iy % 4) + 4) % 4;
	let noise_rot = f32(((mx + my * 4) * 7) % 16) / 16.0;
	let noise_step = f32((((my - mx) & 3) * 4 + (mx & 3)) % 16) / 16.0;

	let slices = clamp(i32(u.params1.z + 0.5), 1, 8);
	let steps = clamp(i32(u.params1.w + 0.5), 1, 8);
	let pi: f32 = 3.14159265;
	let half_pi: f32 = 1.57079633;
	let pOrigin = pC + N * bias;

	var vis_sum: f32 = 0.0;
	for (var s: i32 = 0; s < 8; s = s + 1) {
		if (s >= slices) {
			break;
		}
		let phi = (f32(s) + noise_rot) * (pi / f32(slices));
		let omega = vec2<f32>(cos(phi), sin(phi));
		let dir_vec = vec3<f32>(omega.x, omega.y, 0.0);
		let ortho_dir = gtao_safe_norm(dir_vec - V * dot(dir_vec, V), vec3<f32>(1.0, 0.0, 0.0));
		let axis = gtao_safe_norm(cross(V, ortho_dir), vec3<f32>(0.0, 1.0, 0.0));

		let proj_n = N - axis * dot(N, axis);
		let proj_n_len = length(proj_n);
		let cos_n = clamp(dot(proj_n, V) / max(proj_n_len, 1e-5), -1.0, 1.0);
		let sign_n = select(-1.0, 1.0, dot(proj_n, ortho_dir) >= 0.0);
		let n_angle = clamp(sign_n * acos(cos_n), -half_pi, half_pi);
		let sin_n = sin(n_angle);

		var max_cos1: f32 = -1.0; // -dir side
		var max_cos2: f32 = -1.0; // +dir side

		for (var st: i32 = 0; st < 8; st = st + 1) {
			if (st >= steps) {
				break;
			}
			let t_lin = (f32(st) + 0.25 + 0.5 * noise_step) / f32(steps);
			let t = max(t_lin * t_lin, 1.0 / f32(steps * steps * 2));
			let step_uv = vec2<f32>(omega.x * uv_rad.x, -omega.y * uv_rad.y) * t;

			// +dir side
			let uv2 = in.uv + step_uv;
			if (uv2.x >= 0.0 && uv2.x <= 1.0 && uv2.y >= 0.0 && uv2.y <= 1.0) {
				let d2 = textureSampleLevel(depth_tex, depth_samp, uv2, 0);
				if (!select(d2 >= 0.999999, d2 <= 1e-6, is_rev)) {
					let p2 = gtao_view_pos(uv2, d2);
					let delta2 = p2 - pOrigin;
					let dist2 = length(delta2);
					if (dist2 > 1e-5 && dist2 < radius) {
						let h_cos = dot(delta2, V) / dist2;
						let falloff = clamp((dist2 / radius - falloff_start) * falloff_inv, 0.0, 1.0);
						let atten_cos = mix(h_cos, -1.0, falloff * falloff);
						max_cos2 = max(max_cos2, atten_cos);
					}
				}
			}

			// -dir side
			let uv1 = in.uv - step_uv;
			if (uv1.x >= 0.0 && uv1.x <= 1.0 && uv1.y >= 0.0 && uv1.y <= 1.0) {
				let d1 = textureSampleLevel(depth_tex, depth_samp, uv1, 0);
				if (!select(d1 >= 0.999999, d1 <= 1e-6, is_rev)) {
					let p1 = gtao_view_pos(uv1, d1);
					let delta1 = p1 - pOrigin;
					let dist1 = length(delta1);
					if (dist1 > 1e-5 && dist1 < radius) {
						let h_cos = dot(delta1, V) / dist1;
						let falloff = clamp((dist1 / radius - falloff_start) * falloff_inv, 0.0, 1.0);
						let atten_cos = mix(h_cos, -1.0, falloff * falloff);
						max_cos1 = max(max_cos1, atten_cos);
					}
				}
			}
		}

		var h1 = -acos(clamp(max_cos1, -1.0, 1.0));
		var h2 = acos(clamp(max_cos2, -1.0, 1.0));
		h1 = clamp(h1, n_angle - half_pi, 0.0);
		h2 = clamp(h2, 0.0, n_angle + half_pi);

		let i_arc1 = 0.25 * (-cos(2.0 * h1 - n_angle) + cos_n + 2.0 * h1 * sin_n);
		let i_arc2 = 0.25 * (-cos(2.0 * h2 - n_angle) + cos_n + 2.0 * h2 * sin_n);
		vis_sum = vis_sum + proj_n_len * max(i_arc1 + i_arc2, 0.0);
	}

	let base_vis = clamp(vis_sum / f32(slices), 0.0, 1.0);
	let occ = clamp((1.0 - base_vis) * intensity, 0.0, 1.0);
	let raw_ao = 1.0 - occ;
	var ao = 1.0;
	if (raw_ao < 0.9999) {
		ao = pow(max(raw_ao, 0.0001), power);
	}
	ao = select(1.0, clamp(ao, 0.0, 1.0), ao >= 0.0 && ao <= 1.0);
	return vec4<f32>(ao, ao, ao, 1.0);
}
`

// Depth + optional normal joint bilateral denoise shader for GTAO.
const gtaoBlurWGSL = postFullscreenVertexWGSL + `
struct GTAOBlurUniform {
	inv_proj: mat4x4<f32>,
	params0: vec4<f32>, // x=1/aoW, y=1/aoH, z=blur_radius, w=depth_threshold
	params1: vec4<f32>, // x=normal_threshold, y=has_normals (0/1), z=reversed_z (0/1), w=0
}

@group(0) @binding(0) var<uniform> u: GTAOBlurUniform;
@group(0) @binding(1) var ao_tex: texture_2d<f32>;
@group(0) @binding(2) var depth_tex: texture_depth_2d;
@group(0) @binding(3) var normal_tex: texture_2d<f32>;
@group(0) @binding(4) var samp: sampler;

fn gtao_blur_view_z(uv: vec2<f32>, d: f32) -> f32 {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = select(-1e-6, 1e-6, w >= 0.0);
	}
	return vh.z / w;
}

fn gtao_blur_norm(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-8) {
		return v / sqrt(l2);
	}
	return vec3<f32>(0.0, 0.0, 1.0);
}

@fragment
fn fs_gtao_blur(in: PostVertexOut) -> @location(0) vec4<f32> {
	let center_ao = textureSampleLevel(ao_tex, samp, in.uv, 0.0).r;
	let r = clamp(i32(u.params0.z + 0.5), 0, 4);
	if (r <= 0) {
		return vec4<f32>(center_ao, center_ao, center_ao, 1.0);
	}
	let is_rev = u.params1.z > 0.5;
	let center_d = textureSampleLevel(depth_tex, samp, in.uv, 0);
	if (select(center_d >= 0.999999, center_d <= 1e-6, is_rev)) {
		return vec4<f32>(1.0, 1.0, 1.0, 1.0);
	}
	let center_z = gtao_blur_view_z(in.uv, center_d);
	let thresh = max(u.params0.w, 0.001);
	let has_normals = u.params1.y > 0.5;
	let norm_pow = max(u.params1.x, 0.0);
	var center_n = vec3<f32>(0.0, 0.0, 1.0);
	if (has_normals) {
		center_n = gtao_blur_norm(textureSampleLevel(normal_tex, samp, in.uv, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
	}
	let inv_r2 = 1.0 / f32(r * r + 1);

	var acc: f32 = 0.0;
	var wsum: f32 = 0.0;
	for (var dy: i32 = -4; dy <= 4; dy = dy + 1) {
		if (dy < -r || dy > r) {
			continue;
		}
		for (var dx: i32 = -4; dx <= 4; dx = dx + 1) {
			if (dx < -r || dx > r) {
				continue;
			}
			let suv = clamp(in.uv + vec2<f32>(f32(dx) * u.params0.x, f32(dy) * u.params0.y), vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			let sd = textureSampleLevel(depth_tex, samp, suv, 0);
			if (select(sd >= 0.999999, sd <= 1e-6, is_rev)) {
				continue;
			}
			let sz = gtao_blur_view_z(suv, sd);
			let dz = abs(center_z - sz) / thresh;
			let depth_w = 1.0 / (1.0 + 4.0 * dz * dz);
			var norm_w: f32 = 1.0;
			if (has_normals && norm_pow > 0.0) {
				let sn = gtao_blur_norm(textureSampleLevel(normal_tex, samp, suv, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
				let nd = dot(center_n, sn);
				norm_w = select(0.0, pow(max(nd, 1e-5), norm_pow), nd > 0.0);
			}
			let dist2 = f32(dx * dx + dy * dy);
			let spatial_w = 1.0 / (1.0 + dist2 * inv_r2);
			let w = depth_w * norm_w * spatial_w;
			let sao = textureSampleLevel(ao_tex, samp, suv, 0.0).r;
			acc = acc + sao * w;
			wsum = wsum + w;
		}
	}
	let out_ao = clamp(acc / max(wsum, 1e-5), 0.0, 1.0);
	return vec4<f32>(out_ao, out_ao, out_ao, 1.0);
}
`

// Joint depth+normal bilateral half-res upsampling & optional multi-bounce colored AO composite.
const gtaoCompositeWGSL = postFullscreenVertexWGSL + `
struct GTAOCompUniform {
	inv_proj: mat4x4<f32>,
	params0: vec4<f32>, // x=aoW, y=aoH, z=depth_threshold, w=half_res (0/1)
	params1: vec4<f32>, // x=normal_threshold, y=has_normals (0/1), z=reversed_z (0/1), w=multi_bounce (0/1) + 2*srgb_to_linear
}

@group(0) @binding(0) var<uniform> u: GTAOCompUniform;
@group(0) @binding(1) var scene_tex: texture_2d<f32>;
@group(0) @binding(2) var ao_tex: texture_2d<f32>;
@group(0) @binding(3) var depth_tex: texture_depth_2d;
@group(0) @binding(4) var normal_tex: texture_2d<f32>;
@group(0) @binding(5) var color_samp: sampler;
@group(0) @binding(6) var depth_samp: sampler;

fn gtao_comp_view_z(uv: vec2<f32>, d: f32) -> f32 {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let vh = u.inv_proj * ndc;
	var w = vh.w;
	if (abs(w) < 1e-6) {
		w = select(-1e-6, 1e-6, w >= 0.0);
	}
	return vh.z / w;
}

fn gtao_comp_norm(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-8) {
		return v / sqrt(l2);
	}
	return vec3<f32>(0.0, 0.0, 1.0);
}

fn gtao_multi_bounce(ao: f32, albedo: vec3<f32>) -> vec3<f32> {
	if (ao >= 0.999) {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	let alb = vec3<f32>(
		select(0.0, clamp(albedo.r, 0.0, 1.0), albedo.r >= 0.0 && albedo.r < 1e20),
		select(0.0, clamp(albedo.g, 0.0, 1.0), albedo.g >= 0.0 && albedo.g < 1e20),
		select(0.0, clamp(albedo.b, 0.0, 1.0), albedo.b >= 0.0 && albedo.b < 1e20),
	);
	let a = 2.0404 * alb - vec3<f32>(0.3324, 0.3324, 0.3324);
	let b = -4.7951 * alb + vec3<f32>(0.6417, 0.6417, 0.6417);
	let c = 2.7552 * alb + vec3<f32>(0.6903, 0.6903, 0.6903);
	let x = vec3<f32>(ao, ao, ao);
	return clamp(max(x, ((x * a + b) * x + c) * x), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn gtao_srgb_to_lin_ch(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	if (c <= 0.04045) {
		return c / 12.92;
	}
	return pow((c + 0.055) / 1.055, 2.4);
}

@fragment
fn fs_gtao_composite(in: PostVertexOut) -> @location(0) vec4<f32> {
	let scene = textureSampleLevel(scene_tex, color_samp, in.uv, 0.0);
	let flags = i32(u.params1.w + 0.5);
	let multi_bounce = (flags & 1) != 0;
	let srgb_to_lin = (flags & 2) != 0;

	var ao: f32 = 1.0;
	if (u.params0.w < 0.5) {
		ao = textureSampleLevel(ao_tex, color_samp, in.uv, 0.0).r;
	} else {
		let is_rev = u.params1.z > 0.5;
		let dC = textureSampleLevel(depth_tex, depth_samp, in.uv, 0);
		if (!select(dC >= 0.999999, dC <= 1e-6, is_rev)) {
			let zC = gtao_comp_view_z(in.uv, dC);
			let has_normals = u.params1.y > 0.5;
			let norm_pow = max(u.params1.x, 0.0);
			var nC = vec3<f32>(0.0, 0.0, 1.0);
			if (has_normals) {
				nC = gtao_comp_norm(textureSampleLevel(normal_tex, depth_samp, in.uv, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
			}

			let ao_size = max(u.params0.xy, vec2<f32>(1.0, 1.0));
			let inv_ao = vec2<f32>(1.0 / ao_size.x, 1.0 / ao_size.y);
			let uv_min = inv_ao * 0.5;
			let uv_max = vec2<f32>(1.0, 1.0) - uv_min;
			let thresh = max(u.params0.z, 0.001);

			let f = in.uv * ao_size - vec2<f32>(0.5, 0.5);
			let base = floor(f);
			let frac = clamp(f - base, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));

			let uv00 = clamp((base + vec2<f32>(0.5, 0.5)) * inv_ao, uv_min, uv_max);
			let uv10 = clamp((base + vec2<f32>(1.5, 0.5)) * inv_ao, uv_min, uv_max);
			let uv01 = clamp((base + vec2<f32>(0.5, 1.5)) * inv_ao, uv_min, uv_max);
			let uv11 = clamp((base + vec2<f32>(1.5, 1.5)) * inv_ao, uv_min, uv_max);

			let bw00 = (1.0 - frac.x) * (1.0 - frac.y);
			let bw10 = frac.x * (1.0 - frac.y);
			let bw01 = (1.0 - frac.x) * frac.y;
			let bw11 = frac.x * frac.y;

			var acc: f32 = 0.0;
			var wsum: f32 = 0.0;
			var best_dz: f32 = 1e20;
			var best_ao: f32 = 1.0;

			// Tap 00
			let d00 = textureSampleLevel(depth_tex, depth_samp, uv00, 0);
			if (!select(d00 >= 0.999999, d00 <= 1e-6, is_rev)) {
				let ao00 = textureSampleLevel(ao_tex, depth_samp, uv00, 0.0).r;
				let dz00 = abs(zC - gtao_comp_view_z(uv00, d00));
				if (dz00 < best_dz) {
					best_dz = dz00;
					best_ao = ao00;
				}
				let ndz = dz00 / thresh;
				if (ndz <= 2.5) {
					var nw: f32 = 1.0;
					if (has_normals && norm_pow > 0.0) {
						let n00 = gtao_comp_norm(textureSampleLevel(normal_tex, depth_samp, uv00, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
						let nd00 = dot(nC, n00);
						nw = select(0.0, pow(max(nd00, 1e-5), norm_pow), nd00 > 0.0);
					}
					let w = bw00 * nw / (1.0 + 16.0 * ndz * ndz);
					acc = acc + ao00 * w;
					wsum = wsum + w;
				}
			}
			// Tap 10
			let d10 = textureSampleLevel(depth_tex, depth_samp, uv10, 0);
			if (!select(d10 >= 0.999999, d10 <= 1e-6, is_rev)) {
				let ao10 = textureSampleLevel(ao_tex, depth_samp, uv10, 0.0).r;
				let dz10 = abs(zC - gtao_comp_view_z(uv10, d10));
				if (dz10 < best_dz) {
					best_dz = dz10;
					best_ao = ao10;
				}
				let ndz = dz10 / thresh;
				if (ndz <= 2.5) {
					var nw: f32 = 1.0;
					if (has_normals && norm_pow > 0.0) {
						let n10 = gtao_comp_norm(textureSampleLevel(normal_tex, depth_samp, uv10, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
						let nd10 = dot(nC, n10);
						nw = select(0.0, pow(max(nd10, 1e-5), norm_pow), nd10 > 0.0);
					}
					let w = bw10 * nw / (1.0 + 16.0 * ndz * ndz);
					acc = acc + ao10 * w;
					wsum = wsum + w;
				}
			}
			// Tap 01
			let d01 = textureSampleLevel(depth_tex, depth_samp, uv01, 0);
			if (!select(d01 >= 0.999999, d01 <= 1e-6, is_rev)) {
				let ao01 = textureSampleLevel(ao_tex, depth_samp, uv01, 0.0).r;
				let dz01 = abs(zC - gtao_comp_view_z(uv01, d01));
				if (dz01 < best_dz) {
					best_dz = dz01;
					best_ao = ao01;
				}
				let ndz = dz01 / thresh;
				if (ndz <= 2.5) {
					var nw: f32 = 1.0;
					if (has_normals && norm_pow > 0.0) {
						let n01 = gtao_comp_norm(textureSampleLevel(normal_tex, depth_samp, uv01, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
						let nd01 = dot(nC, n01);
						nw = select(0.0, pow(max(nd01, 1e-5), norm_pow), nd01 > 0.0);
					}
					let w = bw01 * nw / (1.0 + 16.0 * ndz * ndz);
					acc = acc + ao01 * w;
					wsum = wsum + w;
				}
			}
			// Tap 11
			let d11 = textureSampleLevel(depth_tex, depth_samp, uv11, 0);
			if (!select(d11 >= 0.999999, d11 <= 1e-6, is_rev)) {
				let ao11 = textureSampleLevel(ao_tex, depth_samp, uv11, 0.0).r;
				let dz11 = abs(zC - gtao_comp_view_z(uv11, d11));
				if (dz11 < best_dz) {
					best_dz = dz11;
					best_ao = ao11;
				}
				let ndz = dz11 / thresh;
				if (ndz <= 2.5) {
					var nw: f32 = 1.0;
					if (has_normals && norm_pow > 0.0) {
						let n11 = gtao_comp_norm(textureSampleLevel(normal_tex, depth_samp, uv11, 0.0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0));
						let nd11 = dot(nC, n11);
						nw = select(0.0, pow(max(nd11, 1e-5), norm_pow), nd11 > 0.0);
					}
					let w = bw11 * nw / (1.0 + 16.0 * ndz * ndz);
					acc = acc + ao11 * w;
					wsum = wsum + w;
				}
			}

			if (wsum > 1e-4) {
				ao = acc / wsum;
			} else {
				ao = best_ao;
			}
		}
	}

	var ao_rgb = vec3<f32>(ao, ao, ao);
	if (multi_bounce) {
		ao_rgb = gtao_multi_bounce(ao, scene.rgb);
	}
	var out_rgb = scene.rgb * ao_rgb;
	if (srgb_to_lin) {
		out_rgb = vec3<f32>(
			gtao_srgb_to_lin_ch(out_rgb.r),
			gtao_srgb_to_lin_ch(out_rgb.g),
			gtao_srgb_to_lin_ch(out_rgb.b),
		);
	}
	return vec4<f32>(out_rgb, scene.a);
}
`

// GTAOPassOptions configures [NewGTAOPass].
type GTAOPassOptions struct {
	Label        string
	Width        uint32
	Height       uint32
	ColorFormat  gpu.TextureFormat // intermediate color format (default RGBA16Float)
	OutputFormat gpu.TextureFormat // destination format (default dev.SurfaceFormat() or RGBA8Unorm)
	Retained     bool
	Config       GTAOConfig
}

type gtaoRetired struct {
	scope *core.Scope
	buf   *gpu.Buffer
	rt    *gpu.RenderTarget
	bg    *gpu.BindGroup
	ids   []uint64
}

type gtaoPipeEntry struct {
	format  gpu.TextureFormat
	pipe    *gpu.Pipeline
	trackID uint64
}

type gtaoBGKey struct {
	tex0  *gpu.Texture
	ep0   uint32
	tex1  *gpu.Texture
	ep1   uint32
	tex2  *gpu.Texture
	ep2   uint32
	tex3  *gpu.Texture
	ep3   uint32
	buf   *gpu.Buffer
	bufEp uint32
	kind  uint8
}

type gtaoBGEntry struct {
	key   gtaoBGKey
	group *gpu.BindGroup
	scope *core.Scope
}

// GTAOPass computes normal-aware Ground Truth Ambient Occlusion (horizon-angle
// cosine-weighted integration), optional multi-bounce colored AO, and depth/normal-aware
// bilateral denoise & half-resolution upsampling. It can be run standalone via
// [GTAOPass.ComputeAO] / [GTAOPass.Apply] or directly inside [PostComposer] as a [PostPass].
type GTAOPass struct {
	cx           *core.Scope
	baseScope    *core.Scope
	dev          *gpu.Device
	label        string
	name         string
	width        uint32
	height       uint32
	aoW          uint32
	aoH          uint32
	colorFormat  gpu.TextureFormat
	outputFormat gpu.TextureFormat
	retained     bool
	enabled      bool
	cfg          GTAOConfig

	vb            *gpu.Buffer
	nearestSamp   *gpu.Sampler
	linearSamp    *gpu.Sampler
	fallbackNorm  *gpu.Texture // 1x1 neutral view-space normal (+Z = 0.5, 0.5, 1.0)
	evalLayout    *gpu.BindGroupLayout
	blurLayout    *gpu.BindGroupLayout
	compLayout    *gpu.BindGroupLayout
	evalPipe      *gpu.Pipeline
	blurPipe      *gpu.Pipeline
	compMod       *gpu.ShaderModule
	compPipes     []gtaoPipeEntry

	ringScope   *core.Scope
	ringBuf     *gpu.Buffer
	ringTrackID uint64
	ringAlign   uint64
	ringCap      int
	ringCursor   int
	frameStarted bool

	targetScope *core.Scope
	aoRawRT     *gpu.RenderTarget
	aoBlurRT    *gpu.RenderTarget
	targetTrack trackedResourceSet
	lastAO      *gpu.Texture

	bgCache  []gtaoBGEntry
	retired  []gtaoRetired
	baseTrk  trackedResourceSet
	colorAtt [1]gpu.ColorAttachment
	closed   bool
}

// NewGTAOPass creates a scope-owned [GTAOPass] on dev.
func NewGTAOPass(cx *core.Scope, dev *gpu.Device, opts GTAOPassOptions) (*GTAOPass, error) {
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
	if cfg == (GTAOConfig{}) {
		cfg = DefaultGTAOConfig()
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	colorFmt, err := postResolveColorFormat(opts.ColorFormat)
	if err != nil {
		return nil, err
	}
	outFmt, err := postResolveOutputFormat(dev, opts.OutputFormat)
	if err != nil {
		return nil, err
	}

	evalMod, err := compileCachedWGSL(gtaoEvalWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile GTAO eval shader: %w", err)
	}
	blurMod, err := compileCachedWGSL(gtaoBlurWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile GTAO blur shader: %w", err)
	}
	compMod, err := compileCachedWGSL(gtaoCompositeWGSL)
	if err != nil {
		return nil, fmt.Errorf("render3d: compile GTAO composite shader: %w", err)
	}

	label := opts.Label
	if label == "" {
		label = "render3d.gtao"
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	align = ((gtaoMaxUniformSize + align - 1) / align) * align

	baseScope := ownedChildScope(cx)
	p := &GTAOPass{
		cx:           cx,
		baseScope:    baseScope,
		dev:          dev,
		label:        label,
		name:         "gtao",
		width:        opts.Width,
		height:       opts.Height,
		colorFormat:  colorFmt,
		outputFormat: outFmt,
		retained:     opts.Retained,
		enabled:      true,
		cfg:          cfg.normalized(),
		compMod:      compMod,
		ringAlign:    align,
		ringCap:      gtaoRingDefaultCap,
	}

	runInScope(baseScope, func() {
		p.vb, err = createPostFullscreenVB(baseScope, dev, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.add(baseScope, GPUResource{Label: label + ".vb", Kind: GPUResourceBuffer, Bytes: p.vb.Size(), Owner: gtaoResourceOwner})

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
		p.fallbackNorm, err = dev.CreateTexture(baseScope, gpu.TextureDesc{
			Label:     label + ".fallback_norm",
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
			Label:  label + ".fallback_norm",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  gtaoResourceOwner,
		})
		neutralN := [4]byte{128, 128, 255, 255}
		dev.WriteTextureMip(p.fallbackNorm, 0, 0, neutralN[:], 4)

		p.evalLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".eval.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.blurLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".blur.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.compLayout, err = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".comp.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.evalPipe, err = createPostPipelineRetained(baseScope, dev, label+".eval.pipe", evalMod, "fs_gtao", p.evalLayout, gpu.FormatRGBA8Unorm, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".eval.pipe", gtaoResourceOwner)
		p.blurPipe, err = createPostPipelineRetained(baseScope, dev, label+".blur.pipe", blurMod, "fs_gtao_blur", p.blurLayout, gpu.FormatRGBA8Unorm, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrk.addPipeline(baseScope, label+".blur.pipe", gtaoResourceOwner)
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	if err := p.initRing(dev); err != nil {
		_ = p.Close()
		return nil, err
	}
	if _, err := p.compPipelineFor(dev, colorFmt); err != nil {
		_ = p.Close()
		return nil, err
	}
	if outFmt != colorFmt {
		if _, err := p.compPipelineFor(dev, outFmt); err != nil {
			_ = p.Close()
			return nil, err
		}
	}
	if err := p.allocTargets(dev, opts.Width, opts.Height, false); err != nil {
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

func (p *GTAOPass) initRing(dev *gpu.Device) error {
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
			Owner: gtaoResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringCursor = 0
	return nil
}

func (p *GTAOPass) allocRingSlot(dev *gpu.Device) (*gpu.Buffer, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: GTAO uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= 256 {
			p.ringCursor = 0
		} else {
			newCap := p.ringCap * 2
			if newCap < gtaoRingDefaultCap {
				newCap = gtaoRingDefaultCap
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
				return nil, 0, err
			}
			p.retire(gtaoRetired{buf: p.ringBuf, scope: p.ringScope})
			for i := range p.bgCache {
				p.retire(gtaoRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
				p.bgCache[i] = gtaoBGEntry{}
			}
			p.bgCache = p.bgCache[:0]
			p.ringScope = nextSc
			p.ringBuf = nextBuf
			p.ringCap = newCap
			p.ringCursor = 0
			updateGPUResource(p.ringTrackID, GPUResource{
				Label: p.label + ".ring",
				Kind:  GPUResourceBuffer,
				Bytes: newBytes,
				Owner: gtaoResourceOwner,
			})
		}
	}
	off := uint32(uint64(p.ringCursor) * p.ringAlign)
	p.ringCursor++
	return p.ringBuf, off, nil
}

func (p *GTAOPass) aoDimsFor(w, h uint32) (uint32, uint32) {
	if p.cfg.HalfRes {
		return max(uint32(1), w/2), max(uint32(1), h/2)
	}
	return w, h
}

func (p *GTAOPass) allocTargets(dev *gpu.Device, w, h uint32, deferOld bool) error {
	aoW, aoH := p.aoDimsFor(w, h)
	nextScope := ownedChildScope(p.baseScope)
	var (
		rawRT, blurRT *gpu.RenderTarget
		nextTrack     trackedResourceSet
		err           error
	)
	runInScope(nextScope, func() {
		rawRT, err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       p.label + ".raw",
			Width:       aoW,
			Height:      aoH,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		nextTrack.addRenderTarget(nextScope, p.label+".raw", gtaoResourceOwner, aoW, aoH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
		blurRT, err = dev.CreateRenderTarget(nextScope, gpu.RenderTargetDesc{
			Label:       p.label + ".blur",
			Width:       aoW,
			Height:      aoH,
			ColorFormat: gpu.FormatRGBA8Unorm,
			Retained:    p.retained,
		})
		if err != nil {
			return
		}
		nextTrack.addRenderTarget(nextScope, p.label+".blur", gtaoResourceOwner, aoW, aoH, gpu.FormatRGBA8Unorm, gpu.FormatUndefined, 1)
	})
	if err != nil {
		nextTrack.release()
		_ = postCloseAll(blurRT, rawRT)
		disposeScope(nextScope)
		return err
	}

	if p.aoRawRT != nil || p.aoBlurRT != nil {
		if deferOld {
			if p.aoRawRT != nil {
				p.retire(gtaoRetired{rt: p.aoRawRT})
			}
			if p.aoBlurRT != nil {
				p.retire(gtaoRetired{rt: p.aoBlurRT})
			}
			if p.targetScope != nil {
				p.retire(gtaoRetired{scope: p.targetScope})
			}
			p.targetTrack.release()
		} else {
			p.targetTrack.release()
			_ = postCloseAll(p.aoBlurRT, p.aoRawRT)
			disposeScope(p.targetScope)
		}
		for i := range p.bgCache {
			p.retire(gtaoRetired{bg: p.bgCache[i].group, scope: p.bgCache[i].scope})
			p.bgCache[i] = gtaoBGEntry{}
		}
		p.bgCache = p.bgCache[:0]
	}

	p.targetScope = nextScope
	p.aoRawRT = rawRT
	p.aoBlurRT = blurRT
	p.targetTrack = nextTrack
	p.width = w
	p.height = h
	p.aoW = aoW
	p.aoH = aoH
	p.lastAO = rawRT.Color
	return nil
}

func (p *GTAOPass) compPipelineFor(dev *gpu.Device, dstFmt gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dstFmt == gpu.FormatUndefined {
		dstFmt = p.outputFormat
	}
	for i := range p.compPipes {
		if p.compPipes[i].format == dstFmt && p.compPipes[i].pipe.Valid() {
			return p.compPipes[i].pipe, nil
		}
	}
	pipeLabel := p.label + ".comp.pipe." + dstFmt.String()
	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = createPostPipelineRetained(p.baseScope, dev, pipeLabel, p.compMod, "fs_gtao_composite", p.compLayout, dstFmt, p.retained)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, gtaoResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.compPipes {
		if p.compPipes[i].format == dstFmt {
			untrackGPUResource(p.compPipes[i].trackID)
			if p.compPipes[i].pipe != nil {
				_ = p.compPipes[i].pipe.Close()
			}
			p.compPipes[i] = gtaoPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.compPipes = append(p.compPipes, gtaoPipeEntry{format: dstFmt, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *GTAOPass) cachedBG(dev *gpu.Device, key gtaoBGKey, label string, layout *gpu.BindGroupLayout, entries []gpu.BindGroupEntry) (*gpu.BindGroup, error) {
	staleIdx := -1
	for i := range p.bgCache {
		if p.bgCache[i].key == key {
			if p.bgCache[i].group.Valid() {
				return p.bgCache[i].group, nil
			}
			staleIdx = i
			break
		}
		if staleIdx < 0 && !p.bgCache[i].group.Valid() {
			staleIdx = i
		}
	}
	sc := ownedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		bg, err = dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:   label,
			Layout:  layout,
			Entries: entries,
		})
	})
	if err != nil {
		disposeScope(sc)
		return nil, err
	}
	if staleIdx >= 0 {
		replaced := p.bgCache[staleIdx]
		p.bgCache[staleIdx] = gtaoBGEntry{key: key, group: bg, scope: sc}
		p.retire(gtaoRetired{bg: replaced.group, scope: replaced.scope})
		return bg, nil
	}
	if len(p.bgCache) >= gtaoMaxCachedBGs {
		evicted := p.bgCache[0]
		copy(p.bgCache, p.bgCache[1:])
		p.bgCache[len(p.bgCache)-1] = gtaoBGEntry{key: key, group: bg, scope: sc}
		p.retire(gtaoRetired{bg: evicted.group, scope: evicted.scope})
		return bg, nil
	}
	p.bgCache = append(p.bgCache, gtaoBGEntry{key: key, group: bg, scope: sc})
	return bg, nil
}

func (p *GTAOPass) retire(r gtaoRetired) {
	if r.buf == nil && r.rt == nil && r.bg == nil && r.scope == nil && len(r.ids) == 0 {
		return
	}
	p.retired = append(p.retired, r)
	if !p.frameStarted && len(p.retired) > gtaoMaxUnframedRet {
		drain := len(p.retired) / 2
		for i := range drain {
			_ = closeGTAORetired(&p.retired[i])
			p.retired[i] = gtaoRetired{}
		}
		rem := copy(p.retired, p.retired[drain:])
		for i := rem; i < len(p.retired); i++ {
			p.retired[i] = gtaoRetired{}
		}
		p.retired = p.retired[:rem]
	}
}

func closeGTAORetired(r *gtaoRetired) error {
	var err error
	for _, id := range r.ids {
		untrackGPUResource(id)
	}
	if r.bg != nil {
		err = errors.Join(err, r.bg.Close())
	}
	if r.rt != nil {
		err = errors.Join(err, r.rt.Close())
	}
	if r.buf != nil {
		err = errors.Join(err, r.buf.Close())
	}
	disposeScope(r.scope)
	return err
}

func (p *GTAOPass) drainRetired() error {
	var err error
	for i := range p.retired {
		err = errors.Join(err, closeGTAORetired(&p.retired[i]))
		p.retired[i] = gtaoRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

func gtaoValidateColorTex(name string, tex *gpu.Texture, w, h uint32, needRender bool) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidPostProcess, name)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D && d.Dimension != 0 {
		return fmt.Errorf("%w: %s texture must be 2D", ErrInvalidPostProcess, name)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture must be single-sampled (got %d)", ErrInvalidPostProcess, name, d.SampleCount)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s texture must be a color format (got %s)", ErrInvalidPostProcess, name, d.Format)
	}
	if needRender {
		if d.Usage&gpu.TextureRenderAttachment == 0 {
			return fmt.Errorf("%w: %s texture missing TextureRenderAttachment usage", ErrInvalidPostProcess, name)
		}
	} else {
		if d.Usage&gpu.TextureSampled == 0 {
			return fmt.Errorf("%w: %s texture missing TextureSampled usage", ErrInvalidPostProcess, name)
		}
	}
	if d.Width != w || d.Height != h {
		return fmt.Errorf("%w: %s texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, name, d.Width, d.Height, w, h)
	}
	return nil
}

func gtaoValidateDepthTex(tex *gpu.Texture, w, h uint32) error {
	if tex == nil || !tex.Valid() {
		return fmt.Errorf("%w: invalid depth texture", ErrInvalidPostProcess)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D && d.Dimension != 0 {
		return fmt.Errorf("%w: depth texture must be 2D", ErrInvalidPostProcess)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: depth texture must be single-sampled (got %d)", ErrInvalidPostProcess, d.SampleCount)
	}
	if !d.Format.IsDepth() {
		return fmt.Errorf("%w: depth texture format %s has no depth aspect", ErrInvalidPostProcess, d.Format)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: depth texture missing TextureSampled usage", ErrInvalidPostProcess)
	}
	if d.Width != w || d.Height != h {
		return fmt.Errorf("%w: depth texture is %dx%d, pass is %dx%d", ErrInvalidPostProcess, d.Width, d.Height, w, h)
	}
	return nil
}

// Name implements [PostPass].
func (p *GTAOPass) Name() string {
	if p == nil {
		return "gtao"
	}
	return p.name
}

// Enabled implements [PostPass].
func (p *GTAOPass) Enabled() bool {
	return p != nil && !p.closed && p.enabled
}

// SetEnabled implements [PostPass].
func (p *GTAOPass) SetEnabled(enabled bool) {
	if p != nil {
		p.enabled = enabled
	}
}

// RequiredInputs implements [PostPass].
func (p *GTAOPass) RequiredInputs() PostInputMask {
	return PostInputDepth | PostInputNormals
}

// OutputColorSpace reports [PostColorSpaceInherit] for [PostComposer].
func (p *GTAOPass) OutputColorSpace() PostColorSpace {
	return PostColorSpaceInherit
}

// ApplyCamera updates the GTAO projection matrices and clip planes from cam.
func (p *GTAOPass) ApplyCamera(cam *scene3d.Camera) error {
	if p == nil || p.closed || cam == nil {
		return nil
	}
	cfg := p.cfg
	cfg.ProjMatrix = cam.ProjMatrix()
	cfg.InvProjMatrix = math3d.Mat4{}
	nearZ, farZ, ortho, revZ := postClipPlanes(cfg.ProjMatrix)
	cfg.ReversedZ = revZ
	if !ortho {
		cfg.Near, cfg.Far = nearZ, farZ
	}
	return p.SetConfig(cfg)
}

// BeginFrame resets the dynamic uniform ring cursor and drains deferred GPU retirements.
func (p *GTAOPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.frameStarted = true
	p.ringCursor = 0
	_ = p.drainRetired()
}

// Config returns the current normalized [GTAOConfig].
func (p *GTAOPass) Config() GTAOConfig {
	if p == nil {
		return GTAOConfig{}
	}
	return p.cfg
}

// SetConfig validates and updates the GTAO parameters.
func (p *GTAOPass) SetConfig(cfg GTAOConfig) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	p.cfg = cfg.normalized()
	return nil
}

// Width returns the configured viewport width in pixels.
func (p *GTAOPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the configured viewport height in pixels.
func (p *GTAOPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// AOTexture returns the most recently computed ambient occlusion texture (denoised when BlurRadius > 0, raw otherwise).
func (p *GTAOPass) AOTexture() *gpu.Texture {
	if p == nil || p.closed {
		return nil
	}
	return p.lastAO
}

// Valid reports whether the pass is open and its GPU resources are live.
func (p *GTAOPass) Valid() bool {
	return p != nil && !p.closed &&
		p.vb.Valid() && p.ringBuf.Valid() &&
		p.aoRawRT.Valid() && p.aoBlurRT.Valid() &&
		p.evalPipe.Valid() && p.blurPipe.Valid()
}

// Resize transactionally reallocates offscreen AO targets for width x height.
func (p *GTAOPass) Resize(dev *gpu.Device, width, height uint32) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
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
	wantW, wantH := p.aoDimsFor(width, height)
	if p.width == width && p.height == height && p.aoW == wantW && p.aoH == wantH && p.aoRawRT.Valid() && p.aoBlurRT.Valid() {
		return nil
	}
	p.dev = dev
	return p.allocTargets(dev, width, height, true)
}

func (p *GTAOPass) drawDyn(rec RenderPassRecorder, label string, dst *gpu.Texture, pipe *gpu.Pipeline, bg *gpu.BindGroup, off uint32) {
	p.colorAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	pass := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            label,
		ColorAttachments: p.colorAtt[:],
	})
	pass.SetPipeline(pipe)
	var offs [1]uint32
	offs[0] = off
	pass.SetBindGroup(0, bg, offs[:]...)
	pass.SetVertexBuffer(0, p.vb, 0)
	pass.Draw(3, 0)
	pass.End()
}

// ComputeAO evaluates the horizon-angle GTAO pass (and optional joint bilateral
// denoise) from depthTex and optional view-space normalTex (nil reconstructs
// view-space normals from depth finite differences) and returns the AO texture.
func (p *GTAOPass) ComputeAO(dev *gpu.Device, rec RenderPassRecorder, depthTex, normalTex *gpu.Texture) (*gpu.Texture, error) {
	if p == nil || p.closed {
		return nil, fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if !p.Valid() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: gtao pass GPU resources are not valid"}
	}
	if rec == nil {
		return nil, fmt.Errorf("%w: nil render pass recorder", ErrInvalidPostProcess)
	}
	if err := gtaoValidateDepthTex(depthTex, p.width, p.height); err != nil {
		return nil, err
	}
	if normalTex != nil {
		if err := gtaoValidateColorTex("normal", normalTex, p.width, p.height, false); err != nil {
			return nil, err
		}
	}

	wantW, wantH := p.aoDimsFor(p.width, p.height)
	if p.aoW != wantW || p.aoH != wantH || !p.aoRawRT.Valid() || !p.aoBlurRT.Valid() {
		if err := p.allocTargets(dev, p.width, p.height, true); err != nil {
			return nil, err
		}
	}

	proj, invProj, revZ := p.cfg.resolveMatrices(p.width, p.height)
	_, _, ortho, _ := postClipPlanes(proj)
	var hasNormFlag, revZFlag, orthoFlag float32
	boundNorm := p.fallbackNorm
	if normalTex != nil {
		hasNormFlag = 1
		boundNorm = normalTex
	}
	if revZ {
		revZFlag = 1
	}
	if ortho {
		orthoFlag = 1
	}

	evalBuf, evalOff, err := p.allocRingSlot(dev)
	if err != nil {
		return nil, err
	}
	var eData [gtaoEvalUniformSize]byte
	postPutMat4(eData[:], 0, proj)
	postPutMat4(eData[:], 64, invProj)
	postPutFloat32(eData[:], 128, p.cfg.Radius)
	postPutFloat32(eData[:], 132, p.cfg.Bias)
	postPutFloat32(eData[:], 136, p.cfg.Intensity)
	postPutFloat32(eData[:], 140, p.cfg.Power)
	postPutFloat32(eData[:], 144, 1.0/float32(p.aoW))
	postPutFloat32(eData[:], 148, 1.0/float32(p.aoH))
	postPutFloat32(eData[:], 152, float32(p.cfg.SliceCount))
	postPutFloat32(eData[:], 156, float32(p.cfg.StepsPerSlice))
	postPutFloat32(eData[:], 160, p.cfg.FalloffStart)
	postPutFloat32(eData[:], 164, hasNormFlag)
	postPutFloat32(eData[:], 168, revZFlag)
	postPutFloat32(eData[:], 172, orthoFlag)
	dev.WriteBuffer(evalBuf, uint64(evalOff), eData[:])

	evalKey := gtaoBGKey{
		tex0: depthTex, ep0: depthTex.Epoch(),
		tex1: boundNorm, ep1: boundNorm.Epoch(),
		buf: evalBuf, bufEp: evalBuf.Epoch(), kind: 1,
	}
	evalBG, err := p.cachedBG(dev, evalKey, p.label+".eval.bg", p.evalLayout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: evalBuf, Size: gtaoEvalUniformSize},
		{Binding: 1, Texture: depthTex},
		{Binding: 2, Texture: boundNorm},
		{Binding: 3, Sampler: p.nearestSamp},
	})
	if err != nil {
		return nil, err
	}
	p.drawDyn(rec, p.label+".eval", p.aoRawRT.Color, p.evalPipe, evalBG, evalOff)
	aoTex := p.aoRawRT.Color

	if p.cfg.BlurRadius > 0 && p.cfg.Intensity > 0 {
		blurBuf, blurOff, err := p.allocRingSlot(dev)
		if err != nil {
			return nil, err
		}
		var bData [gtaoBlurUniformSize]byte
		postPutMat4(bData[:], 0, invProj)
		postPutFloat32(bData[:], 64, 1.0/float32(p.aoW))
		postPutFloat32(bData[:], 68, 1.0/float32(p.aoH))
		postPutFloat32(bData[:], 72, float32(p.cfg.BlurRadius))
		postPutFloat32(bData[:], 76, p.cfg.DepthThreshold)
		postPutFloat32(bData[:], 80, p.cfg.NormalThreshold)
		postPutFloat32(bData[:], 84, hasNormFlag)
		postPutFloat32(bData[:], 88, revZFlag)
		dev.WriteBuffer(blurBuf, uint64(blurOff), bData[:])

		blurKey := gtaoBGKey{
			tex0: p.aoRawRT.Color, ep0: p.aoRawRT.Color.Epoch(),
			tex1: depthTex, ep1: depthTex.Epoch(),
			tex2: boundNorm, ep2: boundNorm.Epoch(),
			buf: blurBuf, bufEp: blurBuf.Epoch(), kind: 2,
		}
		blurBG, err := p.cachedBG(dev, blurKey, p.label+".blur.bg", p.blurLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: blurBuf, Size: gtaoBlurUniformSize},
			{Binding: 1, Texture: p.aoRawRT.Color},
			{Binding: 2, Texture: depthTex},
			{Binding: 3, Texture: boundNorm},
			{Binding: 4, Sampler: p.nearestSamp},
		})
		if err != nil {
			return nil, err
		}
		p.drawDyn(rec, p.label+".blur", p.aoBlurRT.Color, p.blurPipe, blurBG, blurOff)
		aoTex = p.aoBlurRT.Color
	}

	p.lastAO = aoTex
	return aoTex, nil
}

// Apply evaluates GTAO from depthTex and optional normalTex and composites it onto
// srcColor into dstColor (nil writes to the swapchain in OutputFormat).
func (p *GTAOPass) Apply(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, normalTex, dstColor *gpu.Texture) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
	}
	dstFmt := p.outputFormat
	if dstColor != nil {
		if !dstColor.Valid() {
			return fmt.Errorf("%w: invalid destination texture", ErrInvalidPostProcess)
		}
		dstFmt = dstColor.Desc().Format
	}
	return p.applyTo(dev, rec, srcColor, depthTex, normalTex, dstColor, dstFmt)
}

func (p *GTAOPass) applyTo(dev *gpu.Device, rec RenderPassRecorder, srcColor, depthTex, normalTex, dstColor *gpu.Texture, dstFmt gpu.TextureFormat) error {
	pushDebugGroup(rec, "render3d.post.gtao")
	defer popDebugGroup(rec)
	if p == nil || p.closed {
		return fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if err := gtaoValidateColorTex("source color", srcColor, p.width, p.height, false); err != nil {
		return err
	}
	if dstColor != nil {
		if err := gtaoValidateColorTex("destination", dstColor, p.width, p.height, true); err != nil {
			return err
		}
		if dstColor == srcColor || dstColor == depthTex || (normalTex != nil && dstColor == normalTex) {
			return fmt.Errorf("%w: destination texture is also an input", ErrInvalidPostProcess)
		}
	}

	aoTex, err := p.ComputeAO(dev, rec, depthTex, normalTex)
	if err != nil {
		return err
	}
	pipe, err := p.compPipelineFor(dev, dstFmt)
	if err != nil {
		return err
	}

	_, invProj, revZ := p.cfg.resolveMatrices(p.width, p.height)
	boundNorm := p.fallbackNorm
	var hasNormFlag, halfResFlag, revZFlag float32
	if normalTex != nil {
		hasNormFlag = 1
		boundNorm = normalTex
	}
	if p.cfg.HalfRes {
		halfResFlag = 1
	}
	if revZ {
		revZFlag = 1
	}
	var flags int
	if p.cfg.MultiBounce {
		flags |= 1
	}
	srcFmt := srcColor.Desc().Format
	if !srcFmt.IsSRGB() && !srcFmt.IsFloat() && dstFmt.IsSRGB() {
		flags |= 2
	}

	compBuf, compOff, err := p.allocRingSlot(dev)
	if err != nil {
		return err
	}
	var cData [gtaoCompUniformSize]byte
	postPutMat4(cData[:], 0, invProj)
	postPutFloat32(cData[:], 64, float32(p.aoW))
	postPutFloat32(cData[:], 68, float32(p.aoH))
	postPutFloat32(cData[:], 72, p.cfg.DepthThreshold)
	postPutFloat32(cData[:], 76, halfResFlag)
	postPutFloat32(cData[:], 80, p.cfg.NormalThreshold)
	postPutFloat32(cData[:], 84, hasNormFlag)
	postPutFloat32(cData[:], 88, revZFlag)
	postPutFloat32(cData[:], 92, float32(flags))
	dev.WriteBuffer(compBuf, uint64(compOff), cData[:])

	compKey := gtaoBGKey{
		tex0: srcColor, ep0: srcColor.Epoch(),
		tex1: aoTex, ep1: aoTex.Epoch(),
		tex2: depthTex, ep2: depthTex.Epoch(),
		tex3: boundNorm, ep3: boundNorm.Epoch(),
		buf: compBuf, bufEp: compBuf.Epoch(), kind: 3,
	}
	compBG, err := p.cachedBG(dev, compKey, p.label+".comp.bg", p.compLayout, []gpu.BindGroupEntry{
		{Binding: 0, Buffer: compBuf, Size: gtaoCompUniformSize},
		{Binding: 1, Texture: srcColor},
		{Binding: 2, Texture: aoTex},
		{Binding: 3, Texture: depthTex},
		{Binding: 4, Texture: boundNorm},
		{Binding: 5, Sampler: p.linearSamp},
		{Binding: 6, Sampler: p.nearestSamp},
	})
	if err != nil {
		return err
	}
	p.drawDyn(rec, p.label+".composite", dstColor, pipe, compBG, compOff)
	return nil
}

// Execute implements [PostPass] so [GTAOPass] plugs directly into [PostComposer].
func (p *GTAOPass) Execute(rec RenderPassRecorder, ctx *PostContext) error {
	if p == nil || p.closed {
		return fmt.Errorf("%w: gtao pass is not valid", ErrInvalidPostProcess)
	}
	if err := postCheckExecArgs(rec, ctx); err != nil {
		return err
	}
	if ctx.Depth == nil {
		return fmt.Errorf("%w: GTAOPass requires Depth texture", ErrInvalidPostProcess)
	}
	if ctx.Width > 0 && ctx.Height > 0 && (ctx.Width != p.width || ctx.Height != p.height) {
		if err := p.Resize(ctx.Device, ctx.Width, ctx.Height); err != nil {
			return err
		}
	}
	if ctx.Camera.Proj != (math3d.Mat4{}) {
		p.cfg.ProjMatrix = ctx.Camera.Proj
		p.cfg.InvProjMatrix = ctx.Camera.InvProj
		p.cfg.ReversedZ = ctx.Camera.ReversedZ
	}
	dstFmt := ctx.OutputFormat
	if dstFmt == gpu.FormatUndefined {
		if ctx.DstColor != nil {
			dstFmt = ctx.DstColor.Desc().Format
		} else {
			dstFmt = p.outputFormat
		}
	}
	return p.applyTo(ctx.Device, rec, ctx.SrcColor, ctx.Depth, ctx.Normals, ctx.DstColor, dstFmt)
}

// Close releases all GPU resources owned by p. Safe to call on nil or more than once.
func (p *GTAOPass) Close() error {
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
		p.bgCache[i] = gtaoBGEntry{}
	}
	p.bgCache = nil
	for i := range p.compPipes {
		untrackGPUResource(p.compPipes[i].trackID)
		if p.compPipes[i].pipe != nil {
			err = errors.Join(err, p.compPipes[i].pipe.Close())
		}
	}
	p.compPipes = nil
	p.targetTrack.release()
	p.baseTrk.release()
	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	p.lastAO = nil
	err = errors.Join(err, postCloseAll(
		p.aoRawRT, p.aoBlurRT,
		p.ringBuf,
		p.evalPipe, p.blurPipe,
		p.evalLayout, p.blurLayout, p.compLayout,
		p.fallbackNorm, p.nearestSamp, p.linearSamp, p.vb,
	))
	p.aoRawRT = nil
	p.aoBlurRT = nil
	p.ringBuf = nil
	p.evalPipe = nil
	p.blurPipe = nil
	p.evalLayout = nil
	p.blurLayout = nil
	p.compLayout = nil
	p.fallbackNorm = nil
	p.nearestSamp = nil
	p.linearSamp = nil
	p.vb = nil
	disposeScope(p.targetScope)
	p.targetScope = nil
	disposeScope(p.ringScope)
	p.ringScope = nil
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}

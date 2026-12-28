package render3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	taauResourceOwner   = "upscale"
	taauInitialRingCap  = 32
	taauColorTargets    = 2
	taauMaxBGCache      = 8
	easuUniformSize     = 3 * 16       // 48 bytes
	rcasUniformSize     = 2 * 16       // 32 bytes
	taauUniformSize     = 4*64 + 12*16 // 448 bytes
	taauMaxUniformSize  = taauUniformSize
	taauMinPhaseCount   = 8
	taauMaxPhaseCount   = 64
	taauMinAlphaDefault = float32(0.05)
)

// HaltonJitter2D returns the 2D Halton (base 2, base 3) sub-pixel jitter
// offset centered in [-0.5, 0.5] for frameIndex over a repeating cycle of
// phaseCount phases (1-based Halton indexing so frame 0 starts at (0, -1/6)
// rather than the biased corner (0, 0)). When phaseCount <= 0, 8 phases are used.
func HaltonJitter2D(frameIndex uint64, phaseCount int) (jx, jy float32) {
	if phaseCount <= 0 {
		phaseCount = taauMinPhaseCount
	}
	idx := (frameIndex % uint64(phaseCount)) + 1
	return haltonRadicalInverse(idx, 2) - 0.5, haltonRadicalInverse(idx, 3) - 0.5
}

func haltonRadicalInverse(index uint64, base uint64) float32 {
	var (
		result float64
		inv    = 1.0 / float64(base)
		f      = inv
		n      = index
	)
	for n > 0 {
		result += f * float64(n%base)
		n /= base
		f *= inv
	}
	return float32(result)
}

// JitterPhaseCount returns the recommended Halton jitter cycle length for a
// dynamic resolution linear scale in (0, 1], following FSR2 guidance:
// max(8, ceil(8 / (scale * scale))).
func JitterPhaseCount(scale float32) int {
	if !dynResFinite32(scale) || scale >= 1.0 {
		return taauMinPhaseCount
	}
	if scale < 0.1 {
		scale = 0.1
	}
	n := int(math.Ceil(8.0 / (float64(scale) * float64(scale))))
	if n < taauMinPhaseCount {
		return taauMinPhaseCount
	}
	if n > taauMaxPhaseCount {
		return taauMaxPhaseCount
	}
	return n
}

// MipLODBiasForScale returns the negative texture MIP LOD bias log2(scale) for
// a linear resolution scale < 1.0 (0.0 at native scale >= 1.0) so material
// textures retain native-equivalent texel detail when rendering at 50–67% scale.
func MipLODBiasForScale(scale float32) float32 {
	if !dynResFinite32(scale) || scale <= 0 || scale >= 1.0 {
		return 0
	}
	return float32(math.Log2(float64(scale)))
}

// MipLODBias returns the recommended negative texture MIP LOD bias for t's
// current linear scale: float32(math.Log2(float64(scale))) when scale < 1.0,
// and 0.0 at native scale (>= 1.0).
func (t *DynamicResolutionTarget) MipLODBias() float32 {
	if t == nil {
		return 0
	}
	return MipLODBiasForScale(t.Scale())
}

// JitterPixels returns the Halton (base 2, base 3) sub-pixel offset in
// [-0.5, 0.5] sub-resolution pixels for frameIndex using [JitterPhaseCount]
// scaled to t's current linear scale.
func (t *DynamicResolutionTarget) JitterPixels(frameIndex uint64) (jx, jy float32) {
	scale := float32(1.0)
	if t != nil {
		scale = t.Scale()
	}
	return HaltonJitter2D(frameIndex, JitterPhaseCount(scale))
}

func (t *DynamicResolutionTarget) currentJitterDimensions(nativeW, nativeH int) (scaledW, scaledH int) {
	if t == nil {
		return 0, 0
	}
	if nativeW <= 0 || nativeH <= 0 {
		if t.lastNativeW > 0 && t.lastNativeH > 0 {
			nativeW, nativeH = t.lastNativeW, t.lastNativeH
		} else if t.allocW > 0 && t.allocH > 0 {
			nativeW, nativeH = t.allocW, t.allocH
		} else {
			return 0, 0
		}
	}
	if t.scaler != nil {
		return t.scaler.ScaledSize(nativeW, nativeH)
	}
	return nativeW, nativeH
}

// JitterOffset returns the sub-pixel Halton jitter converted to full-frame NDC
// offsets (+X right, +Y up, matching [scene3d.Projection.Jitter]) for t's
// current scaled dimensions (from the most recent [Begin3D] or [EnsureCapacity]).
// Returns (0, 0) if native dimensions are not yet known.
func (t *DynamicResolutionTarget) JitterOffset(frameIndex uint64) (ndcX, ndcY float32) {
	return t.JitterOffsetForSize(frameIndex, 0, 0)
}

// JitterOffsetForSize returns the sub-pixel Halton jitter in full-frame NDC
// offsets for an explicit native target size (nativeW, nativeH) and t's current
// scale. When nativeW or nativeH is non-positive, t's last known native or
// allocated size is used.
func (t *DynamicResolutionTarget) JitterOffsetForSize(frameIndex uint64, nativeW, nativeH int) (ndcX, ndcY float32) {
	if t == nil {
		return 0, 0
	}
	sw, sh := t.currentJitterDimensions(nativeW, nativeH)
	if sw <= 0 || sh <= 0 {
		return 0, 0
	}
	jx, jy := t.JitterPixels(frameIndex)
	ndc := scene3d.ProjectionJitterFromPixels(jx, jy, float32(sw), float32(sh))
	return ndc.X, ndc.Y
}

// ApplyJitter applies the Halton sub-pixel jitter for frameIndex to cam via
// [scene3d.Camera.SetSubPixelJitter] using t's current scaled dimensions, and
// records the pixel offset so a subsequent [Upscale] or [UpscaleTemporal] call
// can unjitter automatically. Returns the applied sub-pixel offset (jx, jy).
func (t *DynamicResolutionTarget) ApplyJitter(cam *scene3d.Camera, frameIndex uint64) (jx, jy float32) {
	return t.ApplyJitterForSize(cam, frameIndex, 0, 0)
}

// ApplyJitterForSize applies the Halton sub-pixel jitter for frameIndex and
// explicit native size (nativeW, nativeH) to cam, recording the pixel offset
// for the upcoming [Upscale] or [UpscaleTemporal] call.
func (t *DynamicResolutionTarget) ApplyJitterForSize(cam *scene3d.Camera, frameIndex uint64, nativeW, nativeH int) (jx, jy float32) {
	if t == nil {
		return 0, 0
	}
	sw, sh := t.currentJitterDimensions(nativeW, nativeH)
	if sw <= 0 || sh <= 0 {
		if cam != nil {
			cam.SetSubPixelJitter(0, 0, 0, 0)
		}
		t.appliedJitterPx = [2]float32{}
		t.hasAppliedJitter = false
		return 0, 0
	}
	jx, jy = t.JitterPixels(frameIndex)
	if cam != nil {
		cam.SetSubPixelJitter(jx, jy, float32(sw), float32(sh))
	}
	t.appliedJitterPx = [2]float32{jx, jy}
	t.hasAppliedJitter = true
	return jx, jy
}

// ResetHistory invalidates TAAU temporal accumulation history so the next
// temporal upscale seeds native history cleanly from the 12-tap EASU spatial
// upscaler (for example after a camera cut or scene transition).
func (t *DynamicResolutionTarget) ResetHistory() {
	if t == nil || t.upscaler == nil {
		return
	}
	t.upscaler.resetHistory()
}

// BeginFrame resets the per-frame dynamic uniform ring cursor, clears any
// jitter recorded by [ApplyJitter]/[ApplyJitterForSize] on the previous frame,
// and safely releases GPU resources retired during previous frames (resize
// targets, grown uniform rings, evicted bind groups). Call once per frame after
// submitting the previous frame's command encoder.
func (t *DynamicResolutionTarget) BeginFrame() {
	if t == nil || t.closed {
		return
	}
	t.rtInUse = false
	t.appliedJitterPx = [2]float32{}
	t.hasAppliedJitter = false
	_ = t.flushRetiredOffscreen()
	if t.upscaler != nil {
		t.upscaler.beginFrame()
	}
}

// TemporalUpscaleInput supplies per-frame camera matrices, sub-pixel jitter,
// and optional velocity/reactive textures to [DynamicResolutionTarget.UpscaleTemporal].
type TemporalUpscaleInput struct {
	// Camera optionally supplies ViewMatrix, unjittered ProjMatrix
	// (Projection.FullMatrix()), ReversedZ, and sub-pixel jitter (when
	// JitterPixels is zero and HasJitter is false).
	Camera *scene3d.Camera
	// Velocity is an optional 2D screen-space velocity texture storing per-frame
	// screen UV delta (currUV - prevUV) in .xy. When nil, TAAU falls back to
	// camera depth reprojection via PrevViewProj * InvViewProj.
	//
	// Sampling convention:
	//   - When VelocitySubViewport is true, Velocity is sampled in the active
	//     sub-viewport [0..ScaledW, 0..ScaledH] using Velocity's own dimensions.
	//   - When VelocitySubViewport is false and Velocity's dimensions equal
	//     (ScaledW, ScaledH), Velocity is sampled at jittered sub-resolution
	//     texel centers matching Begin3D.
	//   - Otherwise (for example a native-resolution velocity texture), Velocity
	//     is sampled at unjittered full-frame UVs.
	Velocity *gpu.Texture
	// VelocitySubViewport reports that Velocity is a native-capacity texture
	// whose active data occupies the scaled sub-viewport [0..ScaledW, 0..ScaledH].
	// Leave false when Velocity spans full [0, 1] UVs (either scaled or native size).
	VelocitySubViewport bool
	// Reactive is an optional mask texture (.r in [0, 1]) identifying reactive
	// pixels such as alpha-blended particles or animated UI overlays that should
	// reject temporal history proportionally.
	Reactive *gpu.Texture
	// ReactiveSubViewport reports that Reactive occupies the scaled sub-viewport
	// [0..ScaledW, 0..ScaledH] of a native-capacity texture.
	ReactiveSubViewport bool
	// Depth optionally overrides the sub-resolution depth texture used for 3x3
	// foreground velocity dilation and depth disocclusion. Accepts either a
	// full-UV (ScaledW x ScaledH) depth texture or a larger native/allocated
	// depth texture whose active data occupies [0..ScaledW, 0..ScaledH].
	// When nil, the target's own DepthTexture() is used.
	Depth *gpu.Texture
	// ViewMatrix overrides the camera view matrix (world -> view). When zero and
	// Camera is non-nil, Camera.ViewMatrix() is used.
	ViewMatrix math3d.Mat4
	// ProjMatrix overrides the unjittered camera [0, 1] NDC projection matrix.
	// When zero and Camera is non-nil, Camera.Projection.FullMatrix() is used.
	ProjMatrix math3d.Mat4
	// PrevViewProj optionally overrides the previous frame's unjittered
	// Proj * View matrix for depth reprojection when Velocity is nil. When zero,
	// the previous UpscaleTemporal frame's unjittered ViewProj is reused.
	PrevViewProj math3d.Mat4
	// PrevViewMatrix optionally overrides the previous frame's view matrix for
	// linear-depth disocclusion checks. When zero, the previous frame's
	// ViewMatrix is reused.
	PrevViewMatrix math3d.Mat4
	// JitterPixels supplies the current frame's sub-pixel camera jitter in
	// sub-resolution pixels ([-0.5, 0.5], +X right, +Y down, matching
	// scene3d.Camera.SetSubPixelJitter). When zero and HasJitter is false,
	// UpscaleTemporal uses jitter recorded by ApplyJitter/ApplyJitterForSize or
	// derives it from Camera.Projection.Jitter.
	JitterPixels math3d.Vec2
	// HasJitter forces JitterPixels to be used even when it is (0, 0).
	HasJitter bool
	// ReversedZ enables reversed-Z [1, 0] depth dilation and sky detection.
	// Automatically enabled when the target or Camera uses ReversedZ or when
	// ProjMatrix encodes a reversed-Z projection.
	ReversedZ bool
	// ResetHistory forces temporal history rejection for this frame (for example
	// on a camera cut), seeding native history from 12-tap EASU.
	ResetHistory bool
	// Sharpness optionally overrides the target's RCASSharpness for this call
	// when > 0 (must be finite and in [0, 1]).
	Sharpness float32
}

const taauFullscreenVertexWGSL = `
struct TAAUFsOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_upscale_fs(@builtin(vertex_index) vid: u32) -> TAAUFsOut {
	var out: TAAUFsOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}
`

const taauCommonWGSL = `
fn up_scrub_color(c: vec4<f32>) -> vec4<f32> {
	// Per-channel IEEE range predicates ensure single-channel NaN/Inf is scrubbed
	// portably across Metal, SPIR-V, HLSL, WGSL, and software backends.
	let r = select(0.0, c.r, c.r >= 0.0 && c.r < 1e20);
	let g = select(0.0, c.g, c.g >= 0.0 && c.g < 1e20);
	let b = select(0.0, c.b, c.b >= 0.0 && c.b < 1e20);
	let a_fin = select(1.0, c.a, c.a >= -1e20 && c.a < 1e20);
	return vec4<f32>(r, g, b, clamp(a_fin, 0.0, 1.0));
}

fn up_luma_hdr(c: vec3<f32>) -> f32 {
	let l = max(dot(c, vec3<f32>(0.299, 0.587, 0.114)), 0.0);
	return l / (1.0 + l);
}

fn up_easu_grad(
	w: f32,
	l_top: f32,
	l_left: f32,
	l_center: f32,
	l_right: f32,
	l_bottom: f32,
) -> vec3<f32> {
	let dir_x = l_right - l_left;
	let max_x = max(abs(l_right - l_center), abs(l_center - l_left));
	let lx = clamp(abs(dir_x) / max(max_x, 1e-5), 0.0, 1.0);

	let dir_y = l_bottom - l_top;
	let max_y = max(abs(l_bottom - l_center), abs(l_center - l_top));
	let ly = clamp(abs(dir_y) / max(max_y, 1e-5), 0.0, 1.0);

	return vec3<f32>(dir_x * w, dir_y * w, (lx * lx + ly * ly) * 0.5 * w);
}

fn up_easu_weight(
	off: vec2<f32>,
	ndir: vec2<f32>,
	tang: vec2<f32>,
	scale_grad: f32,
	scale_tang: f32,
	lob: f32,
	clp: f32,
) -> f32 {
	// Project tap offset onto gradient (across edge -> narrower) and tangent (along edge -> stretched).
	let vg = dot(off, ndir) * scale_grad;
	let vt = dot(off, tang) * scale_tang;
	let d2 = min(vg * vg + vt * vt, clp);
	let wb = 0.4 * d2 - 1.0;
	let wa = lob * d2 + 1.0;
	return (1.5625 * wb * wb - 0.5625) * (wa * wa);
}
`

// taauEASUFuncWGSL requires module-level bindings `src_color: texture_2d<f32>`
// and `nearest_samp: sampler` declared earlier in the module.
const taauEASUFuncWGSL = `
// 12-tap EASU (Edge-Adaptive Spatial Upsampling) in the active sub-viewport
// [0..scaled_size] of src_color. Every tap is clamped strictly within [uv_min, uv_max]
// so out-of-viewport padding texels can never bleed in.
fn up_eval_easu(
	uv: vec2<f32>,
	scaled_size: vec2<f32>,
	inv_alloc: vec2<f32>,
	uv_min: vec2<f32>,
	uv_max: vec2<f32>,
	jitter_px: vec2<f32>,
) -> vec4<f32> {
	let pp = uv * scaled_size + jitter_px - vec2<f32>(0.5, 0.5);
	let fp = floor(pp);
	let f = pp - fp;

	let max_idx = max(scaled_size - vec2<f32>(1.0, 1.0), vec2<f32>(0.0, 0.0));
	let t0 = vec2<f32>(0.5, 0.5);

	// 12-tap cross footprint around fp:
	//       b(0,-1) c(1,-1)
	// e(-1,0) f(0,0) g(1,0) h(2,0)
	// i(-1,1) j(0,1) k(1,1) l(2,1)
	//       n(0,2)  o(1,2)
	let uv_b = clamp((clamp(fp + vec2<f32>( 0.0, -1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_c = clamp((clamp(fp + vec2<f32>( 1.0, -1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_e = clamp((clamp(fp + vec2<f32>(-1.0,  0.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_f = clamp((clamp(fp + vec2<f32>( 0.0,  0.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_g = clamp((clamp(fp + vec2<f32>( 1.0,  0.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_h = clamp((clamp(fp + vec2<f32>( 2.0,  0.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_i = clamp((clamp(fp + vec2<f32>(-1.0,  1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_j = clamp((clamp(fp + vec2<f32>( 0.0,  1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_k = clamp((clamp(fp + vec2<f32>( 1.0,  1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_l = clamp((clamp(fp + vec2<f32>( 2.0,  1.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_n = clamp((clamp(fp + vec2<f32>( 0.0,  2.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);
	let uv_o = clamp((clamp(fp + vec2<f32>( 1.0,  2.0), vec2<f32>(0.0), max_idx) + t0) * inv_alloc, uv_min, uv_max);

	let cb = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_b, 0.0));
	let cc = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_c, 0.0));
	let ce = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_e, 0.0));
	let cf = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_f, 0.0));
	let cg = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_g, 0.0));
	let ch = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_h, 0.0));
	let ci = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_i, 0.0));
	let cj = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_j, 0.0));
	let ck = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_k, 0.0));
	let cl = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_l, 0.0));
	let cn = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_n, 0.0));
	let co = up_scrub_color(textureSampleLevel(src_color, nearest_samp, uv_o, 0.0));

	let lb = up_luma_hdr(cb.rgb);
	let lc = up_luma_hdr(cc.rgb);
	let le = up_luma_hdr(ce.rgb);
	let lf = up_luma_hdr(cf.rgb);
	let lg = up_luma_hdr(cg.rgb);
	let lh = up_luma_hdr(ch.rgb);
	let li = up_luma_hdr(ci.rgb);
	let lj = up_luma_hdr(cj.rgb);
	let lk = up_luma_hdr(ck.rgb);
	let ll = up_luma_hdr(cl.rgb);
	let ln = up_luma_hdr(cn.rgb);
	let lo = up_luma_hdr(co.rgb);

	let omx = 1.0 - f.x;
	let omy = 1.0 - f.y;
	let g0 = up_easu_grad(omx * omy, lb, le, lf, lg, lj);
	let g1 = up_easu_grad(f.x * omy, lc, lf, lg, lh, lk);
	let g2 = up_easu_grad(omx * f.y, lf, li, lj, lk, ln);
	let g3 = up_easu_grad(f.x * f.y, lg, lj, lk, ll, lo);
	let gsum = g0 + g1 + g2 + g3;
	let dir = gsum.xy;
	let len_acc = gsum.z;

	let dir2 = dot(dir, dir);
	var ndir = vec2<f32>(1.0, 0.0);
	var aniso = clamp(len_acc, 0.0, 1.0);
	aniso = aniso * aniso;
	if (dir2 > 1e-10) {
		ndir = dir / sqrt(dir2);
	} else {
		aniso = 0.0;
	}
	let tang = vec2<f32>(-ndir.y, ndir.x);

	let max_comp = max(abs(ndir.x), abs(ndir.y));
	let stretch = 1.0 / max(max_comp, 0.5);
	let scale_grad = 1.0 + 0.35 * aniso;
	let scale_tang = 1.0 / (1.0 + (stretch - 1.0 + 0.5) * aniso);

	let lob = mix(-0.25, -0.5, aniso);
	let clp = 1.0 / max(-lob, 0.25);

	let wb = up_easu_weight(vec2<f32>( 0.0, -1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wc = up_easu_weight(vec2<f32>( 1.0, -1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let we = up_easu_weight(vec2<f32>(-1.0,  0.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wf = up_easu_weight(vec2<f32>( 0.0,  0.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wg = up_easu_weight(vec2<f32>( 1.0,  0.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wh = up_easu_weight(vec2<f32>( 2.0,  0.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wi = up_easu_weight(vec2<f32>(-1.0,  1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wj = up_easu_weight(vec2<f32>( 0.0,  1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wk = up_easu_weight(vec2<f32>( 1.0,  1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wl = up_easu_weight(vec2<f32>( 2.0,  1.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wn = up_easu_weight(vec2<f32>( 0.0,  2.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);
	let wo = up_easu_weight(vec2<f32>( 1.0,  2.0) - f, ndir, tang, scale_grad, scale_tang, lob, clp);

	let acc = cb * wb + cc * wc + ce * we + cf * wf + cg * wg + ch * wh +
		ci * wi + cj * wj + ck * wk + cl * wl + cn * wn + co * wo;
	let wsum = wb + wc + we + wf + wg + wh + wi + wj + wk + wl + wn + wo;

	let min4 = min(min(cf, cg), min(cj, ck));
	let max4 = max(max(cf, cg), max(cj, ck));
	let safe_max4 = max(min4, max4);
	var out_col = (cf * (omx * omy) + cg * (f.x * omy) + cj * (omx * f.y) + ck * (f.x * f.y));
	if (wsum > 1e-5) {
		out_col = clamp(acc / wsum, min4, safe_max4);
	}
	return out_col;
}
`

const easuWGSL = taauFullscreenVertexWGSL + taauCommonWGSL + `
struct EASUUniform {
	scaled_inv_alloc: vec4<f32>, // xy = scaled_size, zw = 1 / alloc_size
	uv_bounds: vec4<f32>,        // xy = uv_min, zw = uv_max
	jitter_flags: vec4<f32>,     // xy = jitter_px, zw = reserved
}

@group(0) @binding(0) var<uniform> u: EASUUniform;

@group(1) @binding(0) var src_color: texture_2d<f32>;
@group(1) @binding(1) var nearest_samp: sampler;
` + taauEASUFuncWGSL + `
@fragment
fn fs_easu(in: TAAUFsOut) -> @location(0) vec4<f32> {
	return up_eval_easu(
		in.uv,
		u.scaled_inv_alloc.xy,
		u.scaled_inv_alloc.zw,
		u.uv_bounds.xy,
		u.uv_bounds.zw,
		u.jitter_flags.xy,
	);
}
`

const rcasWGSL = taauFullscreenVertexWGSL + taauCommonWGSL + `
struct RCASUniform {
	inv_native_sharp: vec4<f32>, // xy = 1 / native_size, z = sharpness in [0, 1], w = 0
	uv_bounds: vec4<f32>,        // xy = uv_min, zw = uv_max
}

@group(0) @binding(0) var<uniform> u: RCASUniform;

@group(1) @binding(0) var src_tex: texture_2d<f32>;
@group(1) @binding(1) var nearest_samp: sampler;

@fragment
fn fs_rcas(in: TAAUFsOut) -> @location(0) vec4<f32> {
	let uv_min = u.uv_bounds.xy;
	let uv_max = u.uv_bounds.zw;
	let uv = clamp(in.uv, uv_min, uv_max);
	let c = up_scrub_color(textureSampleLevel(src_tex, nearest_samp, uv, 0.0));
	let sharp = clamp(u.inv_native_sharp.z, 0.0, 1.0);
	if (sharp <= 1e-4) {
		return c;
	}

	let tx = u.inv_native_sharp.x;
	let ty = u.inv_native_sharp.y;
	let n = up_scrub_color(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(0.0, -ty), uv_min, uv_max), 0.0)).rgb;
	let s = up_scrub_color(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(0.0,  ty), uv_min, uv_max), 0.0)).rgb;
	let e = up_scrub_color(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>( tx, 0.0), uv_min, uv_max), 0.0)).rgb;
	let w_col = up_scrub_color(textureSampleLevel(src_tex, nearest_samp, clamp(uv + vec2<f32>(-tx, 0.0), uv_min, uv_max), 0.0)).rgb;

	let mn4_rgb = min(min(n, s), min(e, w_col));
	let mx4_rgb = max(max(n, s), max(e, w_col));
	let mn5_rgb = min(mn4_rgb, c.rgb);
	let mx5_rgb = max(mx4_rgb, c.rgb);
	let safe_mx5 = max(mn5_rgb, mx5_rgb);

	// HDR-safe normalization: normalize luma by local 5-tap peak (at least 1.0)
	// so LDR [0, 1] and HDR [0, inf) share identical contrast limiters without clipping.
	let peak_ch = max(1.0, max(safe_mx5.r, max(safe_mx5.g, safe_mx5.b)));
	let inv_peak = 1.0 / peak_ch;
	let lb = dot(n, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
	let ld = dot(w_col, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
	let le = dot(c.rgb, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
	let lf = dot(e, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;
	let lh = dot(s, vec3<f32>(0.299, 0.587, 0.114)) * inv_peak;

	let mn4 = min(min(lb, ld), min(lf, lh));
	let mx4 = max(max(lb, ld), max(lf, lh));
	let mn4_e = min(mn4, le);
	let mx4_e = max(mx4, le);

	// Noise attenuation: reduce sharpening on isolated 1-pixel impulse spikes.
	let nz_raw = 0.25 * (lb + ld + lf + lh) - le;
	let nz = -0.5 * clamp(abs(nz_raw) / max(mx4_e - mn4_e, 1e-5), 0.0, 1.0) + 1.0;

	let hit_min = mn4_e / max(4.0 * mx4_e, 1e-5);
	let hit_max = (1.0 - mx4_e) / max(4.0 * (1.0 - mn4_e), 1e-5);
	let lobe = clamp(min(hit_min, hit_max), 0.0, 0.1875) * sharp * nz;
	let weight = -lobe;

	let denom = max(1.0 + 4.0 * weight, 1e-4);
	let sharpened = (c.rgb + weight * (n + s + e + w_col)) / denom;
	return vec4<f32>(clamp(sharpened, mn5_rgb, safe_mx5), c.a);
}
`

const taauWGSL = taauFullscreenVertexWGSL + taauCommonWGSL + `
struct TAAUUniform {
	inv_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	cur_view: mat4x4<f32>,
	prev_view: mat4x4<f32>,
	scaled_inv_alloc: vec4<f32>,  // xy = scaled_size, zw = 1 / alloc_size
	uv_bounds: vec4<f32>,         // xy = uv_min, zw = uv_max
	native_inv_native: vec4<f32>, // xy = native_size, zw = 1 / native_size
	jitter_params: vec4<f32>,     // xy = jitter_px, z = max_age, w = min_alpha
	flags0: vec4<f32>,            // x = has_history, y = has_depth, z = has_velocity, w = has_reactive
	flags1: vec4<f32>,            // x = reversed_z, y = has_reproj, z = has_prev_view, w = scale_ratio
	vel_map: vec4<f32>,           // xy = vel_uv_scale, zw = vel_uv_min
	vel_max_flags: vec4<f32>,     // xy = vel_uv_max, z = vel_is_subrect, w = react_is_subrect
	react_map: vec4<f32>,         // xy = react_uv_scale, zw = react_uv_min
	react_max_pad: vec4<f32>,     // xy = react_uv_max, zw = reserved
	depth_map: vec4<f32>,         // xy = 1 / depth_tex_size, zw = depth_uv_min
	depth_max_pad: vec4<f32>,     // xy = depth_uv_max, zw = reserved
}

@group(0) @binding(0) var<uniform> u: TAAUUniform;

@group(1) @binding(0) var src_color: texture_2d<f32>;
@group(1) @binding(1) var src_depth: texture_depth_2d;
@group(1) @binding(2) var history_tex: texture_2d<f32>;
@group(1) @binding(3) var prev_meta_tex: texture_2d<f32>;
@group(1) @binding(4) var velocity_tex: texture_2d<f32>;
@group(1) @binding(5) var reactive_tex: texture_2d<f32>;
@group(1) @binding(6) var linear_samp: sampler;
@group(1) @binding(7) var nearest_samp: sampler;
` + taauEASUFuncWGSL + `
struct TAAUOut {
	@location(0) color: vec4<f32>,
	@location(1) meta: vec4<f32>, // r = linear view depth, g = sample age [1..max_age], b = ndc depth, a = 1 if sky else 0
}

fn taau_luma(c: vec3<f32>) -> f32 {
	return max(dot(c, vec3<f32>(0.2126, 0.7152, 0.0722)), 0.0);
}

fn taau_tonemap(c: vec4<f32>) -> vec4<f32> {
	let l = taau_luma(c.rgb);
	let inv = 1.0 / (1.0 + l);
	return vec4<f32>(c.rgb * inv, c.a);
}

fn taau_inv_tonemap(c: vec4<f32>) -> vec4<f32> {
	let rgb = max(c.rgb, vec3<f32>(0.0, 0.0, 0.0));
	let l = taau_luma(rgb);
	let inv = 1.0 / max(1.0 - l, 1e-4);
	return vec4<f32>(rgb * inv, clamp(c.a, 0.0, 1.0));
}

fn taau_rgb_to_ycocg(c: vec3<f32>) -> vec3<f32> {
	let co = c.r - c.b;
	let t = c.b + co * 0.5;
	let cg = c.g - t;
	let y = t + cg * 0.5;
	return vec3<f32>(y, co, cg);
}

fn taau_ycocg_to_rgb(yc: vec3<f32>) -> vec3<f32> {
	let t = yc.x - yc.z * 0.5;
	let g = yc.z + t;
	let b = t - yc.y * 0.5;
	let r = b + yc.y;
	return max(vec3<f32>(r, g, b), vec3<f32>(0.0, 0.0, 0.0));
}

// Clip history color toward box center along the ray from center to history in YCoCg space.
fn taau_clip_aabb(aabb_min: vec3<f32>, aabb_max: vec3<f32>, hist: vec3<f32>) -> vec3<f32> {
	let safe_max = max(aabb_min, aabb_max);
	let center = 0.5 * (safe_max + aabb_min);
	let extents = max(0.5 * (safe_max - aabb_min), vec3<f32>(1e-5, 1e-5, 1e-5));
	let v_clip = hist - center;
	let v_unit = v_clip / extents;
	let a_unit = abs(v_unit);
	let ma_unit = max(a_unit.x, max(a_unit.y, a_unit.z));
	if (ma_unit > 1.0) {
		return clamp(center + v_clip / ma_unit, aabb_min, safe_max);
	}
	return clamp(hist, aabb_min, safe_max);
}

fn taau_unproject_h(screen_uv: vec2<f32>, d: f32) -> vec4<f32> {
	let ndc = vec4<f32>(screen_uv.x * 2.0 - 1.0, 1.0 - screen_uv.y * 2.0, d, 1.0);
	return u.inv_view_proj * ndc;
}

fn taau_world_from_h(wh: vec4<f32>) -> vec3<f32> {
	var w = wh.w;
	if (abs(w) < 1e-12) {
		w = select(-1e-12, 1e-12, w >= 0.0);
	}
	return wh.xyz / w;
}

fn taau_sample_history_catmull_rom(prev_uv: vec2<f32>) -> vec4<f32> {
	let native_size = u.native_inv_native.xy;
	let inv_native = u.native_inv_native.zw;
	let sample_pos = prev_uv * native_size;
	let tc1 = floor(sample_pos - vec2<f32>(0.5, 0.5)) + vec2<f32>(0.5, 0.5);
	let f = sample_pos - tc1;
	let f2 = f * f;
	let f3 = f2 * f;

	let w0 = f2 - 0.5 * (f3 + f);
	let w1 = 1.5 * f3 - 2.5 * f2 + vec2<f32>(1.0, 1.0);
	let w3 = 0.5 * (f3 - f2);
	let w2 = vec2<f32>(1.0, 1.0) - w0 - w1 - w3;

	let w12 = w1 + w2;
	let tc0 = (tc1 - vec2<f32>(1.0, 1.0)) * inv_native;
	let tc3 = (tc1 + vec2<f32>(2.0, 2.0)) * inv_native;
	let tc12 = (tc1 + w2 / max(w12, vec2<f32>(1e-5, 1e-5))) * inv_native;

	let nmin = 0.5 * inv_native;
	let nmax = max(nmin, vec2<f32>(1.0, 1.0) - nmin);

	let s_t = taau_tonemap(up_scrub_color(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc0.y), nmin, nmax), 0.0)));
	let s_l = taau_tonemap(up_scrub_color(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc0.x, tc12.y), nmin, nmax), 0.0)));
	let s_c = taau_tonemap(up_scrub_color(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc12.y), nmin, nmax), 0.0)));
	let s_r = taau_tonemap(up_scrub_color(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc3.x, tc12.y), nmin, nmax), 0.0)));
	let s_b = taau_tonemap(up_scrub_color(textureSampleLevel(history_tex, linear_samp, clamp(vec2<f32>(tc12.x, tc3.y), nmin, nmax), 0.0)));

	let wt = w12.x * w0.y;
	let wl = w0.x * w12.y;
	let wc = w12.x * w12.y;
	let wr = w3.x * w12.y;
	let wb = w12.x * w3.y;

	let wsum = max(wt + wl + wc + wr + wb, 1e-5);
	let res = (s_t * wt + s_l * wl + s_c * wc + s_r * wr + s_b * wb) / wsum;
	return vec4<f32>(max(res.rgb, vec3<f32>(0.0, 0.0, 0.0)), clamp(res.a, 0.0, 1.0));
}

@fragment
fn fs_taau(in: TAAUFsOut) -> TAAUOut {
	var out: TAAUOut;
	let scaled_size = u.scaled_inv_alloc.xy;
	let inv_alloc = u.scaled_inv_alloc.zw;
	let uv_min = u.uv_bounds.xy;
	let uv_max = u.uv_bounds.zw;
	let jitter_px = u.jitter_params.xy;
	let max_age = max(u.jitter_params.z, 8.0);
	let min_alpha = clamp(u.jitter_params.w, 0.02, 0.5);

	let has_history = u.flags0.x > 0.5;
	let has_depth = u.flags0.y > 0.5;
	let has_velocity = u.flags0.z > 0.5;
	let has_reactive = u.flags0.w > 0.5;
	let is_rev = u.flags1.x > 0.5;
	let has_reproj = u.flags1.y > 0.5;
	let has_prev_view = u.flags1.z > 0.5;

	let max_idx = max(scaled_size - vec2<f32>(1.0, 1.0), vec2<f32>(0.0, 0.0));
	let sub_px_exact = in.uv * scaled_size + jitter_px;
	let base_texel = clamp(floor(sub_px_exact), vec2<f32>(0.0, 0.0), max_idx);
	let center_depth_uv = clamp((base_texel + vec2<f32>(0.5, 0.5)) * u.depth_map.xy, u.depth_map.zw, u.depth_max_pad.xy);

	// 3x3 depth dilation (closest foreground sample + near/far solid depth range for static-edge-safe
	// disocclusion) + 3x3 YCoCg color statistics + tight sub-pixel sample kernel.
	var best_texel = base_texel;
	var best_d = select(1.0, 0.0, is_rev);
	var near_solid_d = select(1.0, 0.0, is_rev);
	var near_solid_texel = base_texel;
	var far_d = select(0.0, 1.0, is_rev);
	var center_d = best_d;
	var any_sky = false;
	var any_solid = false;
	if (has_depth) {
		center_d = textureSampleLevel(src_depth, nearest_samp, center_depth_uv, 0);
		best_d = center_d;
	}

	var cur_acc = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var cur_wsum: f32 = 0.0;
	var wide_acc = vec4<f32>(0.0, 0.0, 0.0, 0.0);
	var wide_wsum: f32 = 0.0;
	var min_d2: f32 = 1e9;
	var nearest_col_tm = vec4<f32>(0.0, 0.0, 0.0, 1.0);

	var m1 = vec3<f32>(0.0, 0.0, 0.0);
	var m2 = vec3<f32>(0.0, 0.0, 0.0);
	var yc_min = vec3<f32>(1e9, 1e9, 1e9);
	var yc_max = vec3<f32>(-1e9, -1e9, -1e9);

	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			let tx = clamp(base_texel + vec2<f32>(f32(dx), f32(dy)), vec2<f32>(0.0, 0.0), max_idx);
			let tap_uv = clamp((tx + vec2<f32>(0.5, 0.5)) * inv_alloc, uv_min, uv_max);
			let col = up_scrub_color(textureSampleLevel(src_color, nearest_samp, tap_uv, 0.0));
			let col_tm = taau_tonemap(col);
			let yc = taau_rgb_to_ycocg(col_tm.rgb);

			m1 = m1 + yc;
			m2 = m2 + yc * yc;
			yc_min = min(yc_min, yc);
			yc_max = max(yc_max, yc);

			// Tight sub-pixel kernel (R^2 = 0.45) preserves crisp sub-pixel hits with minimal
			// neighbor blur; wide fallback (R^2 = 0.85) covers equidistant midpoints cleanly.
			let d_sub = (tx + vec2<f32>(0.5, 0.5)) - sub_px_exact;
			let d2 = dot(d_sub, d_sub);
			if (d2 < min_d2) {
				min_d2 = d2;
				nearest_col_tm = col_tm;
			}
			let kt = max(0.0, 1.0 - d2 * 2.2222222);
			let wt = kt * kt * kt;
			cur_acc = cur_acc + col_tm * wt;
			cur_wsum = cur_wsum + wt;

			let kw = max(0.0, 1.0 - d2 * 1.1764706);
			let ww = kw * kw * kw;
			wide_acc = wide_acc + col_tm * ww;
			wide_wsum = wide_wsum + ww;

			if (has_depth) {
				let depth_uv = clamp((tx + vec2<f32>(0.5, 0.5)) * u.depth_map.xy, u.depth_map.zw, u.depth_max_pad.xy);
				let sd = textureSampleLevel(src_depth, nearest_samp, depth_uv, 0);
				let tap_sky = select(sd >= 0.9999, sd <= 1e-7, is_rev);
				if (tap_sky) {
					any_sky = true;
				} else {
					if (!any_solid) {
						near_solid_d = sd;
						near_solid_texel = tx;
						far_d = sd;
					} else {
						let closer_solid = select((sd < near_solid_d), sd > near_solid_d, is_rev);
						if (closer_solid) {
							near_solid_d = sd;
							near_solid_texel = tx;
						}
						let farther = select(sd > far_d, sd < far_d, is_rev);
						if (farther) {
							far_d = sd;
						}
					}
					any_solid = true;
				}
				let closer = select((sd < best_d), sd > best_d, is_rev);
				if (closer) {
					best_d = sd;
					best_texel = tx;
				}
			}
		}
	}

	let cur_is_sky = has_depth && select(center_d >= 0.9999, center_d <= 1e-7, is_rev);

	// Compute current linear view depth (clamped to float16-safe 65000) and homogeneous world
	// coordinates so infinite reversed-Z sky points (d=0, w=0) reproject with zero parallax.
	var cur_view_depth: f32 = 0.0;
	var best_world_h = vec4<f32>(0.0, 0.0, 0.0, 1.0);
	var near_solid_world = vec3<f32>(0.0, 0.0, 0.0);
	var far_world_pos = vec3<f32>(0.0, 0.0, 0.0);
	let center_screen_uv = clamp((base_texel + vec2<f32>(0.5, 0.5) - jitter_px) / scaled_size, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	let best_screen_uv = clamp((best_texel + vec2<f32>(0.5, 0.5) - jitter_px) / scaled_size, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
	if (has_depth && has_reproj) {
		best_world_h = taau_unproject_h(best_screen_uv, best_d);
		if (!cur_is_sky) {
			let center_world = taau_world_from_h(taau_unproject_h(center_screen_uv, center_d));
			let cv = (u.cur_view * vec4<f32>(center_world, 1.0)).xyz;
			cur_view_depth = clamp(-cv.z, 1e-4, 65000.0);
		}
		if (any_solid) {
			let near_screen_uv = clamp((near_solid_texel + vec2<f32>(0.5, 0.5) - jitter_px) / scaled_size, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
			near_solid_world = taau_world_from_h(taau_unproject_h(near_screen_uv, near_solid_d));
			far_world_pos = taau_world_from_h(taau_unproject_h(center_screen_uv, far_d));
		}
	}
	let sky_flag = select(0.0, 1.0, cur_is_sky);

	// Cold-start / ResetHistory path: seed native history using 12-tap EASU.
	if (!has_history) {
		out.color = up_eval_easu(in.uv, scaled_size, inv_alloc, uv_min, uv_max, jitter_px);
		out.meta = vec4<f32>(cur_view_depth, 1.0, center_d, sky_flag);
		return out;
	}

	// Resolve current sub-pixel tone-compressed sample.
	var cur_tm = nearest_col_tm;
	if (cur_wsum > 1e-4) {
		cur_tm = cur_acc / cur_wsum;
	} else if (wide_wsum > 1e-4) {
		cur_tm = wide_acc / wide_wsum;
	}

	// Resolve 2D screen-space velocity (currUV - prevUV) at the depth-dilated closest texel.
	var vel = vec2<f32>(0.0, 0.0);
	var reproj_ok = true;
	if (has_velocity) {
		var vel_uv = clamp(best_screen_uv * u.vel_map.xy, u.vel_map.zw, u.vel_max_flags.xy);
		if (u.vel_max_flags.z > 0.5) {
			vel_uv = clamp((best_texel + vec2<f32>(0.5, 0.5)) * u.vel_map.xy, u.vel_map.zw, u.vel_max_flags.xy);
		}
		let raw_vel = textureSampleLevel(velocity_tex, nearest_samp, vel_uv, 0.0).xy;
		vel = vec2<f32>(
			select(0.0, raw_vel.x, raw_vel.x > -10.0 && raw_vel.x < 10.0),
			select(0.0, raw_vel.y, raw_vel.y > -10.0 && raw_vel.y < 10.0),
		);
	} else if (has_depth && has_reproj) {
		let prev_clip = u.prev_view_proj * best_world_h;
		if (prev_clip.w > 1e-5) {
			let prev_ndc = prev_clip.xyz / prev_clip.w;
			let prev_screen = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
			vel = best_screen_uv - prev_screen;
		} else {
			reproj_ok = false;
		}
	}

	let prev_uv = in.uv - vel;
	if (!reproj_ok || prev_uv.x < 0.0 || prev_uv.x > 1.0 || prev_uv.y < 0.0 || prev_uv.y > 1.0) {
		out.color = up_eval_easu(in.uv, scaled_size, inv_alloc, uv_min, uv_max, jitter_px);
		out.meta = vec4<f32>(cur_view_depth, 1.0, center_d, sky_flag);
		return out;
	}

	// Sample previous native metadata for depth disocclusion and per-pixel convergence age.
	let prev_meta = textureSampleLevel(prev_meta_tex, nearest_samp, prev_uv, 0.0);
	let prev_depth = prev_meta.r;
	let prev_age = clamp(prev_meta.g, 0.0, max_age);
	let prev_ndc_d = prev_meta.b;
	let prev_is_sky = prev_meta.a > 0.5;

	// Range-based depth disocclusion: compare prev_depth against the 3x3 sub-res depth range
	// [lo_z, hi_z] so static silhouette edges keep accumulating across jitter phases while
	// genuinely uncovered pixels behind moving objects reject stale history immediately.
	var disoccluded = prev_age < 0.5;
	if (!disoccluded && has_depth) {
		if (!any_solid && !prev_is_sky) {
			disoccluded = true;
		} else if (!any_sky && prev_is_sky) {
			disoccluded = true;
		} else if (any_solid && !prev_is_sky) {
			if (has_reproj && has_prev_view && prev_depth > 1e-4) {
				let pv_near = (u.prev_view * vec4<f32>(near_solid_world, 1.0)).xyz;
				let pv_far = (u.prev_view * vec4<f32>(far_world_pos, 1.0)).xyz;
				let z_near = clamp(-pv_near.z, 1e-4, 65000.0);
				let z_far = clamp(-pv_far.z, 1e-4, 65000.0);
				let lo_z = min(z_near, z_far);
				let hi_z = max(z_near, z_far);
				let dist_z = max(0.0, max(lo_z - prev_depth, prev_depth - hi_z));
				let rel_dz = dist_z / max(lo_z, 0.1);
				if (rel_dz > 0.12) {
					disoccluded = true;
				}
			} else if (!has_reproj) {
				let lo_d = min(near_solid_d, far_d);
				let hi_d = max(near_solid_d, far_d);
				let dist_d = max(0.0, max(lo_d - prev_ndc_d, prev_ndc_d - hi_d));
				if (dist_d > 0.05) {
					disoccluded = true;
				}
			}
		}
	}

	// Optional reactive mask (particles / animated overlays).
	var reactive: f32 = 0.0;
	if (has_reactive) {
		var react_uv = clamp(in.uv * u.react_map.xy, u.react_map.zw, u.react_max_pad.xy);
		if (u.vel_max_flags.w > 0.5) {
			react_uv = clamp(sub_px_exact * u.react_map.xy, u.react_map.zw, u.react_max_pad.xy);
		}
		reactive = clamp(textureSampleLevel(reactive_tex, linear_samp, react_uv, 0.0).r, 0.0, 1.0);
	}

	if (disoccluded || reactive >= 0.999) {
		out.color = up_eval_easu(in.uv, scaled_size, inv_alloc, uv_min, uv_max, jitter_px);
		out.meta = vec4<f32>(cur_view_depth, 1.0, center_d, sky_flag);
		return out;
	}

	// 5-tap Catmull-Rom bicubic history resample in tone-compressed space.
	let hist_tm = taau_sample_history_catmull_rom(prev_uv);

	// 3x3 YCoCg variance clipping (motion-adaptive gamma: tighter under motion to stop ghosting,
	// wider within [yc_min, yc_max] when static so thin high-contrast sub-pixel features converge).
	let vel_px = length(vel * u.native_inv_native.xy);
	let motion_t = clamp(vel_px * 0.25, 0.0, 1.0);
	let gamma = mix(3.0, 1.0, motion_t);

	let mean = m1 * (1.0 / 9.0);
	let variance = max(m2 * (1.0 / 9.0) - mean * mean, vec3<f32>(0.0, 0.0, 0.0));
	let sigma = sqrt(variance) * gamma;
	let clip_lo = max(yc_min, mean - sigma);
	let clip_hi = max(clip_lo, min(yc_max, mean + sigma));

	let hist_yc = taau_rgb_to_ycocg(hist_tm.rgb);
	let clipped_yc = taau_clip_aabb(clip_lo, clip_hi, hist_yc);
	let clipped_hist_rgb = taau_ycocg_to_rgb(clipped_yc);

	// Sub-pixel hit confidence: frames whose jittered sub-res texel center lands directly on
	// this native pixel contribute strongly; distant samples contribute weakly so converged
	// native-resolution detail is not smeared.
	let hit_t = clamp(1.0 - min_d2 * 3.2, 0.0, 1.0);
	let subpixel_conf = max(hit_t * hit_t, 0.03);
	let next_age = min(prev_age + subpixel_conf, max_age);

	// Adaptive blend factor: converges rapidly on fresh/disoccluded pixels, respects motion and reactive mask.
	var alpha = clamp(subpixel_conf / max(next_age, 1.0), min_alpha * subpixel_conf, 1.0);
	// Under noticeable motion, increase minimum blend so reprojected Catmull-Rom resampling never trails.
	alpha = max(alpha, mix(0.0, 0.2, motion_t) * max(subpixel_conf, 0.35));
	// Reactive mask overrides temporal persistence proportionally.
	alpha = clamp(mix(alpha, 1.0, reactive), 0.01, 1.0);
	let final_age = mix(next_age, 1.0, reactive);

	let blended_tm = vec4<f32>(
		mix(clipped_hist_rgb, cur_tm.rgb, alpha),
		mix(hist_tm.a, cur_tm.a, alpha),
	);
	out.color = taau_inv_tonemap(blended_tm);
	out.meta = vec4<f32>(cur_view_depth, final_age, center_d, sky_flag);
	return out;
}
`

type taauShaderCache struct {
	once sync.Once
	err  error
	easu *gpu.ShaderModule
	rcas *gpu.ShaderModule
	taau *gpu.ShaderModule
}

var taauShaders taauShaderCache

func getTAAUShaders() (*gpu.ShaderModule, *gpu.ShaderModule, *gpu.ShaderModule, error) {
	taauShaders.once.Do(func() {
		var err error
		if taauShaders.easu, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.upscale.easu",
			Source: easuWGSL,
		}); err != nil {
			taauShaders.err = fmt.Errorf("render3d: compile EASU shader: %w", err)
			return
		}
		if taauShaders.rcas, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.upscale.rcas",
			Source: rcasWGSL,
		}); err != nil {
			taauShaders.err = fmt.Errorf("render3d: compile RCAS shader: %w", err)
			return
		}
		if taauShaders.taau, err = gpu.CompileShader(gpu.ShaderDesc{
			Label:  "render3d.upscale.taau",
			Source: taauWGSL,
		}); err != nil {
			taauShaders.err = fmt.Errorf("render3d: compile TAAU shader: %w", err)
			return
		}
	})
	if taauShaders.err != nil {
		return nil, nil, nil, taauShaders.err
	}
	return taauShaders.easu, taauShaders.rcas, taauShaders.taau, nil
}

type taauTargets struct {
	scope       *core.Scope
	width       uint32
	height      uint32
	hasTemporal bool
	hasEASUOut  bool
	history     [2]*gpu.Texture
	meta        [2]*gpu.Texture
	easuOut     *gpu.Texture
	rcasHistBG  [2]*gpu.BindGroup
	rcasEASUBG  *gpu.BindGroup
	tracked     trackedResourceSet
	bytes       uint64
}

func (tg *taauTargets) closeAll() {
	if tg == nil {
		return
	}
	_ = postCloseAll(
		tg.rcasHistBG[0], tg.rcasHistBG[1], tg.rcasEASUBG,
		tg.history[0], tg.history[1],
		tg.meta[0], tg.meta[1],
		tg.easuOut,
	)
	tg.rcasHistBG = [2]*gpu.BindGroup{}
	tg.rcasEASUBG = nil
	tg.history = [2]*gpu.Texture{}
	tg.meta = [2]*gpu.Texture{}
	tg.easuOut = nil
	tg.hasTemporal = false
	tg.hasEASUOut = false
	tg.bytes = 0
	tg.tracked.release()
	disposeScope(tg.scope)
	tg.scope = nil
}

type taauRetiredRing struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

type taauRetiredBG struct {
	scope *core.Scope
	group *gpu.BindGroup
}

type taauPipeEntry struct {
	format gpu.TextureFormat
	pipe   *gpu.Pipeline
}

type taauEASUBGEntry struct {
	src   *gpu.Texture
	epoch uint32
	scope *core.Scope
	group *gpu.BindGroup
}

type taauTemporalBGEntry struct {
	readIdx  int
	color    *gpu.Texture
	depth    *gpu.Texture
	velocity *gpu.Texture
	reactive *gpu.Texture
	epoch    uint32
	scope    *core.Scope
	group    *gpu.BindGroup
}

type taauUpscaler struct {
	baseScope *core.Scope
	dev       *gpu.Device
	label     string

	easuMod *gpu.ShaderModule
	rcasMod *gpu.ShaderModule
	taauMod *gpu.ShaderModule

	linearSamp    *gpu.Sampler
	nearestSamp   *gpu.Sampler
	fallbackDepth *gpu.Texture
	fallbackZero  *gpu.Texture

	uniLayout  *gpu.BindGroupLayout
	easuLayout *gpu.BindGroupLayout
	rcasLayout *gpu.BindGroupLayout
	taauLayout *gpu.BindGroupLayout

	taauPipe  *gpu.Pipeline
	easuPipes []taauPipeEntry
	rcasPipes []taauPipeEntry

	baseTracked trackedResourceSet

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringGroup    *gpu.BindGroup
	ringTrackID  uint64
	ringStride   uint64
	ringCap      int
	ringCursor   int
	ringEpoch    uint32
	ringShadow   []byte
	ringUploaded []bool

	targets *taauTargets

	easuCache []taauEASUBGEntry
	taauCache []taauTemporalBGEntry

	retiredRings   []taauRetiredRing
	retiredTargets []*taauTargets
	retiredBGs     []taauRetiredBG

	historyIdx    int
	historyValid  bool
	hasPrevCamera bool
	prevView      math3d.Mat4
	prevViewProj  math3d.Mat4

	taauAtt    [2]gpu.ColorAttachment
	singleAtt  [1]gpu.ColorAttachment
	dynOff     [1]uint32
	uniScratch [taauMaxUniformSize]byte
	easuLabel  string
	taauLabel  string
	rcasLabel  string
}

func newTAAUUpscaler(parentScope *core.Scope, dev *gpu.Device, label string) (*taauUpscaler, error) {
	easuMod, rcasMod, taauMod, err := getTAAUShaders()
	if err != nil {
		return nil, err
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((taauMaxUniformSize + align - 1) / align) * align

	uScope := ownedChildScope(parentScope)
	u := &taauUpscaler{
		baseScope:  uScope,
		dev:        dev,
		label:      label,
		easuMod:    easuMod,
		rcasMod:    rcasMod,
		taauMod:    taauMod,
		ringStride: stride,
		easuLabel:  label + ".easu",
		taauLabel:  label + ".taau",
		rcasLabel:  label + ".rcas",
	}

	var initErr error
	runInScope(uScope, func() {
		if u.linearSamp, initErr = dev.CreateSampler(uScope, gpu.SamplerDesc{
			Label:        label + ".up.linear",
			MinFilter:    gpu.FilterLinear,
			MagFilter:    gpu.FilterLinear,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     true,
		}); initErr != nil {
			return
		}
		if u.nearestSamp, initErr = dev.CreateSampler(uScope, gpu.SamplerDesc{
			Label:        label + ".up.nearest",
			MinFilter:    gpu.FilterNearest,
			MagFilter:    gpu.FilterNearest,
			MipmapFilter: gpu.FilterNearest,
			AddressU:     gpu.AddressClampToEdge,
			AddressV:     gpu.AddressClampToEdge,
			AddressW:     gpu.AddressClampToEdge,
			Retained:     true,
		}); initErr != nil {
			return
		}

		if u.fallbackZero, initErr = dev.CreateTexture(uScope, gpu.TextureDesc{
			Label:     label + ".up.fallback_zero",
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
			Retained:  true,
		}); initErr != nil {
			return
		}
		var zeroPx [4]byte
		dev.WriteTextureMip(u.fallbackZero, 0, 0, zeroPx[:], 4)
		u.baseTracked.add(uScope, GPUResource{
			Label:  label + ".up.fallback_zero",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  taauResourceOwner,
		})

		if u.fallbackDepth, initErr = dev.CreateTexture(uScope, gpu.TextureDesc{
			Label:     label + ".up.fallback_depth",
			Width:     1,
			Height:    1,
			MipLevels: 1,
			Format:    gpu.FormatDepth24Plus,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
			Retained:  true,
		}); initErr != nil {
			return
		}
		u.baseTracked.add(uScope, GPUResource{
			Label:  label + ".up.fallback_depth",
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatDepth24Plus.ByteSize(1, 1),
			Format: gpu.FormatDepth24Plus.String(),
			Owner:  taauResourceOwner,
		})

		if u.uniLayout, initErr = dev.CreateBindGroupLayoutDesc(uScope, gpu.BindGroupLayoutDesc{
			Label: label + ".up.uni_layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageFragment,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		}); initErr != nil {
			return
		}
		if u.easuLayout, initErr = dev.CreateBindGroupLayoutDesc(uScope, gpu.BindGroupLayoutDesc{
			Label: label + ".up.easu_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}
		if u.rcasLayout, initErr = dev.CreateBindGroupLayoutDesc(uScope, gpu.BindGroupLayoutDesc{
			Label: label + ".up.rcas_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}
		if u.taauLayout, initErr = dev.CreateBindGroupLayoutDesc(uScope, gpu.BindGroupLayoutDesc{
			Label: label + ".up.taau_layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				{Binding: 7, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			},
		}); initErr != nil {
			return
		}

		// The accumulation pass writes the color and its history at once. On a device with one color target runTAAU refuses, and EASU, which shares this upscaler, still runs.
		if dev.Limits().MaxColorAttachments >= taauColorTargets {
			if u.taauPipe, initErr = dev.CreatePipeline(uScope, gpu.PipelineDesc{
				Label:    label + ".up.taau_pipe",
				Vertex:   gpu.ShaderStage{Module: taauMod, EntryPoint: "vs_upscale_fs"},
				Fragment: gpu.ShaderStage{Module: taauMod, EntryPoint: "fs_taau"},
				Layouts:  []*gpu.BindGroupLayout{u.uniLayout, u.taauLayout},
				Primitive: gpu.PrimitiveState{
					Topology:  gpu.TopologyTriangleList,
					FrontFace: gpu.FrontCCW,
					CullMode:  gpu.CullNone,
				},
				Targets: []gpu.ColorTargetState{
					{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
					{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
				},
				Retained: true,
			}); initErr != nil {
				return
			}
			u.baseTracked.addPipeline(uScope, label+".up.taau_pipe", taauResourceOwner)
		}
	})
	if initErr != nil {
		_ = u.close()
		return nil, initErr
	}
	if err := u.allocateRing(taauInitialRingCap); err != nil {
		_ = u.close()
		return nil, err
	}
	return u, nil
}

func (u *taauUpscaler) allocateRing(capacity int) error {
	size := uint64(capacity) * u.ringStride
	ringScope := ownedChildScope(u.baseScope)
	var (
		buf     *gpu.Buffer
		grp     *gpu.BindGroup
		trackID uint64
		err     error
	)
	runInScope(ringScope, func() {
		buf, err = u.dev.CreateBuffer(ringScope, gpu.BufferDesc{
			Label:    u.label + ".up.uniform_ring",
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: true,
		})
		if err != nil {
			return
		}
		grp, err = u.dev.CreateBindGroupDesc(ringScope, gpu.BindGroupDesc{
			Label:  u.label + ".up.uniform_ring.bg",
			Layout: u.uniLayout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  buf,
				Offset:  0,
				Size:    taauMaxUniformSize,
			}},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
			return
		}
		trackID = trackGPUResource(ringScope, GPUResource{
			Label: u.label + ".up.uniform_ring",
			Kind:  GPUResourceBuffer,
			Bytes: size,
			Owner: taauResourceOwner,
		})
	})
	if err != nil {
		disposeScope(ringScope)
		return err
	}
	if u.ringBuf != nil {
		u.retiredRings = append(u.retiredRings, taauRetiredRing{
			scope:   u.ringScope,
			buf:     u.ringBuf,
			group:   u.ringGroup,
			trackID: u.ringTrackID,
		})
	}
	u.ringScope = ringScope
	u.ringBuf = buf
	u.ringGroup = grp
	u.ringTrackID = trackID
	u.ringCap = capacity
	u.ringCursor = 0
	u.ringEpoch = u.dev.Epoch()
	u.ringShadow = make([]byte, size)
	u.ringUploaded = make([]bool, capacity)
	return nil
}

func (u *taauUpscaler) allocUniformSlot(data []byte) (*gpu.BindGroup, uint32, error) {
	if epoch := u.dev.Epoch(); epoch != u.ringEpoch {
		clear(u.ringUploaded)
		u.ringEpoch = epoch
		u.historyValid = false
		u.hasPrevCamera = false
	}
	if u.ringBuf == nil || !u.ringBuf.Valid() || u.ringGroup == nil || !u.ringGroup.Valid() || u.ringCursor+1 > u.ringCap {
		nextCap := max(u.ringCap*2, taauInitialRingCap)
		if u.ringBuf == nil || !u.ringBuf.Valid() || u.ringGroup == nil || !u.ringGroup.Valid() {
			nextCap = max(u.ringCap, taauInitialRingCap)
		}
		if err := u.allocateRing(nextCap); err != nil {
			return nil, 0, err
		}
	}
	slot := u.ringCursor
	u.ringCursor++

	off := uint64(slot) * u.ringStride
	dst := u.ringShadow[off : off+uint64(len(data))]
	if !u.ringUploaded[slot] || !bytes.Equal(dst, data) {
		copy(dst, data)
		u.ringUploaded[slot] = true
		u.dev.WriteBuffer(u.ringBuf, off, dst)
	}
	return u.ringGroup, uint32(off), nil
}

func (u *taauUpscaler) ensureTargets(nativeW, nativeH uint32, needTemporal, needEASUOut bool) error {
	if !needTemporal && !needEASUOut {
		return nil
	}
	if u.targets != nil && u.targets.width == nativeW && u.targets.height == nativeH {
		temporalOK := !needTemporal || (u.targets.hasTemporal &&
			u.targets.history[0].Valid() && u.targets.history[1].Valid() &&
			u.targets.meta[0].Valid() && u.targets.meta[1].Valid() &&
			u.targets.rcasHistBG[0].Valid() && u.targets.rcasHistBG[1].Valid())
		easuOK := !needEASUOut || (u.targets.hasEASUOut && u.targets.easuOut.Valid() && u.targets.rcasEASUBG.Valid())
		if temporalOK && easuOK {
			return nil
		}
		// Keep existing capabilities if upgrading in-place at same size.
		needTemporal = needTemporal || u.targets.hasTemporal
		needEASUOut = needEASUOut || u.targets.hasEASUOut
	}

	tScope := ownedChildScope(u.baseScope)
	tg := &taauTargets{
		scope:  tScope,
		width:  nativeW,
		height: nativeH,
	}
	var err error
	runInScope(tScope, func() {
		makeTex := func(suffix string) (*gpu.Texture, error) {
			tex, err := u.dev.CreateTexture(tScope, gpu.TextureDesc{
				Label:     u.label + ".up." + suffix,
				Width:     nativeW,
				Height:    nativeH,
				MipLevels: 1,
				Format:    gpu.FormatRGBA16Float,
				Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
				Retained:  true,
			})
			if err != nil {
				return nil, err
			}
			b := gpu.FormatRGBA16Float.ByteSize(nativeW, nativeH)
			tg.tracked.add(tScope, GPUResource{
				Label:  u.label + ".up." + suffix,
				Kind:   GPUResourceTexture,
				Bytes:  b,
				Format: gpu.FormatRGBA16Float.String(),
				Owner:  taauResourceOwner,
			})
			tg.bytes += b
			return tex, nil
		}
		if needTemporal {
			for i := range 2 {
				if tg.history[i], err = makeTex(fmt.Sprintf("history_%d", i)); err != nil {
					return
				}
				if tg.meta[i], err = makeTex(fmt.Sprintf("meta_%d", i)); err != nil {
					return
				}
				if tg.rcasHistBG[i], err = u.dev.CreateBindGroupDesc(tScope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.up.rcas_hist_%d", u.label, i),
					Layout: u.rcasLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Texture: tg.history[i]},
						{Binding: 1, Sampler: u.nearestSamp},
					},
				}); err != nil {
					return
				}
			}
			tg.hasTemporal = true
		}
		if needEASUOut {
			if tg.easuOut, err = makeTex("easu_out"); err != nil {
				return
			}
			if tg.rcasEASUBG, err = u.dev.CreateBindGroupDesc(tScope, gpu.BindGroupDesc{
				Label:  u.label + ".up.rcas_easu",
				Layout: u.rcasLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: tg.easuOut},
					{Binding: 1, Sampler: u.nearestSamp},
				},
			}); err != nil {
				return
			}
			tg.hasEASUOut = true
		}
	})
	if err != nil {
		tg.closeAll()
		return err
	}

	if u.targets != nil {
		u.retiredTargets = append(u.retiredTargets, u.targets)
	}
	u.retireCaches()
	u.targets = tg
	u.historyValid = false
	u.hasPrevCamera = false
	u.historyIdx = 0
	return nil
}

func (u *taauUpscaler) retireCaches() {
	for i := range u.easuCache {
		u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: u.easuCache[i].scope, group: u.easuCache[i].group})
	}
	u.easuCache = u.easuCache[:0]
	for i := range u.taauCache {
		u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: u.taauCache[i].scope, group: u.taauCache[i].group})
	}
	u.taauCache = u.taauCache[:0]
}

func (u *taauUpscaler) getEASUPipeline(format gpu.TextureFormat) (*gpu.Pipeline, error) {
	replaceIdx := -1
	for i := range u.easuPipes {
		if u.easuPipes[i].format == format {
			if u.easuPipes[i].pipe.Valid() {
				return u.easuPipes[i].pipe, nil
			}
			replaceIdx = i
			break
		}
	}
	var pipe *gpu.Pipeline
	var err error
	pipeLabel := u.label + ".up.easu_pipe." + format.String()
	runInScope(u.baseScope, func() {
		pipe, err = u.dev.CreatePipeline(u.baseScope, gpu.PipelineDesc{
			Label:    pipeLabel,
			Vertex:   gpu.ShaderStage{Module: u.easuMod, EntryPoint: "vs_upscale_fs"},
			Fragment: gpu.ShaderStage{Module: u.easuMod, EntryPoint: "fs_easu"},
			Layouts:  []*gpu.BindGroupLayout{u.uniLayout, u.easuLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:  []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
			Retained: true,
		})
		if err == nil {
			u.baseTracked.addPipeline(u.baseScope, pipeLabel, taauResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	if replaceIdx >= 0 {
		u.easuPipes[replaceIdx].pipe = pipe
	} else {
		u.easuPipes = append(u.easuPipes, taauPipeEntry{format: format, pipe: pipe})
	}
	return pipe, nil
}

func (u *taauUpscaler) getRCASPipeline(format gpu.TextureFormat) (*gpu.Pipeline, error) {
	replaceIdx := -1
	for i := range u.rcasPipes {
		if u.rcasPipes[i].format == format {
			if u.rcasPipes[i].pipe.Valid() {
				return u.rcasPipes[i].pipe, nil
			}
			replaceIdx = i
			break
		}
	}
	var pipe *gpu.Pipeline
	var err error
	pipeLabel := u.label + ".up.rcas_pipe." + format.String()
	runInScope(u.baseScope, func() {
		pipe, err = u.dev.CreatePipeline(u.baseScope, gpu.PipelineDesc{
			Label:    pipeLabel,
			Vertex:   gpu.ShaderStage{Module: u.rcasMod, EntryPoint: "vs_upscale_fs"},
			Fragment: gpu.ShaderStage{Module: u.rcasMod, EntryPoint: "fs_rcas"},
			Layouts:  []*gpu.BindGroupLayout{u.uniLayout, u.rcasLayout},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			Targets:  []gpu.ColorTargetState{{Format: format, WriteMask: gpu.ColorWriteAll}},
			Retained: true,
		})
		if err == nil {
			u.baseTracked.addPipeline(u.baseScope, pipeLabel, taauResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	if replaceIdx >= 0 {
		u.rcasPipes[replaceIdx].pipe = pipe
	} else {
		u.rcasPipes = append(u.rcasPipes, taauPipeEntry{format: format, pipe: pipe})
	}
	return pipe, nil
}

func (u *taauUpscaler) getEASUBG(src *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := u.dev.Epoch()
	hit := -1
	w := 0
	for i := range u.easuCache {
		e := u.easuCache[i]
		if e.epoch != epoch || !e.group.Valid() || !e.src.Valid() {
			u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: e.scope, group: e.group})
			continue
		}
		u.easuCache[w] = e
		if e.src == src {
			hit = w
		}
		w++
	}
	u.easuCache = u.easuCache[:w]
	if hit >= 0 {
		e := u.easuCache[hit]
		if hit != len(u.easuCache)-1 {
			copy(u.easuCache[hit:], u.easuCache[hit+1:])
			u.easuCache[len(u.easuCache)-1] = e
		}
		return e.group, nil
	}

	bgScope := ownedChildScope(u.baseScope)
	var bg *gpu.BindGroup
	var err error
	runInScope(bgScope, func() {
		bg, err = u.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  u.label + ".up.easu_bg",
			Layout: u.easuLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: src},
				{Binding: 1, Sampler: u.nearestSamp},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(u.easuCache) >= taauMaxBGCache {
		evicted := u.easuCache[0]
		copy(u.easuCache, u.easuCache[1:])
		u.easuCache = u.easuCache[:len(u.easuCache)-1]
		u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: evicted.scope, group: evicted.group})
	}
	u.easuCache = append(u.easuCache, taauEASUBGEntry{
		src:   src,
		epoch: epoch,
		scope: bgScope,
		group: bg,
	})
	return bg, nil
}

func (u *taauUpscaler) getTAAUBG(readIdx int, color, depth, velocity, reactive *gpu.Texture) (*gpu.BindGroup, error) {
	epoch := u.dev.Epoch()
	hit := -1
	w := 0
	for i := range u.taauCache {
		e := u.taauCache[i]
		if e.epoch != epoch || !e.group.Valid() || !e.color.Valid() || !e.depth.Valid() || !e.velocity.Valid() || !e.reactive.Valid() {
			u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: e.scope, group: e.group})
			continue
		}
		u.taauCache[w] = e
		if e.readIdx == readIdx && e.color == color && e.depth == depth && e.velocity == velocity && e.reactive == reactive {
			hit = w
		}
		w++
	}
	u.taauCache = u.taauCache[:w]
	if hit >= 0 {
		e := u.taauCache[hit]
		if hit != len(u.taauCache)-1 {
			copy(u.taauCache[hit:], u.taauCache[hit+1:])
			u.taauCache[len(u.taauCache)-1] = e
		}
		return e.group, nil
	}

	bgScope := ownedChildScope(u.baseScope)
	var bg *gpu.BindGroup
	var err error
	runInScope(bgScope, func() {
		bg, err = u.dev.CreateBindGroupDesc(bgScope, gpu.BindGroupDesc{
			Label:  u.label + ".up.taau_bg",
			Layout: u.taauLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: color},
				{Binding: 1, Texture: depth},
				{Binding: 2, Texture: u.targets.history[readIdx]},
				{Binding: 3, Texture: u.targets.meta[readIdx]},
				{Binding: 4, Texture: velocity},
				{Binding: 5, Texture: reactive},
				{Binding: 6, Sampler: u.linearSamp},
				{Binding: 7, Sampler: u.nearestSamp},
			},
		})
	})
	if err != nil {
		disposeScope(bgScope)
		return nil, err
	}
	if len(u.taauCache) >= taauMaxBGCache {
		evicted := u.taauCache[0]
		copy(u.taauCache, u.taauCache[1:])
		u.taauCache = u.taauCache[:len(u.taauCache)-1]
		u.retiredBGs = append(u.retiredBGs, taauRetiredBG{scope: evicted.scope, group: evicted.group})
	}
	u.taauCache = append(u.taauCache, taauTemporalBGEntry{
		readIdx:  readIdx,
		color:    color,
		depth:    depth,
		velocity: velocity,
		reactive: reactive,
		epoch:    epoch,
		scope:    bgScope,
		group:    bg,
	})
	return bg, nil
}

func (u *taauUpscaler) resetHistory() {
	if u == nil {
		return
	}
	u.historyValid = false
	u.hasPrevCamera = false
}

func (u *taauUpscaler) beginFrame() {
	if u == nil {
		return
	}
	u.ringCursor = 0
	u.flushRetired()
}

func (u *taauUpscaler) flushRetired() {
	for i := range u.retiredBGs {
		if u.retiredBGs[i].group != nil {
			_ = u.retiredBGs[i].group.Close()
		}
		disposeScope(u.retiredBGs[i].scope)
		u.retiredBGs[i] = taauRetiredBG{}
	}
	u.retiredBGs = u.retiredBGs[:0]

	for i := range u.retiredRings {
		r := u.retiredRings[i]
		if r.group != nil {
			_ = r.group.Close()
		}
		if r.buf != nil {
			_ = r.buf.Close()
		}
		untrackGPUResource(r.trackID)
		disposeScope(r.scope)
		u.retiredRings[i] = taauRetiredRing{}
	}
	u.retiredRings = u.retiredRings[:0]

	for i := range u.retiredTargets {
		u.retiredTargets[i].closeAll()
		u.retiredTargets[i] = nil
	}
	u.retiredTargets = u.retiredTargets[:0]
}

func (u *taauUpscaler) byteSize() uint64 {
	if u == nil {
		return 0
	}
	var total uint64
	if u.fallbackZero != nil && u.fallbackZero.Valid() {
		total += gpu.FormatRGBA8Unorm.ByteSize(1, 1)
	}
	if u.fallbackDepth != nil && u.fallbackDepth.Valid() {
		total += gpu.FormatDepth24Plus.ByteSize(1, 1)
	}
	if u.targets != nil {
		total += u.targets.bytes
	}
	return total
}

func (u *taauUpscaler) close() error {
	if u == nil {
		return nil
	}
	u.retireCaches()
	u.flushRetired()
	if u.targets != nil {
		u.targets.closeAll()
		u.targets = nil
	}
	var first error
	if u.ringGroup != nil {
		first = u.ringGroup.Close()
		u.ringGroup = nil
	}
	if u.ringBuf != nil {
		if err := u.ringBuf.Close(); err != nil && first == nil {
			first = err
		}
		u.ringBuf = nil
	}
	untrackGPUResource(u.ringTrackID)
	u.ringTrackID = 0
	disposeScope(u.ringScope)
	u.ringScope = nil

	for i := range u.easuPipes {
		if u.easuPipes[i].pipe != nil {
			if err := u.easuPipes[i].pipe.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	u.easuPipes = nil
	for i := range u.rcasPipes {
		if u.rcasPipes[i].pipe != nil {
			if err := u.rcasPipes[i].pipe.Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	u.rcasPipes = nil

	for _, c := range []interface{ Close() error }{
		u.taauPipe,
		u.taauLayout,
		u.rcasLayout,
		u.easuLayout,
		u.uniLayout,
		u.fallbackDepth,
		u.fallbackZero,
		u.nearestSamp,
		u.linearSamp,
	} {
		if c == nil {
			continue
		}
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	u.taauPipe = nil
	u.taauLayout = nil
	u.rcasLayout = nil
	u.easuLayout = nil
	u.uniLayout = nil
	u.fallbackDepth = nil
	u.fallbackZero = nil
	u.nearestSamp = nil
	u.linearSamp = nil
	u.baseTracked.release()
	disposeScope(u.baseScope)
	u.baseScope = nil
	return first
}

func (t *DynamicResolutionTarget) ensureUpscaler() (*taauUpscaler, error) {
	if !t.Valid() {
		if t != nil && t.dev != nil && t.dev.IsLost() {
			return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
		}
		return nil, fmt.Errorf("%w: dynamic resolution target is closed or invalid", ErrInvalidDynamicResolution)
	}
	if t.upscaler != nil {
		return t.upscaler, nil
	}
	u, err := newTAAUUpscaler(t.baseScope, t.dev, t.label)
	if err != nil {
		return nil, err
	}
	t.upscaler = u
	return u, nil
}

func taauPutFloat32(dst []byte, off int, v float32) {
	binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(v))
}

func taauPutMat4(dst []byte, off int, m math3d.Mat4) {
	for i, f := range m {
		binary.LittleEndian.PutUint32(dst[off+i*4:], math.Float32bits(f))
	}
}

func taauMat4Finite(m math3d.Mat4) bool {
	for _, f := range m {
		if !dynResFinite32(f) {
			return false
		}
	}
	return true
}

func (t *DynamicResolutionTarget) activeScaledDims(nativeW, nativeH int) (scaledW, scaledH int) {
	scaledW, scaledH = t.lastScaledW, t.lastScaledH
	if scaledW <= 0 || scaledH <= 0 {
		scaledW, scaledH = t.scaler.ScaledSize(nativeW, nativeH)
	}
	if scaledW > t.allocW {
		scaledW = t.allocW
	}
	if scaledH > t.allocH {
		scaledH = t.allocH
	}
	return scaledW, scaledH
}

func (t *DynamicResolutionTarget) upscaleEASUIntoPass(pass *gpu.RenderPass, nativeW, nativeH int) error {
	if !t.Valid() {
		if t != nil && t.dev != nil && t.dev.IsLost() {
			return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
		}
		return fmt.Errorf("%w: dynamic resolution target is closed or invalid", ErrInvalidDynamicResolution)
	}
	if t.rt == nil || !t.rt.Valid() || t.allocW <= 0 || t.allocH <= 0 {
		return fmt.Errorf("%w: Begin3D must be called before UpscaleIntoPass", ErrInvalidDynamicResolution)
	}
	if nativeW <= 0 || nativeH <= 0 {
		return fmt.Errorf("%w: native dimensions %dx%d must be positive", ErrInvalidDynamicResolution, nativeW, nativeH)
	}
	u, err := t.ensureUpscaler()
	if err != nil {
		return err
	}
	pipe, err := u.getEASUPipeline(t.outputFormat)
	if err != nil {
		return err
	}
	bg, err := u.getEASUBG(t.rt.Color)
	if err != nil {
		return err
	}
	scaledW, scaledH := t.activeScaledDims(nativeW, nativeH)
	ringBG, off, err := u.stageEASUUniform(scaledW, scaledH, t.allocW, t.allocH, 0, 0)
	if err != nil {
		return err
	}
	u.dynOff[0] = off
	pass.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
	pass.SetScissor(0, 0, int32(nativeW), int32(nativeH))
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, ringBG, u.dynOff[:]...)
	pass.SetBindGroup(1, bg)
	pass.Draw(3, 0)
	return nil
}

func (u *taauUpscaler) stageEASUUniform(scaledW, scaledH, allocW, allocH int, jitterX, jitterY float32) (*gpu.BindGroup, uint32, error) {
	invAllocW := 1.0 / float32(allocW)
	invAllocH := 1.0 / float32(allocH)
	uvMinX := 0.5 * invAllocW
	uvMinY := 0.5 * invAllocH
	uvMaxX := (float32(scaledW) - 0.5) * invAllocW
	uvMaxY := (float32(scaledH) - 0.5) * invAllocH
	if uvMaxX < uvMinX {
		uvMaxX = uvMinX
	}
	if uvMaxY < uvMinY {
		uvMaxY = uvMinY
	}
	buf := u.uniScratch[:easuUniformSize]
	taauPutFloat32(buf, 0, float32(scaledW))
	taauPutFloat32(buf, 4, float32(scaledH))
	taauPutFloat32(buf, 8, invAllocW)
	taauPutFloat32(buf, 12, invAllocH)
	taauPutFloat32(buf, 16, uvMinX)
	taauPutFloat32(buf, 20, uvMinY)
	taauPutFloat32(buf, 24, uvMaxX)
	taauPutFloat32(buf, 28, uvMaxY)
	taauPutFloat32(buf, 32, jitterX)
	taauPutFloat32(buf, 36, jitterY)
	taauPutFloat32(buf, 40, 0)
	taauPutFloat32(buf, 44, 0)
	return u.allocUniformSlot(buf)
}

func (u *taauUpscaler) stageRCASUniform(nativeW, nativeH int, sharpness float32) (*gpu.BindGroup, uint32, error) {
	invW := 1.0 / float32(nativeW)
	invH := 1.0 / float32(nativeH)
	uvMinX := 0.5 * invW
	uvMinY := 0.5 * invH
	uvMaxX := 1.0 - uvMinX
	uvMaxY := 1.0 - uvMinY
	if uvMaxX < uvMinX {
		uvMaxX = uvMinX
	}
	if uvMaxY < uvMinY {
		uvMaxY = uvMinY
	}
	buf := u.uniScratch[:rcasUniformSize]
	taauPutFloat32(buf, 0, invW)
	taauPutFloat32(buf, 4, invH)
	taauPutFloat32(buf, 8, dynResClamp32(sharpness, 0, 1))
	taauPutFloat32(buf, 12, 0)
	taauPutFloat32(buf, 16, uvMinX)
	taauPutFloat32(buf, 20, uvMinY)
	taauPutFloat32(buf, 24, uvMaxX)
	taauPutFloat32(buf, 28, uvMaxY)
	return u.allocUniformSlot(buf)
}

func validateUpscaleDstTexture(tex *gpu.Texture) error {
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid destination texture", ErrInvalidDynamicResolution)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: destination texture dimension %v must be 2D", ErrInvalidDynamicResolution, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: destination texture sample count %d must be 1", ErrInvalidDynamicResolution, d.SampleCount)
	}
	if d.Usage&gpu.TextureRenderAttachment == 0 {
		return fmt.Errorf("%w: destination texture must include TextureRenderAttachment usage", ErrInvalidDynamicResolution)
	}
	if d.Format.IsDepthStencil() || d.Format.IsCompressed() {
		return fmt.Errorf("%w: unsupported destination texture format %s", ErrInvalidDynamicResolution, d.Format)
	}
	return nil
}

func validateUpscaleSampledColorTexture(tex *gpu.Texture, name string) error {
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid %s texture", ErrInvalidDynamicResolution, name)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: %s texture dimension %v must be 2D", ErrInvalidDynamicResolution, name, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: %s texture sample count %d must be 1", ErrInvalidDynamicResolution, name, d.SampleCount)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: %s texture must include TextureSampled usage", ErrInvalidDynamicResolution, name)
	}
	if d.Format.IsDepthStencil() {
		return fmt.Errorf("%w: %s texture format %s must be a color format", ErrInvalidDynamicResolution, name, d.Format)
	}
	return nil
}

func validateUpscaleDepthTexture(tex *gpu.Texture, scaledW, scaledH int) error {
	if !tex.Valid() {
		return fmt.Errorf("%w: invalid depth texture", ErrInvalidDynamicResolution)
	}
	d := tex.Desc()
	if d.Dimension != gpu.Dim2D {
		return fmt.Errorf("%w: depth texture dimension %v must be 2D", ErrInvalidDynamicResolution, d.Dimension)
	}
	if d.SampleCount > 1 {
		return fmt.Errorf("%w: depth texture sample count %d must be 1", ErrInvalidDynamicResolution, d.SampleCount)
	}
	if d.Usage&gpu.TextureSampled == 0 {
		return fmt.Errorf("%w: depth texture must include TextureSampled usage", ErrInvalidDynamicResolution)
	}
	if !d.Format.IsDepthStencil() || d.Format == gpu.FormatStencil8 {
		return fmt.Errorf("%w: depth texture format %s must have a depth aspect", ErrInvalidDynamicResolution, d.Format)
	}
	if int(d.Width) < scaledW || int(d.Height) < scaledH {
		return fmt.Errorf("%w: depth texture %dx%d is smaller than scaled viewport %dx%d", ErrInvalidDynamicResolution, d.Width, d.Height, scaledW, scaledH)
	}
	return nil
}

// UpscaleTemporal runs the configured upscaler onto dst (or the swapchain when
// dst is nil) at native resolution (nativeW, nativeH):
//   - [DynamicResolutionTAAU]: FSR2-style temporal super-resolution accumulating
//     into native-resolution ping-pong float16 history targets, with depth-dilated
//     closest velocity (explicit Velocity texture or PrevViewProj camera fallback),
//     5-tap Catmull-Rom history resampling, 3x3 YCoCg variance clipping, depth
//     disocclusion and reactive-mask rejection, 12-tap EASU cold-start fallback,
//     and optional 5-tap RCAS sharpening. Returns [gpu.ErrUnsupported] on a
//     device with a single color target.
//   - [DynamicResolutionEASU]: 12-tap edge-directed spatial upscaling with
//     min/max deringing and optional 5-tap RCAS sharpening.
//   - [DynamicResolutionBilinear] / [DynamicResolutionNearest] /
//     [DynamicResolutionSharpen]: delegates to [DynamicResolutionTarget.Upscale].
//
// UpscaleTemporal never calls dev.Submit. Call [DynamicResolutionTarget.BeginFrame]
// once per frame after encoder submission to reset uniform ring cursors and
// release retired GPU objects.
func (t *DynamicResolutionTarget) UpscaleTemporal(rec RenderPassRecorder, dst *gpu.Texture, nativeW, nativeH int, input TemporalUpscaleInput) error {
	if rec == nil {
		return fmt.Errorf("%w: nil render pass recorder", ErrInvalidDynamicResolution)
	}
	if t == nil || t.closed || (t.baseScope != nil && t.baseScope.Disposed()) {
		return fmt.Errorf("%w: dynamic resolution target is closed or invalid", ErrInvalidDynamicResolution)
	}
	if t.dev == nil || t.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: device is lost"}
	}
	if !t.Valid() {
		return fmt.Errorf("%w: dynamic resolution target is closed or invalid", ErrInvalidDynamicResolution)
	}
	if t.rt == nil || !t.rt.Valid() || t.allocW <= 0 || t.allocH <= 0 {
		return fmt.Errorf("%w: Begin3D must be called before UpscaleTemporal", ErrInvalidDynamicResolution)
	}
	if nativeW <= 0 || nativeH <= 0 {
		return fmt.Errorf("%w: native dimensions %dx%d must be positive", ErrInvalidDynamicResolution, nativeW, nativeH)
	}
	if uint64(nativeW) > math.MaxUint32 || uint64(nativeH) > math.MaxUint32 {
		return fmt.Errorf("%w: native dimensions %dx%d exceed uint32 range", ErrInvalidDynamicResolution, nativeW, nativeH)
	}
	if !dynResFinite32(input.Sharpness) || input.Sharpness < 0 || input.Sharpness > 1 {
		return fmt.Errorf("%w: sharpness %v outside [0, 1]", ErrInvalidDynamicResolution, input.Sharpness)
	}
	scaledW, scaledH := t.activeScaledDims(nativeW, nativeH)
	if dst != nil {
		if err := validateUpscaleDstTexture(dst); err != nil {
			return err
		}
	}
	if input.Velocity != nil {
		if err := validateUpscaleSampledColorTexture(input.Velocity, "velocity"); err != nil {
			return err
		}
	}
	if input.Reactive != nil {
		if err := validateUpscaleSampledColorTexture(input.Reactive, "reactive"); err != nil {
			return err
		}
	}
	if input.Depth != nil {
		if err := validateUpscaleDepthTexture(input.Depth, scaledW, scaledH); err != nil {
			return err
		}
	}
	if t.filter != DynamicResolutionEASU && t.filter != DynamicResolutionTAAU {
		return t.Upscale(rec, dst, nativeW, nativeH)
	}

	u, err := t.ensureUpscaler()
	if err != nil {
		return err
	}

	outFmt := t.outputFormat
	if dst != nil {
		outFmt = dst.Desc().Format
	}
	rcasSharp := t.rcasSharpness
	if input.Sharpness > 0 {
		rcasSharp = input.Sharpness
	}

	if t.filter == DynamicResolutionEASU {
		return t.runEASU(u, rec, dst, outFmt, nativeW, nativeH, scaledW, scaledH, rcasSharp)
	}
	return t.runTAAU(u, rec, dst, outFmt, nativeW, nativeH, scaledW, scaledH, rcasSharp, input)
}

func (t *DynamicResolutionTarget) runEASU(
	u *taauUpscaler,
	rec RenderPassRecorder,
	dst *gpu.Texture,
	outFmt gpu.TextureFormat,
	nativeW, nativeH, scaledW, scaledH int,
	rcasSharp float32,
) error {
	pushDebugGroup(rec, "render3d.post.upscale.easu")
	defer popDebugGroup(rec)

	easuBG, err := u.getEASUBG(t.rt.Color)
	if err != nil {
		return err
	}

	if rcasSharp <= 0 {
		pipe, err := u.getEASUPipeline(outFmt)
		if err != nil {
			return err
		}
		easuRingBG, off, err := u.stageEASUUniform(scaledW, scaledH, t.allocW, t.allocH, 0, 0)
		if err != nil {
			return err
		}
		u.dynOff[0] = off
		u.singleAtt[0] = gpu.ColorAttachment{
			Texture: dst,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}
		pass := rec.BeginRenderPass(gpu.RenderPassDesc{
			Label:            u.easuLabel,
			ColorAttachments: u.singleAtt[:],
		})
		pass.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
		pass.SetScissor(0, 0, int32(nativeW), int32(nativeH))
		pass.SetPipeline(pipe)
		pass.SetBindGroup(0, easuRingBG, u.dynOff[:]...)
		pass.SetBindGroup(1, easuBG)
		pass.Draw(3, 0)
		pass.End()
		return nil
	}

	// Chained EASU (into native RGBA16Float intermediate) -> 5-tap RCAS (into dst).
	if err := u.ensureTargets(uint32(nativeW), uint32(nativeH), false, true); err != nil {
		return err
	}
	easuPipe, err := u.getEASUPipeline(gpu.FormatRGBA16Float)
	if err != nil {
		return err
	}
	rcasPipe, err := u.getRCASPipeline(outFmt)
	if err != nil {
		return err
	}

	easuRingBG, easuOff, err := u.stageEASUUniform(scaledW, scaledH, t.allocW, t.allocH, 0, 0)
	if err != nil {
		return err
	}
	rcasRingBG, rcasOff, err := u.stageRCASUniform(nativeW, nativeH, rcasSharp)
	if err != nil {
		return err
	}

	u.singleAtt[0] = gpu.ColorAttachment{
		Texture: u.targets.easuOut,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	passE := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            u.easuLabel,
		ColorAttachments: u.singleAtt[:],
	})
	passE.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
	passE.SetScissor(0, 0, int32(nativeW), int32(nativeH))
	passE.SetPipeline(easuPipe)
	u.dynOff[0] = easuOff
	passE.SetBindGroup(0, easuRingBG, u.dynOff[:]...)
	passE.SetBindGroup(1, easuBG)
	passE.Draw(3, 0)
	passE.End()

	u.singleAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	passR := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            u.rcasLabel,
		ColorAttachments: u.singleAtt[:],
	})
	passR.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
	passR.SetScissor(0, 0, int32(nativeW), int32(nativeH))
	passR.SetPipeline(rcasPipe)
	u.dynOff[0] = rcasOff
	passR.SetBindGroup(0, rcasRingBG, u.dynOff[:]...)
	passR.SetBindGroup(1, u.targets.rcasEASUBG)
	passR.Draw(3, 0)
	passR.End()
	return nil
}

func (t *DynamicResolutionTarget) resolveTAAUCamera(
	u *taauUpscaler,
	input TemporalUpscaleInput,
	scaledW, scaledH int,
) (invViewProj, prevViewProj, curView, prevView math3d.Mat4, hasReproj, hasPrevView, reversedZ bool, jitterPx math3d.Vec2, err error) {
	reversedZ = t.reversedZ || input.ReversedZ

	// Resolve jitter in sub-resolution pixels (+X right, +Y down).
	switch {
	case input.JitterPixels != (math3d.Vec2{}) || input.HasJitter:
		jitterPx = input.JitterPixels
	case t.hasAppliedJitter:
		jitterPx = math3d.Vec2{X: t.appliedJitterPx[0], Y: t.appliedJitterPx[1]}
	case input.Camera != nil && input.Camera.Projection.Jitter != (math3d.Vec2{}):
		// ProjectionJitterFromPixels maps offsetX -> +2*offsetX/scaledW and offsetY -> -2*offsetY/scaledH.
		jitterPx = math3d.Vec2{
			X: input.Camera.Projection.Jitter.X * float32(scaledW) * 0.5,
			Y: -input.Camera.Projection.Jitter.Y * float32(scaledH) * 0.5,
		}
	}
	if !dynResFinite32(jitterPx.X) || !dynResFinite32(jitterPx.Y) {
		return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
			fmt.Errorf("%w: non-finite jitter offset (%v, %v)", ErrInvalidDynamicResolution, jitterPx.X, jitterPx.Y)
	}

	view := input.ViewMatrix
	proj := input.ProjMatrix
	if input.Camera != nil {
		if view == (math3d.Mat4{}) {
			view = input.Camera.ViewMatrix()
		}
		if proj == (math3d.Mat4{}) {
			proj = input.Camera.Projection.FullMatrix()
		}
		if input.Camera.Projection.ReversedZ {
			reversedZ = true
		}
	}

	if proj != (math3d.Mat4{}) {
		if !taauMat4Finite(proj) {
			return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
				fmt.Errorf("%w: ProjMatrix contains non-finite values", ErrInvalidDynamicResolution)
		}
		if view == (math3d.Mat4{}) {
			view = math3d.Mat4Identity()
		} else if !taauMat4Finite(view) {
			return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
				fmt.Errorf("%w: ViewMatrix contains non-finite values", ErrInvalidDynamicResolution)
		}
		_, _, _, detectedRevZ := postClipPlanes(proj)
		if detectedRevZ {
			reversedZ = true
		}

		curVP := proj.Mul(view)
		var ok bool
		if invViewProj, ok = curVP.Inverse(); !ok || !taauMat4Finite(invViewProj) {
			return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
				fmt.Errorf("%w: ViewProj matrix is singular", ErrInvalidDynamicResolution)
		}
		curView = view

		if input.PrevViewProj != (math3d.Mat4{}) {
			if !taauMat4Finite(input.PrevViewProj) {
				return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
					fmt.Errorf("%w: PrevViewProj contains non-finite values", ErrInvalidDynamicResolution)
			}
			prevViewProj = input.PrevViewProj
			hasReproj = true
		} else if u.hasPrevCamera {
			prevViewProj = u.prevViewProj
			hasReproj = true
		} else {
			prevViewProj = curVP
			hasReproj = true
		}

		if input.PrevViewMatrix != (math3d.Mat4{}) {
			if !taauMat4Finite(input.PrevViewMatrix) {
				return math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, math3d.Mat4{}, false, false, false, math3d.Vec2{},
					fmt.Errorf("%w: PrevViewMatrix contains non-finite values", ErrInvalidDynamicResolution)
			}
			prevView = input.PrevViewMatrix
			hasPrevView = true
		} else if u.hasPrevCamera {
			prevView = u.prevView
			hasPrevView = true
		} else {
			prevView = view
			hasPrevView = true
		}
	} else {
		invViewProj = math3d.Mat4Identity()
		prevViewProj = math3d.Mat4Identity()
		curView = math3d.Mat4Identity()
		prevView = math3d.Mat4Identity()
	}

	return invViewProj, prevViewProj, curView, prevView, hasReproj, hasPrevView, reversedZ, jitterPx, nil
}

func (t *DynamicResolutionTarget) runTAAU(
	u *taauUpscaler,
	rec RenderPassRecorder,
	dst *gpu.Texture,
	outFmt gpu.TextureFormat,
	nativeW, nativeH, scaledW, scaledH int,
	rcasSharp float32,
	input TemporalUpscaleInput,
) error {
	if u.taauPipe == nil {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: fmt.Sprintf("render3d: DynamicResolutionTAAU draws to %d color targets at once, and this device has %d", taauColorTargets, u.dev.Limits().MaxColorAttachments)}
	}
	invViewProj, prevViewProj, curView, prevView, hasReproj, hasPrevView, reversedZ, jitterPx, err := t.resolveTAAUCamera(u, input, scaledW, scaledH)
	if err != nil {
		return err
	}
	if epoch := u.dev.Epoch(); epoch != u.ringEpoch {
		clear(u.ringUploaded)
		u.ringEpoch = epoch
		u.historyValid = false
		u.hasPrevCamera = false
	}
	if err := u.ensureTargets(uint32(nativeW), uint32(nativeH), true, false); err != nil {
		return err
	}
	rcasPipe, err := u.getRCASPipeline(outFmt)
	if err != nil {
		return err
	}

	depthTex := input.Depth
	if depthTex == nil {
		depthTex = t.DepthTexture()
	}
	hasDepth := depthTex != nil && depthTex.Valid()
	boundDepth := u.fallbackDepth
	if hasDepth {
		boundDepth = depthTex
	}

	hasVelocity := input.Velocity != nil && input.Velocity.Valid()
	boundVel := u.fallbackZero
	if hasVelocity {
		boundVel = input.Velocity
	}

	hasReactive := input.Reactive != nil && input.Reactive.Valid()
	boundReact := u.fallbackZero
	if hasReactive {
		boundReact = input.Reactive
	}

	hasHistory := u.historyValid && !input.ResetHistory
	writeIdx := u.historyIdx
	readIdx := 1 - writeIdx

	taauBG, err := u.getTAAUBG(readIdx, t.rt.Color, boundDepth, boundVel, boundReact)
	if err != nil {
		return err
	}

	// Compute UV mapping for color/depth active sub-viewport [0..scaledW, 0..scaledH].
	invAllocW := 1.0 / float32(t.allocW)
	invAllocH := 1.0 / float32(t.allocH)
	uvMinX := 0.5 * invAllocW
	uvMinY := 0.5 * invAllocH
	uvMaxX := (float32(scaledW) - 0.5) * invAllocW
	uvMaxY := (float32(scaledH) - 0.5) * invAllocH
	if uvMaxX < uvMinX {
		uvMaxX = uvMinX
	}
	if uvMaxY < uvMinY {
		uvMaxY = uvMinY
	}

	// Compute UV mapping for depth texture (supports both full-UV scaledW x scaledH
	// explicit depth overrides and native/allocated sub-viewport depth textures).
	depthInvW, depthInvH := invAllocW, invAllocH
	depthMinX, depthMinY := uvMinX, uvMinY
	depthMaxX, depthMaxY := uvMaxX, uvMaxY
	if hasDepth {
		dd := boundDepth.Desc()
		dw := max(dd.Width, 1)
		dh := max(dd.Height, 1)
		depthInvW = 1.0 / float32(dw)
		depthInvH = 1.0 / float32(dh)
		depthMinX = 0.5 * depthInvW
		depthMinY = 0.5 * depthInvH
		depthMaxX = (float32(min(scaledW, int(dw))) - 0.5) * depthInvW
		depthMaxY = (float32(min(scaledH, int(dh))) - 0.5) * depthInvH
		if depthMaxX < depthMinX {
			depthMaxX = depthMinX
		}
		if depthMaxY < depthMinY {
			depthMaxY = depthMinY
		}
	}

	// Velocity texture UV bounds (supports full-UV scaled/native textures and sub-viewport textures
	// using the velocity texture's own dimensions even when t.alloc is larger due to hysteresis).
	velScaleX, velScaleY := float32(1), float32(1)
	velMinX, velMinY := float32(0), float32(0)
	velMaxX, velMaxY := float32(1), float32(1)
	velIsSubrect := float32(0)
	if hasVelocity {
		vd := boundVel.Desc()
		vw := max(vd.Width, 1)
		vh := max(vd.Height, 1)
		invVW := 1.0 / float32(vw)
		invVH := 1.0 / float32(vh)
		if input.VelocitySubViewport || (int(vw) == scaledW && int(vh) == scaledH) {
			velIsSubrect = 1
			velScaleX = invVW
			velScaleY = invVH
			velMinX = 0.5 * invVW
			velMinY = 0.5 * invVH
			velMaxX = (float32(min(scaledW, int(vw))) - 0.5) * invVW
			velMaxY = (float32(min(scaledH, int(vh))) - 0.5) * invVH
		} else {
			velMinX = 0.5 * invVW
			velMinY = 0.5 * invVH
			velMaxX = 1.0 - velMinX
			velMaxY = 1.0 - velMinY
		}
		if velMaxX < velMinX {
			velMaxX = velMinX
		}
		if velMaxY < velMinY {
			velMaxY = velMinY
		}
	}

	// Reactive mask UV bounds (scales by reactive texture's own dimensions in sub-viewport mode).
	reactScaleX, reactScaleY := float32(1), float32(1)
	reactMinX, reactMinY := float32(0), float32(0)
	reactMaxX, reactMaxY := float32(1), float32(1)
	reactIsSubrect := float32(0)
	if hasReactive {
		rd := boundReact.Desc()
		rw := max(rd.Width, 1)
		rh := max(rd.Height, 1)
		invRW := 1.0 / float32(rw)
		invRH := 1.0 / float32(rh)
		if input.ReactiveSubViewport {
			reactIsSubrect = 1
			reactScaleX = invRW
			reactScaleY = invRH
			reactMinX = 0.5 * invRW
			reactMinY = 0.5 * invRH
			reactMaxX = (float32(min(scaledW, int(rw))) - 0.5) * invRW
			reactMaxY = (float32(min(scaledH, int(rh))) - 0.5) * invRH
		} else {
			reactMinX = 0.5 * invRW
			reactMinY = 0.5 * invRH
			reactMaxX = 1.0 - reactMinX
			reactMaxY = 1.0 - reactMinY
		}
		if reactMaxX < reactMinX {
			reactMaxX = reactMinX
		}
		if reactMaxY < reactMinY {
			reactMaxY = reactMinY
		}
	}

	scaleRatio := float32(scaledW) / float32(nativeW)
	maxAge := float32(JitterPhaseCount(scaleRatio))
	if maxAge > 32 {
		maxAge = 32
	}

	boolF := func(b bool) float32 {
		if b {
			return 1
		}
		return 0
	}

	buf := u.uniScratch[:taauUniformSize]
	taauPutMat4(buf, 0, invViewProj)
	taauPutMat4(buf, 64, prevViewProj)
	taauPutMat4(buf, 128, curView)
	taauPutMat4(buf, 192, prevView)
	taauPutFloat32(buf, 256, float32(scaledW))
	taauPutFloat32(buf, 260, float32(scaledH))
	taauPutFloat32(buf, 264, invAllocW)
	taauPutFloat32(buf, 268, invAllocH)
	taauPutFloat32(buf, 272, uvMinX)
	taauPutFloat32(buf, 276, uvMinY)
	taauPutFloat32(buf, 280, uvMaxX)
	taauPutFloat32(buf, 284, uvMaxY)
	taauPutFloat32(buf, 288, float32(nativeW))
	taauPutFloat32(buf, 292, float32(nativeH))
	taauPutFloat32(buf, 296, 1.0/float32(nativeW))
	taauPutFloat32(buf, 300, 1.0/float32(nativeH))
	taauPutFloat32(buf, 304, jitterPx.X)
	taauPutFloat32(buf, 308, jitterPx.Y)
	taauPutFloat32(buf, 312, maxAge)
	taauPutFloat32(buf, 316, taauMinAlphaDefault)
	taauPutFloat32(buf, 320, boolF(hasHistory))
	taauPutFloat32(buf, 324, boolF(hasDepth))
	taauPutFloat32(buf, 328, boolF(hasVelocity))
	taauPutFloat32(buf, 332, boolF(hasReactive))
	taauPutFloat32(buf, 336, boolF(reversedZ))
	taauPutFloat32(buf, 340, boolF(hasReproj))
	taauPutFloat32(buf, 344, boolF(hasPrevView))
	taauPutFloat32(buf, 348, scaleRatio)
	taauPutFloat32(buf, 352, velScaleX)
	taauPutFloat32(buf, 356, velScaleY)
	taauPutFloat32(buf, 360, velMinX)
	taauPutFloat32(buf, 364, velMinY)
	taauPutFloat32(buf, 368, velMaxX)
	taauPutFloat32(buf, 372, velMaxY)
	taauPutFloat32(buf, 376, velIsSubrect)
	taauPutFloat32(buf, 380, reactIsSubrect)
	taauPutFloat32(buf, 384, reactScaleX)
	taauPutFloat32(buf, 388, reactScaleY)
	taauPutFloat32(buf, 392, reactMinX)
	taauPutFloat32(buf, 396, reactMinY)
	taauPutFloat32(buf, 400, reactMaxX)
	taauPutFloat32(buf, 404, reactMaxY)
	taauPutFloat32(buf, 408, 0)
	taauPutFloat32(buf, 412, 0)
	taauPutFloat32(buf, 416, depthInvW)
	taauPutFloat32(buf, 420, depthInvH)
	taauPutFloat32(buf, 424, depthMinX)
	taauPutFloat32(buf, 428, depthMinY)
	taauPutFloat32(buf, 432, depthMaxX)
	taauPutFloat32(buf, 436, depthMaxY)
	taauPutFloat32(buf, 440, 0)
	taauPutFloat32(buf, 444, 0)

	taauRingBG, taauOff, err := u.allocUniformSlot(buf)
	if err != nil {
		return err
	}
	rcasRingBG, rcasOff, err := u.stageRCASUniform(nativeW, nativeH, rcasSharp)
	if err != nil {
		return err
	}

	pushDebugGroup(rec, "render3d.post.upscale.taau")
	defer popDebugGroup(rec)

	// Pass 1: Temporal accumulation into native history[writeIdx] + meta[writeIdx].
	u.taauAtt[0] = gpu.ColorAttachment{
		Texture: u.targets.history[writeIdx],
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	u.taauAtt[1] = gpu.ColorAttachment{
		Texture: u.targets.meta[writeIdx],
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	passT := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            u.taauLabel,
		ColorAttachments: u.taauAtt[:],
	})
	passT.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
	passT.SetScissor(0, 0, int32(nativeW), int32(nativeH))
	passT.SetPipeline(u.taauPipe)
	u.dynOff[0] = taauOff
	passT.SetBindGroup(0, taauRingBG, u.dynOff[:]...)
	passT.SetBindGroup(1, taauBG)
	passT.Draw(3, 0)
	passT.End()

	// Pass 2: Present (or 5-tap RCAS sharpen when rcasSharp > 0) to native dst.
	u.singleAtt[0] = gpu.ColorAttachment{
		Texture: dst,
		LoadOp:  gpu.LoadClear,
		StoreOp: gpu.StoreStore,
	}
	passP := rec.BeginRenderPass(gpu.RenderPassDesc{
		Label:            u.rcasLabel,
		ColorAttachments: u.singleAtt[:],
	})
	passP.SetViewport(0, 0, float32(nativeW), float32(nativeH), 0, 1)
	passP.SetScissor(0, 0, int32(nativeW), int32(nativeH))
	passP.SetPipeline(rcasPipe)
	u.dynOff[0] = rcasOff
	passP.SetBindGroup(0, rcasRingBG, u.dynOff[:]...)
	passP.SetBindGroup(1, u.targets.rcasHistBG[writeIdx])
	passP.Draw(3, 0)
	passP.End()

	// Commit temporal state for the next frame.
	u.historyIdx = 1 - writeIdx
	u.historyValid = true
	if hasReproj {
		proj := input.ProjMatrix
		view := input.ViewMatrix
		if input.Camera != nil {
			if proj == (math3d.Mat4{}) {
				proj = input.Camera.Projection.FullMatrix()
			}
			if view == (math3d.Mat4{}) {
				view = input.Camera.ViewMatrix()
			}
		}
		if view == (math3d.Mat4{}) {
			view = math3d.Mat4Identity()
		}
		u.prevView = view
		u.prevViewProj = proj.Mul(view)
		u.hasPrevCamera = true
	}
	return nil
}

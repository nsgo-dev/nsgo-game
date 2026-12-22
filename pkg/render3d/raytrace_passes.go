package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// MaxRTShadowLights is the maximum number of lights evaluated in one
	// [RTShadowPass.Execute] dispatch.
	MaxRTShadowLights = 4

	rtWorkgroupSize = 8

	rtShadowUniformSize     = 512 // 2*64 + 4*16 + 4*80 = 512 bytes (16-byte aligned)
	rtReflectionUniformSize = 288 // 2*64 + 10*16 = 288 bytes (16-byte aligned)
	rtAOUniformSize         = 192 // 2*64 + 4*16 = 192 bytes (16-byte aligned)
	svgfTemporalUniformSize = 272 // 3*64 + 5*16 = 272 bytes (16-byte aligned)
	svgfAtrousUniformSize   = 48  // 3*16 = 48 bytes (16-byte aligned)
)

// rtUniformRing allocates dynamic-offset uniform slots within one frame so
// multiple dispatches in the same encoder never overwrite each other's uniform
// data and resized rings defer buffer destruction until BeginFrame/Close.
type rtUniformRing struct {
	dev      *gpu.Device
	parent   *core.Scope
	label    string
	retained bool
	elemSize uint64
	stride   uint64
	capSlots uint64
	cursor   uint64

	layout  *gpu.BindGroupLayout
	scope   *core.Scope
	buf     *gpu.Buffer
	bg      *gpu.BindGroup
	trackID uint64
	retired []rtRetiredScope
}

func newRTUniformRing(parent *core.Scope, dev *gpu.Device, label string, elemSize uint64, initialSlots uint64, retained bool) (*rtUniformRing, error) {
	if initialSlots < 4 {
		initialSlots = 4
	}
	minAlign := uint64(256)
	if lim := dev.Limits().MinUniformBufferAlignment; uint64(lim) > minAlign {
		minAlign = uint64(lim)
	}
	stride := rtAlignUp(elemSize, minAlign)
	r := &rtUniformRing{
		dev:      dev,
		parent:   parent,
		label:    label,
		retained: retained,
		elemSize: elemSize,
		stride:   stride,
	}
	var err error
	rtRunInScope(parent, func() {
		r.layout, err = dev.CreateBindGroupLayoutDesc(parent, gpu.BindGroupLayoutDesc{
			Label:    label + ".layout",
			Retained: retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:          0,
					Visibility:       gpu.StageCompute,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				},
			},
		})
	})
	if err != nil {
		return nil, err
	}
	if err := r.grow(initialSlots); err != nil {
		_ = r.Close()
		return nil, err
	}
	return r, nil
}

func (r *rtUniformRing) grow(slots uint64) error {
	size := slots * r.stride
	scope := rtOwnedChildScope(r.parent)
	var (
		buf   *gpu.Buffer
		bg    *gpu.BindGroup
		track uint64
		err   error
	)
	rtRunInScope(scope, func() {
		buf, err = r.dev.CreateBuffer(scope, gpu.BufferDesc{
			Label:    r.label + ".buf",
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.retained,
		})
		if err != nil {
			return
		}
		track = trackGPUResource(scope, GPUResource{
			Label: r.label + ".buf",
			Kind:  GPUResourceBuffer,
			Bytes: buf.Size(),
			Owner: rayTraceResourceOwner,
		})
		bg, err = r.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  r.label + ".bg",
			Layout: r.layout,
			Entries: []gpu.BindGroupEntry{
				{
					Binding: 0,
					Buffer:  buf,
					Offset:  0,
					Size:    r.elemSize,
				},
			},
		})
	})
	if err != nil {
		untrackGPUResource(track)
		if bg != nil {
			_ = bg.Close()
		}
		if buf != nil {
			_ = buf.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if r.buf != nil || r.bg != nil {
		r.retired = append(r.retired, rtRetiredScope{
			scope:    r.scope,
			buffers:  []*gpu.Buffer{r.buf},
			bgs:      []*gpu.BindGroup{r.bg},
			trackIDs: []uint64{r.trackID},
		})
	}
	r.scope = scope
	r.buf = buf
	r.bg = bg
	r.trackID = track
	r.capSlots = slots
	r.cursor = 0
	return nil
}

func (r *rtUniformRing) writeSlot(data []byte) (*gpu.BindGroup, uint32, error) {
	if uint64(len(data)) > r.elemSize {
		return nil, 0, fmt.Errorf("%w: uniform payload %d exceeds slot size %d", ErrInvalidRayTracing, len(data), r.elemSize)
	}
	if r.cursor >= r.capSlots {
		if err := r.grow(r.capSlots * 2); err != nil {
			return nil, 0, err
		}
	}
	off := r.cursor * r.stride
	r.cursor++
	r.dev.WriteBuffer(r.buf, off, data)
	return r.bg, uint32(off), nil
}

func (r *rtUniformRing) beginFrame() {
	r.cursor = 0
	for i := range r.retired {
		r.retired[i].closeAll()
	}
	r.retired = r.retired[:0]
}

func (r *rtUniformRing) Close() error {
	for i := range r.retired {
		r.retired[i].closeAll()
	}
	r.retired = nil
	if r.bg != nil {
		_ = r.bg.Close()
		r.bg = nil
	}
	if r.buf != nil {
		_ = r.buf.Close()
		r.buf = nil
	}
	untrackGPUResource(r.trackID)
	r.trackID = 0
	if r.scope != nil {
		r.scope.Dispose()
		r.scope = nil
	}
	if r.layout != nil {
		_ = r.layout.Close()
		r.layout = nil
	}
	return nil
}

func rtPutMat4(dst []byte, m math3d.Mat4) {
	for i, v := range m {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
}

func rtPutVec4(dst []byte, x, y, z, w float32) {
	binary.LittleEndian.PutUint32(dst[0:], math.Float32bits(x))
	binary.LittleEndian.PutUint32(dst[4:], math.Float32bits(y))
	binary.LittleEndian.PutUint32(dst[8:], math.Float32bits(z))
	binary.LittleEndian.PutUint32(dst[12:], math.Float32bits(w))
}

func rtPutUvec4(dst []byte, x, y, z, w uint32) {
	binary.LittleEndian.PutUint32(dst[0:], x)
	binary.LittleEndian.PutUint32(dst[4:], y)
	binary.LittleEndian.PutUint32(dst[8:], z)
	binary.LittleEndian.PutUint32(dst[12:], w)
}

func rtDispatch2D(pass *gpu.ComputePass, width, height uint32) error {
	gx := (width + rtWorkgroupSize - 1) / rtWorkgroupSize
	gy := (height + rtWorkgroupSize - 1) / rtWorkgroupSize
	if gx == 0 {
		gx = 1
	}
	if gy == 0 {
		gy = 1
	}
	return pass.Dispatch(gx, gy, 1)
}

func rtCreateFallback1x1(scope *core.Scope, dev *gpu.Device, label string, rgba [4]byte, retained bool) (*gpu.Texture, uint64, error) {
	var (
		tex   *gpu.Texture
		track uint64
		err   error
	)
	rtRunInScope(scope, func() {
		tex, err = dev.CreateTexture(scope, gpu.TextureDesc{
			Label:    label,
			Width:    1,
			Height:   1,
			Format:   gpu.FormatRGBA8Unorm,
			Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
			Retained: retained,
		})
		if err != nil {
			return
		}
		dev.WriteTextureMip(tex, 0, 0, rgba[:], 4)
		track = trackGPUResource(scope, GPUResource{
			Label:  label,
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA8Unorm.ByteSize(1, 1),
			Format: gpu.FormatRGBA8Unorm.String(),
			Owner:  rayTraceResourceOwner,
		})
	})
	return tex, track, err
}

func rtCreateStorageRGBA16F(scope *core.Scope, dev *gpu.Device, label string, w, h uint32, retained bool) (*gpu.Texture, uint64, error) {
	var (
		tex   *gpu.Texture
		track uint64
		err   error
	)
	rtRunInScope(scope, func() {
		tex, err = dev.CreateTexture(scope, gpu.TextureDesc{
			Label:    label,
			Width:    w,
			Height:   h,
			Format:   gpu.FormatRGBA16Float,
			Usage:    gpu.TextureStorageBinding | gpu.TextureSampled | gpu.TextureCopySrc | gpu.TextureCopyDst,
			Retained: retained,
		})
		if err != nil {
			return
		}
		track = trackGPUResource(scope, GPUResource{
			Label:  label,
			Kind:   GPUResourceTexture,
			Bytes:  gpu.FormatRGBA16Float.ByteSize(w, h),
			Format: gpu.FormatRGBA16Float.String(),
			Owner:  rayTraceResourceOwner,
		})
	})
	return tex, track, err
}

// ============================================================================
// Shared WGSL RayQuery Scene Prelude
// ============================================================================

const rtScenePreludeWGSL = `enable wgpu_ray_query;

const RT_PI: f32 = 3.14159265359;
const RT_TWO_PI: f32 = 6.28318530718;

const RT_INST_ALPHA_MASK: u32   = 1u;
const RT_INST_DOUBLE_SIDED: u32 = 2u;
const RT_INST_HAS_ALPHA_MAP: u32 = 4u;
const RT_INST_HAS_GEO: u32      = 8u;
const RT_INST_NO_SHADOW: u32    = 16u;
const RT_INST_SHADOW_ONLY: u32  = 32u;
const RT_INST_INDEXED: u32      = 64u;

struct RTInstanceMeta {
	base_color: vec4<f32>,
	emissive_cutoff: vec4<f32>,
	pbr_params: vec4<f32>,
	alpha_rect: vec4<f32>,
	geo_info: vec4<u32>,
}

struct RTVertex {
	px: f32,
	py: f32,
	pz: f32,
	nx: f32,
	ny: f32,
	nz: f32,
	u: f32,
	v: f32,
}

@group(0) @binding(0) var rt_tlas: acceleration_structure;
@group(0) @binding(1) var<storage, read> rt_instances: array<RTInstanceMeta>;
@group(0) @binding(2) var<storage, read> rt_vertices: array<RTVertex>;
@group(0) @binding(3) var<storage, read> rt_indices: array<u32>;
@group(0) @binding(4) var rt_alpha_atlas: texture_2d<f32>;
@group(0) @binding(5) var rt_alpha_samp: sampler;

fn rt_safe_normalize(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let len2 = dot(v, v);
	if (len2 > 1e-12) {
		return v * inverseSqrt(len2);
	}
	return fallback;
}

fn rt_ign(pix: vec2<f32>, frame_idx: u32) -> f32 {
	let f = f32(frame_idx & 255u);
	let p = pix + vec2<f32>(f * 5.588238, f * 5.588238);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn rt_r2_sample(pix: vec2<f32>, frame_idx: u32, sample_idx: u32) -> vec2<f32> {
	let seed = rt_ign(pix, frame_idx);
	let s = f32(sample_idx + (frame_idx & 63u) * 17u) + 0.5;
	let u = fract(seed + s * 0.7548776662);
	let v = fract(seed * 1.6180339887 + s * 0.5698402909);
	return vec2<f32>(u, v);
}

fn rt_build_onb(n: vec3<f32>) -> mat3x3<f32> {
	var up = vec3<f32>(0.0, 1.0, 0.0);
	if (abs(n.y) > 0.99) {
		up = vec3<f32>(1.0, 0.0, 0.0);
	}
	let t = rt_safe_normalize(cross(up, n), vec3<f32>(1.0, 0.0, 0.0));
	let b = cross(n, t);
	return mat3x3<f32>(t, b, n);
}

fn rt_tri_indices(meta: RTInstanceMeta, prim_idx: u32) -> vec3<u32> {
	let v_base = meta.geo_info.x;
	let flags = meta.geo_info.z;
	let v_len = arrayLength(&rt_vertices);
	if ((flags & RT_INST_INDEXED) != 0u) {
		let i_base = meta.geo_info.y + prim_idx * 3u;
		let i_len = arrayLength(&rt_indices);
		if (i_base + 2u < i_len) {
			let i0 = min(v_base + rt_indices[i_base + 0u], v_len - 1u);
			let i1 = min(v_base + rt_indices[i_base + 1u], v_len - 1u);
			let i2 = min(v_base + rt_indices[i_base + 2u], v_len - 1u);
			return vec3<u32>(i0, i1, i2);
		}
	}
	let i0 = min(v_base + prim_idx * 3u + 0u, v_len - 1u);
	let i1 = min(v_base + prim_idx * 3u + 1u, v_len - 1u);
	let i2 = min(v_base + prim_idx * 3u + 2u, v_len - 1u);
	return vec3<u32>(i0, i1, i2);
}

fn rt_hit_uv(meta: RTInstanceMeta, hit: RayIntersection) -> vec2<f32> {
	let flags = meta.geo_info.z;
	if ((flags & RT_INST_HAS_GEO) == 0u) {
		return hit.barycentrics;
	}
	let idx = rt_tri_indices(meta, hit.primitive_index);
	let v0 = rt_vertices[idx.x];
	let v1 = rt_vertices[idx.y];
	let v2 = rt_vertices[idx.z];
	let bu = hit.barycentrics.x;
	let bv = hit.barycentrics.y;
	let bw = max(1.0 - bu - bv, 0.0);
	let uv0 = vec2<f32>(v0.u, v0.v);
	let uv1 = vec2<f32>(v1.u, v1.v);
	let uv2 = vec2<f32>(v2.u, v2.v);
	return uv0 * bw + uv1 * bu + uv2 * bv;
}

fn rt_hit_world_normal(meta: RTInstanceMeta, hit: RayIntersection, ray_dir: vec3<f32>) -> vec3<f32> {
	let flags = meta.geo_info.z;
	var wn = -ray_dir;
	if ((flags & RT_INST_HAS_GEO) != 0u) {
		let idx = rt_tri_indices(meta, hit.primitive_index);
		let v0 = rt_vertices[idx.x];
		let v1 = rt_vertices[idx.y];
		let v2 = rt_vertices[idx.z];
		let bu = hit.barycentrics.x;
		let bv = hit.barycentrics.y;
		let bw = max(1.0 - bu - bv, 0.0);
		var obj_n = vec3<f32>(v0.nx, v0.ny, v0.nz) * bw
			+ vec3<f32>(v1.nx, v1.ny, v1.nz) * bu
			+ vec3<f32>(v2.nx, v2.ny, v2.nz) * bv;
		if (dot(obj_n, obj_n) <= 1e-10) {
			let p0 = vec3<f32>(v0.px, v0.py, v0.pz);
			let p1 = vec3<f32>(v1.px, v1.py, v1.pz);
			let p2 = vec3<f32>(v2.px, v2.py, v2.pz);
			obj_n = cross(p1 - p0, p2 - p0);
		}
		// Inverse-transpose of object_to_world is transpose of world_to_object 3x3.
		let w2o = hit.world_to_object;
		let tx_n = vec3<f32>(dot(w2o[0], obj_n), dot(w2o[1], obj_n), dot(w2o[2], obj_n));
		wn = rt_safe_normalize(tx_n, -ray_dir);
	}
	if (dot(wn, ray_dir) > 0.0) {
		wn = -wn;
	}
	return wn;
}

fn rt_confirm_candidate(cand: RayIntersection, is_shadow_ray: bool) -> bool {
	if (cand.kind != RAY_QUERY_INTERSECTION_TRIANGLE) {
		return false;
	}
	let inst_len = arrayLength(&rt_instances);
	if (cand.instance_custom_data >= inst_len) {
		return true;
	}
	let meta = rt_instances[cand.instance_custom_data];
	let flags = meta.geo_info.z;
	if (is_shadow_ray && (flags & RT_INST_NO_SHADOW) != 0u) {
		return false;
	}
	if (!is_shadow_ray && (flags & RT_INST_SHADOW_ONLY) != 0u) {
		return false;
	}
	if ((flags & RT_INST_ALPHA_MASK) == 0u) {
		return true;
	}
	var alpha = meta.base_color.a;
	if ((flags & RT_INST_HAS_ALPHA_MAP) != 0u) {
		var uv = rt_hit_uv(meta, cand);
		if (uv.x < 0.0 || uv.x > 1.0) {
			uv.x = fract(uv.x);
		}
		if (uv.y < 0.0 || uv.y > 1.0) {
			uv.y = fract(uv.y);
		}
		uv = clamp(uv, vec2<f32>(0.0, 0.0), vec2<f32>(1.0, 1.0));
		let atlas_uv = meta.alpha_rect.xy + uv * meta.alpha_rect.zw;
		alpha = alpha * textureSampleLevel(rt_alpha_atlas, rt_alpha_samp, atlas_uv, 0.0).a;
	}
	return alpha >= meta.emissive_cutoff.w;
}

fn rt_is_sky_depth(d: f32, is_rev: bool) -> bool {
	if (is_rev) {
		return !(d > 1e-6);
	}
	return !(d < 0.999999);
}

fn rt_world_pos_from_depth(uv: vec2<f32>, d: f32, inv_vp: mat4x4<f32>) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let wh = inv_vp * ndc;
	var w = wh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return wh.xyz / w;
}
`

// ============================================================================
// 1. RTShadowPass
// ============================================================================

// RTShadowLightKind selects how [RTShadowPass] samples a shadow-casting light.
type RTShadowLightKind uint32

const (
	// RTShadowLightDirectional traces parallel (or angular-diameter soft) rays
	// toward -Direction.
	RTShadowLightDirectional RTShadowLightKind = iota
	// RTShadowLightPoint traces finite-distance rays toward Position (softened
	// across a sphere of Radius when Radius > 0).
	RTShadowLightPoint
	// RTShadowLightSpot traces finite-distance cone-culled rays toward Position.
	RTShadowLightSpot
	// RTShadowLightArea traces soft shadow rays sampled across a rectangular or
	// disk emitter surface.
	RTShadowLightArea
)

// RTShadowLight describes one light whose shadow visibility mask [RTShadowPass]
// traces against a [RayTracingScene].
type RTShadowLight struct {
	Kind RTShadowLightKind
	// Position is the world-space emitter center (Point, Spot, Area).
	Position math3d.Vec3
	// Direction is the world-space travel direction of emitted light
	// (Directional, Spot, Area). For Directional, shadow rays travel along
	// -normalize(Direction).
	Direction math3d.Vec3
	// Right is the emitter's width axis for [RTShadowLightArea].
	Right math3d.Vec3
	// AngularDiameter is the directional sun angular diameter in radians in
	// [0, pi/2] (0 = crisp hard shadows).
	AngularDiameter float32
	// Radius is the spherical source radius in world units for Point/Spot soft
	// shadows (0 = crisp point/spot shadows).
	Radius float32
	// Width and Height are the full emitter dimensions for [RTShadowLightArea].
	Width  float32
	Height float32
	// AreaShape selects rectangular or disk sampling for [RTShadowLightArea].
	AreaShape AreaShape
	// Range is the maximum light reach (0 = unbounded for Directional/Point/Spot/Area).
	Range float32
	// InnerConeAngle is carried for light-rig parity with [SpotLight];
	// [RTShadowPass] culls shadow rays outside OuterConeAngle (clamped to pi).
	InnerConeAngle float32
	OuterConeAngle float32
	// ShadowMask is the 8-bit TLAS ray cull mask (0 defaults to 0xFF).
	ShadowMask uint8
}

// RTShadowLightFromDirectional builds an [RTShadowLight] from a [DirectionalLight].
func RTShadowLightFromDirectional(l DirectionalLight) RTShadowLight {
	return RTShadowLight{
		Kind:            RTShadowLightDirectional,
		Direction:       l.Direction,
		AngularDiameter: l.Angle,
		ShadowMask:      RTLayerMaskToRayMask(l.EffectiveShadowMask()),
	}
}

// RTShadowLightFromPoint builds an [RTShadowLight] from a [PointLight] with
// optional soft-shadow emitter radius.
func RTShadowLightFromPoint(l PointLight, radius float32) RTShadowLight {
	return RTShadowLight{
		Kind:       RTShadowLightPoint,
		Position:   l.Position,
		Radius:     radius,
		Range:      l.Range,
		ShadowMask: RTLayerMaskToRayMask(l.EffectiveShadowMask()),
	}
}

// RTShadowLightFromSpot builds an [RTShadowLight] from a [SpotLight] with
// optional soft-shadow emitter radius.
func RTShadowLightFromSpot(l SpotLight, radius float32) RTShadowLight {
	return RTShadowLight{
		Kind:           RTShadowLightSpot,
		Position:       l.Position,
		Direction:      l.Direction,
		Radius:         radius,
		Range:          l.Range,
		InnerConeAngle: l.InnerConeAngle,
		OuterConeAngle: l.OuterConeAngle,
		ShadowMask:     RTLayerMaskToRayMask(l.EffectiveShadowMask()),
	}
}

// RTShadowLightFromArea builds an [RTShadowLight] from an [AreaLight].
func RTShadowLightFromArea(l AreaLight) RTShadowLight {
	return RTShadowLight{
		Kind:       RTShadowLightArea,
		Position:   l.Position,
		Direction:  l.Direction,
		Right:      l.Right,
		Width:      l.Width,
		Height:     l.Height,
		AreaShape:  l.Shape,
		Range:      l.Range,
		ShadowMask: RTLayerMaskToRayMask(l.EffectiveLightMask()),
	}
}

// RTShadowPassOptions configures [NewRTShadowPass].
type RTShadowPassOptions struct {
	Label    string
	Width    uint32
	Height   uint32
	Retained bool
}

// RTShadowInput configures one [RTShadowPass.Execute] dispatch.
type RTShadowInput struct {
	// Scene is the built [RayTracingScene] containing the active TLAS.
	Scene *RayTracingScene
	// Depth is the single-sampled scene depth texture (texture_depth_2d).
	Depth *gpu.Texture
	// Normal optionally supplies an encoded normal texture (RGB = normal*0.5+0.5).
	// When nil, world normals are reconstructed edge-aware from Depth.
	Normal *gpu.Texture
	// NormalsInWorldSpace selects whether Normal holds world-space normals
	// (true) or view-space normals (false, matching SSRPass).
	NormalsInWorldSpace bool
	// InvViewProj is the inverse of the camera's view-projection matrix.
	InvViewProj math3d.Mat4
	// InvView is the inverse of the camera's view matrix (camera-to-world).
	InvView math3d.Mat4
	// CameraPos is the camera world-space position.
	CameraPos math3d.Vec3
	// ReversedZ selects reversed [1, 0] scene depth convention.
	ReversedZ bool
	// Lights holds 1..[MaxRTShadowLights] shadow-casting lights. When a single
	// light is supplied, output RGB stores (vis, vis, vis) and A=1; when 2..4
	// lights are supplied, RGBA stores per-light visibility (v0, v1, v2, v3).
	Lights []RTShadowLight
	// SamplesPerPixel sets shadow rays per pixel per light (default 1, max 16).
	SamplesPerPixel uint32
	// Bias is the normal/origin self-intersection offset (default 0.01).
	Bias float32
	// FrameIndex seeds deterministic temporal jitter for SVGF denoising.
	FrameIndex uint32
	// CullBackFaces enables RAY_FLAG_CULL_BACK_FACING on traced shadow rays
	// (instances with DoubleSided or ShadowDoubleSided bypass culling via
	// AccelInstanceTriangleCullDisable). Default false treats thin single-sided
	// occluders as two-sided shadow casters.
	CullBackFaces bool
	// Output optionally redirects output to a caller-owned FormatRGBA16Float
	// texture with TextureStorageBinding; when nil, writes to pass.Output().
	Output *gpu.Texture
}

const rtShadowWGSL = rtScenePreludeWGSL + `
struct RTShadowLightGPU {
	pos_range: vec4<f32>,    // xyz=position, w=range
	dir_angle: vec4<f32>,    // xyz=unit_dir, w=angular_diam_or_radius
	right_width: vec4<f32>,  // xyz=unit_right, w=area_width
	up_height: vec4<f32>,    // xyz=unit_up, w=area_height
	meta: vec4<u32>,         // x=kind, y=mask, z=area_shape, w=cos_outer_bits
}

struct RTShadowUniform {
	inv_view_proj: mat4x4<f32>,
	inv_view: mat4x4<f32>,
	cam_pos_bias: vec4<f32>,      // xyz=cam_pos, w=bias
	viewport_params: vec4<f32>,   // x=width, y=height, z=1/w, w=1/h
	flags_u: vec4<u32>,           // x=light_count, y=spp, z=frame_idx, w=flags (bit0=revZ, bit1=hasNormal, bit2=worldNorm, bit3=cullBack)
	pad_u: vec4<u32>,
	lights: array<RTShadowLightGPU, 4>,
}

@group(1) @binding(0) var<uniform> u_shadow: RTShadowUniform;
@group(2) @binding(0) var depth_tex: texture_depth_2d;
@group(2) @binding(1) var normal_tex: texture_2d<f32>;
@group(2) @binding(2) var out_shadow: texture_storage_2d<rgba16float, write>;

fn shadow_reconstruct_normal(pix: vec2<i32>, dims: vec2<i32>, pC: vec3<f32>, is_rev: bool) -> vec3<f32> {
	let has_normal = (u_shadow.flags_u.w & 2u) != 0u;
	let world_norm = (u_shadow.flags_u.w & 4u) != 0u;
	if (has_normal) {
		let enc = textureLoad(normal_tex, pix, 0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (dot(enc, enc) > 1e-10) {
			var n = normalize(enc);
			if (!world_norm) {
				n = rt_safe_normalize((u_shadow.inv_view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 1.0, 0.0));
			}
			return n;
		}
	}
	let inv_sz = u_shadow.viewport_params.zw;
	let to_cam = u_shadow.cam_pos_bias.xyz - pC;
	let fallback_n = rt_safe_normalize(to_cam, vec3<f32>(0.0, 1.0, 0.0));

	var hasL = false;
	var hasR = false;
	var hasU = false;
	var hasD = false;
	var pL = pC;
	var pR = pC;
	var pU = pC;
	var pD = pC;

	if (pix.x > 0) {
		let pixL = vec2<i32>(pix.x - 1, pix.y);
		let dL = textureLoad(depth_tex, pixL, 0);
		if (!rt_is_sky_depth(dL, is_rev)) {
			hasL = true;
			pL = rt_world_pos_from_depth((vec2<f32>(pixL) + vec2<f32>(0.5)) * inv_sz, dL, u_shadow.inv_view_proj);
		}
	}
	if (pix.x + 1 < dims.x) {
		let pixR = vec2<i32>(pix.x + 1, pix.y);
		let dR = textureLoad(depth_tex, pixR, 0);
		if (!rt_is_sky_depth(dR, is_rev)) {
			hasR = true;
			pR = rt_world_pos_from_depth((vec2<f32>(pixR) + vec2<f32>(0.5)) * inv_sz, dR, u_shadow.inv_view_proj);
		}
	}
	if (pix.y > 0) {
		let pixU = vec2<i32>(pix.x, pix.y - 1);
		let dU = textureLoad(depth_tex, pixU, 0);
		if (!rt_is_sky_depth(dU, is_rev)) {
			hasU = true;
			pU = rt_world_pos_from_depth((vec2<f32>(pixU) + vec2<f32>(0.5)) * inv_sz, dU, u_shadow.inv_view_proj);
		}
	}
	if (pix.y + 1 < dims.y) {
		let pixD = vec2<i32>(pix.x, pix.y + 1);
		let dD = textureLoad(depth_tex, pixD, 0);
		if (!rt_is_sky_depth(dD, is_rev)) {
			hasD = true;
			pD = rt_world_pos_from_depth((vec2<f32>(pixD) + vec2<f32>(0.5)) * inv_sz, dD, u_shadow.inv_view_proj);
		}
	}

	if ((!hasL && !hasR) || (!hasU && !hasD)) {
		return fallback_n;
	}
	var dx: vec3<f32>;
	if (hasL && hasR) {
		let d_r = pR - pC;
		let d_l = pC - pL;
		dx = select(d_r, d_l, dot(d_l, d_l) < dot(d_r, d_r));
	} else if (hasR) {
		dx = pR - pC;
	} else {
		dx = pC - pL;
	}
	var dy: vec3<f32>;
	if (hasU && hasD) {
		let d_u = pU - pC;
		let d_d = pC - pD;
		dy = select(d_u, d_d, dot(d_d, d_d) < dot(d_u, d_u));
	} else if (hasU) {
		dy = pU - pC;
	} else {
		dy = pC - pD;
	}
	var n = rt_safe_normalize(cross(dx, dy), fallback_n);
	if (dot(n, to_cam) < 0.0) {
		n = -n;
	}
	return n;
}

fn trace_shadow_ray(origin: vec3<f32>, dir: vec3<f32>, t_min: f32, t_max: f32, mask: u32, ray_flags: u32) -> f32 {
	if (!(t_max > t_min)) {
		return 1.0;
	}
	var q: ray_query;
	rayQueryInitialize(&q, rt_tlas, RayDesc(ray_flags, mask, t_min, t_max, origin, dir));
	while (rayQueryProceed(&q)) {
		let cand = rayQueryGetCandidateIntersection(&q);
		if (rt_confirm_candidate(cand, true)) {
			rayQueryConfirmIntersection(&q);
		}
	}
	let hit = rayQueryGetCommittedIntersection(&q);
	if (hit.kind != RAY_QUERY_INTERSECTION_NONE) {
		return 0.0;
	}
	return 1.0;
}

fn eval_shadow_light(light: RTShadowLightGPU, world_pos: vec3<f32>, normal: vec3<f32>, pix: vec2<f32>, base_t_min: f32, spp: u32, frame_idx: u32, light_idx: u32, ray_flags: u32) -> f32 {
	let kind = light.meta.x;
	let mask = light.meta.y;
	let origin = world_pos + normal * base_t_min;
	var vis_sum: f32 = 0.0;
	var valid_samples: f32 = 0.0;

	for (var s: u32 = 0u; s < 16u; s = s + 1u) {
		if (s >= spp) {
			break;
		}
		let xi = rt_r2_sample(pix, frame_idx + light_idx * 31u, s);
		if (kind == 0u) {
			// Directional light
			let base_to_light = -light.dir_angle.xyz;
			let ang_diam = light.dir_angle.w;
			var ray_dir = base_to_light;
			if (ang_diam > 1e-5) {
				let half_ang = min(ang_diam * 0.5, 1.5);
				let max_r = tan(half_ang);
				let r = sqrt(xi.x) * max_r;
				let phi = xi.y * RT_TWO_PI;
				let onb = rt_build_onb(base_to_light);
				ray_dir = rt_safe_normalize(base_to_light + onb[0] * (r * cos(phi)) + onb[1] * (r * sin(phi)), base_to_light);
			}
			if (dot(normal, ray_dir) <= 0.0) {
				valid_samples = valid_samples + 1.0;
				continue;
			}
			let t_max = select(10000.0, light.pos_range.w, light.pos_range.w > 0.0);
			vis_sum = vis_sum + trace_shadow_ray(origin, ray_dir, base_t_min, t_max, mask, ray_flags);
			valid_samples = valid_samples + 1.0;
		} else if (kind == 1u || kind == 2u) {
			// Point (1) or Spot (2)
			let to_center = light.pos_range.xyz - world_pos;
			let dist_center = length(to_center);
			if (dist_center <= 1e-5) {
				vis_sum = vis_sum + 1.0;
				valid_samples = valid_samples + 1.0;
				continue;
			}
			if (light.pos_range.w > 0.0 && dist_center >= light.pos_range.w) {
				valid_samples = valid_samples + 1.0;
				continue;
			}
			let center_dir = to_center / dist_center;
			if (kind == 2u) {
				let cos_outer = bitcast<f32>(light.meta.w);
				if (dot(light.dir_angle.xyz, -center_dir) < cos_outer) {
					valid_samples = valid_samples + 1.0;
					continue;
				}
			}
			var target = light.pos_range.xyz;
			let radius = light.dir_angle.w;
			if (radius > 1e-5) {
				let onb = rt_build_onb(center_dir);
				let r = sqrt(xi.x) * radius;
				let phi = xi.y * RT_TWO_PI;
				target = target + onb[0] * (r * cos(phi)) + onb[1] * (r * sin(phi));
			}
			let to_target = target - origin;
			let dist = length(to_target);
			if (dist <= base_t_min * 2.0) {
				vis_sum = vis_sum + 1.0;
				valid_samples = valid_samples + 1.0;
				continue;
			}
			let ray_dir = to_target / dist;
			if (dot(normal, ray_dir) <= 0.0) {
				valid_samples = valid_samples + 1.0;
				continue;
			}
			vis_sum = vis_sum + trace_shadow_ray(origin, ray_dir, base_t_min, dist - base_t_min, mask, ray_flags);
			valid_samples = valid_samples + 1.0;
		} else {
			// Area light (3): rect (shape=0) or disk (shape=1)
			let w = light.right_width.w;
			let h = light.up_height.w;
			var lx: f32 = (xi.x - 0.5) * w;
			var ly: f32 = (xi.y - 0.5) * h;
			if (light.meta.z == 1u) {
				let r = sqrt(xi.x) * 0.5;
				let phi = xi.y * RT_TWO_PI;
				lx = r * cos(phi) * w;
				ly = r * sin(phi) * h;
			}
			let target = light.pos_range.xyz + light.right_width.xyz * lx + light.up_height.xyz * ly;
			let to_target = target - origin;
			let dist = length(to_target);
			if (dist <= base_t_min * 2.0) {
				vis_sum = vis_sum + 1.0;
				valid_samples = valid_samples + 1.0;
				continue;
			}
			if (light.pos_range.w > 0.0 && dist >= light.pos_range.w) {
				valid_samples = valid_samples + 1.0;
				continue;
			}
			let ray_dir = to_target / dist;
			// One-sided area emitter faces along light.dir_angle.xyz.
			if (dot(normal, ray_dir) <= 0.0 || dot(light.dir_angle.xyz, -ray_dir) <= 0.0) {
				valid_samples = valid_samples + 1.0;
				continue;
			}
			vis_sum = vis_sum + trace_shadow_ray(origin, ray_dir, base_t_min, dist - base_t_min, mask, ray_flags);
			valid_samples = valid_samples + 1.0;
		}
	}
	if (valid_samples <= 0.0) {
		return 1.0;
	}
	return clamp(vis_sum / valid_samples, 0.0, 1.0);
}

@compute @workgroup_size(8, 8, 1)
fn cs_rt_shadow(@builtin(global_invocation_id) gid: vec3<u32>) {
	let w = u32(u_shadow.viewport_params.x);
	let h = u32(u_shadow.viewport_params.y);
	if (gid.x >= w || gid.y >= h) {
		return;
	}
	let pix = vec2<i32>(i32(gid.x), i32(gid.y));
	let dims = vec2<i32>(i32(w), i32(h));
	let is_rev = (u_shadow.flags_u.w & 1u) != 0u;
	let d = textureLoad(depth_tex, pix, 0);
	if (rt_is_sky_depth(d, is_rev)) {
		textureStore(out_shadow, pix, vec4<f32>(1.0, 1.0, 1.0, 1.0));
		return;
	}
	let uv = (vec2<f32>(gid.xy) + vec2<f32>(0.5)) * u_shadow.viewport_params.zw;
	let world_pos = rt_world_pos_from_depth(uv, d, u_shadow.inv_view_proj);
	let normal = shadow_reconstruct_normal(pix, dims, world_pos, is_rev);
	let cam_dist = length(world_pos - u_shadow.cam_pos_bias.xyz);
	let bias = max(u_shadow.cam_pos_bias.w, u_shadow.cam_pos_bias.w * (1.0 + cam_dist * 0.05));

	let light_count = min(u_shadow.flags_u.x, 4u);
	let spp = max(u_shadow.flags_u.y, 1u);
	let frame_idx = u_shadow.flags_u.z;
	let pix_f = vec2<f32>(gid.xy);
	var ray_flags = RAY_FLAG_TERMINATE_ON_FIRST_HIT;
	if ((u_shadow.flags_u.w & 8u) != 0u) {
		ray_flags = ray_flags | RAY_FLAG_CULL_BACK_FACING;
	}

	if (light_count == 0u) {
		textureStore(out_shadow, pix, vec4<f32>(1.0, 1.0, 1.0, 1.0));
		return;
	}
	let v0 = eval_shadow_light(u_shadow.lights[0], world_pos, normal, pix_f, bias, spp, frame_idx, 0u, ray_flags);
	if (light_count == 1u) {
		textureStore(out_shadow, pix, vec4<f32>(v0, v0, v0, 1.0));
		return;
	}
	var v1: f32 = 1.0;
	var v2: f32 = 1.0;
	var v3: f32 = 1.0;
	if (light_count > 1u) {
		v1 = eval_shadow_light(u_shadow.lights[1], world_pos, normal, pix_f, bias, spp, frame_idx, 1u, ray_flags);
	}
	if (light_count > 2u) {
		v2 = eval_shadow_light(u_shadow.lights[2], world_pos, normal, pix_f, bias, spp, frame_idx, 2u, ray_flags);
	}
	if (light_count > 3u) {
		v3 = eval_shadow_light(u_shadow.lights[3], world_pos, normal, pix_f, bias, spp, frame_idx, 3u, ray_flags);
	}
	textureStore(out_shadow, pix, vec4<f32>(v0, v1, v2, v3));
}
`

// RTShadowPass traces crisp and soft shadow visibility masks against a
// [RayTracingScene] using WGSL RayQuery compute shaders.
type RTShadowPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	label     string
	retained  bool
	width     uint32
	height    uint32
	closed    bool

	ring        *rtUniformRing
	ioLayout    *gpu.BindGroupLayout
	pipe        *gpu.ComputePipeline
	fallbackNrm *gpu.Texture
	baseTrack   []uint64

	outScope *core.Scope
	outTex   *gpu.Texture
	outTrack uint64

	ioScope   *core.Scope
	ioBG      *gpu.BindGroup
	ioDepth   *gpu.Texture
	ioNormal  *gpu.Texture
	ioOutput  *gpu.Texture
	retired   []rtRetiredScope
	scratchUB [rtShadowUniformSize]byte
}

// NewRTShadowPass creates an [RTShadowPass] paired with scene's bind group
// layout. Returns an error wrapping [ErrRayQueryUnsupported] if dev does not
// support [SupportsRayTracing].
func NewRTShadowPass(cx *core.Scope, dev *gpu.Device, scene *RayTracingScene, opts RTShadowPassOptions) (*RTShadowPass, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if !SupportsRayTracing(dev) {
		return nil, fmt.Errorf("%w: RTShadowPass requires RayQuery, compute, and storage textures", ErrRayQueryUnsupported)
	}
	if scene == nil || !scene.Valid() {
		return nil, fmt.Errorf("%w: valid RayTracingScene is required", ErrInvalidRayTracing)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: shadow pass dimensions %dx%d must be positive", ErrInvalidRayTracing, opts.Width, opts.Height)
	}
	label := opts.Label
	if label == "" {
		label = "raytrace.shadow"
	}

	p := &RTShadowPass{
		cx:       cx,
		dev:      dev,
		label:    label,
		retained: opts.Retained,
		width:    opts.Width,
		height:   opts.Height,
	}
	p.baseScope = rtOwnedChildScope(cx)

	var err error
	p.ring, err = newRTUniformRing(p.baseScope, dev, label+".uniform", rtShadowUniformSize, 8, opts.Retained)
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	rtRunInScope(p.baseScope, func() {
		p.ioLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".io_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
			},
		})
		if err != nil {
			return
		}
		var nTrack uint64
		p.fallbackNrm, nTrack, err = rtCreateFallback1x1(p.baseScope, dev, label+".fallback_normal", [4]byte{128, 128, 255, 255}, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, nTrack)

		mod, cErr := gpu.CompileWGSL(rtShadowWGSL)
		if cErr != nil {
			err = cErr
			return
		}
		p.pipe, err = dev.CreateComputePipeline(p.baseScope, gpu.ComputePipelineDesc{
			Label:    label + ".pipe",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "cs_rt_shadow"},
			Layouts:  []*gpu.BindGroupLayout{scene.BindGroupLayout(), p.ring.layout, p.ioLayout},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, trackGPUPipeline(p.baseScope, label+".pipe", rayTraceResourceOwner))
		if p.baseScope != nil {
			p.baseScope.Cleanup(func() {
				p.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocOutput(opts.Width, opts.Height); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *RTShadowPass) allocOutput(w, h uint32) error {
	scope := rtOwnedChildScope(p.baseScope)
	tex, track, err := rtCreateStorageRGBA16F(scope, p.dev, p.label+".out", w, h, p.retained)
	if err != nil {
		untrackGPUResource(track)
		if tex != nil {
			_ = tex.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if p.outTex != nil {
		p.retired = append(p.retired, rtRetiredScope{
			scope:    p.outScope,
			textures: []*gpu.Texture{p.outTex},
			trackIDs: []uint64{p.outTrack},
		})
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
		p.ioBG = nil
		p.ioScope = nil
	}
	p.outScope = scope
	p.outTex = tex
	p.outTrack = track
	p.width = w
	p.height = h
	return nil
}

// Output returns the pass's owned [gpu.FormatRGBA16Float] shadow visibility texture.
func (p *RTShadowPass) Output() *gpu.Texture {
	if p == nil {
		return nil
	}
	return p.outTex
}

// Width returns the current output width in texels.
func (p *RTShadowPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the current output height in texels.
func (p *RTShadowPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether p is open and ready to execute.
func (p *RTShadowPass) Valid() bool {
	return p != nil && !p.closed && p.pipe != nil && p.pipe.Valid() && p.outTex != nil && p.outTex.Valid()
}

// Resize reallocates p's output texture to w x h, retiring the previous texture
// safely until [RTShadowPass.BeginFrame] or [RTShadowPass.Close].
func (p *RTShadowPass) Resize(w, h uint32) error {
	if !p.Valid() {
		return fmt.Errorf("%w: RTShadowPass is closed", ErrInvalidRayTracing)
	}
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: shadow pass dimensions %dx%d must be positive", ErrInvalidRayTracing, w, h)
	}
	if w == p.width && h == p.height {
		return nil
	}
	return p.allocOutput(w, h)
}

func (p *RTShadowPass) ensureIOBindGroup(depth, normal, out *gpu.Texture) (*gpu.BindGroup, error) {
	if normal == nil {
		normal = p.fallbackNrm
	}
	if p.ioBG != nil && p.ioBG.Valid() && p.ioDepth == depth && p.ioNormal == normal && p.ioOutput == out {
		return p.ioBG, nil
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
		p.ioBG = nil
		p.ioScope = nil
	}
	scope := rtOwnedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	rtRunInScope(scope, func() {
		bg, err = p.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  p.label + ".io_bg",
			Layout: p.ioLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: depth},
				{Binding: 1, Texture: normal},
				{Binding: 2, Texture: out},
			},
		})
	})
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return nil, err
	}
	p.ioScope = scope
	p.ioBG = bg
	p.ioDepth = depth
	p.ioNormal = normal
	p.ioOutput = out
	return bg, nil
}

// Execute records the ray-traced shadow compute pass onto target (*gpu.Encoder
// or *gpu.Frame) without calling dev.Submit.
func (p *RTShadowPass) Execute(target any, in RTShadowInput) (*gpu.Texture, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("%w: RTShadowPass is closed", ErrInvalidRayTracing)
	}
	ct, ok := target.(rtComputeTarget)
	if !ok || ct == nil {
		return nil, fmt.Errorf("%w: target must be *gpu.Encoder or *gpu.Frame", ErrInvalidRayTracing)
	}
	if in.Scene == nil || !in.Scene.Valid() || in.Scene.BindGroup() == nil {
		return nil, fmt.Errorf("%w: RayTracingScene must be built before RTShadowPass.Execute", ErrInvalidRayTracing)
	}
	if in.Depth == nil || !in.Depth.Valid() {
		return nil, fmt.Errorf("%w: valid Depth texture is required", ErrInvalidRayTracing)
	}
	if !finiteMat4(in.InvViewProj) {
		return nil, fmt.Errorf("%w: InvViewProj contains non-finite values", ErrInvalidRayTracing)
	}
	if !finite3(in.CameraPos) {
		return nil, fmt.Errorf("%w: CameraPos contains non-finite values", ErrInvalidRayTracing)
	}
	invView := in.InvView
	if rtIsZeroMat4(invView) {
		invView = math3d.Mat4Identity()
	}
	if !finiteMat4(invView) {
		return nil, fmt.Errorf("%w: InvView contains non-finite values", ErrInvalidRayTracing)
	}

	outTex := in.Output
	w, h := p.width, p.height
	if outTex == nil {
		outTex = p.outTex
	} else {
		if !outTex.Valid() {
			return nil, fmt.Errorf("%w: invalid Output texture", ErrInvalidRayTracing)
		}
		desc := outTex.Desc()
		w, h = desc.Width, desc.Height
	}
	dDesc := in.Depth.Desc()
	if dDesc.Width != w || dDesc.Height != h {
		return nil, fmt.Errorf("%w: Depth dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, dDesc.Width, dDesc.Height, w, h)
	}
	if in.Depth == outTex {
		return nil, fmt.Errorf("%w: Output texture must not alias Depth", ErrInvalidRayTracing)
	}
	if in.Normal != nil {
		if !in.Normal.Valid() {
			return nil, fmt.Errorf("%w: invalid Normal texture", ErrInvalidRayTracing)
		}
		if in.Normal == outTex {
			return nil, fmt.Errorf("%w: Output texture must not alias Normal", ErrInvalidRayTracing)
		}
		nDesc := in.Normal.Desc()
		if nDesc.Width != w || nDesc.Height != h {
			return nil, fmt.Errorf("%w: Normal dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, nDesc.Width, nDesc.Height, w, h)
		}
	}

	spp := in.SamplesPerPixel
	if spp == 0 {
		spp = 1
	} else if spp > 16 {
		spp = 16
	}
	bias := in.Bias
	if !finite(bias) || bias <= 0 {
		bias = 0.01
	}
	lightCount := len(in.Lights)
	if lightCount > MaxRTShadowLights {
		lightCount = MaxRTShadowLights
	}

	var flags uint32
	if in.ReversedZ {
		flags |= 1 << 0
	}
	if in.Normal != nil && in.Normal.Valid() {
		flags |= 1 << 1
	}
	if in.NormalsInWorldSpace {
		flags |= 1 << 2
	}
	if in.CullBackFaces {
		flags |= 1 << 3
	}

	buf := p.scratchUB[:]
	clear(buf)
	rtPutMat4(buf[0:], in.InvViewProj)
	rtPutMat4(buf[64:], invView)
	rtPutVec4(buf[128:], in.CameraPos.X, in.CameraPos.Y, in.CameraPos.Z, bias)
	rtPutVec4(buf[144:], float32(w), float32(h), 1.0/float32(w), 1.0/float32(h))
	rtPutUvec4(buf[160:], uint32(lightCount), spp, in.FrameIndex, flags)

	for i := range lightCount {
		l := in.Lights[i]
		if l.Kind != RTShadowLightDirectional && !finite3(l.Position) {
			return nil, fmt.Errorf("%w: light %d Position contains non-finite values", ErrInvalidRayTracing, i)
		}
		off := 192 + i*80
		dir := l.Direction
		if !finite3(dir) || dir.LenSq() <= 1e-12 {
			dir = math3d.Vec3{X: 0, Y: -1, Z: 0}
		} else {
			dir = dir.Norm()
		}
		rng := l.Range
		if !finite(rng) || rng < 0 {
			rng = 0
		}
		var angOrRad float32
		if l.Kind == RTShadowLightDirectional {
			angOrRad = l.AngularDiameter
			if !finite(angOrRad) || angOrRad < 0 {
				angOrRad = 0
			}
		} else {
			angOrRad = l.Radius
			if !finite(angOrRad) || angOrRad < 0 {
				angOrRad = 0
			}
		}
		right, up := rtAreaOrthonormal(dir, l.Right)
		aw, ah := l.Width, l.Height
		if !finite(aw) || aw < 0 {
			aw = 0
		}
		if !finite(ah) || ah < 0 {
			ah = 0
		}
		mask := uint32(l.ShadowMask)
		if mask == 0 {
			mask = uint32(RTInstanceMaskAll)
		}
		cosOuter := float32(0)
		if l.Kind == RTShadowLightSpot {
			outer := l.OuterConeAngle
			if !finite(outer) || outer <= 0 {
				outer = math.Pi / 4
			} else if outer > math.Pi {
				outer = math.Pi
			}
			cosOuter = float32(math.Cos(float64(outer)))
		}
		rtPutVec4(buf[off+0:], l.Position.X, l.Position.Y, l.Position.Z, rng)
		rtPutVec4(buf[off+16:], dir.X, dir.Y, dir.Z, angOrRad)
		rtPutVec4(buf[off+32:], right.X, right.Y, right.Z, aw)
		rtPutVec4(buf[off+48:], up.X, up.Y, up.Z, ah)
		rtPutUvec4(buf[off+64:], uint32(l.Kind), mask, uint32(l.AreaShape), math.Float32bits(cosOuter))
	}

	uBG, uOff, err := p.ring.writeSlot(buf)
	if err != nil {
		return nil, err
	}
	ioBG, err := p.ensureIOBindGroup(in.Depth, in.Normal, outTex)
	if err != nil {
		return nil, err
	}

	pass := ct.BeginComputePass()
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(0, in.Scene.BindGroup())
	pass.SetBindGroup(1, uBG, uOff)
	pass.SetBindGroup(2, ioBG)
	dErr := rtDispatch2D(pass, w, h)
	pass.End()
	if dErr != nil {
		return nil, dErr
	}
	return outTex, nil
}

func rtAreaOrthonormal(dir, right math3d.Vec3) (math3d.Vec3, math3d.Vec3) {
	if right.LenSq() <= 1e-12 {
		if math.Abs(float64(dir.Y)) > 0.99 {
			right = math3d.Vec3{X: 1, Y: 0, Z: 0}
		} else {
			right = math3d.Vec3{X: 0, Y: 1, Z: 0}
		}
	}
	perp := right.Sub(dir.Scale(right.Dot(dir)))
	if perp.LenSq() <= 1e-12 {
		if math.Abs(float64(dir.Y)) > 0.99 {
			perp = math3d.Vec3{X: 1, Y: 0, Z: 0}.Cross(dir)
		} else {
			perp = math3d.Vec3{X: 0, Y: 1, Z: 0}.Cross(dir)
		}
	}
	r := perp.Norm()
	u := r.Cross(dir).Norm()
	return r, u
}

// BeginFrame resets dynamic uniform offsets and frees retired GPU objects.
func (p *RTShadowPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.ring.beginFrame()
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = p.retired[:0]
}

// Close releases all GPU resources owned by p and untracks them from [Resources].
func (p *RTShadowPass) Close() error {
	if p == nil {
		return nil
	}
	p.closeInternal(false)
	return nil
}

func (p *RTShadowPass) closeInternal(fromCleanup bool) {
	if p.closed {
		return
	}
	p.closed = true
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = nil
	if p.ioBG != nil {
		_ = p.ioBG.Close()
		p.ioBG = nil
	}
	if p.ioScope != nil && !fromCleanup {
		p.ioScope.Dispose()
		p.ioScope = nil
	}
	if p.outTex != nil {
		_ = p.outTex.Close()
		p.outTex = nil
	}
	untrackGPUResource(p.outTrack)
	p.outTrack = 0
	if p.outScope != nil && !fromCleanup {
		p.outScope.Dispose()
		p.outScope = nil
	}
	if p.ring != nil {
		_ = p.ring.Close()
		p.ring = nil
	}
	if p.pipe != nil {
		_ = p.pipe.Close()
		p.pipe = nil
	}
	if p.fallbackNrm != nil {
		_ = p.fallbackNrm.Close()
		p.fallbackNrm = nil
	}
	if p.ioLayout != nil {
		_ = p.ioLayout.Close()
		p.ioLayout = nil
	}
	for _, id := range p.baseTrack {
		untrackGPUResource(id)
	}
	p.baseTrack = nil
	if p.baseScope != nil && !fromCleanup {
		p.baseScope.Dispose()
		p.baseScope = nil
	}
}

// ============================================================================
// 2. RTReflectionPass
// ============================================================================

// RTReflectionPassOptions configures [NewRTReflectionPass].
type RTReflectionPassOptions struct {
	Label    string
	Width    uint32
	Height   uint32
	Retained bool
}

// RTReflectionInput configures one [RTReflectionPass.Execute] dispatch.
type RTReflectionInput struct {
	Scene               *RayTracingScene
	Depth               *gpu.Texture
	NormalRoughness     *gpu.Texture // optional: RGB=encoded normal, A=roughness
	NormalsInWorldSpace bool
	InvViewProj         math3d.Mat4
	InvView             math3d.Mat4
	CameraPos           math3d.Vec3
	ReversedZ           bool

	MaxDistance      float32 // default 100
	RoughnessCutoff  float32 // default 0.6
	DefaultRoughness float32 // used when NormalRoughness == nil; default 0.04
	Bias             float32 // default 0.01
	SamplesPerPixel  uint32  // default 1, max 8
	Intensity        float32 // default 1.0
	FireflyClamp     float32 // default 10.0
	RayMask          uint8   // default 0xFF
	FrameIndex       uint32

	// Environment / sky miss fallback colors (linear RGB).
	SkyZenithColor  math3d.Vec3 // default (0.20, 0.45, 0.85)
	SkyHorizonColor math3d.Vec3 // default (0.65, 0.78, 0.92)
	SkyGroundColor  math3d.Vec3 // default (0.14, 0.13, 0.12)
	SkyIntensity    float32     // default 1.0

	// Direct lighting used to shade reflected hit surfaces.
	KeyLightDir   math3d.Vec3 // light travel direction; default (0, -1, 0)
	KeyLightColor math3d.Vec3 // linear RGB * intensity; default (1, 1, 1)
	AmbientColor  math3d.Vec3 // linear RGB fill; default (0.25, 0.25, 0.28)
	CullBackFaces bool

	Output *gpu.Texture
}

const rtReflectionWGSL = rtScenePreludeWGSL + `
struct RTReflectionUniform {
	inv_view_proj: mat4x4<f32>,
	inv_view: mat4x4<f32>,
	cam_pos_bias: vec4<f32>,     // xyz=cam_pos, w=bias
	viewport_params: vec4<f32>,  // x=w, y=h, z=1/w, w=1/h
	trace_params: vec4<f32>,     // x=max_dist, y=roughness_cutoff, z=intensity, w=firefly_clamp
	sky_zenith: vec4<f32>,       // xyz=zenith, w=sky_intensity
	sky_horizon: vec4<f32>,      // xyz=horizon, w=default_roughness
	sky_ground: vec4<f32>,       // xyz=ground, w=0
	key_dir: vec4<f32>,          // xyz=to_light_unit, w=0
	key_color: vec4<f32>,        // xyz=key_rgb, w=0
	ambient_flags: vec4<f32>,    // xyz=ambient_rgb, w=0
	flags_u: vec4<u32>,          // x=spp, y=frame_idx, z=ray_mask, w=flags (bit0=revZ, bit1=hasNormal, bit2=worldNorm, bit3=cullBack)
}

@group(1) @binding(0) var<uniform> u_refl: RTReflectionUniform;
@group(2) @binding(0) var depth_tex: texture_depth_2d;
@group(2) @binding(1) var normal_tex: texture_2d<f32>;
@group(2) @binding(2) var out_refl: texture_storage_2d<rgba16float, write>;

fn refl_reconstruct_normal_roughness(pix: vec2<i32>, dims: vec2<i32>, pC: vec3<f32>, is_rev: bool) -> vec4<f32> {
	let has_normal = (u_refl.flags_u.w & 2u) != 0u;
	let world_norm = (u_refl.flags_u.w & 4u) != 0u;
	if (has_normal) {
		let s = textureLoad(normal_tex, pix, 0);
		let enc = s.rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (dot(enc, enc) > 1e-10) {
			var n = normalize(enc);
			if (!world_norm) {
				n = rt_safe_normalize((u_refl.inv_view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 1.0, 0.0));
			}
			return vec4<f32>(n, clamp(s.a, 0.0, 1.0));
		}
	}
	let inv_sz = u_refl.viewport_params.zw;
	let to_cam = u_refl.cam_pos_bias.xyz - pC;
	let fallback_n = rt_safe_normalize(to_cam, vec3<f32>(0.0, 1.0, 0.0));

	var hasL = false;
	var hasR = false;
	var hasU = false;
	var hasD = false;
	var pL = pC;
	var pR = pC;
	var pU = pC;
	var pD = pC;

	if (pix.x > 0) {
		let pixL = vec2<i32>(pix.x - 1, pix.y);
		let dL = textureLoad(depth_tex, pixL, 0);
		if (!rt_is_sky_depth(dL, is_rev)) {
			hasL = true;
			pL = rt_world_pos_from_depth((vec2<f32>(pixL) + vec2<f32>(0.5)) * inv_sz, dL, u_refl.inv_view_proj);
		}
	}
	if (pix.x + 1 < dims.x) {
		let pixR = vec2<i32>(pix.x + 1, pix.y);
		let dR = textureLoad(depth_tex, pixR, 0);
		if (!rt_is_sky_depth(dR, is_rev)) {
			hasR = true;
			pR = rt_world_pos_from_depth((vec2<f32>(pixR) + vec2<f32>(0.5)) * inv_sz, dR, u_refl.inv_view_proj);
		}
	}
	if (pix.y > 0) {
		let pixU = vec2<i32>(pix.x, pix.y - 1);
		let dU = textureLoad(depth_tex, pixU, 0);
		if (!rt_is_sky_depth(dU, is_rev)) {
			hasU = true;
			pU = rt_world_pos_from_depth((vec2<f32>(pixU) + vec2<f32>(0.5)) * inv_sz, dU, u_refl.inv_view_proj);
		}
	}
	if (pix.y + 1 < dims.y) {
		let pixD = vec2<i32>(pix.x, pix.y + 1);
		let dD = textureLoad(depth_tex, pixD, 0);
		if (!rt_is_sky_depth(dD, is_rev)) {
			hasD = true;
			pD = rt_world_pos_from_depth((vec2<f32>(pixD) + vec2<f32>(0.5)) * inv_sz, dD, u_refl.inv_view_proj);
		}
	}

	if ((!hasL && !hasR) || (!hasU && !hasD)) {
		return vec4<f32>(fallback_n, u_refl.sky_horizon.w);
	}
	var dx: vec3<f32>;
	if (hasL && hasR) {
		let d_r = pR - pC;
		let d_l = pC - pL;
		dx = select(d_r, d_l, dot(d_l, d_l) < dot(d_r, d_r));
	} else if (hasR) {
		dx = pR - pC;
	} else {
		dx = pC - pL;
	}
	var dy: vec3<f32>;
	if (hasU && hasD) {
		let d_u = pU - pC;
		let d_d = pC - pD;
		dy = select(d_u, d_d, dot(d_d, d_d) < dot(d_u, d_u));
	} else if (hasU) {
		dy = pU - pC;
	} else {
		dy = pC - pD;
	}
	var n = rt_safe_normalize(cross(dx, dy), fallback_n);
	if (dot(n, to_cam) < 0.0) {
		n = -n;
	}
	return vec4<f32>(n, u_refl.sky_horizon.w);
}

fn eval_sky_miss(dir: vec3<f32>) -> vec3<f32> {
	let y = clamp(dir.y, -1.0, 1.0);
	var col: vec3<f32>;
	if (y >= 0.0) {
		let t = sqrt(y);
		col = mix(u_refl.sky_horizon.xyz, u_refl.sky_zenith.xyz, t);
	} else {
		let t = clamp(-y * 2.0, 0.0, 1.0);
		col = mix(u_refl.sky_horizon.xyz, u_refl.sky_ground.xyz, t);
	}
	return col * u_refl.sky_zenith.w;
}

fn sample_ggx_half_vector(xi: vec2<f32>, n: vec3<f32>, roughness: f32) -> vec3<f32> {
	let a = max(roughness * roughness, 0.0016);
	let a2 = a * a;
	let phi = RT_TWO_PI * xi.x;
	let denom = max(1.0 + (a2 - 1.0) * xi.y, 1e-6);
	let cos_theta = sqrt(clamp((1.0 - xi.y) / denom, 0.0, 1.0));
	let sin_theta = sqrt(max(1.0 - cos_theta * cos_theta, 0.0));
	let h_local = vec3<f32>(cos(phi) * sin_theta, sin(phi) * sin_theta, cos_theta);
	let onb = rt_build_onb(n);
	return rt_safe_normalize(onb[0] * h_local.x + onb[1] * h_local.y + onb[2] * h_local.z, n);
}

fn clamp_firefly(c: vec3<f32>, limit: f32) -> vec3<f32> {
	if (!(limit > 0.0)) {
		return c;
	}
	let lum = dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
	if (lum > limit && lum > 1e-6) {
		return c * (limit / lum);
	}
	return c;
}

@compute @workgroup_size(8, 8, 1)
fn cs_rt_reflection(@builtin(global_invocation_id) gid: vec3<u32>) {
	let w = u32(u_refl.viewport_params.x);
	let h = u32(u_refl.viewport_params.y);
	if (gid.x >= w || gid.y >= h) {
		return;
	}
	let pix = vec2<i32>(i32(gid.x), i32(gid.y));
	let dims = vec2<i32>(i32(w), i32(h));
	let is_rev = (u_refl.flags_u.w & 1u) != 0u;
	let d = textureLoad(depth_tex, pix, 0);
	if (rt_is_sky_depth(d, is_rev)) {
		textureStore(out_refl, pix, vec4<f32>(0.0, 0.0, 0.0, 0.0));
		return;
	}
	let uv = (vec2<f32>(gid.xy) + vec2<f32>(0.5)) * u_refl.viewport_params.zw;
	let world_pos = rt_world_pos_from_depth(uv, d, u_refl.inv_view_proj);
	let nr = refl_reconstruct_normal_roughness(pix, dims, world_pos, is_rev);
	let normal = nr.xyz;
	let roughness = nr.w;
	let cutoff = u_refl.trace_params.y;
	if (roughness >= cutoff) {
		textureStore(out_refl, pix, vec4<f32>(0.0, 0.0, 0.0, 0.0));
		return;
	}

	let to_cam = u_refl.cam_pos_bias.xyz - world_pos;
	let cam_dist = length(to_cam);
	let v_dir = rt_safe_normalize(to_cam, normal);
	let bias = max(u_refl.cam_pos_bias.w, u_refl.cam_pos_bias.w * (1.0 + cam_dist * 0.05));
	let origin = world_pos + normal * bias;
	let max_dist = u_refl.trace_params.x;
	let mask = u_refl.flags_u.z;
	let spp = max(u_refl.flags_u.x, 1u);
	let frame_idx = u_refl.flags_u.y;
	let firefly = u_refl.trace_params.w;
	let pix_f = vec2<f32>(gid.xy);
	let inst_len = arrayLength(&rt_instances);

	var ray_flags = RAY_FLAG_NONE;
	if ((u_refl.flags_u.w & 8u) != 0u) {
		ray_flags = ray_flags | RAY_FLAG_CULL_BACK_FACING;
	}

	var acc = vec3<f32>(0.0, 0.0, 0.0);
	for (var s: u32 = 0u; s < 8u; s = s + 1u) {
		if (s >= spp) {
			break;
		}
		var r_dir: vec3<f32>;
		if (roughness <= 0.04) {
			r_dir = rt_safe_normalize(reflect(-v_dir, normal), normal);
		} else {
			let xi = rt_r2_sample(pix_f, frame_idx, s);
			let h_vec = sample_ggx_half_vector(xi, normal, roughness);
			r_dir = rt_safe_normalize(reflect(-v_dir, h_vec), normal);
			if (dot(r_dir, normal) <= 0.0) {
				r_dir = rt_safe_normalize(reflect(-v_dir, normal), normal);
			}
		}
		// Keep grazing normal-mapped reflections strictly above the surface hemisphere.
		let ndotr = dot(r_dir, normal);
		if (ndotr <= 0.001) {
			r_dir = rt_safe_normalize(r_dir + normal * (0.002 - ndotr), normal);
		}

		var sample_rgb: vec3<f32>;
		if (!(max_dist > bias)) {
			sample_rgb = eval_sky_miss(r_dir);
		} else {
			var q: ray_query;
			rayQueryInitialize(&q, rt_tlas, RayDesc(ray_flags, mask, bias, max_dist, origin, r_dir));
			while (rayQueryProceed(&q)) {
				let cand = rayQueryGetCandidateIntersection(&q);
				if (rt_confirm_candidate(cand, false)) {
					rayQueryConfirmIntersection(&q);
				}
			}
			let hit = rayQueryGetCommittedIntersection(&q);
			if (hit.kind == RAY_QUERY_INTERSECTION_NONE) {
				sample_rgb = eval_sky_miss(r_dir);
			} else if (hit.instance_custom_data < inst_len) {
				let meta = rt_instances[hit.instance_custom_data];
				let hit_n = rt_hit_world_normal(meta, hit, r_dir);
				let ndotl = max(dot(hit_n, u_refl.key_dir.xyz), 0.0);
				let albedo = meta.base_color.rgb;
				let emissive = meta.emissive_cutoff.rgb;
				let metallic = clamp(meta.pbr_params.x, 0.0, 1.0);
				let diffuse_scale = 1.0 - metallic * 0.85;
				sample_rgb = emissive + albedo * diffuse_scale * (u_refl.ambient_flags.xyz + u_refl.key_color.xyz * ndotl);
			} else {
				sample_rgb = u_refl.ambient_flags.xyz;
			}
		}
		acc = acc + clamp_firefly(max(sample_rgb, vec3<f32>(0.0)), firefly);
	}

	let r_start = cutoff * 0.7;
	let fade = 1.0 - smoothstep(r_start, max(cutoff, r_start + 1e-4), roughness);
	let final_rgb = (acc / f32(spp)) * u_refl.trace_params.z * fade;
	textureStore(out_refl, pix, vec4<f32>(final_rgb, clamp(fade, 0.0, 1.0)));
}
`

// RTReflectionPass traces GGX importance-sampled glossy reflections against a
// [RayTracingScene], capturing off-screen and back-facing geometry that
// screen-space [SSRPass] cannot see.
type RTReflectionPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	label     string
	retained  bool
	width     uint32
	height    uint32
	closed    bool

	ring        *rtUniformRing
	ioLayout    *gpu.BindGroupLayout
	pipe        *gpu.ComputePipeline
	fallbackNrm *gpu.Texture
	baseTrack   []uint64

	outScope *core.Scope
	outTex   *gpu.Texture
	outTrack uint64

	ioScope   *core.Scope
	ioBG      *gpu.BindGroup
	ioDepth   *gpu.Texture
	ioNormal  *gpu.Texture
	ioOutput  *gpu.Texture
	retired   []rtRetiredScope
	scratchUB [rtReflectionUniformSize]byte
}

// NewRTReflectionPass creates an [RTReflectionPass] paired with scene. Returns
// an error wrapping [ErrRayQueryUnsupported] if dev does not support
// [SupportsRayTracing].
func NewRTReflectionPass(cx *core.Scope, dev *gpu.Device, scene *RayTracingScene, opts RTReflectionPassOptions) (*RTReflectionPass, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if !SupportsRayTracing(dev) {
		return nil, fmt.Errorf("%w: RTReflectionPass requires RayQuery, compute, and storage textures", ErrRayQueryUnsupported)
	}
	if scene == nil || !scene.Valid() {
		return nil, fmt.Errorf("%w: valid RayTracingScene is required", ErrInvalidRayTracing)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: reflection pass dimensions %dx%d must be positive", ErrInvalidRayTracing, opts.Width, opts.Height)
	}
	label := opts.Label
	if label == "" {
		label = "raytrace.reflection"
	}

	p := &RTReflectionPass{
		cx:       cx,
		dev:      dev,
		label:    label,
		retained: opts.Retained,
		width:    opts.Width,
		height:   opts.Height,
	}
	p.baseScope = rtOwnedChildScope(cx)

	var err error
	p.ring, err = newRTUniformRing(p.baseScope, dev, label+".uniform", rtReflectionUniformSize, 8, opts.Retained)
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	rtRunInScope(p.baseScope, func() {
		p.ioLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".io_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
			},
		})
		if err != nil {
			return
		}
		var nTrack uint64
		p.fallbackNrm, nTrack, err = rtCreateFallback1x1(p.baseScope, dev, label+".fallback_normal", [4]byte{128, 128, 255, 16}, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, nTrack)

		mod, cErr := gpu.CompileWGSL(rtReflectionWGSL)
		if cErr != nil {
			err = cErr
			return
		}
		p.pipe, err = dev.CreateComputePipeline(p.baseScope, gpu.ComputePipelineDesc{
			Label:    label + ".pipe",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "cs_rt_reflection"},
			Layouts:  []*gpu.BindGroupLayout{scene.BindGroupLayout(), p.ring.layout, p.ioLayout},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, trackGPUPipeline(p.baseScope, label+".pipe", rayTraceResourceOwner))
		if p.baseScope != nil {
			p.baseScope.Cleanup(func() {
				p.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocOutput(opts.Width, opts.Height); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *RTReflectionPass) allocOutput(w, h uint32) error {
	scope := rtOwnedChildScope(p.baseScope)
	tex, track, err := rtCreateStorageRGBA16F(scope, p.dev, p.label+".out", w, h, p.retained)
	if err != nil {
		untrackGPUResource(track)
		if tex != nil {
			_ = tex.Close()
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if p.outTex != nil {
		p.retired = append(p.retired, rtRetiredScope{
			scope:    p.outScope,
			textures: []*gpu.Texture{p.outTex},
			trackIDs: []uint64{p.outTrack},
		})
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
		p.ioBG = nil
		p.ioScope = nil
	}
	p.outScope = scope
	p.outTex = tex
	p.outTrack = track
	p.width = w
	p.height = h
	return nil
}

// Output returns the pass's owned [gpu.FormatRGBA16Float] reflection texture.
func (p *RTReflectionPass) Output() *gpu.Texture {
	if p == nil {
		return nil
	}
	return p.outTex
}

// Width returns the current output width in texels.
func (p *RTReflectionPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the current output height in texels.
func (p *RTReflectionPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether p is open and ready to execute.
func (p *RTReflectionPass) Valid() bool {
	return p != nil && !p.closed && p.pipe != nil && p.pipe.Valid() && p.outTex != nil && p.outTex.Valid()
}

// Resize reallocates p's output texture to w x h, retiring the previous texture
// safely until [RTReflectionPass.BeginFrame] or [RTReflectionPass.Close].
func (p *RTReflectionPass) Resize(w, h uint32) error {
	if !p.Valid() {
		return fmt.Errorf("%w: RTReflectionPass is closed", ErrInvalidRayTracing)
	}
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: reflection pass dimensions %dx%d must be positive", ErrInvalidRayTracing, w, h)
	}
	if w == p.width && h == p.height {
		return nil
	}
	return p.allocOutput(w, h)
}

func (p *RTReflectionPass) ensureIOBindGroup(depth, normal, out *gpu.Texture) (*gpu.BindGroup, error) {
	if normal == nil {
		normal = p.fallbackNrm
	}
	if p.ioBG != nil && p.ioBG.Valid() && p.ioDepth == depth && p.ioNormal == normal && p.ioOutput == out {
		return p.ioBG, nil
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
		p.ioBG = nil
		p.ioScope = nil
	}
	scope := rtOwnedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	rtRunInScope(scope, func() {
		bg, err = p.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  p.label + ".io_bg",
			Layout: p.ioLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: depth},
				{Binding: 1, Texture: normal},
				{Binding: 2, Texture: out},
			},
		})
	})
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return nil, err
	}
	p.ioScope = scope
	p.ioBG = bg
	p.ioDepth = depth
	p.ioNormal = normal
	p.ioOutput = out
	return bg, nil
}

// Execute records the ray-traced reflection compute pass onto target
// (*gpu.Encoder or *gpu.Frame) without calling dev.Submit.
func (p *RTReflectionPass) Execute(target any, in RTReflectionInput) (*gpu.Texture, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("%w: RTReflectionPass is closed", ErrInvalidRayTracing)
	}
	ct, ok := target.(rtComputeTarget)
	if !ok || ct == nil {
		return nil, fmt.Errorf("%w: target must be *gpu.Encoder or *gpu.Frame", ErrInvalidRayTracing)
	}
	if in.Scene == nil || !in.Scene.Valid() || in.Scene.BindGroup() == nil {
		return nil, fmt.Errorf("%w: RayTracingScene must be built before RTReflectionPass.Execute", ErrInvalidRayTracing)
	}
	if in.Depth == nil || !in.Depth.Valid() {
		return nil, fmt.Errorf("%w: valid Depth texture is required", ErrInvalidRayTracing)
	}
	if !finiteMat4(in.InvViewProj) {
		return nil, fmt.Errorf("%w: InvViewProj contains non-finite values", ErrInvalidRayTracing)
	}
	if !finite3(in.CameraPos) {
		return nil, fmt.Errorf("%w: CameraPos contains non-finite values", ErrInvalidRayTracing)
	}
	invView := in.InvView
	if rtIsZeroMat4(invView) {
		invView = math3d.Mat4Identity()
	}
	if !finiteMat4(invView) {
		return nil, fmt.Errorf("%w: InvView contains non-finite values", ErrInvalidRayTracing)
	}

	outTex := in.Output
	w, h := p.width, p.height
	if outTex == nil {
		outTex = p.outTex
	} else {
		if !outTex.Valid() {
			return nil, fmt.Errorf("%w: invalid Output texture", ErrInvalidRayTracing)
		}
		desc := outTex.Desc()
		w, h = desc.Width, desc.Height
	}
	dDesc := in.Depth.Desc()
	if dDesc.Width != w || dDesc.Height != h {
		return nil, fmt.Errorf("%w: Depth dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, dDesc.Width, dDesc.Height, w, h)
	}
	if in.Depth == outTex {
		return nil, fmt.Errorf("%w: Output texture must not alias Depth", ErrInvalidRayTracing)
	}
	if in.NormalRoughness != nil {
		if !in.NormalRoughness.Valid() {
			return nil, fmt.Errorf("%w: invalid NormalRoughness texture", ErrInvalidRayTracing)
		}
		if in.NormalRoughness == outTex {
			return nil, fmt.Errorf("%w: Output texture must not alias NormalRoughness", ErrInvalidRayTracing)
		}
		nDesc := in.NormalRoughness.Desc()
		if nDesc.Width != w || nDesc.Height != h {
			return nil, fmt.Errorf("%w: NormalRoughness dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, nDesc.Width, nDesc.Height, w, h)
		}
	}

	maxDist := in.MaxDistance
	if !finite(maxDist) || maxDist <= 0 {
		maxDist = 100
	}
	cutoff := in.RoughnessCutoff
	if !finite(cutoff) || cutoff <= 0 {
		cutoff = 0.6
	}
	if cutoff > 1 {
		cutoff = 1
	}
	defRough := in.DefaultRoughness
	if !finite(defRough) || defRough <= 0 {
		defRough = 0.04
	}
	bias := in.Bias
	if !finite(bias) || bias <= 0 {
		bias = 0.01
	}
	spp := in.SamplesPerPixel
	if spp == 0 {
		spp = 1
	} else if spp > 8 {
		spp = 8
	}
	intensity := in.Intensity
	if !finite(intensity) || intensity <= 0 {
		intensity = 1.0
	}
	firefly := in.FireflyClamp
	if !finite(firefly) || firefly <= 0 {
		firefly = 10.0
	}
	mask := uint32(in.RayMask)
	if mask == 0 {
		mask = uint32(RTInstanceMaskAll)
	}

	zenith := in.SkyZenithColor
	horizon := in.SkyHorizonColor
	ground := in.SkyGroundColor
	if zenith == (math3d.Vec3{}) && horizon == (math3d.Vec3{}) && ground == (math3d.Vec3{}) {
		zenith = math3d.Vec3{X: 0.20, Y: 0.45, Z: 0.85}
		horizon = math3d.Vec3{X: 0.65, Y: 0.78, Z: 0.92}
		ground = math3d.Vec3{X: 0.14, Y: 0.13, Z: 0.12}
	}
	skyInt := in.SkyIntensity
	if !finite(skyInt) || skyInt <= 0 {
		skyInt = 1.0
	}
	keyDir := in.KeyLightDir
	if keyDir.LenSq() <= 1e-12 {
		keyDir = math3d.Vec3{X: 0, Y: -1, Z: 0}
	} else {
		keyDir = keyDir.Norm()
	}
	toKey := keyDir.Scale(-1)
	keyCol := in.KeyLightColor
	if keyCol == (math3d.Vec3{}) {
		keyCol = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	amb := in.AmbientColor
	if amb == (math3d.Vec3{}) {
		amb = math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.28}
	}

	var flags uint32
	if in.ReversedZ {
		flags |= 1 << 0
	}
	if in.NormalRoughness != nil && in.NormalRoughness.Valid() {
		flags |= 1 << 1
	}
	if in.NormalsInWorldSpace {
		flags |= 1 << 2
	}
	if in.CullBackFaces {
		flags |= 1 << 3
	}

	buf := p.scratchUB[:]
	clear(buf)
	rtPutMat4(buf[0:], in.InvViewProj)
	rtPutMat4(buf[64:], invView)
	rtPutVec4(buf[128:], in.CameraPos.X, in.CameraPos.Y, in.CameraPos.Z, bias)
	rtPutVec4(buf[144:], float32(w), float32(h), 1.0/float32(w), 1.0/float32(h))
	rtPutVec4(buf[160:], maxDist, cutoff, intensity, firefly)
	rtPutVec4(buf[176:], zenith.X, zenith.Y, zenith.Z, skyInt)
	rtPutVec4(buf[192:], horizon.X, horizon.Y, horizon.Z, defRough)
	rtPutVec4(buf[208:], ground.X, ground.Y, ground.Z, 0)
	rtPutVec4(buf[224:], toKey.X, toKey.Y, toKey.Z, 0)
	rtPutVec4(buf[240:], keyCol.X, keyCol.Y, keyCol.Z, 0)
	rtPutVec4(buf[256:], amb.X, amb.Y, amb.Z, 0)
	rtPutUvec4(buf[272:], spp, in.FrameIndex, mask, flags)

	uBG, uOff, err := p.ring.writeSlot(buf)
	if err != nil {
		return nil, err
	}
	ioBG, err := p.ensureIOBindGroup(in.Depth, in.NormalRoughness, outTex)
	if err != nil {
		return nil, err
	}

	pass := ct.BeginComputePass()
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(0, in.Scene.BindGroup())
	pass.SetBindGroup(1, uBG, uOff)
	pass.SetBindGroup(2, ioBG)
	dErr := rtDispatch2D(pass, w, h)
	pass.End()
	if dErr != nil {
		return nil, dErr
	}
	return outTex, nil
}

// BeginFrame resets dynamic uniform offsets and frees retired GPU objects.
func (p *RTReflectionPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.ring.beginFrame()
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = p.retired[:0]
}

// Close releases all GPU resources owned by p and untracks them from [Resources].
func (p *RTReflectionPass) Close() error {
	if p == nil {
		return nil
	}
	p.closeInternal(false)
	return nil
}

func (p *RTReflectionPass) closeInternal(fromCleanup bool) {
	if p.closed {
		return
	}
	p.closed = true
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = nil
	if p.ioBG != nil {
		_ = p.ioBG.Close()
		p.ioBG = nil
	}
	if p.ioScope != nil && !fromCleanup {
		p.ioScope.Dispose()
		p.ioScope = nil
	}
	if p.outTex != nil {
		_ = p.outTex.Close()
		p.outTex = nil
	}
	untrackGPUResource(p.outTrack)
	p.outTrack = 0
	if p.outScope != nil && !fromCleanup {
		p.outScope.Dispose()
		p.outScope = nil
	}
	if p.ring != nil {
		_ = p.ring.Close()
		p.ring = nil
	}
	if p.pipe != nil {
		_ = p.pipe.Close()
		p.pipe = nil
	}
	if p.fallbackNrm != nil {
		_ = p.fallbackNrm.Close()
		p.fallbackNrm = nil
	}
	if p.ioLayout != nil {
		_ = p.ioLayout.Close()
		p.ioLayout = nil
	}
	for _, id := range p.baseTrack {
		untrackGPUResource(id)
	}
	p.baseTrack = nil
	if p.baseScope != nil && !fromCleanup {
		p.baseScope.Dispose()
		p.baseScope = nil
	}
}

// ============================================================================
// 3. RTAOPass
// ============================================================================

// RTAOPassOptions configures [NewRTAOPass].
type RTAOPassOptions struct {
	Label    string
	Width    uint32
	Height   uint32
	Retained bool
}

// RTAOInput configures one [RTAOPass.Execute] dispatch.
type RTAOInput struct {
	Scene               *RayTracingScene
	Depth               *gpu.Texture
	Normal              *gpu.Texture // optional; reconstructed from Depth when nil
	NormalsInWorldSpace bool
	InvViewProj         math3d.Mat4
	InvView             math3d.Mat4
	CameraPos           math3d.Vec3
	ReversedZ           bool

	Radius          float32 // world-space max AO ray distance; default 1.5
	Bias            float32 // origin/t_min self-intersection bias; default 0.01
	SamplesPerPixel uint32  // cosine-hemisphere rays per pixel; default 4, max 32
	Intensity       float32 // occlusion strength; default 1.0
	Power           float32 // contrast exponent; default 1.0
	Falloff         float32 // distance attenuation [0, 1]; 0 = binary occlusion, < 0 defaults to 0.5
	RayMask         uint8   // 8-bit TLAS mask; default 0xFF
	CullBackFaces   bool    // when true, traces with RAY_FLAG_CULL_BACK_FACING (instances with DoubleSided disable culling)
	FrameIndex      uint32
	Output          *gpu.Texture
}

const rtAOWGSL = rtScenePreludeWGSL + `
struct RTAOUniform {
	inv_view_proj: mat4x4<f32>,
	inv_view: mat4x4<f32>,
	cam_pos_bias: vec4<f32>,     // xyz=cam_pos, w=bias
	viewport_params: vec4<f32>,  // x=w, y=h, z=1/w, w=1/h
	ao_params: vec4<f32>,        // x=radius, y=intensity, z=power, w=falloff
	flags_u: vec4<u32>,          // x=spp, y=frame_idx, z=ray_mask, w=flags (bit0=revZ, bit1=hasNormal, bit2=worldNorm, bit3=cullBack)
}

@group(1) @binding(0) var<uniform> u_ao: RTAOUniform;
@group(2) @binding(0) var depth_tex: texture_depth_2d;
@group(2) @binding(1) var normal_tex: texture_2d<f32>;
@group(2) @binding(2) var out_ao: texture_storage_2d<rgba16float, write>;

fn ao_reconstruct_normal(pix: vec2<i32>, dims: vec2<i32>, pC: vec3<f32>, is_rev: bool) -> vec3<f32> {
	let has_normal = (u_ao.flags_u.w & 2u) != 0u;
	let world_norm = (u_ao.flags_u.w & 4u) != 0u;
	if (has_normal) {
		let enc = textureLoad(normal_tex, pix, 0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (dot(enc, enc) > 1e-10) {
			var n = normalize(enc);
			if (!world_norm) {
				n = rt_safe_normalize((u_ao.inv_view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 1.0, 0.0));
			}
			return n;
		}
	}
	let inv_sz = u_ao.viewport_params.zw;
	let fallback_n = rt_safe_normalize(u_ao.cam_pos_bias.xyz - pC, vec3<f32>(0.0, 1.0, 0.0));

	var okL = false;
	var pL = pC;
	if (pix.x > 0) {
		let pixL = vec2<i32>(pix.x - 1, pix.y);
		let dL = textureLoad(depth_tex, pixL, 0);
		if (!rt_is_sky_depth(dL, is_rev)) {
			okL = true;
			pL = rt_world_pos_from_depth((vec2<f32>(pixL) + vec2<f32>(0.5)) * inv_sz, dL, u_ao.inv_view_proj);
		}
	}
	var okR = false;
	var pR = pC;
	if (pix.x + 1 < dims.x) {
		let pixR = vec2<i32>(pix.x + 1, pix.y);
		let dR = textureLoad(depth_tex, pixR, 0);
		if (!rt_is_sky_depth(dR, is_rev)) {
			okR = true;
			pR = rt_world_pos_from_depth((vec2<f32>(pixR) + vec2<f32>(0.5)) * inv_sz, dR, u_ao.inv_view_proj);
		}
	}
	var okU = false;
	var pU = pC;
	if (pix.y > 0) {
		let pixU = vec2<i32>(pix.x, pix.y - 1);
		let dU = textureLoad(depth_tex, pixU, 0);
		if (!rt_is_sky_depth(dU, is_rev)) {
			okU = true;
			pU = rt_world_pos_from_depth((vec2<f32>(pixU) + vec2<f32>(0.5)) * inv_sz, dU, u_ao.inv_view_proj);
		}
	}
	var okD = false;
	var pD = pC;
	if (pix.y + 1 < dims.y) {
		let pixD = vec2<i32>(pix.x, pix.y + 1);
		let dD = textureLoad(depth_tex, pixD, 0);
		if (!rt_is_sky_depth(dD, is_rev)) {
			okD = true;
			pD = rt_world_pos_from_depth((vec2<f32>(pixD) + vec2<f32>(0.5)) * inv_sz, dD, u_ao.inv_view_proj);
		}
	}

	var dx = vec3<f32>(0.0);
	var hasDX = false;
	if (okL && okR) {
		let dLv = pC - pL;
		let dRv = pR - pC;
		dx = select(dRv, dLv, dot(dLv, dLv) < dot(dRv, dRv));
		hasDX = true;
	} else if (okR) {
		dx = pR - pC;
		hasDX = true;
	} else if (okL) {
		dx = pC - pL;
		hasDX = true;
	}

	var dy = vec3<f32>(0.0);
	var hasDY = false;
	if (okU && okD) {
		let dUv = pU - pC;
		let dDv = pC - pD;
		dy = select(dUv, dDv, dot(dDv, dDv) < dot(dUv, dUv));
		hasDY = true;
	} else if (okU) {
		dy = pU - pC;
		hasDY = true;
	} else if (okD) {
		dy = pC - pD;
		hasDY = true;
	}

	if (!hasDX || !hasDY) {
		return fallback_n;
	}
	var n = rt_safe_normalize(cross(dx, dy), fallback_n);
	let to_cam = u_ao.cam_pos_bias.xyz - pC;
	if (dot(n, to_cam) < 0.0) {
		n = -n;
	}
	return n;
}

@compute @workgroup_size(8, 8, 1)
fn cs_rtao(@builtin(global_invocation_id) gid: vec3<u32>) {
	let w = u32(u_ao.viewport_params.x);
	let h = u32(u_ao.viewport_params.y);
	if (gid.x >= w || gid.y >= h) {
		return;
	}
	let pix = vec2<i32>(i32(gid.x), i32(gid.y));
	let dims = vec2<i32>(i32(w), i32(h));
	let is_rev = (u_ao.flags_u.w & 1u) != 0u;
	let d = textureLoad(depth_tex, pix, 0);
	if (rt_is_sky_depth(d, is_rev)) {
		textureStore(out_ao, pix, vec4<f32>(1.0, 1.0, 1.0, 1.0));
		return;
	}
	let uv = (vec2<f32>(gid.xy) + vec2<f32>(0.5)) * u_ao.viewport_params.zw;
	let world_pos = rt_world_pos_from_depth(uv, d, u_ao.inv_view_proj);
	let normal = ao_reconstruct_normal(pix, dims, world_pos, is_rev);
	let cam_dist = length(world_pos - u_ao.cam_pos_bias.xyz);
	let bias = max(u_ao.cam_pos_bias.w, u_ao.cam_pos_bias.w * (1.0 + cam_dist * 0.05));
	let origin = world_pos + normal * bias;

	let radius = u_ao.ao_params.x;
	if (!(radius > bias)) {
		textureStore(out_ao, pix, vec4<f32>(1.0, 1.0, 1.0, 1.0));
		return;
	}
	let intensity = u_ao.ao_params.y;
	let power = u_ao.ao_params.z;
	let falloff = u_ao.ao_params.w;
	let spp = max(u_ao.flags_u.x, 1u);
	let frame_idx = u_ao.flags_u.y;
	let mask = u_ao.flags_u.z;
	let cull_back = (u_ao.flags_u.w & 8u) != 0u;
	let ray_flags = select(RAY_FLAG_NONE, RAY_FLAG_CULL_BACK_FACING, cull_back);
	let pix_f = vec2<f32>(gid.xy);
	let onb = rt_build_onb(normal);

	var occ: f32 = 0.0;
	for (var s: u32 = 0u; s < 32u; s = s + 1u) {
		if (s >= spp) {
			break;
		}
		let xi = rt_r2_sample(pix_f, frame_idx, s);
		let r = sqrt(clamp(xi.x, 0.0, 1.0));
		let phi = xi.y * RT_TWO_PI;
		let z = sqrt(max(1.0 - xi.x, 0.0));
		let local_dir = vec3<f32>(r * cos(phi), r * sin(phi), z);
		let ray_dir = rt_safe_normalize(onb[0] * local_dir.x + onb[1] * local_dir.y + onb[2] * local_dir.z, normal);

		var q: ray_query;
		rayQueryInitialize(&q, rt_tlas, RayDesc(ray_flags, mask, bias, radius, origin, ray_dir));
		while (rayQueryProceed(&q)) {
			let cand = rayQueryGetCandidateIntersection(&q);
			if (rt_confirm_candidate(cand, false)) {
				rayQueryConfirmIntersection(&q);
			}
		}
		let hit = rayQueryGetCommittedIntersection(&q);
		if (hit.kind != RAY_QUERY_INTERSECTION_NONE) {
			let dist_norm = clamp(hit.t / radius, 0.0, 1.0);
			occ = occ + (1.0 - falloff * dist_norm);
		}
	}

	let vis = clamp(1.0 - (occ / f32(spp)) * intensity, 0.0, 1.0);
	var ao: f32 = 0.0;
	if (vis > 0.0) {
		ao = pow(max(vis, 1e-5), power);
	}
	textureStore(out_ao, pix, vec4<f32>(ao, ao, ao, 1.0));
}
`

// RTAOPass computes world-space cosine-hemisphere ray-traced ambient occlusion
// against a [RayTracingScene].
type RTAOPass struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	label     string
	retained  bool
	width     uint32
	height    uint32
	closed    bool

	ring        *rtUniformRing
	ioLayout    *gpu.BindGroupLayout
	pipe        *gpu.ComputePipeline
	fallbackNrm *gpu.Texture
	baseTrack   []uint64

	outScope *core.Scope
	outTex   *gpu.Texture
	outTrack uint64

	ioScope   *core.Scope
	ioBG      *gpu.BindGroup
	ioDepth   *gpu.Texture
	ioNormal  *gpu.Texture
	ioOutput  *gpu.Texture
	retired   []rtRetiredScope
	scratchUB [rtAOUniformSize]byte
}

// NewRTAOPass creates an [RTAOPass] paired with scene. Returns an error
// wrapping [ErrRayQueryUnsupported] if dev does not support [SupportsRayTracing].
func NewRTAOPass(cx *core.Scope, dev *gpu.Device, scene *RayTracingScene, opts RTAOPassOptions) (*RTAOPass, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if !SupportsRayTracing(dev) {
		return nil, fmt.Errorf("%w: RTAOPass requires RayQuery, compute, and storage textures", ErrRayQueryUnsupported)
	}
	if scene == nil || !scene.Valid() {
		return nil, fmt.Errorf("%w: valid RayTracingScene is required", ErrInvalidRayTracing)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: RTAO pass dimensions %dx%d must be positive", ErrInvalidRayTracing, opts.Width, opts.Height)
	}
	label := opts.Label
	if label == "" {
		label = "raytrace.rtao"
	}

	p := &RTAOPass{
		cx:       cx,
		dev:      dev,
		label:    label,
		retained: opts.Retained,
		width:    opts.Width,
		height:   opts.Height,
	}
	p.baseScope = rtOwnedChildScope(cx)

	var err error
	p.ring, err = newRTUniformRing(p.baseScope, dev, label+".uniform", rtAOUniformSize, 8, opts.Retained)
	if err != nil {
		_ = p.Close()
		return nil, err
	}

	rtRunInScope(p.baseScope, func() {
		p.ioLayout, err = dev.CreateBindGroupLayoutDesc(p.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".io_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
			},
		})
		if err != nil {
			return
		}
		var nTrack uint64
		p.fallbackNrm, nTrack, err = rtCreateFallback1x1(p.baseScope, dev, label+".fallback_normal", [4]byte{128, 128, 255, 255}, opts.Retained)
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, nTrack)

		mod, cErr := gpu.CompileWGSL(rtAOWGSL)
		if cErr != nil {
			err = cErr
			return
		}
		p.pipe, err = dev.CreateComputePipeline(p.baseScope, gpu.ComputePipelineDesc{
			Label:    label + ".pipe",
			Compute:  gpu.ShaderStage{Module: mod, EntryPoint: "cs_rtao"},
			Layouts:  []*gpu.BindGroupLayout{scene.BindGroupLayout(), p.ring.layout, p.ioLayout},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		p.baseTrack = append(p.baseTrack, trackGPUPipeline(p.baseScope, label+".pipe", rayTraceResourceOwner))
		if p.baseScope != nil {
			p.baseScope.Cleanup(func() {
				p.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	if err := p.allocOutput(opts.Width, opts.Height); err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

func (p *RTAOPass) allocOutput(w, h uint32) error {
	scope := rtOwnedChildScope(p.baseScope)
	tex, track, err := rtCreateStorageRGBA16F(scope, p.dev, p.label+".out", w, h, p.retained)
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	if p.outTex != nil {
		p.retired = append(p.retired, rtRetiredScope{
			scope:    p.outScope,
			textures: []*gpu.Texture{p.outTex},
			trackIDs: []uint64{p.outTrack},
		})
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
		p.ioBG = nil
		p.ioScope = nil
	}
	p.outScope = scope
	p.outTex = tex
	p.outTrack = track
	p.width = w
	p.height = h
	return nil
}

// Output returns the pass's owned [gpu.FormatRGBA16Float] AO visibility texture.
func (p *RTAOPass) Output() *gpu.Texture {
	if p == nil {
		return nil
	}
	return p.outTex
}

// Width returns the current output width in texels.
func (p *RTAOPass) Width() uint32 {
	if p == nil {
		return 0
	}
	return p.width
}

// Height returns the current output height in texels.
func (p *RTAOPass) Height() uint32 {
	if p == nil {
		return 0
	}
	return p.height
}

// Valid reports whether p is open and ready to execute.
func (p *RTAOPass) Valid() bool {
	return p != nil && !p.closed && p.pipe != nil && p.pipe.Valid() && p.outTex != nil && p.outTex.Valid()
}

// Resize reallocates p's output texture to w x h, retiring the previous texture
// safely until [RTAOPass.BeginFrame] or [RTAOPass.Close].
func (p *RTAOPass) Resize(w, h uint32) error {
	if !p.Valid() {
		return fmt.Errorf("%w: RTAOPass is closed", ErrInvalidRayTracing)
	}
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: RTAO pass dimensions %dx%d must be positive", ErrInvalidRayTracing, w, h)
	}
	if w == p.width && h == p.height {
		return nil
	}
	return p.allocOutput(w, h)
}

func (p *RTAOPass) ensureIOBindGroup(depth, normal, out *gpu.Texture) (*gpu.BindGroup, error) {
	if normal == nil {
		normal = p.fallbackNrm
	}
	if p.ioBG != nil && p.ioBG.Valid() && p.ioDepth == depth && p.ioNormal == normal && p.ioOutput == out {
		return p.ioBG, nil
	}
	scope := rtOwnedChildScope(p.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	rtRunInScope(scope, func() {
		bg, err = p.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  p.label + ".io_bg",
			Layout: p.ioLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: depth},
				{Binding: 1, Texture: normal},
				{Binding: 2, Texture: out},
			},
		})
	})
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return nil, err
	}
	if p.ioBG != nil {
		p.retired = append(p.retired, rtRetiredScope{scope: p.ioScope, bgs: []*gpu.BindGroup{p.ioBG}})
	}
	p.ioScope = scope
	p.ioBG = bg
	p.ioDepth = depth
	p.ioNormal = normal
	p.ioOutput = out
	return bg, nil
}

// Execute records the RTAO compute pass onto target (*gpu.Encoder or
// *gpu.Frame) without calling dev.Submit.
func (p *RTAOPass) Execute(target any, in RTAOInput) (*gpu.Texture, error) {
	if !p.Valid() {
		return nil, fmt.Errorf("%w: RTAOPass is closed", ErrInvalidRayTracing)
	}
	ct, ok := target.(rtComputeTarget)
	if !ok || ct == nil {
		return nil, fmt.Errorf("%w: target must be *gpu.Encoder or *gpu.Frame", ErrInvalidRayTracing)
	}
	if in.Scene == nil || !in.Scene.Valid() || in.Scene.BindGroup() == nil {
		return nil, fmt.Errorf("%w: RayTracingScene must be built before RTAOPass.Execute", ErrInvalidRayTracing)
	}
	if in.Depth == nil || !in.Depth.Valid() {
		return nil, fmt.Errorf("%w: valid Depth texture is required", ErrInvalidRayTracing)
	}
	if !finiteMat4(in.InvViewProj) {
		return nil, fmt.Errorf("%w: InvViewProj contains non-finite values", ErrInvalidRayTracing)
	}
	if !finite3(in.CameraPos) {
		return nil, fmt.Errorf("%w: CameraPos contains non-finite values", ErrInvalidRayTracing)
	}
	invView := in.InvView
	if rtIsZeroMat4(invView) {
		invView = math3d.Mat4Identity()
	}
	if !finiteMat4(invView) {
		return nil, fmt.Errorf("%w: InvView contains non-finite values", ErrInvalidRayTracing)
	}

	outTex := in.Output
	w, h := p.width, p.height
	if outTex == nil {
		outTex = p.outTex
	} else {
		if !outTex.Valid() {
			return nil, fmt.Errorf("%w: invalid Output texture", ErrInvalidRayTracing)
		}
		desc := outTex.Desc()
		if desc.Width == 0 || desc.Height == 0 {
			return nil, fmt.Errorf("%w: Output texture has zero dimensions", ErrInvalidRayTracing)
		}
		w, h = desc.Width, desc.Height
	}
	dDesc := in.Depth.Desc()
	if dDesc.Width != w || dDesc.Height != h {
		return nil, fmt.Errorf("%w: Depth dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, dDesc.Width, dDesc.Height, w, h)
	}
	if in.Depth == outTex {
		return nil, fmt.Errorf("%w: Depth and Output textures must not alias", ErrInvalidRayTracing)
	}
	if in.Normal != nil {
		if !in.Normal.Valid() {
			return nil, fmt.Errorf("%w: invalid Normal texture", ErrInvalidRayTracing)
		}
		nDesc := in.Normal.Desc()
		if nDesc.Width != w || nDesc.Height != h {
			return nil, fmt.Errorf("%w: Normal dimensions %dx%d do not match output %dx%d", ErrInvalidRayTracing, nDesc.Width, nDesc.Height, w, h)
		}
		if in.Normal == outTex {
			return nil, fmt.Errorf("%w: Normal and Output textures must not alias", ErrInvalidRayTracing)
		}
	}

	radius := in.Radius
	if !finite(radius) || radius <= 0 {
		radius = 1.5
	}
	bias := in.Bias
	if !finite(bias) || bias <= 0 {
		bias = 0.01
	}
	spp := in.SamplesPerPixel
	if spp == 0 {
		spp = 4
	} else if spp > 32 {
		spp = 32
	}
	intensity := in.Intensity
	if !finite(intensity) || intensity <= 0 {
		intensity = 1.0
	}
	power := in.Power
	if !finite(power) || power <= 0 {
		power = 1.0
	}
	falloff := in.Falloff
	if !finite(falloff) || falloff < 0 {
		falloff = 0.5
	}
	if falloff > 1 {
		falloff = 1
	}
	mask := uint32(in.RayMask)
	if mask == 0 {
		mask = uint32(RTInstanceMaskAll)
	}

	var flags uint32
	if in.ReversedZ {
		flags |= 1 << 0
	}
	if in.Normal != nil && in.Normal.Valid() {
		flags |= 1 << 1
	}
	if in.NormalsInWorldSpace {
		flags |= 1 << 2
	}
	if in.CullBackFaces {
		flags |= 1 << 3
	}

	buf := p.scratchUB[:]
	clear(buf)
	rtPutMat4(buf[0:], in.InvViewProj)
	rtPutMat4(buf[64:], invView)
	rtPutVec4(buf[128:], in.CameraPos.X, in.CameraPos.Y, in.CameraPos.Z, bias)
	rtPutVec4(buf[144:], float32(w), float32(h), 1.0/float32(w), 1.0/float32(h))
	rtPutVec4(buf[160:], radius, intensity, power, falloff)
	rtPutUvec4(buf[176:], spp, in.FrameIndex, mask, flags)

	uBG, uOff, err := p.ring.writeSlot(buf)
	if err != nil {
		return nil, err
	}
	ioBG, err := p.ensureIOBindGroup(in.Depth, in.Normal, outTex)
	if err != nil {
		return nil, err
	}

	pass := ct.BeginComputePass()
	pass.SetPipeline(p.pipe)
	pass.SetBindGroup(0, in.Scene.BindGroup())
	pass.SetBindGroup(1, uBG, uOff)
	pass.SetBindGroup(2, ioBG)
	dErr := rtDispatch2D(pass, w, h)
	pass.End()
	if dErr != nil {
		return nil, dErr
	}
	return outTex, nil
}

// BeginFrame resets dynamic uniform offsets and frees retired GPU objects.
func (p *RTAOPass) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	p.ring.beginFrame()
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = p.retired[:0]
}

// Close releases all GPU resources owned by p and untracks them from [Resources].
func (p *RTAOPass) Close() error {
	if p == nil {
		return nil
	}
	p.closeInternal(false)
	return nil
}

func (p *RTAOPass) closeInternal(fromCleanup bool) {
	if p.closed {
		return
	}
	p.closed = true
	for i := range p.retired {
		p.retired[i].closeAll()
	}
	p.retired = nil
	if p.ioBG != nil {
		_ = p.ioBG.Close()
		p.ioBG = nil
	}
	if p.ioScope != nil && !fromCleanup {
		p.ioScope.Dispose()
		p.ioScope = nil
	}
	if p.outTex != nil {
		_ = p.outTex.Close()
		p.outTex = nil
	}
	untrackGPUResource(p.outTrack)
	p.outTrack = 0
	if p.outScope != nil && !fromCleanup {
		p.outScope.Dispose()
		p.outScope = nil
	}
	if p.ring != nil {
		_ = p.ring.Close()
		p.ring = nil
	}
	if p.pipe != nil {
		_ = p.pipe.Close()
		p.pipe = nil
	}
	if p.fallbackNrm != nil {
		_ = p.fallbackNrm.Close()
		p.fallbackNrm = nil
	}
	if p.ioLayout != nil {
		_ = p.ioLayout.Close()
		p.ioLayout = nil
	}
	for _, id := range p.baseTrack {
		untrackGPUResource(id)
	}
	p.baseTrack = nil
	if p.baseScope != nil && !fromCleanup {
		p.baseScope.Dispose()
		p.baseScope = nil
	}
}

// ============================================================================
// 4. SVGFDenoiser (Spatiotemporal Variance-Guided Filter)
// ============================================================================

// SVGFDenoiserOptions configures [NewSVGFDenoiser].
type SVGFDenoiserOptions struct {
	Label    string
	Width    uint32
	Height   uint32
	Retained bool
}

// SVGFInput configures one [SVGFDenoiser.Denoise] execution.
type SVGFInput struct {
	// Noisy is the raw 1-2 spp ray-traced signal ([gpu.FormatRGBA16Float]). All four channels are filtered (alpha carries packed shadow visibility or the reflection fade); RGB luminance drives the variance and edge-stopping weights.
	Noisy *gpu.Texture
	// Depth is the single-sampled scene depth texture (texture_depth_2d).
	Depth *gpu.Texture
	// Normal optionally supplies an encoded normal texture. When nil, world
	// normals are reconstructed edge-aware from Depth.
	Normal *gpu.Texture
	// NormalsInWorldSpace selects world-space (true) vs view-space (false) normals.
	NormalsInWorldSpace bool
	// Velocity optionally supplies a 2D motion vector buffer (RG = UV delta
	// currentUV - prevUV). When nil, previous UV is reprojected via
	// PrevViewProj * InvViewProj.
	Velocity *gpu.Texture
	// VelocityScale scales Velocity.xy (default 1.0).
	VelocityScale float32

	InvViewProj  math3d.Mat4
	PrevViewProj math3d.Mat4
	InvView      math3d.Mat4
	CameraPos    math3d.Vec3
	// PrevCameraPos optionally supplies the previous frame's world-space camera
	// position for temporal depth disocclusion checks during camera translation.
	// When zero, the denoiser reuses the previous [SVGFDenoiser.Denoise] call's
	// CameraPos automatically.
	PrevCameraPos math3d.Vec3
	ReversedZ     bool

	// Temporal accumulation parameters.
	AlphaColor       float32 // minimum temporal blend weight; default 0.1
	AlphaMoments     float32 // minimum moment blend weight; default 0.2
	MaxHistoryLength uint32  // cap on accumulated frame count; default 32
	DepthSigma       float32 // relative depth disocclusion threshold; default 0.08
	NormalThreshold  float32 // dot(n_curr, n_prev) disocclusion threshold; default 0.90

	// Spatial à-trous wavelet filter parameters.
	// Iterations defaults to 3 (step sizes 1, 2, 4). Set DisableSpatial=true
	// for temporal-only filtering.
	Iterations     uint32
	DisableSpatial bool
	PhiColor       float32 // luminance variance edge-stopping scale; default 4.0
	PhiNormal      float32 // normal power edge-stopping exponent; default 64.0
	PhiDepth       float32 // depth edge-stopping scale; default 0.08
}

const svgfTemporalWGSL = `
struct SVGFTemporalUniform {
	inv_view_proj: mat4x4<f32>,
	prev_view_proj: mat4x4<f32>,
	inv_view: mat4x4<f32>,
	cam_pos_vel: vec4<f32>,      // xyz=cam_pos, w=velocity_scale
	prev_cam_pos: vec4<f32>,     // xyz=prev_cam_pos, w=0
	viewport_params: vec4<f32>,  // x=w, y=h, z=1/w, w=1/h
	reproj_params: vec4<f32>,    // x=alpha_color, y=alpha_moments, z=depth_sigma, w=normal_threshold
	flags_u: vec4<u32>,          // x=frame_idx, y=max_history, z=flags, w=0
}

@group(0) @binding(0) var<uniform> u_t: SVGFTemporalUniform;

@group(1) @binding(0) var noisy_tex: texture_2d<f32>;
@group(1) @binding(1) var depth_tex: texture_depth_2d;
@group(1) @binding(2) var normal_tex: texture_2d<f32>;
@group(1) @binding(3) var velocity_tex: texture_2d<f32>;
@group(1) @binding(4) var prev_color_tex: texture_2d<f32>;
@group(1) @binding(5) var prev_moments_tex: texture_2d<f32>;
@group(1) @binding(6) var prev_gbuf_tex: texture_2d<f32>;

@group(2) @binding(0) var out_color: texture_storage_2d<rgba16float, write>;
@group(2) @binding(1) var out_moments: texture_storage_2d<rgba16float, write>;
@group(2) @binding(2) var out_gbuf: texture_storage_2d<rgba16float, write>;
@group(2) @binding(3) var out_atrous: texture_storage_2d<rgba16float, write>;

const SVGF_MAX_HALF: f32 = 65000.0;
const SVGF_MAX_LUMA: f32 = 250.0;
const SVGF_MAX_MOMENT2: f32 = 62500.0;

fn svgf_scrub_pos(v: f32, max_val: f32) -> f32 {
	if (v >= 0.0 && v <= max_val) {
		return v;
	}
	if (v > max_val && v < 1e38) {
		return max_val;
	}
	return 0.0;
}

fn svgf_scrub_rgb(c: vec3<f32>, max_val: f32) -> vec3<f32> {
	return vec3<f32>(
		svgf_scrub_pos(c.x, max_val),
		svgf_scrub_pos(c.y, max_val),
		svgf_scrub_pos(c.z, max_val),
	);
}

fn svgf_safe_norm(v: vec3<f32>, fallback: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 > 1e-12 && l2 < 1e38) {
		return v * inverseSqrt(l2);
	}
	return fallback;
}

fn svgf_is_sky(d: f32, is_rev: bool) -> bool {
	if (is_rev) {
		return !(d > 1e-6);
	}
	return !(d < 0.999999);
}

fn svgf_world_pos(uv: vec2<f32>, d: f32) -> vec3<f32> {
	let ndc = vec4<f32>(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0, d, 1.0);
	let wh = u_t.inv_view_proj * ndc;
	var w = wh.w;
	if (abs(w) < 1e-6) {
		w = 1.0;
	}
	return wh.xyz / w;
}

fn svgf_luma(c: vec3<f32>) -> f32 {
	return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

fn svgf_reconstruct_normal(pix: vec2<i32>, dims: vec2<i32>, pC: vec3<f32>, is_rev: bool) -> vec3<f32> {
	let has_normal = (u_t.flags_u.z & 2u) != 0u;
	let world_norm = (u_t.flags_u.z & 4u) != 0u;
	if (has_normal) {
		let enc = textureLoad(normal_tex, pix, 0).rgb * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
		if (dot(enc, enc) > 1e-10) {
			var n = normalize(enc);
			if (!world_norm) {
				n = svgf_safe_norm((u_t.inv_view * vec4<f32>(n, 0.0)).xyz, vec3<f32>(0.0, 1.0, 0.0));
			}
			return n;
		}
	}
	let inv_sz = u_t.viewport_params.zw;
	let fallback_n = svgf_safe_norm(u_t.cam_pos_vel.xyz - pC, vec3<f32>(0.0, 1.0, 0.0));

	var okL = false;
	var pL = pC;
	if (pix.x > 0) {
		let pixL = vec2<i32>(pix.x - 1, pix.y);
		let dL = textureLoad(depth_tex, pixL, 0);
		if (!svgf_is_sky(dL, is_rev)) {
			okL = true;
			pL = svgf_world_pos((vec2<f32>(pixL) + vec2<f32>(0.5)) * inv_sz, dL);
		}
	}
	var okR = false;
	var pR = pC;
	if (pix.x + 1 < dims.x) {
		let pixR = vec2<i32>(pix.x + 1, pix.y);
		let dR = textureLoad(depth_tex, pixR, 0);
		if (!svgf_is_sky(dR, is_rev)) {
			okR = true;
			pR = svgf_world_pos((vec2<f32>(pixR) + vec2<f32>(0.5)) * inv_sz, dR);
		}
	}
	var okU = false;
	var pU = pC;
	if (pix.y > 0) {
		let pixU = vec2<i32>(pix.x, pix.y - 1);
		let dU = textureLoad(depth_tex, pixU, 0);
		if (!svgf_is_sky(dU, is_rev)) {
			okU = true;
			pU = svgf_world_pos((vec2<f32>(pixU) + vec2<f32>(0.5)) * inv_sz, dU);
		}
	}
	var okD = false;
	var pD = pC;
	if (pix.y + 1 < dims.y) {
		let pixD = vec2<i32>(pix.x, pix.y + 1);
		let dD = textureLoad(depth_tex, pixD, 0);
		if (!svgf_is_sky(dD, is_rev)) {
			okD = true;
			pD = svgf_world_pos((vec2<f32>(pixD) + vec2<f32>(0.5)) * inv_sz, dD);
		}
	}

	var dx = vec3<f32>(0.0);
	var hasDX = false;
	if (okL && okR) {
		let dLv = pC - pL;
		let dRv = pR - pC;
		dx = select(dRv, dLv, dot(dLv, dLv) < dot(dRv, dRv));
		hasDX = true;
	} else if (okR) {
		dx = pR - pC;
		hasDX = true;
	} else if (okL) {
		dx = pC - pL;
		hasDX = true;
	}

	var dy = vec3<f32>(0.0);
	var hasDY = false;
	if (okU && okD) {
		let dUv = pU - pC;
		let dDv = pC - pD;
		dy = select(dUv, dDv, dot(dDv, dDv) < dot(dUv, dUv));
		hasDY = true;
	} else if (okU) {
		dy = pU - pC;
		hasDY = true;
	} else if (okD) {
		dy = pC - pD;
		hasDY = true;
	}

	if (!hasDX || !hasDY) {
		return fallback_n;
	}
	var n = svgf_safe_norm(cross(dx, dy), fallback_n);
	let to_cam = u_t.cam_pos_vel.xyz - pC;
	if (dot(n, to_cam) < 0.0) {
		n = -n;
	}
	return n;
}

@compute @workgroup_size(8, 8, 1)
fn cs_svgf_temporal(@builtin(global_invocation_id) gid: vec3<u32>) {
	let w = u32(u_t.viewport_params.x);
	let h = u32(u_t.viewport_params.y);
	if (gid.x >= w || gid.y >= h) {
		return;
	}
	let pix = vec2<i32>(i32(gid.x), i32(gid.y));
	let dims = vec2<i32>(i32(w), i32(h));
	let is_rev = (u_t.flags_u.z & 1u) != 0u;
	let has_vel = (u_t.flags_u.z & 8u) != 0u;
	let reset_hist = (u_t.flags_u.z & 16u) != 0u;

	let curr_sample = textureLoad(noisy_tex, pix, 0);
	let curr_rgb = svgf_scrub_rgb(curr_sample.rgb, SVGF_MAX_HALF);
	// The A channel carries signal (packed 4th shadow light, reflection fade), so it is accumulated alongside RGB. History length lives in out_moments.w and variance in out_moments.z.
	let curr_a = svgf_scrub_pos(curr_sample.a, SVGF_MAX_HALF);
	let d = textureLoad(depth_tex, pix, 0);
	if (svgf_is_sky(d, is_rev)) {
		textureStore(out_color, pix, vec4<f32>(curr_rgb, curr_a));
		textureStore(out_moments, pix, vec4<f32>(0.0, 0.0, 0.0, 0.0));
		textureStore(out_gbuf, pix, vec4<f32>(0.0, 0.0, 0.0, 0.0));
		textureStore(out_atrous, pix, vec4<f32>(curr_rgb, curr_a));
		return;
	}

	let uv = (vec2<f32>(gid.xy) + vec2<f32>(0.5)) * u_t.viewport_params.zw;
	let world_pos = svgf_world_pos(uv, d);
	let normal = svgf_reconstruct_normal(pix, dims, world_pos, is_rev);
	let lin_depth = min(max(length(world_pos - u_t.cam_pos_vel.xyz), 1e-4), SVGF_MAX_HALF);
	let expected_prev_depth = min(max(length(world_pos - u_t.prev_cam_pos.xyz), 1e-4), SVGF_MAX_HALF);

	var prev_uv = uv;
	var reproj_ok = !reset_hist;
	if (reproj_ok) {
		if (has_vel) {
			let vel = textureLoad(velocity_tex, pix, 0).xy * u_t.cam_pos_vel.w;
			prev_uv = uv - vel;
		} else {
			let prev_clip = u_t.prev_view_proj * vec4<f32>(world_pos, 1.0);
			if (prev_clip.w > 1e-5) {
				let prev_ndc = prev_clip.xyz / prev_clip.w;
				prev_uv = vec2<f32>(prev_ndc.x * 0.5 + 0.5, 0.5 - prev_ndc.y * 0.5);
			} else {
				reproj_ok = false;
			}
		}
	}
	if (!(prev_uv.x >= 0.0 && prev_uv.x < 1.0 && prev_uv.y >= 0.0 && prev_uv.y < 1.0)) {
		reproj_ok = false;
	}

	var prev_rgb = vec3<f32>(0.0);
	var prev_a: f32 = 0.0;
	var prev_m = vec2<f32>(0.0);
	var prev_len: f32 = 0.0;

	if (reproj_ok) {
		let pf = prev_uv * u_t.viewport_params.xy - vec2<f32>(0.5);
		let base = vec2<i32>(i32(floor(pf.x)), i32(floor(pf.y)));
		let frac = fract(pf);
		let depth_sigma = u_t.reproj_params.z;
		let norm_thresh = u_t.reproj_params.w;

		var wsum: f32 = 0.0;
		var acc_c = vec3<f32>(0.0);
		var acc_a: f32 = 0.0;
		var acc_m = vec2<f32>(0.0);
		var acc_l: f32 = 0.0;

		for (var oy: i32 = 0; oy <= 1; oy = oy + 1) {
			for (var ox: i32 = 0; ox <= 1; ox = ox + 1) {
				let q = base + vec2<i32>(ox, oy);
				if (q.x < 0 || q.y < 0 || q.x >= dims.x || q.y >= dims.y) {
					continue;
				}
				let pg = textureLoad(prev_gbuf_tex, q, 0);
				let pg_w = svgf_scrub_pos(pg.w, SVGF_MAX_HALF);
				if (pg_w <= 0.0) {
					continue;
				}
				let rel_z = abs(expected_prev_depth - pg_w) / max(expected_prev_depth, 0.01);
				let ndot = dot(normal, pg.xyz);
				if (rel_z <= depth_sigma && ndot >= norm_thresh) {
					let wx = select(1.0 - frac.x, frac.x, ox == 1);
					let wy = select(1.0 - frac.y, frac.y, oy == 1);
					let wt = max(wx * wy, 1e-4);
					let pc = textureLoad(prev_color_tex, q, 0);
					let pm = textureLoad(prev_moments_tex, q, 0);
					acc_c = acc_c + svgf_scrub_rgb(pc.rgb, SVGF_MAX_HALF) * wt;
					acc_a = acc_a + svgf_scrub_pos(pc.a, SVGF_MAX_HALF) * wt;
					acc_m = acc_m + vec2<f32>(
						svgf_scrub_pos(pm.x, SVGF_MAX_LUMA),
						svgf_scrub_pos(pm.y, SVGF_MAX_MOMENT2),
					) * wt;
					acc_l = acc_l + svgf_scrub_pos(pm.w, SVGF_MAX_HALF) * wt;
					wsum = wsum + wt;
				}
			}
		}
		if (wsum > 1e-4) {
			prev_rgb = acc_c / wsum;
			prev_a = acc_a / wsum;
			prev_m = acc_m / wsum;
			prev_len = acc_l / wsum;
		} else {
			reproj_ok = false;
		}
	}

	let max_hist = f32(max(u_t.flags_u.y, 1u));
	let luma = min(svgf_scrub_pos(svgf_luma(curr_rgb), SVGF_MAX_HALF), SVGF_MAX_LUMA);
	var hist_len: f32 = 1.0;
	var accum_rgb = curr_rgb;
	var accum_a = curr_a;
	var m1 = luma;
	var m2 = luma * luma;

	if (reproj_ok && prev_len > 0.0) {
		hist_len = min(prev_len + 1.0, max_hist);
		let a_col = max(u_t.reproj_params.x, 1.0 / hist_len);
		let a_mom = max(u_t.reproj_params.y, 1.0 / hist_len);
		accum_rgb = mix(prev_rgb, curr_rgb, a_col);
		accum_a = mix(prev_a, curr_a, a_col);
		m1 = mix(prev_m.x, luma, a_mom);
		m2 = mix(prev_m.y, luma * luma, a_mom);
	}

	var variance = max(m2 - m1 * m1, 0.0);
	// Spatial 3x3 variance fallback on disoccluded / low-history pixels.
	if (hist_len < 4.0) {
		var s_m1: f32 = 0.0;
		var s_m2: f32 = 0.0;
		var s_w: f32 = 0.0;
		for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
			for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
				let np = clamp(pix + vec2<i32>(dx, dy), vec2<i32>(0, 0), dims - vec2<i32>(1, 1));
				let nd = textureLoad(depth_tex, np, 0);
				if (svgf_is_sky(nd, is_rev)) {
					continue;
				}
				let nrgb = svgf_scrub_rgb(textureLoad(noisy_tex, np, 0).rgb, SVGF_MAX_HALF);
				let nl = min(svgf_scrub_pos(svgf_luma(nrgb), SVGF_MAX_HALF), SVGF_MAX_LUMA);
				s_m1 = s_m1 + nl;
				s_m2 = s_m2 + nl * nl;
				s_w = s_w + 1.0;
			}
		}
		if (s_w > 0.0) {
			let mean = s_m1 / s_w;
			let spatial_var = max(s_m2 / s_w - mean * mean, 0.0);
			variance = max(variance, spatial_var);
		}
	}

	accum_rgb = svgf_scrub_rgb(accum_rgb, SVGF_MAX_HALF);
	accum_a = svgf_scrub_pos(accum_a, SVGF_MAX_HALF);
	m1 = svgf_scrub_pos(m1, SVGF_MAX_LUMA);
	m2 = svgf_scrub_pos(m2, SVGF_MAX_MOMENT2);
	variance = svgf_scrub_pos(variance, SVGF_MAX_MOMENT2);
	hist_len = min(hist_len, SVGF_MAX_HALF);

	textureStore(out_color, pix, vec4<f32>(accum_rgb, accum_a));
	textureStore(out_moments, pix, vec4<f32>(m1, m2, variance, hist_len));
	textureStore(out_gbuf, pix, vec4<f32>(normal, lin_depth));
	textureStore(out_atrous, pix, vec4<f32>(accum_rgb, accum_a));
}
`

const svgfAtrousWGSL = `
struct SVGFAtrousUniform {
	viewport_params: vec4<f32>, // x=w, y=h, z=1/w, w=1/h
	filter_params: vec4<f32>,   // x=step_size, y=phi_color, z=phi_normal, w=phi_depth
	flags_u: vec4<u32>,         // x=iter_idx, y=0, z=0, w=0
}

@group(0) @binding(0) var<uniform> u_a: SVGFAtrousUniform;

// src_tex/dst_tex hold the filtered RGBA signal. Luminance variance travels in the Z channel of src_var_tex/dst_var_tex: the first iteration reads it straight from the temporal moments texture (m1, m2, variance, hist_len).
@group(1) @binding(0) var src_tex: texture_2d<f32>;
@group(1) @binding(1) var src_var_tex: texture_2d<f32>;
@group(1) @binding(2) var gbuf_tex: texture_2d<f32>;
@group(1) @binding(3) var dst_tex: texture_storage_2d<rgba16float, write>;
@group(1) @binding(4) var dst_var_tex: texture_storage_2d<rgba16float, write>;

const ATROUS_MAX_HALF: f32 = 65000.0;
const ATROUS_MAX_VAR: f32 = 62500.0;

fn atrous_scrub_pos(v: f32, max_val: f32) -> f32 {
	if (v >= 0.0 && v <= max_val) {
		return v;
	}
	if (v > max_val && v < 1e38) {
		return max_val;
	}
	return 0.0;
}

fn atrous_scrub_rgb(c: vec3<f32>, max_val: f32) -> vec3<f32> {
	return vec3<f32>(
		atrous_scrub_pos(c.x, max_val),
		atrous_scrub_pos(c.y, max_val),
		atrous_scrub_pos(c.z, max_val),
	);
}

fn atrous_luma(c: vec3<f32>) -> f32 {
	return dot(c, vec3<f32>(0.2126, 0.7152, 0.0722));
}

@compute @workgroup_size(8, 8, 1)
fn cs_svgf_atrous(@builtin(global_invocation_id) gid: vec3<u32>) {
	let w = u32(u_a.viewport_params.x);
	let h = u32(u_a.viewport_params.y);
	if (gid.x >= w || gid.y >= h) {
		return;
	}
	let pix = vec2<i32>(i32(gid.x), i32(gid.y));
	let dims = vec2<i32>(i32(w), i32(h));
	let center_raw = textureLoad(src_tex, pix, 0);
	let center_rgb = atrous_scrub_rgb(center_raw.rgb, ATROUS_MAX_HALF);
	let center_a = atrous_scrub_pos(center_raw.a, ATROUS_MAX_HALF);
	let center_var = atrous_scrub_pos(textureLoad(src_var_tex, pix, 0).z, ATROUS_MAX_VAR);
	let c_gbuf = textureLoad(gbuf_tex, pix, 0);
	let c_depth = atrous_scrub_pos(c_gbuf.w, ATROUS_MAX_HALF);
	if (c_depth <= 0.0) {
		textureStore(dst_tex, pix, vec4<f32>(center_rgb, center_a));
		textureStore(dst_var_tex, pix, vec4<f32>(center_var));
		return;
	}

	// 3x3 Gaussian-filtered variance estimate around center.
	var g_var: f32 = 0.0;
	var g_w: f32 = 0.0;
	for (var vy: i32 = -1; vy <= 1; vy = vy + 1) {
		for (var vx: i32 = -1; vx <= 1; vx = vx + 1) {
			let qp = clamp(pix + vec2<i32>(vx, vy), vec2<i32>(0, 0), dims - vec2<i32>(1, 1));
			let kw = select(0.125, 0.25, vx == 0 && vy == 0) * select(0.5, 1.0, vx == 0 || vy == 0);
			g_var = g_var + atrous_scrub_pos(textureLoad(src_var_tex, qp, 0).z, ATROUS_MAX_VAR) * kw;
			g_w = g_w + kw;
		}
	}
	let sigma_l = max(u_a.filter_params.y * sqrt(max(g_var / max(g_w, 1e-4), 0.0)) + 1e-4, 1e-4);
	let phi_n = u_a.filter_params.z;
	let step_i = max(i32(u_a.filter_params.x + 0.5), 1);
	let sigma_z = max(u_a.filter_params.w * max(c_depth, 0.01) * f32(step_i) + 1e-4, 1e-4);

	let c_luma = atrous_luma(center_rgb);
	var sum_c = center_rgb;
	var sum_a = center_a;
	var sum_v = center_var;
	var sum_w: f32 = 1.0;

	for (var ky: i32 = -1; ky <= 1; ky = ky + 1) {
		for (var kx: i32 = -1; kx <= 1; kx = kx + 1) {
			if (kx == 0 && ky == 0) {
				continue;
			}
			let q = pix + vec2<i32>(kx * step_i, ky * step_i);
			if (q.x < 0 || q.y < 0 || q.x >= dims.x || q.y >= dims.y) {
				continue;
			}
			let q_gbuf = textureLoad(gbuf_tex, q, 0);
			let q_depth = atrous_scrub_pos(q_gbuf.w, ATROUS_MAX_HALF);
			if (q_depth <= 0.0) {
				continue;
			}
			let q_raw = textureLoad(src_tex, q, 0);
			let q_rgb = atrous_scrub_rgb(q_raw.rgb, ATROUS_MAX_HALF);
			let q_a = atrous_scrub_pos(q_raw.a, ATROUS_MAX_HALF);
			let q_var = atrous_scrub_pos(textureLoad(src_var_tex, q, 0).z, ATROUS_MAX_VAR);
			let k_w = select(0.25, 0.5, kx == 0 || ky == 0);

			let ndot = clamp(dot(c_gbuf.xyz, q_gbuf.xyz), 0.0, 1.0);
			var w_n: f32 = 0.0;
			if (ndot > 0.0) {
				w_n = pow(ndot, phi_n);
			}
			let w_z = exp(clamp(-abs(c_depth - q_depth) / sigma_z, -40.0, 0.0));
			let w_l = exp(clamp(-abs(c_luma - atrous_luma(q_rgb)) / sigma_l, -40.0, 0.0));
			let wt = k_w * w_n * w_z * w_l;

			sum_c = sum_c + q_rgb * wt;
			sum_a = sum_a + q_a * wt;
			sum_v = sum_v + q_var * wt * wt;
			sum_w = sum_w + wt;
		}
	}

	let inv_w = 1.0 / max(sum_w, 1e-5);
	let out_rgb = atrous_scrub_rgb(sum_c * inv_w, ATROUS_MAX_HALF);
	let out_a = atrous_scrub_pos(sum_a * inv_w, ATROUS_MAX_HALF);
	let out_var = atrous_scrub_pos(sum_v * inv_w * inv_w, ATROUS_MAX_VAR);
	textureStore(dst_tex, pix, vec4<f32>(out_rgb, out_a));
	textureStore(dst_var_tex, pix, vec4<f32>(out_var));
}
`

// svgfAtrousBGIndex maps an à-trous iteration to its [SVGFDenoiser].atrousBG slot.
func svgfAtrousBGIndex(iter uint32) int {
	switch {
	case iter == 0:
		return 0
	case iter%2 == 1:
		return 1
	default:
		return 2
	}
}

// SVGFDenoiser implements a Spatiotemporal Variance-Guided Filter (temporal
// reprojection with depth/normal disocclusion rejection and running luminance
// moments + multi-iteration variance-guided à-trous wavelet spatial filter)
// for denoising 1-2 spp ray-traced shadows, reflections, and ambient occlusion.
//
// Temporal history is maintained for a single camera view. Callers rendering
// stereo or multi-view passes should allocate one SVGFDenoiser per view/eye
// (or call [SVGFDenoiser.ResetHistory] on camera cuts).
type SVGFDenoiser struct {
	cx        *core.Scope
	baseScope *core.Scope
	dev       *gpu.Device
	label     string
	retained  bool
	width     uint32
	height    uint32
	closed    bool

	tempRing   *rtUniformRing
	atrousRing *rtUniformRing

	tempInLayout  *gpu.BindGroupLayout
	tempOutLayout *gpu.BindGroupLayout
	atrousLayout  *gpu.BindGroupLayout

	tempPipe   *gpu.ComputePipeline
	atrousPipe *gpu.ComputePipeline

	fallbackNrm *gpu.Texture
	fallbackVel *gpu.Texture
	baseTrack   []uint64

	// Resolution-dependent ping-pong targets.
	resScope    *core.Scope
	histColor   [2]*gpu.Texture
	histMoments [2]*gpu.Texture
	histGBuf    [2]*gpu.Texture
	atrousPing  [2]*gpu.Texture
	atrousVar   [2]*gpu.Texture
	tempOutBG   [2]*gpu.BindGroup
	// atrousBG is indexed by [currHistIdx][svgfAtrousBGIndex(iter)]: slot 0 is the first iteration (variance from histMoments), slots 1 and 2 read atrousPing/atrousVar 1 and 0.
	atrousBG [2][3]*gpu.BindGroup
	resTrack []uint64

	// Cached temporal input bind group per ping-pong slot.
	inScope    [2]*core.Scope
	inBG       [2]*gpu.BindGroup
	inNoisy    [2]*gpu.Texture
	inDepth    [2]*gpu.Texture
	inNormal   [2]*gpu.Texture
	inVel      [2]*gpu.Texture
	histIdx    int
	hasHist    bool
	prevCamPos math3d.Vec3
	frameSeq   uint32
	lastOut    *gpu.Texture
	retired    []rtRetiredScope
	scratchTB  [svgfTemporalUniformSize]byte
	scratchAB  [svgfAtrousUniformSize]byte
}

// NewSVGFDenoiser creates an [SVGFDenoiser] on dev scoped to cx.
func NewSVGFDenoiser(cx *core.Scope, dev *gpu.Device, opts SVGFDenoiserOptions) (*SVGFDenoiser, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if !dev.SupportsCompute() || !dev.Features().StorageTextures {
		return nil, fmt.Errorf("%w: SVGFDenoiser requires compute shaders and storage textures", ErrRayQueryUnsupported)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: SVGF dimensions %dx%d must be positive", ErrInvalidRayTracing, opts.Width, opts.Height)
	}
	label := opts.Label
	if label == "" {
		label = "raytrace.svgf"
	}

	d := &SVGFDenoiser{
		cx:       cx,
		dev:      dev,
		label:    label,
		retained: opts.Retained,
		width:    opts.Width,
		height:   opts.Height,
	}
	d.baseScope = rtOwnedChildScope(cx)

	var err error
	d.tempRing, err = newRTUniformRing(d.baseScope, dev, label+".temp_u", svgfTemporalUniformSize, 8, opts.Retained)
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	d.atrousRing, err = newRTUniformRing(d.baseScope, dev, label+".atrous_u", svgfAtrousUniformSize, 16, opts.Retained)
	if err != nil {
		_ = d.Close()
		return nil, err
	}

	rtRunInScope(d.baseScope, func() {
		d.tempInLayout, err = dev.CreateBindGroupLayoutDesc(d.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".temp_in_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
			},
		})
		if err != nil {
			return
		}
		d.tempOutLayout, err = dev.CreateBindGroupLayoutDesc(d.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".temp_out_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
				{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
			},
		})
		if err != nil {
			return
		}
		d.atrousLayout, err = dev.CreateBindGroupLayoutDesc(d.baseScope, gpu.BindGroupLayoutDesc{
			Label:    label + ".atrous_layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingTexture},
				{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
				{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageTexture},
			},
		})
		if err != nil {
			return
		}
		var nt, vt uint64
		d.fallbackNrm, nt, err = rtCreateFallback1x1(d.baseScope, dev, label+".fallback_normal", [4]byte{128, 128, 255, 255}, opts.Retained)
		if err != nil {
			return
		}
		d.fallbackVel, vt, err = rtCreateFallback1x1(d.baseScope, dev, label+".fallback_velocity", [4]byte{0, 0, 0, 0}, opts.Retained)
		if err != nil {
			return
		}
		d.baseTrack = append(d.baseTrack, nt, vt)

		tMod, cErr := gpu.CompileWGSL(svgfTemporalWGSL)
		if cErr != nil {
			err = cErr
			return
		}
		d.tempPipe, err = dev.CreateComputePipeline(d.baseScope, gpu.ComputePipelineDesc{
			Label:    label + ".temp_pipe",
			Compute:  gpu.ShaderStage{Module: tMod, EntryPoint: "cs_svgf_temporal"},
			Layouts:  []*gpu.BindGroupLayout{d.tempRing.layout, d.tempInLayout, d.tempOutLayout},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		aMod, cErr := gpu.CompileWGSL(svgfAtrousWGSL)
		if cErr != nil {
			err = cErr
			return
		}
		d.atrousPipe, err = dev.CreateComputePipeline(d.baseScope, gpu.ComputePipelineDesc{
			Label:    label + ".atrous_pipe",
			Compute:  gpu.ShaderStage{Module: aMod, EntryPoint: "cs_svgf_atrous"},
			Layouts:  []*gpu.BindGroupLayout{d.atrousRing.layout, d.atrousLayout},
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		d.baseTrack = append(d.baseTrack,
			trackGPUPipeline(d.baseScope, label+".temp_pipe", rayTraceResourceOwner),
			trackGPUPipeline(d.baseScope, label+".atrous_pipe", rayTraceResourceOwner),
		)
		if d.baseScope != nil {
			d.baseScope.Cleanup(func() {
				d.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = d.Close()
		return nil, err
	}
	if err := d.allocTargets(opts.Width, opts.Height); err != nil {
		_ = d.Close()
		return nil, err
	}
	return d, nil
}

func (d *SVGFDenoiser) retireTargets() {
	var texs []*gpu.Texture
	var bgs []*gpu.BindGroup
	for i := range 2 {
		if d.histColor[i] != nil {
			texs = append(texs, d.histColor[i])
			d.histColor[i] = nil
		}
		if d.histMoments[i] != nil {
			texs = append(texs, d.histMoments[i])
			d.histMoments[i] = nil
		}
		if d.histGBuf[i] != nil {
			texs = append(texs, d.histGBuf[i])
			d.histGBuf[i] = nil
		}
		if d.atrousPing[i] != nil {
			texs = append(texs, d.atrousPing[i])
			d.atrousPing[i] = nil
		}
		if d.atrousVar[i] != nil {
			texs = append(texs, d.atrousVar[i])
			d.atrousVar[i] = nil
		}
		if d.tempOutBG[i] != nil {
			bgs = append(bgs, d.tempOutBG[i])
			d.tempOutBG[i] = nil
		}
		for j := range d.atrousBG[i] {
			if d.atrousBG[i][j] != nil {
				bgs = append(bgs, d.atrousBG[i][j])
				d.atrousBG[i][j] = nil
			}
		}
		if d.inBG[i] != nil {
			d.retired = append(d.retired, rtRetiredScope{scope: d.inScope[i], bgs: []*gpu.BindGroup{d.inBG[i]}})
			d.inBG[i] = nil
			d.inScope[i] = nil
			d.inNoisy[i] = nil
			d.inDepth[i] = nil
			d.inNormal[i] = nil
			d.inVel[i] = nil
		}
	}
	if len(texs) > 0 || len(bgs) > 0 || len(d.resTrack) > 0 || d.resScope != nil {
		d.retired = append(d.retired, rtRetiredScope{
			scope:    d.resScope,
			textures: texs,
			bgs:      bgs,
			trackIDs: d.resTrack,
		})
		d.resScope = nil
		d.resTrack = nil
	}
}

func (d *SVGFDenoiser) allocTargets(w, h uint32) error {
	scope := rtOwnedChildScope(d.baseScope)
	var (
		hc, hm, hg, ap, av [2]*gpu.Texture
		tOutBG             [2]*gpu.BindGroup
		aBG                [2][3]*gpu.BindGroup
		tracks             []uint64
		err                error
	)
	rtRunInScope(scope, func() {
		for i := range 2 {
			var tr uint64
			hc[i], tr, err = rtCreateStorageRGBA16F(scope, d.dev, fmt.Sprintf("%s.hist_color.%d", d.label, i), w, h, d.retained)
			if err != nil {
				return
			}
			tracks = append(tracks, tr)
			hm[i], tr, err = rtCreateStorageRGBA16F(scope, d.dev, fmt.Sprintf("%s.hist_moments.%d", d.label, i), w, h, d.retained)
			if err != nil {
				return
			}
			tracks = append(tracks, tr)
			hg[i], tr, err = rtCreateStorageRGBA16F(scope, d.dev, fmt.Sprintf("%s.hist_gbuf.%d", d.label, i), w, h, d.retained)
			if err != nil {
				return
			}
			tracks = append(tracks, tr)
			ap[i], tr, err = rtCreateStorageRGBA16F(scope, d.dev, fmt.Sprintf("%s.atrous.%d", d.label, i), w, h, d.retained)
			if err != nil {
				return
			}
			tracks = append(tracks, tr)
			av[i], tr, err = rtCreateStorageRGBA16F(scope, d.dev, fmt.Sprintf("%s.atrous_var.%d", d.label, i), w, h, d.retained)
			if err != nil {
				return
			}
			tracks = append(tracks, tr)
		}
		for i := range 2 {
			tOutBG[i], err = d.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
				Label:  fmt.Sprintf("%s.temp_out_bg.%d", d.label, i),
				Layout: d.tempOutLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Texture: hc[i]},
					{Binding: 1, Texture: hm[i]},
					{Binding: 2, Texture: hg[i]},
					{Binding: 3, Texture: ap[0]},
				},
			})
			if err != nil {
				return
			}
			for slot := range 3 {
				// Slot 0 (first iteration) and slot 2 read atrous ping 0; slot 1 reads ping 1. Only the first iteration takes variance from the temporal moments texture.
				src := 0
				if slot == 1 {
					src = 1
				}
				dst := 1 - src
				srcVar := hm[i]
				if slot != 0 {
					srcVar = av[src]
				}
				aBG[i][slot], err = d.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
					Label:  fmt.Sprintf("%s.atrous_bg.%d.%d", d.label, i, slot),
					Layout: d.atrousLayout,
					Entries: []gpu.BindGroupEntry{
						{Binding: 0, Texture: ap[src]},
						{Binding: 1, Texture: srcVar},
						{Binding: 2, Texture: hg[i]},
						{Binding: 3, Texture: ap[dst]},
						{Binding: 4, Texture: av[dst]},
					},
				})
				if err != nil {
					return
				}
			}
		}
	})
	if err != nil {
		for _, id := range tracks {
			untrackGPUResource(id)
		}
		for i := range 2 {
			if tOutBG[i] != nil {
				_ = tOutBG[i].Close()
			}
			for j := range aBG[i] {
				if aBG[i][j] != nil {
					_ = aBG[i][j].Close()
				}
			}
			if hc[i] != nil {
				_ = hc[i].Close()
			}
			if hm[i] != nil {
				_ = hm[i].Close()
			}
			if hg[i] != nil {
				_ = hg[i].Close()
			}
			if ap[i] != nil {
				_ = ap[i].Close()
			}
			if av[i] != nil {
				_ = av[i].Close()
			}
		}
		if scope != nil {
			scope.Dispose()
		}
		return err
	}
	d.retireTargets()
	d.resScope = scope
	d.histColor = hc
	d.histMoments = hm
	d.histGBuf = hg
	d.atrousPing = ap
	d.atrousVar = av
	d.tempOutBG = tOutBG
	d.atrousBG = aBG
	d.resTrack = tracks
	d.width = w
	d.height = h
	d.hasHist = false
	d.lastOut = ap[0]
	return nil
}

// Output returns the most recently written denoised [gpu.FormatRGBA16Float]
// texture. RGB stores the denoised signal and A stores the filtered luminance
// variance (0 for sky texels).
func (d *SVGFDenoiser) Output() *gpu.Texture {
	if d == nil {
		return nil
	}
	return d.lastOut
}

// Width returns the current denoiser width in texels.
func (d *SVGFDenoiser) Width() uint32 {
	if d == nil {
		return 0
	}
	return d.width
}

// Height returns the current denoiser height in texels.
func (d *SVGFDenoiser) Height() uint32 {
	if d == nil {
		return 0
	}
	return d.height
}

// Valid reports whether d is open and all pipelines and ping-pong targets are
// valid and ready to execute.
func (d *SVGFDenoiser) Valid() bool {
	if d == nil || d.closed || d.tempPipe == nil || !d.tempPipe.Valid() || d.atrousPipe == nil || !d.atrousPipe.Valid() {
		return false
	}
	for i := range 2 {
		if d.histColor[i] == nil || !d.histColor[i].Valid() ||
			d.histMoments[i] == nil || !d.histMoments[i].Valid() ||
			d.histGBuf[i] == nil || !d.histGBuf[i].Valid() ||
			d.atrousPing[i] == nil || !d.atrousPing[i].Valid() ||
			d.atrousVar[i] == nil || !d.atrousVar[i].Valid() {
			return false
		}
	}
	return true
}

func (d *SVGFDenoiser) aliasesInternalTarget(tex *gpu.Texture) bool {
	if tex == nil {
		return false
	}
	for i := range 2 {
		if tex == d.histColor[i] || tex == d.histMoments[i] || tex == d.histGBuf[i] || tex == d.atrousPing[i] || tex == d.atrousVar[i] {
			return true
		}
	}
	return false
}

// ResetHistory invalidates accumulated temporal history so the next
// [SVGFDenoiser.Denoise] call restarts cleanly (e.g. after a camera cut).
func (d *SVGFDenoiser) ResetHistory() {
	if d == nil {
		return
	}
	d.hasHist = false
}

// Resize reallocates internal ping-pong history and wavelet buffers to w x h
// and resets temporal history. Previous targets are retired safely until
// [SVGFDenoiser.BeginFrame] or [SVGFDenoiser.Close].
func (d *SVGFDenoiser) Resize(w, h uint32) error {
	if !d.Valid() {
		return fmt.Errorf("%w: SVGFDenoiser is closed", ErrInvalidRayTracing)
	}
	if w == 0 || h == 0 {
		return fmt.Errorf("%w: SVGF dimensions %dx%d must be positive", ErrInvalidRayTracing, w, h)
	}
	if w == d.width && h == d.height {
		return nil
	}
	return d.allocTargets(w, h)
}

func (d *SVGFDenoiser) ensureTempInBindGroup(curr int, noisy, depth, normal, vel *gpu.Texture) (*gpu.BindGroup, error) {
	if normal == nil {
		normal = d.fallbackNrm
	}
	if vel == nil {
		vel = d.fallbackVel
	}
	if d.inBG[curr] != nil && d.inBG[curr].Valid() &&
		d.inNoisy[curr] == noisy && d.inDepth[curr] == depth &&
		d.inNormal[curr] == normal && d.inVel[curr] == vel {
		return d.inBG[curr], nil
	}
	prev := 1 - curr
	scope := rtOwnedChildScope(d.baseScope)
	var (
		bg  *gpu.BindGroup
		err error
	)
	rtRunInScope(scope, func() {
		bg, err = d.dev.CreateBindGroupDesc(scope, gpu.BindGroupDesc{
			Label:  fmt.Sprintf("%s.temp_in_bg.%d", d.label, curr),
			Layout: d.tempInLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Texture: noisy},
				{Binding: 1, Texture: depth},
				{Binding: 2, Texture: normal},
				{Binding: 3, Texture: vel},
				{Binding: 4, Texture: d.histColor[prev]},
				{Binding: 5, Texture: d.histMoments[prev]},
				{Binding: 6, Texture: d.histGBuf[prev]},
			},
		})
	})
	if err != nil {
		if scope != nil {
			scope.Dispose()
		}
		return nil, err
	}
	if d.inBG[curr] != nil {
		d.retired = append(d.retired, rtRetiredScope{scope: d.inScope[curr], bgs: []*gpu.BindGroup{d.inBG[curr]}})
	}
	d.inScope[curr] = scope
	d.inBG[curr] = bg
	d.inNoisy[curr] = noisy
	d.inDepth[curr] = depth
	d.inNormal[curr] = normal
	d.inVel[curr] = vel
	return bg, nil
}

// Denoise records the temporal reprojection + variance-guided à-trous spatial
// passes onto target (*gpu.Encoder or *gpu.Frame) without calling dev.Submit,
// returning the denoised [gpu.FormatRGBA16Float] output texture (RGB = denoised
// signal, A = filtered luminance variance).
func (d *SVGFDenoiser) Denoise(target any, in SVGFInput) (*gpu.Texture, error) {
	if !d.Valid() {
		return nil, fmt.Errorf("%w: SVGFDenoiser is closed", ErrInvalidRayTracing)
	}
	ct, ok := target.(rtComputeTarget)
	if !ok || ct == nil {
		return nil, fmt.Errorf("%w: target must be *gpu.Encoder or *gpu.Frame", ErrInvalidRayTracing)
	}
	if in.Noisy == nil || !in.Noisy.Valid() {
		return nil, fmt.Errorf("%w: valid Noisy texture is required", ErrInvalidRayTracing)
	}
	if in.Depth == nil || !in.Depth.Valid() {
		return nil, fmt.Errorf("%w: valid Depth texture is required", ErrInvalidRayTracing)
	}
	if nDesc := in.Noisy.Desc(); nDesc.Width != d.width || nDesc.Height != d.height {
		return nil, fmt.Errorf("%w: Noisy dimensions %dx%d do not match SVGF %dx%d", ErrInvalidRayTracing, nDesc.Width, nDesc.Height, d.width, d.height)
	}
	if dDesc := in.Depth.Desc(); dDesc.Width != d.width || dDesc.Height != d.height {
		return nil, fmt.Errorf("%w: Depth dimensions %dx%d do not match SVGF %dx%d", ErrInvalidRayTracing, dDesc.Width, dDesc.Height, d.width, d.height)
	}
	if d.aliasesInternalTarget(in.Noisy) || d.aliasesInternalTarget(in.Depth) {
		return nil, fmt.Errorf("%w: SVGF input textures must not alias denoiser internal targets", ErrInvalidRayTracing)
	}
	if in.Normal != nil {
		if !in.Normal.Valid() {
			return nil, fmt.Errorf("%w: invalid Normal texture", ErrInvalidRayTracing)
		}
		if nmDesc := in.Normal.Desc(); nmDesc.Width != d.width || nmDesc.Height != d.height {
			return nil, fmt.Errorf("%w: Normal dimensions %dx%d do not match SVGF %dx%d", ErrInvalidRayTracing, nmDesc.Width, nmDesc.Height, d.width, d.height)
		}
		if d.aliasesInternalTarget(in.Normal) {
			return nil, fmt.Errorf("%w: Normal texture must not alias denoiser internal targets", ErrInvalidRayTracing)
		}
	}
	if in.Velocity != nil {
		if !in.Velocity.Valid() {
			return nil, fmt.Errorf("%w: invalid Velocity texture", ErrInvalidRayTracing)
		}
		if vDesc := in.Velocity.Desc(); vDesc.Width != d.width || vDesc.Height != d.height {
			return nil, fmt.Errorf("%w: Velocity dimensions %dx%d do not match SVGF %dx%d", ErrInvalidRayTracing, vDesc.Width, vDesc.Height, d.width, d.height)
		}
		if d.aliasesInternalTarget(in.Velocity) {
			return nil, fmt.Errorf("%w: Velocity texture must not alias denoiser internal targets", ErrInvalidRayTracing)
		}
	}
	if !finiteMat4(in.InvViewProj) {
		return nil, fmt.Errorf("%w: InvViewProj contains non-finite values", ErrInvalidRayTracing)
	}
	if !finite3(in.CameraPos) {
		return nil, fmt.Errorf("%w: CameraPos contains non-finite values", ErrInvalidRayTracing)
	}
	if !finite3(in.PrevCameraPos) {
		return nil, fmt.Errorf("%w: PrevCameraPos contains non-finite values", ErrInvalidRayTracing)
	}
	prevVP := in.PrevViewProj
	if rtIsZeroMat4(prevVP) {
		if inv, ok := in.InvViewProj.Inverse(); ok {
			prevVP = inv
		} else {
			prevVP = math3d.Mat4Identity()
		}
	}
	if !finiteMat4(prevVP) {
		return nil, fmt.Errorf("%w: PrevViewProj contains non-finite values", ErrInvalidRayTracing)
	}
	invView := in.InvView
	if rtIsZeroMat4(invView) {
		invView = math3d.Mat4Identity()
	}
	if !finiteMat4(invView) {
		return nil, fmt.Errorf("%w: InvView contains non-finite values", ErrInvalidRayTracing)
	}

	prevCam := in.PrevCameraPos
	if prevCam == (math3d.Vec3{}) {
		if d.hasHist {
			prevCam = d.prevCamPos
		} else {
			prevCam = in.CameraPos
		}
	}

	alphaCol := in.AlphaColor
	if !finite(alphaCol) || alphaCol <= 0 {
		alphaCol = 0.1
	}
	alphaCol = clamp01(alphaCol)
	alphaMom := in.AlphaMoments
	if !finite(alphaMom) || alphaMom <= 0 {
		alphaMom = 0.2
	}
	alphaMom = clamp01(alphaMom)
	maxHist := in.MaxHistoryLength
	if maxHist == 0 {
		maxHist = 32
	}
	depthSigma := in.DepthSigma
	if !finite(depthSigma) || depthSigma <= 0 {
		depthSigma = 0.08
	}
	normThresh := in.NormalThreshold
	if !finite(normThresh) || normThresh <= 0 {
		normThresh = 0.90
	}
	velScale := in.VelocityScale
	if !finite(velScale) || velScale == 0 {
		velScale = 1.0
	}
	phiCol := in.PhiColor
	if !finite(phiCol) || phiCol <= 0 {
		phiCol = 4.0
	}
	phiNorm := in.PhiNormal
	if !finite(phiNorm) || phiNorm <= 0 {
		phiNorm = 64.0
	}
	phiDepth := in.PhiDepth
	if !finite(phiDepth) || phiDepth <= 0 {
		phiDepth = 0.08
	}

	iters := in.Iterations
	if in.DisableSpatial {
		iters = 0
	} else if iters == 0 {
		iters = 3
	} else if iters > 5 {
		iters = 5
	}

	var flags uint32
	if in.ReversedZ {
		flags |= 1 << 0
	}
	if in.Normal != nil && in.Normal.Valid() {
		flags |= 1 << 1
	}
	if in.NormalsInWorldSpace {
		flags |= 1 << 2
	}
	if in.Velocity != nil && in.Velocity.Valid() {
		flags |= 1 << 3
	}
	if !d.hasHist {
		flags |= 1 << 4
	}

	curr := d.histIdx
	tBuf := d.scratchTB[:]
	clear(tBuf)
	rtPutMat4(tBuf[0:], in.InvViewProj)
	rtPutMat4(tBuf[64:], prevVP)
	rtPutMat4(tBuf[128:], invView)
	rtPutVec4(tBuf[192:], in.CameraPos.X, in.CameraPos.Y, in.CameraPos.Z, velScale)
	rtPutVec4(tBuf[208:], prevCam.X, prevCam.Y, prevCam.Z, 0)
	rtPutVec4(tBuf[224:], float32(d.width), float32(d.height), 1.0/float32(d.width), 1.0/float32(d.height))
	rtPutVec4(tBuf[240:], alphaCol, alphaMom, depthSigma, normThresh)
	rtPutUvec4(tBuf[256:], d.frameSeq, maxHist, flags, 0)

	tUBG, tUOff, err := d.tempRing.writeSlot(tBuf)
	if err != nil {
		return nil, err
	}
	tInBG, err := d.ensureTempInBindGroup(curr, in.Noisy, in.Depth, in.Normal, in.Velocity)
	if err != nil {
		return nil, err
	}

	// Stage 1: temporal reprojection & moments.
	tPass := ct.BeginComputePass()
	tPass.SetPipeline(d.tempPipe)
	tPass.SetBindGroup(0, tUBG, tUOff)
	tPass.SetBindGroup(1, tInBG)
	tPass.SetBindGroup(2, d.tempOutBG[curr])
	tErr := rtDispatch2D(tPass, d.width, d.height)
	tPass.End()
	if tErr != nil {
		return nil, tErr
	}

	// Stage 2: multi-iteration variance-guided à-trous spatial filter.
	srcIdx := 0
	for iter := range iters {
		stepSize := float32(uint32(1) << iter)
		aBuf := d.scratchAB[:]
		clear(aBuf)
		rtPutVec4(aBuf[0:], float32(d.width), float32(d.height), 1.0/float32(d.width), 1.0/float32(d.height))
		rtPutVec4(aBuf[16:], stepSize, phiCol, phiNorm, phiDepth)
		rtPutUvec4(aBuf[32:], iter, 0, 0, 0)

		aUBG, aUOff, err := d.atrousRing.writeSlot(aBuf)
		if err != nil {
			return nil, err
		}
		aPass := ct.BeginComputePass()
		aPass.SetPipeline(d.atrousPipe)
		aPass.SetBindGroup(0, aUBG, aUOff)
		aPass.SetBindGroup(1, d.atrousBG[curr][svgfAtrousBGIndex(iter)])
		aErr := rtDispatch2D(aPass, d.width, d.height)
		aPass.End()
		if aErr != nil {
			return nil, aErr
		}
		srcIdx = 1 - srcIdx
	}

	d.lastOut = d.atrousPing[srcIdx]
	d.histIdx = 1 - curr
	d.hasHist = true
	d.prevCamPos = in.CameraPos
	d.frameSeq++
	return d.lastOut, nil
}

// BeginFrame resets dynamic uniform offsets and frees retired GPU targets and
// bind groups.
func (d *SVGFDenoiser) BeginFrame() {
	if d == nil || d.closed {
		return
	}
	d.tempRing.beginFrame()
	d.atrousRing.beginFrame()
	for i := range d.retired {
		d.retired[i].closeAll()
	}
	d.retired = d.retired[:0]
}

// Close releases all GPU resources owned by d and untracks them from [Resources].
func (d *SVGFDenoiser) Close() error {
	if d == nil {
		return nil
	}
	d.closeInternal(false)
	return nil
}

func (d *SVGFDenoiser) closeInternal(fromCleanup bool) {
	if d.closed {
		return
	}
	d.closed = true
	d.retireTargets()
	for i := range d.retired {
		d.retired[i].closeAll()
	}
	d.retired = nil
	if d.tempRing != nil {
		_ = d.tempRing.Close()
		d.tempRing = nil
	}
	if d.atrousRing != nil {
		_ = d.atrousRing.Close()
		d.atrousRing = nil
	}
	if d.tempPipe != nil {
		_ = d.tempPipe.Close()
		d.tempPipe = nil
	}
	if d.atrousPipe != nil {
		_ = d.atrousPipe.Close()
		d.atrousPipe = nil
	}
	if d.fallbackNrm != nil {
		_ = d.fallbackNrm.Close()
		d.fallbackNrm = nil
	}
	if d.fallbackVel != nil {
		_ = d.fallbackVel.Close()
		d.fallbackVel = nil
	}
	if d.tempInLayout != nil {
		_ = d.tempInLayout.Close()
		d.tempInLayout = nil
	}
	if d.tempOutLayout != nil {
		_ = d.tempOutLayout.Close()
		d.tempOutLayout = nil
	}
	if d.atrousLayout != nil {
		_ = d.atrousLayout.Close()
		d.atrousLayout = nil
	}
	for _, id := range d.baseTrack {
		untrackGPUResource(id)
	}
	d.baseTrack = nil
	if d.baseScope != nil && !fromCleanup {
		d.baseScope.Dispose()
		d.baseScope = nil
	}
}

// ============================================================================
// 5. Unified RayTracingPipeline (Capability Check & Raster Fallback Hook)
// ============================================================================

// RayTracingPipelineOptions configures [NewRayTracingPipeline].
type RayTracingPipelineOptions struct {
	Label               string
	Width               uint32
	Height              uint32
	MaxInstances        uint32
	EnableShadows       bool
	EnableReflections   bool
	EnableAO            bool
	EnableDenoiser      bool
	ForceRasterFallback bool
	Retained            bool
}

// RayTracingPipeline bundles [RayTracingScene], [RTShadowPass],
// [RTReflectionPass], [RTAOPass], and per-effect [SVGFDenoiser] instances with
// automatic capability probing and clean raster fallback.
//
// When [SupportsRayTracing] is false (or ForceRasterFallback is true),
// [NewRayTracingPipeline] succeeds in raster-fallback mode with [Active] ==
// false and zero RT GPU allocations so callers can route seamlessly to raster
// CSM, [SSRPass], and [SSAOPass].
type RayTracingPipeline struct {
	baseScope *core.Scope
	backend   RayTracingBackend
	active    bool
	closed    bool

	scene     *RayTracingScene
	shadows   *RTShadowPass
	refls     *RTReflectionPass
	ao        *RTAOPass
	shadowDen *SVGFDenoiser
	reflDen   *SVGFDenoiser
	aoDen     *SVGFDenoiser
}

// NewRayTracingPipeline creates a capability-aware [RayTracingPipeline].
// If none of EnableShadows / EnableReflections / EnableAO is set, all three
// default to enabled.
func NewRayTracingPipeline(cx *core.Scope, dev *gpu.Device, opts RayTracingPipelineOptions) (*RayTracingPipeline, error) {
	if dev == nil {
		return nil, fmt.Errorf("%w: nil device", ErrInvalidRayTracing)
	}
	if opts.Width == 0 || opts.Height == 0 {
		return nil, fmt.Errorf("%w: pipeline dimensions %dx%d must be positive", ErrInvalidRayTracing, opts.Width, opts.Height)
	}
	if opts.ForceRasterFallback || !SupportsRayTracing(dev) {
		return &RayTracingPipeline{
			backend: RayTracingBackendRasterFallback,
			active:  false,
		}, nil
	}

	label := opts.Label
	if label == "" {
		label = "raytrace"
	}
	enShadows := opts.EnableShadows
	enRefl := opts.EnableReflections
	enAO := opts.EnableAO
	if !enShadows && !enRefl && !enAO {
		enShadows = true
		enRefl = true
		enAO = true
	}

	p := &RayTracingPipeline{
		baseScope: rtOwnedChildScope(cx),
		backend:   SelectRayTracingBackend(dev),
		active:    true,
	}

	var err error
	rtRunInScope(p.baseScope, func() {
		p.scene, err = NewRayTracingScene(p.baseScope, dev, RayTracingSceneOptions{
			Label:        label,
			MaxInstances: opts.MaxInstances,
			Retained:     opts.Retained,
		})
		if err != nil {
			return
		}
		if enShadows {
			p.shadows, err = NewRTShadowPass(p.baseScope, dev, p.scene, RTShadowPassOptions{
				Label:    label + ".shadow",
				Width:    opts.Width,
				Height:   opts.Height,
				Retained: opts.Retained,
			})
			if err != nil {
				return
			}
			if opts.EnableDenoiser {
				p.shadowDen, err = NewSVGFDenoiser(p.baseScope, dev, SVGFDenoiserOptions{
					Label:    label + ".shadow_svgf",
					Width:    opts.Width,
					Height:   opts.Height,
					Retained: opts.Retained,
				})
				if err != nil {
					return
				}
			}
		}
		if enRefl {
			p.refls, err = NewRTReflectionPass(p.baseScope, dev, p.scene, RTReflectionPassOptions{
				Label:    label + ".reflection",
				Width:    opts.Width,
				Height:   opts.Height,
				Retained: opts.Retained,
			})
			if err != nil {
				return
			}
			if opts.EnableDenoiser {
				p.reflDen, err = NewSVGFDenoiser(p.baseScope, dev, SVGFDenoiserOptions{
					Label:    label + ".reflection_svgf",
					Width:    opts.Width,
					Height:   opts.Height,
					Retained: opts.Retained,
				})
				if err != nil {
					return
				}
			}
		}
		if enAO {
			p.ao, err = NewRTAOPass(p.baseScope, dev, p.scene, RTAOPassOptions{
				Label:    label + ".rtao",
				Width:    opts.Width,
				Height:   opts.Height,
				Retained: opts.Retained,
			})
			if err != nil {
				return
			}
			if opts.EnableDenoiser {
				p.aoDen, err = NewSVGFDenoiser(p.baseScope, dev, SVGFDenoiserOptions{
					Label:    label + ".rtao_svgf",
					Width:    opts.Width,
					Height:   opts.Height,
					Retained: opts.Retained,
				})
				if err != nil {
					return
				}
			}
		}
		if p.baseScope != nil {
			p.baseScope.Cleanup(func() {
				p.closeInternal(true)
			})
		}
	})
	if err != nil {
		_ = p.Close()
		return nil, err
	}
	return p, nil
}

// Active reports whether RayQuery ray tracing is active (false means the caller
// should execute its raster fallback path).
func (p *RayTracingPipeline) Active() bool { return p != nil && !p.closed && p.active }

// Backend returns the active [RayTracingBackend].
func (p *RayTracingPipeline) Backend() RayTracingBackend {
	if p == nil {
		return RayTracingBackendRasterFallback
	}
	return p.backend
}

// Scene returns the managed [RayTracingScene], or nil in raster fallback mode.
func (p *RayTracingPipeline) Scene() *RayTracingScene {
	if p == nil {
		return nil
	}
	return p.scene
}

// Shadows returns the [RTShadowPass], or nil if disabled or in raster fallback.
func (p *RayTracingPipeline) Shadows() *RTShadowPass {
	if p == nil {
		return nil
	}
	return p.shadows
}

// Reflections returns the [RTReflectionPass], or nil if disabled or in raster fallback.
func (p *RayTracingPipeline) Reflections() *RTReflectionPass {
	if p == nil {
		return nil
	}
	return p.refls
}

// AO returns the [RTAOPass], or nil if disabled or in raster fallback.
func (p *RayTracingPipeline) AO() *RTAOPass {
	if p == nil {
		return nil
	}
	return p.ao
}

// ShadowDenoiser returns the shadow [SVGFDenoiser], or nil if disabled/fallback.
func (p *RayTracingPipeline) ShadowDenoiser() *SVGFDenoiser {
	if p == nil {
		return nil
	}
	return p.shadowDen
}

// ReflectionDenoiser returns the reflection [SVGFDenoiser], or nil if disabled/fallback.
func (p *RayTracingPipeline) ReflectionDenoiser() *SVGFDenoiser {
	if p == nil {
		return nil
	}
	return p.reflDen
}

// AODenoiser returns the RTAO [SVGFDenoiser], or nil if disabled/fallback.
func (p *RayTracingPipeline) AODenoiser() *SVGFDenoiser {
	if p == nil {
		return nil
	}
	return p.aoDen
}

// RunOrFallback invokes rtFn when p is active, or rasterFallbackFn when running
// in raster fallback mode.
func (p *RayTracingPipeline) RunOrFallback(rtFn func(*RayTracingPipeline) error, rasterFallbackFn func() error) error {
	if p.Active() {
		if rtFn == nil {
			return nil
		}
		return rtFn(p)
	}
	if rasterFallbackFn == nil {
		return nil
	}
	return rasterFallbackFn()
}

// Resize updates all enabled RT passes and SVGF denoisers to w x h.
func (p *RayTracingPipeline) Resize(w, h uint32) error {
	if !p.Active() {
		return nil
	}
	if p.shadows != nil {
		if err := p.shadows.Resize(w, h); err != nil {
			return err
		}
	}
	if p.refls != nil {
		if err := p.refls.Resize(w, h); err != nil {
			return err
		}
	}
	if p.ao != nil {
		if err := p.ao.Resize(w, h); err != nil {
			return err
		}
	}
	if p.shadowDen != nil {
		if err := p.shadowDen.Resize(w, h); err != nil {
			return err
		}
	}
	if p.reflDen != nil {
		if err := p.reflDen.Resize(w, h); err != nil {
			return err
		}
	}
	if p.aoDen != nil {
		if err := p.aoDen.Resize(w, h); err != nil {
			return err
		}
	}
	return nil
}

// ResetHistory resets temporal history on all enabled [SVGFDenoiser] passes.
func (p *RayTracingPipeline) ResetHistory() {
	if !p.Active() {
		return
	}
	if p.shadowDen != nil {
		p.shadowDen.ResetHistory()
	}
	if p.reflDen != nil {
		p.reflDen.ResetHistory()
	}
	if p.aoDen != nil {
		p.aoDen.ResetHistory()
	}
}

// BeginFrame flushes deferred retirements and resets uniform ring cursors on
// the scene, RT passes, and denoisers.
func (p *RayTracingPipeline) BeginFrame() {
	if !p.Active() {
		return
	}
	if p.scene != nil {
		p.scene.BeginFrame()
	}
	if p.shadows != nil {
		p.shadows.BeginFrame()
	}
	if p.refls != nil {
		p.refls.BeginFrame()
	}
	if p.ao != nil {
		p.ao.BeginFrame()
	}
	if p.shadowDen != nil {
		p.shadowDen.BeginFrame()
	}
	if p.reflDen != nil {
		p.reflDen.BeginFrame()
	}
	if p.aoDen != nil {
		p.aoDen.BeginFrame()
	}
}

// Close releases all GPU resources owned by p idempotently.
func (p *RayTracingPipeline) Close() error {
	if p == nil {
		return nil
	}
	p.closeInternal(false)
	return nil
}

func (p *RayTracingPipeline) closeInternal(fromCleanup bool) {
	if p.closed {
		return
	}
	p.closed = true
	if p.shadowDen != nil {
		_ = p.shadowDen.Close()
		p.shadowDen = nil
	}
	if p.reflDen != nil {
		_ = p.reflDen.Close()
		p.reflDen = nil
	}
	if p.aoDen != nil {
		_ = p.aoDen.Close()
		p.aoDen = nil
	}
	if p.shadows != nil {
		_ = p.shadows.Close()
		p.shadows = nil
	}
	if p.refls != nil {
		_ = p.refls.Close()
		p.refls = nil
	}
	if p.ao != nil {
		_ = p.ao.Close()
		p.ao = nil
	}
	if p.scene != nil {
		_ = p.scene.Close()
		p.scene = nil
	}
	if p.baseScope != nil && !fromCleanup {
		p.baseScope.Dispose()
		p.baseScope = nil
	}
}

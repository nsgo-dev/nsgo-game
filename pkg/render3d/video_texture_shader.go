package render3d

import (
	"encoding/binary"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	videoYUVUniformSize = 64
	videoYUVPresetCount = 8 // 2 ColorSpace x 2 ColorRange x 2 OutputLinear
)

const videoYUVCommonWGSL = `struct VideoYUVParams {
	range_params: vec4<f32>,
	row0: vec4<f32>,
	row1: vec4<f32>,
	row2: vec4<f32>,
}

struct VideoVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_video_yuv(@builtin(vertex_index) vid: u32) -> VideoVertexOut {
	var out: VideoVertexOut;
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

fn video_srgb_to_linear_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.04045) {
		return v / 12.92;
	}
	return pow((v + 0.055) / 1.055, 2.4);
}

fn video_chroma_uv(uv: vec2<f32>, y_dims: vec2<u32>, c_dims: vec2<u32>) -> vec2<f32> {
	let y_f = vec2<f32>(y_dims);
	let c_f = max(vec2<f32>(c_dims), vec2<f32>(1.0, 1.0));
	var scale = vec2<f32>(1.0, 1.0);
	if (c_dims.x < y_dims.x) {
		scale.x = y_f.x / (2.0 * c_f.x);
	}
	if (c_dims.y < y_dims.y) {
		scale.y = y_f.y / (2.0 * c_f.y);
	}
	let half_texel = vec2<f32>(0.5, 0.5) / c_f;
	return clamp(uv * scale, half_texel, vec2<f32>(1.0, 1.0) - half_texel);
}

fn video_yuv_to_rgba(p: VideoYUVParams, y_raw: f32, u_raw: f32, v_raw: f32) -> vec4<f32> {
	let y = (y_raw - p.range_params.x) * p.range_params.y;
	let cb = (u_raw - p.range_params.z) * p.range_params.w;
	let cr = (v_raw - p.range_params.z) * p.range_params.w;
	let r = clamp(y + p.row0.z * cr, 0.0, 1.0);
	let g = clamp(y + p.row1.y * cb + p.row1.z * cr, 0.0, 1.0);
	let b = clamp(y + p.row2.y * cb, 0.0, 1.0);
	if (p.row0.w > 0.5) {
		return vec4<f32>(
			video_srgb_to_linear_ch(r),
			video_srgb_to_linear_ch(g),
			video_srgb_to_linear_ch(b),
			1.0,
		);
	}
	return vec4<f32>(r, g, b, 1.0);
}
`

// VideoYUVNV12WGSL converts semi-planar 4:2:0 NV12 (R8 luma at binding 1 + RG8 interleaved
// CbCr chroma at binding 2) into RGB using BT.709 or BT.601 matrices in limited or full range,
// with optional sRGB-to-linear transfer so writing into [gpu.FormatRGBA8UnormSRGB] preserves
// exact video color values.
const VideoYUVNV12WGSL = videoYUVCommonWGSL + `
@group(0) @binding(0) var<uniform> yuv_params: VideoYUVParams;
@group(0) @binding(1) var y_tex: texture_2d<f32>;
@group(0) @binding(2) var uv_tex: texture_2d<f32>;
@group(0) @binding(3) var yuv_sampler: sampler;

@fragment
fn fs_video_nv12(in: VideoVertexOut) -> @location(0) vec4<f32> {
	let y_raw = textureSampleLevel(y_tex, yuv_sampler, in.uv, 0.0).r;
	let c_uv = video_chroma_uv(in.uv, textureDimensions(y_tex), textureDimensions(uv_tex));
	let uv_raw = textureSampleLevel(uv_tex, yuv_sampler, c_uv, 0.0).rg;
	return video_yuv_to_rgba(yuv_params, y_raw, uv_raw.x, uv_raw.y);
}
`

// VideoYUVI420WGSL converts planar 4:2:0 I420 (R8 luma at binding 1, R8 Cb at binding 2,
// R8 Cr at binding 3) into RGB using BT.709 or BT.601 matrices in limited or full range,
// with optional sRGB-to-linear transfer for [gpu.FormatRGBA8UnormSRGB] targets.
const VideoYUVI420WGSL = videoYUVCommonWGSL + `
@group(0) @binding(0) var<uniform> yuv_params: VideoYUVParams;
@group(0) @binding(1) var y_tex: texture_2d<f32>;
@group(0) @binding(2) var u_tex: texture_2d<f32>;
@group(0) @binding(3) var v_tex: texture_2d<f32>;
@group(0) @binding(4) var yuv_sampler: sampler;

@fragment
fn fs_video_i420(in: VideoVertexOut) -> @location(0) vec4<f32> {
	let y_raw = textureSampleLevel(y_tex, yuv_sampler, in.uv, 0.0).r;
	let c_uv = video_chroma_uv(in.uv, textureDimensions(y_tex), textureDimensions(u_tex));
	let u_raw = textureSampleLevel(u_tex, yuv_sampler, c_uv, 0.0).r;
	let v_raw = textureSampleLevel(v_tex, yuv_sampler, c_uv, 0.0).r;
	return video_yuv_to_rgba(yuv_params, y_raw, u_raw, v_raw);
}
`

// EquirectangularSkyboxWGSL renders a 2D equirectangular (latitude-longitude) panorama—such
// as a 360-degree [VideoTexture]—as an infinitely distant or ground-projected skybox using the
// same [SkyboxUniform] block and depth-plane conventions as [SkyboxWGSL].
const EquirectangularSkyboxWGSL = skyboxParamsWGSL + `@group(0) @binding(0) var<uniform> skybox: SkyboxParams;
@group(0) @binding(1) var equirect_tex: texture_2d<f32>;
@group(0) @binding(2) var equirect_sampler: sampler;

` + skyboxHelpersWGSL + `struct EquirectSkyboxVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) dir: vec3<f32>,
	@location(1) origin: vec3<f32>,
}

@vertex
fn vs_equirect_skybox(@builtin(vertex_index) vid: u32) -> EquirectSkyboxVertexOut {
	var ndc = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		ndc = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		ndc = vec2<f32>(-1.0, 3.0);
	}
	var out: EquirectSkyboxVertexOut;
	out.pos = vec4<f32>(ndc, 1.0, 1.0);
	if (skybox.ortho_flag > 0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p0;
		out.dir = p1 - p0;
	} else if (skybox.ortho_flag < -0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p1;
		out.dir = p0 - p1;
	} else {
		let world = skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0);
		out.origin = skybox.cam_pos.xyz;
		out.dir = world.xyz;
	}
	return out;
}

@fragment
fn fs_equirect_skybox(in: EquirectSkyboxVertexOut) -> @location(0) vec4<f32> {
	let world_dir = normalize(in.dir);
	let proj_dir = skybox_project_grounded(in.origin, world_dir, skybox.ground_center.xyz, skybox.inv_rot0.w, skybox.inv_rot1.w);
	let d = skybox_rotate_dir(proj_dir);
	let phi = atan2(d.z, d.x);
	let theta = acos(clamp(d.y, -1.0, 1.0));
	let u = 0.5 + phi * 0.15915494309189535;
	let v = theta * 0.3183098861837907;
	let sampled = textureSampleLevel(equirect_tex, equirect_sampler, vec2<f32>(u, v), skybox.lod);
	return vec4<f32>(sampled.rgb * (skybox.exposure * skybox.bg_intensity), 1.0);
}
`

// EquirectangularSkyboxToneMapWGSL is [EquirectangularSkyboxWGSL] with Reinhard tone mapping
// and gamma 2.2 encoding applied after exposure, matching [SkyboxToneMapWGSL].
const EquirectangularSkyboxToneMapWGSL = skyboxParamsWGSL + `@group(0) @binding(0) var<uniform> skybox: SkyboxParams;
@group(0) @binding(1) var equirect_tex: texture_2d<f32>;
@group(0) @binding(2) var equirect_sampler: sampler;

` + skyboxHelpersWGSL + `struct EquirectSkyboxVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) dir: vec3<f32>,
	@location(1) origin: vec3<f32>,
}

@vertex
fn vs_equirect_skybox(@builtin(vertex_index) vid: u32) -> EquirectSkyboxVertexOut {
	var ndc = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		ndc = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		ndc = vec2<f32>(-1.0, 3.0);
	}
	var out: EquirectSkyboxVertexOut;
	out.pos = vec4<f32>(ndc, 1.0, 1.0);
	if (skybox.ortho_flag > 0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p0;
		out.dir = p1 - p0;
	} else if (skybox.ortho_flag < -0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p1;
		out.dir = p0 - p1;
	} else {
		let world = skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0);
		out.origin = skybox.cam_pos.xyz;
		out.dir = world.xyz;
	}
	return out;
}

@fragment
fn fs_equirect_skybox(in: EquirectSkyboxVertexOut) -> @location(0) vec4<f32> {
	let world_dir = normalize(in.dir);
	let proj_dir = skybox_project_grounded(in.origin, world_dir, skybox.ground_center.xyz, skybox.inv_rot0.w, skybox.inv_rot1.w);
	let d = skybox_rotate_dir(proj_dir);
	let phi = atan2(d.z, d.x);
	let theta = acos(clamp(d.y, -1.0, 1.0));
	let u = 0.5 + phi * 0.15915494309189535;
	let v = theta * 0.3183098861837907;
	let sampled = textureSampleLevel(equirect_tex, equirect_sampler, vec2<f32>(u, v), skybox.lod);
	let c = max(sampled.rgb * (skybox.exposure * skybox.bg_intensity), vec3<f32>(0.0, 0.0, 0.0));
	let mapped = c / (c + vec3<f32>(1.0, 1.0, 1.0));
	let srgb = pow(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)), vec3<f32>(1.0 / 2.2, 1.0 / 2.2, 1.0 / 2.2));
	return vec4<f32>(srgb, 1.0);
}
`

func compileEquirectSkyboxShader(toneMap, reversedZ bool) (*gpu.ShaderModule, error) {
	src := EquirectangularSkyboxWGSL
	if toneMap {
		src = EquirectangularSkyboxToneMapWGSL
	}
	if reversedZ {
		src = strings.Replace(src, "out.pos = vec4<f32>(ndc, 1.0, 1.0);", "out.pos = vec4<f32>(ndc, 0.0, 1.0);", 1)
	}
	return compileCachedWGSL(src)
}

func videoYUVPresetIndex(space VideoColorSpace, rng VideoColorRange, outputLinear bool) uint32 {
	var idx uint32
	if space == VideoColorBT601 {
		idx |= 1
	}
	if rng == VideoRangeFull {
		idx |= 2
	}
	if outputLinear {
		idx |= 4
	}
	return idx
}

func videoYUVMatrixCoeffs(space VideoColorSpace) (crToR, cbToG, crToG, cbToB float32) {
	switch space {
	case VideoColorBT601:
		// ITU-R BT.601: Kr = 0.299, Kb = 0.114, Kg = 0.587
		return 1.402, -0.34413629, -0.71413629, 1.772
	default:
		// ITU-R BT.709: Kr = 0.2126, Kb = 0.0722, Kg = 0.7152
		return 1.5748, -0.18732427, -0.46812427, 1.8556
	}
}

func videoYUVRangeParams(rng VideoColorRange) (yBias, yScale, cBias, cScale float32) {
	const chromaNeutral = float32(128.0 / 255.0)
	switch rng {
	case VideoRangeFull:
		return 0.0, 1.0, chromaNeutral, 1.0
	default:
		return float32(16.0 / 255.0), float32(255.0 / 219.0), chromaNeutral, float32(255.0 / 224.0)
	}
}

func encodeVideoYUVParams(dst []byte, space VideoColorSpace, rng VideoColorRange, outputLinear bool) {
	yBias, yScale, cBias, cScale := videoYUVRangeParams(rng)
	crToR, cbToG, crToG, cbToB := videoYUVMatrixCoeffs(space)
	linFlag := float32(0.0)
	if outputLinear {
		linFlag = 1.0
	}
	vals := [16]float32{
		yBias, yScale, cBias, cScale,
		1.0, 0.0, crToR, linFlag,
		1.0, cbToG, crToG, 0.0,
		1.0, cbToB, 0.0, 0.0,
	}
	for i, v := range vals {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
}

func buildVideoYUVPresetBufferData(align uint64) []byte {
	buf := make([]byte, videoYUVPresetCount*align)
	spaces := [2]VideoColorSpace{VideoColorBT709, VideoColorBT601}
	ranges := [2]VideoColorRange{VideoRangeLimited, VideoRangeFull}
	lins := [2]bool{false, true}
	for _, s := range spaces {
		for _, r := range ranges {
			for _, l := range lins {
				idx := videoYUVPresetIndex(s, r, l)
				off := uint64(idx) * align
				encodeVideoYUVParams(buf[off:off+videoYUVUniformSize], s, r, l)
			}
		}
	}
	return buf
}

// VideoYUVToRGB evaluates the exact ITU-R BT.709 or BT.601 YCbCr-to-R'G'B' conversion
// used by [VideoYUVNV12WGSL] and [VideoYUVI420WGSL], returning display-encoded RGB in [0, 1].
func VideoYUVToRGB(yByte, uByte, vByte byte, space VideoColorSpace, rng VideoColorRange) [3]float32 {
	yBias, yScale, cBias, cScale := videoYUVRangeParams(rng)
	crToR, cbToG, crToG, cbToB := videoYUVMatrixCoeffs(space)
	y := (float32(yByte)/255.0 - yBias) * yScale
	cb := (float32(uByte)/255.0 - cBias) * cScale
	cr := (float32(vByte)/255.0 - cBias) * cScale
	clamp01 := func(v float32) float32 {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	return [3]float32{
		clamp01(y + crToR*cr),
		clamp01(y + cbToG*cb + crToG*cr),
		clamp01(y + cbToB*cb),
	}
}

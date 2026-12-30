package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Multi-spot shadow atlas constants (#3232).
const (
	// MaxShadowedSpotLights is the maximum number of spot lights a [SpotShadowAtlas] shadows simultaneously across its 2x2 tile grid.
	MaxShadowedSpotLights = 4
	// SpotShadowAtlasCols is the horizontal tile count of the 2x2 spot shadow atlas.
	SpotShadowAtlasCols = 2
	// SpotShadowAtlasRows is the vertical tile count of the 2x2 spot shadow atlas.
	SpotShadowAtlasRows = 2

	// SpotShadowAtlasTileSize is the byte size of one tile in [SpotShadowAtlasUniform.Encode] and the WGSL SpotShadowAtlasTile struct: mat4x4<f32> (64) + params vec4<f32> (16) + uv_rect vec4<f32> (16) + settings vec4<f32> (16) = 112 bytes.
	SpotShadowAtlasTileSize = 64 + 3*16
	// SpotShadowAtlasUniformSize is the byte size of [SpotShadowAtlasUniform.Encode] and the WGSL SpotShadowAtlas block: info vec4<u32> (16) + [MaxShadowedSpotLights] * [SpotShadowAtlasTileSize] (448) = 464 bytes.
	SpotShadowAtlasUniformSize = 16 + MaxShadowedSpotLights*SpotShadowAtlasTileSize
)

// spotShadowAtlasStructWGSL declares the uniform block shared by [SpotShadowAtlasWGSL] and [SpotShadowAtlasWGSLForGroup].
const spotShadowAtlasStructWGSL = `struct SpotShadowAtlasTile {
	view_proj: mat4x4<f32>,
	params: vec4<f32>,
	uv_rect: vec4<f32>,
	settings: vec4<f32>,
}

struct SpotShadowAtlas {
	info: vec4<u32>,
	tiles: array<SpotShadowAtlasTile, 4>,
}
`

// spotShadowAtlasSampleFnWGSL holds the per-tile and full-atlas spot shadow sampling helpers shared by [SpotShadowAtlasWGSL] and [SpotShadowAtlasWGSLForGroup].
const spotShadowAtlasSampleFnWGSL = `
fn spot_shadow_atlas_tile_tap(uv_rect: vec4<f32>, local_uv: vec2<f32>, offset: vec2<f32>, pad: f32, ref_depth: f32) -> f32 {
	let clamped = clamp(local_uv + offset, vec2<f32>(pad, pad), vec2<f32>(1.0 - pad, 1.0 - pad));
	let atlas_uv = uv_rect.xy + clamped * uv_rect.zw;
	return textureSampleCompareLevel(spot_shadow_atlas_map, spot_shadow_atlas_sampler, atlas_uv, ref_depth);
}

// spot_shadow_atlas_area_grad returns how the receiver plane through biased_pos with unit normal n changes the tile's depth per unit of tile UV, so wide area-light filters compare each tap against the plane where it rises toward the light instead of the center's depth; where the plane falls away they keep the center's depth, which leaves concave corners unshadowed rather than self-shadowed.
fn spot_shadow_atlas_area_grad(view_proj: mat4x4<f32>, biased_pos: vec3<f32>, n: vec3<f32>, ndc: vec3<f32>, w: f32) -> vec2<f32> {
	if (dot(n, n) < 0.5) {
		return vec2<f32>(0.0, 0.0);
	}
	var a = vec3<f32>(1.0, 0.0, 0.0);
	if (abs(n.x) > 0.9) {
		a = vec3<f32>(0.0, 1.0, 0.0);
	}
	let t1 = normalize(cross(n, a));
	let t2 = cross(n, t1);
	let e = max(0.01 * w, 0.0001);
	let c1 = view_proj * vec4<f32>(biased_pos + t1 * e, 1.0);
	let c2 = view_proj * vec4<f32>(biased_pos + t2 * e, 1.0);
	if (c1.w <= 0.00001 || c2.w <= 0.00001) {
		return vec2<f32>(0.0, 0.0);
	}
	let p1 = c1.xyz / c1.w;
	let p2 = c2.xyz / c2.w;
	let d1 = vec3<f32>((p1.x - ndc.x) * 0.5, (ndc.y - p1.y) * 0.5, p1.z - ndc.z);
	let d2 = vec3<f32>((p2.x - ndc.x) * 0.5, (ndc.y - p2.y) * 0.5, p2.z - ndc.z);
	let det = d1.x * d2.y - d2.x * d1.y;
	if (abs(det) <= 1e-12) {
		return vec2<f32>(0.0, 0.0);
	}
	let g = vec2<f32>((d1.z * d2.y - d2.z * d1.y) / det, (d1.x * d2.z - d2.x * d1.z) / det);
	let g_len = length(g);
	if (g_len > 1000.0) {
		return g * (1000.0 / g_len);
	}
	return g;
}

// spot_shadow_atlas_area is the percentage-closer soft shadow of an area light tile: a 4x4 blocker search at the receiver depth and at 1/2, 2/3 and 4/5 of the receiver's distance from the light estimates how far occluders sit from the receiver, which sizes a 6x6 box filter to the penumbra of a rectangle tile.settings.yz wide at the near plane.
fn spot_shadow_atlas_area(tile: SpotShadowAtlasTile, local_uv: vec2<f32>, ndc_z: f32, ref_depth: f32, grad: vec2<f32>, pad: f32) -> f32 {
	let k = max(1.0 - tile.settings.w, 0.000001);
	let inv_rho_r = max(1.0 - ndc_z * k, 0.000001);
	let s = tile.settings.yz * inv_rho_r;
	let search = min(s, vec2<f32>(0.2, 0.2));
	let z0 = clamp((1.0 - 2.0 * inv_rho_r) / k, 0.0, 1.0);
	let z1 = clamp((1.0 - 1.5 * inv_rho_r) / k, 0.0, 1.0);
	let z2 = clamp((1.0 - 1.25 * inv_rho_r) / k, 0.0, 1.0);
	var lit_r: f32 = 0.0;
	var lit0: f32 = 0.0;
	var lit1: f32 = 0.0;
	var lit2: f32 = 0.0;
	for (var dy: i32 = 0; dy < 4; dy = dy + 1) {
		for (var dx: i32 = 0; dx < 4; dx = dx + 1) {
			let off = (vec2<f32>(f32(dx), f32(dy)) * 0.5 - 0.75) * search;
			lit_r = lit_r + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, off, pad, clamp(ref_depth + min(dot(grad, off), 0.0), 0.0, 1.0));
			lit0 = lit0 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, off, pad, z0);
			lit1 = lit1 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, off, pad, z1);
			lit2 = lit2 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, off, pad, z2);
		}
	}
	let blocked = 1.0 - lit_r / 16.0;
	if (blocked <= 0.0) {
		return 1.0;
	}
	let b0 = max(1.0 - lit0 / 16.0, 0.0);
	let b1 = max(1.0 - lit1 / 16.0 - b0, 0.0);
	let b2 = max(1.0 - lit2 / 16.0 - b0 - b1, 0.0);
	let b3 = max(blocked - b0 - b1 - b2, 0.0);
	let total = b0 + b1 + b2 + b3;
	// Each band's occluders widen the penumbra by (receiver / occluder distance - 1) times the light's size, taken at the band's geometric middle.
	var spread = 0.1;
	if (total > 0.0) {
		spread = (b0 * 1.5 + b1 * 0.707 + b2 * 0.354 + b3 * 0.06) / total;
	}
	let half = clamp(s * (0.5 * spread), vec2<f32>(tile.params.z, tile.params.z), vec2<f32>(0.15, 0.15));
	// Interleaved gradient noise over the receiver's shadow map texel shifts the grid by up to half a step along each axis independently, trading the six-step staircase of a wide penumbra for fine dither.
	let texel = floor(local_uv / max(tile.params.z, 0.000001));
	let jitter = vec2<f32>(fract(52.9829189 * fract(dot(texel, vec2<f32>(0.06711056, 0.00583715)))), fract(52.9829189 * fract(dot(texel + vec2<f32>(47.0, 17.0), vec2<f32>(0.06711056, 0.00583715))))) - 0.5;
	var sum: f32 = 0.0;
	for (var fy: i32 = 0; fy < 6; fy = fy + 1) {
		for (var fx: i32 = 0; fx < 6; fx = fx + 1) {
			let off = ((vec2<f32>(f32(fx), f32(fy)) + 0.5 + jitter) / 3.0 - 1.0) * half;
			sum = sum + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, off, pad, clamp(ref_depth + min(dot(grad, off), 0.0), 0.0, 1.0));
		}
	}
	return sum / 36.0;
}

fn sample_spot_shadow_tile(tile_idx: i32, world_pos: vec3<f32>, world_normal: vec3<f32>) -> f32 {
	if (tile_idx < 0 || tile_idx >= 4 || u32(tile_idx) >= spot_shadow_atlas.info.x) {
		return 1.0;
	}
	var tile: SpotShadowAtlasTile;
	if (tile_idx == 0) {
		tile = spot_shadow_atlas.tiles[0];
	} else if (tile_idx == 1) {
		tile = spot_shadow_atlas.tiles[1];
	} else if (tile_idx == 2) {
		tile = spot_shadow_atlas.tiles[2];
	} else {
		tile = spot_shadow_atlas.tiles[3];
	}
	let strength = clamp(tile.settings.x, 0.0, 1.0);
	if (strength <= 0.0) {
		return 1.0;
	}
	var n = vec3<f32>(0.0, 0.0, 0.0);
	let n_len = length(world_normal);
	if (n_len > 0.000001) {
		n = world_normal / n_len;
	}
	let biased_pos = world_pos + n * tile.params.y;
	let clip = tile.view_proj * vec4<f32>(biased_pos, 1.0);
	if (clip.w <= 0.00001) {
		return 1.0;
	}
	let ndc = clip.xyz / clip.w;
	let local_uv = vec2<f32>(ndc.x * 0.5 + 0.5, 0.5 - ndc.y * 0.5);
	if (local_uv.x < 0.0 || local_uv.x > 1.0 || local_uv.y < 0.0 || local_uv.y > 1.0 || ndc.z < 0.0 || ndc.z > 1.0) {
		return 1.0;
	}
	let ref_depth = clamp(ndc.z - tile.params.x, 0.0, 1.0);
	let inv_res = tile.params.z;
	let pad = 0.51 * inv_res;
	if (tile.settings.y > 0.0 && tile.settings.z > 0.0) {
		let grad = spot_shadow_atlas_area_grad(tile.view_proj, biased_pos, n, ndc, clip.w);
		return mix(1.0, spot_shadow_atlas_area(tile, local_uv, ndc.z, ref_depth, grad, pad), strength);
	}
	let filter_mode = tile.params.w;
	if (filter_mode < 0.5) {
		return mix(1.0, spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(0.0, 0.0), pad, ref_depth), strength);
	}
	if (filter_mode < 1.5) {
		var sum: f32 = 0.0;
		for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
			for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
				sum = sum + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(f32(dx) * inv_res, f32(dy) * inv_res), pad, ref_depth);
			}
		}
		return mix(1.0, sum / 9.0, strength);
	}
	let p_ign = floor(local_uv * 2048.0);
	let rot = 6.2831853 * fract(52.9829189 * fract(dot(p_ign, vec2<f32>(0.06711056, 0.00583715))));
	if (filter_mode < 2.5) {
		let rad = inv_res * 1.5;
		var sum: f32 = 0.0;
		for (var i: i32 = 0; i < 16; i = i + 1) {
			let r = sqrt((f32(i) + 0.5) * 0.0625) * rad;
			let th = f32(i) * 2.39996323 + rot;
			sum = sum + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(cos(th), sin(th)) * r, pad, ref_depth);
		}
		return mix(1.0, sum * 0.0625, strength);
	}
	let k = max(1.0 - tile.settings.w, 0.000001);
	let inv_rho = max(1.0 - ndc.z * k, 0.000001);
	let l_uv = max(tile.settings.y, inv_res * 2.0) * inv_rho;
	let search_r = clamp(l_uv * 1.5, inv_res * 2.0, 0.14);
	let z0 = clamp((1.0 - 1.087 * inv_rho) / k, 0.0, 1.0);
	let z1 = clamp((1.0 - 1.282 * inv_rho) / k, 0.0, 1.0);
	let z2 = clamp((1.0 - 1.724 * inv_rho) / k, 0.0, 1.0);
	let z3 = clamp((1.0 - 2.857 * inv_rho) / k, 0.0, 1.0);
	var lit_r: f32 = 0.0;
	var lit0: f32 = 0.0;
	var lit1: f32 = 0.0;
	var lit2: f32 = 0.0;
	var lit3: f32 = 0.0;
	for (var bi: i32 = 0; bi < 8; bi = bi + 1) {
		let br = sqrt((f32(bi) + 0.5) * 0.125) * search_r;
		let bt = f32(bi) * 2.39996323 + rot;
		let boff = vec2<f32>(cos(bt), sin(bt)) * br;
		lit_r = lit_r + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, boff, pad, ref_depth);
		lit0 = lit0 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, boff, pad, z0);
		lit1 = lit1 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, boff, pad, z1);
		lit2 = lit2 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, boff, pad, z2);
		lit3 = lit3 + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, boff, pad, z3);
	}
	let b_all = max(1.0 - lit_r * 0.125, 0.0);
	if (b_all <= 0.001) {
		return 1.0;
	}
	let b0 = max(1.0 - lit0 * 0.125, 0.0);
	let b1 = max(1.0 - lit1 * 0.125, 0.0);
	let b2 = max(1.0 - lit2 * 0.125, 0.0);
	let b3 = max(1.0 - lit3 * 0.125, 0.0);
	let w0 = max(b_all - b0, 0.0);
	let w1 = max(b0 - b1, 0.0);
	let w2 = max(b1 - b2, 0.0);
	let w3 = max(b2 - b3, 0.0);
	let w4 = b3;
	let spread = (w0 * 0.03 + w1 * 0.17 + w2 * 0.48 + w3 * 1.15 + w4 * 2.2) / max(w0 + w1 + w2 + w3 + w4, 0.0001);
	let pen = clamp(l_uv * spread, inv_res * 0.5, 0.12);
	var sum: f32 = 0.0;
	for (var fi: i32 = 0; fi < 16; fi = fi + 1) {
		let fr = sqrt((f32(fi) + 0.5) * 0.0625) * pen;
		let ft = f32(fi) * 2.39996323 + rot;
		sum = sum + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(cos(ft), sin(ft)) * fr, pad, ref_depth);
	}
	return mix(1.0, sum * 0.0625, strength);
}

fn sample_spot_shadow_atlas(world_pos: vec3<f32>, world_normal: vec3<f32>) -> vec4<f32> {
	let count = spot_shadow_atlas.info.x;
	var vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (count > 0u) {
		vis.x = sample_spot_shadow_tile(0, world_pos, world_normal);
	}
	if (count > 1u) {
		vis.y = sample_spot_shadow_tile(1, world_pos, world_normal);
	}
	if (count > 2u) {
		vis.z = sample_spot_shadow_tile(2, world_pos, world_normal);
	}
	if (count > 3u) {
		vis.w = sample_spot_shadow_tile(3, world_pos, world_normal);
	}
	return vis;
}
`

// SpotShadowAtlasWGSL declares the multi-spot shadow atlas uniform block, 2x2 depth atlas texture and comparison sampler at [LocalShadowGroup] (@group(3)) and the portable helpers sample_spot_shadow_tile(tile_idx, world_pos, world_normal) -> f32 and sample_spot_shadow_atlas(world_pos, world_normal) -> vec4<f32>. It equals SpotShadowAtlasWGSLForGroup(LocalShadowGroup). Every tap clamps inside its tile rect and uses only textureSampleCompareLevel, so it runs on every NSGo backend, WebGL 2 / GLES 3.0 and the software renderer included.
const SpotShadowAtlasWGSL = spotShadowAtlasStructWGSL + `
@group(3) @binding(0) var<uniform> spot_shadow_atlas: SpotShadowAtlas;
@group(3) @binding(1) var spot_shadow_atlas_map: texture_depth_2d;
@group(3) @binding(2) var spot_shadow_atlas_sampler: sampler_comparison;
` + spotShadowAtlasSampleFnWGSL

// SpotShadowAtlasWGSLForGroup returns [SpotShadowAtlasWGSL] with its bindings placed at @group(group) instead of [LocalShadowGroup].
func SpotShadowAtlasWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> spot_shadow_atlas: SpotShadowAtlas;
@group(%[2]d) @binding(1) var spot_shadow_atlas_map: texture_depth_2d;
@group(%[2]d) @binding(2) var spot_shadow_atlas_sampler: sampler_comparison;
%[3]s`, spotShadowAtlasStructWGSL, group, spotShadowAtlasSampleFnWGSL)
}

// LitPBRSpotShadowAtlasWGSL is [LitPBRWGSL] with a multi-spot shadow atlas: the same vertex stage, bind groups [CameraGroup], [LightGroup] and [PBRDrawGroup], and lighting, plus [SpotShadowAtlasWGSL] at [LocalShadowGroup]. The fragment stage samples up to [MaxShadowedSpotLights] active atlas tiles and applies each tile's visibility to the matching spot lights of [LightRig] via shade_pbr_clearcoat_layered_spots, which adds the clearcoat layer of ext_params as [LitPBRWGSL] does. [ShadePointVisibility] with [LightVisibility.SpotTiles] and [EvaluateSpotShadowAtlas] is its CPU reference. Use [NewLitPBRSpotShadowAtlasPipeline] or [LitPBRPipelineOptions].SpotShadowAtlasLayout to create a pipeline from it.
const LitPBRSpotShadowAtlasWGSL = litPBRPreludeWGSL + SpotShadowAtlasWGSL + litPBRSpotShadowAtlasFragmentHeadWGSL + litPBRSRGBEndingWGSL

// litPBRSpotShadowAtlasLinearWGSL is [LitPBRSpotShadowAtlasWGSL] writing the lit linear color without sRGB encoding.
const litPBRSpotShadowAtlasLinearWGSL = litPBRPreludeWGSL + SpotShadowAtlasWGSL + litPBRSpotShadowAtlasFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

const litPBRSpotShadowAtlasFragmentHeadWGSL = litPBRFragmentPreambleWGSL + `	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if ((pbr_draw.visibility.y & 262144u) == 0u) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, shade_n);
	}
	let lit = shade_pbr_clearcoat_layered_spots(
		in.world_pos,
		shade_n,
		shade_n,
		view_dir,
		pbr_draw.base_color.rgb,
		pbr_draw.pbr_params.x,
		pbr_draw.pbr_params.y,
		pbr_draw.ext_params.x,
		pbr_draw.ext_params.y,
		1.0,
		1.0,
		spot_vis,
		pbr_draw.visibility.x,
		1.0,
	) + pbr_draw.emissive.rgb;
`

// NewLitPBRSpotShadowAtlasPipeline compiles [LitPBRSpotShadowAtlasWGSL] and creates a pipeline configured like [NewLitPBRPipeline] with atlasLayout ([SpotShadowAtlas.Layout]) added at [LocalShadowGroup].
func NewLitPBRSpotShadowAtlasPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, atlasLayout *gpu.BindGroupLayout, depthFormat gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if atlasLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: NewLitPBRSpotShadowAtlasPipeline requires a spot shadow atlas bind group layout"}
	}
	return NewLitPBRPipelineWithOptions(cx, dev, camLayout, lightLayout, drawLayout, LitPBRPipelineOptions{SpotShadowAtlasLayout: atlasLayout, DepthFormat: depthFormat})
}

// AtlasSize returns the width and height in texels of a 2x2 [SpotShadowAtlas] built from c.
func (c SpotShadowConfig) AtlasSize() (width, height uint32) {
	n := c.Normalized()
	return n.Resolution * SpotShadowAtlasCols, n.Resolution * SpotShadowAtlasRows
}

// SpotShadowAtlasTileUniform holds one spot light tile's projection, bias, filter parameters, atlas UV sub-rectangle, and strength matching SpotShadowAtlasTile in [SpotShadowAtlasWGSL].
type SpotShadowAtlasTileUniform struct {
	// ViewProj is the spot light's [0, 1]-depth perspective view-projection matrix.
	ViewProj      math3d.Mat4
	DepthBias     float32
	NormalBias    float32
	InvResolution float32
	// FilterMode is 0 for [LocalShadowFilterHard] and 1 for [LocalShadowFilterPCF3x3].
	FilterMode float32
	// UVRect is (u0, v0, uScale, vScale) locating this tile inside the 2x2 depth atlas.
	UVRect math3d.Vec4
	// Strength controls how dark the spot shadow tile is, in [0, 1].
	Strength float32
	// AreaSize is non-zero on a tile that shadows an [AreaLight] (see [NewAreaShadowAtlasTile]): the rectangle's width and height measured in tile UV at the projection's near plane. It switches the tile to percentage-closer soft shadows: a blocker search estimates how far occluders are between the light and the receiver, and the filter widens to the penumbra a rectangle of that size casts, so the shadow softens with the light's size and with distance from its occluder.
	AreaSize math3d.Vec2
	// LightRadiusUV is the spot light radius in tile UV units at the near plane for [LocalShadowFilterPCSS] when AreaSize is zero.
	LightRadiusUV float32
	// NearFar is the projection's near plane divided by its far plane, which area and PCSS tiles' blocker search uses to turn stored depths into distances.
	NearFar float32
}

// Area light soft shadow limits shared by [SpotShadowAtlasWGSL] and [EvaluateSpotShadowTile].
const (
	// areaShadowMaxSearch caps the blocker search half-extent, in tile UV.
	areaShadowMaxSearch = 0.2
	// areaShadowMaxPenumbra caps the filter half-extent, in tile UV.
	areaShadowMaxPenumbra = 0.15
	// areaShadowMaxGradient caps the receiver plane depth gradient, in depth per tile UV, only to keep edge-on receivers finite; taps extrapolate the plane toward the light but never away from it, so a steep gradient can leak light but never casts a false shadow.
	areaShadowMaxGradient = 1000
)

// spotShadowAtlasTileRect returns the UV sub-rectangle (u0, v0, uScale, vScale) of tile in the 2x2 atlas.
func spotShadowAtlasTileRect(tile int) math3d.Vec4 {
	const (
		uvScaleX = float32(1.0) / float32(SpotShadowAtlasCols)
		uvScaleY = float32(1.0) / float32(SpotShadowAtlasRows)
	)
	col := float32(tile % SpotShadowAtlasCols)
	row := float32(tile / SpotShadowAtlasCols)
	return math3d.Vec4{X: col * uvScaleX, Y: row * uvScaleY, Z: uvScaleX, W: uvScaleY}
}

// NewSpotShadowAtlasTile returns tile (0..MaxShadowedSpotLights-1) of a [SpotShadowAtlasUniform] shadowing spot light light under cfg, projected as in [NewSpotShadowUniform]. Use it with [NewAreaShadowAtlasTile] to fill an atlas that shadows spot and area lights together, and upload the result with [SpotShadowAtlas.UpdateUniform].
func NewSpotShadowAtlasTile(light SpotLight, cfg SpotShadowConfig, tile int) (SpotShadowAtlasTileUniform, error) {
	if tile < 0 || tile >= MaxShadowedSpotLights {
		return SpotShadowAtlasTileUniform{}, fmt.Errorf("%w: tile %d is outside [0, %d]", ErrInvalidLocalShadow, tile, MaxShadowedSpotLights-1)
	}
	u, err := NewSpotShadowUniform(light, cfg)
	if err != nil {
		return SpotShadowAtlasTileUniform{}, err
	}
	return SpotShadowAtlasTileUniform{
		ViewProj:      u.ViewProj,
		DepthBias:     u.DepthBias,
		NormalBias:    u.NormalBias,
		InvResolution: u.InvResolution,
		FilterMode:    u.FilterMode,
		UVRect:        spotShadowAtlasTileRect(tile),
		Strength:      u.Strength,
		LightRadiusUV: u.LightRadiusUV,
		NearFar:       u.NearFar,
	}, nil
}

// NewAreaShadowAtlasTile returns tile (0..MaxShadowedSpotLights-1) of a [SpotShadowAtlasUniform] shadowing area light light under cfg: a perspective map from the rectangle's center ([AreaShadowViewProj]) out to light.Range, or cfg.Far when Range is 0, filtered as percentage-closer soft shadows sized by the rectangle (see [SpotShadowAtlasTileUniform].AreaSize), so a larger light or an occluder farther from its receiver casts a wider penumbra. A light [ClusterLight] shades through the tile when its ShadowTile is tile. Errors wrap [ErrInvalidLight] for an invalid light and [ErrInvalidLocalShadow] for an invalid cfg or tile.
func NewAreaShadowAtlasTile(light AreaLight, cfg SpotShadowConfig, tile int) (SpotShadowAtlasTileUniform, error) {
	if tile < 0 || tile >= MaxShadowedSpotLights {
		return SpotShadowAtlasTileUniform{}, fmt.Errorf("%w: tile %d is outside [0, %d]", ErrInvalidLocalShadow, tile, MaxShadowedSpotLights-1)
	}
	if err := light.Validate(); err != nil {
		return SpotShadowAtlasTileUniform{}, err
	}
	if err := cfg.Validate(); err != nil {
		return SpotShadowAtlasTileUniform{}, err
	}
	n := cfg.Normalized()
	far, err := localShadowFar("area", light.Range, n.Near, n.Far)
	if err != nil {
		return SpotShadowAtlasTileUniform{}, err
	}
	// The frustum is width 2 * near * tan(cone) at the near plane, the unit of tile UV there.
	nearWidth := 2 * n.Near * float32(math.Tan(float64(light.areaShadowCone())))
	w, h := light.shadedSize()
	return SpotShadowAtlasTileUniform{
		ViewProj:      AreaShadowViewProj(light, n.Near, far),
		DepthBias:     n.DepthBias,
		NormalBias:    n.NormalBias,
		InvResolution: 1.0 / float32(n.Resolution),
		FilterMode:    localShadowFilterMode(n.Filter),
		UVRect:        spotShadowAtlasTileRect(tile),
		Strength:      1,
		AreaSize:      math3d.Vec2{X: w / nearWidth, Y: h / nearWidth},
		NearFar:       n.Near / far,
	}, nil
}

// SpotShadowAtlasUniform is the packed uniform data matching the WGSL SpotShadowAtlas block declared by [SpotShadowAtlasWGSL].
type SpotShadowAtlasUniform struct {
	// TileCount is the number of active tiles in Tiles, in [0, MaxShadowedSpotLights].
	TileCount uint32
	Tiles     [MaxShadowedSpotLights]SpotShadowAtlasTileUniform
}

// NewSpotShadowAtlasUniform computes the atlas uniform data for up to [MaxShadowedSpotLights] spot lights under cfg. Each light is validated and projected as in [NewSpotShadowUniform], and assigned a tile of the 2x2 grid in order. An empty slice returns a valid uniform with TileCount 0; more than [MaxShadowedSpotLights] lights returns an error wrapping [ErrInvalidLocalShadow].
func NewSpotShadowAtlasUniform(lights []SpotLight, cfg SpotShadowConfig) (SpotShadowAtlasUniform, error) {
	if err := cfg.Validate(); err != nil {
		return SpotShadowAtlasUniform{}, err
	}
	if len(lights) > MaxShadowedSpotLights {
		return SpotShadowAtlasUniform{}, fmt.Errorf("%w: %d spot lights exceed MaxShadowedSpotLights (%d)", ErrInvalidLocalShadow, len(lights), MaxShadowedSpotLights)
	}
	out := SpotShadowAtlasUniform{TileCount: uint32(len(lights))}
	for i, light := range lights {
		t, err := NewSpotShadowAtlasTile(light, cfg, i)
		if err != nil {
			return SpotShadowAtlasUniform{}, fmt.Errorf("spot[%d]: %w", i, err)
		}
		out.Tiles[i] = t
	}
	return out, nil
}

// Encode writes u into dst in the little-endian layout declared by [SpotShadowAtlasWGSL] and returns dst[:SpotShadowAtlasUniformSize]. It allocates nothing and panics if len(dst) < SpotShadowAtlasUniformSize.
func (u *SpotShadowAtlasUniform) Encode(dst []byte) []byte {
	if len(dst) < SpotShadowAtlasUniformSize {
		panic("render3d: SpotShadowAtlasUniform.Encode: dst shorter than SpotShadowAtlasUniformSize")
	}
	dst = dst[:SpotShadowAtlasUniformSize]
	tileCount := min(u.TileCount, MaxShadowedSpotLights)
	binary.LittleEndian.PutUint32(dst[0:], tileCount)
	binary.LittleEndian.PutUint32(dst[4:], 0)
	binary.LittleEndian.PutUint32(dst[8:], 0)
	binary.LittleEndian.PutUint32(dst[12:], 0)
	off := 16
	for i := range MaxShadowedSpotLights {
		t := &u.Tiles[i]
		for _, f := range t.ViewProj {
			binary.LittleEndian.PutUint32(dst[off:], math.Float32bits(f))
			off += 4
		}
		putVec4(dst[off:], math3d.Vec4{X: t.DepthBias, Y: t.NormalBias, Z: t.InvResolution, W: t.FilterMode})
		off += 16
		putVec4(dst[off:], t.UVRect)
		off += 16
		settings := math3d.Vec4{X: localShadowStrength(t.Strength)}
		if t.AreaSize.X > 0 && t.AreaSize.Y > 0 {
			settings.Y, settings.Z, settings.W = t.AreaSize.X, t.AreaSize.Y, t.NearFar
		} else if t.FilterMode >= 2.5 {
			settings.Y, settings.W = max(finiteOrZero(t.LightRadiusUV), 0), clamp01f(finiteOrZero(t.NearFar))
		}
		putVec4(dst[off:], settings)
		off += 16
	}
	return dst
}

// SpotShadowAtlas manages up to [MaxShadowedSpotLights] perspective spot light shadows packed into one 2x2 Depth32Float atlas texture, its depth caster pipeline, and its sampling bind group.
//
// Create it once when the GPU device is ready (Retained: true survives device loss), call [SpotShadowAtlas.Update] with the active shadowed spot lights, record casters for each tile between [SpotShadowAtlas.BeginTilePass] and pass.End(), and bind [SpotShadowAtlas.BindGroup] at [LocalShadowGroup] when drawing with [NewLitPBRSpotShadowAtlasPipeline]. Its resources belong to the [*core.Scope] passed to [NewSpotShadowAtlas].
type SpotShadowAtlas struct {
	cfg              SpotShadowConfig
	atlasW           uint32
	atlasH           uint32
	res              localShadowResources
	uniforms         SpotShadowAtlasUniform
	updated          bool
	passDev          *gpu.Device
	activeTile       uint32
	tileSlot         [MaxShadowedSpotLights]uint32
	tilePassLabels   [MaxShadowedSpotLights]string
	tileMarkerLabels [MaxShadowedSpotLights]string
	uniformDev       *gpu.Device
	uniformValid     bool
	uniformUploaded  [SpotShadowAtlasUniformSize]byte
	uniformBytes     [SpotShadowAtlasUniformSize]byte
	casterScratch    [localShadowCasterDataSize]byte
}

// NewSpotShadowAtlas creates a 2x2 Depth32Float spot shadow atlas and its GPU resources scoped to cx. cfg.Resolution is the width and height of one tile in texels; the atlas texture has size (2 * Resolution) x (2 * Resolution). Invalid configuration, atlas dimensions above MaxTextureDimension2D, or a caster buffer above MaxBufferSize returns an error wrapping [ErrInvalidLocalShadow]; device errors are returned as [gpu.Error].
func NewSpotShadowAtlas(cx *core.Scope, dev *gpu.Device, cfg SpotShadowConfig) (*SpotShadowAtlas, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	n := cfg.Normalized()
	if uint64(n.Resolution)*SpotShadowAtlasCols > math.MaxUint32 {
		return nil, fmt.Errorf("%w: spot atlas Resolution %d overflows atlas dimensions", ErrInvalidLocalShadow, n.Resolution)
	}
	atlasW, atlasH := n.AtlasSize()
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (atlasW > maxDim || atlasH > maxDim) {
		return nil, fmt.Errorf("%w: spot shadow atlas %dx%d exceeds MaxTextureDimension2D %d", ErrInvalidLocalShadow, atlasW, atlasH, maxDim)
	}
	if n.Label == "" {
		n.Label = "render3d.spot_shadow_atlas"
	}
	res, err := newLocalShadowResources(cx, dev, n.Label, atlasW, atlasH, SpotShadowAtlasUniformSize, uint64(n.MaxCasters)*MaxShadowedSpotLights, n.Filter, n.CullMode, n.Retained)
	if err != nil {
		return nil, err
	}
	a := &SpotShadowAtlas{cfg: n, atlasW: atlasW, atlasH: atlasH, res: res}
	for t := range MaxShadowedSpotLights {
		a.tilePassLabels[t] = fmt.Sprintf("%s.tile%d", n.Label, t)
		a.tileMarkerLabels[t] = fmt.Sprintf("render3d.shadow.spot.tile%d", t)
	}
	return a, nil
}

// Update computes the tile projections for up to [MaxShadowedSpotLights] spot lights (see [NewSpotShadowAtlasUniform]) and writes the uniform buffer on dev without heap allocations.
func (a *SpotShadowAtlas) Update(dev *gpu.Device, lights []SpotLight) error {
	if a == nil || !a.Valid() {
		return fmt.Errorf("%w: spot shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	u, err := NewSpotShadowAtlasUniform(lights, a.cfg)
	if err != nil {
		return err
	}
	a.uniforms = u
	a.updated = true
	a.res.cutout.resetClipSlots()
	encoded := a.uniforms.Encode(a.uniformBytes[:])
	if !a.uniformValid || a.uniformDev != dev || a.uniformBytes != a.uniformUploaded {
		dev.WriteBuffer(a.res.uniformBuf, 0, encoded)
		a.uniformUploaded = a.uniformBytes
		a.uniformDev = dev
		a.uniformValid = true
	}
	return nil
}

// UpdateUniform uploads a prebuilt or customized [SpotShadowAtlasUniform] (for example after overriding per-tile DepthBias or NormalBias) to a's uniform buffer on dev without heap allocations.
func (a *SpotShadowAtlas) UpdateUniform(dev *gpu.Device, u SpotShadowAtlasUniform) error {
	if a == nil || !a.Valid() {
		return fmt.Errorf("%w: spot shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if u.TileCount > MaxShadowedSpotLights {
		return fmt.Errorf("%w: TileCount %d exceeds MaxShadowedSpotLights (%d)", ErrInvalidLocalShadow, u.TileCount, MaxShadowedSpotLights)
	}
	a.uniforms = u
	a.updated = true
	a.res.cutout.resetClipSlots()
	encoded := a.uniforms.Encode(a.uniformBytes[:])
	if !a.uniformValid || a.uniformDev != dev || a.uniformBytes != a.uniformUploaded {
		dev.WriteBuffer(a.res.uniformBuf, 0, encoded)
		a.uniformUploaded = a.uniformBytes
		a.uniformDev = dev
		a.uniformValid = true
	}
	return nil
}

// Uniforms returns the last atlas uniform data written via [SpotShadowAtlas.Update] or [SpotShadowAtlas.UpdateUniform].
func (a *SpotShadowAtlas) Uniforms() SpotShadowAtlasUniform {
	if a == nil {
		return SpotShadowAtlasUniform{}
	}
	return a.uniforms
}

// TileCount returns the number of active tiles from the last update, in [0, MaxShadowedSpotLights].
func (a *SpotShadowAtlas) TileCount() uint32 {
	if a == nil {
		return 0
	}
	return a.uniforms.TileCount
}

// TileViewProj returns the view-projection matrix of tile (0..MaxShadowedSpotLights-1) from the last update, or identity when a is nil or tile is out of range.
func (a *SpotShadowAtlas) TileViewProj(tile uint32) math3d.Mat4 {
	if a == nil || tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights {
		return math3d.Mat4Identity()
	}
	return a.uniforms.Tiles[tile].ViewProj
}

// TileViewport returns the pixel rectangle (x, y, width, height) inside the 2x2 depth atlas assigned to tile (0..MaxShadowedSpotLights-1).
func (a *SpotShadowAtlas) TileViewport(tile uint32) (x, y, width, height uint32) {
	if a == nil || tile >= MaxShadowedSpotLights {
		return 0, 0, 0, 0
	}
	col := tile % SpotShadowAtlasCols
	row := tile / SpotShadowAtlasCols
	r := a.cfg.Resolution
	return col * r, row * r, r, r
}

// Config returns the normalized [SpotShadowConfig].
func (a *SpotShadowAtlas) Config() SpotShadowConfig {
	if a == nil {
		return SpotShadowConfig{}
	}
	return a.cfg
}

// MaxCasters returns the number of [SpotShadowAtlas.DrawCaster] calls one tile pass accepts.
func (a *SpotShadowAtlas) MaxCasters() uint32 {
	if a == nil {
		return 0
	}
	return a.cfg.MaxCasters
}

// AtlasWidth returns the full width of the 2x2 depth atlas (2 * Resolution).
func (a *SpotShadowAtlas) AtlasWidth() uint32 {
	if a == nil {
		return 0
	}
	return a.atlasW
}

// AtlasHeight returns the full height of the 2x2 depth atlas (2 * Resolution).
func (a *SpotShadowAtlas) AtlasHeight() uint32 {
	if a == nil {
		return 0
	}
	return a.atlasH
}

// RenderTarget returns the underlying depth-only 2x2 atlas [gpu.RenderTarget].
func (a *SpotShadowAtlas) RenderTarget() *gpu.RenderTarget {
	if a == nil {
		return nil
	}
	return a.res.rt
}

// DepthTexture returns the underlying Depth32Float 2x2 atlas [gpu.Texture].
func (a *SpotShadowAtlas) DepthTexture() *gpu.Texture {
	if a == nil || a.res.rt == nil {
		return nil
	}
	return a.res.rt.Depth
}

// Sampler returns the comparison [gpu.Sampler] bound in [SpotShadowAtlas.BindGroup].
func (a *SpotShadowAtlas) Sampler() *gpu.Sampler {
	if a == nil {
		return nil
	}
	return a.res.sampler
}

// Layout returns the bind group layout for sampling this spot shadow atlas (binding 0: SpotShadowAtlas uniform, binding 1: texture_depth_2d, binding 2: sampler_comparison).
func (a *SpotShadowAtlas) Layout() *gpu.BindGroupLayout {
	if a == nil {
		return nil
	}
	return a.res.layout
}

// BindGroup returns the bind group to set at [LocalShadowGroup], or at the group passed to [SpotShadowAtlasWGSLForGroup], during the lit render pass.
func (a *SpotShadowAtlas) BindGroup() *gpu.BindGroup {
	if a == nil {
		return nil
	}
	return a.res.bindGroup
}

// ByteSize returns the GPU memory held by the 2x2 depth atlas and uniform buffers.
func (a *SpotShadowAtlas) ByteSize() uint64 {
	if a == nil || a.res.uniformBuf == nil || a.res.casterBuf == nil {
		return 0
	}
	depthBytes := uint64(a.atlasW) * uint64(a.atlasH) * 4
	return depthBytes + a.res.uniformBuf.Size() + a.res.casterBuf.Size()
}

// Valid reports whether all underlying GPU resources are open and live.
func (a *SpotShadowAtlas) Valid() bool {
	return a != nil && a.res.valid()
}

// BeginTilePass begins a depth-only render pass on target (a [*gpu.Encoder] or [*gpu.Frame]) for tile (0..MaxShadowedSpotLights-1) of the 2x2 depth atlas, resets that tile's caster slots, binds the depth pipeline, and locks viewport and scissor to the tile so geometry cannot bleed into neighboring tiles.
//
// Tile 0 clears the whole atlas to 1.0 ([gpu.LoadClear]) and tiles 1..3 preserve prior tiles ([gpu.LoadLoad]). Each tile has its own [SpotShadowAtlas.MaxCasters] slots; record each tile at most once per submission. It returns nil when a, dev or target is nil, a is invalid, or tile is out of range.
func (a *SpotShadowAtlas) BeginTilePass(dev *gpu.Device, target ShadowPassTarget, tile uint32) *gpu.RenderPass {
	if a == nil || dev == nil || target == nil || !a.Valid() || tile >= MaxShadowedSpotLights {
		return nil
	}
	loadOp := gpu.LoadLoad
	if tile == 0 {
		loadOp = gpu.LoadClear
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: a.tilePassLabels[tile],
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      a.res.rt.Depth,
			DepthLoadOp:  loadOp,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	if pass == nil {
		return nil
	}
	insertPassDebugMarker(pass, a.tileMarkerLabels[tile])
	a.passDev = dev
	a.activeTile = tile
	a.tileSlot[tile] = 0
	vx, vy, vw, vh := a.TileViewport(tile)
	pass.SetViewport(float32(vx), float32(vy), float32(vw), float32(vh), 0, 1)
	pass.SetScissor(int32(vx), int32(vy), int32(vw), int32(vh))
	pass.SetPipeline(a.res.depthPipe)
	a.res.curPipe = a.res.depthPipe
	return pass
}

// DrawCaster records a shadow caster draw for mesh transformed by model into the tile pass most recently started by [SpotShadowAtlas.BeginTilePass]. It returns false and draws nothing when an argument is invalid, [SpotShadowAtlas.Update] has not been called yet, the active tile is not active, or [SpotShadowAtlas.MaxCasters] casters were already drawn into this tile.
func (a *SpotShadowAtlas) DrawCaster(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4) bool {
	return a.DrawCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawCasterWithMode records one shadow caster draw into the active tile honoring mode: [ShadowOff] is skipped, [ShadowDoubleSided] disables face culling, and [ShadowOn] / [ShadowOnly] use the configured cull mode. A model mirrored by a negative scale is drawn with clockwise front faces.
func (a *SpotShadowAtlas) DrawCasterWithMode(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode) bool {
	return a.DrawCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawCasterWithWinding is [SpotShadowAtlas.DrawCasterWithMode] with the caster's winding given by mirrored (clockwise front faces when true) instead of read from model's determinant, for a caster whose vertices already carry a mirror model does not show, such as a mesh skinned on the CPU with a mirroring joint.
func (a *SpotShadowAtlas) DrawCasterWithWinding(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || !a.updated || !a.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	if tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights {
		return false
	}
	if a.tileSlot[tile] >= a.cfg.MaxCasters {
		return false
	}
	if !a.res.setCasterPipeline(a.passDev, pass, mode, mirrored) {
		return false
	}
	slot := tile*a.cfg.MaxCasters + a.tileSlot[tile]
	a.res.drawCaster(a.passDev, pass, a.casterScratch[:], slot, a.uniforms.Tiles[tile].ViewProj, model, mesh)
	a.tileSlot[tile]++
	return true
}

// DrawColoredCaster records a shadow caster draw for a [GPUColoredMesh] into the active tile pass.
func (a *SpotShadowAtlas) DrawColoredCaster(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4) bool {
	return a.DrawColoredCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawColoredCasterWithMode records one shadow caster draw for a [GPUColoredMesh] into the active tile honoring mode.
func (a *SpotShadowAtlas) DrawColoredCasterWithMode(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode) bool {
	return a.DrawColoredCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawColoredCasterWithWinding is [SpotShadowAtlas.DrawCasterWithWinding] for a [GPUColoredMesh], reading positions directly from its 48-byte stride vertex buffer without requiring a separate uncolored [GPUMesh].
func (a *SpotShadowAtlas) DrawColoredCasterWithWinding(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || !a.updated || !a.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	if tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights {
		return false
	}
	if a.tileSlot[tile] >= a.cfg.MaxCasters {
		return false
	}
	if !a.res.setColoredCasterPipeline(a.passDev, pass, mode, mirrored) {
		return false
	}
	slot := tile*a.cfg.MaxCasters + a.tileSlot[tile]
	a.res.drawColoredCaster(a.passDev, pass, a.casterScratch[:], slot, a.uniforms.Tiles[tile].ViewProj, model, mesh)
	a.tileSlot[tile]++
	return true
}

// DrawCutoutCaster is [SpotShadowAtlas.DrawCasterWithWinding] for an alpha-masked or alpha-hashed caster: the fragments cut's alpha leaves out write no depth, so light passes through the caster's holes as the main pass shows them (#3800). It draws with a depth pipeline that samples cut.Texture, which the atlas creates on its first cutout caster; [SpotShadowAtlas.DrawCaster] keeps the vertex-only pipeline for opaque casters. It returns false and draws nothing for the same reasons as DrawCasterWithWinding, or when the cutout pipeline or cut's texture cannot be bound.
func (a *SpotShadowAtlas) DrawCutoutCaster(pass *gpu.RenderPass, mesh ShadowCutoutMesh, model math3d.Mat4, mode ShadowMode, mirrored bool, cut ShadowCutout) bool {
	if a == nil || pass == nil || a.passDev == nil || !a.updated || !a.Valid() || mesh == nil || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	if tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights {
		return false
	}
	if a.tileSlot[tile] >= a.cfg.MaxCasters {
		return false
	}
	slot := tile*a.cfg.MaxCasters + a.tileSlot[tile]
	if !a.res.drawCutoutCaster(a.passDev, pass, slot, a.uniforms.Tiles[tile].ViewProj, model, mesh, cut, mode, mirrored) {
		return false
	}
	a.tileSlot[tile]++
	return true
}

// DrawCustomCaster records c.Mesh through c.Material's shadow entry ([CustomMaterial.ShadowEntry]) into the tile pass most recently started by [SpotShadowAtlas.BeginTilePass], so a material whose vertex stage displaces vertices casts the shadow of the displaced shape (#4247). It binds the tile's spot light at group 0 as [CustomShaderDesc].ShadowEntry describes, with the caster's frame block when the material reads one, the material's (or the caster's instance's) parameters at group 1 and its inputs at [VertexInputSlot]; the caller binds groups 2 and 3 when the material was created with DrawLayout or ExtraLayout, as for the main pass. mode and mirrored select face culling as for [SpotShadowAtlas.DrawCasterWithWinding], and the call takes one of the tile's [SpotShadowAtlas.MaxCasters] slots. It returns false and draws nothing when an argument is invalid (see [CustomCaster]), the atlas has not been updated, the active tile is not active, the slots are exhausted, or the pipeline cannot be created.
func (a *SpotShadowAtlas) DrawCustomCaster(pass *gpu.RenderPass, c CustomCaster, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || !a.updated || !a.Valid() || !customCasterArgsValid(c, mode) {
		return false
	}
	tile := a.activeTile
	if tile >= a.uniforms.TileCount || tile >= MaxShadowedSpotLights || a.tileSlot[tile] >= a.cfg.MaxCasters {
		return false
	}
	slot := tile*a.cfg.MaxCasters + a.tileSlot[tile]
	vp := a.uniforms.Tiles[tile].ViewProj
	if !a.res.drawCustomCaster(a.passDev, pass, slot, lightCamera(vp, perspectiveLightEye(vp)), c, mode, mirrored) {
		return false
	}
	a.tileSlot[tile]++
	return true
}

// Close releases all GPU resources owned by a. It is safe to call on a nil receiver or more than once.
func (a *SpotShadowAtlas) Close() error {
	if a == nil {
		return nil
	}
	a.passDev = nil
	return a.res.close()
}

// EvaluateSpotShadowTile is the CPU reference of sample_spot_shadow_tile in [SpotShadowAtlasWGSL]: the visibility in [0, 1] of tile at worldPos against a row-major (2*tileRes) x (2*tileRes) Depth32Float atlas buffer, such as [DecodeDepth32Float] of the [SpotShadowAtlas.DepthTexture] readback.
func EvaluateSpotShadowTile(u SpotShadowAtlasUniform, atlasDepth []float32, tileRes uint32, tile int32, worldPos, worldNormal math3d.Vec3) float32 {
	atlasW := int(tileRes * SpotShadowAtlasCols)
	atlasH := int(tileRes * SpotShadowAtlasRows)
	if tileRes == 0 || len(atlasDepth) < atlasW*atlasH {
		return 1
	}
	if tile < 0 || tile >= MaxShadowedSpotLights || uint32(tile) >= u.TileCount {
		return 1
	}
	t := u.Tiles[tile]
	strength := localShadowStrength(t.Strength)
	if strength <= 0 {
		return 1
	}
	n := math3d.Vec3{}
	if worldNormal.LenSq() > 1e-12 {
		n = worldNormal.Norm()
	}
	biased := worldPos.Add(n.Scale(t.NormalBias))
	clip := t.ViewProj.MulVec4(biased.Vec4(1))
	if clip.W <= 1e-5 {
		return 1
	}
	invW := 1 / clip.W
	ndcX, ndcY, ndcZ := clip.X*invW, clip.Y*invW, clip.Z*invW
	localU := ndcX*0.5 + 0.5
	localV := 0.5 - ndcY*0.5
	if localU < 0 || localU > 1 || localV < 0 || localV > 1 || ndcZ < 0 || ndcZ > 1 {
		return 1
	}
	refDepth := localShadowClamp(ndcZ-t.DepthBias, 0, 1)
	invRes := t.InvResolution
	if invRes <= 0 {
		invRes = 1 / float32(tileRes)
	}
	pad := 0.51 * invRes
	tap := func(du, dv float32, linear bool) float32 {
		cu := localShadowClamp(localU+du, pad, 1-pad)
		cv := localShadowClamp(localV+dv, pad, 1-pad)
		au := t.UVRect.X + cu*t.UVRect.Z
		av := t.UVRect.Y + cv*t.UVRect.W
		return localShadowCompareDepth2D(atlasDepth, atlasW, atlasH, au, av, refDepth, linear)
	}
	if t.AreaSize.X > 0 && t.AreaSize.Y > 0 {
		linear := t.FilterMode >= 0.5
		grad := areaShadowGrad(t.ViewProj, biased, n, math3d.Vec3{X: ndcX, Y: ndcY, Z: ndcZ}, clip.W)
		at := func(du, dv, ref float32) float32 {
			cu := localShadowClamp(localU+du, pad, 1-pad)
			cv := localShadowClamp(localV+dv, pad, 1-pad)
			return localShadowCompareDepth2D(atlasDepth, atlasW, atlasH, t.UVRect.X+cu*t.UVRect.Z, t.UVRect.Y+cv*t.UVRect.W, ref, linear)
		}
		return 1 + (areaShadowPCSS(t, localU, localV, ndcZ, refDepth, grad, invRes, at)-1)*strength
	}
	if t.FilterMode < 0.5 {
		return 1 + (tap(0, 0, false)-1)*strength
	}
	if t.FilterMode < 1.5 {
		var sum float32
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				sum += tap(float32(dx)*invRes, float32(dy)*invRes, true)
			}
		}
		return 1 + (sum/9.0-1)*strength
	}
	rot := float32(2*math.Pi) * shadowIGN(float32(math.Floor(float64(localU*2048))), float32(math.Floor(float64(localV*2048))))
	if t.FilterMode < 2.5 {
		rad := invRes * 1.5
		var sum float32
		for i := range 16 {
			r := float32(math.Sqrt((float64(i)+0.5)*0.0625)) * rad
			th := float64(i)*2.39996323 + float64(rot)
			sum += tap(float32(math.Cos(th))*r, float32(math.Sin(th))*r, true)
		}
		return 1 + (sum*0.0625-1)*strength
	}
	tapAt := func(du, dv, ref float32) float32 {
		cu := localShadowClamp(localU+du, pad, 1-pad)
		cv := localShadowClamp(localV+dv, pad, 1-pad)
		return localShadowCompareDepth2D(atlasDepth, atlasW, atlasH, t.UVRect.X+cu*t.UVRect.Z, t.UVRect.Y+cv*t.UVRect.W, ref, true)
	}
	k := max(1-clamp01f(finiteOrZero(t.NearFar)), float32(1e-6))
	invRho := max(1-ndcZ*k, float32(1e-6))
	lUV := max(t.LightRadiusUV, invRes*2) * invRho
	searchR := localShadowClamp(lUV*1.5, invRes*2, 0.14)
	z0 := localShadowClamp((1-1.087*invRho)/k, 0, 1)
	z1 := localShadowClamp((1-1.282*invRho)/k, 0, 1)
	z2 := localShadowClamp((1-1.724*invRho)/k, 0, 1)
	z3 := localShadowClamp((1-2.857*invRho)/k, 0, 1)
	var litR, lit0, lit1, lit2, lit3 float32
	for bi := range 8 {
		br := float32(math.Sqrt((float64(bi)+0.5)*0.125)) * searchR
		bt := float64(bi)*2.39996323 + float64(rot)
		du, dv := float32(math.Cos(bt))*br, float32(math.Sin(bt))*br
		litR += tapAt(du, dv, refDepth)
		lit0 += tapAt(du, dv, z0)
		lit1 += tapAt(du, dv, z1)
		lit2 += tapAt(du, dv, z2)
		lit3 += tapAt(du, dv, z3)
	}
	bAll := max(1-litR*0.125, 0)
	if bAll <= 0.001 {
		return 1
	}
	b0, b1, b2, b3 := max(1-lit0*0.125, 0), max(1-lit1*0.125, 0), max(1-lit2*0.125, 0), max(1-lit3*0.125, 0)
	w0, w1, w2, w3, w4 := max(bAll-b0, 0), max(b0-b1, 0), max(b1-b2, 0), max(b2-b3, 0), b3
	spread := (w0*0.03 + w1*0.17 + w2*0.48 + w3*1.15 + w4*2.2) / max(w0+w1+w2+w3+w4, 0.0001)
	pen := localShadowClamp(lUV*spread, invRes*0.5, 0.12)
	var sum float32
	for fi := range 16 {
		fr := float32(math.Sqrt((float64(fi)+0.5)*0.0625)) * pen
		ft := float64(fi)*2.39996323 + float64(rot)
		sum += tapAt(float32(math.Cos(ft))*fr, float32(math.Sin(ft))*fr, refDepth)
	}
	return 1 + (sum*0.0625-1)*strength
}

// EvaluateSpotShadowAtlas is the CPU reference of sample_spot_shadow_atlas in [SpotShadowAtlasWGSL], returning the visibility in [0, 1] of each tile 0..MaxShadowedSpotLights-1 (1 for inactive tiles). Pass the returned slice as [LightVisibility.SpotTiles] to [ShadePointVisibility] or [ShadePointLayered].
func EvaluateSpotShadowAtlas(u SpotShadowAtlasUniform, atlasDepth []float32, tileRes uint32, worldPos, worldNormal math3d.Vec3) [MaxShadowedSpotLights]float32 {
	out := [MaxShadowedSpotLights]float32{1, 1, 1, 1}
	count := min(u.TileCount, MaxShadowedSpotLights)
	for tile := range count {
		out[tile] = EvaluateSpotShadowTile(u, atlasDepth, tileRes, int32(tile), worldPos, worldNormal)
	}
	return out
}

// areaShadowJitter is the interleaved gradient noise spot_shadow_atlas_area shifts its filter grid by, in [-0.5, 0.5), for the receiver's shadow map texel (u, v).
func areaShadowJitter(u, v float32) float32 {
	fract := func(x float32) float32 { return x - float32(math.Floor(float64(x))) }
	return fract(52.9829189*fract(u*0.06711056+v*0.00583715)) - 0.5
}

// areaShadowGrad is spot_shadow_atlas_area_grad in [SpotShadowAtlasWGSL]: the depth change per unit of tile UV across the receiver plane through biasedPos with unit normal n, whose projection is ndc at clip w.
func areaShadowGrad(viewProj math3d.Mat4, biasedPos, n, ndc math3d.Vec3, w float32) math3d.Vec2 {
	if n.LenSq() < 0.5 {
		return math3d.Vec2{}
	}
	a := math3d.Vec3{X: 1}
	if localShadowAbs(n.X) > 0.9 {
		a = math3d.Vec3{Y: 1}
	}
	t1 := n.Cross(a).Norm()
	t2 := n.Cross(t1)
	e := max(0.01*w, 0.0001)
	c1 := viewProj.MulVec4(biasedPos.Add(t1.Scale(e)).Vec4(1))
	c2 := viewProj.MulVec4(biasedPos.Add(t2.Scale(e)).Vec4(1))
	if c1.W <= 1e-5 || c2.W <= 1e-5 {
		return math3d.Vec2{}
	}
	d := func(c math3d.Vec4) math3d.Vec3 {
		return math3d.Vec3{X: (c.X/c.W - ndc.X) * 0.5, Y: (ndc.Y - c.Y/c.W) * 0.5, Z: c.Z/c.W - ndc.Z}
	}
	d1, d2 := d(c1), d(c2)
	det := d1.X*d2.Y - d2.X*d1.Y
	if localShadowAbs(det) <= 1e-12 {
		return math3d.Vec2{}
	}
	g := math3d.Vec2{X: (d1.Z*d2.Y - d2.Z*d1.Y) / det, Y: (d1.X*d2.Z - d2.X*d1.Z) / det}
	if l := float32(math.Sqrt(float64(g.X*g.X + g.Y*g.Y))); l > areaShadowMaxGradient {
		g = math3d.Vec2{X: g.X * areaShadowMaxGradient / l, Y: g.Y * areaShadowMaxGradient / l}
	}
	return g
}

// areaShadowPCSS is spot_shadow_atlas_area in [SpotShadowAtlasWGSL]: the unweighted visibility of area tile t for a receiver at tile UV (localU, localV) and depth ndcZ, comparing against refDepth plus grad across each tap; tap(du, dv, ref) compares ref with the tile's depth at the receiver's UV offset by (du, dv).
func areaShadowPCSS(t SpotShadowAtlasTileUniform, localU, localV, ndcZ, refDepth float32, grad math3d.Vec2, invRes float32, tap func(du, dv, ref float32) float32) float32 {
	texelU := float32(math.Floor(float64(localU / max(t.InvResolution, 1e-6))))
	texelV := float32(math.Floor(float64(localV / max(t.InvResolution, 1e-6))))
	k := max(1-t.NearFar, 1e-6)
	invRhoR := max(1-ndcZ*k, 1e-6)
	su, sv := t.AreaSize.X*invRhoR, t.AreaSize.Y*invRhoR
	searchU, searchV := min(su, areaShadowMaxSearch), min(sv, areaShadowMaxSearch)
	level := func(f float32) float32 { return localShadowClamp((1-f*invRhoR)/k, 0, 1) }
	z0, z1, z2 := level(2), level(1.5), level(1.25)
	var litR, lit0, lit1, lit2 float32
	for dy := range 4 {
		for dx := range 4 {
			du, dv := (float32(dx)*0.5-0.75)*searchU, (float32(dy)*0.5-0.75)*searchV
			litR += tap(du, dv, localShadowClamp(refDepth+min(grad.X*du+grad.Y*dv, 0), 0, 1))
			lit0 += tap(du, dv, z0)
			lit1 += tap(du, dv, z1)
			lit2 += tap(du, dv, z2)
		}
	}
	blocked := 1 - litR/16
	if blocked <= 0 {
		return 1
	}
	b0 := max(1-lit0/16, 0)
	b1 := max(1-lit1/16-b0, 0)
	b2 := max(1-lit2/16-b0-b1, 0)
	b3 := max(blocked-b0-b1-b2, 0)
	spread := float32(0.1)
	if total := b0 + b1 + b2 + b3; total > 0 {
		spread = (b0*1.5 + b1*0.707 + b2*0.354 + b3*0.06) / total
	}
	halfU := localShadowClamp(su*0.5*spread, invRes, areaShadowMaxPenumbra)
	halfV := localShadowClamp(sv*0.5*spread, invRes, areaShadowMaxPenumbra)
	jitterU, jitterV := areaShadowJitter(texelU, texelV), areaShadowJitter(texelU+47, texelV+17)
	var sum float32
	for fy := range 6 {
		for fx := range 6 {
			du, dv := ((float32(fx)+0.5+jitterU)/3-1)*halfU, ((float32(fy)+0.5+jitterV)/3-1)*halfV
			sum += tap(du, dv, localShadowClamp(refDepth+min(grad.X*du+grad.Y*dv, 0), 0, 1))
		}
	}
	return sum / 36
}

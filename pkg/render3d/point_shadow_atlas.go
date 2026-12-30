package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Multi-point shadow atlas constants (#4270).
const (
	// MaxShadowedPointLights is the maximum number of omnidirectional point lights a [PointShadowAtlas] shadows simultaneously in one 2D depth atlas texture.
	MaxShadowedPointLights = 4

	// PointShadowAtlasTileSize is the byte size of one tile in [PointShadowAtlasUniform.Encode] and the WGSL PointShadowAtlasTile struct: position_far (16) + params (16) + near_pad (16) + uv_rect (16) = 64 bytes.
	PointShadowAtlasTileSize = 4 * 16
	// PointShadowAtlasUniformSize is the byte size of [PointShadowAtlasUniform.Encode] and the WGSL PointShadowAtlas block: info vec4<u32> (16) + [MaxShadowedPointLights] * [PointShadowAtlasTileSize] (256) = 272 bytes.
	PointShadowAtlasUniformSize = 16 + MaxShadowedPointLights*PointShadowAtlasTileSize
)

// pointShadowAtlasGrid returns the (cols, rows) grid of 3x2 cube-face blocks for maxLights in [1, MaxShadowedPointLights]: 1 light uses a 1x1 block (3x2 faces, identical in size to [PointShadowMap]), 2 lights use 2x1 (6x2 faces), and 3-4 lights use 2x2 (6x4 faces).
func pointShadowAtlasGrid(maxLights uint32) (gridCols, gridRows uint32) {
	switch maxLights {
	case 1:
		return 1, 1
	case 2:
		return 2, 1
	default:
		return 2, 2
	}
}

func (c PointShadowConfig) effectiveMaxLights() uint32 {
	if c.MaxLights == 0 {
		return MaxShadowedPointLights
	}
	if c.MaxLights > MaxShadowedPointLights {
		return MaxShadowedPointLights
	}
	return c.MaxLights
}

// PointAtlasSize returns the width and height in texels of a [PointShadowAtlas] built from c. When c.MaxLights is 1 it equals [PointShadowConfig.AtlasSize] (3*FaceResolution x 2*FaceResolution); when 2 it is 6x2; when 3, 4, or 0 (default 4) it is 6x4.
func (c PointShadowConfig) PointAtlasSize() (width, height uint32) {
	n := c.Normalized()
	cols, rows := pointShadowAtlasGrid(n.effectiveMaxLights())
	return n.FaceResolution * PointShadowAtlasCols * cols, n.FaceResolution * PointShadowAtlasRows * rows
}

func pointShadowAtlasTileRect(tile int, gridCols, gridRows uint32) math3d.Vec4 {
	if gridCols == 0 {
		gridCols = 1
	}
	if gridRows == 0 {
		gridRows = 1
	}
	col := float32(tile % int(gridCols))
	row := float32(tile / int(gridCols))
	sx := float32(1.0) / float32(gridCols)
	sy := float32(1.0) / float32(gridRows)
	return math3d.Vec4{X: col * sx, Y: row * sy, Z: sx, W: sy}
}

// pointShadowAtlasStructWGSL declares the uniform block shared by [PointShadowAtlasWGSL] and [PointShadowAtlasWGSLForGroup].
const pointShadowAtlasStructWGSL = `struct PointShadowAtlasTile {
	position_far: vec4<f32>,
	params: vec4<f32>,
	near_pad: vec4<f32>,
	uv_rect: vec4<f32>,
}

struct PointShadowAtlas {
	info: vec4<u32>,
	tiles: array<PointShadowAtlasTile, 4>,
}
`

// pointShadowAtlasSampleFnWGSL holds the per-tile and full-atlas omnidirectional point shadow sampling helpers shared by [PointShadowAtlasWGSL] and [PointShadowAtlasWGSLForGroup].
const pointShadowAtlasSampleFnWGSL = `
fn point_shadow_atlas_tile_tap(uv_rect: vec4<f32>, col: f32, row: f32, local_uv: vec2<f32>, offset: vec2<f32>, pad: f32, ref_depth: f32) -> f32 {
	let clamped = clamp(local_uv + offset, vec2<f32>(pad, pad), vec2<f32>(1.0 - pad, 1.0 - pad));
	let tile_uv = vec2<f32>((col + clamped.x) / 3.0, (row + clamped.y) / 2.0);
	let atlas_uv = uv_rect.xy + tile_uv * uv_rect.zw;
	return textureSampleCompareLevel(point_shadow_atlas_map, point_shadow_atlas_sampler, atlas_uv, ref_depth);
}

fn sample_point_shadow_tile(tile_idx: i32, world_pos: vec3<f32>, world_normal: vec3<f32>) -> f32 {
	if (tile_idx < 0 || tile_idx >= 4 || u32(tile_idx) >= point_shadow_atlas.info.x) {
		return 1.0;
	}
	var tile: PointShadowAtlasTile;
	if (tile_idx == 0) {
		tile = point_shadow_atlas.tiles[0];
	} else if (tile_idx == 1) {
		tile = point_shadow_atlas.tiles[1];
	} else if (tile_idx == 2) {
		tile = point_shadow_atlas.tiles[2];
	} else {
		tile = point_shadow_atlas.tiles[3];
	}
	let strength = clamp(tile.near_pad.w, 0.0, 1.0);
	if (strength <= 0.0) {
		return 1.0;
	}
	var n = vec3<f32>(0.0, 0.0, 0.0);
	let n_len = length(world_normal);
	if (n_len > 0.000001) {
		n = world_normal / n_len;
	}
	let biased_pos = world_pos + n * tile.params.y;
	let v = biased_pos - tile.position_far.xyz;
	let av = abs(v);
	var col: f32 = 0.0;
	var row: f32 = 0.0;
	var x_view: f32 = 0.0;
	var y_view: f32 = 0.0;
	var axis_dist: f32 = 0.0;
	if (av.x >= av.y && av.x >= av.z) {
		if (v.x >= 0.0) {
			col = 0.0; row = 0.0;
			x_view = v.z; y_view = v.y; axis_dist = v.x;
		} else {
			col = 1.0; row = 0.0;
			x_view = -v.z; y_view = v.y; axis_dist = -v.x;
		}
	} else if (av.y >= av.x && av.y >= av.z) {
		if (v.y >= 0.0) {
			col = 2.0; row = 0.0;
			x_view = v.x; y_view = v.z; axis_dist = v.y;
		} else {
			col = 0.0; row = 1.0;
			x_view = v.x; y_view = -v.z; axis_dist = -v.y;
		}
	} else {
		if (v.z >= 0.0) {
			col = 1.0; row = 1.0;
			x_view = -v.x; y_view = v.y; axis_dist = v.z;
		} else {
			col = 2.0; row = 1.0;
			x_view = v.x; y_view = v.y; axis_dist = -v.z;
		}
	}
	let near_p = tile.near_pad.x;
	let far_p = tile.position_far.w;
	if (axis_dist <= near_p || axis_dist >= far_p) {
		return 1.0;
	}
	let local_uv = vec2<f32>((x_view / axis_dist) * 0.5 + 0.5, 0.5 - (y_view / axis_dist) * 0.5);
	let ndc_z = (far_p / (far_p - near_p)) * (1.0 - near_p / axis_dist);
	let ref_depth = clamp(ndc_z - tile.params.x, 0.0, 1.0);
	let inv_res = tile.params.z;
	let pad = 0.51 * inv_res;
	let filter_mode = tile.params.w;
	if (filter_mode < 0.5) {
		return mix(1.0, point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, vec2<f32>(0.0, 0.0), pad, ref_depth), strength);
	}
	if (filter_mode < 1.5) {
		var sum: f32 = 0.0;
		for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
			for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
				sum = sum + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, vec2<f32>(f32(dx) * inv_res, f32(dy) * inv_res), pad, ref_depth);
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
			sum = sum + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, vec2<f32>(cos(th), sin(th)) * r, pad, ref_depth);
		}
		return mix(1.0, sum * 0.0625, strength);
	}
	let k = max(1.0 - near_p / far_p, 0.000001);
	let inv_rho = max(near_p / axis_dist, 0.000001);
	let l_uv = max(tile.near_pad.y, inv_res * 2.0) * inv_rho;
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
		lit_r = lit_r + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, boff, pad, ref_depth);
		lit0 = lit0 + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, boff, pad, z0);
		lit1 = lit1 + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, boff, pad, z1);
		lit2 = lit2 + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, boff, pad, z2);
		lit3 = lit3 + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, boff, pad, z3);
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
		sum = sum + point_shadow_atlas_tile_tap(tile.uv_rect, col, row, local_uv, vec2<f32>(cos(ft), sin(ft)) * fr, pad, ref_depth);
	}
	return mix(1.0, sum * 0.0625, strength);
}

fn sample_point_shadow_atlas(world_pos: vec3<f32>, world_normal: vec3<f32>) -> vec4<f32> {
	let count = point_shadow_atlas.info.x;
	var vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (count > 0u) {
		vis.x = sample_point_shadow_tile(0, world_pos, world_normal);
	}
	if (count > 1u) {
		vis.y = sample_point_shadow_tile(1, world_pos, world_normal);
	}
	if (count > 2u) {
		vis.z = sample_point_shadow_tile(2, world_pos, world_normal);
	}
	if (count > 3u) {
		vis.w = sample_point_shadow_tile(3, world_pos, world_normal);
	}
	return vis;
}
`

// PointShadowAtlasWGSL declares the multi-point shadow atlas uniform block, 2D depth atlas texture and comparison sampler at [LocalShadowGroup] (@group(3)) and the portable helpers sample_point_shadow_tile(tile_idx, world_pos, world_normal) -> f32 and sample_point_shadow_atlas(world_pos, world_normal) -> vec4<f32>. It equals PointShadowAtlasWGSLForGroup(LocalShadowGroup). All six faces of up to [MaxShadowedPointLights] point lights share one texture_depth_2d atlas with per-face UV clamping and textureSampleCompareLevel.
const PointShadowAtlasWGSL = pointShadowAtlasStructWGSL + `
@group(3) @binding(0) var<uniform> point_shadow_atlas: PointShadowAtlas;
@group(3) @binding(1) var point_shadow_atlas_map: texture_depth_2d;
@group(3) @binding(2) var point_shadow_atlas_sampler: sampler_comparison;
` + pointShadowAtlasSampleFnWGSL

// PointShadowAtlasWGSLForGroup returns [PointShadowAtlasWGSL] with its bindings placed at @group(group) instead of [LocalShadowGroup].
func PointShadowAtlasWGSLForGroup(group uint32) string {
	return fmt.Sprintf(`%s
@group(%[2]d) @binding(0) var<uniform> point_shadow_atlas: PointShadowAtlas;
@group(%[2]d) @binding(1) var point_shadow_atlas_map: texture_depth_2d;
@group(%[2]d) @binding(2) var point_shadow_atlas_sampler: sampler_comparison;
%[3]s`, pointShadowAtlasStructWGSL, group, pointShadowAtlasSampleFnWGSL)
}

// LitPBRPointShadowAtlasWGSL is [LitPBRWGSL] with a multi-point shadow atlas at [LocalShadowGroup]. The fragment stage samples up to [MaxShadowedPointLights] omnidirectional point shadow tiles and applies each tile's visibility to the matching point lights of [LightRig] via shade_pbr_clearcoat_layered_shadows.
const LitPBRPointShadowAtlasWGSL = litPBRPreludeWGSL + PointShadowAtlasWGSL + litPBRPointShadowAtlasFragmentHeadWGSL + litPBRSRGBEndingWGSL

// litPBRPointShadowAtlasLinearWGSL is [LitPBRPointShadowAtlasWGSL] writing the lit linear color without sRGB encoding.
const litPBRPointShadowAtlasLinearWGSL = litPBRPreludeWGSL + PointShadowAtlasWGSL + litPBRPointShadowAtlasFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

const litPBRPointShadowAtlasFragmentHeadWGSL = litPBRFragmentPreambleWGSL + `	let pt_vis = sample_point_shadow_atlas(in.world_pos, shade_n);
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
		vec3<f32>(1.0, 1.0, 1.0),
		pt_vis,
		vec4<f32>(1.0, 1.0, 1.0, 1.0),
		pbr_draw.visibility.x,
		1.0,
	) + pbr_draw.emissive.rgb;
`

// NewLitPBRPointShadowAtlasPipeline compiles [LitPBRPointShadowAtlasWGSL] and creates a pipeline configured like [NewLitPBRPipeline] with atlasLayout ([PointShadowAtlas.Layout]) added at [LocalShadowGroup].
func NewLitPBRPointShadowAtlasPipeline(cx *core.Scope, dev *gpu.Device, camLayout, lightLayout, drawLayout, atlasLayout *gpu.BindGroupLayout, depthFormat gpu.TextureFormat) (*gpu.Pipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: disposed scope"}
	}
	if atlasLayout == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: NewLitPBRPointShadowAtlasPipeline requires a point shadow atlas bind group layout"}
	}
	return NewLitPBRPipelineWithOptions(cx, dev, camLayout, lightLayout, drawLayout, LitPBRPipelineOptions{PointShadowAtlasLayout: atlasLayout, DepthFormat: depthFormat})
}

// PointShadowAtlasTileUniform holds one point light tile's parameters and atlas UV sub-rectangle matching PointShadowAtlasTile in [PointShadowAtlasWGSL].
type PointShadowAtlasTileUniform struct {
	Position          math3d.Vec3
	Near              float32
	Far               float32
	DepthBias         float32
	NormalBias        float32
	InvFaceResolution float32
	// FilterMode is 0 for [LocalShadowFilterHard], 1 for [LocalShadowFilterPCF3x3], 2 for [LocalShadowFilterPCFSoft], and 3 for [LocalShadowFilterPCSS].
	FilterMode float32
	// LightRadiusUV is the point light radius in cube-face UV units at the near plane (radius / (2*near)) for [LocalShadowFilterPCSS].
	LightRadiusUV float32
	// Strength controls how dark the point shadow tile is, in [0, 1].
	Strength float32
	// UVRect is (u0, v0, uScale, vScale) locating this light's 3x2 cube-face block inside the atlas texture.
	UVRect math3d.Vec4
}

// FaceViewProj returns the 90-degree [0, 1]-depth perspective view-projection matrix of cube face (0..5) for this tile.
func (t PointShadowAtlasTileUniform) FaceViewProj(face gpu.CubeFace) math3d.Mat4 {
	return PointShadowUniform{Position: t.Position, Near: t.Near, Far: t.Far}.FaceViewProj(face)
}

// PointShadowAtlasUniform is the packed uniform data matching the WGSL PointShadowAtlas block declared by [PointShadowAtlasWGSL].
type PointShadowAtlasUniform struct {
	// TileCount is the number of active tiles in Tiles, in [0, MaxShadowedPointLights].
	TileCount uint32
	Tiles     [MaxShadowedPointLights]PointShadowAtlasTileUniform
}

// NewPointShadowAtlasTile computes tile (0..maxLights-1) of a [PointShadowAtlasUniform] shadowing light under cfg.
func NewPointShadowAtlasTile(light PointLight, cfg PointShadowConfig, tile int) (PointShadowAtlasTileUniform, error) {
	if err := cfg.Validate(); err != nil {
		return PointShadowAtlasTileUniform{}, err
	}
	maxLights := cfg.Normalized().effectiveMaxLights()
	if tile < 0 || uint32(tile) >= maxLights {
		return PointShadowAtlasTileUniform{}, fmt.Errorf("%w: point tile %d is outside [0, %d]", ErrInvalidLocalShadow, tile, maxLights-1)
	}
	u, err := NewPointShadowUniform(light, cfg)
	if err != nil {
		return PointShadowAtlasTileUniform{}, err
	}
	cols, rows := pointShadowAtlasGrid(maxLights)
	return PointShadowAtlasTileUniform{
		Position:          u.Position,
		Near:              u.Near,
		Far:               u.Far,
		DepthBias:         u.DepthBias,
		NormalBias:        u.NormalBias,
		InvFaceResolution: u.InvFaceResolution,
		FilterMode:        u.FilterMode,
		LightRadiusUV:     u.LightRadiusUV,
		Strength:          u.Strength,
		UVRect:            pointShadowAtlasTileRect(tile, cols, rows),
	}, nil
}

// NewPointShadowAtlasUniform computes the atlas uniform data for up to cfg.MaxLights (default [MaxShadowedPointLights]) point lights under cfg.
func NewPointShadowAtlasUniform(lights []PointLight, cfg PointShadowConfig) (PointShadowAtlasUniform, error) {
	if err := cfg.Validate(); err != nil {
		return PointShadowAtlasUniform{}, err
	}
	maxLights := cfg.Normalized().effectiveMaxLights()
	if uint32(len(lights)) > maxLights {
		return PointShadowAtlasUniform{}, fmt.Errorf("%w: %d point lights exceed MaxLights (%d)", ErrInvalidLocalShadow, len(lights), maxLights)
	}
	out := PointShadowAtlasUniform{TileCount: uint32(len(lights))}
	for i, light := range lights {
		t, err := NewPointShadowAtlasTile(light, cfg, i)
		if err != nil {
			return PointShadowAtlasUniform{}, fmt.Errorf("point[%d]: %w", i, err)
		}
		out.Tiles[i] = t
	}
	return out, nil
}

// Encode writes u into dst in the little-endian layout declared by [PointShadowAtlasWGSL] and returns dst[:PointShadowAtlasUniformSize]. It allocates nothing and panics if len(dst) < PointShadowAtlasUniformSize.
func (u *PointShadowAtlasUniform) Encode(dst []byte) []byte {
	if len(dst) < PointShadowAtlasUniformSize {
		panic("render3d: PointShadowAtlasUniform.Encode: dst shorter than PointShadowAtlasUniformSize")
	}
	dst = dst[:PointShadowAtlasUniformSize]
	tileCount := min(u.TileCount, MaxShadowedPointLights)
	binary.LittleEndian.PutUint32(dst[0:], tileCount)
	binary.LittleEndian.PutUint32(dst[4:], 0)
	binary.LittleEndian.PutUint32(dst[8:], 0)
	binary.LittleEndian.PutUint32(dst[12:], 0)
	off := 16
	for i := range MaxShadowedPointLights {
		t := &u.Tiles[i]
		putVec4(dst[off:], math3d.Vec4{X: t.Position.X, Y: t.Position.Y, Z: t.Position.Z, W: t.Far})
		off += 16
		putVec4(dst[off:], math3d.Vec4{X: t.DepthBias, Y: t.NormalBias, Z: t.InvFaceResolution, W: t.FilterMode})
		off += 16
		putVec4(dst[off:], math3d.Vec4{X: t.Near, Y: max(finiteOrZero(t.LightRadiusUV), 0), W: localShadowStrength(t.Strength)})
		off += 16
		putVec4(dst[off:], t.UVRect)
		off += 16
	}
	return dst
}

// PointShadowAtlas manages up to [MaxShadowedPointLights] omnidirectional point light shadows packed into one 2D Depth32Float atlas texture (zero extra texture bindings over [PointShadowMap]), its depth caster pipeline, and its sampling bind group.
//
// Create it once when the GPU device is ready (Retained: true survives device loss), call [PointShadowAtlas.Update] with the active shadowed point lights, record casters for each (tile, face) between [PointShadowAtlas.BeginTileFacePass] and pass.End(), and bind [PointShadowAtlas.BindGroup] at [LocalShadowGroup] when drawing with [NewLitPBRPointShadowAtlasPipeline]. Its resources belong to the [*core.Scope] passed to [NewPointShadowAtlas].
type PointShadowAtlas struct {
	cfg                  PointShadowConfig
	maxLights            uint32
	gridCols             uint32
	gridRows             uint32
	atlasW               uint32
	atlasH               uint32
	res                  localShadowResources
	uniforms             PointShadowAtlasUniform
	faceViewProj         [MaxShadowedPointLights][PointShadowFaceCount]math3d.Mat4
	updated              bool
	passDev              *gpu.Device
	activeTile           uint32
	activeFace           gpu.CubeFace
	tileFaceSlot         [MaxShadowedPointLights][PointShadowFaceCount]uint32
	tileFacePassLabels   [MaxShadowedPointLights][PointShadowFaceCount]string
	tileFaceMarkerLabels [MaxShadowedPointLights][PointShadowFaceCount]string
	uniformDev           *gpu.Device
	uniformValid         bool
	uniformUploaded      [PointShadowAtlasUniformSize]byte
	uniformBytes         [PointShadowAtlasUniformSize]byte
	casterScratch        [localShadowCasterDataSize]byte
}

// NewPointShadowAtlas creates a multi-point Depth32Float shadow atlas and its GPU resources scoped to cx. cfg.MaxLights (default [MaxShadowedPointLights]) controls the atlas capacity: 1 light allocates a 3x2 face atlas, 2 lights a 6x2 atlas, and 3-4 lights a 6x4 atlas.
func NewPointShadowAtlas(cx *core.Scope, dev *gpu.Device, cfg PointShadowConfig) (*PointShadowAtlas, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: disposed scope"}
	}
	n := cfg.Normalized()
	maxLights := n.effectiveMaxLights()
	n.MaxLights = maxLights
	gridCols, gridRows := pointShadowAtlasGrid(maxLights)
	if uint64(n.FaceResolution)*PointShadowAtlasCols*uint64(gridCols) > math.MaxUint32 ||
		uint64(n.FaceResolution)*PointShadowAtlasRows*uint64(gridRows) > math.MaxUint32 {
		return nil, fmt.Errorf("%w: point atlas FaceResolution %d overflows atlas dimensions", ErrInvalidLocalShadow, n.FaceResolution)
	}
	atlasW, atlasH := n.PointAtlasSize()
	if maxDim := dev.Limits().MaxTextureDimension2D; maxDim > 0 && (atlasW > maxDim || atlasH > maxDim) {
		return nil, fmt.Errorf("%w: point shadow atlas %dx%d exceeds MaxTextureDimension2D %d", ErrInvalidLocalShadow, atlasW, atlasH, maxDim)
	}
	if n.Label == "" {
		n.Label = "render3d.point_shadow_atlas"
	}
	casterSlots := uint64(maxLights) * PointShadowFaceCount * uint64(n.MaxCasters)
	res, err := newLocalShadowResources(cx, dev, n.Label, atlasW, atlasH, PointShadowAtlasUniformSize, casterSlots, n.Filter, n.CullMode, n.Retained)
	if err != nil {
		return nil, err
	}
	a := &PointShadowAtlas{
		cfg:       n,
		maxLights: maxLights,
		gridCols:  gridCols,
		gridRows:  gridRows,
		atlasW:    atlasW,
		atlasH:    atlasH,
		res:       res,
	}
	for t := range MaxShadowedPointLights {
		for f := range PointShadowFaceCount {
			a.tileFacePassLabels[t][f] = fmt.Sprintf("%s.t%d.f%d", n.Label, t, f)
			a.tileFaceMarkerLabels[t][f] = fmt.Sprintf("render3d.shadow.point_atlas.t%d.f%d", t, f)
		}
	}
	return a, nil
}

// Update computes the six face projections for up to [PointShadowAtlas.MaxLights] point lights and writes the uniform buffer on dev without heap allocations.
func (a *PointShadowAtlas) Update(dev *gpu.Device, lights []PointLight) error {
	if a == nil || !a.Valid() {
		return fmt.Errorf("%w: point shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	u, err := NewPointShadowAtlasUniform(lights, a.cfg)
	if err != nil {
		return err
	}
	return a.UpdateUniform(dev, u)
}

// UpdateUniform uploads a prebuilt or customized [PointShadowAtlasUniform] to a's uniform buffer on dev without heap allocations.
func (a *PointShadowAtlas) UpdateUniform(dev *gpu.Device, u PointShadowAtlasUniform) error {
	if a == nil || !a.Valid() {
		return fmt.Errorf("%w: point shadow atlas is not valid", ErrInvalidLocalShadow)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if u.TileCount > a.maxLights {
		return fmt.Errorf("%w: TileCount %d exceeds MaxLights (%d)", ErrInvalidLocalShadow, u.TileCount, a.maxLights)
	}
	for tile := range u.TileCount {
		if u.Tiles[tile].UVRect.Z <= 0 || u.Tiles[tile].UVRect.W <= 0 {
			u.Tiles[tile].UVRect = pointShadowAtlasTileRect(int(tile), a.gridCols, a.gridRows)
		}
		for face := range PointShadowFaceCount {
			a.faceViewProj[tile][face] = u.Tiles[tile].FaceViewProj(gpu.CubeFace(face))
		}
	}
	a.uniforms = u
	a.updated = true
	encoded := a.uniforms.Encode(a.uniformBytes[:])
	if !a.uniformValid || a.uniformDev != dev || a.uniformBytes != a.uniformUploaded {
		dev.WriteBuffer(a.res.uniformBuf, 0, encoded)
		a.uniformUploaded = a.uniformBytes
		a.uniformDev = dev
		a.uniformValid = true
	}
	return nil
}

// Uniforms returns the last atlas uniform data written via [PointShadowAtlas.Update] or [PointShadowAtlas.UpdateUniform].
func (a *PointShadowAtlas) Uniforms() PointShadowAtlasUniform {
	if a == nil {
		return PointShadowAtlasUniform{}
	}
	return a.uniforms
}

// TileCount returns the number of active point light tiles from the last update, in [0, MaxLights].
func (a *PointShadowAtlas) TileCount() uint32 {
	if a == nil {
		return 0
	}
	return a.uniforms.TileCount
}

// MaxLights returns the maximum number of point lights this atlas was sized to pack, in [1, MaxShadowedPointLights].
func (a *PointShadowAtlas) MaxLights() uint32 {
	if a == nil {
		return 0
	}
	return a.maxLights
}

// TileFaceViewProj returns the view-projection matrix of (tile, face) from the last update, or identity when out of range.
func (a *PointShadowAtlas) TileFaceViewProj(tile uint32, face gpu.CubeFace) math3d.Mat4 {
	if a == nil || tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return math3d.Mat4Identity()
	}
	return a.faceViewProj[tile][face]
}

// TileFaceViewport returns the pixel rectangle (x, y, width, height) inside the depth atlas assigned to cube face (0..5) of tile (0..MaxLights-1).
func (a *PointShadowAtlas) TileFaceViewport(tile uint32, face gpu.CubeFace) (x, y, width, height uint32) {
	if a == nil || tile >= a.maxLights || face >= PointShadowFaceCount {
		return 0, 0, 0, 0
	}
	lightCol := tile % a.gridCols
	lightRow := tile / a.gridCols
	faceCol := uint32(face) % PointShadowAtlasCols
	faceRow := uint32(face) / PointShadowAtlasCols
	r := a.cfg.FaceResolution
	return (lightCol*PointShadowAtlasCols + faceCol) * r, (lightRow*PointShadowAtlasRows + faceRow) * r, r, r
}

// Config returns the normalized [PointShadowConfig].
func (a *PointShadowAtlas) Config() PointShadowConfig {
	if a == nil {
		return PointShadowConfig{}
	}
	return a.cfg
}

// MaxCasters returns the number of caster draws accepted per (tile, face) pass.
func (a *PointShadowAtlas) MaxCasters() uint32 {
	if a == nil {
		return 0
	}
	return a.cfg.MaxCasters
}

// AtlasWidth returns the full width of the depth atlas in texels.
func (a *PointShadowAtlas) AtlasWidth() uint32 {
	if a == nil {
		return 0
	}
	return a.atlasW
}

// AtlasHeight returns the full height of the depth atlas in texels.
func (a *PointShadowAtlas) AtlasHeight() uint32 {
	if a == nil {
		return 0
	}
	return a.atlasH
}

// RenderTarget returns the underlying depth-only atlas [gpu.RenderTarget].
func (a *PointShadowAtlas) RenderTarget() *gpu.RenderTarget {
	if a == nil {
		return nil
	}
	return a.res.rt
}

// DepthTexture returns the underlying Depth32Float atlas [gpu.Texture].
func (a *PointShadowAtlas) DepthTexture() *gpu.Texture {
	if a == nil || a.res.rt == nil {
		return nil
	}
	return a.res.rt.Depth
}

// Sampler returns the comparison [gpu.Sampler] bound in [PointShadowAtlas.BindGroup].
func (a *PointShadowAtlas) Sampler() *gpu.Sampler {
	if a == nil {
		return nil
	}
	return a.res.sampler
}

// Layout returns the bind group layout for sampling this point shadow atlas (binding 0: PointShadowAtlas uniform, binding 1: texture_depth_2d, binding 2: sampler_comparison).
func (a *PointShadowAtlas) Layout() *gpu.BindGroupLayout {
	if a == nil {
		return nil
	}
	return a.res.layout
}

// BindGroup returns the bind group to set at [LocalShadowGroup], or at the group passed to [PointShadowAtlasWGSLForGroup], during the lit render pass.
func (a *PointShadowAtlas) BindGroup() *gpu.BindGroup {
	if a == nil {
		return nil
	}
	return a.res.bindGroup
}

// CasterLayout returns a's shadow-caster uniform bind group layout (@group(0) @binding(0) dynamic light_vp+model) for skinned point-shadow pipelines such as [NewLocalScalableSkinnedShadowPipeline].
func (a *PointShadowAtlas) CasterLayout() *gpu.BindGroupLayout {
	if a == nil {
		return nil
	}
	return a.res.casterLayout
}

// ByteSize returns the GPU memory held by the depth atlas and uniform buffers.
func (a *PointShadowAtlas) ByteSize() uint64 {
	if a == nil || a.res.uniformBuf == nil || a.res.casterBuf == nil {
		return 0
	}
	depthBytes := uint64(a.atlasW) * uint64(a.atlasH) * 4
	return depthBytes + a.res.uniformBuf.Size() + a.res.casterBuf.Size()
}

// Valid reports whether all underlying GPU resources are open and live.
func (a *PointShadowAtlas) Valid() bool {
	return a != nil && a.res.valid()
}

// BeginTileFacePass begins a depth-only render pass on target for cube face (0..5) of tile (0..MaxLights-1), resets that (tile, face)'s caster slots, binds the depth pipeline, and locks viewport and scissor to the face's sub-rectangle.
//
// Tile 0, face 0 clears the whole atlas to 1.0 ([gpu.LoadClear]) and all subsequent passes preserve prior faces ([gpu.LoadLoad]). It returns nil when a, dev or target is nil, dev is lost, a is invalid, or tile/face is out of range.
func (a *PointShadowAtlas) BeginTileFacePass(dev *gpu.Device, target ShadowPassTarget, tile uint32, face gpu.CubeFace) *gpu.RenderPass {
	if a == nil || dev == nil || dev.IsLost() || target == nil || !a.Valid() || tile >= a.maxLights || face >= PointShadowFaceCount {
		return nil
	}
	loadOp := gpu.LoadLoad
	if tile == 0 && face == 0 {
		loadOp = gpu.LoadClear
	}
	pass := target.BeginRenderPass(gpu.RenderPassDesc{
		Label: a.tileFacePassLabels[tile][face],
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
	insertPassDebugMarker(pass, a.tileFaceMarkerLabels[tile][face])
	a.passDev = dev
	a.activeTile = tile
	a.activeFace = face
	a.tileFaceSlot[tile][face] = 0
	vx, vy, vw, vh := a.TileFaceViewport(tile, face)
	pass.SetViewport(float32(vx), float32(vy), float32(vw), float32(vh), 0, 1)
	pass.SetScissor(int32(vx), int32(vy), int32(vw), int32(vh))
	pass.SetPipeline(a.res.depthPipe)
	a.res.curPipe = a.res.depthPipe
	return pass
}

// DrawCaster records a shadow caster draw for mesh transformed by model into the (tile, face) pass most recently started by [PointShadowAtlas.BeginTileFacePass].
func (a *PointShadowAtlas) DrawCaster(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4) bool {
	return a.DrawCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawCasterWithMode records one shadow caster draw into the active (tile, face) honoring mode.
func (a *PointShadowAtlas) DrawCasterWithMode(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode) bool {
	return a.DrawCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawCasterWithWinding records one shadow caster draw into the active (tile, face) with explicit winding flag mirrored.
func (a *PointShadowAtlas) DrawCasterWithWinding(pass *gpu.RenderPass, mesh *GPUMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || a.passDev.IsLost() || !a.updated || !a.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	face := a.activeFace
	if tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return false
	}
	if a.tileFaceSlot[tile][face] >= a.cfg.MaxCasters {
		return false
	}
	if !a.res.setCasterPipeline(a.passDev, pass, mode, mirrored) {
		return false
	}
	slot := (tile*PointShadowFaceCount+uint32(face))*a.cfg.MaxCasters + a.tileFaceSlot[tile][face]
	a.res.drawCaster(a.passDev, pass, a.casterScratch[:], slot, a.faceViewProj[tile][face], model, mesh)
	a.tileFaceSlot[tile][face]++
	return true
}

// DrawColoredCaster records a shadow caster draw for a [GPUColoredMesh] into the active (tile, face) pass.
func (a *PointShadowAtlas) DrawColoredCaster(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4) bool {
	return a.DrawColoredCasterWithMode(pass, mesh, model, ShadowOn)
}

// DrawColoredCasterWithMode records one shadow caster draw for a [GPUColoredMesh] into the active (tile, face) honoring mode.
func (a *PointShadowAtlas) DrawColoredCasterWithMode(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode) bool {
	return a.DrawColoredCasterWithWinding(pass, mesh, model, mode, model.Mat3().Det() < 0)
}

// DrawColoredCasterWithWinding is [PointShadowAtlas.DrawCasterWithWinding] for a [GPUColoredMesh], reading positions directly from its 48-byte stride vertex buffer without requiring a separate uncolored [GPUMesh].
func (a *PointShadowAtlas) DrawColoredCasterWithWinding(pass *gpu.RenderPass, mesh *GPUColoredMesh, model math3d.Mat4, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || a.passDev.IsLost() || !a.updated || !a.Valid() || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	face := a.activeFace
	if tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return false
	}
	if a.tileFaceSlot[tile][face] >= a.cfg.MaxCasters {
		return false
	}
	if !a.res.setColoredCasterPipeline(a.passDev, pass, mode, mirrored) {
		return false
	}
	slot := (tile*PointShadowFaceCount+uint32(face))*a.cfg.MaxCasters + a.tileFaceSlot[tile][face]
	a.res.drawColoredCaster(a.passDev, pass, a.casterScratch[:], slot, a.faceViewProj[tile][face], model, mesh)
	a.tileFaceSlot[tile][face]++
	return true
}

// DrawCutoutCaster records an alpha-masked or alpha-hashed caster into the active (tile, face) pass.
func (a *PointShadowAtlas) DrawCutoutCaster(pass *gpu.RenderPass, mesh ShadowCutoutMesh, model math3d.Mat4, mode ShadowMode, mirrored bool, cut ShadowCutout) bool {
	if a == nil || pass == nil || a.passDev == nil || a.passDev.IsLost() || !a.updated || !a.Valid() || mesh == nil || !mesh.Valid() || !mode.CastsShadow() {
		return false
	}
	tile := a.activeTile
	face := a.activeFace
	if tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return false
	}
	if a.tileFaceSlot[tile][face] >= a.cfg.MaxCasters {
		return false
	}
	slot := (tile*PointShadowFaceCount+uint32(face))*a.cfg.MaxCasters + a.tileFaceSlot[tile][face]
	if !a.res.drawCutoutCaster(a.passDev, pass, slot, a.faceViewProj[tile][face], model, mesh, cut, mode, mirrored) {
		return false
	}
	a.tileFaceSlot[tile][face]++
	return true
}

// DrawCustomCaster records c.Mesh through c.Material's shadow entry ([CustomMaterial.ShadowEntry]) into the (tile, face) pass most recently started by [PointShadowAtlas.BeginTileFacePass], so a material whose vertex stage displaces vertices casts the shadow of the displaced shape (#4247). It binds the face's light at group 0 as [CustomShaderDesc].ShadowEntry describes, with c.Frame's frame block when the material reads one, the material's (or c.Instance's) parameters at group 1 and c.Inputs at [VertexInputSlot]; the caller binds groups 2 and 3 when the material was created with DrawLayout or ExtraLayout, as for the main pass. mode and mirrored select face culling as for [PointShadowAtlas.DrawCasterWithWinding], and the call takes one of the face's caster slots. It returns false and draws nothing when an argument is invalid (see [CustomCaster]), the atlas has not been updated, the active tile is not active, the slots are exhausted, or the pipeline cannot be created.
func (a *PointShadowAtlas) DrawCustomCaster(pass *gpu.RenderPass, c CustomCaster, mode ShadowMode, mirrored bool) bool {
	if a == nil || pass == nil || a.passDev == nil || a.passDev.IsLost() || !a.updated || !a.Valid() || !customCasterArgsValid(c, mode) {
		return false
	}
	tile := a.activeTile
	face := a.activeFace
	if tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return false
	}
	if a.tileFaceSlot[tile][face] >= a.cfg.MaxCasters {
		return false
	}
	slot := (tile*PointShadowFaceCount+uint32(face))*a.cfg.MaxCasters + a.tileFaceSlot[tile][face]
	vp := a.faceViewProj[tile][face]
	if !a.res.drawCustomCaster(a.passDev, pass, slot, lightCamera(vp, perspectiveLightEye(vp)), c, mode, mirrored) {
		return false
	}
	a.tileFaceSlot[tile][face]++
	return true
}

// DrawScalableSkinnedCaster records one GPU-skinned shadow caster into the active (tile, face) pass started by [PointShadowAtlas.BeginTileFacePass] using pipe (created via [NewLocalScalableSkinnedShadowPipeline]).
func (a *PointShadowAtlas) DrawScalableSkinnedCaster(pass *gpu.RenderPass, pipe *gpu.Pipeline, mesh SkinnedDrawable, bones *GPUBoneTexture, model math3d.Mat4) bool {
	if a == nil || pass == nil || a.passDev == nil || a.passDev.IsLost() || !a.updated || !a.Valid() || pipe == nil || !pipe.Valid() || mesh == nil || !mesh.Valid() || !bones.Valid() {
		return false
	}
	tile := a.activeTile
	face := a.activeFace
	if tile >= a.uniforms.TileCount || tile >= a.maxLights || face >= PointShadowFaceCount {
		return false
	}
	if a.tileFaceSlot[tile][face] >= a.cfg.MaxCasters {
		return false
	}
	if a.res.curPipe != pipe {
		pass.SetPipeline(pipe)
		a.res.curPipe = pipe
	}
	slot := (tile*PointShadowFaceCount+uint32(face))*a.cfg.MaxCasters + a.tileFaceSlot[tile][face]
	offset := uint64(slot) * localShadowCasterSlotStride
	encodeLocalShadowCaster(a.casterScratch[:], a.faceViewProj[tile][face], model)
	a.passDev.WriteBuffer(a.res.casterBuf, offset, a.casterScratch[:])
	pass.SetBindGroup(0, a.res.casterGroup, uint32(offset))
	bones.Bind(pass, SkinGroup)
	mesh.Draw(pass)
	a.tileFaceSlot[tile][face]++
	return true
}

// Close releases all GPU resources owned by a. It is safe to call on a nil receiver or more than once.
func (a *PointShadowAtlas) Close() error {
	if a == nil {
		return nil
	}
	a.passDev = nil
	return a.res.close()
}

// EvaluatePointShadowTile is the CPU reference of sample_point_shadow_tile in [PointShadowAtlasWGSL]: the visibility in [0, 1] of tile at worldPos against a row-major atlasW x atlasH Depth32Float buffer, such as [DecodeDepth32Float] of the [PointShadowAtlas.DepthTexture] readback.
func EvaluatePointShadowTile(u PointShadowAtlasUniform, atlasDepth []float32, atlasW, atlasH uint32, tile int32, worldPos, worldNormal math3d.Vec3) float32 {
	if atlasW == 0 || atlasH == 0 || len(atlasDepth) < int(atlasW)*int(atlasH) {
		return 1
	}
	if tile < 0 || tile >= MaxShadowedPointLights || uint32(tile) >= u.TileCount {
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
	v := biased.Sub(t.Position)
	face, localU, localV, axisDist := PointShadowSelectFace(v)
	if axisDist <= t.Near || axisDist >= t.Far {
		return 1
	}
	ndcZ := (t.Far / (t.Far - t.Near)) * (1.0 - t.Near/axisDist)
	refDepth := localShadowClamp(ndcZ-t.DepthBias, 0, 1)
	invRes := t.InvFaceResolution
	if invRes <= 0 {
		invRes = 1 / float32(max(atlasW/PointShadowAtlasCols, 1))
	}
	pad := 0.51 * invRes
	col := float32(face % PointShadowAtlasCols)
	row := float32(face / PointShadowAtlasCols)
	w, h := int(atlasW), int(atlasH)

	tapAt := func(du, dv, ref float32, linear bool) float32 {
		cu := localShadowClamp(localU+du, pad, 1-pad)
		cv := localShadowClamp(localV+dv, pad, 1-pad)
		tu := (col + cu) / float32(PointShadowAtlasCols)
		tv := (row + cv) / float32(PointShadowAtlasRows)
		au := t.UVRect.X + tu*t.UVRect.Z
		av := t.UVRect.Y + tv*t.UVRect.W
		return localShadowCompareDepth2D(atlasDepth, w, h, au, av, ref, linear)
	}

	if t.FilterMode < 0.5 {
		return 1 + (tapAt(0, 0, refDepth, false)-1)*strength
	}
	if t.FilterMode < 1.5 {
		var sum float32
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				sum += tapAt(float32(dx)*invRes, float32(dy)*invRes, refDepth, true)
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
			sum += tapAt(float32(math.Cos(th))*r, float32(math.Sin(th))*r, refDepth, true)
		}
		return 1 + (sum*0.0625-1)*strength
	}
	k := max(1-t.Near/t.Far, float32(1e-6))
	invRho := max(t.Near/axisDist, float32(1e-6))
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
		litR += tapAt(du, dv, refDepth, true)
		lit0 += tapAt(du, dv, z0, true)
		lit1 += tapAt(du, dv, z1, true)
		lit2 += tapAt(du, dv, z2, true)
		lit3 += tapAt(du, dv, z3, true)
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
		sum += tapAt(float32(math.Cos(ft))*fr, float32(math.Sin(ft))*fr, refDepth, true)
	}
	return 1 + (sum*0.0625-1)*strength
}

// EvaluatePointShadowAtlas is the CPU reference of sample_point_shadow_atlas in [PointShadowAtlasWGSL], returning the visibility in [0, 1] of each tile 0..MaxShadowedPointLights-1 (1 for inactive tiles). Pass the returned slice as [LightVisibility.PointTiles] to [ShadePointVisibility] or [ShadePointLayered].
func EvaluatePointShadowAtlas(u PointShadowAtlasUniform, atlasDepth []float32, atlasW, atlasH uint32, worldPos, worldNormal math3d.Vec3) [MaxShadowedPointLights]float32 {
	out := [MaxShadowedPointLights]float32{1, 1, 1, 1}
	count := min(u.TileCount, MaxShadowedPointLights)
	for tile := range count {
		out[tile] = EvaluatePointShadowTile(u, atlasDepth, atlasW, atlasH, int32(tile), worldPos, worldNormal)
	}
	return out
}

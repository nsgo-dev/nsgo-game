package render3d

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/game/pkg/math3d"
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
	if (tile.params.w < 0.5) {
		return mix(1.0, spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(0.0, 0.0), pad, ref_depth), strength);
	}
	var sum: f32 = 0.0;
	for (var dy: i32 = -1; dy <= 1; dy = dy + 1) {
		for (var dx: i32 = -1; dx <= 1; dx = dx + 1) {
			sum = sum + spot_shadow_atlas_tile_tap(tile.uv_rect, local_uv, vec2<f32>(f32(dx) * inv_res, f32(dy) * inv_res), pad, ref_depth);
		}
	}
	return mix(1.0, sum / 9.0, strength);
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
const LitPBRSpotShadowAtlasWGSL = litPBRPreludeWGSL + SpotShadowAtlasWGSL + litPBRSpotShadowAtlasFragmentHeadWGSL + `	return vec4<f32>(linear_to_srgb(lit), pbr_draw.base_color.a);
}
`

// litPBRSpotShadowAtlasLinearWGSL is [LitPBRSpotShadowAtlasWGSL] writing the lit linear color without sRGB encoding.
const litPBRSpotShadowAtlasLinearWGSL = litPBRPreludeWGSL + SpotShadowAtlasWGSL + litPBRSpotShadowAtlasFragmentHeadWGSL + `	return vec4<f32>(lit, pbr_draw.base_color.a);
}
`

const litPBRSpotShadowAtlasFragmentHeadWGSL = `
@fragment
fn fs_main(in: PBRVertexOut) -> @location(0) vec4<f32> {
	if ((pbr_draw.visibility.y & 65536u) != 0u && pbr_draw.base_color.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u) {
		let vis_fade = 1.0 - f32(vis_dissolve) / 65535.0;
		if (vis_fade <= visibility_dither_threshold(in.clip.xy)) {
			discard;
		}
	}
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	let spot_vis = sample_spot_shadow_atlas(in.world_pos, in.world_normal);
	let lit = shade_pbr_clearcoat_layered_spots(
		in.world_pos,
		in.world_normal,
		in.world_normal,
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
	const (
		uvScaleX = float32(1.0) / float32(SpotShadowAtlasCols)
		uvScaleY = float32(1.0) / float32(SpotShadowAtlasRows)
	)
	for i, light := range lights {
		u, err := NewSpotShadowUniform(light, cfg)
		if err != nil {
			return SpotShadowAtlasUniform{}, fmt.Errorf("spot[%d]: %w", i, err)
		}
		col := float32(i % SpotShadowAtlasCols)
		row := float32(i / SpotShadowAtlasCols)
		out.Tiles[i] = SpotShadowAtlasTileUniform{
			ViewProj:      u.ViewProj,
			DepthBias:     u.DepthBias,
			NormalBias:    u.NormalBias,
			InvResolution: u.InvResolution,
			FilterMode:    u.FilterMode,
			UVRect:        math3d.Vec4{X: col * uvScaleX, Y: row * uvScaleY, Z: uvScaleX, W: uvScaleY},
			Strength:      u.Strength,
		}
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
		putVec4(dst[off:], math3d.Vec4{X: localShadowStrength(t.Strength)})
		off += 16
	}
	return dst
}

// SpotShadowAtlas manages up to [MaxShadowedSpotLights] perspective spot light shadows packed into one 2x2 Depth32Float atlas texture, its depth caster pipeline, and its sampling bind group.
//
// Create it once when the GPU device is ready (Retained: true survives device loss), call [SpotShadowAtlas.Update] with the active shadowed spot lights, record casters for each tile between [SpotShadowAtlas.BeginTilePass] and pass.End(), and bind [SpotShadowAtlas.BindGroup] at [LocalShadowGroup] when drawing with [NewLitPBRSpotShadowAtlasPipeline]. Its resources belong to the [*core.Scope] passed to [NewSpotShadowAtlas].
type SpotShadowAtlas struct {
	cfg           SpotShadowConfig
	atlasW        uint32
	atlasH        uint32
	res           localShadowResources
	uniforms      SpotShadowAtlasUniform
	updated       bool
	passDev       *gpu.Device
	activeTile    uint32
	tileSlot      [MaxShadowedSpotLights]uint32
	uniformBytes  [SpotShadowAtlasUniformSize]byte
	casterScratch [localShadowCasterDataSize]byte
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
	return &SpotShadowAtlas{cfg: n, atlasW: atlasW, atlasH: atlasH, res: res}, nil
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
	dev.WriteBuffer(a.res.uniformBuf, 0, a.uniforms.Encode(a.uniformBytes[:]))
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
	dev.WriteBuffer(a.res.uniformBuf, 0, a.uniforms.Encode(a.uniformBytes[:]))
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
		Label: fmt.Sprintf("%s.tile%d", a.cfg.Label, tile),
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
	insertPassDebugMarker(pass, fmt.Sprintf("render3d.shadow.spot.tile%d", tile))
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
	if t.FilterMode < 0.5 {
		return 1 + (tap(0, 0, false)-1)*strength
	}
	var sum float32
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			sum += tap(float32(dx)*invRes, float32(dy)*invRes, true)
		}
	}
	return 1 + (sum/9.0-1)*strength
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

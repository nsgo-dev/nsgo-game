package scenemodel

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// foliageAnimUniformSize is the byte size of FoliageAnimUniform: 5 vec4 headers (including local_y_row) plus 8 interactor A/B vec4 pairs.
	foliageAnimUniformSize = 5*16 + MaxFoliageInteractors*2*16
	// foliageShadowMaxSlots holds one dynamic-offset LightViewProj slot per shadow sub-pass in RecordShadows (1 dir + 4 CSM + 4 spot + 6 point, rounded to 16).
	foliageShadowMaxSlots = 16
)

// foliageAnimWGSLAt declares FoliageAnimUniform at @group(group) @binding(6) and
// foliage_deform_world, shared verbatim across the main foliage pass, SSAO depth
// prepass, and all four shadow passes so silhouettes and shadows stay locked.
func foliageAnimWGSLAt(group int) string {
	return fmt.Sprintf(`
struct FoliageAnimUniform {
	wind_dir: vec4<f32>,
	wind_params: vec4<f32>,
	height_bend: vec4<f32>,
	meta: vec4<f32>,
	local_y_row: vec4<f32>,
	interactor_a: array<vec4<f32>, 8>,
	interactor_b: array<vec4<f32>, 8>,
}

@group(%d) @binding(6) var<uniform> foliage_anim: FoliageAnimUniform;

fn foliage_deform_world(local_pos: vec3<f32>, m0: vec4<f32>, m1: vec4<f32>, m2: vec4<f32>, m3: vec4<f32>, inst_custom: vec4<f32>) -> vec4<f32> {
	var world = m0 * local_pos.x + m1 * local_pos.y + m2 * local_pos.z + m3;
	let inst_y = dot(vec4<f32>(local_pos, 1.0), foliage_anim.local_y_row);
	let h_t = clamp(inst_y * foliage_anim.height_bend.x, 0.0, 1.0);
	var h_weight: f32 = 0.0;
	if (h_t > 0.0) {
		h_weight = pow(h_t, foliage_anim.height_bend.y);
	}
	if (h_weight <= 0.0) {
		return world;
	}
	let phase = inst_custom.y;
	let wdir = foliage_anim.wind_dir.xy;
	let wperp = vec2<f32>(-wdir.y, wdir.x);
	let t = foliage_anim.wind_dir.z;
	let speed = foliage_anim.wind_dir.w;
	let strength = foliage_anim.wind_params.x;
	let gust_strength = foliage_anim.wind_params.y;
	let gust_freq = foliage_anim.wind_params.z;
	let gust_scale = foliage_anim.wind_params.w;

	var wind_xz = vec2<f32>(0.0, 0.0);
	var wind_y: f32 = 0.0;
	if (strength > 0.0 || gust_strength > 0.0) {
		let sway_arg = t * speed + phase;
		let primary = sin(sway_arg);
		let flutter = cos(sway_arg * 1.73 + phase * 0.5) * 0.25;
		let proj = inst_custom.z * wdir.x + inst_custom.w * wdir.y;
		let gust_wave = 0.5 + 0.5 * sin(proj * gust_scale - t * gust_freq + phase * 0.25);
		let gust_peak = gust_wave * gust_wave;
		let disp_along = (primary * strength + gust_peak * gust_strength) * h_weight;
		let disp_perp = (flutter * strength) * h_weight;
		wind_xz = wdir * disp_along + wperp * disp_perp;
		let sway_len = sqrt(dot(wind_xz, wind_xz));
		wind_y = -0.15 * sway_len * h_weight;
	}

	var bend_xz = vec2<f32>(0.0, 0.0);
	var bend_y: f32 = 0.0;
	let icount = foliage_anim.meta.x;
	let bend_rad_off = foliage_anim.height_bend.z;
	let bend_comp = foliage_anim.height_bend.w;
	if (icount > 0.5 && bend_comp > 0.0) {
		for (var i: u32 = 0u; i < 8u; i = i + 1u) {
			if (f32(i) >= icount) {
				break;
			}
			let ia = foliage_anim.interactor_a[i];
			let ib = foliage_anim.interactor_b[i];
			let eff_r = ia.w + bend_rad_off;
			if (eff_r <= 1e-4 || ib.w <= 0.0) {
				continue;
			}
			let a = ia.xyz;
			let b = ib.xyz;
			let ab = b - a;
			let ab_len2 = dot(ab, ab);
			var seg_t: f32 = 0.0;
			if (ab_len2 > 1e-6) {
				seg_t = clamp(dot(world.xyz - a, ab) / ab_len2, 0.0, 1.0);
			}
			let closest = a + ab * seg_t;
			let diff = world.xyz - closest;
			let dist2 = dot(diff, diff);
			if (dist2 < eff_r * eff_r) {
				let dist = sqrt(dist2);
				let falloff = 1.0 - dist / eff_r;
				let smooth_f = falloff * falloff * (3.0 - 2.0 * falloff);
				let horiz = vec2<f32>(diff.x, diff.z);
				let hlen2 = dot(horiz, horiz);
				var push_dir = vec2<f32>(cos(phase), sin(phase));
				if (hlen2 > 1e-6) {
					push_dir = horiz / sqrt(hlen2);
				}
				let mag = smooth_f * ib.w * bend_comp * h_weight;
				bend_xz = bend_xz + push_dir * mag;
				bend_y = bend_y - mag * 0.35;
			}
		}
	}

	let total_xz = wind_xz + bend_xz;
	return vec4<f32>(world.x + total_xz.x, world.y + wind_y + bend_y, world.z + total_xz.y, world.w);
}
`, group)
}

func withFoliageFadeWGSL(body string) string {
	const anchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;"
	const inject = "\tif (in.inst_fade < 1.0 && in.inst_fade <= visibility_dither_threshold(in.clip.xy)) {\n\t\tdiscard;\n\t}\n" + anchor
	if !strings.Contains(body, anchor) {
		panic("scenemodel: foliage fragment shader missing visibility dissolve anchor")
	}
	return strings.Replace(body, anchor, inject, 1)
}

func buildTerrainShaderPreludeWGSL(fallback bool) string {
	dirShadowWGSL := sceneDirShadowWGSL()
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowAtlasWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}
	return render3d.CameraWGSL +
		render3d.LightWGSL + "\n" +
		localLightsWGSL + "\n" +
		render3d.FogWGSL + "\n" +
		render3d.FogCameraWGSL + "\n" +
		sceneEnvDeclWGSL + "\n" +
		dirShadowWGSL + "\n" +
		spotShadowWGSL + "\n" +
		pointShadowWGSL + "\n" +
		sceneTonemapWGSL + "\n" +
		render3d.TerrainMaterialBindingsWGSL + "\n" +
		render3d.TerrainVertexStageWGSL
}

const (
	terrainLitFragmentTailWGSL = `	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	if (scene_env.params.z > 0.5) {
		let dv = scene_dir_shadow(in.world_pos, geom_n);
		dir_vis = vec3<f32>(dv, dv, dv);
	}
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow_atlas(in.world_pos, geom_n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, geom_n);
	}
	let ao = textureSampleLevel(ssao_tex, ssao_samp, in.clip_pos.xy * scene_env.viewport.xy, 0.0).r;
	let lit = shade_pbr_clustered_layered_shadows_ao(in.world_pos, n, view_dir, blend_albedo, blend_metallic, blend_roughness, dir_vis, pt_vis, spot_vis, in.clip_pos, 1u, ao);
	let fogged = apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog);
	let display = scene_tonemap_srgb(fogged, scene_env.params.x, scene_env.params.y);
	return vec4<f32>(display, 1.0);
}
`
	terrainLinearFragmentTailWGSL = `	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	if (scene_env.params.z > 0.5) {
		let dv = scene_dir_shadow(in.world_pos, geom_n);
		dir_vis = vec3<f32>(dv, dv, dv);
	}
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow_atlas(in.world_pos, geom_n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(in.world_pos, geom_n);
	}
	let ao = textureSampleLevel(ssao_tex, ssao_samp, in.clip_pos.xy * scene_env.viewport.xy, 0.0).r;
	let lit = shade_pbr_clustered_layered_shadows_ao(in.world_pos, n, view_dir, blend_albedo, blend_metallic, blend_roughness, dir_vis, pt_vis, spot_vis, in.clip_pos, 1u, ao);
	let fogged = apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog);
	return vec4<f32>(fogged, 1.0);
}
`
	terrainUnlitFragmentTailWGSL = `	return vec4<f32>(linear_to_srgb(blend_albedo), 1.0);
}
`
	terrainDepthFragmentTailWGSL = `	return aux_depth(in.world_pos);
}
`
	// terrainNormalFragmentTailWGSL writes the geometric normal, as the part shaders do, not the splat layers' normal-mapped one.
	terrainNormalFragmentTailWGSL = `	return aux_normal(geom_n);
}
`
	terrainObjectIDFragmentTailWGSL = `	return aux_object_id(terrain_object.x);
}
`
	// terrainObjectIDBindingsWGSL declares the per-terrain uniform the ShadingObjectID terrain pipeline reads its object's objectIDHash from, at group 3, which the other terrain pipelines leave unused.
	terrainObjectIDBindingsWGSL = `
@group(3) @binding(0) var<uniform> terrain_object: vec4<u32>;
`
)

// terrainObjectIDGroup is the bind group index of terrainObjectIDBindingsWGSL.
const terrainObjectIDGroup = 3

var (
	terrainPreludeOnce [2]sync.Once
	terrainPreludeVal  [2]string
	foliagePreludeOnce [2]sync.Once
	foliagePreludeVal  [2]string
)

func terrainShaderPreludeWGSL(fallback bool) string {
	idx := 0
	if fallback {
		idx = 1
	}
	terrainPreludeOnce[idx].Do(func() {
		terrainPreludeVal[idx] = buildTerrainShaderPreludeWGSL(fallback)
	})
	return terrainPreludeVal[idx]
}

func terrainShaderWGSLFor(s Shading, fallback, linearOutput bool) (src, suffix string) {
	prelude := terrainShaderPreludeWGSL(fallback)
	switch s {
	case ShadingLit:
		tail := terrainLitFragmentTailWGSL
		if linearOutput {
			tail = terrainLinearFragmentTailWGSL
		}
		src = prelude + render3d.TerrainFragmentBlendWGSL + tail
		switch {
		case fallback && linearOutput:
			suffix = ".fallback.linear"
		case fallback:
			suffix = ".fallback"
		case linearOutput:
			suffix = ".linear"
		}
		return src, suffix
	case ShadingUnlit:
		src = prelude + render3d.TerrainFragmentBlendWGSL + terrainUnlitFragmentTailWGSL
	case ShadingDepth:
		src = prelude + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainDepthFragmentTailWGSL
	case ShadingNormal:
		src = prelude + auxHelpersWGSL + render3d.TerrainFragmentBlendWGSL + terrainNormalFragmentTailWGSL
	case ShadingObjectID:
		src = prelude + auxHelpersWGSL + terrainObjectIDBindingsWGSL + render3d.TerrainFragmentBlendWGSL + terrainObjectIDFragmentTailWGSL
	}
	if fallback {
		return src, ".fallback." + s.String()
	}
	return src, "." + s.String()
}

func buildFoliageShaderPreludeWGSL(fallback bool) string {
	probeIBLWGSL := rebindProbeIBLDrawGroup(render3d.ProbeIBLWGSLForGroup(render3d.PBRDrawGroup))
	dirShadowWGSL := sceneDirShadowWGSL()
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowAtlasWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}

	return render3d.CameraWGSL +
		render3d.LightWGSL + "\n" +
		localLightsWGSL + "\n" +
		render3d.FogWGSL + "\n" +
		render3d.FogCameraWGSL + "\n" +
		sceneEnvDeclWGSL + "\n" +
		probeIBLWGSL + "\n" +
		dirShadowWGSL + "\n" +
		spotShadowWGSL + "\n" +
		pointShadowWGSL + "\n" +
		sceneTonemapWGSL + `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
@group(3) @binding(0) var base_tex: texture_2d<f32>;
@group(3) @binding(1) var base_samp: sampler;
@group(3) @binding(2) var mr_tex: texture_2d<f32>;
@group(3) @binding(3) var mr_samp: sampler;
@group(3) @binding(4) var occlusion_tex: texture_2d<f32>;
@group(3) @binding(5) var occlusion_samp: sampler;
@group(3) @binding(6) var emissive_tex: texture_2d<f32>;
@group(3) @binding(7) var emissive_samp: sampler;
` + uvTransformWGSL + foliageAnimWGSLAt(render3d.PBRDrawGroup) + `
struct FoliageVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
	@location(5) inst_fade: f32,
	@location(6) color: vec4<f32>,
}

// instance_color_linear decodes an instance color, whose red, green and blue the renderer stores sRGB encoded in 8 bits (instance colors and white for foliage), back to linear light.
fn instance_color_linear(c: vec4<f32>) -> vec4<f32> {
	let lo = c.rgb / 12.92;
	let hi = pow((c.rgb + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4));
	return vec4<f32>(select(hi, lo, c.rgb <= vec3<f32>(0.04045)), c.a);
}

@vertex
fn vs_main(in: FoliageVertexIn) -> VertexOut {
	var out: VertexOut;
	let world = foliage_deform_world(in.pos, in.inst_m0, in.inst_m1, in.inst_m2, in.inst_m3, in.inst_custom);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	let nx = cross(in.inst_m1.xyz, in.inst_m2.xyz);
	let ny = cross(in.inst_m2.xyz, in.inst_m0.xyz);
	let nz = cross(in.inst_m0.xyz, in.inst_m1.xyz);
	let det_sign = select(1.0, -1.0, dot(in.inst_m0.xyz, nx) < 0.0);
	out.world_normal = (nx * in.normal.x + ny * in.normal.y + nz * in.normal.z) * det_sign;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	out.inst_fade = clamp(in.inst_custom.x, 0.0, 1.0);
	out.color = instance_color_linear(in.inst_color);
	return out;
}
` + triplanarWeightsWGSL + baseColorSampleWGSL + pbrMapsSampleWGSL
}

func foliageShaderPreludeWGSL(fallback bool) string {
	idx := 0
	if fallback {
		idx = 1
	}
	foliagePreludeOnce[idx].Do(func() {
		foliagePreludeVal[idx] = buildFoliageShaderPreludeWGSL(fallback)
	})
	return foliagePreludeVal[idx]
}

func foliageShadersFor(s Shading, fallback, linearOutput bool) (litSrc, litSuffix, unlitSrc, unlitSuffix string) {
	prelude := foliageShaderPreludeWGSL(fallback)
	if s != ShadingLit {
		var body string
		switch s {
		case ShadingUnlit:
			body = unlitFragmentBodyWGSL
		case ShadingDepth:
			body = depthFragmentBodyWGSL
		case ShadingNormal:
			body = normalFragmentBodyWGSL
		case ShadingObjectID:
			body = objectIDFragmentBodyWGSL
		}
		litSrc = prelude + withFoliageFadeWGSL(coloredBaseExpr(body, true))
		if fallback {
			litSuffix = ".fallback." + s.String()
		} else {
			litSuffix = "." + s.String()
		}
		return litSrc, litSuffix, litSrc, litSuffix
	}
	tail := litFragmentTailWGSL
	if linearOutput {
		tail = linearFragmentTailWGSL
	}
	litSrc = prelude + withFoliageFadeWGSL(coloredBaseExpr(litFragmentBodyWGSL, true)) + tail
	unlitSrc = prelude + withFoliageFadeWGSL(coloredBaseExpr(materialUnlitFragmentBodyWGSL, true)) + tail
	switch {
	case fallback && linearOutput:
		litSuffix, unlitSuffix = ".fallback.linear", ".fallback.linear.mat_unlit"
	case fallback:
		litSuffix, unlitSuffix = ".fallback", ".fallback.mat_unlit"
	case linearOutput:
		litSuffix, unlitSuffix = ".linear", ".linear.mat_unlit"
	default:
		litSuffix, unlitSuffix = "", ".mat_unlit"
	}
	return litSrc, litSuffix, unlitSrc, unlitSuffix
}

type gpuTerrainChunk struct {
	rev  uint64
	mesh *render3d.GPUMesh
}

type gpuFoliagePart struct {
	src             FoliagePart
	meshSlot        uint32
	matSlot         uint32
	hasMesh         bool
	hasMat          bool
	pipelineID      uint32
	draw            partDraw
	animBuf         *gpu.Buffer
	layerMaxY       float32
	localYRow       math3d.Vec4
	hasFading       bool
	shadowHasFading bool
	instBuf         *render3d.InstanceBuffer
	count           uint32
	shadowCount     uint32
}

type gpuTerrainFoliage struct {
	src      *TerrainFoliage
	parts    []gpuFoliagePart
	impostor gpuFoliageImpostor
}

type gpuTerrain struct {
	src           *Terrain
	lod           *world3d.TerrainLOD
	gpuMat        *render3d.GPUTerrainMaterial
	worldMat      math3d.Mat4
	splatRev      uint64
	uniformRev    uint64
	chunks        map[world3d.ChunkCoord]gpuTerrainChunk
	visibleChunks []*render3d.GPUMesh
	foliage       []gpuTerrainFoliage
	impostor      gpuTerrainImpostorState
	// idBuf and idGroup hold the terrain's objectIDHash at terrainObjectIDGroup, made with the ShadingObjectID terrain pipeline.
	idBuf   *gpu.Buffer
	idGroup *gpu.BindGroup

	basePosInit     bool
	basePos         world3d.WorldPos64
	lastNodePos     math3d.Vec3
	pendingShiftTol float32
}

func (r *Renderer) hasFoliage() bool {
	for _, t := range r.built.TerrainList {
		if t != nil && len(t.Foliage) > 0 {
			return true
		}
	}
	return false
}

// hasTransparentFoliage reports whether Prepare planned alpha-blended terrain foliage or instanced drawable parts, which drawFoliage records in the transparent pass.
func (r *Renderer) hasTransparentFoliage() bool {
	if r.hasInstanced(true) {
		return true
	}
	for i := range r.terrains {
		for j := range r.terrains[i].foliage {
			for k := range r.terrains[i].foliage[j].parts {
				p := &r.terrains[i].foliage[j].parts[k]
				if p.count > 0 && p.src.Material.AlphaMode == render3d.AlphaBlend {
					return true
				}
			}
		}
	}
	return false
}

func (r *Renderer) setupTerrains(label string, opts RendererOptions) error {
	if len(r.built.TerrainList) == 0 {
		return nil
	}
	var err error
	if r.terrainLayout, err = render3d.TerrainMaterialBindGroupLayout(nil, r.dev); err != nil {
		return fmt.Errorf("scenemodel: terrain layout: %w", err)
	}
	if r.hasFoliage() {
		if err := r.ensureFoliageDrawLayout(); err != nil {
			return err
		}
	}
	var zeroProbe render3d.ProbeIBLUniform
	zeroProbe.Encode(r.probeScratch[:])
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil {
		skyTex = r.iblCube.Texture()
	}

	r.terrains = make([]gpuTerrain, len(r.built.TerrainList))
	for ti, t := range r.built.TerrainList {
		if t == nil {
			continue
		}
		mat := t.Material
		worldMat := math3d.Mat4Identity()
		if t.Node != nil {
			worldMat = t.Node.WorldMatrix()
		}
		mat.Model = worldMat
		gpuMat, err := render3d.NewGPUTerrainMaterial(nil, r.dev, mat, render3d.TerrainMaterialUpload{
			Label:    fmt.Sprintf("%s.terrain.%s", label, t.Object),
			Mipmaps:  true,
			Retained: opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: terrain %q material: %w", t.Object, err)
		}
		// Assign incrementally into r.terrains so r.Close() cleans up every created resource on partial failure.
		gt := &r.terrains[ti]
		*gt = gpuTerrain{
			src:        t,
			lod:        t.LOD,
			gpuMat:     gpuMat,
			worldMat:   worldMat,
			splatRev:   t.splatRev,
			uniformRev: t.uniformRev,
			chunks:     make(map[world3d.ChunkCoord]gpuTerrainChunk),
		}
		if len(t.Foliage) > 0 {
			gt.foliage = make([]gpuTerrainFoliage, len(t.Foliage))
			for fi, fl := range t.Foliage {
				if fl == nil {
					continue
				}
				gf := &gt.foliage[fi]
				*gf = gpuTerrainFoliage{
					src:   fl,
					parts: make([]gpuFoliagePart, len(fl.Parts)),
				}
				layerMaxY := foliageLayerMaxY(fl.Parts)
				for pi, fp := range fl.Parts {
					gp := &gf.parts[pi]
					gp.src = fp
					gp.pipelineID = DrawPipeline(fp.Material)

					matSlot, _, err := r.acquireMaterial(t.Object, makeMaterialResKey(r.built, fp.materialKey, fp.MaterialID, &fp.Material), &fp.Material, handleRef{}, false)
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q material: %w", t.Object, fl.Name, err)
					}
					gp.matSlot = matSlot
					gp.hasMat = true

					meshSlot, _, err := r.acquireMesh(t.Object, makeMeshResKey(r.built, fp.meshKey, fp.MeshID, false).withVertexUVSet(&fp.Part), fp.Mesh, nil, false, false, needsTangents(&fp.Material), handleRef{}, false)
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q mesh: %w", t.Object, fl.Name, err)
					}
					gp.meshSlot = meshSlot
					gp.hasMesh = true

					u := foliageDrawUniform(&fp.Part)
					u.ObjectID = objectIDHash(t.Object)
					drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.draw", label, ti, fi, pi),
						Size:     sceneDrawUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     encodeDrawUniform(&u, &fp.Material, r.drawScratch[:]),
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q draw buffer: %w", t.Object, fl.Name, err)
					}
					gp.draw.drawBuf = drawBuf
					r.residentBufferBytes += sceneDrawUniformSize

					probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.probe", label, ti, fi, pi),
						Size:     render3d.ProbeIBLUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     r.probeScratch[:],
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q probe buffer: %w", t.Object, fl.Name, err)
					}
					gp.draw.probeBuf = probeBuf
					r.residentBufferBytes += render3d.ProbeIBLUniformSize

					gp.layerMaxY = layerMaxY
					gp.localYRow = foliageLocalYRow(fp.LocalMatrix)
					var zeroLayer world3d.FoliageLayer
					if fl.Field != nil {
						zeroLayer = fl.Field.Layer
					}
					encodeFoliageAnimUniform(r.foliageAnimScratch[:], zeroLayer, gp.layerMaxY, gp.localYRow, r.foliageWind, r.foliageInteractors)
					animBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.anim", label, ti, fi, pi),
						Size:     foliageAnimUniformSize,
						Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
						Data:     r.foliageAnimScratch[:],
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q anim buffer: %w", t.Object, fl.Name, err)
					}
					gp.animBuf = animBuf
					r.residentBufferBytes += foliageAnimUniformSize

					if err := r.rebindFoliagePartDraw(gp, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q bind group: %w", t.Object, fl.Name, err)
					}
					capHint := 64
					if fl.Field != nil && fl.Field.TotalCount() > capHint {
						capHint = min(fl.Field.TotalCount(), 4096)
					}
					instBuf, err := render3d.NewInstanceBuffer(nil, r.dev, render3d.InstanceBufferOptions{
						Label:    fmt.Sprintf("%s.foliage.%d.%d.%d.inst", label, ti, fi, pi),
						Capacity: capHint,
						Retained: opts.Retained,
					})
					if err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q instance buffer: %w", t.Object, fl.Name, err)
					}
					gp.instBuf = instBuf
				}
			}
		}
	}
	return nil
}

func foliageDrawUniform(p *Part) render3d.PBRDrawUniform {
	m := &p.Material
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor:          m.BaseColor.XYZ(),
		Metallic:           m.Metallic,
		Roughness:          m.Roughness,
		Emissive:           m.Emissive,
		Clearcoat:          m.Clearcoat,
		ClearcoatRoughness: m.ClearcoatRoughness,
	})
	u.BaseColor.W = min(max(m.BaseColor.W, 0), 1)
	if m.AlphaMode == render3d.AlphaMask {
		u.PBRParams.Z = sanitizeAlphaCutoff(m.AlphaCutoff)
	}
	if m.DoubleSided {
		u.PBRParams.W = 1
	}
	if m.AlphaMode == render3d.AlphaBlend {
		u.Emissive.W = 1
	}
	u.AlphaHash = m.AlphaHash && m.AlphaMode != render3d.AlphaBlend
	u.UVTransform, u.UVRotation = materialUVTransform(m)
	u.Triplanar = m.Triplanar
	u.NoReceiveShadow = p.NoReceiveShadow || m.NoReceiveShadow
	return u
}

func (r *Renderer) createTerrainPipelines(s Shading) error {
	if len(r.built.TerrainList) == 0 {
		return nil
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix := terrainShaderWGSLFor(s, fallback, opts.LinearOutput)
	var err error
	if s == ShadingLit && r.litDecals {
		if src, err = withSceneDecalsTerrainWGSL(src); err != nil {
			return err
		}
	}
	if src, err = r.applySceneShadowWGSL(src, s == ShadingLit); err != nil {
		return err
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s terrain shader: %w", s, err)
	}
	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := []*gpu.BindGroupLayout{
		render3d.CameraGroup:          r.cam.Layout(),
		render3d.LightGroup:           r.sceneLayout,
		render3d.TerrainMaterialGroup: r.terrainLayout,
	}
	if s == ShadingObjectID {
		if err := r.ensureTerrainObjectIDGroups(); err != nil {
			return err
		}
		layouts = append(layouts, r.terrainIDLayout)
	}
	pipe, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         fmt.Sprintf("%s.terrain.pipeline%s", label, suffix),
		Layouts:       layouts,
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFormat, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
		SampleCount:   sampleCount,
		Retained:      opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: %s terrain pipeline: %w", s, err)
	}
	r.terrainPipes[s] = pipe

	if !r.hasFoliage() {
		return nil
	}
	ids := []int{0, 1, 2, 3, 4, 5, 6, 7}
	for _, t := range r.built.TerrainList {
		if t == nil {
			continue
		}
		for _, fl := range t.Foliage {
			if fl == nil {
				continue
			}
			for _, fp := range fl.Parts {
				if id := int(DrawPipeline(fp.Material)); !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	return r.ensureFoliagePipelines(s, ids...)
}

// ensureFoliagePipelines creates the instanced pipelines of shading s that terrain foliage and instanced drawables (Drawable.Instances) draw with, for each of the PipelineIDs ids that has none yet; an ID with mirroredPipeline set gets clockwise front faces, for instances whose matrices mirror their winding.
func (r *Renderer) ensureFoliagePipelines(s Shading, ids ...int) error {
	if !slices.ContainsFunc(ids, func(id int) bool { return r.foliagePipes[s][id] == nil }) {
		return nil
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	fSrc, fSuffix, fUnlitSrc, fUnlitSuffix := foliageShadersFor(s, fallback, opts.LinearOutput)
	var err error
	if fSrc, err = r.applySceneShadowWGSL(fSrc, s == ShadingLit); err != nil {
		return err
	}
	fMod, err := compileCachedWGSL(fSrc)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s foliage shader: %w", s, err)
	}
	fUnlitMod := fMod
	if s == ShadingLit {
		if fUnlitSrc, err = r.applySceneShadowWGSL(fUnlitSrc, false); err != nil {
			return err
		}
		fUnlitMod, err = compileCachedWGSL(fUnlitSrc)
		if err != nil {
			return fmt.Errorf("scenemodel: compile %s unlit-material foliage shader: %w", s, err)
		}
	}
	fLayouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	fLayouts[render3d.CameraGroup] = r.cam.Layout()
	fLayouts[render3d.LightGroup] = r.sceneLayout
	fLayouts[render3d.PBRDrawGroup] = r.foliageDrawLayout
	fLayouts[BaseColorGroup] = r.texLayout
	for _, id := range ids {
		if r.foliagePipes[s][id] != nil {
			continue
		}
		blend := id&2 != 0
		mod, pipeSuffix := fMod, fSuffix
		if id&unlitPipeline != 0 {
			mod, pipeSuffix = fUnlitMod, fUnlitSuffix
		}
		cull, depth := pipelineState(id, depthFormat)
		frontFace := gpu.FrontCCW
		if id&mirroredPipeline != 0 {
			frontFace = gpu.FrontCW
		}
		target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
		if blend {
			target.Blend = gpu.BlendAlpha()
		}
		fp, err := r.dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.foliage.pipeline.%d%s", label, id, pipeSuffix),
			Layouts:       fLayouts,
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
			DepthStencil:  depth,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   sampleCount,
			Retained:      opts.Retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: %s foliage pipeline %d: %w", s, id, err)
		}
		r.foliagePipes[s][id] = fp
	}
	return nil
}

// prepareTerrainShadows populates terrain visibleChunks and shadow-casting foliage instance buffers during view-independent frame preparation (PrepareFrame / PrepareSceneFrame / PrepareStereoFrame) so a RecordShadows call made before PrepareEye draws current frame-N terrain and foliage shadows on frame 1 and frames 2+.
func (r *Renderer) prepareTerrainShadows(cam *scene3d.Camera, writeGPU bool) error {
	if len(r.terrains) == 0 || !writeGPU {
		return nil
	}
	if cam == nil {
		fallback := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 1000)
		cam = fallback
	}
	shadowsActive := r.shading == ShadingLit && (r.dirShadowActive || r.spotShadowActive || r.ptShadowActive)
	skyTex := r.dummyCube.Texture()
	if r.iblCube != nil && r.iblCube.Valid() && r.built.Environment.IBLIntensity > 0 {
		skyTex = r.iblCube.Texture()
	}

	for ti := range r.terrains {
		gt := &r.terrains[ti]
		t := gt.src
		gt.visibleChunks = gt.visibleChunks[:0]
		clearFoliageShadows := func() {
			for fi := range gt.foliage {
				for pi := range gt.foliage[fi].parts {
					p := &gt.foliage[fi].parts[pi]
					p.shadowCount = 0
					p.shadowHasFading = false
				}
			}
		}
		if t == nil || t.Node == nil || t.LOD == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			clearFoliageShadows()
			continue
		}

		worldMat, localCamPos, localFrustum, chunks, ok := r.evalTerrainFrame(gt, t, cam)
		if !ok {
			clearFoliageShadows()
			continue
		}

		if gt.lod != t.LOD {
			for k, ch := range gt.chunks {
				if ch.mesh != nil {
					_ = ch.mesh.Close()
				}
				delete(gt.chunks, k)
			}
			gt.lod = t.LOD
		}
		if t.splatRev != gt.splatRev {
			if err := gt.gpuMat.UpdateSplatMaps(r.dev, t.Material.SplatMap0, t.Material.SplatMap1); err != nil {
				mat := t.Material
				mat.Model = worldMat
				nextMat, nerr := render3d.NewGPUTerrainMaterial(nil, r.dev, mat, render3d.TerrainMaterialUpload{
					Label:    fmt.Sprintf("%s.terrain.%s", r.label, t.Object),
					Mipmaps:  true,
					Retained: r.opts.Retained,
				})
				if nerr != nil {
					return fmt.Errorf("scenemodel: terrain %q recreate material: %w", t.Object, nerr)
				}
				_ = gt.gpuMat.Close()
				gt.gpuMat = nextMat
				gt.worldMat = worldMat
				gt.uniformRev = t.uniformRev
			}
			gt.splatRev = t.splatRev
		}
		if worldMat != gt.worldMat || t.uniformRev != gt.uniformRev {
			mat := t.Material
			mat.Model = worldMat
			if err := gt.gpuMat.UpdateUniforms(r.dev, mat); err != nil {
				return fmt.Errorf("scenemodel: terrain %q update uniforms: %w", t.Object, err)
			}
			gt.worldMat = worldMat
			gt.uniformRev = t.uniformRev
		}

		for _, ch := range chunks {
			if ch.Mesh == nil || len(ch.Mesh.Indices) == 0 {
				if cached, ok := gt.chunks[ch.Coord]; ok {
					if cached.mesh != nil {
						_ = cached.mesh.Close()
					}
					delete(gt.chunks, ch.Coord)
				}
				continue
			}
			cached, ok := gt.chunks[ch.Coord]
			if !ok || cached.rev != ch.Revision || cached.mesh == nil || !cached.mesh.Valid() {
				gm, err := render3d.UploadMesh(nil, r.dev, render3d.MeshFromTerrainMesh(*ch.Mesh), render3d.MeshUpload{
					Label:    fmt.Sprintf("%s.terrain.%s.chunk.%d.%d", r.label, t.Object, ch.Coord.X, ch.Coord.Z),
					Retained: r.opts.Retained,
				})
				if err != nil {
					return fmt.Errorf("scenemodel: terrain %q chunk (%d,%d): %w", t.Object, ch.Coord.X, ch.Coord.Z, err)
				}
				if cached.mesh != nil {
					_ = cached.mesh.Close()
				}
				cached = gpuTerrainChunk{rev: ch.Revision, mesh: gm}
				gt.chunks[ch.Coord] = cached
			}
			gt.visibleChunks = append(gt.visibleChunks, cached.mesh)
		}

		if len(gt.foliage) == 0 || !shadowsActive {
			clearFoliageShadows()
			continue
		}
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			if gf.src == nil || gf.src.Field == nil || !gf.src.Field.Layer.CastsShadows() {
				for pi := range gf.parts {
					gf.parts[pi].shadowCount = 0
					gf.parts[pi].shadowHasFading = false
				}
				continue
			}
			hasShadowPart := false
			for pi := range gf.parts {
				if gf.parts[pi].src.Material.AlphaMode != render3d.AlphaBlend && r.foliageMaterial(gf.parts[pi].matSlot) != nil {
					hasShadowPart = true
					break
				}
			}
			if !hasShadowPart {
				for pi := range gf.parts {
					gf.parts[pi].shadowCount = 0
					gf.parts[pi].shadowHasFading = false
				}
				continue
			}
			q := gf.src.Quality
			if q == (world3d.QualityProfile{}) {
				q = world3d.DefaultQualityProfile(world3d.QualityHigh)
			}
			r.foliageScratch = gf.src.Field.CollectVisible(localCamPos, localFrustum, q, r.foliageScratch[:0])
			if len(gf.src.Field.Layer.Instances) > 0 {
				r.foliageScratch = append(r.foliageScratch, gf.src.Field.Layer.ExplicitInstances(t.Heightmap)...)
			}
			r.foliageScratch = gf.src.Field.CollectOutsideFrustum(localCamPos, localFrustum, q, r.foliageScratch)
			if len(r.foliageScratch) == 0 {
				for pi := range gf.parts {
					gf.parts[pi].shadowCount = 0
					gf.parts[pi].shadowHasFading = false
				}
				continue
			}
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.src.Material.AlphaMode == render3d.AlphaBlend || r.foliageMaterial(fp.matSlot) == nil {
					fp.shadowCount = 0
					fp.shadowHasFading = false
					continue
				}
				r.foliageMatScratch = r.foliageMatScratch[:0]
				r.foliageCustomScratch = r.foliageCustomScratch[:0]
				local := fp.src.LocalMatrix
				hasLocal := local != math3d.Mat4Identity()
				hasWorld := worldMat != math3d.Mat4Identity()
				shadowHasFading := false
				for _, inst := range r.foliageScratch {
					root := inst.Transform
					if hasWorld {
						root = worldMat.Mul(root)
					}
					m := root
					if hasLocal {
						m = m.Mul(local)
					}
					r.foliageMatScratch = append(r.foliageMatScratch, m)
					fade := sanitizeFoliageFade(inst.Fade)
					if fade < 1 {
						shadowHasFading = true
					}
					phase := inst.Phase
					if !isFinite32(phase) {
						phase = 0
					}
					rootX, rootZ := root[12], root[14]
					if !isFinite32(rootX) {
						rootX = 0
					}
					if !isFinite32(rootZ) {
						rootZ = 0
					}
					r.foliageCustomScratch = append(r.foliageCustomScratch, math3d.Vec4{X: fade, Y: phase, Z: rootX, W: rootZ})
				}
				if err := fp.instBuf.Upload(r.foliageMatScratch, nil, r.foliageCustomScratch); err != nil {
					return fmt.Errorf("scenemodel: terrain %q foliage %q shadow upload: %w", t.Object, gf.src.Name, err)
				}
				fp.shadowCount = fp.instBuf.Count()
				fp.shadowHasFading = shadowHasFading
				if fp.draw.group == nil {
					if err := r.rebindFoliagePartDraw(fp, r.dummyCube.Texture(), r.dummyCube.Texture(), skyTex); err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q shadow bind: %w", t.Object, gf.src.Name, err)
					}
				}
				if fp.animBuf != nil {
					encodeFoliageAnimUniform(r.foliageAnimScratch[:], gf.src.Field.Layer, fp.layerMaxY, fp.localYRow, r.foliageWind, r.foliageInteractors)
					r.dev.WriteBuffer(fp.animBuf, 0, r.foliageAnimScratch[:])
				}
			}
		}
	}
	return nil
}

func (r *Renderer) prepareTerrains(cam *scene3d.Camera, probeSet render3d.ReflectionProbeSet, skyCube *render3d.GPUCubemap, skyTex *gpu.Texture, envIBL float32, writeGPU bool) error {
	if len(r.terrains) == 0 || !writeGPU {
		return nil
	}
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		r.beginTerrainImpostorFrame(gt)
		t := gt.src
		gt.visibleChunks = gt.visibleChunks[:0]
		clearFoliage := func() {
			for fi := range gt.foliage {
				gt.foliage[fi].impostor.instances = gt.foliage[fi].impostor.instances[:0]
				for pi := range gt.foliage[fi].parts {
					p := &gt.foliage[fi].parts[pi]
					p.count = 0
					p.shadowCount = 0
					p.hasFading = false
					p.shadowHasFading = false
				}
			}
		}
		if t == nil || t.Node == nil || t.LOD == nil || t.Heightmap == nil || !t.Node.EffectiveVisible() || !t.Node.EffectiveEnabled() {
			clearFoliage()
			continue
		}

		worldMat, localCamPos, localFrustum, chunks, ok := r.evalTerrainFrame(gt, t, cam)
		if !ok {
			clearFoliage()
			continue
		}

		// If the caller replaced t.LOD in place (for example when swapping in a
		// newly loaded heightmap), drop cached chunk meshes so restarting chunk
		// revisions never alias stale GPU buffers.
		if gt.lod != t.LOD {
			for k, ch := range gt.chunks {
				if ch.mesh != nil {
					_ = ch.mesh.Close()
				}
				delete(gt.chunks, k)
			}
			gt.lod = t.LOD
		}

		if t.splatRev != gt.splatRev {
			if err := gt.gpuMat.UpdateSplatMaps(r.dev, t.Material.SplatMap0, t.Material.SplatMap1); err != nil {
				// Splat map dimensions changed (e.g. from 1x1 default to painted map): recreate material in place.
				mat := t.Material
				mat.Model = worldMat
				nextMat, nerr := render3d.NewGPUTerrainMaterial(nil, r.dev, mat, render3d.TerrainMaterialUpload{
					Label:    fmt.Sprintf("%s.terrain.%s", r.label, t.Object),
					Mipmaps:  true,
					Retained: r.opts.Retained,
				})
				if nerr != nil {
					return fmt.Errorf("scenemodel: terrain %q recreate material: %w", t.Object, nerr)
				}
				_ = gt.gpuMat.Close()
				gt.gpuMat = nextMat
				gt.worldMat = worldMat
				gt.uniformRev = t.uniformRev
			}
			gt.splatRev = t.splatRev
		}
		if worldMat != gt.worldMat || t.uniformRev != gt.uniformRev {
			mat := t.Material
			mat.Model = worldMat
			if err := gt.gpuMat.UpdateUniforms(r.dev, mat); err != nil {
				return fmt.Errorf("scenemodel: terrain %q update uniforms: %w", t.Object, err)
			}
			gt.worldMat = worldMat
			gt.uniformRev = t.uniformRev
		}

		for _, ch := range chunks {
			if ch.Mesh == nil || len(ch.Mesh.Indices) == 0 {
				if cached, ok := gt.chunks[ch.Coord]; ok {
					if cached.mesh != nil {
						_ = cached.mesh.Close()
					}
					delete(gt.chunks, ch.Coord)
				}
				continue
			}
			cached, ok := gt.chunks[ch.Coord]
			if !ok || cached.rev != ch.Revision || cached.mesh == nil || !cached.mesh.Valid() {
				gm, err := render3d.UploadMesh(nil, r.dev, render3d.MeshFromTerrainMesh(*ch.Mesh), render3d.MeshUpload{
					Label:    fmt.Sprintf("%s.terrain.%s.chunk.%d.%d", r.label, t.Object, ch.Coord.X, ch.Coord.Z),
					Retained: r.opts.Retained,
				})
				if err != nil {
					return fmt.Errorf("scenemodel: terrain %q chunk (%d,%d): %w", t.Object, ch.Coord.X, ch.Coord.Z, err)
				}
				if cached.mesh != nil {
					_ = cached.mesh.Close()
				}
				cached = gpuTerrainChunk{rev: ch.Revision, mesh: gm}
				gt.chunks[ch.Coord] = cached
			}
			gt.visibleChunks = append(gt.visibleChunks, cached.mesh)
		}

		if len(gt.foliage) == 0 {
			continue
		}
		worldCenter := worldMat.TransformPoint(t.Heightmap.Bounds().Center())
		blend := render3d.ProbeBlendResult{SkyWeight: 1}
		var sh render3d.IrradianceSH
		hasLPG := false
		if !r.opts.DisableProbes {
			if len(probeSet.Probes) > 0 {
				blend = probeSet.SelectReflectionProbes(worldCenter)
			}
			sh, hasLPG = r.built.SampleLightProbes(worldCenter)
		}
		if !hasLPG {
			sh = r.rotatedEnvSH(envIBL)
		}
		pu := render3d.NewProbeIBLUniform(sh, blend, skyCube, 1)
		pu.SkyWeight *= envIBL
		pu.SkyRotation = r.EnvironmentRotation()
		if !hasLPG && envIBL <= 0 && pu.Probe0Weight <= 0 && pu.Probe1Weight <= 0 {
			pu.Intensity = 0
		}
		tex0 := r.dummyCube.Texture()
		if blend.Primary != nil && blend.Primary.GPUCubemap != nil && blend.Primary.GPUCubemap.Valid() && pu.Probe0Weight > 0 {
			tex0 = blend.Primary.GPUCubemap.Texture()
		}
		tex1 := r.dummyCube.Texture()
		if blend.Secondary != nil && blend.Secondary.GPUCubemap != nil && blend.Secondary.GPUCubemap.Valid() && pu.Probe1Weight > 0 {
			tex1 = blend.Secondary.GPUCubemap.Texture()
		}
		pu.Encode(r.probeScratch[:])

		shadowsActive := r.shading == ShadingLit && (r.dirShadowActive || r.spotShadowActive || r.ptShadowActive)
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			gf.impostor.instances = gf.impostor.instances[:0]
			if gf.src == nil || gf.src.Field == nil {
				if r.frameEyeIndex == 0 {
					_ = gf.impostor.closeAtlas()
				}
				for pi := range gf.parts {
					p := &gf.parts[pi]
					p.count = 0
					p.shadowCount = 0
					p.hasFading = false
					p.shadowHasFading = false
				}
				continue
			}
			q := gf.src.Quality
			if q == (world3d.QualityProfile{}) {
				q = world3d.DefaultQualityProfile(world3d.QualityHigh)
			}
			layerHasImpostor := gf.src.ImpostorAtlas != nil && gf.src.Field.Layer.HasImpostor()
			if !layerHasImpostor && r.frameEyeIndex == 0 {
				_ = gf.impostor.closeAtlas()
			}
			useImpostor := layerHasImpostor && (r.shading == ShadingLit || r.shading == ShadingUnlit)
			if useImpostor {
				r.foliageScratch, gf.impostor.scratch = gf.src.Field.CollectVisibleTiers(localCamPos, localFrustum, q, r.foliageScratch[:0], gf.impostor.scratch[:0])
				if len(gf.impostor.scratch) > 0 {
					if _, err := r.syncFoliageImpostorAtlas(gt, gf, ti, fi); err != nil {
						return fmt.Errorf("scenemodel: terrain %q foliage %q impostor: %w", t.Object, gf.src.Name, err)
					}
					gf.impostor.instances = BuildImpostorInstancesFromFoliage(worldMat, gf.impostor.scratch, gf.impostor.instances[:0])
					gf.impostor.drawParams = r.impostorDrawParamsFor(cam)
				}
			} else {
				r.foliageScratch = gf.src.Field.CollectVisible(localCamPos, localFrustum, q, r.foliageScratch[:0])
			}
			if len(gf.src.Field.Layer.Instances) > 0 {
				r.foliageScratch = append(r.foliageScratch, gf.src.Field.Layer.ExplicitInstances(t.Heightmap)...)
			}
			visCount := len(r.foliageScratch)

			wantLayerShadow := shadowsActive && gf.src.Field.Layer.CastsShadows()
			if wantLayerShadow {
				hasShadowPart := false
				for pi := range gf.parts {
					if gf.parts[pi].src.Material.AlphaMode != render3d.AlphaBlend && r.foliageMaterial(gf.parts[pi].matSlot) != nil {
						hasShadowPart = true
						break
					}
				}
				if hasShadowPart {
					r.foliageScratch = gf.src.Field.CollectOutsideFrustum(localCamPos, localFrustum, q, r.foliageScratch)
				} else {
					wantLayerShadow = false
				}
			}

			if len(r.foliageScratch) == 0 {
				for pi := range gf.parts {
					p := &gf.parts[pi]
					p.count = 0
					p.shadowCount = 0
					p.hasFading = false
					p.shadowHasFading = false
				}
				continue
			}
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				partShadow := wantLayerShadow && fp.src.Material.AlphaMode != render3d.AlphaBlend && r.foliageMaterial(fp.matSlot) != nil
				uploadCount := visCount
				if partShadow {
					uploadCount = len(r.foliageScratch)
				}
				if uploadCount == 0 {
					fp.count = 0
					fp.shadowCount = 0
					fp.hasFading = false
					fp.shadowHasFading = false
					continue
				}
				r.foliageMatScratch = r.foliageMatScratch[:0]
				r.foliageCustomScratch = r.foliageCustomScratch[:0]
				local := fp.src.LocalMatrix
				hasLocal := local != math3d.Mat4Identity()
				hasWorld := worldMat != math3d.Mat4Identity()
				hasFading := false
				shadowHasFading := false
				for idx, inst := range r.foliageScratch[:uploadCount] {
					root := inst.Transform
					if hasWorld {
						root = worldMat.Mul(root)
					}
					m := root
					if hasLocal {
						m = m.Mul(local)
					}
					r.foliageMatScratch = append(r.foliageMatScratch, m)
					fade := sanitizeFoliageFade(inst.Fade)
					if fade < 1 {
						shadowHasFading = true
						if idx < visCount {
							hasFading = true
						}
					}
					phase := inst.Phase
					if !isFinite32(phase) {
						phase = 0
					}
					rootX, rootZ := root[12], root[14]
					if !isFinite32(rootX) {
						rootX = 0
					}
					if !isFinite32(rootZ) {
						rootZ = 0
					}
					r.foliageCustomScratch = append(r.foliageCustomScratch, math3d.Vec4{X: fade, Y: phase, Z: rootX, W: rootZ})
				}
				if err := fp.instBuf.Upload(r.foliageMatScratch, nil, r.foliageCustomScratch); err != nil {
					return fmt.Errorf("scenemodel: terrain %q foliage %q upload: %w", t.Object, gf.src.Name, err)
				}
				fp.count = uint32(visCount)
				if partShadow {
					fp.shadowCount = fp.instBuf.Count()
				} else {
					fp.shadowCount = 0
				}
				fp.hasFading = hasFading
				fp.shadowHasFading = shadowHasFading
				if err := r.rebindFoliagePartDraw(fp, tex0, tex1, skyTex); err != nil {
					return fmt.Errorf("scenemodel: terrain %q foliage %q bind probes: %w", t.Object, gf.src.Name, err)
				}
				r.dev.WriteBuffer(fp.draw.probeBuf, 0, r.probeScratch[:])
				if fp.animBuf != nil {
					encodeFoliageAnimUniform(r.foliageAnimScratch[:], gf.src.Field.Layer, fp.layerMaxY, fp.localYRow, r.foliageWind, r.foliageInteractors)
					r.dev.WriteBuffer(fp.animBuf, 0, r.foliageAnimScratch[:])
				}
			}
		}
		r.gcTerrainImpostorRenderer(gt)
	}
	return nil
}

func (r *Renderer) drawTerrainsOpaque(pass *gpu.RenderPass) {
	if len(r.terrains) == 0 {
		return
	}
	pipe := r.terrainPipes[r.shading]
	if pipe != nil {
		boundHeader := false
		for ti := range r.terrains {
			gt := &r.terrains[ti]
			if len(gt.visibleChunks) == 0 || !gt.gpuMat.Valid() {
				continue
			}
			if !boundHeader {
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
				pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
				boundHeader = true
			}
			gt.gpuMat.Bind(pass)
			if r.shading == ShadingObjectID {
				pass.SetBindGroup(terrainObjectIDGroup, gt.idGroup)
			}
			for _, chMesh := range gt.visibleChunks {
				chMesh.Draw(pass)
			}
		}
	}
	r.drawTerrainFoliage(pass, false)
	r.drawTerrainImpostors(pass)
}

// drawFoliage records the alpha-blended (transparent) or the other terrain foliage and instanced drawable parts.
func (r *Renderer) drawFoliage(pass *gpu.RenderPass, transparent bool) {
	r.drawTerrainFoliage(pass, transparent)
	if transparent {
		r.drawInstanced(pass, true)
	}
}

func (r *Renderer) drawTerrainFoliage(pass *gpu.RenderPass, transparent bool) {
	if len(r.terrains) == 0 || r.foliagePipes[r.shading][0] == nil {
		return
	}
	boundHeader := false
	currentPipe := -1
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.count == 0 {
					continue
				}
				isBlend := fp.src.Material.AlphaMode == render3d.AlphaBlend
				if isBlend != transparent {
					continue
				}
				mat := r.foliageMaterial(fp.matSlot)
				if mat == nil || int(fp.meshSlot) >= len(r.meshes) {
					continue
				}
				mesh := r.meshes[fp.meshSlot]
				if mesh == nil || mesh.gpu == nil {
					continue
				}
				if !boundHeader {
					pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
					pass.SetBindGroup(render3d.LightGroup, r.sceneGroup)
					boundHeader = true
				}
				if int(fp.pipelineID) != currentPipe {
					currentPipe = int(fp.pipelineID)
					pass.SetPipeline(r.foliagePipes[r.shading][currentPipe])
				}
				pass.SetBindGroup(render3d.PBRDrawGroup, fp.draw.group)
				pass.SetBindGroup(BaseColorGroup, mat.group)
				mesh.gpu.DrawInstanced(pass, fp.instBuf, 0, fp.count)
			}
		}
	}
}

func (r *Renderer) closeTerrains() error {
	var err error
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		for _, ch := range gt.chunks {
			if ch.mesh != nil {
				err = errors.Join(err, ch.mesh.Close())
			}
		}
		if gt.gpuMat != nil {
			err = errors.Join(err, gt.gpuMat.Close())
		}
		if gt.idGroup != nil {
			err = errors.Join(err, gt.idGroup.Close())
		}
		if gt.idBuf != nil {
			err = errors.Join(err, gt.idBuf.Close())
		}
		for fi := range gt.foliage {
			for pi := range gt.foliage[fi].parts {
				fp := &gt.foliage[fi].parts[pi]
				if fp.instBuf != nil {
					err = errors.Join(err, fp.instBuf.Close())
				}
				if fp.draw.group != nil {
					err = errors.Join(err, fp.draw.group.Close())
				}
				if fp.draw.drawBuf != nil {
					err = errors.Join(err, fp.draw.drawBuf.Close())
					if r.residentBufferBytes >= sceneDrawUniformSize {
						r.residentBufferBytes -= sceneDrawUniformSize
					} else {
						r.residentBufferBytes = 0
					}
				}
				if fp.draw.probeBuf != nil {
					err = errors.Join(err, fp.draw.probeBuf.Close())
					fp.draw.probeBuf = nil
					if r.residentBufferBytes >= render3d.ProbeIBLUniformSize {
						r.residentBufferBytes -= render3d.ProbeIBLUniformSize
					} else {
						r.residentBufferBytes = 0
					}
				}
				if fp.animBuf != nil {
					err = errors.Join(err, fp.animBuf.Close())
					fp.animBuf = nil
					if r.residentBufferBytes >= foliageAnimUniformSize {
						r.residentBufferBytes -= foliageAnimUniformSize
					} else {
						r.residentBufferBytes = 0
					}
				}
				if fp.instBuf != nil {
					fp.instBuf = nil
				}
				fp.draw.group = nil
				fp.draw.drawBuf = nil
				if fp.hasMesh {
					r.releaseMesh(fp.meshSlot, false)
					fp.hasMesh = false
				}
				if fp.hasMat {
					r.releaseMaterial(fp.matSlot)
					fp.hasMat = false
				}
			}
		}
		err = errors.Join(err, r.closeTerrainImpostors(gt))
	}
	for i, p := range r.terrainPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.terrainPipes[i] = nil
		}
	}
	for s, set := range r.foliagePipes {
		for id, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
				r.foliagePipes[s][id] = nil
			}
		}
	}
	for i, p := range r.foliageShadowPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.foliageShadowPipes[i] = nil
		}
	}
	for i, p := range r.foliageShadowMaskPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.foliageShadowMaskPipes[i] = nil
		}
	}
	if r.foliageShadowVPGroup != nil {
		err = errors.Join(err, r.foliageShadowVPGroup.Close())
		r.foliageShadowVPGroup = nil
	}
	if r.foliageShadowVPBuf != nil {
		sz := r.foliageShadowVPBuf.Size()
		err = errors.Join(err, r.foliageShadowVPBuf.Close())
		r.foliageShadowVPBuf = nil
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
	}
	if r.foliageShadowVPLayout != nil {
		err = errors.Join(err, r.foliageShadowVPLayout.Close())
		r.foliageShadowVPLayout = nil
	}
	if r.foliageDrawLayout != nil {
		err = errors.Join(err, r.foliageDrawLayout.Close())
		r.foliageDrawLayout = nil
	}
	if r.terrainLayout != nil {
		err = errors.Join(err, r.terrainLayout.Close())
		r.terrainLayout = nil
	}
	if r.terrainIDLayout != nil {
		err = errors.Join(err, r.terrainIDLayout.Close())
		r.terrainIDLayout = nil
	}
	return err
}

// SetFoliageWind sets the global runtime wind parameters and simulation clock
// applied to instanced terrain foliage during subsequent Prepare / PrepareScene
// calls. Non-finite or negative numeric values are sanitized safely.
func (r *Renderer) SetFoliageWind(wind FoliageWind) {
	if r == nil {
		return
	}
	r.foliageWind = sanitizeFoliageWind(wind)
}

// FoliageWind returns the currently configured global runtime foliage wind.
func (r *Renderer) FoliageWind() FoliageWind {
	if r == nil {
		return FoliageWind{}
	}
	return r.foliageWind
}

// SetFoliageInteractors sets the active world-space actor spheres and capsules
// that radially bend nearby terrain foliage during subsequent Prepare /
// PrepareScene calls. Up to [MaxFoliageInteractors] valid finite interactors
// with positive strength are retained; non-finite or non-positive entries are
// ignored.
func (r *Renderer) SetFoliageInteractors(interactors []FoliageInteractor) {
	if r == nil {
		return
	}
	r.foliageInteractors = r.foliageInteractors[:0]
	for _, it := range interactors {
		if len(r.foliageInteractors) >= MaxFoliageInteractors {
			break
		}
		san, ok := sanitizeFoliageInteractor(it)
		if !ok {
			continue
		}
		r.foliageInteractors = append(r.foliageInteractors, san)
	}
}

// FoliageInteractors returns a copy of the active runtime foliage interactors.
func (r *Renderer) FoliageInteractors() []FoliageInteractor {
	if r == nil || len(r.foliageInteractors) == 0 {
		return nil
	}
	out := make([]FoliageInteractor, len(r.foliageInteractors))
	copy(out, r.foliageInteractors)
	return out
}

func sanitizeFoliageWind(w FoliageWind) FoliageWind {
	if !isFinite32(w.Time) {
		w.Time = 0
	}
	if !isFinite32(w.Direction.X) || !isFinite32(w.Direction.Y) {
		w.Direction = math3d.Vec2{}
	}
	w.Speed = sanitizeNonNeg32(w.Speed)
	w.Strength = sanitizeNonNeg32(w.Strength)
	w.GustFrequency = sanitizeNonNeg32(w.GustFrequency)
	w.GustScale = sanitizeNonNeg32(w.GustScale)
	w.GustStrength = sanitizeNonNeg32(w.GustStrength)
	return w
}

func sanitizeFoliageInteractor(it FoliageInteractor) (FoliageInteractor, bool) {
	if !isFinite32(it.Position.X) || !isFinite32(it.Position.Y) || !isFinite32(it.Position.Z) {
		return FoliageInteractor{}, false
	}
	if it.Capsule {
		if !isFinite32(it.EndPosition.X) || !isFinite32(it.EndPosition.Y) || !isFinite32(it.EndPosition.Z) {
			return FoliageInteractor{}, false
		}
	} else {
		it.EndPosition = it.Position
	}
	it.Radius = sanitizeNonNeg32(it.Radius)
	it.Strength = sanitizeNonNeg32(it.Strength)
	if it.Strength <= 0 {
		return FoliageInteractor{}, false
	}
	return it, true
}

func sanitizeNonNeg32(v float32) float32 {
	if !isFinite32(v) || v < 0 {
		return 0
	}
	return v
}

func sanitizeFoliageFade(v float32) float32 {
	if !isFinite32(v) {
		return 1
	}
	return math3d.Clamp(v, 0, 1)
}

// foliageMaterial returns the standard material for a foliage part, or nil when
// the slot is invalid or uses a custom shader (foliage has no custom shader
// pipeline, so main, SSAO depth prepass, and shadow passes skip it uniformly).
func (r *Renderer) foliageMaterial(matSlot uint32) *sharedMaterial {
	if int(matSlot) >= len(r.materials) {
		return nil
	}
	mat := r.materials[matSlot]
	if mat == nil || mat.group == nil || mat.custom != nil {
		return nil
	}
	return mat
}

func aabbFinite(b math3d.AABB) bool {
	return isFinite32(b.Min.X) && isFinite32(b.Min.Y) && isFinite32(b.Min.Z) &&
		isFinite32(b.Max.X) && isFinite32(b.Max.Y) && isFinite32(b.Max.Z)
}

func foliageSwayPad(layer world3d.FoliageLayer, global FoliageWind) float32 {
	pick := func(layerVal, globalVal float32) float32 {
		lv := sanitizeNonNeg32(layerVal)
		gv := sanitizeNonNeg32(globalVal)
		if global.Override {
			return gv
		}
		if lv > 0 {
			return lv
		}
		return gv
	}
	strength := pick(layer.Wind.Strength, global.Strength)
	gustStrength := pick(layer.Wind.GustStrength, global.GustStrength)
	// Account for primary sway, perpendicular flutter (0.25x), and peak gust displacement.
	pad := strength*1.25 + gustStrength
	if !isFinite32(pad) || pad < 0 {
		return 0
	}
	return pad
}

func foliageLayerMaxY(parts []FoliagePart) float32 {
	var maxY float32
	for _, fp := range parts {
		b := fp.Mesh.Bounds()
		if b.Empty() {
			continue
		}
		if mat4Finite(fp.LocalMatrix) && fp.LocalMatrix != math3d.Mat4Identity() {
			b = b.Transform(fp.LocalMatrix)
		}
		if isFinite32(b.Max.Y) && b.Max.Y > maxY {
			maxY = b.Max.Y
		}
	}
	if maxY > 1e-4 {
		return maxY
	}
	return 1
}

// foliageLocalYRow returns row 1 of column-major localMat so dot(vec4(localPos, 1), row)
// yields the vertex height in instance-local +Y space regardless of node rotation/scale/translation.
func foliageLocalYRow(localMat math3d.Mat4) math3d.Vec4 {
	if !mat4Finite(localMat) {
		return math3d.Vec4{Y: 1}
	}
	return math3d.Vec4{X: localMat[1], Y: localMat[5], Z: localMat[9], W: localMat[13]}
}

func normalizeWindDir(d math3d.Vec2) (x, z float32, ok bool) {
	if !isFinite32(d.X) || !isFinite32(d.Y) {
		return 0, 0, false
	}
	mag := math.Hypot(float64(d.X), float64(d.Y))
	if math.IsNaN(mag) || math.IsInf(mag, 0) || mag <= 1e-6 {
		return 0, 0, false
	}
	return float32(float64(d.X) / mag), float32(float64(d.Y) / mag), true
}

func encodeFoliageAnimUniform(dst []byte, layer world3d.FoliageLayer, layerMaxY float32, localYRow math3d.Vec4, global FoliageWind, interactors []FoliageInteractor) {
	clear(dst[:foliageAnimUniformSize])

	// Resolve horizontal wind direction in float64 (defaults to +X).
	dirX, dirZ := float32(1), float32(0)
	lx, lz, hasLayerDir := normalizeWindDir(layer.Wind.Direction)
	if hasLayerDir {
		dirX, dirZ = lx, lz
	}
	if gx, gz, hasGlobalDir := normalizeWindDir(global.Direction); hasGlobalDir && (global.Override || !hasLayerDir) {
		dirX, dirZ = gx, gz
	}

	pick := func(layerVal, globalVal float32) float32 {
		lv := sanitizeNonNeg32(layerVal)
		gv := sanitizeNonNeg32(globalVal)
		if global.Override {
			return gv
		}
		if lv > 0 {
			return lv
		}
		return gv
	}

	t := global.Time
	if !isFinite32(t) {
		t = 0
	}
	speed := pick(layer.Wind.Speed, global.Speed)
	strength := pick(layer.Wind.Strength, global.Strength)
	gustFreq := pick(layer.Wind.GustFrequency, global.GustFrequency)
	gustScale := pick(layer.Wind.GustScale, global.GustScale)
	gustStrength := pick(layer.Wind.GustStrength, global.GustStrength)

	if strength > 0 && speed == 0 {
		speed = 2.0
	}
	if gustStrength > 0 {
		if gustFreq == 0 {
			gustFreq = 1.5
		}
		if gustScale == 0 {
			gustScale = 0.25
		}
	}

	maxH := sanitizeNonNeg32(layer.Wind.MaxHeight)
	if maxH <= 1e-4 {
		maxH = layerMaxY
	}
	if maxH <= 1e-4 {
		maxH = 1
	}
	invMaxH := 1 / maxH

	heightExp := sanitizeNonNeg32(layer.Wind.HeightExponent)
	if heightExp <= 1e-4 {
		heightExp = 2.0
	}

	bendRadiusOff := sanitizeNonNeg32(layer.InteractiveBend.Radius)
	stiffness := sanitizeNonNeg32(layer.InteractiveBend.Stiffness)
	if stiffness > 1 {
		stiffness = 1
	}
	bendStrength := sanitizeNonNeg32(layer.InteractiveBend.Strength)
	if bendStrength == 0 {
		bendStrength = 1
	}
	bendCompliance := (1 - stiffness) * bendStrength

	count := 0
	if bendCompliance > 0 {
		for _, it := range interactors {
			if count >= MaxFoliageInteractors {
				break
			}
			san, ok := sanitizeFoliageInteractor(it)
			if !ok {
				continue
			}
			if san.Radius+bendRadiusOff <= 1e-4 {
				continue
			}
			aOff := 80 + count*16
			bOff := 80 + MaxFoliageInteractors*16 + count*16
			putF32Vec4(dst[aOff:], san.Position.X, san.Position.Y, san.Position.Z, san.Radius)
			putF32Vec4(dst[bOff:], san.EndPosition.X, san.EndPosition.Y, san.EndPosition.Z, san.Strength)
			count++
		}
	}

	putF32Vec4(dst[0:], dirX, dirZ, t, speed)
	putF32Vec4(dst[16:], strength, gustStrength, gustFreq, gustScale)
	putF32Vec4(dst[32:], invMaxH, heightExp, bendRadiusOff, bendCompliance)
	putF32Vec4(dst[48:], float32(count), 0, 0, 0)
	putF32Vec4(dst[64:], localYRow.X, localYRow.Y, localYRow.Z, localYRow.W)
}

func putF32Vec4(dst []byte, x, y, z, w float32) {
	binary.LittleEndian.PutUint32(dst[0:4], math.Float32bits(x))
	binary.LittleEndian.PutUint32(dst[4:8], math.Float32bits(y))
	binary.LittleEndian.PutUint32(dst[8:12], math.Float32bits(z))
	binary.LittleEndian.PutUint32(dst[12:16], math.Float32bits(w))
}

// ensureFoliageDrawLayout creates foliageDrawLayout, the PBR draw layout plus binding 6 (FoliageAnimUniform), which terrain foliage and instanced drawables (Drawable.Instances) bind, unless it exists.
func (r *Renderer) ensureFoliageDrawLayout() error {
	if r.foliageDrawLayout != nil {
		return nil
	}
	layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: r.label + ".foliage.draw",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			{Binding: 6, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		return fmt.Errorf("scenemodel: foliage draw layout: %w", err)
	}
	r.foliageDrawLayout = layout
	return nil
}

func (r *Renderer) rebindFoliagePartDraw(gp *gpuFoliagePart, tex0, tex1, texSky *gpu.Texture) error {
	return r.rebindFoliageDraw(&gp.draw, gp.animBuf, tex0, tex1, texSky)
}

// rebindFoliageDraw points pd's foliageDrawLayout bind group at the probe textures and animBuf, the FoliageAnimUniform, recreating it only when a texture changed.
func (r *Renderer) rebindFoliageDraw(pd *partDraw, animBuf *gpu.Buffer, tex0, tex1, texSky *gpu.Texture) error {
	if pd.group != nil && pd.group.Valid() && pd.tex0 == tex0 && pd.tex1 == tex1 && pd.texSky == texSky {
		return nil
	}
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  r.label + ".foliage.draw",
		Layout: r.foliageDrawLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: pd.drawBuf, Size: sceneDrawUniformSize},
			{Binding: 1, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
			{Binding: 2, Texture: tex0},
			{Binding: 3, Texture: tex1},
			{Binding: 4, Texture: texSky},
			{Binding: 5, Sampler: r.dummyCube.Sampler()},
			{Binding: 6, Buffer: animBuf, Size: foliageAnimUniformSize},
		},
	})
	if err != nil {
		return err
	}
	if pd.group != nil {
		_ = pd.group.Close()
	}
	pd.group, pd.tex0, pd.tex1, pd.texSky = bg, tex0, tex1, texSky
	return nil
}

var (
	foliageShadowSolidWGSL = `
@group(0) @binding(0) var<uniform> shadow_vp: mat4x4<f32>;
` + foliageAnimWGSLAt(1) + `
struct FoliageShadowVertexIn {
	@location(0) pos: vec3<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

@vertex
fn vs_shadow(in: FoliageShadowVertexIn) -> @builtin(position) vec4<f32> {
	let world = foliage_deform_world(in.pos, in.inst_m0, in.inst_m1, in.inst_m2, in.inst_m3, in.inst_custom);
	return shadow_vp * world;
}
`
	foliageShadowMaskWGSL = `
@group(0) @binding(0) var<uniform> shadow_vp: mat4x4<f32>;
` + depthPBRDrawUniformWGSL + uvTransformWGSL + foliageAnimWGSLAt(1) + depthDiscardHelpersWGSL + `
@group(2) @binding(0) var base_tex: texture_2d<f32>;
@group(2) @binding(1) var base_samp: sampler;

struct FoliageShadowMaskVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) inst_m0: vec4<f32>,
	@location(4) inst_m1: vec4<f32>,
	@location(5) inst_m2: vec4<f32>,
	@location(6) inst_m3: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct FoliageShadowMaskVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) local_pos: vec3<f32>,
	@location(2) local_normal: vec3<f32>,
	@location(3) inst_fade: f32,
}

@vertex
fn vs_shadow(in: FoliageShadowMaskVertexIn) -> FoliageShadowMaskVertexOut {
	let world = foliage_deform_world(in.pos, in.inst_m0, in.inst_m1, in.inst_m2, in.inst_m3, in.inst_custom);
	var out: FoliageShadowMaskVertexOut;
	out.clip = shadow_vp * world;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	out.inst_fade = clamp(in.inst_custom.x, 0.0, 1.0);
	return out;
}
` + triplanarWeightsWGSL + baseColorSampleWGSL + `
@fragment
fn fs_shadow_mask(in: FoliageShadowMaskVertexOut) {
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let base_a = pbr_draw.base_color.a * texel.a;
	if (pbr_draw.pbr_params.z > 0.0 && base_a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base_a <= depth_alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	if (in.inst_fade < 1.0 && in.inst_fade <= depth_visibility_dither_threshold(in.clip.xy)) {
		discard;
	}
}
`
)

func (r *Renderer) ensureFoliageShadowResources(solidMask, maskMask uint8) bool {
	if r.foliageDrawLayout == nil || !r.foliageDrawLayout.Valid() || (solidMask == 0 && maskMask == 0) {
		return false
	}
	if r.foliageShadowVPLayout == nil || !r.foliageShadowVPLayout.Valid() {
		layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label: r.label + ".foliage.shadow.vp",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:          0,
				Visibility:       gpu.StageVertex,
				Type:             gpu.BindingUniform,
				HasDynamicOffset: true,
			}},
		})
		if err != nil {
			return false
		}
		if r.foliageShadowVPLayout != nil {
			_ = r.foliageShadowVPLayout.Close()
		}
		r.foliageShadowVPLayout = layout
	}
	if r.foliageShadowVPBuf == nil || !r.foliageShadowVPBuf.Valid() {
		align := uint64(r.dev.Limits().MinUniformBufferAlignment)
		if align < 64 {
			align = 256
		}
		r.foliageShadowVPAlign = align
		bufSize := uint64(foliageShadowMaxSlots) * align
		buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    r.label + ".foliage.shadow.vp",
			Size:     bufSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.opts.Retained,
		})
		if err != nil {
			return false
		}
		if r.foliageShadowVPBuf != nil {
			oldSz := r.foliageShadowVPBuf.Size()
			_ = r.foliageShadowVPBuf.Close()
			if r.residentBufferBytes >= oldSz {
				r.residentBufferBytes -= oldSz
			} else {
				r.residentBufferBytes = 0
			}
		}
		r.foliageShadowVPBuf = buf
		r.residentBufferBytes += bufSize
		if r.foliageShadowVPGroup != nil {
			_ = r.foliageShadowVPGroup.Close()
			r.foliageShadowVPGroup = nil
		}
	}
	if r.foliageShadowVPGroup == nil || !r.foliageShadowVPGroup.Valid() {
		bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   r.label + ".foliage.shadow.vp",
			Layout:  r.foliageShadowVPLayout,
			Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: r.foliageShadowVPBuf, Size: 64}},
		})
		if err != nil {
			return false
		}
		if r.foliageShadowVPGroup != nil {
			_ = r.foliageShadowVPGroup.Close()
		}
		r.foliageShadowVPGroup = bg
	}

	cullModes := [3]gpu.CullMode{gpu.CullBack, gpu.CullNone, gpu.CullFront}
	buildSet := func(dst *[3]*gpu.Pipeline, want uint8, suffix, wgsl, fragEntry string, layouts []*gpu.BindGroupLayout) bool {
		missing := uint8(0)
		for id := range 3 {
			if want&(uint8(1)<<id) != 0 && (dst[id] == nil || !dst[id].Valid()) {
				missing |= uint8(1) << id
			}
		}
		if missing == 0 {
			return true
		}
		mod, err := compileCachedWGSL(wgsl)
		if err != nil {
			return false
		}
		for id := range 3 {
			if missing&(uint8(1)<<id) == 0 {
				continue
			}
			desc := gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.foliage.shadow%s.%d", r.label, suffix, id),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_shadow"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cullModes[id]},
				DepthStencil: &gpu.DepthStencilState{
					Format:              gpu.FormatDepth32Float,
					DepthWrite:          true,
					DepthCompare:        gpu.CompareLess,
					DepthBias:           2,
					DepthBiasSlopeScale: 2.0,
				},
				SampleCount: 1,
				Retained:    r.opts.Retained,
			}
			if fragEntry != "" {
				desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: fragEntry}
			}
			pipe, err := r.dev.CreatePipeline(nil, desc)
			if err != nil {
				return false
			}
			if dst[id] != nil {
				_ = dst[id].Close()
			}
			dst[id] = pipe
		}
		return true
	}

	solidLayouts := []*gpu.BindGroupLayout{r.foliageShadowVPLayout, r.foliageDrawLayout}
	maskLayouts := []*gpu.BindGroupLayout{r.foliageShadowVPLayout, r.foliageDrawLayout, r.texLayout}
	if !buildSet(&r.foliageShadowPipes, solidMask, "", foliageShadowSolidWGSL, "", solidLayouts) {
		return false
	}
	if !buildSet(&r.foliageShadowMaskPipes, maskMask, "_mask", foliageShadowMaskWGSL, "fs_shadow_mask", maskLayouts) {
		return false
	}
	return true
}

func (r *Renderer) recordFoliageShadows(pass *gpu.RenderPass, lightViewProj math3d.Mat4, shadowMask uint32) {
	if len(r.terrains) == 0 || pass == nil || r.foliageShadowSlot >= foliageShadowMaxSlots || !mat4Finite(lightViewProj) {
		return
	}
	var solidMask, maskMask uint8
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		if gt.src == nil || gt.src.Node == nil || !render3d.LightMatchesLayer(shadowMask, render3d.EffectiveLayer(gt.src.Node.Layer)) {
			continue
		}
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			if gf.src == nil || gf.src.Field == nil || !gf.src.Field.Layer.CastsShadows() {
				continue
			}
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.shadowCount == 0 || fp.src.Material.AlphaMode == render3d.AlphaBlend || fp.draw.group == nil || r.foliageMaterial(fp.matSlot) == nil {
					continue
				}
				bit := uint8(1) << ssaoCullIndex(fp.pipelineID)
				if fp.src.Material.AlphaMode == render3d.AlphaMask || fp.src.Material.AlphaHash || fp.shadowHasFading {
					maskMask |= bit
				} else {
					solidMask |= bit
				}
			}
		}
	}
	if solidMask == 0 && maskMask == 0 {
		return
	}
	if !r.ensureFoliageShadowResources(solidMask, maskMask) {
		return
	}

	offset := uint64(r.foliageShadowSlot) * r.foliageShadowVPAlign
	r.foliageShadowSlot++
	for i, v := range lightViewProj {
		binary.LittleEndian.PutUint32(r.foliageShadowVPScratch[i*4:], math.Float32bits(v))
	}
	r.dev.WriteBuffer(r.foliageShadowVPBuf, offset, r.foliageShadowVPScratch[:])

	boundVP := false
	var curPipe *gpu.Pipeline
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		if gt.src == nil || gt.src.Node == nil || !render3d.LightMatchesLayer(shadowMask, render3d.EffectiveLayer(gt.src.Node.Layer)) {
			continue
		}
		for fi := range gt.foliage {
			gf := &gt.foliage[fi]
			if gf.src == nil || gf.src.Field == nil || !gf.src.Field.Layer.CastsShadows() {
				continue
			}
			for pi := range gf.parts {
				fp := &gf.parts[pi]
				if fp.shadowCount == 0 || fp.src.Material.AlphaMode == render3d.AlphaBlend || fp.draw.group == nil {
					continue
				}
				mat := r.foliageMaterial(fp.matSlot)
				if mat == nil || int(fp.meshSlot) >= len(r.meshes) {
					continue
				}
				mesh := r.meshes[fp.meshSlot]
				if mesh == nil || mesh.gpu == nil {
					continue
				}
				cullID := ssaoCullIndex(fp.pipelineID)
				masked := fp.src.Material.AlphaMode == render3d.AlphaMask || fp.src.Material.AlphaHash || fp.shadowHasFading
				var pipe *gpu.Pipeline
				var matGroup *gpu.BindGroup
				if masked {
					pipe = r.foliageShadowMaskPipes[cullID]
					matGroup = mat.group
				} else {
					pipe = r.foliageShadowPipes[cullID]
				}
				if pipe == nil {
					continue
				}
				if !boundVP {
					pass.SetBindGroup(0, r.foliageShadowVPGroup, uint32(offset))
					boundVP = true
				}
				if pipe != curPipe {
					curPipe = pipe
					pass.SetPipeline(pipe)
				}
				pass.SetBindGroup(1, fp.draw.group)
				if masked {
					pass.SetBindGroup(2, matGroup)
				}
				mesh.gpu.DrawInstanced(pass, fp.instBuf, 0, fp.shadowCount)
			}
		}
	}
}

// ensureTerrainObjectIDGroups creates the terrainObjectIDGroup layout and, for each terrain, the uniform holding its objectIDHash and the bind group over it, the first time the ShadingObjectID terrain pipeline is made. It creates only what an earlier failed call left missing; closeTerrains closes them.
func (r *Renderer) ensureTerrainObjectIDGroups() error {
	if r.terrainIDLayout == nil {
		layout, err := r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
			Label:   r.label + ".terrain.id",
			Entries: []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform}},
		})
		if err != nil {
			return fmt.Errorf("scenemodel: terrain object ID layout: %w", err)
		}
		r.terrainIDLayout = layout
	}
	for ti := range r.terrains {
		gt := &r.terrains[ti]
		if gt.src == nil {
			continue
		}
		if gt.idBuf == nil {
			var data [16]byte
			binary.LittleEndian.PutUint32(data[:], objectIDHash(gt.src.Object))
			buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    fmt.Sprintf("%s.terrain.%d.id", r.label, ti),
				Size:     uint64(len(data)),
				Usage:    gpu.UsageUniform,
				Data:     data[:],
				Retained: r.opts.Retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: terrain %q object ID buffer: %w", gt.src.Object, err)
			}
			gt.idBuf = buf
		}
		if gt.idGroup == nil {
			group, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
				Label:   fmt.Sprintf("%s.terrain.%d.id", r.label, ti),
				Layout:  r.terrainIDLayout,
				Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: gt.idBuf, Size: gt.idBuf.Size()}},
			})
			if err != nil {
				return fmt.Errorf("scenemodel: terrain %q object ID bind group: %w", gt.src.Object, err)
			}
			gt.idGroup = group
		}
	}
	return nil
}

func mat4Finite(m math3d.Mat4) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}

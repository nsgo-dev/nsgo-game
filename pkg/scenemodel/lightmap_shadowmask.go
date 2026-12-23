package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Bind group slots inside Renderer's extended lightmap scene (@group(1)) and draw (@group(3)) layouts.
// Total fragment resources per draw stay within WebGPU's portable limits:
//   - Sampled textures: 2 (group 1) + 5 (group 2) + 6 (group 3, or 7 with lit decals) = 13..14 <= 16
//   - Samplers: 2 (group 1) + 5 (group 2) + 2 (group 3, or 3 with lit decals) = 9..10 <= 16
//   - Uniform buffers: 1 (group 0) + 4 (group 1) + 1 (group 2) + 2 (group 3, or 4 with lit decals) = 8..10 <= 12
const (
	lmSceneEnvBinding       uint32 = 3
	lmSceneDirShadowBinding uint32 = 4
	lmSceneCSMBinding       uint32 = 5
	lmSceneShadowMapBinding uint32 = 6
	lmSceneShadowSmpBinding uint32 = 7

	lmDrawProbeBaseBinding uint32 = 9
)

type lmRuntimeState struct {
	sceneLayout      *gpu.BindGroupLayout
	sceneGroup       *gpu.BindGroup
	sceneCookieEpoch uint64
	sceneDirTex      *gpu.Texture
	sceneCSMBuf      *gpu.Buffer

	drawLayout     *gpu.BindGroupLayout
	dirFallbackTex *render3d.GPUTexture
	smFallbackTex  *render3d.GPUTexture

	retiredBGs         []*gpu.BindGroup
	lightSlots         map[string]render3d.ShadowmaskChannel
	dirShadowMatchesLM bool
}

// lmSceneDirShadowWGSL declares the lightmap scene bind group's dynamic shadow bindings at @group(1)
// bindings 3..7 (lm_scene_env, shadow, csm, shadow_map, shadow_sampler) and lm_dir_shadow_vis,
// combining CSM cascades (when lm_scene_env.extra.w > 0) or single directional shadows with
// graceful 1.0 fallback when directional shadows are inactive or beyond CSM max distance.
func lmSceneDirShadowWGSL() string {
	dir := rebindGroup1(render3d.ShadowWGSLForGroup(render3d.LightGroup), int(lmSceneDirShadowBinding), int(lmSceneShadowMapBinding), int(lmSceneShadowSmpBinding))
	csm := render3d.CSMWGSLAt(render3d.LightGroup, lmSceneCSMBinding)
	for _, decl := range []string{
		fmt.Sprintf("@group(%d) @binding(%d) var csm_shadow_map: texture_depth_2d;\n", render3d.LightGroup, lmSceneCSMBinding+1),
		fmt.Sprintf("@group(%d) @binding(%d) var csm_shadow_sampler: sampler_comparison;\n", render3d.LightGroup, lmSceneCSMBinding+2),
	} {
		if !strings.Contains(csm, decl) {
			panic("scenemodel: render3d.CSMWGSLAt no longer declares " + decl)
		}
		csm = strings.Replace(csm, decl, "", 1)
	}
	csm = strings.ReplaceAll(csm, "csm_shadow_map", "shadow_map")
	csm = strings.ReplaceAll(csm, "csm_shadow_sampler", "shadow_sampler")
	csm = stripWGSLFunctions(csm, "csm_debug_tint", "csm_cascade_tint", "sample_csm_shadow", "csm_view_depth")

	envDecl := fmt.Sprintf(`struct LMSceneEnvUniform {
	params: vec4<f32>,
	extra: vec4<f32>,
	viewport: vec4<f32>,
}

@group(%d) @binding(%d) var<uniform> lm_scene_env: LMSceneEnvUniform;

`, render3d.LightGroup, lmSceneEnvBinding)

	shadowFn := `
fn lm_dir_shadow_vis(world_pos: vec3<f32>, n: vec3<f32>) -> f32 {
	if (lm_scene_env.params.z < 0.5 || pbr_lm.dir_params.w > 0.5) {
		return 1.0;
	}
	let csm_strength = lm_scene_env.extra.w;
	if (csm_strength > 0.0) {
		let view_depth = -(camera.view * vec4<f32>(world_pos, 1.0)).z;
		return mix(1.0, csm_shadow_factor(world_pos, n, view_depth), csm_strength);
	}
	return sample_directional_shadow(world_pos, n);
}
`
	return envDecl + dir + "\n" + csm + shadowFn
}

// sceneLightmapStagesHeadWGSL is the vertex and fragment body for scenemodel's lightmapped PBR pipeline:
//   - directional lightmap diffuse modulation + optional directional GGX specular lobe
//   - reflection-probe and sky specular-only IBL (no diffuse SH double-counting on baked surfaces)
//   - mixed-light shadowmask visibility combined with real-time CSM / directional dynamic shadows
//   - preserves the markers withSceneDecalsLightmapWGSL uses when lit decals are enabled.
const sceneLightmapStagesHeadWGSL = `
struct PBRLightmapVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

struct PBRLightmapVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv0: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

@vertex
fn vs_main(in: PBRLightmapVertexIn) -> PBRLightmapVertexOut {
	var out: PBRLightmapVertexOut;
	let world = pbr_lm.model * vec4<f32>(in.pos, 1.0);
	out.clip = mat_apply_depth_layer(camera.view_proj * world, camera.proj, bitcast<f32>(material.visibility.w));
	out.world_pos = world.xyz;
	out.world_normal = (pbr_lm.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv0 = in.uv0 * pbr_lm.tex_uv_transform.xy + pbr_lm.tex_uv_transform.zw;
	out.uv1 = in.uv1;
	return out;
}

@fragment
fn fs_main(in: PBRLightmapVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample every map and compute screen-space derivatives in uniform control flow before any alpha-mask discard.
	let base_sample = textureSample(base_color_tex, base_color_samp, in.uv0);
	let mr_sample = textureSample(metallic_roughness_tex, metallic_roughness_samp, in.uv0);
	let norm_sample = textureSample(normal_tex, normal_samp, in.uv0);
	let occ_sample = textureSample(occlusion_tex, occlusion_samp, in.uv0);
	let emis_sample = textureSample(emissive_tex, emissive_samp, in.uv0);
	let lm_uv = in.uv1 * pbr_lm.uv_transform.xy + pbr_lm.uv_transform.zw;
	let lm_sample = textureSample(pbr_lightmap_tex, pbr_lightmap_samp, lm_uv);
	let dir_sample = textureSample(pbr_dir_lightmap_tex, pbr_lightmap_samp, lm_uv);
	let sm_sample = textureSample(pbr_shadowmask_tex, pbr_lightmap_samp, lm_uv);
	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	let duv1 = dpdx(in.uv0);
	let duv2 = dpdy(in.uv0);

	let base_color = material.base_color_factor * base_sample;
	if (material.flags.x > 0.5 && material.flags.x < 1.5 && base_color.a < material.params.w) {
		discard;
	}
	if (material.visibility.z > 0u && base_color.a <= mat_alpha_hash(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = material.visibility.y & 65535u;
	if (vis_dissolve > 0u) {
		let vis_thresh = mat_visibility_dither(in.clip.xy);
		if ((material.visibility.y & 0x80000000u) != 0u) {
			if (vis_thresh < 1.0 - f32(65535u - vis_dissolve) / 65535.0) {
				discard;
			}
		} else if (1.0 - f32(vis_dissolve) / 65535.0 <= vis_thresh) {
			discard;
		}
	}

	var geom_n = vec3<f32>(0.0, 1.0, 0.0);
	if (dot(in.world_normal, in.world_normal) > 1e-12) {
		geom_n = normalize(in.world_normal);
	}
	if (material.flags.y > 0.5 && !front_facing) {
		geom_n = -geom_n;
	}

	var n = geom_n;
	if (material.flags.z > 0.5) {
		n = material_perturb_normal(geom_n, dp1, dp2, duv1, duv2, norm_sample.xyz, material.emissive_factor.w);
	}

	let metallic = clamp(material.params.x * mr_sample.b, 0.0, 1.0);
	let roughness = clamp(material.params.y * mr_sample.g, 0.045, 1.0);
	let occlusion = mix(1.0, occ_sample.r, material.params.z);

	var emissive = material.emissive_factor.rgb;
	if (material.flags.w > 0.5) {
		emissive = emissive * emis_sample.rgb;
	}

	var indirect_irradiance = lights.ambient.xyz;
	if (pbr_lm.lm_params.w > 0.5) {
		indirect_irradiance = pbr_decode_lightmap(lm_sample, pbr_lm.lm_params.x, pbr_lm.lm_params.z) * pbr_lm.lm_params.y;
	} else if (pbr_lm.ambient_fallback.w > 0.5) {
		indirect_irradiance = pbr_lm.ambient_fallback.rgb;
	}
	var dir_mod = 1.0;
	if (pbr_lm.lm_params.w > 0.5 && pbr_lm.dir_params.x > 0.5) {
		dir_mod = pbr_directional_lightmap_diffuse_mod(geom_n, n, dir_sample);
	}
	let indirect = (1.0 - metallic) * base_color.rgb * indirect_irradiance * (dir_mod * occlusion);

	let view_raw = camera.eye.xyz - in.world_pos * camera.eye.w;
	var view_dir = vec3<f32>(0.0, 0.0, 1.0);
	let view_len2 = dot(view_raw, view_raw);
	if (view_len2 > 1e-12) {
		view_dir = view_raw / sqrt(view_len2);
	}
	var dir_spec = vec3<f32>(0.0, 0.0, 0.0);
	if (pbr_lm.lm_params.w > 0.5 && pbr_lm.dir_params.x > 0.5 && pbr_lm.dir_params.y > 0.0) {
		dir_spec = pbr_directional_lightmap_specular(geom_n, n, view_dir, base_color.rgb, metallic, roughness, indirect_irradiance, dir_sample, pbr_lm.dir_params.y) * occlusion;
	}
	// Specular-only reflection-probe / sky IBL: baked lightmaps already supply diffuse irradiance, so diffuse SH IBL is never added here.
	let spec_ibl = evaluate_pbr_lightmap_specular_ibl(in.world_pos, n, view_dir, base_color.rgb, metallic, roughness, occlusion);
	let dir0_rt_vis = lm_dir_shadow_vis(in.world_pos, geom_n);
	let direct = shade_pbr_direct_shadowmasked(in.world_pos, n, view_dir, base_color.rgb, metallic, roughness, material.visibility.x, dir0_rt_vis, sm_sample);

	let lit = indirect + dir_spec + spec_ibl + direct + emissive;
	var out_alpha = 1.0;
	if (material.flags.x > 1.5) {
		out_alpha = base_color.a;
	}
`

func sceneLightmapColoredStagesHeadWGSL() string {
	s := strings.Replace(sceneLightmapStagesHeadWGSL,
		"\t@location(3) uv1: vec2<f32>,\n}\n\nstruct PBRLightmapVertexOut {",
		"\t@location(3) uv1: vec2<f32>,\n\t@location(4) color: vec4<f32>,\n}\n\nstruct PBRLightmapVertexOut {",
		1)
	s = strings.Replace(s,
		"\t@location(3) uv1: vec2<f32>,\n}\n\n@vertex",
		"\t@location(3) uv1: vec2<f32>,\n\t@location(4) color: vec4<f32>,\n}\n\n@vertex",
		1)
	s = strings.Replace(s,
		"\tout.uv1 = in.uv1;\n\treturn out;",
		"\tout.uv1 = in.uv1;\n\tout.color = in.color;\n\treturn out;",
		1)
	s = strings.Replace(s,
		"let base_color = material.base_color_factor * base_sample;",
		"let base_color = material.base_color_factor * base_sample * in.color;",
		1)
	return s
}

// sceneLightmapWGSL builds the complete portable WGSL source for scenemodel's lightmapped PBR pipelines
// (with directional lightmaps, shadowmask + CSM/directional dynamic shadows, reflection-probe/sky specular IBL,
// and optional lit decals), staying well under NSGo's 65,536-byte WGSL source budget.
func sceneLightmapWGSL(colored, linear, litDecals bool) (string, error) {
	lightsWGSL := stripWGSLFunctions(render3d.LightWGSL,
		"pbr_apply_clearcoat",
		"pbr_brdf_clearcoat",
		"shade_pbr_layered_spots_ao",
		"shade_pbr_layered_spots",
		"shade_pbr_layered_ao",
		"shade_pbr_layered",
		"shade_pbr_clearcoat_layered_spots",
		"shade_pbr_clearcoat_layered",
		"shade_pbr_visibility_spots",
		"shade_pbr_visibility",
		"shade_pbr_shadowed",
		"shade_pbr",
		"spot_shadow_tile_for_slot",
		"spot_vis_for_tile",
		"visibility_dither_threshold",
		"visibility_dither_discard",
		"alpha_hash_threshold",
	)
	lmBindings := stripWGSLFunctions(render3d.PBRLightmapBindingsWGSL, "shade_pbr_direct", "shade_pbr_direct_layered")
	head := sceneLightmapStagesHeadWGSL
	if colored {
		head = sceneLightmapColoredStagesHeadWGSL()
	}
	tail := "\treturn vec4<f32>(linear_to_srgb(lit), out_alpha);\n}\n"
	if linear {
		tail = "\treturn vec4<f32>(lit, out_alpha);\n}\n"
	}
	src := render3d.CameraWGSL +
		lightsWGSL + "\n" +
		lmSceneDirShadowWGSL() + "\n" +
		render3d.MaterialBindingsWGSLForGroup(render3d.PBRLightmapMaterialGroup) +
		lmBindings +
		render3d.PBRLightmapSpecularIBLWGSL(render3d.PBRLightmapGroup, lmDrawProbeBaseBinding) +
		head + tail
	if litDecals {
		var err error
		src, err = withSceneDecalsLightmapWGSL(src)
		if err != nil {
			return "", err
		}
	}
	return src, nil
}

// ensureLightmapRuntime allocates the shared fallback directional & shadowmask textures and the extended
// lightmap scene (group 1) and draw (group 3) bind group layouts.
func (r *Renderer) ensureLightmapRuntime() error {
	dev, label, retained := r.dev, r.label, r.opts.Retained
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return errors.New("scenemodel: owning scope is disposed")
	}
	var err error
	runInScope(r.cx, func() {
		if r.lmRuntime.dirFallbackTex == nil {
			r.lmRuntime.dirFallbackTex, err = render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
				Width:  1,
				Height: 1,
				Format: gpu.FormatRGBA8Unorm,
				Pixels: []byte{128, 255, 128, 0},
			}, render3d.TextureUpload{
				Label:    label + ".lm.fallback_directional",
				Retained: retained,
			})
			if err != nil {
				err = fmt.Errorf("scenemodel: lightmap directional fallback texture: %w", err)
				return
			}
			r.fixedTextureBytes += r.lmRuntime.dirFallbackTex.ByteSize()
		}
		if r.lmRuntime.smFallbackTex == nil {
			r.lmRuntime.smFallbackTex, err = render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
				Width:  1,
				Height: 1,
				Format: gpu.FormatRGBA8Unorm,
				Pixels: []byte{255, 255, 255, 255},
			}, render3d.TextureUpload{
				Label:    label + ".lm.fallback_shadowmask",
				Retained: retained,
			})
			if err != nil {
				err = fmt.Errorf("scenemodel: lightmap shadowmask fallback texture: %w", err)
				return
			}
			r.fixedTextureBytes += r.lmRuntime.smFallbackTex.ByteSize()
		}
		if r.lmRuntime.sceneLayout == nil {
			r.lmRuntime.sceneLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label:    label + ".lm.scene.layout",
				Retained: retained,
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
					{Binding: lmSceneEnvBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: lmSceneDirShadowBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: lmSceneCSMBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: lmSceneShadowMapBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: lmSceneShadowSmpBinding, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				},
			})
			if err != nil {
				err = fmt.Errorf("scenemodel: lightmap scene layout: %w", err)
				return
			}
		}
		if r.lmRuntime.drawLayout == nil {
			entries := []gpu.BindGroupLayoutEntry{
				{Binding: render3d.PBRLightmapUniformBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: render3d.PBRLightmapTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: render3d.PBRLightmapSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			}
			if r.litDecals {
				entries = append(entries,
					gpu.BindGroupLayoutEntry{Binding: lightmapDecalEnvBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					gpu.BindGroupLayoutEntry{Binding: lightmapDecalAtlasBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					gpu.BindGroupLayoutEntry{Binding: lightmapDecalSamplerBinding, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
					gpu.BindGroupLayoutEntry{Binding: lightmapDecalDrawBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				)
			}
			entries = append(entries,
				gpu.BindGroupLayoutEntry{Binding: render3d.PBRLightmapDirectionalTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: render3d.PBRLightmapShadowmaskTextureBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: lmDrawProbeBaseBinding + 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				gpu.BindGroupLayoutEntry{Binding: lmDrawProbeBaseBinding + 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: lmDrawProbeBaseBinding + 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: lmDrawProbeBaseBinding + 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				gpu.BindGroupLayoutEntry{Binding: lmDrawProbeBaseBinding + 4, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			)
			r.lmRuntime.drawLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label:    label + ".lm.draw.layout",
				Retained: retained,
				Entries:  entries,
			})
			if err != nil {
				err = fmt.Errorf("scenemodel: lightmap draw layout: %w", err)
				return
			}
		}
	})
	if err != nil {
		return err
	}
	return r.ensureLightmapSceneGroup()
}

// ensureLightmapSceneGroup builds or refreshes the group-1 bind group for lightmapped PBR draws whenever
// the cookie atlas epoch or directional/CSM shadow resources change, retiring replaced bind groups safely
// until the next BeginFrame or Close.
func (r *Renderer) ensureLightmapSceneGroup() error {
	if r.lmLightBuf == nil || r.lmRuntime.sceneLayout == nil {
		return nil
	}
	if r.dev == nil || r.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return errors.New("scenemodel: owning scope is disposed")
	}
	dirTex, csmBuf := r.dummyDepth, r.csmDummyBuf
	if r.dirShadow != nil {
		dirTex = r.dirShadow.DepthTexture()
	}
	if r.csm != nil {
		dirTex, csmBuf = r.csm.DepthTexture(), r.csm.UniformBuffer()
	}
	epoch := r.lmLightBuf.CookieAtlasEpoch()
	if r.lmRuntime.sceneGroup != nil && r.lmRuntime.sceneGroup.Valid() &&
		r.lmRuntime.sceneCookieEpoch == epoch &&
		r.lmRuntime.sceneDirTex == dirTex &&
		r.lmRuntime.sceneCSMBuf == csmBuf {
		return nil
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(r.cx, func() {
		bg, err = r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  r.label + ".lm.scene",
			Layout: r.lmRuntime.sceneLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: r.lmLightBuf.Buffer(), Size: render3d.LightUniformSize},
				{Binding: 1, Texture: r.lmLightBuf.CookieAtlasTexture()},
				{Binding: 2, Sampler: r.lmLightBuf.CookieAtlasSampler()},
				{Binding: lmSceneEnvBinding, Buffer: r.envBuf, Size: r.envUniformSize()},
				{Binding: lmSceneDirShadowBinding, Buffer: r.dirShadowBuf, Size: render3d.ShadowUniformSize},
				{Binding: lmSceneCSMBinding, Buffer: csmBuf, Size: render3d.CSMUniformSize},
				{Binding: lmSceneShadowMapBinding, Texture: dirTex},
				{Binding: lmSceneShadowSmpBinding, Sampler: r.shadowSampler},
			},
		})
	})
	if err != nil {
		return fmt.Errorf("scenemodel: lightmap scene bind group: %w", err)
	}
	if old := r.lmRuntime.sceneGroup; old != nil {
		r.lmRuntime.retiredBGs = append(r.lmRuntime.retiredBGs, old)
	}
	r.lmRuntime.sceneGroup = bg
	r.lmRuntime.sceneCookieEpoch = epoch
	r.lmRuntime.sceneDirTex = dirTex
	r.lmRuntime.sceneCSMBuf = csmBuf
	return nil
}

// rebindPartLightmapDraw builds or refreshes pd.lmDrawGroup with pd.lm's lightmap, directional lightmap,
// shadowmask, optional lit decal bindings, and per-draw reflection-probe / sky IBL cubemaps. Replaced
// bind groups are retired rather than closed mid-encoder.
func (r *Renderer) rebindPartLightmapDraw(pd *partDraw, label string, tex0, tex1, skyTex *gpu.Texture) error {
	if pd == nil || pd.lm == nil || r.lmRuntime.drawLayout == nil {
		return nil
	}
	if pd.lmDrawGroup != nil && pd.lmDrawGroup.Valid() &&
		pd.lmTex0 == tex0 && pd.lmTex1 == tex1 && pd.lmTexSky == skyTex {
		return nil
	}
	if r.dev == nil || r.dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return errors.New("scenemodel: owning scope is disposed")
	}
	lmTex := pd.lm.LightmapTexture()
	lmSamp := pd.lm.LightmapSampler()
	dirTex := pd.lm.DirectionalTexture()
	smTex := pd.lm.ShadowmaskTexture()
	if lmTex == nil || lmSamp == nil || dirTex == nil || smTex == nil {
		return errors.New("scenemodel: lightmap draw missing bound textures or sampler")
	}
	entries := []gpu.BindGroupEntry{
		{Binding: render3d.PBRLightmapUniformBinding, Buffer: pd.lm.UniformBuffer(), Size: render3d.PBRLightmapUniformSize},
		{Binding: render3d.PBRLightmapTextureBinding, Texture: lmTex.Texture()},
		{Binding: render3d.PBRLightmapSamplerBinding, Sampler: lmSamp.Sampler()},
	}
	if r.litDecals {
		entries = append(entries,
			gpu.BindGroupEntry{Binding: lightmapDecalEnvBinding, Buffer: r.envBuf, Size: r.envUniformSize()},
			gpu.BindGroupEntry{Binding: lightmapDecalAtlasBinding, Texture: r.decalAtlas},
			gpu.BindGroupEntry{Binding: lightmapDecalSamplerBinding, Sampler: r.lmDefaultSamp.Sampler()},
			gpu.BindGroupEntry{Binding: lightmapDecalDrawBinding, Buffer: pd.drawBuf, Size: render3d.PBRDrawUniformSize},
		)
	}
	entries = append(entries,
		gpu.BindGroupEntry{Binding: render3d.PBRLightmapDirectionalTextureBinding, Texture: dirTex.Texture()},
		gpu.BindGroupEntry{Binding: render3d.PBRLightmapShadowmaskTextureBinding, Texture: smTex.Texture()},
		gpu.BindGroupEntry{Binding: lmDrawProbeBaseBinding + 0, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
		gpu.BindGroupEntry{Binding: lmDrawProbeBaseBinding + 1, Texture: tex0},
		gpu.BindGroupEntry{Binding: lmDrawProbeBaseBinding + 2, Texture: tex1},
		gpu.BindGroupEntry{Binding: lmDrawProbeBaseBinding + 3, Texture: skyTex},
		gpu.BindGroupEntry{Binding: lmDrawProbeBaseBinding + 4, Sampler: r.dummyCube.Sampler()},
	)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScope(r.cx, func() {
		bg, err = r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   label + ".lm.draw",
			Layout:  r.lmRuntime.drawLayout,
			Entries: entries,
		})
	})
	if err != nil {
		return fmt.Errorf("scenemodel: lightmap draw bind group: %w", err)
	}
	if old := pd.lmDrawGroup; old != nil {
		r.lmRuntime.retiredBGs = append(r.lmRuntime.retiredBGs, old)
	}
	pd.lmDrawGroup = bg
	pd.lmTex0, pd.lmTex1, pd.lmTexSky = tex0, tex1, skyTex
	return nil
}

// newSceneLightmapPipeline compiles sceneLightmapWGSL and creates a lightmapped PBR render pipeline
// wired to r.lmRuntime.sceneLayout (group 1) and r.lmRuntime.drawLayout (group 3).
func (r *Renderer) newSceneLightmapPipeline(opts render3d.PBRLightmapPipelineOptions) (*gpu.Pipeline, error) {
	if r.dev == nil || r.dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil or lost device"}
	}
	if r.cx != nil && r.cx.Disposed() {
		return nil, errors.New("scenemodel: owning scope is disposed")
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = r.dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	linear := opts.LinearOutput || colorFmt.IsSRGB()
	src, err := sceneLightmapWGSL(opts.VertexColors, linear, r.litDecals)
	if err != nil {
		return nil, err
	}
	mod, err := compileCachedWGSL(src)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: compile lightmap shader: %w", err)
	}
	vertexLayout := render3d.LightmapVertexLayout()
	if opts.VertexColors {
		vertexLayout = render3d.ColoredLightmapVertexLayout()
	}
	target := gpu.ColorTargetState{Format: colorFmt, WriteMask: gpu.ColorWriteAll}
	if opts.AlphaMode == render3d.AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if opts.CullFront {
		cull = gpu.CullFront
	} else if opts.DoubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if opts.Mirrored {
		frontFace = gpu.FrontCW
	}
	desc := gpu.PipelineDesc{
		Label:    opts.Label,
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts: []*gpu.BindGroupLayout{
			render3d.CameraGroup:              r.cam.Layout(),
			render3d.LightGroup:               r.lmRuntime.sceneLayout,
			render3d.PBRLightmapMaterialGroup: r.lmMatDefaults.Layout(),
			render3d.PBRLightmapGroup:         r.lmRuntime.drawLayout,
		},
		VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   max(opts.SampleCount, 1),
		Retained:      opts.Retained,
	}
	if opts.DepthFormat != gpu.FormatUndefined {
		depthCompare := gpu.CompareLess
		if opts.ReversedZ {
			depthCompare = gpu.CompareGreater
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       opts.DepthFormat,
			DepthWrite:   opts.AlphaMode != render3d.AlphaBlend,
			DepthCompare: depthCompare,
		}
		if opts.DepthWrite != nil {
			desc.DepthStencil.DepthWrite = *opts.DepthWrite
		}
		if opts.NoDepthTest {
			desc.DepthStencil.DepthCompare = gpu.CompareAlways
		}
	}
	var pipe *gpu.Pipeline
	runInScope(r.cx, func() {
		pipe, err = r.dev.CreatePipeline(nil, desc)
	})
	return pipe, err
}

// trimRetiredLightmapBindGroups bounds retired bind groups for callers that do not call BeginFrame
// between frames, while leaving BindFrame-delimited multi-pass encoders untouched until BeginFrame.
func (r *Renderer) trimRetiredLightmapBindGroups() {
	if r.batchInst.frameStarted || len(r.lmRuntime.retiredBGs) <= batchInstUnframedRetireCap {
		return
	}
	drop := len(r.lmRuntime.retiredBGs) - batchInstUnframedRetireCap
	for i := range drop {
		if bg := r.lmRuntime.retiredBGs[i]; bg != nil {
			_ = bg.Close()
		}
		r.lmRuntime.retiredBGs[i] = nil
	}
	n := copy(r.lmRuntime.retiredBGs, r.lmRuntime.retiredBGs[drop:])
	clear(r.lmRuntime.retiredBGs[n:])
	r.lmRuntime.retiredBGs = r.lmRuntime.retiredBGs[:n]
}

// flushRetiredLightmapBindGroups releases bind groups retired during previous frames once their commands have been submitted.
func (r *Renderer) flushRetiredLightmapBindGroups() error {
	var err error
	for _, bg := range r.lmRuntime.retiredBGs {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	clear(r.lmRuntime.retiredBGs)
	r.lmRuntime.retiredBGs = r.lmRuntime.retiredBGs[:0]
	return err
}

// closeLightmapRuntime releases every extended lightmap runtime GPU resource held on r.
func (r *Renderer) closeLightmapRuntime() error {
	var err error
	err = errors.Join(err, r.flushRetiredLightmapBindGroups())
	if r.lmRuntime.sceneGroup != nil {
		err = errors.Join(err, r.lmRuntime.sceneGroup.Close())
		r.lmRuntime.sceneGroup = nil
	}
	if r.lmRuntime.sceneLayout != nil {
		err = errors.Join(err, r.lmRuntime.sceneLayout.Close())
		r.lmRuntime.sceneLayout = nil
	}
	if r.lmRuntime.drawLayout != nil {
		err = errors.Join(err, r.lmRuntime.drawLayout.Close())
		r.lmRuntime.drawLayout = nil
	}
	if r.lmRuntime.dirFallbackTex != nil {
		err = errors.Join(err, r.lmRuntime.dirFallbackTex.Close())
		r.lmRuntime.dirFallbackTex = nil
	}
	if r.lmRuntime.smFallbackTex != nil {
		err = errors.Join(err, r.lmRuntime.smFallbackTex.Close())
		r.lmRuntime.smFallbackTex = nil
	}
	r.lmRuntime.sceneDirTex = nil
	r.lmRuntime.sceneCSMBuf = nil
	clear(r.lmRuntime.lightSlots)
	return err
}

// updateLightmapLightSlots maps every active non-static scene light object ID to its exact slot in r.lmLightBuf
// (matching Built.lightRigNear(..., skipStatic=true, ...)) so shadowmask RGBA channels modulate the right lights.
func (r *Renderer) updateLightmapLightSlots(cameraPos math3d.Vec3, useSceneLights bool) {
	if r.lmRuntime.lightSlots == nil {
		r.lmRuntime.lightSlots = make(map[string]render3d.ShadowmaskChannel)
	} else {
		clear(r.lmRuntime.lightSlots)
	}
	r.lmRuntime.dirShadowMatchesLM = false
	if !useSceneLights || r.built == nil {
		return
	}
	type rankedID struct {
		id     string
		shadow bool
		tile   int32
		order  int
		distSq float32
	}
	var dirShadow, dirOther []string
	var ptShadow, ptOther []rankedID
	var spotShadow, spotOther []rankedID
	shadowTileCount := 0
	seenFirstShadowDir := false

	for idx, l := range r.built.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		if l.Doc.Kind == sceneformat.LightDirectional && l.Doc.Shadows && !seenFirstShadowDir {
			seenFirstShadowDir = true
			r.lmRuntime.dirShadowMatchesLM = l.Doc.Bake != sceneformat.LightBakeStatic
		}
		wt := l.Node.WorldTransform()
		lightFade, shadowFade := float32(1), float32(1)
		if l.Doc.Kind == sceneformat.LightPoint || l.Doc.Kind == sceneformat.LightSpot || l.Doc.Kind == sceneformat.LightArea {
			lightFade, shadowFade = LightFade(l.Doc.Fade, wt.Pos.Sub(cameraPos).Len())
			if lightFade <= 0 {
				continue
			}
		}
		rot := wt.Rot.Norm()
		dir := rot.RotateVec3(math3d.Vec3Forward())
		if dir.LenSq() <= 1e-12 {
			dir = math3d.Vec3Forward()
		}
		col := lightLinearColor(&l.Doc)
		intensity := l.Doc.EffectiveIntensity() * lightFade
		if l.Doc.Bake == sceneformat.LightBakeStatic {
			if shadowTileCount < render3d.MaxShadowedSpotLights && holdsShadowTile(l, wt, dir, col, intensity, shadowFade) {
				shadowTileCount++
			}
			continue
		}
		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			if l.Doc.Shadows {
				dirShadow = append(dirShadow, l.Object)
			} else {
				dirOther = append(dirOther, l.Object)
			}
		case sceneformat.LightPoint:
			castsShadow := l.Doc.Shadows && shadowFade > 0
			rp := rankedID{id: l.Object, shadow: castsShadow, order: idx, distSq: wt.Pos.Sub(cameraPos).LenSq()}
			if castsShadow {
				ptShadow = append(ptShadow, rp)
			} else {
				ptOther = append(ptOther, rp)
			}
		case sceneformat.LightSpot:
			castsShadow := l.Doc.Shadows && shadowFade > 0
			rs := rankedID{id: l.Object, shadow: castsShadow, tile: -1, order: idx, distSq: wt.Pos.Sub(cameraPos).LenSq()}
			if castsShadow && shadowTileCount < render3d.MaxShadowedSpotLights {
				rs.tile = int32(shadowTileCount)
				shadowTileCount++
			}
			if castsShadow {
				spotShadow = append(spotShadow, rs)
			} else {
				spotOther = append(spotOther, rs)
			}
		case sceneformat.LightArea:
			if shadowTileCount < render3d.MaxShadowedSpotLights && holdsShadowTile(l, wt, dir, col, intensity, shadowFade) {
				shadowTileCount++
			}
		}
	}

	dirAll := append(dirShadow, dirOther...)
	if len(dirAll) > render3d.MaxDirectionalLights {
		dirAll = dirAll[:render3d.MaxDirectionalLights]
	}
	for i, id := range dirAll {
		r.lmRuntime.lightSlots[id] = render3d.ShadowmaskChannel{Kind: render3d.ShadowmaskDirectional, Index: i}
	}

	ptAll := append(ptShadow, ptOther...)
	if len(ptAll) > render3d.MaxPointLights {
		start := 0
		if len(ptShadow) > 0 {
			start = 1
		}
		slices.SortFunc(ptAll[start:], func(a, b rankedID) int {
			if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
				return c
			}
			if a.shadow != b.shadow {
				if a.shadow {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.order, b.order)
		})
		ptAll = ptAll[:render3d.MaxPointLights]
	}
	for i, rp := range ptAll {
		r.lmRuntime.lightSlots[rp.id] = render3d.ShadowmaskChannel{Kind: render3d.ShadowmaskPoint, Index: i}
	}

	spotAll := append(spotShadow, spotOther...)
	nSpotShadow := 0
	for _, rs := range spotShadow {
		if rs.tile >= 0 {
			nSpotShadow++
		}
	}
	if len(spotAll) > render3d.MaxSpotLights {
		slices.SortFunc(spotAll[nSpotShadow:], func(a, b rankedID) int {
			if c := cmp.Compare(a.distSq, b.distSq); c != 0 {
				return c
			}
			if a.shadow != b.shadow {
				if a.shadow {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.order, b.order)
		})
		spotAll = spotAll[:render3d.MaxSpotLights]
	}
	for i, rs := range spotAll {
		r.lmRuntime.lightSlots[rs.id] = render3d.ShadowmaskChannel{Kind: render3d.ShadowmaskSpot, Index: i}
	}
}

func (r *Renderer) resolvePartShadowmaskChannels(lm *PartLightmap) [render3d.MaxShadowmaskChannels]render3d.ShadowmaskChannel {
	var out [render3d.MaxShadowmaskChannels]render3d.ShadowmaskChannel
	if lm == nil || lm.ShadowmaskTexture == nil || len(lm.ShadowmaskLights) == 0 || len(r.lmRuntime.lightSlots) == 0 {
		return out
	}
	n := min(len(lm.ShadowmaskLights), render3d.MaxShadowmaskChannels)
	for c := range n {
		if ch, ok := r.lmRuntime.lightSlots[lm.ShadowmaskLights[c]]; ok {
			out[c] = ch
		}
	}
	return out
}

func (r *Renderer) syncPartLightmapUniform(pd *partDraw, p *Part, world math3d.Mat4) error {
	if pd == nil || pd.lm == nil {
		return nil
	}
	next := pd.lm.Config()
	next.Model = world
	next.DisableDynamicDirectionalShadow = !r.lmRuntime.dirShadowMatchesLM
	if p != nil && p.Lightmap != nil {
		next.ShadowmaskChannels = r.resolvePartShadowmaskChannels(p.Lightmap)
	}
	return pd.lm.Update(r.dev, next)
}

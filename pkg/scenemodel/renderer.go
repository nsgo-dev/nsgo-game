package scenemodel

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// BaseColorGroup is the bind group of the base color texture and sampler in ShaderWGSL, after render3d's camera (render3d.CameraGroup), scene lights and environment (render3d.LightGroup) and per-draw uniform (render3d.PBRDrawGroup).
const BaseColorGroup = render3d.PBRDrawGroup + 1

const (
	sceneEnvUniformSize     = 48
	skyboxUniformSize       = 160
	sceneClusterBaseBinding = 16
	// sceneCSMBinding is the scene bind group binding of the cascaded shadow map's uniforms, after the four clustered local-light bindings. The cascades' depth atlas and comparison sampler take the directional map's bindings 6 and 7, because a renderer holds either a render3d.DirectionalShadowMap or a render3d.CascadedShadowMap, never both.
	sceneCSMBinding = sceneClusterBaseBinding + 4
)

var compiledWGSLCache sync.Map // map[string]*gpu.ShaderModule

// compileCachedWGSL caches compiled portable WGSL ShaderModules by source string so pipeline groups 1..15 and repeated NewRenderer calls do not re-parse identical shaders.
func compileCachedWGSL(src string) (*gpu.ShaderModule, error) {
	if cached, ok := compiledWGSLCache.Load(src); ok {
		mod := cached.(*gpu.ShaderModule)
		compiledWGSLSource.Store(mod, src)
		return mod, nil
	}
	mod, err := gpu.CompileWGSL(src)
	if err != nil {
		return nil, err
	}
	actual, _ := compiledWGSLCache.LoadOrStore(src, mod)
	m := actual.(*gpu.ShaderModule)
	compiledWGSLSource.Store(m, src)
	recordWGSLModuleSource(m, src)
	return m, nil
}

func rebindGroup1(src string, b0, b1, b2 int) string {
	s := strings.Replace(src, "@group(1) @binding(0)", fmt.Sprintf("@group(1) @binding(%d)", b0), 1)
	s = strings.Replace(s, "@group(1) @binding(1)", fmt.Sprintf("@group(1) @binding(%d)", b1), 1)
	s = strings.Replace(s, "@group(1) @binding(2)", fmt.Sprintf("@group(1) @binding(%d)", b2), 1)
	return s
}

// sceneDirShadowWGSL declares the directional shadow map at scene bindings 5, 6 and 7, render3d's cascaded shadow map helpers with their uniforms at sceneCSMBinding and their atlas and sampler read through bindings 6 and 7, and scene_dir_shadow, the directional visibility every lit scene shader uses.
func sceneDirShadowWGSL() string {
	dir := rebindGroup1(render3d.ShadowWGSLForGroup(render3d.LightGroup), 5, 6, 7)
	csm := render3d.CSMWGSLAt(render3d.LightGroup, sceneCSMBinding)
	for _, decl := range []string{
		fmt.Sprintf("@group(%d) @binding(%d) var csm_shadow_map: texture_depth_2d;\n", render3d.LightGroup, sceneCSMBinding+1),
		fmt.Sprintf("@group(%d) @binding(%d) var csm_shadow_sampler: sampler_comparison;\n", render3d.LightGroup, sceneCSMBinding+2),
	} {
		if !strings.Contains(csm, decl) {
			panic("scenemodel: render3d.CSMWGSLAt no longer declares " + decl)
		}
		csm = strings.Replace(csm, decl, "", 1)
	}
	csm = strings.ReplaceAll(csm, "csm_shadow_map", "shadow_map")
	csm = strings.ReplaceAll(csm, "csm_shadow_sampler", "shadow_sampler")
	return dir + "\n" + csm + sceneDirShadowFnWGSL
}

// sceneDirShadowFnWGSL is scene_dir_shadow, the directional visibility at world_pos with unit normal n: when scene_env.extra.w, the cascaded shadow strength, is positive, the cascades' visibility blended toward 1 by it; otherwise the single directional map's visibility, which carries its own strength.
const sceneDirShadowFnWGSL = `
fn scene_dir_shadow(world_pos: vec3<f32>, n: vec3<f32>) -> f32 {
	let csm_strength = scene_env.extra.w;
	if (csm_strength > 0.0) {
		let view_depth = -(camera.view * vec4<f32>(world_pos, 1.0)).z;
		return mix(1.0, csm_shadow_factor(world_pos, n, view_depth), csm_strength);
	}
	return sample_directional_shadow(world_pos, n);
}
`

func rebindProbeIBLDrawGroup(src string) string {
	g := fmt.Sprintf("@group(%d)", render3d.PBRDrawGroup)
	s := strings.Replace(src, g+" @binding(4)", g+" @binding(5)", 1)
	s = strings.Replace(s, g+" @binding(3)", g+" @binding(4)", 1)
	s = strings.Replace(s, g+" @binding(2)", g+" @binding(3)", 1)
	s = strings.Replace(s, g+" @binding(1)", g+" @binding(2)", 1)
	s = strings.Replace(s, g+" @binding(0)", g+" @binding(1)", 1)
	return s
}

// sceneTonemapWGSL provides portable exposure, tone mapping (None, Reinhard, ACES, Neutral, AgX) and sRGB encoding matching render3d.ApplyToneMap and render3d.ToneMapWGSL without exp or log2 builtins so NSGo's software GPU evaluates every operator identically to hardware backends.
const sceneTonemapWGSL = `
fn sm_tonemap_reinhard(c: vec3<f32>) -> vec3<f32> {
	return c / (vec3<f32>(1.0, 1.0, 1.0) + c);
}

fn sm_tonemap_aces(c: vec3<f32>) -> vec3<f32> {
	let num = c * (2.51 * c + vec3<f32>(0.03, 0.03, 0.03));
	let den = c * (2.43 * c + vec3<f32>(0.59, 0.59, 0.59)) + vec3<f32>(0.14, 0.14, 0.14);
	return clamp(num / den, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn sm_tonemap_neutral(color: vec3<f32>) -> vec3<f32> {
	let start_compression = 0.76;
	let desaturation = 0.15;
	let x = min(color.x, min(color.y, color.z));
	var offset: f32 = 0.04;
	if (x < 0.08) {
		offset = x - 6.25 * x * x;
	}
	var c = color - vec3<f32>(offset, offset, offset);
	let peak = max(c.x, max(c.y, c.z));
	if (peak < start_compression) {
		return clamp(c, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	}
	let d = 1.0 - start_compression;
	let new_peak = 1.0 - (d * d) / (peak + d - start_compression);
	c = c * (new_peak / peak);
	let g = 1.0 - 1.0 / (desaturation * (peak - new_peak) + 1.0);
	return clamp(mix(c, vec3<f32>(new_peak, new_peak, new_peak), vec3<f32>(g, g, g)), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
}

fn sm_agx_curve(x: vec3<f32>) -> vec3<f32> {
	let x2 = x * x;
	let x4 = x2 * x2;
	return 15.5 * x4 * x2
		- 40.14 * x4 * x
		+ 31.96 * x4
		- 6.868 * x2 * x
		+ 0.4298 * x2
		+ 0.1191 * x
		- vec3<f32>(0.00232, 0.00232, 0.00232);
}

fn sm_tonemap_agx(c: vec3<f32>) -> vec3<f32> {
	let inset = vec3<f32>(
		0.84247906 * c.x + 0.07843360 * c.y + 0.07922375 * c.z,
		0.04232824 * c.x + 0.87846864 * c.y + 0.07916613 * c.z,
		0.04237565 * c.x + 0.07843360 * c.y + 0.87914297 * c.z,
	);
	let min_ev = -12.47393;
	let inv_range = 0.06060606;
	let lx = clamp((log2(clamp(inset.x, 0.0001757761, 16.291573)) - min_ev) * inv_range, 0.0, 1.0);
	let ly = clamp((log2(clamp(inset.y, 0.0001757761, 16.291573)) - min_ev) * inv_range, 0.0, 1.0);
	let lz = clamp((log2(clamp(inset.z, 0.0001757761, 16.291573)) - min_ev) * inv_range, 0.0, 1.0);
	let curved = sm_agx_curve(vec3<f32>(lx, ly, lz));
	let outset = vec3<f32>(
		1.19687901 * curved.x - 0.09802088 * curved.y - 0.09902974 * curved.z,
		-0.05289685 * curved.x + 1.15190313 * curved.y - 0.09896118 * curved.z,
		-0.05297163 * curved.x - 0.09804345 * curved.y + 1.15107368 * curved.z,
	);
	let clamped = clamp(outset, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	return vec3<f32>(
		pow(clamped.x, 2.2),
		pow(clamped.y, 2.2),
		pow(clamped.z, 2.2),
	);
}

fn scene_tonemap_display(rgb: vec3<f32>, exposure: f32, op: f32) -> vec3<f32> {
	let exposed = clamp(max(rgb * exposure, vec3<f32>(0.0, 0.0, 0.0)), vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(65504.0, 65504.0, 65504.0));
	var mapped = clamp(exposed, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0));
	if (op >= 0.5 && op < 1.5) {
		mapped = sm_tonemap_reinhard(exposed);
	} else if (op >= 1.5 && op < 2.5) {
		mapped = sm_tonemap_aces(exposed);
	} else if (op >= 2.5 && op < 3.5) {
		mapped = sm_tonemap_neutral(exposed);
	} else if (op >= 3.5) {
		mapped = sm_tonemap_agx(exposed);
	}
	return mapped;
}

fn scene_tonemap_srgb(rgb: vec3<f32>, exposure: f32, op: f32) -> vec3<f32> {
	return linear_to_srgb(scene_tonemap_display(rgb, exposure, op));
}

fn sm_dither_8bit(rgb: vec3<f32>, frag_xy: vec2<f32>) -> vec3<f32> {
	let noise = fract(52.9829189 * fract(dot(floor(frag_xy), vec2<f32>(0.06711056, 0.00583715))));
	return clamp(rgb + vec3<f32>((noise - 0.5) / 255.0), vec3<f32>(0.0), vec3<f32>(1.0));
}

fn sm_tonemap_output(rgb: vec3<f32>, exposure: f32, op: f32, frag_xy: vec2<f32>, vis_y: u32) -> vec3<f32> {
	var out = scene_tonemap_srgb(rgb, exposure, op);
	if ((vis_y & 1048576u) != 0u) {
		out = linear_to_srgb(rgb);
	}
	if ((vis_y & 4194304u) != 0u) {
		out = sm_dither_8bit(out, frag_xy);
	}
	return out;
}
`

const sceneEnvDeclWGSL = `
struct SceneEnvUniform {
	params: vec4<f32>,   // x=exposure, y=tonemap_op, z=has_dir_shadow, w=has_point_shadow
	extra: vec4<f32>,    // x=has_spot_shadow, y=ShadingDepth near, z=ShadingDepth far, w=cascaded shadow strength (0 = single directional map)
	viewport: vec4<f32>, // x=inv_viewport_w, y=inv_viewport_h, z=sceneOutput bits for custom shaders, w=0
}

@group(1) @binding(3) var<uniform> fog: Fog;
@group(1) @binding(4) var<uniform> scene_env: SceneEnvUniform;
@group(1) @binding(14) var ssao_tex: texture_2d<f32>;
@group(1) @binding(15) var ssao_samp: sampler;
`

func buildShaderPreludeWGSL(fallback, colored bool) string {
	probeIBLWGSL := rebindProbeIBLDrawGroup(render3d.ProbeIBLWGSLForGroup(render3d.PBRDrawGroup))
	dirShadowWGSL := sceneDirShadowWGSL()
	spotShadowWGSL := rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10)
	pointShadowWGSL := rebindGroup1(render3d.PointShadowAtlasWGSLForGroup(render3d.LightGroup), 11, 12, 13)
	localLightsWGSL := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		localLightsWGSL = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}

	vertexStage := `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) local_pos: vec3<f32>,
	@location(4) local_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`
	if colored {
		vertexStage = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
	@location(4) local_pos: vec3<f32>,
	@location(5) local_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_pos = world.xyz;
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	out.uv = sm_transform_uv(in.uv, pbr_draw.uv_transform, pbr_draw.emissive.w);
	out.color = in.color;
	out.local_pos = in.pos;
	out.local_normal = in.normal;
	return out;
}
`
	}

	return render3d.CameraWGSL +
		render3d.DepthLayerWGSL + "\n" +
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
	draw_ext: vec4<f32>,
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
` + uvTransformWGSL + vertexStage + triplanarWeightsWGSL + baseColorSampleWGSL + pbrMapsSampleWGSL
}

// uvTransformWGSL transforms mesh UVs in glTF KHR_texture_transform order (T * R * S),
// decoding the counter-clockwise rotation packed into emissive.w alongside the alpha-blend flag.
const uvTransformWGSL = `
fn sm_transform_uv(uv: vec2<f32>, uv_transform: vec4<f32>, emissive_w: f32) -> vec2<f32> {
	let s = uv * uv_transform.xy;
	var rot = -emissive_w;
	if (emissive_w > 0.5) {
		rot = emissive_w - 1.0;
	}
	if (rot != 0.0) {
		let c = cos(rot);
		let sn = sin(rot);
		return vec2<f32>(c * s.x + sn * s.y, -sn * s.x + c * s.y) + uv_transform.zw;
	}
	return s + uv_transform.zw;
}
`

// triplanarWeightsWGSL computes normalized pow(abs(n), sharpness) weights (sharpness 4.0, matching render3d.DefaultTerrainTriplanarSharp) from an object-space normal with guards for degenerate, zero or overflowing normals, and packs the three projected plane UVs and blend weights into TriplanarSample.
const triplanarWeightsWGSL = `
struct TriplanarSample {
	uv_x: vec2<f32>,
	uv_y: vec2<f32>,
	uv_z: vec2<f32>,
	tw: vec3<f32>,
}

fn triplanar_weights(local_n: vec3<f32>, sharpness: f32) -> vec3<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let len2 = dot(local_n, local_n);
	if (len2 > 1e-12 && len2 < 1e30) {
		n = local_n / sqrt(len2);
	}
	let an = max(abs(n), vec3<f32>(0.0001, 0.0001, 0.0001));
	let sh = max(sharpness, 0.5);
	let pw = pow(an, vec3<f32>(sh, sh, sh));
	let sum = max(pw.x + pw.y + pw.z, 1e-6);
	return pw / sum;
}

fn triplanar_sample(local_pos: vec3<f32>, local_normal: vec3<f32>) -> TriplanarSample {
	let scale = pbr_draw.uv_transform.xy;
	let offset = pbr_draw.uv_transform.zw;
	var s: TriplanarSample;
	s.uv_x = vec2<f32>(local_pos.z, -local_pos.y) * scale + offset;
	s.uv_y = vec2<f32>(local_pos.x, local_pos.z) * scale + offset;
	s.uv_z = vec2<f32>(local_pos.x, -local_pos.y) * scale + offset;
	s.tw = triplanar_weights(local_normal, 4.0);
	return s;
}
`

// baseColorSampleWGSL samples base_tex either at mesh UVs or by object-space box projection when bit 17 (131072u) of pbr_draw.visibility.y is set.
const baseColorSampleWGSL = `
fn sample_base_color(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(base_tex, base_samp, s.uv_x) * s.tw.x + textureSample(base_tex, base_samp, s.uv_y) * s.tw.y + textureSample(base_tex, base_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(base_tex, base_samp, uv);
}
`

// pbrMapsSampleWGSL samples mr_tex, occlusion_tex and emissive_tex at mesh UVs or by the same object-space box projection as sample_base_color when bit 17 (131072u) of pbr_draw.visibility.y is set.
const pbrMapsSampleWGSL = `
fn sample_mr(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(mr_tex, mr_samp, s.uv_x) * s.tw.x + textureSample(mr_tex, mr_samp, s.uv_y) * s.tw.y + textureSample(mr_tex, mr_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(mr_tex, mr_samp, uv);
}

fn sample_occlusion(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(occlusion_tex, occlusion_samp, s.uv_x) * s.tw.x + textureSample(occlusion_tex, occlusion_samp, s.uv_y) * s.tw.y + textureSample(occlusion_tex, occlusion_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(occlusion_tex, occlusion_samp, uv);
}

fn sample_emissive(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> vec4<f32> {
	if ((pbr_draw.visibility.y & 131072u) != 0u) {
		let s = triplanar_sample(local_pos, local_normal);
		return textureSample(emissive_tex, emissive_samp, s.uv_x) * s.tw.x + textureSample(emissive_tex, emissive_samp, s.uv_y) * s.tw.y + textureSample(emissive_tex, emissive_samp, s.uv_z) * s.tw.z;
	}
	return textureSample(emissive_tex, emissive_samp, uv);
}
`

func coloredBaseExpr(body string, colored bool) string {
	if !colored {
		return body
	}
	return strings.Replace(body, "let base = pbr_draw.base_color * texel;", "let base = pbr_draw.base_color * texel * max(in.color, vec4<f32>(0.0));", 1)
}

const litFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout or alpha-hash discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let mr_texel = sample_mr(in.uv, in.local_pos, in.local_normal);
	let occlusion_texel = sample_occlusion(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	// glTF: roughness in green, metalness in blue, occlusion in red blended by its strength (visibility.w, as f32 bits), emission multiplied by the emissive texel.
	let metallic = pbr_draw.pbr_params.x * mr_texel.b;
	let roughness = pbr_draw.pbr_params.y * mr_texel.g;
	let mat_ao = 1.0 + bitcast<f32>(pbr_draw.visibility.w) * (occlusion_texel.r - 1.0);
	let emissive = pbr_draw.emissive.rgb * emissive_texel.rgb;
	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let geom_n = n;
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if ((pbr_draw.visibility.y & 262144u) == 0u) {
		if (scene_env.params.z > 0.5) {
			let dv = scene_dir_shadow(in.world_pos, n);
			dir_vis = vec3<f32>(dv, dv, dv);
		}
		if (scene_env.params.w > 0.5) {
			pt_vis = sample_point_shadow_atlas(in.world_pos, n);
		}
		if (scene_env.extra.x > 0.5) {
			spot_vis = sample_spot_shadow_atlas(in.world_pos, n);
		}
	}
	// Occlusion (material occlusion map times SSAO) darkens ambient and image-based light, never direct light.
	let ssao = textureSampleLevel(ssao_tex, ssao_samp, in.clip.xy * scene_env.viewport.xy, 0.0).r;
	let ao = mat_ao * ssao;
	// The coat is not normal mapped (glTF KHR_materials_clearcoat without clearcoatNormalTexture), so its lobe and Fresnel use the geometric normal geom_n.
	var lit = shade_pbr_clustered_clearcoat_layered_shadows(in.world_pos, n, geom_n, view_dir, base.rgb, metallic, roughness, pbr_draw.ext_params.x, pbr_draw.ext_params.y, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ao) + emissive;
	if (probe_ibl.params.x > 0.0) {
		lit = lit + evaluate_probe_ibl_clearcoat(in.world_pos, n, geom_n, view_dir, base.rgb, metallic, roughness, ao, pbr_draw.ext_params.x, pbr_draw.ext_params.y);
	}
	let fogged = select(apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog), lit, (pbr_draw.visibility.y & 524288u) != 0u);
`

// auxHelpersWGSL encodes the auxiliary passes' values, shared by the part, foliage and terrain shaders: aux_depth maps linear view depth through scene_env.extra.y (near) and .z (far) to white..black, aux_normal maps a unit normal from -1..1 to 0..1, and aux_object_id spreads the 24-bit ObjectIDColor value over red, green and blue. None of them is sRGB encoded, so an RGBA8 target stores exactly these values.
const auxHelpersWGSL = `
fn aux_depth(world_pos: vec3<f32>) -> vec4<f32> {
	let view_z = -(camera.view * vec4<f32>(world_pos, 1.0)).z;
	let d = clamp((view_z - scene_env.extra.y) / max(scene_env.extra.z - scene_env.extra.y, 0.000001), 0.0, 1.0);
	return vec4<f32>(vec3<f32>(1.0 - d), 1.0);
}

fn aux_normal(n: vec3<f32>) -> vec4<f32> {
	return vec4<f32>(n * 0.5 + vec3<f32>(0.5, 0.5, 0.5), 1.0);
}

fn aux_object_id(id: u32) -> vec4<f32> {
	return vec4<f32>(f32((id >> 16u) & 255u), f32((id >> 8u) & 255u), f32(id & 255u), 255.0) / 255.0;
}
`

// auxFragmentHeadWGSL opens the part and foliage fragment stage of the auxiliary passes with the same alpha-cutout, alpha-hash and visibility-dither discards as unlitFragmentBodyWGSL; a depth, normal or object-ID tail closes it.
const auxFragmentHeadWGSL = auxHelpersWGSL + `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout, alpha-hash or dither discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
`

const (
	depthFragmentBodyWGSL = auxFragmentHeadWGSL + `	return aux_depth(in.world_pos);
}
`
	normalFragmentBodyWGSL = auxFragmentHeadWGSL + `	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	return aux_normal(n);
}
`
	// objectIDFragmentBodyWGSL reads the value objectIDHash stored in the draw uniform's visibility.z (render3d.PBRDrawUniform.ObjectID).
	objectIDFragmentBodyWGSL = auxFragmentHeadWGSL + `	return aux_object_id(pbr_draw.visibility.z);
}
`
)

const (
	litFragmentTailWGSL = `	let display = sm_tonemap_output(fogged, scene_env.params.x, scene_env.params.y, in.clip.xy, pbr_draw.visibility.y);
	var alpha = 1.0;
	if (pbr_draw.emissive.w > 0.5) {
		alpha = base.a;
	}
	return vec4<f32>(display, alpha);
}
`
	linearFragmentTailWGSL = `	var alpha = 1.0;
	if (pbr_draw.emissive.w > 0.5) {
		alpha = base.a;
	}
	return vec4<f32>(fogged, alpha);
}
`
	materialUnlitFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout, alpha-hash or dither discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	let lit = base.rgb + pbr_draw.emissive.rgb * emissive_texel.rgb;
	let fogged = select(apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog), lit, (pbr_draw.visibility.y & 524288u) != 0u);
`
	unlitFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	// Sample in uniform control flow, before any cutout or alpha-hash discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	var alpha = 1.0;
	if (pbr_draw.emissive.w > 0.5) {
		alpha = base.a;
	}
	var out_srgb = linear_to_srgb(base.rgb + pbr_draw.emissive.rgb * emissive_texel.rgb);
	if ((pbr_draw.visibility.y & 4194304u) != 0u) {
		out_srgb = sm_dither_8bit(out_srgb, in.clip.xy);
	}
	return vec4<f32>(out_srgb, alpha);
}
`
)

var (
	shaderPreludeOnce         [4]sync.Once
	shaderPreludeVal          [4]string
	featuresShaderPreludeOnce [4]sync.Once
	featuresShaderPreludeVal  [4]string
)

func shaderPreludeIndex(fallback, colored bool) int {
	idx := 0
	if fallback {
		idx |= 1
	}
	if colored {
		idx |= 2
	}
	return idx
}

func shaderPreludeWGSL(fallback, colored bool) string {
	idx := shaderPreludeIndex(fallback, colored)
	shaderPreludeOnce[idx].Do(func() {
		shaderPreludeVal[idx] = buildShaderPreludeWGSL(fallback, colored)
	})
	return shaderPreludeVal[idx]
}

func featuresShaderPreludeWGSL(fallback, colored bool) string {
	idx := shaderPreludeIndex(fallback, colored)
	featuresShaderPreludeOnce[idx].Do(func() {
		featuresShaderPreludeVal[idx] = buildFeaturesShaderPreludeWGSL(fallback, colored)
	})
	return featuresShaderPreludeVal[idx]
}

// ShaderWGSL is the clustered-lighting shader module Renderer draws with in ShadingLit on devices with storage buffers: render3d metallic-roughness PBR lighting with directional/point/spot lights, clustered local lights, optional directional/point/spot shadows, per-object reflection probes and light probe SH irradiance (falling back to scene sky IBL), distance and height fog, exposure, tone mapping, and a base color texture.
var ShaderWGSL = shaderPreludeWGSL(false, false) + litFragmentBodyWGSL + litFragmentTailWGSL

// featureUniformSize is the byte size of a feature-enabled part's material uniform: render3d.MaterialFeatureUniform followed by render3d.MaterialLobeUniform, as SceneMaterialFeatures declares them.
const featureUniformSize = render3d.MaterialFeatureUniformSize + render3d.MaterialLobeUniformSize

// encodeFeatureUniform writes m's feature and lobe uniforms, followed by its specular layer when drawsSpecularLayer, into dst, which holds at least featureUniformBytes(&m) bytes, and returns dst[:featureUniformBytes(&m)].
func encodeFeatureUniform(m Material, dst []byte) []byte {
	m.FeatureUniform().Encode(dst[:render3d.MaterialFeatureUniformSize])
	m.LobeUniform().Encode(dst[render3d.MaterialFeatureUniformSize:featureUniformSize])
	n := featureUniformBytes(&m)
	if n > featureUniformSize {
		m.SpecularLayerUniform().Encode(dst[featureUniformSize:n])
	}
	return dst[:n]
}

const sceneMaterialFeaturesWGSL = `struct SceneMaterialFeatures {
	rim_aniso: vec4<f32>,
	backlight: vec4<f32>,
	sheen: vec4<f32>,
	subsurface: vec4<f32>,
	subsurface_radius: vec4<f32>,
}
`

func buildFeaturesShaderPreludeWGSL(fallback, colored bool) string {
	return shaderPreludeWGSL(fallback, colored) +
		render3d.MaterialFeaturesWGSL + "\n" + render3d.ClusteredFeaturesWGSL(fallback) + "\n" +
		render3d.ProbeIBLLobesWGSL +
		sceneMaterialFeaturesWGSL +
		`@group(3) @binding(8) var<uniform> mat_features: SceneMaterialFeatures;
`
}

const litFeaturesFragmentBodyWGSL = `
@fragment
fn fs_main(in: VertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {
	// Sample and compute screen-space derivatives in uniform control flow, before any cutout, alpha-hash or dither discard.
	let texel = sample_base_color(in.uv, in.local_pos, in.local_normal);
	let mr_texel = sample_mr(in.uv, in.local_pos, in.local_normal);
	let occlusion_texel = sample_occlusion(in.uv, in.local_pos, in.local_normal);
	let emissive_texel = sample_emissive(in.uv, in.local_pos, in.local_normal);
	let dp1 = dpdx(in.world_pos);
	let dp2 = dpdy(in.world_pos);
	let duv1 = dpdx(in.uv);
	let duv2 = dpdy(in.uv);
	// A solid subsurface wraps by its radius times the surface curvature, how far the unit normal turns per scene unit across the pixel quad; on a device whose derivatives are zero the curvature is unknown (-1).
	let ss_dp = length(fwidth(in.world_pos));
	let ss_curvature = select(-1.0, length(fwidth(normalize(in.world_normal))) / max(ss_dp, 1e-20), ss_dp > 0.0);
	let ss_wrap = material_subsurface_wrap_curved(mat_features.subsurface_radius.x, ss_curvature);
	let base = pbr_draw.base_color * texel;
	if (pbr_draw.pbr_params.z > 0.0 && base.a < pbr_draw.pbr_params.z) {
		discard;
	}
	if ((pbr_draw.visibility.y & 65536u) != 0u && base.a <= alpha_hash_threshold(in.clip.xy)) {
		discard;
	}
	let vis_dissolve = pbr_draw.visibility.y & 65535u;
	if (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {
		discard;
	}
	// glTF: roughness in green, metalness in blue, occlusion in red blended by its strength (visibility.w, as f32 bits), emission multiplied by the emissive texel.
	let metallic = pbr_draw.pbr_params.x * mr_texel.b;
	let roughness = pbr_draw.pbr_params.y * mr_texel.g;
	let mat_ao = 1.0 + bitcast<f32>(pbr_draw.visibility.w) * (occlusion_texel.r - 1.0);
	let emissive = pbr_draw.emissive.rgb * emissive_texel.rgb;
	var n = normalize(in.world_normal);
	if (pbr_draw.pbr_params.w > 0.5 && !front_facing) {
		n = -n;
	}
	let geom_n = n;
	let t_vec = material_tangent_frame(n, dp1, dp2, duv1, duv2, mat_features.rim_aniso.w);
	let view_dir = normalize(camera.eye.xyz - in.world_pos * camera.eye.w);
	var dir_vis = vec3<f32>(1.0, 1.0, 1.0);
	var pt_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if ((pbr_draw.visibility.y & 262144u) == 0u) {
		if (scene_env.params.z > 0.5) {
			let dv = scene_dir_shadow(in.world_pos, n);
			dir_vis = vec3<f32>(dv, dv, dv);
		}
		if (scene_env.params.w > 0.5) {
			pt_vis = sample_point_shadow_atlas(in.world_pos, n);
		}
		if (scene_env.extra.x > 0.5) {
			spot_vis = sample_spot_shadow_atlas(in.world_pos, n);
		}
	}
	// Occlusion (material occlusion map times SSAO) darkens ambient and image-based light, never direct light.
	let ssao = textureSampleLevel(ssao_tex, ssao_samp, in.clip.xy * scene_env.viewport.xy, 0.0).r;
	let ao = mat_ao * ssao;
	var lit = shade_pbr_clustered_features_lobes_layered_shadows_ao(in.world_pos, n, t_vec, view_dir, base.rgb, metallic, roughness, dir_vis, pt_vis, spot_vis, in.clip, pbr_draw.visibility.x, ao, mat_features.rim_aniso, mat_features.backlight.rgb, mat_features.sheen, mat_features.subsurface, ss_wrap) + emissive;
	if (probe_ibl.params.x > 0.0) {
		lit = lit + evaluate_probe_ibl_lobes(in.world_pos, n, view_dir, base.rgb, metallic, roughness, ao, mat_features.sheen, mat_features.subsurface, ss_wrap);
	}
	let fogged = select(apply_fog(lit, fog_camera_pos(in.world_pos), in.world_pos, fog), lit, (pbr_draw.visibility.y & 524288u) != 0u);
`

// Lit feature-enabled shaders (rim, backlight, anisotropy, sheen, subsurface) are assembled lazily in featureLitShader only for parts whose materials enable at least one feature, keeping ShaderWGSL and startup memory unchanged.

// normalMappedFeaturesWGSL turns a lit feature-enabled shader into its normal-mapped variant, moving mat_features to @binding(13) after the normal and height map bindings (8-12), and deriving anisotropy's tangent from the vertex tangent when valid.
func normalMappedFeaturesWGSL(src string, colored bool) (string, error) {
	const oldBinding = "@group(3) @binding(8) var<uniform> mat_features: SceneMaterialFeatures;\n"
	const newBinding = "@group(3) @binding(13) var<uniform> mat_features: SceneMaterialFeatures;\n"
	if !strings.Contains(src, oldBinding) {
		return "", fmt.Errorf("scenemodel: normal-mapped feature shader: missing %q", oldBinding)
	}
	src = strings.Replace(src, oldBinding, newBinding, 1)
	var err error
	if src, err = applyNormalMapWGSLEdits(src, colored); err != nil {
		return "", err
	}
	const oldTangent = "\tlet t_vec = material_tangent_frame(n, dp1, dp2, duv1, duv2, mat_features.rim_aniso.w);\n"
	const newTangent = `	var t_vec = material_tangent_frame(n, dp1, dp2, duv1, duv2, mat_features.rim_aniso.w);
	let vt = in.world_tangent.xyz - n * dot(n, in.world_tangent.xyz);
	if ((pbr_draw.visibility.y & 131072u) == 0u && dot(vt, vt) > 1e-12) {
		t_vec = material_rotate_tangent(n, normalize(vt), mat_features.rim_aniso.w);
	}
`
	if !strings.Contains(src, oldTangent) {
		return "", fmt.Errorf("scenemodel: normal-mapped feature shader: missing %q", oldTangent)
	}
	return strings.Replace(src, oldTangent, newTangent, 1), nil
}

// sceneSkyboxWGSL draws the scene's HDR/gradient skybox cubemap through the exact same exposure and tone mapping curve as ShaderWGSL.
const sceneSkyboxHeadWGSL = `struct SkyboxParams {
	inv_view_proj: mat4x4<f32>,
	exposure: f32,
	tonemap_op: f32,
	lod: f32,
	bg_intensity: f32,
	inv_rot0: vec4<f32>,
	inv_rot1: vec4<f32>,
	inv_rot2: vec4<f32>,
	cam_pos: vec4<f32>,
	ground_center: vec4<f32>,
}

@group(0) @binding(0) var<uniform> skybox: SkyboxParams;
@group(0) @binding(1) var skybox_tex: texture_cube<f32>;
@group(0) @binding(2) var skybox_sampler: sampler;

fn linear_to_srgb_channel(c: f32) -> f32 {
	let x = clamp(c, 0.0, 1.0);
	if (x <= 0.0031308) {
		return 12.92 * x;
	}
	return 1.055 * pow(x, 1.0 / 2.4) - 0.055;
}

fn linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		linear_to_srgb_channel(rgb.x),
		linear_to_srgb_channel(rgb.y),
		linear_to_srgb_channel(rgb.z),
	);
}
` + sceneTonemapWGSL + `
fn skybox_project_grounded(origin: vec3<f32>, dir: vec3<f32>, center: vec3<f32>, height: f32, radius: f32) -> vec3<f32> {
	if (radius <= 0.0) {
		return dir;
	}
	let h = max(height, 0.0);
	let dome_center = vec3<f32>(center.x, center.y + h, center.z);
	let p = origin - dome_center;
	let b = dot(p, dir);
	let c = dot(p, p) - radius * radius;
	let disc = b * b - c;

	var has_t = false;
	var t = 0.0;
	if (disc >= 0.0) {
		let t_sphere = -b + sqrt(disc);
		if (t_sphere > 0.0) {
			t = t_sphere;
			has_t = true;
		}
	}
	if (dir.y < -1e-6 && p.y > -h) {
		let t_plane = (-h - p.y) / dir.y;
		if (t_plane > 0.0 && (!has_t || t_plane < t)) {
			t = t_plane;
			has_t = true;
		}
	}
	if (!has_t) {
		return dir;
	}
	let sample_vec = p + dir * t;
	if (dot(sample_vec, sample_vec) < 1e-12) {
		return dir;
	}
	return normalize(sample_vec);
}

fn skybox_rotate_dir(d: vec3<f32>) -> vec3<f32> {
	let r = vec3<f32>(
		dot(skybox.inv_rot0.xyz, d),
		dot(skybox.inv_rot1.xyz, d),
		dot(skybox.inv_rot2.xyz, d),
	);
	if (dot(r, r) < 1e-12) {
		return d;
	}
	return r;
}

struct SkyboxVertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) dir: vec3<f32>,
	@location(1) origin: vec3<f32>,
}

@vertex
fn vs_skybox(@builtin(vertex_index) vid: u32) -> SkyboxVertexOut {
	var ndc = vec2<f32>(-1.0, -1.0);
	if (vid == 1u) {
		ndc = vec2<f32>(3.0, -1.0);
	} else if (vid == 2u) {
		ndc = vec2<f32>(-1.0, 3.0);
	}
	var out: SkyboxVertexOut;
	out.pos = vec4<f32>(ndc, 1.0, 1.0);
	if (skybox.inv_rot2.w > 0.5) {
		let p0 = (skybox.inv_view_proj * vec4<f32>(ndc, 0.0, 1.0)).xyz;
		let p1 = (skybox.inv_view_proj * vec4<f32>(ndc, 1.0, 1.0)).xyz;
		out.origin = skybox.cam_pos.xyz + p0;
		out.dir = p1 - p0;
	} else if (skybox.inv_rot2.w < -0.5) {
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
`

const sceneSkyboxWGSL = sceneSkyboxHeadWGSL + `
@fragment
fn fs_skybox(in: SkyboxVertexOut) -> @location(0) vec4<f32> {
	let world_dir = normalize(in.dir);
	let proj_dir = skybox_project_grounded(in.origin, world_dir, skybox.ground_center.xyz, skybox.inv_rot0.w, skybox.inv_rot1.w);
	let dir = skybox_rotate_dir(proj_dir);
	let sampled = textureSampleLevel(skybox_tex, skybox_sampler, dir, skybox.lod);
	return vec4<f32>(scene_tonemap_srgb(sampled.rgb * skybox.bg_intensity, skybox.exposure, skybox.tonemap_op), 1.0);
}
`

const sceneSkyboxLinearWGSL = sceneSkyboxHeadWGSL + `
@fragment
fn fs_skybox(in: SkyboxVertexOut) -> @location(0) vec4<f32> {
	let world_dir = normalize(in.dir);
	let proj_dir = skybox_project_grounded(in.origin, world_dir, skybox.ground_center.xyz, skybox.inv_rot0.w, skybox.inv_rot1.w);
	let dir = skybox_rotate_dir(proj_dir);
	let sampled = textureSampleLevel(skybox_tex, skybox_sampler, dir, skybox.lod);
	return vec4<f32>(sampled.rgb * skybox.bg_intensity, 1.0);
}
`

// Shadow map sizes Renderer uses when RendererOptions leaves them zero.
const (
	// DefaultShadowResolution is the default width and height in texels of the directional and spot shadow maps (RendererOptions.ShadowResolution).
	DefaultShadowResolution uint32 = 512
	// DefaultPointShadowResolution is the default width and height in texels of each point shadow cube face (RendererOptions.PointShadowResolution).
	DefaultPointShadowResolution uint32 = 256
)

// validShadowResolution reports whether res is 0 or a power of two in [render3d.MinShadowResolution, render3d.MaxShadowResolution].
func validShadowResolution(res uint32) bool {
	return res == 0 || (res >= render3d.MinShadowResolution && res <= render3d.MaxShadowResolution && res&(res-1) == 0)
}

func validCookieTileSize(size uint32) bool {
	return size == 0 || (size >= render3d.MinCookieTileSize && size <= render3d.MaxCookieTileSize && size&(size-1) == 0)
}

// CookieTileSizeForQuality returns the spot light projector cookie atlas tile size in texels for preset: 128 for Low (ResolutionScale <= 0.5 or AtlasScale <= 0.5), 256 for Medium (or the zero preset), and 512 for High (full resolution and atlas scale). Pass the result as RendererOptions.CookieTileSize.
func CookieTileSizeForQuality(preset quality.Preset) uint32 {
	if preset.ResolutionScale <= 0 {
		return render3d.DefaultCookieTileSize
	}
	if preset.ResolutionScale <= 0.5 || (preset.AtlasScale > 0 && preset.AtlasScale <= 0.5) {
		return 128
	}
	if preset.ResolutionScale >= 1 && (preset.AtlasScale == 0 || preset.AtlasScale >= 1) {
		return 512
	}
	return render3d.DefaultCookieTileSize
}

// RendererOptions configures NewRenderer.
type RendererOptions struct {
	// Label prefixes the debug labels of the GPU resources; empty is "scenemodel".
	Label string
	// ColorFormat is the color attachment's format; gpu.FormatUndefined is the device's surface format.
	ColorFormat gpu.TextureFormat
	// DepthFormat is the depth attachment's format, which every pass the renderer draws in must have; gpu.FormatUndefined is gpu.FormatDepth24Plus.
	DepthFormat gpu.TextureFormat
	// SampleCount is the MSAA sample count of the color and depth attachments every pass the renderer draws in has, such as a render3d.MSAATarget's SampleCount or the sample count given to gpu.NewSoftwareRendererFromConfig. 0 and 1 mean single-sampled; 2 and above go through render3d.ClampSampleCount, which gives 4 on a device with Features.MSAA4x and 1 otherwise, as render3d.NewMSAATarget does. Renderer.SampleCount reports the resolved count. NSGo skips a draw whose pipeline's sample count differs from the pass's, so a pass with another sample count draws nothing. Built.Environment.Antialiasing.SampleCount() is the count the scene's environment asks for. A Built with local fog volumes or environment.ssr enabled needs a single-sampled renderer, because those passes sample scene color or depth.
	SampleCount int
	// Retained keeps CPU copies of the buffers and textures so NSGo recreates them after a device loss (gpu.BufferDesc.Retained).
	Retained bool
	// DisableOcclusion disables CPU software occlusion culling even when Built holds occluders.
	DisableOcclusion bool
	// OcclusionWidth and OcclusionHeight configure the software render3d.OcclusionBuffer resolution; non-positive values use render3d's defaults (128x72).
	OcclusionWidth, OcclusionHeight int
	// LODHysteresis overrides the relative deadband [0, 0.5] used by render3d.Queue for LOD selection; 0 uses Built.LODHysteresis.
	LODHysteresis float32
	// LODCrossFade sets the relative transition band width [0, 0.5] used by render3d.Queue for smooth complementary Bayer-dithered LOD cross-fading (#4290); 0 disables queue-wide cross-fading.
	LODCrossFade float32
	// LinearOutput compiles linear HDR shaders (no tone mapping or sRGB encode) for rendering into a floating-point target such as FormatRGBA16Float when baking reflection or light probes.
	LinearOutput bool
	// DisableProbes excludes baked local reflection probes and light probe grids from shading (still keeping direct lights, shadows, sky and emissives), used when baking or rebaking probes.
	DisableProbes bool
	// OutlinePixelScale multiplies the width of every screen-space outline (Material.OutlineScreen), which is otherwise in pixels of the render target, for a render at OutlinePixelScale times the output resolution that is downsampled afterwards (supersampling), so outlines keep their width in the output, as Camera.DepthOfField's pixelScale does for blur. World-space outlines ignore it. A non-positive or non-finite value means 1.
	OutlinePixelScale float32
	// DisableOutlines skips the inverted-hull outline pass and avoids building smoothed outline meshes or pipelines, used when baking reflection and light probes.
	DisableOutlines bool
	// ClusterConfig configures the internal render3d.ClusteredLightSystem used for unshadowed point and spot lights; the zero value uses render3d.DefaultClusterConfig() (and falls back automatically to the uniform-buffer fallback path if the device's MaxStorageBufferBindingSize cannot fit the default storage buffers).
	ClusterConfig render3d.ClusterConfig
	// ShadowResolution is the width and height in texels of the directional and spot shadow maps; 0 uses DefaultShadowResolution. Non-zero values must be a power of two in [render3d.MinShadowResolution, render3d.MaxShadowResolution].
	ShadowResolution uint32
	// PointShadowResolution is the width and height in texels of each of a point shadow map's six cube faces; 0 uses DefaultPointShadowResolution. Non-zero values must be a power of two in [render3d.MinShadowResolution, render3d.MaxShadowResolution].
	PointShadowResolution uint32
	// CookieTileSize sets the width and height in texels of each tile in the spot light projector cookie atlas; 0 uses render3d.DefaultCookieTileSize (256), or pass CookieTileSizeForQuality(preset). Non-zero values must be a power of two in [render3d.MinCookieTileSize, render3d.MaxCookieTileSize].
	CookieTileSize uint32
	// PrecompileUnlit creates the unlit pipeline set during renderer construction so the first SetShading(ShadingUnlit) does not compile on a frame.
	PrecompileUnlit bool
	// Uploader optionally streams GPU meshes and textures for dynamically added objects (Renderer.Add) across frames within its per-frame byte budget so spawning a large prefab does not stall the frame. When nil, Renderer.Add uploads synchronously and Handle.Ready is immediately true. NewRenderer uploads the initial Built synchronously unless SceneUploader is set. The caller owns Uploader and drives it via Uploader.Step each frame.
	Uploader *render3d.Uploader
	// SceneUploader streams the initial Built as Uploader streams what Renderer.Add brings: NewRenderer queues its meshes and textures and returns before they are uploaded, so that opening a large scene does not stop the interface. Until Renderer.SceneReady reports true, the objects of the scene are not drawn; its sky, lights and fog are. The caller owns it, drives it via Uploader.Step each frame, and may close it once the scene is ready. It can be the same as Uploader. Set UploaderOptions.MaxDecodedBytes, as a whole scene is queued at once. A scene with terrain is uploaded synchronously all the same.
	SceneUploader *render3d.Uploader
	// FogVolumeShadowSamples sets how many points along each local fog volume ray sample the directional shadow map for light shafts (0 disables shadow sampling; capped at render3d.MaxFogVolumeShadowSamples).
	FogVolumeShadowSamples int
	// DisableGPUSkinning forces skinned meshes onto the CPU vertex-skinning fallback path instead of GPU bone-texture skinning (useful for diagnostics or when testing CPU skinning parity).
	DisableGPUSkinning bool
	// ColoredShadows enables an RGB transmittance shadow pass for transmissive and colored transparent casters on directional lights even when LightDoc.Shadow.Colored is false.
	ColoredShadows bool
}

// ShadowMapInfo reports one shadow map's state after the most recent Renderer.Prepare or Renderer.PrepareScene call. Resolution is the width and height in texels of the directional map, of one directional cascade, of one spot atlas tile, or of one point cube face, and AtlasWidth and AtlasHeight are those of the depth texture holding the map's tiles (the cascade atlas when the directional map is cascaded). TileCount is the number of active spot shadow atlas tiles (0..render3d.MaxShadowedSpotLights) on Spot, the cascade count when a cascaded Directional map is active, 1 when a single Directional map or Point is active, and 0 when inactive. Dropped is the number of visible, enabled shadow-casting lights of that kind that exceeded the shadow budget and were lit without shadows. Extent and TexelSize are populated for an active directional map, from its nearest cascade when it is cascaded, and are zero for spot and point maps. Cascades describes the first TileCount cascades of an active cascaded directional map and is zero otherwise.
type ShadowMapInfo struct {
	Active      bool
	Resolution  uint32
	TileCount   int
	Dropped     int
	Extent      float32
	TexelSize   float32
	AtlasWidth  uint32
	AtlasHeight uint32
	Cascades    [render3d.MaxCascades]ShadowCascadeInfo
}

// ShadowCascadeInfo describes one cascade of a cascaded directional shadow map (LightDoc.Shadow.Cascades) in ShadowMapInfo.Cascades.
type ShadowCascadeInfo struct {
	// Near and Far are the camera view depths, in world units, the cascade shadows.
	Near, Far float32
	// TexelSize is the world-space width of one of the cascade's shadow map texels.
	TexelSize float32
}

// ShadowInfo reports which scene shadow maps were written for the most recent prepared frame. It is a snapshot and remains unchanged until the next Prepare call.
type ShadowInfo struct {
	Directional ShadowMapInfo
	Spot        ShadowMapInfo
	Point       ShadowMapInfo
}

// Shading says how Renderer shades the parts it draws (Renderer.SetShading).
type Shading uint8

const (
	// ShadingLit lights lit parts with the render3d.LightRig given to Prepare (or built.LightRig via PrepareScene), plus the scene's environment; parts whose Material.Unlit is true draw at their textured base color plus emissive without lighting, shadows, IBL or probes while still receiving fog, exposure and tone mapping (and casting shadows according to castShadow). It is a Renderer's shading until SetShading changes it.
	ShadingLit Shading = iota
	// ShadingUnlit draws every part at its textured base color plus its emissive color and ignores the lights, as an editor's unlit view shows a scene.
	ShadingUnlit
	// ShadingDepth writes linear view depth mapped to the range SetDepthRange sets (the camera's near and far planes by default), with near white and far and the background black.
	ShadingDepth
	// ShadingNormal writes the world-space geometric normal, flipped on the back of a double-sided part, encoded from -1..1 to 0..1, on a (128, 128, 128) background.
	ShadingNormal
	// ShadingObjectID writes each scene object as the flat color ObjectIDColor returns for its ID, on a black background.
	ShadingObjectID

	// shadingCount is the number of Shading values, the size of the per-shading pipeline arrays.
	shadingCount = iota
)

// auxiliary reports whether s is one of the auxiliary passes (depth, normal, object ID), which skip lighting, shadows, sky, fog, fog volumes, decals and alpha-blended parts.
func (s Shading) auxiliary() bool {
	return s == ShadingDepth || s == ShadingNormal || s == ShadingObjectID
}

// String returns the command-line name of the shading mode, or "Shading(n)" for any other value.
func (s Shading) String() string {
	switch s {
	case ShadingLit:
		return "lit"
	case ShadingUnlit:
		return "unlit"
	case ShadingDepth:
		return "depth"
	case ShadingNormal:
		return "normal"
	case ShadingObjectID:
		return "id"
	}
	return fmt.Sprintf("Shading(%d)", uint8(s))
}

type partDraw struct {
	drawBuf  *gpu.Buffer
	probeBuf *gpu.Buffer
	group    *gpu.BindGroup
	tex0     *gpu.Texture
	tex1     *gpu.Texture
	texSky   *gpu.Texture
	lm       *render3d.GPUPBRLightmap
	// lmDecals is the lit decal lightmap pipelines' render3d.PBRLightmapGroup bind group, which they bind instead of lm's (newLightmapDecalGroup).
	lmDecals *gpu.BindGroup
	// lmDrawGroup is the extended PBRLightmapGroup bind group binding lightmap, directional lightmap, shadowmask, optional lit decals, and reflection-probe/sky specular IBL (lightmap_shadowmask.go).
	lmDrawGroup *gpu.BindGroup
	lmTex0      *gpu.Texture
	lmTex1      *gpu.Texture
	lmTexSky    *gpu.Texture
	// transGroup is a transmissive part's bind group for the transmissive pipelines, made for the probe textures and material bind group it records.
	transGroup  *gpu.BindGroup
	transTex0   *gpu.Texture
	transTex1   *gpu.Texture
	transTexSky *gpu.Texture
	transMat    *gpu.BindGroup
	clip        *partClipDraw
	// slotUVs is how the part draws maps with UVs of their own, which syncPartSlotUVs decides in each Prepare.
	slotUVs slotUVDraw
	// Cached draw & probe uniform upload state so steady-state PrepareScene skips redundant GPU WriteBuffer calls and NormalMatrix inversions.
	drawUploaded   []byte
	drawWritten    bool
	lastWorld      math3d.Mat4
	lastNormalMat  math3d.Mat4
	lastWorldValid bool
	probeSeq       uint64
	probeUploaded  []byte
	probeWritten   bool
}

type crossFadeDraw struct {
	pd     partDraw
	trans  bool
	tinted bool
}

// Renderer draws a Built scene's drawables, lights, shadows, reflection probes, light probe grids and environment on a gpu.Device, culled and ordered by a render3d.Queue (frustum culling, software occlusion culling when Built has occluders, LOD selection with hysteresis, opaque surfaces front to back by pipeline, material and mesh, blended ones back to front). Each frame, call PrepareScene (or Prepare with custom lights), call RecordShadows before the main render pass when any light casts shadows, and call DrawSky and Draw inside the render pass. Its GPU resources belong to the scope given to NewRenderer, or are released by Close. Use it from the engine goroutine, like the device.
type Renderer struct {
	built *Built
	// decals and reflectionProbes are the base Built's Decals and ReflectionProbes when the renderer was created, which its decal and probe resources follow by index while Built.SetDataLayer adds and removes entries of the Built's own lists.
	decals            []*Decal
	reflectionProbes  []*ReflectionProbe
	planarProbes      []*PlanarReflectionProbe
	planarStates      []planarProbeState
	planarMesh        *render3d.GPUMesh
	planarOpaqueDraws []render3d.ResolvedDraw
	planarReflectPass bool
	planarSkipObject  string
	preparedCam       scene3d.Camera
	hasPreparedCam    bool
	// dataLayerHandles maps each segment of objects Built.SetDataLayer loaded to the handle the renderer added for it, the zero Handle for one already in the Built when the renderer was created; dataLayerRevision is the Built's data-layer revision they reflect.
	dataLayerHandles  map[*dataLayerSegment]Handle
	dataLayerRevision uint64

	dev           *gpu.Device
	pipelineCache *gpu.PipelineCache
	// skipSky makes DrawSky draw nothing and HasSky report false, for an ImageRenderer with RenderImageOptions.TransparentBackground.
	skipSky bool

	cam *render3d.CameraBuffer
	// frame pairs cam with the frame uniform block that custom shader materials read at render3d.CameraGroup (frame.time, frame.delta, frame.frame); frameTime is the scene time of the last frame written to it, frameCount how many frames were written and frameStarted whether one was.
	frame                 *render3d.FrameBuffer
	frameTime             time.Duration
	frameCount            uint32
	frameStarted          bool
	clustered             *render3d.ClusteredLightSystem
	sceneLayout           *gpu.BindGroupLayout
	sceneGroup            *gpu.BindGroup
	sceneGroupWhite       *gpu.BindGroup
	sceneGroupAO          *gpu.BindGroup
	sceneCasterGroup      *gpu.BindGroup // the scene bind group with dummyDepth in place of the shadow maps, which a custom caster whose shader calls the scene include binds at customSceneGroup in the shadow passes that render into those maps; built on first use and closed with sceneGroupWhite
	fogBuf                *gpu.Buffer
	envBuf                *gpu.Buffer
	dirShadowBuf          *gpu.Buffer
	csmDummyBuf           *gpu.Buffer // zero CSM uniforms bound at sceneCSMBinding when the renderer has no cascaded shadow map
	spotShadowBuf         *gpu.Buffer
	ptShadowBuf           *gpu.Buffer
	dummyCube             *render3d.GPUCubemap
	iblCube               *render3d.GPUCubemap
	probeCubes            []*render3d.GPUCubemap
	dummyDepth            *gpu.Texture
	shadowSampler         *gpu.Sampler
	ssaoWhiteTex          *gpu.Texture
	ssaoSampler           *gpu.Sampler
	ssaoBoundTex          *gpu.Texture
	ssaoDepthTex          *gpu.Texture
	ssaoDepthW            uint32
	ssaoDepthH            uint32
	ssaoPass              *render3d.SSAOPass
	clip                  sceneClipState
	ssaoCamProj           math3d.Mat4
	ssaoCamNear           float32
	ssaoCamFar            float32
	depthPipes            [6]*gpu.Pipeline
	depthMaskPipes        [6]*gpu.Pipeline
	depthColoredPipes     [6]*gpu.Pipeline
	depthColoredMaskPipes [6]*gpu.Pipeline
	terrainDepthPipe      *gpu.Pipeline
	foliageDepthPipes     [3]*gpu.Pipeline
	foliageDepthMaskPipes [3]*gpu.Pipeline

	projectorTextures    map[*Texture]*render3d.GPUTexture
	projectorUploadCount uint64
	cookieAtlasEpoch     uint64

	dirShadow           *render3d.DirectionalShadowMap
	csm                 *render3d.CascadedShadowMap // replaces dirShadow when the first shadow-casting directional light sets shadow.cascades
	vsmShadow           *render3d.VSMShadowMap      // replaces dirShadow when the first shadow-casting directional light sets shadow.filter: vsm
	transShadow         *render3d.TransmissiveShadowMap
	sceneDropTex        uint8
	csmFrame            render3d.CSMFrame // the cascades fitted by the most recent prepared frame
	csmStrength         float32           // scene_env.extra.w: the cascaded shadow's opacity while it is active, else 0
	spotShadow          *render3d.SpotShadowAtlas
	pointShadow         *render3d.PointShadowAtlas
	dirShadowActive     bool
	spotShadowActive    bool
	ptShadowActive      bool
	spotShadowTileCount int
	ptShadowTileCount   int
	dirShadowDropped    int
	spotShadowDropped   int
	ptShadowDropped     int
	dirShadowExtent     float32
	dirShadowMask       uint32
	spotShadowMasks     [render3d.MaxShadowedSpotLights]uint32
	ptShadowMasks       [render3d.MaxShadowedPointLights]uint32
	dirLightLayerMask   uint32
	ptLightLayerMask    uint32

	skyPipe    *gpu.Pipeline
	skyLayout  *gpu.BindGroupLayout
	skyUniform *gpu.Buffer
	skyCube    *render3d.GPUCubemap
	skyGroup   *gpu.BindGroup
	skyPMREM   *skyPMREMState
	// skyUploaded is the Built.Environment.SkyCubemap last written to skyCube, so Prepare rewrites the texture only after a game changes the sky (Environment.SetGradientSky).
	skyUploaded *render3d.HDRCubemap
	envCtrl     envControlsState

	drawLayout *gpu.BindGroupLayout
	// texLayout is the material bind group at BaseColorGroup: the base color, metallic-roughness, occlusion and emissive textures, each followed by its sampler.
	texLayout *gpu.BindGroupLayout
	// featureTexLayout and featureNormalTexLayout extend texLayout / normalTexLayout lazily with SceneMaterialFeatures when a part enables rim, backlight, anisotropy, sheen or subsurface.
	featureTexLayout       *gpu.BindGroupLayout
	featureNormalTexLayout *gpu.BindGroupLayout
	// featureLobeTexLayout and featureLobeNormalTexLayout add a lobe map array and its sampler to them lazily when a part's sheen or subsurface samples textures (lobemaps.go).
	featureLobeTexLayout       *gpu.BindGroupLayout
	featureLobeNormalTexLayout *gpu.BindGroupLayout
	// clearcoatTexLayout and clearcoatNormalTexLayout add a linear clearcoat map array, sampler, and params uniform lazily when a part's clearcoat samples textures (clearcoatmaps.go).
	clearcoatTexLayout       *gpu.BindGroupLayout
	clearcoatNormalTexLayout *gpu.BindGroupLayout
	terrainLayout            *gpu.BindGroupLayout
	// terrainIDLayout is the terrainObjectIDGroup layout of the ShadingObjectID terrain pipeline (ensureTerrainObjectIDGroups).
	terrainIDLayout *gpu.BindGroupLayout
	// foliageDrawLayout extends drawLayout with binding 6 (FoliageAnimUniform) for instanced foliage vertex deformation.
	foliageDrawLayout      *gpu.BindGroupLayout
	foliageShadowVPLayout  *gpu.BindGroupLayout
	foliageShadowVPBuf     *gpu.Buffer
	foliageShadowVPGroup   *gpu.BindGroup
	foliageShadowVPAlign   uint64
	foliageShadowSlot      uint32
	foliageShadowPipes     [3]*gpu.Pipeline
	foliageShadowMaskPipes [3]*gpu.Pipeline
	outlineEnvLayout       *gpu.BindGroupLayout
	outlineViewportBuf     *gpu.Buffer
	outlineEnvGroup        *gpu.BindGroup
	outlineMatLayout       *gpu.BindGroupLayout
	// pipes holds the pipeline of each PipelineID (bits 0-6, without normalMapPipelineBit, coloredPipelineBit or featurePipelineBit) for each Shading, in groups of eight that share every bit above alpha, sidedness and unlit (pipelineGroup): group 0 (IDs 0-7: 0-3 lit, 4-7 unlit) made with the shading (the ones of a shading other than lit on the first SetShading to it), and every other group (mirroredPipeline and the cull and depth bits of DrawPipeline) on the first part drawn with it.
	pipes [shadingCount][pipelineIDs]*gpu.Pipeline
	// coloredPipes holds the vertex-colored (render3d.ColoredVertexLayout) variants of pipes, compiled lazily per pipeline group only when a part with COLOR_0 is prepared.
	coloredPipes [shadingCount][pipelineIDs]*gpu.Pipeline
	// featurePipes, featureColoredPipes, featureNormalPipes and featureNormalColoredPipes hold the lit rim/backlight/anisotropy pipeline variants (indexed by litPipeIndex), created lazily per pipeline group only when a part enables at least one feature.
	featurePipes              [litPipelineIDs]*gpu.Pipeline
	featureColoredPipes       [litPipelineIDs]*gpu.Pipeline
	featureNormalPipes        [litPipelineIDs]*gpu.Pipeline
	featureNormalColoredPipes [litPipelineIDs]*gpu.Pipeline
	// featureLobePipes holds the lobe-mapped variants of the four and their specular-layer variants, indexed by featureLobeVariant.
	featureLobePipes [8][litPipelineIDs]*gpu.Pipeline
	// clearcoatPipes holds the clearcoat-mapped variants of the lit pipeline, indexed by featurePipeVariant.
	clearcoatPipes [4][litPipelineIDs]*gpu.Pipeline
	outlinePipes   [2][2]*gpu.Pipeline
	terrainPipes   [shadingCount]*gpu.Pipeline
	// foliagePipes holds the foliage pipeline of DrawPipeline IDs 0 to 7 and of every other ID a foliage part of the Built uses, for each Shading.
	foliagePipes [shadingCount][pipelineIDs]*gpu.Pipeline
	// pipeGroups has bit g set once an uncolored part drawn with pipeline group g was prepared, and coloredPipeGroups once a colored part in group g was prepared, so SetShading makes the matching groups for the new shading too.
	pipeGroups              uint16
	coloredPipeGroups       uint16
	unlitPipeGroups         uint16
	unlitColoredPipeGroups  uint16
	normalPipeGroups        uint16
	normalColoredPipeGroups uint16
	// toonPipes holds the ShadingLit cel-shading pipelines of each lit PipelineID (indexed by litPipeIndex) for MaterialToon parts, uncolored at index 0 and vertex-colored at 1 (toonPipeIndex), made per pipeline group on the first toon part prepared with it; toonPipeGroups has bit g set once such a part in group g was prepared, so SetShading(ShadingLit) makes them too.
	toonPipes       [2][litPipelineIDs]*gpu.Pipeline
	toonPipeGroups  [2]uint16
	mtoonTexLayout  *gpu.BindGroupLayout
	mtoonPipes      [2][litPipelineIDs]*gpu.Pipeline
	mtoonPipeGroups [2]uint16
	mtoonParts      map[*Part]*mtoonPartGPU
	mtoonMapCache   map[mtoonTexKey]*sharedMToonMaps
	surfaceMaps     *surfaceMapRendererState
	shading         Shading
	// depthNear and depthFar are the ShadingDepth range SetDepthRange set; a zero depthFar means the camera's planes (depthRange).
	depthNear float32
	depthFar  float32
	// cx, label and opts are what the pipelines SetShading makes need.
	cx                *core.Scope
	label             string
	opts              RendererOptions
	callerColorFormat gpu.TextureFormat
	callerSampleCount int
	bloomPost         *PostTarget
	uploader          *render3d.Uploader
	sceneSlot         uint32       // of the handle that holds the initial Built
	unpacking         *unpackAhead // set while setup uploads the scene's textures
	closed            bool
	// autoExpDT is the time AdvanceAutoExposure accumulated for the next RecordScene to adapt auto exposure over; 0 converges instead.
	autoExpDT float32

	white          *render3d.GPUTexture
	defaultSampler *render3d.GPUSampler
	meshes         []*sharedMesh
	meshByKey      map[meshResKey]uint32
	freeMeshSlots  []uint32
	materials      []*sharedMaterial
	matByKey       map[materialResKey]uint32
	freeMatSlots   []uint32
	textures       map[textureResKey]*sharedTexture
	samplers       map[render3d.SamplerOptions]*sharedSampler
	terrains       []gpuTerrain

	// Transmissive rendering resources, made lazily the first time a frame plans a lit part whose Material.Transmission is above 0.
	transBG         *render3d.TransmissionBackground
	transDrawLayout *gpu.BindGroupLayout
	transMod        *gpu.ShaderModule
	transPipes      [pipelineIDs]*gpu.Pipeline
	transSnapshot   *gpu.Texture
	transSnapW      uint32
	transSnapH      uint32
	transSnapFmt    gpu.TextureFormat
	transCopyLayout *gpu.BindGroupLayout
	transCopySamp   *gpu.Sampler
	transCopyPipe   *gpu.Pipeline
	transCopyFmt    gpu.TextureFormat
	transCopyGroup  *gpu.BindGroup
	transCopySrc    *gpu.Texture
	// transPrepass is RecordTransmissionBackground's target and transFrameBG the background Draw samples this frame, nil until RecordScene, CaptureFrame or RecordTransmissionBackground records one.
	transPrepass *gpu.RenderTarget
	transFrameBG *gpu.Texture
	// Transmissive parts behind one another on the screen are drawn in layers (planTransmissionLayers): transLayerEnds is where each layer ends in transmissive, transLayersDrawn how many of them the frame's target already has, transLayerBG what RecordTransmissionBackground recorded behind each but the last, whose background is transFrameBG, in transLayerTex, and transLayerBind what the layers after the first sample theirs through.
	transLayerEnds   []int
	transLayersDrawn int
	transLayerBG     [maxTransmissionLayers]*gpu.Texture
	transLayerTex    [maxTransmissionLayers - 1]*gpu.Texture
	transLayerBind   [maxTransmissionLayers - 1]*render3d.TransmissionBackground
	transExtents     []transmissionExtent
	transLayerOf     []int
	transSorted      []render3d.ResolvedDraw
	// transmissive and blended split the plan's transparent draws into transmissive parts and everything else (alpha-blended parts and fog volumes), each back to front.
	transmissive []render3d.ResolvedDraw
	blended      []render3d.ResolvedDraw

	foliageScratch         []world3d.FoliageInstance
	foliageMatScratch      []math3d.Mat4
	foliageCustomScratch   []math3d.Vec4
	foliageAnimScratch     [foliageAnimUniformSize]byte
	foliageShadowVPScratch [64]byte
	foliageWind            FoliageWind
	foliageInteractors     []FoliageInteractor
	// instMatScratch, instMirMatScratch and the color scratches hold an instanced drawable's instance matrices and colors while uploadInstances splits them by winding, and instCustomScratch its instances' custom values.
	instMatScratch       []math3d.Mat4
	instMirMatScratch    []math3d.Mat4
	instColorScratch     []core.Color
	instKeepColorScratch []core.Color
	instMirColorScratch  []core.Color
	instCustomScratch    []math3d.Vec4
	furVertScratch       []byte
	lines                rendererLines
	pointClouds          rendererPointClouds

	// PBR lightmap resources shared by every Built carrying baked lightmaps, allocated by ensureLightmapPipelines on the first one; each handle owns its lightmap meshes, materials and textures.
	lmLightBuf     *render3d.GPULightBuffer
	lmMatDefaults  *render3d.MaterialDefaults
	lmLayout       *gpu.BindGroupLayout
	lmFallbackTex  *render3d.GPUTexture
	lmDefaultSamp  *render3d.GPUSampler
	lmPipes        [litPipelineIDs]*gpu.Pipeline
	lmColoredPipes [litPipelineIDs]*gpu.Pipeline
	// lmDecalLayout is lmLayout with the decal bindings, which the lightmap pipelines take instead on a renderer with lit decals (ensureLightmapDecalLayout).
	lmDecalLayout *gpu.BindGroupLayout
	// lmRuntime holds the extended lightmap scene/draw layouts, bind groups, directional/shadowmask fallbacks, and light-slot mapping (lightmap_shadowmask.go).
	lmRuntime lmRuntimeState
	// customDecalLayout is the customDecalGroup layout of the custom materials whose shaders call scene_decals on a renderer with lit decals, customDecalGroup binds the decals for ShadingLit, and customDecalOffGroup binds customDecalOffBuf, which holds none, for the other shadings (customDecalLayoutFor).
	customDecalLayout   *gpu.BindGroupLayout
	customDecalGroup    *gpu.BindGroup
	customDecalOffGroup *gpu.BindGroup
	customDecalOffBuf   *gpu.Buffer

	// normalPipes are the lit pipelines of each lit PipelineID (indexed by litPipeIndex) for parts drawn with their normal map, normalColoredPipes their vertex-colored counterparts, and normalTexLayout their BaseColorGroup layout (#3213).
	normalPipes        [litPipelineIDs]*gpu.Pipeline
	normalColoredPipes [litPipelineIDs]*gpu.Pipeline
	normalTexLayout    *gpu.BindGroupLayout

	// blendDescs holds the description of every alpha-blended part pipeline createPartPipeline made, and blendPipes the Material.Blend variants blendPipeline made from them, on the first part drawn with each.
	blendDescs  map[*gpu.Pipeline]gpu.PipelineDesc
	blendPipes  map[blendPipeKey]*gpu.Pipeline
	renderState partRenderStateCache
	perMat      perMaterialShadingState
	contact     contactShadowState

	// fixedTextureBytes is the GPU memory of the sky, IBL and probe cubemaps, shadow maps and lightmap fallback, which residentTextureBytes does not track.
	fixedTextureBytes uint64

	handles       []handleEntry
	freeHandles   []uint32
	activeHandles []uint32
	liveDrawables int
	planSeq       uint64

	lightmapHandleCount    int
	skinnedHandleCount     int
	builtHasLightmaps      bool
	builtLightmapValid     bool
	builtLightmapDrawables int
	builtLightmapDLRev     uint64
	worldCacheSeq          uint64
	worldCacheActive       bool

	residentBufferBytes  uint64
	residentTextureBytes uint64

	// skinCull is the frame's skinCuller with skinDirMap the directional map reach it measures, skinJobs and skinRuns the parts poseSkinnedParts skins and their drawables, skinBoundsReach makes partBounds give every skinned part with a reach its reach box, and skinnedParts and skinCulledParts are the counts poseSkinnedParts reports in RenderStats.
	skinCull        skinCuller
	skinDirMap      dirShadowMapReach
	skinJobs        []skinJob
	skinRuns        []skinRun
	skinBoundsReach bool
	skinnedParts    int
	// cpuSkinnedParts and cpuSkinnedBy are FramePrepStats' counts of the parts the frame skinned on the CPU.
	cpuSkinnedParts int
	cpuSkinnedBy    [CPUSkinReasonCount]int
	skinCulledParts int
	gpuSkin         gpuSkinRendererState

	// Multi-eye / stereo frame preparation state shared between PrepareFrame/PrepareSceneFrame/PrepareStereoFrame and subsequent PrepareEye calls.
	framePrepared    bool
	frameSeq         uint64
	frameEyeIndex    int
	frameLights      render3d.LightRig
	frameLocalLights []render3d.ClusterLight
	frameUnionCam    scene3d.Camera
	baseItemCount    int
	skinPasses       uint64
	morphPasses      uint64
	morphedParts     int

	queue                  render3d.Queue
	beforeRenderSeen       map[*scene3d.Node]struct{}
	beforeRenderChain      []*scene3d.Node
	beforeRenderBatches    []render3d.InstanceBatch
	beforeRenderTransforms []math3d.Mat4
	occ                    *render3d.OcclusionBuffer
	occluders              []render3d.Occluder
	items                  []render3d.DrawItem
	lodGroupBoxes          map[*lodGroup]math3d.AABB // measureLODGroups, poseSkinnedParts
	plan                   render3d.RenderPlan
	clusterLights          []render3d.ClusterLight
	lightScratch           sceneLightScratch
	probeScratchList       []*render3d.ReflectionProbe
	viewportW              float32
	viewportH              float32
	overrideMat            *render3d.CustomMaterial
	lastPreparedOverride   bool
	hasViewportRect        bool
	vpRectX                float32
	vpRectY                float32
	vpRectW                float32
	vpRectH                float32
	hasScissorRect         bool
	scRectX                int32
	scRectY                int32
	scRectW                int32
	scRectH                int32

	fogScratch []byte
	// fogUploaded is the Built.Environment.Fog last written to fogBuf, so Prepare rewrites the buffer only after a game changes the fog.
	fogUploaded             render3d.Fog
	envScratch              [sceneEnvUniformSize]byte
	envUploaded             [sceneEnvUniformSize]byte
	envWritten              bool
	drawScratch             [sceneToonDrawUniformSize]byte
	transDrawScratch        [sceneTransDrawUniformSize]byte
	tintDrawScratch         [tintDrawUniformSize]byte
	probeScratch            [render3d.ProbeIBLUniformSize]byte
	defaultProbeBytes       [render3d.ProbeIBLUniformSize]byte
	defaultProbeSeq         uint64
	defaultProbeValid       bool
	featureScratch          [specularLayerFeatureUniformSize]byte
	outlineScratch          [outlineUniformSize]byte
	outlineViewportScratch  [outlineViewportUniformSize]byte
	outlineViewportUploaded [outlineViewportUniformSize]byte
	outlineViewportWritten  bool
	dirShadowScratch        []byte
	dirShadowUploaded       []byte
	dirShadowWritten        bool
	spotShadowScratch       [render3d.SpotShadowAtlasUniformSize]byte
	spotShadowUploaded      [render3d.SpotShadowAtlasUniformSize]byte
	spotShadowWritten       bool
	ptShadowScratch         [render3d.PointShadowAtlasUniformSize]byte
	ptShadowUploaded        [render3d.PointShadowAtlasUniformSize]byte
	ptShadowWritten         bool
	skyScratch              [skyboxUniformSize]byte
	skyUploadedBytes        [skyboxUniformSize]byte
	skyBytesWritten         bool
	skinJointScratch        []math3d.Mat4
	frameHasBeforeRender    bool
	shadowCasters           []resolvedShadowCaster
	shadowRanks             []rankedCaster
	shadowCrowd             []bool
	clothVertexScratch      []byte
	outlineNormalsScratch   []math3d.Vec3
	clothUploads            uint64
	// softBodyUploads counts in-place vertex rewrites of softBody3d parts and softBodyReuploads the new meshes uploaded after tearing changed a part's topology.
	softBodyUploads   uint64
	softBodyReuploads uint64
	// materialSync is syncDrawnMaterialFeatures' scratch list of stale part records and materialSyncSlots its list of GPU materials whose undrawn holders it compares too. materialFeatureUploads counts the feature uniforms it rewrote in place and materialRebinds the records it moved to another GPU material.
	materialSync           []materialSyncEntry
	materialSyncSlots      []uint32
	materialFeatureUploads uint64
	materialRebinds        uint64

	gpuTimer      *render3d.GPUTimer
	frameCapture  *render3d.FrameCapture
	shadowTarget  timedShadowTarget
	passColors    []gpu.ColorAttachment
	fogVols       fogVolumeState
	decalRenderer *scene3d.GPUDecalRenderer
	decalGeom     scene3d.DecalGeometry
	decalRecv     scene3d.DecalReceiverMesh
	// decalKeys and decalRecvKeys hold what the uploaded decal geometry was projected from, so prepareDecals projects again only when a decal, a receiver or the layer mask changed.
	decalKeys      []decalKey
	decalRecvKeys  []decalReceiverKey
	decalQueueMask uint32
	decalProjected bool
	// decalRelief is true when a decal has a normal map, so prepare writes the frame's lights for its relief; decalLights is their scratch.
	decalRelief bool
	decalLights []scene3d.DecalLight
	// litDecals is true when the base Built has a lit decal, so the lit part, toon, terrain, transmissive and lightmap shaders are compiled with scene_decals (decal_lit.go), the environment uniform carries the decals and the scene group binds decalAtlas. decalOwners maps the ID of each base Built object declaring a lit decal to its owner tag (tagDecalOwner), decalSlots holds each Built.Decals entry's atlas rectangles, decalInShader which of them the shaders took this frame, decalLitMode whether the last projection was for ShadingLit with lit decals, and decalUniform, decalUniformPrev and decalUploaded the encoded decals and the last upload.
	litDecals        bool
	decalAtlas       *gpu.Texture
	decalOwners      map[string]uint32
	decalSlots       []sceneDecalSlot
	decalInShader    []bool
	decalLitMode     bool
	decalUniform     []byte
	decalUniformPrev []byte
	decalUploaded    bool
	ssr              ssrState

	ssrCamProj    math3d.Mat4
	ssrCamInvProj math3d.Mat4
	ssrCamNear    float32
	ssrCamFar     float32

	particlePipes       map[particlePipeKey]*gpu.Pipeline
	particleMeshPipes   map[particleMeshPipeKey]*gpu.Pipeline
	particleTrailPipes  map[particleTrailPipeKey]*gpu.Pipeline
	particleLightLayout *gpu.BindGroupLayout
	particleLightGroup  *gpu.BindGroup
	particleWhiteGroup  *gpu.BindGroup
	particleSceneDraws  []particleDraw
	particleDraws       []particleDraw
	particleEmitters    []*particles.Emitter3D
	particleExtBuffers  []particleExtGPU
	particleCamPos      math3d.Vec3
	particleCamFwd      math3d.Vec3
	particleCamRight    math3d.Vec3
	particleCamUp       math3d.Vec3
	particleFrustum     math3d.Frustum
	hasParticleCam      bool
	hasParticleFrustum  bool
	particlesDirty      bool
	particleSyncErr     error
	// particleTree and particleScratch are the reusable sub-emitter list and instance bytes of appendSubEmitterDraws.
	particleTree    []*particles.Emitter3D
	particleScratch []byte

	spawnedDefs      map[string]*spawnedParticleDef
	spawnedLive      []*spawnedParticle
	spawnedSlots     []spawnedParticleSlot
	spawnedFreeSlots []int
	nextSpawnGen     uint64

	// billboardPipes, billboardTexLayout and sdfAtlasLayout are the shared pipelines and layouts of the label3d and sprite3d draws; billboardDraws are the ones the last Prepare left to draw, back to front.
	billboardPipes     map[billboardPipeKey]*gpu.Pipeline
	billboardTexLayout *gpu.BindGroupLayout
	sdfAtlasLayout     *gpu.BindGroupLayout
	billboardDraws     []billboardDraw

	visTracker        render3d.VisibilityTracker
	objNames          []string
	objByName         map[string]uint64
	visibleObjScratch []uint64
	enteredNames      []string
	exitedNames       []string
	dispatchEntered   []string
	dispatchExited    []string
	dispatchingVis    bool
	recordingManifest bool
	recordedManifest  *render3d.PipelineManifest
	recordedKeys      map[string]struct{}

	batchInst batchInstancingState

	floatingOrigin      *world3d.FloatingOrigin
	floatingOriginShift world3d.WorldPos64
}

type gpuDebugGroupTarget interface {
	PushDebugGroup(label string)
	PopDebugGroup()
}

type gpuDebugMarkerTarget interface {
	InsertDebugMarker(label string)
}

func pushDebugGroup(target any, label string) {
	if target == nil || label == "" {
		return
	}
	if dg, ok := target.(gpuDebugGroupTarget); ok {
		dg.PushDebugGroup(label)
	}
}

func popDebugGroup(target any) {
	if target == nil {
		return
	}
	if dg, ok := target.(gpuDebugGroupTarget); ok {
		dg.PopDebugGroup()
	}
}

type timedShadowTarget struct {
	target render3d.ShadowPassTarget
	timer  *render3d.GPUTimer
	label  string
}

func (t *timedShadowTarget) BeginRenderPass(desc gpu.RenderPassDesc) *gpu.RenderPass {
	if t.timer != nil && desc.TimestampQuery == nil {
		desc.TimestampQuery = t.timer.Pass(t.label)
		if desc.TimingLabel == "" {
			desc.TimingLabel = t.label
		}
	}
	return t.target.BeginRenderPass(desc)
}

func (t *timedShadowTarget) PushDebugGroup(label string) {
	pushDebugGroup(t.target, label)
}

func (t *timedShadowTarget) PopDebugGroup() {
	popDebugGroup(t.target)
}

func (t *timedShadowTarget) InsertDebugMarker(label string) {
	if dm, ok := t.target.(gpuDebugMarkerTarget); ok {
		dm.InsertDebugMarker(label)
	}
}

// NewRenderer uploads every mesh, texture, material, sky cubemap, IBL prefilter and shadow map of b to dev, scoped to cx, and creates the buffers and pipelines that draw them, through the pipeline cache attached to dev, or one render3d.AttachPipelineCache attaches when dev has none and is not the software GPU. b's nodes may move, hide and show at any time, and additional objects or prefabs may be added and removed at run time with Renderer.Add and Renderer.Remove.
func NewRenderer(cx *core.Scope, dev *gpu.Device, b *Built, opts RendererOptions) (*Renderer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "scenemodel: nil device"}
	}
	if b == nil {
		return nil, errors.New("scenemodel: nil Built")
	}
	if !validShadowResolution(opts.ShadowResolution) {
		return nil, fmt.Errorf("scenemodel: ShadowResolution %d must be 0 or a power of two in [%d, %d]", opts.ShadowResolution, render3d.MinShadowResolution, render3d.MaxShadowResolution)
	}
	if !validShadowResolution(opts.PointShadowResolution) {
		return nil, fmt.Errorf("scenemodel: PointShadowResolution %d must be 0 or a power of two in [%d, %d]", opts.PointShadowResolution, render3d.MinShadowResolution, render3d.MaxShadowResolution)
	}
	if b.Environment.HasSSR && opts.SampleCount > 1 {
		return nil, fmt.Errorf("scenemodel: SSR requires a single-sampled renderer (SampleCount %d), because the SSR pass samples scene color and depth", opts.SampleCount)
	}
	if !validCookieTileSize(opts.CookieTileSize) {
		return nil, fmt.Errorf("scenemodel: CookieTileSize %d must be 0 or a power of two in [%d, %d]", opts.CookieTileSize, render3d.MinCookieTileSize, render3d.MaxCookieTileSize)
	}
	if opts.SampleCount > 1 {
		opts.SampleCount = render3d.ClampSampleCount(dev, opts.SampleCount)
	} else {
		opts.SampleCount = 1
	}
	r := &Renderer{built: b, dev: dev, cx: cx, opts: opts, callerColorFormat: opts.ColorFormat, callerSampleCount: opts.SampleCount, uploader: opts.Uploader}
	r.decals = slices.Clone(b.Decals)
	r.reflectionProbes = slices.Clone(b.ReflectionProbes)
	r.planarProbes = slices.Clone(b.PlanarReflectionProbes)
	if dl := b.dataLayers; dl != nil {
		// The base registration already draws the segments loaded before now.
		r.dataLayerHandles = make(map[*dataLayerSegment]Handle, len(dl.segments))
		for _, s := range dl.segments {
			r.dataLayerHandles[s] = Handle{}
		}
		r.dataLayerRevision = dl.revision
	}
	r.initEnvControls()
	var initErr error
	runInScope(cx, func() {
		// Keep a cache the game attached (render3d.AttachPipelineCache or its own), so several renderers share one cache instead of each reloading the directory and replacing the last. Attach one only to a device that runs native shader sources: the software GPU interprets the shader IR and never reads a cache's sources, and with a cache attached NSGo still translates every pipeline into each linked backend's language, which made pipeline creation most of the cost of a software render.
		cache := dev.PipelineCache()
		if cache == nil && dev.Capabilities().Adapter.API != gpu.APISoftware {
			var err error
			if cache, err = render3d.AttachPipelineCache(cx, dev); err != nil {
				initErr = fmt.Errorf("scenemodel: pipeline cache: %w", err)
				return
			}
		}
		r.pipelineCache = cache
		if (b.Environment.HasBloom || b.Environment.HasAutoExposure) && !opts.LinearOutput {
			label := opts.Label
			if label == "" {
				label = "scenemodel"
			}
			w, h := dev.SurfaceSize()
			if w <= 0 || h <= 0 {
				w, h = 1280, 720
			}
			post, err := NewPostTarget(nil, dev, b, PostTargetOptions{
				Label:        label + ".post",
				Width:        w,
				Height:       h,
				SampleCount:  opts.SampleCount,
				TargetFormat: opts.ColorFormat,
				DepthFormat:  opts.DepthFormat,
				Retained:     opts.Retained,
			})
			if err != nil {
				_ = r.Close()
				initErr = err
				return
			}
			r.bloomPost = post
			r.opts.ColorFormat = post.ColorFormat()
			r.opts.DepthFormat = post.DepthFormat()
			r.opts.SampleCount = post.SampleCount()
			r.opts.LinearOutput = true
			opts = r.opts
		}
		if !r.streamsScene() {
			r.unpacking = newUnpackAhead(packedTextures(b.Drawables))
		}
		err := r.setup(opts)
		r.unpacking.stop()
		r.unpacking = nil
		if err != nil {
			_ = r.Close()
			initErr = err
			return
		}
		if opts.PrecompileUnlit {
			if err := r.createPipelines(ShadingUnlit, 0); err != nil {
				_ = r.Close()
				initErr = fmt.Errorf("scenemodel: precompile unlit pipelines: %w", err)
				return
			}
		}
		// Register a single scope cleanup for the entire renderer inside cx.Run so dynamic Add/Remove cycles never accumulate dead closures and cleanup always attaches to cx rather than an enclosing transient scope.
		if cx != nil {
			cx.Cleanup(func() {
				_ = r.Close()
			})
		}
	})
	if initErr != nil {
		return nil, initErr
	}
	if b != nil {
		b.onStepParticles = r.stepSpawnedParticles
		b.onStepParticlesOwner = r
	}
	return r, nil
}

// SampleCount returns the MSAA sample count the renderer's pipelines were created with (1 or 4), RendererOptions.SampleCount after render3d.ClampSampleCount, or 0 for a nil renderer. Every pass given to DrawSky, Draw, DrawOpaque and DrawTransparent, and the desc given to RecordScene, must have attachments with this sample count.
func (r *Renderer) SampleCount() int {
	if r == nil {
		return 0
	}
	return r.opts.SampleCount
}

// PipelineCacheStats reports the hits, misses and compilations of the pipeline cache the renderer compiles through, which every other user of the device shares.
func (r *Renderer) PipelineCacheStats() gpu.PipelineCacheStats {
	if r == nil {
		return gpu.PipelineCacheStats{}
	}
	return r.pipelineCache.CacheStats()
}

// streamsScene reports whether the initial Built is uploaded over several frames. The foliage of a terrain takes its meshes and materials at once, so a scene with terrain is not.
func (r *Renderer) streamsScene() bool {
	return r.opts.SceneUploader != nil && len(r.built.TerrainList) == 0
}

// SceneReady reports whether everything of the scene that r was created with is uploaded, so that r draws its objects: always, unless RendererOptions.SceneUploader is set. The error is that of an upload that failed, after which the scene never becomes ready.
func (r *Renderer) SceneReady() (bool, error) {
	if r == nil || r.closed || int(r.sceneSlot) >= len(r.handles) {
		return false, nil
	}
	he := &r.handles[r.sceneSlot]
	return he.ready, he.err
}

// setup creates r's resources.
func (r *Renderer) setup(opts RendererOptions) error {
	dev := r.dev
	label := opts.Label
	if label == "" {
		label = "scenemodel"
	}
	r.label = label
	var err error
	if r.cam, err = render3d.NewCameraBuffer(nil, dev); err != nil {
		return fmt.Errorf("scenemodel: camera buffer: %w", err)
	}
	if r.frame, err = render3d.NewFrameBuffer(nil, dev, r.cam); err != nil {
		return fmt.Errorf("scenemodel: frame buffer: %w", err)
	}
	if err := r.setupSceneResources(nil, label, opts); err != nil {
		return err
	}
	if len(r.decals) > 0 {
		if err := r.setupDecals(opts); err != nil {
			return err
		}
	}
	if r.drawLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: label + ".draw",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		return fmt.Errorf("scenemodel: draw layout: %w", err)
	}
	matEntries := make([]gpu.BindGroupLayoutEntry, 0, 2*(1+materialMapCount))
	for b := uint32(0); b < 2*(1+materialMapCount); b += 2 {
		matEntries = append(matEntries,
			gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
	}
	if r.texLayout, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{Label: label + ".material", Entries: matEntries}); err != nil {
		return fmt.Errorf("scenemodel: texture layout: %w", err)
	}
	if err := r.createNormalMapLayout(label); err != nil {
		return err
	}
	if err := r.initSharedResources(label, opts.Retained); err != nil {
		return err
	}
	if r.streamsScene() {
		r.uploader = opts.SceneUploader
	}
	r.sceneSlot, _, err = r.registerBuilt(r.built, true, r.streamsScene())
	r.uploader = opts.Uploader
	if err != nil {
		return err
	}
	if err := r.setupTerrains(label, opts); err != nil {
		return err
	}
	if opts.LODHysteresis > 0 {
		r.queue.LODHysteresis = opts.LODHysteresis
	} else {
		r.queue.LODHysteresis = r.built.LODHysteresis
	}
	if opts.LODCrossFade > 0 {
		r.queue.LODCrossFade = opts.LODCrossFade
	}
	if err := r.setupSkybox(nil, label, opts); err != nil {
		return err
	}
	if err := r.setupFogVolumes(nil, label, opts); err != nil {
		return err
	}
	if err := r.createPipelines(ShadingLit, 0); err != nil {
		return err
	}
	r.fixedTextureBytes += r.sceneTextureBytes()
	return nil
}

// decalKey is the state of one Built.Decals entry that its projection depends on.
type decalKey struct {
	value  scene3d.Decal
	active bool
}

// decalReceiverKey is the state of one drawn part that decals project onto.
type decalReceiverKey struct {
	node   *scene3d.Node
	part   *Part
	world  math3d.Mat4
	layer  uint32
	active bool
	// inShader is true when the part's shader applies lit decals (litDecalReceiver).
	inShader bool
}

// setupDecals creates the decal pipeline for the renderer's attachments and uploads each Built.Decals texture once, as a straight-alpha RGBA8 texture whose ID is the decal's index plus one, and each decal's normal map under the same ID.
func (r *Renderer) setupDecals(opts RendererOptions) error {
	depth := opts.DepthFormat
	if depth == gpu.FormatUndefined {
		depth = gpu.FormatDepth24Plus
	}
	decals, err := scene3d.NewGPUDecalRenderer(nil, r.dev, scene3d.GPUDecalOptions{
		Label: r.label + ".decals", ColorFormat: opts.ColorFormat, DepthFormat: depth, SampleCount: opts.SampleCount,
		LinearOutput: opts.LinearOutput, CameraLayout: r.cam.Layout(), Retained: opts.Retained,
	})
	if err != nil {
		return fmt.Errorf("scenemodel: decal renderer: %w", err)
	}
	r.decalRenderer = decals
	for i, d := range r.decals {
		if d.Texture == nil {
			continue
		}
		bounds := d.Texture.Bounds()
		if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
			continue
		}
		// NRGBA keeps straight alpha, which the decal pipeline's alpha blending expects.
		rgba := image.NewNRGBA(bounds)
		draw.Draw(rgba, bounds, d.Texture, bounds.Min, draw.Src)
		id := uint32(i + 1)
		if err := decals.UploadTextureRGBA(id, uint32(bounds.Dx()), uint32(bounds.Dy()), rgba.Pix); err != nil {
			return fmt.Errorf("scenemodel: decal texture %q: %w", d.Doc.Texture, err)
		}
		d.Value.TextureID = id
		if d.Normal == nil {
			continue
		}
		nb := d.Normal.Bounds()
		if nb.Dx() <= 0 || nb.Dy() <= 0 {
			continue
		}
		normal := image.NewNRGBA(nb)
		draw.Draw(normal, nb, d.Normal, nb.Min, draw.Src)
		if err := decals.UploadNormalMapRGBA(id, uint32(nb.Dx()), uint32(nb.Dy()), normal.Pix); err != nil {
			return fmt.Errorf("scenemodel: decal normal map %q: %w", d.Doc.Normal, err)
		}
		r.decalRelief = true
	}
	return nil
}

// writeDecalLights gives the decal renderer the lights that shade normal-mapped decals' relief: the ambient light and the directional, point, spot and clustered local lights of lights and local, in that order, up to scene3d.MaxDecalLights. Outside ShadingLit it writes no light, so the relief leaves the receivers' color unchanged.
func (r *Renderer) writeDecalLights(lights render3d.LightRig, local []render3d.ClusterLight) {
	if !r.decalRelief || r.decalRenderer == nil {
		return
	}
	dl := r.decalLights[:0]
	var ambient math3d.Vec3
	if r.shading == ShadingLit {
		ambient = lights.Ambient.Color.Scale(lights.Ambient.Intensity)
		for _, l := range lights.Directional {
			dl = append(dl, scene3d.DecalLight{Direction: l.Direction, Radiance: l.Color.Scale(l.Intensity)})
		}
		for _, l := range lights.Point {
			dl = append(dl, scene3d.DecalLight{Local: true, Position: l.Position, Range: l.Range, Radiance: l.Color.Scale(l.Intensity)})
		}
		for _, l := range lights.Spot {
			dl = append(dl, scene3d.DecalLight{Local: true, Position: l.Position, Range: l.Range, Radiance: l.Color.Scale(l.Intensity)})
		}
		for _, l := range local {
			dl = append(dl, scene3d.DecalLight{Local: true, Position: l.Position, Range: l.Range, Radiance: l.Color.Scale(l.Intensity)})
		}
	}
	r.decalLights = dl
	r.decalRenderer.WriteLights(ambient, dl)
}

// prepareDecals uploads the lit decals the shaders apply (writeSceneDecals) and projects the base Built's other decals onto the parts of every registered Built for the unlit overlay, using the renderer's current layer mask.
func (r *Renderer) prepareDecals() error {
	return r.prepareDecalsForMask(effectiveViewLayerMask(r.queue.LayerMask, 0))
}

// prepareDecalsForMask uploads the lit decals the shaders apply (writeSceneDecals) and projects the base Built's other decals onto the parts of every registered Built for the unlit overlay, uploading the geometry only when a decal, a receiver's world matrix, layer, visibility or shader, the effective view layer mask or whether it shades lit decals changed since the last upload. A receiver takes a decal when it is visible and enabled, its layer matches both the decal's LayerMask and viewMask (where 0 matches nothing), its world bounds overlap the decal's box, and sceneDecalOverlay leaves the decal to the overlay there.
func (r *Renderer) prepareDecalsForMask(viewMask uint32) error {
	if r.decalRenderer == nil {
		return nil
	}
	changed := !r.decalProjected
	decals := r.decals
	if len(r.decalKeys) != len(decals) {
		r.decalKeys = slices.Grow(r.decalKeys[:0], len(decals))[:len(decals)]
		changed = true
	}
	for i, d := range decals {
		active := d.Node != nil && d.Node.EffectiveVisible() && d.Node.EffectiveEnabled()
		if d.Node != nil {
			d.Value.Transform = d.WorldTransform()
		}
		key := decalKey{value: d.Value, active: active}
		if r.decalKeys[i] != key {
			r.decalKeys[i] = key
			changed = true
		}
	}
	queueMask := viewMask
	if queueMask != r.decalQueueMask {
		r.decalQueueMask = queueMask
		changed = true
	}
	if litMode := r.litDecals && r.shading == ShadingLit; litMode != r.decalLitMode {
		r.decalLitMode = litMode
		changed = true
	}
	if r.decalLitMode {
		r.writeSceneDecals()
	}
	n := 0
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			pr := &he.parts[pi]
			node := pr.drawable.Node
			// A record hidden at level 0 draws only a coarser level with its own material (lodItemPart); the overlay projects onto level 0 meshes, so such a record receives no decal, which would otherwise float where its level does not draw.
			if node == nil || len(pr.lodLevels) > 0 && pr.lodLevels[0].Hidden {
				continue
			}
			world := drawableWorldMatrix(pr.drawable)
			key := decalReceiverKey{node: node, part: pr.part, world: world, layer: node.Layer, active: node.EffectiveVisible() && node.EffectiveEnabled(), inShader: r.litDecalReceiver(pr)}
			if n == len(r.decalRecvKeys) {
				r.decalRecvKeys = append(r.decalRecvKeys, key)
				changed = true
			} else if r.decalRecvKeys[n] != key {
				r.decalRecvKeys[n] = key
				changed = true
			}
			n++
		}
	}
	if n != len(r.decalRecvKeys) {
		r.decalRecvKeys = r.decalRecvKeys[:n]
		changed = true
	}
	if !changed {
		return nil
	}
	r.decalGeom.Reset()
	for i, d := range decals {
		if !r.decalKeys[i].active {
			continue
		}
		box := d.Value.WorldBounds()
		if box.Empty() {
			continue
		}
		for ri := range r.decalRecvKeys {
			rk := &r.decalRecvKeys[ri]
			if !rk.active || rk.node == d.Node || rk.layer&d.Value.LayerMask == 0 || rk.layer&queueMask == 0 || !r.sceneDecalOverlay(i, rk.inShader) || !box.Intersects(rk.node.WorldBounds()) {
				continue
			}
			mesh := &rk.part.Mesh
			if len(mesh.Positions) < 3 {
				continue
			}
			r.decalRecv = scene3d.DecalReceiverMesh{Positions: mesh.Positions, Normals: mesh.Normals, Indices: mesh.Indices}
			scene3d.ProjectDecalOntoReceiver(d.Value, &r.decalRecv, rk.world, &r.decalGeom)
		}
	}
	r.decalRecv = scene3d.DecalReceiverMesh{}
	if err := r.decalRenderer.Upload(&r.decalGeom); err != nil {
		r.decalProjected = false
		return fmt.Errorf("scenemodel: decals: %w", err)
	}
	r.decalProjected = true
	return nil
}

// drawDecals draws the geometry prepareDecals uploaded, with the frame's camera, over the opaque geometry already in pass.
func (r *Renderer) drawDecals(pass *gpu.RenderPass) {
	// A decal blends its texture over the surface it projects onto, which would replace the auxiliary passes' exact value per pixel; on a bloom-enabled renderer, decals target the HDR format and only run in ShadingLit.
	if r.decalRenderer == nil || r.shading.auxiliary() || (r.bloomPost != nil && r.shading != ShadingLit) {
		return
	}
	r.decalRenderer.DrawWithCamera(pass, r.cam.BindGroup())
}

// ensureLightmapPipelines creates the dynamic-only light buffer, material defaults, bind group layout, fallback texture and sampler the first time a Built carrying baked lightmaps is registered, and the PBR lightmap pipelines (pkg/render3d/pbr_lightmap.go) of every pipeline group with its bit set in groups. It creates only what an earlier failed call left missing.
func (r *Renderer) ensureLightmapPipelines(groups uint16) error {
	dev, label, retained := r.dev, r.label, r.opts.Retained
	var err error
	if r.lmLightBuf == nil {
		if r.lmLightBuf, err = render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{
			Label:          label + ".lm.lights",
			Retained:       retained,
			CookieTileSize: r.opts.CookieTileSize,
		}); err != nil {
			return fmt.Errorf("scenemodel: lightmap light buffer: %w", err)
		}
	}
	if r.lmMatDefaults == nil {
		if r.lmMatDefaults, err = render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{
			Label:    label + ".lm.mat",
			Retained: retained,
		}); err != nil {
			return fmt.Errorf("scenemodel: lightmap material defaults: %w", err)
		}
	}
	if r.lmLayout == nil {
		if r.lmLayout, err = render3d.PBRLightmapBindGroupLayout(nil, dev); err != nil {
			return fmt.Errorf("scenemodel: lightmap layout: %w", err)
		}
	}
	if r.lmFallbackTex == nil {
		if r.lmFallbackTex, err = render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width:  1,
			Height: 1,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: []byte{255, 255, 255, 255},
		}, render3d.TextureUpload{Label: label + ".lm.fallback", Retained: retained}); err != nil {
			return fmt.Errorf("scenemodel: lightmap fallback texture: %w", err)
		}
		r.fixedTextureBytes += r.lmFallbackTex.ByteSize()
	}
	if r.lmDefaultSamp == nil {
		defSamp := render3d.SamplerLinearClamp()
		defSamp.Label = label + ".lm.sampler"
		defSamp.Retained = retained
		if r.lmDefaultSamp, err = render3d.NewGPUSampler(nil, dev, defSamp); err != nil {
			return fmt.Errorf("scenemodel: lightmap sampler: %w", err)
		}
	}
	if err := r.ensureLightmapRuntime(); err != nil {
		return err
	}

	colorFormat := r.opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	for g := range pipelineIDs >> 3 {
		if groups&(1<<g) == 0 {
			continue
		}
		for sub := range 4 {
			lmIdx := g<<2 | sub
			if r.lmPipes[lmIdx] != nil {
				continue
			}
			id := g<<3 | sub
			doubleSided, blend := sub&1 != 0, sub&2 != 0
			alphaMode := render3d.AlphaOpaque
			if blend {
				alphaMode = render3d.AlphaBlend
			}
			cull, depth := pipelineState(id, depthFormat)
			pipe, err := r.newSceneLightmapPipeline(render3d.PBRLightmapPipelineOptions{
				Label:        fmt.Sprintf("%s.lm.pipeline.%d", label, id),
				ColorFormat:  colorFormat,
				DepthFormat:  depthFormat,
				AlphaMode:    alphaMode,
				DoubleSided:  doubleSided,
				CullFront:    cull == gpu.CullFront,
				DepthWrite:   &depth.DepthWrite,
				NoDepthTest:  depth.DepthCompare == gpu.CompareAlways,
				Mirrored:     id&mirroredPipeline != 0,
				LinearOutput: r.opts.LinearOutput,
				Retained:     retained,
				SampleCount:  r.opts.SampleCount,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: lightmap pipeline %d: %w", id, err)
			}
			r.lmPipes[lmIdx] = pipe
		}
	}
	return nil
}

// ensureColoredLightmapPipelines creates the vertex-colored PBR lightmap pipelines for every pipeline group with its bit set in groups, assuming ensureLightmapPipelines has already initialized the shared lightmap layouts.
func (r *Renderer) ensureColoredLightmapPipelines(groups uint16) error {
	if r.lmLayout == nil || r.lmLightBuf == nil || r.lmMatDefaults == nil {
		return nil
	}
	dev, label, retained := r.dev, r.label, r.opts.Retained
	colorFormat := r.opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	depthFormat := r.opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	for g := range pipelineIDs >> 3 {
		if groups&(1<<g) == 0 {
			continue
		}
		for sub := range 4 {
			lmIdx := g<<2 | sub
			if r.lmColoredPipes[lmIdx] != nil {
				continue
			}
			id := g<<3 | sub
			doubleSided, blend := sub&1 != 0, sub&2 != 0
			alphaMode := render3d.AlphaOpaque
			if blend {
				alphaMode = render3d.AlphaBlend
			}
			cull, depth := pipelineState(id, depthFormat)
			pipe, err := r.newSceneLightmapPipeline(render3d.PBRLightmapPipelineOptions{
				Label:        fmt.Sprintf("%s.lm.colored.pipeline.%d", label, id),
				ColorFormat:  colorFormat,
				DepthFormat:  depthFormat,
				AlphaMode:    alphaMode,
				DoubleSided:  doubleSided,
				CullFront:    cull == gpu.CullFront,
				DepthWrite:   &depth.DepthWrite,
				NoDepthTest:  depth.DepthCompare == gpu.CompareAlways,
				Mirrored:     id&mirroredPipeline != 0,
				VertexColors: true,
				LinearOutput: r.opts.LinearOutput,
				Retained:     retained,
				SampleCount:  r.opts.SampleCount,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: colored lightmap pipeline %d: %w", id, err)
			}
			r.lmColoredPipes[lmIdx] = pipe
		}
	}
	return nil
}

// lmMeshKey names a lightmap mesh of a handle: the mesh it was made from, whether it carries vertex colors and the UV set its vertex UVs hold.
type lmMeshKey struct {
	meshID  uint32
	colored bool
	uvSet   uint8
}

// handleLightmapMesh returns the lightmap mesh of p, a part of object obj in he, whose vertex UVs hold UV set uvSet, uploading it the first time a part of the handle needs it. The handle owns it until it is released, so a part whose material moves between two sets takes back the one it had.
func (r *Renderer) handleLightmapMesh(he *handleEntry, obj string, p *Part, uvSet uint8) (*render3d.GPULightmapMesh, error) {
	key := lmMeshKey{meshID: p.MeshID, colored: drawsVertexColors(p), uvSet: uvSet}
	if m := he.lmMeshes[key]; m != nil {
		return m, nil
	}
	mesh := render3d.LightmapMeshFromAttributes(p.Mesh.Positions, p.Mesh.Normals, vertexUVs(&p.Mesh, uvSet), p.Mesh.UV2s, p.Mesh.Indices)
	upload, kind := render3d.UploadLightmapMesh, "mesh"
	if key.colored {
		mesh.Colors = p.VertexColors
		upload, kind = render3d.UploadColoredLightmapMesh, "colored.mesh"
	}
	m, err := upload(nil, r.dev, mesh, render3d.MeshUpload{
		Label:    fmt.Sprintf("%s.lm.%s.%s.%d", r.label, kind, obj, p.MeshID),
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: object %q lightmap mesh: %w", obj, err)
	}
	if he.lmMeshes == nil {
		he.lmMeshes = make(map[lmMeshKey]*render3d.GPULightmapMesh)
	}
	he.lmMeshes[key] = m
	return m, nil
}

// lightmapTextureTransform returns the transform the lightmap pipelines give the vertex UVs of a part drawing m for its maps.
func lightmapTextureTransform(m *Material) render3d.UVTransform {
	if uv, ok := vertexTextureUV(m); ok {
		return uv.Transform
	}
	return m.UVTransform
}

// setupHandleLightmaps uploads the GPULightmapMeshes, full PBR GPUMaterials, baked lightmap textures and per-part GPUPBRLightmap bindings of every part of the handle in slot carrying a baked lightmap. The handle owns them, and releaseHandle closes them.
func (r *Renderer) setupHandleLightmaps(slot uint32) error {
	if err := r.ensureLightmapPipelines(r.pipeGroups | 1); err != nil {
		return err
	}
	dev, label, retained := r.dev, r.label, r.opts.Retained
	he := &r.handles[slot]
	var err error

	var coloredLMGroups uint16
	lmMaterials := make(map[uint32]*render3d.GPUMaterial)
	// uploadedTex keys a texture by its alpha coverage cutoff too: a cutout base color's mips differ from the same image's plain box-filtered ones.
	type matTexKey struct {
		t        *Texture
		coverage float32
	}
	uploadedTex := make(map[matTexKey]*render3d.GPUTexture)
	uploadedLM := make(map[*LightmapTexture]*render3d.GPUTexture)
	samplers := make(map[render3d.SamplerOptions]*render3d.GPUSampler)
	keepTexture := func(gt *render3d.GPUTexture) {
		he.lmTextures = append(he.lmTextures, gt)
		r.residentTextureBytes += gt.ByteSize()
	}
	getSampler := func(so render3d.SamplerOptions) (*render3d.GPUSampler, error) {
		so.Retained = retained
		if s, ok := samplers[so]; ok {
			return s, nil
		}
		s, err := render3d.NewGPUSampler(nil, dev, so)
		if err != nil {
			return nil, err
		}
		samplers[so] = s
		he.lmSamplers = append(he.lmSamplers, s)
		return s, nil
	}
	uploadMatTex := func(t *Texture, srgb bool, coverage float32) (*render3d.GPUTexture, *render3d.GPUSampler, error) {
		if t == nil {
			return nil, nil, nil
		}
		key := matTexKey{t: t, coverage: coverage}
		gt, ok := uploadedTex[key]
		if !ok {
			if gt, err = r.uploadTextureSync(label+".lm."+t.Name, t, srgb, coverage); err != nil {
				return nil, nil, err
			}
			uploadedTex[key] = gt
			keepTexture(gt)
		}
		samp, err := getSampler(t.Sampler)
		if err != nil {
			return nil, nil, err
		}
		return gt, samp, nil
	}
	uploadLMTex := func(lt *LightmapTexture) (*render3d.GPUTexture, *render3d.GPUSampler, error) {
		gt, ok := uploadedLM[lt]
		if !ok {
			if lt.HDR != nil {
				hdrVec := make([]math3d.Vec3, len(lt.HDR.RGB))
				for i, c := range lt.HDR.RGB {
					hdrVec[i] = math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
				}
				gt, err = render3d.UploadLightmapRGBA16F(nil, dev, hdrVec, lt.HDR.Width, lt.HDR.Height, render3d.TextureUpload{
					Label:    label + ".lm.hdr." + lt.Name,
					Retained: retained,
				})
			} else if lt.Image != nil {
				gt, err = render3d.UploadTexture(nil, dev, lt.Image, render3d.TextureUpload{
					Label:    label + ".lm.tex." + lt.Name,
					SRGB:     lt.Encoding == render3d.LightmapSRGB,
					Retained: retained,
				})
			} else {
				return nil, nil, fmt.Errorf("lightmap texture %q has neither image nor HDR data", lt.Name)
			}
			if err != nil {
				return nil, nil, err
			}
			uploadedLM[lt] = gt
			keepTexture(gt)
		}
		so := lt.Sampler
		if so == (render3d.SamplerOptions{}) {
			so = render3d.SamplerLinearClamp()
		}
		samp, err := getSampler(so)
		if err != nil {
			return nil, nil, err
		}
		return gt, samp, nil
	}

	for i := range he.parts {
		pr := &he.parts[i]
		d, p := pr.drawable, pr.part
		if p.Lightmap == nil || p.Lightmap.Texture == nil {
			continue
		}
		colored := drawsVertexColors(p)
		lmMesh, err := r.handleLightmapMesh(he, d.Object, p, pr.uvSet)
		if err != nil {
			return err
		}
		if colored {
			coloredLMGroups |= 1 << pipelineGroup(partPipeline(p))
		}
		lmMat := lmMaterials[p.MaterialID]
		if lmMat == nil {
			m := &p.Material
			rm := render3d.DefaultMaterial()
			rm.BaseColorFactor = [4]float32{m.BaseColor.X, m.BaseColor.Y, m.BaseColor.Z, m.BaseColor.W}
			rm.MetallicFactor = m.Metallic
			rm.RoughnessFactor = m.Roughness
			rm.EmissiveFactor = [3]float32{m.Emissive.X, m.Emissive.Y, m.Emissive.Z}
			rm.AlphaMode = m.AlphaMode
			rm.AlphaCutoff = sanitizeAlphaCutoff(m.AlphaCutoff)
			rm.DoubleSided = m.DoubleSided
			rm.DepthLayer = render3d.ClampDepthLayer(m.DepthLayer)
			if m.AlphaHash && m.AlphaMode != render3d.AlphaBlend {
				rm.Features.AlphaHash = &render3d.AlphaHashFeature{}
			}
			if rm.BaseColorTexture, rm.BaseColorSampler, err = uploadMatTex(m.BaseColorTexture, true, baseColorCoverage(m)); err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap base color texture: %w", d.Object, err)
			}
			if rm.MetallicRoughnessTexture, rm.MetallicRoughnessSampler, err = uploadMatTex(m.MetallicRoughnessTexture, false, 0); err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap metallic-roughness texture: %w", d.Object, err)
			}
			if rm.NormalTexture, rm.NormalSampler, err = uploadMatTex(m.NormalTexture, false, 0); err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap normal texture: %w", d.Object, err)
			}
			if m.NormalTexture != nil {
				rm.NormalScale = m.NormalScale
			}
			if rm.OcclusionTexture, rm.OcclusionSampler, err = uploadMatTex(m.OcclusionTexture, false, 0); err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap occlusion texture: %w", d.Object, err)
			}
			if m.OcclusionTexture != nil {
				rm.OcclusionStrength = m.OcclusionStrength
			}
			if rm.EmissiveTexture, rm.EmissiveSampler, err = uploadMatTex(m.EmissiveTexture, true, 0); err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap emissive texture: %w", d.Object, err)
			}
			lmMat, err = render3d.NewGPUMaterial(nil, dev, r.lmMatDefaults, rm, render3d.MaterialUpload{
				Label:    fmt.Sprintf("%s.lm.mat.%d.%d", label, slot, p.MaterialID),
				Retained: retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: object %q lightmap material: %w", d.Object, err)
			}
			lmMaterials[p.MaterialID] = lmMat
			he.lmMaterials = append(he.lmMaterials, lmMat)
		}
		lmTex, lmSamp, err := uploadLMTex(p.Lightmap.Texture)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q lightmap texture: %w", d.Object, err)
		}
		var dirTex *render3d.GPUTexture
		if p.Lightmap.DirectionalTexture != nil {
			if dirTex, _, err = uploadLMTex(p.Lightmap.DirectionalTexture); err != nil {
				return fmt.Errorf("scenemodel: object %q directional lightmap texture: %w", d.Object, err)
			}
		}
		var smTex *render3d.GPUTexture
		if p.Lightmap.ShadowmaskTexture != nil {
			if smTex, _, err = uploadLMTex(p.Lightmap.ShadowmaskTexture); err != nil {
				return fmt.Errorf("scenemodel: object %q shadowmask texture: %w", d.Object, err)
			}
		}
		cfg := render3d.PBRLightmap{
			Model:               d.Node.WorldMatrix(),
			Lightmap:            lmTex,
			LightmapSampler:     lmSamp,
			Encoding:            p.Lightmap.Encoding,
			Intensity:           p.Lightmap.Intensity,
			RGBMMaxRange:        p.Lightmap.RGBMMaxRange,
			UVTransform:         p.Lightmap.UVTransform.Normalized(),
			DirectionalLightmap: dirTex,
			Shadowmask:          smTex,
			ShadowmaskChannels:  r.resolvePartShadowmaskChannels(p.Lightmap),
			// The material's own UV transform, apart from the lightmap atlas transform above.
			TextureUVTransform: lightmapTextureTransform(&p.Material),
		}
		gpuLM, err := render3d.NewGPUPBRLightmap(nil, dev, cfg, render3d.PBRLightmapOptions{
			Label:                      fmt.Sprintf("%s.lm.draw.%d.%d", label, slot, i),
			SharedLayout:               r.lmLayout,
			FallbackTexture:            r.lmFallbackTex,
			FallbackDirectionalTexture: r.lmRuntime.dirFallbackTex,
			FallbackShadowmaskTexture:  r.lmRuntime.smFallbackTex,
			FallbackSampler:            r.lmDefaultSamp,
			Retained:                   retained,
		})
		if err != nil {
			return fmt.Errorf("scenemodel: object %q lightmap binding: %w", d.Object, err)
		}
		pr.draw.lm = gpuLM
		pr.lmMesh = lmMesh
		pr.lmMat = lmMat
		initSkyTex := r.dummyCube.Texture()
		if r.iblCube != nil && r.iblCube.Valid() {
			initSkyTex = r.iblCube.Texture()
		}
		if err := r.rebindPartLightmapDraw(&pr.draw, fmt.Sprintf("%s.lm.draw.%d.%d", label, slot, i), r.dummyCube.Texture(), r.dummyCube.Texture(), initSkyTex); err != nil {
			return fmt.Errorf("scenemodel: object %q: %w", d.Object, err)
		}
	}
	if coloredLMGroups != 0 {
		if err := r.ensureColoredLightmapPipelines(r.coloredPipeGroups | coloredLMGroups); err != nil {
			return err
		}
	}
	return nil
}

// releaseHandleLightmaps closes the lightmap meshes, materials, textures and samplers setupHandleLightmaps made for he; releasePart closes each part's lightmap draw bind group, and releaseHandle runs it before clearing he.parts.
func (r *Renderer) releaseHandleLightmaps(he *handleEntry) {
	for _, m := range he.lmMeshes {
		_ = m.Close()
	}
	for _, mat := range he.lmMaterials {
		_ = mat.Close()
	}
	for _, t := range he.lmTextures {
		sz := t.ByteSize()
		if r.residentTextureBytes >= sz {
			r.residentTextureBytes -= sz
		} else {
			r.residentTextureBytes = 0
		}
		_ = t.Close()
	}
	for _, s := range he.lmSamplers {
		_ = s.Close()
	}
	he.lmMeshes = nil
	clear(he.lmMaterials)
	he.lmMaterials = he.lmMaterials[:0]
	clear(he.lmTextures)
	he.lmTextures = he.lmTextures[:0]
	clear(he.lmSamplers)
	he.lmSamplers = he.lmSamplers[:0]
}

func clampUnitF32(v float32) float32 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func clampNonNegF32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v <= 0 {
		return 0
	}
	return v
}

// syncLightmapMaterial keeps a lightmapped part's GPU material in sync with pr.part.Material so animated surface properties (base color, opacity, metallic, roughness, emissive, alpha mode, depth layer) draw the same on lightmapped parts as on unbaked ones. On the first divergence from the handle's shared GPUMaterial, the part forks a private GPUMaterial owned by its handle so siblings sharing MaterialID stay untouched.
func (r *Renderer) syncLightmapMaterial(id uint64, pr *partRecord) error {
	if pr.lmMat == nil {
		return nil
	}
	m := &pr.part.Material
	cur := pr.lmMat.Material()
	baseColor := [4]float32{
		clampUnitF32(m.BaseColor.X),
		clampUnitF32(m.BaseColor.Y),
		clampUnitF32(m.BaseColor.Z),
		clampUnitF32(m.BaseColor.W),
	}
	metallic := clampUnitF32(m.Metallic)
	roughness := clampUnitF32(m.Roughness)
	emissive := [3]float32{
		clampNonNegF32(m.Emissive.X),
		clampNonNegF32(m.Emissive.Y),
		clampNonNegF32(m.Emissive.Z),
	}
	alphaCutoff := clampUnitF32(m.AlphaCutoff)
	depthLayer := render3d.ClampDepthLayer(m.DepthLayer)
	if cur.BaseColorFactor == baseColor &&
		cur.MetallicFactor == metallic &&
		cur.RoughnessFactor == roughness &&
		cur.EmissiveFactor == emissive &&
		cur.AlphaMode == m.AlphaMode &&
		cur.AlphaCutoff == alphaCutoff &&
		cur.DoubleSided == m.DoubleSided &&
		cur.DepthLayer == depthLayer {
		return nil
	}
	next := cur
	next.BaseColorFactor = baseColor
	next.MetallicFactor = metallic
	next.RoughnessFactor = roughness
	next.EmissiveFactor = emissive
	next.AlphaMode = m.AlphaMode
	next.AlphaCutoff = alphaCutoff
	next.DoubleSided = m.DoubleSided
	next.DepthLayer = depthLayer
	if pr.lmMatOwn {
		return pr.lmMat.Update(r.dev, next)
	}
	hSlot, pIdx := splitDrawItemID(id)
	lmMat, err := render3d.NewGPUMaterial(nil, r.dev, r.lmMatDefaults, next, render3d.MaterialUpload{
		Label:    fmt.Sprintf("%s.lm.mat.part.%d.%d", r.label, hSlot, pIdx),
		Retained: r.opts.Retained,
	})
	if err != nil {
		return err
	}
	r.handles[hSlot].lmMaterials = append(r.handles[hSlot].lmMaterials, lmMat)
	pr.lmMat = lmMat
	pr.lmMatOwn = true
	return nil
}

// sceneTextureBytes sums the GPU memory of the sky, IBL, dummy and reflection probe cubemaps and the shadow depth textures held by r, the part of render3d.RenderStats.TextureBytes that residentTextureBytes does not track.
func (r *Renderer) sceneTextureBytes() uint64 {
	var total uint64
	total += r.skyCube.ByteSize()
	total += r.iblCube.ByteSize()
	total += r.dummyCube.ByteSize()
	for _, c := range r.probeCubes {
		total += c.ByteSize()
	}
	if r.dummyDepth != nil {
		total += depth32Bytes(1, 1)
	}
	if r.ssaoWhiteTex != nil {
		total += 4
	}
	if r.dirShadow != nil {
		res := r.dirShadow.Resolution()
		total += depth32Bytes(res, res)
	}
	if r.csm != nil {
		total += depth32Bytes(r.csm.AtlasWidth(), r.csm.AtlasHeight())
	}
	if r.vsmShadow != nil {
		res := uint64(r.vsmShadow.Resolution())
		total += res*res*8*2 + depth32Bytes(r.vsmShadow.Resolution(), r.vsmShadow.Resolution())
	}
	if r.transShadow != nil {
		res := uint64(r.transShadow.Resolution())
		total += res * res * 8
	}
	if r.spotShadow != nil {
		total += depth32Bytes(r.spotShadow.AtlasWidth(), r.spotShadow.AtlasHeight())
	}
	if r.pointShadow != nil {
		total += depth32Bytes(r.pointShadow.AtlasWidth(), r.pointShadow.AtlasHeight())
	}
	if r.clustered != nil {
		total += r.clustered.CookieAtlasByteSize()
	}
	if len(r.projectorTextures) > 0 {
		seen := make(map[*render3d.GPUTexture]struct{}, len(r.projectorTextures))
		for _, gt := range r.projectorTextures {
			if gt == nil {
				continue
			}
			if _, ok := seen[gt]; ok {
				continue
			}
			seen[gt] = struct{}{}
			total += gt.ByteSize()
		}
	}
	return total
}

// depth32Bytes is the size of a width x height gpu.FormatDepth32Float texture, 4 bytes a texel; gpu.TextureFormat.ByteSize reports 0 for depth formats.
func depth32Bytes(width, height uint32) uint64 {
	return uint64(width) * uint64(height) * 4
}

// dirShadowRegion returns DirectionalShadowRegion for the bounds of every visible drawable this frame; ok is false when nothing is visible or nothing lies within maxDistance of eye.
func (r *Renderer) dirShadowRegion(eye math3d.Vec3, maxDistance float32) (region math3d.AABB, padding float32, ok bool) {
	bounds, ok := r.worldBounds()
	if !ok {
		return bounds, 0, false
	}
	return DirectionalShadowRegion(bounds, eye, maxDistance)
}

// DirectionalShadowRegion returns the world-space box a Renderer fits its directional shadow map to, and the caster padding the fit needs, given bounds (the visible scene, such as Built.WorldBounds), the camera position eye and the shadow-casting directional light's LightDoc.Shadow.MaxDistance. It is pure: it needs no gpu.Device and no Prepare call, so a headless tool can compute the region, and through render3d.DirectionalShadowConfig.FitExtent the map's width and texel size, that Renderer.ShadowInfo reports after a frame. A Renderer that skins a glTF part on the GPU fits the box the part's joints allow, which holds the exact posed one, so its map can be slightly wider than Built.WorldBounds gives.
//
// With maxDistance <= 0 the region is bounds and the padding is 0. Otherwise the region is bounds clipped to the cube around eye that holds every point within maxDistance of it, so the map's texels are spent near the camera, and the padding is the diagonal of bounds, so occluders between the clipped box and the light still cast into it; set it as render3d.DirectionalShadowConfig.CasterPadding. ok is false when bounds is empty or nothing in it lies within maxDistance of eye; the renderer then casts no directional shadow that frame.
func DirectionalShadowRegion(bounds math3d.AABB, eye math3d.Vec3, maxDistance float32) (region math3d.AABB, padding float32, ok bool) {
	if bounds.Empty() {
		return bounds, 0, false
	}
	if maxDistance <= 0 {
		return bounds, 0, true
	}
	region = math3d.AABB{
		Min: math3d.Vec3{X: max(bounds.Min.X, eye.X-maxDistance), Y: max(bounds.Min.Y, eye.Y-maxDistance), Z: max(bounds.Min.Z, eye.Z-maxDistance)},
		Max: math3d.Vec3{X: min(bounds.Max.X, eye.X+maxDistance), Y: min(bounds.Max.Y, eye.Y+maxDistance), Z: min(bounds.Max.Z, eye.Z+maxDistance)},
	}
	if region.Empty() {
		return region, 0, false
	}
	return region, bounds.Max.Sub(bounds.Min).Len(), true
}

// cascadeNormalBiasTexels is the default normal bias of a cascaded shadow map in texels of its nearest cascade, when that is more than render3d.DefaultCSMNormalBias. The cascades' depth pipeline has no slope-scaled raster bias, unlike the single directional map's, so a fixed world-space offset leaves acne on receivers that face away from the light once a cascade's texels grow past it.
const cascadeNormalBiasTexels = 1.5

// fitSceneCascades fits the cascades of cfg (a render3d.CascadedShadowMap's Config) to cam for a directional light whose rays travel along lightDir, applying the light's shadow settings s: maxDistance caps the shadowed view depth (0 keeps the camera's far plane), non-zero bias and normalBias replace cfg's (otherwise the normal bias is at least cascadeNormalBiasTexels of the nearest cascade), and softness spaces the PCF taps and scales both biases (shadowPCFSpacing, shadowBiasScale). Each cascade's depth range reaches toward the light far enough to hold every caster in bounds, the visible scene (cascadeCasterPadding).
func fitSceneCascades(cam *scene3d.Camera, lightDir math3d.Vec3, cfg render3d.CSMConfig, s sceneformat.ShadowSettings, lightAngle float32, bounds math3d.AABB) render3d.CSMFrame {
	cfg.MaxShadowDistance = s.MaxDistance
	if f := sceneShadowFilter(s.Filter); f == render3d.ShadowFilterVSM {
		cfg.Filter = render3d.ShadowFilterPCFSoft
	} else {
		cfg.Filter = f
	}
	cfg.LightAngle = lightAngle
	if s.Bias > 0 {
		cfg.DepthBias = s.Bias
	}
	if s.NormalBias > 0 {
		cfg.NormalBias = s.NormalBias
	}
	cfg.PCFSpacing = shadowPCFSpacing(s)
	cfg.CasterPadding = 0
	frame := render3d.FitCascadesFromCamera(cam, lightDir, cfg)
	cfg.CasterPadding = cascadeCasterPadding(&frame, bounds)
	if s.NormalBias <= 0 {
		cfg.NormalBias = max(cfg.NormalBias, cascadeNormalBiasTexels*frame.Cascades[0].TexelSize)
	}
	scale := shadowBiasScale(s)
	cfg.DepthBias *= scale
	cfg.NormalBias *= scale
	if cfg.CasterPadding == 0 {
		if !isFinite32(cfg.DepthBias) || cfg.DepthBias < 0 {
			cfg.DepthBias = 0
		}
		if !isFinite32(cfg.NormalBias) || cfg.NormalBias < 0 {
			cfg.NormalBias = 0
		}
		frame.Config.DepthBias = cfg.DepthBias
		frame.Config.NormalBias = cfg.NormalBias
		return frame
	}
	return render3d.FitCascadesFromCamera(cam, lightDir, cfg)
}

// cascadeCasterPadding returns the render3d.CSMConfig.CasterPadding that extends every cascade of frame toward the light past the nearest point of bounds, so an occluder outside a cascade's bounding sphere but between it and the light still casts into it. A cascade's depth range starts at least its radius, less one texel of snapping, nearer the light than its center, so the padding is the largest distance bounds reaches beyond that, and 0 when bounds lies inside every range.
func cascadeCasterPadding(frame *render3d.CSMFrame, bounds math3d.AABB) float32 {
	if frame.CascadeCount <= 0 || bounds.Empty() {
		return 0
	}
	// Light view space puts points nearer the light at larger Z.
	view := frame.Cascades[0].LightView
	nearest := float32(math.Inf(-1))
	for i := range 8 {
		corner := bounds.Min
		if i&1 != 0 {
			corner.X = bounds.Max.X
		}
		if i&2 != 0 {
			corner.Y = bounds.Max.Y
		}
		if i&4 != 0 {
			corner.Z = bounds.Max.Z
		}
		nearest = max(nearest, view.TransformPoint(corner).Z)
	}
	var padding float32
	for i := range frame.CascadeCount {
		c := &frame.Cascades[i]
		padding = max(padding, nearest-(view.TransformPoint(c.Center).Z+c.Radius-c.TexelSize))
	}
	return padding
}

// applyDirShadowSettings overrides cfg's bias and strength with a light's non-zero LightDoc.Shadow values; zero values keep cfg's.
func applyDirShadowSettings(cfg *render3d.DirectionalShadowConfig, s sceneformat.ShadowSettings) {
	if s.Bias > 0 {
		cfg.DepthBias = s.Bias
	}
	if s.NormalBias > 0 {
		cfg.NormalBias = s.NormalBias
	}
	if s.Opacity > 0 {
		cfg.Strength = s.Opacity
	}
}

// shadowPCFSpacing returns the spacing in shadow map texels between the taps of the 3x3 PCF kernel for a light's LightDoc.Shadow: its Softness, or 1 (adjacent texels, the renderer's default) when Softness is 0. Every shadow map scenemodel draws filters with 3x3 PCF, whose tap step in UV is the texel size the map's uniforms carry (render3d.ShadowUniforms.TexelSize, the spot tiles' and point faces' inverse resolution, or render3d.CSMConfig.PCFSpacing), so the renderer scales that step.
func shadowPCFSpacing(s sceneformat.ShadowSettings) float32 {
	if s.Softness > 0 {
		return s.Softness
	}
	return 1
}

// shadowBiasScale returns the factor a light's Softness scales its shadow map's depth and normal bias by: Softness when it is above 1, else 1. Taps spaced further apart compare the receiver with texels further from it, which on a receiver sloped toward the light lie nearer the light by as much more, so the bias grows with the spacing to keep the surface from shadowing itself.
func shadowBiasScale(s sceneformat.ShadowSettings) float32 {
	return max(shadowPCFSpacing(s), 1)
}

// localShadowBias returns a spot or point light's depth and normal bias: the light's non-zero LightDoc.Shadow values, or depth and normal.
func localShadowBias(depth, normal float32, s sceneformat.ShadowSettings) (float32, float32) {
	if s.Bias > 0 {
		depth = s.Bias
	}
	if s.NormalBias > 0 {
		normal = s.NormalBias
	}
	return depth, normal
}

func (r *Renderer) setupSceneResources(cx *core.Scope, label string, opts RendererOptions) error {
	dev := r.dev
	retained := opts.Retained
	var err error

	newBuf := func(name string, size uint64) (*gpu.Buffer, error) {
		return dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + "." + name,
			Size:     size,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: retained,
		})
	}
	hasProjectors := false
	for _, l := range r.built.Lights {
		if l != nil && l.Projector != nil {
			hasProjectors = true
			break
		}
	}
	clusterCfg := opts.ClusterConfig
	defaultClusterCfg := clusterCfg == (render3d.ClusterConfig{})
	if clusterCfg.Label == "" {
		clusterCfg.Label = label + ".clustered"
	}
	if retained {
		clusterCfg.Retained = true
	}
	// Only a scene with projector lights sizes the cookie atlas: a non-zero tile size preallocates the whole atlas, and Build is the only source of projectors, so a scene without them keeps the lazy 1x1 placeholder.
	if hasProjectors {
		if opts.CookieTileSize > 0 {
			clusterCfg.CookieTileSize = opts.CookieTileSize
		} else if clusterCfg.CookieTileSize == 0 {
			clusterCfg.CookieTileSize = render3d.DefaultCookieTileSize
		}
	}
	if r.clustered, err = render3d.NewClusteredLightSystem(cx, dev, clusterCfg); err != nil {
		if defaultClusterCfg && errors.Is(err, render3d.ErrInvalidClusterConfig) && !clusterCfg.ForceFallback {
			clusterCfg.ForceFallback = true
			r.clustered, err = render3d.NewClusteredLightSystem(cx, dev, clusterCfg)
		}
		if err != nil {
			return fmt.Errorf("scenemodel: clustered lights: %w", err)
		}
	}
	if hasProjectors {
		if err := r.uploadProjectorTextures(label, retained); err != nil {
			return err
		}
	}
	if r.fogBuf, err = newBuf("fog", render3d.FogUniformSize); err != nil {
		return fmt.Errorf("scenemodel: fog buffer: %w", err)
	}
	if err := r.setupLitDecals(label, retained); err != nil {
		return err
	}
	if r.envBuf, err = newBuf("env", r.envUniformSize()); err != nil {
		return fmt.Errorf("scenemodel: env buffer: %w", err)
	}
	if r.dirShadowBuf, err = newBuf("dir_shadow", render3d.ShadowUniformSize); err != nil {
		return fmt.Errorf("scenemodel: directional shadow buffer: %w", err)
	}
	if r.spotShadowBuf, err = newBuf("spot_shadow", render3d.SpotShadowAtlasUniformSize); err != nil {
		return fmt.Errorf("scenemodel: spot shadow buffer: %w", err)
	}
	if r.ptShadowBuf, err = newBuf("point_shadow", render3d.PointShadowAtlasUniformSize); err != nil {
		return fmt.Errorf("scenemodel: point shadow buffer: %w", err)
	}

	// Always allocate a 1x1 black fallback cubemap for unbound reflection probe / sky IBL slots.
	blackCube, err := solidHDRCubemap(math3d.Vec3Zero(), 1)
	if err != nil {
		return fmt.Errorf("scenemodel: dummy ibl cubemap: %w", err)
	}
	if r.dummyCube, err = render3d.UploadCubemapHDR(cx, dev, blackCube, render3d.CubemapUpload{Label: label + ".ibl.dummy", Retained: retained}); err != nil {
		return fmt.Errorf("scenemodel: dummy ibl cubemap upload: %w", err)
	}
	if r.built.Environment.IBLPrefilter != nil && r.built.Environment.IBLIntensity > 0 {
		if r.iblCube, err = render3d.UploadCubemapHDR(cx, dev, r.built.Environment.IBLPrefilter, render3d.CubemapUpload{Label: label + ".ibl", Retained: retained}); err != nil {
			return fmt.Errorf("scenemodel: ibl cubemap: %w", err)
		}
	}
	if !opts.DisableProbes && len(r.reflectionProbes) > 0 {
		r.probeCubes = make([]*render3d.GPUCubemap, len(r.reflectionProbes))
		for i, rp := range r.reflectionProbes {
			if rp == nil || rp.Prefiltered == nil {
				continue
			}
			gc, err := render3d.UploadCubemapHDR(cx, dev, rp.Prefiltered, render3d.CubemapUpload{
				Label:    fmt.Sprintf("%s.probe.%s", label, rp.Object),
				Retained: retained,
			})
			if err != nil {
				return fmt.Errorf("scenemodel: reflection probe %q cubemap: %w", rp.Object, err)
			}
			r.probeCubes[i] = gc
		}
	}

	// Dummy 1x1 depth texture & comparison sampler for inactive shadow slots.
	if r.dummyDepth, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:    label + ".shadow.dummy",
		Width:    1,
		Height:   1,
		Format:   gpu.FormatDepth32Float,
		Usage:    gpu.TextureRenderAttachment | gpu.TextureSampled,
		Retained: retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: dummy depth texture: %w", err)
	}
	if r.shadowSampler, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:     label + ".shadow.sampler",
		MinFilter: gpu.FilterLinear,
		MagFilter: gpu.FilterLinear,
		AddressU:  gpu.AddressClampToEdge,
		AddressV:  gpu.AddressClampToEdge,
		Compare:   gpu.CompareLessEqual,
		Retained:  retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: shadow comparison sampler: %w", err)
	}

	// Allocate shadow maps only for light kinds that have at least one shadow-casting light in the scene.
	// The first shadow-casting directional light in document order decides whether the directional map is cascaded, VSM, or colored.
	var wantDirShadow, wantSpotShadow bool
	wantPtCount := 0
	dirCascades := 0
	var dirFilter sceneformat.ShadowFilter
	dirColored := false
	for _, l := range r.built.Lights {
		if l == nil || !l.Doc.Shadows || l.Doc.Portal {
			continue
		}
		switch l.Doc.Kind {
		case sceneformat.LightDirectional:
			if !wantDirShadow {
				dirCascades = l.Doc.Shadow.Cascades
				dirFilter = l.Doc.Shadow.Filter
				dirColored = l.Doc.Shadow.Colored
			}
			wantDirShadow = true
		case sceneformat.LightSpot, sceneformat.LightArea:
			wantSpotShadow = true
		case sceneformat.LightPoint:
			if wantPtCount < render3d.MaxShadowedPointLights {
				wantPtCount++
			}
		}
	}
	wantPtShadow := wantPtCount > 0
	maxCasters := uint32(max(256, len(r.built.Drawables)*2))
	for _, t := range r.built.TerrainList {
		if t != nil && t.LOD != nil {
			maxCasters += uint32(t.LOD.ChunkCount())
		}
	}
	shadowRes, pointShadowRes := opts.ShadowResolution, opts.PointShadowResolution
	if shadowRes == 0 {
		shadowRes = DefaultShadowResolution
	}
	if pointShadowRes == 0 {
		pointShadowRes = DefaultPointShadowResolution
	}
	if wantDirShadow && dirCascades > 0 {
		cfg := render3d.DefaultCSMConfig()
		cfg.Label = label + ".dir_cascades"
		cfg.CascadeCount = dirCascades
		cfg.Resolution = int(shadowRes)
		cfg.MaxCasters = int(maxCasters)
		cfg.Retained = retained
		if r.csm, err = render3d.NewCascadedShadowMap(cx, dev, cfg); err != nil {
			return fmt.Errorf("scenemodel: cascaded directional shadow map: %w", err)
		}
	} else if wantDirShadow && dirFilter == sceneformat.ShadowFilterVSM {
		vsmCfg := render3d.DefaultVSMShadowConfig()
		vsmCfg.Label = label + ".vsm_shadow"
		vsmCfg.Resolution = shadowRes
		vsmCfg.MaxCasters = maxCasters
		vsmCfg.Retained = retained
		if r.vsmShadow, err = render3d.NewVSMShadowMap(cx, dev, vsmCfg); err != nil {
			return fmt.Errorf("scenemodel: VSM directional shadow map: %w", err)
		}
	} else if wantDirShadow {
		smOpts := render3d.DefaultShadowMapOptions()
		smOpts.Label = label + ".dir_shadow"
		smOpts.Resolution = shadowRes
		smOpts.MaxCasters = maxCasters
		smOpts.Retained = retained
		if r.dirShadow, err = render3d.NewDirectionalShadowMap(cx, dev, smOpts); err != nil {
			return fmt.Errorf("scenemodel: directional shadow map: %w", err)
		}
	}
	if wantSpotShadow {
		cfg := render3d.DefaultSpotShadowConfig()
		cfg.Label = label + ".spot_shadow"
		cfg.Resolution = shadowRes
		cfg.MaxCasters = min(maxCasters, render3d.MaxLocalShadowCasters)
		cfg.Retained = retained
		if r.spotShadow, err = render3d.NewSpotShadowAtlas(cx, dev, cfg); err != nil {
			return fmt.Errorf("scenemodel: spot shadow atlas: %w", err)
		}
	}
	if wantPtShadow {
		cfg := render3d.DefaultPointShadowConfig()
		cfg.Label = label + ".point_shadow"
		cfg.FaceResolution = pointShadowRes
		cfg.MaxLights = uint32(wantPtCount)
		cfg.MaxCasters = min(maxCasters, render3d.MaxLocalShadowCasters)
		cfg.Retained = retained
		if r.pointShadow, err = render3d.NewPointShadowAtlas(cx, dev, cfg); err != nil {
			return fmt.Errorf("scenemodel: point shadow atlas: %w", err)
		}
	}
	if wantDirShadow && (dirColored || opts.ColoredShadows) {
		// Keep Group 1 sampled textures <= 6 (total <= 16 across all pipeline families including 10-texture materials).
		allowTrans := true
		if r.decalAtlas != nil {
			switch {
			case !wantSpotShadow:
				r.sceneDropTex = sceneDropSpotShadow
			case !wantPtShadow:
				r.sceneDropTex = sceneDropPointShadow
			case !hasProjectors:
				r.sceneDropTex = sceneDropCookieAtlas
			default:
				allowTrans = false
			}
		}
		if allowTrans {
			tCfg := render3d.DefaultTransmissiveShadowConfig()
			tCfg.Label = label + ".trans_shadow"
			tCfg.Resolution = shadowRes
			tCfg.MaxCasters = maxCasters
			tCfg.Retained = retained
			if r.transShadow, err = render3d.NewTransmissiveShadowMap(cx, dev, tCfg); err != nil {
				return fmt.Errorf("scenemodel: transmissive shadow map: %w", err)
			}
		}
	}
	if r.csm == nil {
		if r.csmDummyBuf, err = newBuf("csm.dummy", render3d.CSMUniformSize); err != nil {
			return fmt.Errorf("scenemodel: cascaded shadow fallback buffer: %w", err)
		}
	}

	if r.ssaoWhiteTex, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:    label + ".ssao.white",
		Width:    1,
		Height:   1,
		Format:   gpu.FormatRGBA8Unorm,
		Usage:    gpu.TextureSampled | gpu.TextureCopyDst,
		Retained: retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: ssao fallback texture: %w", err)
	}
	dev.WriteTextureMip(r.ssaoWhiteTex, 0, 0, []byte{255, 255, 255, 255}, 4)
	if r.ssaoSampler, err = dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + ".ssao.sampler",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterNearest,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: ssao sampler: %w", err)
	}

	dirSampType := gpu.BindingComparisonSampler
	if r.vsmShadow != nil {
		dirSampType = gpu.BindingSampler
	}
	sceneLayoutEntries := make([]gpu.BindGroupLayoutEntry, 0, 24)
	sceneLayoutEntries = append(sceneLayoutEntries, gpu.BindGroupLayoutEntry{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	if r.sceneDropTex != sceneDropCookieAtlas {
		sceneLayoutEntries = append(sceneLayoutEntries,
			gpu.BindGroupLayoutEntry{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		)
	}
	sceneLayoutEntries = append(sceneLayoutEntries,
		gpu.BindGroupLayoutEntry{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		gpu.BindGroupLayoutEntry{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		gpu.BindGroupLayoutEntry{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		gpu.BindGroupLayoutEntry{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		gpu.BindGroupLayoutEntry{Binding: 7, Visibility: gpu.StageFragment, Type: dirSampType},
		gpu.BindGroupLayoutEntry{Binding: 8, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
	)
	if r.sceneDropTex != sceneDropSpotShadow {
		sceneLayoutEntries = append(sceneLayoutEntries,
			gpu.BindGroupLayoutEntry{Binding: 9, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: 10, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
		)
	}
	sceneLayoutEntries = append(sceneLayoutEntries, gpu.BindGroupLayoutEntry{Binding: 11, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	if r.sceneDropTex != sceneDropPointShadow {
		sceneLayoutEntries = append(sceneLayoutEntries,
			gpu.BindGroupLayoutEntry{Binding: 12, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: 13, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
		)
	}
	sceneLayoutEntries = append(sceneLayoutEntries,
		gpu.BindGroupLayoutEntry{Binding: 14, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		gpu.BindGroupLayoutEntry{Binding: 15, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	)
	sceneLayoutEntries = r.clustered.AppendLocalLayoutEntries(sceneLayoutEntries, sceneClusterBaseBinding)
	sceneLayoutEntries = append(sceneLayoutEntries, gpu.BindGroupLayoutEntry{Binding: sceneCSMBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	if r.decalAtlas != nil {
		sceneLayoutEntries = append(sceneLayoutEntries, gpu.BindGroupLayoutEntry{Binding: sceneDecalAtlasBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture})
	}
	if r.transShadow != nil {
		sceneLayoutEntries = append(sceneLayoutEntries,
			gpu.BindGroupLayoutEntry{Binding: sceneTransShadowUniformBinding, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			gpu.BindGroupLayoutEntry{Binding: sceneTransShadowMapBinding, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		)
	}
	if r.sceneLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label:   label + ".scene",
		Entries: sceneLayoutEntries,
	}); err != nil {
		return fmt.Errorf("scenemodel: scene layout: %w", err)
	}
	if err = r.rebuildSceneGroup(cx, label); err != nil {
		return fmt.Errorf("scenemodel: scene bind group: %w", err)
	}

	// Upload initial fog & env uniforms.
	r.fogScratch = render3d.AppendFogUniforms(r.fogScratch[:0], r.built.Environment.Fog.Uniforms())
	dev.WriteBuffer(r.fogBuf, 0, r.fogScratch)
	r.fogUploaded = r.built.Environment.Fog
	vpW, vpH := r.effectiveViewport()
	r.writeEnvUniform(false, false, false, 0.1, 1000, vpW, vpH)
	return nil
}

// buildSceneBindGroup builds the scene bind group with aoTex as its ambient occlusion. caster builds it for a shadow pass, with stand-ins for the directional, cascaded, variance, spot and point shadow maps, which a pass rendering into one of them must not bind.
func (r *Renderer) buildSceneBindGroup(cx *core.Scope, label string, aoTex *gpu.Texture, caster bool) (*gpu.BindGroup, error) {
	dirBuf, dirBufSize := r.dirShadowBuf, uint64(render3d.ShadowUniformSize)
	dirTex, dirSamp, csmBuf := r.dummyDepth, r.shadowSampler, r.csmDummyBuf
	if r.dirShadow != nil {
		dirTex = r.dirShadow.DepthTexture()
	}
	if r.vsmShadow != nil {
		dirBuf, dirBufSize = r.vsmShadow.UniformBuffer(), render3d.VSMShadowUniformSize
		dirTex, dirSamp = r.vsmShadow.MomentTexture(), r.vsmShadow.Sampler()
	}
	if r.csm != nil {
		dirTex, csmBuf = r.csm.DepthTexture(), r.csm.UniformBuffer()
	}
	spotTex, spotSamp := r.dummyDepth, r.shadowSampler
	if r.spotShadow != nil {
		spotTex, spotSamp = r.spotShadow.DepthTexture(), r.spotShadow.Sampler()
	}
	ptTex, ptSamp := r.dummyDepth, r.shadowSampler
	if r.pointShadow != nil {
		ptTex, ptSamp = r.pointShadow.DepthTexture(), r.pointShadow.Sampler()
	}
	if caster {
		dirTex, spotTex, ptTex = r.dummyDepth, r.dummyDepth, r.dummyDepth
		if r.vsmShadow != nil && r.csm == nil {
			// A variance map's moments are a filterable color texture, which the white AO fallback stands in for.
			dirTex = r.ssaoWhiteTex
		}
	}
	if aoTex == nil {
		aoTex = r.ssaoWhiteTex
	}
	sceneGroupEntries := make([]gpu.BindGroupEntry, 0, 24)
	sceneGroupEntries = append(sceneGroupEntries, gpu.BindGroupEntry{Binding: 0, Buffer: r.clustered.RigBuffer(), Size: render3d.LightUniformSize})
	if r.sceneDropTex != sceneDropCookieAtlas {
		sceneGroupEntries = append(sceneGroupEntries,
			gpu.BindGroupEntry{Binding: 1, Texture: r.clustered.CookieAtlasTexture()},
			gpu.BindGroupEntry{Binding: 2, Sampler: r.clustered.CookieAtlasSampler()},
		)
	}
	sceneGroupEntries = append(sceneGroupEntries,
		gpu.BindGroupEntry{Binding: 3, Buffer: r.fogBuf, Size: render3d.FogUniformSize},
		gpu.BindGroupEntry{Binding: 4, Buffer: r.envBuf, Size: r.envUniformSize()},
		gpu.BindGroupEntry{Binding: 5, Buffer: dirBuf, Size: dirBufSize},
		gpu.BindGroupEntry{Binding: 6, Texture: dirTex},
		gpu.BindGroupEntry{Binding: 7, Sampler: dirSamp},
		gpu.BindGroupEntry{Binding: 8, Buffer: r.spotShadowBuf, Size: render3d.SpotShadowAtlasUniformSize},
	)
	if r.sceneDropTex != sceneDropSpotShadow {
		sceneGroupEntries = append(sceneGroupEntries,
			gpu.BindGroupEntry{Binding: 9, Texture: spotTex},
			gpu.BindGroupEntry{Binding: 10, Sampler: spotSamp},
		)
	}
	sceneGroupEntries = append(sceneGroupEntries, gpu.BindGroupEntry{Binding: 11, Buffer: r.ptShadowBuf, Size: render3d.PointShadowAtlasUniformSize})
	if r.sceneDropTex != sceneDropPointShadow {
		sceneGroupEntries = append(sceneGroupEntries,
			gpu.BindGroupEntry{Binding: 12, Texture: ptTex},
			gpu.BindGroupEntry{Binding: 13, Sampler: ptSamp},
		)
	}
	sceneGroupEntries = append(sceneGroupEntries,
		gpu.BindGroupEntry{Binding: 14, Texture: aoTex},
		gpu.BindGroupEntry{Binding: 15, Sampler: r.ssaoSampler},
	)
	sceneGroupEntries = r.clustered.AppendLocalBindGroupEntries(sceneGroupEntries, sceneClusterBaseBinding)
	sceneGroupEntries = append(sceneGroupEntries, gpu.BindGroupEntry{Binding: sceneCSMBinding, Buffer: csmBuf, Size: render3d.CSMUniformSize})
	if r.decalAtlas != nil {
		sceneGroupEntries = append(sceneGroupEntries, gpu.BindGroupEntry{Binding: sceneDecalAtlasBinding, Texture: r.decalAtlas})
	}
	if r.transShadow != nil {
		sceneGroupEntries = append(sceneGroupEntries,
			gpu.BindGroupEntry{Binding: sceneTransShadowUniformBinding, Buffer: r.transShadow.UniformBuffer(), Size: render3d.TransmissiveShadowUniformSize},
			gpu.BindGroupEntry{Binding: sceneTransShadowMapBinding, Texture: r.transShadow.Texture()},
		)
	}
	return r.dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:   label,
		Layout:  r.sceneLayout,
		Entries: sceneGroupEntries,
	})
}

func (r *Renderer) rebuildSceneGroup(cx *core.Scope, label string) error {
	bg, err := r.buildSceneBindGroup(cx, label+".scene", r.ssaoWhiteTex, false)
	if err != nil {
		return err
	}
	oldWhite := r.sceneGroupWhite
	oldAO := r.sceneGroupAO
	oldCaster := r.sceneCasterGroup
	r.sceneGroupWhite = bg
	r.sceneCasterGroup = nil
	r.sceneGroup = bg
	r.sceneGroupAO = nil
	r.ssaoBoundTex = nil
	r.cookieAtlasEpoch = r.clustered.CookieAtlasEpoch()
	if oldWhite != nil {
		_ = oldWhite.Close()
	}
	if oldAO != nil {
		_ = oldAO.Close()
	}
	if oldCaster != nil {
		_ = oldCaster.Close()
	}
	return nil
}

func (r *Renderer) uploadProjectorTextures(label string, retained bool) error {
	r.projectorTextures = make(map[*Texture]*render3d.GPUTexture)
	byKey := make(map[textureResKey]*render3d.GPUTexture)
	for _, l := range r.built.Lights {
		if l == nil || l.Projector == nil {
			continue
		}
		if _, ok := r.projectorTextures[l.Projector]; ok {
			continue
		}
		key := makeTextureResKey(l.Projector, true)
		if existing, ok := byKey[key]; ok {
			r.projectorTextures[l.Projector] = existing
			continue
		}
		gt, err := r.uploadProjectorTexture(label+".projector."+l.Projector.Name, l.Projector, retained)
		if err != nil {
			return fmt.Errorf("scenemodel: light %q projector %q: %w", l.Object, l.Projector.Name, err)
		}
		byKey[key] = gt
		r.projectorTextures[l.Projector] = gt
		r.projectorUploadCount++
	}
	return nil
}

func (r *Renderer) uploadProjectorTexture(label string, t *Texture, retained bool) (*render3d.GPUTexture, error) {
	opts := render3d.TextureUpload{Label: label, SRGB: true, Retained: retained, Projector: true}
	if t.KTX2 != nil && len(t.KTX2.Bytes) > 0 {
		img, err := ktx2.DecodeRGBA(t.KTX2.Bytes, 0)
		if err != nil {
			return nil, err
		}
		return render3d.UploadTexture(nil, r.dev, img, opts)
	}
	if textureNeedsUploadDownscale(t) {
		buf, err := render3d.PixelBufferFromImageRGBA8(t.Image)
		if err != nil {
			return nil, err
		}
		buf = downscaleRGBA8(buf, t.MaxDimension, true)
		return render3d.UploadTexturePixels(nil, r.dev, buf, opts)
	}
	return render3d.UploadTexture(nil, r.dev, t.Image, opts)
}

func (r *Renderer) ensureCrossFadeDraw(pr *partRecord, id uint64) (*partDraw, error) {
	if cf := pr.crossFade; cf != nil {
		if cf.trans == pr.trans && cf.tinted == pr.tinted && cf.pd.drawBuf != nil && cf.pd.drawBuf.Valid() && cf.pd.probeBuf != nil && cf.pd.probeBuf.Valid() {
			return &cf.pd, nil
		}
		_ = r.closeCrossFadeEntry(cf)
		pr.crossFade = nil
	}
	drawBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.xfade.draw.%d", r.label, id),
		Size:     drawUniformSize(pr.trans, pr.tinted),
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: r.opts.Retained,
	})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: cross-fade draw buffer: %w", err)
	}
	probeBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label:    fmt.Sprintf("%s.xfade.probe.%d", r.label, id),
		Size:     render3d.ProbeIBLUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: r.opts.Retained,
	})
	if err != nil {
		_ = drawBuf.Close()
		return nil, fmt.Errorf("scenemodel: cross-fade probe buffer: %w", err)
	}
	cf := &crossFadeDraw{
		pd:     partDraw{drawBuf: drawBuf, probeBuf: probeBuf},
		trans:  pr.trans,
		tinted: pr.tinted,
	}
	pr.crossFade = cf
	r.residentBufferBytes += drawUniformSize(pr.trans, pr.tinted) + render3d.ProbeIBLUniformSize
	return &cf.pd, nil
}

func (r *Renderer) partDrawFor(pr *partRecord, rd render3d.ResolvedDraw) *partDraw {
	if rd.LODSecondary && pr.crossFade != nil {
		return &pr.crossFade.pd
	}
	return &pr.draw
}

func (r *Renderer) closeCrossFadeEntry(cf *crossFadeDraw) error {
	var err error
	if cf.pd.group != nil {
		err = errors.Join(err, cf.pd.group.Close())
		cf.pd.group = nil
	}
	if cf.pd.transGroup != nil {
		err = errors.Join(err, cf.pd.transGroup.Close())
		cf.pd.transGroup = nil
	}
	err = errors.Join(err, r.closePartClipDraw(&cf.pd))
	if cf.pd.drawBuf != nil {
		err = errors.Join(err, cf.pd.drawBuf.Close())
		cf.pd.drawBuf = nil
		cf.pd.drawWritten = false
		cf.pd.drawUploaded = nil
		if size := drawUniformSize(cf.trans, cf.tinted); r.residentBufferBytes >= size {
			r.residentBufferBytes -= size
		} else {
			r.residentBufferBytes = 0
		}
	}
	if cf.pd.probeBuf != nil {
		r.residentBufferBytes -= min(r.residentBufferBytes, probeUniformSize(&cf.pd))
		err = errors.Join(err, cf.pd.probeBuf.Close())
		cf.pd.probeBuf = nil
		cf.pd.probeSeq = 0
		cf.pd.probeWritten = false
		cf.pd.probeUploaded = nil
	}
	return err
}

func (r *Renderer) rebindPartDraw(pd *partDraw, tex0, tex1, texSky *gpu.Texture) error {
	if pd.group != nil && pd.group.Valid() && pd.tex0 == tex0 && pd.tex1 == tex1 && pd.texSky == texSky {
		return nil
	}
	bg, err := r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  r.label + ".draw",
		Layout: r.drawLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: pd.drawBuf, Size: pd.drawBuf.Size()},
			{Binding: 1, Buffer: pd.probeBuf, Size: probeUniformSize(pd)},
			{Binding: 2, Texture: tex0},
			{Binding: 3, Texture: tex1},
			{Binding: 4, Texture: texSky},
			{Binding: 5, Sampler: r.dummyCube.Sampler()},
		},
	})
	if err != nil {
		return err
	}
	old := pd.group
	pd.group = bg
	pd.tex0, pd.tex1, pd.texSky = tex0, tex1, texSky
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (r *Renderer) setupSkybox(cx *core.Scope, label string, opts RendererOptions) error {
	sky := r.built.Environment.SkyCubemap
	if sky == nil && opts.LinearOutput && r.built.Environment.SkyKind == sceneformat.SkyColor {
		// An 8-bit clear color cannot hold a dark linear sky color, so a linear target draws a `sky: color` background as a one-texel cubemap at full float precision.
		solid, err := solidHDRCubemap(r.built.Environment.SkyColor, 1)
		if err != nil {
			return fmt.Errorf("scenemodel: sky color cubemap: %w", err)
		}
		sky = solid
	}
	if sky == nil {
		return nil
	}
	dev := r.dev
	var err error
	genMips := sky.Size > 1
	if r.skyCube, err = render3d.UploadCubemapHDR(cx, dev, sky, render3d.CubemapUpload{
		Label:        label + ".sky",
		GenerateMips: genMips,
		Retained:     opts.Retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: sky cubemap: %w", err)
	}
	r.skyUploaded = r.built.Environment.SkyCubemap
	if r.skyUniform, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label + ".sky.uniform",
		Size:     skyboxUniformSize,
		Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
		Retained: opts.Retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: sky uniform: %w", err)
	}
	if r.skyLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: label + ".sky",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	}); err != nil {
		return fmt.Errorf("scenemodel: sky layout: %w", err)
	}
	if r.skyGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  label + ".sky",
		Layout: r.skyLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: r.skyUniform, Size: skyboxUniformSize},
			{Binding: 1, Texture: r.skyCube.Texture()},
			{Binding: 2, Sampler: r.skyCube.Sampler()},
		},
	}); err != nil {
		return fmt.Errorf("scenemodel: sky bind group: %w", err)
	}
	skySrc := sceneSkyboxWGSL
	if opts.LinearOutput {
		skySrc = sceneSkyboxLinearWGSL
	}
	mod, err := compileCachedWGSL(skySrc)
	if err != nil {
		return fmt.Errorf("scenemodel: compile sky shader: %w", err)
	}
	colorFormat := opts.ColorFormat
	if colorFormat == gpu.FormatUndefined {
		colorFormat = dev.SurfaceFormat()
	}
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	if r.skyPipe, err = dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:     label + ".sky.pipeline",
		Layouts:   []*gpu.BindGroupLayout{r.skyLayout},
		Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_skybox"},
		Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_skybox"},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil: &gpu.DepthStencilState{
			Format:       depthFormat,
			DepthWrite:   false,
			DepthCompare: gpu.CompareLessEqual,
		},
		Targets:     []gpu.ColorTargetState{{Format: colorFormat, WriteMask: gpu.ColorWriteAll}},
		SampleCount: opts.SampleCount,
		Retained:    opts.Retained,
	}); err != nil {
		return fmt.Errorf("scenemodel: sky pipeline: %w", err)
	}
	return nil
}

// envUniformSize is the byte size of the environment uniform: SceneEnvUniform's own fields, followed by the lit decals when the renderer has them.
func (r *Renderer) envUniformSize() uint64 {
	if r.litDecals {
		return sceneEnvUniformSize + sceneDecalsUniformSize
	}
	return sceneEnvUniformSize
}

func (r *Renderer) writeEnvUniform(dirShadow, ptShadow, spotShadow bool, depthNear, depthFar, vpW, vpH float32) {
	tm := r.built.Environment.ToneMap.Normalized()
	put := func(off int, v float32) {
		binary.LittleEndian.PutUint32(r.envScratch[off:], math.Float32bits(v))
	}
	var ds, ps, ss float32
	if dirShadow {
		ds = 1
	}
	if ptShadow {
		ps = 1
	}
	if spotShadow {
		ss = 1
	}
	var invW, invH float32
	if vpW > 0 && vpH > 0 {
		invW, invH = 1/vpW, 1/vpH
	}
	put(0, tm.Exposure)
	put(4, float32(tm.Operator))
	put(8, ds)
	put(12, ps)
	put(16, ss)
	put(20, depthNear)
	put(24, depthFar)
	put(28, r.csmStrength)
	put(32, invW)
	put(36, invH)
	put(40, float32(r.sceneOutputFlags(r.shading)))
	put(44, 0)
	if r.envWritten && r.envScratch == r.envUploaded {
		return
	}
	r.envUploaded = r.envScratch
	r.envWritten = true
	r.dev.WriteBuffer(r.envBuf, 0, r.envScratch[:])
}

func (r *Renderer) writeSkyUniform(cam *scene3d.Camera) {
	if r.skyUniform == nil || cam == nil {
		return
	}
	r.encodeSceneSkyUniform(r.skyScratch[:], cam)
	if r.skyBytesWritten && r.skyScratch == r.skyUploadedBytes {
		return
	}
	r.skyUploadedBytes = r.skyScratch
	r.skyBytesWritten = true
	r.dev.WriteBuffer(r.skyUniform, 0, r.skyScratch[:])
}

// colorFormatFor returns the color target format for shading s: non-lit pipelines (unlit and auxiliary depth/normal/object-ID passes) on a bloom-enabled renderer target the caller's display format directly so they bypass bloom and tone mapping.
func (r *Renderer) colorFormatFor(s Shading) gpu.TextureFormat {
	fmt := r.opts.ColorFormat
	if s != ShadingLit && r.bloomPost != nil {
		fmt = r.callerColorFormat
	}
	if fmt == gpu.FormatUndefined {
		fmt = r.dev.SurfaceFormat()
	}
	return fmt
}

// sampleCountFor returns the MSAA sample count for shading s: non-lit pipelines on a bloom-enabled renderer target the caller's attachment directly.
func (r *Renderer) sampleCountFor(s Shading) int {
	if s != ShadingLit && r.bloomPost != nil {
		return r.callerSampleCount
	}
	return r.opts.SampleCount
}

const (
	// unlitPipeline is bit 2 of DrawPipeline, set for parts whose Material.Unlit is true.
	unlitPipeline = 4
	// mirroredPipeline is set in the PipelineID of a part whose world matrix has a negative determinant, on top of its DrawPipeline ID; Renderer draws it with that ID's pipeline made with clockwise front faces.
	mirroredPipeline = 8
	// lmMirroredPipeline is the mirrored bit in r.lmPipes and r.normalPipes (litPipeIndex space).
	lmMirroredPipeline = 4
	// coloredPipelineBit is bit 8 of PipelineID, set for parts carrying linear RGBA vertex colors (drawn with render3d.ColoredVertexLayout).
	coloredPipelineBit uint32 = 256
	// featurePipelineBit is bit 10 of PipelineID (after toonPipelineBit = 512), set for non-lightmapped, non-transmissive, non-toon lit parts whose material enables rim, backlight or anisotropy; Renderer draws them in ShadingLit with featurePipes (or their colored/normal-mapped variants) and ignores the bit in non-lit shadings.
	featurePipelineBit uint32 = 1024
)

// drawsFeatures reports whether Renderer shades a part with m using the lit rim/backlight/anisotropy pipeline variant.
func drawsFeatures(m *Material) bool {
	return hasFeatures(m) && !m.Unlit && !drawsToon(m) && !drawsTransmission(m) && m.Shader == nil && m.ShaderGraph == nil
}

// pipelineGroup returns the group of eight pipeline IDs (0-15), sharing every bit above alpha, sidedness and unlit (bits 0-2), that the pipeline of PipelineID id is made in.
func pipelineGroup(id uint32) int {
	return int((id &^ (normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit)) >> 3)
}

// litPipeIndex maps a lit PipelineID (with or without normalMapPipelineBit, coloredPipelineBit, toonPipelineBit or featurePipelineBit) into the compact lit-only space [0, litPipelineIDs) for r.lmPipes, r.lmColoredPipes, r.normalPipes, r.normalColoredPipes, r.toonPipes and the feature pipeline arrays by removing unlitPipeline (bit 2).
func litPipeIndex(id uint32) int {
	id &^= normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit
	return int((id & 3) | ((id &^ 7) >> 1))
}

func (r *Renderer) ensureFeatureTexLayout() error {
	if r.featureTexLayout != nil {
		return nil
	}
	baseCount := uint32(2 * (1 + materialMapCount))
	entries := make([]gpu.BindGroupLayoutEntry, 0, baseCount+1)
	for b := uint32(0); b < baseCount; b += 2 {
		entries = append(entries,
			gpu.BindGroupLayoutEntry{Binding: b, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			gpu.BindGroupLayoutEntry{Binding: b + 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler})
	}
	entries = append(entries, gpu.BindGroupLayoutEntry{Binding: baseCount, Visibility: gpu.StageFragment, Type: gpu.BindingUniform})
	var err error
	if r.featureTexLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   r.label + ".material.features",
		Entries: entries,
	}); err != nil {
		return fmt.Errorf("scenemodel: feature texture layout: %w", err)
	}
	return nil
}

func (r *Renderer) ensureFeatureNormalTexLayout() error {
	if r.featureNormalTexLayout != nil {
		return nil
	}
	var err error
	if r.featureNormalTexLayout, err = r.dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   r.label + ".normalmap.features",
		Entries: normalMapLayoutEntries(true),
	}); err != nil {
		return fmt.Errorf("scenemodel: normal-mapped feature texture layout: %w", err)
	}
	return nil
}

func featureLitShader(fallback, linearOutput, colored bool) (src, suffix string) {
	body := litFeaturesFragmentBodyWGSL
	if colored {
		body = coloredBaseExpr(body, true)
	}
	tail := litFragmentTailWGSL
	if linearOutput {
		tail = linearFragmentTailWGSL
	}
	src = featuresShaderPreludeWGSL(fallback, colored) + body + tail
	switch {
	case !colored && !fallback && !linearOutput:
		suffix = ".features"
	case !colored && fallback && !linearOutput:
		suffix = ".fallback.features"
	case !colored && fallback && linearOutput:
		suffix = ".fallback.linear.features"
	case !colored && !fallback && linearOutput:
		suffix = ".linear.features"
	case colored && !fallback && !linearOutput:
		suffix = ".colored.features"
	case colored && fallback && !linearOutput:
		suffix = ".fallback.colored.features"
	case colored && fallback && linearOutput:
		suffix = ".fallback.colored.linear.features"
	default:
		suffix = ".colored.linear.features"
	}
	return src, suffix
}

// ensureFeaturePipelineGroups lazily creates the lit feature-enabled pipeline variants (rim, backlight, anisotropy, sheen, subsurface, specular layer) for every pipeline group whose bit is set in groups, for the requested vertex-color, normal-map, lobe-map and specular-layer combination; a specular layer implies lobe maps.
func (r *Renderer) ensureFeaturePipelineGroups(groups uint16, colored, normalMapped, lobeMapped, specularLayer bool) error {
	lobeMapped = lobeMapped || specularLayer
	var dst *[litPipelineIDs]*gpu.Pipeline
	switch {
	case lobeMapped:
		dst = &r.featureLobePipes[featureLobeVariant(colored, normalMapped, specularLayer)]
	case colored && normalMapped:
		dst = &r.featureNormalColoredPipes
	case colored:
		dst = &r.featureColoredPipes
	case normalMapped:
		dst = &r.featureNormalPipes
	default:
		dst = &r.featurePipes
	}
	var missing uint16
	for g := range pipelineIDs >> 3 {
		if groups&(1<<g) != 0 && dst[g<<2] == nil {
			missing |= 1 << g
		}
	}
	if missing == 0 {
		return nil
	}
	var matLayout *gpu.BindGroupLayout
	if lobeMapped {
		var err error
		if matLayout, err = r.ensureFeatureLobeTexLayout(normalMapped); err != nil {
			return err
		}
	} else if normalMapped {
		if err := r.ensureFeatureNormalTexLayout(); err != nil {
			return err
		}
		matLayout = r.featureNormalTexLayout
	} else {
		if err := r.ensureFeatureTexLayout(); err != nil {
			return err
		}
		matLayout = r.featureTexLayout
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	src, suffix := featureLitShader(fallback, opts.LinearOutput, colored)
	if lobeMapped {
		var err error
		if src, err = lobeMappedFeaturesWGSL(src, normalMapped); err != nil {
			return err
		}
		suffix += ".lobemaps"
	}
	if specularLayer {
		var err error
		if src, err = specularLayerFeaturesWGSL(src); err != nil {
			return err
		}
		suffix += ".speclayer"
	}
	if normalMapped {
		var err error
		src, err = normalMappedFeaturesWGSL(src, colored)
		if err != nil {
			return err
		}
		suffix += ".normalmap"
	}
	mod, err := r.litShaderModule(src)
	if err != nil {
		return fmt.Errorf("scenemodel: compile lit feature shader: %w", err)
	}
	colorFormat := r.colorFormatFor(ShadingLit)
	sampleCount := r.sampleCountFor(ShadingLit)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = matLayout
	var vbufs []gpu.VertexBufferLayout
	switch {
	case colored && normalMapped:
		vbufs = []gpu.VertexBufferLayout{render3d.ColoredVertexLayout(), normalMapTangentLayoutAt(coloredNormalMapTangentLocation)}
	case colored:
		vbufs = []gpu.VertexBufferLayout{render3d.ColoredVertexLayout()}
	case normalMapped:
		vbufs = []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), normalMapTangentLayout()}
	default:
		vbufs = []gpu.VertexBufferLayout{render3d.MeshVertexLayout()}
	}
	for g := range pipelineIDs >> 3 {
		if missing&(1<<g) == 0 {
			continue
		}
		base, frontFace := g<<3, gpu.FrontCCW
		if base&mirroredPipeline != 0 {
			frontFace = gpu.FrontCW
		}
		for sub := range 4 {
			id := base | sub
			idx := g<<2 | sub
			blend := sub&2 != 0
			cull, depth := pipelineState(id, depthFormat)
			target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
			if blend {
				target.Blend = gpu.BlendAlpha()
			}
			pipe, err := r.createPartPipeline(gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, suffix),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				VertexBuffers: vbufs,
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
				DepthStencil:  depth,
				Targets:       []gpu.ColorTargetState{target},
				SampleCount:   sampleCount,
				Retained:      opts.Retained,
			})
			if err != nil {
				for clean := g << 2; clean < idx; clean++ {
					if p := dst[clean]; p != nil {
						_ = p.Close()
						dst[clean] = nil
					}
				}
				return fmt.Errorf("scenemodel: lit feature pipeline %d: %w", id, err)
			}
			dst[idx] = pipe
		}
	}
	return nil
}

// sceneShaders returns the WGSL sources and debug label suffixes for shading s, fallback mode, linear HDR output, and vertex colors.
func sceneShaders(s Shading, fallback, linearOutput, colored bool) (litSrc, litSuffix, unlitSrc, unlitSuffix string) {
	prelude := shaderPreludeWGSL(fallback, colored)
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
		if colored {
			body = coloredBaseExpr(body, true)
		}
		litSrc = prelude + body
		switch {
		case !colored && !fallback:
			litSuffix = "." + s.String()
		case !colored && fallback:
			litSuffix = ".fallback." + s.String()
		case colored && !fallback:
			litSuffix = ".colored." + s.String()
		default:
			litSuffix = ".fallback.colored." + s.String()
		}
		return litSrc, litSuffix, litSrc, litSuffix
	}
	tail := litFragmentTailWGSL
	if linearOutput {
		tail = linearFragmentTailWGSL
	}
	litBody := litFragmentBodyWGSL
	unlitBody := materialUnlitFragmentBodyWGSL
	if colored {
		litBody = coloredBaseExpr(litBody, true)
		unlitBody = coloredBaseExpr(unlitBody, true)
	}
	if !colored && !fallback && !linearOutput {
		litSrc = ShaderWGSL
	} else {
		litSrc = prelude + litBody + tail
	}
	unlitSrc = prelude + unlitBody + tail
	switch {
	case !colored && !fallback && !linearOutput:
		litSuffix, unlitSuffix = "", ".mat_unlit"
	case !colored && fallback && !linearOutput:
		litSuffix, unlitSuffix = ".fallback", ".fallback.mat_unlit"
	case !colored && fallback && linearOutput:
		litSuffix, unlitSuffix = ".fallback.linear", ".fallback.linear.mat_unlit"
	case !colored && !fallback && linearOutput:
		litSuffix, unlitSuffix = ".linear", ".linear.mat_unlit"
	case colored && !fallback && !linearOutput:
		litSuffix, unlitSuffix = ".colored", ".colored.mat_unlit"
	case colored && fallback && !linearOutput:
		litSuffix, unlitSuffix = ".fallback.colored", ".fallback.colored.mat_unlit"
	case colored && fallback && linearOutput:
		litSuffix, unlitSuffix = ".fallback.colored.linear", ".fallback.colored.linear.mat_unlit"
	default:
		litSuffix, unlitSuffix = ".colored.linear", ".colored.linear.mat_unlit"
	}
	return litSrc, litSuffix, unlitSrc, unlitSuffix
}

// createPipelines creates the uncolored pipelines of pipeline group g for shading s (and for ShadingLit the group's normal-mapped variants), and with group 0 the terrain pipelines too.
func (r *Renderer) createPipelines(s Shading, g int) error {
	return r.createPipelineGroup(s, g, false)
}

// createColoredPipelines creates the vertex-colored (render3d.ColoredVertexLayout) pipelines of pipeline group g for shading s (and for ShadingLit the group's colored normal-mapped variants).
func (r *Renderer) createColoredPipelines(s Shading, g int) error {
	return r.createPipelineGroup(s, g, true)
}

func (r *Renderer) createPipelineGroup(s Shading, g int, colored bool) error {
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	litSrc, litSuffix, _, unlitSuffix := sceneShaders(s, fallback, opts.LinearOutput, colored)
	var litMod *gpu.ShaderModule
	var err error
	if s == ShadingLit {
		litMod, err = r.litShaderModule(litSrc)
	} else {
		litMod, err = r.nonLitShaderModule(litSrc)
	}
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s shader: %w", s, err)
	}
	colorFormat := r.colorFormatFor(s)
	sampleCount := r.sampleCountFor(s)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout
	base, frontFace := g<<3, gpu.FrontCCW
	if base&mirroredPipeline != 0 {
		frontFace = gpu.FrontCW
	}
	vertexLayout := render3d.MeshVertexLayout()
	if colored {
		vertexLayout = render3d.ColoredVertexLayout()
	}
	// For ShadingLit, only compile and build the 4 lit pipelines here; unlit-material (base+4..base+7) and normal-mapped pipelines are created lazily on first draw via ensureUnlitPipelineGroups and ensureNormalPipelineGroups.
	count := 8
	if s == ShadingLit {
		count = 4
	}
	for id := base; id < base+count; id++ {
		blend := id&2 != 0
		suffix := litSuffix
		if id&unlitPipeline != 0 {
			suffix = unlitSuffix
		}
		cull, depth := pipelineState(id, depthFormat)
		target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
		if blend {
			target.Blend = gpu.BlendAlpha()
		}
		desc := gpu.PipelineDesc{
			Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, suffix),
			Layouts:       layouts,
			Vertex:        gpu.ShaderStage{Module: litMod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: litMod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
			DepthStencil:  depth,
			Targets:       []gpu.ColorTargetState{target},
			SampleCount:   sampleCount,
			Retained:      opts.Retained,
		}
		pipe, err := r.createPartPipeline(desc)
		if err != nil {
			return fmt.Errorf("scenemodel: %s pipeline %d: %w", s, id, err)
		}
		if colored {
			r.coloredPipes[s][id] = pipe
		} else {
			r.pipes[s][id] = pipe
		}
	}
	if colored || g != 0 {
		return nil
	}
	return r.createTerrainPipelines(s)
}

// ensureUnlitPipelineGroups lazily creates the ShadingLit unlit-material pipelines (ids base+4..base+7) of every pipeline group with its bit set in groups.
func (r *Renderer) ensureUnlitPipelineGroups(groups uint16, colored bool) error {
	var missing uint16
	for g := 0; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 {
			continue
		}
		id0 := g<<3 + unlitPipeline
		if colored {
			if r.coloredPipes[ShadingLit][id0] != nil {
				continue
			}
		} else {
			if r.pipes[ShadingLit][id0] != nil {
				continue
			}
		}
		missing |= 1 << g
	}
	if missing == 0 {
		return nil
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	_, _, unlitSrc, unlitSuffix := sceneShaders(ShadingLit, fallback, opts.LinearOutput, colored)
	unlitMod, err := r.nonLitShaderModule(unlitSrc)
	if err != nil {
		return fmt.Errorf("scenemodel: compile %s unlit-material shader: %w", ShadingLit, err)
	}
	colorFormat := r.colorFormatFor(ShadingLit)
	sampleCount := r.sampleCountFor(ShadingLit)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout
	vertexLayout := render3d.MeshVertexLayout()
	if colored {
		vertexLayout = render3d.ColoredVertexLayout()
	}
	for g := 0; g < pipelineIDs>>3; g++ {
		if missing&(1<<g) == 0 {
			continue
		}
		base, frontFace := g<<3, gpu.FrontCCW
		if base&mirroredPipeline != 0 {
			frontFace = gpu.FrontCW
		}
		for id := base + unlitPipeline; id < base+8; id++ {
			blend := id&2 != 0
			cull, depth := pipelineState(id, depthFormat)
			target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
			if blend {
				target.Blend = gpu.BlendAlpha()
			}
			desc := gpu.PipelineDesc{
				Label:         fmt.Sprintf("%s.pipeline.%d%s", label, id, unlitSuffix),
				Layouts:       layouts,
				Vertex:        gpu.ShaderStage{Module: unlitMod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: unlitMod, EntryPoint: "fs_main"},
				VertexBuffers: []gpu.VertexBufferLayout{vertexLayout},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
				DepthStencil:  depth,
				Targets:       []gpu.ColorTargetState{target},
				SampleCount:   sampleCount,
				Retained:      opts.Retained,
			}
			pipe, err := r.createPartPipeline(desc)
			if err != nil {
				for cid := base + unlitPipeline; cid < id; cid++ {
					if colored {
						if p := r.coloredPipes[ShadingLit][cid]; p != nil {
							_ = p.Close()
							r.coloredPipes[ShadingLit][cid] = nil
						}
					} else {
						if p := r.pipes[ShadingLit][cid]; p != nil {
							_ = p.Close()
							r.pipes[ShadingLit][cid] = nil
						}
					}
				}
				return fmt.Errorf("scenemodel: %s pipeline %d: %w", ShadingLit, id, err)
			}
			if colored {
				r.coloredPipes[ShadingLit][id] = pipe
			} else {
				r.pipes[ShadingLit][id] = pipe
			}
		}
	}
	return nil
}

// ensureNormalPipelineGroups lazily creates the ShadingLit normal-mapped pipelines of every pipeline group with its bit set in groups.
func (r *Renderer) ensureNormalPipelineGroups(groups uint16, colored bool) error {
	var missing uint16
	for g := 0; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 {
			continue
		}
		if colored {
			if r.normalColoredPipes[g<<2] != nil {
				continue
			}
		} else {
			if r.normalPipes[g<<2] != nil {
				continue
			}
		}
		missing |= 1 << g
	}
	if missing == 0 {
		return nil
	}
	label, opts := r.label, r.opts
	fallback := r.clustered != nil && r.clustered.IsFallback()
	litSrc, litSuffix, _, _ := sceneShaders(ShadingLit, fallback, opts.LinearOutput, colored)
	normalMod, err := r.compileNormalMapShader(litSrc, colored)
	if err != nil {
		return err
	}
	colorFormat := r.colorFormatFor(ShadingLit)
	sampleCount := r.sampleCountFor(ShadingLit)
	depthFormat := opts.DepthFormat
	if depthFormat == gpu.FormatUndefined {
		depthFormat = gpu.FormatDepth24Plus
	}
	layouts := make([]*gpu.BindGroupLayout, BaseColorGroup+1)
	layouts[render3d.CameraGroup] = r.cam.Layout()
	layouts[render3d.LightGroup] = r.sceneLayout
	layouts[render3d.PBRDrawGroup] = r.drawLayout
	layouts[BaseColorGroup] = r.texLayout
	for g := 0; g < pipelineIDs>>3; g++ {
		if missing&(1<<g) == 0 {
			continue
		}
		base, frontFace := g<<3, gpu.FrontCCW
		if base&mirroredPipeline != 0 {
			frontFace = gpu.FrontCW
		}
		for id := base; id < base+4; id++ {
			blend := id&2 != 0
			cull, depth := pipelineState(id, depthFormat)
			target := gpu.ColorTargetState{Format: colorFormat, WriteMask: gpu.ColorWriteAll}
			if blend {
				target.Blend = gpu.BlendAlpha()
			}
			desc := gpu.PipelineDesc{
				Label:        fmt.Sprintf("%s.pipeline.%d%s", label, id, litSuffix),
				Layouts:      layouts,
				Vertex:       gpu.ShaderStage{Module: normalMod, EntryPoint: "vs_main"},
				Fragment:     gpu.ShaderStage{Module: normalMod, EntryPoint: "fs_main"},
				Primitive:    gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
				DepthStencil: depth,
				Targets:      []gpu.ColorTargetState{target},
				SampleCount:  sampleCount,
				Retained:     opts.Retained,
			}
			if colored {
				err = r.createColoredNormalMapPipeline(desc, normalMod, id)
			} else {
				err = r.createNormalMapPipeline(desc, normalMod, id)
			}
			if err != nil {
				for cid := g << 2; cid < g<<2+4; cid++ {
					if colored {
						if p := r.normalColoredPipes[cid]; p != nil {
							_ = p.Close()
							r.normalColoredPipes[cid] = nil
						}
					} else {
						if p := r.normalPipes[cid]; p != nil {
							_ = p.Close()
							r.normalPipes[cid] = nil
						}
					}
				}
				return err
			}
		}
	}
	return nil
}

// ensurePipelineGroups creates the pipelines of every pipeline group other than 0 with its bit set in groups that a part drawn with shading s may use, the first time a part of that group is drawn: the scene pipelines (plus normal-mapped variants for ShadingLit) and, once lightmap pipelines exist, the lightmap ones. A group that fails is left unmade and the error returned.
func (r *Renderer) ensurePipelineGroups(s Shading, groups uint16) error {
	for g := 1; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 || r.pipes[s][g<<3] != nil {
			continue
		}
		if err := r.createPipelines(s, g); err != nil {
			for id := g << 3; id < g<<3+8; id++ {
				if p := r.pipes[s][id]; p != nil {
					_ = p.Close()
					r.pipes[s][id] = nil
				}
			}
			if s == ShadingLit {
				for id := g << 2; id < g<<2+4; id++ {
					if p := r.normalPipes[id]; p != nil {
						_ = p.Close()
						r.normalPipes[id] = nil
					}
				}
			}
			return err
		}
	}
	if r.lmPipes[0] != nil {
		if err := r.ensureLightmapPipelines(groups); err != nil {
			return err
		}
	}
	if r.outlineEnvGroup != nil && !s.auxiliary() && groups&mirroredPipelineGroupsMask != 0 {
		return r.ensureOutlinePipelines(s, true)
	}
	return nil
}

// ensureColoredPipelineGroups lazily creates the vertex-colored pipelines of every pipeline group (including group 0) with its bit set in groups for shading s (plus colored normal-mapped variants for ShadingLit and colored lightmap pipelines when lightmaps are initialized). A group that fails is left unmade and the error returned.
func (r *Renderer) ensureColoredPipelineGroups(s Shading, groups uint16) error {
	for g := 0; g < pipelineIDs>>3; g++ {
		if groups&(1<<g) == 0 || r.coloredPipes[s][g<<3] != nil {
			continue
		}
		if err := r.createColoredPipelines(s, g); err != nil {
			for id := g << 3; id < g<<3+8; id++ {
				if p := r.coloredPipes[s][id]; p != nil {
					_ = p.Close()
					r.coloredPipes[s][id] = nil
				}
			}
			if s == ShadingLit {
				for id := g << 2; id < g<<2+4; id++ {
					if p := r.normalColoredPipes[id]; p != nil {
						_ = p.Close()
						r.normalColoredPipes[id] = nil
					}
				}
			}
			return err
		}
	}
	if r.lmPipes[0] != nil {
		if err := r.ensureColoredLightmapPipelines(groups); err != nil {
			return err
		}
	}
	if r.outlineEnvGroup != nil && !s.auxiliary() && groups&mirroredPipelineGroupsMask != 0 {
		return r.ensureOutlinePipelines(s, true)
	}
	return nil
}

// ensureBaseShadingPipelines ensures group 0's base pipelines (and terrain/foliage
// pipelines) for shading s exist, rolling back any partial allocations on failure.
func (r *Renderer) ensureBaseShadingPipelines(s Shading) error {
	if r.pipes[s][0] != nil {
		return nil
	}
	if err := r.createPipelines(s, 0); err != nil {
		for id, p := range r.pipes[s] {
			if p != nil {
				_ = p.Close()
				r.pipes[s][id] = nil
			}
		}
		if r.terrainPipes[s] != nil {
			_ = r.terrainPipes[s].Close()
			r.terrainPipes[s] = nil
		}
		for id, p := range r.foliagePipes[s] {
			if p != nil {
				_ = p.Close()
				r.foliagePipes[s][id] = nil
			}
		}
		return err
	}
	return nil
}

// SetShading makes Draw shade the parts with s from the next frame on. The first change to a shading other than ShadingLit creates its pipelines, under the scope given to NewRenderer, and returns an error when they cannot be created, leaving the shading as it was; so does an unknown Shading or a closed renderer.
func (r *Renderer) SetShading(s Shading) error {
	if r == nil || r.cam == nil {
		return errors.New("scenemodel: SetShading on a closed renderer")
	}
	if s >= shadingCount {
		return fmt.Errorf("scenemodel: unknown shading %d", uint8(s))
	}
	if err := r.ensureBaseShadingPipelines(s); err != nil {
		return err
	}
	// The last plan may hold parts of other pipeline groups, which Draw records with s before the next Prepare.
	if err := r.ensurePipelineGroups(s, r.pipeGroups); err != nil {
		return err
	}
	if r.coloredPipeGroups != 0 {
		if err := r.ensureColoredPipelineGroups(s, r.coloredPipeGroups); err != nil {
			return err
		}
	}
	if r.outlineEnvGroup != nil && !s.auxiliary() {
		if err := r.ensureOutlinePipelines(s, (r.pipeGroups|r.coloredPipeGroups)&mirroredPipelineGroupsMask != 0); err != nil {
			return err
		}
	}
	if s == ShadingLit {
		if r.unlitPipeGroups != 0 {
			if err := r.ensureUnlitPipelineGroups(r.unlitPipeGroups, false); err != nil {
				return err
			}
		}
		if r.unlitColoredPipeGroups != 0 {
			if err := r.ensureUnlitPipelineGroups(r.unlitColoredPipeGroups, true); err != nil {
				return err
			}
		}
		if r.normalPipeGroups != 0 {
			if err := r.ensureNormalPipelineGroups(r.normalPipeGroups, false); err != nil {
				return err
			}
		}
		if r.normalColoredPipeGroups != 0 {
			if err := r.ensureNormalPipelineGroups(r.normalColoredPipeGroups, true); err != nil {
				return err
			}
		}
		if err := r.ensureToonPipelines(); err != nil {
			return err
		}
		if err := r.ensureMToonPipelines(); err != nil {
			return err
		}
	}
	if err := r.ensureInstancedPipelines(s); err != nil {
		return err
	}
	r.shading = s
	if r.recordingManifest {
		r.captureCompiledVariants()
	}
	return nil
}

// SetDepthRange sets the linear view-depth range ShadingDepth maps to white (near) and black (far) from the next Prepare on, so a sequence of frames can share one mapping. SetDepthRange(0, 0) restores the default, the near and far planes of the camera given to Prepare. A range with a negative or non-finite bound or with far not beyond near is ignored.
func (r *Renderer) SetDepthRange(near, far float32) {
	if r == nil {
		return
	}
	if near == 0 && far == 0 {
		r.depthNear, r.depthFar = 0, 0
		return
	}
	if !isFinite32(near) || !isFinite32(far) || near < 0 || far <= near {
		return
	}
	r.depthNear, r.depthFar = near, far
}

// depthRange returns the view-depth range ShadingDepth maps for cam: SetDepthRange's, or else cam's near and far planes.
func (r *Renderer) depthRange(cam *scene3d.Camera) (near, far float32) {
	if r.depthFar > 0 {
		return r.depthNear, r.depthFar
	}
	near, far = 0.1, 1000
	if cam != nil && isFinite32(cam.Projection.Near) && isFinite32(cam.Projection.Far) && cam.Projection.Far > cam.Projection.Near {
		near, far = cam.Projection.Near, cam.Projection.Far
	}
	return near, far
}

// Shading returns how Draw shades the parts (SetShading).
func (r *Renderer) Shading() Shading {
	if r == nil {
		return ShadingLit
	}
	return r.shading
}

// HasSky reports whether DrawSky draws anything: the built scene has a gradient, procedural, HDR or physical skybox cubemap, or a `sky: color` sky under RendererOptions.LinearOutput.
func (r *Renderer) HasSky() bool {
	return r != nil && !r.skipSky && r.skyPipe != nil && r.skyGroup != nil
}

// ClearColor returns the scene environment's solid sky color when SkyKind is SkyColor, or fallback otherwise. The color is tone-mapped for display with the environment's current exposure, or under RendererOptions.LinearOutput (and lit shading when environment.glow or environment.autoExposure renders through an internal HDR target) the linear sky color, so a PostTarget grades the background like the geometry (DrawSky then redraws it at full float precision).
func (r *Renderer) ClearColor(fallback core.Color) core.Color {
	if r != nil && r.shading == ShadingNormal {
		return core.RGB(0x808080)
	}
	if r != nil && (r.shading == ShadingDepth || r.shading == ShadingObjectID) {
		return core.RGB(0x000000)
	}
	if r != nil && r.built != nil && r.built.Environment.SkyKind == sceneformat.SkyColor {
		scaled := r.built.Environment.SkyColor.Scale(r.BackgroundIntensity())
		if r.opts.LinearOutput && (r.bloomPost == nil || r.shading == ShadingLit) {
			return srgbColorFromVec3(scaled)
		}
		return skyClearColor(scaled, r.built.Environment.ToneMap)
	}
	return fallback
}

// sanitizeAlphaCutoff guards GPU uniforms against non-finite or negative alpha cutoffs: NaN falls back to 0.5, negative values clamp to 0 (keeping every fragment as glTF specifies), and +Inf clamps to 2 so every [0, 1] fragment is discarded without uploading IEEE Inf.
func sanitizeAlphaCutoff(c float32) float32 {
	f := float64(c)
	if math.IsNaN(f) {
		return 0.5
	}
	if c <= 0 {
		return 0
	}
	if math.IsInf(f, 1) {
		return 2
	}
	return c
}

// drawBlendModePtr is drawBlendMode taking a pointer to avoid copying the ~1.6 KB Material struct on per-frame hot paths.
func drawBlendModePtr(m *Material) render3d.BlendMode {
	if m.ShadowCatcher || m.AlphaMode == render3d.AlphaBlend {
		return render3d.BlendAlphaBlend
	}
	if m.AlphaMode == render3d.AlphaMask || m.AlphaHash {
		return render3d.BlendAlphaMask
	}
	return render3d.BlendOpaque
}

// drawPipelinePtr is DrawPipeline taking a pointer to avoid copying the ~1.6 KB Material struct on per-frame hot paths.
func drawPipelinePtr(m *Material) uint32 {
	var id uint32
	if m.DoubleSided {
		id = 1
	}
	blend := m.ShadowCatcher || m.AlphaMode == render3d.AlphaBlend
	if blend {
		id += 2
	}
	if m.Unlit {
		id += 4
	}
	if m.CullFront {
		id |= cullFrontPipeline
	}
	if (m.DepthWrite == DepthWriteOff && !blend) || (m.DepthWrite == DepthWriteOn && blend) {
		id |= depthWriteFlippedPipeline
	}
	if m.NoDepthTest {
		id |= noDepthTestPipeline
	}
	return id
}

func builtDataLayerRev(b *Built) uint64 {
	if b == nil || b.dataLayers == nil {
		return 0
	}
	return b.dataLayers.revision
}

func (r *Renderer) hasLightmaps() bool {
	if r == nil || r.built == nil {
		return false
	}
	dlRev := builtDataLayerRev(r.built)
	if r.builtLightmapValid && r.builtLightmapDrawables == len(r.built.Drawables) && r.builtLightmapDLRev == dlRev {
		return r.builtHasLightmaps || r.lightmapHandleCount > 0
	}
	r.builtHasLightmaps = r.built.HasLightmaps()
	r.builtLightmapDrawables = len(r.built.Drawables)
	r.builtLightmapDLRev = dlRev
	r.builtLightmapValid = true
	return r.builtHasLightmaps || r.lightmapHandleCount > 0
}

// syncVertexUVSetsFast is the per-frame fast path for syncVertexUVSets: when a part already uses UV set 0 and none of the six UV-set fields on its Material select set 1, vertexUVSet is guaranteed to be 0 without inspecting every SlotUVs transform.
func (r *Renderer) syncVertexUVSetsFast() error {
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		ref := handleRef{slot: hSlot, gen: he.gen}
		for pi := range he.parts {
			pr := &he.parts[pi]
			var mat *Material
			if pr.lodSrc == nil {
				mat = &pr.part.Material
			} else {
				mat = recordMaterial(pr)
			}
			if pr.uvSet == 0 && mat.UVTexCoord != 1 &&
				(mat.SlotUVs.BaseColor.UVSet|mat.SlotUVs.MetallicRoughness.UVSet|mat.SlotUVs.Normal.UVSet|mat.SlotUVs.Occlusion.UVSet|mat.SlotUVs.Emissive.UVSet) == 0 {
				continue
			}
			if set := vertexUVSet(mat); set != pr.uvSet {
				if err := r.movePartToUVSet(he, pr, set, ref); err != nil {
					return err
				}
			}
		}
		for ii := range he.instanced {
			gi := &he.instanced[ii]
			for pi := range gi.parts {
				gp := &gi.parts[pi]
				mat := &gp.part.Material
				if gp.uvSet == 0 && mat.UVTexCoord != 1 &&
					(mat.SlotUVs.BaseColor.UVSet|mat.SlotUVs.MetallicRoughness.UVSet|mat.SlotUVs.Normal.UVSet|mat.SlotUVs.Occlusion.UVSet|mat.SlotUVs.Emissive.UVSet) == 0 {
					continue
				}
				if set := vertexUVSet(mat); set != gp.uvSet {
					if err := r.moveInstancedPartToUVSet(gi.src, gp, set, ref); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// drawUniform returns the per-draw uniform of part p of drawable d at its node's current world transform (or identity for a WorldSpace skin whose vertices are deformed directly in world space).
func drawUniform(d *Drawable, p *Part, layer uint32, fade float32) render3d.PBRDrawUniform {
	return drawUniformWithWorld(d, p, drawableWorldMatrix(d), layer, fade)
}

func drawUniformWithWorld(d *Drawable, p *Part, world math3d.Mat4, layer uint32, fade float32) render3d.PBRDrawUniform {
	objCol, hasObjCol := objectColor(d.Node)
	return drawUniformWithWorldCached(d, p, world, layer, fade, nil, objectIDHash(d.Object), hasObjCol, objCol)
}

func clamp01f(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func drawUniformWithWorldCached(d *Drawable, p *Part, world math3d.Mat4, layer uint32, fade float32, pd *partDraw, objHash uint32, hasObjColor bool, objColor math3d.Vec3) render3d.PBRDrawUniform {
	m := &p.Material
	var nm4 math3d.Mat4
	if pd != nil && pd.lastWorldValid && world == pd.lastWorld {
		nm4 = pd.lastNormalMat
	} else {
		nm4 = math3d.Mat4Identity()
		if nm, ok := math3d.NormalMatrix(world); ok {
			nm4 = math3d.Mat4{
				nm[0], nm[1], nm[2], 0,
				nm[3], nm[4], nm[5], 0,
				nm[6], nm[7], nm[8], 0,
				0, 0, 0, 1,
			}
		}
		if pd != nil {
			pd.lastWorld = world
			pd.lastNormalMat = nm4
			pd.lastWorldValid = true
		}
	}
	u := render3d.PBRDrawUniform{
		Model:              world,
		NormalMatrix:       nm4,
		BaseColor:          math3d.Vec4{X: m.BaseColor.X, Y: m.BaseColor.Y, Z: m.BaseColor.Z, W: min(max(m.BaseColor.W, 0), 1)},
		PBRParams:          math3d.Vec4{X: clamp01f(m.Metallic), Y: clamp01f(m.Roughness)},
		Emissive:           math3d.Vec4{X: m.Emissive.X, Y: m.Emissive.Y, Z: m.Emissive.Z},
		Clearcoat:          clamp01f(m.Clearcoat),
		ClearcoatRoughness: clamp01f(m.ClearcoatRoughness),
		Transmission:       clamp01f(m.Transmission),
		IOR:                m.IOR,
	}
	if hasObjColor {
		u.BaseColor.X *= objColor.X
		u.BaseColor.Y *= objColor.Y
		u.BaseColor.Z *= objColor.Z
	}
	if m.AlphaMode == render3d.AlphaMask {
		// A cutoff of 0 keeps every fragment, as glTF's comparison alpha < cutoff does.
		u.PBRParams.Z = sanitizeAlphaCutoff(m.AlphaCutoff)
	}
	if m.DoubleSided {
		u.PBRParams.W = 1
	}
	if m.AlphaMode == render3d.AlphaBlend {
		u.Emissive.W = 1
	}
	u.AlphaHash = m.AlphaHash && m.AlphaMode != render3d.AlphaBlend
	u.Layer = layer
	u.Fade = fade
	u.UVTransform, u.UVRotation = materialUVTransform(m)
	u.ObjectID = objHash
	u.Triplanar = m.Triplanar
	u.NoReceiveShadow = d.NoReceiveShadow || p.NoReceiveShadow || m.NoReceiveShadow
	u.NoFog = m.NoFog
	u.NoToneMap = m.NoToneMap
	u.FlatShading = m.FlatShading
	u.Dithering = m.Dithering
	return u
}

// sanitizeUVTransform replaces non-finite scale components with 1 and non-finite offset components with 0 so Go-constructed materials cannot upload NaN or Inf into the per-draw UV transform uniform.
func sanitizeUVTransform(t render3d.UVTransform) render3d.UVTransform {
	for i := range t.Scale {
		if !isFinite32(t.Scale[i]) {
			t.Scale[i] = 1
		}
	}
	for i := range t.Offset {
		if !isFinite32(t.Offset[i]) {
			t.Offset[i] = 0
		}
	}
	return t
}

// ObjectColor returns the linear RGB color Renderer multiplies d's parts' base colors by: the modulate of its object and every ancestor object, times the object's selfModulate and tint, read from the live documents. It reports false when the color is white, so the base colors are drawn as they are.
func (d *Drawable) ObjectColor() (math3d.Vec3, bool) {
	if d == nil {
		return math3d.Vec3{}, false
	}
	return objectColor(d.Node)
}

// objectColor returns the linear RGB color that the object owning node n multiplies its parts' base colors by, read from the live documents so an edit or animation shows on the next PrepareScene: the modulate of the owner and every ancestor object, times the owner's selfModulate and tint, composed in sRGB as sceneformat composes a sprite's color and then converted to linear light as MaterialFromFile converts a material file's base color. The owner is the nearest node at or above n whose UserData is a *sceneformat.ObjectDoc, so the nodes made for a model's nodes and a grid map's tiles take their object's color. The alpha channels are ignored. It reports false when the color is white, leaving the base color untouched.
func objectColor(n *scene3d.Node) (math3d.Vec3, bool) {
	for n != nil {
		if _, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			break
		}
		n = n.Parent()
	}
	if n == nil {
		return math3d.Vec3{}, false
	}
	owner := n.UserData.(*sceneformat.ObjectDoc)
	c := colorRGB(owner.EffectiveSelfModulate())
	if t := owner.EffectiveTint(); t != 0 {
		c = c.Mul(colorRGB(t))
	}
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			c = c.Mul(colorRGB(o.EffectiveModulate()))
		}
	}
	if c == (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		return math3d.Vec3{}, false
	}
	return math3d.Vec3{X: render3d.SRGBToLinearChannel(c.X), Y: render3d.SRGBToLinearChannel(c.Y), Z: render3d.SRGBToLinearChannel(c.Z)}, true
}

// colorRGB returns c's red, green and blue channels from 0 to 1.
func colorRGB(c core.Color) math3d.Vec3 {
	return math3d.Vec3{X: float32(c>>24&0xff) / 255, Y: float32(c>>16&0xff) / 255, Z: float32(c>>8&0xff) / 255}
}

// objectIDHash returns the 24-bit RGB value ShadingObjectID writes for the scene object id: the low 24 bits of its FNV-1a 32 hash, never 0 so no object matches the black background.
func objectIDHash(id string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(id); i++ {
		h ^= uint32(id[i])
		h *= 16777619
	}
	h &= 0xffffff
	if h == 0 {
		h = 1
	}
	return h
}

// ObjectIDColor returns the opaque color ShadingObjectID writes for the parts, terrain and foliage of the scene object id. It depends only on id, so it is the same in every frame, run and draw order; distinct IDs can collide, as any 24-bit hash can.
func ObjectIDColor(id string) core.Color {
	return core.RGBA(objectIDHash(id), 1)
}

// drawOcclusionStrengthOffset is the byte offset of visibility.w in the PBRDrawUniform block, which render3d leaves zero and the scenemodel shaders read as the f32 bits of the occlusion strength.
const drawOcclusionStrengthOffset = 188

// drawExtOffset is the byte offset of draw_ext, the vec4 Renderer appends to render3d's PBRDrawUniform block in every part's draw buffer: x holds the part's clamped Material.DepthLayer, which the vertex stages pass to render3d's apply_depth_layer, and y, z and w are 0. A transmissive part's trans_params and volume_attenuation follow it (sceneTransDrawUniformSize), so every pipeline that binds a part's draw buffer finds the layer at the same offset.
const drawExtOffset = render3d.PBRDrawUniformSize

// sceneDrawUniformSize is the size of a part's draw buffer and of the scenemodel shaders' PBRDrawUniform: render3d's PBRDrawUniform block followed by draw_ext.
const sceneDrawUniformSize = drawExtOffset + 16

// encodeDrawUniform encodes u into dst[:sceneDrawUniformSize] as PBRDrawUniform.Encode does, with m's occlusion strength in visibility.w (0 when m has no OcclusionTexture, so the shader's occlusion factor is exactly 1) and draw_ext holding m's depth layer.
func encodeDrawUniform(u *render3d.PBRDrawUniform, m *Material, dst []byte) []byte {
	out := dst[:sceneDrawUniformSize]
	u.Encode(out)
	var strength float32
	if m.OcclusionTexture != nil && !math.IsNaN(float64(m.OcclusionStrength)) {
		strength = min(max(m.OcclusionStrength, 0), 1)
	}
	binary.LittleEndian.PutUint32(out[drawOcclusionStrengthOffset:], math.Float32bits(strength))
	putDrawExt(out, render3d.ClampDepthLayer(m.DepthLayer))
	return out
}

// putDrawExt writes draw_ext into the encoded draw uniform dst: the depth layer in x and zeros in y, z and w.
func putDrawExt(dst []byte, depthLayer float32) {
	binary.LittleEndian.PutUint32(dst[drawExtOffset:], math.Float32bits(depthLayer))
	binary.LittleEndian.PutUint32(dst[drawExtOffset+4:], 0)
	binary.LittleEndian.PutUint32(dst[drawExtOffset+8:], 0)
	binary.LittleEndian.PutUint32(dst[drawExtOffset+12:], 0)
}

func (r *Renderer) internObjectName(name string) uint64 {
	if r.objByName == nil {
		r.objByName = make(map[string]uint64)
	}
	if idx, ok := r.objByName[name]; ok {
		return idx
	}
	idx := uint64(len(r.objNames) + 1)
	r.objNames = append(r.objNames, name)
	r.objByName[name] = idx
	return idx
}

func (r *Renderer) updateVisibility() {
	r.visibleObjScratch = r.visibleObjScratch[:0]
	for _, rd := range r.plan.Opaque {
		if pr := r.partRecordFor(rd.ID); pr != nil && pr.objIdx != 0 {
			r.visibleObjScratch = append(r.visibleObjScratch, pr.objIdx)
		}
	}
	for _, rd := range r.plan.Transparent {
		if rd.PipelineID == fogVolumePipelineID {
			continue
		}
		if pr := r.partRecordFor(rd.ID); pr != nil && pr.objIdx != 0 {
			r.visibleObjScratch = append(r.visibleObjScratch, pr.objIdx)
		}
	}
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for ii := range he.instanced {
			if gi := &he.instanced[ii]; gi.visible && gi.objIdx != 0 {
				r.visibleObjScratch = append(r.visibleObjScratch, gi.objIdx)
			}
		}
	}
	if r.frameEyeIndex > 1 {
		r.visTracker.MergeIDs(r.visibleObjScratch)
	} else {
		r.visTracker.UpdateIDs(r.visibleObjScratch)
	}
	r.enteredNames = r.enteredNames[:0]
	for _, id := range r.visTracker.Entered() {
		if id > 0 && int(id) <= len(r.objNames) {
			r.enteredNames = append(r.enteredNames, r.objNames[id-1])
		}
	}
	r.exitedNames = r.exitedNames[:0]
	for _, id := range r.visTracker.Exited() {
		if id > 0 && int(id) <= len(r.objNames) {
			r.exitedNames = append(r.exitedNames, r.objNames[id-1])
		}
	}
}

// SetLayerMask sets the bitmask of render layers the renderer's internal queue
// accepts in the main color pass (0 defaults to [scene3d.LayerAll]) (#1370).
func (r *Renderer) SetLayerMask(mask uint32) {
	if r == nil {
		return
	}
	r.queue.LayerMask = mask
}

// LayerMask returns the render layer bitmask configured via [Renderer.SetLayerMask].
func (r *Renderer) LayerMask() uint32 {
	if r == nil {
		return 0
	}
	return r.queue.LayerMask
}

// effectiveViewLayerMask intersects the renderer's LayerMask and the camera's
// LayerMask (each treating 0 as scene3d.LayerAll). The returned mask is
// unambiguous: 0 means disjoint masks that match nothing, while non-zero masks
// match the set bits directly.
func effectiveViewLayerMask(rendererMask, camMask uint32) uint32 {
	if rendererMask == 0 {
		rendererMask = scene3d.LayerAll
	}
	if camMask == 0 {
		camMask = scene3d.LayerAll
	}
	return rendererMask & camMask
}

// nodeEffectiveSkipFrustumCull reports whether n or any ancestor has SkipFrustumCull set.
func nodeEffectiveSkipFrustumCull(n *scene3d.Node) bool {
	for cur := n; cur != nil; cur = cur.Parent() {
		if cur.SkipFrustumCull {
			return true
		}
	}
	return false
}

func canInstanceTogetherDraw(a, b render3d.ResolvedDraw) bool {
	return a.RenderOrder == b.RenderOrder &&
		a.PipelineID == b.PipelineID &&
		a.MaterialID == b.MaterialID &&
		a.MeshID == b.MeshID &&
		a.Blend == b.Blend &&
		a.Layer == b.Layer &&
		a.EffectiveLightLayer() == b.EffectiveLightLayer() &&
		a.Fade == b.Fade &&
		a.InvertDither == b.InvertDither
}

// invokeBeforeRender calls Node.OnBeforeRender(cam) top-down at most once per
// unique surviving node (including ancestors such as glTF object roots) in
// r.plan. When any callback ran, it prunes draws hidden or disabled by the
// callbacks, refreshes surviving ResolvedDraw transforms, rebuilds
// r.plan.Batches, and refreshes r.items[:r.baseItemCount] for shadow passes.
// resolveDrawableNodeFrame walks n's ancestor chain once per drawable per frame
// to resolve visibility/enabled state, nearest non-zero RenderOrder,
// SkipFrustumCull, and whether any ancestor carries an OnBeforeRender callback.
func resolveDrawableNodeFrame(n *scene3d.Node) (visible bool, renderOrder int, skipFrustum, hasBeforeRender bool) {
	if n == nil {
		return false, 0, false, false
	}
	for cur := n; cur != nil; cur = cur.Parent() {
		if !cur.Visible || !cur.Enabled {
			return false, 0, false, false
		}
		if renderOrder == 0 && cur.RenderOrder != 0 {
			renderOrder = cur.RenderOrder
		}
		if cur.SkipFrustumCull {
			skipFrustum = true
		}
		if cur.OnBeforeRender != nil {
			hasBeforeRender = true
		}
	}
	return true, renderOrder, skipFrustum, hasBeforeRender
}

func (r *Renderer) invokeBeforeRender(cam *scene3d.Camera) {
	if !r.frameHasBeforeRender {
		return
	}
	ran := false
	defer func() {
		if ran {
			clear(r.beforeRenderSeen)
		}
		clear(r.beforeRenderChain)
		r.beforeRenderChain = r.beforeRenderChain[:0]
	}()
	visit := func(draws []render3d.ResolvedDraw) {
		for i := range draws {
			rd := &draws[i]
			if rd.PipelineID == fogVolumePipelineID {
				continue
			}
			pr := r.partRecordFor(rd.ID)
			if pr == nil || pr.drawable == nil || pr.drawable.Node == nil {
				continue
			}
			r.beforeRenderChain = r.beforeRenderChain[:0]
			for cur := pr.drawable.Node; cur != nil; cur = cur.Parent() {
				if cur.OnBeforeRender != nil {
					r.beforeRenderChain = append(r.beforeRenderChain, cur)
				}
			}
			for j := len(r.beforeRenderChain) - 1; j >= 0; j-- {
				cur := r.beforeRenderChain[j]
				if !cur.EffectiveVisible() || !cur.EffectiveEnabled() || cur.OnBeforeRender == nil {
					continue
				}
				if !ran {
					if r.beforeRenderSeen == nil {
						r.beforeRenderSeen = make(map[*scene3d.Node]struct{})
					} else {
						clear(r.beforeRenderSeen)
					}
				}
				if _, seen := r.beforeRenderSeen[cur]; seen {
					continue
				}
				r.beforeRenderSeen[cur] = struct{}{}
				ran = true
				cur.OnBeforeRender(cam)
			}
		}
	}
	visit(r.plan.Opaque)
	visit(r.plan.Transparent)
	if !ran {
		return
	}
	refreshDraws := func(draws []render3d.ResolvedDraw) ([]render3d.ResolvedDraw, int) {
		w := 0
		pruned := 0
		for i := range draws {
			rd := draws[i]
			if rd.PipelineID == fogVolumePipelineID {
				draws[w] = rd
				w++
				continue
			}
			pr := r.partRecordFor(rd.ID)
			if pr != nil && pr.drawable != nil && pr.drawable.Node != nil {
				if !pr.drawable.Node.EffectiveVisible() || !pr.drawable.Node.EffectiveEnabled() {
					pruned++
					continue
				}
				rd.Transform = drawableWorldMatrix(pr.drawable)
			}
			draws[w] = rd
			w++
		}
		return draws[:w], pruned
	}
	var prunedOpaque, prunedTrans int
	r.plan.Opaque, prunedOpaque = refreshDraws(r.plan.Opaque)
	r.plan.Transparent, prunedTrans = refreshDraws(r.plan.Transparent)

	r.rebuildOpaqueBatches()

	if prunedTotal := prunedOpaque + prunedTrans; prunedTotal > 0 {
		r.plan.Stats.VisibleItems = max(0, r.plan.Stats.VisibleItems-prunedTotal)
		r.plan.Stats.CulledItems += prunedTotal
		r.plan.Stats.OpaqueDraws = len(r.plan.Opaque)
		r.plan.Stats.TransparentDraws = len(r.plan.Transparent)
		r.plan.Stats.InstancedBatches = len(r.plan.Batches)
		r.plan.Stats.TotalDrawCalls = r.plan.Stats.InstancedBatches + r.plan.Stats.TransparentDraws
	}

	for i := range r.items[:r.baseItemCount] {
		it := &r.items[i]
		pr := r.partRecordFor(it.ID)
		if pr == nil || pr.drawable == nil || pr.drawable.Node == nil {
			continue
		}
		if !pr.drawable.Node.EffectiveVisible() || !pr.drawable.Node.EffectiveEnabled() {
			it.Shadow = render3d.ShadowOff
			continue
		}
		world := drawableWorldMatrix(pr.drawable)
		it.Transform = world
		it.WorldBounds = r.partBounds(pr).Transform(world)
	}
}

// rebuildOpaqueBatches regroups r.plan.Opaque into r.plan.Batches, runs of consecutive draws that can be instanced together (canInstanceTogetherDraw), after invokeBeforeRender or refreshDrawMaterials changed the draws the queue batched.
func (r *Renderer) rebuildOpaqueBatches() {
	nOpaque := len(r.plan.Opaque)
	if cap(r.beforeRenderTransforms) < nOpaque {
		r.beforeRenderTransforms = make([]math3d.Mat4, nOpaque)
	} else {
		r.beforeRenderTransforms = r.beforeRenderTransforms[:nOpaque]
	}
	for i := range r.plan.Opaque {
		r.beforeRenderTransforms[i] = r.plan.Opaque[i].Transform
	}
	r.beforeRenderBatches = r.beforeRenderBatches[:0]
	for i := 0; i < nOpaque; {
		first := r.plan.Opaque[i]
		end := i + 1
		if !r.queue.DisableInstancing {
			for end < nOpaque && canInstanceTogetherDraw(first, r.plan.Opaque[end]) {
				end++
			}
		}
		r.beforeRenderBatches = append(r.beforeRenderBatches, render3d.InstanceBatch{
			RenderOrder: first.RenderOrder,
			PipelineID:  first.PipelineID,
			MaterialID:  first.MaterialID,
			MeshID:      first.MeshID,
			Blend:       first.Blend,
			Transforms:  r.beforeRenderTransforms[i:end:end],
			Triangles:   first.Triangles,
			Vertices:    first.Vertices,
		})
		i = end
	}
	r.plan.Batches = r.beforeRenderBatches
}

// Visible reports whether any part of the scene object named objectID survived
// frustum, layer, visibility-range, and occlusion culling on the most recent
// [Renderer.Prepare] or [Renderer.PrepareScene] call (#1370).
func (r *Renderer) Visible(objectID string) bool {
	if r == nil {
		return false
	}
	idx, ok := r.objByName[objectID]
	if !ok {
		return false
	}
	return r.visTracker.Visible(idx)
}

// EnteredObjects returns the scene object IDs that became visible on the most
// recent Prepare call, in deterministic document order. The returned slice is
// owned by the renderer and reused across frames (#1370).
func (r *Renderer) EnteredObjects() []string {
	if r == nil {
		return nil
	}
	return r.enteredNames
}

// ExitedObjects returns the scene object IDs that were visible on the previous
// Prepare call and are no longer visible on the most recent call, in
// deterministic document order. The returned slice is owned by the renderer and
// reused across frames (#1370).
func (r *Renderer) ExitedObjects() []string {
	if r == nil {
		return nil
	}
	return r.exitedNames
}

// DispatchVisibility invokes onEnter for each object in [Renderer.EnteredObjects]
// and onExit for each object in [Renderer.ExitedObjects]. It snapshots the
// transition lists and guards against re-entrant calls so callbacks may safely
// mutate scene nodes or trigger visibility resets (#1370).
func (r *Renderer) DispatchVisibility(onEnter, onExit func(objectID string)) {
	if r == nil || r.dispatchingVis || (onEnter == nil && onExit == nil) {
		return
	}
	r.dispatchingVis = true
	defer func() { r.dispatchingVis = false }()
	r.dispatchEntered = append(r.dispatchEntered[:0], r.enteredNames...)
	r.dispatchExited = append(r.dispatchExited[:0], r.exitedNames...)
	if onEnter != nil {
		for _, id := range r.dispatchEntered {
			onEnter(id)
		}
	}
	if onExit != nil {
		for _, id := range r.dispatchExited {
			onExit(id)
		}
	}
}

// ResetVisibility clears the on-screen visibility history (Visible, EnteredObjects, ExitedObjects) and the visibilityRange distance hysteresis without releasing backing storage (#1370). It leaves the LOD hysteresis history alone; call [Renderer.ResetLODHistory] for that.
func (r *Renderer) ResetVisibility() {
	if r == nil {
		return
	}
	r.visTracker.Reset()
	r.queue.ResetVisibilityHistory()
	r.enteredNames = r.enteredNames[:0]
	r.exitedNames = r.exitedNames[:0]
}

// ResetLODHistory clears the level each object drew at in the previous frame, which LOD hysteresis (RendererOptions.LODHysteresis or Built.LODHysteresis) uses to keep an object at its level inside the deadband. The next Prepare picks every level from the current camera alone, as a new Renderer would, so call it on a camera cut, a seek, or before rendering a frame out of order. It leaves the visibility history alone; call [Renderer.ResetVisibility] for that.
func (r *Renderer) ResetLODHistory() {
	if r == nil {
		return
	}
	r.queue.ResetLODHistory()
}

// AdvanceAutoExposure adds dt seconds to the time the next RecordScene adapts environment.autoExposure over, at its speed and within its minEV and maxEV; a frame loop calls it once per frame with the frame's elapsed time. A RecordScene with no time accumulated (no call, or only non-positive or non-finite dt) converges the exposure to that frame instead, so a renderer that never calls it shows each frame fully adapted. It applies only when RecordScene tone-maps through the renderer's internal HDR target (environment.autoExposure enabled, RendererOptions.LinearOutput false, lit shading); a LinearOutput renderer leaves auto exposure to the caller's PostTarget (PostTarget.ApplyAutoExposure).
func (r *Renderer) AdvanceAutoExposure(dt float32) {
	if r == nil || !(dt > 0) || math.IsInf(float64(dt), 1) {
		return
	}
	r.autoExpDT += dt
}

// VisibilityTracker returns the underlying [render3d.VisibilityTracker] used to
// diff per-object on-screen visibility across frames (#1370).
func (r *Renderer) VisibilityTracker() *render3d.VisibilityTracker {
	if r == nil {
		return nil
	}
	return &r.visTracker
}

// SetViewport sets the render target size in pixels used to map fragment coordinates to clustered light tiles. Call it before PrepareScene when rendering into a target whose dimensions differ from dev.SurfaceSize(); non-positive or non-finite values reset to using dev.SurfaceSize().
func (r *Renderer) SetViewport(width, height float32) {
	if r == nil {
		return
	}
	if width > 0 && height > 0 && !math.IsNaN(float64(width)) && !math.IsNaN(float64(height)) && !math.IsInf(float64(width), 0) && !math.IsInf(float64(height), 0) {
		r.viewportW, r.viewportH = width, height
		return
	}
	r.viewportW, r.viewportH = 0, 0
}

// Resize updates the renderer's viewport size in physical pixels and recreates its internal HDR, bloom and tone-map targets when environment.glow or environment.autoExposure is active. Both dimensions must be positive.
func (r *Renderer) Resize(width, height int) error {
	if r == nil || r.closed || r.cam == nil {
		return errors.New("scenemodel: Resize on a closed renderer")
	}
	w, h, err := postTargetSize(width, height)
	if err != nil {
		return err
	}
	r.viewportW, r.viewportH = float32(w), float32(h)
	if r.bloomPost != nil {
		return r.bloomPost.Resize(width, height)
	}
	return nil
}

// ClusteredLights returns the underlying render3d.ClusteredLightSystem owned by r, for inspecting whether the clustered or fallback path is active and reading per-frame cluster stats.
func (r *Renderer) ClusteredLights() *render3d.ClusteredLightSystem {
	if r == nil {
		return nil
	}
	return r.clustered
}

// SetGPUTimer attaches an optional render3d.GPUTimer so Prepare/PrepareScene
// populate RenderStats.GPUMs and RenderStats.Passes from completed frames,
// RecordShadows labels shadow passes as "shadows", and RecordScene labels the
// "shadows", "sky", "opaque", and "transparent" passes automatically. Passing
// nil detaches the timer without closing it.
func (r *Renderer) SetGPUTimer(t *render3d.GPUTimer) {
	if r == nil {
		return
	}
	r.gpuTimer = t
}

// GPUTimer returns the render3d.GPUTimer attached via SetGPUTimer, or nil.
func (r *Renderer) GPUTimer() *render3d.GPUTimer {
	if r == nil {
		return nil
	}
	return r.gpuTimer
}

// SetFrameCapture attaches an optional render3d.FrameCapture so RecordScene,
// RecordShadows, DrawSky, DrawOpaque, DrawTransparent, and Draw record every
// pass and draw call (and respect MaxDraws "draw up to here" scrubbing) when
// fc is armed. Passing nil detaches frame capture.
func (r *Renderer) SetFrameCapture(fc *render3d.FrameCapture) {
	if r == nil {
		return
	}
	r.frameCapture = fc
}

// FrameCapture returns the render3d.FrameCapture attached via SetFrameCapture, or nil.
func (r *Renderer) FrameCapture() *render3d.FrameCapture {
	if r == nil {
		return nil
	}
	return r.frameCapture
}

func (r *Renderer) effectiveViewport() (float32, float32) {
	if r.viewportW > 0 && r.viewportH > 0 {
		return r.viewportW, r.viewportH
	}
	if r.dev != nil {
		if w, h := r.dev.SurfaceSize(); w > 0 && h > 0 {
			return float32(w), float32(h)
		}
	}
	return 1280, 720
}

// Prepare writes cam and lights to their buffers and each visible part's world transform to its draw buffer, and plans the frame with the renderer's render3d.Queue: frustum culling and draw order. Call it once a frame before the render pass that Draw records into. It returns the plan's statistics, and an error when lights fails render3d's validation or the renderer is closed. It also returns, along with the complete plan's statistics, the error of an upload of SetParticles3D emitters that a draw call since the previous Prepare could not report.
func (r *Renderer) Prepare(cam *scene3d.Camera, lights render3d.LightRig) (render3d.RenderStats, error) {
	return r.prepare(cam, lights, nil, false, true)
}

// PrepareScene prepares the frame using the built scene's own 3D lights (Built.SceneLights, lighting unshadowed point and spot lights through render3d.ClusteredLightSystem), shadow-casting lights (Built.ShadowLights) and environment (sky, IBL, fog, tone mapping, exposure). Call RecordShadows before the main render pass when any light casts shadows, then DrawSky and Draw inside the pass.
func (r *Renderer) PrepareScene(cam *scene3d.Camera) (render3d.RenderStats, error) {
	return r.prepareScene(cam, true)
}

// ShadowInfo returns the shadow maps used by the most recent prepared frame. It returns a zero value for a nil renderer. Before the first successful Prepare call every Active, TileCount, Dropped, Extent and TexelSize field is zero, while Resolution already reports each map's configured size. DirectionalShadowRegion computes the directional map's region without a device or a prepared frame.
func (r *Renderer) ShadowInfo() ShadowInfo {
	if r == nil {
		return ShadowInfo{}
	}
	dirTiles := 0
	if r.dirShadowActive {
		dirTiles = 1
	}
	ptTiles := 0
	if r.ptShadowActive {
		ptTiles = r.ptShadowTileCount
	}
	info := ShadowInfo{
		Directional: ShadowMapInfo{Active: r.dirShadowActive, TileCount: dirTiles, Dropped: r.dirShadowDropped, Extent: r.dirShadowExtent},
		Spot:        ShadowMapInfo{Active: r.spotShadowActive, TileCount: r.spotShadowTileCount, Dropped: r.spotShadowDropped},
		Point:       ShadowMapInfo{Active: r.ptShadowActive, TileCount: ptTiles, Dropped: r.ptShadowDropped},
	}
	if r.dirShadow != nil {
		info.Directional.Resolution = r.dirShadow.Resolution()
		info.Directional.AtlasWidth, info.Directional.AtlasHeight = info.Directional.Resolution, info.Directional.Resolution
		if info.Directional.Resolution > 0 {
			info.Directional.TexelSize = r.dirShadowExtent / float32(info.Directional.Resolution)
		}
	}
	if r.vsmShadow != nil {
		info.Directional.Resolution = r.vsmShadow.Resolution()
		info.Directional.AtlasWidth, info.Directional.AtlasHeight = info.Directional.Resolution, info.Directional.Resolution
		if info.Directional.Resolution > 0 {
			info.Directional.TexelSize = r.dirShadowExtent / float32(info.Directional.Resolution)
		}
	}
	if r.csm != nil {
		info.Directional.Resolution = uint32(r.csm.Config().Resolution)
		info.Directional.AtlasWidth, info.Directional.AtlasHeight = r.csm.AtlasWidth(), r.csm.AtlasHeight()
		if r.dirShadowActive {
			info.Directional.TileCount = r.csmFrame.CascadeCount
			info.Directional.TexelSize = r.csmFrame.Cascades[0].TexelSize
			for i := range r.csmFrame.CascadeCount {
				c := &r.csmFrame.Cascades[i]
				info.Directional.Cascades[i] = ShadowCascadeInfo{Near: c.Near, Far: c.Far, TexelSize: c.TexelSize}
			}
		}
	}
	if r.spotShadow != nil {
		info.Spot.Resolution = r.spotShadow.Config().Resolution
		info.Spot.AtlasWidth, info.Spot.AtlasHeight = r.spotShadow.AtlasWidth(), r.spotShadow.AtlasHeight()
	}
	if r.pointShadow != nil {
		info.Point.Resolution = r.pointShadow.Config().FaceResolution
		info.Point.AtlasWidth, info.Point.AtlasHeight = r.pointShadow.AtlasWidth(), r.pointShadow.AtlasHeight()
	}
	return info
}

func (r *Renderer) prepareScene(cam *scene3d.Camera, writeGPU bool) (render3d.RenderStats, error) {
	if r == nil || r.built == nil {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareScene on a nil renderer")
	}
	skipStaticForDynamic := !r.opts.DisableProbes && r.hasLightmaps() && r.built.HasBakedLightProbeGrid()
	var cameraPos math3d.Vec3
	if cam != nil {
		cameraPos = cam.Pos
	}
	rig, local, err := r.built.appendSceneLightsFilteredNear(r.clusterLights[:0], &r.lightScratch, skipStaticForDynamic, r.projectorTextures, cameraPos)
	r.clusterLights = local
	if err != nil {
		return render3d.RenderStats{}, fmt.Errorf("scenemodel: lights: %w", err)
	}
	return r.prepare(cam, rig, local, true, writeGPU)
}

func (r *Renderer) prepare(cam *scene3d.Camera, lights render3d.LightRig, localLights []render3d.ClusterLight, useSceneShadows, writeGPU bool) (render3d.RenderStats, error) {
	if r == nil || cam == nil {
		return render3d.RenderStats{}, errors.New("scenemodel: Prepare needs a renderer and a camera")
	}
	eyes := [1]*scene3d.Camera{cam}
	if err := r.prepareFrame(lights, localLights, useSceneShadows, writeGPU, false, eyes[:]); err != nil {
		return render3d.RenderStats{}, err
	}
	return r.prepareView(cam, lights, localLights, writeGPU)
}

func (r *Renderer) prepareFrame(lights render3d.LightRig, localLights []render3d.ClusterLight, useSceneShadows, writeGPU, prepShadowCasters bool, eyes []*scene3d.Camera) error {
	if r == nil {
		return errors.New("scenemodel: PrepareFrame on a nil renderer")
	}
	if r.cam == nil || r.clustered == nil || r.closed {
		return errors.New("scenemodel: Prepare on a closed renderer")
	}
	r.framePrepared = false
	_ = r.flushRetiredLightmapBindGroups()
	r.releaseUnbatchableInstances()
	r.clip.preparedPlanes = r.clip.planes
	if err := lights.Validate(); err != nil {
		return fmt.Errorf("scenemodel: lights: %w", err)
	}
	if err := r.syncDataLayers(); err != nil {
		return err
	}
	r.resetTransmissionBackground()
	if writeGPU {
		if err := r.syncVertexUVSetsFast(); err != nil {
			return err
		}
	}
	for _, hSlot := range r.activeHandles {
		r.handles[hSlot].syncLODNodes()
	}
	r.syncMorphMeshes(writeGPU)
	r.worldCacheSeq++
	r.worldCacheActive = true
	defer func() { r.worldCacheActive = false }()

	refPos := stereoReferencePos(eyes)
	csmCam := r.stereoUnionCamera(eyes)

	sceneShadows := useSceneShadows && r.shading == ShadingLit
	var (
		dirL           render3d.DirectionalLight
		hasDir         bool
		ptLs           [render3d.MaxShadowedPointLights]shadowedPoint
		ptCount        int
		spotLs         [render3d.MaxShadowedSpotLights]shadowedSpot
		spotCount      int
		shadowSettings shadowLightSettings
	)
	if sceneShadows {
		dirL, hasDir, ptLs, ptCount, spotLs, spotCount, shadowSettings = r.built.shadowLights(refPos)
	}
	c := &r.skinCull
	c.reset(eyes)
	if hasDir && (r.csm != nil || r.dirShadow != nil || r.vsmShadow != nil) {
		c.dir, c.hasDir = dirL.Direction, true
		if r.csm != nil && csmCam != nil {
			// The cascades follow the camera alone; the caster box only moves their near planes, so they are fitted here without it.
			frame := fitSceneCascades(csmCam, dirL.Direction, r.csm.Config(), shadowSettings.dir, dirL.Angle, math3d.AABBEmpty())
			c.dirReach = csmShadowReach(&frame, shadowPCFSpacing(shadowSettings.dir))
		}
		if r.dirShadow != nil {
			r.skinDirMap = dirShadowMapReach{dir: dirL.Direction, eye: refPos, settings: shadowSettings.dir, res: r.dirShadow.Resolution()}
			c.dirMap = &r.skinDirMap
		} else if r.vsmShadow != nil {
			r.skinDirMap = dirShadowMapReach{dir: dirL.Direction, eye: refPos, settings: shadowSettings.dir, res: r.vsmShadow.Resolution()}
			c.dirMap = &r.skinDirMap
		}
	}
	if ptCount > 0 && r.pointShadow != nil {
		near := r.pointShadow.Config().Near
		for _, pt := range ptLs[:ptCount] {
			c.addLocal(pt.light.Position, pt.light.Range, near, 0)
		}
	}
	if r.spotShadow != nil {
		near := r.spotShadow.Config().Near
		for _, sp := range spotLs[:spotCount] {
			if sp.isArea {
				c.addLocal(sp.area.Position, sp.area.Range, near, math3d.Vec2{X: sp.area.Width, Y: sp.area.Height}.Len()/2)
			} else {
				c.addLocal(sp.light.Position, sp.light.Range, near, 0)
			}
		}
	}
	if r.activeOverrideMaterial() != nil {
		r.lastPreparedOverride = true
		savedDisableSkin := r.opts.DisableGPUSkinning
		r.opts.DisableGPUSkinning = true
		r.poseSkinnedParts(c, writeGPU)
		r.opts.DisableGPUSkinning = savedDisableSkin
	} else {
		if r.lastPreparedOverride {
			r.invalidateCPUSkinStatesForGPU()
			r.lastPreparedOverride = false
		}
		r.poseSkinnedParts(c, writeGPU)
	}

	var writeDev *gpu.Device
	if writeGPU {
		writeDev = r.dev
		if r.lmLightBuf != nil {
			lmRig := lights
			if useSceneShadows {
				lmRig = r.built.lightRigNear(refPos, true, r.projectorTextures)
			}
			lmRig.Ambient = render3d.AmbientLight{}
			if err := r.lmLightBuf.Update(r.dev, lmRig); err != nil {
				return fmt.Errorf("scenemodel: lightmap lights: %w", err)
			}
			r.updateLightmapLightSlots(refPos, useSceneShadows)
		}
		r.writeFrameUniform()
		r.writeDecalLights(lights, localLights)
	}

	r.dirShadowActive, r.ptShadowActive, r.spotShadowActive = false, false, false
	r.spotShadowTileCount = 0
	r.ptShadowTileCount = 0
	r.dirShadowDropped, r.ptShadowDropped, r.spotShadowDropped = 0, 0, 0
	r.dirShadowExtent = 0
	r.csmStrength = 0
	r.dirShadowMask = 0
	r.dirLightLayerMask, r.ptLightLayerMask = 0, 0
	r.spotShadowMasks = [render3d.MaxShadowedSpotLights]uint32{}
	r.ptShadowMasks = [render3d.MaxShadowedPointLights]uint32{}
	if sceneShadows {
		r.dirShadowDropped = shadowSettings.dirDropped
		r.ptShadowDropped = shadowSettings.pointDropped
		r.spotShadowDropped = shadowSettings.spotDropped
		var transVP math3d.Mat4
		var transStrength float32
		if hasDir && r.csm != nil && csmCam != nil {
			if bounds, ok := r.worldBounds(); ok {
				frame := fitSceneCascades(csmCam, dirL.Direction, r.csm.Config(), shadowSettings.dir, dirL.Angle, bounds)
				uploaded := true
				if writeGPU {
					uploaded = r.csm.Update(r.dev, frame) == nil
				}
				if uploaded {
					r.csmFrame = frame
					r.csmStrength = 1
					if shadowSettings.dir.Opacity > 0 {
						r.csmStrength = shadowSettings.dir.Opacity
					}
					r.dirShadowExtent = frame.Cascades[0].TexelSize * float32(frame.Config.Resolution)
					r.dirShadowActive = true
					r.dirShadowMask = dirL.ShadowMask
					r.dirLightLayerMask = dirL.LightMask
					transVP = frame.Cascades[0].LightViewProj
					transStrength = r.csmStrength
				}
			}
		}
		if hasDir && r.vsmShadow != nil {
			if bounds, padding, ok := r.dirShadowRegion(refPos, shadowSettings.dir.MaxDistance); ok {
				cfg := render3d.DefaultDirectionalShadowConfig()
				applyDirShadowSettings(&cfg, shadowSettings.dir)
				cfg.CasterPadding = padding
				cfg.Resolution = r.vsmShadow.Resolution()
				cfg.Direction = dirL.Direction
				blurRadius := render3d.DefaultVSMShadowConfig().BlurRadius
				if shadowSettings.dir.Softness > 0 {
					blurRadius = shadowSettings.dir.Softness
				}
				if writeGPU {
					r.vsmShadow.SetBlurRadius(writeDev, blurRadius)
					if u, err := r.vsmShadow.UpdateBounds(writeDev, dirL, bounds, cfg); err == nil {
						if extent, extentErr := cfg.FitExtent(cfg.Direction, bounds); extentErr == nil {
							r.dirShadowExtent = extent
						}
						r.dirShadowActive = true
						r.dirShadowMask = dirL.ShadowMask
						r.dirLightLayerMask = dirL.LightMask
						transVP = u.LightViewProj
						transStrength = u.Strength
					}
				} else if su, err := cfg.UniformsForBounds(bounds); err == nil {
					if extent, extentErr := cfg.FitExtent(cfg.Direction, bounds); extentErr == nil {
						r.dirShadowExtent = extent
					}
					r.dirShadowActive = true
					r.dirShadowMask = dirL.ShadowMask
					r.dirLightLayerMask = dirL.LightMask
					transVP = su.LightViewProj
					transStrength = su.Strength
				}
			}
		}
		if hasDir && r.dirShadow != nil {
			if bounds, padding, ok := r.dirShadowRegion(refPos, shadowSettings.dir.MaxDistance); ok {
				cfg := render3d.DefaultDirectionalShadowConfig()
				applyDirShadowSettings(&cfg, shadowSettings.dir)
				cfg.PCFKernel = sceneShadowFilter(shadowSettings.dir.Filter)
				cfg.LightAngle = dirL.Angle
				cfg.CasterPadding = padding
				cfg.Resolution = r.dirShadow.Resolution()
				cfg.Direction = dirL.Direction
				if u, err := r.dirShadow.UpdateBounds(writeDev, cfg, bounds); err == nil {
					if extent, extentErr := cfg.FitExtent(cfg.Direction, bounds); extentErr == nil {
						r.dirShadowExtent = extent
					}
					spacing := shadowPCFSpacing(shadowSettings.dir)
					u.TexelSize *= spacing
					u.DepthBias *= shadowBiasScale(shadowSettings.dir)
					u.NormalBias *= shadowBiasScale(shadowSettings.dir)
					if spacing > 1 {
						// The map's slope-scaled raster bias keeps a receiver clear of the adjacent texels the default taps read; taps spaced further out need the receiver lifted by the extra spacing, in world units.
						u.NormalBias += (spacing - 1) * r.dirShadowExtent / float32(cfg.Resolution)
					}
					r.dirShadowScratch = render3d.AppendShadowUniforms(r.dirShadowScratch[:0], u)
					if writeGPU {
						if !r.dirShadowWritten || !bytes.Equal(r.dirShadowScratch, r.dirShadowUploaded) {
							r.dirShadowUploaded = append(r.dirShadowUploaded[:0], r.dirShadowScratch...)
							r.dirShadowWritten = true
							r.dev.WriteBuffer(r.dirShadowBuf, 0, r.dirShadowScratch)
						}
					}
					r.dirShadowActive = true
					r.dirShadowMask = dirL.ShadowMask
					r.dirLightLayerMask = dirL.LightMask
					transVP = u.LightViewProj
					transStrength = u.Strength
				}
			}
		}
		if r.dirShadowActive && r.transShadow != nil && writeGPU {
			r.transShadow.Update(writeDev, transVP, transStrength)
		}
		if spotCount > 0 && r.spotShadow != nil {
			cfg := r.spotShadow.Config()
			near := cfg.Near
			u := render3d.SpotShadowAtlasUniform{TileCount: uint32(spotCount)}
			var tileErr error
			for i := range spotCount {
				var t render3d.SpotShadowAtlasTileUniform
				var err error
				tileCfg := cfg
				tileCfg.Filter = sceneLocalShadowFilter(spotLs[i].settings.Filter)
				tileCfg.LightRadius = spotLs[i].settings.Radius
				if spotLs[i].isArea {
					al := spotLs[i].area
					if al.Range > 0 && al.Range <= near {
						al.Range = near + 0.01
					}
					t, err = render3d.NewAreaShadowAtlasTile(al, tileCfg, i)
				} else {
					sl := spotLs[i].light
					if sl.OuterConeAngle > render3d.MaxSpotShadowConeAngle {
						sl.OuterConeAngle = render3d.MaxSpotShadowConeAngle
						if sl.InnerConeAngle >= sl.OuterConeAngle {
							sl.InnerConeAngle = max(sl.OuterConeAngle-0.01, 0)
						}
					}
					if sl.Range > 0 && sl.Range <= near {
						sl.Range = near + 0.01
					}
					t, err = render3d.NewSpotShadowAtlasTile(sl, tileCfg, i)
				}
				if err != nil {
					tileErr = err
					break
				}
				u.Tiles[i] = t
			}
			if tileErr == nil {
				tileErr = r.spotShadow.UpdateUniform(writeDev, u)
			}
			if tileErr == nil {
				for i := range spotCount {
					u.Tiles[i].DepthBias, u.Tiles[i].NormalBias = localShadowBias(u.Tiles[i].DepthBias, u.Tiles[i].NormalBias, spotLs[i].settings)
					u.Tiles[i].InvResolution *= shadowPCFSpacing(spotLs[i].settings)
					u.Tiles[i].DepthBias *= shadowBiasScale(spotLs[i].settings)
					u.Tiles[i].NormalBias *= shadowBiasScale(spotLs[i].settings)
					u.Tiles[i].Strength = spotLs[i].fade
					if spotLs[i].settings.Opacity > 0 {
						u.Tiles[i].Strength *= spotLs[i].settings.Opacity
					}
					r.spotShadowMasks[i] = spotLs[i].light.ShadowMask
				}
				encoded := u.Encode(r.spotShadowScratch[:])
				if writeGPU {
					if !r.spotShadowWritten || r.spotShadowScratch != r.spotShadowUploaded {
						r.spotShadowUploaded = r.spotShadowScratch
						r.spotShadowWritten = true
						r.dev.WriteBuffer(r.spotShadowBuf, 0, encoded)
					}
				}
				r.spotShadowTileCount = spotCount
				r.spotShadowActive = true
			}
		}
		if ptCount > 0 && r.pointShadow != nil {
			cfg := r.pointShadow.Config()
			near := cfg.Near
			maxTiles := int(r.pointShadow.MaxLights())
			activePts := min(ptCount, maxTiles)
			if ptCount > activePts {
				r.ptShadowDropped += ptCount - activePts
			}
			u := render3d.PointShadowAtlasUniform{TileCount: uint32(activePts)}
			var tileErr error
			for i := range activePts {
				pl := ptLs[i].light
				if pl.Range > 0 && pl.Range <= near {
					pl.Range = near + 0.01
				}
				tileCfg := cfg
				tileCfg.Filter = sceneLocalShadowFilter(ptLs[i].settings.Filter)
				tileCfg.LightRadius = ptLs[i].settings.Radius
				t, err := render3d.NewPointShadowAtlasTile(pl, tileCfg, i)
				if err != nil {
					tileErr = err
					break
				}
				t.DepthBias, t.NormalBias = localShadowBias(t.DepthBias, t.NormalBias, ptLs[i].settings)
				t.InvFaceResolution *= shadowPCFSpacing(ptLs[i].settings)
				t.DepthBias *= shadowBiasScale(ptLs[i].settings)
				t.NormalBias *= shadowBiasScale(ptLs[i].settings)
				t.Strength = ptLs[i].fade
				if ptLs[i].settings.Opacity > 0 {
					t.Strength *= ptLs[i].settings.Opacity
				}
				u.Tiles[i] = t
				r.ptShadowMasks[i] = pl.ShadowMask
			}
			if tileErr == nil && writeGPU {
				tileErr = r.pointShadow.UpdateUniform(writeDev, u)
			}
			if tileErr == nil {
				encoded := u.Encode(r.ptShadowScratch[:])
				if writeGPU {
					if !r.ptShadowWritten || r.ptShadowScratch != r.ptShadowUploaded {
						r.ptShadowUploaded = r.ptShadowScratch
						r.ptShadowWritten = true
						r.dev.WriteBuffer(r.ptShadowBuf, 0, encoded)
					}
				}
				r.ptShadowTileCount = activePts
				r.ptShadowActive = activePts > 0
				var ptLayerUnion uint32
				anyAllLayers := false
				for i := range activePts {
					if ptLs[i].light.LightMask == 0 {
						anyAllLayers = true
						break
					}
					ptLayerUnion |= ptLs[i].light.LightMask
				}
				if !anyAllLayers {
					r.ptLightLayerMask = ptLayerUnion
				}
			}
		}
	}
	if writeGPU {
		if r.lmLightBuf != nil {
			if err := r.ensureLightmapSceneGroup(); err != nil {
				return err
			}
		}
		if fog := r.built.Environment.Fog; fog != r.fogUploaded && r.fogBuf != nil {
			r.fogScratch = render3d.AppendFogUniforms(r.fogScratch[:0], fog.Uniforms())
			r.dev.WriteBuffer(r.fogBuf, 0, r.fogScratch)
			r.fogUploaded = fog
		}
		if sky := r.built.Environment.SkyCubemap; sky != nil && sky != r.skyUploaded && r.skyCube != nil {
			if err := render3d.UpdateGPUCubemapHDR(r.dev, r.skyCube, sky); err != nil {
				return fmt.Errorf("scenemodel: sky cubemap: %w", err)
			}
			r.skyUploaded = sky
		}
	}

	r.planSeq++
	r.frameSeq++
	r.frameEyeIndex = 0
	r.frameHasBeforeRender = false
	r.items = r.items[:0]
	var groups, coloredGroups uint16
	var unlitGroups, unlitColoredGroups, normalGroups, normalColoredGroups uint16
	var featureGroups, featureColoredGroups, featureNormalGroups, featureNormalColoredGroups uint16
	var featureLobeGroups [8]uint16
	var clearcoatMapGroups [4]uint16
	var (
		syncDrawable *Drawable
		syncBounds   math3d.AABB
	)
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		he.preparedSeq = r.planSeq
		if he.lodGroups {
			r.measureLODGroups(he.parts)
		}
		var lastDrawable *Drawable
		var lastVisible bool
		var lastWorld math3d.Mat4
		var lastRenderOrder int
		var lastSkipFrustum bool
		for pi := range he.parts {
			pr := &he.parts[pi]
			d := pr.drawable
			if d != lastDrawable {
				lastDrawable = d
				var hasBeforeRender bool
				lastVisible, lastRenderOrder, lastSkipFrustum, hasBeforeRender = resolveDrawableNodeFrame(d.Node)
				if lastVisible {
					if hasBeforeRender {
						r.frameHasBeforeRender = true
					}
					lastWorld = r.partWorldMatrix(pr)
				}
			}
			if !lastVisible {
				continue
			}
			if pr.worldSeq != r.worldCacheSeq {
				pr.worldMat = lastWorld
				pr.worldSeq = r.worldCacheSeq
			}
			p := pr.part
			if m := pr.levelMaterial(); m != nil {
				p.Material = *m
			}
			if pr.cloth != nil && pr.clothRev != pr.cloth.revision {
				if writeGPU && int(pr.meshSlot) < len(r.meshes) {
					// A cloth part drawn with vertex colors, such as a mesh cloth keeping its glTF COLOR_0, draws from the colored mesh, and from the plain one, when present, in the passes that ignore colors.
					if sm := r.meshes[pr.meshSlot]; sm != nil && (sm.gpu != nil && sm.gpu.Valid() || sm.colored != nil && sm.colored.Valid()) {
						mesh := withVertexUVs(p.Mesh, pr.uvSet)
						if sm.gpu != nil && sm.gpu.Valid() {
							scratch, err := sm.gpu.UpdateVertices(r.dev, mesh, r.clothVertexScratch)
							if err != nil {
								return fmt.Errorf("scenemodel: cloth %q vertices: %w", d.Object, err)
							}
							r.clothVertexScratch = scratch
						}
						if sm.colored != nil && sm.colored.Valid() {
							cm := render3d.ColoredMesh{Positions: mesh.Positions, Normals: mesh.Normals, UVs: mesh.UVs, Colors: p.VertexColors, Indices: mesh.Indices}
							r.clothVertexScratch = cm.AppendVertexData(r.clothVertexScratch[:0])
							r.dev.WriteBuffer(sm.colored.VertexBuffer(), 0, r.clothVertexScratch)
						}
						if sm.outlineGPU != nil && sm.outlineGPU.Valid() {
							outlineMesh := mesh
							if smoothed, sErr := smoothOutlineNormalsInto(r.outlineNormalsScratch, mesh, sm.outlineWeights); sErr == nil {
								r.outlineNormalsScratch = smoothed
								outlineMesh.Normals = smoothed
							}
							scratch, err := sm.outlineGPU.UpdateVertices(r.dev, outlineMesh, r.clothVertexScratch)
							if err != nil {
								return fmt.Errorf("scenemodel: cloth %q outline vertices: %w", d.Object, err)
							}
							r.clothVertexScratch = scratch
						}
						pr.clothRev = pr.cloth.revision
						r.clothUploads++
					}
				}
			}
			if pr.softBody != nil && pr.softRev != pr.softBody.revision && writeGPU {
				if err := r.syncSoftBodyPart(pr, handleRef{slot: hSlot, gen: he.gen}); err != nil {
					return err
				}
			}
			world := lastWorld
			mat := &p.Material
			toon := drawsToon(mat)
			pipeline := drawPipelinePtr(mat)
			if toon {
				pipeline |= toonPipelineBit
			} else if !mat.Unlit && hasTangents(p) {
				if mat.NormalTexture != nil && effectiveNormalScale(mat.NormalScale) != 0 ||
					effectiveHeightScale(mat) != 0 ||
					(mat.Clearcoat > 0 && mat.ClearcoatNormalTexture != nil && effectiveNormalScale(mat.ClearcoatNormalScale) != 0 && clearcoatMapTextures(mat)[clearcoatTexNormal] != nil) {
					pipeline |= normalMapPipelineBit
				}
			}
			if drawsVertexColors(p) {
				pipeline |= coloredPipelineBit
			}
			// A negative scale on an odd number of axes reverses every triangle's winding on screen, so the part is drawn with clockwise front faces (#3202); a skinned part's joints count too (partMirrored), and the shadow passes draw the item with the same winding.
			if partMirrored(pr, world) {
				pipeline |= mirroredPipeline
			}
			// A custom shader or node material part prepares its variant and per-object uniforms here.
			if writeGPU && int(pr.matSlot) < len(r.materials) {
				if sm := r.materials[pr.matSlot]; sm != nil && sm.custom != nil {
					cm, err := r.customMaterialFor(sm, pipeline&mirroredPipeline != 0, true)
					if err != nil {
						return fmt.Errorf("scenemodel: custom material variant: %w", err)
					}
					if err := r.syncPartShaderParams(pr, cm); err != nil {
						return fmt.Errorf("scenemodel: object %q shader parameters: %w", d.Object, err)
					}
				} else if sm != nil && sm.nodeShader != nil {
					colored := pipeline&coloredPipelineBit != 0 && int(pr.meshSlot) < len(r.meshes) && r.meshes[pr.meshSlot] != nil && r.meshes[pr.meshSlot].colored != nil
					if err := r.prepareNodeMaterialPart(pr, sm, world, colored, pipeline&mirroredPipeline != 0); err != nil {
						return fmt.Errorf("scenemodel: object %q node material: %w", d.Object, err)
					}
				}
			}
			var worldBounds math3d.AABB
			switch {
			case d.lodGroup != nil:
				worldBounds = r.lodGroupBoxes[d.lodGroup]
			case pr.lodSync:
				if d != syncDrawable {
					syncDrawable, syncBounds = d, r.lodSyncBounds(he.parts, pi)
				}
				worldBounds = syncBounds.Transform(world)
			default:
				worldBounds = r.partBounds(pr).Transform(world)
			}
			gBit := uint16(1) << pipelineGroup(pipeline)
			if r.hasActivePlanarReflections() {
				gBit |= uint16(1) << pipelineGroup(pipeline^mirroredPipeline)
			}
			if pipeline&coloredPipelineBit != 0 {
				coloredGroups |= gBit
				if pipeline&unlitPipeline != 0 {
					unlitColoredGroups |= gBit
				} else if pipeline&normalMapPipelineBit != 0 {
					normalColoredGroups |= gBit
				}
			} else {
				groups |= gBit
				if pipeline&unlitPipeline != 0 {
					unlitGroups |= gBit
				} else if pipeline&normalMapPipelineBit != 0 {
					normalGroups |= gBit
				}
			}
			if pipeline&toonPipelineBit != 0 {
				r.toonPipeGroups[toonPipeIndex(pipeline&coloredPipelineBit != 0)] |= gBit
				if drawsMToonExtended(mat) {
					r.mtoonPipeGroups[toonPipeIndex(pipeline&coloredPipelineBit != 0)] |= gBit
				}
			}
			blend := drawBlendModePtr(mat)
			// A transmissive part goes through the queue's back-to-front transparent list, so it stays out of the opaque background it samples; prepare then moves it to r.transmissive.
			if pr.trans {
				blend = render3d.BlendAlphaBlend
			}
			if !pr.trans && pr.draw.lm == nil && !mat.Unlit && !toon && mat.Shader == nil && mat.ShaderGraph == nil && !drawsTransmission(mat) {
				if hasFeatures(mat) {
					pipeline |= featurePipelineBit
					switch {
					case drawsLobeMaps(mat):
						featureLobeGroups[featureLobeVariant(pipeline&coloredPipelineBit != 0, pipeline&normalMapPipelineBit != 0, drawsSpecularLayer(mat))] |= gBit
					case pipeline&coloredPipelineBit != 0 && pipeline&normalMapPipelineBit != 0:
						featureNormalColoredGroups |= gBit
					case pipeline&coloredPipelineBit != 0:
						featureColoredGroups |= gBit
					case pipeline&normalMapPipelineBit != 0:
						featureNormalGroups |= gBit
					default:
						featureGroups |= gBit
					}
				} else if mat.Clearcoat > 0 && (mat.ClearcoatTexture != nil || mat.ClearcoatRoughnessTexture != nil || (mat.ClearcoatNormalTexture != nil && effectiveNormalScale(mat.ClearcoatNormalScale) != 0)) {
					clearcoatMapGroups[featurePipeVariant(pipeline&coloredPipelineBit != 0, pipeline&normalMapPipelineBit != 0)] |= gBit
				}
			}
			r.items = append(r.items, render3d.DrawItem{
				ID:                DrawItemID(int(hSlot), pi),
				MeshID:            pr.meshSlot,
				MaterialID:        pr.matSlot,
				PipelineID:        pipeline,
				Blend:             blend,
				Shadow:            d.Shadow,
				NoReceiveShadow:   d.NoReceiveShadow || p.NoReceiveShadow || p.Material.NoReceiveShadow,
				Layer:             d.Node.Layer,
				LightMask:         d.LightMask,
				ShadowMask:        d.ShadowMask,
				RenderOrder:       lastRenderOrder,
				ExtraCullMargin:   d.ExtraCullMargin,
				SkipOcclusion:     d.SkipOcclusion,
				SkipFrustumCull:   lastSkipFrustum,
				Visibility:        d.VisibilityRange,
				VisibilityOrigins: visibilityOrigins(d.visObject, d.visParent),
				Transform:         world,
				WorldBounds:       worldBounds,
				Triangles:         pr.triangles,
				Vertices:          pr.vertices,
				LODs:              pr.lodLevels,
			})
		}
	}
	r.baseItemCount = len(r.items)
	if groups&^1 != 0 {
		if err := r.ensurePipelineGroups(r.shading, groups); err != nil {
			return fmt.Errorf("scenemodel: pipeline groups: %w", err)
		}
		r.pipeGroups |= groups
	}
	if coloredGroups != 0 {
		if err := r.ensureColoredPipelineGroups(r.shading, coloredGroups); err != nil {
			return fmt.Errorf("scenemodel: vertex-colored pipeline groups: %w", err)
		}
		r.coloredPipeGroups |= coloredGroups
	}
	if r.shading == ShadingLit {
		if unlitGroups != 0 {
			if err := r.ensureUnlitPipelineGroups(unlitGroups, false); err != nil {
				return fmt.Errorf("scenemodel: unlit pipeline groups: %w", err)
			}
		}
		if unlitColoredGroups != 0 {
			if err := r.ensureUnlitPipelineGroups(unlitColoredGroups, true); err != nil {
				return fmt.Errorf("scenemodel: vertex-colored unlit pipeline groups: %w", err)
			}
		}
		if normalGroups != 0 {
			if err := r.ensureNormalPipelineGroups(normalGroups, false); err != nil {
				return fmt.Errorf("scenemodel: normal-mapped pipeline groups: %w", err)
			}
		}
		if normalColoredGroups != 0 {
			if err := r.ensureNormalPipelineGroups(normalColoredGroups, true); err != nil {
				return fmt.Errorf("scenemodel: vertex-colored normal-mapped pipeline groups: %w", err)
			}
		}
		if err := r.ensureToonPipelines(); err != nil {
			return fmt.Errorf("scenemodel: toon pipeline groups: %w", err)
		}
		if err := r.ensureMToonPipelines(); err != nil {
			return fmt.Errorf("scenemodel: mtoon pipeline groups: %w", err)
		}
	}
	r.unlitPipeGroups |= unlitGroups
	r.unlitColoredPipeGroups |= unlitColoredGroups
	r.normalPipeGroups |= normalGroups
	r.normalColoredPipeGroups |= normalColoredGroups
	if featureGroups != 0 {
		if err := r.ensureFeaturePipelineGroups(featureGroups, false, false, false, false); err != nil {
			return fmt.Errorf("scenemodel: feature pipelines: %w", err)
		}
	}
	if featureColoredGroups != 0 {
		if err := r.ensureFeaturePipelineGroups(featureColoredGroups, true, false, false, false); err != nil {
			return fmt.Errorf("scenemodel: colored feature pipelines: %w", err)
		}
	}
	if featureNormalGroups != 0 {
		if err := r.ensureFeaturePipelineGroups(featureNormalGroups, false, true, false, false); err != nil {
			return fmt.Errorf("scenemodel: normal-mapped feature pipelines: %w", err)
		}
	}
	if featureNormalColoredGroups != 0 {
		if err := r.ensureFeaturePipelineGroups(featureNormalColoredGroups, true, true, false, false); err != nil {
			return fmt.Errorf("scenemodel: colored normal-mapped feature pipelines: %w", err)
		}
	}
	for v, g := range featureLobeGroups {
		if g == 0 {
			continue
		}
		if err := r.ensureFeaturePipelineGroups(g, v&1 != 0, v&2 != 0, true, v&4 != 0); err != nil {
			return fmt.Errorf("scenemodel: lobe-mapped feature pipelines: %w", err)
		}
	}
	for v, g := range clearcoatMapGroups {
		if g == 0 {
			continue
		}
		if err := r.ensureClearcoatPipelineGroups(g, v&1 != 0, v&2 != 0); err != nil {
			return fmt.Errorf("scenemodel: clearcoat-mapped pipelines: %w", err)
		}
	}
	if prepShadowCasters && (r.dirShadowActive || r.spotShadowActive || r.ptShadowActive) {
		if err := r.prepareTerrainShadows(csmCam, writeGPU); err != nil {
			return err
		}
		r.prepareFurShadows(csmCam, writeGPU)
	}
	if r.gpuTimer != nil {
		r.gpuTimer.BeginFrame()
	}
	r.frameLights = lights
	r.frameLocalLights = localLights
	r.beginParticleFrame()
	r.framePrepared = true
	return nil
}

func (r *Renderer) prepareView(cam *scene3d.Camera, lights render3d.LightRig, localLights []render3d.ClusterLight, writeGPU bool) (render3d.RenderStats, error) {
	if r == nil || cam == nil {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareEye needs a renderer and a camera")
	}
	if r.cam == nil || r.clustered == nil || r.closed {
		return render3d.RenderStats{}, errors.New("scenemodel: PrepareEye on a closed renderer")
	}
	r.resetTransmissionBackground()
	// Reset to the 1x1 white fallback AO texture each eye so a caller that skips RecordDepthPrepass sees unoccluded lighting.
	r.sceneGroup = r.sceneGroupWhite
	if r.built != nil && r.built.Environment.HasSSAO {
		camSSAO := render3d.SSAOConfigFromCamera(cam)
		r.ssaoCamProj = camSSAO.ProjMatrix
		r.ssaoCamNear = camSSAO.Near
		r.ssaoCamFar = camSSAO.Far
	}
	vpW, vpH := r.effectiveViewport()
	camSSR := render3d.SSRConfigFromCamera(cam)
	r.ssrCamProj = camSSR.ProjMatrix
	if inv, ok := r.ssrCamProj.Inverse(); ok {
		r.ssrCamInvProj = inv
	} else {
		r.ssrCamInvProj = math3d.Mat4{}
	}
	r.ssrCamNear = camSSR.Near
	r.ssrCamFar = camSSR.Far
	var writeDev *gpu.Device
	if writeGPU {
		writeDev = r.dev
	}
	if _, err := r.clustered.UpdateCamera(writeDev, cam, vpW, vpH, lights, localLights); err != nil {
		return render3d.RenderStats{}, fmt.Errorf("scenemodel: lights: %w", err)
	}
	if writeGPU && r.clustered.CookieAtlasEpoch() != r.cookieAtlasEpoch {
		if err := r.rebuildSceneGroup(nil, r.label); err != nil {
			return render3d.RenderStats{}, fmt.Errorf("scenemodel: scene bind group: %w", err)
		}
	}
	if writeGPU {
		r.preparedCam = *cam
		r.hasPreparedCam = true
		r.cam.WriteCamera(cam)
		r.writeSkyUniform(cam)
		near, far := r.depthRange(cam)
		r.writeEnvUniform(r.dirShadowActive, r.ptShadowActive, r.spotShadowActive, near, far, vpW, vpH)
		r.writeOutlineViewport(lights)
	}

	var probeSet render3d.ReflectionProbeSet
	if !r.opts.DisableProbes && len(r.reflectionProbes) > 0 {
		r.probeScratchList = r.probeScratchList[:0]
		for i, rp := range r.reflectionProbes {
			if rp == nil || i >= len(r.probeCubes) || r.probeCubes[i] == nil {
				continue
			}
			r.probeScratchList = append(r.probeScratchList, rp.RuntimeProbe(r.probeCubes[i]))
		}
		probeSet.Probes = r.probeScratchList
	}

	r.prepareSkyIBL(writeGPU)
	envIBL := r.built.Environment.IBLIntensity
	skyCube := r.iblCube
	if envIBL <= 0 {
		skyCube = nil
	}
	skyTex := r.dummyCube.Texture()
	if skyCube != nil && skyCube.Valid() {
		skyTex = skyCube.Texture()
	}

	if err := r.prepareTerrains(cam, probeSet, skyCube, skyTex, envIBL, writeGPU); err != nil {
		return render3d.RenderStats{}, err
	}
	viewProj := cam.ViewProj()
	var occ *render3d.OcclusionBuffer
	if r.occ != nil {
		r.occluders = r.occluders[:0]
		for _, hSlot := range r.activeHandles {
			he := &r.handles[hSlot]
			for i := range he.occluders {
				oc := &he.occluders[i]
				if oc.Node == nil || !oc.Node.EffectiveVisible() || !oc.Node.EffectiveEnabled() {
					continue
				}
				r.occluders = append(r.occluders, oc.RenderOccluder())
			}
		}
		r.occ.Clear()
		if len(r.occluders) > 0 {
			r.occ.Rasterize(viewProj, r.occluders...)
			r.occ.BuildPyramid()
			occ = r.occ
		}
	}
	r.items = r.items[:r.baseItemCount]
	r.appendFogVolumeItems()
	// Combine the renderer's explicit LayerMask with cam.LayerMask for this view,
	// then restore r.queue.LayerMask so per-camera masks do not leak across eyes/views.
	savedQueueMask := r.queue.LayerMask
	viewMask := effectiveViewLayerMask(savedQueueMask, cam.LayerMask)
	if viewMask == 0 {
		r.plan = r.queue.BuildWithLODViewProj(viewProj, cam.FullViewProj(), cam.Pos, nil, occ)
		r.plan.Stats.TotalItems = len(r.items)
		r.plan.Stats.CulledItems = len(r.items)
	} else {
		r.queue.LayerMask = viewMask
		// LOD levels are picked by coverage of the full frame, so a projection region draws the same levels as the full frame it is cut from.
		r.plan = r.queue.BuildWithLODViewProj(viewProj, cam.FullViewProj(), cam.Pos, r.items, occ)
		r.queue.LayerMask = savedQueueMask
	}
	// Before OnBeforeRender, as when every record was synced in prepareFrame: the pipeline variant planned for each draw follows the material as it was before the callbacks.
	if writeGPU {
		if err := r.syncDrawnMaterialFeatures(viewMask); err != nil {
			return render3d.RenderStats{}, err
		}
	}
	r.invokeBeforeRender(cam)
	if writeGPU {
		if err := r.prepareDecalsForMask(viewMask); err != nil {
			return render3d.RenderStats{}, err
		}
	}
	if r.activeOverrideMaterial() != nil {
		savedDisableSkin := r.opts.DisableGPUSkinning
		r.opts.DisableGPUSkinning = true
		r.poseSkinnedLODs(writeGPU)
		r.opts.DisableGPUSkinning = savedDisableSkin
	} else {
		r.poseSkinnedLODs(writeGPU)
	}
	if r.frameEyeIndex == 0 {
		r.plan.Stats.SkinnedParts, r.plan.Stats.SkinCulledParts = r.skinnedParts, r.skinCulledParts
	} else {
		r.plan.Stats.SkinnedParts, r.plan.Stats.SkinCulledParts = 0, r.skinCulledParts
	}
	r.frameEyeIndex++
	if err := r.prepareFurs(cam, viewMask, probeSet, skyCube, skyTex, envIBL, writeGPU); err != nil {
		return render3d.RenderStats{}, err
	}
	r.prepareLines(cam, viewMask)
	r.preparePointClouds(cam, viewMask)
	if err := r.prepareInstanced(cam, viewMask, probeSet, skyCube, skyTex, envIBL, writeGPU); err != nil {
		return render3d.RenderStats{}, err
	}
	// RenderStats reports render3d's live GPU resource totals (render3d.ResourceTotals), which render3d.Resources and frame captures sum to; the renderer's own resident counts stand in only when nothing is tracked.
	if r.plan.Stats.TextureBytes == 0 && r.plan.Stats.BufferBytes == 0 {
		// The lightmap light buffer's cookie atlas grows when its rig first carries a projector, so it is read here rather than folded into fixedTextureBytes.
		r.plan.Stats.TextureBytes = r.residentTextureBytes + r.fixedTextureBytes + r.lmLightBuf.CookieAtlasByteSize()
		r.plan.Stats.BufferBytes = r.residentBufferBytes
	}
	if err := r.uploadFogVolumes(cam, vpW, vpH, lights); err != nil {
		return render3d.RenderStats{}, err
	}
	r.updateVisibility()

	r.transmissive = r.transmissive[:0]
	r.blended = r.blended[:0]
	for _, rd := range r.plan.Transparent {
		if rd.PipelineID != fogVolumePipelineID {
			if pr := r.partRecordFor(rd.ID); pr != nil && pr.trans && (r.shading.auxiliary() || !hasPerMaterialShading(&pr.part.Material)) {
				if r.shading == ShadingLit {
					if err := r.ensureTransmissionPipeline(rd.PipelineID); err != nil {
						return render3d.RenderStats{}, err
					}
				}
				r.transmissive = append(r.transmissive, rd)
				continue
			}
		}
		r.blended = append(r.blended, rd)
	}
	r.planTransmissionLayers(viewProj)
	r.sortByRenderQueueOffsetPreservingOrder(r.plan.Opaque, r.queue.OpaqueSort != nil)
	r.sortByRenderQueueOffsetPreservingOrder(r.blended, r.queue.TransparentSort != nil)
	if r.activeOverrideMaterial() != nil && writeGPU {
		if err := r.prepareOverrideMaterial(); err != nil {
			return render3d.RenderStats{}, err
		}
	}

	hasSpatialProbes := !r.opts.DisableProbes && (len(probeSet.Probes) > 0 || r.built.HasBakedLightProbeGrid())
	defaultEnvSH := r.rotatedEnvSH(envIBL)
	defaultPU := render3d.NewProbeIBLUniform(defaultEnvSH, render3d.ProbeBlendResult{SkyWeight: 1}, skyCube, 1)
	defaultPU.SkyWeight *= envIBL
	defaultPU.SkyRotation = r.EnvironmentRotation()
	if envIBL <= 0 && defaultPU.Probe0Weight <= 0 && defaultPU.Probe1Weight <= 0 {
		defaultPU.Intensity = 0
	}
	if !hasSpatialProbes {
		enc := defaultPU.Encode(r.probeScratch[:])
		if !r.defaultProbeValid || !bytes.Equal(r.defaultProbeBytes[:], enc) {
			copy(r.defaultProbeBytes[:], enc)
			r.defaultProbeValid = true
			r.defaultProbeSeq++
		}
	}
	dummyTex := r.dummyCube.Texture()

	var (
		lastColDrawable *Drawable
		lastHasObjCol   bool
		lastObjCol      math3d.Vec3
	)

	ensureHandleDrawCache := func(he *handleEntry) {
		if he.drawCache != nil || len(he.parts) == 0 {
			return
		}
		total := 0
		for i := range he.parts {
			pr := &he.parts[i]
			total += int(drawUniformSize(pr.trans, pr.tinted))
		}
		slab := make([]byte, total)
		off := 0
		for i := range he.parts {
			pr := &he.parts[i]
			sz := int(drawUniformSize(pr.trans, pr.tinted))
			if pr.draw.drawUploaded == nil {
				pr.draw.drawUploaded = slab[off : off+sz : off+sz]
			}
			off += sz
		}
		he.drawCache = slab
	}

	uploadDraw := func(rd render3d.ResolvedDraw) error {
		if rd.PipelineID == fogVolumePipelineID {
			return nil
		}
		pr := r.partRecordFor(rd.ID)
		if pr == nil {
			return nil
		}
		d, p, pd := pr.drawable, pr.part, &pr.draw
		if rd.LODSecondary {
			var err error
			if pd, err = r.ensureCrossFadeDraw(pr, rd.ID); err != nil {
				return err
			}
		}
		if d != lastColDrawable {
			lastColDrawable = d
			lastObjCol, lastHasObjCol = objectColor(d.Node)
		}
		if pr.objIDName != d.Object || pr.objIDHash == 0 {
			pr.objIDName = d.Object
			pr.objIDHash = objectIDHash(d.Object)
		}
		world := rd.Transform
		u := drawUniformWithWorldCached(d, p, world, rd.EffectiveLightLayer(), rd.Fade, pd, pr.objIDHash, lastHasObjCol, lastObjCol)
		u.InvertDither = rd.InvertDither
		var drawEncoded []byte
		if pr.trans {
			drawEncoded = encodeTransDrawUniform(r.transDrawScratch[:], &u, &p.Material)
		} else {
			var faceNode *scene3d.Node
			if drawsToon(&p.Material) {
				if name := p.Material.Toon.FaceShadow.Node; name != pr.faceName || pr.faceNode == nil {
					pr.faceNode, pr.faceName = toonFaceNode(d.Node, name), name
				}
				faceNode = pr.faceNode
			}
			if pr.tinted {
				drawEncoded = encodeTintDrawUniform(r.tintDrawScratch[:], &u, &p.Material, faceNode)
			} else {
				drawEncoded = encodePartDrawUniform(&u, &p.Material, faceNode, r.drawScratch[:])
			}
		}
		hSlot, _ := splitDrawItemID(rd.ID)
		he := &r.handles[hSlot]
		r.tagDecalOwner(drawEncoded, d.Object, he.isBase)
		if writeGPU {
			if !rd.LODSecondary && he.drawCache == nil {
				ensureHandleDrawCache(he)
			}
			if !pd.drawWritten || len(pd.drawUploaded) != len(drawEncoded) || !bytes.Equal(pd.drawUploaded, drawEncoded) {
				r.dev.WriteBuffer(pd.drawBuf, 0, drawEncoded)
				if len(pd.drawUploaded) != len(drawEncoded) {
					pd.drawUploaded = make([]byte, len(drawEncoded))
				}
				copy(pd.drawUploaded, drawEncoded)
				pd.drawWritten = true
			}
			if int(rd.MaterialID) < len(r.materials) {
				if sm := r.materials[rd.MaterialID]; sm != nil && sm.outlineBuf != nil {
					enc := encodeOutlineUniform(r.outlineScratch[:], &p.Material)
					if r.outlineScratch != sm.outlineUploaded {
						r.dev.WriteBuffer(sm.outlineBuf, 0, enc)
						sm.outlineUploaded = r.outlineScratch
					}
				}
			}
			if pd.lm != nil {
				if err := r.syncPartLightmapUniform(pd, p, world); err != nil {
					return fmt.Errorf("scenemodel: lightmap transform for %q: %w", d.Object, err)
				}
				if err := r.syncLightmapMaterial(rd.ID, pr); err != nil {
					return fmt.Errorf("scenemodel: lightmap material for %q: %w", d.Object, err)
				}
			}
		}
		if r.shading == ShadingLit && drawsMToonExtended(&p.Material) {
			if err := r.syncMToonPart(pr, rd.MaterialID, writeGPU); err != nil {
				return fmt.Errorf("scenemodel: mtoon material for %q: %w", d.Object, err)
			}
		}

		tex0, tex1 := dummyTex, dummyTex
		var (
			puPtr        *render3d.ProbeIBLUniform
			pu           render3d.ProbeIBLUniform
			probeEncoded []byte
		)
		if !hasSpatialProbes {
			puPtr = &defaultPU
		} else {
			worldCenter := world.TransformPoint(r.partBounds(pr).Center())
			blend := render3d.ProbeBlendResult{SkyWeight: 1}
			var sh render3d.IrradianceSH
			hasLPG := false
			if len(probeSet.Probes) > 0 {
				blend = probeSet.SelectReflectionProbes(worldCenter)
			}
			sh, hasLPG = r.built.SampleLightProbes(worldCenter)
			if !hasLPG {
				sh = defaultEnvSH
			}
			pu = render3d.NewProbeIBLUniform(sh, blend, skyCube, 1)
			pu.SkyWeight *= envIBL
			pu.SkyRotation = r.EnvironmentRotation()
			if !hasLPG && envIBL <= 0 && pu.Probe0Weight <= 0 && pu.Probe1Weight <= 0 {
				pu.Intensity = 0
			}
			if blend.Primary != nil && blend.Primary.GPUCubemap != nil && blend.Primary.GPUCubemap.Valid() && pu.Probe0Weight > 0 {
				tex0 = blend.Primary.GPUCubemap.Texture()
			}
			if blend.Secondary != nil && blend.Secondary.GPUCubemap != nil && blend.Secondary.GPUCubemap.Valid() && pu.Probe1Weight > 0 {
				tex1 = blend.Secondary.GPUCubemap.Texture()
			}
			probeEncoded = pu.Encode(r.probeScratch[:])
			puPtr = &pu
		}
		if err := r.syncPartSlotUVs(pr, pd, rd.MeshID, writeGPU); err != nil {
			return fmt.Errorf("scenemodel: slot UVs for %q: %w", d.Object, err)
		}
		if err := r.rebindPartDraw(pd, tex0, tex1, skyTex); err != nil {
			return fmt.Errorf("scenemodel: bind probes for %q: %w", d.Object, err)
		}
		if pd.lm != nil {
			if err := r.rebindPartLightmapDraw(pd, r.label, tex0, tex1, skyTex); err != nil {
				return fmt.Errorf("scenemodel: bind lightmap probes for %q: %w", d.Object, err)
			}
		}
		if pr.trans && r.shading == ShadingLit && int(rd.MaterialID) < len(r.materials) {
			if err := r.rebindTransPartDraw(pd, r.materials[rd.MaterialID], tex0, tex1, skyTex); err != nil {
				return fmt.Errorf("scenemodel: bind transmission for %q: %w", d.Object, err)
			}
		}
		if r.partNeedsClip(pr) {
			var sm *sharedMaterial
			if int(rd.MaterialID) < len(r.materials) {
				sm = r.materials[rd.MaterialID]
			}
			if err := r.syncPartClipDraw(pr, pd, drawEncoded, sm, tex0, tex1, skyTex, writeGPU); err != nil {
				return fmt.Errorf("scenemodel: bind clip planes for %q: %w", d.Object, err)
			}
		}
		if writeGPU {
			if !hasSpatialProbes {
				if pd.probeSeq != r.defaultProbeSeq {
					r.dev.WriteBuffer(pd.probeBuf, 0, r.defaultProbeBytes[:])
					pd.probeSeq = r.defaultProbeSeq
					pd.probeWritten = false
				}
			} else {
				pd.probeSeq = 0
				if !pd.probeWritten || len(pd.probeUploaded) != len(probeEncoded) || !bytes.Equal(pd.probeUploaded, probeEncoded) {
					r.dev.WriteBuffer(pd.probeBuf, 0, probeEncoded)
					if len(pd.probeUploaded) != len(probeEncoded) {
						pd.probeUploaded = make([]byte, len(probeEncoded))
					}
					copy(pd.probeUploaded, probeEncoded)
					pd.probeWritten = true
				}
			}
		}
		if r.shading == ShadingLit && !pr.trans && pr.draw.lm == nil && !drawsToon(&p.Material) && (pr.skin == nil || !pr.skin.gpuActive() || pr.isUnskinnedLOD(rd.LODIndex)) && drawsSurfaceMaps(&p.Material) {
			if err := r.syncSurfaceMapPart(pr, rd, world, &u, puPtr, skyCube, writeGPU); err != nil {
				return fmt.Errorf("scenemodel: surface maps for %q: %w", d.Object, err)
			}
		}
		return nil
	}
	for _, rd := range r.plan.Opaque {
		if err := uploadDraw(rd); err != nil {
			return render3d.RenderStats{}, err
		}
	}
	r.planarOpaqueDraws = r.planarOpaqueDraws[:0]
	if r.hasActivePlanarReflections() {
		uploadedOpaque := make(map[uint64]struct{}, len(r.plan.Opaque))
		for _, rd := range r.plan.Opaque {
			uploadedOpaque[rd.ID] = struct{}{}
		}
		for _, it := range r.items {
			if !drawsInPlanarReflections(&it, viewMask) {
				continue
			}
			rd := render3d.ResolvedDraw{
				ID:              it.ID,
				MeshID:          it.MeshID,
				MaterialID:      it.MaterialID,
				PipelineID:      it.PipelineID,
				Blend:           it.Blend,
				Shadow:          it.Shadow,
				NoReceiveShadow: it.NoReceiveShadow,
				Layer:           it.Layer,
				RenderOrder:     it.RenderOrder,
				Fade:            1,
				LODIndex:        -1,
				Transform:       it.Transform,
			}
			r.planarOpaqueDraws = append(r.planarOpaqueDraws, rd)
			if _, ok := uploadedOpaque[it.ID]; !ok {
				if err := uploadDraw(rd); err != nil {
					return render3d.RenderStats{}, err
				}
			}
		}
	}
	for _, rd := range r.plan.Transparent {
		if err := uploadDraw(rd); err != nil {
			return render3d.RenderStats{}, err
		}
	}
	var particleSyncErr error
	if writeGPU {
		particleSyncErr, r.particleSyncErr = r.particleSyncErr, nil
	}
	if err := r.prepareParticles(cam, viewMask, writeGPU); err != nil {
		return render3d.RenderStats{}, errors.Join(particleSyncErr, err)
	}
	if err := r.prepareBillboards(cam, viewMask, writeGPU); err != nil {
		return render3d.RenderStats{}, errors.Join(particleSyncErr, err)
	}
	if r.gpuTimer != nil {
		if last := r.gpuTimer.Last(); len(last) > 0 {
			r.plan.Stats.Passes = slices.Clone(last)
		}
		r.plan.Stats.GPUMs = r.gpuTimer.TotalMs()
	}
	// The frame is planned; the error is an earlier draw call's failed upload of SetParticles3D emitters, which had no error result to carry it.
	if r.recordingManifest {
		r.captureCompiledVariants()
	}
	return r.plan.Stats, particleSyncErr
}

// Plan returns the render3d.RenderPlan from the most recent Prepare call, allowing callers to inspect selected LOD indices and culling statistics.
func (r *Renderer) Plan() render3d.RenderPlan {
	if r == nil {
		return render3d.RenderPlan{}
	}
	return r.plan
}

type shadowFrustumCuller struct {
	planes     [6]math3d.Plane
	absNormals [6]math3d.Vec3
	thresh     [6]float32
}

func newShadowFrustumCuller(vp math3d.Mat4) shadowFrustumCuller {
	f := math3d.FrustumFromMat4NO(vp)
	var fc shadowFrustumCuller
	fc.planes = f.Planes
	for i := range 6 {
		p := f.Planes[i]
		fc.absNormals[i] = math3d.Vec3{
			X: math.Float32frombits(math.Float32bits(p.Normal.X) & 0x7fffffff),
			Y: math.Float32frombits(math.Float32bits(p.Normal.Y) & 0x7fffffff),
			Z: math.Float32frombits(math.Float32bits(p.Normal.Z) & 0x7fffffff),
		}
		d := math.Float32frombits(math.Float32bits(p.D) & 0x7fffffff)
		fc.thresh[i] = -1e-5*(1+d) - p.D
	}
	return fc
}

func (fc *shadowFrustumCuller) intersectsCenterExtents(cx, cy, cz, ex, ey, ez float32) bool {
	p0, a0 := fc.planes[0], fc.absNormals[0]
	if p0.Normal.X*cx+p0.Normal.Y*cy+p0.Normal.Z*cz+a0.X*ex+a0.Y*ey+a0.Z*ez < fc.thresh[0] {
		return false
	}
	p1, a1 := fc.planes[1], fc.absNormals[1]
	if p1.Normal.X*cx+p1.Normal.Y*cy+p1.Normal.Z*cz+a1.X*ex+a1.Y*ey+a1.Z*ez < fc.thresh[1] {
		return false
	}
	p2, a2 := fc.planes[2], fc.absNormals[2]
	if p2.Normal.X*cx+p2.Normal.Y*cy+p2.Normal.Z*cz+a2.X*ex+a2.Y*ey+a2.Z*ez < fc.thresh[2] {
		return false
	}
	p3, a3 := fc.planes[3], fc.absNormals[3]
	if p3.Normal.X*cx+p3.Normal.Y*cy+p3.Normal.Z*cz+a3.X*ex+a3.Y*ey+a3.Z*ez < fc.thresh[3] {
		return false
	}
	p4, a4 := fc.planes[4], fc.absNormals[4]
	if p4.Normal.X*cx+p4.Normal.Y*cy+p4.Normal.Z*cz+a4.X*ex+a4.Y*ey+a4.Z*ez < fc.thresh[4] {
		return false
	}
	p5, a5 := fc.planes[5], fc.absNormals[5]
	return p5.Normal.X*cx+p5.Normal.Y*cy+p5.Normal.Z*cz+a5.X*ex+a5.Y*ey+a5.Z*ez >= fc.thresh[5]
}

func (fc *shadowFrustumCuller) intersectsItem(it *render3d.DrawItem) bool {
	if it.SkipFrustumCull {
		return true
	}
	b := it.WorldBounds
	if b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z {
		return true
	}
	cx := (b.Min.X + b.Max.X) * 0.5
	cy := (b.Min.Y + b.Max.Y) * 0.5
	cz := (b.Min.Z + b.Max.Z) * 0.5
	ex := (b.Max.X - b.Min.X) * 0.5
	ey := (b.Max.Y - b.Min.Y) * 0.5
	ez := (b.Max.Z - b.Min.Z) * 0.5
	if m := it.ExtraCullMargin; m > 0 && isFinite32(m) {
		ex += m
		ey += m
		ez += m
	}
	return fc.intersectsCenterExtents(cx, cy, cz, ex, ey, ez)
}

// resolvedShadowCaster caches per-item shadow resolution and bounding sphere/box
// center+extents once per RecordShadows call so multi-cascade CSM, spot, and
// point shadow passes skip repeated handle/mesh lookups and AABB math.
type resolvedShadowCaster struct {
	itemIdx       int32
	shadowLayer   uint32
	cx, cy, cz    float32
	ex, ey, ez    float32
	skipCull      bool
	mirrored      bool
	coloredShadow bool
	hasCutout     bool
	hasCustom     bool
	skin          *partSkinState
	gm            *render3d.GPUMesh
	gcm           *render3d.GPUColoredMesh
	cutMesh       render3d.ShadowCutoutMesh
	cut           render3d.ShadowCutout
}

func (r *Renderer) resolveShadowCasters() []resolvedShadowCaster {
	out := r.shadowCasters[:0]
	for i := range r.items {
		it := &r.items[i]
		if !it.Shadow.CastsShadow() || it.PipelineID == fogVolumePipelineID {
			continue
		}
		hSlot, pIdx := splitDrawItemID(it.ID)
		if hSlot < 0 || hSlot >= len(r.handles) {
			continue
		}
		he := &r.handles[hSlot]
		if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx >= len(he.parts) {
			continue
		}
		pr := &he.parts[pIdx]
		blend := it.Blend
		if pr.trans && pr.part != nil {
			blend = drawBlendModePtr(&pr.part.Material)
		}
		if blend == render3d.BlendAlphaBlend {
			continue
		}
		coloredShadow := r.transShadow != nil && pr.part != nil && isColoredShadowCaster(&pr.part.Material)
		var (
			skin      *partSkinState
			gm        *render3d.GPUMesh
			gcm       *render3d.GPUColoredMesh
			cutMesh   render3d.ShadowCutoutMesh
			cut       render3d.ShadowCutout
			hasCutout bool
			hasCustom bool
		)
		if pr.skin != nil && pr.skin.gpuActive() {
			if pr.skin.culled {
				continue
			}
			skin = pr.skin
			cutMesh, cut = r.gpuSkinCutout(i, skin)
			hasCutout = cutMesh != nil
		} else {
			if pr.skin != nil && pr.skin.culled {
				continue
			}
			if int(it.MeshID) >= len(r.meshes) || r.meshes[it.MeshID] == nil {
				continue
			}
			sm := r.meshes[it.MeshID]
			_, _, clipShadow := r.partShadowClip(pr)
			if (blend == render3d.BlendAlphaMask || clipShadow) && pr.part != nil {
				cutMesh, cut = r.shadowCutout(pr, sm)
				hasCutout = cutMesh != nil
			}
			if sm.gpu != nil {
				gm = sm.gpu
				hasCustom = int(it.MaterialID) < len(r.materials) && r.materials[it.MaterialID] != nil && r.materials[it.MaterialID].custom != nil
			} else if sm.colored != nil {
				gcm = sm.colored
			}
			if gm == nil && gcm == nil && !hasCutout {
				continue
			}
		}
		b := it.WorldBounds
		skipCull := it.SkipFrustumCull || b.Min.X > b.Max.X || b.Min.Y > b.Max.Y || b.Min.Z > b.Max.Z
		var cx, cy, cz, ex, ey, ez float32
		if !skipCull {
			cx = (b.Min.X + b.Max.X) * 0.5
			cy = (b.Min.Y + b.Max.Y) * 0.5
			cz = (b.Min.Z + b.Max.Z) * 0.5
			ex = (b.Max.X - b.Min.X) * 0.5
			ey = (b.Max.Y - b.Min.Y) * 0.5
			ez = (b.Max.Z - b.Min.Z) * 0.5
			if m := it.ExtraCullMargin; m > 0 && isFinite32(m) {
				ex += m
				ey += m
				ez += m
			}
		}
		out = append(out, resolvedShadowCaster{
			itemIdx:       int32(i),
			shadowLayer:   it.EffectiveShadowLayer(),
			cx:            cx,
			cy:            cy,
			cz:            cz,
			ex:            ex,
			ey:            ey,
			ez:            ez,
			skipCull:      skipCull,
			mirrored:      it.PipelineID&mirroredPipeline != 0,
			coloredShadow: coloredShadow,
			hasCutout:     hasCutout,
			hasCustom:     hasCustom,
			skin:          skin,
			gm:            gm,
			gcm:           gcm,
			cutMesh:       cutMesh,
			cut:           cut,
		})
	}
	r.shadowCasters = out
	return out
}

// RecordShadows records the depth shadow passes for any active shadow-casting lights prepared by PrepareScene into target (a *gpu.Frame or *gpu.Encoder). Call it before BeginRenderPass for the main scene pass. It does nothing when no shadows are active or in any shading but ShadingLit. When SetGPUTimer is set, shadow passes are timed under the "shadows" label.
func (r *Renderer) RecordShadows(target render3d.ShadowPassTarget) {
	if r == nil || target == nil || r.cam == nil || r.shading != ShadingLit {
		return
	}
	pushDebugGroup(target, "render3d.shadows")
	defer popDebugGroup(target)
	r.foliageShadowSlot = 0
	passTarget := target
	if r.gpuTimer != nil {
		r.shadowTarget = timedShadowTarget{target: target, timer: r.gpuTimer, label: "shadows"}
		passTarget = &r.shadowTarget
	}
	fc := r.activeCapture()
	hasMainShadows := (r.dirShadowActive && (r.dirShadow != nil || r.csm != nil)) ||
		(r.spotShadowActive && r.spotShadow != nil && r.spotShadowTileCount > 0) ||
		(r.ptShadowActive && r.pointShadow != nil && r.ptShadowTileCount > 0)
	var casters []resolvedShadowCaster
	if hasMainShadows {
		casters = r.resolveShadowCasters()
	}
	// caster returns the mesh item i casts its shadow with (plain GPUMesh or GPUColoredMesh when no duplicate plain mesh exists), or nil when it casts none. For an alpha-masked or alpha-hashed part it also returns the mesh and alpha it is drawn with as a cutout caster, so its shadow has the holes the main pass discards (#3800).
	caster := func(i int) (gm *render3d.GPUMesh, gcm *render3d.GPUColoredMesh, cutMesh render3d.ShadowCutoutMesh, cut render3d.ShadowCutout) {
		it := &r.items[i]
		if it.PipelineID == fogVolumePipelineID {
			return nil, nil, nil, cut
		}
		hSlot, pIdx := splitDrawItemID(it.ID)
		if hSlot < 0 || hSlot >= len(r.handles) {
			return nil, nil, nil, cut
		}
		he := &r.handles[hSlot]
		if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx >= len(he.parts) {
			return nil, nil, nil, cut
		}
		pr := &he.parts[pIdx]
		// A culled skinned part keeps an old pose, which no shadow may draw.
		if pr.skin != nil && (pr.skin.culled || pr.skin.gpuActive()) {
			return nil, nil, nil, cut
		}
		// Prepare draws a transmissive part with BlendAlphaBlend only to sort it into the transparent list, so its own material's blend decides whether it casts a shadow, as it did before it was transmissive.
		blend := it.Blend
		if pr.trans && pr.part != nil {
			blend = drawBlendModePtr(&pr.part.Material)
		}
		if blend == render3d.BlendAlphaBlend {
			return nil, nil, nil, cut
		}
		if int(it.MeshID) >= len(r.meshes) || r.meshes[it.MeshID] == nil {
			return nil, nil, nil, cut
		}
		sm := r.meshes[it.MeshID]
		_, _, clipShadow := r.partShadowClip(pr)
		if (blend != render3d.BlendAlphaMask && !clipShadow) || pr.part == nil {
			if sm.gpu != nil {
				return sm.gpu, nil, nil, cut
			}
			return nil, sm.colored, nil, cut
		}
		cutMesh, cut = r.shadowCutout(pr, sm)
		if sm.gpu != nil {
			return sm.gpu, nil, cutMesh, cut
		}
		return nil, sm.colored, cutMesh, cut
	}
	if r.dirShadowActive && r.dirShadow != nil {
		pushDebugGroup(target, "render3d.shadow.directional")
		if pass := r.dirShadow.BeginShadowPass(r.dev, passTarget); pass != nil {
			if fc != nil {
				res := int(r.dirShadow.Resolution())
				fc.BeginPass("shadows.directional", "shadow", render3d.CapturedTarget{
					Label:       "shadows.directional",
					Width:       res,
					Height:      res,
					DepthFormat: gpu.FormatDepth32Float.String(),
					SampleCount: 1,
					LoadDepth:   "clear",
				}, r.dirShadow.DepthTexture(), true)
			}
			dirFrustum := newShadowFrustumCuller(r.dirShadow.Uniforms().LightViewProj)
			dirMask := r.dirShadowMask
			for ci := range casters {
				sc := &casters[ci]
				if sc.coloredShadow || (dirMask != 0 && sc.shadowLayer&dirMask == 0) {
					continue
				}
				if !sc.skipCull && !dirFrustum.intersectsCenterExtents(sc.cx, sc.cy, sc.cz, sc.ex, sc.ey, sc.ez) {
					continue
				}
				it := &r.items[sc.itemIdx]
				if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(*it, "shadow.directional", sc.hasCutout)) {
					continue
				}
				if sc.skin != nil {
					if sc.hasCutout {
						r.dirShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
						continue
					}
					r.drawGPUSkinnedDirShadow(pass, sc.skin, it.Transform, it.Shadow, sc.mirrored)
					continue
				}
				if sc.hasCustom && sc.gm != nil {
					if cc, ok := r.shadowCustomCaster(pass, it, sc.gm); ok {
						r.dirShadow.DrawCustomCaster(pass, cc, it.Shadow, sc.mirrored)
						continue
					}
				}
				if sc.hasCutout {
					r.dirShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
					continue
				}
				if sc.gcm != nil {
					r.dirShadow.DrawColoredCasterWithWinding(pass, sc.gcm, it.Transform, it.Shadow, sc.mirrored)
					continue
				}
				r.dirShadow.DrawCasterWithWinding(pass, sc.gm, it.Transform, it.Shadow, sc.mirrored)
			}
			for ti := range r.terrains {
				gt := &r.terrains[ti]
				for _, chMesh := range gt.visibleChunks {
					r.dirShadow.DrawCaster(pass, chMesh, gt.worldMat)
				}
			}
			r.recordFurShadows(pass, r.dirShadowMask, r.dirShadow.DrawCasterWithMode)
			r.recordFoliageShadows(pass, r.dirShadow.Uniforms().LightViewProj, r.dirShadowMask)
			pass.End()
			if fc != nil {
				fc.EndPass()
			}
		}
		popDebugGroup(target)
	}
	if r.dirShadowActive && r.csm != nil {
		pushDebugGroup(target, "render3d.shadow.cascades")
		drawCaster := func(pass *gpu.RenderPass, mesh *render3d.GPUMesh, model math3d.Mat4, mode render3d.ShadowMode) bool {
			// The cascades' depth pipeline culls no faces, so a caster's winding and double-sidedness need no pipeline of their own.
			return mode.CastsShadow() && r.csm.DrawCaster(pass, mesh, model)
		}
		dirMask := r.dirShadowMask
		for cascade := range r.csm.CascadeCount() {
			pass := r.csm.BeginCascadePass(passTarget, cascade)
			if pass == nil {
				continue
			}
			if fc != nil {
				fc.BeginPass(fmt.Sprintf("shadows.cascade%d", cascade), "shadow", render3d.CapturedTarget{
					Label:       fmt.Sprintf("shadows.cascade%d", cascade),
					Width:       int(r.csm.AtlasWidth()),
					Height:      int(r.csm.AtlasHeight()),
					DepthFormat: gpu.FormatDepth32Float.String(),
					SampleCount: 1,
					LoadDepth:   loadOpName(cascade == 0),
				}, r.csm.DepthTexture(), true)
			}
			cascadeFrustum := newShadowFrustumCuller(r.csm.Frame().Cascades[cascade].LightViewProj)
			for ci := range casters {
				sc := &casters[ci]
				if sc.coloredShadow || (dirMask != 0 && sc.shadowLayer&dirMask == 0) {
					continue
				}
				if !sc.skipCull && !cascadeFrustum.intersectsCenterExtents(sc.cx, sc.cy, sc.cz, sc.ex, sc.ey, sc.ez) {
					continue
				}
				it := &r.items[sc.itemIdx]
				if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(*it, fmt.Sprintf("shadow.cascade%d", cascade), sc.hasCutout)) {
					continue
				}
				if sc.skin != nil {
					if sc.hasCutout {
						r.csm.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, sc.cut)
						continue
					}
					r.drawGPUSkinnedCSMShadow(pass, sc.skin, it.Transform)
					continue
				}
				if sc.hasCustom && sc.gm != nil {
					if cc, ok := r.shadowCustomCaster(pass, it, sc.gm); ok {
						r.csm.DrawCustomCaster(pass, cc, it.Shadow)
						continue
					}
				}
				if sc.hasCutout {
					r.csm.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, sc.cut)
					continue
				}
				if sc.gcm != nil {
					r.csm.DrawColoredCaster(pass, sc.gcm, it.Transform)
					continue
				}
				r.csm.DrawCaster(pass, sc.gm, it.Transform)
			}
			for ti := range r.terrains {
				gt := &r.terrains[ti]
				for _, chMesh := range gt.visibleChunks {
					r.csm.DrawCaster(pass, chMesh, gt.worldMat)
				}
			}
			r.recordFurShadows(pass, r.dirShadowMask, drawCaster)
			r.recordFoliageShadows(pass, r.csm.Frame().Cascades[cascade].LightViewProj, r.dirShadowMask)
			pass.End()
			if fc != nil {
				fc.EndPass()
			}
		}
		popDebugGroup(target)
	}
	r.recordVSMShadows(target, passTarget, fc, caster)
	r.recordTransmissiveShadows(target, passTarget, fc)
	if r.spotShadowActive && r.spotShadow != nil && r.spotShadowTileCount > 0 {
		pushDebugGroup(target, "render3d.shadow.spot")
		for tile := range uint32(r.spotShadowTileCount) {
			if pass := r.spotShadow.BeginTilePass(r.dev, passTarget, tile); pass != nil {
				if fc != nil {
					fc.BeginPass(fmt.Sprintf("shadows.spot.tile%d", tile), "shadow", render3d.CapturedTarget{
						Label:       fmt.Sprintf("shadows.spot.tile%d", tile),
						Width:       int(r.spotShadow.AtlasWidth()),
						Height:      int(r.spotShadow.AtlasHeight()),
						DepthFormat: gpu.FormatDepth32Float.String(),
						SampleCount: 1,
						LoadDepth:   loadOpName(tile == 0),
					}, r.spotShadow.DepthTexture(), true)
				}
				spotFrustum := newShadowFrustumCuller(r.spotShadow.TileViewProj(tile))
				tileMask := r.spotShadowMasks[tile]
				crowd := r.crowdedOut(casters, &spotFrustum, r.spotShadow.TileViewProj(tile), tileMask, r.spotShadow.MaxCasters())
				for ci := range casters {
					sc := &casters[ci]
					if crowd != nil && crowd[ci] || tileMask != 0 && sc.shadowLayer&tileMask == 0 {
						continue
					}
					if !sc.skipCull && !spotFrustum.intersectsCenterExtents(sc.cx, sc.cy, sc.cz, sc.ex, sc.ey, sc.ez) {
						continue
					}
					it := &r.items[sc.itemIdx]
					if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(*it, fmt.Sprintf("shadow.spot.tile%d", tile), sc.hasCutout)) {
						continue
					}
					if sc.skin != nil {
						if sc.hasCutout {
							r.spotShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
							continue
						}
						r.drawGPUSkinnedSpotShadow(pass, sc.skin, it.Transform, it.Shadow, sc.mirrored)
						continue
					}
					if sc.hasCustom && sc.gm != nil {
						if cc, ok := r.shadowCustomCaster(pass, it, sc.gm); ok {
							r.spotShadow.DrawCustomCaster(pass, cc, it.Shadow, sc.mirrored)
							continue
						}
					}
					if sc.hasCutout {
						r.spotShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
						continue
					}
					if sc.gcm != nil {
						r.spotShadow.DrawColoredCasterWithWinding(pass, sc.gcm, it.Transform, it.Shadow, sc.mirrored)
						continue
					}
					r.spotShadow.DrawCasterWithWinding(pass, sc.gm, it.Transform, it.Shadow, sc.mirrored)
				}
				for ti := range r.terrains {
					gt := &r.terrains[ti]
					for _, chMesh := range gt.visibleChunks {
						r.spotShadow.DrawCaster(pass, chMesh, gt.worldMat)
					}
				}
				r.recordFurShadows(pass, r.spotShadowMasks[tile], r.spotShadow.DrawCasterWithMode)
				r.recordFoliageShadows(pass, r.spotShadow.TileViewProj(tile), r.spotShadowMasks[tile])
				pass.End()
				if fc != nil {
					fc.EndPass()
				}
			}
		}
		popDebugGroup(target)
	}
	if r.ptShadowActive && r.pointShadow != nil && r.ptShadowTileCount > 0 {
		pushDebugGroup(target, "render3d.shadow.point")
		for tile := range uint32(r.ptShadowTileCount) {
			mask := r.ptShadowMasks[tile]
			for face := range gpu.CubeFace(render3d.PointShadowFaceCount) {
				if pass := r.pointShadow.BeginTileFacePass(r.dev, passTarget, tile, face); pass != nil {
					if fc != nil {
						fc.BeginPass(fmt.Sprintf("shadows.point.t%d.face%d", tile, face), "shadow", render3d.CapturedTarget{
							Label:       fmt.Sprintf("shadows.point.t%d.face%d", tile, face),
							Width:       int(r.pointShadow.AtlasWidth()),
							Height:      int(r.pointShadow.AtlasHeight()),
							DepthFormat: gpu.FormatDepth32Float.String(),
							SampleCount: 1,
							LoadDepth:   loadOpName(tile == 0 && face == 0),
						}, r.pointShadow.DepthTexture(), true)
					}
					faceFrustum := newShadowFrustumCuller(r.pointShadow.TileFaceViewProj(tile, face))
					crowd := r.crowdedOut(casters, &faceFrustum, r.pointShadow.TileFaceViewProj(tile, face), mask, r.pointShadow.MaxCasters())
					for ci := range casters {
						sc := &casters[ci]
						if crowd != nil && crowd[ci] || mask != 0 && sc.shadowLayer&mask == 0 {
							continue
						}
						if !sc.skipCull && !faceFrustum.intersectsCenterExtents(sc.cx, sc.cy, sc.cz, sc.ex, sc.ey, sc.ez) {
							continue
						}
						it := &r.items[sc.itemIdx]
						if fc != nil && !fc.RecordDraw(r.capturedShadowDraw(*it, fmt.Sprintf("shadow.point.t%d.face%d", tile, face), sc.hasCutout)) {
							continue
						}
						if sc.skin != nil {
							if sc.hasCutout {
								r.pointShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
								continue
							}
							r.drawGPUSkinnedPointShadow(pass, sc.skin, it.Transform, it.Shadow, sc.mirrored)
							continue
						}
						if sc.hasCustom && sc.gm != nil {
							if cc, ok := r.shadowCustomCaster(pass, it, sc.gm); ok {
								r.pointShadow.DrawCustomCaster(pass, cc, it.Shadow, sc.mirrored)
								continue
							}
						}
						if sc.hasCutout {
							r.pointShadow.DrawCutoutCaster(pass, sc.cutMesh, it.Transform, it.Shadow, sc.mirrored, sc.cut)
							continue
						}
						if sc.gcm != nil {
							r.pointShadow.DrawColoredCasterWithWinding(pass, sc.gcm, it.Transform, it.Shadow, sc.mirrored)
							continue
						}
						r.pointShadow.DrawCasterWithWinding(pass, sc.gm, it.Transform, it.Shadow, sc.mirrored)
					}
					for ti := range r.terrains {
						gt := &r.terrains[ti]
						for _, chMesh := range gt.visibleChunks {
							r.pointShadow.DrawCaster(pass, chMesh, gt.worldMat)
						}
					}
					r.recordFurShadows(pass, mask, r.pointShadow.DrawCasterWithMode)
					r.recordFoliageShadows(pass, r.pointShadow.TileFaceViewProj(tile, face), mask)
					pass.End()
					if fc != nil {
						fc.EndPass()
					}
				}
			}
		}
		popDebugGroup(target)
	}
	r.RecordContactShadows(passTarget)
}

// shadowCutout returns the mesh and alpha the alpha-masked or alpha-hashed part pr, drawn with mesh slot sm, is drawn with as a shadow cutout caster: its colored mesh when it draws vertex colors, and the base color texture, sampler, alpha, cutoff, hash and UV mapping its main pass discards fragments by.
func (r *Renderer) shadowCutout(pr *partRecord, sm *sharedMesh) (render3d.ShadowCutoutMesh, render3d.ShadowCutout) {
	m := &pr.part.Material
	uvTransform, rotation := materialUVTransform(m)
	uvTransform.Rotation = rotation
	cut := render3d.ShadowCutout{
		Texture:     r.white,
		Sampler:     r.defaultSampler,
		Alpha:       min(max(m.BaseColor.W, 0), 1),
		Hash:        m.AlphaHash && m.AlphaMode != render3d.AlphaBlend,
		UVTransform: uvTransform,
		Triplanar:   m.Triplanar,
	}
	if m.AlphaMode == render3d.AlphaMask {
		cut.Cutoff = sanitizeAlphaCutoff(m.AlphaCutoff)
	}
	if primary, secondary, ok := r.partShadowClip(pr); ok {
		cut.ClipPlanes = primary
		cut.SecondaryClipPlanes = secondary
	}
	if int(pr.matSlot) < len(r.materials) {
		if mat := r.materials[pr.matSlot]; mat != nil {
			if mat.tex != nil && mat.tex.gpu != nil {
				cut.Texture = mat.tex.gpu
			}
			if mat.sampler != nil && mat.sampler.gpu != nil {
				cut.Sampler = mat.sampler.gpu
			}
		}
	}
	if sm.colored != nil && drawsVertexColors(pr.part) {
		return sm.colored, cut
	}
	if sm.gpu == nil {
		return nil, cut
	}
	return sm.gpu, cut
}

func (r *Renderer) activeCapture() *render3d.FrameCapture {
	if r != nil && r.frameCapture != nil && r.frameCapture.Active() {
		return r.frameCapture
	}
	return nil
}

func loadOpName(clear bool) string {
	if clear {
		return "clear"
	}
	return "load"
}

// capturedShadowDraw describes item's draw into the shadow pass pipelineKey for a frame capture; cutout reports that it is drawn as a render3d.ShadowCutout caster, with the depth pipeline that has a fragment stage.
func (r *Renderer) capturedShadowDraw(item render3d.DrawItem, pipelineKey string, cutout bool) render3d.CapturedDraw {
	objName := fmt.Sprintf("object_%d", item.ID)
	if pr := r.partRecordFor(item.ID); pr != nil && pr.drawable.Object != "" {
		objName = pr.drawable.Object
	}
	shader, blend := "shadow_depth", "opaque"
	if cutout {
		shader, blend = "shadow_cutout", "alpha_mask"
		pipelineKey += ".cutout"
	}
	return render3d.CapturedDraw{
		ObjectID:      item.ID,
		ObjectName:    objName,
		Mesh:          fmt.Sprintf("mesh#%d", item.MeshID),
		Material:      "shadow_caster",
		Shader:        shader,
		PipelineKey:   pipelineKey,
		BlendState:    blend,
		DepthState:    "less/write",
		InstanceCount: 1,
		Triangles:     uint64(item.Triangles),
		Vertices:      uint64(item.Vertices),
	}
}

func (r *Renderer) capturedSceneDraw(rd render3d.ResolvedDraw) render3d.CapturedDraw {
	objName := fmt.Sprintf("object_%d", rd.ID)
	matName := fmt.Sprintf("material#%d", rd.MaterialID)
	var keywords []string
	if pr := r.partRecordFor(rd.ID); pr != nil {
		d, p := pr.drawable, pr.part
		if d.Object != "" {
			objName = d.Object
		}
		if p != nil {
			mat := p.Material
			if mat.BaseColorTexture != nil && mat.BaseColorTexture.Name != "" {
				matName = mat.BaseColorTexture.Name
			}
			if mat.DoubleSided {
				keywords = append(keywords, "DOUBLE_SIDED")
			}
			if mat.AlphaHash && mat.AlphaMode != render3d.AlphaBlend {
				keywords = append(keywords, "ALPHA_HASH")
			}
			if drawsVertexColors(p) {
				keywords = append(keywords, "VERTEX_COLORS")
			}
			if pr.trans {
				keywords = append(keywords, "TRANSMISSION")
			}
			if mat.Rim.Amount > 0 {
				keywords = append(keywords, "RIM")
			}
			if mat.Backlight.Color != [3]float32{} {
				keywords = append(keywords, "BACKLIGHT")
			}
			if mat.Anisotropy.Strength != 0 {
				keywords = append(keywords, "ANISOTROPY")
			}
		}
	}
	if r.shading == ShadingLit && rd.PipelineID&unlitPipeline == 0 && (r.dirShadowActive || r.spotShadowActive || r.ptShadowActive) {
		keywords = append(keywords, "SHADOWS")
	}
	if rd.Blend == render3d.BlendAlphaMask {
		keywords = append(keywords, "ALPHA_MASK")
	} else if rd.Blend == render3d.BlendAlphaBlend {
		keywords = append(keywords, "ALPHA_BLEND")
	}
	shaderName := "pbr"
	switch {
	case r.shading != ShadingLit:
		shaderName = r.shading.String()
	case rd.PipelineID&unlitPipeline != 0:
		shaderName = "unlit"
	case rd.PipelineID&toonPipelineBit != 0:
		shaderName = "toon"
	}
	if pr := r.partRecordFor(rd.ID); pr != nil && pr.part != nil && pr.part.Material.Shader != nil {
		cs := pr.part.Material.Shader
		shaderName = "custom:" + cs.Language.String()
		if cs.Path != "" {
			matName = cs.Path
		}
	}
	_, depth := pipelineState(int(rd.PipelineID&^(normalMapPipelineBit|coloredPipelineBit|toonPipelineBit|featurePipelineBit)), gpu.FormatDepth24Plus)
	cmp, wr := "less", "read"
	if depth.DepthCompare == gpu.CompareAlways {
		cmp = "always"
	}
	if depth.DepthWrite {
		wr = "write"
	}
	depthState := cmp + "/" + wr
	return render3d.CapturedDraw{
		ObjectID:      rd.ID,
		ObjectName:    objName,
		Mesh:          fmt.Sprintf("mesh#%d", rd.MeshID),
		Material:      matName,
		Shader:        shaderName,
		Keywords:      keywords,
		PipelineKey:   fmt.Sprintf("%s:pipe#%d:%s", shaderName, rd.PipelineID, rd.Blend.String()),
		BlendState:    rd.Blend.String(),
		DepthState:    depthState,
		InstanceCount: 1,
		Triangles:     uint64(rd.Triangles),
		Vertices:      uint64(rd.Vertices),
	}
}

// DrawSky draws the scene's gradient, procedural, HDR or physical skybox cubemap into pass using the scene's exposure and tone mapping operator, or under RendererOptions.LinearOutput as linear radiance, where it also draws a `sky: color` sky. Call it before Draw inside the render pass; it does nothing when HasSky is false or in ShadingDepth, ShadingNormal and ShadingObjectID.
func (r *Renderer) DrawSky(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.skipSky || r.activeOverrideMaterial() != nil || r.shading.auxiliary() || r.skyPipe == nil || r.skyGroup == nil || (r.bloomPost != nil && r.shading != ShadingLit) {
		return
	}
	if fc := r.activeCapture(); fc != nil {
		if !fc.RecordDraw(render3d.CapturedDraw{
			ObjectName:    "skybox",
			Mesh:          "fullscreen_triangle",
			Material:      "skybox",
			Shader:        "skybox",
			PipelineKey:   "skybox",
			BlendState:    "opaque",
			DepthState:    "less_equal/read",
			InstanceCount: 1,
			Triangles:     1,
			Vertices:      3,
		}) {
			return
		}
	}
	pass.PushDebugGroup("render3d.sky")
	defer pass.PopDebugGroup()
	pass.SetPipeline(r.skyPipe)
	pass.SetBindGroup(0, r.skyGroup)
	pass.Draw(3, 0)
}

// partRecordFor returns the part record of the live, ready handle a DrawItem or ResolvedDraw ID names (DrawItemID of the handle slot and part index), or nil.
func (r *Renderer) partRecordFor(id uint64) *partRecord {
	hSlot, pIdx := splitDrawItemID(id)
	if hSlot < 0 || hSlot >= len(r.handles) {
		return nil
	}
	he := &r.handles[hSlot]
	if !he.alive || !he.ready || he.preparedSeq != r.planSeq || pIdx >= len(he.parts) {
		return nil
	}
	return &he.parts[pIdx]
}

// drawState is the pipeline and light bind group drawResolved last set on a pass, so consecutive draws skip redundant binds.
type drawState struct {
	pipe          *gpu.Pipeline
	lightGroup    *gpu.BindGroup
	stencilRef    uint32
	hasStencilRef bool
	blendConst    [4]float32
	hasBlendConst bool
	// frameBound records that render3d.CameraGroup holds r.frame's camera and frame group, which custom shader materials read, rather than the camera group.
	frameBound bool
}

// bindFrameGroup binds group, the camera and frame group custom shader materials read, at render3d.CameraGroup.
func (st *drawState) bindFrameGroup(pass *gpu.RenderPass, group *gpu.BindGroup) {
	if !st.frameBound {
		st.frameBound = true
		pass.SetBindGroup(render3d.CameraGroup, group)
	}
}

// unbindFrameGroup binds cam, the camera group every other pipeline reads, back at render3d.CameraGroup after a custom shader material drew.
func (st *drawState) unbindFrameGroup(pass *gpu.RenderPass, cam *gpu.BindGroup) {
	if st.frameBound {
		st.frameBound = false
		pass.SetBindGroup(render3d.CameraGroup, cam)
	}
}

func (st *drawState) setPipeline(pass *gpu.RenderPass, pipe *gpu.Pipeline) {
	if pipe != st.pipe {
		st.pipe = pipe
		pass.SetPipeline(pipe)
	}
}

func (st *drawState) setLightGroup(pass *gpu.RenderPass, group *gpu.BindGroup) {
	if group != st.lightGroup {
		st.lightGroup = group
		pass.SetBindGroup(render3d.LightGroup, group)
	}
}

// drawResolved records one planned part: through its render3d.CustomMaterial when it uses a custom shader material and the shading is lit or unlit, through the PBR lightmap pipeline when it carries a baked lightmap, its material is lit and the shading is lit, through the scene pipeline otherwise.
func (r *Renderer) drawResolved(pass *gpu.RenderPass, st *drawState, rd render3d.ResolvedDraw) {
	pr := r.partRecordFor(rd.ID)
	if pr == nil {
		return
	}
	if r.planarReflectPass {
		if r.planarSkipObject != "" && pr.drawable != nil && pr.drawable.Object == r.planarSkipObject {
			return
		}
		rd.PipelineID ^= mirroredPipeline
	}
	pd := r.partDrawFor(pr, rd)
	if int(rd.MaterialID) < len(r.materials) && int(rd.MeshID) < len(r.meshes) {
		mat := r.materials[rd.MaterialID]
		mesh := r.meshes[rd.MeshID]
		if mat != nil && mat.nodeShader != nil && !r.shading.auxiliary() {
			if mesh == nil || (mesh.gpu == nil && mesh.colored == nil) {
				return
			}
			r.drawNodeMaterialPart(pass, st, pr, mat, mesh, rd)
			return
		}
		// The auxiliary shadings write depth, normals or object IDs for custom parts too, so those fall through to the built-in pipelines below.
		if mat != nil && mat.custom != nil && !r.shading.auxiliary() {
			if r.planarReflectPass {
				return
			}
			if mesh == nil || mesh.gpu == nil {
				return
			}
			cm, _ := r.customMaterialFor(mat, rd.PipelineID&mirroredPipeline != 0, false)
			if cm == nil {
				return
			}
			var inst *render3d.CustomMaterialInstance
			if pr.shaderParams {
				if inst = pr.shaderInstanceFor(cm); inst == nil {
					return
				}
			}
			st.bindFrameGroup(pass, r.frame.BindGroup())
			pass.SetBindGroup(render3d.PBRDrawGroup, pd.group)
			r.bindCustomExtraGroup(pass, mat)
			// A material declaring vertex inputs reads them from the mesh's buffer of those inputs; DrawWithInputs draws nothing without it.
			inputs := mesh.vertexInputsFor(mat.customDesc.VertexInputs)
			if inst != nil {
				inst.DrawWithInputs(pass, mesh.gpu, inputs)
			} else {
				cm.DrawWithInputs(pass, mesh.gpu, inputs)
			}
			st.pipe = cm.Pipeline()
			// CustomMaterial.Draw binds @group(1) (CustomMaterialGroup == LightGroup) and may mutate stencil reference / blend constant.
			st.lightGroup = nil
			st.hasStencilRef = false
			st.hasBlendConst = false
			return
		}
	}
	st.unbindFrameGroup(pass, r.cam.BindGroup())
	if !r.shading.auxiliary() && hasPerMaterialShading(&pr.part.Material) {
		r.drawPerMaterialShading(pass, st, pr, pd, rd)
		return
	}
	isColored := rd.PipelineID&coloredPipelineBit != 0
	isNormal := rd.PipelineID&normalMapPipelineBit != 0
	isToon := rd.PipelineID&toonPipelineBit != 0 && r.shading == ShadingLit
	isFeature := rd.PipelineID&featurePipelineBit != 0
	id := rd.PipelineID &^ (normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit)
	if r.shading == ShadingLit && !pr.part.Material.Unlit && pr.draw.lm != nil && pr.lmMesh != nil && pr.lmMat != nil {
		if rd.LODSecondary {
			// Baked lightmaps carry a single mesh (pr.lmMesh); skip the secondary
			// cross-fade draw so the lightmapped mesh is not drawn twice.
			return
		}
		lmIdx := litPipeIndex(id)
		pipe := r.lmPipes[lmIdx]
		if isColored && pr.lmMesh.HasVertexColors() {
			pipe = r.lmColoredPipes[lmIdx]
		}
		if pipe == nil {
			return
		}
		lmSceneBG := r.lmRuntime.sceneGroup
		if lmSceneBG == nil {
			lmSceneBG = r.lmLightBuf.BindGroup()
		}
		st.setLightGroup(pass, lmSceneBG)
		st.setPipeline(pass, pipe)
		pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, pr.lmMat.BindGroup())
		if pr.draw.lmDrawGroup != nil {
			pass.SetBindGroup(render3d.PBRLightmapGroup, pr.draw.lmDrawGroup)
		} else if pr.draw.lmDecals != nil {
			pass.SetBindGroup(render3d.PBRLightmapGroup, pr.draw.lmDecals)
		} else {
			pr.draw.lm.Bind(pass)
		}
		pr.lmMesh.Draw(pass)
		return
	}
	if int(rd.MaterialID) >= len(r.materials) || int(rd.MeshID) >= len(r.meshes) {
		return
	}
	mat := r.materials[rd.MaterialID]
	mesh := r.meshes[rd.MeshID]
	if mat == nil || mat.group == nil || mesh == nil {
		return
	}
	if pr.skin != nil && pr.skin.gpuActive() && !pr.isUnskinnedLOD(rd.LODIndex) {
		r.drawGPUSkinnedResolved(pass, st, pr, pd, mat, rd)
		return
	}
	if r.shading == ShadingLit && r.drawSurfaceMapPart(pass, st, pr, mesh, rd) {
		return
	}
	if isColored {
		if mesh.colored == nil {
			return
		}
		st.setLightGroup(pass, r.sceneGroup)
		if isFeature && id&unlitPipeline == 0 && r.shading == ShadingLit {
			if isNormal && mat.featureNormalGroup != nil && mesh.tangents != nil {
				if pipe := r.featurePipe(mat, true, true, litPipeIndex(id)); pipe != nil {
					if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
						st.setPartPipeline(pass, drawPipe, &pr.part.Material)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
						pass.SetBindGroup(BaseColorGroup, mat.featureNormalGroup)
						pass.SetVertexBuffer(1, mesh.tangents, 0)
						mesh.colored.Draw(pass)
					}
					return
				}
			}
			if mat.featureGroup != nil {
				if pipe := r.featurePipe(mat, true, false, litPipeIndex(id)); pipe != nil {
					if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
						st.setPartPipeline(pass, drawPipe, &pr.part.Material)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
						pass.SetBindGroup(BaseColorGroup, mat.featureGroup)
						mesh.colored.Draw(pass)
					}
					return
				}
			}
		}
		if !isFeature && !isToon && id&unlitPipeline == 0 && r.shading == ShadingLit && mat.clearcoatMaps != nil {
			if isNormal && mat.clearcoatNormalGroup != nil && mesh.tangents != nil {
				if pipe := r.clearcoatPipes[featurePipeVariant(true, true)][litPipeIndex(id)]; pipe != nil {
					if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
						st.setPartPipeline(pass, drawPipe, &pr.part.Material)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
						pass.SetBindGroup(BaseColorGroup, mat.clearcoatNormalGroup)
						pass.SetVertexBuffer(1, mesh.tangents, 0)
						mesh.colored.Draw(pass)
					}
					return
				}
			}
			if mat.clearcoatGroup != nil {
				if pipe := r.clearcoatPipes[featurePipeVariant(true, false)][litPipeIndex(id)]; pipe != nil {
					if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
						st.setPartPipeline(pass, drawPipe, &pr.part.Material)
						pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
						pass.SetBindGroup(BaseColorGroup, mat.clearcoatGroup)
						mesh.colored.Draw(pass)
					}
					return
				}
			}
		}
		if isNormal && id&unlitPipeline == 0 && r.shading == ShadingLit && mat.normal != nil && mat.normal.group != nil && mesh.tangents != nil {
			if pipe := r.normalColoredPipes[litPipeIndex(id)]; pipe != nil {
				if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
					st.setPartPipeline(pass, drawPipe, &pr.part.Material)
					pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
					pass.SetBindGroup(BaseColorGroup, mat.normal.group)
					pass.SetVertexBuffer(1, mesh.tangents, 0)
					mesh.colored.Draw(pass)
				}
				return
			}
		}
		pipe := r.coloredPipes[r.shading][id]
		matGroup := mat.group
		if isToon {
			if toon, group := r.toonPartPipeline(pr, true, id); toon != nil {
				pipe = toon
				if group != nil {
					matGroup = group
				}
			}
		}
		if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
			st.setPartPipeline(pass, drawPipe, &pr.part.Material)
			pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
			pass.SetBindGroup(BaseColorGroup, matGroup)
			mesh.colored.Draw(pass)
		}
		return
	}
	if mesh.gpu == nil {
		return
	}
	st.setLightGroup(pass, r.sceneGroup)
	if isFeature && id&unlitPipeline == 0 && r.shading == ShadingLit {
		if isNormal && mat.featureNormalGroup != nil && mesh.tangents != nil {
			if pipe := r.featurePipe(mat, false, true, litPipeIndex(id)); pipe != nil {
				if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
					st.setPartPipeline(pass, drawPipe, &pr.part.Material)
					pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
					pass.SetBindGroup(BaseColorGroup, mat.featureNormalGroup)
					pass.SetVertexBuffer(1, mesh.tangents, 0)
					mesh.gpu.Draw(pass)
				}
				return
			}
		}
		if mat.featureGroup != nil {
			if pipe := r.featurePipe(mat, false, false, litPipeIndex(id)); pipe != nil {
				if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
					st.setPartPipeline(pass, drawPipe, &pr.part.Material)
					pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
					pass.SetBindGroup(BaseColorGroup, mat.featureGroup)
					mesh.gpu.Draw(pass)
				}
				return
			}
		}
	}
	if !isFeature && !isToon && id&unlitPipeline == 0 && r.shading == ShadingLit && mat.clearcoatMaps != nil {
		if isNormal && mat.clearcoatNormalGroup != nil && mesh.tangents != nil {
			if pipe := r.clearcoatPipes[featurePipeVariant(false, true)][litPipeIndex(id)]; pipe != nil {
				if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
					st.setPartPipeline(pass, drawPipe, &pr.part.Material)
					pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
					pass.SetBindGroup(BaseColorGroup, mat.clearcoatNormalGroup)
					pass.SetVertexBuffer(1, mesh.tangents, 0)
					mesh.gpu.Draw(pass)
				}
				return
			}
		}
		if mat.clearcoatGroup != nil {
			if pipe := r.clearcoatPipes[featurePipeVariant(false, false)][litPipeIndex(id)]; pipe != nil {
				if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
					st.setPartPipeline(pass, drawPipe, &pr.part.Material)
					pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
					pass.SetBindGroup(BaseColorGroup, mat.clearcoatGroup)
					mesh.gpu.Draw(pass)
				}
				return
			}
		}
	}
	if isNormal && id&unlitPipeline == 0 && r.shading == ShadingLit && mat.normal != nil && mat.normal.group != nil && mesh.tangents != nil {
		if pipe := r.normalPipes[litPipeIndex(id)]; pipe != nil {
			if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
				st.setPartPipeline(pass, drawPipe, &pr.part.Material)
				pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
				pass.SetBindGroup(BaseColorGroup, mat.normal.group)
				pass.SetVertexBuffer(1, mesh.tangents, 0)
				mesh.gpu.Draw(pass)
			}
			return
		}
	}
	pipe := r.pipes[r.shading][id]
	matGroup := mat.group
	if isToon {
		if toon, group := r.toonPartPipeline(pr, false, id); toon != nil {
			pipe = toon
			if group != nil {
				matGroup = group
			}
		}
	}
	if drawPipe, drawBG := r.partDrawPipelineAndGroup(pass, pr, pd, rd.MeshID, pipe); drawPipe != nil && drawBG != nil {
		st.setPartPipeline(pass, drawPipe, &pr.part.Material)
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBG)
		pass.SetBindGroup(BaseColorGroup, matGroup)
		mesh.gpu.Draw(pass)
	}
}

// isOverlay reports whether rd is a part drawn without testing depth (noDepthTestPipeline), which a pass draws after its other parts so that none drawn later covers it.
func isOverlay(rd render3d.ResolvedDraw) bool {
	return rd.PipelineID != fogVolumePipelineID && rd.PipelineID&noDepthTestPipeline != 0
}

// drawList records the parts of draws that test depth, or with overlays the ones that do not (isOverlay).
func (r *Renderer) drawList(pass *gpu.RenderPass, draws []render3d.ResolvedDraw, overlays bool) {
	if len(draws) == 0 {
		return
	}
	fc := r.activeCapture()
	boundCam := false
	var st drawState
	for _, rd := range draws {
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) != overlays {
			continue
		}
		if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
			continue
		}
		if !boundCam {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			boundCam = true
		}
		r.drawResolved(pass, &st, rd)
	}
	st.unbindFrameGroup(pass, r.cam.BindGroup())
}

// DrawOpaque records the opaque, cutout and alpha-hashed parts Prepare planned into pass, followed by their inverted-hull outlines (none in ShadingDepth, ShadingNormal and ShadingObjectID), along with any visible terrain chunks, static fur strands, opaque/cutout foliage and instanced parts (Drawable.Instances), then the scene decals projected onto them (none in auxiliary passes), and last the opaque and cutout parts that do not test depth. Eligible multi-instance opaque batches are submitted automatically through a shared GPU instance buffer; callers submitting multiple Prepare/DrawOpaque pairs into one command encoder must call BeginFrame once per submitted frame/encoder.
func (r *Renderer) DrawOpaque(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.cam == nil {
		return
	}
	pass.PushDebugGroup("render3d.opaque")
	defer pass.PopDebugGroup()
	r.resetOpaqueBatchStats()
	if r.activeOverrideMaterial() != nil {
		r.drawOverrideList(pass, r.plan.Opaque, false, true)
		r.drawOverrideList(pass, r.plan.Opaque, true, true)
		return
	}
	r.drawOpaqueBatched(pass, false)
	r.drawOutlines(pass)
	r.drawTerrainsOpaque(pass)
	r.drawFursOpaque(pass)
	r.drawLinesOpaque(pass)
	r.drawPointCloudsOpaque(pass)
	r.drawInstanced(pass, false)
	r.drawParticlesOpaque(pass)
	r.drawDecals(pass)
	r.drawOpaqueBatched(pass, true)
	r.drawLinesOpaqueOverlay(pass)
	r.drawPointCloudsOpaqueOverlay(pass)
}

// DrawTransparent records the alpha-blended parts Prepare planned into pass, back to front, along with any alpha-blended foliage and instanced parts and live 3D particle emitters (both built into the scene and set via SetParticles3D), and last the alpha-blended parts that do not test depth, back to front. It records nothing in ShadingDepth, ShadingNormal and ShadingObjectID unless SetOverrideMaterial is active. DrawTransmissive draws the transmissive parts, before it.
func (r *Renderer) DrawTransparent(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.cam == nil {
		return
	}
	if r.activeOverrideMaterial() != nil {
		pass.PushDebugGroup("render3d.transparent")
		defer pass.PopDebugGroup()
		r.drawOverrideList(pass, r.blended, false, false)
		r.drawOverrideList(pass, r.blended, true, false)
		return
	}
	// The auxiliary passes write one exact value per pixel, which a blended surface would replace or mix without writing depth.
	if r.shading.auxiliary() {
		return
	}
	pass.PushDebugGroup("render3d.transparent")
	defer pass.PopDebugGroup()
	r.drawContactShadowsInPass(pass)
	r.drawBlended(pass, r.blended, 0, true)
	r.drawFoliage(pass, true)
	r.drawParticles(pass)
	r.drawLinesTransparent(pass)
	r.drawPointCloudsTransparent(pass)
	r.drawList(pass, r.blended, true)
	r.drawLinesTransparentOverlay(pass)
	r.drawPointCloudsTransparentOverlay(pass)
}

// Draw records the parts Prepare planned into pass: the opaque and cutout ones (including terrain chunks, static fur strands, opaque foliage and instanced parts) first, then the transmissive ones and then the blended ones, each back to front, along with any live 3D particle emitters (both built into the scene and set via SetParticles3D). pass must have a color attachment of RendererOptions.ColorFormat and a depth attachment of its DepthFormat. It records nothing once the renderer is closed.
//
// Transmissive parts (HasTransmission) show the background RecordTransmissionBackground recorded this frame; call it before beginning pass, or they show a black background. RecordScene does this itself.
func (r *Renderer) Draw(pass *gpu.RenderPass) {
	if r == nil || pass == nil || r.cam == nil {
		return
	}
	r.syncDirtyParticles()
	overrideActive := r.activeOverrideMaterial() != nil
	if len(r.plan.Opaque) > 0 || (!overrideActive && (len(r.terrains) > 0 || r.hasVisibleFur() || r.hasVisibleOpaqueLines() || r.hasVisibleOpaquePointClouds() || r.hasInstanced(false) || r.hasOpaqueParticles())) {
		r.DrawOpaque(pass)
	}
	if !overrideActive && r.HasPlanarReflections() {
		r.DrawPlanarReflections(pass)
	}
	if len(r.transmissive) > 0 {
		_ = r.DrawTransmissive(pass, nil)
	}
	if len(r.blended) > 0 || (!overrideActive && (r.hasContactShadows() || r.hasTransparentFoliage() || r.hasParticles() || r.hasBillboards() || r.hasVisibleTransparentLines() || r.hasVisibleTransparentPointClouds())) {
		r.DrawTransparent(pass)
	}
	if r.recordingManifest {
		r.captureCompiledVariants()
	}
}

// RecordScene records the complete prepared scene into target (a *gpu.Frame or *gpu.Encoder): shadow passes followed by sky, opaque, transmissive and transparent draws targeting desc.
//
// When the scene enables environment.glow or environment.autoExposure and RendererOptions.LinearOutput is false (with lit shading and no active SetOverrideMaterial), RecordScene renders into its internal linear HDR target (including local fog volumes and MSAA when configured), runs render3d.BloomPass on the resolved HDR color, meters auto exposure on the result (adapting over the time AdvanceAutoExposure accumulated since the last RecordScene, or converging when none was), and tone-maps with Environment.ToneMap through render3d.ToneMapPass into desc's color attachment (its ResolveTarget when multisampled).
//
// When SetViewportRect or SetScissorRect is active, RecordScene clamps those rects to desc's target dimensions and applies them on every pass targeting desc (skipping draws safely if the clamped viewport or scissor is empty).
//
// When SetGPUTimer or an armed SetFrameCapture is set, RecordScene splits sky, opaque, and transmissive and transparent into separate passes labeled "sky", "opaque", and "transparent" (preserving color and depth across passes with gpu.LoadLoad after the first pass), in addition to shadow passes from RecordShadows. Otherwise sky, opaque, transmissive and transparent share a single render pass using desc as given.
//
// When HasTransmission is true in ShadingLit, the transmissive parts sample the opaque scene behind them: when desc's color attachment (or its resolve target) can be sampled, RecordScene splits the passes as above and copies that attachment into a renderer-owned snapshot between the opaque and transparent passes; otherwise, as for the swapchain, it first records RecordTransmissionBackground, cleared to desc's clear color.
func (r *Renderer) RecordScene(target render3d.ShadowPassTarget, desc gpu.RenderPassDesc) {
	if r == nil || target == nil || r.cam == nil {
		return
	}
	r.syncDirtyParticles()
	_ = r.syncOverrideMaterial()
	_ = r.RecordSkyIBL(target)
	pushDebugGroup(target, "render3d.scene")
	defer popDebugGroup(target)

	if r.bloomPost != nil && r.shading == ShadingLit && r.activeOverrideMaterial() == nil {
		r.recordSceneWithBloom(target, desc)
		if r.recordingManifest {
			r.captureCompiledVariants()
		}
		return
	}
	r.recordScenePass(target, desc)
	if r.recordingManifest {
		r.captureCompiledVariants()
	}
}

func (r *Renderer) postTargetSizeFor(desc gpu.RenderPassDesc) (int, int) {
	if len(desc.ColorAttachments) > 0 {
		ca := desc.ColorAttachments[0]
		if ca.ResolveTarget != nil && ca.ResolveTarget.Valid() {
			d := ca.ResolveTarget.Desc()
			if d.Width > 0 && d.Height > 0 {
				return int(d.Width), int(d.Height)
			}
		}
		if ca.Texture != nil && ca.Texture.Valid() {
			d := ca.Texture.Desc()
			if d.Width > 0 && d.Height > 0 {
				return int(d.Width), int(d.Height)
			}
		}
	}
	w, h := r.effectiveViewport()
	return int(w), int(h)
}

func (r *Renderer) recordSceneWithBloom(target render3d.ShadowPassTarget, desc gpu.RenderPassDesc) {
	var outColor gpu.ColorAttachment
	if len(desc.ColorAttachments) > 0 {
		ca := desc.ColorAttachments[0]
		if ca.ResolveTarget != nil {
			outColor.Texture = ca.ResolveTarget
		} else {
			outColor.Texture = ca.Texture
		}
		if r.hasViewportRect || r.hasScissorRect {
			outColor.LoadOp = ca.LoadOp
			outColor.ClearColor = ca.ClearColor
		} else {
			outColor.LoadOp = gpu.LoadClear
		}
	} else {
		outColor.LoadOp = gpu.LoadClear
	}
	outColor.StoreOp = gpu.StoreStore
	outDesc := gpu.RenderPassDesc{
		Label:            "scenemodel.post.tonemap",
		ColorAttachments: []gpu.ColorAttachment{outColor},
	}
	if r.gpuTimer.Supported() {
		outDesc.TimingLabel = "post.tonemap"
		outDesc.TimestampQuery = r.gpuTimer.Pass("post.tonemap")
	}

	if r.hasViewportRect || r.hasScissorRect {
		if _, ok := r.resolvePassViewportAndScissor(desc); !ok {
			if outColor.LoadOp == gpu.LoadClear {
				if pass := target.BeginRenderPass(outDesc); pass != nil {
					pass.End()
				}
			}
			return
		}
	}

	w, h := r.postTargetSizeFor(desc)
	if err := r.bloomPost.Resize(w, h); err != nil {
		return
	}
	var clear core.Color
	if r.built.Environment.SkyKind == sceneformat.SkyColor {
		clear = r.ClearColor(core.RGB(0x000000))
	} else if len(desc.ColorAttachments) > 0 {
		clear = desc.ColorAttachments[0].ClearColor
	}
	// Render the full HDR target without sub-viewport/scissor so SetViewportRect
	// and SetScissorRect apply only once on the final tonemap resolve pass.
	savedVP, savedSC := r.hasViewportRect, r.hasScissorRect
	r.hasViewportRect, r.hasScissorRect = false, false
	func() {
		defer func() {
			r.hasViewportRect, r.hasScissorRect = savedVP, savedSC
		}()
		r.recordScenePass(target, r.bloomPost.RenderPassDesc(clear))
	}()
	src, err := r.bloomPost.ApplyBloom(target, nil)
	if err != nil {
		return
	}
	if r.bloomPost.HasAutoExposure() && r.frameEyeIndex <= 1 {
		dt := r.autoExpDT
		r.autoExpDT = 0
		if dt > 0 {
			err = r.bloomPost.ApplyAutoExposure(target, src, dt)
		} else {
			err = r.bloomPost.ConvergeAutoExposure(target, src)
		}
		if err != nil {
			return
		}
	}
	if pass := target.BeginRenderPass(outDesc); pass != nil {
		if r.applyPassViewportAndScissor(pass, desc) {
			_ = r.bloomPost.ResolveTexture(pass, src)
		}
		pass.End()
	}
}

func (r *Renderer) recordScenePass(target render3d.ShadowPassTarget, desc gpu.RenderPassDesc) {
	overrideActive := r.activeOverrideMaterial() != nil
	if r.fogVols.activeCount() > 0 && !overrideActive {
		r.recordSceneWithFogVolumes(target, desc)
		return
	}

	capturing := r.frameCapture != nil && r.frameCapture.Armed()
	if capturing {
		w, h := r.effectiveViewport()
		r.frameCapture.BeginFrame(int(w), int(h))
	}
	if !overrideActive {
		r.RecordShadows(target)
		if r.HasPlanarReflections() {
			_ = r.RecordPlanarReflections(target, colorClear(desc), nil)
		}
	}
	snapshot := false
	if !overrideActive && r.HasTransmission() && r.shading == ShadingLit {
		if snapshotSource(desc) != nil {
			snapshot = true
		} else {
			_ = r.RecordTransmissionBackground(target, colorClear(desc), nil)
		}
	}
	if !r.gpuTimer.Supported() && !capturing && !snapshot {
		pass := target.BeginRenderPass(desc)
		if pass == nil {
			return
		}
		if r.applyPassViewportAndScissor(pass, desc) {
			r.DrawSky(pass)
			r.Draw(pass)
		}
		pass.End()
		return
	}

	r.passColors = append(r.passColors[:0], desc.ColorAttachments...)
	var depthCopy gpu.DepthStencilAttachment
	hasDepth := desc.DepthStencil != nil
	if hasDepth {
		depthCopy = *desc.DepthStencil
	}

	var readTex *gpu.Texture
	if len(desc.ColorAttachments) > 0 {
		readTex = desc.ColorAttachments[0].Texture
		if desc.ColorAttachments[0].ResolveTarget != nil {
			readTex = desc.ColorAttachments[0].ResolveTarget
		}
	}
	vpW, vpH := r.effectiveViewport()

	// keepDepth is set on every pass a later pass follows, which loads its color and depth, so both are stored even when desc discards them (an MSAA attachment's samples, for one); the last pass stores them as desc asks.
	makeDesc := func(label string, preserve, keepDepth bool) gpu.RenderPassDesc {
		d := desc
		d.Label = label
		d.TimingLabel = label
		if r.gpuTimer.Supported() {
			d.TimestampQuery = r.gpuTimer.Pass(label)
		}
		if len(r.passColors) > 0 {
			for i := range r.passColors {
				if preserve {
					r.passColors[i].LoadOp = gpu.LoadLoad
				}
				if keepDepth {
					r.passColors[i].StoreOp = gpu.StoreStore
				} else {
					r.passColors[i].StoreOp = desc.ColorAttachments[i].StoreOp
				}
			}
			d.ColorAttachments = r.passColors
		}
		if hasDepth {
			if preserve {
				depthCopy.DepthLoadOp = gpu.LoadLoad
				depthCopy.StencilLoadOp = gpu.LoadLoad
			}
			if keepDepth {
				depthCopy.DepthStoreOp = gpu.StoreStore
			} else if desc.DepthStencil != nil {
				depthCopy.DepthStoreOp = desc.DepthStencil.DepthStoreOp
			}
			d.DepthStencil = &depthCopy
		}
		return d
	}

	passTargetMeta := func(label string, preserve bool) render3d.CapturedTarget {
		loadC := "clear"
		if preserve {
			loadC = "load"
		}
		depthFmt := ""
		if hasDepth {
			depthFmt = r.opts.DepthFormat.String()
			if depthFmt == "" || depthFmt == "undefined" {
				depthFmt = gpu.FormatDepth24Plus.String()
			}
		}
		colorFmt := r.opts.ColorFormat.String()
		if colorFmt == "" || colorFmt == "undefined" {
			colorFmt = gpu.FormatRGBA8Unorm.String()
		}
		return render3d.CapturedTarget{
			Label:       label,
			Width:       int(vpW),
			Height:      int(vpH),
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			SampleCount: r.opts.SampleCount,
			LoadColor:   loadC,
			LoadDepth:   loadC,
		}
	}

	preserve := false
	hasTransparent := len(r.plan.Transparent) > 0 || (!overrideActive && (r.hasContactShadows() || r.hasTransparentFoliage() || r.hasParticles() || r.hasBillboards() || r.hasVisibleTransparentLines() || r.hasVisibleTransparentPointClouds()))
	if r.HasSky() && !overrideActive {
		if pass := target.BeginRenderPass(makeDesc("sky", preserve, true)); pass != nil {
			if capturing {
				r.frameCapture.BeginPass("sky", "sky", passTargetMeta("sky", preserve), readTex, false)
			}
			if r.applyPassViewportAndScissor(pass, desc) {
				r.DrawSky(pass)
			}
			pass.End()
			if capturing {
				r.frameCapture.EndPass()
			}
			preserve = true
		}
	}
	if pass := target.BeginRenderPass(makeDesc("opaque", preserve, hasTransparent)); pass != nil {
		if capturing {
			r.frameCapture.BeginPass("opaque", "opaque", passTargetMeta("opaque", preserve), readTex, false)
		}
		if r.applyPassViewportAndScissor(pass, desc) {
			r.DrawOpaque(pass)
			if !overrideActive && r.HasPlanarReflections() {
				r.DrawPlanarReflections(pass)
			}
		}
		pass.End()
		if capturing {
			r.frameCapture.EndPass()
		}
		preserve = true
	}
	if snapshot {
		r.snapshotTransmissionLayers(func() *gpu.Texture { return r.copyOpaqueSnapshot(target, desc) }, func(draw func(*gpu.RenderPass)) {
			pass := target.BeginRenderPass(makeDesc("transmissive", preserve, true))
			if pass == nil {
				return
			}
			if capturing {
				r.frameCapture.BeginPass("transmissive", "transparent", passTargetMeta("transmissive", preserve), readTex, false)
			}
			if r.applyPassViewportAndScissor(pass, desc) {
				draw(pass)
			}
			pass.End()
			if capturing {
				r.frameCapture.EndPass()
			}
		})
	}
	if hasTransparent {
		if pass := target.BeginRenderPass(makeDesc("transparent", preserve, false)); pass != nil {
			if capturing {
				r.frameCapture.BeginPass("transparent", "transparent", passTargetMeta("transparent", preserve), readTex, false)
			}
			if r.applyPassViewportAndScissor(pass, desc) {
				_ = r.DrawTransmissive(pass, nil)
				r.DrawTransparent(pass)
			}
			pass.End()
			if capturing {
				r.frameCapture.EndPass()
			}
		}
	}
}

// CaptureFrame renders the already-prepared scene pass by pass into desc,
// submitting after each pass so every pass target thumbnail (shadows, sky,
// opaque, transparent) reflects the exact output immediately after that pass
// ran, while honoring opts.MaxDraws ("draw up to here" scrubbing).
func (r *Renderer) CaptureFrame(desc gpu.RenderPassDesc, width, height int, opts render3d.FrameCaptureOptions) (*render3d.CapturedFrame, error) {
	if r == nil || r.dev == nil || r.cam == nil {
		return nil, errors.New("scenemodel: CaptureFrame requires a live prepared renderer")
	}
	if !render3d.FrameCaptureEnabled() {
		return nil, nil
	}
	if err := r.trySyncDirtyParticles(); err != nil {
		return nil, err
	}
	if err := r.syncOverrideMaterial(); err != nil {
		return nil, err
	}
	if width <= 0 || height <= 0 {
		vpW, vpH := r.effectiveViewport()
		width, height = int(vpW), int(vpH)
	}
	fc := render3d.NewFrameCapture()
	fc.Arm(opts)
	fc.BeginFrame(width, height)

	prevCapture := r.frameCapture
	r.frameCapture = fc
	defer func() { r.frameCapture = prevCapture }()

	overrideActive := r.activeOverrideMaterial() != nil

	// Submit shadow passes first and capture their depth targets.
	if !overrideActive && r.shading == ShadingLit && (r.dirShadowActive || r.spotShadowActive || r.ptShadowActive) {
		enc := r.dev.BeginEncoder()
		r.RecordShadows(enc)
		r.dev.Submit(enc.Finish())
		// Capture depth target thumbnails immediately after shadow submit.
		passIdx := 0
		if r.dirShadowActive && r.dirShadow != nil {
			fc.CapturePassTarget(r.dev, passIdx, r.dirShadow.DepthTexture(), true)
			passIdx++
		}
		if r.dirShadowActive && r.csm != nil {
			for range r.csm.CascadeCount() {
				fc.CapturePassTarget(r.dev, passIdx, r.csm.DepthTexture(), true)
				passIdx++
			}
		}
		if r.dirShadowActive && r.vsmShadow != nil {
			fc.CapturePassTarget(r.dev, passIdx, r.vsmShadow.DepthTexture(), true)
			passIdx++
		}
		if r.dirShadowActive && r.transShadow != nil {
			fc.CapturePassTarget(r.dev, passIdx, r.transShadow.Texture(), false)
			passIdx++
		}
		if r.spotShadowActive && r.spotShadow != nil {
			for range r.spotShadowTileCount {
				fc.CapturePassTarget(r.dev, passIdx, r.spotShadow.DepthTexture(), true)
				passIdx++
			}
		}
		if r.ptShadowActive && r.pointShadow != nil {
			for range r.ptShadowTileCount * render3d.PointShadowFaceCount {
				fc.CapturePassTarget(r.dev, passIdx, r.pointShadow.DepthTexture(), true)
				passIdx++
			}
		}
	}

	var readTex *gpu.Texture
	if len(desc.ColorAttachments) > 0 {
		readTex = desc.ColorAttachments[0].Texture
		if desc.ColorAttachments[0].ResolveTarget != nil {
			readTex = desc.ColorAttachments[0].ResolveTarget
		}
	}

	r.passColors = append(r.passColors[:0], desc.ColorAttachments...)
	var depthCopy gpu.DepthStencilAttachment
	hasDepth := desc.DepthStencil != nil
	if hasDepth {
		depthCopy = *desc.DepthStencil
	}

	runPass := func(label, kind string, preserve, keepDepth bool, drawFn func(*gpu.RenderPass)) {
		d := desc
		d.Label = label
		if len(r.passColors) > 0 {
			if preserve {
				for i := range r.passColors {
					r.passColors[i].LoadOp = gpu.LoadLoad
				}
			}
			d.ColorAttachments = r.passColors
		}
		if hasDepth {
			if preserve {
				depthCopy.DepthLoadOp = gpu.LoadLoad
				depthCopy.StencilLoadOp = gpu.LoadLoad
			}
			if keepDepth {
				depthCopy.DepthStoreOp = gpu.StoreStore
			} else if desc.DepthStencil != nil {
				depthCopy.DepthStoreOp = desc.DepthStencil.DepthStoreOp
			}
			d.DepthStencil = &depthCopy
		}
		loadC := "clear"
		if preserve {
			loadC = "load"
		}
		colorFmt := r.opts.ColorFormat.String()
		if colorFmt == "" || colorFmt == "undefined" {
			colorFmt = gpu.FormatRGBA8Unorm.String()
		}
		depthFmt := ""
		if hasDepth {
			depthFmt = r.opts.DepthFormat.String()
			if depthFmt == "" || depthFmt == "undefined" {
				depthFmt = gpu.FormatDepth24Plus.String()
			}
		}
		enc := r.dev.BeginEncoder()
		passIdx := fc.BeginPass(label, kind, render3d.CapturedTarget{
			Label:       label,
			Width:       width,
			Height:      height,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			SampleCount: r.opts.SampleCount,
			LoadColor:   loadC,
			LoadDepth:   loadC,
		}, readTex, false)
		if pass := enc.BeginRenderPass(d); pass != nil {
			if r.applyPassViewportAndScissor(pass, desc) {
				drawFn(pass)
			}
			pass.End()
		}
		fc.EndPass()
		r.dev.Submit(enc.Finish())
		fc.CapturePassTarget(r.dev, passIdx, readTex, false)
	}

	preserve := false
	hasTransparent := len(r.plan.Transparent) > 0 || (!overrideActive && (r.hasContactShadows() || r.hasTransparentFoliage() || r.hasParticles() || r.hasBillboards() || r.hasVisibleTransparentLines() || r.hasVisibleTransparentPointClouds()))
	if r.HasSky() && !overrideActive {
		runPass("sky", "sky", preserve, true, r.DrawSky)
		preserve = true
	}
	if !overrideActive && r.HasPlanarReflections() {
		enc := r.dev.BeginEncoder()
		_ = r.RecordPlanarReflections(enc, colorClear(desc), nil)
		r.dev.Submit(enc.Finish())
	}
	runPass("opaque", "opaque", preserve, hasTransparent, func(pass *gpu.RenderPass) {
		r.DrawOpaque(pass)
		if !overrideActive && r.HasPlanarReflections() {
			r.DrawPlanarReflections(pass)
		}
	})
	preserve = true
	if !overrideActive && r.HasTransmission() && r.shading == ShadingLit {
		if !r.snapshotTransmissionLayers(func() *gpu.Texture {
			enc := r.dev.BeginEncoder()
			defer func() { r.dev.Submit(enc.Finish()) }()
			return r.copyOpaqueSnapshot(enc, desc)
		}, func(draw func(*gpu.RenderPass)) { runPass("transmissive", "transparent", preserve, true, draw) }) {
			enc := r.dev.BeginEncoder()
			_ = r.RecordTransmissionBackground(enc, colorClear(desc), nil)
			r.dev.Submit(enc.Finish())
		}
	}
	if hasTransparent {
		runPass("transparent", "transparent", preserve, false, func(pass *gpu.RenderPass) {
			_ = r.DrawTransmissive(pass, nil)
			r.DrawTransparent(pass)
		})
	}

	if r.gpuTimer != nil {
		fc.SetPassTimings(r.gpuTimer.Last())
	}
	fc.FinishFrame(r.dev)
	return fc.Last(), nil
}

// Close releases every GPU resource of r now instead of when its scope is disposed. It is safe to call on nil and more than once; after it, Prepare returns an error and Draw records nothing.
func (r *Renderer) Close() error {
	if r == nil {
		return nil
	}
	r.closed = true
	r.framePrepared = false
	r.overrideMat = nil
	r.lastPreparedOverride = false
	r.hasViewportRect = false
	r.hasScissorRect = false
	var err error
	err = errors.Join(err, r.closePlanarReflections())
	err = errors.Join(err, r.closeTerrains())
	for slot := range r.handles {
		if r.handles[slot].alive {
			r.releaseHandle(uint32(slot))
		}
	}
	for _, sm := range r.meshes {
		if sm != nil {
			if sm.upload != nil {
				sm.upload.Cancel()
				sm.upload = nil
			}
			if sm.colored != nil {
				err = errors.Join(err, sm.colored.Close())
				sm.colored = nil
			}
			if sm.morph != nil {
				err = errors.Join(err, sm.morph.Close())
				sm.morph = nil
				sm.gpu = nil
			} else if sm.gpu != nil {
				err = errors.Join(err, sm.gpu.Close())
				sm.gpu = nil
			}
			if sm.tangents != nil {
				err = errors.Join(err, sm.tangents.Close())
				sm.tangents = nil
			}
			for _, vi := range sm.vertexInputs {
				err = errors.Join(err, vi.gpu.Close())
			}
			sm.vertexInputs = nil
			if sm.outlineUpload != nil {
				sm.outlineUpload.Cancel()
				sm.outlineUpload = nil
			}
			if sm.outlineGPU != nil {
				err = errors.Join(err, sm.outlineGPU.Close())
				sm.outlineGPU = nil
			}
		}
	}
	for _, p := range r.lmPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.lmColoredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	err = errors.Join(err, r.closeLightmapRuntime())
	if r.lmFallbackTex != nil {
		err = errors.Join(err, r.lmFallbackTex.Close())
	}
	if r.lmDefaultSamp != nil {
		err = errors.Join(err, r.lmDefaultSamp.Close())
	}
	if r.lmDecalLayout != nil {
		err = errors.Join(err, r.lmDecalLayout.Close())
		r.lmDecalLayout = nil
	}
	if r.lmLayout != nil {
		err = errors.Join(err, r.lmLayout.Close())
	}
	if r.lmMatDefaults != nil {
		err = errors.Join(err, r.lmMatDefaults.Close())
	}
	if r.lmLightBuf != nil {
		err = errors.Join(err, r.lmLightBuf.Close())
	}
	if r.decalRenderer != nil {
		err = errors.Join(err, r.decalRenderer.Close())
		r.decalRenderer = nil
	}
	if r.decalAtlas != nil {
		err = errors.Join(err, r.decalAtlas.Close())
		r.decalAtlas = nil
	}
	err = errors.Join(err, r.closeParticles())
	err = errors.Join(err, r.closeBillboards())
	err = errors.Join(err, r.closeLines())
	err = errors.Join(err, r.closePointClouds())
	err = errors.Join(err, r.closeBatchInstancing())
	err = errors.Join(err, r.closePerMaterialShading())
	err = errors.Join(err, r.closeSurfaceMaps())
	err = errors.Join(err, r.closeClip())
	for _, sm := range r.materials {
		if sm != nil {
			if sm.group != nil {
				err = errors.Join(err, sm.group.Close())
				sm.group = nil
			}
			if sm.featureGroup != nil {
				err = errors.Join(err, sm.featureGroup.Close())
				sm.featureGroup = nil
			}
			if sm.featureNormalGroup != nil {
				err = errors.Join(err, sm.featureNormalGroup.Close())
				sm.featureNormalGroup = nil
			}
			if sm.featureBuf != nil {
				err = errors.Join(err, sm.featureBuf.Close())
				sm.featureBuf = nil
			}
			if lm := sm.lobeMaps; lm != nil {
				err = errors.Join(err, lm.tex.Close())
				sm.lobeMaps = nil
			}
			if sm.clearcoatGroup != nil {
				err = errors.Join(err, sm.clearcoatGroup.Close())
				sm.clearcoatGroup = nil
			}
			if sm.clearcoatNormalGroup != nil {
				err = errors.Join(err, sm.clearcoatNormalGroup.Close())
				sm.clearcoatNormalGroup = nil
			}
			if cm := sm.clearcoatMaps; cm != nil {
				if cm.tex != nil {
					err = errors.Join(err, cm.tex.Close())
				}
				if cm.params != nil {
					err = errors.Join(err, cm.params.Close())
				}
				sm.clearcoatMaps = nil
			}
			if sm.outlineGroup != nil {
				err = errors.Join(err, sm.outlineGroup.Close())
				sm.outlineGroup = nil
			}
			if sm.outlineBuf != nil {
				err = errors.Join(err, sm.outlineBuf.Close())
				sm.outlineBuf = nil
			}
			if sm.roughGroup != nil {
				err = errors.Join(err, sm.roughGroup.Close())
				sm.roughGroup = nil
			}
			if sm.normal != nil {
				if sm.normal.group != nil {
					err = errors.Join(err, sm.normal.group.Close())
					sm.normal.group = nil
				}
				if sm.normal.params != nil {
					err = errors.Join(err, sm.normal.params.Close())
					sm.normal.params = nil
				}
				sm.normal = nil
			}
			_, closeErr := sm.closeCustomMaterials()
			err = errors.Join(err, closeErr, sm.closeNodeMaterials())
		}
	}
	err = errors.Join(err, r.closeCustomDecals())
	for _, st := range r.textures {
		if st != nil {
			if st.upload != nil {
				st.upload.Cancel()
				st.upload = nil
			}
			if st.gpu != nil {
				err = errors.Join(err, st.gpu.Close())
				st.gpu = nil
			}
		}
	}
	for _, ss := range r.samplers {
		if ss != nil && ss.gpu != nil {
			err = errors.Join(err, ss.gpu.Close())
			ss.gpu = nil
		}
	}
	if r.white != nil {
		err = errors.Join(err, r.white.Close())
	}
	if r.defaultSampler != nil {
		err = errors.Join(err, r.defaultSampler.Close())
	}
	for _, set := range r.pipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for _, p := range r.blendPipes {
		err = errors.Join(err, p.Close())
	}
	r.blendPipes, r.blendDescs = nil, nil
	err = errors.Join(err, r.renderState.close())
	for _, set := range r.coloredPipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for _, set := range r.toonPipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	err = errors.Join(err, r.closeGPUSkinResources())
	err = errors.Join(err, r.closeMToonResources())
	for _, set := range [16]*[litPipelineIDs]*gpu.Pipeline{&r.featurePipes, &r.featureColoredPipes, &r.featureNormalPipes, &r.featureNormalColoredPipes, &r.featureLobePipes[0], &r.featureLobePipes[1], &r.featureLobePipes[2], &r.featureLobePipes[3], &r.featureLobePipes[4], &r.featureLobePipes[5], &r.featureLobePipes[6], &r.featureLobePipes[7], &r.clearcoatPipes[0], &r.clearcoatPipes[1], &r.clearcoatPipes[2], &r.clearcoatPipes[3]} {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for _, set := range r.outlinePipes {
		for _, p := range set {
			if p != nil {
				err = errors.Join(err, p.Close())
			}
		}
	}
	for _, p := range []*gpu.Pipeline{r.skyPipe, r.terrainDepthPipe} {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.depthPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.depthMaskPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.depthColoredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.depthColoredMaskPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.foliageDepthPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.foliageDepthMaskPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, bg := range []*gpu.BindGroup{r.skyGroup, r.sceneGroupWhite, r.sceneGroupAO, r.sceneCasterGroup, r.outlineEnvGroup} {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	for _, p := range r.normalPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.normalColoredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range r.transPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, p := range []*gpu.Pipeline{r.transCopyPipe} {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	for _, bg := range []*gpu.BindGroup{r.transCopyGroup} {
		if bg != nil {
			err = errors.Join(err, bg.Close())
		}
	}
	if r.transCopySamp != nil {
		err = errors.Join(err, r.transCopySamp.Close())
	}
	if r.transSnapshot != nil {
		err = errors.Join(err, r.transSnapshot.Close())
	}
	if r.transPrepass != nil {
		err = errors.Join(err, r.transPrepass.Close())
	}
	err = errors.Join(err, r.releaseTransmissionLayers())
	if r.transBG != nil {
		err = errors.Join(err, r.transBG.Close())
	}
	if r.ssaoPass != nil {
		err = errors.Join(err, r.ssaoPass.Close())
	}
	for _, t := range []*gpu.Texture{r.ssaoDepthTex, r.ssaoWhiteTex} {
		if t != nil {
			err = errors.Join(err, t.Close())
		}
	}
	if r.ssaoSampler != nil {
		err = errors.Join(err, r.ssaoSampler.Close())
	}
	for _, l := range []*gpu.BindGroupLayout{r.drawLayout, r.transDrawLayout, r.transCopyLayout, r.texLayout, r.featureTexLayout, r.normalTexLayout, r.featureNormalTexLayout, r.featureLobeTexLayout, r.featureLobeNormalTexLayout, r.clearcoatTexLayout, r.clearcoatNormalTexLayout, r.sceneLayout, r.skyLayout, r.outlineEnvLayout, r.outlineMatLayout} {
		if l != nil {
			err = errors.Join(err, l.Close())
		}
	}
	for _, b := range []*gpu.Buffer{r.fogBuf, r.envBuf, r.outlineViewportBuf, r.dirShadowBuf, r.csmDummyBuf, r.spotShadowBuf, r.ptShadowBuf, r.skyUniform} {
		if b != nil {
			err = errors.Join(err, b.Close())
		}
	}
	if r.clustered != nil {
		err = errors.Join(err, r.clustered.Close())
	}
	if len(r.projectorTextures) > 0 {
		closed := make(map[*render3d.GPUTexture]struct{}, len(r.projectorTextures))
		for _, gt := range r.projectorTextures {
			if gt == nil {
				continue
			}
			if _, ok := closed[gt]; ok {
				continue
			}
			closed[gt] = struct{}{}
			err = errors.Join(err, gt.Close())
		}
	}
	for _, c := range r.probeCubes {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	for _, c := range []*render3d.GPUCubemap{r.skyCube, r.iblCube, r.dummyCube} {
		if c != nil {
			err = errors.Join(err, c.Close())
		}
	}
	if r.dirShadow != nil {
		err = errors.Join(err, r.dirShadow.Close())
	}
	if r.csm != nil {
		err = errors.Join(err, r.csm.Close())
	}
	if r.vsmShadow != nil {
		err = errors.Join(err, r.vsmShadow.Close())
	}
	if r.transShadow != nil {
		err = errors.Join(err, r.transShadow.Close())
	}
	if r.spotShadow != nil {
		err = errors.Join(err, r.spotShadow.Close())
	}
	if r.pointShadow != nil {
		err = errors.Join(err, r.pointShadow.Close())
	}
	if r.dummyDepth != nil {
		err = errors.Join(err, r.dummyDepth.Close())
	}
	if r.shadowSampler != nil {
		err = errors.Join(err, r.shadowSampler.Close())
	}
	if r.frame != nil {
		err = errors.Join(err, r.frame.Close())
	}
	if r.cam != nil {
		err = errors.Join(err, r.cam.Close())
	}
	if r.bloomPost != nil {
		err = errors.Join(err, r.bloomPost.Close())
	}
	err = errors.Join(err, r.fogVols.close())
	err = errors.Join(err, r.ssr.close())
	err = errors.Join(err, r.closeSkyPMREM())
	*r = Renderer{closed: true}
	return err
}

// ApplyScreenEffects applies the scene's screen-effect chain to a display-referred frame the caller read back: a frame this renderer drew into an sRGB target, or the target a PostTarget resolved into. It does not apply to the linear HDR color a LinearOutput renderer writes. A nil or closed renderer, a nil or empty frame, or a scene without screen effects returns frame unchanged.
func (r *Renderer) ApplyScreenEffects(frame *image.RGBA) (*image.RGBA, error) {
	if r == nil || r.closed {
		return frame, nil
	}
	return r.built.ApplyScreenEffects(frame)
}

package scenemodel

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// A custom WGSL shader lights its surface with the scene by calling the scene include's functions: scene_light_pbr, scene_lighting and scene_fog light it as the built-in PBR material is lit, scene_output writes a linear color in the form the target needs (as the built-in parts write theirs, except that it leaves the encoding to an sRGB-format target, which the built-in lit shader encodes for again), and scene_output_linear and scene_srgb_to_linear help a shader that encodes itself. Only a shader whose source calls one of them is changed: it compiles with the scene bind group, the one the built-in lit parts bind at render3d.LightGroup, at customSceneGroup (the group render3d.CustomShaderDesc leaves to the caller as ExtraLayout), and with the include as its Prelude. Such a shader takes the scene's lit decals from that group too, so on a renderer with lit decals its scene_decals reads them there rather than at customDecalGroup.
const customSceneGroup = 3

// Bits of SceneEnvUniform.viewport.z, which tell the scene include how the current target wants its color written.
const (
	// sceneOutputToneMap applies exposure and the tone mapping operator.
	sceneOutputToneMap = 1
	// sceneOutputSRGB encodes the result to sRGB in the shader, as a target whose format is not sRGB needs.
	sceneOutputSRGB = 2
	// sceneOutputUnlit marks a shading without lighting (ShadingUnlit): the include returns the base color unlit and unfogged and applies no decals.
	sceneOutputUnlit = 4
)

// sceneOutputFlags returns the sceneOutput bits for shading s: in ShadingLit tone mapping and, unless the target format is sRGB, sRGB encoding, or neither under LinearOutput (as with environment.glow), whose post pass tone-maps; in the other shadings sceneOutputUnlit and the sRGB encoding the built-in unlit parts apply, which do not tone-map.
func (r *Renderer) sceneOutputFlags(s Shading) uint32 {
	srgbTarget := r.colorFormatFor(s).IsSRGB()
	var flags uint32
	switch {
	case s != ShadingLit:
		flags = sceneOutputUnlit
	case r.opts.LinearOutput:
		return 0
	default:
		flags = sceneOutputToneMap
	}
	if !srgbTarget {
		flags |= sceneOutputSRGB
	}
	return flags
}

// sceneUnlitWGSL is true in the scene include when the current shading does not light (sceneOutputUnlit).
var sceneUnlitWGSL = fmt.Sprintf("((u32(scene_env.viewport.z) & %du) != 0u)", sceneOutputUnlit)

// customSceneFuncsWGSL are the scene include's functions. scene_lighting shades as the built-in lit part does without a clearcoat, whose clearcoat shading functions fall back to the ones it calls. frag_coord is the fragment's @builtin(position) and visibility the PBRDrawUniform field a custom shader declares at render3d.PBRDrawGroup, whose x is the part's render layer the lights' masks test.
var customSceneFuncsWGSL = fmt.Sprintf(`
fn scene_srgb_to_linear(c: vec3<f32>) -> vec3<f32> {
	return select(pow((c + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4)), c / 12.92, c <= vec3<f32>(0.04045));
}

fn scene_lighting(world_pos: vec3<f32>, n: vec3<f32>, base_rgb: vec3<f32>, metallic: f32, roughness: f32, frag_coord: vec4<f32>, visibility: vec4<u32>) -> vec3<f32> {
	if %[1]s {
		return base_rgb;
	}
	let view_dir = normalize(camera.eye.xyz - world_pos * camera.eye.w);
	var dir_vis: f32 = 1.0;
	if (scene_env.params.z > 0.5) {
		dir_vis = scene_dir_shadow(world_pos, n);
	}
	var pt_vis: f32 = 1.0;
	if (scene_env.params.w > 0.5) {
		pt_vis = sample_point_shadow(world_pos, n);
	}
	var spot_vis = vec4<f32>(1.0, 1.0, 1.0, 1.0);
	if (scene_env.extra.x > 0.5) {
		spot_vis = sample_spot_shadow_atlas(world_pos, n);
	}
	let ao = textureSampleLevel(ssao_tex, ssao_samp, frag_coord.xy * scene_env.viewport.xy, 0.0).r;
	var lit = shade_pbr_clustered_layered_spots_ao(world_pos, n, view_dir, base_rgb, metallic, roughness, dir_vis, pt_vis, spot_vis, frag_coord, visibility.x, ao);
	if (probe_ibl.params.x > 0.0) {
		lit = lit + evaluate_probe_ibl(world_pos, n, view_dir, base_rgb, metallic, roughness, ao);
	}
	return lit;
}

fn scene_fog(rgb: vec3<f32>, world_pos: vec3<f32>) -> vec3<f32> {
	if %[1]s {
		return rgb;
	}
	return apply_fog(rgb, fog_camera_pos(world_pos), world_pos, fog);
}

fn scene_light_pbr(world_pos: vec3<f32>, n: vec3<f32>, base_rgb: vec3<f32>, metallic: f32, roughness: f32, frag_coord: vec4<f32>, visibility: vec4<u32>) -> vec3<f32> {
	return scene_fog(scene_lighting(world_pos, n, base_rgb, metallic, roughness, frag_coord, visibility), world_pos);
}

// The main light is the key light of the built-in cel shading: the first directional light, or the first that casts shadows when any does, unless its mask leaves out the part's render layer. Without lighting it is absent and scene_ambient is white, so base * (ambient + light) stays the base color, as scene_lighting returns it.
fn scene_has_main_light(visibility: vec4<u32>) -> bool {
	return !%[1]s && lights.counts.x > 0u && light_mask_matches(light_mask_u32(lights.dir_masks, 0u), visibility.x);
}

fn scene_main_light_dir(visibility: vec4<u32>) -> vec3<f32> {
	return select(vec3<f32>(0.0, 0.0, 0.0), lights.directional[0].to_light.xyz, scene_has_main_light(visibility));
}

fn scene_main_light_color(visibility: vec4<u32>) -> vec3<f32> {
	return select(vec3<f32>(0.0, 0.0, 0.0), lights.directional[0].color.xyz, scene_has_main_light(visibility));
}

fn scene_main_light_visibility(world_pos: vec3<f32>, n: vec3<f32>) -> f32 {
	if (%[1]s || scene_env.params.z <= 0.5) {
		return 1.0;
	}
	return scene_dir_shadow(world_pos, n);
}

fn scene_ambient(n: vec3<f32>, frag_coord: vec4<f32>) -> vec3<f32> {
	if %[1]s {
		return vec3<f32>(1.0, 1.0, 1.0);
	}
	var ambient = lights.ambient.xyz + hemisphere_fill(n);
	if (probe_ibl.params.x > 0.0) {
		ambient = ambient + evaluate_probe_irradiance_sh(n) * (0.31830989 * probe_ibl.params.x);
	}
	return ambient * textureSampleLevel(ssao_tex, ssao_samp, frag_coord.xy * scene_env.viewport.xy, 0.0).r;
}

fn scene_output_linear() -> bool {
	return (u32(scene_env.viewport.z) & %[2]du) == 0u;
}

fn scene_output(rgb: vec3<f32>) -> vec4<f32> {
	let flags = u32(scene_env.viewport.z);
	var c = rgb;
	if ((flags & %[3]du) != 0u) {
		c = scene_tonemap_display(c, scene_env.params.x, scene_env.params.y);
	}
	if ((flags & %[2]du) != 0u) {
		c = linear_to_srgb(c);
	}
	return vec4<f32>(c, 1.0);
}
`, sceneUnlitWGSL, sceneOutputSRGB, sceneOutputToneMap)

// wgslCallsSceneInclude matches a call of one of the scene include's functions in comment-stripped WGSL source.
var wgslCallsSceneInclude = regexp.MustCompile(`\bscene_(light_pbr|lighting|main_light_dir|main_light_color|main_light_visibility|ambient|fog|output|output_linear|srgb_to_linear)\s*\(`)

// customShaderUsesScene reports whether cs is a WGSL shader whose source calls a scene include function outside comments.
func customShaderUsesScene(cs *CustomShader) bool {
	return cs != nil && cs.Language == render3d.ShaderWGSL && wgslCallsSceneInclude.MatchString(stripWGSLComments(cs.Source))
}

// customScenePreludeWGSL returns the scene include for a renderer whose clustered lights use the uniform-buffer fallback when fallback is set: render3d's light, clustered light, fog, probe and shadow declarations and the scene environment as the built-in lit parts declare them, with the scene bind group moved from render3d.LightGroup to customSceneGroup, the tone mapping, and customSceneFuncsWGSL. decals adds the decal declarations, and litDecals makes them read the scene's decals (the environment's decal fields and the atlas, sampled with ssao_samp, and none in a shading without lighting) rather than return the color and normal unchanged.
func customScenePreludeWGSL(fallback, decals, litDecals bool) string {
	local := render3d.ClusteredLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	if fallback {
		local = render3d.ClusteredFallbackLocalBindingsWGSL(render3d.LightGroup, sceneClusterBaseBinding)
	}
	env := sceneEnvDeclWGSL
	decalFuncs := ""
	switch {
	case decals && litDecals:
		const head = "struct SceneEnvUniform {"
		i := strings.Index(env, head)
		end := i + strings.Index(env[i:], "\n}\n")
		env = env[:i] + sceneDecalTypesWGSL + env[i:end] + sceneDecalEnvFieldsWGSL + env[end:]
		decalFuncs = fmt.Sprintf("@group(%d) @binding(%d) var scene_decal_atlas: texture_2d<f32>;\n\n", render3d.LightGroup, sceneDecalAtlasBinding) +
			sceneDecalFuncsWGSL("ssao_samp", fmt.Sprintf("select(scene_env.decal_count.x, 0u, %s)", sceneUnlitWGSL)) + sceneDecalsDrawWGSL
	case decals:
		decalFuncs = customSceneDecalsStubWGSL
	}
	src := "\n" + render3d.LightWGSL + "\n" +
		local + "\n" +
		render3d.FogWGSL + "\n" +
		render3d.FogCameraWGSL + "\n" +
		env + "\n" +
		rebindProbeIBLDrawGroup(render3d.ProbeIBLWGSLForGroup(render3d.PBRDrawGroup)) + "\n" +
		sceneDirShadowWGSL() + "\n" +
		rebindGroup1(render3d.SpotShadowAtlasWGSLForGroup(render3d.LightGroup), 8, 9, 10) + "\n" +
		rebindGroup1(render3d.PointShadowWGSLForGroup(render3d.LightGroup), 11, 12, 13) + "\n" +
		sceneTonemapWGSL + "\n" +
		decalFuncs +
		customSceneFuncsWGSL
	return strings.ReplaceAll(src, fmt.Sprintf("@group(%d)", render3d.LightGroup), fmt.Sprintf("@group(%d)", customSceneGroup))
}

// wgslFnHead matches the head of a top-level WGSL function declaration as render3d and this package write it, the form stripWGSLFunctions removes, and wgslCallee a name followed by an argument list.
var (
	wgslFnHead = regexp.MustCompile(`(?m)^fn (\w+)\(`)
	wgslCallee = regexp.MustCompile(`\b([A-Za-z_]\w*)\s*\(`)
)

// pruneWGSLFunctions removes from prelude every top-level function that source, the shader placed after it, does not call directly or through other prelude functions, so the include stays well under the pinned NSGo's 256 KiB WGSL pipeline source limit (gpu compiles through wgsl.CompilePipeline, whose bound replaced the 64 KiB one of https://github.com/nsgo-dev/nsgo/issues/3308) whatever the shader adds, and compiles faster. A name source only mentions keeps its function, which is harmless.
func pruneWGSLFunctions(prelude, source string) string {
	bodies := map[string]string{}
	var order []string
	for _, m := range wgslFnHead.FindAllStringSubmatchIndex(prelude, -1) {
		name := prelude[m[2]:m[3]]
		end := strings.Index(prelude[m[0]:], "\n}\n")
		if end < 0 {
			continue
		}
		if _, seen := bodies[name]; !seen {
			order = append(order, name)
		}
		bodies[name] += prelude[m[1] : m[0]+end]
	}
	keep := map[string]bool{}
	var visit func(text string)
	visit = func(text string) {
		for _, m := range wgslCallee.FindAllStringSubmatch(text, -1) {
			name := m[1]
			if body, ok := bodies[name]; ok && !keep[name] {
				keep[name] = true
				visit(body)
			}
		}
	}
	visit(stripWGSLComments(source))
	var drop []string
	for _, name := range order {
		if !keep[name] {
			drop = append(drop, name)
		}
	}
	if len(drop) == 0 {
		return prelude
	}
	return stripWGSLFunctions(prelude, drop...)
}

// compactWGSL drops src's comments, indentation, blank lines and the spaces squeezeWGSLLine drops, which NSGo's WGSL pipeline source limit counts (256 KiB in the pinned NSGo, 64 KiB before https://github.com/nsgo-dev/nsgo/issues/3308). It joins nothing across lines, so every declaration keeps its own line.
func compactWGSL(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	for line := range strings.SplitSeq(stripWGSLComments(src), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			squeezeWGSLLine(&b, line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// squeezeWGSLLine writes line to b with each run of spaces and tabs made one space, or none where wgslSpaceDroppable says the tokens either side cannot run together.
func squeezeWGSLLine(b *strings.Builder, line string) {
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c != ' ' && c != '\t' {
			b.WriteByte(c)
			continue
		}
		j := i
		for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
			j++
		}
		// line is trimmed, so a run of blanks has a character on both sides.
		if !wgslSpaceDroppable(line[i-1], line[j]) {
			b.WriteByte(' ')
		}
		i = j - 1
	}
}

// wgslSpaceDroppable reports whether the space between the characters a and b can go: one of them is punctuation that ends or starts a token on its own, and together they do not spell a two-character operator or comment marker. WGSL finds template lists from tokens, not spacing, so < and > count as punctuation too.
func wgslSpaceDroppable(a, b byte) bool {
	const punct = "(){}[],;:=+-*/%&|^!@<>"
	if !strings.ContainsRune(punct, rune(a)) && !strings.ContainsRune(punct, rune(b)) {
		return false
	}
	switch string([]byte{a, b}) {
	case "->", "&&", "||", "==", "!=", "<=", ">=", "<<", ">>", "++", "--", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "//", "/*", "*/":
		return false
	}
	return true
}

// withCustomScene makes desc compile with the scene include when cs calls it, and reports whether it did: the include as desc's Prelude, pruned to the functions cs reaches and compacted, and layout, the scene bind group's, as its ExtraLayout. fallback and litDecals choose the include as customScenePreludeWGSL does, with the decal declarations when cs calls scene_decals.
func withCustomScene(desc *render3d.CustomShaderDesc, cs *CustomShader, layout *gpu.BindGroupLayout, fallback, litDecals bool) bool {
	if !customShaderUsesScene(cs) {
		return false
	}
	desc.Prelude = compactWGSL(pruneWGSLFunctions(customScenePreludeWGSL(fallback, customShaderCallsSceneDecals(cs), litDecals), cs.Source))
	desc.ExtraLayout = layout
	return true
}

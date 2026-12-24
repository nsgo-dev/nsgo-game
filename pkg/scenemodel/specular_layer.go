package scenemodel

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// A part with a specular layer (drawsSpecularLayer) draws with the specular-layer variant of its lobe-mapped feature pipeline: its feature uniform carries render3d.SpecularLayerUniform after the lobe uniform (specularLayerFeatureUniformSize), its lobe map array its specular, iridescence and iridescence thickness maps, and its shader replaces the feature BRDF and image-based light with render3d's specular-layer ones. Every light the feature shader shades (directional, point, spot and clustered local lights, shadowed or not) goes through pbr_brdf_features_lobes, so the variant redefines that function to read the fragment's layer from a private variable fs_main sets, and area lights keep the Fresnel term the IOR gives. Other parts never compile the variant, so their shaders, uniforms and pictures stay as they are.

// specularLayerFeatureUniformSize is the byte size of a specular-layer part's material uniform: the feature uniform (featureUniformSize) followed by render3d.SpecularLayerUniform.
const specularLayerFeatureUniformSize = featureUniformSize + render3d.SpecularLayerUniformSize

// featureUniformBytes returns the byte size of the feature uniform Renderer gives m: specularLayerFeatureUniformSize with a specular layer, featureUniformSize otherwise.
func featureUniformBytes(m *Material) uint64 {
	if drawsSpecularLayer(m) {
		return specularLayerFeatureUniformSize
	}
	return featureUniformSize
}

// specularLayerFeaturesWGSLDecls follow the lobe map declarations: the fragment's specular layer, which the redefined pbr_brdf_features_lobes reads, and the sampling of the layer's maps.
const specularLayerFeaturesWGSLDecls = `
var<private> sm_spec_layer: SpecularLayer;

struct SceneSpecularLayerMaps {
	specular: vec4<f32>,
	film: f32,
	thickness: f32,
}

// sample_specular_layer_maps reads the specular color and factor layer, the iridescence factor and the iridescence thickness, white where the material has no map.
fn sample_specular_layer_maps(uv: vec2<f32>, local_pos: vec3<f32>, local_normal: vec3<f32>) -> SceneSpecularLayerMaps {
	let l = mat_features.spec_layer.params;
	return SceneSpecularLayerMaps(sample_lobe_layer(l.y, uv, local_pos, local_normal), sample_lobe_layer(l.z, uv, local_pos, local_normal).a, sample_lobe_layer(l.w, uv, local_pos, local_normal).a);
}
`

// specularLayerBRDFWGSL redefines pbr_brdf_features_lobes as pbr_brdf_specular_layer with the fragment's layer.
const specularLayerBRDFWGSL = `fn pbr_brdf_features_lobes(
	n: vec3<f32>,
	t_vec: vec3<f32>,
	v: vec3<f32>,
	l: vec3<f32>,
	base_color: vec3<f32>,
	metallic: f32,
	roughness: f32,
	rim_amount: f32,
	rim_tint: f32,
	aniso_strength: f32,
	sheen: vec4<f32>,
	ss_amount: f32,
) -> vec3<f32> {
	return pbr_brdf_specular_layer(n, t_vec, v, l, base_color, metallic, roughness, rim_amount, rim_tint, aniso_strength, sheen, ss_amount, sm_spec_layer);
}
`

// specularLayerFeaturesWGSL turns a lobe-mapped feature shader from lobeMappedFeaturesWGSL into its specular-layer variant, before normalMappedFeaturesWGSL when the part is also normal-mapped: it adds render3d.SpecularLayerUniform to SceneMaterialFeatures, declares render3d.SpecularLayerWGSL in place of pbr_brdf_features_lobes and redefines that function to read the fragment's layer, samples the layer's maps with the lobe maps, resolves the layer (with the part's clearcoat factor and roughness on the geometric normal) before the lights are shaded, and shades image-based light with render3d.ProbeIBLSpecularLayerWGSL.
func specularLayerFeaturesWGSL(src string) (string, error) {
	const (
		structTail = sceneMaterialFeaturesWGSL
		fragment   = "\n@fragment\nfn fs_main("
		sample     = "\tlet lobe_maps = sample_lobe_maps(in.uv, in.local_pos, in.local_normal);\n"
		shade      = "\tvar lit = shade_pbr_clustered_features_lobes_layered_shadows_ao("
		ibl        = "evaluate_probe_ibl_lobes(in.world_pos, n, view_dir, base.rgb, metallic, roughness, ao, lobe_sheen, lobe_subsurface, ss_wrap)"
	)
	for _, s := range []string{structTail, fragment, sample, shade, ibl, render3d.ProbeIBLLobesWGSL} {
		if c := strings.Count(src, s); c != 1 {
			return "", fmt.Errorf("scenemodel: specular-layer feature shader: %q occurs %d times, not once", s, c)
		}
	}
	var err error
	if src, err = replaceWGSLFunction(src, "pbr_brdf_features_lobes", render3d.SpecularLayerWGSL+"\n"+specularLayerBRDFWGSL); err != nil {
		return "", err
	}
	src = strings.Replace(src, structTail, strings.TrimSuffix(sceneMaterialFeaturesWGSL, "}\n")+"\tspec_layer: SpecularLayerUniform,\n}\n", 1)
	src = strings.Replace(src, render3d.ProbeIBLLobesWGSL, render3d.ProbeIBLLobesWGSL+render3d.ProbeIBLSpecularLayerWGSL, 1)
	src = strings.Replace(src, fragment, specularLayerFeaturesWGSLDecls+fragment, 1)
	src = strings.Replace(src, sample, sample+"\tlet spec_maps = sample_specular_layer_maps(in.uv, in.local_pos, in.local_normal);\n", 1)
	src = strings.Replace(src, shade, `	// The layer's Fresnel term replaces the IOR's for every light below; the clear coat keeps the geometric normal.
	let sl = mat_features.spec_layer;
	sm_spec_layer = specular_layer(sl.specular.rgb * spec_maps.specular.rgb, sl.specular.w * spec_maps.specular.a, sl.params.x, sl.film.x * spec_maps.film, sl.film.y, mix(sl.film.z, sl.film.w, spec_maps.thickness), max(dot(n, view_dir), 1e-4), geom_n, pbr_draw.ext_params.x, pbr_draw.ext_params.y);
`+shade, 1)
	return strings.Replace(src, ibl, "evaluate_probe_ibl_specular_layer(in.world_pos, n, view_dir, base.rgb, metallic, roughness, ao, lobe_sheen, lobe_subsurface, ss_wrap, sm_spec_layer)", 1), nil
}

// replaceWGSLFunction replaces the one declaration of WGSL function name in src, from its "fn" to its closing brace at the start of a line, by repl.
func replaceWGSLFunction(src, name, repl string) (string, error) {
	head := "\nfn " + name + "("
	if c := strings.Count(src, head); c != 1 {
		return "", fmt.Errorf("scenemodel: WGSL function %s is declared %d times, not once", name, c)
	}
	start := strings.Index(src, head) + 1
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		return "", fmt.Errorf("scenemodel: WGSL function %s is unterminated", name)
	}
	return src[:start] + repl + src[start+end+len("\n}\n"):], nil
}

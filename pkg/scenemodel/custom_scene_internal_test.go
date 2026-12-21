package scenemodel

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestCustomScenePreludeFitsWGSLLimit checks that the scene include for a shader calling every include function and scene_decals_draw, pruned and compacted, leaves at least 16 KiB of NSGo's 64 KiB WGSL source limit to the shader on every kind of renderer, and that pruning drops the lighting functions a shader calling only scene_output does not reach.
func TestCustomScenePreludeFitsWGSLLimit(t *testing.T) {
	const all = "scene_light_pbr(p, n, c, m, r, f, v); scene_lighting(p, n, c, m, r, f, v); scene_fog(c, p); scene_output(c); scene_output_linear(); scene_srgb_to_linear(c); scene_decals_draw(p, n, c, v);"
	for _, fallback := range []bool{false, true} {
		for _, litDecals := range []bool{false, true} {
			src := pruneWGSLFunctions(customScenePreludeWGSL(fallback, true, litDecals), all)
			if n := len(compactWGSL(src)); n > 48<<10 {
				t.Errorf("fallback=%v litDecals=%v: the include is %d bytes, want at most 48 KiB", fallback, litDecals, n)
			}
			for _, fn := range []string{"scene_light_pbr", "scene_lighting", "scene_output", "scene_decals", "shade_pbr_clustered_layered_spots_ao", "scene_tonemap_display"} {
				if !strings.Contains(src, "\nfn "+fn+"(") {
					t.Errorf("fallback=%v litDecals=%v: the pruned include lacks %s", fallback, litDecals, fn)
				}
			}
		}
	}
	src := pruneWGSLFunctions(customScenePreludeWGSL(false, false, false), "return scene_output(rgb);")
	for _, fn := range []string{"shade_pbr_clustered_layered_spots_ao", "scene_light_pbr", "apply_fog"} {
		if strings.Contains(src, "\nfn "+fn+"(") {
			t.Errorf("the include for a shader calling only scene_output keeps %s", fn)
		}
	}
	if !strings.Contains(src, "\nfn linear_to_srgb(") {
		t.Error("the include for a shader calling only scene_output lacks linear_to_srgb, which scene_output calls")
	}
}

// TestSceneOutputFlags checks what the scene include tells a custom shader about the target, matching the built-in parts drawn into it: lit parts tone-map and encode on an RGBA8 target, tone-map only on an sRGB target, which encodes, and write linear color under LinearOutput; unlit parts encode without tone mapping unless the target encodes.
func TestSceneOutputFlags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		format  gpu.TextureFormat
		linear  bool
		shading Shading
		want    uint32
	}{
		{"lit rgba8", gpu.FormatRGBA8Unorm, false, ShadingLit, sceneOutputToneMap | sceneOutputSRGB},
		{"lit srgb", gpu.FormatRGBA8UnormSRGB, false, ShadingLit, sceneOutputToneMap},
		{"lit linear", gpu.FormatRGBA16Float, true, ShadingLit, 0},
		{"unlit rgba8", gpu.FormatRGBA8Unorm, false, ShadingUnlit, sceneOutputUnlit | sceneOutputSRGB},
		{"unlit srgb", gpu.FormatRGBA8UnormSRGB, false, ShadingUnlit, sceneOutputUnlit},
		{"unlit linear", gpu.FormatRGBA16Float, true, ShadingUnlit, sceneOutputUnlit | sceneOutputSRGB},
	} {
		r := &Renderer{opts: RendererOptions{ColorFormat: tc.format, LinearOutput: tc.linear}}
		if got := r.sceneOutputFlags(tc.shading); got != tc.want {
			t.Errorf("%s: sceneOutputFlags = %b, want %b", tc.name, got, tc.want)
		}
	}
}

// TestCustomShaderUsesScene checks which sources take the scene include: WGSL calling one of its functions outside comments, never Kage.
func TestCustomShaderUsesScene(t *testing.T) {
	for _, tc := range []struct {
		src  string
		kage bool
		want bool
	}{
		{"return scene_output(rgb);", false, true},
		{"let c = scene_light_pbr (p, n, c, m, r, f, v);", false, true},
		{"if (scene_output_linear()) {}", false, true},
		{"// scene_output(rgb)\n/* scene_light_pbr( */ return rgb;", false, false},
		{"let my_scene_output = 1.0;", false, false},
		{"return scene_output(rgb)", true, false},
	} {
		cs := &CustomShader{Source: tc.src, Language: render3d.ShaderWGSL}
		if tc.kage {
			cs.Language = render3d.ShaderKage
		}
		if got := customShaderUsesScene(cs); got != tc.want {
			t.Errorf("%q (kage=%v): customShaderUsesScene = %v, want %v", tc.src, tc.kage, got, tc.want)
		}
	}
}

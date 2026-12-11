package scenemodel

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

// TestNormalMappedShadersUseNoDerivatives builds the normal-mapped variant of every lit scene shader, checks that it compiles, samples the normal map and reads the vertex tangent, and that it uses no derivative builtin, which is always zero on the software GPU (#3213).
func TestNormalMappedShadersUseNoDerivatives(t *testing.T) {
	litLinear, _, _, _ := sceneShaders(ShadingLit, false, true, false)
	litFallback, _, _, _ := sceneShaders(ShadingLit, true, false, false)
	litFallbackLinear, _, _, _ := sceneShaders(ShadingLit, true, true, false)
	for name, src := range map[string]string{
		"lit":             ShaderWGSL,
		"linear":          litLinear,
		"fallback":        litFallback,
		"fallback linear": litFallbackLinear,
	} {
		got, err := normalMappedWGSL(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{"textureSample(normal_tex, normal_samp, p_uv)", "parallax_occlusion_uv(in.uv, ", "@location(3) tangent: vec4<f32>", "@location(5) world_tangent: vec4<f32>", "normal_map.params.x", "pbr_draw.visibility.y & 131072u"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: normal-mapped shader has no %q", name, want)
			}
		}
		for _, banned := range []string{"dpdx", "dpdy", "fwidth"} {
			if strings.Contains(got, banned) {
				t.Errorf("%s: normal-mapped shader uses %s", name, banned)
			}
		}
		if _, err := gpu.CompileWGSL(got); err != nil {
			t.Errorf("%s: compile: %v", name, err)
		}
	}
	colLit, _, _, _ := sceneShaders(ShadingLit, false, false, true)
	colLinear, _, _, _ := sceneShaders(ShadingLit, false, true, true)
	colFallback, _, _, _ := sceneShaders(ShadingLit, true, false, true)
	colFallbackLinear, _, _, _ := sceneShaders(ShadingLit, true, true, true)
	for name, src := range map[string]string{
		"colored lit":             colLit,
		"colored linear":          colLinear,
		"colored fallback":        colFallback,
		"colored fallback linear": colFallbackLinear,
	} {
		got, err := normalMappedColoredWGSL(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, want := range []string{"textureSample(normal_tex, normal_samp, p_uv)", "parallax_occlusion_uv(in.uv, ", "@location(4) tangent: vec4<f32>", "@location(6) world_tangent: vec4<f32>", "normal_map.params.x", "pbr_draw.visibility.y & 131072u"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: colored normal-mapped shader has no %q", name, want)
			}
		}
		for _, banned := range []string{"dpdx", "dpdy", "fwidth"} {
			if strings.Contains(got, banned) {
				t.Errorf("%s: colored normal-mapped shader uses %s", name, banned)
			}
		}
		if _, err := gpu.CompileWGSL(got); err != nil {
			t.Errorf("%s: compile: %v", name, err)
		}
	}
	unlitSrc, _, _, _ := sceneShaders(ShadingUnlit, false, false, false)
	if _, err := normalMappedWGSL(unlitSrc); err == nil {
		t.Error("the unlit shader has no normal to perturb, yet normalMappedWGSL accepted it")
	}
}

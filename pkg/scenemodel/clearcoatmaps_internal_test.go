package scenemodel

import (
	"fmt"
	"image"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

var wgslDerivativeCall = regexp.MustCompile(`\b(dpdx|dpdy|fwidth)\s*\(`)

// TestClearcoatMappedShadersCompileAndRespectBudgets verifies every clearcoat-mapped
// lit shader variant (with and without normal maps and lit decals) compiles cleanly,
// stays within NSGo's source limit and WebGPU's 16 texture / 16 sampler per-stage
// binding limits, avoids screen-space derivatives, declares all functions before use,
// and routes clearcoat map sampling through parallax-shifted p_uv on normal-mapped variants.
func TestClearcoatMappedShadersCompileAndRespectBudgets(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, colored := range []bool{false, true} {
				for _, normal := range []bool{false, true} {
					name := fmt.Sprintf("fallback=%v linear=%v colored=%v normal=%v", fallback, linear, colored, normal)
					src, _, _, _ := sceneShaders(ShadingLit, fallback, linear, colored)
					src, err := clearcoatMappedWGSL(src, normal)
					if err != nil {
						t.Fatalf("%s: %v", name, err)
					}
					if normal {
						if src, err = applyNormalMapWGSLEdits(src, colored); err != nil {
							t.Fatalf("%s: %v", name, err)
						}
						if !strings.Contains(src, "sample_cc_maps(p_uv, in.local_pos, in.local_normal)") {
							t.Errorf("%s: normal-mapped clearcoat shader did not rewrite clearcoat sampling to p_uv", name)
						}
						if strings.Contains(src, "sample_cc_maps(in.uv, in.local_pos, in.local_normal)") {
							t.Errorf("%s: normal-mapped clearcoat shader still samples clearcoat maps at unshifted in.uv", name)
						}
					}
					wantBinding := fmt.Sprintf("@group(3) @binding(%d) var cc_maps_tex", clearcoatMapBinding(normal))
					if !strings.Contains(src, wantBinding) {
						t.Errorf("%s: missing %q", name, wantBinding)
					}
					decals, err := withSceneDecalsWGSL(src)
					if err != nil {
						t.Fatalf("%s: withSceneDecalsWGSL: %v", name, err)
					}
					for variant, s := range map[string]string{"": src, " with lit decals": decals} {
						if len(s) > litDecalShaderSizeLimit {
							t.Errorf("%s%s: %d bytes, over NSGo's %d", name, variant, len(s), litDecalShaderSizeLimit)
						}
						if _, err := gpu.CompileWGSL(s); err != nil {
							t.Errorf("%s%s: CompileWGSL: %v", name, variant, err)
						}
						tex, samp := len(wgslTextureDecl.FindAllString(s, -1)), len(wgslSamplerDecl.FindAllString(s, -1))
						if tex < 5 || samp < 5 {
							t.Fatalf("%s%s: counted %d textures and %d samplers, fewer than material group's own", name, variant, tex, samp)
						}
						if tex > webGPUStageBindingLimit || samp > webGPUStageBindingLimit {
							t.Errorf("%s%s: %d textures and %d samplers, over WebGPU's %d per stage", name, variant, tex, samp, webGPUStageBindingLimit)
						}
						if calls := wgslLaterCalls(s); len(calls) > 0 {
							t.Errorf("%s%s: calls functions declared later: %s", name, variant, strings.Join(calls, ", "))
						}
						if deriv := wgslDerivativeCall.FindString(stripWGSLComments(s)); deriv != "" {
							t.Errorf("%s%s: unexpected screen-space derivative call %q", name, variant, deriv)
						}
					}
				}
			}
		}
	}
}

// TestClearcoatNormalMapSkippedWhenClearcoatMapsDisabled verifies that materials where
// clearcoat maps are not drawn (Unlit, Toon, Transmission, HasFeatures, custom Shader,
// or zero ClearcoatNormalScale) do not trigger normal-map pipelines or hash unused clearcoatNormalScale.
func TestClearcoatNormalMapSkippedWhenClearcoatMapsDisabled(t *testing.T) {
	tex := &Texture{Name: "cc_norm", Image: image.NewNRGBA(image.Rect(0, 0, 2, 2))}
	base := Material{
		Clearcoat:              1,
		ClearcoatRoughness:     0.1,
		ClearcoatNormalTexture: tex,
		ClearcoatNormalScale:   0.8,
	}
	if !shadesNormalMap(&base) {
		t.Fatal("active clearcoat normal map should enable shadesNormalMap")
	}
	if key := makeMaterialResKey(nil, materialKey{}, 1, &base); key.clearcoatNormalScale == 0 {
		t.Fatal("active clearcoat normal map should hash ClearcoatNormalScale")
	}

	disabledCases := []struct {
		name string
		edit func(m *Material)
	}{
		{"unlit", func(m *Material) { m.Unlit = true }},
		{"toon", func(m *Material) { m.Shading = MaterialToon }},
		{"transmission", func(m *Material) { m.Transmission = 0.5 }},
		{"features_rim", func(m *Material) { m.Rim.Amount = 0.5 }},
		{"features_sheen", func(m *Material) { m.Sheen = render3d.SheenFeature{Color: [3]float32{1, 1, 1}, Roughness: 0.4} }},
		{"custom_shader", func(m *Material) { m.Shader = &CustomShader{Path: "custom.wgsl"} }},
		{"zero_scale", func(m *Material) { m.ClearcoatNormalScale = 0 }},
		{"zero_clearcoat", func(m *Material) { m.Clearcoat = 0 }},
	}
	for _, tc := range disabledCases {
		t.Run(tc.name, func(t *testing.T) {
			m := base
			tc.edit(&m)
			if shadesNormalMap(&m) {
				t.Errorf("shadesNormalMap = true for %s, want false", tc.name)
			}
			if key := makeMaterialResKey(nil, materialKey{}, 1, &m); key.clearcoatNormalScale != 0 {
				t.Errorf("clearcoatNormalScale key = %d for %s, want 0", key.clearcoatNormalScale, tc.name)
			}
		})
	}
}

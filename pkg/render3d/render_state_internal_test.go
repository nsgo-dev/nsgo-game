package render3d

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

// TestLitPBRColoredWGSLMatchesVertexColorRewrite pins the standalone vertex-colored lit PBR module to the text NewLitPBRPipelineWithOptions compiles for VertexColors, so per-material flags such as FlatShading and Dithering cannot reach one and miss the other.
func TestLitPBRColoredWGSLMatchesVertexColorRewrite(t *testing.T) {
	if got, want := LitPBRColoredWGSL, litPBRWithVertexColors(LitPBRWGSL); got != want {
		t.Fatalf("LitPBRColoredWGSL differs from litPBRWithVertexColors(LitPBRWGSL)\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// litPBRModules lists every complete lit PBR WGSL module that shades with a [PBRDrawUniform], split by output encoding. A new lit PBR module belongs here so TestLitPBRModulesHonorRenderStateFlags covers it.
func litPBRModules() (srgb, linear map[string]string) {
	srgb = map[string]string{
		"LitPBRWGSL":                 LitPBRWGSL,
		"LitPBRColoredWGSL":          LitPBRColoredWGSL,
		"LitPBRFogWGSL":              LitPBRFogWGSL,
		"LitPBRIBLWGSL":              LitPBRIBLWGSL,
		"LitPBRProbeIBLWGSL":         LitPBRProbeIBLWGSL,
		"LitPBRSkinnedWGSL":          LitPBRSkinnedWGSL,
		"LitPBRMorphWGSL":            LitPBRMorphWGSL,
		"LitPBRMorphSkinnedWGSL":     LitPBRMorphSkinnedWGSL,
		"LitPBRInstancedMorphWGSL":   LitPBRInstancedMorphWGSL,
		"LitPBRShadowWGSL":           LitPBRShadowWGSL,
		"LitPBRSpotShadowWGSL":       LitPBRSpotShadowWGSL,
		"LitPBRPointShadowWGSL":      LitPBRPointShadowWGSL,
		"LitPBRSpotShadowAtlasWGSL":  LitPBRSpotShadowAtlasWGSL,
		"LitPBRPointShadowAtlasWGSL": LitPBRPointShadowAtlasWGSL,
		"LitPBRVSMShadowWGSL":        LitPBRVSMShadowWGSL,
		"LitPBRCSMWGSL":              LitPBRCSMWGSL,
		"ClusteredLitWGSL":           ClusteredLitWGSL,
		"ClusteredFallbackWGSL":      ClusteredFallbackWGSL,
		"LitPBRScalableSkinnedWGSL":  LitPBRScalableSkinnedWGSL,
		"LitPBRInstancedSkinnedWGSL": LitPBRInstancedSkinnedWGSL,
	}
	linear = map[string]string{
		"litPBRLinearWGSL":                 litPBRLinearWGSL,
		"litPBRFogLinearWGSL":              litPBRFogLinearWGSL,
		"litPBRIBLLinearWGSL":              litPBRIBLLinearWGSL,
		"litPBRProbeIBLLinearWGSL":         litPBRProbeIBLLinearWGSL,
		"litPBRSkinnedLinearWGSL":          litPBRSkinnedLinearWGSL,
		"litPBRMorphLinearWGSL":            litPBRMorphLinearWGSL,
		"litPBRMorphSkinnedLinearWGSL":     litPBRMorphSkinnedLinearWGSL,
		"litPBRInstancedMorphLinearWGSL":   litPBRInstancedMorphLinearWGSL,
		"litPBRShadowLinearWGSL":           litPBRShadowLinearWGSL,
		"litPBRSpotShadowLinearWGSL":       litPBRSpotShadowLinearWGSL,
		"litPBRPointShadowLinearWGSL":      litPBRPointShadowLinearWGSL,
		"litPBRSpotShadowAtlasLinearWGSL":  litPBRSpotShadowAtlasLinearWGSL,
		"litPBRPointShadowAtlasLinearWGSL": litPBRPointShadowAtlasLinearWGSL,
		"litPBRVSMShadowLinearWGSL":        litPBRVSMShadowLinearWGSL,
		"litPBRCSMLinearWGSL":              litPBRCSMLinearWGSL,
		"litPBRScalableSkinnedLinearWGSL":  litPBRScalableSkinnedLinearWGSL,
		"litPBRInstancedSkinnedLinearWGSL": litPBRInstancedSkinnedLinearWGSL,
	}
	return srgb, linear
}

// TestLitPBRModulesHonorRenderStateFlags checks that every lit PBR module branches on DrawFlagFlatShading, that the ones built on the shared preamble light only with its shading normal shade_n (so shadows and image-based lighting follow flat shading too), and that the sRGB ones dither on DrawFlagDithering while the linear ones leave dithering to the HDR resolve.
func TestLitPBRModulesHonorRenderStateFlags(t *testing.T) {
	srgb, linear := litPBRModules()
	check := func(name, src string, wantDither bool) {
		t.Helper()
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Errorf("CompileWGSL(%s): %v", name, err)
		}
		frag := src[strings.Index(src, "\n@fragment\n"):]
		if !strings.Contains(frag, litPBRFlatDerivativesWGSL) || !strings.Contains(frag, "= r3d_flat_normal(") {
			t.Errorf("%s ignores FlatShading", name)
		}
		if strings.Contains(frag, litPBRFragmentNormalWGSL) && strings.Contains(strings.Replace(frag, litPBRFragmentNormalWGSL, "", 1), "in.world_normal") {
			t.Errorf("%s still lights or samples shadows with the interpolated in.world_normal instead of shade_n", name)
		}
		if got := strings.Contains(frag, litPBRDitherWGSL); got != wantDither {
			t.Errorf("%s applies Dithering = %v, want %v", name, got, wantDither)
		}
	}
	for name, src := range srgb {
		check(name, src, true)
	}
	for name, src := range linear {
		check(name, src, false)
	}
}

// TestLitPBRModulesHonorNoFog checks that every fogged lit PBR module applies fog only through litPBRApplyFogWGSL, which skips it under DrawFlagNoFog, and that hooked PBR shaders guard their fog with MaterialFlagNoFog like MaterialFogWGSL.
func TestLitPBRModulesHonorNoFog(t *testing.T) {
	srgb, linear := litPBRModules()
	fogged := 0
	for _, mods := range []map[string]string{srgb, linear} {
		for name, src := range mods {
			frag := src[strings.Index(src, "\n@fragment\n"):]
			calls := strings.Count(frag, "apply_fog(")
			if calls == 0 {
				continue
			}
			fogged++
			if guarded := strings.Count(frag, litPBRApplyFogWGSL); guarded != calls {
				t.Errorf("%s applies fog %d times but only %d through litPBRApplyFogWGSL, so NoFog is ignored", name, calls, guarded)
			}
		}
	}
	if fogged < 6 {
		t.Errorf("found %d fogged lit PBR modules, want at least the fog, scalable-skinned and instanced-skinned sRGB and linear modules", fogged)
	}

	for name, opts := range map[string]HookedPBRCompileOptions{
		"fog buffer": {UseLightRig: true, UseFogBuffer: true},
		"inline fog": {UseLightRig: true, InlineFog: true},
	} {
		c, err := CompileHookedPBRShaders(PBRShaderHooks{}, opts)
		if err != nil {
			t.Fatalf("CompileHookedPBRShaders(%s): %v", name, err)
		}
		calls := strings.Count(c.WGSL, "_r3d_lit = apply_fog(")
		guarded := strings.Count(c.WGSL, "if ((_r3d_pbr.visibility.z & 2u) == 0u) {\n_r3d_lit = apply_fog(")
		if calls != 1 || guarded != 1 {
			t.Errorf("hooked PBR with %s applies fog %d times, %d of them guarded by MaterialFlagNoFog; want 1 and 1", name, calls, guarded)
		}
	}
}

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

// TestHookedPBRHonorsRenderStateFlags compiles hooked PBR in every output mode and several lighting, shadow, fog and IBL setups, and checks that each reads the Material flags the way MaterialWGSL does: FlatShading flattens the geometric normal, NoToneMap skips the ToneMap operator, and Dithering applies only where the shader itself encodes 8-bit sRGB.
func TestHookedPBRHonorsRenderStateFlags(t *testing.T) {
	const (
		flat     = "if ((_r3d_pbr.visibility.z & 8u) != 0u) {\n_r3d_geom_n = r3d_flat_normal(_r3d_geom_n, _r3d_dp1, _r3d_dp2);\n}\n"
		dither   = "if ((_r3d_pbr.visibility.z & 16u) != 0u) {\n_r3d_final_rgb = r3d_dither_8bit(_r3d_final_rgb, frag_coord.xy);\n}\n"
		noToneOn = "if ((_r3d_pbr.visibility.z & 4u) == 0u) {\n_r3d_mapped = _r3d_hook_tonemap_"
	)
	setups := map[string]HookedPBRCompileOptions{
		"standalone":           {},
		"light rig and shadow": {UseLightRig: true, UseShadowMap: true},
		"inline fog and IBL":   {UseLightRig: true, InlineFog: true, InlineIBL: true},
		"fog buffer":           {UseLightRig: true, UseFogBuffer: true},
		"clustered and probes": {UseLightRig: true, ClusteredLights: true, UseProbeIBL: true},
		"vertex colors and AO": {VertexColors: true, EnableSSAO: true},
	}
	outputs := map[string]HookedPBRCompileOptions{
		"srgb":                {},
		"aces":                {ToneMap: ToneMapACES},
		"reinhard":            {ToneMap: ToneMapReinhard},
		"aces hardware srgb":  {ToneMap: ToneMapACES, SkipSRGBEncode: true},
		"hardware srgb":       {SkipSRGBEncode: true},
		"linear":              {LinearOutput: true},
		"linear despite aces": {LinearOutput: true, ToneMap: ToneMapACES},
	}
	for sname, setup := range setups {
		for oname, out := range outputs {
			opts := setup
			opts.ToneMap, opts.SkipSRGBEncode, opts.LinearOutput = out.ToneMap, out.SkipSRGBEncode, out.LinearOutput
			name := sname + ", " + oname
			c, err := CompileHookedPBRShaders(PBRShaderHooks{}, opts)
			if err != nil {
				t.Errorf("CompileHookedPBRShaders(%s): %v", name, err)
				continue
			}
			if _, err := gpu.CompileWGSL(c.WGSL); err != nil {
				t.Errorf("CompileWGSL(%s): %v", name, err)
			}
			if strings.Count(c.WGSL, flat) != 1 {
				t.Errorf("hooked PBR (%s) ignores FlatShading", name)
			}
			tonemapped := !opts.LinearOutput && opts.ToneMap != ToneMapNone
			if got := strings.Count(c.WGSL, noToneOn); got != btoi(tonemapped) {
				t.Errorf("hooked PBR (%s) guards %d ToneMap calls with NoToneMap, want %d", name, got, btoi(tonemapped))
			}
			if tonemapped && strings.Count(c.WGSL, "_r3d_hook_tonemap_aces(_r3d_lit)")+strings.Count(c.WGSL, "_r3d_hook_tonemap_reinhard(_r3d_lit)") != 1 {
				t.Errorf("hooked PBR (%s) calls its ToneMap operator outside the NoToneMap guard", name)
			}
			encodes := !opts.LinearOutput && !opts.SkipSRGBEncode
			if got := strings.Count(c.WGSL, dither); got != btoi(encodes) {
				t.Errorf("hooked PBR (%s) applies Dithering %d times, want %d", name, got, btoi(encodes))
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

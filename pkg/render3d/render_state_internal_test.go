package render3d

import (
	"strings"
	"testing"
)

// TestLitPBRColoredWGSLMatchesVertexColorRewrite pins the standalone vertex-colored lit PBR module to the text NewLitPBRPipelineWithOptions compiles for VertexColors, so per-material flags such as FlatShading and Dithering cannot reach one and miss the other.
func TestLitPBRColoredWGSLMatchesVertexColorRewrite(t *testing.T) {
	if got, want := LitPBRColoredWGSL, litPBRWithVertexColors(LitPBRWGSL); got != want {
		t.Fatalf("LitPBRColoredWGSL differs from litPBRWithVertexColors(LitPBRWGSL)\ngot:\n%s\nwant:\n%s", got, want)
	}
}

// TestLitPBRInstancedMorphWGSLHonorsRenderStateFlags checks that both instanced-morph lit PBR modules branch on DrawFlagFlatShading and that the sRGB one, like LitPBRWGSL, dithers on DrawFlagDithering while the linear one leaves dithering to the HDR resolve.
func TestLitPBRInstancedMorphWGSLHonorsRenderStateFlags(t *testing.T) {
	for name, src := range map[string]string{
		"LitPBRInstancedMorphWGSL":       LitPBRInstancedMorphWGSL,
		"litPBRInstancedMorphLinearWGSL": litPBRInstancedMorphLinearWGSL,
	} {
		if !strings.Contains(src, "shade_n = r3d_flat_normal(") {
			t.Errorf("%s ignores FlatShading", name)
		}
	}
	if !strings.Contains(LitPBRInstancedMorphWGSL, litPBRDitherWGSL) {
		t.Errorf("LitPBRInstancedMorphWGSL ignores Dithering")
	}
	if strings.Contains(litPBRInstancedMorphLinearWGSL, "r3d_dither_8bit(out_srgb") || strings.Contains(litPBRLinearWGSL, "r3d_dither_8bit(out_srgb") {
		t.Errorf("linear-output lit PBR modules must not apply 8-bit dithering")
	}
}

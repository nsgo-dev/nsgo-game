package scenemodel

import (
	"strings"
	"testing"
)

func TestOutlineShaderSamplesBaseAlphaCutout(t *testing.T) {
	for name, shader := range map[string]string{
		"lit":    outlineLitWGSL,
		"linear": outlineLinearWGSL,
		"unlit":  outlineUnlitWGSL,
	} {
		if !strings.Contains(shader, "textureSample(base_tex, base_samp, in.uv)") {
			t.Errorf("%s outline shader does not sample the base-color texture", name)
		}
		if !strings.Contains(shader, "pbr_draw.pbr_params.z") || !strings.Contains(shader, "discard") {
			t.Errorf("%s outline shader does not apply the alpha cutoff", name)
		}
	}
}

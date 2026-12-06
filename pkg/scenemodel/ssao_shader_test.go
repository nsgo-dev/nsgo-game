package scenemodel

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSSAODepthPrepassAlphaMaskShadersCompile(t *testing.T) {
	for name, src := range map[string]string{
		"mesh":    depthPrepassWGSL,
		"foliage": foliageDepthPrepassWGSL,
	} {
		if !strings.Contains(src, "discard") || !strings.Contains(src, "pbr_draw.pbr_params.z") {
			t.Fatalf("%s depth shader has no alpha-mask discard", name)
		}
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Fatalf("compile %s depth shader: %v", name, err)
		}
	}
}

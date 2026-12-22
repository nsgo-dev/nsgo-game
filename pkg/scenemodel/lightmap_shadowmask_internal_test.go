package scenemodel

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSceneLightmapWGSLBudgetAndCompile(t *testing.T) {
	const maxWGSLBytes = 65536
	for _, colored := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, litDecals := range []bool{false, true} {
				name := fmt.Sprintf("colored=%v/linear=%v/decals=%v", colored, linear, litDecals)
				t.Run(name, func(t *testing.T) {
					src, err := sceneLightmapWGSL(colored, linear, litDecals)
					if err != nil {
						t.Fatalf("sceneLightmapWGSL: %v", err)
					}
					if len(src) >= maxWGSLBytes {
						t.Errorf("WGSL size = %d bytes, want < %d", len(src), maxWGSLBytes)
					}
					if _, err := gpu.CompileWGSL(src); err != nil {
						t.Errorf("CompileWGSL: %v", err)
					}
				})
			}
		}
	}
}

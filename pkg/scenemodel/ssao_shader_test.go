package scenemodel

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSSAODepthPrepassShadersCompile(t *testing.T) {
	for name, src := range map[string]string{
		"mesh":              depthPrepassWGSL,
		"mesh_mask":         depthMaskPrepassWGSL,
		"mesh_colored_mask": depthColoredMaskPrepassWGSL,
		"terrain":           terrainDepthPrepassWGSL,
		"foliage":           foliageDepthPrepassWGSL,
		"foliage_mask":      foliageDepthMaskPrepassWGSL,
	} {
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Fatalf("compile %s depth prepass shader: %v", name, err)
		}
	}
	for name, src := range map[string]string{
		"mesh_mask":         depthMaskPrepassWGSL,
		"mesh_colored_mask": depthColoredMaskPrepassWGSL,
		"foliage_mask":      foliageDepthMaskPrepassWGSL,
	} {
		for _, want := range []string{"discard", "pbr_draw.pbr_params.z", "depth_alpha_hash_threshold", "depth_visibility_dither_threshold", "return in.clip.z;"} {
			if !strings.Contains(src, want) {
				t.Fatalf("%s depth shader missing %q", name, want)
			}
		}
	}
}

func TestSSAODepthPrepassHelpers(t *testing.T) {
	if got := ssaoDepthPipeIndex(0); got != 0 {
		t.Fatalf("CCW CullBack = %d, want 0", got)
	}
	if got := ssaoDepthPipeIndex(1); got != 1 {
		t.Fatalf("CCW CullNone = %d, want 1", got)
	}
	if got := ssaoDepthPipeIndex(cullFrontPipeline); got != 2 {
		t.Fatalf("CCW CullFront = %d, want 2", got)
	}
	if got := ssaoDepthPipeIndex(mirroredPipeline); got != 3 {
		t.Fatalf("CW CullBack = %d, want 3", got)
	}
	if got := ssaoDepthPipeIndex(mirroredPipeline | 1); got != 4 {
		t.Fatalf("CW CullNone = %d, want 4", got)
	}
	if got := ssaoDepthPipeIndex(mirroredPipeline | cullFrontPipeline); got != 5 {
		t.Fatalf("CW CullFront = %d, want 5", got)
	}
	if !ssaoDepthSkipsDraw(fogVolumePipelineID) || !ssaoDepthSkipsDraw(noDepthTestPipeline) || !ssaoDepthSkipsDraw(depthWriteFlippedPipeline) {
		t.Fatal("expected fog volumes, no-depth-test, and depthWrite-off draws to be skipped")
	}
	if ssaoDepthSkipsDraw(0) || ssaoDepthSkipsDraw(1) || ssaoDepthSkipsDraw(cullFrontPipeline) {
		t.Fatal("unexpectedly skipped normal opaque draw")
	}
	for _, bad := range []float32{0, -10, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		if got := ssaoDepthViewportDimension(bad); got != 1 {
			t.Fatalf("ssaoDepthViewportDimension(%v) = %d, want 1", bad, got)
		}
	}
	if got := ssaoDepthViewportDimension(320.4); got != 320 {
		t.Fatalf("ssaoDepthViewportDimension(320.4) = %d, want 320", got)
	}
}

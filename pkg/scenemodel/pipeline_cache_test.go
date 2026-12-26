package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// newCachedRenderer builds the test level on a fresh device with cache attached, and reports whether pipelines go through the cache there.
func newCachedRenderer(t *testing.T, cache *gpu.PipelineCache, opts scenemodel.RendererOptions) (*scenemodel.Renderer, *gpu.Device, bool) {
	t.Helper()
	dev, counts := scenemodel.CachingDevice(t, 8, 8, cache)
	_, built := buildLevel(t)
	r, err := scenemodel.NewRenderer(nil, dev, built, opts)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r, dev, counts
}

func TestNewRendererKeepsTheAttachedPipelineCache(t *testing.T) {
	cache := gpu.NewMemoryPipelineCache()
	r, dev, counts := newCachedRenderer(t, cache, scenemodel.RendererOptions{})
	if dev.PipelineCache() != cache {
		t.Fatal("NewRenderer replaced the pipeline cache attached to the device")
	}
	if got := r.PipelineCacheStats(); got != cache.CacheStats() || counts && got.Misses == 0 {
		t.Fatalf("PipelineCacheStats = %+v, want the attached cache's stats %+v with the lit pipelines recorded", got, cache.CacheStats())
	}
}

// TestNewRendererAttachesNoCacheToTheSoftwareGPU checks that NewRenderer leaves a software device without a pipeline cache: the software GPU runs the shader IR, so a cache would only translate every pipeline into the native backends' languages for nothing.
func TestNewRendererAttachesNoCacheToTheSoftwareGPU(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	_, built := buildLevel(t)
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if dev.PipelineCache() != nil {
		t.Fatal("NewRenderer attached a pipeline cache to the software GPU")
	}
	if got := r.PipelineCacheStats(); got != (gpu.PipelineCacheStats{}) {
		t.Fatalf("PipelineCacheStats = %+v, want zero without a cache", got)
	}
}

func TestSecondRendererOnTheSameCacheDirectoryCompilesNothing(t *testing.T) {
	dir := t.TempDir()
	first, err := gpu.NewPipelineCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, counts := newCachedRenderer(t, first, scenemodel.RendererOptions{}); !counts {
		t.Skip("the software GPU compiles nothing for a cache to keep")
	}
	if first.CacheStats().Compilations == 0 {
		t.Fatal("the first renderer compiled no pipeline")
	}
	second, err := gpu.NewPipelineCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	newCachedRenderer(t, second, scenemodel.RendererOptions{})
	if got := second.CacheStats(); got.Compilations != 0 || got.Hits == 0 {
		t.Fatalf("second launch cache stats = %+v, want hits and no compilations", got)
	}
}

func TestPrecompileUnlitLeavesNothingToCreateOnSetShading(t *testing.T) {
	cache := gpu.NewMemoryPipelineCache()
	r, _, _ := newCachedRenderer(t, cache, scenemodel.RendererOptions{PrecompileUnlit: true})
	before := cache.CacheStats()
	if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
		t.Fatalf("SetShading(ShadingUnlit): %v", err)
	}
	if after := cache.CacheStats(); after.Hits != before.Hits || after.Misses != before.Misses {
		t.Fatalf("SetShading(ShadingUnlit) after PrecompileUnlit created pipelines: stats %+v, then %+v", before, after)
	}
}

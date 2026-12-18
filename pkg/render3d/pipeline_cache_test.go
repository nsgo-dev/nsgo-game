package render3d_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
	"testing"
)

func TestAttachPipelineCacheNeedsDevice(t *testing.T) {
	if _, err := render3d.AttachPipelineCache(nil, nil); err != gpu.ErrDeviceLost {
		t.Fatalf("err=%v", err)
	}
}

func TestAttachPipelineCacheUsesMemoryWithoutScope(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	cache, err := render3d.AttachPipelineCache(nil, sr.Device())
	if err != nil {
		t.Fatal(err)
	}
	if cache.Dir() != "" {
		t.Fatalf("cache dir = %q, want in-memory cache", cache.Dir())
	}
}

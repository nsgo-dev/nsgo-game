package scenemodel

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// CachingDevice returns a device with cache attached and reports whether pipelines go through that cache: on the host's GPU they do, while the software GPU, used where there is no other, runs the shader IR and leaves the cache's counts at zero.
func CachingDevice(t testing.TB, width, height int, cache *gpu.PipelineCache) (dev *gpu.Device, counts bool) {
	t.Helper()
	hr, err := gpu.NewHardwareRenderer(width, height, gpu.FormatDepth24Plus)
	if err == nil {
		t.Cleanup(hr.Close)
		dev, counts = hr.Device(), true
	} else {
		if gametest.RequireHardwareBackend() {
			t.Fatalf("hardware GPU required (%s=1) but gpu.NewHardwareRenderer failed: %v", gametest.EnvRequireHardwareGPU, err)
		}
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev = sr.Device()
	}
	dev.SetPipelineCache(cache)
	return dev, counts
}

package scenemodel

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestBuildParticles3DRunsGPUDefinitionAtFallbackCap checks that a scene, which simulates its emitters on the CPU, runs a simulation: gpu definition with fallbackMaxParticles in place of maxParticles, in the emitter and in the renderer's instance buffer, and keeps maxParticles when the definition sets no fallback.
func TestBuildParticles3DRunsGPUDefinitionAtFallbackCap(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"fallback", "version: 1\nsimulation: gpu\nmaxParticles: 200000\nfallbackMaxParticles: 8000\nrate: 100000\nlifetimeMin: 2s\nlifetimeMax: 2s\n", 8000},
		{"no-fallback", "version: 1\nsimulation: gpu\nmaxParticles: 300\nrate: 100000\nlifetimeMin: 2s\nlifetimeMax: 2s\n", 300},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assets := NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(tc.src)}})
			built, err := Build(particles3DScene(true), scene3d.NewNode("root"), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if len(built.Emitters3D) != 1 {
				t.Fatalf("Emitters3D = %d, want 1", len(built.Emitters3D))
			}
			em := built.Emitters3D[0].Emitter
			if em.MaxParticles != tc.want {
				t.Fatalf("Emitter.MaxParticles = %d, want %d", em.MaxParticles, tc.want)
			}
			for range 60 {
				built.StepParticles(time.Second / 60)
			}
			if got := em.TotalCount(); got != tc.want {
				t.Fatalf("live particles after 1s at 100000/s = %d, want the cap %d", got, tc.want)
			}

			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if len(r.handles) == 0 || len(r.handles[0].emitters) != 1 {
				t.Fatalf("particle GPU resources = %#v, want one emitter", r.handles)
			}
			if got := r.handles[0].emitters[0].gpu.Capacity(); got != tc.want {
				t.Fatalf("instance buffer capacity = %d, want %d", got, tc.want)
			}
		})
	}
}

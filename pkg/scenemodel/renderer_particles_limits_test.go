package scenemodel

import (
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererParticles3DLargeMaxParticlesDoesNotOverallocateAtBuild(t *testing.T) {
	fov := float32(45)
	cpuYAML := fmt.Sprintf("version: 1\nmaxParticles: %d\nlifetimeMin: 10s\nlifetimeMax: 10s\nrate: 0\n", particles.MaxParticlesLimit)
	gpuYAML := fmt.Sprintf("version: 1\nsimulation: gpu\nmaxParticles: %d\nfallbackMaxParticles: %d\nlifetimeMin: 10s\nlifetimeMax: 10s\nrate: 0\n", 200_000, particles.MaxParticlesLimit)

	fsys := fstest.MapFS{
		"fx/cpu_big.particles3d.yaml": {Data: []byte(cpuYAML)},
		"fx/gpu_big.particles3d.yaml": {Data: []byte(gpuYAML)},
	}
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "BigParticles",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "cam",
					Y:      1,
					PosZ:   4,
					Camera: &sceneformat.Camera3DDoc{FOV: &fov, Current: true},
				},
				{
					ID:          "cpu_fx",
					Particles3D: &sceneformat.Particles3DRef{File: "fx/cpu_big.particles3d.yaml"},
				},
				{
					ID:          "gpu_fx",
					Particles3D: &sceneformat.Particles3DRef{File: "fx/gpu_big.particles3d.yaml"},
				},
			},
		}},
	}

	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(64, 64)

	he := &r.handles[r.activeHandles[0]]
	if len(he.emitters) != 2 {
		t.Fatalf("built %d particle GPU buffers, want 2", len(he.emitters))
	}
	for i, pe := range he.emitters {
		if got := pe.gpu.Capacity(); got > initialParticleGPUCap {
			t.Fatalf("emitter[%d] initial GPU buffer capacity = %d, want <= %d at build time", i, got, initialParticleGPUCap)
		}
	}

	// Emitting 1 particle keeps the small buffer; emitting 600 grows it geometrically on demand.
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("missing active camera")
	}
	built.Emitters3D[0].Emitter.Burst(1)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(1): %v", err)
	}
	if got := he.emitters[0].gpu.Capacity(); got > initialParticleGPUCap {
		t.Fatalf("GPU buffer capacity after Burst(1) = %d, want <= %d", got, initialParticleGPUCap)
	}
	if got := he.emitters[0].gpu.Count(); got != 1 {
		t.Fatalf("GPU uploaded count after Burst(1) = %d, want 1", got)
	}

	built.Emitters3D[0].Emitter.Burst(599)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(600): %v", err)
	}
	if got := he.emitters[0].gpu.Count(); got != 600 {
		t.Fatalf("GPU uploaded count after Burst(599) = %d, want 600", got)
	}
	if got := he.emitters[0].gpu.Capacity(); got < 600 || got >= particles.MaxParticlesLimit {
		t.Fatalf("GPU buffer capacity after 600 particles = %d, want in [600, %d)", got, particles.MaxParticlesLimit)
	}

	// External emitters attached via SetParticles3D also start with a small GPU instance buffer and grow geometrically.
	ext := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: particles.MaxParticlesLimit,
		LifetimeMin:  10e9,
		LifetimeMax:  10e9,
	})
	ext.Burst(1)
	r.SetParticles3D(ext)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(ext 1): %v", err)
	}
	if len(r.particleExtBuffers) != 1 || r.particleExtBuffers[0].gpu == nil {
		t.Fatalf("expected 1 external particle GPU buffer, got %d", len(r.particleExtBuffers))
	}
	if got := r.particleExtBuffers[0].gpu.Capacity(); got > initialParticleGPUCap {
		t.Fatalf("external GPU buffer capacity after Burst(1) = %d, want <= %d", got, initialParticleGPUCap)
	}
	if got := r.particleExtBuffers[0].gpu.Count(); got != 1 {
		t.Fatalf("external GPU uploaded count after Burst(1) = %d, want 1", got)
	}

	ext.Burst(599)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(ext 600): %v", err)
	}
	if got := r.particleExtBuffers[0].gpu.Count(); got != 600 {
		t.Fatalf("external GPU uploaded count after Burst(599) = %d, want 600", got)
	}
	if got := r.particleExtBuffers[0].gpu.Capacity(); got < 600 || got >= particles.MaxParticlesLimit {
		t.Fatalf("external GPU buffer capacity after 600 particles = %d, want in [600, %d)", got, particles.MaxParticlesLimit)
	}
}

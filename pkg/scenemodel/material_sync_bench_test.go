package scenemodel

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// BenchmarkSyncMaterialFeaturesUnchanged measures syncMaterialFeatures, the per-frame pass comparing every part record's live Material with the key of its GPU material (#5009), on frames where no material changed: n instances of the sphere model drawing the plain material, the sheen and anisotropy material all instances share, or that material given a different sheen roughness per instance, all above the model's 0.5, so each draws its own GPU material.
func BenchmarkSyncMaterialFeaturesUnchanged(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		for _, bc := range []struct {
			name   string
			mat    int
			unique bool
		}{
			{"plain_shared", 1, false},
			{"features_shared", 0, false},
			{"features_unique", 0, true},
		} {
			b.Run(fmt.Sprintf("%s/parts=%d", bc.name, n), func(b *testing.B) {
				ids := make([]string, n)
				for i := range ids {
					ids[i] = fmt.Sprintf("o%d", i)
				}
				built := buildMatSyncScene(b, matSyncGLTF(b, bc.mat, nil), ids...)
				sr := gpu.NewSoftwareRendererWithConfig(16, 16, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
				b.Cleanup(sr.Close)
				r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
				if err != nil {
					b.Fatalf("NewRenderer: %v", err)
				}
				b.Cleanup(func() { _ = r.Close() })
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(40), 1, 0.1, 20)
				if _, err := r.PrepareScene(cam); err != nil {
					b.Fatalf("PrepareScene: %v", err)
				}
				records := 0
				for _, hSlot := range r.activeHandles {
					for pi := range r.handles[hSlot].parts {
						pr := &r.handles[hSlot].parts[pi]
						if bc.unique {
							recordMaterial(pr).Sheen.Roughness = 0.6 + float32(records)*2e-5
						}
						records++
					}
				}
				if records != n {
					b.Fatalf("%d part records, want %d", records, n)
				}
				if err := r.syncMaterialFeatures(); err != nil {
					b.Fatalf("syncMaterialFeatures: %v", err)
				}
				if want := map[bool]uint64{false: 0, true: uint64(n)}[bc.unique]; r.materialRebinds != want || r.materialFeatureUploads != 0 {
					b.Fatalf("setup: %d rebinds and %d uploads, want %d and 0", r.materialRebinds, r.materialFeatureUploads, want)
				}
				rebinds := r.materialRebinds
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					if err := r.syncMaterialFeatures(); err != nil {
						b.Fatal(err)
					}
				}
				b.StopTimer()
				if r.materialRebinds != rebinds || r.materialFeatureUploads != 0 {
					b.Fatalf("unchanged frames: %d rebinds and %d uploads, want %d and 0", r.materialRebinds, r.materialFeatureUploads, rebinds)
				}
			})
		}
	}
}

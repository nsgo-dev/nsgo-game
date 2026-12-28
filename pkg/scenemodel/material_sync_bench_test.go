package scenemodel

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// BenchmarkSyncMaterialFeaturesUnchanged measures syncDrawnMaterialFeatures, the per-frame pass comparing the live Material of every part record a view draws with the key of its GPU material (#5009, #5041), on frames where no material changed: n instances of the sphere model drawing the plain material, the sheen and anisotropy material all instances share, or that material given a different sheen roughness per instance, all above the model's 0.5, so each draws its own GPU material. The camera sees all n instances, or about 100 of them with the rest culled; the drawn metric is the number the view draws.
func BenchmarkSyncMaterialFeaturesUnchanged(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		for _, drawn := range []int{n, 100} {
			for _, bc := range []struct {
				name   string
				mat    int
				unique bool
			}{
				{"plain_shared", 1, false},
				{"features_shared", 0, false},
				{"features_unique", 0, true},
			} {
				view := "all"
				if drawn < n {
					view = fmt.Sprint(drawn)
				}
				b.Run(fmt.Sprintf("%s/parts=%d/drawn=%s", bc.name, n, view), func(b *testing.B) {
					benchSyncDrawnMaterials(b, n, drawn, bc.mat, bc.unique)
				})
			}
		}
	}
}

func benchSyncDrawnMaterials(b *testing.B, n, drawn, mat int, unique bool) {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("o%d", i)
	}
	built := buildMatSyncScene(b, matSyncGLTF(b, mat, nil), ids...)
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	b.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		b.Fatalf("NewRenderer: %v", err)
	}
	b.Cleanup(func() { _ = r.Close() })
	// A camera on +Z looking at the origin sees the instances, 1.2 apart along X, within a half width of dist*tan(20 degrees).
	camera := func(count int) *scene3d.Camera {
		dist := 0.6 * float32(count) / float32(math.Tan(20*math.Pi/180))
		return scene3d.NewPerspectiveCamera(math3d.Vec3{Z: dist}, math3d.DegToRad(40), 1, 0.1, dist+10)
	}
	records := 0
	for _, hSlot := range r.activeHandles {
		for pi := range r.handles[hSlot].parts {
			if unique {
				recordMaterial(&r.handles[hSlot].parts[pi]).Sheen.Roughness = 0.6 + float32(records)*2e-5
			}
			records++
		}
	}
	if records != n {
		b.Fatalf("%d part records, want %d", records, n)
	}
	// A frame drawing every instance gives each its own GPU material in the unique case.
	if _, err := r.PrepareScene(camera(n + 2)); err != nil {
		b.Fatalf("PrepareScene: %v", err)
	}
	if want := map[bool]uint64{false: 0, true: uint64(n)}[unique]; r.materialRebinds != want || r.materialFeatureUploads != 0 {
		b.Fatalf("setup: %d rebinds and %d uploads, want %d and 0", r.materialRebinds, r.materialFeatureUploads, want)
	}
	cam := camera(drawn)
	if drawn == n {
		cam = camera(n + 2)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatalf("PrepareScene: %v", err)
	}
	got := len(r.plan.Opaque)
	if got < drawn*9/10 || got > drawn+4 {
		b.Fatalf("the view draws %d instances, want about %d", got, drawn)
	}
	viewMask := effectiveViewLayerMask(r.queue.LayerMask, cam.LayerMask)
	rebinds := r.materialRebinds
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		r.frameSeq++
		if err := r.syncDrawnMaterialFeatures(viewMask); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(got), "drawn")
	if r.materialRebinds != rebinds || r.materialFeatureUploads != 0 {
		b.Fatalf("unchanged frames: %d rebinds and %d uploads, want %d and 0", r.materialRebinds, r.materialFeatureUploads, rebinds)
	}
}

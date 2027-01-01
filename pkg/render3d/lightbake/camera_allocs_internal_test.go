package lightbake

import (
	"fmt"
	"testing"
)

// bumpyCornerScene is cornerScene with a normal map on everything but its lamp, so that nearly every vertex of a path shades through a microsurface.
func bumpyCornerScene() *Scene {
	scene := cornerScene()
	for i := range scene.Meshes {
		if m := &scene.Meshes[i]; m.Object != "lamp" {
			m.Material.NormalTexture, m.Material.NormalScale, m.Material.Triplanar = tiltedNormals(), 1, true
		}
	}
	return scene
}

// TestCameraPathsDoNotAllocate checks that the paths of a render allocate nothing, by what 64 more samples a pixel add to it: a path that moves as little as its microsurface to the heap spends a tenth of the render there and as much again in the garbage collector.
func TestCameraPathsDoNotAllocate(t *testing.T) {
	const w, h, more = 16, 12, 64
	for _, c := range []struct {
		name  string
		scene *Scene
	}{{"plain", cornerScene()}, {"normal-mapped", bumpyCornerScene()}} {
		t.Run(c.name, func(t *testing.T) {
			allocs := func(samples int) float64 {
				return testing.AllocsPerRun(3, func() {
					if _, err := renderSceneCamera(c.scene, cornerCamera(), CameraRenderOptions{Width: w, Height: h, Samples: samples, Bounces: 4, Workers: 1}); err != nil {
						t.Fatal(err)
					}
				})
			}
			if perPath := (allocs(1+more) - allocs(1)) / (w * h * more); !(perPath <= 0.01) {
				t.Errorf("a path makes %.2f allocations, want none", perPath)
			}
		})
	}
}

// BenchmarkCameraPaths measures the paths of a render, with and without normal maps.
func BenchmarkCameraPaths(b *testing.B) {
	for _, c := range []struct {
		name  string
		scene *Scene
	}{{"plain", cornerScene()}, {"normal-mapped", bumpyCornerScene()}} {
		for _, workers := range []int{1, 0} {
			b.Run(fmt.Sprintf("%s/workers=%d", c.name, workers), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := renderSceneCamera(c.scene, cornerCamera(), CameraRenderOptions{Width: 64, Height: 48, Samples: 64, Bounces: 4, Workers: workers}); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

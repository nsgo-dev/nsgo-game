package lightbake

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"

	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

func TestCameraGPU(t *testing.T) {
	if _, err := gpu.CompileWGSL(traceWGSL); err != nil {
		t.Fatal(err)
	}
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	t.Log(hw.Device().Adapter().API)
	scene := cornerScene()
	o := CameraRenderOptions{Width: 83, Height: 53, Samples: 4, Bounces: 2}
	compare := func(t *testing.T, scene *Scene, o CameraRenderOptions) {
		t.Helper()
		cpu, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		o.Hardware = hw
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		var total, delta float32
		for i, c := range cpu.Pix {
			total += c.Len()
			delta += c.Sub(img.Pix[i]).Len()
		}
		if !(total > 0 && delta < 0.005*total) {
			t.Fatalf("radiance difference %v over %v", delta, total)
		}
	}

	compare(t, scene, o)
	o.HardwareShadows = true
	compare(t, scene, o)
	t.Run("shadow modes", func(t *testing.T) {
		scene := cornerScene()
		opts := o
		scene.Meshes[3].Material.shadow = render3d.ShadowOnly
		scene.Meshes[4].Material.shadow = render3d.ShadowOff
		opts.Width, opts.Height = 37, 23
		compare(t, scene, opts)
	})
	t.Run("direct lighting", func(t *testing.T) {
		opts := o
		opts.DirectOnly = true
		opts.Bounces = 0
		compare(t, scene, opts)
	})

	t.Run("bounded visibility", func(t *testing.T) {
		receiver := StaticMesh{Object: "receiver", Mesh: cameraQuad(5), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}
		blocker := StaticMesh{Object: "blocker", Mesh: cameraQuad(5), Material: Material{DoubleSided: true, shadow: render3d.ShadowOnly}}
		light := StaticLight{Kind: LightPoint, Position: math3d.Vec3{Z: 2}, Color: math3d.Vec3One(), Intensity: 12}
		for _, tc := range []struct {
			name        string
			z           float32
			masked, lit bool
		}{
			{"between", 1, false, false}, {"beyond", 3, false, true}, {"cutout", 1, true, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := blocker
				b.World = math3d.Translate(math3d.Vec3{Z: tc.z})
				if tc.masked {
					b.Material.AlphaMode = render3d.AlphaMask
					b.Material.AlphaCutoff = 0.5
					b.Material.Alpha = 0.1
				}
				scene := &Scene{Meshes: []StaticMesh{receiver, b}, Lights: []StaticLight{light}}
				img, err := renderSceneCamera(scene, frontCamera(), CameraRenderOptions{Width: 5, Height: 3, Samples: 2, DirectOnly: true, Hardware: hw, HardwareShadows: true})
				if err != nil {
					t.Fatal(err)
				}
				for i, c := range img.Pix {
					if (c.Len() > 0.001) != tc.lit {
						t.Fatalf("pixel %d: %v, want lit=%t", i, c, tc.lit)
					}
				}
			})
		}
	})
}

func TestCameraGPUAdaptive(t *testing.T) {
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers {
		t.Skip("adapter lacks storage buffers")
	}
	scene := cornerScene()
	o := CameraRenderOptions{Width: 19, Height: 11, Samples: 48, Bounces: 1, Hardware: hw, HardwareShadows: true, AdaptiveError: 0.02}
	a, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if a.SamplePlan == nil || slices.Min(a.SamplePlan.Counts) != 24 || slices.Max(a.SamplePlan.Counts) != 48 {
		t.Fatal("expected both early stops and capped pixels")
	}
	o.SamplePlan = a.SamplePlan
	o.AdaptiveError = 0
	b, err := renderSceneCamera(scene, frontCamera(), o)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(a.Pix, b.Pix) {
		t.Fatal("GPU replay changed pixel averages")
	}
}

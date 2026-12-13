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
	o.HardwareShading = true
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

func TestCameraGPULighting(t *testing.T) {
	if _, err := gpu.CompileWGSL(lightingWGSL); err != nil {
		t.Fatal(err)
	}
	hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined)
	if err != nil {
		t.Skip(err)
	}
	defer hw.Close()
	if !hw.Device().Features().StorageBuffers || !hw.Device().SupportsFormat(gpu.FormatRGBA16Float) {
		t.Skip("adapter lacks storage buffers or half-float targets")
	}
	mat := Material{BaseColor: math3d.Vec3{X: 0.7, Y: 0.4, Z: 0.1}, Metallic: 0.65, Roughness: 0.35, Clearcoat: 0.6, ClearcoatRoughness: 0.25}
	scene := &Scene{Meshes: []StaticMesh{{Object: "plane", Mesh: cameraQuad(5), Material: mat}}}
	for i := range 6 {
		scene.Lights = append(scene.Lights, StaticLight{Kind: LightPoint, Position: math3d.Vec3{X: float32(i) - 2.5, Y: 1, Z: 3}, Color: math3d.Vec3One(), Intensity: 3})
	}
	opts := CameraRenderOptions{Width: 37, Height: 23, Samples: 4, DirectOnly: true, Hardware: hw, HardwareShadows: true}
	run := func(o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(scene, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	compare := func(a, b *CameraImage) {
		t.Helper()
		for i, c := range a.Pix {
			if d := c.Sub(b.Pix[i]).Len(); !(d <= 0.002*c.Len()+0.0001) {
				t.Fatalf("pixel %d: %v vs %v", i, c, b.Pix[i])
			}
		}
	}
	before := run(opts)
	opts.HardwareShading = true
	after := run(opts)
	if after.HardwareLightSamples != uint64(6*37*23*4) || before.HardwareReadbacks != 28 || after.HardwareReadbacks != 8 {
		t.Fatalf("samples %d, readbacks %d -> %d", after.HardwareLightSamples, before.HardwareReadbacks, after.HardwareReadbacks)
	}
	compare(before, after)
	cpu := opts
	cpu.Hardware = nil
	compare(run(cpu), after)
	scene.Lights[0].Intensity = 1e9
	compare(run(cpu), run(opts))
	scene.Lights[0].Intensity = 2
	scene.Meshes[0].Material.Transmission = 0.5
	if img := run(opts); img.HardwareLightSamples != 0 {
		t.Fatal("transmission used the opaque shader")
	}
	scene.Meshes[0].Material = mat
	scene.Meshes[0].Material.AlphaMode = render3d.AlphaMask
	scene.Meshes[0].Material.AlphaCutoff = 0.5
	scene.Meshes[0].Material.Alpha = 0.9
	if img := run(opts); img.HardwareLightSamples != 0 {
		t.Fatal("cutout used the opaque shader")
	}
}

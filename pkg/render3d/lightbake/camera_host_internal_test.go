package lightbake

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestOnHostHearsBeforeTheCPUTraces checks that a render hears why the device leaves the scene to the CPU before its first pixel, and how far it is until the last, without changing the image.
func TestOnHostHearsBeforeTheCPUTraces(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	glass := Material{BaseColor: math3d.Vec3One(), Roughness: 0.1, Transmission: 1}
	prism := glass
	prism.Dispersion = 0.5
	plain := CameraRenderOptions{Width: 12, Height: 9, Samples: 4, Bounces: 3}
	device := plain
	device.GPUDevice, device.GPUWaiter, device.HardwareWholePaths = sr.Device(), sr, true
	for name, tc := range map[string]struct {
		material Material
		opts     CameraRenderOptions
		heard    bool
		why      CameraFallback
	}{
		"on the device":      {glass, device, false, CameraFallback{}},
		"left to the CPU":    {prism, device, true, CameraFallback{Reason: "material 2: dispersion", Feature: "dispersion", Object: "probe"}},
		"without a device":   {prism, plain, true, CameraFallback{}},
		"an option's reason": {glass, func() CameraRenderOptions { o := device; o.Filter = PixelFilterGaussian; return o }(), true, CameraFallback{Reason: "non-box pixel filter", Feature: "non-box pixel filter"}},
	} {
		scene := cameraParityScene(t, tc.material)
		scene.Meshes[2].Object = "probe"
		want, err := renderSceneCamera(scene, cameraParityCamera(), tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		var heard []CameraHostProgress
		tc.opts.OnHost = func(p CameraHostProgress) { heard = append(heard, p) }
		got, err := renderSceneCamera(scene, cameraParityCamera(), tc.opts)
		if err != nil {
			t.Fatal(err)
		}
		assertImagesBitIdentical(t, want, got)
		if got.FallbackReason != tc.why.Reason || got.Fallback != tc.why {
			t.Errorf("%s: the image gives %q and %+v, want %+v", name, got.FallbackReason, got.Fallback, tc.why)
		}
		if !tc.heard {
			if len(heard) > 0 {
				t.Errorf("%s: heard %v of a render on the device", name, heard)
			}
			continue
		}
		if len(heard) < 2 || heard[0].Done != 0 || heard[len(heard)-1].Done != 1 {
			t.Fatalf("%s: heard %v, want the start at 0 and the end at 1", name, heard)
		}
		for i, p := range heard {
			if p.Fallback != tc.why {
				t.Errorf("%s: call %d gives %+v, want %+v", name, i, p.Fallback, tc.why)
			}
			if i > 0 && !(p.Done > heard[i-1].Done) {
				t.Errorf("%s: call %d is at %v after %v", name, i, p.Done, heard[i-1].Done)
			}
		}
	}
}

// TestHostProgressCountsPixels checks that a render is heard of once it is done, and not for every tile.
func TestHostProgressCountsPixels(t *testing.T) {
	var heard []float64
	p := newHostProgress(func(h CameraHostProgress) { heard = append(heard, h.Done) }, CameraFallback{}, 4)
	p.last = p.last.Add(hostProgressEvery * 1000)
	p.add(1)
	p.last = p.last.Add(-hostProgressEvery * 2000)
	p.add(1)
	p.add(1)
	p.add(1)
	if len(heard) != 3 || heard[0] != 0 || heard[1] != 0.5 || heard[2] != 1 {
		t.Errorf("heard %v, want 0, 0.5 and 1", heard)
	}
	newHostProgress(nil, CameraFallback{}, 4).add(4)
}

// TestCameraFallbackNamesItsObject checks that the reason names the object whose light, mask or flag needs the CPU.
func TestCameraFallbackNamesItsObject(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	opts := CameraRenderOptions{Width: 4, Height: 3, Samples: 1, Bounces: 1, GPUDevice: sr.Device(), GPUWaiter: sr, HardwareWholePaths: true}
	for want, change := range map[CameraFallback]func(*Scene, *CameraRenderOptions){
		{Reason: "light linking", Feature: "light linking", Object: "second"}: func(s *Scene, _ *CameraRenderOptions) {
			s.Meshes[1].Layer = 2
			s.Lights = append(s.Lights, StaticLight{Kind: LightPoint, Color: math3d.Vec3One(), Intensity: 1, Range: 10, LightMask: 1})
		},
		{Reason: "transmissive shadows", Feature: "transmissive shadows", Object: "second"}: func(s *Scene, o *CameraRenderOptions) {
			s.Meshes[1].Material.Transmission = 1
			o.TransmissiveShadows = true
		},
		{Reason: "holdout or shadow catcher", Feature: "holdout or shadow catcher", Object: "second"}: func(s *Scene, _ *CameraRenderOptions) {
			s.Meshes[1].rays.ShadowCatcher = true
		},
		{Reason: "material 1: bevel or material AO", Feature: "bevel", Object: "second", Node: "lid"}: func(s *Scene, _ *CameraRenderOptions) {
			s.Meshes[1].Material.BevelRadius = 0.1
			s.Meshes[1].source.owner = &scenemodel.Drawable{Node: &scene3d.Node{Name: "lid"}}
		},
	} {
		scene := cameraParityScene(t, matteWhite)
		for i, name := range []string{"first", "second", "third"} {
			scene.Meshes[i].Object = name
		}
		o := opts
		change(scene, &o)
		var heard CameraFallback
		o.OnHost = func(p CameraHostProgress) { heard = p.Fallback }
		if _, err := renderSceneCamera(scene, cameraParityCamera(), o); err != nil {
			t.Fatal(err)
		}
		if heard != want {
			t.Errorf("heard %+v, want %+v", heard, want)
		}
	}
}

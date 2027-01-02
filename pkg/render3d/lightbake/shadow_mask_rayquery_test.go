package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// onDevices renders scene whole on every device and hands over each picture's mean radiance.
func onDevices(t *testing.T, devices map[string]func(*CameraRenderOptions), render func(CameraRenderOptions) *CameraImage, opts CameraRenderOptions, got func(device string, mean float64)) {
	t.Helper()
	for device, use := range devices {
		o := opts
		o.HardwareWholePaths = true
		use(&o)
		img := render(o)
		if img.FallbackReason != "" {
			t.Fatalf("%s: falls back: %s", device, img.FallbackReason)
		}
		got(device, meanY(img))
	}
}

// TestRayQueryShadowMaskSkipsOccluder is TestShadowMaskSkipsOccluder on a device: under a black sheet, a light whose shadow mask leaves the sheet out lights the floor as if it were not there, also where sampled rays hit the sheet on their way to the light, and the same light without the mask adds nothing.
func TestRayQueryShadowMaskSkipsOccluder(t *testing.T) {
	cam := stripCamera(0, 0.4, 0.1, 0.1)
	devices := parityDevices(t)
	for name, light := range linkLights() {
		for matName, mat := range map[string]Material{"matte": matteWhite, "glossy": glossy()} {
			opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 64, Bounces: 1}
			want := meanY(renderShape(t, shapeFloor(mat, light), cam, opts))
			masked := light
			masked.ShadowMask = 1
			for _, c := range []struct {
				lights []StaticLight
				want   float64
			}{{[]StaticLight{masked}, want}, {[]StaticLight{light, masked}, want}} {
				scene := shapeFloor(mat, c.lights...)
				scene.Meshes = append(scene.Meshes, sheet(20, 0.5, 2))
				onDevices(t, devices, func(o CameraRenderOptions) *CameraImage { return renderShape(t, scene, cam, o) }, opts, func(device string, got float64) {
					if !(math.Abs(got/c.want-1) <= 0.03) {
						t.Errorf("%s, %d of %s on %s: radiance %.5f under the sheet, want %.5f", device, len(c.lights), name, matName, got, c.want)
					}
				})
			}
		}
	}
}

// TestRayQueryShadowMaskEstimatorsAgree checks that on a glossy floor half in the shadow of a sheet that blocks the light, and under one that does not, a device's sampled rays and its light sampling see the same occluders as the CPU's.
func TestRayQueryShadowMaskEstimatorsAgree(t *testing.T) {
	devices := parityDevices(t)
	for _, name := range []string{"sphere", "area", "disk", "narrow"} {
		light := linkLights()[name]
		light.ShadowMask = 1
		scene := shapeFloor(glossy(), light)
		half := sheet(5, 1, 1)
		half.World = math3d.Translate(math3d.Vec3{X: -5, Z: 1})
		scene.Meshes = append(scene.Meshes, half, sheet(20, 0.5, 2))
		cam := stripCamera(0, 0.4, 0.2, 0.2)
		opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 256, Bounces: 1}
		want := meanY(renderShape(t, scene, cam, opts))
		onDevices(t, devices, func(o CameraRenderOptions) *CameraImage { return renderShape(t, scene, cam, o) }, opts, func(device string, got float64) {
			if !(math.Abs(got/want-1) <= 0.03) {
				t.Errorf("%s, %s: radiance %.5f, want the CPU's %.5f", device, name, got, want)
			}
		})
	}
}

// TestRayQueryShadowMaskGlassCountsOnce is TestShadowMaskGlassCountsOnce on a device: glass outside a light's shadow mask lets its light through once.
func TestRayQueryShadowMaskGlassCountsOnce(t *testing.T) {
	floor := matteWhite
	floor.BaseColor = floor.BaseColor.Scale(0.1)
	cam := stripCamera(0, 0.25, 0.2, 0.2)
	devices := parityDevices(t)
	for name, light := range linkLights() {
		light.ShadowMask = 1
		opts := CameraRenderOptions{Width: 8, Height: 8, Samples: 128, Bounces: 3}
		want := meanY(renderShape(t, shapeFloor(floor, light), cam, opts))
		scene := shapeFloor(floor, light)
		pane := glassPane(t)
		pane.Layer = 2
		scene.Meshes = append(scene.Meshes, pane)
		onDevices(t, devices, func(o CameraRenderOptions) *CameraImage { return renderShape(t, scene, cam, o) }, opts, func(device string, got float64) {
			if !(math.Abs(got/want-1) <= 0.03) {
				t.Errorf("%s, %s: floor radiance %.5f under glass that casts no shadow, want %.5f", device, name, got, want)
			}
		})
	}
}

// TestRayQueryCameraShadowMasks holds paths of several bounces to the CPU tracer where some surfaces do not block some lights, among them cutouts, glass and surfaces that cast no shadow at all.
func TestRayQueryCameraShadowMasks(t *testing.T) {
	for _, c := range []struct {
		name string
		ball Material
		edit func(*Scene)
	}{
		{"ball_casts_no_shadow", Material{BaseColor: math3d.Vec3One(), Metallic: 1, Roughness: 0.2}, func(s *Scene) {
			s.Meshes[2].Layer = 2
			for i := range s.Lights {
				s.Lights[i].ShadowMask = 1
			}
		}},
		{"glass", Material{BaseColor: math3d.Vec3One(), Roughness: 0.05, Transmission: 1}, func(s *Scene) {
			s.Meshes[2].ShadowMask = 2
			s.Lights[0].ShadowMask, s.Lights[2].ShadowMask = 1, 1
			s.Lights[1].Radius = 0.3
		}},
		{"cutout", Material{BaseColor: math3d.Vec3One(), Roughness: 0.5, Alpha: 0.5, AlphaMode: render3d.AlphaBlend}, func(s *Scene) {
			s.Meshes[1].ShadowMask, s.Meshes[2].Layer = 4, 2
			s.Lights[0].ShadowMask, s.Lights[1].ShadowMask, s.Lights[2].LightMask = 1, 6, 5
		}},
		{"shadow_flags", Material{BaseColor: math3d.Vec3One(), Roughness: 0.3}, func(s *Scene) {
			s.Meshes[1].Material.shadow = render3d.ShadowOff
			s.Meshes[2].Layer = 2
			s.Lights[1].ShadowMask, s.Lights[2].ShadowMask = 1, 1
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, c.ball)
			c.edit(scene)
			checkCameraParity(t, scene, nil)
		})
	}
}

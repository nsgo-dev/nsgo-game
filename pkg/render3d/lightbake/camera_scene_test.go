package lightbake_test

import (
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// opticsScene is spinSceneYAML with a camera that has the given optics.
func opticsScene(t *testing.T, optics string) (*scenemodel.Built, *scenemodel.Camera) {
	t.Helper()
	built := buildTestScene(t, spinSceneYAML+"      - {id: cam, \"y\": 1.5, posZ: 5, camera: {"+optics+"}}\n", whiteMatteFS)
	c, ok := built.ActiveCameraObject()
	if !ok {
		t.Fatal("no camera")
	}
	return built, c
}

// TestApplySceneCameraMatchesOptions renders cameras whose optics come from the scene file and compares them with the same options set directly.
func TestApplySceneCameraMatchesOptions(t *testing.T) {
	const w, h = 48, 24
	for _, tc := range []struct {
		name, optics string
		want         func(o *lightbake.CameraRenderOptions, c *scenemodel.Camera, cam *scene3d.Camera)
	}{
		{"equirectangular with blades", "dof: {maxBlur: 3, focusDistance: 5, blades: 6}, panorama: {kind: equirectangular}, motionBlur: {shutter: 0.5}", func(o *lightbake.CameraRenderOptions, _ *scenemodel.Camera, _ *scene3d.Camera) {
			o.Panorama = lightbake.CameraPanorama{Kind: lightbake.PanoramaEquirectangular}
		}},
		{"perspective with blades", "dof: {maxBlur: 3, focusDistance: 2, blades: 6, bladeRotation: 30}, motionBlur: {shutter: 0.5}", func(o *lightbake.CameraRenderOptions, c *scenemodel.Camera, cam *scene3d.Camera) {
			dof, ok := c.DepthOfField(cam, 1)
			if !ok {
				t.Fatal("no depth of field")
			}
			o.DepthOfField = &dof
			o.Aperture = lightbake.CameraAperture{Blades: 6, BladeRotation: math.Pi / 6}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, c := opticsScene(t, tc.optics)
			blade := drawableNamed(t, built, "blade").Node
			start := blade.Local.Pos
			cam := c.SceneCamera(float32(w) / h)
			pose := func(frames float64) (*scene3d.Camera, error) {
				p := start
				p.X += float32(frames) * 4
				blade.SetPosition(p)
				return nil, nil
			}
			base := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 8, DirectOnly: true, Seed: 1}
			render := func(o lightbake.CameraRenderOptions) *lightbake.CameraImage {
				t.Helper()
				img, err := lightbake.RenderCamera(built, cam, o)
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			applied := base
			if err := applied.ApplySceneCamera(c, cam, pose); err != nil {
				t.Fatal(err)
			}
			got := render(applied)
			direct := base
			tc.want(&direct, c, cam)
			direct.Shutter = &lightbake.CameraShutter{Open: -0.25, Close: 0.25, Pose: pose}
			if !slices.Equal(got.Pix, render(direct).Pix) {
				t.Error("the scene camera renders differently from the same options set directly")
			}
			direct.Shutter = nil
			blade.SetPosition(start)
			if slices.Equal(got.Pix, render(direct).Pix) {
				t.Error("the shutter blurs nothing, so the test proves nothing")
			}
			still := base
			if err := still.ApplySceneCamera(c, cam, nil); err != nil || still.Shutter != nil {
				t.Errorf("without a pose: error %v, shutter %v", err, still.Shutter)
			}
		})
	}
}

// TestApplySceneCameraFStopPanorama checks that a narrow fisheye with the frame of a perspective camera has the blur of its fStop.
func TestApplySceneCameraFStopPanorama(t *testing.T) {
	const w, h = 400, 400
	// 300 mm on a 24 mm square frame sees 4.6 degrees, over which the projections nearly agree.
	lens := "focalLength: 300, sensorWidth: 24, sensorHeight: 24, dof: {fStop: 2, focusDistance: 5}"
	apply := func(optics string) lightbake.CameraRenderOptions {
		t.Helper()
		_, c := opticsScene(t, optics)
		o := lightbake.CameraRenderOptions{Width: w, Height: h}
		if err := o.ApplySceneCamera(c, c.SceneCamera(1), nil); err != nil {
			t.Fatal(err)
		}
		if o.DepthOfField == nil {
			t.Fatal("no depth of field")
		}
		return o
	}
	// The thin lens of the perspective camera also moves the image plane back, which the angles of a panorama leave out: focus/(focus-focal).
	want := float64(apply(lens).DepthOfField.LensBlur) * (5 - 0.3) / 5
	got := float64(apply(lens + ", panorama: {kind: fisheye-equisolid, focalLength: 300, sensorSize: 24}").DepthOfField.LensBlur)
	if !(math.Abs(got/want-1) <= 0.01) {
		t.Errorf("fisheye LensBlur %v, want about %v", got, want)
	}

	_, c := opticsScene(t, lens+", panorama: {kind: fisheye-equidistant}")
	var o lightbake.CameraRenderOptions
	if err := o.ApplySceneCamera(c, c.SceneCamera(1), nil); err == nil || !strings.Contains(err.Error(), "Width and Height") {
		t.Errorf("without a size: error %v", err)
	}
}

func TestRasterRefusesPanorama(t *testing.T) {
	built, _ := opticsScene(t, "panorama: {kind: mirror-ball}")
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 16, Height: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	if _, err := ir.RenderSceneCamera(); err == nil || !strings.Contains(err.Error(), "mirror-ball panorama") {
		t.Errorf("RenderSceneCamera error %v, want a refusal", err)
	}
}

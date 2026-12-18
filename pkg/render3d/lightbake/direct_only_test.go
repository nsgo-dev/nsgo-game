package lightbake_test

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// directOnlyPlaneSceneYAML is issue #3818's repro: a white, fully rough plane with IOR 1 under an overhead sun of intensity 2, a black sky and the default ambient light.
const directOnlyPlaneSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: plane, mesh: plane, scaleX: 8, scaleZ: 8, material: materials/white.material.yaml}
      - {id: sun, rotX: -1.5707963, light: {kind: directional, intensity: 2}}
`

var whiteMatteFS = fstest.MapFS{
	"materials/white.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\nior: 1\n")},
}

// TestRenderCameraDirectOnlyKeepsAmbient checks #3818's repro: DirectOnly lights the open plane with the environment's ambient term as well as the sun, so it matches a render with bounces, which has nothing to bounce off, and the rasterizer.
func TestRenderCameraDirectOnlyKeepsAmbient(t *testing.T) {
	built := buildTestScene(t, directOnlyPlaneSceneYAML, whiteMatteFS)
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 2}, 2, 1, 0.01, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	const w, h = 16, 16
	render := func(opts lightbake.CameraRenderOptions) float32 {
		opts.Width, opts.Height, opts.Samples, opts.Seed = w, h, 64, 2
		img, err := lightbake.RenderCamera(built, cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		return blockMean(t, cam, w, h, 2, math3d.Vec3{}, img.At).X
	}
	direct := render(lightbake.CameraRenderOptions{DirectOnly: true})
	bounced := render(lightbake.CameraRenderOptions{Bounces: 3})
	raster := blockMean(t, cam, w, h, 2, math3d.Vec3{}, rasterLinear(t, built, cam, w, h)).X
	t.Logf("plane centre: DirectOnly %.4f, Bounces 3 %.4f, rasterizer %.4f", direct, bounced, raster)
	if d := direct/bounced - 1; !(math.Abs(float64(d)) <= 0.01) {
		t.Errorf("DirectOnly %.4f is %+.1f%% off Bounces 3's %.4f, want within 1%%", direct, 100*d, bounced)
	}
	if d := direct/raster - 1; !(math.Abs(float64(d)) <= 0.05) {
		t.Errorf("DirectOnly %.4f is %+.1f%% off the rasterizer's %.4f, want within 5%%", direct, 100*d, raster)
	}
}

// TestRenderCameraDirectOnlyOccludesAmbient looks at the inside of a closed, double-sided box with no lights: the ambient term reaches its walls only along directions that escape, and none do, so DirectOnly renders black.
func TestRenderCameraDirectOnlyOccludesAmbient(t *testing.T) {
	built := buildTestScene(t, `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 1
layers:
  - name: world
    objects:
      - {id: box, mesh: box, scaleX: 4, scaleY: 4, scaleZ: 4, material: materials/inside.material.yaml}
`, fstest.MapFS{"materials/inside.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\ndoubleSided: true\n")}})
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.01, 50)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 8, Height: 8, Samples: 16, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range img.Pix {
		if c != (math3d.Vec3{}) {
			t.Fatalf("pixel %d inside the closed box is %v, want black", i, c)
		}
	}
}

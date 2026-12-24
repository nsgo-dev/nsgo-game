package lightbake_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// linkedSceneYAML has two floor slabs on layers 1 and 2 under a sun and a point light that each light one of them, seen from above, and a cube over the second slab outside the point light's shadow mask.
const linkedSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - {id: first, mesh: box, x: -2, "y": -0.1, scaleX: 4, scaleY: 0.2, scaleZ: 4, layers: 1}
      - {id: second, mesh: box, x: 2, "y": -0.1, scaleX: 4, scaleY: 0.2, scaleZ: 4, layers: 2}
      - {id: cube, mesh: box, x: 2, "y": 1.5, layers: 4}
      - {id: sun, rotX: -1.5707963, light: {kind: directional, color: "#ff0000", intensity: 2, lightMask: 1, shadows: true}}
      - {id: lamp, x: 2, "y": 4, light: {kind: point, color: "#0000ff", intensity: 20, lightMask: 2, shadowMask: 3, shadows: true}}
`

// TestRenderCameraLinksLightsAsRasterizer is issue #4614's first acceptance item for a scene file: the path tracer lights the layers the rasterizer lights, by the same amount, and the cube outside the lamp's shadow mask, which the lamp does not light, throws no shadow under it in either.
func TestRenderCameraLinksLightsAsRasterizer(t *testing.T) {
	const w, h = 160, 80
	built := buildCornerScene(t, linkedSceneYAML)
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 4, 2, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	traced, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	raster, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name      string
		p         math3d.Vec3
		red, blue bool
	}{
		{"first slab", math3d.Vec3{X: -2}, true, false},
		{"second slab beside the cube", math3d.Vec3{X: 2.8}, false, true},
		{"cube", math3d.Vec3{X: 2, Y: 2}, false, false},
	} {
		s, _, _ := cam.WorldToScreen(c.p, w, h)
		x, y := int(s.X), int(s.Y)
		tr, ra := traced.At(x, y), raster.At(x, y)
		t.Logf("%s: pathtrace %v, raster %v", c.name, tr, ra)
		if (tr.X > 0) != c.red || (tr.Z > 0) != c.blue || (ra[0] > 0) != c.red || (ra[2] > 0) != c.blue {
			t.Errorf("%s: pathtrace %v, raster %v, want red light %v and blue light %v in both", c.name, tr, ra, c.red, c.blue)
		}
		for _, v := range [][2]float32{{tr.X, ra[0]}, {tr.Z, ra[2]}} {
			if d := v[0] - v[1]; !(d <= 0.03*v[1]) || !(d >= -0.03*v[1]) {
				t.Errorf("%s: pathtrace %v, raster %v, want within 3%%", c.name, tr, ra)
			}
		}
	}
}

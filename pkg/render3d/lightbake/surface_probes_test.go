package lightbake_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestRenderCameraReadsMaterialFileProbes renders a crate on a floor from scene and material files: the bevel and ambientOcclusion blocks reach the path tracer, writing out their zero defaults changes nothing, and turning them on changes the crate's edges and the floor around it, darkening the floor.
func TestRenderCameraReadsMaterialFileProbes(t *testing.T) {
	const scene = `version: 4
name: crate
environment:
  sky: {kind: color, color: "#000000"}
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 4, scaleZ: 4, material: materials/floor.material.yaml}
      - {id: crate, mesh: box, "y": 0.5, material: materials/crate.material.yaml}
      - {id: sun, rotX: -1, rotY: 0.5, light: {kind: directional, intensity: 3}}
`
	render := func(floor, crate string) []math3d.Vec3 {
		t.Helper()
		const head = "type: material\nversion: 1\nbaseColor: '#cccccc'\n"
		built := buildTestScene(t, scene, fstest.MapFS{
			"materials/floor.material.yaml": {Data: []byte(head + floor)},
			"materials/crate.material.yaml": {Data: []byte(head + crate)},
		})
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 2, Z: 2.5}, math3d.DegToRad(45), 4.0/3.0, 0.1, 50)
		cam.LookAt(math3d.Vec3{Y: 0.3}, math3d.Vec3Up())
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 48, Height: 36, Samples: 8, DirectOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	plain := render("", "")
	if off := render("ambientOcclusion: {radius: 0}\n", "bevel: {radius: 0}\nambientOcclusion: {radius: 1, strength: 0}\n"); !slices.Equal(off, plain) {
		t.Error("blocks at their defaults changed the render")
	}
	if bevelled := render("", "bevel: {radius: 0.1}\n"); slices.Equal(bevelled, plain) {
		t.Error("the bevel block changed nothing")
	}
	var before, after float32
	for i, c := range render("ambientOcclusion: {radius: 0.5, samples: 16}\n", "") {
		if !(c.X <= plain[i].X+1e-6) {
			t.Fatalf("pixel %d brightened from %v to %v", i, plain[i], c)
		}
		before += plain[i].X
		after += c.X
	}
	if !(after < 0.995*before) {
		t.Errorf("occlusion leaves %v of %v, want the floor around the crate darker", after, before)
	}
}

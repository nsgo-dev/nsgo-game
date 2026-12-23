package lightbake_test

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestRenderCameraDrawsEveryInstance path-traces an unlit white box drawable with two instances, tinted red and blue by their _COLOR, and checks that RenderCamera shows each instance in its color and nothing at the node itself, as the rasterizer draws them (#4078).
func TestRenderCameraDrawsEveryInstance(t *testing.T) {
	built := buildTestScene(t, `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: rocks, mesh: box, material: materials/white.material.yaml}
`, fstest.MapFS{"materials/white.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nunlit: true\n")}})
	if len(built.Drawables) != 1 {
		t.Fatalf("len(Drawables) = %d, want 1", len(built.Drawables))
	}
	built.Drawables[0].Instances = &scenemodel.Instances{
		Transforms: []math3d.Transform{
			{Pos: math3d.Vec3{X: -2}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Pos: math3d.Vec3{X: 2}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		},
		Custom: map[string]render3d.VertexAttribute{
			scenemodel.InstanceColorAttribute: {Format: render3d.VertexAttributeFloat, Components: 3, Data: []float32{1, 0, 0, 0, 0, 1}},
		},
	}
	const w, h = 64, 32
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 2, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 1, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		at   math3d.Vec3
		want math3d.Vec3
	}{
		{"red instance", math3d.Vec3{X: -2}, math3d.Vec3{X: 1}},
		{"blue instance", math3d.Vec3{X: 2}, math3d.Vec3{Z: 1}},
		{"node origin", math3d.Vec3{}, math3d.Vec3{}},
	} {
		if got := blockMean(t, cam, w, h, 2, tc.at, img.At); !(got.Sub(tc.want).Len() <= 0.02) {
			t.Errorf("%s: radiance %v, want %v", tc.name, got, tc.want)
		}
	}
}

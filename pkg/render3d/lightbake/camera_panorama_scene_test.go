package lightbake_test

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestRenderCameraPanoramaTurnsSpritesTowardTheEye stands sprites beside and behind a camera, where one facing the camera's view plane would be seen edge-on or from behind, and checks that each covers the solid angle of a square seen from the front.
func TestRenderCameraPanoramaTurnsSpritesTowardTheEye(t *testing.T) {
	const scene = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: beside, x: 3, sprite3d: {texture: fx/sheet.png, frames: [2, 1], pixelSize: 0.05}}
      - {id: behind, posZ: 3, sprite3d: {texture: fx/sheet.png, frames: [2, 1], pixelSize: 0.05}}
`
	built := buildTestScene(t, scene, fstest.MapFS{"fx/sheet.png": {Data: encodePNG(t, spriteSheet())}})
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, 1, 1, 0.1, 100)
	const w, h = 128, 64
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true, Panorama: lightbake.CameraPanorama{Kind: lightbake.PanoramaEquirectangular}})
	if err != nil {
		t.Fatal(err)
	}
	// The first frame is red all over, and a sprite is a square of side 1 seen from a distance of 3.
	want := 4 * math.Atan(1/(6*math.Sqrt(4*9+2)))
	var beside, behind float64
	for y := range h {
		pixel := (2 * math.Pi / w) * (math.Sin(math.Pi*(0.5-float64(y)/h)) - math.Sin(math.Pi*(0.5-float64(y+1)/h)))
		for x := range w {
			omega := pixel * float64(img.At(x, y).X)
			if x > w/2 && x < w*7/8 {
				beside += omega
			} else {
				behind += omega
			}
		}
	}
	for name, got := range map[string]float64{"beside": beside, "behind": behind} {
		if !(math.Abs(got-want) <= 0.05*want) {
			t.Errorf("the sprite %s the camera covers %v steradians, want %v", name, got, want)
		}
	}
}

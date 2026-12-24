package lightbake_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func renderVolumeScene(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, o lightbake.CameraRenderOptions) *lightbake.CameraImage {
	t.Helper()
	img, err := lightbake.RenderCamera(built, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestRenderCameraFogVolumeShadesGround hangs a fog box from a scene file between the sun and the ground: the ground under it keeps exp(-density * length) of the sunlight when the fog is black, less than all of it when it is white, and all of it beside the box or with volumes off.
func TestRenderCameraFogVolumeShadesGround(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: ground
        mesh: plane
        scaleX: 12
        scaleZ: 12
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 2
`
	const fog = `      - id: cloud
        "y": 3
        scaleX: 2
        scaleY: 1.5
        scaleZ: 2
        fogVolume:
          shape: box
          density: 0.8
          color: "%s"
`
	const w, h = 96, 64
	// The camera sees the ground from under the box.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2, Z: 6}, math3d.DegToRad(50), 1.5, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	o := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true, Volumes: &lightbake.VolumeOptions{}}
	bare := renderVolumeScene(t, buildTestScene(t, scene, nil), cam, o)
	light := func(img *lightbake.CameraImage, x float32) float64 {
		p := math3d.Vec3{X: x}
		return float64(blockMean(t, cam, w, h, 0, p, img.At).Y / blockMean(t, cam, w, h, 0, p, bare.At).Y)
	}
	black := renderVolumeScene(t, buildTestScene(t, scene+fmt.Sprintf(fog, "#000000"), nil), cam, o)
	if got, want := light(black, 0), math.Exp(-0.8*1.5); !(math.Abs(got-want) <= 0.01) {
		t.Errorf("the ground under black fog keeps %.3f of the sunlight, want %.3f", got, want)
	}
	if got := light(black, 2.2); !(math.Abs(got-1) <= 0.01) {
		t.Errorf("the ground beside the fog keeps %.3f of the sunlight, want all", got)
	}
	built := buildTestScene(t, scene+fmt.Sprintf(fog, "#ffffff"), nil)
	o.DirectOnly = false
	if got := light(renderVolumeScene(t, built, cam, o), 0); !(got >= 0.3) || !(got <= 0.9) {
		t.Errorf("the ground under white fog keeps %.3f of the sunlight, want it darkened", got)
	}
	o.DirectOnly, o.Volumes = true, nil
	if !slices.Equal(renderVolumeScene(t, built, cam, o).Pix, bare.Pix) {
		t.Error("with volumes off the fog changes the render")
	}
}

// TestRenderCameraFogVolumeForwardScattering looks through fog toward the sun: forward anisotropy brightens it.
func TestRenderCameraFogVolumeForwardScattering(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: sun
        rotY: 3.1415927
        light:
          kind: directional
          intensity: 3
      - id: fog
        scaleX: 3
        scaleY: 3
        scaleZ: 1
        fogVolume:
          density: 0.6
          anisotropy: %v
`
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(20), 1, 0.1, 50)
	mean := func(g float64) float32 {
		var sum float32
		for _, p := range renderVolumeScene(t, buildTestScene(t, fmt.Sprintf(scene, g), nil), cam, lightbake.CameraRenderOptions{Width: 24, Height: 24, Samples: 32, Volumes: &lightbake.VolumeOptions{}}).Pix {
			sum += p.Y / (24 * 24)
		}
		return sum
	}
	even, forward := mean(0), mean(0.6)
	if !(even > 0.01) || !(forward >= 4*even) {
		t.Errorf("fog toward the sun shines %v with anisotropy 0.6, %v with 0", forward, even)
	}
}

const pathtraceFireSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: ground
        mesh: plane
        scaleX: 10
        scaleZ: 10
      - id: burner
        "y": 0.3
        scaleX: 0.6
        scaleY: 0.4
        scaleZ: 0.6
      - id: plume
        "y": 0.8
        scaleX: 1
        scaleY: 1.5
        scaleZ: 1
        smokeDomain:
          resolution: 12
          heatBuoyancy: 2
          density: 1
          fire:
            ignition: 0.2
            intensity: 2
            emissionRamp: ["#ff5a10", "#ffd27a"]
          sources:
            - object: burner
              rate: 2
              temperature: 1
`

// TestRenderCameraFireLightsGround burns a smoke domain in the dark: the ground beside it is lit in the fire's color, in proportion to its intensity, and stays dark before the fire is lit or with volumes off.
func TestRenderCameraFireLightsGround(t *testing.T) {
	const size = 24
	// Looks down on the ground beside the domain.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 1.4, Y: 4}, 1, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 1.4}, math3d.Vec3{Z: -1})
	light := func(intensity string, at time.Duration, v *lightbake.VolumeOptions) math3d.Vec3 {
		built := buildTestScene(t, strings.Replace(pathtraceFireSceneYAML, "intensity: 2", "intensity: "+intensity, 1), nil)
		built.SeekTime(at)
		var sum math3d.Vec3
		for _, p := range renderVolumeScene(t, built, cam, lightbake.CameraRenderOptions{Width: size, Height: size, Samples: 64, Bounces: 1, Volumes: v}).Pix {
			sum = sum.Add(p.Scale(1.0 / (size * size)))
		}
		return sum
	}
	on := &lightbake.VolumeOptions{}
	one, two, four := light("1", time.Second, on), light("2", time.Second, on), light("4", time.Second, on)
	if !(one.X > 1e-3) || !(one.X > 1.5*one.Z) {
		t.Fatalf("fire lights the ground %v, want it orange", one)
	}
	if !(math.Abs(float64(two.X/one.X-2)) <= 0.02) || !(math.Abs(float64(four.X/one.X-4)) <= 0.08) {
		t.Errorf("fires of intensity 1, 2 and 4 light the ground %v, %v and %v", one.X, two.X, four.X)
	}
	if got := light("2", 0, on); got != (math3d.Vec3{}) {
		t.Errorf("an unlit fire lights the ground %v", got)
	}
	if got := light("2", time.Second, nil); got != (math3d.Vec3{}) {
		t.Errorf("fire lights the ground %v with volumes off", got)
	}
}

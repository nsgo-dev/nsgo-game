package lightbake

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// severalLamps are lamps near and far, strong and weak, one behind the wall, a spot light, and one that leaves out layer 2.
func severalLamps() []StaticLight {
	white := math3d.Vec3One()
	return []StaticLight{
		{Kind: LightPoint, Position: math3d.Vec3{X: -1.5, Y: 1.2, Z: 0.5}, Color: math3d.Vec3{X: 1, Y: 0.5, Z: 0.2}, Intensity: 1, Range: 3},
		{Kind: LightPoint, Position: math3d.Vec3{Y: 1, Z: -3}, Color: white, Intensity: 20},
		{Kind: LightPoint, Position: math3d.Vec3{X: 4, Y: 5, Z: 3}, Color: white, Intensity: 12, LightMask: 1},
		{Kind: LightSpot, Position: math3d.Vec3{X: -1, Y: 2.5, Z: 1.5}, Direction: math3d.Vec3{X: 0.4, Y: -1, Z: -0.6}.Norm(), InnerConeAngle: 0.3, OuterConeAngle: 0.5, Color: math3d.Vec3{X: 0.4, Y: 1, Z: 0.5}, Intensity: 8},
		{Kind: LightPoint, Position: math3d.Vec3{X: -0.5, Y: 0.4, Z: 1.3}, Color: math3d.Vec3{X: 1, Y: 0.3, Z: 0.3}, Intensity: 0.3},
		{Kind: LightPoint, Position: math3d.Vec3{X: -3, Y: 3, Z: 2}, Color: math3d.Vec3{X: 0.3, Y: 0.5, Z: 1}, Intensity: 6, Range: 8},
	}
}

// TestLampPick checks that lamps come up as often as the probability told for them, and that none is rare, however strong another one is that a wall may hide.
func TestLampPick(t *testing.T) {
	gives := []float32{3, 0.01, 1e6, 0.5, 20}
	const draws = 1 << 16
	count := make([]int, len(gives))
	pmf := make([]float32, len(gives))
	for k := range draws {
		pick := newLampPick((float32(k) + 0.5) / draws)
		for i, g := range gives {
			pick.offer(i, g)
		}
		if pick.lamp < 0 {
			t.Fatalf("draw %d picks no lamp", k)
		}
		count[pick.lamp]++
		pmf[pick.lamp] = pick.pmf()
	}
	var sum float64
	for i, n := range count {
		share := float64(n) / draws
		if !(math.Abs(share-float64(pmf[i])) <= 1e-3) {
			t.Errorf("lamp %d comes up in %v of the draws with probability %v", i, share, pmf[i])
		}
		if !(pmf[i] >= 0.99*pickedFloor/float32(len(gives))) {
			t.Errorf("lamp %d has probability %v beside a strong one", i, pmf[i])
		}
		sum += float64(pmf[i])
	}
	if !(math.Abs(sum-1) <= 1e-4) {
		t.Errorf("the probabilities add up to %v", sum)
	}
}

// TestLampsAddUp checks that a picture with several lamps, of which its paths take one at a time, is the sum of the pictures with each of them alone.
func TestLampsAddUp(t *testing.T) {
	scene := cameraParityScene(t, Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.2}, Roughness: 0.5})
	scene.Meshes, scene.Sky = scene.Meshes[:3], Sky{}
	scene.Meshes[2].Layer = 2
	mean := func(lights ...StaticLight) float64 {
		t.Helper()
		scene.Lights = lights
		img, err := renderSceneCamera(scene, cameraParityCamera(), CameraRenderOptions{Width: 20, Height: 15, Samples: 256, Bounces: 4, Seed: 5})
		if err != nil {
			t.Fatal(err)
		}
		var sum float64
		for _, c := range img.Pix {
			sum += float64(c.X + c.Y + c.Z)
		}
		return sum / float64(len(img.Pix))
	}
	all := mean(severalLamps()...)
	var alone float64
	for _, l := range severalLamps() {
		alone += mean(l)
	}
	if !(math.Abs(all-alone) <= 0.01*alone) {
		t.Errorf("all lamps give %v, each alone %v", all, alone)
	}
}

// TestRayQueryCameraPicksOneLamp holds paths that take one of several lamps where they go on from a rough surface to the CPU tracer, which picks them the same way.
func TestRayQueryCameraPicksOneLamp(t *testing.T) {
	white := math3d.Vec3One()
	for name, ball := range map[string]Material{
		"matte":  {BaseColor: math3d.Vec3{X: 0.8, Y: 0.3, Z: 0.2}, Roughness: 1},
		"mirror": {BaseColor: white, Metallic: 1, Roughness: 0.05},
		"glass":  {BaseColor: white, Roughness: 0.05, Transmission: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			scene := cameraParityScene(t, ball)
			scene.Lights = append([]StaticLight{scene.Lights[0], scene.Lights[1]}, severalLamps()...)
			scene.Meshes[2].Layer = 2
			checkCameraParity(t, scene, nil)
		})
	}
}

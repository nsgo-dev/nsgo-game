package lightbake_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestRenderCameraHairCoversRibbons checks fur a scene file declares in hair mode: before a white sky that lights nothing, which shows how much of each pixel the strands cover, both shapes have the outlines of the default ribbons.
func TestRenderCameraHairCoversRibbons(t *testing.T) {
	built := buildTestScene(t, strings.NewReplacer("#000000", "#ffffff", "intensity: 3", "intensity: 0").Replace(furBallSceneYAML), nil)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 2, Z: 3}, math3d.DegToRad(24), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	const size = 48
	render := func(o *lightbake.HairOptions) []math3d.Vec3 {
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: size, Height: size, Samples: 64, DirectOnly: true, Hair: o})
		if err != nil {
			t.Fatal(err)
		}
		return img.Pix
	}
	ribbons := render(nil)
	for _, shape := range []lightbake.HairShape{lightbake.HairRound, lightbake.HairRibbon} {
		var partial int
		var diff, bias float32
		for i, p := range render(&lightbake.HairOptions{Shape: shape}) {
			if q := ribbons[i].X; q > 0.02 && q < 0.98 {
				partial++
				diff += absDiff(p.X, q)
				bias += p.X - q
			}
		}
		diff, bias = diff/float32(partial), bias/float32(partial)
		t.Logf("shape %d: %d partly covered pixels differ by %.4f on average, %.4f in sum", shape, partial, diff, bias)
		if partial < 200 || !(diff <= 0.05) || !(absDiff(bias, 0) <= 0.01) {
			t.Errorf("shape %d: %d partly covered pixels differ from the ribbons by %v on average, %v in sum", shape, partial, diff, bias)
		}
	}
}

// TestRenderCameraHairCastShadow checks that castShadow means for fibers what it means for ribbons: on, they darken the floor beside the box's own shadow; off, they do not; only, they darken it without being seen.
func TestRenderCameraHairCastShadow(t *testing.T) {
	const w, h = 48, 32
	render := func(built *scenemodel.Built, cam *scene3d.Camera) *lightbake.CameraImage {
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Hair: &lightbake.HairOptions{}})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	for _, c := range []struct {
		mode         string
		seen, shades bool
	}{{"on", true, true}, {"off", true, false}, {"only", false, true}} {
		plain := buildTestScene(t, fmt.Sprintf(furShadowSceneYAML, c.mode), whiteMatteFS)
		furry := buildTestScene(t, fmt.Sprintf(furShadowSceneYAML, c.mode)+furShadowFurYAML, whiteMatteFS)
		dir := sunDirection(t, plain, "sun")
		// The cameras and floor points of TestRenderCameraFurCastShadow.
		center := math3d.Vec3{Y: 2}.Add(dir.Scale(2 / -dir.Y))
		down := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5, Z: center.Z - 5}, math3d.DegToRad(45), 1.5, 0.1, 100)
		down.LookAt(center, math3d.Vec3Up())
		bare, shaded := render(plain, down), render(furry, down)
		for _, dx := range []float32{-0.75, 0.75} {
			p := center.Add(math3d.Vec3{X: dx})
			f, b := blockMean(t, down, w, h, 0, p, shaded.At).Y, blockMean(t, down, w, h, 0, p, bare.At).Y
			if (f < 0.9*b) != c.shades {
				t.Errorf("castShadow %s: floor at %v is %.3f with fur, %.3f without; want it shaded: %v", c.mode, p, f, b, c.shades)
			}
		}
		up := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.5, Z: 5}, math3d.DegToRad(50), 1.5, 0.1, 100)
		up.LookAt(math3d.Vec3{Y: 3}, math3d.Vec3Up())
		magenta := 0
		for _, p := range render(furry, up).Pix {
			if min(p.X, p.Z) > 0.02 && p.Y < 0.7*min(p.X, p.Z) {
				magenta++
			}
		}
		if (magenta > 0) != c.seen {
			t.Errorf("castShadow %s: %d fur pixels seen, want any: %v", c.mode, magenta, c.seen)
		}
	}
}

// TestRenderCameraHairRefusesShadowCatcherFur checks that fur whose object is a shadow catcher is an error only when it is traced as fibers, which the catchers' second render cannot hold.
func TestRenderCameraHairRefusesShadowCatcherFur(t *testing.T) {
	built := buildTestScene(t, strings.Replace(furBallSceneYAML, "mesh: sphere\n", "mesh: sphere\n        shadowCatcher: true\n", 1), nil)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(30), 1, 0.1, 50)
	o := lightbake.CameraRenderOptions{Width: 4, Height: 4, Samples: 1, DirectOnly: true}
	if _, err := lightbake.RenderCamera(built, cam, o); err != nil {
		t.Fatalf("ribbons: %v", err)
	}
	o.Hair = &lightbake.HairOptions{}
	if _, err := lightbake.RenderCamera(built, cam, o); err == nil || !strings.Contains(err.Error(), "shadow catcher") {
		t.Errorf("fibers: error %v, want one about the shadow catcher", err)
	}
}

// TestRenderCameraHairGlowsBacklit puts the sun behind a furry ball: past its silhouette fibers pass the light on to the camera, which ribbons shaded through their root normals reflect away from it.
func TestRenderCameraHairGlowsBacklit(t *testing.T) {
	yaml := strings.ReplaceAll(strings.Replace(furBallSceneYAML, "id: sun,", "id: sun, rotY: 3.1415927,", 1), "#ff00ff", "#e0c090")
	built := buildTestScene(t, yaml, nil)
	if d := sunDirection(t, built, "sun"); !(d.Z >= 0.99) {
		t.Fatalf("the sun shines along %v, want +Z", d)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(30), 1, 0.1, 50)
	const size = 48
	center, _, _ := cam.WorldToScreen(math3d.Vec3{}, size, size)
	edge, _, _ := cam.WorldToScreen(math3d.Vec3{X: 0.55}, size, size)
	r := edge.X - center.X
	rim := func(o *lightbake.HairOptions) float32 {
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: size, Height: size, Samples: 32, Bounces: 3, Hair: o})
		if err != nil {
			t.Fatal(err)
		}
		var sum float32
		for y := range size {
			for x := range size {
				if dx, dy := float32(x)+0.5-center.X, float32(y)+0.5-center.Y; dx*dx+dy*dy > r*r {
					sum += img.At(x, y).Y
				}
			}
		}
		return sum
	}
	ribbons, round, flat := rim(nil), rim(&lightbake.HairOptions{}), rim(&lightbake.HairOptions{Shape: lightbake.HairRibbon})
	t.Logf("light past the silhouette: %.2f from ribbons, %.2f from round fibers, %.2f from flat ones", ribbons, round, flat)
	if !(round >= 2*ribbons) || !(absDiff(round, flat) <= 0.15*round) {
		t.Errorf("light past the silhouette: %v from ribbons, %v from round fibers, %v from flat ones; want fibers to glow alike", ribbons, round, flat)
	}
}

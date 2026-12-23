package lightbake_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

// rayFlagSceneYAML is a crate over a ground under a sun, FLAGS standing for more fields of the crate and GROUND of the ground.
const rayFlagSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
layers:
  - name: main
    objects:
      - id: ground
        mesh: plane
        scaleX: 8
        scaleY: 8
        scaleZ: 8
        GROUND
      - id: crate
        mesh: box
        "y": 2
        scaleX: 2
        scaleZ: 2
        FLAGS
      - id: sun
        rotX: -1.3
        light: {kind: directional, intensity: 3, shadows: true}
      - id: eye
        "y": 6
        posZ: 6
        rotX: -0.785
        camera: {fov: 50, current: true}
`

func renderRayFlags(t *testing.T, crate, ground string) *lightbake.CameraImage {
	t.Helper()
	built := buildTestScene(t, strings.NewReplacer("FLAGS", crate, "GROUND", ground).Replace(rayFlagSceneYAML), nil)
	cam, ok := built.ActiveCamera(4.0 / 3)
	if !ok {
		t.Fatal("no camera")
	}
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 24, Height: 18, Samples: 4, Bounces: 2})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func sameImage(a, b *lightbake.CameraImage) bool {
	for i := range a.Pix {
		if a.Pix[i] != b.Pix[i] {
			return false
		}
	}
	return len(a.Pix) == len(b.Pix) && len(a.Alpha) == len(b.Alpha)
}

// TestSceneRayFlagDefaults checks that spelling out the defaults renders bit for bit what leaving them out does.
func TestSceneRayFlagDefaults(t *testing.T) {
	plain := renderRayFlags(t, "", "")
	explicit := renderRayFlags(t, "rayVisibility: {camera: true, diffuse: true, glossy: true, transmission: true, shadow: true}\n        castShadow: \"on\"\n        holdout: false\n        shadowCatcher: false", "rayVisibility: {}")
	if plain.Alpha != nil || !sameImage(plain, explicit) {
		t.Error("explicit defaults change the image")
	}
}

// TestSceneRayFlags drives the tracer's flags from scene fields: hiding the crate from shadow rays, or turning its castShadow off, takes its shadow away, hiding it from the other rays leaves only the shadow, and holdout and shadowCatcher give the image an alpha channel.
func TestSceneRayFlags(t *testing.T) {
	lum := func(img *lightbake.CameraImage) (sum float64) {
		for _, c := range img.Pix {
			sum += float64(c.X)
		}
		return sum
	}
	bare := renderRayFlags(t, "visible: false", "")
	plain := renderRayFlags(t, "", "")
	off := renderRayFlags(t, "rayVisibility: {shadow: false}", "")
	if !sameImage(off, renderRayFlags(t, `castShadow: "off"`, "")) {
		t.Error("castShadow off differs from rayVisibility.shadow false")
	}
	if !(lum(off) > 1.02*lum(plain)) {
		t.Errorf("brightness %.3f without the crate's shadow and %.3f with it", lum(off), lum(plain))
	}
	shadow := renderRayFlags(t, "rayVisibility: {camera: false, diffuse: false, glossy: false, transmission: false}", "")
	if !sameImage(shadow, renderRayFlags(t, "castShadow: only", "")) {
		t.Error("castShadow only differs from hiding the crate from every ray but shadow rays")
	}
	darker := 0
	for i, c := range shadow.Pix {
		if c.X < 0.5*bare.Pix[i].X {
			darker++
		} else if !(math.Abs(float64(c.X-bare.Pix[i].X)) <= 1e-3) && !(c.X <= bare.Pix[i].X) {
			t.Fatalf("pixel %d is brighter under the shadow alone: %v, %v without it", i, c, bare.Pix[i])
		}
	}
	if darker < 10 {
		t.Errorf("only %d pixels in the shadow of an unseen crate", darker)
	}
	hole := renderRayFlags(t, "holdout: true", "")
	catch := renderRayFlags(t, "", "shadowCatcher: true")
	if hole.Alpha == nil || catch.Alpha == nil {
		t.Fatal("no alpha channel")
	}
	holes, shaded, clear := 0, 0, 0
	for i := range hole.Alpha {
		if hole.Alpha[i] == 0 && hole.Pix[i] == (math3d.Vec3{}) {
			holes++
		}
		if catch.Pix[i] == (math3d.Vec3{}) {
			if catch.Alpha[i] > 0.5 {
				shaded++
			} else if catch.Alpha[i] < 0.05 {
				clear++
			}
		}
	}
	if holes < 10 || shaded < 5 || clear < 100 {
		t.Errorf("%d pixels cut out, %d shadowed and %d clear", holes, shaded, clear)
	}
}

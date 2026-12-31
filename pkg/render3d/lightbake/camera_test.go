package lightbake_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// cornerSceneYAML is the repro scene from issue #3244: a red wall beside a crate on a floor under a gradient sky and a sun, with no lightmap blocks.
const cornerSceneYAML = `version: 4
environment:
  sky:
    kind: gradient
    zenith: "#6f9fe0"
    horizon: "#d8e4f0"
    ground: "#3a3530"
  tonemapping: aces
  exposure: 1
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        "y": -0.1
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
      - id: red_wall
        mesh: box
        x: -1.5
        "y": 1
        scaleX: 0.2
        scaleY: 2
        scaleZ: 3
        material: materials/red.material.yaml
      - id: crate
        mesh: box
        "y": 0.5
      - id: sun
        rotX: -0.9
        rotY: 0.6
        light:
          kind: directional
          color: "#fff4e0"
          intensity: 3
      - id: cam
        "y": 1.6
        posZ: 5
        rotX: -0.25
        camera:
          fov: 45
          current: true
`

func buildCornerScene(t *testing.T, sceneYAML string) *scenemodel.Built {
	t.Helper()
	mfs := fstest.MapFS{
		"materials/red.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#c0301e'\nroughness: 1\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// TestRenderCameraImageCornerGolden renders the issue's repro scene, which has no lightmap blocks: the red wall bleeds red onto the floor beside it.
func TestRenderCameraImageCornerGolden(t *testing.T) {
	built := buildCornerScene(t, cornerSceneYAML)
	const w, h = 96, 54
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, Bounces: 2, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	assertGoldenImage(t, gametest.GoldenPath("", "pathtrace_corner"), img)
}

// TestRenderCameraImageRoomGolden path-traces the baked-room scene, without baking it, from the camera the rasterized golden uses.
func TestRenderCameraImageRoomGolden(t *testing.T) {
	mfs, doc, err := bakedRoomProjectFS()
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 96, 72
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.85, Z: 4.5}, math3d.DegToRad(52), float32(w)/float32(h), 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1.55, Z: -0.6}, math3d.Vec3Up())
	img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, Bounces: 2, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	assertGoldenImage(t, gametest.GoldenPath("", "pathtrace_room"), img)
}

// TestRenderCameraIncludesLightsWithBakeOff checks that bake: off, which only keeps a light out of lightmap bakes, does not keep it out of a camera render: a plane lit by a bake: off point light path-traces exactly as with bake: dynamic and matches the rasterizer, which renders both alike.
func TestRenderCameraIncludesLightsWithBakeOff(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
      - id: bulb
        "y": 2
        light:
          kind: point
          intensity: 20
          range: 20
          bake: %s
`
	const w, h = 64, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 6, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Seed: 3}
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	trace := func(bake string) *lightbake.CameraImage {
		t.Helper()
		img, err := lightbake.RenderCamera(buildCornerScene(t, fmt.Sprintf(scene, bake)), cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	off, dynamic := trace("off"), trace("dynamic")
	if !slices.Equal(off.Pix, dynamic.Pix) {
		t.Fatal("bake: off and bake: dynamic lights path-trace differently")
	}
	ir, err := scenemodel.NewImageRenderer(buildCornerScene(t, fmt.Sprintf(scene, "off")), scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	raster, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []math3d.Vec3{{}, {X: 1.5}, {X: -2, Z: 1.5}} {
		sp, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("%v is off screen", p)
		}
		x, y := int(sp.X), int(sp.Y)
		c := raster.At(x, y)
		r, tr := luminance(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}), luminance(off.At(x, y))
		t.Logf("floor at %v: pathtrace %.4f, raster %.4f", p, tr, r)
		if !(r > 0.01) {
			t.Fatalf("floor at %v: raster %.4f, want the bake: off light to light it", p, r)
		}
		if d := tr/r - 1; !(d <= 0.04) || !(d >= -0.04) {
			t.Errorf("floor at %v: pathtrace %.4f, raster %.4f: want within 4%%", p, tr, r)
		}
	}
}

func TestRenderCameraRejectsNilInputs(t *testing.T) {
	opts := lightbake.CameraRenderOptions{Width: 1, Height: 1}
	if _, err := lightbake.RenderCamera(nil, scene3d.NewPerspectiveCamera(math3d.Vec3{}, 1, 1, 0.1, 10), opts); err == nil {
		t.Error("nil built: want error")
	}
	if _, err := lightbake.RenderCameraImage(buildCornerScene(t, cornerSceneYAML), nil, opts); err == nil {
		t.Error("nil camera: want error")
	}
}

func TestRenderCameraHonorsLightTemperatureAndSkyRotation(t *testing.T) {
	const warmScene = `version: 4
environment:
  sky:
    kind: gradient
    zenith: "#0000ff"
    horizon: "#00ff00"
    ground: "#ff0000"
    rotation: [0, 0, 180]
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        scaleX: 20
        scaleY: 0.2
        scaleZ: 20
      - id: sun
        rotX: -1.5
        light:
          kind: directional
          color: "#ffffff"
          temperature: 2700
          intensity: 3
`
	built := buildCornerScene(t, warmScene)
	// Look down at the lit floor: a 2700K warm light must produce R > B.
	down := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3, Z: 0.1}, math3d.DegToRad(40), 1, 0.1, 50)
	down.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	floorImg, err := lightbake.RenderCamera(built, down, lightbake.CameraRenderOptions{Width: 4, Height: 4, Samples: 1, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	px := floorImg.At(2, 2)
	if !(px.X > px.Z && px.Z > 0) {
		t.Fatalf("2700K floor radiance = %v, want warm tint with R > B > 0", px)
	}
	// Look straight up at the 180-degree Z-rotated gradient sky: +Y reads the ground color (#ff0000), not zenith (#0000ff).
	up := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3}, math3d.DegToRad(20), 1, 0.1, 50)
	up.LookAt(math3d.Vec3{Y: 10}, math3d.Vec3{Z: 1})
	skyImg, err := lightbake.RenderCamera(built, up, lightbake.CameraRenderOptions{Width: 4, Height: 4, Samples: 1, DirectOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	skyPx := skyImg.At(2, 2)
	if !(skyPx.X > 0.5 && skyPx.Z < 0.05) {
		t.Fatalf("upside-down gradient sky at +Y = %v, want red ground color", skyPx)
	}
}

// skyShadowSceneYAML is a floor under a floating slab that shadows it from a directional sun, lit by a gradient sky and dim ambient light (issue #3756). %s is spliced into the environment.
const skyShadowSceneYAML = `version: 4
environment:
  sky:
    kind: gradient
  ambientIntensity: 0.15
%s
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        "y": -0.1
        scaleX: 20
        scaleY: 0.2
        scaleZ: 20
      - id: slab
        mesh: box
        "y": 3
        scaleX: 1.5
        scaleY: 0.2
        scaleZ: 1.5
      - id: sun
        rotX: -1.2
        light:
          kind: directional
          intensity: 3
          shadows: true
`

// TestRenderCameraSkyLightingMatchesRasterizer checks that the path tracer lights a gradient-sky scene as the rasterizer does: the sky adds light only through iblIntensity, so the ratio of the floor's luminance in the slab's shadow to its luminance in the sun agrees between the two renderers, with and without image-based lighting.
func TestRenderCameraSkyLightingMatchesRasterizer(t *testing.T) {
	const w, h = 48, 48
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 12, Z: -1}, math3d.DegToRad(40), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3{Z: -1})
	// The sun travels along (0, -sin 1.2, -cos 1.2), so the slab's shadow is centered about 1.13 m toward -Z from the origin.
	shadowPt := math3d.Vec3{Z: -1.13}
	litPt := math3d.Vec3{X: 3, Z: -1.13}
	pixel := func(p math3d.Vec3) (int, int) {
		s, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("%v is off screen", p)
		}
		return int(s.X), int(s.Y)
	}
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	// patch averages the 3x3 pixels around p.
	patch := func(p math3d.Vec3, at func(x, y int) math3d.Vec3) float32 {
		cx, cy := pixel(p)
		var sum float32
		for y := cy - 1; y <= cy+1; y++ {
			for x := cx - 1; x <= cx+1; x++ {
				sum += luminance(at(x, y))
			}
		}
		return sum / 9
	}
	for _, tc := range []struct {
		name, env string
	}{
		{"no IBL", ""},
		{"iblIntensity 0.6", "  iblIntensity: 0.6"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildCornerScene(t, fmt.Sprintf(skyShadowSceneYAML, tc.env))
			traced, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 256, Bounces: 1, Seed: 7})
			if err != nil {
				t.Fatal(err)
			}
			tracedRatio := patch(shadowPt, traced.At) / patch(litPt, traced.At)

			ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
			if err != nil {
				t.Fatal(err)
			}
			defer ir.Close()
			raster, err := ir.RenderLinear(cam)
			if err != nil {
				t.Fatal(err)
			}
			rasterAt := func(x, y int) math3d.Vec3 {
				c := raster.At(x, y)
				return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
			}
			rasterRatio := patch(shadowPt, rasterAt) / patch(litPt, rasterAt)

			t.Logf("shadow/lit luminance: pathtrace %.3f, raster %.3f", tracedRatio, rasterRatio)
			if !(rasterRatio > 0 && rasterRatio < 0.9) {
				t.Fatalf("raster shadow/lit ratio %.3f: the sun's shadow is missing", rasterRatio)
			}
			if d := tracedRatio - rasterRatio; !(d <= 0.05) || !(d >= -0.05) {
				t.Fatalf("pathtrace shadow/lit ratio %.3f, raster %.3f: want within 0.05", tracedRatio, rasterRatio)
			}
		})
	}
}

// studioBallSceneYAML is a matte ball under a studio sky and no lamp (issue #5299).
const studioBallSceneYAML = `version: 4
environment:
  sky:
    kind: studio
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - id: ball
        mesh: sphere
        material: materials/red.material.yaml
`

// TestRenderCameraStudioSkyMatchesRasterizer checks that a studio sky, the only light of the scene, lights a ball in the path tracer as in the rasterizer, and stands behind it.
func TestRenderCameraStudioSkyMatchesRasterizer(t *testing.T) {
	const w, h = 48, 48
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1, Z: 3}, math3d.DegToRad(30), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	built := buildCornerScene(t, studioBallSceneYAML)
	traced, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 256, Bounces: 1, Seed: 7})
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
	for _, r := range []struct {
		name   string
		x0, y0 int
	}{{"top of the ball", 20, 14}, {"middle of the ball", 20, 20}, {"foot of the ball", 20, 28}, {"backdrop", 0, 0}} {
		var pt, ra float32
		for y := r.y0; y < r.y0+8; y++ {
			for x := r.x0; x < r.x0+8; x++ {
				p, c := traced.At(x, y), raster.At(x, y)
				pt += 0.2126*p.X + 0.7152*p.Y + 0.0722*p.Z
				ra += 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
			}
		}
		t.Logf("%s: pathtrace %.3f, raster %.3f", r.name, pt/64, ra/64)
		if !(ra > 0) || !(pt > 0.9*ra && pt < 1.1*ra) {
			t.Errorf("%s: pathtrace %.3f, raster %.3f", r.name, pt/64, ra/64)
		}
	}
}

// areaShadowSceneYAML is a unit cube on a floor under a square area light 4 m up and 1.5 m toward -X, facing down, so the cube's shadow falls toward +X (issue #3760). The %g verbs are the light's width, height and intensity.
const areaShadowSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        "y": -0.1
        scaleX: 20
        scaleY: 0.2
        scaleZ: 20
      - id: cube
        mesh: box
        "y": 0.5
      - id: panel
        x: -1.5
        "y": 4
        rotX: -1.5707963
        light:
          kind: area
          size: [%g, %g]
          intensity: %g
`

// TestRenderCameraAreaLightShadowAndIntensity checks that RenderCamera lights a scene with an area light, that the cube's shadow on the floor has a penumbra that widens with the light's size, and that the unshadowed floor matches the rasterizer's area light shading.
func TestRenderCameraAreaLightShadowAndIntensity(t *testing.T) {
	const w, h = 160, 160
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 8, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	at := func(img *lightbake.CameraImage, p math3d.Vec3) float32 {
		s, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("%v is off screen", p)
		}
		return luminance(img.At(int(s.X), int(s.Y)))
	}
	// render path-traces the scene, and the floor alone when withCube is false.
	render := func(size, intensity float32, withCube bool) *lightbake.CameraImage {
		t.Helper()
		built := buildCornerScene(t, fmt.Sprintf(areaShadowSceneYAML, size, size, intensity))
		built.Objects["cube"].SetVisible(withCube)
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 128, DirectOnly: true, Seed: 11})
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	if dark := render(1, 0, true); at(dark, math3d.Vec3{X: 3}) != 0 {
		t.Fatal("an area light of intensity 0 lit the floor")
	}
	// penumbra counts the floor samples along +X past the cube's edge where the cube passes between 10% and 90% of the light the bare floor gets.
	penumbra := func(size float32) int {
		shadowed, bare := render(size, 60, true), render(size, 60, false)
		n := 0
		for x := float32(0.55); x <= 3.5; x += 0.025 {
			p := math3d.Vec3{X: x}
			if v := at(shadowed, p) / at(bare, p); v > 0.1 && v < 0.9 {
				n++
			}
		}
		// The cube's top edge at x = 0.5 throws the small light's umbra to about x = 1.17.
		if v := at(shadowed, math3d.Vec3{X: 0.8}) / at(bare, math3d.Vec3{X: 0.8}); !(size >= 1) && !(v < 0.1) {
			t.Fatalf("size %g: floor at x = 0.8 gets %.3f of the bare floor's light, want the cube's umbra", size, v)
		}
		return n
	}
	ps, pl := penumbra(0.4), penumbra(2.4)
	t.Logf("penumbra samples (2.5 cm apart): size 0.4 -> %d, size 2.4 -> %d", ps, pl)
	if !(pl > 3*ps && ps > 0) {
		t.Fatalf("penumbra samples %d (size 0.4) and %d (size 2.4): want the larger light's penumbra over three times as wide", ps, pl)
	}

	// The scene leaves the light's shadows off, so the rasterizer is compared only where the cube does not shadow the floor, averaging 3x3 pixels. Its specular term is Karis' representative-point approximation, which accounts for the few percent left.
	traced := render(2.4, 60, true)
	built := buildCornerScene(t, fmt.Sprintf(areaShadowSceneYAML, 2.4, 2.4, 60.0))
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatal(err)
	}
	defer ir.Close()
	raster, err := ir.RenderLinear(cam)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []math3d.Vec3{{X: -1.5}, {X: -3, Z: 2.5}, {Z: -3.5}} {
		s, _, _ := cam.WorldToScreen(p, w, h)
		var r, tr float32
		for y := int(s.Y) - 1; y <= int(s.Y)+1; y++ {
			for x := int(s.X) - 1; x <= int(s.X)+1; x++ {
				c := raster.At(x, y)
				r += luminance(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
				tr += luminance(traced.At(x, y))
			}
		}
		t.Logf("floor at %v: pathtrace %.4f, raster %.4f", p, tr/9, r/9)
		if d := tr/r - 1; !(d <= 0.04) || !(d >= -0.04) {
			t.Errorf("floor at %v: pathtrace %.4f, raster %.4f: want within 4%%", p, tr/9, r/9)
		}
	}
}

// TestRasterAreaLightShadowMatchesPathTrace checks that the rasterizer's soft shadow of an area light with shadows: true widens with the light's size and follows the path-traced penumbra across the floor past the cube (issue #3761).
func TestRasterAreaLightShadowMatchesPathTrace(t *testing.T) {
	const w, h = 160, 160
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 8, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	pixel := func(p math3d.Vec3) (int, int) {
		s, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("%v is off screen", p)
		}
		return int(s.X), int(s.Y)
	}
	scene := func(size float32, withCube bool) *scenemodel.Built {
		t.Helper()
		yaml := strings.Replace(fmt.Sprintf(areaShadowSceneYAML, size, size, 60.0), "          intensity: 60\n", "          intensity: 60\n          shadows: true\n", 1)
		built := buildCornerScene(t, yaml)
		built.Objects["cube"].SetVisible(withCube)
		return built
	}
	raster := func(size float32, withCube bool) func(math3d.Vec3) float32 {
		t.Helper()
		ir, err := scenemodel.NewImageRenderer(scene(size, withCube), scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
		if err != nil {
			t.Fatal(err)
		}
		defer ir.Close()
		img, err := ir.RenderLinear(cam)
		if err != nil {
			t.Fatal(err)
		}
		return func(p math3d.Vec3) float32 {
			x, y := pixel(p)
			c := img.At(x, y)
			return luminance(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
		}
	}
	traced := func(size float32, withCube bool) func(math3d.Vec3) float32 {
		t.Helper()
		img, err := lightbake.RenderCamera(scene(size, withCube), cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 128, DirectOnly: true, Seed: 11})
		if err != nil {
			t.Fatal(err)
		}
		return func(p math3d.Vec3) float32 {
			x, y := pixel(p)
			return luminance(img.At(x, y))
		}
	}
	// profile samples the floor's shadowed / bare ratio every 2.5 cm along +X past the cube's edge, and counts the samples between 10% and 90% as the penumbra.
	profile := func(render func(float32, bool) func(math3d.Vec3) float32, size float32) ([]float32, int) {
		shadowed, bare := render(size, true), render(size, false)
		var ratios []float32
		n := 0
		for x := float32(0.55); x <= 2.5; x += 0.025 {
			p := math3d.Vec3{X: x}
			v := shadowed(p) / bare(p)
			ratios = append(ratios, v)
			if v > 0.1 && v < 0.9 {
				n++
			}
		}
		return ratios, n
	}
	var widths [2]int
	for i, size := range []float32{0.4, 2.4} {
		r, rn := profile(raster, size)
		p, pn := profile(traced, size)
		var diff float32
		for j := range r {
			diff += max(r[j]-p[j], p[j]-r[j])
		}
		diff /= float32(len(r))
		t.Logf("size %g: penumbra samples raster %d, path trace %d; mean |raster - path trace| %.3f", size, rn, pn, diff)
		if !(diff <= 0.08) {
			t.Errorf("size %g: the raster shadow profile differs from the path trace by %.3f on average, want at most 0.08", size, diff)
		}
		widths[i] = rn
	}
	if !(widths[1] > 3*widths[0] && widths[0] > 0) {
		t.Fatalf("raster penumbra samples %d (size 0.4) and %d (size 2.4): want the larger light's penumbra over three times as wide", widths[0], widths[1])
	}
}

// TestRenderCameraReportsUnsupportedLightKinds checks that RenderCamera refuses a light it cannot evaluate instead of rendering without it.
func TestRenderCameraReportsUnsupportedLightKinds(t *testing.T) {
	built := buildCornerScene(t, fmt.Sprintf(areaShadowSceneYAML, 1.0, 1.0, 10.0))
	built.Lights[0].Doc.Kind = "laser"
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5}, 1, 1, 0.1, 50)
	_, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 1, Height: 1})
	if err == nil || !strings.Contains(err.Error(), `"panel"`) || !strings.Contains(err.Error(), `"laser"`) {
		t.Fatalf("err = %v, want an error naming the light and its kind", err)
	}
}

// materialSphereSceneYAML is a sphere with materials/ball.material.yaml in front of a backdrop wall, lit by one directional light from the upper left that throws the sphere's shadow off the part of the wall seen through or around it (issue #3759).
const materialSphereSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: wall
        mesh: box
        posZ: -3.1
        scaleX: 14
        scaleY: 14
        scaleZ: 0.2
        material: materials/wall.material.yaml
      - id: ball
        mesh: sphere
        material: materials/ball.material.yaml
      - id: sun
        rotX: -0.45
        rotY: -0.9
        light:
          kind: directional
          intensity: 3
`

// TestRenderCameraMaterialsMatchRasterizer renders a metal, a plastic, a clearcoated, a glass, a sheen and a subsurface sphere under one directional light with RenderCamera and the rasterizer, and checks that the sphere's mean luminance relative to the lit wall beside it, and its red-to-green balance, agree between the two. Every sphere but glass renders direct light only, since the rasterizer adds no indirect light without an environment; glass traces 4 bounces to refract through the sphere to the wall.
func TestRenderCameraMaterialsMatchRasterizer(t *testing.T) {
	const w, h = 96, 96
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(28), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	// The sphere's disk on screen, shrunk to 80% of its radius so silhouette pixels, which the renderers antialias differently, stay out.
	center, _, _ := cam.WorldToScreen(math3d.Vec3{}, w, h)
	edge, _, _ := cam.WorldToScreen(math3d.Vec3{X: 0.5}, w, h)
	radius := 0.8 * (edge.X - center.X)
	type stats struct {
		ball math3d.Vec3
		wall float32
	}
	measure := func(at func(x, y int) math3d.Vec3) stats {
		var s stats
		var n float32
		for y := range h {
			for x := range w {
				dx, dy := float32(x)+0.5-center.X, float32(y)+0.5-center.Y
				if dx*dx+dy*dy < radius*radius {
					s.ball = s.ball.Add(at(x, y))
					n++
				}
			}
		}
		s.ball = s.ball.Scale(1 / n)
		// A 5x5 patch of wall to the sphere's upper left, out of its shadow.
		wx, wy := int(center.X-1.6*radius), int(center.Y-1.6*radius)
		for y := wy - 2; y <= wy+2; y++ {
			for x := wx - 2; x <= wx+2; x++ {
				s.wall += luminance(at(x, y)) / 25
			}
		}
		return s
	}
	for _, tc := range []struct {
		name, material string
		bounces        int
	}{
		{"gold", "baseColor: '#ffc356'\nmetallic: 1\nroughness: 0.35\n", 0},
		{"plastic", "baseColor: '#c0201a'\nroughness: 0.4\n", 0},
		{"clearcoat", "baseColor: '#1a40c0'\nroughness: 0.7\nclearcoat: 1\nclearcoatRoughness: 0.15\n", 0},
		{"glass", "baseColor: '#ffffff'\nroughness: 0.05\ntransmission: 1\nior: 1.5\n", 4},
		{"sheen", "baseColor: '#401030'\nroughness: 0.8\nsheen: {color: '#ffd0e0', strength: 0.9, roughness: 0.4}\n", 0},
		{"subsurface", "baseColor: '#f0d0b0'\nroughness: 0.6\nsubsurface: {amount: 0.6, color: '#ff5a3c', radius: 0.05}\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mfs := fstest.MapFS{
				"materials/wall.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#b0b0b0'\nroughness: 1\n")},
				"materials/ball.material.yaml": {Data: []byte("type: material\nversion: 1\n" + tc.material)},
			}
			doc, err := sceneformat.Parse([]byte(materialSphereSceneYAML))
			if err != nil {
				t.Fatal(err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
			if err != nil {
				t.Fatal(err)
			}
			opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 9}
			if tc.bounces > 0 {
				opts = lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 128, Bounces: tc.bounces, Seed: 9}
			}
			traced, err := lightbake.RenderCamera(built, cam, opts)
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
			ts := measure(traced.At)
			rs := measure(func(x, y int) math3d.Vec3 {
				c := raster.At(x, y)
				return math3d.Vec3{X: c[0], Y: c[1], Z: c[2]}
			})
			tracedRatio, rasterRatio := luminance(ts.ball)/ts.wall, luminance(rs.ball)/rs.wall
			t.Logf("sphere/wall luminance: pathtrace %.3f, raster %.3f (%+.1f%%); sphere red/green: pathtrace %.3f, raster %.3f", tracedRatio, rasterRatio, 100*(tracedRatio/rasterRatio-1), ts.ball.X/ts.ball.Y, rs.ball.X/rs.ball.Y)
			if !(tracedRatio > 0.05) {
				t.Fatalf("pathtraced sphere/wall luminance %.3f: the sphere renders black", tracedRatio)
			}
			if d := tracedRatio/rasterRatio - 1; !(d <= 0.05) || !(d >= -0.05) {
				t.Errorf("sphere/wall luminance: pathtrace %.3f, raster %.3f, want within 5%%", tracedRatio, rasterRatio)
			}
			if d := (ts.ball.X/ts.ball.Y)/(rs.ball.X/rs.ball.Y) - 1; !(d <= 0.05) || !(d >= -0.05) {
				t.Errorf("sphere red/green: pathtrace %.3f, raster %.3f, want within 5%%", ts.ball.X/ts.ball.Y, rs.ball.X/rs.ball.Y)
			}
		})
	}
}

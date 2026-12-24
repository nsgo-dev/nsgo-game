package lightbake_test

import (
	"fmt"
	"image"
	"image/color"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// billboardSceneYAML is a white floor and a grey wall behind it under a sun from above and in front, with a black sky, no ambient light and no tone mapping. In front of the wall stand a sprite (fx/sheet.png, two 20x20 frames at 1 fps, so frame 1 from 1 s) and a white billboarded label with a black outline; a second sprite lies flat 1 m over the floor, where it would shade the floor if it cast a shadow.
const billboardSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 12, scaleZ: 12, material: materials/white.material.yaml}
      - {id: wall, mesh: plane, posZ: -3, "y": 3, rotX: 1.5708, scaleX: 12, scaleZ: 6, material: materials/white.material.yaml, tint: "#808080"}
      - {id: sprite, x: -1.5, "y": 1.2, sprite3d: {texture: fx/sheet.png, frames: [2, 1], fps: 1, pixelSize: 0.05}}
      - {id: sign, x: 1.2, "y": 1.4, label3d: {text: "EXIT", size: 0.8, billboard: true, outline: "#000000"}}
      - {id: cloud, x: 0, "y": 1, posZ: 2, rotX: -1.5708, sprite3d: {texture: fx/sheet.png, frames: [2, 1], billboard: fixed, pixelSize: 0.05}}
      - {id: sun, rotX: -1.1, light: {kind: directional, intensity: 2}}
`

// spriteSheet is two 20x20 frames: frame 0 opaque red, frame 1 opaque blue on its left half and transparent on its right.
func spriteSheet() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 20 {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, A: 255})
			if x < 10 {
				img.SetNRGBA(20+x, y, color.NRGBA{B: 255, A: 255})
			}
		}
	}
	return img
}

// TestRenderCameraTracesLabelsAndSprites checks #3816's repro: a sprite and a billboarded label path-trace where and in the colors the rasterizer draws them, the sprite showing the same frame for the same scene time and the background through its transparent texels, and a sprite casts no shadow, as the rasterizer's shadow pass leaves billboards out.
func TestRenderCameraTracesLabelsAndSprites(t *testing.T) {
	mfs := fstest.MapFS{"fx/sheet.png": {Data: encodePNG(t, spriteSheet())}}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	built := buildTestScene(t, billboardSceneYAML, mfs)
	built.SeekTime(1500 * time.Millisecond)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.5, Z: 6}, math3d.DegToRad(50), 1.5, 0.1, 100)
	cam.LookAt(math3d.Vec3{Y: 1.2}, math3d.Vec3Up())
	const w, h = 192, 128
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	dir := sunDirection(t, built, "sun")
	shadowUnder := math3d.Vec3{Y: 1, Z: 2}.Add(dir.Scale(1 / -dir.Y))
	for _, p := range []struct {
		name string
		at   math3d.Vec3
	}{
		{"sprite's opaque blue half", math3d.Vec3{X: -1.75, Y: 1.2}},
		{"wall through the sprite's transparent half", math3d.Vec3{X: -1.25, Y: 1.2}},
		{"floor where the floating sprite would shade it", shadowUnder},
	} {
		tr, ra := blockMean(t, cam, w, h, 1, p.at, img.At), blockMean(t, cam, w, h, 1, p.at, raster)
		t.Logf("%s: pathtrace %.3f, raster %.3f", p.name, tr, ra)
		if !channelsMatch(tr, ra) {
			t.Errorf("%s: pathtrace %.3f, want the rasterizer's %.3f within 5%%", p.name, tr, ra)
		}
	}
	if c := blockMean(t, cam, w, h, 1, math3d.Vec3{X: -1.75, Y: 1.2}, img.At); !(c.Z > 10*c.X) {
		t.Errorf("sprite path-traces %.3f, want frame 1's blue", c)
	}
	if c := blockMean(t, cam, w, h, 1, math3d.Vec3{X: -1.25, Y: 1.2}, img.At); !(c.X > 0.05) {
		t.Errorf("wall through the sprite's transparent half path-traces %.3f, want it lit", c)
	}

	// The label's white letters on the grey wall: nearly every letter pixel either renderer draws lies within a pixel of one the other draws.
	white := func(c math3d.Vec3) bool { return c.X > 0.6 && c.Y > 0.6 && c.Z > 0.6 }
	x0, y0, x1, y1 := screenRect(t, cam, w, h, math3d.Vec3{X: 0.2, Y: 0.9}, math3d.Vec3{X: 2.2, Y: 1.9})
	traced, drawn := make([]bool, w*h), make([]bool, w*h)
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			traced[y*w+x], drawn[y*w+x] = white(img.At(x, y)), white(raster(x, y))
		}
	}
	nt, tNear := pixelsNear(w, h, traced, drawn)
	nd, dNear := pixelsNear(w, h, drawn, traced)
	t.Logf("label pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones)", nt, tNear, nd, dNear)
	if nd < 40 || !(float64(tNear) >= 0.95*float64(nt)) || !(float64(dNear) >= 0.95*float64(nd)) {
		t.Errorf("label pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones); want at least 40 rasterized and 95%% of each near the other's", nt, tNear, nd, dNear)
	}
}

// screenRect returns the pixel rectangle cam projects the box between world points a and b to, clamped to the image.
func screenRect(t *testing.T, cam *scene3d.Camera, w, h int, a, b math3d.Vec3) (x0, y0, x1, y1 int) {
	t.Helper()
	sa, _, okA := cam.WorldToScreen(a, float32(w), float32(h))
	sb, _, okB := cam.WorldToScreen(b, float32(w), float32(h))
	if !okA || !okB {
		t.Fatalf("%v or %v is off screen", a, b)
	}
	x0, x1 = max(int(min(sa.X, sb.X)), 0), min(int(max(sa.X, sb.X)), w-1)
	y0, y1 = max(int(min(sa.Y, sb.Y)), 0), min(int(max(sa.Y, sb.Y)), h-1)
	return x0, y0, x1, y1
}

// pixelsNear counts the pixels set in a, and those of them with a pixel set in b within one pixel, so antialiased edges, which differ between the renderers, do not count as misses.
func pixelsNear(w, h int, a, b []bool) (set, near int) {
	for y := range h {
		for x := range w {
			if !a[y*w+x] {
				continue
			}
			set++
		search:
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if xx, yy := x+dx, y+dy; xx >= 0 && xx < w && yy >= 0 && yy < h && b[yy*w+xx] {
						near++
						break search
					}
				}
			}
		}
	}
	return set, near
}

// furSceneYAML is a blue box covered in fur that runs from orange at the root to yellow at the tip, on a white floor under a sun from the front-left, with a black sky, no ambient light and no tone mapping.
const furSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 12, scaleZ: 12, material: materials/white.material.yaml}
      - {id: furry, mesh: box, "y": 0.6, material: materials/blue.material.yaml, fur: {count: 1500, seed: 3, length: 0.25, rootWidth: 0.05, tipWidth: 0.03, rootColor: "#ff6000", tipColor: "#ffe000", segments: 3}}
      - {id: sun, rotX: -0.8, rotY: -0.6, light: {kind: directional, intensity: 2}}
`

// TestRenderCameraTracesFur checks that fur path-traces as the rasterizer draws it: its orange-to-yellow strands cover the same pixels around the blue box, at similar mean color, and shade the floor around it.
func TestRenderCameraTracesFur(t *testing.T) {
	mfs := fstest.MapFS{"materials/blue.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#3050ff'\nroughness: 1\nior: 1\n")}}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	// The box's color is its material's, not a tint, which would multiply the fur's colors too.
	built := buildTestScene(t, furSceneYAML, mfs)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 2, Z: 3}, math3d.DegToRad(45), 1.5, 0.1, 100)
	cam.LookAt(math3d.Vec3{Y: 0.6}, math3d.Vec3Up())
	const w, h = 192, 128
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	// Fur is warm (red over blue), the box is blue and the floor white or shaded grey.
	furry := func(c math3d.Vec3) bool { return c.X > 0.02 && c.X > 2*c.Z }
	traced, drawn := make([]bool, w*h), make([]bool, w*h)
	var sumT, sumD math3d.Vec3
	for y := range h {
		for x := range w {
			a, b := img.At(x, y), raster(x, y)
			traced[y*w+x], drawn[y*w+x] = furry(a), furry(b)
			if traced[y*w+x] {
				sumT = sumT.Add(a)
			}
			if drawn[y*w+x] {
				sumD = sumD.Add(b)
			}
		}
	}
	nt, tNear := pixelsNear(w, h, traced, drawn)
	nd, dNear := pixelsNear(w, h, drawn, traced)
	t.Logf("fur pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones)", nt, tNear, nd, dNear)
	if nd < 200 || !(float64(tNear) >= 0.9*float64(nt)) || !(float64(dNear) >= 0.9*float64(nd)) {
		t.Fatalf("fur pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones); want at least 200 rasterized and 90%% of each near the other's", nt, tNear, nd, dNear)
	}
	meanT, meanD := sumT.Scale(1/float32(nt)), sumD.Scale(1/float32(nd))
	t.Logf("mean fur color: pathtrace %.3f, raster %.3f", meanT, meanD)
	// Dense strands shade each other exactly in the path tracer, while the rasterizer's biased shadow map lets most of that light through, so the path-traced fur is up to about 15% darker; with a fifth of the strands the two agree within 9%.
	if !(meanT.Y > 0.3*meanT.X && meanT.Z < 0.2*meanT.X) || !(absDiff(meanT.X, meanD.X) <= 0.2*meanD.X) || !(absDiff(meanT.Y, meanD.Y) <= 0.2*meanD.Y) {
		t.Errorf("mean fur color: pathtrace %.3f, want orange to yellow within 20%% of the rasterizer's %.3f", meanT, meanD)
	}
}

func absDiff(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

// furShadowSceneYAML is a white floor under a sun shining down and toward -Z, with a black sky, no ambient light and no tone mapping, and a white box 2 m up whose castShadow fills in %s and covers its fur too; furShadowFurYAML, appended, gives the box magenta fur 0.4 m long.
const furShadowSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 16, scaleZ: 16, material: materials/white.material.yaml}
      - {id: sun, rotX: -0.7, light: {kind: directional, intensity: 2}}
      - id: box
        mesh: box
        "y": 2
        castShadow: %s
`

const furShadowFurYAML = `        fur: {count: 3000, seed: 5, length: 0.4, rootWidth: 0.03, tipWidth: 0.015, rootColor: "#ff00ff", tipColor: "#ff00ff", segments: 3}
`

// TestRenderCameraFurCastShadow checks that fur casts shadows as its castShadow says, as the rasterizer draws it: on, the floor beside the box's shadow is darker under the strands' shadow; off, it is as lit there as without fur; only, the strands still shade it but no camera ray sees them, as the rasterizer draws such fur into its shadow passes and not its main pass.
func TestRenderCameraFurCastShadow(t *testing.T) {
	for _, tc := range []struct {
		mode            string
		shadow, visible bool
	}{
		{"on", true, true},
		{"off", false, true},
		{"only", true, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			plainBuilt := buildTestScene(t, fmt.Sprintf(furShadowSceneYAML, tc.mode), whiteMatteFS)
			built := buildTestScene(t, fmt.Sprintf(furShadowSceneYAML, tc.mode)+furShadowFurYAML, whiteMatteFS)
			if len(built.Furs) != 1 {
				t.Fatalf("built %d furs, want 1", len(built.Furs))
			}
			dir := sunDirection(t, built, "sun")
			// The box's shadow is centered here, with the camera on its far side from the box, so no strand stands between the camera and the floor around it.
			center := math3d.Vec3{Y: 2}.Add(dir.Scale(2 / -dir.Y))
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5, Z: center.Z - 5}, math3d.DegToRad(45), 1.5, 0.1, 100)
			cam.LookAt(center, math3d.Vec3Up())
			const w, h = 96, 64
			opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 1}
			plain, err := lightbake.RenderCamera(plainBuilt, cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			furred, err := lightbake.RenderCamera(built, cam, opts)
			if err != nil {
				t.Fatal(err)
			}
			// From the sun's side, looking up at the box, the strands facing the camera are lit magenta, a hue nothing else in the scene has.
			up := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.5, Z: 5}, math3d.DegToRad(50), 1.5, 0.1, 100)
			up.LookAt(math3d.Vec3{Y: 3}, math3d.Vec3Up())
			seenUp, err := lightbake.RenderCamera(built, up, opts)
			if err != nil {
				t.Fatal(err)
			}
			magenta := 0
			for y := range h {
				for x := range w {
					if c := seenUp.At(x, y); c.X > 0.02 && c.Z > 0.02 && c.Y < 0.25*min(c.X, c.Z) {
						magenta++
					}
				}
			}
			t.Logf("%d magenta fur pixels seen from the sun's side", magenta)
			if seen := magenta > 0; seen != tc.visible {
				t.Errorf("%d magenta fur pixels seen from the sun's side, want any: %v", magenta, tc.visible)
			}
			// Floor points beside the box's shadow, which only the strands' shadow can reach.
			for _, dx := range []float32{-0.75, 0.75} {
				p := center.Add(math3d.Vec3{X: dx})
				f, b := blockMean(t, cam, w, h, 1, p, furred.At).Y, blockMean(t, cam, w, h, 1, p, plain.At).Y
				t.Logf("floor at %v: %.3f with fur, %.3f without", p, f, b)
				if shaded := f < 0.9*b; shaded != tc.shadow {
					t.Errorf("floor at %v: %.3f with fur, %.3f without; want it shaded by the fur: %v", p, f, b, tc.shadow)
				}
			}
		})
	}
}

// furBallSceneYAML is a sphere covered in magenta fur under a sun shining along -Z, from the camera's side, with a black sky, no ambient light and no tone mapping.
const furBallSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: sun, light: {kind: directional, intensity: 3}}
      - id: furball
        mesh: sphere
        fur: {count: 3000, seed: 5, length: 0.25, rootWidth: 0.01, tipWidth: 0.004, rootColor: "#ff00ff", tipColor: "#ff00ff", segments: 3}
`

// TestRenderCameraFurLitThroughRootNormal lights a furry ball from the camera: as in the rasterizer, which shades fur through each strand's root normal without flipping or replacing it, a strand sticking out past the silhouette from a root that faces away gets no direct light rather than being lit through its camera-facing ribbon, so the fur past the silhouette reflects about as much light in both renders.
func TestRenderCameraFurLitThroughRootNormal(t *testing.T) {
	built := buildTestScene(t, furBallSceneYAML, nil)
	const w, h = 64, 64
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(30), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 16, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	edge, _, _ := cam.WorldToScreen(math3d.Vec3{X: 0.55}, w, h)
	center, _, _ := cam.WorldToScreen(math3d.Vec3{}, w, h)
	r := edge.X - center.X
	// The light the strands past the silhouette reflect, summed so that the tracer's antialiased strand edges weigh what the rasterizer's hard ones do.
	beyond := func(at func(x, y int) math3d.Vec3) float32 {
		var sum float32
		for y := range h {
			for x := range w {
				if dx, dy := float32(x)+0.5-center.X, float32(y)+0.5-center.Y; dx*dx+dy*dy > r*r {
					sum += at(x, y).X
				}
			}
		}
		return sum
	}
	ts, rs := beyond(img.At), beyond(raster)
	t.Logf("fur light past the silhouette: pathtrace %.2f, raster %.2f", ts, rs)
	if !(rs >= 5) {
		t.Fatalf("rasterizer lit fur past the silhouette with %.2f; the test scene is wrong", rs)
	}
	if d := ts/rs - 1; !(d <= 0.2) || !(d >= -0.2) {
		t.Errorf("fur past the silhouette reflects %.2f path traced, %.2f rasterized, want within 20%%", ts, rs)
	}
}

// furAreaShadowSceneYAML is a white floor under an 8 m square area light 3 m up, with a black sky, no ambient light and no tone mapping, and a flat white box 1.2 m up whose castShadow fills in %s and covers its fur too; furAreaShadowFurYAML, appended, gives the box fur 0.4 m long.
const furAreaShadowSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 16, scaleZ: 16, material: materials/white.material.yaml}
      - {id: panel, "y": 3, rotX: -1.5707963, light: {kind: area, size: [8, 8], intensity: 400}}
      - id: box
        mesh: box
        "y": 1.2
        scaleY: 0.2
        castShadow: %s
`

const furAreaShadowFurYAML = `        fur: {count: 6000, seed: 5, length: 0.4, rootWidth: 0.03, tipWidth: 0.015, segments: 3}
`

// TestRenderCameraFurCastShadowAreaLightBounces checks fur's castShadow under an area light with bounces, where the light reaches the floor both by light sampling and by the directions the floor's BSDF samples, weighted by multiple importance sampling: both must see the fur as shadow rays do, so fur whose castShadow is only shades the floor as much as fur whose castShadow is on, and fur whose castShadow is off shades it no more than nothing does.
func TestRenderCameraFurCastShadowAreaLightBounces(t *testing.T) {
	const w, h = 64, 64
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 6, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, Bounces: 1, Seed: 1}
	// Floor beside the box, out of the fur's sight from above but inside its shadow.
	p := math3d.Vec3{X: 1.2}
	floor := func(mode string, fur bool) float32 {
		yaml := fmt.Sprintf(furAreaShadowSceneYAML, mode)
		if fur {
			yaml += furAreaShadowFurYAML
		}
		img, err := lightbake.RenderCamera(buildTestScene(t, yaml, whiteMatteFS), cam, opts)
		if err != nil {
			t.Fatal(err)
		}
		return blockMean(t, cam, w, h, 1, p, img.At).Y
	}
	on, only, off, none := floor("on", true), floor("only", true), floor("off", true), floor("off", false)
	t.Logf("floor at %v: fur on %.3f, only %.3f, off %.3f, no fur %.3f", p, on, only, off, none)
	if !(on < 0.95*none) {
		t.Fatalf("floor at %v: %.3f with fur casting shadows, %.3f without fur; the test scene puts it outside the fur's shadow", p, on, none)
	}
	if !(absDiff(only, on) <= 0.03*on) {
		t.Errorf("floor at %v: %.3f under shadow-only fur, want the %.3f fur casting shadows gives within 3%%", p, only, on)
	}
	if !(absDiff(off, none) <= 0.03*none) {
		t.Errorf("floor at %v: %.3f under fur casting no shadow, want the %.3f without fur within 3%%", p, off, none)
	}
}

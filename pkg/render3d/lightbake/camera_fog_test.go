package lightbake_test

import (
	"fmt"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// fogSceneYAML is a row of cards 6 m from the camera before an unlit wall 12 m from it, under a sun, with open sky above the wall. %s is the environment's fog.
const fogSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#203040"}
  ambientIntensity: 0
  tonemapping: none
%s
layers:
  - name: world
    objects:
      - {id: wall, mesh: box, posZ: -6.1, "y": -1, scaleX: 40, scaleY: 6, scaleZ: 0.2, material: materials/wall.material.yaml}
      - {id: lit, mesh: plane, rotX: 1.5707963, x: -3.5, scaleX: 0.8, scaleZ: 0.8, material: materials/lit.material.yaml}
      - {id: clear, mesh: plane, rotX: 1.5707963, x: -2.5, scaleX: 0.8, scaleZ: 0.8, material: materials/clear.material.yaml}
      - {id: alpha, mesh: plane, rotX: 1.5707963, x: -1.5, scaleX: 0.8, scaleZ: 0.8, material: materials/alpha.material.yaml}
      - {id: lighter, mesh: plane, rotX: 1.5707963, x: -0.5, scaleX: 0.8, scaleZ: 0.8, material: materials/lighter.material.yaml}
      - {id: multiply, mesh: plane, rotX: 1.5707963, x: 0.5, scaleX: 0.8, scaleZ: 0.8, material: materials/multiply.material.yaml}
      - {id: screen, mesh: plane, rotX: 1.5707963, x: 1.5, scaleX: 0.8, scaleZ: 0.8, material: materials/screen.material.yaml}
      - {id: glass, mesh: plane, rotX: 1.5707963, x: 2.5, scaleX: 0.8, scaleZ: 0.8, material: materials/glass.material.yaml}
      - {id: sprite, x: 3.5, sprite3d: {texture: fx/sheet.png, frames: [2, 1], pixelSize: 0.04}}
      - {id: sun, rotY: 0.3, light: {kind: directional, intensity: 2}}
`

const expFogYAML = `  fog: {mode: exp, color: "#c08040", density: 0.08}`

func buildFogScene(t *testing.T, fog string) *scenemodel.Built {
	t.Helper()
	mfs := fstest.MapFS{"fx/sheet.png": {Data: encodePNG(t, spriteSheet())}}
	for name, body := range map[string]string{
		"wall":     "baseColor: '#90a060'\nunlit: true\n",
		"lit":      "baseColor: '#c02010'\nroughness: 1\nior: 1\n",
		"clear":    "baseColor: '#30c050'\nunlit: true\nnoFog: true\n",
		"alpha":    "baseColor: '#4080ff80'\nunlit: true\nalpha: {mode: blend}\n",
		"lighter":  "baseColor: '#4080ff'\nunlit: true\nblend: lighter\n",
		"multiply": "baseColor: '#4080ff'\nunlit: true\nblend: multiply\n",
		"screen":   "baseColor: '#4080ff'\nunlit: true\nblend: screen\n",
		"glass":    "baseColor: '#80c0ff'\nroughness: 0\nior: 1\ntransmission: 0.7\n",
	} {
		mfs["materials/"+name+".material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\ndoubleSided: true\n" + body)}
	}
	return buildTestScene(t, fmt.Sprintf(fogSceneYAML, fog), mfs)
}

func fogCameras() map[string]*scene3d.Camera {
	persp := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.6, Z: 6}, math3d.DegToRad(36), 2.5, 0.1, 100)
	persp.LookAt(math3d.Vec3{Y: 0.6}, math3d.Vec3Up())
	ortho := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 0.6, Z: 6}, 3.6, 2.5, 0.1, 100)
	ortho.LookAt(math3d.Vec3{Y: 0.6}, math3d.Vec3Up())
	return map[string]*scene3d.Camera{"perspective": persp, "orthographic": ortho}
}

func renderFog(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, edit func(*lightbake.CameraRenderOptions)) *lightbake.CameraImage {
	t.Helper()
	o := lightbake.CameraRenderOptions{Width: 200, Height: 80, Samples: 32, Bounces: 2, Seed: 3, Fog: true}
	if edit != nil {
		edit(&o)
	}
	img, err := lightbake.RenderCamera(built, cam, o)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// TestRenderCameraFogMatchesRasterizer checks that each kind of surface takes the environment's fog as the rasterizer draws it, and that the sky, sprites and noFog materials take none.
func TestRenderCameraFogMatchesRasterizer(t *testing.T) {
	built, plain := buildFogScene(t, expFogYAML), buildFogScene(t, "")
	for name, cam := range fogCameras() {
		img, raster := renderFog(t, built, cam, nil), rasterLinear(t, built, cam, 200, 80)
		bare := renderFog(t, plain, cam, nil)
		for _, c := range []struct {
			name   string
			at     math3d.Vec3
			fogged bool
		}{
			{"wall", math3d.Vec3{Y: 1, Z: -6}, true},
			{"lit", math3d.Vec3{X: -3.5}, true},
			{"clear", math3d.Vec3{X: -2.5}, false},
			{"alpha", math3d.Vec3{X: -1.5}, true},
			{"lighter", math3d.Vec3{X: -0.5}, true},
			{"multiply", math3d.Vec3{X: 0.5}, true},
			{"screen", math3d.Vec3{X: 1.5}, true},
			{"glass", math3d.Vec3{X: 2.5}, true},
			{"sprite", math3d.Vec3{X: 3.5}, false},
			{"sky", math3d.Vec3{Y: 2.2, Z: 0}, false},
		} {
			tr, ra := blockMean(t, cam, 200, 80, 1, c.at, img.At), blockMean(t, cam, 200, 80, 1, c.at, raster)
			was := blockMean(t, cam, 200, 80, 1, c.at, bare.At)
			t.Logf("%s %s: pathtrace %.3f, raster %.3f, without fog %.3f", name, c.name, tr, ra, was)
			if !channelsMatch(tr, ra) {
				t.Errorf("%s %s: pathtrace %.3f, want the rasterizer's %.3f within 5%%", name, c.name, tr, ra)
			}
			if (tr.Sub(was).Len() > 0.02) != c.fogged {
				t.Errorf("%s %s: %.3f with fog and %.3f without, want fogged %v", name, c.name, tr, was, c.fogged)
			}
		}
	}
}

// TestRenderCameraFogAppliesFactor checks every fog mode against render3d.Fog.Apply on the unlit wall.
func TestRenderCameraFogAppliesFactor(t *testing.T) {
	at := math3d.Vec3{Y: 1, Z: -6}
	for _, fog := range []string{
		`{mode: linear, color: "#c08040", start: 4, end: 20}`,
		`{mode: exp, color: "#c08040", density: 0.08}`,
		`{mode: exp2, color: "#c08040", density: 0.06}`,
		`{mode: exp, color: "#c08040", density: 0.5, maxOpacity: 0.4}`,
		`{color: "#c08040", heightEnabled: true, heightBase: 0, heightFalloff: 0.5, heightDensity: 0.1}`,
	} {
		built, plain := buildFogScene(t, "  fog: "+fog), buildFogScene(t, "")
		cam := fogCameras()["perspective"]
		got := blockMean(t, cam, 200, 80, 1, at, renderFog(t, built, cam, nil).At)
		want := built.Environment.Fog.Apply(blockMean(t, cam, 200, 80, 1, at, renderFog(t, plain, cam, nil).At), cam.Pos, at)
		if !(got.Sub(want).Len() <= 0.01) {
			t.Errorf("%s: wall %.4f, want %.4f", fog, got, want)
		}
	}
}

// TestRenderCameraFogOptions checks that fog changes nothing unless asked for and present, that passes and light groups still add up to the image with the fog counted as the environment's, and that the light-path options and the shutter see the same fog.
func TestRenderCameraFogOptions(t *testing.T) {
	built, plain, cam := buildFogScene(t, expFogYAML), buildFogScene(t, ""), fogCameras()["perspective"]
	off := func(o *lightbake.CameraRenderOptions) { o.Fog = false }
	bare := renderFog(t, plain, cam, off)
	if !slices.Equal(renderFog(t, built, cam, off).Pix, bare.Pix) || !slices.Equal(renderFog(t, plain, cam, nil).Pix, bare.Pix) {
		t.Error("fog that is off or absent changes the image")
	}
	img := renderFog(t, built, cam, nil)
	split := renderFog(t, built, cam, func(o *lightbake.CameraRenderOptions) {
		o.Passes = lightbake.PassLight
		o.LightGroups = &lightbake.CameraLightGroups{{Name: "sun", Objects: []string{"sun"}}, {Name: "sky", Environment: true}}
	})
	if !slices.Equal(split.Pix, img.Pix) {
		t.Error("passes change the image")
	}
	direct := func(passes lightbake.CameraPasses) []math3d.Vec3 {
		return renderFog(t, built, cam, func(o *lightbake.CameraRenderOptions) { o.DirectOnly, o.Passes = true, passes }).Pix
	}
	if !slices.Equal(direct(0), direct(lightbake.PassLight)) {
		t.Error("passes change the DirectOnly image")
	}
	for i, want := range split.Pix {
		p := split.Passes
		if got := p.LightGroups[0][i].Add(p.LightGroups[1][i]).Add(p.Ungrouped[i]); !(got.Sub(want).Len() <= 1e-3*(1+want.Len())) {
			t.Fatalf("pixel %d: light groups add up to %v, want %v", i, got, want)
		}
		sum := p.Emission[i].Add(p.Environment[i])
		for _, l := range []lightbake.CameraLobePass{p.Diffuse, p.Glossy, p.Transmission} {
			sum = sum.Add(mulColor(l.Direct[i].Add(l.Indirect[i]), l.Color[i]))
		}
		if !(sum.Sub(want).Len() <= 1e-3*(1+want.Len())) {
			t.Fatalf("pixel %d: light passes add up to %v, want %v", i, sum, want)
		}
	}
	wall := math3d.Vec3{Y: 1, Z: -6}
	want := blockMean(t, cam, 200, 80, 1, wall, img.At)
	for name, edit := range map[string]func(*lightbake.CameraRenderOptions){
		"direct only":  func(o *lightbake.CameraRenderOptions) { o.DirectOnly = true },
		"path guiding": func(o *lightbake.CameraRenderOptions) { o.PathGuiding = &lightbake.PathGuidingOptions{} },
		"environment":  func(o *lightbake.CameraRenderOptions) { o.EnvironmentSampling = true },
		"standing camera": func(o *lightbake.CameraRenderOptions) {
			o.Shutter = &lightbake.CameraShutter{Close: 1, Pose: func(float64) (*scene3d.Camera, error) { return cam, nil }}
		},
	} {
		if got := blockMean(t, cam, 200, 80, 1, wall, renderFog(t, built, cam, edit).At); !(got.Sub(want).Len() <= 0.01) {
			t.Errorf("%s: wall %.4f, want %.4f", name, got, want)
		}
	}
}

// TestRenderCameraFogOnGlass checks what shows through glass and what the glass keeps: with DirectOnly the sky behind a pane stays clear, as in the rasterizer, and in fog too dense to see through, smooth and rough solid glass both take the fog's color.
func TestRenderCameraFogOnGlass(t *testing.T) {
	const scene = `version: 4
environment:
  sky: {kind: color, color: "#4080c0"}
  ambientIntensity: 0
  iblIntensity: 1
  tonemapping: none
  fog: {mode: exp, color: "#c08040", density: %s}
layers:
  - name: world
    objects:
      - {id: glass, mesh: %s, material: materials/glass.material.yaml}
      - {id: wall, mesh: box, posZ: %s, scaleX: 9, scaleY: 9, material: materials/wall.material.yaml}
`
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(30), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	for _, c := range []struct {
		name, density, mesh, wallZ, glass string
		directOnly                        bool
		refractions                       int
	}{
		{"pane before the sky", "0.08", "plane, rotX: 1.5707963", "50", "roughness: 0\nior: 1\ntransmission: 1\ndoubleSided: true\n", true, 0},
		{"smooth glass in dense fog", "20", "box", "-4", "roughness: 0\nior: 1.5\ntransmission: 1\n", false, 0},
		{"solid glass past its last refraction", "20", "box", "-4", "roughness: 0\nior: 1.5\ntransmission: 1\n", false, 1},
		{"rough glass in dense fog", "20", "box", "-4", "roughness: 1\nior: 1.5\ntransmission: 1\n", false, 0},
	} {
		built := buildTestScene(t, fmt.Sprintf(scene, c.density, c.mesh, c.wallZ), fstest.MapFS{
			"materials/glass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\n" + c.glass)},
			"materials/wall.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#90a060'\nunlit: true\n")},
		})
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 40, Height: 40, Samples: 256, Bounces: 6, DirectOnly: c.directOnly, TransmissionBounces: c.refractions, Seed: 3, Fog: true})
		if err != nil {
			t.Fatal(err)
		}
		tr, ra := blockMean(t, cam, 40, 40, 4, math3d.Vec3{}, img.At), blockMean(t, cam, 40, 40, 4, math3d.Vec3{}, rasterLinear(t, built, cam, 40, 40))
		t.Logf("%s: pathtrace %.3f, raster %.3f", c.name, tr, ra)
		if !channelsMatch(tr, ra) {
			t.Errorf("%s: pathtrace %.3f, want the rasterizer's %.3f within 5%%", c.name, tr, ra)
		}
	}
}

func mulColor(a, b math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{X: a.X * b.X, Y: a.Y * b.Y, Z: a.Z * b.Z}
}

// TestRenderCameraFogStaysPositive checks that no pixel or pass of fogged glass goes negative, tinted glass, clamped light and the sky behind it included, and that a clamp above every sample changes nothing.
func TestRenderCameraFogStaysPositive(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(20), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	for _, glass := range []string{"mesh: plane, rotX: 1.5707963", "mesh: box"} {
		built := buildTestScene(t, `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
  fog: {mode: exp, color: "#c08040", density: 0.3}
layers:
  - name: world
    objects:
      - {id: glass, `+glass+`, material: materials/glass.material.yaml}
`, fstest.MapFS{"materials/glass.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\nroughness: 0.5\nior: 1.5\ntransmission: 1\n")}})
		render := func(clamp float32) *lightbake.CameraImage {
			img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: 24, Height: 24, Samples: 32, Bounces: 4, ClampDirect: clamp, ClampIndirect: clamp, Seed: 3, Fog: true, Passes: lightbake.PassLight})
			if err != nil {
				t.Fatal(err)
			}
			return img
		}
		img := render(0)
		if !slices.Equal(render(1e6).Pix, img.Pix) {
			t.Errorf("%s: a clamp no sample reaches changes the image", glass)
		}
		for _, img := range []*lightbake.CameraImage{img, render(0.1)} {
			for i, c := range img.Pix {
				for _, c := range []math3d.Vec3{c, img.Passes.Environment[i], img.Passes.Transmission.Direct[i], img.Passes.Transmission.Indirect[i]} {
					if !(min(c.X, c.Y, c.Z) >= 0) {
						t.Fatalf("%s: pixel %d has negative light %v", glass, i, c)
					}
				}
			}
		}
	}
}

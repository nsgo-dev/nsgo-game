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

// preparedSceneYAML has everything RenderCamera makes anew for each view: a terrain with foliage, a label and a sprite that turn to the camera, fur and a diced mesh, beside a textured box, closed glass whose material is double-sided, a decal and a lamp.
const preparedSceneYAML = `version: 4
environment:
  sky: {kind: gradient, zenith: "#4060a0", horizon: "#d0d0c0", ground: "#605040"}
  iblIntensity: 1
  fog: {mode: exp, color: "#c08040", density: 0.02}
layers:
  - name: world
    objects:
      - {id: ground, terrain: worlds/ridge.terrain.yaml}
      - {id: crate, mesh: box, x: -2, "y": 0.5, material: materials/crate.material.yaml}
      - {id: bottle, mesh: sphere, x: -3.5, "y": 0.6, material: materials/glass.material.yaml}
      - {id: relief, mesh: plane, x: -4, "y": 0.3, posZ: 2, material: materials/relief.material.yaml}
      - {id: mark, x: -2, "y": 1, rotX: -1.5708, decal: {texture: fx/sheet.png, size: [0.6, 0.6, 1]}}
      - {id: sprite, x: -1, "y": 1.5, sprite3d: {texture: fx/sheet.png, frames: [2, 1], pixelSize: 0.05}}
      - {id: sign, x: -3, "y": 2, label3d: {text: "EXIT", size: 0.8, billboard: true}}
      - {id: pelt, mesh: box, x: -5, "y": 0.5, material: materials/crate.material.yaml, fur: {count: 60, seed: 3, length: 0.25, rootWidth: 0.05, tipWidth: 0.03, segments: 2}}
      - {id: sun, rotX: -0.9, rotY: -2.3, light: {kind: directional, intensity: 2}}
      - {id: lamp, x: -2, "y": 3, light: {kind: point, intensity: 6, range: 20}}
`

func buildPreparedScene(t *testing.T) *scenemodel.Built {
	mfs := terrainFS(t, `foliage:
  - {name: stones, mesh: box, material: materials/crate.material.yaml, spacing: 4, baseMaxDistance: 9, seed: 2}
`)
	add := func(name, data string) { mfs[name] = &fstest.MapFile{Data: []byte(data)} }
	mfs["fx/sheet.png"] = &fstest.MapFile{Data: encodePNG(t, spriteSheet())}
	mfs["fx/bumps.png"] = &fstest.MapFile{Data: encodePNG(t, tiltedNormalMap())}
	add("materials/crate.material.yaml", "type: material\nversion: 1\nroughness: 0.4\ntexture: fx/sheet.png\nnormalMap:\n  texture: fx/bumps.png\n")
	add("materials/glass.material.yaml", "type: material\nversion: 1\nroughness: 0.05\nior: 1.5\ntransmission: 1\ndoubleSided: true\n")
	add("materials/relief.material.yaml", "type: material\nversion: 1\nbaseColor: '#a0c0a0'\ndisplacement:\n  texture: fx/sheet.png\n  scale: 0.2\n")
	return buildTestScene(t, preparedSceneYAML, mfs)
}

func preparedCameras() []*scene3d.Camera {
	var cams []*scene3d.Camera
	for _, at := range []math3d.Vec3{{X: -9, Y: 4, Z: 6}, {X: 1, Y: 3, Z: 7}, {X: -3, Y: 2.5, Z: -6}} {
		cam := scene3d.NewPerspectiveCamera(at, math3d.DegToRad(50), 1.5, 0.1, 100)
		cam.LookAt(math3d.Vec3{X: -3, Y: 0.6}, math3d.Vec3Up())
		cams = append(cams, cam)
	}
	return cams
}

// TestCameraSceneRendersLikeRenderCamera renders one prepared scene from several sides, with other options and after every kind of change to it, which must give the bytes of a RenderCamera that knows nothing of the renders before.
func TestCameraSceneRendersLikeRenderCamera(t *testing.T) {
	built := buildPreparedScene(t)
	scene, err := lightbake.PrepareCameraScene(built)
	if err != nil {
		t.Fatal(err)
	}
	defer scene.Close()
	base := lightbake.CameraRenderOptions{Width: 24, Height: 16, Samples: 2, Bounces: 2, Seed: 3, EnvironmentSampling: true, Fog: true}
	with := func(change func(o *lightbake.CameraRenderOptions)) lightbake.CameraRenderOptions {
		o := base
		change(&o)
		return o
	}
	cams := preparedCameras()
	check := func(what string, built *scenemodel.Built, cam *scene3d.Camera, o lightbake.CameraRenderOptions) []math3d.Vec3 {
		t.Helper()
		want, err := lightbake.RenderCamera(built, cam, o)
		if err != nil {
			t.Fatal(err)
		}
		got, err := scene.Render(cam, o)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: the prepared scene renders other pixels than RenderCamera", what)
		}
		if got.Displacement != want.Displacement {
			t.Errorf("%s: displacement %+v, want %+v", what, got.Displacement, want.Displacement)
		}
		if o.Passes != 0 && (!slices.Equal(got.Passes.Normal, want.Passes.Normal) || !slices.Equal(got.Passes.Objects, want.Passes.Objects)) {
			t.Errorf("%s: the prepared scene has other passes than RenderCamera", what)
		}
		return want.Pix
	}
	for i, cam := range cams {
		check(fmt.Sprintf("view %d", i), built, cam, base)
	}
	check("the first view again", built, cams[0], base)
	for name, o := range map[string]lightbake.CameraRenderOptions{
		"culling ignored": with(func(o *lightbake.CameraRenderOptions) { o.IgnoreCulling = true }),
		"camera culled":   with(func(o *lightbake.CameraRenderOptions) { o.IgnoreCulling, o.CullCamera = true, true }),
		"no occlusion":    with(func(o *lightbake.CameraRenderOptions) { o.IgnoreOcclusionMaps = true }),
		"hair":            with(func(o *lightbake.CameraRenderOptions) { o.Hair = &lightbake.HairOptions{} }),
		"even dicing": with(func(o *lightbake.CameraRenderOptions) {
			o.Displacement = &lightbake.DisplacementOptions{EdgeLength: 0.2}
		}),
		"passes": with(func(o *lightbake.CameraRenderOptions) {
			o.Passes = lightbake.PassNormal | lightbake.PassObjectIndex
		}),
		"direct light alone": with(func(o *lightbake.CameraRenderOptions) { o.DirectOnly, o.EnvironmentSampling = true, false }),
		"another size":       with(func(o *lightbake.CameraRenderOptions) { o.Width = 30 }),
		"random walk": with(func(o *lightbake.CameraRenderOptions) {
			o.RandomWalkSubsurface = &lightbake.RandomWalkSubsurfaceOptions{}
		}),
	} {
		check(name, built, cams[1], o)
		check("after "+name, built, cams[1], base)
	}

	crate := drawableNamed(t, built, "crate")
	bare := *built
	last := check("before any change", built, cams[0], base)
	for _, step := range []struct {
		name   string
		change func()
		built  *scenemodel.Built
	}{
		{"a moved crate", func() { crate.Node.SetPosition(math3d.Vec3{X: -2.5, Y: 0.8, Z: 0.5}) }, built},
		{"a dented crate", func() {
			for i := range crate.Parts[0].Mesh.Positions {
				if p := &crate.Parts[0].Mesh.Positions[i]; p.Y > 0 {
					p.X *= 0.5
				}
			}
		}, built},
		{"another material", func() { crate.Parts[0].Material.Roughness = 0.9 }, built},
		{"a brighter sun", func() { built.Lights[0].Doc.Color = "#ff8040" }, built},
		{"a copy without lights", func() { bare.Lights, bare.Environment.IBLIntensity = nil, 0.5 }, &bare},
		{"the scene itself again", func() {}, built},
		{"a hidden crate", func() { crate.Node.Visible = false }, built},
	} {
		step.change()
		if err := scene.Update(step.built); err != nil {
			t.Fatal(err)
		}
		pix := check(step.name, step.built, cams[0], base)
		if slices.Equal(pix, last) {
			t.Errorf("%s does not show, so the step proves nothing", step.name)
		}
		last = pix
		check(step.name+", from the other side", step.built, cams[1], base)
	}
}

// TestCameraSceneRefuses covers what a prepared scene cannot render.
func TestCameraSceneRefuses(t *testing.T) {
	if _, err := lightbake.PrepareCameraScene(nil); err == nil {
		t.Error("a nil scene was prepared")
	}
	built := buildTestScene(t, spinSceneYAML, whiteMatteFS)
	scene, err := lightbake.PrepareCameraScene(built)
	if err != nil {
		t.Fatal(err)
	}
	opts := lightbake.CameraRenderOptions{Width: 4, Height: 4, Samples: 1}
	if _, err := scene.Render(nil, opts); err == nil {
		t.Error("a nil camera rendered")
	}
	blurred := opts
	blurred.Shutter = &lightbake.CameraShutter{Close: 1, Pose: func(float64) (*scene3d.Camera, error) { return nil, nil }}
	if _, err := scene.Render(preparedCameras()[0], blurred); err == nil {
		t.Error("a prepared scene took a shutter")
	}
	scene.Close()
	scene.Close()
	if _, err := scene.Render(preparedCameras()[0], opts); err == nil {
		t.Error("a closed scene rendered")
	}
	if err := scene.Update(built); err == nil {
		t.Error("a closed scene took an update")
	}
}

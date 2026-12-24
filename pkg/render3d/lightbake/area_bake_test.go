package lightbake_test

import (
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// areaBakeSceneYAML is areaShadowSceneYAML baked: a static floor and cube lit only by a static square area light 4 m up and 1.5 m toward -X, facing down (issue #3781). The %g verbs are the light's width, height and intensity; %s is the cube's object block, empty for the bare floor.
const areaBakeSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: 8
        scaleZ: 8
        material: materials/floor.material.yaml
        lightmap:
          static: true
%s      - id: panel
        x: -1.5
        "y": 4
        rotX: -1.5707963
        light:
          kind: area
          size: [%g, %g]
          intensity: %g
          bake: static
`

const areaBakeCubeYAML = `      - id: cube
        mesh: box
        "y": 0.5
        material: materials/floor.material.yaml
        lightmap:
          static: true
`

// TestBakeSceneAreaLight bakes a floor lit only by a static area light, renders the baked lightmap through the rasterizer, and checks that the floor matches RenderCamera's path-traced floor, and that the cube's baked shadow has a penumbra that widens with the light's size.
func TestBakeSceneAreaLight(t *testing.T) {
	const w, h = 160, 160
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 10}, 8, 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	// IOR 1 leaves the path-traced floor without the specular term a lightmap does not store.
	mfs := fstest.MapFS{"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#b0b0b0'\nroughness: 1\nior: 1\n")}}
	luminance := func(c math3d.Vec3) float32 { return 0.2126*c.X + 0.7152*c.Y + 0.0722*c.Z }
	// bake bakes the scene direct-only into an HDR atlas and returns the rasterized floor's linear radiance at world points, averaged over 3x3 pixels, with the scene built from the baked files.
	bake := func(size, intensity float32, withCube bool) (func(p math3d.Vec3) float32, *scenemodel.Built) {
		t.Helper()
		cube := ""
		if withCube {
			cube = areaBakeCubeYAML
		}
		doc, err := sceneformat.Parse(fmt.Appendf(nil, areaBakeSceneYAML, cube, size, size, intensity))
		if err != nil {
			t.Fatal(err)
		}
		opts := lightbake.DefaultOptions()
		opts.Resolution = 512
		opts.TexelsPerUnit = 40
		opts.Samples = 256
		opts.DirectOnly = true
		opts.Format = lightbake.AtlasHDR
		opts.Denoise = lightbake.DenoiseNone
		opts.ProbeCounts = [3]int{2, 2, 2}
		opts.ProbeSamples = 16
		baked, err := lightbake.BakeScene(doc, scenemodel.NewAssets(mfs), "scenes/area.scene.yaml", opts)
		if err != nil {
			t.Fatalf("BakeScene: %v", err)
		}
		bakedFS := fstest.MapFS{}
		for k, f := range mfs {
			bakedFS[k] = f
		}
		for k, data := range baked.Files {
			bakedFS[k] = &fstest.MapFile{Data: data}
		}
		built, err := scenemodel.BuildWith(doc, scene3d.NewNode(""), scenemodel.NewAssets(bakedFS), scenemodel.BuildOptions{ScenePath: "scenes/area.scene.yaml"})
		if err != nil {
			t.Fatal(err)
		}
		if !built.HasLightmaps() {
			t.Fatal("baked scene has no lightmaps")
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
		return func(p math3d.Vec3) float32 {
			s, _, ok := cam.WorldToScreen(p, w, h)
			if !ok {
				t.Fatalf("%v is off screen", p)
			}
			var sum float32
			for y := int(s.Y) - 1; y <= int(s.Y)+1; y++ {
				for x := int(s.X) - 1; x <= int(s.X)+1; x++ {
					c := raster.At(x, y)
					sum += luminance(math3d.Vec3{X: c[0], Y: c[1], Z: c[2]})
				}
			}
			return sum / 9
		}, built
	}

	// The baked floor matches the path-traced one where the cube does not shadow it.
	bakedAt, built := bake(2.4, 60, true)
	traced, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 256, DirectOnly: true, Seed: 11})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []math3d.Vec3{{X: -1.5}, {X: -3, Z: 2.5}, {Z: -3.5}, {X: 2.5, Z: 2.5}} {
		s, _, _ := cam.WorldToScreen(p, w, h)
		var tr float32
		for y := int(s.Y) - 1; y <= int(s.Y)+1; y++ {
			for x := int(s.X) - 1; x <= int(s.X)+1; x++ {
				tr += luminance(traced.At(x, y)) / 9
			}
		}
		b := bakedAt(p)
		t.Logf("floor at %v: baked %.4f, pathtrace %.4f (%+.1f%%)", p, b, tr, 100*(b/tr-1))
		if !(tr > 0) {
			t.Fatalf("floor at %v: path-traced radiance %v", p, tr)
		}
		if d := b/tr - 1; !(d <= 0.04) || !(d >= -0.04) {
			t.Errorf("floor at %v: baked %.4f, pathtrace %.4f: want within 4%%", p, b, tr)
		}
	}

	// penumbra counts the floor samples along +X past the cube's edge where the cube passes between 10% and 90% of the light the bare floor gets.
	penumbra := func(size float32) int {
		shadowed, _ := bake(size, 60, true)
		bare, _ := bake(size, 60, false)
		n := 0
		for x := float32(0.55); x <= 3.5; x += 0.025 {
			p := math3d.Vec3{X: x}
			if v := shadowed(p) / bare(p); v > 0.1 && v < 0.9 {
				n++
			}
		}
		if v := shadowed(math3d.Vec3{X: 0.8}) / bare(math3d.Vec3{X: 0.8}); !(size >= 1) && !(v < 0.1) {
			t.Fatalf("size %g: baked floor at x = 0.8 gets %.3f of the bare floor's light, want the cube's umbra", size, v)
		}
		return n
	}
	ps, pl := penumbra(0.4), penumbra(2.4)
	t.Logf("baked penumbra samples (2.5 cm apart): size 0.4 -> %d, size 2.4 -> %d", ps, pl)
	if !(pl > 3*ps && ps > 0) {
		t.Fatalf("baked penumbra samples %d (size 0.4) and %d (size 2.4): want the larger light's penumbra over three times as wide", ps, pl)
	}
}

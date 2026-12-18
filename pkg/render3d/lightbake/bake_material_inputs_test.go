package lightbake_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// bakeCardSceneYAML is issue #3820's repro: a black sky without ambient light, a static white floor and a static 2x2 m card 1 m above it, seen from straight above. %s is the lights block.
const bakeCardSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 8, scaleZ: 8, material: materials/floor.material.yaml, lightmap: {static: true}}
      - {id: card, mesh: plane, "y": 1, scaleX: 2, scaleZ: 2, material: materials/card.material.yaml, lightmap: {static: true}}
%s      - {id: cam, "y": 5, rotX: -1.5707963, camera: {fov: 60, current: true}}
`

const bakeCardSunYAML = "      - {id: sun, rotX: -1.5707963, light: {kind: directional, intensity: 2, bake: static}}\n"

// bakeAndBuild bakes doc's static objects into HDR lightmaps, direct light only, and returns the scene built with them.
func bakeAndBuild(t *testing.T, sceneYAML string, mfs fstest.MapFS, bounces int) (*scenemodel.Built, *lightbake.BakeResult) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 256
	opts.TexelsPerUnit = 16
	opts.Samples = 64
	opts.Bounces = bounces
	opts.Format = lightbake.AtlasHDR
	opts.GenerateProbeGrid = false
	const scenePath = "scenes/card.scene.yaml"
	baked, err := lightbake.BakeScene(doc, scenemodel.NewAssets(mfs), scenePath, opts)
	if err != nil {
		t.Fatal(err)
	}
	bakedFS := fstest.MapFS{}
	for k, v := range mfs {
		bakedFS[k] = v
	}
	for k, data := range baked.Files {
		bakedFS[k] = &fstest.MapFile{Data: data}
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode(""), scenemodel.NewAssets(bakedFS), scenemodel.BuildOptions{ScenePath: scenePath})
	if err != nil {
		t.Fatal(err)
	}
	if !built.HasLightmaps() {
		t.Fatal("baked scene has no lightmaps")
	}
	return built, baked
}

// bakedAndTraced returns the baked scene's rasterized floor and RenderCamera's direct-only floor, both linear, as functions of a floor point.
func bakedAndTraced(t *testing.T, sceneYAML string, mfs fstest.MapFS) (baked, traced func(p math3d.Vec3) math3d.Vec3) {
	t.Helper()
	const w, h = 64, 64
	built, _ := bakeAndBuild(t, sceneYAML, mfs, 0)
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("no active camera")
	}
	raster := rasterLinear(t, built, cam, w, h)
	img, err := lightbake.RenderCamera(buildTestScene(t, sceneYAML, mfs), cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true, Seed: 5})
	if err != nil {
		t.Fatal(err)
	}
	return func(p math3d.Vec3) math3d.Vec3 {
			return blockMean(t, cam, w, h, 1, p, raster)
		}, func(p math3d.Vec3) math3d.Vec3 {
			return blockMean(t, cam, w, h, 1, p, img.At)
		}
}

func uniformImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// TestBakeSceneLetsLightThroughCutouts is #3820's first repro: a card whose cut-out texture is transparent everywhere casts no baked shadow, as RenderCamera traces it, where bakes used to treat it as opaque.
func TestBakeSceneLetsLightThroughCutouts(t *testing.T) {
	mfs := fstest.MapFS{
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\nior: 1\n")},
		"materials/card.material.yaml":  {Data: []byte("type: material\nversion: 1\ntexture: textures/clear.png\nroughness: 1\ndoubleSided: true\nalpha:\n  mode: cutout\n")},
		"textures/clear.png":            {Data: encodePNG(t, uniformImage(4, 4, color.NRGBA{R: 255, G: 255, B: 255}))},
	}
	baked, traced := bakedAndTraced(t, fmt.Sprintf(bakeCardSceneYAML, bakeCardSunYAML), mfs)
	under, open := math3d.Vec3{}, math3d.Vec3{X: 2.5, Z: 2.5}
	bu, bo, tu, to := baked(under).X, baked(open).X, traced(under).X, traced(open).X
	t.Logf("floor under the card / in the open: baked %.4f / %.4f, RenderCamera %.4f / %.4f", bu, bo, tu, to)
	for _, c := range []struct {
		name     string
		bake, pt float32
	}{{"under the card", bu, tu}, {"in the open", bo, to}} {
		if d := c.bake/c.pt - 1; !(math.Abs(float64(d)) <= 0.05) {
			t.Errorf("floor %s bakes to %.4f, want within 5%% of RenderCamera's %.4f", c.name, c.bake, c.pt)
		}
	}
}

// TestBakeSceneReadsEmissiveMaps is #3820's second repro: a card with a white emissive factor and a black emissive map lights nothing, in bakes as in RenderCamera, while a white map lights the floor beside it in both.
func TestBakeSceneReadsEmissiveMaps(t *testing.T) {
	beside := math3d.Vec3{X: 2}
	for _, c := range []struct {
		name string
		mask color.NRGBA
	}{{"black", color.NRGBA{A: 255}}, {"white", color.NRGBA{R: 255, G: 255, B: 255, A: 255}}} {
		mfs := fstest.MapFS{
			"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\nior: 1\n")},
			"materials/card.material.yaml":  {Data: []byte("type: material\nversion: 1\nroughness: 1\ndoubleSided: true\nemissive: '#ffffff'\nemissiveMap:\n  texture: textures/mask.png\n")},
			"textures/mask.png":             {Data: encodePNG(t, uniformImage(2, 2, c.mask))},
		}
		baked, traced := bakedAndTraced(t, fmt.Sprintf(bakeCardSceneYAML, ""), mfs)
		b, p := baked(beside).X, traced(beside).X
		t.Logf("%s emissive map: floor 1 m beside the card bakes to %.4f, RenderCamera %.4f", c.name, b, p)
		if c.name == "black" {
			if b != 0 || p != 0 {
				t.Errorf("black emissive map: floor beside the card bakes to %.4f and traces to %.4f, want 0", b, p)
			}
			continue
		}
		if !(b > 0.01) || !(p > 0.01) {
			t.Errorf("white emissive map: floor beside the card bakes to %.4f and traces to %.4f, want both lit", b, p)
		}
	}
}

// bounceWallSceneYAML is a static white floor beside a static textured wall, lit by a low sun that reaches the wall but not the floor in front of it, so the floor there sees only the wall's bounce light. %s is the wall's texture path.
const bounceWallSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 6, scaleZ: 6, material: materials/floor.material.yaml, lightmap: {static: true}}
      - {id: wall, mesh: box, "y": 1, posZ: -1, scaleX: 4, scaleY: 2, scaleZ: 0.2, material: materials/wall.material.yaml, lightmap: {static: true}}
      - {id: sun, rotX: -0.3, light: {kind: directional, intensity: 3, bake: static}}
`

// TestBakeSceneReadsKTX2BaseColor checks that a KTX2-textured wall bounces the same colour onto the floor as the same texture stored as a PNG, where bakes used to bounce the untextured white factor.
func TestBakeSceneReadsKTX2BaseColor(t *testing.T) {
	red := uniformImage(4, 4, color.NRGBA{R: 200, G: 30, B: 30, A: 255})
	k, err := ktx2.Encode(red, ktx2.Options{Format: ktx2.FormatRGBA8, SRGB: true})
	if err != nil {
		t.Fatal(err)
	}
	atlas := func(tex string) []byte {
		mfs := fstest.MapFS{
			"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\n")},
			"materials/wall.material.yaml":  {Data: []byte("type: material\nversion: 1\nroughness: 1\ntexture: " + tex + "\n")},
			"textures/red.png":              {Data: encodePNG(t, red)},
			"textures/red.ktx2":             {Data: k},
			"textures/white.png":            {Data: encodePNG(t, uniformImage(4, 4, color.NRGBA{R: 255, G: 255, B: 255, A: 255}))},
		}
		_, baked := bakeAndBuild(t, bounceWallSceneYAML, mfs, 1)
		return baked.Files["scenes/card.lightmap_0.hdr"]
	}
	png, ktx, white := atlas("textures/red.png"), atlas("textures/red.ktx2"), atlas("textures/white.png")
	if len(png) == 0 {
		t.Fatal("no lightmap atlas")
	}
	if !bytes.Equal(png, ktx) {
		t.Error("the KTX2-textured wall bakes a different lightmap from the PNG-textured wall")
	}
	if bytes.Equal(png, white) {
		t.Error("the red-textured wall bakes the same lightmap as a white one")
	}
}

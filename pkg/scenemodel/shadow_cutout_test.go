package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// halfAlphaPNG encodes #3800's 8x8 texture: grey with alpha 255 in the left half and alpha 0 in the right half.
func halfAlphaPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			a := uint8(255)
			if x >= 4 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 128, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// cutoutShadowAssets holds #3800's card materials: card is the half-transparent texture as a cutout, hash alpha-hashed at opacity 0.5 without a texture, and opaque the same texture drawn opaque.
func cutoutShadowAssets(t *testing.T) fstest.MapFS {
	return fstest.MapFS{
		"materials/card.material.yaml":   {Data: []byte("type: material\nversion: 1\ntexture: textures/half.png\ndoubleSided: true\nfilter: nearest\nalpha: {mode: cutout, cutoff: 0.5}\n")},
		"materials/hash.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#80808080'\ndoubleSided: true\nalpha: {mode: hash}\n")},
		"materials/opaque.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/half.png\ndoubleSided: true\nfilter: nearest\n")},
		"textures/half.png":              {Data: halfAlphaPNG(t)},
	}
}

// cutoutShadowScene is #3800's repro: a 2x2 card with material 1 m above an 8x8 floor, lit from straight above by light (a light block's YAML) at height lightY and seen from straight above. castShadow sets the card's castShadow field; an empty material leaves the card out.
func cutoutShadowScene(material, light string, lightY float64, castShadow string) string {
	card := fmt.Sprintf(`{id: card, mesh: plane, "y": 1, scaleX: 2, scaleZ: 2, material: materials/%s.material.yaml, castShadow: %s}`, material, castShadow)
	if material == "" {
		card = `{id: card}`
	}
	return fmt.Sprintf(`version: 4
environment:
  sky: {kind: color, color: "#000000"}
layers:
  - name: world
    objects:
      - {id: floor, mesh: plane, scaleX: 8, scaleZ: 8}
      - %s
      - id: light
        "y": %g
        rotX: -1.5707963
        light: %s
      - id: cam
        "y": 6
        rotX: -1.5707963
        camera: {fov: 60, current: true}
`, card, lightY, light)
}

// cutoutShadowLights are the light setups #3800's acceptance covers: a directional light with one shadow map and with cascades, a spot light and a point light. The spot and point lights are brighter than the repro's so their shadow on the floor 4 m below is as deep as the directional one's.
var cutoutShadowLights = []struct {
	name   string
	light  string
	lightY float64
}{
	{"directional", "{kind: directional, intensity: 3, shadows: true}", 0},
	{"cascades", "{kind: directional, intensity: 3, shadows: true, shadow: {cascades: 2, maxDistance: 12}}", 0},
	{"spot", "{kind: spot, intensity: 40, outerCone: 70, shadows: true}", 4},
	{"point", "{kind: point, intensity: 40, shadows: true}", 4},
}

// floorSum returns R+G+B of img at (x, y).
func floorSum(img *image.RGBA, x, y int) int {
	c := img.RGBAAt(x, y)
	return int(c.R) + int(c.G) + int(c.B)
}

func renderCutoutShadowScene(t *testing.T, src string, assets fstest.MapFS) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(assets), scenemodel.RenderImageOptions{Width: 64, Height: 64})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// buildCutoutShadowScene parses and builds src with assets.
func buildCutoutShadowScene(t *testing.T, src string, assets fstest.MapFS) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(assets))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// renderCutoutShadowLinear renders src at 64x64 from its camera and returns the linear radiance before the tone map.
func renderCutoutShadowLinear(t *testing.T, src string, assets fstest.MapFS) *scenemodel.LinearImage {
	t.Helper()
	ir, err := scenemodel.NewImageRenderer(buildCutoutShadowScene(t, src, assets), scenemodel.RenderImageOptions{Width: 64, Height: 64, HDR: true})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()
	img, err := ir.RenderSceneCameraLinear()
	if err != nil {
		t.Fatalf("RenderSceneCameraLinear: %v", err)
	}
	return img
}

// linearSum returns R+G+B of img at (x, y).
func linearSum(img *scenemodel.LinearImage, x, y int) float64 {
	c := img.At(x, y)
	return float64(c[0]) + float64(c[1]) + float64(c[2])
}

// The camera 6 m above the floor sees 9.2 floor pixels per metre around the image center (cutoutCX, cutoutCY). The card covers x and z in [-1, 1] and its opaque half x < 0, so (cutoutCX-5, cutoutCY) is floor under the opaque half and (cutoutCX+5, cutoutCY) floor under the transparent half.
const cutoutCX, cutoutCY = 32, 32

// TestCutoutCastsCutoutShadow renders #3800's repro at 64x64 for every shadowed light kind and compares the floor with no card (lit) and with an opaque card drawn only into the shadow maps (shadowed). Seen through the card's transparent half the floor must be lit, and with the card drawn only into the shadow maps the floor under its transparent half must be lit and under its opaque half shadowed.
func TestCutoutCastsCutoutShadow(t *testing.T) {
	assets := cutoutShadowAssets(t)
	for _, lc := range cutoutShadowLights {
		t.Run(lc.name, func(t *testing.T) {
			render := func(material, castShadow string) *image.RGBA {
				return renderCutoutShadowScene(t, cutoutShadowScene(material, lc.light, lc.lightY, castShadow), assets)
			}
			lit := render("", "")
			shadowed := render("opaque", "only")
			visible := render("card", "on")
			only := render("card", "only")
			litT, litO := floorSum(lit, cutoutCX+5, cutoutCY), floorSum(lit, cutoutCX-5, cutoutCY)
			shadowT, shadowO := floorSum(shadowed, cutoutCX+5, cutoutCY), floorSum(shadowed, cutoutCX-5, cutoutCY)
			through := floorSum(visible, cutoutCX+5, cutoutCY)
			onlyT, onlyO := floorSum(only, cutoutCX+5, cutoutCY), floorSum(only, cutoutCX-5, cutoutCY)
			t.Logf("R+G+B of the floor under the transparent half: %d seen through the card, %d with the card only in shadows (lit %d, opaque card %d); under the opaque half: %d (lit %d, opaque card %d)", through, onlyT, litT, shadowT, onlyO, litO, shadowO)
			if litT-shadowT < 150 || litO-shadowO < 150 {
				t.Fatalf("opaque card shadow too faint to measure: lit %d/%d, shadowed %d/%d", litT, litO, shadowT, shadowO)
			}
			near := func(got, want int) bool { return got >= want-6 && got <= want+6 }
			if !near(through, litT) {
				t.Errorf("floor seen through the transparent half = %d, want lit %d", through, litT)
			}
			if !near(onlyT, litT) {
				t.Errorf("floor under the transparent half = %d, want lit %d", onlyT, litT)
			}
			if !near(onlyO, shadowO) {
				t.Errorf("floor under the opaque half = %d, want shadowed %d", onlyO, shadowO)
			}
		})
	}
}

// TestAlphaHashCastsPartialShadow renders an alpha-hashed card at opacity 0.5 drawn only into the shadow maps and checks that, averaged over the floor under the card, it lets half of the light through within 0.05 in linear radiance, and that it renders the same image twice.
func TestAlphaHashCastsPartialShadow(t *testing.T) {
	assets := cutoutShadowAssets(t)
	for _, lc := range cutoutShadowLights {
		t.Run(lc.name, func(t *testing.T) {
			render := func(material, castShadow string) *scenemodel.LinearImage {
				return renderCutoutShadowLinear(t, cutoutShadowScene(material, lc.light, lc.lightY, castShadow), assets)
			}
			lit := render("", "")
			shadowed := render("opaque", "only")
			hashed := render("hash", "only")
			if again := render("hash", "only"); !slices.Equal(again.RGBA, hashed.RGBA) {
				t.Fatal("alpha-hashed shadow differs between two renders")
			}
			// Floor pixels well inside the card's 18x18-pixel shadow.
			var transmitted, full float64
			for y := cutoutCY - 7; y < cutoutCY+7; y++ {
				for x := cutoutCX - 7; x < cutoutCX+7; x++ {
					s := linearSum(shadowed, x, y)
					transmitted += linearSum(hashed, x, y) - s
					full += linearSum(lit, x, y) - s
				}
			}
			ratio := transmitted / full
			t.Logf("average transmission under the alpha-hashed card: %.3f", ratio)
			if !(ratio >= 0.45) || !(ratio <= 0.55) {
				t.Errorf("average transmission = %.3f, want 0.5 within 0.05", ratio)
			}
		})
	}
}

// TestCutoutShadowMatchesPathTracer renders #3800's repro with the rasterizer and lightbake.RenderCamera, which casts cut-out shadows since #3780, and checks that the floor seen through the card's transparent half, relative to the same floor without the card, agrees between the two within the 5% the path tracer's rasterizer comparisons allow.
func TestCutoutShadowMatchesPathTracer(t *testing.T) {
	assets := cutoutShadowAssets(t)
	for _, lc := range cutoutShadowLights {
		if lc.name == "cascades" {
			continue // the path tracer has no shadow maps, so cascades trace as the directional light does
		}
		t.Run(lc.name, func(t *testing.T) {
			withCard := cutoutShadowScene("card", lc.light, lc.lightY, "on")
			noCard := cutoutShadowScene("", lc.light, lc.lightY, "")
			x, y := cutoutCX+5, cutoutCY
			raster := linearSum(renderCutoutShadowLinear(t, withCard, assets), x, y) / linearSum(renderCutoutShadowLinear(t, noCard, assets), x, y)
			traceAt := func(src string) float64 {
				built := buildCutoutShadowScene(t, src, assets)
				c, ok := built.ActiveCameraObject()
				if !ok {
					t.Fatal("no active camera")
				}
				img, err := lightbake.RenderCamera(built, c.SceneCamera(1), lightbake.CameraRenderOptions{Width: 64, Height: 64, Samples: 16, DirectOnly: true, Seed: 9})
				if err != nil {
					t.Fatalf("RenderCamera: %v", err)
				}
				px := img.At(x, y)
				return float64(px.X) + float64(px.Y) + float64(px.Z)
			}
			traced := traceAt(withCard) / traceAt(noCard)
			t.Logf("floor through the transparent half relative to no card: raster %.3f, path tracer %.3f", raster, traced)
			if d := raster/traced - 1; !(d <= 0.05) || !(d >= -0.05) {
				t.Errorf("floor through the transparent half: raster %.3f, path tracer %.3f, want within 5%%", raster, traced)
			}
		})
	}
}

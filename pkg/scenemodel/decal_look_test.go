package scenemodel_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

// Cells of the 2x2 sheet lookResolver returns for fx/sheet.png.
var (
	sheetTopLeft     = color.NRGBA{R: 255, A: 255}
	sheetTopRight    = color.NRGBA{G: 255, A: 255}
	sheetBottomLeft  = color.NRGBA{B: 255, A: 255}
	sheetBottomRight = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
)

// lookResolver resolves fx/sheet.png to a 2x2 sheet of one-texel cells, fx/green.png to a solid sheetTopRight image, fx/red.png to a solid sheetTopLeft image and every other path to a solid white one, and has no models.
type lookResolver struct{}

func (lookResolver) Model(string) (*gltf.Document, error) { return nil, errors.New("no models") }
func (lookResolver) Image(path string) (image.Image, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	switch path {
	case "fx/sheet.png":
		img.SetNRGBA(0, 0, sheetTopLeft)
		img.SetNRGBA(1, 0, sheetTopRight)
		img.SetNRGBA(0, 1, sheetBottomLeft)
		img.SetNRGBA(1, 1, sheetBottomRight)
		return img, nil
	case "fx/green.png":
		fillNRGBA(img, sheetTopRight)
	case "fx/red.png":
		fillNRGBA(img, sheetTopLeft)
	default:
		fillNRGBA(img, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	}
	return img, nil
}

func fillNRGBA(img *image.NRGBA, c color.NRGBA) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

// lookSceneYAML is decalSceneYAML's top-down camera, sun and white 8x8 ground, extra objects (%EXTRA%, each line indented as an object), and a decal 0.5 above the origin pitched by %ROTX% radians (-1.5708 projects straight down) with the fields %DECAL%.
const lookSceneYAML = `version: 4
name: DecalLook
layers:
  - name: main
    objects:
      - id: cam
        "y": 4
        rotX: -1.5708
        camera: {fov: 60, current: true}
      - id: sun
        "y": 3
        rotX: -1.2
        light: {kind: directional}
      - id: ground
        scaleX: 8
        scaleZ: 8
        mesh: plane
%EXTRA%      - id: mark
        "y": 0.5
        rotX: %ROTX%
        decal: {%DECAL%}
`

func lookScene(t *testing.T, rotX, decal, extra string) *sceneformat.SceneDoc {
	t.Helper()
	src := strings.NewReplacer("%ROTX%", rotX, "%DECAL%", decal, "%EXTRA%", extra).Replace(lookSceneYAML)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return doc
}

func renderLook(t *testing.T, doc *sceneformat.SceneDoc, shading scenemodel.Shading) *image.RGBA {
	t.Helper()
	img, err := scenemodel.RenderImage(doc, lookResolver{}, scenemodel.RenderImageOptions{Width: 64, Height: 64, Shading: shading})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// maxLookDiff returns the largest difference of any color channel between a and b, and where it is.
func maxLookDiff(a, b *image.RGBA) (diff, x, y int) {
	for py := range a.Rect.Dy() {
		for px := range a.Rect.Dx() {
			ca, cb := a.RGBAAt(px, py), b.RGBAAt(px, py)
			for _, d := range []int{int(ca.R) - int(cb.R), int(ca.G) - int(cb.G), int(ca.B) - int(cb.B)} {
				if d < 0 {
					d = -d
				}
				if d > diff {
					diff, x, y = d, px, py
				}
			}
		}
	}
	return diff, x, y
}

// lookShadings are the decal paths a scene decal can take: the unlit overlay in ShadingUnlit, the receivers' lit shaders in ShadingLit, and the overlay in ShadingLit for an unlit: true decal.
var lookShadings = []struct {
	name    string
	shading scenemodel.Shading
	fields  string
}{
	{"unlit shading", scenemodel.ShadingUnlit, ""},
	{"lit decal", scenemodel.ShadingLit, ""},
	{"unlit decal in lit shading", scenemodel.ShadingLit, ", unlit: true"},
}

// TestSceneDecalRegionDrawsOneCell checks #4219's acceptance: a decal with region [0.5, 0, 0.5, 0.5] on a 2x2 sheet renders exactly the top-right cell, as a decal of that cell's solid color does, on every decal path, with no linear filtering blend from the neighbouring cells; region [0, 0.5, 0.5, 0.5] picks the bottom-left cell instead.
func TestSceneDecalRegionDrawsOneCell(t *testing.T) {
	for _, p := range lookShadings {
		t.Run(p.name, func(t *testing.T) {
			got := renderLook(t, lookScene(t, "-1.5708", "texture: fx/sheet.png, size: [3, 3, 2], region: [0.5, 0, 0.5, 0.5]"+p.fields, ""), p.shading)
			want := renderLook(t, lookScene(t, "-1.5708", "texture: fx/green.png, size: [3, 3, 2]"+p.fields, ""), p.shading)
			if c := got.RGBAAt(32, 32); !(int(c.G) > 4*int(c.R) && int(c.G) > 4*int(c.B)) {
				t.Fatalf("center pixel %v, want the top-right cell's green", c)
			}
			if d, x, y := maxLookDiff(got, want); d > 1 {
				t.Errorf("region differs from the solid top-right cell by %d at (%d, %d): got %v, want %v", d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
			}
			bl := renderLook(t, lookScene(t, "-1.5708", "texture: fx/sheet.png, size: [3, 3, 2], region: [0, 0.5, 0.5, 0.5]"+p.fields, ""), p.shading)
			if c := bl.RGBAAt(32, 32); !(int(c.B) > 4*int(c.R) && int(c.B) > 4*int(c.G)) {
				t.Errorf("bottom-left region center pixel %v, want the bottom-left cell's blue", c)
			}
		})
	}
}

// TestSceneDecalOpacityAndTint checks #4219's acceptance for opacity and tint: tint "#ff0000" reddens a white decal, opacity 0.5 halves its contribution, and a tint's alpha scales it as opacity does.
func TestSceneDecalOpacityAndTint(t *testing.T) {
	built, err := scenemodel.Build(lookScene(t, "-1.5708", "texture: fx/white.png, angleFade: [30, 45], opacity: 0.5, tint: '#ff0000', region: [0.5, 0, 0.5, 0.5]", ""), scene3d.NewScene().Root(), lookResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	v := built.Decals[0].Value
	if v.Opacity != 0.5 || v.Albedo != core.RGB(0xff0000) || v.Region != [4]float32{0.5, 0, 0.5, 0.5} ||
		!math3d.ApproxEqual(v.AngleFadeStart, math.Pi/6, 1e-6) || !math3d.ApproxEqual(v.AngleFadeEnd, math.Pi/4, 1e-6) {
		t.Fatalf("decal value %+v, want opacity 0.5, red albedo, the region and a 30-45 degree fade in radians", v)
	}
	built, err = scenemodel.Build(lookScene(t, "-1.5708", "texture: fx/white.png, opacity: 0", ""), scene3d.NewScene().Root(), lookResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if v := built.Decals[0].Value; v.Opacity != 0 || v.AngleFadeStart != scene3d.DefaultDecalAngleFadeStart || v.Albedo != core.RGB(0xffffff) {
		t.Fatalf("decal value %+v, want opacity 0, the default angle fade and white albedo", v)
	}

	const decal = "texture: fx/white.png, size: [3, 3, 2]"
	for _, p := range lookShadings {
		t.Run(p.name, func(t *testing.T) {
			ground := renderLook(t, lookScene(t, "-1.5708", decal+", opacity: 0"+p.fields, ""), p.shading).RGBAAt(32, 32)
			white := renderLook(t, lookScene(t, "-1.5708", decal+p.fields, ""), p.shading).RGBAAt(32, 32)
			red := renderLook(t, lookScene(t, "-1.5708", decal+", tint: '#ff0000'"+p.fields, ""), p.shading).RGBAAt(32, 32)
			half := renderLook(t, lookScene(t, "-1.5708", decal+", tint: '#ff0000', opacity: 0.5"+p.fields, ""), p.shading)
			alpha := renderLook(t, lookScene(t, "-1.5708", decal+", tint: 'rgba(255, 0, 0, 0.5)'"+p.fields, ""), p.shading)
			if !(red.R > 100 && int(red.G)*8 < int(red.R) && int(red.B)*8 < int(red.R)) {
				t.Errorf("red-tinted decal %v, want red", red)
			}
			if white.G < 100 || red.G+60 > white.G {
				t.Errorf("white decal %v and red-tinted one %v, want the tint to take the green and blue away", white, red)
			}
			h := half.RGBAAt(32, 32)
			if p.shading == scenemodel.ShadingUnlit {
				// The unlit overlay blends in display color, so half the contribution is half way between the ground's channel and the decal's.
				if want := (int(ground.G) + int(red.G)) / 2; !(math.Abs(float64(int(h.G)-want)) <= 3) {
					t.Errorf("opacity 0.5 decal %v over ground %v, want green %d, half way to the red decal's %v", h, ground, want, red)
				}
			} else if !(h.G > red.G+20 && h.G+20 < ground.G) {
				t.Errorf("opacity 0.5 decal %v, want its green between the red decal's %v and the ground's %v", h, red, ground)
			}
			if d, x, y := maxLookDiff(alpha, half); d > 1 {
				t.Errorf("tint alpha 0.5 differs from opacity 0.5 by %d at (%d, %d)", d, x, y)
			}
		})
	}
}

// TestSceneDecalAngleFade checks #4219's angle fade: a decal box straddling a box's top edge with angleFade [60, 80] draws on the top face it points at and leaves the perpendicular side face bare, and on ground 45 degrees off its projection a decal draws with the default fade and fades out with angleFade [10, 30].
func TestSceneDecalAngleFade(t *testing.T) {
	// The unit box spans x and z in [-0.5, 0.5] and y in [0, 1]; the decal, centered over its +X edge, reaches 0.25 across its top and down its whole +X side.
	const block = "      - id: block\n        \"y\": 0.5\n        mesh: box\n"
	const side = "      - id: sidecam\n        x: 4\n        \"y\": 0.5\n        rotY: 1.5708\n        camera: {fov: 60, current: true}\n"
	corner := func(camera, decal string) *sceneformat.SceneDoc {
		src := strings.NewReplacer("%ROTX%", "-1.5708", "%DECAL%", decal, "%EXTRA%", block+camera).Replace(lookSceneYAML)
		src = strings.Replace(src, "      - id: mark\n        \"y\": 0.5\n", "      - id: mark\n        x: 0.5\n        \"y\": 1.5\n", 1)
		if camera != "" {
			src = strings.Replace(src, "camera: {fov: 60, current: true}\n      - id: sun", "camera: {fov: 60}\n      - id: sun", 1)
		}
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v\n%s", err, src)
		}
		return doc
	}
	const cornerDecal = "texture: fx/red.png, size: [1.5, 1.5, 3], angleFade: [60, 80]"
	for _, p := range lookShadings {
		t.Run(p.name, func(t *testing.T) {
			// From above, at 18.5 pixels per unit on the top face, x = 0.25 is pixel 36.
			if c := renderLook(t, corner("", cornerDecal+p.fields), p.shading).RGBAAt(36, 32); !isDecalRed(c) {
				t.Errorf("top face under the decal %v, want red", c)
			}
			got := renderLook(t, corner(side, cornerDecal+p.fields), p.shading)
			want := renderLook(t, corner(side, cornerDecal+", opacity: 0"+p.fields), p.shading)
			if d, x, y := maxLookDiff(got, want); d > 1 {
				t.Errorf("seen from +X, the decal changes the side face by %d at (%d, %d): %v, want %v", d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
			}

			// Pitched 45 degrees off straight down, the box still holds the origin.
			const slanted = "texture: fx/red.png, size: [1.5, 1.5, 3]"
			if c := renderLook(t, lookScene(t, "-0.7854", slanted+p.fields, ""), p.shading).RGBAAt(32, 32); !isDecalRed(c) {
				t.Errorf("default fade at 45 degrees: center %v, want red", c)
			}
			faded := renderLook(t, lookScene(t, "-0.7854", slanted+", angleFade: [10, 30]"+p.fields, ""), p.shading)
			bare := renderLook(t, lookScene(t, "-0.7854", slanted+", opacity: 0"+p.fields, ""), p.shading)
			if d, x, y := maxLookDiff(faded, bare); d > 1 {
				t.Errorf("angleFade [10, 30] at 45 degrees leaves the decal by %d at (%d, %d): %v, want %v", d, x, y, faded.RGBAAt(x, y), bare.RGBAAt(x, y))
			}
		})
	}
}

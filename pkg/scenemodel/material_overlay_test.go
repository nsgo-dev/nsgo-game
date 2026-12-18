package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const overlayToonMaterialYAML = `type: material
version: 1
baseColor: '#ff00ff'
roughness: 0.2
shading: toon
toon: {bands: 2, threshold: 0.1, smoothness: 0.05, shadowColor: '#6070a0', rim: 0.3}
outline: {color: '#102030', width: 2}
`

// overlayCrateScene returns a scene of the crate model lit by a sun, with object fields extra (one per line, indented for the object's keys) on the crate.
func overlayCrateScene(extra string) string {
	return `version: 4
name: Overlay
environment:
  sky: {kind: color, color: '#d8e0ec'}
  ambientIntensity: 0.4
  tonemapping: none
layers:
  - name: main
    objects:
      - {id: cam, "y": 1.6, posZ: 2.6, rotX: -0.45, camera: {fov: 50, current: true}}
      - {id: sun, rotX: -0.8, rotY: 0.6, light: {kind: directional, intensity: 2}}
      - id: crate
        rotY: 0.5
        model: models/crate.glb
` + extra
}

func overlayAssets(t *testing.T) *scenemodel.Assets {
	t.Helper()
	return scenemodel.NewAssets(fstest.MapFS{
		"models/crate.glb":             {Data: crateGLB(t)},
		"materials/toon.material.yaml": {Data: []byte(overlayToonMaterialYAML)},
	})
}

func buildOverlayCrate(t *testing.T, extra string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(overlayCrateScene(extra)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), overlayAssets(t))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// crateParts returns the crate model's parts by the glTF material they come from: the textured Wood crate and the Brass lid.
func crateParts(t *testing.T, built *scenemodel.Built) (wood, brass *scenemodel.Part) {
	t.Helper()
	for _, d := range built.Drawables {
		for i := range d.Parts {
			p := &d.Parts[i]
			switch d.Node.Name {
			case "Crate":
				wood = p
			case "Lid":
				brass = p
			}
		}
	}
	if wood == nil || brass == nil {
		t.Fatalf("crate parts not found: wood %v, brass %v", wood != nil, brass != nil)
	}
	return wood, brass
}

// TestMaterialOverlayKeepsModelMaterials checks that materialOverlay lays a material file's toon shading, toon controls, outline and rim over each of a model's own glTF materials, keeping their base colors, textures and other surface values, with one material per glTF material and file, while material alone still replaces them all.
func TestMaterialOverlayKeepsModelMaterials(t *testing.T) {
	own := buildOverlayCrate(t, "")
	replaced := buildOverlayCrate(t, "        material: materials/toon.material.yaml\n")
	overlay := buildOverlayCrate(t, "        material: materials/toon.material.yaml\n        materialOverlay: true\n")
	local := buildOverlayCrate(t, "        material: materials/toon.material.yaml\n        materialOverlay: true\n        localMaterial: true\n")

	ownWood, ownBrass := crateParts(t, own)
	repWood, repBrass := crateParts(t, replaced)
	wood, brass := crateParts(t, overlay)
	localWood, _ := crateParts(t, local)
	file := repWood.Material

	if repWood.Material.BaseColorTexture != nil || repWood.MaterialID != repBrass.MaterialID {
		t.Fatal("material without materialOverlay no longer replaces every material of the model")
	}
	for _, tc := range []struct {
		name     string
		got, own *scenemodel.Part
	}{{"wood", wood, ownWood}, {"brass", brass, ownBrass}} {
		m, o := tc.got.Material, tc.own.Material
		if m.BaseColor != o.BaseColor || (m.BaseColorTexture != nil) != (o.BaseColorTexture != nil) || m.Metallic != o.Metallic || m.Roughness != o.Roughness {
			t.Fatalf("%s overlay surface = (base %v, texture %v, metallic %v, roughness %v), want the model's own (%v, %v, %v, %v)", tc.name, m.BaseColor, m.BaseColorTexture != nil, m.Metallic, m.Roughness, o.BaseColor, o.BaseColorTexture != nil, o.Metallic, o.Roughness)
		}
		if m.Shading != scenemodel.MaterialToon || m.Toon.Bands != file.Toon.Bands || m.Toon.Rim != file.Toon.Rim || m.Toon.Smoothness != file.Toon.Smoothness || m.Toon.Threshold == nil || *m.Toon.Threshold != *file.Toon.Threshold || m.Toon.ShadowColor != file.Toon.ShadowColor {
			t.Fatalf("%s overlay toon = (%v, %+v), want the file's (%v, %+v)", tc.name, m.Shading, m.Toon, file.Shading, file.Toon)
		}
		if !m.HasOutline() || m.OutlineColor != file.OutlineColor || m.OutlineWidth != file.OutlineWidth || m.OutlineScreen != file.OutlineScreen {
			t.Fatalf("%s overlay outline = (%v, %v, %v), want the file's (%v, %v, %v)", tc.name, m.OutlineColor, m.OutlineWidth, m.OutlineScreen, file.OutlineColor, file.OutlineWidth, file.OutlineScreen)
		}
	}
	if wood.Material.BaseColorTexture == nil {
		t.Fatal("overlaid wood lost its planks texture")
	}
	ids := map[uint32]string{ownWood.MaterialID: "own wood", ownBrass.MaterialID: "own brass", repWood.MaterialID: "replaced"}
	for name, id := range map[string]uint32{"overlay wood": wood.MaterialID, "overlay brass": brass.MaterialID} {
		if other, ok := ids[id]; ok && id != 0 {
			t.Fatalf("%s shares material ID %d with %s", name, id, other)
		}
		ids[id] = name
	}
	if localWood.MaterialID == wood.MaterialID {
		t.Fatal("localMaterial with materialOverlay shares the shared overlay's material ID")
	}
}

// TestMaterialOverlayRendersModelTexturesToonShaded renders the crate with its toon material laid over its own materials, checks it against testdata/golden/material_overlay.png, and checks the render keeps the planks' two colors, which replacing the materials paints over in the file's flat magenta, and is cel shaded, unlike the model's own PBR materials. UPDATE_GOLDEN=1 rewrites the reference.
func TestMaterialOverlayRendersModelTexturesToonShaded(t *testing.T) {
	const w, h = 160, 120
	render := func(extra string) *image.RGBA {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(overlayCrateScene(extra)))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		img, err := scenemodel.RenderImage(doc, overlayAssets(t), scenemodel.RenderImageOptions{Width: w, Height: h})
		if err != nil {
			t.Fatalf("RenderImage: %v", err)
		}
		return img
	}
	own := render("")
	replaced := render("        material: materials/toon.material.yaml\n")
	overlay := render("        material: materials/toon.material.yaml\n        materialOverlay: true\n")
	assertReference(t, gametest.GoldenPath("", "material_overlay"), overlay)

	// Planks are orange (red well above blue) or dark brown; the file's base color is magenta (blue above green).
	count := func(img *image.RGBA) (orange, magenta int) {
		for y := range h {
			for x := range w {
				c := img.RGBAAt(x, y)
				switch {
				case int(c.R) > int(c.B)+80 && c.G > c.B:
					orange++
				case int(c.R) > int(c.G)+60 && int(c.B) > int(c.G)+60:
					magenta++
				}
			}
		}
		return orange, magenta
	}
	if o, m := count(replaced); o > 20 || m < 300 {
		t.Fatalf("replaced materials: %d orange and %d magenta pixels, want the file's magenta only", o, m)
	}
	if o, m := count(overlay); o < 300 || m > 20 {
		t.Fatalf("overlaid materials: %d orange and %d magenta pixels, want the planks' orange and no magenta", o, m)
	}
	if bytes.Equal(own.Pix, overlay.Pix) {
		t.Fatal("overlaid materials render the same as the model's own PBR materials")
	}
}

func TestMaterialOverlayValidation(t *testing.T) {
	for _, tc := range []struct {
		name, scene, want string
	}{
		{"without material", "version: 4\nname: S\nlayers:\n  - name: main\n    objects:\n      - {id: crate, model: models/crate.glb, materialOverlay: true}\n", "materialOverlay requires material"},
		{"without model", "version: 4\nname: S\nlayers:\n  - name: main\n    objects:\n      - {id: ball, mesh: sphere, material: materials/toon.material.yaml, materialOverlay: true}\n", "materialOverlay requires material and a model or gridMap"},
		{"version 3", "version: 3\nname: S\nlayers:\n  - name: main\n    objects:\n      - {id: crate, model: models/crate.glb, material: materials/toon.material.yaml, materialOverlay: true}\n", "materialOverlay needs version 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.scene))
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), tc.want) || len(fe.Path) == 0 || fe.Path[len(fe.Path)-1] != "materialOverlay" {
				t.Fatalf("Parse error = %v, want a FieldError at materialOverlay containing %q", err, tc.want)
			}
		})
	}
}

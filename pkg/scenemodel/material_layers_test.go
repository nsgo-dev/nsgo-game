package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// columnsPNG encodes a w x h PNG whose column x is cols[x*len(cols)/w].
func columnsPNG(t *testing.T, w, h int, cols ...color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, cols[x*len(cols)/w])
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// buildToonSphereFS builds the toon repro sphere, lit by its white directional light alone, with the material file mat and the extra files of fsys.
func buildToonSphereFS(t *testing.T, mat string, fsys fstest.MapFS) *scenemodel.Built {
	t.Helper()
	fsys["materials/cel.material.yaml"] = &fstest.MapFile{Data: []byte(mat)}
	doc, err := sceneformat.Parse([]byte(toonSphereSceneYAML("#000000", 0)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// TestToonRampShadesEachNDotLThroughRamp draws a white toon sphere, which also asks for two bands, under one white light with a four-texel ramp read with nearest filtering, and checks that every pixel of the sphere takes one of the ramp's colors and that all four appear, so the ramp replaces the bands (#4233).
func TestToonRampShadesEachNDotLThroughRamp(t *testing.T) {
	ramp := []color.RGBA{{R: 255, A: 255}, {G: 255, A: 255}, {B: 255, A: 255}, {R: 255, G: 255, B: 255, A: 255}}
	built := buildToonSphereFS(t, "type: material\nversion: 1\nbaseColor: '#ffffff'\nshading: toon\nfilter: nearest\ntoon:\n  bands: 2\n  ramp: textures/ramp.png\n", fstest.MapFS{
		"textures/ramp.png": {Data: columnsPNG(t, 4, 1, ramp...)},
	})
	var part *scenemodel.Part
	for _, d := range built.Drawables {
		if d.Object == "ball" {
			part = &d.Parts[0]
		}
	}
	if part == nil || part.Material.Toon.Ramp == nil || part.Material.Toon.Ramp.Name != "textures/ramp.png" {
		t.Fatalf("ball toon ramp = %+v, want textures/ramp.png", part)
	}
	img := renderToonScene(t, built, scenemodel.ShadingLit)
	clearCol := color.RGBA{R: 0x10, G: 0x14, B: 0x1c, A: 255}
	counts := make([]int, len(ramp))
	sphere, other := 0, 0
	for y := range renderHeight {
		for x := range renderWidth {
			c := img.RGBAAt(x, y)
			if nearRGBA(c, clearCol, 1) {
				continue
			}
			sphere++
			found := false
			for i, rc := range ramp {
				if nearRGBA(c, rc, 3) {
					counts[i]++
					found = true
					break
				}
			}
			if !found {
				other++
			}
		}
	}
	if sphere < 1000 {
		t.Fatalf("sphere covers %d pixels, want >= 1000", sphere)
	}
	for i, n := range counts {
		if n < 50 {
			t.Fatalf("ramp texel %d (%v) colors %d pixels, want >= 50 (counts %v of %d)", i, ramp[i], n, counts, sphere)
		}
	}
	if other > sphere/50 {
		t.Fatalf("%d of %d sphere pixels take no ramp color, want the ramp to color every light share (counts %v)", other, sphere, counts)
	}
}

// TestToonRimColorAndShape checks that toon.rimColor tints the rim, red adding only to the red channel of silhouette pixels, and that a lower toon.rimThreshold widens it (#4233).
func TestToonRimColorAndShape(t *testing.T) {
	const base = "type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n"
	plain := renderToonScene(t, buildToonSphereFS(t, base+"  rim: 0\n", fstest.MapFS{}), scenemodel.ShadingLit)
	red := renderToonScene(t, buildToonSphereFS(t, base+"  rim: 1\n  rimColor: '#ff0000'\n", fstest.MapFS{}), scenemodel.ShadingLit)
	wide := renderToonScene(t, buildToonSphereFS(t, base+"  rim: 1\n  rimColor: '#ff0000'\n  rimThreshold: 0.3\n  rimSmoothness: 0\n", fstest.MapFS{}), scenemodel.ShadingLit)
	reddened := func(img *image.RGBA) int {
		n := 0
		for y := range renderHeight {
			for x := range renderWidth {
				a, b := plain.RGBAAt(x, y), img.RGBAAt(x, y)
				if absInt(int(b.G)-int(a.G)) > 2 || absInt(int(b.B)-int(a.B)) > 2 {
					t.Fatalf("pixel (%d, %d) = %v, want only its red channel above %v", x, y, b, a)
				}
				if int(b.R)-int(a.R) > 40 {
					n++
				}
			}
		}
		return n
	}
	n, nWide := reddened(red), reddened(wide)
	if n < 100 {
		t.Fatalf("red rim reddened %d pixels, want >= 100", n)
	}
	if nWide < n+200 {
		t.Fatalf("rimThreshold 0.3 reddened %d pixels, want well above the default edge's %d", nWide, n)
	}
}

// TestClearcoatMapFromMaterialFile checks that a material file's clearcoatMap reaches Material.ClearcoatTexture and scales the coat: a white map draws as no map does, a black one removes the coat's highlight (#4233).
func TestClearcoatMapFromMaterialFile(t *testing.T) {
	const sceneYAML = `version: 4
name: ClearcoatMapFile
environment:
  tonemapping: none
  iblIntensity: 0
  ambientIntensity: 0
layers:
  - name: main
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.45
        light:
          kind: directional
          intensity: 4
      - id: cam
        posZ: 3.2
        camera:
          fov: 35
          current: true
      - id: ball
        mesh: sphere
        material: materials/ball.material.yaml
`
	white := color.RGBA{R: 255, G: 255, B: 255, A: 255}
	black := color.RGBA{A: 255}
	render := func(mapLine string) (*image.RGBA, *scenemodel.Material) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fstest.MapFS{
			"materials/ball.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#000000'\nroughness: 1\nclearcoat: 1\nclearcoatRoughness: 0.05\n" + mapLine)},
			"textures/white.png":           {Data: columnsPNG(t, 4, 4, white)},
			"textures/black.png":           {Data: columnsPNG(t, 4, 4, black)},
		}))
		if err != nil {
			t.Fatal(err)
		}
		var m *scenemodel.Material
		for _, d := range built.Drawables {
			if d.Object == "ball" {
				m = &d.Parts[0].Material
			}
		}
		return renderToonScene(t, built, scenemodel.ShadingLit), m
	}
	// coat returns the brightest pixel's R + G + B: the sharp highlight of the smooth coat, which the black, fully rough ball beneath cannot draw.
	coat := func(img *image.RGBA) int {
		n := 0
		for y := range renderHeight {
			for x := range renderWidth {
				c := img.RGBAAt(x, y)
				n = max(n, int(c.R)+int(c.G)+int(c.B))
			}
		}
		return n
	}
	none, _ := render("")
	whiteImg, whiteMat := render("clearcoatMap:\n  texture: textures/white.png\n")
	blackImg, blackMat := render("clearcoatMap:\n  texture: textures/black.png\n  repeat: false\n")
	if whiteMat.ClearcoatTexture == nil || whiteMat.ClearcoatTexture.Name != "textures/white.png" || blackMat.ClearcoatTexture == nil {
		t.Fatalf("clearcoat textures = %v and %v, want the files' maps", whiteMat.ClearcoatTexture, blackMat.ClearcoatTexture)
	}
	full, withWhite, withBlack := coat(none), coat(whiteImg), coat(blackImg)
	if full < 600 {
		t.Fatalf("coated ball's brightest pixel sums %d, want a clearcoat highlight", full)
	}
	if absInt(withWhite-full) > 6 {
		t.Fatalf("white clearcoatMap's brightest pixel sums %d, no map's %d, want the same", withWhite, full)
	}
	if withBlack > full/2 {
		t.Fatalf("black clearcoatMap's brightest pixel sums %d, no map's %d, want the coat's highlight gone", withBlack, full)
	}
}

// threeMaterialGLTF returns a .gltf with one mesh of three triangles, each a primitive of its own material, named Skin, Cloth and Metal, every one white.
func threeMaterialGLTF(t *testing.T) []byte {
	t.Helper()
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	put(-1, 0, 0, -0.5, 1, 0, 0, 0, 0, 0, 0, 0, 0.5, 1, 0, 1, 0, 0, 1, 0, 0, 1.5, 1, 0, 2, 0, 0)
	for range 9 {
		put(0, 0, 1)
	}
	for i := range uint16(9) {
		_ = binary.Write(&bin, binary.LittleEndian, i)
	}
	_ = binary.Write(&bin, binary.LittleEndian, uint16(0))
	accessors := []any{
		map[string]any{"bufferView": 0, "componentType": 5126, "count": 9, "type": "VEC3", "min": []float32{-1, 0, 0}, "max": []float32{2, 1, 0}},
		map[string]any{"bufferView": 1, "componentType": 5126, "count": 9, "type": "VEC3"},
	}
	var prims, mats []any
	for i, name := range []string{"Skin", "Cloth", "Metal"} {
		accessors = append(accessors, map[string]any{"bufferView": 2, "byteOffset": 6 * i, "componentType": 5123, "count": 3, "type": "SCALAR"})
		prims = append(prims, map[string]any{"attributes": map[string]int{"POSITION": 0, "NORMAL": 1}, "indices": 2 + i, "material": i})
		mats = append(mats, map[string]any{"name": name, "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "metallicFactor": 0, "roughnessFactor": 1}})
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": "Body", "mesh": 0}},
		"meshes":      []any{map[string]any{"name": "Body", "primitives": prims}},
		"materials":   mats,
		"buffers":     []any{map[string]any{"byteLength": bin.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())}},
		"bufferViews": []any{map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": 108}, map[string]any{"buffer": 0, "byteOffset": 108, "byteLength": 108}, map[string]any{"buffer": 0, "byteOffset": 216, "byteLength": 18}},
		"accessors":   accessors,
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

const importMaterialsSceneYAML = `version: 4
name: ImportMaterials
layers:
  - name: main
    objects:
      - id: body
        model: models/body.gltf
`

// TestImportSettingsMaterialsReplaceNamedGLTFMaterials checks that a model's import settings model.materials replace the two glTF materials they name with their files, without any scene change, and leave the third as the glTF has it (#4233).
func TestImportSettingsMaterialsReplaceNamedGLTFMaterials(t *testing.T) {
	fsys := fstest.MapFS{
		"models/body.gltf":              {Data: threeMaterialGLTF(t)},
		"models/body.gltf.import.yaml":  {Data: []byte("version: 2\nmodel:\n  materials:\n    Skin: materials/skin.material.yaml\n    Cloth: materials/cloth.material.yaml\n")},
		"materials/skin.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\nshading: toon\n")},
		"materials/cloth.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#0000ff'\nroughness: 0.5\n")},
	}
	doc, err := sceneformat.Parse([]byte(importMaterialsSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	var parts []scenemodel.Part
	for _, d := range built.Drawables {
		parts = append(parts, d.Parts...)
	}
	if len(parts) != 3 {
		t.Fatalf("model built %d parts, want 3", len(parts))
	}
	skin, cloth, metal := parts[0].Material, parts[1].Material, parts[2].Material
	if skin.Shading != scenemodel.MaterialToon || skin.BaseColor.X != 1 || skin.BaseColor.Z != 0 {
		t.Fatalf("Skin part material = %+v, want materials/skin.material.yaml's red toon", skin)
	}
	if cloth.BaseColor.Z != 1 || cloth.BaseColor.X != 0 || cloth.Roughness != 0.5 {
		t.Fatalf("Cloth part material = %+v, want materials/cloth.material.yaml's blue", cloth)
	}
	if metal.Shading != scenemodel.MaterialPBR || metal.BaseColor.X != 1 || metal.BaseColor.Z != 1 {
		t.Fatalf("Metal part material = %+v, want the glTF's white", metal)
	}
	if parts[0].MaterialID == parts[1].MaterialID || parts[1].MaterialID == parts[2].MaterialID {
		t.Fatalf("material IDs = %d, %d, %d, want three distinct", parts[0].MaterialID, parts[1].MaterialID, parts[2].MaterialID)
	}

	fsys["models/body.gltf.import.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nmodel:\n  materials:\n    Skn: materials/skin.material.yaml\n")}
	if _, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys)); err == nil || !strings.Contains(err.Error(), `no material named "Skn"`) {
		t.Fatalf("Build with a misspelt material name = %v, want an error naming it", err)
	}
}

// TestToonRampFullRangeShadesTheShadowedSide draws a white toon sphere with a red-to-white ramp and checks that rampRange full grades the side facing away from the light, which lit leaves at the ramp's red end, and that lit draws what leaving the field out does (#5071).
func TestToonRampFullRangeShadesTheShadowedSide(t *testing.T) {
	cols := make([]color.RGBA, 256)
	for i := range cols {
		cols[i] = color.RGBA{R: 255, G: uint8(i), B: uint8(i), A: 255}
	}
	ramp := columnsPNG(t, 256, 1, cols...)
	draw := func(field string) *image.RGBA {
		return renderToonScene(t, buildToonSphereFS(t, "type: material\nversion: 1\nbaseColor: '#ffffff'\nshading: toon\ntoon:\n  ramp: textures/ramp.png\n"+field, fstest.MapFS{"textures/ramp.png": {Data: ramp}}), scenemodel.ShadingLit)
	}
	unset, lit, full := draw(""), draw("  rampRange: lit\n"), draw("  rampRange: full\n")
	if !bytes.Equal(unset.Pix, lit.Pix) {
		t.Error("rampRange lit draws differently from an unset one")
	}
	// Half-Lambert never reads left of clamp(N·L, 0, 1), so no pixel loses green, and the red pixels past the terminator spread over the ramp's left half.
	red, graded := 0, 0
	for y := range renderHeight {
		for x := range renderWidth {
			a, b := lit.RGBAAt(x, y), full.RGBAAt(x, y)
			if int(b.G) < int(a.G)-2 {
				t.Fatalf("pixel (%d, %d) = %v with the full range, darker than %v", x, y, b, a)
			}
			if nearRGBA(a, color.RGBA{R: 255, A: 255}, 2) {
				red++
				if b.G > 10 && b.G < 190 {
					graded++
				}
			}
		}
	}
	if red < 200 || graded < red/2 {
		t.Errorf("%d of the %d pixels facing away from the light are graded, want most of at least 200", graded, red)
	}
}

// TestToonRimLightingMixFollowsTheLight checks that toon.rimLightingMix 1 leaves the rim only where the light reaches, and 0 draws what leaving the field out does (#5071).
func TestToonRimLightingMixFollowsTheLight(t *testing.T) {
	const base = "type: material\nversion: 1\nbaseColor: '#3c8ce6'\nshading: toon\ntoon:\n  bands: 3\n"
	draw := func(fields string) *image.RGBA {
		return renderToonScene(t, buildToonSphereFS(t, base+fields, fstest.MapFS{}), scenemodel.ShadingLit)
	}
	const rim = "  rim: 1\n  rimColor: '#ff0000'\n"
	plain, unlit, zero, mixed := draw("  rim: 0\n"), draw(rim), draw(rim+"  rimLightingMix: 0\n"), draw(rim+"  rimLightingMix: 1\n")
	if !bytes.Equal(unlit.Pix, zero.Pix) {
		t.Error("rimLightingMix 0 draws differently from an unset one")
	}
	// The scene has no ambient light, so the sphere is black where its one light does not reach.
	dark, lit := 0, 0
	for y := range renderHeight {
		for x := range renderWidth {
			p, u, m := plain.RGBAAt(x, y), unlit.RGBAAt(x, y), mixed.RGBAAt(x, y)
			if int(u.R)-int(p.R) <= 40 {
				continue
			}
			if p.B < 3 {
				dark++
				if !nearRGBA(m, p, 2) {
					t.Fatalf("pixel (%d, %d) = %v on the side away from the light, want no rim over %v", x, y, m, p)
				}
			} else if int(m.R)-int(p.R) > 40 {
				lit++
			}
		}
	}
	if dark < 50 || lit < 20 {
		t.Errorf("the rim covers %d unlit pixels and keeps its color on %d lit ones, want at least 50 and 20", dark, lit)
	}
}

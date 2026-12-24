package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func emissiveStrengthAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"textures/white.png":               {Data: encodeSolidPNG(t, 2, 2, color.NRGBA{R: 255, G: 255, B: 255, A: 255})},
		"materials/lamp.material.yaml":     {Data: []byte("type: material\nversion: 1\nemissive: '#ffd28a'\n")},
		"materials/lamp_hdr.material.yaml": {Data: []byte("type: material\nversion: 1\nemissive: '#ffd28a'\nemissiveStrength: 2.5\n")},
		"materials/lamp_off.material.yaml": {Data: []byte("type: material\nversion: 1\nemissive: '#ffd28a'\nemissiveStrength: 0\n")},
		"materials/map.material.yaml":      {Data: []byte("type: material\nversion: 1\nemissiveStrength: 2.5\nemissiveMap:\n  texture: textures/white.png\n")},
		"materials/map_both.material.yaml": {Data: []byte("type: material\nversion: 1\nemissive: '#ffd28a'\nemissiveStrength: 2.5\nemissiveMap:\n  texture: textures/white.png\n  strength: 2\n")},
	}
}

func emissiveByObject(built *scenemodel.Built) map[string]math3d.Vec3 {
	got := map[string]math3d.Vec3{}
	for _, d := range built.Drawables {
		if len(d.Parts) > 0 {
			got[d.Object] = d.Parts[0].Material.Emissive
		}
	}
	return got
}

// TestMaterialEmissiveStrengthScalesEmission checks that a material file's emissiveStrength multiplies its emissive color, and the emission map's output when it has one, so the color glows past 1 without a dummy map.
func TestMaterialEmissiveStrengthScalesEmission(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - {id: lamp, mesh: box, material: materials/lamp.material.yaml}
      - {id: lamp_hdr, x: 2, mesh: box, material: materials/lamp_hdr.material.yaml}
      - {id: lamp_off, x: 4, mesh: box, material: materials/lamp_off.material.yaml}
      - {id: map, x: 6, mesh: box, material: materials/map.material.yaml}
      - {id: map_both, x: 8, mesh: box, material: materials/map_both.material.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(emissiveStrengthAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	got := emissiveByObject(built)
	plain := got["lamp"]
	if !(plain.X >= 0.99) || !(plain.X <= 1) {
		t.Fatalf("lamp emissive = %v, want a red channel of 1 for #ffd28a", plain)
	}
	assertVec3Near(t, "lamp_hdr emissive", got["lamp_hdr"], plain.Scale(2.5), 1e-6)
	assertVec3Near(t, "lamp_off emissive", got["lamp_off"], math3d.Vec3{}, 0)
	assertVec3Near(t, "map emissive", got["map"], math3d.Vec3{X: 2.5, Y: 2.5, Z: 2.5}, 1e-6)
	assertVec3Near(t, "map_both emissive", got["map_both"], plain.Scale(5), 1e-6)
}

// TestExportGLBMaterialEmissiveStrengthRoundTrip checks that a material file's emissiveStrength exports as KHR_materials_emissive_strength and that building the exported GLB back gives the same emission.
func TestExportGLBMaterialEmissiveStrengthRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - {id: lamp_hdr, mesh: box, material: materials/lamp_hdr.material.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(emissiveStrengthAssets(t)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := emissiveByObject(built)["lamp_hdr"]

	data := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if !slices.Contains(loaded.ExtensionsUsed, "KHR_materials_emissive_strength") {
		t.Fatalf("extensionsUsed = %v, want KHR_materials_emissive_strength", loaded.ExtensionsUsed)
	}
	if len(loaded.Materials) != 1 {
		t.Fatalf("materials = %d, want 1", len(loaded.Materials))
	}
	gm := loaded.Materials[0]
	strength, err := gm.EmissiveStrength()
	if err != nil {
		t.Fatalf("EmissiveStrength: %v", err)
	}
	if !(math.Abs(float64(strength-2.5)) <= 1e-5) {
		t.Fatalf("emissiveStrength = %v, want 2.5", strength)
	}
	assertVec3Near(t, "exported emissiveFactor x strength", gm.EmissiveFactor.Scale(strength), want, 1e-5)

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	if len(rt.Drawables) != 1 || len(rt.Drawables[0].Parts) != 1 {
		t.Fatalf("rebuilt drawables = %d, want one with one part", len(rt.Drawables))
	}
	assertVec3Near(t, "rebuilt emissive", rt.Drawables[0].Parts[0].Material.Emissive, want, 1e-5)
}

// TestRendererGlowMaterialEmissiveStrengthMatchesGLTF checks that emissiveStrength lifts a material file's emissive color above a glow threshold of 1.5 that the plain color stays under, and that the orb blooms the same as the glTF material it exports to.
func TestRendererGlowMaterialEmissiveStrengthMatchesGLTF(t *testing.T) {
	fsys := emissiveStrengthAssets(t)
	sceneFor := func(orb string) *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte(`version: 4
environment:
  sky: {kind: color, color: "#05060a"}
  tonemapping: aces
  glow: {intensity: 1.5, threshold: 1.5, softKnee: 0.1, radius: 2, halfRes: true}
layers:
  - name: world
    objects:
      - id: cam
        posZ: 5
        camera: {fov: 50, current: true}
      - id: key
        rotX: -40
        light: {kind: directional, intensity: 0.2}
      - ` + orb + `
`))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	render := func(doc *sceneformat.SceneDoc, assets fstest.MapFS) *image.RGBA {
		return renderWithRendererRecordScene(t, buildDoc(t, doc, scenemodel.NewAssets(assets)), bloomW, bloomH, 1)
	}

	fileDoc := sceneFor("{id: orb, mesh: sphere, material: materials/lamp_hdr.material.yaml}")
	hdr := render(fileDoc, fsys)
	ldr := render(sceneFor("{id: orb, mesh: sphere, material: materials/lamp.material.yaml}"), fsys)

	midY := bloomH / 2
	left := -1
	for x := range bloomW / 2 {
		c, bg := ldr.RGBAAt(x, midY), ldr.RGBAAt(0, 0)
		if absDiff(c.R, bg.R) > 30 || absDiff(c.G, bg.G) > 30 || absDiff(c.B, bg.B) > 30 {
			left = x
			break
		}
	}
	if left < 6 {
		t.Fatalf("orb left edge = %d, want the orb inside the frame", left)
	}
	if h, l := hdr.RGBAAt(left-4, midY), ldr.RGBAAt(left-4, midY); pixelLumaSum(h) <= pixelLumaSum(l)+15 {
		t.Errorf("halo at (%d, %d): emissiveStrength 2.5 = %v, plain = %v, want emissiveStrength to bloom past threshold 1.5", left-4, midY, h, l)
	}

	built := buildDoc(t, fileDoc, scenemodel.NewAssets(fsys))
	gltfDoc := sceneFor("{id: orb, model: orb.glb}")
	glb := render(gltfDoc, fstest.MapFS{"orb.glb": {Data: exportBytes(t, built, scenemodel.ExportOptions{})}})
	worst := 0
	for i := range hdr.Pix {
		worst = max(worst, int(absDiff(hdr.Pix[i], glb.Pix[i])))
	}
	if worst > 3 {
		t.Errorf("material file and exported glTF renders differ by up to %d per channel, want at most 3", worst)
	}
}

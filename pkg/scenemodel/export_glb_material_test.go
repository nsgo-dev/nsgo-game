package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBClearcoatIORRoundTrip exports material files with clearcoat, IOR, toon shading and rim lighting, checks that clearcoat and IOR are written as KHR_materials_clearcoat and KHR_materials_ior and read back unchanged, and that toon and rim are reported as dropped material properties.
func TestExportGLBClearcoatIORRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: coated
        mesh: sphere
        material: materials/coated.material.yaml
      - id: toon
        mesh: sphere
        x: 2
        material: materials/toon.material.yaml
      - id: rim
        mesh: sphere
        x: 4
        material: materials/rim.material.yaml
      - id: plain
        mesh: sphere
        x: 6
        material: materials/plain.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/coated.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Coated\nbaseColor: '#8a0d12'\nmetallic: 0.6\nroughness: 0.6\nclearcoat: 1\nclearcoatRoughness: 0.05\nior: 1.33\n")},
		"materials/toon.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Toon\nbaseColor: '#2244cc'\nshading: toon\n")},
		"materials/rim.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Rim\nbaseColor: '#22cc44'\nrim: {amount: 0.5}\n")},
		"materials/plain.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Plain\nbaseColor: '#cccccc'\n")},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	want := []scenemodel.ExportSkipped{
		{Kind: "material_property", Target: "materials/toon.material.yaml", Detail: "shading: toon"},
		{Kind: "material_property", Target: "materials/rim.material.yaml", Detail: "rim"},
	}
	if !slices.Equal(report.Skipped, want) {
		t.Fatalf("skipped = %+v, want %+v", report.Skipped, want)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_clearcoat", "KHR_materials_ior"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	byName := map[string]gltf.Material{}
	for _, m := range loaded.Materials {
		byName[m.Name] = m
	}
	coated := byName["materials/coated.material.yaml"]
	if cc := coated.Clearcoat; cc == nil || cc.Factor != 1 || !(math.Abs(float64(cc.RoughnessFactor-0.05)) <= 1e-6) {
		t.Fatalf("coated clearcoat = %+v, want factor 1 and roughness 0.05", cc)
	}
	if ior, err := coated.IOR(); err != nil || !(math.Abs(float64(ior-1.33)) <= 1e-6) {
		t.Fatalf("coated ior = %v (%v), want 1.33", ior, err)
	}
	for _, name := range []string{"materials/toon.material.yaml", "materials/rim.material.yaml", "materials/plain.material.yaml"} {
		m := byName[name]
		if m.Clearcoat != nil || len(m.Extensions) != 0 {
			t.Fatalf("%s extensions = %v, want none", name, m.Extensions)
		}
	}

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	src := map[string]scenemodel.Material{}
	for _, d := range built.Drawables {
		src[d.Object] = d.Parts[0].Material
	}
	got := map[string]scenemodel.Material{}
	for _, d := range rt.Drawables {
		got[d.Node.Name] = d.Parts[0].Material
	}
	for _, id := range []string{"coated", "toon", "rim", "plain"} {
		s, g := src[id], got[id]
		if g.Clearcoat != s.Clearcoat || !(math.Abs(float64(g.ClearcoatRoughness-s.ClearcoatRoughness)) <= 1e-6) || !(math.Abs(float64(g.EffectiveIOR()-s.EffectiveIOR())) <= 1e-6) {
			t.Fatalf("%s rebuilt clearcoat %v/%v ior %v, want %v/%v ior %v", id, g.Clearcoat, g.ClearcoatRoughness, g.EffectiveIOR(), s.Clearcoat, s.ClearcoatRoughness, s.EffectiveIOR())
		}
	}
}

// TestExportGLBReportsDroppedMaterialProperties checks that each material setting glTF cannot carry is reported once under its material file key, and not where Renderer would not draw it.
func TestExportGLBReportsDroppedMaterialProperties(t *testing.T) {
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	base := scenemodel.Material{BaseColor: white, Roughness: 1}
	with := func(f func(*scenemodel.Material)) scenemodel.Material {
		m := base
		f(&m)
		return m
	}
	tests := []struct {
		name string
		mat  scenemodel.Material
		want string
	}{
		{"toon", with(func(m *scenemodel.Material) { m.Shading = scenemodel.MaterialToon }), "shading: toon"},
		{"outline", with(func(m *scenemodel.Material) { m.OutlineColor, m.OutlineWidth = white, 2 }), "outline"},
		{"rim", with(func(m *scenemodel.Material) { m.Rim.Amount = 0.5 }), "rim"},
		{"backlight", with(func(m *scenemodel.Material) { m.Backlight.Color = [3]float32{0.2, 0.1, 0} }), "backlight"},
		{"anisotropy", with(func(m *scenemodel.Material) { m.Anisotropy.Strength = 0.8 }), ""},
		{"subsurface", with(func(m *scenemodel.Material) {
			m.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.3, 0.2}, Radius: 0.05}
		}), ""},
		{"thin_subsurface", with(func(m *scenemodel.Material) {
			m.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.3, 0.2}}
		}), ""},
		{"toon_subsurface", with(func(m *scenemodel.Material) {
			m.Shading, m.Subsurface = scenemodel.MaterialToon, render3d.SubsurfaceFeature{Amount: 0.5, Radius: 0.05}
		}), "shading: toon"},
		{"sheen", with(func(m *scenemodel.Material) {
			m.Sheen = render3d.SheenFeature{Color: [3]float32{0.8, 0.7, 0.6}, Roughness: 0.4}
		}), ""},
		{"height", with(func(m *scenemodel.Material) {
			m.HeightTexture = &scenemodel.Texture{Name: "height"}
			m.Height.Scale = 0.05
		}), "heightMap"},
		{"displacement", with(func(m *scenemodel.Material) {
			m.DisplacementTexture = &scenemodel.Texture{Name: "relief"}
			m.Displacement.Scale = 0.1
		}), "displacement"},
		{"displacement_off", with(func(m *scenemodel.Material) { m.DisplacementTexture = &scenemodel.Texture{Name: "relief"} }), ""},
		{"triplanar", with(func(m *scenemodel.Material) { m.Triplanar = true }), "uv.triplanar"},
		{"hash", with(func(m *scenemodel.Material) { m.AlphaHash = true }), "alpha.hash"},
		{"blend", with(func(m *scenemodel.Material) { m.AlphaMode, m.Blend = render3d.AlphaBlend, scenemodel.MaterialBlendAdd }), "blend"},
		{"cull", with(func(m *scenemodel.Material) { m.CullFront, m.DoubleSided = true, true }), "cull: front"},
		{"depthwrite", with(func(m *scenemodel.Material) { m.DepthWrite = scenemodel.DepthWriteOff }), "depth.write"},
		{"depthtest", with(func(m *scenemodel.Material) { m.NoDepthTest = true }), "depth.test"},
		{"unlit_rim", with(func(m *scenemodel.Material) { m.Unlit, m.Rim.Amount = true, 0.5 }), ""},
		{"toon_rim", with(func(m *scenemodel.Material) { m.Shading, m.Rim.Amount = scenemodel.MaterialToon, 0.5 }), "shading: toon"},
		{"transmissive_toon", with(func(m *scenemodel.Material) { m.Transmission, m.Shading = 0.5, scenemodel.MaterialToon }), ""},
		{"blend_normal", with(func(m *scenemodel.Material) { m.AlphaMode = render3d.AlphaBlend }), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.mat.Name = tt.name
			built := singleTriangleScene(t, tt.mat)
			var report scenemodel.ExportReport
			exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
			var want []scenemodel.ExportSkipped
			if tt.want != "" {
				want = []scenemodel.ExportSkipped{{Kind: "material_property", Target: tt.name, Detail: tt.want}}
			}
			if !slices.Equal(report.Skipped, want) {
				t.Fatalf("skipped = %+v, want %+v", report.Skipped, want)
			}
		})
	}
}

// TestExportGLBSheenAndSubsurfaceRoundTrip exports material files with sheen, a thin subsurface and a solid one, checks that they are written as KHR_materials_sheen, KHR_materials_diffuse_transmission and, for the solid one, KHR_materials_volume, and that all three rebuild unchanged.
func TestExportGLBSheenAndSubsurfaceRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: velvet
        mesh: sphere
        material: materials/velvet.material.yaml
      - id: leaf
        mesh: sphere
        x: 2
        material: materials/leaf.material.yaml
      - id: wax
        mesh: sphere
        x: 4
        material: materials/wax.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/velvet.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Velvet\nbaseColor: '#3a1030'\nroughness: 0.8\nsheen: {color: '#ffd0e0', strength: 0.8, roughness: 0.35}\n")},
		"materials/leaf.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Leaf\nbaseColor: '#3c8a2a'\nsubsurface: {amount: 0.4, color: '#c8ff60'}\n")},
		"materials/wax.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Wax\nbaseColor: '#f0e0c0'\nsubsurface: {amount: 0.6, color: '#ff8050', radius: 0.03}\n")},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("skipped = %+v, want none", report.Skipped)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_sheen", "KHR_materials_diffuse_transmission", "KHR_materials_volume"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	byName := map[string]gltf.Material{}
	for _, m := range loaded.Materials {
		byName[m.Name] = m
	}
	if m := byName["materials/velvet.material.yaml"]; m.Sheen == nil || m.DiffuseTransmission != nil {
		t.Fatalf("velvet sheen = %+v, diffuse transmission = %+v, want only sheen", m.Sheen, m.DiffuseTransmission)
	}
	if m := byName["materials/leaf.material.yaml"]; m.DiffuseTransmission == nil || m.Sheen != nil || m.Volume != nil {
		t.Fatalf("leaf diffuse transmission = %+v, sheen = %+v, volume = %+v, want only diffuse transmission", m.DiffuseTransmission, m.Sheen, m.Volume)
	}
	if m := byName["materials/wax.material.yaml"]; m.DiffuseTransmission == nil || m.Volume == nil || m.Volume.ThicknessFactor != 0.03 || m.Volume.AttenuationDistance != 0.03 {
		t.Fatalf("wax diffuse transmission = %+v, volume = %+v, want both with thickness and attenuation distance 0.03", m.DiffuseTransmission, m.Volume)
	}

	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	src := map[string]scenemodel.Material{}
	for _, d := range built.Drawables {
		src[d.Object] = d.Parts[0].Material
	}
	got := map[string]scenemodel.Material{}
	for _, d := range rt.Drawables {
		got[d.Node.Name] = d.Parts[0].Material
	}
	near3 := func(a, b [3]float32) bool {
		for i := range a {
			if math.Abs(float64(a[i]-b[i])) > 1e-6 {
				return false
			}
		}
		return true
	}
	for _, id := range []string{"velvet", "leaf", "wax"} {
		s, g := src[id], got[id]
		if !near3(g.Sheen.Color, s.Sheen.Color) || !(math.Abs(float64(g.Sheen.Roughness-s.Sheen.Roughness)) <= 1e-6) {
			t.Fatalf("%s rebuilt sheen %+v, want %+v", id, g.Sheen, s.Sheen)
		}
		if !near3(g.Subsurface.Color, s.Subsurface.Color) || !(math.Abs(float64(g.Subsurface.Amount-s.Subsurface.Amount)) <= 1e-6) || g.Subsurface.Radius != s.Subsurface.Radius {
			t.Fatalf("%s rebuilt subsurface %+v, want %+v", id, g.Subsurface, s.Subsurface)
		}
	}
}

// TestExportGLBRejectsInvalidClearcoatAndIOR checks that ExportGLB refuses clearcoat and IOR values glTF readers would reject.
func TestExportGLBRejectsInvalidClearcoatAndIOR(t *testing.T) {
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	for _, tt := range []struct {
		mat  scenemodel.Material
		want string
	}{
		{scenemodel.Material{BaseColor: white, Clearcoat: 1.5}, "clearcoat"},
		{scenemodel.Material{BaseColor: white, Clearcoat: 1, ClearcoatRoughness: float32(math.NaN())}, "clearcoatRoughness"},
		{scenemodel.Material{BaseColor: white, Clearcoat: 1, ClearcoatNormalTexture: &scenemodel.Texture{Name: "ccn"}, ClearcoatNormalScale: float32(math.NaN())}, "clearcoatNormalScale"},
		{scenemodel.Material{BaseColor: white, UVRotation: float32(math.Inf(1))}, "UVRotation"},
		{scenemodel.Material{BaseColor: white, UVTexCoord: -1}, "UVTexCoord"},
		{scenemodel.Material{BaseColor: white, UVTexCoord: 2}, "UVTexCoord"},
		{scenemodel.Material{BaseColor: white, UVTexCoord: 1}, "TEXCOORD_1"},
		{scenemodel.Material{BaseColor: white, IOR: 0.5}, "ior"},
		{scenemodel.Material{BaseColor: white, Sheen: render3d.SheenFeature{Color: [3]float32{1.5, 1, 1}}}, "sheen color"},
		{scenemodel.Material{BaseColor: white, Sheen: render3d.SheenFeature{Color: [3]float32{1, 1, 1}, Roughness: 2}}, "sheen roughness"},
		{scenemodel.Material{BaseColor: white, Subsurface: render3d.SubsurfaceFeature{Amount: 2}}, "subsurface amount"},
		{scenemodel.Material{BaseColor: white, Subsurface: render3d.SubsurfaceFeature{Amount: 0.5, Radius: -1}}, "subsurface radius"},
	} {
		built := singleTriangleScene(t, tt.mat)
		err := scenemodel.ExportGLB(built, &strings.Builder{}, scenemodel.ExportOptions{})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("ExportGLB(%+v) error = %v, want one naming %s", tt.mat, err, tt.want)
		}
	}
}

// singleTriangleScene returns a built scene holding one triangle drawn with m.
func singleTriangleScene(t *testing.T, m scenemodel.Material) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world"}}}, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	n := scene3d.NewNode("tri")
	_ = built.Layers["world"].AddChild(n)
	built.Objects["tri"] = n
	built.Drawables = append(built.Drawables, &scenemodel.Drawable{
		Node:   n,
		Object: "tri",
		Parts: []scenemodel.Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
				UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
				Indices:   []uint32{0, 1, 2},
			},
			MeshID: 900, MaterialID: 900, Material: m,
		}},
	})
	return built
}

func solidNRGBAImage(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// TestExportGLBClearcoatMapsBasisUAndTextureTransformRoundTrip verifies that ExportGLB
// round-trips all three KHR_materials_clearcoat textures (plus ClearcoatNormalScale),
// KHR_texture_basisu KTX2 textures, texCoord and KHR_texture_transform rotation.
func TestExportGLBClearcoatMapsBasisUAndTextureTransformRoundTrip(t *testing.T) {
	ccFactorColor := color.NRGBA{R: 180, G: 20, B: 30, A: 255}
	ccRoughColor := color.NRGBA{R: 10, G: 95, B: 40, A: 255}
	ccNormalColor := color.NRGBA{R: 160, G: 110, B: 240, A: 255}
	ktxBytes := encodeTestKTX2(t, ktx2CheckerImage(4, color.NRGBA{R: 200, G: 40, B: 80, A: 255}, color.NRGBA{R: 40, G: 200, B: 120, A: 255}), ktx2.FormatUASTC, false, true, "")

	const rot = float32(math.Pi / 3)
	mat := scenemodel.Material{
		Name:                      "ClearcoatKTX",
		BaseColor:                 math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:                 0.5,
		BaseColorTexture:          &scenemodel.Texture{Name: "albedo.ktx2", KTX2: &scenemodel.KTX2Data{Bytes: ktxBytes}, Sampler: render3d.SamplerLinearRepeat()},
		Clearcoat:                 0.85,
		ClearcoatRoughness:        0.25,
		ClearcoatTexture:          &scenemodel.Texture{Name: "cc_factor", Image: solidNRGBAImage(2, 2, ccFactorColor), Sampler: render3d.SamplerLinearRepeat()},
		ClearcoatRoughnessTexture: &scenemodel.Texture{Name: "cc_rough", Image: solidNRGBAImage(2, 2, ccRoughColor), Sampler: render3d.SamplerLinearRepeat()},
		ClearcoatNormalTexture:    &scenemodel.Texture{Name: "cc_norm", Image: solidNRGBAImage(2, 2, ccNormalColor), Sampler: render3d.SamplerLinearRepeat()},
		ClearcoatNormalScale:      0.6,
		UVTransform:               render3d.UVTransform{Scale: [2]float32{2, 0.5}, Offset: [2]float32{0.25, -0.1}},
		UVRotation:                rot,
		UVTexCoord:                1,
	}
	built := singleTriangleScene(t, mat)
	built.Drawables[0].Parts[0].Mesh.UV2s = []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if len(report.Skipped) != 0 {
		t.Fatalf("report.Skipped = %+v, want none", report.Skipped)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_clearcoat", "KHR_texture_basisu", "KHR_texture_transform"} {
		if !slices.Contains(loaded.ExtensionsUsed, ext) {
			t.Fatalf("extensionsUsed = %v, want %s", loaded.ExtensionsUsed, ext)
		}
	}
	if !slices.Contains(loaded.ExtensionsRequired, "KHR_texture_basisu") {
		t.Fatalf("extensionsRequired = %v, want KHR_texture_basisu", loaded.ExtensionsRequired)
	}

	gm := loaded.Materials[0]
	if gm.BaseColorTexture == nil {
		t.Fatal("missing BaseColorTexture")
	}
	baseTex := loaded.Textures[gm.BaseColorTexture.TextureIndex]
	if baseTex.Source != -1 || baseTex.BasisSource < 0 {
		t.Fatalf("baseColor texture = %+v, want Source=-1 BasisSource>=0", baseTex)
	}
	if gotKTX, err := loaded.ImageKTX2(baseTex.BasisSource); err != nil || !bytes.Equal(gotKTX, ktxBytes) {
		t.Fatalf("ImageKTX2 err=%v len=%d, want %d bytes matching source", err, len(gotKTX), len(ktxBytes))
	}

	if gm.Clearcoat == nil {
		t.Fatal("missing KHR_materials_clearcoat")
	}
	if gm.Clearcoat.Texture == nil || gm.Clearcoat.RoughnessTexture == nil || gm.Clearcoat.NormalTexture == nil {
		t.Fatalf("clearcoat maps missing: %+v", gm.Clearcoat)
	}
	if !(math.Abs(float64(gm.Clearcoat.NormalTexture.Scale-0.6)) <= 1e-5) {
		t.Fatalf("clearcoatNormalTexture.scale = %v, want 0.6", gm.Clearcoat.NormalTexture.Scale)
	}

	checkTransform := func(label string, ref *gltf.TextureRef) {
		t.Helper()
		if ref.Transform == nil {
			t.Fatalf("%s missing KHR_texture_transform", label)
		}
		if !(math.Abs(float64(ref.Transform.Offset[0]-0.25)) <= 1e-5) || !(math.Abs(float64(ref.Transform.Offset[1]+0.1)) <= 1e-5) {
			t.Fatalf("%s offset = %v, want [0.25 -0.1]", label, ref.Transform.Offset)
		}
		if !(math.Abs(float64(ref.Transform.Scale[0]-2)) <= 1e-5) || !(math.Abs(float64(ref.Transform.Scale[1]-0.5)) <= 1e-5) {
			t.Fatalf("%s scale = %v, want [2 0.5]", label, ref.Transform.Scale)
		}
		if !(math.Abs(float64(ref.Transform.Rotation-rot)) <= 1e-5) {
			t.Fatalf("%s rotation = %v, want %v", label, ref.Transform.Rotation, rot)
		}
		if ref.TexCoord != 1 || ref.Transform.TexCoord != nil {
			t.Fatalf("%s texCoord = %d, overridden by %v, want 1 without an override", label, ref.TexCoord, ref.Transform.TexCoord)
		}
	}
	checkTransform("baseColor", gm.BaseColorTexture)
	checkTransform("clearcoat", gm.Clearcoat.Texture)
	checkTransform("clearcoatRoughness", gm.Clearcoat.RoughnessTexture)
	checkTransform("clearcoatNormal", gm.Clearcoat.NormalTexture)

	// Rebuild through scenemodel.Build and verify KTX2 and all three clearcoat maps round-trip.
	rtDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}}}}}
	rt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"m.glb": {Data: data}}))
	if err != nil {
		t.Fatalf("Build exported GLB: %v", err)
	}
	gotMat := rt.Drawables[0].Parts[0].Material
	if gotMat.BaseColorTexture == nil || gotMat.BaseColorTexture.KTX2 == nil || !bytes.Equal(gotMat.BaseColorTexture.KTX2.Bytes, ktxBytes) {
		t.Fatalf("rebuilt BaseColorTexture KTX2 mismatch")
	}
	if gotMat.ClearcoatTexture == nil || gotMat.ClearcoatRoughnessTexture == nil || gotMat.ClearcoatNormalTexture == nil {
		t.Fatalf("rebuilt clearcoat maps missing: factor=%v rough=%v norm=%v", gotMat.ClearcoatTexture, gotMat.ClearcoatRoughnessTexture, gotMat.ClearcoatNormalTexture)
	}
	if !(math.Abs(float64(gotMat.ClearcoatNormalScale-0.6)) <= 1e-5) {
		t.Fatalf("rebuilt ClearcoatNormalScale = %v, want 0.6", gotMat.ClearcoatNormalScale)
	}
	checkPixel := func(label string, tex *scenemodel.Texture, want color.NRGBA) {
		t.Helper()
		got := color.NRGBAModel.Convert(tex.Image.At(0, 0)).(color.NRGBA)
		if got != want {
			t.Fatalf("rebuilt %s pixel = %+v, want %+v", label, got, want)
		}
	}
	checkPixel("clearcoat", gotMat.ClearcoatTexture, ccFactorColor)
	checkPixel("clearcoatRoughness", gotMat.ClearcoatRoughnessTexture, ccRoughColor)
	checkPixel("clearcoatNormal", gotMat.ClearcoatNormalTexture, ccNormalColor)

	// Corrupt KTX2 bytes must fail ExportGLB cleanly.
	badBuilt := singleTriangleScene(t, scenemodel.Material{
		Name:             "BadKTX",
		BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		BaseColorTexture: &scenemodel.Texture{Name: "bad.ktx2", KTX2: &scenemodel.KTX2Data{Bytes: []byte("not-a-ktx2")}},
	})
	if err := scenemodel.ExportGLB(badBuilt, &strings.Builder{}, scenemodel.ExportOptions{}); err == nil || !strings.Contains(err.Error(), "KTX2") {
		t.Fatalf("ExportGLB with corrupt KTX2 = %v, want KTX2 error", err)
	}
}

// TestAssetsImageDecodesWebP verifies that scenemodel.Assets.Image decodes WebP textures.
func TestAssetsImageDecodesWebP(t *testing.T) {
	want := color.NRGBA{R: 77, G: 188, B: 99, A: 255}
	var bits uint64
	var nbits uint
	var stream []byte
	writeBits := func(val uint32, n uint) {
		bits |= uint64(val) << nbits
		nbits += n
		for nbits >= 8 {
			stream = append(stream, byte(bits))
			bits >>= 8
			nbits -= 8
		}
	}
	writeBits(0, 1)
	writeBits(0, 1)
	writeBits(0, 1)
	for _, sym := range []uint32{uint32(want.G), uint32(want.R), uint32(want.B), uint32(want.A), 0} {
		writeBits(1, 1)
		writeBits(0, 1)
		writeBits(1, 1)
		writeBits(sym, 8)
	}
	if nbits > 0 {
		stream = append(stream, byte(bits))
	}
	vp8l := append([]byte{0x2f}, make([]byte, 4)...)
	binary.LittleEndian.PutUint32(vp8l[1:5], uint32(1<<28))
	vp8l = append(vp8l, stream...)
	padded := len(vp8l)
	if padded%2 != 0 {
		padded++
	}
	webpBytes := make([]byte, 0, 20+padded)
	webpBytes = append(webpBytes, "RIFF"...)
	webpBytes = binary.LittleEndian.AppendUint32(webpBytes, uint32(4+8+padded))
	webpBytes = append(webpBytes, "WEBP"...)
	webpBytes = append(webpBytes, "VP8L"...)
	webpBytes = binary.LittleEndian.AppendUint32(webpBytes, uint32(len(vp8l)))
	webpBytes = append(webpBytes, vp8l...)
	if len(vp8l)%2 != 0 {
		webpBytes = append(webpBytes, 0)
	}

	assets := scenemodel.NewAssets(fstest.MapFS{"textures/leaf.webp": {Data: webpBytes}})
	img, err := assets.Image("textures/leaf.webp")
	if err != nil {
		t.Fatalf("Assets.Image(webp): %v", err)
	}
	got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
	if got != want {
		t.Fatalf("decoded webp pixel = %+v, want %+v", got, want)
	}
}

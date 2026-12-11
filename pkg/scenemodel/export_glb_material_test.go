package scenemodel_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
	if cc := coated.Clearcoat; cc == nil || cc.Factor != 1 || math.Abs(float64(cc.RoughnessFactor-0.05)) > 1e-6 {
		t.Fatalf("coated clearcoat = %+v, want factor 1 and roughness 0.05", cc)
	}
	if ior, err := coated.IOR(); err != nil || math.Abs(float64(ior-1.33)) > 1e-6 {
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
		if g.Clearcoat != s.Clearcoat || math.Abs(float64(g.ClearcoatRoughness-s.ClearcoatRoughness)) > 1e-6 || math.Abs(float64(g.EffectiveIOR()-s.EffectiveIOR())) > 1e-6 {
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
		{"anisotropy", with(func(m *scenemodel.Material) { m.Anisotropy.Strength = 0.8 }), "anisotropy"},
		{"subsurface", with(func(m *scenemodel.Material) {
			m.Subsurface = render3d.SubsurfaceFeature{Amount: 0.5, Color: [3]float32{1, 0.3, 0.2}, Radius: 0.05}
		}), "subsurface"},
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

// TestExportGLBSheenAndSubsurfaceRoundTrip exports material files with sheen, a thin subsurface and a solid one, checks that sheen and the thin subsurface are written as KHR_materials_sheen and KHR_materials_diffuse_transmission and rebuild unchanged, and that the solid subsurface is reported as a dropped material property.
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
	want := []scenemodel.ExportSkipped{{Kind: "material_property", Target: "materials/wax.material.yaml", Detail: "subsurface"}}
	if !slices.Equal(report.Skipped, want) {
		t.Fatalf("skipped = %+v, want %+v", report.Skipped, want)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	for _, ext := range []string{"KHR_materials_sheen", "KHR_materials_diffuse_transmission"} {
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
	if m := byName["materials/leaf.material.yaml"]; m.DiffuseTransmission == nil || m.Sheen != nil {
		t.Fatalf("leaf diffuse transmission = %+v, sheen = %+v, want only diffuse transmission", m.DiffuseTransmission, m.Sheen)
	}
	if m := byName["materials/wax.material.yaml"]; len(m.Extensions) != 0 {
		t.Fatalf("wax extensions = %v, want none", m.Extensions)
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
	for _, id := range []string{"velvet", "leaf"} {
		s, g := src[id], got[id]
		if !near3(g.Sheen.Color, s.Sheen.Color) || math.Abs(float64(g.Sheen.Roughness-s.Sheen.Roughness)) > 1e-6 {
			t.Fatalf("%s rebuilt sheen %+v, want %+v", id, g.Sheen, s.Sheen)
		}
		if !near3(g.Subsurface.Color, s.Subsurface.Color) || math.Abs(float64(g.Subsurface.Amount-s.Subsurface.Amount)) > 1e-6 || g.Subsurface.Radius != s.Subsurface.Radius {
			t.Fatalf("%s rebuilt subsurface %+v, want %+v", id, g.Subsurface, s.Subsurface)
		}
	}
	if got["wax"].Subsurface != (render3d.SubsurfaceFeature{}) {
		t.Fatalf("wax rebuilt subsurface %+v, want none", got["wax"].Subsurface)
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

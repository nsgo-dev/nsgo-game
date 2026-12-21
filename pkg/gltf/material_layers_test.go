package gltf_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestSpecularAnisotropyIridescenceAndDispersionParsing(t *testing.T) {
	validJSON := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_specular", "KHR_materials_anisotropy", "KHR_materials_iridescence", "KHR_materials_dispersion", "KHR_texture_transform"],
		"extensionsRequired": ["KHR_materials_specular", "KHR_materials_anisotropy", "KHR_materials_iridescence", "KHR_materials_dispersion"],
		"textures": [{}, {}, {}, {}, {}],
		"materials": [
			{
				"name": "Defaults",
				"extensions": {
					"KHR_materials_specular": {},
					"KHR_materials_anisotropy": {},
					"KHR_materials_iridescence": {},
					"KHR_materials_dispersion": {}
				}
			},
			{
				"name": "Full",
				"extensions": {
					"KHR_materials_specular": {
						"specularFactor": 0.4,
						"specularTexture": {"index": 0, "texCoord": 1},
						"specularColorFactor": [2, 0.5, 0],
						"specularColorTexture": {"index": 1, "extensions": {"KHR_texture_transform": {"offset": [0.5, 0], "scale": [2, 2]}}}
					},
					"KHR_materials_anisotropy": {
						"anisotropyStrength": 0.6,
						"anisotropyRotation": -1.5,
						"anisotropyTexture": {"index": 2}
					},
					"KHR_materials_iridescence": {
						"iridescenceFactor": 0.8,
						"iridescenceTexture": {"index": 3},
						"iridescenceIor": 1.8,
						"iridescenceThicknessMinimum": 50,
						"iridescenceThicknessMaximum": 900,
						"iridescenceThicknessTexture": {"index": 4, "texCoord": 1}
					},
					"KHR_materials_dispersion": {"dispersion": 0.15}
				}
			},
			{"name": "Plain"}
		]
	}`
	doc, err := gltf.Load([]byte(validJSON), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	def := doc.Materials[0]
	if s := def.Specular; s == nil || *s != (gltf.Specular{Factor: 1, ColorFactor: math3d.Vec3{X: 1, Y: 1, Z: 1}}) {
		t.Fatalf("Defaults.Specular = %+v, want factor 1 and white", s)
	}
	if a := def.Anisotropy; a == nil || *a != (gltf.Anisotropy{}) {
		t.Fatalf("Defaults.Anisotropy = %+v, want zero", a)
	}
	if i := def.Iridescence; i == nil || *i != (gltf.Iridescence{IOR: 1.3, ThicknessMinimum: 100, ThicknessMaximum: 400}) {
		t.Fatalf("Defaults.Iridescence = %+v, want factor 0, IOR 1.3 and 100 to 400 nm", i)
	}
	if d := def.Dispersion; d == nil || d.Dispersion != 0 {
		t.Fatalf("Defaults.Dispersion = %+v, want 0", d)
	}

	full := doc.Materials[1]
	if s := full.Specular; !math3d.ApproxEqual(s.Factor, 0.4, 1e-6) || s.ColorFactor != (math3d.Vec3{X: 2, Y: 0.5}) ||
		s.Texture == nil || s.Texture.TextureIndex != 0 || s.Texture.TexCoord != 1 ||
		s.ColorTexture == nil || s.ColorTexture.TextureIndex != 1 || s.ColorTexture.Transform == nil || s.ColorTexture.Transform.Offset != [2]float32{0.5, 0} || s.ColorTexture.Transform.Scale != [2]float32{2, 2} {
		t.Fatalf("Full.Specular = %+v", s)
	}
	if a := full.Anisotropy; !math3d.ApproxEqual(a.Strength, 0.6, 1e-6) || a.Rotation != -1.5 || a.Texture == nil || a.Texture.TextureIndex != 2 {
		t.Fatalf("Full.Anisotropy = %+v", a)
	}
	if i := full.Iridescence; !math3d.ApproxEqual(i.Factor, 0.8, 1e-6) || !math3d.ApproxEqual(i.IOR, 1.8, 1e-6) || i.ThicknessMinimum != 50 || i.ThicknessMaximum != 900 ||
		i.Texture == nil || i.Texture.TextureIndex != 3 || i.ThicknessTexture == nil || i.ThicknessTexture.TextureIndex != 4 || i.ThicknessTexture.TexCoord != 1 {
		t.Fatalf("Full.Iridescence = %+v", i)
	}
	if d := full.Dispersion; !math3d.ApproxEqual(d.Dispersion, 0.15, 1e-6) {
		t.Fatalf("Full.Dispersion = %+v", d)
	}

	if p := doc.Materials[2]; p.Specular != nil || p.Anisotropy != nil || p.Iridescence != nil || p.Dispersion != nil {
		t.Fatalf("Plain = %+v, want no specular, anisotropy, iridescence or dispersion", p)
	}

	for _, tc := range []struct{ name, ext string }{
		{"specular non-object", `"KHR_materials_specular": []`},
		{"specularFactor above 1", `"KHR_materials_specular": {"specularFactor": 1.1}`},
		{"specularColorFactor negative", `"KHR_materials_specular": {"specularColorFactor": [1, -0.1, 1]}`},
		{"specularColorFactor short", `"KHR_materials_specular": {"specularColorFactor": [1, 1]}`},
		{"specularColorFactor null", `"KHR_materials_specular": {"specularColorFactor": null}`},
		{"specularTexture bad index", `"KHR_materials_specular": {"specularTexture": {"index": 7}}`},
		{"anisotropy non-object", `"KHR_materials_anisotropy": 1`},
		{"anisotropyStrength negative", `"KHR_materials_anisotropy": {"anisotropyStrength": -0.5}`},
		{"anisotropyRotation null", `"KHR_materials_anisotropy": {"anisotropyRotation": null}`},
		{"anisotropyTexture non-object", `"KHR_materials_anisotropy": {"anisotropyTexture": 0}`},
		{"iridescence non-object", `"KHR_materials_iridescence": "film"`},
		{"iridescenceFactor above 1", `"KHR_materials_iridescence": {"iridescenceFactor": 2}`},
		{"iridescenceIor below 1", `"KHR_materials_iridescence": {"iridescenceIor": 0.9}`},
		{"iridescenceThicknessMinimum negative", `"KHR_materials_iridescence": {"iridescenceThicknessMinimum": -1}`},
		{"iridescenceThicknessMaximum string", `"KHR_materials_iridescence": {"iridescenceThicknessMaximum": "400"}`},
		{"iridescenceThicknessTexture bad index", `"KHR_materials_iridescence": {"iridescenceThicknessTexture": {"index": -1}}`},
		{"dispersion non-object", `"KHR_materials_dispersion": 0.1`},
		{"dispersion negative", `"KHR_materials_dispersion": {"dispersion": -0.1}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"asset":{"version":"2.0"},"textures":[{}],"materials":[{"extensions":{` + tc.ext + `}}]}`
			if _, err := gltf.Load([]byte(raw), nil); err == nil {
				t.Fatalf("Load accepted %s", tc.name)
			}
		})
	}
}

// TestKhronosSamplesLoadSpecularAndIridescence checks the Khronos samples in testdata that use these extensions: GlamVelvetSofa's fabrics carry KHR_materials_specular and SunglassesKhronos's lens_exterior KHR_materials_iridescence.
func TestKhronosSamplesLoadSpecularAndIridescence(t *testing.T) {
	sofa := loadKhronos(t, "GlamVelvetSofa", "glTF", nil)
	wantSpecular := map[string]math3d.Vec3{
		"GlamVelvetSofa_fabric_champagne": {},
		"GlamVelvetSofa_fabric_navy":      {X: 0.1, Y: 0.34, Z: 1},
		"GlamVelvetSofa_fabric_gray":      {},
		"GlamVelvetSofa_fabric_black":     {X: 0.12, Y: 0.12, Z: 0.13},
		"GlamVelvetSofa_fabric_palepink":  {X: 1, Y: 0.9, Z: 0.9},
	}
	for _, m := range sofa.Materials {
		want, ok := wantSpecular[m.Name]
		if !ok {
			if m.Specular != nil {
				t.Errorf("%s: Specular = %+v, want none", m.Name, m.Specular)
			}
			continue
		}
		delete(wantSpecular, m.Name)
		if s := m.Specular; s == nil || s.Factor != 1 || s.ColorFactor != want || s.Texture != nil || s.ColorTexture != nil {
			t.Errorf("%s: Specular = %+v, want factor 1 and color %v", m.Name, s, want)
		}
	}
	if len(wantSpecular) != 0 {
		t.Errorf("GlamVelvetSofa is missing materials %v", wantSpecular)
	}

	glasses := loadKhronos(t, "SunglassesKhronos", "glTF", nil)
	i := slices.IndexFunc(glasses.Materials, func(m gltf.Material) bool { return m.Name == "lens_exterior" })
	if i < 0 {
		t.Fatal("SunglassesKhronos has no lens_exterior material")
	}
	if ir := glasses.Materials[i].Iridescence; ir == nil || *ir != (gltf.Iridescence{Factor: 1, IOR: 2, ThicknessMinimum: 100, ThicknessMaximum: 300.01}) {
		t.Errorf("lens_exterior Iridescence = %+v, want factor 1, IOR 2 and 100 to 300.01 nm", ir)
	}
	for j, m := range glasses.Materials {
		if j != i && m.Iridescence != nil {
			t.Errorf("%s: Iridescence = %+v, want none", m.Name, m.Iridescence)
		}
	}
}

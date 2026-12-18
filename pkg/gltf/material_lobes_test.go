package gltf_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestSheenDiffuseTransmissionAndVolumeParsing(t *testing.T) {
	validJSON := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_sheen", "KHR_materials_diffuse_transmission", "KHR_materials_volume"],
		"extensionsRequired": ["KHR_materials_sheen", "KHR_materials_diffuse_transmission", "KHR_materials_volume"],
		"textures": [{}, {}, {}, {}, {}],
		"materials": [
			{
				"name": "Defaults",
				"extensions": {
					"KHR_materials_sheen": {},
					"KHR_materials_diffuse_transmission": {},
					"KHR_materials_volume": {}
				}
			},
			{
				"name": "Full",
				"extensions": {
					"KHR_materials_sheen": {
						"sheenColorFactor": [0.9, 0.8, 0.7],
						"sheenRoughnessFactor": 0.3,
						"sheenColorTexture": {"index": 0},
						"sheenRoughnessTexture": {"index": 1, "texCoord": 1}
					},
					"KHR_materials_diffuse_transmission": {
						"diffuseTransmissionFactor": 0.25,
						"diffuseTransmissionColorFactor": [1, 0.5, 0.4],
						"diffuseTransmissionTexture": {"index": 2},
						"diffuseTransmissionColorTexture": {"index": 3}
					},
					"KHR_materials_volume": {
						"thicknessFactor": 0.1,
						"thicknessTexture": {"index": 4},
						"attenuationDistance": 0.02,
						"attenuationColor": [0.9, 0.3, 0.2]
					}
				}
			}
		]
	}`
	doc, err := gltf.Load([]byte(validJSON), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	def := doc.Materials[0]
	if def.Sheen == nil || def.Sheen.ColorFactor != (math3d.Vec3{}) || def.Sheen.RoughnessFactor != 0 || def.Sheen.ColorTexture != nil || def.Sheen.RoughnessTexture != nil {
		t.Fatalf("Defaults.Sheen = %+v, want zero defaults", def.Sheen)
	}
	if def.DiffuseTransmission == nil || def.DiffuseTransmission.Factor != 0 || def.DiffuseTransmission.ColorFactor != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Fatalf("Defaults.DiffuseTransmission = %+v, want factor 0 and white", def.DiffuseTransmission)
	}
	if def.Volume == nil || def.Volume.ThicknessFactor != 0 || !math.IsInf(float64(def.Volume.AttenuationDistance), 1) || def.Volume.AttenuationColor != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
		t.Fatalf("Defaults.Volume = %+v, want thin, unattenuated and white", def.Volume)
	}

	full := doc.Materials[1]
	if s := full.Sheen; s.ColorFactor != (math3d.Vec3{X: 0.9, Y: 0.8, Z: 0.7}) || !math3d.ApproxEqual(s.RoughnessFactor, 0.3, 1e-6) || s.ColorTexture == nil || s.ColorTexture.TextureIndex != 0 || s.RoughnessTexture == nil || s.RoughnessTexture.TexCoord != 1 {
		t.Fatalf("Full.Sheen = %+v", s)
	}
	if d := full.DiffuseTransmission; !math3d.ApproxEqual(d.Factor, 0.25, 1e-6) || d.ColorFactor != (math3d.Vec3{X: 1, Y: 0.5, Z: 0.4}) || d.Texture == nil || d.Texture.TextureIndex != 2 || d.ColorTexture == nil || d.ColorTexture.TextureIndex != 3 {
		t.Fatalf("Full.DiffuseTransmission = %+v", d)
	}
	if v := full.Volume; !math3d.ApproxEqual(v.ThicknessFactor, 0.1, 1e-6) || !math3d.ApproxEqual(v.AttenuationDistance, 0.02, 1e-6) || v.AttenuationColor != (math3d.Vec3{X: 0.9, Y: 0.3, Z: 0.2}) || v.ThicknessTexture == nil || v.ThicknessTexture.TextureIndex != 4 {
		t.Fatalf("Full.Volume = %+v", v)
	}

	for _, tc := range []struct{ name, ext string }{
		{"sheen non-object", `"KHR_materials_sheen": 1`},
		{"sheenColorFactor short", `"KHR_materials_sheen": {"sheenColorFactor": [1, 1]}`},
		{"sheenColorFactor above 1", `"KHR_materials_sheen": {"sheenColorFactor": [1, 1.5, 1]}`},
		{"sheenColorFactor null", `"KHR_materials_sheen": {"sheenColorFactor": null}`},
		{"sheenRoughnessFactor negative", `"KHR_materials_sheen": {"sheenRoughnessFactor": -0.1}`},
		{"sheenColorTexture bad index", `"KHR_materials_sheen": {"sheenColorTexture": {"index": 7}}`},
		{"diffuse transmission non-object", `"KHR_materials_diffuse_transmission": []`},
		{"diffuseTransmissionFactor above 1", `"KHR_materials_diffuse_transmission": {"diffuseTransmissionFactor": 1.2}`},
		{"diffuseTransmissionColorFactor negative", `"KHR_materials_diffuse_transmission": {"diffuseTransmissionColorFactor": [1, -0.1, 1]}`},
		{"volume non-object", `"KHR_materials_volume": "thick"`},
		{"thicknessFactor negative", `"KHR_materials_volume": {"thicknessFactor": -1}`},
		{"attenuationDistance zero", `"KHR_materials_volume": {"attenuationDistance": 0}`},
		{"attenuationColor long", `"KHR_materials_volume": {"attenuationColor": [1, 1, 1, 1]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"asset":{"version":"2.0"},"textures":[{}],"materials":[{"extensions":{` + tc.ext + `}}]}`
			if _, err := gltf.Load([]byte(raw), nil); err == nil {
				t.Fatalf("Load accepted %s", tc.name)
			}
		})
	}
}

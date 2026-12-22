package gltf_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestMToonParsing(t *testing.T) {
	validJSON := `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_unlit", "KHR_texture_transform", "VRMC_materials_mtoon"],
		"extensionsRequired": ["KHR_materials_unlit", "VRMC_materials_mtoon"],
		"textures": [{}, {}, {}],
		"materials": [
			{
				"name": "Defaults",
				"extensions": {
					"VRMC_materials_mtoon": {
						"specVersion": "1.0"
					}
				}
			},
			{
				"name": "FullWorldAndIgnored",
				"alphaMode": "BLEND",
				"extensions": {
					"KHR_materials_unlit": {},
					"VRMC_materials_mtoon": {
						"specVersion": "1.0",
						"transparentWithZWrite": true,
						"renderQueueOffsetNumber": 3,
						"shadeColorFactor": [0.4, 0.3, 0.5],
						"shadeMultiplyTexture": {"index": 0},
						"shadingShiftFactor": 0.2,
						"shadingShiftTexture": {"index": 1, "scale": 0.5},
						"shadingToonyFactor": 0.75,
						"giEqualizationFactor": 0.8,
						"matcapFactor": [0.9, 0.9, 0.9],
						"matcapTexture": {"index": 0},
						"parametricRimColorFactor": [0.6, 0.7, 0.8],
						"parametricRimFresnelPowerFactor": 3.5,
						"parametricRimLiftFactor": 0.1,
						"rimMultiplyTexture": {"index": 1},
						"rimLightingMixFactor": 0.4,
						"outlineWidthMode": "worldCoordinates",
						"outlineWidthFactor": 0.004,
						"outlineWidthMultiplyTexture": {
							"index": 2,
							"texCoord": 1,
							"extensions": {
								"KHR_texture_transform": {"scale": [2, 2]}
							}
						},
						"outlineColorFactor": [0.1, 0.12, 0.15],
						"outlineLightingMixFactor": 0.6,
						"uvAnimationMaskTexture": {"index": 2},
						"uvAnimationScrollXSpeedFactor": 0.5,
						"uvAnimationScrollYSpeedFactor": -0.25,
						"uvAnimationRotationSpeedFactor": 1.0
					}
				}
			},
			{
				"name": "ScreenOutline",
				"extensions": {
					"VRMC_materials_mtoon": {
						"specVersion": "1.0",
						"shadingShiftFactor": -0.25,
						"shadingToonyFactor": 1.0,
						"parametricRimFresnelPowerFactor": 0.0,
						"parametricRimLiftFactor": -0.1,
						"outlineWidthMode": "screenCoordinates",
						"outlineWidthFactor": 0.0025
					}
				}
			},
			{
				"name": "PlainPBR",
				"pbrMetallicRoughness": {
					"baseColorFactor": [0.8, 0.7, 0.6, 1.0]
				}
			}
		]
	}`

	doc, err := gltf.Load([]byte(validJSON), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	def := doc.Materials[0]
	if def.MToon == nil {
		t.Fatal("Defaults.MToon is nil")
	}
	if def.MToon.SpecVersion != gltf.VRMCMaterialsMToonSpecVersion ||
		def.MToon.TransparentWithZWrite ||
		def.MToon.RenderQueueOffsetNumber != 0 ||
		def.MToon.ShadeColorFactor != (math3d.Vec3{}) ||
		def.MToon.ShadeMultiplyTexture != nil ||
		def.MToon.ShadingShiftFactor != 0 ||
		def.MToon.ShadingShiftTexture != nil ||
		!math3d.ApproxEqual(def.MToon.ShadingToonyFactor, 0.9, 1e-6) ||
		!math3d.ApproxEqual(def.MToon.GIEqualizationFactor, 0.9, 1e-6) ||
		def.MToon.MatcapFactor != [3]float32{1, 1, 1} ||
		def.MToon.MatcapTexture != nil ||
		def.MToon.ParametricRimColorFactor != (math3d.Vec3{}) ||
		!math3d.ApproxEqual(def.MToon.ParametricRimFresnelPowerFactor, 5.0, 1e-6) ||
		def.MToon.ParametricRimLiftFactor != 0 ||
		def.MToon.RimMultiplyTexture != nil ||
		!math3d.ApproxEqual(def.MToon.RimLightingMixFactor, 1.0, 1e-6) ||
		def.MToon.OutlineWidthMode != gltf.MToonOutlineNone ||
		def.MToon.OutlineWidthFactor != 0 ||
		def.MToon.OutlineWidthMultiplyTexture != nil ||
		def.MToon.OutlineColorFactor != (math3d.Vec3{}) ||
		!math3d.ApproxEqual(def.MToon.OutlineLightingMixFactor, 1.0, 1e-6) ||
		def.MToon.UVAnimationMaskTexture != nil ||
		def.MToon.UVAnimationScrollXSpeedFactor != 0 ||
		def.MToon.UVAnimationScrollYSpeedFactor != 0 ||
		def.MToon.UVAnimationRotationSpeedFactor != 0 {
		t.Fatalf("Defaults.MToon = %+v", def.MToon)
	}

	full := doc.Materials[1]
	if !full.Unlit {
		t.Error("FullWorldAndIgnored.Unlit = false, want true when KHR_materials_unlit is present")
	}
	mt := full.MToon
	if mt == nil {
		t.Fatal("FullWorldAndIgnored.MToon is nil")
	}
	if !mt.TransparentWithZWrite ||
		mt.RenderQueueOffsetNumber != 3 ||
		mt.ShadeColorFactor != (math3d.Vec3{X: 0.4, Y: 0.3, Z: 0.5}) ||
		mt.ShadeMultiplyTexture == nil || mt.ShadeMultiplyTexture.TextureIndex != 0 ||
		!math3d.ApproxEqual(mt.ShadingShiftFactor, 0.2, 1e-6) ||
		mt.ShadingShiftTexture == nil || mt.ShadingShiftTexture.TextureIndex != 1 || !math3d.ApproxEqual(mt.ShadingShiftTexture.Scale, 0.5, 1e-6) ||
		!math3d.ApproxEqual(mt.ShadingToonyFactor, 0.75, 1e-6) ||
		!math3d.ApproxEqual(mt.GIEqualizationFactor, 0.8, 1e-6) ||
		mt.MatcapFactor != [3]float32{0.9, 0.9, 0.9} ||
		mt.MatcapTexture == nil || mt.MatcapTexture.TextureIndex != 0 ||
		mt.ParametricRimColorFactor != (math3d.Vec3{X: 0.6, Y: 0.7, Z: 0.8}) ||
		!math3d.ApproxEqual(mt.ParametricRimFresnelPowerFactor, 3.5, 1e-6) ||
		!math3d.ApproxEqual(mt.ParametricRimLiftFactor, 0.1, 1e-6) ||
		mt.RimMultiplyTexture == nil || mt.RimMultiplyTexture.TextureIndex != 1 ||
		!math3d.ApproxEqual(mt.RimLightingMixFactor, 0.4, 1e-6) ||
		mt.OutlineWidthMode != gltf.MToonOutlineWorldCoordinates ||
		!math3d.ApproxEqual(mt.OutlineWidthFactor, 0.004, 1e-6) ||
		mt.OutlineColorFactor != (math3d.Vec3{X: 0.1, Y: 0.12, Z: 0.15}) ||
		!math3d.ApproxEqual(mt.OutlineLightingMixFactor, 0.6, 1e-6) ||
		mt.UVAnimationMaskTexture == nil || mt.UVAnimationMaskTexture.TextureIndex != 2 ||
		!math3d.ApproxEqual(mt.UVAnimationScrollXSpeedFactor, 0.5, 1e-6) ||
		!math3d.ApproxEqual(mt.UVAnimationScrollYSpeedFactor, -0.25, 1e-6) ||
		!math3d.ApproxEqual(mt.UVAnimationRotationSpeedFactor, 1.0, 1e-6) {
		t.Fatalf("FullWorldAndIgnored.MToon = %+v", mt)
	}
	if mt.OutlineWidthMultiplyTexture == nil ||
		mt.OutlineWidthMultiplyTexture.TextureIndex != 2 ||
		mt.OutlineWidthMultiplyTexture.TexCoord != 1 ||
		mt.OutlineWidthMultiplyTexture.Transform == nil ||
		mt.OutlineWidthMultiplyTexture.Transform.Scale != [2]float32{2, 2} {
		t.Fatalf("FullWorldAndIgnored.MToon.OutlineWidthMultiplyTexture = %+v", mt.OutlineWidthMultiplyTexture)
	}

	scr := doc.Materials[2].MToon
	if scr == nil ||
		!math3d.ApproxEqual(scr.ShadingShiftFactor, -0.25, 1e-6) ||
		!math3d.ApproxEqual(scr.ShadingToonyFactor, 1.0, 1e-6) ||
		scr.ParametricRimFresnelPowerFactor != 0 ||
		!math3d.ApproxEqual(scr.ParametricRimLiftFactor, -0.1, 1e-6) ||
		scr.OutlineWidthMode != gltf.MToonOutlineScreenCoordinates ||
		!math3d.ApproxEqual(scr.OutlineWidthFactor, 0.0025, 1e-6) {
		t.Fatalf("ScreenOutline.MToon = %+v", scr)
	}

	if doc.Materials[3].MToon != nil {
		t.Fatalf("PlainPBR.MToon = %+v, want nil", doc.Materials[3].MToon)
	}
}

func TestMToonValidationErrors(t *testing.T) {
	for _, tc := range []struct{ name, ext string }{
		{"non-object int", `"VRMC_materials_mtoon": 1`},
		{"non-object array", `"VRMC_materials_mtoon": []`},
		{"non-object null", `"VRMC_materials_mtoon": null`},
		{"missing specVersion", `"VRMC_materials_mtoon": {}`},
		{"null specVersion", `"VRMC_materials_mtoon": {"specVersion": null}`},
		{"empty specVersion", `"VRMC_materials_mtoon": {"specVersion": ""}`},
		{"non-string specVersion", `"VRMC_materials_mtoon": {"specVersion": 1}`},
		{"unsupported specVersion", `"VRMC_materials_mtoon": {"specVersion": "2.0"}`},
		{"transparentWithZWrite null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "transparentWithZWrite": null}`},
		{"transparentWithZWrite string", `"VRMC_materials_mtoon": {"specVersion": "1.0", "transparentWithZWrite": "true"}`},
		{"shadeColorFactor short", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadeColorFactor": [0.5, 0.5]}`},
		{"shadeColorFactor above 1", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadeColorFactor": [1.2, 0, 0]}`},
		{"shadeColorFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadeColorFactor": [0, -0.1, 0]}`},
		{"shadeColorFactor null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadeColorFactor": null}`},
		{"shadingShiftFactor null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadingShiftFactor": null}`},
		{"shadingShiftFactor string", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadingShiftFactor": "0"}`},
		{"shadingToonyFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadingToonyFactor": -0.1}`},
		{"shadingToonyFactor above 1", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadingToonyFactor": 1.1}`},
		{"parametricRimColorFactor long", `"VRMC_materials_mtoon": {"specVersion": "1.0", "parametricRimColorFactor": [1, 1, 1, 1]}`},
		{"parametricRimColorFactor above 1", `"VRMC_materials_mtoon": {"specVersion": "1.0", "parametricRimColorFactor": [0, 1.5, 0]}`},
		{"parametricRimFresnelPowerFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "parametricRimFresnelPowerFactor": -1}`},
		{"parametricRimFresnelPowerFactor null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "parametricRimFresnelPowerFactor": null}`},
		{"parametricRimLiftFactor null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "parametricRimLiftFactor": null}`},
		{"outlineWidthMode unknown", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineWidthMode": "pixels"}`},
		{"outlineWidthMode null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineWidthMode": null}`},
		{"outlineWidthMode number", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineWidthMode": 1}`},
		{"outlineWidthFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineWidthFactor": -0.01}`},
		{"outlineWidthMultiplyTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineWidthMultiplyTexture": {"index": 9}}`},
		{"outlineColorFactor short", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineColorFactor": [0, 0]}`},
		{"outlineColorFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "outlineColorFactor": [0, 0, -0.5]}`},
		{"renderQueueOffsetNumber out of range high", `"VRMC_materials_mtoon": {"specVersion": "1.0", "renderQueueOffsetNumber": 10}`},
		{"renderQueueOffsetNumber out of range low", `"VRMC_materials_mtoon": {"specVersion": "1.0", "renderQueueOffsetNumber": -10}`},
		{"renderQueueOffsetNumber float", `"VRMC_materials_mtoon": {"specVersion": "1.0", "renderQueueOffsetNumber": 1.5}`},
		{"shadeMultiplyTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadeMultiplyTexture": {"index": 9}}`},
		{"shadingShiftTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "shadingShiftTexture": {"index": 9}}`},
		{"giEqualizationFactor above 1", `"VRMC_materials_mtoon": {"specVersion": "1.0", "giEqualizationFactor": 1.2}`},
		{"matcapFactor negative", `"VRMC_materials_mtoon": {"specVersion": "1.0", "matcapFactor": [-0.1, 0, 0]}`},
		{"matcapTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "matcapTexture": {"index": 9}}`},
		{"rimMultiplyTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "rimMultiplyTexture": {"index": 9}}`},
		{"uvAnimationMaskTexture bad index", `"VRMC_materials_mtoon": {"specVersion": "1.0", "uvAnimationMaskTexture": {"index": 9}}`},
		{"uvAnimationScrollXSpeedFactor null", `"VRMC_materials_mtoon": {"specVersion": "1.0", "uvAnimationScrollXSpeedFactor": null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"asset":{"version":"2.0"},"textures":[{}],"materials":[{"extensions":{` + tc.ext + `}}]}`
			if _, err := gltf.Load([]byte(raw), nil); err == nil {
				t.Fatalf("Load accepted %s", tc.name)
			}
		})
	}
}

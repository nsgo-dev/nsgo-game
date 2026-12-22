package gltf_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func wrapGLB(t *testing.T, jsonChunk []byte, binChunk []byte) []byte {
	t.Helper()
	pad4 := func(b []byte, fill byte) []byte {
		for len(b)%4 != 0 {
			b = append(b, fill)
		}
		return b
	}
	jp := pad4(append([]byte(nil), jsonChunk...), ' ')
	var bp []byte
	if len(binChunk) > 0 {
		bp = pad4(append([]byte(nil), binChunk...), 0)
	}
	totalLen := 12 + 8 + len(jp)
	if len(bp) > 0 {
		totalLen += 8 + len(bp)
	}
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x46546C67)) // "glTF"
	_ = binary.Write(&out, binary.LittleEndian, uint32(2))
	_ = binary.Write(&out, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(jp)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x4E4F534A)) // "JSON"
	out.Write(jp)
	if len(bp) > 0 {
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(bp)))
		_ = binary.Write(&out, binary.LittleEndian, uint32(0x004E4942)) // "BIN\0"
		out.Write(bp)
	}
	return out.Bytes()
}

func makeFullVRMFixture(t *testing.T, lookAtType string) []byte {
	t.Helper()
	var buf bytes.Buffer
	// 3 vertices: positions (36 B), morph delta 0 (36 B), morph delta 1 (36 B) = 108 B.
	pos := [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}
	d0 := [][3]float32{{0, 0.1, 0}, {0, 0.1, 0}, {0, 0.1, 0}}
	d1 := [][3]float32{{0, -0.1, 0}, {0, -0.1, 0}, {0, -0.1, 0}}
	for _, arr := range [][][3]float32{pos, d0, d1} {
		for _, v := range arr {
			_ = binary.Write(&buf, binary.LittleEndian, v)
		}
	}
	bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	imgURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())

	doc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{gltf.ExtVRMCVRM, gltf.ExtVRMCMaterialsMToon},
		"extensionsRequired": []string{gltf.ExtVRMCVRM, gltf.ExtVRMCMaterialsMToon},
		"buffers":            []map[string]any{{"uri": bufURI, "byteLength": buf.Len()}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			{"buffer": 0, "byteOffset": 36, "byteLength": 36},
			{"buffer": 0, "byteOffset": 72, "byteLength": 36},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0.1, 0}, "max": []float32{0, 0.1, 0}},
			{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, -0.1, 0}, "max": []float32{0, -0.1, 0}},
		},
		"images":   []map[string]any{{"name": "thumb", "uri": imgURI}},
		"textures": []map[string]any{{"source": 0}},
		"materials": []map[string]any{
			{
				"name": "FaceMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1, 0.9, 0.85, 1},
				},
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                    "1.0",
						"renderQueueOffsetNumber":        2,
						"shadeColorFactor":               []float32{0.6, 0.5, 0.5},
						"shadeMultiplyTexture":           map[string]any{"index": 0},
						"shadingShiftFactor":             0.1,
						"shadingShiftTexture":            map[string]any{"index": 0, "scale": 0.4},
						"shadingToonyFactor":             0.8,
						"giEqualizationFactor":           0.75,
						"matcapFactor":                   []float32{0.5, 0.6, 0.7},
						"matcapTexture":                  map[string]any{"index": 0},
						"parametricRimColorFactor":       []float32{0.2, 0.4, 0.8},
						"rimMultiplyTexture":             map[string]any{"index": 0},
						"uvAnimationMaskTexture":         map[string]any{"index": 0},
						"uvAnimationScrollXSpeedFactor":  0.25,
						"uvAnimationScrollYSpeedFactor":  -0.5,
						"uvAnimationRotationSpeedFactor": 1.5,
					},
				},
			},
		},
		"meshes": []map[string]any{
			{
				"name":    "FaceMesh",
				"weights": []float32{0, 0},
				"primitives": []map[string]any{
					{
						"attributes": map[string]any{"POSITION": 0},
						"targets": []map[string]any{
							{"POSITION": 1},
							{"POSITION": 2},
						},
						"material": 0,
					},
				},
			},
			{
				"name": "BodyMesh",
				"primitives": []map[string]any{
					{
						"attributes": map[string]any{"POSITION": 0},
						"material":   0,
					},
				},
			},
		},
		"nodes": []map[string]any{
			{"name": "Hips", "children": []int{1}},
			{"name": "Spine", "children": []int{2}},
			{"name": "Head", "children": []int{3, 4, 5}},
			{"name": "LeftEye"},
			{"name": "RightEye"},
			{"name": "FaceNode", "mesh": 0},
			{"name": "BodyNode", "mesh": 1},
			{"name": "HandsFP", "mesh": 1},
		},
		"scenes": []map[string]any{{"nodes": []int{0, 6, 7}}},
		"scene":  0,
		"extensions": map[string]any{
			gltf.ExtVRMCVRM: map[string]any{
				"specVersion": "1.0",
				"meta": map[string]any{
					"name":                           "TestAvatar",
					"version":                        "1.2.0",
					"authors":                        []string{"Alice", "Bob"},
					"copyrightInformation":           "Copyright 2026",
					"contactInformation":             "contact@example.com",
					"references":                     []string{"https://example.com/ref"},
					"thirdPartyLicenses":             "MIT",
					"thumbnailImage":                 0,
					"licenseUrl":                     "https://vrm.dev/licenses/1.0/",
					"avatarPermission":               "everyone",
					"allowExcessivelyViolentUsage":   false,
					"allowExcessivelySexualUsage":    false,
					"commercialUsage":                "personalNonProfit",
					"allowPoliticalOrReligiousUsage": true,
					"allowAntisocialOrHateUsage":     false,
					"creditNotation":                 "unnecessary",
					"allowRedistribution":            true,
					"modification":                   "allowModification",
					"otherLicenseUrl":                "https://example.com/other",
				},
				"humanoid": map[string]any{
					"humanBones": map[string]any{
						"hips":     map[string]any{"node": 0},
						"spine":    map[string]any{"node": 1},
						"head":     map[string]any{"node": 2},
						"leftEye":  map[string]any{"node": 3},
						"rightEye": map[string]any{"node": 4},
					},
				},
				"expressions": map[string]any{
					"preset": map[string]any{
						"happy": map[string]any{
							"isBinary":       false,
							"overrideBlink":  "block",
							"overrideLookAt": "blend",
							"overrideMouth":  "none",
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 0, "weight": 0.8},
							},
							"materialColorBinds": []map[string]any{
								{"material": 0, "type": "color", "targetValue": []float32{1, 0.5, 0.5, 1}},
								{"material": 0, "type": "shadeColor", "targetValue": []float32{0.3, 0.2, 0.2, 1}},
							},
							"textureTransformBinds": []map[string]any{
								{"material": 0, "scale": []float32{0.5, 0.5}, "offset": []float32{0.25, 0.1}},
							},
						},
						"blink": map[string]any{
							"isBinary": true,
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 1, "weight": 1.0},
							},
						},
						"aa": map[string]any{
							"morphTargetBinds": []map[string]any{
								{"node": 5, "index": 0, "weight": 0.5},
							},
						},
					},
					"custom": map[string]any{
						"blush": map[string]any{
							"materialColorBinds": []map[string]any{
								{"material": 0, "type": "rimColor", "targetValue": []float32{1, 0.2, 0.4, 1}},
							},
						},
					},
				},
				"lookAt": map[string]any{
					"offsetFromHeadBone":      []float32{0, 0.06, 0.02},
					"type":                    lookAtType,
					"rangeMapHorizontalInner": map[string]any{"inputMaxValue": 90, "outputScale": 8},
					"rangeMapHorizontalOuter": map[string]any{"inputMaxValue": 90, "outputScale": 12},
					"rangeMapVerticalDown":    map[string]any{"inputMaxValue": 90, "outputScale": 10},
					"rangeMapVerticalUp":      map[string]any{"inputMaxValue": 90, "outputScale": 14},
				},
				"firstPerson": map[string]any{
					"meshAnnotations": []map[string]any{
						{"node": 5, "type": "thirdPersonOnly"},
						{"node": 6, "type": "both"},
						{"node": 7, "type": "firstPersonOnly"},
					},
				},
			},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}

func TestVRM1FullParseAndLoadModelFS(t *testing.T) {
	rawJSON := makeFullVRMFixture(t, "bone")
	glb := wrapGLB(t, rawJSON, nil)

	fsys := fstest.MapFS{
		"avatars/hero.vrm":  &fstest.MapFile{Data: glb},
		"avatars/UPPER.VRM": &fstest.MapFile{Data: glb},
	}
	doc, err := gltf.LoadModelFS(fsys, "avatars/hero.vrm")
	if err != nil {
		t.Fatalf("LoadModelFS(.vrm): %v", err)
	}
	docUpper, err := gltf.LoadModelFS(fsys, "avatars/UPPER.VRM")
	if err != nil {
		t.Fatalf("LoadModelFS(.VRM): %v", err)
	}
	if docUpper.VRM == nil || docUpper.VRM.Meta.Name != "TestAvatar" {
		t.Fatalf("LoadModelFS(.VRM) VRM = %+v, want TestAvatar", docUpper.VRM)
	}
	if doc.VRM == nil {
		t.Fatal("doc.VRM is nil")
	}
	v := doc.VRM
	if v.SpecVersion != gltf.VRMCVRMSpecVersion {
		t.Errorf("SpecVersion = %q, want %q", v.SpecVersion, gltf.VRMCVRMSpecVersion)
	}

	// Verify Meta
	if v.Meta.Name != "TestAvatar" || v.Meta.Version != "1.2.0" ||
		len(v.Meta.Authors) != 2 || v.Meta.Authors[0] != "Alice" ||
		v.Meta.CopyrightInformation != "Copyright 2026" ||
		v.Meta.ContactInformation != "contact@example.com" ||
		len(v.Meta.References) != 1 || v.Meta.References[0] != "https://example.com/ref" ||
		v.Meta.ThirdPartyLicenses != "MIT" ||
		v.Meta.ThumbnailImage == nil || *v.Meta.ThumbnailImage != 0 ||
		v.Meta.LicenseURL != "https://vrm.dev/licenses/1.0/" ||
		v.Meta.AvatarPermission != "everyone" ||
		v.Meta.CommercialUsage != "personalNonProfit" ||
		!v.Meta.AllowPoliticalOrReligiousUsage ||
		v.Meta.CreditNotation != "unnecessary" ||
		!v.Meta.AllowRedistribution ||
		v.Meta.Modification != "allowModification" ||
		v.Meta.OtherLicenseURL != "https://example.com/other" {
		t.Fatalf("unexpected Meta: %+v", v.Meta)
	}

	// Verify Humanoid
	if len(v.Humanoid.HumanBones) != 5 ||
		v.Humanoid.HumanBones["hips"].Node != 0 ||
		v.Humanoid.HumanBones["head"].Node != 2 ||
		v.Humanoid.HumanBones["leftEye"].Node != 3 ||
		v.Humanoid.HumanBones["rightEye"].Node != 4 {
		t.Fatalf("unexpected Humanoid: %+v", v.Humanoid.HumanBones)
	}

	// Verify Expressions
	happy := v.Expressions.Preset["happy"]
	if happy == nil {
		t.Fatal("missing preset happy")
	}
	if happy.IsBinary || happy.OverrideBlink != gltf.VRMExpressionOverrideBlock ||
		happy.OverrideLookAt != gltf.VRMExpressionOverrideBlend ||
		happy.OverrideMouth != gltf.VRMExpressionOverrideNone {
		t.Errorf("unexpected happy overrides: %+v", happy)
	}
	if len(happy.MorphTargetBinds) != 1 || happy.MorphTargetBinds[0] != (gltf.VRMMorphTargetBind{Node: 5, Index: 0, Weight: 0.8}) {
		t.Errorf("unexpected happy morphTargetBinds: %+v", happy.MorphTargetBinds)
	}
	if len(happy.MaterialColorBinds) != 2 ||
		happy.MaterialColorBinds[0].Type != gltf.VRMMaterialColorBase ||
		happy.MaterialColorBinds[1].Type != gltf.VRMMaterialColorShade {
		t.Errorf("unexpected happy materialColorBinds: %+v", happy.MaterialColorBinds)
	}
	if len(happy.TextureTransformBinds) != 1 ||
		happy.TextureTransformBinds[0].Scale != [2]float32{0.5, 0.5} ||
		happy.TextureTransformBinds[0].Offset != [2]float32{0.25, 0.1} {
		t.Errorf("unexpected happy textureTransformBinds: %+v", happy.TextureTransformBinds)
	}
	if blink := v.Expressions.Preset["blink"]; blink == nil || !blink.IsBinary {
		t.Errorf("unexpected blink expression: %+v", blink)
	}
	if blush := v.Expressions.Custom["blush"]; blush == nil || len(blush.MaterialColorBinds) != 1 || blush.MaterialColorBinds[0].Type != gltf.VRMMaterialColorRim {
		t.Errorf("unexpected custom blush expression: %+v", blush)
	}

	// Verify LookAt
	if v.LookAt == nil || v.LookAt.Type != gltf.VRMLookAtBone ||
		v.LookAt.OffsetFromHeadBone != [3]float32{0, 0.06, 0.02} ||
		v.LookAt.RangeMapHorizontalInner.OutputScale != 8 ||
		v.LookAt.RangeMapHorizontalOuter.OutputScale != 12 ||
		v.LookAt.RangeMapVerticalDown.OutputScale != 10 ||
		v.LookAt.RangeMapVerticalUp.OutputScale != 14 {
		t.Fatalf("unexpected LookAt: %+v", v.LookAt)
	}

	// Verify FirstPerson
	if v.FirstPerson == nil || len(v.FirstPerson.MeshAnnotations) != 3 ||
		v.FirstPerson.MeshAnnotations[0] != (gltf.VRMMeshAnnotation{Node: 5, Type: gltf.VRMFirstPersonThirdPersonOnly}) ||
		v.FirstPerson.MeshAnnotations[1] != (gltf.VRMMeshAnnotation{Node: 6, Type: gltf.VRMFirstPersonBoth}) ||
		v.FirstPerson.MeshAnnotations[2] != (gltf.VRMMeshAnnotation{Node: 7, Type: gltf.VRMFirstPersonFirstPersonOnly}) {
		t.Fatalf("unexpected FirstPerson: %+v", v.FirstPerson)
	}

	// Verify extended MToon properties on FaceMat
	mt := doc.Materials[0].MToon
	if mt == nil {
		t.Fatal("FaceMat.MToon is nil")
	}
	if mt.RenderQueueOffsetNumber != 2 ||
		mt.ShadeMultiplyTexture == nil || mt.ShadeMultiplyTexture.TextureIndex != 0 ||
		mt.ShadingShiftTexture == nil || mt.ShadingShiftTexture.TextureIndex != 0 || !math3d.ApproxEqual(mt.ShadingShiftTexture.Scale, 0.4, 1e-6) ||
		!math3d.ApproxEqual(mt.GIEqualizationFactor, 0.75, 1e-6) ||
		mt.MatcapFactor != [3]float32{0.5, 0.6, 0.7} ||
		mt.MatcapTexture == nil || mt.MatcapTexture.TextureIndex != 0 ||
		mt.RimMultiplyTexture == nil || mt.RimMultiplyTexture.TextureIndex != 0 ||
		mt.UVAnimationMaskTexture == nil || mt.UVAnimationMaskTexture.TextureIndex != 0 ||
		!math3d.ApproxEqual(mt.UVAnimationScrollXSpeedFactor, 0.25, 1e-6) ||
		!math3d.ApproxEqual(mt.UVAnimationScrollYSpeedFactor, -0.5, 1e-6) ||
		!math3d.ApproxEqual(mt.UVAnimationRotationSpeedFactor, 1.5, 1e-6) {
		t.Fatalf("unexpected MToon extended properties: %+v", mt)
	}
}

func TestVRM1ExpressionLookAtDefaults(t *testing.T) {
	raw := `{
		"asset": {"version": "2.0"},
		"nodes": [{"name": "Hips"}, {"name": "Head"}],
		"extensions": {
			"VRMC_vrm": {
				"specVersion": "1.0",
				"meta": {"name": "MinAvatar", "authors": ["Test"], "licenseUrl": "https://vrm.dev/licenses/1.0/"},
				"humanoid": {"humanBones": {"hips": {"node": 0}, "head": {"node": 1}}},
				"lookAt": {"type": "expression"}
			}
		}
	}`
	doc, err := gltf.Load([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	la := doc.VRM.LookAt
	if la == nil || la.Type != gltf.VRMLookAtExpression ||
		la.RangeMapHorizontalOuter.InputMaxValue != 90 ||
		la.RangeMapHorizontalOuter.OutputScale != 1 {
		t.Fatalf("expression lookAt defaults = %+v, want inputMaxValue 90 and outputScale 1", la)
	}
}

func TestVRM1ValidationErrors(t *testing.T) {
	baseNodes := `"images":[{}],"materials":[{}],"meshes":[{"weights":[0],"primitives":[{"attributes":{}}]}],"nodes":[{"name":"Hips"},{"name":"Head","mesh":0}]`
	validMeta := `"meta":{"name":"A","authors":["A"],"licenseUrl":"https://vrm.dev/licenses/1.0/"}`
	for _, tc := range []struct{ name, extra string }{
		{
			"non-object VRMC_vrm",
			`"extensions":{"VRMC_vrm": 123}`,
		},
		{
			"missing specVersion",
			`"extensions":{"VRMC_vrm":{` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"unsupported specVersion 0.0",
			`"extensions":{"VRMC_vrm":{"specVersion":"0.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"required extension missing payload",
			`"extensionsRequired":["VRMC_vrm"]`,
		},
		{
			"missing meta name",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"authors":["A"],"licenseUrl":"https://vrm.dev/licenses/1.0/"},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"missing meta authors",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"A","licenseUrl":"https://vrm.dev/licenses/1.0/"},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"empty meta authors",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"A","authors":[],"licenseUrl":"https://vrm.dev/licenses/1.0/"},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"missing meta licenseUrl",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"A","authors":["A"]},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"thumbnailImage OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"A","authors":["A"],"licenseUrl":"https://vrm.dev/licenses/1.0/","thumbnailImage":5},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"invalid avatarPermission",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"A","authors":["A"],"licenseUrl":"https://vrm.dev/licenses/1.0/","avatarPermission":"nobody"},"humanoid":{"humanBones":{"hips":{"node":0}}}}}`,
		},
		{
			"empty humanBones",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{}}}}`,
		},
		{
			"unknown humanoid bone",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"tailBone":{"node":0}}}}}`,
		},
		{
			"humanoid node OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":9}}}}}`,
		},
		{
			"humanoid negative node",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":-1}}}}}`,
		},
		{
			"humanoid duplicate node",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0},"spine":{"node":0}}}}}`,
		},
		{
			"unknown preset expression",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"wink":{}}}}}`,
		},
		{
			"custom expression collides with preset",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"custom":{"happy":{}}}}}`,
		},
		{
			"invalid overrideBlink",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"overrideBlink":"always"}}}}}`,
		},
		{
			"morphTargetBind node without mesh",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"morphTargetBinds":[{"node":0,"index":0,"weight":1}]}}}}}`,
		},
		{
			"morphTargetBind morph index OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"morphTargetBinds":[{"node":1,"index":3,"weight":1}]}}}}}`,
		},
		{
			"materialColorBind material OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"materialColorBinds":[{"material":4,"type":"color","targetValue":[1,1,1,1]}]}}}}}`,
		},
		{
			"materialColorBind unknown type",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"materialColorBinds":[{"material":0,"type":"specular","targetValue":[1,1,1,1]}]}}}}}`,
		},
		{
			"textureTransformBind material OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"expressions":{"preset":{"happy":{"textureTransformBinds":[{"material":2,"scale":[1,1]}]}}}}}`,
		},
		{
			"lookAt unknown type",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"lookAt":{"type":"shader"}}}`,
		},
		{
			"lookAt negative inputMaxValue",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"lookAt":{"rangeMapHorizontalOuter":{"inputMaxValue":-5}}}}`,
		},
		{
			"firstPerson node OOB",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"firstPerson":{"meshAnnotations":[{"node":7,"type":"both"}]}}}`,
		},
		{
			"firstPerson unknown type",
			`"extensions":{"VRMC_vrm":{"specVersion":"1.0",` + validMeta + `,"humanoid":{"humanBones":{"hips":{"node":0}}},"firstPerson":{"meshAnnotations":[{"node":1,"type":"hidden"}]}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"asset":{"version":"2.0"},` + baseNodes + `,` + tc.extra + `}`
			if _, err := gltf.Load([]byte(raw), nil); err == nil {
				t.Fatalf("Load accepted invalid VRMC_vrm case %s", tc.name)
			}
		})
	}
}

func TestLoadModelFSRejectsNonGLBVRM(t *testing.T) {
	fsys := fstest.MapFS{
		"bad.vrm": &fstest.MapFile{Data: []byte(`{"asset":{"version":"2.0"}}`)},
	}
	if _, err := gltf.LoadModelFS(fsys, "bad.vrm"); err == nil {
		t.Fatal("LoadModelFS accepted plain JSON as .vrm (expected GLB check error)")
	}
}

func FuzzLoadVRM(f *testing.F) {
	f.Add([]byte(`{"asset":{"version":"2.0"},"nodes":[{"name":"Hips"}],"extensions":{"VRMC_vrm":{"specVersion":"1.0","meta":{"name":"Fuzz"},"humanoid":{"humanBones":{"hips":{"node":0}}}}}}`))
	f.Add([]byte(`{"asset":{"version":"2.0"},"extensions":{"VRMC_vrm":null}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = gltf.Load(data, nil)
	})
}

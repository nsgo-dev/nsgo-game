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
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// mtoonTestGLTF builds an embedded glTF JSON with one triangle primitive per material entry and an optional 1x1 linear PNG texture at index 0.
func mtoonTestGLTF(t *testing.T, materials []map[string]any, withTexture bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	// 3 vertices: positions (36 B) + normals (36 B) + UVs (24 B) = 96 B.
	pos := [][3]float32{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}}
	norm := [][3]float32{{0, 0, 1}, {0, 0, 1}, {0, 0, 1}}
	uv := [][2]float32{{0, 0}, {1, 0}, {0, 1}}
	for _, p := range pos {
		_ = binary.Write(&buf, binary.LittleEndian, p)
	}
	for _, n := range norm {
		_ = binary.Write(&buf, binary.LittleEndian, n)
	}
	for _, u := range uv {
		_ = binary.Write(&buf, binary.LittleEndian, u)
	}
	bufURI := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	prims := make([]map[string]any, len(materials))
	for i := range materials {
		prims[i] = map[string]any{
			"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
			"material":   i,
		}
	}

	doc := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_materials_unlit", gltf.ExtVRMCMaterialsMToon},
		"buffers":        []map[string]any{{"uri": bufURI, "byteLength": buf.Len()}},
		"bufferViews": []map[string]any{
			{"buffer": 0, "byteOffset": 0, "byteLength": 36},
			{"buffer": 0, "byteOffset": 36, "byteLength": 36},
			{"buffer": 0, "byteOffset": 72, "byteLength": 24},
		},
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": []float32{0, 0, 0}, "max": []float32{1, 1, 0}},
			{"bufferView": 1, "componentType": 5126, "count": 3, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": 3, "type": "VEC2"},
		},
		"materials": materials,
		"meshes":    []map[string]any{{"name": "Character", "primitives": prims}},
		"nodes":     []map[string]any{{"name": "Character", "mesh": 0}},
		"scenes":    []map[string]any{{"nodes": []int{0}}},
		"scene":     0,
	}

	if withTexture {
		img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
		img.SetNRGBA(0, 0, color.NRGBA{R: 255, G: 128, B: 255, A: 255})
		var pngBuf bytes.Buffer
		if err := png.Encode(&pngBuf, img); err != nil {
			t.Fatalf("png.Encode: %v", err)
		}
		imgURI := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())
		doc["images"] = []map[string]any{{"name": "mask", "uri": imgURI}}
		doc["textures"] = []map[string]any{{"source": 0}}
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return raw
}

func buildMToonScene(t *testing.T, modelBytes []byte, extraFiles map[string]string, objExtra string) *scenemodel.Built {
	t.Helper()
	files := fstest.MapFS{
		"models/avatar.gltf": {Data: modelBytes},
	}
	for k, v := range extraFiles {
		files[k] = &fstest.MapFile{Data: []byte(v)}
	}
	sceneYAML := `version: 4
name: MToon
layers:
  - name: main
    objects:
      - id: avatar
        model: models/avatar.gltf
` + objExtra
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func TestGLTFMToonPerMaterialAndPlainPBR(t *testing.T) {
	model := mtoonTestGLTF(t, []map[string]any{
		{
			"name": "SkinMToon",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{1, 0.8, 0.7, 1},
			},
			"extensions": map[string]any{
				// VRM 1.0 exports carry KHR_materials_unlit as a fallback; VRMC_materials_mtoon takes precedence.
				"KHR_materials_unlit": map[string]any{},
				gltf.ExtVRMCMaterialsMToon: map[string]any{
					"specVersion":      "1.0",
					"shadeColorFactor": []float32{0.6, 0.4, 0.42},
				},
			},
		},
		{
			"name": "ArmorPBR",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{0.7, 0.7, 0.75, 1},
				"metallicFactor":  0.8,
				"roughnessFactor": 0.3,
			},
		},
	}, false)

	built := buildMToonScene(t, model, nil, "")
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 2 {
		t.Fatalf("got %d drawables / parts, want 1 drawable with 2 parts", len(built.Drawables))
	}
	toonPart := built.Drawables[0].Parts[0]
	pbrPart := built.Drawables[0].Parts[1]

	if toonPart.Material.Shading != scenemodel.MaterialToon {
		t.Errorf("MToon part Shading = %v, want MaterialToon", toonPart.Material.Shading)
	}
	if toonPart.Material.Unlit {
		t.Error("MToon part Unlit = true, want false (VRMC_materials_mtoon overrides KHR_materials_unlit)")
	}
	if pbrPart.Material.Shading != scenemodel.MaterialPBR {
		t.Errorf("PBR part Shading = %v, want MaterialPBR", pbrPart.Material.Shading)
	}
	if pbrPart.Material.Unlit {
		t.Error("PBR part Unlit = true, want false")
	}
	if pbrPart.Material.Toon != (scenemodel.ToonShading{}) {
		t.Errorf("PBR part Toon = %+v, want zero", pbrPart.Material.Toon)
	}
	if toonPart.MaterialID == pbrPart.MaterialID {
		t.Errorf("MToon and PBR parts share MaterialID %d", toonPart.MaterialID)
	}
}

func TestGLTFMToonFactorMapping(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		model := mtoonTestGLTF(t, []map[string]any{
			{
				"name": "Defaults",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion": "1.0",
					},
				},
			},
		}, false)
		m := buildMToonScene(t, model, nil, "").Drawables[0].Parts[0].Material
		if m.Shading != scenemodel.MaterialToon {
			t.Fatalf("Shading = %v, want MaterialToon", m.Shading)
		}
		if m.Toon.Bands != 2 {
			t.Errorf("Bands = %d, want 2", m.Toon.Bands)
		}
		if m.Toon.Threshold == nil || *m.Toon.Threshold != 0 {
			t.Errorf("Threshold = %v, want non-nil 0", m.Toon.Threshold)
		}
		if !math3d.ApproxEqual(m.Toon.Smoothness, 0.05, 1e-6) {
			t.Errorf("Smoothness = %v, want 0.05 (from default shadingToonyFactor 0.9)", m.Toon.Smoothness)
		}
		if m.Toon.ShadowColor != (math3d.Vec3{}) {
			t.Errorf("ShadowColor = %v, want zero", m.Toon.ShadowColor)
		}
		if m.Toon.Rim != 0 {
			t.Errorf("Rim = %v, want 0", m.Toon.Rim)
		}
		if m.HasOutline() {
			t.Errorf("HasOutline = true, want false for default outlineWidthMode none")
		}
		if m.DepthWrite != scenemodel.DepthWriteAuto {
			t.Errorf("DepthWrite = %v, want DepthWriteAuto", m.DepthWrite)
		}
	})

	t.Run("shade color shift smoothness and rim", func(t *testing.T) {
		model := mtoonTestGLTF(t, []map[string]any{
			{
				"name": "WhiteBase",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{1, 1, 1, 1},
				},
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                     "1.0",
						"shadeColorFactor":                []float32{0.6, 0.5, 0.7},
						"shadingShiftFactor":              0.25,
						"shadingToonyFactor":              1.0,
						"parametricRimColorFactor":        []float32{1, 1, 1},
						"parametricRimFresnelPowerFactor": 5.0,
					},
				},
			},
			{
				"name": "ColoredBase",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor": []float32{0.8, 0.0, 0.4, 1},
				},
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                     "1.0",
						"shadeColorFactor":                []float32{0.4, 0.2, 0.6},
						"shadingShiftFactor":              -0.35,
						"shadingToonyFactor":              0.0,
						"parametricRimColorFactor":        []float32{0.2, 0.6, 1.0},
						"parametricRimFresnelPowerFactor": 2.0,
						"parametricRimLiftFactor":         0.15,
					},
				},
			},
			{
				"name": "TightAndZeroPowerRim",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                     "1.0",
						"shadingShiftFactor":              -2.0,
						"parametricRimColorFactor":        []float32{1, 1, 1},
						"parametricRimFresnelPowerFactor": 10.0,
					},
				},
			},
			{
				"name": "ZeroPowerRim",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                     "1.0",
						"shadingShiftFactor":              2.0,
						"parametricRimColorFactor":        []float32{0.5, 0.5, 0.5},
						"parametricRimFresnelPowerFactor": 0.0,
					},
				},
			},
		}, false)

		parts := buildMToonScene(t, model, nil, "").Drawables[0].Parts

		// WhiteBase: ShadowColor equals shadeColorFactor directly, positive shift lowers threshold, toony 1 -> smoothness 0.
		wb := parts[0].Material.Toon
		if !math3d.ApproxEqual(wb.ShadowColor.X, 0.6, 1e-6) || !math3d.ApproxEqual(wb.ShadowColor.Y, 0.5, 1e-6) || !math3d.ApproxEqual(wb.ShadowColor.Z, 0.7, 1e-6) {
			t.Errorf("WhiteBase ShadowColor = %v, want (0.6, 0.5, 0.7)", wb.ShadowColor)
		}
		if wb.Threshold == nil || !math3d.ApproxEqual(*wb.Threshold, -0.25, 1e-6) {
			t.Errorf("WhiteBase Threshold = %v, want -0.25", wb.Threshold)
		}
		if wb.Smoothness != 0 {
			t.Errorf("WhiteBase Smoothness = %v, want 0", wb.Smoothness)
		}
		wantWhiteRim := float32(math.Pow(0.85, 5.0))
		if !math3d.ApproxEqual(wb.Rim, wantWhiteRim, 1e-5) {
			t.Errorf("WhiteBase Rim = %v, want %v", wb.Rim, wantWhiteRim)
		}

		// ColoredBase: ShadowColor is per-channel clamp(shade/base, 0, 1) -> (0.5, 0, 1), negative shift raises threshold, toony 0 -> smoothness 0.5, lift +0.15 reaches full luminance.
		cb := parts[1].Material.Toon
		if !math3d.ApproxEqual(cb.ShadowColor.X, 0.5, 1e-6) || cb.ShadowColor.Y != 0 || !math3d.ApproxEqual(cb.ShadowColor.Z, 1.0, 1e-6) {
			t.Errorf("ColoredBase ShadowColor = %v, want (0.5, 0, 1)", cb.ShadowColor)
		}
		if cb.Threshold == nil || !math3d.ApproxEqual(*cb.Threshold, 0.35, 1e-6) {
			t.Errorf("ColoredBase Threshold = %v, want 0.35", cb.Threshold)
		}
		if !math3d.ApproxEqual(cb.Smoothness, 0.5, 1e-6) {
			t.Errorf("ColoredBase Smoothness = %v, want 0.5", cb.Smoothness)
		}
		wantColoredLuma := float32(0.2126*0.2 + 0.7152*0.6 + 0.0722*1.0)
		if !math3d.ApproxEqual(cb.Rim, wantColoredLuma, 1e-5) {
			t.Errorf("ColoredBase Rim = %v, want %v", cb.Rim, wantColoredLuma)
		}

		// Tight Fresnel power shrinks rim monotonically; extreme shift clamps to 0.999 and -1.
		tight := parts[2].Material.Toon
		if tight.Threshold == nil || !math3d.ApproxEqual(*tight.Threshold, 0.999, 1e-6) {
			t.Errorf("Tight Threshold = %v, want 0.999", tight.Threshold)
		}
		if !(tight.Rim > 0 && tight.Rim < wb.Rim) {
			t.Errorf("Tight Rim = %v, want in (0, %v)", tight.Rim, wb.Rim)
		}

		zeroPow := parts[3].Material.Toon
		if zeroPow.Threshold == nil || !math3d.ApproxEqual(*zeroPow.Threshold, -1, 1e-6) {
			t.Errorf("ZeroPower Threshold = %v, want -1", zeroPow.Threshold)
		}
		if !math3d.ApproxEqual(zeroPow.Rim, 0.5, 1e-5) {
			t.Errorf("ZeroPower Rim = %v, want 0.5", zeroPow.Rim)
		}
	})

	t.Run("outlines depth write and ignored extensions", func(t *testing.T) {
		model := mtoonTestGLTF(t, []map[string]any{
			{
				"name":      "WorldOutlineWithMaskAndBlendZWrite",
				"alphaMode": "BLEND",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":                 "1.0",
						"transparentWithZWrite":       true,
						"outlineWidthMode":            "worldCoordinates",
						"outlineWidthFactor":          0.005,
						"outlineColorFactor":          []float32{0.1, 0.2, 0.3},
						"outlineWidthMultiplyTexture": map[string]any{"index": 0},
						// Unsupported MToon properties must be ignored without failing load/build.
						"shadeMultiplyTexture":           map[string]any{"index": 0},
						"shadingShiftTexture":            map[string]any{"index": 0, "scale": 0.2},
						"matcapTexture":                  map[string]any{"index": 0},
						"matcapFactor":                   []float32{0.5, 0.5, 0.5},
						"rimMultiplyTexture":             map[string]any{"index": 0},
						"uvAnimationMaskTexture":         map[string]any{"index": 0},
						"uvAnimationScrollXSpeedFactor":  0.5,
						"uvAnimationScrollYSpeedFactor":  0.5,
						"uvAnimationRotationSpeedFactor": 0.2,
						"renderQueueOffsetNumber":        2,
						"giEqualizationFactor":           0.7,
						"outlineLightingMixFactor":       0.5,
					},
				},
			},
			{
				"name": "ScreenOutline",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":        "1.0",
						"outlineWidthMode":   "screenCoordinates",
						"outlineWidthFactor": 0.002,
						"outlineColorFactor": []float32{0.05, 0.04, 0.06},
					},
				},
			},
			{
				"name": "ZeroWidthOutline",
				"extensions": map[string]any{
					gltf.ExtVRMCMaterialsMToon: map[string]any{
						"specVersion":        "1.0",
						"outlineWidthMode":   "worldCoordinates",
						"outlineWidthFactor": 0.0,
						"outlineColorFactor": []float32{0.1, 0.1, 0.1},
					},
				},
			},
		}, true)

		parts := buildMToonScene(t, model, nil, "").Drawables[0].Parts

		w := parts[0].Material
		if w.AlphaMode != render3d.AlphaBlend || w.DepthWrite != scenemodel.DepthWriteOn {
			t.Errorf("BlendZWrite = (alpha %v, depthWrite %v), want (AlphaBlend, DepthWriteOn)", w.AlphaMode, w.DepthWrite)
		}
		if w.OutlineScreen || !math3d.ApproxEqual(w.OutlineWidth, 0.005, 1e-6) || w.OutlineColor != (math3d.Vec4{X: 0.1, Y: 0.2, Z: 0.3, W: 1}) {
			t.Errorf("WorldOutline = (screen %v, width %v, color %v)", w.OutlineScreen, w.OutlineWidth, w.OutlineColor)
		}
		if w.OutlineWidthSource.Texture == nil || w.OutlineWidthSource.TextureChannel != scenemodel.ColorChannelG {
			t.Errorf("WorldOutline WidthSource = %+v, want texture on ColorChannelG", w.OutlineWidthSource)
		}

		s := parts[1].Material
		if !s.HasOutline() || !s.OutlineScreen || !math3d.ApproxEqual(s.OutlineWidth, 0.002*1080, 1e-5) || s.OutlineColor != (math3d.Vec4{X: 0.05, Y: 0.04, Z: 0.06, W: 1}) {
			t.Errorf("ScreenOutline = (has %v, screen %v, width %v, color %v)", s.HasOutline(), s.OutlineScreen, s.OutlineWidth, s.OutlineColor)
		}

		z := parts[2].Material
		if z.HasOutline() || z.OutlineWidth != 0 || z.OutlineColor != (math3d.Vec4{}) {
			t.Errorf("ZeroWidthOutline = (has %v, width %v, color %v), want disabled", z.HasOutline(), z.OutlineWidth, z.OutlineColor)
		}
	})
}

func TestGLTFMToonMaterialFileOverrideAndOverlay(t *testing.T) {
	model := mtoonTestGLTF(t, []map[string]any{
		{
			"name": "HairMToon",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{0.2, 0.3, 0.8, 1},
			},
			"extensions": map[string]any{
				"KHR_materials_unlit": map[string]any{},
				gltf.ExtVRMCMaterialsMToon: map[string]any{
					"specVersion":        "1.0",
					"shadeColorFactor":   []float32{0.1, 0.15, 0.4},
					"shadingToonyFactor": 0.9,
					"outlineWidthMode":   "worldCoordinates",
					"outlineWidthFactor": 0.005,
					"outlineColorFactor": []float32{0.05, 0.05, 0.1},
				},
			},
		},
		{
			"name": "MetalPBR",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{0.9, 0.8, 0.7, 1},
			},
		},
	}, false)

	files := map[string]string{
		"materials/override_pbr.material.yaml": `type: material
version: 1
baseColor: '#ff00ff'
roughness: 0.4
`,
		"materials/override_toon.material.yaml": `type: material
version: 1
baseColor: '#00ff88'
shading: toon
toon: {bands: 4, threshold: 0.2, smoothness: 0.1, rim: 0.6}
outline: {color: '#203040', width: 3}
`,
	}

	// Replacing with a PBR material file overrides both MToon and PBR parts completely.
	replaced := buildMToonScene(t, model, files, "        material: materials/override_pbr.material.yaml\n")
	for i, p := range replaced.Drawables[0].Parts {
		if p.Material.Shading != scenemodel.MaterialPBR || p.Material.HasOutline() || p.Material.Unlit {
			t.Errorf("replaced part %d = (shading %v, outline %v, unlit %v), want PBR without outline", i, p.Material.Shading, p.Material.HasOutline(), p.Material.Unlit)
		}
		if !(p.Material.BaseColor.X >= 0.9) || !(p.Material.BaseColor.Y <= 0.01) || !(p.Material.BaseColor.Z >= 0.9) {
			t.Errorf("replaced part %d BaseColor = %v, want override magenta", i, p.Material.BaseColor)
		}
	}

	// Overlaying a toon material file keeps the glTF base colors while replacing MToon shading and outline.
	overlayToon := buildMToonScene(t, model, files, "        material: materials/override_toon.material.yaml\n        materialOverlay: true\n")
	hairOver := overlayToon.Drawables[0].Parts[0].Material
	if hairOver.BaseColor != (math3d.Vec4{X: 0.2, Y: 0.3, Z: 0.8, W: 1}) {
		t.Errorf("overlay toon Hair BaseColor = %v, want glTF base color", hairOver.BaseColor)
	}
	if hairOver.Unlit || hairOver.Shading != scenemodel.MaterialToon || hairOver.Toon.Bands != 4 || !math3d.ApproxEqual(hairOver.Toon.Rim, 0.6, 1e-6) {
		t.Errorf("overlay toon Hair = (unlit %v, shading %v, toon %+v), want file's 4-band toon", hairOver.Unlit, hairOver.Shading, hairOver.Toon)
	}
	if !hairOver.OutlineScreen || !math3d.ApproxEqual(hairOver.OutlineWidth, 3, 1e-6) {
		t.Errorf("overlay toon Hair outline = (screen %v, width %v), want screen width 3", hairOver.OutlineScreen, hairOver.OutlineWidth)
	}

	// Overlaying a PBR material file switches the MToon part back to PBR without leaving Unlit stuck true.
	overlayPBR := buildMToonScene(t, model, files, "        material: materials/override_pbr.material.yaml\n        materialOverlay: true\n")
	hairPBR := overlayPBR.Drawables[0].Parts[0].Material
	if hairPBR.BaseColor != (math3d.Vec4{X: 0.2, Y: 0.3, Z: 0.8, W: 1}) {
		t.Errorf("overlay PBR Hair BaseColor = %v, want glTF base color", hairPBR.BaseColor)
	}
	if hairPBR.Unlit || hairPBR.Shading != scenemodel.MaterialPBR || hairPBR.HasOutline() {
		t.Errorf("overlay PBR Hair = (unlit %v, shading %v, outline %v), want lit PBR without outline", hairPBR.Unlit, hairPBR.Shading, hairPBR.HasOutline())
	}
}

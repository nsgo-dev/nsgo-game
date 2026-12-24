package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// materialFileCase is one glTF material and the material file that sets the matching fields.
type materialFileCase struct {
	name string
	// gltf is the material's glTF JSON without its braces, and plain the same without the feature under test.
	gltf, plain string
	file        string
	// extensions are the names the exported material must carry, and exported JSON fragments of it.
	extensions, exported []string
	// undrawn marks a feature Renderer draws the same as the plain material here, so only the fields are compared.
	undrawn bool
}

// materialFileCases covers every glTF feature a material file gained in #5066. Textures 0 to 4 are color, normal, orm, emissive and mask.
var materialFileCases = []materialFileCase{
	{
		name:  "per-texture UVs",
		gltf:  `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.6,"baseColorTexture":{"index":0,"extensions":{"KHR_texture_transform":{"offset":[0.25,0],"rotation":0.5,"scale":[2,1]}}},"metallicRoughnessTexture":{"index":2,"texCoord":1}},"occlusionTexture":{"index":2,"texCoord":1},"normalTexture":{"index":1,"texCoord":1,"scale":0.8,"extensions":{"KHR_texture_transform":{"scale":[3,3]}}},"emissiveFactor":[1,1,1],"emissiveTexture":{"index":3,"extensions":{"KHR_texture_transform":{"offset":[0,0.5]}}}`,
		plain: `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.6,"baseColorTexture":{"index":0},"metallicRoughnessTexture":{"index":2}},"occlusionTexture":{"index":2},"normalTexture":{"index":1,"scale":0.8},"emissiveFactor":[1,1,1],"emissiveTexture":{"index":3}`,
		file: `metallic: 0
roughness: 0.6
texture: textures/color.png
textureUV: {scale: [2, 1], offset: [0.25, 0], rotation: 0.5}
ormMap: textures/orm.png
ormMapUV: {uvSet: 1}
normalMap: {texture: textures/normal.png, scale: 0.8, uvSet: 1, uv: {scale: [3, 3]}}
emissive: '#ffffff'
emissiveMap: {texture: textures/emissive.png, uv: {offset: [0, 0.5]}}
`,
		exported: []string{`"rotation":0.5`, `"texCoord":1`, `"scale":[3,3]`, `"offset":[0,0.5]`},
	},
	{
		name:       "clearcoat normal",
		gltf:       `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.9},"extensions":{"KHR_materials_clearcoat":{"clearcoatFactor":1,"clearcoatRoughnessFactor":0.3,"clearcoatNormalTexture":{"index":1,"scale":0.7}}}`,
		plain:      `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.9},"extensions":{"KHR_materials_clearcoat":{"clearcoatFactor":1,"clearcoatRoughnessFactor":0.3}}`,
		file:       "metallic: 0\nroughness: 0.9\nclearcoat: 1\nclearcoatRoughness: 0.3\nclearcoatNormalMap: {texture: textures/normal.png, scale: 0.7}\n",
		extensions: []string{"KHR_materials_clearcoat"},
		exported:   []string{`"clearcoatNormalTexture"`, `"scale":0.7`},
	},
	{
		name:       "anisotropy map",
		gltf:       `"pbrMetallicRoughness":{"metallicFactor":1,"roughnessFactor":0.4},"extensions":{"KHR_materials_anisotropy":{"anisotropyStrength":0.9,"anisotropyRotation":0.4,"anisotropyTexture":{"index":1}}}`,
		file:       "metallic: 1\nroughness: 0.4\nanisotropy: {strength: 0.9, rotation: 0.4, map: {texture: textures/normal.png}}\n",
		extensions: []string{"KHR_materials_anisotropy"},
		exported:   []string{`"anisotropyTexture"`},
		undrawn:    true, // Renderer does not sample Material.AnisotropyTexture.
	},
	{
		name:       "specular",
		gltf:       `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.4,"baseColorFactor":[0,0,0,1]},"extensions":{"KHR_materials_specular":{"specularFactor":0.5,"specularColorFactor":[1,0,0],"specularTexture":{"index":4},"specularColorTexture":{"index":0}}}`,
		plain:      `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.4,"baseColorFactor":[0,0,0,1]}`,
		file:       "baseColor: '#000000'\nmetallic: 0\nroughness: 0.4\nspecular: {factor: 0.5, color: '#ff0000', map: {texture: textures/mask.png}, colorMap: {texture: textures/color.png}}\n",
		extensions: []string{"KHR_materials_specular"},
		exported:   []string{`"specularFactor":0.5`, `"specularTexture"`, `"specularColorTexture"`},
	},
	{
		name:       "volume",
		gltf:       `"pbrMetallicRoughness":{"metallicFactor":0,"roughnessFactor":0.1},"extensions":{"KHR_materials_transmission":{"transmissionFactor":1},"KHR_materials_volume":{"thicknessFactor":0.5,"attenuationDistance":0.25,"attenuationColor":[0,1,0],"thicknessTexture":{"index":2}}}`,
		file:       "metallic: 0\nroughness: 0.1\ntransmission: 1\nvolume: {thickness: 0.5, attenuationDistance: 0.25, attenuationColor: '#00ff00', thicknessMap: {texture: textures/orm.png}}\n",
		extensions: []string{"KHR_materials_volume"},
		exported:   []string{`"thicknessFactor":0.5`, `"attenuationDistance":0.25`, `"thicknessTexture"`},
		undrawn:    true,
	},
}

// materialFileFS holds a glTF quad facing +Z whose two UV sets differ, drawn with material, the five images it and the material files read, and file as materials/m.material.yaml.
func materialFileFS(t *testing.T, material, file string) fstest.MapFS {
	t.Helper()
	var buf bytes.Buffer
	for _, v := range [][]float32{
		{-1, -1, 0, 1, -1, 0, 1, 1, 0, -1, 1, 0},
		{0, 0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1},
		{0, 1, 1, 1, 1, 0, 0, 0},
		{0.5, 0, 0.5, 1, 0, 1, 0, 0},
	} {
		_ = binary.Write(&buf, binary.LittleEndian, v)
	}
	_ = binary.Write(&buf, binary.LittleEndian, []uint16{0, 1, 2, 0, 2, 3})
	images := []string{"color", "normal", "orm", "emissive", "mask"}
	var imgs, texs []string
	for i, n := range images {
		imgs = append(imgs, fmt.Sprintf(`{"uri":"../textures/%s.png"}`, n))
		texs = append(texs, fmt.Sprintf(`{"source":%d}`, i))
	}
	model := fmt.Sprintf(`{"asset":{"version":"2.0"},"extensionsUsed":["KHR_texture_transform","KHR_materials_clearcoat","KHR_materials_anisotropy","KHR_materials_specular","KHR_materials_transmission","KHR_materials_volume"],
"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"mesh":0}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2,"TEXCOORD_1":3},"indices":4,"material":0}]}],
"materials":[{%s}],"images":[%s],"textures":[%s],
"buffers":[{"byteLength":%d,"uri":"data:application/octet-stream;base64,%s"}],
"bufferViews":[{"buffer":0,"byteLength":48},{"buffer":0,"byteOffset":48,"byteLength":48},{"buffer":0,"byteOffset":96,"byteLength":32},{"buffer":0,"byteOffset":128,"byteLength":32},{"buffer":0,"byteOffset":160,"byteLength":12}],
"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"VEC3","min":[-1,-1,0],"max":[1,1,0]},{"bufferView":1,"componentType":5126,"count":4,"type":"VEC3"},{"bufferView":2,"componentType":5126,"count":4,"type":"VEC2"},{"bufferView":3,"componentType":5126,"count":4,"type":"VEC2"},{"bufferView":4,"componentType":5123,"count":6,"type":"SCALAR"}]}`,
		material, strings.Join(imgs, ","), strings.Join(texs, ","), buf.Len(), base64.StdEncoding.EncodeToString(buf.Bytes()))
	c := func(r, g, b, a uint8) color.RGBA { return color.RGBA{R: r, G: g, B: b, A: a} }
	return fstest.MapFS{
		"models/quad.gltf":          {Data: []byte(model)},
		"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\n" + file)},
		"textures/color.png":        {Data: columnsPNG(t, 16, 16, c(255, 60, 40, 255), c(40, 255, 60, 255), c(60, 40, 255, 255), c(255, 255, 255, 255))},
		"textures/normal.png":       {Data: columnsPNG(t, 16, 16, c(200, 128, 220, 255), c(56, 128, 220, 255), c(128, 200, 220, 255), c(128, 128, 255, 255))},
		"textures/orm.png":          {Data: columnsPNG(t, 16, 16, c(255, 255, 0, 255), c(80, 90, 0, 255))},
		"textures/emissive.png":     {Data: columnsPNG(t, 16, 16, c(0, 0, 0, 255), c(90, 0, 90, 255), c(0, 0, 0, 255))},
		"textures/mask.png":         {Data: columnsPNG(t, 16, 16, c(0, 0, 0, 0), c(255, 255, 255, 255))},
	}
}

// buildMaterialFileQuad builds materialFileFS's quad under one light, with the material file laid over the model's own material when override is set.
func buildMaterialFileQuad(t *testing.T, material, file string, override bool) *scenemodel.Built {
	t.Helper()
	scene := strings.NewReplacer("id: ball", "id: quad", "mesh: sphere", "model: models/quad.gltf", "materials/cel.material.yaml", "materials/m.material.yaml", "rotX: -0.9", "rotX: -0.3").Replace(toonSphereSceneYAML("#ffffff", 0.2))
	if !override {
		scene = strings.Replace(scene, "        material: materials/m.material.yaml\n", "", 1)
	}
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(materialFileFS(t, material, file)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func quadMaterial(t *testing.T, built *scenemodel.Built) *scenemodel.Material {
	t.Helper()
	for _, d := range built.Drawables {
		if d.Object == "quad" {
			return &d.Parts[0].Material
		}
	}
	t.Fatal("no quad drawable")
	return nil
}

// requireSameGLTFFields fails unless got has want's specular, volume, anisotropy, clear coat normal scale and per-texture UVs.
func requireSameGLTFFields(t *testing.T, want, got *scenemodel.Material) {
	t.Helper()
	type fields struct {
		specular   scenemodel.MaterialSpecular
		volume     scenemodel.MaterialVolume
		anisotropy render3d.AnisotropyFeature
		coatNormal float32
		uvs        [5]render3d.TextureUV
	}
	of := func(m *scenemodel.Material) fields {
		f := fields{m.Specular, m.Volume, render3d.AnisotropyFeature{Strength: m.Anisotropy.Strength, Rotation: m.Anisotropy.Rotation}, m.ClearcoatNormalScale, [5]render3d.TextureUV{m.SlotUVs.BaseColor, m.SlotUVs.MetallicRoughness, m.SlotUVs.Normal, m.SlotUVs.Occlusion, m.SlotUVs.Emissive}}
		for i := range f.uvs {
			f.uvs[i].Transform = f.uvs[i].Transform.Normalized()
		}
		return f
	}
	if w, g := of(want), of(got); w != g {
		t.Fatalf("material fields = %+v, want %+v", g, w)
	}
}

// differingPixels counts the pixels of a and b that differ by more than 2 in any channel.
func differingPixels(a, b *image.RGBA) int {
	n := 0
	for y := range renderHeight {
		for x := range renderWidth {
			if !nearRGBA(a.RGBAAt(x, y), b.RGBAAt(x, y), 2) {
				n++
			}
		}
	}
	return n
}

// TestMaterialFileDrawsLikeGLTFMaterial checks that a material file setting the fields of a glTF material draws the model as its own material does, and that the feature under test changes the picture (#5066).
func TestMaterialFileDrawsLikeGLTFMaterial(t *testing.T) {
	for _, tc := range materialFileCases {
		t.Run(tc.name, func(t *testing.T) {
			own, over := buildMaterialFileQuad(t, tc.gltf, tc.file, false), buildMaterialFileQuad(t, tc.gltf, tc.file, true)
			a, b := quadMaterial(t, own), quadMaterial(t, over)
			requireSameGLTFFields(t, a, b)
			want := renderToonScene(t, own, scenemodel.ShadingLit)
			if n := differingPixels(want, renderToonScene(t, over, scenemodel.ShadingLit)); n != 0 {
				t.Fatalf("%d pixels differ from the model's own material", n)
			}
			if tc.undrawn {
				return
			}
			if n := differingPixels(want, renderToonScene(t, buildMaterialFileQuad(t, tc.plain, "", false), scenemodel.ShadingLit)); n < 200 {
				t.Fatalf("the feature changes %d pixels, want at least 200 for the comparison to mean anything", n)
			}
		})
	}
}

// TestExportGLBWritesMaterialFileGLTFFields checks that ExportGLB writes the glTF fields a material file sets, and that the written file builds to the same factors and per-texture UVs (#5066).
func TestExportGLBWritesMaterialFileGLTFFields(t *testing.T) {
	for _, tc := range materialFileCases {
		t.Run(tc.name, func(t *testing.T) {
			built := buildMaterialFileQuad(t, tc.gltf, tc.file, true)
			var out bytes.Buffer
			if err := scenemodel.ExportGLB(built, &out, scenemodel.ExportOptions{}); err != nil {
				t.Fatalf("ExportGLB: %v", err)
			}
			data := out.Bytes()
			js := string(data[20 : 20+binary.LittleEndian.Uint32(data[12:16])])
			for _, want := range append(tc.exported, tc.extensions...) {
				if !strings.Contains(js, want) {
					t.Errorf("exported JSON has no %s:\n%s", want, js)
				}
			}
			doc, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			scene := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "quad", Model: "quad.glb"}}}}}
			again, err := scenemodel.Build(scene, scene3d.NewNode("root"), &mapModelResolver{models: map[string]*gltf.Document{"quad.glb": doc}})
			if err != nil {
				t.Fatalf("Build of the export: %v", err)
			}
			a, b := quadMaterial(t, built), quadMaterial(t, again)
			requireSameGLTFFields(t, a, b)
		})
	}
}

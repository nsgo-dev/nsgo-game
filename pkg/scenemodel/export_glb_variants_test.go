package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// variantsGLB returns crateGLB with KHR_materials_variants: variants "Midnight" and "Street" (with extras); the crate maps Midnight to material "Midnight", which samples a texture no default material uses, and Street to "StreetPaint"; the lid maps both variants to "StreetPaint".
func variantsGLB(t testing.TB) []byte {
	t.Helper()
	return variantsGLBWith(t, nil)
}

// variantsGLBWith returns variantsGLB with edit applied to its glTF JSON, materials 0 and 1 being the defaults Wood and Brass, 2 and 3 the variant materials Midnight and StreetPaint, and image 1 Midnight's texture.
func variantsGLBWith(t testing.TB, edit func(doc map[string]any)) []byte {
	t.Helper()
	src := crateGLB(t)
	jsonLen := binary.LittleEndian.Uint32(src[12:])
	jsonChunk := src[20 : 20+jsonLen]
	binLen := binary.LittleEndian.Uint32(src[20+jsonLen:])
	bin := slices.Clone(src[28+jsonLen : 28+jsonLen+binLen])

	var doc map[string]any
	if err := json.Unmarshal(jsonChunk, &doc); err != nil {
		t.Fatal(err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.SetNRGBA(i%2, i/2, color.NRGBA{R: 20, G: 30, B: 90 + uint8(40*i), A: 255})
	}
	var png bytes.Buffer
	writePNG(t, &png, img)
	views := doc["bufferViews"].([]any)
	views = append(views, map[string]any{"buffer": 0, "byteOffset": len(bin), "byteLength": png.Len()})
	bin = append(bin, png.Bytes()...)
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	doc["bufferViews"] = views
	doc["buffers"] = []any{map[string]any{"byteLength": len(bin)}}
	doc["images"] = append(doc["images"].([]any), map[string]any{"name": "midnight", "bufferView": len(views) - 1, "mimeType": "image/png"})
	doc["textures"] = append(doc["textures"].([]any), map[string]any{"sampler": 0, "source": 1})
	doc["materials"] = append(doc["materials"].([]any),
		map[string]any{"name": "Midnight", "pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]any{"index": 1}, "metallicFactor": 0, "roughnessFactor": 0.6}},
		map[string]any{"name": "StreetPaint", "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0.8, 0.1, 0.1, 1}, "metallicFactor": 0, "roughnessFactor": 0.5}},
	)
	doc["extensionsUsed"] = []string{"KHR_materials_variants"}
	doc["extensions"] = map[string]any{"KHR_materials_variants": map[string]any{"variants": []any{
		map[string]any{"name": "Midnight"},
		map[string]any{"name": "Street", "extras": map[string]any{"team": "red"}},
	}}}
	mapPrimitive := func(mesh int, mappings ...map[string]any) {
		prim := doc["meshes"].([]any)[mesh].(map[string]any)["primitives"].([]any)[0].(map[string]any)
		prim["extensions"] = map[string]any{"KHR_materials_variants": map[string]any{"mappings": mappings}}
	}
	mapPrimitive(0, map[string]any{"material": 2, "variants": []int{0}}, map[string]any{"material": 3, "variants": []int{1}})
	mapPrimitive(1, map[string]any{"material": 3, "variants": []int{0, 1}})
	if edit != nil {
		edit(doc)
	}

	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	out, err := glb.Encode(js, bin)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// buildVariantsScene builds a scene whose object "crate" draws the model data with the given extra object YAML lines.
func buildVariantsScene(t *testing.T, data []byte, extra string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        model: models/model.glb\n" + extra))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"models/model.glb":              {Data: data},
		"materials/paint.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#336699'\n")},
		"materials/toon.material.yaml":  {Data: []byte("type: material\nversion: 1\nshading: toon\n")},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{MaterialVariants: true})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// variantMaterialNames returns, for the mesh on the loaded node named node, the name of the material its primitive draws with by default and under each named variant.
func variantMaterialNames(t *testing.T, doc *gltf.Document, node string, variants ...string) []string {
	t.Helper()
	for _, n := range doc.Nodes {
		if n.Name != node || n.Mesh < 0 {
			continue
		}
		prim := doc.Meshes[n.Mesh].Primitives[0]
		out := []string{doc.Materials[prim.Material].Name}
		for _, v := range variants {
			out = append(out, doc.Materials[doc.MaterialForVariant(prim, v)].Name)
		}
		return out
	}
	t.Fatalf("no node %q with a mesh", node)
	return nil
}

// TestExportGLBKeepsMaterialVariants loads a model with two KHR_materials_variants variants, checks that Build keeps the per-primitive mappings and the variant-only materials and textures, and that ExportGLB writes them back so loading and exporting the export again leaves them byte-identical (#4077).
func TestExportGLBKeepsMaterialVariants(t *testing.T) {
	built := buildVariantsScene(t, variantsGLB(t), "")

	if got := built.Variants; len(got) != 2 || got[0].Name != "Midnight" || got[1].Name != "Street" || string(got[1].Extras) != `{"team":"red"}` {
		t.Fatalf("Built.Variants = %+v, want Midnight and Street with its extras", got)
	}
	if built.Materials != 4 {
		t.Fatalf("Built.Materials = %d, want 4 counting the variant-only materials", built.Materials)
	}
	parts := map[string]scenemodel.Part{}
	for _, d := range built.Drawables {
		parts[d.Node.Name] = d.Parts[0]
	}
	crate, lid := parts["Crate"], parts["Lid"]
	if len(crate.Variants) != 2 || crate.Variants[0].Variant != 0 || crate.Variants[1].Variant != 1 {
		t.Fatalf("crate variants = %+v, want variants 0 and 1", crate.Variants)
	}
	if got := []string{crate.Variants[0].MaterialExportName(), crate.Variants[1].MaterialExportName()}; !slices.Equal(got, []string{"Midnight", "StreetPaint"}) {
		t.Fatalf("crate variant materials = %v", got)
	}
	if crate.Variants[0].Material.BaseColorTexture == nil {
		t.Fatal("variant material Midnight lost its base color texture")
	}
	if len(lid.Variants) != 2 || lid.Variants[0].MaterialID != crate.Variants[1].MaterialID || lid.Variants[1].MaterialID != crate.Variants[1].MaterialID {
		t.Fatalf("lid variants = %+v, want both on the crate's StreetPaint material ID %d", lid.Variants, crate.Variants[1].MaterialID)
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if report.Materials != 4 || report.Textures != 2 {
		t.Fatalf("report materials=%d textures=%d, want 4 and 2", report.Materials, report.Textures)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if !slices.Contains(loaded.ExtensionsUsed, "KHR_materials_variants") {
		t.Fatalf("extensionsUsed = %v, want KHR_materials_variants", loaded.ExtensionsUsed)
	}
	if got := loaded.Variants; len(got) != 2 || got[0].Name != "Midnight" || got[1].Name != "Street" || string(got[1].Extras) != `{"team":"red"}` {
		t.Fatalf("exported variants = %+v", got)
	}
	if got := variantMaterialNames(t, loaded, "Crate", "Midnight", "Street"); !slices.Equal(got, []string{"Wood", "Midnight", "StreetPaint"}) {
		t.Fatalf("crate materials = %v, want Wood, Midnight, StreetPaint", got)
	}
	if got := variantMaterialNames(t, loaded, "Lid", "Midnight", "Street"); !slices.Equal(got, []string{"Brass", "StreetPaint", "StreetPaint"}) {
		t.Fatalf("lid materials = %v, want Brass, StreetPaint, StreetPaint", got)
	}
	for _, m := range loaded.Materials {
		if m.Name != "Midnight" {
			continue
		}
		if m.BaseColorTexture == nil {
			t.Fatal("exported Midnight material has no base color texture")
		}
		tex := loaded.Textures[m.BaseColorTexture.TextureIndex]
		if name := loaded.Images[tex.Source].Name; name != "midnight" {
			t.Fatalf("Midnight texture image = %q, want midnight", name)
		}
	}

	// Importing the export nests it under one more object node, so compare everything but the nodes.
	first, second := glbJSON(t, data), glbJSON(t, exportBytes(t, buildVariantsScene(t, data, ""), scenemodel.ExportOptions{}))
	for _, key := range []string{"extensionsUsed", "extensions", "meshes", "materials", "textures", "samplers", "images", "accessors", "bufferViews", "buffers"} {
		if !bytes.Equal(first[key], second[key]) {
			t.Fatalf("re-exporting the export changes %s:\n%s\nto\n%s", key, first[key], second[key])
		}
	}
}

// glbJSON returns the top-level properties of the JSON chunk of the GLB data.
func glbJSON(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	n := binary.LittleEndian.Uint32(data[12:])
	var out map[string]json.RawMessage
	if err := json.Unmarshal(data[20:20+n], &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestExportGLBVariantsFollowMaterialFiles checks that a material file replacing a model's materials drops its variants, as the variants would draw that file too, while an overlaid material file keeps them with its shading laid over each.
func TestExportGLBVariantsFollowMaterialFiles(t *testing.T) {
	replaced := buildVariantsScene(t, variantsGLB(t), "        material: materials/paint.material.yaml\n")
	if replaced.Variants != nil {
		t.Fatalf("Built.Variants = %+v with a replacing material file, want nil", replaced.Variants)
	}
	if data := exportBytes(t, replaced, scenemodel.ExportOptions{}); bytes.Contains(data, []byte("KHR_materials_variants")) {
		t.Fatal("export of a model whose materials a file replaces mentions KHR_materials_variants")
	}

	overlaid := buildVariantsScene(t, variantsGLB(t), "        material: materials/toon.material.yaml\n        materialOverlay: true\n")
	for _, d := range overlaid.Drawables {
		if len(d.Parts[0].Variants) != 2 {
			t.Fatalf("%s variants = %+v, want 2", d.Node.Name, d.Parts[0].Variants)
		}
		for _, v := range d.Parts[0].Variants {
			if v.Material.Shading != scenemodel.MaterialToon {
				t.Fatalf("%s variant %d shading = %v, want the overlay's toon shading", d.Node.Name, v.Variant, v.Material.Shading)
			}
		}
	}
	loaded, err := gltf.Load(exportBytes(t, overlaid, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := variantMaterialNames(t, loaded, "Crate", "Midnight", "Street"); !slices.Equal(got, []string{"Wood", "Midnight", "StreetPaint"}) {
		t.Fatalf("overlaid crate materials = %v", got)
	}
}

// TestPartVariantSourceMaterialName requires (*PartVariant).SourceMaterialName to return a variant's glTF material name, under an overlaid material file too, and "" for an unnamed one that MaterialExportName still names material_<MaterialID> (#4112).
func TestPartVariantSourceMaterialName(t *testing.T) {
	unnamed := variantsGLBWith(t, func(doc map[string]any) {
		delete(doc["materials"].([]any)[3].(map[string]any), "name")
	})
	for _, tc := range []struct {
		name, extra string
	}{
		{name: "plain"},
		{name: "overlay", extra: "        material: materials/toon.material.yaml\n        materialOverlay: true\n"},
	} {
		built := buildVariantsScene(t, unnamed, tc.extra)
		var crate *scenemodel.Part
		for _, d := range built.Drawables {
			if d.Node.Name == "Crate" {
				crate = &d.Parts[0]
			}
		}
		if crate == nil || len(crate.Variants) != 2 {
			t.Fatalf("%s: crate part = %+v, want one with 2 variants", tc.name, crate)
		}
		midnight, street := &crate.Variants[0], &crate.Variants[1]
		if got := midnight.SourceMaterialName(); got != "Midnight" {
			t.Errorf("%s: Midnight variant SourceMaterialName = %q, want Midnight", tc.name, got)
		}
		if got := street.SourceMaterialName(); got != "" {
			t.Errorf("%s: unnamed variant SourceMaterialName = %q, want empty", tc.name, got)
		}
		if got, want := street.MaterialExportName(), fmt.Sprintf("material_%d", street.MaterialID); got != want {
			t.Errorf("%s: unnamed variant MaterialExportName = %q, want %q", tc.name, got, want)
		}
	}
}

// TestExportGLBCodeAuthoredVariants checks that variants set on a built scene in code are exported, that drawables differing only in their mappings do not share a glTF mesh, and that mappings naming no variant or one variant twice, or a variant material reading a UV set the mesh lacks, are rejected.
func TestExportGLBCodeAuthoredVariants(t *testing.T) {
	built := singleTriangleScene(t, scenemodel.Material{Name: "Base", BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1})
	tri := built.Drawables[0]
	red := scenemodel.PartVariant{Variant: 0, MaterialID: 901, Material: scenemodel.Material{Name: "Red", BaseColor: math3d.Vec4{X: 1, W: 1}, Roughness: 1}}
	built.Variants = []gltf.MaterialVariant{{Name: "red"}, {Name: "blue"}}
	tri.Parts[0].Variants = []scenemodel.PartVariant{red}

	n := scene3d.NewNode("tri2")
	_ = built.Layers["world"].AddChild(n)
	built.Objects["tri2"] = n
	plain := *tri
	plain.Node, plain.Object = n, "tri2"
	plain.Parts = []scenemodel.Part{tri.Parts[0]}
	plain.Parts[0].Variants = nil
	built.Drawables = append(built.Drawables, &plain)

	loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want 2 since only one drawable maps a variant", len(loaded.Meshes))
	}
	if got := variantMaterialNames(t, loaded, "tri", "red", "blue"); !slices.Equal(got, []string{"Base", "Red", "Base"}) {
		t.Fatalf("tri materials = %v", got)
	}
	if got := variantMaterialNames(t, loaded, "tri2", "red"); !slices.Equal(got, []string{"Base", "Base"}) {
		t.Fatalf("tri2 materials = %v", got)
	}

	for _, tt := range []struct {
		variants []scenemodel.PartVariant
		want     string
	}{
		{[]scenemodel.PartVariant{{Variant: 2, MaterialID: 901, Material: red.Material}}, "out of range"},
		{[]scenemodel.PartVariant{red, red}, "more than once"},
		{[]scenemodel.PartVariant{{Variant: 0, MaterialID: 902, Material: scenemodel.Material{Name: "Decal", BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1, UVTexCoord: 1}}}, "requires TEXCOORD_1"},
	} {
		tri.Parts[0].Variants = tt.variants
		var buf bytes.Buffer
		if err := scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Fatalf("ExportGLB with variants %+v error = %v, want one saying %q", tt.variants, err, tt.want)
		}
	}
}

// TestBuildKeepsMaterialVariantsOnlyWhenAsked checks that Build without BuildOptions.MaterialVariants keeps no variants and does not load variant-only materials, so a variant-only texture that cannot be decoded does not fail it, while BuildWith with the option does load it (#4077).
func TestBuildKeepsMaterialVariantsOnlyWhenAsked(t *testing.T) {
	// Midnight's image points at vertex data, which does not decode as a PNG.
	data := variantsGLBWith(t, func(doc map[string]any) {
		doc["images"].([]any)[1].(map[string]any)["bufferView"] = 0
	})
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: crate\n        model: models/model.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	assets := scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: data}})
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Variants != nil || built.Materials != 2 {
		t.Fatalf("Build kept Variants %+v and %d materials, want none and 2", built.Variants, built.Materials)
	}
	for _, d := range built.Drawables {
		if d.Parts[0].Variants != nil {
			t.Fatalf("%s variants = %+v, want nil", d.Node.Name, d.Parts[0].Variants)
		}
	}
	if bytes.Contains(exportBytes(t, built, scenemodel.ExportOptions{}), []byte("KHR_materials_variants")) {
		t.Fatal("export of a scene built without MaterialVariants mentions KHR_materials_variants")
	}
	if _, err := scenemodel.BuildWith(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: data}}), scenemodel.BuildOptions{MaterialVariants: true}); err == nil || !strings.Contains(err.Error(), "Midnight") {
		t.Fatalf("BuildWith MaterialVariants error = %v, want one about the Midnight variant", err)
	}
}

// TestMaterialVariantsNeedTheMeshUVs checks that a variant whose base color texture reads another KHR_texture_transform than the default material's, whose transform Build bakes into the mesh UVs, is left out and reported as "material_variant" instead of being exported reading the default's UVs, and that one with the same transform is kept.
func TestMaterialVariantsNeedTheMeshUVs(t *testing.T) {
	transform := func(offset float32) map[string]any {
		return map[string]any{"KHR_texture_transform": map[string]any{"offset": []float32{offset, 0}, "scale": []float32{0.5, 1}}}
	}
	setTransform := func(doc map[string]any, material int, offset float32) {
		pbr := doc["materials"].([]any)[material].(map[string]any)["pbrMetallicRoughness"].(map[string]any)
		pbr["baseColorTexture"].(map[string]any)["extensions"] = transform(offset)
		doc["extensionsUsed"] = []string{"KHR_materials_variants", "KHR_texture_transform"}
	}
	for _, tt := range []struct {
		name            string
		midnightOffset  float32
		wantCrate       []string
		wantMidnightOut bool
	}{
		{"other transform", 0, []string{"Wood", "Wood", "StreetPaint"}, true},
		{"same transform", 0.5, []string{"Wood", "Midnight", "StreetPaint"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			built := buildVariantsScene(t, variantsGLBWith(t, func(doc map[string]any) {
				setTransform(doc, 0, 0.5)
				setTransform(doc, 2, tt.midnightOffset)
			}), "")
			var report scenemodel.ExportReport
			loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Report: &report}), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := variantMaterialNames(t, loaded, "Crate", "Midnight", "Street"); !slices.Equal(got, tt.wantCrate) {
				t.Fatalf("crate materials = %v, want %v", got, tt.wantCrate)
			}
			var skipped bool
			for _, s := range report.Skipped {
				if s.Kind == "material_variant" {
					if s.Target != "crate" || !strings.Contains(s.Detail, `"Midnight"`) {
						t.Fatalf("skip = %+v, want the crate's Midnight variant", s)
					}
					skipped = true
				}
			}
			if skipped != tt.wantMidnightOut {
				t.Fatalf("material_variant reported = %v, want %v (skipped %+v)", skipped, tt.wantMidnightOut, report.Skipped)
			}
		})
	}
}

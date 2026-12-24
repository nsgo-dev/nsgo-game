package gltf_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

func specGlossDoc(material string, required bool) string {
	req := ""
	if required {
		req = `"extensionsRequired": ["KHR_materials_pbrSpecularGlossiness"],`
	}
	return `{
		"asset": {"version": "2.0"},
		"extensionsUsed": ["KHR_materials_pbrSpecularGlossiness"],
		` + req + `
		"textures": [{}, {}],
		"materials": [` + material + `]
	}`
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }

func TestSpecularGlossinessRequiredDielectricKeepsDiffuse(t *testing.T) {
	doc, err := gltf.Load([]byte(specGlossDoc(`{
		"extensions": {"KHR_materials_pbrSpecularGlossiness": {
			"diffuseFactor": [0.8, 0.2, 0.1, 0.9],
			"diffuseTexture": {"index": 1, "texCoord": 1},
			"specularFactor": [0.04, 0.04, 0.04],
			"glossinessFactor": 0.3
		}}
	}`, true)), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := doc.Materials[0]
	if m.ConvertedFrom != gltf.ExtMaterialsPBRSpecularGlossiness {
		t.Fatalf("ConvertedFrom = %q, want %q", m.ConvertedFrom, gltf.ExtMaterialsPBRSpecularGlossiness)
	}
	c := m.BaseColorFactor
	if !near(c.X, 0.8) || !near(c.Y, 0.2) || !near(c.Z, 0.1) || !near(c.W, 0.9) {
		t.Fatalf("BaseColorFactor = %+v, want diffuse [0.8 0.2 0.1 0.9]", c)
	}
	if m.BaseColorTexture == nil || m.BaseColorTexture.TextureIndex != 1 || m.BaseColorTexture.TexCoord != 1 {
		t.Fatalf("BaseColorTexture = %+v, want diffuseTexture index 1 texCoord 1", m.BaseColorTexture)
	}
	if m.MetallicFactor != 0 || !near(m.RoughnessFactor, 0.7) {
		t.Fatalf("metallic, roughness = %v, %v, want 0, 0.7", m.MetallicFactor, m.RoughnessFactor)
	}
}

func TestSpecularGlossinessGlossinessMapsToRoughness(t *testing.T) {
	for _, tc := range []struct {
		gloss     string
		roughness float32
	}{{"1", 0}, {"0", 1}, {"0.25", 0.75}} {
		doc, err := gltf.Load([]byte(specGlossDoc(`{"extensions": {"KHR_materials_pbrSpecularGlossiness": {"specularFactor": [0, 0, 0], "glossinessFactor": `+tc.gloss+`}}}`, true)), nil)
		if err != nil {
			t.Fatalf("glossiness %s: Load: %v", tc.gloss, err)
		}
		if got := doc.Materials[0].RoughnessFactor; !near(got, tc.roughness) {
			t.Errorf("glossiness %s: roughness = %v, want %v", tc.gloss, got, tc.roughness)
		}
	}
}

func TestSpecularGlossinessMetalUsesSpecularColour(t *testing.T) {
	doc, err := gltf.Load([]byte(specGlossDoc(`{"extensions": {"KHR_materials_pbrSpecularGlossiness": {
		"diffuseFactor": [0, 0, 0, 1], "specularFactor": [0.95, 0.64, 0.54]
	}}}`, false)), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := doc.Materials[0]
	if !(m.MetallicFactor >= 0.99) {
		t.Fatalf("metallic = %v, want ~1 for a black-diffuse coloured-specular material", m.MetallicFactor)
	}
	c := m.BaseColorFactor
	if !(math.Abs(float64(c.X-0.95)) <= 0.01) || !(math.Abs(float64(c.Y-0.64)) <= 0.01) || !(math.Abs(float64(c.Z-0.54)) <= 0.01) {
		t.Fatalf("BaseColorFactor = %+v, want the specular colour", c)
	}
}

func TestSpecularGlossinessUsedOnlyIsConverted(t *testing.T) {
	doc, err := gltf.Load([]byte(specGlossDoc(`{"extensions": {"KHR_materials_pbrSpecularGlossiness": {"diffuseFactor": [0.5, 0.5, 0.5, 1], "specularFactor": [0.02, 0.02, 0.02], "glossinessFactor": 0.6}}}`, false)), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := doc.Materials[0]
	if m.ConvertedFrom == "" || !near(m.BaseColorFactor.X, 0.5*0.98/0.96) || m.MetallicFactor != 0 || !near(m.RoughnessFactor, 0.4) {
		t.Fatalf("material = %+v, want converted diffuse 0.5*0.98/0.96, metallic 0, roughness 0.4", m)
	}
}

func TestSpecularGlossinessLeavesMetallicRoughnessUnchanged(t *testing.T) {
	doc, err := gltf.Load([]byte(specGlossDoc(`{
		"pbrMetallicRoughness": {"baseColorFactor": [0.1, 0.2, 0.3, 1], "metallicFactor": 0.5, "roughnessFactor": 0.25, "baseColorTexture": {"index": 0}},
		"extensions": {"KHR_materials_pbrSpecularGlossiness": {"diffuseFactor": [1, 0, 0, 1], "diffuseTexture": {"index": 1}, "glossinessFactor": 0}}
	}, {"pbrMetallicRoughness": {"metallicFactor": 0.75}}`, false)), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := doc.Materials[0]
	if m.ConvertedFrom != "" || !near(m.BaseColorFactor.X, 0.1) || m.MetallicFactor != 0.5 || m.RoughnessFactor != 0.25 || m.BaseColorTexture.TextureIndex != 0 {
		t.Fatalf("material = %+v, want its pbrMetallicRoughness untouched", m)
	}
	if m := doc.Materials[1]; m.ConvertedFrom != "" || m.MetallicFactor != 0.75 || m.RoughnessFactor != 1 {
		t.Fatalf("plain material = %+v, want metallic 0.75 roughness 1", m)
	}
}

func TestSpecularGlossinessTextureAverageFoldsIntoFactors(t *testing.T) {
	// A dark dielectric specular (sRGB 0x0a ~ linear 0.003) with glossiness 0.5 in alpha; the default specularFactor [1, 1, 1] alone would turn the material into a mirror metal.
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{R: 10, G: 10, B: 10, A: 128})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	uri := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	src := `{
		"asset": {"version": "2.0"},
		"extensionsRequired": ["KHR_materials_pbrSpecularGlossiness"],
		"extensionsUsed": ["KHR_materials_pbrSpecularGlossiness"],
		"images": [{"uri": "` + uri + `"}],
		"textures": [{"source": 0}, {}],
		"materials": [
			{"extensions": {"KHR_materials_pbrSpecularGlossiness": {"diffuseFactor": [0.6, 0.6, 0.6, 1], "specularGlossinessTexture": {"index": 0}}}},
			{"extensions": {"KHR_materials_pbrSpecularGlossiness": {"specularFactor": [0, 0, 0], "glossinessFactor": 0.2, "specularGlossinessTexture": {"index": 1}}}}
		]
	}`
	doc, err := gltf.Load([]byte(src), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	m := doc.Materials[0]
	if m.MetallicFactor != 0 || !(math.Abs(float64(m.RoughnessFactor)-(1-128.0/255)) <= 1e-3) || !near(m.BaseColorFactor.X, 0.6*(1-0.003035)/0.96) {
		t.Fatalf("textured material = %+v, want metallic 0, roughness ~0.498, base ~0.623", m)
	}
	if m.MetallicRoughnessTexture != nil {
		t.Fatalf("MetallicRoughnessTexture = %+v, want nil", m.MetallicRoughnessTexture)
	}
	// A texture without an image source cannot be averaged, so the factors stand alone.
	if m := doc.Materials[1]; !near(m.RoughnessFactor, 0.8) {
		t.Fatalf("sourceless texture material roughness = %v, want 0.8", m.RoughnessFactor)
	}
}

func TestSpecularGlossinessRejectsInvalidFactors(t *testing.T) {
	for _, tc := range []struct{ ext, want string }{
		{`{"glossinessFactor": 2}`, "glossinessFactor"},
		{`{"diffuseFactor": [1, 1, 1]}`, "diffuseFactor"},
		{`{"specularFactor": [1, -1, 1]}`, "specularFactor[1]"},
		{`{"diffuseTexture": {"index": 9}}`, "diffuseTexture"},
		{`[]`, "JSON object"},
	} {
		_, err := gltf.Load([]byte(specGlossDoc(`{"extensions": {"KHR_materials_pbrSpecularGlossiness": `+tc.ext+`}}`, true)), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want mention of %q", tc.ext, err, tc.want)
		}
	}
}

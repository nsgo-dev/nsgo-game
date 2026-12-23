package resource_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestShaderMaterialRoundTrip(t *testing.T) {
	data := []byte(`type: material
version: 1
shader: shaders/water.wgsl
params:
  float:
    timeScale: 2
  vec4:
    tint: [1, 0.5, 0.2, 1]
  color:
    foam: '#ffffff'
  texture:
    noise: textures/noise.png
`)
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Shader != "shaders/water.wgsl" || m.Params.Scalars["timeScale"] != 2 {
		t.Fatalf("decoded %#v", m)
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resource.Parse(out); err != nil {
		t.Fatal(err)
	}
}
func TestShaderMaterialValidation(t *testing.T) {
	bad := []byte("type: material\nversion: 1\nshader: shaders/water.txt\n")
	if _, err := resource.Parse(bad); err == nil {
		t.Fatal("expected shader extension error")
	}
	bad = []byte("type: material\nversion: 1\nshader: shaders/water.wgsl\ntexture: textures/a.png\n")
	if _, err := resource.Parse(bad); err == nil {
		t.Fatal("expected mixed material fields error")
	}
	bad = []byte("type: material\nversion: 1\nshader: shaders/water.wgsl\nparams:\n  texture:\n    noise: ../noise.png\n")
	if _, err := resource.Parse(bad); err == nil {
		t.Fatal("expected invalid parameter texture")
	}
}

func TestShaderMaterialRefusesMixedAndInvalidParams(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"normal map with shader", "normalMap:\n  texture: textures/n.png\n", "normalMap"},
		{"orm map with shader", "ormMap: textures/orm.png\n", "ormMap"},
		{"transmission with shader", "transmission: 0.5\n", "transmission"},
		{"ior with shader", "ior: 1.5\n", "ior"},
		{"emissive with shader", "emissive: '#ff0000'\n", "emissive"},
		{"emissive strength with shader", "emissiveStrength: 2\n", "emissiveStrength"},
		{"shading with shader", "shading: toon\n", "shading"},
		{"toon with shader", "toon:\n  bands: 3\n", "toon"},
		{"name in two maps", "params:\n  float:\n    tint: 1\n  vec4:\n    tint: [1, 1, 1, 1]\n", "params.vec4.tint"},
		{"non-finite float", "params:\n  float:\n    speed: .nan\n", "params.float.speed"},
		{"non-finite vector", "params:\n  vec2:\n    flow: [1, .inf]\n", "params.vec2.flow"},
		{"bad color", "params:\n  color:\n    foam: notacolor\n", "params.color.foam"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("type: material\nversion: 1\nshader: shaders/water.wgsl\n" + tc.extra)
			_, err := resource.Parse(data)
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
	data := []byte("type: material\nversion: 1\nparams:\n  float:\n    speed: 1\n")
	var le *loaderr.Error
	if _, err := resource.Parse(data); !errors.As(err, &le) || le.Field != "params" {
		t.Fatalf("params without shader: error = %v, want a *loaderr.Error for field params", err)
	}
}

func TestShaderMaterialEncodeIsStable(t *testing.T) {
	data := []byte("type: material\nversion: 1\nshader: shaders/water.wgsl\nparams:\n  float:\n    b: 2\n    a: 1\n    c: 3\n  texture:\n    noise: textures/noise.png\n    foam: textures/foam.png\n")
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	first, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	again, err := resource.ParseAs[*resource.Material](first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resource.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("encode is not stable:\n%s\n---\n%s", first, second)
	}
	if a, b, c := bytes.Index(first, []byte("a: 1")), bytes.Index(first, []byte("b: 2")), bytes.Index(first, []byte("c: 3")); a < 0 || a > b || b > c {
		t.Fatalf("float params not in sorted key order:\n%s", first)
	}
}

func TestShaderMaterialTexturePrecision(t *testing.T) {
	data := []byte(`type: material
version: 1
shader: shaders/vat.wgsl
params:
  texture:
    positions: textures/vat.exr
    height: textures/height.png
    albedo: textures/albedo.png
  texturePrecision:
    positions: float
    height: half
`)
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Params.TexturePrecision["positions"] != resource.TexturePrecisionFloat || m.Params.TexturePrecision["height"] != resource.TexturePrecisionHalf || len(m.Params.TexturePrecision) != 2 {
		t.Fatalf("TexturePrecision = %v", m.Params.TexturePrecision)
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("  texturePrecision:\n    height: half\n    positions: float\n")) {
		t.Fatalf("encoded texturePrecision not in sorted key order:\n%s", out)
	}
	again, err := resource.ParseAs[*resource.Material](out)
	if err != nil {
		t.Fatal(err)
	}
	if again2, err := resource.Encode(again); err != nil || !bytes.Equal(out, again2) {
		t.Fatalf("round trip changed the file (%v):\n%s\n---\n%s", err, out, again2)
	}
	clone := resource.Clone(m)
	clone.Params.TexturePrecision["height"] = resource.TexturePrecisionFloat
	if m.Params.TexturePrecision["height"] != resource.TexturePrecisionHalf {
		t.Fatal("Clone shares the TexturePrecision map")
	}

	for _, tc := range []struct{ name, params, field string }{
		{"names no texture", "  texture:\n    a: textures/a.png\n  texturePrecision:\n    b: float\n", "params.texturePrecision.b"},
		{"unknown precision", "  texture:\n    a: textures/a.png\n  texturePrecision:\n    a: double\n", "params.texturePrecision.a"},
		{"names a float uniform", "  float:\n    a: 1\n  texturePrecision:\n    a: half\n", "params.texturePrecision.a"},
		{"srgb texture", "  texture:\n    a: {path: textures/a.png, colorSpace: srgb}\n  texturePrecision:\n    a: half\n", "params.texturePrecision.a"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\nshader: shaders/vat.wgsl\nparams:\n" + tc.params))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
}

// TestShaderTextureColorSpace checks params.texture's two forms: a path alone, and a path/colorSpace mapping, which decode to ShaderTexture and encode back to the same form, a mapping without a color space being written as its path.
func TestShaderTextureColorSpace(t *testing.T) {
	data := []byte("type: material\nversion: 1\nshader: shaders/team.wgsl\nparams:\n  texture:\n    albedo:\n      path: textures/albedo.png\n      colorSpace: srgb\n    data:\n      path: textures/data.png\n    mask:\n      path: textures/mask.png\n      colorSpace: linear\n    noise: textures/noise.png\n")
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]resource.ShaderTexture{
		"albedo": {Path: "textures/albedo.png", ColorSpace: resource.TextureColorSpaceSRGB},
		"data":   {Path: "textures/data.png"},
		"mask":   {Path: "textures/mask.png", ColorSpace: resource.TextureColorSpaceLinear},
		"noise":  {Path: "textures/noise.png"},
	}
	for name, w := range want {
		if got := m.Params.Textures[name]; got != w {
			t.Errorf("params.texture.%s = %+v, want %+v", name, got, w)
		}
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"    albedo:\n      path: textures/albedo.png\n      colorSpace: srgb\n", "    data: textures/data.png\n", "    mask:\n      path: textures/mask.png\n      colorSpace: linear\n", "    noise: textures/noise.png\n"} {
		if !bytes.Contains(out, []byte(line)) {
			t.Errorf("Encode output lacks %q:\n%s", line, out)
		}
	}
	again, err := resource.ParseAs[*resource.Material](out)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := resource.Encode(again); err != nil || !bytes.Equal(out, second) {
		t.Fatalf("encode is not stable (%v):\n%s\n---\n%s", err, out, second)
	}
}

func TestShaderTextureRefusesInvalidForms(t *testing.T) {
	for _, tc := range []struct{ name, texture string }{
		{"unknown color space", "{path: textures/a.png, colorSpace: rec2020}"},
		{"unknown key", "{path: textures/a.png, srgb: true}"},
		{"missing path", "{colorSpace: srgb}"},
		{"duplicate key", "{path: textures/a.png, path: textures/b.png}"},
		{"sequence", "[textures/a.png]"},
		{"path outside the project", "{path: ../a.png, colorSpace: srgb}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("type: material\nversion: 1\nshader: shaders/water.wgsl\nparams:\n  texture:\n    albedo: " + tc.texture + "\n")
			if _, err := resource.Parse(data); err == nil {
				t.Fatalf("Parse accepted params.texture.albedo: %s", tc.texture)
			}
		})
	}
}

func TestCloneMaterialDeepCopiesVertexInputs(t *testing.T) {
	orig := &resource.Material{
		Header:       resource.NewHeader(resource.KindMaterial),
		Shader:       "shaders/sway.wgsl",
		VertexInputs: []string{"uv1", "color0"},
	}
	cp := resource.Clone(orig)
	cp.VertexInputs[0] = "joints0"
	if want := []string{"uv1", "color0"}; !slices.Equal(orig.VertexInputs, want) {
		t.Fatalf("editing the clone's VertexInputs changed the original to %q, want %q", orig.VertexInputs, want)
	}
}

func TestShaderMaterialVertexInputs(t *testing.T) {
	data := []byte("type: material\nversion: 1\nshader: shaders/sway.wgsl\nvertexInputs:\n  - uv1\n  - color0\n  - joints0\n  - weights0\n  - custom:_WIND\n")
	m, err := resource.ParseAs[*resource.Material](data)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"uv1", "color0", "joints0", "weights0", "custom:_WIND"}; !slices.Equal(m.VertexInputs, want) {
		t.Fatalf("VertexInputs = %q, want %q", m.VertexInputs, want)
	}
	out, err := resource.Encode(m)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("vertexInputs:\n  - uv1\n")) {
		t.Fatalf("encoded material lost vertexInputs:\n%s", out)
	}
	back, err := resource.ParseAs[*resource.Material](out)
	if err != nil || !slices.Equal(back.VertexInputs, m.VertexInputs) {
		t.Fatalf("round trip = %v, %v", back, err)
	}

	for _, tc := range []struct{ name, doc, field string }{
		{"without shader", "vertexInputs: [uv1]\n", "vertexInputs"},
		{"kage shader", "shader: shaders/sway.kage\nvertexInputs: [uv1]\n", "vertexInputs"},
		{"unknown input", "shader: shaders/sway.wgsl\nvertexInputs: [uv1, tangent]\n", "vertexInputs[1]"},
		{"custom without underscore", "shader: shaders/sway.wgsl\nvertexInputs: ['custom:WIND']\n", "vertexInputs[0]"},
		{"custom bad rune", "shader: shaders/sway.wgsl\nvertexInputs: ['custom:_W-1']\n", "vertexInputs[0]"},
		{"repeated", "shader: shaders/sway.wgsl\nvertexInputs: [color0, color0]\n", "vertexInputs[1]"},
		{"too many", "shader: shaders/sway.wgsl\nvertexInputs: [uv1, color0, joints0, weights0, 'custom:_A', 'custom:_B', 'custom:_C', 'custom:_D', 'custom:_E']\n", "vertexInputs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.doc))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want a *loaderr.Error for field %s", err, tc.field)
			}
		})
	}
}

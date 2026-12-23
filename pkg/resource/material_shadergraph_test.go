package resource_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestMaterialShaderGraphRoundTripAndValidation(t *testing.T) {
	const raw = `type: material
version: 1
name: SnowNode
shaderGraph: materials/snow.shadergraph.yaml
params:
  float:
    height: 0.35
  vec2:
    uvScale: [2, 3]
  vec3:
    rockColor: [0.2, 0.15, 0.1]
  vec4:
    extra: [1, 2, 3, 4]
  color:
    tint: "#336699"
  bool:
    enableSnow: true
  texture:
    albedoTex:
      path: textures/rock.png
      colorSpace: srgb
    dataTex: textures/height.png
  texturePrecision:
    dataTex: half
`
	res, err := resource.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	mat, ok := res.(*resource.Material)
	if !ok {
		t.Fatalf("got %T, want *resource.Material", res)
	}
	if mat.ShaderGraph != "materials/snow.shadergraph.yaml" {
		t.Fatalf("ShaderGraph = %q", mat.ShaderGraph)
	}
	if !mat.Params.Bools["enableSnow"] {
		t.Fatalf("Params.Bools[enableSnow] = false, want true")
	}
	cloned := resource.Clone(mat)
	cloned.Params.Bools["enableSnow"] = false
	if !mat.Params.Bools["enableSnow"] {
		t.Fatal("Clone mutated original Params.Bools")
	}

	encoded, err := resource.Encode(mat)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	res2, err := resource.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	encoded2, err := resource.Encode(res2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(encoded) != string(encoded2) {
		t.Fatalf("round-trip not deterministic:\n%s\n---\n%s", encoded, encoded2)
	}

	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "both_shader_and_shaderGraph",
			yaml: "type: material\nversion: 1\nshader: shaders/a.wgsl\nshaderGraph: materials/a.shadergraph.yaml\n",
			want: "cannot both be set",
		},
		{
			name: "bad_shaderGraph_extension",
			yaml: "type: material\nversion: 1\nshaderGraph: materials/a.yaml\n",
			want: "shaderGraph",
		},
		{
			name: "shaderGraph_with_pbr_field",
			yaml: "type: material\nversion: 1\nshaderGraph: materials/a.shadergraph.yaml\nroughness: 0.4\n",
			want: "roughness",
		},
		{
			name: "bool_param_on_wgsl_shader",
			yaml: "type: material\nversion: 1\nshader: shaders/a.wgsl\nparams:\n  bool:\n    flag: true\n",
			want: "params.bool",
		},
		{
			name: "params_without_shader_or_shaderGraph",
			yaml: "type: material\nversion: 1\nparams:\n  bool:\n    flag: true\n",
			want: "params",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

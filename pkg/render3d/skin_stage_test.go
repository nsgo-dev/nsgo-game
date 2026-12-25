package render3d

import (
	"strings"
	"testing"
)

const skinStageSrc = `struct VIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) n: vec3<f32>,
	@location(1) uv: vec2<f32>,
}
@vertex
fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	out.pos = vec4<f32>(in.pos, 1.0);
	out.n = in.normal;
	out.uv = in.uv;
	return out;
}
@fragment
fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	return vec4<f32>(in.n, in.uv.x);
}
`

func TestSkinVertexStageWGSL(t *testing.T) {
	bones := BoneTextureWGSLAt(0, 0, 1)
	for _, keep := range []bool{false, true} {
		out, err := SkinVertexStageWGSL(skinStageSrc, "vs_main", bones, keep)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := compileCachedWGSL(out); err != nil {
			t.Fatalf("keepNormalLength %v: %v\n%s", keep, err, out)
		}
		if got := strings.Contains(out, "length(skin_in.normal)"); got != keep {
			t.Errorf("keepNormalLength %v: shader scales the normal: %v", keep, got)
		}
	}
	for name, tc := range map[string]struct{ src, entry string }{
		"no entry":      {skinStageSrc, "vs_other"},
		"shared struct": {skinStageSrc + "fn helper(in: VIn) -> f32 {\n\treturn in.pos.x;\n}\n", "vs_main"},
		"unknown field": {strings.Replace(skinStageSrc, "uv: vec2<f32>,\n}\nstruct VOut", "wind: vec2<f32>,\n}\nstruct VOut", 1), "vs_main"},
		"builtin field": {strings.Replace(skinStageSrc, "@location(2) uv: vec2<f32>", "@builtin(vertex_index) uv: u32", 1), "vs_main"},
	} {
		if _, err := SkinVertexStageWGSL(tc.src, tc.entry, bones, false); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

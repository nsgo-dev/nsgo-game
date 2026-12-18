package scenemodel

import (
	"fmt"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// litDecalShaderSizeLimit is NSGo's per-pipeline shader source limit, which every lit decal variant must stay within.
const litDecalShaderSizeLimit = 256 << 10

// TestLitDecalShaderVariantsCompile turns every lit part, normal-mapped, feature, normal-mapped feature, toon, terrain, transmissive and PBR lightmap shader into its lit decal variant and compiles it, for both light paths, both outputs and with and without vertex colors, within NSGo's shader size limit.
func TestLitDecalShaderVariantsCompile(t *testing.T) {
	check := func(name, src string, edit func(string) (string, error)) {
		t.Helper()
		if strings.Contains(src, "scene_decals") {
			t.Fatalf("%s: the shader without lit decals already calls scene_decals", name)
		}
		out, err := edit(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(out) > litDecalShaderSizeLimit {
			t.Errorf("%s: lit decal variant is %d bytes, over NSGo's %d", name, len(out), litDecalShaderSizeLimit)
		}
		if _, err := gpu.CompileWGSL(out); err != nil {
			t.Errorf("%s: lit decal variant (%d bytes) does not compile: %v", name, len(out), err)
		}
	}
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, colored := range []bool{false, true} {
				tag := fmt.Sprintf("fallback=%v linear=%v colored=%v", fallback, linear, colored)
				lit, _, _, _ := sceneShaders(ShadingLit, fallback, linear, colored)
				normal, err := applyNormalMapWGSLEdits(lit, colored)
				if err != nil {
					t.Fatal(err)
				}
				feat, _ := featureLitShader(fallback, linear, colored)
				featNormal, err := normalMappedFeaturesWGSL(feat, colored)
				if err != nil {
					t.Fatal(err)
				}
				check("lit "+tag, lit, withSceneDecalsWGSL)
				check("normal-mapped "+tag, normal, withSceneDecalsWGSL)
				check("feature "+tag, feat, withSceneDecalsWGSL)
				check("normal-mapped feature "+tag, featNormal, withSceneDecalsWGSL)
				check("toon "+tag, toonShaderWGSL(fallback, linear, colored), withSceneDecalsWGSL)
			}
			tag := fmt.Sprintf("fallback=%v linear=%v", fallback, linear)
			terrain, _ := terrainShaderWGSLFor(ShadingLit, fallback, linear)
			check("terrain "+tag, terrain, withSceneDecalsTerrainWGSL)
			check("transmissive "+tag, transmissiveShaderWGSLFor(fallback, linear), withSceneDecalsWGSL)
		}
	}
	for name, src := range map[string]string{
		"lightmap":                render3d.PBRLightmapWGSL(),
		"linear lightmap":         render3d.PBRLightmapLinearWGSL(),
		"colored lightmap":        render3d.PBRLightmapColoredWGSL(),
		"colored linear lightmap": render3d.PBRLightmapColoredLinearWGSL(),
	} {
		check(name, src, withSceneDecalsLightmapWGSL)
	}
	// The variants fade on the geometric normal: geom_n where the stage has it, n in the toon and transmissive stages.
	lit, _, _, _ := sceneShaders(ShadingLit, false, false, false)
	if out, _ := withSceneDecalsWGSL(lit); !strings.Contains(out, "scene_decals(in.world_pos, n, geom_n, base.rgb,") {
		t.Error("the lit variant does not fade on geom_n")
	}
	if out, _ := withSceneDecalsWGSL(toonShaderWGSL(false, false, false)); !strings.Contains(out, "scene_decals(in.world_pos, n, n, base.rgb,") {
		t.Error("the toon variant does not fade on n")
	}
	if out, _ := withSceneDecalsWGSL(transmissiveShaderWGSLFor(false, false)); !strings.Contains(out, "scene_decals(in.world_pos, n, n, base.rgb,") {
		t.Error("the transmissive variant does not fade on n")
	}
	if out, _ := withSceneDecalsLightmapWGSL(render3d.PBRLightmapWGSL()); !strings.Contains(out, "scene_decals(in.world_pos, n, geom_n, base_color.rgb,") {
		t.Error("the lightmap variant does not fade on geom_n")
	}
	if _, err := withSceneDecalsWGSL(unlitFragmentBodyWGSL); err == nil {
		t.Error("withSceneDecalsWGSL accepted a shader with no lit fragment stage")
	}
}

// TestPackDecalAtlas packs two textures and a missing one: each lands in its own rectangle with a one-texel border repeating its edge, and textures that do not fit are halved until they do.
func TestPackDecalAtlas(t *testing.T) {
	solid := func(w, h int, c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	red, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 128}
	atlas, rects := packDecalAtlas([]image.Image{solid(4, 2, red), nil, solid(3, 3, blue)}, 64)
	if len(rects) != 3 || !rects[1].Empty() {
		t.Fatalf("rects = %v, want an empty one for the missing texture", rects)
	}
	if rects[0].Dx() != 4 || rects[0].Dy() != 2 || rects[2].Dx() != 3 || rects[2].Dy() != 3 {
		t.Fatalf("rects = %v, want 4x2 and 3x3", rects)
	}
	if rects[0].Inset(-1).Overlaps(rects[2].Inset(-1)) {
		t.Fatalf("bordered rects %v and %v overlap", rects[0], rects[2])
	}
	for i, want := range map[int]color.NRGBA{0: red, 2: blue} {
		r := rects[i].Inset(-1)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if got := atlas.NRGBAAt(x, y); got != want {
					t.Fatalf("texture %d: atlas texel (%d, %d) = %v, want %v through its border", i, x, y, got, want)
				}
			}
		}
	}
	again, againRects := packDecalAtlas([]image.Image{solid(4, 2, red), nil, solid(3, 3, blue)}, 64)
	if string(again.Pix) != string(atlas.Pix) || fmt.Sprint(againRects) != fmt.Sprint(rects) {
		t.Fatal("packing the same textures twice gives a different atlas")
	}
	small, smallRects := packDecalAtlas([]image.Image{solid(16, 16, red)}, 8)
	if b := small.Rect; b.Dx() > 8 || b.Dy() > 8 || smallRects[0].Dx() != 4 {
		t.Fatalf("a 16x16 texture in an 8-texel atlas packs into %v at %v, want it halved twice to 4x4", b, smallRects[0])
	}
}

// customDecalTestWGSL is a minimal custom shader that calls scene_decals_draw when %s is the call.
const customDecalTestWGSL = `struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	var rgb = vec3<f32>(1.0);
%s
	return vec4<f32>(rgb, 1.0);
}
`

// TestCustomShaderDecalVariants checks which custom shaders withCustomSceneDecals changes and what they compile to: a WGSL shader that does not call scene_decals and a Kage shader that does not call the builtin sceneDecals (also ones naming it only in a comment, and a Kage shader with its own sceneDecals helper) keep their description, while one that calls it compiles with the stub, and with the decals at group 3 within NSGo's shader size limit; a Kage caller gets them as its Prelude, its source unchanged.
func TestCustomShaderDecalVariants(t *testing.T) {
	desc := func(cs *CustomShader) render3d.CustomShaderDesc {
		m := &Material{Shader: cs}
		return customShaderDescFromMaterial("t", m, &compileCheckBindGroupLayout, &compileCheckBindGroupLayout, gpu.FrontCCW, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1, false)
	}
	for name, cs := range map[string]*CustomShader{
		"plain":        {Language: render3d.ShaderWGSL, Source: fmt.Sprintf(customDecalTestWGSL, "")},
		"comment":      {Language: render3d.ShaderWGSL, Source: fmt.Sprintf(customDecalTestWGSL, "\t// rgb = scene_decals_draw(in.world_pos, n, rgb, pbr_draw.visibility).rgb;")},
		"kage":         {Language: render3d.ShaderKage, Source: "package main\n\nfunc Surface(uv vec2, normal vec3, worldPos vec3) vec4 {\n\treturn scene_decals(worldPos)\n}\n"},
		"kage comment": {Language: render3d.ShaderKage, Source: "package main\n\nfunc Surface(uv vec2, normal vec3, worldPos vec3) vec4 {\n\t// rgb := sceneDecals(worldPos, normal, vec3(1.0)).rgb\n\treturn vec4(1.0)\n}\n"},
		"kage helper":  {Language: render3d.ShaderKage, Source: "package main\n\nfunc sceneDecals(p vec3, n vec3, rgb vec3) vec3 {\n\treturn rgb\n}\n\nfunc Surface(uv vec2, normal vec3, worldPos vec3) vec4 {\n\treturn vec4(sceneDecals(worldPos, normal, vec3(1.0)), 1.0)\n}\n"},
	} {
		want := desc(cs)
		for _, layout := range []*gpu.BindGroupLayout{nil, &compileCheckBindGroupLayout} {
			got := want
			if n := withCustomSceneDecals(&got, cs, layout); n != 0 || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: withCustomSceneDecals changed the description (%d lines)", name, n)
			}
		}
	}
	for _, cs := range []*CustomShader{
		{Language: render3d.ShaderWGSL, Source: fmt.Sprintf(customDecalTestWGSL, "\trgb = scene_decals_draw(in.world_pos, vec3<f32>(0.0, 1.0, 0.0), rgb, pbr_draw.visibility).rgb;")},
		{Language: render3d.ShaderKage, Source: "package main\n\nfunc Surface(uv vec2, normal vec3, worldPos vec3) vec4 {\n\treturn vec4(sceneDecals(worldPos, vec3(0.0, 1.0, 0.0), vec3(1.0)).rgb, 1.0)\n}\n"},
	} {
		for _, lit := range []bool{false, true} {
			d := desc(cs)
			var layout *gpu.BindGroupLayout
			if lit {
				layout = &compileCheckBindGroupLayout
			}
			n := withCustomSceneDecals(&d, cs, layout)
			if (d.ExtraLayout != nil) != lit {
				t.Fatalf("%s lit=%v: ExtraLayout %v", cs.Language, lit, d.ExtraLayout)
			}
			if cs.Language == render3d.ShaderKage {
				if n != 0 || d.Source != cs.Source || d.Prelude == "" {
					t.Fatalf("%s lit=%v: withCustomSceneDecals prepended %d lines, Prelude %d bytes", cs.Language, lit, n, len(d.Prelude))
				}
			} else if n == 0 || !strings.HasSuffix(d.Source, cs.Source) || d.Prelude != "" {
				t.Fatalf("%s lit=%v: withCustomSceneDecals prepended %d lines", cs.Language, lit, n)
			}
			src, err := render3d.CustomShaderWGSL(d)
			if err != nil {
				t.Fatalf("%s lit=%v: %v", cs.Language, lit, err)
			}
			if len(src) > litDecalShaderSizeLimit {
				t.Errorf("%s lit=%v: shader is %d bytes, over NSGo's %d", cs.Language, lit, len(src), litDecalShaderSizeLimit)
			}
			if _, err := gpu.CompileWGSL(src); err != nil {
				t.Errorf("%s lit=%v: shader does not compile: %v", cs.Language, lit, err)
			}
			if got := strings.Contains(src, "@group(3) @binding(0) var<uniform> scene_env"); got != lit {
				t.Errorf("%s lit=%v: shader binds the decals at group 3: %v", cs.Language, lit, got)
			}
		}
	}
}

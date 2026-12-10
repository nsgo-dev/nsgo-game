package scenemodel_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// customDecalShaderWGSL is a custom WGSL receiver that does its own lighting: a sun of intensity material.sun straight down, with the half of the ground at z < 0, the top of litDecalCamera's image, in its own shadow. %s is its base color before lighting: base without lit decals, or the decal surface's color when it calls scene_decals_draw.
const customDecalShaderWGSL = `struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
	@location(1) world_normal: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	out.world_normal = normalize((pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz);
	return out;
}

fn to_linear(c: vec3<f32>) -> vec3<f32> {
	return select(pow((c + vec3<f32>(0.055)) / 1.055, vec3<f32>(2.4)), c / 12.92, c <= vec3<f32>(0.04045));
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let base = to_linear(material.tint.rgb);
	var n = normalize(in.world_normal);
%s
	let shadow = select(1.0, 0.05, in.world_pos.z < 0.0);
	return vec4<f32>(rgb * max(dot(n, vec3<f32>(0.0, 1.0, 0.0)), 0.0) * material.sun * shadow, 1.0);
}
`

const (
	// customDecalCallWGSL applies the decals before the shader's lighting.
	customDecalCallWGSL = "\tlet sd = scene_decals_draw(in.world_pos, n, base, pbr_draw.visibility);\n\tn = sd.n;\n\tlet rgb = sd.rgb;"
	// customDecalNoCallWGSL lights the base color, mentioning scene_decals only in a comment.
	customDecalNoCallWGSL = "\t// Does not call scene_decals.\n\tlet rgb = base;"
)

// customDecalAssets adds to litDecalAssets the custom receiver shaders, shaders/decals.wgsl calling scene_decals_draw and shaders/plain.wgsl not calling it, and for each a material of every tint and sun intensity the tests use, named materials/<shader>-<white|red>-<sun>.material.yaml.
func customDecalAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	assets := litDecalAssets(t)
	for shader, body := range map[string]string{"decals": customDecalCallWGSL, "plain": customDecalNoCallWGSL} {
		assets["shaders/"+shader+".wgsl"] = &fstest.MapFile{Data: fmt.Appendf(nil, customDecalShaderWGSL, body)}
		for tint, c := range map[string]string{"white": "#ffffff", "red": litDecalTint} {
			for _, sun := range []int{0, 1} {
				assets[fmt.Sprintf("materials/%s-%s-%d.material.yaml", shader, tint, sun)] = &fstest.MapFile{Data: fmt.Appendf(nil, "type: material\nversion: 1\nshader: shaders/%s.wgsl\nparams:\n  color:\n    tint: '%s'\n  float:\n    sun: %d\n", shader, c, sun)}
			}
		}
	}
	return assets
}

// customDecalReceiver is litDecalDoc's receiver field for the ground drawn with material.
func customDecalReceiver(material string) string {
	return "\n        material: materials/" + material + ".material.yaml"
}

// TestLitDecalOnCustomShaderReceiver puts a 2x2 decal on a ground whose custom shader calls scene_decals_draw and lights itself, half in its own shadow: with its sun off the decal is black, and in and out of the shadow it matches the same ground with the decal's color as its base color within 3 per channel, far darker in the shadow, on the storage-buffer and the fallback device.
func TestLitDecalOnCustomShaderReceiver(t *testing.T) {
	assets := customDecalAssets(t)
	const x, shadowY, litY = litDecalSize / 2, 17, 31
	for _, prof := range aovProfiles {
		dark := renderLitDecal(t, litDecalDoc(t, 1, false, customDecalReceiver("decals-white-0"), "-", 2), assets, scenemodel.ShadingLit, prof.storage)
		if p := dark.RGBAAt(x, x); p.R > 2 || p.G > 2 || p.B > 2 {
			t.Errorf("%s: decal on a custom receiver with its sun off is %v, want black", prof.name, p)
		}
		img := renderLitDecal(t, litDecalDoc(t, 1, false, customDecalReceiver("decals-white-1"), "-", 2), assets, scenemodel.ShadingLit, prof.storage)
		ref := renderLitDecal(t, litDecalDoc(t, 1, false, customDecalReceiver("decals-red-1"), "", 2), assets, scenemodel.ShadingLit, prof.storage)
		for _, y := range []int{shadowY, litY} {
			if d := litDecalChannelDiff(img, ref, x, y, 1); d > 3 {
				t.Errorf("%s: decal at row %d is %v, the custom receiver of the decal's color %v: they differ by %d", prof.name, y, img.RGBAAt(x, y), ref.RGBAAt(x, y), d)
			}
		}
		if in, out := img.RGBAAt(x, shadowY), img.RGBAAt(x, litY); int(in.R)*4 > int(out.R) || out.R < 100 || int(out.R) < 2*int(out.G) {
			t.Errorf("%s: decal on a custom receiver is %v in its shadow and %v out of it, want lit red far darker in the shadow", prof.name, in, out)
		}
	}
}

// TestCustomShaderDecalsOffMatchPlain checks the shadings and renderers in which a custom shader that calls scene_decals_draw takes no decals: on a renderer without lit decals (no decal, or only an unlit one) and in ShadingUnlit after a ShadingLit frame has uploaded the decals, it draws exactly as the same shader without the call, the overlay drawing the decals as it does on that shader. The decal is half transparent, so the overlay does not hide a decal the shader applied too.
func TestCustomShaderDecalsOffMatchPlain(t *testing.T) {
	assets := customDecalAssets(t)
	half := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(half.Pix); i += 4 {
		half.Pix[i], half.Pix[i+1], half.Pix[i+2], half.Pix[i+3] = decalRed.R, decalRed.G, decalRed.B, 128
	}
	var b bytes.Buffer
	if err := png.Encode(&b, half); err != nil {
		t.Fatal(err)
	}
	assets["fx/scorch.png"] = &fstest.MapFile{Data: b.Bytes()}
	for _, prof := range aovProfiles {
		for _, tc := range []struct {
			name    string
			decal   string
			shading scenemodel.Shading
		}{
			{"no decal", "", scenemodel.ShadingLit},
			{"unlit decal", ", unlit: true", scenemodel.ShadingLit},
			{"ShadingUnlit", "-", scenemodel.ShadingUnlit},
		} {
			calls := renderLitDecalFrames(t, litDecalDoc(t, 1, false, customDecalReceiver("decals-white-1"), tc.decal, 2), assets, scenemodel.BuildOptions{}, prof.storage, scenemodel.ShadingLit, tc.shading)
			plain := renderLitDecalFrames(t, litDecalDoc(t, 1, false, customDecalReceiver("plain-white-1"), tc.decal, 2), assets, scenemodel.BuildOptions{}, prof.storage, scenemodel.ShadingLit, tc.shading)
			if !bytes.Equal(calls.Pix, plain.Pix) {
				t.Errorf("%s %s: the shader calling scene_decals_draw draws differently from the one without the call", prof.name, tc.name)
			}
		}
	}
}

// TestLitDecalOverlayOnPlainCustomShader checks that a custom shader that does not call scene_decals still receives a lit decal through the unlit overlay: with its sun off the decal keeps its texture's color.
func TestLitDecalOverlayOnPlainCustomShader(t *testing.T) {
	img := renderLitDecal(t, litDecalDoc(t, 1, false, customDecalReceiver("plain-white-0"), "-", 2), customDecalAssets(t), scenemodel.ShadingLit, true)
	if p := img.RGBAAt(litDecalSize/2, litDecalSize/2); p.R != decalRed.R || p.G != decalRed.G || p.B != decalRed.B {
		t.Fatalf("decal on a custom receiver without scene_decals is %v, want the overlay's %v", p, decalRed)
	}
}

// TestCustomShaderDecalsErrorLine checks that a compile error in a shader that calls scene_decals_draw reports the line of the shader's own source, not of the decal declarations placed before it.
func TestCustomShaderDecalsErrorLine(t *testing.T) {
	assets := customDecalAssets(t)
	src := fmt.Sprintf(customDecalShaderWGSL, customDecalCallWGSL+"\n\tlet broken = undefined_name;")
	assets["shaders/decals.wgsl"] = &fstest.MapFile{Data: []byte(src)}
	want := 1 + strings.Count(src[:strings.Index(src, "undefined_name")], "\n")
	_, err := scenemodel.BuildWith(litDecalDoc(t, 1, false, customDecalReceiver("decals-white-1"), "-", 2), scene3d.NewScene().Root(), scenemodel.NewAssets(assets), scenemodel.BuildOptions{})
	var ce *render3d.CustomMaterialError
	if !errors.As(err, &ce) {
		t.Fatalf("BuildWith error = %v, want a *render3d.CustomMaterialError", err)
	}
	if ce.Line != want {
		t.Fatalf("error %v is at line %d, want %d", err, ce.Line, want)
	}
}

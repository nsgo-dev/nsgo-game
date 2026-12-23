package scenemodel_test

import (
	"errors"
	"image"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

// paramsWGSLShader draws flat material.tint * material.gain, with the time the scene was sought to (frame.time) in blue when material.animate is 1.
const paramsWGSLShader = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return camera.view_proj * pbr_draw.model * vec4<f32>(pos, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	let rgb = material.tint.rgb * material.gain;
	return vec4<f32>(mix(rgb, vec3<f32>(0.0, 0.0, fract(frame.time)), material.animate), 1.0);
}
`

const paramsKageShader = `package main

var tint vec4
var gain float
var animate float

func Surface(uv vec2) vec4 {
	rgb := tint.rgb * gain
	return vec4(mix(rgb, vec3(0, 0, fract(frame.time)), animate), 1)
}
`

func shaderParamsAssets(shader, ext string) *scenemodel.Assets {
	return scenemodel.NewAssets(fstest.MapFS{
		"shaders/flat." + ext: {Data: []byte(shader)},
		"materials/flat.material.yaml": {Data: []byte(`type: material
version: 1
name: Flat
shader: shaders/flat.` + ext + `
params:
  color:
    tint: '#ffffff'
  float:
    gain: 1
    animate: 0
`)},
	})
}

// shaderParamsScene places two boxes that share materials/flat.material.yaml, left and right of the camera, with left's and right's YAML lines added to their objects.
func shaderParamsScene(t *testing.T, left, right string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Params
layers:
  - name: level
    objects:
      - id: cam
        posZ: 4
        camera:
          current: true
      - id: left
        x: -0.8
        mesh: box
        material: materials/flat.material.yaml
` + left + `
      - id: right
        x: 0.8
        mesh: box
        material: materials/flat.material.yaml
` + right + `
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

// halfColor returns the most frequent color of the drawn pixels (alpha above 0) in the left or right half of img, the flat color a box's faces draw in, or zeros when fewer than 40 pixels were drawn there.
func halfColor(img *image.RGBA, right bool) (r, g, b float64) {
	bounds := img.Bounds()
	x0, x1 := bounds.Min.X, bounds.Min.X+bounds.Dx()/2
	if right {
		x0, x1 = x1, bounds.Max.X
	}
	counts := make(map[[3]uint8]int)
	n := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := x0; x < x1; x++ {
			if p := img.RGBAAt(x, y); p.A > 0 {
				counts[[3]uint8{p.R, p.G, p.B}]++
				n++
			}
		}
	}
	if n < 40 {
		return 0, 0, 0
	}
	var best [3]uint8
	for c, k := range counts {
		if k > counts[best] || (k == counts[best] && string(c[:]) < string(best[:])) {
			best = c
		}
	}
	return float64(best[0]), float64(best[1]), float64(best[2])
}

func nearChannel(got, want float64) bool { return got > want-8 && got < want+8 }

func TestShaderParamsPerObjectValuesShareOneMaterial(t *testing.T) {
	for _, lang := range []struct{ name, shader, ext string }{{"wgsl", paramsWGSLShader, "wgsl"}, {"kage", paramsKageShader, "kage"}} {
		t.Run(lang.name, func(t *testing.T) {
			doc := shaderParamsScene(t, `        shaderParams:
          color:
            tint: '#ff0000'`, `        shaderParams:
          color:
            tint: '#00ff00'
          float:
            gain: 0.5`)
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), shaderParamsAssets(lang.shader, lang.ext))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if built.Materials != 1 {
				t.Fatalf("Built.Materials = %d, want the two objects to share one material", built.Materials)
			}
			ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 96, Height: 64, TransparentBackground: true})
			if err != nil {
				t.Fatalf("NewImageRenderer: %v", err)
			}
			defer ir.Close()
			img, err := ir.RenderSceneCamera()
			if err != nil {
				t.Fatalf("RenderSceneCamera: %v", err)
			}
			if r, g, b := halfColor(img, false); !nearChannel(r, 255) || !nearChannel(g, 0) || !nearChannel(b, 0) {
				t.Fatalf("left box = (%.0f, %.0f, %.0f), want its own red tint", r, g, b)
			}
			if r, g, b := halfColor(img, true); !nearChannel(r, 0) || !nearChannel(g, 128) || !nearChannel(b, 0) {
				t.Fatalf("right box = (%.0f, %.0f, %.0f), want its own green tint at half gain", r, g, b)
			}

			// Game code changes one object's value at run time; the next frame draws it, and the other object keeps its own.
			if err := built.SetShaderParam("left", "tint", core.RGB(0x0000ff)); err != nil {
				t.Fatalf("SetShaderParam: %v", err)
			}
			if err := built.SetShaderParam("right", "gain", nil); err != nil {
				t.Fatalf("SetShaderParam nil: %v", err)
			}
			img, err = ir.RenderSceneCamera()
			if err != nil {
				t.Fatalf("RenderSceneCamera: %v", err)
			}
			if r, g, b := halfColor(img, false); !nearChannel(r, 0) || !nearChannel(g, 0) || !nearChannel(b, 255) {
				t.Fatalf("left box after SetShaderParam = (%.0f, %.0f, %.0f), want blue", r, g, b)
			}
			if r, g, b := halfColor(img, true); !nearChannel(r, 0) || !nearChannel(g, 255) || !nearChannel(b, 0) {
				t.Fatalf("right box after clearing gain = (%.0f, %.0f, %.0f), want green at the material's gain", r, g, b)
			}

			// Clearing every value of an object draws it with the material's values again.
			if err := built.SetShaderParam("left", "tint", nil); err != nil {
				t.Fatalf("SetShaderParam nil: %v", err)
			}
			if built.Objects["left"].UserData.(*sceneformat.ObjectDoc).ShaderParams != nil {
				t.Fatal("clearing the last value left an empty shaderParams")
			}
			img, err = ir.RenderSceneCamera()
			if err != nil {
				t.Fatalf("RenderSceneCamera: %v", err)
			}
			if r, g, b := halfColor(img, false); !nearChannel(r, 255) || !nearChannel(g, 255) || !nearChannel(b, 255) {
				t.Fatalf("left box without values = (%.0f, %.0f, %.0f), want the material's white", r, g, b)
			}
		})
	}
}

func TestShaderParamsFrameTimeFollowsSeekTime(t *testing.T) {
	for _, lang := range []struct{ name, shader, ext string }{{"wgsl", paramsWGSLShader, "wgsl"}, {"kage", paramsKageShader, "kage"}} {
		t.Run(lang.name, func(t *testing.T) {
			doc := shaderParamsScene(t, `        shaderParams:
          float:
            animate: 1`, `        shaderParams:
          float:
            animate: 1`)
			assets := shaderParamsAssets(lang.shader, lang.ext)
			render := func(at time.Duration) *image.RGBA {
				t.Helper()
				img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 64, Time: at, TransparentBackground: true})
				if err != nil {
					t.Fatalf("RenderImage at %v: %v", at, err)
				}
				return img
			}
			if _, _, b := halfColor(render(1250*time.Millisecond), false); !nearChannel(b, 64) {
				t.Fatalf("blue at 1.25s = %.0f, want fract(frame.time) = 0.25", b)
			}
			if _, _, b := halfColor(render(2750*time.Millisecond), true); !nearChannel(b, 191) {
				t.Fatalf("blue at 2.75s = %.0f, want fract(frame.time) = 0.75", b)
			}

			// A live renderer reads the time Built.SeekTime sets on its next frame.
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 96, Height: 64, TransparentBackground: true})
			if err != nil {
				t.Fatalf("NewImageRenderer: %v", err)
			}
			defer ir.Close()
			built.SeekTime(500 * time.Millisecond)
			img, err := ir.RenderSceneCamera()
			if err != nil {
				t.Fatalf("RenderSceneCamera: %v", err)
			}
			_, _, first := halfColor(img, false)
			built.SeekTime(900 * time.Millisecond)
			if img, err = ir.RenderSceneCamera(); err != nil {
				t.Fatalf("RenderSceneCamera: %v", err)
			}
			_, _, second := halfColor(img, false)
			if !nearChannel(first, 128) || !nearChannel(second, 230) {
				t.Fatalf("blue at 0.5s then 0.9s = %.0f then %.0f, want 128 then 230", first, second)
			}
		})
	}
}

func TestShaderParamsErrors(t *testing.T) {
	assets := shaderParamsAssets(paramsWGSLShader, "wgsl")
	cases := []struct {
		name, left, want string
		path             []string
	}{
		{"undeclared", `        shaderParams:
          float:
            missing: 1`, `no custom shader material of object "left" declares a float parameter "missing"`, []string{"layers", "0", "objects", "1", "shaderParams", "float", "missing"}},
		{"kind mismatch", `        shaderParams:
          vec4:
            tint: [1, 0, 0, 1]`, `declares a vec4 parameter "tint"`, []string{"layers", "0", "objects", "1", "shaderParams", "vec4", "tint"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := scenemodel.Build(shaderParamsScene(t, tc.left, ""), scene3d.NewScene().Root(), assets)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build: err = %v, want %q", err, tc.want)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || strings.Join(fe.Path, ".") != strings.Join(tc.path, ".") {
				t.Fatalf("Build error %v does not point at %v", err, tc.path)
			}
		})
	}

	// An object without a custom shader material declares nothing to set.
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Plain
layers:
  - name: level
    objects:
      - id: plain
        mesh: box
        shaderParams:
          float:
            gain: 1
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets); err == nil || !strings.Contains(err.Error(), `declares a float parameter "gain"`) {
		t.Fatalf("Build of shaderParams without a custom material: err = %v", err)
	}

	built, err := scenemodel.Build(shaderParamsScene(t, "", ""), scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, tc := range []struct {
		object, name string
		v            any
		unknown      bool
	}{
		{"nobody", "gain", float32(1), false},
		{"left", "missing", float32(1), true},
		{"left", "tint", math3d.Vec4{X: 1, W: 1}, true},
		{"left", "gain", "#ff0000", true},
		{"left", "gain", 1, false},
		{"left", "tint", "not a color", false},
		{"left", "tint", "currentColor", false},
		{"left", "tint", "color-mix(in srgb, currentColor 50%, red)", false},
		{"left", "tint", core.CurrentColor, false},
		{"left", "gain", float32(0) / zero(), false},
		{"left", "gain", 1e300, false},
	} {
		err := built.SetShaderParam(tc.object, tc.name, tc.v)
		if err == nil || errors.Is(err, scenemodel.ErrUnknownShaderParam) != tc.unknown {
			t.Errorf("SetShaderParam(%q, %q, %v) = %v, want an error (unknown parameter %v)", tc.object, tc.name, tc.v, err, tc.unknown)
		}
	}
	if sp := built.Objects["left"].UserData.(*sceneformat.ObjectDoc).ShaderParams; sp != nil {
		t.Fatalf("refused SetShaderParam calls wrote %+v", sp)
	}
	for _, v := range []any{float32(2), 2.0, "#123456", core.RGB(0x123456)} {
		name := "gain"
		if _, ok := v.(float32); !ok {
			if _, ok := v.(float64); !ok {
				name = "tint"
			}
		}
		if err := built.SetShaderParam("left", name, v); err != nil {
			t.Fatalf("SetShaderParam(%q, %v): %v", name, v, err)
		}
	}
	sp := built.Objects["left"].UserData.(*sceneformat.ObjectDoc).ShaderParams
	if sp.Float["gain"] != 2 || sp.Color["tint"] != "#123456ff" || len(sp.Float)+len(sp.Color) != 2 {
		t.Fatalf("shaderParams after SetShaderParam = %+v", sp)
	}
}

// zero returns 0 at run time, so 0/zero() is NaN without a constant division.
func zero() float32 { return 0 }

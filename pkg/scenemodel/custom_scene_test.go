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

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// sceneLitShaderWGSL is a custom WGSL surface lit by the scene include: its base color is params.color tint, decoded from sRGB, and its metallic and roughness params.float values. %[1]s may change the base color and normal before lighting, and %[2]s is the fragment stage's last lines, which turn the lit color rgb into the output.
const sceneLitShaderWGSL = `struct PBRDrawUniform {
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
	out.world_normal = (pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	var base = scene_srgb_to_linear(material.tint.rgb);
	var n = normalize(in.world_normal);
%[1]s	let rgb = scene_light_pbr(in.world_pos, n, base, material.metallic, material.roughness, in.clip, pbr_draw.visibility);
%[2]s}
`

// sceneLitOutputWGSL writes the lit color through scene_output.
const sceneLitOutputWGSL = "\treturn scene_output(rgb);\n"

// sceneLitSceneYAML is a sphere on a floor under a shadowing sun and a point light, with a gradient sky lighting it and exponential fog; %s is the environment's glow, empty for none, and both the sphere and the floor use materials/%[2]s.
const sceneLitSceneYAML = `version: 4
name: SceneLit
environment:
  sky:
    kind: gradient
    zenith: '#88b8ff'
    horizon: '#dce8ff'
  iblIntensity: 0.6
  tonemapping: aces
  fog:
    mode: exp
    color: '#405060'
    density: 0.04%[1]s
layers:
  - name: main
    objects:
      - id: cam
        "y": 0.8
        posZ: 3.4
        rotX: -0.15
        camera: {fov: 50, current: true}
      - id: sun
        "y": 4
        rotX: -1.0
        rotY: 0.45
        light:
          kind: directional
          intensity: 2.0
          shadows: true
      - id: lamp
        x: 0.9
        "y": 1.0
        posZ: 1.2
        light: {kind: point, color: '#ffd0a0', intensity: 4, range: 6}
      - id: floor
        scaleX: 40
        scaleZ: 40
        mesh: plane
        material: materials/%[2]s
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/%[2]s
`

const sceneLitBuiltinMaterialYAML = "type: material\nversion: 1\nname: Builtin\nbaseColor: '#c08040'\nmetallic: 0.3\nroughness: 0.6\n"

const sceneLitCustomMaterialYAML = "type: material\nversion: 1\nname: Custom\nshader: shaders/lit.wgsl\nparams:\n  color:\n    tint: '#c08040'\n  float:\n    metallic: 0.3\n    roughness: 0.6\n"

// sceneLitDoc returns sceneLitSceneYAML drawn with material, with environment.glow when glow is set.
func sceneLitDoc(t *testing.T, material string, glow bool) *sceneformat.SceneDoc {
	t.Helper()
	g := ""
	if glow {
		g = "\n  glow: {intensity: 0.8, threshold: 0.9, softKnee: 0.5, radius: 2}"
	}
	doc, err := sceneformat.Parse(fmt.Appendf(nil, sceneLitSceneYAML, g, material))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	return doc
}

// sceneLitAssets returns the built-in and custom materials of sceneLitSceneYAML, the custom shader ending in output.
func sceneLitAssets(output string) *scenemodel.Assets {
	return scenemodel.NewAssets(fstest.MapFS{
		"materials/builtin.material.yaml": {Data: []byte(sceneLitBuiltinMaterialYAML)},
		"materials/custom.material.yaml":  {Data: []byte(sceneLitCustomMaterialYAML)},
		"shaders/lit.wgsl":                {Data: fmt.Appendf(nil, sceneLitShaderWGSL, "", output)},
	})
}

const sceneLitW, sceneLitH = 96, 72

// renderSceneLit draws built from its active camera in shading through RecordScene into a target of format on a software GPU, with or without storage buffers, and returns the target's bytes. Only an RGBA8 target can go without storage buffers, since NSGo's software renderer takes either a color format or device features.
func renderSceneLit(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading, storage bool, format gpu.TextureFormat) *image.RGBA {
	t.Helper()
	var sr *gpu.SoftwareRenderer
	if storage {
		sr = gpu.NewSoftwareRendererFromConfig(sceneLitW, sceneLitH, gpu.SoftwareRendererConfig{ColorFormat: format, DepthFormat: gpu.FormatDepth24Plus})
	} else {
		if format != gpu.FormatRGBA8Unorm {
			t.Fatalf("renderSceneLit: a device without storage buffers draws into RGBA8 only, not %v", format)
		}
		probe := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
		features := probe.Device().Features()
		probe.Close()
		features.StorageBuffers, features.StorageTextures, features.Compute = false, false, false
		sr = gpu.NewSoftwareRendererFromConfig(sceneLitW, sceneLitH, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: new(features)})
	}
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "scene-lit", ColorFormat: format, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(sceneLitW, sceneLitH)
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading(%s): %v", shading, err)
	}
	cam, ok := built.ActiveCamera(float32(sceneLitW) / sceneLitH)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "scene-lit",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x000000)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// TestCustomShaderSceneLightMatchesBuiltin checks that a custom WGSL material lighting itself with scene_light_pbr and writing through scene_output draws a sphere and floor under a shadowing sun, a point light, sky light and fog within 2 per channel of the built-in PBR material with the same base color, metallic and roughness: on the storage-buffer and the fallback device, with and without environment.glow (whose lit parts draw into a linear HDR target), and in ShadingUnlit.
func TestCustomShaderSceneLightMatchesBuiltin(t *testing.T) {
	assets := sceneLitAssets(sceneLitOutputWGSL)
	for _, prof := range aovProfiles {
		for _, glow := range []bool{false, true} {
			for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
				name := fmt.Sprintf("%s/glow=%v/%s", prof.name, glow, shading)
				t.Run(name, func(t *testing.T) {
					want := renderSceneLit(t, buildDoc(t, sceneLitDoc(t, "builtin.material.yaml", glow), assets), shading, prof.storage, gpu.FormatRGBA8Unorm)
					got := renderSceneLit(t, buildDoc(t, sceneLitDoc(t, "custom.material.yaml", glow), assets), shading, prof.storage, gpu.FormatRGBA8Unorm)
					if d, x, y := maxChannelDiff(got, want); d > 2 {
						t.Fatalf("custom part differs from the built-in part by %d at (%d, %d): %v vs %v", d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
					}
					if shading == scenemodel.ShadingLit {
						dark := sceneLitDoc(t, "custom.material.yaml", glow)
						objs := dark.Layers[0].Objects[:0]
						for _, o := range dark.Layers[0].Objects {
							if o.ID != "sun" && o.ID != "lamp" {
								objs = append(objs, o)
							}
						}
						dark.Layers[0].Objects = objs
						if d, _, _ := maxChannelDiff(got, renderSceneLit(t, buildDoc(t, dark, assets), shading, prof.storage, gpu.FormatRGBA8Unorm)); d < 40 {
							t.Fatalf("the sun and the point light change the custom part by at most %d: the comparison proves nothing", d)
						}
					}
				})
			}
		}
	}
}

// sceneLitFloorY is the first row of sceneLitSceneYAML's frame that shows only its floor, below the sky.
const sceneLitFloorY = sceneLitH * 3 / 4

// TestCustomShaderSceneOutputLinear checks that scene_output_linear tells a shader the target's encoding: false on an RGBA8 target, which wants sRGB-encoded color, and true on the linear HDR target environment.glow draws lit parts into, where the shader writes red and green respectively.
func TestCustomShaderSceneOutputLinear(t *testing.T) {
	assets := sceneLitAssets("\tif (scene_output_linear()) {\n\t\treturn vec4<f32>(0.0, 0.5, 0.0, 1.0);\n\t}\n\treturn vec4<f32>(0.5, 0.0, 0.0, 1.0);\n")
	for _, glow := range []bool{false, true} {
		img := renderSceneLit(t, buildDoc(t, sceneLitDoc(t, "custom.material.yaml", glow), assets), scenemodel.ShadingLit, true, gpu.FormatRGBA8Unorm)
		c := img.RGBAAt(sceneLitW/2, sceneLitH/2)
		if linear := c.G > c.R; linear != glow {
			t.Errorf("glow=%v: center pixel %v, want scene_output_linear() = %v", glow, c, glow)
		}
	}
}

// TestCustomShaderSceneOutputSRGBTarget checks that scene_output leaves the sRGB encoding to an sRGB target, which encodes on write, so the floor stores the same bytes as on an RGBA8 target, where the shader encodes. Only the floor rows are compared: the rest of the frame shows the sky, which the built-in sky draws display-encoded on any target.
func TestCustomShaderSceneOutputSRGBTarget(t *testing.T) {
	assets := sceneLitAssets(sceneLitOutputWGSL)
	built := func() *scenemodel.Built { return buildDoc(t, sceneLitDoc(t, "custom.material.yaml", false), assets) }
	want := renderSceneLit(t, built(), scenemodel.ShadingLit, true, gpu.FormatRGBA8Unorm)
	got := renderSceneLit(t, built(), scenemodel.ShadingLit, true, gpu.FormatRGBA8UnormSRGB)
	for y := sceneLitFloorY; y < sceneLitH; y++ {
		for x := range sceneLitW {
			g, w := got.RGBAAt(x, y), want.RGBAAt(x, y)
			if absDiff(g.R, w.R) > 2 || absDiff(g.G, w.G) > 2 || absDiff(g.B, w.B) > 2 {
				t.Fatalf("floor at (%d, %d) is %v on the sRGB target and %v on the RGBA8 target", x, y, g, w)
			}
		}
	}
}

// TestCustomShaderSRGBTextureParam checks params.texture's colorSpace: a mid-gray image sampled by a shader that writes the texel unchanged stores its own value by default and with colorSpace: linear, and the value decoded to linear light with colorSpace: srgb.
func TestCustomShaderSRGBTextureParam(t *testing.T) {
	gray := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(gray.Pix); i += 4 {
		gray.Pix[i], gray.Pix[i+1], gray.Pix[i+2], gray.Pix[i+3] = 128, 128, 128, 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, gray); err != nil {
		t.Fatal(err)
	}
	const shader = `struct PBRDrawUniform {
	model: mat4x4<f32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32>) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * pbr_draw.model * vec4<f32>(pos, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(textureSample(mask, mask_sampler, in.uv).rgb, 1.0);
}
`
	for _, tc := range []struct {
		texture string
		want    uint8
	}{
		{"textures/gray.png", 128},
		{"{path: textures/gray.png, colorSpace: linear}", 128},
		{"{path: textures/gray.png, colorSpace: srgb}", 55},
	} {
		assets := scenemodel.NewAssets(fstest.MapFS{
			"textures/gray.png":              {Data: b.Bytes()},
			"shaders/flat.wgsl":              {Data: []byte(shader)},
			"materials/custom.material.yaml": {Data: []byte("type: material\nversion: 1\nshader: shaders/flat.wgsl\nparams:\n  texture:\n    mask: " + tc.texture + "\n")},
		})
		doc, err := sceneformat.Parse([]byte(strings.Replace(glowOrbSceneYAML, "materials/neon.material.yaml", "materials/custom.material.yaml", 1)))
		if err != nil {
			t.Fatal(err)
		}
		doc.Environment.Glow = nil
		img := recordShading(t, buildDoc(t, doc, assets), scenemodel.ShadingLit)
		if c := img.RGBAAt(bloomW/2, bloomH/2); absDiff(c.R, tc.want) > 1 || c.R != c.G || c.G != c.B {
			t.Errorf("params.texture.mask %s: center pixel %v, want gray %d", tc.texture, c, tc.want)
		}
	}
}

// sceneLitDecalsWGSL applies the scene's lit decals to sceneLitShaderWGSL's base color and normal.
const sceneLitDecalsWGSL = "\tlet sd = scene_decals_draw(in.world_pos, n, base, pbr_draw.visibility);\n\tn = sd.n;\n\tbase = sd.rgb;\n"

// sceneDecalAssets adds to customDecalAssets sceneLitShaderWGSL as shaders/scene-decals.wgsl, applying the lit decals, and shaders/scene-plain.wgsl, not applying them, with materials/scene-decals.material.yaml and materials/scene-plain.material.yaml giving them litDecalAssets' white PBR receiver's base color, metallic and roughness.
func sceneDecalAssets(t *testing.T) fstest.MapFS {
	t.Helper()
	assets := customDecalAssets(t)
	for name, hook := range map[string]string{"scene-decals": sceneLitDecalsWGSL, "scene-plain": ""} {
		assets["shaders/"+name+".wgsl"] = &fstest.MapFile{Data: fmt.Appendf(nil, sceneLitShaderWGSL, hook, sceneLitOutputWGSL)}
		assets["materials/"+name+".material.yaml"] = &fstest.MapFile{Data: fmt.Appendf(nil, "type: material\nversion: 1\nshader: shaders/%s.wgsl\nparams:\n  color:\n    tint: '#ffffff'\n  float:\n    metallic: 0\n    roughness: 0.5\n", name)}
	}
	return assets
}

// TestCustomShaderSceneDecalsMatchBuiltin checks that a custom shader calling scene_decals_draw and the scene include takes a lit decal as the built-in PBR receiver does under a sun: it draws within 2 per channel of litDecalAssets' white PBR ground with the same decal, on the storage-buffer and the fallback device, and the decal shows.
func TestCustomShaderSceneDecalsMatchBuiltin(t *testing.T) {
	assets := sceneDecalAssets(t)
	for _, prof := range aovProfiles {
		want := renderLitDecal(t, litDecalDoc(t, 2, false, customDecalReceiver("pbr"), "-", 2), assets, scenemodel.ShadingLit, prof.storage)
		got := renderLitDecal(t, litDecalDoc(t, 2, false, customDecalReceiver("scene-decals"), "-", 2), assets, scenemodel.ShadingLit, prof.storage)
		if d, x, y := maxChannelDiff(got, want); d > 2 {
			t.Errorf("%s: custom receiver differs from the built-in receiver by %d at (%d, %d): %v vs %v", prof.name, d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
		}
		if c := got.RGBAAt(litDecalSize/2, litDecalSize/2); int(c.R) < 2*int(c.G) {
			t.Errorf("%s: decal center is %v, want the decal's red lit", prof.name, c)
		}
	}
}

// TestCustomShaderSceneDecalsOffMatchPlain checks the shadings and renderers in which a custom shader calling scene_decals_draw and the scene include takes no decals: on a renderer without lit decals (no decal, or only an unlit one) and in ShadingUnlit after a ShadingLit frame has uploaded the decals, it draws exactly as the same shader without the call, the overlay drawing the decals as it does on that shader.
func TestCustomShaderSceneDecalsOffMatchPlain(t *testing.T) {
	assets := sceneDecalAssets(t)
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
			calls := renderLitDecalFrames(t, litDecalDoc(t, 1, false, customDecalReceiver("scene-decals"), tc.decal, 2), assets, scenemodel.BuildOptions{}, prof.storage, scenemodel.ShadingLit, tc.shading)
			plain := renderLitDecalFrames(t, litDecalDoc(t, 1, false, customDecalReceiver("scene-plain"), tc.decal, 2), assets, scenemodel.BuildOptions{}, prof.storage, scenemodel.ShadingLit, tc.shading)
			if !bytes.Equal(calls.Pix, plain.Pix) {
				d, x, y := maxChannelDiff(calls, plain)
				t.Errorf("%s %s: the shader calling scene_decals_draw differs from the one without the call by %d at (%d, %d)", prof.name, tc.name, d, x, y)
			}
		}
	}
}

// TestCustomShaderSceneErrorLine checks that a compile error in a shader that calls the scene include reports the line of the shader's own source, not of the include placed before it.
func TestCustomShaderSceneErrorLine(t *testing.T) {
	src := fmt.Sprintf(sceneLitShaderWGSL, "\tlet broken = undefined_name;\n", sceneLitOutputWGSL)
	assets := scenemodel.NewAssets(fstest.MapFS{
		"materials/custom.material.yaml": {Data: []byte(sceneLitCustomMaterialYAML)},
		"shaders/lit.wgsl":               {Data: []byte(src)},
	})
	want := 1 + strings.Count(src[:strings.Index(src, "undefined_name")], "\n")
	_, err := scenemodel.Build(sceneLitDoc(t, "custom.material.yaml", false), scene3d.NewScene().Root(), assets)
	var ce *render3d.CustomMaterialError
	if !errors.As(err, &ce) {
		t.Fatalf("Build error = %v, want a *render3d.CustomMaterialError", err)
	}
	if ce.Line != want {
		t.Errorf("error %v is at line %d, want %d", err, ce.Line, want)
	}
}

// TestCustomShaderSceneNameClash checks that Build refuses a shader calling the scene include that declares a name the include declares too, rather than NewRenderer.
func TestCustomShaderSceneNameClash(t *testing.T) {
	src := "fn apply_fog(c: vec3<f32>) -> vec3<f32> {\n\treturn c;\n}\n\n" + fmt.Sprintf(sceneLitShaderWGSL, "", sceneLitOutputWGSL)
	assets := scenemodel.NewAssets(fstest.MapFS{
		"materials/custom.material.yaml": {Data: []byte(sceneLitCustomMaterialYAML)},
		"shaders/lit.wgsl":               {Data: []byte(src)},
	})
	_, err := scenemodel.Build(sceneLitDoc(t, "custom.material.yaml", false), scene3d.NewScene().Root(), assets)
	var ce *render3d.CustomMaterialError
	if !errors.As(err, &ce) {
		t.Fatalf("Build error = %v, want a *render3d.CustomMaterialError", err)
	}
}

// sceneMainLightToonWGSL replaces sceneLitShaderWGSL's lighting line with the two-band cel shading of a built-in toon material with bands: 2, from the scene include's main light and ambient functions alone.
const sceneMainLightToonWGSL = `	let l = scene_main_light_dir(pbr_draw.visibility);
	let vis = smoothstep(0.4, 0.6, scene_main_light_visibility(in.world_pos, n));
	let band = min(select(0.0, 1.0, dot(n, l) >= 0.5), vis);
	let rgb = scene_fog(base * (scene_ambient(n, in.clip) + scene_main_light_color(pbr_draw.visibility) * band), in.world_pos);
`

// TestCustomShaderMainLightMatchesBuiltinToon checks that a custom WGSL cel shader built only on scene_main_light_dir, scene_main_light_color, scene_main_light_visibility and scene_ambient draws what the built-in toon material does under a shadowing sun, sky light and fog, on the storage-buffer and the fallback device, wherever the sun is and without one, and the base color in ShadingUnlit (#5052).
func TestCustomShaderMainLightMatchesBuiltinToon(t *testing.T) {
	const lit = "	let rgb = scene_light_pbr(in.world_pos, n, base, material.metallic, material.roughness, in.clip, pbr_draw.visibility);\n"
	src := fmt.Sprintf(sceneLitShaderWGSL, "", sceneLitOutputWGSL)
	if strings.Count(src, lit) != 1 {
		t.Fatal("sceneLitShaderWGSL has no lighting line to replace")
	}
	assets := scenemodel.NewAssets(fstest.MapFS{
		"materials/toon.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Toon\nbaseColor: '#c08040'\nshading: toon\ntoon:\n  bands: 2\n")},
		"materials/custom.material.yaml": {Data: []byte(sceneLitCustomMaterialYAML)},
		"shaders/lit.wgsl":               {Data: []byte(strings.Replace(src, lit, sceneMainLightToonWGSL, 1))},
	})
	draw := func(t *testing.T, material string, rotY float32, storage bool, shading scenemodel.Shading, sun bool) *image.RGBA {
		t.Helper()
		doc := sceneLitDoc(t, material, false)
		objs := doc.Layers[0].Objects[:0]
		for _, o := range doc.Layers[0].Objects {
			if o.ID == "sun" {
				o.RotY = rotY
			}
			if o.ID != "lamp" && (o.ID != "sun" || sun) {
				objs = append(objs, o)
			}
		}
		doc.Layers[0].Objects = objs
		return renderSceneLit(t, buildDoc(t, doc, assets), shading, storage, gpu.FormatRGBA8Unorm)
	}
	differing := func(a, b *image.RGBA, by int) int {
		n := 0
		for i := 0; i < len(a.Pix); i += 4 {
			for c := range 3 {
				if absInt(int(a.Pix[i+c])-int(b.Pix[i+c])) > by {
					n++
					break
				}
			}
		}
		return n
	}
	for _, prof := range aovProfiles {
		t.Run(prof.name, func(t *testing.T) {
			var prev *image.RGBA
			for _, rotY := range []float32{0.45, -1.2} {
				want := draw(t, "toon.material.yaml", rotY, prof.storage, scenemodel.ShadingLit, true)
				got := draw(t, "custom.material.yaml", rotY, prof.storage, scenemodel.ShadingLit, true)
				// A pixel on a band's edge may fall either side of it: the built-in material quantizes its edge.
				if n := differing(got, want, 2); n > 5 {
					t.Errorf("sun at %v: %d pixels differ from the built-in toon material", rotY, n)
				}
				if prev != nil && differing(got, prev, 20) < 50 {
					t.Error("moving the sun hardly changes the custom part")
				}
				prev = got
			}
			if n := differing(prev, draw(t, "custom.material.yaml", 0, prof.storage, scenemodel.ShadingLit, false), 20); n < 200 {
				t.Errorf("removing the sun changes %d pixels, want its light gone", n)
			}
			unlit := draw(t, "custom.material.yaml", 0.45, prof.storage, scenemodel.ShadingUnlit, true)
			if n := differing(unlit, draw(t, "toon.material.yaml", 0.45, prof.storage, scenemodel.ShadingUnlit, true), 2); n != 0 {
				t.Errorf("%d pixels differ from the built-in material in ShadingUnlit", n)
			}
		})
	}
}

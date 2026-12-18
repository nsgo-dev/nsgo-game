package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const testWGSLShader = `
struct PBRDrawUniform {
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
	@location(0) world_normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_normal = normalize((pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz);
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let n = normalize(in.world_normal);
	let ndl = max(dot(n, normalize(material.light_dir)), 0.0) * 0.75 + 0.25;
	let texel = textureSample(pattern, pattern_sampler, in.uv * 2.0);
	let rgb = clamp(texel.rgb * material.tint.rgb * ndl * material.intensity, vec3<f32>(0.0), vec3<f32>(1.0));
	return vec4<f32>(rgb, material.tint.a);
}
`

const testWGSLManualShader = `
struct ManualParams {
	tint: vec4<f32>,
	scale: vec2<f32>,
	gain: f32,
	axis: vec3<f32>,
}

@group(1) @binding(0) var<uniform> mp: ManualParams;
@group(1) @binding(1) var pattern: texture_2d<f32>;
@group(1) @binding(2) var pattern_sampler: sampler;

struct PBRDrawUniform {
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
	@location(0) world_normal: vec3<f32>,
	@location(1) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.world_normal = normalize((pbr_draw.normal_matrix * vec4<f32>(in.normal, 0.0)).xyz);
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let n = normalize(in.world_normal);
	let factor = max(dot(n, normalize(mp.axis)), 0.0) * 0.5 + 0.5;
	let texel = textureSample(pattern, pattern_sampler, in.uv * mp.scale);
	let rgb = clamp(texel.rgb * mp.tint.rgb * factor * mp.gain, vec3<f32>(0.0), vec3<f32>(1.0));
	return vec4<f32>(rgb, 1.0);
}
`

const testKageSurfaceShader = `package main

var tint vec4
var intensity float
var lightDir vec3

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	n := normalize(normal)
	ndl := max(dot(n, normalize(lightDir)), 0.0)*0.75 + 0.25
	texel := sample(pattern, uv*2.0)
	rgb := clamp(texel.rgb*tint.rgb*ndl*intensity, vec3(0.0), vec3(1.0))
	return vec4(rgb, 1.0)
}
`

const testHoloKageShader = `package main

var tint vec4
var intensity float

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	rim := 1.0 - abs(normal.z)
	return vec4(tint.rgb*rim*intensity, 1.0)
}
`

func encodeCheckerPNG(t *testing.T, size int, a, b color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := size / 2
	for y := range size {
		for x := range size {
			if (x < half) != (y < half) {
				img.SetNRGBA(x, y, a)
			} else {
				img.SetNRGBA(x, y, b)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func renderCustomShaderViewProfiles(t *testing.T, fsys fs.FS, sceneYAML string, goldenName string, w, h int) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse scene: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.65, Z: 2.4}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.5, Z: 0}, math3d.Vec3Up())

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{name: "full"},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}

	var fullShot, noComputeShot *image.RGBA
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			world := scene3d.NewScene()
			built, err := scenemodel.Build(doc, world.Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build (%s): %v", prof.name, err)
			}
			var rend *scenemodel.Renderer
			var initErr error
			drew := false

			opts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "custom-shader-view",
					Style:       core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						rend, initErr = scenemodel.NewRenderer(cx, d, built, scenemodel.RendererOptions{
							Label:       "custom-" + prof.name,
							DepthFormat: gpu.FormatDepth24Plus,
							Retained:    true,
						})
					},
					OnFrame: func(f *gpu.Frame) {
						if rend == nil {
							return
						}
						fw, fh := f.Size()
						rend.SetViewport(float32(fw), float32(fh))
						if _, err := rend.PrepareScene(cam); err != nil {
							t.Errorf("PrepareScene: %v", err)
							return
						}
						pass := f.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: core.RGB(0x10141c),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1.0,
							},
						})
						rend.Draw(pass)
						pass.End()
						f.Submit()
						drew = true
					},
				})
			}, opts...)
			app.Advance(16 * time.Millisecond)
			if initErr != nil {
				t.Fatalf("NewRenderer (%s): %v", prof.name, initErr)
			}
			if !drew {
				t.Fatalf("gpu.View did not draw on %s profile", prof.name)
			}
			shot, err := app.GPUReadPixels("id:custom-shader-view")
			if err != nil {
				t.Fatalf("GPUReadPixels (%s): %v", prof.name, err)
			}
			if goldenName != "" {
				assertReference(t, gametest.GoldenPath("", goldenName), shot)
			}
			if prof.name == "full" {
				fullShot = shot
			} else {
				noComputeShot = shot
			}
		})
	}

	if fullShot != nil && noComputeShot != nil {
		if !bytes.Equal(fullShot.Pix, noComputeShot.Pix) {
			t.Fatalf("full and NoGPUCompute profiles differed for %s", goldenName)
		}
	}
	return fullShot
}

// TestCustomShaderParamOrderingMatchesComputeUniformLayout verifies the documented
// deterministic ordering (vec4, color, vec2, float, vec3, texture; alphabetical within
// each kind) always satisfies render3d.ComputeUniformLayout, including when multiple
// vec3 and float parameters are present.
func TestCustomShaderParamOrderingMatchesComputeUniformLayout(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/a.png": {Data: encodeCheckerPNG(t, 4, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 40, G: 40, B: 40, A: 255})},
		"textures/b.png": {Data: encodeCheckerPNG(t, 4, color.NRGBA{R: 255, G: 0, B: 0, A: 255}, color.NRGBA{R: 0, G: 0, B: 255, A: 255})},
		"shaders/all.wgsl": {Data: []byte(`
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * vec4<f32>(in.pos, 1.0);
}
@fragment
fn fs_main() -> @location(0) vec4<f32> {
	let t1 = textureSample(tex_a, tex_a_sampler, material.uv_off);
	let t2 = textureSample(tex_b, tex_b_sampler, material.uv_scale);
	return clamp(t1 * t2 * material.col_a * material.gain_a + vec4<f32>(material.dir_a + material.dir_b, 1.0) * material.bounds_a, vec4<f32>(0.0), vec4<f32>(1.0));
}
`)},
		"materials/all.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/all.wgsl
params:
  float:
    gain_b: 0.5
    gain_a: 1.25
  vec2:
    uv_scale: [2, 2]
    uv_off: [0.1, 0.2]
  vec3:
    dir_b: [0, 1, 0]
    dir_a: [1, 0, 0]
  vec4:
    bounds_b: [1, 2, 3, 4]
    bounds_a: [0.5, 0.5, 0.5, 1]
  color:
    col_b: '#00ff00'
    col_a: '#ff0000'
  texture:
    tex_b: textures/b.png
    tex_a: textures/a.png
`)},
	}

	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "ball",
				Mesh:     sceneformat.MeshSphere,
				Material: "materials/all.material.yaml",
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cs := built.Drawables[0].Parts[0].Material.Shader
	if cs == nil {
		t.Fatal("Material.Shader is nil")
	}
	if cs.Language != render3d.ShaderWGSL {
		t.Fatalf("Language = %v, want ShaderWGSL", cs.Language)
	}
	if cs.ManualBindings {
		t.Fatal("ManualBindings = true for auto-bound WGSL shader, want false")
	}
	wantNames := []string{
		"bounds_a", "bounds_b",
		"col_a", "col_b",
		"uv_off", "uv_scale",
		"gain_a", "gain_b",
		"dir_a", "dir_b",
		"tex_a", "tex_b",
	}
	gotNames := make([]string, len(cs.Params))
	for i, p := range cs.Params {
		gotNames[i] = p.Name
	}
	if !slices.Equal(gotNames, wantNames) {
		t.Fatalf("param order = %v, want %v", gotNames, wantNames)
	}
	layout, err := render3d.ComputeUniformLayout(cs.ShaderParamDescs())
	if err != nil {
		t.Fatalf("ComputeUniformLayout rejected ordered params: %v", err)
	}
	if !layout.HasUniforms || layout.TextureNum != 2 {
		t.Fatalf("layout = HasUniforms:%v TextureNum:%d, want true, 2", layout.HasUniforms, layout.TextureNum)
	}
}

// TestCustomShaderWGSLGoldenFullAndNoGPUCompute draws a sphere with a .wgsl shader
// material using float, vec3, color and texture params through scenemodel.Renderer
// on both the full and nsgotest.NoGPUCompute profiles and compares against
// testdata/golden/custom_shader_wgsl.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestCustomShaderWGSLGoldenFullAndNoGPUCompute(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/checker.png": {Data: encodeCheckerPNG(t, 8, color.NRGBA{R: 245, G: 245, B: 245, A: 255}, color.NRGBA{R: 60, G: 110, B: 185, A: 255})},
		"shaders/stripe.wgsl":  {Data: []byte(testWGSLShader)},
		"materials/stripe.material.yaml": {Data: []byte(`type: material
version: 1
name: Stripe
shader: shaders/stripe.wgsl
filter: nearest
params:
  float:
    intensity: 1.2
  vec3:
    light_dir: [0.4, 0.8, 0.5]
  color:
    tint: '#f2b866'
  texture:
    pattern: textures/checker.png
`)},
	}
	sceneYAML := `version: 2
name: CustomWGSL
layers:
  - name: level
    objects:
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/stripe.material.yaml
`
	renderCustomShaderViewProfiles(t, fsys, sceneYAML, "custom_shader_wgsl", 96, 72)
}

// TestCustomShaderWGSLManualBindings verifies that a WGSL shader declaring @group(1)
// explicitly sets ManualBindings=true and reads the documented param layout order.
func TestCustomShaderWGSLManualBindings(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/checker.png": {Data: encodeCheckerPNG(t, 8, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 40, G: 200, B: 120, A: 255})},
		"shaders/manual.wgsl":  {Data: []byte(testWGSLManualShader)},
		"materials/manual.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/manual.wgsl
filter: nearest
params:
  color:
    tint: '#40d090'
  vec2:
    scale: [2, 2]
  float:
    gain: 1.1
  vec3:
    axis: [0.2, 0.9, 0.4]
  texture:
    pattern: textures/checker.png
`)},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: cam
        "y": 0.5
        posZ: 2.2
        camera:
          current: true
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/manual.material.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cs := built.Drawables[0].Parts[0].Material.Shader
	if cs == nil || !cs.ManualBindings {
		t.Fatalf("ManualBindings = %v, want true", cs != nil && cs.ManualBindings)
	}
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	center := img.RGBAAt(32, 32)
	if center.G <= center.R+30 || center.G < 80 {
		t.Fatalf("center pixel = %v, expected green-tinted manual WGSL output", center)
	}
}

// TestCustomShaderKageGoldenAndParamChange draws a sphere with a .kage Surface shader
// on both full and nsgotest.NoGPUCompute profiles against testdata/golden/custom_shader_kage.png,
// and confirms changing a param value in the material file changes the rendered output.
func TestCustomShaderKageGoldenAndParamChange(t *testing.T) {
	checker := encodeCheckerPNG(t, 8, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 120, G: 170, B: 230, A: 255})
	makeFS := func(tintHex string, intensity string) fstest.MapFS {
		return fstest.MapFS{
			"textures/checker.png":      {Data: checker},
			"shaders/kage_surface.kage": {Data: []byte(testKageSurfaceShader)},
			"materials/kage.material.yaml": {Data: []byte(`type: material
version: 1
name: KageSurface
shader: shaders/kage_surface.kage
filter: nearest
params:
  color:
    tint: '` + tintHex + `'
  float:
    intensity: ` + intensity + `
  vec3:
    lightDir: [0.35, 0.85, 0.4]
  texture:
    pattern: textures/checker.png
`)},
		}
	}
	sceneYAML := `version: 2
name: CustomKage
layers:
  - name: level
    objects:
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/kage.material.yaml
`
	shotA := renderCustomShaderViewProfiles(t, makeFS("#55d0ff", "1.15"), sceneYAML, "custom_shader_kage", 96, 72)
	shotB := renderCustomShaderViewProfiles(t, makeFS("#ff4433", "1.15"), sceneYAML, "", 96, 72)

	diffPixels := 0
	for y := range shotA.Bounds().Dy() {
		for x := range shotA.Bounds().Dx() {
			a, b := shotA.RGBAAt(x, y), shotB.RGBAAt(x, y)
			if absInt(int(a.R)-int(b.R)) > 20 || absInt(int(a.B)-int(b.B)) > 20 {
				diffPixels++
			}
		}
	}
	if diffPixels < 200 {
		t.Fatalf("changing tint param in Kage material changed only %d pixels, want >= 200", diffPixels)
	}
}

// TestCustomShaderRenderImageRepro builds and renders the minimal repro scene from
// issue #3220 through RenderImage (both direct and HDR/LinearOutput paths) and
// checks that the hologram shader is applied rather than the default white PBR path.
func TestCustomShaderRenderImageRepro(t *testing.T) {
	fsys := fstest.MapFS{
		"shaders/holo.kage": {Data: []byte(testHoloKageShader)},
		"materials/holo.material.yaml": {Data: []byte(`type: material
version: 1
name: Hologram
shader: shaders/holo.kage
params:
  color:
    tint: '#55d0ff'
  float:
    intensity: 1.5
`)},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Holo
layers:
  - name: level
    objects:
      - id: cam
        "y": 0.5
        posZ: 2.2
        camera:
          current: true
      - id: ball
        "y": 0.5
        mesh: sphere
        material: materials/holo.material.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	assets := scenemodel.NewAssets(fsys)
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 96})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}

	// Center of the sphere faces +Z (normal.z ~= 1), so rim = 1 - abs(normal.z) ~= 0 -> dark.
	// Towards the silhouette rim (normal.z -> 0), rim*intensity pushes cyan (#55d0ff) bright with B > R.
	center := img.RGBAAt(48, 48)
	if center.R > 40 || center.G > 40 || center.B > 40 {
		t.Fatalf("center pixel = %v, expected dark hologram center (not white PBR)", center)
	}
	cyanRimPixels := 0
	for y := range 96 {
		for x := range 96 {
			p := img.RGBAAt(x, y)
			if p.B > 120 && p.G > 90 && int(p.B) > int(p.R)+40 {
				cyanRimPixels++
			}
		}
	}
	if cyanRimPixels < 150 {
		t.Fatalf("cyan rim pixels = %d, want >= 150 (hologram shader was not applied)", cyanRimPixels)
	}

	// Also verify LinearOutput / HDR target format compatibility.
	hdrImg, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 64, Height: 64, HDR: true})
	if err != nil {
		t.Fatalf("RenderImage HDR: %v", err)
	}
	hdrCyan := 0
	for y := range 64 {
		for x := range 64 {
			p := hdrImg.RGBAAt(x, y)
			if p.B > 80 && int(p.B) > int(p.R)+20 {
				hdrCyan++
			}
		}
	}
	if hdrCyan < 50 {
		t.Fatalf("HDR cyan rim pixels = %d, want >= 50", hdrCyan)
	}
}

// TestCustomShaderRenderStateBlendDoubleSidedAndShadows verifies opacity blending,
// doubleSided culling, coexistence with built-in PBR objects in the same pass, and
// shadow depth pass participation for custom-shader parts.
func TestCustomShaderRenderStateBlendDoubleSidedAndShadows(t *testing.T) {
	fsys := fstest.MapFS{
		"shaders/solid.kage": {Data: []byte(`package main

var tint vec4

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	return tint
}
`)},
		"materials/glass_custom.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/solid.kage
opacity: 0.5
doubleSided: true
params:
  color:
    tint: 'rgba(0, 128, 255, 0.5)'
`)},
		"materials/caster_custom.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/solid.kage
params:
  color:
    tint: '#ffaa22'
`)},
		"materials/floor.material.yaml": {Data: []byte(`type: material
version: 1
baseColor: '#d0d0d0'
roughness: 1
`)},
	}

	doc, err := sceneformat.Parse([]byte(`version: 4
name: CustomStateAndShadow
layers:
  - name: level
    objects:
      - id: cam
        "y": 1.6
        posZ: 3.4
        rotX: -0.35
        camera:
          current: true
      - id: sun
        "y": 4
        rotX: -1.35
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3.0
          shadows: true
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
      - id: caster
        x: -0.8
        "y": 0.9
        mesh: box
        material: materials/caster_custom.material.yaml
      - id: pane
        x: 0.8
        "y": 0.7
        rotX: 1.5707963
        mesh: plane
        material: materials/glass_custom.material.yaml
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assets := scenemodel.NewAssets(fsys)
	img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 72})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}

	// Verify both the custom orange caster box and the custom blended blue pane drew
	// alongside the lit PBR floor (proving CustomMaterial doesn't break PBR group 1 binds).
	orangePx, bluePx, floorLitPx := 0, 0, 0
	for y := range 72 {
		for x := range 96 {
			p := img.RGBAAt(x, y)
			if p.R > 200 && p.G > 120 && p.B < 80 {
				orangePx++
			}
			if p.B > 130 && int(p.B) > int(p.R)+40 {
				bluePx++
			}
			if y > 45 && p.R > 100 && absInt(int(p.R)-int(p.G)) < 15 && absInt(int(p.G)-int(p.B)) < 15 {
				floorLitPx++
			}
		}
	}
	if orangePx < 30 {
		t.Fatalf("orange custom caster pixels = %d, want >= 30", orangePx)
	}
	if bluePx < 30 {
		t.Fatalf("blended blue custom pane pixels = %d, want >= 30", bluePx)
	}
	if floorLitPx < 50 {
		t.Fatalf("lit PBR floor pixels = %d, want >= 50 (PBR draw after custom shader failed)", floorLitPx)
	}

	// Compare against the same scene with shadows disabled to confirm the custom-shader caster participates in the shadow depth pass.
	noShadowDoc := doc.Clone()
	noShadowDoc.Layers[0].Objects[1].Light.Shadows = false
	noShadowImg, err := scenemodel.RenderImage(noShadowDoc, assets, scenemodel.RenderImageOptions{Width: 96, Height: 72})
	if err != nil {
		t.Fatalf("RenderImage (no shadow): %v", err)
	}
	shadowedPx := 0
	for y := range 72 {
		for x := range 96 {
			s, n := img.RGBAAt(x, y), noShadowImg.RGBAAt(x, y)
			if int(n.R)-int(s.R) > 15 && int(n.G)-int(s.G) > 15 && int(n.B)-int(s.B) > 15 {
				shadowedPx++
			}
		}
	}
	if shadowedPx < 20 {
		t.Fatalf("custom shader caster darkened only %d floor pixels with shadows enabled, want >= 20", shadowedPx)
	}
}

type noShaderResolver struct {
	lib *resource.Library
}

func (r noShaderResolver) Model(path string) (*gltf.Document, error) {
	return nil, fs.ErrNotExist
}

func (r noShaderResolver) Material(path string) (*resource.Material, error) {
	return resource.LoadAs[*resource.Material](r.lib, path)
}

type staticMatShaderResolver struct {
	mat    *resource.Material
	shader []byte
}

func (r staticMatShaderResolver) Model(path string) (*gltf.Document, error) {
	return nil, fs.ErrNotExist
}
func (r staticMatShaderResolver) Material(path string) (*resource.Material, error) {
	return r.mat, nil
}
func (r staticMatShaderResolver) Shader(path string) ([]byte, error) { return r.shader, nil }

// TestCustomShaderErrors verifies missing shader file, missing ShaderResolver, WGSL
// compile error, Kage param mismatch and missing params.texture image each fail Build
// with a *sceneformat.FieldError pointing at the material field (with shader line
// where applicable) and never silently fall back to PBR.
func TestCustomShaderErrors(t *testing.T) {
	validWGSL := `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(1.0, 0.0, 1.0, 1.0); }
`
	badWGSL := `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> {
	return undeclared_ident;
}
`
	kageNeedsTintAndGain := `package main

var tint vec4
var intensity float

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	return tint * intensity
}
`
	fsys := fstest.MapFS{
		"shaders/valid.wgsl": {Data: []byte(validWGSL)},
		"shaders/bad.wgsl":   {Data: []byte(badWGSL)},
		"shaders/holo.kage":  {Data: []byte(kageNeedsTintAndGain)},
		"materials/missing_shader.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/does_not_exist.wgsl
`)},
		"materials/bad_wgsl.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/bad.wgsl
`)},
		"materials/kage_missing_param.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/holo.kage
params:
  color:
    tint: '#55d0ff'
`)},
		"materials/kage_wrong_type.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/holo.kage
params:
  vec3:
    tint: [1, 0, 0]
  float:
    intensity: 1.5
`)},
		"materials/missing_tex.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/valid.wgsl
params:
  texture:
    albedo: textures/missing.png
`)},
		"materials/valid.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/valid.wgsl
`)},
	}

	assets := scenemodel.NewAssets(fsys)
	cases := []struct {
		name           string
		material       string
		resolver       scenemodel.ModelResolver
		wantNotExist   bool
		wantCustomLine bool
	}{
		{
			name:         "missing shader file",
			material:     "materials/missing_shader.material.yaml",
			resolver:     assets,
			wantNotExist: true,
		},
		{
			name:     "missing ShaderResolver",
			material: "materials/valid.material.yaml",
			resolver: noShaderResolver{lib: resource.NewLibrary(fsys)},
		},
		{
			name:           "WGSL compile error",
			material:       "materials/bad_wgsl.material.yaml",
			resolver:       assets,
			wantCustomLine: true,
		},
		{
			name:           "Kage missing param in material file",
			material:       "materials/kage_missing_param.material.yaml",
			resolver:       assets,
			wantCustomLine: true,
		},
		{
			name:           "Kage param type mismatch",
			material:       "materials/kage_wrong_type.material.yaml",
			resolver:       assets,
			wantCustomLine: true,
		},
		{
			name:         "missing params.texture image",
			material:     "materials/missing_tex.material.yaml",
			resolver:     assets,
			wantNotExist: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 2,
				Layers: []sceneformat.LayerDoc{{
					Name: "l",
					Objects: []sceneformat.ObjectDoc{
						{ID: "ok", Mesh: sceneformat.MeshBox},
						{ID: "bad", Mesh: sceneformat.MeshSphere, Material: tc.material},
					},
				}},
			}
			_, err := scenemodel.Build(doc, scene3d.NewNode("root"), tc.resolver)
			if err == nil {
				t.Fatalf("Build succeeded for %s, want error", tc.name)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Build error = %v, want *sceneformat.FieldError", err)
			}
			wantPath := []string{"layers", "0", "objects", "1", "material"}
			if !slices.Equal(fe.Path, wantPath) {
				t.Fatalf("FieldError.Path = %q, want %q", fe.Path, wantPath)
			}
			if tc.wantNotExist && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("Build error = %v, want errors.Is(..., fs.ErrNotExist)", err)
			}
			if tc.wantCustomLine {
				var cme *render3d.CustomMaterialError
				if !errors.As(err, &cme) {
					t.Fatalf("Build error = %v, want wrapped *render3d.CustomMaterialError", err)
				}
				if cme.Line <= 0 {
					t.Fatalf("CustomMaterialError.Line = %d, want > 0 (err: %v)", cme.Line, cme)
				}
			}
		})
	}

	// Non-finite parameter from an unvalidated custom MaterialResolver is refused at Build time.
	t.Run("non-finite param refused", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name: "l",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "nan_obj",
					Mesh:     sceneformat.MeshSphere,
					Material: "materials/nan.material.yaml",
				}},
			}},
		}
		res := staticMatShaderResolver{
			mat: &resource.Material{
				Shader: "shaders/valid.wgsl",
				Params: resource.ShaderParams{
					Scalars: map[string]float32{"gain": float32(math.NaN())},
				},
			},
			shader: []byte(validWGSL),
		}
		_, err := scenemodel.Build(doc, scene3d.NewNode("root"), res)
		if err == nil {
			t.Fatal("Build accepted NaN shader param, want error")
		}
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"layers", "0", "objects", "0", "material"}) {
			t.Fatalf("Build error = %v, want FieldError pointing at material", err)
		}
	})
}

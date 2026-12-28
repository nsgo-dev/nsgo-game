package scenemodel_test

import (
	"bytes"
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const flatMagentaKage = `package main

var tint vec4

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	return vec4(tint.rgb, 1.0)
}
`

const flatMagentaMaterialYAML = `type: material
version: 1
shader: shaders/flat.kage
params:
  color:
    tint: '#ff00ff'
`

// customShaderGlowDocs returns the glow orb scene (with or without its glow) with the orb drawn by a custom shader material, the same scene with the orb's built-in material, and the assets both use.
func customShaderGlowDocs(t *testing.T, withGlow bool) (custom, builtin *sceneformat.SceneDoc, assets *scenemodel.Assets) {
	t.Helper()
	assets = scenemodel.NewAssets(fstest.MapFS{
		"materials/neon.material.yaml": {Data: []byte(neonMaterialYAML)},
		"materials/flat.material.yaml": {Data: []byte(flatMagentaMaterialYAML)},
		"shaders/flat.kage":            {Data: []byte(flatMagentaKage)},
	})
	builtin = parseGlowOrbDoc(t, withGlow)
	custom = parseGlowOrbDoc(t, withGlow)
	for i := range custom.Layers[0].Objects {
		if o := &custom.Layers[0].Objects[i]; o.ID == "orb" {
			o.Material = "materials/flat.material.yaml"
		}
	}
	return custom, builtin, assets
}

// recordShading draws built with Renderer.RecordScene in shading into an RGBA8 target and fails the test on any device error.
func recordShading(t *testing.T, built *scenemodel.Built, shading scenemodel.Shading) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(bloomW, bloomH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		Label:       "custom-shading-" + shading.String(),
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(bloomW, bloomH)
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading(%s): %v", shading, err)
	}
	cam, ok := built.ActiveCamera(float32(bloomW) / float32(bloomH))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		Label: "custom-shading",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x000000)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer(%s): %v", shading, err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// TestCustomShaderAuxiliaryShadingWritesBuiltinValues checks that ShadingDepth, ShadingNormal and ShadingObjectID draw a custom shader part with the built-in auxiliary pipelines, so its pixels match the same part with a built-in material instead of the shader's color.
func TestCustomShaderAuxiliaryShadingWritesBuiltinValues(t *testing.T) {
	for _, withGlow := range []bool{false, true} {
		customDoc, builtinDoc, assets := customShaderGlowDocs(t, withGlow)
		for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
			name := shading.String()
			if withGlow {
				name += "/glow"
			}
			t.Run(name, func(t *testing.T) {
				want := recordShading(t, buildDoc(t, builtinDoc, assets), shading)
				got := recordShading(t, buildDoc(t, customDoc, assets), shading)
				if !bytes.Equal(got.Pix, want.Pix) {
					d, x, y := maxChannelDiff(got, want)
					t.Fatalf("custom shader part in %s differs from the built-in part by %d at (%d, %d): %v vs %v", shading, d, x, y, got.RGBAAt(x, y), want.RGBAAt(x, y))
				}
				if c := got.RGBAAt(bloomW/2, bloomH/2); c.R == 0xff && c.G == 0 && c.B == 0xff {
					t.Fatalf("%s center pixel = %v, the shader's color", shading, c)
				}
			})
		}
	}
}

// TestCustomShaderUnlitOnGlowSceneDrawsIntoCallerTarget checks that on a bloom-enabled renderer, whose lit passes draw into an HDR target, ShadingUnlit still draws a custom shader part into the caller's RGBA8 target with its shader color.
func TestCustomShaderUnlitOnGlowSceneDrawsIntoCallerTarget(t *testing.T) {
	customDoc, _, assets := customShaderGlowDocs(t, true)
	img := recordShading(t, buildDoc(t, customDoc, assets), scenemodel.ShadingUnlit)
	if c := img.RGBAAt(bloomW/2, bloomH/2); c.R != 0xff || c.G != 0 || c.B != 0xff {
		t.Fatalf("unlit center pixel = %v, want the shader's #ff00ff", c)
	}
	// Lit after unlit on a fresh renderer still compiles and draws the HDR variant without a device error.
	recordShading(t, buildDoc(t, customDoc, assets), scenemodel.ShadingLit)
}

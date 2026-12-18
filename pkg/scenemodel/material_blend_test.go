package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMaterialFromFileMapsBlend(t *testing.T) {
	cutoff := float32(0.3)
	for _, tc := range []struct {
		name  string
		rm    resource.Material
		blend scenemodel.MaterialBlend
		alpha render3d.AlphaMode
	}{
		{"unset", resource.Material{}, scenemodel.MaterialBlendNormal, render3d.AlphaOpaque},
		{"sourceOver", resource.Material{Blend: "sourceOver"}, scenemodel.MaterialBlendNormal, render3d.AlphaOpaque},
		{"lighter", resource.Material{Blend: "lighter"}, scenemodel.MaterialBlendAdd, render3d.AlphaBlend},
		{"multiply", resource.Material{Blend: "multiply"}, scenemodel.MaterialBlendMultiply, render3d.AlphaBlend},
		{"screen", resource.Material{Blend: "screen"}, scenemodel.MaterialBlendScreen, render3d.AlphaBlend},
		{"lighter over alpha.mode opaque", resource.Material{Blend: "lighter", Alpha: resource.AlphaSettings{Mode: "opaque"}}, scenemodel.MaterialBlendAdd, render3d.AlphaBlend},
		{"multiply over alpha.mode cutout", resource.Material{Blend: "multiply", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: &cutoff}}, scenemodel.MaterialBlendMultiply, render3d.AlphaBlend},
		{"overlay is not drawn in 3D", resource.Material{Blend: "overlay"}, scenemodel.MaterialBlendNormal, render3d.AlphaOpaque},
		{"xor is not drawn in 3D", resource.Material{Blend: "xor", Alpha: resource.AlphaSettings{Mode: "cutout"}}, scenemodel.MaterialBlendNormal, render3d.AlphaMask},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := scenemodel.MaterialFromFile(&tc.rm)
			if m.Blend != tc.blend || m.AlphaMode != tc.alpha {
				t.Errorf("MaterialFromFile = Blend %v AlphaMode %v, want %v %v", m.Blend, m.AlphaMode, tc.blend, tc.alpha)
			}
		})
	}
}

func TestMaterialBlendString(t *testing.T) {
	for b, want := range map[scenemodel.MaterialBlend]string{
		scenemodel.MaterialBlendNormal:   "normal",
		scenemodel.MaterialBlendAdd:      "add",
		scenemodel.MaterialBlendMultiply: "multiply",
		scenemodel.MaterialBlendScreen:   "screen",
		9:                                "MaterialBlend(9)",
	} {
		if got := b.String(); got != want {
			t.Errorf("MaterialBlend(%d).String() = %q, want %q", uint8(b), got, want)
		}
	}
}

// blendWallYAML is an unlit #808080 wall behind the origin that fills the view of blendCamera.
const blendWallYAML = `      - id: wall
        posZ: -4
        scaleX: 30
        scaleY: 30
        scaleZ: 0.1
        mesh: box
        material: materials/wall.material.yaml
`

// blendQuadYAML is a thin box named id facing the camera at (x, 0, z) drawn with materials/<mat>.material.yaml.
func blendQuadYAML(id, mat string, x, z float32) string {
	return fmt.Sprintf(`      - id: %s
        x: %g
        posZ: %g
        scaleX: 1.5
        scaleY: 1.5
        scaleZ: 0.1
        mesh: box
        material: materials/%s.material.yaml
`, id, x, z, mat)
}

// blendCamera looks down -Z at the origin from z = 6.
func blendCamera(w, h int) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 6}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

// renderBlendScene builds the scene whose objects are objs with the materials in mats and draws it from blendCamera on a w by h software GPU with levelLights and the given shading.
func renderBlendScene(t *testing.T, objs string, mats map[string]string, shading scenemodel.Shading, w, h int) *image.RGBA {
	t.Helper()
	built := buildUVScene(t, "version: 4\nlayers:\n  - name: level\n    objects:\n"+objs, cullDepthAssets(mats))
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "blend"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	if err := r.SetShading(shading); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if _, err := r.Prepare(blendCamera(w, h), levelLights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "blend",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

// nearGray reports whether every color channel of c is within 2 of v.
func nearGray(c color.RGBA, v int) bool {
	for _, ch := range [3]uint8{c.R, c.G, c.B} {
		if d := int(ch) - v; d < -2 || d > 2 {
			return false
		}
	}
	return true
}

// TestMaterialBlendModesComposeOverTheBackground draws an unlit #404040 quad over an unlit #808080 wall with each blend mode and checks the center pixel against the blend equation in the 8-bit display values the unlit shading writes, deterministically across runs.
func TestMaterialBlendModesComposeOverTheBackground(t *testing.T) {
	const w, h = 64, 36
	for _, tc := range []struct {
		quad string
		want int
	}{
		{"", 0x40},
		{"blend: sourceOver\n", 0x40},
		{"blend: lighter\n", 0x80 + 0x40},
		{"blend: lighter\nopacity: 0.5\n", 0x80 + 0x20},
		{"blend: multiply\n", 0x80 * 0x40 / 255},
		{"blend: screen\n", 0x80 + 0x40 - 0x80*0x40/255},
		{"opacity: 0.5\n", (0x80 + 0x40) / 2},
	} {
		t.Run(fmt.Sprintf("%q", tc.quad), func(t *testing.T) {
			mats := map[string]string{
				"wall": "baseColor: \"#808080\"\nunlit: true\n",
				"quad": "baseColor: \"#404040\"\nunlit: true\n" + tc.quad,
			}
			objs := blendWallYAML + blendQuadYAML("quad", "quad", 0, 0)
			img := renderBlendScene(t, objs, mats, scenemodel.ShadingUnlit, w, h)
			if again := renderBlendScene(t, objs, mats, scenemodel.ShadingUnlit, w, h); !bytes.Equal(img.Pix, again.Pix) {
				t.Fatal("render is not deterministic across runs")
			}
			if c := img.RGBAAt(w/2, h/2); !nearGray(c, tc.want) {
				t.Errorf("center pixel %v, want gray %d", c, tc.want)
			}
			if c := img.RGBAAt(2, 2); !nearGray(c, 0x80) {
				t.Errorf("wall pixel %v, want gray %d", c, 0x80)
			}
		})
	}
}

// TestMaterialBlendSortsWithTransparentParts puts an additive quad behind a half-transparent black quad, in both declaration orders, and checks they compose back to front like every other blended part: the black quad halves the wall plus the additive light.
func TestMaterialBlendSortsWithTransparentParts(t *testing.T) {
	const w, h = 64, 36
	mats := map[string]string{
		"wall":  "baseColor: \"#808080\"\nunlit: true\n",
		"glow":  "baseColor: \"#404040\"\nunlit: true\nblend: lighter\n",
		"glass": "baseColor: \"#000000\"\nunlit: true\nopacity: 0.5\n",
	}
	glow, glass := blendQuadYAML("glow", "glow", 0, -1), blendQuadYAML("glass", "glass", 0, 0)
	for _, order := range []string{glow + glass, glass + glow} {
		img := renderBlendScene(t, blendWallYAML+order, mats, scenemodel.ShadingUnlit, w, h)
		if c := img.RGBAAt(w/2, h/2); !nearGray(c, (0x80+0x40)/2) {
			t.Errorf("center pixel %v, want gray %d (the glass over the glow over the wall)", c, (0x80+0x40)/2)
		}
	}
}

// TestMaterialBlendUnsetRendersAsBefore checks that blend: sourceOver and a blend mode 3D does not draw render a lit scene byte for byte as a material without blend does.
func TestMaterialBlendUnsetRendersAsBefore(t *testing.T) {
	const w, h = 64, 36
	render := func(extra string) *image.RGBA {
		mats := map[string]string{
			"wall":  "baseColor: \"#6080a0\"\n",
			"quad":  "baseColor: \"#c06030\"\nopacity: 0.6\n" + extra,
			"solid": "baseColor: \"#30c060\"\n" + extra,
		}
		return renderBlendScene(t, blendWallYAML+blendQuadYAML("quad", "quad", -1, 0)+blendQuadYAML("solid", "solid", 1.2, -0.5), mats, scenemodel.ShadingLit, w, h)
	}
	base := render("")
	for _, extra := range []string{"blend: sourceOver\n", "blend: overlay\n"} {
		if got := render(extra); !bytes.Equal(got.Pix, base.Pix) {
			t.Errorf("%q renders differently from a material without blend", extra)
		}
	}
}

// TestMaterialBlendGolden draws an additive, a multiply and a screen quad over a lit background and compares it with testdata/golden/material_blend_modes.png; UPDATE_GOLDEN=1 rewrites it.
func TestMaterialBlendGolden(t *testing.T) {
	const w, h = 64, 36
	mats := map[string]string{
		"wall":     "baseColor: \"#6080a0\"\nroughness: 0.8\n",
		"add":      "baseColor: \"#ff8020\"\nunlit: true\nblend: lighter\nopacity: 0.8\n",
		"multiply": "baseColor: \"#40c0ff\"\nblend: multiply\n",
		"screen":   "baseColor: \"#c040a0\"\nblend: screen\n",
	}
	objs := blendWallYAML + blendQuadYAML("add", "add", -2, 0) + blendQuadYAML("multiply", "multiply", 0, 0) + blendQuadYAML("screen", "screen", 2, 0)
	img := renderBlendScene(t, objs, mats, scenemodel.ShadingLit, w, h)
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "material_blend_modes"), img, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
}

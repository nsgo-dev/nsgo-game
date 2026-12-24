package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMaterialFromFileAlphaModes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rm         resource.Material
		wantMode   render3d.AlphaMode
		wantCutoff float32
		wantHash   bool
		wantAlpha  float32
	}{
		{
			name:       "omitted mode opaque default",
			rm:         resource.Material{BaseColor: "#ffffff"},
			wantMode:   render3d.AlphaOpaque,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "omitted mode opacity below 1 blends",
			rm:         resource.Material{BaseColor: "#ffffff", Opacity: f32Ptr(0.5)},
			wantMode:   render3d.AlphaBlend,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  0.5,
		},
		{
			name:       "omitted mode baseColor alpha below 1 blends",
			rm:         resource.Material{BaseColor: "rgba(255, 255, 255, 0.5)"},
			wantMode:   render3d.AlphaBlend,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  0.5,
		},
		{
			name:       "opaque mode ignores opacity below 1",
			rm:         resource.Material{BaseColor: "#ffffff", Opacity: f32Ptr(0.4), Alpha: resource.AlphaSettings{Mode: "opaque", Cutoff: f32Ptr(0.2)}},
			wantMode:   render3d.AlphaOpaque,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  0.4,
		},
		{
			name:       "cutout mode default cutoff 0.5",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout"}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode custom cutoff",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(0.3)}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0.3,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode zero cutoff",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(0)}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode full cutoff",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(1)}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 1,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode NaN cutoff defaults to 0.5",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(float32(math.NaN()))}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode negative cutoff clamps to 0",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(-0.25)}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "cutout mode cutoff above 1 clamps to 1",
			rm:         resource.Material{BaseColor: "#ffffff", Alpha: resource.AlphaSettings{Mode: "cutout", Cutoff: f32Ptr(float32(math.Inf(1)))}},
			wantMode:   render3d.AlphaMask,
			wantCutoff: 1,
			wantHash:   false,
			wantAlpha:  1,
		},
		{
			name:       "hash mode uses opaque pipeline with AlphaHash",
			rm:         resource.Material{BaseColor: "#ffffff", Opacity: f32Ptr(0.5), Alpha: resource.AlphaSettings{Mode: "hash", Cutoff: f32Ptr(0.2)}},
			wantMode:   render3d.AlphaOpaque,
			wantCutoff: 0.5,
			wantHash:   true,
			wantAlpha:  0.5,
		},
		{
			name:       "blend mode at alpha 1 becomes AlphaBlend",
			rm:         resource.Material{BaseColor: "#ffffff", Opacity: f32Ptr(1), Alpha: resource.AlphaSettings{Mode: "blend", Cutoff: f32Ptr(0.2)}},
			wantMode:   render3d.AlphaBlend,
			wantCutoff: 0.5,
			wantHash:   false,
			wantAlpha:  1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scenemodel.MaterialFromFile(&tc.rm)
			if got.AlphaMode != tc.wantMode {
				t.Errorf("AlphaMode = %v, want %v", got.AlphaMode, tc.wantMode)
			}
			if got.AlphaCutoff != tc.wantCutoff {
				t.Errorf("AlphaCutoff = %v, want %v", got.AlphaCutoff, tc.wantCutoff)
			}
			if got.AlphaHash != tc.wantHash {
				t.Errorf("AlphaHash = %v, want %v", got.AlphaHash, tc.wantHash)
			}
			if !(math.Abs(float64(got.BaseColor.W-tc.wantAlpha)) <= 0.01) {
				t.Errorf("BaseColor.W = %v, want %v", got.BaseColor.W, tc.wantAlpha)
			}
		})
	}
}

func TestAlphaModesDrawPipelineAndQueueBuckets(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/opaque.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\nalpha: {mode: opaque}\n")},
		"materials/cutout.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\ndoubleSided: true\nalpha: {mode: cutout, cutoff: 0.4}\n")},
		"materials/hash.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\nalpha: {mode: hash}\n")},
		"materials/blend.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\ndoubleSided: true\nalpha: {mode: blend}\n")},
	}
	const sceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: obj_opaque
        x: -3
        mesh: plane
        material: materials/opaque.material.yaml
      - id: obj_cutout
        x: -1
        mesh: plane
        material: materials/cutout.material.yaml
      - id: obj_hash
        x: 1
        mesh: plane
        material: materials/hash.material.yaml
      - id: obj_blend
        x: 3
        mesh: plane
        material: materials/blend.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	wantPipe := map[string]uint32{
		"obj_opaque": 0,
		"obj_cutout": 1,
		"obj_hash":   0,
		"obj_blend":  3,
	}
	wantBlend := map[string]render3d.BlendMode{
		"obj_opaque": render3d.BlendOpaque,
		"obj_cutout": render3d.BlendAlphaMask,
		"obj_hash":   render3d.BlendAlphaMask,
		"obj_blend":  render3d.BlendAlphaBlend,
	}

	items := built.AppendDrawItems(nil)
	if len(items) != 4 {
		t.Fatalf("len(AppendDrawItems) = %d, want 4", len(items))
	}
	for _, it := range items {
		d, p, ok := built.Part(it.ID)
		if !ok {
			t.Fatalf("built.Part(%d) = false", it.ID)
		}
		if got := scenemodel.DrawPipeline(p.Material); got != wantPipe[d.Object] || it.PipelineID != got {
			t.Errorf("%s PipelineID = %d (DrawPipeline=%d), want %d", d.Object, it.PipelineID, got, wantPipe[d.Object])
		}
		if it.Blend != wantBlend[d.Object] {
			t.Errorf("%s DrawItem.Blend = %v, want %v", d.Object, it.Blend, wantBlend[d.Object])
		}
	}

	var q render3d.Queue
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 6, Z: 8}, math3d.DegToRad(50), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	plan := q.Build(cam.ViewProj(), cam.Pos, items)
	if len(plan.Opaque) != 3 {
		t.Errorf("len(plan.Opaque) = %d, want 3 (opaque, cutout, hash)", len(plan.Opaque))
	}
	if len(plan.Transparent) != 1 {
		t.Errorf("len(plan.Transparent) = %d, want 1 (blend)", len(plan.Transparent))
	}
	if len(plan.Transparent) == 1 {
		d, _, _ := built.Part(plan.Transparent[0].ID)
		if d.Object != "obj_blend" {
			t.Errorf("plan.Transparent[0] = %q, want obj_blend", d.Object)
		}
	}
}

func TestAlphaModesOnModelOverride(t *testing.T) {
	for _, tc := range []struct {
		name       string
		matYAML    string
		wantMode   render3d.AlphaMode
		wantCutoff float32
		wantHash   bool
		wantPipe   uint32
		wantBlend  render3d.BlendMode
	}{
		{
			name:       "opaque",
			matYAML:    "type: material\nversion: 1\nopacity: 0.4\nalpha: {mode: opaque}\n",
			wantMode:   render3d.AlphaOpaque,
			wantCutoff: 0.5,
			wantHash:   false,
			wantPipe:   0,
			wantBlend:  render3d.BlendOpaque,
		},
		{
			name:       "cutout",
			matYAML:    "type: material\nversion: 1\ndoubleSided: true\nalpha: {mode: cutout, cutoff: 0.35}\n",
			wantMode:   render3d.AlphaMask,
			wantCutoff: 0.35,
			wantHash:   false,
			wantPipe:   1,
			wantBlend:  render3d.BlendAlphaMask,
		},
		{
			name:       "hash",
			matYAML:    "type: material\nversion: 1\nopacity: 0.5\nalpha: {mode: hash}\n",
			wantMode:   render3d.AlphaOpaque,
			wantCutoff: 0.5,
			wantHash:   true,
			wantPipe:   0,
			wantBlend:  render3d.BlendAlphaMask,
		},
		{
			name:       "blend",
			matYAML:    "type: material\nversion: 1\nalpha: {mode: blend}\n",
			wantMode:   render3d.AlphaBlend,
			wantCutoff: 0.5,
			wantHash:   false,
			wantPipe:   2,
			wantBlend:  render3d.BlendAlphaBlend,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := fstest.MapFS{
				"models/crate.glb":                 {Data: crateGLB(t)},
				"materials/override.material.yaml": {Data: []byte(tc.matYAML)},
			}
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{{
						ID:       "crate",
						Model:    "models/crate.glb",
						Material: "materials/override.material.yaml",
					}},
				}},
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			items := built.AppendDrawItems(nil)
			if len(items) == 0 {
				t.Fatal("model produced no draw items")
			}
			for _, it := range items {
				_, p, ok := built.Part(it.ID)
				if !ok {
					t.Fatalf("Part(%d) not found", it.ID)
				}
				m := p.Material
				if m.AlphaMode != tc.wantMode || m.AlphaCutoff != tc.wantCutoff || m.AlphaHash != tc.wantHash {
					t.Errorf("part Material alpha = (%v, %v, hash=%v), want (%v, %v, hash=%v)",
						m.AlphaMode, m.AlphaCutoff, m.AlphaHash, tc.wantMode, tc.wantCutoff, tc.wantHash)
				}
				if it.PipelineID != tc.wantPipe || it.Blend != tc.wantBlend {
					t.Errorf("DrawItem = (pipe=%d, blend=%v), want (pipe=%d, blend=%v)",
						it.PipelineID, it.Blend, tc.wantPipe, tc.wantBlend)
				}
			}
		})
	}
}

// alphaCutoutCardPNG builds a 64x64 texture with concentric alpha zones:
//   - outside radius 0.44: alpha = 0 (transparent)
//   - radius 0.34..0.44: alpha = 76 (~0.30, below 0.5 cutoff)
//   - radius 0.22..0.34: alpha = 179 (~0.70, above 0.5 cutoff)
//   - inside radius 0.22: alpha = 255 (opaque green leaf disc)
func alphaCutoutCardPNG(t *testing.T) []byte {
	t.Helper()
	const sz = 64
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			u := (float64(x)+0.5)/sz - 0.5
			v := (float64(y)+0.5)/sz - 0.5
			r := math.Hypot(u, v)
			var c color.NRGBA
			switch {
			case r < 0.22:
				c = color.NRGBA{R: 52, G: 184, B: 68, A: 255}
			case r < 0.34:
				c = color.NRGBA{R: 120, G: 214, B: 74, A: 179}
			case r < 0.44:
				c = color.NRGBA{R: 180, G: 224, B: 90, A: 76}
			default:
				c = color.NRGBA{R: 220, G: 60, B: 60, A: 0}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// alphaSplitBlendPNG builds a 16x16 texture whose left half has alpha 128 (~0.5)
// and right half has alpha 0, both with bright red RGB.
func alphaSplitBlendPNG(t *testing.T) []byte {
	t.Helper()
	const sz = 16
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			a := uint8(0)
			if x < sz/2 {
				a = 128
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 245, G: 48, B: 36, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func alphaBackdropCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3.2}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

func alphaBackdropLights() render3d.LightRig {
	return render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{X: 0.15, Y: -0.2, Z: -1}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2.2},
		},
	}
}

func renderAlphaScene(t *testing.T, sceneYAML string, fsys fstest.MapFS, shading scenemodel.Shading) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "alpha"})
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
	if _, err := r.Prepare(alphaBackdropCamera(), alphaBackdropLights()); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "alpha",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x11151d)}},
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

func colorDelta(a, b color.RGBA) int {
	d := 0
	for _, v := range [...]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
		if v < 0 {
			v = -v
		}
		if v > d {
			d = v
		}
	}
	return d
}

const alphaCardSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: backdrop
        posZ: -1.0
        rotX: 1.5707963
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/backdrop.material.yaml
      - id: card
        posZ: 0.0
        rotX: 1.5707963
        scaleX: 2.0
        scaleZ: 2.0
        mesh: plane
        material: materials/card.material.yaml
`

const backdropMatYAML = "type: material\nversion: 1\nbaseColor: '#2266dd'\nroughness: 0.9\ndoubleSided: true\n"

// TestAlphaCutoutGoldenRender renders a cutout textured quad in front of a blue backdrop, verifies pixels below cutoff show the backdrop and pixels above cutoff are opaque, and checks testdata/golden/material_alpha_cutout.png.
func TestAlphaCutoutGoldenRender(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/leaf.png":                {Data: alphaCutoutCardPNG(t)},
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml": {Data: []byte(
			"type: material\nversion: 1\ntexture: textures/leaf.png\nroughness: 0.9\ndoubleSided: true\nfilter: nearest\nalpha: {mode: cutout, cutoff: 0.5}\n",
		)},
	}
	cam := alphaBackdropCamera()
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		t.Run(shading.String(), func(t *testing.T) {
			img := renderAlphaScene(t, alphaCardSceneYAML, fsys, shading)
			// Reference backdrop color outside the card (card spans [-1, 1] at z=0).
			bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
			backdrop := img.RGBAAt(bx, by)
			if backdrop.B < 120 || backdrop.B <= backdrop.G {
				t.Fatalf("backdrop reference at (%d,%d) = %v, want strong blue", bx, by, backdrop)
			}

			// Corner of the card (alpha = 0) and sub-cutoff ring (radius 0.39, alpha ~0.30 < 0.5) must show the backdrop.
			for _, pt := range []struct {
				name string
				p    math3d.Vec3
			}{
				{"corner_alpha0", math3d.Vec3{X: 0.85, Y: 0.85, Z: 0}},
				{"ring_below_cutoff", math3d.Vec3{X: 0.78, Y: 0, Z: 0}},
			} {
				px, py := projectPoint(cam, pt.p)
				got := img.RGBAAt(px, py)
				if d := colorDelta(got, backdrop); d > 6 {
					t.Errorf("%s at (%d,%d) = %v, want backdrop %v (delta %d)", pt.name, px, py, got, backdrop, d)
				}
			}

			// Core (alpha = 1.0) and above-cutoff band (radius 0.28, alpha ~0.70 >= 0.5) must show opaque green, not backdrop blue.
			for _, pt := range []struct {
				name string
				p    math3d.Vec3
			}{
				{"core_alpha1", math3d.Vec3{X: 0, Y: 0, Z: 0}},
				{"band_above_cutoff", math3d.Vec3{X: 0.56, Y: 0, Z: 0}},
			} {
				px, py := projectPoint(cam, pt.p)
				got := img.RGBAAt(px, py)
				if got.G < 110 || got.G <= got.B+30 {
					t.Errorf("%s at (%d,%d) = %v, want opaque green leaf pixel", pt.name, px, py, got)
				}
			}

			if shading == scenemodel.ShadingLit {
				assertReference(t, gametest.GoldenPath("", "material_alpha_cutout"), img)
			}
		})
	}
}

// TestAlphaHashGoldenRender renders a hashed quad at opacity 0.5 in front of a blue backdrop, verifies a deterministic ~50% dither pattern with byte-identical repeated renders, and checks testdata/golden/material_alpha_hash.png.
func TestAlphaHashGoldenRender(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml": {Data: []byte(
			"type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\nroughness: 0.9\ndoubleSided: true\nalpha: {mode: hash}\n",
		)},
	}
	cam := alphaBackdropCamera()
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
		t.Run(shading.String(), func(t *testing.T) {
			img1 := renderAlphaScene(t, alphaCardSceneYAML, fsys, shading)
			img2 := renderAlphaScene(t, alphaCardSceneYAML, fsys, shading)
			if !bytes.Equal(img1.Pix, img2.Pix) {
				t.Fatal("two renders of the same hashed frame are not byte-identical")
			}

			bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
			backdrop := img1.RGBAAt(bx, by)

			// Render an opacity-1 opaque reference to know the exact kept quad color.
			refFS := fstest.MapFS{
				"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
				"materials/card.material.yaml":     {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 0.9\ndoubleSided: true\nalpha: {mode: opaque}\n")},
			}
			refImg := renderAlphaScene(t, alphaCardSceneYAML, refFS, shading)
			cx, cy := projectPoint(cam, math3d.Vec3{})
			keptRef := refImg.RGBAAt(cx, cy)

			// Sample an interior rectangle strictly inside the hashed quad.
			x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.7, Y: 0.7, Z: 0})
			x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.7, Y: -0.7, Z: 0})
			if x0 > x1 {
				x0, x1 = x1, x0
			}
			if y0 > y1 {
				y0, y1 = y1, y0
			}
			var discarded, kept, other int
			for y := y0; y <= y1; y++ {
				for x := x0; x <= x1; x++ {
					got := img1.RGBAAt(x, y)
					switch {
					case colorDelta(got, backdrop) <= 10:
						discarded++
					case colorDelta(got, keptRef) <= 18:
						kept++
					default:
						other++
					}
				}
			}
			if other != 0 {
				t.Errorf("%d interior pixels were neither backdrop (%v) nor opaque quad (%v); alpha hash must not alpha-blend", other, backdrop, keptRef)
			}
			total := discarded + kept
			if total == 0 {
				t.Fatal("no interior pixels sampled")
			}
			ratio := float64(discarded) / float64(total)
			if !(ratio >= 0.42) || !(ratio <= 0.58) {
				t.Errorf("discarded pixel ratio = %.3f (%d/%d), want ~0.50", ratio, discarded, total)
			}
			if shading == scenemodel.ShadingLit {
				assertReference(t, gametest.GoldenPath("", "material_alpha_hash"), img1)
			}
		})
	}
}

// TestAlphaBlendTexturedAtOpacityOne renders a blend textured quad with opacity 1 in front of a blue backdrop, verifying the texture's alpha blends over the backdrop and checking testdata/golden/material_alpha_blend.png.
func TestAlphaBlendTexturedAtOpacityOne(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/split.png":               {Data: alphaSplitBlendPNG(t)},
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml": {Data: []byte(
			"type: material\nversion: 1\ntexture: textures/split.png\nopacity: 1\nroughness: 0.9\ndoubleSided: true\nfilter: nearest\nalpha: {mode: blend}\n",
		)},
	}
	cam := alphaBackdropCamera()
	img := renderAlphaScene(t, alphaCardSceneYAML, fsys, scenemodel.ShadingLit)
	bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
	backdrop := img.RGBAAt(bx, by)

	// Right half of the quad has texture alpha 0 -> must match backdrop.
	rx, ry := projectPoint(cam, math3d.Vec3{X: 0.45, Y: 0, Z: 0})
	rightPix := img.RGBAAt(rx, ry)
	if d := colorDelta(rightPix, backdrop); d > 4 {
		t.Errorf("transparent right half at (%d,%d) = %v, want backdrop %v (delta %d)", rx, ry, rightPix, backdrop, d)
	}

	// Left half has red RGB at texture alpha ~0.5 -> must blend red over blue backdrop (significant R and B, neither pure backdrop nor pure opaque red).
	lx, ly := projectPoint(cam, math3d.Vec3{X: -0.45, Y: 0, Z: 0})
	leftPix := img.RGBAAt(lx, ly)
	if leftPix.R <= backdrop.R+40 {
		t.Errorf("blended left half at (%d,%d) = %v, want red contribution above backdrop %v", lx, ly, leftPix, backdrop)
	}
	if leftPix.B < backdrop.B/3 || leftPix.B >= backdrop.B-20 {
		t.Errorf("blended left half at (%d,%d) = %v, want partial blue backdrop %v showing through", lx, ly, leftPix, backdrop)
	}

	assertReference(t, gametest.GoldenPath("", "material_alpha_blend"), img)
}

// TestAlphaOpaqueIgnoresOpacityBelowOne verifies that alpha.mode: opaque renders fully opaque even when opacity < 1.
func TestAlphaOpaqueIgnoresOpacityBelowOne(t *testing.T) {
	fsysOpaqueLow := fstest.MapFS{
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml":     {Data: []byte("type: material\nversion: 1\nbaseColor: '#ee3322'\nopacity: 0.25\nroughness: 0.9\ndoubleSided: true\nalpha: {mode: opaque}\n")},
	}
	fsysOpaqueFull := fstest.MapFS{
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml":     {Data: []byte("type: material\nversion: 1\nbaseColor: '#ee3322'\nopacity: 1\nroughness: 0.9\ndoubleSided: true\nalpha: {mode: opaque}\n")},
	}
	imgLow := renderAlphaScene(t, alphaCardSceneYAML, fsysOpaqueLow, scenemodel.ShadingLit)
	imgFull := renderAlphaScene(t, alphaCardSceneYAML, fsysOpaqueFull, scenemodel.ShadingLit)
	cam := alphaBackdropCamera()
	cx, cy := projectPoint(cam, math3d.Vec3{})
	center := imgLow.RGBAAt(cx, cy)
	if center.R < 150 || center.R <= center.B+80 {
		t.Fatalf("alpha.mode=opaque center pixel = %v, want opaque red card", center)
	}
	if !bytes.Equal(imgLow.Pix, imgFull.Pix) {
		t.Fatalf("alpha.mode=opaque with opacity 0.25 differs from opacity 1 (center %v vs %v)", center, imgFull.RGBAAt(cx, cy))
	}
}

// TestAlphaHashOnLightmappedPart verifies that a lightmapped surface using alpha.mode: hash discards ~50% of pixels deterministically through render3d's PBR lightmap pipeline.
func TestAlphaHashOnLightmappedPart(t *testing.T) {
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	rgbm, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbm); err != nil {
		t.Fatal(err)
	}
	plane, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatal(err)
	}
	uv2, err := render3d.EncodeUV2Buffer(plane.UVs)
	if err != nil {
		t.Fatal(err)
	}
	const lmSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: backdrop
        posZ: -1.0
        rotX: 1.5707963
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/backdrop.material.yaml
      - id: card
        posZ: 0.0
        rotX: 1.5707963
        scaleX: 2.0
        scaleZ: 2.0
        mesh: plane
        material: materials/card.material.yaml
        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(lmSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/lm_alpha.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object: "card", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1,
			UV2: render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/lm_alpha.uv2.bin", VertexCount: len(plane.UVs)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml":     {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\nroughness: 0.9\ndoubleSided: true\nalpha: {mode: hash}\n")},
		"scenes/lm_alpha.scene.yaml":       {Data: []byte(lmSceneYAML)},
		"scenes/lm_alpha.lightmaps.yaml":   {Data: sidecar},
		"scenes/lm_alpha.lightmap_0.png":   {Data: lmPNG.Bytes()},
		"scenes/lm_alpha.uv2.bin":          {Data: uv2},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/lm_alpha.scene.yaml"})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("HasLightmaps() = false, want true")
	}

	cam := alphaBackdropCamera()
	img1 := renderSceneCamera(t, built, cam, renderWidth, renderHeight)
	img2 := renderSceneCamera(t, built, cam, renderWidth, renderHeight)
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("two lightmapped alpha-hash renders are not byte-identical")
	}
	bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
	backdrop := img1.RGBAAt(bx, by)

	x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.6, Y: 0.6, Z: 0})
	x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.6, Y: -0.6, Z: 0})
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	var discarded, kept int
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			got := img1.RGBAAt(x, y)
			if colorDelta(got, backdrop) <= 10 {
				discarded++
			} else if got.R > 120 && got.G > 120 && got.B > 120 {
				kept++
			} else {
				t.Fatalf("lightmapped hashed pixel (%d,%d) = %v, expected backdrop or lit card", x, y, got)
			}
		}
	}
	ratio := float64(discarded) / float64(discarded+kept)
	if !(ratio >= 0.42) || !(ratio <= 0.58) {
		t.Errorf("lightmapped hashed discard ratio = %.3f (%d/%d), want ~0.50", ratio, discarded, discarded+kept)
	}
}

// TestAlphaModesShadowParticipation verifies that cutout and hash parts cast directional shadows (opaque pass), while blend parts do not.
func TestAlphaModesShadowParticipation(t *testing.T) {
	const shadowSceneYAML = `version: 4
environment:
  ambientColor: '#222222'
  ambientIntensity: 1
layers:
  - name: level
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3.0
          shadows: true
      - id: ground
        scaleX: 16
        scaleZ: 8
        mesh: plane
        material: materials/ground.material.yaml
      - id: caster_cutout
        x: -3
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/cutout.material.yaml
      - id: caster_hash
        x: 0
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/hash.material.yaml
      - id: caster_blend
        x: 3
        y: 1.5
        scaleX: 1.5
        scaleZ: 1.5
        mesh: plane
        material: materials/blend.material.yaml
`
	fsys := fstest.MapFS{
		"materials/ground.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#cccccc'\nroughness: 0.9\n")},
		"materials/cutout.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\ndoubleSided: true\nalpha: {mode: cutout, cutoff: 0.5}\n")},
		"materials/hash.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\ndoubleSided: true\nalpha: {mode: hash}\n")},
		"materials/blend.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\ndoubleSided: true\nalpha: {mode: blend}\n")},
	}
	doc, err := sceneformat.Parse([]byte(shadowSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 3.5, Z: 10}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{Y: 0.2}, math3d.Vec3Up())

	img := renderSceneCamera(t, built, cam, renderWidth, renderHeight)
	lum := func(x, z float32) int {
		px, py := projectPoint(cam, math3d.Vec3{X: x, Y: 0, Z: z})
		if !image.Pt(px, py).In(img.Bounds()) {
			t.Fatalf("projected (%v,0,%v) -> (%d,%d) outside %v", x, z, px, py, img.Bounds())
		}
		c := img.RGBAAt(px, py)
		return int(c.R) + int(c.G) + int(c.B)
	}
	litGround := lum(-1.5, 0)
	underCutout := lum(-3, 0)
	underHash := lum(0, 0)
	underBlend := lum(3, 0)
	if litGround < 200 {
		t.Fatalf("unshadowed ground too dark: lit=%d", litGround)
	}
	if litGround-underCutout < 40 {
		t.Errorf("cutout caster did not darken ground: lit=%d underCutout=%d", litGround, underCutout)
	}
	if litGround-underHash < 40 {
		t.Errorf("hash caster did not darken ground: lit=%d underHash=%d", litGround, underHash)
	}
	if litGround-underBlend > 20 {
		t.Errorf("blend caster should not cast shadow: lit=%d underBlend=%d", litGround, underBlend)
	}
}

// TestAlphaHashComposesWithObjectIDAOVMaterialUnlitNormalMapAndSSR verifies that alpha-hashed surfaces preserve ObjectID in ShadingObjectID (visibility.z), discard consistently on Material.Unlit (shading: unlit), compose with normalMap + cull/depth state, and render cleanly with SSR enabled.
func TestAlphaHashComposesWithObjectIDAOVMaterialUnlitNormalMapAndSSR(t *testing.T) {
	t.Run("object_id_aov", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
			"materials/card.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\ndoubleSided: true\nalpha: {mode: hash}\n",
			)},
		}
		img := renderAlphaScene(t, alphaCardSceneYAML, fsys, scenemodel.ShadingObjectID)
		cam := alphaBackdropCamera()
		wantBackdrop := scenemodel.ObjectIDColor("backdrop")
		wantCard := scenemodel.ObjectIDColor("card")
		asRGBA := func(c core.Color) color.RGBA {
			return color.RGBA{R: uint8(c >> 24), G: uint8(c >> 16), B: uint8(c >> 8), A: uint8(c)}
		}
		bRGBA, cRGBA := asRGBA(wantBackdrop), asRGBA(wantCard)

		x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.7, Y: 0.7, Z: 0})
		x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.7, Y: -0.7, Z: 0})
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		var discarded, kept, other int
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				got := img.RGBAAt(x, y)
				switch got {
				case bRGBA:
					discarded++
				case cRGBA:
					kept++
				default:
					other++
				}
			}
		}
		if other != 0 {
			t.Fatalf("%d pixels had unexpected ObjectID color (want backdrop %v or card %v)", other, bRGBA, cRGBA)
		}
		ratio := float64(discarded) / float64(discarded+kept)
		if !(ratio >= 0.42) || !(ratio <= 0.58) {
			t.Errorf("ObjectID AOV hashed discard ratio = %.3f (%d/%d), want ~0.50", ratio, discarded, discarded+kept)
		}
	})

	t.Run("material_unlit_hash", func(t *testing.T) {
		fsys := fstest.MapFS{
			"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
			"materials/card.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\ndoubleSided: true\nshading: unlit\nalpha: {mode: hash}\n",
			)},
		}
		img := renderAlphaScene(t, alphaCardSceneYAML, fsys, scenemodel.ShadingLit)
		cam := alphaBackdropCamera()
		bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
		backdrop := img.RGBAAt(bx, by)
		x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.7, Y: 0.7, Z: 0})
		x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.7, Y: -0.7, Z: 0})
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		var discarded, kept int
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				got := img.RGBAAt(x, y)
				if colorDelta(got, backdrop) <= 10 {
					discarded++
				} else if got.R > 180 && got.G > 180 && got.B > 180 {
					kept++
				}
			}
		}
		total := discarded + kept
		if total == 0 {
			t.Fatal("no interior pixels sampled")
		}
		ratio := float64(discarded) / float64(total)
		if !(ratio >= 0.42) || !(ratio <= 0.58) {
			t.Errorf("Material.Unlit hashed discard ratio = %.3f (%d/%d), want ~0.50", ratio, discarded, total)
		}
	})

	t.Run("normal_map_cull_depth_and_ssr", func(t *testing.T) {
		// Flat tangent-space normal (128, 128, 255) encoded as PNG.
		nImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				nImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
			}
		}
		var nPNG bytes.Buffer
		if err := png.Encode(&nPNG, nImg); err != nil {
			t.Fatal(err)
		}
		const ssrSceneYAML = `version: 4
environment:
  ambientColor: '#ffffff'
  ambientIntensity: 0.4
  ssr:
    enabled: true
layers:
  - name: level
    objects:
      - id: cam
        posZ: 3.2
        camera:
          fov: 45
          near: 0.1
          far: 20
          current: true
      - id: sun
        rotX: -0.2
        light:
          kind: directional
          color: '#ffffff'
          intensity: 2.2
      - id: backdrop
        posZ: -1.0
        rotX: 1.5707963
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/backdrop.material.yaml
      - id: card
        posZ: 0.0
        rotX: 1.5707963
        scaleX: 2.0
        scaleZ: 2.0
        mesh: plane
        material: materials/card.material.yaml
`
		fsys := fstest.MapFS{
			"textures/flat_n.png":              {Data: nPNG.Bytes()},
			"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
			"materials/card.material.yaml": {Data: []byte(
				"type: material\nversion: 1\nbaseColor: '#ffffff'\nopacity: 0.5\nroughness: 0.2\nnormalMap: {texture: textures/flat_n.png, scale: 1}\ncull: none\ndepth: {write: on}\nalpha: {mode: hash}\n",
			)},
		}
		doc, err := sceneformat.Parse([]byte(ssrSceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{
			Width:  renderWidth,
			Height: renderHeight,
		})
		if err != nil {
			t.Fatalf("RenderImage with normalMap+hash+SSR: %v", err)
		}
		cam := alphaBackdropCamera()
		bx, by := projectPoint(cam, math3d.Vec3{X: 1.4, Y: 0, Z: 0})
		backdrop := img.RGBAAt(bx, by)
		x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.6, Y: 0.6, Z: 0})
		x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.6, Y: -0.6, Z: 0})
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		var discarded, kept int
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				got := img.RGBAAt(x, y)
				if colorDelta(got, backdrop) <= 14 {
					discarded++
				} else if got.R > 120 && got.G > 120 && got.B > 120 {
					kept++
				}
			}
		}
		if discarded == 0 || kept == 0 {
			t.Fatalf("normalMap+hash+SSR produced discarded=%d kept=%d, want both > 0", discarded, kept)
		}
	})
}

// thinLinesCardPNG builds a 128x128 texture of 1-texel-wide opaque green lines (horizontal, vertical and at several slopes) whose background has the same color at alpha 0, the shape of a foliage or fence card.
func thinLinesCardPNG(t *testing.T) []byte {
	t.Helper()
	const sz = 128
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2] = 52, 184, 68
	}
	lines := []struct {
		off, num, den int
		steep         bool
	}{
		{5, 0, 1, false}, {46, 0, 1, false}, {87, 0, 1, false},
		{13, 0, 1, true}, {58, 0, 1, true}, {99, 0, 1, true},
		{3, 1, 1, false}, {40, 2, 5, false}, {9, 3, 7, true}, {70, -1, 3, false},
	}
	for _, l := range lines {
		for i := range sz {
			j := ((l.off+i*l.num/l.den)%sz + sz) % sz
			x, y := i, j
			if l.steep {
				x, y = j, i
			}
			img.Pix[img.PixOffset(x, y)+3] = 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const distantCardSceneYAML = `version: 4
layers:
  - name: level
    objects:
      - id: backdrop
        posZ: -1.0
        rotX: 1.5707963
        scaleX: 6
        scaleZ: 6
        mesh: plane
        material: materials/backdrop.material.yaml
      - id: card
        rotX: 1.5707963
        scaleX: 0.5
        scaleZ: 0.5
        mesh: plane
        material: materials/card.material.yaml
`

// distantCardFS returns the files of distantCardSceneYAML with its card textured by thinLinesCardPNG and alpha set to alpha.
func distantCardFS(t *testing.T, alpha string) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"textures/lines.png":               {Data: thinLinesCardPNG(t)},
		"materials/backdrop.material.yaml": {Data: []byte(backdropMatYAML)},
		"materials/card.material.yaml":     {Data: []byte("type: material\nversion: 1\ntexture: textures/lines.png\ndoubleSided: true\nalpha: " + alpha + "\n")},
	}
}

// distantCardPixels counts the pixels of img strictly inside the distant card of distantCardSceneYAML seen by alphaBackdropCamera that do not show the backdrop, and the pixels inside it.
func distantCardPixels(t *testing.T, img *image.RGBA) (kept, total int) {
	t.Helper()
	cam := alphaBackdropCamera()
	x0, y0 := projectPoint(cam, math3d.Vec3{X: -0.25, Y: 0.25})
	x1, y1 := projectPoint(cam, math3d.Vec3{X: 0.25, Y: -0.25})
	// The card covers about 27x27 pixels for its 128x128 texture, so it samples mip levels 2 and 3.
	if w := x1 - x0; w < 20 || w > 34 {
		t.Fatalf("card spans %d pixels, want a distant card", w)
	}
	bx, by := projectPoint(cam, math3d.Vec3{X: 1.4})
	backdrop := img.RGBAAt(bx, by)
	for y := y0 + 1; y < y1; y++ {
		for x := x0 + 1; x < x1; x++ {
			total++
			if colorDelta(img.RGBAAt(x, y), backdrop) > 40 {
				kept++
			}
		}
	}
	return kept, total
}

// checkDistantCardKeepsLines checks that a fully drawn opaque card and a cutout card of thinLinesCardPNG keep about the share of pixels its lines cover.
func checkDistantCardKeepsLines(t *testing.T, opaqueImg, cutoutImg *image.RGBA) {
	t.Helper()
	opaque, total := distantCardPixels(t, opaqueImg)
	if opaque != total {
		t.Fatalf("opaque card shows %d of its %d pixels, want all", opaque, total)
	}
	cutout, _ := distantCardPixels(t, cutoutImg)
	// The lines cover about 7.6% of the texture; a box-filtered mip chain keeps almost none of them.
	if share := float64(cutout) / float64(total); !(share >= 0.04) || !(share <= 0.2) {
		t.Errorf("cutout card keeps %d of its %d pixels (%.3f), want about the 0.076 its lines cover", cutout, total, share)
	}
}

// TestAlphaCutoutDistantCardKeepsThinLines renders a cutout card of thin lines small enough to sample a coarse mip level and checks that the lines stay visible: the card's mip chain preserves the share of texels passing the cutoff, where a box-filtered chain averages the lines below it.
func TestAlphaCutoutDistantCardKeepsThinLines(t *testing.T) {
	checkDistantCardKeepsLines(t,
		renderAlphaScene(t, distantCardSceneYAML, distantCardFS(t, "{mode: opaque}"), scenemodel.ShadingUnlit),
		renderAlphaScene(t, distantCardSceneYAML, distantCardFS(t, "{mode: cutout, cutoff: 0.5}"), scenemodel.ShadingUnlit))
}

// TestAlphaCutoutLightmappedDistantCardKeepsThinLines is TestAlphaCutoutDistantCardKeepsThinLines for a card drawn through the PBR lightmap pipeline, which uploads its own copy of the base color texture.
func TestAlphaCutoutLightmappedDistantCardKeepsThinLines(t *testing.T) {
	sceneYAML := distantCardSceneYAML + "        lightmap:\n          static: true\n"
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 1, Y: 1, Z: 1}
	}
	rgbm, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var lmPNG bytes.Buffer
	if err := png.Encode(&lmPNG, rgbm); err != nil {
		t.Fatal(err)
	}
	plane, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatal(err)
	}
	uv2, err := render3d.EncodeUV2Buffer(plane.UVs)
	if err != nil {
		t.Fatal(err)
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/card.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object: "card", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1,
			UV2: render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/card.uv2.bin", VertexCount: len(plane.UVs)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	render := func(alpha string) *image.RGBA {
		t.Helper()
		fsys := distantCardFS(t, alpha)
		fsys["scenes/card.scene.yaml"] = &fstest.MapFile{Data: []byte(sceneYAML)}
		fsys["scenes/card.lightmaps.yaml"] = &fstest.MapFile{Data: sidecar}
		fsys["scenes/card.lightmap_0.png"] = &fstest.MapFile{Data: lmPNG.Bytes()}
		fsys["scenes/card.uv2.bin"] = &fstest.MapFile{Data: uv2}
		built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/card.scene.yaml"})
		if err != nil {
			t.Fatalf("BuildWith: %v", err)
		}
		if !built.HasLightmaps() {
			t.Fatal("HasLightmaps() = false, want true")
		}
		return renderSceneCamera(t, built, alphaBackdropCamera(), renderWidth, renderHeight)
	}
	checkDistantCardKeepsLines(t, render("{mode: opaque}"), render("{mode: cutout, cutoff: 0.5}"))
}

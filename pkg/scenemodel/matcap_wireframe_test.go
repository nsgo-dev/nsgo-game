package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func smUnitQuadMesh() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.7, Y: -0.7, Z: 0},
			{X: 0.7, Y: -0.7, Z: 0},
			{X: 0.7, Y: 0.7, Z: 0},
			{X: -0.7, Y: 0.7, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func smSolidMatcapImage(c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func smMakeFiveModeScene(matcapTex *render3d.GPUTexture, matcapImg image.Image, enableGlow bool) (*scenemodel.Built, *scene3d.Camera, render3d.LightRig) {
	root := scene3d.NewNode("root")
	quad := smUnitQuadMesh()

	type spec struct {
		name string
		x    float32
		z    float32
		mat  scenemodel.Material
	}
	specs := []spec{
		{
			// 1. Standard PBR lit red quad.
			name: "pbr",
			x:    -4.0,
			z:    0.0,
			mat: scenemodel.Material{
				Shading:   scenemodel.MaterialShadingDefault,
				BaseColor: math3d.Vec4{X: 1.0, Y: 0.1, Z: 0.05, W: 1.0},
				Roughness: 0.8,
			},
		},
		{
			// 2. Per-material Matcap (bright green matcap, ignores lights).
			name: "matcap",
			x:    -2.0,
			z:    0.0,
			mat: scenemodel.Material{
				Shading:     scenemodel.MaterialShadingMatcap,
				Matcap:      matcapTex,
				MatcapImage: matcapImg,
				BaseColor:   math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			},
		},
		{
			// 3. Per-material Wireframe (cyan edges, transparent interior over dark blue background).
			name: "wireframe",
			x:    0.0,
			z:    0.0,
			mat: scenemodel.Material{
				Wireframe:      true,
				WireframeColor: [4]float32{0.0, 1.0, 1.0, 1.0},
				WireframeWidth: 2.0,
			},
		},
		{
			// 4. Per-material Normal (+Z normal -> (128, 128, 255)).
			name: "normal",
			x:    2.0,
			z:    0.0,
			mat: scenemodel.Material{
				Shading:   scenemodel.MaterialShadingNormal,
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			},
		},
		{
			// 5. Per-material Depth (at view_z = 5.0 with depth range [1, 11] -> d=0.4 -> 1-d=0.6 -> ~153 gray).
			name: "depth",
			x:    4.0,
			z:    0.0,
			mat: scenemodel.Material{
				Shading:   scenemodel.MaterialShadingDepth,
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			},
		},
	}

	built := &scenemodel.Built{}
	built.Environment.ToneMap = render3d.ToneMapOptions{
		Operator: render3d.ToneMapNone,
		Exposure: 1,
	}
	// Front directional white light so the PBR object is cleanly lit.
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.15},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}
	if enableGlow {
		built.Environment.HasBloom = true
		built.Environment.Bloom = render3d.DefaultBloomConfig()
	}

	for i, s := range specs {
		node := scene3d.NewNode(s.name)
		node.SetPosition(math3d.Vec3{X: s.x, Y: 0, Z: s.z})
		root.AddChild(node)
		d := &scenemodel.Drawable{
			Node:   node,
			Object: s.name,
			Parts: []scenemodel.Part{{
				Mesh:       quad,
				MeshID:     uint32(i + 1),
				Material:   s.mat,
				MaterialID: uint32(i + 1),
			}},
		}
		built.Drawables = append(built.Drawables, d)
	}

	// Orthographic projection spanning X in [-5, +5], Y in [-1.5, +1.5] so all 5 side-by-side
	// quads sit at exact screen columns: x=-4 -> 10%, x=-2 -> 30%, x=0 -> 50%, x=+2 -> 70%, x=+4 -> 90%.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.0, 10.0/3.0, 1, 11)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	return built, cam, lights
}

func smSoftwarePassDesc(clear core.Color) gpu.RenderPassDesc {
	return gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: clear,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	}
}

func TestScenemodelMaterialShadingStrings(t *testing.T) {
	if scenemodel.MaterialShadingDefault != scenemodel.MaterialPBR {
		t.Fatalf("MaterialShadingDefault = %v, want MaterialPBR", scenemodel.MaterialShadingDefault)
	}
	cases := []struct {
		s    scenemodel.MaterialShading
		want string
	}{
		{scenemodel.MaterialPBR, "pbr"},
		{scenemodel.MaterialShadingDefault, "pbr"},
		{scenemodel.MaterialToon, "toon"},
		{scenemodel.MaterialShadingMatcap, "matcap"},
		{scenemodel.MaterialShadingNormal, "normal"},
		{scenemodel.MaterialShadingDepth, "depth"},
		{scenemodel.MaterialShading(99), "MaterialShading(99)"},
	}
	for _, tc := range cases {
		if got := tc.s.String(); got != tc.want {
			t.Errorf("%d.String() = %q, want %q", uint8(tc.s), got, tc.want)
		}
	}
}

func TestScenemodelPerMaterialFiveModesInLitScene(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const (
		width  = 250
		height = 75
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	greenMatcap := smSolidMatcapImage(color.NRGBA{R: 20, G: 235, B: 40, A: 255})
	built, cam, lights := smMakeFiveModeScene(nil, greenMatcap, false)

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.permat.five",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(width, height)
	r.SetDepthRange(1, 11)

	bg := core.RGB(0x101840) // Distinct dark navy background
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(bg))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	cy := height / 2

	// 1. PBR red object at x = -4 -> column 10% (px = 25): dominant red channel.
	pbrPx := img.RGBAAt(width*10/100, cy)
	if pbrPx.R < 150 || pbrPx.G > 110 || pbrPx.B > 100 {
		t.Errorf("PBR pixel = %v, want lit red", pbrPx)
	}

	// 2. Matcap green object at x = -2 -> column 30% (px = 75): bright green matcap.
	mcPx := img.RGBAAt(width*30/100, cy)
	if mcPx.G < 210 || mcPx.R > 45 || mcPx.B > 65 {
		t.Errorf("Matcap pixel = %v, want green matcap", mcPx)
	}

	// 3. Wireframe cyan object at x = 0 -> column 50% (px = 125):
	//    Center pixel sits directly on the quad diagonal edge -> bright cyan!
	wfEdgePx := img.RGBAAt(width*50/100, cy)
	if wfEdgePx.G < 180 || wfEdgePx.B < 180 || wfEdgePx.R > 40 {
		t.Errorf("Wireframe diagonal edge pixel = %v, want bright cyan", wfEdgePx)
	}
	//    Interior of upper-left triangle of wireframe quad (offset -6 px in X, -6 px in Y):
	//    must show the dark navy background through the open wireframe interior!
	wfIntPx := img.RGBAAt(width*50/100-7, cy-7)
	if wfIntPx.R > 30 || wfIntPx.G > 40 || wfIntPx.B < 45 || wfIntPx.B > 85 {
		t.Errorf("Wireframe interior pixel = %v, want dark navy background (~16,24,64)", wfIntPx)
	}

	// 4. Per-material Normal object at x = +2 -> column 70% (px = 175):
	//    Front-facing +Z normal (0, 0, 1) encodes to (0.5, 0.5, 1.0) -> (128, 128, 255).
	normPx := img.RGBAAt(width*70/100, cy)
	if math.Abs(float64(normPx.R)-128) > 4 || math.Abs(float64(normPx.G)-128) > 4 || normPx.B < 250 {
		t.Errorf("Per-material Normal pixel = %v, want (~128, ~128, 255)", normPx)
	}

	// 5. Per-material Depth object at x = +4 -> column 90% (px = 225):
	//    view_z = 5.0 in [1, 11] -> d = (5-1)/10 = 0.4 -> 1 - d = 0.6 -> (~153, ~153, ~153).
	depthPx := img.RGBAAt(width*90/100, cy)
	if math.Abs(float64(depthPx.R)-153) > 5 || math.Abs(float64(depthPx.G)-153) > 5 || math.Abs(float64(depthPx.B)-153) > 5 {
		t.Errorf("Per-material Depth pixel = %v, want (~153, ~153, ~153)", depthPx)
	}

	// Verify Close releases every GPU resource cleanly.
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if after := render3d.ResourceSummary(); after != baseSummary {
		t.Errorf("resource leak after Renderer.Close: got %+v, want %+v", after, baseSummary)
	}
}

func TestScenemodelPerMaterialHDRBloomSetShadingAndZeroLeaks(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const (
		width  = 200
		height = 60
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// Pre-uploaded MatCap GPUTexture passed directly on Material.Matcap.
	matcapTex, err := render3d.UploadTexture(nil, dev, smSolidMatcapImage(color.NRGBA{R: 30, G: 220, B: 50, A: 255}), render3d.TextureUpload{
		Label: "test.hdr.matcap",
		SRGB:  true,
	})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}

	built, cam, lights := smMakeFiveModeScene(matcapTex, nil, true)
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.permat.hdr",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer HDR bloom: %v", err)
	}
	r.SetViewport(width, height)
	r.SetDepthRange(1, 11)

	renderFrame := func(label string) *image.RGBA {
		r.BeginFrame()
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("%s Prepare: %v", label, err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("%s software renderer: %v", label, err)
		}
		return sr.Image()
	}

	// 1. Render in ShadingLit (HDR bloom target FormatRGBA16Float + tonemap resolve).
	imgLit := renderFrame("ShadingLit+Bloom")
	cy := height / 2
	if px := imgLit.RGBAAt(width*30/100, cy); px.G < 140 {
		t.Errorf("HDR bloom Matcap pixel = %v, want bright green", px)
	}
	if px := imgLit.RGBAAt(width*50/100, cy); px.G < 140 || px.B < 140 {
		t.Errorf("HDR bloom Wireframe edge pixel = %v, want bright cyan", px)
	}
	if px := imgLit.RGBAAt(width*70/100, cy); px.B < 150 {
		t.Errorf("HDR bloom Normal pixel = %v, want strong blue normal", px)
	}
	if px := imgLit.RGBAAt(width*90/100, cy); px.R < 100 || px.G < 100 || px.B < 100 {
		t.Errorf("HDR bloom Depth pixel = %v, want visible gray depth", px)
	}

	// 2. Switch to ShadingUnlit (bypasses bloomPost -> targets caller FormatRGBA8Unorm directly!).
	//    Per-material pipelines must re-key on colorFormatFor(ShadingUnlit) with zero format mismatch!
	if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
		t.Fatalf("SetShading(ShadingUnlit): %v", err)
	}
	imgUnlit := renderFrame("ShadingUnlit")
	if px := imgUnlit.RGBAAt(width*30/100, cy); px.G < 180 {
		t.Errorf("ShadingUnlit Matcap pixel = %v, want bright green", px)
	}
	if px := imgUnlit.RGBAAt(width*70/100, cy); math.Abs(float64(px.R)-128) > 5 || px.B < 245 {
		t.Errorf("ShadingUnlit Normal pixel = %v, want (~128,~128,255)", px)
	}

	// 3. Switch back to ShadingLit and test SetScissorRect clipping (right half clipped out).
	if err := r.SetShading(scenemodel.ShadingLit); err != nil {
		t.Fatalf("SetShading(ShadingLit): %v", err)
	}
	r.SetScissorRect(0, 0, width/2, height)
	imgScissor := renderFrame("ShadingLit+Scissor")
	r.ClearScissorRect()
	if px := imgScissor.RGBAAt(width*90/100, cy); px.R > 5 || px.G > 5 || px.B > 5 {
		t.Errorf("ScissorRect failed to clip depth object at x=90%%: got %v, want black", px)
	}
	if px := imgScissor.RGBAAt(width*30/100, cy); px.G < 120 {
		t.Errorf("ScissorRect unexpectedly clipped matcap object at x=30%%: got %v", px)
	}

	// 4. Close everything and assert zero GPU resource leaks.
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	_ = matcapTex.Close()
	if after := render3d.ResourceSummary(); after != baseSummary {
		t.Errorf("resource leak after HDR+SetShading+Close: got %+v, want %+v", after, baseSummary)
	}
}

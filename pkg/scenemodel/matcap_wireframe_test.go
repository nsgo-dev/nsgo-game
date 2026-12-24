package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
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
	if !(math.Abs(float64(normPx.R)-128) <= 4) || !(math.Abs(float64(normPx.G)-128) <= 4) || normPx.B < 250 {
		t.Errorf("Per-material Normal pixel = %v, want (~128, ~128, 255)", normPx)
	}

	// 5. Per-material Depth object at x = +4 -> column 90% (px = 225):
	//    view_z = 5.0 in [1, 11] -> d = (5-1)/10 = 0.4 -> 1 - d = 0.6 -> (~153, ~153, ~153).
	depthPx := img.RGBAAt(width*90/100, cy)
	if !(math.Abs(float64(depthPx.R)-153) <= 5) || !(math.Abs(float64(depthPx.G)-153) <= 5) || !(math.Abs(float64(depthPx.B)-153) <= 5) {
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
	if px := imgUnlit.RGBAAt(width*70/100, cy); !(math.Abs(float64(px.R)-128) <= 5) || px.B < 245 {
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

// nonComparableImage is an image.Image whose concrete type contains a slice,
// making it non-comparable in Go to ensure Renderer never panics using it as a map key.
type nonComparableImage struct {
	tag   []byte
	inner *image.NRGBA
}

func (n nonComparableImage) ColorModel() color.Model { return n.inner.ColorModel() }
func (n nonComparableImage) Bounds() image.Rectangle { return n.inner.Bounds() }
func (n nonComparableImage) At(x, y int) color.Color { return n.inner.At(x, y) }

func TestScenemodelPerMaterialDynamicAddRemoveAndNonComparableImage(t *testing.T) {
	const sz = 64
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	baseBuilt := &scenemodel.Built{}
	baseBuilt.Environment.ToneMap = render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		Label:       "test.permat.dynamic",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(sz, sz)

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 3, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})
	lights := render3d.LightRig{}

	// Warm up baseline renderer resources with one empty frame.
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare base: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	// Add dynamic parts with wireframe, comparable MatcapImage, and non-comparable MatcapImage.
	compImg := smSolidMatcapImage(color.NRGBA{R: 240, G: 60, B: 40, A: 255})
	nonCompImg := nonComparableImage{
		tag:   []byte("nc"),
		inner: smSolidMatcapImage(color.NRGBA{R: 40, G: 230, B: 60, A: 255}),
	}
	makeDynBuilt := func(mat scenemodel.Material, x float32) *scenemodel.Built {
		n := scene3d.NewNode("dyn")
		n.SetPosition(math3d.Vec3{X: x})
		q := smUnitQuadMesh()
		return &scenemodel.Built{
			Drawables: []*scenemodel.Drawable{{
				Node:   n,
				Object: "dyn",
				Parts: []scenemodel.Part{{
					Mesh:       q,
					MeshID:     1,
					Material:   mat,
					MaterialID: 1,
				}},
			}},
		}
	}

	hWire, err := r.Add(makeDynBuilt(scenemodel.Material{Wireframe: true, WireframeColor: [4]float32{1, 1, 0, 1}}, -0.8))
	if err != nil {
		t.Fatalf("Add wireframe: %v", err)
	}
	hComp, err := r.Add(makeDynBuilt(scenemodel.Material{Shading: scenemodel.MaterialShadingMatcap, MatcapImage: compImg}, 0))
	if err != nil {
		t.Fatalf("Add comparable matcap: %v", err)
	}
	hNonComp, err := r.Add(makeDynBuilt(scenemodel.Material{Shading: scenemodel.MaterialShadingMatcap, MatcapImage: nonCompImg}, 0.8))
	if err != nil {
		t.Fatalf("Add non-comparable matcap: %v", err)
	}

	// Render so lazy pipelines, wireframe mesh, and MatcapImage textures are created.
	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare dynamic: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	// Verify non-comparable MatcapImage actually rendered green at right side.
	if px := sr.Image().RGBAAt(sz*78/100, sz/2); px.G < 180 {
		t.Errorf("non-comparable MatcapImage pixel = %v, want bright green", px)
	}

	// Record GPU resource counts while dynamic parts are live (after lazy pipelines exist).
	liveWithParts := render3d.ResourceSummary()

	// Remove all three dynamic handles: wireframe mesh + both MatcapImage textures must be released!
	r.Remove(hWire)
	r.Remove(hComp)
	r.Remove(hNonComp)
	r.BeginFrame()

	afterRemove := render3d.ResourceSummary()
	if afterRemove.TextureCount >= liveWithParts.TextureCount {
		t.Errorf("MatcapImage textures leaked after Remove: before=%d after=%d", liveWithParts.TextureCount, afterRemove.TextureCount)
	}
	if afterRemove.BufferCount >= liveWithParts.BufferCount {
		t.Errorf("GPUWireframeMesh buffer leaked after Remove: before=%d after=%d", liveWithParts.BufferCount, afterRemove.BufferCount)
	}

	// Repeat add/remove cycle and ensure zero cumulative growth.
	h2, err := r.Add(makeDynBuilt(scenemodel.Material{Wireframe: true, WireframeColor: [4]float32{0, 1, 1, 1}}, 0))
	if err != nil {
		t.Fatalf("Add 2: %v", err)
	}
	r.BeginFrame()
	_, _ = r.Prepare(cam, lights)
	enc = dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	r.Remove(h2)
	r.BeginFrame()
	afterSecond := render3d.ResourceSummary()
	if afterSecond != afterRemove {
		t.Errorf("cumulative leak across Add/Remove cycles: after1=%+v after2=%+v", afterRemove, afterSecond)
	}
}

func TestScenemodelPerMaterialSkinnedAndLODAndSanitization(t *testing.T) {
	const (
		width  = 160
		height = 64
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// 1. Skinned mesh test: bind pose is centered at X = -2, joint moves it to X = +2!
	//    If GPU skinning hijacked it or wireframe ignored skin.pos, it would render at X = -2 (bind pose) instead of X = +2.
	for _, tc := range []struct {
		name string
		mat  scenemodel.Material
		want func(c color.RGBA) bool
	}{
		{
			name: "SkinnedWireframe",
			mat:  scenemodel.Material{Wireframe: true, WireframeColor: [4]float32{0, 1, 1, 1}, WireframeWidth: -3.0}, // negative width -> sanitized to default 1.5!
			want: func(c color.RGBA) bool { return c.G > 160 && c.B > 160 },
		},
		{
			name: "SkinnedMatcap",
			mat:  scenemodel.Material{Shading: scenemodel.MaterialShadingMatcap, BaseColor: math3d.Vec4{X: 0.2, Y: 0.9, Z: 0.2, W: float32(math.NaN())}},
			want: func(c color.RGBA) bool { return c.G > 180 },
		},
		{
			name: "SkinnedNormal",
			mat:  scenemodel.Material{Shading: scenemodel.MaterialShadingNormal},
			want: func(c color.RGBA) bool { return c.B > 240 && math.Abs(float64(c.R)-128) <= 6 },
		},
		{
			name: "SkinnedDepth",
			mat:  scenemodel.Material{Shading: scenemodel.MaterialShadingDepth},
			want: func(c color.RGBA) bool { return c.R > 120 && c.G > 120 && c.B > 120 },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := scene3d.NewNode("root")
			meshNode := scene3d.NewNode("mesh")
			jointNode := scene3d.NewNode("joint0")
			root.AddChild(meshNode)
			root.AddChild(jointNode)

			// Bind pose quad centered at X = -2.
			q := smUnitQuadMesh()
			for i := range q.Positions {
				q.Positions[i].X -= 2
			}
			// Inverse bind undoes bind pose (identity since joint bind is at origin);
			// now move jointNode to X = +4 -> posed quad lands at X = -2 + 4 = +2!
			jointNode.SetPosition(math3d.Vec3{X: 4})
			skin := &scenemodel.Skin{
				Name:        "skin",
				Joints:      []*scene3d.Node{jointNode},
				InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
			}
			partSkin := &scenemodel.PartSkin{
				Joints:  [][4]uint16{{0}, {0}, {0}, {0}},
				Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
			}
			built := &scenemodel.Built{
				Drawables: []*scenemodel.Drawable{{
					Node:   meshNode,
					Object: tc.name,
					Skin:   skin,
					Parts: []scenemodel.Part{{
						Mesh:       q,
						MeshID:     1,
						Material:   tc.mat,
						MaterialID: 1,
						Skin:       partSkin,
					}},
				}},
			}
			built.Environment.ToneMap = render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}

			r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
				Label:       "test." + tc.name,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth24Plus,
			})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			defer func() { _ = r.Close() }()
			r.SetViewport(width, height)
			r.SetDepthRange(1, 11)

			// Ortho spans X in [-4, +4] -> X=-2 is at 25% width, X=+2 is at 75% width.
			cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.2, 8.0/3.2, 1, 11)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

			r.BeginFrame()
			if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			img := sr.Image()
			// Old bind-pose location (X = -2 -> 25% width) must be empty black!
			bindPx := img.RGBAAt(width*25/100, height/2)
			if bindPx.R > 5 || bindPx.G > 5 || bindPx.B > 5 {
				t.Errorf("%s stuck at bind pose (x=-2): got %v, want black", tc.name, bindPx)
			}
			// New posed location (X = +2 -> 75% width) must have the rendered geometry!
			posedPx := img.RGBAAt(width*75/100, height/2)
			if !tc.want(posedPx) {
				t.Errorf("%s missing at posed location (x=+2): got %v", tc.name, posedPx)
			}
		})
	}

	// 2. Wireframe LOD > 0 selection test:
	//    LOD 0 is centered at X = -2; LOD 1 is centered at X = +2 with MinScreenRatio = 0.0
	//    while LOD 0 has MinScreenRatio = 0.99 so the camera selects LOD 1!
	t.Run("WireframeLODSelection", func(t *testing.T) {
		node := scene3d.NewNode("lod_wf")
		lod0 := smUnitQuadMesh()
		for i := range lod0.Positions {
			lod0.Positions[i].X -= 2
		}
		lod1 := smUnitQuadMesh()
		for i := range lod1.Positions {
			lod1.Positions[i].X += 2
		}
		built := &scenemodel.Built{
			Drawables: []*scenemodel.Drawable{{
				Node:   node,
				Object: "lod_wf",
				Parts: []scenemodel.Part{{
					Mesh:   lod0,
					MeshID: 1,
					Material: scenemodel.Material{
						Wireframe:      true,
						WireframeColor: [4]float32{1, 0, 1, 1},
						WireframeWidth: 2.0,
					},
					MaterialID: 1,
					LODs: []scenemodel.PartLOD{
						{Mesh: lod0, MeshID: 1, MinScreenRatio: 0.99},
						{Mesh: lod1, MeshID: 2, MinScreenRatio: 0.0},
					},
				}},
			}},
		}
		built.Environment.ToneMap = render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}

		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:        "test.wf.lod",
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			LODCrossFade: 0.1,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(width, height)

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 8}, 50*math.Pi/180, float32(width)/float32(height), 0.1, 100)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

		r.BeginFrame()
		if _, err := r.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		// Scan right half vs left half for magenta wireframe pixels: LOD 1 sits on the right half (+X)!
		var leftHits, rightHits int
		for y := range height {
			for x := range width {
				px := img.RGBAAt(x, y)
				if px.R > 150 && px.B > 150 && px.G < 40 {
					if x < width/2 {
						leftHits++
					} else {
						rightHits++
					}
				}
			}
		}
		if rightHits == 0 || leftHits > 0 {
			t.Errorf("Wireframe LOD 1 selection failed: leftHits=%d rightHits=%d, want leftHits=0 rightHits>0", leftHits, rightHits)
		}
	})
}

func TestScenemodelPerMaterialInteractions(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const (
		width  = 160
		height = 64
	)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	root := scene3d.NewNode("root")
	quad := smUnitQuadMesh()

	// 1. AlphaBlend translucent Matcap (alpha 0.5 red over white opaque background quad at X = -2).
	bgNode := scene3d.NewNode("bg_quad")
	bgNode.SetPosition(math3d.Vec3{X: -2, Z: -1})
	root.AddChild(bgNode)

	blendNode := scene3d.NewNode("blend_mc")
	blendNode.SetPosition(math3d.Vec3{X: -2, Z: 0})
	root.AddChild(blendNode)

	// 2. Transmissive material (Transmission: 0.9) overridden with Wireframe: true at X = 0.
	transWireNode := scene3d.NewNode("trans_wf")
	transWireNode.SetPosition(math3d.Vec3{X: 0, Z: 0})
	root.AddChild(transWireNode)

	// 3. Per-material Matcap shadow caster at X = +2.
	casterNode := scene3d.NewNode("caster_mc")
	casterNode.SetPosition(math3d.Vec3{X: 2, Z: 0})
	root.AddChild(casterNode)

	// 4. Local FogVolume enclosing the scene + directional shadow-casting light.
	fogNode := scene3d.NewNode("fog")
	fogNode.SetScale(math3d.Vec3{X: 10, Y: 10, Z: 10})
	root.AddChild(fogNode)
	fogDens := float32(0.05)

	sunNode := scene3d.NewNode("sun")
	root.AddChild(sunNode)
	sunIntensity := float32(2.0)

	built := &scenemodel.Built{
		Lights: []*scenemodel.Light{{
			Node:   sunNode,
			Object: "sun",
			Doc: sceneformat.LightDoc{
				Kind:      sceneformat.LightDirectional,
				Intensity: &sunIntensity,
				Shadows:   true,
			},
		}},
		Drawables: []*scenemodel.Drawable{
			{
				Node:   bgNode,
				Object: "bg_quad",
				Parts: []scenemodel.Part{{
					Mesh:   quad,
					MeshID: 1,
					Material: scenemodel.Material{
						Unlit:     true,
						BaseColor: math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1},
					},
					MaterialID: 1,
				}},
			},
			{
				Node:   blendNode,
				Object: "blend_mc",
				Parts: []scenemodel.Part{{
					Mesh:   quad,
					MeshID: 1,
					Material: scenemodel.Material{
						Shading:   scenemodel.MaterialShadingMatcap,
						BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 0.5},
						AlphaMode: render3d.AlphaBlend,
					},
					MaterialID: 2,
				}},
			},
			{
				Node:   transWireNode,
				Object: "trans_wf",
				Parts: []scenemodel.Part{{
					Mesh:   quad,
					MeshID: 1,
					Material: scenemodel.Material{
						Transmission:   0.9,
						Wireframe:      true,
						WireframeColor: [4]float32{0, 1, 0, 1},
						WireframeWidth: 2.0,
					},
					MaterialID: 3,
				}},
			},
			{
				Node:   casterNode,
				Object: "caster_mc",
				Shadow: render3d.ShadowOn,
				Parts: []scenemodel.Part{{
					Mesh:   quad,
					MeshID: 1,
					Material: scenemodel.Material{
						Shading:   scenemodel.MaterialShadingMatcap,
						BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1},
					},
					MaterialID: 4,
				}},
			},
		},
		FogVolumes: []*scenemodel.FogVolume{{
			Node:   fogNode,
			Object: "fog",
			Doc: sceneformat.FogVolumeDoc{
				Shape:   sceneformat.FogVolumeBox,
				Density: &fogDens,
				Color:   "#ffffff",
			},
		}},
	}
	built.Environment.ToneMap = render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.permat.interactions",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(width, height)
	r.SetDepthRange(1, 11)

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.0, 7.5/3.0, 1, 11)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Y: 1})

	// Render with shadows + fog volumes + AlphaBlend Matcap + Transmissive Wireframe override.
	r.BeginFrame()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if !r.ShadowInfo().Directional.Active {
		t.Errorf("expected directional shadow map to be active for ShadowOn per-material caster")
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	cy := height / 2
	// AlphaBlend red (0.5) over blue background at X = -2 (~23% width) -> purple (both R > 80 and B > 80).
	blendPx := img.RGBAAt(width*23/100, cy)
	if blendPx.R < 80 || blendPx.B < 80 {
		t.Errorf("AlphaBlend Matcap over blue bg = %v, want blended purple (R>80, B>80)", blendPx)
	}
	// Transmissive material with Wireframe: true at X = 0 (50% width) must render green diagonal wireframe edge!
	transWfPx := img.RGBAAt(width/2, cy)
	if transWfPx.G < 160 {
		t.Errorf("Transmissive+Wireframe edge pixel = %v, want bright green", transWfPx)
	}

	// Scene-wide ShadingNormal must override per-material Matcap/Wireframe!
	if err := r.SetShading(scenemodel.ShadingNormal); err != nil {
		t.Fatalf("SetShading(ShadingNormal): %v", err)
	}
	r.BeginFrame()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene ShadingNormal: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x808080)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer ShadingNormal: %v", err)
	}
	// All parts (including the Matcap caster at X = +2 -> ~77% width) must output normal blue (~128, ~128, 255).
	normPx := sr.Image().RGBAAt(width*77/100, cy)
	if !(math.Abs(float64(normPx.R)-128) <= 6) || normPx.B < 245 {
		t.Errorf("scene-wide ShadingNormal did not override per-material Matcap: got %v, want (~128,~128,255)", normPx)
	}

	// Scene-wide ShadingDepth must override per-material Matcap/Wireframe!
	if err := r.SetShading(scenemodel.ShadingDepth); err != nil {
		t.Fatalf("SetShading(ShadingDepth): %v", err)
	}
	r.BeginFrame()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene ShadingDepth: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	depthPx := sr.Image().RGBAAt(width*77/100, cy)
	if !(math.Abs(float64(depthPx.R)-153) <= 6) || !(math.Abs(float64(depthPx.G)-153) <= 6) || !(math.Abs(float64(depthPx.B)-153) <= 6) {
		t.Errorf("scene-wide ShadingDepth did not override per-material Matcap: got %v, want (~153,~153,~153)", depthPx)
	}

	// SetOverrideMaterial must override per-material Matcap/Wireframe in ShadingLit!
	if err := r.SetShading(scenemodel.ShadingLit); err != nil {
		t.Fatalf("SetShading(ShadingLit): %v", err)
	}
	cm, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "test.override",
		Language:     render3d.ShaderWGSL,
		Source:       overrideSolidWGSL,
		CameraLayout: r.CameraLayout(),
		DrawLayout:   r.DrawLayout(),
		Params: []render3d.ShaderParamDesc{
			{Name: "tint", Kind: render3d.ParamColor, Default: core.RGB(0xff00ff)},
		},
		Cull:        gpu.CullNone,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	r.SetOverrideMaterial(cm)
	r.BeginFrame()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene OverrideMaterial: %v", err)
	}
	enc = dev.BeginEncoder()
	r.RecordScene(enc, smSoftwarePassDesc(core.RGB(0x000000)))
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	overPx := sr.Image().RGBAAt(width*77/100, cy)
	if overPx.R < 220 || overPx.B < 220 || overPx.G > 30 {
		t.Errorf("SetOverrideMaterial did not override per-material Matcap: got %v, want magenta", overPx)
	}
	r.SetOverrideMaterial(nil)
	_ = cm.Close()

	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if after := render3d.ResourceSummary(); after != baseSummary {
		t.Errorf("resource leak after interactions test: got %+v, want %+v", after, baseSummary)
	}
}

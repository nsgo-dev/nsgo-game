package scenemodel_test

import (
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func buildSingleQuadScene(name string, halfW, halfH, z float32, mat scenemodel.Material, smoothNormals bool) *scenemodel.Built {
	nL := math3d.Vec3{Z: 1}
	nR := math3d.Vec3{Z: 1}
	if smoothNormals {
		nL = math3d.Vec3{X: -0.9, Y: 0, Z: 0.4}.Norm()
		nR = math3d.Vec3{X: 0.9, Y: 0, Z: 0.4}.Norm()
	}
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: -halfH, Z: z},
			{X: halfW, Y: -halfH, Z: z},
			{X: halfW, Y: halfH, Z: z},
			{X: -halfW, Y: halfH, Z: z},
		},
		Normals: []math3d.Vec3{nL, nR, nR, nL},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	root := scene3d.NewNode("root")
	node := scene3d.NewNode(name)
	root.AddChild(node)
	return &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Object: name,
			Node:   node,
			Parts:  []scenemodel.Part{{Mesh: mesh, Material: mat}},
		}},
	}
}

func renderStateOrthoCamera() *scene3d.Camera {
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return cam
}

func absDiff8(a, b uint8) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

// TestRenderStateStencilPortalSceneModel verifies ColorWriteNone + StencilReplace
// followed by CompareEqual draw on scenemodel.Renderer.
func TestRenderStateStencilPortalSceneModel(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24PlusStencil8)
	defer sr.Close()
	dev := sr.Device()

	dwFalse := false
	maskFace := gpu.StencilFaceState{
		Compare:     gpu.CompareAlways,
		FailOp:      gpu.StencilKeep,
		DepthFailOp: gpu.StencilKeep,
		PassOp:      gpu.StencilReplace,
	}
	portalFace := gpu.StencilFaceState{
		Compare:     gpu.CompareEqual,
		FailOp:      gpu.StencilKeep,
		DepthFailOp: gpu.StencilKeep,
		PassOp:      gpu.StencilKeep,
	}

	// Draw mask quad first (RenderQueueOffset -1), then full-screen portal quad (RenderQueueOffset +1).
	maskMat := scenemodel.Material{
		BaseColor:         math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1},
		Unlit:             true,
		NoToneMap:         true,
		RenderQueueOffset: -1,
		RenderState: render3d.PipelineRenderState{
			NoColorWrite: true,
			DepthWrite:   &dwFalse,
			Stencil: render3d.StencilState{
				Front:     maskFace,
				Back:      maskFace,
				ReadMask:  0xFF,
				WriteMask: 0xFF,
				Reference: 1,
			},
		},
	}
	portalMat := scenemodel.Material{
		BaseColor:         math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Unlit:             true,
		NoToneMap:         true,
		RenderQueueOffset: 1,
		RenderState: render3d.PipelineRenderState{
			DepthCompare: gpu.CompareAlways,
			DepthWrite:   &dwFalse,
			Stencil: render3d.StencilState{
				Front:     portalFace,
				Back:      portalFace,
				ReadMask:  0xFF,
				WriteMask: 0x00,
				Reference: 1,
			},
		},
	}

	root := scene3d.NewNode("root")
	maskNode := scene3d.NewNode("mask")
	portalNode := scene3d.NewNode("portal")
	root.AddChild(maskNode)
	root.AddChild(portalNode)

	makeMesh := func(hw, hh float32) render3d.Mesh {
		return render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -hw, Y: -hh, Z: 0},
				{X: hw, Y: -hh, Z: 0},
				{X: hw, Y: hh, Z: 0},
				{X: -hw, Y: hh, Z: 0},
			},
			Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
	}
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{Object: "mask", Node: maskNode, Parts: []scenemodel.Part{{Mesh: makeMesh(0.5, 0.5), MeshID: 0, Material: maskMat, MaterialID: 0}}},
			{Object: "portal", Node: portalNode, Parts: []scenemodel.Part{{Mesh: makeMesh(1.0, 1.0), MeshID: 1, Material: portalMat, MaterialID: 1}}},
		},
	}

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "stencil.portal",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24PlusStencil8,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	}()

	if _, err := r.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x102030)}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1,
			StencilLoadOp: gpu.LoadClear, StencilStoreOp: gpu.StoreDiscard, ClearStencil: 0,
		},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	center := img.RGBAAt(w/2, h/2)
	corner := img.RGBAAt(2, 2)
	if center.R < 240 || center.G > 10 || center.B > 10 {
		t.Fatalf("portal center = %v, want bright red", center)
	}
	if corner.R != 0x10 || corner.G != 0x20 || corner.B != 0x30 {
		t.Fatalf("outside portal corner = %v, want background (16,32,48)", corner)
	}
}

// TestRenderStateBlendsAndDepthBiasSceneModel verifies PremultipliedAlpha, Subtractive,
// custom BlendState + BlendConstant, DepthCompare, and hardware DepthBias on scenemodel.Renderer.
func TestRenderStateBlendsAndDepthBiasSceneModel(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	drawOne := func(t *testing.T, mat scenemodel.Material, clearHex uint32) color.RGBA {
		t.Helper()
		built := buildSingleQuadScene("q", 1, 1, 0, mat, false)
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "blend.rs",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
			t.Fatalf("SetShading: %v", err)
		}
		if _, err := r.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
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
		return sr.Image().RGBAAt(w/2, h/2)
	}

	// PremultipliedAlpha via MaterialBlendPremultipliedAlpha:
	// linear 0.214 -> sRGB ~0.5 (128). With alpha 0.5 over dst (0, 204, 0) -> (128, 102, 0).
	pma := drawOne(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 0.214, Y: 0, Z: 0, W: 0.5},
		AlphaMode: render3d.AlphaBlend,
		Blend:     scenemodel.MaterialBlendPremultipliedAlpha,
		Unlit:     true,
	}, 0x00CC00)
	if absDiff8(pma.R, 128) > 5 || absDiff8(pma.G, 102) > 5 {
		t.Errorf("MaterialBlendPremultipliedAlpha = %v, want ~(128, 102, 0)", pma)
	}

	// Subtractive via MaterialBlendSubtractive:
	// dst (204, 204, 204) - src (128, 0, 0) * 1.0 -> (76, 204, 204).
	sub := drawOne(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 0.214, Y: 0, Z: 0, W: 1},
		AlphaMode: render3d.AlphaBlend,
		Blend:     scenemodel.MaterialBlendSubtractive,
		Unlit:     true,
	}, 0xCCCCCC)
	if absDiff8(sub.R, 76) > 5 || absDiff8(sub.G, 204) > 5 || sub.A < 250 {
		t.Errorf("MaterialBlendSubtractive = %v, want ~(76, 204, 204, 255)", sub)
	}

	// Custom BlendState + BlendConstant (constant=0.25): dst (0, 0, 200), src (200, 0, 0) -> (50, 0, 150).
	customConst := drawOne(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 0.578, Y: 0, Z: 0, W: 1}, // sRGB ~200
		AlphaMode: render3d.AlphaOpaque,
		Unlit:     true,
		RenderState: render3d.PipelineRenderState{
			Blend: &gpu.BlendState{
				Color: gpu.BlendComponent{SrcFactor: gpu.BlendConstant, DstFactor: gpu.BlendOneMinusConstant, Operation: gpu.BlendAdd},
				Alpha: gpu.BlendComponent{SrcFactor: gpu.BlendOne, DstFactor: gpu.BlendZero, Operation: gpu.BlendAdd},
			},
			BlendConstant: [4]float32{0.25, 0.25, 0.25, 1},
		},
	}, 0x0000C8)
	if absDiff8(customConst.R, 50) > 6 || absDiff8(customConst.B, 150) > 6 {
		t.Errorf("Custom BlendConstant = %v, want ~(50, 0, 150)", customConst)
	}

	// Slope-scaled hardware DepthBias on coplanar quads: biased green wins over red base.
	root := scene3d.NewNode("root")
	nBase := scene3d.NewNode("base")
	nBias := scene3d.NewNode("bias")
	root.AddChild(nBase)
	root.AddChild(nBias)
	qMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{Object: "base", Node: nBase, Parts: []scenemodel.Part{{Mesh: qMesh, MeshID: 0, MaterialID: 0, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}, Unlit: true, RenderQueueOffset: -1,
			}}}},
			{Object: "bias", Node: nBias, Parts: []scenemodel.Part{{Mesh: qMesh, MeshID: 0, MaterialID: 1, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0, Y: 1, Z: 0, W: 1}, Unlit: true, RenderQueueOffset: 1,
				RenderState: render3d.PipelineRenderState{
					DepthCompare:        gpu.CompareLessEqual,
					DepthBias:           -2,
					DepthBiasSlopeScale: -1,
				},
			}}}},
		},
	}
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label: "bias.test", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	if err := r.SetShading(scenemodel.ShadingUnlit); err != nil {
		t.Fatalf("SetShading: %v", err)
	}
	if _, err := r.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if c := sr.Image().RGBAAt(w/2, h/2); c.G < 240 || c.R > 10 {
		t.Errorf("biased coplanar quad = %v, want green", c)
	}
}

// TestNoFogNoToneMapFlatShadingDitheringSceneModel verifies NoFog, NoToneMap,
// FlatShading, and Dithering under active fog and ACES tone mapping on scenemodel.Renderer,
// plus Add/Remove lifecycle and MaterialFromFile propagation.
func TestNoFogNoToneMapFlatShadingDitheringSceneModel(t *testing.T) {
	// MaterialFromFile propagation
	rm := &resource.Material{
		NoFog:       true,
		NoToneMap:   true,
		FlatShading: true,
		Dithering:   true,
	}
	sm := scenemodel.MaterialFromFile(rm)
	if !sm.NoFog || !sm.NoToneMap || !sm.FlatShading || !sm.Dithering {
		t.Fatalf("MaterialFromFile flags = (NoFog=%v NoToneMap=%v FlatShading=%v Dithering=%v), want all true",
			sm.NoFog, sm.NoToneMap, sm.FlatShading, sm.Dithering)
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0.7, Y: 0.2, Z: -0.7}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.5,
		}},
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1},
	}

	renderWithEnv := func(t *testing.T, mat scenemodel.Material, smoothNormals bool) (left, center, right color.RGBA) {
		t.Helper()
		built := buildSingleQuadScene("q", 1, 1, 0, mat, smoothNormals)
		built.Environment.HasFog = true
		built.Environment.Fog = render3d.Fog{
			Mode:       render3d.FogLinear,
			Color:      math3d.Vec3{X: 0, Y: 1, Z: 0},
			Start:      0,
			End:        0.01,
			MaxOpacity: 1,
		}
		built.Environment.ToneMap = render3d.ToneMapOptions{Exposure: 1.0, Operator: render3d.ToneMapACES}
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "flags.test",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() {
			if err := r.Close(); err != nil {
				t.Errorf("Renderer.Close: %v", err)
			}
		}()

		if _, err := r.Prepare(renderStateOrthoCamera(), rig); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := sr.Image()
		return img.RGBAAt(w/4, h/2), img.RGBAAt(w/2, h/2), img.RGBAAt(3*w/4, h/2)
	}

	// 1. Active fog turns unlit red into green fog.
	_, cFog, _ := renderWithEnv(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Unlit:     true,
	}, false)
	if cFog.G < 180 || cFog.R > 40 {
		t.Errorf("fogged unlit red = %v, want green fog", cFog)
	}

	// 2. NoFog skips fog, while ACES still compresses linear red (1,0,0) below 255.
	_, cNoFog, _ := renderWithEnv(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Unlit:     true,
		NoFog:     true,
	}, false)
	if cNoFog.G > 40 || cNoFog.R < 150 || cNoFog.R >= 250 {
		t.Errorf("NoFog + ACES red = %v, want ACES-compressed red (<250) with no green fog", cNoFog)
	}

	// 3. NoFog + NoToneMap preserves exact sRGB(1,0,0) = (255,0,0).
	_, cExact, _ := renderWithEnv(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Unlit:     true,
		NoFog:     true,
		NoToneMap: true,
	}, false)
	if cExact.R < 252 || cExact.G > 2 || cExact.B > 2 {
		t.Errorf("NoFog + NoToneMap red = %v, want (255,0,0)", cExact)
	}

	// 4. Dithering renders cleanly on dark color.
	_, cDith, _ := renderWithEnv(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 0.05, Y: 0.05, Z: 0.05, W: 1},
		Unlit:     true,
		NoFog:     true,
		NoToneMap: true,
		Dithering: true,
	}, false)
	if cDith.R == 0 {
		t.Errorf("Dithering dark gray = %v, want non-zero", cDith)
	}

	// 5. FlatShading renders smooth-normal quad with uniform geometric face normal.
	sL, _, sR := renderWithEnv(t, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness: 1,
		NoFog:     true,
	}, true)
	fL, _, fR := renderWithEnv(t, scenemodel.Material{
		BaseColor:   math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness:   1,
		NoFog:       true,
		FlatShading: true,
	}, true)
	if absDiff8(sL.R, sR.R) < 15 {
		t.Errorf("smooth normals should vary across quad: left=%v right=%v", sL, sR)
	}
	if absDiff8(fL.R, fR.R) > 3 {
		t.Errorf("FlatShading should be uniform across planar face: left=%v right=%v", fL, fR)
	}

	// 6. Dynamic Add / Remove with FlatShading + RenderState cleans up cleanly.
	baseBuilt := buildSingleQuadScene("base", 1, 1, 0, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 0.5, Y: 0.5, Z: 0.5, W: 1},
		Roughness: 1,
	}, false)
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		Label: "lifecycle", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer lifecycle: %v", err)
	}
	extra := buildSingleQuadScene("extra", 0.5, 0.5, 0.1, scenemodel.Material{
		BaseColor:   math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Roughness:   1,
		FlatShading: true,
		RenderState: render3d.PipelineRenderState{DepthCompare: gpu.CompareLessEqual},
	}, true)
	hExtra, err := r.Add(extra)
	if err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	if _, err := r.Prepare(renderStateOrthoCamera(), rig); err != nil {
		t.Fatalf("Prepare after Add: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	r.Remove(hExtra)
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
}

// TestRenderStateInvalidSkippedCustomResetAndTransmissive verifies:
//  1. A part with an invalid RenderState is cleanly skipped (not drawn with a stale pipeline).
//  2. CustomMaterial.Draw invalidates drawState's cached stencilRef/blendConst so subsequent
//     built-in parts re-emit SetStencilReference accurately.
//  3. Transmissive parts honor NoFog, NoToneMap, Dithering, and RenderState.
func TestRenderStateInvalidSkippedCustomResetAndTransmissive(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24PlusStencil8)
	defer sr.Close()
	dev := sr.Device()

	qMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}

	// 1. Invalid RenderState part must be skipped, preserving clear color.
	invalidBuilt := buildSingleQuadScene("invalid", 1, 1, 0, scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
		Unlit:     true,
		RenderState: render3d.PipelineRenderState{
			BlendPreset: 99,
		},
	}, false)
	rInv, err := scenemodel.NewRenderer(nil, dev, invalidBuilt, scenemodel.RendererOptions{
		Label: "invalid.rs", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24PlusStencil8,
	})
	if err != nil {
		t.Fatalf("NewRenderer invalid: %v", err)
	}
	if _, err := rInv.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare invalid: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x112233)}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1,
			StencilLoadOp: gpu.LoadClear, StencilStoreOp: gpu.StoreDiscard, ClearStencil: 0,
		},
	})
	rInv.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := rInv.Close(); err != nil {
		t.Fatalf("rInv.Close: %v", err)
	}
	if c := sr.Image().RGBAAt(w/2, h/2); c.R != 0x11 || c.G != 0x22 || c.B != 0x33 {
		t.Fatalf("invalid RenderState part drew pixel %v, want clear color (17,34,51)", c)
	}

	// 2. Built-in mask (stencil ref=1) -> CustomMaterial (stencil ref=2, NoColorWrite) -> Built-in portal (stencil ref=1).
	// Without drawState invalidation after CustomMaterial, the portal would test with stale ref=2 and fail!
	dwFalse := false
	maskFace := gpu.StencilFaceState{Compare: gpu.CompareAlways, FailOp: gpu.StencilKeep, DepthFailOp: gpu.StencilKeep, PassOp: gpu.StencilReplace}
	eqFace := gpu.StencilFaceState{Compare: gpu.CompareEqual, FailOp: gpu.StencilKeep, DepthFailOp: gpu.StencilKeep, PassOp: gpu.StencilKeep}
	const noopWGSL = `
struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }
@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }
@fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(0.0, 1.0, 0.0, 1.0); }
`
	root := scene3d.NewNode("root")
	n1, n2, n3 := scene3d.NewNode("m1"), scene3d.NewNode("custom"), scene3d.NewNode("portal")
	root.AddChild(n1)
	root.AddChild(n2)
	root.AddChild(n3)
	builtCustom := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{Object: "m1", Node: n1, Parts: []scenemodel.Part{{Mesh: qMesh, MeshID: 0, MaterialID: 0, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0, Y: 0, Z: 1, W: 1}, Unlit: true, RenderQueueOffset: -2,
				RenderState: render3d.PipelineRenderState{
					NoColorWrite: true, DepthWrite: &dwFalse,
					Stencil: render3d.StencilState{Front: maskFace, Back: maskFace, ReadMask: 0xFF, WriteMask: 0xFF, Reference: 1},
				},
			}}}},
			{Object: "custom", Node: n2, Parts: []scenemodel.Part{{Mesh: qMesh, MeshID: 0, MaterialID: 1, Material: scenemodel.Material{
				RenderQueueOffset: -1,
				Shader:            &scenemodel.CustomShader{Language: render3d.ShaderWGSL, Source: noopWGSL},
				RenderState: render3d.PipelineRenderState{
					NoColorWrite: true, DepthWrite: &dwFalse,
					Stencil: render3d.StencilState{Front: eqFace, Back: eqFace, ReadMask: 0xFF, WriteMask: 0x00, Reference: 2},
				},
			}}}},
			{Object: "portal", Node: n3, Parts: []scenemodel.Part{{Mesh: qMesh, MeshID: 0, MaterialID: 2, Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}, Unlit: true, NoToneMap: true, RenderQueueOffset: 1,
				RenderState: render3d.PipelineRenderState{
					DepthCompare: gpu.CompareAlways, DepthWrite: &dwFalse,
					Stencil: render3d.StencilState{Front: eqFace, Back: eqFace, ReadMask: 0xFF, WriteMask: 0x00, Reference: 1},
				},
			}}}},
		},
	}
	rCust, err := scenemodel.NewRenderer(nil, dev, builtCustom, scenemodel.RendererOptions{
		Label: "custom.reset", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24PlusStencil8,
	})
	if err != nil {
		t.Fatalf("NewRenderer custom reset: %v", err)
	}
	if _, err := rCust.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare custom reset: %v", err)
	}
	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1,
			StencilLoadOp: gpu.LoadClear, StencilStoreOp: gpu.StoreDiscard, ClearStencil: 0,
		},
	})
	rCust.Draw(pass2)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := rCust.Close(); err != nil {
		t.Fatalf("rCust.Close: %v", err)
	}
	if c := sr.Image().RGBAAt(w/2, h/2); c.R < 240 {
		t.Fatalf("portal after CustomMaterial = %v, want bright red (drawState must invalidate stencilRef after CustomMaterial)", c)
	}

	// 3. Transmissive part honors NoFog + NoToneMap + Dithering + RenderState (NoColorWrite).
	transBuilt := buildSingleQuadScene("glass", 1, 1, 0, scenemodel.Material{
		BaseColor:    math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Transmission: 0.9,
		Roughness:    0.1,
		NoFog:        true,
		NoToneMap:    true,
		Dithering:    true,
		RenderState:  render3d.PipelineRenderState{NoColorWrite: true},
	}, false)
	transBuilt.Environment.HasFog = true
	transBuilt.Environment.Fog = render3d.Fog{Mode: render3d.FogLinear, Color: math3d.Vec3{Y: 1}, Start: 0, End: 0.01, MaxOpacity: 1}
	rTrans, err := scenemodel.NewRenderer(nil, dev, transBuilt, scenemodel.RendererOptions{
		Label: "trans.rs", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24PlusStencil8,
	})
	if err != nil {
		t.Fatalf("NewRenderer transmissive: %v", err)
	}
	if _, err := rTrans.Prepare(renderStateOrthoCamera(), render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare transmissive: %v", err)
	}
	enc3 := dev.BeginEncoder()
	if err := rTrans.RecordTransmissionBackground(enc3, core.RGB(0x223344), nil); err != nil {
		t.Fatalf("RecordTransmissionBackground: %v", err)
	}
	pass3 := enc3.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x223344)}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1,
			StencilLoadOp: gpu.LoadClear, StencilStoreOp: gpu.StoreDiscard, ClearStencil: 0,
		},
	})
	rTrans.Draw(pass3)
	pass3.End()
	dev.Submit(enc3.Finish())
	sr.WaitIdle()
	if err := rTrans.Close(); err != nil {
		t.Fatalf("rTrans.Close: %v", err)
	}
	if c := sr.Image().RGBAAt(w/2, h/2); c.R != 0x22 || c.G != 0x33 || c.B != 0x44 {
		t.Fatalf("transmissive NoColorWrite drew %v, want clear color (34,51,68)", c)
	}
}

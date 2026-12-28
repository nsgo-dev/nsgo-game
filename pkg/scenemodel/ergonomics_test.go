package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestCameraLayerMaskZoomAndAsymmetricOrthoPropagation(t *testing.T) {
	const (
		layerA uint32 = 1 << 0
		layerB uint32 = 1 << 1
	)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Ergonomics",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "boxA", PosZ: -5, Layers: layerA, Mesh: sceneformat.MeshBox},
				{ID: "boxB", PosZ: -5, X: 2, Layers: layerB, Mesh: sceneformat.MeshBox},
				{
					ID: "camA",
					Camera: &sceneformat.Camera3DDoc{
						Projection: sceneformat.ProjectionPerspective,
						FOV:        sceneformat.Float32(60),
						Zoom:       sceneformat.Float32(2.0),
						LayerMask:  layerA,
						Current:    true,
					},
				},
				{
					ID: "camOrthoAsym",
					Camera: &sceneformat.Camera3DDoc{
						Projection:  sceneformat.ProjectionOrthographic,
						OrthoLeft:   sceneformat.Float32(-2),
						OrthoRight:  sceneformat.Float32(6),
						OrthoBottom: sceneformat.Float32(-1),
						OrthoTop:    sceneformat.Float32(3),
						Zoom:        sceneformat.Float32(1.5),
						LayerMask:   layerB,
					},
				},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Cameras) != 2 {
		t.Fatalf("len(built.Cameras) = %d, want 2", len(built.Cameras))
	}

	// Active camera propagates LayerMask and Zoom into scene3d.Camera.
	camA, ok := built.ActiveCamera(16.0 / 9.0)
	if !ok {
		t.Fatal("ActiveCamera returned false")
	}
	if camA.LayerMask != layerA || camA.EffectiveLayerMask() != layerA {
		t.Fatalf("camA.LayerMask = %#x, want %#x", camA.LayerMask, layerA)
	}
	if camA.Projection.Zoom != 2.0 {
		t.Fatalf("camA.Projection.Zoom = %v, want 2.0", camA.Projection.Zoom)
	}
	// CameraView inherits Camera.LayerMask when unset.
	cv := render3d.CameraView{Camera: camA}
	if cv.EffectiveLayerMask() != layerA {
		t.Fatalf("CameraView.EffectiveLayerMask = %#x, want %#x", cv.EffectiveLayerMask(), layerA)
	}

	// Second camera propagates asymmetric ortho bounds, Zoom, and LayerMask.
	camOrtho := built.Cameras[1].SceneCamera(16.0 / 9.0)
	if !camOrtho.Projection.Asymmetric || camOrtho.Projection.OrthoLeft != -2 || camOrtho.Projection.OrthoRight != 6 ||
		camOrtho.Projection.OrthoBottom != -1 || camOrtho.Projection.OrthoTop != 3 || camOrtho.Projection.Zoom != 1.5 ||
		camOrtho.LayerMask != layerB {
		t.Fatalf("camOrtho unexpected settings: proj=%+v mask=%#x", camOrtho.Projection, camOrtho.LayerMask)
	}
	// Runtime scenemodel.Camera.LayerMask override takes precedence over Doc.LayerMask.
	built.Cameras[1].LayerMask = layerA | layerB
	if got := built.Cameras[1].SceneCamera(1).LayerMask; got != layerA|layerB {
		t.Fatalf("runtime Camera.LayerMask override = %#x, want %#x", got, layerA|layerB)
	}

	// Renderer respects cam.LayerMask and does not leak it to subsequent cameras or r.LayerMask().
	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	r, err := scenemodel.NewRenderer(nil, sw.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	if _, err := r.PrepareScene(camA); err != nil {
		t.Fatalf("PrepareScene(camA): %v", err)
	}
	if !r.Visible("boxA") || r.Visible("boxB") {
		t.Fatalf("camA (layerA): boxA=%v boxB=%v, want true/false", r.Visible("boxA"), r.Visible("boxB"))
	}
	if r.LayerMask() != 0 {
		t.Fatalf("Renderer.LayerMask() leaked camA mask: got %#x, want 0", r.LayerMask())
	}

	// Second camera with LayerAll sees both boxes.
	camAll := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 100)
	if _, err := r.PrepareScene(camAll); err != nil {
		t.Fatalf("PrepareScene(camAll): %v", err)
	}
	if !r.Visible("boxA") || !r.Visible("boxB") {
		t.Fatalf("camAll: boxA=%v boxB=%v, want true/true", r.Visible("boxA"), r.Visible("boxB"))
	}

	// Disjoint Renderer.SetLayerMask and cam.LayerMask renders nothing (does not wrap 0 -> LayerAll!).
	r.SetLayerMask(layerB)
	if _, err := r.PrepareScene(camA); err != nil {
		t.Fatalf("PrepareScene(disjoint): %v", err)
	}
	if r.Visible("boxA") || r.Visible("boxB") {
		t.Fatalf("disjoint masks should cull everything: boxA=%v boxB=%v", r.Visible("boxA"), r.Visible("boxB"))
	}
	if r.LayerMask() != layerB {
		t.Fatalf("Renderer.LayerMask() changed after disjoint prepare: got %#x, want %#x", r.LayerMask(), layerB)
	}
}

func TestRendererSkipFrustumCullAndOnBeforeRender(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "SkipAndBeforeRender",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "inView", PosZ: -5, Mesh: sceneformat.MeshBox},
				{ID: "behindCulled", PosZ: 50, Mesh: sceneformat.MeshBox},
				{ID: "behindSkip", PosZ: 50, Mesh: sceneformat.MeshBox},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	inViewNode := built.Objects["inView"]
	behindCulledNode := built.Objects["behindCulled"]
	behindSkipNode := built.Objects["behindSkip"]
	behindSkipNode.SkipFrustumCull = true

	inViewCalls := 0
	behindCulledCalls := 0
	behindSkipCalls := 0
	var seenCam *scene3d.Camera

	// Mutating transform inside OnBeforeRender must update WorldMatrix and Plan().Opaque transform.
	inViewNode.OnBeforeRender = func(cam *scene3d.Camera) {
		inViewCalls++
		seenCam = cam
		inViewNode.SetPosition(math3d.Vec3{X: 3.5, Y: 1.25, Z: -6})
	}
	behindCulledNode.OnBeforeRender = func(*scene3d.Camera) {
		behindCulledCalls++
	}
	behindSkipNode.OnBeforeRender = func(*scene3d.Camera) {
		behindSkipCalls++
	}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	r, err := scenemodel.NewRenderer(nil, sw.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 40)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if !r.Visible("inView") || r.Visible("behindCulled") || !r.Visible("behindSkip") {
		t.Fatalf("visibility = inView:%v behindCulled:%v behindSkip:%v, want true/false/true",
			r.Visible("inView"), r.Visible("behindCulled"), r.Visible("behindSkip"))
	}
	if inViewCalls != 1 || behindCulledCalls != 0 || behindSkipCalls != 1 {
		t.Fatalf("OnBeforeRender calls = inView:%d behindCulled:%d behindSkip:%d, want 1/0/1",
			inViewCalls, behindCulledCalls, behindSkipCalls)
	}
	if seenCam != cam {
		t.Fatal("OnBeforeRender did not receive the active camera")
	}

	// Verify the transform mutated inside OnBeforeRender was refreshed in Plan().Opaque.
	wantPos := math3d.Vec3{X: 3.5, Y: 1.25, Z: -6}
	foundUpdated := false
	for _, rd := range r.Plan().Opaque {
		pos := rd.Transform.TransformPoint(math3d.Vec3Zero())
		if pos.ApproxEqual(wantPos, 1e-4) {
			foundUpdated = true
			break
		}
	}
	if !foundUpdated {
		t.Fatalf("Plan().Opaque did not contain refreshed transform at %v", wantPos)
	}
}

func TestRendererBeforeRenderBatchesShadowsPanicAndAncestorHooks(t *testing.T) {
	// Hierarchy: parent root ("hero") with two child mesh drawables ("childA", "childB"),
	// matching a multi-primitive glTF model structure, plus a separate object that hides itself.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "BeforeRenderFull",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "sun",
					Y:    8,
					RotX: -1.5708,
					Light: &sceneformat.LightDoc{
						Kind:      sceneformat.LightDirectional,
						Intensity: sceneformat.Float32(2.5),
						Shadows:   true,
					},
				},
				{
					ID:     "ground",
					Y:      -1,
					ScaleX: sceneformat.Float32(16),
					ScaleZ: sceneformat.Float32(16),
					Mesh:   sceneformat.MeshPlane,
				},
				{
					ID:   "hero",
					PosZ: 50, // behind camera initially, relies on ancestor SkipFrustumCull
					Children: []sceneformat.ObjectDoc{
						{ID: "childA", X: -0.5, Mesh: sceneformat.MeshBox},
						{ID: "childB", X: 0.5, Mesh: sceneformat.MeshBox},
					},
				},
				{
					ID:   "hider",
					PosZ: -5,
					Mesh: sceneformat.MeshBox,
				},
				{
					ID:   "shadowMover",
					X:    -3,
					Y:    1,
					PosZ: -5,
					Mesh: sceneformat.MeshBox,
				},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	hero := built.Objects["hero"]
	hero.SkipFrustumCull = true // ancestor SkipFrustumCull must propagate to childA/childB

	heroCalls := 0
	hero.OnBeforeRender = func(*scene3d.Camera) {
		heroCalls++
		hero.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -8})
	}

	hider := built.Objects["hider"]
	hider.OnBeforeRender = func(*scene3d.Camera) {
		hider.SetVisible(false)
	}

	shadowMover := built.Objects["shadowMover"]
	shadowMover.OnBeforeRender = func(*scene3d.Camera) {
		// Move shadow caster from X=-3 to X=+3 during OnBeforeRender.
		shadowMover.SetPosition(math3d.Vec3{X: 3, Y: 1, Z: -5})
	}

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	r, err := scenemodel.NewRenderer(nil, sw.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4, Z: 2}, math3d.DegToRad(60), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: -1, Z: -5}, math3d.Vec3Up())

	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	// Ancestor SkipFrustumCull kept both child drawables alive, and ancestor OnBeforeRender ran exactly once.
	if !r.Visible("childA") || !r.Visible("childB") {
		t.Fatalf("ancestor SkipFrustumCull failed: childA=%v childB=%v, want true/true", r.Visible("childA"), r.Visible("childB"))
	}
	if heroCalls != 1 {
		t.Fatalf("ancestor hero.OnBeforeRender called %d times, want 1", heroCalls)
	}
	// Node hidden inside OnBeforeRender must be pruned from plan and visibility.
	if r.Visible("hider") {
		t.Fatal("hider remained visible after SetVisible(false) in OnBeforeRender")
	}

	// Plan().Batches must contain the updated transforms for hero's children and shadowMover (and not hider).
	plan := r.Plan()
	wantChildA := math3d.Vec3{X: -0.5, Y: 0, Z: -8}
	wantChildB := math3d.Vec3{X: 0.5, Y: 0, Z: -8}
	wantMover := math3d.Vec3{X: 3, Y: 1, Z: -5}
	hiderPos := math3d.Vec3{X: 0, Y: 0, Z: -5}
	var sawChildA, sawChildB, sawMover, sawHider bool
	batchTransforms := 0
	for _, b := range plan.Batches {
		for _, m := range b.Transforms {
			batchTransforms++
			p := m.TransformPoint(math3d.Vec3Zero())
			if p.ApproxEqual(wantChildA, 1e-4) {
				sawChildA = true
			}
			if p.ApproxEqual(wantChildB, 1e-4) {
				sawChildB = true
			}
			if p.ApproxEqual(wantMover, 1e-4) {
				sawMover = true
			}
			if p.ApproxEqual(hiderPos, 1e-4) {
				sawHider = true
			}
		}
	}
	if batchTransforms != len(plan.Opaque) {
		t.Fatalf("Plan().Batches transform count = %d, want len(Opaque) = %d", batchTransforms, len(plan.Opaque))
	}
	if !sawChildA || !sawChildB || !sawMover || sawHider {
		t.Fatalf("Plan().Batches positions: childA=%v childB=%v mover=%v hider=%v, want true/true/true/false",
			sawChildA, sawChildB, sawMover, sawHider)
	}

	// Render shadow pass + main pass and verify the shadow fell under X=+3 (not X=-3).
	enc := sw.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x141824)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	r.Draw(pass)
	pass.End()
	sw.Device().Submit(enc.Finish())
	sw.WaitIdle()
	if err := sw.LastError(); err != nil {
		t.Fatalf("software GPU: %v", err)
	}

	// Compare rendered floor brightness beneath old position (X=-3, Z=-5) vs new position (X=+3, Z=-5).
	img := sw.Image()
	lumaAt := func(worldPt math3d.Vec3) float64 {
		sp, _, ok := cam.WorldToScreen(worldPt, 64, 64)
		if !ok {
			t.Fatalf("WorldToScreen(%v) failed", worldPt)
		}
		ix := max(0, min(63, int(sp.X+0.5)))
		iy := max(0, min(63, int(sp.Y+0.5)))
		c := img.RGBAAt(ix, iy)
		return float64(c.R) + float64(c.G) + float64(c.B)
	}
	lumaOld := lumaAt(math3d.Vec3{X: -3, Y: -1, Z: -5})
	lumaNew := lumaAt(math3d.Vec3{X: 3, Y: -1, Z: -5})
	if !(lumaNew < lumaOld-30) {
		t.Fatalf("shadow did not follow OnBeforeRender transform: floor luma at old(-3)=%.1f, new(+3)=%.1f", lumaOld, lumaNew)
	}

	// Panic safety: a panicking OnBeforeRender must not leave beforeRenderSeen populated for the next frame.
	hider.SetVisible(true)
	shouldPanic := true
	panicRuns := 0
	hider.OnBeforeRender = func(*scene3d.Camera) {
		panicRuns++
		if shouldPanic {
			panic("boom")
		}
	}
	func() {
		defer func() {
			if rec := recover(); rec == nil {
				t.Fatal("expected panic from OnBeforeRender")
			}
		}()
		_, _ = r.PrepareScene(cam)
	}()
	shouldPanic = false
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after panic: %v", err)
	}
	if panicRuns != 2 {
		t.Fatalf("hider.OnBeforeRender ran %d times across panic + recovery frame, want 2", panicRuns)
	}
}

func TestRendererLayerMaskAndSkipFrustumCullForFurParticlesBillboardsAndDecals(t *testing.T) {
	const (
		layerA uint32 = 1 << 0
		layerB uint32 = 1 << 1
	)

	// Encode a 2x2 opaque PNG for sprite3d.
	var pngBuf bytes.Buffer
	img2 := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img2.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	if err := png.Encode(&pngBuf, img2); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}

	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": {Data: []byte("version: 1\nblend: additive\nmaxParticles: 4\nlifetimeMin: 1h\nlifetimeMax: 1h\nsizeMin: 2\nsizeMax: 2\ncolor: \"#00ff80\"\n")},
		"sprites/dot.png":            {Data: pngBuf.Bytes()},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "AuxiliaryLayerMask",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "furBall",
					PosZ:   -5,
					Layers: layerA,
					Mesh:   sceneformat.MeshSphere,
					Fur: &sceneformat.FurDoc{
						Count:    64,
						Seed:     1,
						Length:   0.2,
						Segments: 2,
					},
				},
				{
					ID:     "furBehind",
					PosZ:   50, // behind camera, tests Fur SkipFrustumCull
					Layers: layerA,
					Mesh:   sceneformat.MeshSphere,
					Fur: &sceneformat.FurDoc{
						Count:    32,
						Seed:     2,
						Length:   0.2,
						Segments: 2,
					},
				},
				{
					ID:          "sparks",
					PosZ:        -5,
					Layers:      layerA,
					Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml"},
				},
				{
					ID:     "sprite",
					PosZ:   -5,
					Layers: layerA,
					Sprite3D: &sceneformat.Sprite3DDoc{
						Texture:   "sprites/dot.png",
						PixelSize: 0.1,
					},
				},
			},
		}},
	}

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Emitter3D("sparks").Emitter.Burst(3)

	sw := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sw.Close()
	r, err := scenemodel.NewRenderer(nil, sw.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	camA := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 40)
	camA.LayerMask = layerA

	// Matching camera mask: in-frustum fur (64 strands), particles (3), and sprite (1 transparent draw) appear; behind fur is culled.
	statsA, err := r.PrepareScene(camA)
	if err != nil {
		t.Fatalf("PrepareScene(camA): %v", err)
	}
	if statsA.Strands != 64 || statsA.Particles != 3 || statsA.TransparentDraws < 2 {
		t.Fatalf("camA stats = strands:%d particles:%d trans:%d, want 64 / 3 / >=2",
			statsA.Strands, statsA.Particles, statsA.TransparentDraws)
	}

	// Enabling SkipFrustumCull on behind fur makes its 32 strands survive frustum culling.
	built.Objects["furBehind"].SkipFrustumCull = true
	statsSkip, err := r.PrepareScene(camA)
	if err != nil {
		t.Fatalf("PrepareScene(camA + fur SkipFrustumCull): %v", err)
	}
	if statsSkip.Strands != 96 {
		t.Fatalf("fur SkipFrustumCull strands = %d, want 96 (64+32)", statsSkip.Strands)
	}

	// Non-matching camera LayerMask (layerB): fur, particles, and billboards must all be filtered out.
	camB := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 40)
	camB.LayerMask = layerB
	statsB, err := r.PrepareScene(camB)
	if err != nil {
		t.Fatalf("PrepareScene(camB): %v", err)
	}
	if statsB.Strands != 0 || statsB.Particles != 0 || statsB.TransparentDraws != 0 {
		t.Fatalf("camB (layerB) leaked auxiliary draws: strands=%d particles=%d trans=%d, want 0/0/0",
			statsB.Strands, statsB.Particles, statsB.TransparentDraws)
	}

	// Disjoint Renderer.SetLayerMask(layerB) and camA.LayerMask(layerA): must render nothing (not wrap 0 -> LayerAll).
	r.SetLayerMask(layerB)
	statsDisjoint, err := r.PrepareScene(camA)
	if err != nil {
		t.Fatalf("PrepareScene(disjoint): %v", err)
	}
	if statsDisjoint.Strands != 0 || statsDisjoint.Particles != 0 || statsDisjoint.TransparentDraws != 0 {
		t.Fatalf("disjoint mask leaked auxiliary draws: strands=%d particles=%d trans=%d, want 0/0/0",
			statsDisjoint.Strands, statsDisjoint.Particles, statsDisjoint.TransparentDraws)
	}

	// Unlit overlay decal must respect cam.LayerMask (and disjoint masks).
	decalDoc := decalScene(t, "mesh: plane\n        layers: 1", "")
	decalDoc.Layers[0].Objects[0].Camera.LayerMask = layerB // excludes layer 1 ground
	imgHidden := renderDecalScene(t, decalDoc, scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
	if c := imgHidden.RGBAAt(32, 32); isDecalRed(c) {
		t.Fatalf("unlit overlay decal drew under non-matching cam.LayerMask=layerB (center %v)", c)
	}
	decalDoc.Layers[0].Objects[0].Camera.LayerMask = layerA // includes layer 1 ground
	imgShown := renderDecalScene(t, decalDoc, scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
	if c := imgShown.RGBAAt(32, 32); !isDecalRed(c) {
		t.Fatalf("unlit overlay decal missing under matching cam.LayerMask=layerA (center %v)", c)
	}
}

func TestCameraDepthOfFieldHonorsZoom(t *testing.T) {
	// A 50mm lens with Zoom=2 behaves optically like a 100mm lens at the same fStop.
	cam50Zoom2 := &scenemodel.Camera{
		Doc: sceneformat.Camera3DDoc{
			FocalLength: sceneformat.Float32(50),
			Zoom:        sceneformat.Float32(2),
			DOF:         &sceneformat.DOFDoc{FocusDistance: 2, FStop: 4},
		},
	}
	cam100 := &scenemodel.Camera{
		Doc: sceneformat.Camera3DDoc{
			FocalLength: sceneformat.Float32(100),
			DOF:         &sceneformat.DOFDoc{FocusDistance: 2, FStop: 4},
		},
	}
	gotZoom, ok1 := cam50Zoom2.DepthOfField(cam50Zoom2.SceneCamera(1.5), 1)
	want100, ok2 := cam100.DepthOfField(cam100.SceneCamera(1.5), 1)
	if !ok1 || !ok2 {
		t.Fatalf("DepthOfField enabled = (%v, %v), want (true, true)", ok1, ok2)
	}
	if !math3d.ApproxEqual(gotZoom.LensBlur, want100.LensBlur, want100.LensBlur*1e-3) {
		t.Fatalf("50mm Zoom=2 LensBlur = %v, want 100mm LensBlur %v", gotZoom.LensBlur, want100.LensBlur)
	}

	// Same check for an FOV-authored camera with Zoom=2.
	camFOVZoom2 := &scenemodel.Camera{
		Doc: sceneformat.Camera3DDoc{
			FOV:  sceneformat.Float32(cam50Zoom2.Doc.FOVYDegrees(1.5)),
			Zoom: sceneformat.Float32(2),
			DOF:  &sceneformat.DOFDoc{FocusDistance: 2, FStop: 4},
		},
	}
	gotFOVZoom, ok3 := camFOVZoom2.DepthOfField(camFOVZoom2.SceneCamera(1.5), 1)
	if !ok3 || !math3d.ApproxEqual(gotFOVZoom.LensBlur, want100.LensBlur, want100.LensBlur*1e-3) {
		t.Fatalf("FOV Zoom=2 LensBlur = %v (ok=%v), want %v", gotFOVZoom.LensBlur, ok3, want100.LensBlur)
	}
}

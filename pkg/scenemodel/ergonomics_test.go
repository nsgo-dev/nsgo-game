package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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
	sw := gpu.NewSoftwareRendererWithConfig(64, 64, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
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

	sw := gpu.NewSoftwareRendererWithConfig(64, 64, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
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

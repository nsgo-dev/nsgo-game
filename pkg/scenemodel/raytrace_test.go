package scenemodel_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func countRTResources() int {
	n := 0
	for _, r := range render3d.Resources() {
		if r.Owner == "raytrace" {
			n++
		}
	}
	return n
}

func makeQuadMesh(half float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: 0, Z: -half},
			{X: half, Y: 0, Z: -half},
			{X: half, Y: 0, Z: half},
			{X: -half, Y: 0, Z: half},
		},
		Normals: []math3d.Vec3{
			{X: 0, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 1, Y: 1},
			{X: 0, Y: 1},
		},
		Indices: []uint32{0, 2, 1, 0, 3, 2},
	}
}

func TestRayTracingBridgeSyncRefitAndFallback(t *testing.T) {
	before := countRTResources()

	// 1. Automatic raster fallback on devices without RayQuery.
	noRT := gpu.NewSoftwareRendererWithFeatures(16, 16, gpu.FormatDepth32Float, gpu.Features{
		Compute:         true,
		StorageBuffers:  true,
		StorageTextures: true,
		RayQuery:        false,
	})
	defer noRT.Close()

	fbBridge, err := scenemodel.NewRayTracingBridge(nil, noRT.Device(), scenemodel.RayTracingBridgeOptions{Label: "fb"})
	if err != nil {
		t.Fatalf("NewRayTracingBridge fallback: %v", err)
	}
	if fbBridge.Active() || fbBridge.Backend() != render3d.RayTracingBackendRasterFallback {
		t.Fatalf("expected raster fallback mode, got active=%v backend=%v", fbBridge.Active(), fbBridge.Backend())
	}
	ranFallback := false
	if err := fbBridge.RunOrFallback(
		func(*render3d.RayTracingScene) error {
			t.Fatal("RT callback should not run on fallback device")
			return nil
		},
		func() error { ranFallback = true; return nil },
	); err != nil {
		t.Fatalf("RunOrFallback: %v", err)
	}
	if !ranFallback {
		t.Fatal("expected raster fallback callback to run")
	}
	if err := fbBridge.SyncDrawables(nil, nil); err != nil {
		t.Fatalf("SyncDrawables on fallback bridge: %v", err)
	}
	_ = fbBridge.Close()

	// 2. Active RayQuery bridge: sync drawables, refit on transform update,
	//    extract AlphaMask from BaseColorTexture, hide/remove, and scope disposal!
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	var (
		outerScope *core.Scope
		bridge     *scenemodel.RayTracingBridge
		bErr       error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		bridge, bErr = scenemodel.NewRayTracingBridge(outerScope, dev, scenemodel.RayTracingBridgeOptions{Label: "sm_rt"})
		return nil
	})
	app.Settle()
	if bErr != nil {
		t.Fatalf("NewRayTracingBridge: %v", bErr)
	}
	if !bridge.Active() || bridge.Scene() == nil {
		t.Fatal("expected active RayTracingBridge on software renderer")
	}

	alphaImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			a := uint8(255)
			if x >= 2 {
				a = 0
			}
			alphaImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
		}
	}

	n1 := scene3d.NewNode("floor")
	n1.Layer = 0x01
	n2 := scene3d.NewNode("cutout")
	n2.Layer = 0x02
	n2.SetPosition(math3d.Vec3{X: 0, Y: 2, Z: 0})

	drawables := []*scenemodel.Drawable{
		{
			Node:   n1,
			Object: "floor",
			Parts: []scenemodel.Part{{
				Mesh: makeQuadMesh(4),
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 0.7, Y: 0.7, Z: 0.7, W: 1},
					Roughness: 0.4,
				},
			}},
		},
		{
			Node:   n2,
			Object: "cutout",
			Parts: []scenemodel.Part{{
				Mesh: makeQuadMesh(1),
				Material: scenemodel.Material{
					BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					AlphaMode:        render3d.AlphaMask,
					AlphaCutoff:      0.5,
					BaseColorTexture: &scenemodel.Texture{Name: "leaf", Image: alphaImg},
				},
			}},
		},
	}

	// Frame 1: initial build
	enc := dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("SyncDrawables #1: %v", err)
	}
	dev.Submit(enc.Finish())

	if bridge.Scene().InstanceCount() != 2 || !bridge.Scene().LastTLASBuilt() {
		t.Fatalf("Sync #1: count=%d built=%v, want 2/true", bridge.Scene().InstanceCount(), bridge.Scene().LastTLASBuilt())
	}

	// Frame 2: move n2 -> must take fast in-place RefitTLAS path!
	bridge.BeginFrame()
	n2.SetPosition(math3d.Vec3{X: 1, Y: 2.5, Z: 0})
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("SyncDrawables #2: %v", err)
	}
	dev.Submit(enc.Finish())

	if !bridge.Scene().LastTLASRefitted() || bridge.Scene().LastTLASBuilt() {
		t.Fatalf("Sync #2: expected RefitTLAS (refit=%v, built=%v)", bridge.Scene().LastTLASRefitted(), bridge.Scene().LastTLASBuilt())
	}

	// Frame 3: hide n2 -> instance count drops to 1 and TLAS rebuilds cleanly.
	bridge.BeginFrame()
	n2.SetVisible(false)
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("SyncDrawables #3: %v", err)
	}
	dev.Submit(enc.Finish())

	if bridge.Scene().InstanceCount() != 1 || !bridge.Scene().LastTLASBuilt() {
		t.Fatalf("Sync #3 after hide: count=%d built=%v, want 1/true", bridge.Scene().InstanceCount(), bridge.Scene().LastTLASBuilt())
	}

	// Dispose scope -> zero raytrace resource leaks.
	app.Post(func() { outerScope.Dispose() })
	app.Settle()
	if got := countRTResources(); got != before {
		t.Fatalf("leaked raytrace resources after scope disposal: got %d, want %d", got, before)
	}
}

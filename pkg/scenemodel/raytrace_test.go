package scenemodel_test

import (
	"image"
	"image/color"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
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
	noRT := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float, Features: &gpu.Features{Compute: true, StorageBuffers: true, StorageTextures: true, RayQuery: false}})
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

func TestRayTracingBridgeSteadyStateEnabledSkinningAndPruning(t *testing.T) {
	before := countRTResources()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	bridge, err := scenemodel.NewRayTracingBridge(nil, dev, scenemodel.RayTracingBridgeOptions{Label: "sm_reg"})
	if err != nil {
		t.Fatalf("NewRayTracingBridge: %v", err)
	}
	defer func() { _ = bridge.Close() }()

	alphaImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			alphaImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	alphaTex := &scenemodel.Texture{Name: "leaf", Image: alphaImg}

	nStatic := scene3d.NewNode("static_alpha")
	nSkin := scene3d.NewNode("skinned_mesh")
	joint := scene3d.NewNode("joint0")
	joint.SetScale(math3d.Vec3{X: 2, Y: 0.5, Z: 1}) // non-uniform bone scale

	quad := makeQuadMesh(1)
	skinPart := &scenemodel.PartSkin{
		Joints:  make([][4]uint16, len(quad.Positions)),
		Weights: make([]math3d.Vec4, len(quad.Positions)),
	}
	for i := range quad.Positions {
		skinPart.Weights[i] = math3d.Vec4{X: 1}
	}

	dStatic := &scenemodel.Drawable{
		Node:   nStatic,
		Object: "static_alpha",
		Parts: []scenemodel.Part{{
			Mesh: quad,
			Material: scenemodel.Material{
				BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				AlphaMode:        render3d.AlphaMask,
				AlphaCutoff:      0.5,
				BaseColorTexture: alphaTex,
			},
		}},
	}
	dSkin := &scenemodel.Drawable{
		Node:   nSkin,
		Object: "skinned",
		Skin: &scenemodel.Skin{
			Name:        "rig",
			Joints:      []*scene3d.Node{joint},
			InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
		},
		Parts: []scenemodel.Part{{
			Mesh: quad,
			Skin: skinPart,
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.8, Y: 0.8, Z: 0.8, W: 1},
			},
		}},
	}
	drawables := []*scenemodel.Drawable{dStatic, dSkin}

	// Frame 1: initial build.
	enc := dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("Sync #1: %v", err)
	}
	dev.Submit(enc.Finish())

	if bridge.Scene().InstanceCount() != 2 || bridge.Scene().BLASCount() != 2 {
		t.Fatalf("Sync #1 counts = (inst=%d, blas=%d), want (2, 2)", bridge.Scene().InstanceCount(), bridge.Scene().BLASCount())
	}
	atlasRebuildsAfter1 := bridge.Scene().AlphaAtlasRebuildCount()

	// Frame 2 (steady state, nothing moved): 0 alpha-atlas rebuilds AND 0 BLAS refits for stationary skinned part!
	bridge.BeginFrame()
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("Sync #2 steady: %v", err)
	}
	dev.Submit(enc.Finish())

	if got := bridge.Scene().AlphaAtlasRebuildCount(); got != atlasRebuildsAfter1 {
		t.Fatalf("steady-state Sync rebuilt alpha atlas: %d -> %d", atlasRebuildsAfter1, got)
	}
	if bridge.Scene().LastBLASRefitCount() != 0 || bridge.Scene().LastBLASBuildCount() != 0 {
		t.Fatalf("stationary skinned part triggered BLAS work: build=%d refit=%d, want (0, 0)",
			bridge.Scene().LastBLASBuildCount(), bridge.Scene().LastBLASRefitCount())
	}

	// Frame 3: move joint -> triggers exactly 1 BLAS refit!
	bridge.BeginFrame()
	joint.SetPosition(math3d.Vec3{X: 0, Y: 1.5, Z: 0})
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("Sync #3 posed: %v", err)
	}
	dev.Submit(enc.Finish())

	if bridge.Scene().LastBLASRefitCount() != 1 {
		t.Fatalf("moved joint expected 1 BLAS refit, got %d", bridge.Scene().LastBLASRefitCount())
	}

	// Frame 4: disable nSkin via SetEnabled(false) -> excluded from TLAS while keeping cached dynamic BLAS.
	bridge.BeginFrame()
	nSkin.SetEnabled(false)
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("Sync #4 disabled: %v", err)
	}
	dev.Submit(enc.Finish())
	if bridge.Scene().InstanceCount() != 1 || bridge.Scene().BLASCount() != 2 {
		t.Fatalf("disabled node state: inst=%d blas=%d, want (1, 2)", bridge.Scene().InstanceCount(), bridge.Scene().BLASCount())
	}

	// Frame 5: re-enable nSkin -> reuses cached dynamic BLAS without building a new BLAS!
	bridge.BeginFrame()
	nSkin.SetEnabled(true)
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, drawables); err != nil {
		t.Fatalf("Sync #5 re-enabled: %v", err)
	}
	dev.Submit(enc.Finish())
	if bridge.Scene().InstanceCount() != 2 || bridge.Scene().BLASCount() != 2 || bridge.Scene().LastBLASBuildCount() != 0 {
		t.Fatalf("re-enabled node rebuilt BLAS: inst=%d blas=%d built=%d, want (2, 2, 0)",
			bridge.Scene().InstanceCount(), bridge.Scene().BLASCount(), bridge.Scene().LastBLASBuildCount())
	}

	// Frame 6: remove all drawables -> prunes both dynamic & static BLASes cleanly!
	bridge.BeginFrame()
	enc = dev.BeginEncoder()
	if err := bridge.SyncDrawables(enc, nil); err != nil {
		t.Fatalf("Sync #6 empty: %v", err)
	}
	dev.Submit(enc.Finish())
	if bridge.Scene().InstanceCount() != 0 || bridge.Scene().BLASCount() != 0 {
		t.Fatalf("empty Sync did not prune BLASes: inst=%d blas=%d, want (0, 0)",
			bridge.Scene().InstanceCount(), bridge.Scene().BLASCount())
	}

	// RayTracingLights must exclude disabled area lights (EffectiveEnabled() == false).
	lEnabled := scene3d.NewNode("area_on")
	lDisabled := scene3d.NewNode("area_off")
	lDisabled.SetEnabled(false)
	built := &scenemodel.Built{
		Lights: []*scenemodel.Light{
			{Node: lEnabled, Doc: sceneformat.LightDoc{Kind: sceneformat.LightArea, Size: [2]float32{2, 2}, Shadows: true}},
			{Node: lDisabled, Doc: sceneformat.LightDoc{Kind: sceneformat.LightArea, Size: [2]float32{2, 2}, Shadows: true}},
		},
	}
	rtLights := scenemodel.RayTracingLights(built)
	if len(rtLights) != 1 {
		t.Fatalf("RayTracingLights returned %d lights, want 1 (disabled area light must be excluded)", len(rtLights))
	}

	_ = bridge.Close()
	if got := countRTResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestRayTracingLightsKeepsOnlyShadowCasters(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: fill-dir-a
        rotX: -0.7
        light: {kind: directional, intensity: 1}
      - id: fill-dir-b
        rotX: -0.9
        light: {kind: directional, intensity: 1}
      - id: fill-spot-a
        "y": 3
        rotX: -1.5708
        light: {kind: spot, intensity: 2, range: 10, outerCone: 40}
      - id: fill-spot-b
        "y": 3
        x: 2
        rotX: -1.5708
        light: {kind: spot, intensity: 2, range: 10, outerCone: 40}
      - id: key
        "y": 2
        x: 1
        light: {kind: point, intensity: 4, range: 8, shadows: true}
      - id: far-lamp
        posZ: -40
        light: {kind: point, intensity: 4, range: 8, shadows: true, fade: {begin: 8, length: 4}}
      - id: softbox
        "y": 2
        rotX: -1.5708
        light: {kind: area, size: [2, 1], intensity: 20, shadows: true}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	kinds := func() []render3d.RTShadowLightKind {
		var out []render3d.RTShadowLightKind
		for _, l := range scenemodel.RayTracingLights(built) {
			out = append(out, l.Kind)
		}
		return out
	}
	want := []render3d.RTShadowLightKind{render3d.RTShadowLightPoint, render3d.RTShadowLightArea}
	if got := kinds(); !slices.Equal(got, want) {
		t.Fatalf("RayTracingLights kinds = %v, want %v (fill lights without shadows and faded lights must not take slots)", got, want)
	}
	for _, l := range built.Lights {
		if l.Object == "softbox" {
			l.Node.SetEnabled(false)
		}
	}
	want = []render3d.RTShadowLightKind{render3d.RTShadowLightPoint}
	if got := kinds(); !slices.Equal(got, want) {
		t.Fatalf("RayTracingLights kinds with the area light disabled = %v, want %v", got, want)
	}
}

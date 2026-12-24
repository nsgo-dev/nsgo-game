package render3d_test

import (
	"errors"
	"image"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestShadowModeAndQueueFiltering(t *testing.T) {
	if render3d.ShadowOn.String() != "on" || !render3d.ShadowOn.CastsShadow() || !render3d.ShadowOn.DrawsMain() || render3d.ShadowOn.DoubleSided() {
		t.Fatalf("unexpected ShadowOn properties")
	}
	if render3d.ShadowOff.String() != "off" || render3d.ShadowOff.CastsShadow() || !render3d.ShadowOff.DrawsMain() || render3d.ShadowOff.DoubleSided() {
		t.Fatalf("unexpected ShadowOff properties")
	}
	if render3d.ShadowDoubleSided.String() != "double_sided" || !render3d.ShadowDoubleSided.CastsShadow() || !render3d.ShadowDoubleSided.DrawsMain() || !render3d.ShadowDoubleSided.DoubleSided() {
		t.Fatalf("unexpected ShadowDoubleSided properties")
	}
	if render3d.ShadowOnly.String() != "only" || !render3d.ShadowOnly.CastsShadow() || render3d.ShadowOnly.DrawsMain() || render3d.ShadowOnly.DoubleSided() {
		t.Fatalf("unexpected ShadowOnly properties")
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	vp := cam.ViewProj()

	bounds := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	items := []render3d.DrawItem{
		{ID: 1, Shadow: render3d.ShadowOn, Layer: 1 << 0, WorldBounds: bounds},
		{ID: 2, Shadow: render3d.ShadowOff, Layer: 1 << 0, WorldBounds: bounds},
		{ID: 3, Shadow: render3d.ShadowDoubleSided, Layer: 1 << 1, WorldBounds: bounds},
		{ID: 4, Shadow: render3d.ShadowOnly, Layer: 1 << 1, WorldBounds: bounds},
	}

	var q render3d.Queue
	plan := q.Build(vp, cam.Pos, items)
	if len(plan.Opaque) != 3 {
		t.Fatalf("main pass opaque = %d, want 3 (ShadowOnly skipped)", len(plan.Opaque))
	}
	if !q.Visible(1) || !q.Visible(2) || !q.Visible(3) || q.Visible(4) {
		t.Fatalf("Queue.Visible mismatch: 1=%v 2=%v 3=%v 4=%v", q.Visible(1), q.Visible(2), q.Visible(3), q.Visible(4))
	}

	// LayerMask on Queue filters main pass by layer bitmask.
	q.LayerMask = 1 << 1
	plan = q.Build(vp, cam.Pos, items)
	if len(plan.Opaque) != 1 || plan.Opaque[0].ID != 3 {
		t.Fatalf("LayerMask=1<<1 got %+v, want only ID 3", plan.Opaque)
	}

	// BuildShadowCasters honors ShadowMode and shadowMask.
	q.LayerMask = 0
	casters := q.BuildShadowCasters(vp, scene3d.LayerAll, items)
	if len(casters) != 3 {
		t.Fatalf("all shadow casters = %d, want 3 (IDs 1, 3, 4)", len(casters))
	}
	castersL1 := q.BuildShadowCasters(vp, 1<<1, items)
	if len(castersL1) != 2 {
		t.Fatalf("Layer(1) shadow casters = %d, want 2 (IDs 3, 4)", len(castersL1))
	}
	if castersL1[0].Shadow != render3d.ShadowDoubleSided || castersL1[1].Shadow != render3d.ShadowOnly {
		t.Fatalf("unexpected shadow caster modes: %+v", castersL1)
	}
}

func TestExtraCullMarginAndSkipOcclusion(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	vp := cam.ViewProj()

	// Place a small box just outside the right frustum plane at z=0 (tan(30 deg)*5 ~= 2.887).
	outside := math3d.AABB{Min: math3d.Vec3{X: 3.1, Y: -0.2, Z: -0.2}, Max: math3d.Vec3{X: 3.5, Y: 0.2, Z: 0.2}}
	var q render3d.Queue
	plan := q.Build(vp, cam.Pos, []render3d.DrawItem{{ID: 1, WorldBounds: outside}})
	if len(plan.Opaque) != 0 {
		t.Fatalf("expected outside item to frustum-cull without margin")
	}
	plan = q.Build(vp, cam.Pos, []render3d.DrawItem{{ID: 1, WorldBounds: outside, ExtraCullMargin: 0.5}})
	if len(plan.Opaque) != 1 {
		t.Fatalf("expected ExtraCullMargin to keep item inside frustum")
	}

	// Full-wall occluder at z=2 blocks items at z=-2 unless SkipOcclusion is true.
	occ := render3d.NewOcclusionBuffer(64, 64)
	occ.Clear()
	wallBounds := math3d.AABB{Min: math3d.Vec3{X: -5, Y: -5, Z: -0.1}, Max: math3d.Vec3{X: 5, Y: 5, Z: 0.1}}
	occ.Rasterize(vp, render3d.NewBoxOccluder(wallBounds, math3d.Translate(math3d.Vec3{Z: 2})))
	occ.BuildPyramid()

	behind := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -2.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: -1.5}}
	plan = q.BuildWithOcclusion(vp, cam.Pos, []render3d.DrawItem{
		{ID: 10, WorldBounds: behind, SkipOcclusion: false},
		{ID: 11, WorldBounds: behind, SkipOcclusion: true},
	}, occ)
	if len(plan.Opaque) != 1 || plan.Opaque[0].ID != 11 {
		t.Fatalf("SkipOcclusion test got %+v, want only ID 11", plan.Opaque)
	}
}

func TestVisibilityRangeHysteresisFadeAndValidation(t *testing.T) {
	// Zero value = unrestricted.
	var zero render3d.VisibilityRange
	if zero.Active() {
		t.Fatal("zero VisibilityRange must not be Active")
	}
	if err := zero.Validate(); err != nil {
		t.Fatalf("zero Validate: %v", err)
	}
	if vis, fade := zero.Evaluate(1000, false); !vis || fade != 1 {
		t.Fatalf("zero Evaluate = (%v, %v), want (true, 1)", vis, fade)
	}

	// Hard cull with hysteresis deadbands.
	hyst := render3d.VisibilityRange{
		Begin:       10,
		End:         50,
		BeginMargin: 2,
		EndMargin:   5,
		Fade:        render3d.VisibilityFadeDisabled,
	}
	if err := hyst.Validate(); err != nil {
		t.Fatalf("hyst Validate: %v", err)
	}
	// Not yet visible: enters at Begin=10, culls at 9.
	if vis, _ := hyst.Evaluate(9, false); vis {
		t.Fatal("should stay hidden at dist=9 when not previously visible")
	}
	if vis, fade := hyst.Evaluate(10, false); !vis || fade != 1 {
		t.Fatalf("dist=10 enter = (%v, %v), want (true, 1)", vis, fade)
	}
	// Once visible: stays visible down to Begin-BeginMargin=8 and up to End+EndMargin=55.
	if vis, _ := hyst.Evaluate(8.5, true); !vis {
		t.Fatal("should stay visible inside BeginMargin hysteresis")
	}
	if vis, _ := hyst.Evaluate(7.9, true); vis {
		t.Fatal("should exit below Begin-BeginMargin")
	}
	if vis, _ := hyst.Evaluate(54, true); !vis {
		t.Fatal("should stay visible inside EndMargin hysteresis")
	}
	if vis, _ := hyst.Evaluate(55.5, true); vis {
		t.Fatal("should exit beyond End+EndMargin")
	}
	// Once exited, must move back inside End=50 to re-enter.
	if vis, _ := hyst.Evaluate(52, false); vis {
		t.Fatal("should not re-enter inside EndMargin while hidden")
	}

	// Smooth screen-door dither fade.
	fadeRange := render3d.VisibilityRange{
		Begin:       10,
		End:         50,
		BeginMargin: 4,
		EndMargin:   10,
		Fade:        render3d.VisibilityFadeSelf,
	}
	if vis, fade := fadeRange.Evaluate(12, false); !vis || !(math.Abs(float64(fade-0.5)) <= 1e-5) {
		t.Fatalf("fade at Begin+halfMargin = (%v, %v), want (true, 0.5)", vis, fade)
	}
	if vis, fade := fadeRange.Evaluate(30, false); !vis || fade != 1 {
		t.Fatalf("fade in middle = (%v, %v), want (true, 1)", vis, fade)
	}
	if vis, fade := fadeRange.Evaluate(45, false); !vis || !(math.Abs(float64(fade-0.5)) <= 1e-5) {
		t.Fatalf("fade at End-halfMargin = (%v, %v), want (true, 0.5)", vis, fade)
	}
	if vis, fade := fadeRange.Evaluate(50, false); vis || fade != 0 {
		t.Fatalf("fade at End = (%v, %v), want (false, 0)", vis, fade)
	}

	// NaN / Inf / negative / End < Begin guards.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	invalid := []render3d.VisibilityRange{
		{Begin: -1},
		{End: -1},
		{BeginMargin: -1},
		{EndMargin: -1},
		{Begin: 20, End: 10},
		{Begin: nan},
		{End: inf},
		{Fade: render3d.VisibilityFadeMode(99)},
	}
	for _, r := range invalid {
		if err := r.Validate(); !errors.Is(err, render3d.ErrInvalidVisibilityRange) {
			t.Errorf("Validate(%+v) = %v, want ErrInvalidVisibilityRange", r, err)
		}
	}
	if vis, _ := fadeRange.Evaluate(nan, true); vis {
		t.Fatal("NaN distance must cull safely")
	}
	if vis, _ := fadeRange.Evaluate(inf, true); vis {
		t.Fatal("Inf distance must cull safely")
	}
	if vis, _ := (render3d.VisibilityRange{Begin: 20, End: 10}).Evaluate(15, true); vis {
		t.Fatal("inverted range End < Begin must cull safely")
	}

	// Bayer 4x4 dither threshold coverage properties.
	keptFull, keptHalf, keptZero := 0, 0, 0
	for y := range 4 {
		for x := range 4 {
			if render3d.VisibilityDitherKeep(1, x, y) {
				keptFull++
			}
			if render3d.VisibilityDitherKeep(0.5, x, y) {
				keptHalf++
			}
			if render3d.VisibilityDitherKeep(0, x, y) {
				keptZero++
			}
		}
	}
	if keptFull != 16 || keptHalf != 8 || keptZero != 0 {
		t.Fatalf("Bayer 4x4 coverage full=%d half=%d zero=%d, want 16/8/0", keptFull, keptHalf, keptZero)
	}
}

func TestVisibilityTrackerAllocsAndReentrancy(t *testing.T) {
	var vt render3d.VisibilityTracker

	// Frame 1: IDs 3, 1, 3 (duplicate) enter in sorted order [1, 3].
	vt.UpdateIDs([]uint64{3, 1, 3})
	if !slices.Equal(vt.Entered(), []uint64{1, 3}) || len(vt.Exited()) != 0 {
		t.Fatalf("frame 1 entered=%v exited=%v", vt.Entered(), vt.Exited())
	}
	if !vt.Visible(1) || vt.Visible(2) || !vt.Visible(3) || vt.VisibleCount() != 2 {
		t.Fatalf("frame 1 visibility state wrong")
	}

	// Frame 2: ID 1 exits, ID 2 enters.
	vt.UpdateIDs([]uint64{2, 3})
	if !slices.Equal(vt.Entered(), []uint64{2}) || !slices.Equal(vt.Exited(), []uint64{1}) {
		t.Fatalf("frame 2 entered=%v exited=%v", vt.Entered(), vt.Exited())
	}

	// Re-entrancy safety: callback tries to call Dispatch recursively and Reset.
	var gotEnter, gotExit []uint64
	vt.Dispatch(
		func(id uint64) {
			gotEnter = append(gotEnter, id)
			vt.Dispatch(func(uint64) { t.Error("recursive Dispatch must be ignored") }, nil)
			vt.Reset()
		},
		func(id uint64) {
			gotExit = append(gotExit, id)
		},
	)
	if !slices.Equal(gotEnter, []uint64{2}) || !slices.Equal(gotExit, []uint64{1}) {
		t.Fatalf("Dispatch saw entered=%v exited=%v", gotEnter, gotExit)
	}

	// Zero steady-state allocations.
	frameA := []uint64{1, 2, 3, 4}
	frameB := []uint64{2, 3, 4, 5}
	vt.UpdateIDs(frameA)
	vt.UpdateIDs(frameB)
	vt.Dispatch(func(uint64) {}, func(uint64) {})
	allocs := testing.AllocsPerRun(100, func() {
		vt.UpdateIDs(frameA)
		vt.Dispatch(func(uint64) {}, func(uint64) {})
		vt.UpdateIDs(frameB)
		vt.Dispatch(func(uint64) {}, func(uint64) {})
	})
	if allocs != 0 {
		t.Fatalf("steady-state VisibilityTracker allocs = %v, want 0", allocs)
	}
}

func TestCPUShadingLightMaskParity(t *testing.T) {
	mat := render3d.PBRMaterial{BaseColor: math3d.Vec3One(), Roughness: 0.8}
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3{X: 1}, Intensity: 2, LightMask: 1 << 0},
		},
		Point: []render3d.PointLight{
			{Position: math3d.Vec3{Y: 2}, Color: math3d.Vec3{Y: 1}, Intensity: 4, Range: 10, LightMask: 1 << 1},
		},
		Spot: []render3d.SpotLight{
			{Position: math3d.Vec3{Y: 2}, Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3{Z: 1}, Intensity: 4, Range: 10, InnerConeAngle: 0.2, OuterConeAngle: 0.6, LightMask: 1 << 2},
		},
	}

	pos := math3d.Vec3Zero()
	n := math3d.Vec3Up()
	view := math3d.Vec3{Y: 1, Z: 1}.Norm()
	fullVis := render3d.LightVisibility{Directional0: 1, Point0: 1, Spot0: 1}

	c0 := render3d.ShadePointLayered(pos, n, view, mat, rig, fullVis, 1<<0)
	c1 := render3d.ShadePointLayered(pos, n, view, mat, rig, fullVis, 1<<1)
	c2 := render3d.ShadePointLayered(pos, n, view, mat, rig, fullVis, 1<<2)
	c3 := render3d.ShadePointLayered(pos, n, view, mat, rig, fullVis, 1<<3)

	if !(c0.X > c0.Y+0.2) || !(c0.X > c0.Z+0.2) {
		t.Errorf("layer 0 should be red-lit by directional light, got %v", c0)
	}
	if !(c1.Y > c1.X+0.2) || !(c1.Y > c1.Z+0.2) {
		t.Errorf("layer 1 should be green-lit by point light, got %v", c1)
	}
	if !(c2.Z > c2.X+0.2) || !(c2.Z > c2.Y+0.2) {
		t.Errorf("layer 2 should be blue-lit by spot light, got %v", c2)
	}
	if !(math.Abs(float64(c3.X-0.1)) <= 1e-4) || !(math.Abs(float64(c3.Y-0.1)) <= 1e-4) || !(math.Abs(float64(c3.Z-0.1)) <= 1e-4) {
		t.Errorf("layer 3 should receive ambient only (0.1), got %v", c3)
	}

	// Clustered local light mask check.
	cl, err := render3d.ClusterLightFromPoint(render3d.PointLight{
		Position:  math3d.Vec3{Y: 2},
		Color:     math3d.Vec3{X: 1, Y: 1},
		Intensity: 5,
		Range:     10,
		LightMask: 1 << 4,
	})
	if err != nil {
		t.Fatalf("ClusterLightFromPoint: %v", err)
	}
	ambientOnly := render3d.LightRig{Ambient: rig.Ambient}
	clMatch := render3d.ShadeClusteredPointLayered(pos, n, view, mat, ambientOnly, []render3d.ClusterLight{cl}, 1<<4)
	clMiss := render3d.ShadeClusteredPointLayered(pos, n, view, mat, ambientOnly, []render3d.ClusterLight{cl}, 1<<0)
	if !(clMatch.X > clMiss.X+0.3) {
		t.Errorf("clustered light mask mismatch: match=%v miss=%v", clMatch, clMiss)
	}

	// ShadeClusteredGridPoint must also respect LightMask for default layer 0 (matching shade_pbr_clustered).
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1, Z: 5}, math3d.DegToRad(60), 1, 0.1, 50)
	cam.LookAt(pos, math3d.Vec3Up())
	grid, err := render3d.NewClusterGrid(render3d.DefaultClusterConfig())
	if err != nil {
		t.Fatalf("NewClusterGrid: %v", err)
	}
	grid.AssignLights(cam.ViewMatrix(), cam.ProjMatrix(), 0.1, 50, []render3d.ClusterLight{cl})
	gridOut := render3d.ShadeClusteredGridPoint(pos, n, view, mat, ambientOnly, grid, cam.ViewMatrix(), cam.ProjMatrix(), 64, 64)
	if !(math.Abs(float64(gridOut.X-clMiss.X)) <= 1e-4) {
		t.Errorf("ShadeClusteredGridPoint ignored LightMask on non-default layer: got %v, want ambient %v", gridOut, clMiss)
	}
}

func TestGPUVisibilityLightMaskAndDitherFade(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.WriteCamera(cam)

	// Red directional light affects bit 0 only; green point light affects bit 1 only.
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.05}, Intensity: 1},
		Directional: []render3d.DirectionalLight{
			{Direction: math3d.Vec3{Z: -1}, Color: math3d.Vec3{X: 1, Y: 0, Z: 0}, Intensity: 3, LightMask: 1 << 0},
		},
		Point: []render3d.PointLight{
			{Position: math3d.Vec3{X: 1, Y: 0, Z: 2}, Color: math3d.Vec3{X: 0, Y: 1, Z: 0}, Intensity: 8, Range: 10, LightMask: 1 << 1},
		},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()

	// Front-facing quad in XY plane.
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.7, Y: -0.7, Z: 0},
			{X: 0.7, Y: -0.7, Z: 0},
			{X: 0.7, Y: 0.7, Z: 0},
			{X: -0.7, Y: 0.7, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gpuQuad, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer gpuQuad.Close()

	makeDraw := func(shared *gpu.BindGroupLayout, x, y float32, layer uint32, fade float32) *render3d.PBRDrawBuffer {
		u := render3d.NewPBRDrawUniform(math3d.Translate(math3d.Vec3{X: x, Y: y}), render3d.PBRMaterial{
			BaseColor: math3d.Vec3One(),
			Roughness: 0.9,
		})
		u.Layer = layer
		u.Fade = fade
		buf, err := render3d.NewPBRDrawBuffer(nil, dev, shared, u, false)
		if err != nil {
			t.Fatalf("NewPBRDrawBuffer: %v", err)
		}
		return buf
	}

	// Left-top: Layer 0 (red lit), Right-top: Layer 1 (green lit), Bottom-left: Layer 2 (ambient only), Bottom-right: Layer 0 with Fade=0.5 (50% dithered).
	d0 := makeDraw(nil, -1.0, 1.0, 1<<0, 1.0)
	defer d0.Close()
	d1 := makeDraw(d0.Layout(), 1.0, 1.0, 1<<1, 1.0)
	defer d1.Close()
	d2 := makeDraw(d0.Layout(), -1.0, -1.0, 1<<2, 1.0)
	defer d2.Close()
	d3 := makeDraw(d0.Layout(), 1.0, -1.0, 1<<0, 0.5)
	defer d3.Close()

	mod, err := gpu.CompileWGSL(render3d.LitPBRWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "lit_pbr_mask_test",
		Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), lightBuf.Layout(), d0.Layout()},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer pipe.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000080)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
	for _, db := range []*render3d.PBRDrawBuffer{d0, d1, d2, d3} {
		pass.SetBindGroup(render3d.PBRDrawGroup, db.BindGroup())
		gpuQuad.Draw(pass)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	// Top-left center (~16, 16): Layer 0 -> bright red, low green.
	c0 := img.RGBAAt(16, 16)
	if c0.R < 150 || c0.G > 80 {
		t.Errorf("Layer 0 pixel = %v, want bright red from directional light", c0)
	}
	// Top-right center (~48, 16): Layer 1 -> bright green, low red.
	c1 := img.RGBAAt(48, 16)
	if c1.G < 150 || c1.R > 80 {
		t.Errorf("Layer 1 pixel = %v, want bright green from point light", c1)
	}
	// Bottom-left center (~16, 48): Layer 2 -> excluded from both lights (dark ambient, not blue background).
	c2 := img.RGBAAt(16, 48)
	if c2.R > 90 || c2.G > 90 || c2.B > 90 {
		t.Errorf("Layer 2 pixel = %v, want dark ambient only", c2)
	}
	// Bottom-right region ([40..55], [40..55]): Fade=0.5 -> exactly 50% red pixels and 50% blue clear pixels matching VisibilityDitherKeep per pixel.
	redCount, clearCount := 0, 0
	for y := 40; y < 56; y++ {
		for x := 40; x < 56; x++ {
			c := img.RGBAAt(x, y)
			wantKeep := render3d.VisibilityDitherKeep(0.5, x, y)
			if c.R > 150 && c.B < 80 {
				redCount++
				if !wantKeep {
					t.Errorf("Fade=0.5 pixel (%d,%d) kept on GPU, want discarded", x, y)
				}
			} else if c.B > 100 && c.R < 30 {
				clearCount++
				if wantKeep {
					t.Errorf("Fade=0.5 pixel (%d,%d) discarded on GPU, want kept", x, y)
				}
			}
		}
	}
	if redCount != 128 || clearCount != 128 {
		t.Errorf("Fade=0.5 16x16 region got red=%d clear=%d, want 128/128 (exact 50%% Bayer 4x4 screen-door)", redCount, clearCount)
	}
}

func TestGPUShadowOnlyOffAndDoubleSided(t *testing.T) {
	const w, h = 64, 64
	// renderMode draws the caster with DrawCasterWithMode, or with DrawCasterWithWinding and the winding *mirrored when mirrored is non-nil.
	renderMode := func(mode render3d.ShadowMode, backFacingCaster bool, mirrored *bool) *image.RGBA {
		t.Helper()
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5, Z: 5}, math3d.DegToRad(50), 1, 0.1, 30)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.WriteCamera(cam)

		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1},
			Directional: []render3d.DirectionalLight{
				{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 3},
			},
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		defer lightBuf.Close()

		smOpts := render3d.DefaultShadowMapOptions()
		smOpts.Label = "test_sm"
		smOpts.Resolution = 128
		smOpts.MaxCasters = 8
		sm, err := render3d.NewDirectionalShadowMap(nil, dev, smOpts)
		if err != nil {
			t.Fatalf("NewDirectionalShadowMap: %v", err)
		}
		defer sm.Close()

		bounds := math3d.AABB{Min: math3d.Vec3{X: -4, Y: -1, Z: -4}, Max: math3d.Vec3{X: 4, Y: 4, Z: 4}}
		cfg := render3d.DefaultDirectionalShadowConfig()
		cfg.Resolution = 128
		cfg.Direction = math3d.Vec3{Y: -1}
		if _, err := sm.UpdateBounds(dev, cfg, bounds); err != nil {
			t.Fatalf("UpdateBounds: %v", err)
		}

		floorMesh := shadowFloorMesh(4)
		gpuFloor, err := render3d.UploadMesh(nil, dev, floorMesh, render3d.MeshUpload{Label: "floor"})
		if err != nil {
			t.Fatalf("UploadMesh floor: %v", err)
		}
		defer gpuFloor.Close()

		var casterMesh render3d.Mesh
		if backFacingCaster {
			// Single-sided horizontal quad facing DOWN (-Y), so its back face faces the sun (+Y).
			down := math3d.Vec3{Y: -1}
			casterMesh = render3d.Mesh{
				Positions: []math3d.Vec3{
					{X: -1, Y: 0, Z: -1},
					{X: 1, Y: 0, Z: -1},
					{X: 1, Y: 0, Z: 1},
					{X: -1, Y: 0, Z: 1},
				},
				Normals: []math3d.Vec3{down, down, down, down},
				UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
				Indices: []uint32{0, 1, 2, 0, 2, 3},
			}
		} else {
			casterMesh = shadowBoxMesh()
		}
		gpuCaster, err := render3d.UploadMesh(nil, dev, casterMesh, render3d.MeshUpload{Label: "caster"})
		if err != nil {
			t.Fatalf("UploadMesh caster: %v", err)
		}
		defer gpuCaster.Close()

		floorU := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 0.9})
		floorDraw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, floorU, false)
		if err != nil {
			t.Fatalf("floorDraw: %v", err)
		}
		defer floorDraw.Close()

		casterModel := math3d.Translate(math3d.Vec3{Y: 2})
		casterU := render3d.NewPBRDrawUniform(casterModel, render3d.PBRMaterial{BaseColor: math3d.Vec3{X: 0.9, Y: 0.1, Z: 0.1}, Roughness: 0.6})
		casterDraw, err := render3d.NewPBRDrawBuffer(nil, dev, floorDraw.Layout(), casterU, false)
		if err != nil {
			t.Fatalf("casterDraw: %v", err)
		}
		defer casterDraw.Close()

		mod, err := gpu.CompileWGSL(render3d.LitPBRShadowWGSL)
		if err != nil {
			t.Fatalf("CompileWGSL: %v", err)
		}
		pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         "lit_shadow_mode",
			Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), lightBuf.Layout(), floorDraw.Layout(), sm.Layout()},
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
			DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
			Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
		})
		if err != nil {
			t.Fatalf("CreatePipeline: %v", err)
		}
		defer pipe.Close()

		enc := dev.BeginEncoder()
		if sp := sm.BeginShadowPass(dev, enc); sp != nil {
			if mirrored != nil {
				sm.DrawCasterWithWinding(sp, gpuCaster, casterModel, mode, *mirrored)
			} else {
				sm.DrawCasterWithMode(sp, gpuCaster, casterModel, mode)
			}
			sp.End()
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000040)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		pass.SetBindGroup(render3d.ShadowGroup, sm.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, floorDraw.BindGroup())
		gpuFloor.Draw(pass)
		if mode.DrawsMain() {
			pass.SetBindGroup(render3d.PBRDrawGroup, casterDraw.BindGroup())
			gpuCaster.Draw(pass)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	// Center pixel (32, 32) lands on the floor at (0, 0, 0) directly beneath the caster.
	imgOff := renderMode(render3d.ShadowOff, false, nil)
	imgOnly := renderMode(render3d.ShadowOnly, false, nil)
	cLit := imgOff.RGBAAt(32, 32)
	cShadowOnly := imgOnly.RGBAAt(32, 32)
	if cLit.R < 150 {
		t.Fatalf("ShadowOff floor center = %v, expected bright lit floor", cLit)
	}
	if cShadowOnly.R >= cLit.R-60 {
		t.Fatalf("ShadowOnly floor center = %v (vs lit %v), expected dark shadow on floor", cShadowOnly, cLit)
	}
	// Verify the red caster itself did NOT draw in ShadowOnly (at y=2 projected slightly above center).
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := imgOnly.RGBAAt(x, y)
			if int(c.R)-int(c.G) > 60 {
				t.Fatalf("ShadowOnly drew red caster pixel %v at (%d,%d)", c, x, y)
			}
		}
	}

	// Back-facing single-sided quad: ShadowOn culls back faces (no shadow), ShadowDoubleSided casts shadow!
	imgBackOn := renderMode(render3d.ShadowOn, true, nil)
	imgBackDS := renderMode(render3d.ShadowDoubleSided, true, nil)
	cBackOn := imgBackOn.RGBAAt(32, 32)
	cBackDS := imgBackDS.RGBAAt(32, 32)
	if cBackOn.R < 150 {
		t.Fatalf("back-facing ShadowOn floor center = %v, expected no shadow (culled)", cBackOn)
	}
	if cBackDS.R >= cBackOn.R-60 {
		t.Fatalf("back-facing ShadowDoubleSided floor center = %v (vs %v), expected dark shadow", cBackDS, cBackOn)
	}

	// DrawCasterWithWinding takes the winding from its argument, not from the model: told the quad is mirrored, the shadow map takes its clockwise triangles as front faces, so it casts; told it is not, it is culled as DrawCasterWithMode culls it.
	yes, no := true, false
	if c := renderMode(render3d.ShadowOn, true, &yes).RGBAAt(32, 32); c.R >= cBackOn.R-60 {
		t.Fatalf("back-facing caster drawn mirrored: floor center = %v (vs %v), expected dark shadow", c, cBackOn)
	}
	if c := renderMode(render3d.ShadowOn, true, &no).RGBAAt(32, 32); c != cBackOn {
		t.Fatalf("back-facing caster drawn unmirrored: floor center = %v, want %v as with DrawCasterWithMode", c, cBackOn)
	}
}

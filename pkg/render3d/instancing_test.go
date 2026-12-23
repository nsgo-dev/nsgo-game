package render3d_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestAppendInstanceDataDeterministic(t *testing.T) {
	m := math3d.Translate(math3d.Vec3{X: 2, Y: 3, Z: 4})
	got := render3d.AppendInstanceData(nil, []math3d.Mat4{m}, []core.Color{0x11223344}, []math3d.Vec4{{X: 5, Y: 6, Z: 7, W: 8}})
	if len(got) != render3d.InstanceStride {
		t.Fatalf("packed length %d, want %d", len(got), render3d.InstanceStride)
	}
	if binary.LittleEndian.Uint32(got[render3d.InstanceModelOffset+12:]) != math.Float32bits(0) {
		t.Fatalf("unexpected matrix bytes")
	}
	if got[render3d.InstanceColorOffset] != 0x11 || got[render3d.InstanceColorOffset+3] != 0x44 {
		t.Fatalf("color bytes = %x, want 11223344", got[render3d.InstanceColorOffset:render3d.InstanceColorOffset+4])
	}
	if v := math.Float32frombits(binary.LittleEndian.Uint32(got[render3d.InstanceCustomOffset:])); v != 5 {
		t.Fatalf("custom x = %v, want 5", v)
	}
	again := render3d.AppendInstanceData(nil, []math3d.Mat4{m}, []core.Color{0x11223344}, []math3d.Vec4{{X: 5, Y: 6, Z: 7, W: 8}})
	if string(got) != string(again) {
		t.Fatal("packing is not deterministic")
	}
}

func TestMultiMeshValidationAndCount(t *testing.T) {
	m := render3d.MultiMesh{Transforms: make([]math3d.Mat4, 2), VisibleInstanceCount: 99}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := m.Count(); got != 2 {
		t.Fatalf("Count = %d, want 2", got)
	}
	m.Colors = []core.Color{0}
	if err := m.Validate(); err == nil {
		t.Fatal("expected color length error")
	}
	m.Colors = nil
	m.VisibleInstanceCount = -1
	if err := m.Validate(); err == nil {
		t.Fatal("expected negative visible count error")
	}
}

func TestInstancedMeshLayout(t *testing.T) {
	layout := render3d.InstancedMeshLayout()
	if layout.Stride != render3d.InstanceStride || len(layout.Attributes) != 6 {
		t.Fatalf("layout = %#v", layout)
	}
	if layout.StepMode != gpu.StepInstance {
		t.Fatalf("step mode = %d", layout.StepMode)
	}
}

func TestMultiMeshVisibleBoundsAndCullFrustum(t *testing.T) {
	local := math3d.AABB{
		Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	}
	nanMat := math3d.Mat4Identity()
	nanMat[12] = float32(math.NaN())

	mm := render3d.MultiMesh{
		Transforms: []math3d.Mat4{
			math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 0}),                                                      // 0: inside, visible
			math3d.Translate(math3d.Vec3{X: 0.5, Y: 0, Z: 0}),                                                    // 1: inside, hidden
			math3d.Translate(math3d.Vec3{X: 50, Y: 0, Z: 0}),                                                     // 2: outside frustum
			math3d.Translate(math3d.Vec3{X: -1, Y: 0, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: -2, Y: 0.5, Z: 1})), // 3: mirrored non-uniform, inside (omitted from Visible -> default visible)
			nanMat,                                                                                               // 4: non-finite, skipped
			math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 0}),                                                      // 5: beyond VisibleInstanceCount
		},
		Visible:              []bool{true, false, true}, // shorter than Transforms: indices >= 3 default to visible
		VisibleInstanceCount: 5,
	}
	if err := mm.Validate(); err != nil {
		t.Fatalf("Validate with shorter Visible: %v", err)
	}

	// Bounds should include 0 ([-0.5..0.5]), 2 ([49.5..50.5]), and 3 ([-2..0, -0.25..0.25, -0.5..0.5]),
	// excluding hidden 1, non-finite 4, and prefix-excluded 5.
	b := mm.Bounds(local)
	if !(math.Abs(float64(b.Min.X-(-2))) <= 1e-4) || !(math.Abs(float64(b.Max.X-50.5)) <= 1e-4) {
		t.Fatalf("Bounds = %+v, want Min.X=-2 Max.X=50.5", b)
	}

	view := math3d.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 1, Z: 0})
	proj := math3d.PerspectiveNO(math3d.DegToRad(60), 1, 0.1, 20)
	frustum := math3d.FrustumFromMat4NO(proj.Mul(view))

	out := make([]int, 0, 8)
	out = mm.CullFrustum(frustum, local, out)
	if len(out) != 2 || out[0] != 0 || out[1] != 3 {
		t.Fatalf("CullFrustum = %v, want [0 3]", out)
	}

	// Empty local bounds returns empty.
	if empty := mm.CullFrustum(frustum, math3d.AABBEmpty(), out); len(empty) != 0 {
		t.Fatalf("CullFrustum(empty) = %v, want empty", empty)
	}
	if eb := mm.Bounds(math3d.AABBEmpty()); !eb.Empty() {
		t.Fatalf("Bounds(empty) = %+v, want empty", eb)
	}

	// Verify 0 steady-state allocations on CullFrustum.
	allocs := testing.AllocsPerRun(200, func() {
		out = mm.CullFrustum(frustum, local, out)
	})
	if allocs != 0 {
		t.Fatalf("MultiMesh.CullFrustum allocs = %v, want 0", allocs)
	}
}

const testInstancedQuadWGSL = `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) m0: vec4<f32>,
	@location(4) m1: vec4<f32>,
	@location(5) m2: vec4<f32>,
	@location(6) m3: vec4<f32>,
	@location(7) inst_color: vec4<f32>,
	@location(8) inst_custom: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let p = in.m0 * in.pos.x + in.m1 * in.pos.y + in.m2 * in.pos.z + in.m3;
	out.clip = vec4<f32>(p.xyz, 1.0);
	out.color = vec4<f32>(clamp(in.inst_color.rgb + in.inst_custom.rgb, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

func makeUnitQuadMesh() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.2, Y: -0.2, Z: 0.5},
			{X: 0.2, Y: -0.2, Z: 0.5},
			{X: 0.2, Y: 0.2, Z: 0.5},
			{X: -0.2, Y: 0.2, Z: 0.5},
		},
		Normals: []math3d.Vec3{
			{X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func TestInstanceBufferUpdateRangeAndDeferredRetire(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// Scope owner-capture: create and re-run inside a reactive core.Effect while owned by outerScope.
	var (
		outerScope *core.Scope
		deadScope  *core.Scope
		tick       *core.Signal[int]
		ib         *render3d.InstanceBuffer
		createErr  error
	)
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		deadScope = cx.Child()
		deadScope.Dispose()
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			_ = tick.Get()
			if ib == nil && createErr == nil {
				ib, createErr = render3d.NewInstanceBuffer(outerScope, dev, render3d.InstanceBufferOptions{
					Label:    "test_update_range",
					Capacity: 3,
				})
			}
		})
		return core.View{}
	})
	if createErr != nil {
		t.Fatalf("NewInstanceBuffer: %v", createErr)
	}
	// Re-run effect so its previous iteration scope is disposed; ib must survive under outerScope.
	tick.Set(1)
	if !ib.Valid() {
		t.Fatal("InstanceBuffer became invalid after reactive Effect re-run")
	}
	if _, err := render3d.NewInstanceBuffer(deadScope, dev, render3d.InstanceBufferOptions{Capacity: 2}); err == nil {
		t.Fatal("expected error for disposed scope")
	}

	// Validation checks on UpdateRange.
	if err := ib.UpdateRange(-1, []math3d.Mat4{math3d.Mat4Identity()}, nil, nil); err == nil {
		t.Fatal("expected error for negative first index")
	}
	if err := ib.UpdateRange(2, make([]math3d.Mat4, 2), nil, nil); err == nil {
		t.Fatal("expected error for UpdateRange exceeding capacity")
	}
	if err := ib.UpdateRange(0, make([]math3d.Mat4, 2), make([][4]float32, 1), nil); err == nil {
		t.Fatal("expected error for mismatched colors length")
	}
	if err := ib.UpdateRange(0, make([]math3d.Mat4, 2), nil, make([][4]float32, 1)); err == nil {
		t.Fatal("expected error for mismatched custom length")
	}

	// Initial upload of 3 colored quads: left (red), center (green), right (blue).
	transforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -0.6, Y: 0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.0, Y: 0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.6, Y: 0, Z: 0}),
	}
	colors := []core.Color{0xff0000ff, 0x00ff00ff, 0x0000ffff}
	if err := ib.Upload(transforms, colors, nil); err != nil {
		t.Fatalf("Upload: %v", err)
	}

	// Partial update ONLY instance 1 (center -> top, green -> yellow via color + custom).
	if err := ib.UpdateRange(
		1,
		[]math3d.Mat4{math3d.Translate(math3d.Vec3{X: 0.0, Y: 0.5, Z: 0})},
		[][4]float32{{1, 0, 0, 1}},
		[][4]float32{{0, 1, 0, 0}},
	); err != nil {
		t.Fatalf("UpdateRange: %v", err)
	}
	if ib.Count() != 3 {
		t.Fatalf("Count after partial UpdateRange = %d, want 3", ib.Count())
	}

	gm, err := render3d.UploadMesh(outerScope, dev, makeUnitQuadMesh(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	mod, err := gpu.CompileWGSL(testInstancedQuadWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(outerScope, gpu.PipelineDesc{
		Label:         "inst_quad",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}

	// Pass 1 draws 3 instances from initial buffer, then grow buffer mid-encoder and draw 4th instance in pass 2.
	enc := dev.BeginEncoder()
	pass1 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	pass1.SetPipeline(pipe)
	gm.DrawInstanced(pass1, ib, 0, 3)
	pass1.End()

	// Growing ib mid-encoder must NOT close the old buffer before submission.
	grownTransforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -0.6, Y: 0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.0, Y: 0.5, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.6, Y: 0, Z: 0}),
		math3d.Translate(math3d.Vec3{X: 0.0, Y: -0.5, Z: 0}),
	}
	grownColors := []core.Color{0xff0000ff, 0xffff00ff, 0x0000ffff, 0x00ffffff}
	if err := ib.Upload(grownTransforms, grownColors, nil); err != nil {
		t.Fatalf("Upload grow: %v", err)
	}
	if ib.Capacity() < 4 {
		t.Fatalf("Capacity after grow = %d, want >= 4", ib.Capacity())
	}

	pass2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadLoad, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreStore},
	})
	pass2.SetPipeline(pipe)
	gm.DrawInstanced(pass2, ib, 3, 1) // draw only the 4th (cyan) quad at bottom
	pass2.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	img := sr.Image()
	checkPixel := func(name string, x, y int, wantR, wantG, wantB uint8) {
		t.Helper()
		c := img.RGBAAt(x, y)
		if c.R != wantR || c.G != wantG || c.B != wantB {
			t.Errorf("%s (%d,%d) = (%d,%d,%d), want (%d,%d,%d)", name, x, y, c.R, c.G, c.B, wantR, wantG, wantB)
		}
	}
	// NDC (-0.6, 0) -> x≈12, y=32 (red, untouched by UpdateRange)
	checkPixel("left-red", 12, 32, 255, 0, 0)
	// NDC (0, 0) -> x=32, y=32 (black, moved away by UpdateRange)
	checkPixel("center-empty", 32, 32, 0, 0, 0)
	// NDC (0, +0.5) -> x=32, y=16 (yellow = red color + green custom from UpdateRange)
	checkPixel("top-yellow", 32, 16, 255, 255, 0)
	// NDC (+0.6, 0) -> x≈51, y=32 (blue, untouched by UpdateRange)
	checkPixel("right-blue", 51, 32, 0, 0, 255)
	// NDC (0, -0.5) -> x=32, y=48 (cyan from pass 2 after mid-encoder grow)
	checkPixel("bottom-cyan", 32, 48, 0, 255, 255)

	// BeginFrame flushes retired buffers; Close releases everything cleanly.
	ib.BeginFrame()
	if err := ib.Close(); err != nil {
		t.Fatalf("ib.Close: %v", err)
	}
	if err := gm.Close(); err != nil {
		t.Fatalf("gm.Close: %v", err)
	}
	outerScope.Dispose()

	afterSummary := render3d.ResourceSummary()
	if afterSummary != baseSummary {
		t.Fatalf("GPU resource leak: after=%+v != base=%+v", afterSummary, baseSummary)
	}
}

func TestInstanceBufferCapacityOverflowGuard(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	if _, err := render3d.NewInstanceBuffer(nil, sr.Device(), render3d.InstanceBufferOptions{
		Capacity: math.MaxInt/render3d.InstanceStride + 1,
	}); err == nil {
		t.Fatal("expected capacity overflow error")
	}
}

func TestGPUCullerCullMultiMeshWithVisibleMask(t *testing.T) {
	for _, forceCPU := range []bool{false, true} {
		name := "gpu"
		if forceCPU {
			name = "cpu_fallback"
		}
		t.Run(name, func(t *testing.T) {
			baseSummary := render3d.ResourceSummary()
			const w, h = 64, 64
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			gm, err := render3d.UploadMesh(nil, dev, makeUnitQuadMesh(), render3d.MeshUpload{Label: "cull_quad"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			defer gm.Close()

			culler, err := render3d.NewGPUCuller(nil, dev, render3d.GPUCullerOptions{
				Label:            "cull_visible_" + name,
				ForceCPUFallback: forceCPU,
			})
			if err != nil {
				t.Fatalf("NewGPUCuller: %v", err)
			}
			defer func() {
				_ = culler.Close()
				_ = gm.Close()
				if got := render3d.ResourceSummary(); got != baseSummary {
					t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
				}
			}()

			// Index 0 and 2 are hidden (Visible=false); index 1 (top-right green) and 3 (bottom-left blue) are visible.
			mm := render3d.MultiMesh{
				Mesh: gm,
				Transforms: []math3d.Mat4{
					math3d.Translate(math3d.Vec3{X: -0.5, Y: 0.5, Z: 0}),  // 0: hidden red
					math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0}),   // 1: visible green
					math3d.Translate(math3d.Vec3{X: 0.5, Y: -0.5, Z: 0}),  // 2: hidden yellow
					math3d.Translate(math3d.Vec3{X: -0.5, Y: -0.5, Z: 0}), // 3: visible blue
				},
				Colors:  []core.Color{0xff0000ff, 0x00ff00ff, 0xffff00ff, 0x0000ffff},
				Visible: []bool{false, true, false, true},
			}

			mod, err := gpu.CompileWGSL(testInstancedQuadWGSL)
			if err != nil {
				t.Fatalf("CompileWGSL: %v", err)
			}
			pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         "cull_vis_pipe",
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
				Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
			})
			if err != nil {
				t.Fatalf("CreatePipeline: %v", err)
			}
			defer pipe.Close()

			culler.BeginFrame()
			enc := dev.BeginEncoder()
			res, err := culler.CullMultiMesh(enc, mm, render3d.GPUCullOptions{
				ViewProj: math3d.Mat4Identity(),
			})
			if err != nil {
				t.Fatalf("CullMultiMesh: %v", err)
			}
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
			})
			pass.SetPipeline(pipe)
			if err := mm.DrawCulled(pass, res); err != nil {
				t.Fatalf("DrawCulled: %v", err)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			culler.BeginFrame()

			img := sr.Image()
			check := func(label string, x, y int, r, g, b uint8) {
				t.Helper()
				c := img.RGBAAt(x, y)
				if c.R != r || c.G != g || c.B != b {
					t.Errorf("%s (%d,%d) = (%d,%d,%d), want (%d,%d,%d)", label, x, y, c.R, c.G, c.B, r, g, b)
				}
			}
			check("hidden-0-top-left-black", 16, 16, 0, 0, 0)
			check("visible-1-top-right-green", 48, 16, 0, 255, 0)
			check("hidden-2-bottom-right-black", 48, 48, 0, 0, 0)
			check("visible-3-bottom-left-blue", 16, 48, 0, 0, 255)
		})
	}
}

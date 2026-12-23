package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeTriangleMesh(half float32) mesh3d.Mesh {
	return mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: -half, Z: 0.5},
			{X: half, Y: -half, Z: 0.5},
			{X: 0, Y: half, Z: 0.5},
		},
		Normals: []math3d.Vec3{
			{X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1},
			{X: 0, Y: 0, Z: 1},
		},
		// Non-indexed deliberately to verify non-indexed support in BatchedMesh.
	}
}

func makeIndexedQuadMesh(half float32) mesh3d.Mesh {
	return mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -half, Y: -half, Z: 0.5},
			{X: half, Y: -half, Z: 0.5},
			{X: half, Y: half, Z: 0.5},
			{X: -half, Y: half, Z: 0.5},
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

func TestBatchedMeshValidationAndLifecycle(t *testing.T) {
	baseSummary := render3d.ResourceSummary()

	if _, err := render3d.NewBatchedMesh(nil, nil, render3d.BatchedMeshOptions{}); err == nil {
		t.Fatal("expected error for nil device")
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// Scope owner-capture: create and grow inside a reactive core.Effect owned by outerScope.
	var (
		outerScope *core.Scope
		deadScope  *core.Scope
		tick       *core.Signal[int]
		bm         *render3d.BatchedMesh
		createErr  error
	)
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		deadScope = cx.Child()
		deadScope.Dispose()
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			_ = tick.Get()
			if bm == nil && createErr == nil {
				bm, createErr = render3d.NewBatchedMesh(outerScope, dev, render3d.BatchedMeshOptions{
					Label:        "test_batch",
					MaxVertices:  4,
					MaxIndices:   6,
					MaxInstances: 2,
					IndexFormat:  gpu.IndexUint16,
				})
			}
		})
		return core.View{}
	})
	if createErr != nil {
		t.Fatalf("NewBatchedMesh: %v", createErr)
	}
	tick.Set(1)
	if !bm.Valid() {
		t.Fatal("BatchedMesh invalidated by reactive Effect re-run")
	}

	if _, err := render3d.NewBatchedMesh(deadScope, dev, render3d.BatchedMeshOptions{}); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("NewBatchedMesh(disposed) = %v, want ErrInvalidBatchedMesh", err)
	}
	if _, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{IndexFormat: gpu.IndexFormat(99)}); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("NewBatchedMesh(bad format) = %v, want ErrInvalidBatchedMesh", err)
	}

	// Invalid geometry inputs.
	if _, err := bm.AddGeometry(nil); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("AddGeometry(nil) = %v, want ErrInvalidBatchedMesh", err)
	}
	badMesh := mesh3d.Mesh{Positions: []math3d.Vec3{{X: float32(math.NaN())}, {}, {}}}
	if _, err := bm.AddGeometry(&badMesh); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("AddGeometry(NaN) = %v, want ErrInvalidBatchedMesh", err)
	}

	// Add 2 geometries (triggers arena growth from initial 4 verts / 6 indices).
	tri := makeTriangleMesh(0.2)
	quad := makeIndexedQuadMesh(0.2)
	gTri, err := bm.AddGeometry(&tri)
	if err != nil {
		t.Fatalf("AddGeometry(tri): %v", err)
	}
	gQuad, err := bm.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("AddGeometry(quad): %v", err)
	}
	if bm.GeometryCount() != 2 {
		t.Fatalf("GeometryCount = %d, want 2", bm.GeometryCount())
	}

	// Add instances, mutate, validate non-finite rejection.
	i0, err := bm.AddInstance(gTri)
	if err != nil {
		t.Fatalf("AddInstance(gTri): %v", err)
	}
	i1, err := bm.AddInstance(gQuad)
	if err != nil {
		t.Fatalf("AddInstance(gQuad): %v", err)
	}
	if bm.InstanceCount() != 2 {
		t.Fatalf("InstanceCount = %d, want 2", bm.InstanceCount())
	}
	nanMat := math3d.Mat4Identity()
	nanMat[0] = float32(math.NaN())
	if err := bm.SetMatrixAt(i0, nanMat); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("SetMatrixAt(NaN) = %v, want ErrInvalidBatchedMesh", err)
	}
	if err := bm.SetColorAt(i0, [4]float32{float32(math.Inf(1)), 0, 0, 1}); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("SetColorAt(Inf) = %v, want ErrInvalidBatchedMesh", err)
	}
	if err := bm.SetCustomAt(i0, [4]float32{0, float32(math.NaN()), 0, 0}); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("SetCustomAt(NaN) = %v, want ErrInvalidBatchedMesh", err)
	}

	// DeleteGeometry deterministically invalidates referencing instances and frees arena spans.
	if err := bm.DeleteGeometry(gTri); err != nil {
		t.Fatalf("DeleteGeometry: %v", err)
	}
	if bm.GeometryCount() != 1 || bm.InstanceCount() != 1 {
		t.Fatalf("after DeleteGeometry: geoms=%d insts=%d, want 1/1", bm.GeometryCount(), bm.InstanceCount())
	}
	if err := bm.SetMatrixAt(i0, math3d.Mat4Identity()); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("SetMatrixAt on invalidated instance = %v, want ErrInvalidBatchedMesh", err)
	}
	if _, err := bm.AddInstance(gTri); !errors.Is(err, render3d.ErrInvalidBatchedMesh) {
		t.Fatalf("AddInstance on deleted geom = %v, want ErrInvalidBatchedMesh", err)
	}

	// Re-add geometry reuses freed arena span; SetGeometryAt updates in-place and relocates cleanly.
	gNew, err := bm.AddGeometry(&tri)
	if err != nil {
		t.Fatalf("re-AddGeometry: %v", err)
	}
	biggerQuad := makeIndexedQuadMesh(0.3)
	if err := bm.SetGeometryAt(gNew, &biggerQuad); err != nil {
		t.Fatalf("SetGeometryAt(relocate): %v", err)
	}
	smallerTri := makeTriangleMesh(0.15)
	if err := bm.SetGeometryAt(gNew, &smallerTri); err != nil {
		t.Fatalf("SetGeometryAt(shrink in-place): %v", err)
	}

	// Instance i1 still valid.
	if err := bm.SetMatrixAt(i1, math3d.Translate(math3d.Vec3{X: 2, Y: 0, Z: 0})); err != nil {
		t.Fatalf("SetMatrixAt(i1): %v", err)
	}
	bounds := bm.Bounds()
	if !(math.Abs(float64(bounds.Min.X-1.8)) <= 1e-4) || !(math.Abs(float64(bounds.Max.X-2.2)) <= 1e-4) {
		t.Fatalf("Bounds = %+v, want Min.X=1.8 Max.X=2.2", bounds)
	}

	if err := bm.DeleteInstance(i1); err != nil {
		t.Fatalf("DeleteInstance: %v", err)
	}
	if !bm.Bounds().Empty() {
		t.Fatalf("Bounds after deleting last instance = %+v, want empty", bm.Bounds())
	}

	bm.BeginFrame()
	if err := bm.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent Close.
	if err := bm.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	outerScope.Dispose()

	if got := render3d.ResourceSummary(); got != baseSummary {
		t.Fatalf("GPU resource leak after Close: got=%+v base=%+v", got, baseSummary)
	}
}

func TestBatchedMeshRenderPixelsCullMirrorAndZeroAlloc(t *testing.T) {
	for _, idxFmt := range []gpu.IndexFormat{gpu.IndexUint16, gpu.IndexUint32} {
		name := "uint32"
		if idxFmt == gpu.IndexUint16 {
			name = "uint16"
		}
		t.Run(name, func(t *testing.T) {
			baseSummary := render3d.ResourceSummary()
			const w, h = 64, 64
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			bm, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{
				Label:        "pixel_batch_" + name,
				MaxVertices:  4, // force arena growth
				MaxIndices:   6,
				MaxInstances: 2, // force instance buffer growth
				IndexFormat:  idxFmt,
			})
			if err != nil {
				t.Fatalf("NewBatchedMesh: %v", err)
			}
			defer func() {
				if err := bm.Close(); err != nil {
					t.Errorf("Close: %v", err)
				}
				if got := render3d.ResourceSummary(); got != baseSummary {
					t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
				}
			}()

			// Two distinct shapes: quad (indexed) and triangle (non-indexed).
			quad := makeIndexedQuadMesh(0.18)
			tri := makeTriangleMesh(0.18)
			gQuad, err := bm.AddGeometry(&quad)
			if err != nil {
				t.Fatalf("AddGeometry(quad): %v", err)
			}
			gTri, err := bm.AddGeometry(&tri)
			if err != nil {
				t.Fatalf("AddGeometry(tri): %v", err)
			}

			// 5 instances:
			// 0: quad top-left (-0.5, +0.5), red
			// 1: quad bottom-right (+0.5, -0.5), mirrored X scale (-1, 1, 1), green (requires FrontCW when CullBack!)
			// 2: tri top-right (+0.5, +0.5), blue (via custom payload)
			// 3: quad bottom-left (-0.5, -0.5), hidden
			// 4: quad far off-screen (+5.0, 0), frustum-culled
			i0, _ := bm.AddInstance(gQuad)
			_ = bm.SetMatrixAt(i0, math3d.Translate(math3d.Vec3{X: -0.5, Y: 0.5, Z: 0}))
			_ = bm.SetColorAt(i0, [4]float32{1, 0, 0, 1})

			i1, _ := bm.AddInstance(gQuad)
			_ = bm.SetMatrixAt(i1, math3d.Translate(math3d.Vec3{X: 0.5, Y: -0.5, Z: 0}).Mul(math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})))
			_ = bm.SetColorAt(i1, [4]float32{0, 1, 0, 1})

			i2, _ := bm.AddInstance(gTri)
			_ = bm.SetMatrixAt(i2, math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0}))
			_ = bm.SetColorAt(i2, [4]float32{0, 0, 0, 1})
			_ = bm.SetCustomAt(i2, [4]float32{0, 0, 1, 0})

			i3, _ := bm.AddInstance(gQuad)
			_ = bm.SetMatrixAt(i3, math3d.Translate(math3d.Vec3{X: -0.5, Y: -0.5, Z: 0}))
			_ = bm.SetColorAt(i3, [4]float32{1, 1, 1, 1})
			_ = bm.SetVisibleAt(i3, false)

			i4, _ := bm.AddInstance(gQuad)
			_ = bm.SetMatrixAt(i4, math3d.Translate(math3d.Vec3{X: 5.0, Y: 0, Z: 0}))
			_ = bm.SetColorAt(i4, [4]float32{1, 1, 1, 1})

			mod, err := gpu.CompileWGSL(testInstancedQuadWGSL)
			if err != nil {
				t.Fatalf("CompileWGSL: %v", err)
			}
			makePipe := func(front gpu.FrontFace) *gpu.Pipeline {
				p, pErr := dev.CreatePipeline(nil, gpu.PipelineDesc{
					Label:         "batch_pipe",
					Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
					Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
					VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout(), render3d.InstancedMeshLayout()},
					Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: front, CullMode: gpu.CullBack},
					DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLessEqual},
					Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll}},
				})
				if pErr != nil {
					t.Fatalf("CreatePipeline: %v", pErr)
				}
				return p
			}
			pipeCCW := makePipe(gpu.FrontCCW)
			defer pipeCCW.Close()
			pipeCW := makePipe(gpu.FrontCW)
			defer pipeCW.Close()

			// Clip-space identity frustum [-1, 1]^3.
			frustum := math3d.FrustumFromMat4NO(math3d.Mat4Identity())

			// Warm up once, then verify 0 steady-state allocations on CullFrustum.
			vis := bm.CullFrustum(frustum)
			if vis != 3 {
				t.Fatalf("CullFrustum visible = %d, want 3 (i0, i1, i2)", vis)
			}
			// 3 draw ranges: normal quad (i0), normal tri (i2), mirrored quad (i1).
			if bm.DrawCallCount() != 3 {
				t.Fatalf("DrawCallCount = %d, want 3", bm.DrawCallCount())
			}
			allocs := testing.AllocsPerRun(200, func() {
				if n := bm.CullFrustum(frustum); n != 3 {
					t.Fatalf("CullFrustum = %d, want 3", n)
				}
			})
			if allocs != 0 {
				t.Fatalf("BatchedMesh.CullFrustum steady-state allocs = %v, want 0", allocs)
			}

			clearPass := gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
			}

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(clearPass)
			draws, err := bm.DrawWithPipelines(pass, pipeCCW, pipeCW, &frustum)
			if err != nil {
				t.Fatalf("DrawWithPipelines: %v", err)
			}
			if draws != 3 {
				t.Fatalf("draws = %d, want 3", draws)
			}
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			bm.BeginFrame()

			img := sr.Image()
			checkPixel := func(label string, x, y int, wantR, wantG, wantB uint8) {
				t.Helper()
				c := img.RGBAAt(x, y)
				if c.R != wantR || c.G != wantG || c.B != wantB {
					t.Errorf("%s (%d,%d) = (%d,%d,%d), want (%d,%d,%d)", label, x, y, c.R, c.G, c.B, wantR, wantG, wantB)
				}
			}
			// Top-left (-0.5, +0.5) -> x=16, y=16: red quad
			checkPixel("top-left-red-quad", 16, 16, 255, 0, 0)
			// Bottom-right (+0.5, -0.5) -> x=48, y=48: mirrored green quad (not back-face culled!)
			checkPixel("bottom-right-mirrored-green-quad", 48, 48, 0, 255, 0)
			// Top-right (+0.5, +0.5) -> x=48, y=16: blue triangle (center is inside triangle)
			checkPixel("top-right-blue-tri", 48, 16, 0, 0, 255)
			// Bottom-left (-0.5, -0.5) -> x=16, y=48: hidden instance -> black
			checkPixel("bottom-left-hidden", 16, 48, 0, 0, 0)

			// Dynamically unhide i3, move i0, and re-render without rebuilding geometry arenas.
			_ = bm.SetVisibleAt(i3, true)
			_ = bm.SetMatrixAt(i0, math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 0}))
			enc2 := dev.BeginEncoder()
			pass2 := enc2.BeginRenderPass(clearPass)
			if _, err := bm.DrawWithPipelines(pass2, pipeCCW, pipeCW, &frustum); err != nil {
				t.Fatalf("DrawWithPipelines frame 2: %v", err)
			}
			pass2.End()
			dev.Submit(enc2.Finish())
			sr.WaitIdle()
			bm.BeginFrame()

			img = sr.Image()
			checkPixel("old-top-left-now-empty", 16, 16, 0, 0, 0)
			checkPixel("center-moved-red-quad", 32, 32, 255, 0, 0)
			checkPixel("bottom-left-now-visible-white", 16, 48, 255, 255, 255)
		})
	}
}

func TestBatchedMeshShadowClearAfterTailDeleteAndGrow(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	bm, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{
		Label:        "tail_delete_shadow",
		MaxVertices:  64,
		MaxIndices:   192,
		MaxInstances: 4,
	})
	if err != nil {
		t.Fatalf("NewBatchedMesh: %v", err)
	}
	defer func() {
		if err := bm.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	// Add geom A (4 verts), geom B (4 verts) -> vbShadow grows with cap > len.
	quad := makeIndexedQuadMesh(0.2)
	gA, err := bm.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("AddGeometry A: %v", err)
	}
	gB, err := bm.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("AddGeometry B: %v", err)
	}
	// Delete trailing geom B so vbAlloc.used drops from 8 to 4 while len(vbShadow) is still 8*32.
	if err := bm.DeleteGeometry(gB); err != nil {
		t.Fatalf("DeleteGeometry B: %v", err)
	}
	// Add a larger geom C (6 verts -> spans [4..10], so byteOff=4*32 < oldLen=8*32 < end=10*32 <= cap).
	// Previously writeShadowBytes panicked with slice bounds out of range on clear(shadow[oldLen:byteOff]).
	twoQuads := mesh3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.2, Y: -0.2, Z: 0.5}, {X: 0.2, Y: -0.2, Z: 0.5}, {X: 0.2, Y: 0.2, Z: 0.5},
			{X: -0.2, Y: -0.2, Z: 0.5}, {X: 0.2, Y: 0.2, Z: 0.5}, {X: -0.2, Y: 0.2, Z: 0.5},
		},
		Normals: make([]math3d.Vec3, 6),
	}
	gC, err := bm.AddGeometry(&twoQuads)
	if err != nil {
		t.Fatalf("AddGeometry C after tail delete: %v", err)
	}
	// Exercise SetGeometryAt shrink-then-grow on the tail geometry as well.
	tri := makeTriangleMesh(0.2)
	if err := bm.SetGeometryAt(gC, &tri); err != nil {
		t.Fatalf("SetGeometryAt shrink: %v", err)
	}
	if err := bm.SetGeometryAt(gC, &twoQuads); err != nil {
		t.Fatalf("SetGeometryAt grow: %v", err)
	}
	if bm.GeometryCount() != 2 || gA < 0 {
		t.Fatalf("GeometryCount = %d, want 2", bm.GeometryCount())
	}
}

func TestBatchedMeshSameEncoderMultiPassNoClobber(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	bm, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{
		Label:        "same_enc_batch",
		MaxVertices:  16,
		MaxIndices:   32,
		MaxInstances: 2, // intentionally small to also test mid-encoder growth
	})
	if err != nil {
		t.Fatalf("NewBatchedMesh: %v", err)
	}
	defer func() {
		if err := bm.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	quad := makeIndexedQuadMesh(0.2)
	gQuad, err := bm.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("AddGeometry: %v", err)
	}
	i0, _ := bm.AddInstance(gQuad)
	i1, _ := bm.AddInstance(gQuad)
	_ = bm.SetMatrixAt(i0, math3d.Translate(math3d.Vec3{X: -0.5, Y: 0, Z: 0}))
	_ = bm.SetColorAt(i0, [4]float32{1, 0, 0, 1})
	_ = bm.SetMatrixAt(i1, math3d.Translate(math3d.Vec3{X: 0.5, Y: 0, Z: 0}))
	_ = bm.SetColorAt(i1, [4]float32{0, 0, 1, 1})

	mod, err := gpu.CompileWGSL(testInstancedQuadWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "same_enc_pipe",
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

	// Single command encoder with two render passes and two different frustums/instance states:
	// Pass 1 draws only left red quad; Pass 2 updates i0 to bottom green and draws right blue + bottom green.
	// Pass 2 must NOT overwrite Pass 1's instance records before Pass 1 executes.
	bm.BeginFrame()
	enc := dev.BeginEncoder()

	leftFrustum := math3d.FrustumFromMat4NO(math3d.OrthoNO(-1, 0, -1, 1, -1, 1))
	pass1 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	pass1.SetPipeline(pipe)
	if draws, err := bm.Draw(pass1, &leftFrustum); err != nil || draws != 1 {
		t.Fatalf("Pass 1 Draw: draws=%d err=%v, want 1/nil", draws, err)
	}
	pass1.End()

	// Move i0 to bottom green and draw both i0 and i1 in Pass 2 (exceeds initial MaxInstances=2 ring cursor -> grows + retires old buffer).
	_ = bm.SetMatrixAt(i0, math3d.Translate(math3d.Vec3{X: 0, Y: -0.5, Z: 0}))
	_ = bm.SetColorAt(i0, [4]float32{0, 1, 0, 1})
	fullFrustum := math3d.FrustumFromMat4NO(math3d.Mat4Identity())
	pass2 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadLoad, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadLoad, DepthStoreOp: gpu.StoreStore},
	})
	pass2.SetPipeline(pipe)
	if draws, err := bm.Draw(pass2, &fullFrustum); err != nil || draws != 1 {
		t.Fatalf("Pass 2 Draw: draws=%d err=%v, want 1/nil", draws, err)
	}
	pass2.End()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	bm.BeginFrame()

	img := sr.Image()
	check := func(name string, x, y int, r, g, b uint8) {
		t.Helper()
		c := img.RGBAAt(x, y)
		if c.R != r || c.G != g || c.B != b {
			t.Errorf("%s (%d,%d) = (%d,%d,%d), want (%d,%d,%d)", name, x, y, c.R, c.G, c.B, r, g, b)
		}
	}
	check("pass1-left-red-intact", 16, 32, 255, 0, 0)
	check("pass2-bottom-green", 32, 48, 0, 255, 0)
	check("pass2-right-blue", 48, 32, 0, 0, 255)
}

func makeLarge66kMesh() mesh3d.Mesh {
	// 65,538 vertices (exceeds 0xFFFF -> forces 32-bit indices), with one visible quad
	// referencing vertex indices > 65,535 so rendering verifies true 32-bit indexing.
	const nVerts = 65540
	pos := make([]math3d.Vec3, nVerts)
	nrm := make([]math3d.Vec3, nVerts)
	// Place visible quad at the very end of the vertex array (indices 65536..65539).
	pos[65536] = math3d.Vec3{X: -0.2, Y: -0.2, Z: 0.5}
	pos[65537] = math3d.Vec3{X: 0.2, Y: -0.2, Z: 0.5}
	pos[65538] = math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.5}
	pos[65539] = math3d.Vec3{X: -0.2, Y: 0.2, Z: 0.5}
	for i := 65536; i < nVerts; i++ {
		nrm[i] = math3d.Vec3{X: 0, Y: 0, Z: 1}
	}
	return mesh3d.Mesh{
		Positions: pos,
		Normals:   nrm,
		Indices:   []uint32{65536, 65537, 65538, 65536, 65538, 65539},
	}
}

func TestBatchedMeshPromoteUint16ToUint32(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	bm, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{
		Label:        "promote_u16_u32",
		MaxVertices:  16,
		MaxIndices:   16,
		MaxInstances: 8,
		IndexFormat:  gpu.IndexUint16,
	})
	if err != nil {
		t.Fatalf("NewBatchedMesh: %v", err)
	}
	defer func() {
		if err := bm.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	if bm.IndexFormat() != gpu.IndexUint16 {
		t.Fatalf("initial IndexFormat = %v, want IndexUint16", bm.IndexFormat())
	}

	// Add a non-indexed triangle (3 indices -> odd count, verifying 4-byte-aligned 2-index span)
	// and a small indexed quad while still in 16-bit mode.
	tri := makeTriangleMesh(0.18)
	quad := makeIndexedQuadMesh(0.18)
	gTri, err := bm.AddGeometry(&tri)
	if err != nil {
		t.Fatalf("AddGeometry(tri): %v", err)
	}
	gQuad, err := bm.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("AddGeometry(quad): %v", err)
	}
	if bm.IndexFormat() != gpu.IndexUint16 {
		t.Fatalf("IndexFormat before >65k mesh = %v, want IndexUint16", bm.IndexFormat())
	}

	// Adding a >65,535-vertex mesh promotes the arena cleanly to IndexUint32.
	bigMesh := makeLarge66kMesh()
	gBig, err := bm.AddGeometry(&bigMesh)
	if err != nil {
		t.Fatalf("AddGeometry(bigMesh): %v", err)
	}
	if bm.IndexFormat() != gpu.IndexUint32 {
		t.Fatalf("IndexFormat after >65k AddGeometry = %v, want IndexUint32", bm.IndexFormat())
	}

	iTri, _ := bm.AddInstance(gTri)
	_ = bm.SetMatrixAt(iTri, math3d.Translate(math3d.Vec3{X: -0.5, Y: 0.5, Z: 0}))
	_ = bm.SetColorAt(iTri, [4]float32{1, 0, 0, 1})

	iQuad, _ := bm.AddInstance(gQuad)
	_ = bm.SetMatrixAt(iQuad, math3d.Translate(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0}))
	_ = bm.SetColorAt(iQuad, [4]float32{0, 1, 0, 1})

	iBig, _ := bm.AddInstance(gBig)
	_ = bm.SetMatrixAt(iBig, math3d.Translate(math3d.Vec3{X: 0, Y: -0.5, Z: 0}))
	_ = bm.SetColorAt(iBig, [4]float32{0, 0, 1, 1})

	mod, err := gpu.CompileWGSL(testInstancedQuadWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "promote_pipe",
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

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	if draws, err := bm.Draw(pass, nil); err != nil || draws != 3 {
		t.Fatalf("Draw after promotion: draws=%d err=%v, want 3/nil", draws, err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	bm.BeginFrame()

	img := sr.Image()
	check := func(name string, x, y int, r, g, b uint8) {
		t.Helper()
		c := img.RGBAAt(x, y)
		if c.R != r || c.G != g || c.B != b {
			t.Errorf("%s (%d,%d) = (%d,%d,%d), want (%d,%d,%d)", name, x, y, c.R, c.G, c.B, r, g, b)
		}
	}
	check("promoted-tri-red", 16, 16, 255, 0, 0)
	check("promoted-quad-green", 48, 16, 0, 255, 0)
	check("new-66k-quad-blue", 32, 48, 0, 0, 255)

	// Also verify promotion triggered directly via SetGeometryAt on a fresh uint16 BatchedMesh.
	bm2, err := render3d.NewBatchedMesh(nil, dev, render3d.BatchedMeshOptions{
		Label:       "promote_via_set",
		MaxVertices: 8,
		MaxIndices:  8,
		IndexFormat: gpu.IndexUint16,
	})
	if err != nil {
		t.Fatalf("NewBatchedMesh(bm2): %v", err)
	}
	g0, err := bm2.AddGeometry(&quad)
	if err != nil {
		t.Fatalf("bm2.AddGeometry: %v", err)
	}
	if err := bm2.SetGeometryAt(g0, &bigMesh); err != nil {
		t.Fatalf("bm2.SetGeometryAt(bigMesh): %v", err)
	}
	if bm2.IndexFormat() != gpu.IndexUint32 {
		t.Fatalf("bm2.IndexFormat = %v, want IndexUint32", bm2.IndexFormat())
	}
	bm2.BeginFrame()
	if err := bm2.Close(); err != nil {
		t.Fatalf("bm2.Close: %v", err)
	}
}

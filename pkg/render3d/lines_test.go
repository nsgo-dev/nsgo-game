package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func renderSoftwareFrame(t *testing.T, sr *gpu.SoftwareRenderer, clearDepth float32, draw func(pass *gpu.RenderPass)) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearDepth,
		},
	})
	draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	return sr.Image()
}

func TestLineMeshValidationAndDistances(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	invalid := []struct {
		name string
		m    render3d.LineMesh
	}{
		{"empty", render3d.LineMesh{}},
		{"bad_mode", render3d.LineMesh{Mode: render3d.LineMode(99), Positions: []math3d.Vec3{{}, {X: 1}}}},
		{"odd_segments", render3d.LineMesh{Mode: render3d.LineModeSegments, Positions: []math3d.Vec3{{}, {X: 1}, {X: 2}}}},
		{"single_strip", render3d.LineMesh{Mode: render3d.LineModeStrip, Positions: []math3d.Vec3{{}}}},
		{"single_loop", render3d.LineMesh{Mode: render3d.LineModeLoop, Positions: []math3d.Vec3{{}}}},
		{"nan_pos", render3d.LineMesh{Mode: render3d.LineModeSegments, Positions: []math3d.Vec3{{X: nan}, {X: 1}}}},
		{"inf_pos", render3d.LineMesh{Mode: render3d.LineModeSegments, Positions: []math3d.Vec3{{X: inf}, {X: 1}}}},
		{"bad_color_len", render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{}, {X: 1}},
			Colors:    []color.RGBA{{R: 255, A: 255}},
		}},
		{"bad_linear_color_len", render3d.LineMesh{
			Mode:         render3d.LineModeSegments,
			Positions:    []math3d.Vec3{{}, {X: 1}},
			LinearColors: [][4]float32{{1, 0, 0, 1}},
		}},
		{"nan_linear_color", render3d.LineMesh{
			Mode:         render3d.LineModeSegments,
			Positions:    []math3d.Vec3{{}, {X: 1}},
			LinearColors: [][4]float32{{nan, 0, 0, 1}, {1, 1, 1, 1}},
		}},
		{"bad_dist_len", render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{}, {X: 1}},
			Distances: []float32{0},
		}},
		{"nan_dist", render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{}, {X: 1}},
			Distances: []float32{0, nan},
		}},
		{"oob_index", render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{}, {X: 1}},
			Indices:   []uint32{0, 2},
		}},
		{"odd_indexed_segments", render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{}, {X: 1}, {X: 2}},
			Indices:   []uint32{0, 1, 2},
		}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.m.Validate()
			if !errors.Is(err, render3d.ErrInvalidLine) {
				t.Fatalf("Validate() = %v, want wrapping ErrInvalidLine", err)
			}
		})
	}

	// Cumulative arc length for segments, strip, and closed loop.
	seg := render3d.LineMesh{
		Mode: render3d.LineModeSegments,
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0}, {X: 3, Y: 0, Z: 0},
			{X: 3, Y: 0, Z: 0}, {X: 3, Y: 4, Z: 0},
		},
	}
	dists := seg.ComputeLineDistances()
	wantSeg := []float32{0, 3, 3, 7}
	for i, w := range wantSeg {
		if !(math.Abs(float64(dists[i]-w)) <= 1e-5) {
			t.Fatalf("seg dist[%d] = %v, want %v", i, dists[i], w)
		}
	}
	if seg.SegmentCount() != 2 || !(math.Abs(float64(seg.TotalLength()-7)) <= 1e-5) {
		t.Fatalf("seg count=%d total=%v, want 2 and 7", seg.SegmentCount(), seg.TotalLength())
	}

	loop := render3d.LineMesh{
		Mode: render3d.LineModeLoop,
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
	}
	ld := loop.ComputeLineDistances()
	wantLoop := []float32{0, 1, 2, 3}
	for i, w := range wantLoop {
		if !(math.Abs(float64(ld[i]-w)) <= 1e-5) {
			t.Fatalf("loop dist[%d] = %v, want %v", i, ld[i], w)
		}
	}
	if loop.SegmentCount() != 4 || !(math.Abs(float64(loop.TotalLength()-4)) <= 1e-5) {
		t.Fatalf("loop count=%d total=%v, want 4 and 4", loop.SegmentCount(), loop.TotalLength())
	}
	b := loop.Bounds()
	if b.Min != (math3d.Vec3{X: 0, Y: 0, Z: 0}) || b.Max != (math3d.Vec3{X: 1, Y: 1, Z: 0}) {
		t.Fatalf("loop bounds = %+v, want [0,0,0]..[1,1,0]", b)
	}
}

func TestExtractEdgesAndWireframe(t *testing.T) {
	// Standard split-vertex cube (24 vertices, 6 faces, 12 triangles).
	box, err := mesh3d.BoxMesh(2, 2, 2, 1, 1, 1)
	if err != nil {
		t.Fatalf("BoxMesh: %v", err)
	}
	if len(box.Positions) != 24 {
		t.Fatalf("expected 24 split-normal box vertices, got %d", len(box.Positions))
	}

	edges := render3d.ExtractEdges(box, float32(15*math.Pi/180))
	if err := edges.Validate(); err != nil {
		t.Fatalf("ExtractEdges Validate: %v", err)
	}
	if edges.Mode != render3d.LineModeSegments {
		t.Fatalf("ExtractEdges mode = %v, want segments", edges.Mode)
	}
	if got := edges.SegmentCount(); got != 12 {
		t.Fatalf("ExtractEdges(box, 15deg) segments = %d, want 12 (no coplanar diagonals)", got)
	}
	// Every edge of a 2x2x2 cube has length 2, so total length is 24.
	if !(math.Abs(float64(edges.TotalLength()-24)) <= 1e-3) {
		t.Fatalf("ExtractEdges(box) total length = %v, want 24", edges.TotalLength())
	}

	// Non-indexed expanded cube (36 vertices, no indices) must yield identical 12 edges.
	nonIndexed := render3d.Mesh{Positions: make([]math3d.Vec3, len(box.Indices))}
	for i, idx := range box.Indices {
		nonIndexed.Positions[i] = box.Positions[idx]
	}
	edgesNI := render3d.ExtractEdges(nonIndexed, float32(15*math.Pi/180))
	if got := edgesNI.SegmentCount(); got != 12 {
		t.Fatalf("ExtractEdges(non-indexed box, 15deg) segments = %d, want 12", got)
	}

	// Wireframe of a cube has 12 outer edges + 6 face diagonals = 18 unique edges.
	wf := render3d.ExtractWireframe(box)
	if err := wf.Validate(); err != nil {
		t.Fatalf("ExtractWireframe Validate: %v", err)
	}
	if got := wf.SegmentCount(); got != 18 {
		t.Fatalf("ExtractWireframe(box) segments = %d, want 18", got)
	}
	wfNI := render3d.ExtractWireframe(nonIndexed)
	if got := wfNI.SegmentCount(); got != 18 {
		t.Fatalf("ExtractWireframe(non-indexed box) segments = %d, want 18", got)
	}

	// Open subdivided plane: only outer boundary segments are extracted by ExtractEdges.
	plane, err := mesh3d.PlaneMesh(2, 2, 2, 2)
	if err != nil {
		t.Fatalf("PlaneMesh: %v", err)
	}
	planeEdges := render3d.ExtractEdges(plane, float32(15*math.Pi/180))
	// 2x2 grid has 8 boundary edge segments (2 per side).
	if got := planeEdges.SegmentCount(); got != 8 {
		t.Fatalf("ExtractEdges(2x2 plane, 15deg) segments = %d, want 8", got)
	}

	// Hinged 2-triangle mesh bent at 30 degrees: kept at 15 deg, omitted at 45 deg.
	ang := 30.0 * math.Pi / 180.0
	hinge := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: -1, Y: 0, Z: 0},
			{X: float32(math.Cos(ang)), Y: 0, Z: float32(math.Sin(ang))},
		},
		Indices: []uint32{
			0, 1, 2, // normal +Z
			1, 0, 3, // normal rotated 30 deg from +Z
		},
	}
	// 4 boundary edges + 1 shared crease edge = 5 at 15 deg; 4 boundary edges only at 45 deg.
	if got := render3d.ExtractEdges(hinge, float32(15*math.Pi/180)).SegmentCount(); got != 5 {
		t.Fatalf("hinge at 15deg = %d edges, want 5", got)
	}
	if got := render3d.ExtractEdges(hinge, float32(45*math.Pi/180)).SegmentCount(); got != 4 {
		t.Fatalf("hinge at 45deg = %d edges, want 4", got)
	}
}

// makeSolidQuadPipeline creates a minimal opaque depth-writing 3D mesh pipeline
// for verifying depth-tested occlusion between 3D geometry and lines.
func makeSolidQuadPipeline(t *testing.T, dev *gpu.Device, camLayout *gpu.BindGroupLayout, colorFmt, depthFmt gpu.TextureFormat, reversedZ bool) (*gpu.Pipeline, *gpu.BindGroup, *gpu.Buffer) {
	t.Helper()
	const wgsl = render3d.CameraWGSL + `
struct QuadUniform {
	color: vec4<f32>,
}
@group(1) @binding(0) var<uniform> quad_u: QuadUniform;

struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VSOut {
	@builtin(position) clip: vec4<f32>,
}
@vertex
fn vs_main(in: VSIn) -> VSOut {
	var out: VSOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	return out;
}
@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	return quad_u.color;
}
`
	mod, err := gpu.CompileWGSL(wgsl)
	if err != nil {
		t.Fatalf("compile occluder shader: %v", err)
	}
	uLayout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "test.occluder.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
		},
	})
	if err != nil {
		t.Fatalf("occluder layout: %v", err)
	}
	uData := make([]byte, 16)
	putF32 := func(off int, v float32) {
		b := math.Float32bits(v)
		uData[off] = byte(b)
		uData[off+1] = byte(b >> 8)
		uData[off+2] = byte(b >> 16)
		uData[off+3] = byte(b >> 24)
	}
	putF32(0, 0.0)
	putF32(4, 0.0)
	putF32(8, 1.0)
	putF32(12, 1.0)

	uBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "test.occluder.uniform",
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  uData,
	})
	if err != nil {
		t.Fatalf("occluder uniform: %v", err)
	}
	uBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   "test.occluder.bg",
		Layout:  uLayout,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: uBuf, Size: 16}},
	})
	if err != nil {
		t.Fatalf("occluder bg: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "test.occluder.pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{camLayout, uLayout},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: render3d.DepthCompare(reversedZ)},
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("occluder pipe: %v", err)
	}
	_ = uLayout.Close()
	return pipe, uBG, uBuf
}

func makeOccluderMesh(t *testing.T, dev *gpu.Device) *render3d.GPUMesh {
	t.Helper()
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.6, Y: -0.6, Z: 0},
			{X: 0.6, Y: -0.6, Z: 0},
			{X: 0.6, Y: 0.6, Z: 0},
			{X: -0.6, Y: 0.6, Z: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gm, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{Label: "occluder"})
	if err != nil {
		t.Fatalf("UploadMesh occluder: %v", err)
	}
	return gm
}

func testLineCamera(reversedZ bool) render3d.CameraUniform {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.5, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	view := cam.ViewMatrix()
	var proj math3d.Mat4
	if reversedZ {
		proj = math3d.PerspectiveReversedZO(math3d.DegToRad(60), 1, 0.5, 50)
	} else {
		proj = math3d.PerspectiveZO(math3d.DegToRad(60), 1, 0.5, 50)
	}
	return render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{X: 0, Y: 0, Z: 4, W: 1},
	}
}

func TestLinePipelineAndFatLineDepthTest(t *testing.T) {
	for _, reversedZ := range []bool{false, true} {
		name := "standard_z"
		if reversedZ {
			name = "reversed_z"
		}
		t.Run(name, func(t *testing.T) {
			const sz = 96
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()
			camBuf.Write(testLineCamera(reversedZ))

			occPipe, occBG, occUBuf := makeSolidQuadPipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, reversedZ)
			defer occPipe.Close()
			defer occBG.Close()
			defer occUBuf.Close()
			occMesh := makeOccluderMesh(t, dev)
			defer occMesh.Close()

			// Red line in front of occluder (z = +0.8, y = +0.2).
			frontLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
				Mode:         render3d.LineModeSegments,
				Positions:    []math3d.Vec3{{X: -1.8, Y: 0.2, Z: 0.8}, {X: 1.8, Y: 0.2, Z: 0.8}},
				LinearColors: [][4]float32{{1, 0, 0, 1}, {1, 0, 0, 1}},
			}, render3d.LineUpload{Label: "front"})
			if err != nil {
				t.Fatalf("UploadLineMesh front: %v", err)
			}
			defer frontLine.Close()

			// Green line behind occluder (z = -0.8, y = -0.2); wings extend beyond occluder [-0.6, 0.6].
			backLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
				Mode:         render3d.LineModeSegments,
				Positions:    []math3d.Vec3{{X: -2.2, Y: -0.2, Z: -0.8}, {X: 2.2, Y: -0.2, Z: -0.8}},
				LinearColors: [][4]float32{{0, 1, 0, 1}, {0, 1, 0, 1}},
			}, render3d.LineUpload{Label: "back"})
			if err != nil {
				t.Fatalf("UploadLineMesh back: %v", err)
			}
			defer backLine.Close()

			depthClear := float32(1.0)
			if reversedZ {
				depthClear = 0.0
			}

			linePipe, err := render3d.NewLinePipeline(nil, dev, render3d.LinePipelineOptions{
				Label:        "test.1px",
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    reversedZ,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewLinePipeline: %v", err)
			}
			defer linePipe.Close()

			checkDepthOcclusion := func(t *testing.T, label string, img *image.RGBA) {
				t.Helper()
				var redCenter, greenCenter, greenWing int
				for y := range sz {
					c := img.RGBAAt(sz/2, y)
					if c.R > 200 && c.B < 50 {
						redCenter++
					}
					if c.G > 200 && c.B < 50 {
						greenCenter++
					}
				}
				for y := range sz {
					c := img.RGBAAt(14, y)
					if c.G > 200 && c.R < 50 && c.B < 50 {
						greenWing++
					}
				}
				if redCenter == 0 {
					t.Errorf("%s: expected front red line visible over occluder at center column", label)
				}
				if greenCenter != 0 {
					t.Errorf("%s: expected back green line occluded by blue mesh at center column, got %d green pixels", label, greenCenter)
				}
				if greenWing == 0 {
					t.Errorf("%s: expected unoccluded wing of back green line visible outside mesh", label)
				}
			}

			linePipe.BeginFrame()
			img1px := renderSoftwareFrame(t, sr, depthClear, func(pass *gpu.RenderPass) {
				pass.SetPipeline(occPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(1, occBG)
				occMesh.Draw(pass)
				if err := linePipe.Draw(pass, camBuf.BindGroup(), frontLine, render3d.DefaultLineDrawOptions()); err != nil {
					t.Fatalf("linePipe.Draw front: %v", err)
				}
				if err := linePipe.Draw(pass, camBuf.BindGroup(), backLine, render3d.DefaultLineDrawOptions()); err != nil {
					t.Fatalf("linePipe.Draw back: %v", err)
				}
			})
			checkDepthOcclusion(t, "1px", img1px)

			fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
				Label:        "test.fat",
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    reversedZ,
				AlphaBlend:   true,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewFatLinePipeline: %v", err)
			}
			defer fatPipe.Close()

			fatPipe.BeginFrame()
			imgFat := renderSoftwareFrame(t, sr, depthClear, func(pass *gpu.RenderPass) {
				pass.SetPipeline(occPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(1, occBG)
				occMesh.Draw(pass)
				fatOpts := render3d.DefaultFatLineDrawOptions()
				fatOpts.Width = 6
				if err := fatPipe.Draw(pass, camBuf.BindGroup(), frontLine, fatOpts); err != nil {
					t.Fatalf("fatPipe.Draw front: %v", err)
				}
				if err := fatPipe.Draw(pass, camBuf.BindGroup(), backLine, fatOpts); err != nil {
					t.Fatalf("fatPipe.Draw back: %v", err)
				}
			})
			checkDepthOcclusion(t, "fat6px", imgFat)
		})
	}
}

func TestFatLinePixelVsWorldWidthAndCaps(t *testing.T) {
	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.Write(testLineCamera(false))

	// Upper line near (z = +2, dist 2 from camera), lower line far (z = -2, dist 6 from camera).
	nearLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: -0.6, Y: 0.4, Z: 2.0}, {X: 0.6, Y: 0.4, Z: 2.0}},
	}, render3d.LineUpload{Label: "near"})
	if err != nil {
		t.Fatalf("UploadLineMesh near: %v", err)
	}
	defer nearLine.Close()

	farLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: -1.8, Y: -1.2, Z: -2.0}, {X: 1.8, Y: -1.2, Z: -2.0}},
	}, render3d.LineUpload{Label: "far"})
	if err != nil {
		t.Fatalf("UploadLineMesh far: %v", err)
	}
	defer farLine.Close()

	fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
		Label:        "test.width",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		AlphaBlend:   true,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewFatLinePipeline: %v", err)
	}
	defer fatPipe.Close()

	measureThickness := func(opts render3d.FatLineDrawOptions) (nearPx, farPx int, hasAA bool) {
		fatPipe.BeginFrame()
		img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), nearLine, opts)
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), farLine, opts)
		})
		for y := 0; y < sz/2; y++ {
			r := img.RGBAAt(sz/2, y).R
			if r >= 128 {
				nearPx++
			}
			if r > 10 && r < 245 {
				hasAA = true
			}
		}
		for y := sz / 2; y < sz; y++ {
			r := img.RGBAAt(sz/2, y).R
			if r >= 128 {
				farPx++
			}
		}
		return nearPx, farPx, hasAA
	}

	pxOpts := render3d.DefaultFatLineDrawOptions()
	pxOpts.Width = 10
	pxOpts.WorldUnits = false
	nearPx, farPx, hasAA := measureThickness(pxOpts)
	if nearPx < 8 || nearPx > 12 || farPx < 8 || farPx > 12 {
		t.Fatalf("pixel-width=10: near=%dpx far=%dpx, want both ~10px", nearPx, farPx)
	}
	if !hasAA {
		t.Fatalf("expected anti-aliased edge fringe pixels for alpha-blended fat line")
	}

	worldOpts := render3d.DefaultFatLineDrawOptions()
	worldOpts.Width = 0.35
	worldOpts.WorldUnits = true
	nearW, farW, _ := measureThickness(worldOpts)
	if nearW < 2*farW || farW == 0 {
		t.Fatalf("world-unit width: near=%dpx far=%dpx, want near >= 2*far and far > 0", nearW, farW)
	}

	shortLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: -0.2, Y: 0, Z: 0}, {X: 0.2, Y: 0, Z: 0}},
	}, render3d.LineUpload{Label: "short"})
	if err != nil {
		t.Fatalf("UploadLineMesh short: %v", err)
	}
	defer shortLine.Close()

	measureSpanX := func(capMode render3d.LineCap) int {
		fatPipe.BeginFrame()
		img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Width = 14
			opts.Cap = capMode
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), shortLine, opts)
		})
		span := 0
		for x := range sz {
			if img.RGBAAt(x, sz/2).R >= 128 {
				span++
			}
		}
		return span
	}

	buttSpan := measureSpanX(render3d.LineCapButt)
	roundSpan := measureSpanX(render3d.LineCapRound)
	squareSpan := measureSpanX(render3d.LineCapSquare)
	if roundSpan <= buttSpan+8 || squareSpan <= buttSpan+8 {
		t.Fatalf("cap horizontal spans butt=%d round=%d square=%d: expected round and square to extend past butt by ~width", buttSpan, roundSpan, squareSpan)
	}
}

func TestFatLineNearPlaneClippingAndDegenerateGuard(t *testing.T) {
	const sz = 96
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.Write(testLineCamera(false))

	fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
		Label:        "test.nearclip",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		AlphaBlend:   true,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewFatLinePipeline: %v", err)
	}
	defer fatPipe.Close()

	// Segment strictly in the RIGHT half crossing behind the camera eye (z = 4 -> z = 6).
	crossing, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: 0.5, Y: 0, Z: 0}, {X: 0.5, Y: 0, Z: 6}},
	}, render3d.LineUpload{Label: "crossing"})
	if err != nil {
		t.Fatalf("UploadLineMesh crossing: %v", err)
	}
	defer crossing.Close()

	// Segment completely behind camera must draw 0 pixels.
	behind, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: -1, Y: 0, Z: 5}, {X: 1, Y: 0, Z: 7}},
	}, render3d.LineUpload{Label: "behind"})
	if err != nil {
		t.Fatalf("UploadLineMesh behind: %v", err)
	}
	defer behind.Close()

	// Degenerate zero-length segment must not NaN or explode.
	degen, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeSegments,
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 0}},
	}, render3d.LineUpload{Label: "degen"})
	if err != nil {
		t.Fatalf("UploadLineMesh degen: %v", err)
	}
	defer degen.Close()

	renderMesh := func(mesh *render3d.GPULineMesh, capMode render3d.LineCap) *image.RGBA {
		fatPipe.BeginFrame()
		return renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Width = 4
			opts.Cap = capMode
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), mesh, opts)
		})
	}

	crossImg := renderMesh(crossing, render3d.LineCapButt)
	var leftLit, rightLit int
	for y := range sz {
		for x := range sz {
			if crossImg.RGBAAt(x, y).R > 100 {
				if x < sz/2-2 {
					leftLit++
				} else if x > sz/2+2 {
					rightLit++
				}
			}
		}
	}
	if rightLit == 0 {
		t.Fatalf("near-plane crossing segment rendered 0 pixels on right half")
	}
	if leftLit != 0 {
		t.Fatalf("near-plane crossing segment leaked %d inverted pixels into left half (clip failure)", leftLit)
	}

	behindImg := renderMesh(behind, render3d.LineCapRound)
	for y := range sz {
		for x := range sz {
			if behindImg.RGBAAt(x, y).R > 0 {
				t.Fatalf("behind-camera segment drew non-black pixel at (%d,%d)", x, y)
			}
		}
	}

	degenImg := renderMesh(degen, render3d.LineCapRound)
	var degenLit int
	for y := range sz {
		for x := range sz {
			if degenImg.RGBAAt(x, y).R > 100 {
				degenLit++
			}
		}
	}
	if degenLit == 0 || degenLit > 64 {
		t.Fatalf("degenerate zero-length round segment lit %d pixels, want small dot (1..64)", degenLit)
	}
}

func TestDashedLinesAndOffset(t *testing.T) {
	const w, h = 160, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, 1.2, float32(w)/float32(h), 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	lineMesh := render3d.LineMesh{
		Mode: render3d.LineModeStrip,
		Positions: []math3d.Vec3{
			{X: -2, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0},
		},
	}
	gpuLine, err := render3d.UploadLineMesh(nil, dev, lineMesh, render3d.LineUpload{Label: "dashed"})
	if err != nil {
		t.Fatalf("UploadLineMesh dashed: %v", err)
	}
	defer gpuLine.Close()

	linePipe, err := render3d.NewLinePipeline(nil, dev, render3d.LinePipelineOptions{
		Label:        "dash.1px",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLinePipeline: %v", err)
	}
	defer linePipe.Close()

	fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
		Label:        "dash.fat",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		AlphaBlend:   true,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewFatLinePipeline: %v", err)
	}
	defer fatPipe.Close()

	worldXToPixel := func(wx float32) int {
		u := (wx + 2.0) / 4.0
		return int(math.Round(float64(u)*float64(w))) - 1
	}
	sampleLit := func(img *image.RGBA, wx float32) bool {
		px := worldXToPixel(wx)
		for dy := -1; dy <= 1; dy++ {
			if img.RGBAAt(px, h/2+dy).R > 180 {
				return true
			}
		}
		return false
	}

	verifyDash := func(t *testing.T, name string, renderFn func(offset float32) *image.RGBA) {
		t.Helper()
		img0 := renderFn(0)
		if !sampleLit(img0, -1.75) || sampleLit(img0, -1.25) || !sampleLit(img0, -0.75) || sampleLit(img0, -0.25) {
			t.Fatalf("%s offset=0: unexpected dash/gap pattern at [-1.75,-1.25,-0.75,-0.25] = [%v,%v,%v,%v]",
				name, sampleLit(img0, -1.75), sampleLit(img0, -1.25), sampleLit(img0, -0.75), sampleLit(img0, -0.25))
		}
		imgShift := renderFn(0.5)
		if sampleLit(imgShift, -1.75) || !sampleLit(imgShift, -1.25) || sampleLit(imgShift, -0.75) || !sampleLit(imgShift, -0.25) {
			t.Fatalf("%s offset=0.5: unexpected shifted pattern at [-1.75,-1.25,-0.75,-0.25] = [%v,%v,%v,%v]",
				name, sampleLit(imgShift, -1.75), sampleLit(imgShift, -1.25), sampleLit(imgShift, -0.75), sampleLit(imgShift, -0.25))
		}
	}

	verifyDash(t, "LinePipeline", func(offset float32) *image.RGBA {
		linePipe.BeginFrame()
		return renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultLineDrawOptions()
			opts.DashSize = 0.5
			opts.GapSize = 0.5
			opts.DashOffset = offset
			_ = linePipe.Draw(pass, camBuf.BindGroup(), gpuLine, opts)
		})
	})

	verifyDash(t, "FatLinePipeline", func(offset float32) *image.RGBA {
		fatPipe.BeginFrame()
		return renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Width = 5
			opts.Cap = render3d.LineCapButt
			opts.DashSize = 0.5
			opts.GapSize = 0.5
			opts.DashOffset = offset
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), gpuLine, opts)
		})
	})
}

func TestLineSingleGammaAndResourceLifecycle(t *testing.T) {
	const sz = 32
	renderMidGray := func(colorFmt gpu.TextureFormat, linearOut bool) uint8 {
		sr := gpu.NewSoftwareRendererFromConfig(sz, sz, gpu.SoftwareRendererConfig{ColorFormat: colorFmt, DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		dev := sr.Device()
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.Write(testLineCamera(false))

		line, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
			Mode:         render3d.LineModeSegments,
			Positions:    []math3d.Vec3{{X: -1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}},
			LinearColors: [][4]float32{{0.5, 0.5, 0.5, 1}, {0.5, 0.5, 0.5, 1}},
		}, render3d.LineUpload{Label: "gamma"})
		if err != nil {
			t.Fatalf("UploadLineMesh: %v", err)
		}
		defer line.Close()

		pipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
			Label:        "gamma.fat",
			ColorFormat:  colorFmt,
			DepthFormat:  gpu.FormatDepth24Plus,
			LinearOutput: linearOut,
			CameraLayout: camBuf.Layout(),
		})
		if err != nil {
			t.Fatalf("NewFatLinePipeline: %v", err)
		}
		defer pipe.Close()

		img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Width = 6
			_ = pipe.Draw(pass, camBuf.BindGroup(), line, opts)
		})
		return img.RGBAAt(sz/2, sz/2).R
	}

	unormVal := renderMidGray(gpu.FormatRGBA8Unorm, false)
	linearVal := renderMidGray(gpu.FormatRGBA8Unorm, true)
	if unormVal < 180 || unormVal > 196 {
		t.Fatalf("RGBA8Unorm linear 0.5 encoded to %d, want ~188 (sRGB)", unormVal)
	}
	if linearVal < 120 || linearVal > 136 {
		t.Fatalf("LinearOutput linear 0.5 encoded to %d, want ~128 (raw linear)", linearVal)
	}

	// Verify Resources() tracking, ring growth (>64 draws in one pass), and zero resource leaks on Close.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	camBuf.Write(testLineCamera(false))

	baseSummary := render3d.ResourceSummary()
	line, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
		Mode:      render3d.LineModeLoop,
		Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0}},
	}, render3d.LineUpload{Label: "track.loop"})
	if err != nil {
		t.Fatalf("UploadLineMesh: %v", err)
	}
	if line.ByteSize() == 0 {
		t.Fatalf("expected non-zero GPULineMesh ByteSize")
	}
	fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
		Label:        "track.fat",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewFatLinePipeline: %v", err)
	}
	liveSummary := render3d.ResourceSummary()
	if liveSummary.BufferBytes <= baseSummary.BufferBytes || liveSummary.PipelineCount <= baseSummary.PipelineCount {
		t.Fatalf("expected Resources() to track line buffers and pipeline: base=%+v live=%+v", baseSummary, liveSummary)
	}

	// Issue 80 draws in a single encoder to exercise mid-encoder ring growth + deferred retirement.
	fatPipe.BeginFrame()
	renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		for range 80 {
			if err := fatPipe.Draw(pass, camBuf.BindGroup(), line, render3d.DefaultFatLineDrawOptions()); err != nil {
				t.Fatalf("mid-encoder ring growth draw failed: %v", err)
			}
		}
	})
	fatPipe.BeginFrame() // flushes retired ring buffer

	_ = fatPipe.Close()
	_ = line.Close()
	afterSummary := render3d.ResourceSummary()
	if afterSummary != baseSummary {
		t.Fatalf("GPU resource leak after Close: before=%+v after=%+v", baseSummary, afterSummary)
	}
}

func TestLinesHeadlessNSGoProfilesAndRetainedRecovery(t *testing.T) {
	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"default", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			const sz = 64
			var (
				camLayout *gpu.BindGroupLayout
				camUBuf   *gpu.Buffer
				camBG     *gpu.BindGroup
				lineMesh  *render3d.GPULineMesh
				linePipe  *render3d.LinePipeline
				fatPipe   *render3d.FatLinePipeline
				initErr   error
			)
			opts := append([]nsgotest.Option{nsgotest.Size(sz, sz), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "lines-view",
					Style:       core.Style{Width: core.Pt(sz), Height: core.Pt(sz)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						if linePipe != nil {
							linePipe.SetDevice(dev)
							fatPipe.SetDevice(dev)
							return
						}
						var err error
						camLayout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
							Label: "nsgotest.cam.layout",
							Entries: []gpu.BindGroupLayoutEntry{{
								Binding:    0,
								Visibility: gpu.StageVertex | gpu.StageFragment,
								Type:       gpu.BindingUniform,
							}},
							Retained: true,
						})
						if err != nil {
							initErr = err
							return
						}
						camData := make([]byte, render3d.CameraUniformSize)
						cu := testLineCamera(false)
						cu.Encode(camData)
						camUBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
							Label:    "nsgotest.cam.buf",
							Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
							Data:     camData,
							Retained: true,
						})
						if err != nil {
							initErr = err
							return
						}
						camBG, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
							Label:   "nsgotest.cam.bg",
							Layout:  camLayout,
							Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: camUBuf, Size: render3d.CameraUniformSize}},
						})
						if err != nil {
							initErr = err
							return
						}
						lineMesh, err = render3d.UploadLineMesh(cx, dev, render3d.LineMesh{
							Mode:         render3d.LineModeStrip,
							Positions:    []math3d.Vec3{{X: -1.2, Y: 0.3, Z: 0}, {X: 1.2, Y: 0.3, Z: 0}, {X: 1.2, Y: -0.3, Z: 0}, {X: -1.2, Y: -0.3, Z: 0}},
							LinearColors: [][4]float32{{1, 0, 0, 1}, {1, 1, 0, 1}, {0, 1, 0, 1}, {0, 1, 1, 1}},
						}, render3d.LineUpload{Label: "nsgotest.strip", Retained: true})
						if err != nil {
							initErr = err
							return
						}
						linePipe, err = render3d.NewLinePipeline(cx, dev, render3d.LinePipelineOptions{
							Label:        "nsgotest.1px",
							ColorFormat:  dev.SurfaceFormat(),
							DepthFormat:  gpu.FormatDepth24Plus,
							CameraLayout: camLayout,
							Retained:     true,
						})
						if err != nil {
							initErr = err
							return
						}
						fatPipe, err = render3d.NewFatLinePipeline(cx, dev, render3d.FatLinePipelineOptions{
							Label:        "nsgotest.fat",
							ColorFormat:  dev.SurfaceFormat(),
							DepthFormat:  gpu.FormatDepth24Plus,
							AlphaBlend:   true,
							CameraLayout: camLayout,
							Retained:     true,
						})
						if err != nil {
							initErr = err
							return
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if linePipe == nil || fatPipe == nil || lineMesh == nil || camBG == nil {
							return
						}
						linePipe.BeginFrame()
						fatPipe.BeginFrame()
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
						pass.ClearColor(core.RGB(0x000000))
						pass.ClearDepth(1)
						_ = linePipe.Draw(pass, camBG, lineMesh, render3d.DefaultLineDrawOptions())
						fOpts := render3d.DefaultFatLineDrawOptions()
						fOpts.Width = 4
						_ = fatPipe.Draw(pass, camBG, lineMesh, fOpts)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			if initErr != nil {
				t.Fatalf("OnReady error: %v", initErr)
			}
			beforeLoss, err := app.GPUReadPixels("id:lines-view")
			if err != nil {
				t.Fatalf("GPUReadPixels before loss: %v", err)
			}
			countLit := func(img *image.RGBA) int {
				lit := 0
				for y := range sz {
					for x := range sz {
						c := img.RGBAAt(x, y)
						if c.R > 50 || c.G > 50 || c.B > 50 {
							lit++
						}
					}
				}
				return lit
			}
			beforeLit := countLit(beforeLoss)
			if beforeLit == 0 {
				t.Fatalf("expected non-empty rendered line pixels before device loss")
			}

			// Trigger GPU device loss and verify Retained line resources recover cleanly.
			app.TriggerGPUDeviceLost("id:lines-view", nsgotest.GPULostContextLost, "simulated context loss")
			if linePipe.Valid() || fatPipe.Valid() {
				t.Fatalf("expected pipelines invalid during device loss")
			}
			app.RestoreGPUDevice("id:lines-view")
			if !lineMesh.Valid() || !linePipe.Valid() || !fatPipe.Valid() {
				t.Fatalf("expected retained line mesh/pipelines restored: mesh=%v line=%v fat=%v", lineMesh.Valid(), linePipe.Valid(), fatPipe.Valid())
			}

			app.Advance(16 * time.Millisecond)
			afterRestore, err := app.GPUReadPixels("id:lines-view")
			if err != nil {
				t.Fatalf("GPUReadPixels after restore: %v", err)
			}
			if afterLit := countLit(afterRestore); afterLit != beforeLit {
				t.Fatalf("post-restore lit pixel count = %d, want %d", afterLit, beforeLit)
			}
		})
	}
}

func TestExtractEdgesAndWireframeExtremeScalesAndEdgeCases(t *testing.T) {
	// 1. Huge coordinates (1e20 and +/-2e38) must not overflow float32 AABB, int64 quantization, or cross products.
	for _, scale := range []float32{1e20, 2e38} {
		box, err := mesh3d.BoxMesh(2, 2, 2, 1, 1, 1)
		if err != nil {
			t.Fatalf("BoxMesh: %v", err)
		}
		for i := range box.Positions {
			box.Positions[i] = box.Positions[i].Scale(scale)
		}
		edges := render3d.ExtractEdges(box, float32(15*math.Pi/180))
		if got := edges.SegmentCount(); got != 12 {
			t.Fatalf("ExtractEdges(scale=%g) segments = %d, want 12", scale, got)
		}
		if err := edges.Validate(); err != nil {
			t.Fatalf("ExtractEdges(scale=%g) Validate: %v", scale, err)
		}
		wf := render3d.ExtractWireframe(box)
		if got := wf.SegmentCount(); got != 18 {
			t.Fatalf("ExtractWireframe(scale=%g) segments = %d, want 18", scale, got)
		}
	}

	// 2. Tiny CAD triangles (~1e-7) must not collapse under quantization or float32 cross-product underflow.
	tinyBox, err := mesh3d.BoxMesh(1e-7, 1e-7, 1e-7, 1, 1, 1)
	if err != nil {
		t.Fatalf("BoxMesh tiny: %v", err)
	}
	tinyEdges := render3d.ExtractEdges(tinyBox, float32(15*math.Pi/180))
	if got := tinyEdges.SegmentCount(); got != 12 {
		t.Fatalf("ExtractEdges(1e-7 CAD box) segments = %d, want 12", got)
	}
	tinyWF := render3d.ExtractWireframe(tinyBox)
	if got := tinyWF.SegmentCount(); got != 18 {
		t.Fatalf("ExtractWireframe(1e-7 CAD box) segments = %d, want 18", got)
	}

	// 3. Non-manifold 3-face T-junction edge must be kept even with high crease threshold.
	nonManifold := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 0, Y: 1, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: -1, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 1},
		},
		Indices: []uint32{
			0, 1, 2,
			0, 1, 3,
			0, 1, 4,
		},
	}
	// 6 boundary edges + 1 shared 3-face non-manifold edge = 7.
	if got := render3d.ExtractEdges(nonManifold, float32(math.Pi)).SegmentCount(); got != 7 {
		t.Fatalf("ExtractEdges(non-manifold 3-face) = %d, want 7", got)
	}

	// 4. Degenerate zero-area triangles, negative/NaN creaseAngle, and out-of-bounds indices must not panic.
	messy := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: 0, Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 2, Y: 0, Z: 0}, // collinear degenerate
			{X: 0, Y: 1, Z: 0},
		},
		Indices: []uint32{
			0, 1, 2, // degenerate zero area -> skipped
			0, 1, 3, // valid triangle -> 3 edges
			0, 1, 99, // out-of-bounds -> skipped
		},
	}
	if got := render3d.ExtractEdges(messy, -1).SegmentCount(); got != 3 {
		t.Fatalf("ExtractEdges(negative creaseAngle) = %d, want 3", got)
	}
	if got := render3d.ExtractEdges(messy, float32(math.NaN())).SegmentCount(); got != 3 {
		t.Fatalf("ExtractEdges(NaN creaseAngle) = %d, want 3", got)
	}
	if got := render3d.ExtractWireframe(messy).SegmentCount(); got != 5 {
		t.Fatalf("ExtractWireframe(messy with OOB) = %d, want 5 unique finite edges", got)
	}
}

func TestFatLineNearPlaneProjectionsDistantDashAndOrthoWorldWidth(t *testing.T) {
	const sz = 96

	// Verify near-plane clipping across Reversed-Z finite, Infinite Reversed-Z (Far=+Inf),
	// and Orthographic projections, checking interpolated vertex colors, dashes, and zero inversion.
	type projCase struct {
		name      string
		reversedZ bool
		cam       render3d.CameraUniform
	}
	camBase := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.5, 50)
	camBase.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	view := camBase.ViewMatrix()

	finRevProj := math3d.PerspectiveReversedZO(math3d.DegToRad(60), 1, 0.5, 50)
	infRevProj := math3d.PerspectiveReversedZO(math3d.DegToRad(60), 1, 0.5, float32(math.Inf(1)))
	orthoCam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, 3.0, 1.0, 0.5, 50)
	orthoCam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	cases := []projCase{
		{
			name:      "reversed_z_finite",
			reversedZ: true,
			cam:       render3d.CameraUniform{View: view, Proj: finRevProj, ViewProj: finRevProj.Mul(view), Eye: math3d.Vec4{X: 0, Y: 0, Z: 4, W: 1}},
		},
		{
			name:      "reversed_z_infinite",
			reversedZ: true,
			cam:       render3d.CameraUniform{View: view, Proj: infRevProj, ViewProj: infRevProj.Mul(view), Eye: math3d.Vec4{X: 0, Y: 0, Z: 4, W: 1}},
		},
		{
			name:      "orthographic",
			reversedZ: false,
			cam:       render3d.NewCameraUniform(orthoCam),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()
			camBuf.Write(tc.cam)

			fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
				Label:        "clip." + tc.name,
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    tc.reversedZ,
				AlphaBlend:   true,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewFatLinePipeline: %v", err)
			}
			defer fatPipe.Close()

			// Crossing segment strictly on the right half: (x=0.25, y=0, z=0, red) -> (x=1.0, y=0, z=6, blue)
			// Near plane is at z = 3.5 (t = 3.5/6 ~= 0.583, x ~= 0.69), giving non-zero screen length in both
			// perspective and orthographic views with a red->purple color gradient along the clipped segment.
			crossLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
				Mode:         render3d.LineModeSegments,
				Positions:    []math3d.Vec3{{X: 0.25, Y: 0, Z: 0}, {X: 1.0, Y: 0, Z: 6}},
				LinearColors: [][4]float32{{1, 0, 0, 1}, {0, 0, 1, 1}},
			}, render3d.LineUpload{Label: "cross"})
			if err != nil {
				t.Fatalf("UploadLineMesh: %v", err)
			}
			defer crossLine.Close()

			depthClear := float32(1.0)
			if tc.reversedZ {
				depthClear = 0.0
			}
			fatPipe.BeginFrame()
			img := renderSoftwareFrame(t, sr, depthClear, func(pass *gpu.RenderPass) {
				opts := render3d.DefaultFatLineDrawOptions()
				opts.Width = 4
				opts.Cap = render3d.LineCapButt
				// Negative DashOffset and solid fallback (GapSize <= 0) tested below; here test dash crossing near.
				opts.DashSize = 2.0
				opts.GapSize = 0.4
				opts.DashOffset = -0.2
				_ = fatPipe.Draw(pass, camBuf.BindGroup(), crossLine, opts)
			})
			var leftLit, rightLit int
			var maxBlue uint8
			for y := range sz {
				for x := range sz {
					c := img.RGBAAt(x, y)
					if c.R > 60 || c.B > 60 {
						if x < sz/2-2 {
							leftLit++
						} else if x > sz/2+2 {
							rightLit++
							if c.B > maxBlue {
								maxBlue = c.B
							}
						}
					}
				}
			}
			if rightLit == 0 {
				t.Fatalf("%s: expected visible pixels on right half", tc.name)
			}
			if leftLit != 0 {
				t.Fatalf("%s: near-plane clip leaked %d inverted pixels on left half", tc.name, leftLit)
			}
			if maxBlue < 50 {
				t.Fatalf("%s: expected interpolated blue channel along clipped red->blue segment, got maxBlue=%d", tc.name, maxBlue)
			}
		})
	}

	// Distant segment (w > 1e6) under Infinite Reversed-Z verifies normalized (iw0, iw1) dash interpolation.
	t.Run("distant_infinite_reversed_z_dash", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(128, 32, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.DegToRad(60), 4.0, 0.5, 100)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -1}, math3d.Vec3Up())
		v := cam.ViewMatrix()
		p := math3d.PerspectiveReversedZO(math3d.DegToRad(60), 4.0, 0.5, float32(math.Inf(1)))
		camBuf.Write(render3d.CameraUniform{View: v, Proj: p, ViewProj: p.Mul(v), Eye: math3d.Vec4{W: 1}})

		// Place horizontal line at z = -2e6 (w = 2e6 > 1e6), spanning viewport width (~4.6e6 wide).
		distLine, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
			Mode:      render3d.LineModeSegments,
			Positions: []math3d.Vec3{{X: -2e6, Y: 0, Z: -2e6}, {X: 2e6, Y: 0, Z: -2e6}},
		}, render3d.LineUpload{Label: "distant"})
		if err != nil {
			t.Fatalf("UploadLineMesh distant: %v", err)
		}
		defer distLine.Close()

		fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
			Label:        "distant.fat",
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			ReversedZ:    true,
			CameraLayout: camBuf.Layout(),
		})
		if err != nil {
			t.Fatalf("NewFatLinePipeline: %v", err)
		}
		defer fatPipe.Close()

		fatPipe.BeginFrame()
		img := renderSoftwareFrame(t, sr, 0.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Width = 4
			opts.Cap = render3d.LineCapButt
			opts.DashSize = 5e5
			opts.GapSize = 5e5
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), distLine, opts)
		})
		// Expect both lit dash pixels AND unlit gap pixels along center row y=16 (if iw0/iw1 underflowed,
		// t_3d would collapse to 0 and render a solid line with 0 gaps).
		var litCols, darkCols int
		for x := 24; x < 104; x++ {
			if img.RGBAAt(x, 16).R > 180 {
				litCols++
			} else {
				darkCols++
			}
		}
		if litCols < 10 || darkCols < 10 {
			t.Fatalf("distant w=2e6 dashed line failed perspective dash interpolation: lit=%d dark=%d", litCols, darkCols)
		}
	})

	// WorldUnits: true under Orthographic projection + GapSize <= 0 solid fallback + negative DashOffset + pure additive Emissive.
	t.Run("ortho_world_width_emissive_and_solid_gap", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer camBuf.Close()
		camBuf.WriteCamera(orthoCam) // orthoHeight = 3.0 across 96 px -> 1 world unit = 32 px

		// Vertex color alpha = 0, RGB = 0; pure additive emissive green must still render opaque!
		line, err := render3d.UploadLineMesh(nil, dev, render3d.LineMesh{
			Mode:         render3d.LineModeSegments,
			Positions:    []math3d.Vec3{{X: -1, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}},
			LinearColors: [][4]float32{{0, 0, 0, 0}, {0, 0, 0, 0}},
		}, render3d.LineUpload{Label: "ortho.world"})
		if err != nil {
			t.Fatalf("UploadLineMesh: %v", err)
		}
		defer line.Close()

		fatPipe, err := render3d.NewFatLinePipeline(nil, dev, render3d.FatLinePipelineOptions{
			Label:        "ortho.fat",
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			AlphaBlend:   false,
			CameraLayout: camBuf.Layout(),
		})
		if err != nil {
			t.Fatalf("NewFatLinePipeline: %v", err)
		}
		defer fatPipe.Close()

		fatPipe.BeginFrame()
		img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			opts := render3d.DefaultFatLineDrawOptions()
			opts.Color = math3d.Vec4{X: 0, Y: 0, Z: 0, W: 0}
			opts.Emissive = math3d.Vec3{X: 0, Y: 1, Z: 0}
			opts.Width = 0.5 // 0.5 world units -> ~16 px on 96 px viewport of height 3.0
			opts.WorldUnits = true
			opts.DashSize = 0.2
			opts.GapSize = 0 // <= 0 disables dashing -> solid line
			opts.DashOffset = -0.3
			_ = fatPipe.Draw(pass, camBuf.BindGroup(), line, opts)
		})
		thickness := 0
		for y := range sz {
			c := img.RGBAAt(sz/2, y)
			if c.G > 200 && c.R < 20 {
				thickness++
			}
		}
		if thickness < 14 || thickness > 18 {
			t.Fatalf("ortho WorldUnits=0.5 (expected ~16px) rendered %dpx green emissive", thickness)
		}
	})
}

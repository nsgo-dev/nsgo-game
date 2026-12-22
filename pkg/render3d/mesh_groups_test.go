package render3d_test

import (
	"context"
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// groupColorWGSL draws a Mesh (locations 0..2) with a uniform RGBA material color at group 0 binding 0.
const groupColorWGSL = `
struct MaterialColor {
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> mat: MaterialColor;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return vec4<f32>(in.pos, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return mat.color;
}
`

// groupColoredWGSL draws a ColoredMesh (locations 0..3) multiplying vertex color by uniform material color.
const groupColoredWGSL = `
struct MaterialColor {
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> mat: MaterialColor;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.pos = vec4<f32>(in.pos, 1.0);
	out.color = in.color * mat.color;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

// groupInstancedWGSL shifts instance 1 upward by +1.0 in clip-space Y so two instances occupy bottom and top halves.
const groupInstancedWGSL = `
struct MaterialColor {
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> mat: MaterialColor;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn, @builtin(instance_index) inst: u32) -> @builtin(position) vec4<f32> {
	let yShift = f32(inst) * 1.0;
	return vec4<f32>(in.pos.x, in.pos.y + yShift, in.pos.z, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return mat.color;
}
`

const groupColoredInstancedWGSL = `
struct MaterialColor {
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> mat: MaterialColor;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn, @builtin(instance_index) inst: u32) -> VertexOut {
	var out: VertexOut;
	let yShift = f32(inst) * 1.0;
	out.pos = vec4<f32>(in.pos.x, in.pos.y + yShift, in.pos.z, 1.0);
	out.color = in.color * mat.color;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

func clipQuad(x0, y0, x1, y1 float32) render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x0, Y: y0, Z: 0.5},
			{X: x1, Y: y0, Z: 0.5},
			{X: x1, Y: y1, Z: 0.5},
			{X: x0, Y: y1, Z: 0.5},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func twoGroupMesh(t *testing.T, nonIndexed bool) render3d.Mesh {
	t.Helper()
	// Left quad covers clip X in [-0.9, -0.1], right quad covers clip X in [0.1, 0.9].
	left := clipQuad(-0.9, -0.8, -0.1, 0.8)
	right := clipQuad(0.1, -0.8, 0.9, 0.8)
	m, err := render3d.MergeMeshes([]render3d.Mesh{left, right}, true)
	if err != nil {
		t.Fatalf("MergeMeshes: %v", err)
	}
	if nonIndexed {
		m = m.ToNonIndexed()
	}
	return m
}

func makeUniformColorBG(t *testing.T, cx *core.Scope, dev *gpu.Device, layout *gpu.BindGroupLayout, rgba [4]float32) *gpu.BindGroup {
	t.Helper()
	var data [16]byte
	for i, v := range rgba {
		binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(v))
	}
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: "mat color",
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  data[:],
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	bg, err := dev.CreateBindGroup(cx, layout, []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: 16}})
	if err != nil {
		t.Fatalf("CreateBindGroup: %v", err)
	}
	return bg
}

func makeColorPipeline(t *testing.T, cx *core.Scope, dev *gpu.Device, wgsl string, vb gpu.VertexBufferLayout, depth gpu.TextureFormat) (*gpu.Pipeline, *gpu.BindGroupLayout) {
	t.Helper()
	mod, err := gpu.CompileWGSL(wgsl)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	layout, err := dev.CreateBindGroupLayout(cx, []gpu.BindGroupLayoutEntry{{
		Binding:    0,
		Visibility: gpu.StageFragment,
		Type:       gpu.BindingUniform,
	}})
	if err != nil {
		t.Fatalf("CreateBindGroupLayout: %v", err)
	}
	desc := gpu.PipelineDesc{
		Label:         "group-color",
		Layouts:       []*gpu.BindGroupLayout{layout},
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{vb},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	}
	if depth != gpu.FormatUndefined {
		desc.DepthStencil = &gpu.DepthStencilState{Format: depth, DepthWrite: true, DepthCompare: gpu.CompareLess}
	}
	pipe, err := dev.CreatePipeline(cx, desc)
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	return pipe, layout
}

func TestGPUMeshMultiMaterialDrawGroupAndDrawRange(t *testing.T) {
	for _, nonIndexed := range []bool{false, true} {
		mode := "indexed"
		if nonIndexed {
			mode = "non-indexed"
		}
		t.Run(mode, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
			defer sr.Close()
			dev := sr.Device()

			pipe, layout := makeColorPipeline(t, nil, dev, groupColorWGSL, render3d.MeshVertexLayout(), gpu.FormatUndefined)
			redMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{1, 0, 0, 1})
			blueMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{0, 0, 1, 1})
			mats := []*gpu.BindGroup{redMat, blueMat}

			cpuMesh := twoGroupMesh(t, nonIndexed)
			gm, err := render3d.UploadMesh(nil, dev, cpuMesh, render3d.MeshUpload{Label: "multi-mat"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}

			// Verify defensive copy on upload and accessor.
			cpuMesh.Groups[0].MaterialIndex = 99
			gotGroups := gm.Groups()
			if len(gotGroups) != 2 || gotGroups[0].MaterialIndex != 0 || gotGroups[1].MaterialIndex != 1 {
				t.Fatalf("GPUMesh.Groups() = %+v, want 2 groups with MaterialIndex 0, 1", gotGroups)
			}
			gotGroups[0].MaterialIndex = 77
			if gm.Groups()[0].MaterialIndex != 0 {
				t.Fatalf("mutating returned Groups() slice corrupted GPUMesh")
			}

			// 1. Render both groups from a single GPUMesh with distinct materials via DrawGroup.
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x10141c),
			}}})
			pass.SetPipeline(pipe)
			for i, g := range gm.Groups() {
				pass.SetBindGroup(0, mats[g.MaterialIndex])
				gm.DrawGroup(pass, i)
			}
			// Out-of-bounds group indices and invalid ranges must be silent no-ops.
			gm.DrawGroup(pass, -1)
			gm.DrawGroup(pass, 2)
			gm.DrawRange(pass, 0, 0)
			gm.DrawRange(pass, 100, 6)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}

			img := sr.Image()
			wantPixel(t, img, 16, 32, color.RGBA{R: 255, G: 0, B: 0, A: 255}) // left quad = group 0 (red)
			wantPixel(t, img, 48, 32, color.RGBA{R: 0, G: 0, B: 255, A: 255}) // right quad = group 1 (blue)
			wantPixel(t, img, 32, 32, meshClear)                               // center gap = clear

			// 2. Render only the second quad via DrawRange with max uint32 count (must clamp without overflow).
			enc2 := dev.BeginEncoder()
			pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x10141c),
			}}})
			pass2.SetPipeline(pipe)
			pass2.SetBindGroup(0, blueMat)
			gm.DrawRange(pass2, 6, math.MaxUint32)
			pass2.End()
			dev.Submit(enc2.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device DrawRange: %v", err)
			}

			img2 := sr.Image()
			wantPixel(t, img2, 16, 32, meshClear)                               // left half untouched
			wantPixel(t, img2, 48, 32, color.RGBA{R: 0, G: 0, B: 255, A: 255}) // right half drawn
		})
	}
}

func TestGPUMeshMultiMaterialInGPUView(t *testing.T) {
	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for _, p := range profiles {
		t.Run(p.name, func(t *testing.T) {
			const size = 64
			var (
				gm      *render3d.GPUMesh
				pipe    *gpu.Pipeline
				redMat  *gpu.BindGroup
				blueMat *gpu.BindGroup
			)
			opts := append([]nsgotest.Option{nsgotest.Size(size, size), nsgotest.ManualFrames()}, p.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "viewport",
					Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						var err error
						var layout *gpu.BindGroupLayout
						pipe, layout = makeColorPipeline(t, cx, dev, groupColorWGSL, render3d.MeshVertexLayout(), gpu.FormatDepth24Plus)
						redMat = makeUniformColorBG(t, cx, dev, layout, [4]float32{1, 0, 0, 1})
						blueMat = makeUniformColorBG(t, cx, dev, layout, [4]float32{0, 0, 1, 1})
						gm, err = render3d.UploadMesh(cx, dev, twoGroupMesh(t, false), render3d.MeshUpload{Label: "view-multi-mat"})
						if err != nil {
							t.Fatalf("UploadMesh: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
						pass.ClearColor(core.RGB(0x10141c))
						pass.ClearDepth(1)
						pass.SetPipeline(pipe)
						pass.SetBindGroup(0, redMat)
						gm.DrawGroup(pass, 0)
						pass.SetBindGroup(0, blueMat)
						gm.DrawGroup(pass, 1)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			img, err := app.GPUReadPixels("id:viewport")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			wantPixel(t, img, 16, 32, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			wantPixel(t, img, 48, 32, color.RGBA{R: 0, G: 0, B: 255, A: 255})
			wantPixel(t, img, 32, 32, meshClear)
		})
	}
}

func TestGPUMeshDrawRangeInstancedAndDrawGroupInstanced(t *testing.T) {
	for _, nonIndexed := range []bool{false, true} {
		mode := "indexed"
		if nonIndexed {
			mode = "non-indexed"
		}
		t.Run(mode, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
			defer sr.Close()
			dev := sr.Device()

			pipe, layout := makeColorPipeline(t, nil, dev, groupInstancedWGSL, render3d.MeshVertexLayout(), gpu.FormatUndefined)
			redMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{1, 0, 0, 1})
			greenMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{0, 1, 0, 1})

			// Place both quads in the bottom half of clip space (Y in [-0.9, -0.1]); instance 1 shifts Y by +1.0 -> [+0.1, +0.9].
			left := clipQuad(-0.9, -0.9, -0.1, -0.1)
			right := clipQuad(0.1, -0.9, 0.9, -0.1)
			merged, err := render3d.MergeMeshes([]render3d.Mesh{left, right}, true)
			if err != nil {
				t.Fatalf("MergeMeshes: %v", err)
			}
			if nonIndexed {
				merged = merged.ToNonIndexed()
			}
			gm, err := render3d.UploadMesh(nil, dev, merged, render3d.MeshUpload{Label: "inst-groups"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x10141c),
			}}})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(0, redMat)
			gm.DrawGroupInstanced(pass, 0, 2)
			pass.SetBindGroup(0, greenMat)
			gm.DrawRangeInstanced(pass, 6, math.MaxUint32, 2)
			// No-op guards.
			gm.DrawRangeInstanced(pass, 0, 6, 0)
			gm.DrawGroupInstanced(pass, 99, 2)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}

			img := sr.Image()
			// Note image Y=0 is top (+Y clip), Y=63 is bottom (-Y clip).
			wantPixel(t, img, 16, 48, color.RGBA{R: 255, G: 0, B: 0, A: 255}) // bottom-left = group 0, inst 0
			wantPixel(t, img, 16, 16, color.RGBA{R: 255, G: 0, B: 0, A: 255}) // top-left = group 0, inst 1
			wantPixel(t, img, 48, 48, color.RGBA{R: 0, G: 255, B: 0, A: 255}) // bottom-right = group 1, inst 0
			wantPixel(t, img, 48, 16, color.RGBA{R: 0, G: 255, B: 0, A: 255}) // top-right = group 1, inst 1
			wantPixel(t, img, 32, 32, meshClear)
		})
	}
}

func TestGPUColoredMeshGroupsDrawRangeAndInstanced(t *testing.T) {
	// Validate rejects bad groups on ColoredMesh.
	badCM := render3d.ColoredMesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Groups:    []render3d.MeshGroup{{Start: 0, Count: 6, MaterialIndex: 0}},
	}
	if err := badCM.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("ColoredMesh invalid group Validate = %v, want ErrInvalidMesh", err)
	}

	for _, nonIndexed := range []bool{false, true} {
		mode := "indexed"
		if nonIndexed {
			mode = "non-indexed"
		}
		t.Run(mode, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
			defer sr.Close()
			dev := sr.Device()

			// Build ColoredMesh with two quads in bottom half so instanced test can also reuse it.
			left := clipQuad(-0.9, -0.9, -0.1, -0.1)
			right := clipQuad(0.1, -0.9, 0.9, -0.1)
			m, err := render3d.MergeMeshes([]render3d.Mesh{left, right}, true)
			if err != nil {
				t.Fatalf("MergeMeshes: %v", err)
			}
			if nonIndexed {
				m = m.ToNonIndexed()
			}
			colors := make([]math3d.Vec4, len(m.Positions))
			for i := range colors {
				colors[i] = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
			}
			cm := render3d.ColoredMesh{
				Positions: m.Positions,
				Normals:   m.Normals,
				UVs:       m.UVs,
				Colors:    colors,
				Indices:   m.Indices,
				Groups:    slices.Clone(m.Groups),
			}
			gcm, err := render3d.UploadColoredMesh(nil, dev, cm, render3d.MeshUpload{Label: "colored-multi"})
			if err != nil {
				t.Fatalf("UploadColoredMesh: %v", err)
			}
			cm.Groups[0].MaterialIndex = 42
			if got := gcm.Groups(); len(got) != 2 || got[0].MaterialIndex != 0 || got[1].MaterialIndex != 1 {
				t.Fatalf("GPUColoredMesh.Groups() = %+v", got)
			}

			// 1. DrawGroup with distinct materials.
			pipe, layout := makeColorPipeline(t, nil, dev, groupColoredWGSL, render3d.ColoredVertexLayout(), gpu.FormatUndefined)
			redMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{1, 0, 0, 1})
			blueMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{0, 0, 1, 1})

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x10141c),
			}}})
			pass.SetPipeline(pipe)
			pass.SetBindGroup(0, redMat)
			gcm.DrawGroup(pass, 0)
			pass.SetBindGroup(0, blueMat)
			gcm.DrawGroup(pass, 1)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device: %v", err)
			}
			img := sr.Image()
			wantPixel(t, img, 16, 48, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			wantPixel(t, img, 48, 48, color.RGBA{R: 0, G: 0, B: 255, A: 255})
			wantPixel(t, img, 16, 16, meshClear)

			// 2. DrawGroupInstanced + DrawRangeInstanced on GPUColoredMesh.
			instPipe, instLayout := makeColorPipeline(t, nil, dev, groupColoredInstancedWGSL, render3d.ColoredVertexLayout(), gpu.FormatUndefined)
			iRed := makeUniformColorBG(t, nil, dev, instLayout, [4]float32{1, 0, 0, 1})
			iGreen := makeUniformColorBG(t, nil, dev, instLayout, [4]float32{0, 1, 0, 1})

			enc2 := dev.BeginEncoder()
			pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x10141c),
			}}})
			pass2.SetPipeline(instPipe)
			pass2.SetBindGroup(0, iRed)
			gcm.DrawGroupInstanced(pass2, 0, 2)
			pass2.SetBindGroup(0, iGreen)
			gcm.DrawRangeInstanced(pass2, 6, 99, 2) // count clamped to 6
			pass2.End()
			dev.Submit(enc2.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software device instanced: %v", err)
			}
			img2 := sr.Image()
			wantPixel(t, img2, 16, 48, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			wantPixel(t, img2, 16, 16, color.RGBA{R: 255, G: 0, B: 0, A: 255})
			wantPixel(t, img2, 48, 48, color.RGBA{R: 0, G: 255, B: 0, A: 255})
			wantPixel(t, img2, 48, 16, color.RGBA{R: 0, G: 255, B: 0, A: 255})
		})
	}
}

func TestMeshGroupGuardsNilAndClosed(t *testing.T) {
	var nilMesh *render3d.GPUMesh
	var nilColored *render3d.GPUColoredMesh
	if nilMesh.Groups() != nil || nilColored.Groups() != nil {
		t.Fatalf("nil mesh Groups() must be nil")
	}
	nilMesh.DrawRange(nil, 0, 3)
	nilMesh.DrawGroup(nil, 0)
	nilMesh.DrawRangeInstanced(nil, 0, 3, 2)
	nilMesh.DrawGroupInstanced(nil, 0, 2)
	nilColored.DrawRange(nil, 0, 3)
	nilColored.DrawGroup(nil, 0)
	nilColored.DrawRangeInstanced(nil, 0, 3, 2)
	nilColored.DrawGroupInstanced(nil, 0, 2)

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	pipe, layout := makeColorPipeline(t, nil, dev, groupColorWGSL, render3d.MeshVertexLayout(), gpu.FormatUndefined)
	redMat := makeUniformColorBG(t, nil, dev, layout, [4]float32{1, 0, 0, 1})

	gm, err := render3d.UploadMesh(nil, dev, twoGroupMesh(t, false), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	_ = gm.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: core.RGB(0x10141c),
	}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, redMat)
	gm.DrawGroup(pass, 0)
	gm.DrawRange(pass, 0, 6)
	gm.DrawRangeInstanced(pass, 0, 6, 2)
	gm.DrawGroupInstanced(pass, 0, 2)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	// Closed GPUMesh must record zero draws, leaving the clear color intact.
	img := sr.Image()
	if got := img.RGBAAt(4, 8); got != meshClear {
		t.Errorf("closed GPUMesh drew pixel %v, want clear %v", got, meshClear)
	}

	// Closed GPUColoredMesh must also record zero draws.
	m := twoGroupMesh(t, false)
	gcm, err := render3d.UploadColoredMesh(nil, dev, render3d.ColoredMesh{
		Positions: m.Positions,
		Normals:   m.Normals,
		UVs:       m.UVs,
		Indices:   m.Indices,
		Groups:    m.Groups,
	}, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadColoredMesh: %v", err)
	}
	_ = gcm.Close()

	cPipe, cLayout := makeColorPipeline(t, nil, dev, groupColoredWGSL, render3d.ColoredVertexLayout(), gpu.FormatUndefined)
	cRed := makeUniformColorBG(t, nil, dev, cLayout, [4]float32{1, 0, 0, 1})

	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{
		LoadOp:     gpu.LoadClear,
		StoreOp:    gpu.StoreStore,
		ClearColor: core.RGB(0x10141c),
	}}})
	pass2.SetPipeline(cPipe)
	pass2.SetBindGroup(0, cRed)
	gcm.DrawGroup(pass2, 0)
	gcm.DrawRange(pass2, 0, 6)
	gcm.DrawRangeInstanced(pass2, 0, 6, 2)
	gcm.DrawGroupInstanced(pass2, 0, 2)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if got := sr.Image().RGBAAt(4, 8); got != meshClear {
		t.Errorf("closed GPUColoredMesh drew pixel %v, want clear %v", got, meshClear)
	}
}

func TestUploaderPreservesMeshGroups(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	u := render3d.NewUploader(nil, dev, render3d.UploaderOptions{})
	defer u.Close()

	m := twoGroupMesh(t, false)
	cm := render3d.ColoredMesh{
		Positions: m.Positions,
		Normals:   m.Normals,
		UVs:       m.UVs,
		Indices:   m.Indices,
		Groups:    slices.Clone(m.Groups),
	}

	var gotMesh *render3d.GPUMesh
	var gotColored *render3d.GPUColoredMesh
	u.QueueMesh(context.Background(), render3d.PriorityHigh, func(context.Context) (render3d.Mesh, error) {
		return m, nil
	}, func(g *render3d.GPUMesh, err error) {
		if err != nil {
			t.Errorf("QueueMesh: %v", err)
		}
		gotMesh = g
	}, render3d.MeshUpload{Label: "async-mesh"})

	u.QueueColoredMesh(context.Background(), render3d.PriorityHigh, func(context.Context) (render3d.ColoredMesh, error) {
		return cm, nil
	}, func(g *render3d.GPUColoredMesh, err error) {
		if err != nil {
			t.Errorf("QueueColoredMesh: %v", err)
		}
		gotColored = g
	}, render3d.MeshUpload{Label: "async-colored"})

	deadline := time.Now().Add(5 * time.Second)
	for (gotMesh == nil || gotColored == nil) && time.Now().Before(deadline) {
		u.Step()
		time.Sleep(time.Millisecond)
	}
	if gotMesh == nil || gotColored == nil {
		t.Fatalf("async uploads did not complete: mesh=%v colored=%v", gotMesh != nil, gotColored != nil)
	}
	if !slices.Equal(gotMesh.Groups(), m.Groups) {
		t.Errorf("async GPUMesh.Groups = %+v, want %+v", gotMesh.Groups(), m.Groups)
	}
	if !slices.Equal(gotColored.Groups(), cm.Groups) {
		t.Errorf("async GPUColoredMesh.Groups = %+v, want %+v", gotColored.Groups(), cm.Groups)
	}
}

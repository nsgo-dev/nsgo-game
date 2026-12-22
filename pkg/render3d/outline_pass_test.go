package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	outlineTestW = 64
	outlineTestH = 64
)

const outlineFlatSceneWGSL = render3d.CameraWGSL + `
struct OutlineTestDraw {
	model: mat4x4<f32>,
	color: vec4<f32>,
}

@group(1) @binding(0) var<uniform> draw_u: OutlineTestDraw;

struct OutlineTestIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct OutlineTestOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_main(in: OutlineTestIn) -> OutlineTestOut {
	var out: OutlineTestOut;
	out.clip = camera.view_proj * (draw_u.model * vec4<f32>(in.pos, 1.0));
	return out;
}

@fragment
fn fs_main(in: OutlineTestOut) -> @location(0) vec4<f32> {
	return draw_u.color;
}
`

type outlineTestScene struct {
	dev      *gpu.Device
	cam      *render3d.CameraBuffer
	drawLay  *gpu.BindGroupLayout
	drawBuf  *gpu.Buffer
	drawBG   *gpu.BindGroup
	align    uint64
	nextSlot int
	pipeStd  *gpu.Pipeline
	pipeRev  *gpu.Pipeline
}

func newOutlineTestScene(t *testing.T, dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat) *outlineTestScene {
	t.Helper()
	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	drawLay, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "outline.test.draw.layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	drawBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "outline.test.draw.buf",
		Size:  32 * align,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	drawBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   "outline.test.draw.bg",
		Layout:  drawLay,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: drawBuf, Size: 80}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	mod, err := gpu.CompileWGSL(outlineFlatSceneWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	mkPipe := func(reversedZ bool) *gpu.Pipeline {
		p, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         "outline.test.scene.pipe",
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			Layouts:       []*gpu.BindGroupLayout{cam.Layout(), drawLay},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
			DepthStencil:  render3d.DepthStencilState(depthFmt, true, reversedZ),
			Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		})
		if err != nil {
			t.Fatalf("CreatePipeline (rev=%v): %v", reversedZ, err)
		}
		return p
	}
	return &outlineTestScene{
		dev:     dev,
		cam:     cam,
		drawLay: drawLay,
		drawBuf: drawBuf,
		drawBG:  drawBG,
		align:   align,
		pipeStd: mkPipe(false),
		pipeRev: mkPipe(true),
	}
}

func (s *outlineTestScene) close() {
	_ = s.pipeRev.Close()
	_ = s.pipeStd.Close()
	_ = s.drawBG.Close()
	_ = s.drawBuf.Close()
	_ = s.drawLay.Close()
	_ = s.cam.Close()
}

func (s *outlineTestScene) setCamera(reversedZ bool) {
	view := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3Zero(), math3d.Vec3Up())
	var proj math3d.Mat4
	if reversedZ {
		proj = math3d.PerspectiveReversedZO(math3d.DegToRad(45), float32(outlineTestW)/float32(outlineTestH), 0.1, 50)
	} else {
		proj = math3d.PerspectiveZO(math3d.DegToRad(45), float32(outlineTestW)/float32(outlineTestH), 0.1, 50)
	}
	s.cam.Write(render3d.CameraUniform{
		View:     view,
		Proj:     proj,
		ViewProj: proj.Mul(view),
		Eye:      math3d.Vec4{Z: 5, W: 1},
	})
}

func (s *outlineTestScene) drawMesh(pass *gpu.RenderPass, mesh *render3d.GPUMesh, model math3d.Mat4, col [4]float32, reversedZ bool) {
	if s.nextSlot >= 32 {
		s.nextSlot = 0
	}
	off := uint64(s.nextSlot) * s.align
	s.nextSlot++
	var data [80]byte
	for i, f := range model {
		putF32LE(data[i*4:], f)
	}
	for i, f := range col {
		putF32LE(data[64+i*4:], f)
	}
	s.dev.WriteBuffer(s.drawBuf, off, data[:])
	if reversedZ {
		pass.SetPipeline(s.pipeRev)
	} else {
		pass.SetPipeline(s.pipeStd)
	}
	pass.SetBindGroup(render3d.CameraGroup, s.cam.BindGroup())
	pass.SetBindGroup(1, s.drawBG, uint32(off))
	mesh.Draw(pass)
}

func putF32LE(dst []byte, v float32) {
	b := math.Float32bits(v)
	dst[0] = byte(b)
	dst[1] = byte(b >> 8)
	dst[2] = byte(b >> 16)
	dst[3] = byte(b >> 24)
}

func makeOutlineUnitBoxMesh(t *testing.T, dev *gpu.Device) *render3d.GPUMesh {
	t.Helper()
	type face struct {
		n, u, v math3d.Vec3
	}
	faces := []face{
		{math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{X: -1}, math3d.Vec3{Z: 1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{Y: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: -1}},
		{math3d.Vec3{Y: -1}, math3d.Vec3{X: 1}, math3d.Vec3{Z: 1}},
		{math3d.Vec3{Z: 1}, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1}},
		{math3d.Vec3{Z: -1}, math3d.Vec3{X: -1}, math3d.Vec3{Y: 1}},
	}
	var m render3d.Mesh
	for _, f := range faces {
		base := uint32(len(m.Positions))
		c := f.n.Scale(0.5)
		u := f.u.Scale(0.5)
		v := f.v.Scale(0.5)
		m.Positions = append(m.Positions,
			c.Sub(u).Sub(v),
			c.Add(u).Sub(v),
			c.Add(u).Add(v),
			c.Sub(u).Add(v),
		)
		m.Normals = append(m.Normals, f.n, f.n, f.n, f.n)
		m.UVs = append(m.UVs,
			math3d.Vec2{X: 0, Y: 1},
			math3d.Vec2{X: 1, Y: 1},
			math3d.Vec2{X: 1, Y: 0},
			math3d.Vec2{X: 0, Y: 0},
		)
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	gm, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{Label: "outline.test.box"})
	if err != nil {
		t.Fatalf("UploadMesh box: %v", err)
	}
	return gm
}

func makeOutlineQuadMesh(t *testing.T, dev *gpu.Device, halfW, halfH float32, flipWinding bool) *render3d.GPUMesh {
	t.Helper()
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: -halfH, Z: 0},
			{X: halfW, Y: -halfH, Z: 0},
			{X: halfW, Y: halfH, Z: 0},
			{X: -halfW, Y: halfH, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	if flipWinding {
		m.Indices = []uint32{0, 2, 1, 0, 3, 2}
	}
	gm, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{Label: "outline.test.quad"})
	if err != nil {
		t.Fatalf("UploadMesh quad: %v", err)
	}
	return gm
}

func readOutlineRGBA(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	var img *image.RGBA
	var readErr error
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		if err == nil {
			img = image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
			copy(img.Pix, b)
		}
	})
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	if img == nil {
		t.Fatalf("ReadTexture callback did not run")
	}
	return img
}

func approxRGBA(c color.RGBA, r, g, b uint8, tol int) bool {
	absDiff := func(x, y uint8) int {
		d := int(x) - int(y)
		if d < 0 {
			return -d
		}
		return d
	}
	return absDiff(c.R, r) <= tol && absDiff(c.G, g) <= tol && absDiff(c.B, b) <= tol
}

func TestSelectionOutlineOptionsValidation(t *testing.T) {
	// Verify OutlinePass type alias.
	var alias *render3d.OutlinePass
	var primary *render3d.SelectionOutlinePass = alias
	_ = primary

	base := render3d.DefaultSelectionOutlineOptions()
	base.Width = 64
	base.Height = 64
	if err := base.Validate(); err != nil {
		t.Fatalf("DefaultSelectionOutlineOptions valid failed: %v", err)
	}

	badCases := []struct {
		name string
		mut  func(*render3d.SelectionOutlineOptions)
	}{
		{"zero width", func(o *render3d.SelectionOutlineOptions) { o.Width = 0 }},
		{"zero height", func(o *render3d.SelectionOutlineOptions) { o.Height = 0 }},
		{"depth color format", func(o *render3d.SelectionOutlineOptions) { o.ColorFormat = gpu.FormatDepth32Float }},
		{"depth output format", func(o *render3d.SelectionOutlineOptions) { o.OutputFormat = gpu.FormatDepth24Plus }},
		{"bad sample count", func(o *render3d.SelectionOutlineOptions) { o.SampleCount = 3 }},
		{"nan visible color", func(o *render3d.SelectionOutlineOptions) { o.VisibleEdgeColor[0] = float32(math.NaN()) }},
		{"neg hidden color", func(o *render3d.SelectionOutlineOptions) { o.HiddenEdgeColor[1] = -0.1 }},
		{"alpha > 1 visible", func(o *render3d.SelectionOutlineOptions) { o.VisibleEdgeColor[3] = 1.2 }},
		{"alpha > 1 hidden", func(o *render3d.SelectionOutlineOptions) { o.HiddenEdgeColor[3] = 1.5 }},
		{"neg thickness", func(o *render3d.SelectionOutlineOptions) { o.EdgeThickness = -1 }},
		{"inf thickness", func(o *render3d.SelectionOutlineOptions) { o.EdgeThickness = float32(math.Inf(1)) }},
		{"neg strength", func(o *render3d.SelectionOutlineOptions) { o.EdgeStrength = -0.5 }},
		{"glow > max", func(o *render3d.SelectionOutlineOptions) { o.EdgeGlow = 2.5 }},
		{"neg glow", func(o *render3d.SelectionOutlineOptions) { o.EdgeGlow = -0.1 }},
		{"neg depth bias", func(o *render3d.SelectionOutlineOptions) { o.DepthBias = -1e-4 }},
		{"neg pulse period", func(o *render3d.SelectionOutlineOptions) { o.PulsePeriod = -1 }},
		{"nan pulse time", func(o *render3d.SelectionOutlineOptions) { o.PulseTime = float32(math.NaN()) }},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			o := base
			tc.mut(&o)
			err := o.Validate()
			if err == nil || !errors.Is(err, render3d.ErrInvalidPostProcess) {
				t.Fatalf("got %v, want ErrInvalidPostProcess", err)
			}
		})
	}

	// Nil device must return gpu.ErrDeviceLost.
	if _, err := render3d.NewSelectionOutlinePass(nil, nil, base); err == nil {
		t.Fatalf("expected error for nil device")
	}
}

func TestSelectionOutlineVisibleSilhouette(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "outline.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
	defer scene.close()
	box := makeOutlineUnitBoxMesh(t, dev)
	defer func() { _ = box.Close() }()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{1.0, 0.7, 0.0, 1.0} // bright amber (255, 179, 0)
	opts.HiddenEdgeColor = [4]float32{0.0, 0.5, 1.0, 0.6}
	opts.EdgeThickness = 3.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	scene.setCamera(false)
	boxModel := math3d.Scale(math3d.Vec3{X: 1.2, Y: 1.2, Z: 1.2})
	bgClear := core.RGB(0x10141c) // (16, 20, 28)

	// 1. Render scene + RenderMask + Apply -> swapchain.
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: bgClear,
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   render3d.ClearDepth(false),
		},
	})
	scene.drawMesh(pass, box, boxModel, [4]float32{0.2, 0.35, 0.75, 1.0}, false) // blue box (51, 89, 191)
	pass.End()

	if err := outline.RenderMask(enc, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
		{Mesh: box, Model: boxModel},
	}); err != nil {
		t.Fatalf("RenderMask: %v", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()

	// Center of box must retain original blue box color (NOT filled by outline!).
	center := img.RGBAAt(outlineTestW/2, outlineTestH/2)
	if !approxRGBA(center, 51, 89, 191, 4) {
		t.Fatalf("interior pixel (%d,%d) = %v, want original box ~(51,89,191)", outlineTestW/2, outlineTestH/2, center)
	}

	// Far background corner must remain untouched.
	corner := img.RGBAAt(4, 4)
	if !approxRGBA(corner, 16, 20, 28, 2) {
		t.Fatalf("far background (4,4) = %v, want ~(16,20,28)", corner)
	}

	// Scan horizontally from center to right to find exact box boundary and verify exterior outline pixels.
	midY := outlineTestH / 2
	edgeX := -1
	for x := outlineTestW / 2; x < outlineTestW-1; x++ {
		c := img.RGBAAt(x, midY)
		if !approxRGBA(c, 51, 89, 191, 8) {
			edgeX = x
			break
		}
	}
	if edgeX < 0 {
		t.Fatalf("could not locate right edge of box")
	}
	for dx := 0; dx < 3; dx++ {
		c := img.RGBAAt(edgeX+dx, midY)
		if !approxRGBA(c, 255, 179, 0, 8) {
			t.Fatalf("outline pixel at x=%d (dx=%d) = %v, want VisibleEdgeColor ~(255,179,0)", edgeX+dx, dx, c)
		}
	}
	// Beyond thickness + 1 px must be back to background color.
	farRight := img.RGBAAt(edgeX+5, midY)
	if !approxRGBA(farRight, 16, 20, 28, 3) {
		t.Fatalf("pixel beyond outline at x=%d = %v, want background ~(16,20,28)", edgeX+5, farRight)
	}

	// 2. Verify Prepare + Composite direct alpha-blended overlay directly onto sceneRT.Color (LoadLoad, zero scene copy!).
	enc2 := dev.BeginEncoder()
	if err := outline.Prepare(enc2); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	overlayPass := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: sceneRT.Color,
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	})
	if err := outline.Composite(overlayPass); err != nil {
		t.Fatalf("Composite: %v", err)
	}
	overlayPass.End()
	dev.Submit(enc2.Finish())

	compImg := readOutlineRGBA(t, dev, sceneRT.Color)
	if c := compImg.RGBAAt(outlineTestW/2, outlineTestH/2); !approxRGBA(c, 51, 89, 191, 4) {
		t.Fatalf("Composite interior = %v, want box ~(51,89,191)", c)
	}
	if c := compImg.RGBAAt(edgeX+1, midY); !approxRGBA(c, 255, 179, 0, 8) {
		t.Fatalf("Composite outline pixel = %v, want VisibleEdgeColor ~(255,179,0)", c)
	}
	if c := compImg.RGBAAt(4, 4); !approxRGBA(c, 16, 20, 28, 2) {
		t.Fatalf("Composite far corner = %v, want background ~(16,20,28)", c)
	}
}

func TestSelectionOutlineOccludedStandardAndReversedZ(t *testing.T) {
	for _, reversedZ := range []bool{false, true} {
		name := "StandardZ"
		if reversedZ {
			name = "ReversedZ"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "occ.scene",
				Width:       outlineTestW,
				Height:      outlineTestH,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget: %v", err)
			}
			defer func() { _ = sceneRT.Close() }()

			scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
			defer scene.close()
			box := makeOutlineUnitBoxMesh(t, dev)
			defer func() { _ = box.Close() }()
			wall := makeOutlineQuadMesh(t, dev, 1.4, 2.2, false)
			defer func() { _ = wall.Close() }()

			opts := render3d.DefaultSelectionOutlineOptions()
			opts.Width = outlineTestW
			opts.Height = outlineTestH
			opts.ColorFormat = gpu.FormatRGBA8Unorm
			opts.OutputFormat = gpu.FormatRGBA8Unorm
			opts.ReversedZ = reversedZ
			opts.VisibleEdgeColor = [4]float32{1.0, 0.8, 0.0, 1.0} // bright yellow (255, 204, 0)
			opts.HiddenEdgeColor = [4]float32{0.0, 0.4, 1.0, 1.0}  // distinct blue (0, 102, 255)
			opts.EdgeThickness = 3.0

			outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
			if err != nil {
				t.Fatalf("NewSelectionOutlinePass: %v", err)
			}
			defer func() { _ = outline.Close() }()

			scene.setCamera(reversedZ)
			boxModel := math3d.Scale(math3d.Vec3{X: 1.4, Y: 1.0, Z: 1.0})
			bgClear := core.RGB(0x101010) // (16, 16, 16)

			renderCase := func(wallModel math3d.Mat4, callOpts render3d.SelectionOutlineOptions) *image.RGBA {
				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						Texture:    sceneRT.Color,
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: bgClear,
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						Texture:      sceneRT.Depth,
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreStore,
						ClearDepth:   render3d.ClearDepth(reversedZ),
					},
				})
				// Draw selected box at z=0 and opaque occluder wall in front at z=+1.5.
				scene.drawMesh(pass, box, boxModel, [4]float32{0.25, 0.55, 0.25, 1.0}, reversedZ)
				scene.drawMesh(pass, wall, wallModel, [4]float32{0.35, 0.35, 0.35, 1.0}, reversedZ)
				pass.End()

				if err := outline.RenderMask(enc, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
					{Mesh: box, Model: boxModel},
				}); err != nil {
					t.Fatalf("RenderMask: %v", err)
				}
				if err := outline.Apply(enc, sceneRT.Color, nil, callOpts); err != nil {
					t.Fatalf("Apply: %v", err)
				}
				dev.Submit(enc.Finish())
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer: %v", err)
				}
				return sr.Image()
			}

			// Case A: Wall covers left half (x in [-2.8, 0.0], z = +1.5), leaving right half visible.
			halfWallModel := math3d.Translate(math3d.Vec3{X: -1.4, Z: 1.5})
			halfImg := renderCase(halfWallModel, opts)

			midY := outlineTestH / 2
			visCount, hidCount := 0, 0
			for x := 0; x < outlineTestW/2; x++ {
				if approxRGBA(halfImg.RGBAAt(x, midY), 0, 102, 255, 12) {
					hidCount++
				}
			}
			for x := outlineTestW / 2; x < outlineTestW; x++ {
				if approxRGBA(halfImg.RGBAAt(x, midY), 255, 204, 0, 12) {
					visCount++
				}
			}
			if hidCount < 2 {
				t.Fatalf("half-occluded left side expected >= 2 HiddenEdgeColor pixels on midline, got %d", hidCount)
			}
			if visCount < 2 {
				t.Fatalf("half-occluded right side expected >= 2 VisibleEdgeColor pixels on midline, got %d", visCount)
			}

			// Case B: HiddenEdgeColor[3] == 0 suppresses occluded edge while keeping visible edge.
			noHidden := opts
			noHidden.HiddenEdgeColor[3] = 0
			noHidImg := renderCase(halfWallModel, noHidden)
			visAfter, hidAfter := 0, 0
			for x := 0; x < outlineTestW/2; x++ {
				if approxRGBA(noHidImg.RGBAAt(x, midY), 0, 102, 255, 20) {
					hidAfter++
				}
			}
			for x := outlineTestW / 2; x < outlineTestW; x++ {
				if approxRGBA(noHidImg.RGBAAt(x, midY), 255, 204, 0, 12) {
					visAfter++
				}
			}
			if hidAfter != 0 {
				t.Fatalf("HiddenEdgeColor.a == 0 should suppress all hidden edge pixels, got %d", hidAfter)
			}
			if visAfter < 2 {
				t.Fatalf("visible edge should remain when HiddenEdgeColor.a == 0, got %d", visAfter)
			}

			// Case C: Full occluder wall covers the entire box -> all outline pixels are HiddenEdgeColor;
			// with HiddenEdgeColor.a == 0 the frame matches the raw wall scene exactly.
			fullWallModel := math3d.Translate(math3d.Vec3{Z: 1.5})
			fullImg := renderCase(fullWallModel, opts)
			fullVis, fullHid := 0, 0
			for y := 0; y < outlineTestH; y++ {
				for x := 0; x < outlineTestW; x++ {
					c := fullImg.RGBAAt(x, y)
					if approxRGBA(c, 255, 204, 0, 12) {
						fullVis++
					}
					if approxRGBA(c, 0, 102, 255, 12) {
						fullHid++
					}
				}
			}
			if fullVis != 0 {
				t.Fatalf("fully occluded box must have 0 visible outline pixels, got %d", fullVis)
			}
			if fullHid < 20 {
				t.Fatalf("fully occluded box expected >= 20 hidden outline pixels, got %d", fullHid)
			}

			fullSuppressed := renderCase(fullWallModel, noHidden)
			rawWall := readOutlineRGBA(t, dev, sceneRT.Color)
			if diff := post3dMaxChannelDiff(fullSuppressed, rawWall); diff > 1 {
				t.Fatalf("fully occluded box with HiddenEdgeColor.a == 0 differed from raw scene by %d (want <= 1)", diff)
			}
		})
	}
}

func TestSelectionOutlineOpenPlaneAndAlphaMask(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "open.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
	defer scene.close()
	frontQuad := makeOutlineQuadMesh(t, dev, 0.8, 0.8, false)
	defer func() { _ = frontQuad.Close() }()
	backQuad := makeOutlineQuadMesh(t, dev, 0.8, 0.8, true)
	defer func() { _ = backQuad.Close() }()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{1.0, 0.4, 0.0, 1.0} // (255, 102, 0)
	opts.EdgeThickness = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	scene.setCamera(false)

	countOrange := func(img *image.RGBA) int {
		n := 0
		for y := 0; y < outlineTestH; y++ {
			for x := 0; x < outlineTestW; x++ {
				if approxRGBA(img.RGBAAt(x, y), 255, 102, 0, 12) {
					n++
				}
			}
		}
		return n
	}

	// 1. Open flat plane viewed from front AND back must both produce clean silhouettes (CullNone).
	for _, tc := range []struct {
		name string
		quad *render3d.GPUMesh
	}{
		{"front-facing open quad", frontQuad},
		{"back-facing open quad", backQuad},
	} {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    sceneRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x0c0c12),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      sceneRT.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		scene.drawMesh(pass, tc.quad, math3d.Mat4Identity(), [4]float32{0.2, 0.6, 0.3, 1.0}, false)
		pass.End()

		if err := outline.RenderMask(enc, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
			{Mesh: tc.quad, Model: math3d.Mat4Identity()},
		}); err != nil {
			t.Fatalf("%s RenderMask: %v", tc.name, err)
		}
		if err := outline.Apply(enc, sceneRT.Color, nil); err != nil {
			t.Fatalf("%s Apply: %v", tc.name, err)
		}
		dev.Submit(enc.Finish())
		if n := countOrange(sr.Image()); n < 50 {
			t.Fatalf("%s expected >= 50 silhouette outline pixels, got %d", tc.name, n)
		}
	}

	// 2. Alpha-masked quad: 32x32 texture opaque ONLY in center 10x10 square (UV [11/32..21/32]),
	// transparent elsewhere. The outline must hug the inner cutout rather than the outer quad!
	alphaImg := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			if x >= 11 && x < 21 && y >= 11 && y < 21 {
				alphaImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			} else {
				alphaImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 0})
			}
		}
	}
	alphaTex, err := render3d.UploadTexture(nil, dev, alphaImg, render3d.TextureUpload{Label: "outline.cutout"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	defer func() { _ = alphaTex.Close() }()
	nearestSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer func() { _ = nearestSamp.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x0c0c12),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      sceneRT.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	pass.End()

	// Compare opaque quad outline vs alpha-masked quad outline.
	if err := outline.RenderMask(enc, scene.cam, nil, []render3d.SelectionOutlineMaskItem{
		{
			Mesh:         frontQuad,
			Model:        math3d.Scale(math3d.Vec3{X: 1.6, Y: 1.6, Z: 1.0}),
			AlphaTexture: alphaTex,
			AlphaSampler: nearestSamp,
			AlphaCutoff:  0.5,
		},
	}); err != nil {
		t.Fatalf("alpha-masked RenderMask: %v", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("alpha-masked Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	cutoutImg := sr.Image()

	// Find bounding box of outline pixels: should be strictly inside the center region,
	// NOT near the outer edges of the large 1.6x quad.
	minX, maxX := outlineTestW, -1
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW; x++ {
			if approxRGBA(cutoutImg.RGBAAt(x, y), 255, 102, 0, 12) {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
			}
		}
	}
	if maxX < 0 {
		t.Fatalf("alpha-masked quad produced no outline pixels")
	}
	span := maxX - minX
	if span < 8 || span > 30 {
		t.Fatalf("alpha-masked cutout outline horizontal span = %d (minX=%d, maxX=%d), want inner cutout span in [8, 30]", span, minX, maxX)
	}
}

func TestSelectionOutlineSkinnedAndInstanced(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "skin.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
	defer scene.close()
	scene.setCamera(false)

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{0.0, 1.0, 0.5, 1.0} // bright green (0, 255, 128)
	opts.EdgeThickness = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	// 1. Skinned quad shifted right (+1.0 on X) via joint 0.
	skinned, err := render3d.UploadSkinnedMesh(nil, dev, render3d.SkinnedMesh{
		Positions: []math3d.Vec3{
			{X: -0.4, Y: -0.4, Z: 0},
			{X: 0.4, Y: -0.4, Z: 0},
			{X: 0.4, Y: 0.4, Z: 0},
			{X: -0.4, Y: 0.4, Z: 0},
		},
		Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:        []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Joints:     [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}},
		Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
		Indices:    []uint32{0, 1, 2, 0, 2, 3},
		JointCount: 1,
	}, render3d.MeshUpload{Label: "outline.skin.quad"})
	if err != nil {
		t.Fatalf("UploadSkinnedMesh: %v", err)
	}
	defer func() { _ = skinned.Close() }()

	palette, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{Label: "outline.skin.pal"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	defer func() { _ = palette.Close() }()
	if err := palette.Update(dev, []math3d.Mat4{math3d.Translate(math3d.Vec3{X: 1.0})}); err != nil {
		t.Fatalf("palette.Update: %v", err)
	}

	enc := dev.BeginEncoder()
	p0 := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x080810),
		}},
	})
	p0.End()
	if err := outline.RenderMask(enc, scene.cam, nil, []render3d.SelectionOutlineMaskItem{
		{SkinnedMesh: skinned, SkinPalette: palette, Model: math3d.Mat4Identity()},
	}); err != nil {
		t.Fatalf("skinned RenderMask: %v", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, nil); err != nil {
		t.Fatalf("skinned Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	skinImg := sr.Image()

	leftCount, rightCount := 0, 0
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW; x++ {
			if approxRGBA(skinImg.RGBAAt(x, y), 0, 255, 128, 12) {
				if x < outlineTestW/2 {
					leftCount++
				} else {
					rightCount++
				}
			}
		}
	}
	if rightCount < 24 || leftCount != 0 {
		t.Fatalf("skinned outline should shift fully to right half: left=%d, right=%d", leftCount, rightCount)
	}

	// 2. Instanced quad with two instances: left (-1.0) and right (+1.0).
	quad := makeOutlineQuadMesh(t, dev, 0.35, 0.35, false)
	defer func() { _ = quad.Close() }()
	instBuf, err := render3d.NewInstanceBuffer(nil, dev, render3d.InstanceBufferOptions{Label: "outline.inst", Capacity: 4})
	if err != nil {
		t.Fatalf("NewInstanceBuffer: %v", err)
	}
	defer func() { _ = instBuf.Close() }()
	if err := instBuf.Write([]math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -1.0}),
		math3d.Translate(math3d.Vec3{X: 1.0}),
	}, nil, nil); err != nil {
		t.Fatalf("instBuf.Write: %v", err)
	}

	enc2 := dev.BeginEncoder()
	if err := outline.RenderMask(enc2, scene.cam, nil, []render3d.SelectionOutlineMaskItem{
		{Mesh: quad, Instances: instBuf, InstanceFirst: 0, InstanceCount: 2},
	}); err != nil {
		t.Fatalf("instanced RenderMask: %v", err)
	}
	if err := outline.Apply(enc2, sceneRT.Color, nil); err != nil {
		t.Fatalf("instanced Apply: %v", err)
	}
	dev.Submit(enc2.Finish())
	instImg := sr.Image()

	instLeft, instRight := 0, 0
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW; x++ {
			if approxRGBA(instImg.RGBAAt(x, y), 0, 255, 128, 12) {
				if x < outlineTestW/2 {
					instLeft++
				} else {
					instRight++
				}
			}
		}
	}
	if instLeft < 18 || instRight < 18 {
		t.Fatalf("instanced outline expected both left and right silhouettes, got left=%d right=%d", instLeft, instRight)
	}
}

func TestSelectionOutlineThicknessGlowAndPulse(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "glow.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
	defer scene.close()
	box := makeOutlineUnitBoxMesh(t, dev)
	defer func() { _ = box.Close() }()
	scene.setCamera(false)

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{1.0, 0.5, 0.0, 1.0}
	opts.EdgeThickness = 1.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	boxModel := math3d.Scale(math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9})
	renderWith := func(o render3d.SelectionOutlineOptions) *image.RGBA {
		enc := dev.BeginEncoder()
		p := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    sceneRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      sceneRT.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		scene.drawMesh(p, box, boxModel, [4]float32{0.0, 0.0, 0.8, 1.0}, false)
		p.End()
		if err := outline.RenderMask(enc, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
			{Mesh: box, Model: boxModel},
		}); err != nil {
			t.Fatalf("RenderMask: %v", err)
		}
		if err := outline.Apply(enc, sceneRT.Color, nil, o); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		return sr.Image()
	}

	countRed := func(img *image.RGBA, minR uint8) int {
		n := 0
		for y := 0; y < outlineTestH; y++ {
			for x := 0; x < outlineTestW; x++ {
				if img.RGBAAt(x, y).R >= minR {
					n++
				}
			}
		}
		return n
	}

	thinOpts := opts
	thinOpts.EdgeThickness = 1.0
	thinOpts.EdgeGlow = 0.0
	thinImg := renderWith(thinOpts)

	thickOpts := opts
	thickOpts.EdgeThickness = 6.0
	thickOpts.EdgeGlow = 0.0
	thickImg := renderWith(thickOpts)

	thinN := countRed(thinImg, 200)
	thickN := countRed(thickImg, 200)
	if thickN <= thinN*3 {
		t.Fatalf("EdgeThickness=6 (%d px) should be substantially wider than EdgeThickness=1 (%d px)", thickN, thinN)
	}

	// Glow: EdgeGlow = 1.5 with EdgeThickness = 2 must add soft halo pixels beyond the crisp edge.
	noGlowOpts := opts
	noGlowOpts.EdgeThickness = 2.0
	noGlowOpts.EdgeGlow = 0.0
	noGlowImg := renderWith(noGlowOpts)

	glowOpts := noGlowOpts
	glowOpts.EdgeGlow = 1.5
	glowImg := renderWith(glowOpts)

	// Locate first exterior pixel to the right of the blue box on midline.
	midY := outlineTestH / 2
	edgeX := -1
	for x := outlineTestW / 2; x < outlineTestW-1; x++ {
		if noGlowImg.RGBAAt(x, midY).R > 150 {
			edgeX = x
			break
		}
	}
	if edgeX < 0 {
		t.Fatalf("could not find right outline edge")
	}
	// At +3px past edgeX (distance 4px > thickness 2 + 1), noGlow must be 0 while glow must be > 0 and fade outward.
	if r := noGlowImg.RGBAAt(edgeX+3, midY).R; r != 0 {
		t.Fatalf("no-glow pixel at edgeX+3 expected R=0, got %d", r)
	}
	gNear := glowImg.RGBAAt(edgeX+2, midY).R
	gMid := glowImg.RGBAAt(edgeX+3, midY).R
	gFar := glowImg.RGBAAt(edgeX+5, midY).R
	if gMid < 20 || gNear <= gMid || gMid <= gFar {
		t.Fatalf("expected monotonically decaying soft glow halo beyond crisp edge: near=%d mid=%d far=%d", gNear, gMid, gFar)
	}

	// Pulse modulation: t=0 (peak) must be brighter than t=period/2 (trough).
	peakOpts := noGlowOpts
	peakOpts.PulsePeriod = 2.0
	peakOpts.PulseTime = 0.0
	peakImg := renderWith(peakOpts)

	troughOpts := noGlowOpts
	troughOpts.PulsePeriod = 2.0
	troughOpts.PulseTime = 1.0
	troughImg := renderWith(troughOpts)

	peakR := peakImg.RGBAAt(edgeX, midY).R
	troughR := troughImg.RGBAAt(edgeX, midY).R
	if peakR <= troughR+50 {
		t.Fatalf("PulseTime=0 (R=%d) should be significantly brighter than PulseTime=period/2 (R=%d)", peakR, troughR)
	}
}

func TestSelectionOutlineExternalMaskAndObjectID(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ext.scene",
		Width:     outlineTestW,
		Height:    outlineTestH,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture scene: %v", err)
	}
	defer func() { _ = sceneTex.Close() }()

	maskTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ext.mask",
		Width:     outlineTestW,
		Height:    outlineTestH,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture mask: %v", err)
	}
	defer func() { _ = maskTex.Close() }()

	idTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "ext.objid",
		Width:     outlineTestW,
		Height:    outlineTestH,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture id: %v", err)
	}
	defer func() { _ = idTex.Close() }()

	// Dark gray scene background.
	sceneData := make([]byte, outlineTestW*outlineTestH*4)
	for i := 0; i < len(sceneData); i += 4 {
		sceneData[i+0] = 20
		sceneData[i+1] = 20
		sceneData[i+2] = 20
		sceneData[i+3] = 255
	}
	dev.WriteTextureMip(sceneTex, 0, 0, sceneData, outlineTestW*4)

	// External mask with a rectangle: left half visible (255,255,0,255), right half occluded (255,0,255,255).
	maskData := make([]byte, outlineTestW*outlineTestH*4)
	for y := 20; y < 44; y++ {
		for x := 16; x < 48; x++ {
			off := (y*outlineTestW + x) * 4
			maskData[off+0] = 255 // selected
			if x < 32 {
				maskData[off+1] = 255 // visible
			} else {
				maskData[off+2] = 255 // occluded
			}
			maskData[off+3] = 255
		}
	}
	dev.WriteTextureMip(maskTex, 0, 0, maskData, outlineTestW*4)

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{0.0, 1.0, 0.0, 1.0} // green (0, 255, 0)
	opts.HiddenEdgeColor = [4]float32{1.0, 0.0, 1.0, 1.0}  // magenta (255, 0, 255)
	opts.EdgeThickness = 3.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	enc := dev.BeginEncoder()
	if err := outline.ApplyWithMask(enc, sceneTex, maskTex, nil, nil); err != nil {
		t.Fatalf("ApplyWithMask: %v", err)
	}
	dev.Submit(enc.Finish())
	img := sr.Image()

	// Left outside (x=14, y=32) -> visible green; right outside (x=49, y=32) -> occluded magenta; interior (x=28, y=32) -> untouched scene!
	if c := img.RGBAAt(14, 32); !approxRGBA(c, 0, 255, 0, 8) {
		t.Fatalf("ApplyWithMask left exterior = %v, want green ~(0,255,0)", c)
	}
	if c := img.RGBAAt(49, 32); !approxRGBA(c, 255, 0, 255, 8) {
		t.Fatalf("ApplyWithMask right exterior = %v, want magenta ~(255,0,255)", c)
	}
	if c := img.RGBAAt(28, 32); !approxRGBA(c, 20, 20, 20, 2) {
		t.Fatalf("ApplyWithMask interior = %v, want untouched scene ~(20,20,20)", c)
	}

	// Object-ID texture with two distinct objects: objA (left, #3a86ff) and objB (right, #ff006e).
	objA := core.RGB(0x3a86ff)
	objB := core.RGB(0xff006e)
	idData := make([]byte, outlineTestW*outlineTestH*4)
	fillRect := func(x0, y0, x1, y1 int, c core.Color) {
		u := uint32(c)
		r, g, b := byte(u>>24), byte(u>>16), byte(u>>8)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := (y*outlineTestW + x) * 4
				idData[off+0] = r
				idData[off+1] = g
				idData[off+2] = b
				idData[off+3] = 255
			}
		}
	}
	fillRect(10, 22, 26, 42, objA)
	fillRect(38, 22, 54, 42, objB)
	dev.WriteTextureMip(idTex, 0, 0, idData, outlineTestW*4)

	// Select ONLY objA -> objA gets green outline, objB remains completely untouched!
	enc2 := dev.BeginEncoder()
	if err := outline.ApplyWithObjectID(enc2, sceneTex, idTex, nil, nil, []core.Color{objA}); err != nil {
		t.Fatalf("ApplyWithObjectID: %v", err)
	}
	dev.Submit(enc2.Finish())
	idImg := sr.Image()

	if c := idImg.RGBAAt(8, 32); !approxRGBA(c, 0, 255, 0, 8) {
		t.Fatalf("ApplyWithObjectID selected objA edge = %v, want green ~(0,255,0)", c)
	}
	if c := idImg.RGBAAt(36, 32); !approxRGBA(c, 20, 20, 20, 2) {
		t.Fatalf("ApplyWithObjectID unselected objB edge = %v, want untouched scene ~(20,20,20)", c)
	}

	// Empty selectedIDs -> clean pass-through with zero outlines!
	enc3 := dev.BeginEncoder()
	if err := outline.ApplyWithObjectID(enc3, sceneTex, idTex, nil, nil, nil); err != nil {
		t.Fatalf("ApplyWithObjectID empty: %v", err)
	}
	dev.Submit(enc3.Finish())
	emptyImg := sr.Image()
	if c := emptyImg.RGBAAt(8, 32); !approxRGBA(c, 20, 20, 20, 2) {
		t.Fatalf("ApplyWithObjectID empty selection = %v, want untouched scene ~(20,20,20)", c)
	}
}

func TestSelectionOutlineLifecycleAndZeroAlloc(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "life.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	dstA, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "life.dstA",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstA: %v", err)
	}
	defer func() { _ = dstA.Close() }()

	dstB, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "life.dstB",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstB: %v", err)
	}
	defer func() { _ = dstB.Close() }()

	scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
	defer scene.close()
	box := makeOutlineUnitBoxMesh(t, dev)
	defer func() { _ = box.Close() }()
	scene.setCamera(false)

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.EdgeThickness = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}

	initTexBytes, initBufBytes := render3d.ResourceTotals()
	if initTexBytes <= baseTexBytes || initBufBytes <= baseBufBytes {
		t.Fatalf("expected SelectionOutlinePass to register GPU textures and buffers in ResourceTotals: before=(%d,%d) after=(%d,%d)",
			baseTexBytes, baseBufBytes, initTexBytes, initBufBytes)
	}

	// Warm frame 1 (compiles mask pipeline for cam.Layout() + caches bind groups).
	boxLeft := math3d.Translate(math3d.Vec3{X: -0.9}).Mul(math3d.Scale(math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}))
	boxRight := math3d.Translate(math3d.Vec3{X: 0.9}).Mul(math3d.Scale(math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}))

	runFrame := func(items []render3d.SelectionOutlineMaskItem) *image.RGBA {
		outline.BeginFrame()
		enc := dev.BeginEncoder()
		p := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    sceneRT.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x0a0a0a),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      sceneRT.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		scene.drawMesh(p, box, boxLeft, [4]float32{0.2, 0.2, 0.6, 1}, false)
		scene.drawMesh(p, box, boxRight, [4]float32{0.2, 0.6, 0.2, 1}, false)
		p.End()
		if err := outline.RenderMask(enc, scene.cam, sceneRT.Depth, items); err != nil {
			t.Fatalf("RenderMask: %v", err)
		}
		if err := outline.Apply(enc, sceneRT.Color, nil); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		return sr.Image()
	}

	_ = runFrame([]render3d.SelectionOutlineMaskItem{{Mesh: box, Model: boxLeft}})
	steadyTexBytes, steadyBufBytes := render3d.ResourceTotals()

	// Steady-state frames toggling selection on, off, switched, and both -> ZERO GPU allocations!
	for _, tc := range []struct {
		name  string
		items []render3d.SelectionOutlineMaskItem
	}{
		{"select left", []render3d.SelectionOutlineMaskItem{{Mesh: box, Model: boxLeft}}},
		{"deselect all", nil},
		{"select right", []render3d.SelectionOutlineMaskItem{{Mesh: box, Model: boxRight}}},
		{"select both", []render3d.SelectionOutlineMaskItem{{Mesh: box, Model: boxLeft}, {Mesh: box, Model: boxRight}}},
		{"deselect again", nil},
	} {
		img := runFrame(tc.items)
		texB, bufB := render3d.ResourceTotals()
		if texB != steadyTexBytes || bufB != steadyBufBytes {
			t.Fatalf("%s changed ResourceTotals: got (%d,%d), want steady (%d,%d)", tc.name, texB, bufB, steadyTexBytes, steadyBufBytes)
		}
		if len(tc.items) == 0 {
			raw := readOutlineRGBA(t, dev, sceneRT.Color)
			if diff := post3dMaxChannelDiff(img, raw); diff > 1 {
				t.Fatalf("%s empty selection did not pass through cleanly (max diff %d)", tc.name, diff)
			}
		}
	}

	// Same-encoder multi-draw safety: record two Apply calls with distinct colors in ONE encoder.
	outline.BeginFrame()
	encMulti := dev.BeginEncoder()
	if err := outline.RenderMask(encMulti, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
		{Mesh: box, Model: boxLeft},
	}); err != nil {
		t.Fatalf("multi RenderMask: %v", err)
	}
	redOpts := opts
	redOpts.VisibleEdgeColor = [4]float32{1, 0, 0, 1}
	greenOpts := opts
	greenOpts.VisibleEdgeColor = [4]float32{0, 1, 0, 1}
	if err := outline.Apply(encMulti, sceneRT.Color, dstA.Color, redOpts); err != nil {
		t.Fatalf("multi Apply A: %v", err)
	}
	if err := outline.Apply(encMulti, sceneRT.Color, dstB.Color, greenOpts); err != nil {
		t.Fatalf("multi Apply B: %v", err)
	}
	dev.Submit(encMulti.Finish())

	imgA := readOutlineRGBA(t, dev, dstA.Color)
	imgB := readOutlineRGBA(t, dev, dstB.Color)
	redInA, greenInB := 0, 0
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW/2; x++ {
			if approxRGBA(imgA.RGBAAt(x, y), 255, 0, 0, 10) {
				redInA++
			}
			if approxRGBA(imgB.RGBAAt(x, y), 0, 255, 0, 10) {
				greenInB++
			}
		}
	}
	if redInA < 18 || greenInB < 18 {
		t.Fatalf("same-encoder multi-draw clobbered uniforms: redInA=%d greenInB=%d", redInA, greenInB)
	}

	// Resize cleanly updates dimensions and tracked texture memory without leaking.
	if err := outline.Resize(dev, 48, 32); err != nil {
		t.Fatalf("Resize(48, 32): %v", err)
	}
	if outline.Width() != 48 || outline.Height() != 32 {
		t.Fatalf("after Resize got %dx%d, want 48x32", outline.Width(), outline.Height())
	}
	// Mismatched input texture size must be rejected cleanly.
	encBad := dev.BeginEncoder()
	if err := outline.Apply(encBad, sceneRT.Color, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Apply with mismatched size got %v, want ErrInvalidPostProcess", err)
	}

	// Close is idempotent, drops ResourceTotals back to exact baseline, and rejects post-Close calls safely.
	if err := outline.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := outline.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if outline.Valid() {
		t.Fatalf("Valid() must be false after Close")
	}
	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after Resize+Close: got (%d,%d), want baseline (%d,%d)",
			afterTexBytes, afterBufBytes, baseTexBytes, baseBufBytes)
	}

	// Post-Close calls must return ErrInvalidPostProcess and never panic.
	encPost := dev.BeginEncoder()
	if err := outline.RenderMask(encPost, scene.cam, sceneRT.Depth, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close RenderMask got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.Apply(encPost, sceneRT.Color, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close Apply got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.ApplyWithMask(encPost, sceneRT.Color, sceneRT.Color, nil, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close ApplyWithMask got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.ApplyWithObjectID(encPost, sceneRT.Color, sceneRT.Color, nil, nil, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close ApplyWithObjectID got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.Prepare(encPost); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close Prepare got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.Resize(dev, 32, 32); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close Resize got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.SetOptions(opts); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("post-Close SetOptions got %v, want ErrInvalidPostProcess", err)
	}
	outline.BeginFrame()
	outline.ClearMask()
}

func TestSelectionOutlineMaskDepthAndNoGPUCompute(t *testing.T) {
	// 1. Verify ApplyWithMaskDepth separates visible vs occluded silhouettes in standard-Z and reversed-Z.
	for _, reversedZ := range []bool{false, true} {
		name := "StandardZ"
		if reversedZ {
			name = "ReversedZ"
		}
		t.Run("MaskDepth/"+name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "md.scene",
				Width:       outlineTestW,
				Height:      outlineTestH,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget scene: %v", err)
			}
			defer func() { _ = sceneRT.Close() }()

			maskRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "md.mask",
				Width:       outlineTestW,
				Height:      outlineTestH,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget mask: %v", err)
			}
			defer func() { _ = maskRT.Close() }()

			scene := newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
			defer scene.close()
			box := makeOutlineUnitBoxMesh(t, dev)
			defer func() { _ = box.Close() }()
			wall := makeOutlineQuadMesh(t, dev, 1.4, 2.2, false)
			defer func() { _ = wall.Close() }()
			scene.setCamera(reversedZ)

			opts := render3d.DefaultSelectionOutlineOptions()
			opts.Width = outlineTestW
			opts.Height = outlineTestH
			opts.ColorFormat = gpu.FormatRGBA8Unorm
			opts.OutputFormat = gpu.FormatRGBA8Unorm
			opts.ReversedZ = reversedZ
			opts.VisibleEdgeColor = [4]float32{1.0, 0.8, 0.0, 1.0}
			opts.HiddenEdgeColor = [4]float32{0.0, 0.4, 1.0, 1.0}
			opts.EdgeThickness = 3.0

			outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
			if err != nil {
				t.Fatalf("NewSelectionOutlinePass: %v", err)
			}
			defer func() { _ = outline.Close() }()

			boxModel := math3d.Scale(math3d.Vec3{X: 1.4, Y: 1.0, Z: 1.0})
			halfWall := math3d.Translate(math3d.Vec3{X: -1.4, Z: 1.5})

			enc := dev.BeginEncoder()
			pScene := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    sceneRT.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGB(0x101010),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      sceneRT.Depth,
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   render3d.ClearDepth(reversedZ),
				},
			})
			scene.drawMesh(pScene, box, boxModel, [4]float32{0.2, 0.5, 0.2, 1}, reversedZ)
			scene.drawMesh(pScene, wall, halfWall, [4]float32{0.35, 0.35, 0.35, 1}, reversedZ)
			pScene.End()

			// Render selected box alone into an external binary mask + depth target.
			pMask := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{
					Texture:    maskRT.Color,
					LoadOp:     gpu.LoadClear,
					StoreOp:    gpu.StoreStore,
					ClearColor: core.RGBA(0, 0),
				}},
				DepthStencil: &gpu.DepthStencilAttachment{
					Texture:      maskRT.Depth,
					DepthLoadOp:  gpu.LoadClear,
					DepthStoreOp: gpu.StoreStore,
					ClearDepth:   render3d.ClearDepth(reversedZ),
				},
			})
			scene.drawMesh(pMask, box, boxModel, [4]float32{1, 0, 0, 1}, reversedZ)
			pMask.End()

			if err := outline.ApplyWithMaskDepth(enc, sceneRT.Color, maskRT.Color, maskRT.Depth, sceneRT.Depth, nil); err != nil {
				t.Fatalf("ApplyWithMaskDepth: %v", err)
			}
			dev.Submit(enc.Finish())
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			img := sr.Image()

			midY := outlineTestH / 2
			visN, hidN := 0, 0
			for x := 0; x < outlineTestW/2; x++ {
				if approxRGBA(img.RGBAAt(x, midY), 0, 102, 255, 12) {
					hidN++
				}
			}
			for x := outlineTestW / 2; x < outlineTestW; x++ {
				if approxRGBA(img.RGBAAt(x, midY), 255, 204, 0, 12) {
					visN++
				}
			}
			if hidN < 2 || visN < 2 {
				t.Fatalf("ApplyWithMaskDepth expected both hidden (%d) and visible (%d) midline pixels >= 2", hidN, visN)
			}
		})
	}

	// 2. Verify WebGL 2 / GLES 3.0 (nsgotest.NoGPUCompute) compatibility via mounted headless gpu.View.
	t.Run("NoGPUCompute", func(t *testing.T) {
		var (
			outline  *render3d.SelectionOutlinePass
			sceneRT  *gpu.RenderTarget
			scene    *outlineTestScene
			box      *render3d.GPUMesh
			frames   int
			frameErr error
		)
		const vw, vh = 64, 48
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "outline-view",
				Style:       core.Style{Width: core.Pt(vw), Height: core.Pt(vh)},
				DepthFormat: gpu.FormatDepth32Float,
				OnReady: func(dev *gpu.Device) {
					var err error
					sceneRT, err = dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
						Label:       "nogpu.scene",
						Width:       vw,
						Height:      vh,
						ColorFormat: gpu.FormatRGBA8Unorm,
						DepthFormat: gpu.FormatDepth32Float,
					})
					if err != nil {
						frameErr = err
						return
					}
					scene = newOutlineTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float)
					box = makeOutlineUnitBoxMesh(t, dev)
					o := render3d.DefaultSelectionOutlineOptions()
					o.Width = vw
					o.Height = vh
					o.ColorFormat = gpu.FormatRGBA8Unorm
					o.OutputFormat = dev.SurfaceFormat()
					o.VisibleEdgeColor = [4]float32{1, 0.7, 0, 1}
					o.EdgeThickness = 2.0
					outline, err = render3d.NewSelectionOutlinePass(cx, dev, o)
					if err != nil {
						frameErr = err
						return
					}
					// Exercise child-scope replacement on Resize inside a live core.Scope.
					if err := outline.Resize(dev, vw/2, vh/2); err != nil {
						frameErr = err
						return
					}
					if err := outline.Resize(dev, vw, vh); err != nil {
						frameErr = err
						return
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if outline == nil || !outline.Valid() {
						return
					}
					outline.BeginFrame()
					scene.setCamera(false)
					p := frame.BeginRenderPass(gpu.RenderPassDesc{
						ColorAttachments: []gpu.ColorAttachment{{
							Texture:    sceneRT.Color,
							LoadOp:     gpu.LoadClear,
							StoreOp:    gpu.StoreStore,
							ClearColor: core.RGB(0x0c0c14),
						}},
						DepthStencil: &gpu.DepthStencilAttachment{
							Texture:      sceneRT.Depth,
							DepthLoadOp:  gpu.LoadClear,
							DepthStoreOp: gpu.StoreStore,
							ClearDepth:   1.0,
						},
					})
					scene.drawMesh(p, box, math3d.Mat4Identity(), [4]float32{0.2, 0.4, 0.7, 1}, false)
					p.End()
					if err := outline.RenderMask(frame, scene.cam, sceneRT.Depth, []render3d.SelectionOutlineMaskItem{
						{Mesh: box, Model: math3d.Mat4Identity()},
					}); err != nil {
						frameErr = err
						return
					}
					if err := outline.Apply(frame, sceneRT.Color, nil); err != nil {
						frameErr = err
						return
					}
					frame.Submit()
					frames++
				},
			})
		}, nsgotest.Size(vw, vh), nsgotest.NoGPUCompute())
		defer func() {
			if box != nil {
				_ = box.Close()
			}
			if scene != nil {
				scene.close()
			}
		}()
		app.Advance(32 * time.Millisecond)
		if frameErr != nil {
			t.Fatalf("NoGPUCompute outline frame error: %v", frameErr)
		}
		if frames == 0 {
			t.Fatalf("OnFrame did not execute under NoGPUCompute")
		}
		img, err := app.GPUReadPixels("id:outline-view")
		if err != nil {
			t.Fatalf("GPUReadPixels: %v", err)
		}
		amber := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if approxRGBA(img.RGBAAt(x, y), 255, 179, 0, 14) {
					amber++
				}
			}
		}
		if amber < 30 {
			t.Fatalf("NoGPUCompute expected >= 30 amber outline pixels, got %d", amber)
		}
	})
}

func TestSelectionOutlineMultiSkinnedAndMultiCamera(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "multiskin.scene",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	dstA, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "multicam.dstA",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstA: %v", err)
	}
	defer func() { _ = dstA.Close() }()

	dstB, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "multicam.dstB",
		Width:       outlineTestW,
		Height:      outlineTestH,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstB: %v", err)
	}
	defer func() { _ = dstB.Close() }()

	camA, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer A: %v", err)
	}
	defer func() { _ = camA.Close() }()
	camB, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer B: %v", err)
	}
	defer func() { _ = camB.Close() }()

	proj := math3d.PerspectiveZO(math3d.DegToRad(45), 1, 0.1, 50)
	viewA := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3Zero(), math3d.Vec3Up())
	viewB := math3d.LookAt(math3d.Vec3{X: 0.8, Z: 5}, math3d.Vec3{X: 0.8}, math3d.Vec3Up())
	camA.Write(render3d.CameraUniform{View: viewA, Proj: proj, ViewProj: proj.Mul(viewA), Eye: math3d.Vec4{Z: 5, W: 1}})
	camB.Write(render3d.CameraUniform{View: viewB, Proj: proj, ViewProj: proj.Mul(viewB), Eye: math3d.Vec4{X: 0.8, Z: 5, W: 1}})

	mkSkinnedQuad := func() *render3d.GPUSkinnedMesh {
		sm, err := render3d.UploadSkinnedMesh(nil, dev, render3d.SkinnedMesh{
			Positions: []math3d.Vec3{
				{X: -0.35, Y: -0.35, Z: 0},
				{X: 0.35, Y: -0.35, Z: 0},
				{X: 0.35, Y: 0.35, Z: 0},
				{X: -0.35, Y: 0.35, Z: 0},
			},
			Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:        []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Joints:     [][4]uint16{{0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}, {0, 0, 0, 0}},
			Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
			Indices:    []uint32{0, 1, 2, 0, 2, 3},
			JointCount: 1,
		}, render3d.MeshUpload{Label: "multiskin.quad"})
		if err != nil {
			t.Fatalf("UploadSkinnedMesh: %v", err)
		}
		return sm
	}
	skinMeshA := mkSkinnedQuad()
	defer func() { _ = skinMeshA.Close() }()
	skinMeshB := mkSkinnedQuad()
	defer func() { _ = skinMeshB.Close() }()

	palA, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{Label: "palA"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette A: %v", err)
	}
	defer func() { _ = palA.Close() }()
	palB, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{Label: "palB"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette B: %v", err)
	}
	defer func() { _ = palB.Close() }()
	_ = palA.Update(dev, []math3d.Mat4{math3d.Translate(math3d.Vec3{X: -1.0})})
	_ = palB.Update(dev, []math3d.Mat4{math3d.Translate(math3d.Vec3{X: 1.0})})

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{0, 1, 0, 1}
	opts.EdgeThickness = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	// 1. Draw TWO skinned meshes with TWO distinct GPUSkinPalettes in ONE RenderMask pass,
	// AND switch between TWO distinct CameraBuffers in the SAME encoder.
	outline.BeginFrame()
	enc := dev.BeginEncoder()
	clr := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    sceneRT.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x080808),
		}},
	})
	clr.End()

	if err := outline.RenderMask(enc, camA, nil, []render3d.SelectionOutlineMaskItem{
		{SkinnedMesh: skinMeshA, SkinPalette: palA, Model: math3d.Mat4Identity()},
		{SkinnedMesh: skinMeshB, SkinPalette: palB, Model: math3d.Mat4Identity()},
	}); err != nil {
		t.Fatalf("RenderMask 2 skinned: %v", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, dstA.Color); err != nil {
		t.Fatalf("Apply camA: %v", err)
	}

	// Second pass in same encoder with camB and only skinMeshB (shifted to center under camB).
	if err := outline.RenderMask(enc, camB, nil, []render3d.SelectionOutlineMaskItem{
		{SkinnedMesh: skinMeshB, SkinPalette: palB, Model: math3d.Mat4Identity()},
	}); err != nil {
		t.Fatalf("RenderMask camB: %v", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, dstB.Color); err != nil {
		t.Fatalf("Apply camB: %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	imgA := readOutlineRGBA(t, dev, dstA.Color)
	leftA, rightA := 0, 0
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW; x++ {
			if approxRGBA(imgA.RGBAAt(x, y), 0, 255, 0, 12) {
				if x < outlineTestW/2 {
					leftA++
				} else {
					rightA++
				}
			}
		}
	}
	if leftA < 18 || rightA < 18 {
		t.Fatalf("2 distinct GPUSkinPalettes in one RenderMask failed: left=%d right=%d", leftA, rightA)
	}

	imgB := readOutlineRGBA(t, dev, dstB.Color)
	totalB := 0
	for y := 0; y < outlineTestH; y++ {
		for x := 0; x < outlineTestW; x++ {
			if approxRGBA(imgB.RGBAAt(x, y), 0, 255, 0, 12) {
				totalB++
			}
		}
	}
	if totalB < 18 {
		t.Fatalf("second CameraBuffer in same encoder failed: green pixels=%d", totalB)
	}
}

func TestSelectionOutlineSameEncoderParityAndTextureSwitch(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(outlineTestW, outlineTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	mkTex := func(label string, r, g, b byte) *gpu.Texture {
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     label,
			Width:     outlineTestW,
			Height:    outlineTestH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture %s: %v", label, err)
		}
		buf := make([]byte, outlineTestW*outlineTestH*4)
		for i := 0; i < len(buf); i += 4 {
			buf[i+0], buf[i+1], buf[i+2], buf[i+3] = r, g, b, 255
		}
		dev.WriteTextureMip(tex, 0, 0, buf, outlineTestW*4)
		return tex
	}

	sceneA := mkTex("par.sceneA", 15, 15, 15)
	defer func() { _ = sceneA.Close() }()
	sceneB := mkTex("par.sceneB", 30, 30, 30)
	defer func() { _ = sceneB.Close() }()

	mkMask := func(label string, x0, x1 int) *gpu.Texture {
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     label,
			Width:     outlineTestW,
			Height:    outlineTestH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture %s: %v", label, err)
		}
		buf := make([]byte, outlineTestW*outlineTestH*4)
		for y := 24; y < 40; y++ {
			for x := x0; x < x1; x++ {
				off := (y*outlineTestW + x) * 4
				buf[off+0], buf[off+1], buf[off+3] = 255, 255, 255
			}
		}
		dev.WriteTextureMip(tex, 0, 0, buf, outlineTestW*4)
		return tex
	}
	maskA := mkMask("par.maskA", 14, 28)
	defer func() { _ = maskA.Close() }()
	maskB := mkMask("par.maskB", 36, 50)
	defer func() { _ = maskB.Close() }()

	dstA, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "par.dstA", Width: outlineTestW, Height: outlineTestH, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstA: %v", err)
	}
	defer func() { _ = dstA.Close() }()
	dstB, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "par.dstB", Width: outlineTestW, Height: outlineTestH, ColorFormat: gpu.FormatRGBA8Unorm})
	if err != nil {
		t.Fatalf("CreateRenderTarget dstB: %v", err)
	}
	defer func() { _ = dstB.Close() }()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = outlineTestW
	opts.Height = outlineTestH
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	// Record TWO ApplyWithMask calls in ONE encoder with different JFA parities (EdgeThickness 2 vs 6),
	// distinct sceneColor textures, and distinct maskTex textures (without calling BeginFrame).
	optsA := opts
	optsA.VisibleEdgeColor = [4]float32{1, 0, 0, 1}
	optsA.EdgeThickness = 2.0
	optsB := opts
	optsB.VisibleEdgeColor = [4]float32{0, 0, 1, 1}
	optsB.EdgeThickness = 6.0

	enc := dev.BeginEncoder()
	if err := outline.ApplyWithMask(enc, sceneA, maskA, nil, dstA.Color, optsA); err != nil {
		t.Fatalf("ApplyWithMask A: %v", err)
	}
	if err := outline.ApplyWithMask(enc, sceneB, maskB, nil, dstB.Color, optsB); err != nil {
		t.Fatalf("ApplyWithMask B: %v", err)
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	imgA := readOutlineRGBA(t, dev, dstA.Color)
	imgB := readOutlineRGBA(t, dev, dstB.Color)
	if c := imgA.RGBAAt(12, 32); !approxRGBA(c, 255, 0, 0, 10) {
		t.Fatalf("dstA (parity 0, sceneA, maskA) edge = %v, want red ~(255,0,0)", c)
	}
	if c := imgA.RGBAAt(4, 4); !approxRGBA(c, 15, 15, 15, 2) {
		t.Fatalf("dstA background = %v, want ~(15,15,15)", c)
	}
	if c := imgB.RGBAAt(31, 32); !approxRGBA(c, 0, 0, 255, 10) {
		t.Fatalf("dstB (parity 1, thickness=6, sceneB, maskB) edge at -5px = %v, want blue ~(0,0,255)", c)
	}
	if c := imgB.RGBAAt(4, 4); !approxRGBA(c, 30, 30, 30, 2) {
		t.Fatalf("dstB background = %v, want ~(30,30,30)", c)
	}
}

func TestSelectionOutlineManyItemsAndNoBeginFrameZeroLeak(t *testing.T) {
	const w, h = 16, 16
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = cam.Close() }()
	proj := math3d.PerspectiveZO(math3d.DegToRad(45), 1, 0.1, 50)
	view := math3d.LookAt(math3d.Vec3{Z: 5}, math3d.Vec3Zero(), math3d.Vec3Up())
	cam.Write(render3d.CameraUniform{View: view, Proj: proj, ViewProj: proj.Mul(view), Eye: math3d.Vec4{Z: 5, W: 1}})

	quad := makeOutlineQuadMesh(t, dev, 0.3, 0.3, false)
	defer func() { _ = quad.Close() }()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = w
	opts.Height = h
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	// 1. 300 frames of 10 items WITHOUT BeginFrame() must NOT grow maskDrawBuf or leak ResourceTotals.
	smallItems := make([]render3d.SelectionOutlineMaskItem, 10)
	for i := range smallItems {
		smallItems[i] = render3d.SelectionOutlineMaskItem{Mesh: quad, Model: math3d.Mat4Identity()}
	}
	// Warm frame 1 (compiles mask pipeline).
	enc0 := dev.BeginEncoder()
	if err := outline.RenderMask(enc0, cam, nil, smallItems); err != nil {
		t.Fatalf("warm RenderMask: %v", err)
	}
	dev.Submit(enc0.Finish())
	warmTexB, warmBufB := render3d.ResourceTotals()

	for frame := 0; frame < 300; frame++ {
		enc := dev.BeginEncoder()
		if err := outline.RenderMask(enc, cam, nil, smallItems); err != nil {
			t.Fatalf("frame %d RenderMask: %v", frame, err)
		}
		dev.Submit(enc.Finish())
	}
	afterTexB, afterBufB := render3d.ResourceTotals()
	if afterTexB != warmTexB || afterBufB != warmBufB {
		t.Fatalf("300 frames without BeginFrame leaked GPU memory: before=(%d,%d) after=(%d,%d)",
			warmTexB, warmBufB, afterTexB, afterBufB)
	}

	// 2. >256 items (270 items) in ONE RenderMask pass grows maskDrawBuf cleanly (both without and with BeginFrame).
	bigItems := make([]render3d.SelectionOutlineMaskItem, 270)
	for i := range bigItems {
		bigItems[i] = render3d.SelectionOutlineMaskItem{Mesh: quad, Model: math3d.Mat4Identity()}
	}
	encBig1 := dev.BeginEncoder()
	if err := outline.RenderMask(encBig1, cam, nil, bigItems); err != nil {
		t.Fatalf("270-item RenderMask without BeginFrame: %v", err)
	}
	dev.Submit(encBig1.Finish())

	outline.BeginFrame()
	encBig2 := dev.BeginEncoder()
	if err := outline.RenderMask(encBig2, cam, nil, bigItems); err != nil {
		t.Fatalf("270-item RenderMask with BeginFrame: %v", err)
	}
	dev.Submit(encBig2.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
}

func TestSelectionOutlineScopeDisposeCloseGuardAndValidation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	srOther := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer srOther.Close()
	otherDev := srOther.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "val.scene",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = sceneRT.Close() }()

	msaaRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "val.msaa",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
		SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget MSAA: %v", err)
	}
	defer func() { _ = msaaRT.Close() }()

	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = cam.Close() }()
	quad := makeOutlineQuadMesh(t, dev, 0.5, 0.5, false)
	defer func() { _ = quad.Close() }()

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = 32
	opts.Height = 32
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}

	// 1. Resize with mismatched device must return ErrInvalidPostProcess.
	if err := outline.Resize(otherDev, 32, 32); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Resize(otherDev) got %v, want ErrInvalidPostProcess", err)
	}

	// 2. Texture format and MSAA validation.
	enc := dev.BeginEncoder()
	if err := outline.Apply(enc, sceneRT.Depth, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Apply(depth as sceneColor) got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.Apply(enc, sceneRT.Color, sceneRT.Depth); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Apply(depth as dst) got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.Apply(enc, msaaRT.Color, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Apply(MSAA sceneColor) got %v, want ErrInvalidPostProcess", err)
	}
	if err := outline.ApplyWithMask(enc, sceneRT.Color, sceneRT.Depth, nil, nil); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("ApplyWithMask(depth as mask) got %v, want ErrInvalidPostProcess", err)
	}
	if _, err := outline.BeginMaskPass(enc, cam, sceneRT.Color); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("BeginMaskPass(color as sceneDepth) got %v, want ErrInvalidPostProcess", err)
	}
	if _, err := outline.BeginMaskPass(enc, cam, msaaRT.Depth); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("BeginMaskPass(MSAA sceneDepth) got %v, want ErrInvalidPostProcess", err)
	}

	// 3. Out-of-range instanced draw must skip cleanly without marking mask non-empty;
	// SkinnedMesh + Instances must be rejected.
	instBuf, err := render3d.NewInstanceBuffer(nil, dev, render3d.InstanceBufferOptions{Capacity: 2})
	if err != nil {
		t.Fatalf("NewInstanceBuffer: %v", err)
	}
	defer func() { _ = instBuf.Close() }()
	_ = instBuf.Write([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil)

	skinned, err := render3d.UploadSkinnedMesh(nil, dev, render3d.SkinnedMesh{
		Positions:  []math3d.Vec3{{X: -0.2, Y: -0.2}, {X: 0.2, Y: -0.2}, {X: 0, Y: 0.2}},
		Joints:     [][4]uint16{{0}, {0}, {0}},
		Weights:    []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}},
		JointCount: 1,
	}, render3d.MeshUpload{Label: "val.skin"})
	if err != nil {
		t.Fatalf("UploadSkinnedMesh: %v", err)
	}
	defer func() { _ = skinned.Close() }()

	mp, err := outline.BeginMaskPass(enc, cam, nil)
	if err != nil {
		t.Fatalf("BeginMaskPass: %v", err)
	}
	if err := mp.DrawItem(render3d.SelectionOutlineMaskItem{Mesh: quad, Instances: instBuf, InstanceFirst: 5, InstanceCount: 1}); err != nil {
		t.Fatalf("out-of-range DrawItem should skip without error, got %v", err)
	}
	if err := mp.DrawItem(render3d.SelectionOutlineMaskItem{SkinnedMesh: skinned, Instances: instBuf, InstanceCount: 1}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("SkinnedMesh+Instances got %v, want ErrInvalidPostProcess", err)
	}
	// 4. Close owning SelectionOutlinePass while mask pass is open -> DrawItem must return error, NOT panic!
	if err := outline.Close(); err != nil {
		t.Fatalf("Close while mask pass open: %v", err)
	}
	if err := mp.DrawItem(render3d.SelectionOutlineMaskItem{Mesh: quad}); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("DrawItem after Close got %v, want ErrInvalidPostProcess", err)
	}
	mp.End()

	// 5. Explicit all-zero edge colors override mutes outlines cleanly (does not reset to amber/blue).
	outline2, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass 2: %v", err)
	}
	defer func() { _ = outline2.Close() }()
	muted := render3d.SelectionOutlineOptions{
		VisibleEdgeColor: [4]float32{0, 0, 0, 0},
		HiddenEdgeColor:  [4]float32{0, 0, 0, 0},
	}
	if err := outline2.SetOptions(muted); err != nil {
		t.Fatalf("SetOptions muted: %v", err)
	}
	if got := outline2.Options(); got.VisibleEdgeColor != ([4]float32{}) || got.HiddenEdgeColor != ([4]float32{}) {
		t.Fatalf("explicit all-zero colors were unexpectedly overwritten: vis=%v hid=%v", got.VisibleEdgeColor, got.HiddenEdgeColor)
	}

	// 6. Real *core.Scope disposal lifecycle: cx.Dispose() automatically closes SelectionOutlinePass and frees ResourceTotals.
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	childScope := root.Child()
	baseScopedTB, baseScopedBB := render3d.ResourceTotals()
	scopedOpts := render3d.DefaultSelectionOutlineOptions()
	scopedOpts.Width = 32
	scopedOpts.Height = 32
	scopedOpts.ColorFormat = gpu.FormatRGBA8Unorm
	scopedOpts.OutputFormat = gpu.FormatRGBA8Unorm
	scopedPass, err := render3d.NewSelectionOutlinePass(childScope, dev, scopedOpts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass in child scope: %v", err)
	}
	if !scopedPass.Valid() {
		t.Fatalf("expected valid scopedPass before childScope.Dispose()")
	}
	if tb, bb := render3d.ResourceTotals(); tb <= baseScopedTB || bb <= baseScopedBB {
		t.Fatalf("expected scopedPass to track GPU resources: got (%d,%d) vs base (%d,%d)", tb, bb, baseScopedTB, baseScopedBB)
	}
	childScope.Dispose()
	if scopedPass.Valid() {
		t.Fatalf("Valid() must be false after owning scope is disposed")
	}
	if scopedPass.MaskTexture() != nil {
		t.Fatalf("MaskTexture() must be nil after owning scope is disposed")
	}
	if err := scopedPass.Resize(dev, 16, 16); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("Resize after scope dispose got %v, want ErrInvalidPostProcess", err)
	}
	if err := scopedPass.SetOptions(opts); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("SetOptions after scope dispose got %v, want ErrInvalidPostProcess", err)
	}
	gotTB, gotBB := render3d.ResourceTotals()
	if gotTB != baseScopedTB || gotBB != baseScopedBB {
		t.Fatalf("ResourceTotals leaked after scope dispose: got (%d,%d), want (%d,%d)", gotTB, gotBB, baseScopedTB, baseScopedBB)
	}
	if _, err := render3d.NewSelectionOutlinePass(childScope, dev, opts); !errors.Is(err, render3d.ErrInvalidPostProcess) {
		t.Fatalf("NewSelectionOutlinePass on disposed scope got %v, want ErrInvalidPostProcess", err)
	}
}

func TestSelectionOutlineSRGBObjectID(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "srgbid.scene",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8Unorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture scene: %v", err)
	}
	defer func() { _ = sceneTex.Close() }()
	sceneBuf := make([]byte, w*h*4)
	for i := 0; i < len(sceneBuf); i += 4 {
		sceneBuf[i+0], sceneBuf[i+1], sceneBuf[i+2], sceneBuf[i+3] = 16, 16, 16, 255
	}
	dev.WriteTextureMip(sceneTex, 0, 0, sceneBuf, w*4)

	srgbIDTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "srgbid.id",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA8UnormSRGB,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture sRGB ID: %v", err)
	}
	defer func() { _ = srgbIDTex.Close() }()

	// Mid-tone sRGB colors where sRGB->linear decoding differs dramatically from raw bytes.
	objA := core.RGB(0x3a86ff)
	objB := core.RGB(0x805040)
	idBuf := make([]byte, w*h*4)
	fill := func(x0, y0, x1, y1 int, c core.Color) {
		u := uint32(c)
		r, g, b := byte(u>>24), byte(u>>16), byte(u>>8)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				off := (y*w + x) * 4
				idBuf[off+0], idBuf[off+1], idBuf[off+2], idBuf[off+3] = r, g, b, 255
			}
		}
	}
	fill(8, 16, 20, 32, objA)
	fill(28, 16, 40, 32, objB)
	dev.WriteTextureMip(srgbIDTex, 0, 0, idBuf, w*4)

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = w
	opts.Height = h
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{0, 1, 0, 1}
	opts.EdgeThickness = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass: %v", err)
	}
	defer func() { _ = outline.Close() }()

	enc := dev.BeginEncoder()
	if err := outline.ApplyWithObjectID(enc, sceneTex, srgbIDTex, nil, nil, []core.Color{objA}); err != nil {
		t.Fatalf("ApplyWithObjectID sRGB: %v", err)
	}
	dev.Submit(enc.Finish())
	img := sr.Image()

	if c := img.RGBAAt(6, 24); !approxRGBA(c, 0, 255, 0, 10) {
		t.Fatalf("sRGB ObjectID selected objA edge = %v, want green ~(0,255,0)", c)
	}
	if c := img.RGBAAt(26, 24); !approxRGBA(c, 16, 16, 16, 2) {
		t.Fatalf("sRGB ObjectID unselected objB edge = %v, want untouched ~(16,16,16)", c)
	}
}

func TestSelectionOutlineMaxReachBordersAndMSAAOutput(t *testing.T) {
	// 1. Max reach (EdgeThickness = 32, EdgeGlow = 2) and silhouette touching viewport borders.
	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	sceneTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "maxr.scene", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture scene: %v", err)
	}
	defer func() { _ = sceneTex.Close() }()
	sceneBuf := make([]byte, w*h*4)
	for i := 0; i < len(sceneBuf); i += 4 {
		sceneBuf[i+3] = 255
	}
	dev.WriteTextureMip(sceneTex, 0, 0, sceneBuf, w*4)

	// Corner seed touching (0, 0) border.
	maskTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "maxr.mask", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture mask: %v", err)
	}
	defer func() { _ = maskTex.Close() }()
	maskBuf := make([]byte, w*h*4)
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			off := (y*w + x) * 4
			maskBuf[off+0], maskBuf[off+1], maskBuf[off+3] = 255, 255, 255
		}
	}
	dev.WriteTextureMip(maskTex, 0, 0, maskBuf, w*4)

	opts := render3d.DefaultSelectionOutlineOptions()
	opts.Width = w
	opts.Height = h
	opts.ColorFormat = gpu.FormatRGBA8Unorm
	opts.OutputFormat = gpu.FormatRGBA8Unorm
	opts.VisibleEdgeColor = [4]float32{1, 0.5, 0, 1}
	opts.EdgeThickness = 32.0
	opts.EdgeGlow = 2.0

	outline, err := render3d.NewSelectionOutlinePass(nil, dev, opts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass max reach: %v", err)
	}
	defer func() { _ = outline.Close() }()

	enc := dev.BeginEncoder()
	if err := outline.ApplyWithMask(enc, sceneTex, maskTex, nil, nil); err != nil {
		t.Fatalf("ApplyWithMask max reach: %v", err)
	}
	dev.Submit(enc.Finish())
	img := sr.Image()
	// Interior corner (2, 2) must stay black; pixel 25px away from seed (x=30, y=2 -> d=25 <= 32) must be solid orange!
	if c := img.RGBAAt(2, 2); !approxRGBA(c, 0, 0, 0, 2) {
		t.Fatalf("border-touching interior (2,2) = %v, want black", c)
	}
	if c := img.RGBAAt(30, 2); !approxRGBA(c, 255, 128, 0, 10) {
		t.Fatalf("EdgeThickness=32 pixel at d=25 (30,2) = %v, want orange ~(255,128,0)", c)
	}

	// 2. SampleCount: 4 and OutputFormat != ColorFormat (HDR RGBA16Float + LDR RGBA8Unorm Composite / CompositeToOutput).
	msaaHDR, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "msaa.hdr", Width: w, Height: h,
		ColorFormat: gpu.FormatRGBA16Float, SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget msaaHDR: %v", err)
	}
	defer func() { _ = msaaHDR.Close() }()

	msaaLDR, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "msaa.ldr", Width: w, Height: h,
		ColorFormat: gpu.FormatRGBA8Unorm, SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget msaaLDR: %v", err)
	}
	defer func() { _ = msaaLDR.Close() }()

	msaaOpts := render3d.DefaultSelectionOutlineOptions()
	msaaOpts.Width = w
	msaaOpts.Height = h
	msaaOpts.ColorFormat = gpu.FormatRGBA16Float
	msaaOpts.OutputFormat = gpu.FormatRGBA8Unorm
	msaaOpts.SampleCount = 4
	msaaOpts.VisibleEdgeColor = [4]float32{0, 1, 0, 1}
	msaaOpts.EdgeThickness = 2.0

	msaaOutline, err := render3d.NewSelectionOutlinePass(nil, dev, msaaOpts)
	if err != nil {
		t.Fatalf("NewSelectionOutlinePass MSAA: %v", err)
	}
	defer func() { _ = msaaOutline.Close() }()
	if msaaOutline.SampleCount() != 4 || msaaOutline.ColorFormat() != gpu.FormatRGBA16Float || msaaOutline.OutputFormat() != gpu.FormatRGBA8Unorm {
		t.Fatalf("unexpected MSAA pass descriptors: samples=%d color=%s out=%s",
			msaaOutline.SampleCount(), msaaOutline.ColorFormat(), msaaOutline.OutputFormat())
	}

	encM := dev.BeginEncoder()
	if err := msaaOutline.PrepareWithMask(encM, maskTex, nil); err != nil {
		t.Fatalf("MSAA PrepareWithMask: %v", err)
	}
	// Composite into 4x MSAA RGBA16Float target (color-only pass).
	pHDR := encM.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:       msaaHDR.Color,
			ResolveTarget: msaaHDR.Resolve,
			LoadOp:        gpu.LoadClear,
			StoreOp:       gpu.StoreStore,
			ClearColor:    core.RGB(0x000000),
		}},
	})
	if err := msaaOutline.Composite(pHDR); err != nil {
		t.Fatalf("MSAA Composite: %v", err)
	}
	pHDR.End()

	// CompositeToOutput into 4x MSAA RGBA8Unorm target (color-only pass).
	pLDR := encM.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:       msaaLDR.Color,
			ResolveTarget: msaaLDR.Resolve,
			LoadOp:        gpu.LoadClear,
			StoreOp:       gpu.StoreStore,
			ClearColor:    core.RGB(0x101010),
		}},
	})
	if err := msaaOutline.CompositeToOutput(pLDR); err != nil {
		t.Fatalf("MSAA CompositeToOutput: %v", err)
	}
	pLDR.End()
	dev.Submit(encM.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer MSAA: %v", err)
	}

	ldrImg := readOutlineRGBA(t, dev, msaaLDR.Resolve)
	if c := ldrImg.RGBAAt(7, 2); !approxRGBA(c, 0, 255, 0, 12) {
		t.Fatalf("MSAA CompositeToOutput edge (7,2) = %v, want green ~(0,255,0)", c)
	}
	if c := ldrImg.RGBAAt(2, 2); !approxRGBA(c, 16, 16, 16, 3) {
		t.Fatalf("MSAA CompositeToOutput interior (2,2) = %v, want ~(16,16,16)", c)
	}
}

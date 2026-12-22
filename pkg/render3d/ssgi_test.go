package render3d_test

import (
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func testNewRootScope(t *testing.T) *core.Scope {
	t.Helper()
	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(func() { root.Dispose() })
	return root
}

func testChildScope(parent *core.Scope) *core.Scope {
	var child *core.Scope
	parent.Run(func() {
		child = parent.Child()
	})
	return child
}

func ssgiF16ToF32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1f
	mant := uint32(h) & 0x3ff
	var bits uint32
	switch exp {
	case 0:
		if mant == 0 {
			bits = sign << 31
		} else {
			// Subnormal.
			f := float32(mant) * float32(math.Ldexp(1, -24))
			if sign != 0 {
				return -f
			}
			return f
		}
	case 0x1f:
		bits = (sign << 31) | 0x7f800000 | (mant << 13)
	default:
		bits = (sign << 31) | ((exp + 112) << 23) | (mant << 13)
	}
	return math.Float32frombits(bits)
}

func ssgiReadRGBA16F(t *testing.T, dev *gpu.Device, tex *gpu.Texture) (w, h uint32, pixels [][4]float32) {
	t.Helper()
	d := tex.Desc()
	var raw []byte
	var readErr error
	done := false
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		if len(b) > 0 {
			raw = append([]byte(nil), b...)
		}
		done = true
	})
	if !done {
		t.Fatalf("ReadTexture callback did not run synchronously")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture failed: %v", readErr)
	}
	n := int(d.Width * d.Height)
	if len(raw) < n*8 {
		t.Fatalf("ReadTexture returned %d bytes, want at least %d", len(raw), n*8)
	}
	out := make([][4]float32, n)
	for i := range n {
		off := i * 8
		out[i] = [4]float32{
			ssgiF16ToF32(binary.LittleEndian.Uint16(raw[off : off+2])),
			ssgiF16ToF32(binary.LittleEndian.Uint16(raw[off+2 : off+4])),
			ssgiF16ToF32(binary.LittleEndian.Uint16(raw[off+4 : off+6])),
			ssgiF16ToF32(binary.LittleEndian.Uint16(raw[off+6 : off+8])),
		}
	}
	return d.Width, d.Height, out
}

// ssgiCornerScene renders a neutral grey floor (y=0) beside a colored vertical left wall (x=-1.1)
// into HDR color, depth, view-normal, and world-normal buffers so SSGI can be tested with real
// 3D rasterized geometry in both forward-Z and reversed-Z.
type ssgiCornerScene struct {
	dev      *gpu.Device
	w, h     uint32
	colorTex *gpu.Texture
	depthTex *gpu.Texture
	viewNTex *gpu.Texture
	worldNTx *gpu.Texture
	albedoTx *gpu.Texture
	velTex   *gpu.Texture
	viewMat  math3d.Mat4
	projMat  math3d.Mat4
}

const ssgiTestSceneWGSL = `
struct SceneUniform {
	vp: mat4x4<f32>,
	view: mat4x4<f32>,
	color: vec4<f32>,
	albedo: vec4<f32>,
}

@group(0) @binding(0) var<uniform> u: SceneUniform;

struct VIn {
	@location(0) pos: vec3<f32>,
	@location(1) norm: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_n: vec3<f32>,
	@location(1) view_n: vec3<f32>,
}

struct FOut {
	@location(0) color: vec4<f32>,
	@location(1) view_n: vec4<f32>,
	@location(2) world_n: vec4<f32>,
	@location(3) albedo: vec4<f32>,
}

@vertex
fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	out.clip = u.vp * vec4<f32>(in.pos, 1.0);
	out.world_n = in.norm;
	out.view_n = (u.view * vec4<f32>(in.norm, 0.0)).xyz;
	return out;
}

@fragment
fn fs_main(in: VOut) -> FOut {
	var out: FOut;
	let vn = normalize(in.view_n);
	let wn = normalize(in.world_n);
	out.color = u.color;
	out.view_n = vec4<f32>(vn * 0.5 + vec3<f32>(0.5, 0.5, 0.5), 1.0);
	out.world_n = vec4<f32>(wn * 0.5 + vec3<f32>(0.5, 0.5, 0.5), 1.0);
	out.albedo = u.albedo;
	return out;
}
`

func renderSSGICornerScene(
	t *testing.T,
	cx *core.Scope,
	dev *gpu.Device,
	w, h uint32,
	wallColor [3]float32,
	reversedZ bool,
	eye math3d.Vec3,
) *ssgiCornerScene {
	t.Helper()

	mod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label:  "test.ssgi.scene",
		Source: ssgiTestSceneWGSL,
	})
	if err != nil {
		t.Fatalf("compile scene shader: %v", err)
	}

	makeTex := func(label string, format gpu.TextureFormat) *gpu.Texture {
		tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Label:     label,
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    format,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture %s: %v", label, err)
		}
		return tex
	}

	colorTex := makeTex("scene.color", gpu.FormatRGBA16Float)
	depthTex := makeTex("scene.depth", gpu.FormatDepth32Float)
	viewNTex := makeTex("scene.view_n", gpu.FormatRGBA8Unorm)
	worldNTx := makeTex("scene.world_n", gpu.FormatRGBA8Unorm)
	albedoTx := makeTex("scene.albedo", gpu.FormatRGBA16Float)
	velTex := makeTex("scene.vel", gpu.FormatRGBA16Float)

	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: "test.ssgi.scene.layout",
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

	cmp := gpu.CompareLess
	clearD := float32(1.0)
	if reversedZ {
		cmp = gpu.CompareGreater
		clearD = 0.0
	}
	pipe, err := dev.CreatePipeline(cx, gpu.PipelineDesc{
		Label:         "test.ssgi.scene.pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets: []gpu.ColorTargetState{
			{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatRGBA8Unorm, WriteMask: gpu.ColorWriteAll},
			{Format: gpu.FormatRGBA16Float, WriteMask: gpu.ColorWriteAll},
		},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: cmp,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}

	// Floor quad at y=0, x in [-1.2, 2.2], z in [-2.2, 2.2], normal +Y.
	floorMesh, err := render3d.UploadMesh(cx, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1.2, Y: 0, Z: -2.2},
			{X: 2.2, Y: 0, Z: -2.2},
			{X: 2.2, Y: 0, Z: 2.2},
			{X: -1.2, Y: 0, Z: 2.2},
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Indices: []uint32{0, 2, 1, 0, 3, 2},
	}, render3d.MeshUpload{Label: "floor"})
	if err != nil {
		t.Fatalf("UploadMesh floor: %v", err)
	}

	// Vertical wall at x=-1.2, y in [0, 2.6], z in [-2.2, 2.2], normal +X.
	wallMesh, err := render3d.UploadMesh(cx, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1.2, Y: 0, Z: -2.2},
			{X: -1.2, Y: 0, Z: 2.2},
			{X: -1.2, Y: 2.6, Z: 2.2},
			{X: -1.2, Y: 2.6, Z: -2.2},
		},
		Normals: []math3d.Vec3{
			{X: 1}, {X: 1}, {X: 1}, {X: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "wall"})
	if err != nil {
		t.Fatalf("UploadMesh wall: %v", err)
	}

	view := math3d.LookAt(eye, math3d.Vec3{X: 0.0, Y: 0.45, Z: 0.0}, math3d.Vec3{Y: 1})
	aspect := float32(w) / float32(h)
	var proj math3d.Mat4
	if reversedZ {
		proj = math3d.PerspectiveReversedZO(math3d.DegToRad(58), aspect, 0.1, 30.0)
	} else {
		proj = math3d.Perspective(math3d.DegToRad(58), aspect, 0.1, 30.0)
	}
	vp := proj.Mul(view)

	const uniSize = 160
	const stride = 256
	bufData := make([]byte, stride*2)
	writeMat := func(dst []byte, off int, m math3d.Mat4) {
		for i, f := range m {
			binary.LittleEndian.PutUint32(dst[off+i*4:], math.Float32bits(f))
		}
	}
	writeVec4 := func(dst []byte, off int, v [4]float32) {
		for i, f := range v {
			binary.LittleEndian.PutUint32(dst[off+i*4:], math.Float32bits(f))
		}
	}
	// Slot 0: neutral dark-grey floor (so indirect bounce stands out clearly).
	writeMat(bufData, 0, vp)
	writeMat(bufData, 64, view)
	writeVec4(bufData, 128, [4]float32{0.05, 0.05, 0.05, 1.0})
	writeVec4(bufData, 144, [4]float32{0.8, 0.8, 0.8, 1.0})
	// Slot 1: colored sunlit / emissive wall.
	writeMat(bufData, stride+0, vp)
	writeMat(bufData, stride+64, view)
	writeVec4(bufData, stride+128, [4]float32{wallColor[0], wallColor[1], wallColor[2], 1.0})
	writeVec4(bufData, stride+144, [4]float32{0.9, 0.2, 0.1, 1.0})

	ubuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: "test.ssgi.scene.uni",
		Size:  uint64(len(bufData)),
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  bufData,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	bg, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  "test.ssgi.scene.bg",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{{
			Binding: 0,
			Buffer:  ubuf,
			Size:    uniSize,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "scene",
		ColorAttachments: []gpu.ColorAttachment{
			{Texture: colorTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore},
			{Texture: viewNTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore},
			{Texture: worldNTx, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore},
			{Texture: albedoTx, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore},
		},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearD,
		},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg, 0)
	floorMesh.Draw(pass)
	pass.SetBindGroup(0, bg, stride)
	wallMesh.Draw(pass)
	pass.End()

	// Clear velocity texture to zero.
	vpass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "clear_vel",
		ColorAttachments: []gpu.ColorAttachment{
			{Texture: velTex, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore},
		},
	})
	vpass.End()
	dev.Submit(enc.Finish())

	return &ssgiCornerScene{
		dev:      dev,
		w:        w,
		h:        h,
		colorTex: colorTex,
		depthTex: depthTex,
		viewNTex: viewNTex,
		worldNTx: worldNTx,
		albedoTx: albedoTx,
		velTex:   velTex,
		viewMat:  view,
		projMat:  proj,
	}
}

func ssgiRegionMean(pixels [][4]float32, w, h uint32, x0, y0, x1, y1 uint32) [3]float32 {
	var sum [3]float64
	var cnt float64
	for y := y0; y < y1 && y < h; y++ {
		for x := x0; x < x1 && x < w; x++ {
			p := pixels[y*w+x]
			sum[0] += float64(p[0])
			sum[1] += float64(p[1])
			sum[2] += float64(p[2])
			cnt++
		}
	}
	if cnt == 0 {
		return [3]float32{}
	}
	return [3]float32{float32(sum[0] / cnt), float32(sum[1] / cnt), float32(sum[2] / cnt)}
}

func TestSSGIOptionsValidation(t *testing.T) {
	if !render3d.SSGINormalView.Valid() || !render3d.SSGINormalWorld.Valid() || render3d.SSGINormalSpace(9).Valid() {
		t.Fatalf("unexpected SSGINormalSpace.Valid() result")
	}
	if render3d.SSGINormalView.String() != "view" || render3d.SSGINormalWorld.String() != "world" || render3d.SSGINormalSpace(9).String() != "unknown" {
		t.Fatalf("unexpected SSGINormalSpace.String() result")
	}

	good := render3d.DefaultSSGIOptions(128, 72)
	if err := good.Validate(); err != nil {
		t.Fatalf("DefaultSSGIOptions.Validate: %v", err)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	badCases := []struct {
		name string
		mod  func(*render3d.SSGIOptions)
	}{
		{"zero width", func(o *render3d.SSGIOptions) { o.Width = 0 }},
		{"zero height", func(o *render3d.SSGIOptions) { o.Height = 0 }},
		{"ray count 1", func(o *render3d.SSGIOptions) { o.RayCount = 1 }},
		{"ray count 17", func(o *render3d.SSGIOptions) { o.RayCount = 17 }},
		{"max steps 3", func(o *render3d.SSGIOptions) { o.MaxSteps = 3 }},
		{"max steps 65", func(o *render3d.SSGIOptions) { o.MaxSteps = 65 }},
		{"binary steps -1", func(o *render3d.SSGIOptions) { o.BinarySteps = -1 }},
		{"binary steps 9", func(o *render3d.SSGIOptions) { o.BinarySteps = 9 }},
		{"negative distance", func(o *render3d.SSGIOptions) { o.MaxDistance = -1 }},
		{"nan thickness", func(o *render3d.SSGIOptions) { o.Thickness = nan }},
		{"inf intensity", func(o *render3d.SSGIOptions) { o.Intensity = inf }},
		{"negative clamp", func(o *render3d.SSGIOptions) { o.BounceClamp = -0.1 }},
		{"temporal > 1", func(o *render3d.SSGIOptions) { o.TemporalAlpha = 1.1 }},
		{"denoise > 6", func(o *render3d.SSGIOptions) { o.DenoisePasses = 7 }},
		{"bad normal space", func(o *render3d.SSGIOptions) { o.NormalSpace = 5 }},
		{"depth output format", func(o *render3d.SSGIOptions) { o.OutputFormat = gpu.FormatDepth32Float }},
		{"srgb output format", func(o *render3d.SSGIOptions) { o.OutputFormat = gpu.FormatRGBA8UnormSRGB }},
	}
	for _, tc := range badCases {
		o := good
		tc.mod(&o)
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidSSGI) {
			t.Errorf("%s: got err=%v, want ErrInvalidSSGI", tc.name, err)
		}
	}

	// Nil device -> ErrDeviceLost.
	if _, err := render3d.NewSSGIPass(nil, nil, good); err == nil {
		t.Fatalf("NewSSGIPass with nil device succeeded, want error")
	}

	// Disposed scope -> ErrInvalidSSGI.
	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	t.Cleanup(func() { sr.Close() })
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.NewSSGIPass(disposed, sr.Device(), render3d.DefaultSSGIOptions(32, 32)); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("NewSSGIPass with disposed scope: got %v, want ErrInvalidSSGI", err)
	}

	// Nil scope succeeds and cleans up cleanly on Close.
	p, err := render3d.NewSSGIPass(nil, sr.Device(), render3d.DefaultSSGIOptions(32, 32))
	if err != nil {
		t.Fatalf("NewSSGIPass(nil scope): %v", err)
	}
	if !p.Valid() {
		t.Fatalf("SSGIPass should be valid")
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if p.Valid() {
		t.Fatalf("SSGIPass should be invalid after Close")
	}
}

func TestSSGIColoredWallBounceAndComposite(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	eye := math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8}
	litScene := renderSSGICornerScene(t, cx, dev, w, h, [3]float32{3.5, 0.2, 0.08}, false, eye)
	darkScene := renderSSGICornerScene(t, cx, dev, w, h, [3]float32{0.0, 0.0, 0.0}, false, eye)

	opts := render3d.DefaultSSGIOptions(w, h)
	opts.HalfResolution = false
	opts.RayCount = 6
	opts.MaxSteps = 16
	opts.MaxDistance = 6.0
	opts.Thickness = 0.5
	opts.Intensity = 1.5
	opts.DenoisePasses = 2

	pass, err := render3d.NewSSGIPass(cx, dev, opts)
	if err != nil {
		t.Fatalf("NewSSGIPass: %v", err)
	}
	defer func() { _ = pass.Close() }()

	for range 4 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: litScene.colorTex,
			Depth:      litScene.depthTex,
			Normal:     litScene.viewNTex,
			ViewMatrix: litScene.viewMat,
			ProjMatrix: litScene.projMat,
		}); err != nil {
			t.Fatalf("Execute lit: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	ow, oh, litOut := ssgiReadRGBA16F(t, dev, pass.Output())
	// Floor patch near the red left wall (lower-middle-left of image).
	nearFloor := ssgiRegionMean(litOut, ow, oh, 15, 31, 26, 42)

	// Composite onto a destination HDR target with albedo modulation.
	compDst, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "ssgi.comp.dst",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture compDst: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := pass.Composite(enc, litScene.colorTex, litScene.albedoTx, compDst); err != nil {
		t.Fatalf("Composite: %v", err)
	}
	dev.Submit(enc.Finish())
	cw, ch, compPx := ssgiReadRGBA16F(t, dev, compDst)
	compFloor := ssgiRegionMean(compPx, cw, ch, 15, 31, 26, 42)

	// Unlit dark-wall control with ResetHistory so no red bounce leaks from the prior scene.
	pass.ResetHistory()
	for range 3 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Render(enc, render3d.SSGIInput{
			SceneColor: darkScene.colorTex,
			Depth:      darkScene.depthTex,
			Normal:     darkScene.viewNTex,
			ViewMatrix: darkScene.viewMat,
			ProjMatrix: darkScene.projMat,
		}); err != nil {
			t.Fatalf("Render dark: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	_, _, darkOut := ssgiReadRGBA16F(t, dev, pass.Output())
	darkFloor := ssgiRegionMean(darkOut, ow, oh, 15, 31, 26, 42)

	t.Logf("SSGI floor near red wall: lit=%v comp=%v darkControl=%v", nearFloor, compFloor, darkFloor)

	if nearFloor[0] < 0.08 {
		t.Errorf("expected measurable warm red GI bounce on floor near red wall, got RGB=%v", nearFloor)
	}
	if nearFloor[0] <= nearFloor[1]*2.0 || nearFloor[0] <= nearFloor[2]*2.5 {
		t.Errorf("expected bounce light to preserve red hue (R >> G,B), got RGB=%v", nearFloor)
	}
	if nearFloor[0] <= darkFloor[0]+0.06 {
		t.Errorf("expected lit red wall bounce (%v) to exceed unlit dark-wall control (%v)", nearFloor, darkFloor)
	}
	// Base floor color is 0.05; composited floor with GI * albedo (0.8) must be clearly warmer/brighter.
	if compFloor[0] <= 0.05+0.05 || compFloor[0] <= compFloor[2]*1.5 {
		t.Errorf("expected composited floor to show red GI lift over base 0.05, got RGB=%v", compFloor)
	}
}

func TestSSGITemporalStabilizationDisocclusionAndNormalModes(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	eye := math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8}
	redScene := renderSSGICornerScene(t, cx, dev, w, h, [3]float32{3.2, 0.15, 0.08}, false, eye)
	blueScene := renderSSGICornerScene(t, cx, dev, w, h, [3]float32{0.08, 0.2, 3.2}, false, eye)

	opts := render3d.DefaultSSGIOptions(w, h)
	opts.HalfResolution = true
	opts.RayCount = 4
	opts.MaxSteps = 16
	opts.TemporalAlpha = 0.15
	opts.DenoisePasses = 1
	opts.Intensity = 1.5

	pass, err := render3d.NewSSGIPass(cx, dev, opts)
	if err != nil {
		t.Fatalf("NewSSGIPass: %v", err)
	}
	defer func() { _ = pass.Close() }()

	if pass.TraceWidth() != w/2 || pass.TraceHeight() != h/2 {
		t.Fatalf("HalfResolution trace size = %dx%d, want %dx%d", pass.TraceWidth(), pass.TraceHeight(), w/2, h/2)
	}

	// Run 10 frames with depth-reconstructed normals (Normal == nil) and measure frame-to-frame stability.
	var prevPx [][4]float32
	var earlyDelta, lateDelta float64
	for frame := range 10 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: redScene.colorTex,
			Depth:      redScene.depthTex,
			Velocity:   redScene.velTex,
			ViewMatrix: redScene.viewMat,
			ProjMatrix: redScene.projMat,
		}); err != nil {
			t.Fatalf("Execute frame %d: %v", frame, err)
		}
		dev.Submit(enc.Finish())

		_, _, curPx := ssgiReadRGBA16F(t, dev, pass.Output())
		if frame > 0 {
			var diffSum float64
			for i := range curPx {
				dr := float64(curPx[i][0] - prevPx[i][0])
				dg := float64(curPx[i][1] - prevPx[i][1])
				db := float64(curPx[i][2] - prevPx[i][2])
				diffSum += math.Sqrt(dr*dr + dg*dg + db*db)
			}
			avgDiff := diffSum / float64(len(curPx))
			if frame == 1 {
				earlyDelta = avgDiff
			}
			if frame == 9 {
				lateDelta = avgDiff
			}
		}
		prevPx = curPx
	}

	t.Logf("Temporal frame delta: frame 1=%.5f -> frame 9=%.5f", earlyDelta, lateDelta)
	if lateDelta > earlyDelta*0.9+1e-4 {
		t.Errorf("expected temporal accumulation to stabilize: earlyDelta=%.5f, lateDelta=%.5f", earlyDelta, lateDelta)
	}

	// Switch scene with ResetHistory: true -> immediate blue bounce with no stale red dominance.
	pass.BeginFrame()
	enc := dev.BeginEncoder()
	if err := pass.Execute(enc, render3d.SSGIInput{
		SceneColor:   blueScene.colorTex,
		Depth:        blueScene.depthTex,
		ViewMatrix:   blueScene.viewMat,
		ProjMatrix:   blueScene.projMat,
		ResetHistory: true,
	}); err != nil {
		t.Fatalf("Execute cut: %v", err)
	}
	dev.Submit(enc.Finish())

	tw, th, cutPx := ssgiReadRGBA16F(t, dev, pass.Output())
	cutFloor := ssgiRegionMean(cutPx, tw, th, 10, 21, 17, 28)
	if cutFloor[2] <= cutFloor[0]*2.0 || cutFloor[2] < 0.05 {
		t.Errorf("expected immediate blue bounce after ResetHistory, got RGB=%v", cutFloor)
	}

	// Verify explicit world-space normal texture mode (SSGINormalWorld).
	worldOpts := opts
	worldOpts.NormalSpace = render3d.SSGINormalWorld
	if err := pass.SetOptions(worldOpts); err != nil {
		t.Fatalf("SetOptions world normals: %v", err)
	}
	pass.ResetHistory()
	for range 3 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: redScene.colorTex,
			Depth:      redScene.depthTex,
			Normal:     redScene.worldNTx,
			ViewMatrix: redScene.viewMat,
			ProjMatrix: redScene.projMat,
		}); err != nil {
			t.Fatalf("Execute world normals: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	_, _, wnPx := ssgiReadRGBA16F(t, dev, pass.Output())
	wnFloor := ssgiRegionMean(wnPx, tw, th, 10, 21, 17, 28)
	if wnFloor[0] < 0.06 || wnFloor[0] <= wnFloor[2]*2.0 {
		t.Errorf("expected warm red bounce with world-space normal texture, got RGB=%v", wnFloor)
	}
}

func TestSSGIReversedZResizeAndZeroAllocs(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	eye := math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8}
	revScene := renderSSGICornerScene(t, cx, dev, w, h, [3]float32{3.5, 0.2, 0.08}, true, eye)

	opts := render3d.DefaultSSGIOptions(w, h)
	opts.HalfResolution = false
	opts.RayCount = 6
	opts.MaxSteps = 16
	opts.Intensity = 1.5
	opts.ReversedZ = true
	opts.DenoisePasses = 2

	pass, err := render3d.NewSSGIPass(cx, dev, opts)
	if err != nil {
		t.Fatalf("NewSSGIPass reversed-Z: %v", err)
	}
	defer func() { _ = pass.Close() }()

	for range 3 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: revScene.colorTex,
			Depth:      revScene.depthTex,
			Normal:     revScene.viewNTex,
			ViewMatrix: revScene.viewMat,
			ProjMatrix: revScene.projMat,
		}); err != nil {
			t.Fatalf("Execute reversed-Z: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	ow, oh, revOut := ssgiReadRGBA16F(t, dev, pass.Output())
	revFloor := ssgiRegionMean(revOut, ow, oh, 15, 31, 26, 42)
	t.Logf("SSGI reversed-Z floor near red wall: %v", revFloor)
	if revFloor[0] < 0.08 || revFloor[0] <= revFloor[2]*2.0 {
		t.Errorf("expected strong warm red bounce in reversed-Z, got RGB=%v", revFloor)
	}

	// Steady-state zero-allocation check on Execute + Composite.
	compDst, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "ssgi.alloc.dst",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture compDst: %v", err)
	}
	in := render3d.SSGIInput{
		SceneColor: revScene.colorTex,
		Depth:      revScene.depthTex,
		Normal:     revScene.viewNTex,
		ViewMatrix: revScene.viewMat,
		ProjMatrix: revScene.projMat,
	}
	// Warm up both ping-pong history slots & composite bind group cache.
	for range 4 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, in); err != nil {
			t.Fatalf("warmup Execute: %v", err)
		}
		if err := pass.Composite(enc, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
			t.Fatalf("warmup Composite: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	// Use a no-op recorder so we measure SSGIPass's own heap allocations purely.
	var noopRec ssgiNoopRecorder
	allocs := testing.AllocsPerRun(10, func() {
		pass.BeginFrame()
		if err := pass.Execute(&noopRec, in); err != nil {
			t.Fatalf("Execute alloc check: %v", err)
		}
		if err := pass.Composite(&noopRec, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
			t.Fatalf("Composite alloc check: %v", err)
		}
	})
	if allocs > 0 {
		t.Errorf("steady-state SSGIPass Execute+Composite allocated %.1f allocs/frame, want 0", allocs)
	}

	// Resize cleanly and execute at new dimensions.
	const w2, h2 = 48, 40
	if err := pass.Resize(w2, h2); err != nil {
		t.Fatalf("Resize(%d,%d): %v", w2, h2, err)
	}
	if pass.Width() != w2 || pass.Height() != h2 || pass.TraceWidth() != w2 || pass.TraceHeight() != h2 {
		t.Fatalf("unexpected dimensions after Resize: %dx%d (trace %dx%d)", pass.Width(), pass.Height(), pass.TraceWidth(), pass.TraceHeight())
	}
	scene2 := renderSSGICornerScene(t, cx, dev, w2, h2, [3]float32{3.5, 0.2, 0.08}, true, eye)
	pass.BeginFrame()
	enc := dev.BeginEncoder()
	if err := pass.Execute(enc, render3d.SSGIInput{
		SceneColor: scene2.colorTex,
		Depth:      scene2.depthTex,
		ViewMatrix: scene2.viewMat,
		ProjMatrix: scene2.projMat,
	}); err != nil {
		t.Fatalf("Execute after Resize: %v", err)
	}
	dev.Submit(enc.Finish())
	if d := pass.Output().Desc(); d.Width != w2 || d.Height != h2 {
		t.Fatalf("Output after Resize is %dx%d, want %dx%d", d.Width, d.Height, w2, h2)
	}
}

type ssgiNoopRecorder struct {
	pass gpu.RenderPass
}

func (r *ssgiNoopRecorder) BeginRenderPass(_ gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

func TestSSGIResourceAccountingAndScopeDisposal(t *testing.T) {
	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	baseTex, baseBuf := render3d.ResourceTotals()

	// 1. Explicit Close() path including Resize + BeginFrame retirement flush.
	cx1 := testChildScope(root)
	pass, err := render3d.NewSSGIPass(cx1, dev, render3d.DefaultSSGIOptions(64, 64))
	if err != nil {
		t.Fatalf("NewSSGIPass: %v", err)
	}
	liveTex, liveBuf := render3d.ResourceTotals()
	if liveTex <= baseTex || liveBuf <= baseBuf {
		t.Fatalf("expected SSGI to register tracked textures and buffers: before=(%d,%d) live=(%d,%d)", baseTex, baseBuf, liveTex, liveBuf)
	}
	if err := pass.Resize(96, 64); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pass.BeginFrame() // flushes retired 64x64 targets
	if err := pass.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != baseTex || afterBuf != baseBuf {
		t.Errorf("resource leak after Close: got (%d,%d), want baseline (%d,%d)", afterTex, afterBuf, baseTex, baseBuf)
	}
	cx1.Dispose()

	// 2. Scope disposal path (without calling Close).
	cx2 := testChildScope(root)
	_, err = render3d.NewSSGIPass(cx2, dev, render3d.DefaultSSGIOptions(64, 64))
	if err != nil {
		t.Fatalf("NewSSGIPass scope disposal: %v", err)
	}
	cx2.Dispose()
	dispTex, dispBuf := render3d.ResourceTotals()
	if dispTex != baseTex || dispBuf != baseBuf {
		t.Errorf("resource leak after scope disposal: got (%d,%d), want baseline (%d,%d)", dispTex, dispBuf, baseTex, baseBuf)
	}
}

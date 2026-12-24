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

func renderSSGICornerSceneWithProj(
	t *testing.T,
	cx *core.Scope,
	dev *gpu.Device,
	w, h uint32,
	wallColor [3]float32,
	reversedZ bool,
	infiniteFar bool,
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
			Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc | gpu.TextureCopyDst,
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
		farPlane := float32(30.0)
		if infiniteFar {
			farPlane = float32(math.Inf(1))
		}
		proj = math3d.PerspectiveReversedZO(math3d.DegToRad(58), aspect, 0.1, farPlane)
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
	writeMat(bufData, 0, vp)
	writeMat(bufData, 64, view)
	writeVec4(bufData, 128, [4]float32{0.05, 0.05, 0.05, 1.0})
	writeVec4(bufData, 144, [4]float32{0.8, 0.8, 0.8, 1.0})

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

func renderSSGICornerScene(
	t *testing.T,
	cx *core.Scope,
	dev *gpu.Device,
	w, h uint32,
	wallColor [3]float32,
	reversedZ bool,
	eye math3d.Vec3,
) *ssgiCornerScene {
	return renderSSGICornerSceneWithProj(t, cx, dev, w, h, wallColor, reversedZ, false, eye)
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

func ssgiAssertAllFinite(t *testing.T, label string, pixels [][4]float32) {
	t.Helper()
	for i, p := range pixels {
		for c := range 4 {
			if math.IsNaN(float64(p[c])) || math.IsInf(float64(p[c]), 0) {
				t.Fatalf("%s: pixel %d channel %d is non-finite (%v)", label, i, c, p[c])
			}
		}
	}
}

func TestSSGIOptionsValidationAndGuards(t *testing.T) {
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

	if _, err := render3d.NewSSGIPass(nil, nil, good); err == nil {
		t.Fatalf("NewSSGIPass with nil device succeeded, want error")
	}

	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	t.Cleanup(func() { sr.Close() })
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.NewSSGIPass(disposed, sr.Device(), render3d.DefaultSSGIOptions(32, 32)); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("NewSSGIPass with disposed scope: got %v, want ErrInvalidSSGI", err)
	}

	// Disposed scope must invalidate Output(), Resize(), and SetOptions().
	liveScope := testChildScope(root)
	scopedPass, err := render3d.NewSSGIPass(liveScope, sr.Device(), render3d.DefaultSSGIOptions(32, 32))
	if err != nil {
		t.Fatalf("NewSSGIPass(liveScope): %v", err)
	}
	// Invalid Resize must not mutate Width/Height.
	if err := scopedPass.Resize(0, 32); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("Resize(0, 32): got %v, want ErrInvalidSSGI", err)
	}
	if scopedPass.Width() != 32 || scopedPass.Height() != 32 {
		t.Fatalf("failed Resize mutated dimensions: %dx%d", scopedPass.Width(), scopedPass.Height())
	}
	// Changing OutputFormat via SetOptions fails without mutating Options.
	badFmtOpts := scopedPass.Options()
	badFmtOpts.OutputFormat = gpu.FormatRGBA8Unorm
	if err := scopedPass.SetOptions(badFmtOpts); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("SetOptions OutputFormat change: got %v, want ErrInvalidSSGI", err)
	}
	if scopedPass.Options().OutputFormat != gpu.FormatRGBA16Float {
		t.Fatalf("failed SetOptions mutated OutputFormat")
	}

	liveScope.Dispose()
	if scopedPass.Valid() {
		t.Fatalf("SSGIPass should report Valid()==false after owning scope disposal")
	}
	if scopedPass.Output() != nil {
		t.Fatalf("SSGIPass.Output() should return nil after owning scope disposal")
	}
	if err := scopedPass.Resize(64, 64); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("Resize on disposed scope: got %v, want ErrInvalidSSGI", err)
	}
	if err := scopedPass.SetOptions(render3d.DefaultSSGIOptions(32, 32)); !errors.Is(err, render3d.ErrInvalidSSGI) {
		t.Fatalf("SetOptions on disposed scope: got %v, want ErrInvalidSSGI", err)
	}

	// Nil scope succeeds and closes cleanly.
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
	if p.Valid() || p.Output() != nil {
		t.Fatalf("SSGIPass should be invalid with nil Output after Close")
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

	// Calling Composite BEFORE first Execute must use black GI fallback and leave sceneColor unmodified.
	preEnc := dev.BeginEncoder()
	if err := pass.Composite(preEnc, litScene.colorTex, litScene.albedoTx, compDst); err != nil {
		t.Fatalf("Composite before first Execute: %v", err)
	}
	dev.Submit(preEnc.Finish())
	pw, ph, prePx := ssgiReadRGBA16F(t, dev, compDst)
	preFloor := ssgiRegionMean(prePx, pw, ph, 15, 31, 26, 42)
	if !(math.Abs(float64(preFloor[0]-0.05)) <= 0.01) || !(math.Abs(float64(preFloor[2]-0.05)) <= 0.01) {
		t.Errorf("Composite before Execute should pass scene floor (0.05) unchanged, got %v", preFloor)
	}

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
	nearFloor := ssgiRegionMean(litOut, ow, oh, 15, 31, 26, 42)

	enc := dev.BeginEncoder()
	if err := pass.Composite(enc, litScene.colorTex, litScene.albedoTx, compDst); err != nil {
		t.Fatalf("Composite: %v", err)
	}
	dev.Submit(enc.Finish())
	cw, ch, compPx := ssgiReadRGBA16F(t, dev, compDst)
	compFloor := ssgiRegionMean(compPx, cw, ch, 15, 31, 26, 42)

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

	if !(nearFloor[0] >= 0.08) {
		t.Errorf("expected measurable warm red GI bounce on floor near red wall, got RGB=%v", nearFloor)
	}
	if !(nearFloor[0] > nearFloor[1]*2.0) || !(nearFloor[0] > nearFloor[2]*2.5) {
		t.Errorf("expected bounce light to preserve red hue (R >> G,B), got RGB=%v", nearFloor)
	}
	if !(nearFloor[0] > darkFloor[0]+0.06) {
		t.Errorf("expected lit red wall bounce (%v) to exceed unlit dark-wall control (%v)", nearFloor, darkFloor)
	}
	if !(compFloor[0] > 0.05+0.05) || !(compFloor[0] > compFloor[2]*1.5) {
		t.Errorf("expected composited floor to show red GI lift over base 0.05, got RGB=%v", compFloor)
	}
}

func TestSSGITemporalStabilizationHighIntensityAndNormalModes(t *testing.T) {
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
	if !(lateDelta <= earlyDelta*0.9+1e-4) {
		t.Errorf("expected temporal accumulation to stabilize: earlyDelta=%.5f, lateDelta=%.5f", earlyDelta, lateDelta)
	}

	// High Intensity (4.0) with BounceClamp=1.0 must never trigger clamp(low > high) UB or clip history below raw GI.
	hiOpts := opts
	hiOpts.Intensity = 4.0
	hiOpts.BounceClamp = 1.0
	if err := pass.SetOptions(hiOpts); err != nil {
		t.Fatalf("SetOptions high intensity: %v", err)
	}
	pass.ResetHistory()
	for range 3 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: redScene.colorTex,
			Depth:      redScene.depthTex,
			ViewMatrix: redScene.viewMat,
			ProjMatrix: redScene.projMat,
		}); err != nil {
			t.Fatalf("Execute high intensity: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	tw, th, hiPx := ssgiReadRGBA16F(t, dev, pass.Output())
	ssgiAssertAllFinite(t, "high intensity", hiPx)
	hiFloor := ssgiRegionMean(hiPx, tw, th, 10, 21, 17, 28)
	if !(hiFloor[0] >= 0.25) || !(hiFloor[0] > hiFloor[2]*2.0) {
		t.Errorf("expected strong finite red bounce at Intensity=4.0, BounceClamp=1.0, got RGB=%v", hiFloor)
	}

	// SetOptions changing Width from 64 to 65 while HalfResolution=true (same trace width 32)
	// must still reset history so stale pixels do not leak across the dimension change.
	oddOpts := opts
	oddOpts.Width = 65
	if err := pass.SetOptions(oddOpts); err != nil {
		t.Fatalf("SetOptions Width=65: %v", err)
	}
	if pass.TraceWidth() != 32 {
		t.Fatalf("expected TraceWidth 32 for 65 half-res, got %d", pass.TraceWidth())
	}
	// Restore back to 64 (resets history again) and verify blue scene takes over cleanly on frame 1.
	if err := pass.SetOptions(opts); err != nil {
		t.Fatalf("SetOptions restore Width=64: %v", err)
	}
	pass.BeginFrame()
	enc := dev.BeginEncoder()
	if err := pass.Execute(enc, render3d.SSGIInput{
		SceneColor: blueScene.colorTex,
		Depth:      blueScene.depthTex,
		ViewMatrix: blueScene.viewMat,
		ProjMatrix: blueScene.projMat,
	}); err != nil {
		t.Fatalf("Execute after half-res SetOptions reset: %v", err)
	}
	dev.Submit(enc.Finish())
	_, _, cutPx := ssgiReadRGBA16F(t, dev, pass.Output())
	cutFloor := ssgiRegionMean(cutPx, tw, th, 10, 21, 17, 28)
	if !(cutFloor[2] > cutFloor[0]*2.0) || !(cutFloor[2] >= 0.05) {
		t.Errorf("expected immediate blue bounce after SetOptions dimension change, got RGB=%v", cutFloor)
	}

	// Explicit world-space normal texture mode (SSGINormalWorld).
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
	if !(wnFloor[0] >= 0.06) || !(wnFloor[0] > wnFloor[2]*2.0) {
		t.Errorf("expected warm red bounce with world-space normal texture, got RGB=%v", wnFloor)
	}
}

func TestSSGIReversedZInfiniteSkyNaNScrubSameEncoderAndZeroAllocs(t *testing.T) {
	root := testNewRootScope(t)
	cx := testChildScope(root)
	defer cx.Dispose()

	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	eye := math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8}
	// Infinite reversed-Z (Far = +Inf) tests sky silhouette depth-normal reconstruction safety.
	revScene := renderSSGICornerSceneWithProj(t, cx, dev, w, h, [3]float32{3.5, 0.2, 0.08}, true, true, eye)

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

	// Run infinite reversed-Z with depth-reconstructed normals (Normal == nil) to exercise sky silhouettes.
	for range 3 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: revScene.colorTex,
			Depth:      revScene.depthTex,
			ViewMatrix: revScene.viewMat,
			ProjMatrix: revScene.projMat,
		}); err != nil {
			t.Fatalf("Execute infinite reversed-Z: %v", err)
		}
		dev.Submit(enc.Finish())
	}

	ow, oh, revOut := ssgiReadRGBA16F(t, dev, pass.Output())
	ssgiAssertAllFinite(t, "infinite reversed-Z", revOut)
	revFloor := ssgiRegionMean(revOut, ow, oh, 15, 31, 26, 42)
	t.Logf("SSGI infinite reversed-Z floor near red wall: %v", revFloor)
	if !(revFloor[0] >= 0.08) || !(revFloor[0] > revFloor[2]*2.0) {
		t.Errorf("expected strong warm red bounce in infinite reversed-Z, got RGB=%v", revFloor)
	}

	// Scrub NaN / +Inf pixels in HDR SceneColor so temporal history is never poisoned.
	nanTex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "ssgi.nan.scene",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture nanTex: %v", err)
	}
	nanData := make([]byte, w*h*8)
	for i := range w * h {
		off := i * 8
		if i%2 == 0 {
			// F16 NaN (0x7e00) and +Inf (0x7c00).
			binary.LittleEndian.PutUint16(nanData[off:], 0x7e00)
			binary.LittleEndian.PutUint16(nanData[off+2:], 0x7c00)
			binary.LittleEndian.PutUint16(nanData[off+4:], 0xfc00)
			binary.LittleEndian.PutUint16(nanData[off+6:], 0x3c00)
		} else {
			// Normal valid red (2.0 = 0x4000).
			binary.LittleEndian.PutUint16(nanData[off:], 0x4000)
			binary.LittleEndian.PutUint16(nanData[off+2:], 0x0000)
			binary.LittleEndian.PutUint16(nanData[off+4:], 0x0000)
			binary.LittleEndian.PutUint16(nanData[off+6:], 0x3c00)
		}
	}
	dev.WriteTextureMip(nanTex, 0, 0, nanData, w*8)
	for range 2 {
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		if err := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: nanTex,
			Depth:      revScene.depthTex,
			Normal:     revScene.viewNTex,
			ViewMatrix: revScene.viewMat,
			ProjMatrix: revScene.projMat,
		}); err != nil {
			t.Fatalf("Execute NaN scene: %v", err)
		}
		dev.Submit(enc.Finish())
	}
	_, _, nanOut := ssgiReadRGBA16F(t, dev, pass.Output())
	ssgiAssertAllFinite(t, "NaN/Inf scrubbed output", nanOut)

	// Same-encoder multi-call safety: two Execute + Composite calls in ONE encoder.
	compDst, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     "ssgi.alloc.dst",
		Width:     w,
		Height:    h,
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled | gpu.TextureCopySrc,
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
	pass.BeginFrame()
	multiEnc := dev.BeginEncoder()
	if err := pass.Execute(multiEnc, in); err != nil {
		t.Fatalf("same-encoder Execute #1: %v", err)
	}
	if err := pass.Composite(multiEnc, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
		t.Fatalf("same-encoder Composite #1: %v", err)
	}
	if err := pass.Execute(multiEnc, in); err != nil {
		t.Fatalf("same-encoder Execute #2: %v", err)
	}
	if err := pass.Composite(multiEnc, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
		t.Fatalf("same-encoder Composite #2: %v", err)
	}
	dev.Submit(multiEnc.Finish())

	// Steady-state allocation check across 30+ frames (past 128 uniform slots!) in a BeginEncoder-style
	// loop: verify ZERO GPU buffer/scope/bindgroup churn (ResourceSummary constant) and ZERO SSGIPass
	// heap allocations beyond NSGo v0.7.0 Device.WriteBuffer's single batched slices.Clone.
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

	probeBuf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: "ssgi.alloc.probe",
		Size:  512,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer probe: %v", err)
	}
	var probeBytes [512]byte
	wbAllocs := testing.AllocsPerRun(10, func() {
		dev.WriteBuffer(probeBuf, 0, probeBytes[:])
	})

	var noopRec ssgiNoopRecorder
	summaryBefore := render3d.ResourceSummary()
	allocs := testing.AllocsPerRun(35, func() {
		pass.BeginFrame()
		if err := pass.Execute(&noopRec, in); err != nil {
			t.Fatalf("Execute alloc check: %v", err)
		}
		if err := pass.Composite(&noopRec, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
			t.Fatalf("Composite alloc check: %v", err)
		}
	})
	summaryAfter := render3d.ResourceSummary()
	if summaryAfter != summaryBefore {
		t.Errorf("steady-state 35-frame loop churned GPU resources: before=%+v after=%+v", summaryBefore, summaryAfter)
	}
	// Execute flushes its uniform batch in 1 WriteBuffer; Composite skips WriteBuffer when unchanged.
	if !(allocs <= wbAllocs) {
		t.Errorf("steady-state SSGIPass Execute+Composite allocated %.1f allocs/frame (Device.WriteBuffer baseline=%.1f), want <= %.1f", allocs, wbAllocs, wbAllocs)
	}

	// Steady-state Composite alone must allocate strictly 0.
	compAllocs := testing.AllocsPerRun(35, func() {
		pass.BeginFrame()
		if err := pass.Composite(&noopRec, revScene.colorTex, revScene.albedoTx, compDst); err != nil {
			t.Fatalf("Composite-only alloc check: %v", err)
		}
	})
	if !(compAllocs <= 0) {
		t.Errorf("steady-state SSGIPass.Composite allocated %.1f allocs/frame, want 0", compAllocs)
	}

	// Same-encoder Execute -> Resize -> Execute (old targets retired, never closed mid-encoder).
	const w2, h2 = 36, 32
	scene2 := renderSSGICornerScene(t, cx, dev, w2, h2, [3]float32{3.5, 0.2, 0.08}, true, eye)
	pass.BeginFrame()
	resEnc := dev.BeginEncoder()
	if err := pass.Execute(resEnc, in); err != nil {
		t.Fatalf("Execute before mid-encoder Resize: %v", err)
	}
	if err := pass.Resize(w2, h2); err != nil {
		t.Fatalf("Resize(%d,%d): %v", w2, h2, err)
	}
	if err := pass.Execute(resEnc, render3d.SSGIInput{
		SceneColor: scene2.colorTex,
		Depth:      scene2.depthTex,
		ViewMatrix: scene2.viewMat,
		ProjMatrix: scene2.projMat,
	}); err != nil {
		t.Fatalf("Execute after mid-encoder Resize: %v", err)
	}
	dev.Submit(resEnc.Finish())
	pass.BeginFrame() // flushes retired 48x48 targets cleanly after submission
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

	base := render3d.ResourceSummary()

	// 1. Explicit Close() path including Resize + lazy Composite pipeline + BeginFrame retirement flush.
	cx1 := testChildScope(root)
	pass, err := render3d.NewSSGIPass(cx1, dev, render3d.DefaultSSGIOptions(32, 32))
	if err != nil {
		t.Fatalf("NewSSGIPass: %v", err)
	}
	live := render3d.ResourceSummary()
	if live.TextureCount <= base.TextureCount || live.BufferCount <= base.BufferCount || live.PipelineCount <= base.PipelineCount {
		t.Fatalf("expected SSGI to track textures, buffers, and pipelines: base=%+v live=%+v", base, live)
	}

	// Trigger lazy composite pipeline creation and verify it is tracked too.
	srcTex, err := dev.CreateTexture(cx1, gpu.TextureDesc{
		Label: "ssgi.res.src", Width: 32, Height: 32, MipLevels: 1,
		Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture src: %v", err)
	}
	dstTex, err := dev.CreateTexture(cx1, gpu.TextureDesc{
		Label: "ssgi.res.dst", Width: 32, Height: 32, MipLevels: 1,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture dst: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := pass.Composite(enc, srcTex, nil, dstTex); err != nil {
		t.Fatalf("Composite: %v", err)
	}
	dev.Submit(enc.Finish())
	withComp := render3d.ResourceSummary()
	if withComp.PipelineCount != live.PipelineCount+1 {
		t.Fatalf("expected lazy composite pipeline to increment PipelineCount by 1: before=%d after=%d", live.PipelineCount, withComp.PipelineCount)
	}

	if err := pass.Resize(48, 32); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	pass.BeginFrame()
	if err := pass.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	afterClose := render3d.ResourceSummary()
	if afterClose != base {
		t.Errorf("resource leak after Close: got %+v, want baseline %+v", afterClose, base)
	}
	cx1.Dispose()

	// 2. Scope disposal path (without calling Close).
	cx2 := testChildScope(root)
	p2, err := render3d.NewSSGIPass(cx2, dev, render3d.DefaultSSGIOptions(32, 32))
	if err != nil {
		t.Fatalf("NewSSGIPass scope disposal: %v", err)
	}
	enc2 := dev.BeginEncoder()
	_ = p2.Composite(enc2, srcTex, nil, dstTex)
	dev.Submit(enc2.Finish())
	cx2.Dispose()
	afterDisp := render3d.ResourceSummary()
	if afterDisp != base {
		t.Errorf("resource leak after scope disposal: got %+v, want baseline %+v", afterDisp, base)
	}
}

func TestSSGIEffectRerunScopeIsolation(t *testing.T) {
	root := testNewRootScope(t)
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	outer := testChildScope(root)
	defer outer.Dispose()
	sceneA := renderSSGICornerScene(t, outer, dev, 32, 32, [3]float32{2.5, 0.2, 0.1}, false, math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8})
	sceneB := renderSSGICornerScene(t, outer, dev, 24, 24, [3]float32{2.5, 0.2, 0.1}, false, math3d.Vec3{X: 0.4, Y: 1.4, Z: 2.8})

	base := render3d.ResourceSummary()
	pass, err := render3d.NewSSGIPass(outer, dev, render3d.DefaultSSGIOptions(32, 32))
	if err != nil {
		t.Fatalf("NewSSGIPass: %v", err)
	}

	tick := core.NewSignal(root, 0)
	runs := 0
	stop := root.Effect(func() {
		v := tick.Get()
		runs++
		if v == 0 {
			return
		}
		pass.BeginFrame()
		enc := dev.BeginEncoder()
		sc := sceneA
		if v == 2 {
			if rerr := pass.Resize(24, 24); rerr != nil {
				t.Errorf("Resize inside Effect: %v", rerr)
				return
			}
			sc = sceneB
		} else if pass.Width() != 32 {
			if rerr := pass.Resize(32, 32); rerr != nil {
				t.Errorf("Resize back inside Effect: %v", rerr)
				return
			}
		}
		if eerr := pass.Execute(enc, render3d.SSGIInput{
			SceneColor: sc.colorTex,
			Depth:      sc.depthTex,
			Normal:     sc.viewNTex,
			ViewMatrix: sc.viewMat,
			ProjMatrix: sc.projMat,
		}); eerr != nil {
			t.Errorf("Execute inside Effect tick %d: %v", v, eerr)
		}
		dev.Submit(enc.Finish())
	})

	tick.Set(1)
	tick.Set(2)
	tick.Set(0) // Disposes tick 2's Effect scope without touching pass.
	stop()

	if runs < 4 {
		t.Fatalf("expected >= 4 effect runs, got %d", runs)
	}
	if !pass.Valid() || pass.Output() == nil {
		t.Fatalf("SSGIPass resources were destroyed by Effect re-run")
	}
	pass.BeginFrame()
	if err := pass.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := render3d.ResourceSummary(); got != base {
		t.Errorf("resource leak after Effect re-runs + Close: got %+v, want %+v", got, base)
	}
}

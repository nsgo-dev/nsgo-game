package render3d_test

import (
	"encoding/binary"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// temporalSolidWGSL renders a render3d.Mesh with a single MVP matrix and uniform color.
const temporalSolidWGSL = `
struct DrawUni {
	mvp: mat4x4<f32>,
	color: vec4<f32>,
}

@group(0) @binding(0) var<uniform> u: DrawUni;

struct VIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	out.pos = u.mvp * vec4<f32>(in.pos, 1.0);
	out.color = u.color;
	return out;
}

@fragment
fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

type temporalNoopRecorder struct {
	pass gpu.RenderPass
}

func (r *temporalNoopRecorder) BeginRenderPass(gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

func temporalQuadMesh(x0, y0, x1, y1, z float32) render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x0, Y: y0, Z: z},
			{X: x1, Y: y0, Z: z},
			{X: x1, Y: y1, Z: z},
			{X: x0, Y: y1, Z: z},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func temporalRotatedQuadMesh(angleRad float64, z float32) render3d.Mesh {
	c := float32(math.Cos(angleRad))
	s := float32(math.Sin(angleRad))
	rot := func(x, y float32) math3d.Vec3 {
		return math3d.Vec3{X: x*c - y*s, Y: x*s + y*c, Z: z}
	}
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			rot(0, -3),
			rot(3, -3),
			rot(3, 3),
			rot(0, 3),
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs:     []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func readTextureRGBA16F(t *testing.T, dev *gpu.Device, sr *gpu.SoftwareRenderer, tex *gpu.Texture) [][4]float32 {
	t.Helper()
	td := tex.Desc()
	var (
		raw     []byte
		readErr error
	)
	dev.ReadTexture(tex, gpu.TextureRegion{Width: td.Width, Height: td.Height}, func(b []byte, err error) {
		raw, readErr = append([]byte(nil), b...), err
	})
	sr.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture(RGBA16F): %v", readErr)
	}
	n := int(td.Width * td.Height)
	if len(raw) < n*8 {
		t.Fatalf("ReadTexture(RGBA16F) len=%d, want >= %d", len(raw), n*8)
	}
	out := make([][4]float32, n)
	for i := range n {
		for c := range 4 {
			out[i][c] = render3d.HalfToFloat32(binary.LittleEndian.Uint16(raw[i*8+c*2:]))
		}
	}
	return out
}

func readTextureRGBA8(t *testing.T, dev *gpu.Device, sr *gpu.SoftwareRenderer, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	td := tex.Desc()
	var (
		raw     []byte
		readErr error
	)
	dev.ReadTexture(tex, gpu.TextureRegion{Width: td.Width, Height: td.Height}, func(b []byte, err error) {
		raw, readErr = append([]byte(nil), b...), err
	})
	sr.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture(RGBA8): %v", readErr)
	}
	img := image.NewRGBA(image.Rect(0, 0, int(td.Width), int(td.Height)))
	copy(img.Pix, raw)
	return img
}

type temporalDrawHelper struct {
	dev    *gpu.Device
	layout *gpu.BindGroupLayout
	pipe   *gpu.Pipeline
	uBuf   *gpu.Buffer
	bg     *gpu.BindGroup
	align  uint64
	cursor int
	cap    int
}

func newTemporalDrawHelper(t *testing.T, dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat, reversedZ bool) *temporalDrawHelper {
	t.Helper()
	mod, err := gpu.CompileWGSL(temporalSolidWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL(temporalSolidWGSL): %v", err)
	}
	layout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "temporal.test.layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform, HasDynamicOffset: true},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	cmp := gpu.CompareLessEqual
	if reversedZ {
		cmp = gpu.CompareGreaterEqual
	}
	var ds *gpu.DepthStencilState
	if depthFmt != gpu.FormatUndefined {
		ds = &gpu.DepthStencilState{Format: depthFmt, DepthWrite: true, DepthCompare: cmp}
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "temporal.test.pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil:  ds,
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	capSlots := 64
	uBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "temporal.test.ubuf",
		Size:  uint64(capSlots) * align,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	bg, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:  "temporal.test.bg",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: uBuf, Size: 80},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	return &temporalDrawHelper{dev: dev, layout: layout, pipe: pipe, uBuf: uBuf, bg: bg, align: align, cap: capSlots}
}

func (h *temporalDrawHelper) reset() { h.cursor = 0 }

func (h *temporalDrawHelper) draw(pass *gpu.RenderPass, mesh *render3d.GPUMesh, mvp math3d.Mat4, col [4]float32) {
	if h.cursor >= h.cap {
		h.cursor = 0
	}
	off := uint32(uint64(h.cursor) * h.align)
	h.cursor++
	var data [80]byte
	for i, f := range mvp {
		binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(f))
	}
	for i, f := range col {
		binary.LittleEndian.PutUint32(data[64+i*4:], math.Float32bits(f))
	}
	h.dev.WriteBuffer(h.uBuf, uint64(off), data[:])
	pass.SetPipeline(h.pipe)
	pass.SetBindGroup(0, h.bg, off)
	pass.SetVertexBuffer(0, mesh.VertexBuffer(), 0)
	pass.SetIndexBuffer(mesh.IndexBuffer(), mesh.IndexFormat(), 0)
	pass.DrawIndexed(mesh.IndexCount(), 0, 0)
}

func (h *temporalDrawHelper) close() {
	if h.bg != nil {
		_ = h.bg.Close()
	}
	if h.uBuf != nil {
		_ = h.uBuf.Close()
	}
	if h.pipe != nil {
		_ = h.pipe.Close()
	}
	if h.layout != nil {
		_ = h.layout.Close()
	}
}

// ============================================================================
// 1. AAMode AATAA & HaltonJitter
// ============================================================================

func TestAAModeTAAAndHaltonJitter(t *testing.T) {
	if got := render3d.AATAA.String(); got != "taa" {
		t.Fatalf("AATAA.String() = %q, want taa", got)
	}
	mode, ok := render3d.ParseAAMode("TAA")
	if !ok || mode != render3d.AATAA {
		t.Fatalf("ParseAAMode(TAA) = (%v, %v), want (AATAA, true)", mode, ok)
	}
	if err := render3d.AATAA.Validate(); err != nil {
		t.Fatalf("AATAA.Validate(): %v", err)
	}
	if render3d.AATAA.SampleCount() != 1 || render3d.AATAA.IsMSAA() || render3d.AATAA.UsesFXAA() || render3d.AATAA.UsesSMAA() || !render3d.AATAA.UsesTAA() {
		t.Fatalf("unexpected AATAA predicates: samples=%d msaa=%v fxaa=%v smaa=%v taa=%v",
			render3d.AATAA.SampleCount(), render3d.AATAA.IsMSAA(), render3d.AATAA.UsesFXAA(), render3d.AATAA.UsesSMAA(), render3d.AATAA.UsesTAA())
	}

	var pts [16][2]float32
	for i := range uint64(16) {
		dx, dy := render3d.HaltonJitter(i)
		if !(dx >= -0.5) || !(dx <= 0.5) || !(dy >= -0.5) || !(dy <= 0.5) {
			t.Fatalf("HaltonJitter(%d) = (%v, %v) outside [-0.5, 0.5]", i, dx, dy)
		}
		if i == 0 && dx == 0 && dy == 0 {
			t.Fatalf("HaltonJitter(0) = (0, 0), expected 1-based non-corner offset")
		}
		pts[i] = [2]float32{dx, dy}
		for j := range i {
			if pts[j] == pts[i] {
				t.Fatalf("HaltonJitter(%d) duplicates phase %d: %v", i, j, pts[i])
			}
		}
	}
	dx0, dy0 := render3d.HaltonJitter(0)
	dx16, dy16 := render3d.HaltonJitter(16)
	if dx0 != dx16 || dy0 != dy16 {
		t.Fatalf("HaltonJitter(16) = (%v,%v) != HaltonJitter(0) = (%v,%v)", dx16, dy16, dx0, dy0)
	}
}

// ============================================================================
// 2. VelocityPass: Per-Object (Float16 & RGBA8 Fallback) + Camera Depth Reproj
// ============================================================================

func TestVelocityPassPerObjectFloat16AndRGBA8(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	// Orthographic camera covering X in [-2, 2], Y in [-2, 2] so deltaX=+0.4 => deltaUV.x = +0.1!
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 20)
	quad, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.4, -0.4, 0.4, 0.4, 0), render3d.MeshUpload{Label: "vel.quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer quad.Close()

	// Moving box on the right half: moved +0.4 in X (+0.1 UV) and -0.4 in Y (+0.1 UV in top-left coords).
	movingPrev := math3d.Translate(math3d.Vec3{X: 0.4, Y: 0.4, Z: 0})
	movingCurr := math3d.Translate(math3d.Vec3{X: 0.8, Y: 0.0, Z: 0})
	// Stationary box on the left half: delta = 0.
	staticModel := math3d.Translate(math3d.Vec3{X: -1.0, Y: 0.0, Z: 0})

	for _, tc := range []struct {
		name string
		fmt  gpu.TextureFormat
		tol  float32
	}{
		{"RGBA16Float", gpu.FormatRGBA16Float, 0.005},
		{"RGBA8Unorm", gpu.FormatRGBA8Unorm, 0.015},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
				Label:  "test.vel." + tc.name,
				Width:  w,
				Height: h,
				Format: tc.fmt,
			})
			if err != nil {
				t.Fatalf("NewVelocityPass: %v", err)
			}
			defer vp.Close()

			if vp.Format() != tc.fmt {
				t.Fatalf("Format() = %v, want %v", vp.Format(), tc.fmt)
			}
			if vp.Encoded() != (tc.fmt == gpu.FormatRGBA8Unorm) {
				t.Fatalf("Encoded() = %v, want %v", vp.Encoded(), tc.fmt == gpu.FormatRGBA8Unorm)
			}

			vp.BeginFrame()
			if err := vp.UpdateCamera(cam); err != nil {
				t.Fatalf("UpdateCamera: %v", err)
			}

			enc := dev.BeginEncoder()
			err = vp.RecordObjects(dev, enc, []render3d.VelocityObjectDraw{
				{Mesh: quad, CurrModel: movingCurr, PrevModel: movingPrev},
				{Mesh: quad, CurrModel: staticModel, PrevModel: staticModel},
			})
			if err != nil {
				t.Fatalf("RecordObjects: %v", err)
			}
			dev.Submit(enc.Finish())
			sr.WaitIdle()

			// Sample center of stationary box: x=-1.0 => ndc=-0.5 => u=0.25 => px=16, py=32.
			// Sample center of moving box: x=+0.8 => ndc=+0.4 => u=0.70 => px=45, py=32.
			// Sample background sky: px=2, py=2.
			sampleVel := func(x, y int) (float32, float32) {
				if tc.fmt == gpu.FormatRGBA16Float {
					px := readTextureRGBA16F(t, dev, sr, vp.Texture())[y*w+x]
					return px[0], px[1]
				}
				c := readTextureRGBA8(t, dev, sr, vp.Texture()).RGBAAt(x, y)
				return render3d.DecodeVelocityRGBA8(c.R, c.G)
			}

			mvx, mvy := sampleVel(45, 32)
			if !(math.Abs(float64(mvx-0.1)) <= float64(tc.tol)) || !(math.Abs(float64(mvy-0.1)) <= float64(tc.tol)) {
				t.Errorf("moving box velocity = (%v, %v), want (+0.1, +0.1) ± %v", mvx, mvy, tc.tol)
			}
			svx, svy := sampleVel(16, 32)
			if !(math.Abs(float64(svx)) <= 1e-4) || !(math.Abs(float64(svy)) <= 1e-4) {
				t.Errorf("stationary box velocity = (%v, %v), want (0, 0)", svx, svy)
			}
			bvx, bvy := sampleVel(2, 2)
			if !(math.Abs(float64(bvx)) <= 1e-4) || !(math.Abs(float64(bvy)) <= 1e-4) {
				t.Errorf("background velocity = (%v, %v), want (0, 0)", bvx, bvy)
			}
		})
	}
}

func TestVelocityPassCameraDepthReprojectionAllProjections(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	// World-space wall at z = 0 spanning [-1.2, 1.2] x [-1.2, 1.2], leaving sky visible around border.
	wall, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-1.2, -1.2, 1.2, 1.2, 0), render3d.MeshUpload{Label: "camvel.wall"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer wall.Close()

	type projCase struct {
		name      string
		makeCam   func(pos math3d.Vec3) *scene3d.Camera
		reversedZ bool
	}
	cases := []projCase{
		{
			name: "StandardZ",
			makeCam: func(pos math3d.Vec3) *scene3d.Camera {
				return scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(60), 1, 0.1, 100)
			},
		},
		{
			name: "FiniteReversedZ",
			makeCam: func(pos math3d.Vec3) *scene3d.Camera {
				c := scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(60), 1, 0.1, 100)
				c.Projection.ReversedZ = true
				return c
			},
			reversedZ: true,
		},
		{
			name: "InfiniteReversedZ",
			makeCam: func(pos math3d.Vec3) *scene3d.Camera {
				c := scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(60), 1, 0.1, float32(math.Inf(1)))
				c.Projection.ReversedZ = true
				return c
			},
			reversedZ: true,
		},
		{
			name: "OrthoNegativeNear",
			makeCam: func(pos math3d.Vec3) *scene3d.Camera {
				return scene3d.NewOrthographicCamera(pos, 6, 1, -10, 20)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
				Label:       "camvel.scene." + tc.name,
				Width:       w,
				Height:      h,
				ColorFormat: gpu.FormatRGBA8Unorm,
				DepthFormat: gpu.FormatDepth32Float,
			})
			if err != nil {
				t.Fatalf("CreateRenderTarget: %v", err)
			}
			defer sceneRT.Close()

			drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, tc.reversedZ)
			defer drawHelper.close()

			vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
				Label:     "camvel." + tc.name,
				Width:     w,
				Height:    h,
				Format:    gpu.FormatRGBA16Float,
				ReversedZ: tc.reversedZ,
			})
			if err != nil {
				t.Fatalf("NewVelocityPass: %v", err)
			}
			defer vp.Close()

			camPrev := tc.makeCam(math3d.Vec3{X: 0, Y: 0, Z: 5})
			// Move camera right (+X = +0.5): world points shift LEFT in screen space (vel.x < 0).
			camCurr := tc.makeCam(math3d.Vec3{X: 0.5, Y: 0, Z: 5})

			if err := vp.UpdateCamera(camPrev); err != nil {
				t.Fatalf("UpdateCamera(prev): %v", err)
			}
			vp.BeginFrame()
			if err := vp.UpdateCamera(camCurr); err != nil {
				t.Fatalf("UpdateCamera(curr): %v", err)
			}

			clearD := float32(1.0)
			if tc.reversedZ {
				clearD = 0.0
			}
			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
				DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: clearD},
			})
			drawHelper.draw(pass, wall, camCurr.FullViewProj(), [4]float32{1, 1, 1, 1})
			pass.End()

			if err := vp.ComputeCameraVelocity(dev, enc, sceneRT.Depth, nil); err != nil {
				t.Fatalf("ComputeCameraVelocity: %v", err)
			}
			dev.Submit(enc.Finish())
			sr.WaitIdle()

			// Compute exact analytical velocity at the center pixel (world point on wall z=0).
			pixels := readTextureRGBA16F(t, dev, sr, vp.Texture())
			center := pixels[(h/2)*w+(w/2)]

			// World point (0.5, 0, 0) projects directly to center of camCurr (at x=0.5, z=5).
			prevVP := camPrev.FullViewProj()
			pPrevClip := prevVP.MulVec4(math3d.Vec4{X: 0.5, Y: 0, Z: 0, W: 1})
			pPrevNDCX := pPrevClip.X / pPrevClip.W
			expectedVelX := 0.5 - (pPrevNDCX*0.5 + 0.5)

			if !(math.Abs(float64(center[0]-expectedVelX)) <= 0.015) {
				t.Errorf("%s: center vel.x = %v, want %v (vel=%v)", tc.name, center[0], expectedVelX, center)
			}
			if !(math.Abs(float64(center[1])) <= 0.01) {
				t.Errorf("%s: center vel.y = %v, want 0", tc.name, center[1])
			}

			// Pure camera translation: sky pixel at corner (2, 2) must have ~0 velocity (no NaN, no far-plane parallax)!
			sky := pixels[2*w+2]
			if math.IsNaN(float64(sky[0])) || math.IsNaN(float64(sky[1])) || !(math.Abs(float64(sky[0])) <= 0.01) || !(math.Abs(float64(sky[1])) <= 0.01) {
				t.Errorf("%s: sky velocity under pure translation = (%v, %v), want (~0, ~0)", tc.name, sky[0], sky[1])
			}

			// Also verify InfiniteReversedZ sky rotation yields non-zero finite velocity under yaw.
			if tc.name == "InfiniteReversedZ" {
				camYaw := tc.makeCam(math3d.Vec3{X: 0.5, Y: 0, Z: 5})
				camYaw.Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), math3d.DegToRad(8))
				vp.BeginFrame()
				if err := vp.UpdateCamera(camYaw); err != nil {
					t.Fatalf("UpdateCamera(yaw): %v", err)
				}
				enc2 := dev.BeginEncoder()
				if err := vp.ComputeCameraVelocity(dev, enc2, sceneRT.Depth, nil); err != nil {
					t.Fatalf("ComputeCameraVelocity(yaw): %v", err)
				}
				dev.Submit(enc2.Finish())
				sr.WaitIdle()
				skyRot := readTextureRGBA16F(t, dev, sr, vp.Texture())[2*w+2]
				if math.IsNaN(float64(skyRot[0])) || !(math.Abs(float64(skyRot[0])) >= 0.02) {
					t.Errorf("InfiniteReversedZ rotated sky vel.x = %v, want significant finite rotation velocity", skyRot[0])
				}
			}
		})
	}
}

// ============================================================================
// 3. TAAPass: Diagonal Edge Anti-Aliasing, Disocclusion Ghost-Free, HDR & sRGB
// ============================================================================

func TestTAAPassDiagonalEdgeReducesAliasing(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "taa.diag.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(scene): %v", err)
	}
	defer sceneRT.Close()

	outRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "taa.diag.out",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(out): %v", err)
	}
	defer outRT.Close()

	// Rotated high-contrast bright diagonal edge over dark background.
	edgeMesh, err := render3d.UploadMesh(nil, dev, temporalRotatedQuadMesh(0.35, 0), render3d.MeshUpload{Label: "taa.edge"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer edgeMesh.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label:        "test.taa.diag",
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.DefaultTAAConfig(),
	})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	defer taa.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 20)

	var firstImg, finalImg *image.RGBA
	for frame := range uint64(10) {
		taa.BeginFrame()
		taa.ApplyJitter(cam, frame)
		if err := taa.ApplyCamera(cam); err != nil {
			t.Fatalf("ApplyCamera(%d): %v", frame, err)
		}

		enc := dev.BeginEncoder()
		drawHelper.reset()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore,
				ClearColor: core.RGB(0x101018),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0,
			},
		})
		drawHelper.draw(pass, edgeMesh, cam.ViewProj(), [4]float32{0.95, 0.95, 0.95, 1.0})
		pass.End()

		if err := taa.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, nil, outRT.Color); err != nil {
			t.Fatalf("TAAPass.Apply(%d): %v", frame, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if frame == 0 {
			firstImg = readTextureRGBA8(t, dev, sr, outRT.Color)
		}
		if frame == 9 {
			finalImg = readTextureRGBA8(t, dev, sr, outRT.Color)
		}
	}

	// Count intermediate anti-aliased edge pixels (neither pure dark bg nor pure white fg).
	countMid := func(img *image.RGBA) int {
		n := 0
		for y := 4; y < h-4; y++ {
			for x := 4; x < w-4; x++ {
				r := img.RGBAAt(x, y).R
				if r > 35 && r < 220 {
					n++
				}
			}
		}
		return n
	}

	firstMid := countMid(firstImg)
	finalMid := countMid(finalImg)
	if firstMid != 0 {
		t.Errorf("frame 0 single-sampled edge had %d mid pixels, want 0 (aliased binary step)", firstMid)
	}
	if finalMid < 25 {
		t.Errorf("frame 9 TAA had only %d smooth sub-pixel transition pixels along diagonal edge, want >= 25", finalMid)
	}
	// Flat foreground interior far from the edge must stay solid bright.
	if r := finalImg.RGBAAt(w-6, h/2).R; r < 235 {
		t.Errorf("TAA dimmed flat bright interior: R=%d, want >= 235", r)
	}
	// Flat background far from the edge must stay dark.
	if r := finalImg.RGBAAt(4, h/2).R; r > 25 {
		t.Errorf("TAA brightened flat dark background: R=%d, want <= 25", r)
	}
}

func TestTAAPassMovingObjectDisocclusionZeroGhosting(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "taa.move.scene",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(scene): %v", err)
	}
	defer sceneRT.Close()

	outRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "taa.move.out",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(out): %v", err)
	}
	defer outRT.Close()

	bgMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-2, -2, 2, 2, -2), render3d.MeshUpload{Label: "taa.bg"})
	if err != nil {
		t.Fatalf("UploadMesh(bg): %v", err)
	}
	defer bgMesh.Close()

	boxMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.25, -0.25, 0.25, 0.25, 0), render3d.MeshUpload{Label: "taa.box"})
	if err != nil {
		t.Fatalf("UploadMesh(box): %v", err)
	}
	defer boxMesh.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA16Float, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
		Label:  "taa.move.vel",
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("NewVelocityPass: %v", err)
	}
	defer vp.Close()

	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label:        "taa.move.pass",
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.DefaultTAAConfig(),
	})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	defer taa.Close()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 20)

	// Frames 0..4: bright red box sits at X = -0.5 so history strongly accumulates red there.
	// Frame 5: box jumps suddenly to X = +0.8, uncovering dark background at X = -0.5 (px=24, py=32).
	prevModel := math3d.Translate(math3d.Vec3{X: -0.5})
	for frame := range uint64(6) {
		currX := float32(-0.5)
		if frame == 5 {
			currX = 0.8
		}
		currModel := math3d.Translate(math3d.Vec3{X: currX})

		vp.BeginFrame()
		taa.BeginFrame()
		if err := vp.UpdateCamera(cam); err != nil {
			t.Fatalf("vp.UpdateCamera: %v", err)
		}
		if err := taa.ApplyCamera(cam); err != nil {
			t.Fatalf("taa.ApplyCamera: %v", err)
		}

		enc := dev.BeginEncoder()
		drawHelper.reset()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore,
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0,
			},
		})
		drawHelper.draw(pass, bgMesh, cam.ViewProj(), [4]float32{0.05, 0.05, 0.08, 1.0})
		drawHelper.draw(pass, boxMesh, cam.ViewProj().Mul(currModel), [4]float32{1.0, 0.1, 0.1, 1.0})
		pass.End()

		if err := vp.RecordObjects(dev, enc, []render3d.VelocityObjectDraw{
			{Mesh: bgMesh, CurrModel: math3d.Mat4Identity(), PrevModel: math3d.Mat4Identity()},
			{Mesh: boxMesh, CurrModel: currModel, PrevModel: prevModel},
		}); err != nil {
			t.Fatalf("vp.RecordObjects: %v", err)
		}

		if err := taa.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, vp.Texture(), outRT.Color); err != nil {
			t.Fatalf("taa.Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		prevModel = currModel
	}

	img := readTextureRGBA8(t, dev, sr, outRT.Color)
	// Newly uncovered pixel at X=-0.5 => u=0.375 => px=24, py=32 MUST be dark background (zero red ghosting!).
	uncovered := img.RGBAAt(24, 32)
	if uncovered.R > 20 {
		t.Errorf("disoccluded background pixel at (24,32) has ghosting red channel: %+v (want R <= 20)", uncovered)
	}
	// New box position at X=+0.8 => u=0.70 => px=45, py=32 must be bright red.
	newBox := img.RGBAAt(45, 32)
	if newBox.R < 235 {
		t.Errorf("moved box pixel at (45,32) = %+v, want bright red (R >= 235)", newBox)
	}
}

func TestTAAPassHDRAndSRGBNoDoubleGamma(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	// 1. HDR RGBA16Float preservation (radiance > 1.0 must NOT be clamped).
	hdrSrc, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "taa.hdr.src", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(hdrSrc): %v", err)
	}
	defer hdrSrc.Close()
	hdrBytes := make([]byte, w*h*8)
	for i := range w * h {
		binary.LittleEndian.PutUint16(hdrBytes[i*8+0:], float32ToHalf(3.5))
		binary.LittleEndian.PutUint16(hdrBytes[i*8+2:], float32ToHalf(1.5))
		binary.LittleEndian.PutUint16(hdrBytes[i*8+4:], float32ToHalf(0.25))
		binary.LittleEndian.PutUint16(hdrBytes[i*8+6:], float32ToHalf(1.0))
	}
	dev.WriteTextureMip(hdrSrc, 0, 0, hdrBytes, w*8)

	hdrDst, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "taa.hdr.dst", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(hdrDst): %v", err)
	}
	defer hdrDst.Close()

	cfg := render3d.DefaultTAAConfig()
	cfg.Sharpness = 0.4
	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label: "taa.hdr", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, TargetFormat: gpu.FormatRGBA16Float, Config: cfg,
	})
	if err != nil {
		t.Fatalf("NewTAAPass(hdr): %v", err)
	}
	defer taa.Close()

	for range 3 {
		taa.BeginFrame()
		enc := dev.BeginEncoder()
		if err := taa.Apply(dev, enc, hdrSrc, nil, nil, hdrDst.Color); err != nil {
			t.Fatalf("TAAPass.Apply(hdr): %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}
	px := readTextureRGBA16F(t, dev, sr, hdrDst.Color)[(h/2)*w+(w/2)]
	if !(math.Abs(float64(px[0]-3.5)) <= 0.1) || !(math.Abs(float64(px[1]-1.5)) <= 0.1) {
		t.Errorf("HDR TAA output = %v, want (~3.5, ~1.5, ~0.25, 1.0) without clamping", px)
	}

	// 2. Hardware sRGB target (RGBA8UnormSRGB) must NOT double-gamma an RGBA8Unorm source (byte 128 stays ~128!).
	ldrSrc, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "taa.ldr.src", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(ldrSrc): %v", err)
	}
	defer ldrSrc.Close()
	ldrBytes := make([]byte, w*h*4)
	for i := range w * h {
		ldrBytes[i*4+0], ldrBytes[i*4+1], ldrBytes[i*4+2], ldrBytes[i*4+3] = 128, 128, 128, 255
	}
	dev.WriteTextureMip(ldrSrc, 0, 0, ldrBytes, w*4)

	srgbDst, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "taa.srgb.dst", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8UnormSRGB,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(srgbDst): %v", err)
	}
	defer srgbDst.Close()

	taa.ResetHistory()
	for range 2 {
		taa.BeginFrame()
		enc := dev.BeginEncoder()
		if err := taa.Apply(dev, enc, ldrSrc, nil, nil, srgbDst.Color); err != nil {
			t.Fatalf("TAAPass.Apply(sRGB): %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}
	srgbPx := readTextureRGBA8(t, dev, sr, srgbDst.Color).RGBAAt(w/2, h/2)
	if !(math.Abs(float64(int(srgbPx.R)-128)) <= 3) {
		t.Errorf("sRGB target byte = %d, want 128 ± 3 (double-gamma would produce ~186)", srgbPx.R)
	}
}

// ============================================================================
// 4. MotionBlurPass: Camera Motion, Dynamic Object + Stationary FG, Camera.MotionBlur
// ============================================================================

func TestMotionBlurPassDynamicObjectStationaryForegroundAndCameraToggle(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "mb.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(scene): %v", err)
	}
	defer sceneRT.Close()

	outRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "mb.out", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(out): %v", err)
	}
	defer outRT.Close()

	// Narrow vertical moving stripe in background (z = -1, white, moving +10 px in X)
	// and narrow stationary bright-green foreground post (z = +1, velocity = 0) nearby!
	stripeMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.1, -1.8, 0.1, 1.8, -1.0), render3d.MeshUpload{Label: "mb.stripe"})
	if err != nil {
		t.Fatalf("UploadMesh(stripe): %v", err)
	}
	defer stripeMesh.Close()
	fgMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.12, -1.8, 0.12, 1.8, 1.0), render3d.MeshUpload{Label: "mb.fg"})
	if err != nil {
		t.Fatalf("UploadMesh(fg): %v", err)
	}
	defer fgMesh.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
		Label: "mb.vel", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewVelocityPass: %v", err)
	}
	defer vp.Close()

	mb, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{
		Label:        "mb.pass",
		Width:        w,
		Height:       h,
		TargetFormat: gpu.FormatRGBA8Unorm,
		Config:       render3d.DefaultMotionBlurConfig(),
	})
	if err != nil {
		t.Fatalf("NewMotionBlurPass: %v", err)
	}
	defer mb.Close()

	// Ortho [-2, 2] => 4 units = 64px => 1 unit = 16px.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 4, 1, 0.1, 20)
	cam.MotionBlur = true

	// Moving white stripe at X = -0.6 (px ~ 22) moved from X = -1.2 (+0.6 units = +9.6px).
	stripePrev := math3d.Translate(math3d.Vec3{X: -1.2})
	stripeCurr := math3d.Translate(math3d.Vec3{X: -0.6})
	// Stationary green foreground bar at X = +0.5 (px ~ 40), with a fast-moving white background stripe right behind it!
	fgModel := math3d.Translate(math3d.Vec3{X: 0.5})
	bgMovePrev := math3d.Translate(math3d.Vec3{X: 0.1})
	bgMoveCurr := math3d.Translate(math3d.Vec3{X: 0.65})

	vp.BeginFrame()
	if err := vp.UpdateCamera(cam); err != nil {
		t.Fatalf("vp.UpdateCamera: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	drawHelper.draw(pass, stripeMesh, cam.FullViewProj().Mul(stripeCurr), [4]float32{1, 1, 1, 1})
	drawHelper.draw(pass, stripeMesh, cam.FullViewProj().Mul(bgMoveCurr), [4]float32{1, 0.2, 0.2, 1})
	drawHelper.draw(pass, fgMesh, cam.FullViewProj().Mul(fgModel), [4]float32{0, 1, 0, 1})
	pass.End()

	if err := vp.RecordObjects(dev, enc, []render3d.VelocityObjectDraw{
		{Mesh: stripeMesh, CurrModel: stripeCurr, PrevModel: stripePrev},
		{Mesh: stripeMesh, CurrModel: bgMoveCurr, PrevModel: bgMovePrev},
		{Mesh: fgMesh, CurrModel: fgModel, PrevModel: fgModel},
	}); err != nil {
		t.Fatalf("vp.RecordObjects: %v", err)
	}

	mb.BeginFrame()
	if err := mb.ApplyCamera(cam); err != nil {
		t.Fatalf("mb.ApplyCamera: %v", err)
	}
	if err := mb.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, vp.Texture(), outRT.Color); err != nil {
		t.Fatalf("mb.Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	srcImg := readTextureRGBA8(t, dev, sr, sceneRT.Color)
	outImg := readTextureRGBA8(t, dev, sr, outRT.Color)

	// 1. Moving white stripe centered around x=22 (width ~3px) must smear horizontally into adjacent black pixels!
	srcBright := 0
	outSmeared := 0
	for x := 14; x <= 30; x++ {
		if srcImg.RGBAAt(x, 32).R > 200 {
			srcBright++
		}
		if r := outImg.RGBAAt(x, 32).R; r > 15 && r < 245 {
			outSmeared++
		}
	}
	if outSmeared < 3 {
		t.Errorf("moving dynamic stripe did not blur along velocity: srcBright=%d outSmeared=%d", srcBright, outSmeared)
	}

	// 2. Stationary green foreground bar at x=40 (with moving red stripe right behind it) must stay pure sharp green (no red bleed!).
	fgPx := outImg.RGBAAt(40, 32)
	if fgPx.G < 250 || fgPx.R > 5 {
		t.Errorf("stationary foreground pixel at (40,32) bled moving background: got %+v, want pure green (R<=5, G>=250)", fgPx)
	}

	// 3. Camera.MotionBlur == false -> clean passthrough matching srcImg pixel-for-pixel!
	camOff := *cam
	camOff.MotionBlur = false
	mb.BeginFrame()
	if err := mb.ApplyCamera(&camOff); err != nil {
		t.Fatalf("mb.ApplyCamera(off): %v", err)
	}
	encOff := dev.BeginEncoder()
	if err := mb.Apply(dev, encOff, sceneRT.Color, sceneRT.Depth, vp.Texture(), outRT.Color); err != nil {
		t.Fatalf("mb.Apply(off): %v", err)
	}
	dev.Submit(encOff.Finish())
	sr.WaitIdle()

	passThrough := readTextureRGBA8(t, dev, sr, outRT.Color)
	for i := range srcImg.Pix {
		if srcImg.Pix[i] != passThrough.Pix[i] {
			t.Fatalf("Camera.MotionBlur=false did not passthrough cleanly at byte %d: got %d, want %d", i, passThrough.Pix[i], srcImg.Pix[i])
		}
	}

	// 4. Camera-only motion blur with nil velocityTex (depth reprojection fallback!).
	camPanPrev := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Z: 5}, 4, 1, 0.1, 20)
	camPanPrev.MotionBlur = true
	camPanCurr := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0.6, Z: 5}, 4, 1, 0.1, 20)
	camPanCurr.MotionBlur = true

	mb.ResetHistory()
	if err := mb.ApplyCamera(camPanPrev); err != nil {
		t.Fatalf("mb.ApplyCamera(panPrev): %v", err)
	}
	mb.BeginFrame()
	if err := mb.ApplyCamera(camPanCurr); err != nil {
		t.Fatalf("mb.ApplyCamera(panCurr): %v", err)
	}
	encCam := dev.BeginEncoder()
	if err := mb.Apply(dev, encCam, sceneRT.Color, sceneRT.Depth, nil, outRT.Color); err != nil {
		t.Fatalf("mb.Apply(camera fallback): %v", err)
	}
	dev.Submit(encCam.Finish())
	sr.WaitIdle()

	camOut := readTextureRGBA8(t, dev, sr, outRT.Color)
	camSmeared := 0
	for x := 14; x <= 30; x++ {
		if r := camOut.RGBAAt(x, 32).R; r > 10 && r < 245 {
			camSmeared++
		}
	}
	if camSmeared < 2 {
		t.Errorf("camera motion blur (nil velocityTex depth fallback) produced only %d blurred pixels, want >= 2", camSmeared)
	}
}

// ============================================================================
// 5. AfterimagePass: Decay Trail, Reset, Resize, & Zero Steady-State Allocs
// ============================================================================

func TestAfterimagePassDecayResetResizeAndZeroAllocs(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	brightTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ai.bright", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(bright): %v", err)
	}
	defer brightTex.Close()

	blackTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ai.black", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(black): %v", err)
	}
	defer blackTex.Close()

	brightData := make([]byte, w*h*8)
	blackData := make([]byte, w*h*8)
	for i := range w * h {
		binary.LittleEndian.PutUint16(brightData[i*8+0:], float32ToHalf(1.0))
		binary.LittleEndian.PutUint16(brightData[i*8+2:], float32ToHalf(0.5))
		binary.LittleEndian.PutUint16(brightData[i*8+4:], float32ToHalf(0.0))
		binary.LittleEndian.PutUint16(brightData[i*8+6:], float32ToHalf(1.0))
		binary.LittleEndian.PutUint16(blackData[i*8+6:], float32ToHalf(1.0))
	}
	dev.WriteTextureMip(brightTex, 0, 0, brightData, w*8)
	dev.WriteTextureMip(blackTex, 0, 0, blackData, w*8)

	dstRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "ai.dst", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(dst): %v", err)
	}
	defer dstRT.Close()

	ai, err := render3d.NewAfterimagePass(nil, dev, render3d.AfterimagePassOptions{
		Label:        "test.ai",
		Width:        w,
		Height:       h,
		ColorFormat:  gpu.FormatRGBA16Float,
		TargetFormat: gpu.FormatRGBA16Float,
		Config:       render3d.AfterimageConfig{Damp: 0.8},
	})
	if err != nil {
		t.Fatalf("NewAfterimagePass: %v", err)
	}
	defer ai.Close()

	step := func(src *gpu.Texture) float32 {
		ai.BeginFrame()
		enc := dev.BeginEncoder()
		if err := ai.Apply(dev, enc, src, dstRT.Color); err != nil {
			t.Fatalf("AfterimagePass.Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		return readTextureRGBA16F(t, dev, sr, dstRT.Color)[(h/2)*w+(w/2)][0]
	}

	// Frame 0: bright impulse = 1.0; Frames 1..4: black input decays geometrically 0.8^k!
	want := []float32{1.0, 0.8, 0.64, 0.512, 0.4096}
	for k, wv := range want {
		src := blackTex
		if k == 0 {
			src = brightTex
		}
		got := step(src)
		if !(math.Abs(float64(got-wv)) <= 0.015) {
			t.Errorf("frame %d afterimage R = %v, want %v (0.8^%d)", k, got, wv, k)
		}
	}

	// Reset() must clear the accumulated trail immediately on the very next frame.
	ai.Reset()
	if got := step(blackTex); !(got <= 0.005) {
		t.Errorf("after Reset(), black input produced R = %v, want 0", got)
	}

	// Warm up both ping-pong slots and verify 0 steady-state allocations!
	for range 4 {
		ai.BeginFrame()
		enc := dev.BeginEncoder()
		if err := ai.Apply(dev, enc, brightTex, dstRT.Color); err != nil {
			t.Fatalf("warmup Apply: %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	var noopRec temporalNoopRecorder
	allocs := testing.AllocsPerRun(50, func() {
		ai.BeginFrame()
		if err := ai.Apply(dev, &noopRec, brightTex, dstRT.Color); err != nil {
			t.Fatalf("steady Apply: %v", err)
		}
	})
	if allocs != 0 {
		t.Errorf("AfterimagePass steady-state allocated %v times/run, want 0", allocs)
	}

	// Resize() resets cleanly and updates dimensions.
	if err := ai.Resize(dev, 48, 40); err != nil {
		t.Fatalf("AfterimagePass.Resize: %v", err)
	}
	if ai.Width() != 48 || ai.Height() != 40 {
		t.Fatalf("AfterimagePass size = %dx%d, want 48x40", ai.Width(), ai.Height())
	}
}

// ============================================================================
// 6. Scope Owner-Capture, Same-Encoder Ring Growth, Retained Restore, & Zero Leaks
// ============================================================================

func TestTemporalPassesScopeOwnerCaptureRingGrowthAndZeroLeaks(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	before := render3d.ResourceSummary()

	root := testNewRootScope(t)
	owner := testChildScope(root)
	var (
		vp *render3d.VelocityPass
		tp *render3d.TAAPass
		mb *render3d.MotionBlurPass
		ai *render3d.AfterimagePass
	)

	// Simulate creating all 4 passes inside a transient reactive core.Effect whose scope is disposed immediately.
	transient := testChildScope(root)
	var initErr error
	transient.Run(func() {
		vp, initErr = render3d.NewVelocityPass(owner, dev, render3d.VelocityPassOptions{Width: w, Height: h})
		if initErr != nil {
			return
		}
		tp, initErr = render3d.NewTAAPass(owner, dev, render3d.TAAPassOptions{Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm})
		if initErr != nil {
			return
		}
		mb, initErr = render3d.NewMotionBlurPass(owner, dev, render3d.MotionBlurPassOptions{Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm})
		if initErr != nil {
			return
		}
		ai, initErr = render3d.NewAfterimagePass(owner, dev, render3d.AfterimagePassOptions{Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm})
	})
	if initErr != nil {
		t.Fatalf("pass init inside transient scope: %v", initErr)
	}
	transient.Dispose()

	if !vp.Valid() || !tp.Valid() || !mb.Valid() || !ai.Valid() {
		t.Fatalf("passes invalidated when transient scope disposed: vp=%v tp=%v mb=%v ai=%v",
			vp.Valid(), tp.Valid(), mb.Valid(), ai.Valid())
	}

	// Same-encoder multi-pass uniform ring growth isolation (>32 slots in ONE encoder without Submit!).
	srcA, err := dev.CreateTexture(owner, gpu.TextureDesc{
		Label: "ring.srcA", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(srcA): %v", err)
	}
	pxA := make([]byte, w*h*4)
	for i := range w * h {
		pxA[i*4+0], pxA[i*4+1], pxA[i*4+2], pxA[i*4+3] = 200, 100, 50, 255
	}
	dev.WriteTextureMip(srcA, 0, 0, pxA, w*4)

	dstFirst, err := dev.CreateRenderTarget(owner, gpu.RenderTargetDesc{
		Label: "ring.dstFirst", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(dstFirst): %v", err)
	}
	dstLast, err := dev.CreateRenderTarget(owner, gpu.RenderTargetDesc{
		Label: "ring.dstLast", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(dstLast): %v", err)
	}

	ai.BeginFrame()
	enc := dev.BeginEncoder()
	// Draw 1 into dstFirst (uses initial 32-slot ring); draws 2..36 exceed 32 slots and force ring growth mid-encoder!
	if err := ai.Apply(dev, enc, srcA, dstFirst.Color); err != nil {
		t.Fatalf("Apply(first): %v", err)
	}
	for i := range 35 {
		dst := dstLast.Color
		if err := ai.Apply(dev, enc, srcA, dst); err != nil {
			t.Fatalf("Apply(%d): %v", i+1, err)
		}
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	cFirst := readTextureRGBA8(t, dev, sr, dstFirst.Color).RGBAAt(w/2, h/2)
	cLast := readTextureRGBA8(t, dev, sr, dstLast.Color).RGBAAt(w/2, h/2)
	if !(math.Abs(float64(int(cFirst.R)-200)) <= 2) || !(math.Abs(float64(int(cLast.R)-200)) <= 2) {
		t.Errorf("same-encoder ring growth corrupted pass output: first=%+v last=%+v", cFirst, cLast)
	}

	// Disposing owner scope must release ALL tracked GPU resources cleanly with zero leaks.
	owner.Dispose()
	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("GPU resource leak after owner.Dispose(): before=%+v after=%+v", before, after)
	}
}

func TestTemporalPassesRetainedDeviceLossRestore(t *testing.T) {
	const w, h = 48, 48
	var (
		vp      *render3d.VelocityPass
		taa     *render3d.TAAPass
		mb      *render3d.MotionBlurPass
		ai      *render3d.AfterimagePass
		sceneRT *gpu.RenderTarget
		taaOut  *gpu.RenderTarget
		mbOut   *gpu.RenderTarget
		frames  int
		runErr  error
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "temporal-retained-view",
			Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(d *gpu.Device) {
				if vp != nil {
					vp.SetDevice(d)
					taa.SetDevice(d)
					mb.SetDevice(d)
					ai.SetDevice(d)
					return
				}
				var err error
				vp, err = render3d.NewVelocityPass(cx, d, render3d.VelocityPassOptions{
					Width: w, Height: h, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
				taa, err = render3d.NewTAAPass(cx, d, render3d.TAAPassOptions{
					Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
				mb, err = render3d.NewMotionBlurPass(cx, d, render3d.MotionBlurPassOptions{
					Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
				ai, err = render3d.NewAfterimagePass(cx, d, render3d.AfterimagePassOptions{
					Width: w, Height: h, TargetFormat: d.SurfaceFormat(), Retained: true,
					Config: render3d.AfterimageConfig{Damp: 0.75},
				})
				if err != nil {
					runErr = err
					return
				}
				sceneRT, err = d.CreateRenderTarget(cx, gpu.RenderTargetDesc{
					Label: "ret.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
				taaOut, err = d.CreateRenderTarget(cx, gpu.RenderTargetDesc{
					Label: "ret.taa.out", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
				mbOut, err = d.CreateRenderTarget(cx, gpu.RenderTargetDesc{
					Label: "ret.mb.out", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, Retained: true,
				})
				if err != nil {
					runErr = err
					return
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if vp == nil || runErr != nil {
					return
				}
				d := frame.Device()
				vp.BeginFrame()
				taa.BeginFrame()
				mb.BeginFrame()
				ai.BeginFrame()

				rp := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x40a0e0),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 0.5,
					},
				})
				rp.End()

				if err := vp.ComputeCameraVelocity(d, frame, sceneRT.Depth, nil); err != nil {
					runErr = err
					return
				}
				if err := taa.Apply(d, frame, sceneRT.Color, sceneRT.Depth, vp.Texture(), taaOut.Color); err != nil {
					runErr = err
					return
				}
				if err := mb.Apply(d, frame, taaOut.Color, sceneRT.Depth, vp.Texture(), mbOut.Color); err != nil {
					runErr = err
					return
				}
				if err := ai.Apply(d, frame, mbOut.Color, nil); err != nil {
					runErr = err
					return
				}
				frame.Submit()
				frames++
			},
		})
	}, nsgotest.Size(w, h))

	app.Advance(32 * time.Millisecond)
	if runErr != nil {
		t.Fatalf("before device loss: %v", runErr)
	}
	if frames == 0 {
		t.Fatal("rendered 0 frames before device loss")
	}

	app.TriggerGPUDeviceLost("id:temporal-retained-view", nsgotest.GPULostContextLost, "context lost")
	app.RestoreGPUDevice("id:temporal-retained-view")
	prev := frames
	app.Advance(32 * time.Millisecond)
	if runErr != nil {
		t.Fatalf("after device restore: %v", runErr)
	}
	if frames <= prev {
		t.Fatalf("no frames rendered after device restore (before=%d after=%d)", prev, frames)
	}
	if !vp.Valid() || !taa.Valid() || !mb.Valid() || !ai.Valid() {
		t.Fatalf("passes invalid after restore: vp=%v taa=%v mb=%v ai=%v", vp.Valid(), taa.Valid(), mb.Valid(), ai.Valid())
	}
	img, err := app.GPUReadPixels("id:temporal-retained-view")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	c := img.RGBAAt(w/2, h/2)
	if c.B < 180 || c.G < 120 {
		t.Errorf("restored temporal chain output pixel = %+v, expected ~0x40a0e0", c)
	}
}

func TestTemporalPassesPostComposerIntegration(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	before := render3d.ResourceSummary()

	comp, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label: "temporal.composer", Width: w, Height: h, OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer: %v", err)
	}

	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	mb, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("NewMotionBlurPass: %v", err)
	}
	ai, err := render3d.NewAfterimagePass(nil, dev, render3d.AfterimagePassOptions{
		Width: w, Height: h, Config: render3d.AfterimageConfig{Damp: 0.7},
	})
	if err != nil {
		t.Fatalf("NewAfterimagePass: %v", err)
	}
	for _, p := range []render3d.PostPass{taa, mb, ai} {
		if err := comp.AddPass(p); err != nil {
			t.Fatalf("AddPass(%s): %v", p.Name(), err)
		}
	}

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "comp.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer sceneRT.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.MotionBlur = true

	for frame := range uint32(3) {
		comp.BeginFrame()
		if err := comp.SetCamera(cam); err != nil {
			t.Fatalf("SetCamera: %v", err)
		}
		enc := dev.BeginEncoder()
		rp := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x80c0ff),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 0.5,
			},
		})
		rp.End()
		if err := comp.Execute(dev, enc, render3d.PostFrameInputs{
			SceneColor: sceneRT.Color,
			Depth:      sceneRT.Depth,
			Camera:     render3d.PostCameraUniformsFromCamera(cam),
			FrameIndex: frame,
		}); err != nil {
			t.Fatalf("PostComposer.Execute(%d): %v", frame, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	if err := comp.Close(); err != nil {
		t.Fatalf("PostComposer.Close(): %v", err)
	}
	after := render3d.ResourceSummary()
	if after != before {
		t.Errorf("PostComposer temporal chain leaked GPU resources: before=%+v after=%+v", before, after)
	}
}

// ============================================================================
// 7. Review Regression Tests (HDR Max-Channel, Negative-Near Ortho, PostComposer Order,
//    Region/Jitter Alignment, sRGB Velocity Rejection, Standalone ReversedZ, Reactive NaN)
// ============================================================================

func TestTAAPassHDRSaturatedNeighborsNoBlowup(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm})
	defer sr.Close()
	dev := sr.Device()

	// Adjacent saturated HDR blue (0, 0, 20) and bright green (0, 5, 0) plus a tiny shift between
	// frames so YCoCg clipping actively clips history inside the 3x3 neighborhood.
	makeHDRSplit := func(splitX int) *gpu.Texture {
		tex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label: "taa.hdr.sat", Width: w, Height: h, MipLevels: 1,
			Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture(hdr): %v", err)
		}
		buf := make([]byte, w*h*8)
		for y := range h {
			for x := range w {
				var r, g, b float32
				if x < splitX {
					b = 20.0
				} else {
					g = 5.0
				}
				off := (y*w + x) * 8
				binary.LittleEndian.PutUint16(buf[off+0:], float32ToHalf(r))
				binary.LittleEndian.PutUint16(buf[off+2:], float32ToHalf(g))
				binary.LittleEndian.PutUint16(buf[off+4:], float32ToHalf(b))
				binary.LittleEndian.PutUint16(buf[off+6:], float32ToHalf(1.0))
			}
		}
		dev.WriteTextureMip(tex, 0, 0, buf, w*8)
		return tex
	}

	texA := makeHDRSplit(w / 2)
	defer texA.Close()
	texB := makeHDRSplit(w/2 + 1)
	defer texB.Close()

	dstRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "taa.hdr.sat.dst", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer dstRT.Close()

	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label: "taa.hdr.sat", Width: w, Height: h,
		ColorFormat: gpu.FormatRGBA16Float, TargetFormat: gpu.FormatRGBA16Float,
		Config: render3d.DefaultTAAConfig(),
	})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	defer taa.Close()

	for frame := range 6 {
		src := texA
		if frame%2 == 1 {
			src = texB
		}
		taa.BeginFrame()
		enc := dev.BeginEncoder()
		if err := taa.Apply(dev, enc, src, nil, nil, dstRT.Color); err != nil {
			t.Fatalf("TAAPass.Apply(%d): %v", frame, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	pixels := readTextureRGBA16F(t, dev, sr, dstRT.Color)
	for i, px := range pixels {
		for c := range 3 {
			v := float64(px[c])
			if math.IsNaN(v) || math.IsInf(v, 0) || !(v >= -1e-3) || !(v <= 20.5) {
				t.Fatalf("HDR saturated TAA pixel %d channel %d blew up: %v (full=%v)", i, c, v, px)
			}
		}
	}
	// Verify blue side stays bright blue (~20) and green side stays bright green (~5).
	blueSide := pixels[(h/2)*w+4]
	greenSide := pixels[(h/2)*w+(w-4)]
	if !(blueSide[2] >= 18.0) || !(greenSide[1] >= 4.5) {
		t.Errorf("HDR saturated interiors distorted: blue=%v green=%v", blueSide, greenSide)
	}
}

func TestNegativeNearOrthoMotionBlurAndTAADisocclusion(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	// Camera at Z=0 looking down -Z with Near=-10, Far=+10 so objects at worldZ=+5 (-vp.z=-5)
	// and worldZ=+1 (-vp.z=-1) BOTH lie in the negative-depth [Near, 0] half-volume!
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 0}, 4, 1, -10, 10)
	cam.MotionBlur = true

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "negnear.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(scene): %v", err)
	}
	defer sceneRT.Close()

	outRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "negnear.out", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(out): %v", err)
	}
	defer outRT.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	// Foreground at worldZ=+5 (-vp.z = -5, closer to Near=-10); background at worldZ=+1 (-vp.z = -1).
	fgMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.15, -1.8, 0.15, 1.8, 5.0), render3d.MeshUpload{Label: "negnear.fg"})
	if err != nil {
		t.Fatalf("UploadMesh(fg): %v", err)
	}
	defer fgMesh.Close()
	bgStripMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.2, -1.8, 0.2, 1.8, 1.0), render3d.MeshUpload{Label: "negnear.bgstrip"})
	if err != nil {
		t.Fatalf("UploadMesh(bgstrip): %v", err)
	}
	defer bgStripMesh.Close()
	bgFullMesh, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-2, -2, 2, 2, 1.0), render3d.MeshUpload{Label: "negnear.bgfull"})
	if err != nil {
		t.Fatalf("UploadMesh(bgfull): %v", err)
	}
	defer bgFullMesh.Close()

	vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
		Label: "negnear.vel", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewVelocityPass: %v", err)
	}
	defer vp.Close()

	mb, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{
		Label: "negnear.mb", Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm,
		Config: render3d.DefaultMotionBlurConfig(),
	})
	if err != nil {
		t.Fatalf("NewMotionBlurPass: %v", err)
	}
	defer mb.Close()

	// 1. MotionBlurPass: stationary green FG at worldZ=+5 in front of fast-moving red BG at worldZ=+1.
	fgModel := math3d.Mat4Identity()
	bgPrev := math3d.Translate(math3d.Vec3{X: -0.6})
	bgCurr := math3d.Translate(math3d.Vec3{X: 0.15})

	vp.BeginFrame()
	if err := vp.UpdateCamera(cam); err != nil {
		t.Fatalf("vp.UpdateCamera: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	drawHelper.draw(pass, bgStripMesh, cam.FullViewProj().Mul(bgCurr), [4]float32{1, 0, 0, 1})
	drawHelper.draw(pass, fgMesh, cam.FullViewProj().Mul(fgModel), [4]float32{0, 1, 0, 1})
	pass.End()
	if err := vp.RecordObjects(dev, enc, []render3d.VelocityObjectDraw{
		{Mesh: bgStripMesh, CurrModel: bgCurr, PrevModel: bgPrev},
		{Mesh: fgMesh, CurrModel: fgModel, PrevModel: fgModel},
	}); err != nil {
		t.Fatalf("vp.RecordObjects: %v", err)
	}
	mb.BeginFrame()
	if err := mb.ApplyCamera(cam); err != nil {
		t.Fatalf("mb.ApplyCamera: %v", err)
	}
	if err := mb.Apply(dev, enc, sceneRT.Color, sceneRT.Depth, vp.Texture(), outRT.Color); err != nil {
		t.Fatalf("mb.Apply: %v", err)
	}
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	mbCenter := readTextureRGBA8(t, dev, sr, outRT.Color).RGBAAt(w/2, h/2)
	if mbCenter.G < 250 || mbCenter.R > 5 {
		t.Errorf("negative-near ortho stationary FG bled moving BG: got %+v, want pure green (R<=5, G>=250)", mbCenter)
	}

	// 2. TAAPass: red FG box at worldZ=+5 jumps away uncovering dark BG at worldZ=+1 (both in [Near, 0]).
	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label: "negnear.taa", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float, TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	defer taa.Close()

	prevFG := math3d.Mat4Identity()
	for frame := range 4 {
		currFG := math3d.Mat4Identity()
		if frame == 3 {
			currFG = math3d.Translate(math3d.Vec3{X: 1.2})
		}
		vp.BeginFrame()
		taa.BeginFrame()
		if err := vp.UpdateCamera(cam); err != nil {
			t.Fatalf("vp.UpdateCamera: %v", err)
		}
		if err := taa.ApplyCamera(cam); err != nil {
			t.Fatalf("taa.ApplyCamera: %v", err)
		}
		enc2 := dev.BeginEncoder()
		drawHelper.reset()
		p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		drawHelper.draw(p2, bgFullMesh, cam.FullViewProj(), [4]float32{0.05, 0.05, 0.08, 1})
		drawHelper.draw(p2, fgMesh, cam.FullViewProj().Mul(currFG), [4]float32{1, 0, 0, 1})
		p2.End()
		if err := vp.RecordObjects(dev, enc2, []render3d.VelocityObjectDraw{
			{Mesh: bgFullMesh, CurrModel: math3d.Mat4Identity(), PrevModel: math3d.Mat4Identity()},
			{Mesh: fgMesh, CurrModel: currFG, PrevModel: prevFG},
		}); err != nil {
			t.Fatalf("vp.RecordObjects: %v", err)
		}
		if err := taa.Apply(dev, enc2, sceneRT.Color, sceneRT.Depth, vp.Texture(), outRT.Color); err != nil {
			t.Fatalf("taa.Apply: %v", err)
		}
		dev.Submit(enc2.Finish())
		sr.WaitIdle()
		prevFG = currFG
	}

	uncovered := readTextureRGBA8(t, dev, sr, outRT.Color).RGBAAt(w/2, h/2)
	if uncovered.R > 20 {
		t.Errorf("negative-near ortho TAA disoccluded pixel has red ghosting: %+v (want R <= 20)", uncovered)
	}
}

func TestPostComposerSetCameraBeforeBeginFrameAndJitteredStationary(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "order.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer sceneRT.Close()

	outRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "order.out", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer outRT.Close()

	stripe, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-0.12, -1.8, 0.12, 1.8, 0), render3d.MeshUpload{Label: "order.stripe"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer stripe.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	// Part A: SetCamera BEFORE BeginFrame -> Execute must NOT double-advance prevViewProj!
	compA, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label: "order.compA", Width: w, Height: h, HDRFormat: gpu.FormatRGBA8Unorm, LDRFormat: gpu.FormatRGBA8Unorm, OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer(A): %v", err)
	}
	defer compA.Close()
	mbA, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{
		Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewMotionBlurPass(A): %v", err)
	}
	if err := compA.AddPass(mbA); err != nil {
		t.Fatalf("AddPass(mbA): %v", err)
	}

	cam0 := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Z: 5}, 4, 1, 0.1, 20)
	cam0.MotionBlur = true
	cam1 := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0.6, Z: 5}, 4, 1, 0.1, 20)
	cam1.MotionBlur = true

	for _, cam := range []*scene3d.Camera{cam0, cam1} {
		// Deliberate order: SetCamera BEFORE BeginFrame!
		if err := compA.SetCamera(cam); err != nil {
			t.Fatalf("SetCamera: %v", err)
		}
		compA.BeginFrame()
		enc := dev.BeginEncoder()
		drawHelper.reset()
		p := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		drawHelper.draw(p, stripe, cam.ViewProj(), [4]float32{1, 1, 1, 1})
		p.End()
		if err := compA.Execute(dev, enc, render3d.PostFrameInputs{
			SceneColor: sceneRT.Color,
			Depth:      sceneRT.Depth,
			DstColor:   outRT.Color,
			Camera:     render3d.PostCameraUniformsFromCamera(cam),
		}); err != nil {
			t.Fatalf("Execute(A): %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	imgA := readTextureRGBA8(t, dev, sr, outRT.Color)
	blurred := 0
	for x := 4; x < w-4; x++ {
		if r := imgA.RGBAAt(x, h/2).R; r > 10 && r < 245 {
			blurred++
		}
	}
	if blurred < 2 {
		t.Errorf("SetCamera->BeginFrame->Execute lost camera motion (double-advanced prevViewProj?): blurred=%d, want >= 2", blurred)
	}

	// Part B: Stationary camera with LARGE jitter through PostComposer WITHOUT SetCamera must produce ZERO spurious blur!
	compB, err := render3d.NewPostComposer(nil, dev, render3d.PostComposerOptions{
		Label: "order.compB", Width: w, Height: h, HDRFormat: gpu.FormatRGBA8Unorm, LDRFormat: gpu.FormatRGBA8Unorm, OutputFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewPostComposer(B): %v", err)
	}
	defer compB.Close()
	mbB, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{
		Width: w, Height: h, TargetFormat: gpu.FormatRGBA8Unorm,
		Config: render3d.MotionBlurConfig{Intensity: 4.0, MinVelocityPixels: 0.1, DisableMinVelocity: true, SampleCount: 9},
	})
	if err != nil {
		t.Fatalf("NewMotionBlurPass(B): %v", err)
	}
	if err := compB.AddPass(mbB); err != nil {
		t.Fatalf("AddPass(mbB): %v", err)
	}

	camStatic := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Z: 5}, 4, 1, 0.1, 20)
	// Render unjittered stripe once into sceneRT, then run 3 frames with alternating huge jitter in PostCameraUniforms.
	encSeed := dev.BeginEncoder()
	drawHelper.reset()
	pSeed := encSeed.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
	})
	drawHelper.draw(pSeed, stripe, camStatic.FullViewProj(), [4]float32{1, 1, 1, 1})
	pSeed.End()
	dev.Submit(encSeed.Finish())
	sr.WaitIdle()
	srcImg := readTextureRGBA8(t, dev, sr, sceneRT.Color)

	for frame := range 3 {
		jitCam := *camStatic
		sign := float32(1)
		if frame%2 == 1 {
			sign = -1
		}
		jitCam.SetSubPixelJitter(sign*3.0, 0, w, h)
		compB.BeginFrame()
		enc := dev.BeginEncoder()
		if err := compB.Execute(dev, enc, render3d.PostFrameInputs{
			SceneColor: sceneRT.Color,
			Depth:      sceneRT.Depth,
			DstColor:   outRT.Color,
			Camera:     render3d.PostCameraUniformsFromCamera(&jitCam),
		}); err != nil {
			t.Fatalf("Execute(B, %d): %v", frame, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	imgB := readTextureRGBA8(t, dev, sr, outRT.Color)
	for i := range srcImg.Pix {
		if srcImg.Pix[i] != imgB.Pix[i] {
			t.Fatalf("stationary jittered PostComposer without SetCamera produced spurious blur at byte %d: got %d, want %d", i, imgB.Pix[i], srcImg.Pix[i])
		}
	}
}

func TestVelocityPassJitterAlignmentRegionSRGBRejectionAndReactiveNaN(t *testing.T) {
	const w, h = 48, 48
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	wall, err := render3d.UploadMesh(nil, dev, temporalQuadMesh(-2, -2, 2, 2, 0), render3d.MeshUpload{Label: "align.wall"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer wall.Close()

	// Cropped Region + large sub-pixel jitter on a STATIC camera must produce ZERO velocity
	// in both RecordObjects and ComputeCameraVelocity!
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.Projection.Region = scene3d.ProjectionRegion{MinX: 0.25, MinY: 0.25, MaxX: 0.75, MaxY: 0.75}
	cam.SetSubPixelJitter(0.45, -0.35, float32(w*2), float32(h*2))

	vp, err := render3d.NewVelocityPass(nil, dev, render3d.VelocityPassOptions{
		Label: "align.vel", Width: w, Height: h, Format: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("NewVelocityPass: %v", err)
	}
	defer vp.Close()

	sceneRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "align.scene", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer sceneRT.Close()

	drawHelper := newTemporalDrawHelper(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false)
	defer drawHelper.close()

	for frame := range 2 {
		c := *cam
		if frame == 1 {
			c.SetSubPixelJitter(-0.4, 0.3, float32(w*2), float32(h*2))
		}
		vp.BeginFrame()
		if err := vp.UpdateCamera(&c); err != nil {
			t.Fatalf("UpdateCamera(%d): %v", frame, err)
		}
		enc := dev.BeginEncoder()
		drawHelper.reset()
		p := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: sceneRT.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: sceneRT.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1.0},
		})
		drawHelper.draw(p, wall, c.ViewProj(), [4]float32{0.6, 0.6, 0.6, 1})
		p.End()
		if err := vp.RecordObjects(dev, enc, []render3d.VelocityObjectDraw{
			{Mesh: wall, CurrModel: math3d.Mat4Identity(), PrevModel: math3d.Mat4Identity()},
		}); err != nil {
			t.Fatalf("RecordObjects(%d): %v", frame, err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}
	objVel := readTextureRGBA16F(t, dev, sr, vp.Texture())[(h/2)*w+(w/2)]
	if !(math.Abs(float64(objVel[0])) <= 0.005) || !(math.Abs(float64(objVel[1])) <= 0.005) {
		t.Errorf("jittered Region static RecordObjects vel = %v, want (~0, ~0)", objVel)
	}

	encCam := dev.BeginEncoder()
	if err := vp.ComputeCameraVelocity(dev, encCam, sceneRT.Depth, nil); err != nil {
		t.Fatalf("ComputeCameraVelocity: %v", err)
	}
	dev.Submit(encCam.Finish())
	sr.WaitIdle()
	camVel := readTextureRGBA16F(t, dev, sr, vp.Texture())[(h/2)*w+(w/2)]
	if !(math.Abs(float64(camVel[0])) <= 0.005) || !(math.Abs(float64(camVel[1])) <= 0.005) {
		t.Errorf("jittered Region static ComputeCameraVelocity vel = %v, want (~0, ~0)", camVel)
	}

	// Reject sRGB velocity textures across VelocityPass, TAAPass, and MotionBlurPass.
	srgbVelRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "align.srgbvel", Width: w, Height: h, ColorFormat: gpu.FormatRGBA8UnormSRGB,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(srgbVel): %v", err)
	}
	defer srgbVelRT.Close()

	taa, err := render3d.NewTAAPass(nil, dev, render3d.TAAPassOptions{
		Label: "align.taa", Width: w, Height: h, ReversedZ: true, TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewTAAPass: %v", err)
	}
	defer taa.Close()

	mb, err := render3d.NewMotionBlurPass(nil, dev, render3d.MotionBlurPassOptions{
		Label: "align.mb", Width: w, Height: h, ReversedZ: true, TargetFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewMotionBlurPass: %v", err)
	}
	defer mb.Close()

	var noopRec temporalNoopRecorder
	if err := vp.ComputeCameraVelocity(dev, &noopRec, sceneRT.Depth, srgbVelRT.Color); err == nil {
		t.Error("VelocityPass.ComputeCameraVelocity accepted sRGB destination texture")
	}
	if err := taa.Apply(dev, &noopRec, sceneRT.Color, sceneRT.Depth, srgbVelRT.Color, nil); err == nil {
		t.Error("TAAPass.Apply accepted sRGB velocity texture")
	}
	if err := mb.Apply(dev, &noopRec, sceneRT.Color, sceneRT.Depth, srgbVelRT.Color, nil); err == nil {
		t.Error("MotionBlurPass.Apply accepted sRGB velocity texture")
	}

	// Reactive mask containing IEEE NaN must be scrubbed cleanly to finite output.
	nanReact, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "align.nanreact", Width: w, Height: h, MipLevels: 1,
		Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture(nanReact): %v", err)
	}
	defer nanReact.Close()
	nanBytes := make([]byte, w*h*8)
	for i := range w * h {
		binary.LittleEndian.PutUint16(nanBytes[i*8+0:], 0x7e00) // float16 quiet NaN
		binary.LittleEndian.PutUint16(nanBytes[i*8+6:], float32ToHalf(1.0))
	}
	dev.WriteTextureMip(nanReact, 0, 0, nanBytes, w*8)

	outFloatRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label: "align.outf", Width: w, Height: h, ColorFormat: gpu.FormatRGBA16Float,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget(outFloat): %v", err)
	}
	defer outFloatRT.Close()

	for range 2 {
		taa.BeginFrame()
		enc := dev.BeginEncoder()
		if err := taa.ApplyWithReactive(dev, enc, sceneRT.Color, nil, nil, nanReact, outFloatRT.Color); err != nil {
			t.Fatalf("ApplyWithReactive(NaN): %v", err)
		}
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}
	outPx := readTextureRGBA16F(t, dev, sr, outFloatRT.Color)[(h/2)*w+(w/2)]
	for c := range 3 {
		if math.IsNaN(float64(outPx[c])) || math.IsInf(float64(outPx[c]), 0) {
			t.Fatalf("NaN reactive mask leaked non-finite channel %d: %v", c, outPx)
		}
	}
}

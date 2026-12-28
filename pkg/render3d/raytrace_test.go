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
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func rtCountResources() int {
	n := 0
	for _, r := range render3d.Resources() {
		if r.Owner == "raytrace" {
			n++
		}
	}
	return n
}

func rtFloat16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) & 1
	exp := uint32(h>>10) & 0x1F
	frac := uint32(h) & 0x3FF
	switch exp {
	case 0:
		if frac == 0 {
			return math.Float32frombits(sign << 31)
		}
		// Subnormal half -> float32
		f := float32(frac) / float32(1<<10) * float32(math.Pow(2, -14))
		if sign != 0 {
			return -f
		}
		return f
	case 31:
		if frac == 0 {
			return math.Float32frombits((sign << 31) | 0x7F800000)
		}
		return float32(math.NaN())
	default:
		bits := (sign << 31) | ((exp + 112) << 23) | (frac << 13)
		return math.Float32frombits(bits)
	}
}

func rtFloat32ToFloat16(f float32) uint16 {
	if math.IsNaN(float64(f)) {
		return 0x7E00
	}
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xFF) - 127 + 15
	frac := (bits >> 13) & 0x3FF
	if exp <= 0 {
		return sign
	}
	if exp >= 31 {
		return sign | 0x7C00
	}
	return sign | uint16(exp<<10) | uint16(frac)
}

func rtReadRGBA16F(t *testing.T, sr *gpu.SoftwareRenderer, tex *gpu.Texture) [][4]float32 {
	t.Helper()
	desc := tex.Desc()
	w, h := desc.Width, desc.Height
	var (
		got  []byte
		rErr error
		done bool
	)
	sr.Device().ReadTexture(tex, gpu.TextureRegion{Width: w, Height: h}, func(raw []byte, err error) {
		got = append([]byte(nil), raw...)
		rErr = err
		done = true
	})
	// Flush pending readback op through an empty submit on software device if needed.
	if !done {
		enc := sr.Device().BeginEncoder()
		sr.Device().Submit(enc.Finish())
	}
	if !done {
		t.Fatal("ReadTexture callback did not run synchronously on software renderer")
	}
	if rErr != nil {
		t.Fatalf("ReadTexture: %v", rErr)
	}
	n := int(w * h)
	if len(got) < n*8 {
		t.Fatalf("ReadTexture returned %d bytes, want at least %d", len(got), n*8)
	}
	out := make([][4]float32, n)
	for i := range n {
		off := i * 8
		out[i] = [4]float32{
			rtFloat16ToFloat32(binary.LittleEndian.Uint16(got[off+0:])),
			rtFloat16ToFloat32(binary.LittleEndian.Uint16(got[off+2:])),
			rtFloat16ToFloat32(binary.LittleEndian.Uint16(got[off+4:])),
			rtFloat16ToFloat32(binary.LittleEndian.Uint16(got[off+6:])),
		}
	}
	return out
}

func rtWriteRGBA16F(dev *gpu.Device, tex *gpu.Texture, pixels [][4]float32) {
	desc := tex.Desc()
	raw := make([]byte, len(pixels)*8)
	for i, p := range pixels {
		off := i * 8
		binary.LittleEndian.PutUint16(raw[off+0:], rtFloat32ToFloat16(p[0]))
		binary.LittleEndian.PutUint16(raw[off+2:], rtFloat32ToFloat16(p[1]))
		binary.LittleEndian.PutUint16(raw[off+4:], rtFloat32ToFloat16(p[2]))
		binary.LittleEndian.PutUint16(raw[off+6:], rtFloat32ToFloat16(p[3]))
	}
	dev.WriteTextureMip(tex, 0, 0, raw, desc.Width*8)
}

func rtQuadMeshXZ(halfW, halfD, y float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: y, Z: -halfD},
			{X: halfW, Y: y, Z: -halfD},
			{X: halfW, Y: y, Z: halfD},
			{X: -halfW, Y: y, Z: halfD},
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

func rtQuadMeshXY(halfW, halfH, z float32, normalZ float32) render3d.Mesh {
	idx := []uint32{0, 1, 2, 0, 2, 3}
	if normalZ < 0 {
		idx = []uint32{0, 2, 1, 0, 3, 2}
	}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: -halfH, Z: z},
			{X: halfW, Y: -halfH, Z: z},
			{X: halfW, Y: halfH, Z: z},
			{X: -halfW, Y: halfH, Z: z},
		},
		Normals: []math3d.Vec3{
			{X: 0, Y: 0, Z: normalZ},
			{X: 0, Y: 0, Z: normalZ},
			{X: 0, Y: 0, Z: normalZ},
			{X: 0, Y: 0, Z: normalZ},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 1, Y: 1},
			{X: 0, Y: 1},
		},
		Indices: idx,
	}
}

func rtQuadMeshYZ(halfD, halfH, x float32, normalX float32) render3d.Mesh {
	idx := []uint32{0, 1, 2, 0, 2, 3}
	if normalX < 0 {
		idx = []uint32{0, 2, 1, 0, 3, 2}
	}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x, Y: -halfH, Z: -halfD},
			{X: x, Y: -halfH, Z: halfD},
			{X: x, Y: halfH, Z: halfD},
			{X: x, Y: halfH, Z: -halfD},
		},
		Normals: []math3d.Vec3{
			{X: normalX, Y: 0, Z: 0},
			{X: normalX, Y: 0, Z: 0},
			{X: normalX, Y: 0, Z: 0},
			{X: normalX, Y: 0, Z: 0},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0},
			{X: 1, Y: 0},
			{X: 1, Y: 1},
			{X: 0, Y: 1},
		},
		Indices: idx,
	}
}

const rtDepthOnlyWGSL = `
struct DrawU {
	mvp: mat4x4<f32>,
}
@group(0) @binding(0) var<uniform> u: DrawU;

struct VIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) nrm: vec3<f32>,
}

@vertex
fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	out.clip = u.mvp * vec4<f32>(in.pos, 1.0);
	out.nrm = in.normal;
	return out;
}

@fragment
fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	let n = normalize(in.nrm) * 0.5 + vec3<f32>(0.5, 0.5, 0.5);
	return vec4<f32>(n, 0.02);
}
`

type rtDepthDraw struct {
	mesh  render3d.Mesh
	model math3d.Mat4
}

func rtRenderGBuffer(t *testing.T, dev *gpu.Device, w, h uint32, viewProj math3d.Mat4, reversedZ bool, draws []rtDepthDraw) (*gpu.Texture, *gpu.Texture) {
	t.Helper()
	depthTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  w,
		Height: h,
		Format: gpu.FormatDepth32Float,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth: %v", err)
	}
	normalTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  w,
		Height: h,
		Format: gpu.FormatRGBA8Unorm,
		Usage:  gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture normal: %v", err)
	}
	bgl, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageVertex, Type: gpu.BindingUniform},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayout: %v", err)
	}
	mod := gpu.MustCompileWGSL(rtDepthOnlyWGSL)
	cmp := gpu.CompareLessEqual
	clearD := float32(1.0)
	if reversedZ {
		cmp = gpu.CompareGreaterEqual
		clearD = 0.0
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Layouts:       []*gpu.BindGroupLayout{bgl},
		Targets:       []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: cmp,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline gbuf: %v", err)
	}
	defer func() {
		_ = pipe.Close()
		_ = bgl.Close()
	}()

	var meshes []*render3d.GPUMesh
	var bufs []*gpu.Buffer
	var bgs []*gpu.BindGroup
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    normalTex,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0x8080FF, 1),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   clearD,
		},
	})
	pass.SetPipeline(pipe)
	for _, dr := range draws {
		gm, err := render3d.UploadMesh(nil, dev, dr.mesh, render3d.MeshUpload{Label: "gbuf"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		meshes = append(meshes, gm)
		mvp := viewProj.Mul(dr.model)
		var raw [64]byte
		for i, v := range mvp {
			binary.LittleEndian.PutUint32(raw[i*4:], math.Float32bits(v))
		}
		ub, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageUniform, Data: raw[:]})
		if err != nil {
			t.Fatalf("CreateBuffer ub: %v", err)
		}
		bufs = append(bufs, ub)
		bg, err := dev.CreateBindGroup(nil, bgl, []gpu.BindGroupEntry{{Binding: 0, Buffer: ub}})
		if err != nil {
			t.Fatalf("CreateBindGroup: %v", err)
		}
		bgs = append(bgs, bg)
		pass.SetBindGroup(0, bg)
		gm.Draw(pass)
	}
	pass.End()
	dev.Submit(enc.Finish())

	for _, bg := range bgs {
		_ = bg.Close()
	}
	for _, ub := range bufs {
		_ = ub.Close()
	}
	for _, gm := range meshes {
		_ = gm.Close()
	}
	return depthTex, normalTex
}

func TestRayTracingSceneBuildRefitMasksAndLeaks(t *testing.T) {
	before := rtCountResources()
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()
	if !render3d.SupportsRayTracing(dev) {
		t.Fatal("expected software renderer to support RayTracing")
	}

	scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{
		Label:        "test_rt",
		MaxInstances: 2, // intentionally small to exercise dynamic TLAS growth
	})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	if rtCountResources() <= before {
		t.Fatalf("expected raytrace resources tracked in render3d.Resources()")
	}

	staticMesh := rtQuadMeshXZ(2, 2, 0)
	dynMesh := rtQuadMeshXZ(1, 1, 1)

	gpuMesh, err := render3d.UploadMesh(nil, dev, staticMesh, render3d.MeshUpload{Label: "static_gm"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = gpuMesh.Close() }()

	hStatic, err := scene.RegisterGPUMesh(gpuMesh, &staticMesh, render3d.RTBLASOptions{Label: "static_blas"})
	if err != nil {
		t.Fatalf("RegisterGPUMesh: %v", err)
	}
	hDyn, err := scene.RegisterMesh(dynMesh, render3d.RTBLASOptions{Label: "dyn_blas", Dynamic: true})
	if err != nil {
		t.Fatalf("RegisterMesh dynamic: %v", err)
	}
	if scene.BLASCount() != 2 {
		t.Fatalf("BLASCount = %d, want 2", scene.BLASCount())
	}

	// Verify static BLAS rejects UpdateBLASMesh.
	if err := scene.UpdateBLASMesh(hStatic, staticMesh); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("UpdateBLASMesh on static BLAS = %v, want ErrInvalidRayTracing", err)
	}

	// Add 3 instances (triggers TLAS growth from 2 -> 4) including mirrored non-uniform transform.
	id0, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hStatic,
		Transform: math3d.Mat4Identity(),
		Material:  render3d.RTMaterialMeta{BaseColor: [4]float32{0.8, 0.8, 0.8, 1}},
		Mask:      0x01,
		CustomTag: 101,
	})
	if err != nil {
		t.Fatalf("AddInstance 0: %v", err)
	}
	mirrored := math3d.Scale(math3d.Vec3{X: -1.5, Y: 0.75, Z: 1.25})
	id1, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hDyn,
		Transform: mirrored,
		Material:  render3d.RTMaterialMeta{BaseColor: [4]float32{1, 0.2, 0.1, 1}},
		Mask:      0x02,
		CustomTag: 202,
	})
	if err != nil {
		t.Fatalf("AddInstance 1: %v", err)
	}
	id2, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:       hStatic,
		Transform:  math3d.Translate(math3d.Vec3{X: 0, Y: 3, Z: 0}),
		Layer:      0x04,
		ShadowMode: render3d.ShadowOff,
	})
	if err != nil {
		t.Fatalf("AddInstance 2: %v", err)
	}

	enc := dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build #1: %v", err)
	}
	dev.Submit(enc.Finish())

	if scene.LastBLASBuildCount() != 2 || scene.LastBLASRefitCount() != 0 {
		t.Fatalf("Build #1 BLAS counts = (%d built, %d refit), want (2, 0)", scene.LastBLASBuildCount(), scene.LastBLASRefitCount())
	}
	if !scene.LastTLASBuilt() || scene.LastTLASRefitted() {
		t.Fatalf("Build #1 TLAS state = (built=%v, refit=%v), want (true, false)", scene.LastTLASBuilt(), scene.LastTLASRefitted())
	}
	c0, ok0 := scene.InstanceCustomIndex(id0)
	c1, ok1 := scene.InstanceCustomIndex(id1)
	c2, ok2 := scene.InstanceCustomIndex(id2)
	if !ok0 || !ok1 || !ok2 || c0 != 0 || c1 != 1 || c2 != 2 {
		t.Fatalf("CustomIndex = (%d,%v) (%d,%v) (%d,%v), want 0, 1, 2", c0, ok0, c1, ok1, c2, ok2)
	}

	// Frame 2: mutate dynamic BLAS vertices + transform -> must REFIT both BLAS and TLAS!
	scene.BeginFrame()
	movedDyn := rtQuadMeshXZ(1.2, 1.2, 1.5)
	if err := scene.UpdateBLASMesh(hDyn, movedDyn); err != nil {
		t.Fatalf("UpdateBLASMesh: %v", err)
	}
	if err := scene.SetInstanceTransform(id1, math3d.Translate(math3d.Vec3{X: 0.5, Y: 0, Z: 0})); err != nil {
		t.Fatalf("SetInstanceTransform: %v", err)
	}
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build #2 (refit): %v", err)
	}
	dev.Submit(enc.Finish())

	if scene.LastBLASBuildCount() != 0 || scene.LastBLASRefitCount() != 1 {
		t.Fatalf("Build #2 BLAS counts = (%d built, %d refit), want (0, 1)", scene.LastBLASBuildCount(), scene.LastBLASRefitCount())
	}
	if scene.LastTLASBuilt() || !scene.LastTLASRefitted() {
		t.Fatalf("Build #2 TLAS state = (built=%v, refit=%v), want (false, true)", scene.LastTLASBuilt(), scene.LastTLASRefitted())
	}

	// Remove BLAS & close -> zero raytrace resources leaked.
	scene.RemoveBLAS(hDyn)
	scene.BeginFrame()
	if err := scene.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := scene.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources after Close: got %d, want %d", got, before)
	}
}

func TestRTShadowPassHardSoftAlphaMaskAndShadowMask(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 32, 32

	for _, reversedZ := range []bool{false, true} {
		name := "forwardZ"
		if reversedZ {
			name = "reversedZ"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			// Top-down perspective camera looking at floor at y=0, x in [-4, 4], z in [-4, 4].
			camPos := math3d.Vec3{X: 0, Y: 8, Z: 0.01}
			view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})
			var proj math3d.Mat4
			if reversedZ {
				proj = math3d.PerspectiveReversedZO(math.Pi/2.2, 1.0, 0.5, 50.0)
			} else {
				proj = math3d.Perspective(math.Pi/2.2, 1.0, 0.5, 50.0)
			}
			vp := proj.Mul(view)
			invVP, ok := vp.Inverse()
			if !ok {
				t.Fatal("failed to invert VP")
			}
			invView, ok := view.Inverse()
			if !ok {
				t.Fatal("failed to invert view")
			}

			floorMesh := rtQuadMeshXZ(6, 6, 0)
			depthTex, normalTex := rtRenderGBuffer(t, dev, w, h, vp, reversedZ, []rtDepthDraw{
				{mesh: floorMesh, model: math3d.Mat4Identity()},
			})
			defer func() {
				_ = depthTex.Close()
				_ = normalTex.Close()
			}()

			scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "shadow_scene"})
			if err != nil {
				t.Fatalf("NewRayTracingScene: %v", err)
			}
			defer func() { _ = scene.Close() }()

			hFloor, err := scene.RegisterMesh(floorMesh, render3d.RTBLASOptions{Label: "floor"})
			if err != nil {
				t.Fatalf("RegisterMesh floor: %v", err)
			}
			occMesh := rtQuadMeshXZ(1.0, 1.0, 0)
			hOcc, err := scene.RegisterMesh(occMesh, render3d.RTBLASOptions{Label: "occ"})
			if err != nil {
				t.Fatalf("RegisterMesh occ: %v", err)
			}

			// Floor (y = 0)
			if _, err := scene.AddInstance(render3d.RTInstanceDesc{
				BLAS:      hFloor,
				Transform: math3d.Mat4Identity(),
				Mask:      0xFF,
			}); err != nil {
				t.Fatalf("AddInstance floor: %v", err)
			}
			// Opaque blocker above left quadrant: x in [-3, -1], z in [-1, 1], y = 2, Mask = 0x01.
			if _, err := scene.AddInstance(render3d.RTInstanceDesc{
				BLAS:      hOcc,
				Transform: math3d.Translate(math3d.Vec3{X: -2, Y: 2, Z: 0}),
				Mask:      0x01,
			}); err != nil {
				t.Fatalf("AddInstance opaque blocker: %v", err)
			}
			// AlphaMask cutout blocker above right quadrant: x in [1, 3], z in [-1, 1], y = 2.
			// Left half of UV (u < 0.5, world x in [1, 2]) is opaque (255); right half (u >= 0.5, x in [2, 3]) is transparent (0).
			const maskW, maskH = 8, 8
			alphaData := make([]uint8, maskW*maskH)
			for my := range maskH {
				for mx := range maskW {
					if mx < maskW/2 {
						alphaData[my*maskW+mx] = 255
					} else {
						alphaData[my*maskW+mx] = 0
					}
				}
			}
			if _, err := scene.AddInstance(render3d.RTInstanceDesc{
				BLAS:      hOcc,
				Transform: math3d.Translate(math3d.Vec3{X: 2, Y: 2, Z: 0}),
				Mask:      0x01,
				Material: render3d.RTMaterialMeta{
					BaseColor:   [4]float32{1, 1, 1, 1},
					AlphaMode:   render3d.AlphaMask,
					AlphaCutoff: 0.5,
					AlphaMask:   &render3d.RTAlphaMask{Width: maskW, Height: maskH, Alpha: alphaData},
				},
			}); err != nil {
				t.Fatalf("AddInstance alpha blocker: %v", err)
			}
			// ShadowOff blocker above bottom center: x in [-1, 1], z in [1.5, 3.5], y = 2.
			if _, err := scene.AddInstance(render3d.RTInstanceDesc{
				BLAS:       hOcc,
				Transform:  math3d.Translate(math3d.Vec3{X: 0, Y: 2, Z: 2.5}),
				Mask:       0x01,
				ShadowMode: render3d.ShadowOff,
			}); err != nil {
				t.Fatalf("AddInstance ShadowOff blocker: %v", err)
			}
			// Layer-0x02 blocker above top center: x in [-1, 1], z in [-3.5, -1.5], y = 2.
			if _, err := scene.AddInstance(render3d.RTInstanceDesc{
				BLAS:      hOcc,
				Transform: math3d.Translate(math3d.Vec3{X: 0, Y: 2, Z: -2.5}),
				Mask:      0x02,
			}); err != nil {
				t.Fatalf("AddInstance mask02 blocker: %v", err)
			}

			shadowPass, err := render3d.NewRTShadowPass(nil, dev, scene, render3d.RTShadowPassOptions{
				Label:  "test_shadow",
				Width:  w,
				Height: h,
			})
			if err != nil {
				t.Fatalf("NewRTShadowPass: %v", err)
			}
			defer func() { _ = shadowPass.Close() }()

			// Helper projecting world point (x, 0, z) to pixel coords.
			worldToPix := func(x, z float32) (int, int) {
				clip := vp.MulVec4(math3d.Vec4{X: x, Y: 0, Z: z, W: 1})
				ndcX := clip.X / clip.W
				ndcY := clip.Y / clip.W
				px := int(math.Floor(float64((ndcX*0.5 + 0.5) * float32(w))))
				py := int(math.Floor(float64((0.5 - ndcY*0.5) * float32(h))))
				return px, py
			}

			// Trace 2 directional lights simultaneously:
			// Light 0 (channel R): Mask 0x01 (sees opaque, alpha cutout; skips ShadowOff & Mask 0x02).
			// Light 1 (channel G): Mask 0x02 (sees ONLY Mask 0x02 blocker).
			enc := dev.BeginEncoder()
			if err := scene.Build(enc); err != nil {
				t.Fatalf("scene.Build: %v", err)
			}
			outTex, err := shadowPass.Execute(enc, render3d.RTShadowInput{
				Scene:               scene,
				Depth:               depthTex,
				Normal:              normalTex,
				NormalsInWorldSpace: true,
				InvViewProj:         invVP,
				InvView:             invView,
				CameraPos:           camPos,
				ReversedZ:           reversedZ,
				Lights: []render3d.RTShadowLight{
					{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, ShadowMask: 0x01},
					{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, ShadowMask: 0x02},
				},
				SamplesPerPixel: 1,
				Bias:            0.02,
			})
			if err != nil {
				t.Fatalf("RTShadowPass.Execute: %v", err)
			}
			dev.Submit(enc.Finish())

			pixels := rtReadRGBA16F(t, sr, outTex)
			sampleAt := func(x, z float32) [4]float32 {
				px, py := worldToPix(x, z)
				return pixels[py*int(w)+px]
			}

			// Open center (0, 0): both lights fully lit.
			open := sampleAt(0, 0)
			if !(open[0] >= 0.9) || !(open[1] >= 0.9) {
				t.Fatalf("open center visibility = %v, want (~1, ~1)", open)
			}
			// Under opaque blocker (-2, 0): light 0 shadowed, light 1 lit (mask 0x02 ignores mask 0x01).
			opaque := sampleAt(-2, 0)
			if !(opaque[0] <= 0.1) || !(opaque[1] >= 0.9) {
				t.Fatalf("under opaque blocker visibility = %v, want (0, 1)", opaque)
			}
			// Under AlphaMask opaque half (x=1.4, z=0): light 0 shadowed!
			alphaSolid := sampleAt(1.4, 0)
			if !(alphaSolid[0] <= 0.1) {
				t.Fatalf("under AlphaMask opaque half visibility = %v, want R < 0.1", alphaSolid)
			}
			// Under AlphaMask transparent cutout half (x=2.6, z=0): ray passes through -> lit!
			alphaHole := sampleAt(2.6, 0)
			if !(alphaHole[0] >= 0.9) {
				t.Fatalf("under AlphaMask transparent cutout visibility = %v, want R > 0.9", alphaHole)
			}
			// Under ShadowOff blocker (x=0, z=2.5): must remain lit!
			shadowOff := sampleAt(0, 2.5)
			if !(shadowOff[0] >= 0.9) {
				t.Fatalf("under ShadowOff blocker visibility = %v, want R > 0.9", shadowOff)
			}
			// Under Mask 0x02 blocker (x=0, z=-2.5): light 0 lit, light 1 shadowed!
			mask02 := sampleAt(0, -2.5)
			if !(mask02[0] >= 0.9) || !(mask02[1] <= 0.1) {
				t.Fatalf("under Mask 0x02 blocker visibility = %v, want (1, 0)", mask02)
			}

			// Also verify soft shadows (angular diameter > 0) + point/spot/area lights execute cleanly!
			shadowPass.BeginFrame()
			enc = dev.BeginEncoder()
			outSoft, err := shadowPass.Execute(enc, render3d.RTShadowInput{
				Scene:               scene,
				Depth:               depthTex,
				Normal:              normalTex,
				NormalsInWorldSpace: true,
				InvViewProj:         invVP,
				InvView:             invView,
				CameraPos:           camPos,
				ReversedZ:           reversedZ,
				Lights: []render3d.RTShadowLight{
					{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, AngularDiameter: 0.45, ShadowMask: 0x01},
					{Kind: render3d.RTShadowLightPoint, Position: math3d.Vec3{X: -2, Y: 4, Z: 0}, Radius: 0.3, Range: 12, ShadowMask: 0x01},
					{Kind: render3d.RTShadowLightSpot, Position: math3d.Vec3{X: -2, Y: 4, Z: 0}, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, OuterConeAngle: 0.9, Radius: 0.1, Range: 12, ShadowMask: 0x01},
					{Kind: render3d.RTShadowLightArea, Position: math3d.Vec3{X: -2, Y: 4, Z: 0}, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, Right: math3d.Vec3{X: 1, Y: 0, Z: 0}, Width: 1.0, Height: 1.0, AreaShape: render3d.AreaShapeDisk, Range: 12, ShadowMask: 0x01},
				},
				SamplesPerPixel: 8,
				Bias:            0.02,
				FrameIndex:      1,
			})
			if err != nil {
				t.Fatalf("RTShadowPass soft/multi-light Execute: %v", err)
			}
			dev.Submit(enc.Finish())

			softPix := rtReadRGBA16F(t, sr, outSoft)
			// Right on the opaque blocker boundary (x=-1.0, z=0), angular diameter produces partial penumbra.
			pxEdge, pyEdge := worldToPix(-1.0, 0)
			edgeVal := softPix[pyEdge*int(w)+pxEdge]
			if !(edgeVal[0] > 0.05) || !(edgeVal[0] < 0.95) {
				t.Fatalf("soft shadow edge visibility = %.3f, expected partial penumbra in (0.05, 0.95)", edgeVal[0])
			}
			// Directly under the blocker at (-2, 0), point, spot, and area lights should all be shadowed.
			pxBlk, pyBlk := worldToPix(-2, 0)
			blkVal := softPix[pyBlk*int(w)+pxBlk]
			if !(blkVal[1] <= 0.2) || !(blkVal[2] <= 0.2) || !(blkVal[3] <= 0.2) {
				t.Fatalf("point/spot/area shadow under blocker = %v, want < 0.2", blkVal)
			}
		})
	}

	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestRTReflectionPassOffScreenGeometryAndSkyMiss(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 24, 24
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// Camera at (0, 0, 4) looking at -Z toward a vertical glossy mirror at z = 0.
	camPos := math3d.Vec3{X: 0, Y: 0, Z: 4}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	proj := math3d.Perspective(math.Pi/2.5, 1.0, 0.2, 50.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	mirrorMesh := rtQuadMeshXY(4, 4, 0, 1) // facing +Z toward camera
	depthTex, normalTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
		{mesh: mirrorMesh, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normalTex.Close()
	}()

	scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "refl_scene"})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	defer func() { _ = scene.Close() }()

	hMirror, err := scene.RegisterMesh(mirrorMesh, render3d.RTBLASOptions{Label: "mirror"})
	if err != nil {
		t.Fatalf("RegisterMesh mirror: %v", err)
	}
	if _, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hMirror,
		Transform: math3d.Mat4Identity(),
		Material:  render3d.RTMaterialMeta{BaseColor: [4]float32{0.2, 0.2, 0.2, 1}, Roughness: 0.02},
	}); err != nil {
		t.Fatalf("AddInstance mirror: %v", err)
	}

	// Off-screen bright red-orange emissive panel BEHIND the camera at z = +8, left half (x in [-8.0, -0.5]).
	// Completely outside the camera view frustum — SSR cannot see it, only RT reflections can!
	offscreenPanel := rtQuadMeshXY(3.75, 6.0, 0, -1) // facing -Z toward mirror
	hPanel, err := scene.RegisterMesh(offscreenPanel, render3d.RTBLASOptions{Label: "offscreen_panel"})
	if err != nil {
		t.Fatalf("RegisterMesh panel: %v", err)
	}
	if _, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hPanel,
		Transform: math3d.Translate(math3d.Vec3{X: -4.25, Y: 0, Z: 8}),
		Material: render3d.RTMaterialMeta{
			BaseColor:   [4]float32{1.0, 0.2, 0.05, 1},
			Emissive:    [3]float32{1.0, 0.15, 0.02},
			DoubleSided: true,
		},
	}); err != nil {
		t.Fatalf("AddInstance offscreen panel: %v", err)
	}

	reflPass, err := render3d.NewRTReflectionPass(nil, dev, scene, render3d.RTReflectionPassOptions{
		Label:  "test_refl",
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTReflectionPass: %v", err)
	}
	defer func() { _ = reflPass.Close() }()

	enc := dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("scene.Build: %v", err)
	}
	outTex, err := reflPass.Execute(enc, render3d.RTReflectionInput{
		Scene:               scene,
		Depth:               depthTex,
		NormalRoughness:     normalTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		InvView:             invView,
		CameraPos:           camPos,
		MaxDistance:         40,
		RoughnessCutoff:     0.6,
		SamplesPerPixel:     1,
		Intensity:           1.0,
		FireflyClamp:        5.0,
		SkyZenithColor:      math3d.Vec3{X: 0.05, Y: 0.2, Z: 0.9},
		SkyHorizonColor:     math3d.Vec3{X: 0.1, Y: 0.3, Z: 0.85},
		SkyGroundColor:      math3d.Vec3{X: 0.05, Y: 0.2, Z: 0.8},
		SkyIntensity:        1.0,
	})
	if err != nil {
		t.Fatalf("RTReflectionPass.Execute: %v", err)
	}
	dev.Submit(enc.Finish())

	pixels := rtReadRGBA16F(t, sr, outTex)
	// Left side of mirror (x = w/4, y = h/2): reflects ray toward (-x, 0, +z) -> hits off-screen red panel behind camera!
	leftPix := pixels[int(h/2)*int(w)+int(w/4)]
	if !(leftPix[0] >= 0.7) || !(leftPix[0] > leftPix[2]*2.0) || !(leftPix[3] >= 0.9) {
		t.Fatalf("off-screen reflection pixel = %v, want strong red reflection from behind-camera panel", leftPix)
	}
	// Right side of mirror (x = 3*w/4, y = h/2): reflects ray toward (+x, 0, +z) -> misses all geometry -> blue sky fallback!
	rightPix := pixels[int(h/2)*int(w)+int(3*w/4)]
	if !(rightPix[2] >= 0.5) || !(rightPix[2] > rightPix[0]*2.0) || !(rightPix[3] >= 0.9) {
		t.Fatalf("sky-miss reflection pixel = %v, want blue sky fallback", rightPix)
	}

	_ = reflPass.Close()
	_ = scene.Close()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestRTAOPassOccludedCornerVsOpenPlane(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 24, 24
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	camPos := math3d.Vec3{X: 0, Y: 5, Z: 0.01}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	proj := math3d.Perspective(math.Pi/2.2, 1.0, 0.2, 40.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	floorMesh := rtQuadMeshXZ(6, 6, 0)
	depthTex, normalTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
		{mesh: floorMesh, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normalTex.Close()
	}()

	scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "rtao_scene"})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	defer func() { _ = scene.Close() }()

	hFloor, err := scene.RegisterMesh(floorMesh, render3d.RTBLASOptions{Label: "floor"})
	if err != nil {
		t.Fatalf("RegisterMesh floor: %v", err)
	}
	if _, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hFloor,
		Transform: math3d.Mat4Identity(),
	}); err != nil {
		t.Fatalf("AddInstance floor: %v", err)
	}

	// Build a tight 3-sided + ceiling box alcove around (-1.5, 0, 0) so the left side is heavily occluded,
	// while the right side (+2.0, 0, 0) is completely open sky above!
	wallX := rtQuadMeshYZ(1.5, 1.5, 0, 1)
	wallZ := rtQuadMeshXY(1.5, 1.5, 0, 1)
	roof := rtQuadMeshXZ(1.5, 1.5, 0)
	hWX, err := scene.RegisterMesh(wallX, render3d.RTBLASOptions{Label: "wx"})
	if err != nil {
		t.Fatalf("RegisterMesh wx: %v", err)
	}
	hWZ, err := scene.RegisterMesh(wallZ, render3d.RTBLASOptions{Label: "wz"})
	if err != nil {
		t.Fatalf("RegisterMesh wz: %v", err)
	}
	hRoof, err := scene.RegisterMesh(roof, render3d.RTBLASOptions{Label: "roof"})
	if err != nil {
		t.Fatalf("RegisterMesh roof: %v", err)
	}
	dsMat := render3d.RTMaterialMeta{BaseColor: [4]float32{0.5, 0.5, 0.5, 1}, DoubleSided: true}
	for _, inst := range []render3d.RTInstanceDesc{
		{BLAS: hWX, Transform: math3d.Translate(math3d.Vec3{X: -2.2, Y: 1.0, Z: 0}), Material: dsMat},
		{BLAS: hWZ, Transform: math3d.Translate(math3d.Vec3{X: -1.5, Y: 1.0, Z: -0.8}), Material: dsMat},
		{BLAS: hRoof, Transform: math3d.Translate(math3d.Vec3{X: -1.5, Y: 1.2, Z: 0}), Material: dsMat},
	} {
		if _, err := scene.AddInstance(inst); err != nil {
			t.Fatalf("AddInstance alcove: %v", err)
		}
	}

	aoPass, err := render3d.NewRTAOPass(nil, dev, scene, render3d.RTAOPassOptions{
		Label:  "test_rtao",
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTAOPass: %v", err)
	}
	defer func() { _ = aoPass.Close() }()

	enc := dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("scene.Build: %v", err)
	}
	outTex, err := aoPass.Execute(enc, render3d.RTAOInput{
		Scene:               scene,
		Depth:               depthTex,
		Normal:              normalTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		InvView:             invView,
		CameraPos:           camPos,
		Radius:              2.5,
		Bias:                0.02,
		SamplesPerPixel:     16,
		Intensity:           1.0,
		Power:               1.0,
		Falloff:             0.25,
	})
	if err != nil {
		t.Fatalf("RTAOPass.Execute: %v", err)
	}
	dev.Submit(enc.Finish())

	pixels := rtReadRGBA16F(t, sr, outTex)
	worldToPix := func(x, z float32) (int, int) {
		clip := vp.MulVec4(math3d.Vec4{X: x, Y: 0, Z: z, W: 1})
		px := int(math.Floor(float64((clip.X/clip.W*0.5 + 0.5) * float32(w))))
		py := int(math.Floor(float64((0.5 - clip.Y/clip.W*0.5) * float32(h))))
		return px, py
	}
	cx, cy := worldToPix(-1.5, 0)
	ox, oy := worldToPix(2.0, 0)
	aoCorner := pixels[cy*int(w)+cx][0]
	aoOpen := pixels[oy*int(w)+ox][0]
	if !(aoOpen >= 0.85) {
		t.Fatalf("open plane RTAO = %.3f, want >= 0.85", aoOpen)
	}
	if !(aoCorner < aoOpen-0.25) || !(aoCorner <= 0.6) {
		t.Fatalf("occluded corner RTAO = %.3f vs open = %.3f, want corner strongly darkened", aoCorner, aoOpen)
	}

	_ = aoPass.Close()
	_ = scene.Close()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestSVGFDenoiserVarianceReductionEdgePreservationAndLifecycle(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 24, 24
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	camPos := math3d.Vec3{X: 0, Y: 0, Z: 6}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	proj := math3d.Perspective(math.Pi/3, 1.0, 0.2, 50.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	// Sharp geometric depth discontinuity at x = 0:
	// Left plane at z = +2 (near, facing +Z), right plane at z = -4 (far, facing +Z).
	leftPlane := rtQuadMeshXY(4, 4, 2, 1)
	rightPlane := rtQuadMeshXY(6, 6, -4, 1)
	depthTex, normalTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
		{mesh: leftPlane, model: math3d.Translate(math3d.Vec3{X: -4, Y: 0, Z: 0})},
		{mesh: rightPlane, model: math3d.Translate(math3d.Vec3{X: 6, Y: 0, Z: 0})},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normalTex.Close()
	}()

	noisyTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  w,
		Height: h,
		Format: gpu.FormatRGBA16Float,
		Usage:  gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture noisy: %v", err)
	}
	defer func() { _ = noisyTex.Close() }()

	velTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width:  w,
		Height: h,
		Format: gpu.FormatRGBA16Float,
		Usage:  gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture vel: %v", err)
	}
	defer func() { _ = velTex.Close() }()
	// Zero motion vector buffer.
	rtWriteRGBA16F(dev, velTex, make([][4]float32, int(w*h)))

	svgf, err := render3d.NewSVGFDenoiser(nil, dev, render3d.SVGFDenoiserOptions{
		Label:  "test_svgf",
		Width:  w,
		Height: h,
	})
	if err != nil {
		t.Fatalf("NewSVGFDenoiser: %v", err)
	}
	defer func() { _ = svgf.Close() }()

	makeNoisyFrame := func(frame int) [][4]float32 {
		pix := make([][4]float32, int(w*h))
		for y := range int(h) {
			for x := range int(w) {
				sign := float32(1)
				if (x+y+frame)%2 == 0 {
					sign = -1
				}
				// Alpha carries an independent signal (e.g. a packed 4th shadow light) that must survive denoising.
				if x < int(w/2) {
					v := 0.8 + sign*0.25
					pix[y*int(w)+x] = [4]float32{v, v, v, 0.6}
				} else {
					v := 0.1 + sign*0.04
					pix[y*int(w)+x] = [4]float32{v, v, v, 0.3}
				}
			}
		}
		return pix
	}

	regionStatsCh := func(pix [][4]float32, ch, x0, x1, y0, y1 int) (mean, variance float64) {
		var sum, sumSq float64
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				v := float64(pix[y*int(w)+x][ch])
				sum += v
				sumSq += v * v
				n++
			}
		}
		mean = sum / float64(n)
		variance = sumSq/float64(n) - mean*mean
		return mean, variance
	}
	regionStats := func(pix [][4]float32, x0, x1, y0, y1 int) (mean, variance float64) {
		return regionStatsCh(pix, 0, x0, x1, y0, y1)
	}

	noisy0 := makeNoisyFrame(0)
	_, rawVar := regionStats(noisy0, 2, int(w/2)-2, 4, int(h)-4)

	var outTex *gpu.Texture
	for f := range 6 {
		svgf.BeginFrame()
		rtWriteRGBA16F(dev, noisyTex, makeNoisyFrame(f))
		var vel *gpu.Texture
		if f >= 3 {
			vel = velTex // exercise both PrevViewProj (f<3) and Velocity buffer (f>=3)
		}
		enc := dev.BeginEncoder()
		outTex, err = svgf.Denoise(enc, render3d.SVGFInput{
			Noisy:               noisyTex,
			Depth:               depthTex,
			Normal:              normalTex,
			NormalsInWorldSpace: true,
			Velocity:            vel,
			InvViewProj:         invVP,
			PrevViewProj:        vp,
			InvView:             invView,
			CameraPos:           camPos,
			Iterations:          3,
		})
		if err != nil {
			t.Fatalf("SVGFDenoiser.Denoise frame %d: %v", f, err)
		}
		dev.Submit(enc.Finish())
	}

	denoised := rtReadRGBA16F(t, sr, outTex)
	leftMean, leftVar := regionStats(denoised, 2, int(w/2)-2, 4, int(h)-4)
	rightMean, _ := regionStats(denoised, int(w/2)+2, int(w)-2, 4, int(h)-4)

	if !(leftVar < rawVar*0.15) {
		t.Fatalf("SVGF did not sufficiently reduce variance: denoised=%.6f vs raw=%.6f", leftVar, rawVar)
	}
	// Edge preservation: near-left mean stays ~0.8 and far-right mean stays ~0.1 without blurring across the depth jump.
	if !(math.Abs(leftMean-0.8) <= 0.08) || !(math.Abs(rightMean-0.1) <= 0.08) {
		t.Fatalf("SVGF blurred across sharp depth edge: leftMean=%.3f (want ~0.8), rightMean=%.3f (want ~0.1)", leftMean, rightMean)
	}
	leftAlpha, _ := regionStatsCh(denoised, 3, 2, int(w/2)-2, 4, int(h)-4)
	rightAlpha, _ := regionStatsCh(denoised, 3, int(w/2)+2, int(w)-2, 4, int(h)-4)
	if !(math.Abs(leftAlpha-0.6) <= 0.03) || !(math.Abs(rightAlpha-0.3) <= 0.03) {
		t.Fatalf("SVGF lost the input alpha channel: leftAlpha=%.3f (want ~0.6), rightAlpha=%.3f (want ~0.3)", leftAlpha, rightAlpha)
	}

	// Test ResetHistory + immediate response to a new signal (disocclusion / camera cut).
	svgf.ResetHistory()
	svgf.BeginFrame()
	flat := make([][4]float32, int(w*h))
	for i := range flat {
		flat[i] = [4]float32{0.25, 0.25, 0.25, 1}
	}
	rtWriteRGBA16F(dev, noisyTex, flat)
	enc := dev.BeginEncoder()
	outTex, err = svgf.Denoise(enc, render3d.SVGFInput{
		Noisy:               noisyTex,
		Depth:               depthTex,
		Normal:              normalTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		PrevViewProj:        vp,
		InvView:             invView,
		CameraPos:           camPos,
		Iterations:          1,
	})
	if err != nil {
		t.Fatalf("SVGFDenoiser after ResetHistory: %v", err)
	}
	dev.Submit(enc.Finish())
	afterReset := rtReadRGBA16F(t, sr, outTex)
	resetMean, _ := regionStats(afterReset, 2, int(w/2)-2, 4, int(h)-4)
	if !(math.Abs(resetMean-0.25) <= 0.05) {
		t.Fatalf("SVGF ResetHistory retained stale history: got %.3f, want ~0.25", resetMean)
	}
	if resetAlpha, _ := regionStatsCh(afterReset, 3, 2, int(w/2)-2, 4, int(h)-4); !(math.Abs(resetAlpha-1) <= 0.02) {
		t.Fatalf("SVGF after ResetHistory alpha = %.3f, want ~1", resetAlpha)
	}

	// Test Resize + clean release.
	if err := svgf.Resize(16, 16); err != nil {
		t.Fatalf("SVGFDenoiser.Resize: %v", err)
	}
	if svgf.Width() != 16 || svgf.Height() != 16 {
		t.Fatalf("SVGF dimensions after Resize = %dx%d, want 16x16", svgf.Width(), svgf.Height())
	}
	svgf.BeginFrame()
	if err := svgf.Close(); err != nil {
		t.Fatalf("SVGFDenoiser.Close: %v", err)
	}
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestRayTracingUnsupportedFallbackSameEncoderAndScopeLifecycle(t *testing.T) {
	before := rtCountResources()

	// 1. Device without RayQuery -> ErrRayQueryUnsupported & automatic raster fallback.
	noRT := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth32Float, Features: &gpu.Features{Compute: true, StorageBuffers: true, StorageTextures: true, RayQuery: false}})
	defer noRT.Close()
	noRTDev := noRT.Device()

	if render3d.SupportsRayTracing(noRTDev) {
		t.Fatal("SupportsRayTracing should be false when RayQuery feature is disabled")
	}
	if got := render3d.SelectRayTracingBackend(noRTDev); got != render3d.RayTracingBackendRasterFallback {
		t.Fatalf("SelectRayTracingBackend = %v, want RasterFallback", got)
	}
	if _, err := render3d.NewRayTracingScene(nil, noRTDev, render3d.RayTracingSceneOptions{}); !errors.Is(err, render3d.ErrRayQueryUnsupported) {
		t.Fatalf("NewRayTracingScene without RayQuery = %v, want ErrRayQueryUnsupported", err)
	}
	if _, err := render3d.NewRTShadowPass(nil, noRTDev, nil, render3d.RTShadowPassOptions{Width: 8, Height: 8}); !errors.Is(err, render3d.ErrRayQueryUnsupported) {
		t.Fatalf("NewRTShadowPass without RayQuery = %v, want ErrRayQueryUnsupported", err)
	}
	if _, err := render3d.NewRTReflectionPass(nil, noRTDev, nil, render3d.RTReflectionPassOptions{Width: 8, Height: 8}); !errors.Is(err, render3d.ErrRayQueryUnsupported) {
		t.Fatalf("NewRTReflectionPass without RayQuery = %v, want ErrRayQueryUnsupported", err)
	}
	if _, err := render3d.NewRTAOPass(nil, noRTDev, nil, render3d.RTAOPassOptions{Width: 8, Height: 8}); !errors.Is(err, render3d.ErrRayQueryUnsupported) {
		t.Fatalf("NewRTAOPass without RayQuery = %v, want ErrRayQueryUnsupported", err)
	}

	fallbackPipe, err := render3d.NewRayTracingPipeline(nil, noRTDev, render3d.RayTracingPipelineOptions{
		Width:          16,
		Height:         16,
		EnableDenoiser: true,
	})
	if err != nil {
		t.Fatalf("NewRayTracingPipeline fallback: %v", err)
	}
	if fallbackPipe.Active() || fallbackPipe.Backend() != render3d.RayTracingBackendRasterFallback {
		t.Fatalf("fallback pipeline active=%v backend=%v, want false/RasterFallback", fallbackPipe.Active(), fallbackPipe.Backend())
	}
	ranRaster := false
	if err := fallbackPipe.RunOrFallback(
		func(*render3d.RayTracingPipeline) error {
			t.Fatal("should not run RT callback on fallback device")
			return nil
		},
		func() error { ranRaster = true; return nil },
	); err != nil {
		t.Fatalf("RunOrFallback: %v", err)
	}
	if !ranRaster {
		t.Fatal("expected raster fallback callback to execute")
	}
	_ = fallbackPipe.Close()

	// 2. Same-encoder multi-call uniform isolation + Scope.Run inside re-running core.Effect!
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	var (
		outerScope *core.Scope
		tick       *core.Signal[int]
		pipe       *render3d.RayTracingPipeline
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			_ = tick.Get()
			if pipe == nil {
				var pErr error
				pipe, pErr = render3d.NewRayTracingPipeline(outerScope, dev, render3d.RayTracingPipelineOptions{
					Label:          "effect_rt",
					Width:          16,
					Height:         16,
					EnableShadows:  true,
					EnableDenoiser: true,
				})
				if pErr != nil {
					t.Fatalf("NewRayTracingPipeline inside Effect: %v", pErr)
				}
			}
		})
		return nil
	})
	app.Settle()
	// Re-run the Effect: if resources had leaked onto the transient Effect scope,
	// they would have been destroyed here!
	app.Post(func() { tick.Set(1) })
	app.Settle()
	if !pipe.Active() || !pipe.Scene().Valid() || !pipe.Shadows().Valid() || !pipe.ShadowDenoiser().Valid() {
		t.Fatal("RayTracingPipeline resources were destroyed when enclosing Effect re-ran (Scope.Run violation)")
	}

	// Same-encoder multi-call: two distinct shadow dispatches into two outputs in ONE encoder!
	camPos := math3d.Vec3{X: 0, Y: 6, Z: 0.01}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	proj := math3d.Perspective(math.Pi/2.5, 1.0, 0.2, 40.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	floorMesh := rtQuadMeshXZ(6, 6, 0)
	depthTex, normalTex := rtRenderGBuffer(t, dev, 16, 16, vp, false, []rtDepthDraw{
		{mesh: floorMesh, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normalTex.Close()
	}()

	hBlocker, err := pipe.Scene().RegisterMesh(rtQuadMeshXZ(3, 3, 2), render3d.RTBLASOptions{Label: "blk"})
	if err != nil {
		t.Fatalf("RegisterMesh: %v", err)
	}
	if _, err := pipe.Scene().AddInstance(render3d.RTInstanceDesc{
		BLAS: hBlocker,
		Mask: 0x01,
	}); err != nil {
		t.Fatalf("AddInstance: %v", err)
	}

	outA, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: 16, Height: 16, Format: gpu.FormatRGBA16Float,
		Usage: gpu.TextureStorageBinding | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture outA: %v", err)
	}
	defer func() { _ = outA.Close() }()
	outB, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: 16, Height: 16, Format: gpu.FormatRGBA16Float,
		Usage: gpu.TextureStorageBinding | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture outB: %v", err)
	}
	defer func() { _ = outB.Close() }()

	enc := dev.BeginEncoder()
	if err := pipe.Scene().Build(enc); err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Dispatch A: Mask 0x01 -> shadowed (0.0)
	if _, err := pipe.Shadows().Execute(enc, render3d.RTShadowInput{
		Scene:               pipe.Scene(),
		Depth:               depthTex,
		Normal:              normalTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		InvView:             invView,
		CameraPos:           camPos,
		Lights:              []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, ShadowMask: 0x01}},
		Output:              outA,
	}); err != nil {
		t.Fatalf("Execute A: %v", err)
	}
	// Dispatch B (same encoder!): Mask 0x02 -> lit (1.0)
	if _, err := pipe.Shadows().Execute(enc, render3d.RTShadowInput{
		Scene:               pipe.Scene(),
		Depth:               depthTex,
		Normal:              normalTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		InvView:             invView,
		CameraPos:           camPos,
		Lights:              []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, ShadowMask: 0x02}},
		Output:              outB,
	}); err != nil {
		t.Fatalf("Execute B: %v", err)
	}
	dev.Submit(enc.Finish())

	pixA := rtReadRGBA16F(t, sr, outA)
	pixB := rtReadRGBA16F(t, sr, outB)
	centerA := pixA[8*16+8][0]
	centerB := pixB[8*16+8][0]
	if !(centerA <= 0.1) || !(centerB >= 0.9) {
		t.Fatalf("same-encoder multi-call uniform isolation failed: A=%.3f (want 0), B=%.3f (want 1)", centerA, centerB)
	}

	// Disposing outer scope must clean up EVERY tracked raytrace resource!
	app.Post(func() { outerScope.Dispose() })
	app.Settle()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources after outer scope disposal: got %d, want %d", got, before)
	}
}

func TestRTDepthDerivedNormalsBorderSilhouetteAndDistantForwardZ(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 16, 16
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	// 1. Viewport border normal reconstruction (Normal == nil) on a vertical +Z wall:
	//    Light points along -Z (toLight = +Z). If border pixels erroneously fell back to
	//    (0, 1, 0), dot(normal, toLight) would be 0.0 (shadowed/dark). With valid in-bounds
	//    neighbors, every perimeter pixel reconstructs +Z and reports lit (~1.0)!
	camPos := math3d.Vec3{X: 0, Y: 0, Z: 4}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	proj := math3d.Perspective(math.Pi/3, 1.0, 0.1, 100.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	wallMesh := rtQuadMeshXY(8, 8, 0, 1) // fills entire viewport
	depthTex, normTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
		{mesh: wallMesh, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normTex.Close()
	}()

	scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "border_rt"})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	defer func() { _ = scene.Close() }()
	hWall, err := scene.RegisterMesh(wallMesh, render3d.RTBLASOptions{Label: "wall"})
	if err != nil {
		t.Fatalf("RegisterMesh: %v", err)
	}
	if _, err := scene.AddInstance(render3d.RTInstanceDesc{BLAS: hWall}); err != nil {
		t.Fatalf("AddInstance: %v", err)
	}

	shadowPass, err := render3d.NewRTShadowPass(nil, dev, scene, render3d.RTShadowPassOptions{
		Label: "border_shadow", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTShadowPass: %v", err)
	}
	defer func() { _ = shadowPass.Close() }()

	enc := dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("scene.Build: %v", err)
	}
	outTex, err := shadowPass.Execute(enc, render3d.RTShadowInput{
		Scene:       scene,
		Depth:       depthTex,
		Normal:      nil, // force depth-derived normal reconstruction!
		InvViewProj: invVP,
		InvView:     invView,
		CameraPos:   camPos,
		Lights: []render3d.RTShadowLight{{
			Kind:      render3d.RTShadowLightDirectional,
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1}, // toLight = +Z
		}},
		SamplesPerPixel: 1,
		Bias:            0.02,
	})
	if err != nil {
		t.Fatalf("RTShadowPass border Execute: %v", err)
	}
	dev.Submit(enc.Finish())

	pix := rtReadRGBA16F(t, sr, outTex)
	borderCoords := [][2]int{
		{0, int(h / 2)},
		{int(w - 1), int(h / 2)},
		{int(w / 2), 0},
		{int(w / 2), int(h - 1)},
		{0, 0},
		{int(w - 1), int(h - 1)},
	}
	for _, c := range borderCoords {
		v := pix[c[1]*int(w)+c[0]][0]
		if !(v >= 0.9) {
			t.Fatalf("border pixel (%d,%d) depth-derived normal failed: visibility=%.3f, want >= 0.9", c[0], c[1], v)
		}
	}

	// 2. Infinite reversed-Z with a 1-pixel silhouette surrounded by sky (0.0):
	//    Neighbors are sky (0.0); must not produce bogus world pos or NaN and must fall back to view-facing (+Z).
	infProj := math3d.PerspectiveReversedZO(math.Pi/3, 1.0, 0.5, float32(math.Inf(1)))
	infVP := infProj.Mul(view)
	infInvVP, ok := infVP.Inverse()
	if !ok {
		t.Fatal("failed to invert infinite reversed-Z VP")
	}
	silDepth, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: w, Height: h, Format: gpu.FormatDepth32Float,
		Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture silDepth: %v", err)
	}
	defer func() { _ = silDepth.Close() }()
	// Clear to 0.0 (infinite reversed-Z sky), put a single finite depth pixel at center (8, 8).
	silRaw := make([]byte, int(w*h)*4)
	clipCenter := infVP.MulVec4(math3d.Vec4{X: 0, Y: 0, Z: 0, W: 1})
	centerD := clipCenter.Z / clipCenter.W
	binary.LittleEndian.PutUint32(silRaw[(8*int(w)+8)*4:], math.Float32bits(centerD))
	dev.WriteTextureMip(silDepth, 0, 0, silRaw, w*4)

	shadowPass.BeginFrame()
	enc = dev.BeginEncoder()
	outSil, err := shadowPass.Execute(enc, render3d.RTShadowInput{
		Scene:       scene,
		Depth:       silDepth,
		Normal:      nil,
		InvViewProj: infInvVP,
		InvView:     invView,
		CameraPos:   camPos,
		ReversedZ:   true,
		Lights: []render3d.RTShadowLight{{
			Kind:      render3d.RTShadowLightDirectional,
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
		}},
		SamplesPerPixel: 1,
		Bias:            0.02,
	})
	if err != nil {
		t.Fatalf("RTShadowPass infinite reversed-Z silhouette Execute: %v", err)
	}
	dev.Submit(enc.Finish())

	silPix := rtReadRGBA16F(t, sr, outSil)
	silVal := silPix[8*int(w)+8][0]
	if math.IsNaN(float64(silVal)) || math.IsInf(float64(silVal), 0) || !(silVal >= 0.9) {
		t.Fatalf("1px infinite reversed-Z silhouette pixel = %.3f, want finite >= 0.9", silVal)
	}

	// 3. Distant 600 m geometry under Perspective(fov, 1, 0.1, 1000) where forward-Z depth
	//    is ~0.999933 (> 0.9999): must NOT be classified as sky! Place a blocker at z=-595
	//    and verify the 600 m wall is shadowed (< 0.1).
	farProj := math3d.Perspective(math.Pi/3, 1.0, 0.1, 1000.0)
	farCam := math3d.Vec3{X: 0, Y: 0, Z: 0}
	farView := math3d.LookAt(farCam, math3d.Vec3{X: 0, Y: 0, Z: -1}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	farVP := farProj.Mul(farView)
	farInvVP, _ := farVP.Inverse()
	farInvView, _ := farView.Inverse()

	farWall := rtQuadMeshXY(500, 500, -600, 1)
	farDepth, farNorm := rtRenderGBuffer(t, dev, w, h, farVP, false, []rtDepthDraw{
		{mesh: farWall, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = farDepth.Close()
		_ = farNorm.Close()
	}()

	farScene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "far_rt"})
	if err != nil {
		t.Fatalf("NewRayTracingScene far: %v", err)
	}
	defer func() { _ = farScene.Close() }()
	hFarBlocker, err := farScene.RegisterMesh(rtQuadMeshXY(200, 200, -590, 1), render3d.RTBLASOptions{Label: "far_blk"})
	if err != nil {
		t.Fatalf("RegisterMesh far blocker: %v", err)
	}
	if _, err := farScene.AddInstance(render3d.RTInstanceDesc{
		BLAS:     hFarBlocker,
		Material: render3d.RTMaterialMeta{DoubleSided: true},
	}); err != nil {
		t.Fatalf("AddInstance far blocker: %v", err)
	}
	farPass, err := render3d.NewRTShadowPass(nil, dev, farScene, render3d.RTShadowPassOptions{
		Label: "far_shadow", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTShadowPass far: %v", err)
	}
	defer func() { _ = farPass.Close() }()

	enc = dev.BeginEncoder()
	if err := farScene.Build(enc); err != nil {
		t.Fatalf("farScene.Build: %v", err)
	}
	outFar, err := farPass.Execute(enc, render3d.RTShadowInput{
		Scene:               farScene,
		Depth:               farDepth,
		Normal:              farNorm,
		NormalsInWorldSpace: true,
		InvViewProj:         farInvVP,
		InvView:             farInvView,
		CameraPos:           farCam,
		Lights: []render3d.RTShadowLight{{
			Kind:      render3d.RTShadowLightDirectional,
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
		}},
		SamplesPerPixel: 1,
		Bias:            0.01,
	})
	if err != nil {
		t.Fatalf("RTShadowPass far Execute: %v", err)
	}
	dev.Submit(enc.Finish())

	farPix := rtReadRGBA16F(t, sr, outFar)
	if !(farPix[8*int(w)+8][0] <= 0.1) {
		t.Fatalf("600m forward-Z geometry was misclassified as sky: visibility=%.3f, want < 0.1", farPix[8*int(w)+8][0])
	}

	_ = farPass.Close()
	_ = farScene.Close()
	_ = shadowPass.Close()
	_ = scene.Close()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestSVGFForwardBackwardTranslationHDRNaNAndFailedResize(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 16, 16
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	svgf, err := render3d.NewSVGFDenoiser(nil, dev, render3d.SVGFDenoiserOptions{
		Label: "svgf_reg", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewSVGFDenoiser: %v", err)
	}
	defer func() { _ = svgf.Close() }()

	noisyTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: w, Height: h, Format: gpu.FormatRGBA16Float,
		Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture noisy: %v", err)
	}
	defer func() { _ = noisyTex.Close() }()

	// 1. Forward camera translation along Z (from z=6 -> z=4.5 -> z=3.5 -> z=2.5)
	//    with DisableSpatial=true so ONLY temporal accumulation can average the alternating
	//    signal 0.5 / 1.1 toward 0.8!
	wall := rtQuadMeshXY(8, 8, 0, 1)
	proj := math3d.Perspective(math.Pi/3, 1.0, 0.2, 50.0)
	camZs := []float32{6.0, 4.5, 3.5, 2.5}
	vals := []float32{0.5, 1.1, 0.5, 1.1}

	var prevVP math3d.Mat4
	var lastOut *gpu.Texture
	var lastDepth, lastNorm *gpu.Texture
	for i, cz := range camZs {
		camPos := math3d.Vec3{X: 0, Y: 0, Z: cz}
		view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
		vp := proj.Mul(view)
		invVP, _ := vp.Inverse()
		invView, _ := view.Inverse()
		if i == 0 {
			prevVP = vp
		}
		dTex, nTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
			{mesh: wall, model: math3d.Mat4Identity()},
		})
		if lastDepth != nil {
			_ = lastDepth.Close()
			_ = lastNorm.Close()
		}
		lastDepth, lastNorm = dTex, nTex

		framePix := make([][4]float32, int(w*h))
		for k := range framePix {
			framePix[k] = [4]float32{vals[i], vals[i], vals[i], 1}
		}
		rtWriteRGBA16F(dev, noisyTex, framePix)

		svgf.BeginFrame()
		enc := dev.BeginEncoder()
		lastOut, err = svgf.Denoise(enc, render3d.SVGFInput{
			Noisy:               noisyTex,
			Depth:               dTex,
			Normal:              nTex,
			NormalsInWorldSpace: true,
			InvViewProj:         invVP,
			PrevViewProj:        prevVP,
			InvView:             invView,
			CameraPos:           camPos,
			AlphaColor:          0.25,
			DisableSpatial:      true,
		})
		if err != nil {
			t.Fatalf("Denoise translation frame %d: %v", i, err)
		}
		dev.Submit(enc.Finish())
		prevVP = vp
	}
	defer func() {
		if lastDepth != nil {
			_ = lastDepth.Close()
			_ = lastNorm.Close()
		}
	}()

	transPix := rtReadRGBA16F(t, sr, lastOut)
	centerVal := transPix[8*int(w)+8][0]
	// Without temporal history preservation under forward Z translation, frame 3 output would equal 1.1.
	// With temporal accumulation preserved (4 frames alternating 0.5, 1.1, 0.5, 1.1), center must be well below 0.98.
	if !(centerVal <= 0.98) || !(centerVal >= 0.62) {
		t.Fatalf("SVGF dropped history during forward camera translation: center=%.3f (raw=1.1, expected blended near ~0.8)", centerVal)
	}

	// 2. HDR input (luma > 300) + NaN / +Inf / negative scrubbing without +Inf/NaN poisoning.
	svgf.ResetHistory()
	hdrPix := make([][4]float32, int(w*h))
	for i := range hdrPix {
		hdrPix[i] = [4]float32{400, 400, 400, 1}
	}
	hdrPix[4*int(w)+4] = [4]float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 1}
	hdrPix[5*int(w)+5] = [4]float32{-10, float32(math.NaN()), 400, 1}

	camPos := math3d.Vec3{X: 0, Y: 0, Z: camZs[len(camZs)-1]}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	for f := range 2 {
		svgf.BeginFrame()
		rtWriteRGBA16F(dev, noisyTex, hdrPix)
		enc := dev.BeginEncoder()
		lastOut, err = svgf.Denoise(enc, render3d.SVGFInput{
			Noisy:               noisyTex,
			Depth:               lastDepth,
			Normal:              lastNorm,
			NormalsInWorldSpace: true,
			InvViewProj:         invVP,
			PrevViewProj:        vp,
			InvView:             invView,
			CameraPos:           camPos,
			Iterations:          3,
		})
		if err != nil {
			t.Fatalf("Denoise HDR/NaN frame %d: %v", f, err)
		}
		dev.Submit(enc.Finish())
	}
	hdrOut := rtReadRGBA16F(t, sr, lastOut)
	for i, p := range hdrOut {
		for c := range 4 {
			if math.IsNaN(float64(p[c])) || math.IsInf(float64(p[c]), 0) || !(p[c] >= 0) {
				t.Fatalf("SVGF HDR/NaN output pixel %d channel %d = %v, want finite >= 0", i, c, p[c])
			}
		}
	}
	if !(hdrOut[8*int(w)+8][0] >= 300) {
		t.Fatalf("SVGF HDR center = %.1f, want >= 300 preserved", hdrOut[8*int(w)+8][0])
	}

	// 3. Transactional Resize failure (exceeds MaxTextureDimension2D): must leave denoiser valid & usable!
	if err := svgf.Resize(99999, 99999); err == nil {
		t.Fatal("expected Resize(99999, 99999) to fail")
	}
	if !svgf.Valid() || svgf.Width() != w || svgf.Height() != h {
		t.Fatalf("failed Resize bricked SVGF: valid=%v dims=%dx%d, want true %dx%d", svgf.Valid(), svgf.Width(), svgf.Height(), w, h)
	}
	svgf.BeginFrame()
	enc := dev.BeginEncoder()
	if _, err := svgf.Denoise(enc, render3d.SVGFInput{
		Noisy:               noisyTex,
		Depth:               lastDepth,
		Normal:              lastNorm,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		PrevViewProj:        vp,
		InvView:             invView,
		CameraPos:           camPos,
		Iterations:          1,
	}); err != nil {
		t.Fatalf("SVGF Denoise after failed Resize: %v", err)
	}
	dev.Submit(enc.Finish())

	// Also verify dimension mismatch and internal target aliasing are rejected.
	smallTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: 8, Height: 8, Format: gpu.FormatRGBA16Float, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture small: %v", err)
	}
	defer func() { _ = smallTex.Close() }()
	enc = dev.BeginEncoder()
	if _, err := svgf.Denoise(enc, render3d.SVGFInput{
		Noisy: smallTex, Depth: lastDepth, InvViewProj: invVP, CameraPos: camPos,
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("expected ErrInvalidRayTracing for SVGF dimension mismatch, got %v", err)
	}
	if _, err := svgf.Denoise(enc, render3d.SVGFInput{
		Noisy: svgf.Output(), Depth: lastDepth, InvViewProj: invVP, CameraPos: camPos,
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("expected ErrInvalidRayTracing for SVGF internal target aliasing, got %v", err)
	}
	if _, err := svgf.Denoise(enc, render3d.SVGFInput{
		Noisy: noisyTex, Depth: lastDepth, InvViewProj: invVP, CameraPos: math3d.Vec3{X: float32(math.NaN())},
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("expected ErrInvalidRayTracing for non-finite CameraPos, got %v", err)
	}
	dev.Submit(enc.Finish())

	_ = svgf.Close()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

func TestRTAlphaAtlasGutterSameEncoderUpdateBLASAndValidation(t *testing.T) {
	before := rtCountResources()
	const w, h uint32 = 24, 24
	sr := gpu.NewSoftwareRenderer(int(w), int(h), gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	camPos := math3d.Vec3{X: 0, Y: 8, Z: 0.01}
	view := math3d.LookAt(camPos, math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	proj := math3d.Perspective(math.Pi/2.2, 1.0, 0.2, 50.0)
	vp := proj.Mul(view)
	invVP, _ := vp.Inverse()
	invView, _ := view.Inverse()

	floorMesh := rtQuadMeshXZ(6, 6, 0)
	depthTex, normTex := rtRenderGBuffer(t, dev, w, h, vp, false, []rtDepthDraw{
		{mesh: floorMesh, model: math3d.Mat4Identity()},
	})
	defer func() {
		_ = depthTex.Close()
		_ = normTex.Close()
	}()

	scene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "reg_scene"})
	if err != nil {
		t.Fatalf("NewRayTracingScene: %v", err)
	}
	defer func() { _ = scene.Close() }()

	// 1. Packed adjacent alpha masks (all-255 opaque vs all-0 transparent) must have zero bilinear bleed!
	hQuad, err := scene.RegisterMesh(rtQuadMeshXZ(1, 1, 0), render3d.RTBLASOptions{Label: "quad"})
	if err != nil {
		t.Fatalf("RegisterMesh quad: %v", err)
	}
	opaqueMask := &render3d.RTAlphaMask{Width: 4, Height: 4, Alpha: make([]uint8, 16)}
	for i := range opaqueMask.Alpha {
		opaqueMask.Alpha[i] = 255
	}
	clearMask := &render3d.RTAlphaMask{Width: 4, Height: 4, Alpha: make([]uint8, 16)}

	// Helper returning exact world X on floor y=0 for pixel center (px+0.5, h/2+0.5).
	pixCenterWorldX := func(px int) float32 {
		ndcX := (float32(px)+0.5)/float32(w)*2.0 - 1.0
		ndcY := 1.0 - (float32(h/2)+0.5)/float32(h)*2.0
		pNear := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
		pFar := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
		n := math3d.Vec3{X: pNear.X / pNear.W, Y: pNear.Y / pNear.W, Z: pNear.Z / pNear.W}
		f := math3d.Vec3{X: pFar.X / pFar.W, Y: pFar.Y / pFar.W, Z: pFar.Z / pFar.W}
		tRay := -n.Y / (f.Y - n.Y)
		return n.X + (f.X-n.X)*tRay
	}

	// Place opaque mask so pixel px=9 hits right at u=0.99 (1% from right tile edge)
	// and clear mask so pixel px=14 hits right at u=0.01 (1% from left tile edge).
	const opaquePx, clearPx = 9, 14
	opaqueCenterX := pixCenterWorldX(opaquePx) - 0.98
	clearCenterX := pixCenterWorldX(clearPx) + 0.98

	idOpaque, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hQuad,
		Transform: math3d.Translate(math3d.Vec3{X: opaqueCenterX, Y: 2, Z: 0}),
		Material: render3d.RTMaterialMeta{
			AlphaMode:   render3d.AlphaMask,
			AlphaCutoff: 0.5,
			AlphaMask:   opaqueMask,
		},
	})
	if err != nil {
		t.Fatalf("AddInstance opaque mask: %v", err)
	}
	if _, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hQuad,
		Transform: math3d.Translate(math3d.Vec3{X: clearCenterX, Y: 2, Z: 0}),
		Material: render3d.RTMaterialMeta{
			AlphaMode:   render3d.AlphaMask,
			AlphaCutoff: 0.5,
			AlphaMask:   clearMask,
		},
	}); err != nil {
		t.Fatalf("AddInstance clear mask: %v", err)
	}

	shadowPass, err := render3d.NewRTShadowPass(nil, dev, scene, render3d.RTShadowPassOptions{
		Label: "reg_shadow", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTShadowPass: %v", err)
	}
	defer func() { _ = shadowPass.Close() }()

	worldToPix := func(x, z float32) (int, int) {
		clip := vp.MulVec4(math3d.Vec4{X: x, Y: 0, Z: z, W: 1})
		px := int(math.Floor(float64((clip.X/clip.W*0.5 + 0.5) * float32(w))))
		py := int(math.Floor(float64((0.5 - clip.Y/clip.W*0.5) * float32(h))))
		return px, py
	}

	enc := dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build alpha gutter: %v", err)
	}
	outTex, err := shadowPass.Execute(enc, render3d.RTShadowInput{
		Scene:               scene,
		Depth:               depthTex,
		Normal:              normTex,
		NormalsInWorldSpace: true,
		InvViewProj:         invVP,
		InvView:             invView,
		CameraPos:           camPos,
		Lights:              []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
		SamplesPerPixel:     1,
		Bias:                0.02,
	})
	if err != nil {
		t.Fatalf("Execute alpha gutter: %v", err)
	}
	dev.Submit(enc.Finish())

	pix := rtReadRGBA16F(t, sr, outTex)
	// Edge of opaque mask (u=0.99) must stay shadowed (<0.1),
	// and edge of clear mask (u=0.01) must stay lit (>0.9) with zero cross-tile bleed!
	row := int(h / 2)
	if !(pix[row*int(w)+opaquePx][0] <= 0.1) {
		t.Fatalf("opaque mask edge (u=0.99) bled transparent: vis=%.3f, want < 0.1", pix[row*int(w)+opaquePx][0])
	}
	if !(pix[row*int(w)+clearPx][0] >= 0.9) {
		t.Fatalf("transparent mask edge (u=0.01) bled opaque: vis=%.3f, want > 0.9", pix[row*int(w)+clearPx][0])
	}

	// Verify SetInstanceMaterial with identical material triggers 0 alpha-atlas rebuilds!
	rebuildsBefore := scene.AlphaAtlasRebuildCount()
	if err := scene.SetInstanceMaterial(idOpaque, render3d.RTMaterialMeta{
		AlphaMode:   render3d.AlphaMask,
		AlphaCutoff: 0.5,
		AlphaMask:   opaqueMask,
	}); err != nil {
		t.Fatalf("SetInstanceMaterial no-op: %v", err)
	}
	scene.BeginFrame()
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build after identical material: %v", err)
	}
	dev.Submit(enc.Finish())
	if scene.AlphaAtlasRebuildCount() != rebuildsBefore {
		t.Fatalf("identical SetInstanceMaterial rebuilt alpha atlas: %d -> %d", rebuildsBefore, scene.AlphaAtlasRebuildCount())
	}

	// Verify oversized alpha mask fails cleanly without clearing alphaDirty, and recovery works.
	maxDim := dev.Limits().MaxTextureDimension2D
	oversizedMask := &render3d.RTAlphaMask{Width: maxDim + 4, Height: 1, Alpha: make([]uint8, maxDim+4)}
	idBadMask, err := scene.AddInstance(render3d.RTInstanceDesc{
		BLAS: hQuad,
		Material: render3d.RTMaterialMeta{
			AlphaMode: render3d.AlphaMask,
			AlphaMask: oversizedMask,
		},
	})
	if err != nil {
		t.Fatalf("AddInstance oversized mask: %v", err)
	}
	scene.BeginFrame()
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err == nil {
		t.Fatal("expected Build to fail for alpha mask wider than MaxTextureDimension2D")
	}
	// A second Build without removing the bad mask must STILL fail (alphaDirty not erroneously cleared!).
	if err := scene.Build(enc); err == nil {
		t.Fatal("expected second Build with oversized alpha mask to still fail (alphaDirty stuck)")
	}
	dev.Submit(enc.Finish())
	scene.RemoveInstance(idBadMask)
	scene.BeginFrame()
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build recovery after removing oversized mask: %v", err)
	}
	dev.Submit(enc.Finish())

	// 2. Mask 0 <-> non-zero transition must force TLAS rebuild (Vulkan refit hazard fix).
	scene.BeginFrame()
	if err := scene.SetInstanceMask(idOpaque, 0); err != nil {
		t.Fatalf("SetInstanceMask(0): %v", err)
	}
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build mask->0: %v", err)
	}
	dev.Submit(enc.Finish())
	if !scene.LastTLASBuilt() || scene.LastTLASRefitted() {
		t.Fatalf("mask non-zero->0 must rebuild TLAS, got built=%v refit=%v", scene.LastTLASBuilt(), scene.LastTLASRefitted())
	}
	scene.BeginFrame()
	if err := scene.SetInstanceMask(idOpaque, 0xFF); err != nil {
		t.Fatalf("SetInstanceMask(0xFF): %v", err)
	}
	enc = dev.BeginEncoder()
	if err := scene.Build(enc); err != nil {
		t.Fatalf("Build 0->mask: %v", err)
	}
	dev.Submit(enc.Finish())
	if !scene.LastTLASBuilt() || scene.LastTLASRefitted() {
		t.Fatalf("mask 0->non-zero must rebuild TLAS, got built=%v refit=%v", scene.LastTLASBuilt(), scene.LastTLASRefitted())
	}

	// 3. Same-encoder Build -> Execute(outA) -> UpdateBLASMesh -> Build -> Execute(outB):
	//    UpdateBLASMesh mid-encoder must NOT clobber the earlier dispatch's vertex buffer!
	dynScene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "same_enc_dyn"})
	if err != nil {
		t.Fatalf("NewRayTracingScene dyn: %v", err)
	}
	defer func() { _ = dynScene.Close() }()
	hDyn, err := dynScene.RegisterMesh(rtQuadMeshXZ(2, 2, 2), render3d.RTBLASOptions{Label: "dyn_blk", Dynamic: true})
	if err != nil {
		t.Fatalf("RegisterMesh dyn: %v", err)
	}
	if _, err := dynScene.AddInstance(render3d.RTInstanceDesc{
		BLAS:     hDyn,
		Material: render3d.RTMaterialMeta{DoubleSided: true},
	}); err != nil {
		t.Fatalf("AddInstance dyn: %v", err)
	}
	dynPass, err := render3d.NewRTShadowPass(nil, dev, dynScene, render3d.RTShadowPassOptions{
		Label: "dyn_shadow", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTShadowPass dyn: %v", err)
	}
	defer func() { _ = dynPass.Close() }()

	outA, _ := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: w, Height: h, Format: gpu.FormatRGBA16Float, Usage: gpu.TextureStorageBinding | gpu.TextureCopySrc,
	})
	defer func() { _ = outA.Close() }()
	outB, _ := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: w, Height: h, Format: gpu.FormatRGBA16Float, Usage: gpu.TextureStorageBinding | gpu.TextureCopySrc,
	})
	defer func() { _ = outB.Close() }()

	movedAway := rtQuadMeshXZ(2, 2, 2)
	for i := range movedAway.Positions {
		movedAway.Positions[i].X += 20
	}

	enc = dev.BeginEncoder()
	if err := dynScene.Build(enc); err != nil {
		t.Fatalf("same-encoder Build #1: %v", err)
	}
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: depthTex, Normal: normTex, NormalsInWorldSpace: true,
		InvViewProj: invVP, InvView: invView, CameraPos: camPos,
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
		Output: outA,
	}); err != nil {
		t.Fatalf("same-encoder Execute #1: %v", err)
	}
	if err := dynScene.UpdateBLASMesh(hDyn, movedAway); err != nil {
		t.Fatalf("same-encoder UpdateBLASMesh: %v", err)
	}
	if err := dynScene.Build(enc); err != nil {
		t.Fatalf("same-encoder Build #2: %v", err)
	}
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: depthTex, Normal: normTex, NormalsInWorldSpace: true,
		InvViewProj: invVP, InvView: invView, CameraPos: camPos,
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
		Output: outB,
	}); err != nil {
		t.Fatalf("same-encoder Execute #2: %v", err)
	}
	dev.Submit(enc.Finish())

	pixA := rtReadRGBA16F(t, sr, outA)
	pixB := rtReadRGBA16F(t, sr, outB)
	midX, midY := worldToPix(0, 0)
	if !(pixA[midY*int(w)+midX][0] <= 0.1) || !(pixB[midY*int(w)+midX][0] >= 0.9) {
		t.Fatalf("same-encoder UpdateBLASMesh clobbered earlier dispatch: outA=%.3f (want 0), outB=%.3f (want 1)",
			pixA[midY*int(w)+midX][0], pixB[midY*int(w)+midX][0])
	}

	// 4. CullBackFaces honors DoubleSided / single-sided winding!
	//    rtQuadMeshXZ has upward +Y front-face normal (indices 0,2,1,0,3,2), so a ray
	//    shooting UP (+Y) from floor y=0 hits the BACK face of the quad at y=2!
	cullScene, err := render3d.NewRayTracingScene(nil, dev, render3d.RayTracingSceneOptions{Label: "cull_rt"})
	if err != nil {
		t.Fatalf("NewRayTracingScene cull: %v", err)
	}
	defer func() { _ = cullScene.Close() }()
	hCQuad, err := cullScene.RegisterMesh(rtQuadMeshXZ(1, 1, 0), render3d.RTBLASOptions{Label: "cquad"})
	if err != nil {
		t.Fatalf("RegisterMesh cquad: %v", err)
	}
	// Left (-2, 2, 0): single-sided (back-face culled when CullBackFaces=true).
	if _, err := cullScene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hCQuad,
		Transform: math3d.Translate(math3d.Vec3{X: -2, Y: 2, Z: 0}),
		Material:  render3d.RTMaterialMeta{DoubleSided: false},
	}); err != nil {
		t.Fatalf("AddInstance single-sided: %v", err)
	}
	// Right (+2, 2, 0): double-sided (hits even when CullBackFaces=true).
	if _, err := cullScene.AddInstance(render3d.RTInstanceDesc{
		BLAS:      hCQuad,
		Transform: math3d.Translate(math3d.Vec3{X: 2, Y: 2, Z: 0}),
		Material:  render3d.RTMaterialMeta{DoubleSided: true},
	}); err != nil {
		t.Fatalf("AddInstance double-sided: %v", err)
	}
	cullPass, err := render3d.NewRTShadowPass(nil, dev, cullScene, render3d.RTShadowPassOptions{
		Label: "cull_shadow", Width: w, Height: h,
	})
	if err != nil {
		t.Fatalf("NewRTShadowPass cull: %v", err)
	}
	defer func() { _ = cullPass.Close() }()
	enc = dev.BeginEncoder()
	if err := cullScene.Build(enc); err != nil {
		t.Fatalf("cullScene.Build: %v", err)
	}
	outCull, err := cullPass.Execute(enc, render3d.RTShadowInput{
		Scene: cullScene, Depth: depthTex, Normal: normTex, NormalsInWorldSpace: true,
		InvViewProj: invVP, InvView: invView, CameraPos: camPos,
		CullBackFaces: true,
		Lights:        []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
	})
	if err != nil {
		t.Fatalf("cullPass.Execute: %v", err)
	}
	dev.Submit(enc.Finish())
	cullPix := rtReadRGBA16F(t, sr, outCull)
	lx, ly := worldToPix(-2, 0)
	rx, ry := worldToPix(2, 0)
	if !(cullPix[ly*int(w)+lx][0] >= 0.9) || !(cullPix[ry*int(w)+rx][0] <= 0.1) {
		t.Fatalf("CullBackFaces/DoubleSided mismatch: singleSided=%.3f (want >0.9), doubleSided=%.3f (want <0.1)",
			cullPix[ly*int(w)+lx][0], cullPix[ry*int(w)+rx][0])
	}

	// 5. Validation & contract checks:
	//    a) Index topology mismatch in RegisterGPUMesh and UpdateBLASMesh.
	gmIndexed, err := render3d.UploadMesh(nil, dev, floorMesh, render3d.MeshUpload{Label: "gm_idx"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = gmIndexed.Close() }()
	badCPUMesh := floorMesh
	badCPUMesh.Indices = []uint32{0, 2, 1} // valid mesh, wrong index count (3 != 6)
	if _, err := dynScene.RegisterGPUMesh(gmIndexed, &badCPUMesh, render3d.RTBLASOptions{}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("RegisterGPUMesh index mismatch = %v, want ErrInvalidRayTracing", err)
	}
	if err := dynScene.UpdateBLASMesh(hDyn, badCPUMesh); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("UpdateBLASMesh index mismatch = %v, want ErrInvalidRayTracing", err)
	}

	//    b) RTMaterialFromPBR preserves explicit AlphaCutoff == 0.
	pbrZeroCutoff := render3d.Material{AlphaMode: render3d.AlphaMask, AlphaCutoff: 0}
	rtMeta := render3d.RTMaterialFromPBR(pbrZeroCutoff)
	if !rtMeta.HasAlphaCutoff || rtMeta.AlphaCutoff != 0 {
		t.Fatalf("RTMaterialFromPBR did not preserve explicit AlphaCutoff=0: has=%v cutoff=%v", rtMeta.HasAlphaCutoff, rtMeta.AlphaCutoff)
	}

	//    c) Dimension mismatch, aliasing, non-finite inputs, and t_min >= t_max guard.
	wrongTex, _ := dev.CreateTexture(nil, gpu.TextureDesc{
		Width: 8, Height: 8, Format: gpu.FormatDepth32Float, Usage: gpu.TextureSampled,
	})
	defer func() { _ = wrongTex.Close() }()
	enc = dev.BeginEncoder()
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: wrongTex, InvViewProj: invVP, CameraPos: camPos,
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("RTShadowPass dim mismatch = %v, want ErrInvalidRayTracing", err)
	}
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: depthTex, Normal: outA, Output: outA, InvViewProj: invVP, CameraPos: camPos,
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("RTShadowPass aliasing = %v, want ErrInvalidRayTracing", err)
	}
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: depthTex, InvViewProj: invVP, CameraPos: math3d.Vec3{X: float32(math.Inf(1))},
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}}},
	}); !errors.Is(err, render3d.ErrInvalidRayTracing) {
		t.Fatalf("RTShadowPass non-finite CameraPos = %v, want ErrInvalidRayTracing", err)
	}
	// Tiny Range smaller than Bias must NOT trigger t_min >= t_max panic/error!
	if _, err := dynPass.Execute(enc, render3d.RTShadowInput{
		Scene: dynScene, Depth: depthTex, Normal: normTex, NormalsInWorldSpace: true,
		InvViewProj: invVP, InvView: invView, CameraPos: camPos, Bias: 0.5,
		Lights: []render3d.RTShadowLight{{Kind: render3d.RTShadowLightDirectional, Direction: math3d.Vec3{X: 0, Y: -1, Z: 0}, Range: 0.01}},
	}); err != nil {
		t.Fatalf("RTShadowPass tiny Range < Bias failed: %v", err)
	}
	dev.Submit(enc.Finish())

	_ = cullPass.Close()
	_ = cullScene.Close()
	_ = dynPass.Close()
	_ = dynScene.Close()
	_ = shadowPass.Close()
	_ = scene.Close()
	if got := rtCountResources(); got != before {
		t.Fatalf("leaked raytrace resources: got %d, want %d", got, before)
	}
}

package render3d_test

import (
	"encoding/binary"
	"errors"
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

const cubeSampleTestWGSL = `
struct SampleParams {
	dir: vec4<f32>,
	lod: vec4<f32>,
}

@group(0) @binding(0) var<uniform> params: SampleParams;
@group(0) @binding(1) var cube_tex: texture_cube<f32>;
@group(0) @binding(2) var cube_samp: sampler;

struct VSOut {
	@builtin(position) pos: vec4<f32>,
}

@vertex
fn vs_main(@builtin(vertex_index) vid: u32) -> VSOut {
	var out: VSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.pos = vec4<f32>(x, y, 0.0, 1.0);
	return out;
}

@fragment
fn fs_main(_in: VSOut) -> @location(0) vec4<f32> {
	let d = normalize(params.dir.xyz);
	let c = textureSampleLevel(cube_tex, cube_samp, d, params.lod.x);
	return vec4<f32>(c.rgb, 1.0);
}
`

func sampleGPUCubemapDirection(t *testing.T, sr *gpu.SoftwareRenderer, cube *render3d.GPUCubemap, dir math3d.Vec3, lod float32) [3]float32 {
	t.Helper()
	dev := sr.Device()
	mod, err := gpu.CompileWGSL(cubeSampleTestWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	layout, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
			{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	defer func() { _ = layout.Close() }()

	var rawParams [32]byte
	binary.LittleEndian.PutUint32(rawParams[0:4], math.Float32bits(dir.X))
	binary.LittleEndian.PutUint32(rawParams[4:8], math.Float32bits(dir.Y))
	binary.LittleEndian.PutUint32(rawParams[8:12], math.Float32bits(dir.Z))
	binary.LittleEndian.PutUint32(rawParams[16:20], math.Float32bits(lod))

	uBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Size:  32,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  rawParams[:],
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	defer func() { _ = uBuf.Close() }()

	bg, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: uBuf, Size: 32},
			{Binding: 1, Texture: cube.Texture()},
			{Binding: 2, Sampler: cube.Sampler()},
		},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	defer func() { _ = bg.Close() }()

	outFmt := gpu.FormatRGBA16Float
	if !dev.SupportsFormat(outFmt) {
		outFmt = gpu.FormatRGBA8Unorm
	}
	outTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Dimension: gpu.Dim2D,
		Width:     1,
		Height:    1,
		Layers:    1,
		MipLevels: 1,
		Format:    outFmt,
		Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture out: %v", err)
	}
	defer func() { _ = outTex.Close() }()

	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:    gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:  gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:   []*gpu.BindGroupLayout{layout},
		Primitive: gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		Targets:   []gpu.ColorTargetState{{Format: outFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: outTex,
			LoadOp:  gpu.LoadClear,
			StoreOp: gpu.StoreStore,
		}},
	})
	pass.SetViewport(0, 0, 1, 1, 0, 1)
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.Draw(3, 0)
	pass.End()
	dev.Submit(enc.Finish())

	var got []byte
	var readErr error
	dev.ReadTexture(outTex, gpu.TextureRegion{Width: 1, Height: 1}, func(raw []byte, err error) {
		readErr = err
		got = append([]byte(nil), raw...)
	})
	sr.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	if outFmt == gpu.FormatRGBA16Float {
		return [3]float32{
			render3d.HalfToFloat32(binary.LittleEndian.Uint16(got[0:2])),
			render3d.HalfToFloat32(binary.LittleEndian.Uint16(got[2:4])),
			render3d.HalfToFloat32(binary.LittleEndian.Uint16(got[4:6])),
		}
	}
	return [3]float32{
		float32(got[0]) / 255.0,
		float32(got[1]) / 255.0,
		float32(got[2]) / 255.0,
	}
}

func TestCubeRenderTargetSixFacesSingleEncoder(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format gpu.TextureFormat
	}{
		{name: "RGBA16Float", format: gpu.FormatRGBA16Float},
		{name: "RGBA8Unorm", format: gpu.FormatRGBA8Unorm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			beforeRes := len(render3d.Resources())
			rt, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
				Label:       "test.cube_rt." + tc.name,
				Size:        8,
				ColorFormat: tc.format,
				DepthFormat: gpu.FormatDepth24Plus,
				MipLevels:   1,
			})
			if err != nil {
				t.Fatalf("NewCubeRenderTarget: %v", err)
			}
			defer func() { _ = rt.Close() }()

			if rt.ColorFormat() != tc.format {
				t.Fatalf("ColorFormat = %s, want %s", rt.ColorFormat(), tc.format)
			}
			if rt.DepthTexture() == nil || !rt.DepthTexture().Valid() {
				t.Fatal("expected valid shared depth texture")
			}
			if len(render3d.Resources()) <= beforeRes {
				t.Fatalf("expected Resources() to track CubeRenderTarget allocations")
			}

			// Non-owning GPUCubemap view must not close the owning target.
			view := rt.GPUCubemap()
			if !view.Valid() {
				t.Fatal("expected valid non-owning GPUCubemap view")
			}
			if err := view.Close(); err != nil {
				t.Fatalf("non-owning GPUCubemap.Close: %v", err)
			}
			if !rt.Valid() || !view.Valid() {
				t.Fatal("closing non-owning GPUCubemap must not invalidate CubeRenderTarget")
			}

			// Clear all 6 faces with distinct colors inside ONE single command encoder (zero ReadTexture).
			faceColors := [6]color.RGBA{
				gpu.CubeFacePosX: {R: 255, G: 0, B: 0, A: 255},   // +X Red
				gpu.CubeFaceNegX: {R: 0, G: 255, B: 0, A: 255},   // -X Green
				gpu.CubeFacePosY: {R: 0, G: 0, B: 255, A: 255},   // +Y Blue
				gpu.CubeFaceNegY: {R: 255, G: 255, B: 0, A: 255}, // -Y Yellow
				gpu.CubeFacePosZ: {R: 0, G: 255, B: 255, A: 255}, // +Z Cyan
				gpu.CubeFaceNegZ: {R: 255, G: 0, B: 255, A: 255}, // -Z Magenta
			}
			enc := dev.BeginEncoder()
			for f := range 6 {
				pass := enc.BeginRenderPass(rt.RenderPassDesc(f, faceColors[f], rt.DefaultClearDepth()))
				pass.End()
			}
			dev.Submit(enc.Finish())

			dirs := [6]math3d.Vec3{
				gpu.CubeFacePosX: {X: 1},
				gpu.CubeFaceNegX: {X: -1},
				gpu.CubeFacePosY: {Y: 1},
				gpu.CubeFaceNegY: {Y: -1},
				gpu.CubeFacePosZ: {Z: 1},
				gpu.CubeFaceNegZ: {Z: -1},
			}
			for f := range 6 {
				got := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), dirs[f], 0)
				want := [3]float32{
					float32(faceColors[f].R) / 255.0,
					float32(faceColors[f].G) / 255.0,
					float32(faceColors[f].B) / 255.0,
				}
				for ch := range 3 {
					if !(math.Abs(float64(got[ch]-want[ch])) <= 0.03) {
						t.Fatalf("face %d (%v) ch %d = %.3f, want %.3f (got=%v)", f, dirs[f], ch, got[ch], want[ch], got)
					}
				}
			}

			// Resize mid-frame defers retirement until BeginFrame, and Close releases all tracked resources.
			if err := rt.Resize(16); err != nil {
				t.Fatalf("Resize(16): %v", err)
			}
			if rt.Size() != 16 {
				t.Fatalf("Size after Resize = %d, want 16", rt.Size())
			}
			rt.BeginFrame()
			if err := rt.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
			if rt.Valid() {
				t.Fatal("CubeRenderTarget still valid after Close")
			}
			if len(render3d.Resources()) != beforeRes {
				t.Fatalf("Resources() leaked after Close: got %d, want %d", len(render3d.Resources()), beforeRes)
			}
		})
	}
}

func TestCubeCameraOrientationOffCenterAndAmortization(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	rt, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.cube_cam",
		Size:        16,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth24Plus,
		MipLevels:   1,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget: %v", err)
	}
	defer func() { _ = rt.Close() }()

	quad, err := render3d.UploadMesh(nil, dev, probeQuadMesh(1.5), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh quad: %v", err)
	}
	defer func() { _ = quad.Close() }()

	smallQuad, err := render3d.UploadMesh(nil, dev, probeQuadMesh(0.45), render3d.MeshUpload{Label: "small_quad"})
	if err != nil {
		t.Fatalf("UploadMesh smallQuad: %v", err)
	}
	defer func() { _ = smallQuad.Close() }()

	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer func() { _ = lightBuf.Close() }()

	// Six per-face CameraBuffers so all 6 faces render inside ONE command encoder without clobbering.
	var camBufs [6]*render3d.CameraBuffer
	for f := range 6 {
		cb, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer %d: %v", f, err)
		}
		defer func(b *render3d.CameraBuffer) { _ = b.Close() }(cb)
		camBufs[f] = cb
	}

	// Single-sided FrontCCW + CullBack emissive quads facing the origin:
	// 1. Bright HDR red marker in upper-right quadrant of +X face: (+2, +1, -0.8) facing -X.
	//    In canonical cubemap coordinates for +X, (+Y is top v<0.5, -Z is right u>0.5).
	// 2. Bright HDR green wall on +Y ceiling at (0, +2, 0) facing -Y.
	// 3. Bright HDR blue wall on +Z at (0, 0, +2) facing -Z.
	redMarker, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(
		math3d.Translate(math3d.Vec3{X: 2, Y: 1, Z: -0.8}).Mul(math3d.RotateY(-math.Pi/2)),
		render3d.PBRMaterial{Emissive: math3d.Vec3{X: 4.0, Y: 0.1, Z: 0.1}},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer redMarker: %v", err)
	}
	defer func() { _ = redMarker.Close() }()

	greenCeiling, err := render3d.NewPBRDrawBuffer(nil, dev, redMarker.Layout(), render3d.NewPBRDrawUniform(
		math3d.Translate(math3d.Vec3{Y: 2}).Mul(math3d.RotateX(math.Pi/2)),
		render3d.PBRMaterial{Emissive: math3d.Vec3{X: 0.1, Y: 3.0, Z: 0.1}},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer greenCeiling: %v", err)
	}
	defer func() { _ = greenCeiling.Close() }()

	blueWallZ, err := render3d.NewPBRDrawBuffer(nil, dev, redMarker.Layout(), render3d.NewPBRDrawUniform(
		math3d.Translate(math3d.Vec3{Z: 2}).Mul(math3d.RotateY(math.Pi)),
		render3d.PBRMaterial{Emissive: math3d.Vec3{X: 0.1, Y: 0.1, Z: 2.5}},
	), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer blueWallZ: %v", err)
	}
	defer func() { _ = blueWallZ.Close() }()

	pipe, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBufs[0].Layout(), lightBuf.Layout(), redMarker.Layout(), render3d.LitPBRPipelineOptions{
		ColorFormat:  gpu.FormatRGBA16Float,
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	cubeCam := render3d.NewCubeCamera(render3d.CubeCameraOptions{
		Position: math3d.Vec3Zero(),
		Near:     0.1,
		Far:      50,
	})

	// Capture all 6 faces inside ONE single command encoder with zero ReadTexture calls.
	enc := dev.BeginEncoder()
	err = cubeCam.Update(enc, rt, color.RGBA{R: 0, G: 0, B: 0, A: 255}, func(pass *gpu.RenderPass, face gpu.CubeFace, cam render3d.CameraUniform) {
		camBufs[face].Write(cam)
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBufs[face].BindGroup())
		lightBuf.Bind(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, redMarker.BindGroup())
		smallQuad.Draw(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, greenCeiling.BindGroup())
		quad.Draw(pass)
		pass.SetBindGroup(render3d.PBRDrawGroup, blueWallZ.BindGroup())
		quad.Draw(pass)
	})
	if err != nil {
		t.Fatalf("CubeCamera.Update: %v", err)
	}
	dev.Submit(enc.Finish())

	// Verify HDR values (> 1.0) and exact 3D orientation (not Y-flipped, not X-mirrored, CCW not culled!).
	hitRed := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), math3d.Vec3{X: 2, Y: 1, Z: -0.8}, 0)
	if !(hitRed[0] > 3.0 && hitRed[1] < 0.3 && hitRed[2] < 0.3) {
		t.Fatalf("direction (+2,+1,-0.8) = %v, want HDR red (~4.0, 0.1, 0.1)", hitRed)
	}
	// Y-mirrored direction (+2, -1, -0.8) must be dark (proves vertical orientation is exact, not upside-down!).
	missRedY := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), math3d.Vec3{X: 2, Y: -1, Z: -0.8}, 0)
	if !(missRedY[0] <= 0.25) {
		t.Fatalf("Y-mirrored direction (+2,-1,-0.8) = %v, want dark (vertical orientation flipped!)", missRedY)
	}
	// Z-mirrored direction (+2, +1, +0.8) must be dark (proves horizontal handedness is exact!).
	missRedZ := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), math3d.Vec3{X: 2, Y: 1, Z: 0.8}, 0)
	if !(missRedZ[0] <= 0.25) {
		t.Fatalf("Z-mirrored direction (+2,+1,+0.8) = %v, want dark (horizontal orientation mirrored!)", missRedZ)
	}
	// +Y ceiling and +Z wall.
	hitGreen := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), math3d.Vec3{Y: 1}, 0)
	if !(hitGreen[1] > 2.2 && hitGreen[0] < 0.3) {
		t.Fatalf("direction +Y = %v, want HDR green (~3.0)", hitGreen)
	}
	hitBlue := sampleGPUCubemapDirection(t, sr, rt.GPUCubemap(), math3d.Vec3{Z: 1}, 0)
	if !(hitBlue[2] > 2.0 && hitBlue[0] < 0.3) {
		t.Fatalf("direction +Z = %v, want HDR blue (~2.5)", hitBlue)
	}

	// Test 1-face-per-frame amortization via UpdateNextFace.
	cubeCam.ResetFaceCursor()
	seen := [6]bool{}
	for step := range 6 {
		enc := dev.BeginEncoder()
		f, err := cubeCam.UpdateNextFace(enc, rt, color.RGBA{R: uint8(step * 40), G: 20, B: 20, A: 255}, func(_ *gpu.RenderPass, _ gpu.CubeFace, _ render3d.CameraUniform) {})
		if err != nil {
			t.Fatalf("UpdateNextFace step %d: %v", step, err)
		}
		dev.Submit(enc.Finish())
		if int(f) != step {
			t.Fatalf("UpdateNextFace step %d returned face %d, want %d", step, f, step)
		}
		seen[f] = true
	}
	for f, ok := range seen {
		if !ok {
			t.Fatalf("face %d never visited by UpdateNextFace", f)
		}
	}
	if cubeCam.NextFace() != gpu.CubeFacePosX {
		t.Fatalf("NextFace after 6 steps = %d, want CubeFacePosX", cubeCam.NextFace())
	}

	// Verify ReversedZ projection produces near -> 1, far -> 0.
	cubeCam.SetReversedZ(true)
	_, projRev := cubeCam.FaceViewProj(gpu.CubeFacePosZ)
	nearClip := projRev.MulVec4(math3d.Vec4{Z: -cubeCam.Near(), W: 1})
	farClip := projRev.MulVec4(math3d.Vec4{Z: -cubeCam.Far(), W: 1})
	if !(math.Abs(float64(nearClip.Z/nearClip.W-1.0)) <= 1e-4) {
		t.Fatalf("ReversedZ near depth = %v, want 1", nearClip.Z/nearClip.W)
	}
	if !(math.Abs(float64(farClip.Z/farClip.W)) <= 1e-4) {
		t.Fatalf("ReversedZ far depth = %v, want 0", farClip.Z/farClip.W)
	}
}

func TestGPUPMREMGeneratorMatchesCPUAndIncremental(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	studioCPU, err := render3d.StudioEnvironmentHDRCubemap(32)
	if err != nil {
		t.Fatalf("StudioEnvironmentHDRCubemap: %v", err)
	}
	cpuPrefiltered, err := render3d.PrefilterEnvironmentHDR(studioCPU, render3d.PrefilterOptions{
		BaseSize:    32,
		MipLevels:   5,
		SampleCount: 64,
	})
	if err != nil {
		t.Fatalf("PrefilterEnvironmentHDR: %v", err)
	}

	srcGPU, err := render3d.UploadCubemapHDR(nil, dev, studioCPU, render3d.CubemapUpload{
		Label:        "test.studio_src",
		Format:       gpu.FormatRGBA16Float,
		GenerateMips: true,
	})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	defer func() { _ = srcGPU.Close() }()

	dstRT, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.pmrem_dst",
		Size:        32,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   5,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget: %v", err)
	}
	defer func() { _ = dstRT.Close() }()

	gen, err := render3d.NewGPUPMREMGenerator(nil, dev, render3d.GPUPMREMOptions{
		Label:       "test.pmrem",
		SampleCount: 64,
	})
	if err != nil {
		t.Fatalf("NewGPUPMREMGenerator: %v", err)
	}
	defer func() { _ = gen.Close() }()

	// Full prefilter in one encoder.
	gen.BeginFrame()
	enc := dev.BeginEncoder()
	if err := gen.Prefilter(dev, enc, srcGPU, dstRT); err != nil {
		t.Fatalf("Prefilter: %v", err)
	}
	dev.Submit(enc.Finish())

	// Check mip 0 preserves bright overhead key softbox (> 5.0) and higher mips blur monotonically.
	upDir := math3d.Vec3{Y: 1}
	mip0 := sampleGPUCubemapDirection(t, sr, dstRT.GPUCubemap(), upDir, 0)
	mip2 := sampleGPUCubemapDirection(t, sr, dstRT.GPUCubemap(), upDir, 2)
	mip4 := sampleGPUCubemapDirection(t, sr, dstRT.GPUCubemap(), upDir, 4)
	if !(mip0[0] > 5.0) {
		t.Fatalf("mip 0 overhead softbox = %v, want sharp HDR peak > 5.0", mip0)
	}
	if !(mip0[0] > mip2[0] && mip2[0] > mip4[0]) {
		t.Fatalf("expected monotonic roughness blur from mip 0 -> 2 -> 4, got mip0=%v mip2=%v mip4=%v", mip0, mip2, mip4)
	}

	// Compare against CPU PrefilterEnvironmentHDR across cardinal directions and roughness mips.
	sampleDirs := []math3d.Vec3{
		{X: 1}, {X: -1}, {Y: 1}, {Y: -1}, {Z: 1}, {Z: -1},
		math3d.Vec3{X: 1, Y: 0.7, Z: 0.3}.Norm(),
	}
	for _, lod := range []float32{0, 1, 2, 3, 4} {
		for _, d := range sampleDirs {
			gpuVal := sampleGPUCubemapDirection(t, sr, dstRT.GPUCubemap(), d, lod)
			cpuVal := cpuPrefiltered.SampleLOD(d, lod)
			for ch := range 3 {
				diff := math.Abs(float64(gpuVal[ch] - cpuVal[ch]))
				tol := math.Max(0.18, 0.12*float64(cpuVal[ch]))
				if !(diff <= tol) {
					t.Fatalf("PMREM mismatch at lod=%v dir=%v ch=%d: gpu=%.3f cpu=%.3f (diff=%.3f tol=%.3f)",
						lod, d, ch, gpuVal[ch], cpuVal[ch], diff, tol)
				}
			}
		}
	}

	// Verify ReadIrradianceSH on coarsest mip produces finite positive irradiance matching CPU SH trend.
	cpuSH, err := render3d.ComputeIrradianceSHHDR(studioCPU)
	if err != nil {
		t.Fatalf("ComputeIrradianceSHHDR: %v", err)
	}
	var gotSH render3d.IrradianceSH
	var shErr error
	shDone := false
	render3d.ReadIrradianceSH(dev, dstRT, dstRT.MipLevels()-1, func(sh render3d.IrradianceSH, err error) {
		gotSH = sh
		shErr = err
		shDone = true
	})
	sr.WaitIdle()
	if !shDone || shErr != nil {
		t.Fatalf("ReadIrradianceSH: done=%v err=%v", shDone, shErr)
	}
	upIrr := gotSH.Evaluate(math3d.Vec3{Y: 1})
	downIrr := gotSH.Evaluate(math3d.Vec3{Y: -1})
	if !(upIrr[0] > 0.5 && downIrr[0] > 0.1 && upIrr[0] > downIrr[0]) {
		t.Fatalf("ReadIrradianceSH unexpected irradiance: up=%v down=%v (cpu up=%v)", upIrr, downIrr, cpuSH.Evaluate(math3d.Vec3{Y: 1}))
	}

	// Verify IrradianceSHFromFaceAverages.
	faceSH := render3d.IrradianceSHFromFaceAverages([6][3]float32{
		{1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1}, {1, 1, 1},
	})
	evalConst := faceSH.Evaluate(math3d.Vec3{Y: 1})
	if !(math.Abs(float64(evalConst[0])-math.Pi) <= 0.05) {
		t.Fatalf("uniform IrradianceSHFromFaceAverages = %v, want ~pi", evalConst)
	}

	// Incremental prefilter (1 slice per frame across all 6*5 = 30 slices) into a fresh target.
	incRT, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.pmrem_inc",
		Size:        32,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   5,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget inc: %v", err)
	}
	defer func() { _ = incRT.Close() }()

	gen.ResetIncremental()
	totalSlices := int(incRT.MipLevels()) * render3d.ProbeCubeFaceCount
	for step := range totalSlices {
		gen.BeginFrame()
		enc := dev.BeginEncoder()
		done, processed, err := gen.PrefilterNext(dev, enc, srcGPU, incRT, 1)
		if err != nil {
			t.Fatalf("PrefilterNext step %d: %v", step, err)
		}
		dev.Submit(enc.Finish())
		if processed != 1 {
			t.Fatalf("step %d processed = %d, want 1", step, processed)
		}
		wantDone := step == totalSlices-1
		if done != wantDone {
			t.Fatalf("step %d done = %v, want %v", step, done, wantDone)
		}
	}
	incUp := sampleGPUCubemapDirection(t, sr, incRT.GPUCubemap(), upDir, 2)
	if !(math.Abs(float64(incUp[0]-mip2[0])) <= 0.02) {
		t.Fatalf("incremental mip 2 = %v, want %v (full prefilter)", incUp, mip2)
	}
}

func TestStudioEnvironmentHDRCubemap(t *testing.T) {
	if _, err := render3d.StudioEnvironmentHDRCubemap(0); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("StudioEnvironmentHDRCubemap(0) = %v, want ErrInvalidCubemap", err)
	}

	cm1, err := render3d.StudioEnvironmentHDRCubemap(32)
	if err != nil {
		t.Fatalf("StudioEnvironmentHDRCubemap(32): %v", err)
	}
	if err := cm1.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	cm2, err := render3d.StudioEnvironmentHDRCubemap(32)
	if err != nil {
		t.Fatalf("StudioEnvironmentHDRCubemap(32) second: %v", err)
	}

	var maxVal float32
	minVal := float32(math.MaxFloat32)
	for f := range 6 {
		for i, c := range cm1.Faces[f] {
			if c != cm2.Faces[f][i] {
				t.Fatalf("non-deterministic texel face %d idx %d: %v != %v", f, i, c, cm2.Faces[f][i])
			}
			for ch := range 3 {
				minVal = min(minVal, c[ch])
				maxVal = max(maxVal, c[ch])
			}
		}
	}
	if !(minVal > 0) {
		t.Fatalf("expected strictly positive room bounce, min = %v", minVal)
	}
	if !(maxVal > 3.0) {
		t.Fatalf("expected HDR softbox peaks > 3.0, max = %v", maxVal)
	}

	// Overhead key softbox (+Y) must be brighter than floor (-Y).
	up := cm1.Sample(math3d.Vec3{Y: 1})
	down := cm1.Sample(math3d.Vec3{Y: -1})
	if !(up[0] > 4.0 && down[0] > 0.1 && down[0] < 1.0) {
		t.Fatalf("unexpected studio vertical profile: +Y=%v -Y=%v", up, down)
	}

	// Rotation 90 deg around Y maps +X softbox to -Z (or +Z depending on sign).
	rot := math3d.RotateY(math.Pi / 2)
	cmRot, err := render3d.StudioEnvironmentHDRCubemapRotated(32, rot)
	if err != nil {
		t.Fatalf("StudioEnvironmentHDRCubemapRotated: %v", err)
	}
	d := math3d.Vec3{X: 1, Y: 0.25, Z: 0.1}.Norm()
	rotD := rot.TransformDir(d)
	origSample := cm1.Sample(d)
	rotSample := cmRot.Sample(rotD)
	for ch := range 3 {
		if !(math.Abs(float64(origSample[ch]-rotSample[ch])) <= 0.08) {
			t.Fatalf("rotated studio ch %d = %v, want %v", ch, rotSample[ch], origSample[ch])
		}
	}
}

func TestCubeRenderTargetAndPMREMLiveGPUAndNoCompute(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts []nsgotest.Option
	}{
		{name: "Default"},
		{name: "NoGPUCompute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var (
				dev     *gpu.Device
				rt      *render3d.CubeRenderTarget
				pmrem   *render3d.GPUPMREMGenerator
				srcCube *render3d.GPUCubemap
				skyPipe *render3d.SkyboxPipeline
				skyBG   *gpu.BindGroup
				initErr error
				drawn   bool
			)
			opts := append([]nsgotest.Option{nsgotest.Size(32, 32), nsgotest.ManualFrames()}, tc.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "cube-pmrem-view",
					Style:       core.Style{Width: core.Pt(32), Height: core.Pt(32)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						dev = d
						studio, err := render3d.StudioEnvironmentHDRCubemap(16)
						if err != nil {
							initErr = err
							return
						}
						srcCube, err = render3d.UploadCubemapHDR(cx, d, studio, render3d.CubemapUpload{
							Label:        "live.studio",
							GenerateMips: true,
							Retained:     true,
						})
						if err != nil {
							initErr = err
							return
						}
						rt, err = render3d.NewCubeRenderTarget(cx, d, render3d.CubeRenderTargetOptions{
							Label:       "live.pmrem_rt",
							Size:        16,
							DepthFormat: gpu.FormatUndefined,
							MipLevels:   4,
							Retained:    true,
						})
						if err != nil {
							initErr = err
							return
						}
						pmrem, err = render3d.NewGPUPMREMGenerator(cx, d, render3d.GPUPMREMOptions{
							Label:       "live.pmrem",
							SampleCount: 16,
							Retained:    true,
						})
						if err != nil {
							initErr = err
							return
						}
						skyPipe, err = render3d.NewSkyboxPipeline(cx, d, render3d.SkyboxPipelineDesc{
							Label:       "live.sky",
							DepthFormat: gpu.FormatDepth24Plus,
							ToneMap:     true,
							Retained:    true,
						})
						if err != nil {
							initErr = err
							return
						}
						skyBG, err = skyPipe.BindCubemap(cx, rt.GPUCubemap())
						if err != nil {
							initErr = err
							return
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if initErr != nil || pmrem == nil || rt == nil || skyPipe == nil || skyBG == nil {
							return
						}
						pmrem.BeginFrame()
						rt.BeginFrame()
						if err := pmrem.Prefilter(frame.Device(), frame, srcCube, rt); err != nil {
							initErr = err
							return
						}
						// Look straight up (+Y) at mip 1 of the GPU-prefiltered studio environment.
						view := math3d.LookAt(math3d.Vec3Zero(), math3d.Vec3{Y: 1}, math3d.Vec3{Z: -1})
						proj := math3d.Perspective(math.Pi/2, 1, 0.1, 100)
						u := render3d.NewSkyboxUniformFromMatrices(view, proj)
						u.LOD = 1.0
						skyPipe.Write(u)
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{
								LoadOp:     gpu.LoadClear,
								StoreOp:    gpu.StoreStore,
								ClearColor: core.RGB(0x000000),
							}},
							DepthStencil: &gpu.DepthStencilAttachment{
								DepthLoadOp:  gpu.LoadClear,
								DepthStoreOp: gpu.StoreDiscard,
								ClearDepth:   1,
							},
						})
						skyPipe.Draw(pass, skyBG)
						pass.End()
						frame.Submit()
						drawn = true
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			app.Settle()
			if initErr != nil {
				t.Fatalf("live GPU PMREM error: %v", initErr)
			}
			if dev == nil || !drawn {
				t.Fatalf("live gpu.View did not draw (dev=%v drawn=%v)", dev != nil, drawn)
			}
			img, err := app.GPUReadPixels("id:cube-pmrem-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			px := img.RGBAAt(16, 16)
			// Tone-mapped HDR overhead softbox (> 4.0) should render bright neutral white (> 180).
			if px.R < 180 || px.G < 180 || px.B < 170 {
				t.Fatalf("live GPU PMREM rendered pixel = %v, want bright neutral softbox (>180)", px)
			}
		})
	}
}

func TestCubeCameraFaceSceneCameraMatchesFaceViewProj(t *testing.T) {
	for _, reversedZ := range []bool{false, true} {
		cubeCam := render3d.NewCubeCamera(render3d.CubeCameraOptions{
			Position:  math3d.Vec3{X: 1.5, Y: -2, Z: 3.25},
			Near:      0.2,
			Far:       80,
			ReversedZ: reversedZ,
		})
		for f := range render3d.ProbeCubeFaceCount {
			face := gpu.CubeFace(f)
			wantView, wantProj := cubeCam.FaceViewProj(face)
			cam := cubeCam.FaceSceneCamera(face)
			gotProj := cam.ProjMatrix()
			gotView := cam.ViewMatrix()
			if cam.Projection.ReversedZ != reversedZ {
				t.Fatalf("reversedZ=%v face=%d: cam.Projection.ReversedZ = %v", reversedZ, f, cam.Projection.ReversedZ)
			}
			for i := range 16 {
				if !(math.Abs(float64(gotProj[i]-wantProj[i])) <= 1e-5) {
					t.Fatalf("reversedZ=%v face=%d proj[%d] = %v, want %v", reversedZ, f, i, gotProj[i], wantProj[i])
				}
				if !(math.Abs(float64(gotView[i]-wantView[i])) <= 1e-5) {
					t.Fatalf("reversedZ=%v face=%d view[%d] = %v, want %v", reversedZ, f, i, gotView[i], wantView[i])
				}
			}
		}
	}
}

func TestGPUPMREMUnframedMultipleSlicesAndBoundedRetirement(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	beforeRes := len(render3d.Resources())

	// Build two distinct-face HDR cubemaps so each face has a unique color.
	faceColorsA := [6][3]float32{
		gpu.CubeFacePosX: {2.0, 0.1, 0.1},
		gpu.CubeFaceNegX: {0.1, 2.0, 0.1},
		gpu.CubeFacePosY: {0.1, 0.1, 2.0},
		gpu.CubeFaceNegY: {2.0, 2.0, 0.1},
		gpu.CubeFacePosZ: {0.1, 2.0, 2.0},
		gpu.CubeFaceNegZ: {2.0, 0.1, 2.0},
	}
	makeCube := func(cols [6][3]float32) *render3d.HDRCubemap {
		cm, err := render3d.NewHDRCubemap(8)
		if err != nil {
			t.Fatalf("NewHDRCubemap: %v", err)
		}
		for f := range 6 {
			for i := range cm.Faces[f] {
				cm.Faces[f][i] = cols[f]
			}
		}
		return cm
	}
	srcA, err := render3d.UploadCubemapHDR(nil, dev, makeCube(faceColorsA), render3d.CubemapUpload{
		Label: "test.unframed_a", GenerateMips: true,
	})
	if err != nil {
		t.Fatalf("UploadCubemapHDR A: %v", err)
	}
	defer func() { _ = srcA.Close() }()

	faceColorsB := [6][3]float32{
		{0.5, 0.5, 0.5}, {0.5, 0.5, 0.5}, {0.5, 0.5, 0.5},
		{0.5, 0.5, 0.5}, {0.5, 0.5, 0.5}, {0.5, 0.5, 0.5},
	}
	srcB, err := render3d.UploadCubemapHDR(nil, dev, makeCube(faceColorsB), render3d.CubemapUpload{
		Label: "test.unframed_b", GenerateMips: true,
	})
	if err != nil {
		t.Fatalf("UploadCubemapHDR B: %v", err)
	}
	defer func() { _ = srcB.Close() }()

	dstRT, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.unframed_dst",
		Size:        8,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   3,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget: %v", err)
	}
	defer func() { _ = dstRT.Close() }()

	gen, err := render3d.NewGPUPMREMGenerator(nil, dev, render3d.GPUPMREMOptions{
		Label:       "test.unframed_gen",
		SampleCount: 16,
	})
	if err != nil {
		t.Fatalf("NewGPUPMREMGenerator: %v", err)
	}
	defer func() { _ = gen.Close() }()

	// Record all 6 faces of mip 0 into ONE encoder WITHOUT calling gen.BeginFrame().
	// Each slice must advance to its own dynamic uniform offset rather than clobbering slot 0.
	enc := dev.BeginEncoder()
	for f := range 6 {
		if err := gen.PrefilterSlice(dev, enc, srcA, dstRT, gpu.CubeFace(f), 0); err != nil {
			t.Fatalf("unframed PrefilterSlice face %d: %v", f, err)
		}
	}
	dev.Submit(enc.Finish())

	dirs := [6]math3d.Vec3{
		gpu.CubeFacePosX: {X: 1},
		gpu.CubeFaceNegX: {X: -1},
		gpu.CubeFacePosY: {Y: 1},
		gpu.CubeFaceNegY: {Y: -1},
		gpu.CubeFacePosZ: {Z: 1},
		gpu.CubeFaceNegZ: {Z: -1},
	}
	for f := range 6 {
		got := sampleGPUCubemapDirection(t, sr, dstRT.GPUCubemap(), dirs[f], 0)
		for ch := range 3 {
			if !(math.Abs(float64(got[ch]-faceColorsA[f][ch])) <= 0.1) {
				t.Fatalf("unframed face %d ch %d = %.3f, want %.3f (clobbered uniform slot?)", f, ch, got[ch], faceColorsA[f][ch])
			}
		}
	}

	// Stress unframed ring wrapping (> 256 slices) and bind group retirement (> 64 source swaps)
	// across multiple submissions without ever calling BeginFrame.
	for i := range 300 {
		src := srcA
		if i%2 == 1 {
			src = srcB
		}
		enc := dev.BeginEncoder()
		if err := gen.PrefilterSlice(dev, enc, src, dstRT, gpu.CubeFace(i%6), 0); err != nil {
			t.Fatalf("unframed stress slice %d: %v", i, err)
		}
		dev.Submit(enc.Finish())
	}
	sr.WaitIdle()

	// Ring buffer bytes must remain capped (initial 64 -> 128 -> 256 slots, never growing beyond 256).
	var pmremBufBytes uint64
	for _, r := range render3d.Resources() {
		if r.Owner == "gpu_pmrem" && r.Kind == render3d.GPUResourceBuffer {
			pmremBufBytes += r.Bytes
		}
	}
	align := uint64(max(dev.Limits().MinUniformBufferAlignment, 256))
	// At most 64 + 128 + 256 = 448 slots total even before retirement drains.
	if pmremBufBytes > 512*align {
		t.Fatalf("unframed PMREM ring grew unboundedly: bytes=%d (limit=%d)", pmremBufBytes, 512*align)
	}

	_ = gen.Close()
	_ = dstRT.Close()
	_ = srcA.Close()
	_ = srcB.Close()
	if len(render3d.Resources()) != beforeRes {
		t.Fatalf("Resources() leaked after unframed stress Close: got %d, want %d", len(render3d.Resources()), beforeRes)
	}
}

func TestCubeRenderTargetResizeAlwaysDefersAndTracksFlipPipeline(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	beforeRes := len(render3d.Resources())
	rt, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.resize_defer",
		Size:        8,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatDepth24Plus,
		MipLevels:   1,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget: %v", err)
	}

	// Capture once so flipPipe and faceScratch are created and tracked in Resources().
	cubeCam := render3d.NewCubeCamera(render3d.CubeCameraOptions{})
	enc := dev.BeginEncoder()
	if _, err := cubeCam.UpdateNextFace(enc, rt, color.RGBA{R: 255, G: 0, B: 0, A: 255}, func(_ *gpu.RenderPass, _ gpu.CubeFace, _ render3d.CameraUniform) {}); err != nil {
		t.Fatalf("UpdateNextFace: %v", err)
	}
	dev.Submit(enc.Finish())

	foundFlipPipe := false
	for _, r := range render3d.Resources() {
		if r.Owner == "cube_rt" && r.Kind == render3d.GPUResourcePipeline && r.Label == "test.resize_defer.flip" {
			foundFlipPipe = true
			break
		}
	}
	if !foundFlipPipe {
		t.Fatal("expected flipPipe to be tracked via trackGPUPipeline under owner cube_rt")
	}

	// Start a new frame where rt is NOT rendered into (only sampled via GPUCubemap), then Resize mid-frame.
	rt.BeginFrame()
	oldTex := rt.ColorTexture()
	oldView := rt.GPUCubemap()
	if err := rt.Resize(16); err != nil {
		t.Fatalf("Resize(16): %v", err)
	}
	if !oldTex.Valid() {
		t.Fatal("Resize closed old cubemap immediately even though a pass may still sample it in the current frame")
	}
	// Sampling oldView must still succeed before BeginFrame releases it.
	got := sampleGPUCubemapDirection(t, sr, oldView, math3d.Vec3{X: 1}, 0)
	if !(got[0] >= 0.8) || !(got[1] <= 0.1) {
		t.Fatalf("sampled deferred cubemap +X = %v, want red", got)
	}
	// BeginFrame flushes the retired cubemap.
	rt.BeginFrame()
	if oldTex.Valid() {
		t.Fatal("expected BeginFrame to close retired cubemap texture")
	}

	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if len(render3d.Resources()) != beforeRes {
		t.Fatalf("Resources() leaked after Resize + Close: got %d, want %d", len(render3d.Resources()), beforeRes)
	}

	// Also verify unframed repeated Resize calls stay bounded (cap = 4 retired targets).
	rt2, err := render3d.NewCubeRenderTarget(nil, dev, render3d.CubeRenderTargetOptions{
		Label:       "test.resize_unframed",
		Size:        4,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   1,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget rt2: %v", err)
	}
	for i := range 10 {
		sz := uint32(8)
		if i%2 == 1 {
			sz = 4
		}
		if err := rt2.Resize(sz); err != nil {
			t.Fatalf("unframed Resize %d: %v", i, err)
		}
	}
	cubeTexCount := 0
	for _, r := range render3d.Resources() {
		if r.Owner == "cube_rt" && r.Kind == render3d.GPUResourceTexture {
			cubeTexCount++
		}
	}
	// 1 active + at most 4 retired = 5 color textures.
	if cubeTexCount > 5 {
		t.Fatalf("unframed Resize retired textures grew beyond cap: count=%d (want <= 5)", cubeTexCount)
	}
	if err := rt2.Close(); err != nil {
		t.Fatalf("rt2.Close: %v", err)
	}
	if len(render3d.Resources()) != beforeRes {
		t.Fatalf("Resources() leaked after unframed Resize Close: got %d, want %d", len(render3d.Resources()), beforeRes)
	}
}

func TestGPUPMREMRejectsForeignDevice(t *testing.T) {
	sr1 := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr1.Close()
	dev1 := sr1.Device()

	sr2 := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr2.Close()
	dev2 := sr2.Device()

	studio, err := render3d.StudioEnvironmentHDRCubemap(8)
	if err != nil {
		t.Fatalf("StudioEnvironmentHDRCubemap: %v", err)
	}
	src, err := render3d.UploadCubemapHDR(nil, dev1, studio, render3d.CubemapUpload{Label: "foreign.src"})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	defer func() { _ = src.Close() }()

	dst, err := render3d.NewCubeRenderTarget(nil, dev1, render3d.CubeRenderTargetOptions{
		Label:       "foreign.dst",
		Size:        8,
		ColorFormat: gpu.FormatRGBA16Float,
		DepthFormat: gpu.FormatUndefined,
		MipLevels:   2,
	})
	if err != nil {
		t.Fatalf("NewCubeRenderTarget: %v", err)
	}
	defer func() { _ = dst.Close() }()

	gen, err := render3d.NewGPUPMREMGenerator(nil, dev1, render3d.GPUPMREMOptions{Label: "foreign.gen"})
	if err != nil {
		t.Fatalf("NewGPUPMREMGenerator: %v", err)
	}
	defer func() { _ = gen.Close() }()

	enc := dev1.BeginEncoder()
	if err := gen.Prefilter(dev2, enc, src, dst); !errors.Is(err, render3d.ErrInvalidGPUPMREM) {
		t.Fatalf("Prefilter(foreignDev) = %v, want ErrInvalidGPUPMREM", err)
	}
	if err := gen.PrefilterSlice(dev2, enc, src, dst, gpu.CubeFacePosX, 0); !errors.Is(err, render3d.ErrInvalidGPUPMREM) {
		t.Fatalf("PrefilterSlice(foreignDev) = %v, want ErrInvalidGPUPMREM", err)
	}
	if _, _, err := gen.PrefilterNext(dev2, enc, src, dst, 1); !errors.Is(err, render3d.ErrInvalidGPUPMREM) {
		t.Fatalf("PrefilterNext(foreignDev) = %v, want ErrInvalidGPUPMREM", err)
	}
	_ = enc.Finish()
}

func TestUpdateGPUCubemapHDRFillsPartialMips(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	makeSolid := func(size int, c [3]float32) *render3d.HDRCubemap {
		cm, err := render3d.NewHDRCubemap(size)
		if err != nil {
			t.Fatalf("NewHDRCubemap: %v", err)
		}
		for f := range 6 {
			for i := range cm.Faces[f] {
				cm.Faces[f][i] = c
			}
		}
		return cm
	}

	red := makeSolid(8, [3]float32{2.0, 0.0, 0.0})
	dst, err := render3d.UploadCubemapHDR(nil, dev, red, render3d.CubemapUpload{
		Label:        "test.partial_mips",
		Format:       gpu.FormatRGBA16Float,
		GenerateMips: true,
	})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	defer func() { _ = dst.Close() }()
	if dst.MipLevels() != 4 {
		t.Fatalf("dst.MipLevels() = %d, want 4", dst.MipLevels())
	}

	// Build a blue cubemap with ONLY mip 1 populated in src.Mips (leaving mips 2 and 3 omitted).
	blue := makeSolid(8, [3]float32{0.0, 0.0, 2.0})
	mip1 := makeSolid(4, [3]float32{0.0, 0.0, 2.0})
	blue.Mips = [][6][][3]float32{mip1.Faces}

	if err := render3d.UpdateGPUCubemapHDR(dev, dst, blue); err != nil {
		t.Fatalf("UpdateGPUCubemapHDR: %v", err)
	}

	for _, lod := range []float32{0, 1, 2, 3} {
		got := sampleGPUCubemapDirection(t, sr, dst, math3d.Vec3{X: 1}, lod)
		if !(got[0] <= 0.1) || !(got[2] >= 1.8) {
			t.Fatalf("UpdateGPUCubemapHDR partial mips lod=%v got=%v, want blue (~0,0,2)", lod, got)
		}
	}
}

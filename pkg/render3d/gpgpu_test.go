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

func gpgpuReadBufferSync(t *testing.T, sr *gpu.SoftwareRenderer, buf *gpu.Buffer) []byte {
	t.Helper()
	var got []byte
	var readErr error
	done := false
	sr.Device().ReadBuffer(buf, 0, 0, func(data []byte, err error) {
		readErr = err
		if len(data) > 0 {
			got = append([]byte(nil), data...)
		}
		done = true
	})
	if !done {
		t.Fatalf("ReadBuffer callback did not run synchronously on software device")
	}
	if readErr != nil {
		t.Fatalf("ReadBuffer failed: %v", readErr)
	}
	return got
}

func gpgpuReadTextureSync(t *testing.T, sr *gpu.SoftwareRenderer, tex *gpu.Texture, region gpu.TextureRegion) []byte {
	t.Helper()
	var got []byte
	var readErr error
	done := false
	sr.Device().ReadTexture(tex, region, func(data []byte, err error) {
		readErr = err
		if len(data) > 0 {
			got = append([]byte(nil), data...)
		}
		done = true
	})
	if !done {
		t.Fatalf("ReadTexture callback did not run synchronously on software device")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture failed: %v", readErr)
	}
	return got
}

func gpgpuPackFloat32s(vals ...float32) []byte {
	out := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(v))
	}
	return out
}

func gpgpuUnpackFloat32s(b []byte) []float32 {
	out := make([]float32, len(b)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4 : i*4+4]))
	}
	return out
}

func gpgpuFloat32ToF16(v float32) uint16 {
	bits := math.Float32bits(v)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127
	mant := bits & 0x7fffff
	if exp == 128 {
		if mant != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	if exp > 15 {
		return sign | 0x7c00
	}
	if exp < -14 {
		if exp < -24 {
			return sign
		}
		mant |= 0x800000
		shift := uint(-14 - exp + 13)
		return sign | uint16(mant>>shift)
	}
	return sign | uint16((exp+15)<<10) | uint16(mant>>13)
}

func gpgpuF16ToFloat32(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32((h >> 10) & 0x1f)
	mant := uint32(h & 0x3ff)
	switch exp {
	case 0:
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		f := float32(mant) * float32(math.Ldexp(1, -24))
		if sign != 0 {
			return -f
		}
		return f
	case 31:
		return math.Float32frombits(sign | 0x7f800000 | (mant << 13))
	default:
		return math.Float32frombits(sign | ((exp + 112) << 23) | (mant << 13))
	}
}

func gpgpuPackRGBA16F(vals [][4]float32) []byte {
	out := make([]byte, len(vals)*8)
	for i, px := range vals {
		off := i * 8
		binary.LittleEndian.PutUint16(out[off+0:], gpgpuFloat32ToF16(px[0]))
		binary.LittleEndian.PutUint16(out[off+2:], gpgpuFloat32ToF16(px[1]))
		binary.LittleEndian.PutUint16(out[off+4:], gpgpuFloat32ToF16(px[2]))
		binary.LittleEndian.PutUint16(out[off+6:], gpgpuFloat32ToF16(px[3]))
	}
	return out
}

func gpgpuUnpackRGBA16F(b []byte) [][4]float32 {
	n := len(b) / 8
	out := make([][4]float32, n)
	for i := range n {
		off := i * 8
		out[i] = [4]float32{
			gpgpuF16ToFloat32(binary.LittleEndian.Uint16(b[off+0:])),
			gpgpuF16ToFloat32(binary.LittleEndian.Uint16(b[off+2:])),
			gpgpuF16ToFloat32(binary.LittleEndian.Uint16(b[off+4:])),
			gpgpuF16ToFloat32(binary.LittleEndian.Uint16(b[off+6:])),
		}
	}
	return out
}

const gpgpuWaveVelComputeWGSL = `
struct WaveParams {
	dt: f32,
	accel: f32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var<uniform> params: WaveParams;
@group(0) @binding(1) var vel_in: texture_2d<f32>;
@group(0) @binding(2) var height_in: texture_2d<f32>;
@group(0) @binding(3) var vel_out: texture_storage_2d<rgba16float, write>;

@compute @workgroup_size(4, 4, 1)
fn cs_vel(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(vel_in);
	if (gid.x >= dims.x || gid.y >= dims.y) {
		return;
	}
	let coord = vec2<i32>(i32(gid.x), i32(gid.y));
	let v = textureLoad(vel_in, coord, 0);
	let h = textureLoad(height_in, coord, 0);
	let next_v = v.x + params.accel * params.dt + 0.0 * h.x;
	textureStore(vel_out, coord, vec4<f32>(next_v, v.y, v.z, 1.0));
}
`

const gpgpuWaveHeightComputeWGSL = `
struct WaveParams {
	dt: f32,
	accel: f32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var<uniform> params: WaveParams;
@group(0) @binding(1) var height_in: texture_2d<f32>;
@group(0) @binding(2) var vel_in: texture_2d<f32>;
@group(0) @binding(3) var height_out: texture_storage_2d<rgba16float, write>;

@compute @workgroup_size(4, 4, 1)
fn cs_height(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(height_in);
	if (gid.x >= dims.x || gid.y >= dims.y) {
		return;
	}
	let coord = vec2<i32>(i32(gid.x), i32(gid.y));
	let h = textureLoad(height_in, coord, 0);
	let v = textureLoad(vel_in, coord, 0);
	let next_h = h.x + v.x * params.dt;
	textureStore(height_out, coord, vec4<f32>(next_h, v.x, 0.25, 1.0));
}
`

const gpgpuWaveVelFragWGSL = `
struct WaveParams {
	dt: f32,
	accel: f32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var<uniform> params: WaveParams;
@group(0) @binding(1) var vel_in: texture_2d<f32>;
@group(0) @binding(2) var height_in: texture_2d<f32>;

@fragment
fn fs_vel(in: GPGPUVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(vel_in);
	let ix = clamp(i32(floor(in.uv.x * f32(dims.x))), 0, i32(dims.x) - 1);
	let iy = clamp(i32(floor(in.uv.y * f32(dims.y))), 0, i32(dims.y) - 1);
	let coord = vec2<i32>(ix, iy);
	let v = textureLoad(vel_in, coord, 0);
	let h = textureLoad(height_in, coord, 0);
	let next_v = v.x + params.accel * params.dt + 0.0 * h.x;
	return vec4<f32>(next_v, v.y, v.z, 1.0);
}
`

const gpgpuWaveHeightFragWGSL = `
struct WaveParams {
	dt: f32,
	accel: f32,
	pad0: f32,
	pad1: f32,
}

@group(0) @binding(0) var<uniform> params: WaveParams;
@group(0) @binding(1) var height_in: texture_2d<f32>;
@group(0) @binding(2) var vel_in: texture_2d<f32>;

@fragment
fn fs_height(in: GPGPUVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(height_in);
	let ix = clamp(i32(floor(in.uv.x * f32(dims.x))), 0, i32(dims.x) - 1);
	let iy = clamp(i32(floor(in.uv.y * f32(dims.y))), 0, i32(dims.y) - 1);
	let coord = vec2<i32>(ix, iy);
	let h = textureLoad(height_in, coord, 0);
	let v = textureLoad(vel_in, coord, 0);
	let next_h = h.x + v.x * params.dt;
	return vec4<f32>(next_h, v.x, 0.25, 1.0);
}
`

func TestGPGPURunnerMultiVariable2DWaveAndMaterialBind(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	const gridW, gridH = 4, 4
	initVel := make([][4]float32, gridW*gridH)
	initHeight := make([][4]float32, gridW*gridH)
	for i := range initVel {
		initVel[i] = [4]float32{0.0, 0.0, 0.0, 1.0}
		initHeight[i] = [4]float32{0.1, 0.0, 0.0, 1.0}
	}

	type waveUniform struct {
		DT    float32
		Accel float32
		Pad0  float32
		Pad1  float32
	}

	// Declare integrate_height BEFORE integrate_vel to prove topological sort
	// orders integrate_vel first based on Dependencies.
	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Label: "test.wave2d",
		Variables: []render3d.GPGPUVariableDesc{
			{
				Name:        "velocity",
				Kind:        render3d.GPGPUVarTexture2D,
				Width:       gridW,
				Height:      gridH,
				Format:      gpu.FormatRGBA16Float,
				InitialData: gpgpuPackRGBA16F(initVel),
			},
			{
				Name:        "height",
				Kind:        render3d.GPGPUVarTexture2D,
				Width:       gridW,
				Height:      gridH,
				Format:      gpu.FormatRGBA16Float,
				InitialData: gpgpuPackRGBA16F(initHeight),
			},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "params", Size: 16},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "integrate_height",
				WGSL:          gpgpuWaveHeightComputeWGSL,
				EntryPoint:    "cs_height",
				WorkgroupSize: [3]uint32{4, 4, 1},
				Dependencies:  []string{"integrate_vel"},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "height", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "velocity", Access: render3d.GPGPUBindRead},
					{Binding: 3, Name: "height", Access: render3d.GPGPUBindWrite},
				},
			},
			{
				Name:          "integrate_vel",
				WGSL:          gpgpuWaveVelComputeWGSL,
				EntryPoint:    "cs_vel",
				WorkgroupSize: [3]uint32{4, 4, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "velocity", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
					{Binding: 3, Name: "velocity", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner: %v", err)
	}
	defer runner.Close()

	if !runner.UsesCompute() || runner.UsesFragmentFallback() {
		t.Fatalf("expected compute mode, got UsesCompute=%v UsesFragmentFallback=%v", runner.UsesCompute(), runner.UsesFragmentFallback())
	}

	order := runner.PassOrder()
	if len(order) != 2 || order[0] != "integrate_vel" || order[1] != "integrate_height" {
		t.Fatalf("PassOrder() = %v, want [integrate_vel integrate_height]", order)
	}

	// dt = 0.5, accel = 0.4 => each step:
	// step 1: v = 0.2, h = 0.1 + 0.2*0.5 = 0.2
	// step 2: v = 0.4, h = 0.2 + 0.4*0.5 = 0.4
	// step 3: v = 0.6, h = 0.4 + 0.6*0.5 = 0.7
	if err := runner.SetUniform("params", waveUniform{DT: 0.5, Accel: 0.4}); err != nil {
		t.Fatalf("SetUniform: %v", err)
	}

	enc := dev.BeginEncoder()
	if err := runner.StepCount(enc, 3); err != nil {
		t.Fatalf("StepCount(3): %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()
	if runner.StepIndex() != 3 {
		t.Fatalf("StepIndex() = %d, want 3", runner.StepIndex())
	}

	heightBytes := gpgpuReadTextureSync(t, sr, runner.CurrentTexture("height").Texture(), gpu.TextureRegion{Width: gridW, Height: gridH})
	heights := gpgpuUnpackRGBA16F(heightBytes)
	for i, px := range heights {
		if !(math.Abs(float64(px[0]-0.7)) <= 0.01) || !(math.Abs(float64(px[1]-0.6)) <= 0.01) {
			t.Fatalf("height texel[%d] = %v, want ~(0.7, 0.6, 0.25, 1.0)", i, px)
		}
	}

	// Verify PreviousTexture holds step 2 state (h = 0.4, v = 0.4).
	prevBytes := gpgpuReadTextureSync(t, sr, runner.PreviousTexture("height").Texture(), gpu.TextureRegion{Width: gridW, Height: gridH})
	prevHeights := gpgpuUnpackRGBA16F(prevBytes)
	if !(math.Abs(float64(prevHeights[0][0]-0.4)) <= 0.01) {
		t.Fatalf("previous height texel[0].r = %v, want ~0.4", prevHeights[0][0])
	}

	// Bind CurrentTexture("height") directly into a CustomMaterial and render a
	// fullscreen 3D quad with zero CPU readbacks.
	customShader := `
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(@location(0) pos: vec3<f32>, @location(1) norm: vec3<f32>, @location(2) uv: vec2<f32>) -> VSOut {
	var out: VSOut;
	out.clip = vec4<f32>(pos.xy, 0.0, 1.0);
	out.uv = uv;
	return out;
}

@fragment
fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	let s = textureSampleLevel(sim_tex, sim_tex_sampler, in.uv, 0.0);
	return vec4<f32>(s.x, s.y, s.z, 1.0);
}
`
	mat, err := render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
		Label:    "gpgpu.custom_mat",
		Language: render3d.ShaderWGSL,
		Source:   customShader,
		Params: []render3d.ShaderParamDesc{
			{Name: "sim_tex", Kind: render3d.ParamTexture},
		},
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	defer mat.Close()

	samp, err := render3d.NewGPUSampler(cx, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer samp.Close()

	quadMesh, err := render3d.UploadMesh(cx, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "gpgpu.quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer quadMesh.Close()

	// Step once more (step 4: v = 0.8, h = 0.7 + 0.8*0.5 = 1.1 -> clamped 1.0 in RGBA8 surface)
	// and draw in the SAME encoder with zero CPU readbacks!
	enc2 := dev.BeginEncoder()
	if err := runner.Step(enc2); err != nil {
		t.Fatalf("Step(4): %v", err)
	}
	if err := mat.SetTexture("sim_tex", runner.CurrentTexture("height"), samp); err != nil {
		t.Fatalf("CustomMaterial.SetTexture: %v", err)
	}
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("CustomMaterial.Sync: %v", err)
	}
	rp := enc2.BeginRenderPass(gpu.RenderPassDesc{})
	rp.ClearColor(core.RGB(0x000000))
	mat.Draw(rp, quadMesh)
	rp.End()
	dev.Submit(enc2.Finish())
	dev.WaitIdle()

	img := sr.Image()
	px := img.RGBAAt(16, 16)
	// R = clamp(1.1, 0, 1) -> 255, G = 0.8 -> ~204, B = 0.25 -> ~64.
	if px.R < 250 || px.G < 195 || px.G > 215 || px.B < 58 || px.B > 70 {
		t.Fatalf("rendered quad center pixel = %+v, want ~{255, 204, 64, 255}", px)
	}

	// Step once more (step 5: v = 1.0, h = 1.6) to confirm CustomMaterial.SetTexture
	// + Sync observes the ping-pong slot switch and renders the new velocity G = 1.0 -> 255.
	enc3 := dev.BeginEncoder()
	if err := runner.Step(enc3); err != nil {
		t.Fatalf("Step(5): %v", err)
	}
	if err := mat.SetTexture("sim_tex", runner.CurrentTexture("height"), samp); err != nil {
		t.Fatalf("CustomMaterial.SetTexture step 5: %v", err)
	}
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("CustomMaterial.Sync step 5: %v", err)
	}
	rp3 := enc3.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	mat.Draw(rp3, quadMesh)
	rp3.End()
	dev.Submit(enc3.Finish())
	dev.WaitIdle()
	px5 := sr.Image().RGBAAt(16, 16)
	if px5.G < 250 {
		t.Fatalf("rendered quad center pixel after step 5 = %+v, want G >= 250 after ping-pong swap", px5)
	}

	// Also verify CurrentTexture plugs directly into standard render3d.Material.
	defaults, err := render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer defaults.Close()
	stdMat := render3d.DefaultMaterial()
	stdMat.BaseColorTexture = runner.CurrentTexture("height")
	stdMat.BaseColorSampler = samp
	gpuMat, err := render3d.NewGPUMaterial(cx, dev, defaults, stdMat, render3d.MaterialUpload{Label: "gpgpu.std_mat"})
	if err != nil {
		t.Fatalf("NewGPUMaterial with runner.CurrentTexture: %v", err)
	}
	defer gpuMat.Close()
	if !gpuMat.Valid() {
		t.Fatalf("expected GPUMaterial wrapping GPGPU CurrentTexture to be valid")
	}
}

const gpgpuNBodyComputeWGSL = `
struct SimParams {
	dt: f32,
	gravity: f32,
	count: u32,
	pad: u32,
}

struct Particle {
	pos: vec4<f32>,
	vel: vec4<f32>,
}

@group(0) @binding(0) var<uniform> params: SimParams;
@group(0) @binding(1) var<storage, read> src: array<Particle>;
@group(0) @binding(2) var<storage, read_write> dst: array<Particle>;

@compute @workgroup_size(64, 1, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let i = gid.x;
	if (i >= params.count) {
		return;
	}
	let p = src[i];
	let nv = vec4<f32>(p.vel.x, p.vel.y + params.gravity * params.dt, p.vel.z, 0.0);
	let np = vec4<f32>(p.pos.x + nv.x * params.dt, p.pos.y + nv.y * params.dt, p.pos.z + nv.z * params.dt, 1.0);
	dst[i] = Particle(np, nv);
}
`

func TestGPGPURunnerNBodyStorageBufferPingPong(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	const nParticles = 8
	initFloats := make([]float32, 0, nParticles*8)
	for i := range nParticles {
		// pos = (i, 10, 0, 1), vel = (1, 0, 0, 0)
		initFloats = append(initFloats, float32(i), 10, 0, 1, 1, 0, 0, 0)
	}

	type simUniform struct {
		DT      float32
		Gravity float32
		Count   uint32
		Pad     uint32
	}

	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Label: "test.nbody",
		Variables: []render3d.GPGPUVariableDesc{
			{
				Name:        "particles",
				Kind:        render3d.GPGPUVarBuffer,
				ExtraUsage:  gpu.UsageVertex,
				InitialData: gpgpuPackFloat32s(initFloats...),
			},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "params", Size: 16},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "integrate",
				WGSL:          gpgpuNBodyComputeWGSL,
				WorkgroupSize: [3]uint32{64, 1, 1},
				Dispatch:      [3]uint32{1, 1, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "particles", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "particles", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner: %v", err)
	}
	defer runner.Close()

	dt := float32(0.5)
	g := float32(-2.0)
	if err := runner.SetUniform("params", simUniform{DT: dt, Gravity: g, Count: nParticles}); err != nil {
		t.Fatalf("SetUniform: %v", err)
	}

	enc := dev.BeginEncoder()
	if err := runner.StepCount(enc, 4); err != nil {
		t.Fatalf("StepCount(4): %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	// CPU semi-implicit Euler reference for 4 steps:
	// step 1: vy = -1, y = 9.5
	// step 2: vy = -2, y = 8.5
	// step 3: vy = -3, y = 7.0
	// step 4: vy = -4, y = 5.0
	cur := gpgpuUnpackFloat32s(gpgpuReadBufferSync(t, sr, runner.CurrentBuffer("particles")))
	prev := gpgpuUnpackFloat32s(gpgpuReadBufferSync(t, sr, runner.PreviousBuffer("particles")))
	for i := range nParticles {
		base := i * 8
		wantX := float32(i) + 4*dt
		if !(math.Abs(float64(cur[base+0]-wantX)) <= 1e-5) || !(math.Abs(float64(cur[base+1]-5.0)) <= 1e-5) || !(math.Abs(float64(cur[base+5]-(-4.0))) <= 1e-5) {
			t.Fatalf("particle[%d] step 4 = pos(%v,%v) vel(%v,%v), want pos(%v,5) vel(1,-4)", i, cur[base+0], cur[base+1], cur[base+4], cur[base+5], wantX)
		}
		if !(math.Abs(float64(prev[base+1]-7.0)) <= 1e-5) || !(math.Abs(float64(prev[base+5]-(-3.0))) <= 1e-5) {
			t.Fatalf("particle[%d] previous step 3 = y=%v vy=%v, want y=7 vy=-3", i, prev[base+1], prev[base+5])
		}
	}
}

const gpgpuVolume3DComputeWGSL = `
struct VolParams {
	nx: u32,
	ny: u32,
	nz: u32,
	row_u32: u32,
}

@group(0) @binding(0) var<uniform> params: VolParams;
@group(0) @binding(1) var<storage, read> src: array<u32>;
@group(0) @binding(2) var<storage, read_write> dst: array<u32>;

fn f32_to_f16(v: f32) -> u32 {
	let bits = bitcast<u32>(v);
	let sign = (bits >> 16u) & 0x8000u;
	let exp = i32((bits >> 23u) & 0xffu) - 127;
	let mant = bits & 0x7fffffu;
	if (exp > 15) {
		return sign | 0x7c00u;
	}
	if (exp < -14) {
		return sign;
	}
	return sign | (u32(exp + 15) << 10u) | (mant >> 13u);
}

fn f16_to_f32(h: u32) -> f32 {
	let sign = (h & 0x8000u) << 16u;
	let exp = (h >> 10u) & 0x1fu;
	let mant = h & 0x3ffu;
	if (exp == 0u) {
		return 0.0;
	}
	return bitcast<f32>(sign | ((exp + 112u) << 23u) | (mant << 13u));
}

@compute @workgroup_size(2, 2, 2)
fn cs_vol(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.nx || gid.y >= params.ny || gid.z >= params.nz) {
		return;
	}
	let base = (gid.z * params.ny + gid.y) * params.row_u32 + gid.x * 2u;
	let w0 = src[base];
	let r = f16_to_f32(w0 & 0xffffu);
	let g = f16_to_f32((w0 >> 16u) & 0xffffu);
	let nr = r + 0.5;
	let ng = g + f32(gid.z + 1u);
	dst[base] = f32_to_f16(nr) | (f32_to_f16(ng) << 16u);
	dst[base + 1u] = f32_to_f16(f32(gid.x)) | (f32_to_f16(1.0) << 16u);
}
`

func TestGPGPURunner3DVolumePingPong(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	const nx, ny, nz = 4, 3, 2
	initVoxels := make([][4]float32, nx*ny*nz)
	for i := range initVoxels {
		initVoxels[i] = [4]float32{1.0, 0.0, 0.0, 1.0}
	}

	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Label: "test.vol3d",
		Variables: []render3d.GPGPUVariableDesc{
			{
				Name:        "density",
				Kind:        render3d.GPGPUVarTexture3D,
				Width:       nx,
				Height:      ny,
				Depth:       nz,
				Format:      gpu.FormatRGBA16Float,
				InitialData: gpgpuPackRGBA16F(initVoxels),
			},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "params", Size: 16},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "step_vol",
				WGSL:          gpgpuVolume3DComputeWGSL,
				EntryPoint:    "cs_vol",
				WorkgroupSize: [3]uint32{2, 2, 2},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "density", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "density", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner 3D: %v", err)
	}
	defer runner.Close()

	bpr, rpi, depth, ok := runner.VolumeLayout("density")
	if !ok || bpr != 256 || rpi != ny || depth != nz {
		t.Fatalf("VolumeLayout = (%d, %d, %d, %v), want (256, %d, %d, true)", bpr, rpi, depth, ok, ny, nz)
	}

	type volUniform struct {
		NX, NY, NZ, RowU32 uint32
	}
	if err := runner.SetUniform("params", volUniform{NX: nx, NY: ny, NZ: nz, RowU32: bpr / 4}); err != nil {
		t.Fatalf("SetUniform: %v", err)
	}

	enc := dev.BeginEncoder()
	if err := runner.StepCount(enc, 2); err != nil {
		t.Fatalf("StepCount(2): %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	volTex := runner.CurrentTexture("density")
	if volTex == nil || !volTex.Valid() {
		t.Fatalf("expected valid CurrentTexture for 3D volume")
	}
	// Verify every Z-slice copied into the Dim3D texture via CopyBufferToTexture:
	// After 2 steps: R = 1.0 + 2*0.5 = 2.0, G = 0.0 + 2*(z+1), B = x, A = 1.0.
	for z := range uint32(nz) {
		sliceBytes := gpgpuReadTextureSync(t, sr, volTex.Texture(), gpu.TextureRegion{
			Z:      z,
			Width:  nx,
			Height: ny,
		})
		voxels := gpgpuUnpackRGBA16F(sliceBytes)
		for y := range ny {
			for x := range nx {
				px := voxels[y*nx+x]
				wantG := float32(2 * (z + 1))
				if !(math.Abs(float64(px[0]-2.0)) <= 0.01) ||
					!(math.Abs(float64(px[1]-wantG)) <= 0.01) ||
					!(math.Abs(float64(px[2]-float32(x))) <= 0.01) ||
					!(math.Abs(float64(px[3]-1.0)) <= 0.01) {
					t.Fatalf("volume(%d,%d,%d) = %v, want (2, %v, %v, 1)", x, y, z, px, wantG, float32(x))
				}
			}
		}
	}
}

func TestGPGPURunnerFragmentFallbackPingPong(t *testing.T) {
	cases := []struct {
		name      string
		makeSR    func() *gpu.SoftwareRenderer
		forceFrag bool
	}{
		{
			name: "ForcedFragmentFallbackOnComputeDevice",
			makeSR: func() *gpu.SoftwareRenderer {
				return gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
			},
			forceFrag: true,
		},
		{
			name: "AutoFragmentFallbackOnWebGL2Profile",
			makeSR: func() *gpu.SoftwareRenderer {
				return gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{Features: &gpu.Features{Depth32Float: true}})
			},
			forceFrag: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sr := tc.makeSR()
			defer sr.Close()
			dev := sr.Device()
			var cx *core.Scope

			const gridW, gridH = 4, 4
			initVel := make([][4]float32, gridW*gridH)
			initHeight := make([][4]float32, gridW*gridH)
			for i := range initVel {
				initVel[i] = [4]float32{0.0, 0.0, 0.0, 1.0}
				initHeight[i] = [4]float32{0.1, 0.0, 0.0, 1.0}
			}

			type waveUniform struct {
				DT    float32
				Accel float32
				Pad0  float32
				Pad1  float32
			}

			runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
				Label:                 "test.frag_wave",
				ForceFragmentFallback: tc.forceFrag,
				Variables: []render3d.GPGPUVariableDesc{
					{
						Name:        "velocity",
						Kind:        render3d.GPGPUVarTexture2D,
						Width:       gridW,
						Height:      gridH,
						Format:      gpu.FormatRGBA16Float,
						InitialData: gpgpuPackRGBA16F(initVel),
					},
					{
						Name:        "height",
						Kind:        render3d.GPGPUVarTexture2D,
						Width:       gridW,
						Height:      gridH,
						Format:      gpu.FormatRGBA16Float,
						InitialData: gpgpuPackRGBA16F(initHeight),
					},
				},
				Uniforms: []render3d.GPGPUUniformDesc{
					{Name: "params", Size: 16},
				},
				Passes: []render3d.ComputePassDesc{
					{
						Name:          "integrate_height",
						WGSL:          gpgpuWaveHeightComputeWGSL,
						EntryPoint:    "cs_height",
						FragmentWGSL:  gpgpuWaveHeightFragWGSL,
						FragmentEntry: "fs_height",
						Dependencies:  []string{"integrate_vel"},
						Bindings: []render3d.GPGPUBinding{
							{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
							{Binding: 1, Name: "height", Access: render3d.GPGPUBindRead},
							{Binding: 2, Name: "velocity", Access: render3d.GPGPUBindRead},
							{Binding: 3, Name: "height", Access: render3d.GPGPUBindWrite},
						},
					},
					{
						Name:          "integrate_vel",
						WGSL:          gpgpuWaveVelComputeWGSL,
						EntryPoint:    "cs_vel",
						FragmentWGSL:  gpgpuWaveVelFragWGSL,
						FragmentEntry: "fs_vel",
						Bindings: []render3d.GPGPUBinding{
							{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
							{Binding: 1, Name: "velocity", Access: render3d.GPGPUBindRead},
							{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
							{Binding: 3, Name: "velocity", Access: render3d.GPGPUBindWrite},
						},
					},
				},
			})
			if err != nil {
				t.Fatalf("NewGPGPURunner: %v", err)
			}
			defer runner.Close()

			if !runner.UsesFragmentFallback() || runner.UsesCompute() {
				t.Fatalf("expected fragment fallback mode, got UsesCompute=%v UsesFragmentFallback=%v", runner.UsesCompute(), runner.UsesFragmentFallback())
			}
			if !runner.Pass("integrate_vel").UsesFragmentFallback() {
				t.Fatalf("expected pass UsesFragmentFallback() == true")
			}

			if err := runner.SetUniform("params", waveUniform{DT: 0.5, Accel: 0.4}); err != nil {
				t.Fatalf("SetUniform: %v", err)
			}

			enc := dev.BeginEncoder()
			if err := runner.StepCount(enc, 3); err != nil {
				t.Fatalf("StepCount(3): %v", err)
			}
			dev.Submit(enc.Finish())
			dev.WaitIdle()

			heightBytes := gpgpuReadTextureSync(t, sr, runner.CurrentTexture("height").Texture(), gpu.TextureRegion{Width: gridW, Height: gridH})
			heights := gpgpuUnpackRGBA16F(heightBytes)
			for i, px := range heights {
				if !(math.Abs(float64(px[0]-0.7)) <= 0.01) || !(math.Abs(float64(px[1]-0.6)) <= 0.01) {
					t.Fatalf("frag fallback height texel[%d] = %v, want ~(0.7, 0.6, 0.25, 1.0)", i, px)
				}
			}
		})
	}
}

func TestGPGPURunnerResizeAndResourceTracking(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	beforeTex, beforeBuf := render3d.ResourceTotals()
	beforeCount := len(render3d.Resources())

	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Label: "test.resize",
		Variables: []render3d.GPGPUVariableDesc{
			{Name: "velocity", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
			{Name: "height", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
			{Name: "particles", Kind: render3d.GPGPUVarBuffer, Size: 256},
			{Name: "volume", Kind: render3d.GPGPUVarTexture3D, Width: 4, Height: 4, Depth: 2, Format: gpu.FormatRGBA16Float},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "params", Size: 20}, // aligned up to 32 bytes
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "vel",
				WGSL:          gpgpuWaveVelComputeWGSL,
				EntryPoint:    "cs_vel",
				WorkgroupSize: [3]uint32{4, 4, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "velocity", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
					{Binding: 3, Name: "velocity", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner: %v", err)
	}

	// Expected texture bytes:
	// - velocity: 2 * (4*4*8) = 256
	// - height:   2 * (4*4*8) = 256
	// - volume:   4*4*2*8     = 256
	// Total textures = 768 B.
	// Expected buffer bytes:
	// - particles: 2 * 256                        = 512
	// - volume:    2 * (256*4*2)                  = 4096
	// - params:    DefaultGPGPUUniformSlots * 256 = 4096
	// Total buffers = 8704 B.
	gotTex, gotBuf := render3d.ResourceTotals()
	if gotTex-beforeTex != 768 {
		t.Fatalf("tracked texture bytes delta = %d, want 768", gotTex-beforeTex)
	}
	if gotBuf-beforeBuf != 8704 {
		t.Fatalf("tracked buffer bytes delta = %d, want 8704", gotBuf-beforeBuf)
	}

	oldTex := runner.CurrentTexture("velocity")
	if oldTex == nil || oldTex.Width() != 4 || oldTex.Height() != 4 {
		t.Fatalf("initial texture dims = %v", oldTex)
	}
	if d := runner.Pass("vel").DispatchSize(); d != ([3]uint32{1, 1, 1}) {
		t.Fatalf("initial DispatchSize = %v, want [1 1 1]", d)
	}

	// Invalid Resize must fail without corrupting existing textures or leaking.
	if err := runner.Resize(0, 8); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("Resize(0, 8) err = %v, want ErrInvalidGPGPU", err)
	}
	if !oldTex.Valid() {
		t.Fatalf("failed Resize invalidated live texture")
	}

	// Valid Resize(8, 12): each 2D ping-pong pair becomes 2 * (8*12*8) = 1536 B.
	// Total textures = 1536 + 1536 + 256 = 3328 B.
	if err := runner.Resize(8, 12); err != nil {
		t.Fatalf("Resize(8, 12): %v", err)
	}
	if oldTex.Valid() {
		t.Fatalf("old GPUTexture handle should be invalid after Resize")
	}
	newTex := runner.CurrentTexture("velocity")
	if newTex == nil || !newTex.Valid() || newTex.Width() != 8 || newTex.Height() != 12 {
		t.Fatalf("resized texture invalid or wrong dims: %v", newTex)
	}
	if d := runner.Pass("vel").DispatchSize(); d != ([3]uint32{2, 3, 1}) {
		t.Fatalf("resized DispatchSize = %v, want [2 3 1]", d)
	}

	gotTexAfterResize, gotBufAfterResize := render3d.ResourceTotals()
	if gotTexAfterResize-beforeTex != 3328 {
		t.Fatalf("tracked texture bytes delta after Resize = %d, want 3328", gotTexAfterResize-beforeTex)
	}
	if gotBufAfterResize-beforeBuf != 8704 {
		t.Fatalf("tracked buffer bytes delta after Resize = %d, want 8704", gotBufAfterResize-beforeBuf)
	}

	// Verify stepping still works after Resize.
	enc := dev.BeginEncoder()
	if err := runner.Step(enc); err != nil {
		t.Fatalf("Step after Resize: %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	// Idempotent Close releases all tracked resources cleanly.
	if err := runner.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := runner.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != beforeTex || afterBuf != beforeBuf {
		t.Fatalf("ResourceTotals after Close = (%d, %d), want (%d, %d)", afterTex, afterBuf, beforeTex, beforeBuf)
	}
	if gotCount := len(render3d.Resources()); gotCount != beforeCount {
		t.Fatalf("len(Resources()) after Close = %d, want %d", gotCount, beforeCount)
	}
}

func TestGPGPURunnerValidationAndLifecycleErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	noopComputeWGSL := `
@group(0) @binding(0) var<storage, read_write> data: array<u32>;
@compute @workgroup_size(1, 1, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	data[0] = data[0] + 1u;
}
`

	// 1. Nil device.
	if _, err := render3d.NewGPGPURunner(cx, nil, render3d.GPGPURunnerDesc{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want ErrDeviceLost", err)
	}

	// 2. Empty passes.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("empty passes err = %v, want ErrInvalidGPGPU", err)
	}

	// 3. Duplicate variable name.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{
			{Name: "a", Kind: render3d.GPGPUVarBuffer, Size: 16},
			{Name: "a", Kind: render3d.GPGPUVarBuffer, Size: 16},
		},
		Passes: []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("duplicate var err = %v, want ErrInvalidGPGPU", err)
	}

	// 4. Duplicate uniform name and zero uniform size.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Uniforms: []render3d.GPGPUUniformDesc{{Name: "u", Size: 0}},
		Passes:   []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("zero uniform size err = %v, want ErrInvalidGPGPU", err)
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Uniforms: []render3d.GPGPUUniformDesc{{Name: "u", Size: 16}, {Name: "u", Size: 16}},
		Passes:   []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("duplicate uniform err = %v, want ErrInvalidGPGPU", err)
	}

	// 5. Missing dependency and cyclic dependency.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "b", Kind: render3d.GPGPUVarBuffer, Size: 16}},
		Passes: []render3d.ComputePassDesc{
			{
				Name:         "p",
				WGSL:         noopComputeWGSL,
				Dispatch:     [3]uint32{1, 1, 1},
				Dependencies: []string{"missing"},
				Bindings:     []render3d.GPGPUBinding{{Binding: 0, Name: "b", Access: render3d.GPGPUBindReadWrite}},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("missing dep err = %v, want ErrInvalidGPGPU", err)
	}

	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "b", Kind: render3d.GPGPUVarBuffer, Size: 16}},
		Passes: []render3d.ComputePassDesc{
			{
				Name:         "a",
				WGSL:         noopComputeWGSL,
				Dispatch:     [3]uint32{1, 1, 1},
				Dependencies: []string{"b"},
				Bindings:     []render3d.GPGPUBinding{{Binding: 0, Name: "b", Access: render3d.GPGPUBindReadWrite}},
			},
			{
				Name:         "b",
				WGSL:         noopComputeWGSL,
				Dispatch:     [3]uint32{1, 1, 1},
				Dependencies: []string{"a"},
				Bindings:     []render3d.GPGPUBinding{{Binding: 0, Name: "b", Access: render3d.GPGPUBindReadWrite}},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("cyclic dep err = %v, want ErrInvalidGPGPU", err)
	}

	// 6. > 8 storage buffers per compute stage must be rejected.
	nineVars := make([]render3d.GPGPUVariableDesc, 9)
	nineBindings := make([]render3d.GPGPUBinding, 9)
	for i := range 9 {
		name := string(rune('a' + i))
		nineVars[i] = render3d.GPGPUVariableDesc{Name: name, Kind: render3d.GPGPUVarBuffer, Size: 16}
		nineBindings[i] = render3d.GPGPUBinding{Binding: uint32(i), Name: name, Access: render3d.GPGPUBindRead}
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: nineVars,
		Passes: []render3d.ComputePassDesc{
			{Name: "too_many", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}, Bindings: nineBindings},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf(">8 storage buffers err = %v, want ErrInvalidGPGPU", err)
	}

	// 7. Zero dimensions for 2D / 3D textures.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "t", Kind: render3d.GPGPUVarTexture2D, Width: 0, Height: 4}},
		Passes:    []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("zero 2D width err = %v, want ErrInvalidGPGPU", err)
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "v", Kind: render3d.GPGPUVarTexture3D, Width: 4, Height: 4, Depth: 0}},
		Passes:    []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("zero 3D depth err = %v, want ErrInvalidGPGPU", err)
	}

	// 8. Buffer variable refused in fragment fallback mode.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		ForceFragmentFallback: true,
		Variables:             []render3d.GPGPUVariableDesc{{Name: "b", Kind: render3d.GPGPUVarBuffer, Size: 16}},
		Passes:                []render3d.ComputePassDesc{{Name: "p", FragmentWGSL: gpgpuWaveVelFragWGSL}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("buffer in fragment fallback err = %v, want ErrInvalidGPGPU", err)
	}

	// 9. Missing FragmentWGSL on compute-free device.
	noComputeSR := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{Depth32Float: true}})
	defer noComputeSR.Close()
	if _, err := render3d.NewGPGPURunner(cx, noComputeSR.Device(), render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "t", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4}},
		Passes: []render3d.ComputePassDesc{
			{
				Name: "p",
				WGSL: gpgpuWaveVelComputeWGSL,
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "t", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("missing FragmentWGSL on compute-free device err = %v, want ErrInvalidGPGPU", err)
	}

	// 10. Same-pass aliasing hazards:
	// - GPGPUBindRead + GPGPUBindReadWrite on the same buffer (ping-pong and single-buffered)
	// - GPGPUBindRead + GPGPUBindWrite on single-buffered buffer, 2D texture, and 3D volume
	for _, single := range []bool{false, true} {
		if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
			Variables: []render3d.GPGPUVariableDesc{{Name: "b", Kind: render3d.GPGPUVarBuffer, Size: 16, SingleBuffered: single}},
			Passes: []render3d.ComputePassDesc{
				{
					Name:     "alias_rw",
					WGSL:     noopComputeWGSL,
					Dispatch: [3]uint32{1, 1, 1},
					Bindings: []render3d.GPGPUBinding{
						{Binding: 0, Name: "b", Access: render3d.GPGPUBindRead},
						{Binding: 1, Name: "b", Access: render3d.GPGPUBindReadWrite},
					},
				},
			},
		}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
			t.Fatalf("read+readwrite aliasing (single=%v) err = %v, want ErrInvalidGPGPU", single, err)
		}
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "b", Kind: render3d.GPGPUVarBuffer, Size: 16, SingleBuffered: true}},
		Passes: []render3d.ComputePassDesc{
			{
				Name:     "alias_sb_buf",
				WGSL:     noopComputeWGSL,
				Dispatch: [3]uint32{1, 1, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "b", Access: render3d.GPGPUBindRead},
					{Binding: 1, Name: "b", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("single-buffered buffer read+write err = %v, want ErrInvalidGPGPU", err)
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "t", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, SingleBuffered: true}},
		Passes: []render3d.ComputePassDesc{
			{
				Name: "p",
				WGSL: gpgpuWaveVelComputeWGSL,
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "t", Access: render3d.GPGPUBindRead},
					{Binding: 1, Name: "t", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("single-buffered 2D read+write err = %v, want ErrInvalidGPGPU", err)
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "v", Kind: render3d.GPGPUVarTexture3D, Width: 4, Height: 4, Depth: 2, SingleBuffered: true}},
		Passes: []render3d.ComputePassDesc{
			{
				Name: "p",
				WGSL: gpgpuVolume3DComputeWGSL,
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "v", Access: render3d.GPGPUBindRead},
					{Binding: 1, Name: "v", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("single-buffered 3D read+write err = %v, want ErrInvalidGPGPU", err)
	}

	// 10b. Unsigned integer alignment overflow guards.
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "huge", Kind: render3d.GPGPUVarBuffer, Size: math.MaxUint64 - 1}},
		Passes:    []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("overflow buffer size err = %v, want ErrInvalidGPGPU", err)
	}
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Uniforms: []render3d.GPGPUUniformDesc{{Name: "huge_u", Size: math.MaxUint64 - 1}},
		Passes:   []render3d.ComputePassDesc{{Name: "p", WGSL: noopComputeWGSL, Dispatch: [3]uint32{1, 1, 1}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("overflow uniform size err = %v, want ErrInvalidGPGPU", err)
	}

	// 10c. FilterLinear on unfilterable float32 formats rejected.
	linSamp := render3d.SamplerLinearClamp()
	if _, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{{Name: "r32", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatR32Float, Sampler: &linSamp}},
		Passes:    []render3d.ComputePassDesc{{Name: "p", WGSL: gpgpuWaveVelComputeWGSL, Bindings: []render3d.GPGPUBinding{{Binding: 0, Name: "r32", Access: render3d.GPGPUBindWrite}}}},
	}); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("FilterLinear on FormatR32Float err = %v, want ErrInvalidGPGPU", err)
	}

	// 11. Valid runner -> uniform validation, dispatch validation, and post-Close safety.
	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Variables: []render3d.GPGPUVariableDesc{
			{Name: "data", Kind: render3d.GPGPUVarBuffer, Size: 16, SingleBuffered: true},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "u", Size: 16},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:     "inc",
				WGSL:     noopComputeWGSL,
				Dispatch: [3]uint32{1, 1, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "data", Access: render3d.GPGPUBindReadWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("valid runner creation: %v", err)
	}

	if err := runner.SetUniformBytes("u", make([]byte, 32)); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("oversized SetUniformBytes err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.SetUniform("u", "not-fixed-size"); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("non-fixed-size SetUniform err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.Pass("inc").SetDispatchSize(0, 1, 1); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("zero SetDispatchSize err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.Pass("inc").SetDispatchSize(dev.Limits().MaxComputeWorkgroupsPerDim+1, 1, 1); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("oversized SetDispatchSize err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.WriteBuffer("data", 2, make([]byte, 4)); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("unaligned WriteBuffer offset=2 err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.Step(nil); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("Step(nil) err = %v, want ErrInvalidDescriptor", err)
	}

	p := runner.Pass("inc")
	if err := runner.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	enc := dev.BeginEncoder()
	if err := runner.Step(enc); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("Step after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.RunPass(enc, "inc"); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("RunPass after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.Resize(8, 8); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("Resize after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.SetUniformBytes("u", make([]byte, 16)); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("SetUniformBytes after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if err := runner.WriteBuffer("data", 0, make([]byte, 4)); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("WriteBuffer after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if err := p.SetDispatchSize(1, 1, 1); !errors.Is(err, render3d.ErrInvalidGPGPU) {
		t.Fatalf("Pass.SetDispatchSize after Close err = %v, want ErrInvalidGPGPU", err)
	}
	if runner.CurrentBuffer("data") != nil || runner.PreviousBuffer("data") != nil || runner.CurrentTexture("data") != nil || runner.Pass("inc") != nil || runner.Passes() != nil || runner.PassOrder() != nil {
		t.Fatalf("accessors after Close must return nil")
	}
}

func TestGPGPURunnerFormatsSamplersRunPassAndZeroAlloc(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	var cx *core.Scope

	const w, h = 4, 4
	initR32 := make([]float32, w*h)
	for i := range initR32 {
		initR32[i] = 0.25
	}

	r32SampleWGSL := `
struct Params {
	gain: f32,
	pad0: f32,
	pad1: f32,
	pad2: f32,
}

@group(0) @binding(0) var<uniform> params: Params;
@group(0) @binding(1) var src_tex: texture_2d<f32>;
@group(0) @binding(2) var src_samp: sampler;
@group(0) @binding(3) var dst_tex: texture_storage_2d<r32float, write>;

@compute @workgroup_size(4, 4, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(src_tex);
	if (gid.x >= dims.x || gid.y >= dims.y) {
		return;
	}
	let uv = (vec2<f32>(f32(gid.x), f32(gid.y)) + vec2<f32>(0.5, 0.5)) / vec2<f32>(f32(dims.x), f32(dims.y));
	let s = textureSampleLevel(src_tex, src_samp, uv, 0.0);
	textureStore(dst_tex, vec2<i32>(i32(gid.x), i32(gid.y)), vec4<f32>(s.x * params.gain, 0.0, 0.0, 1.0));
}
`
	sampOpts := render3d.SamplerNearestClamp()
	runner, err := render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
		Label: "test.formats",
		Variables: []render3d.GPGPUVariableDesc{
			{
				Name:        "scalar",
				Kind:        render3d.GPGPUVarTexture2D,
				Width:       w,
				Height:      h,
				Format:      gpu.FormatR32Float,
				Sampler:     &sampOpts,
				InitialData: gpgpuPackFloat32s(initR32...),
			},
			{
				Name:   "rgba32",
				Kind:   render3d.GPGPUVarTexture2D,
				Width:  w,
				Height: h,
				Format: gpu.FormatRGBA32Float,
			},
			{
				Name:   "rgba8",
				Kind:   render3d.GPGPUVarTexture2D,
				Width:  w,
				Height: h,
				Format: gpu.FormatRGBA8Unorm,
			},
		},
		Uniforms: []render3d.GPGPUUniformDesc{
			{Name: "params", Size: 16},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "scale",
				WGSL:          r32SampleWGSL,
				WorkgroupSize: [3]uint32{4, 4, 1},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "scalar", Access: render3d.GPGPUBindSampledTexture},
					{Binding: 2, Name: "scalar", Access: render3d.GPGPUBindSampler},
					{Binding: 3, Name: "scalar", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner: %v", err)
	}
	defer runner.Close()

	// Exercise WriteTexture2D on RGBA8Unorm and RGBA32Float.
	if err := runner.WriteTexture2D("rgba8", make([]byte, w*h*4)); err != nil {
		t.Fatalf("WriteTexture2D rgba8: %v", err)
	}
	if err := runner.WriteTexture2D("rgba32", make([]byte, w*h*16)); err != nil {
		t.Fatalf("WriteTexture2D rgba32: %v", err)
	}

	rawUniform := gpgpuPackFloat32s(2.0, 0, 0, 0)
	if err := runner.SetUniformBytes("params", rawUniform); err != nil {
		t.Fatalf("SetUniformBytes: %v", err)
	}

	// Run single pass twice via RunPass: 0.25 * 2 * 2 = 1.0.
	enc := dev.BeginEncoder()
	if err := runner.RunPass(enc, "scale"); err != nil {
		t.Fatalf("RunPass 1: %v", err)
	}
	if err := runner.RunPass(enc, "scale"); err != nil {
		t.Fatalf("RunPass 2: %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	got := gpgpuUnpackFloat32s(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("scalar").Texture(), gpu.TextureRegion{Width: w, Height: h}))
	for i, v := range got {
		if !(math.Abs(float64(v-1.0)) <= 1e-4) {
			t.Fatalf("R32Float texel[%d] = %v, want 1.0", i, v)
		}
	}

	// Verify SetUniformBytes and CurrentTexture perform zero heap allocations.
	allocs := testing.AllocsPerRun(20, func() {
		_ = runner.SetUniformBytes("params", rawUniform)
		_ = runner.CurrentTexture("scalar")
		_ = runner.PreviousTexture("scalar")
	})
	if allocs != 0 {
		t.Fatalf("SetUniformBytes + CurrentTexture allocs = %v, want 0", allocs)
	}
}

func TestGPGPURunnerSameEncoderUniformUpdates(t *testing.T) {
	// Non-commutative affine update x' = x * mul + add proves pass 1 sees u1
	// and pass 2 sees u2 inside a single gpu.Encoder without clobbering.
	computeWGSL := `
struct Affine {
	mul: f32,
	add: f32,
	pad0: f32,
	pad1: f32,
}
@group(0) @binding(0) var<uniform> u: Affine;
@group(0) @binding(1) var src: texture_2d<f32>;
@group(0) @binding(2) var dst: texture_storage_2d<rgba16float, write>;

@compute @workgroup_size(4, 4, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(src);
	if (gid.x >= dims.x || gid.y >= dims.y) { return; }
	let c = vec2<i32>(i32(gid.x), i32(gid.y));
	let v = textureLoad(src, c, 0);
	textureStore(dst, c, vec4<f32>(v.x * u.mul + u.add, v.y, 0.0, 1.0));
}
`
	fragWGSL := `
struct Affine {
	mul: f32,
	add: f32,
	pad0: f32,
	pad1: f32,
}
@group(0) @binding(0) var<uniform> u: Affine;
@group(0) @binding(1) var src: texture_2d<f32>;

@fragment
fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src);
	let c = vec2<i32>(clamp(i32(floor(in.uv.x * f32(dims.x))), 0, i32(dims.x) - 1), clamp(i32(floor(in.uv.y * f32(dims.y))), 0, i32(dims.y) - 1));
	let v = textureLoad(src, c, 0);
	return vec4<f32>(v.x * u.mul + u.add, v.y, 0.0, 1.0);
}
`
	type affine struct{ Mul, Add, Pad0, Pad1 float32 }

	for _, forceFrag := range []bool{false, true} {
		modeName := "Compute"
		if forceFrag {
			modeName = "FragmentFallback"
		}
		t.Run(modeName, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			defer sr.Close()
			dev := sr.Device()

			initPx := make([][4]float32, 4*4)
			for i := range initPx {
				initPx[i] = [4]float32{1.0, 0.0, 0.0, 1.0}
			}
			// Initial uniform: mul=2, add=3 -> 1*2+3 = 5.
			initU := gpgpuPackFloat32s(2.0, 3.0, 0, 0)
			runner, err := render3d.NewGPGPURunner(nil, dev, render3d.GPGPURunnerDesc{
				Label:                 "test.same_enc_u",
				ForceFragmentFallback: forceFrag,
				Variables: []render3d.GPGPUVariableDesc{
					{Name: "state", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float, InitialData: gpgpuPackRGBA16F(initPx)},
				},
				Uniforms: []render3d.GPGPUUniformDesc{
					{Name: "u", Size: 16, MaxUpdatesPerEncoder: 2, InitialData: initU},
				},
				Passes: []render3d.ComputePassDesc{
					{
						Name:          "affine",
						WGSL:          computeWGSL,
						FragmentWGSL:  fragWGSL,
						WorkgroupSize: [3]uint32{4, 4, 1},
						Bindings: []render3d.GPGPUBinding{
							{Binding: 0, Name: "u", Access: render3d.GPGPUBindUniform},
							{Binding: 1, Name: "state", Access: render3d.GPGPUBindRead},
							{Binding: 2, Name: "state", Access: render3d.GPGPUBindWrite},
						},
					},
				},
			})
			if err != nil {
				t.Fatalf("NewGPGPURunner: %v", err)
			}
			defer runner.Close()

			// Pass 1 uses InitialData (mul=2, add=3): 1 -> 5.
			// Pass 2 updates uniform (mul=3, add=1):  5 -> 16.
			// If u2 had clobbered u1, result would be (1*3+1)*3+1 = 13!
			enc := dev.BeginEncoder()
			if err := runner.RunPass(enc, "affine"); err != nil {
				t.Fatalf("RunPass 1 (initial uniform): %v", err)
			}
			if err := runner.SetUniform("u", affine{Mul: 3, Add: 1}); err != nil {
				t.Fatalf("SetUniform u2: %v", err)
			}
			if err := runner.RunPass(enc, "affine"); err != nil {
				t.Fatalf("RunPass 2 (updated uniform): %v", err)
			}
			// Third distinct uniform snapshot in the same encoder exceeds MaxUpdatesPerEncoder=2.
			if err := runner.SetUniform("u", affine{Mul: 1, Add: 1}); err != nil {
				t.Fatalf("SetUniform u3: %v", err)
			}
			if err := runner.RunPass(enc, "affine"); !errors.Is(err, render3d.ErrInvalidGPGPU) {
				t.Fatalf("3rd uniform update in same encoder err = %v, want ErrInvalidGPGPU", err)
			}
			dev.Submit(enc.Finish())
			dev.WaitIdle()

			got := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("state").Texture(), gpu.TextureRegion{Width: 4, Height: 4}))
			if !(math.Abs(float64(got[0][0]-16.0)) <= 0.05) {
				t.Fatalf("same-encoder affine result = %v, want 16.0 (clobbered would be 13.0)", got[0][0])
			}

			// Next encoder (or BeginFrame) succeeds with the pending u3 (mul=1, add=1): 16 -> 17.
			runner.BeginFrame()
			enc2 := dev.BeginEncoder()
			if err := runner.RunPass(enc2, "affine"); err != nil {
				t.Fatalf("RunPass after BeginFrame: %v", err)
			}
			dev.Submit(enc2.Finish())
			dev.WaitIdle()
			got2 := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("state").Texture(), gpu.TextureRegion{Width: 4, Height: 4}))
			if !(math.Abs(float64(got2[0][0]-17.0)) <= 0.05) {
				t.Fatalf("after BeginFrame result = %v, want 17.0", got2[0][0])
			}
		})
	}
}

func TestGPGPURunnerComputeVsFragmentSpatialParity(t *testing.T) {
	// Spatially asymmetric stencil kernel on a non-square 5x4 grid verifies exact
	// (x, y) orientation parity between compute gid.xy and fragment GPGPUVertexOut.uv.
	const w, h = 5, 4
	initPx := make([][4]float32, w*h)
	for y := range h {
		for x := range w {
			initPx[y*w+x] = [4]float32{
				float32(x+1) / float32(w),
				float32(y+1) / float32(h),
				float32(x*3+y*7) / 40.0,
				1.0,
			}
		}
	}
	initBytes := gpgpuPackRGBA16F(initPx)

	computeWGSL := `
@group(0) @binding(0) var src: texture_2d<f32>;
@group(0) @binding(1) var dst: texture_storage_2d<rgba16float, write>;

@compute @workgroup_size(4, 4, 1)
fn cs_main(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(src);
	if (gid.x >= dims.x || gid.y >= dims.y) { return; }
	let c = vec2<i32>(i32(gid.x), i32(gid.y));
	let right = vec2<i32>(min(i32(gid.x) + 1, i32(dims.x) - 1), i32(gid.y));
	let down = vec2<i32>(i32(gid.x), min(i32(gid.y) + 1, i32(dims.y) - 1));
	let s0 = textureLoad(src, c, 0);
	let sr = textureLoad(src, right, 0);
	let sd = textureLoad(src, down, 0);
	textureStore(dst, c, vec4<f32>(s0.x * 0.5 + sr.x * 0.5, s0.y * 0.5 + sd.y * 0.5, sr.z - sd.z + 0.5, 1.0));
}
`
	fragWGSL := `
@group(0) @binding(0) var src: texture_2d<f32>;

@fragment
fn fs_main(in: GPGPUVertexOut) -> @location(0) vec4<f32> {
	let dims = textureDimensions(src);
	let ix = clamp(i32(floor(in.uv.x * f32(dims.x))), 0, i32(dims.x) - 1);
	let iy = clamp(i32(floor(in.uv.y * f32(dims.y))), 0, i32(dims.y) - 1);
	let c = vec2<i32>(ix, iy);
	let right = vec2<i32>(min(ix + 1, i32(dims.x) - 1), iy);
	let down = vec2<i32>(ix, min(iy + 1, i32(dims.y) - 1));
	let s0 = textureLoad(src, c, 0);
	let sr = textureLoad(src, right, 0);
	let sd = textureLoad(src, down, 0);
	return vec4<f32>(s0.x * 0.5 + sr.x * 0.5, s0.y * 0.5 + sd.y * 0.5, sr.z - sd.z + 0.5, 1.0);
}
`
	run := func(forceFrag bool) [][4]float32 {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
		defer sr.Close()
		dev := sr.Device()
		runner, err := render3d.NewGPGPURunner(nil, dev, render3d.GPGPURunnerDesc{
			Label:                 "test.spatial_parity",
			ForceFragmentFallback: forceFrag,
			Variables: []render3d.GPGPUVariableDesc{
				{Name: "field", Kind: render3d.GPGPUVarTexture2D, Width: w, Height: h, Format: gpu.FormatRGBA16Float, InitialData: initBytes},
			},
			Passes: []render3d.ComputePassDesc{
				{
					Name:          "stencil",
					WGSL:          computeWGSL,
					FragmentWGSL:  fragWGSL,
					WorkgroupSize: [3]uint32{4, 4, 1},
					Bindings: []render3d.GPGPUBinding{
						{Binding: 0, Name: "field", Access: render3d.GPGPUBindRead},
						{Binding: 1, Name: "field", Access: render3d.GPGPUBindWrite},
					},
				},
			},
		})
		if err != nil {
			t.Fatalf("NewGPGPURunner(forceFrag=%v): %v", forceFrag, err)
		}
		defer runner.Close()
		enc := dev.BeginEncoder()
		if err := runner.StepCount(enc, 2); err != nil {
			t.Fatalf("StepCount(forceFrag=%v): %v", forceFrag, err)
		}
		dev.Submit(enc.Finish())
		dev.WaitIdle()
		return gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("field").Texture(), gpu.TextureRegion{Width: w, Height: h}))
	}

	gotCompute := run(false)
	gotFrag := run(true)
	for y := range h {
		for x := range w {
			c := gotCompute[y*w+x]
			f := gotFrag[y*w+x]
			for ch := range 4 {
				if !(math.Abs(float64(c[ch]-f[ch])) <= 0.005) {
					t.Fatalf("spatial parity mismatch at (%d,%d) ch=%d: compute=%v frag=%v", x, y, ch, c, f)
				}
			}
		}
	}
}

func TestGPGPURunnerScopeResizeAndDispose(t *testing.T) {
	beforeTex, beforeBuf := render3d.ResourceTotals()
	var (
		runner *render3d.GPGPURunner
		show   *core.Signal[bool]
		device *gpu.Device
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		show = core.NewSignal(cx, true)
		return core.Show{When: show.Get, Then: func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				Style: core.Style{Width: core.Pt(8), Height: core.Pt(8)},
				OnReady: func(dev *gpu.Device) {
					device = dev
					var err error
					runner, err = render3d.NewGPGPURunner(cx, dev, render3d.GPGPURunnerDesc{
						Label: "test.scope_lifecycle",
						Variables: []render3d.GPGPUVariableDesc{
							{Name: "vel", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
							{Name: "height", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
						},
						Uniforms: []render3d.GPGPUUniformDesc{{Name: "params", Size: 16}},
						Passes: []render3d.ComputePassDesc{
							{
								Name:          "vel",
								WGSL:          gpgpuWaveVelComputeWGSL,
								EntryPoint:    "cs_vel",
								WorkgroupSize: [3]uint32{4, 4, 1},
								Bindings: []render3d.GPGPUBinding{
									{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
									{Binding: 1, Name: "vel", Access: render3d.GPGPUBindRead},
									{Binding: 2, Name: "height", Access: render3d.GPGPUBindRead},
									{Binding: 3, Name: "vel", Access: render3d.GPGPUBindWrite},
								},
							},
						},
					})
					if err != nil {
						t.Fatalf("NewGPGPURunner: %v", err)
					}
				},
			})
		}}
	}, nsgotest.Size(8, 8), nsgotest.ManualFrames())

	if !runner.Valid() {
		t.Fatal("GPGPURunner must be valid while scope is mounted")
	}

	// Repeatedly Resize on a real non-nil *core.Scope; each Resize disposes the
	// old child scope and updates Resources() in place with zero leaks.
	app.Post(func() {
		for i := range 5 {
			oldTex := runner.CurrentTexture("vel")
			w := uint32(6 + i*2)
			h := uint32(4 + i*2)
			if err := runner.Resize(w, h); err != nil {
				t.Errorf("Resize(%d,%d): %v", w, h, err)
			}
			if oldTex.Valid() {
				t.Errorf("Resize %d left old texture valid", i)
			}
			enc := device.BeginEncoder()
			if err := runner.Step(enc); err != nil {
				t.Errorf("Step after Resize %d: %v", i, err)
			}
			device.Submit(enc.Finish())
			device.WaitIdle()
		}
	})
	app.Settle()

	if !runner.Valid() || runner.CurrentTexture("vel").Width() != 14 {
		t.Fatalf("after resizes: valid=%v width=%d, want valid width=14", runner.Valid(), runner.CurrentTexture("vel").Width())
	}

	// Disposing the owning scope must close the runner, untrack all resources,
	// and refuse subsequent Resize / Step without installing closed textures.
	app.Post(func() { show.Set(false) })
	app.Settle()

	if runner.Valid() {
		t.Fatalf("runner must not be valid after scope disposal")
	}
	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex != beforeTex || afterBuf != beforeBuf {
		t.Fatalf("ResourceTotals after scope disposal = (%d, %d), want (%d, %d)", afterTex, afterBuf, beforeTex, beforeBuf)
	}
	app.Post(func() {
		if err := runner.Resize(16, 16); !errors.Is(err, render3d.ErrInvalidGPGPU) {
			t.Errorf("Resize after scope disposal = %v, want ErrInvalidGPGPU", err)
		}
		enc := device.BeginEncoder()
		if err := runner.Step(enc); !errors.Is(err, render3d.ErrInvalidGPGPU) {
			t.Errorf("Step after scope disposal = %v, want ErrInvalidGPGPU", err)
		}
	})
	app.Settle()
}

func TestGPGPURunnerFragmentFallbackMRTCustomVertexAndComment(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Pass 1: MRT writing two targets (@location(0) and @location(1)) with comments
	// mentioning @vertex (must still auto-prepend GPGPUFullscreenVertexWGSL!).
	mrtFragWGSL := `
// Note: no @vertex stage in this file; /* nested @vertex comment */
@group(0) @binding(0) var a_in: texture_2d<f32>;
@group(0) @binding(1) var b_in: texture_2d<f32>;

struct MRTOut {
	@location(0) out_a: vec4<f32>,
	@location(1) out_b: vec4<f32>,
}

@fragment
fn fs_main(in: GPGPUVertexOut) -> MRTOut {
	let dims = textureDimensions(a_in);
	let c = vec2<i32>(clamp(i32(floor(in.uv.x * f32(dims.x))), 0, i32(dims.x) - 1), clamp(i32(floor(in.uv.y * f32(dims.y))), 0, i32(dims.y) - 1));
	let a = textureLoad(a_in, c, 0);
	let b = textureLoad(b_in, c, 0);
	var out: MRTOut;
	out.out_a = vec4<f32>(a.x + 0.25, 0.0, 0.0, 1.0);
	out.out_b = vec4<f32>(b.x + 0.5, a.x, 0.0, 1.0);
	return out;
}
`
	// Pass 2: Custom @vertex entry + FragmentBindings override + FormatR32Float
	// with Sampler: nil (must automatically bind nearest sampler).
	customVSFragWGSL := `
@group(0) @binding(5) var r32_tex: texture_2d<f32>;
@group(0) @binding(6) var r32_samp: sampler;

struct CustomVSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn custom_vs(@builtin(vertex_index) vid: u32) -> CustomVSOut {
	var out: CustomVSOut;
	let x = select(-1.0, 3.0, vid == 1u);
	let y = select(-1.0, 3.0, vid == 2u);
	out.clip = vec4<f32>(x, y, 0.0, 1.0);
	out.uv = vec2<f32>(x * 0.5 + 0.5, 0.5 - y * 0.5);
	return out;
}

@fragment
fn custom_fs(in: CustomVSOut) -> @location(0) vec4<f32> {
	let s = textureSampleLevel(r32_tex, r32_samp, in.uv, 0.0);
	return vec4<f32>(s.x + 1.0, 0.0, 0.0, 1.0);
}
`
	initR32 := make([]float32, 4*4)
	for i := range initR32 {
		initR32[i] = 2.0
	}

	runner, err := render3d.NewGPGPURunner(nil, dev, render3d.GPGPURunnerDesc{
		Label:                 "test.mrt_custom_vs",
		ForceFragmentFallback: true,
		Variables: []render3d.GPGPUVariableDesc{
			{Name: "a", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
			{Name: "b", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatRGBA16Float},
			{Name: "scalar", Kind: render3d.GPGPUVarTexture2D, Width: 4, Height: 4, Format: gpu.FormatR32Float, InitialData: gpgpuPackFloat32s(initR32...)},
		},
		Passes: []render3d.ComputePassDesc{
			{
				Name:         "mrt",
				FragmentWGSL: mrtFragWGSL,
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "a", Access: render3d.GPGPUBindRead},
					{Binding: 1, Name: "b", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "a", Access: render3d.GPGPUBindWrite},
					{Binding: 3, Name: "b", Access: render3d.GPGPUBindWrite},
				},
			},
			{
				Name:          "r32_step",
				FragmentWGSL:  customVSFragWGSL,
				VertexEntry:   "custom_vs",
				FragmentEntry: "custom_fs",
				Dependencies:  []string{"mrt"},
				FragmentBindings: []render3d.GPGPUBinding{
					{Binding: 5, Name: "scalar", Access: render3d.GPGPUBindSampledTexture},
					{Binding: 6, Name: "scalar", Access: render3d.GPGPUBindSampler},
					{Binding: 7, Name: "scalar", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner MRT + custom VS: %v", err)
	}
	defer runner.Close()

	enc := dev.BeginEncoder()
	if err := runner.StepCount(enc, 2); err != nil {
		t.Fatalf("StepCount(2): %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	// After 2 steps: a.r = 0.5, b.r = 1.0, b.g = 0.25 (from step 1's a.r), scalar = 2 + 2 = 4.
	gotA := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("a").Texture(), gpu.TextureRegion{Width: 4, Height: 4}))
	gotB := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("b").Texture(), gpu.TextureRegion{Width: 4, Height: 4}))
	gotR32 := gpgpuUnpackFloat32s(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("scalar").Texture(), gpu.TextureRegion{Width: 4, Height: 4}))
	if !(math.Abs(float64(gotA[0][0]-0.5)) <= 0.01) {
		t.Fatalf("MRT a[0].r = %v, want 0.5", gotA[0][0])
	}
	if !(math.Abs(float64(gotB[0][0]-1.0)) <= 0.01) || !(math.Abs(float64(gotB[0][1]-0.25)) <= 0.01) {
		t.Fatalf("MRT b[0] = %v, want (1.0, 0.25, 0, 1)", gotB[0])
	}
	if !(math.Abs(float64(gotR32[0]-4.0)) <= 1e-4) {
		t.Fatalf("R32Float default-nearest scalar[0] = %v, want 4.0", gotR32[0])
	}
}

func TestGPGPURunner3DVolumeSampledDownstreamAndWriteTexture3D(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	const nx, ny, nz = 4, 2, 2
	sampleDownstreamWGSL := `
@group(0) @binding(0) var vol_tex: texture_3d<f32>;
@group(0) @binding(1) var vol_samp: sampler;
@group(0) @binding(2) var out2d: texture_storage_2d<rgba16float, write>;

@compute @workgroup_size(4, 2, 1)
fn cs_sample(@builtin(global_invocation_id) gid: vec3<u32>) {
	let dims = textureDimensions(out2d);
	if (gid.x >= dims.x || gid.y >= dims.y) { return; }
	let u = (f32(gid.x) + 0.5) / f32(dims.x);
	let v = (f32(gid.y) + 0.5) / f32(dims.y);
	// Sample z-slice 1 center (w = 0.75) of the 2-deep Dim3D texture.
	let s = textureSampleLevel(vol_tex, vol_samp, vec3<f32>(u, v, 0.75), 0.0);
	textureStore(out2d, vec2<i32>(i32(gid.x), i32(gid.y)), s);
}
`
	sampOpts := render3d.SamplerNearestClamp()
	runner, err := render3d.NewGPGPURunner(nil, dev, render3d.GPGPURunnerDesc{
		Label: "test.vol3d_downstream",
		Variables: []render3d.GPGPUVariableDesc{
			{Name: "vol", Kind: render3d.GPGPUVarTexture3D, Width: nx, Height: ny, Depth: nz, Format: gpu.FormatRGBA16Float, Sampler: &sampOpts},
			{Name: "slice", Kind: render3d.GPGPUVarTexture2D, Width: nx, Height: ny, Format: gpu.FormatRGBA16Float},
		},
		Uniforms: []render3d.GPGPUUniformDesc{{Name: "params", Size: 16}},
		Passes: []render3d.ComputePassDesc{
			{
				Name:          "write_vol",
				WGSL:          gpgpuVolume3DComputeWGSL,
				EntryPoint:    "cs_vol",
				WorkgroupSize: [3]uint32{2, 2, 2},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "params", Access: render3d.GPGPUBindUniform},
					{Binding: 1, Name: "vol", Access: render3d.GPGPUBindRead},
					{Binding: 2, Name: "vol", Access: render3d.GPGPUBindWrite},
				},
			},
			{
				Name:          "sample_vol",
				WGSL:          sampleDownstreamWGSL,
				EntryPoint:    "cs_sample",
				WorkgroupSize: [3]uint32{4, 2, 1},
				Dependencies:  []string{"write_vol"},
				Bindings: []render3d.GPGPUBinding{
					{Binding: 0, Name: "vol", Access: render3d.GPGPUBindSampledTexture},
					{Binding: 1, Name: "vol", Access: render3d.GPGPUBindSampler},
					{Binding: 2, Name: "slice", Access: render3d.GPGPUBindWrite},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("NewGPGPURunner 3D downstream: %v", err)
	}
	defer runner.Close()

	bpr, _, _, ok := runner.VolumeLayout("vol")
	if !ok || bpr != 256 {
		t.Fatalf("VolumeLayout = (%d, %v), want (256, true)", bpr, ok)
	}
	type volUniform struct{ NX, NY, NZ, RowU32 uint32 }
	if err := runner.SetUniform("params", volUniform{NX: nx, NY: ny, NZ: nz, RowU32: bpr / 4}); err != nil {
		t.Fatalf("SetUniform: %v", err)
	}

	// Test WriteTexture3D with tightly packed data (r = 3.0).
	tight := make([][4]float32, nx*ny*nz)
	for i := range tight {
		tight[i] = [4]float32{3.0, 0.0, 0.0, 1.0}
	}
	if err := runner.WriteTexture3D("vol", gpgpuPackRGBA16F(tight)); err != nil {
		t.Fatalf("WriteTexture3D tight: %v", err)
	}

	// Step once: write_vol increments r -> 3.5, g -> z+1 = 2.0 on slice z=1, copies
	// into Dim3D, then sample_vol samples z=1 into 2D slice in the SAME Step!
	enc := dev.BeginEncoder()
	if err := runner.Step(enc); err != nil {
		t.Fatalf("Step: %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	gotSlice := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("slice").Texture(), gpu.TextureRegion{Width: nx, Height: ny}))
	if !(math.Abs(float64(gotSlice[0][0]-3.5)) <= 0.02) || !(math.Abs(float64(gotSlice[0][1]-2.0)) <= 0.02) {
		t.Fatalf("downstream sampled 3D slice[0] = %v, want (3.5, 2.0, 0, 1)", gotSlice[0])
	}

	// Test WriteTexture3D with 256-byte-row-aligned data as well.
	aligned := make([]byte, int(bpr)*ny*nz)
	oneVox := gpgpuPackRGBA16F([][4]float32{{5.0, 1.0, 0.0, 1.0}})
	for z := range nz {
		for y := range ny {
			for x := range nx {
				off := (z*ny+y)*int(bpr) + x*8
				copy(aligned[off:off+8], oneVox)
			}
		}
	}
	if err := runner.WriteTexture3D("vol", aligned); err != nil {
		t.Fatalf("WriteTexture3D aligned: %v", err)
	}
	enc2 := dev.BeginEncoder()
	if err := runner.Step(enc2); err != nil {
		t.Fatalf("Step 2: %v", err)
	}
	dev.Submit(enc2.Finish())
	dev.WaitIdle()

	gotSlice2 := gpgpuUnpackRGBA16F(gpgpuReadTextureSync(t, sr, runner.CurrentTexture("slice").Texture(), gpu.TextureRegion{Width: nx, Height: ny}))
	if !(math.Abs(float64(gotSlice2[0][0]-5.5)) <= 0.02) || !(math.Abs(float64(gotSlice2[0][1]-3.0)) <= 0.02) {
		t.Fatalf("downstream sampled 3D slice[0] after aligned WriteTexture3D = %v, want (5.5, 3.0, 0, 1)", gotSlice2[0])
	}
}

package gpufluid

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// splitMix64Ref and seededCellJitterRef copy fluid3d.Domain's jitter hash so the WGSL u64 emulation can be checked bit for bit.
func splitMix64Ref(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func seededCellJitterRef(seed, subIndex, srcIdx uint64, i, j, k int) [3]float32 {
	base := seed ^ (subIndex * 0x9e3779b97f4a7c15) ^ (srcIdx * 0xbf58476d1ce4e5b9) ^
		(uint64(i) * 0x94d049bb133111eb) ^ (uint64(j) * 0xd6e8feb86659fd93) ^ (uint64(k) * 0xa5a3564e27f8862d)
	toUnit := func(h uint64) float32 {
		u := float32(h>>40) / float32(1<<24)
		return float32(u*2) - 1
	}
	return [3]float32{toUnit(splitMix64Ref(base + 1)), toUnit(splitMix64Ref(base + 2)), toUnit(splitMix64Ref(base + 3))}
}

const testProbeWGSL = `@compute @workgroup_size(4, 4, 4)
fn jitter_probe(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let b = jitter_base(0u, gid.x, gid.y, gid.z);
	scalar_in[cell_idx(gid.x, gid.y, gid.z)] = vec4<f32>(jitter_unit(b, 1u), jitter_unit(b, 2u), jitter_unit(b, 3u), 0.0);
}

@compute @workgroup_size(4, 4, 4)
fn copy_vel_in_out(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	vel_out[idx] = vel_in[idx];
}

@compute @workgroup_size(4, 4, 4)
fn copy_vel_out_in(@builtin(global_invocation_id) gid: vec3<u32>) {
	if (gid.x >= params.dims.x || gid.y >= params.dims.y || gid.z >= params.dims.z) {
		return;
	}
	let idx = cell_idx(gid.x, gid.y, gid.z);
	vel_in[idx] = vel_out[idx];
}
`

type probeRenderer interface {
	Device() *gpu.Device
	WaitIdle()
	LastError() error
}

// forEachProbeRenderer runs fn on the software renderer and, where the host has a GPU with compute and 3D textures, on the hardware renderer.
func forEachProbeRenderer(t *testing.T, fn func(t *testing.T, r probeRenderer)) {
	t.Run("software", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
		t.Cleanup(sr.Close)
		fn(t, sr)
	})
	t.Run("hardware", func(t *testing.T) {
		hw, err := gpu.NewHardwareRenderer(16, 16, gpu.FormatUndefined)
		if err != nil {
			t.Skipf("no hardware renderer: %v", err)
		}
		t.Cleanup(hw.Close)
		if dev := hw.Device(); !dev.SupportsCompute() || !dev.SupportsTexture3D() {
			t.Skip("hardware renderer lacks compute shaders or 3D textures")
		}
		fn(t, hw)
	})
}

func newProbeDomain(t *testing.T, sr probeRenderer, cfg fluid3d.Config) *GPUDomain {
	t.Helper()
	g, err := NewGPUDomain(nil, sr.Device(), cfg, GPUDomainOptions{Label: "probe"})
	if err != nil {
		t.Fatalf("NewGPUDomain: %v", err)
	}
	t.Cleanup(func() { _ = g.Close() })
	if !g.UsesGPU() {
		t.Fatal("expected the GPU compute path")
	}
	return g
}

func (g *GPUDomain) probePipeline(t *testing.T, entry string) *gpu.ComputePipeline {
	t.Helper()
	mod, err := gpu.CompileWGSL(gpuDomainSimBindingsWGSL + "\n" + testProbeWGSL)
	if err != nil {
		t.Fatalf("compile probe: %v", err)
	}
	p, err := g.dev.CreateComputePipeline(g.cx, gpu.ComputePipelineDesc{
		Label:   "probe " + entry,
		Compute: gpu.ShaderStage{Module: mod, EntryPoint: entry},
		Layouts: []*gpu.BindGroupLayout{g.simLayout},
	})
	if err != nil {
		t.Fatalf("probe pipeline %s: %v", entry, err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func (g *GPUDomain) readGridsNow(t *testing.T, sr probeRenderer) Grids {
	t.Helper()
	var out Grids
	var readErr error
	done := false
	g.ReadGrids(func(gr Grids, err error) { out, readErr, done = gr, err, true })
	if !done {
		sr.WaitIdle()
	}
	if !done || readErr != nil {
		t.Fatalf("ReadGrids: done=%v err=%v", done, readErr)
	}
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	return out
}

func putU64LE(b []byte, v uint64) {
	for i := range 8 {
		b[i] = byte(v >> (8 * i))
	}
}

func TestJitterHashMatchesCPU(t *testing.T) {
	forEachProbeRenderer(t, testJitterHashMatchesCPU)
}

func testJitterHashMatchesCPU(t *testing.T, sr probeRenderer) {
	// ReactionSpeed > 0 makes ReadGrids return the fuel channel the probe writes the third component to.
	cfg := fluid3d.Config{NX: 9, NY: 5, NZ: 6, Vorticity: 0.5, ReactionSpeed: 1}
	g := newProbeDomain(t, sr, cfg)
	seed, subIndex, srcIdx := uint64(0xdeadbeefcafef00d), uint64(1_234_567), uint64(3)
	sub := make([]byte, gpuFluidSubstepSize)
	putU64LE(sub, seed^(subIndex*jitterSubMul))
	rec := make([]byte, gpuFluidSourceSize)
	putU64LE(rec[96:], srcIdx*jitterSrcMul)
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams(1))
	g.dev.WriteBuffer(g.substepBuf, 0, sub)
	g.dev.WriteBuffer(g.sourcesBuf, 0, rec)
	enc := g.dev.BeginEncoder()
	pass := enc.BeginComputePass()
	pass.SetPipeline(g.probePipeline(t, "jitter_probe"))
	pass.SetBindGroup(0, g.simGroupA, 0)
	wx, wy, wz := g.dispatchDims()
	if err := pass.Dispatch(wx, wy, wz); err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	pass.End()
	g.dev.Submit(enc.Finish())
	got := g.readGridsNow(t, sr)
	for k := range cfg.NZ {
		for j := range cfg.NY {
			for i := range cfg.NX {
				c := i + cfg.NX*(j+cfg.NY*k)
				want := seededCellJitterRef(seed, subIndex, srcIdx, i, j, k)
				have := [3]float32{got.Density[c], got.Temperature[c], got.Fuel[c]}
				if have != want {
					t.Fatalf("jitter at (%d,%d,%d) = %v, want %v", i, j, k, have, want)
				}
			}
		}
	}
}

// refConfinement is a Go transcription of the collocated vorticity confinement the GPU applies, written from fluid3d.Domain's staggered version: curl and its magnitude at interior cells, force N x curl * coeff at interior cells, and the [1/4, 1/2, 1/4] face-averaging weights per axis.
func refConfinement(nx, ny, nz int, invH [3]float32, coeff float32, vel [][3]float32) [][3]float32 {
	n := nx * ny * nz
	plane := nx * ny
	interior := func(i, j, k int) bool { return i > 0 && j > 0 && k > 0 && i < nx-1 && j < ny-1 && k < nz-1 }
	h := [3]float64{0.5 * float64(invH[0]), 0.5 * float64(invH[1]), 0.5 * float64(invH[2])}
	curl := make([][3]float64, n)
	mag := make([]float64, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				if !interior(i, j, k) {
					continue
				}
				at := func(o, a int) float64 { return float64(vel[c+o][a]) }
				w := [3]float64{
					(at(nx, 2)-at(-nx, 2))*h[1] - (at(plane, 1)-at(-plane, 1))*h[2],
					(at(plane, 0)-at(-plane, 0))*h[2] - (at(1, 2)-at(-1, 2))*h[0],
					(at(1, 1)-at(-1, 1))*h[0] - (at(nx, 0)-at(-nx, 0))*h[1],
				}
				curl[c] = w
				mag[c] = math.Sqrt(w[0]*w[0] + w[1]*w[1] + w[2]*w[2])
			}
		}
	}
	force := make([][3]float64, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				if !interior(i, j, k) {
					continue
				}
				g := [3]float64{(mag[c+1] - mag[c-1]) * h[0], (mag[c+nx] - mag[c-nx]) * h[1], (mag[c+plane] - mag[c-plane]) * h[2]}
				gl := math.Sqrt(g[0]*g[0]+g[1]*g[1]+g[2]*g[2]) + 1e-5
				nv := [3]float64{g[0] / gl, g[1] / gl, g[2] / gl}
				w := curl[c]
				force[c] = [3]float64{
					(nv[1]*w[2] - nv[2]*w[1]) * float64(coeff),
					(nv[2]*w[0] - nv[0]*w[2]) * float64(coeff),
					(nv[0]*w[1] - nv[1]*w[0]) * float64(coeff),
				}
			}
		}
	}
	out := make([][3]float32, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				pos := [3]int{i, j, k}
				dims := [3]int{nx, ny, nz}
				stride := [3]int{1, nx, plane}
				for a := range 3 {
					f := 0.5 * force[c][a]
					if pos[a] > 0 {
						f += 0.25 * force[c-stride[a]][a]
					}
					if pos[a] < dims[a]-1 {
						f += 0.25 * force[c+stride[a]][a]
					}
					out[c][a] = vel[c][a] + float32(f)
				}
			}
		}
	}
	return out
}

func TestVorticityConfinementKernelMatchesReference(t *testing.T) {
	forEachProbeRenderer(t, testVorticityConfinementKernelMatchesReference)
}

func testVorticityConfinementKernelMatchesReference(t *testing.T, sr probeRenderer) {
	cfg := fluid3d.Config{NX: 7, NY: 8, NZ: 6, Size: [3]float32{1.4, 1.6, 1}, Boundary: fluid3d.BoundaryOpen, Vorticity: 0.8}
	g := newProbeDomain(t, sr, cfg)
	n := cfg.NX * cfg.NY * cfg.NZ
	vel := make([][3]float32, n)
	cols := [3][]float32{make([]float32, n), make([]float32, n), make([]float32, n)}
	for k := range cfg.NZ {
		for j := range cfg.NY {
			for i := range cfg.NX {
				c := i + cfg.NX*(j+cfg.NY*k)
				x, y, z := float64(i), float64(j), float64(k)
				vel[c] = [3]float32{
					float32(math.Sin(0.9*y+0.3*z) * 0.8),
					float32(math.Cos(0.7*x)*0.5 + 0.1*z*z),
					float32(math.Sin(0.5*x+0.4*y) * math.Cos(0.6*z)),
				}
				for a := range 3 {
					cols[a][c] = vel[c][a]
				}
			}
		}
	}
	params := g.encodeParams(0)
	g.dev.WriteBuffer(g.paramsBuf, 0, params)
	enc := g.dev.BeginEncoder()
	for a, f := range []GridField{GridVelX, GridVelY, GridVelZ} {
		if err := g.WriteGrid(enc, f, cols[a]); err != nil {
			t.Fatalf("WriteGrid: %v", err)
		}
	}
	pass := enc.BeginComputePass()
	wx, wy, wz := g.dispatchDims()
	for _, p := range []*gpu.ComputePipeline{g.probePipeline(t, "copy_vel_in_out"), g.pipeVortCurl, g.pipeVortForce, g.pipeVortApply, g.probePipeline(t, "copy_vel_out_in")} {
		pass.SetPipeline(p)
		pass.SetBindGroup(0, g.simGroupA, 0)
		if err := pass.Dispatch(wx, wy, wz); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
	}
	pass.End()
	g.dev.Submit(enc.Finish())
	got := g.readGridsNow(t, sr)

	f32 := func(off int) float32 {
		return math.Float32frombits(uint32(params[off]) | uint32(params[off+1])<<8 | uint32(params[off+2])<<16 | uint32(params[off+3])<<24)
	}
	want := refConfinement(cfg.NX, cfg.NY, cfg.NZ, [3]float32{f32(32), f32(36), f32(40)}, f32(112), vel)
	var maxDelta, maxErr float64
	for c := range n {
		have := [3]float32{got.VelX[c], got.VelY[c], got.VelZ[c]}
		for a := range 3 {
			maxDelta = max(maxDelta, math.Abs(float64(want[c][a]-vel[c][a])))
			maxErr = max(maxErr, math.Abs(float64(have[a]-want[c][a])))
		}
	}
	t.Logf("confinement moved velocity by up to %.4g; max |GPU - reference| = %.3g", maxDelta, maxErr)
	if maxDelta < 1e-3 {
		t.Fatalf("confinement moved velocity by only %.3g, so the comparison proves nothing", maxDelta)
	}
	if maxErr > 1e-5 {
		t.Fatalf("max |GPU - reference| = %.3g, want <= 1e-5", maxErr)
	}
}

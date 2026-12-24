package gpufluid

import (
	"math"
	"slices"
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
fn copy_faces_a_to_b(@builtin(global_invocation_id) gid: vec3<u32>) {
	let nx = params.dims.x;
	let ny = params.dims.y;
	let nz = params.dims.z;
	if (gid.x > nx || gid.y > ny || gid.z > nz) {
		return;
	}
	if (gid.y < ny && gid.z < nz) {
		let f = u_idx(gid.x, gid.y, gid.z);
		vel_b[f] = vel_a[f];
	}
	if (gid.x < nx && gid.z < nz) {
		let f = v_idx(gid.x, gid.y, gid.z);
		vel_b[f] = vel_a[f];
	}
	if (gid.x < nx && gid.y < ny) {
		let f = w_idx(gid.x, gid.y, gid.z);
		vel_b[f] = vel_a[f];
	}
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
	pass.SetBindGroup(0, g.simGroup, 0)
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

// cellsToFaces writes cell-centered velocities onto MAC faces as WriteGrid does: the mean of the two cells a face separates, and the one cell's value on a wall face.
func cellsToFaces(nx, ny, nz int, vel [][3]float32) (u, v, w []float32) {
	u = make([]float32, (nx+1)*ny*nz)
	v = make([]float32, nx*(ny+1)*nz)
	w = make([]float32, nx*ny*(nz+1))
	c := func(i, j, k, a int) float32 { return vel[i+nx*(j+ny*k)][a] }
	for k := range nz {
		for j := range ny {
			for i := 0; i <= nx; i++ {
				u[i+(nx+1)*(j+ny*k)] = faceMean(c(max(i, 1)-1, j, k, 0), c(min(i, nx-1), j, k, 0), i, nx)
			}
		}
	}
	for k := range nz {
		for j := 0; j <= ny; j++ {
			for i := range nx {
				v[i+nx*(j+(ny+1)*k)] = faceMean(c(i, max(j, 1)-1, k, 1), c(i, min(j, ny-1), k, 1), j, ny)
			}
		}
	}
	for k := 0; k <= nz; k++ {
		for j := range ny {
			for i := range nx {
				w[i+nx*(j+ny*k)] = faceMean(c(i, j, max(k, 1)-1, 2), c(i, j, min(k, nz-1), 2), k, nz)
			}
		}
	}
	return u, v, w
}

func faceMean(lo, hi float32, pos, n int) float32 {
	switch pos {
	case 0:
		return hi
	case n:
		return lo
	}
	return 0.5 * (lo + hi)
}

// refConfinement is a float64 transcription of fluid3d.Domain's staggered vorticity confinement: curl of the face velocities averaged onto cells and its magnitude at interior cells, force N x curl * coeff at interior cells, and each interior face moved by the mean force of the two cells it separates.
func refConfinement(nx, ny, nz int, invH [3]float32, coeff float32, u, v, w []float32) (uo, vo, wo []float32) {
	n := nx * ny * nz
	plane := nx * ny
	interior := func(i, j, k int) bool { return i > 0 && j > 0 && k > 0 && i < nx-1 && j < ny-1 && k < nz-1 }
	h := [3]float64{0.5 * float64(invH[0]), 0.5 * float64(invH[1]), 0.5 * float64(invH[2])}
	cu := func(i, j, k int) float64 { f := i + (nx+1)*(j+ny*k); return 0.5 * (float64(u[f]) + float64(u[f+1])) }
	cv := func(i, j, k int) float64 { f := i + nx*(j+(ny+1)*k); return 0.5 * (float64(v[f]) + float64(v[f+nx])) }
	cw := func(i, j, k int) float64 { f := i + nx*(j+ny*k); return 0.5 * (float64(w[f]) + float64(w[f+plane])) }
	curl := make([][3]float64, n)
	mag := make([]float64, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				if !interior(i, j, k) {
					continue
				}
				c := i + nx*(j+ny*k)
				wv := [3]float64{
					(cw(i, j+1, k)-cw(i, j-1, k))*h[1] - (cv(i, j, k+1)-cv(i, j, k-1))*h[2],
					(cu(i, j, k+1)-cu(i, j, k-1))*h[2] - (cw(i+1, j, k)-cw(i-1, j, k))*h[0],
					(cv(i+1, j, k)-cv(i-1, j, k))*h[0] - (cu(i, j+1, k)-cu(i, j-1, k))*h[1],
				}
				curl[c] = wv
				mag[c] = math.Sqrt(wv[0]*wv[0] + wv[1]*wv[1] + wv[2]*wv[2])
			}
		}
	}
	force := make([][3]float64, n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				if !interior(i, j, k) {
					continue
				}
				c := i + nx*(j+ny*k)
				g := [3]float64{(mag[c+1] - mag[c-1]) * h[0], (mag[c+nx] - mag[c-nx]) * h[1], (mag[c+plane] - mag[c-plane]) * h[2]}
				gl := math.Sqrt(g[0]*g[0]+g[1]*g[1]+g[2]*g[2]) + 1e-5
				nv := [3]float64{g[0] / gl, g[1] / gl, g[2] / gl}
				wv := curl[c]
				force[c] = [3]float64{
					(nv[1]*wv[2] - nv[2]*wv[1]) * float64(coeff),
					(nv[2]*wv[0] - nv[0]*wv[2]) * float64(coeff),
					(nv[0]*wv[1] - nv[1]*wv[0]) * float64(coeff),
				}
			}
		}
	}
	uo, vo, wo = slices.Clone(u), slices.Clone(v), slices.Clone(w)
	for k := range nz {
		for j := range ny {
			for i := 1; i < nx; i++ {
				c := i + nx*(j+ny*k)
				uo[i+(nx+1)*(j+ny*k)] += float32(0.5 * (force[c-1][0] + force[c][0]))
			}
		}
	}
	for k := range nz {
		for j := 1; j < ny; j++ {
			for i := range nx {
				c := i + nx*(j+ny*k)
				vo[i+nx*(j+(ny+1)*k)] += float32(0.5 * (force[c-nx][1] + force[c][1]))
			}
		}
	}
	for k := 1; k < nz; k++ {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				wo[c] += float32(0.5 * (force[c-plane][2] + force[c][2]))
			}
		}
	}
	return uo, vo, wo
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
	cx, cy, cz := g.dispatchDims()
	fx, fy, fz := g.faceDispatchDims()
	for _, d := range []struct {
		p       *gpu.ComputePipeline
		x, y, z uint32
	}{
		{g.probePipeline(t, "copy_faces_a_to_b"), fx, fy, fz},
		{g.pipeVortCurl, cx, cy, cz},
		{g.pipeVortForce, cx, cy, cz},
		{g.pipeVortApply, fx, fy, fz},
		{g.pipeCommit, fx, fy, fz},
	} {
		pass.SetPipeline(d.p)
		pass.SetBindGroup(0, g.simGroup, 0)
		if err := pass.Dispatch(d.x, d.y, d.z); err != nil {
			t.Fatalf("Dispatch: %v", err)
		}
	}
	pass.End()
	g.dev.Submit(enc.Finish())
	got := g.readGridsNow(t, sr)

	f32 := func(off int) float32 {
		return math.Float32frombits(uint32(params[off]) | uint32(params[off+1])<<8 | uint32(params[off+2])<<16 | uint32(params[off+3])<<24)
	}
	u, v, w := cellsToFaces(cfg.NX, cfg.NY, cfg.NZ, vel)
	before := cellVelocities(cfg.NX, cfg.NY, cfg.NZ, u, v, w)
	wu, wv, ww := refConfinement(cfg.NX, cfg.NY, cfg.NZ, [3]float32{f32(32), f32(36), f32(40)}, f32(112), u, v, w)
	want := cellVelocities(cfg.NX, cfg.NY, cfg.NZ, wu, wv, ww)
	have := [3][]float32{got.VelX, got.VelY, got.VelZ}
	var maxDelta, maxErr float64
	for a := range 3 {
		for c := range n {
			maxDelta = max(maxDelta, math.Abs(float64(want[a][c]-before[a][c])))
			maxErr = max(maxErr, math.Abs(float64(have[a][c]-want[a][c])))
		}
	}
	t.Logf("confinement moved velocity by up to %.4g; max |GPU - reference| = %.3g", maxDelta, maxErr)
	if !(maxDelta >= 1e-3) {
		t.Fatalf("confinement moved velocity by only %.3g, so the comparison proves nothing", maxDelta)
	}
	// Negated so a NaN, which max propagates, fails the check instead of passing it.
	if !(maxErr <= 1e-5) {
		t.Fatalf("max |GPU - reference| = %.3g, want <= 1e-5", maxErr)
	}
}

// cellVelocities averages all three axes of MAC faces onto cell centers.
func cellVelocities(nx, ny, nz int, u, v, w []float32) [3][]float32 {
	return [3][]float32{cellVelocity(nx, ny, nz, GridVelX, u), cellVelocity(nx, ny, nz, GridVelY, v), cellVelocity(nx, ny, nz, GridVelZ, w)}
}

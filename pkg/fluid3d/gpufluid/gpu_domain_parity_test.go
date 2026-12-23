package gpufluid_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid"
)

// sphereMask voxelises a sphere of radius r (in cells) centred at c as SourceMask weights 0.5 - d, with out-of-range weights the CPU clamps.
func sphereMask(nx, ny, nz int, c [3]float32, r float32) []float32 {
	m := make([]float32, nx*ny*nz)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				dx, dy, dz := float32(i)-c[0], float32(j)-c[1], float32(k)-c[2]
				d := float32(math.Sqrt(float64(dx*dx+dy*dy+dz*dz))) - r
				m[i+nx*(j+ny*k)] = 0.5 - d
			}
		}
	}
	m[0] = float32(math.NaN())
	m[1] = 7
	return m
}

type gridDiff struct {
	maxAbs float32
	peak   float32
}

func diffGrid(got, want []float32) gridDiff {
	var d gridDiff
	for i := range want {
		d.maxAbs = max(d.maxAbs, float32(math.Abs(float64(got[i]-want[i]))))
		d.peak = max(d.peak, float32(math.Abs(float64(want[i]))))
	}
	return d
}

func cellCenteredCPU(d *fluid3d.Domain) gpufluid.Grids {
	out := gpufluid.Grids{Density: d.Density(), Temperature: d.Temperature(), Fuel: d.Fuel(), Flame: d.Flame()}
	out.VelX = make([]float32, len(out.Density))
	out.VelY = make([]float32, len(out.Density))
	out.VelZ = make([]float32, len(out.Density))
	nx, ny, nz := d.Dims()
	u, v, w := d.VelX(), d.VelY(), d.VelZ()
	for k := range nz {
		for j := range ny {
			for i := range nx {
				c := i + nx*(j+ny*k)
				out.VelX[c] = 0.5 * (u[i+(nx+1)*(j+ny*k)] + u[i+1+(nx+1)*(j+ny*k)])
				out.VelY[c] = 0.5 * (v[i+nx*(j+(ny+1)*k)] + v[i+nx*(j+1+(ny+1)*k)])
				out.VelZ[c] = 0.5 * (w[c] + w[c+nx*ny])
			}
		}
	}
	return out
}

func runGPUAndCPU(t *testing.T, sr testRenderer, cfg fluid3d.Config, steps int, sources ...fluid3d.Source) (gpuGrids, cpuGrids gpufluid.Grids) {
	t.Helper()
	dev := sr.Device()
	gd, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{Label: "parity"})
	if err != nil {
		t.Fatalf("NewGPUDomain: %v", err)
	}
	defer gd.Close()
	if !gd.UsesGPU() {
		t.Fatal("expected the GPU compute path")
	}
	cpu, err := fluid3d.NewDomain(cfg)
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	for range steps {
		enc := dev.BeginEncoder()
		if err := gd.Step(enc, sources...); err != nil {
			t.Fatalf("GPUDomain.Step: %v", err)
		}
		dev.Submit(enc.Finish())
		cpu.Step(sources...)
	}
	gpuGrids = readGrids(t, sr, gd)
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	return gpuGrids, cellCenteredCPU(cpu)
}

// TestGPUDomainSourceMaskMatchesCPU checks SourceMask emission, decay and burning cell by cell against fluid3d.Domain in still air, where the two solvers' different velocity discretisations play no part.
func TestGPUDomainSourceMaskMatchesCPU(t *testing.T) {
	forEachRenderer(t, testSourceMaskMatchesCPU)
}

func testSourceMaskMatchesCPU(t *testing.T, sr testRenderer) {
	cfg := fluid3d.Config{
		NX: 8, NY: 8, NZ: 6,
		Size:               [3]float32{1, 1, 0.75},
		StepRate:           24,
		Substeps:           2,
		Boundary:           fluid3d.BoundaryClosed,
		Dissipation:        0.3,
		Cooling:            0.5,
		ReactionSpeed:      1.2,
		FlameSmoke:         0.7,
		FlameHeat:          0.9,
		Ignition:           0.4,
		PressureIterations: 4,
	}
	mask := sphereMask(cfg.NX, cfg.NY, cfg.NZ, [3]float32{3.5, 3, 2.5}, 2)
	emit := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask, Rate: 1.5, Temperature: 1.2, Fuel: 0.8}
	short := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask[:10], Rate: 9, Temperature: 9}
	gpuG, cpuG := runGPUAndCPU(t, sr, cfg, 4, emit, short)

	const tol = 1e-5
	for _, f := range []struct {
		name      string
		got, want []float32
	}{
		{"density", gpuG.Density, cpuG.Density},
		{"temperature", gpuG.Temperature, cpuG.Temperature},
		{"fuel", gpuG.Fuel, cpuG.Fuel},
		{"flame", gpuG.Flame, cpuG.Flame},
	} {
		d := diffGrid(f.got, f.want)
		t.Logf("%s: max |GPU - CPU| = %.3g (peak %.3g)", f.name, d.maxAbs, d.peak)
		if d.peak <= 0.01 {
			t.Fatalf("%s peak %.3g: the mask emitted nothing on the CPU", f.name, d.peak)
		}
		if d.maxAbs > tol {
			t.Errorf("%s: max |GPU - CPU| = %.3g, want <= %.0e", f.name, d.maxAbs, tol)
		}
	}
}

func cosine(a, b []float32) float64 {
	var ab, aa, bb float64
	for i := range a {
		ab += float64(a[i]) * float64(b[i])
		aa += float64(a[i]) * float64(a[i])
		bb += float64(b[i]) * float64(b[i])
	}
	return ab / math.Sqrt(aa*bb)
}

func sub(a, b []float32) []float32 {
	out := make([]float32, len(a))
	for i := range a {
		out[i] = a[i] - b[i]
	}
	return out
}

// TestGPUDomainVorticityMaskMatchesCPU runs a buoyant, jittered SourceMask plume with vorticity confinement on both solvers for three steps. The GPU keeps velocity at cell centers and the CPU on staggered faces, so their densities differ by about 9% of the peak with or without vorticity; the test bounds that gap per voxel and checks that what vorticity adds (the run with Vorticity minus the run without) agrees cell by cell.
func TestGPUDomainVorticityMaskMatchesCPU(t *testing.T) {
	forEachRenderer(t, testVorticityMaskMatchesCPU)
}

func testVorticityMaskMatchesCPU(t *testing.T, sr testRenderer) {
	cfg := fluid3d.Config{
		NX: 10, NY: 12, NZ: 10,
		Size:               [3]float32{1, 1.2, 1},
		StepRate:           24,
		Substeps:           1,
		Seed:               7,
		Boundary:           fluid3d.BoundaryOpen,
		Buoyancy:           0.6,
		HeatBuoyancy:       1.2,
		Vorticity:          0.6,
		Dissipation:        0.1,
		Cooling:            0.3,
		PressureIterations: 24,
	}
	mask := sphereMask(cfg.NX, cfg.NY, cfg.NZ, [3]float32{4.5, 3, 4.5}, 2.2)
	emit := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask, Rate: 2, Temperature: 1.5, Velocity: [3]float32{0.2, 0.8, 0}}
	const steps = 3
	gpuV, cpuV := runGPUAndCPU(t, sr, cfg, steps, emit)
	plain := cfg
	plain.Vorticity = 0
	gpu0, cpu0 := runGPUAndCPU(t, sr, plain, steps, emit)

	dens := diffGrid(gpuV.Density, cpuV.Density)
	gpuEffect, cpuEffect := sub(gpuV.VelX, gpu0.VelX), sub(cpuV.VelX, cpu0.VelX)
	effect := diffGrid(gpuEffect, cpuEffect)
	cos := cosine(gpuEffect, cpuEffect)
	t.Logf("density: max |GPU - CPU| = %.4g (peak %.4g), %.4g without vorticity", dens.maxAbs, dens.peak, diffGrid(gpu0.Density, cpu0.Density).maxAbs)
	t.Logf("vorticity's velX contribution: max |GPU - CPU| = %.4g (CPU peak %.4g), cosine %.3f", effect.maxAbs, effect.peak, cos)
	if dens.peak <= 0.1 || effect.peak <= 0.05 {
		t.Fatalf("density peak %.3g, vorticity contribution peak %.3g: the plume never formed", dens.peak, effect.peak)
	}
	if dens.maxAbs > 0.03 {
		t.Errorf("density: max |GPU - CPU| = %.4g, want <= 0.03", dens.maxAbs)
	}
	if effect.maxAbs > 0.035 {
		t.Errorf("vorticity's velX contribution: max |GPU - CPU| = %.4g, want <= 0.035", effect.maxAbs)
	}
	if cos < 0.95 {
		t.Errorf("vorticity's velX contribution: cosine %.3f between GPU and CPU, want >= 0.95", cos)
	}
}

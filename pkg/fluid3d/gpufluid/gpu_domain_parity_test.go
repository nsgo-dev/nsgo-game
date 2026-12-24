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
		diff := math.Abs(float64(got[i] - want[i]))
		if math.IsNaN(diff) {
			// A NaN would make maxAbs NaN and every "maxAbs > tol" check pass, so count it as an infinite difference.
			diff = math.Inf(1)
		}
		d.maxAbs = max(d.maxAbs, float32(diff))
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
		if !(d.peak > 0.01) {
			t.Fatalf("%s peak %.3g: the mask emitted nothing on the CPU", f.name, d.peak)
		}
		if !(d.maxAbs <= tol) {
			t.Errorf("%s: max |GPU - CPU| = %.3g, want <= %.0e", f.name, d.maxAbs, tol)
		}
	}
}

// TestGPUDomainPlumeMatchesCPU runs flowing plumes on both solvers for 30 steps and compares every grid voxel by voxel: an open-boundary buoyant SourceMask plume with vorticity confinement and source jitter, and a closed-box fire fed by a sphere and a box source over two substeps. Both paths solve the same discrete equations on the same staggered grid, so they differ only by float rounding.
func TestGPUDomainPlumeMatchesCPU(t *testing.T) {
	forEachRenderer(t, testPlumeMatchesCPU)
}

func testPlumeMatchesCPU(t *testing.T, sr testRenderer) {
	open := fluid3d.Config{
		NX: 6, NY: 8, NZ: 6,
		Size:               [3]float32{0.6, 0.8, 0.6},
		StepRate:           24,
		Substeps:           1,
		Seed:               7,
		Boundary:           fluid3d.BoundaryOpen,
		Buoyancy:           0.6,
		HeatBuoyancy:       1.2,
		Vorticity:          0.6,
		Dissipation:        0.1,
		Cooling:            0.3,
		PressureIterations: 8,
	}
	mask := sphereMask(open.NX, open.NY, open.NZ, [3]float32{2.5, 2, 2.5}, 1.6)
	plume := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask, Rate: 2, Temperature: 1.5, Velocity: [3]float32{0.2, 0.8, 0}}

	closed := fluid3d.Config{
		NX: 5, NY: 7, NZ: 5,
		Size:               [3]float32{1, 1.4, 1},
		StepRate:           30,
		Substeps:           2,
		Seed:               3,
		Boundary:           fluid3d.BoundaryClosed,
		Buoyancy:           0.8,
		HeatBuoyancy:       1.5,
		Vorticity:          0.4,
		Dissipation:        0.2,
		Cooling:            0.4,
		ReactionSpeed:      1.5,
		FlameSmoke:         0.8,
		FlameHeat:          1.2,
		Ignition:           0.3,
		PressureIterations: 6,
	}
	burner := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0, -0.3, 0}, [3]float32{0.45, 0.3, 0.45}, 1.5, 1.4, [3]float32{0, 0.6, 0})
	burner.Fuel = 1.5
	draft := fluid3d.SourceFromLocalBounds(fluid3d.SourceBox, [3]float32{-0.25, 0.1, 0}, [3]float32{0.2, 0.3, 0.3}, 0, 0, [3]float32{0.9, 0, -0.3})

	const steps = 30
	for _, tc := range []struct {
		name    string
		cfg     fluid3d.Config
		sources []fluid3d.Source
	}{
		{"open-vorticity-mask", open, []fluid3d.Source{plume}},
		{"closed-fire-substeps", closed, []fluid3d.Source{burner, draft}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gpuG, cpuG := runGPUAndCPU(t, sr, tc.cfg, steps, tc.sources...)
			fields := []struct {
				name      string
				got, want []float32
			}{
				{"density", gpuG.Density, cpuG.Density},
				{"temperature", gpuG.Temperature, cpuG.Temperature},
				{"velX", gpuG.VelX, cpuG.VelX},
				{"velY", gpuG.VelY, cpuG.VelY},
				{"velZ", gpuG.VelZ, cpuG.VelZ},
			}
			if tc.cfg.FireEnabled() {
				fields = append(fields, struct {
					name      string
					got, want []float32
				}{"fuel", gpuG.Fuel, cpuG.Fuel})
			}
			for _, f := range fields {
				d := diffGrid(f.got, f.want)
				t.Logf("%s after %d steps: max |GPU - CPU| = %.3g (CPU peak %.3g, %.2g of it)", f.name, steps, d.maxAbs, d.peak, d.maxAbs/d.peak)
				if !(d.peak > 0.01) {
					t.Fatalf("%s peak %.3g: the plume never formed", f.name, d.peak)
				}
				if !(d.maxAbs <= plumeTolerance*d.peak) {
					t.Errorf("%s: max |GPU - CPU| = %.3g, want <= %.0e of the CPU peak %.3g", f.name, d.maxAbs, plumeTolerance, d.peak)
				}
			}
		})
	}
}

// plumeTolerance bounds the per-voxel difference after 30 steps as a fraction of the CPU grid's peak magnitude.
const plumeTolerance = 1e-4

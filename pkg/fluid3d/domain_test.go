package fluid3d_test

import (
	"errors"
	"math"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

func goldenCampfireDomain(t *testing.T) (*fluid3d.Domain, fluid3d.Source) {
	t.Helper()
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           20,
		NY:           28,
		NZ:           20,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Substeps:     1,
		Seed:         7,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.0,
		Vorticity:    0.3,
		Dissipation:  0.2,
		Cooling:      1.5,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.45, 0},
		[3]float32{0.25, 0.1, 0.25},
		2.0,
		1.0,
		[3]float32{0, 0.5, 0},
	)
	return dom, src
}

// goldenHash48Steps is the bit-exact FNV-1a digest of the 20x28x20 campfire domain after 48 fixed steps.
// It must match identically under GOMAXPROCS=1 and GOMAXPROCS=8 and across amd64 and arm64.
const goldenHash48Steps uint64 = 0xddcede73d768f824

func TestDomainDeterminism48Steps(t *testing.T) {
	run := func(procs int) uint64 {
		prev := runtime.GOMAXPROCS(procs)
		defer runtime.GOMAXPROCS(prev)
		dom, src := goldenCampfireDomain(t)
		for range 48 {
			dom.Step(src)
		}
		if dom.StepCount() != 48 {
			t.Fatalf("StepCount = %d, want 48", dom.StepCount())
		}
		if !(dom.TotalDensity() > 0) {
			t.Fatal("expected positive smoke density after 48 steps")
		}
		return dom.Hash()
	}

	h1 := run(1)
	h8 := run(8)
	if h1 != h8 {
		t.Fatalf("hash differs by GOMAXPROCS: GOMAXPROCS=1 -> 0x%016x, GOMAXPROCS=8 -> 0x%016x", h1, h8)
	}
	if goldenHash48Steps == 0 {
		t.Fatalf("record goldenHash48Steps = 0x%016x", h1)
	}
	if h1 != goldenHash48Steps {
		t.Fatalf("48-step hash = 0x%016x, want committed golden 0x%016x", h1, goldenHash48Steps)
	}
}

func TestDomainParallelDeterminism(t *testing.T) {
	// 24*32*24 = 18,432 cells exceeds parallelCellThreshold (16,384) so Z-slab workers run.
	run := func(procs int) uint64 {
		prev := runtime.GOMAXPROCS(procs)
		defer runtime.GOMAXPROCS(prev)
		dom, err := fluid3d.NewDomain(fluid3d.Config{
			NX:           24,
			NY:           32,
			NZ:           24,
			Size:         [3]float32{2, 3, 2},
			StepRate:     24,
			Seed:         7,
			Boundary:     fluid3d.BoundaryOpen,
			Buoyancy:     1.0,
			HeatBuoyancy: 2.0,
			Vorticity:    0.3,
			Dissipation:  0.2,
			Cooling:      1.5,
		})
		if err != nil {
			t.Fatalf("NewDomain: %v", err)
		}
		src := fluid3d.SourceFromLocalBounds(
			fluid3d.SourceSphere,
			[3]float32{0, -0.4, 0},
			[3]float32{0.25, 0.12, 0.25},
			2.0,
			1.0,
			[3]float32{0, 0.5, 0},
		)
		for range 12 {
			dom.Step(src)
		}
		return dom.Hash()
	}

	h1 := run(1)
	h8 := run(8)
	if h1 != h8 {
		t.Fatalf("parallel slab hash differs: GOMAXPROCS=1 -> 0x%016x, GOMAXPROCS=8 -> 0x%016x", h1, h8)
	}
}

func TestDomainSourceEdgeCasesAndRestoreGuards(t *testing.T) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX: 8, NY: 8, NZ: 8, Size: [3]float32{2, 2, 2}, StepRate: 24,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}

	// Non-finite DomainToSource must be skipped without poisoning density with NaN.
	nan := float32(math.NaN())
	badSrc := fluid3d.Source{
		Shape:          fluid3d.SourceBox,
		DomainToSource: [16]float32{nan, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1},
		Rate:           5,
		Temperature:    1,
	}
	dom.Step(badSrc)
	for i, d := range dom.Density() {
		if math.IsNaN(float64(d)) || math.IsInf(float64(d), 0) || d != 0 {
			t.Fatalf("non-finite DomainToSource poisoned cell %d with %v", i, d)
		}
	}

	// Huge enclosing source must not overflow int cell bounds and get skipped.
	hugeSrc := fluid3d.SourceFromLocalBounds(fluid3d.SourceBox, [3]float32{}, [3]float32{1e20, 1e20, 1e20}, 2, 0, [3]float32{})
	dom.Step(hugeSrc)
	if !(dom.TotalDensity() > 0) {
		t.Fatal("huge enclosing source injected zero density (cell AABB overflow)")
	}

	// Restore rejects negative Step.
	snap := dom.Snapshot()
	snap.Step = -1
	if dom.Restore(snap) {
		t.Fatal("Restore accepted negative Step")
	}
}

func TestDomainClosedMassConservation(t *testing.T) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           20,
		NY:           20,
		NZ:           20,
		Size:         [3]float32{2, 2, 2},
		StepRate:     24,
		Boundary:     fluid3d.BoundaryClosed,
		Buoyancy:     0.5,
		HeatBuoyancy: 0,
		Vorticity:    0,
		Dissipation:  0,
		Cooling:      0,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	// Seed a smooth interior density blob (away from walls) and step with no sources and zero dissipation.
	nx, ny, nz := dom.Dims()
	dens := dom.Density()
	for k := 0; k < nz; k++ {
		dz := (float32(k)+0.5)/float32(nz) - 0.5
		for j := 0; j < ny; j++ {
			dy := (float32(j)+0.5)/float32(ny) - 0.5
			for i := 0; i < nx; i++ {
				dx := (float32(i)+0.5)/float32(nx) - 0.5
				r2 := dx*dx + dy*dy + dz*dz
				if r2 < 0.04 {
					dens[i+nx*(j+ny*k)] = (0.04 - r2) * 25
				}
			}
		}
	}
	initial := dom.TotalDensity()
	if !(initial > 0) {
		t.Fatal("initial density must be positive")
	}
	for range 24 {
		dom.Step()
	}
	after := dom.TotalDensity()
	relErr := math.Abs(after-initial) / initial
	// Documented semi-Lagrangian closed-domain mass conservation tolerance: <= 5% over 24 steps.
	const maxRelDrift = 0.05
	if !(relErr <= maxRelDrift) {
		t.Fatalf("closed-domain density drift %.4f exceeds tolerance %.2f (initial=%.4f after=%.4f)", relErr, maxRelDrift, initial, after)
	}
}

func TestDomainHotPlumeRisesAndDivergenceBounded(t *testing.T) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           20,
		NY:           32,
		NZ:           20,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         42,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.5,
		Vorticity:    0.3,
		Dissipation:  0.1,
		Cooling:      1.0,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.4, 0},
		[3]float32{0.25, 0.12, 0.25},
		2.0,
		1.2,
		[3]float32{0, 0.4, 0},
	)

	dom.Step(src)
	cEarly := dom.DensityCentroid()
	for range 47 {
		dom.Step(src)
	}
	cLate := dom.DensityCentroid()
	if !(cLate[1] > cEarly[1]+0.15) {
		t.Fatalf("expected rising plume centroid: earlyY=%.4f lateY=%.4f", cEarly[1], cLate[1])
	}

	// Documented projected velocity divergence bound after 24 RBGS iterations: <= 0.15 s^-1.
	const maxDivergenceBound float32 = 0.15
	maxDiv := dom.MaxDivergence()
	if !(maxDiv <= maxDivergenceBound) {
		t.Fatalf("projected velocity MaxDivergence = %.6f exceeds bound %.4f", maxDiv, maxDivergenceBound)
	}
}

func TestDomainMovingSourceChangesInjection(t *testing.T) {
	domA, err := fluid3d.NewDomain(fluid3d.Config{
		NX: 16, NY: 16, NZ: 16, Size: [3]float32{2, 2, 2}, StepRate: 24,
		Boundary: fluid3d.BoundaryOpen, Buoyancy: 0.5,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	srcLeft := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{-0.3, 0, 0}, [3]float32{0.25, 0.25, 0.25}, 2, 0.5, [3]float32{})
	srcRight := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0.3, 0, 0}, [3]float32{0.25, 0.25, 0.25}, 2, 0.5, [3]float32{})

	for range 6 {
		domA.Step(srcLeft)
	}
	cLeft := domA.DensityCentroid()
	for range 12 {
		domA.Step(srcRight)
	}
	cMoved := domA.DensityCentroid()
	if !(cLeft[0] < -0.15) {
		t.Fatalf("expected left-biased centroid before moving source, got X=%.4f", cLeft[0])
	}
	if !(cMoved[0] > cLeft[0]+0.2) {
		t.Fatalf("expected centroid to shift right after moving source: before=%.4f after=%.4f", cLeft[0], cMoved[0])
	}
}

func TestDomainSnapshotRestoreByteIdentical(t *testing.T) {
	dom, src := goldenCampfireDomain(t)
	for range 12 {
		dom.Step(src)
	}
	snap := dom.Snapshot()
	h12 := dom.Hash()
	for range 24 {
		dom.Step(src)
	}
	if dom.Hash() == h12 {
		t.Fatal("expected state to advance after 24 more steps")
	}
	if !dom.Restore(snap) {
		t.Fatal("Restore returned false")
	}
	if dom.StepCount() != 12 || dom.Hash() != h12 {
		t.Fatalf("after Restore: step=%d hash=0x%016x, want step=12 hash=0x%016x", dom.StepCount(), dom.Hash(), h12)
	}
	for range 12 {
		dom.Step(src)
	}
	h24FromSnap := dom.Hash()

	fresh, src2 := goldenCampfireDomain(t)
	for range 24 {
		fresh.Step(src2)
	}
	if h24FromSnap != fresh.Hash() {
		t.Fatalf("restored+stepped hash 0x%016x != fresh hash 0x%016x", h24FromSnap, fresh.Hash())
	}
}

func TestDomainLightTransmittanceSelfShadowing(t *testing.T) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX: 16, NY: 16, NZ: 16, Size: [3]float32{2, 2, 2}, StepRate: 24,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	// Place a dense sphere in the center of the domain.
	src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0, 0, 0}, [3]float32{0.6, 0.6, 0.6}, 20, 0, [3]float32{})
	dom.Step(src)

	// Light coming from +Y (above).
	trans := dom.ComputeLightTransmittance(nil, [3]float32{0, 1, 0}, 4.0)
	nx, ny, _ := dom.Dims()
	topCell := trans[8+nx*(14+ny*8)]
	bottomCell := trans[8+nx*(1+ny*8)]
	if !(topCell >= 0.9) {
		t.Fatalf("sunlit top cell transmittance = %.4f, want >= 0.9", topCell)
	}
	if !(bottomCell < topCell-0.3) {
		t.Fatalf("expected strong self-shadowing below plume: top=%.4f bottom=%.4f", topCell, bottomCell)
	}
}

func TestDomainNegativeBuoyancySinks(t *testing.T) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:       16,
		NY:       24,
		NZ:       16,
		Size:     [3]float32{2, 3, 2},
		StepRate: 24,
		Boundary: fluid3d.BoundaryClosed,
		Buoyancy: -1,
	})
	if err != nil {
		t.Fatalf("NewDomain(Buoyancy: -1): %v", err)
	}
	// Release a dense puff at zero temperature in the middle of the domain.
	nx, ny, nz := dom.Dims()
	dens := dom.Density()
	for k := 0; k < nz; k++ {
		dz := (float32(k)+0.5)/float32(nz) - 0.5
		for j := 0; j < ny; j++ {
			dy := (float32(j)+0.5)/float32(ny) - 0.5
			for i := 0; i < nx; i++ {
				dx := (float32(i)+0.5)/float32(nx) - 0.5
				if r2 := dx*dx + dy*dy + dz*dz; r2 < 0.02 {
					dens[i+nx*(j+ny*k)] = 2
				}
			}
		}
	}
	start := dom.DensityCentroid()
	prev := start[1]
	for step := range 12 {
		dom.Step()
		c := dom.DensityCentroid()
		if !(c[1] < prev) {
			t.Fatalf("step %d: centroid Y %.5f did not fall below %.5f", step, c[1], prev)
		}
		prev = c[1]
	}
	if !(prev <= start[1]-0.03) {
		t.Fatalf("heavy puff sank only from Y=%.4f to Y=%.4f", start[1], prev)
	}
}

func TestConfigValidation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	cases := []struct {
		name string
		cfg  fluid3d.Config
	}{
		{"res_too_small", fluid3d.Config{Resolution: 2}},
		{"res_too_large", fluid3d.Config{Resolution: fluid3d.MaxAxisResolution + 1}},
		{"cell_cap_cube_128", fluid3d.Config{Resolution: 128, Size: [3]float32{1, 1, 1}}},
		{"explicit_cell_cap", fluid3d.Config{NX: 128, NY: 128, NZ: 128}},
		{"neg_stepRate", fluid3d.Config{StepRate: -1}},
		{"huge_stepRate", fluid3d.Config{StepRate: 500}},
		{"nan_buoyancy", fluid3d.Config{Buoyancy: nan}},
		{"inf_heat", fluid3d.Config{HeatBuoyancy: inf}},
		{"neg_inf_buoyancy", fluid3d.Config{Buoyancy: -inf}},
		{"neg_vorticity", fluid3d.Config{Vorticity: -0.1}},
		{"neg_dissipation", fluid3d.Config{Dissipation: -0.2}},
		{"neg_cooling", fluid3d.Config{Cooling: -1}},
		{"neg_reactionSpeed", fluid3d.Config{ReactionSpeed: -1}},
		{"nan_flameSmoke", fluid3d.Config{FlameSmoke: nan}},
		{"neg_flameHeat", fluid3d.Config{FlameHeat: -1}},
		{"inf_ignition", fluid3d.Config{Ignition: inf}},
		{"bad_substeps", fluid3d.Config{Substeps: -1}},
		{"huge_substeps", fluid3d.Config{Substeps: fluid3d.MaxSubsteps + 1}},
		{"bad_boundary", fluid3d.Config{Boundary: fluid3d.Boundary(9)}},
		{"tiny_size_overflow", fluid3d.Config{NX: 8, NY: 8, NZ: 8, Size: [3]float32{1e-25, 1, 1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fluid3d.NewDomain(tc.cfg); !errors.Is(err, fluid3d.ErrInvalidConfig) {
				t.Fatalf("NewDomain(%s) err = %v, want ErrInvalidConfig", tc.name, err)
			}
		})
	}
	// Tall 128-axis chimney stays under MaxCells (85*128*85 = 924,800 <= 1,048,576).
	if nx, ny, nz, err := fluid3d.GridDims(128, [3]float32{2, 3, 2}); err != nil {
		t.Fatalf("GridDims(128, 2x3x2) unexpected err: %v", err)
	} else if nx != 85 || ny != 128 || nz != 85 {
		t.Fatalf("GridDims(128, 2x3x2) = (%d,%d,%d), want (85,128,85)", nx, ny, nz)
	}
}

func BenchmarkDomainStep64(b *testing.B) {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           64,
		NY:           64,
		NZ:           64,
		Size:         [3]float32{2, 2, 2},
		StepRate:     24,
		Seed:         7,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.0,
		Vorticity:    0.3,
		Dissipation:  0.2,
		Cooling:      1.5,
	})
	if err != nil {
		b.Fatalf("NewDomain: %v", err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.4, 0},
		[3]float32{0.25, 0.15, 0.25},
		2.0,
		1.0,
		[3]float32{0, 0.5, 0},
	)
	// Warm up a few steps so plume fields are populated.
	for range 4 {
		dom.Step(src)
	}
	b.ResetTimer()
	for range b.N {
		dom.Step(src)
	}
}

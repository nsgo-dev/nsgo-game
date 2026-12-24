package fluid3d_test

import (
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

const fireIgnition float32 = 0.5

func fireDomain(t *testing.T) *fluid3d.Domain {
	t.Helper()
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:            24,
		NY:            32,
		NZ:            24,
		Size:          [3]float32{2, 3, 2},
		StepRate:      24,
		Seed:          11,
		Boundary:      fluid3d.BoundaryOpen,
		HeatBuoyancy:  2.0,
		Vorticity:     0.3,
		Dissipation:   0.1,
		Cooling:       1.5,
		ReactionSpeed: 2.0,
		FlameSmoke:    1.0,
		FlameHeat:     1.5,
		Ignition:      fireIgnition,
	})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	return dom
}

func fuelSource(temperature float32) fluid3d.Source {
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.4, 0},
		[3]float32{0.25, 0.12, 0.25},
		0,
		temperature,
		[3]float32{0, 0.5, 0},
	)
	src.Fuel = 4
	return src
}

func sum(grid []float32) float64 {
	var total float64
	for _, v := range grid {
		total += float64(v)
	}
	return total
}

func TestDomainFuelBurnsIntoConfinedFlameAndSmoke(t *testing.T) {
	dom := fireDomain(t)
	src := fuelSource(1)
	for range 24 {
		dom.Step(src)
	}
	flame, temp, dens := dom.Flame(), dom.Temperature(), dom.Density()
	flameCells, smokeCells := 0, 0
	for i, f := range flame {
		if !(f >= 0) || !(f <= 1) {
			t.Fatalf("flame[%d] = %v, want within [0, 1]", i, f)
		}
		if !(f <= 0) {
			flameCells++
			if !(temp[i] >= fireIgnition) {
				t.Fatalf("flame[%d] = %v in a cell at temperature %v below ignition %v", i, f, temp[i], fireIgnition)
			}
		}
		if dens[i] > 1e-3 {
			smokeCells++
		}
	}
	if flameCells == 0 {
		t.Fatal("expected flame from a fuel source above ignition")
	}
	if smokeCells <= 2*flameCells {
		t.Fatalf("flame spans %d cells against %d smoke cells, want a thin burning region under a wider plume", flameCells, smokeCells)
	}

	// Without the source the burning fuel is used up, the flame goes out, and the smoke it made remains;
	// fuel carried into cells that cooled below ignition stays unburnt.
	fuelAtCutoff := sum(dom.Fuel())
	for range 96 {
		dom.Step()
	}
	if total := sum(dom.Flame()); total != 0 {
		t.Fatalf("flame total %v after burn-out, want 0", total)
	}
	if total := sum(dom.Fuel()); !(total < 0.5*fuelAtCutoff) {
		t.Fatalf("fuel total %v after burn-out, want under half the %v at cutoff", total, fuelAtCutoff)
	}
	if !(dom.TotalDensity() > 0) {
		t.Fatal("expected burnt fuel to leave smoke")
	}
}

func TestDomainFuelBelowIgnitionDoesNotBurn(t *testing.T) {
	dom := fireDomain(t)
	src := fuelSource(fireIgnition * 0.5)
	for range 12 {
		dom.Step(src)
	}
	if total := sum(dom.Flame()); total != 0 {
		t.Fatalf("flame total %v below ignition, want 0", total)
	}
	if dom.TotalDensity() != 0 {
		t.Fatalf("density %v below ignition, want 0 from a smokeless fuel source", dom.TotalDensity())
	}
	if !(sum(dom.Fuel()) > 0) {
		t.Fatal("expected unburnt fuel to accumulate")
	}
}

func TestDomainFireDeterministicAndRestorable(t *testing.T) {
	// 24*32*24 = 18,432 cells exceeds the parallel threshold so Z-slab workers run the burn pass.
	run := func(procs int) uint64 {
		prev := runtime.GOMAXPROCS(procs)
		defer runtime.GOMAXPROCS(prev)
		dom := fireDomain(t)
		src := fuelSource(1)
		for range 12 {
			dom.Step(src)
		}
		return dom.Hash()
	}
	if h1, h8 := run(1), run(8); h1 != h8 {
		t.Fatalf("fire hash differs: GOMAXPROCS=1 -> 0x%016x, GOMAXPROCS=8 -> 0x%016x", h1, h8)
	}

	dom := fireDomain(t)
	src := fuelSource(1)
	for range 6 {
		dom.Step(src)
	}
	snap := dom.Snapshot()
	if snap.Fuel == nil || snap.Flame == nil {
		t.Fatal("snapshot of a fire domain must carry fuel and flame")
	}
	for range 6 {
		dom.Step(src)
	}
	want := dom.Hash()
	if !dom.Restore(snap) {
		t.Fatal("Restore rejected its own snapshot")
	}
	for range 6 {
		dom.Step(src)
	}
	if got := dom.Hash(); got != want {
		t.Fatalf("restored fire hash 0x%016x, want 0x%016x", got, want)
	}

	smokeOnly, err := fluid3d.NewDomain(fluid3d.Config{NX: 24, NY: 32, NZ: 24, Size: [3]float32{2, 3, 2}})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	if smokeOnly.Restore(snap) {
		t.Fatal("a domain without fire must refuse a snapshot carrying fuel")
	}
}

func TestDomainFuelIgnoredWithoutFire(t *testing.T) {
	_, src := goldenCampfireDomain(t)
	withFuel := src
	withFuel.Fuel = 4
	plain, _ := goldenCampfireDomain(t)
	fueled, _ := goldenCampfireDomain(t)
	if fueled.Fuel() != nil || fueled.Flame() != nil || fueled.SampleFlame(0.5, 0.1, 0.5) != 0 {
		t.Fatal("a domain without ReactionSpeed must not allocate fuel or flame")
	}
	for range 12 {
		plain.Step(src)
		fueled.Step(withFuel)
	}
	if plain.Hash() != fueled.Hash() {
		t.Fatalf("Source.Fuel changed a domain without fire: 0x%016x != 0x%016x", fueled.Hash(), plain.Hash())
	}
}

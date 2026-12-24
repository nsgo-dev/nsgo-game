package fluid3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

// stillDomain has no buoyancy, vorticity or decay, so with no source velocity the grids only change by emission.
func stillDomain(t *testing.T, stepRate float32) *fluid3d.Domain {
	t.Helper()
	dom, err := fluid3d.NewDomain(fluid3d.Config{NX: 8, NY: 8, NZ: 8, StepRate: stepRate, Boundary: fluid3d.BoundaryClosed})
	if err != nil {
		t.Fatalf("NewDomain: %v", err)
	}
	return dom
}

func cell(i, j, k int) int { return i + 8*(j+8*k) }

func TestMaskSourceEmitsExactlyInItsCells(t *testing.T) {
	dom := stillDomain(t, 24)
	mask := make([]float32, 8*8*8)
	mask[cell(1, 2, 3)] = 1
	mask[cell(6, 0, 7)] = 0.5
	mask[cell(4, 4, 4)] = 3                   // clamped to 1
	mask[cell(0, 7, 0)] = float32(math.NaN()) // treated as 0
	mask[cell(7, 7, 7)] = -1                  // outside
	src := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask, Rate: 24}
	dom.Step(src)
	want := map[int]float32{cell(1, 2, 3): 1, cell(6, 0, 7): 0.5, cell(4, 4, 4): 1}
	for idx, got := range dom.Density() {
		if w := want[idx]; got != w {
			t.Fatalf("density[%d] = %v, want %v", idx, got, w)
		}
	}

	short := stillDomain(t, 24)
	short.Step(fluid3d.Source{Shape: fluid3d.SourceMask, Mask: mask[:10], Rate: 24})
	if short.TotalDensity() != 0 {
		t.Fatal("mask with the wrong length emitted density")
	}
}

func TestReplaceSourceHoldsValuesAtAnyStepRate(t *testing.T) {
	src := fluid3d.SourceFromLocalBounds(fluid3d.SourceBox, [3]float32{}, [3]float32{0.75, 0.75, 0.75}, 0, 2, [3]float32{})
	src.Mode = fluid3d.EmitReplace
	src.Density = 0.8
	core := cell(4, 4, 4)
	for _, rate := range []float32{12, 24, 120} {
		dom := stillDomain(t, rate)
		for step := 0; step < 10; step++ {
			dom.Step(src)
			if got := dom.Density()[core]; got != 0.8 {
				t.Fatalf("stepRate %v step %d: density = %v, want 0.8", rate, step, got)
			}
			if got := dom.Temperature()[core]; got != 2 {
				t.Fatalf("stepRate %v step %d: temperature = %v, want 2", rate, step, got)
			}
		}
	}

	// Replace never lowers a cell that is already denser or hotter.
	dom := stillDomain(t, 24)
	hot := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: make([]float32, 8*8*8), Mode: fluid3d.EmitReplace, Density: 5, Temperature: 9}
	hot.Mask[core] = 1
	dom.Step(hot)
	dom.Step(src)
	if d, temp := dom.Density()[core], dom.Temperature()[core]; d != 5 || temp != 9 {
		t.Fatalf("replace lowered a cell to density %v temperature %v, want 5 and 9", d, temp)
	}
}

// A moving, decaying domain lowers emitter cells after injection; replace must still read back its exact values after each Step.
func TestReplaceSourceHoldsValuesUnderDecayAndFlow(t *testing.T) {
	src := fluid3d.SourceFromLocalBounds(fluid3d.SourceBox, [3]float32{}, [3]float32{0.75, 0.75, 0.75}, 0, 2, [3]float32{0, 1, 0})
	src.Mode = fluid3d.EmitReplace
	src.Density = 0.8
	core := cell(4, 4, 4)
	for _, rate := range []float32{12, 120} {
		dom, err := fluid3d.NewDomain(fluid3d.Config{NX: 8, NY: 8, NZ: 8, StepRate: rate, Substeps: 2, Dissipation: 1, Cooling: 1, Buoyancy: 0.5, HeatBuoyancy: 2, Vorticity: 0.5, Boundary: fluid3d.BoundaryClosed})
		if err != nil {
			t.Fatalf("NewDomain: %v", err)
		}
		for step := 0; step < 10; step++ {
			dom.Step(src)
			if got := dom.Density()[core]; got != 0.8 {
				t.Fatalf("stepRate %v step %d: density = %v, want 0.8", rate, step, got)
			}
			if got := dom.Temperature()[core]; got != 2 {
				t.Fatalf("stepRate %v step %d: temperature = %v, want 2", rate, step, got)
			}
		}
		if !(dom.Density()[cell(4, 7, 4)] > 0) {
			t.Fatalf("stepRate %v: smoke did not leave the emitter", rate)
		}
	}
}

func TestReplaceSourceIgnoresRateAndAddDependsOnStepRate(t *testing.T) {
	add := fluid3d.SourceFromLocalBounds(fluid3d.SourceBox, [3]float32{}, [3]float32{0.75, 0.75, 0.75}, 1, 0, [3]float32{})
	core := cell(4, 4, 4)
	a, b := stillDomain(t, 12), stillDomain(t, 120)
	for step := 0; step < 4; step++ {
		a.Step(add)
		b.Step(add)
	}
	if a.Density()[core] == b.Density()[core] {
		t.Fatalf("add mode density %v is independent of step rate", a.Density()[core])
	}

	rep := add
	rep.Mode = fluid3d.EmitReplace
	dom := stillDomain(t, 24)
	dom.Step(rep)
	if dom.TotalDensity() != 0 {
		t.Fatal("replace source with zero Density emitted density from Rate")
	}

	bad := rep
	bad.Mode = fluid3d.EmitMode(7)
	bad.Density = 1
	dom.Step(bad)
	if dom.TotalDensity() != 0 {
		t.Fatal("unknown emit mode emitted density")
	}
}

func TestSourceEnumStrings(t *testing.T) {
	if fluid3d.SourceMask.String() != "mask" || fluid3d.EmitAdd.String() != "add" || fluid3d.EmitReplace.String() != "replace" || fluid3d.EmitMode(9).String() != "unknown" {
		t.Fatal("unexpected enum strings")
	}
}

// TestSourceNoJitterAddsNoVelocity checks that vorticity's seeded perturbation moves the air around a still source, and that NoJitter leaves the air exactly at rest (#5038).
func TestSourceNoJitterAddsNoVelocity(t *testing.T) {
	moving := func(noJitter bool) int {
		d, err := fluid3d.NewDomain(fluid3d.Config{NX: 8, NY: 8, NZ: 8, StepRate: 24, Substeps: 1, Seed: 5, Vorticity: 1, PressureIterations: 4})
		if err != nil {
			t.Fatal(err)
		}
		src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{}, [3]float32{0.6, 0.6, 0.6}, 2, 0, [3]float32{})
		src.NoJitter = noJitter
		d.Step(src)
		n := 0
		for _, grid := range [][]float32{d.VelX(), d.VelY(), d.VelZ()} {
			for _, v := range grid {
				if v != 0 {
					n++
				}
			}
		}
		return n
	}
	if n := moving(false); n == 0 {
		t.Fatal("the jittered source moved no air, so the test shows nothing")
	}
	if n := moving(true); n != 0 {
		t.Fatalf("%d faces move around a NoJitter source, want none", n)
	}
}

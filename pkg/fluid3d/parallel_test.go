package fluid3d_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

func TestDomainWorkersBitIdentical(t *testing.T) {
	run := func(workers int) (uint64, []float32, []float32, []float32) {
		dom, err := fluid3d.NewDomain(fluid3d.Config{
			NX:            16,
			NY:            20,
			NZ:            16,
			Size:          [3]float32{2, 2.5, 2},
			StepRate:      24,
			Substeps:      1,
			Seed:          11,
			Boundary:      fluid3d.BoundaryOpen,
			Buoyancy:      1.0,
			HeatBuoyancy:  2.2,
			Vorticity:     0.35,
			Dissipation:   0.15,
			Cooling:       1.2,
			ReactionSpeed: 1.5,
			FlameSmoke:    0.8,
			FlameHeat:     2.0,
			Ignition:      0.4,
			Workers:       workers,
		})
		if err != nil {
			t.Fatalf("NewDomain: %v", err)
		}
		src := fluid3d.SourceFromLocalBounds(
			fluid3d.SourceSphere,
			[3]float32{0, -0.4, 0},
			[3]float32{0.3, 0.15, 0.3},
			2.0,
			1.2,
			[3]float32{0, 0.6, 0},
		)
		src.Fuel = 1.5
		for range 10 {
			dom.Step(src)
		}
		if !(dom.TotalDensity() > 0) {
			t.Fatalf("Workers=%d produced zero smoke density", workers)
		}
		return dom.Hash(),
			slices.Clone(dom.Density()),
			slices.Clone(dom.Temperature()),
			slices.Clone(dom.VelY())
	}

	h1, d1, t1, vy1 := run(1)
	for _, w := range []int{2, 4, 8, 64, 10000} {
		hw, dw, tw, vyw := run(w)
		if h1 != hw {
			t.Fatalf("Domain hash mismatch: Workers=1 -> %#016x, Workers=%d -> %#016x", h1, w, hw)
		}
		for i := range d1 {
			if math.Float32bits(d1[i]) != math.Float32bits(dw[i]) {
				t.Fatalf("Workers=%d density[%d] bit mismatch: %g vs %g", w, i, d1[i], dw[i])
			}
			if math.Float32bits(t1[i]) != math.Float32bits(tw[i]) {
				t.Fatalf("Workers=%d temp[%d] bit mismatch: %g vs %g", w, i, t1[i], tw[i])
			}
		}
		for i := range vy1 {
			if math.Float32bits(vy1[i]) != math.Float32bits(vyw[i]) {
				t.Fatalf("Workers=%d velY[%d] bit mismatch: %g vs %g", w, i, vy1[i], vyw[i])
			}
		}
	}
}

func TestLiquidDomainWorkersBitIdentical(t *testing.T) {
	type result struct {
		hash uint64
		pos  [][3]float32
		vel  [][3]float32
		sdf  []float32
	}
	run := func(workers int) result {
		cfg := damBreakConfig()
		cfg.Resolution = 12
		cfg.Viscosity = 0.002
		cfg.Workers = workers
		cfg.Obstacles = []fluid3d.Obstacle{
			fluid3d.ObstacleSphere{Center: [3]float32{0.1, -0.35, 0}, Radius: 0.12},
		}
		dom := damBreak(t, cfg)
		inflow := fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{0.3, 0.25, 0},
			HalfExtents: [3]float32{0.06, 0.06, 0.06},
			Velocity:    [3]float32{-0.8, -0.2, 0},
		}
		for range 6 {
			dom.Step(inflow)
		}
		for range 4 {
			dom.Step()
		}
		sdf := dom.SurfaceSDF(nil, 0)
		return result{
			hash: dom.Hash(),
			pos:  slices.Clone(dom.Positions()),
			vel:  slices.Clone(dom.Velocities()),
			sdf:  sdf,
		}
	}

	r1 := run(1)
	for _, w := range []int{2, 4, 8, 64, 10000} {
		rw := run(w)
		if r1.hash != rw.hash {
			t.Fatalf("LiquidDomain hash mismatch: Workers=1 -> %#016x, Workers=%d -> %#016x", r1.hash, w, rw.hash)
		}
		if len(r1.pos) != len(rw.pos) {
			t.Fatalf("particle count mismatch: %d vs %d", len(r1.pos), len(rw.pos))
		}
		for i := range r1.pos {
			for a := range 3 {
				if math.Float32bits(r1.pos[i][a]) != math.Float32bits(rw.pos[i][a]) {
					t.Fatalf("Workers=%d pos[%d][%d] diverged: %v vs %v", w, i, a, r1.pos[i], rw.pos[i])
				}
				if math.Float32bits(r1.vel[i][a]) != math.Float32bits(rw.vel[i][a]) {
					t.Fatalf("Workers=%d vel[%d][%d] diverged: %v vs %v", w, i, a, r1.vel[i], rw.vel[i])
				}
			}
		}
		if len(r1.sdf) != len(rw.sdf) {
			t.Fatalf("SDF len mismatch: %d vs %d", len(r1.sdf), len(rw.sdf))
		}
		for i := range r1.sdf {
			if math.Float32bits(r1.sdf[i]) != math.Float32bits(rw.sdf[i]) {
				t.Fatalf("Workers=%d SurfaceSDF[%d] diverged: %g vs %g", w, i, r1.sdf[i], rw.sdf[i])
			}
		}
	}
}

func TestLiquidDomainNonMultipleOf256CellsBitIdentical(t *testing.T) {
	run := func(workers int) (uint64, []float32) {
		dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
			NX:                 9,
			NY:                 11,
			NZ:                 13, // 9*11*13 = 1287 cells (not a multiple of 256)
			Size:               [3]float32{0.9, 1.1, 1.3},
			StepRate:           24,
			Substeps:           1,
			Seed:               17,
			Gravity:            [3]float32{0, -9.81, 0},
			Viscosity:          0.001,
			PICBlend:           0.08,
			ParticlesPerAxis:   2,
			PressureIterations: 60,
			Workers:            workers,
		})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		if _, err := dom.Fill(fluid3d.LiquidSource{
			Shape:       fluid3d.SourceBox,
			Center:      [3]float32{-0.1, 0.1, 0},
			HalfExtents: [3]float32{0.2, 0.25, 0.25},
		}); err != nil {
			t.Fatalf("Fill: %v", err)
		}
		for range 8 {
			dom.Step()
		}
		return dom.Hash(), dom.SurfaceSDF(nil, 0)
	}

	h1, s1 := run(1)
	for _, w := range []int{4, 8, 64} {
		hw, sw := run(w)
		if h1 != hw {
			t.Fatalf("non-256-cell hash mismatch: Workers=1 -> %#016x, Workers=%d -> %#016x", h1, w, hw)
		}
		for i := range s1 {
			if math.Float32bits(s1[i]) != math.Float32bits(sw[i]) {
				t.Fatalf("Workers=%d SDF[%d] diverged: %g vs %g", w, i, s1[i], sw[i])
			}
		}
	}
}

func TestLiquidSurfaceSDFZeroSteadyStateAllocations(t *testing.T) {
	for _, workers := range []int{1, 4} {
		dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{Resolution: 10, Size: [3]float32{1, 1, 1}, Workers: workers})
		if err != nil {
			t.Fatalf("NewLiquidDomain: %v", err)
		}
		if _, err := dom.Fill(fluid3d.LiquidSource{Shape: fluid3d.SourceSphere, HalfExtents: [3]float32{0.3, 0.3, 0.3}}); err != nil {
			t.Fatalf("Fill: %v", err)
		}
		sdf := dom.SurfaceSDF(nil, 0)
		if allocs := testing.AllocsPerRun(10, func() { sdf = dom.SurfaceSDF(sdf, 0) }); allocs != 0 {
			t.Fatalf("Workers=%d SurfaceSDF allocated %.1f times/run, want 0", workers, allocs)
		}
	}
}

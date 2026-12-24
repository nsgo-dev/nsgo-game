package fluid3d_test

import (
	"errors"
	"math"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

func damBreak(t *testing.T, cfg fluid3d.LiquidConfig) *fluid3d.LiquidDomain {
	t.Helper()
	dom, err := fluid3d.NewLiquidDomain(cfg)
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	// A water column against the -X wall filling the lower part of the box.
	n, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.35, -0.2, 0},
		HalfExtents: [3]float32{0.15, 0.3, 0.2},
	})
	if err != nil {
		t.Fatalf("Fill: %v", err)
	}
	if n == 0 || n != dom.ParticleCount() {
		t.Fatalf("Fill added %d particles, ParticleCount %d", n, dom.ParticleCount())
	}
	return dom
}

func damBreakConfig() fluid3d.LiquidConfig {
	return fluid3d.LiquidConfig{
		Resolution: 24,
		Size:       [3]float32{1, 1, 0.4},
		StepRate:   24,
		Seed:       3,
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
	}
}

func TestLiquidDamBreakConservesParticlesAndVolume(t *testing.T) {
	cfg := damBreakConfig()
	dom := damBreak(t, cfg)
	count := dom.ParticleCount()
	norm := dom.Config()
	half := [3]float32{norm.Size[0] / 2, norm.Size[1] / 2, norm.Size[2] / 2}

	var sdf []float32
	sdf = dom.SurfaceSDF(sdf, 0)
	v0 := dom.SurfaceVolume(sdf)
	if want := 0.3 * 0.6 * 0.4; !(math.Abs(v0-want)/want <= 0.1) {
		t.Fatalf("initial surface volume %.4f, want about %.4f", v0, want)
	}
	maxDev := 0.0
	var front float32
	for step := range 48 {
		dom.Step()
		if dom.ParticleCount() != count {
			t.Fatalf("step %d: particle count %d, want %d", step, dom.ParticleCount(), count)
		}
		sdf = dom.SurfaceSDF(sdf, 0)
		maxDev = max(maxDev, math.Abs(dom.SurfaceVolume(sdf)-v0)/v0)
		if step == 11 {
			for _, p := range dom.Positions() {
				front = max(front, p[0])
			}
		}
	}
	for i, p := range dom.Positions() {
		for a := range 3 {
			if !(p[a] >= -half[a] && p[a] <= half[a]) {
				t.Fatalf("particle %d at %v left the domain", i, p)
			}
		}
	}
	// The column starts at x <= -0.2 and collapses toward the +X wall within half a second.
	if !(front >= 0.3) {
		t.Fatalf("liquid front at x=%.3f after 0.5 s, want the column collapsed past 0.3", front)
	}
	// Negated so a NaN, which max propagates, fails the check instead of passing it.
	if !(maxDev <= 0.05) {
		t.Fatalf("surface volume deviated %.2f%% from %.4f m^3, want at most 5%%", maxDev*100, v0)
	}
}

func TestLiquidParticlesStayOutOfObstacles(t *testing.T) {
	cube, err := fluid3d.NewObstacleMesh(cubeMesh([3]float32{0.25, -0.3, 0}, 0.12, false))
	if err != nil {
		t.Fatalf("NewObstacleMesh: %v", err)
	}
	sphere := fluid3d.ObstacleSphere{Center: [3]float32{-0.15, -0.15, 0}, Radius: 0.15}
	box := fluid3d.ObstacleBox{Center: [3]float32{0, -0.45, 0}, HalfExtents: [3]float32{0.5, 0.05, 0.5}}
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 20,
		Size:       [3]float32{1, 1, 0.5},
		StepRate:   24,
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
		Obstacles:  []fluid3d.Obstacle{sphere, box, cube},
	})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	pour := fluid3d.LiquidSource{
		Shape:       fluid3d.SourceSphere,
		Center:      [3]float32{-0.1, 0.35, 0},
		HalfExtents: [3]float32{0.08, 0.08, 0.08},
		Velocity:    [3]float32{0.4, -1, 0},
	}
	// The initial pool overlaps the sphere, which Fill must leave empty.
	if _, err := dom.Fill(fluid3d.LiquidSource{Shape: fluid3d.SourceBox, Center: [3]float32{-0.2, -0.25, 0}, HalfExtents: [3]float32{0.25, 0.15, 0.25}}); err != nil {
		t.Fatalf("Fill: %v", err)
	}
	h := float32(1.0 / 20)
	prev := dom.ParticleCount()
	touching := 0
	for step := range 36 {
		if step < 24 {
			dom.Step(pour)
		} else {
			dom.Step()
		}
		if step < 24 && dom.ParticleCount() <= prev {
			t.Fatalf("step %d: inflow did not add particles (%d)", step, dom.ParticleCount())
		}
		prev = dom.ParticleCount()
		for i, p := range dom.Positions() {
			if d := dom.ObstacleDistance(p); !(d >= 0) {
				t.Fatalf("step %d: particle %d at %v is %.4f m inside the grid obstacle field", step, i, p, -d)
			}
			if sphere.SignedDistance(p) < h || cube.SignedDistance(p) < h {
				touching++
			}
			// The exact shapes may differ from the grid-resolved field by interpolation error only.
			for _, o := range []fluid3d.Obstacle{sphere, box, cube} {
				if d := o.SignedDistance(p); !(d >= -0.25*h) {
					t.Fatalf("step %d: particle %d at %v is %.4f m inside %T", step, i, p, -d, o)
				}
			}
		}
	}
	if touching == 0 {
		t.Fatal("no particle came within a cell of the sphere or the mesh")
	}
}

func TestLiquidDeterminism(t *testing.T) {
	run := func(procs int) (uint64, fluid3d.LiquidSnapshot, uint64) {
		prev := runtime.GOMAXPROCS(procs)
		defer runtime.GOMAXPROCS(prev)
		cfg := damBreakConfig()
		cfg.Resolution = 16
		cfg.Viscosity = 0.001
		cfg.Obstacles = []fluid3d.Obstacle{fluid3d.ObstacleSphere{Center: [3]float32{0.1, -0.4, 0}, Radius: 0.12}}
		dom := damBreak(t, cfg)
		inflow := fluid3d.LiquidSource{Shape: fluid3d.SourceBox, Center: [3]float32{0.3, 0.3, 0}, HalfExtents: [3]float32{0.05, 0.05, 0.05}, Velocity: [3]float32{-1, 0, 0}}
		for range 12 {
			dom.Step(inflow)
		}
		snap := dom.Snapshot()
		for range 12 {
			dom.Step()
		}
		return dom.Hash(), snap, dom.Hash()
	}
	h1, snap, _ := run(1)
	h8, _, _ := run(8)
	if h1 != h8 {
		t.Fatalf("hash differs by GOMAXPROCS: 0x%016x vs 0x%016x", h1, h8)
	}

	cfg := damBreakConfig()
	cfg.Resolution = 16
	cfg.Viscosity = 0.001
	cfg.Obstacles = []fluid3d.Obstacle{fluid3d.ObstacleSphere{Center: [3]float32{0.1, -0.4, 0}, Radius: 0.12}}
	dom, err := fluid3d.NewLiquidDomain(cfg)
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if !dom.Restore(snap) {
		t.Fatal("Restore rejected a snapshot")
	}
	for range 12 {
		dom.Step()
	}
	if got := dom.Hash(); got != h1 {
		t.Fatalf("replay from snapshot hash 0x%016x, want 0x%016x", got, h1)
	}
	if dom.StepCount() != 24 {
		t.Fatalf("StepCount %d, want 24", dom.StepCount())
	}
}

func TestObstacleMeshMatchesBox(t *testing.T) {
	box := fluid3d.ObstacleBox{Center: [3]float32{0.1, 0, -0.1}, HalfExtents: [3]float32{0.2, 0.2, 0.2}}
	for _, flip := range []bool{false, true} {
		mesh, err := fluid3d.NewObstacleMesh(cubeMesh(box.Center, 0.2, flip))
		if err != nil {
			t.Fatalf("NewObstacleMesh: %v", err)
		}
		for _, p := range [][3]float32{{0.1, 0, -0.1}, {0.25, 0.05, -0.1}, {0.5, 0, -0.1}, {0.4, 0.4, 0.2}, {-0.3, -0.25, 0}, {0.1, 0.19, -0.1}} {
			got, want := mesh.SignedDistance(p), box.SignedDistance(p)
			if !(math.Abs(float64(got-want)) <= 1e-5) {
				t.Fatalf("flip=%v: mesh distance at %v = %v, box %v", flip, p, got, want)
			}
		}
	}
}

func TestLiquidFillSeedsInsideSubCells(t *testing.T) {
	const res, ppa = 8, 2
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{Resolution: res, ParticlesPerAxis: ppa})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	n, err := dom.Fill(fluid3d.LiquidSource{Shape: fluid3d.SourceBox, HalfExtents: [3]float32{0.5, 0.5, 0.5}})
	if err != nil {
		t.Fatalf("Fill: %v", err)
	}
	if want := res * res * res * ppa * ppa * ppa; n != want {
		t.Fatalf("Fill seeded %d particles, want %d", n, want)
	}
	// Jitter stays within the middle half of each sub-cell on every axis.
	for i, p := range dom.Positions() {
		for a := range 3 {
			sub := float64(p[a]+0.5) * res * ppa
			frac := sub - math.Floor(sub)
			if !(frac >= 0.25-1e-4) || !(frac <= 0.75+1e-4) {
				t.Fatalf("particle %d axis %d sits at sub-cell offset %v, want within [0.25, 0.75]", i, a, frac)
			}
		}
	}
}

func TestLiquidValidation(t *testing.T) {
	bad := []fluid3d.LiquidConfig{
		{PICBlend: 1.5},
		{PICBlend: float32(math.NaN())},
		{Viscosity: -1},
		{Gravity: [3]float32{0, float32(math.Inf(-1)), 0}},
		{ParticlesPerAxis: fluid3d.MaxParticlesPerAxis + 1},
		{PressureIterations: -1},
		{MaxParticles: fluid3d.MaxLiquidParticles + 1},
		{Substeps: fluid3d.MaxSubsteps + 1},
		{Obstacles: []fluid3d.Obstacle{nil}},
		{Obstacles: []fluid3d.Obstacle{fluid3d.ObstacleFunc(func([3]float32) float32 { return float32(math.NaN()) })}},
		// A plate thinner than a cell between two node planes is invisible to the node-sampled field.
		{Resolution: 20, Obstacles: []fluid3d.Obstacle{fluid3d.ObstacleBox{Center: [3]float32{0, 0.025, 0}, HalfExtents: [3]float32{0.5, 0.01, 0.5}}}},
	}
	for i, cfg := range bad {
		if _, err := fluid3d.NewLiquidDomain(cfg); !errors.Is(err, fluid3d.ErrInvalidConfig) {
			t.Errorf("config %d: err = %v, want ErrInvalidConfig", i, err)
		}
	}
	if _, err := fluid3d.NewObstacleMesh([][3]float32{{0, 0, 0}}, []uint32{0, 0, 1}); !errors.Is(err, fluid3d.ErrInvalidConfig) {
		t.Errorf("out-of-range mesh index: err = %v", err)
	}
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{Resolution: 8, MaxParticles: 100})
	if err != nil {
		t.Fatalf("NewLiquidDomain: %v", err)
	}
	if _, err := dom.Fill(fluid3d.LiquidSource{HalfExtents: [3]float32{0, 1, 1}}); !errors.Is(err, fluid3d.ErrInvalidConfig) {
		t.Errorf("zero extent source: err = %v", err)
	}
	n, err := dom.Fill(fluid3d.LiquidSource{Shape: fluid3d.SourceBox, HalfExtents: [3]float32{1, 1, 1}})
	if err != nil || n != 100 || dom.ParticleCount() != 100 {
		t.Fatalf("Fill at cap: n=%d err=%v count=%d, want 100", n, err, dom.ParticleCount())
	}
	dom.Step(fluid3d.LiquidSource{Shape: fluid3d.SourceBox, HalfExtents: [3]float32{1, 1, 1}})
	if dom.ParticleCount() != 100 {
		t.Fatalf("inflow exceeded MaxParticles: %d", dom.ParticleCount())
	}
}

// cubeMesh returns a closed axis-aligned cube of half size hs; flip reverses every triangle.
func cubeMesh(c [3]float32, hs float32, flip bool) ([][3]float32, []uint32) {
	var pos [][3]float32
	for i := range 8 {
		p := c
		for a := range 3 {
			if i>>a&1 == 1 {
				p[a] += hs
			} else {
				p[a] -= hs
			}
		}
		pos = append(pos, p)
	}
	idx := []uint32{
		0, 2, 1, 1, 2, 3, // -Z
		4, 5, 6, 5, 7, 6, // +Z
		0, 1, 4, 1, 5, 4, // -Y
		2, 6, 3, 3, 6, 7, // +Y
		0, 4, 2, 2, 4, 6, // -X
		1, 3, 5, 3, 7, 5, // +X
	}
	if flip {
		for t := 0; t < len(idx); t += 3 {
			idx[t+1], idx[t+2] = idx[t+2], idx[t+1]
		}
	}
	return pos, idx
}

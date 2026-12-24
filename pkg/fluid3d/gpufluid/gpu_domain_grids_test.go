package gpufluid_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

// testRenderer is the part of gpu.SoftwareRenderer and gpu.HardwareRenderer the tests use.
type testRenderer interface {
	Device() *gpu.Device
	WaitIdle()
	LastError() error
}

// forEachRenderer runs fn on the software renderer and, where the host has a GPU with compute and 3D textures, on the hardware renderer.
func forEachRenderer(t *testing.T, fn func(t *testing.T, r testRenderer)) {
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

func readGrids(t *testing.T, sr testRenderer, gd *gpufluid.GPUDomain) gpufluid.Grids {
	t.Helper()
	var out gpufluid.Grids
	var readErr error
	done := false
	gd.ReadGrids(func(g gpufluid.Grids, err error) {
		out, readErr, done = g, err, true
	})
	if !done && sr != nil {
		sr.WaitIdle()
	}
	if !done {
		t.Fatal("ReadGrids did not deliver its callback")
	}
	if readErr != nil {
		t.Fatalf("ReadGrids: %v", readErr)
	}
	return out
}

func gridPattern(n int, scale, offset float32) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = offset + scale*float32((i*7)%13)/13
	}
	return out
}

func gridsByField(g gpufluid.Grids) map[gpufluid.GridField][]float32 {
	return map[gpufluid.GridField][]float32{
		gpufluid.GridDensity:     g.Density,
		gpufluid.GridTemperature: g.Temperature,
		gpufluid.GridFuel:        g.Fuel,
		gpufluid.GridFlame:       g.Flame,
		gpufluid.GridVelX:        g.VelX,
		gpufluid.GridVelY:        g.VelY,
		gpufluid.GridVelZ:        g.VelZ,
	}
}

func gridTestConfig() fluid3d.Config {
	return fluid3d.Config{
		NX:                 6,
		NY:                 7,
		NZ:                 5,
		Size:               [3]float32{1.2, 1.4, 1},
		StepRate:           24,
		Substeps:           1,
		Boundary:           fluid3d.BoundaryOpen,
		Buoyancy:           0.8,
		HeatBuoyancy:       1.5,
		Dissipation:        0.2,
		Cooling:            0.4,
		ReactionSpeed:      1.5,
		FlameSmoke:         0.8,
		FlameHeat:          1.2,
		Ignition:           0.3,
		PressureIterations: 6,
	}
}

func TestGPUDomainWriteGridReadGridsRoundTrip(t *testing.T) {
	forEachRenderer(t, testWriteGridReadGridsRoundTrip)
}

func testWriteGridReadGridsRoundTrip(t *testing.T, sr testRenderer) {
	cfg := gridTestConfig()
	n := cfg.NX * cfg.NY * cfg.NZ
	dev := sr.Device()
	gd, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{Label: "grids-roundtrip"})
	if err != nil {
		t.Fatalf("NewGPUDomain: %v", err)
	}
	defer gd.Close()
	if !gd.UsesGPU() {
		t.Fatal("expected the GPU compute path")
	}

	want := map[gpufluid.GridField][]float32{
		gpufluid.GridDensity:     gridPattern(n, 1.5, 0),
		gpufluid.GridTemperature: gridPattern(n, 2, 0.1),
		gpufluid.GridFuel:        gridPattern(n, 0.7, 0),
		gpufluid.GridFlame:       gridPattern(n, 1, 0),
		gpufluid.GridVelX:        gridPattern(n, 0.6, -0.3),
		gpufluid.GridVelY:        gridPattern(n, 0.9, -0.2),
		gpufluid.GridVelZ:        gridPattern(n, 0.4, -0.1),
	}
	enc := dev.BeginEncoder()
	for f, data := range want {
		if err := gd.WriteGrid(enc, f, data); err != nil {
			t.Fatalf("WriteGrid(%s): %v", f, err)
		}
	}
	dev.Submit(enc.Finish())
	got := gridsByField(readGrids(t, sr, gd))
	// Velocity goes onto staggered faces and comes back averaged, as on the CPU fallback, so the fallback's round trip is the reference.
	fb, err := gpufluid.NewGPUDomain(nil, nil, cfg, gpufluid.GPUDomainOptions{})
	if err != nil {
		t.Fatalf("NewGPUDomain(nil): %v", err)
	}
	for f, data := range want {
		if err := fb.WriteGrid(nil, f, data); err != nil {
			t.Fatalf("fallback WriteGrid(%s): %v", f, err)
		}
	}
	ref := gridsByField(readGrids(t, nil, fb))
	_ = fb.Close()
	for f, data := range want {
		exact := f < gpufluid.GridVelX
		for i := range data {
			if exact && got[f][i] != data[i] {
				t.Fatalf("grid %s cell %d = %v after WriteGrid, want %v", f, i, got[f][i], data[i])
			}
			if got[f][i] != ref[f][i] {
				t.Fatalf("grid %s cell %d = %v after WriteGrid, CPU fallback reads %v", f, i, got[f][i], ref[f][i])
			}
		}
	}

	enc = dev.BeginEncoder()
	for _, tc := range []struct {
		name  string
		field gpufluid.GridField
		data  []float32
	}{
		{"short", gpufluid.GridDensity, make([]float32, n-1)},
		{"nan", gpufluid.GridVelX, append(make([]float32, n-1), float32(math.NaN()))},
		{"unknown field", gpufluid.GridField(99), make([]float32, n)},
	} {
		if err := gd.WriteGrid(enc, tc.field, tc.data); !errors.Is(err, gpu.ErrInvalidDescriptor) {
			t.Fatalf("WriteGrid(%s) = %v, want ErrInvalidDescriptor", tc.name, err)
		}
	}
	_ = enc.Finish()
	if err := gd.WriteGrid(nil, gpufluid.GridDensity, make([]float32, n)); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("WriteGrid(nil encoder) = %v, want ErrInvalidDescriptor", err)
	}

	smoke := cfg
	smoke.ReactionSpeed = 0
	noFire, err := gpufluid.NewGPUDomain(nil, dev, smoke, gpufluid.GPUDomainOptions{Label: "grids-no-fire"})
	if err != nil {
		t.Fatalf("NewGPUDomain(no fire): %v", err)
	}
	enc = dev.BeginEncoder()
	if err := noFire.WriteGrid(enc, gpufluid.GridFuel, make([]float32, n)); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("WriteGrid(fuel without fire) = %v, want ErrInvalidDescriptor", err)
	}
	_ = enc.Finish()
	if g := readGrids(t, sr, noFire); g.Fuel != nil || g.Flame != nil || len(g.Density) != n {
		t.Fatalf("no-fire grids: fuel=%v flame=%v density=%d, want nil, nil, %d", g.Fuel != nil, g.Flame != nil, len(g.Density), n)
	}
	_ = noFire.Close()

	_ = gd.Close()
	var closedErr error
	gd.ReadGrids(func(_ gpufluid.Grids, err error) { closedErr = err })
	if !errors.Is(closedErr, gpu.ErrDeviceLost) {
		t.Fatalf("ReadGrids after Close = %v, want ErrDeviceLost", closedErr)
	}
	if err := gd.WriteGrid(nil, gpufluid.GridDensity, make([]float32, n)); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("WriteGrid after Close = %v, want ErrDeviceLost", err)
	}
}

// TestGPUDomainGridsCarryStateBetweenSteps reads a domain's grids after one Step and writes them into a fresh GPU domain and a fresh CPU fallback. Velocity goes back onto staggered faces from cell averages, so neither copy reproduces the original exactly, but both must take the same next Step, which checks that WriteGrid places velocity where the CPU fallback does.
func TestGPUDomainGridsCarryStateBetweenSteps(t *testing.T) {
	forEachRenderer(t, testGridsCarryStateBetweenSteps)
}

func testGridsCarryStateBetweenSteps(t *testing.T, sr testRenderer) {
	cfg := gridTestConfig()
	src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0, -0.25, 0}, [3]float32{0.5, 0.35, 0.5}, 2, 1.5, [3]float32{0.1, 0.8, 0})
	src.Fuel = 1.5
	dev := sr.Device()

	newDomain := func(label string, d *gpu.Device) *gpufluid.GPUDomain {
		t.Helper()
		gd, err := gpufluid.NewGPUDomain(nil, d, cfg, gpufluid.GPUDomainOptions{Label: label})
		if err != nil {
			t.Fatalf("NewGPUDomain(%s): %v", label, err)
		}
		t.Cleanup(func() { _ = gd.Close() })
		return gd
	}
	withEncoder := func(gd *gpufluid.GPUDomain, fn func(enc *gpu.Encoder)) {
		t.Helper()
		if !gd.UsesGPU() {
			fn(nil)
			return
		}
		enc := dev.BeginEncoder()
		fn(enc)
		dev.Submit(enc.Finish())
	}
	step := func(gd *gpufluid.GPUDomain) {
		t.Helper()
		withEncoder(gd, func(enc *gpu.Encoder) {
			if err := gd.Step(enc, src); err != nil {
				t.Fatalf("Step: %v", err)
			}
		})
	}
	orig := newDomain("grids-orig", dev)
	step(orig)
	mid := readGrids(t, sr, orig)

	restored := map[string]gpufluid.Grids{}
	for name, d := range map[string]*gpu.Device{"gpu": dev, "cpu": nil} {
		gd := newDomain("grids-"+name, d)
		withEncoder(gd, func(enc *gpu.Encoder) {
			for f, data := range gridsByField(mid) {
				if err := gd.WriteGrid(enc, f, data); err != nil {
					t.Fatalf("WriteGrid(%s): %v", f, err)
				}
			}
		})
		step(gd)
		restored[name] = readGrids(t, sr, gd)
	}
	want := gridsByField(restored["cpu"])
	for f, got := range gridsByField(restored["gpu"]) {
		d := diffGrid(got, want[f])
		if f == gpufluid.GridDensity && !(d.peak > 0.05) {
			t.Fatal("source injected no density, so the comparison proves nothing")
		}
		if !(d.maxAbs <= 1e-5*max(d.peak, 1)) {
			t.Errorf("grid %s after restoring and stepping: max |GPU - CPU fallback| = %.3g (peak %.3g)", f, d.maxAbs, d.peak)
		}
	}
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
}

func TestGPUDomainGridsCPUFallback(t *testing.T) {
	cfg := gridTestConfig()
	n := cfg.NX * cfg.NY * cfg.NZ
	fb, err := gpufluid.NewGPUDomain(nil, nil, cfg, gpufluid.GPUDomainOptions{})
	if err != nil {
		t.Fatalf("NewGPUDomain(nil): %v", err)
	}
	defer fb.Close()
	dens := gridPattern(n, 1, 0)
	if err := fb.WriteGrid(nil, gpufluid.GridDensity, dens); err != nil {
		t.Fatalf("fallback WriteGrid(density): %v", err)
	}
	// A velocity linear in x survives the face interpolation exactly at interior cells.
	velX := make([]float32, n)
	for k := range cfg.NZ {
		for j := range cfg.NY {
			for i := range cfg.NX {
				velX[i+cfg.NX*(j+cfg.NY*k)] = float32(i) * 0.25
			}
		}
	}
	if err := fb.WriteGrid(nil, gpufluid.GridVelX, velX); err != nil {
		t.Fatalf("fallback WriteGrid(velX): %v", err)
	}
	g := readGrids(t, nil, fb)
	for i := range dens {
		if g.Density[i] != dens[i] {
			t.Fatalf("fallback density cell %d = %v, want %v", i, g.Density[i], dens[i])
		}
	}
	for k := range cfg.NZ {
		for j := range cfg.NY {
			for i := 1; i < cfg.NX-1; i++ {
				c := i + cfg.NX*(j+cfg.NY*k)
				if !(math.Abs(float64(g.VelX[c]-velX[c])) <= 1e-6) {
					t.Fatalf("fallback velX cell (%d,%d,%d) = %v, want %v", i, j, k, g.VelX[c], velX[c])
				}
			}
		}
	}
	if g.Fuel == nil || g.Flame == nil {
		t.Fatal("fallback fire grids are nil with ReactionSpeed > 0")
	}
}

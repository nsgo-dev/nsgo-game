package gpufluid_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid"
	"github.com/nsgo-dev/nsgo/gpu"
)

// forEachDomainPath runs fn on the CPU fallback and on every renderer forEachRenderer offers, with a sync that submits recorded work.
func forEachDomainPath(t *testing.T, fn func(t *testing.T, sr testRenderer, submit func(func(enc *gpu.Encoder)))) {
	t.Run("fallback", func(t *testing.T) { fn(t, nil, func(rec func(*gpu.Encoder)) { rec(nil) }) })
	forEachRenderer(t, func(t *testing.T, sr testRenderer) {
		fn(t, sr, func(rec func(*gpu.Encoder)) {
			enc := sr.Device().BeginEncoder()
			rec(enc)
			sr.Device().Submit(enc.Finish())
		})
	})
}

func newFacesDomain(t *testing.T, sr testRenderer, cfg fluid3d.Config) *gpufluid.GPUDomain {
	t.Helper()
	var dev *gpu.Device
	if sr != nil {
		dev = sr.Device()
	}
	gd, err := gpufluid.NewGPUDomain(nil, dev, cfg, gpufluid.GPUDomainOptions{Label: "faces"})
	if err != nil {
		t.Fatalf("NewGPUDomain: %v", err)
	}
	t.Cleanup(func() { _ = gd.Close() })
	if gd.UsesGPU() != (sr != nil) {
		t.Fatalf("UsesGPU = %v, want %v", gd.UsesGPU(), sr != nil)
	}
	return gd
}

func readFaces(t *testing.T, sr testRenderer, gd *gpufluid.GPUDomain) gpufluid.FaceVelocities {
	t.Helper()
	var out gpufluid.FaceVelocities
	done := false
	gd.ReadFaceVelocities(func(f gpufluid.FaceVelocities, err error) {
		if err != nil {
			t.Fatalf("ReadFaceVelocities: %v", err)
		}
		out, done = f, true
	})
	if !done && sr != nil {
		sr.WaitIdle()
	}
	if !done {
		t.Fatal("ReadFaceVelocities did not deliver its callback")
	}
	return out
}

func readFields(t *testing.T, sr testRenderer, gd *gpufluid.GPUDomain, fields ...gpufluid.GridField) gpufluid.Grids {
	t.Helper()
	var out gpufluid.Grids
	done := false
	gd.ReadGridFields(func(g gpufluid.Grids, err error) {
		if err != nil {
			t.Fatalf("ReadGridFields: %v", err)
		}
		out, done = g, true
	}, fields...)
	if !done && sr != nil {
		sr.WaitIdle()
	}
	if !done {
		t.Fatal("ReadGridFields did not deliver its callback")
	}
	return out
}

// TestFaceVelocityRoundTripIsBitIdentical steps a plume, writes its own face velocities back and checks that the faces and every grid of the next step equal those of a domain left alone (#5038).
func TestFaceVelocityRoundTripIsBitIdentical(t *testing.T) {
	forEachDomainPath(t, func(t *testing.T, sr testRenderer, submit func(func(*gpu.Encoder))) {
		cfg := gridTestConfig()
		cfg.Vorticity = 0.5
		src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0, -0.2, 0}, [3]float32{0.5, 0.4, 0.5}, 2, 1.5, [3]float32{0.3, 0.8, -0.2})
		a, b := newFacesDomain(t, sr, cfg), newFacesDomain(t, sr, cfg)
		step := func() {
			submit(func(enc *gpu.Encoder) {
				for _, gd := range []*gpufluid.GPUDomain{a, b} {
					if err := gd.Step(enc, src); err != nil {
						t.Fatalf("Step: %v", err)
					}
				}
			})
		}
		step()
		step()
		before := readFaces(t, sr, a)
		if len(before.VelX) != 7*7*5 || len(before.VelY) != 6*8*5 || len(before.VelZ) != 6*7*6 || !(slices.Max(before.VelY) > 0.01) {
			t.Fatalf("faces = %d, %d, %d values, max velY %v", len(before.VelX), len(before.VelY), len(before.VelZ), slices.Max(before.VelY))
		}
		submit(func(enc *gpu.Encoder) {
			for axis, data := range map[gpufluid.GridField][]float32{gpufluid.GridVelX: before.VelX, gpufluid.GridVelY: before.VelY, gpufluid.GridVelZ: before.VelZ} {
				if err := a.WriteFaceVelocity(enc, axis, data); err != nil {
					t.Fatalf("WriteFaceVelocity(%s): %v", axis, err)
				}
			}
		})
		after := readFaces(t, sr, a)
		if !slices.Equal(before.VelX, after.VelX) || !slices.Equal(before.VelY, after.VelY) || !slices.Equal(before.VelZ, after.VelZ) {
			t.Fatal("the round trip changed face velocities")
		}
		step()
		want := gridsByField(readGrids(t, sr, b))
		for f, got := range gridsByField(readGrids(t, sr, a)) {
			if !slices.Equal(got, want[f]) {
				t.Errorf("grid %s after the next step differs from an untouched domain's", f)
			}
		}
	})
}

// TestWriteFaceVelocityReplacesOneAxis writes values the domain does not hold, one axis at a time, and checks that every face of that axis, walls included, reads back as written and the other axes keep theirs (#5038).
func TestWriteFaceVelocityReplacesOneAxis(t *testing.T) {
	forEachDomainPath(t, func(t *testing.T, sr testRenderer, submit func(func(*gpu.Encoder))) {
		gd := newFacesDomain(t, sr, gridTestConfig())
		src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{0, -0.2, 0}, [3]float32{0.5, 0.4, 0.5}, 2, 1.5, [3]float32{0.3, 0.8, -0.2})
		submit(func(enc *gpu.Encoder) {
			if err := gd.Step(enc, src); err != nil {
				t.Fatalf("Step: %v", err)
			}
		})
		want := readFaces(t, sr, gd)
		for i, axis := range []gpufluid.GridField{gpufluid.GridVelX, gpufluid.GridVelY, gpufluid.GridVelZ} {
			vel := []*[]float32{&want.VelX, &want.VelY, &want.VelZ}[i]
			data := make([]float32, len(*vel))
			for j := range data {
				data[j] = float32(i+1)*10 + float32(j)/8
				if data[j] == (*vel)[j] {
					t.Fatalf("%s face %d already holds %v", axis, j, data[j])
				}
			}
			submit(func(enc *gpu.Encoder) {
				if err := gd.WriteFaceVelocity(enc, axis, data); err != nil {
					t.Fatalf("WriteFaceVelocity(%s): %v", axis, err)
				}
			})
			*vel = data
			got := readFaces(t, sr, gd)
			if !slices.Equal(got.VelX, want.VelX) || !slices.Equal(got.VelY, want.VelY) || !slices.Equal(got.VelZ, want.VelZ) {
				t.Fatalf("faces after writing %s are not the written values beside the other axes' old ones", axis)
			}
		}
	})
}

// TestAddGridAndWriteGridMax stamps density and temperature over an existing state (#5038).
func TestAddGridAndWriteGridMax(t *testing.T) {
	forEachDomainPath(t, func(t *testing.T, sr testRenderer, submit func(func(*gpu.Encoder))) {
		cfg := gridTestConfig()
		n := cfg.NX * cfg.NY * cfg.NZ
		gd := newFacesDomain(t, sr, cfg)
		base, stamp := gridPattern(n, 1.5, 0), gridPattern(n, -1, 1)
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		submit(func(enc *gpu.Encoder) {
			must(gd.WriteGrid(enc, gpufluid.GridDensity, base))
			must(gd.WriteGrid(enc, gpufluid.GridTemperature, base))
			must(gd.WriteGrid(enc, gpufluid.GridFuel, base))
		})
		submit(func(enc *gpu.Encoder) {
			must(gd.AddGrid(enc, gpufluid.GridDensity, stamp))
			must(gd.WriteGridMax(enc, gpufluid.GridTemperature, stamp))
		})
		g := readGrids(t, sr, gd)
		for i := range n {
			if g.Density[i] != base[i]+stamp[i] || g.Temperature[i] != max(base[i], stamp[i]) || g.Fuel[i] != base[i] {
				t.Fatalf("cell %d = %v, %v, %v; base %v, stamp %v", i, g.Density[i], g.Temperature[i], g.Fuel[i], base[i], stamp[i])
			}
		}
		if err := gd.AddGrid(nil, gpufluid.GridVelX, base); !errors.Is(err, gpu.ErrInvalidDescriptor) {
			t.Errorf("AddGrid(velX) = %v, want ErrInvalidDescriptor", err)
		}
		if err := gd.WriteFaceVelocity(nil, gpufluid.GridDensity, base); !errors.Is(err, gpu.ErrInvalidDescriptor) {
			t.Errorf("WriteFaceVelocity(density) = %v, want ErrInvalidDescriptor", err)
		}
		if err := gd.WriteFaceVelocity(nil, gpufluid.GridVelX, base); !errors.Is(err, gpu.ErrInvalidDescriptor) {
			t.Errorf("WriteFaceVelocity with one value per cell = %v, want ErrInvalidDescriptor", err)
		}
	})
}

// TestReadGridFieldsReadsOnlyWhatWasAsked checks that the named grids equal ReadGrids' and the others stay nil (#5038).
func TestReadGridFieldsReadsOnlyWhatWasAsked(t *testing.T) {
	forEachDomainPath(t, func(t *testing.T, sr testRenderer, submit func(func(*gpu.Encoder))) {
		gd := newFacesDomain(t, sr, gridTestConfig())
		src := fluid3d.SourceFromLocalBounds(fluid3d.SourceSphere, [3]float32{}, [3]float32{0.6, 0.6, 0.6}, 2, 1.5, [3]float32{0.3, 0.8, -0.2})
		src.Fuel = 1
		submit(func(enc *gpu.Encoder) {
			if err := gd.Step(enc, src); err != nil {
				t.Fatal(err)
			}
		})
		all := gridsByField(readGrids(t, sr, gd))
		for _, fields := range [][]gpufluid.GridField{
			{gpufluid.GridDensity},
			{gpufluid.GridFlame, gpufluid.GridTemperature},
			{gpufluid.GridVelZ, gpufluid.GridFuel},
			{gpufluid.GridDensity, gpufluid.GridTemperature, gpufluid.GridFuel, gpufluid.GridFlame, gpufluid.GridVelX},
			{},
		} {
			for f, got := range gridsByField(readFields(t, sr, gd, fields...)) {
				if !slices.Contains(fields, f) {
					if got != nil {
						t.Errorf("%v: grid %s was read", fields, f)
					}
				} else if !slices.Equal(got, all[f]) {
					t.Errorf("%v: grid %s differs from ReadGrids", fields, f)
				}
			}
		}
		noFire := gridTestConfig()
		noFire.ReactionSpeed = 0
		var err error
		newFacesDomain(t, sr, noFire).ReadGridFields(func(_ gpufluid.Grids, e error) { err = e }, gpufluid.GridFuel)
		if !errors.Is(err, gpu.ErrInvalidDescriptor) {
			t.Errorf("ReadGridFields(fuel without fire) = %v, want ErrInvalidDescriptor", err)
		}
	})
}

// TestNoJitterMaskSourceMatchesCPU compares a mask source without jitter on both solvers with vorticity on, and checks that the jitter it leaves out would have shown (#5038).
func TestNoJitterMaskSourceMatchesCPU(t *testing.T) {
	forEachRenderer(t, func(t *testing.T, sr testRenderer) {
		cfg := gridTestConfig()
		cfg.Vorticity, cfg.Seed = 0.6, 7
		src := fluid3d.Source{Shape: fluid3d.SourceMask, Mask: sphereMask(cfg.NX, cfg.NY, cfg.NZ, [3]float32{2.5, 2, 2}, 1.6), Rate: 2, Temperature: 1.5, NoJitter: true}
		gpuG, cpuG := runGPUAndCPU(t, sr, cfg, 10, src)
		jittered := src
		jittered.NoJitter = false
		_, withJitter := runGPUAndCPU(t, sr, cfg, 10, jittered)
		got, want, other := gridsByField(gpuG), gridsByField(cpuG), gridsByField(withJitter)
		for _, f := range []gpufluid.GridField{gpufluid.GridDensity, gpufluid.GridTemperature, gpufluid.GridVelX, gpufluid.GridVelY, gpufluid.GridVelZ} {
			d := diffGrid(got[f], want[f])
			if !(d.peak > 0.01) || !(d.maxAbs <= plumeTolerance*d.peak) {
				t.Errorf("%s: max |GPU - CPU| = %.3g, CPU peak %.3g", f, d.maxAbs, d.peak)
			}
			if j := diffGrid(other[f], want[f]); !(j.maxAbs > plumeTolerance*d.peak) {
				t.Errorf("%s: jitter changes the CPU by %.3g only", f, j.maxAbs)
			}
		}
	})
}

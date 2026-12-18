package particles

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestGPUEmitter3DSpawnQueueHoldsOneRecordPerSlot steps an emitter for many lifetimes without simulating, as a game that skips an off-screen effect's Prepare would, and checks Simulate then uploads at most one spawn record per slot, so the spawn buffer never outgrows MaxParticles records and the binding limit ValidateGPUConfig3D checks.
func TestGPUEmitter3DSpawnQueueHoldsOneRecordPerSlot(t *testing.T) {
	cfg := Emitter3DConfig{
		Simulation:   SimulationGPU,
		MaxParticles: 100,
		Rate:         5000,
		LifetimeMin:  20 * time.Millisecond,
		LifetimeMax:  40 * time.Millisecond,
		Seed:         1639,
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	g, err := NewGPUEmitter3D(nil, sr.Device(), cfg, GPUEmitter3DOptions{})
	if err != nil {
		t.Fatalf("NewGPUEmitter3D: %v", err)
	}
	defer g.Close()
	for range 120 {
		g.Step(10 * time.Millisecond)
	}
	if queued := len(g.spawnBytes) / gpuSimSpawnStride; queued <= cfg.MaxParticles {
		t.Fatalf("queued %d spawn records, want more than MaxParticles so slots were reused", queued)
	}
	enc := sr.Device().BeginEncoder()
	cp := enc.BeginComputePass()
	g.compactSpawns()
	if queued := len(g.spawnBytes) / gpuSimSpawnStride; queued > cfg.MaxParticles {
		t.Fatalf("after compaction %d spawn records remain, want at most %d", queued, cfg.MaxParticles)
	}
	if err := g.Simulate(cp, math3d.Vec3{}, math3d.Vec3Forward(), math3d.Vec3Right(), math3d.Vec3Up()); err != nil {
		t.Fatalf("Simulate: %v", err)
	}
	cp.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if g.spawnCap > max(cfg.MaxParticles, gpuSimWorkgroup) {
		t.Fatalf("spawn buffer holds %d records, want at most MaxParticles", g.spawnCap)
	}
	for slot, rec := range g.pending {
		if rec != -1 {
			t.Fatalf("slot %d still names queued record %d after Simulate", slot, rec)
		}
	}
}

// TestGPUSortRefusesWorkgroupsOverTheLimit checks that the bitonic sort's padding to a power of two is held to the dispatch limit: a capacity whose own slots fit but whose padded sort does not is refused, naming maxParticles, unless the effect is additive and does not sort.
func TestGPUSortRefusesWorkgroupsOverTheLimit(t *testing.T) {
	lim := gpu.Limits{MaxStorageBufferBindingSize: 1 << 30, MaxComputeWorkgroupsPerDim: 100}
	// 100 workgroups hold 6400 slots; 5000 slots fit, but their sort pads to 8192, 128 workgroups.
	cfg := Emitter3DConfig{Simulation: SimulationGPU, MaxParticles: 5000}
	err := validateGPULimits3D(lim, cfg)
	var le *loaderr.Error
	if !errors.As(err, &le) || le.Field != "maxParticles" {
		t.Fatalf("alpha-blended 5000 slots under a 100-workgroup limit: err = %v, want a loaderr naming maxParticles", err)
	}
	if !strings.Contains(le.Fix, "4096") {
		t.Fatalf("Fix = %q, want the largest sortable capacity, 4096", le.Fix)
	}
	cfg.Blend = BlendAdditive
	if err := validateGPULimits3D(lim, cfg); err != nil {
		t.Fatalf("additive 5000 slots, which do not sort: %v", err)
	}
	cfg.Blend, cfg.MaxParticles = BlendAlpha, 4096
	if err := validateGPULimits3D(lim, cfg); err != nil {
		t.Fatalf("alpha-blended 4096 slots: %v", err)
	}

	// Over the slots' own workgroup limit, the fix must also leave room for the sort, or following it meets the sort's refusal.
	for _, tc := range []struct {
		blend ParticleBlendMode
		fix   string
	}{{BlendAlpha, "4096"}, {BlendAdditive, "6400"}} {
		cfg.Blend, cfg.MaxParticles = tc.blend, 7000
		err := validateGPULimits3D(lim, cfg)
		if !errors.As(err, &le) || le.Field != "maxParticles" || !strings.Contains(le.Fix, tc.fix) {
			t.Fatalf("blend %v, 7000 slots: err = %v, want a fix lowering maxParticles to %s", tc.blend, err, tc.fix)
		}
	}
}

// TestGPUSortStagesCoverEveryPowerOfTwo checks the padded sort size and the number of bitonic stages an emitter records for capacities on and off a power of two.
func TestGPUSortStagesCoverEveryPowerOfTwo(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	for _, tc := range []struct{ capacity, n, stages int }{
		{1, 1, 0},
		{2, 2, 1},
		{3, 4, 3},
		{64, 64, 21},
		{100, 128, 28},
	} {
		g, err := NewGPUEmitter3D(nil, sr.Device(), Emitter3DConfig{Simulation: SimulationGPU, MaxParticles: tc.capacity}, GPUEmitter3DOptions{})
		if err != nil {
			t.Fatalf("capacity %d: %v", tc.capacity, err)
		}
		if g.sortN != tc.n || len(g.sortGroups) != tc.stages || !g.Sorted() || !g.Valid() {
			t.Fatalf("capacity %d: sort size %d with %d stages (sorted %v, valid %v), want %d with %d", tc.capacity, g.sortN, len(g.sortGroups), g.Sorted(), g.Valid(), tc.n, tc.stages)
		}
		_ = g.Close()
	}
	g, err := NewGPUEmitter3D(nil, sr.Device(), Emitter3DConfig{Simulation: SimulationGPU, MaxParticles: 100, Blend: BlendAdditive}, GPUEmitter3DOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if g.Sorted() || len(g.sortGroups) != 7 || g.keys.Size() != 100*gpuSimSortPair || !g.Valid() {
		t.Fatalf("additive emitter: sorted %v, %d stages, %d-byte scan buffer (valid %v); want unsorted with 7 compaction stages and %d bytes", g.Sorted(), len(g.sortGroups), g.keys.Size(), g.Valid(), 100*gpuSimSortPair)
	}
}

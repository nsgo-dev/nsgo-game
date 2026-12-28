package particles_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/gpu"
)

func assertLoadErr(t *testing.T, err error, wantField, wantSubstr string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want *loaderr.Error naming %q", wantField)
	}
	le, ok := loaderr.As(err)
	if !ok {
		t.Fatalf("err = %T (%v), want *loaderr.Error", err, err)
	}
	if le.Field != wantField {
		t.Fatalf("loaderr.Field = %q, want %q (full error: %v)", le.Field, wantField, err)
	}
	if wantSubstr != "" && !strings.Contains(err.Error(), wantSubstr) {
		t.Fatalf("error %q does not contain %q", err.Error(), wantSubstr)
	}
}

func TestLoadLimitsReproductionSnippets(t *testing.T) {
	// Snippet 1: huge maxParticles, rate, and burst count.
	const snippet1YAML = "version: 1\nmaxParticles: 4000000000\nrate: 1e30\nbursts:\n  - time: 0s\n    count: 2000000000\n"
	const snippet1JSON = `{"version":1,"maxParticles":4000000000,"rate":1e30,"bursts":[{"time":"0s","count":2000000000}]}`
	// Snippet 2: 3D huge maxParticles, negative rate and lifetimeMin.
	const snippet2YAML = "version: 1\nmaxParticles: 4000000000\nrate: -10\nlifetimeMin: -2s\n"
	const snippet2JSON = `{"version":1,"maxParticles":4000000000,"rate":-10,"lifetimeMin":"-2s"}`
	// Snippet 3: negative maxParticles, rate, lifetimeMin, lifetimeMax.
	const snippet3YAML = "version: 1\nmaxParticles: -5\nrate: -10\nlifetimeMin: -2s\nlifetimeMax: -1s\n"
	const snippet3JSON = `{"version":1,"maxParticles":-5,"rate":-10,"lifetimeMin":"-2s","lifetimeMax":"-1s"}`

	for _, tc := range []struct {
		name      string
		decode    func([]byte) error
		data      string
		wantField string
		wantLimit string
	}{
		{"2d_yaml_snippet1", func(b []byte) error { _, err := particles.UnmarshalConfigYAML(b); return err }, snippet1YAML, "maxParticles", strconv.Itoa(particles.MaxParticlesLimit)},
		{"2d_json_snippet1", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }, snippet1JSON, "maxParticles", strconv.Itoa(particles.MaxParticlesLimit)},
		{"2d_yaml_snippet1_rate_only", func(b []byte) error { _, err := particles.UnmarshalConfigYAML(b); return err }, "version: 1\nrate: 1e30\n", "rate", strconv.Itoa(particles.MaxRateLimit)},
		{"2d_json_snippet1_rate_only", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }, `{"version":1,"rate":1e30}`, "rate", strconv.Itoa(particles.MaxRateLimit)},
		{"2d_yaml_snippet1_burst_only", func(b []byte) error { _, err := particles.UnmarshalConfigYAML(b); return err }, "version: 1\nbursts:\n  - time: 0s\n    count: 2000000000\n", "bursts[0].count", strconv.Itoa(particles.MaxParticlesLimit)},
		{"2d_json_snippet1_burst_only", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }, `{"version":1,"bursts":[{"time":"0s","count":2000000000}]}`, "bursts[0].count", strconv.Itoa(particles.MaxParticlesLimit)},
		{"2d_yaml_snippet3", func(b []byte) error { _, err := particles.UnmarshalConfigYAML(b); return err }, snippet3YAML, "maxParticles", "negative"},
		{"2d_json_snippet3", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }, snippet3JSON, "maxParticles", "negative"},
		{"2d_yaml_snippet3_lifetime_only", func(b []byte) error { _, err := particles.UnmarshalConfigYAML(b); return err }, "version: 1\nlifetimeMin: -2s\n", "lifetimeMin", "negative"},
		{"2d_json_snippet3_lifetime_only", func(b []byte) error { _, err := particles.UnmarshalConfigJSON(b); return err }, `{"version":1,"lifetimeMin":"-2s"}`, "lifetimeMin", "negative"},
		{"3d_yaml_snippet2", func(b []byte) error { _, err := particles.UnmarshalConfig3DYAML(b); return err }, snippet2YAML, "maxParticles", strconv.Itoa(particles.MaxParticlesLimit)},
		{"3d_json_snippet2", func(b []byte) error { _, err := particles.UnmarshalConfig3DJSON(b); return err }, snippet2JSON, "maxParticles", strconv.Itoa(particles.MaxParticlesLimit)},
		{"3d_yaml_snippet2_rate_only", func(b []byte) error { _, err := particles.UnmarshalConfig3DYAML(b); return err }, "version: 1\nrate: -10\n", "rate", "negative"},
		{"3d_json_snippet2_rate_only", func(b []byte) error { _, err := particles.UnmarshalConfig3DJSON(b); return err }, `{"version":1,"rate":-10}`, "rate", "negative"},
		{"3d_yaml_snippet2_lifetime_only", func(b []byte) error { _, err := particles.UnmarshalConfig3DYAML(b); return err }, "version: 1\nlifetimeMin: -2s\n", "lifetimeMin", "negative"},
		{"3d_json_snippet2_lifetime_only", func(b []byte) error { _, err := particles.UnmarshalConfig3DJSON(b); return err }, `{"version":1,"lifetimeMin":"-2s"}`, "lifetimeMin", "negative"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.decode([]byte(tc.data))
			assertLoadErr(t, err, tc.wantField, tc.wantLimit)
		})
	}
}

func TestLoadLimitsEveryBoundedField2DAnd3D(t *testing.T) {
	limP := strconv.Itoa(particles.MaxParticlesLimit)
	limGPU := strconv.Itoa(particles.MaxGPUParticlesLimit)
	limRate := strconv.Itoa(particles.MaxRateLimit)
	limTrail := strconv.Itoa(particles.MaxTrailPointsLimit)

	// 2D refusal cases across both YAML (canonical fast-path eligible and slow-path) and JSON.
	cases2D := []struct {
		name      string
		yaml      string
		json      string
		wantField string
		wantMsg   string
	}{
		{"neg_maxParticles", "version: 1\nmaxParticles: -1\n", `{"version":1,"maxParticles":-1}`, "maxParticles", "negative"},
		{"over_maxParticles", fmt.Sprintf("version: 1\nmaxParticles: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"maxParticles":%d}`, particles.MaxParticlesLimit+1), "maxParticles", limP},
		{"neg_rate", "version: 1\nrate: -0.5\n", `{"version":1,"rate":-0.5}`, "rate", "negative"},
		{"over_rate", fmt.Sprintf("version: 1\nrate: %d\n", particles.MaxRateLimit+1), fmt.Sprintf(`{"version":1,"rate":%d}`, particles.MaxRateLimit+1), "rate", limRate},
		{"neg_lifetimeMin", "version: 1\nlifetimeMin: -1ms\n", `{"version":1,"lifetimeMin":"-1ms"}`, "lifetimeMin", "negative"},
		{"neg_lifetimeMax", "version: 1\nlifetimeMax: -1ms\n", `{"version":1,"lifetimeMax":"-1ms"}`, "lifetimeMax", "negative"},
		{"over_burst_count", fmt.Sprintf("version: 1\nbursts:\n  - time: 0s\n    count: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"bursts":[{"time":"0s","count":%d}]}`, particles.MaxParticlesLimit+1), "bursts[0].count", limP},
		{"over_burst_countMax", fmt.Sprintf("version: 1\nbursts:\n  - time: 0s\n    count: 1\n    countMax: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"bursts":[{"time":"0s","count":1,"countMax":%d}]}`, particles.MaxParticlesLimit+1), "bursts[0].countMax", limP},
		{"neg_trail_maxPoints", "version: 1\ntrail:\n  maxPoints: -1\n", `{"version":1,"trail":{"maxPoints":-1}}`, "trail.maxPoints", "negative"},
		{"over_trail_maxPoints", fmt.Sprintf("version: 1\ntrail:\n  maxPoints: %d\n", particles.MaxTrailPointsLimit+1), fmt.Sprintf(`{"version":1,"trail":{"maxPoints":%d}}`, particles.MaxTrailPointsLimit+1), "trail.maxPoints", limTrail},
		{"neg_sub_burstCount", "version: 1\nsubEmitters:\n  - trigger: death\n    burstCount: -1\n", `{"version":1,"subEmitters":[{"trigger":"death","burstCount":-1}]}`, "subEmitters[0].burstCount", "negative"},
		{"over_sub_burstCount", fmt.Sprintf("version: 1\nsubEmitters:\n  - trigger: death\n    burstCount: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"subEmitters":[{"trigger":"death","burstCount":%d}]}`, particles.MaxParticlesLimit+1), "subEmitters[0].burstCount", limP},
		{"nested_sub_over_maxParticles", fmt.Sprintf("version: 1\nsubEmitters:\n  - trigger: death\n    config:\n      maxParticles: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"subEmitters":[{"trigger":"death","config":{"maxParticles":%d}}]}`, particles.MaxParticlesLimit+1), "subEmitters[0].config.maxParticles", limP},
	}
	for _, tc := range cases2D {
		t.Run("2d/"+tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
			assertLoadErr(t, err, tc.wantField, tc.wantMsg)
			// Slow YAML path (forces yaml.v3 via blend: additive).
			_, err = particles.UnmarshalConfigYAML([]byte(tc.yaml + "blend: additive\n"))
			assertLoadErr(t, err, tc.wantField, tc.wantMsg)
			// JSON path.
			_, err = particles.UnmarshalConfigJSON([]byte(tc.json))
			assertLoadErr(t, err, tc.wantField, tc.wantMsg)
		})
	}

	// Exact ceilings are accepted in 2D.
	exact2D := particles.Config{
		MaxParticles: particles.MaxParticlesLimit,
		Rate:         particles.MaxRateLimit,
		Bursts:       []particles.Burst{{Count: particles.MaxParticlesLimit, CountMax: particles.MaxParticlesLimit}},
		Trail:        &particles.TrailConfig{MaxPoints: particles.MaxTrailPointsLimit},
		SubEmitters:  []particles.SubEmitterRule{{Trigger: particles.TriggerOnDeath, BurstCount: particles.MaxParticlesLimit}},
	}
	if data, err := particles.MarshalConfigYAML(exact2D); err != nil {
		t.Fatalf("MarshalConfigYAML at exact ceilings: %v", err)
	} else if _, err := particles.UnmarshalConfigYAML(data); err != nil {
		t.Fatalf("UnmarshalConfigYAML at exact ceilings: %v", err)
	}
	if data, err := particles.MarshalConfigJSON(exact2D); err != nil {
		t.Fatalf("MarshalConfigJSON at exact ceilings: %v", err)
	} else if _, err := particles.UnmarshalConfigJSON(data); err != nil {
		t.Fatalf("UnmarshalConfigJSON at exact ceilings: %v", err)
	}

	// MarshalConfigYAML / MarshalConfigJSON refuse out-of-range configs.
	if _, err := particles.MarshalConfigYAML(particles.Config{MaxParticles: particles.MaxParticlesLimit + 1}); err == nil {
		t.Fatal("MarshalConfigYAML accepted MaxParticles over limit")
	}
	if _, err := particles.MarshalConfigYAML(particles.Config{Rate: -1}); err == nil {
		t.Fatal("MarshalConfigYAML accepted negative Rate")
	}

	// 3D refusal cases across YAML and JSON.
	cases3D := []struct {
		name      string
		yaml      string
		json      string
		wantField string
		wantMsg   string
	}{
		{"cpu_over_maxParticles", fmt.Sprintf("version: 1\nmaxParticles: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"maxParticles":%d}`, particles.MaxParticlesLimit+1), "maxParticles", limP},
		{"gpu_over_maxParticles", fmt.Sprintf("version: 1\nsimulation: gpu\nmaxParticles: %d\n", particles.MaxGPUParticlesLimit+1), fmt.Sprintf(`{"version":1,"simulation":"gpu","maxParticles":%d}`, particles.MaxGPUParticlesLimit+1), "maxParticles", limGPU},
		{"gpu_over_fallback", fmt.Sprintf("version: 1\nsimulation: gpu\nfallbackMaxParticles: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"simulation":"gpu","fallbackMaxParticles":%d}`, particles.MaxParticlesLimit+1), "fallbackMaxParticles", limP},
		{"over_maxTotalParticles", fmt.Sprintf("version: 1\nmaxTotalParticles: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"maxTotalParticles":%d}`, particles.MaxParticlesLimit+1), "maxTotalParticles", limP},
		{"neg_rate", "version: 1\nrate: -1\n", `{"version":1,"rate":-1}`, "rate", "negative"},
		{"over_rate", fmt.Sprintf("version: 1\nrate: %d\n", particles.MaxRateLimit+1), fmt.Sprintf(`{"version":1,"rate":%d}`, particles.MaxRateLimit+1), "rate", limRate},
		{"neg_lifetimeMin", "version: 1\nlifetimeMin: -10ms\n", `{"version":1,"lifetimeMin":"-10ms"}`, "lifetimeMin", "negative"},
		{"neg_lifetimeMax", "version: 1\nlifetimeMax: -10ms\n", `{"version":1,"lifetimeMax":"-10ms"}`, "lifetimeMax", "negative"},
		{"over_trail_maxPoints", fmt.Sprintf("version: 1\ntrail:\n  maxPoints: %d\n", particles.MaxTrailPointsLimit+1), fmt.Sprintf(`{"version":1,"trail":{"maxPoints":%d}}`, particles.MaxTrailPointsLimit+1), "trail.maxPoints", limTrail},
		{"over_sub_amount", fmt.Sprintf("version: 1\nsubEmitters:\n  - mode: atEnd\n    amount: %d\n", particles.MaxParticlesLimit+1), fmt.Sprintf(`{"version":1,"subEmitters":[{"mode":"atEnd","amount":%d}]}`, particles.MaxParticlesLimit+1), "subEmitters[0].amount", limP},
		{"over_sub_frequency", fmt.Sprintf("version: 1\nsubEmitters:\n  - mode: constant\n    frequency: %d\n", particles.MaxRateLimit+1), fmt.Sprintf(`{"version":1,"subEmitters":[{"mode":"constant","frequency":%d}]}`, particles.MaxRateLimit+1), "subEmitters[0].frequency", limRate},
	}
	for _, tc := range cases3D {
		t.Run("3d/"+tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte(tc.yaml))
			assertLoadErr(t, err, tc.wantField, tc.wantMsg)
			_, err = particles.UnmarshalConfig3DJSON([]byte(tc.json))
			assertLoadErr(t, err, tc.wantField, tc.wantMsg)
		})
	}

	// Exact GPU ceiling is accepted in 3D when simulation: gpu.
	exactGPU := particles.Emitter3DConfig{
		Simulation:           particles.SimulationGPU,
		MaxParticles:         particles.MaxGPUParticlesLimit,
		FallbackMaxParticles: particles.MaxParticlesLimit,
		Rate:                 particles.MaxRateLimit,
	}
	if data, err := particles.MarshalConfig3DYAML(exactGPU); err != nil {
		t.Fatalf("MarshalConfig3DYAML at GPU ceiling: %v", err)
	} else if _, err := particles.UnmarshalConfig3DYAML(data); err != nil {
		t.Fatalf("UnmarshalConfig3DYAML at GPU ceiling: %v", err)
	}

	// Effect YAML refuses over-limit inline configs and parameter defaults, and runtime SetParam clamps to ceilings.
	badEff := fmt.Sprintf("version: 1\nemitters:\n  - config:\n      maxParticles: {param: cap}\nparams:\n  cap:\n    type: int\n    int: %d\n", particles.MaxParticlesLimit+1)
	if _, err := particles.UnmarshalEffectYAML([]byte(badEff)); err == nil {
		t.Fatal("UnmarshalEffectYAML accepted bound param default above MaxParticlesLimit")
	}

	boundEffYAML := "version: 1\nemitters:\n  - config:\n      rate: {param: r}\n      maxParticles: {param: cap}\nparams:\n  r:\n    type: float\n    float: 10\n  cap:\n    type: int\n    int: 64\n"
	eff, err := particles.UnmarshalEffectYAML([]byte(boundEffYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML valid: %v", err)
	}
	if err := eff.SetParam("r", float64(particles.MaxRateLimit*5)); err != nil {
		t.Fatalf("SetParam(r): %v", err)
	}
	if err := eff.SetParam("cap", particles.MaxParticlesLimit*5); err != nil {
		t.Fatalf("SetParam(cap): %v", err)
	}
	player, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	player.Play(0, 0)
	player.Update(16 * time.Millisecond)
	em := player.Emitters()[0]
	if em.Rate != particles.MaxRateLimit {
		t.Fatalf("clamped bound Rate = %g, want %d", em.Rate, particles.MaxRateLimit)
	}
	if em.MaxParticles != particles.MaxParticlesLimit {
		t.Fatalf("clamped bound MaxParticles = %d, want %d", em.MaxParticles, particles.MaxParticlesLimit)
	}
}

func TestLoadLimitsZeroDefaultsPreserved(t *testing.T) {
	cfg2D, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: 0\n"))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML(maxParticles: 0): %v", err)
	}
	if cfg2D.MaxParticles != 0 || cfg2D.Rate != 0 {
		t.Fatalf("2D cfg = (%d, %g), want (0, 0)", cfg2D.MaxParticles, cfg2D.Rate)
	}
	e2 := particles.NewEmitter(cfg2D)
	e2.Update(time.Second)
	if e2.Count() != 0 {
		t.Fatalf("2D omitted rate emitted %d particles, want 0", e2.Count())
	}
	e2.Burst(500)
	if e2.Count() != 256 {
		t.Fatalf("2D maxParticles: 0 Burst(500) count = %d, want 256", e2.Count())
	}

	cfg3D, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nmaxParticles: 0\n"))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML(maxParticles: 0): %v", err)
	}
	if cfg3D.MaxParticles != 0 || cfg3D.Rate != 0 {
		t.Fatalf("3D cfg = (%d, %g), want (0, 0)", cfg3D.MaxParticles, cfg3D.Rate)
	}
	e3 := particles.NewEmitter3D(cfg3D)
	e3.Step(time.Second)
	if e3.Count() != 0 {
		t.Fatalf("3D omitted rate emitted %d particles, want 0", e3.Count())
	}
	e3.Burst(500)
	if e3.Count() != 256 {
		t.Fatalf("3D maxParticles: 0 Burst(500) count = %d, want 256", e3.Count())
	}
}

func measureAllocBytes(fn func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	if after.TotalAlloc < before.TotalAlloc {
		return 0
	}
	return after.TotalAlloc - before.TotalAlloc
}

func TestGeometricGrowthBurst1Under1MiBAndFillsToCap(t *testing.T) {
	const oneMiB = 1 << 20

	// 2D Emitter at MaxParticlesLimit.
	cfg2D, err := particles.UnmarshalConfigYAML([]byte(fmt.Sprintf("version: 1\nmaxParticles: %d\nlifetimeMin: 10s\nlifetimeMax: 10s\n", particles.MaxParticlesLimit)))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	e2 := &particles.Emitter{}
	e2.ReloadConfig(cfg2D)
	alloc2D := measureAllocBytes(func() {
		e2.Burst(1)
	})
	if e2.Count() != 1 {
		t.Fatalf("2D Count after Burst(1) = %d, want 1", e2.Count())
	}
	if alloc2D >= oneMiB {
		t.Fatalf("2D Burst(1) at MaxParticlesLimit allocated %d bytes, want < %d", alloc2D, oneMiB)
	}
	// Filling the emitter in batches reaches the exact cap cleanly.
	for e2.Count() < particles.MaxParticlesLimit {
		e2.Burst(10_000)
	}
	if e2.Count() != particles.MaxParticlesLimit {
		t.Fatalf("2D filled Count = %d, want %d", e2.Count(), particles.MaxParticlesLimit)
	}
	// OverflowDrop refuses extra spawns once full.
	e2.Burst(100)
	if e2.Count() != particles.MaxParticlesLimit {
		t.Fatalf("2D Count past cap = %d, want %d", e2.Count(), particles.MaxParticlesLimit)
	}

	// 3D CPU Emitter3D at MaxParticlesLimit.
	cfg3D, err := particles.UnmarshalConfig3DYAML([]byte(fmt.Sprintf("version: 1\nmaxParticles: %d\nlifetimeMin: 10s\nlifetimeMax: 10s\n", particles.MaxParticlesLimit)))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	e3 := particles.NewEmitter3D(cfg3D)
	alloc3D := measureAllocBytes(func() {
		e3.Burst(1)
	})
	if e3.Count() != 1 {
		t.Fatalf("3D Count after Burst(1) = %d, want 1", e3.Count())
	}
	if alloc3D >= oneMiB {
		t.Fatalf("3D Burst(1) at MaxParticlesLimit allocated %d bytes, want < %d", alloc3D, oneMiB)
	}
	for e3.Count() < particles.MaxParticlesLimit {
		e3.Burst(10_000)
	}
	if e3.Count() != particles.MaxParticlesLimit {
		t.Fatalf("3D filled Count = %d, want %d", e3.Count(), particles.MaxParticlesLimit)
	}
	e3.Burst(100)
	if e3.Count() != particles.MaxParticlesLimit {
		t.Fatalf("3D Count past cap = %d, want %d", e3.Count(), particles.MaxParticlesLimit)
	}
}

func TestShippedParticleFilesRoundTripByteIdentical(t *testing.T) {
	root := filepath.Join("..", "..")
	var files2D, files3D []string

	for _, dir := range []string{"examples", "template", filepath.Join("internal", "gamecli", "_templates")} {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := strings.ToLower(d.Name())
			switch {
			case strings.HasSuffix(name, ".particles3d.yaml"), strings.HasSuffix(name, ".particles3d.yml"):
				files3D = append(files3D, p)
			case strings.HasSuffix(name, ".particles.yaml"), strings.HasSuffix(name, ".particles.yml"):
				files2D = append(files2D, p)
			case name == "explosion.yaml" && strings.Contains(filepath.ToSlash(p), "shmup2d"):
				files2D = append(files2D, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}

	if len(files2D) == 0 || len(files3D) == 0 {
		t.Fatalf("found %d 2D and %d 3D shipped particle files, expected at least one of each", len(files2D), len(files3D))
	}

	for _, p := range files2D {
		t.Run("2d/"+filepath.Base(p), func(t *testing.T) {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := particles.UnmarshalConfigYAML(raw)
			if err != nil {
				t.Fatalf("UnmarshalConfigYAML(%s): %v", p, err)
			}
			out, err := particles.MarshalConfigYAML(cfg)
			if err != nil {
				t.Fatalf("MarshalConfigYAML(%s): %v", p, err)
			}
			if !bytes.Equal(raw, out) {
				t.Fatalf("%s did not round-trip byte-identically\ngot:\n%s\nwant:\n%s", p, out, raw)
			}
		})
	}
	for _, p := range files3D {
		t.Run("3d/"+filepath.Base(p), func(t *testing.T) {
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := particles.UnmarshalConfig3DYAML(raw)
			if err != nil {
				t.Fatalf("UnmarshalConfig3DYAML(%s): %v", p, err)
			}
			out, err := particles.MarshalConfig3DYAML(cfg)
			if err != nil {
				t.Fatalf("MarshalConfig3DYAML(%s): %v", p, err)
			}
			if !bytes.Equal(raw, out) {
				t.Fatalf("%s did not round-trip byte-identically\ngot:\n%s\nwant:\n%s", p, out, raw)
			}
		})
	}
}

func TestParticleSchemasCarryBounds(t *testing.T) {
	checkBounds := func(t *testing.T, schemaFile string, props map[string]map[string]float64) {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "public", "schemas", schemaFile))
		if err != nil {
			t.Fatalf("read %s: %v", schemaFile, err)
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %s: %v", schemaFile, err)
		}
		topProps, _ := doc["properties"].(map[string]any)
		defs, _ := doc["definitions"].(map[string]any)
		for defName, fields := range props {
			var bag map[string]any
			if defName == "" {
				bag = topProps
			} else {
				defObj, ok := defs[defName].(map[string]any)
				if !ok {
					t.Fatalf("%s missing definitions.%s", schemaFile, defName)
				}
				bag, _ = defObj["properties"].(map[string]any)
			}
			for field, wantMax := range fields {
				p, ok := bag[field].(map[string]any)
				if !ok {
					t.Fatalf("%s (%s) missing property %q", schemaFile, defName, field)
				}
				minVal, okMin := p["minimum"].(float64)
				maxVal, okMax := p["maximum"].(float64)
				if !okMin || minVal != 0 {
					t.Fatalf("%s %s.%s minimum = %v (%v), want 0", schemaFile, defName, field, minVal, okMin)
				}
				if !okMax || maxVal != wantMax {
					t.Fatalf("%s %s.%s maximum = %v (%v), want %v", schemaFile, defName, field, maxVal, okMax, wantMax)
				}
			}
		}
	}

	checkBounds(t, "particles.v1.json", map[string]map[string]float64{
		"": {
			"rate":         particles.MaxRateLimit,
			"maxParticles": particles.MaxParticlesLimit,
		},
		"BurstDoc": {
			"count":    particles.MaxParticlesLimit,
			"countMax": particles.MaxParticlesLimit,
		},
		"TrailDoc": {
			"maxPoints": particles.MaxTrailPointsLimit,
		},
		"SubEmitterDoc": {
			"burstCount": particles.MaxParticlesLimit,
		},
	})
	checkBounds(t, "particles3d.v1.json", map[string]map[string]float64{
		"": {
			"rate":                 particles.MaxRateLimit,
			"maxParticles":         particles.MaxGPUParticlesLimit,
			"fallbackMaxParticles": particles.MaxParticlesLimit,
			"maxTotalParticles":    particles.MaxParticlesLimit,
		},
		"Trail3DDoc": {
			"maxPoints": particles.MaxTrailPointsLimit,
		},
		"SubEmitter3DDoc": {
			"amount":    particles.MaxParticlesLimit,
			"frequency": particles.MaxRateLimit,
		},
	})
}

func TestNested3DSubEmitterLimits(t *testing.T) {
	cases := []struct {
		name      string
		yamlBody  string
		wantField string
		wantSub   string
	}{
		{
			name:      "child_maxParticles_over",
			yamlBody:  "version: 1\nsubEmitters:\n  - mode: atEnd\n    amount: 4\n    config:\n      maxParticles: 4000000000\n",
			wantField: "subEmitters[0].config.maxParticles",
			wantSub:   strconv.Itoa(particles.MaxParticlesLimit),
		},
		{
			name:      "child_rate_negative",
			yamlBody:  "version: 1\nsubEmitters:\n  - mode: atEnd\n    amount: 4\n    config:\n      rate: -5\n",
			wantField: "subEmitters[0].config.rate",
			wantSub:   "negative",
		},
		{
			name:      "child_lifetimeMin_negative",
			yamlBody:  "version: 1\nsubEmitters:\n  - mode: atEnd\n    amount: 4\n    config:\n      lifetimeMin: -250ms\n",
			wantField: "subEmitters[0].config.lifetimeMin",
			wantSub:   "negative",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfig3DYAML([]byte(tc.yamlBody))
			assertLoadErr(t, err, tc.wantField, tc.wantSub)
		})
	}
}

func TestInt64OverflowLiteralsRefused(t *testing.T) {
	const big = "99999999999999999999"
	if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: " + big + "\n")); err == nil {
		t.Fatal("2D YAML accepted int64-overflowing maxParticles")
	} else if _, ok := loaderr.As(err); !ok {
		t.Fatalf("2D YAML overflow err = %T (%v), want *loaderr.Error", err, err)
	}
	if _, err := particles.UnmarshalConfigJSON([]byte(`{"version":1,"maxParticles":` + big + `}`)); err == nil {
		t.Fatal("2D JSON accepted int64-overflowing maxParticles")
	} else if _, ok := loaderr.As(err); !ok {
		t.Fatalf("2D JSON overflow err = %T (%v), want *loaderr.Error", err, err)
	}
	if _, err := particles.UnmarshalConfig3DYAML([]byte("version: 1\nmaxParticles: " + big + "\n")); err == nil {
		t.Fatal("3D YAML accepted int64-overflowing maxParticles")
	} else if _, ok := loaderr.As(err); !ok {
		t.Fatalf("3D YAML overflow err = %T (%v), want *loaderr.Error", err, err)
	}
	if _, err := particles.UnmarshalConfig3DJSON([]byte(`{"version":1,"maxParticles":` + big + `}`)); err == nil {
		t.Fatal("3D JSON accepted int64-overflowing maxParticles")
	} else if _, ok := loaderr.As(err); !ok {
		t.Fatalf("3D JSON overflow err = %T (%v), want *loaderr.Error", err, err)
	}
}

func TestGeometricGrowthBurst1Under1MiBWithFeaturesEnabled(t *testing.T) {
	const oneMiB = 1 << 20

	// 2D with Trail, OverflowKillOldest, Collision, and SubEmitters enabled.
	e2 := &particles.Emitter{}
	e2.ReloadConfig(particles.Config{
		MaxParticles: particles.MaxParticlesLimit,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Trail:        &particles.TrailConfig{MaxPoints: 16, Lifetime: 0.5, Width: 2},
		Collision:    particles.CollisionConfig{Enabled: true, Mode: particles.CollideBounce, Bounce: 0.5},
		SubEmitters: []particles.SubEmitterRule{{
			Trigger:    particles.TriggerOnBirth,
			BurstCount: 1,
			Config: particles.Config{
				MaxParticles: particles.MaxParticlesLimit,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
			},
		}},
	})
	alloc2D := measureAllocBytes(func() {
		e2.Burst(1)
	})
	if e2.Count() != 1 {
		t.Fatalf("2D feature-rich Count = %d, want 1", e2.Count())
	}
	if alloc2D >= oneMiB {
		t.Fatalf("2D feature-rich Burst(1) allocated %d bytes, want < %d", alloc2D, oneMiB)
	}

	// 3D with Trail, OverflowKillOldest, Colliders, and constant SubEmitters enabled.
	e3 := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: particles.MaxParticlesLimit,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
		Trail:        &particles.Trail3DConfig{MaxPoints: 16, Lifetime: 500 * time.Millisecond, Width: 0.1},
		Colliders: []particles.Collider3D{{
			Kind:   particles.Collider3DPlane,
			Normal: math3d.Vec3{Y: 1},
			Bounce: 0.5,
		}},
		SubEmitters: []particles.SubEmitterRule3D{{
			Mode:      particles.SubEmitterConstant,
			Amount:    1,
			Frequency: 10,
			Config: particles.Emitter3DConfig{
				MaxParticles: particles.MaxParticlesLimit,
				LifetimeMin:  time.Second,
				LifetimeMax:  time.Second,
			},
		}},
	})
	alloc3D := measureAllocBytes(func() {
		e3.Burst(1)
	})
	if e3.Count() != 1 {
		t.Fatalf("3D feature-rich Count = %d, want 1", e3.Count())
	}
	if alloc3D >= oneMiB {
		t.Fatalf("3D feature-rich Burst(1) allocated %d bytes, want < %d", alloc3D, oneMiB)
	}
}

func TestOverflowKillOldestGrowthFromInitialCap(t *testing.T) {
	// 2D: start below cap (cap 64), burst 500 with OverflowKillOldest and cap 1000, then overflow past cap.
	e2 := &particles.Emitter{}
	e2.ReloadConfig(particles.Config{
		MaxParticles: 1000,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
	})
	e2.Burst(500)
	if e2.Count() != 500 {
		t.Fatalf("2D KillOldest Burst(500) count = %d, want 500", e2.Count())
	}
	e2.Burst(700)
	if e2.Count() != 1000 {
		t.Fatalf("2D KillOldest Burst(+700) count = %d, want 1000", e2.Count())
	}

	// 3D: same growth and eviction behavior.
	e3 := particles.NewEmitter3D(particles.Emitter3DConfig{
		MaxParticles: 1000,
		Overflow:     particles.OverflowKillOldest,
		LifetimeMin:  10 * time.Second,
		LifetimeMax:  10 * time.Second,
	})
	e3.Burst(500)
	if e3.Count() != 500 {
		t.Fatalf("3D KillOldest Burst(500) count = %d, want 500", e3.Count())
	}
	e3.Burst(700)
	if e3.Count() != 1000 {
		t.Fatalf("3D KillOldest Burst(+700) count = %d, want 1000", e3.Count())
	}
}

func TestEffectBinding3DClampingCPUvsGPU(t *testing.T) {
	const effectYAML = `version: 1
params:
  cap:
    type: int
    int: 100
  fb:
    type: int
    int: 100
emitters3d:
  - config:
      simulation: gpu
      maxParticles: {param: cap, scale: 10}
      fallbackMaxParticles: {param: fb, scale: 10}
  - config:
      simulation: cpu
      maxParticles: {param: cap, scale: 10}
`
	eff, err := particles.UnmarshalEffectYAML([]byte(effectYAML))
	if err != nil {
		t.Fatalf("UnmarshalEffectYAML: %v", err)
	}
	player, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatalf("NewEffectPlayer: %v", err)
	}
	if err := eff.SetParam("cap", 500_000); err != nil {
		t.Fatalf("SetParam(cap): %v", err)
	}
	if err := eff.SetParam("fb", 500_000); err != nil {
		t.Fatalf("SetParam(fb): %v", err)
	}
	player.Play(0, 0)
	player.Update(time.Millisecond)
	ems := player.Emitters3D()
	if len(ems) != 2 {
		t.Fatalf("got %d 3D emitters, want 2", len(ems))
	}
	// An effect simulates on the CPU, so the gpu definition runs at its bound fallbackMaxParticles (CPUConfig3D), not at the bound maxParticles of up to MaxGPUParticlesLimit.
	if got := ems[0].MaxParticles; got != particles.MaxParticlesLimit {
		t.Fatalf("GPU emitter bound maxParticles = %d, want its bound fallback %d", got, particles.MaxParticlesLimit)
	}
	if got := ems[0].FallbackMaxParticles; got != particles.MaxParticlesLimit {
		t.Fatalf("GPU emitter bound fallbackMaxParticles = %d, want %d", got, particles.MaxParticlesLimit)
	}
	if got := ems[1].MaxParticles; got != particles.MaxParticlesLimit {
		t.Fatalf("CPU emitter bound maxParticles = %d, want %d", got, particles.MaxParticlesLimit)
	}
}

func TestNewSimulatedEmitter3DCPUFallbackClampsMaxParticles(t *testing.T) {
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{}})
	t.Cleanup(sr.Close)

	sim, err := particles.NewSimulatedEmitter3D(nil, sr.Device(), particles.Emitter3DConfig{
		Simulation:   particles.SimulationGPU,
		MaxParticles: 500_000, // No FallbackMaxParticles set.
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
	}, particles.SimulatedEmitter3DOptions{Label: "fallback-clamp"})
	if err != nil {
		t.Fatalf("NewSimulatedEmitter3D: %v", err)
	}
	t.Cleanup(func() { _ = sim.Close() })

	if sim.OnGPU() {
		t.Fatal("expected CPU fallback on device without compute")
	}
	if got := sim.Config().MaxParticles; got != particles.MaxParticlesLimit {
		t.Fatalf("fallback MaxParticles = %d, want %d", got, particles.MaxParticlesLimit)
	}
}

func TestMarshal2DNestedSubEmitterFieldPath(t *testing.T) {
	// Fast YAML path (default blend/overflow).
	fastCfg := particles.Config{
		SubEmitters: []particles.SubEmitterRule{{
			Trigger:    particles.TriggerOnDeath,
			BurstCount: 2,
			Config:     particles.Config{MaxParticles: particles.MaxParticlesLimit + 1},
		}},
	}
	_, err := particles.MarshalConfigYAML(fastCfg)
	assertLoadErr(t, err, "subEmitters[0].config.maxParticles", strconv.Itoa(particles.MaxParticlesLimit))

	// Slow YAML path (triggers configToDoc via OverflowKillOldest).
	slowCfg := fastCfg
	slowCfg.Overflow = particles.OverflowKillOldest
	_, err = particles.MarshalConfigYAML(slowCfg)
	assertLoadErr(t, err, "subEmitters[0].config.maxParticles", strconv.Itoa(particles.MaxParticlesLimit))

	// JSON path (configToDoc).
	_, err = particles.MarshalConfigJSON(fastCfg)
	assertLoadErr(t, err, "subEmitters[0].config.maxParticles", strconv.Itoa(particles.MaxParticlesLimit))
}

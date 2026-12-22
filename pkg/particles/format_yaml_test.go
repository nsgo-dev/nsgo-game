package particles_test

import (
	"bytes"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

// fireYAML is a hand-written emitter definition in the canonical form MarshalConfigYAML writes.
const fireYAML = `version: 1
x: 160
y: 120
space: local
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
speedMin: 20
speedMax: 65
angleMin: -2.3561945
angleMax: -0.7853982
gravityY: -30
sizeCurve:
  - t: 0
    value: 0.6
  - t: 0.3
    value: 1.2
  - t: 1
    value: 0
alphaCurve:
  - t: 0
    value: 1
  - t: 1
    value: 0
colorCurve:
  - t: 0
    color: "#ffd166ff"
  - t: 1
    color: "#ef476f00"
seed: 42
z: 20
frameNames:
  - spark_0
  - spark_1
collision:
  enabled: true
  mode: bounce
  bounce: 0.5
trail:
  maxPoints: 24
  lifetime: 0.4
  width: 3
  color: "#ffeeaaff"
  textureURI: asset:trail.png
subEmitters:
  - trigger: death
    burstCount: 6
    inheritVelocity: 0.25
    config:
      space: world
      shape:
        kind: ring
        radius: 8
      lifetimeMin: 100ms
      lifetimeMax: 1m30s
      frameNames:
        - smoke
`

func TestConfigYAMLHandWrittenRoundTrip(t *testing.T) {
	cfg, err := particles.UnmarshalConfigYAML([]byte(fireYAML))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	if cfg.Space != particles.SpaceLocal || cfg.Shape != particles.Circle(6) || cfg.Rate != 45 || cfg.MaxParticles != 128 {
		t.Fatalf("decoded config = %+v", cfg)
	}
	if cfg.LifetimeMin != 300*time.Millisecond || cfg.LifetimeMax != 700*time.Millisecond {
		t.Fatalf("lifetimes = %v, %v", cfg.LifetimeMin, cfg.LifetimeMax)
	}
	if cfg.AngleMin != float32(-math.Pi*0.75) || cfg.AngleMax != float32(-math.Pi*0.25) {
		t.Fatalf("angles = %v, %v", cfg.AngleMin, cfg.AngleMax)
	}
	if len(cfg.ColorCurve) != 2 || cfg.ColorCurve[0].Color != core.Color(0xffd166ff) || cfg.ColorCurve[1].Color != core.Color(0xef476f00) {
		t.Fatalf("color curve = %+v", cfg.ColorCurve)
	}
	if cfg.Trail == nil || cfg.Trail.Color != core.Color(0xffeeaaff) || cfg.Trail.Texture.URI != "asset:trail.png" {
		t.Fatalf("trail = %+v", cfg.Trail)
	}
	if len(cfg.SubEmitters) != 1 || cfg.SubEmitters[0].Trigger != particles.TriggerOnDeath || cfg.SubEmitters[0].Config.LifetimeMax != 90*time.Second {
		t.Fatalf("sub-emitters = %+v", cfg.SubEmitters)
	}

	out, err := particles.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	if string(out) != fireYAML {
		t.Fatalf("round trip changed the document:\n--- got ---\n%s--- want ---\n%s", out, fireYAML)
	}
}

func TestConfigYAMLForceFieldsRoundTrip(t *testing.T) {
	orig := particles.Config{DampingMin: 1, DampingMax: 3, RadialAccelMin: -4, RadialAccelMax: 8, TangentialAccelMin: 2, TangentialAccelMax: 5}
	data, err := particles.MarshalConfigYAML(orig)
	if err != nil {
		t.Fatal(err)
	}
	got, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.DampingMin != orig.DampingMin || got.DampingMax != orig.DampingMax || got.RadialAccelMin != orig.RadialAccelMin || got.RadialAccelMax != orig.RadialAccelMax || got.TangentialAccelMin != orig.TangentialAccelMin || got.TangentialAccelMax != orig.TangentialAccelMax {
		t.Fatalf("force fields changed across YAML round trip: got %+v", got)
	}
	// The forces are ranges only; a single value under the force's own name is an unknown field.
	for _, key := range []string{"damping", "radialAccel", "tangentialAccel"} {
		if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\n" + key + ": 2\n")); err == nil {
			t.Fatalf("UnmarshalConfigYAML accepted %s", key)
		}
	}
}

// TestConfigSurvivesEmitterAndYAML checks that every scalar of a Config, including the force ranges, survives NewEmitter, Emitter.Config and a YAML round trip.
func TestConfigSurvivesEmitterAndYAML(t *testing.T) {
	orig := particles.Config{
		X: 12, Y: -3, Rotation: 0.5, Rate: 40, MaxParticles: 128,
		LifetimeMin: 200 * time.Millisecond, LifetimeMax: time.Second,
		SpeedMin: 10, SpeedMax: 90, AngleMin: -1, AngleMax: 1, GravityX: 2, GravityY: 300,
		DampingMin: 1, DampingMax: 3, RadialAccelMin: -4, RadialAccelMax: 8, TangentialAccelMin: 2, TangentialAccelMax: 5,
	}
	fromEmitter := particles.NewEmitter(orig).Config()
	data, err := particles.MarshalConfigYAML(fromEmitter)
	if err != nil {
		t.Fatal(err)
	}
	got, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.X != orig.X || got.Y != orig.Y || got.Rotation != orig.Rotation || got.Rate != orig.Rate || got.MaxParticles != orig.MaxParticles ||
		got.LifetimeMin != orig.LifetimeMin || got.LifetimeMax != orig.LifetimeMax || got.SpeedMin != orig.SpeedMin || got.SpeedMax != orig.SpeedMax ||
		got.AngleMin != orig.AngleMin || got.AngleMax != orig.AngleMax || got.GravityX != orig.GravityX || got.GravityY != orig.GravityY ||
		got.DampingMin != orig.DampingMin || got.DampingMax != orig.DampingMax || got.RadialAccelMin != orig.RadialAccelMin || got.RadialAccelMax != orig.RadialAccelMax ||
		got.TangentialAccelMin != orig.TangentialAccelMin || got.TangentialAccelMax != orig.TangentialAccelMax {
		t.Fatalf("config changed through emitter and YAML:\n got  %+v\n want %+v", got, orig)
	}
}

func TestConfigYAMLRoundTrip(t *testing.T) {
	orig := fullTestConfig()
	data, err := particles.MarshalConfigYAML(orig)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("version: 1\n")) {
		t.Fatalf("document does not start with the version field:\n%s", data)
	}
	got, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(orig, got) {
		t.Fatalf("round-trip mismatch:\norig: %+v\ngot:  %+v", orig, got)
	}
	again, err := particles.MarshalConfigYAML(got)
	if err != nil {
		t.Fatalf("MarshalConfigYAML again: %v", err)
	}
	if !bytes.Equal(data, again) {
		t.Fatalf("second save differs:\n%s\n---\n%s", data, again)
	}

	for _, sh := range []particles.Shape{particles.Point(), particles.Circle(12.5), particles.Ring(7.25), particles.Rect(20, 40)} {
		b, err := particles.MarshalConfigYAML(particles.Config{Shape: sh})
		if err != nil {
			t.Fatalf("MarshalConfigYAML(%+v): %v", sh, err)
		}
		back, err := particles.UnmarshalConfigYAML(b)
		if err != nil {
			t.Fatalf("UnmarshalConfigYAML(%+v): %v", sh, err)
		}
		if back.Shape != sh {
			t.Fatalf("shape round-trip = %+v, want %+v", back.Shape, sh)
		}
	}
}

func TestConfigYAMLExtremeValuesRoundTrip(t *testing.T) {
	cfg := particles.Config{
		LifetimeMin: 0,
		LifetimeMax: time.Duration(math.MaxInt64),
		Seed:        math.MaxUint64,
		Rate:        particles.MaxRateLimit,
		SpeedMin:    math.SmallestNonzeroFloat32,
		SpeedMax:    math.MaxFloat32,
		FrameNames:  []string{"null", "~", "#hash", "true", "123", "", "a: b", "- dash", "multi\nline"},
		Trail:       &particles.TrailConfig{Color: core.Color(0x000000ff), Texture: core.ImageSource{URI: "asset:x y.png"}},
	}
	data, err := particles.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	got, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v\n%s", err, data)
	}
	if !reflect.DeepEqual(cfg, got) {
		t.Fatalf("round-trip mismatch:\norig: %+v\ngot:  %+v\n%s", cfg, got, data)
	}
}

func TestConfigYAMLFiles(t *testing.T) {
	orig := fullTestConfig()
	p := filepath.Join(t.TempDir(), "emitter.yaml")
	if err := particles.SaveConfigFile(p, orig); err != nil {
		t.Fatalf("SaveConfigFile: %v", err)
	}
	fromFile, err := particles.LoadConfigFile(p)
	if err != nil {
		t.Fatalf("LoadConfigFile: %v", err)
	}
	if !reflect.DeepEqual(orig, fromFile) {
		t.Fatal("LoadConfigFile mismatch")
	}

	memFS := fstest.MapFS{"fx/fire.yaml": &fstest.MapFile{Data: []byte(fireYAML)}}
	fromFS, err := particles.LoadConfigFS(memFS, "fx/fire.yaml")
	if err != nil {
		t.Fatalf("LoadConfigFS: %v", err)
	}
	want, err := particles.UnmarshalConfigYAML([]byte(fireYAML))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	if !reflect.DeepEqual(want, fromFS) {
		t.Fatal("LoadConfigFS mismatch")
	}
	if _, err := particles.LoadConfigFS(nil, "fx/fire.yaml"); err == nil {
		t.Fatal("LoadConfigFS(nil) succeeded")
	}
}

func TestConfigYAMLValidationErrors(t *testing.T) {
	cases := []struct {
		name, yaml, wantSub string
	}{
		{"empty", "", "empty"},
		{"comment_only", "# nothing here\n", "empty"},
		{"syntax", "version: [1\n", "invalid YAML"},
		{"not_a_mapping", "- 1\n- 2\n", "cannot use"},
		{"missing_version", "rate: 10\n", "unsupported config version 0"},
		{"future_version", "version: 2\n", "unsupported config version 2"},
		{"unknown_field", "version: 1\nrats: 10\n", "rats"},
		{"unknown_nested_field", "version: 1\nshape:\n  kind: circle\n  radios: 4\n", "radios"},
		{"unknown_sub_field", "version: 1\nsubEmitters:\n  - trigger: death\n    config:\n      speed: 3\n", "speed"},
		{"duplicate_key", "version: 1\nrate: 1\nrate: 2\n", "already defined"},
		{"trailing_document", "version: 1\n---\nversion: 1\n", "trailing"},
		{"unquoted_color", "version: 1\ncolorCurve:\n  - t: 0\n    color: #ff8800\n", "no value"},
		{"trail_unquoted_color", "version: 1\ntrail:\n  color: #ff8800\n", "no value"},
		{"null_value", "version: 1\nrate: ~\n", "no value"},
		{"null_list_item", "version: 1\nframeNames:\n  - spark\n  -\n", "list item"},
		{"integer_color", "version: 1\ncolorCurve:\n  - t: 0\n    color: 4294967295\n", "quoted string"},
		{"named_color", "version: 1\ncolorCurve:\n  - t: 0\n    color: red\n", "must start with #"},
		{"short_color", "version: 1\ncolorCurve:\n  - t: 0\n    color: \"#fff\"\n", "#rrggbb"},
		{"bad_hex_color", "version: 1\ncolorCurve:\n  - t: 0\n    color: \"#gg0000\"\n", "invalid color"},
		{"integer_duration", "version: 1\nlifetimeMin: 500\n", "must be a string"},
		{"bad_duration", "version: 1\nlifetimeMin: soon\n", "invalid duration"},
		{"bad_space", "version: 1\nspace: hyperspace\n", "simulation space"},
		{"bad_shape", "version: 1\nshape:\n  kind: triangle\n", "shape kind"},
		{"bad_collision_mode", "version: 1\ncollision:\n  mode: explode\n", "collision mode"},
		{"bad_trigger", "version: 1\nsubEmitters:\n  - trigger: never\n", "trigger"},
		{"nan", "version: 1\nrate: .nan\n", "NaN"},
		{"overflow_float", "version: 1\nrate: 1e300\n", "NaN or Inf"},
		{"wrong_type", "version: 1\nmaxParticles: lots\n", "whole number"},
		{"fractional_version", "version: 1.9\n", "whole number"},
		{"fractional_max_particles", "version: 1\nmaxParticles: 12.7\n", "whole number"},
		{"fractional_z", "version: 1\nz: 2.5\n", "whole number"},
		{"fractional_seed", "version: 1\nseed: 3.5\n", "whole number"},
		{"negative_seed", "version: 1\nseed: -1\n", "at least 0"},
		{"fractional_burst_count", "version: 1\nsubEmitters:\n  - trigger: death\n    burstCount: 2.5\n", "whole number"},
		{"fractional_max_points", "version: 1\ntrail:\n  maxPoints: 8.5\n", "whole number"},
		{"aliased_fractional_int", "version: 1\nrate: &n 12.7\nmaxParticles: *n\n", "whole number"},
		{"sub_emitter_version", "version: 1\nsubEmitters:\n  - trigger: death\n    config:\n      version: 7\n      rate: 3\n", "only allowed at the top level"},
		{"circle_with_width", "version: 1\nshape:\n  kind: circle\n  width: 9\n", "takes radius"},
		{"ring_with_height", "version: 1\nshape:\n  kind: ring\n  radius: 4\n  height: 2\n", "takes radius"},
		{"rect_with_radius", "version: 1\nshape:\n  kind: rect\n  width: 4\n  height: 2\n  radius: 1\n", "takes width and height"},
		{"point_with_radius", "version: 1\nshape:\n  kind: point\n  radius: 3\n", "point shape"},
		{"kindless_shape_with_width", "version: 1\nshape:\n  width: 3\n", "point shape"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := particles.UnmarshalConfigYAML([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("UnmarshalConfigYAML succeeded, want error containing %q", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	if _, err := particles.MarshalConfigYAML(particles.Config{Rate: float32(math.Inf(1))}); err == nil {
		t.Fatal("MarshalConfigYAML accepted an infinite Rate")
	}
}

func BenchmarkUnmarshalConfigYAML(b *testing.B) {
	data := []byte(fireYAML)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := particles.UnmarshalConfigYAML(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalConfigYAML(b *testing.B) {
	cfg := fullTestConfig()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := particles.MarshalConfigYAML(cfg); err != nil {
			b.Fatal(err)
		}
	}
}

// docsYAML is the example in docs/public/en/particles.md and docs/public/zh/particles.md, kept here so the documented form stays canonical.
const docsYAML = `version: 1
x: 160
y: 120
space: world
shape:
  kind: circle
  radius: 6
rate: 45
maxParticles: 128
lifetimeMin: 300ms
lifetimeMax: 700ms
gravityY: -30
sizeCurve:
  - t: 0
    value: 0.6
  - t: 1
    value: 0
colorCurve:
  - t: 0
    color: "#ffd166ff"
  - t: 1
    color: "#ef476f00"
seed: 42
frameNames:
  - spark_0
  - spark_1
subEmitters:
  - trigger: death
    burstCount: 6
    config:
      space: world
      shape:
        kind: ring
        radius: 8
      lifetimeMin: 100ms
      lifetimeMax: 200ms
`

func TestConfigYAMLDocsExampleRoundTrip(t *testing.T) {
	cfg, err := particles.UnmarshalConfigYAML([]byte(docsYAML))
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML: %v", err)
	}
	out, err := particles.MarshalConfigYAML(cfg)
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	if string(out) != docsYAML {
		t.Fatalf("round trip changed the document:\n--- got ---\n%s--- want ---\n%s", out, docsYAML)
	}
}

func TestConfigYAMLParityWithSlowDecoder(t *testing.T) {
	// Leading-zero integers and floats must decode identically regardless of unrelated keys.
	a, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: 010\nrate: 010\nseed: 010\nz: -010\n"))
	if err != nil {
		t.Fatalf("fast-candidate leading-zero load failed: %v", err)
	}
	b, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: 010\nrate: 010\nseed: 010\nz: -010\nblend: additive\n"))
	if err != nil {
		t.Fatalf("slow-path leading-zero load failed: %v", err)
	}
	if a.MaxParticles != b.MaxParticles || a.Rate != b.Rate || a.Seed != b.Seed || a.Z != b.Z {
		t.Fatalf("leading-zero mismatch: without blend=%+v, with blend=%+v", a, b)
	}
	if a.MaxParticles != 8 || a.Rate != 8 || a.Seed != 8 || a.Z != -8 {
		t.Fatalf("leading-zero values = (%d, %v, %d, %d), want (8, 8, 8, -8)", a.MaxParticles, a.Rate, a.Seed, a.Z)
	}
	// Invalid octal integer like 08 is refused for integer fields both with and without blend.
	if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: 08\n")); err == nil {
		t.Fatal("UnmarshalConfigYAML accepted maxParticles: 08")
	}
	if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\nmaxParticles: 08\nblend: additive\n")); err == nil {
		t.Fatal("UnmarshalConfigYAML (slow path) accepted maxParticles: 08")
	}

	// Inconsistent child indentation must be refused in every nested block, with or without unrelated keys.
	badIndents := []struct {
		name string
		body string
	}{
		{"shape", "shape:\n  kind: circle\n    radius: 5\n"},
		{"collision", "collision:\n  mode: bounce\n    bounce: 0.5\n"},
		{"sizeCurve_deeper", "sizeCurve:\n  - t: 0\n      value: 1\n"},
		{"sizeCurve_shallower", "sizeCurve:\n  - t: 0\n   value: 1\n"},
		{"colorCurve", "colorCurve:\n  - t: 0\n      color: \"#ff0000\"\n"},
		{"bursts", "bursts:\n  - time: 100ms\n      count: 5\n"},
		{"subEmitters", "subEmitters:\n  - trigger: death\n      burstCount: 2\n"},
	}
	for _, tc := range badIndents {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\n" + tc.body)); err == nil {
				t.Fatalf("UnmarshalConfigYAML accepted inconsistent indent for %s", tc.name)
			}
			if _, err := particles.UnmarshalConfigYAML([]byte("version: 1\nblend: additive\n" + tc.body)); err == nil {
				t.Fatalf("UnmarshalConfigYAML (slow path) accepted inconsistent indent for %s", tc.name)
			}
		})
	}
}

func TestConfigSubEmitterDepthMatchesRuntime(t *testing.T) {
	buildChain := func(levels int) particles.Config {
		cfg := particles.Config{LifetimeMin: time.Second, LifetimeMax: time.Second}
		for range levels {
			cfg = particles.Config{
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				SubEmitters: []particles.SubEmitterRule{{
					Trigger:    particles.TriggerOnBirth,
					BurstCount: 1,
					Config:     cfg,
				}},
			}
		}
		return cfg
	}

	// Depth 4 loads via YAML and JSON and every loaded level fires at runtime.
	depth4 := buildChain(4)
	y4, err := particles.MarshalConfigYAML(depth4)
	if err != nil {
		t.Fatalf("MarshalConfigYAML(depth 4): %v", err)
	}
	loaded4, err := particles.UnmarshalConfigYAML(y4)
	if err != nil {
		t.Fatalf("UnmarshalConfigYAML(depth 4): %v", err)
	}
	j4, err := particles.MarshalConfigJSON(depth4)
	if err != nil {
		t.Fatalf("MarshalConfigJSON(depth 4): %v", err)
	}
	if _, err := particles.UnmarshalConfigJSON(j4); err != nil {
		t.Fatalf("UnmarshalConfigJSON(depth 4): %v", err)
	}
	em := particles.NewEmitter(loaded4)
	em.Burst(1)
	// Root (1) + 4 child levels (1 each) = 5 live particles total.
	if em.TotalCount() != 5 {
		t.Fatalf("depth-4 emitter TotalCount = %d, want 5 (every loaded level fires)", em.TotalCount())
	}

	// Depth 5 is refused on marshal and load (YAML & JSON) with a subEmitters field path.
	depth5 := buildChain(5)
	if _, err := particles.MarshalConfigYAML(depth5); err == nil {
		t.Fatal("MarshalConfigYAML accepted depth 5 sub-emitters")
	}
	if _, err := particles.MarshalConfigJSON(depth5); err == nil {
		t.Fatal("MarshalConfigJSON accepted depth 5 sub-emitters")
	}

	depth5YAML := "version: 1\nsubEmitters:\n  - trigger: birth\n    config:\n      subEmitters:\n        - trigger: birth\n          config:\n            subEmitters:\n              - trigger: birth\n                config:\n                  subEmitters:\n                    - trigger: birth\n                      config:\n                        subEmitters:\n                          - trigger: birth\n                            config:\n                              rate: 1\n"
	_, err = particles.UnmarshalConfigYAML([]byte(depth5YAML))
	if err == nil {
		t.Fatal("UnmarshalConfigYAML accepted depth 5 sub-emitters")
	}
	le, ok := loaderr.As(err)
	if !ok || !strings.Contains(le.Field, "subEmitters") {
		t.Fatalf("depth 5 YAML error = %v (field=%q), want field containing subEmitters", err, fieldOf(le))
	}

	depth5NoConfigYAML := "version: 1\nsubEmitters:\n  - trigger: birth\n    config:\n      subEmitters:\n        - trigger: birth\n          config:\n            subEmitters:\n              - trigger: birth\n                config:\n                  subEmitters:\n                    - trigger: birth\n                      config:\n                        subEmitters:\n                          - trigger: birth\n"
	_, err = particles.UnmarshalConfigYAML([]byte(depth5NoConfigYAML))
	if err == nil {
		t.Fatal("UnmarshalConfigYAML accepted depth 5 sub-emitter without config")
	}
	le, ok = loaderr.As(err)
	if !ok || !strings.Contains(le.Field, "subEmitters") {
		t.Fatalf("depth 5 (no config) YAML error = %v (field=%q), want field containing subEmitters", err, fieldOf(le))
	}

	depth5JSON := `{"version":1,"subEmitters":[{"config":{"subEmitters":[{"config":{"subEmitters":[{"config":{"subEmitters":[{"config":{"subEmitters":[{"config":{"rate":1}}]}}]}}]}}]}}]}`
	_, err = particles.UnmarshalConfigJSON([]byte(depth5JSON))
	if err == nil {
		t.Fatal("UnmarshalConfigJSON accepted depth 5 sub-emitters")
	}
	le, ok = loaderr.As(err)
	if !ok || !strings.Contains(le.Field, "subEmitters") {
		t.Fatalf("depth 5 JSON error = %v (field=%q), want field containing subEmitters", err, fieldOf(le))
	}
}

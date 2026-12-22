package particles

import (
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo/core"
)

func TestFastYAMLMatchesSlow(t *testing.T) {
	canonical, err := MarshalConfigYAML(Config{
		X:            12,
		Y:            -4,
		Space:        SpaceLocal,
		Shape:        Circle(6),
		Rate:         45,
		Bursts:       []Burst{{Time: 100 * time.Millisecond, Count: 5, Cycles: 2, Interval: 250 * time.Millisecond}},
		MaxParticles: 128,
		LifetimeMin:  300 * time.Millisecond,
		LifetimeMax:  700 * time.Millisecond,
		SizeCurve:    FloatCurve{{T: 0, Value: 0.5}, {T: 1, Value: 0}},
		ColorCurve:   ColorCurve{{T: 0, Color: core.Color(0xff8800ff)}, {T: 1, Color: core.Color(0x00000000)}},
		Seed:         42,
		Z:            -3,
		FrameNames:   []string{"spark_0", "spark_1"},
		Collision:    CollisionConfig{Enabled: true, Mode: CollideBounce, Bounce: 0.5, Friction: 0.2, Radius: 2},
		Trail:        &TrailConfig{MaxPoints: 16, Lifetime: 0.5, Width: 3, Color: core.Color(0xffeeaaff), Texture: core.ImageSource{URI: "asset:trail.png"}},
		SubEmitters:  []SubEmitterRule{{Trigger: TriggerOnDeath, BurstCount: 3, InheritVelocity: 0.25, Config: Config{Shape: Ring(4), Rate: 5}}},
	})
	if err != nil {
		t.Fatalf("MarshalConfigYAML: %v", err)
	}
	// Canonical output must take the fast path and match the slow path exactly.
	if fastCfg, ok := tryUnmarshalConfigYAMLFast(canonical); !ok {
		t.Fatal("tryUnmarshalConfigYAMLFast declined canonical output")
	} else {
		slowCfg, err := unmarshalConfigYAML(canonical)
		if err != nil {
			t.Fatalf("unmarshalConfigYAML(canonical): %v", err)
		}
		yamlzero.Normalize(&slowCfg)
		if !reflect.DeepEqual(fastCfg, slowCfg) {
			t.Fatalf("canonical mismatch:\nfast: %+v\nslow: %+v", fastCfg, slowCfg)
		}
	}

	cases := []struct {
		name string
		yaml string
	}{
		{"leading_zero_int", "version: 1\nmaxParticles: 010\n"},
		{"leading_zero_neg_int", "version: 1\nz: -010\n"},
		{"leading_zero_uint", "version: 1\nseed: 010\n"},
		{"leading_zero_float", "version: 1\nrate: 010\n"},
		{"leading_zero_neg_float", "version: 1\nrate: -010\n"},
		{"leading_zero_pos_float", "version: 1\nrate: +010\n"},
		{"leading_zero_invalid_octal", "version: 1\nrate: 08\n"},
		{"leading_zero_double_zero", "version: 1\nrate: 00\n"},
		{"leading_zero_double_zero_frac", "version: 1\nrate: 00.5\n"},
		{"leading_zero_exp", "version: 1\nrate: 0e5\n"},
		{"hex_float_neg", "version: 1\nrate: -0x1p2\n"},
		{"underscore_float", "version: 1\nrate: 1_000\n"},
		{"plain_zero_and_frac", "version: 1\nmaxParticles: 0\nz: -0\nseed: 0\nrate: 0.5\nx: -0.25\ny: +0.75\n"},
		{"dot_floats", "version: 1\nx: .5\ny: 1.\nrate: 1e5\n"},
		{"shape_bad_indent_deeper", "version: 1\nshape:\n  kind: circle\n    radius: 5\n"},
		{"shape_bad_indent_shallower", "version: 1\nshape:\n    kind: circle\n  radius: 5\n"},
		{"collision_bad_indent", "version: 1\ncollision:\n  mode: bounce\n    bounce: 0.5\n"},
		{"float_curve_bad_indent_deeper", "version: 1\nsizeCurve:\n  - t: 0\n      value: 1\n"},
		{"float_curve_bad_indent_shallower", "version: 1\nsizeCurve:\n  - t: 0\n   value: 1\n"},
		{"float_curve_extra_space_aligned", "version: 1\nsizeCurve:\n  -  t: 0\n     value: 1\n"},
		{"float_curve_extra_space_misaligned", "version: 1\nsizeCurve:\n  -  t: 0\n    value: 1\n"},
		{"color_curve_bad_indent", "version: 1\ncolorCurve:\n  - t: 0\n      color: \"#ff0000\"\n"},
		{"bursts_bad_indent", "version: 1\nbursts:\n  - time: 100ms\n      count: 5\n"},
		{"subemitter_bad_indent", "version: 1\nsubEmitters:\n  - trigger: death\n      burstCount: 2\n"},
		{"subemitter_config_first", "version: 1\nsubEmitters:\n  - config:\n      rate: 1\n    trigger: death\n"},
		{"bare_cr_in_comment", "# hi\rversion: 2\nversion: 1\n"},
		{"control_char_in_string", "version: 1\ntrail:\n  textureURI: \"a\x01b\"\n"},
		{"colon_in_unquoted_val", "version: 1\nspace: world: foo\n"},
		{"subemitter_depth_4", "version: 1\nsubEmitters:\n  - config:\n      subEmitters:\n        - config:\n            subEmitters:\n              - config:\n                  subEmitters:\n                    - config:\n                        rate: 1\n"},
		{"subemitter_depth_5", "version: 1\nsubEmitters:\n  - config:\n      subEmitters:\n        - config:\n            subEmitters:\n              - config:\n                  subEmitters:\n                    - config:\n                        subEmitters:\n                          - config:\n                              rate: 1\n"},
		{"subemitter_depth_5_no_config", "version: 1\nsubEmitters:\n  - config:\n      subEmitters:\n        - config:\n            subEmitters:\n              - config:\n                  subEmitters:\n                    - config:\n                        subEmitters:\n                          - trigger: death\n"},
		{"new_angle_mode_radial", "version: 1\nangleMode: radial\nshape:\n  kind: ring\n  radius: 10\n  arc: 1.5\n"},
		{"new_rect_outline_transform", "version: 1\nshape:\n  kind: rect\n  width: 20\n  height: 10\n  emitFrom: outline\n  offset:\n    x: 4\n    y: -2\n  rotation: 0.5\n  scale:\n    x: 2\n    y: 1\n"},
		{"new_points_shape", "version: 1\nshape:\n  kind: points\n  points:\n    - x: 1\n      y: 2\n"},
		{"new_image_shape", "version: 1\nshape:\n  kind: image\n  path: sprites/a.png\n  alphaThreshold: 0.5\n  outline: true\n"},
		{"new_emission_controls", "version: 1\nrate: 100\nrateCurve:\n  - t: 0\n    value: 0\n    ease: smooth\n  - t: 1\n    value: 1\nrateCurveDuration: 1s\noverflow: killOldest\nscaleMin: 0.5\nscaleMax: 1.5\nbursts:\n  - time: 100ms\n    count: 2\n    countMax: 5\n    probability: 0.5\n    cycles: 3\n    interval: 200ms\nsizeCurveMax:\n  - t: 0\n    value: 2\n    ease: easeOut\n  - t: 1\n    value: 0\nstartColor:\n  - t: 0\n    color: \"#ff0000ff\"\n    ease: step\n  - t: 1\n    color: \"#0000ffff\"\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertFastMatchesSlow(t, []byte(tc.yaml))
		})
	}
}

func assertFastMatchesSlow(t *testing.T, data []byte) {
	t.Helper()
	fastCfg, ok := tryUnmarshalConfigYAMLFast(data)
	if !ok {
		return
	}
	slowCfg, err := unmarshalConfigYAML(data)
	if err != nil {
		t.Fatalf("fast YAML decoder accepted input that yaml.v3 refused (%v):\n%q", err, string(data))
	}
	yamlzero.Normalize(&slowCfg)
	if !reflect.DeepEqual(fastCfg, slowCfg) {
		t.Fatalf("fast YAML decoder differed from yaml.v3 for input %q:\nfast: %+v\nslow: %+v", string(data), fastCfg, slowCfg)
	}
}

func FuzzFastYAMLMatchesSlow(f *testing.F) {
	canonical, err := MarshalConfigYAML(Config{
		X:            10,
		Y:            -2.5,
		Space:        SpaceLocal,
		Shape:        Rect(12, 8),
		Rate:         30,
		Bursts:       []Burst{{Time: 50 * time.Millisecond, Count: 4, Cycles: 2, Interval: 100 * time.Millisecond}},
		MaxParticles: 64,
		LifetimeMin:  100 * time.Millisecond,
		LifetimeMax:  500 * time.Millisecond,
		SizeCurve:    FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		ColorCurve:   ColorCurve{{T: 0, Color: core.Color(0xff8800ff)}},
		Seed:         7,
		Z:            2,
		FrameNames:   []string{"spark"},
		Collision:    CollisionConfig{Enabled: true, Mode: CollideBounce, Bounce: 0.5, Friction: 0.1, Radius: 1},
		Trail:        &TrailConfig{MaxPoints: 8, Lifetime: 0.4, Width: 2, Color: core.Color(0x112233ff), Texture: core.ImageSource{URI: "asset:a.png"}},
		SubEmitters:  []SubEmitterRule{{Trigger: TriggerOnDeath, BurstCount: 2, InheritVelocity: 0.5, Config: Config{Rate: 5}}},
	})
	if err != nil {
		f.Fatalf("MarshalConfigYAML seed: %v", err)
	}
	seeds := [][]byte{
		canonical,
		[]byte("version: 1\n"),
		[]byte("version: 1\nmaxParticles: 010\nrate: 010\n"),
		[]byte("version: 1\nrate: 08\n"),
		[]byte("version: 1\nrate: 0.5\nx: -0.0\ny: +1e2\n"),
		[]byte("version: 1\nshape:\n  kind: circle\n    radius: 5\n"),
		[]byte("version: 1\ncollision:\n  mode: bounce\n    bounce: 0.5\n"),
		[]byte("version: 1\nsizeCurve:\n  - t: 0\n      value: 1\n"),
		[]byte("version: 1\ncolorCurve:\n  - t: 0\n      color: \"#ff0000\"\n"),
		[]byte("version: 1\nbursts:\n  - time: 100ms\n      count: 5\n"),
		[]byte("version: 1\nsubEmitters:\n  - trigger: death\n      burstCount: 2\n"),
		[]byte("version: 1\nframeNames:\n  - a\n  - \"b\"\n"),
		[]byte("version: 1\ntrail:\n  textureURI: \"a: b\"\n"),
		[]byte("# comment\nversion: 1\nrate: 5\n"),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		assertFastMatchesSlow(t, data)
	})
}

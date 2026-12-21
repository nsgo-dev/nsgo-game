package particles_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo/core"
)

const explosionEffect = `version: 1
emitters:
  - config:
      space: world
      shape:
        kind: circle
        radius: 6
      rate: 45
      lifetimeMin: 300ms
      lifetimeMax: 700ms
      colorCurve:
        - t: 0
          color: "#ffd166ff"
    duration: 200ms
  - file: fx/sparks.particles.yaml
    offsetX: 4
    offsetY: -2
    delay: 50ms
    minQuality: medium
params:
  count:
    type: int
    int: 12
  scale:
    type: vec2
    vec2: [1, 0.5]
  speed:
    type: float
    float: 1.5
  tint:
    type: color
    color: "#ff8800ff"
`

func TestEffectRoundTripIsByteForByte(t *testing.T) {
	e, err := particles.UnmarshalEffectYAML([]byte(explosionEffect))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Emitters) != 2 {
		t.Fatalf("emitters = %d, want 2", len(e.Emitters))
	}
	inline, file := e.Emitters[0], e.Emitters[1]
	if inline.Config == nil || inline.Config.Shape != particles.Circle(6) || inline.Config.LifetimeMax != 700*time.Millisecond || inline.Duration != 200*time.Millisecond {
		t.Fatalf("inline emitter = %+v, config %+v", inline, inline.Config)
	}
	if file.File != "fx/sparks.particles.yaml" || file.Config != nil || file.OffsetX != 4 || file.OffsetY != -2 || file.Delay != 50*time.Millisecond || file.MinQuality != "medium" {
		t.Fatalf("file emitter = %+v", file)
	}
	want := map[string]particles.EffectParam{
		"count": {Type: particles.EffectParamInt, Int: 12},
		"scale": {Type: particles.EffectParamVec2, Vec2: [2]float32{1, 0.5}},
		"speed": {Type: particles.EffectParamFloat, Float: 1.5},
		"tint":  {Type: particles.EffectParamColor, Color: core.Color(0xff8800ff)},
	}
	for name, p := range want {
		if e.Params[name] != p {
			t.Errorf("param %s = %+v, want %+v", name, e.Params[name], p)
		}
	}
	out, err := particles.MarshalEffectYAML(e)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != explosionEffect {
		t.Fatalf("round trip changed the file:\n%s", out)
	}
}

func TestEffectRefusesInvalidFiles(t *testing.T) {
	const config = "    config:\n      rate: 1\n"
	for name, tc := range map[string]struct{ data, field string }{
		"version":             {"version: 2\nemitters:\n  -\n" + config, "version"},
		"no emitters":         {"version: 1\nemitters: []\n", "emitters"},
		"unknown field":       {"version: 1\nemitters:\n  - colour: 1\n", ""},
		"file and config":     {"version: 1\nemitters:\n  - file: a.yaml\n" + config, "emitters[0]"},
		"neither":             {"version: 1\nemitters:\n  - delay: 1s\n", "emitters[0]"},
		"escaping path":       {"version: 1\nemitters:\n  - file: ../a.yaml\n", "emitters[0].file"},
		"negative delay":      {"version: 1\nemitters:\n  - file: a.yaml\n    delay: -1s\n", "emitters[0]"},
		"bare duration":       {"version: 1\nemitters:\n  - file: a.yaml\n    duration: 2\n", ""},
		"unknown quality":     {"version: 1\nemitters:\n  - file: a.yaml\n    minQuality: ultra\n", "emitters[0].minQuality"},
		"inline version":      {"version: 1\nemitters:\n  - config:\n      version: 1\n", "emitters[0].config.version"},
		"inline bad shape":    {"version: 1\nemitters:\n  - config:\n      shape:\n        kind: point\n        radius: 2\n", "emitters[0].config.shape"},
		"unknown param type":  {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: bool}\n", "params.p"},
		"value of other type": {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: float, int: 1}\n", "params.p"},
		"missing value":       {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: int}\n", "params.p"},
		"fractional int":      {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: int, int: 1.5}\n", ""},
		"short vec2":          {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: vec2, vec2: [1]}\n", "params.p"},
		"unquoted color":      {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: color, color: \"ff8800\"}\n", ""},
		"infinite float":      {"version: 1\nemitters:\n  - file: a.yaml\nparams:\n  p: {type: float, float: .inf}\n", "params.p"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := particles.UnmarshalEffectYAML([]byte(tc.data))
			if err == nil {
				t.Fatal("loaded an invalid effect")
			}
			if tc.field == "" {
				return
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field {
				t.Fatalf("error %v at field %q, want field %q", err, fieldOf(le), tc.field)
			}
		})
	}
}

func fieldOf(e *loaderr.Error) string {
	if e == nil {
		return ""
	}
	return e.Field
}

func TestEffectSetParam(t *testing.T) {
	e, err := particles.UnmarshalEffectYAML([]byte(explosionEffect))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]any{"speed": 2.0, "count": 3, "tint": core.Color(0x112233ff), "scale": [2]float32{2, 3}} {
		if err := e.SetParam(name, value); err != nil {
			t.Fatalf("SetParam(%s, %v): %v", name, value, err)
		}
	}
	if err := e.SetParam("speed", float32(0.25)); err != nil || e.Params["speed"].Float != 0.25 {
		t.Fatalf("float32 speed: %v, %+v", err, e.Params["speed"])
	}
	if e.Params["count"].Int != 3 || e.Params["tint"].Color != core.Color(0x112233ff) || e.Params["scale"].Vec2 != [2]float32{2, 3} {
		t.Fatalf("params after SetParam = %+v", e.Params)
	}
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"missing", 1.0, "unknown param"},
		{"speed", 1, "needs a float64"},
		{"count", 1.0, "needs an int"},
		{"tint", "#ff0000", "needs a core.Color"},
		{"scale", []float32{1, 2}, "needs a [2]float32"},
		{"speed", float32(math.NaN()), "not finite"},
	} {
		before := e.Params[tc.name]
		err := e.SetParam(tc.name, tc.value)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("SetParam(%s, %v) = %v, want %q", tc.name, tc.value, err, tc.want)
		}
		if e.Params[tc.name] != before {
			t.Errorf("SetParam(%s, %v) changed the param to %+v", tc.name, tc.value, e.Params[tc.name])
		}
	}
	out, err := particles.MarshalEffectYAML(e)
	if err != nil {
		t.Fatal(err)
	}
	back, err := particles.UnmarshalEffectYAML(out)
	if err != nil {
		t.Fatal(err)
	}
	if back.Params["tint"] != e.Params["tint"] || back.Params["scale"] != e.Params["scale"] {
		t.Fatalf("set params did not survive a save: %+v", back.Params)
	}
}

func TestEffectMarshalRoundTripsBoundInactiveAndConstrainedSections(t *testing.T) {
	cases := []struct {
		name         string
		yaml         string
		forbidSubstr []string
	}{
		{
			name: "flipbook_columns_default_1",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      flipbook:\n        columns: {param: c}\nparams:\n  c:\n    type: int\n    int: 1\n",
		},
		{
			name: "flipbook_columns_default_1_with_rows_1",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      flipbook:\n        columns: {param: c}\n        rows: 1\nparams:\n  c:\n    type: int\n    int: 1\n",
		},
		{
			name: "flipbook_columns_default_0",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      flipbook:\n        columns: {param: c}\nparams:\n  c:\n    type: int\n    int: 0\n",
		},
		{
			name:         "ring_innerRadius_default_0_no_radius",
			yaml:         "version: 1\nemitters:\n  - config:\n      rate: 1\n      shape:\n        kind: ring\n        innerRadius: {param: r}\nparams:\n  r:\n    type: float\n    float: 0\n",
			forbidSubstr: []string{"radius:"},
		},
		{
			name:         "circle_innerRadius_default_0_no_radius",
			yaml:         "version: 1\nemitters:\n  - config:\n      rate: 1\n      shape:\n        kind: circle\n        innerRadius: {param: r}\nparams:\n  r:\n    type: float\n    float: 0\n",
			forbidSubstr: []string{"radius:"},
		},
		{
			name: "turbulence_zero_default",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      turbulence:\n        strength: {param: s}\nparams:\n  s:\n    type: float\n    float: 0\n",
		},
		{
			name:         "collision_zero_default",
			yaml:         "version: 1\nemitters:\n  - config:\n      rate: 1\n      collision:\n        bounce: {param: b}\nparams:\n  b:\n    type: float\n    float: 0\n",
			forbidSubstr: []string{"mode:"},
		},
		{
			name: "stretchMin_zero_default_below_stretchMax",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      stretchMin: {param: lo}\n      stretchMax: 0.5\nparams:\n  lo:\n    type: float\n    float: 0\n",
		},
		{
			name: "trail_zero_color_default",
			yaml: "version: 1\nemitters:\n  - config:\n      rate: 1\n      trail:\n        color: {param: c}\nparams:\n  c:\n    type: color\n    color: \"#00000000\"\n",
		},
		{
			name: "subemitter_flipbook_and_ring_innerRadius",
			yaml: "version: 1\nemitters:\n  - config:\n      subEmitters:\n        - trigger: death\n          config:\n            shape:\n              kind: ring\n              innerRadius: {param: r}\n            flipbook:\n              columns: {param: c}\nparams:\n  c:\n    type: int\n    int: 1\n  r:\n    type: float\n    float: 0\n",
		},
		{
			name: "3d_zero_position_identity_rotation_and_zero_color",
			yaml: "version: 1\nemitters3d:\n  - config:\n      position:\n        x: {param: px}\n      rotation:\n        x: {param: rx}\n        w: 1\n      color: {param: col}\nparams:\n  col:\n    type: color\n    color: \"#00000000\"\n  px:\n    type: float\n    float: 0\n  rx:\n    type: float\n    float: 0\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e1, err := particles.UnmarshalEffectYAML([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("UnmarshalEffectYAML: %v", err)
			}
			out1, err := particles.MarshalEffectYAML(e1)
			if err != nil {
				t.Fatalf("MarshalEffectYAML: %v", err)
			}
			for _, forbid := range tc.forbidSubstr {
				if bytes.Contains(out1, []byte(forbid)) {
					t.Fatalf("MarshalEffectYAML emitted spurious %q:\n%s", forbid, out1)
				}
			}
			e2, err := particles.UnmarshalEffectYAML(out1)
			if err != nil {
				t.Fatalf("second UnmarshalEffectYAML: %v\n%s", err, out1)
			}
			if !reflect.DeepEqual(e1, e2) {
				t.Fatalf("round-trip Effect mismatch:\ne1: %+v\ne2: %+v\nyaml:\n%s", e1, e2, out1)
			}
			out2, err := particles.MarshalEffectYAML(e2)
			if err != nil {
				t.Fatalf("second MarshalEffectYAML: %v", err)
			}
			if !bytes.Equal(out1, out2) {
				t.Fatalf("save is not deterministic:\n--- 1 ---\n%s--- 2 ---\n%s", out1, out2)
			}
		})
	}
}

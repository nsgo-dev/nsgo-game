package animclip_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestAdvancedStateFieldsRoundTrip(t *testing.T) {
	d, err := animclip.ParseStateMachine([]byte("version: 1\nentry: walk\nparameters: [{name: face.x, type: float}, {name: face.y, type: float}, {name: speed, type: float}, {name: overlay_w, type: float}]\nstates:\n  - {name: idle, clip: idle.animation.yaml}\n  - {name: jog, blend1d: {param: speed, mode: blend, hysteresis: 0.1, samples: [{value: 0, clip: walk}, {value: 1, clip: run}]}}\n  - {name: walk, blend2d: {x: face.x, y: face.y, mode: discrete, hysteresis: 0.2, samples: [{x: 0, y: 1, clip: walk_down}]}}\ntransitions:\n  - {from: walk, to: idle, onEnd: true, switch: sync, xfade: 0.1, priority: 1}\nlayers:\n  - name: upper\n    weight: 0.75\n    weightParam: overlay_w\n    mode: additive\n    properties: [tint, alpha]\n    targets: [\"\", weapon]\n    entry: rest\n    states:\n      - {name: rest, clip: upper_rest}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.States[1].Blend1D == nil || d.States[2].Blend2D == nil || d.Transitions[0].Switch != "sync" || len(d.Layers) != 1 {
		t.Fatal("advanced fields missing")
	}
	// Verify Clone deep-copies Blend1D, Blend2D and Layers.
	cloned := d.Clone()
	cloned.States[1].Blend1D.Samples[0].Clip = "mutated"
	cloned.States[2].Blend2D.Samples[0].Clip = "mutated"
	cloned.Layers[0].Properties[0] = "mutated"
	if d.States[1].Blend1D.Samples[0].Clip != "walk" || d.States[2].Blend2D.Samples[0].Clip != "walk_down" || d.Layers[0].Properties[0] != "tint" {
		t.Fatal("Clone shared nested blend/layer slices with original")
	}
	// Verify UsedParameters includes blend1d, blend2d, and layer weightParam.
	if unused := d.UnusedParameters(); len(unused) != 0 {
		t.Fatalf("UnusedParameters() = %v, want empty", unused)
	}
	// Round-trip encode -> parse -> encode is byte-identical.
	enc1, err := animclip.EncodeStateMachine(d)
	if err != nil {
		t.Fatalf("EncodeStateMachine: %v", err)
	}
	reparsed, err := animclip.ParseStateMachine(enc1)
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	enc2, err := animclip.EncodeStateMachine(reparsed)
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}
}

func TestAdvancedStateFieldsValidation(t *testing.T) {
	base := "version: 1\nentry: idle\nparameters: [{name: axis, type: float}, {name: flag, type: bool}]\nstates:\n  - {name: idle, clip: idle}\n  - {name: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}\ntransitions:\n  - {from: idle, to: walk, switch: atEnd}\n"
	if _, err := animclip.ParseStateMachine([]byte(base)); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"mixed state source":      "  - {name: walk, clip: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}",
		"mixed blend1d and clip":  "  - {name: walk, clip: walk, blend1d: {param: axis, samples: [{value: 0, clip: walk}]}}",
		"unknown blend parameter": "  - {name: walk, blend2d: {x: missing, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}",
		"unknown blend1d param":   "  - {name: walk, blend1d: {param: missing, samples: [{value: 0, clip: walk}]}}",
		"non-float blend1d param": "  - {name: walk, blend1d: {param: flag, samples: [{value: 0, clip: walk}]}}",
		"invalid blend mode":      "  - {name: walk, blend2d: {x: axis, y: axis, mode: nearest, samples: [{x: 0, y: 0, clip: walk}]}}",
		"invalid blend1d mode":    "  - {name: walk, blend1d: {param: axis, mode: cubic, samples: [{value: 0, clip: walk}]}}",
		"negative blend2d hyst":   "  - {name: walk, blend2d: {x: axis, y: axis, hysteresis: -0.1, samples: [{x: 0, y: 0, clip: walk}]}}",
		"negative blend1d hyst":   "  - {name: walk, blend1d: {param: axis, hysteresis: -0.1, samples: [{value: 0, clip: walk}]}}",
		"empty blend1d samples":   "  - {name: walk, blend1d: {param: axis, samples: []}}",
		"invalid switch":          "  - {from: idle, to: walk, switch: later, when: axis > 0}",
	}
	for name, replacement := range cases {
		t.Run(name, func(t *testing.T) {
			var data []byte
			if name == "invalid switch" {
				data = []byte(strings.Replace(base, "  - {from: idle, to: walk, switch: atEnd}", replacement, 1))
			} else {
				data = []byte(strings.Replace(base, "  - {name: walk, blend2d: {x: axis, y: axis, samples: [{x: 0, y: 0, clip: walk}]}}", replacement, 1))
			}
			if _, err := animclip.ParseStateMachine(data); err == nil {
				t.Fatal("accepted invalid advanced state field")
			}
		})
	}

	layerCases := map[string]string{
		"duplicate layer":     "layers:\n  - {name: fx, entry: a, states: [{name: a, clip: c}]}\n  - {name: fx, entry: a, states: [{name: a, clip: c}]}\n",
		"weight out of range": "layers:\n  - {name: fx, weight: 1.5, entry: a, states: [{name: a, clip: c}]}\n",
		"non-float weightPar": "layers:\n  - {name: fx, weightParam: flag, entry: a, states: [{name: a, clip: c}]}\n",
		"invalid layer mode":  "layers:\n  - {name: fx, mode: multiply, entry: a, states: [{name: a, clip: c}]}\n",
		"empty prop filter":   "layers:\n  - {name: fx, properties: [\" \"], entry: a, states: [{name: a, clip: c}]}\n",
		"missing layer entry": "layers:\n  - {name: fx, entry: nope, states: [{name: a, clip: c}]}\n",
	}
	for name, suffix := range layerCases {
		t.Run(name, func(t *testing.T) {
			if _, err := animclip.ParseStateMachine([]byte(base + suffix)); err == nil {
				t.Fatalf("accepted invalid layer config %q", name)
			}
		})
	}
}

// testCaptureBinder records the most recent value written to each (target, property) channel.
type testCapture struct {
	nums   map[string]float64
	colors map[string]core.Color
	frames map[string]string
}

func newTestCapture() *testCapture {
	return &testCapture{
		nums:   make(map[string]float64),
		colors: make(map[string]core.Color),
		frames: make(map[string]string),
	}
}

func (c *testCapture) binder() animclip.Binder {
	return func(target string, p animclip.Property) (func(float64), error) {
		key := p.Name
		if target != "" {
			key = target + "." + p.Name
		}
		pCopy := p
		return func(v float64) {
			switch pCopy.Kind {
			case animclip.KindFrame:
				c.frames[key] = pCopy.Frame(v)
			case animclip.KindColor:
				c.colors[key] = pCopy.Color(v)
			default:
				c.nums[key] = v
			}
		}, nil
	}
}

func makeNumericClip(name string, length float32, loop bool, target, prop string, v0, v1 float32) *resource.Animation {
	return &resource.Animation{
		Version: 1,
		Type:    "animation",
		Name:    name,
		Length:  length,
		Loop:    loop,
		Tracks: []resource.Track{{
			Target:   target,
			Property: prop,
			Keys: []resource.Key{
				{Time: 0, Value: v0},
				{Time: length, Value: v1},
			},
		}},
	}
}

func makeColorClip(name string, length float32, loop bool, target, prop, c0, c1 string) *resource.Animation {
	return &resource.Animation{
		Version: 1,
		Type:    "animation",
		Name:    name,
		Length:  length,
		Loop:    loop,
		Tracks: []resource.Track{{
			Target:   target,
			Property: prop,
			Colors: []resource.ColorKey{
				{Time: 0, Color: c0},
				{Time: length, Color: c1},
			},
		}},
	}
}

func makeFrameClip(t *testing.T, name string, frames []string, fps float64, loop bool) *resource.Animation {
	t.Helper()
	c, err := animclip.FromFrames(name, frames, fps, loop)
	if err != nil {
		t.Fatalf("FromFrames(%s): %v", name, err)
	}
	return c
}

func TestBlend2DDiscreteHysteresisAndPhaseSync(t *testing.T) {
	raw := `version: 1
entry: walk
parameters:
  - name: face.x
    type: float
    default: 1
  - name: face.y
    type: float
states:
  - name: walk
    blend2d:
      x: face.x
      y: face.y
      mode: discrete
      hysteresis: 0.25
      samples:
        - {x: 1, y: 0, clip: walk_right}
        - {x: -1, y: 0, clip: walk_left}
        - {x: 0, y: 1, clip: walk_down}
        - {x: 0, y: -1, clip: walk_up}
`
	doc, err := animclip.ParseStateMachine([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"walk_right": makeFrameClip(t, "walk_right", []string{"r0", "r1", "r2", "r3"}, 10, true), // 400ms
		"walk_left":  makeFrameClip(t, "walk_left", []string{"l0", "l1", "l2", "l3"}, 10, true),  // 400ms
		"walk_down":  makeFrameClip(t, "walk_down", []string{"d0", "d1", "d2", "d3"}, 10, true),  // 400ms
		"walk_up":    makeFrameClip(t, "walk_up", []string{"u0", "u1", "u2", "u3"}, 10, true),    // 400ms
	}
	cap := newTestCapture()
	sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
	if err != nil {
		t.Fatalf("NewStateMachine: %v", err)
	}
	if got := cap.frames[animclip.PropertySpriteFrame]; got != "r0" {
		t.Fatalf("initial frame = %q, want r0", got)
	}

	// Advance 200ms (phase 0.5 -> frame index 2: r2).
	sm.Update(200 * time.Millisecond)
	if got := cap.frames[animclip.PropertySpriteFrame]; got != "r2" {
		t.Fatalf("frame at 200ms = %q, want r2", got)
	}

	// Move slightly past the 45-degree diagonal toward down, within hysteresis dead-band -> stays on walk_right.
	sm.SetFloat("face.x", 0.68)
	sm.SetFloat("face.y", 0.73)
	sm.Update(10 * time.Millisecond) // t = 210ms -> still r2
	if got := cap.frames[animclip.PropertySpriteFrame]; got != "r2" {
		t.Fatalf("frame within hysteresis = %q, want r2 (no chatter)", got)
	}

	// Move clearly down -> switches to walk_down and preserves phase (~0.525 -> d2, NOT d0!).
	sm.SetFloat("face.x", 0)
	sm.SetFloat("face.y", 1)
	sm.Update(10 * time.Millisecond) // phase ~0.55 -> d2
	if got := cap.frames[animclip.PropertySpriteFrame]; got != "d2" {
		t.Fatalf("frame after direction switch = %q, want d2 (phase synced)", got)
	}

	// Also verify SimulateStateMachine executes blend2d cleanly.
	report, err := animclip.SimulateStateMachine(doc, clips, nil, nil, animclip.SimulationOptions{
		Duration: 500 * time.Millisecond,
		Script: []animclip.ScriptStep{
			{At: 0, Duration: 250 * time.Millisecond, Floats: map[string]float64{"face.x": 1, "face.y": 0}},
			{At: 250 * time.Millisecond, Duration: 250 * time.Millisecond, Floats: map[string]float64{"face.x": 0, "face.y": 1}},
		},
	})
	if err != nil {
		t.Fatalf("SimulateStateMachine blend2d: %v", err)
	}
	if len(report.StuckStates) != 0 {
		t.Fatalf("unexpected stuck states: %v", report.StuckStates)
	}
}

func TestBlend2DBlendModeBarycentricNumericAndColor(t *testing.T) {
	raw := `version: 1
entry: aim
parameters:
  - name: aim.x
    type: float
  - name: aim.y
    type: float
states:
  - name: aim
    blend2d:
      x: aim.x
      y: aim.y
      mode: blend
      samples:
        - {x: 0, y: 0, clip: origin}
        - {x: 1, y: 0, clip: right}
        - {x: 0, y: 1, clip: up}
`
	doc, err := animclip.ParseStateMachine([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	mkSample := func(name string, xVal float32, hex string, frame string) *resource.Animation {
		return &resource.Animation{
			Version: 1,
			Type:    "animation",
			Name:    name,
			Length:  1,
			Loop:    true,
			Tracks: []resource.Track{
				{Property: "x", Keys: []resource.Key{{Time: 0, Value: xVal}, {Time: 1, Value: xVal}}},
				{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: hex}, {Time: 1, Color: hex}}},
				{Property: animclip.PropertySpriteFrame, Frames: []resource.FrameKey{{Time: 0, Frame: frame}}},
			},
		}
	}
	clips := animclip.ClipMap{
		"origin": mkSample("origin", 0, "#000000", "f_origin"),
		"right":  mkSample("right", 100, "#ff0000", "f_right"),
		"up":     mkSample("up", 200, "#0000ff", "f_up"),
	}
	cap := newTestCapture()
	sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
	if err != nil {
		t.Fatalf("NewStateMachine: %v", err)
	}

	// Inside triangle at (0.25, 0.25): exact barycentric weights (0.5, 0.25, 0.25).
	sm.SetFloat("aim.x", 0.25)
	sm.SetFloat("aim.y", 0.25)
	sm.Update(16 * time.Millisecond)
	if got := cap.nums["x"]; !(math.Abs(got-75) <= 1e-3) {
		t.Fatalf("barycentric x = %v, want 75", got)
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#400040" {
		t.Fatalf("barycentric tint = %s, want #400040", got)
	}
	// Dominant weight is origin (0.5), so discrete frame picks f_origin.
	if got := cap.frames[animclip.PropertySpriteFrame]; got != "f_origin" {
		t.Fatalf("dominant frame = %q, want f_origin", got)
	}

	// Outside convex hull at (1, 1) projects onto hypotenuse midpoint (0.5, 0.5) -> weights (0, 0.5, 0.5).
	sm.SetFloat("aim.x", 1)
	sm.SetFloat("aim.y", 1)
	sm.Update(16 * time.Millisecond)
	if got := cap.nums["x"]; !(math.Abs(got-150) <= 1e-3) {
		t.Fatalf("clamped hull x = %v, want 150", got)
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#800080" {
		t.Fatalf("clamped hull tint = %s, want #800080", got)
	}
}

func TestBlend1DBlendAndDiscreteModes(t *testing.T) {
	raw := `version: 1
entry: move
parameters:
  - name: speed
    type: float
states:
  - name: move
    blend1d:
      param: speed
      mode: blend
      samples:
        - {value: 0, clip: idle}
        - {value: 1, clip: run}
`
	doc, err := animclip.ParseStateMachine([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"idle": &resource.Animation{
			Version: 1, Type: "animation", Name: "idle", Length: 1, Loop: true,
			Tracks: []resource.Track{
				{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 0}}},
				{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 1, Color: "#000000"}}},
			},
		},
		"run": &resource.Animation{
			Version: 1, Type: "animation", Name: "run", Length: 1, Loop: true,
			Tracks: []resource.Track{
				{Property: "x", Keys: []resource.Key{{Time: 0, Value: 100}, {Time: 1, Value: 100}}},
				{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 1, Color: "#ffffff"}}},
			},
		},
	}
	cap := newTestCapture()
	sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
	if err != nil {
		t.Fatalf("NewStateMachine blend1d: %v", err)
	}

	sm.SetFloat("speed", 0.25)
	sm.Update(16 * time.Millisecond)
	if got := cap.nums["x"]; !(math.Abs(got-25) <= 1e-3) {
		t.Fatalf("blend1d x at 0.25 = %v, want 25", got)
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#404040" {
		t.Fatalf("blend1d tint at 0.25 = %s, want #404040", got)
	}

	// Clamps above maximum sample coordinate.
	sm.SetFloat("speed", 3.0)
	sm.Update(16 * time.Millisecond)
	if got := cap.nums["x"]; !(math.Abs(got-100) <= 1e-3) {
		t.Fatalf("blend1d clamped x = %v, want 100", got)
	}

	// Discrete 1D with hysteresis.
	discRaw := `version: 1
entry: move
parameters:
  - name: speed
    type: float
states:
  - name: move
    blend1d:
      param: speed
      mode: discrete
      hysteresis: 0.2
      samples:
        - {value: 0, clip: slow}
        - {value: 1, clip: fast}
`
	discDoc, err := animclip.ParseStateMachine([]byte(discRaw))
	if err != nil {
		t.Fatal(err)
	}
	discClips := animclip.ClipMap{
		"slow": makeFrameClip(t, "slow", []string{"s0", "s1"}, 10, true),
		"fast": makeFrameClip(t, "fast", []string{"f0", "f1"}, 10, true),
	}
	discCap := newTestCapture()
	dsm, err := animclip.NewStateMachine(discDoc, discClips, nil, discCap.binder())
	if err != nil {
		t.Fatal(err)
	}
	if discCap.frames[animclip.PropertySpriteFrame] != "s0" {
		t.Fatalf("initial discrete blend1d frame = %q, want s0", discCap.frames[animclip.PropertySpriteFrame])
	}
	// speed = 0.55 is closer to 1 (dist 0.45) than 0 (dist 0.55), diff 0.10 <= hysteresis 0.2 -> stays on slow.
	dsm.SetFloat("speed", 0.55)
	dsm.Update(10 * time.Millisecond)
	if !strings.HasPrefix(discCap.frames[animclip.PropertySpriteFrame], "s") {
		t.Fatalf("frame inside hysteresis = %q, want s*", discCap.frames[animclip.PropertySpriteFrame])
	}
	// speed = 0.9 switches cleanly to fast.
	dsm.SetFloat("speed", 0.9)
	dsm.Update(10 * time.Millisecond)
	if !strings.HasPrefix(discCap.frames[animclip.PropertySpriteFrame], "f") {
		t.Fatalf("frame after crossing hysteresis = %q, want f*", discCap.frames[animclip.PropertySpriteFrame])
	}
}

func TestTransitionSwitchAtEndSyncXFadeAndPriority(t *testing.T) {
	t.Run("switch atEnd waits for clip end instead of firing immediately", func(t *testing.T) {
		raw := `version: 1
entry: attack
states:
  - {name: attack, clip: attack}
  - {name: idle, clip: idle}
transitions:
  - {from: attack, to: idle, switch: atEnd}
`
		doc, err := animclip.ParseStateMachine([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"attack": makeFrameClip(t, "attack", []string{"a0", "a1"}, 10, false), // 200ms non-looping
			"idle":   makeFrameClip(t, "idle", []string{"i0", "i1"}, 10, true),
		}
		sm, err := animclip.NewStateMachine(doc, clips, nil, animclip.NoopBinder)
		if err != nil {
			t.Fatal(err)
		}
		// Must NOT fire at 50ms or 150ms.
		sm.Update(50 * time.Millisecond)
		if sm.State() != "attack" {
			t.Fatalf("at 50ms state = %q, want attack (switch: atEnd fired early)", sm.State())
		}
		sm.Update(100 * time.Millisecond)
		if sm.State() != "attack" {
			t.Fatalf("at 150ms state = %q, want attack", sm.State())
		}
		// Reaches 200ms clip end -> transitions to idle immediately on that step.
		sm.Update(50 * time.Millisecond)
		if sm.State() != "idle" {
			t.Fatalf("at 200ms state = %q, want idle", sm.State())
		}
	})

	t.Run("switch atEnd on looping clip waits for cycle wrap", func(t *testing.T) {
		raw := `version: 1
entry: walk
parameters:
  - {name: stop, type: bool}
states:
  - {name: walk, clip: walk}
  - {name: idle, clip: idle}
transitions:
  - {from: walk, to: idle, when: stop, switch: atEnd}
`
		doc, err := animclip.ParseStateMachine([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"walk": makeFrameClip(t, "walk", []string{"w0", "w1"}, 10, true), // 200ms looping
			"idle": makeFrameClip(t, "idle", []string{"i0"}, 10, true),
		}
		sm, err := animclip.NewStateMachine(doc, clips, nil, animclip.NoopBinder)
		if err != nil {
			t.Fatal(err)
		}
		sm.SetBool("stop", true)
		sm.Update(100 * time.Millisecond)
		if sm.State() != "walk" {
			t.Fatalf("mid-loop state = %q, want walk", sm.State())
		}
		sm.Update(100 * time.Millisecond) // completes 200ms cycle
		if sm.State() != "idle" {
			t.Fatalf("after loop wrap state = %q, want idle", sm.State())
		}
	})

	t.Run("switch sync preserves normalized clip phase", func(t *testing.T) {
		raw := `version: 1
entry: walk
parameters:
  - {name: fast, type: bool}
states:
  - {name: walk, clip: walk}
  - {name: run, clip: run}
transitions:
  - {from: walk, to: run, when: fast, switch: sync}
`
		doc, err := animclip.ParseStateMachine([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"walk": makeNumericClip("walk", 1.0, true, "", "x", 0, 100), // 1000ms
			"run":  makeNumericClip("run", 0.5, true, "", "x", 0, 100),  // 500ms
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		// Advance walk to 400ms (phase = 0.4).
		sm.Update(400 * time.Millisecond)
		sm.SetBool("fast", true)
		// On next step of 100ms: run starts at 0.4 * 500ms = 200ms, then advances 100ms -> 300ms (phase 0.6 -> x = 60).
		sm.Update(100 * time.Millisecond)
		if sm.State() != "run" {
			t.Fatalf("state = %q, want run", sm.State())
		}
		if got := sm.StateTime(); got != 300*time.Millisecond {
			t.Fatalf("synced StateTime() = %v, want 300ms", got)
		}
		if got := cap.nums["x"]; !(math.Abs(got-60) <= 1e-3) {
			t.Fatalf("synced x = %v, want 60", got)
		}
	})

	t.Run("xfade blends numeric and color tracks and switches discrete frame at midpoint", func(t *testing.T) {
		raw := `version: 1
entry: a
parameters:
  - {name: go, type: bool}
states:
  - {name: a, clip: a}
  - {name: b, clip: b}
transitions:
  - {from: a, to: b, when: go, xfade: 0.2}
`
		doc, err := animclip.ParseStateMachine([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		mk := func(name string, xVal float32, hex, frame string) *resource.Animation {
			return &resource.Animation{
				Version: 1, Type: "animation", Name: name, Length: 1, Loop: true,
				Tracks: []resource.Track{
					{Property: "x", Keys: []resource.Key{{Time: 0, Value: xVal}, {Time: 1, Value: xVal}}},
					{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: hex}, {Time: 1, Color: hex}}},
					{Property: animclip.PropertySpriteFrame, Frames: []resource.FrameKey{{Time: 0, Frame: frame}}},
				},
			}
		}
		clips := animclip.ClipMap{
			"a": mk("a", 0, "#000000", "frame_a"),
			"b": mk("b", 100, "#ffffff", "frame_b"),
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		sm.SetBool("go", true)

		// 50ms of 200ms -> alpha = 0.25: x = 25, tint = #404040, frame still frame_a (< 0.5).
		sm.Update(50 * time.Millisecond)
		if !sm.IsBlending() || !(math.Abs(sm.BlendProgress()-0.25) <= 1e-6) {
			t.Fatalf("IsBlending=%v progress=%v, want true / 0.25", sm.IsBlending(), sm.BlendProgress())
		}
		if !(math.Abs(cap.nums["x"]-25) <= 1e-3) {
			t.Fatalf("x at 0.25 = %v, want 25", cap.nums["x"])
		}
		if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#404040" {
			t.Fatalf("tint at 0.25 = %s, want #404040", got)
		}
		if cap.frames[animclip.PropertySpriteFrame] != "frame_a" {
			t.Fatalf("frame at 0.25 = %q, want frame_a", cap.frames[animclip.PropertySpriteFrame])
		}

		// 100ms of 200ms -> alpha = 0.5: x = 50, tint = #808080, discrete frame switches to frame_b at midpoint.
		sm.Update(50 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-50) <= 1e-3) {
			t.Fatalf("x at 0.50 = %v, want 50", cap.nums["x"])
		}
		if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#808080" {
			t.Fatalf("tint at 0.50 = %s, want #808080", got)
		}
		if cap.frames[animclip.PropertySpriteFrame] != "frame_b" {
			t.Fatalf("frame at 0.50 = %q, want frame_b", cap.frames[animclip.PropertySpriteFrame])
		}

		// 200ms -> alpha = 1.0: x = 100, crossfade finishes.
		sm.Update(100 * time.Millisecond)
		if sm.IsBlending() {
			t.Fatal("expected IsBlending() == false after xfade completes")
		}
		if !(math.Abs(cap.nums["x"]-100) <= 1e-3) {
			t.Fatalf("x at 1.00 = %v, want 100", cap.nums["x"])
		}
	})

	t.Run("higher priority takes precedence over declaration order", func(t *testing.T) {
		raw := `version: 1
entry: idle
parameters:
  - {name: go, type: bool}
states:
  - {name: idle, clip: idle}
  - {name: low, clip: low}
  - {name: high, clip: high}
transitions:
  - {from: idle, to: low, when: go, priority: 1}
  - {from: idle, to: high, when: go, priority: 10}
`
		doc, err := animclip.ParseStateMachine([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"idle": makeFrameClip(t, "idle", []string{"i0"}, 10, true),
			"low":  makeFrameClip(t, "low", []string{"l0"}, 10, true),
			"high": makeFrameClip(t, "high", []string{"h0"}, 10, true),
		}
		sm, err := animclip.NewStateMachine(doc, clips, nil, animclip.NoopBinder)
		if err != nil {
			t.Fatal(err)
		}
		sm.SetBool("go", true)
		sm.Update(16 * time.Millisecond)
		if sm.State() != "high" {
			t.Fatalf("State() = %q, want high (higher priority)", sm.State())
		}
	})
}

func TestNestedStateMachineExecutionExitPropagationAndCycleRejection(t *testing.T) {
	combatDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: windup
parameters:
  - {name: combo, type: bool}
states:
  - {name: windup, clip: windup}
  - {name: strike, clip: strike}
transitions:
  - {from: windup, to: strike, onEnd: true, when: combo}
`))
	if err != nil {
		t.Fatal(err)
	}
	rootDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: idle
parameters:
  - {name: attack, type: trigger}
  - {name: combo, type: bool}
states:
  - {name: idle, clip: idle}
  - {name: combat, states: anim/combat.states.yaml}
transitions:
  - {from: idle, to: combat, when: attack}
  - {from: combat, to: idle, switch: atEnd}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"idle":   makeFrameClip(t, "idle", []string{"i0"}, 10, true),
		"windup": makeFrameClip(t, "windup", []string{"w0", "w1"}, 10, false), // 200ms
		"strike": makeFrameClip(t, "strike", []string{"s0", "s1"}, 10, false), // 200ms
	}
	clips["strike"].Events = []resource.Event{{Time: 0.1, Name: "hit"}}

	// Missing StatesResolver produces a clear error.
	if _, err := animclip.NewStateMachine(rootDoc, clips, nil, animclip.NoopBinder); err == nil || !strings.Contains(err.Error(), "StatesResolver") {
		t.Fatalf("NewStateMachine without StatesResolver err = %v, want StatesResolver error", err)
	}

	states := animclip.StatesMap{
		"anim/root.states.yaml":   rootDoc,
		"anim/combat.states.yaml": combatDoc,
	}
	cap := newTestCapture()
	sm, err := animclip.NewStateMachineWithOptions(rootDoc, clips, nil, cap.binder(), animclip.StateMachineOptions{
		States:   states,
		RootPath: "anim/root.states.yaml",
	})
	if err != nil {
		t.Fatalf("NewStateMachineWithOptions: %v", err)
	}
	var events []string
	sm.OnEvent = func(st, ev string) {
		events = append(events, st+":"+ev)
	}

	sm.SetBool("combo", true)
	sm.Trigger("attack")
	sm.Update(100 * time.Millisecond) // idle -> combat (windup at 100ms)
	if sm.State() != "combat" || sm.ActiveStatePath() != "combat/windup" {
		t.Fatalf("state=%q path=%q, want combat / combat/windup", sm.State(), sm.ActiveStatePath())
	}
	if sm.NestedMachine() == nil || sm.NestedMachine().State() != "windup" {
		t.Fatalf("NestedMachine() = %v", sm.NestedMachine())
	}

	// Complete windup (200ms) -> nested transitions internally to strike; parent must stay in combat!
	sm.Update(100 * time.Millisecond)
	if sm.State() != "combat" || sm.ActiveStatePath() != "combat/strike" {
		t.Fatalf("after windup: state=%q path=%q, want combat / combat/strike", sm.State(), sm.ActiveStatePath())
	}

	// Advance 120ms into strike -> crosses "hit" cue, still in combat/strike.
	sm.Update(120 * time.Millisecond)
	if sm.State() != "combat" || !slices.Equal(events, []string{"combat/strike:hit"}) {
		t.Fatalf("state=%q events=%v, want combat / [combat/strike:hit]", sm.State(), events)
	}

	// Complete strike (remaining 80ms) -> terminal nested state finishes -> exit propagates to parent -> idle!
	sm.Update(80 * time.Millisecond)
	if sm.State() != "idle" || sm.ActiveStatePath() != "idle" {
		t.Fatalf("after nested exit: state=%q path=%q, want idle", sm.State(), sm.ActiveStatePath())
	}

	// Verify SimulateStateMachine runs nested state machine with no stuck states.
	report, err := animclip.SimulateStateMachine(rootDoc, clips, nil, nil, animclip.SimulationOptions{
		Duration: 1 * time.Second,
		States:   states,
		RootPath: "anim/root.states.yaml",
		Script: []animclip.ScriptStep{
			{At: 0, Duration: 600 * time.Millisecond, Bools: map[string]bool{"combo": true}},
			{At: 50 * time.Millisecond, Triggers: []string{"attack"}},
		},
	})
	if err != nil {
		t.Fatalf("SimulateStateMachine nested: %v", err)
	}
	if len(report.StuckStates) != 0 {
		t.Fatalf("nested stuck states = %v, want none", report.StuckStates)
	}
	wantTrace := []string{"idle", "combat", "idle"}
	if !slices.Equal(report.Trace, wantTrace) {
		t.Fatalf("nested trace = %v, want %v", report.Trace, wantTrace)
	}

	// Reject direct and indirect nested cycles.
	t.Run("rejects indirect cycle A -> B -> A", func(t *testing.T) {
		docA, _ := animclip.ParseStateMachine([]byte("version: 1\nentry: sub\nstates:\n  - {name: sub, states: b.states.yaml}\n"))
		docB, _ := animclip.ParseStateMachine([]byte("version: 1\nentry: back\nstates:\n  - {name: back, states: a.states.yaml}\n"))
		cycleStates := animclip.StatesMap{"a.states.yaml": docA, "b.states.yaml": docB}
		_, err := animclip.NewStateMachineWithOptions(docA, clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
			States:   cycleStates,
			RootPath: "a.states.yaml",
		})
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error, got %v", err)
		}
		// Even without RootPath, pointer cycle is still caught.
		_, err = animclip.NewStateMachineWithOptions(docA, clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
			States: cycleStates,
		})
		if err == nil || !strings.Contains(err.Error(), "cycle") {
			t.Fatalf("expected cycle error without RootPath, got %v", err)
		}
	})

	t.Run("rejects excessive nesting depth", func(t *testing.T) {
		deepStates := animclip.StatesMap{}
		for i := 0; i <= animclip.MaxNestedStateMachineDepth+1; i++ {
			name := fmt.Sprintf("m%d.states.yaml", i)
			if i == animclip.MaxNestedStateMachineDepth+1 {
				d, _ := animclip.ParseStateMachine([]byte("version: 1\nentry: leaf\nstates:\n  - {name: leaf, clip: idle}\n"))
				deepStates[name] = d
			} else {
				next := fmt.Sprintf("m%d.states.yaml", i+1)
				d, _ := animclip.ParseStateMachine([]byte("version: 1\nentry: sub\nstates:\n  - {name: sub, states: " + next + "}\n"))
				deepStates[name] = d
			}
		}
		_, err := animclip.NewStateMachineWithOptions(deepStates["m0.states.yaml"], clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
			States:   deepStates,
			RootPath: "m0.states.yaml",
		})
		if err == nil || !strings.Contains(err.Error(), "depth exceeds") {
			t.Fatalf("expected max depth error, got %v", err)
		}
	})
}

func TestLayeredStateMachineReplaceAdditiveAndFilters(t *testing.T) {
	raw := `version: 1
entry: run
parameters:
  - name: flash
    type: trigger
  - name: overlay_w
    type: float
    default: 0.5
  - name: recoil_on
    type: bool
states:
  - name: run
    clip: base_run
layers:
  - name: upper_tint
    weightParam: overlay_w
    mode: replace
    properties: [tint]
    entry: normal
    states:
      - name: normal
        clip: tint_blue
      - name: hit
        clip: tint_red
    transitions:
      - from: normal
        to: hit
        when: flash
      - from: hit
        to: normal
        switch: atEnd
  - name: recoil
    weight: 0.5
    mode: additive
    properties: [x]
    targets: [""]
    entry: rest
    states:
      - name: rest
        clip: recoil_zero
      - name: kick
        clip: recoil_kick
    transitions:
      - from: rest
        to: kick
        when: recoil_on
      - from: kick
        to: rest
        when: '!recoil_on'
`
	doc, err := animclip.ParseStateMachine([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"base_run": &resource.Animation{
			Version: 1, Type: "animation", Name: "base_run", Length: 1, Loop: true,
			Tracks: []resource.Track{
				{Property: "x", Keys: []resource.Key{{Time: 0, Value: 10}, {Time: 1, Value: 10}}},
				{Property: "y", Keys: []resource.Key{{Time: 0, Value: 20}, {Time: 1, Value: 20}}},
				{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 1, Color: "#000000"}}},
				{Property: animclip.PropertySpriteFrame, Frames: []resource.FrameKey{{Time: 0, Frame: "run_0"}}},
			},
		},
		// tint_blue also tries to write y=999, which MUST be filtered out by properties: [tint].
		"tint_blue": &resource.Animation{
			Version: 1, Type: "animation", Name: "tint_blue", Length: 1, Loop: true,
			Tracks: []resource.Track{
				{Property: "y", Keys: []resource.Key{{Time: 0, Value: 999}, {Time: 1, Value: 999}}},
				{Property: animclip.PropertyTint, Colors: []resource.ColorKey{{Time: 0, Color: "#0000ff"}, {Time: 1, Color: "#0000ff"}}},
			},
		},
		"tint_red": makeColorClip("tint_red", 0.2, false, "", animclip.PropertyTint, "#ff0000", "#ff0000"),
		// recoil_zero and recoil_kick also animate target "weapon" x=500, which MUST be filtered out by targets: [""].
		"recoil_zero": makeNumericClip("recoil_zero", 1, true, "", "x", 0, 0),
		"recoil_kick": &resource.Animation{
			Version: 1, Type: "animation", Name: "recoil_kick", Length: 1, Loop: true,
			Tracks: []resource.Track{
				{Target: "", Property: "x", Keys: []resource.Key{{Time: 0, Value: 8}, {Time: 1, Value: 8}}},
				{Target: "weapon", Property: "x", Keys: []resource.Key{{Time: 0, Value: 500}, {Time: 1, Value: 500}}},
			},
		},
	}

	cap := newTestCapture()
	sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
	if err != nil {
		t.Fatalf("NewStateMachine layered: %v", err)
	}
	if sm.LayerCount() != 2 || !slices.Equal(sm.LayerNames(), []string{"upper_tint", "recoil"}) {
		t.Fatalf("layers = %d %v", sm.LayerCount(), sm.LayerNames())
	}
	// Initial pose: base x=10, y=20 (not overwritten by tint_blue's filtered y=999!), tint = lerp(#000000, #0000ff, 0.5) = #000080.
	if !(math.Abs(cap.nums["x"]-10) <= 1e-3) || !(math.Abs(cap.nums["y"]-20) <= 1e-3) {
		t.Fatalf("initial x=%v y=%v, want 10, 20", cap.nums["x"], cap.nums["y"])
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#000080" {
		t.Fatalf("initial layered tint = %s, want #000080", got)
	}

	var layerTransitions []string
	sm.OnLayerTransition = func(layer, from, to string) {
		layerTransitions = append(layerTransitions, layer+":"+from+"->"+to)
	}

	// Trigger hit flash on upper_tint and enable additive recoil (x = 10 + 8*0.5 = 14; weapon.x filtered out).
	sm.Trigger("flash")
	sm.SetBool("recoil_on", true)
	sm.Update(100 * time.Millisecond)
	if sm.LayerState("upper_tint") != "hit" || sm.LayerState("recoil") != "kick" {
		t.Fatalf("layer states = %q, %q; want hit, kick", sm.LayerState("upper_tint"), sm.LayerState("recoil"))
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#800000" {
		t.Fatalf("hit flash tint at w=0.5 = %s, want #800000", got)
	}
	if !(math.Abs(cap.nums["x"]-14) <= 1e-3) {
		t.Fatalf("additive recoil x = %v, want 14", cap.nums["x"])
	}
	if _, leaked := cap.nums["weapon.x"]; leaked {
		t.Fatalf("filtered target weapon.x leaked into output: %v", cap.nums["weapon.x"])
	}

	// SetLayerWeight overrides dynamic weight immediately.
	sm.SetLayerWeight("upper_tint", 1.0)
	if sm.LayerWeight("upper_tint") != 1.0 {
		t.Fatalf("LayerWeight = %v, want 1", sm.LayerWeight("upper_tint"))
	}
	if got := animclip.FormatColor(cap.colors[animclip.PropertyTint]); got != "#ff0000" {
		t.Fatalf("tint after SetLayerWeight(1) = %s, want #ff0000", got)
	}

	// Finish hit clip (remaining 100ms) -> upper_tint transitions hit -> normal via switch: atEnd.
	sm.Update(100 * time.Millisecond)
	if sm.LayerState("upper_tint") != "normal" {
		t.Fatalf("upper_tint after atEnd = %q, want normal", sm.LayerState("upper_tint"))
	}
	wantLT := []string{"upper_tint:normal->hit", "recoil:rest->kick", "upper_tint:hit->normal"}
	if !slices.Equal(layerTransitions, wantLT) {
		t.Fatalf("OnLayerTransition = %v, want %v", layerTransitions, wantLT)
	}
}

func TestNewAnimatorWithNestedStateMachine(t *testing.T) {
	subDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: sub_idle
states:
  - {name: sub_idle, clip: anim/knight_idle.animation.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	rootDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: nested_idle
states:
  - {name: nested_idle, states: anim/sub.states.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID:     "knight",
				Sprite: &sceneformat.SpriteRef{Atlas: "knight", Frame: "idle_0"},
				Components: map[string]any{
					sceneformat.AnimatorComponentName: map[string]any{
						"states": "anim/root.states.yaml",
					},
				},
			}},
		}},
	}
	built, err := sceneformat.Build(sceneDoc, sceneformat.AtlasMap{"knight": knightTestAtlas()})
	if err != nil {
		t.Fatal(err)
	}
	sm, err := animclip.NewAnimator(built, "knight", animclip.StatesMap{
		"anim/root.states.yaml": rootDoc,
		"anim/sub.states.yaml":  subDoc,
	}, knightTestClips(t), nil)
	if err != nil {
		t.Fatalf("NewAnimator nested: %v", err)
	}
	if sm.ActiveStatePath() != "nested_idle/sub_idle" {
		t.Fatalf("ActiveStatePath() = %q, want nested_idle/sub_idle", sm.ActiveStatePath())
	}
	sm.Update(200 * time.Millisecond)
	if got := built.Object("knight").Sprite.Frame.Name; got != "idle_1" {
		t.Fatalf("sprite frame from nested clip = %q, want idle_1", got)
	}
}

func TestNestedInternalLoopingAtEndDoesNotLeakToParent(t *testing.T) {
	subDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: loop_a
parameters:
  - {name: step_next, type: bool}
states:
  - {name: loop_a, clip: loop_a}
  - {name: fin, clip: fin}
transitions:
  - {from: loop_a, to: fin, when: step_next, switch: atEnd}
`))
	if err != nil {
		t.Fatal(err)
	}
	rootDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: sub
parameters:
  - {name: step_next, type: bool}
states:
  - {name: sub, states: sub.states.yaml}
  - {name: idle, clip: idle}
transitions:
  - {from: sub, to: idle, switch: atEnd}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"loop_a": makeFrameClip(t, "loop_a", []string{"a0", "a1"}, 10, true), // 200ms looping
		"fin":    makeFrameClip(t, "fin", []string{"f0", "f1"}, 10, false),   // 200ms non-looping
		"idle":   makeFrameClip(t, "idle", []string{"i0"}, 10, true),
	}
	sm, err := animclip.NewStateMachineWithOptions(rootDoc, clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
		States:   animclip.StatesMap{"sub.states.yaml": subDoc},
		RootPath: "root.states.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}

	sm.SetBool("step_next", true)
	// Advance 200ms: loop_a wraps and internally transitions to fin via switch: atEnd.
	// The consumed internal loop wrap must NOT leak to the parent and prematurely exit sub -> idle!
	sm.Update(200 * time.Millisecond)
	if sm.State() != "sub" || sm.ActiveStatePath() != "sub/fin" {
		t.Fatalf("after internal loop_a->fin: state=%q path=%q, want sub / sub/fin", sm.State(), sm.ActiveStatePath())
	}

	// Only once fin finishes (200ms later) does sub exit to idle.
	sm.Update(100 * time.Millisecond)
	if sm.State() != "sub" {
		t.Fatalf("mid-fin state = %q, want sub", sm.State())
	}
	sm.Update(100 * time.Millisecond)
	if sm.State() != "idle" {
		t.Fatalf("after fin finished state = %q, want idle", sm.State())
	}
}

func TestOverlayLayerNestedPendingTriggerSurvivesParentStep(t *testing.T) {
	subDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: swing
parameters:
  - {name: followup, type: trigger}
states:
  - {name: swing, clip: swing}
  - {name: recovery, clip: recovery}
transitions:
  - {from: swing, to: recovery, when: followup}
`))
	if err != nil {
		t.Fatal(err)
	}
	rootDoc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: run
parameters:
  - {name: followup, type: trigger}
states:
  - {name: run, clip: run}
layers:
  - name: upper
    entry: combat
    states:
      - {name: combat, states: upper_combat.states.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	swingClip := makeNumericClip("swing", 0.2, true, "arm", "rotation", 0, 1)
	swingClip.Events = []resource.Event{{Time: 0.05, Name: "chain"}}
	clips := animclip.ClipMap{
		"run":      makeNumericClip("run", 1, true, "", "x", 0, 10),
		"swing":    swingClip,
		"recovery": makeNumericClip("recovery", 0.2, true, "arm", "rotation", 2, 2),
	}
	sm, err := animclip.NewStateMachineWithOptions(rootDoc, clips, nil, animclip.NoopBinder, animclip.StateMachineOptions{
		States:   animclip.StatesMap{"upper_combat.states.yaml": subDoc},
		RootPath: "root.states.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Cue event inside overlay layer's nested sub-machine triggers "followup" mid-Update.
	var gotEvents []string
	sm.OnEvent = func(st, ev string) {
		gotEvents = append(gotEvents, st+":"+ev)
		if ev == "chain" {
			sm.Trigger("followup")
		}
	}

	// Step 1: crosses 50ms cue -> pulses "followup"; parent defer must NOT wipe it from the active overlay nested machine!
	sm.Update(60 * time.Millisecond)
	if !slices.Equal(gotEvents, []string{"upper:combat/swing:chain"}) {
		t.Fatalf("events = %v, want [upper:combat/swing:chain]", gotEvents)
	}

	// Step 2: overlay nested sub-machine consumes latched "followup" and transitions swing -> recovery.
	sm.Update(20 * time.Millisecond)
	// Confirm recovery clip is now active by checking that another 60ms does NOT fire "chain" again.
	sm.Update(60 * time.Millisecond)
	if len(gotEvents) != 1 {
		t.Fatalf("swing kept firing after followup trigger (trigger was wiped by parent defer): events=%v", gotEvents)
	}
}

func TestBlend2DBlendModeEdgeCasesAndSmallScale(t *testing.T) {
	mkVal := func(name string, xVal float32) *resource.Animation {
		return makeNumericClip(name, 1, true, "", "x", xVal, xVal)
	}

	t.Run("1-sample", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d: {x: px, y: py, mode: blend, samples: [{x: 2, y: 3, clip: c0}]}
`))
		if err != nil {
			t.Fatal(err)
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, animclip.ClipMap{"c0": mkVal("c0", 42)}, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		sm.SetFloat("px", -10)
		sm.SetFloat("py", 99)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-42) <= 1e-6) {
			t.Fatalf("1-sample x = %v, want 42", cap.nums["x"])
		}
	})

	t.Run("2-sample", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d:
      x: px
      y: py
      mode: blend
      samples:
        - {x: 0, y: 0, clip: c0}
        - {x: 2, y: 0, clip: c1}
`))
		if err != nil {
			t.Fatal(err)
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, animclip.ClipMap{"c0": mkVal("c0", 0), "c1": mkVal("c1", 100)}, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		sm.SetFloat("px", 0.5)
		sm.SetFloat("py", 5)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-25) <= 1e-3) {
			t.Fatalf("2-sample x = %v, want 25", cap.nums["x"])
		}
	})

	t.Run("collinear 3 samples", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d:
      x: px
      y: py
      mode: blend
      samples:
        - {x: 0, y: 0, clip: c0}
        - {x: 1, y: 1, clip: c1}
        - {x: 2, y: 2, clip: c2}
`))
		if err != nil {
			t.Fatal(err)
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, animclip.ClipMap{
			"c0": mkVal("c0", 0), "c1": mkVal("c1", 100), "c2": mkVal("c2", 300),
		}, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		sm.SetFloat("px", 1.5)
		sm.SetFloat("py", 1.5)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-200) <= 1e-3) {
			t.Fatalf("collinear x at (1.5,1.5) = %v, want 200", cap.nums["x"])
		}
	})

	t.Run("duplicate coordinates split weight equally", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d:
      x: px
      y: py
      mode: blend
      samples:
        - {x: 0, y: 0, clip: c0}
        - {x: 0, y: 0, clip: c1}
        - {x: 1, y: 0, clip: c2}
        - {x: 0, y: 1, clip: c3}
`))
		if err != nil {
			t.Fatal(err)
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, animclip.ClipMap{
			"c0": mkVal("c0", 0), "c1": mkVal("c1", 100), "c2": mkVal("c2", 200), "c3": mkVal("c3", 300),
		}, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		sm.SetFloat("px", 0)
		sm.SetFloat("py", 0)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-50) <= 1e-3) {
			t.Fatalf("coincident samples x = %v, want 50", cap.nums["x"])
		}
	})

	t.Run("8-direction plus center grid", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d:
      x: px
      y: py
      mode: blend
      samples:
        - {x: 0, y: 0, clip: center}
        - {x: 1, y: 0, clip: e}
        - {x: 1, y: 1, clip: ne}
        - {x: 0, y: 1, clip: n}
        - {x: -1, y: 1, clip: nw}
        - {x: -1, y: 0, clip: w}
        - {x: -1, y: -1, clip: sw}
        - {x: 0, y: -1, clip: s}
        - {x: 1, y: -1, clip: se}
`))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"center": mkVal("center", 0),
			"e":      mkVal("e", 100),
			"ne":     mkVal("ne", 200),
			"n":      mkVal("n", 300),
			"nw":     mkVal("nw", 400),
			"w":      mkVal("w", 500),
			"sw":     mkVal("sw", 600),
			"s":      mkVal("s", 700),
			"se":     mkVal("se", 800),
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		// Exact center hit must return 0.
		sm.SetFloat("px", 0)
		sm.SetFloat("py", 0)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-0) <= 1e-3) {
			t.Fatalf("center x = %v, want 0", cap.nums["x"])
		}
		// Midpoint between center(0,0) and e(1,0) must return 50.
		sm.SetFloat("px", 0.5)
		sm.SetFloat("py", 0)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-50) <= 1e-3) {
			t.Fatalf("midpoint center-e x = %v, want 50", cap.nums["x"])
		}
		// Point inside (center, e, ne) triangle at (0.5, 0.25): barycentric (0.5, 0.25, 0.25) -> 0*0.5 + 100*0.25 + 200*0.25 = 75.
		sm.SetFloat("px", 0.5)
		sm.SetFloat("py", 0.25)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-75) <= 1e-3) {
			t.Fatalf("8-dir quadrant x = %v, want 75", cap.nums["x"])
		}
	})

	t.Run("small coordinate scale 0.001 triangulates interior sample accurately", func(t *testing.T) {
		// 4 outer corners at span 0.001 plus an interior center sample (0, 0).
		// Without coordinate normalization, the circumcircle determinant scales as span^4 (~1e-12) and drops the center vertex.
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: b
parameters: [{name: px, type: float}, {name: py, type: float}]
states:
  - name: b
    blend2d:
      x: px
      y: py
      mode: blend
      samples:
        - {x: 0.001, y: 0, clip: r}
        - {x: -0.001, y: 0, clip: l}
        - {x: 0, y: 0.001, clip: u}
        - {x: 0, y: -0.001, clip: d}
        - {x: 0, y: 0, clip: center}
`))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"r":      mkVal("r", 100),
			"l":      mkVal("l", 100),
			"u":      mkVal("u", 100),
			"d":      mkVal("d", 100),
			"center": mkVal("center", 0),
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		// Query (0.00025, 0.00025) lies inside (center, r, u) with barycentric weights (0.5, 0.25, 0.25) -> x = 50.
		sm.SetFloat("px", 0.00025)
		sm.SetFloat("py", 0.00025)
		sm.Update(16 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-50) <= 1e-2) {
			t.Fatalf("small-scale interior x = %v, want 50 (interior center sample must be triangulated)", cap.nums["x"])
		}
	})
}

func TestBlendModeLoopingTimeZeroCueEvents(t *testing.T) {
	doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: move
parameters:
  - {name: speed, type: float}
states:
  - name: move
    blend1d:
      param: speed
      mode: blend
      samples:
        - {value: 0, clip: a}
        - {value: 1, clip: b}
`))
	if err != nil {
		t.Fatal(err)
	}
	clipA := makeNumericClip("a", 0.2, true, "", "x", 0, 10)
	clipA.Events = []resource.Event{
		{Time: 0, Name: "beat"},
		{Time: 0.1, Name: "mid"},
	}
	clipB := makeNumericClip("b", 0.2, true, "", "x", 10, 20)
	clips := animclip.ClipMap{"a": clipA, "b": clipB}

	// Exact-divisor steps (100ms on a 200ms clip) across 3 full loops.
	t.Run("exact divisor steps", func(t *testing.T) {
		sm, err := animclip.NewStateMachine(doc, clips, nil, animclip.NoopBinder)
		if err != nil {
			t.Fatal(err)
		}
		var events []string
		sm.OnEvent = func(_, ev string) { events = append(events, ev) }
		for range 6 { // 600ms = 3 loops
			sm.Update(100 * time.Millisecond)
		}
		want := []string{"beat", "mid", "beat", "mid", "beat", "mid"}
		if !slices.Equal(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})

	// Wrap-crossing steps (150ms on a 200ms clip) across 3 loops.
	t.Run("wrap crossing steps", func(t *testing.T) {
		sm, err := animclip.NewStateMachine(doc, clips, nil, animclip.NoopBinder)
		if err != nil {
			t.Fatal(err)
		}
		var events []string
		sm.OnEvent = func(_, ev string) { events = append(events, ev) }
		for range 4 { // 600ms = 3 loops
			sm.Update(150 * time.Millisecond)
		}
		want := []string{"beat", "mid", "beat", "mid", "beat", "mid"}
		if !slices.Equal(events, want) {
			t.Fatalf("events = %v, want %v", events, want)
		}
	})
}

func TestDiscreteSwitchFromLoopingToNonLoopingSyncsPhase(t *testing.T) {
	doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: blend
parameters:
  - {name: mode, type: float}
states:
  - name: blend
    blend1d:
      param: mode
      mode: discrete
      samples:
        - {value: 0, clip: loop_clip}
        - {value: 1, clip: oneshot_clip}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"loop_clip":    makeNumericClip("loop_clip", 1.0, true, "", "x", 0, 100),
		"oneshot_clip": makeNumericClip("oneshot_clip", 1.0, false, "", "x", 0, 100),
	}
	cap := newTestCapture()
	sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
	if err != nil {
		t.Fatal(err)
	}
	// Advance looping sample to phase 0.5 (500ms).
	sm.Update(500 * time.Millisecond)
	// Switch to non-looping sample and step 100ms -> should sync to 0.5 and advance to 0.6 (x = 60), NOT reset to 0.1!
	sm.SetFloat("mode", 1)
	sm.Update(100 * time.Millisecond)
	if !(math.Abs(cap.nums["x"]-60) <= 1e-3) {
		t.Fatalf("x after looping->non-looping switch = %v, want 60", cap.nums["x"])
	}
}

func TestXFadeInterruptionAndMidCrossfadeSetStateCallback(t *testing.T) {
	t.Run("interrupt A->B with B->C and B->A smoothly from frozen pose", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: a
parameters:
  - {name: to_b, type: trigger}
  - {name: to_c, type: trigger}
  - {name: to_a, type: trigger}
states:
  - {name: a, clip: a}
  - {name: b, clip: b}
  - {name: c, clip: c}
transitions:
  - {from: a, to: b, when: to_b, xfade: 0.2}
  - {from: b, to: c, when: to_c, xfade: 0.2}
  - {from: b, to: a, when: to_a, xfade: 0.2}
`))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"a": makeNumericClip("a", 1, true, "", "x", 0, 0),
			"b": makeNumericClip("b", 1, true, "", "x", 100, 100),
			"c": makeNumericClip("c", 1, true, "", "x", 200, 200),
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}

		// Start A->B (200ms), advance 100ms -> x = 50.
		sm.Trigger("to_b")
		sm.Update(100 * time.Millisecond)
		if !(math.Abs(cap.nums["x"]-50) <= 1e-3) {
			t.Fatalf("mid A->B x = %v, want 50", cap.nums["x"])
		}

		// Interrupt B->C (200ms) from frozen x=50, advance 100ms -> halfway between 50 and 200 = 125.
		sm.Trigger("to_c")
		sm.Update(100 * time.Millisecond)
		if sm.State() != "c" || !sm.IsBlending() {
			t.Fatalf("state=%q blending=%v, want c / true", sm.State(), sm.IsBlending())
		}
		if !(math.Abs(cap.nums["x"]-125) <= 1e-3) {
			t.Fatalf("interrupted B->C x = %v, want 125", cap.nums["x"])
		}

		// Reset and test A->B interrupted back to B->A from frozen x=50 -> halfway back to 0 = 25.
		sm.Reset()
		sm.Trigger("to_b")
		sm.Update(100 * time.Millisecond)
		sm.Trigger("to_a")
		sm.Update(100 * time.Millisecond)
		if sm.State() != "a" || !(math.Abs(cap.nums["x"]-25) <= 1e-3) {
			t.Fatalf("interrupted B->A state=%q x=%v, want a / 25", sm.State(), cap.nums["x"])
		}
	})

	t.Run("SetState and SetLayerState flush pose before firing transition callbacks", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: a
states:
  - {name: a, clip: a}
  - {name: b, clip: b}
layers:
  - name: fx
    entry: off
    properties: [y]
    states:
      - {name: off, clip: y0}
      - {name: on, clip: y50}
`))
		if err != nil {
			t.Fatal(err)
		}
		clips := animclip.ClipMap{
			"a":   makeNumericClip("a", 1, true, "", "x", 10, 10),
			"b":   makeNumericClip("b", 1, true, "", "x", 99, 99),
			"y0":  makeNumericClip("y0", 1, true, "", "y", 0, 0),
			"y50": makeNumericClip("y50", 1, true, "", "y", 50, 50),
		}
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, clips, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		var seenX, seenY float64
		sm.OnTransition = func(_, _ string) { seenX = cap.nums["x"] }
		sm.OnLayerTransition = func(_, _, _ string) { seenY = cap.nums["y"] }

		sm.SetState("b")
		if seenX != 99 {
			t.Fatalf("OnTransition saw x=%v, want 99 (flushed before callback)", seenX)
		}
		sm.SetLayerState("fx", "on")
		if seenY != 50 {
			t.Fatalf("OnLayerTransition saw y=%v, want 50 (flushed before callback)", seenY)
		}
	})

	t.Run("fromState cue calling SetState mid-crossfade does not advance stale target", func(t *testing.T) {
		doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: a
parameters:
  - {name: go, type: trigger}
states:
  - {name: a, clip: a}
  - {name: b, clip: b}
  - {name: c, clip: c}
transitions:
  - {from: a, to: b, when: go, xfade: 0.2}
`))
		if err != nil {
			t.Fatal(err)
		}
		clipA := makeNumericClip("a", 0.2, true, "", "x", 0, 0)
		clipA.Events = []resource.Event{{Time: 0.05, Name: "abort"}}
		clipB := makeNumericClip("b", 0.2, true, "", "x", 50, 50)
		clipB.Events = []resource.Event{{Time: 0.05, Name: "b_cue"}}
		clipC := makeNumericClip("c", 0.2, true, "", "x", 99, 99)
		cap := newTestCapture()
		sm, err := animclip.NewStateMachine(doc, animclip.ClipMap{"a": clipA, "b": clipB, "c": clipC}, nil, cap.binder())
		if err != nil {
			t.Fatal(err)
		}
		var bFired bool
		sm.OnEvent = func(_, ev string) {
			if ev == "abort" {
				sm.SetState("c")
			}
			if ev == "b_cue" {
				bFired = true
			}
		}
		sm.Trigger("go")
		sm.Update(100 * time.Millisecond)
		if sm.State() != "c" || sm.IsBlending() {
			t.Fatalf("state=%q blending=%v, want c / false", sm.State(), sm.IsBlending())
		}
		if bFired {
			t.Fatal("stale crossfade target b advanced and fired cue after fromState called SetState(c)")
		}
		if cap.nums["x"] != 99 {
			t.Fatalf("x = %v, want 99", cap.nums["x"])
		}
	})
}

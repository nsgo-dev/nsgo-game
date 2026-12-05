package resource_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
)

func TestAnimationAdvancedTracks(t *testing.T) {
	a, err := resource.ParseAs[*resource.Animation]([]byte("type: animation\nversion: 1\nlength: 1\ntracks:\n  - {property: tint, colors: [{time: 0, color: \"#ffffff\"}, {time: 0.05, color: \"#ff4040\"}, {time: 0.2, color: \"#ffffff\"}]}\n  - property: y\n    keys:\n      - {time: 0, value: 0, interp: bezier, out: [0.1, -12]}\n      - {time: 0.4, value: 0, in: [-0.1, -12]}\nevents:\n  - {time: 0.2, name: hit, args: {dir: left, count: 2}}\nsounds:\n  - {time: 0.3, sound: sounds/hit.sound.yaml}\nclips:\n  - {time: 0.4, target: weapon, clip: anims/glow.animation.yaml}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Events[0].Args["dir"] != "left" || len(a.Sounds) != 1 || len(a.Clips) != 1 {
		t.Fatal("advanced tracks missing")
	}
	if !a.Tracks[0].IsColorTrack() || len(a.Tracks[0].Colors) != 3 {
		t.Fatalf("color track = %+v, want 3 color keys", a.Tracks[0])
	}
	// Deterministic canonical YAML round-trip.
	enc1, err := resource.Encode(a)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	reparsed, err := resource.ParseAs[*resource.Animation](enc1)
	if err != nil {
		t.Fatalf("ParseAs reparsed: %v", err)
	}
	enc2, err := resource.Encode(reparsed)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n%s\nvs\n%s", enc1, enc2)
	}
}

func TestAnimationColorTrackEvalAndSample(t *testing.T) {
	a, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - target: hero
    property: tint
    colors:
      - {time: 0, color: "#ffffff"}
      - {time: 0.05, color: "#ff4040"}
      - {time: 0.2, color: "#ffffff"}
`))
	if err != nil {
		t.Fatal(err)
	}
	wantStart, _ := core.ParseColor("#ffffff")
	wantFlash, _ := core.ParseColor("#ff4040")
	if got := a.Tracks[0].EvalColor(0); got != wantStart {
		t.Fatalf("EvalColor(0) = %#x, want %#x", got, wantStart)
	}
	if got := a.Tracks[0].EvalColor(0.05); got != wantFlash {
		t.Fatalf("EvalColor(0.05) = %#x, want %#x", got, wantFlash)
	}
	// Midpoint between #ffffff (255,255,255,255) and #ff4040 (255,64,64,255) -> (255,160,160,255).
	gotMid := a.Tracks[0].EvalColor(0.025)
	wantMid := core.Color(0xffa0a0ff)
	if gotMid != wantMid {
		t.Fatalf("EvalColor(0.025) = %#08x, want %#08x", gotMid, wantMid)
	}
	var sampled core.Color
	a.SampleColors(0.05, func(target, prop string, c core.Color) {
		if target == "hero" && prop == "tint" {
			sampled = c
		}
	})
	if sampled != wantFlash {
		t.Fatalf("SampleColors(0.05) = %#08x, want %#08x", sampled, wantFlash)
	}

	// Overshoot ease clamps channels cleanly to [0, 255].
	cOvershoot := resource.LerpColor(core.RGB(0x000000), core.RGB(0xffffff), 1.5)
	if cOvershoot != core.RGB(0xffffff) {
		t.Fatalf("LerpColor overshoot high = %#08x, want white", cOvershoot)
	}
	cUndershoot := resource.LerpColor(core.RGB(0x000000), core.RGB(0xffffff), -0.5)
	if cUndershoot != core.RGB(0x000000) {
		t.Fatalf("LerpColor overshoot low = %#08x, want black", cUndershoot)
	}
	// Infinite progress on equal channels must not produce 0 * Inf = NaN corruption.
	cInf := resource.LerpColor(core.Color(0x804020ff), core.Color(0x80ff20ff), math.Inf(1))
	if cInf != core.Color(0x80ff20ff) {
		t.Fatalf("LerpColor(+Inf) = %#08x, want 0x80ff20ff", cInf)
	}
	cNegInf := resource.LerpColor(core.Color(0x804020ff), core.Color(0x80ff20ff), math.Inf(-1))
	if cNegInf != core.Color(0x800020ff) {
		t.Fatalf("LerpColor(-Inf) = %#08x, want 0x800020ff", cNegInf)
	}
}

func TestAnimationBezierHandlesEvalAndDegenerateGuards(t *testing.T) {
	a, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: y
    keys:
      - {time: 0, value: 0, interp: bezier, out: [0.1, -12]}
      - {time: 0.4, value: 0, in: [-0.1, -12]}
`))
	if err != nil {
		t.Fatal(err)
	}
	tr := &a.Tracks[0]
	if got := tr.Eval(0); got != 0 {
		t.Fatalf("Eval(0) = %v, want 0", got)
	}
	// Symmetric handles: at t = 0.2, s = 0.5 -> B(0.5) = 3*(0.25)*(0.5)*(-12)*2 = -9.
	if got := tr.Eval(0.2); math.Abs(float64(got)-(-9)) > 1e-4 {
		t.Fatalf("Eval(0.2) = %v, want -9", got)
	}
	if got := tr.Eval(0.4); got != 0 {
		t.Fatalf("Eval(0.4) = %v, want 0", got)
	}
	// Asymmetric sample point t = 0.1 must match analytical B_y(s) where B_x(s) = 0.1.
	gotQ := float64(tr.Eval(0.1))
	if math.IsNaN(gotQ) || gotQ >= 0 || gotQ <= -9 {
		t.Fatalf("Eval(0.1) = %v, want strictly between -9 and 0", gotQ)
	}

	// Degenerate zero-slope tangent at s=0.5: x1=1, x2=0 -> X'(0.5)=0.
	outFull := [2]float32{1, 10}
	inFull := [2]float32{-1, -10}
	mid := resource.EvalBezierSegment(1, 0, 100, &outFull, &inFull, 0.5)
	if math.IsNaN(mid) || math.IsInf(mid, 0) || math.Abs(mid-50) > 1e-5 {
		t.Fatalf("degenerate midpoint = %v, want 50", mid)
	}
	// Zero handles [0, 0] degrade cleanly to linear interpolation.
	zero := [2]float32{0, 0}
	lin := resource.EvalBezierSegment(1, 10, 50, &zero, &zero, 0.25)
	if math.Abs(lin-20) > 1e-5 {
		t.Fatalf("zero-handle Bezier(0.25) = %v, want 20", lin)
	}
	// Non-finite handles passed directly to EvalBezierSegment never produce NaN/Inf.
	badHandle := [2]float32{float32(math.NaN()), float32(math.Inf(1))}
	safe := resource.EvalBezierSegment(1, 0, 10, &badHandle, &badHandle, 0.5)
	if math.IsNaN(safe) || math.IsInf(safe, 0) {
		t.Fatalf("non-finite handle produced %v", safe)
	}
}

func TestOldClipsRoundTripByteForByte(t *testing.T) {
	for _, name := range []string{"torch_flicker.animation.yaml", "hero_walk.animation.yaml"} {
		t.Run(name, func(t *testing.T) {
			raw := readTestdata(t, name)
			clip, err := resource.ParseAs[*resource.Animation](raw)
			if err != nil {
				t.Fatalf("ParseAs(%s): %v", name, err)
			}
			got, err := resource.Encode(clip)
			if err != nil {
				t.Fatalf("Encode(%s): %v", name, err)
			}
			if !bytes.Equal(raw, got) {
				t.Fatalf("%s round-trip changed bytes:\nwant:\n%s\ngot:\n%s", name, raw, got)
			}
		})
	}
}

func TestAnimationAdvancedTracksRefuseInvalidKeys(t *testing.T) {
	const head = "type: animation\nversion: 1\nlength: 1\n"
	for _, tc := range []struct{ name, body, field string }{
		{"NestedArg", "events:\n  - {time: 0.2, name: hit, args: {dir: {x: 1}}}\n", "events[0].args.dir"},
		{"NullArg", "events:\n  - {time: 0.2, name: hit, args: {dir: null}}\n", "events[0].args.dir"},
		{"SoundAfterEnd", "sounds:\n  - {time: 2, sound: sounds/hit.sound.yaml}\n", "sounds[0].time"},
		{"SoundsOutOfOrder", "sounds:\n  - {time: 0.5, sound: a.sound.yaml}\n  - {time: 0.1, sound: b.sound.yaml}\n", "sounds[1].time"},
		{"SoundEscapesProject", "sounds:\n  - {time: 0.5, sound: ../hit.sound.yaml}\n", "sounds[0].sound"},
		{"EmptyClip", "clips:\n  - {time: 0.5, target: weapon}\n", "clips[0].clip"},
		{"NegativeClipTime", "clips:\n  - {time: -1, clip: anims/glow.animation.yaml}\n", "clips[0].time"},
		{"BadColorValue", "tracks:\n  - {property: tint, colors: [{time: 0, color: notacolor}]}\n", "tracks[0].colors[0].color"},
		{"ColorsOutOfOrder", "tracks:\n  - {property: tint, colors: [{time: 0.5, color: \"#ffffff\"}, {time: 0.2, color: \"#000000\"}]}\n", "tracks[0].colors[1].time"},
		{"ColorBezierInterp", "tracks:\n  - {property: tint, colors: [{time: 0, color: \"#ffffff\", interp: bezier}]}\n", "tracks[0].colors[0].interp"},
		{"ColorsAndKeysCombined", "tracks:\n  - {property: tint, keys: [{time: 0, value: 0}], colors: [{time: 0, color: \"#ffffff\"}]}\n", "tracks[0]"},
		{"BezierOutNegativeDT", "tracks:\n  - {property: x, keys: [{time: 0, value: 0, interp: bezier, out: [-0.1, 0]}, {time: 1, value: 1}]}\n", "tracks[0].keys[0].out"},
		{"BezierOutPastNextKey", "tracks:\n  - {property: x, keys: [{time: 0, value: 0, interp: bezier, out: [1.1, 0]}, {time: 1, value: 1}]}\n", "tracks[0].keys[0].out"},
		{"BezierInPositiveDT", "tracks:\n  - {property: x, keys: [{time: 0, value: 0, interp: bezier}, {time: 1, value: 1, in: [0.1, 0]}]}\n", "tracks[0].keys[1].in"},
		{"BezierInBeforePrevKey", "tracks:\n  - {property: x, keys: [{time: 0, value: 0, interp: bezier}, {time: 1, value: 1, in: [-1.1, 0]}]}\n", "tracks[0].keys[1].in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte(head + tc.body))
			e, ok := loaderr.As(err)
			if !ok || e.Field != tc.field {
				t.Fatalf("Parse err = %v, want a *loaderr.Error at %s", err, tc.field)
			}
		})
	}

	// Programmatic NaN/Inf guards on Bezier handles and event args.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name string
		anim *resource.Animation
	}{
		{"NaNOutHandle", &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpBezier, Out: &[2]float32{nan, 0}}, {Time: 1, Value: 1}}}}}},
		{"InfInHandle", &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpBezier}, {Time: 1, Value: 1, In: &[2]float32{0, inf}}}}}}},
		{"NaNEventArg", &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Events: []resource.Event{{Time: 0.1, Name: "e", Args: map[string]any{"x": math.NaN()}}}}},
		{"InfEventArg", &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Events: []resource.Event{{Time: 0.1, Name: "e", Args: map[string]any{"x": math.Inf(-1)}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.anim.Validate(); err == nil {
				t.Fatalf("%s: Validate() = nil, want error", tc.name)
			}
		})
	}
}

func TestBezierIsValidForKeysButDoesNotEaseOnItsOwn(t *testing.T) {
	if !resource.InterpBezier.Valid() {
		t.Fatal("bezier must be a valid key interp")
	}
	if resource.InterpBezier.Eases() {
		t.Fatal("bezier needs key handles, so it must not ease on its own")
	}
	for _, in := range resource.Interps() {
		if in != resource.InterpBezier && !in.Eases() {
			t.Fatalf("%q must ease on its own", in)
		}
	}
	if resource.Interp("nope").Eases() {
		t.Fatal("unknown interp eases")
	}
}

func TestAnimationTrackNoiseDeterministic(t *testing.T) {
	a, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 4
tracks:
  - property: x
    keys: [{time: 0, value: 1}, {time: 4, value: 2}]
    noise: {amplitude: 0.2, frequency: 1.5, seed: 7, octaves: 3}
`))
	if err != nil {
		t.Fatal(err)
	}
	tr := &a.Tracks[0]
	for _, tm := range []float32{0, .1, .5, 1, 2, 3.5, 4, .5, .1} {
		v := tr.Eval(tm)
		var sampled float32
		a.Sample(tm, func(_, _ string, value float32) { sampled = value })
		if sampled != v {
			t.Fatalf("Sample(%v)=%v, Eval=%v", tm, sampled, v)
		}
		base := float32(1) + (float32(2-1) * min(max(tm/4, 0), 1))
		if d := v - base; d < -.200001 || d > .200001 {
			t.Fatalf("noise offset %v outside amplitude", d)
		}
	}
	zero, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys: [{time: 0, value: 0}]
    noise: {amplitude: 1, frequency: 1, seed: 3}
`))
	if err != nil {
		t.Fatal(err)
	}
	one, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1
tracks:
  - property: x
    keys: [{time: 0, value: 0}]
    noise: {amplitude: 1, frequency: 1, seed: 3, octaves: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tm := range []float32{0, .2, .8} {
		if got, want := zero.Tracks[0].Eval(tm), one.Tracks[0].Eval(tm); got != want {
			t.Fatalf("octaves 0 at %v = %v, octaves 1 = %v", tm, got, want)
		}
	}
}

func TestAnimationTrackNoiseValidation(t *testing.T) {
	for _, tc := range []struct{ name, field, noise string }{
		{"amplitude", "amplitude", "amplitude: 0"},
		{"frequency", "frequency", "amplitude: 1, frequency: .nan"},
		{"octaves", "octaves", "amplitude: 1, frequency: 1, octaves: 9"},
		{"frames", "noise", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			track := "property: x\n    keys: [{time: 0, value: 0}]\n    noise: {" + tc.noise + "}"
			if tc.name == "frames" {
				track = "property: sprite.frame\n    frames: [{time: 0, frame: idle}]\n    noise: {amplitude: 1, frequency: 1}"
			}
			raw := []byte("type: animation\nversion: 1\nlength: 1\ntracks:\n  - " + track + "\n")
			_, err := resource.ParseAs[*resource.Animation](raw)
			if err == nil || !strings.Contains(err.Error(), "tracks[0].noise"+func() string {
				if tc.field == "noise" {
					return ""
				}
				return "." + tc.field
			}()) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

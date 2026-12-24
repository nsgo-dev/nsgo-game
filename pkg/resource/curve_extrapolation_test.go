package resource_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestExtrapolateModes(t *testing.T) {
	keys := []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	cases := []struct {
		mode    resource.Extrapolate
		t, want float32
	}{
		{resource.ExtrapolateConstant, -0.5, 0}, {resource.ExtrapolateConstant, 1.5, 1},
		{resource.ExtrapolateLinear, -0.5, -0.5}, {resource.ExtrapolateLinear, 1.5, 1.5},
		{resource.ExtrapolateCycle, -0.5, 0.5}, {resource.ExtrapolateCycle, 1.5, 0.5},
		{resource.ExtrapolateCycleOffset, -0.5, -0.5}, {resource.ExtrapolateCycleOffset, 2.5, 2.5},
		{resource.ExtrapolatePingPong, -0.25, 0.25}, {resource.ExtrapolatePingPong, 1.25, 0.75},
	}
	for _, tc := range cases {
		tr := resource.Track{Keys: keys, Extrapolate: tc.mode}
		if got := tr.Eval(tc.t); !(math.Abs(float64(got-tc.want)) <= 1e-5) {
			t.Errorf("%s Eval(%v) = %v, want %v", tc.mode, tc.t, got, tc.want)
		}
	}
}

func TestExtrapolateValidation(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Extrapolate: "wat", Keys: []resource.Key{{Time: 0, Value: 0}}}}}
	if err := a.Validate(); err == nil {
		t.Fatal("unknown extrapolate accepted")
	}
	a.Tracks[0].Extrapolate = resource.ExtrapolateCycle
	a.Tracks[0].Frames = []resource.FrameKey{{Time: 0, Frame: "a"}}
	a.Tracks[0].Keys = nil
	if err := a.Validate(); err == nil {
		t.Fatal("frame extrapolate accepted")
	}
}

func extrapNear(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-5 }

func TestCurveExtrapolateBoundaries(t *testing.T) {
	keys := []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	cases := []struct {
		mode    resource.Extrapolate
		t, want float32
	}{
		// Inside the range and exactly on the keys every mode evaluates the keys themselves.
		{resource.ExtrapolateCycle, 0, 0}, {resource.ExtrapolateCycle, 1, 1}, {resource.ExtrapolateCycle, 0.25, 0.25},
		{resource.ExtrapolatePingPong, 1, 1}, {resource.ExtrapolateLinear, 0.5, 0.5},
		// Repetition boundaries: a repetition starts at its first key.
		{resource.ExtrapolateCycle, 2, 0}, {resource.ExtrapolateCycle, -1, 0}, {resource.ExtrapolateCycle, -2.25, 0.75},
		{resource.ExtrapolateCycleOffset, 2, 2}, {resource.ExtrapolateCycleOffset, -1, -1}, {resource.ExtrapolateCycleOffset, -2.25, -2.25},
		{resource.ExtrapolatePingPong, 2, 0}, {resource.ExtrapolatePingPong, -1, 1}, {resource.ExtrapolatePingPong, 2.5, 0.5}, {resource.ExtrapolatePingPong, -1.25, 0.75},
		{resource.ExtrapolateLinear, -3, -3}, {resource.ExtrapolateLinear, 4, 4},
		// The cycleOffset acceptance values from issue #3253.
		{resource.ExtrapolateCycleOffset, 2.5, 2.5}, {resource.ExtrapolateCycleOffset, -0.5, -0.5},
		{"", -1, 0}, {"", 2, 1},
	}
	for _, tc := range cases {
		c := resource.Curve{Keys: keys, Extrapolate: tc.mode}
		if got := c.Eval(tc.t); !extrapNear(got, tc.want) {
			t.Errorf("curve %q Eval(%v) = %v, want %v", tc.mode, tc.t, got, tc.want)
		}
	}
}

func TestExtrapolateLinearSlopes(t *testing.T) {
	cases := []struct {
		name    string
		keys    []resource.Key
		t, want float32
	}{
		{"linear segment before", []resource.Key{{Time: 0, Value: 0}, {Time: 2, Value: 4}}, -1, -2},
		{"eased segment uses the chord", []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpSmooth}, {Time: 2, Value: 4}}, 3, 6},
		{"bezier out handle before", []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpBezier, Out: &[2]float32{0.25, 1}}, {Time: 1, Value: 1}}, -0.5, -2},
		{"bezier in handle after", []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpBezier}, {Time: 1, Value: 1, In: &[2]float32{-0.5, -0.25}}}, 2, 1.5},
		{"bezier without handles uses the chord", []resource.Key{{Time: 0, Value: 0, Interp: resource.InterpBezier}, {Time: 1, Value: 1}}, 2, 2},
	}
	for _, tc := range cases {
		c := resource.Curve{Keys: tc.keys, Extrapolate: resource.ExtrapolateLinear}
		if got := c.Eval(tc.t); !extrapNear(got, tc.want) {
			t.Errorf("%s: Eval(%v) = %v, want %v", tc.name, tc.t, got, tc.want)
		}
	}
}

func TestExtrapolateSingleKeyIsConstant(t *testing.T) {
	for _, mode := range []resource.Extrapolate{resource.ExtrapolateLinear, resource.ExtrapolateCycle, resource.ExtrapolateCycleOffset, resource.ExtrapolatePingPong} {
		tr := resource.Track{Keys: []resource.Key{{Time: 0.5, Value: 3}}, Extrapolate: mode}
		for _, at := range []float32{-2, 0, 0.5, 4} {
			if got := tr.Eval(at); got != 3 {
				t.Errorf("%s single key Eval(%v) = %v, want 3", mode, at, got)
			}
		}
	}
}

func TestSampleWrapsClipBeforeExtrapolating(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 4, Tracks: []resource.Track{
		{Property: "x", Extrapolate: resource.ExtrapolateCycleOffset, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}},
		{Property: "y", Extrapolate: resource.ExtrapolatePingPong, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 0.5, Value: 1}}},
	}}
	if err := a.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	sample := func(at float32) map[string]float32 {
		got := map[string]float32{}
		a.Sample(at, func(_, property string, value float32) { got[property] = value })
		return got
	}
	// Without loop the clip clamps to its length first: 5.5 samples at 4.
	if got := sample(5.5); !extrapNear(got["x"], 4) || !extrapNear(got["y"], 0) {
		t.Errorf("non-looping Sample(5.5) = %v, want x 4, y 0", got)
	}
	if got := sample(3.25); !extrapNear(got["x"], 3.25) || !extrapNear(got["y"], 0.5) {
		t.Errorf("Sample(3.25) = %v, want x 3.25, y 0.5", got)
	}
	// With loop the clip wraps to 1.5 first, then each track extrapolates within the clip.
	a.Loop = true
	if got := sample(5.5); !extrapNear(got["x"], 1.5) || !extrapNear(got["y"], 1) {
		t.Errorf("looping Sample(5.5) = %v, want x 1.5, y 1", got)
	}
}

func TestExtrapolateValidationRefusals(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "tint", Extrapolate: resource.ExtrapolateLinear, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}}}}
	if err := a.Validate(); err == nil || !strings.Contains(err.Error(), "extrapolate") {
		t.Fatalf("color track extrapolate: Validate = %v, want an extrapolate error", err)
	}
	c := &resource.Curve{Header: resource.NewHeader(resource.KindCurve), Extrapolate: "repeat", Keys: []resource.Key{{Time: 0, Value: 0}}}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "extrapolate") {
		t.Fatalf("curve unknown extrapolate: Validate = %v, want an extrapolate error", err)
	}
}

func TestExtrapolateYAMLRoundTrip(t *testing.T) {
	const doc = `type: animation
version: 1
length: 4
tracks:
  - extrapolate: pingPong
    property: "y"
    keys:
      - time: 0
        value: 0.5
        interp: smooth
      - time: 0.25
        value: 1
`
	a, err := resource.ParseAs[*resource.Animation]([]byte(doc))
	if err != nil {
		t.Fatalf("ParseAs: %v", err)
	}
	if a.Tracks[0].Extrapolate != resource.ExtrapolatePingPong {
		t.Fatalf("Extrapolate = %q, want pingPong", a.Tracks[0].Extrapolate)
	}
	out, err := resource.Encode(a)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := resource.ParseAs[*resource.Animation](out)
	if err != nil {
		t.Fatalf("ParseAs(Encode): %v\n%s", err, out)
	}
	out2, err := resource.Encode(again)
	if err != nil {
		t.Fatalf("Encode again: %v", err)
	}
	if string(out) != string(out2) || !strings.Contains(string(out), "extrapolate: pingPong") {
		t.Fatalf("round trip changed the file or dropped extrapolate:\n%s\n---\n%s", out, out2)
	}
}

func TestCurveKeySpan(t *testing.T) {
	for name, tc := range map[string]struct {
		c          *resource.Curve
		start, end float32
		ok         bool
	}{
		"nil":      {c: nil},
		"keyless":  {c: &resource.Curve{}},
		"one key":  {c: &resource.Curve{Keys: []resource.Key{{Time: 3}}}, start: 3, end: 3, ok: true},
		"two keys": {c: &resource.Curve{Keys: []resource.Key{{Time: -1}, {Time: 2.5}}}, start: -1, end: 2.5, ok: true},
	} {
		start, end, ok := tc.c.KeySpan()
		if start != tc.start || end != tc.end || ok != tc.ok {
			t.Errorf("%s: KeySpan() = (%v, %v, %v), want (%v, %v, %v)", name, start, end, ok, tc.start, tc.end, tc.ok)
		}
	}
}

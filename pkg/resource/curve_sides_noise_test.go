package resource_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func parseCurve(t *testing.T, src string) *resource.Curve {
	t.Helper()
	c, err := resource.ParseAs[*resource.Curve]([]byte(src))
	if err != nil {
		t.Fatalf("ParseAs curve: %v\n%s", err, src)
	}
	return c
}

func TestCurveQuartQuintCircKeysEvaluatePenner(t *testing.T) {
	c := parseCurve(t, `type: curve
version: 1
keys:
  - time: 0
    value: 0
    interp: quart_in_out
  - time: 1
    value: 1
    interp: quint_out
  - time: 2
    value: 2
    interp: circ_in
  - time: 3
    value: 3
`)
	penner := []struct {
		start float32
		ease  func(float64) float64
	}{
		{0, func(x float64) float64 {
			if x < 0.5 {
				return 8 * x * x * x * x
			}
			return 1 - math.Pow(-2*x+2, 4)/2
		}},
		{1, func(x float64) float64 { return 1 - math.Pow(1-x, 5) }},
		{2, func(x float64) float64 { return 1 - math.Sqrt(1-x*x) }},
	}
	for _, seg := range penner {
		for _, x := range []float64{0.1, 0.3, 0.5, 0.7, 0.9} {
			want := float64(seg.start) + seg.ease(x)
			if got := float64(c.Eval(seg.start + float32(x))); !(math.Abs(got-want) <= 1e-5) {
				t.Errorf("segment %v at %v: Eval = %v, want %v", seg.start, x, got, want)
			}
		}
	}
}

func TestCurveExtrapolatesEachSideSeparately(t *testing.T) {
	c := parseCurve(t, `type: curve
version: 1
extrapolateBefore: constant
extrapolateAfter: cycle
keys:
  - time: 0
    value: 0
  - time: 1
    value: 1
`)
	for _, tc := range []struct{ t, want float32 }{
		{-0.5, 0}, {-7, 0}, {0.5, 0.5}, {1.25, 0.25}, {3.5, 0.5}, {10.75, 0.75},
	} {
		if got := c.Eval(tc.t); !extrapNear(got, tc.want) {
			t.Errorf("Eval(%v) = %v, want %v", tc.t, got, tc.want)
		}
	}
	if before, after := c.Extrapolation(); before != resource.ExtrapolateConstant || after != resource.ExtrapolateCycle {
		t.Fatalf("Extrapolation() = %q, %q, want constant, cycle", before, after)
	}

	// A side's own field overrides the both-sides shorthand; the other side keeps it.
	shorthand := &resource.Curve{Header: resource.NewHeader(resource.KindCurve), Extrapolate: resource.ExtrapolateLinear, ExtrapolateBefore: resource.ExtrapolateConstant, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}}
	if got := shorthand.Eval(-1); got != 0 {
		t.Errorf("before overridden to constant: Eval(-1) = %v, want 0", got)
	}
	if got := shorthand.Eval(2); !extrapNear(got, 2) {
		t.Errorf("after keeps linear shorthand: Eval(2) = %v, want 2", got)
	}
	if before, after := shorthand.Extrapolation(); before != resource.ExtrapolateConstant || after != resource.ExtrapolateLinear {
		t.Fatalf("Extrapolation() = %q, %q, want constant, linear", before, after)
	}
}

func TestCurveCycleCountStopsRepetition(t *testing.T) {
	keys := []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	cases := []struct {
		name  string
		curve resource.Curve
		t     float32
		want  float32
	}{
		{"cycle after inside limit", resource.Curve{ExtrapolateAfter: resource.ExtrapolateCycle, CyclesAfter: 2}, 2.5, 0.5},
		{"cycle after at limit end", resource.Curve{ExtrapolateAfter: resource.ExtrapolateCycle, CyclesAfter: 2}, 3, 1},
		{"cycle after held", resource.Curve{ExtrapolateAfter: resource.ExtrapolateCycle, CyclesAfter: 2}, 9.5, 1},
		{"cycle after unlimited", resource.Curve{ExtrapolateAfter: resource.ExtrapolateCycle}, 9.5, 0.5},
		{"cycleOffset after held", resource.Curve{Extrapolate: resource.ExtrapolateCycleOffset, CyclesAfter: 3}, 100, 4},
		{"cycleOffset after inside", resource.Curve{Extrapolate: resource.ExtrapolateCycleOffset, CyclesAfter: 3}, 3.5, 3.5},
		{"pingPong after held on reversed repetition", resource.Curve{ExtrapolateAfter: resource.ExtrapolatePingPong, CyclesAfter: 1}, 5, 0},
		{"pingPong after held on forward repetition", resource.Curve{ExtrapolateAfter: resource.ExtrapolatePingPong, CyclesAfter: 2}, 5, 1},
		{"cycle before inside limit", resource.Curve{ExtrapolateBefore: resource.ExtrapolateCycle, CyclesBefore: 1}, -0.25, 0.75},
		{"cycle before held", resource.Curve{ExtrapolateBefore: resource.ExtrapolateCycle, CyclesBefore: 1}, -7, 0},
		{"cycleOffset before held", resource.Curve{ExtrapolateBefore: resource.ExtrapolateCycleOffset, CyclesBefore: 2}, -10, -2},
		{"limit on one side leaves the other", resource.Curve{Extrapolate: resource.ExtrapolateCycle, CyclesAfter: 1}, -9.5, 0.5},
	}
	for _, tc := range cases {
		c := tc.curve
		c.Header = resource.NewHeader(resource.KindCurve)
		c.Keys = keys
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: Validate: %v", tc.name, err)
		}
		if got := c.Eval(tc.t); !extrapNear(got, tc.want) {
			t.Errorf("%s: Eval(%v) = %v, want %v", tc.name, tc.t, got, tc.want)
		}
	}
}

func TestCurveExtrapolationFieldsValidate(t *testing.T) {
	keys := []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	cases := []struct {
		curve resource.Curve
		path  string
	}{
		{resource.Curve{ExtrapolateBefore: "wrap"}, "extrapolateBefore"},
		{resource.Curve{ExtrapolateAfter: "hold"}, "extrapolateAfter"},
		{resource.Curve{ExtrapolateAfter: resource.ExtrapolateCycle, CyclesAfter: -1}, "cyclesAfter"},
		{resource.Curve{CyclesAfter: 2}, "cyclesAfter"},
		{resource.Curve{Extrapolate: resource.ExtrapolateLinear, CyclesBefore: 1}, "cyclesBefore"},
		{resource.Curve{Extrapolate: resource.ExtrapolateCycle, ExtrapolateBefore: resource.ExtrapolateConstant, CyclesBefore: 1}, "cyclesBefore"},
		{resource.Curve{Noise: &resource.TrackNoise{Amplitude: 0, Frequency: 1}}, "noise.amplitude"},
		{resource.Curve{Noise: &resource.TrackNoise{Amplitude: 1, Frequency: float32(math.Inf(1))}}, "noise.frequency"},
		{resource.Curve{Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 1, Octaves: 9}}, "noise.octaves"},
	}
	for _, tc := range cases {
		c := tc.curve
		c.Header = resource.NewHeader(resource.KindCurve)
		c.Keys = keys
		err := c.Validate()
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != tc.path {
			t.Errorf("Validate(%+v) = %v, want a load error at %q", tc.curve, err, tc.path)
		}
	}
}

func TestTrackExtrapolatesEachSideSeparately(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 4, Tracks: []resource.Track{{
		Property:         "x",
		ExtrapolateAfter: resource.ExtrapolatePingPong,
		CyclesAfter:      1,
		Keys:             []resource.Key{{Time: 1, Value: 0}, {Time: 2, Value: 1}},
	}}}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	tr := &a.Tracks[0]
	for _, tc := range []struct{ t, want float32 }{{0.5, 0}, {1.5, 0.5}, {2.25, 0.75}, {3.5, 0}} {
		if got := tr.Eval(tc.t); !extrapNear(got, tc.want) {
			t.Errorf("Eval(%v) = %v, want %v", tc.t, got, tc.want)
		}
	}
	if before, after := tr.Extrapolation(); before != resource.ExtrapolateConstant || after != resource.ExtrapolatePingPong {
		t.Fatalf("Extrapolation() = %q, %q, want constant, pingPong", before, after)
	}

	for _, field := range []string{"extrapolateBefore", "extrapolateAfter", "cyclesBefore"} {
		bad := resource.Track{Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "a"}}}
		switch field {
		case "extrapolateBefore":
			bad.ExtrapolateBefore = resource.ExtrapolateCycle
		case "extrapolateAfter":
			bad.ExtrapolateAfter = resource.ExtrapolateCycle
		case "cyclesBefore":
			bad.CyclesBefore = 1
		}
		clip := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{bad}}
		err := clip.Validate()
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != "tracks[0]."+field {
			t.Errorf("frame track with %s: Validate = %v, want a load error at tracks[0].%s", field, err, field)
		}
	}
}

func TestCurveNoiseIsDeterministicPerSeed(t *testing.T) {
	const src = `type: curve
version: 1
name: shake
extrapolate: constant
extrapolateBefore: constant
extrapolateAfter: cycle
cyclesBefore: 0
cyclesAfter: 3
keys:
  - time: 0
    value: 1
  - time: 2
    value: 1
noise:
  amplitude: 0.5
  frequency: 3
  seed: 42
  octaves: 2
`
	a := parseCurve(t, src)
	b := parseCurve(t, src)
	other := parseCurve(t, strings.Replace(src, "seed: 42", "seed: 43", 1))
	track := resource.Track{Keys: a.Keys, ExtrapolateAfter: resource.ExtrapolateCycle, CyclesAfter: 3, Noise: &resource.TrackNoise{Amplitude: 0.5, Frequency: 3, Seed: 42, Octaves: 2}}
	differs, differsFromSeed := false, false
	for i := range 64 {
		at := float32(i)*0.37 - 3
		got := a.Eval(at)
		if again := b.Eval(at); got != again {
			t.Fatalf("Eval(%v) = %v and %v for the same seed", at, got, again)
		}
		if want := track.Eval(at); got != want {
			t.Fatalf("curve Eval(%v) = %v, track with the same keys and noise = %v", at, got, want)
		}
		if !(math.Abs(float64(got-1)) <= 0.5+1e-6) {
			t.Fatalf("Eval(%v) = %v, outside the 0.5 amplitude around 1", at, got)
		}
		if got != 1 {
			differs = true
		}
		if got != other.Eval(at) {
			differsFromSeed = true
		}
	}
	if !differs || !differsFromSeed {
		t.Fatalf("noise had no effect (differs %v) or ignored the seed (differsFromSeed %v)", differs, differsFromSeed)
	}

	enc, err := resource.Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	// cyclesBefore: 0 is the default and is omitted; everything else round-trips as written.
	want := resource.SchemaComment + "\n" + strings.Replace(src, "cyclesBefore: 0\n", "", 1)
	if !bytes.Equal(enc, []byte(want)) {
		t.Fatalf("Encode mismatch:\n--- want\n%s\n--- got\n%s", want, enc)
	}

	cl := resource.Clone(a)
	if n := cl.Noise; n == a.Noise || n.Amplitude != 0.5 || n.Frequency != 3 || n.Seed != 42 || n.Octaves != 2 {
		t.Fatalf("Clone shares or changes the noise block: %p vs %p", cl.Noise, a.Noise)
	}
}

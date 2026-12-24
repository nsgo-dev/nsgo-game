package resource_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestInterpNamedEasesReferenceValues(t *testing.T) {
	sqrt2Over2 := math.Sqrt2 / 2
	cases := []struct {
		interp resource.Interp
		at0    float64
		atHalf float64
		at1    float64
	}{
		{resource.InterpLinear, 0, 0.5, 1},
		{resource.InterpSmooth, 0, 0.5, 1},
		{resource.InterpStep, 0, 0, 1},
		{resource.InterpBezier, 0, 0.5, 1},

		{resource.InterpSineIn, 0, 1 - sqrt2Over2, 1},
		{resource.InterpSineOut, 0, sqrt2Over2, 1},
		{resource.InterpSineInOut, 0, 0.5, 1},

		{resource.InterpQuadIn, 0, 0.25, 1},
		{resource.InterpQuadOut, 0, 0.75, 1},
		{resource.InterpQuadInOut, 0, 0.5, 1},

		{resource.InterpCubicIn, 0, 0.125, 1},
		{resource.InterpCubicOut, 0, 0.875, 1},
		{resource.InterpCubicInOut, 0, 0.5, 1},

		{resource.InterpQuartIn, 0, 1.0 / 16.0, 1},
		{resource.InterpQuartOut, 0, 15.0 / 16.0, 1},
		{resource.InterpQuartInOut, 0, 0.5, 1},

		{resource.InterpQuintIn, 0, 1.0 / 32.0, 1},
		{resource.InterpQuintOut, 0, 31.0 / 32.0, 1},
		{resource.InterpQuintInOut, 0, 0.5, 1},

		{resource.InterpExpoIn, 0, 1.0 / 32.0, 1},
		{resource.InterpExpoOut, 0, 31.0 / 32.0, 1},
		{resource.InterpExpoInOut, 0, 0.5, 1},

		{resource.InterpCircIn, 0, 1 - math.Sqrt(0.75), 1},
		{resource.InterpCircOut, 0, math.Sqrt(0.75), 1},
		{resource.InterpCircInOut, 0, 0.5, 1},

		{resource.InterpBackIn, 0, -0.0876975, 1},
		{resource.InterpBackOut, 0, 1.0876975, 1},
		{resource.InterpBackInOut, 0, 0.5, 1},

		{resource.InterpBounceIn, 0, 15.0 / 64.0, 1},
		{resource.InterpBounceOut, 0, 49.0 / 64.0, 1},
		{resource.InterpBounceInOut, 0, 0.5, 1},

		{resource.InterpElasticIn, 0, -1.0 / 64.0, 1},
		{resource.InterpElasticOut, 0, 65.0 / 64.0, 1},
		{resource.InterpElasticInOut, 0, 0.5, 1},
	}

	if got, want := len(resource.Interps()), len(cases); got != want {
		t.Fatalf("len(resource.Interps()) = %d, want %d", got, want)
	}

	const eps = 1e-6
	for _, tc := range cases {
		if !tc.interp.Valid() {
			t.Errorf("%q.Valid() = false, want true", tc.interp)
		}
		if got := tc.interp.Eval(0); got != tc.at0 {
			t.Errorf("%s.Eval(0) = %v, want %v", tc.interp, got, tc.at0)
		}
		if got := tc.interp.Eval(0.5); !(math.Abs(got-tc.atHalf) <= eps) {
			t.Errorf("%s.Eval(0.5) = %.9f, want %.9f", tc.interp, got, tc.atHalf)
		}
		if got := tc.interp.Eval(1); got != tc.at1 {
			t.Errorf("%s.Eval(1) = %v, want %v", tc.interp, got, tc.at1)
		}

		// Verify through Curve.Eval and YAML parse/encode round-trip.
		c := &resource.Curve{
			Header: resource.NewHeader(resource.KindCurve),
			Keys: []resource.Key{
				{Time: 0, Value: 10, Interp: tc.interp},
				{Time: 2, Value: 110},
			},
		}
		raw, err := resource.Encode(c)
		if err != nil {
			t.Fatalf("Encode(%s): %v", tc.interp, err)
		}
		parsed, err := resource.ParseAs[*resource.Curve](raw)
		if err != nil {
			t.Fatalf("ParseAs(%s): %v", tc.interp, err)
		}
		again, err := resource.Encode(parsed)
		if err != nil {
			t.Fatalf("re-Encode(%s): %v", tc.interp, err)
		}
		if !bytes.Equal(raw, again) {
			t.Errorf("%s round-trip changed YAML:\n%s\nvs\n%s", tc.interp, raw, again)
		}
		if got := parsed.Eval(0); got != 10 {
			t.Errorf("%s Curve.Eval(0) = %v, want 10", tc.interp, got)
		}
		wantMid := 10 + 100*tc.atHalf
		if got := float64(parsed.Eval(1)); !(math.Abs(got-wantMid) <= 1e-4) {
			t.Errorf("%s Curve.Eval(1) = %.6f, want %.6f", tc.interp, got, wantMid)
		}
		if got := parsed.Eval(2); got != 110 {
			t.Errorf("%s Curve.Eval(2) = %v, want 110", tc.interp, got)
		}
	}
}

func TestInterpOldClipsUnchangedAndUnknownRefused(t *testing.T) {
	oldYAML := []byte(`type: animation
version: 1
name: legacy
length: 1
tracks:
  - target: hero
    property: x
    keys:
      - time: 0
        value: 0
      - time: 0.5
        value: 50
        interp: smooth
      - time: 1
        value: 100
        interp: step
`)
	clip, err := resource.ParseAs[*resource.Animation](oldYAML)
	if err != nil {
		t.Fatalf("ParseAs legacy clip: %v", err)
	}
	if got := clip.Tracks[0].Eval(0.25); !(math.Abs(float64(got)-25) <= 1e-5) {
		t.Errorf("legacy linear midpoint = %v, want 25", got)
	}
	if got := clip.Tracks[0].Eval(0.75); !(math.Abs(float64(got)-75) <= 1e-5) {
		t.Errorf("legacy smooth midpoint = %v, want 75", got)
	}
	for _, bad := range []resource.Interp{"", "cubic", "backOut", "back-out", "bounce_out_in"} {
		if bad.Valid() {
			t.Errorf("%q.Valid() = true, want false", bad)
		}
	}
}

func TestInterpEvalOutOfRangeNaNAndUnknown(t *testing.T) {
	nan := math.NaN()
	negInf := math.Inf(-1)
	posInf := math.Inf(1)

	for _, interp := range append(resource.Interps(), resource.Interp(""), resource.Interp("unknown")) {
		for _, low := range []float64{-1, -0.001, negInf, nan} {
			if got := interp.Eval(low); got != 0 {
				t.Errorf("%q.Eval(%v) = %v, want 0", interp, low, got)
			}
		}
		for _, high := range []float64{1.001, 2, posInf} {
			if got := interp.Eval(high); got != 1 {
				t.Errorf("%q.Eval(%v) = %v, want 1", interp, high, got)
			}
		}
	}
	if got := resource.Interp("").Eval(0.25); got != 0.25 {
		t.Errorf("empty interp Eval(0.25) = %v, want 0.25", got)
	}
	if got := resource.Interp("unknown").Eval(0.75); got != 0.75 {
		t.Errorf("unknown interp Eval(0.75) = %v, want 0.75", got)
	}
}

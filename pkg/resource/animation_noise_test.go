package resource_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestAnimationNoiseIsDeterministicAndBounded(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 4, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 4, Value: 1}}, Noise: &resource.TrackNoise{Amplitude: 0.25, Frequency: 1.5, Seed: 7, Octaves: 3}}}}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	times := []float32{0, 0.25, 1, 2.5, 4, 0.75}
	values := make([]float32, len(times))
	for i, at := range times {
		values[i] = a.Tracks[0].Eval(at)
		if !(math.Abs(float64(values[i]-1)) <= 0.250001) {
			t.Fatalf("noise at %v = %v, outside amplitude", at, values[i])
		}
	}
	for i, at := range times {
		if got := a.Tracks[0].Eval(at); got != values[i] {
			t.Fatalf("noise at %v changed from %v to %v", at, values[i], got)
		}
	}
}

func TestAnimationNoiseOctavesZeroMeansOne(t *testing.T) {
	base := resource.Track{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 0}}}
	a := base
	a.Noise = &resource.TrackNoise{Amplitude: 1, Frequency: 1, Seed: 5, Octaves: 0}
	b := base
	b.Noise = &resource.TrackNoise{Amplitude: 1, Frequency: 1, Seed: 5, Octaves: 1}
	for _, at := range []float32{0.1, 0.3, 0.9} {
		if got, want := a.Eval(at), b.Eval(at); got != want {
			t.Fatalf("octaves 0 at %v = %v, octaves 1 = %v", at, got, want)
		}
	}
}

func TestAnimationNoiseValidation(t *testing.T) {
	for name, noise := range map[string]*resource.TrackNoise{
		"amplitude": {Amplitude: 0, Frequency: 1},
		"frequency": {Amplitude: 1, Frequency: 0},
		"octaves":   {Amplitude: 1, Frequency: 1, Octaves: 9},
	} {
		t.Run(name, func(t *testing.T) {
			a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}}, Noise: noise}}}
			if err := a.Validate(); err == nil {
				t.Fatalf("Validate accepted invalid %s noise", name)
			}
		})
	}
}

func TestAnimationNoiseValidationRejectsBadSettings(t *testing.T) {
	inf := float32(math.Inf(1))
	nan := float32(math.NaN())
	keys := []resource.Key{{Time: 0, Value: 0}}
	for name, tr := range map[string]resource.Track{
		"frames track":       {Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "a"}}, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 1}},
		"colors track":       {Property: "tint", Colors: []resource.ColorKey{{Time: 0, Color: "#fff"}}, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 1}},
		"NaN amplitude":      {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: nan, Frequency: 1}},
		"Inf amplitude":      {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: inf, Frequency: 1}},
		"negative amplitude": {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: -1, Frequency: 1}},
		"NaN frequency":      {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: nan}},
		"Inf frequency":      {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: inf}},
		"negative octaves":   {Property: "x", Keys: keys, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 1, Octaves: -1}},
	} {
		t.Run(name, func(t *testing.T) {
			a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{tr}}
			if err := a.Validate(); err == nil {
				t.Fatalf("Validate accepted %s noise", name)
			}
		})
	}
}

func TestAnimationSampleAddsNoiseAndRestartsAtLoopSeam(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 2, Loop: true, Tracks: []resource.Track{{Property: "x", Keys: []resource.Key{{Time: 0, Value: 3}, {Time: 2, Value: 3}}, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 2, Seed: 9}}}}
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	sample := func(at float32) float32 {
		var got float32
		a.Sample(at, func(_, _ string, v float32) { got = v })
		return got
	}
	moved := false
	for _, at := range []float32{0.25, 0.5, 0.75, 1.25} {
		got := sample(at)
		if want := a.Tracks[0].Eval(at); got != want {
			t.Fatalf("Sample(%v) = %v, Eval = %v", at, got, want)
		}
		if got != 3 {
			moved = true
		}
		if wrapped := sample(at + a.Length); wrapped != got {
			t.Fatalf("Sample(%v) after the loop seam = %v, want %v", at+a.Length, wrapped, got)
		}
	}
	if !moved {
		t.Fatal("noise never moved the sampled value off its keys")
	}
}

func TestAnimationNoiseYAMLRoundTrip(t *testing.T) {
	src := `type: animation
version: 1
length: 1
tracks:
  - property: x
    keys:
      - time: 0
        value: 1
    noise:
      amplitude: 0.5
      frequency: 2
      seed: 42
      octaves: 3
`
	a, err := resource.ParseAs[*resource.Animation]([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if n := a.Tracks[0].Noise; n == nil || n.Amplitude != 0.5 || n.Frequency != 2 || n.Seed != 42 || n.Octaves != 3 {
		t.Fatalf("decoded noise = %+v", n)
	}
	a.Tracks[0].Eval(0.5)
	out, err := resource.Encode(a)
	if err != nil {
		t.Fatal(err)
	}
	b, err := resource.ParseAs[*resource.Animation](out)
	if err != nil {
		t.Fatalf("re-parse %s: %v", out, err)
	}
	again, err := resource.Encode(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(out) {
		t.Fatalf("round trip changed the file:\n%s\nthen\n%s", out, again)
	}
	if !strings.Contains(string(out), "seed: 42") || strings.Contains(string(out), "gen") {
		t.Fatalf("encoded noise:\n%s", out)
	}
	bad := strings.Replace(src, "octaves: 3", "octaves: 3\n      speed: 1", 1)
	if _, err := resource.ParseAs[*resource.Animation]([]byte(bad)); err == nil {
		t.Fatal("ParseAs accepted an unknown field inside noise")
	}
}

func TestAnimationCloneCopiesNoise(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{
		{Property: "x", Keys: []resource.Key{{Time: 0, Value: 0}}, Noise: &resource.TrackNoise{Amplitude: 1, Frequency: 1, Seed: 3}},
		{Property: "tint", Colors: []resource.ColorKey{{Time: 0, Color: "#fff"}}},
	}}
	before := a.Tracks[0].Eval(0.3)
	c := resource.Clone(a)
	if c.Tracks[0].Noise == a.Tracks[0].Noise {
		t.Fatal("Clone shares the Noise pointer")
	}
	if got := c.Tracks[0].Eval(0.3); got != before {
		t.Fatalf("clone samples %v, source %v", got, before)
	}
	c.Tracks[0].Noise.Seed = 4
	c.Tracks[1].Colors[0].Color = "#000"
	if a.Tracks[0].Noise.Seed != 3 || a.Tracks[1].Colors[0].Color != "#fff" {
		t.Fatal("editing the clone changed the source")
	}
	if c.Tracks[0].Eval(0.3) == before {
		t.Fatal("changing the clone's seed kept the old generator")
	}
}

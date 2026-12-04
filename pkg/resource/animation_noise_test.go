package resource_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/resource"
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
		if math.Abs(float64(values[i]-1)) > 0.250001 {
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

package sound_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func TestLimiterNeverExceedsItsCeiling(t *testing.T) {
	samples := []float64{2, -2, .2, .9, -.6}
	sound.Limiter(-6).ProcessSamples(samples, 48000, 1)
	ceiling := math.Pow(10, -6.0/20)
	for i, s := range samples {
		if !(math.Abs(s) <= ceiling+1e-12) {
			t.Fatalf("sample %d = %v exceeds the %v ceiling", i, s, ceiling)
		}
	}
	if samples[2] != .2 {
		t.Fatalf("a sample under the ceiling changed to %v", samples[2])
	}
}

func TestCompressorReducesLevelsAboveThreshold(t *testing.T) {
	// Instant attack and release: a full-scale sample 6 dB over a -6 dB threshold comes out 6/4 dB over it at ratio 4.
	samples := []float64{1, -1, .1}
	sound.Compressor(-6, 4, 0, 0).ProcessSamples(samples, 48000, 1)
	threshold := math.Pow(10, -6.0/20)
	want := threshold * math.Pow(1/threshold, 0.25)
	if !(math.Abs(samples[0]-want) <= 1e-9) || !(math.Abs(samples[1]+want) <= 1e-9) {
		t.Fatalf("compressed peaks = %v, %v, want ±%v", samples[0], samples[1], want)
	}
	if samples[2] != .1 {
		t.Fatalf("a sample under the threshold changed to %v", samples[2])
	}
}

func TestCompressorAttackAndChannels(t *testing.T) {
	// A step to full scale on the left channel only: with a 10 ms attack the first frames are reduced less than later ones, and the silent right channel is untouched.
	const rate = 48000
	samples := make([]float64, 2*rate/10)
	for i := 0; i < len(samples); i += 2 {
		samples[i] = 1
	}
	sound.Compressor(-12, 8, 10, 100).ProcessSamples(samples, rate, 2)
	if !(samples[0] > samples[len(samples)-2]) {
		t.Fatalf("first frame %v is not louder than the settled frame %v", samples[0], samples[len(samples)-2])
	}
	settled := math.Pow(10, -12.0/20) * math.Pow(math.Pow(10, 12.0/20), 1.0/8)
	if !(math.Abs(samples[len(samples)-2]-settled) <= 1e-3) {
		t.Fatalf("settled level %v, want about %v", samples[len(samples)-2], settled)
	}
	for i := 1; i < len(samples); i += 2 {
		if samples[i] != 0 {
			t.Fatalf("right channel sample %d = %v, want 0", i, samples[i])
		}
	}
}

func TestCompressorIgnoresInvalidSettings(t *testing.T) {
	for _, fx := range []sound.BusEffect{sound.Compressor(-6, 1, 0, 0), sound.Compressor(-6, math.NaN(), 0, 0), sound.Compressor(math.Inf(-1), 4, 0, 0), sound.Compressor(-6, 4, math.NaN(), 0)} {
		samples := []float64{1, -1}
		fx.ProcessSamples(samples, 48000, 1)
		if samples[0] != 1 || samples[1] != -1 {
			t.Fatalf("%#v changed samples to %v", fx, samples)
		}
	}
}

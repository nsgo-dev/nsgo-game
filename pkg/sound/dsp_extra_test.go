package sound_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func sineMono(freq float64, frames, rate int) []float64 {
	s := make([]float64, frames)
	for i := range s {
		s[i] = math.Sin(2 * math.Pi * freq * float64(i) / float64(rate))
	}
	return s
}

func rmsLevel(s []float64) float64 {
	var sum float64
	for _, v := range s {
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(s)))
}

func peak(s []float64) float64 {
	var p float64
	for _, v := range s {
		p = max(p, math.Abs(v))
	}
	return p
}

// zeroCrossingHz estimates a sine's frequency from sign changes over the middle half of the buffer.
func zeroCrossingHz(s []float64, rate int) float64 {
	from, to := len(s)/4, 3*len(s)/4
	crossings := 0
	for i := from + 1; i < to; i++ {
		if (s[i-1] < 0 && s[i] >= 0) || (s[i-1] >= 0 && s[i] < 0) {
			crossings++
		}
	}
	seconds := float64(to-from) / float64(rate)
	return float64(crossings) / (2 * seconds)
}

func TestEQBoostsItsBand(t *testing.T) {
	const rate = 48000
	in := sineMono(1000, rate/2, rate)
	before := rmsLevel(in)
	out := append([]float64(nil), in...)
	sound.EQ(sound.EQBand{Hz: 1000, GainDB: 12, Q: 1}).ProcessSamples(out, rate, 1)
	ratio := rmsLevel(out) / before
	if !(ratio >= 3) || !(ratio <= 5) {
		t.Fatalf("a +12 dB band multiplied its center by %v, want about 4", ratio)
	}
}

func TestLowShelfLiftsTheLowEndAndLeavesTheHighEnd(t *testing.T) {
	const rate = 48000
	low := sineMono(100, rate/2, rate)
	high := sineMono(8000, rate/2, rate)
	lowBefore, highBefore := rmsLevel(low), rmsLevel(high)
	lowOut, highOut := append([]float64(nil), low...), append([]float64(nil), high...)
	shelf := sound.LowShelf(400, 12, 0.9)
	shelf.ProcessSamples(lowOut, rate, 1)
	shelf.ProcessSamples(highOut, rate, 1)
	if ratio := rmsLevel(lowOut) / lowBefore; !(ratio >= 2.5) || !(ratio <= 5) {
		t.Fatalf("a +12 dB low shelf multiplied 100 Hz by %v, want about 4", ratio)
	}
	if ratio := rmsLevel(highOut) / highBefore; !(ratio >= 0.8) || !(ratio <= 1.25) {
		t.Fatalf("a 400 Hz low shelf changed 8 kHz by %v, want about 1", ratio)
	}
}

func TestBandPassAndNotchShapeTheirBand(t *testing.T) {
	const rate = 48000
	in := sineMono(1000, rate/2, rate)
	outside := sineMono(200, rate/2, rate)

	keep := append([]float64(nil), in...)
	sound.BandPass(1000, 3).ProcessSamples(keep, rate, 1)
	if ratio := rmsLevel(keep) / rmsLevel(in); !(ratio >= 0.7) {
		t.Fatalf("a 1 kHz band-pass kept %v of its center, want at least 0.7", ratio)
	}
	drop := append([]float64(nil), outside...)
	sound.BandPass(1000, 3).ProcessSamples(drop, rate, 1)
	if ratio := rmsLevel(drop) / rmsLevel(outside); !(ratio <= 0.2) {
		t.Fatalf("a 1 kHz band-pass kept %v of 200 Hz, want at most 0.2", ratio)
	}

	notched := append([]float64(nil), in...)
	sound.Notch(1000, 3).ProcessSamples(notched, rate, 1)
	if ratio := rmsLevel(notched) / rmsLevel(in); !(ratio <= 0.2) {
		t.Fatalf("a 1 kHz notch kept %v of its center, want at most 0.2", ratio)
	}
	passed := append([]float64(nil), outside...)
	sound.Notch(1000, 3).ProcessSamples(passed, rate, 1)
	if ratio := rmsLevel(passed) / rmsLevel(outside); !(ratio >= 0.9) {
		t.Fatalf("a 1 kHz notch kept %v of 200 Hz, want its own level", ratio)
	}
}

func TestDistortionShapesStayBoundedAndMix(t *testing.T) {
	const rate = 48000
	loud := sineMono(200, rate/10, rate)
	for i := range loud {
		loud[i] *= 8
	}
	for name, shape := range map[string]sound.DistortionShape{
		"clip": sound.DistortionClip,
		"tanh": sound.DistortionTanh,
		"fold": sound.DistortionFold,
	} {
		out := append([]float64(nil), loud...)
		sound.Distortion(shape, 18, 1).ProcessSamples(out, rate, 1)
		if !(peak(out) <= 1.000001) {
			t.Errorf("%s distortion left a peak of %v, want at most 1", name, peak(out))
		}
	}

	dry := sineMono(200, rate/10, rate)
	kept := append([]float64(nil), dry...)
	sound.Distortion(sound.DistortionClip, 18, 0).ProcessSamples(kept, rate, 1)
	for i := range kept {
		if kept[i] != dry[i] {
			t.Fatalf("a dry distortion changed sample %d by %v", i, kept[i]-dry[i])
		}
	}
}

func TestPannerMovesTheSignalBetweenChannels(t *testing.T) {
	const rate = 48000
	stereo := make([]float64, 2*rate/10)
	for i := 0; i < len(stereo); i += 2 {
		stereo[i], stereo[i+1] = 1, 1
	}
	left := append([]float64(nil), stereo...)
	sound.Panner(-1).ProcessSamples(left, rate, 2)
	if left[0] != 1 || !(math.Abs(left[1]) <= 1e-9) {
		t.Fatalf("pan -1 gave left %v right %v, want the left channel only", left[0], left[1])
	}
	center := append([]float64(nil), stereo...)
	sound.Panner(0).ProcessSamples(center, rate, 2)
	if !(math.Abs(center[0]-math.Sqrt2/2) <= 1e-9) || !(math.Abs(center[1]-math.Sqrt2/2) <= 1e-9) {
		t.Fatalf("pan 0 gave %v and %v, want equal power -3 dB", center[0], center[1])
	}
	mono := sineMono(200, rate/10, rate)
	unchanged := append([]float64(nil), mono...)
	sound.Panner(-1).ProcessSamples(unchanged, rate, 1)
	if unchanged[0] != mono[0] {
		t.Fatal("a panner changed a mono stream")
	}
}

func TestStereoWidthCollapsesAndWidens(t *testing.T) {
	const rate = 48000
	stereo := make([]float64, 2*rate/10)
	for i := 0; i < len(stereo); i += 2 {
		stereo[i], stereo[i+1] = 1, -1
	}
	mono := append([]float64(nil), stereo...)
	sound.StereoWidth(0).ProcessSamples(mono, rate, 2)
	if mono[0] != 0 || mono[1] != 0 {
		t.Fatalf("width 0 gave %v and %v, want silence", mono[0], mono[1])
	}
	wide := append([]float64(nil), stereo...)
	sound.StereoWidth(2).ProcessSamples(wide, rate, 2)
	if wide[0] != 2 || wide[1] != -2 {
		t.Fatalf("width 2 gave %v and %v, want +-2", wide[0], wide[1])
	}
	unchanged := append([]float64(nil), stereo...)
	sound.StereoWidth(1).ProcessSamples(unchanged, rate, 2)
	if unchanged[0] != 1 || unchanged[1] != -1 {
		t.Fatal("width 1 changed the signal")
	}
}

func TestChorusAndPhaserStayBoundedAndChangeTheSignal(t *testing.T) {
	const rate = 48000
	in := sineMono(440, rate/2, rate)
	for name, fx := range map[string]sound.BusEffect{
		"chorus": sound.Chorus(0.5, 3, 1),
		"phaser": sound.Phaser(0.5, 1, 0),
	} {
		out := append([]float64(nil), in...)
		fx.ProcessSamples(out, rate, 1)
		if !(peak(out) <= 1.2) {
			t.Errorf("%s peaked at %v, want the input's level", name, peak(out))
		}
		if !(rmsLevel(out) >= 0.3) {
			t.Errorf("%s left an rms of %v, want roughly the input's", name, rmsLevel(out))
		}
		differ := 0
		for i := range in {
			if math.Abs(out[i]-in[i]) > 1e-3 {
				differ++
			}
		}
		if differ < len(in)/10 {
			t.Errorf("%s changed only %d samples, want a wet copy", name, differ)
		}
	}
}

func TestPitchShiftRaisesTheOctaveAndKeepsTheLength(t *testing.T) {
	const rate = 48000
	in := sineMono(440, rate/2, rate)
	out := append([]float64(nil), in...)
	sound.PitchShift(12).ProcessSamples(out, rate, 1)
	if len(out) != len(in) {
		t.Fatalf("length %d, want %d", len(out), len(in))
	}
	got := zeroCrossingHz(out, rate)
	if !(math.Abs(got-880) <= 88) {
		t.Fatalf("+12 semitones measured %v Hz, want about 880", got)
	}
}

func TestExtraEffectsIgnoreInvalidSettings(t *testing.T) {
	const rate = 48000
	nan := math.NaN()
	for name, fx := range map[string]sound.BusEffect{
		"EQ":          sound.EQ(sound.EQBand{Hz: 1000, GainDB: nan}),
		"chorus rate": sound.Chorus(nan, 3, 1),
		"phaser mix":  sound.Phaser(0.5, nan, 0),
		"distortion":  sound.Distortion(sound.DistortionClip, nan, 1),
		"pitch":       sound.PitchShift(nan),
	} {
		in := sineMono(440, rate/10, rate)
		out := append([]float64(nil), in...)
		fx.ProcessSamples(out, rate, 1)
		for i := range in {
			if out[i] != in[i] {
				t.Fatalf("%s changed sample %d by %v", name, i, out[i]-in[i])
			}
		}
	}
}

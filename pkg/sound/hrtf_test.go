package sound_test

import (
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// measureImpulseITDMs computes the interaural time difference (left minus right, in milliseconds)
// between stereo impulse responses L and R using cross-correlation with parabolic sub-sample refinement.
// Positive means right leads left (source on the right); negative means left leads right.
func measureImpulseITDMs(stereo []float32, sampleRate int) float64 {
	frames := len(stereo) / 2
	const maxLag = 64
	bestLag := 0
	bestCorr := -1.0
	corrAt := func(lag int) float64 {
		// lag = t_L - t_R, so correlate L[n + lag] with R[n].
		var sum float64
		for n := range frames {
			nl := n + lag
			if nl < 0 || nl >= frames {
				continue
			}
			sum += float64(stereo[nl*2]) * float64(stereo[n*2+1])
		}
		return sum
	}
	for lag := -maxLag; lag <= maxLag; lag++ {
		c := corrAt(lag)
		if c > bestCorr {
			bestCorr = c
			bestLag = lag
		}
	}
	// Parabolic interpolation around bestLag for sub-sample precision.
	cM := corrAt(bestLag - 1)
	c0 := bestCorr
	cP := corrAt(bestLag + 1)
	denom := cM - 2*c0 + cP
	delta := 0.0
	if math.Abs(denom) > 1e-12 {
		delta = 0.5 * (cM - cP) / denom
	}
	return (float64(bestLag) + delta) * 1000.0 / float64(sampleRate)
}

// dftMagDB evaluates the exact DFT magnitude in dB of a real channel extracted from interleaved stereo.
func dftMagDB(stereo []float32, ch, sampleRate int, freqHz float64) float64 {
	frames := len(stereo) / 2
	var re, im float64
	omega := 2.0 * math.Pi * freqHz / float64(sampleRate)
	for n := range frames {
		x := float64(stereo[n*2+ch])
		re += x * math.Cos(omega*float64(n))
		im -= x * math.Sin(omega*float64(n))
	}
	mag := math.Hypot(re, im)
	if mag < 1e-9 {
		mag = 1e-9
	}
	return 20.0 * math.Log10(mag)
}

func captureHRTFImpulse(sampleRate int, azDeg, elDeg float32, frames int) []float32 {
	v := sound.NewBinauralVoice(sampleRate)
	v.SetDirection(azDeg, elDeg)
	v.Reset()
	src := make([]float32, frames)
	src[0] = 1.0
	dst := make([]float32, frames*2)
	v.ProcessMono(dst, src)
	return dst
}

func measureSineEarRMS(sampleRate int, azDeg, elDeg float32, freqHz float64) (leftRMS, rightRMS float64) {
	v := sound.NewBinauralVoice(sampleRate)
	v.SetDirection(azDeg, elDeg)
	v.Reset()
	const totalFrames = 2048
	const skipFrames = 512 // skip initial transient
	src := make([]float32, totalFrames)
	for n := range totalFrames {
		src[n] = float32(math.Sin(2.0 * math.Pi * freqHz * float64(n) / float64(sampleRate)))
	}
	dst := make([]float32, totalFrames*2)
	v.ProcessMono(dst, src)
	var sumL, sumR float64
	for n := skipFrames; n < totalFrames; n++ {
		l := float64(dst[n*2])
		r := float64(dst[n*2+1])
		sumL += l * l
		sumR += r * r
	}
	count := float64(totalFrames - skipFrames)
	return math.Sqrt(sumL / count), math.Sqrt(sumR / count)
}

func TestHRTFAzimuth90ProducesMeasurableITDAndFrequencyDependentILD(t *testing.T) {
	const sr = 48000
	ds := sound.DefaultHRTFDataset(sr)

	// 1. Theoretical Woodworth-Schlosberg ITD and measured impulse-response ITD at ±90° (~0.6-0.7 ms).
	itdPlus90 := ds.ITDSeconds(90, 0) * 1000.0
	itdMinus90 := ds.ITDSeconds(-90, 0) * 1000.0
	if !(itdPlus90 >= 0.60) || !(itdPlus90 <= 0.70) {
		t.Fatalf("ITDSeconds(+90°, 0°) = %.4f ms, want in [0.60, 0.70] ms", itdPlus90)
	}
	if !(math.Abs(itdPlus90+itdMinus90) <= 1e-6) {
		t.Fatalf("ITD symmetry broken: +90°=%.4f ms, -90°=%.4f ms", itdPlus90, itdMinus90)
	}

	irRight := captureHRTFImpulse(sr, 90, 0, 256)
	irLeft := captureHRTFImpulse(sr, -90, 0, 256)
	measRightMs := measureImpulseITDMs(irRight, sr)
	measLeftMs := measureImpulseITDMs(irLeft, sr)
	if !(measRightMs >= 0.60) || !(measRightMs <= 0.70) {
		t.Fatalf("measured ITD at +90° = %.4f ms, want in [0.60, 0.70] ms", measRightMs)
	}
	if !(measLeftMs <= -0.60) || !(measLeftMs >= -0.70) {
		t.Fatalf("measured ITD at -90° = %.4f ms, want in [-0.70, -0.60] ms", measLeftMs)
	}

	// Median plane and poles have zero ITD and identical L/R responses.
	for _, tc := range []struct {
		name   string
		az, el float32
	}{
		{"front", 0, 0},
		{"back", 180, 0},
		{"above", 0, 90},
		{"below", 0, -90},
	} {
		ir := captureHRTFImpulse(sr, tc.az, tc.el, 256)
		if itd := math.Abs(measureImpulseITDMs(ir, sr)); !(itd <= 0.02) {
			t.Fatalf("%s measured ITD = %.4f ms, want ~0 ms", tc.name, itd)
		}
		for n := range 256 {
			if diff := math.Abs(float64(ir[n*2] - ir[n*2+1])); !(diff <= 1e-5) {
				t.Fatalf("%s frame %d L=%v != R=%v (diff=%v)", tc.name, n, ir[n*2], ir[n*2+1], diff)
			}
		}
	}

	// 2. Frequency-dependent ILD at +90° and -90°: high frequencies exhibit markedly stronger ILD than low frequencies.
	freqs := []float64{250, 1500, 6000}
	ildRight := make([]float64, len(freqs))
	ildLeft := make([]float64, len(freqs))
	for i, f := range freqs {
		lR, rR := measureSineEarRMS(sr, 90, 0, f)
		if !(rR > lR) {
			t.Fatalf("+90° at %.0f Hz: rightRMS=%v <= leftRMS=%v, want right louder", f, rR, lR)
		}
		ildRight[i] = 20.0 * math.Log10(rR/lR)

		lL, rL := measureSineEarRMS(sr, -90, 0, f)
		if !(lL > rL) {
			t.Fatalf("-90° at %.0f Hz: leftRMS=%v <= rightRMS=%v, want left louder", f, lL, rL)
		}
		ildLeft[i] = 20.0 * math.Log10(lL/rL)

		if !(math.Abs(ildRight[i]-ildLeft[i]) <= 0.05) {
			t.Fatalf("ILD symmetry at %.0f Hz: +90°=%.2f dB vs -90°=%.2f dB", f, ildRight[i], ildLeft[i])
		}
	}
	if !(ildRight[2] > ildRight[1] && ildRight[1] > ildRight[0]) {
		t.Fatalf("ILD not monotonically frequency-dependent: 250Hz=%.2f dB, 1500Hz=%.2f dB, 6000Hz=%.2f dB",
			ildRight[0], ildRight[1], ildRight[2])
	}
	if !(ildRight[2]-ildRight[0] >= 8.0) {
		t.Fatalf("high-vs-low frequency ILD spread too small: 6kHz=%.2f dB vs 250Hz=%.2f dB (want >= 8 dB spread)",
			ildRight[2], ildRight[0])
	}
}

func TestHRTFFrontBackAndAboveBelowSpectralDistinction(t *testing.T) {
	const sr = 48000
	irFront := captureHRTFImpulse(sr, 0, 0, 256)
	irBack := captureHRTFImpulse(sr, 180, 0, 256)
	irAbove := captureHRTFImpulse(sr, 0, 80, 256)
	irBelow := captureHRTFImpulse(sr, 0, -80, 256)
	irZenith0 := captureHRTFImpulse(sr, 0, 90, 256)
	irZenith90 := captureHRTFImpulse(sr, 90, 90, 256)
	irNadir0 := captureHRTFImpulse(sr, 0, -90, 256)
	irNadir90 := captureHRTFImpulse(sr, 90, -90, 256)
	irNadirM135 := captureHRTFImpulse(sr, -135, -90, 256)

	bandAvgDB := func(ir []float32, loHz, hiHz float64) float64 {
		const steps = 16
		var sum float64
		for i := range steps {
			f := loHz + (hiHz-loHz)*float64(i)/float64(steps-1)
			sum += dftMagDB(ir, 0, sr, f)
		}
		return sum / float64(steps)
	}
	spectralRMSDiffDB := func(a, b []float32) float64 {
		const steps = 40
		var sumSq float64
		for i := range steps {
			f := 300.0 + (11000.0-300.0)*float64(i)/float64(steps-1)
			d := dftMagDB(a, 0, sr, f) - dftMagDB(b, 0, sr, f)
			sumSq += d * d
		}
		return math.Sqrt(sumSq / float64(steps))
	}

	// Front vs Back: front has stronger 3-8 kHz pinna presence than back; distinct transfer functions.
	frontHF := bandAvgDB(irFront, 3000, 8000)
	backHF := bandAvgDB(irBack, 3000, 8000)
	if !(frontHF-backHF >= 4.0) {
		t.Fatalf("front vs back 3-8 kHz contrast = %.2f dB (front=%.2f, back=%.2f), want >= 4 dB", frontHF-backHF, frontHF, backHF)
	}
	if fbDiff := spectralRMSDiffDB(irFront, irBack); !(fbDiff >= 3.0) {
		t.Fatalf("front vs back spectral RMS difference = %.2f dB, want >= 3 dB", fbDiff)
	}

	// Above vs Below: above has stronger 7-9.5 kHz Blauert overhead band; below has torso shadow + lower pinna notch.
	aboveOH := bandAvgDB(irAbove, 7000, 9500)
	belowOH := bandAvgDB(irBelow, 7000, 9500)
	if !(aboveOH-belowOH >= 6.0) {
		t.Fatalf("above vs below 7-9.5 kHz contrast = %.2f dB (above=%.2f, below=%.2f), want >= 6 dB", aboveOH-belowOH, aboveOH, belowOH)
	}
	if abDiff := spectralRMSDiffDB(irAbove, irBelow); !(abDiff >= 4.0) {
		t.Fatalf("above vs below spectral RMS difference = %.2f dB, want >= 4 dB", abDiff)
	}
	if fhDiff := spectralRMSDiffDB(irFront, irAbove); !(fhDiff >= 2.0) {
		t.Fatalf("horizon vs above spectral RMS difference = %.2f dB, want >= 2 dB", fhDiff)
	}
	if blDiff := spectralRMSDiffDB(irFront, irBelow); !(blDiff >= 2.0) {
		t.Fatalf("horizon vs below spectral RMS difference = %.2f dB, want >= 2 dB", blDiff)
	}

	// Zenith (+90°) and nadir (-90°) poles must be azimuth-invariant (no singularity at poles).
	for i := range irZenith0 {
		if !(math.Abs(float64(irZenith0[i]-irZenith90[i])) <= 1e-5) {
			t.Fatalf("zenith pole not azimuth-invariant at sample %d: az=0 (%v) != az=90 (%v)", i, irZenith0[i], irZenith90[i])
		}
		if !(math.Abs(float64(irNadir0[i]-irNadir90[i])) <= 1e-5) || !(math.Abs(float64(irNadir0[i]-irNadirM135[i])) <= 1e-5) {
			t.Fatalf("nadir pole not azimuth-invariant at sample %d: az=0 (%v), az=90 (%v), az=-135 (%v)", i, irNadir0[i], irNadir90[i], irNadirM135[i])
		}
	}
}

func TestHRTFContinuous360AzimuthAndElevationSweepsClickFreeAndZeroAllocs(t *testing.T) {
	const sr = 48000
	const blockFrames = 128

	// Compute natural max per-sample step of the 440 Hz test sine (peak 0.5).
	const testFreq = 440.0
	const amp = 0.5
	naturalMaxStep := amp * 2.0 * math.Pi * testFreq / float64(sr) // ~0.0288

	runSweep := func(name string, angleAt func(step int) (az, el float32), steps int) {
		t.Helper()
		v := sound.NewBinauralVoice(sr)
		az0, el0 := angleAt(0)
		v.SetDirection(az0, el0)
		v.Reset()

		block := make([]float32, blockFrames*2)
		var prevL, prevR float32
		var maxJump float64
		phase := 0.0
		phaseInc := 2.0 * math.Pi * testFreq / float64(sr)

		for s := range steps {
			az, el := angleAt(s)
			v.SetDirection(az, el)
			for f := range blockFrames {
				val := float32(amp * math.Sin(phase))
				block[f*2] = val
				block[f*2+1] = val
				phase += phaseInc
			}
			v.Process(block)
			for f := range blockFrames {
				l, r := block[f*2], block[f*2+1]
				if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
					t.Fatalf("%s step %d frame %d produced non-finite sample (%v, %v)", name, s, f, l, r)
				}
				if s > 2 || f > 64 {
					dl := math.Abs(float64(l - prevL))
					dr := math.Abs(float64(r - prevR))
					maxJump = max(maxJump, max(dl, dr))
				}
				prevL, prevR = l, r
			}
		}
		// Click-free bound: smooth sweep step stays well under 0.15 (a click/discontinuity jumps >0.3-0.8).
		if !(maxJump <= max(0.15, naturalMaxStep*5.0)) {
			t.Fatalf("%s max sample-to-sample jump = %.4f (natural sine step %.4f), indicates click/zipper noise",
				name, maxJump, naturalMaxStep)
		}
	}

	// Continuous 360° azimuth sweep crossing -180°/+180° wrapseam twice.
	runSweep("360deg-azimuth-sweep", func(step int) (float32, float32) {
		return float32(step*2 - 180), 0
	}, 360)

	// Continuous -90°..+90°.. -90° elevation sweep across both poles.
	runSweep("elevation-sweep", func(step int) (float32, float32) {
		tFrac := float64(step) / 180.0
		el := -90.0 + 180.0*tFrac
		if step > 180 {
			el = 90.0 - 180.0*float64(step-180)/180.0
		}
		return 35, float32(el)
	}, 360)

	// Abrupt 180° teleport (-90° -> +90°) must crossfade cleanly without single-sample click.
	runSweep("abrupt-teleport", func(step int) (float32, float32) {
		if step < 10 {
			return -90, 0
		}
		return 90, 0
	}, 25)

	// Zero-allocation verification during continuous sweep on BinauralVoice and SoftwareVoice.
	bv := sound.NewBinauralVoice(sr)
	stereoBuf := make([]float32, blockFrames*2)
	monoSrc := make([]float32, blockFrames)
	for i := range monoSrc {
		monoSrc[i] = float32(0.4 * math.Sin(2*math.Pi*440*float64(i)/float64(sr)))
		stereoBuf[i*2] = monoSrc[i]
		stereoBuf[i*2+1] = monoSrc[i]
	}
	var sweepDeg float32
	if allocs := testing.AllocsPerRun(200, func() {
		sweepDeg += 3
		bv.SetDirection(sweepDeg, 20)
		bv.Process(stereoBuf)
	}); allocs != 0 {
		t.Fatalf("BinauralVoice.Process allocated %v times/run, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(200, func() {
		sweepDeg += 3
		bv.SetDirection(sweepDeg, -25)
		bv.ProcessMono(stereoBuf, monoSrc)
	}); allocs != 0 {
		t.Fatalf("BinauralVoice.ProcessMono allocated %v times/run, want 0", allocs)
	}

	sv := sound.NewSoftwareVoice(sr, 2)
	sv.SetSpatialMode(sound.SpatialModeHRTF)
	sv.SetCutoffHz(4000)
	if allocs := testing.AllocsPerRun(200, func() {
		sweepDeg += 5
		sv.SetDirection(sweepDeg, 15)
		sv.SetGain(0.8)
		sv.Process(stereoBuf)
	}); allocs != 0 {
		t.Fatalf("SoftwareVoice.Process(SpatialModeHRTF) allocated %v times/run, want 0", allocs)
	}
}

func TestHRTFMonoAccessibilityBypassAcrossVoicesMixerAndSystemEnv(t *testing.T) {
	const sr = 48000

	// 1. BinauralVoice.SetMono(true) bypasses ITD and HRIR completely (L == R, zero lag, flat impulse).
	bv := sound.NewBinauralVoice(sr)
	bv.SetDirection(90, -60)
	bv.SetMono(true)
	bv.Reset()
	src := make([]float32, 128)
	src[0] = 0.75
	dst := make([]float32, 256)
	bv.ProcessMono(dst, src)
	if !(math.Abs(float64(dst[0]-0.75)) <= 1e-6) || !(math.Abs(float64(dst[1]-0.75)) <= 1e-6) {
		t.Fatalf("mono bypass impulse sample 0 = (%v, %v), want (0.75, 0.75) with zero ITD/FIR coloring", dst[0], dst[1])
	}
	for i := 2; i < len(dst); i++ {
		if !(math.Abs(float64(dst[i])) <= 1e-6) {
			t.Fatalf("mono bypass impulse left non-zero tail at %d: %v", i, dst[i])
		}
	}

	// 2. SoftwareMixer.SetMono(true) bypasses HRTF on both MixVoice and Binaural bus effects.
	sm := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: 2})
	sm.SetHeadphoneMode(true)
	if !sm.HeadphoneMode() || sm.SpatialMode() != sound.SpatialModeHRTF {
		t.Fatalf("SoftwareMixer headphone mode = (%v, %v), want (true, hrtf)", sm.HeadphoneMode(), sm.SpatialMode())
	}
	voice := sm.NewVoice()
	if voice.SpatialMode() != sound.SpatialModeHRTF {
		t.Fatalf("NewVoice did not inherit SpatialModeHRTF: got %v", voice.SpatialMode())
	}
	voice.SetDirection(90, 0)
	sm.SetBusEffects("binauralBus", sound.EffectChain{sound.Binaural(90, 0)})

	impStereo := make([]float32, 256*2)
	impStereo[0], impStereo[1] = 0.8, 0.8
	mixStereo := make([]float32, len(impStereo))
	sm.MixVoice(mixStereo, impStereo, "sfx", voice)
	if itd := measureImpulseITDMs(mixStereo, sr); !(itd >= 0.60) || !(itd <= 0.70) {
		t.Fatalf("SoftwareMixer HRTF MixVoice ITD = %.4f ms, want in [0.60, 0.70] ms", itd)
	}

	sm.SetMono(true)
	voice.Reset()
	mixMono := make([]float32, len(impStereo))
	sm.MixVoice(mixMono, impStereo, "sfx", voice)
	if !(math.Abs(float64(mixMono[0]-0.8)) <= 1e-6) || !(math.Abs(float64(mixMono[1]-0.8)) <= 1e-6) {
		t.Fatalf("SoftwareMixer mono MixVoice impulse[0] = (%v, %v), want (0.8, 0.8)", mixMono[0], mixMono[1])
	}
	// Verify binauralBus mono bypass produces exact zero-delay impulse (no ITD lag, no FIR tail) without voice.Reset().
	busMono := make([]float32, len(impStereo))
	sm.Mix(busMono, impStereo, "binauralBus")
	if !(math.Abs(float64(busMono[0]-0.8)) <= 1e-6) || !(math.Abs(float64(busMono[1]-0.8)) <= 1e-6) {
		t.Fatalf("SoftwareMixer mono binaural bus impulse[0] = (%v, %v), want (0.8, 0.8) with zero ITD delay", busMono[0], busMono[1])
	}
	for i := 2; i < len(busMono); i++ {
		if !(math.Abs(float64(busMono[i])) <= 1e-6) {
			t.Fatalf("SoftwareMixer mono binaural bus left non-zero FIR tail at %d: %v", i, busMono[i])
		}
	}

	// Verify repeated SoftwareMixer.MixVoice calls with m.Mono()=true and voice.Mono()=false do not flap
	// and settle cleanly into zero-delay uncolored mono while leaving voice.Mono() false.
	sm2 := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: 2})
	sm2.SetHeadphoneMode(true)
	liveVoice := sm2.NewVoice()
	liveVoice.SetDirection(90, 0)
	liveVoice.Reset()
	warmBuf := make([]float32, 64*2)
	for i := range warmBuf {
		warmBuf[i] = 0.25
	}
	sm2.MixVoice(make([]float32, len(warmBuf)), warmBuf, "sfx", liveVoice) // prime voice in HRTF
	sm2.SetMono(true)
	// Drain crossfade over multiple small blocks (< crossfadeSamples) without calling Reset.
	zeroIn := make([]float32, 64*2)
	for range 6 {
		sm2.MixVoice(make([]float32, len(zeroIn)), zeroIn, "sfx", liveVoice)
	}
	if liveVoice.Mono() {
		t.Fatal("MixVoice under SoftwareMixer.SetMono(true) should not mutate voice.Mono()")
	}
	// After settling in mono, a fresh impulse has zero ITD lag and zero FIR tail, and direction changes do not re-trigger fades.
	liveVoice.SetDirection(-90, 45)
	settledOut := make([]float32, len(impStereo))
	sm2.MixVoice(settledOut, impStereo, "sfx", liveVoice)
	if !(math.Abs(float64(settledOut[0]-0.8)) <= 1e-6) || !(math.Abs(float64(settledOut[1]-0.8)) <= 1e-6) {
		t.Fatalf("settled MixVoice mono impulse[0] = (%v, %v), want (0.8, 0.8)", settledOut[0], settledOut[1])
	}
	for i := 2; i < len(settledOut); i++ {
		if !(math.Abs(float64(settledOut[i])) <= 1e-6) {
			t.Fatalf("settled MixVoice mono left non-zero tail at %d: %v", i, settledOut[i])
		}
	}

	// 3. Realtime Mixer: Listener3D.SpatialMode / Mixer.SetHeadphoneMode + Mixer.SetMono + audio.SetMonoOutput sync.
	app, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate:  sr,
		Channels:    2,
		BlockFrames: 256,
	})
	mixer.SetListener3D(sound.Listener3D{
		Position:    sound.V3(0, 0, 0),
		Forward:     sound.V3(0, 0, -1),
		Up:          sound.V3(0, 1, 0),
		SpatialMode: sound.SpatialModeHRTF,
	})

	impulsePCM := sound.PCM{Samples: make([]float64, 512), SampleRate: sr, Channels: 1}
	impulsePCM.Samples[0] = 0.9
	impFX := mixer.PCMEffect(impulsePCM, "sfx", 8)

	// One-shot PlayAt3D at +90° right produces full HRTF ITD.
	if !impFX.PlayAt3D(mixer.Listener3D(), sound.V3(5, 0, 0), audio.Voice{Volume: 1}) {
		t.Fatal("PlayAt3D failed")
	}
	bufHRTF := renderBlocks(out, 1, 256, 2)
	if itd := measureImpulseITDMs(bufHRTF, sr); !(itd >= 0.60) || !(itd <= 0.70) {
		t.Fatalf("Realtime PlayAt3D HRTF ITD = %.4f ms, want in [0.60, 0.70] ms", itd)
	}
	renderBlocks(out, 2, 256, 2) // finish one-shot

	// Enabling mono on Mixer propagates to audio.SetMonoOutput and cleanly bypasses HRTF (zero ITD, L==R, zero delay).
	mixer.SetMono(true)
	app.Settle()
	if !app.AudioMono {
		t.Fatal("Mixer.SetMono(true) did not propagate to audio.SetMonoOutput")
	}
	if !impFX.PlayAt3D(mixer.Listener3D(), sound.V3(5, 0, 0), audio.Voice{Volume: 1}) {
		t.Fatal("PlayAt3D under mono failed")
	}
	bufMono := renderBlocks(out, 1, 256, 2)
	if !(math.Abs(float64(bufMono[0]-0.9)) <= 1e-5) || !(math.Abs(float64(bufMono[1]-0.9)) <= 1e-5) {
		t.Fatalf("Realtime mono HRTF bypass sample 0 = (%v, %v), want (0.9, 0.9) without ITD delay", bufMono[0], bufMono[1])
	}
	for i := 2; i < len(bufMono); i++ {
		if !(math.Abs(float64(bufMono[i])) <= 1e-5) {
			t.Fatalf("Realtime mono HRTF bypass left tail at %d: %v", i, bufMono[i])
		}
	}
	renderBlocks(out, 2, 256, 2)

	// Disabling mono restores audio.SetMonoOutput(false) and HRTF ITD.
	mixer.SetMono(false)
	app.Settle()
	if app.AudioMono {
		t.Fatal("Mixer.SetMono(false) did not clear audio.SetMonoOutput")
	}
	pb := impFX.Play3D(sound.V3(-5, 0, 0), audio.Voice{Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("Play3D at -90° did not start")
	}
	bufLeft := renderBlocks(out, 1, 256, 2)
	if itd := measureImpulseITDMs(bufLeft, sr); !(itd <= -0.60) || !(itd >= -0.70) {
		t.Fatalf("Realtime Play3D at -90° HRTF ITD = %.4f ms, want in [-0.70, -0.60] ms", itd)
	}

	// 4. System accessibility env.MonoAudio() == true also cleanly bypasses HRTF.
	var sysOut *fakePCMOutput
	var sysMixer *sound.Mixer
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		sysMixer, err = sound.NewRealtimeMixer(cx, "sys_mono_hrtf", sound.SoftwareOutputOptions{
			SampleRate: sr,
			Channels:   2,
			OpenOutput: func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
				sysOut = &fakePCMOutput{cfg: cfg}
				return sysOut, nil
			},
		})
		if err != nil {
			t.Errorf("NewRealtimeMixer: %v", err)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true, MonoAudio: true}))

	sysMixer.SetHeadphoneMode(true)
	if !sysMixer.Mono() {
		t.Fatal("expected Mixer.Mono() == true under Environment.MonoAudio")
	}
	sysFX := sysMixer.PCMEffect(impulsePCM, "sfx", 4)
	sysFX.Play3D(sound.V3(5, 0, 0), audio.Voice{Volume: 1}, sound.Spatial3DOptions{})
	sysBuf := renderBlocks(sysOut, 1, 256, 2)
	if !(math.Abs(float64(sysBuf[0]-0.9)) <= 1e-5) || !(math.Abs(float64(sysBuf[1]-0.9)) <= 1e-5) {
		t.Fatalf("system MonoAudio HRTF bypass sample 0 = (%v, %v), want (0.9, 0.9)", sysBuf[0], sysBuf[1])
	}
}

func TestRealtimeMixerHRTFRaceSafetyAndZeroAllocs(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate:  sr,
		Channels:    2,
		MaxVoices:   64,
		BlockFrames: 256,
	})

	mixer.SetHeadphoneMode(true)
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      80,
	}
	mixer.SetListener3D(l)

	sfx := mixer.PCMEffect(makeSinePCM(660, 0.4, 2048, sr, 1), "sfx", 0)
	pb1 := sfx.Play3D(sound.V3(8, 2, -6), audio.Voice{Loop: true, Volume: 0.8}, sound.Spatial3DOptions{FarCutoffHz: 2500})
	pb2 := sfx.Play3D(sound.V3(-6, -3, 8), audio.Voice{Loop: true, Volume: 0.7}, sound.Spatial3DOptions{})
	defer pb1.Stop()
	defer pb2.Stop()

	// Concurrent -race stress: continuously render while orbiting sources, turning head, and toggling headphone/mono modes.
	done := make(chan struct{})
	renderDone := make(chan struct{})
	var renderCalls atomic.Int64
	go func() {
		defer close(renderDone)
		buf := make([]float32, 256*2)
		for {
			select {
			case <-done:
				return
			default:
			}
			n := out.render(buf)
			if n != 256 {
				t.Errorf("Render returned %d, want 256", n)
				return
			}
			for _, s := range buf {
				if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
					t.Errorf("Render produced non-finite sample: %v", s)
					return
				}
			}
			renderCalls.Add(1)
		}
	}()

	for i := range 240 {
		ang := float64(i) * (2.0 * math.Pi / 60.0)
		pb1.SetPosition(sound.V3(float32(10*math.Sin(ang)), float32(6*math.Sin(ang*0.5)), float32(-10*math.Cos(ang))))
		pb2.SetPosition(sound.V3(float32(-8*math.Cos(ang)), float32(4*math.Cos(ang)), float32(8*math.Sin(ang))))
		if i%15 == 0 {
			l.Forward = sound.V3(float32(math.Sin(ang*0.25)), 0, float32(-math.Cos(ang*0.25)))
			mixer.SetListener3D(l)
		}
		if i%40 == 0 {
			mixer.SetHeadphoneMode((i/40)%2 == 0)
		}
		if i%60 == 0 {
			mixer.SetMono((i/60)%2 == 1)
		}
	}
	for renderCalls.Load() < 5 {
		time.Sleep(time.Millisecond)
	}
	close(done)
	<-renderDone

	mixer.SetMono(false)
	mixer.SetHeadphoneMode(true)
	buf := make([]float32, 256*2)
	out.render(buf) // warmup
	allocs := testing.AllocsPerRun(100, func() {
		if n := out.render(buf); n != 256 {
			t.Fatalf("Render returned %d, want 256", n)
		}
	})
	if allocs != 0 {
		t.Fatalf("HRTF audio Render allocated %v times/run, want 0", allocs)
	}
}

func TestHRTFBusEffectCustomDatasetListenerAnglesAndEdgeCases(t *testing.T) {
	// Listener3D.Direction & Spatial3D.AzimuthDeg/ElevationDeg conventions.
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
	}
	cases := []struct {
		name           string
		pos            sound.Vec3
		wantAz, wantEl float32
	}{
		{"front", sound.V3(0, 0, -10), 0, 0},
		{"right", sound.V3(10, 0, 0), 90, 0},
		{"left", sound.V3(-10, 0, 0), -90, 0},
		{"behind", sound.V3(0, 0, 10), 180, 0},
		{"above", sound.V3(0, 10, 0), 0, 90},
		{"below", sound.V3(0, -10, 0), 0, -90},
		{"front-right-up45", sound.V3(1, float32(math.Sqrt2), -1), 45, 45},
	}
	for _, tc := range cases {
		az, el, ok := l.Direction(tc.pos)
		if !ok {
			t.Fatalf("%s: Direction returned ok=false", tc.name)
		}
		if !(math.Abs(float64(az-tc.wantAz)) <= 0.1) || !(math.Abs(float64(el-tc.wantEl)) <= 0.1) {
			t.Fatalf("%s: Direction = (%.2f, %.2f), want (%.2f, %.2f)", tc.name, az, el, tc.wantAz, tc.wantEl)
		}
		sp := l.Spatialize(tc.pos, sound.Spatial3DOptions{})
		if !(math.Abs(float64(sp.AzimuthDeg-tc.wantAz)) <= 0.1) || !(math.Abs(float64(sp.ElevationDeg-tc.wantEl)) <= 0.1) {
			t.Fatalf("%s: Spatialize angles = (%.2f, %.2f), want (%.2f, %.2f)", tc.name, sp.AzimuthDeg, sp.ElevationDeg, tc.wantAz, tc.wantEl)
		}
	}
	if _, _, ok := l.Direction(sound.V3(0, 0, 0)); ok {
		t.Fatal("Direction at listener origin should return ok=false")
	}

	// SpatialMode.String
	if sound.SpatialModeStereo.String() != "stereo" || sound.SpatialModeHRTF.String() != "hrtf" {
		t.Fatalf("SpatialMode.String() = (%q, %q)", sound.SpatialModeStereo.String(), sound.SpatialModeHRTF.String())
	}

	// Binaural BusEffect works offline (ProcessSamples) and rejects RegisterEffect override.
	if err := sound.RegisterEffect("binaural", func(map[string]any) (sound.BusEffect, error) {
		return sound.Gain(1), nil
	}); err == nil {
		t.Fatal("RegisterEffect(\"binaural\") succeeded, want built-in error")
	}
	samples := make([]float64, 512*2)
	samples[0], samples[1] = 1.0, 1.0
	sound.Binaural(90, 0).ProcessSamples(samples, 48000, 2)
	f32 := make([]float32, len(samples))
	for i, s := range samples {
		f32[i] = float32(s)
	}
	if itd := measureImpulseITDMs(f32, 48000); !(itd >= 0.60) || !(itd <= 0.70) {
		t.Fatalf("offline Binaural(90, 0).ProcessSamples ITD = %.4f ms, want in [0.60, 0.70] ms", itd)
	}

	// Sample rates from 8 kHz to 96 kHz all build cleanly and produce accurate ITD.
	for _, sr := range []int{8000, 22050, 44100, 48000, 96000} {
		ir := captureHRTFImpulse(sr, 90, 0, 512)
		itd := measureImpulseITDMs(ir, sr)
		if !(itd >= 0.55) || !(itd <= 0.75) {
			t.Fatalf("sr=%d Hz +90° ITD = %.4f ms, want ~0.65 ms", sr, itd)
		}
	}

	// Custom NewHRTFDataset validation & operation.
	if _, err := sound.NewHRTFDataset(sound.HRTFDatasetConfig{}); err == nil {
		t.Fatal("NewHRTFDataset accepted zero config")
	}
	leftIR := make([]float32, 2*4*4)
	rightIR := make([]float32, 2*4*4)
	for i := 0; i < 2*4; i++ {
		leftIR[i*4] = 0.5
		rightIR[i*4] = 1.0
	}
	customDS, err := sound.NewHRTFDataset(sound.HRTFDatasetConfig{
		SampleRate:     48000,
		Taps:           4,
		ElevationCount: 2,
		AzimuthCount:   4,
		LeftIR:         leftIR,
		RightIR:        rightIR,
	})
	if err != nil {
		t.Fatalf("NewHRTFDataset valid: %v", err)
	}
	cv := sound.NewBinauralVoiceWithDataset(customDS)
	cv.SetDirection(0, 0)
	cv.Reset()
	in := make([]float32, 64)
	in[0] = 1.0
	out := make([]float32, 128)
	cv.ProcessMono(out, in)
	var peakL, peakR float32
	for i := 0; i < len(out); i += 2 {
		peakL = max(peakL, float32(math.Abs(float64(out[i]))))
		peakR = max(peakR, float32(math.Abs(float64(out[i+1]))))
	}
	if !(math.Abs(float64(peakL-0.5)) <= 0.05) || !(math.Abs(float64(peakR-1.0)) <= 0.05) {
		t.Fatalf("custom HRTFDataset peaks = (L=%v, R=%v), want ~(0.5, 1.0)", peakL, peakR)
	}

	// Nil and NaN safety.
	var nilBV *sound.BinauralVoice
	nilBV.SetDirection(float32(math.NaN()), float32(math.Inf(1)))
	nilBV.SetDirectionVec(1, 0, 0)
	nilBV.SetDirectionFromListener(l, sound.V3(1, 0, 0))
	nilBV.SetGain(1)
	nilBV.SetMono(true)
	nilBV.SetCrossfadeSamples(64)
	nilBV.Reset()
	nilBV.Process(out)
	nilBV.ProcessMono(out, in)

	bv := sound.NewBinauralVoice(48000)
	bv.SetDirection(float32(math.NaN()), float32(math.NaN()))
	bv.SetGain(float32(math.NaN()))
	bv.Process(out)
	for i, s := range out {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("NaN input produced non-finite output[%d] = %v", i, s)
		}
	}

	// Regression: NaN elevation in ITDSeconds / Interpolate must return finite delays and taps.
	ds := sound.DefaultHRTFDataset(48000)
	nan32 := float32(math.NaN())
	if itd := ds.ITDSeconds(90, nan32); math.IsNaN(itd) || math.IsInf(itd, 0) || !(itd >= 0.60e-3) || !(itd <= 0.70e-3) {
		t.Fatalf("ITDSeconds(90, NaN) = %v, want finite ~0.656ms", itd)
	}
	tapsL := make([]float32, ds.Taps())
	tapsR := make([]float32, ds.Taps())
	dl, dr := ds.Interpolate(90, nan32, tapsL, tapsR)
	if math.IsNaN(float64(dl)) || math.IsInf(float64(dl), 0) || math.IsNaN(float64(dr)) || math.IsInf(float64(dr), 0) {
		t.Fatalf("Interpolate(90, NaN) returned non-finite delays (%v, %v)", dl, dr)
	}
	for i := range tapsL {
		if math.IsNaN(float64(tapsL[i])) || math.IsInf(float64(tapsL[i]), 0) || math.IsNaN(float64(tapsR[i])) || math.IsInf(float64(tapsR[i]), 0) {
			t.Fatalf("Interpolate(90, NaN) tap[%d] non-finite (%v, %v)", i, tapsL[i], tapsR[i])
		}
	}

	// Regression: NewHRTFDataset refuses huge dimensions that would overflow int multiplication.
	if _, err := sound.NewHRTFDataset(sound.HRTFDatasetConfig{
		SampleRate:     48000,
		Taps:           64,
		ElevationCount: math.MaxInt / 2,
		AzimuthCount:   4,
	}); err == nil {
		t.Fatal("NewHRTFDataset accepted overflowing ElevationCount * AzimuthCount")
	}

	// Regression: NaN / ±Inf PCM samples must never poison BinauralVoice.ring for subsequent finite samples.
	bvPoison := sound.NewBinauralVoice(48000)
	bvPoison.SetDirection(60, 15)
	bvPoison.Reset()
	dirtyStereo := []float32{
		float32(math.NaN()), float32(math.Inf(1)),
		float32(math.Inf(-1)), 0.5,
		0.5, 0.5,
		0.25, 0.25,
	}
	bvPoison.Process(dirtyStereo)
	cleanBlock := make([]float32, 128*2)
	for f := range 128 {
		v := float32(0.5 * math.Sin(2*math.Pi*440*float64(f)/48000))
		cleanBlock[f*2], cleanBlock[f*2+1] = v, v
	}
	bvPoison.Process(cleanBlock)
	for i, s := range dirtyStereo {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("Process dirtyStereo[%d] = %v, want finite", i, s)
		}
	}
	for i, s := range cleanBlock {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("Process cleanBlock[%d] = %v after dirty input (ring poisoned)", i, s)
		}
	}

	bvPoisonMono := sound.NewBinauralVoice(48000)
	bvPoisonMono.SetDirection(-60, -15)
	bvPoisonMono.Reset()
	dirtyMono := []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)), 0.5, 0.25, 0.25}
	dirtyOut := make([]float32, len(dirtyMono)*2)
	bvPoisonMono.ProcessMono(dirtyOut, dirtyMono)
	cleanMono := make([]float32, 128)
	for f := range 128 {
		cleanMono[f] = float32(0.5 * math.Sin(2*math.Pi*440*float64(f)/48000))
	}
	cleanOut := make([]float32, len(cleanMono)*2)
	bvPoisonMono.ProcessMono(cleanOut, cleanMono)
	for i, s := range cleanOut {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("ProcessMono cleanOut[%d] = %v after dirty input (ring poisoned)", i, s)
		}
	}
}

func TestHRTFRearGainConsistencyAndLiveMonoToggleClickFree(t *testing.T) {
	const sr = 48000

	// 1. Hardware playback keeps DefaultRearGain even when Listener3D.SpatialMode == SpatialModeHRTF or SetHeadphoneMode(true).
	hm := startMixed(t)
	hm.click.Limit = 16
	hm.mixer.SetHeadphoneMode(true)
	hrtfListener := sound.Listener3D{
		Position:    sound.V3(0, 0, 0),
		Forward:     sound.V3(0, 0, -1),
		Up:          sound.V3(0, 1, 0),
		SpatialMode: sound.SpatialModeHRTF,
	}
	hm.mixer.SetListener3D(hrtfListener)
	behind := sound.V3(0, 0, 5)
	if !hm.click.PlayAt3D(hrtfListener, behind, audio.Voice{Volume: 1}) {
		t.Fatal("hardware PlayAt3D failed")
	}
	hwPB := hm.click.Play3D(behind, audio.Voice{Volume: 1, Loop: true}, sound.Spatial3DOptions{})
	if !hwPB.Playing() {
		t.Fatal("hardware Play3D failed")
	}
	defer hwPB.Stop()
	plays := hm.plays()
	if len(plays) != 2 {
		t.Fatalf("hardware plays = %d, want 2", len(plays))
	}
	if !near(plays[0].Volume, sound.DefaultRearGain) || !near(plays[1].Volume, sound.DefaultRearGain) || !near(hwPB.Gain(), sound.DefaultRearGain) {
		t.Fatalf("hardware rear gains = (PlayAt3D=%v, Play3D=%v, pb.Gain=%v), want DefaultRearGain=%v",
			plays[0].Volume, plays[1].Volume, hwPB.Gain(), sound.DefaultRearGain)
	}

	// 2. Realtime software mixer: SetHeadphoneMode(true) with a default stereo Listener3D skips DefaultRearGain (gain == 1.0),
	//    and toggling SetMono(true) re-applies DefaultRearGain (0.7) on live Playback3D and new PlayAt3D.
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate:  sr,
		Channels:    2,
		BlockFrames: 256,
	})
	stereoListener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		// SpatialMode left at default SpatialModeStereo; mixer.SetHeadphoneMode(true) activates HRTF.
	}
	mixer.SetListener3D(stereoListener)
	mixer.SetHeadphoneMode(true)

	// Use an exact-period sine (480 Hz at 48 kHz = 100 samples/cycle, 4800 samples = 48 exact cycles)
	// so loop wraps introduce zero discontinuity.
	toneFX := mixer.PCMEffect(makeSinePCM(480, 0.5, 4800, sr, 1), "sfx", 8)
	pb := toneFX.Play3D(behind, audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("software Play3D did not start")
	}
	defer pb.Stop()
	if !near(pb.Gain(), 1.0) {
		t.Fatalf("software Play3D under SetHeadphoneMode(true) with stereo Listener3D: Gain = %v, want 1.0 (no double rear attenuation)", pb.Gain())
	}

	// Turning SetMono(true) bypasses HRTF and restores DefaultRearGain on the live Playback3D immediately.
	mixer.SetMono(true)
	if !near(pb.Gain(), sound.DefaultRearGain) {
		t.Fatalf("software Play3D after SetMono(true): Gain = %v, want DefaultRearGain=%v", pb.Gain(), sound.DefaultRearGain)
	}
	// Turning SetMono(false) restores HRTF and removes DefaultRearGain again.
	mixer.SetMono(false)
	if !near(pb.Gain(), 1.0) {
		t.Fatalf("software Play3D after SetMono(false): Gain = %v, want 1.0", pb.Gain())
	}

	// One-shot PlayAt3D with SetHeadphoneMode(true) and stereoListener also skips DefaultRearGain,
	// whereas SetMono(true) restores DefaultRearGain.
	impPCM := sound.PCM{Samples: make([]float64, 512), SampleRate: sr, Channels: 1}
	impPCM.Samples[0] = 1.0
	impFX := mixer.PCMEffect(impPCM, "sfx", 8)
	pb.Stop()
	renderBlocks(out, 2, 256, 2) // drain stop

	mixer.SetMono(true)
	if !impFX.PlayAt3D(stereoListener, behind, audio.Voice{Volume: 1}) {
		t.Fatal("mono PlayAt3D behind failed")
	}
	monoBehind := renderBlocks(out, 1, 256, 2)
	if !(math.Abs(float64(monoBehind[0]-sound.DefaultRearGain)) <= 1e-4) || !(math.Abs(float64(monoBehind[1]-sound.DefaultRearGain)) <= 1e-4) {
		t.Fatalf("mono PlayAt3D behind impulse[0] = (%v, %v), want DefaultRearGain=%v", monoBehind[0], monoBehind[1], sound.DefaultRearGain)
	}
	renderBlocks(out, 2, 256, 2)
	mixer.SetMono(false)

	// 3. Direct BinauralVoice live HRTF <-> mono toggle crossfades click-free in both directions.
	const blockFrames = 128
	{
		bv := sound.NewBinauralVoice(sr)
		bv.SetDirection(90, 0)
		bv.Reset()
		phase := 0.0
		phaseInc := 2.0 * math.Pi * 480.0 / float64(sr)
		blk := make([]float32, blockFrames*2)
		fill := func() {
			for f := range blockFrames {
				v := float32(0.5 * math.Sin(phase))
				blk[f*2], blk[f*2+1] = v, v
				phase += phaseInc
			}
		}
		for range 4 {
			fill()
			bv.Process(blk)
		}
		prevL, prevR := blk[(blockFrames-1)*2], blk[(blockFrames-1)*2+1]
		var bvMaxJump float64
		step := func() {
			fill()
			bv.Process(blk)
			for f := range blockFrames {
				l, r := blk[f*2], blk[f*2+1]
				bvMaxJump = max(bvMaxJump, max(math.Abs(float64(l-prevL)), math.Abs(float64(r-prevR))))
				prevL, prevR = l, r
			}
		}
		bv.SetMono(true)
		for range 4 {
			step()
		}
		bv.SetMono(false)
		for range 4 {
			step()
		}
		// Negated so a NaN, which max propagates, fails the check instead of passing it.
		if !(bvMaxJump <= 0.10) {
			t.Fatalf("BinauralVoice live HRTF <-> mono max sample jump = %.4f, want <= 0.10", bvMaxJump)
		}
	}

	// 4. Live Mono toggle on a running HRTF voice in rtEngine.render keeps the ring warm and
	//    crossfades cleanly back into HRTF on SetMono(false) without resetting or clicking.
	pbRight := toneFX.Play3D(sound.V3(5, 0, 0), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{})
	if !pbRight.Playing() {
		t.Fatal("Play3D right failed")
	}
	defer pbRight.Stop()

	buf := make([]float32, blockFrames*2)
	for range 4 {
		out.render(buf)
	}

	// Toggle HRTF -> Mono live: every emitted frame enforces L == R immediately (mono contract),
	// and transitions smoothly within the mono signal.
	mixer.SetMono(true)
	var monoTailJump float64
	var prevL, prevR float32
	for b := range 6 {
		out.render(buf)
		for f := range blockFrames {
			l, r := buf[f*2], buf[f*2+1]
			if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
				t.Fatalf("HRTF->mono block %d frame %d non-finite (%v, %v)", b, f, l, r)
			}
			if !(math.Abs(float64(l-r)) <= 1e-5) {
				t.Fatalf("HRTF->mono block %d frame %d L=%v != R=%v", b, f, l, r)
			}
			if b > 0 || f > 0 {
				monoTailJump = max(monoTailJump, math.Abs(float64(l-prevL)))
			}
			prevL, prevR = l, r
		}
	}
	if !(monoTailJump <= 0.10) {
		t.Fatalf("rtEngine HRTF->mono transition max sample jump = %.4f, want <= 0.10", monoTailJump)
	}

	// Toggle Mono -> HRTF live: every sample including frame 0 must crossfade smoothly with the warm ring buffer.
	mixer.SetMono(false)
	var restoreJump float64
	for b := range 6 {
		out.render(buf)
		for f := range blockFrames {
			l, r := buf[f*2], buf[f*2+1]
			if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
				t.Fatalf("mono->HRTF block %d frame %d non-finite (%v, %v)", b, f, l, r)
			}
			restoreJump = max(restoreJump, max(math.Abs(float64(l-prevL)), math.Abs(float64(r-prevR))))
			prevL, prevR = l, r
		}
	}
	if !(restoreJump <= 0.10) {
		t.Fatalf("rtEngine mono->HRTF restore max sample jump = %.4f, want <= 0.10 (warm ring crossfade)", restoreJump)
	}
}

func TestPanningModelSoftwareVoiceHRTFAndDistanceLowPass(t *testing.T) {
	const sr = 48000

	// PanningModel.String() canonical names.
	if sound.PanningEqualPower.String() != "equalpower" || sound.PanningHRTF.String() != "hrtf" || sound.PanningModel(99).String() != "equalpower" {
		t.Fatalf("PanningModel.String() = (%q, %q, %q)", sound.PanningEqualPower.String(), sound.PanningHRTF.String(), sound.PanningModel(99).String())
	}

	// Nil safety and SpatialMode <-> PanningModel synchronization.
	var nilSV *sound.SoftwareVoice
	nilSV.SetPanningModel(sound.PanningHRTF)
	if nilSV.PanningModel() != sound.PanningEqualPower {
		t.Fatalf("nil SoftwareVoice.PanningModel() = %v, want PanningEqualPower", nilSV.PanningModel())
	}

	sv := sound.NewSoftwareVoice(sr, 2)
	if sv.PanningModel() != sound.PanningEqualPower {
		t.Fatalf("default PanningModel = %v, want PanningEqualPower", sv.PanningModel())
	}
	sv.SetPanningModel(sound.PanningHRTF)
	if sv.PanningModel() != sound.PanningHRTF || sv.SpatialMode() != sound.SpatialModeHRTF {
		t.Fatalf("after SetPanningModel(PanningHRTF): model=%v mode=%v", sv.PanningModel(), sv.SpatialMode())
	}
	sv.SetSpatialMode(sound.SpatialModeStereo)
	if sv.PanningModel() != sound.PanningEqualPower {
		t.Fatalf("after SetSpatialMode(SpatialModeStereo): model=%v, want PanningEqualPower", sv.PanningModel())
	}
	sv.SetPanningModel(sound.PanningHRTF)

	// 1. Mono source panned +90° right via SoftwareVoice + PanningHRTF: ITD ~0.6-0.7 ms and HF head-shadow on left ear.
	sv.SetDirection(90, 0)
	sv.Reset()
	impStereo := make([]float32, 256*2)
	impStereo[0], impStereo[1] = 1.0, 1.0
	sv.Process(impStereo)
	if itd := measureImpulseITDMs(impStereo, sr); !(itd >= 0.60) || !(itd <= 0.70) {
		t.Fatalf("SoftwareVoice(PanningHRTF) +90° ITD = %.4f ms, want in [0.60, 0.70] ms", itd)
	}

	measureSVSine := func(az, el float32, freqHz float64) (leftRMS, rightRMS float64) {
		v := sound.NewSoftwareVoice(sr, 2)
		v.SetPanningModel(sound.PanningHRTF)
		v.SetDirection(az, el)
		v.Reset()
		const total = 2048
		const skip = 512
		blk := make([]float32, total*2)
		for n := range total {
			s := float32(math.Sin(2.0 * math.Pi * freqHz * float64(n) / float64(sr)))
			blk[n*2], blk[n*2+1] = s, s
		}
		v.Process(blk)
		var sumL, sumR float64
		for n := skip; n < total; n++ {
			l, r := float64(blk[n*2]), float64(blk[n*2+1])
			sumL += l * l
			sumR += r * r
		}
		cnt := float64(total - skip)
		return math.Sqrt(sumL / cnt), math.Sqrt(sumR / cnt)
	}
	loL, loR := measureSVSine(90, 0, 250)
	hiL, hiR := measureSVSine(90, 0, 6000)
	ildLo := 20.0 * math.Log10(loR/loL)
	ildHi := 20.0 * math.Log10(hiR/hiL)
	if !(ildHi > 10.0 && ildHi-ildLo >= 8.0) {
		t.Fatalf("SoftwareVoice(PanningHRTF) +90° head-shadow ILD too small: 250Hz=%.2f dB, 6kHz=%.2f dB", ildLo, ildHi)
	}

	// 2. Front vs back and positive vs negative elevation spectral cues on SoftwareVoice + PanningHRTF.
	captureSVIR := func(az, el float32) []float32 {
		v := sound.NewSoftwareVoice(sr, 2)
		v.SetPanningModel(sound.PanningHRTF)
		v.SetDirection(az, el)
		v.Reset()
		blk := make([]float32, 256*2)
		blk[0], blk[1] = 1.0, 1.0
		v.Process(blk)
		return blk
	}
	bandAvg := func(ir []float32, loHz, hiHz float64) float64 {
		const steps = 16
		var sum float64
		for i := range steps {
			f := loHz + (hiHz-loHz)*float64(i)/float64(steps-1)
			sum += dftMagDB(ir, 0, sr, f)
		}
		return sum / float64(steps)
	}
	frontIR := captureSVIR(0, 0)
	backIR := captureSVIR(180, 0)
	upIR := captureSVIR(0, 75)
	downIR := captureSVIR(0, -75)
	if diff := bandAvg(frontIR, 3000, 8000) - bandAvg(backIR, 3000, 8000); !(diff >= 4.0) {
		t.Fatalf("SoftwareVoice front vs back 3-8 kHz diff = %.2f dB, want >= 4 dB", diff)
	}
	if diff := bandAvg(upIR, 7000, 9500) - bandAvg(downIR, 7000, 9500); !(diff >= 5.0) {
		t.Fatalf("SoftwareVoice above vs below 7-9.5 kHz diff = %.2f dB, want >= 5 dB", diff)
	}

	// 3. Smooth click-free sweep + live cutoff modulation + zero heap allocations.
	sweepVoice := sound.NewSoftwareVoice(sr, 2)
	sweepVoice.SetPanningModel(sound.PanningHRTF)
	sweepVoice.SetDirection(-90, -30)
	sweepVoice.SetCutoffHz(8000)
	sweepVoice.Reset()
	const blockFrames = 128
	blk := make([]float32, blockFrames*2)
	phase := 0.0
	phaseInc := 2.0 * math.Pi * 440.0 / float64(sr)
	var prevL, prevR float32
	var maxJump float64
	for step := range 120 {
		az := float32(-90 + step*3)
		el := float32(-30 + step/2)
		sweepVoice.SetDirection(az, el)
		sweepVoice.SetCutoffHz(float32(8000 - step*50))
		for f := range blockFrames {
			s := float32(0.5 * math.Sin(phase))
			blk[f*2], blk[f*2+1] = s, s
			phase += phaseInc
		}
		sweepVoice.Process(blk)
		for f := range blockFrames {
			l, r := blk[f*2], blk[f*2+1]
			if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
				t.Fatalf("sweep step %d frame %d non-finite (%v, %v)", step, f, l, r)
			}
			if step > 2 {
				maxJump = max(maxJump, max(math.Abs(float64(l-prevL)), math.Abs(float64(r-prevR))))
			}
			prevL, prevR = l, r
		}
	}
	if !(maxJump <= 0.15) {
		t.Fatalf("SoftwareVoice PanningHRTF + cutoff sweep max sample jump = %.4f, want <= 0.15", maxJump)
	}

	var sweepAz float32
	var sweepCut float32 = 1200
	if allocs := testing.AllocsPerRun(200, func() {
		sweepAz += 4
		sweepCut += 25
		if sweepCut > 6000 {
			sweepCut = 1200
		}
		sweepVoice.SetDirection(sweepAz, 10)
		sweepVoice.SetCutoffHz(sweepCut)
		sweepVoice.Process(blk)
	}); allocs != 0 {
		t.Fatalf("SoftwareVoice.Process(PanningHRTF + live cutoff) allocated %v times/run, want 0", allocs)
	}

	// 4. Edge cases: empty / odd-length buffers, mono channel fallback, NaN/Inf input biquad safety.
	sweepVoice.Process(nil)
	sweepVoice.Process([]float32{0.5}) // odd length for stereo: safe no-op

	monoSV := sound.NewSoftwareVoice(sr, 1)
	monoSV.SetPanningModel(sound.PanningHRTF)
	monoSV.SetCutoffHz(1000)
	monoBuf := []float32{0.5, 0.5, 0.5, 0.5}
	monoSV.Process(monoBuf)
	for i, s := range monoBuf {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("mono SoftwareVoice[%d] = %v, want finite", i, s)
		}
	}

	// Non-finite input samples with active low-pass filter must not poison IIR delay state in either panning model.
	for _, model := range []sound.PanningModel{sound.PanningEqualPower, sound.PanningHRTF} {
		v := sound.NewSoftwareVoice(sr, 2)
		v.SetPanningModel(model)
		v.SetDirection(45, 10)
		v.SetCutoffHz(1200)
		v.Reset()
		dirty := []float32{
			float32(math.NaN()), float32(math.Inf(1)),
			float32(math.Inf(-1)), 0.5,
			0.25, 0.25,
		}
		v.Process(dirty)
		clean := make([]float32, 64*2)
		for f := range 64 {
			s := float32(0.4 * math.Sin(2*math.Pi*300*float64(f)/float64(sr)))
			clean[f*2], clean[f*2+1] = s, s
		}
		v.Process(clean)
		for i, s := range clean {
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
				t.Fatalf("model=%v clean[%d]=%v after NaN/Inf input (biquad state poisoned)", model, i, s)
			}
		}
		// Zeroing gain clears filter state cleanly without NaN when gain returns.
		v.SetGain(0)
		v.Process(clean)
		v.SetGain(1)
		v.Process(clean)
		for i, s := range clean {
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
				t.Fatalf("model=%v clean[%d]=%v after SetGain(0)->SetGain(1)", model, i, s)
			}
		}
	}
}

func TestPlayback3DPerSourcePanningHRTFAndLiveSetListener3DDistanceLowPass(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate:  sr,
		Channels:    2,
		BlockFrames: 256,
	})

	// Leave BOTH Mixer.SpatialMode() and Listener3D.SpatialMode at default SpatialModeStereo.
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      100,
	}
	mixer.SetListener3D(l)

	// 1. Per-source PanningHRTF produces ~0.65 ms ITD on a default stereo Mixer/Listener,
	//    while PanningEqualPower produces 0 ms ITD.
	impPCM := sound.PCM{Samples: make([]float64, 512), SampleRate: sr, Channels: 1}
	impPCM.Samples[0] = 0.9
	impFX := mixer.PCMEffect(impPCM, "sfx", 8)

	pbHRTF := impFX.Play3D(sound.V3(5, 0, 0), audio.Voice{Volume: 1}, sound.Spatial3DOptions{
		PanningModel: sound.PanningHRTF,
	})
	if !pbHRTF.Playing() {
		t.Fatal("per-source PanningHRTF Play3D did not start")
	}
	hrtfBuf := renderBlocks(out, 1, 256, 2)
	if itd := measureImpulseITDMs(hrtfBuf, sr); !(itd >= 0.60) || !(itd <= 0.70) {
		t.Fatalf("per-source PanningHRTF +90° ITD = %.4f ms, want in [0.60, 0.70] ms", itd)
	}
	renderBlocks(out, 2, 256, 2) // drain one-shot

	pbEq := impFX.Play3D(sound.V3(5, 0, 0), audio.Voice{Volume: 1}, sound.Spatial3DOptions{
		PanningModel: sound.PanningEqualPower,
	})
	if !pbEq.Playing() {
		t.Fatal("PanningEqualPower Play3D did not start")
	}
	eqBuf := renderBlocks(out, 1, 256, 2)
	if !(math.Abs(float64(eqBuf[0])) <= 1e-5) || !(eqBuf[1] >= 0.8) {
		t.Fatalf("PanningEqualPower +90° sample 0 = (%v, %v), want (0, ~0.9*sqrt2)", eqBuf[0], eqBuf[1])
	}
	renderBlocks(out, 2, 256, 2)

	// 2. Per-source PanningHRTF skips flat DefaultRearGain behind listener while PanningEqualPower keeps it;
	//    SetMono(true) restores DefaultRearGain on the live per-source PanningHRTF playback.
	behind := sound.V3(0, 0, 5)
	toneFX := mixer.PCMEffect(makeSinePCM(480, 0.5, 4800, sr, 1), "sfx", 8)
	pbRearHRTF := toneFX.Play3D(behind, audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		PanningModel: sound.PanningHRTF,
	})
	pbRearEq := toneFX.Play3D(behind, audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		PanningModel: sound.PanningEqualPower,
	})
	defer pbRearHRTF.Stop()
	defer pbRearEq.Stop()
	// At distance 5 with Near=2, Far=100 (linear rolloff): distGain = 1 - 3/98.
	wantDistGain := float32(1.0 - 3.0/98.0)
	if !near(pbRearHRTF.Gain(), wantDistGain) {
		t.Fatalf("per-source PanningHRTF behind Gain = %v, want distGain=%v (no DefaultRearGain)", pbRearHRTF.Gain(), wantDistGain)
	}
	if !near(pbRearEq.Gain(), wantDistGain*sound.DefaultRearGain) {
		t.Fatalf("PanningEqualPower behind Gain = %v, want %v", pbRearEq.Gain(), wantDistGain*sound.DefaultRearGain)
	}
	mixer.SetMono(true)
	if !near(pbRearHRTF.Gain(), wantDistGain*sound.DefaultRearGain) {
		t.Fatalf("per-source PanningHRTF behind Gain under SetMono(true) = %v, want %v", pbRearHRTF.Gain(), wantDistGain*sound.DefaultRearGain)
	}
	mixer.SetMono(false)
	if !near(pbRearHRTF.Gain(), wantDistGain) {
		t.Fatalf("per-source PanningHRTF behind Gain after SetMono(false) = %v, want %v", pbRearHRTF.Gain(), wantDistGain)
	}
	// Live SetOptions toggling PanningHRTF -> PanningEqualPower -> PanningHRTF updates rear gain immediately.
	pbRearHRTF.SetOptions(sound.Spatial3DOptions{PanningModel: sound.PanningEqualPower})
	if !near(pbRearHRTF.Gain(), wantDistGain*sound.DefaultRearGain) {
		t.Fatalf("after SetOptions(PanningEqualPower): Gain = %v, want %v", pbRearHRTF.Gain(), wantDistGain*sound.DefaultRearGain)
	}
	pbRearHRTF.SetOptions(sound.Spatial3DOptions{PanningModel: sound.PanningHRTF})
	if !near(pbRearHRTF.Gain(), wantDistGain) {
		t.Fatalf("after SetOptions(PanningHRTF): Gain = %v, want %v", pbRearHRTF.Gain(), wantDistGain)
	}
	pbRearHRTF.Stop()
	pbRearEq.Stop()
	renderBlocks(out, 2, 256, 2)

	// 3. Live distance low-pass filtering driven by Mixer.SetListener3D (listener moves far, then back near).
	hiFX := mixer.PCMEffect(makeSinePCM(6000, 0.8, 4096, sr, 1), "sfx", 4)
	loFX := mixer.PCMEffect(makeSinePCM(150, 0.8, 4096, sr, 1), "sfx", 4)

	pbHi := hiFX.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		FarCutoffHz:  500,
		PanningModel: sound.PanningHRTF,
	})
	if !pbHi.Playing() || pbHi.CutoffHz() != 0 {
		t.Fatalf("near Play3D playing=%v cutoff=%v, want true/0", pbHi.Playing(), pbHi.CutoffHz())
	}
	nearBuf := renderBlocks(out, 10, 256, 2)
	nearRMS := rmsFloat32(nearBuf[len(nearBuf)/2:])

	// Move the LISTENER via Mixer.SetListener3D to (0, 0, 78) -> distance 80 -> cutoff ~760 Hz.
	lFar := l
	lFar.Position = sound.V3(0, 0, 78)
	mixer.SetListener3D(lFar)
	if !(pbHi.CutoffHz() > 500 && pbHi.CutoffHz() < 1200) {
		t.Fatalf("after SetListener3D(far): CutoffHz = %v, want in (500, 1200)", pbHi.CutoffHz())
	}
	farHiBuf := renderBlocks(out, 12, 256, 2)
	farHiRMS := rmsFloat32(farHiBuf[len(farHiBuf)/2:])
	expectedGainOnly := nearRMS * float64(pbHi.Gain())
	if !(farHiRMS < expectedGainOnly*0.25) {
		t.Fatalf("SetListener3D(far) 6 kHz RMS = %v not low-pass filtered below gain-only %v (cutoff=%v Hz)", farHiRMS, expectedGainOnly, pbHi.CutoffHz())
	}

	// Move the LISTENER back to (0, 0, 0) via Mixer.SetListener3D -> cutoff returns to 0 and 6 kHz recovers!
	mixer.SetListener3D(l)
	if pbHi.CutoffHz() != 0 {
		t.Fatalf("after SetListener3D(near): CutoffHz = %v, want 0", pbHi.CutoffHz())
	}
	recoveredBuf := renderBlocks(out, 12, 256, 2)
	recoveredRMS := rmsFloat32(recoveredBuf[len(recoveredBuf)/2:])
	if !(recoveredRMS > nearRMS*0.85) {
		t.Fatalf("SetListener3D(near) 6 kHz RMS = %v did not recover toward near %v", recoveredRMS, nearRMS)
	}
	pbHi.Stop()
	renderBlocks(out, 2, 256, 2)

	// Verify 150 Hz low tone at distance 80 (via SetListener3D) passes low-pass cleanly relative to gain.
	pbLo := loFX.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		FarCutoffHz:  500,
		PanningModel: sound.PanningHRTF,
	})
	nearLoBuf := renderBlocks(out, 12, 256, 2)
	nearLoRMS := rmsFloat32(nearLoBuf[len(nearLoBuf)/2:])
	mixer.SetListener3D(lFar)
	farLoBuf := renderBlocks(out, 16, 256, 2)
	farLoRMS := rmsFloat32(farLoBuf[len(farLoBuf)/2:])
	if !(farLoRMS > nearLoRMS*float64(pbLo.Gain())*0.75) {
		t.Fatalf("SetListener3D(far) 150 Hz RMS = %v overly attenuated vs gain-only %v", farLoRMS, nearLoRMS*float64(pbLo.Gain()))
	}
	// Live SetOptions clearing FarCutoffHz bypasses distance LPF immediately.
	pbLo.SetOptions(sound.Spatial3DOptions{FarCutoffHz: 0, PanningModel: sound.PanningHRTF})
	if pbLo.CutoffHz() != 0 {
		t.Fatalf("after SetOptions(FarCutoffHz: 0): CutoffHz = %v, want 0", pbLo.CutoffHz())
	}
	pbLo.Stop()
	renderBlocks(out, 2, 256, 2)

	// 4. Hardware Playback3D (no EnableSoftwareOutput) with PanningHRTF keeps DefaultRearGain and updates CutoffHz().
	hm := startMixed(t)
	hm.click.Limit = 8
	hwListener := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      100,
	}
	hm.mixer.SetListener3D(hwListener)
	hwPB := hm.click.Play3D(sound.V3(0, 0, 5), audio.Voice{Volume: 1, Loop: true}, sound.Spatial3DOptions{
		PanningModel: sound.PanningHRTF,
		FarCutoffHz:  500,
	})
	if !hwPB.Playing() {
		t.Fatal("hardware Play3D did not start")
	}
	defer hwPB.Stop()
	if !near(hwPB.Gain(), wantDistGain*sound.DefaultRearGain) {
		t.Fatalf("hardware PanningHRTF behind Gain = %v, want %v (must keep DefaultRearGain)", hwPB.Gain(), wantDistGain*sound.DefaultRearGain)
	}
	hwListenerFar := hwListener
	hwListenerFar.Position = sound.V3(0, 0, -75) // distance 80
	hm.mixer.SetListener3D(hwListenerFar)
	if !(hwPB.CutoffHz() > 500 && hwPB.CutoffHz() < 1200) {
		t.Fatalf("hardware SetListener3D CutoffHz = %v, want in (500, 1200)", hwPB.CutoffHz())
	}

	// 5. Concurrent -race + zero-alloc verification while SetListener3D and SetOptions mutate PanningModel & FarCutoffHz.
	mixer.SetListener3D(l)
	pbRace := hiFX.Play3D(sound.V3(8, 2, -6), audio.Voice{Loop: true, Volume: 0.7}, sound.Spatial3DOptions{
		FarCutoffHz:  600,
		PanningModel: sound.PanningHRTF,
	})
	defer pbRace.Stop()

	done := make(chan struct{})
	renderDone := make(chan struct{})
	var calls atomic.Int64
	go func() {
		defer close(renderDone)
		buf := make([]float32, 256*2)
		for {
			select {
			case <-done:
				return
			default:
			}
			out.render(buf)
			for _, s := range buf {
				if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
					t.Errorf("concurrent render produced non-finite sample: %v", s)
					return
				}
			}
			calls.Add(1)
		}
	}()

	for i := range 160 {
		ang := float64(i) * (2.0 * math.Pi / 40.0)
		lStep := l
		lStep.Position = sound.V3(float32(10*math.Cos(ang)), 0, float32(30+20*math.Sin(ang)))
		lStep.Forward = sound.V3(float32(math.Sin(ang)), 0, float32(-math.Cos(ang)))
		mixer.SetListener3D(lStep)
		if i%20 == 0 {
			model := sound.PanningHRTF
			if (i/20)%2 == 1 {
				model = sound.PanningEqualPower
			}
			pbRace.SetOptions(sound.Spatial3DOptions{
				FarCutoffHz:  float32(500 + (i%40)*20),
				PanningModel: model,
			})
		}
	}
	for calls.Load() < 4 {
		time.Sleep(time.Millisecond)
	}
	close(done)
	<-renderDone

	buf := make([]float32, 256*2)
	out.render(buf)
	if allocs := testing.AllocsPerRun(100, func() {
		out.render(buf)
	}); allocs != 0 {
		t.Fatalf("realtime render with PanningHRTF + distance LPF allocated %v times/run, want 0", allocs)
	}
}

func TestSoftwareVoiceAndPlayback3DLiveModeCrossfadeMuteAndSVFStability(t *testing.T) {
	const sr = 48000
	const blockFrames = 128

	// 1. Live PanningHRTF <-> PanningEqualPower transitions on SoftwareVoice: click-free in both
	//    directions (including mid-crossfade reversal) with zero heap allocations.
	{
		sv := sound.NewSoftwareVoice(sr, 2)
		sv.SetDirection(60, 15)
		sv.SetPan(0.6)
		sv.SetGain(0.8)
		sv.SetPanningModel(sound.PanningEqualPower)
		sv.Reset()

		phase := 0.0
		phaseInc := 2.0 * math.Pi * 440.0 / float64(sr)
		blk := make([]float32, blockFrames*2)
		fill := func(frames int) {
			for f := range frames {
				s := float32(0.5 * math.Sin(phase))
				blk[f*2], blk[f*2+1] = s, s
				phase += phaseInc
			}
		}

		// Warm up in EqualPower.
		for range 4 {
			fill(blockFrames)
			sv.Process(blk)
		}
		prevL, prevR := blk[(blockFrames-1)*2], blk[(blockFrames-1)*2+1]
		measureTransition := func(label string, blocks int) {
			t.Helper()
			var maxJump float64
			for b := range blocks {
				fill(blockFrames)
				sv.Process(blk)
				for f := range blockFrames {
					l, r := blk[f*2], blk[f*2+1]
					if math.IsNaN(float64(l)) || math.IsInf(float64(l), 0) || math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) {
						t.Fatalf("%s block %d frame %d non-finite (%v, %v)", label, b, f, l, r)
					}
					maxJump = max(maxJump, max(math.Abs(float64(l-prevL)), math.Abs(float64(r-prevR))))
					prevL, prevR = l, r
				}
			}
			if !(maxJump <= 0.12) {
				t.Fatalf("%s max sample-to-sample jump = %.4f, want <= 0.12", label, maxJump)
			}
		}

		// EqualPower -> HRTF (warm ring, no zero gap).
		sv.SetPanningModel(sound.PanningHRTF)
		measureTransition("SoftwareVoice EqualPower->HRTF", 6)

		// HRTF -> EqualPower (no dropout to zero).
		sv.SetPanningModel(sound.PanningEqualPower)
		measureTransition("SoftwareVoice HRTF->EqualPower", 6)

		// Mid-crossfade reversal (EqualPower -> HRTF -> EqualPower after 32 frames).
		sv.SetPanningModel(sound.PanningHRTF)
		fill(32)
		sv.Process(blk[:32*2])
		for f := range 32 {
			l, r := blk[f*2], blk[f*2+1]
			if jump := max(math.Abs(float64(l-prevL)), math.Abs(float64(r-prevR))); !(jump <= 0.12) {
				t.Fatalf("mid-fade start frame %d jump = %.4f, want <= 0.12", f, jump)
			}
			prevL, prevR = l, r
		}
		sv.SetPanningModel(sound.PanningEqualPower)
		measureTransition("SoftwareVoice mid-fade reversal HRTF->EqualPower", 6)

		// Zero allocations while toggling PanningModel live.
		var toggle int
		if allocs := testing.AllocsPerRun(100, func() {
			toggle++
			if toggle%2 == 0 {
				sv.SetPanningModel(sound.PanningHRTF)
			} else {
				sv.SetPanningModel(sound.PanningEqualPower)
			}
			sv.Process(blk)
		}); allocs != 0 {
			t.Fatalf("SoftwareVoice live PanningModel toggle allocated %v times/run, want 0", allocs)
		}
	}

	// 2. Realtime Playback3D.SetOptions and Mixer.SetHeadphoneMode live toggling (both directions): click-free.
	{
		_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
			SampleRate:  sr,
			Channels:    2,
			BlockFrames: blockFrames,
		})
		l := sound.Listener3D{
			Position: sound.V3(0, 0, 0),
			Forward:  sound.V3(0, 0, -1),
			Up:       sound.V3(0, 1, 0),
		}
		mixer.SetListener3D(l)
		toneFX := mixer.PCMEffect(makeSinePCM(480, 0.5, 4800, sr, 1), "sfx", 8)
		pb := toneFX.Play3D(sound.V3(5, 0, -3), audio.Voice{Loop: true, Volume: 0.8}, sound.Spatial3DOptions{
			PanningModel: sound.PanningEqualPower,
		})
		defer pb.Stop()

		buf := make([]float32, blockFrames*2)
		for range 4 {
			out.render(buf)
		}
		prevL, prevR := buf[(blockFrames-1)*2], buf[(blockFrames-1)*2+1]
		checkRT := func(label string) {
			t.Helper()
			var maxJump float64
			for range 6 {
				out.render(buf)
				for f := range blockFrames {
					cl, cr := buf[f*2], buf[f*2+1]
					maxJump = max(maxJump, max(math.Abs(float64(cl-prevL)), math.Abs(float64(cr-prevR))))
					prevL, prevR = cl, cr
				}
			}
			// Negated so a NaN, which max propagates, fails the check instead of passing it.
			if !(maxJump <= 0.12) {
				t.Fatalf("%s max sample jump = %.4f, want <= 0.12", label, maxJump)
			}
		}

		pb.SetOptions(sound.Spatial3DOptions{PanningModel: sound.PanningHRTF})
		checkRT("Playback3D SetOptions EqualPower->HRTF")
		pb.SetOptions(sound.Spatial3DOptions{PanningModel: sound.PanningEqualPower})
		checkRT("Playback3D SetOptions HRTF->EqualPower")
		mixer.SetHeadphoneMode(true)
		checkRT("Mixer SetHeadphoneMode(true)")
		mixer.SetHeadphoneMode(false)
		checkRT("Mixer SetHeadphoneMode(false)")
	}

	// 3. Standalone Listener3D.Spatialize rear-gain & PanningModel inheritance semantics.
	{
		behind := sound.V3(0, 0, 5)
		stereoL := sound.Listener3D{Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}
		if sp := stereoL.Spatialize(behind, sound.Spatial3DOptions{PanningModel: sound.PanningHRTF}); !near(sp.Gain, 1.0) {
			t.Fatalf("Spatialize(behind, PanningHRTF) Gain = %v, want 1.0", sp.Gain)
		}
		if sp := stereoL.Spatialize(behind, sound.Spatial3DOptions{PanningModel: sound.PanningModel(99)}); !near(sp.Gain, sound.DefaultRearGain) {
			t.Fatalf("Spatialize(behind, PanningModel(99)) Gain = %v, want %v", sp.Gain, sound.DefaultRearGain)
		}
		hrtfL := stereoL
		hrtfL.SpatialMode = sound.SpatialModeHRTF
		if sp := hrtfL.Spatialize(behind, sound.Spatial3DOptions{PanningModel: sound.PanningEqualPower}); !near(sp.Gain, 1.0) {
			t.Fatalf("HRTF Listener.Spatialize(behind, PanningEqualPower) Gain = %v, want 1.0 (inherit listener HRTF)", sp.Gain)
		}
	}

	// 4. Fading (StealFade) Playback3D with per-source PanningHRTF under SetMono & SetListener3D.
	{
		app, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
			SampleRate:  sr,
			Channels:    2,
			BlockFrames: blockFrames,
		})
		mixer.SetConcurrencyGroup("voice", sound.ConcurrencyGroup{
			Max:       1,
			Resolve:   sound.ResolveOldest,
			StealFade: 200 * time.Millisecond,
		})
		l := sound.Listener3D{
			Position: sound.V3(0, 0, 0),
			Forward:  sound.V3(0, 0, -1),
			Up:       sound.V3(0, 1, 0),
		}
		mixer.SetListener3D(l)
		fx := mixer.PCMEffect(makeSinePCM(480, 0.5, 4800, sr, 1), "sfx", 8)
		fx.Concurrency = "voice"

		pbFading := fx.Play3D(sound.V3(0, 0, 5), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
			PanningModel: sound.PanningHRTF,
		})
		pbNew := fx.Play3D(sound.V3(5, 0, 0), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
			PanningModel: sound.PanningEqualPower,
		})
		defer pbNew.Stop()
		if !pbFading.Playing() || !pbNew.Playing() {
			t.Fatalf("expected fading=%v and new=%v to both be playing", pbFading.Playing(), pbNew.Playing())
		}
		if !near(pbFading.Gain(), 1.0) {
			t.Fatalf("fading PanningHRTF behind Gain = %v, want 1.0", pbFading.Gain())
		}
		mixer.SetMono(true)
		if !near(pbFading.Gain(), sound.DefaultRearGain) {
			t.Fatalf("fading PanningHRTF under SetMono(true) Gain = %v, want %v", pbFading.Gain(), sound.DefaultRearGain)
		}
		mixer.SetMono(false)
		if !near(pbFading.Gain(), 1.0) {
			t.Fatalf("fading PanningHRTF after SetMono(false) Gain = %v, want 1.0", pbFading.Gain())
		}
		// Rotate listener 180° via SetListener3D while fading voice is active.
		lTurned := l
		lTurned.Forward = sound.V3(0, 0, 1)
		mixer.SetListener3D(lTurned)
		buf := renderBlocks(out, 2, blockFrames, 2)
		for i, s := range buf {
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
				t.Fatalf("fading PanningHRTF render[%d] = %v, want finite", i, s)
			}
		}
		app.Advance(250 * time.Millisecond)
	}

	// 5. SoftwareVoice mute -> unmute: zero stale HRTF ring burst on unmute, and click-free EqualPower fade-out.
	{
		// 5a. HRTF mute -> unmute with silent input must not leak stale pre-mute ring samples.
		sv := sound.NewSoftwareVoice(sr, 2)
		sv.SetPanningModel(sound.PanningHRTF)
		sv.SetDirection(90, 0)
		sv.Reset()
		loud := make([]float32, 256*2)
		for f := range 256 {
			s := float32(0.8 * math.Sin(2*math.Pi*440*float64(f)/float64(sr)))
			loud[f*2], loud[f*2+1] = s, s
		}
		sv.Process(loud)

		sv.SetGain(0)
		// Drain 2 ms gain ramp + subsequent silent block (which must clear binaural ring).
		zeros := make([]float32, 256*2)
		sv.Process(zeros)
		clear(zeros)
		sv.Process(zeros)

		// Unmute with all-zero input: must stay completely silent (zero stale ring leak).
		sv.SetGain(1)
		clear(zeros)
		sv.Process(zeros)
		if p := peakFloat32(zeros); !(p <= 1e-6) {
			t.Fatalf("HRTF mute->unmute leaked stale ring audio: peak = %v, want 0", p)
		}

		// 5b. EqualPower mute ramps smoothly to zero without a 1-sample click, then silences completely.
		svEq := sound.NewSoftwareVoice(sr, 2)
		svEq.SetPanningModel(sound.PanningEqualPower)
		svEq.SetGain(0.8)
		svEq.Reset()
		blk := make([]float32, 256*2)
		for f := range 256 {
			blk[f*2], blk[f*2+1] = 0.8, 0.8
		}
		svEq.Process(blk)
		prevL := blk[len(blk)-2]

		svEq.SetGain(0)
		for f := range 256 {
			blk[f*2], blk[f*2+1] = 0.8, 0.8
		}
		svEq.Process(blk)
		var maxMuteJump float64
		for f := range 256 {
			l := blk[f*2]
			maxMuteJump = max(maxMuteJump, math.Abs(float64(l-prevL)))
			prevL = l
		}
		// Negated so a NaN, which max propagates, fails the check instead of passing it.
		if !(maxMuteJump <= 0.05) {
			t.Fatalf("EqualPower SetGain(0) clicked with max sample jump = %.4f, want <= 0.05", maxMuteJump)
		}
		// Tail of block after 2 ms ramp (~96 samples) and next block must be exact zero.
		if p := peakFloat32(blk[128*2:]); !(p <= 1e-6) {
			t.Fatalf("EqualPower SetGain(0) tail peak = %v, want 0", p)
		}
		for f := range 256 {
			blk[f*2], blk[f*2+1] = 0.8, 0.8
		}
		svEq.Process(blk)
		if p := peakFloat32(blk); !(p <= 1e-6) {
			t.Fatalf("EqualPower subsequent muted block peak = %v, want 0", p)
		}
	}

	// 6. Rapid downward SetCutoffHz jumps (18000 -> 500 -> 100 Hz) stay bounded <= 1.25 (Cytomic TPT SVF).
	{
		sv := sound.NewSoftwareVoice(sr, 2)
		sv.SetPanningModel(sound.PanningEqualPower)
		sv.SetCutoffHz(18000)
		sv.Reset()

		phase := 0.0
		phaseInc := 2.0 * math.Pi * 1000.0 / float64(sr)
		blk := make([]float32, 256*2)
		fillSine := func() {
			for f := range 256 {
				s := float32(math.Sin(phase))
				blk[f*2], blk[f*2+1] = s, s
				phase += phaseInc
			}
		}
		for range 4 {
			fillSine()
			sv.Process(blk)
		}

		for _, nextCut := range []float32{500, 100, 18000, 200, 100} {
			sv.SetCutoffHz(nextCut)
			for range 2 {
				fillSine()
				sv.Process(blk)
				if p := peakFloat32(blk); math.IsNaN(p) || math.IsInf(p, 0) || !(p <= 1.25) {
					t.Fatalf("rapid SetCutoffHz(%v) overshot: peak = %.4f, want <= 1.25", nextCut, p)
				}
			}
		}
	}

	// 7. Ultra-low positive CutoffHz (1e-12 Hz) stays finite and bounded on both SoftwareVoice and LowPass.
	{
		sv := sound.NewSoftwareVoice(sr, 2)
		sv.SetCutoffHz(1e-12)
		sv.Reset()
		blk := make([]float32, 2048*2)
		for i := range blk {
			blk[i] = 0.8
		}
		sv.Process(blk)
		for i, s := range blk {
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || !(math.Abs(float64(s)) <= 1.0) {
				t.Fatalf("SoftwareVoice.SetCutoffHz(1e-12) sample[%d] = %v, want finite in [-1, 1]", i, s)
			}
		}

		lp := sound.LowPass(1e-12, 0)
		samples64 := make([]float64, 2048*2)
		for i := range samples64 {
			samples64[i] = 0.8
		}
		lp.ProcessSamples(samples64, sr, 2)
		for i, s := range samples64 {
			if math.IsNaN(s) || math.IsInf(s, 0) || !(math.Abs(s) <= 1.0) {
				t.Fatalf("LowPass(1e-12).ProcessSamples[%d] = %v, want finite in [-1, 1]", i, s)
			}
		}
		lpInst := lp.(sound.StatefulBusEffect).Instance(sr, 2)
		samples32 := make([]float32, 2048*2)
		for i := range samples32 {
			samples32[i] = 0.8
		}
		lpInst.Process(samples32)
		for i, s := range samples32 {
			if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || !(math.Abs(float64(s)) <= 1.0) {
				t.Fatalf("LowPass(1e-12) stateful sample[%d] = %v, want finite in [-1, 1]", i, s)
			}
		}
	}
}

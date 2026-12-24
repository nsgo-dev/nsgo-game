package sound_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func sineFloat32(freq float64, frames, rate, channels int) []float32 {
	out := make([]float32, frames*channels)
	for f := range frames {
		v := float32(math.Sin(2 * math.Pi * freq * float64(f) / float64(rate)))
		for c := range channels {
			out[f*channels+c] = v
		}
	}
	return out
}

func rmsFloat32(s []float32) float64 {
	if len(s) == 0 {
		return 0
	}
	var sum float64
	for _, v := range s {
		x := float64(v)
		sum += x * x
	}
	return math.Sqrt(sum / float64(len(s)))
}

func peakFloat32(s []float32) float64 {
	var p float64
	for _, v := range s {
		p = max(p, math.Abs(float64(v)))
	}
	return p
}

func zeroCrossingHz32(s []float32, rate int) float64 {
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

func runStreamed(fx sound.BusEffect, in []float32, rate, channels, blockFrames int) []float32 {
	m := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	m.SetBusEffects("bus", sound.EffectChain{fx})
	out := make([]float32, len(in))
	step := blockFrames * channels
	for off := 0; off < len(in); off += step {
		end := min(off+step, len(in))
		m.Mix(out[off:end], in[off:end], "bus")
	}
	return out
}

func TestEQPeakingAndShelfBands(t *testing.T) {
	const rate = 48000
	eq := sound.EQ(
		sound.EQBand{Hz: 250, GainDB: 12, Q: 0.9, Kind: sound.EQBandLowShelf},
		sound.EQBand{Hz: 1000, GainDB: -12, Q: 2.0, Kind: sound.EQBandPeaking},
		sound.EQBand{Hz: 6000, GainDB: 12, Q: 0.9, Kind: sound.EQBandHighShelf},
	)

	// Offline verification.
	for _, tc := range []struct {
		name     string
		hz       float64
		minRatio float64
		maxRatio float64
	}{
		{"low shelf boost", 80, 2.5, 5.0},
		{"mid peaking cut", 1000, 0.15, 0.4},
		{"high shelf boost", 12000, 2.5, 5.0},
	} {
		in := sineMono(tc.hz, rate/2, rate)
		out := append([]float64(nil), in...)
		eq.ProcessSamples(out, rate, 1)
		ratio := rmsLevel(out[rate/8:]) / rmsLevel(in[rate/8:])
		if !(ratio >= tc.minRatio) || !(ratio <= tc.maxRatio) {
			t.Errorf("offline %s (%g Hz): gain ratio = %v, want [%v, %v]", tc.name, tc.hz, ratio, tc.minRatio, tc.maxRatio)
		}

		// Stateful multi-block verification.
		in32 := sineFloat32(tc.hz, rate/2, rate, 1)
		out32 := runStreamed(eq, in32, rate, 1, 256)
		ratio32 := rmsFloat32(out32[rate/8:]) / rmsFloat32(in32[rate/8:])
		if !(ratio32 >= tc.minRatio) || !(ratio32 <= tc.maxRatio) {
			t.Errorf("stateful %s (%g Hz): gain ratio = %v, want [%v, %v]", tc.name, tc.hz, ratio32, tc.minRatio, tc.maxRatio)
		}
	}
}

func TestLookaheadLimiterTruePeakCeilingAndRelease(t *testing.T) {
	const rate = 48000
	const ceilingDB = -3.0
	ceiling := math.Pow(10, ceilingDB/20) // ~0.70795

	// 1. Offline loud sine + impulse: never exceeds ceiling and stays aligned.
	in := make([]float64, rate/2)
	for i := range in {
		in[i] = 2.5 * math.Sin(2*math.Pi*440*float64(i)/float64(rate))
	}
	in[1000] = 5.0
	out := append([]float64(nil), in...)
	sound.LookaheadLimiter(ceilingDB, 50).ProcessSamples(out, rate, 1)
	if p := peak(out); !(p <= ceiling+1e-12) {
		t.Fatalf("offline lookahead limiter peak = %v, exceeds ceiling %v", p, ceiling)
	}

	// 2. Inter-sample true-peak test: Fs/4 sine at 45° phase has sample peaks = 1/sqrt(2) (~0.7071 < ceiling ~0.70795),
	//    but continuous true peak = 1.0 (+3 dB above ceiling!). LookaheadLimiter must detect and attenuate it.
	isp := make([]float64, rate/4)
	for i := range isp {
		isp[i] = math.Sin(2*math.Pi*float64(i)/4.0 + math.Pi/4.0)
	}
	ispOut := append([]float64(nil), isp...)
	sound.LookaheadLimiter(ceilingDB, 50).ProcessSamples(ispOut, rate, 1)
	steadySamplePeak := peak(ispOut[rate/16 : rate/4-rate/16])
	// Reconstructed true peak of an attenuated Fs/4 45° wave is sqrt(2) * samplePeak.
	estTruePeak := steadySamplePeak * math.Sqrt2
	if !(estTruePeak <= ceiling*1.02) {
		t.Fatalf("inter-sample true peak = %v (sample peak %v), want <= ceiling %v", estTruePeak, steadySamplePeak, ceiling)
	}

	// 3. Release recovery test: loud burst followed by quiet signal recovers over releaseMs.
	burst := make([]float64, rate/2)
	for i := 0; i < rate/10; i++ {
		burst[i] = 2.0 * math.Sin(2*math.Pi*440*float64(i)/float64(rate))
	}
	for i := rate / 10; i < len(burst); i++ {
		burst[i] = 0.1 * math.Sin(2*math.Pi*440*float64(i)/float64(rate))
	}
	relOut := append([]float64(nil), burst...)
	sound.LookaheadLimiter(-6, 50).ProcessSamples(relOut, rate, 1)
	earlyQuiet := rmsLevel(relOut[rate/10+100 : rate/10+500])
	lateQuiet := rmsLevel(relOut[len(relOut)-rate/10:])
	if !(lateQuiet > earlyQuiet*1.3) {
		t.Fatalf("release did not recover: early quiet RMS = %v, late quiet RMS = %v", earlyQuiet, lateQuiet)
	}

	// 4. Stateful multi-block verification: ceiling never exceeded across blocks.
	in32 := make([]float32, rate/2)
	for i := range in32 {
		in32[i] = float32(3.0 * math.Sin(2*math.Pi*440*float64(i)/float64(rate)))
	}
	out32 := runStreamed(sound.LookaheadLimiter(ceilingDB, 50), in32, rate, 1, 128)
	if p := peakFloat32(out32); !(p <= ceiling+1e-6) {
		t.Fatalf("stateful lookahead limiter peak = %v, exceeds ceiling %v", p, ceiling)
	}
}

func TestAllBuiltinEffectsStatefulContinuity(t *testing.T) {
	const rate = 48000

	// Delay carries echo across block boundaries: impulse at frame 0 rings at 10ms (frame 480).
	imp := make([]float32, 1024)
	imp[0] = 1
	delayed := runStreamed(sound.Delay(10*time.Millisecond, 0.5, 1.0), imp, rate, 1, 128)
	if !(math.Abs(float64(delayed[480])-1.0) <= 1e-4) {
		t.Fatalf("stateful delay echo at frame 480 = %v, want 1.0", delayed[480])
	}
	if !(math.Abs(float64(delayed[960])-0.5) <= 1e-4) {
		t.Fatalf("stateful delay second echo at frame 960 = %v, want 0.5", delayed[960])
	}

	// Reverb rings out into later silent blocks.
	revIn := make([]float32, 4096)
	revIn[0] = 1
	revOut := runStreamed(sound.Reverb(0.8, 0.3, 0.8), revIn, rate, 1, 256)
	if !(rmsFloat32(revOut[2048:]) >= 1e-4) {
		t.Fatalf("stateful reverb tail died out across blocks: rms=%v", rmsFloat32(revOut[2048:]))
	}

	// Bitcrush preserves downsample phase across block boundaries.
	bcIn := make([]float32, 256)
	for i := range bcIn {
		bcIn[i] = float32(i) / 256.0
	}
	bcSingle := runStreamed(sound.Bitcrush(8, 5), bcIn, rate, 1, 256)
	bcChunked := runStreamed(sound.Bitcrush(8, 5), bcIn, rate, 1, 32)
	for i := range bcSingle {
		if !(math.Abs(float64(bcSingle[i]-bcChunked[i])) <= 1e-6) {
			t.Fatalf("stateful bitcrush block boundary mismatch at %d: single=%v chunked=%v", i, bcSingle[i], bcChunked[i])
		}
	}

	// PitchShift (+12 and -12 semitones) preserves duration and shifts frequency across blocks.
	tone := sineFloat32(440, rate/2, rate, 1)
	up := runStreamed(sound.PitchShift(12), tone, rate, 1, 256)
	if len(up) != len(tone) {
		t.Fatalf("stateful pitchShift +12 changed length %d -> %d", len(tone), len(up))
	}
	if got := zeroCrossingHz32(up, rate); !(math.Abs(got-880) <= 88) {
		t.Fatalf("stateful pitchShift +12 measured %v Hz, want ~880 Hz", got)
	}
	down := runStreamed(sound.PitchShift(-12), tone, rate, 1, 256)
	if got := zeroCrossingHz32(down, rate); !(math.Abs(got-220) <= 25) {
		t.Fatalf("stateful pitchShift -12 measured %v Hz, want ~220 Hz", got)
	}

	// Chorus and Phaser stay bounded and continuously modulate across blocks.
	for name, fx := range map[string]sound.BusEffect{
		"chorus": sound.Chorus(0.6, 4, 0.8),
		"phaser": sound.Phaser(0.5, 0.9, 0.3),
	} {
		out := runStreamed(fx, tone, rate, 1, 256)
		if p := peakFloat32(out); !(p <= 1.5) {
			t.Errorf("stateful %s peak = %v, want bounded", name, p)
		}
		if r := rmsFloat32(out); !(r >= 0.2) {
			t.Errorf("stateful %s rms = %v, want non-silent", name, r)
		}
	}

	// Panner and StereoWidth work on stereo blocks.
	stereo := make([]float32, 512)
	for i := 0; i < len(stereo); i += 2 {
		stereo[i], stereo[i+1] = 1, -1
	}
	monoCollapsed := runStreamed(sound.StereoWidth(0), stereo, rate, 2, 64)
	if !(peakFloat32(monoCollapsed) <= 1e-6) {
		t.Fatalf("stateful StereoWidth(0) left peak %v on anti-phase stereo", peakFloat32(monoCollapsed))
	}
	pannedRight := runStreamed(sound.Panner(1), stereo, rate, 2, 64)
	if !(math.Abs(float64(pannedRight[0])) <= 1e-6) || !(math.Abs(float64(pannedRight[1])+1) <= 1e-6) {
		t.Fatalf("stateful Panner(1) = (%v, %v), want (0, -1)", pannedRight[0], pannedRight[1])
	}
}

func TestSoftwareMixerSidechainDucking(t *testing.T) {
	const rate = 48000
	const channels = 2
	const blockFrames = 256
	const blockSamples = blockFrames * channels

	m := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	// Music is compressed keyed by dialogue; dialogue itself has no effects.
	m.SetBusEffects("music", sound.EffectChain{
		sound.SidechainCompressor(-24, 8, 5, 60, "dialogue"),
	})

	musicIn := sineFloat32(220, blockFrames, rate, channels)
	for i := range musicIn {
		musicIn[i] *= 0.5
	}
	dialogueIn := sineFloat32(660, blockFrames, rate, channels)
	for i := range dialogueIn {
		dialogueIn[i] *= 0.9
	}

	dst := make([]float32, blockSamples)

	// Phase 1: dialogue silent -> music plays at full level.
	var baselineRMS float64
	for range 10 {
		clear(dst)
		m.MixBuses(dst, map[string][]float32{"music": musicIn})
		baselineRMS = rmsFloat32(dst)
	}
	if !(math.Abs(baselineRMS-rmsFloat32(musicIn)) <= 1e-3) {
		t.Fatalf("baseline music RMS = %v, want %v", baselineRMS, rmsFloat32(musicIn))
	}

	// Phase 2: dialogue plays -> music level drops significantly.
	// Measure music's own processed output by subtracting dialogueIn from dst.
	musicOnly := make([]float32, blockSamples)
	var duckedRMS float64
	for range 20 {
		clear(dst)
		m.MixBuses(dst, map[string][]float32{
			"music":    musicIn,
			"dialogue": dialogueIn,
		})
		for i := range dst {
			musicOnly[i] = dst[i] - dialogueIn[i]
		}
		duckedRMS = rmsFloat32(musicOnly)
	}
	if !(duckedRMS < baselineRMS*0.5) {
		t.Fatalf("music did not duck while dialogue played: baseline=%v ducked=%v", baselineRMS, duckedRMS)
	}

	// Phase 3: dialogue stops -> music recovers back toward baseline over releaseMs.
	var recoveredRMS float64
	for range 60 {
		clear(dst)
		m.MixBuses(dst, map[string][]float32{"music": musicIn})
		recoveredRMS = rmsFloat32(dst)
	}
	if !(recoveredRMS >= baselineRMS*0.9) {
		t.Fatalf("music did not recover after dialogue stopped: baseline=%v recovered=%v", baselineRMS, recoveredRMS)
	}
}

func TestSoftwareMixerSidechainSequentialMixAndMultiHop(t *testing.T) {
	const rate = 48000
	const channels = 2
	const blockFrames = 256
	const blockSamples = blockFrames * channels

	// Verify sequential Mix(dialogue) -> Mix(music) ducks music, and ResetSidechain releases it.
	m := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	m.SetBusEffects("music", sound.EffectChain{
		sound.SidechainCompressor(-24, 6, 0, 0, "dialogue"),
	})
	musicIn := sineFloat32(220, blockFrames, rate, channels)
	dialogueIn := sineFloat32(500, blockFrames, rate, channels)
	dst := make([]float32, blockSamples)

	m.Mix(dst, dialogueIn, "dialogue")
	clear(dst)
	m.Mix(dst, musicIn, "music")
	ducked := rmsFloat32(dst)

	m.ResetSidechain()
	clear(dst)
	m.Mix(dst, musicIn, "music")
	unducked := rmsFloat32(dst)
	if !(ducked < unducked*0.5) {
		t.Fatalf("sequential Mix sidechain did not duck: ducked=%v unducked=%v", ducked, unducked)
	}

	// Verify multi-hop chain: ambience <- music <- dialogue in MixBuses.
	// When dialogue ducks music, music becomes quieter, so ambience is ducked LESS
	// (proving dialogue -> music -> ambience topological evaluation order).
	m2 := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	m2.SetBusEffects("ambience", sound.EffectChain{
		sound.SidechainCompressor(-24, 4, 0, 0, "music"),
	})
	m2.SetBusEffects("music", sound.EffectChain{
		sound.SidechainCompressor(-24, 8, 0, 0, "dialogue"),
	})
	ambIn := sineFloat32(110, blockFrames, rate, channels)
	dstNoDlg := make([]float32, blockSamples)
	m2.MixBuses(dstNoDlg, map[string][]float32{"ambience": ambIn, "music": musicIn})
	ambNoDlg := make([]float32, blockSamples)
	for i := range ambNoDlg {
		ambNoDlg[i] = dstNoDlg[i] - musicIn[i]
	}

	// Measure music's ducked contribution alone first, then the full 3-bus mix.
	mMusic := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	mMusic.SetBusEffects("music", sound.EffectChain{
		sound.SidechainCompressor(-24, 8, 0, 0, "dialogue"),
	})
	dstMusicDlg := make([]float32, blockSamples)
	mMusic.MixBuses(dstMusicDlg, map[string][]float32{"music": musicIn, "dialogue": dialogueIn})

	dstWithDlg := make([]float32, blockSamples)
	m2.MixBuses(dstWithDlg, map[string][]float32{"ambience": ambIn, "music": musicIn, "dialogue": dialogueIn})
	ambWithDlg := make([]float32, blockSamples)
	for i := range dstWithDlg {
		if math.IsNaN(float64(dstWithDlg[i])) || math.IsInf(float64(dstWithDlg[i]), 0) {
			t.Fatalf("non-finite output at %d: %v", i, dstWithDlg[i])
		}
		ambWithDlg[i] = dstWithDlg[i] - dstMusicDlg[i]
	}
	if !(rmsFloat32(ambWithDlg) > rmsFloat32(ambNoDlg)*1.1) {
		t.Fatalf("multi-hop sidechain order failed: ambience RMS without dialogue=%v, with dialogue=%v (expected louder when music is ducked)", rmsFloat32(ambNoDlg), rmsFloat32(ambWithDlg))
	}

	// Verify MixBuses handles empty map, unknown bus, odd-length src, and manual cycles deterministically without panic.
	mCycle := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	mCycle.SetBusEffects("a", sound.EffectChain{sound.SidechainCompressor(-20, 4, 0, 0, "b")})
	mCycle.SetBusEffects("b", sound.EffectChain{sound.SidechainCompressor(-20, 4, 0, 0, "a")})
	mCycle.MixBuses(nil, nil)
	mCycle.MixBuses(make([]float32, blockSamples), map[string][]float32{})
	dstCycle1 := make([]float32, blockSamples)
	dstCycle2 := make([]float32, blockSamples)
	mCycle.MixBuses(dstCycle1, map[string][]float32{"a": musicIn, "b": dialogueIn, "unknown": ambIn, "odd": musicIn[:3]})
	mCycle2 := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	mCycle2.SetBusEffects("a", sound.EffectChain{sound.SidechainCompressor(-20, 4, 0, 0, "b")})
	mCycle2.SetBusEffects("b", sound.EffectChain{sound.SidechainCompressor(-20, 4, 0, 0, "a")})
	mCycle2.MixBuses(dstCycle2, map[string][]float32{"a": musicIn, "b": dialogueIn, "unknown": ambIn, "odd": musicIn[:3]})
	for i := range dstCycle1 {
		if dstCycle1[i] != dstCycle2[i] || math.IsNaN(float64(dstCycle1[i])) || math.IsInf(float64(dstCycle1[i]), 0) {
			t.Fatalf("manual cycle MixBuses mismatch/non-finite at %d: %v vs %v", i, dstCycle1[i], dstCycle2[i])
		}
	}
}

func TestAllBuiltinEffectsZeroAllocsPerBlock(t *testing.T) {
	const rate = 48000
	const channels = 2
	const blockFrames = 256

	effects := map[string]sound.BusEffect{
		"lowPass":          sound.LowPass(1200, 0.707),
		"highPass":         sound.HighPass(200, 0.707),
		"bandPass":         sound.BandPass(1000, 2),
		"notch":            sound.Notch(1000, 3),
		"peakingEq":        sound.PeakingEQ(1000, 6, 1),
		"lowShelf":         sound.LowShelf(200, 6, 0.9),
		"highShelf":        sound.HighShelf(6000, -4, 0.9),
		"eq":               sound.EQ(sound.EQBand{Hz: 100, GainDB: 3, Kind: sound.EQBandLowShelf}, sound.EQBand{Hz: 1000, GainDB: -3, Q: 1.2}, sound.EQBand{Hz: 8000, GainDB: 2, Kind: sound.EQBandHighShelf}),
		"delay":            sound.Delay(25*time.Millisecond, 0.4, 0.5),
		"reverb":           sound.Reverb(0.6, 0.4, 0.5),
		"gain":             sound.Gain(0.8),
		"bitcrush":         sound.Bitcrush(8, 3),
		"compressor":       sound.Compressor(-18, 4, 10, 100),
		"sidechainComp":    sound.SidechainCompressor(-18, 4, 10, 100, "dialogue"),
		"limiter":          sound.Limiter(-1),
		"lookaheadLimiter": sound.LookaheadLimiter(-0.3, 50),
		"distortionClip":   sound.Distortion(sound.DistortionClip, 12, 0.8),
		"distortionTanh":   sound.Distortion(sound.DistortionTanh, 12, 0.8),
		"distortionFold":   sound.Distortion(sound.DistortionFold, 12, 0.8),
		"panner":           sound.Panner(-0.5),
		"stereoWidth":      sound.StereoWidth(1.5),
		"chorus":           sound.Chorus(0.6, 4, 0.5),
		"phaser":           sound.Phaser(0.5, 0.8, 0.3),
		"pitchShift":       sound.PitchShift(5),
	}

	src := sineFloat32(440, blockFrames, rate, channels)
	key := sineFloat32(880, blockFrames, rate, channels)
	block := make([]float32, len(src))

	for name, fx := range effects {
		sfx, ok := fx.(sound.StatefulBusEffect)
		if !ok {
			t.Fatalf("%s does not implement StatefulBusEffect", name)
		}
		inst := sfx.Instance(rate, channels)
		copy(block, src)
		inst.Process(block) // warmup
		allocs := testing.AllocsPerRun(50, func() {
			copy(block, src)
			if sc, ok := inst.(sound.SidechainEffectInstance); ok && sc.SidechainBus() != "" {
				sc.ProcessSidechain(block, key)
			} else {
				inst.Process(block)
			}
		})
		if allocs != 0 {
			t.Errorf("%s EffectInstance.Process allocated %v times/run, want 0", name, allocs)
		}
	}

	// Verify SoftwareMixer.Mix and MixBuses allocate 0 times/run after warmup.
	m := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: rate, Channels: channels})
	m.SetBusEffects("music", sound.EffectChain{
		sound.SidechainCompressor(-20, 4, 10, 100, "dialogue"),
		sound.LookaheadLimiter(-0.3, 50),
	})
	dst := make([]float32, len(src))
	inputs := map[string][]float32{"music": src, "dialogue": key}
	m.MixBuses(dst, inputs) // warmup
	allocs := testing.AllocsPerRun(50, func() {
		clear(dst)
		m.MixBuses(dst, inputs)
	})
	if allocs != 0 {
		t.Errorf("SoftwareMixer.MixBuses allocated %v times/run, want 0", allocs)
	}
}

func TestAllBuiltinEffectsNumericalStabilityExtremeParams(t *testing.T) {
	nan := math.NaN()
	posInf := math.Inf(1)
	negInf := math.Inf(-1)

	cases := []struct {
		name string
		fx   sound.BusEffect
	}{
		{"lowPass NaN", sound.LowPass(nan, nan)},
		{"lowPass Inf", sound.LowPass(posInf, posInf)},
		{"lowPass zero", sound.LowPass(0, 0)},
		{"lowPass tiny Q", sound.LowPass(1000, 1e-300)},
		{"highPass huge Q", sound.HighPass(1000, 1e300)},
		{"peaking huge dB", sound.PeakingEQ(1000, 10000, 1)},
		{"peaking neg huge dB", sound.PeakingEQ(1000, -10000, 1)},
		{"peaking NaN dB", sound.PeakingEQ(1000, nan, 1)},
		{"lowShelf Inf dB", sound.LowShelf(400, posInf, 1)},
		{"highShelf negInf dB", sound.HighShelf(4000, negInf, 1)},
		{"eq extreme", sound.EQ(sound.EQBand{Hz: 100, GainDB: 10000, Kind: sound.EQBandLowShelf}, sound.EQBand{Hz: nan, GainDB: nan})},
		{"delay huge", sound.Delay(time.Hour*10000, 0.99, 1)},
		{"delay NaN", sound.Delay(10*time.Millisecond, nan, nan)},
		{"reverb extreme", sound.Reverb(posInf, negInf, nan)},
		{"gain Inf", sound.Gain(posInf)},
		{"gain float32 overflow", sound.Gain(1e40)},
		{"bitcrush extreme", sound.Bitcrush(999, -5)},
		{"compressor extreme dB", sound.Compressor(-10000, 100, 0, 0)},
		{"compressor huge dB", sound.Compressor(10000, 100, 0, 0)},
		{"compressor Inf", sound.Compressor(nan, posInf, negInf, nan)},
		{"sidechain extreme", sound.SidechainCompressor(-10000, 4, 0, 0, "dlg")},
		{"limiter NaN", sound.Limiter(nan)},
		{"limiter +Inf", sound.Limiter(posInf)},
		{"limiter -Inf", sound.Limiter(negInf)},
		{"lookahead NaN", sound.LookaheadLimiter(nan, 50)},
		{"lookahead neg release", sound.LookaheadLimiter(-1, -10)},
		{"lookahead huge dB", sound.LookaheadLimiter(10000, 50)},
		{"lookahead -10000 dB", sound.LookaheadLimiter(-10000, 50)},
		{"distortion huge drive", sound.Distortion(sound.DistortionFold, 10000, 1)},
		{"distortion neg huge drive", sound.Distortion(sound.DistortionTanh, -10000, 1)},
		{"distortion NaN", sound.Distortion(sound.DistortionClip, nan, nan)},
		{"panner NaN", sound.Panner(nan)},
		{"panner Inf", sound.Panner(posInf)},
		{"width NaN", sound.StereoWidth(nan)},
		{"width Inf", sound.StereoWidth(negInf)},
		{"chorus huge depth", sound.Chorus(10, 1e9, 1)},
		{"chorus huge rate", sound.Chorus(1e308, 4, 1)},
		{"chorus NaN", sound.Chorus(nan, nan, nan)},
		{"phaser NaN fb", sound.Phaser(1, 1, nan)},
		{"phaser high rate", sound.Phaser(1e6, 1, 0.9)},
		{"phaser huge rate", sound.Phaser(1e308, 1, 0.5)},
		{"pitchShift huge", sound.PitchShift(10000)},
		{"pitchShift neg huge", sound.PitchShift(-10000)},
		{"pitchShift Inf", sound.PitchShift(posInf)},
	}

	const rate = 48000
	const channels = 2
	const frames = 512

	inputs := map[string][]float64{
		"silence": make([]float64, frames*channels),
		"impulse": func() []float64 {
			s := make([]float64, frames*channels)
			s[0], s[1] = 1, -1
			return s
		}(),
		"sine": func() []float64 {
			s := make([]float64, frames*channels)
			for f := range frames {
				v := math.Sin(2 * math.Pi * 440 * float64(f) / float64(rate))
				s[f*2], s[f*2+1] = v, -v
			}
			return s
		}(),
	}

	for _, tc := range cases {
		for inName, baseIn := range inputs {
			// Offline determinism and finiteness.
			out1 := append([]float64(nil), baseIn...)
			out2 := append([]float64(nil), baseIn...)
			tc.fx.ProcessSamples(out1, rate, channels)
			tc.fx.ProcessSamples(out2, rate, channels)
			for i, v := range out1 {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("offline %s on %s produced non-finite sample[%d]=%v", tc.name, inName, i, v)
				}
				if v != out2[i] {
					t.Fatalf("offline %s on %s non-deterministic at %d: %v vs %v", tc.name, inName, i, v, out2[i])
				}
			}

			// Stateful determinism and finiteness.
			in32 := make([]float32, len(baseIn))
			for i, v := range baseIn {
				in32[i] = float32(v)
			}
			st1 := runStreamed(tc.fx, in32, rate, channels, 128)
			st2 := runStreamed(tc.fx, in32, rate, channels, 128)
			for i, v := range st1 {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					t.Fatalf("stateful %s on %s produced non-finite sample[%d]=%v", tc.name, inName, i, v)
				}
				if v != st2[i] {
					t.Fatalf("stateful %s on %s non-deterministic at %d: %v vs %v", tc.name, inName, i, v, st2[i])
				}
			}
		}
	}

	// Verify extreme stream configs (0/negative sampleRate, 0/negative/huge channels) and empty/odd buffers never OOM or panic.
	streamEffects := []sound.BusEffect{
		sound.LowPass(1000, 0.707),
		sound.EQ(sound.EQBand{Hz: 200, GainDB: 3, Kind: sound.EQBandLowShelf}),
		sound.Delay(time.Hour, 0.5, 0.5),
		sound.Reverb(0.7, 0.5, 0.5),
		sound.Gain(0.5),
		sound.Bitcrush(8, 2),
		sound.Compressor(-18, 4, 10, 100),
		sound.SidechainCompressor(-18, 4, 10, 100, "dlg"),
		sound.Limiter(-1),
		sound.LookaheadLimiter(-1, 50),
		sound.Distortion(sound.DistortionTanh, 6, 0.5),
		sound.Panner(0.25),
		sound.StereoWidth(1.5),
		sound.Chorus(1, 1000, 0.5),
		sound.Phaser(1, 0.5, 0.3),
		sound.PitchShift(4),
	}
	for _, fx := range streamEffects {
		for _, cfg := range [][2]int{{0, 2}, {-48000, 2}, {48000, 0}, {48000, -2}, {48000, 1_000_000}, {48000, 3}} {
			fx.ProcessSamples(nil, cfg[0], cfg[1])
			fx.ProcessSamples([]float64{0.5}, cfg[0], cfg[1])
			if sfx, ok := fx.(sound.StatefulBusEffect); ok {
				inst := sfx.Instance(cfg[0], cfg[1])
				inst.Process(nil)
				inst.Process([]float32{0.5})
				if sc, ok := inst.(sound.SidechainEffectInstance); ok {
					sc.ProcessSidechain([]float32{0.5}, []float32{0.5})
				}
			}
		}
	}
}

func TestProcessWAVWithAllNewEffects(t *testing.T) {
	const rate = 48000
	in := make([]float64, rate/4*2)
	for f := range rate / 4 {
		v := 0.8 * math.Sin(2*math.Pi*440*float64(f)/float64(rate))
		in[f*2], in[f*2+1] = v, v
	}
	wav, err := sound.EncodeWAV(in, rate, 2)
	if err != nil {
		t.Fatal(err)
	}
	chain := sound.EffectChain{
		sound.EQ(
			sound.EQBand{Hz: 120, GainDB: 3, Kind: sound.EQBandLowShelf},
			sound.EQBand{Hz: 1000, GainDB: -2, Q: 1.2},
			sound.EQBand{Hz: 8000, GainDB: 2, Kind: sound.EQBandHighShelf},
		),
		sound.BandPass(880, 1.5),
		sound.Notch(2000, 4),
		sound.Distortion(sound.DistortionTanh, 6, 0.5),
		sound.Chorus(0.5, 3, 0.3),
		sound.Phaser(0.4, 0.3, 0.2),
		sound.PitchShift(2),
		sound.Panner(-0.2),
		sound.StereoWidth(1.2),
		sound.Compressor(-12, 4, 5, 80),
		sound.LookaheadLimiter(-1, 50),
	}
	outWAV, err := chain.ProcessWAV(wav)
	if err != nil {
		t.Fatalf("ProcessWAV: %v", err)
	}
	samples, gotRate, gotCh, err := sound.DecodeWAV(outWAV)
	if err != nil {
		t.Fatalf("DecodeWAV: %v", err)
	}
	if gotRate != rate || gotCh != 2 || len(samples) != len(in) {
		t.Fatalf("got rate=%d ch=%d len=%d, want %d/%d/%d", gotRate, gotCh, len(samples), rate, 2, len(in))
	}
	ceiling := math.Pow(10, -1.0/20)
	if p := peak(samples); !(p <= ceiling+0.001) {
		t.Fatalf("ProcessWAV output peak %v exceeded -1 dBFS ceiling %v", p, ceiling)
	}
}

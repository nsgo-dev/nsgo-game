package sound_test

import (
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func genAnalyserSine(sampleRate, channels, frames int, freqHz, amp float64) []float32 {
	out := make([]float32, frames*channels)
	for f := range frames {
		s := float32(amp * math.Sin(2*math.Pi*freqHz*float64(f)/float64(sampleRate)))
		base := f * channels
		for c := range channels {
			out[base+c] = s
		}
	}
	return out
}

func peakBinOf(bins []float32) (int, float32) {
	bestIdx := 0
	bestVal := float32(math.Inf(-1))
	for i, v := range bins {
		if v > bestVal {
			bestVal = v
			bestIdx = i
		}
	}
	return bestIdx, bestVal
}

func TestAnalyserSineLocalizationAcrossFFTSizes(t *testing.T) {
	const sr = 48000
	sizes := []int{128, 256, 512, 1024, 2048, 4096}

	for _, n := range sizes {
		t.Run(fmt.Sprintf("FFT%d", n), func(t *testing.T) {
			binHz := float64(sr) / float64(n)

			// 1. Bin-aligned sine tone.
			targetBin := max(n/16, 4)
			alignedHz := float64(targetBin) * binHz
			a := sound.NewAnalyser(sound.AnalyserOptions{
				FFTSize:      n,
				SampleRate:   sr,
				Channels:     1,
				Window:       sound.WindowHann,
				HasSmoothing: true,
				Smoothing:    0,
				MinDB:        -100,
				MaxDB:        0,
			})
			if a.FFTSize() != n {
				t.Fatalf("FFTSize() = %d, want %d", a.FFTSize(), n)
			}
			if a.FrequencyBinCount() != n/2 {
				t.Fatalf("FrequencyBinCount() = %d, want %d", a.FrequencyBinCount(), n/2)
			}
			if a.SampleRate() != sr {
				t.Fatalf("SampleRate() = %d, want %d", a.SampleRate(), sr)
			}

			tone := genAnalyserSine(sr, 1, n, alignedHz, 0.5)
			a.Push(tone)

			norm := a.FrequencyData(nil)
			db := a.FrequencyDataDB(nil)
			if len(norm) != n/2 || len(db) != n/2 {
				t.Fatalf("lengths norm=%d db=%d, want %d", len(norm), len(db), n/2)
			}
			gotBin, gotDB := peakBinOf(db)
			if gotBin != targetBin {
				t.Fatalf("bin-aligned peak bin = %d (%.1f Hz), want %d (%.1f Hz)", gotBin, float64(gotBin)*binHz, targetBin, alignedHz)
			}
			wantDB := float32(20 * math.Log10(0.5))
			if !(math.Abs(float64(gotDB-wantDB)) <= 0.05) {
				t.Fatalf("bin-aligned peak dB = %.3f, want %.3f (±0.05 dB)", gotDB, wantDB)
			}
			normPeakBin, normPeak := peakBinOf(norm)
			if normPeakBin != targetBin || !(normPeak >= 0.9) || !(normPeak <= 1.0) {
				t.Fatalf("normalized peak bin=%d val=%.4f, want bin %d near 0.94", normPeakBin, normPeak, targetBin)
			}

			// 2. Off-bin sine tone (quarter-bin offset) must localize to the nearest bin.
			offBinTarget := max(n/10, 5)
			offHz := (float64(offBinTarget) + 0.25) * binHz
			a.Reset()
			a.Push(genAnalyserSine(sr, 1, n, offHz, 0.5))
			dbOff := a.FrequencyDataDB(db)
			gotOffBin, _ := peakBinOf(dbOff)
			if gotOffBin != offBinTarget {
				t.Fatalf("off-bin peak = %d, want nearest bin %d (target %.2f bins)", gotOffBin, offBinTarget, float64(offBinTarget)+0.25)
			}
		})
	}
}

func TestAnalyserParsevalAndWindowCoherentGain(t *testing.T) {
	const sr = 48000
	const n = 1024

	// 1. Exact Parseval conservation with WindowRect on a multi-tone + DC signal (no Nyquist energy).
	rect := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		SampleRate:   sr,
		Channels:     1,
		Window:       sound.WindowRect,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -240,
		MaxDB:        0,
	})
	sig := make([]float32, n)
	var timeMeanSq float64
	for i := range n {
		v := 0.2 +
			0.5*math.Sin(2*math.Pi*12*float64(i)/float64(n)) +
			0.3*math.Cos(2*math.Pi*45*float64(i)/float64(n)+0.4) +
			0.15*math.Sin(2*math.Pi*120*float64(i)/float64(n)-1.1)
		sig[i] = float32(v)
		timeMeanSq += float64(sig[i]) * float64(sig[i])
	}
	timeMeanSq /= float64(n)
	rect.Push(sig)

	db := rect.FrequencyDataDB(nil)
	var freqMeanSq float64
	for k, v := range db {
		if v <= -239.9 {
			continue
		}
		mag := math.Pow(10, float64(v)/20.0)
		if k == 0 {
			freqMeanSq += mag * mag
		} else {
			freqMeanSq += 0.5 * mag * mag
		}
	}
	if !(math.Abs(freqMeanSq-timeMeanSq) <= 1e-5) {
		t.Fatalf("Parseval mean-square mismatch: freq=%.8f time=%.8f", freqMeanSq, timeMeanSq)
	}
	rms := float64(rect.RMS())
	if !(math.Abs(rms*rms-timeMeanSq) <= 1e-5) {
		t.Fatalf("RMS^2=%.8f != timeMeanSq=%.8f", rms*rms, timeMeanSq)
	}

	// 2. Coherent gain check for WindowRect, WindowHann, and WindowBlackman on a bin-aligned sine.
	const targetBin = 32
	const amp = 0.4
	wantDB := 20 * math.Log10(amp)
	tone := genAnalyserSine(sr, 1, n, float64(targetBin)*float64(sr)/float64(n), amp)
	for _, tc := range []struct {
		name string
		win  sound.WindowFunc
	}{
		{"Rect", sound.WindowRect},
		{"Hann", sound.WindowHann},
		{"Blackman", sound.WindowBlackman},
	} {
		a := sound.NewAnalyser(sound.AnalyserOptions{
			FFTSize:      n,
			SampleRate:   sr,
			Channels:     1,
			Window:       tc.win,
			HasSmoothing: true,
			Smoothing:    0,
			MinDB:        -160,
			MaxDB:        0,
		})
		a.Push(tone)
		gotDB := float64(a.FrequencyDataDB(nil)[targetBin])
		if !(math.Abs(gotDB-wantDB) <= 0.05) {
			t.Fatalf("%s coherent gain at bin %d: got %.3f dB, want %.3f dB (±0.05 dB)", tc.name, targetBin, gotDB, wantDB)
		}
	}

	// 3. Off-bin sidelobe suppression ordering: Blackman < Hann < Rect far from a half-bin tone.
	offTone := genAnalyserSine(sr, 1, n, 32.5*float64(sr)/float64(n), 0.5)
	farSidelobe := func(win sound.WindowFunc) float32 {
		a := sound.NewAnalyser(sound.AnalyserOptions{
			FFTSize:      n,
			SampleRate:   sr,
			Channels:     1,
			Window:       win,
			HasSmoothing: true,
			Smoothing:    0,
			MinDB:        -180,
			MaxDB:        0,
		})
		a.Push(offTone)
		bins := a.FrequencyDataDB(nil)
		return bins[100] // far from bin 32.5
	}
	slRect := farSidelobe(sound.WindowRect)
	slHann := farSidelobe(sound.WindowHann)
	slBlackman := farSidelobe(sound.WindowBlackman)
	if !(slBlackman < slHann && slHann < slRect) {
		t.Fatalf("expected far sidelobes Blackman (%.1f dB) < Hann (%.1f dB) < Rect (%.1f dB)", slBlackman, slHann, slRect)
	}
}

func TestAnalyserExponentialSmoothing(t *testing.T) {
	const sr = 48000
	const n = 512
	const targetBin = 16
	const amp = 0.5
	tone := genAnalyserSine(sr, 1, n, float64(targetBin)*float64(sr)/float64(n), amp)
	silence := make([]float32, n)

	for _, alpha := range []float32{0, 0.5, 0.8} {
		t.Run(fmt.Sprintf("alpha_%.1f", alpha), func(t *testing.T) {
			a := sound.NewAnalyser(sound.AnalyserOptions{
				FFTSize:      n,
				HopSize:      n, // one smoothing step per n-frame Push
				SampleRate:   sr,
				Channels:     1,
				Window:       sound.WindowRect,
				HasSmoothing: true,
				Smoothing:    alpha,
				MinDB:        -160,
				MaxDB:        0,
			})
			dbBuf := make([]float32, a.FrequencyBinCount())
			prev := float64(-1)
			for step := 1; step <= 8; step++ {
				a.Push(tone)
				gotDB := float64(a.FrequencyDataDB(dbBuf)[targetBin])
				gotLin := math.Pow(10, gotDB/20.0)
				wantLin := amp * (1.0 - math.Pow(float64(alpha), float64(step)))
				if !(math.Abs(gotLin-wantLin) <= 1e-3) {
					t.Fatalf("attack step %d: linear mag=%.6f, want %.6f", step, gotLin, wantLin)
				}
				if !(alpha <= 0) && !(gotLin > prev) {
					t.Fatalf("attack step %d not strictly monotonic: got %.6f <= prev %.6f", step, gotLin, prev)
				}
				prev = gotLin
			}

			// Decay to silence must decrease monotonically as alpha^k.
			startLin := prev
			for step := 1; step <= 6; step++ {
				a.Push(silence)
				gotDB := float64(a.FrequencyDataDB(dbBuf)[targetBin])
				if alpha == 0 {
					if gotDB != -160 {
						t.Fatalf("alpha=0 decay step %d: got %.2f dB, want -160 dB", step, gotDB)
					}
					continue
				}
				gotLin := math.Pow(10, gotDB/20.0)
				wantLin := startLin * math.Pow(float64(alpha), float64(step))
				if !(math.Abs(gotLin-wantLin) <= 1e-3) {
					t.Fatalf("decay step %d: linear mag=%.6f, want %.6f", step, gotLin, wantLin)
				}
				if !(gotLin < prev) {
					t.Fatalf("decay step %d not strictly decreasing: got %.6f >= prev %.6f", step, gotLin, prev)
				}
				prev = gotLin
			}
		})
	}
}

// The spectrum and its smoothing must advance on fixed HopSize boundaries of the stream, so splitting the same audio into different block sizes yields bit-identical results.
func TestAnalyserSmoothingIndependentOfBlockSize(t *testing.T) {
	const sr = 48000
	const ch = 2
	const n = 512
	const total = 8*n + 300

	// Tone that switches frequency and level halfway so smoothing state matters.
	sig := make([]float32, total*ch)
	for f := range total {
		freq, amp := 16.0*sr/n, 0.5
		if f >= total/2 {
			freq, amp = 40.0*sr/n, 0.2
		}
		s := float32(amp * math.Sin(2*math.Pi*freq*float64(f)/sr))
		sig[f*ch] = s
		sig[f*ch+1] = s
	}

	run := func(chunkFrames int) ([]float32, []float32) {
		a := sound.NewAnalyser(sound.AnalyserOptions{
			FFTSize:    n,
			HopSize:    n / 4,
			SampleRate: sr,
			Channels:   ch,
			Smoothing:  0.8,
		})
		for off := 0; off < total; off += chunkFrames {
			end := min(off+chunkFrames, total)
			a.Push(sig[off*ch : end*ch])
		}
		return a.FrequencyDataDB(nil), a.FrequencyData(nil)
	}

	wantDB, wantNorm := run(total)
	if b, _ := peakBinOf(wantDB); b != 40 {
		t.Fatalf("single-push peak bin = %d, want 40", b)
	}
	for _, chunk := range []int{1, 64, 100, 128, 256, 777, 2048} {
		gotDB, gotNorm := run(chunk)
		for k := range wantDB {
			if math.Float32bits(gotDB[k]) != math.Float32bits(wantDB[k]) || math.Float32bits(gotNorm[k]) != math.Float32bits(wantNorm[k]) {
				t.Fatalf("chunk=%d bin %d: db=%v norm=%v, want db=%v norm=%v (single push)", chunk, k, gotDB[k], gotNorm[k], wantDB[k], wantNorm[k])
			}
		}
	}
}

func TestAnalyserBandEnergyAndAverageFrequency(t *testing.T) {
	const sr = 48000
	const n = 2048

	a := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		SampleRate:   sr,
		Channels:     1,
		Window:       sound.WindowBlackman,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        -20,
	})

	measure := func(freqHz float64) (bass, mid, treble, avg float32) {
		a.Reset()
		a.Push(genAnalyserSine(sr, 1, n, freqHz, 0.25))
		bass = a.BandEnergy(40, 250)
		mid = a.BandEnergy(500, 2000)
		treble = a.BandEnergy(4000, 12000)
		avg = a.AverageFrequency()
		return
	}

	bBass, bMid, bTreb, bAvg := measure(100)
	if !(bBass > 0.15 && bBass > bMid*10 && bBass > bTreb*10 && bAvg > 0) {
		t.Fatalf("100 Hz tone bands: bass=%.4f mid=%.4f treble=%.4f avg=%.4f", bBass, bMid, bTreb, bAvg)
	}

	mBass, mMid, mTreb, mAvg := measure(1000)
	if !(mMid > 0.02 && mMid > mBass*10 && mMid > mTreb*10 && mAvg > 0) {
		t.Fatalf("1 kHz tone bands: bass=%.4f mid=%.4f treble=%.4f avg=%.4f", mBass, mMid, mTreb, mAvg)
	}

	tBass, tMid, tTreb, tAvg := measure(8000)
	if !(tTreb > 0.005 && tTreb > tBass*10 && tTreb > tMid*10 && tAvg > 0) {
		t.Fatalf("8 kHz tone bands: bass=%.4f mid=%.4f treble=%.4f avg=%.4f", tBass, tMid, tTreb, tAvg)
	}

	// Narrow sub-bin query at 8000 Hz should return high energy at the nearest bin.
	if narrow := a.BandEnergy(7999, 8001); !(narrow >= 0.8) {
		t.Fatalf("narrow 8000 Hz query = %.4f, want >= 0.8", narrow)
	}
}

func TestAnalyserRMSPeakAndTimeDomainWraparound(t *testing.T) {
	const sr = 48000
	const n = 256

	// 1. Unit sine RMS == 1/sqrt(2), Peak == 1.0 (using bin-aligned frequency so peak hits exactly 1.0).
	a := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		SampleRate:   sr,
		Channels:     2,
		HasSmoothing: true,
		Smoothing:    0,
	})
	// Cycle of 4 samples (sr/4 = 12 kHz) hits exact +/-1.0 peaks and exact 1/sqrt(2) RMS.
	unitStereo := genAnalyserSine(sr, 2, n, float64(sr)/4.0, 1.0)
	a.Push(unitStereo)
	wantRMS := float32(1.0 / math.Sqrt2)
	if !(math.Abs(float64(a.RMS()-wantRMS)) <= 1e-4) {
		t.Fatalf("unit sine RMS = %.6f, want %.6f", a.RMS(), wantRMS)
	}
	if !(math.Abs(float64(a.Peak()-1.0)) <= 1e-4) {
		t.Fatalf("unit sine Peak = %.6f, want 1.0", a.Peak())
	}

	// 2. Opposite-phase stereo (L = +s, R = -s): mono downmix cancels to 0, while combined RMS/Peak remain intact.
	opp := make([]float32, n*2)
	for f := range n {
		s := float32(math.Sin(2 * math.Pi * float64(f) / 4.0))
		opp[f*2] = s
		opp[f*2+1] = -s
	}
	a.Reset()
	a.Push(opp)
	if !(math.Abs(float64(a.RMS()-wantRMS)) <= 1e-4) {
		t.Fatalf("opposite-phase stereo RMS = %.6f, want %.6f", a.RMS(), wantRMS)
	}
	if !(math.Abs(float64(a.Peak()-1.0)) <= 1e-4) {
		t.Fatalf("opposite-phase stereo Peak = %.6f, want 1.0", a.Peak())
	}
	tdOpp := a.TimeDomainData(nil)
	for i, v := range tdOpp {
		if v != 0 {
			t.Fatalf("opposite-phase mono TimeDomainData[%d] = %v, want 0", i, v)
		}
	}

	// 3. TimeDomainData chronological order before wraparound, after partial wraparound, and after oversized push.
	aMono := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      64,
		SampleRate:   sr,
		Channels:     1,
		HasSmoothing: true,
		Smoothing:    0,
	})
	// Push 20 samples: expect 44 leading zeros then [1..20].
	first := make([]float32, 20)
	for i := range first {
		first[i] = float32(i + 1)
	}
	aMono.PushMono(first)
	td := aMono.TimeDomainData(nil)
	if len(td) != 64 {
		t.Fatalf("len(TimeDomainData) = %d, want 64", len(td))
	}
	for i := range 44 {
		if td[i] != 0 {
			t.Fatalf("pre-wrap td[%d] = %v, want 0", i, td[i])
		}
	}
	for i := range 20 {
		if want := float32(i + 1); td[44+i] != want {
			t.Fatalf("pre-wrap td[%d] = %v, want %v", 44+i, td[44+i], want)
		}
	}

	// Push 70 more samples in two blocks (35 + 35) -> total 90 samples [1..90]; window must hold [27..90].
	b1 := make([]float32, 35)
	b2 := make([]float32, 35)
	for i := range 35 {
		b1[i] = float32(21 + i)
		b2[i] = float32(56 + i)
	}
	aMono.PushMono(b1)
	aMono.PushMono(b2)
	td = aMono.TimeDomainData(td)
	for i := range 64 {
		if want := float32(27 + i); td[i] != want {
			t.Fatalf("wrapped td[%d] = %v, want %v", i, td[i], want)
		}
	}

	// Oversized single push (150 samples [100..249]) -> window must hold [186..249].
	big := make([]float32, 150)
	for i := range big {
		big[i] = float32(100 + i)
	}
	aMono.PushMono(big)
	td = aMono.TimeDomainData(td)
	for i := range 64 {
		if want := float32(186 + i); td[i] != want {
			t.Fatalf("oversized td[%d] = %v, want %v", i, td[i], want)
		}
	}
}

func TestAnalyserSoftwareMixerAndVoiceBitIdentical(t *testing.T) {
	const sr = 44100
	const ch = 2
	const n = 1024
	const targetBin = 24
	freqHz := float64(targetBin) * float64(sr) / float64(n)

	src := genAnalyserSine(sr, ch, n, freqHz, 0.5)
	srcCopy := append([]float32(nil), src...)

	// 1. SoftwareMixer bus attachment.
	mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: ch})
	an := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		Window:       sound.WindowHann,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	mix.SetBusEffects("music", sound.EffectChain{an})
	if an.SampleRate() != sr {
		t.Fatalf("attached SampleRate() = %d, want mixer's %d", an.SampleRate(), sr)
	}
	if an.Channels() != ch {
		t.Fatalf("attached Channels() = %d, want mixer's %d", an.Channels(), ch)
	}

	dst := make([]float32, len(src))
	mix.Mix(dst, src, "music")

	// Rendered PCM must be bit-for-bit identical to src.
	for i := range src {
		if math.Float32bits(dst[i]) != math.Float32bits(srcCopy[i]) {
			t.Fatalf("SoftwareMixer bus sample %d modified: got 0x%08x (%v), want 0x%08x (%v)",
				i, math.Float32bits(dst[i]), dst[i], math.Float32bits(srcCopy[i]), srcCopy[i])
		}
		if math.Float32bits(src[i]) != math.Float32bits(srcCopy[i]) {
			t.Fatalf("src sample %d mutated", i)
		}
	}

	db := an.FrequencyDataDB(nil)
	gotBin, gotDB := peakBinOf(db)
	if gotBin != targetBin {
		t.Fatalf("bus peak bin = %d, want %d", gotBin, targetBin)
	}
	if !(math.Abs(float64(gotDB)-20*math.Log10(0.5)) <= 0.1) {
		t.Fatalf("bus peak dB = %.2f, want ~-6.02", gotDB)
	}
	if !(an.BandEnergy(freqHz-150, freqHz+150) > an.BandEnergy(5000, 12000)*10) {
		t.Fatalf("bus BandEnergy did not isolate tone around %.1f Hz", freqHz)
	}
	if !(math.Abs(float64(an.RMS())-0.5/math.Sqrt2) <= 1e-3) {
		t.Fatalf("bus RMS = %.4f, want %.4f", an.RMS(), 0.5/math.Sqrt2)
	}
	if !(math.Abs(float64(an.Peak())-0.5) <= 1e-3) {
		t.Fatalf("bus Peak = %.4f, want 0.5", an.Peak())
	}
	td := an.TimeDomainData(nil)
	for f := range n {
		if td[f] != srcCopy[f*ch] {
			t.Fatalf("bus waveform[%d] = %v, want %v", f, td[f], srcCopy[f*ch])
		}
	}

	// 2. SoftwareVoice attachment (bit-identical pass-through at unity gain/center pan).
	voiceAn := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	voice := mix.NewVoice()
	voice.SetAnalyser(voiceAn)
	if voice.Analyser() != voiceAn {
		t.Fatal("SoftwareVoice.Analyser() did not return attached Analyser")
	}
	vBuf := append([]float32(nil), srcCopy...)
	voice.Process(vBuf)
	for i := range vBuf {
		if math.Float32bits(vBuf[i]) != math.Float32bits(srcCopy[i]) {
			t.Fatalf("SoftwareVoice sample %d modified: got 0x%08x, want 0x%08x",
				i, math.Float32bits(vBuf[i]), math.Float32bits(srcCopy[i]))
		}
	}
	if vBin, _ := peakBinOf(voiceAn.FrequencyDataDB(nil)); vBin != targetBin {
		t.Fatalf("voice peak bin = %d, want %d", vBin, targetBin)
	}
	voice.Reset()
	if voiceAn.RMS() != 0 || voiceAn.Peak() != 0 {
		t.Fatalf("SoftwareVoice.Reset did not reset attached Analyser: rms=%v peak=%v", voiceAn.RMS(), voiceAn.Peak())
	}
	voice.SetAnalyser(nil)
	if voice.Analyser() != nil {
		t.Fatal("SetAnalyser(nil) did not detach Analyser")
	}

	// 3. Offline BusEffect.ProcessSamples bit-transparency.
	offAn := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	pcm64 := make([]float64, len(srcCopy))
	for i, s := range srcCopy {
		pcm64[i] = float64(s)
	}
	pcm64Copy := append([]float64(nil), pcm64...)
	offAn.ProcessSamples(pcm64, sr, ch)
	for i := range pcm64 {
		if math.Float64bits(pcm64[i]) != math.Float64bits(pcm64Copy[i]) {
			t.Fatalf("ProcessSamples modified float64 sample %d", i)
		}
	}
	if b, _ := peakBinOf(offAn.FrequencyDataDB(nil)); b != targetBin {
		t.Fatalf("ProcessSamples peak bin = %d, want %d", b, targetBin)
	}
}

func TestAnalyserZeroAllocAndConcurrentRace(t *testing.T) {
	const sr = 48000
	const ch = 2
	const n = 1024

	a := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:    n,
		SampleRate: sr,
		Channels:   ch,
	})
	block := genAnalyserSine(sr, ch, 256, 1000, 0.5)
	monoBlock := genAnalyserSine(sr, 1, 256, 1000, 0.5)
	freqBuf := make([]float32, a.FrequencyBinCount())
	dbBuf := make([]float32, a.FrequencyBinCount())
	tdBuf := make([]float32, a.FFTSize())

	// Warm up.
	for range 4 {
		a.Process(block)
	}

	checkZero := func(name string, fn func()) {
		t.Helper()
		if allocs := testing.AllocsPerRun(40, fn); allocs != 0 {
			t.Fatalf("%s allocated %.1f times/op, want 0", name, allocs)
		}
	}

	checkZero("Process", func() { a.Process(block) })
	checkZero("Push", func() { a.Push(block) })
	checkZero("PushMono", func() { a.PushMono(monoBlock) })
	checkZero("FrequencyData", func() { _ = a.FrequencyData(freqBuf) })
	checkZero("FrequencyDataDB", func() { _ = a.FrequencyDataDB(dbBuf) })
	checkZero("TimeDomainData", func() { _ = a.TimeDomainData(tdBuf) })
	checkZero("AverageFrequency", func() { _ = a.AverageFrequency() })
	checkZero("BandEnergy", func() { _ = a.BandEnergy(200, 2000) })
	checkZero("RMS", func() { _ = a.RMS() })
	checkZero("Peak", func() { _ = a.Peak() })
	checkZero("Reset+Process", func() {
		a.Reset()
		a.Process(block)
	})

	// SoftwareMixer.Mix and SoftwareVoice.Process with attached Analyser must also allocate 0.
	mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: ch})
	busAn := sound.NewAnalyser(sound.AnalyserOptions{FFTSize: n})
	mix.SetBusEffects("fx", sound.EffectChain{busAn})
	dst := make([]float32, len(block))
	for range 4 {
		clear(dst)
		mix.Mix(dst, block, "fx")
	}
	checkZero("SoftwareMixer.Mix", func() {
		clear(dst)
		mix.Mix(dst, block, "fx")
	})

	voice := mix.NewVoice()
	voice.SetAnalyser(sound.NewAnalyser(sound.AnalyserOptions{FFTSize: n}))
	vBuf := make([]float32, len(block))
	for range 4 {
		copy(vBuf, block)
		voice.Process(vBuf)
	}
	checkZero("SoftwareVoice.Process", func() {
		copy(vBuf, block)
		voice.Process(vBuf)
	})

	// Concurrent -race stress test: single audio goroutine writing while multiple goroutines read and Reset.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		toggle := false
		for {
			select {
			case <-stop:
				return
			default:
				if toggle {
					a.Process(block)
				} else {
					a.Push(block)
				}
				toggle = !toggle
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 40 {
			a.Reset()
			time.Sleep(250 * time.Microsecond)
		}
	}()
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binCount := a.FrequencyBinCount()
			fftSize := a.FFTSize()
			f := make([]float32, binCount)
			d := make([]float32, binCount)
			w := make([]float32, fftSize)
			for range 200 {
				fg := a.FrequencyData(f)
				dg := a.FrequencyDataDB(d)
				wgOut := a.TimeDomainData(w)
				avg := a.AverageFrequency()
				band := a.BandEnergy(80, 4000)
				rms := a.RMS()
				pk := a.Peak()
				if len(fg) != binCount || len(dg) != binCount || len(wgOut) != fftSize {
					t.Errorf("unexpected lengths: freq=%d db=%d td=%d", len(fg), len(dg), len(wgOut))
					return
				}
				for _, v := range fg {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || !(v >= 0) || !(v <= 1) {
						t.Errorf("invalid concurrent FrequencyData value %v", v)
						return
					}
				}
				for _, v := range dg {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						t.Errorf("invalid concurrent FrequencyDataDB value %v", v)
						return
					}
				}
				for _, v := range wgOut {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						t.Errorf("invalid concurrent TimeDomainData value %v", v)
						return
					}
				}
				if math.IsNaN(float64(avg)) || math.IsInf(float64(avg), 0) || !(avg >= 0) || !(avg <= 1) {
					t.Errorf("invalid concurrent AverageFrequency %v", avg)
					return
				}
				if math.IsNaN(float64(band)) || math.IsInf(float64(band), 0) || !(band >= 0) || !(band <= 1) {
					t.Errorf("invalid concurrent BandEnergy %v", band)
					return
				}
				if math.IsNaN(float64(rms)) || math.IsInf(float64(rms), 0) || !(rms >= 0) {
					t.Errorf("invalid concurrent RMS %v", rms)
					return
				}
				if math.IsNaN(float64(pk)) || math.IsInf(float64(pk), 0) || !(pk >= 0) {
					t.Errorf("invalid concurrent Peak %v", pk)
					return
				}
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func TestAnalyserEdgeCasesAndSanitization(t *testing.T) {
	// 1. Silence clamps cleanly to MinDB / 0.0 without -Inf or NaN.
	a := sound.NewAnalyser(sound.AnalyserOptions{})
	if a.FFTSize() != sound.DefaultAnalyserFFTSize || a.FrequencyBinCount() != sound.DefaultAnalyserFFTSize/2 || a.SampleRate() != 48000 || a.Channels() != 2 {
		t.Fatalf("unexpected defaults: fft=%d bins=%d sr=%d ch=%d", a.FFTSize(), a.FrequencyBinCount(), a.SampleRate(), a.Channels())
	}
	a.Push(make([]float32, 2048*2))
	norm := a.FrequencyData(nil)
	db := a.FrequencyDataDB(nil)
	for i := range norm {
		if norm[i] != 0 || math.IsNaN(float64(norm[i])) {
			t.Fatalf("silence norm[%d] = %v, want 0", i, norm[i])
		}
		if db[i] != sound.DefaultAnalyserMinDB || math.IsInf(float64(db[i]), 0) || math.IsNaN(float64(db[i])) {
			t.Fatalf("silence db[%d] = %v, want %v", i, db[i], sound.DefaultAnalyserMinDB)
		}
	}
	if a.AverageFrequency() != 0 || a.BandEnergy(20, 20000) != 0 || a.RMS() != 0 || a.Peak() != 0 {
		t.Fatalf("silence scalars non-zero: avg=%v band=%v rms=%v peak=%v", a.AverageFrequency(), a.BandEnergy(20, 20000), a.RMS(), a.Peak())
	}

	// 2. NaN / +/-Inf / extreme PCM must never permanently poison smoothing or produce NaN/Inf.
	an := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:    512,
		SampleRate: 48000,
		Channels:   1,
		Smoothing:  0.8,
		MinDB:      -100,
		MaxDB:      0,
	})
	bad := make([]float32, 512)
	for i := range bad {
		switch i % 4 {
		case 0:
			bad[i] = float32(math.NaN())
		case 1:
			bad[i] = float32(math.Inf(1))
		case 2:
			bad[i] = float32(math.Inf(-1))
		case 3:
			bad[i] = 1e30
		}
	}
	an.Push(bad)
	for i, v := range an.FrequencyData(nil) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || !(v >= 0) || !(v <= 1) {
			t.Fatalf("corrupt norm[%d] = %v", i, v)
		}
	}
	for i, v := range an.FrequencyDataDB(nil) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("corrupt db[%d] = %v", i, v)
		}
	}
	for i, v := range an.TimeDomainData(nil) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || !(math.Abs(float64(v)) <= 1e6) {
			t.Fatalf("corrupt TimeDomainData[%d] = %v", i, v)
		}
	}
	if math.IsNaN(float64(an.RMS())) || math.IsInf(float64(an.RMS()), 0) || math.IsNaN(float64(an.Peak())) || math.IsInf(float64(an.Peak()), 0) {
		t.Fatalf("corrupt RMS/Peak: rms=%v peak=%v", an.RMS(), an.Peak())
	}
	// Subnormal PCM must also produce finite, non-NaN waveform and spectrum outputs.
	subnorm := make([]float32, 512)
	for i := range subnorm {
		subnorm[i] = math.SmallestNonzeroFloat32
	}
	an.Reset()
	an.Push(subnorm)
	for i, v := range an.TimeDomainData(nil) {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("subnormal TimeDomainData[%d] = %v", i, v)
		}
	}
	if math.IsNaN(float64(an.RMS())) || math.IsNaN(float64(an.Peak())) {
		t.Fatalf("subnormal RMS/Peak produced NaN: rms=%v peak=%v", an.RMS(), an.Peak())
	}
	// Feed clean sine until smoothing recovers cleanly.
	const bin = 16
	clean := genAnalyserSine(48000, 1, 512, float64(bin)*48000.0/512.0, 0.5)
	for range 60 {
		an.Push(clean)
	}
	if gotBin, _ := peakBinOf(an.FrequencyDataDB(nil)); gotBin != bin {
		t.Fatalf("failed to recover after corrupt PCM: peak bin = %d, want %d", gotBin, bin)
	}
	if !(math.Abs(float64(an.RMS())-0.5/math.Sqrt2) <= 1e-3) {
		t.Fatalf("RMS failed to recover after corrupt PCM: got %.4f", an.RMS())
	}

	// 3. Invalid options must clamp/default cleanly without panicking.
	for _, tc := range []struct {
		in, want int
	}{
		{-100, 2048}, {0, 2048}, {1, 32}, {32, 32}, {48, 64}, {90, 64}, {100, 128}, {16384, 16384}, {999999, 16384},
	} {
		x := sound.NewAnalyser(sound.AnalyserOptions{
			FFTSize:    tc.in,
			SampleRate: -1,
			Channels:   -5,
			Window:     sound.WindowFunc(99),
			Smoothing:  float32(math.NaN()),
			MinDB:      -10,
			MaxDB:      -50, // inverted
		})
		if x.FFTSize() != tc.want || x.FrequencyBinCount() != tc.want/2 {
			t.Fatalf("FFTSize(%d) = %d (bins %d), want %d", tc.in, x.FFTSize(), x.FrequencyBinCount(), tc.want)
		}
		if x.SampleRate() != 48000 || x.Channels() != 2 {
			t.Fatalf("invalid sr/ch not defaulted: sr=%d ch=%d", x.SampleRate(), x.Channels())
		}
		x.Push(make([]float32, 64))
		if d := x.FrequencyDataDB(nil)[0]; d != sound.DefaultAnalyserMinDB {
			t.Fatalf("inverted MinDB/MaxDB did not fall back: db[0]=%v, want %v", d, sound.DefaultAnalyserMinDB)
		}
	}

	// Smoothing out of range clamping and monotonic clamp near 1.0 (0.9999 and 1.0 both clamp to 0.999).
	tone64 := genAnalyserSine(48000, 1, 64, 3000, 0.5)
	var prevHighAvg float32 = -1
	for _, sm := range []float32{0.9999, 1.0, 1.5} {
		opts := sound.DefaultAnalyserOptions()
		opts.FFTSize = 64
		opts.Channels = 1
		opts.Smoothing = sm
		hiSmooth := sound.NewAnalyser(opts)
		hiSmooth.Push(tone64)
		v := hiSmooth.AverageFrequency()
		if math.IsNaN(float64(v)) || !(v > 0) || !(v <= 1) {
			t.Fatalf("Smoothing=%v produced invalid avg=%v, want in (0, 1]", sm, v)
		}
		if !(prevHighAvg < 0) && v != prevHighAvg {
			t.Fatalf("non-monotonic clamp near 1.0: Smoothing=%v avg=%v != previous %v", sm, v, prevHighAvg)
		}
		prevHighAvg = v
	}

	// MinDB/MaxDB NaN & Inf guards.
	badDB := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize: 64,
		MinDB:   float32(math.NaN()),
		MaxDB:   float32(math.Inf(1)),
	})
	badDB.Push(make([]float32, 128))
	if d := badDB.FrequencyDataDB(nil)[0]; d != sound.DefaultAnalyserMinDB {
		t.Fatalf("NaN/Inf dB range fallback = %v, want %v", d, sound.DefaultAnalyserMinDB)
	}

	// 4. BandEnergy invalid/out-of-range/NaN queries return 0.
	for _, q := range [][2]float64{
		{2000, 1000},
		{-500, -100},
		{24000, 30000},
		{math.NaN(), 1000},
		{100, math.NaN()},
		{math.Inf(-1), 1000},
		{100, math.Inf(1)},
	} {
		if got := an.BandEnergy(q[0], q[1]); got != 0 {
			t.Fatalf("BandEnergy(%v, %v) = %v, want 0", q[0], q[1], got)
		}
	}

	// 5. Short destination slices allocate cleanly to the required length.
	short := make([]float32, 4)
	if got := an.FrequencyData(short); len(got) != an.FrequencyBinCount() {
		t.Fatalf("short dst FrequencyData len = %d, want %d", len(got), an.FrequencyBinCount())
	}
	if got := an.FrequencyDataDB(short); len(got) != an.FrequencyBinCount() {
		t.Fatalf("short dst FrequencyDataDB len = %d, want %d", len(got), an.FrequencyBinCount())
	}
	if got := an.TimeDomainData(short); len(got) != an.FFTSize() {
		t.Fatalf("short dst TimeDomainData len = %d, want %d", len(got), an.FFTSize())
	}

	// 6. Reset immediately clears queries before next Push.
	an.Reset()
	if an.RMS() != 0 || an.Peak() != 0 || an.AverageFrequency() != 0 || an.BandEnergy(20, 20000) != 0 {
		t.Fatal("Reset did not immediately clear scalar metrics")
	}
	if d := an.FrequencyDataDB(nil)[bin]; d != -100 {
		t.Fatalf("Reset did not immediately reset FrequencyDataDB: got %v, want -100", d)
	}
	if td := an.TimeDomainData(nil); td[len(td)-1] != 0 {
		t.Fatalf("Reset did not immediately zero TimeDomainData: last=%v", td[len(td)-1])
	}

	// 7. Nil receiver safety.
	var nilAn *sound.Analyser
	nilAn.Process(clean)
	nilAn.Push(clean)
	nilAn.PushMono(clean)
	nilAn.ProcessSamples(nil, 48000, 2)
	nilAn.Reset()
	if nilAn.FFTSize() != 0 || nilAn.FrequencyBinCount() != 0 || nilAn.SampleRate() != 0 || nilAn.Channels() != 0 {
		t.Fatal("nil Analyser returned non-zero config")
	}
	if nilAn.AverageFrequency() != 0 || nilAn.BandEnergy(20, 2000) != 0 || nilAn.RMS() != 0 || nilAn.Peak() != 0 {
		t.Fatal("nil Analyser returned non-zero metrics")
	}
	if got := nilAn.FrequencyData(nil); got != nil {
		t.Fatalf("nil Analyser FrequencyData(nil) = %v, want nil", got)
	}
	if got := nilAn.FrequencyDataDB(nil); got != nil {
		t.Fatalf("nil Analyser FrequencyDataDB(nil) = %v, want nil", got)
	}
	if got := nilAn.TimeDomainData(nil); got != nil {
		t.Fatalf("nil Analyser TimeDomainData(nil) = %v, want nil", got)
	}
}

func TestAnalyserPushAfterInstanceAndProcessSamples(t *testing.T) {
	const srDirect = 48000
	const srMixer = 44100
	const n = 512

	// 1. Attach to SoftwareMixer (via Instance), then detach and resume direct Push / PushMono / Process.
	an := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		SampleRate:   srDirect,
		Channels:     2,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: srMixer, Channels: 2})
	mix.SetBusEffects("music", sound.EffectChain{an})
	if an.SampleRate() != srMixer {
		t.Fatalf("attached SampleRate = %d, want %d", an.SampleRate(), srMixer)
	}
	mixSrc := genAnalyserSine(srMixer, 2, n, float64(10)*float64(srMixer)/float64(n), 0.5)
	mixDst := make([]float32, len(mixSrc))
	mix.Mix(mixDst, mixSrc, "music")
	if b, _ := peakBinOf(an.FrequencyDataDB(nil)); b != 10 {
		t.Fatalf("attached peak bin = %d, want 10", b)
	}

	// Detach from mixer and push directly into an: writes must NOT be lost.
	mix.SetBusEffects("music", nil)
	directBin := 25
	directTone := genAnalyserSine(srDirect, 2, n, float64(directBin)*float64(srDirect)/float64(n), 0.6)
	an.Push(directTone)
	if an.SampleRate() != srDirect {
		t.Fatalf("after detach+Push SampleRate = %d, want %d", an.SampleRate(), srDirect)
	}
	if b, _ := peakBinOf(an.FrequencyDataDB(nil)); b != directBin {
		t.Fatalf("after detach+Push peak bin = %d, want %d", b, directBin)
	}
	if !(math.Abs(float64(an.Peak())-0.6) <= 1e-2) {
		t.Fatalf("after detach+Push Peak = %.4f, want ~0.6", an.Peak())
	}

	// Subsequent hot-path Push must still allocate 0.
	if allocs := testing.AllocsPerRun(30, func() { an.Push(directTone) }); allocs != 0 {
		t.Fatalf("Push after switching back allocated %.1f times/op, want 0", allocs)
	}

	// 2. ProcessSamples followed by PushMono and Process must publish cleanly (no orphaned exchange).
	pcm64 := make([]float64, n*2)
	for i, s := range mixSrc {
		pcm64[i] = float64(s)
	}
	an.ProcessSamples(pcm64, srMixer, 2)
	if an.SampleRate() != srMixer {
		t.Fatalf("after ProcessSamples SampleRate = %d, want %d", an.SampleRate(), srMixer)
	}
	if b, _ := peakBinOf(an.FrequencyDataDB(nil)); b != 10 {
		t.Fatalf("after ProcessSamples peak bin = %d, want 10", b)
	}

	monoBin := 40
	monoTone := genAnalyserSine(srDirect, 1, n, float64(monoBin)*float64(srDirect)/float64(n), 0.75)
	an.PushMono(monoTone)
	if an.SampleRate() != srDirect {
		t.Fatalf("after ProcessSamples+PushMono SampleRate = %d, want %d", an.SampleRate(), srDirect)
	}
	if b, _ := peakBinOf(an.FrequencyDataDB(nil)); b != monoBin {
		t.Fatalf("after ProcessSamples+PushMono peak bin = %d, want %d", b, monoBin)
	}
	if !(math.Abs(float64(an.Peak())-0.75) <= 1e-2) {
		t.Fatalf("after ProcessSamples+PushMono Peak = %.4f, want ~0.75", an.Peak())
	}

	an.ProcessSamples(pcm64, srMixer, 2)
	an.Process(directTone)
	if b, _ := peakBinOf(an.FrequencyDataDB(nil)); b != directBin {
		t.Fatalf("after ProcessSamples+Process peak bin = %d, want %d", b, directBin)
	}
}

func TestAnalyserPartialFramesChannelMismatchBandEdgesAndZeroValue(t *testing.T) {
	// 1. Empty, sub-frame, and partial trailing frame Push handling.
	a := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      64,
		SampleRate:   48000,
		Channels:     2,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	a.Push(nil)
	a.Push([]float32{})
	a.Push([]float32{0.5}) // < 1 stereo frame: ignored cleanly
	a.PushMono(nil)
	if a.RMS() != 0 || a.Peak() != 0 {
		t.Fatalf("empty/sub-frame pushes mutated state: rms=%v peak=%v", a.RMS(), a.Peak())
	}

	// Stereo slice with 64 complete frames + 1 dangling trailing sample (length 129).
	stereoWithTrail := make([]float32, 64*2+1)
	for f := range 64 {
		stereoWithTrail[f*2] = 0.5
		stereoWithTrail[f*2+1] = 0.5
	}
	stereoWithTrail[128] = 99.0 // partial trailing frame must be ignored, not drop the 64 complete frames
	a.Push(stereoWithTrail)
	if !(math.Abs(float64(a.RMS())-0.5) <= 1e-4) || !(math.Abs(float64(a.Peak())-0.5) <= 1e-4) {
		t.Fatalf("partial trailing frame Push: rms=%v peak=%v, want 0.5 / 0.5", a.RMS(), a.Peak())
	}

	// 2. SoftwareMixer / SoftwareVoice channel-count mismatch (mono and 4-ch mixers with stereo-default Analyser).
	for _, ch := range []int{1, 4} {
		t.Run(fmt.Sprintf("MixerChannels_%d", ch), func(t *testing.T) {
			const sr = 48000
			const n = 512
			const bin = 12
			mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: ch})
			an := sound.NewAnalyser(sound.AnalyserOptions{
				FFTSize:      n,
				HasSmoothing: true,
				Smoothing:    0,
				MinDB:        -100,
				MaxDB:        0,
			})
			mix.SetBusEffects("bus", sound.EffectChain{an})
			if an.Channels() != ch {
				t.Fatalf("attached Channels() = %d, want %d", an.Channels(), ch)
			}
			src := genAnalyserSine(sr, ch, n, float64(bin)*float64(sr)/float64(n), 0.5)
			srcCopy := append([]float32(nil), src...)
			dst := make([]float32, len(src))
			mix.Mix(dst, src, "bus")
			for i := range src {
				if math.Float32bits(dst[i]) != math.Float32bits(srcCopy[i]) {
					t.Fatalf("ch=%d sample %d modified", ch, i)
				}
			}
			if gotBin, _ := peakBinOf(an.FrequencyDataDB(nil)); gotBin != bin {
				t.Fatalf("ch=%d bus peak bin = %d, want %d", ch, gotBin, bin)
			}
			if allocs := testing.AllocsPerRun(20, func() {
				clear(dst)
				mix.Mix(dst, src, "bus")
			}); allocs != 0 {
				t.Fatalf("ch=%d SoftwareMixer.Mix allocated %.1f times/op, want 0", ch, allocs)
			}

			// SoftwareVoice tap with mismatched channel count.
			vAn := sound.NewAnalyser(sound.AnalyserOptions{
				FFTSize:      n,
				HasSmoothing: true,
				Smoothing:    0,
				MinDB:        -100,
				MaxDB:        0,
			})
			voice := mix.NewVoice()
			voice.SetAnalyser(vAn)
			if vAn.Channels() != ch {
				t.Fatalf("voice attached Channels() = %d, want %d", vAn.Channels(), ch)
			}
			vBuf := append([]float32(nil), srcCopy...)
			voice.Process(vBuf)
			for i := range vBuf {
				if math.Float32bits(vBuf[i]) != math.Float32bits(srcCopy[i]) {
					t.Fatalf("ch=%d voice sample %d modified", ch, i)
				}
			}
			if gotBin, _ := peakBinOf(vAn.FrequencyDataDB(nil)); gotBin != bin {
				t.Fatalf("ch=%d voice peak bin = %d, want %d", ch, gotBin, bin)
			}
		})
	}

	// 3. BandEnergy boundary cases: minHz == maxHz, DC (0, 0), negative minHz, maxHz > Nyquist, near-Nyquist.
	const sr = 48000
	const n = 1024
	bandAn := sound.NewAnalyser(sound.AnalyserOptions{
		FFTSize:      n,
		SampleRate:   sr,
		Channels:     1,
		Window:       sound.WindowRect,
		HasSmoothing: true,
		Smoothing:    0,
		MinDB:        -100,
		MaxDB:        0,
	})
	// DC signal for BandEnergy(0, 0) and negative-to-positive range.
	dc := make([]float32, n)
	for i := range dc {
		dc[i] = 0.5
	}
	bandAn.Push(dc)
	if e := bandAn.BandEnergy(0, 0); !(e >= 0.9) || !(e <= 1.0) {
		t.Fatalf("DC BandEnergy(0, 0) = %v, want ~0.94", e)
	}
	if e := bandAn.BandEnergy(-100, 200); !(e > 0) || !(e <= 1) {
		t.Fatalf("DC BandEnergy(-100, 200) = %v, want in (0, 1]", e)
	}

	// 1 kHz tone for exact minHz == maxHz and range spanning past Nyquist.
	bandAn.Reset()
	tone1k := genAnalyserSine(sr, 1, n, float64(21)*float64(sr)/float64(n), 0.5)
	freq1k := float64(21) * float64(sr) / float64(n)
	bandAn.Push(tone1k)
	if e := bandAn.BandEnergy(freq1k, freq1k); !(e >= 0.9) {
		t.Fatalf("exact bin BandEnergy(%.2f, %.2f) = %v, want >= 0.9", freq1k, freq1k, e)
	}
	if e := bandAn.BandEnergy(500, 40000); !(e > 0) || !(e <= 1) {
		t.Fatalf("spanning-Nyquist BandEnergy(500, 40000) = %v, want in (0, 1]", e)
	}
	// Near-Nyquist narrow band at highest bin (k = n/2 - 1 = 511 -> 23953.125 Hz).
	bandAn.Reset()
	topFreq := float64(n/2-1) * float64(sr) / float64(n)
	bandAn.Push(genAnalyserSine(sr, 1, n, topFreq, 0.5))
	if e := bandAn.BandEnergy(23990, 23999); !(e >= 0.9) || math.IsNaN(float64(e)) {
		t.Fatalf("near-Nyquist BandEnergy(23990, 23999) = %v, want >= 0.9 (nearest bin %d)", e, n/2-1)
	}

	// 4. Zero-value &Analyser{} must never panic on Instance, ProcessSamples, Process, Push, PushMono, or queries.
	var zeroAn sound.Analyser
	zeroAn.Process([]float32{0.5, 0.5})
	zeroAn.Push([]float32{0.5, 0.5})
	zeroAn.PushMono([]float32{0.5})
	zeroAn.Reset()
	if zeroAn.FFTSize() != 0 || zeroAn.RMS() != 0 || zeroAn.Peak() != 0 {
		t.Fatalf("untouched zero-value Analyser unexpected state: fft=%d rms=%v peak=%v", zeroAn.FFTSize(), zeroAn.RMS(), zeroAn.Peak())
	}

	inst := zeroAn.Instance(48000, 2)
	if zeroAn.FFTSize() != sound.DefaultAnalyserFFTSize || zeroAn.FrequencyBinCount() != sound.DefaultAnalyserFFTSize/2 {
		t.Fatalf("zero-value Analyser after Instance: fft=%d bins=%d", zeroAn.FFTSize(), zeroAn.FrequencyBinCount())
	}
	inst.Process(genAnalyserSine(48000, 2, 2048, 1000, 0.5))
	if !(zeroAn.RMS() > 0.3) || !(zeroAn.Peak() > 0.4) {
		t.Fatalf("zero-value Analyser Instance did not publish levels: rms=%v peak=%v", zeroAn.RMS(), zeroAn.Peak())
	}

	var zeroOff sound.Analyser
	pcm := make([]float64, 2048*2)
	for i := range 2048 {
		v := 0.5 * math.Sin(2*math.Pi*1000*float64(i)/48000.0)
		pcm[i*2] = v
		pcm[i*2+1] = v
	}
	zeroOff.ProcessSamples(pcm, 48000, 2)
	if !(zeroOff.RMS() > 0.3) || len(zeroOff.FrequencyData(nil)) != sound.DefaultAnalyserFFTSize/2 {
		t.Fatalf("zero-value Analyser ProcessSamples failed: rms=%v bins=%d", zeroOff.RMS(), len(zeroOff.FrequencyData(nil)))
	}
}

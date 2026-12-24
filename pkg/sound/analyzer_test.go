package sound_test

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

func genSineInterleaved32(sampleRate, channels, frames int, freqHz, amp float64) []float32 {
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

func genSineInterleaved64(sampleRate, channels, frames int, freqHz, amp float64) []float64 {
	out := make([]float64, frames*channels)
	for f := range frames {
		s := amp * math.Sin(2*math.Pi*freqHz*float64(f)/float64(sampleRate))
		base := f * channels
		for c := range channels {
			out[base+c] = s
		}
	}
	return out
}

func feedBlocks(t *testing.T, proc func([]float32), pcm []float32, blockFrames, channels int) {
	t.Helper()
	step := blockFrames * channels
	for off := 0; off < len(pcm); off += step {
		end := min(off+step, len(pcm))
		proc(pcm[off:end])
	}
}

func TestAnalyzerPureSineFFTAndMeters(t *testing.T) {
	cases := []struct {
		name       string
		sampleRate int
		channels   int
		fftSize    int
		bin        int
		amp        float64
	}{
		{"48k_stereo_1024_bin21", 48000, 2, 1024, 21, 0.5},  // ~984.375 Hz, -6.02 dBFS peak
		{"44k1_mono_2048_bin46", 44100, 1, 2048, 46, 0.25},  // ~990.5 Hz, -12.04 dBFS peak
		{"96k_stereo_4096_bin43", 96000, 2, 4096, 43, 0.75}, // ~1007.8 Hz, -2.50 dBFS peak
		{"22k_mono_256_bin12", 22050, 1, 256, 12, 0.5},      // ~1033.6 Hz, -6.02 dBFS peak
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			freq := float64(tc.bin) * float64(tc.sampleRate) / float64(tc.fftSize)
			an := sound.NewAnalyzer(sound.AnalyzerOptions{
				SampleRate: tc.sampleRate,
				Channels:   tc.channels,
				FFTSize:    tc.fftSize,
				BandCount:  16,
			})
			// Feed 3.5 seconds so both 400ms momentary and 3s short-term LUFS stabilize fully.
			frames := int(3.5 * float64(tc.sampleRate))
			pcm := genSineInterleaved32(tc.sampleRate, tc.channels, frames, freq, tc.amp)
			feedBlocks(t, an.Process, pcm, 256, tc.channels)

			snap := an.Snapshot()
			if snap.FFTSize != tc.fftSize {
				t.Fatalf("FFTSize = %d, want %d", snap.FFTSize, tc.fftSize)
			}
			if len(snap.Magnitudes) != tc.fftSize/2+1 {
				t.Fatalf("len(Magnitudes) = %d, want %d", len(snap.Magnitudes), tc.fftSize/2+1)
			}

			// Check peak FFT bin and frequency.
			bestBin := 0
			var bestMag float32
			for i := 1; i < len(snap.Magnitudes); i++ {
				if snap.Magnitudes[i] > bestMag {
					bestMag = snap.Magnitudes[i]
					bestBin = i
				}
			}
			if bestBin != tc.bin {
				t.Fatalf("peak bin = %d (%.1f Hz), want %d (%.1f Hz)", bestBin, snap.BinFrequency(bestBin), tc.bin, freq)
			}
			gotPeakFreq := snap.PeakFrequency()
			if !(math.Abs(gotPeakFreq-freq) <= float64(tc.sampleRate)/float64(tc.fftSize)*0.25) {
				t.Fatalf("PeakFrequency = %.2f Hz, want %.2f Hz", gotPeakFreq, freq)
			}

			// Hann-normalized magnitude at bin center should match sine amplitude within ±0.5 dB.
			wantPeakDB := 20 * math.Log10(tc.amp)
			gotBinDB := float64(snap.MagnitudeDB(tc.bin))
			if !(math.Abs(gotBinDB-wantPeakDB) <= 0.5) {
				t.Fatalf("bin %d magnitude = %.2f dBFS, want %.2f dBFS (±0.5 dB)", tc.bin, gotBinDB, wantPeakDB)
			}

			// RMS dBFS = 20*log10(amp / sqrt(2)).
			wantRMSDB := 20 * math.Log10(tc.amp/math.Sqrt2)
			if !(math.Abs(float64(snap.RMSDB)-wantRMSDB) <= 0.5) {
				t.Fatalf("RMSDB = %.2f dBFS, want %.2f dBFS (±0.5 dB)", snap.RMSDB, wantRMSDB)
			}
			for c := range tc.channels {
				if !(math.Abs(float64(snap.ChannelRMSDB[c])-wantRMSDB) <= 0.5) {
					t.Fatalf("ChannelRMSDB[%d] = %.2f, want %.2f (±0.5 dB)", c, snap.ChannelRMSDB[c], wantRMSDB)
				}
				if !(math.Abs(float64(snap.ChannelPeakDB[c])-wantPeakDB) <= 0.5) {
					t.Fatalf("ChannelPeakDB[%d] = %.2f, want %.2f (±0.5 dB)", c, snap.ChannelPeakDB[c], wantPeakDB)
				}
			}
			if !(math.Abs(float64(snap.TruePeakDB)-wantPeakDB) <= 0.5) {
				t.Fatalf("TruePeakDB = %.2f dBFS, want %.2f dBFS (±0.5 dB)", snap.TruePeakDB, wantPeakDB)
			}

			// ITU-R BS.1770 K-weighted LUFS for a ~1 kHz sine:
			// Mono: LUFS ≈ RMS dBFS; Stereo (identical L&R): LUFS ≈ RMS dBFS + 3.01 dB = Peak dBFS.
			wantLUFS := wantRMSDB + 10*math.Log10(float64(tc.channels))
			if !(math.Abs(float64(snap.MomentaryLUFS)-wantLUFS) <= 0.5) {
				t.Fatalf("MomentaryLUFS = %.2f, want %.2f (±0.5 dB)", snap.MomentaryLUFS, wantLUFS)
			}
			if !(math.Abs(float64(snap.ShortTermLUFS)-wantLUFS) <= 0.5) {
				t.Fatalf("ShortTermLUFS = %.2f, want %.2f (±0.5 dB)", snap.ShortTermLUFS, wantLUFS)
			}

			// Non-overlapping logarithmic bands: total band power across bands must conserve
			// signal RMS energy (no boundary-bin double counting), and the band(s) around freq
			// must carry the sine RMS energy within ±0.5 dB.
			bandIdx := -1
			var totalBandPow float64
			for bi := range snap.Bands {
				v := float64(snap.Bands[bi])
				totalBandPow += v * v
				if float64(snap.BandEdgesHz[bi]) <= freq && freq <= float64(snap.BandEdgesHz[bi+1]) {
					bandIdx = bi
				}
			}
			if bandIdx < 0 {
				t.Fatalf("no band spans %.1f Hz", freq)
			}
			wantBandRMS := tc.amp / math.Sqrt2
			localPow := float64(snap.Bands[bandIdx]) * float64(snap.Bands[bandIdx])
			if bandIdx > 0 {
				v := float64(snap.Bands[bandIdx-1])
				localPow += v * v
			}
			if bandIdx+1 < len(snap.Bands) {
				v := float64(snap.Bands[bandIdx+1])
				localPow += v * v
			}
			localRMS := math.Sqrt(localPow)
			if !(math.Abs(20*math.Log10(localRMS/wantBandRMS)) <= 0.5) {
				t.Fatalf("local band RMS around band %d = %.4f, want %.4f (±0.5 dB)", bandIdx, localRMS, wantBandRMS)
			}
			// Parseval conservation: sum of squared band energies must not exceed signal RMS^2.
			if !(totalBandPow <= wantBandRMS*wantBandRMS*1.08) {
				t.Fatalf("total band power %.5f exceeds Parseval RMS^2 %.5f (boundary bin double-counting)", totalBandPow, wantBandRMS*wantBandRMS)
			}
		})
	}
}

func TestAnalyzerTruePeakInterSample(t *testing.T) {
	// fs/4 sine shifted by pi/4: samples are +/-0.7071 (-3.01 dBFS), true analog peak is 1.0 (0 dBFS).
	const sr = 48000
	const frames = 2048
	pcm := make([]float32, frames)
	for f := range frames {
		pcm[f] = float32(math.Sin(2*math.Pi*0.25*float64(f) + math.Pi/4))
	}
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 512})
	feedBlocks(t, an.Process, pcm, 256, 1)
	snap := an.Snapshot()
	// Sample peak is -3.01 dBFS; 4x Lanczos-4 true peak must detect the inter-sample peak near 0 dBFS.
	if !(snap.TruePeakDB >= -0.5) || !(snap.TruePeakDB <= 0.5) {
		t.Fatalf("inter-sample TruePeakDB = %.2f dBFS, want ~0.0 dBFS (±0.5 dB)", snap.TruePeakDB)
	}
}

func TestAnalyzerOnsetDetection(t *testing.T) {
	const sr = 48000
	an := sound.NewAnalyzer(sound.AnalyzerOptions{
		SampleRate:      sr,
		Channels:        1,
		FFTSize:         1024,
		HopSize:         256,
		OnsetThreshold:  1.5,
		OnsetFloor:      0.05,
		OnsetCooldownMs: 50,
	})
	// Feed silence first: zero onsets.
	silence := make([]float32, 4096)
	feedBlocks(t, an.Process, silence, 256, 1)
	if c := an.Snapshot().OnsetCount; c != 0 {
		t.Fatalf("silence produced OnsetCount = %d, want 0", c)
	}

	// Inject a sharp tonal burst -> must trigger an onset.
	burst := genSineInterleaved32(sr, 1, 2048, 880, 0.8)
	sawOnset := false
	for off := 0; off < len(burst); off += 256 {
		an.Process(burst[off : off+256])
		if an.Snapshot().Onset {
			sawOnset = true
		}
	}
	if !sawOnset || an.Snapshot().OnsetCount == 0 {
		t.Fatalf("expected onset on burst, sawOnset=%v count=%d", sawOnset, an.Snapshot().OnsetCount)
	}
}

func TestAnalyzerZeroAllocAndRaceFree(t *testing.T) {
	const sr = 48000
	const ch = 2
	an := sound.NewAnalyzer(sound.AnalyzerOptions{
		SampleRate: sr,
		Channels:   ch,
		FFTSize:    1024,
		HopSize:    256,
		BandCount:  16,
	})
	block := genSineInterleaved32(sr, ch, 256, 440, 0.5)
	// Warm up.
	for range 8 {
		an.Process(block)
	}

	allocs := testing.AllocsPerRun(50, func() {
		an.Process(block)
	})
	if allocs != 0 {
		t.Fatalf("Analyzer.Process allocated %.1f times/op, want 0", allocs)
	}

	// Verify StatefulBusEffect instance inside SoftwareMixer also allocates 0.
	mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: ch})
	busAn := sound.NewAnalyzer(sound.AnalyzerOptions{FFTSize: 1024, BandCount: 16})
	mix.SetBusEffects("voice", sound.EffectChain{busAn})
	dst := make([]float32, len(block))
	for range 8 {
		clear(dst)
		mix.Mix(dst, block, "voice")
	}
	mixAllocs := testing.AllocsPerRun(50, func() {
		clear(dst)
		mix.Mix(dst, block, "voice")
	})
	if mixAllocs != 0 {
		t.Fatalf("SoftwareMixer.Mix with Analyzer allocated %.1f times/op, want 0", mixAllocs)
	}
	// Verify passthrough: Analyzer must not modify audio samples.
	for i := range block {
		if dst[i] != block[i] {
			t.Fatalf("Analyzer modified sample %d: got %v, want %v", i, dst[i], block[i])
		}
	}

	// Verify per-voice SoftwareVoice tap allocates 0.
	voiceAn := sound.NewAnalyzer(sound.AnalyzerOptions{FFTSize: 512})
	voice := mix.NewVoice()
	voice.SetAnalyzer(voiceAn)
	vBuf := make([]float32, len(block))
	for range 4 {
		copy(vBuf, block)
		voice.Process(vBuf)
	}
	voiceAllocs := testing.AllocsPerRun(50, func() {
		copy(vBuf, block)
		voice.Process(vBuf)
	})
	if voiceAllocs != 0 {
		t.Fatalf("SoftwareVoice.Process with Analyzer allocated %.1f times/op, want 0", voiceAllocs)
	}
	if voiceAn.Snapshot().Sequence == 0 {
		t.Fatal("voice Analyzer received no snapshots")
	}

	// Verify SnapshotInto allocates 0 after initial warm-up.
	var snap sound.AnalyzerSnapshot
	an.SnapshotInto(&snap)
	readAllocs := testing.AllocsPerRun(50, func() {
		an.SnapshotInto(&snap)
	})
	if readAllocs != 0 {
		t.Fatalf("Analyzer.SnapshotInto allocated %.1f times/op, want 0", readAllocs)
	}

	// Concurrent -race stress test: single audio writer + multiple engine/UI readers.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				an.Process(block)
			}
		}
	}()
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local sound.AnalyzerSnapshot
			for range 200 {
				an.SnapshotInto(&local)
				_ = an.Snapshot()
			}
		}()
	}
	time.Sleep(15 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func genVowelAA(sr, frames int, amp float64) []float64 {
	// Synthetic open vowel "aa": F1 ≈ 750 Hz + F2 ≈ 1150 Hz + soft fundamental 140 Hz.
	out := make([]float64, frames)
	for f := range frames {
		t := float64(f) / float64(sr)
		s := 0.25*math.Sin(2*math.Pi*140*t) +
			0.60*math.Sin(2*math.Pi*750*t) +
			0.45*math.Sin(2*math.Pi*1150*t)
		out[f] = amp * s
	}
	return out
}

func genSibilantSS(sr, frames int, amp float64) []float64 {
	// Synthetic alveolar sibilant "SS": dense high-frequency energy in 5200-8200 Hz.
	out := make([]float64, frames)
	freqs := [...]float64{5200, 5850, 6400, 7100, 7800, 8300}
	scale := amp / float64(len(freqs)) * 2.0
	for f := range frames {
		t := float64(f) / float64(sr)
		var s float64
		for i, hz := range freqs {
			s += math.Sin(2*math.Pi*hz*t + float64(i)*1.37)
		}
		out[f] = s * scale
	}
	return out
}

func TestVisemeClassificationLiveAndOffline(t *testing.T) {
	const sr = 48000
	const segFrames = sr / 2 // 0.5s each

	// Build composite clip: [0..0.5s] silence, [0.5..1.0s] vowel "aa", [1.0..1.5s] sibilant "SS", [1.5..2.0s] silence.
	pcm := make([]float64, segFrames*4)
	copy(pcm[segFrames:segFrames*2], genVowelAA(sr, segFrames, 0.5))
	copy(pcm[segFrames*2:segFrames*3], genSibilantSS(sr, segFrames, 0.5))

	// Offline deterministic precomputation.
	track1 := sound.AnalyzeVisemes(pcm, sr, 1, 60)
	track2 := sound.AnalyzeVisemes(pcm, sr, 1, 60)
	if len(track1.Frames) == 0 || len(track1.Frames) != len(track2.Frames) {
		t.Fatalf("unexpected frame count: %d vs %d", len(track1.Frames), len(track2.Frames))
	}
	for i := range track1.Frames {
		if track1.Frames[i] != track2.Frames[i] {
			t.Fatalf("AnalyzeVisemes not deterministic at frame %d", i)
		}
	}

	silSample := track1.Sample(250 * time.Millisecond)
	if silSample.Dominant != sound.VisemeSil || !(silSample.JawOpen <= 0.05) {
		t.Fatalf("silence sample = dominant %s jawOpen %.3f, want sil / ~0", silSample.Dominant, silSample.JawOpen)
	}

	aaSample := track1.Sample(750 * time.Millisecond)
	if aaSample.Dominant != sound.VisemeAA {
		t.Fatalf("vowel sample dominant = %s (aa=%.3f, oh=%.3f, E=%.3f), want aa", aaSample.Dominant, aaSample.Weight(sound.VisemeAA), aaSample.Weight(sound.VisemeOH), aaSample.Weight(sound.VisemeE))
	}
	if !(aaSample.JawOpen >= 0.45) {
		t.Fatalf("vowel sample JawOpen = %.3f, want >= 0.45", aaSample.JawOpen)
	}

	ssSample := track1.Sample(1250 * time.Millisecond)
	if ssSample.Dominant != sound.VisemeSS {
		t.Fatalf("sibilant sample dominant = %s (SS=%.3f, CH=%.3f, aa=%.3f), want SS", ssSample.Dominant, ssSample.Weight(sound.VisemeSS), ssSample.Weight(sound.VisemeCH), ssSample.Weight(sound.VisemeAA))
	}
	if !(ssSample.JawOpen < aaSample.JawOpen) {
		t.Fatalf("expected sibilant JawOpen (%.3f) < vowel JawOpen (%.3f)", ssSample.JawOpen, aaSample.JawOpen)
	}

	endSil := track1.Sample(1850 * time.Millisecond)
	if endSil.Dominant != sound.VisemeSil || !(endSil.JawOpen <= 0.05) {
		t.Fatalf("trailing silence dominant = %s jawOpen %.3f, want sil / ~0", endSil.Dominant, endSil.JawOpen)
	}

	// Verify WAV convenience helper produces identical track.
	wav, err := sound.EncodeWAV(pcm, sr, 1)
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	wavTrack, err := sound.AnalyzeWAVVisemes(wav, 60)
	if err != nil {
		t.Fatalf("AnalyzeWAVVisemes: %v", err)
	}
	if wavTrack.Sample(750*time.Millisecond).Dominant != sound.VisemeAA {
		t.Fatalf("WAV vowel dominant = %s, want aa", wavTrack.Sample(750*time.Millisecond).Dominant)
	}
	if wavTrack.Sample(1250*time.Millisecond).Dominant != sound.VisemeSS {
		t.Fatalf("WAV sibilant dominant = %s, want SS", wavTrack.Sample(1250*time.Millisecond).Dominant)
	}

	// Verify live Analyzer produces matching classifications.
	live := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 1024})
	toF32 := func(in []float64) []float32 {
		out := make([]float32, len(in))
		for i, v := range in {
			out[i] = float32(v)
		}
		return out
	}
	feedBlocks(t, live.Process, toF32(genVowelAA(sr, segFrames, 0.5)), 256, 1)
	vLive := live.Snapshot().Visemes
	if vLive.Dominant != sound.VisemeAA || !(vLive.JawOpen >= 0.45) {
		t.Fatalf("live vowel = dominant %s jawOpen %.3f, want aa / >= 0.45", vLive.Dominant, vLive.JawOpen)
	}

	feedBlocks(t, live.Process, toF32(genSibilantSS(sr, segFrames, 0.5)), 256, 1)
	sLive := live.Snapshot().Visemes
	if sLive.Dominant != sound.VisemeSS || !(sLive.JawOpen < vLive.JawOpen) {
		t.Fatalf("live sibilant = dominant %s jawOpen %.3f, want SS / < %.3f", sLive.Dominant, sLive.JawOpen, vLive.JawOpen)
	}

	feedBlocks(t, live.Process, make([]float32, segFrames), 256, 1)
	silLive := live.Snapshot().Visemes
	if silLive.Dominant != sound.VisemeSil || !(silLive.JawOpen <= 0.05) {
		t.Fatalf("live silence = dominant %s jawOpen %.3f, want sil / ~0", silLive.Dominant, silLive.JawOpen)
	}
}

func TestAnalyzerResetConcurrentAndAttached(t *testing.T) {
	const sr = 48000
	const ch = 2
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: ch, FFTSize: 512, HopSize: 128})
	loud := genSineInterleaved32(sr, ch, 1024, 1000, 0.8)
	feedBlocks(t, an.Process, loud, 128, ch)
	if before := an.Snapshot(); !(before.RMSDB >= -20) || before.Sequence == 0 {
		t.Fatalf("expected non-silent snapshot before Reset, got RMSDB=%.2f seq=%d", before.RMSDB, before.Sequence)
	}

	// Reset must immediately clear Snapshot() to silence before the next Process().
	an.Reset()
	var afterReset sound.AnalyzerSnapshot
	an.SnapshotInto(&afterReset)
	if afterReset.RMSDB != sound.MinMeterDB || afterReset.Sequence != 0 || afterReset.OnsetCount != 0 || afterReset.Visemes.Dominant != sound.VisemeSil {
		t.Fatalf("Snapshot after Reset = RMSDB %.2f seq=%d onsets=%d vis=%s, want silent zeroed state",
			afterReset.RMSDB, afterReset.Sequence, afterReset.OnsetCount, afterReset.Visemes.Dominant)
	}

	// Process across Reset must allocate 0 bytes/op.
	block := loud[:256]
	allocs := testing.AllocsPerRun(20, func() {
		an.Reset()
		an.Process(block)
	})
	if allocs != 0 {
		t.Fatalf("Analyzer Reset+Process allocated %.1f times/op, want 0", allocs)
	}

	// Reset on an Analyzer attached to a SoftwareMixer bus clears the attached instance without disconnecting it.
	mix := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sr, Channels: ch})
	busAn := sound.NewAnalyzer(sound.AnalyzerOptions{FFTSize: 512, HopSize: 128})
	mix.SetBusEffects("voice", sound.EffectChain{busAn})
	dst := make([]float32, 256)
	for range 8 {
		clear(dst)
		mix.Mix(dst, block, "voice")
	}
	if !(busAn.Snapshot().RMSDB >= -20) {
		t.Fatalf("bus analyzer did not measure signal: %.2f", busAn.Snapshot().RMSDB)
	}
	busAn.Reset()
	if s := busAn.Snapshot(); s.RMSDB != sound.MinMeterDB || s.Sequence != 0 {
		t.Fatalf("bus analyzer Snapshot after Reset = RMSDB %.2f seq=%d, want silence", s.RMSDB, s.Sequence)
	}
	clear(dst)
	mix.Mix(dst, block, "voice")
	if s := busAn.Snapshot(); s.Sequence == 0 || !(s.RMSDB > sound.MinMeterDB) {
		t.Fatalf("bus analyzer disconnected after Reset: seq=%d RMSDB=%.2f", s.Sequence, s.RMSDB)
	}

	// SoftwareVoice.Reset() must reset its attached Analyzer cleanly.
	voiceAn := sound.NewAnalyzer(sound.AnalyzerOptions{FFTSize: 512, HopSize: 128})
	voice := mix.NewVoice()
	voice.SetAnalyzer(voiceAn)
	vBuf := make([]float32, len(block))
	for range 8 {
		copy(vBuf, block)
		voice.Process(vBuf)
	}
	if !(voiceAn.Snapshot().RMSDB >= -20) {
		t.Fatalf("voice analyzer did not measure signal: %.2f", voiceAn.Snapshot().RMSDB)
	}
	voice.Reset()
	if s := voiceAn.Snapshot(); s.RMSDB != sound.MinMeterDB || s.Sequence != 0 {
		t.Fatalf("voice analyzer not reset by SoftwareVoice.Reset: RMSDB=%.2f seq=%d", s.RMSDB, s.Sequence)
	}

	// Concurrent -race stress with Process, Reset, Snapshot, and SnapshotInto.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				an.Process(block)
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			an.Reset()
			time.Sleep(200 * time.Microsecond)
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		var local sound.AnalyzerSnapshot
		for range 200 {
			an.SnapshotInto(&local)
			_ = an.Snapshot()
		}
	}()
	time.Sleep(20 * time.Millisecond)
	close(stop)
	wg.Wait()
}

func TestAnalyzerDefaultsSubHopClampingAndSmoothing(t *testing.T) {
	// Zero-value AnalyzerOptions must default OnsetFloor=0.05 and OnsetCooldownMs=50.
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: 48000, Channels: 1})
	// Tiny noise far below 0.05 flux must not trigger an onset.
	tiny := genSineInterleaved32(48000, 1, 2048, 1000, 1e-4)
	feedBlocks(t, an.Process, tiny, 256, 1)
	if c := an.Snapshot().OnsetCount; c != 0 {
		t.Fatalf("zero-value options triggered %d onsets on -80 dBFS signal (OnsetFloor default broken)", c)
	}

	// Sub-hop Process calls (64 frames with HopSize=256): Onset must persist until next FFT hop.
	subAn := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: 48000, Channels: 1, FFTSize: 1024, HopSize: 256})
	feedBlocks(t, subAn.Process, make([]float32, 2048), 64, 1)
	burst := genSineInterleaved32(48000, 1, 1024, 1000, 0.8)
	onsetAt := -1
	for i := 0; i < len(burst); i += 64 {
		subAn.Process(burst[i : i+64])
		if subAn.Snapshot().Onset {
			onsetAt = i
			break
		}
	}
	if onsetAt < 0 {
		t.Fatal("expected onset on burst with 64-frame sub-hop blocks")
	}
	// Next 64-frame call does NOT cross the 256-frame hop boundary -> Onset must still be true!
	subAn.Process(burst[onsetAt+64 : onsetAt+128])
	if !subAn.Snapshot().Onset {
		t.Fatal("sub-hop Process call wiped Snapshot().Onset before next FFT hop")
	}

	// FFTSize rounding/clamping and BandCount cap to FFTSize/2.
	for _, tc := range []struct {
		in, want int
	}{
		{0, 1024}, {100, 256}, {300, 256}, {700, 512}, {900, 1024}, {9999, 4096},
	} {
		a := sound.NewAnalyzer(sound.AnalyzerOptions{FFTSize: tc.in, BandCount: 9999})
		s := a.Snapshot()
		if s.FFTSize != tc.want {
			t.Fatalf("FFTSize(%d) = %d, want %d", tc.in, s.FFTSize, tc.want)
		}
		if len(s.Bands) != tc.want/2 {
			t.Fatalf("BandCount(9999) for FFTSize=%d got %d, want capped %d", tc.want, len(s.Bands), tc.want/2)
		}
	}

	// First-frame SpectrumSmoothing symmetry: Bands must initialize directly on first FFT frame.
	smAn := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: 48000, Channels: 1, FFTSize: 1024, HopSize: 1024, SpectrumSmoothing: 0.9})
	rawAn := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: 48000, Channels: 1, FFTSize: 1024, HopSize: 1024, SpectrumSmoothing: 0})
	tone := genSineInterleaved32(48000, 1, 1024, 984.375, 0.5)
	smAn.Process(tone)
	rawAn.Process(tone)
	sSm, sRaw := smAn.Snapshot(), rawAn.Snapshot()
	for i := range sRaw.Bands {
		if !(math.Abs(float64(sSm.Bands[i]-sRaw.Bands[i])) <= 1e-5) {
			t.Fatalf("first-frame smoothing asymmetry at band %d: smoothed=%v raw=%v", i, sSm.Bands[i], sRaw.Bands[i])
		}
	}
}

func TestAnalyzerMonoAndSixChannelLUFSAndZeroAlloc(t *testing.T) {
	const sr = 48000
	// 5.1 (6-channel) layout: L, R, C, LFE (weight 0), Ls (+1.5 dB), Rs (+1.5 dB).
	frames := sr // 1s (> 400ms momentary window)
	lfeOnly := make([]float32, frames*6)
	lsOnly := make([]float32, frames*6)
	lOnly := make([]float32, frames*6)
	for f := range frames {
		s := float32(0.5 * math.Sin(2*math.Pi*1000*float64(f)/float64(sr)))
		lOnly[f*6+0] = s
		lfeOnly[f*6+3] = s
		lsOnly[f*6+4] = s
	}

	anLFE := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 6, FFTSize: 512})
	feedBlocks(t, anLFE.Process, lfeOnly, 256, 6)
	if got := anLFE.Snapshot().MomentaryLUFS; got != sound.MinMeterDB {
		t.Fatalf("5.1 LFE-only MomentaryLUFS = %.2f, want MinMeterDB (%.2f)", got, sound.MinMeterDB)
	}

	anL := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 6, FFTSize: 512})
	anLs := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 6, FFTSize: 512})
	feedBlocks(t, anL.Process, lOnly, 256, 6)
	feedBlocks(t, anLs.Process, lsOnly, 256, 6)
	diff := float64(anLs.Snapshot().MomentaryLUFS - anL.Snapshot().MomentaryLUFS)
	if !(math.Abs(diff-1.5) <= 0.15) {
		t.Fatalf("5.1 surround Ls - L LUFS = %.2f dB, want +1.5 dB (±0.15)", diff)
	}

	// Zero-alloc check for both mono and 6-channel Process.
	anMono := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 512})
	monoBlk := genSineInterleaved32(sr, 1, 256, 1000, 0.5)
	anMono.Process(monoBlk)
	if a := testing.AllocsPerRun(30, func() { anMono.Process(monoBlk) }); a != 0 {
		t.Fatalf("mono Process allocated %.1f times/op, want 0", a)
	}
	sixBlk := lOnly[:256*6]
	if a := testing.AllocsPerRun(30, func() { anL.Process(sixBlk) }); a != 0 {
		t.Fatalf("6-ch Process allocated %.1f times/op, want 0", a)
	}
}

func TestAnalyzerNaNInfAndExtremePCMRecovery(t *testing.T) {
	const sr = 48000
	an := sound.NewAnalyzer(sound.AnalyzerOptions{SampleRate: sr, Channels: 1, FFTSize: 512, HopSize: 128})
	corrupt := make([]float32, 1024)
	for i := range corrupt {
		switch i % 4 {
		case 0:
			corrupt[i] = float32(math.NaN())
		case 1:
			corrupt[i] = float32(math.Inf(1))
		case 2:
			corrupt[i] = float32(math.Inf(-1))
		case 3:
			corrupt[i] = 1e30
		}
	}
	feedBlocks(t, an.Process, corrupt, 128, 1)
	sBad := an.Snapshot()
	if math.IsNaN(float64(sBad.RMSDB)) || math.IsNaN(float64(sBad.MomentaryLUFS)) || math.IsNaN(float64(sBad.Visemes.JawOpen)) {
		t.Fatalf("Analyzer produced NaN on corrupt PCM: %+v", sBad)
	}
	// Recover cleanly to normal vowel after corrupt block.
	vowel64 := genVowelAA(sr, sr/2, 0.5)
	vowel32 := make([]float32, len(vowel64))
	for i, v := range vowel64 {
		vowel32[i] = float32(v)
	}
	feedBlocks(t, an.Process, vowel32, 256, 1)
	sRec := an.Snapshot()
	if sRec.Visemes.Dominant != sound.VisemeAA || !(sRec.Visemes.JawOpen >= 0.45) {
		t.Fatalf("Analyzer failed to recover after corrupt PCM: dominant=%s jaw=%.3f", sRec.Visemes.Dominant, sRec.Visemes.JawOpen)
	}

	// AnalyzeVisemes edge cases: bad fps, extreme fps, empty PCM, extreme finite samples.
	if tr := sound.AnalyzeVisemes(nil, sr, 1, 60); len(tr.Frames) != 0 {
		t.Fatalf("empty PCM produced %d frames, want 0", len(tr.Frames))
	}
	if tr := sound.AnalyzeVisemes(vowel64, 0, 1, 60); len(tr.Frames) != 0 {
		t.Fatalf("zero sampleRate produced %d frames, want 0", len(tr.Frames))
	}
	for _, badFPS := range []float64{0, -10, math.NaN(), math.Inf(1), 1e12, 1e-12} {
		tr := sound.AnalyzeVisemes(vowel64[:sr/10], sr, 1, badFPS)
		if len(tr.Frames) == 0 || len(tr.Frames) > 200 {
			t.Fatalf("AnalyzeVisemes(fps=%v) produced %d frames (want bounded non-empty)", badFPS, len(tr.Frames))
		}
		w := tr.Sample(50 * time.Millisecond)
		if math.IsNaN(float64(w.JawOpen)) || math.IsNaN(float64(w.Envelope)) {
			t.Fatalf("AnalyzeVisemes(fps=%v) produced NaN weights: %+v", badFPS, w)
		}
	}
	extreme := make([]float64, 2048)
	for i := range extreme {
		extreme[i] = 1e200
	}
	trExt := sound.AnalyzeVisemes(extreme, sr, 1, 60)
	if len(trExt.Frames) == 0 || math.IsNaN(float64(trExt.Frames[0].Weights.JawOpen)) {
		t.Fatalf("AnalyzeVisemes failed on extreme finite PCM: %+v", trExt)
	}

	// LerpVisemeWeights with NaN must return a cleanly without NaN.
	a := sound.SilenceVisemeWeights()
	b := sRec.Visemes
	gotNaN := sound.LerpVisemeWeights(a, b, float32(math.NaN()))
	if gotNaN != a {
		t.Fatalf("LerpVisemeWeights(NaN) = %+v, want a (%+v)", gotNaN, a)
	}
}

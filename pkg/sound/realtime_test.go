package sound_test

import (
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakePCMOutput struct {
	cfg         audio.OutputConfig
	started     atomic.Bool
	closed      atomic.Bool
	startCount  atomic.Int32
	pauseCount  atomic.Int32
	closeCount  atomic.Int32
	startErr    error
	lastRenderN int
}

func (f *fakePCMOutput) Start() error {
	f.startCount.Add(1)
	if f.startErr != nil {
		return f.startErr
	}
	f.started.Store(true)
	return nil
}

func (f *fakePCMOutput) Pause() {
	f.pauseCount.Add(1)
	f.started.Store(false)
}

func (f *fakePCMOutput) Close() {
	f.closeCount.Add(1)
	f.started.Store(false)
	f.closed.Store(true)
}

func (f *fakePCMOutput) render(buf []float32) int {
	n := f.cfg.Render(buf)
	f.lastRenderN = n
	return n
}

func makeSinePCM(freqHz float64, amp float64, frames, sampleRate, channels int) sound.PCM {
	samples := make([]float64, frames*channels)
	for f := range frames {
		v := amp * math.Sin(2*math.Pi*freqHz*float64(f)/float64(sampleRate))
		for c := range channels {
			samples[f*channels+c] = v
		}
	}
	return sound.PCM{Samples: samples, SampleRate: sampleRate, Channels: channels}
}

func makeStereoChannelPCM(leftAmp, rightAmp float64, frames, sampleRate int) sound.PCM {
	samples := make([]float64, frames*2)
	for f := range frames {
		s := math.Sin(2 * math.Pi * 440 * float64(f) / float64(sampleRate))
		samples[f*2] = leftAmp * s
		samples[f*2+1] = rightAmp * s
	}
	return sound.PCM{Samples: samples, SampleRate: sampleRate, Channels: 2}
}

func makeImpulsePCM(amp float64, frames, sampleRate, channels int) sound.PCM {
	samples := make([]float64, frames*channels)
	for c := range channels {
		samples[c] = amp
	}
	return sound.PCM{Samples: samples, SampleRate: sampleRate, Channels: channels}
}

func mustEncodeWAV(t *testing.T, pcm sound.PCM) []byte {
	t.Helper()
	b, err := pcm.EncodeWAV()
	if err != nil {
		t.Fatalf("EncodeWAV: %v", err)
	}
	return b
}

func startRealtimeMixer(t *testing.T, opts sound.SoftwareOutputOptions, extraOpts ...nsgotest.Option) (*nsgotest.App, *sound.Mixer, *fakePCMOutput) {
	t.Helper()
	var mixer *sound.Mixer
	var fakeOut *fakePCMOutput
	var openErr error
	opts.OpenOutput = func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
		fakeOut = &fakePCMOutput{cfg: cfg}
		return fakeOut, nil
	}
	allOpts := append([]nsgotest.Option{nsgotest.Environment(playsAudio)}, extraOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer, openErr = sound.NewRealtimeMixer(cx, "rt_sound", opts)
		return core.View{}
	}, allOpts...)
	if openErr != nil {
		t.Fatalf("NewRealtimeMixer: %v", openErr)
	}
	if mixer == nil || fakeOut == nil {
		t.Fatal("realtime mixer or output was nil")
	}
	return app, mixer, fakeOut
}

func renderBlocks(out *fakePCMOutput, blocks, blockFrames, channels int) []float32 {
	total := make([]float32, 0, blocks*blockFrames*channels)
	buf := make([]float32, blockFrames*channels)
	for range blocks {
		clear(buf)
		out.render(buf)
		total = append(total, buf...)
	}
	return total
}

func TestRealtimeMixerLiveSetGroupEffectsWithoutRebaking(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	wav := mustEncodeWAV(t, makeSinePCM(6000, 0.8, 4096, sr, 1))
	var fx *sound.Effect
	var loadErr error
	mixer.LoadEffect(audio.Source{Data: wav}, "sfx", 4, func(e *sound.Effect, err error) {
		fx, loadErr = e, err
	})
	if loadErr != nil || fx == nil {
		t.Fatalf("LoadEffect WAV: fx=%v err=%v", fx, loadErr)
	}

	if !fx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("fx.Play did not start")
	}

	// Phase 1: dry 6 kHz sine plays at full level.
	dry := renderBlocks(out, 8, 256, 2)
	dryRMS := rmsFloat32(dry[len(dry)/4:])
	if !(dryRMS > 0.45) {
		t.Fatalf("dry 6 kHz RMS = %v, want > 0.45", dryRMS)
	}

	// Phase 2: apply LowPass(500 Hz) mid-playback without restarting or re-baking WAV.
	mixer.SetGroupEffects("sfx", sound.LowPass(500, 0.707))
	filtered := renderBlocks(out, 12, 256, 2)
	filteredRMS := rmsFloat32(filtered[len(filtered)/2:])
	if !(filteredRMS < dryRMS*0.15) {
		t.Fatalf("mid-playback LowPass(500) 6 kHz RMS = %v, want < %v", filteredRMS, dryRMS*0.15)
	}

	// Phase 3: swap to LookaheadLimiter(-12 dBFS) mid-playback -> ceiling strictly honored.
	mixer.SetGroupEffects("sfx", sound.LookaheadLimiter(-12, 50))
	limited := renderBlocks(out, 12, 256, 2)
	ceiling := math.Pow(10, -12.0/20)
	if p := peakFloat32(limited[len(limited)/2:]); !(p <= ceiling*1.03) {
		t.Fatalf("mid-playback LookaheadLimiter(-12) peak = %v, exceeds ceiling %v", p, ceiling)
	}

	// Phase 4: clear group effects mid-playback -> returns to full dry RMS.
	mixer.SetGroupEffects("sfx")
	restored := renderBlocks(out, 8, 256, 2)
	restoredRMS := rmsFloat32(restored[len(restored)/4:])
	if !(restoredRMS > dryRMS*0.9) {
		t.Fatalf("cleared effects RMS = %v, want near dry RMS %v", restoredRMS, dryRMS)
	}
}

func TestRealtimeMixerLiveSidechainCompressorMusicAndDialogue(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	musicWAV := mustEncodeWAV(t, makeSinePCM(220, 0.5, 4096, sr, 2))
	dialoguePCM := makeSinePCM(660, 0.9, 4096, sr, 2)

	music := mixer.Music("music")
	music.Loop = true
	dialogueFX := mixer.PCMEffect(dialoguePCM, "dialogue", 4)

	mixer.SetGroupEffects("music", sound.SidechainCompressor(-24, 8, 5, 40, "dialogue"))
	music.Play(audio.Source{Data: musicWAV}, 0)

	// Phase 1: dialogue silent -> music plays at baseline level.
	baseBuf := renderBlocks(out, 10, 256, 2)
	baselineRMS := rmsFloat32(baseBuf[len(baseBuf)/2:])
	if !(baselineRMS > 0.3) {
		t.Fatalf("baseline music RMS = %v, want > 0.3", baselineRMS)
	}

	// Phase 2: dialogue plays -> music sidechain ducks strongly.
	// Measure music's contribution by subtracting the known dry dialogue signal,
	// or compare total energy vs a muted-dialogue comparison using a separate check.
	// Even cleaner: play dialogue at gain=0.9 and subtract exact dry dialogue from mixed output?
	// Instead, set a 0.9 key signal on dialogue and check that music ducks by silencing dialogue
	// right after and inspecting the immediate release window (where dialogue is 0 and compressor
	// gain reduction is still deep!).
	if !dialogueFX.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("dialogueFX.Play did not start")
	}
	// Run 20 blocks (~106 ms) so sidechain envelope attacks fully.
	renderBlocks(out, 20, 256, 2)

	// Stop dialogue and immediately capture first block (compressor is still ducked before 40 ms release recovers!).
	dialogueFX.Stop()
	earlyAfterStop := renderBlocks(out, 1, 256, 2)
	duckedRMS := rmsFloat32(earlyAfterStop)
	if !(duckedRMS < baselineRMS*0.55) {
		t.Fatalf("music was not ducked by live SidechainCompressor: baseline=%v ducked=%v", baselineRMS, duckedRMS)
	}

	// Phase 3: render ~300 ms with dialogue silent -> music recovers back to baseline.
	recovered := renderBlocks(out, 60, 256, 2)
	recoveredRMS := rmsFloat32(recovered[len(recovered)*3/4:])
	if !(recoveredRMS > baselineRMS*0.9) {
		t.Fatalf("music did not recover after dialogue stopped: baseline=%v recovered=%v", baselineRMS, recoveredRMS)
	}
}

func TestRealtimeMixerLivePlayback3DCutoffPanAndDoppler(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      100,
	}
	mixer.SetListener3D(l)

	// 1. Live distance low-pass cutoff modulation on a 6 kHz tone.
	hiFX := mixer.PCMEffect(makeSinePCM(6000, 0.8, 4096, sr, 1), "sfx", 4)
	pb := hiFX.Play3D(sound.V3(0, 0, -2), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		FarCutoffHz: 500,
	})
	if !pb.Playing() {
		t.Fatal("Play3D did not start")
	}
	nearBuf := renderBlocks(out, 10, 256, 2)
	nearRMS := rmsFloat32(nearBuf[len(nearBuf)/2:])

	// Move source to distance 80 (still audible gain ~0.20, cutoff ~760 Hz -> 6 kHz strongly filtered beyond gain!).
	pb.SetPosition(sound.V3(0, 0, -80))
	if !(pb.CutoffHz() > 500 && pb.CutoffHz() < 1200) {
		t.Fatalf("far CutoffHz = %v, want in (500, 1200)", pb.CutoffHz())
	}
	farHiBuf := renderBlocks(out, 12, 256, 2)
	farHiRMS := rmsFloat32(farHiBuf[len(farHiBuf)/2:])
	expectedGainOnlyRMS := nearRMS * float64(pb.Gain())
	// With distance low-pass active, 6 kHz must be much quieter than gain attenuation alone.
	if !(farHiRMS < expectedGainOnlyRMS*0.25) {
		t.Fatalf("far 6 kHz RMS = %v not filtered below gain-only %v (cutoff=%v Hz)", farHiRMS, expectedGainOnlyRMS, pb.CutoffHz())
	}
	pb.Stop()

	// Compare with a 150 Hz low tone at the same distance: passes low-pass nearly unattenuated relative to gain.
	loFX := mixer.PCMEffect(makeSinePCM(150, 0.8, 4096, sr, 1), "sfx", 4)
	pbLo := loFX.Play3D(sound.V3(0, 0, -80), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		FarCutoffHz: 500,
	})
	farLoBuf := renderBlocks(out, 16, 256, 2)
	farLoRMS := rmsFloat32(farLoBuf[len(farLoBuf)/2:])
	if !(farLoRMS > expectedGainOnlyRMS*0.75) {
		t.Fatalf("far 150 Hz RMS = %v was overly attenuated vs gain-only %v", farLoRMS, expectedGainOnlyRMS)
	}
	pbLo.Stop()

	// 2. Live stereo pan (left vs right channel energy) and fractional-rate Doppler + sample-rate conversion (24 kHz -> 48 kHz).
	tone24k := mixer.PCMEffect(makeSinePCM(440, 0.8, 4096, 24000, 1), "sfx", 4)
	pbDop := tone24k.Play3D(sound.V3(10, 0, 0), audio.Voice{Loop: true, Volume: 1}, sound.Spatial3DOptions{
		Doppler:  true,
		Velocity: sound.V3(-120, 0, 0), // approaching -> pitch > 440 Hz
	})
	if !pbDop.Playing() {
		t.Fatal("Doppler Play3D did not start")
	}
	approachStereo := renderBlocks(out, 32, 256, 2)
	// Source at +X is panned full right: right channel loud, left channel silent.
	leftCh := make([]float32, len(approachStereo)/2)
	rightCh := make([]float32, len(approachStereo)/2)
	for i := range leftCh {
		leftCh[i] = approachStereo[i*2]
		rightCh[i] = approachStereo[i*2+1]
	}
	if !(rmsFloat32(leftCh) <= 1e-4) || !(rmsFloat32(rightCh) >= 0.3) {
		t.Fatalf("full-right pan energy unexpected: left=%v right=%v", rmsFloat32(leftCh), rmsFloat32(rightCh))
	}
	approachHz := zeroCrossingHz32(rightCh, sr)
	wantApproachHz := 440.0 * float64(pbDop.Rate())
	if !(math.Abs(approachHz-wantApproachHz) <= 25) {
		t.Fatalf("approaching Doppler pitch = %.1f Hz, want ~%.1f Hz (rate=%v)", approachHz, wantApproachHz, pbDop.Rate())
	}

	// Reverse velocity to receding -> pitch drops below 440 Hz!
	pbDop.SetVelocity(sound.V3(120, 0, 0))
	recedeStereo := renderBlocks(out, 32, 256, 2)
	for i := range rightCh {
		rightCh[i] = recedeStereo[i*2+1]
	}
	recedeHz := zeroCrossingHz32(rightCh, sr)
	wantRecedeHz := 440.0 * float64(pbDop.Rate())
	if !(math.Abs(recedeHz-wantRecedeHz) <= 25) || !(recedeHz < 400) {
		t.Fatalf("receding Doppler pitch = %.1f Hz, want ~%.1f Hz (< 400)", recedeHz, wantRecedeHz)
	}
	pbDop.Stop()
}

func TestRealtimeMixerZoneRouterReverbSendAndPureReverbZone(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	mixer.SetGroupEffects("reverb", sound.Reverb(0.8, 0.3, 1.0))
	caveFX := mixer.PCMEffect(makeImpulsePCM(1.0, 64, sr, 2), "cave", 4)

	mixer.SetZones("outdoor", sound.Zone{
		Name:       "cave",
		Shape:      sound.BoxZone{Min: sound.V3(10, -5, -5), Max: sound.V3(30, 5, 5)},
		Bus:        "cave",
		ReverbSend: 0.85,
		Fade:       200 * time.Millisecond,
	})

	// Enter cave completely.
	mixer.StepZones3D(sound.V3(15, 0, 0), 200*time.Millisecond)
	if !near(mixer.BusSend("cave", "reverb"), 0.85) {
		t.Fatalf("BusSend(cave, reverb) = %v, want 0.85", mixer.BusSend("cave", "reverb"))
	}

	if !caveFX.Play(audio.Voice{Volume: 1}) {
		t.Fatal("caveFX.Play did not start")
	}
	// Render impulse block + subsequent silent blocks -> audible reverb tail must ring out!
	renderBlocks(out, 2, 256, 2)
	tail := renderBlocks(out, 12, 256, 2)
	if !(rmsFloat32(tail) >= 1e-3) {
		t.Fatalf("expected audible live reverb tail in cave zone, got RMS=%v", rmsFloat32(tail))
	}

	// Exit cave -> reverb send drops to 0.
	mixer.StepZones3D(sound.V3(-10, 0, 0), 200*time.Millisecond)
	if mixer.BusSend("cave", "reverb") != 0 {
		t.Fatalf("BusSend(cave, reverb) after exit = %v, want 0", mixer.BusSend("cave", "reverb"))
	}

	// Pure reverb-only zone (no named zone bus) modulates any active bus (e.g. "sfx") automatically.
	_, mixer2, out2 := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	mixer2.SetGroupEffects("reverb", sound.Reverb(0.8, 0.3, 1.0))
	sfxFX := mixer2.PCMEffect(makeImpulsePCM(1.0, 64, sr, 2), "sfx", 4)
	mixer2.SetZones("", sound.Zone{
		Name:       "hall",
		Shape:      sound.SphereZone{Center: sound.V3(0, 0, 0), Radius: 10},
		ReverbSend: 0.9,
	})
	mixer2.StepZones3D(sound.V3(0, 0, 0), 0)
	if !sfxFX.Play(audio.Voice{Volume: 1}) {
		t.Fatal("sfxFX.Play did not start")
	}
	renderBlocks(out2, 2, 256, 2)
	tail2 := renderBlocks(out2, 12, 256, 2)
	if !(rmsFloat32(tail2) >= 1e-3) {
		t.Fatalf("expected audible live reverb tail in reverb-only zone, got RMS=%v", rmsFloat32(tail2))
	}
}

func TestRealtimeMixerSixtyFourPlusSimultaneousVoices(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
		MaxVoices:  80,
	})

	// Constant DC +0.01 PCM so summing N voices produces exact N * 0.01 output.
	const voiceAmp = 0.01
	const voiceCount = 72
	dcSamples := make([]float64, 512*2)
	for i := range dcSamples {
		dcSamples[i] = voiceAmp
	}
	fx := mixer.PCMEffect(sound.PCM{Samples: dcSamples, SampleRate: sr, Channels: 2}, "crowd", 0)

	for i := range voiceCount {
		if !fx.Play(audio.Voice{Loop: true, Volume: 1}) {
			t.Fatalf("voice %d refused", i)
		}
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != voiceCount {
		t.Fatalf("ActiveVoices = %d, want %d (> 32 platformMaxVoices)", snap.ActiveVoices, voiceCount)
	}

	buf := make([]float32, 256*2)
	if n := out.render(buf); n != 256 {
		t.Fatalf("Render returned %d frames, want 256", n)
	}
	want := float32(voiceCount) * voiceAmp
	if !near(buf[100], want) {
		t.Fatalf("summed 72-voice sample = %v, want %v", buf[100], want)
	}
	if snap := mixer.DebugSnapshot(); snap.ActiveVoices != voiceCount {
		t.Fatalf("ActiveVoices after Render = %d, want %d", snap.ActiveVoices, voiceCount)
	}

	// Default SoftwareOutputOptions lifts MaxVoices to DefaultSoftwareMaxVoices (64).
	_, defaultMixer, _ := startRealtimeMixer(t, sound.SoftwareOutputOptions{})
	if defaultMixer.MaxVoices() < sound.DefaultSoftwareMaxVoices {
		t.Fatalf("default realtime MaxVoices = %d, want >= %d", defaultMixer.MaxVoices(), sound.DefaultSoftwareMaxVoices)
	}
}

func TestRealtimeMixerLifecyclePauseSuspendInterruptMonoAndDecodeHook(t *testing.T) {
	const sr = 48000
	var interrupts []error
	decodedCustom := 0

	app, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
		OnInterrupt: func(err error) {
			interrupts = append(interrupts, err)
		},
		DecodeSource: func(src audio.Source) (sound.PCM, error) {
			if src.URI == "asset:custom/synth.ogg" {
				decodedCustom++
				return makeStereoChannelPCM(0.8, 0.0, 2048, sr), nil
			}
			return sound.PCM{}, audio.NotSupported
		},
	})

	if !mixer.SoftwareOutputEnabled() || !out.started.Load() {
		t.Fatalf("expected software output enabled and started: enabled=%v started=%v", mixer.SoftwareOutputEnabled(), out.started.Load())
	}

	// Custom DecodeSource loads a compressed URI directly into live software DSP!
	var sfx *sound.Effect
	mixer.LoadEffect(audio.Source{URI: "asset:custom/synth.ogg"}, "sfx", 4, func(e *sound.Effect, err error) {
		if err != nil {
			t.Errorf("LoadEffect custom: %v", err)
		}
		sfx = e
	})
	if sfx == nil || decodedCustom != 1 {
		t.Fatalf("DecodeSource did not decode custom URI: sfx=%v count=%d", sfx, decodedCustom)
	}
	uiFX := mixer.PCMEffect(makeSinePCM(880, 0.5, 2048, sr, 2), "ui", 4)
	mixer.SetPauseExempt("ui", true)

	if !sfx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("sfx.Play did not start")
	}

	// Stereo source has left-only signal when mono is off.
	buf := renderBlocks(out, 2, 256, 2)
	var lRMS, rRMS float64
	for i := 0; i < len(buf); i += 2 {
		lRMS += float64(buf[i]) * float64(buf[i])
		rRMS += float64(buf[i+1]) * float64(buf[i+1])
	}
	if !(lRMS > 1 && rRMS < 1e-6) {
		t.Fatalf("stereo L-only check failed: lEnergy=%v rEnergy=%v", lRMS, rRMS)
	}

	// SetMono(true) collapses stereo output down to equal L and R channels.
	mixer.SetMono(true)
	monoBuf := renderBlocks(out, 2, 256, 2)
	for i := 0; i < len(monoBuf); i += 2 {
		if !(math.Abs(float64(monoBuf[i]-monoBuf[i+1])) <= 1e-6) {
			t.Fatalf("mono frame %d L=%v != R=%v", i/2, monoBuf[i], monoBuf[i+1])
		}
	}
	if !(rmsFloat32(monoBuf) >= 0.1) {
		t.Fatalf("mono output unexpectedly silent: rms=%v", rmsFloat32(monoBuf))
	}
	mixer.SetMono(false)

	// SetPaused(true) silences gameplay "sfx" while keeping pause-exempt "ui" audible!
	mixer.SetPaused(true)
	if !out.started.Load() {
		t.Fatal("SetPaused should keep output running for pause-exempt groups")
	}
	pausedBuf := renderBlocks(out, 2, 256, 2)
	// First ~2 ms smoothly ramps to zero (no pause click); subsequent block must be completely silent.
	if !(peakFloat32(pausedBuf[len(pausedBuf)/2:]) <= 1e-6) {
		t.Fatalf("gameplay sfx was not silenced during SetPaused(true): peak=%v", peakFloat32(pausedBuf[len(pausedBuf)/2:]))
	}
	if !uiFX.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("pause-exempt ui effect did not play while paused")
	}
	uiBuf := renderBlocks(out, 2, 256, 2)
	if !(rmsFloat32(uiBuf) >= 0.2) {
		t.Fatalf("pause-exempt ui effect was silent while paused: rms=%v", rmsFloat32(uiBuf))
	}
	uiFX.Stop()
	mixer.SetPaused(false)

	// Background lifecycle pauses output and silences Render; foreground resumes cleanly.
	app.SetEnvironment(background)
	app.Settle()
	if out.started.Load() {
		t.Fatal("output did not pause in LifecycleBackground")
	}
	bgBuf := renderBlocks(out, 2, 256, 2)
	if peakFloat32(bgBuf) != 0 {
		t.Fatalf("Render produced non-zero output while backgrounded: peak=%v", peakFloat32(bgBuf))
	}
	app.SetEnvironment(playsAudio)
	app.Settle()
	if !out.started.Load() {
		t.Fatal("output did not resume on LifecycleActive")
	}
	fgBuf := renderBlocks(out, 2, 256, 2)
	if !(rmsFloat32(fgBuf) >= 0.2) {
		t.Fatalf("audio did not resume after foregrounding: rms=%v", rmsFloat32(fgBuf))
	}

	// Suspend pauses output until all holds resume.
	resume := mixer.Suspend()
	if out.started.Load() {
		t.Fatal("output did not pause on Suspend")
	}
	resume()
	if !out.started.Load() {
		t.Fatal("output did not resume after Suspend release")
	}

	// OnInterrupt pauses output, forwards error, and InterruptionEnded(ShouldResume) resumes cleanly.
	wantErr := errors.New("route lost")
	out.cfg.OnInterrupt(wantErr)
	if out.started.Load() {
		t.Fatal("output did not pause on OnInterrupt")
	}
	if len(interrupts) != 1 || !errors.Is(interrupts[0], wantErr) {
		t.Fatalf("interrupts = %v, want [%v]", interrupts, wantErr)
	}
	if peakFloat32(renderBlocks(out, 1, 256, 2)) != 0 {
		t.Fatal("Render was not silent while interrupted")
	}
	app.InterruptAudio(core.AudioInterruption{Kind: core.AudioInterruptionEnded, ShouldResume: true})
	if !out.started.Load() {
		t.Fatal("output did not resume on InterruptionEnded(ShouldResume=true)")
	}
	if !(rmsFloat32(renderBlocks(out, 2, 256, 2)) >= 0.2) {
		t.Fatal("audio did not resume after InterruptionEnded")
	}

	// Verify headless audio.NewOutput path returns audio.ErrUnsupported when OpenOutput is nil.
	var headlessErr error
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		_, headlessErr = sound.NewRealtimeMixer(cx, "headless_default", sound.SoftwareOutputOptions{})
		return core.View{}
	}, nsgotest.Environment(playsAudio))
	if !errors.Is(headlessErr, audio.ErrUnsupported) {
		t.Fatalf("headless NewRealtimeMixer without OpenOutput = %v, want audio.ErrUnsupported", headlessErr)
	}
}

func TestRealtimeMixerRenderZeroAllocsAndRaceSafety(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate:  sr,
		Channels:    2,
		MaxVoices:   96,
		BlockFrames: 256,
	})

	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      100,
	}
	mixer.SetListener3D(l)
	mixer.SetGroupEffects("reverb", sound.Reverb(0.7, 0.3, 1.0))
	mixer.SetGroupEffects("music",
		sound.SidechainCompressor(-20, 4, 5, 60, "sfx"),
		sound.LookaheadLimiter(-1, 50),
	)
	mixer.SetGroupEffects("sfx", sound.EQ(
		sound.EQBand{Hz: 250, GainDB: 3, Kind: sound.EQBandLowShelf},
		sound.EQBand{Hz: 4000, GainDB: -2, Q: 1.0},
	))
	mixer.SetBusSend("sfx", "reverb", 0.5)

	sfxFX := mixer.PCMEffect(makeSinePCM(880, 0.5, 2048, sr, 1), "sfx", 0)
	musicFX := mixer.PCMEffect(makeSinePCM(220, 0.4, 2048, sr, 2), "music", 0)

	pb3d := sfxFX.Play3D(sound.V3(15, 0, -20), audio.Voice{Loop: true, Volume: 0.8}, sound.Spatial3DOptions{
		Doppler:     true,
		Velocity:    sound.V3(-30, 0, 0),
		FarCutoffHz: 800,
	})
	musicFX.Play(audio.Voice{Loop: true, Volume: 0.7})

	// 1. Concurrent -race stress: audio thread renders continuously while engine goroutine
	//    hammers Play3D, SetPosition, SetGroupEffects, and SetBusSend.
	done := make(chan struct{})
	var renderCalls atomic.Int64
	renderDone := make(chan struct{})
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

	for i := range 200 {
		x := float32((i%40)-20) * 1.5
		pb3d.SetPosition(sound.V3(x, 0, -15))
		pb3d.SetVelocity(sound.V3(float32((i%10)-5)*10, 0, 0))
		if i%5 == 0 {
			tmp := sfxFX.Play3D(sound.V3(x, 1, -10), audio.Voice{Volume: 0.2}, sound.Spatial3DOptions{FarCutoffHz: 1000})
			if i%10 == 0 {
				tmp.Stop()
			}
		}
		if i%10 == 0 {
			mixer.SetBusSend("sfx", "reverb", float32(i%100)/100.0)
		}
		if i%25 == 0 {
			cutoff := 600.0 + float64((i%5)*400)
			mixer.SetGroupEffects("sfx", sound.LowPass(cutoff, 0.707))
		}
	}
	// Ensure the render goroutine ran alongside the engine updates.
	for renderCalls.Load() < 5 {
		time.Sleep(time.Millisecond)
	}
	close(done)
	<-renderDone

	// 2. Zero-allocation check on Render (works cleanly under -race as well).
	buf := make([]float32, 512*2) // > BlockFrames (256) to exercise multi-sub-block rendering too.
	out.render(buf)               // warmup any swapped effects
	allocs := testing.AllocsPerRun(100, func() {
		if n := out.render(buf); n != 512 {
			t.Fatalf("Render returned %d, want 512", n)
		}
	})
	if allocs != 0 {
		t.Fatalf("audio Render callback allocated %v times/run, want 0", allocs)
	}

	// 3. Apply a fresh batch of engine updates (Play3D, SetPosition, SetGroupEffects, SetBusSend)
	//    and verify Render drains commands and atomic snapshots with zero heap allocations.
	pb3d.SetPosition(sound.V3(-12, 0, -25))
	mixer.SetBusSend("sfx", "reverb", 0.75)
	mixer.SetGroupEffects("sfx", sound.LowPass(1200, 0.707))
	tmp := sfxFX.Play3D(sound.V3(4, 0, -8), audio.Voice{Volume: 0.4}, sound.Spatial3DOptions{FarCutoffHz: 900})
	defer tmp.Stop()
	allocsDrain := testing.AllocsPerRun(100, func() {
		if n := out.render(buf); n != 512 {
			t.Fatalf("Render returned %d, want 512", n)
		}
	})
	if allocsDrain != 0 {
		t.Fatalf("audio Render callback after engine mutations allocated %v times/run, want 0", allocsDrain)
	}
}

func TestPlaySectionsSingleSectionAppliesBusDSPOnce(t *testing.T) {
	const sr = 48000
	rawPCM := makeSinePCM(440, 0.8, 2048, sr, 2)
	rawWAV := mustEncodeWAV(t, rawPCM)

	// 1. Hardware mixer path: PlaySections with only loop or only intro must bake Gain(0.5) ONCE (peak ~0.4, not 0.2).
	var hwMixer *sound.Mixer
	var hwMusic *sound.Music
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		hwMixer = sound.NewMixer(cx, "hw_sections_dsp")
		hwMixer.SetGroupEffects("music", sound.Gain(0.5))
		hwMusic = hwMixer.Music("music")
		return core.View{}
	}, nsgotest.Environment(playsAudio), func(a *nsgotest.App) {
		bakedOnce, err := sound.ProcessWAV(rawWAV, sound.Gain(0.5))
		if err != nil {
			t.Errorf("ProcessWAV: %v", err)
			return
		}
		a.AudioDurations = map[string]time.Duration{string(bakedOnce): time.Second}
	})

	hwMusic.PlaySections(audio.Source{}, audio.Source{Data: rawWAV}, 0)
	app.Settle()
	if len(app.Players) != 1 {
		t.Fatalf("hardware single-loop PlaySections players = %d, want 1", len(app.Players))
	}
	gotSamples, _, _, err := sound.DecodeWAV(app.Players[0].Source.Data)
	if err != nil {
		t.Fatalf("DecodeWAV baked player source: %v", err)
	}
	if p := peak(gotSamples); !(math.Abs(p-0.4) <= 0.02) {
		t.Fatalf("hardware PlaySections single-loop peak = %v, want ~0.4 (single Gain(0.5), not double-baked 0.2)", p)
	}

	// 2. Realtime software mixer path: PlaySections with only loop or only intro must apply Gain(0.5) ONCE live (~0.4, not 0.2).
	_, rtMixer, rtOut := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})
	rtMixer.SetGroupEffects("music", sound.Gain(0.5))
	rtMusic := rtMixer.Music("music")
	rtMusic.PlaySections(audio.Source{}, audio.Source{Data: rawWAV}, 0)
	rendered := renderBlocks(rtOut, 4, 256, 2)
	if p := peakFloat32(rendered); !(math.Abs(p-0.4) <= 0.02) {
		t.Fatalf("realtime PlaySections single-loop peak = %v, want ~0.4 (single live Gain(0.5), not double-processed 0.2)", p)
	}
	rtMusic.PlaySections(audio.Source{Data: rawWAV}, audio.Source{}, 0)
	renderedIntro := renderBlocks(rtOut, 4, 256, 2)
	if p := peakFloat32(renderedIntro); !(math.Abs(p-0.4) <= 0.02) {
		t.Fatalf("realtime PlaySections single-intro peak = %v, want ~0.4", p)
	}
}

func TestRealtimeMusicPlayLoopedRangeSkipsPaddingAfterLoopEnd(t *testing.T) {
	const sr = 48000
	// 30ms of a steady 0.5 followed by 10ms of silence, as an encoder pads the end of a track.
	samples := make([]float64, 0, 1920*2)
	for f := range 1920 {
		v := 0.5
		if f >= 1440 {
			v = 0
		}
		samples = append(samples, v, v)
	}
	wav := mustEncodeWAV(t, sound.PCM{Samples: samples, SampleRate: sr, Channels: 2})

	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	music := mixer.Music("music")

	// Without a loop end every pass plays the padding: its silence reaches the output.
	music.PlayLooped(audio.Source{Data: wav}, 5*time.Millisecond, 0)
	if silent := countSilentFrames(renderBlocks(out, 16, 256, 2)); silent == 0 {
		t.Fatal("PlayLooped without a loop end rendered no silent frames, want the padding on every pass")
	}

	// With the loop end at 30ms each pass returns to 5ms before the padding, so nothing is silent across several passes.
	music.PlayLoopedRange(audio.Source{Data: wav}, 5*time.Millisecond, 30*time.Millisecond, 0)
	rendered := renderBlocks(out, 16, 256, 2)
	if silent := countSilentFrames(rendered); silent != 0 {
		t.Fatalf("PlayLoopedRange rendered %d silent frames, want 0 (padding after the loop end played)", silent)
	}
	if p := peakFloat32(rendered); !(math.Abs(p-0.5) <= 0.02) {
		t.Fatalf("PlayLoopedRange peak = %v, want ~0.5", p)
	}
}

// countSilentFrames counts the interleaved stereo frames whose left channel is near zero.
func countSilentFrames(s []float32) int {
	n := 0
	for i := 0; i+1 < len(s); i += 2 {
		if math.Abs(float64(s[i])) < 0.05 {
			n++
		}
	}
	return n
}

func TestRealtimeMixerBusAndConcurrencyDuckingReleaseOnNaturalEnd(t *testing.T) {
	const sr = 48000
	app, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
	})

	// 1. Bus ducking triggered by a short one-shot software Effect must release once the voice finishes naturally.
	mixer.SetBusDucking(sound.BusDuckRule{
		Bus:    "music",
		By:     "dialogue",
		Amount: 0.5,
	})
	musicFX := mixer.PCMEffect(makeSinePCM(220, 0.8, 2048, sr, 2), "music", 4)
	dlgFX := mixer.PCMEffect(makeSinePCM(660, 0.5, 128, sr, 2), "dialogue", 4)

	if !musicFX.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("musicFX did not start")
	}
	if !dlgFX.Play(audio.Voice{Volume: 1}) {
		t.Fatal("dlgFX did not start")
	}
	// While dialogue is active, music bus DuckGain is 0.5.
	duckGainFor := func(bus string) float32 {
		for _, b := range mixer.DebugSnapshot().Buses {
			if b.Name == bus {
				return b.DuckGain
			}
		}
		return 1
	}
	if g := duckGainFor("music"); !near(g, 0.5) {
		t.Fatalf("while dialogue active, music DuckGain = %v, want 0.5", g)
	}

	// Render 256 frames (> 128) so dialogue ends naturally on the audio thread, then advance one frame.
	renderBlocks(out, 1, 256, 2)
	app.Advance(16 * time.Millisecond)
	if g := duckGainFor("music"); !near(g, 1.0) {
		t.Fatalf("after dialogue ended naturally, music DuckGain = %v, want 1.0", g)
	}

	// 2. ConcurrencyGroup.Duck recovers older software voice when newer short voice finishes naturally.
	mixer.SetConcurrencyGroup("shots", sound.ConcurrencyGroup{
		Max:  4,
		Duck: sound.DuckEnvelope{Amount: 0.5},
	})
	longShot := mixer.PCMEffect(makeSinePCM(330, 0.8, 4096, sr, 2), "shots", 4)
	longShot.Concurrency = "shots"
	shortShot := mixer.PCMEffect(makeSinePCM(880, 0.8, 128, sr, 2), "shots", 4)
	shortShot.Concurrency = "shots"

	musicFX.Stop()
	renderBlocks(out, 1, 256, 2) // drain stop

	if !longShot.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("longShot did not start")
	}
	baseLongRMS := rmsFloat32(renderBlocks(out, 4, 256, 2))

	if !shortShot.Play(audio.Voice{Volume: 1}) {
		t.Fatal("shortShot did not start")
	}
	// Render 256 frames so shortShot finishes naturally on the audio thread, then advance app frame.
	renderBlocks(out, 1, 256, 2)
	app.Advance(16 * time.Millisecond)
	recoveredRMS := rmsFloat32(renderBlocks(out, 4, 256, 2))
	if !(recoveredRMS > baseLongRMS*0.9) {
		t.Fatalf("concurrency-ducked software voice did not recover after newer voice ended naturally: base=%v recovered=%v", baseLongRMS, recoveredRMS)
	}
	longShot.Stop()

	// 3. Bus ducking triggered by a non-looping software Music track releases when the track finishes naturally.
	mixer.SetBusDucking(sound.BusDuckRule{
		Bus:    "sfx",
		By:     "stinger",
		Amount: 0.6,
	})
	stinger := mixer.Music("stinger")
	stinger.Loop = false
	stingerWAV := mustEncodeWAV(t, makeSinePCM(520, 0.6, 128, sr, 2))
	stinger.Play(audio.Source{Data: stingerWAV}, 0)
	if g := duckGainFor("sfx"); !near(g, 0.4) {
		t.Fatalf("while one-shot software Music plays, sfx DuckGain = %v, want 0.4", g)
	}
	renderBlocks(out, 1, 256, 2)
	app.Advance(16 * time.Millisecond)
	if g := duckGainFor("sfx"); !near(g, 1.0) {
		t.Fatalf("after one-shot software Music ended naturally, sfx DuckGain = %v, want 1.0", g)
	}
}

func TestRealtimeMixerSetMaxVoicesPoolCapReenableAndNaNSanitization(t *testing.T) {
	const sr = 48000
	var openCount int
	var outputs []*fakePCMOutput

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{}
	}, nsgotest.Environment(playsAudio))

	var mixer *sound.Mixer
	app.PostTest(func() {})
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	mixer = sound.NewMixer(root, "pool_cap")
	openFn := func(_ *core.Scope, cfg audio.OutputConfig) (sound.PCMOutput, error) {
		openCount++
		o := &fakePCMOutput{cfg: cfg}
		outputs = append(outputs, o)
		return o, nil
	}
	if err := mixer.EnableSoftwareOutput(sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
		OpenOutput: openFn,
	}); err != nil {
		t.Fatalf("EnableSoftwareOutput 1: %v", err)
	}

	// SetMaxVoices clamps above default 256-slot pool capacity and resets <= 0 to DefaultSoftwareMaxVoices (64).
	mixer.SetMaxVoices(1000)
	if got := mixer.MaxVoices(); got != 256 {
		t.Fatalf("SetMaxVoices(1000) = %d, want clamped to 256 pool capacity", got)
	}
	mixer.SetMaxVoices(0)
	if got := mixer.MaxVoices(); got != sound.DefaultSoftwareMaxVoices {
		t.Fatalf("SetMaxVoices(0) in realtime mode = %d, want %d", got, sound.DefaultSoftwareMaxVoices)
	}

	// Repeated EnableSoftwareOutput/DisableSoftwareOutput closes old outputs cleanly.
	mixer.DisableSoftwareOutput()
	if !outputs[0].closed.Load() {
		t.Fatal("first output was not closed on DisableSoftwareOutput")
	}
	if err := mixer.EnableSoftwareOutput(sound.SoftwareOutputOptions{
		SampleRate: sr,
		Channels:   2,
		OpenOutput: openFn,
	}); err != nil {
		t.Fatalf("EnableSoftwareOutput 2: %v", err)
	}
	if openCount != 2 {
		t.Fatalf("openCount = %d, want 2", openCount)
	}

	// Non-finite (NaN / ±Inf) samples in PCMEffect must be sanitized to 0 so LowPass + Reverb never produce NaN.
	mixer.SetGroupEffects("sfx", sound.LowPass(1000, 0.707), sound.Reverb(0.7, 0.3, 0.5))
	dirty := sound.PCM{
		Samples:    []float64{math.NaN(), math.Inf(1), math.Inf(-1), 0.5, 0.5, 0.5, 0.5, 0.5},
		SampleRate: sr,
		Channels:   2,
	}
	fx := mixer.PCMEffect(dirty, "sfx", 4)
	if !fx.Play(audio.Voice{Loop: true, Volume: 1}) {
		t.Fatal("dirty PCM effect did not play")
	}
	rendered := renderBlocks(outputs[1], 4, 256, 2)
	for i, s := range rendered {
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) {
			t.Fatalf("rendered sample[%d] = %v after NaN/Inf input sanitization", i, s)
		}
	}
}

package sound_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPlayback3DLivePanFollowsMovingSourceAndListener(t *testing.T) {
	m := startMixed(t)
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     2,
		Far:      50,
	}
	m.mixer.SetListener3D(l)

	pb := m.click.Play3D(sound.V3(-10, 0, 0), audio.Voice{Loop: true}, sound.Spatial3DOptions{})
	if !pb.Playing() {
		t.Fatal("Play3D did not start")
	}
	ap := m.playbacks()[0]
	if !near(ap.Pan, -1) {
		t.Fatalf("initial backend pan = %v, want -1", ap.Pan)
	}

	// Move source across the listener from left to right.
	pb.SetPosition(sound.V3(0, 0, -10))
	m.app.Settle()
	if !near(ap.Pan, 0) {
		t.Fatalf("centered backend pan = %v, want 0", ap.Pan)
	}

	pb.SetPosition(sound.V3(10, 0, 0))
	m.app.Settle()
	if !near(ap.Pan, 1) {
		t.Fatalf("right backend pan = %v, want 1", ap.Pan)
	}

	// Turn listener 180 degrees (facing +Z): source at +X is now on the listener's LEFT!
	l.Forward = sound.V3(0, 0, 1)
	m.mixer.SetListener3D(l)
	m.app.Settle()
	if !near(ap.Pan, -1) {
		t.Fatalf("after turning listener around, backend pan = %v, want -1", ap.Pan)
	}

	// Mono mode centers live pan; disabling mono restores spatial pan.
	m.mixer.SetMono(true)
	m.app.Settle()
	if !near(ap.Pan, 0) {
		t.Fatalf("with mono enabled, backend pan = %v, want 0", ap.Pan)
	}
	m.mixer.SetMono(false)
	m.app.Settle()
	if !near(ap.Pan, -1) {
		t.Fatalf("with mono disabled, backend pan = %v, want -1", ap.Pan)
	}

	pb.Stop()
	m.app.Settle()
	if !pb.Ended() {
		t.Fatal("expected Playback3D to be ended after Stop")
	}
}

func TestPlayback2DLivePanVolumeAndSetListener2D(t *testing.T) {
	m := startMixed(t)
	l := sound.Listener2D{
		Position: math2d.V2(0, 0),
		Near:     10,
		Far:      100,
		PanWidth: 50,
	}
	m.mixer.SetListener2D(l)

	pb := m.click.Play2D(l, math2d.V2(-50, 0), audio.Voice{Loop: true})
	if !pb.Playing() {
		t.Fatal("Play2D did not start")
	}
	ap := m.playbacks()[0]
	if !near(ap.Pan, -1) {
		t.Fatalf("initial 2D backend pan = %v, want -1", ap.Pan)
	}
	initialVol := ap.Volume

	// Move source to the right and closer.
	pb.SetPosition(math2d.V2(25, 0))
	m.app.Settle()
	if !near(ap.Pan, 0.5) {
		t.Fatalf("moved 2D backend pan = %v, want 0.5", ap.Pan)
	}
	if !(ap.Volume > initialVol) {
		t.Fatalf("closer 2D volume %v should exceed initial volume %v", ap.Volume, initialVol)
	}

	// Move listener past source to x=75 so source is now 50 units to the left.
	l.Position = math2d.V2(75, 0)
	m.mixer.SetListener2D(l)
	m.app.Settle()
	if !near(ap.Pan, -1) {
		t.Fatalf("after SetListener2D, backend pan = %v, want -1", ap.Pan)
	}

	// Beyond Far returns an ended Playback2D holding no voice.
	silent := m.click.Play2D(l, math2d.V2(500, 0), audio.Voice{})
	if !silent.Ended() || silent.Playing() {
		t.Fatal("Play2D beyond Far should return an ended Playback2D")
	}
	if len(m.playbacks()) != 1 {
		t.Fatalf("beyond-Far Play2D started a backend voice: count=%d", len(m.playbacks()))
	}

	// Cue.Play2D works and refreshes on SetListener2D.
	cue := sound.NewCue(3, sound.CueOptions{
		Clips:     []sound.Clip{sound.EffectClip(m.click)},
		PitchMin:  1.1,
		PitchMax:  1.1,
		VolumeMin: 0.8,
		VolumeMax: 0.8,
	})
	pick, cpb := cue.Play2D(l, math2d.V2(75, 0))
	if !pick.Valid() || !cpb.Playing() {
		t.Fatalf("Cue.Play2D failed: pick=%+v playing=%v", pick, cpb.Playing())
	}

	pb.Stop()
	cpb.Stop()
	m.app.Settle()
	if !pb.Ended() || !cpb.Ended() {
		t.Fatal("expected stopped Playback2Ds to be ended")
	}

	// Nil safety.
	var nilPB *sound.Playback2D
	if !nilPB.Ended() || nilPB.Playing() || nilPB.Gain() != 0 || nilPB.Pan() != 0 || nilPB.Rate() != 0 || nilPB.CutoffHz() != 0 {
		t.Fatal("nil Playback2D returned unexpected state")
	}
	nilPB.SetPosition(math2d.V2(1, 2))
	nilPB.SetVelocity(math2d.V2(3, 4))
	nilPB.SetDoppler(true)
	nilPB.SetFarCutoffHz(500)
	nilPB.SetRate(1.2)
	nilPB.Stop()
}

func TestDoppler3DApproachingRecedingClampingAndOptIn(t *testing.T) {
	m := startMixed(t)
	l := sound.Listener3D{
		Position: sound.V3(0, 0, 0),
		Forward:  sound.V3(0, 0, -1),
		Up:       sound.V3(0, 1, 0),
		Near:     1,
		Far:      200,
	}
	m.mixer.SetListener3D(l)

	// Opt-in Doppler enabled: source at +50 on X moving toward listener at -100 m/s.
	pb := m.click.Play3D(sound.V3(50, 0, 0), audio.Voice{Loop: true}, sound.Spatial3DOptions{
		Doppler:  true,
		Velocity: sound.V3(-100, 0, 0),
	})
	if !pb.Playing() {
		t.Fatal("Play3D with Doppler did not start")
	}
	ap := m.playbacks()[0]
	wantApproach := float32(343.0 / (343.0 - 100.0))
	if !(ap.Rate > 1.3) || !near(ap.Rate, wantApproach) {
		t.Fatalf("approaching Doppler rate = %v, want %v (> 1)", ap.Rate, wantApproach)
	}

	// Source passes listener and recedes at +100 m/s.
	pb.SetVelocity(sound.V3(100, 0, 0))
	m.app.Settle()
	wantRecede := float32(343.0 / (343.0 + 100.0))
	if !(ap.Rate < 0.9) || !near(ap.Rate, wantRecede) {
		t.Fatalf("receding Doppler rate = %v, want %v (< 1)", ap.Rate, wantRecede)
	}

	// Listener matches source velocity (+100 m/s): relative Doppler is 1.0.
	l.Velocity = sound.V3(100, 0, 0)
	m.mixer.SetListener3D(l)
	m.app.Settle()
	if !near(ap.Rate, 1.0) {
		t.Fatalf("co-moving Doppler rate = %v, want 1.0", ap.Rate)
	}

	// Supersonic approaching velocity clamps safely to MaxDopplerRatio (2.0), never NaN/Inf/negative.
	l.Velocity = sound.Vec3{}
	m.mixer.SetListener3D(l)
	pb.SetVelocity(sound.V3(-1000, 0, 0))
	m.app.Settle()
	if !near(ap.Rate, sound.MaxDopplerRatio) {
		t.Fatalf("supersonic approaching rate = %v, want %v", ap.Rate, sound.MaxDopplerRatio)
	}

	// Supersonic receding velocity clamps safely to MinDopplerRatio (0.5).
	pb.SetVelocity(sound.V3(5000, 0, 0))
	m.app.Settle()
	if !near(ap.Rate, sound.MinDopplerRatio) {
		t.Fatalf("supersonic receding rate = %v, want %v", ap.Rate, sound.MinDopplerRatio)
	}

	// NaN velocity falls back safely to 1.0.
	pb.SetVelocity(sound.V3(float32(math.NaN()), 0, 0))
	m.app.Settle()
	if !near(ap.Rate, 1.0) {
		t.Fatalf("NaN velocity rate = %v, want 1.0", ap.Rate)
	}

	// Opt-in disabled (Doppler: false): velocity changes never alter playback rate.
	pbNoDoppler := m.click.Play3D(sound.V3(50, 0, 0), audio.Voice{Loop: true, Rate: 1.0}, sound.Spatial3DOptions{
		Doppler:  false,
		Velocity: sound.V3(-150, 0, 0),
	})
	apNo := m.playbacks()[1]
	if !near(apNo.Rate, 1.0) {
		t.Fatalf("disabled Doppler initial rate = %v, want 1.0", apNo.Rate)
	}
	pbNoDoppler.SetVelocity(sound.V3(-250, 0, 0))
	m.app.Settle()
	if !near(apNo.Rate, 1.0) {
		t.Fatalf("disabled Doppler updated rate = %v, want 1.0", apNo.Rate)
	}

	pb.Stop()
	pbNoDoppler.Stop()
}

func TestDoppler2DApproachingRecedingAndOptIn(t *testing.T) {
	m := startMixed(t)
	l := sound.Listener2D{
		Position: math2d.V2(0, 0),
		Near:     5,
		Far:      200,
	}
	m.mixer.SetListener2D(l)

	pb := m.click.Play2DOptions(l, math2d.V2(40, 0), audio.Voice{Loop: true}, sound.Spatial2DOptions{
		Doppler:  true,
		Velocity: math2d.V2(-80, 0),
	}, sound.PlayOptions{})
	if !pb.Playing() {
		t.Fatal("Play2DOptions with Doppler did not start")
	}
	ap := m.playbacks()[0]
	if !(ap.Rate > 1.2) {
		t.Fatalf("2D approaching Doppler rate = %v, want > 1.2", ap.Rate)
	}
	pb.SetVelocity(math2d.V2(80, 0))
	m.app.Settle()
	if !(ap.Rate < 0.85) {
		t.Fatalf("2D receding Doppler rate = %v, want < 0.85", ap.Rate)
	}

	// Turning Doppler off restores base rate 1.0.
	pb.SetDoppler(false)
	m.app.Settle()
	if !near(ap.Rate, 1.0) {
		t.Fatalf("after SetDoppler(false), rate = %v, want 1.0", ap.Rate)
	}
	// Turning Doppler off via SetOptions also restores base rate 1.0 on the backend playback.
	pb.SetDoppler(true)
	pb.SetVelocity(math2d.V2(-80, 0))
	m.app.Settle()
	if !(ap.Rate > 1.2) {
		t.Fatalf("re-enabled 2D Doppler rate = %v, want > 1.2", ap.Rate)
	}
	pb.SetOptions(sound.Spatial2DOptions{Doppler: false})
	m.app.Settle()
	if !near(ap.Rate, 1.0) {
		t.Fatalf("after SetOptions(Doppler:false), rate = %v, want 1.0", ap.Rate)
	}
	pb.Stop()
}

func TestDistanceCutoffHzAndSoftwareVoiceLowPass(t *testing.T) {
	// DistanceCutoffHz interpolation and clamping checks.
	if got := sound.DistanceCutoffHz(5, 10, 100, 600); got != 0 {
		t.Fatalf("within near: DistanceCutoffHz = %v, want 0 (bypass)", got)
	}
	mid := sound.DistanceCutoffHz(55, 10, 100, 500)
	if !(mid > 500 && mid < 20000) {
		t.Fatalf("mid-distance cutoff = %v, want strictly between 500 and 20000", mid)
	}
	if got := sound.DistanceCutoffHz(100, 10, 100, 500); !near(got, 500) {
		t.Fatalf("at far: DistanceCutoffHz = %v, want 500", got)
	}
	if got := sound.DistanceCutoffHz(150, 10, 100, 500); !near(got, 500) {
		t.Fatalf("beyond far: DistanceCutoffHz = %v, want 500", got)
	}
	if got := sound.DistanceCutoffHz(50, 10, 100, 0); got != 0 {
		t.Fatalf("disabled farCutoffHz: DistanceCutoffHz = %v, want 0", got)
	}

	// SoftwareMixer + SoftwareVoice distance low-pass attenuates high frequencies cleanly.
	const sampleRate = 48000
	const frames = 2048
	makeStereoSine := func(freqHz float64) []float32 {
		buf := make([]float32, frames*2)
		for i := range frames {
			s := float32(math.Sin(2 * math.Pi * freqHz * float64(i) / sampleRate))
			buf[i*2] = s
			buf[i*2+1] = s
		}
		return buf
	}
	rms := func(buf []float32) float64 {
		// Skip initial filter transient (first quarter).
		start := len(buf) / 4
		var sum float64
		for _, v := range buf[start:] {
			sum += float64(v) * float64(v)
		}
		return math.Sqrt(sum / float64(len(buf)-start))
	}

	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: sampleRate, Channels: 2})
	hiSrc := makeStereoSine(6000)
	loSrc := makeStereoSine(150)

	// Near: cutoff = 0 (bypassed).
	nearVoice := sw.NewVoice()
	nearVoice.SetCutoffHz(sound.DistanceCutoffHz(5, 10, 100, 500))
	nearHi := make([]float32, len(hiSrc))
	sw.MixVoice(nearHi, hiSrc, "sfx", nearVoice)

	// Far: cutoff = 500 Hz.
	farVoice := sw.NewVoice()
	farVoice.SetCutoffHz(sound.DistanceCutoffHz(100, 10, 100, 500))
	farHi := make([]float32, len(hiSrc))
	sw.MixVoice(farHi, hiSrc, "sfx", farVoice)

	farVoice.Reset()
	farLo := make([]float32, len(loSrc))
	sw.MixVoice(farLo, loSrc, "sfx", farVoice)

	nearHiRMS := rms(nearHi)
	farHiRMS := rms(farHi)
	farLoRMS := rms(farLo)
	if !(farHiRMS < nearHiRMS*0.15) {
		t.Fatalf("6 kHz far RMS %v was not attenuated strongly vs near RMS %v", farHiRMS, nearHiRMS)
	}
	if !(farLoRMS > 0.6) {
		t.Fatalf("150 Hz low-frequency signal should pass 500 Hz low-pass cleanly, got RMS %v", farLoRMS)
	}

	// Setting cutoff >= Nyquist bypasses cleanly and reports CutoffHz() == 0.
	farVoice.SetCutoffHz(float32(sampleRate))
	if got := farVoice.CutoffHz(); got != 0 {
		t.Fatalf("above-Nyquist CutoffHz() = %v, want 0 (bypass)", got)
	}
	farVoice.SetCutoffHz(sound.DistanceCutoffHz(100, 10, 100, 500))

	// Zero heap allocations per block in steady state.
	block := make([]float32, 256*2)
	dst := make([]float32, 256*2)
	sw.MixVoice(dst, block, "sfx", farVoice) // warm up scratch buffers
	allocs := testing.AllocsPerRun(50, func() {
		clear(dst)
		sw.MixVoice(dst, block, "sfx", farVoice)
	})
	if allocs != 0 {
		t.Fatalf("MixVoice allocated %v times per block, want 0", allocs)
	}
}

func TestZoneRouterEnterExitFadeMixerAndSoftwareReverbSend(t *testing.T) {
	var mixer *sound.Mixer
	var outdoorFX, caveFX *sound.Effect
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "zone_sound")
		audio.LoadSound(cx, audio.Source{URI: clickURI}, func(s *audio.Sound, err error) {
			if err != nil {
				t.Errorf("load sound: %v", err)
				return
			}
			outdoorFX = mixer.Effect(s, "outdoor", 4)
			caveFX = mixer.Effect(s, "cave", 4)
		})
		return core.View{}
	}, nsgotest.Environment(playsAudio), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{clickURI: time.Second}
	})
	if outdoorFX == nil || caveFX == nil {
		t.Fatal("zone effects did not load")
	}

	caveShape := sound.BoxZone{Min: sound.V3(10, -5, -5), Max: sound.V3(30, 5, 5)}
	zones := mixer.SetZones("outdoor",
		sound.Zone{
			Name:       "cave",
			Shape:      caveShape,
			Bus:        "cave",
			ReverbSend: 0.8,
			Fade:       400 * time.Millisecond,
			Priority:   1,
		},
		sound.Zone{
			Name:       "inner_sanctum",
			Shape:      sound.SphereZone{Center: sound.V3(20, 0, 0), Radius: 3},
			Bus:        "sanctum",
			ReverbSend: 1.0,
			Fade:       200 * time.Millisecond,
			Priority:   5,
		},
	)

	// Verify starting outside cave: outdoor weight 1, cave weight 0, reverb send 0.
	if zones.ActiveBus() != "outdoor" || !near(zones.BusWeight("outdoor"), 1) || !near(zones.BusWeight("cave"), 0) || !near(zones.SendAmount(""), 0) {
		t.Fatalf("initial zone state unexpected: bus=%q outdoor=%v cave=%v send=%v",
			zones.ActiveBus(), zones.BusWeight("outdoor"), zones.BusWeight("cave"), zones.SendAmount(""))
	}

	// Start looping effects on both buses.
	outdoorFX.Play(audio.Voice{Loop: true, Volume: 1})
	caveFX.Play(audio.Voice{Loop: true, Volume: 1})
	app.Settle()
	pbs := app.Sounds[0].Playbacks
	if len(pbs) != 2 {
		t.Fatalf("expected 2 playbacks, got %d", len(pbs))
	}
	pbOut, pbCave := pbs[0], pbs[1]
	if !near(pbOut.Volume, 1) || !near(pbCave.Volume, 0) {
		t.Fatalf("initial volumes outdoor=%v cave=%v, want 1, 0", pbOut.Volume, pbCave.Volume)
	}

	// Step halfway into cave (200ms of 400ms fade).
	if active := mixer.StepZones3D(sound.V3(12, 0, 0), 200*time.Millisecond); active != "cave" {
		t.Fatalf("active bus = %q, want cave", active)
	}
	app.Settle()
	if !near(zones.BusWeight("outdoor"), 0.5) || !near(zones.BusWeight("cave"), 0.5) || !near(zones.SendAmount("reverb"), 0.4) {
		t.Fatalf("mid-fade weights outdoor=%v cave=%v send=%v, want 0.5, 0.5, 0.4",
			zones.BusWeight("outdoor"), zones.BusWeight("cave"), zones.SendAmount("reverb"))
	}
	if !near(pbOut.Volume, 0.5) || !near(pbCave.Volume, 0.5) {
		t.Fatalf("mid-fade playback volumes outdoor=%v cave=%v, want 0.5, 0.5", pbOut.Volume, pbCave.Volume)
	}

	// Complete enter fade (another 200ms).
	mixer.StepZones3D(sound.V3(12, 0, 0), 200*time.Millisecond)
	app.Settle()
	if !near(pbOut.Volume, 0) || !near(pbCave.Volume, 1) || !near(zones.SendAmount("reverb"), 0.8) {
		t.Fatalf("full-in state outdoor=%v cave=%v send=%v, want 0, 1, 0.8",
			pbOut.Volume, pbCave.Volume, zones.SendAmount("reverb"))
	}

	// Verify persisted storage volumes were NOT clobbered by zone fades.
	if !near(mixer.Volume("outdoor"), 1) || !near(mixer.Volume("cave"), 1) {
		t.Fatalf("zone fades modified persisted volumes: outdoor=%v cave=%v", mixer.Volume("outdoor"), mixer.Volume("cave"))
	}

	// Overlapping higher-priority zone inside cave wins.
	if active := mixer.StepZones3D(sound.V3(20, 0, 0), 200*time.Millisecond); active != "sanctum" {
		t.Fatalf("overlapping higher-priority zone active = %q, want sanctum", active)
	}

	// SoftwareMixer reverb send receives wet tail when inside cave and dry-only when outside.
	sw := sound.NewSoftwareMixer(sound.SoftwareOptions{SampleRate: 48000, Channels: 2})
	sw.SetBusEffects("reverb", sound.EffectChain{sound.Reverb(0.7, 0.3, 1.0)})

	// Return to cave then exit to outdoor over 400ms.
	mixer.StepZones3D(sound.V3(12, 0, 0), 400*time.Millisecond)
	zones.ApplySoftware(sw, "cave")
	if !near(sw.BusSend("cave", "reverb"), 0.8) {
		t.Fatalf("SoftwareMixer cave->reverb send = %v, want 0.8", sw.BusSend("cave", "reverb"))
	}

	// Feed impulse followed by silence: reverb tail should be audible!
	impulse := make([]float32, 512*2)
	impulse[0], impulse[1] = 1, 1
	silence := make([]float32, 2048*2)
	wetOut := make([]float32, len(impulse))
	sw.Mix(wetOut, impulse, "cave")
	tail := make([]float32, len(silence))
	sw.Mix(tail, silence, "cave")
	var tailEnergy float64
	for _, s := range tail {
		tailEnergy += float64(s) * float64(s)
	}
	if !(tailEnergy > 1e-4) {
		t.Fatalf("expected audible reverb tail from cave send, got energy=%v", tailEnergy)
	}

	// Exit cave halfway (200ms) then completely (another 200ms).
	if active := mixer.StepZones3D(sound.V3(-10, 0, 0), 200*time.Millisecond); active != "outdoor" {
		t.Fatalf("exiting cave active bus = %q, want outdoor", active)
	}
	app.Settle()
	if !near(pbOut.Volume, 0.5) || !near(pbCave.Volume, 0.5) {
		t.Fatalf("mid-exit playback volumes outdoor=%v cave=%v, want 0.5, 0.5", pbOut.Volume, pbCave.Volume)
	}
	mixer.StepZones3D(sound.V3(-10, 0, 0), 200*time.Millisecond)
	app.Settle()
	if !near(pbOut.Volume, 1) || !near(pbCave.Volume, 0) || !near(zones.SendAmount("reverb"), 0) {
		t.Fatalf("post-exit state outdoor=%v cave=%v send=%v, want 1, 0, 0",
			pbOut.Volume, pbCave.Volume, zones.SendAmount("reverb"))
	}
	zones.ApplySoftware(sw, "cave")
	if sw.BusSend("cave", "reverb") != 0 {
		t.Fatalf("expected cave->reverb send 0 after exit, got %v", sw.BusSend("cave", "reverb"))
	}

	// 2D zone shapes and NaN safety.
	rect := sound.RectZone{X: 0, Y: 0, Width: 100, Height: 50}
	circle := sound.CircleZone{Center: math2d.V2(50, 25), Radius: 10}
	if !rect.Contains2D(math2d.V2(50, 25)) || rect.Contains2D(math2d.V2(float32(math.NaN()), 25)) {
		t.Fatal("RectZone.Contains2D failed")
	}
	if !circle.Contains2D(math2d.V2(55, 25)) || circle.Contains2D(math2d.V2(70, 25)) || circle.Contains2D(math2d.V2(float32(math.NaN()), 25)) {
		t.Fatal("CircleZone.Contains2D failed")
	}
	if caveShape.Contains3D(sound.V3(float32(math.NaN()), 0, 0)) {
		t.Fatal("BoxZone accepted NaN")
	}
}

func TestZoneRouterSendRampAndSetZonesReset(t *testing.T) {
	high := sound.Zone{
		Name:       "hall",
		Shape:      sound.RectZone{X: 0, Y: 0, Width: 20, Height: 20},
		Bus:        "hall",
		ReverbSend: 0.8,
		Fade:       400 * time.Millisecond,
		Priority:   1,
	}
	low := sound.Zone{
		Name:       "alcove",
		Shape:      sound.RectZone{X: 10, Y: 0, Width: 20, Height: 20},
		Bus:        "alcove",
		ReverbSend: 0.2,
		Fade:       400 * time.Millisecond,
		Priority:   2,
	}
	other := sound.Zone{
		Name:       "cathedral",
		Shape:      sound.RectZone{X: 100, Y: 0, Width: 20, Height: 20},
		Bus:        "cathedral",
		ReverbSend: 1.0,
		Fade:       400 * time.Millisecond,
		Priority:   1,
	}
	r := sound.NewZoneRouter("outdoor", high, low, other)

	// Enter hall (0 -> 0.8 over 400ms).
	r.Step2D(math2d.V2(5, 5), 400*time.Millisecond)
	if !near(r.SendAmount("reverb"), 0.8) {
		t.Fatalf("hall send = %v, want 0.8", r.SendAmount("reverb"))
	}

	// Transition hall (0.8) -> alcove (0.2) over 400ms: halfway (200ms) must be 0.5, full (400ms) must be 0.2.
	r.Step2D(math2d.V2(15, 5), 200*time.Millisecond)
	if !near(r.SendAmount("reverb"), 0.5) {
		t.Fatalf("hall->alcove mid-fade send = %v, want 0.5", r.SendAmount("reverb"))
	}
	r.Step2D(math2d.V2(15, 5), 200*time.Millisecond)
	if !near(r.SendAmount("reverb"), 0.2) {
		t.Fatalf("hall->alcove post-fade send = %v, want 0.2", r.SendAmount("reverb"))
	}

	// Exit alcove (0.2 -> 0) over 400ms despite cathedral having ReverbSend 1.0: halfway must be 0.1, full 0.
	r.Step2D(math2d.V2(-10, 5), 200*time.Millisecond)
	if !near(r.SendAmount("reverb"), 0.1) {
		t.Fatalf("alcove exit mid-fade send = %v, want 0.1", r.SendAmount("reverb"))
	}
	r.Step2D(math2d.V2(-10, 5), 200*time.Millisecond)
	if !near(r.SendAmount("reverb"), 0) {
		t.Fatalf("alcove exit post-fade send = %v, want 0", r.SendAmount("reverb"))
	}

	// SetZones while active must reset activeIdx so it never falsely activates an unrelated new zone.
	r.Step2D(math2d.V2(5, 5), 400*time.Millisecond)
	if z, ok := r.ActiveZone(); !ok || z.Name != "hall" {
		t.Fatalf("expected active zone hall, got %+v, %v", z, ok)
	}
	r.SetZones(sound.Zone{
		Name:       "forest",
		Shape:      sound.RectZone{X: 500, Y: 500, Width: 10, Height: 10},
		Bus:        "forest",
		ReverbSend: 0.3,
		Fade:       200 * time.Millisecond,
	})
	if z, ok := r.ActiveZone(); ok {
		t.Fatalf("after SetZones, ActiveZone() = %+v, want none until next Step", z)
	}
	if r.ActiveBus() != "outdoor" {
		t.Fatalf("after SetZones, ActiveBus() = %q, want outdoor", r.ActiveBus())
	}
}

func TestZoneRouterDefaultBusSharedWithZoneStartsAndStaysFull(t *testing.T) {
	hall := sound.Zone{
		Name:       "hall",
		Shape:      sound.RectZone{X: 0, Y: 0, Width: 20, Height: 20},
		Bus:        "effects",
		ReverbSend: 0.6,
		Fade:       400 * time.Millisecond,
	}
	r := sound.NewZoneRouter("effects", hall)

	// The listener starts outside every zone, so the default bus is at full weight before any Step even though the zone tracks the same bus.
	if w := r.BusWeight("effects"); w != 1 {
		t.Fatalf("effects weight before the first Step = %v, want 1", w)
	}
	for _, step := range []struct {
		pos              math2d.Vec2
		name             string
		weight, sendWant float32
	}{
		{math2d.V2(-10, 5), "outside", 1, 0},
		{math2d.V2(5, 5), "entering, halfway", 1, 0.3},
		{math2d.V2(5, 5), "inside", 1, 0.6},
		{math2d.V2(-10, 5), "leaving, halfway", 1, 0.3},
		{math2d.V2(-10, 5), "left", 1, 0},
	} {
		r.Step2D(step.pos, 200*time.Millisecond)
		if w, s := r.BusWeight("effects"), r.SendAmount(""); !near(w, step.weight) || !near(s, step.sendWant) {
			t.Fatalf("%s: effects weight %v, send %v; want %v, %v", step.name, w, s, step.weight, step.sendWant)
		}
	}

	// SetZones keeps the router outside every zone, so the shared default bus stays at full weight.
	r.SetZones(hall)
	if w := r.BusWeight("effects"); w != 1 {
		t.Fatalf("effects weight after SetZones = %v, want 1", w)
	}
}

func TestVoiceRateBoundsPlayPlay2DPlay3DAndSoftware(t *testing.T) {
	up16 := float32(math.Pow(2, 16.0/12)) // ~2.519842

	// Hardware mixer handles (PlayHandle, Play2D, Play3D) preserve [0.25, 4.0] and clamp outside it.
	m := startMixed(t)
	h := m.click.PlayHandle(audio.Voice{Loop: true, Rate: up16})
	if !near(h.Rate(), up16) {
		t.Fatalf("PlayHandle initial rate = %v, want %v", h.Rate(), up16)
	}
	for _, tc := range []struct{ set, want float32 }{
		{0.25, 0.25},
		{0.1, 0.25},
		{4.0, 4.0},
		{8.0, 4.0},
		{up16, up16},
	} {
		h.SetRate(tc.set)
		if !near(h.Rate(), tc.want) {
			t.Fatalf("PlayHandle.SetRate(%v) -> %v, want %v", tc.set, h.Rate(), tc.want)
		}
	}

	pb2 := m.click.Play2D(sound.Listener2D{}, math2d.V2(10, 0), audio.Voice{Loop: true, Rate: up16})
	if !near(pb2.Rate(), up16) {
		t.Fatalf("Play2D initial rate = %v, want %v", pb2.Rate(), up16)
	}
	pb2.SetRate(0.25)
	if !near(pb2.Rate(), 0.25) {
		t.Fatalf("Play2D.SetRate(0.25) -> %v, want 0.25", pb2.Rate())
	}
	pb2.SetRate(0.1)
	if !near(pb2.Rate(), 0.25) {
		t.Fatalf("Play2D.SetRate(0.1) -> %v, want 0.25", pb2.Rate())
	}
	pb2.SetRate(4.0)
	if !near(pb2.Rate(), 4.0) {
		t.Fatalf("Play2D.SetRate(4.0) -> %v, want 4.0", pb2.Rate())
	}
	pb2.SetRate(8.0)
	if !near(pb2.Rate(), 4.0) {
		t.Fatalf("Play2D.SetRate(8.0) -> %v, want 4.0", pb2.Rate())
	}

	pb3 := m.click.Play3D(sound.V3(10, 0, 0), audio.Voice{Loop: true, Rate: up16}, sound.Spatial3DOptions{})
	if !near(pb3.Rate(), up16) {
		t.Fatalf("Play3D initial rate = %v, want %v", pb3.Rate(), up16)
	}
	pb3.SetRate(0.25)
	if !near(pb3.Rate(), 0.25) {
		t.Fatalf("Play3D.SetRate(0.25) -> %v, want 0.25", pb3.Rate())
	}
	pb3.SetRate(0.1)
	if !near(pb3.Rate(), 0.25) {
		t.Fatalf("Play3D.SetRate(0.1) -> %v, want 0.25", pb3.Rate())
	}
	pb3.SetRate(4.0)
	if !near(pb3.Rate(), 4.0) {
		t.Fatalf("Play3D.SetRate(4.0) -> %v, want 4.0", pb3.Rate())
	}
	pb3.SetRate(8.0)
	if !near(pb3.Rate(), 4.0) {
		t.Fatalf("Play3D.SetRate(8.0) -> %v, want 4.0", pb3.Rate())
	}

	// Doppler ratio stays clamped to [MinDopplerRatio, MaxDopplerRatio] ([0.5, 2.0]),
	// while baseRate * dopplerRatio is clamped to [0.25, 4.0].
	if got := sound.DopplerFactor3D(sound.V3(0, 0, 0), sound.Vec3{}, sound.V3(50, 0, 0), sound.V3(-1000, 0, 0), 343, 1); !near(got, sound.MaxDopplerRatio) {
		t.Fatalf("supersonic approaching DopplerFactor3D = %v, want %v", got, sound.MaxDopplerRatio)
	}
	if got := sound.DopplerFactor3D(sound.V3(0, 0, 0), sound.Vec3{}, sound.V3(50, 0, 0), sound.V3(5000, 0, 0), 343, 1); !near(got, sound.MinDopplerRatio) {
		t.Fatalf("supersonic receding DopplerFactor3D = %v, want %v", got, sound.MinDopplerRatio)
	}
	pbDop := m.click.Play3D(sound.V3(50, 0, 0), audio.Voice{Loop: true, Rate: 2.0}, sound.Spatial3DOptions{
		Doppler:  true,
		Velocity: sound.V3(-1000, 0, 0), // Doppler clamps to 2.0 -> 2.0 * 2.0 = 4.0
	})
	if !near(pbDop.Rate(), 4.0) {
		t.Fatalf("Play3D Doppler (base 2.0 * max Doppler 2.0) = %v, want 4.0", pbDop.Rate())
	}
	pbDop.SetRate(3.0) // 3.0 * 2.0 = 6.0 -> clamped to 4.0
	if !near(pbDop.Rate(), 4.0) {
		t.Fatalf("Play3D Doppler (base 3.0 * max Doppler 2.0) = %v, want 4.0", pbDop.Rate())
	}
	pbDop.SetVelocity(sound.V3(5000, 0, 0)) // Doppler clamps to 0.5
	pbDop.SetRate(0.5)                      // 0.5 * 0.5 = 0.25
	if !near(pbDop.Rate(), 0.25) {
		t.Fatalf("Play3D Doppler (base 0.5 * min Doppler 0.5) = %v, want 0.25", pbDop.Rate())
	}
	pbDop.SetRate(0.25) // 0.25 * 0.5 = 0.125 -> clamped to 0.25
	if !near(pbDop.Rate(), 0.25) {
		t.Fatalf("Play3D Doppler (base 0.25 * min Doppler 0.5) = %v, want 0.25", pbDop.Rate())
	}

	// Software-mixer voices (Play, Play2D, Play3D) actually resample across [0.25, 4.0].
	const sr = 48000
	_, rtMixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	const clipFrames = 128
	samples := make([]float64, clipFrames*2)
	for i := range samples {
		samples[i] = 0.5
	}
	fx := rtMixer.PCMEffect(sound.PCM{Samples: samples, SampleRate: sr, Channels: 2}, "sfx", 0)

	// At rate 4.0, a 128-frame clip finishes in 32 output frames (whereas clamping to 2.0 would need 64).
	if !fx.Play(audio.Voice{Volume: 1, Rate: 4.0}) {
		t.Fatal("software Play(rate=4.0) failed")
	}
	buf := make([]float32, 40*2)
	out.render(buf)
	if active := rtMixer.DebugSnapshot().ActiveVoices; active != 0 {
		t.Fatalf("software Play(rate=4.0) still active after 40 frames (active=%d); rate was likely clamped below 4.0", active)
	}

	// At rate up16 (~2.52), a 128-frame clip finishes in ~51 output frames (whereas clamping to 2.0 would need 64).
	sw2 := fx.Play2D(sound.Listener2D{}, math2d.V2(0, 0), audio.Voice{Volume: 1, Rate: up16})
	if !near(sw2.Rate(), up16) {
		t.Fatalf("software Play2D rate = %v, want %v", sw2.Rate(), up16)
	}
	buf56 := make([]float32, 56*2)
	out.render(buf56)
	if !sw2.Ended() {
		t.Fatal("software Play2D(rate=up16) still playing after 56 frames; rate was likely clamped to 2.0")
	}

	// At rate 0.25, a 128-frame clip needs 512 output frames (whereas clamping to 0.5 would finish in 256).
	sw3 := fx.Play3D(sound.V3(0, 0, 0), audio.Voice{Volume: 1, Rate: 0.25}, sound.Spatial3DOptions{})
	if !near(sw3.Rate(), 0.25) {
		t.Fatalf("software Play3D rate = %v, want 0.25", sw3.Rate())
	}
	buf300 := make([]float32, 300*2)
	out.render(buf300)
	if sw3.Ended() {
		t.Fatal("software Play3D(rate=0.25) ended after 300 frames; rate was likely clamped to 0.5")
	}
	buf256 := make([]float32, 256*2)
	out.render(buf256)
	if !sw3.Ended() {
		t.Fatal("software Play3D(rate=0.25) still playing after 556 frames")
	}
}

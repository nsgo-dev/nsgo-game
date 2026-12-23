package sound_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

func TestPlayHandleStopsOneLoopingPlaybackAtATime(t *testing.T) {
	h := startConcurrencyHarness(t, nil)
	fuseA := h.hitA.PlayHandle(audio.Voice{Loop: true})
	fuseB := h.hitA.PlayHandle(audio.Voice{Loop: true, Rate: 1.5})
	if fuseA.Ended() || fuseB.Ended() || !fuseA.Playing() {
		t.Fatalf("handles ended %v and %v, want both playing", fuseA.Ended(), fuseB.Ended())
	}
	pbs := h.playbacks(hitAURI)
	if len(pbs) != 2 || !pbs[0].Loop || !pbs[1].Loop || pbs[1].Rate != 1.5 {
		t.Fatalf("playbacks %+v, want two looping, the second at 1.5", pbs)
	}

	// Looping voices outlive the sound's duration until each is stopped on its own.
	h.app.Advance(2 * time.Second)
	if h.activeCount(hitAURI) != 2 {
		t.Fatalf("%d playing after 2s, want 2", h.activeCount(hitAURI))
	}
	fuseA.Stop()
	h.app.Settle()
	if !pbs[0].Ended || pbs[1].Ended || !fuseA.Ended() || fuseB.Ended() {
		t.Fatalf("after stopping the first: ended %v and %v (handles %v and %v), want only the first", pbs[0].Ended, pbs[1].Ended, fuseA.Ended(), fuseB.Ended())
	}
	fuseA.Stop()
	fuseA.SetVolume(0.5)
	fuseA.SetRate(2)
	if pbs[1].Ended || pbs[1].Volume != 1 || pbs[1].Rate != 1.5 {
		t.Fatalf("calls on an ended handle changed the other playback: %+v", pbs[1])
	}

	fuseB.SetRate(0.75)
	h.app.Settle()
	if pbs[1].Rate != 0.75 || fuseB.Rate() != 0.75 {
		t.Fatalf("rate %v (handle %v), want 0.75", pbs[1].Rate, fuseB.Rate())
	}
	fuseB.Stop()
	h.app.Settle()
	if !pbs[1].Ended || !fuseB.Ended() {
		t.Fatal("the second playback did not stop")
	}

	var none *sound.Playback
	none.Stop()
	none.SetVolume(1)
	none.SetRate(1)
	if !none.Ended() || none.Playing() || none.Volume() != 0 || none.Rate() != 0 {
		t.Fatal("a nil Playback is not ended")
	}
}

func TestPlayHandleFollowsGroupMasterPauseAndDucking(t *testing.T) {
	h := startConcurrencyHarness(t, map[string]time.Duration{voiceURI: 300 * time.Millisecond})
	_ = h.mixer.SetMaster(0.8)
	_ = h.mixer.SetVolume("sfx", 0.5)
	engine := h.hitA.PlayHandle(audio.Voice{Volume: 0.5, Loop: true})
	other := h.hitA.PlayHandle(audio.Voice{Loop: true})
	pbs := h.playbacks(hitAURI)
	if len(pbs) != 2 || !near(pbs[0].Volume, 0.2) || !near(pbs[1].Volume, 0.4) || engine.Volume() != 0.5 {
		t.Fatalf("playbacks %+v, want 0.2 and 0.4", pbs)
	}

	// Its own volume changes alone, still times the group's and the master volume.
	engine.SetVolume(0.25)
	h.app.Settle()
	if !near(pbs[0].Volume, 0.1) || !near(pbs[1].Volume, 0.4) {
		t.Fatalf("after SetVolume(0.25): %v and %v, want 0.1 and 0.4", pbs[0].Volume, pbs[1].Volume)
	}
	_ = h.mixer.SetVolume("sfx", 1)
	h.app.Settle()
	if !near(pbs[0].Volume, 0.2) {
		t.Fatalf("after the group's change: %v, want 0.2", pbs[0].Volume)
	}
	_ = h.mixer.SetMaster(1)
	h.app.Settle()
	if !near(pbs[0].Volume, 0.25) {
		t.Fatalf("after the master's change: %v, want 0.25", pbs[0].Volume)
	}

	// Pause silences it without stopping it, a volume set while paused waits for the resume, and Play refusal means an ended handle.
	h.mixer.SetPaused(true)
	h.app.Settle()
	if pbs[0].Ended || pbs[0].Volume != 0 {
		t.Fatalf("paused: %+v, want playing at 0", pbs[0])
	}
	engine.SetVolume(1)
	h.app.Settle()
	if pbs[0].Volume != 0 {
		t.Fatalf("SetVolume while paused played at %v, want 0", pbs[0].Volume)
	}
	if refused := h.hitA.PlayHandle(audio.Voice{}); !refused.Ended() {
		t.Fatal("a handle started while paused is not ended")
	}
	h.mixer.SetPaused(false)
	h.app.Settle()
	if !near(pbs[0].Volume, 1) {
		t.Fatalf("resumed: %v, want 1", pbs[0].Volume)
	}
	if muted := h.hitA.PlayHandle(audio.Voice{Muted: true}); !muted.Ended() {
		t.Fatal("a muted handle is not ended")
	}

	// Bus ducking lowers it while the dialogue plays and lets it back after.
	h.mixer.SetBusDucking(sound.BusDuckRule{Bus: "sfx", By: "dialogue", Amount: 0.5})
	if !h.voice.Play(audio.Voice{}) {
		t.Fatal("the dialogue did not play")
	}
	h.app.Settle()
	if !near(pbs[0].Volume, 0.5) || !near(pbs[1].Volume, 0.5) {
		t.Fatalf("ducked: %v and %v, want 0.5 and 0.5", pbs[0].Volume, pbs[1].Volume)
	}
	engine.SetVolume(0.5)
	h.app.Settle()
	if !near(pbs[0].Volume, 0.25) {
		t.Fatalf("SetVolume while ducked: %v, want 0.25", pbs[0].Volume)
	}
	h.app.Advance(400 * time.Millisecond)
	h.app.Settle()
	if !near(pbs[0].Volume, 0.5) || !near(pbs[1].Volume, 1) {
		t.Fatalf("released: %v and %v, want 0.5 and 1", pbs[0].Volume, pbs[1].Volume)
	}
	if other.Ended() || engine.Ended() {
		t.Fatal("a handle ended")
	}
}

func TestPlayHandleStolenWithFadeStopsAndFollowsVolume(t *testing.T) {
	h := startConcurrencyHarness(t, nil)
	h.mixer.SetConcurrencyGroup("engines", sound.ConcurrencyGroup{Max: 1, Resolve: sound.ResolveOldest, StealFade: 200 * time.Millisecond})
	old := h.hitA.PlayHandleWith(audio.Voice{Loop: true}, sound.PlayOptions{Concurrency: "engines"})
	newer := h.hitA.PlayHandleWith(audio.Voice{Loop: true}, sound.PlayOptions{Concurrency: "engines"})
	h.app.Advance(100 * time.Millisecond)
	h.app.Settle()
	pbs := h.playbacks(hitAURI)
	if old.Ended() || newer.Ended() || !(math.Abs(float64(pbs[0].Volume-0.5)) <= 0.1) {
		t.Fatalf("mid-fade: ended %v and %v, volume %v; want both playing, the older near 0.5", old.Ended(), newer.Ended(), pbs[0].Volume)
	}
	// A volume change reaches the fading voice too.
	old.SetVolume(0.5)
	h.app.Settle()
	if !(math.Abs(float64(pbs[0].Volume-0.25)) <= 0.06) {
		t.Fatalf("SetVolume while fading: %v, want near 0.25", pbs[0].Volume)
	}
	old.Stop()
	h.app.Settle()
	if !pbs[0].Ended || !old.Ended() || pbs[1].Ended || newer.Ended() {
		t.Fatal("stopping the fading handle did not stop only it")
	}
	if debug := h.mixer.DebugSnapshot(); debug.FadingVoices != 0 || debug.ActiveVoices != 1 {
		t.Fatalf("snapshot %+v, want one active voice and none fading", debug)
	}
}

func TestPlayHandleRealtimeStopsOneVoice(t *testing.T) {
	const sr = 48000
	_, mixer, out := startRealtimeMixer(t, sound.SoftwareOutputOptions{SampleRate: sr, Channels: 2})
	wav := mustEncodeWAV(t, makeSinePCM(480, 0.3, sr/10, sr, 1))
	var fx *sound.Effect
	mixer.LoadEffect(audio.Source{Data: wav}, "sfx", 0, func(e *sound.Effect, err error) {
		if err != nil {
			t.Fatalf("LoadEffect: %v", err)
		}
		fx = e
	})
	a := fx.PlayHandle(audio.Voice{Loop: true})
	b := fx.PlayHandle(audio.Voice{Loop: true})
	both := rmsFloat32(renderBlocks(out, 16, 256, 2))
	a.Stop()
	if !a.Ended() || b.Ended() {
		t.Fatalf("ended %v and %v, want only the first", a.Ended(), b.Ended())
	}
	renderBlocks(out, 4, 256, 2)
	one := rmsFloat32(renderBlocks(out, 16, 256, 2))
	if !(one > both*0.35 && one < both*0.65) {
		t.Fatalf("RMS %v with one voice, %v with two; want about half", one, both)
	}
	b.Stop()
	renderBlocks(out, 4, 256, 2)
	if rest := rmsFloat32(renderBlocks(out, 16, 256, 2)); !(rest <= 1e-4) {
		t.Fatalf("RMS %v after stopping both, want silence", rest)
	}
}

func TestCuePlayHandleKeepsTheCueConcurrencyGroup(t *testing.T) {
	h := startConcurrencyHarness(t, nil)
	h.mixer.SetConcurrencyGroup("fuses", sound.ConcurrencyGroup{Max: 1, Resolve: sound.ResolveRefuse})
	cue := sound.NewCue(7, sound.CueOptions{
		Clips:       []sound.Clip{sound.EffectClip(h.hitA)},
		Concurrency: "fuses",
		PitchMin:    1.25,
		PitchMax:    1.25,
		VolumeMin:   0.5,
		VolumeMax:   0.5,
	})
	pick, fuse := cue.PlayHandle()
	if !pick.Valid() || fuse.Ended() || !near(fuse.Volume(), 0.5) || fuse.Rate() != 1.25 {
		t.Fatalf("pick %+v, handle ended %v at volume %v and rate %v; want playing at 0.5 and 1.25", pick, fuse.Ended(), fuse.Volume(), fuse.Rate())
	}
	// The cue's group refuses a second voice, which the plain Effect.PlayHandle would not know about.
	if _, refused := cue.PlayHandle(); !refused.Ended() {
		t.Fatal("the cue's concurrency group did not refuse the second handle")
	}
	pbs := h.playbacks(hitAURI)
	if len(pbs) != 1 || !near(pbs[0].Volume, 0.5) || pbs[0].Rate != 1.25 {
		t.Fatalf("playbacks %+v, want one at 0.5 and 1.25", pbs)
	}
	fuse.Stop()
	h.app.Settle()
	if !pbs[0].Ended || !fuse.Ended() {
		t.Fatal("the cue's handle did not stop its playback")
	}

	var none *sound.Cue
	if pick, pb := none.PlayHandle(); pick.Valid() || !pb.Ended() {
		t.Fatal("a nil cue returned a playing handle")
	}
}

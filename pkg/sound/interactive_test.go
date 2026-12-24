package sound_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/rhythm"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

var playsScheduledAudio = core.Environment{Audio: true, AudioSchedule: true}

type interactiveHarness struct {
	app   *nsgotest.App
	mixer *sound.Mixer
	cx    *core.Scope
}

func startInteractiveHarness(t *testing.T, env core.Environment, durations map[string]time.Duration, opts ...nsgotest.Option) *interactiveHarness {
	t.Helper()
	h := &interactiveHarness{}
	allOpts := append([]nsgotest.Option{
		nsgotest.Environment(env),
		func(a *nsgotest.App) {
			a.AudioDurations = durations
		},
	}, opts...)
	h.app = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		h.cx = cx
		h.mixer = sound.NewMixer(cx, "sound")
		return core.View{}
	}, allOpts...)
	return h
}

func findSound(t *testing.T, app *nsgotest.App, uri string) *nsgotest.Sound {
	t.Helper()
	for _, s := range app.Sounds {
		if s.Source.URI == uri {
			return s
		}
	}
	t.Fatalf("no loaded sound for URI %q (loaded: %d)", uri, len(app.Sounds))
	return nil
}

func findPlayers(app *nsgotest.App, uri string) []*nsgotest.AudioPlayer {
	var out []*nsgotest.AudioPlayer
	for _, p := range app.Players {
		if p.Source.URI == uri {
			out = append(out, p)
		}
	}
	return out
}

func TestInteractiveBarSyncedSwitchViaStingerAndLockstepStems(t *testing.T) {
	const yamlDoc = `type: music
version: 1
bpm: 120
beatsPerBar: 4
clips:
  - name: explore
    source: music/explore.wav
    loop: true
  - name: combat
    stems:
      - music/combat_drums.wav
      - music/combat_lead.wav
    loop: true
  - name: sting
    source: music/sting.wav
    next: combat
transitions:
  - from: explore
    to: combat
    at: bar
    fadeOut: 0.5
    via: sting
  - from: "*"
    to: explore
    at: clipEnd
    fadeIn: 1
`
	piece, err := resource.ParseAs[*resource.Music]([]byte(yamlDoc))
	if err != nil {
		t.Fatalf("ParseAs[*resource.Music]: %v", err)
	}

	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/explore.wav":      4 * time.Second,
		"asset:music/combat_drums.wav": 4 * time.Second,
		"asset:music/combat_lead.wav":  4 * time.Second,
		"asset:music/sting.wav":        1 * time.Second,
	})

	im := h.mixer.Interactive("music", piece)
	h.app.Settle() // ensure all sounds are loaded

	var beats []int
	var bars []int
	im.OnBeat(func(b int) { beats = append(beats, b) })
	im.OnBar(func(bar int) { bars = append(bars, bar) })

	// Mute combat's lead stem before switching to combat.
	im.SetStemVolume("combat", 1, 0)

	t0 := h.app.Clock.Now()
	if err := im.Play("explore"); err != nil {
		t.Fatalf("Play explore: %v", err)
	}
	h.app.Settle()

	if got := im.CurrentClip(); got != "explore" {
		t.Fatalf("CurrentClip = %q, want explore", got)
	}
	exploreSound := findSound(t, h.app, "asset:music/explore.wav")
	if len(exploreSound.Plays) != 1 || !exploreSound.Plays[0].StartAt.Equal(t0) {
		t.Fatalf("explore plays = %+v, want StartAt %v", exploreSound.Plays, t0)
	}

	// Advance 500ms (1 beat into bar 0) and request combat switch (waits for next bar at t0 + 2s).
	h.app.Advance(500 * time.Millisecond)
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatalf("SwitchTo combat: %v", err)
	}
	h.app.Settle()

	if im.CurrentClip() != "explore" || im.PendingClip() != "combat" {
		t.Fatalf("before bar: current=%q pending=%q, want explore/combat", im.CurrentClip(), im.PendingClip())
	}

	// Verify stinger is scheduled on the EXACT next bar (t0 + 2s) and plays once (Loop: false),
	// and BOTH combat stems are scheduled on the EXACT same sample time (t0 + 3s) right after the 1s stinger!
	barTime := t0.Add(2 * time.Second)
	combatTime := barTime.Add(1 * time.Second)

	stingSound := findSound(t, h.app, "asset:music/sting.wav")
	if len(stingSound.Plays) != 1 || !stingSound.Plays[0].StartAt.Equal(barTime) || stingSound.Plays[0].Loop {
		t.Fatalf("sting plays = %+v, want 1 non-looping play at exact bar %v", stingSound.Plays, barTime)
	}

	drumsSound := findSound(t, h.app, "asset:music/combat_drums.wav")
	leadSound := findSound(t, h.app, "asset:music/combat_lead.wav")
	if len(drumsSound.Plays) != 1 || len(leadSound.Plays) != 1 {
		t.Fatalf("expected 1 scheduled play per stem, got drums=%d lead=%d", len(drumsSound.Plays), len(leadSound.Plays))
	}
	if !drumsSound.Plays[0].StartAt.Equal(combatTime) || !leadSound.Plays[0].StartAt.Equal(combatTime) {
		t.Fatalf("stems StartAt mismatch: drums=%v lead=%v, want both at %v", drumsSound.Plays[0].StartAt, leadSound.Plays[0].StartAt, combatTime)
	}
	if !drumsSound.Plays[0].StartAt.Equal(leadSound.Plays[0].StartAt) {
		t.Fatal("combat stems did not start on the same sample time")
	}
	if !near(drumsSound.Plays[0].Volume, 1) || !near(leadSound.Plays[0].Volume, 0) {
		t.Fatalf("combat stem initial volumes = drums:%v lead:%v, want 1 and 0", drumsSound.Plays[0].Volume, leadSound.Plays[0].Volume)
	}

	// Advance 1.5s to reach bar 1 (t0 + 2s): stinger becomes current, explore starts fading out over 0.5s.
	h.app.Advance(1500 * time.Millisecond)
	if im.CurrentClip() != "sting" {
		t.Fatalf("at bar 1: CurrentClip = %q, want sting", im.CurrentClip())
	}
	if exploreSound.Playbacks[0].Ended {
		t.Fatal("explore ended immediately despite fadeOut: 0.5")
	}

	// Halfway through explore's 0.5s fadeOut.
	h.app.Advance(250 * time.Millisecond)
	if vol := exploreSound.Playbacks[0].Volume; !(vol > 0.2) || !(vol < 0.8) {
		t.Fatalf("explore mid-fadeOut volume = %v, want near 0.5", vol)
	}

	// Finish explore's 0.5s fadeOut (t0 + 2.5s): explore should be stopped.
	h.app.Advance(300 * time.Millisecond)
	if !exploreSound.Playbacks[0].Ended {
		t.Fatal("explore playback did not stop after fadeOut")
	}

	// Reach end of stinger (t0 + 3.0s): combat becomes current, sting played exactly once.
	h.app.Advance(450 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after sting: CurrentClip = %q, want combat", im.CurrentClip())
	}
	if len(stingSound.Plays) != 1 {
		t.Fatalf("sting played %d times, want 1", len(stingSound.Plays))
	}

	// Smoothly fade in the lead stem over 400ms.
	im.FadeStemVolume("combat", 1, 0.8, 400*time.Millisecond)
	h.app.Advance(200 * time.Millisecond)
	if v := leadSound.Playbacks[0].Volume; !(v >= 0.25) || !(v <= 0.55) {
		t.Fatalf("lead stem mid-fade volume = %v, want near 0.4", v)
	}
	h.app.Advance(250 * time.Millisecond)
	if !near(leadSound.Playbacks[0].Volume, 0.8) {
		t.Fatalf("lead stem post-fade volume = %v, want 0.8", leadSound.Playbacks[0].Volume)
	}
	if !near(im.StemVolume("combat", 1), 0.8) {
		t.Fatalf("StemVolume = %v, want 0.8", im.StemVolume("combat", 1))
	}

	// NaN stem volume is ignored.
	im.SetStemVolume("combat", 1, float32(math.NaN()))
	if !near(im.StemVolume("combat", 1), 0.8) {
		t.Fatalf("NaN mutated stem volume to %v", im.StemVolume("combat", 1))
	}

	// Verify monotonic beats and downbeat bars fired without duplicates or skips.
	wantBeats := []int{0, 1, 2, 3, 4, 5, 6}
	if !slices.Equal(beats, wantBeats) {
		t.Fatalf("beats = %v, want %v", beats, wantBeats)
	}
	wantBars := []int{0, 1}
	if !slices.Equal(bars, wantBars) {
		t.Fatalf("bars = %v, want %v", bars, wantBars)
	}

	im.Close()
	h.app.Settle()
	for _, s := range h.app.Sounds {
		if !s.Unloaded {
			t.Errorf("sound %q was not closed on InteractiveMusic.Close", s.Source.URI)
		}
	}
}

func TestInteractiveQueuedPlaySwitchBeforeLoadCompletes(t *testing.T) {
	// Mirrors the exact 4-line setup sequence from issue #1400 called synchronously before Settle.
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.wav", Loop: true},
			{Name: "combat", Stems: []string{"music/drums.wav", "music/lead.wav"}, Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/explore.wav": 4 * time.Second,
		"asset:music/drums.wav":   4 * time.Second,
		"asset:music/lead.wav":    4 * time.Second,
	})

	var beats []int
	im := h.mixer.Interactive("music", piece)
	if err := im.Play("explore"); err != nil {
		t.Fatalf("Play: %v", err)
	}
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatalf("SwitchTo: %v", err)
	}
	im.SetStemVolume("combat", 1, 0)
	im.OnBeat(func(b int) { beats = append(beats, b) })

	h.app.Settle()
	if im.CurrentClip() != "explore" || im.PendingClip() != "combat" {
		t.Fatalf("after settle: current=%q pending=%q, want explore/combat", im.CurrentClip(), im.PendingClip())
	}

	h.app.Advance(2 * time.Second)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after 1 bar: current=%q, want combat", im.CurrentClip())
	}
	drums := findSound(t, h.app, "asset:music/drums.wav")
	lead := findSound(t, h.app, "asset:music/lead.wav")
	if len(drums.Plays) != 1 || len(lead.Plays) != 1 || !drums.Plays[0].StartAt.Equal(lead.Plays[0].StartAt) {
		t.Fatalf("stems not started in lockstep: drums=%+v lead=%+v", drums.Plays, lead.Plays)
	}
	if !near(lead.Plays[0].Volume, 0) {
		t.Fatalf("lead stem volume = %v, want 0", lead.Plays[0].Volume)
	}
	if len(beats) < 5 {
		t.Fatalf("expected beats 0..4, got %v", beats)
	}
}

func TestInteractiveBeatImmediateClipEndAndDirectNext(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120, // 500ms/beat
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "a", Source: "music/a.wav", Loop: true},
			{Name: "b", Source: "music/b.wav", Loop: true},
			{Name: "c", Source: "music/c.wav", Loop: false, Next: "a"},
			{Name: "d", Source: "music/d.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "a", To: "b", At: sound.TransitionBeat},
			{From: "b", To: "c", At: sound.TransitionImmediate},
			{From: "*", To: "d", At: sound.TransitionClipEnd},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/a.wav": 2 * time.Second,
		"asset:music/b.wav": 2 * time.Second,
		"asset:music/c.wav": 1 * time.Second,
		"asset:music/d.wav": 2 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	t0 := h.app.Clock.Now()
	if err := im.Play("a"); err != nil {
		t.Fatal(err)
	}
	// Beat-synced switch at 200ms lands at exact 500ms (beat 1).
	h.app.Advance(200 * time.Millisecond)
	if err := im.SwitchTo("b"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	bSound := findSound(t, h.app, "asset:music/b.wav")
	if len(bSound.Plays) != 1 || !bSound.Plays[0].StartAt.Equal(t0.Add(500*time.Millisecond)) {
		t.Fatalf("beat switch plays = %+v, want StartAt %v", bSound.Plays, t0.Add(500*time.Millisecond))
	}
	h.app.Advance(300 * time.Millisecond)
	if im.CurrentClip() != "b" {
		t.Fatalf("current = %q, want b", im.CurrentClip())
	}

	// Immediate switch to non-looping clip c (which has next: a).
	if err := im.SwitchTo("c"); err != nil {
		t.Fatal(err)
	}
	if im.CurrentClip() != "c" {
		t.Fatalf("after immediate switch: current = %q, want c", im.CurrentClip())
	}
	// After c's 1s duration ends, c hands off automatically to a.
	h.app.Advance(1 * time.Second)
	if im.CurrentClip() != "a" {
		t.Fatalf("after c.Next handoff: current = %q, want a", im.CurrentClip())
	}

	// ClipEnd switch from looping clip a (2s duration) to d lands at a's loop end.
	aStart := h.app.Clock.Now()
	h.app.Advance(600 * time.Millisecond)
	if err := im.SwitchTo("d"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	dSound := findSound(t, h.app, "asset:music/d.wav")
	if len(dSound.Plays) != 1 || !dSound.Plays[0].StartAt.Equal(aStart.Add(2*time.Second)) {
		t.Fatalf("clipEnd plays = %+v, want StartAt %v", dSound.Plays, aStart.Add(2*time.Second))
	}
	h.app.Advance(1400 * time.Millisecond)
	if im.CurrentClip() != "d" {
		t.Fatalf("at clipEnd: current = %q, want d", im.CurrentClip())
	}
}

func TestInteractiveWithRhythmTimingVariableMeterAndTempo(t *testing.T) {
	// 3/4 at 120 BPM for 2 bars (beats 0..6, 3.0s), then 4/4 at 150 BPM from beat 6 (400ms/beat, 1.6s/bar).
	bm := &rhythm.BeatMap{
		Version: rhythm.BeatMapVersion,
		Tempos: []rhythm.Tempo{
			{Beat: 0, BPM: 120},
			{Beat: 6, BPM: 150},
		},
		Meters: []rhythm.Meter{
			{Beat: 0, BeatsPerBar: 3},
			{Beat: 6, BeatsPerBar: 4},
		},
	}
	timing, err := bm.Timing()
	if err != nil {
		t.Fatalf("BeatMap.Timing: %v", err)
	}

	piece := sound.MusicPiece{
		Clips: []sound.MusicClip{
			{Name: "waltz", Source: "music/waltz.wav", Loop: true},
			{Name: "march", Source: "music/march.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "waltz", To: "march", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/waltz.wav": 4 * time.Second,
		"asset:music/march.wav": 4 * time.Second,
	})
	im := h.mixer.InteractiveWith("music", piece, sound.InteractiveOptions{Timing: timing})
	h.app.Settle()

	t0 := h.app.Clock.Now()
	if err := im.Play("waltz"); err != nil {
		t.Fatal(err)
	}
	// Advance 0.5s (beat 1 of 3/4 bar 0): next bar is beat 3 at t0 + 1.5s!
	h.app.Advance(500 * time.Millisecond)
	if err := im.SwitchTo("march"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()

	marchSound := findSound(t, h.app, "asset:music/march.wav")
	wantBar1 := t0.Add(1500 * time.Millisecond)
	if len(marchSound.Plays) != 1 || !marchSound.Plays[0].StartAt.Equal(wantBar1) {
		t.Fatalf("3/4 bar switch StartAt = %+v, want %v", marchSound.Plays, wantBar1)
	}
	h.app.Advance(1 * time.Second)
	if im.CurrentClip() != "march" {
		t.Fatalf("current = %q, want march", im.CurrentClip())
	}
}

func TestInteractivePlaylistDeterministicShuffleLinearAndCrossfade(t *testing.T) {
	makePiece := func(order sound.PlaylistOrder, seed uint64, cf float32) sound.MusicPiece {
		return sound.MusicPiece{
			BPM:         120,
			BeatsPerBar: 4,
			Clips: []sound.MusicClip{
				{Name: "t1", Source: "music/t1.wav"},
				{Name: "t2", Source: "music/t2.wav"},
				{Name: "t3", Source: "music/t3.wav"},
				{Name: "t4", Source: "music/t4.wav"},
			},
			Playlist: &sound.MusicPlaylist{
				Order:     order,
				Crossfade: cf,
				Seed:      seed,
			},
		}
	}
	durations := map[string]time.Duration{
		"asset:music/t1.wav": 2 * time.Second,
		"asset:music/t2.wav": 2 * time.Second,
		"asset:music/t3.wav": 2 * time.Second,
		"asset:music/t4.wav": 2 * time.Second,
	}

	// Deterministic shuffle: same seed produces identical order across two independent runs & across cycle wraps without immediate repeats.
	runShuffle := func(seed uint64) []string {
		h := startInteractiveHarness(t, playsScheduledAudio, durations)
		im := h.mixer.Interactive("music", makePiece(sound.PlaylistShuffle, seed, 0.5))
		h.app.Settle()
		if err := im.PlayPlaylist(); err != nil {
			t.Fatal(err)
		}
		var played []string
		played = append(played, im.CurrentClip())
		for range 9 {
			// Each 2s track with 0.5s crossfade advances after 1.5s.
			h.app.Advance(1500 * time.Millisecond)
			played = append(played, im.CurrentClip())
		}
		return played
	}

	seqA := runShuffle(42)
	seqB := runShuffle(42)
	if !slices.Equal(seqA, seqB) {
		t.Fatalf("same seed produced different sequences:\nA: %v\nB: %v", seqA, seqB)
	}
	for i := 1; i < len(seqA); i++ {
		if seqA[i] == seqA[i-1] {
			t.Fatalf("immediate repeat at index %d in shuffle sequence %v", i, seqA)
		}
	}

	seqOther := runShuffle(99)
	if slices.Equal(seqA, seqOther) {
		t.Fatalf("different seeds produced identical sequences: %v", seqA)
	}

	// Sequential/linear playlist with crossfade overlaps outgoing & incoming tracks cleanly.
	h := startInteractiveHarness(t, playsScheduledAudio, durations)
	im := h.mixer.Interactive("music", makePiece(sound.PlaylistSequential, 0, 0.4))
	h.app.Settle()
	if !slices.Equal(im.PlaylistOrder(), []string{"t1", "t2", "t3", "t4"}) {
		t.Fatalf("sequential order = %v", im.PlaylistOrder())
	}
	if err := im.Play(""); err != nil {
		t.Fatalf("Play empty on playlist piece: %v", err)
	}
	if im.CurrentClip() != "t1" {
		t.Fatalf("first track = %q, want t1", im.CurrentClip())
	}
	// Advance 1.6s (2.0s - 0.4s crossfade): t2 begins fading in while t1 fades out.
	h.app.Advance(1600 * time.Millisecond)
	if im.CurrentClip() != "t2" {
		t.Fatalf("second track = %q, want t2", im.CurrentClip())
	}
	t1Sound := findSound(t, h.app, "asset:music/t1.wav")
	t2Sound := findSound(t, h.app, "asset:music/t2.wav")
	h.app.Advance(200 * time.Millisecond)
	if t1Sound.Playbacks[0].Ended {
		t.Fatal("t1 ended before crossfade finished")
	}
	if v := t2Sound.Playbacks[0].Volume; !(v >= 0.25) || !(v <= 0.75) {
		t.Fatalf("t2 mid-crossfade volume = %v, want near 0.5", v)
	}
	h.app.Advance(250 * time.Millisecond)
	if !t1Sound.Playbacks[0].Ended || !near(t2Sound.Playbacks[0].Volume, 1) {
		t.Fatalf("after crossfade: t1 ended=%v t2 vol=%v", t1Sound.Playbacks[0].Ended, t2Sound.Playbacks[0].Volume)
	}
}

func TestInteractiveFallbackWithoutCanScheduleAndAutoplayUnblock(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.m4a", Loop: true},
			{Name: "combat", Stems: []string{"music/drums.m4a", "music/lead.m4a"}, Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionBar, FadeOut: 0.2, FadeIn: 0.2},
		},
	}
	h := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/explore.m4a": time.Minute,
		"asset:music/drums.m4a":   time.Minute,
		"asset:music/lead.m4a":    time.Minute,
	}, func(a *nsgotest.App) {
		a.RefusePlayback = true
	})

	im := h.mixer.Interactive("music", piece)
	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()

	if !im.Blocked() {
		t.Fatal("expected InteractiveMusic.Blocked() == true under RefusePlayback")
	}

	// User gesture unblocks playback.
	h.app.RefusePlayback = false
	h.mixer.Unblock()
	h.app.Settle()
	if im.Blocked() {
		t.Fatal("expected Blocked() == false after Mixer.Unblock")
	}
	explorePlayers := findPlayers(h.app, "asset:music/explore.m4a")
	if len(explorePlayers) != 1 || !explorePlayers[0].Playing {
		t.Fatalf("explore player not playing after unblock: %+v", explorePlayers)
	}

	// Switch to combat on next bar (2s from start) on player fallback.
	h.app.Advance(500 * time.Millisecond)
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(1500 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("fallback bar switch current = %q, want combat", im.CurrentClip())
	}
	h.app.Advance(250 * time.Millisecond)
	drumsPlayers := findPlayers(h.app, "asset:music/drums.m4a")
	leadPlayers := findPlayers(h.app, "asset:music/lead.m4a")
	if len(drumsPlayers) != 1 || !drumsPlayers[0].Playing || len(leadPlayers) != 1 || !leadPlayers[0].Playing {
		t.Fatalf("combat stem players not playing: drums=%+v lead=%+v", drumsPlayers, leadPlayers)
	}
	if !explorePlayers[0].Closed {
		t.Fatal("explore player not closed after fadeOut")
	}
}

func TestInteractiveRapidSwitchingPauseStopAndRestart(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.wav", Loop: true},
			{Name: "combat", Source: "music/combat.wav", Loop: true},
			{Name: "boss", Source: "music/boss.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "*", To: "combat", At: sound.TransitionBar},
			{From: "*", To: "boss", At: sound.TransitionBar},
			{From: "*", To: "explore", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/explore.wav": 4 * time.Second,
		"asset:music/combat.wav":  4 * time.Second,
		"asset:music/boss.wav":    4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	if err := im.Play("unknown"); err == nil {
		t.Fatal("expected error for unknown clip name")
	}

	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(400 * time.Millisecond)

	// Queue combat, then rapidly switch target to boss before bar 1 arrives.
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	combatSound := findSound(t, h.app, "asset:music/combat.wav")
	if len(combatSound.Playbacks) != 1 || combatSound.Playbacks[0].Ended {
		t.Fatal("expected combat to be pre-scheduled")
	}

	if err := im.SwitchTo("boss"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	if !combatSound.Playbacks[0].Ended {
		t.Fatal("superseded pre-scheduled combat playback was not cancelled")
	}

	// Pause the mixer mid-bar. Scheduled playbacks cannot pause, so the pre-scheduled boss playback stays queued in silence and the switch lands on bar 1 in step with the audio.
	bossSound := findSound(t, h.app, "asset:music/boss.wav")
	h.mixer.SetPaused(true)
	h.app.Settle()
	if len(bossSound.Playbacks) != 1 || bossSound.Playbacks[0].Ended || bossSound.Playbacks[0].Volume != 0 {
		t.Fatalf("pre-scheduled boss while paused: %+v, want one silent live playback", bossSound.Playbacks)
	}
	h.app.Advance(1500 * time.Millisecond)
	if im.CurrentClip() != "explore" || im.PendingClip() != "boss" {
		t.Fatalf("paused before bar 1: current=%q pending=%q, want explore/boss", im.CurrentClip(), im.PendingClip())
	}
	h.app.Advance(150 * time.Millisecond)
	if im.CurrentClip() != "boss" || im.PendingClip() != "" {
		t.Fatalf("paused past bar 1: current=%q pending=%q, want boss and none pending", im.CurrentClip(), im.PendingClip())
	}

	// Resume: boss is heard again at full volume.
	h.mixer.SetPaused(false)
	h.app.Settle()
	if bossSound.Playbacks[0].Ended || !near(bossSound.Playbacks[0].Volume, 1) {
		t.Fatalf("boss after resume: %+v, want live at volume 1", bossSound.Playbacks[0])
	}

	// Stop with fade, then restart cleanly.
	im.Stop(200 * time.Millisecond)
	if im.Playing() {
		t.Fatal("Playing() should be false after Stop")
	}
	h.app.Advance(250 * time.Millisecond)
	for _, pb := range bossSound.Playbacks {
		if !pb.Ended {
			t.Fatal("boss playback still active after Stop fade")
		}
	}

	if err := im.Play("explore"); err != nil {
		t.Fatalf("restart Play: %v", err)
	}
	if !im.Playing() || im.CurrentClip() != "explore" {
		t.Fatalf("after restart: playing=%v current=%q", im.Playing(), im.CurrentClip())
	}
}

func TestInteractiveLongTrackQuotaFallbackToPlayer(t *testing.T) {
	// Default SoundLimits.MaxDuration is 5s; a 60s track triggers QuotaExceeded on LoadSound
	// and must fall back seamlessly to audio.Player even when CanSchedule is true.
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "overworld", Source: "music/overworld.m4a", Loop: true},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/overworld.m4a": time.Minute,
	})
	var errs []error
	im := h.mixer.Interactive("music", piece)
	im.OnError = func(err error) { errs = append(errs, err) }
	if err := im.Play("overworld"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	if len(errs) != 0 {
		t.Fatalf("unexpected OnError on QuotaExceeded fallback: %v", errs)
	}
	players := findPlayers(h.app, "asset:music/overworld.m4a")
	if len(players) != 1 || !players[0].Playing {
		t.Fatalf("expected long track fallback to playing audio.Player, got %+v", players)
	}
}

func TestInteractiveBusDuckingStopCallbackAndCancelToCurrent(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "explore.wav", Loop: true},
			{Name: "combat", Source: "combat.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:custom/explore.wav": 4 * time.Second,
		"asset:custom/combat.wav":  4 * time.Second,
		"asset:sfx/voice.wav":      400 * time.Millisecond,
	})
	h.mixer.AddBusDucking(sound.BusDuckRule{
		Bus:    "music",
		By:     "dialogue",
		Amount: 0.5,
	})
	var voiceEffect *sound.Effect
	h.mixer.LoadEffect(audio.Source{URI: "asset:sfx/voice.wav"}, "dialogue", 0, func(e *sound.Effect, err error) {
		if err != nil {
			t.Errorf("LoadEffect: %v", err)
			return
		}
		voiceEffect = e
	})

	im := h.mixer.Interactive("music", piece)
	im.SetSourceResolver(func(p string) audio.Source {
		return audio.Source{URI: "asset:custom/" + p}
	})
	h.app.Settle()

	var beats []int
	stopBeat := im.OnBeat(func(b int) { beats = append(beats, b) })
	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(500 * time.Millisecond)
	if beat := im.Beat(); !(math.Abs(beat-1) <= 1e-2) {
		t.Fatalf("Beat() = %v, want 1", beat)
	}
	if bar, inBar := im.Bar(); bar != 0 || !(math.Abs(inBar-1) <= 1e-2) {
		t.Fatalf("Bar() = (%d, %v), want (0, 1)", bar, inBar)
	}

	// Unregistering OnBeat stops further beat callbacks.
	stopBeat()
	countBefore := len(beats)
	h.app.Advance(500 * time.Millisecond)
	if len(beats) != countBefore {
		t.Fatalf("OnBeat fired after stop(): %v", beats)
	}

	// Queue combat, then cancel by switching back to explore before bar 1.
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	if im.PendingClip() != "combat" {
		t.Fatalf("PendingClip = %q, want combat", im.PendingClip())
	}
	if err := im.SwitchTo("explore"); err != nil {
		t.Fatal(err)
	}
	if im.PendingClip() != "" {
		t.Fatalf("PendingClip after cancelling back to explore = %q, want empty", im.PendingClip())
	}

	// Playing dialogue ducks interactive music on "music" bus.
	if voiceEffect == nil {
		t.Fatal("voice effect did not load")
	}
	voiceEffect.Play(audio.Voice{})
	h.app.Settle()
	exploreSound := findSound(t, h.app, "asset:custom/explore.wav")
	if !near(exploreSound.Playbacks[0].Volume, 0.5) {
		t.Fatalf("ducked interactive music volume = %v, want 0.5", exploreSound.Playbacks[0].Volume)
	}
	snap := h.mixer.DebugSnapshot()
	foundMusicBus := false
	for _, b := range snap.Buses {
		if b.Name == "music" {
			foundMusicBus = true
		}
	}
	if !foundMusicBus {
		t.Fatalf("DebugSnapshot missing music bus: %+v", snap.Buses)
	}

	// After dialogue finishes, music returns to full volume.
	h.app.Advance(500 * time.Millisecond)
	if !near(exploreSound.Playbacks[0].Volume, 1) {
		t.Fatalf("unducked interactive music volume = %v, want 1", exploreSound.Playbacks[0].Volume)
	}
}

func TestInteractiveScheduledPauseKeepsBarAlignmentWithAudio(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120, // 500ms/beat, 2s/bar
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.wav", Loop: true},
			{Name: "combat", Source: "music/combat.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/explore.wav": 4 * time.Second,
		"asset:music/combat.wav":  4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	var beats []int
	im.OnBeat(func(b int) { beats = append(beats, b) })
	start := audio.Now(h.cx)
	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	// Advance 500ms (beat 1), then pause for 3s: the scheduled explore playback runs on in silence, so the musical clock runs with it.
	h.app.Advance(500 * time.Millisecond)
	h.mixer.SetPaused(true)
	h.app.Advance(3 * time.Second)
	if beat := im.Beat(); !(math.Abs(beat-7) <= 1e-2) {
		t.Fatalf("Beat() while paused = %v, want 7 (in step with the silent audio)", beat)
	}
	if !slices.Equal(beats, []int{0, 1}) {
		t.Fatalf("OnBeat while paused = %v, want only [0 1] delivered before the pause", beats)
	}

	// A bar-synced switch requested while paused lands on the audio's next downbeat (bar 2, 4s after start), pre-scheduled in silence.
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	combatSound := findSound(t, h.app, "asset:music/combat.wav")
	if len(combatSound.Plays) != 1 || !combatSound.Plays[0].StartAt.Equal(start.Add(4*time.Second)) {
		t.Fatalf("combat plays = %+v, want one scheduled at start+4s", combatSound.Plays)
	}
	if combatSound.Playbacks[0].Volume != 0 {
		t.Fatalf("pre-scheduled combat volume while paused = %v, want 0", combatSound.Playbacks[0].Volume)
	}
	h.app.Advance(400 * time.Millisecond)
	if im.CurrentClip() != "explore" {
		t.Fatalf("before bar 2: current=%q, want explore", im.CurrentClip())
	}
	h.app.Advance(150 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after bar 2: current=%q, want combat", im.CurrentClip())
	}

	// Resume: combat is heard at full volume and beat callbacks continue from the audio's position without replaying the silent beats.
	h.mixer.SetPaused(false)
	h.app.Settle()
	if !near(combatSound.Playbacks[0].Volume, 1) {
		t.Fatalf("combat volume after resume = %v, want 1", combatSound.Playbacks[0].Volume)
	}
	h.app.Advance(500 * time.Millisecond)
	if !slices.Equal(beats, []int{0, 1, 9}) {
		t.Fatalf("OnBeat after resume = %v, want [0 1 9]", beats)
	}
}

func TestInteractivePlayerPauseFreezesAndResumePreservesBarAlignment(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120, // 500ms/beat, 2s/bar
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.m4a", Loop: true},
			{Name: "combat", Source: "music/combat.m4a", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionBar},
		},
	}
	h := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/explore.m4a": time.Minute,
		"asset:music/combat.m4a":  time.Minute,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	// Advance 500ms (1 beat into bar 0), then pause for 3s: audio.Player pauses, and so does the musical clock.
	h.app.Advance(500 * time.Millisecond)
	h.mixer.SetPaused(true)
	h.app.Advance(3 * time.Second)

	// Request bar-synced switch while paused: it must stay pending and not fire while paused.
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(3 * time.Second)
	if im.CurrentClip() != "explore" || im.PendingClip() != "combat" {
		t.Fatalf("while paused after SwitchTo: current=%q pending=%q, want explore/combat", im.CurrentClip(), im.PendingClip())
	}
	if players := findPlayers(h.app, "asset:music/combat.m4a"); len(players) != 0 {
		t.Fatalf("combat started while paused: %d players", len(players))
	}

	// Resume: 1.5s remaining until bar 1.
	h.mixer.SetPaused(false)
	h.app.Advance(1400 * time.Millisecond)
	if im.CurrentClip() != "explore" {
		t.Fatalf("before remaining bar time: current=%q, want explore", im.CurrentClip())
	}
	h.app.Advance(150 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after remaining bar time: current=%q, want combat", im.CurrentClip())
	}
}

func TestInteractiveScheduledPauseKeepsStingerAndPlaylistInStep(t *testing.T) {
	// 1. A stinger keeps playing in silence while paused, so its handoff to combat happens when the stinger's audio ends.
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.wav", Loop: true},
			{Name: "sting", Source: "music/sting.wav"},
			{Name: "combat", Source: "music/combat.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionImmediate, Via: "sting"},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/explore.wav": 4 * time.Second,
		"asset:music/sting.wav":   1 * time.Second,
		"asset:music/combat.wav":  4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	if im.CurrentClip() != "sting" {
		t.Fatalf("current = %q, want sting", im.CurrentClip())
	}
	h.app.Advance(200 * time.Millisecond)
	h.mixer.SetPaused(true)
	h.app.Advance(700 * time.Millisecond)
	if im.CurrentClip() != "sting" {
		t.Fatalf("before the stinger's audio ends: current=%q, want sting", im.CurrentClip())
	}
	h.app.Advance(150 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after the stinger's audio ends while paused: current=%q, want combat", im.CurrentClip())
	}
	combatSound := findSound(t, h.app, "asset:music/combat.wav")
	live := combatSound.Playbacks[len(combatSound.Playbacks)-1]
	if live.Ended || live.Volume != 0 {
		t.Fatalf("combat while paused: %+v, want live and silent", live)
	}
	h.mixer.SetPaused(false)
	h.app.Settle()
	if live.Ended || !near(live.Volume, 1) {
		t.Fatalf("combat after resume: %+v, want live at volume 1", live)
	}

	// 2. A playlist keeps advancing on the audio's timeline while paused.
	plPiece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "t1", Source: "music/t1.wav"},
			{Name: "t2", Source: "music/t2.wav"},
		},
		Playlist: &sound.MusicPlaylist{Order: sound.PlaylistLinear, Crossfade: 0},
	}
	h2 := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/t1.wav": 2 * time.Second,
		"asset:music/t2.wav": 2 * time.Second,
	})
	im2 := h2.mixer.Interactive("music", plPiece)
	h2.app.Settle()
	if err := im2.PlayPlaylist(); err != nil {
		t.Fatal(err)
	}
	h2.app.Advance(500 * time.Millisecond)
	h2.mixer.SetPaused(true)
	h2.app.Advance(1400 * time.Millisecond)
	if im2.CurrentClip() != "t1" {
		t.Fatalf("before t1's audio ends: current=%q, want t1", im2.CurrentClip())
	}
	h2.app.Advance(150 * time.Millisecond)
	if im2.CurrentClip() != "t2" {
		t.Fatalf("after t1's audio ends while paused: current=%q, want t2", im2.CurrentClip())
	}
	h2.mixer.SetPaused(false)
	h2.app.Advance(2000 * time.Millisecond)
	if im2.CurrentClip() != "t1" {
		t.Fatalf("after t2's audio ends: current=%q, want t1", im2.CurrentClip())
	}
}

func TestInteractivePlayerPauseFreezesStingerAndPlaylistAutoAdvance(t *testing.T) {
	// 1. Pause mid-stinger must freeze the stinger -> combat handoff while audio.Player is paused.
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "explore", Source: "music/explore.m4a", Loop: true},
			{Name: "sting", Source: "music/sting.m4a"},
			{Name: "combat", Source: "music/combat.m4a", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "explore", To: "combat", At: sound.TransitionImmediate, Via: "sting"},
		},
	}
	h := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/explore.m4a": 4 * time.Second,
		"asset:music/sting.m4a":   1 * time.Second,
		"asset:music/combat.m4a":  4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	if err := im.Play("explore"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	if im.CurrentClip() != "sting" {
		t.Fatalf("current = %q, want sting", im.CurrentClip())
	}
	h.app.Advance(200 * time.Millisecond)
	h.mixer.SetPaused(true)
	h.app.Advance(3 * time.Second)
	if im.CurrentClip() != "sting" {
		t.Fatalf("stinger handed off while paused: current=%q, want sting", im.CurrentClip())
	}
	// Resume: 800ms remaining.
	h.mixer.SetPaused(false)
	h.app.Advance(700 * time.Millisecond)
	if im.CurrentClip() != "sting" {
		t.Fatalf("before remaining stinger time: current=%q, want sting", im.CurrentClip())
	}
	h.app.Advance(150 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after remaining stinger time: current=%q, want combat", im.CurrentClip())
	}

	// 2. Pause mid-playlist track must freeze auto-advance.
	plPiece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "t1", Source: "music/t1.m4a"},
			{Name: "t2", Source: "music/t2.m4a"},
		},
		Playlist: &sound.MusicPlaylist{Order: sound.PlaylistLinear, Crossfade: 0},
	}
	h2 := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/t1.m4a": 2 * time.Second,
		"asset:music/t2.m4a": 2 * time.Second,
	})
	im2 := h2.mixer.Interactive("music", plPiece)
	h2.app.Settle()
	if err := im2.PlayPlaylist(); err != nil {
		t.Fatal(err)
	}
	h2.app.Advance(500 * time.Millisecond)
	h2.mixer.SetPaused(true)
	h2.app.Advance(5 * time.Second)
	if im2.CurrentClip() != "t1" {
		t.Fatalf("playlist advanced while paused: current=%q, want t1", im2.CurrentClip())
	}
	h2.mixer.SetPaused(false)
	h2.app.Advance(1400 * time.Millisecond)
	if im2.CurrentClip() != "t1" {
		t.Fatalf("before remaining playlist time: current=%q, want t1", im2.CurrentClip())
	}
	h2.app.Advance(150 * time.Millisecond)
	if im2.CurrentClip() != "t2" {
		t.Fatalf("after remaining playlist time: current=%q, want t2", im2.CurrentClip())
	}
}

func TestInteractiveCancelBackToCurrentRestoresContinuation(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120, // 2s/bar
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "intro", Source: "music/intro.wav", Next: "main"},
			{Name: "main", Source: "music/main.wav", Loop: true},
			{Name: "combat", Source: "music/combat.wav", Loop: true},
			{Name: "calm", Source: "music/calm.wav", Loop: true},
			{Name: "sting", Source: "music/sting.wav"},
		},
		Transitions: []sound.MusicTransition{
			{From: "main", To: "combat", At: sound.TransitionImmediate, Via: "sting"},
		},
	}
	durations := map[string]time.Duration{
		"asset:music/intro.wav":  3 * time.Second,
		"asset:music/main.wav":   4 * time.Second,
		"asset:music/combat.wav": 4 * time.Second,
		"asset:music/calm.wav":   4 * time.Second,
		"asset:music/sting.wav":  1 * time.Second,
	}

	// 1. A non-looping clip's Next survives a queued switch that is cancelled by switching back to it.
	h := startInteractiveHarness(t, playsScheduledAudio, durations)
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	if err := im.Play("intro"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(500 * time.Millisecond)
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchTo("calm"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchTo("intro"); err != nil {
		t.Fatal(err)
	}
	if im.PendingClip() != "" {
		t.Fatalf("pending after switching back to intro = %q, want none", im.PendingClip())
	}
	h.app.Advance(2600 * time.Millisecond)
	if im.CurrentClip() != "main" {
		t.Fatalf("after intro ends: current=%q, want main (intro's Next)", im.CurrentClip())
	}

	// 2. A stinger's handoff to its destination survives a cancelled switch back to the stinger.
	if err := im.SwitchTo("combat"); err != nil {
		t.Fatal(err)
	}
	if im.CurrentClip() != "sting" {
		t.Fatalf("current = %q, want sting", im.CurrentClip())
	}
	h.app.Advance(200 * time.Millisecond)
	if err := im.SwitchTo("calm"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchTo("sting"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(900 * time.Millisecond)
	if im.CurrentClip() != "combat" {
		t.Fatalf("after sting ends: current=%q, want combat (sting's destination)", im.CurrentClip())
	}

	// 3. Playlist auto-advance survives a cancelled switch back to the current track.
	plPiece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "t1", Source: "music/t1.wav"},
			{Name: "t2", Source: "music/t2.wav"},
		},
		Playlist: &sound.MusicPlaylist{Order: sound.PlaylistLinear},
	}
	h2 := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/t1.wav": 3 * time.Second,
		"asset:music/t2.wav": 3 * time.Second,
	})
	im2 := h2.mixer.Interactive("music", plPiece)
	h2.app.Settle()
	if err := im2.PlayPlaylist(); err != nil {
		t.Fatal(err)
	}
	h2.app.Advance(500 * time.Millisecond)
	if err := im2.SwitchTo("t2"); err != nil {
		t.Fatal(err)
	}
	if err := im2.SwitchTo("t1"); err != nil {
		t.Fatal(err)
	}
	h2.app.Advance(2600 * time.Millisecond)
	if im2.CurrentClip() != "t2" {
		t.Fatalf("after t1 ends: current=%q, want t2 (playlist advance)", im2.CurrentClip())
	}
}

func TestInteractivePlaylistBeatsMonotonicAndSmallShuffle(t *testing.T) {
	// Monotonic OnBeat across playlist track boundaries.
	piece := sound.MusicPiece{
		BPM:         120, // 500ms/beat
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "t1", Source: "music/t1.wav"},
			{Name: "t2", Source: "music/t2.wav"},
		},
		Playlist: &sound.MusicPlaylist{Order: sound.PlaylistShuffle, Crossfade: 0.5, Seed: 7},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/t1.wav": 2 * time.Second,
		"asset:music/t2.wav": 2 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	var beats []int
	im.OnBeat(func(b int) { beats = append(beats, b) })
	if err := im.PlayPlaylist(); err != nil {
		t.Fatal(err)
	}
	// Advance 4.5s (3 track boundaries at 1.5s each = 9 beats: 0..9).
	prevBeat := im.Beat()
	for range 9 {
		h.app.Advance(500 * time.Millisecond)
		cur := im.Beat()
		if !(cur >= prevBeat-1e-6) {
			t.Fatalf("Beat() moved backwards across playlist advance: %v -> %v", prevBeat, cur)
		}
		prevBeat = cur
	}
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	if !slices.Equal(beats, want) {
		t.Fatalf("playlist beats = %v, want %v", beats, want)
	}

	// 1-track shuffle playlist must not panic and loops cleanly.
	onePiece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips:       []sound.MusicClip{{Name: "solo", Source: "music/solo.wav"}},
		Playlist:    &sound.MusicPlaylist{Order: sound.PlaylistShuffle, Seed: 1},
	}
	h1 := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/solo.wav": 1 * time.Second,
	})
	im1 := h1.mixer.Interactive("music", onePiece)
	h1.app.Settle()
	if err := im1.PlayPlaylist(); err != nil {
		t.Fatal(err)
	}
	h1.app.Advance(2500 * time.Millisecond)
	if im1.CurrentClip() != "solo" {
		t.Fatalf("1-track playlist current = %q, want solo", im1.CurrentClip())
	}
}

type badTiming struct{}

func (badTiming) Time(float64) time.Duration { return time.Second }
func (badTiming) Beat(time.Duration) float64 { return math.Inf(1) }
func (badTiming) Bar(float64) (int, float64) { return 0, math.NaN() }
func (badTiming) BeatsPerBar(float64) int    { return 0 }

func TestInteractiveReentrancyCancelClipEndAndEdgeGuards(t *testing.T) {
	// 1. Nil receiver safety.
	var nilIM *sound.InteractiveMusic
	nilIM.Stop(0)
	nilIM.Close()
	nilIM.SetStemVolume("a", 0, 0.5)
	nilIM.FadeStemVolume("a", 0, 0.5, time.Second)
	_ = nilIM.StemVolume("a", 0)
	_ = nilIM.CurrentClip()
	_ = nilIM.PendingClip()
	_ = nilIM.Playing()
	_ = nilIM.Beat()
	_, _ = nilIM.Bar()
	_ = nilIM.Blocked()
	_ = nilIM.PlaylistOrder()
	if err := nilIM.Play("a"); err == nil {
		t.Fatal("expected error calling Play on nil receiver")
	}

	// 2. Re-entrant Play and Close inside OnBeat/OnBar callbacks.
	piece := sound.MusicPiece{
		BPM:         float32(math.NaN()), // falls back to 120 BPM
		BeatsPerBar: -3,                  // falls back to 4
		Clips: []sound.MusicClip{
			{Name: "a", Source: "music/a.wav", Loop: true},
			{Name: "b", Source: "music/b.wav", Loop: true},
			{Name: "empty"},
			{Name: "badnext", Source: "music/a.wav", Next: "missing"},
		},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/a.wav": 2 * time.Second,
		"asset:music/b.wav": 2 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()

	if err := im.Play("empty"); err == nil {
		t.Fatal("expected error for clip with no source or stems")
	}
	// Non-looping clip with invalid Next must not panic when it ends.
	if err := im.Play("badnext"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(2500 * time.Millisecond)

	// Re-entrant Play("b") inside OnBeat(2) must not fire stale callbacks or corrupt beat state.
	var gotBeats []int
	im.OnBeat(func(beat int) {
		gotBeats = append(gotBeats, beat)
		if beat == 2 && im.CurrentClip() == "a" {
			_ = im.Play("b")
		}
	})
	if err := im.Play("a"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(1 * time.Second) // hits beat 2, switches to b (fires beat 0 of b)
	if im.CurrentClip() != "b" {
		t.Fatalf("after re-entrant Play in OnBeat: current=%q, want b", im.CurrentClip())
	}
	// Bad custom timing returning +Inf/NaN must never infinite-loop or panic.
	im.SetTiming(badTiming{})
	h.app.Advance(500 * time.Millisecond)
	_ = im.SwitchToWith("a", sound.MusicTransition{At: sound.TransitionBar, FadeOut: 1e30, FadeIn: float32(math.NaN())})

	// Re-entrant Close inside OnBeat during Mixer.apply (resume) must not panic or corrupt slice. Only audio.Player clips freeze their clock while paused, so this runs on the player path.
	hClose := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/a.m4a": time.Minute,
	})
	imClose := hClose.mixer.Interactive("music", sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips:       []sound.MusicClip{{Name: "a", Source: "music/a.m4a", Loop: true}},
	})
	hClose.app.Settle()
	hClose.mixer.SetPaused(true)
	if err := imClose.Play("a"); err != nil {
		t.Fatal(err)
	}
	imClose.OnBeat(func(int) {
		imClose.Close()
	})
	hClose.mixer.SetPaused(false)
	if imClose.Playing() {
		t.Fatal("expected imClose to be stopped after Close inside OnBeat")
	}

	// 3. Cancelling clipEnd transition on unknown-duration looping player restores SetLoop(true).
	hPlayer := startInteractiveHarness(t, playsAudio, map[string]time.Duration{
		"asset:music/a.m4a": time.Minute,
		"asset:music/b.m4a": time.Minute,
	})
	imP := hPlayer.mixer.Interactive("music", sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "a", Source: "music/a.m4a", Loop: true},
			{Name: "b", Source: "music/b.m4a", Loop: true},
		},
		Transitions: []sound.MusicTransition{
			{From: "a", To: "b", At: sound.TransitionClipEnd},
		},
	})
	if err := imP.Play("a"); err != nil {
		t.Fatal(err)
	}
	// Request clipEnd before OnLoad delivers duration: waitForEnd disables looping.
	if err := imP.SwitchTo("b"); err != nil {
		t.Fatal(err)
	}
	hPlayer.app.Settle()
	players := findPlayers(hPlayer.app, "asset:music/a.m4a")
	if len(players) != 1 {
		t.Fatalf("expected 1 player for a, got %d", len(players))
	}
	if players[0].Loop {
		t.Fatal("expected player loop disabled while waiting for clipEnd")
	}
	// Cancel by switching back to a: loop MUST be restored!
	if err := imP.SwitchTo("a"); err != nil {
		t.Fatal(err)
	}
	hPlayer.app.Settle()
	if !players[0].Loop {
		t.Fatal("player loop was not restored after cancelling clipEnd switch")
	}
}

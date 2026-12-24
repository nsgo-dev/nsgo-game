package sound_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// livePlaybacks counts the playbacks of every sound the platform decoded that have not ended.
func livePlaybacks(app *nsgotest.App) int {
	n := 0
	for _, s := range app.Sounds {
		for _, p := range s.Playbacks {
			if !p.Ended {
				n++
			}
		}
	}
	return n
}

// startCueSounds starts an app with a mixer and loads one second long sounds from uris, in order.
func startCueSounds(t *testing.T, uris ...string) (*nsgotest.App, *sound.Mixer, []*audio.Sound) {
	t.Helper()
	var mixer *sound.Mixer
	sounds := make([]*audio.Sound, len(uris))
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "cue.limit")
		for i, uri := range uris {
			audio.LoadSound(cx, audio.Source{URI: uri}, func(s *audio.Sound, err error) {
				if err != nil {
					t.Errorf("load %s: %v", uri, err)
					return
				}
				sounds[i] = s
			})
		}
		return core.View{}
	}, nsgotest.Environment(playsAudio), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{}
		for _, uri := range uris {
			a.AudioDurations[uri] = time.Second
		}
	})
	app.Settle()
	for i, s := range sounds {
		if s == nil {
			t.Fatalf("sound %s did not load", uris[i])
		}
	}
	return app, mixer, sounds
}

// A cue's Limit caps the voices of all its variants together, whether the cue or the variant effects start them, and the newest play.
func TestCueLimitCapsAllVariantsTogether(t *testing.T) {
	uris := []string{"asset:step0.wav", "asset:step1.wav", "asset:step2.wav", "asset:step3.wav"}
	app, mixer, sounds := startCueSounds(t, uris...)

	cue := mixer.Cue("effects", 4, 9, sound.CueOptions{Limit: 4}, sounds...)
	if got := cue.Limit(); got != 4 {
		t.Fatalf("Limit = %d, want 4", got)
	}
	var picks []sound.CuePick
	for i := range 24 {
		var pick sound.CuePick
		var ok bool
		if i%3 == 2 {
			// A variant's effect played directly, as a scene emitter does, counts too.
			pick = cue.Pick()
			ok = pick.Clip.Effect.Play(audio.Voice{Volume: 1})
		} else {
			pick, ok = cue.Play()
		}
		if !ok {
			t.Fatalf("play %d did not play", i)
		}
		picks = append(picks, pick)
		app.Settle()
		if n := livePlaybacks(app); n > 4 {
			t.Fatalf("after play %d, %d voices play, want at most 4", i, n)
		}
	}
	if n := livePlaybacks(app); n != 4 {
		t.Fatalf("%d voices play after the burst, want 4", n)
	}
	// The four still playing are the newest four.
	wantLive := map[string]int{}
	for _, pick := range picks[len(picks)-4:] {
		wantLive[uris[pick.Index]]++
	}
	for _, s := range app.Sounds {
		live := 0
		for _, p := range s.Playbacks {
			if !p.Ended {
				live++
			}
		}
		if live != wantLive[s.Source.URI] {
			t.Fatalf("%s has %d voices playing, want %d (the newest four picks)", s.Source.URI, live, wantLive[s.Source.URI])
		}
	}

	// Without a shared Limit, each variant keeps its own limit only.
	cue.Stop()
	app.Settle()
	own := mixer.Cue("effects", 2, 9, sound.CueOptions{}, sounds...)
	if own.Limit() != 0 {
		t.Fatalf("Limit = %d, want 0", own.Limit())
	}
	for range 16 {
		own.Play()
	}
	app.Settle()
	if n := livePlaybacks(app); n != 8 {
		t.Fatalf("%d voices play with a per-variant limit of 2 and 4 variants, want 8", n)
	}
}

// Effects loaded after the cue is built join its Limit through SetEffect and JoinLimit, and a replaced effect leaves it.
func TestCueSetEffectAndJoinLimit(t *testing.T) {
	uris := []string{"asset:a.wav", "asset:b.wav", "asset:c.wav", "asset:d.wav"}
	app, mixer, sounds := startCueSounds(t, uris...)

	cue := sound.NewCue(3, sound.CueOptions{Clips: namedClips("a", "b"), Limit: 2})
	a := mixer.Effect(sounds[0], "effects", 0)
	b := mixer.Effect(sounds[1], "effects", 0)
	trimmed := mixer.Effect(sounds[2], "effects", 0)
	cue.SetEffect(0, a)
	cue.SetEffect(1, b)
	cue.SetEffect(5, b) // out of range: ignored
	cue.JoinLimit(trimmed)
	for _, eff := range []*sound.Effect{a, b, trimmed, a, b} {
		eff.Play(audio.Voice{Volume: 1})
		app.Settle()
		if n := livePlaybacks(app); n > 2 {
			t.Fatalf("%d voices play, want at most 2", n)
		}
	}

	// Replacing clip 0's effect takes a out of the limit: its voices no longer count, nor are they stopped.
	cue.Stop()
	trimmed.Stop()
	app.Settle()
	d := mixer.Effect(sounds[3], "effects", 0)
	cue.SetEffect(0, d)
	for range 3 {
		a.Play(audio.Voice{Volume: 1})
	}
	d.Play(audio.Voice{Volume: 1})
	b.Play(audio.Voice{Volume: 1})
	app.Settle()
	if n := livePlaybacks(app); n != 5 {
		t.Fatalf("%d voices play, want 5 (3 of the replaced effect and 2 within the limit)", n)
	}
}

func TestCueSequentialPicksInOrder(t *testing.T) {
	cue := sound.NewCue(11, sound.CueOptions{
		Clips:      namedClips("a", "b", "c"),
		Weights:    []float64{0, 5, 1},
		Sequential: true,
		PitchMin:   0.9,
		PitchMax:   1.1,
	})
	var got []int
	for range 7 {
		pick := cue.Pick()
		if !(pick.Pitch >= 0.9) || !(pick.Pitch <= 1.1) {
			t.Fatalf("pitch %v outside [0.9, 1.1]", pick.Pitch)
		}
		got = append(got, pick.Index)
	}
	if want := []int{0, 1, 2, 0, 1, 2, 0}; !slices.Equal(got, want) {
		t.Fatalf("sequential picks = %v, want %v", got, want)
	}
	cue.Reset(11)
	if pick := cue.Pick(); pick.Index != 0 {
		t.Fatalf("pick after Reset = %d, want 0", pick.Index)
	}
}

// Close closes every clip's effect, so the cue plays nothing more and its sounds unload.
func TestCueCloseClosesClipEffects(t *testing.T) {
	app, mixer, sounds := startCueSounds(t, "asset:x.wav", "asset:y.wav")
	cue := mixer.Cue("effects", 0, 1, sound.CueOptions{Limit: 1}, sounds...)
	cue.Close()
	app.Settle()
	for _, s := range app.Sounds {
		if !s.Unloaded {
			t.Fatalf("%s still loaded after Close", s.Source.URI)
		}
	}
	if _, ok := cue.Play(); ok {
		t.Fatal("closed cue played")
	}
}

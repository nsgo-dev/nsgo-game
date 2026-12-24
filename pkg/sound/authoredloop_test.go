package sound_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestPlayAuthoredLoopUsesTheManifestsLoop plays a compressed sound by URI and as embedded bytes at the loop its manifest registered, and an unregistered one whole (#5061).
func TestPlayAuthoredLoopUsesTheManifestsLoop(t *testing.T) {
	const uri = "asset:music/authored-5061.m4a"
	data := []byte("not a wav: authored-5061")
	start, end := 2*time.Second, 6*time.Second
	sound.RegisterAuthoredLoop(uri, audio.Source{Data: data}, start, end)

	for _, path := range []string{uri, "music/authored-5061.m4a"} {
		if s, e, ok := sound.AuthoredLoop(path); !ok || s != start || e != end {
			t.Errorf("AuthoredLoop(%q) = %v, %v, %v", path, s, e, ok)
		}
	}
	if _, _, ok := sound.AuthoredLoop("music/other-5061.m4a"); ok {
		t.Error("AuthoredLoop found a loop nobody registered")
	}
	sound.RegisterAuthoredLoop("asset:empty-5061.m4a", audio.Source{}, end, start)
	if _, _, ok := sound.AuthoredLoop("empty-5061.m4a"); ok {
		t.Error("a loop ending before it starts was recorded")
	}

	for _, tc := range []struct {
		name       string
		src        audio.Source
		start, end time.Duration
	}{
		{"uri", audio.Source{URI: uri}, start, end},
		{"embedded", audio.Source{Data: data}, start, end},
		{"unregistered", audio.Source{URI: "asset:music/other-5061.m4a"}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := startMixed(t, func(a *nsgotest.App) {
				a.AudioDurations[uri] = 10 * time.Second
				a.AudioDurations[string(data)] = 10 * time.Second
			})
			m.music.PlayAuthoredLoop(tc.src, 0)
			p := m.player(t, 0)
			if !p.Loop || p.LoopStart != tc.start || p.LoopEnd != tc.end {
				t.Fatalf("player loops %v from %v to %v, want %v to %v", p.Loop, p.LoopStart, p.LoopEnd, tc.start, tc.end)
			}
			if tc.end == 0 {
				return
			}
			// 7s in, the first pass has returned once from 6s to 2s.
			m.app.Advance(7 * time.Second)
			if p.Position != 3*time.Second {
				t.Fatalf("position after 7s = %v, want 3s", p.Position)
			}
		})
	}
}

// TestInteractiveUsesTheManifestsLoop checks that a looping clip without a region of its own repeats the loop the manifest recorded for its compressed source (#5061).
func TestInteractiveUsesTheManifestsLoop(t *testing.T) {
	const uri = "asset:music/clip-5061.m4a"
	sound.RegisterAuthoredLoop(uri, audio.Source{URI: uri}, 250*time.Millisecond, 750*time.Millisecond)
	h := startInteractiveHarness(t, core.Environment{Audio: true}, nil)
	im := h.mixer.InteractiveWith("music", sound.MusicPiece{BPM: 120, BeatsPerBar: 4, Clips: []sound.MusicClip{{Name: "level", Loop: true, Stems: []string{"level.m4a"}}}}, sound.InteractiveOptions{
		ResolveSource: func(string) audio.Source { return audio.Source{URI: uri} },
	})
	if err := im.Play("level"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	if len(h.app.Players) != 1 {
		t.Fatalf("%d players, want 1", len(h.app.Players))
	}
	if p := h.app.Players[0]; p.LoopStart != 250*time.Millisecond || p.LoopEnd != 750*time.Millisecond {
		t.Fatalf("clip loops %v to %v, want 250ms to 750ms", p.LoopStart, p.LoopEnd)
	}
}

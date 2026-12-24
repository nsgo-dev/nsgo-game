package sound_test

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/audioconv"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// loopRegionPiece is a two-stem level whose 2s intro leads into an 8s loop body, and a longer level on the same bar grid of 2s bars.
func loopRegionPiece(at sound.TransitionAt, enter sound.TransitionEnter) sound.MusicPiece {
	return sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "calm", Stems: []string{"music/calm_drums.wav", "music/calm_lead.wav"}, Loop: true, LoopStart: 2, LoopEnd: 10},
			{Name: "tense", Source: "music/tense.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{{From: "calm", To: "tense", At: at, Enter: enter}, {From: "tense", To: "calm", At: at, Enter: enter}},
	}
}

var loopRegionDurations = map[string]time.Duration{
	"asset:music/calm_drums.wav": 12 * time.Second,
	"asset:music/calm_lead.wav":  12 * time.Second,
	"asset:music/tense.wav":      20 * time.Second,
}

// TestInteractiveLoopRegionReachesEveryStem checks that both stems of a clip with a loop region are played with it, scheduled and through audio.Player, where the first pass runs from 0 to the loop end and the next from the loop start, while the beat count goes on (#5065).
func TestInteractiveLoopRegionReachesEveryStem(t *testing.T) {
	stems := []string{"asset:music/calm_drums.wav", "asset:music/calm_lead.wav"}
	t.Run("scheduled", func(t *testing.T) {
		// Stems within audio's 5s limit for a decoded sound, past which a clip plays through audio.Player.
		h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{stems[0]: 4 * time.Second, stems[1]: 4 * time.Second, "asset:music/tense.wav": 4 * time.Second})
		piece := loopRegionPiece(sound.TransitionBar, sound.EnterStart)
		piece.Clips[0].LoopStart, piece.Clips[0].LoopEnd = 1, 3
		im := h.mixer.Interactive("music", piece)
		h.app.Settle()
		if err := im.Play("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Settle()
		for _, uri := range stems {
			s := findSound(t, h.app, uri)
			if len(s.Plays) != 1 || !s.Plays[0].Loop || s.Plays[0].LoopStart != time.Second || s.Plays[0].LoopEnd != 3*time.Second {
				t.Fatalf("%s plays = %+v, want one looping 1s to 3s", uri, s.Plays)
			}
		}
	})
	t.Run("player", func(t *testing.T) {
		h := startInteractiveHarness(t, core.Environment{Audio: true}, loopRegionDurations)
		im := h.mixer.Interactive("music", loopRegionPiece(sound.TransitionBar, sound.EnterStart))
		h.app.Settle()
		var beats []int
		im.OnBeat(func(b int) { beats = append(beats, b) })
		if err := im.Play("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Settle()
		for _, step := range []struct{ advance, want time.Duration }{{9 * time.Second, 9 * time.Second}, {2500 * time.Millisecond, 3500 * time.Millisecond}, {7 * time.Second, 2500 * time.Millisecond}} {
			h.app.Advance(step.advance)
			for _, uri := range stems {
				p := onePlayer(t, h.app, uri)
				if !p.Loop || p.LoopStart != 2*time.Second || p.LoopEnd != 10*time.Second || p.Position != step.want {
					t.Fatalf("%s loop %v from %v to %v at %v, want 2s to 10s at %v", uri, p.Loop, p.LoopStart, p.LoopEnd, p.Position, step.want)
				}
			}
		}
		nearBeat(t, im, 37)
		contiguousBeats(t, beats)
	})
}

// TestInteractiveLoopRegionStreams checks that the software streamed path plays the region too: the frames past its end are never heard, and its start recurs every region length (#5065).
func TestInteractiveLoopRegionStreams(t *testing.T) {
	var mixer *sound.Mixer
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "sound")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}))
	if err := mixer.EnableSoftwareOutput(sound.SoftwareOutputOptions{
		SampleRate: 48000,
		Channels:   2,
		OpenOutput: func(*core.Scope, audio.OutputConfig) (sound.PCMOutput, error) { return noopPCMOutput{}, nil },
	}); err != nil {
		t.Fatal(err)
	}
	// 20ms of intro, a 60ms body opening with a louder 5ms marker, and a tail louder still.
	wav := authoredWAV(t, 48000, 4800, nil, func(f int) float64 {
		switch {
		case f >= 3840:
			return 0.4
		case f >= 960 && f < 1200:
			return 0.2
		}
		return 0.05
	})
	im := mixer.InteractiveWith("music", sound.MusicPiece{
		BPM: 120, BeatsPerBar: 4,
		Clips: []sound.MusicClip{{Name: "level", Stems: []string{"a.wav", "b.wav"}, Loop: true, LoopStart: 0.02, LoopEnd: 0.08}},
	}, sound.InteractiveOptions{OpenStream: func(string) (sound.AudioStream, error) { return sound.OpenStream(bytes.NewReader(wav)) }})
	defer im.Close()
	if err := im.Play("level"); err != nil {
		t.Fatal(err)
	}
	// The stream decodes on its own goroutine, so frames rendered before it has any are silent; the clip itself never is.
	var heard []float32
	buf := make([]float32, 256*2)
	for deadline := time.Now().Add(20 * time.Second); len(heard) < 14400 && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		mixer.RenderSoftware(buf)
		for i := 0; i < len(buf); i += 2 {
			if buf[i] != 0 {
				heard = append(heard, buf[i])
			}
		}
	}
	if len(heard) < 14400 {
		t.Fatalf("heard %d frames, want 14400", len(heard))
	}
	quiet := heard[600]
	var marks []int
	for i := 601; i < len(heard); i++ {
		if !(heard[i] <= quiet*6) {
			t.Fatalf("frame %d is %v against %v in the intro: the audio past the loop end plays", i, heard[i], quiet)
		}
		if heard[i-1] <= quiet*2.5 && heard[i] > quiet*2.5 {
			marks = append(marks, i)
		}
	}
	if len(marks) < 4 {
		t.Fatalf("the loop start is heard at %v, want at least four passes", marks)
	}
	for i := 1; i < len(marks); i++ {
		if d := marks[i] - marks[i-1]; d < 2878 || d > 2882 {
			t.Fatalf("the loop start is heard at %v, want every 2880 frames", marks)
		}
	}
}

// TestInteractiveLoopRegionTransitions checks where transitions requested during the second pass of a loop region land: the next bar and clip end of the loop body, and in the destination the bar reached inside that body, also when it is the destination that has the region (#5065).
func TestInteractiveLoopRegionTransitions(t *testing.T) {
	start := func(t *testing.T, piece sound.MusicPiece, clip string) (*interactiveHarness, *sound.InteractiveMusic) {
		t.Helper()
		h := startInteractiveHarness(t, core.Environment{Audio: true}, loopRegionDurations)
		im := h.mixer.Interactive("music", piece)
		h.app.Settle()
		if err := im.Play(clip); err != nil {
			t.Fatal(err)
		}
		h.app.Settle()
		return h, im
	}
	switchTo := func(t *testing.T, h *interactiveHarness, im *sound.InteractiveMusic, clip, uri string, wait, want time.Duration) {
		t.Helper()
		if err := im.SwitchTo(clip); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(wait - 100*time.Millisecond)
		if im.CurrentClip() == clip {
			t.Fatalf("%s plays before its switch point", clip)
		}
		h.app.Advance(100 * time.Millisecond)
		if im.CurrentClip() != clip {
			t.Fatalf("CurrentClip = %q, want %s", im.CurrentClip(), clip)
		}
		if p := onePlayer(t, h.app, uri); p.Position != want || !p.Playing {
			t.Fatalf("%s entered at %v (playing %v), want %v", clip, p.Position, p.Playing, want)
		}
	}
	for _, tc := range []struct {
		name       string
		at         sound.TransitionAt
		enter      sound.TransitionEnter
		wait, want time.Duration
	}{
		// 12.5s in, calm is at 4.5s of its file, in bar 2.
		{"sameBar", sound.TransitionBar, sound.EnterSameBar, 1500 * time.Millisecond, 6 * time.Second},
		{"sameTime", sound.TransitionBeat, sound.EnterSameTime, 500 * time.Millisecond, 5 * time.Second},
		{"clipEnd", sound.TransitionClipEnd, sound.EnterStart, 5500 * time.Millisecond, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, im := start(t, loopRegionPiece(tc.at, tc.enter), "calm")
			// tense's length has to be known for its position to wrap, but 20s never does here.
			h.app.Advance(12500 * time.Millisecond)
			switchTo(t, h, im, "tense", "asset:music/tense.wav", tc.wait, tc.want)
		})
	}
	t.Run("into the region", func(t *testing.T) {
		h, im := start(t, loopRegionPiece(sound.TransitionBar, sound.EnterSameBar), "tense")
		// At 14s, bar 7, calm is four bars into its second pass from 2s: at 6s.
		h.app.Advance(13500 * time.Millisecond)
		switchTo(t, h, im, "calm", "asset:music/calm_drums.wav", 500*time.Millisecond, 6*time.Second)
		if p := onePlayer(t, h.app, "asset:music/calm_lead.wav"); p.Position != 6*time.Second {
			t.Fatalf("the other stem entered at %v, want 6s", p.Position)
		}
		nearBeat(t, im, 28)
	})
	t.Run("pickup", func(t *testing.T) {
		// The body starts on beat 1 and lasts 15 beats, so its second pass ends off the file's bar grid: bars count from the file.
		piece := loopRegionPiece(sound.TransitionBar, sound.EnterStart)
		piece.Clips[0].LoopStart, piece.Clips[0].LoopEnd = 0.5, 8
		h, im := start(t, piece, "calm")
		// 8.2s in, calm is at 0.7s of its file, whose next bar is at 2s.
		h.app.Advance(8200 * time.Millisecond)
		switchTo(t, h, im, "tense", "asset:music/tense.wav", 1300*time.Millisecond, 0)
	})
}

// TestInteractiveUsesAuthoredWAVLoop checks that a looping clip without a region of its own repeats the loop authored into its first source's WAV file on every stem, that its own region wins, and that a clip played once has none (#5065).
func TestInteractiveUsesAuthoredWAVLoop(t *testing.T) {
	authored := authoredWAV(t, 48000, 48000, &audioconv.Loop{Start: 12000, End: 36000}, silence)
	plain := authoredWAV(t, 48000, 48000, nil, silence)
	for _, tc := range []struct {
		name       string
		clip       sound.MusicClip
		start, end time.Duration
	}{
		{"authored", sound.MusicClip{Loop: true}, 250 * time.Millisecond, 750 * time.Millisecond},
		{"own region", sound.MusicClip{Loop: true, LoopEnd: 0.5}, 0, 500 * time.Millisecond},
		{"once", sound.MusicClip{}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startInteractiveHarness(t, core.Environment{Audio: true}, nil)
			tc.clip.Name, tc.clip.Stems = "level", []string{"authored.wav", "plain.wav"}
			im := h.mixer.InteractiveWith("music", sound.MusicPiece{BPM: 120, BeatsPerBar: 4, Clips: []sound.MusicClip{tc.clip}}, sound.InteractiveOptions{
				ResolveSource: func(path string) audio.Source {
					if path == "authored.wav" {
						return audio.Source{Data: authored}
					}
					return audio.Source{Data: plain}
				},
			})
			if err := im.Play("level"); err != nil {
				t.Fatal(err)
			}
			h.app.Settle()
			if len(h.app.Players) != 2 {
				t.Fatalf("%d players, want one per stem", len(h.app.Players))
			}
			for i, p := range h.app.Players {
				if p.LoopStart != tc.start || p.LoopEnd != tc.end {
					t.Errorf("stem %d loops %v to %v, want %v to %v", i, p.LoopStart, p.LoopEnd, tc.start, tc.end)
				}
			}
		})
	}
}

// TestInteractiveLoopRegionOutOfRange checks that loop points the clip cannot honour play its whole length instead of stopping or misplacing it.
func TestInteractiveLoopRegionOutOfRange(t *testing.T) {
	for _, points := range [][2]float64{{math.NaN(), 0}, {-1, -2}, {30, 0}, {0, 99}, {0, math.Inf(1)}} {
		h := startInteractiveHarness(t, core.Environment{Audio: true}, loopRegionDurations)
		piece := loopRegionPiece(sound.TransitionClipEnd, sound.EnterStart)
		piece.Clips[0].LoopStart, piece.Clips[0].LoopEnd = points[0], points[1]
		im := h.mixer.Interactive("music", piece)
		h.app.Settle()
		if err := im.Play("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Settle()
		h.app.Advance(13 * time.Second)
		if p := onePlayer(t, h.app, "asset:music/calm_drums.wav"); p.Position != time.Second {
			t.Errorf("loop points %v: position after 13s of a 12s clip = %v, want 1s", points, p.Position)
		}
		if err := im.SwitchTo("tense"); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(11 * time.Second)
		if im.CurrentClip() != "tense" {
			t.Errorf("loop points %v: the switch at the clip's end did not happen at 24s", points)
		}
	}
}

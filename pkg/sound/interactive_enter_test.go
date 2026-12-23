package sound_test

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func onePlayer(t *testing.T, app *nsgotest.App, uri string) *nsgotest.AudioPlayer {
	t.Helper()
	players := findPlayers(app, uri)
	if len(players) != 1 {
		t.Fatalf("players for %q = %d, want 1", uri, len(players))
	}
	return players[0]
}

func nearBeat(t *testing.T, im *sound.InteractiveMusic, want float64) {
	t.Helper()
	if got := im.Beat(); !(math.Abs(got-want) <= 1e-6) {
		t.Fatalf("Beat() = %v, want %v", got, want)
	}
}

func contiguousBeats(t *testing.T, beats []int) {
	t.Helper()
	for i, b := range beats {
		if b != i {
			t.Fatalf("OnBeat delivered %v, want each beat from 0 once in order", beats)
		}
	}
}

func TestInteractiveSameTimeSwitchKeepsPlaybackPosition(t *testing.T) {
	const doc = `type: music
version: 1
bpm: 120
beatsPerBar: 4
clips:
  - name: calm
    source: music/calm.wav
    loop: true
  - name: tense
    stems:
      - music/tense_drums.wav
      - music/tense_lead.wav
    loop: true
transitions:
  - from: calm
    to: tense
    at: beat
    enter: sameTime
`
	piece, err := resource.ParseAs[*resource.Music]([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/calm.wav":        4 * time.Second,
		"asset:music/tense_drums.wav": 4 * time.Second,
		"asset:music/tense_lead.wav":  4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	var beats []int
	im.OnBeat(func(b int) { beats = append(beats, b) })

	if err := im.Play("calm"); err != nil {
		t.Fatal(err)
	}
	// Mid-loop on calm's second lap: 1.2s into the 4s loop.
	h.app.Advance(5200 * time.Millisecond)
	if err := im.SwitchTo("tense"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	drums := findSound(t, h.app, "asset:music/tense_drums.wav")
	lead := findSound(t, h.app, "asset:music/tense_lead.wav")
	if len(drums.Plays) != 0 || len(lead.Plays) != 0 {
		t.Fatalf("tense scheduled from its start: drums=%+v lead=%+v", drums.Plays, lead.Plays)
	}

	// The next beat is at 5.5s, where calm has reached 1.5s of its loop.
	h.app.Advance(300 * time.Millisecond)
	if im.CurrentClip() != "tense" {
		t.Fatalf("CurrentClip = %q, want tense", im.CurrentClip())
	}
	calm := findSound(t, h.app, "asset:music/calm.wav")
	if !calm.Playbacks[0].Ended {
		t.Fatal("calm kept playing after the switch")
	}
	drumsPlayer := onePlayer(t, h.app, "asset:music/tense_drums.wav")
	leadPlayer := onePlayer(t, h.app, "asset:music/tense_lead.wav")
	for _, p := range []*nsgotest.AudioPlayer{drumsPlayer, leadPlayer} {
		if p.Position != 1500*time.Millisecond || !p.Playing || !p.Loop {
			t.Fatalf("tense stem %q at the switch: position %v playing %v loop %v, want 1.5s, playing and looping", p.Source.URI, p.Position, p.Playing, p.Loop)
		}
	}
	nearBeat(t, im, 11)

	// Both stems advance together and wrap together.
	for _, step := range []time.Duration{time.Second, 2 * time.Second} {
		h.app.Advance(step)
		if drumsPlayer.Position != leadPlayer.Position {
			t.Fatalf("stems out of lockstep: drums %v lead %v", drumsPlayer.Position, leadPlayer.Position)
		}
	}
	if drumsPlayer.Position != 500*time.Millisecond {
		t.Fatalf("tense position after wrapping = %v, want 500ms", drumsPlayer.Position)
	}
	nearBeat(t, im, 17)
	contiguousBeats(t, beats)
	if len(beats) != 18 {
		t.Fatalf("beats = %v, want 0 through 17", beats)
	}
}

func TestInteractiveSameTimeAtLoopBoundarySchedulesSampleExact(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         120,
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "calm", Source: "music/calm.wav", Loop: true},
			{Name: "tense", Stems: []string{"music/tense_drums.wav", "music/tense_lead.wav"}, Loop: true},
		},
		Transitions: []sound.MusicTransition{{From: "calm", To: "tense", At: sound.TransitionBar, Enter: sound.EnterSameTime}},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/calm.wav":        4 * time.Second,
		"asset:music/tense_drums.wav": 4 * time.Second,
		"asset:music/tense_lead.wav":  4 * time.Second,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	t0 := h.app.Clock.Now()
	if err := im.Play("calm"); err != nil {
		t.Fatal(err)
	}
	// The next bar at 4s is calm's loop point, so tense enters at its start and is scheduled on that sample.
	h.app.Advance(2500 * time.Millisecond)
	if err := im.SwitchTo("tense"); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	want := t0.Add(4 * time.Second)
	for _, uri := range []string{"asset:music/tense_drums.wav", "asset:music/tense_lead.wav"} {
		s := findSound(t, h.app, uri)
		if len(s.Plays) != 1 || !s.Plays[0].StartAt.Equal(want) || !s.Plays[0].Loop {
			t.Fatalf("%s plays = %+v, want one looping play at %v", uri, s.Plays, want)
		}
	}
	h.app.Advance(1500 * time.Millisecond)
	if im.CurrentClip() != "tense" || len(findPlayers(h.app, "asset:music/tense_drums.wav")) != 0 {
		t.Fatalf("CurrentClip = %q with %d players, want tense on its scheduled sounds", im.CurrentClip(), len(findPlayers(h.app, "asset:music/tense_drums.wav")))
	}
	nearBeat(t, im, 8)
}

func TestInteractiveSameBarWrapsByWholeBars(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         240, // 250ms beats, 1s bars
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "long", Source: "music/long.wav", Loop: true},
			// Two bars and a 300ms release tail.
			{Name: "short", Source: "music/short.wav", Loop: true},
		},
		Transitions: []sound.MusicTransition{{From: "long", To: "short", At: sound.TransitionBar, Enter: sound.EnterSameBar}},
	}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{
		"asset:music/long.wav":  4 * time.Second,
		"asset:music/short.wav": 2300 * time.Millisecond,
	})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	if err := im.Play("long"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(2600 * time.Millisecond)
	if err := im.SwitchTo("short"); err != nil {
		t.Fatal(err)
	}
	// At bar 3 (3s), short's two whole bars put it at the start of its bar 1, not at 3s modulo its 2.3s length.
	h.app.Advance(400 * time.Millisecond)
	if im.CurrentClip() != "short" {
		t.Fatalf("CurrentClip = %q, want short", im.CurrentClip())
	}
	if p := onePlayer(t, h.app, "asset:music/short.wav"); p.Position != time.Second || !p.Playing {
		t.Fatalf("short at the switch: position %v playing %v, want 1s and playing", p.Position, p.Playing)
	}
	nearBeat(t, im, 12)
	h.app.Advance(500 * time.Millisecond)
	nearBeat(t, im, 14)
	if bar, inBar := im.Bar(); bar != 3 || !(math.Abs(inBar-2) <= 1e-6) {
		t.Fatalf("Bar() = %d, %v, want 3, 2", bar, inBar)
	}
}

func TestInteractiveSameTimeThroughViaAndWithoutScheduling(t *testing.T) {
	piece := sound.MusicPiece{
		BPM:         240, // 1s bars
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "calm", Source: "music/calm.wav", Loop: true},
			{Name: "tense", Stems: []string{"music/tense_drums.wav", "music/tense_lead.wav"}, Loop: true},
			{Name: "sting", Source: "music/sting.wav"},
		},
		Transitions: []sound.MusicTransition{
			{From: "calm", To: "tense", At: sound.TransitionBar, Enter: sound.EnterSameTime, Via: "sting"},
			{From: "tense", To: "calm", At: sound.TransitionBeat, Enter: sound.EnterSameTime},
		},
	}
	durations := map[string]time.Duration{
		"asset:music/calm.wav":        4 * time.Second,
		"asset:music/tense_drums.wav": 4 * time.Second,
		"asset:music/tense_lead.wav":  4 * time.Second,
		"asset:music/sting.wav":       time.Second,
	}

	t.Run("scheduled", func(t *testing.T) {
		h := startInteractiveHarness(t, playsScheduledAudio, durations)
		im := h.mixer.Interactive("music", piece)
		h.app.Settle()
		t0 := h.app.Clock.Now()
		if err := im.Play("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(1300 * time.Millisecond)
		if err := im.SwitchTo("tense"); err != nil {
			t.Fatal(err)
		}
		h.app.Settle()
		sting := findSound(t, h.app, "asset:music/sting.wav")
		if len(sting.Plays) != 1 || !sting.Plays[0].StartAt.Equal(t0.Add(2*time.Second)) {
			t.Fatalf("sting plays = %+v, want one at 2s", sting.Plays)
		}
		// Calm reaches 2s at the bar, and the music goes on under the 1s sting, so tense enters at 3s.
		h.app.Advance(1700 * time.Millisecond)
		if im.CurrentClip() != "tense" {
			t.Fatalf("CurrentClip = %q, want tense", im.CurrentClip())
		}
		drums := onePlayer(t, h.app, "asset:music/tense_drums.wav")
		lead := onePlayer(t, h.app, "asset:music/tense_lead.wav")
		if drums.Position != 3*time.Second || lead.Position != 3*time.Second || !drums.Playing || !lead.Playing {
			t.Fatalf("tense stems after the sting: drums %v/%v lead %v/%v, want both playing at 3s", drums.Position, drums.Playing, lead.Position, lead.Playing)
		}
		nearBeat(t, im, 12)
	})

	t.Run("player", func(t *testing.T) {
		h := startInteractiveHarness(t, playsAudio, durations)
		im := h.mixer.Interactive("music", piece)
		h.app.Settle()
		if err := im.Play("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(1300 * time.Millisecond)
		if err := im.SwitchTo("tense"); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(1700 * time.Millisecond)
		if im.CurrentClip() != "tense" {
			t.Fatalf("CurrentClip = %q, want tense", im.CurrentClip())
		}
		drums := onePlayer(t, h.app, "asset:music/tense_drums.wav")
		lead := onePlayer(t, h.app, "asset:music/tense_lead.wav")
		if drums.Position != 3*time.Second || lead.Position != 3*time.Second {
			t.Fatalf("tense stems after the sting: drums %v lead %v, want 3s", drums.Position, lead.Position)
		}
		// Back to calm on the next beat after 3.6s into the music (tense at 3.6s of its loop): calm enters at 3.75s.
		h.app.Advance(600 * time.Millisecond)
		if err := im.SwitchTo("calm"); err != nil {
			t.Fatal(err)
		}
		h.app.Advance(150 * time.Millisecond)
		if im.CurrentClip() != "calm" {
			t.Fatalf("CurrentClip = %q, want calm", im.CurrentClip())
		}
		calm := findPlayers(h.app, "asset:music/calm.wav")
		if len(calm) != 2 || calm[1].Position != 3750*time.Millisecond || !calm[1].Playing {
			t.Fatalf("calm players = %d, want a second one playing at 3.75s", len(calm))
		}
		nearBeat(t, im, 15)
	})
}

func TestInteractiveSwitchRefusesUnknownEnter(t *testing.T) {
	piece := sound.MusicPiece{Clips: []sound.MusicClip{
		{Name: "a", Source: "music/a.wav", Loop: true},
		{Name: "b", Source: "music/b.wav", Loop: true},
	}}
	h := startInteractiveHarness(t, playsScheduledAudio, map[string]time.Duration{"asset:music/a.wav": time.Second, "asset:music/b.wav": time.Second})
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	if err := im.Play("a"); err != nil {
		t.Fatal(err)
	}
	if err := im.SwitchToWith("b", sound.MusicTransition{At: sound.TransitionBar, Enter: "sameBeat"}); err == nil {
		t.Fatal("SwitchToWith accepted an unknown enter")
	}
	if im.PendingClip() != "" {
		t.Fatalf("PendingClip = %q after a refused switch", im.PendingClip())
	}
}

func stingerPiece() sound.MusicPiece {
	return sound.MusicPiece{
		BPM:         120, // 500ms beats, 2s bars
		BeatsPerBar: 4,
		Clips: []sound.MusicClip{
			{Name: "calm", Source: "music/calm.wav", Loop: true},
			{Name: "tense", Source: "music/tense.wav", Loop: true},
			{Name: "hit", Stems: []string{"music/hit_a.wav", "music/hit_b.wav"}, Next: "tense"},
			{Name: "chime", Source: "music/chime.wav"},
		},
		Transitions: []sound.MusicTransition{{From: "calm", To: "tense", At: sound.TransitionBar}},
		Stingers:    []sound.MusicStinger{{Clip: "chime", At: sound.TransitionBar}},
	}
}

var stingerDurations = map[string]time.Duration{
	"asset:music/calm.wav":  4 * time.Second,
	"asset:music/tense.wav": 4 * time.Second,
	"asset:music/hit_a.wav": 500 * time.Millisecond,
	"asset:music/hit_b.wav": 500 * time.Millisecond,
	"asset:music/chime.wav": 250 * time.Millisecond,
}

func TestInteractiveStingerPlaysOverMusicOnTheNextBeat(t *testing.T) {
	h := startInteractiveHarness(t, playsScheduledAudio, stingerDurations)
	im := h.mixer.Interactive("music", stingerPiece())
	h.app.Settle()
	var beats []int
	im.OnBeat(func(b int) { beats = append(beats, b) })
	t0 := h.app.Clock.Now()
	if err := im.Play("calm"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(300 * time.Millisecond)
	if err := im.SwitchTo("tense"); err != nil {
		t.Fatal(err)
	}
	beat := im.Beat()
	if err := im.Stinger("hit", sound.TransitionBeat); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	if im.Beat() != beat || im.CurrentClip() != "calm" || im.PendingClip() != "tense" {
		t.Fatalf("after Stinger: beat %v current %q pending %q, want %v, calm and tense", im.Beat(), im.CurrentClip(), im.PendingClip(), beat)
	}
	// Both stems of the stinger are scheduled once on the next beat, at full level.
	nextBeat := t0.Add(500 * time.Millisecond)
	hitA := findSound(t, h.app, "asset:music/hit_a.wav")
	hitB := findSound(t, h.app, "asset:music/hit_b.wav")
	for _, s := range []*nsgotest.Sound{hitA, hitB} {
		if len(s.Plays) != 1 || !s.Plays[0].StartAt.Equal(nextBeat) || s.Plays[0].Loop || !near(s.Plays[0].Volume, 1) {
			t.Fatalf("%s plays = %+v, want one non-looping play at full level on %v", s.Source.URI, s.Plays, nextBeat)
		}
	}
	tense := findSound(t, h.app, "asset:music/tense.wav")
	if len(tense.Plays) != 1 || !tense.Plays[0].StartAt.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("tense plays = %+v, want the pending switch still on the bar", tense.Plays)
	}

	// While the stinger plays, calm plays on at full level.
	h.app.Advance(400 * time.Millisecond)
	calm := findSound(t, h.app, "asset:music/calm.wav")
	if calm.Playbacks[0].Ended || !near(calm.Playbacks[0].Volume, 1) || im.CurrentClip() != "calm" {
		t.Fatalf("calm during the stinger: ended %v volume %v current %q", calm.Playbacks[0].Ended, calm.Playbacks[0].Volume, im.CurrentClip())
	}
	nearBeat(t, im, 1.4)

	// The stinger ends after its 500ms and lets go of its playbacks; the stinger's next is not followed.
	h.app.Advance(400 * time.Millisecond)
	if !hitA.Playbacks[0].Ended || !hitB.Playbacks[0].Ended {
		t.Fatal("stinger playbacks did not end")
	}
	if im.CurrentClip() != "calm" {
		t.Fatalf("CurrentClip = %q after the stinger, want calm", im.CurrentClip())
	}

	// The pending switch lands on its bar as it would have without the stinger.
	h.app.Advance(900 * time.Millisecond)
	if im.CurrentClip() != "tense" {
		t.Fatalf("CurrentClip = %q at the bar, want tense", im.CurrentClip())
	}
	nearBeat(t, im, 4)
	contiguousBeats(t, beats)

	// An empty point uses the piece's stinger entry (bar), and a clip without one defaults to the next beat.
	if err := im.Stinger("chime", ""); err != nil {
		t.Fatal(err)
	}
	if err := im.Stinger("hit", ""); err != nil {
		t.Fatal(err)
	}
	h.app.Settle()
	chime := findSound(t, h.app, "asset:music/chime.wav")
	if len(chime.Plays) != 1 || !chime.Plays[0].StartAt.Equal(t0.Add(4*time.Second)) {
		t.Fatalf("chime plays = %+v, want one on the next bar", chime.Plays)
	}
	if len(hitA.Plays) != 2 || !hitA.Plays[1].StartAt.Equal(t0.Add(2500*time.Millisecond)) {
		t.Fatalf("hit plays = %+v, want a second on the next beat", hitA.Plays)
	}

	// Stop drops a stinger still waiting for its bar.
	im.Stop(0)
	h.app.Advance(2 * time.Second)
	if !chime.Playbacks[0].Ended {
		t.Fatal("Stop left a waiting stinger scheduled")
	}
}

func TestInteractiveStingerRefusesBadRequests(t *testing.T) {
	piece := stingerPiece()
	h := startInteractiveHarness(t, playsScheduledAudio, stingerDurations)
	im := h.mixer.Interactive("music", piece)
	h.app.Settle()
	if err := im.Stinger("hit", sound.TransitionBeat); err == nil {
		t.Fatal("Stinger played with no music playing")
	}
	if err := im.Play("calm"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		clip string
		at   sound.TransitionAt
	}{{"tense", sound.TransitionBeat}, {"boss", sound.TransitionBeat}, {"hit", sound.TransitionClipEnd}, {"hit", "soon"}} {
		if err := im.Stinger(tc.clip, tc.at); err == nil {
			t.Fatalf("Stinger(%q, %q) succeeded", tc.clip, tc.at)
		}
	}
	h.app.Settle()
	if plays := findSound(t, h.app, "asset:music/hit_a.wav").Plays; len(plays) != 0 {
		t.Fatalf("refused stingers played: %+v", plays)
	}
}

func TestInteractiveStingerThroughPlayerWaitsWhilePaused(t *testing.T) {
	h := startInteractiveHarness(t, playsAudio, stingerDurations)
	im := h.mixer.Interactive("music", stingerPiece())
	h.app.Settle()
	if err := im.Play("calm"); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(300 * time.Millisecond)
	if err := im.Stinger("chime", sound.TransitionBeat); err != nil {
		t.Fatal(err)
	}
	h.app.Advance(100 * time.Millisecond)
	h.mixer.SetPaused(true)
	h.app.Advance(3 * time.Second)
	if n := len(findPlayers(h.app, "asset:music/chime.wav")); n != 0 {
		t.Fatalf("stinger started while paused: %d players", n)
	}

	// 100ms were left until the beat when the music paused.
	h.mixer.SetPaused(false)
	h.app.Advance(50 * time.Millisecond)
	if n := len(findPlayers(h.app, "asset:music/chime.wav")); n != 0 {
		t.Fatalf("stinger started before its beat: %d players", n)
	}
	h.app.Advance(60 * time.Millisecond)
	chime := onePlayer(t, h.app, "asset:music/chime.wav")
	calm := onePlayer(t, h.app, "asset:music/calm.wav")
	if !chime.Playing || chime.Loop || !calm.Playing {
		t.Fatalf("on the beat: chime playing %v loop %v, calm playing %v", chime.Playing, chime.Loop, calm.Playing)
	}

	// The stinger's player is closed once it has played, and the music plays on.
	h.app.Advance(300 * time.Millisecond)
	if !chime.Closed || calm.Closed || !calm.Playing || im.CurrentClip() != "calm" {
		t.Fatalf("after the stinger: chime closed %v, calm closed %v playing %v, current %q", chime.Closed, calm.Closed, calm.Playing, im.CurrentClip())
	}
	if slices.ContainsFunc(h.app.Players, func(p *nsgotest.AudioPlayer) bool { return p.Source.URI == "asset:music/chime.wav" && !p.Closed }) {
		t.Fatal("a stinger player was left open")
	}
}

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

type captionCall struct {
	label string
	pan   float32
}

func TestSetCaptionReportsThePanOfPositionalPlays(t *testing.T) {
	m := startMixed(t)
	var calls []captionCall
	m.click.SetCaption("Click", func(label string, pan float32) {
		calls = append(calls, captionCall{label, pan})
	})

	if !m.click.PlayAt(camera, math2d.V2(80, 50), audio.Voice{}) {
		t.Fatal("the click left of the camera did not play")
	}
	if !m.click.PlayAt3D(listener3D, sound.V3(2, 0, -2), audio.Voice{}) {
		t.Fatal("the click right of the 3D listener did not play")
	}
	// Beyond Far nothing plays, so no caption either.
	if m.click.PlayAt(camera, math2d.V2(1000, 50), audio.Voice{}) {
		t.Fatal("the click beyond Far played")
	}
	// Play has no position and does not caption.
	m.click.Play(audio.Voice{})

	plays := m.plays()
	if len(calls) != 2 || len(plays) != 3 {
		t.Fatalf("captions %+v and plays %+v, want 2 captions for 3 plays", calls, plays)
	}
	if calls[0].label != "Click" || !near(calls[0].pan, plays[0].Pan) || !(calls[0].pan < 0) {
		t.Errorf("2D caption %+v, want Click panned left as the play's %v", calls[0], plays[0].Pan)
	}
	if calls[1].label != "Click" || !near(calls[1].pan, plays[1].Pan) || !(calls[1].pan > 0) {
		t.Errorf("3D caption %+v, want Click panned right as the play's %v", calls[1], plays[1].Pan)
	}

	m.click.SetCaption("", nil)
	m.click.PlayAt(camera, math2d.V2(80, 50), audio.Voice{})
	if len(calls) != 2 {
		t.Fatalf("captions %+v after removing the callback, want still 2", calls)
	}
}

func TestMixerCaptionHandlerReports2D3DAndCueMetadata(t *testing.T) {
	m := startMixed(t)
	m.mixer.SetListener3D(listener3D)

	var events []sound.CaptionEvent
	m.mixer.SetCaptionHandler(func(ev sound.CaptionEvent) {
		events = append(events, ev)
	})

	// Uncaptioned effect produces no events.
	if !m.click.PlayAt(camera, math2d.V2(80, 50), audio.Voice{}) {
		t.Fatal("uncaptioned click did not play")
	}
	if len(events) != 0 {
		t.Fatalf("uncaptioned effect produced %d events, want 0", len(events))
	}

	m.click.Caption = sound.Caption{
		Key:         "sfx.explosion",
		Kind:        sound.CaptionImportant,
		MinInterval: 300 * time.Millisecond,
	}

	// 1) 2D left play.
	if !m.click.PlayAt(camera, math2d.V2(80, 50), audio.Voice{Volume: 0.8}) {
		t.Fatal("2D left play failed")
	}
	// 2) 3D ahead play (listener3D sits at origin facing -Z).
	if !m.click.PlayAt3D(listener3D, sound.V3(0, 0, -4), audio.Voice{Volume: 0.9}) {
		t.Fatal("3D ahead play failed")
	}
	// 3) 3D behind play via live Play3D.
	pb := m.click.Play3D(sound.V3(0, 0, 4), audio.Voice{Volume: 0.9}, sound.Spatial3DOptions{})
	if pb.Ended() {
		t.Fatal("3D behind Play3D did not start")
	}
	// 4) Non-positional Play.
	if !m.click.Play(audio.Voice{Volume: 0.5}) {
		t.Fatal("non-positional play failed")
	}
	// 5) Out of range plays nothing and emits nothing.
	if m.click.PlayAt(camera, math2d.V2(1000, 50), audio.Voice{}) {
		t.Fatal("beyond-Far play unexpectedly succeeded")
	}
	// 6) Mono mode still reports the true geometric pan to the caption handler.
	m.mixer.SetMono(true)
	if !m.click.PlayAt(camera, math2d.V2(120, 50), audio.Voice{}) {
		t.Fatal("mono 2D right play failed")
	}
	m.mixer.SetMono(false)

	if len(events) != 5 {
		t.Fatalf("got %d caption events, want 5: %+v", len(events), events)
	}

	// 2D left: Pan < 0, Angle ~= pi, Has3D == false, Loudness > 0.
	ev2D := events[0]
	if ev2D.Caption.Key != "sfx.explosion" || ev2D.Caption.Kind != sound.CaptionImportant || ev2D.Caption.MinInterval != 300*time.Millisecond {
		t.Errorf("2D event caption = %+v", ev2D.Caption)
	}
	if !ev2D.Positional || ev2D.Has3D || !ev2D.HasAngle || !(ev2D.Pan < 0) || !(ev2D.Loudness > 0) {
		t.Errorf("2D left event = %+v, want positional left with angle and loudness", ev2D)
	}
	if !(math.Abs(math.Abs(float64(ev2D.Angle))-math.Pi) <= 0.05) {
		t.Errorf("2D left angle = %v, want ~pi", ev2D.Angle)
	}

	// 3D ahead: Front ~= +1, Pan ~= 0, Angle ~= -pi/2 (top of screen).
	evFront := events[1]
	if !evFront.Positional || !evFront.Has3D || !evFront.HasAngle || !(evFront.Front >= 0.95) || !(math.Abs(float64(evFront.Pan)) <= 0.05) {
		t.Errorf("3D ahead event = %+v, want Front~+1 Pan~0", evFront)
	}
	if !(math.Abs(float64(evFront.Angle)-(-math.Pi/2)) <= 0.05) {
		t.Errorf("3D ahead angle = %v, want -pi/2", evFront.Angle)
	}

	// 3D behind via Play3D: Front ~= -1, Angle ~= +pi/2 (bottom of screen).
	evBehind := events[2]
	if !evBehind.Positional || !evBehind.Has3D || !evBehind.HasAngle || !(evBehind.Front <= -0.95) {
		t.Errorf("3D behind event = %+v, want Front~-1", evBehind)
	}
	if !(math.Abs(float64(evBehind.Angle)-(math.Pi/2)) <= 0.05) {
		t.Errorf("3D behind angle = %v, want +pi/2", evBehind.Angle)
	}

	// Non-positional play.
	evPlain := events[3]
	if evPlain.Positional || evPlain.Has3D || evPlain.HasAngle || evPlain.Pan != 0 {
		t.Errorf("non-positional event = %+v, want Positional=false Pan=0", evPlain)
	}

	// Mono play keeps true right pan.
	if !(events[4].Pan > 0) {
		t.Errorf("mono right play pan = %v, want > 0", events[4].Pan)
	}

	// Cue caption inheritance (clip's Effect has empty Caption, Cue supplies Caption).
	events = nil
	m.click.Caption = sound.Caption{}
	cue := sound.NewCue(1, sound.CueOptions{
		Clips: []sound.Clip{sound.EffectClip(m.click)},
		Caption: sound.Caption{
			Key:  "sfx.step",
			Kind: sound.CaptionSFX,
		},
	})
	if cue.Caption().Key != "sfx.step" {
		t.Fatalf("cue.Caption() = %+v, want sfx.step", cue.Caption())
	}
	if _, ok := cue.PlayAt(camera, math2d.V2(80, 50)); !ok {
		t.Fatal("cue.PlayAt failed")
	}
	if len(events) != 1 || events[0].Caption.Key != "sfx.step" || !(events[0].Pan < 0) {
		t.Fatalf("cue caption events = %+v, want 1 left event with sfx.step", events)
	}
}

func TestMixerCueSetCaptionUpdatesAndClearsOwnedEffects(t *testing.T) {
	var (
		mixer *sound.Mixer
		cue   *sound.Cue
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "sound")
		audio.LoadSound(cx, audio.Source{URI: clickURI}, func(s *audio.Sound, err error) {
			if err != nil {
				t.Errorf("load click: %v", err)
				return
			}
			cue = mixer.Cue("effects", 4, 1, sound.CueOptions{
				Caption: sound.Caption{Key: "sfx.old", Kind: sound.CaptionSFX},
			}, s)
		})
		return core.View{}
	}, nsgotest.Environment(playsAudio), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{clickURI: 100 * time.Millisecond}
	})
	app.Settle()

	var events []sound.CaptionEvent
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) {
		events = append(events, ev)
	})

	if _, ok := cue.Play(); !ok {
		t.Fatal("initial cue.Play failed")
	}
	cue.SetCaption(sound.Caption{Key: "sfx.new", Kind: sound.CaptionImportant})
	if _, ok := cue.Play(); !ok {
		t.Fatal("updated cue.Play failed")
	}
	cue.SetCaption(sound.Caption{})
	if _, ok := cue.Play(); !ok {
		t.Fatal("cleared cue.Play failed")
	}

	if len(events) != 2 {
		t.Fatalf("got %d caption events, want 2: %+v", len(events), events)
	}
	if events[0].Caption.Key != "sfx.old" || events[0].Caption.Kind != sound.CaptionSFX {
		t.Errorf("events[0] = %+v, want sfx.old / sfx", events[0])
	}
	if events[1].Caption.Key != "sfx.new" || events[1].Caption.Kind != sound.CaptionImportant {
		t.Errorf("events[1] = %+v, want sfx.new / important", events[1])
	}
}

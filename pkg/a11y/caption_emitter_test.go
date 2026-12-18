package a11y_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCaptionEmitterDebouncesOnTheTrackClockAndKeepsDirection(t *testing.T) {
	track := &a11y.CaptionTrack{MaxVisible: 4}
	e := a11y.NewCaptionEmitter(track)
	if e.Emit("Shot", a11y.CaptionSFX, -1, time.Second) == 0 {
		t.Fatal("first caption was suppressed")
	}
	track.Update(100 * time.Millisecond)
	if e.Emit("Shot", a11y.CaptionSFX, 1, time.Second) != 0 {
		t.Fatal("caption repeated inside MinInterval")
	}
	if e.Emit("Door", a11y.CaptionSFX, 0.5, time.Second) == 0 {
		t.Fatal("a different label was suppressed")
	}
	track.Update(200 * time.Millisecond)
	if e.Emit("Shot", a11y.CaptionSFX, 1, time.Second) == 0 {
		t.Fatal("caption suppressed after MinInterval")
	}
	if e.Emit("  ", a11y.CaptionSFX, 0, time.Second) != 0 {
		t.Fatal("blank label shown")
	}
	active := track.Active()
	if len(active) != 3 || active[0].Direction != -1 || active[1].Text != "Door" || active[2].Direction != 1 {
		t.Fatalf("captions = %+v", active)
	}

	e.MinInterval = 0
	if e.Emit("Shot", a11y.CaptionSFX, 0, time.Second) == 0 {
		t.Fatal("MinInterval 0 still suppressed a repeat")
	}
	var nilEmitter *a11y.CaptionEmitter
	if nilEmitter.Emit("Shot", a11y.CaptionSFX, 0, 0) != 0 {
		t.Fatal("nil emitter showed a caption")
	}
}

func TestBindSoundCaptionsFeedsTrackWithL10nDirection3DAndMinInterval(t *testing.T) {
	cat := l10n.NewCatalog("en")
	cat.Set("en", "sfx.explosion", "Explosion")
	cat.Set("en", "sfx.footstep", "Footsteps")
	cat.Set("zh", "sfx.explosion", "爆炸")

	var (
		mixer     *sound.Mixer
		track     *a11y.CaptionTrack
		explosion *sound.Effect
		footstep  *sound.Effect
		unbind    func()
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "bind.sound")
		track = a11y.NewCaptionTrack(cx)
		_, unbind = a11y.BindSoundCaptions(mixer, track, a11y.SoundCaptionOptions{
			Catalog:  cat,
			Locale:   "en",
			Duration: 2 * time.Second,
		})
		audio.LoadSound(cx, audio.Source{URI: "asset:explosion.wav"}, func(s *audio.Sound, err error) {
			if err == nil {
				explosion = mixer.Effect(s, "sfx", 4)
				explosion.Caption = sound.Caption{
					Key:         "sfx.explosion",
					Kind:        sound.CaptionImportant,
					MinInterval: 400 * time.Millisecond,
				}
			}
		})
		audio.LoadSound(cx, audio.Source{URI: "asset:footstep.wav"}, func(s *audio.Sound, err error) {
			if err == nil {
				footstep = mixer.Effect(s, "sfx", 4)
				footstep.Caption = sound.Caption{
					Key:  "sfx.footstep",
					Kind: sound.CaptionSFX,
				}
			}
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true, Lifecycle: core.LifecycleActive}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{
			"asset:explosion.wav": 100 * time.Millisecond,
			"asset:footstep.wav":  100 * time.Millisecond,
		}
	})
	app.Settle()

	cam := sound.Listener2D{Position: math2d.V2(100, 50), Near: 10, Far: 200}
	if !explosion.PlayAt(cam, math2d.V2(20, 50), audio.Voice{Volume: 0.9}) {
		t.Fatal("left explosion did not play")
	}
	active := track.Active()
	if len(active) != 1 {
		t.Fatalf("active captions = %+v, want 1", active)
	}
	if active[0].Kind != a11y.CaptionImportant || active[0].Text != "Explosion" || !(active[0].Direction < -0.25) {
		t.Fatalf("left explosion caption = %+v, want important left Explosion", active[0])
	}
	if got := active[0].Format(); got != "[<] ! Explosion" {
		t.Errorf("Format() = %q, want %q", got, "[<] ! Explosion")
	}

	// Repeat inside per-sound MinInterval (400ms) is suppressed.
	track.Update(250 * time.Millisecond)
	if !explosion.PlayAt(cam, math2d.V2(180, 50), audio.Voice{Volume: 0.9}) {
		t.Fatal("second explosion did not play")
	}
	if len(track.Active()) != 1 {
		t.Fatalf("repeat inside 400ms minInterval was not suppressed: %+v", track.Active())
	}

	// After 400ms total elapsed, repeat shows again.
	track.Update(200 * time.Millisecond)
	if !explosion.PlayAt(cam, math2d.V2(180, 50), audio.Voice{Volume: 0.9}) {
		t.Fatal("third explosion did not play")
	}
	if len(track.Active()) != 2 || !(track.Active()[1].Direction > 0.25) {
		t.Fatalf("caption after minInterval = %+v, want right explosion", track.Active())
	}

	// 3D front and behind formatting.
	track.Clear()
	l3 := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0), Near: 1, Far: 50}
	if !footstep.PlayAt3D(l3, sound.V3(0, 0, -5), audio.Voice{Volume: 1}) {
		t.Fatal("3D front footstep did not play")
	}
	if active := track.Active(); len(active) != 1 || active[0].Format() != "[^] [Footsteps]" {
		t.Fatalf("3D front caption = %+v, format=%q, want %q", active, active[0].Format(), "[^] [Footsteps]")
	}

	track.Update(300 * time.Millisecond)
	if !footstep.PlayAt3D(l3, sound.V3(4, 0, 4), audio.Voice{Volume: 1}) {
		t.Fatal("3D behind-right footstep did not play")
	}
	if active := track.Active(); len(active) != 2 || active[1].Format() != "[Footsteps] [v] [>]" {
		t.Fatalf("3D behind-right caption = %+v, format=%q, want %q", active, active[1].Format(), "[Footsteps] [v] [>]")
	}

	// Unbind detaches cleanly.
	unbind()
	track.Clear()
	track.Update(time.Second)
	footstep.PlayAt(cam, math2d.V2(20, 50), audio.Voice{Volume: 1})
	if len(track.Active()) != 0 {
		t.Fatalf("captions after unbind = %+v, want empty", track.Active())
	}
}

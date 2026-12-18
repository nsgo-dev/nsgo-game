package main

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/placeholder"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// The mixer groups, which game.yaml's audio buses configure.
const (
	sfxGroup   = "sfx"
	musicGroup = "music"
)

// musicFade is how long the music takes to fade in or out.
const musicFade = 400 * time.Millisecond

// captionTime is how long a sound's caption stays on screen.
const captionTime = 2 * time.Second

// cue is how one event sounds: the placeholder sound it plays, at what volume and rate, how many of it may overlap, and the caption that tells a player who cannot hear it what it was. Sounds heard many times a second, such as shots and hits, have no caption, which would flood the screen.
type cue struct {
	sound   string
	volume  float32
	rate    float32
	limit   int
	caption string
}

// cues are the sounds of the world's events, from the placeholder pack. Put your own WAV files under resources/ and load them by "asset:" URI to replace them.
var cues = map[event]cue{
	eventShot:      {"shoot", 0.25, 1.3, 2, ""},
	eventHit:       {"hit", 0.35, 1.4, 3, ""},
	eventExplosion: {"explosion", 0.6, 1, 4, ""},
	eventPowerUp:   {"powerup", 0.8, 1, 1, "Power-up chimes"},
	eventBomb:      {"explosion", 1, 0.6, 1, "Bomb blast"},
	eventLifeLost:  {"hit", 1, 0.6, 1, "Ship destroyed"},
	eventBossPhase: {"select", 0.8, 0.8, 1, "Boss changes attack"},
}

// sounds plays the world's events and the stage music through a mixer whose volumes persist and whose buses game.yaml sets.
type sounds struct {
	mixer   *sound.Mixer
	music   *sound.Music
	track   audio.Source
	effects map[event]*sound.Effect
	// captions shows the caption of each sound played that has one, when the player turned captions on.
	captions *a11y.CaptionTrack
	// shots counts the ship's volleys, of which every other one is heard, so the guns do not drown out the rest.
	shots int
}

// newSounds loads every cue's sound and the music under cx. A sound that fails to load stays silent; the game plays on without it.
func newSounds(cx *core.Scope) *sounds {
	s := &sounds{mixer: sound.NewMixer(cx, "shmup.sound"), effects: map[event]*sound.Effect{}}
	Project.ConfigureMixer(s.mixer)
	s.music = s.mixer.Music(musicGroup)
	s.music.Loop = true
	s.track, _ = placeholder.Sound("music_loop")
	for ev, c := range cues {
		src, err := placeholder.Sound(c.sound)
		if err != nil {
			continue
		}
		audio.LoadSound(cx, src, func(snd *audio.Sound, err error) {
			if err == nil {
				s.effects[ev] = s.mixer.Effect(snd, sfxGroup, c.limit)
			}
		})
	}
	return s
}

// play plays the sound of each event and shows its caption.
func (s *sounds) play(events []event) {
	for _, ev := range events {
		if ev == eventShot {
			s.shots++
			if s.shots%2 == 0 {
				continue
			}
		}
		c := cues[ev]
		if fx := s.effects[ev]; fx != nil {
			fx.Play(audio.Voice{Volume: c.volume, Rate: c.rate})
		}
		if c.caption != "" && s.captions != nil {
			s.captions.ShowSFX(c.caption, captionTime)
		}
	}
}

// startMusic fades the stage music in, and stopMusic fades it out.
func (s *sounds) startMusic() {
	if s.track.Data != nil || s.track.URI != "" {
		s.music.Play(s.track, musicFade)
	}
}

func (s *sounds) stopMusic() { s.music.Stop(musicFade) }

// pause pauses or resumes the gameplay sounds with the loop.
func (s *sounds) pause(paused bool) { s.mixer.SetPaused(paused) }

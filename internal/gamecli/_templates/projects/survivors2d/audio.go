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

// cue is how one event sounds: the placeholder sound it plays, at what volume and rate, how many of it may overlap, and the caption that tells a player who cannot hear it what it was. Sounds heard many times a second, such as shots, hits, kills and gems, have no caption, which would flood the screen.
type cue struct {
	sound   string
	volume  float32
	rate    float32
	limit   int
	caption string
}

// cues are the sounds of the world's events, from the placeholder pack. Put your own WAV files under resources/ and load them by "asset:" URI to replace them.
var cues = map[event]cue{
	eventShot:    {"shoot", 0.2, 1.4, 2, ""},
	eventHit:     {"hit", 0.25, 1.5, 3, ""},
	eventKill:    {"click", 0.3, 0.8, 4, ""},
	eventGem:     {"coin", 0.25, 1.2, 3, ""},
	eventLevelUp: {"powerup", 0.8, 1, 1, "Level up chime"},
	eventChest:   {"select", 0.8, 1, 1, "Treasure chest opens"},
	eventHurt:    {"hit", 0.9, 0.6, 1, "Hit taken"},
	eventBoss:    {"explosion", 1, 0.5, 1, "Boss arrives"},
}

// sounds plays the world's events and the stage music through a mixer whose volumes persist and whose buses game.yaml sets.
type sounds struct {
	mixer    *sound.Mixer
	music    *sound.Music
	track    audio.Source
	effects  map[event]*sound.Effect
	captions *a11y.CaptionTrack
}

// newSounds loads every cue's sound and the music under cx. A sound that fails to load stays silent; the game plays on without it.
func newSounds(cx *core.Scope) *sounds {
	s := &sounds{mixer: sound.NewMixer(cx, "survivors.sound"), effects: map[event]*sound.Effect{}}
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

// play plays the sound of each kind of event in evs and shows its caption.
func (s *sounds) play(evs events) {
	for ev := range eventBoss + 1 {
		if !evs.has(ev) {
			continue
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

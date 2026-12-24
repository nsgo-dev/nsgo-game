package resource

import (
	"fmt"
	"io/fs"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// Music is a deterministic adaptive music piece with clips and bar-synced transitions.
type Music struct {
	Header      `yaml:",inline"`
	Name        string            `yaml:"name,omitempty"`
	BPM         float32           `yaml:"bpm"`
	BeatsPerBar int               `yaml:"beatsPerBar"`
	Clips       []MusicClip       `yaml:"clips"`
	Transitions []MusicTransition `yaml:"transitions,omitempty"`
	Stingers    []MusicStinger    `yaml:"stingers,omitempty"`
	Playlist    *MusicPlaylist    `yaml:"playlist,omitempty"`
}

// MusicClip is one named section of a piece of music: one source file or several stems played together, whether it loops and between which points, and the clip that follows it.
type MusicClip struct {
	Name   string   `yaml:"name"`
	Source string   `yaml:"source,omitempty"`
	Stems  []string `yaml:"stems,omitempty"`
	Loop   bool     `yaml:"loop,omitempty"`
	// LoopStart and LoopEnd are the seconds between which a clip with Loop repeats: the first pass plays from the clip's start to LoopEnd and every later one from LoopStart, so an intro before LoopStart is heard once. LoopEnd 0 is the clip's end. With neither, a clip whose first source is a WAV file with an authored loop repeats that loop, and any other its whole length.
	LoopStart float64 `yaml:"loopStart,omitempty" schema:"minimum=0"`
	LoopEnd   float64 `yaml:"loopEnd,omitempty" schema:"minimum=0"`
	Next      string  `yaml:"next,omitempty"`
}

// MusicTransition moves from clip From to clip To at the next point At names, such as a beat or a bar, entering To where Enter says (start, the default, sameTime or sameBar), fading the old clip out and the new one in over the given seconds, optionally through the clip Via.
type MusicTransition struct {
	From    string  `yaml:"from"`
	To      string  `yaml:"to"`
	At      string  `yaml:"at"`
	Enter   string  `yaml:"enter,omitempty"`
	FadeOut float32 `yaml:"fadeOut,omitempty"`
	FadeIn  float32 `yaml:"fadeIn,omitempty"`
	Via     string  `yaml:"via,omitempty"`
}

// MusicStinger names a non-looping Clip played once over the music, and At, the point it waits for by default: immediate, beat (the default) or bar.
type MusicStinger struct {
	Clip string `yaml:"clip"`
	At   string `yaml:"at,omitempty"`
}

// MusicPlaylist plays the clips in an order, cross-fading between them, with Seed fixing a shuffled order.
type MusicPlaylist struct {
	Order     string  `yaml:"order"`
	Crossfade float32 `yaml:"crossfade,omitempty"`
	Seed      uint64  `yaml:"seed,omitempty"`
}

// Kind returns KindMusic.
func (m *Music) Kind() Kind { return KindMusic }

// MusicPiece converts m into a runtime sound.MusicPiece so *resource.Music satisfies sound.MusicPieceSource and can be passed directly to sound.Mixer.Interactive.
func (m *Music) MusicPiece() sound.MusicPiece {
	if m == nil {
		return sound.MusicPiece{}
	}
	piece := sound.MusicPiece{
		Name:        m.Name,
		BPM:         m.BPM,
		BeatsPerBar: m.BeatsPerBar,
	}
	if len(m.Clips) > 0 {
		piece.Clips = make([]sound.MusicClip, len(m.Clips))
		for i, c := range m.Clips {
			piece.Clips[i] = sound.MusicClip{
				Name:      c.Name,
				Source:    c.Source,
				Stems:     slices.Clone(c.Stems),
				Loop:      c.Loop,
				LoopStart: c.LoopStart,
				LoopEnd:   c.LoopEnd,
				Next:      c.Next,
			}
		}
	}
	if len(m.Transitions) > 0 {
		piece.Transitions = make([]sound.MusicTransition, len(m.Transitions))
		for i, t := range m.Transitions {
			piece.Transitions[i] = sound.MusicTransition{
				From:    t.From,
				To:      t.To,
				At:      sound.TransitionAt(t.At),
				Enter:   sound.TransitionEnter(t.Enter),
				FadeOut: t.FadeOut,
				FadeIn:  t.FadeIn,
				Via:     t.Via,
			}
		}
	}
	if len(m.Stingers) > 0 {
		piece.Stingers = make([]sound.MusicStinger, len(m.Stingers))
		for i, st := range m.Stingers {
			piece.Stingers[i] = sound.MusicStinger{Clip: st.Clip, At: sound.TransitionAt(st.At)}
		}
	}
	if m.Playlist != nil {
		piece.Playlist = &sound.MusicPlaylist{
			Order:     sound.PlaylistOrder(m.Playlist.Order),
			Crossfade: m.Playlist.Crossfade,
			Seed:      m.Playlist.Seed,
		}
	}
	return piece
}

// Validate checks the header, that the tempo and bar length are positive, that clips have unique names and either a source or stems with valid paths and a loop region only where they loop, that every clip a clip, transition or stinger names exists, that transition points, entries and fades are valid, that each stinger names a distinct clip that does not loop at a valid point, and that the playlist is valid, returning a *loaderr.Error naming the field at fault.
func (m *Music) Validate() error {
	if m == nil {
		return loaderr.Errorf("", "provide music", "resource: nil music")
	}
	if err := m.Header.validate(KindMusic); err != nil {
		return err
	}
	if !isFinite(m.BPM) || m.BPM <= 0 {
		return loaderr.Errorf("bpm", "set bpm to a finite positive tempo", "resource: music bpm %v must be finite and positive", m.BPM)
	}
	if m.BeatsPerBar <= 0 {
		return loaderr.Errorf("beatsPerBar", "set beatsPerBar to a positive beat count", "resource: music beatsPerBar %d must be positive", m.BeatsPerBar)
	}
	if len(m.Clips) == 0 {
		return loaderr.Errorf("clips", "add at least one clip", "resource: music has no clips")
	}
	seen := make(map[string]bool, len(m.Clips))
	for i, c := range m.Clips {
		path := fmt.Sprintf("clips[%d]", i)
		if c.Name == "" || c.Name == "*" || seen[c.Name] {
			return loaderr.Errorf(path+".name", "give every clip a unique non-empty name other than *", "resource: music clip %d has an empty, reserved or duplicate name %q", i, c.Name)
		}
		seen[c.Name] = true
		if (c.Source == "") == (len(c.Stems) == 0) {
			return loaderr.Errorf(path, "set either source or stems on the clip, not both", "resource: music clip %q must have either a source or stems", c.Name)
		}
		if c.Source != "" && !validResourcePath(c.Source) {
			return loaderr.Errorf(path+".source", "set source to a slash-separated project-relative audio path", "resource: music source %q is invalid", c.Source)
		}
		for j, p := range c.Stems {
			if !validResourcePath(p) {
				return loaderr.Errorf(fmt.Sprintf("%s.stems[%d]", path, j), "set the stem to a slash-separated project-relative audio path", "resource: music stem %q is invalid", p)
			}
		}
		if !(c.LoopStart >= 0) || math.IsInf(c.LoopStart, 0) {
			return loaderr.Errorf(path+".loopStart", "set loopStart to finite, non-negative seconds", "resource: music clip %q loopStart %v must be finite and not negative", c.Name, c.LoopStart)
		}
		if !(c.LoopEnd >= 0) || math.IsInf(c.LoopEnd, 0) {
			return loaderr.Errorf(path+".loopEnd", "set loopEnd to finite, non-negative seconds", "resource: music clip %q loopEnd %v must be finite and not negative", c.Name, c.LoopEnd)
		}
		if c.LoopEnd != 0 && c.LoopEnd <= c.LoopStart {
			return loaderr.Errorf(path+".loopEnd", "set loopEnd after loopStart, or omit it for the clip's end", "resource: music clip %q loopEnd %v is not after loopStart %v", c.Name, c.LoopEnd, c.LoopStart)
		}
		if !c.Loop && (c.LoopStart != 0 || c.LoopEnd != 0) {
			return loaderr.Errorf(path+".loop", "set loop: true on the clip, or remove loopStart and loopEnd", "resource: music clip %q has a loop region but does not loop", c.Name)
		}
	}
	for i, c := range m.Clips {
		if c.Next != "" && !seen[c.Next] {
			return loaderr.Errorf(fmt.Sprintf("clips[%d].next", i), "set next to the name of a clip in this file", "resource: music clip %q next %q is not a clip", c.Name, c.Next)
		}
	}
	for i, t := range m.Transitions {
		path := fmt.Sprintf("transitions[%d]", i)
		if t.From != "*" && !seen[t.From] {
			return loaderr.Errorf(path+".from", "set from to the name of a clip in this file, or * for any clip", "resource: music transition %d from %q is not a clip", i, t.From)
		}
		if !seen[t.To] {
			return loaderr.Errorf(path+".to", "set to to the name of a clip in this file", "resource: music transition %d to %q is not a clip", i, t.To)
		}
		if t.Via != "" && !seen[t.Via] {
			return loaderr.Errorf(path+".via", "set via to the name of a clip in this file, or omit it", "resource: music transition %d via %q is not a clip", i, t.Via)
		}
		switch t.At {
		case "immediate", "beat", "bar", "clipEnd":
		default:
			return loaderr.Errorf(path+".at", "set at to immediate, beat, bar or clipEnd", "resource: music transition %d at %q is invalid", i, t.At)
		}
		switch t.Enter {
		case "", "start", "sameTime", "sameBar":
		default:
			return loaderr.Errorf(path+".enter", "set enter to start, sameTime or sameBar, or omit it", "resource: music transition %d enter %q is invalid", i, t.Enter)
		}
		if err := checkNonNegative(path+".fadeOut", "music transition fadeOut", t.FadeOut); err != nil {
			return err
		}
		if err := checkNonNegative(path+".fadeIn", "music transition fadeIn", t.FadeIn); err != nil {
			return err
		}
	}
	stingers := make(map[string]bool, len(m.Stingers))
	for i, st := range m.Stingers {
		path := fmt.Sprintf("stingers[%d]", i)
		c := slices.IndexFunc(m.Clips, func(c MusicClip) bool { return c.Name == st.Clip })
		if c < 0 {
			return loaderr.Errorf(path+".clip", "set clip to the name of a clip in this file", "resource: music stinger %d clip %q is not a clip", i, st.Clip)
		}
		if stingers[st.Clip] {
			return loaderr.Errorf(path+".clip", "list each stinger clip once", "resource: music stinger clip %q is listed twice", st.Clip)
		}
		stingers[st.Clip] = true
		if m.Clips[c].Loop {
			return loaderr.Errorf(path+".clip", "name a clip without loop: true, since a stinger plays once over the music", "resource: music stinger clip %q loops", st.Clip)
		}
		switch st.At {
		case "", "immediate", "beat", "bar":
		default:
			return loaderr.Errorf(path+".at", "set at to immediate, beat or bar, or omit it for beat", "resource: music stinger %d at %q is invalid", i, st.At)
		}
	}
	if p := m.Playlist; p != nil {
		if p.Order != "" && p.Order != "linear" && p.Order != "sequential" && p.Order != "shuffle" {
			return loaderr.Errorf("playlist.order", "set order to linear, sequential or shuffle", "resource: music playlist order %q is invalid", p.Order)
		}
		if err := checkNonNegative("playlist.crossfade", "music playlist crossfade", p.Crossfade); err != nil {
			return err
		}
	}
	return nil
}

// validResourcePath reports whether p is a slash-separated path relative to the project root, as fs.ValidPath requires, other than the root itself.
func validResourcePath(p string) bool { return fs.ValidPath(p) && p != "." }

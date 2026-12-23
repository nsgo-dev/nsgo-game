// Package cues is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package cues maps named gameplay cue events to presentation handlers.
//
// The package contains only the deterministic data and event boundary. A game supplies Hooks to connect handlers to particles, sound, camera and sprites. This keeps cue data usable by headless simulations and dedicated servers.
package cues

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// CurrentVersion is the cue mapping file version this package reads and writes.
const CurrentVersion = 1

// SchemaURL is the published JSON Schema URL for version 1 cue mapping files.
const SchemaURL = "https://nsgo.games/schemas/cues.v1.json"

// MaxCues bounds the cues in one set.
const MaxCues = 4096

const fixCues = "write cues as version: 1 YAML with unique dotted cue tags, each setting once or whileActive and at least one handler"

// Duration is a Go duration string in YAML, such as 250ms or 1.5s.
type Duration time.Duration

// MarshalYAML writes d as a Go duration string.
func (d Duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// UnmarshalYAML reads a non-negative Go duration string.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return errors.New("duration must be a string such as 250ms")
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return err
	}
	if v < 0 {
		return errors.New("duration must not be negative")
	}
	*d = Duration(v)
	return nil
}

// Set is a versioned cue mapping file.
type Set struct {
	// Version is the schema version, always CurrentVersion (1).
	Version int `yaml:"version"`
	// Cues maps unique gameplay cue tags to their client presentation handlers.
	Cues []Cue `yaml:"cues"`
}

// Cue maps one gameplay tag to presentation handlers. Once makes the cue react to EventExecuted (a one-shot such as a hit spark), WhileActive makes it react to EventAdded and EventRemoved (a loop such as burning); a cue may set both.
type Cue struct {
	// Tag is the unique dotted gameplay tag for this cue, such as cue.hit.fire or cue.status.burning.
	Tag string `yaml:"tag"`
	// Once enables one-shot playback when EventExecuted is dispatched.
	Once bool `yaml:"once,omitempty"`
	// WhileActive enables continuous playback between EventAdded and EventRemoved.
	WhileActive bool `yaml:"whileActive,omitempty"`
	// Particles spawns a particle emitter or effect file on the target.
	Particles *Particles `yaml:"particles,omitempty"`
	// Sound plays a one-shot or looping sound file.
	Sound *Sound `yaml:"sound,omitempty"`
	// Shake triggers a camera shake.
	Shake *Shake `yaml:"shake,omitempty"`
	// Flash briefly tints the target sprite.
	Flash *Flash `yaml:"flash,omitempty"`
	// Animation names an animation state to enter on the target.
	Animation string `yaml:"animation,omitempty"`
}

// Particles names a particle effect file to spawn, optionally on an attach point of the target and at an offset from it.
//
// A once cue plays each emitter as a one-shot. An emitter with scheduled bursts and no stated duration plays its bursts but not its rate; an emitter with only a continuous rate and no stated duration emits one burst of round(rate * 0.15) particles. With a stated duration (Duration, or else the effect emitter's own duration), the emitter emits as authored, its rate and bursts, for that long and then stops, so a rate of r over a duration d emits r * d particles. A whileActive cue emits until the cue stops.
type Particles struct {
	// File is the project-relative path to a 2D particle emitter (.particles.yaml), a 3D particle emitter (.particles3d.yaml) or an effect (.effect.yaml) file; an effect's emitters spawn at the 2D attach point and its emitters3d at the 3D attach point.
	File string `yaml:"file"`
	// Attach names a target attach point or socket, such as chest or weapon.
	Attach string `yaml:"attach,omitempty"`
	// Offset shifts the emitter from the attach point in world units: points for 2D emitters, metres for 3D emitters.
	Offset *Offset `yaml:"offset,omitempty"`
	// Duration is how long a once cue's emitters emit, as a Go duration string such as 300ms; it overrides each effect emitter's own duration. It is only valid on a once cue.
	Duration Duration `yaml:"duration,omitempty"`
	// Params optionally sets declared parameter overrides when File is a particle effect (.effect.yaml) file.
	Params map[string]any `yaml:"params,omitempty"`
}

// Sound names a sound file to play; Loop keeps it playing while the cue is active.
type Sound struct {
	// File is the project-relative path to a sound definition (.sound.yaml) or audio clip.
	File string `yaml:"file"`
	// Loop repeats the sound until the cue stops.
	Loop bool `yaml:"loop,omitempty"`
}

// Shake is a translational camera shake that starts at Amplitude and fades to zero over Duration.
type Shake struct {
	// Amplitude is the peak camera displacement along each axis (finite and non-negative): points for a 2D camera, metres for a 3D camera.
	Amplitude float64 `yaml:"amplitude"`
	// Duration is how long the shake lasts as a Go duration string such as 100ms.
	Duration Duration `yaml:"duration"`
}

// Flash tints the target sprite with Color, a name or #rrggbb string the game resolves, for Duration.
//
// The flash composites by linear interpolation in sRGB: each color channel of every sprite pixel moves toward Color by a strength that starts at Color's alpha (1 unless written #rrggbbaa) and falls linearly to zero over Duration, and the pixel's own alpha is kept. At strength k a channel c becomes c + (Color - c) * k.
type Flash struct {
	// Color is the tint color name or hex string such as #ff8800.
	Color string `yaml:"color"`
	// Duration is how long the tint lasts as a Go duration string such as 50ms.
	Duration Duration `yaml:"duration"`
}

// Offset is a position relative to the particle attach point.
type Offset struct {
	// X is the horizontal offset.
	X float64 `yaml:"x,omitempty"`
	// Y is the vertical offset.
	Y float64 `yaml:"y,omitempty"`
	// Z is the depth offset.
	Z float64 `yaml:"z,omitempty"`
}

// isValidCueTag reports whether s matches ^[A-Za-z][A-Za-z0-9_-]*(\.[A-Za-z][A-Za-z0-9_-]*)*$.
func isValidCueTag(s string) bool {
	if len(s) == 0 {
		return false
	}
	segStart := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if segStart {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
				return false
			}
			segStart = false
			continue
		}
		if c == '.' {
			segStart = true
			continue
		}
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return !segStart
}

// Parse decodes and validates one cue mapping file. Unknown fields, duplicate keys and trailing YAML documents are refused.
func Parse(data []byte) (*Set, error) {
	set, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCues)
	}
	return set, nil
}

func parse(data []byte) (*Set, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixCues, "cues: empty cue set")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var set Set
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("cues: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the cue set; remove the trailing --- document", "cues: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("cues: decode: %w", err)
	}
	if err := Validate(&set); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&set)
	// Encode writes no cues as "cues: []", so read it that way; a Set then equals the one its own encoding parses to.
	if set.Cues == nil {
		set.Cues = []Cue{}
	}
	return &set, nil
}

// Encode validates set and writes it as deterministic two-space YAML, cues in set order. Parse reads the result back to an equal Set.
func Encode(set *Set) ([]byte, error) {
	if err := Validate(set); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(set)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("cues: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("cues: encode: %w", err)
	}
	return b.Bytes(), nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// Validate checks cue tags, uniqueness, handler fields and limits.
func Validate(set *Set) error {
	if set == nil {
		return loaderr.Errorf("", fixCues, "cues: nil set")
	}
	if set.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "cues: unsupported version %d (want %d)", set.Version, CurrentVersion)
	}
	if len(set.Cues) > MaxCues {
		return loaderr.Errorf("cues", fmt.Sprintf("reduce cues to at most %d entries", MaxCues), "cues: %d cues, more than %d", len(set.Cues), MaxCues)
	}
	seen := make(map[string]bool, len(set.Cues))
	for i := range set.Cues {
		c := &set.Cues[i]
		base := loaderr.Path("cues", i)
		if !isValidCueTag(c.Tag) {
			return loaderr.Errorf(loaderr.Join(base, "tag"), "write the tag as dot-separated names of ASCII letters, digits, '_' and '-', each starting with a letter, such as cue.hit.fire", "cues: cues[%d].tag %q is not a dotted tag", i, c.Tag)
		}
		if seen[c.Tag] {
			return loaderr.Errorf(loaderr.Join(base, "tag"), "give each cue a unique tag", "cues: duplicate cue tag %q", c.Tag)
		}
		seen[c.Tag] = true
		if !c.Once && !c.WhileActive {
			return loaderr.Errorf(loaderr.Join(base, "tag"), "set once: true, whileActive: true, or both", "cues: cue %q must set once or whileActive", c.Tag)
		}
		if c.Particles == nil && c.Sound == nil && c.Shake == nil && c.Flash == nil && c.Animation == "" {
			return loaderr.Errorf(loaderr.Join(base, "tag"), "add particles, sound, shake, flash or animation", "cues: cue %q has no handler", c.Tag)
		}
		if p := c.Particles; p != nil {
			if strings.TrimSpace(p.File) == "" {
				return loaderr.Errorf(loaderr.Join(base, "particles"), "set particles.file to a particle effect file", "cues: cue %q particles.file is empty", c.Tag)
			}
			if o := p.Offset; o != nil && (!finite(o.X) || !finite(o.Y) || !finite(o.Z)) {
				return loaderr.Errorf(loaderr.Join(base, "particles", "offset"), "set offset x, y and z to finite numbers", "cues: cue %q particles.offset is not finite", c.Tag)
			}
			if p.Duration < 0 {
				return loaderr.Errorf(loaderr.Join(base, "particles", "duration"), "set particles.duration to a non-negative duration such as 300ms", "cues: cue %q particles.duration is negative", c.Tag)
			}
			if p.Duration != 0 && !c.Once {
				return loaderr.Errorf(loaderr.Join(base, "particles", "duration"), "remove particles.duration or set once: true; a whileActive cue emits until it stops", "cues: cue %q particles.duration is only valid on a once cue", c.Tag)
			}
		}
		if c.Sound != nil && strings.TrimSpace(c.Sound.File) == "" {
			return loaderr.Errorf(loaderr.Join(base, "sound"), "set sound.file to a sound file", "cues: cue %q sound.file is empty", c.Tag)
		}
		if c.Shake != nil && (!finite(c.Shake.Amplitude) || c.Shake.Amplitude < 0) {
			return loaderr.Errorf(loaderr.Join(base, "shake", "amplitude"), "set amplitude to a finite non-negative number", "cues: cue %q shake.amplitude %v is not a finite non-negative number", c.Tag, c.Shake.Amplitude)
		}
		if c.Flash != nil && strings.TrimSpace(c.Flash.Color) == "" {
			return loaderr.Errorf(loaderr.Join(base, "flash"), "set flash.color", "cues: cue %q flash.color is empty", c.Tag)
		}
	}
	return nil
}

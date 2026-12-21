package resource

import (
	"fmt"
	"io/fs"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
)

// DefaultSoundBus is the mixer group a Sound with no bus plays in.
const DefaultSoundBus = "effects"

// Sound describes a deterministic randomized sound cue and optional 3D attenuation. NewCue and LoadCue turn it into a sound.Cue.
type Sound struct {
	Header `yaml:",inline"`
	Name   string `yaml:"name,omitempty"`
	// Bus is the mixer group the sound plays in; empty plays in DefaultSoundBus.
	Bus string `yaml:"bus,omitempty"`
	// Limit is the most voices of the whole sound at once, all variants together; with Limit playing, the next stops the oldest. 0 sets no limit.
	Limit int `yaml:"limit,omitempty"`
	// Mode picks the variants: randomNoRepeat (the default) at random without playing one twice in a row, random at random with repeats, or sequential in order.
	Mode    string     `yaml:"mode,omitempty"`
	Pitch   [2]float32 `yaml:"pitch,omitempty"`
	Volume  [2]float32 `yaml:"volume,omitempty"`
	Doppler bool       `yaml:"doppler,omitempty"`
	// Seed fixes the sequence of variants, pitches and volumes, the same on every run; 0 gives each cue built from the file a sequence of its own.
	Seed     uint64         `yaml:"seed,omitempty"`
	Variants []SoundVariant `yaml:"variants"`
	Spatial  *SoundSpatial  `yaml:"spatial,omitempty"`
	Caption  *SoundCaption  `yaml:"caption,omitempty"`
}

// BusName returns the mixer group s plays in: Bus, or DefaultSoundBus when Bus is empty.
func (s *Sound) BusName() string {
	if s.Bus == "" {
		return DefaultSoundBus
	}
	return s.Bus
}

// CueOptions returns the sound.CueOptions s describes: one clip per variant, named by its source and without an effect, the variants' weights (an omitted weight counts as 1), the pitch and volume ranges, the mode, the caption, and Limit as the cue's shared voice limit.
func (s *Sound) CueOptions() sound.CueOptions {
	clips := make([]sound.Clip, len(s.Variants))
	weights := make([]float64, len(s.Variants))
	weighted := false
	for i, v := range s.Variants {
		clips[i] = sound.Clip{Name: v.Source}
		weights[i] = 1
		if v.Weight > 0 {
			weights[i] = float64(v.Weight)
			weighted = true
		}
	}
	opts := sound.CueOptions{
		Clips:       clips,
		PitchMin:    float64(s.Pitch[0]),
		PitchMax:    float64(s.Pitch[1]),
		VolumeMin:   float64(s.Volume[0]),
		VolumeMax:   float64(s.Volume[1]),
		AllowRepeat: s.Mode == "random",
		Sequential:  s.Mode == "sequential",
		Limit:       s.Limit,
		Caption:     s.Caption.SoundCaption(),
	}
	if weighted {
		opts.Weights = weights
	}
	return opts
}

// CueSeed returns the seed a cue built from s starts from: seed when it is not 0, else s.Seed when that is not 0, else a new random seed, so cues built without either play sequences of their own.
func (s *Sound) CueSeed(seed uint64) uint64 {
	if seed != 0 {
		return seed
	}
	if s.Seed != 0 {
		return s.Seed
	}
	for seed == 0 {
		seed = rand.Uint64()
	}
	return seed
}

// NewCue returns the cue s describes (CueOptions), seeded with CueSeed(seed), with no effects yet: give each variant's effect to the cue with Cue.SetEffect as it loads, or use LoadCue to load them all.
func (s *Sound) NewCue(seed uint64) *sound.Cue {
	return sound.NewCue(s.CueSeed(seed), s.CueOptions())
}

// LoadCue builds the cue s describes, as NewCue does, loads every variant through m.LoadEffect from open(source) into BusName with no per-variant limit, and calls done once with the cue when all have loaded, its clips holding the loaded effects. The cue owns them: call its Close when done with it. When a variant fails to load, done receives the error instead, naming the variant, and the effects already loaded are closed.
func (s *Sound) LoadCue(m *sound.Mixer, open func(source string) audio.Source, seed uint64, done func(*sound.Cue, error)) {
	cue := s.NewCue(seed)
	bus := s.BusName()
	remaining := len(s.Variants)
	if remaining == 0 {
		if done != nil {
			done(cue, nil)
		}
		return
	}
	failed := false
	for i, v := range s.Variants {
		m.LoadEffect(open(v.Source), bus, 0, func(eff *sound.Effect, err error) {
			if failed {
				eff.Close()
				return
			}
			if err != nil {
				failed = true
				cue.Close()
				if done != nil {
					done(nil, fmt.Errorf("resource: sound variant %d (%s): %w", i, v.Source, err))
				}
				return
			}
			cue.SetEffect(i, eff)
			remaining--
			if remaining == 0 && done != nil {
				done(cue, nil)
			}
		})
	}
}

// SoundCaption describes an optional accessibility caption attached to a sound resource.
// Key is an l10n string table key (or literal fallback label), Kind classifies the cue
// ("sfx", "important", "music", or "chatter"; empty defaults to "sfx"), and MinInterval
// debounces rapid repeats (such as "250ms").
type SoundCaption struct {
	Key         string        `yaml:"key"`
	Kind        string        `yaml:"kind,omitempty"`
	MinInterval time.Duration `yaml:"minInterval,omitempty"`
}

// SoundCaption returns c converted into a runtime sound.Caption (zero value when c is nil).
func (c *SoundCaption) SoundCaption() sound.Caption {
	if c == nil {
		return sound.Caption{}
	}
	kind := sound.CaptionKind(c.Kind)
	if kind == "" {
		kind = sound.CaptionSFX
	}
	return sound.Caption{
		Key:         c.Key,
		Kind:        kind,
		MinInterval: c.MinInterval,
	}
}

// SoundVariant is one source clip and its relative selection weight.
type SoundVariant struct {
	Source string  `yaml:"source"`
	Weight float32 `yaml:"weight,omitempty"`
}

// SoundSpatial describes optional distance attenuation, distance low-pass cutoff, directional cone,
// and 3D acoustic occlusion settings.
type SoundSpatial struct {
	Near        float32         `yaml:"near,omitempty"`
	Far         float32         `yaml:"far,omitempty"`
	Rolloff     string          `yaml:"rolloff,omitempty"`
	FarCutoffHz float32         `yaml:"farCutoffHz,omitempty"`
	Cone        *SoundCone      `yaml:"cone,omitempty"`
	Occlusion   *SoundOcclusion `yaml:"occlusion,omitempty"`
}

// SoundOcclusion configures optional 3D acoustic occlusion and multi-ray soft-edge sampling for a sound resource.
type SoundOcclusion struct {
	// Disabled opts this sound out of 3D occlusion/obstruction processing when true.
	Disabled bool `yaml:"disabled,omitempty"`
	// SourceRadius is the emitter radius in world units for multi-ray soft-edge sampling (>= 0).
	SourceRadius float32 `yaml:"sourceRadius,omitempty" schema:"minimum=0"`
	// SampleRays overrides the number of occlusion sample rays in [1, 9] (0 uses the engine default).
	SampleRays int `yaml:"sampleRays,omitempty" schema:"minimum=0,maximum=9"`
}

// SoundCone describes the full inner and outer cone angles in radians.
type SoundCone struct {
	Inner     float32 `yaml:"inner,omitempty"`
	Outer     float32 `yaml:"outer,omitempty"`
	OuterGain float32 `yaml:"outerGain,omitempty"`
}

// Kind returns KindSound.
func (s *Sound) Kind() Kind { return KindSound }

// Validate checks the header and that the voice limit, pitch, volume and other ranges are valid, returning a *loaderr.Error naming the field at fault.
func (s *Sound) Validate() error {
	if s == nil {
		return loaderr.Errorf("", "provide sound", "resource: nil sound")
	}
	if err := s.Header.validate(KindSound); err != nil {
		return err
	}
	if s.Limit < 0 {
		return loaderr.Errorf("limit", "set limit to a non-negative voice count", "resource: sound limit %d must be non-negative", s.Limit)
	}
	if err := soundRange("pitch", s.Pitch, false); err != nil {
		return err
	}
	if err := soundRange("volume", s.Volume, true); err != nil {
		return err
	}
	if len(s.Variants) == 0 {
		return loaderr.Errorf("variants", "provide at least one source clip", "resource: sound must have at least one variant")
	}
	for i, v := range s.Variants {
		if v.Source == "" || !fs.ValidPath(v.Source) || v.Source == "." {
			return loaderr.Errorf(fmt.Sprintf("variants[%d].source", i), "set source to a slash-separated project-relative audio path", "resource: sound variant %d source %q is not a valid project path", i, v.Source)
		}
		if math.IsNaN(float64(v.Weight)) || math.IsInf(float64(v.Weight), 0) || v.Weight < 0 {
			return loaderr.Errorf(fmt.Sprintf("variants[%d].weight", i), "set weight to a finite number >= 0", "resource: sound variant %d weight %v must be finite and non-negative", i, v.Weight)
		}
	}
	if s.Mode != "" && s.Mode != "random" && s.Mode != "randomNoRepeat" && s.Mode != "sequential" {
		return loaderr.Errorf("mode", "choose random, randomNoRepeat or sequential", "resource: sound mode %q is invalid", s.Mode)
	}
	if s.Spatial != nil {
		if !finiteNonNegative(s.Spatial.Near) || !finiteNonNegative(s.Spatial.Far) || s.Spatial.Far < s.Spatial.Near {
			return loaderr.Errorf("spatial", "set near and far to finite non-negative distances with far >= near", "resource: sound spatial range is invalid")
		}
		if s.Spatial.Rolloff != "" && s.Spatial.Rolloff != "linear" && s.Spatial.Rolloff != "inverse" && s.Spatial.Rolloff != "exponential" {
			return loaderr.Errorf("spatial.rolloff", "choose linear, inverse or exponential", "resource: sound spatial rolloff %q is invalid", s.Spatial.Rolloff)
		}
		if !finiteNonNegative(s.Spatial.FarCutoffHz) {
			return loaderr.Errorf("spatial.farCutoffHz", "set farCutoffHz to a finite number >= 0", "resource: sound spatial farCutoffHz %v must be finite and non-negative", s.Spatial.FarCutoffHz)
		}
		if c := s.Spatial.Cone; c != nil {
			const maxAngle = float32(2 * math.Pi)
			if !finiteNonNegative(c.Inner) || !finiteNonNegative(c.Outer) || c.Inner > c.Outer || c.Outer > maxAngle {
				return loaderr.Errorf("spatial.cone", "set inner and outer to angles in [0, 2π] with inner <= outer", "resource: sound cone angles are invalid")
			}
			if math.IsNaN(float64(c.OuterGain)) || math.IsInf(float64(c.OuterGain), 0) || c.OuterGain < 0 || c.OuterGain > 1 {
				return loaderr.Errorf("spatial.cone.outerGain", "set outerGain to a finite number in [0, 1]", "resource: sound cone outerGain %v is invalid", c.OuterGain)
			}
		}
		if o := s.Spatial.Occlusion; o != nil {
			if !finiteNonNegative(o.SourceRadius) {
				return loaderr.Errorf("spatial.occlusion.sourceRadius", "set sourceRadius to a finite number >= 0", "resource: sound spatial occlusion sourceRadius %v must be finite and non-negative", o.SourceRadius)
			}
			if o.SampleRays < 0 || o.SampleRays > sound.MaxAcousticSampleRays {
				return loaderr.Errorf("spatial.occlusion.sampleRays", "set sampleRays to an integer in [0, 9]", "resource: sound spatial occlusion sampleRays %d must be in [0, %d]", o.SampleRays, sound.MaxAcousticSampleRays)
			}
		}
	}
	if s.Caption != nil {
		if strings.TrimSpace(s.Caption.Key) == "" {
			return loaderr.Errorf("caption.key", "set caption.key to a non-empty localization key or label", "resource: sound caption key must not be empty")
		}
		switch s.Caption.Kind {
		case "", string(sound.CaptionSFX), string(sound.CaptionImportant), string(sound.CaptionMusic), string(sound.CaptionChatter):
		default:
			return loaderr.Errorf("caption.kind", "choose sfx, important, music or chatter", "resource: sound caption kind %q is invalid", s.Caption.Kind)
		}
		if s.Caption.MinInterval < 0 {
			return loaderr.Errorf("caption.minInterval", "set caption.minInterval to a non-negative duration such as 250ms", "resource: sound caption minInterval %v must be non-negative", s.Caption.MinInterval)
		}
	}
	return nil
}

func soundRange(field string, values [2]float32, unit bool) error {
	if !finiteNonNegative(values[0]) || !finiteNonNegative(values[1]) || values[1] < values[0] || (unit && values[1] > 1) {
		fix := "set both values to finite non-negative numbers with max >= min"
		if unit {
			fix = "set both values to finite numbers in [0, 1] with max >= min"
		}
		return loaderr.Errorf(field, fix, "resource: sound %s range is invalid", field)
	}
	return nil
}

func finiteNonNegative(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) && v >= 0
}

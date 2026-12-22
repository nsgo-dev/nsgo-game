package resource

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"go.yaml.in/yaml/v3"
)

// SoundBlend is a parameter-driven blend of looping layers, such as engine loops recorded at RPM steps, wind by speed or rain by intensity: one or two sets of looping clips, each layer playing at a parameter value or over a range with fades, crossfaded by the parameter and, with pitch, played at rate parameter/value. A second set is crossfaded in by a second axis, such as an engine's throttle. sound.Mixer.Blend plays it.
type SoundBlend struct {
	Header `yaml:",inline"`
	// Name optionally labels the blend.
	Name string `yaml:"name,omitempty"`
	// Parameter optionally names the parameter the layers are placed on, such as "rpm" or "speed".
	Parameter string `yaml:"parameter,omitempty"`
	// CrossfadeParameter optionally names the second axis that crossfades from the first set (0) to the second (1), such as "throttle".
	CrossfadeParameter string `yaml:"crossfadeParameter,omitempty"`
	// Curve is how layers fade over their ranges and the two sets into each other: equalPower (the default) keeps the summed power of uncorrelated loops, linear their summed amplitude.
	Curve string `yaml:"curve,omitempty"`
	// Pitch plays each layer at rate parameter/value, held to [0.5, 2], so a loop recorded at value RPM follows the engine's RPM.
	Pitch bool `yaml:"pitch,omitempty"`
	// Sets holds one or two sets of layers; with two, the crossfade parameter fades from the first to the second.
	Sets []SoundBlendSet `yaml:"sets"`
}

// SoundBlendSet is one set of layers crossfaded by the parameter, such as an engine's on-load or off-load loops.
type SoundBlendSet struct {
	// Name optionally labels the set, such as "on" or "off".
	Name string `yaml:"name,omitempty"`
	// Layers holds 1 to 64 layers. Either every layer has a range or none has: layers without one blend between neighbours by value, which must rise from layer to layer.
	Layers []SoundBlendLayer `yaml:"layers"`
}

// SoundBlendLayer is one looping clip and where on the parameter it plays: at full volume at value, crossfading with its neighbours, or, with range, between range's ends, fading in over fadeIn above the low end and out over fadeOut below the high end.
type SoundBlendLayer struct {
	// Source is the clip's project-relative audio path.
	Source string `yaml:"source"`
	// Value is the parameter value the clip was recorded at, such as the RPM of an engine loop; it must be above 0 when pitch is on.
	Value float32 `yaml:"value,omitempty"`
	// Range is the [min, max] parameter range the layer plays over, with min below max; omit it to blend the layer between its neighbours by value.
	Range []float32 `yaml:"range,omitempty,flow"`
	// FadeIn is how far above the range's min the layer reaches full volume, in parameter units.
	FadeIn float32 `yaml:"fadeIn,omitempty"`
	// FadeOut is how far below the range's max the layer starts fading out, in parameter units; fadeIn plus fadeOut stay within the range's width.
	FadeOut float32 `yaml:"fadeOut,omitempty"`
}

// Kind returns KindSoundBlend.
func (b *SoundBlend) Kind() Kind { return KindSoundBlend }

// Blend converts b into a sound.Blend, so *SoundBlend satisfies sound.BlendSource and can be passed directly to sound.Mixer.Blend.
func (b *SoundBlend) Blend() sound.Blend {
	if b == nil {
		return sound.Blend{}
	}
	out := sound.Blend{
		Name:               b.Name,
		Parameter:          b.Parameter,
		CrossfadeParameter: b.CrossfadeParameter,
		Curve:              sound.BlendCurve(b.Curve),
		Pitch:              b.Pitch,
	}
	if len(b.Sets) > 0 {
		out.Sets = make([]sound.BlendSet, len(b.Sets))
		for i, s := range b.Sets {
			set := sound.BlendSet{Name: s.Name}
			if len(s.Layers) > 0 {
				set.Layers = make([]sound.BlendLayer, len(s.Layers))
				for j, l := range s.Layers {
					set.Layers[j] = sound.BlendLayer{
						Source:  l.Source,
						Value:   l.Value,
						Range:   slices.Clone(l.Range),
						FadeIn:  l.FadeIn,
						FadeOut: l.FadeOut,
					}
				}
			}
			out.Sets[i] = set
		}
	}
	return out
}

// Validate checks the header, everything sound.Blend.Validate checks, and that every source is a project-relative path, returning a *loaderr.Error naming the field at fault.
func (b *SoundBlend) Validate() error {
	if b == nil {
		return loaderr.Errorf("", "provide a sound blend", "resource: nil sound blend")
	}
	if err := b.Header.validate(KindSoundBlend); err != nil {
		return err
	}
	if err := b.Blend().Validate(); err != nil {
		var fe *sound.BlendFieldError
		if errors.As(err, &fe) {
			return loaderr.Errorf(fe.Field, fe.Fix, "resource: sound blend: %s", fe.Problem)
		}
		return loaderr.Errorf("", "check the sound blend's sets and layers", "resource: sound blend: %v", err)
	}
	for i, s := range b.Sets {
		for j, l := range s.Layers {
			if !validResourcePath(l.Source) {
				return loaderr.Errorf(loaderr.Path("sets", i, "layers", j, "source"), "set source to a slash-separated project-relative audio path", "resource: sound blend source %q is invalid", l.Source)
			}
		}
	}
	return nil
}

// Kiln's engine loop manifest, as kiln enginesound writes it (version 1).
type kilnEngineManifest struct {
	Version    int              `yaml:"version"`
	Engine     kilnEngine       `yaml:"engine"`
	SampleRate int              `yaml:"sampleRate"`
	Curve      string           `yaml:"curve"`
	Loops      []kilnEngineLoop `yaml:"loops"`
	Crossfades []kilnEngineFade `yaml:"crossfades"`
}

type kilnEngine struct {
	Preset    string  `yaml:"preset"`
	Electric  bool    `yaml:"electric"`
	Cylinders int     `yaml:"cylinders"`
	Strokes   int     `yaml:"strokes"`
	IdleRPM   float64 `yaml:"idleRpm"`
	MaxRPM    float64 `yaml:"maxRpm"`
	Seed      uint64  `yaml:"seed"`
}

type kilnEngineLoop struct {
	File     string  `yaml:"file"`
	Load     string  `yaml:"load"`
	StepRPM  int     `yaml:"stepRpm"`
	RPM      float64 `yaml:"rpm"`
	Frames   int     `yaml:"frames"`
	Seconds  float64 `yaml:"seconds"`
	Cycles   int     `yaml:"cycles"`
	Firings  int     `yaml:"firings"`
	FiringHz float64 `yaml:"firingHz"`
	MinRPM   float64 `yaml:"minRpm"`
	MaxRPM   float64 `yaml:"maxRpm"`
	MinRate  float64 `yaml:"minRate"`
	MaxRate  float64 `yaml:"maxRate"`
}

type kilnEngineFade struct {
	Load     string  `yaml:"load"`
	From     string  `yaml:"from"`
	To       string  `yaml:"to"`
	StartRPM float64 `yaml:"startRpm"`
	EndRPM   float64 `yaml:"endRpm"`
}

const fixKilnEngine = "pass the <name>.engine.yaml manifest that kiln enginesound wrote, unchanged"

// ParseKilnEngine reads the version 1 engine loop manifest that Kiln's kiln enginesound writes (<name>.engine.yaml) and returns the SoundBlend it describes, so a game plays a Kiln loop set directly with sound.Mixer.Blend, or writes it as a soundBlend file with Encode. dir is the project-relative directory holding the manifest and its WAV files, which the layers' sources are joined to; "" or "." leaves the file names as they are.
//
// Each load becomes a set, off load first and on load second, so the crossfade parameter is the throttle: 0 plays the off-load loops and 1 the on-load loops. Each loop becomes a layer at its exact rpm over its [minRpm, maxRpm] range, and each crossfade between neighbours becomes the outgoing loop's fadeOut and the incoming loop's fadeIn over [startRpm, endRpm], with pitch on and the equal-power curve the manifest names. Unknown keys, another version, a curve other than equal-power, an unknown load, duplicate files and crossfades naming loops of another load are refused with a *loaderr.Error.
func ParseKilnEngine(data []byte, dir string) (*SoundBlend, error) {
	b, err := parseKilnEngine(data, dir)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixKilnEngine)
	}
	return b, nil
}

func parseKilnEngine(data []byte, dir string) (*SoundBlend, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixKilnEngine, "resource: kiln engine manifest: empty document")
	}
	var m kilnEngineManifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("resource: kiln engine manifest: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, loaderr.Errorf("", "keep a single YAML document in the manifest", "resource: kiln engine manifest: unexpected trailing YAML document")
	}
	if m.Version != 1 {
		return nil, loaderr.Errorf("version", "convert a version 1 manifest, as kiln enginesound writes", "resource: kiln engine manifest: unsupported version %d (want 1)", m.Version)
	}
	if m.Curve != "equal-power" {
		return nil, loaderr.Errorf("curve", "keep curve: equal-power, as kiln enginesound writes", "resource: kiln engine manifest: unsupported curve %q", m.Curve)
	}
	if len(m.Loops) == 0 {
		return nil, loaderr.Errorf("loops", "list the loops kiln enginesound wrote", "resource: kiln engine manifest lists no loops")
	}
	if dir == "." {
		dir = ""
	}
	// ref locates a loop's layer and keeps its manifest range, so fades are worked out in the manifest's float64 before they round to float32.
	type ref struct {
		set, layer int
		lo, hi     float64
	}
	loads := []string{"off", "on"}
	sets := make([]SoundBlendSet, len(loads))
	files := make(map[string]ref, len(m.Loops))
	for i, l := range m.Loops {
		field := loaderr.Path("loops", i)
		s := slices.Index(loads, l.Load)
		if s < 0 {
			return nil, loaderr.Errorf(loaderr.Join(field, "load"), "set load to on or off", "resource: kiln engine manifest: loop %q has unknown load %q", l.File, l.Load)
		}
		if _, dup := files[l.File]; dup || l.File == "" {
			return nil, loaderr.Errorf(loaderr.Join(field, "file"), "give every loop its own file", "resource: kiln engine manifest: loop file %q is empty or listed twice", l.File)
		}
		files[l.File] = ref{s, len(sets[s].Layers), l.MinRPM, l.MaxRPM}
		sets[s].Name = l.Load
		sets[s].Layers = append(sets[s].Layers, SoundBlendLayer{
			Source: path.Join(dir, l.File),
			Value:  float32(l.RPM),
			Range:  []float32{float32(l.MinRPM), float32(l.MaxRPM)},
		})
	}
	for i, f := range m.Crossfades {
		field := loaderr.Path("crossfades", i)
		from, okFrom := files[f.From]
		to, okTo := files[f.To]
		switch {
		case !okFrom:
			return nil, loaderr.Errorf(loaderr.Join(field, "from"), "set from to a loop's file", "resource: kiln engine manifest: crossfade from %q is not a loop", f.From)
		case !okTo:
			return nil, loaderr.Errorf(loaderr.Join(field, "to"), "set to to a loop's file", "resource: kiln engine manifest: crossfade to %q is not a loop", f.To)
		case from.set != to.set || loads[from.set] != f.Load:
			return nil, loaderr.Errorf(loaderr.Join(field, "load"), "crossfade loops of one load, the load the crossfade names", "resource: kiln engine manifest: crossfade %q to %q crosses loads", f.From, f.To)
		}
		out := &sets[from.set].Layers[from.layer]
		in := &sets[to.set].Layers[to.layer]
		out.FadeOut = float32(from.hi - f.StartRPM)
		in.FadeIn = float32(f.EndRPM - to.lo)
	}
	blend := &SoundBlend{
		Header:    NewHeader(KindSoundBlend),
		Name:      m.Engine.Preset,
		Parameter: "rpm",
		Curve:     string(sound.BlendEqualPower),
		Pitch:     true,
	}
	for _, s := range sets {
		if len(s.Layers) == 0 {
			continue
		}
		for j := range s.Layers {
			fitFades(&s.Layers[j])
		}
		blend.Sets = append(blend.Sets, s)
	}
	if len(blend.Sets) == 2 {
		blend.CrossfadeParameter = "throttle"
	}
	if err := blend.Validate(); err != nil {
		le, _ := loaderr.As(err)
		problem := err.Error()
		if le != nil {
			problem = le.Problem
		}
		return nil, loaderr.Errorf("", fixKilnEngine, "resource: kiln engine manifest describes an invalid sound blend: %s", problem)
	}
	return blend, nil
}

// fitFades trims l's fadeOut where Kiln's one-decimal rounding, carried into float32, leaves fadeIn plus fadeOut a hair wider than the range; a real overlap is left for Validate to refuse.
func fitFades(l *SoundBlendLayer) {
	width := float64(l.Range[1]) - float64(l.Range[0])
	excess := float64(l.FadeIn) + float64(l.FadeOut) - width
	if excess <= 0 || excess > 1e-3*math.Max(width, 1) {
		return
	}
	l.FadeOut = float32(width - float64(l.FadeIn))
	for l.FadeOut > 0 && float64(l.FadeIn)+float64(l.FadeOut) > width {
		l.FadeOut = math.Nextafter32(l.FadeOut, 0)
	}
}

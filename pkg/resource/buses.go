package resource

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"go.yaml.in/yaml/v3"
)

// BusLayout lays out a game's sound buses: the groups a sound.Mixer plays through and the DSP effect chain on each.
type BusLayout struct {
	Header `yaml:",inline"`
	// Name is an optional human-readable name.
	Name string `yaml:"name,omitempty"`
	// SpatialMode optionally selects the default 3D spatialization mode: stereo or hrtf.
	SpatialMode string `yaml:"spatialMode,omitempty"`
	// Buses are the layout's buses, each name once.
	Buses []Bus `yaml:"buses,omitempty"`
}

// Bus is one sound bus: a sound.Mixer group and its effects, applied in order.
type Bus struct {
	// Name is the mixer group's name, such as "music" or "effects".
	Name string `yaml:"name"`
	// Effects is the bus's effect chain, applied in order.
	Effects []BusEffect `yaml:"effects,omitempty"`
}

// BusEffect is one effect on a bus. Exactly one field must be set.
type BusEffect struct {
	// LowPass attenuates frequencies above its cutoff (sound.LowPass).
	LowPass *FilterEffect `yaml:"lowPass,omitempty"`
	// HighPass attenuates frequencies below its cutoff (sound.HighPass).
	HighPass *FilterEffect `yaml:"highPass,omitempty"`
	// Delay is a feedback echo (sound.Delay).
	Delay *DelayEffect `yaml:"delay,omitempty"`
	// Reverb is a room reverb (sound.Reverb).
	Reverb *ReverbEffect `yaml:"reverb,omitempty"`
	// Convolution reverberates with a recorded or baked impulse response file (sound.Convolution).
	Convolution *ConvolutionEffect `yaml:"convolution,omitempty"`
	// Gain scales every sample (sound.Gain).
	Gain *GainEffect `yaml:"gain,omitempty"`
	// Bitcrush lowers bit depth and sample rate (sound.Bitcrush).
	Bitcrush *BitcrushEffect `yaml:"bitcrush,omitempty"`
	// BandPass keeps the band around its frequency (sound.BandPass).
	BandPass *BandFilterEffect `yaml:"bandPass,omitempty"`
	// Notch cuts the band around its frequency (sound.Notch).
	Notch *BandFilterEffect `yaml:"notch,omitempty"`
	// PeakingEQ boosts or cuts one band by gain (sound.PeakingEQ).
	PeakingEQ *GainFilterEffect `yaml:"peakingEq,omitempty"`
	// LowShelf raises or lowers everything below its frequency (sound.LowShelf).
	LowShelf *GainFilterEffect `yaml:"lowShelf,omitempty"`
	// HighShelf raises or lowers everything above its frequency (sound.HighShelf).
	HighShelf *GainFilterEffect `yaml:"highShelf,omitempty"`
	// EQ shapes several peaking bands in order (sound.EQ).
	EQ *EQEffect `yaml:"eq,omitempty"`
	// Compressor compresses levels above its threshold (sound.Compressor).
	Compressor *CompressorEffect `yaml:"compressor,omitempty"`
	// Limiter clips every sample to its ceiling (sound.Limiter).
	Limiter *LimiterEffect `yaml:"limiter,omitempty"`
	// Distortion shapes a driven signal (sound.Distortion).
	Distortion *DistortionEffect `yaml:"distortion,omitempty"`
	// Chorus adds a modulated delay copy (sound.Chorus).
	Chorus *ChorusEffect `yaml:"chorus,omitempty"`
	// Phaser sweeps all-pass stages with feedback (sound.Phaser).
	Phaser *PhaserEffect `yaml:"phaser,omitempty"`
	// PitchShift retunes by semitones without changing duration (sound.PitchShift).
	PitchShift *PitchShiftEffect `yaml:"pitchShift,omitempty"`
	// Panner moves a stereo signal between channels (sound.Panner).
	Panner *PannerEffect `yaml:"panner,omitempty"`
	// StereoWidth narrows or widens a stereo signal (sound.StereoWidth).
	StereoWidth *StereoWidthEffect `yaml:"stereoWidth,omitempty"`
	// Binaural spatializes a stereo signal with HRTF binaural cues (sound.Binaural).
	Binaural *BinauralEffect `yaml:"binaural,omitempty"`
	// Custom is a plugin-registered bus effect built through sound.RegisterEffect.
	Custom *CustomEffect `yaml:"custom,omitempty"`
}

// CustomEffect configures a plugin-registered sound.BusEffect by its namespaced type and parameters.
type CustomEffect struct {
	// Type is the namespaced effect name registered with sound.RegisterEffect, such as "dynakit.compressor".
	Type string `yaml:"type"`
	// Params holds effect-specific parameters passed to the registered sound.EffectFactory.
	Params map[string]any `yaml:"params,omitempty"`
}

// MarshalYAML writes type first and params (when non-empty) with keys sorted in strict byte order for deterministic YAML output.
func (c CustomEffect) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	var typeNode yaml.Node
	if err := typeNode.Encode(c.Type); err != nil {
		return nil, err
	}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "type"},
		unwrapYAMLDoc(&typeNode),
	)
	if len(c.Params) > 0 {
		paramsNode, err := encodeSortedYAMLValue(c.Params)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "params"},
			paramsNode,
		)
	}
	return node, nil
}

func unwrapYAMLDoc(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		return n.Content[0]
	}
	return n
}

func encodeSortedYAMLValue(v any) (*yaml.Node, error) {
	switch val := v.(type) {
	case map[string]any:
		m := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range slices.Sorted(maps.Keys(val)) {
			var kn yaml.Node
			if err := kn.Encode(k); err != nil {
				return nil, err
			}
			vn, err := encodeSortedYAMLValue(val[k])
			if err != nil {
				return nil, err
			}
			m.Content = append(m.Content, unwrapYAMLDoc(&kn), vn)
		}
		return m, nil
	case []any:
		s := &yaml.Node{Kind: yaml.SequenceNode}
		for _, elem := range val {
			en, err := encodeSortedYAMLValue(elem)
			if err != nil {
				return nil, err
			}
			s.Content = append(s.Content, en)
		}
		return s, nil
	default:
		var n yaml.Node
		if err := n.Encode(v); err != nil {
			return nil, err
		}
		out := unwrapYAMLDoc(&n)
		sortYAMLMappings(out)
		return out, nil
	}
}

func sortYAMLMappings(n *yaml.Node) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			sortYAMLMappings(c)
		}
	case yaml.MappingNode:
		pairs := make([][2]*yaml.Node, 0, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			sortYAMLMappings(n.Content[i+1])
			pairs = append(pairs, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
		}
		slices.SortFunc(pairs, func(a, b [2]*yaml.Node) int {
			if c := strings.Compare(a[0].Value, b[0].Value); c != 0 {
				return c
			}
			return strings.Compare(a[0].Tag, b[0].Tag)
		})
		n.Content = n.Content[:0]
		for _, p := range pairs {
			n.Content = append(n.Content, p[0], p[1])
		}
	}
}

// BandFilterEffect is a band-pass or notch filter around Hz.
type BandFilterEffect struct {
	// Hz is the band center in hertz; it must be positive.
	Hz float64 `yaml:"hz"`
	// Q is the filter's resonance; 0 is Butterworth (1/sqrt(2)).
	Q float64 `yaml:"q,omitempty"`
}

// GainFilterEffect is a peaking or shelf filter around Hz with GainDB.
type GainFilterEffect struct {
	// Hz is the band center in hertz for a peaking filter, or the shelf corner; it must be positive.
	Hz float64 `yaml:"hz"`
	// GainDB is the boost or cut in dB.
	GainDB float64 `yaml:"gainDb"`
	// Q is the filter's resonance; 0 is Butterworth (1/sqrt(2)).
	Q float64 `yaml:"q,omitempty"`
}

// EQEffect is the peaking bands EQ applies in order.
type EQEffect struct {
	// Bands are the peaking bands, each with a center frequency, a gain and an optional resonance.
	Bands []EQBandEffect `yaml:"bands"`
}

// EQBandEffect is one band of EQ.
type EQBandEffect struct {
	// Hz is the band center or shelf corner in hertz; it must be positive.
	Hz float64 `yaml:"hz"`
	// GainDB is the boost or cut in dB.
	GainDB float64 `yaml:"gainDb"`
	// Q is the band's resonance; 0 is Butterworth (1/sqrt(2)).
	Q float64 `yaml:"q,omitempty"`
	// Kind selects the band shape: peaking (default when empty), lowShelf or highShelf.
	Kind string `yaml:"kind,omitempty"`
}

// CompressorEffect is a feed-forward peak compressor.
type CompressorEffect struct {
	// ThresholdDB is the level above which the compressor acts.
	ThresholdDB float64 `yaml:"thresholdDb"`
	// Ratio is how much the level above the threshold is compressed; it must be above 1.
	Ratio float64 `yaml:"ratio"`
	// AttackMs and ReleaseMs are the envelope times in milliseconds; 0 reacts at once.
	AttackMs  float64 `yaml:"attackMs,omitempty"`
	ReleaseMs float64 `yaml:"releaseMs,omitempty"`
	// Sidechain optionally names another bus in this layout whose level keys the compressor.
	Sidechain string `yaml:"sidechain,omitempty"`
}

// LimiterEffect limits every sample to its ceiling; when ReleaseMs is positive it runs as a lookahead true-peak limiter.
type LimiterEffect struct {
	// CeilingDB is the loudest level a sample may reach.
	CeilingDB float64 `yaml:"ceilingDb"`
	// ReleaseMs is the lookahead limiter's release time in milliseconds; 0 uses a sample clipper.
	ReleaseMs float64 `yaml:"releaseMs,omitempty"`
}

// DistortionEffect drives a signal and shapes it with a transfer curve.
type DistortionEffect struct {
	// Shape is clip, tanh or fold.
	Shape string `yaml:"shape"`
	// DriveDB is how much the signal is driven before shaping, in dB.
	DriveDB float64 `yaml:"driveDb,omitempty"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty"`
}

// ChorusEffect is a modulated-delay chorus.
type ChorusEffect struct {
	// RateHz is the sweep rate; it must be positive.
	RateHz float64 `yaml:"rateHz"`
	// DepthMs is the sweep depth around 20ms in milliseconds.
	DepthMs float64 `yaml:"depthMs,omitempty"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty"`
}

// PhaserEffect sweeps four all-pass stages.
type PhaserEffect struct {
	// RateHz is the sweep rate; it must be positive.
	RateHz float64 `yaml:"rateHz"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty"`
	// Feedback feeds the wet output back, from 0 to 0.9.
	Feedback float64 `yaml:"feedback,omitempty"`
}

// PitchShiftEffect retunes a signal by Semitones without changing its duration.
type PitchShiftEffect struct {
	// Semitones is the shift from -48 to 48.
	Semitones float64 `yaml:"semitones"`
}

// PannerEffect moves a stereo signal between the channels.
type PannerEffect struct {
	// Pan is -1 for the left channel, 0 for equal power and 1 for the right.
	Pan float64 `yaml:"pan"`
}

// StereoWidthEffect narrows or widens a stereo signal.
type StereoWidthEffect struct {
	// Width is 0 for mono, 1 unchanged and wider above 1.
	Width float64 `yaml:"width"`
}

// BinauralEffect spatializes a stereo signal with HRTF binaural filtering at a fixed azimuth and elevation.
type BinauralEffect struct {
	// AzimuthDeg is the horizontal angle in degrees in [-180, 180] (0 front, +90 right, -90 left, ±180 behind).
	AzimuthDeg float64 `yaml:"azimuthDeg,omitempty"`
	// ElevationDeg is the vertical angle in degrees in [-90, 90] (+90 above, 0 horizon, -90 below).
	ElevationDeg float64 `yaml:"elevationDeg,omitempty"`
}

// FilterEffect is a low-pass or high-pass biquad filter.
type FilterEffect struct {
	// CutoffHz is the cutoff frequency in hertz; it must be positive.
	CutoffHz float64 `yaml:"cutoffHz"`
	// Q is the filter's resonance; 0 is Butterworth (1/sqrt(2)).
	Q float64 `yaml:"q,omitempty"`
}

// DelayEffect is a feedback delay line.
type DelayEffect struct {
	// Seconds is the echo spacing; it must be positive.
	Seconds float64 `yaml:"seconds"`
	// Feedback is how much of each echo feeds the next, from 0 to 0.99.
	Feedback float64 `yaml:"feedback,omitempty"`
	// Wet is the dry/wet mix from 0 to 1.
	Wet float64 `yaml:"wet"`
}

// ReverbEffect is a comb and allpass room reverb.
type ReverbEffect struct {
	// RoomSize, Damping and Wet are each from 0 to 1.
	RoomSize float64 `yaml:"roomSize"`
	Damping  float64 `yaml:"damping,omitempty"`
	Wet      float64 `yaml:"wet"`
}

// ConvolutionEffect is a convolution reverb whose room is an impulse response WAV file.
type ConvolutionEffect struct {
	// IR is the impulse response's slash-separated path from the project root, such as rooms/hall.ir.wav: a mono or stereo PCM or float WAV of at most 10 seconds.
	IR string `yaml:"ir"`
	// Wet is the dry/wet mix from 0 to 1; a send bus uses 1.
	Wet float64 `yaml:"wet"`

	ir *sound.ImpulseResponse
}

// ImpulseResponse returns the impulse response BusLayout.LoadImpulseResponses read from IR, or nil before it has.
func (c *ConvolutionEffect) ImpulseResponse() *sound.ImpulseResponse {
	if c == nil {
		return nil
	}
	return c.ir
}

// GainEffect scales every sample by Factor.
type GainEffect struct {
	// Factor is the scale; it must be finite and non-negative.
	Factor float64 `yaml:"factor"`
}

// BitcrushEffect quantizes samples and holds frames for a lo-fi sound.
type BitcrushEffect struct {
	// Bits is the bit depth from 1 to 15.
	Bits int `yaml:"bits"`
	// Downsample holds every Downsample-th frame; 0 or 1 does not downsample.
	Downsample int `yaml:"downsample,omitempty"`
}

// Kind returns KindBusLayout.
func (b *BusLayout) Kind() Kind { return KindBusLayout }

// Validate checks the header, bus names and every effect's parameters.
func (b *BusLayout) Validate() error {
	if b == nil {
		return loaderr.Errorf("", "pass a non-nil *resource.BusLayout to Validate", "resource: nil bus layout")
	}
	if err := b.Header.validate(KindBusLayout); err != nil {
		return err
	}
	if b.SpatialMode != "" && b.SpatialMode != "stereo" && b.SpatialMode != "hrtf" {
		return loaderr.Errorf("spatialMode", "set spatialMode to stereo or hrtf, or omit it", "resource: bus layout spatialMode %q must be stereo or hrtf", b.SpatialMode)
	}
	seen := make(map[string]struct{}, len(b.Buses))
	for i := range b.Buses {
		bus := &b.Buses[i]
		bPath := fmt.Sprintf("buses[%d]", i)
		if bus.Name == "" {
			return loaderr.Errorf(bPath+".name", "set name to a non-empty mixer bus name such as music or effects", "resource: bus %d has an empty name", i)
		}
		if _, dup := seen[bus.Name]; dup {
			return loaderr.Errorf(bPath+".name", "give each sound bus a unique name", "resource: duplicate bus %q", bus.Name)
		}
		seen[bus.Name] = struct{}{}
		for j := range bus.Effects {
			if err := bus.Effects[j].validateAt(fmt.Sprintf("%s.effects[%d]", bPath, j), bus.Name, j); err != nil {
				return err
			}
		}
	}
	return b.validateSidechains(seen)
}

type sidechainEdge struct {
	busName   string
	effectIdx int
	fieldPath string
	target    string
}

func (b *BusLayout) validateSidechains(buses map[string]struct{}) error {
	edges := make(map[string][]sidechainEdge)
	for i := range b.Buses {
		bus := &b.Buses[i]
		for j := range bus.Effects {
			c := bus.Effects[j].Compressor
			if c == nil || c.Sidechain == "" {
				continue
			}
			fieldPath := fmt.Sprintf("buses[%d].effects[%d].compressor.sidechain", i, j)
			if c.Sidechain == bus.Name {
				return loaderr.Errorf(fieldPath, "set compressor.sidechain to another bus name so it does not form a cycle", "resource: bus %q effect %d: compressor sidechain cannot reference its own bus %q", bus.Name, j, c.Sidechain)
			}
			if _, ok := buses[c.Sidechain]; !ok {
				return loaderr.Errorf(fieldPath, "set compressor.sidechain to the name of an existing bus in this layout, or omit it", "resource: bus %q effect %d: compressor sidechain bus %q does not exist", bus.Name, j, c.Sidechain)
			}
			edges[bus.Name] = append(edges[bus.Name], sidechainEdge{
				busName:   bus.Name,
				effectIdx: j,
				fieldPath: fieldPath,
				target:    c.Sidechain,
			})
		}
	}
	if len(edges) == 0 {
		return nil
	}
	state := make(map[string]uint8, len(buses)) // 0=unvisited, 1=visiting, 2=done
	var dfs func(name string) error
	dfs = func(name string) error {
		state[name] = 1
		for _, edge := range edges[name] {
			switch state[edge.target] {
			case 1:
				return loaderr.Errorf(edge.fieldPath, "remove or redirect compressor.sidechain to break the sidechain cycle", "resource: bus %q effect %d: compressor sidechain %q forms a cycle", edge.busName, edge.effectIdx, edge.target)
			case 0:
				if err := dfs(edge.target); err != nil {
					return err
				}
			}
		}
		state[name] = 2
		return nil
	}
	for i := range b.Buses {
		name := b.Buses[i].Name
		if state[name] == 0 {
			if err := dfs(name); err != nil {
				return err
			}
		}
	}
	return nil
}

func unit64(v float64) bool { return v >= 0 && v <= 1 }

func finite64(v float64) bool { return v == v && v-v == 0 }

func (e *BusEffect) validateAt(ePath, busName string, idx int) error {
	set := 0
	for _, p := range []bool{e.LowPass != nil, e.HighPass != nil, e.Delay != nil, e.Reverb != nil, e.Convolution != nil, e.Gain != nil, e.Bitcrush != nil,
		e.BandPass != nil, e.Notch != nil, e.PeakingEQ != nil, e.LowShelf != nil, e.HighShelf != nil, e.EQ != nil,
		e.Compressor != nil, e.Limiter != nil, e.Distortion != nil, e.Chorus != nil, e.Phaser != nil, e.PitchShift != nil,
		e.Panner != nil, e.StereoWidth != nil, e.Binaural != nil, e.Custom != nil} {
		if p {
			set++
		}
	}
	if set != 1 {
		return loaderr.Errorf(ePath, "set exactly one effect on each entry: lowPass, highPass, delay, reverb, convolution, gain, bitcrush, bandPass, notch, peakingEq, lowShelf, highShelf, eq, compressor, limiter, distortion, chorus, phaser, pitchShift, panner, stereoWidth, binaural or custom", "resource: bus %q effect %d: exactly one effect must be set, got %d", busName, idx, set)
	}
	switch {
	case e.LowPass != nil:
		return e.LowPass.validateAt(ePath+".lowPass", "lowPass", busName, idx)
	case e.HighPass != nil:
		return e.HighPass.validateAt(ePath+".highPass", "highPass", busName, idx)
	case e.Delay != nil:
		d := e.Delay
		if !finite64(d.Seconds) || d.Seconds <= 0 || d.Seconds > 60 {
			return loaderr.Errorf(ePath+".delay.seconds", "set delay.seconds to a finite number in (0, 60]", "resource: bus %q effect %d: delay seconds %v must be in (0, 60]", busName, idx, d.Seconds)
		}
		if !finite64(d.Feedback) || d.Feedback < 0 || d.Feedback > 0.99 {
			return loaderr.Errorf(ePath+".delay.feedback", "set delay.feedback to a finite number in [0, 0.99]", "resource: bus %q effect %d: delay feedback %v must be in [0, 0.99]", busName, idx, d.Feedback)
		}
		if !unit64(d.Wet) {
			return loaderr.Errorf(ePath+".delay.wet", "set delay.wet to a finite number in [0, 1]", "resource: bus %q effect %d: delay wet %v must be in [0, 1]", busName, idx, d.Wet)
		}
	case e.Reverb != nil:
		r := e.Reverb
		if !unit64(r.RoomSize) || !unit64(r.Damping) || !unit64(r.Wet) {
			field := ePath + ".reverb.roomSize"
			if unit64(r.RoomSize) && !unit64(r.Damping) {
				field = ePath + ".reverb.damping"
			} else if unit64(r.RoomSize) && unit64(r.Damping) {
				field = ePath + ".reverb.wet"
			}
			return loaderr.Errorf(field, "set reverb roomSize, damping, and wet to numbers in [0, 1]", "resource: bus %q effect %d: reverb roomSize, damping and wet must be in [0, 1]", busName, idx)
		}
	case e.Convolution != nil:
		c := e.Convolution
		if c.IR == "" || !fs.ValidPath(c.IR) || c.IR == "." {
			return loaderr.Errorf(ePath+".convolution.ir", "set convolution.ir to the impulse response WAV's slash-separated path from the project root, such as rooms/hall.ir.wav", "resource: bus %q effect %d: convolution ir %q is not a valid project path", busName, idx, c.IR)
		}
		if !unit64(c.Wet) {
			return loaderr.Errorf(ePath+".convolution.wet", "set convolution.wet to a number in [0, 1]", "resource: bus %q effect %d: convolution wet %v must be in [0, 1]", busName, idx, c.Wet)
		}
	case e.Gain != nil:
		if !finite64(e.Gain.Factor) || e.Gain.Factor < 0 {
			return loaderr.Errorf(ePath+".gain.factor", "set gain.factor to a finite non-negative number", "resource: bus %q effect %d: gain factor %v must be finite and non-negative", busName, idx, e.Gain.Factor)
		}
	case e.Bitcrush != nil:
		if e.Bitcrush.Bits < 1 || e.Bitcrush.Bits > 15 {
			return loaderr.Errorf(ePath+".bitcrush.bits", "set bitcrush.bits to an integer in [1, 15]", "resource: bus %q effect %d: bitcrush bits %d must be in [1, 15]", busName, idx, e.Bitcrush.Bits)
		}
		if e.Bitcrush.Downsample < 0 {
			return loaderr.Errorf(ePath+".bitcrush.downsample", "set bitcrush.downsample to 0 or a positive integer", "resource: bus %q effect %d: bitcrush downsample %d must not be negative", busName, idx, e.Bitcrush.Downsample)
		}
	case e.BandPass != nil:
		return e.BandPass.validateAt(ePath+".bandPass", "bandPass", busName, idx)
	case e.Notch != nil:
		return e.Notch.validateAt(ePath+".notch", "notch", busName, idx)
	case e.PeakingEQ != nil:
		return e.PeakingEQ.validateAt(ePath+".peakingEq", "peakingEq", busName, idx)
	case e.LowShelf != nil:
		return e.LowShelf.validateAt(ePath+".lowShelf", "lowShelf", busName, idx)
	case e.HighShelf != nil:
		return e.HighShelf.validateAt(ePath+".highShelf", "highShelf", busName, idx)
	case e.EQ != nil:
		if len(e.EQ.Bands) == 0 {
			return loaderr.Errorf(ePath+".eq.bands", "list at least one peaking band under eq.bands", "resource: bus %q effect %d: eq has no bands", busName, idx)
		}
		for b := range e.EQ.Bands {
			if err := e.EQ.Bands[b].validateAt(fmt.Sprintf("%s.eq.bands[%d]", ePath, b), busName, idx); err != nil {
				return err
			}
		}
	case e.Compressor != nil:
		c := e.Compressor
		switch {
		case !finite64(c.ThresholdDB):
			return loaderr.Errorf(ePath+".compressor.thresholdDb", "set compressor.thresholdDb to a finite level in dBFS", "resource: bus %q effect %d: compressor thresholdDb must be finite", busName, idx)
		case !finite64(c.Ratio) || c.Ratio <= 1:
			return loaderr.Errorf(ePath+".compressor.ratio", "set compressor.ratio above 1", "resource: bus %q effect %d: compressor ratio %v must be above 1", busName, idx, c.Ratio)
		case !finite64(c.AttackMs) || c.AttackMs < 0 || !finite64(c.ReleaseMs) || c.ReleaseMs < 0:
			return loaderr.Errorf(ePath+".compressor.attackMs", "set compressor.attackMs and releaseMs to finite non-negative milliseconds", "resource: bus %q effect %d: compressor attack and release must be finite and non-negative", busName, idx)
		}
	case e.Limiter != nil:
		if !finite64(e.Limiter.CeilingDB) {
			return loaderr.Errorf(ePath+".limiter.ceilingDb", "set limiter.ceilingDb to a finite level in dBFS", "resource: bus %q effect %d: limiter ceilingDb must be finite", busName, idx)
		}
		if !finite64(e.Limiter.ReleaseMs) || e.Limiter.ReleaseMs < 0 {
			return loaderr.Errorf(ePath+".limiter.releaseMs", "set limiter.releaseMs to a finite non-negative number of milliseconds", "resource: bus %q effect %d: limiter releaseMs %v must be finite and non-negative", busName, idx, e.Limiter.ReleaseMs)
		}
	case e.Distortion != nil:
		d := e.Distortion
		if _, ok := distortionShapes[d.Shape]; !ok {
			return loaderr.Errorf(ePath+".distortion.shape", "set distortion.shape to clip, tanh or fold", "resource: bus %q effect %d: unknown distortion shape %q", busName, idx, d.Shape)
		}
		if !finite64(d.DriveDB) || !unit64(d.Mix) {
			return loaderr.Errorf(ePath+".distortion", "set distortion.driveDb finite and mix in [0, 1]", "resource: bus %q effect %d: distortion driveDb must be finite and mix in [0, 1]", busName, idx)
		}
	case e.Chorus != nil:
		c := e.Chorus
		if !finite64(c.RateHz) || c.RateHz <= 0 || !finite64(c.DepthMs) || c.DepthMs < 0 || !unit64(c.Mix) {
			return loaderr.Errorf(ePath+".chorus", "set chorus.rateHz above 0, depthMs 0 or more and mix in [0, 1]", "resource: bus %q effect %d: chorus rateHz must be positive, depthMs non-negative and mix in [0, 1]", busName, idx)
		}
	case e.Phaser != nil:
		p := e.Phaser
		if !finite64(p.RateHz) || p.RateHz <= 0 || !unit64(p.Mix) || !finite64(p.Feedback) || p.Feedback < 0 || p.Feedback > 0.9 {
			return loaderr.Errorf(ePath+".phaser", "set phaser.rateHz above 0, mix in [0, 1] and feedback in [0, 0.9]", "resource: bus %q effect %d: phaser rateHz must be positive, mix in [0, 1] and feedback in [0, 0.9]", busName, idx)
		}
	case e.PitchShift != nil:
		if !finite64(e.PitchShift.Semitones) || e.PitchShift.Semitones < -48 || e.PitchShift.Semitones > 48 {
			return loaderr.Errorf(ePath+".pitchShift.semitones", "set pitchShift.semitones from -48 to 48", "resource: bus %q effect %d: pitchShift semitones %v must be in [-48, 48]", busName, idx, e.PitchShift.Semitones)
		}
	case e.Panner != nil:
		if !finite64(e.Panner.Pan) || e.Panner.Pan < -1 || e.Panner.Pan > 1 {
			return loaderr.Errorf(ePath+".panner.pan", "set panner.pan from -1 to 1", "resource: bus %q effect %d: panner pan %v must be in [-1, 1]", busName, idx, e.Panner.Pan)
		}
	case e.StereoWidth != nil:
		if !finite64(e.StereoWidth.Width) || e.StereoWidth.Width < 0 || e.StereoWidth.Width > 4 {
			return loaderr.Errorf(ePath+".stereoWidth.width", "set stereoWidth.width from 0 to 4", "resource: bus %q effect %d: stereoWidth width %v must be in [0, 4]", busName, idx, e.StereoWidth.Width)
		}
	case e.Binaural != nil:
		if !finite64(e.Binaural.AzimuthDeg) || e.Binaural.AzimuthDeg < -180 || e.Binaural.AzimuthDeg > 180 {
			return loaderr.Errorf(ePath+".binaural.azimuthDeg", "set binaural.azimuthDeg from -180 to 180", "resource: bus %q effect %d: binaural azimuthDeg %v must be in [-180, 180]", busName, idx, e.Binaural.AzimuthDeg)
		}
		if !finite64(e.Binaural.ElevationDeg) || e.Binaural.ElevationDeg < -90 || e.Binaural.ElevationDeg > 90 {
			return loaderr.Errorf(ePath+".binaural.elevationDeg", "set binaural.elevationDeg from -90 to 90", "resource: bus %q effect %d: binaural elevationDeg %v must be in [-90, 90]", busName, idx, e.Binaural.ElevationDeg)
		}
	case e.Custom != nil:
		if err := e.Custom.validateAt(ePath+".custom", busName, idx); err != nil {
			return err
		}
	}
	return nil
}

func (c *CustomEffect) validateAt(cPath, busName string, idx int) error {
	if c.Type == "" {
		return loaderr.Errorf(cPath+".type", "set custom.type to a namespaced effect registered with sound.RegisterEffect, such as dynakit.compressor", "resource: bus %q effect %d: custom effect type is required", busName, idx)
	}
	if _, ok := sound.LookupEffect(c.Type); !ok {
		if prefix, ok := pluginPrefixOf(Kind(c.Type)); ok {
			return loaderr.Errorf(cPath+".type", fmt.Sprintf("install and register plugin %q providing bus effect %q", prefix, c.Type), "resource: bus %q effect %d: custom effect %q is not registered (requires plugin %q)", busName, idx, c.Type, prefix)
		}
		if !strings.Contains(c.Type, ".") {
			return loaderr.Errorf(cPath+".type", "set custom.type to a namespaced <plugin>.<name> effect registered with sound.RegisterEffect", "resource: bus %q effect %d: custom effect %q must be namespaced as <plugin>.<name>", busName, idx, c.Type)
		}
		return loaderr.Errorf(cPath+".type", "register the custom bus effect with sound.RegisterEffect before loading this layout", "resource: bus %q effect %d: custom effect %q is not registered", busName, idx, c.Type)
	}
	if _, err := sound.BuildEffect(c.Type, c.Params); err != nil {
		field := cPath + ".params"
		fix := fmt.Sprintf("check the parameters for custom effect %q", c.Type)
		if le, ok := loaderr.As(err); ok {
			if le.Field != "" {
				field = joinFieldPath(field, le.Field)
			}
			if le.Fix != "" {
				fix = le.Fix
			}
		}
		return loaderr.Errorf(field, fix, "resource: bus %q effect %d: custom effect %q: %w", busName, idx, c.Type, err)
	}
	return nil
}

func joinFieldPath(base, sub string) string {
	if sub == "" {
		return base
	}
	if strings.HasPrefix(sub, "[") {
		return base + sub
	}
	return base + "." + sub
}

// distortionShapes maps the distortion shapes a layout may name onto sound's.
var distortionShapes = map[string]sound.DistortionShape{
	"clip": sound.DistortionClip,
	"tanh": sound.DistortionTanh,
	"fold": sound.DistortionFold,
}

func (f *BandFilterEffect) validateAt(fPath, name, busName string, idx int) error {
	if !finite64(f.Hz) || f.Hz <= 0 {
		return loaderr.Errorf(fPath+".hz", fmt.Sprintf("set %s.hz to a finite positive frequency in Hz", name), "resource: bus %q effect %d: %s hz %v must be finite and positive", busName, idx, name, f.Hz)
	}
	if !finite64(f.Q) || f.Q < 0 {
		return loaderr.Errorf(fPath+".q", fmt.Sprintf("set %s.q to a finite non-negative resonance value", name), "resource: bus %q effect %d: %s q %v must be finite and non-negative", busName, idx, name, f.Q)
	}
	return nil
}

func (f *GainFilterEffect) validateAt(fPath, name, busName string, idx int) error {
	if !finite64(f.Hz) || f.Hz <= 0 {
		return loaderr.Errorf(fPath+".hz", fmt.Sprintf("set %s.hz to a finite positive frequency in Hz", name), "resource: bus %q effect %d: %s hz %v must be finite and positive", busName, idx, name, f.Hz)
	}
	if !finite64(f.GainDB) {
		return loaderr.Errorf(fPath+".gainDb", fmt.Sprintf("set %s.gainDb to a finite boost or cut in dB", name), "resource: bus %q effect %d: %s gainDb must be finite", busName, idx, name)
	}
	if !finite64(f.Q) || f.Q < 0 {
		return loaderr.Errorf(fPath+".q", fmt.Sprintf("set %s.q to a finite non-negative resonance value", name), "resource: bus %q effect %d: %s q %v must be finite and non-negative", busName, idx, name, f.Q)
	}
	return nil
}

// eqBandKinds maps the EQ band kinds a layout may name onto sound's.
var eqBandKinds = map[string]sound.EQBandKind{
	"":          sound.EQBandPeaking,
	"peaking":   sound.EQBandPeaking,
	"lowShelf":  sound.EQBandLowShelf,
	"highShelf": sound.EQBandHighShelf,
}

func (b *EQBandEffect) validateAt(fPath, busName string, idx int) error {
	if !finite64(b.Hz) || b.Hz <= 0 {
		return loaderr.Errorf(fPath+".hz", "set eq.bands[].hz to a finite positive frequency in Hz", "resource: bus %q effect %d: eq band hz %v must be finite and positive", busName, idx, b.Hz)
	}
	if !finite64(b.GainDB) {
		return loaderr.Errorf(fPath+".gainDb", "set eq.bands[].gainDb to a finite boost or cut in dB", "resource: bus %q effect %d: eq band gainDb must be finite", busName, idx)
	}
	if !finite64(b.Q) || b.Q < 0 {
		return loaderr.Errorf(fPath+".q", "set eq.bands[].q to a finite non-negative resonance value", "resource: bus %q effect %d: eq band q %v must be finite and non-negative", busName, idx, b.Q)
	}
	if _, ok := eqBandKinds[b.Kind]; !ok {
		return loaderr.Errorf(fPath+".kind", "set eq.bands[].kind to peaking, lowShelf or highShelf, or omit it", "resource: bus %q effect %d: unknown eq band kind %q", busName, idx, b.Kind)
	}
	return nil
}

func (f *FilterEffect) validateAt(fPath, name, busName string, idx int) error {
	if !finite64(f.CutoffHz) || f.CutoffHz <= 0 {
		return loaderr.Errorf(fPath+".cutoffHz", fmt.Sprintf("set %s.cutoffHz to a finite positive frequency in Hz", name), "resource: bus %q effect %d: %s cutoffHz %v must be finite and positive", busName, idx, name, f.CutoffHz)
	}
	if !finite64(f.Q) || f.Q < 0 {
		return loaderr.Errorf(fPath+".q", fmt.Sprintf("set %s.q to a finite non-negative resonance value", name), "resource: bus %q effect %d: %s q %v must be finite and non-negative", busName, idx, name, f.Q)
	}
	return nil
}

// LoadImpulseResponses reads the impulse response file of every convolution effect from fsys, a file system rooted at the project, so Effect, Chain, Apply and ApplySoftware can build those effects. Library.Load, Library.Reload and asset groups that load through a Library call it; code that parses a layout itself calls it before applying the layout. It stops at the first file that is missing or unreadable and returns a *loaderr.Error whose Field is that effect's convolution.ir.
func (b *BusLayout) LoadImpulseResponses(fsys fs.FS) error {
	if b == nil {
		return nil
	}
	for i := range b.Buses {
		bus := &b.Buses[i]
		for j := range bus.Effects {
			c := bus.Effects[j].Convolution
			if c == nil {
				continue
			}
			ir, err := sound.LoadImpulseResponse(fsys, c.IR)
			if err != nil {
				fix := "export the impulse response as a mono or stereo PCM or float WAV of at most 10 seconds"
				if errors.Is(err, fs.ErrNotExist) {
					fix = fmt.Sprintf("add the impulse response at %s or set convolution.ir to an existing WAV file", c.IR)
				}
				return loaderr.Errorf(fmt.Sprintf("buses[%d].effects[%d].convolution.ir", i, j), fix, "resource: bus %q effect %d: %w", bus.Name, j, err)
			}
			c.ir = ir
		}
	}
	return nil
}

// Effect returns the sound.BusEffect the entry describes, or nil when no field is set or the entry is a convolution whose impulse response BusLayout.LoadImpulseResponses has not read.
func (e *BusEffect) Effect() sound.BusEffect {
	switch {
	case e == nil:
		return nil
	case e.LowPass != nil:
		return sound.LowPass(e.LowPass.CutoffHz, e.LowPass.Q)
	case e.HighPass != nil:
		return sound.HighPass(e.HighPass.CutoffHz, e.HighPass.Q)
	case e.Delay != nil:
		return sound.Delay(time.Duration(e.Delay.Seconds*float64(time.Second)), e.Delay.Feedback, e.Delay.Wet)
	case e.Reverb != nil:
		return sound.Reverb(e.Reverb.RoomSize, e.Reverb.Damping, e.Reverb.Wet)
	case e.Convolution != nil:
		if e.Convolution.ir == nil {
			return nil
		}
		return sound.Convolution(e.Convolution.ir, e.Convolution.Wet)
	case e.Gain != nil:
		return sound.Gain(e.Gain.Factor)
	case e.Bitcrush != nil:
		return sound.Bitcrush(e.Bitcrush.Bits, e.Bitcrush.Downsample)
	case e.BandPass != nil:
		return sound.BandPass(e.BandPass.Hz, e.BandPass.Q)
	case e.Notch != nil:
		return sound.Notch(e.Notch.Hz, e.Notch.Q)
	case e.PeakingEQ != nil:
		return sound.PeakingEQ(e.PeakingEQ.Hz, e.PeakingEQ.GainDB, e.PeakingEQ.Q)
	case e.LowShelf != nil:
		return sound.LowShelf(e.LowShelf.Hz, e.LowShelf.GainDB, e.LowShelf.Q)
	case e.HighShelf != nil:
		return sound.HighShelf(e.HighShelf.Hz, e.HighShelf.GainDB, e.HighShelf.Q)
	case e.EQ != nil:
		bands := make([]sound.EQBand, len(e.EQ.Bands))
		for i, b := range e.EQ.Bands {
			bands[i] = sound.EQBand{Hz: b.Hz, GainDB: b.GainDB, Q: b.Q, Kind: eqBandKinds[b.Kind]}
		}
		return sound.EQ(bands...)
	case e.Compressor != nil:
		if e.Compressor.Sidechain != "" {
			return sound.SidechainCompressor(e.Compressor.ThresholdDB, e.Compressor.Ratio, e.Compressor.AttackMs, e.Compressor.ReleaseMs, e.Compressor.Sidechain)
		}
		return sound.Compressor(e.Compressor.ThresholdDB, e.Compressor.Ratio, e.Compressor.AttackMs, e.Compressor.ReleaseMs)
	case e.Limiter != nil:
		if e.Limiter.ReleaseMs > 0 {
			return sound.LookaheadLimiter(e.Limiter.CeilingDB, e.Limiter.ReleaseMs)
		}
		return sound.Limiter(e.Limiter.CeilingDB)
	case e.Distortion != nil:
		return sound.Distortion(distortionShapes[e.Distortion.Shape], e.Distortion.DriveDB, e.Distortion.Mix)
	case e.Chorus != nil:
		return sound.Chorus(e.Chorus.RateHz, e.Chorus.DepthMs, e.Chorus.Mix)
	case e.Phaser != nil:
		return sound.Phaser(e.Phaser.RateHz, e.Phaser.Mix, e.Phaser.Feedback)
	case e.PitchShift != nil:
		return sound.PitchShift(e.PitchShift.Semitones)
	case e.Panner != nil:
		return sound.Panner(e.Panner.Pan)
	case e.StereoWidth != nil:
		return sound.StereoWidth(e.StereoWidth.Width)
	case e.Binaural != nil:
		return sound.Binaural(e.Binaural.AzimuthDeg, e.Binaural.ElevationDeg)
	case e.Custom != nil:
		fx, err := sound.BuildEffect(e.Custom.Type, e.Custom.Params)
		if err != nil {
			return nil
		}
		return fx
	}
	return nil
}

// Chain returns the bus's effects as a sound.EffectChain, in order.
func (bus *Bus) Chain() sound.EffectChain {
	if bus == nil || len(bus.Effects) == 0 {
		return nil
	}
	chain := make(sound.EffectChain, 0, len(bus.Effects))
	for i := range bus.Effects {
		if fx := bus.Effects[i].Effect(); fx != nil {
			chain = append(chain, fx)
		}
	}
	return chain
}

// Apply sets each bus's effect chain on m with sound.Mixer.SetGroupEffects and applies SpatialMode when set; a bus with no effects clears its group's chain. Groups the layout does not name keep their chains, and volumes are left to the player's settings.
func (b *BusLayout) Apply(m *sound.Mixer) {
	if b == nil || m == nil {
		return
	}
	switch b.SpatialMode {
	case "hrtf":
		m.SetSpatialMode(sound.SpatialModeHRTF)
	case "stereo":
		m.SetSpatialMode(sound.SpatialModeStereo)
	}
	for i := range b.Buses {
		bus := &b.Buses[i]
		m.SetGroupEffects(bus.Name, bus.Chain()...)
	}
}

// ApplySoftware sets each bus's stateful effect chain (including sidechain compressors, lookahead limiters, and binaural effects) on m with sound.SoftwareMixer.SetBusEffects and applies SpatialMode when set.
func (b *BusLayout) ApplySoftware(m *sound.SoftwareMixer) {
	if b == nil || m == nil {
		return
	}
	switch b.SpatialMode {
	case "hrtf":
		m.SetSpatialMode(sound.SpatialModeHRTF)
	case "stereo":
		m.SetSpatialMode(sound.SpatialModeStereo)
	}
	for i := range b.Buses {
		bus := &b.Buses[i]
		m.SetBusEffects(bus.Name, bus.Chain())
	}
}

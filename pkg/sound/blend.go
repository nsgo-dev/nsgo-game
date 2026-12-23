package sound

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// BlendCurve is how a Blend's layers fade over their crossfade ranges, and how its two sets fade into each other.
type BlendCurve string

const (
	// BlendEqualPower fades in as sin(p·π/2) and out as cos(p·π/2) over a fade's position p, so two uncorrelated loops crossfading keep their summed power. It is the default.
	BlendEqualPower BlendCurve = "equalPower"
	// BlendLinear fades gains linearly, which keeps the summed amplitude of two identical, phase-aligned layers.
	BlendLinear BlendCurve = "linear"
)

// The playback rates a pitched layer is held to: the range audio.Voice and audio.Playback.SetRate accept.
const (
	BlendMinRate = 0.5
	BlendMaxRate = 2
)

// maxBlendLayers bounds the layers of one set, so a malformed file cannot ask for unbounded voices.
const maxBlendLayers = 64

// Blend describes a parameter-driven blend of looping layers, what FMOD and Wwise call a parameter sheet or blend container: engine loops recorded at fixed RPM steps, wind by speed, rain by intensity or crowd by excitement. Every layer loops for as long as the blend plays, and the parameter sets each layer's volume and, with Pitch, its playback rate.
//
// Sets holds one or two sets of layers. With two, a second axis (BlendContainer.SetCrossfade, such as an engine's throttle or load) crossfades from Sets[0] at 0 to Sets[1] at 1 with Curve.
//
// Blend, *Blend and *resource.SoundBlend satisfy BlendSource.
type Blend struct {
	// Name optionally labels the blend.
	Name string
	// Parameter optionally names the parameter that BlendContainer.SetParameter sets, such as "rpm" or "speed".
	Parameter string
	// CrossfadeParameter optionally names the second axis that BlendContainer.SetCrossfade sets, such as "throttle".
	CrossfadeParameter string
	// Curve is how layers fade over their ranges and the two sets into each other; empty is BlendEqualPower.
	Curve BlendCurve
	// Pitch plays each layer at rate parameter/Value, held to [BlendMinRate, BlendMaxRate], so an engine loop recorded at Value RPM follows the engine's RPM. Without it every layer plays at rate 1.
	Pitch bool
	// Sets holds one or two sets of layers.
	Sets []BlendSet
}

// BlendSet is one set of layers that crossfade by the parameter, such as an engine's on-load or off-load loops.
type BlendSet struct {
	// Name optionally labels the set, such as "on" or "off".
	Name string
	// Layers holds 1 to 64 layers. Either every layer sets Range or none does: layers without one blend between neighbours by Value, which must then rise strictly from layer to layer.
	Layers []BlendLayer
}

// BlendLayer is one looping clip of a BlendSet and where on the parameter it plays.
//
// A layer without Range is a point: it plays at full volume at Value and crossfades with its neighbouring points as the parameter moves toward them; the first point plays alone below its Value and the last alone above its own.
//
// A layer with Range plays between Range[0] and Range[1] and is silent outside them, fading in from silence at Range[0] to full volume at Range[0]+FadeIn and out from full volume at Range[1]-FadeOut to silence at Range[1]. Two neighbours whose fades cover the same span crossfade over it.
type BlendLayer struct {
	// Source is the clip's audio path, resolved as InteractiveMusic resolves clip paths: an "asset:" path when it has no scheme.
	Source string
	// Value is the parameter value the clip was recorded at, such as the RPM of an engine loop; Pitch plays the layer at rate parameter/Value, so Value must then be above 0.
	Value float32
	// Range is nil, or the parameter range [min, max] the layer plays over, with min < max.
	Range []float32
	// FadeIn is how far above Range[0] the layer reaches full volume, and FadeOut how far below Range[1] it starts fading out, both in parameter units, at least 0, and together at most the range's width. They need Range.
	FadeIn, FadeOut float32
}

// Blend returns b so both Blend and *Blend satisfy BlendSource.
func (b Blend) Blend() Blend { return b }

// BlendSource supplies a Blend to Mixer.Blend. Blend, *Blend and *resource.SoundBlend satisfy it.
type BlendSource interface {
	Blend() Blend
}

// BlendFieldError is why Blend.Validate refuses a blend: the field at fault, as a path such as "sets[0].layers[2].range", what is wrong with it and how to fix it.
type BlendFieldError struct {
	Field   string
	Problem string
	Fix     string
}

// Error returns the field and the problem.
func (e *BlendFieldError) Error() string {
	if e.Field == "" {
		return "sound: blend: " + e.Problem
	}
	return "sound: blend " + e.Field + ": " + e.Problem
}

func blendFieldErr(field, fix, format string, args ...any) *BlendFieldError {
	return &BlendFieldError{Field: field, Fix: fix, Problem: fmt.Sprintf(format, args...)}
}

// Validate checks that b has a known curve, one or two sets of 1 to 64 layers, a source on every layer, finite values, ranges and fades as BlendLayer documents them, points in rising Value order, and a Value above 0 on every layer when Pitch is set. It returns a *BlendFieldError naming the first field at fault.
func (b Blend) Validate() error {
	switch b.Curve {
	case "", BlendEqualPower, BlendLinear:
	default:
		return blendFieldErr("curve", "set curve to equalPower or linear, or omit it", "unknown curve %q", b.Curve)
	}
	if len(b.Sets) == 0 || len(b.Sets) > 2 {
		return blendFieldErr("sets", "give the blend one set of layers, or two that the crossfade parameter blends between", "has %d sets, want 1 or 2", len(b.Sets))
	}
	for si, set := range b.Sets {
		setPath := fmt.Sprintf("sets[%d]", si)
		if len(set.Layers) == 0 || len(set.Layers) > maxBlendLayers {
			return blendFieldErr(setPath+".layers", fmt.Sprintf("give the set 1 to %d layers", maxBlendLayers), "set %d has %d layers", si, len(set.Layers))
		}
		ranged := len(set.Layers[0].Range) > 0
		for li, l := range set.Layers {
			path := fmt.Sprintf("%s.layers[%d]", setPath, li)
			if l.Source == "" {
				return blendFieldErr(path+".source", "set source to the layer's audio path", "layer has no source")
			}
			if !finite32(l.Value) {
				return blendFieldErr(path+".value", "set value to a finite number", "value %v is not finite", l.Value)
			}
			if b.Pitch && l.Value <= 0 {
				return blendFieldErr(path+".value", "set value to the parameter value the clip was recorded at, above 0, or turn pitch off", "value %v must be above 0 when pitch is on", l.Value)
			}
			if (len(l.Range) > 0) != ranged {
				return blendFieldErr(path+".range", "set range on every layer of the set or on none of them", "the set mixes layers with and without a range")
			}
			if !finite32(l.FadeIn) || l.FadeIn < 0 {
				return blendFieldErr(path+".fadeIn", "set fadeIn to a finite number of at least 0", "fadeIn %v must be finite and at least 0", l.FadeIn)
			}
			if !finite32(l.FadeOut) || l.FadeOut < 0 {
				return blendFieldErr(path+".fadeOut", "set fadeOut to a finite number of at least 0", "fadeOut %v must be finite and at least 0", l.FadeOut)
			}
			if !ranged {
				if l.FadeIn != 0 || l.FadeOut != 0 {
					return blendFieldErr(path+".range", "add a range for fadeIn and fadeOut to fade over, or remove them", "fadeIn and fadeOut need a range")
				}
				if li > 0 && !(l.Value > set.Layers[li-1].Value) {
					return blendFieldErr(path+".value", "order the set's layers by rising value, each above the one before", "value %v does not rise above the previous layer's %v", l.Value, set.Layers[li-1].Value)
				}
				continue
			}
			if len(l.Range) != 2 {
				return blendFieldErr(path+".range", "write range as [min, max]", "range has %d values, want 2", len(l.Range))
			}
			lo, hi := l.Range[0], l.Range[1]
			if !finite32(lo) || !finite32(hi) || !(lo < hi) {
				return blendFieldErr(path+".range", "write range as [min, max] with finite min below max", "range [%v, %v] must be finite with min below max", lo, hi)
			}
			if float64(l.FadeIn)+float64(l.FadeOut) > float64(hi)-float64(lo) {
				return blendFieldErr(path+".fadeOut", "keep fadeIn plus fadeOut within the range's width", "fadeIn %v plus fadeOut %v exceed the range's width %v", l.FadeIn, l.FadeOut, hi-lo)
			}
		}
	}
	return nil
}

// cloneBlend returns a deep copy of b, so a BlendContainer is not changed by later edits to the Blend it was made from.
func cloneBlend(b Blend) Blend {
	out := b
	out.Sets = make([]BlendSet, len(b.Sets))
	for i, s := range b.Sets {
		s.Layers = slices.Clone(s.Layers)
		for j := range s.Layers {
			s.Layers[j].Range = slices.Clone(s.Layers[j].Range)
		}
		out.Sets[i] = s
	}
	return out
}

// parameterRange returns the lowest and highest parameter values any layer of b plays at: the ends of the ranges, or the first and last points.
func (b *Blend) parameterRange() (lo, hi float32) {
	lo, hi = float32(math.Inf(1)), float32(math.Inf(-1))
	for _, s := range b.Sets {
		for _, l := range s.Layers {
			a, z := l.Value, l.Value
			if len(l.Range) == 2 {
				a, z = l.Range[0], l.Range[1]
			}
			lo, hi = min(lo, a), max(hi, z)
		}
	}
	return lo, hi
}

// fade maps a fade's position p in [0, 1] to a gain with curve.
func (c BlendCurve) fade(p float32) float32 {
	p = min(max(p, 0), 1)
	if c == BlendLinear {
		return p
	}
	return float32(math.Sin(float64(p) * math.Pi / 2))
}

// layerGain returns the gain the parameter v gives layer i of set, before the crossfade between sets.
func (b *Blend) layerGain(set *BlendSet, i int, v float32) float32 {
	l := &set.Layers[i]
	if len(l.Range) == 2 {
		lo, hi := l.Range[0], l.Range[1]
		if v < lo || v > hi {
			return 0
		}
		g := float32(1)
		if l.FadeIn > 0 && v < lo+l.FadeIn {
			g *= b.Curve.fade((v - lo) / l.FadeIn)
		}
		if l.FadeOut > 0 && v > hi-l.FadeOut {
			g *= b.Curve.fade((hi - v) / l.FadeOut)
		}
		return g
	}
	if i > 0 {
		if prev := set.Layers[i-1].Value; v < l.Value {
			if v <= prev {
				return 0
			}
			return b.Curve.fade((v - prev) / (l.Value - prev))
		}
	}
	if i+1 < len(set.Layers) {
		if next := set.Layers[i+1].Value; v > l.Value {
			if v >= next {
				return 0
			}
			return b.Curve.fade((next - v) / (next - l.Value))
		}
	}
	return 1
}

// layerRate returns the playback rate of l at parameter v.
func (b *Blend) layerRate(l *BlendLayer, v float32) float32 {
	if !b.Pitch || l.Value <= 0 {
		return 1
	}
	return min(max(v/l.Value, BlendMinRate), BlendMaxRate)
}

// BlendError identifies the layer source that could not load and unwraps the platform's audio error. It is passed to BlendContainer.OnError.
type BlendError struct {
	Source audio.Source
	Err    error
}

// Error returns a message naming the failed layer source and the audio error.
func (e *BlendError) Error() string {
	name := e.Source.URI
	if name == "" {
		name = "inline audio"
	}
	return fmt.Sprintf("sound: blend layer %q: %v", name, e.Err)
}

// Unwrap returns the platform's audio error for errors.Is and errors.As.
func (e *BlendError) Unwrap() error { return e.Err }

// BlendOptions configures a BlendContainer made by Mixer.Blend.
type BlendOptions struct {
	// ResolveSource turns a layer's Source into the audio.Source to load; nil loads a path without a scheme as an "asset:" path and any other as its URI.
	ResolveSource func(path string) audio.Source
}

// BlendContainer plays a Blend through a Mixer: every layer loops as an audio.Sound playback, all started in one batch on the same audio.Now time where audio.CanSchedule is true, so they run in lockstep, and SetParameter and SetCrossfade set each layer's volume from the crossfade curves and, with Blend.Pitch, its playback rate.
//
// Layers never start or stop as the parameter moves: one out of its range plays on at volume 0, so moving the parameter only changes volumes and rates, and Play and Stop fade the whole blend in and out. Volumes and rates change when SetParameter or SetCrossfade is called, so feed them values that move smoothly from frame to frame, as vehicle3d.Vehicle.EngineRPM does, easing an input such as a throttle that can jump; a large jump in one call is a jump in volume.
//
// The blend plays at its group's volume times the master volume, with bus ducking, sound zones and bus effects (for in-memory 16-bit PCM WAV layers) like any other sound of the group. While the group is silenced (Mixer.SetPaused unless the group is exempt, backgrounding, Mixer.Suspend, or a volume of 0), every layer pauses in one batch and resumes in one batch, keeping them in lockstep.
//
// Each layer must fit in the engine's audio.SoundLimits (5 seconds of decoded audio by default; raise it with audio.SetSoundLimits for long ambience loops); a layer that cannot load reports a *BlendError to OnError and stays silent while the others play.
//
// Call BlendContainer's methods on the engine's goroutine, as Mixer's and audio's are.
type BlendContainer struct {
	// Group is the mixer group whose volume, pause state, ducking and bus effects apply to the blend.
	Group string
	// OnError receives a *BlendError for each layer source that fails to load.
	OnError func(error)

	m       *Mixer
	def     Blend
	resolve func(string) audio.Source
	// sounds are the loaded sounds by layer source path; loading counts the sources still loading.
	sounds  map[string]*audio.Sound
	loading int
	// layers holds each set's layers' playbacks, in Blend order.
	layers [][]blendVoice
	// param is the parameter, held to [lo, hi], and cross the crossfade between the sets in [0, 1].
	param, cross float32
	lo, hi       float32
	// want says Play was called and Stop has not been since; wantFade is the fade-in Play asked for while the sources were still loading.
	want     bool
	wantFade time.Duration
	// started says the layers' playbacks are running; paused that they are paused for a silenced group.
	started bool
	paused  bool
	// level is the fade envelope in [0, 1]; stopFade stops the fade running.
	level    float32
	stopFade func()
	closed   bool
}

// blendVoice is one layer's source and playback.
type blendVoice struct {
	path string
	src  audio.Source
	pb   *audio.Playback
}

// Blend returns a BlendContainer playing src through m in group, after checking it with Blend.Validate. It starts loading every layer's source at once; Play starts the layers once they have loaded. The parameter starts at the lowest value any layer plays at and the crossfade at 0.
func (m *Mixer) Blend(group string, src BlendSource, opts BlendOptions) (*BlendContainer, error) {
	if src == nil {
		return nil, errors.New("sound: nil blend")
	}
	def := src.Blend()
	if err := def.Validate(); err != nil {
		return nil, err
	}
	def = cloneBlend(def)
	if def.Curve == "" {
		def.Curve = BlendEqualPower
	}
	bc := &BlendContainer{
		Group:   group,
		m:       m,
		def:     def,
		resolve: opts.ResolveSource,
		sounds:  map[string]*audio.Sound{},
		layers:  make([][]blendVoice, len(def.Sets)),
	}
	bc.lo, bc.hi = def.parameterRange()
	bc.param = bc.lo
	for i, s := range def.Sets {
		bc.layers[i] = make([]blendVoice, len(s.Layers))
		for j, l := range s.Layers {
			bc.layers[i][j] = blendVoice{path: l.Source, src: bc.resolveSource(l.Source)}
		}
	}
	m.interactive = append(m.interactive, interactiveEntry{
		owner:            bc,
		group:            func() string { return bc.Group },
		apply:            bc.apply,
		unblock:          func() bool { return false },
		syncBlocked:      func() {},
		activeForDucking: bc.activeForDucking,
	})
	bc.load()
	return bc, nil
}

func (bc *BlendContainer) resolveSource(path string) audio.Source {
	var src audio.Source
	if bc.resolve != nil {
		src = bc.resolve(path)
	} else {
		src = defaultClipSource(path)
	}
	return bc.m.platformSource(bc.Group, src)
}

// load starts loading each distinct layer source.
func (bc *BlendContainer) load() {
	if bc.m.cx == nil {
		return
	}
	queued := map[string]bool{}
	for _, set := range bc.layers {
		for _, v := range set {
			if queued[v.path] {
				continue
			}
			queued[v.path] = true
			bc.loading++
			path, src := v.path, v.src
			audio.LoadSound(bc.m.cx, src, func(s *audio.Sound, err error) {
				if bc.closed {
					if s != nil {
						s.Close()
					}
					return
				}
				bc.loading--
				if err != nil {
					if bc.OnError != nil {
						bc.OnError(&BlendError{Source: src, Err: err})
					}
				} else {
					bc.sounds[path] = s
				}
				if bc.loading == 0 && bc.want && !bc.started {
					bc.start(bc.wantFade)
				}
			})
		}
	}
}

// Play starts every layer looping, fading the blend in from silence over fade (at once when fade <= 0). Before the layers have loaded it starts them as they finish loading; while a Stop fades the blend out it fades back in from where the fade-out reached; while playing it does nothing.
func (bc *BlendContainer) Play(fade time.Duration) {
	if bc.closed {
		return
	}
	if bc.want && bc.stopFade == nil {
		return
	}
	bc.want = true
	if !bc.started {
		if bc.loading > 0 || bc.m.cx == nil {
			bc.wantFade = fade
			return
		}
		bc.start(fade)
		return
	}
	bc.fadeTo(1, fade, nil)
}

// start starts every loaded layer's playback in one batch and fades the blend in over fade.
func (bc *BlendContainer) start(fade time.Duration) {
	var at time.Time
	if audio.CanSchedule(bc.m.cx) {
		at = audio.Now(bc.m.cx)
	}
	bc.level = 0
	if fade <= 0 {
		bc.level = 1
	}
	g := bc.m.gain(bc.Group)
	silenced := bc.m.baseGain(bc.Group) <= 0
	for si := range bc.layers {
		set := &bc.def.Sets[si]
		for li := range bc.layers[si] {
			v := &bc.layers[si][li]
			s := bc.sounds[v.path]
			if s == nil {
				continue
			}
			vol := g * bc.level * bc.gainOf(set, si, li)
			v.pb = s.Play(audio.Voice{
				Volume:  vol,
				Muted:   vol <= 0,
				Rate:    bc.def.layerRate(&set.Layers[li], bc.param),
				StartAt: at,
				Loop:    true,
			})
			if silenced {
				v.pb.Pause()
			}
		}
	}
	bc.started = true
	bc.paused = silenced
	if fade > 0 {
		bc.fadeTo(1, fade, nil)
	}
	bc.m.syncBusDucking()
}

// Stop fades the blend out over fade and then stops every layer (at once when fade <= 0). Play starts it again from the start of each loop.
func (bc *BlendContainer) Stop(fade time.Duration) {
	if bc.closed || !bc.want {
		return
	}
	bc.want = false
	if !bc.started {
		return
	}
	if fade <= 0 {
		bc.stopNow()
		return
	}
	bc.fadeTo(0, fade, bc.stopNow)
}

// fadeTo fades level from where it is to target over fade, calling done once it gets there.
func (bc *BlendContainer) fadeTo(target float32, fade time.Duration, done func()) {
	if bc.stopFade != nil {
		bc.stopFade()
		bc.stopFade = nil
	}
	if fade <= 0 {
		bc.level = target
		bc.apply()
		if done != nil {
			done()
		}
		return
	}
	from := bc.level
	bc.m.cx.Run(func() {
		bc.stopFade = bc.m.cx.Animate(fade, core.Linear, func(progress float64) {
			bc.level = from + (target-from)*float32(progress)
			if progress >= 1 {
				bc.level = target
				bc.stopFade = nil
			}
			bc.apply()
			if progress >= 1 && done != nil {
				done()
			}
		})
	})
}

// stopNow stops every playback and any fade.
func (bc *BlendContainer) stopNow() {
	if bc.stopFade != nil {
		bc.stopFade()
		bc.stopFade = nil
	}
	for si := range bc.layers {
		for li := range bc.layers[si] {
			v := &bc.layers[si][li]
			if v.pb != nil {
				v.pb.Stop()
				v.pb = nil
			}
		}
	}
	bc.started, bc.paused = false, false
	bc.level = 0
	bc.m.syncBusDucking()
}

// Close stops the blend at once, frees its sounds and detaches it from the mixer. Calling it again does nothing.
func (bc *BlendContainer) Close() {
	if bc.closed {
		return
	}
	bc.want = false
	if bc.started {
		bc.stopNow()
	}
	bc.closed = true
	for _, s := range bc.sounds {
		s.Close()
	}
	clear(bc.sounds)
	bc.m.interactive = slices.DeleteFunc(bc.m.interactive, func(e interactiveEntry) bool { return e.owner == bc })
}

// SetParameter sets the parameter, held to the range the layers play over, and updates every layer's volume and, with Blend.Pitch, its rate. NaN is ignored.
func (bc *BlendContainer) SetParameter(v float32) {
	if v != v || bc.closed {
		return
	}
	bc.param = min(max(v, bc.lo), bc.hi)
	bc.apply()
}

// Parameter returns the parameter as SetParameter held it.
func (bc *BlendContainer) Parameter() float32 { return bc.param }

// SetCrossfade sets the second axis in [0, 1], which crossfades from Sets[0] at 0 to Sets[1] at 1 with the blend's curve, and updates every layer's volume. It does nothing to a blend of one set; NaN is ignored.
func (bc *BlendContainer) SetCrossfade(x float32) {
	if x != x || bc.closed {
		return
	}
	bc.cross = min(max(x, 0), 1)
	bc.apply()
}

// Crossfade returns the second axis as SetCrossfade held it.
func (bc *BlendContainer) Crossfade() float32 { return bc.cross }

// Playing reports whether Play was called and neither Stop nor Close since: true while the layers still load, false from the start of Stop's fade-out.
func (bc *BlendContainer) Playing() bool { return bc.want && !bc.closed }

// LayerVolume returns the volume the parameter and crossfade give layer of set, in [0, 1], before the group's volume and Play's and Stop's fades; 0 for an unknown set or layer.
func (bc *BlendContainer) LayerVolume(set, layer int) float32 {
	if set < 0 || set >= len(bc.def.Sets) || layer < 0 || layer >= len(bc.def.Sets[set].Layers) {
		return 0
	}
	return bc.gainOf(&bc.def.Sets[set], set, layer)
}

// LayerRate returns the playback rate the parameter gives layer of set: parameter/Value held to [BlendMinRate, BlendMaxRate] with Blend.Pitch, 1 without it, and 0 for an unknown set or layer.
func (bc *BlendContainer) LayerRate(set, layer int) float32 {
	if set < 0 || set >= len(bc.def.Sets) || layer < 0 || layer >= len(bc.def.Sets[set].Layers) {
		return 0
	}
	return bc.def.layerRate(&bc.def.Sets[set].Layers[layer], bc.param)
}

// gainOf returns layer li of set si's gain from the parameter and the crossfade between sets.
func (bc *BlendContainer) gainOf(set *BlendSet, si, li int) float32 {
	g := bc.def.layerGain(set, li, bc.param)
	if len(bc.def.Sets) == 2 {
		if si == 0 {
			g *= bc.def.Curve.fade(1 - bc.cross)
		} else {
			g *= bc.def.Curve.fade(bc.cross)
		}
	}
	return g
}

// apply sets every playback's volume and rate, and pauses or resumes them all as the group is silenced or heard again.
func (bc *BlendContainer) apply() {
	if !bc.started {
		return
	}
	silenced := bc.m.baseGain(bc.Group) <= 0
	g := bc.m.gain(bc.Group)
	for si := range bc.layers {
		set := &bc.def.Sets[si]
		for li := range bc.layers[si] {
			pb := bc.layers[si][li].pb
			if pb == nil {
				continue
			}
			if silenced && !bc.paused {
				pb.Pause()
			}
			pb.SetVolume(g * bc.level * bc.gainOf(set, si, li))
			pb.SetRate(bc.def.layerRate(&set.Layers[li], bc.param))
			if !silenced && bc.paused {
				pb.Resume()
			}
		}
	}
	bc.paused = silenced
}

// activeForDucking reports whether the blend is audible, so a ducking rule keyed by its group ducks other buses while it plays.
func (bc *BlendContainer) activeForDucking() bool {
	return bc.started && bc.level > 0 && !bc.paused
}

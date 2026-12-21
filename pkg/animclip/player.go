package animclip

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// Binder connects a clip track to what it drives: given the track's target and resolved property, it returns the function that writes the property's value. The value it receives is already converted for the property's kind and range (Property.Convert). An error fails NewPlayer, so a clip that names a missing object is refused before it plays.
type Binder func(target string, p Property) (set func(v float64), err error)

// SoundResolver loads a sound resource file (such as "sounds/sword.sound.yaml") by its slash-separated project-relative path.
type SoundResolver interface {
	Sound(path string) (*resource.Sound, error)
}

// SoundMap is an in-memory SoundResolver keyed by project-relative sound resource path.
type SoundMap map[string]*resource.Sound

// Sound returns the sound registered under path or an error when absent.
func (m SoundMap) Sound(path string) (*resource.Sound, error) {
	if s, ok := m[path]; ok && s != nil {
		return s, nil
	}
	return nil, fmt.Errorf("animclip: sound %q not found", path)
}

// FSSounds is a SoundResolver that reads and parses sound resources from an fs.FS.
type FSSounds struct{ FS fs.FS }

// Sound reads and parses the sound resource at path from FS.
func (r FSSounds) Sound(path string) (*resource.Sound, error) {
	if r.FS == nil {
		return nil, errors.New("animclip: nil sound file system")
	}
	data, err := fs.ReadFile(r.FS, path)
	if err != nil {
		return nil, err
	}
	return resource.ParseAs[*resource.Sound](data)
}

type compiledClip struct {
	clip   *resource.Animation
	tl     *tween.Timeline
	length time.Duration
	loop   bool
	selfID string
	// extrapolated writes the numeric tracks whose extrapolate mode is not constant at a clip time, after the timeline has written its held end values.
	extrapolated []func(time.Duration)

	tracks     []compiledTrack
	captures   []*captureTrack
	rootTracks []rootMotionTrack
}

type subPlayerEntry struct {
	player    *Player
	triggerAt time.Duration
	target    string
	// key is the index of the nested clip key in the parent clip's Clips that started the sub-player; a key that fires again replaces its earlier sub-player, so a looping parent keeps at most one per key.
	key int
}

type loadedSound struct {
	res      *resource.Sound
	bus      string
	limit    int
	seqMode  bool
	seqIdx   int
	cue      *sound.Cue
	effects  []*sound.Effect
	sources  []string
	rawBytes [][]byte
	// loading marks variants whose effect is being loaded, and pending holds the voices triggered while it loads, played once it arrives, so a key that fires again before its load ends does not start a second load.
	loading []bool
	pending [][]audio.Voice
	// offsetSlots caches trimmed effects keyed by (variant index, float32 bits of offset) for SoundKeys with Offset > 0.
	offsetSlots map[soundOffsetKey]*loadedOffsetSound
	// closed is set by Player.Close (or by a With* call that drops the cache); a load that ends after it closes its effect instead of caching it.
	closed bool
}

// Player plays one animation clip on a tween.Timeline: Play, Pause and Update run it on gameloop.Loop's fixed steps, Seek scrubs it, and the clip's Loop wraps it. It writes nothing until the first Seek or Update.
//
// The player reads the clip once in NewPlayer; to play an edited or reloaded clip, make a new Player.
type Player struct {
	// OnEvent, when set, is called with the name of each clip event playback crosses, in playback order. Seek does not call it.
	OnEvent func(name string)
	// OnEventArgs, when set, is called with the name and a shallow copy of the arguments map (nil when the event has no arguments) of each clip event playback crosses, in playback order. Seek does not call it.
	OnEventArgs func(name string, args map[string]any)
	// OnSound, when set, is called with the sound resource path of each sound key playback crosses, in playback order. Seek does not call it.
	OnSound func(path string)

	lookup func(name string) (Property, error)
	reg    *sceneformat.ComponentRegistry
	bind   Binder
	getter Getter

	active  *compiledClip
	clip    *resource.Animation
	tl      *tween.Timeline
	length  time.Duration
	loop    bool
	speed   float64
	paused  bool
	seekGen uint64

	captured bool
	baseline []baselineEntry

	rootMotionEnabled  bool
	rootMotionTarget   string
	rmDX, rmDY, rmDRot float64
	rmDriven           rootPropMask
	rmGen              uint64

	mixer         *sound.Mixer
	soundFS       fs.FS
	soundResolver SoundResolver
	audioSource   func(path string) audio.Source
	soundCache    map[string]*loadedSound

	clips       ClipResolver
	ancestors   map[string]bool
	depth       int
	activeSubs  []*subPlayerEntry
	pendingSubs []*subPlayerEntry
	queue       []*compiledClip
	// sharedSounds marks a nested sub-player whose soundCache belongs to its root player, which releases it.
	sharedSounds bool
	// extrapolated is the installed clip's compiledClip.extrapolated.
	extrapolated []func(time.Duration)
}

// maxSeconds is the longest clip time a time.Duration holds.
const maxSeconds = float64(math.MaxInt64) / float64(time.Second)

// Seconds converts a clip time in seconds, as keys and events store it, to a time.Duration through KeyValue, so a key at 0.1 sits at exactly 100ms. Values beyond what a Duration holds saturate.
func Seconds(s float32) time.Duration {
	v := KeyValue(s) * float64(time.Second)
	switch {
	case math.IsNaN(v):
		return 0
	case v >= math.MaxInt64:
		return math.MaxInt64
	case v <= math.MinInt64:
		return math.MinInt64
	}
	return time.Duration(math.Round(v))
}

// NewPlayer checks clip against reg (Check), binds every track through bind, and returns a player at time 0. Each pair of neighboring keys becomes one tween from the first key's value to the second's, eased by the first key's interp; a track's value holds its first key before it and its last key after it, as resource.Animation.Sample does.
func NewPlayer(clip *resource.Animation, reg *sceneformat.ComponentRegistry, bind Binder) (*Player, error) {
	return newPlayer(clip, reg, func(name string) (Property, error) {
		return Lookup(reg, name)
	}, bind)
}

// NewPlayerProps checks clip against an explicit property set (such as ScreenProperties), binds every track through bind, and returns a player at time 0.
func NewPlayerProps(clip *resource.Animation, props []Property, bind Binder) (*Player, error) {
	return newPlayer(clip, nil, func(name string) (Property, error) {
		return LookupProp(props, name)
	}, bind)
}

func newPlayer(clip *resource.Animation, reg *sceneformat.ComponentRegistry, lookup func(name string) (Property, error), bind Binder) (*Player, error) {
	p := &Player{
		lookup: lookup,
		reg:    reg,
		bind:   bind,
		speed:  1,
	}
	cc, err := p.compileClip(clip)
	if err != nil {
		return nil, err
	}
	p.installCompiled(cc)
	return p, nil
}

func (p *Player) compileClip(clip *resource.Animation) (*compiledClip, error) {
	if err := checkWith(clip, p.lookup); err != nil {
		return nil, err
	}
	if p.bind == nil {
		return nil, errors.New("animclip: nil binder")
	}
	if KeyValue(clip.Length) > maxSeconds {
		return nil, fmt.Errorf("animclip: clip length %v seconds is longer than a time.Duration holds", clip.Length)
	}
	length := Seconds(clip.Length)
	if length <= 0 {
		return nil, fmt.Errorf("animclip: clip length %v seconds is shorter than a nanosecond", clip.Length)
	}
	tl := tween.NewTimeline()
	cc := &compiledClip{
		clip:   clip,
		tl:     tl,
		length: length,
		loop:   clip.Loop,
	}
	var extrapolated []func(time.Duration)
	for i := range clip.Tracks {
		tr := &clip.Tracks[i]
		prop, err := p.lookup(tr.Property)
		if err != nil {
			return nil, err
		}
		if prop.Kind == KindFrame {
			prop.Frames = make([]string, len(tr.Frames))
			for j, fk := range tr.Frames {
				prop.Frames[j] = fk.Frame
			}
		}
		meta := &bindMetadata{reg: p.reg}
		prop.bindMeta = meta
		rawSet, err := p.bind(tr.Target, prop)
		prop.bindMeta = nil
		if err != nil {
			return nil, fmt.Errorf("animclip: bind track %d (target %q property %q): %w", i, tr.Target, tr.Property, err)
		}
		if rawSet == nil {
			return nil, fmt.Errorf("animclip: bind track %d (target %q property %q): binder returned no setter", i, tr.Target, tr.Property)
		}
		if meta.selfID != "" && cc.selfID == "" {
			cc.selfID = meta.selfID
		}
		cleanProp := cloneProperty(prop)
		cc.tracks = append(cc.tracks, compiledTrack{
			target:   tr.Target,
			prop:     cleanProp,
			rawSet:   rawSet,
			read:     meta.read,
			snapshot: meta.snapshot,
		})
		trackTarget := tr.Target
		propName := cleanProp.Name
		set := func(v float64) {
			if p.isRootMotionTrack(cc, trackTarget, propName) {
				return
			}
			rawSet(v)
		}
		apply := func(v float64) { set(cleanProp.Convert(v)) }
		var ct *captureTrack
		switch cleanProp.Kind {
		case KindFrame:
			frames := tr.Frames
			if len(frames) == 1 {
				tl.Add(Seconds(frames[0].Time), tween.New(0.0, 0.0, 0, core.Linear, lerpStep, apply))
				continue
			}
			for j := 0; j+1 < len(frames); j++ {
				start := Seconds(frames[j].Time)
				tl.Add(start, tween.New(float64(j), float64(j+1), Seconds(frames[j+1].Time)-start, core.Linear, lerpStep, apply))
			}
		case KindColor:
			colors := tr.Colors
			parsed := make([]core.Color, len(colors))
			for j, ck := range colors {
				c, err := csscolor.Parse(ck.Color)
				if err != nil {
					return nil, fmt.Errorf("animclip: track %d color %d: %w", i, j, err)
				}
				parsed[j] = c
			}
			if tr.Capture {
				if firstAt := Seconds(colors[0].Time); firstAt > 0 {
					ct = &captureTrack{
						target:   tr.Target,
						prop:     cleanProp,
						read:     meta.read,
						fallback: ColorValue(parsed[0]),
						firstAt:  firstAt,
						isColor:  true,
						interp:   colors[0].Interp,
					}
					cc.captures = append(cc.captures, ct)
					capTrack := ct
					tl.Add(0, tween.New(0.0, 1.0, firstAt, core.Linear, lerpLinear, func(u float64) {
						apply(capTrack.evalUnit(u))
					}))
				}
			}
			if len(colors) == 1 {
				if ct == nil {
					c := ColorValue(parsed[0])
					tl.Add(Seconds(colors[0].Time), tween.New(c, c, 0, core.Linear, lerpLinear, apply))
				}
				continue
			}
			for j := 0; j+1 < len(colors); j++ {
				start := Seconds(colors[j].Time)
				tl.Add(start, tween.New(ColorValue(parsed[j]), ColorValue(parsed[j+1]), Seconds(colors[j+1].Time)-start, core.Linear, lerpColorFor(colors[j].Interp), apply))
			}
		default:
			keys := tr.Keys
			if tr.Capture {
				if firstAt := Seconds(keys[0].Time); firstAt > 0 {
					var inHandle *[2]float32
					if keys[0].In != nil {
						v := *keys[0].In
						inHandle = &v
					}
					ct = &captureTrack{
						target:   tr.Target,
						prop:     cleanProp,
						read:     meta.read,
						fallback: KeyValue(keys[0].Value),
						firstAt:  firstAt,
						interp:   keys[0].Interp,
						inHandle: inHandle,
					}
					cc.captures = append(cc.captures, ct)
				}
			}
			if before, after := tr.Extrapolation(); before != resource.ExtrapolateConstant || after != resource.ExtrapolateConstant {
				track := tr
				capTrack := ct
				extrapolated = append(extrapolated, func(at time.Duration) {
					if capTrack != nil && at < capTrack.firstAt {
						return
					}
					set(cleanProp.Convert(KeyValue(track.Eval(float32(at.Seconds())))))
				})
			}
			noiseOnly := newNoiseOnlyTrack(tr.Noise)
			if isRootMotionProp(cleanProp.Name) {
				cc.rootTracks = append(cc.rootTracks, rootMotionTrack{
					target:    tr.Target,
					prop:      cleanProp,
					track:     *tr,
					noiseOnly: noiseOnly,
					capture:   ct,
				})
			}
			if tr.Noise != nil {
				// Noise varies with clip time across the whole clip, so one tween spans the clip and evaluates the track (keys plus noise) the way resource.Animation.Sample does.
				noisy := *tr
				capTrack := ct
				clipLen := KeyValue(clip.Length)
				tl.Add(0, tween.New(0.0, clipLen, length, core.Linear, lerpLinear, func(ctSec float64) {
					if capTrack != nil {
						at := time.Duration(math.Round(ctSec * float64(time.Second)))
						if at < capTrack.firstAt {
							v := capTrack.evalAt(at) + float64(noiseOnly.Eval(float32(ctSec)))
							apply(v)
							return
						}
					}
					apply(float64(noisy.Eval(float32(ctSec))))
				}))
				continue
			}
			if ct != nil {
				capTrack := ct
				tl.Add(0, tween.New(0.0, 1.0, ct.firstAt, core.Linear, lerpLinear, func(u float64) {
					apply(capTrack.evalUnit(u))
				}))
			}
			if len(keys) == 1 {
				if ct == nil {
					v := KeyValue(keys[0].Value)
					tl.Add(Seconds(keys[0].Time), tween.New(v, v, 0, core.Linear, lerpLinear, apply))
				}
				continue
			}
			for j := 0; j+1 < len(keys); j++ {
				a, b := keys[j], keys[j+1]
				start := Seconds(a.Time)
				tl.Add(start, tween.New(KeyValue(a.Value), KeyValue(b.Value), Seconds(b.Time)-start, core.Linear, lerpForKeys(a, b), apply))
			}
		}
	}
	for _, ev := range clip.Events {
		name := ev.Name
		var args map[string]any
		if len(ev.Args) > 0 {
			args = maps.Clone(ev.Args)
		}
		tl.Call(Seconds(ev.Time), func() {
			if p.OnEvent != nil {
				p.OnEvent(name)
			}
			if p.OnEventArgs != nil {
				var copied map[string]any
				if len(args) > 0 {
					copied = maps.Clone(args)
				}
				p.OnEventArgs(name, copied)
			}
		})
	}
	for _, sk := range clip.Sounds {
		key := sk
		if sk.Volume != nil {
			v := *sk.Volume
			key.Volume = &v
		}
		if sk.Pitch != nil {
			v := *sk.Pitch
			key.Pitch = &v
		}
		tl.Call(Seconds(key.Time), func() {
			p.triggerSound(key)
		})
	}
	for i, ck := range clip.Clips {
		key := i
		triggerAt := Seconds(ck.Time)
		target := ck.Target
		clipPath := ck.Clip
		tl.Call(triggerAt, func() {
			p.triggerNestedClip(key, triggerAt, target, clipPath)
		})
	}
	// A cue at the clip's end makes the timeline as long as the clip, even when its last key comes earlier.
	tl.Call(length, func() {})
	tl.SetLoop(clip.Loop)
	cc.extrapolated = extrapolated
	return cc, nil
}

func (p *Player) installCompiled(cc *compiledClip) {
	p.active = cc
	p.clip = cc.clip
	p.tl = cc.tl
	p.length = cc.length
	p.loop = cc.loop
	p.extrapolated = cc.extrapolated
	p.captured = false
	p.tl.SetLoop(p.loop)
	p.tl.Reverse(p.speed < 0)
	p.dropSubs()
}

func lerpForKeys(a, b resource.Key) func(a, b, t float64) float64 {
	if a.Interp == resource.InterpBezier {
		dt := KeyValue(b.Time) - KeyValue(a.Time)
		var out, in *[2]float32
		if a.Out != nil {
			v := *a.Out
			out = &v
		}
		if b.In != nil {
			v := *b.In
			in = &v
		}
		return func(v0, v1, u float64) float64 {
			return resource.EvalBezierSegment(dt, v0, v1, out, in, u)
		}
	}
	return lerpFor(a.Interp)
}

func clampColorValue(v float64) core.Color {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= float64(math.MaxUint32) {
		return core.Color(math.MaxUint32)
	}
	return core.Color(uint32(math.Round(v)))
}

func lerpColorFor(interp resource.Interp) func(a, b, t float64) float64 {
	return func(a, b, t float64) float64 {
		ca := clampColorValue(a)
		cb := clampColorValue(b)
		if interp == resource.InterpStep {
			return float64(uint32(ca))
		}
		return float64(uint32(resource.LerpColor(ca, cb, interp.Eval(t))))
	}
}

func lerpFor(interp resource.Interp) func(a, b, t float64) float64 {
	switch interp {
	case "", resource.InterpLinear:
		return lerpLinear
	case resource.InterpStep:
		return lerpStep
	case resource.InterpSmooth:
		return lerpSmooth
	default:
		return func(a, b, t float64) float64 {
			return a + (b-a)*interp.Eval(t)
		}
	}
}

func lerpLinear(a, b, t float64) float64 { return a + (b-a)*t }

func lerpSmooth(a, b, t float64) float64 { return a + (b-a)*(t*t*(3-2*t)) }

func lerpStep(a, _, _ float64) float64 { return a }

// SetOnEvent sets the event callback invoked when playback crosses a clip event.
func (p *Player) SetOnEvent(fn func(name string)) {
	if p != nil {
		p.OnEvent = fn
	}
}

// SetOnEventArgs sets the callback invoked with the event name and argument map when playback crosses a clip event.
func (p *Player) SetOnEventArgs(fn func(name string, args map[string]any)) {
	if p != nil {
		p.OnEventArgs = fn
	}
}

// WithMixer attaches a sound.Mixer used to play clip sound keys during Update (never during Seek). It returns p for chaining.
func (p *Player) WithMixer(m *sound.Mixer) *Player {
	if p != nil {
		p.mixer = m
		p.releaseSounds()
	}
	return p
}

// WithSoundFS configures the file system used to read *.sound.yaml resources and audio variant files for clip sound keys. It returns p for chaining.
func (p *Player) WithSoundFS(fsys fs.FS) *Player {
	if p != nil {
		p.soundFS = fsys
		p.releaseSounds()
	}
	return p
}

// WithSoundResolver configures a SoundResolver used to load *.sound.yaml resources for clip sound keys. It returns p for chaining.
func (p *Player) WithSoundResolver(r SoundResolver) *Player {
	if p != nil {
		p.soundResolver = r
		p.releaseSounds()
	}
	return p
}

// WithAudioSource configures a mapper from variant audio file paths to audio.Source values when playing sound keys through a Mixer. It returns p for chaining.
func (p *Player) WithAudioSource(fn func(path string) audio.Source) *Player {
	if p != nil {
		p.audioSource = fn
		p.releaseSounds()
	}
	return p
}

// WithClips attaches a ClipResolver used to load and play nested clip keys on target objects during Update. It returns p for chaining.
func (p *Player) WithClips(clips ClipResolver) *Player {
	if p != nil {
		p.clips = clips
	}
	return p
}

// WithClipPath records the project-relative path of the root clip so runtime nested clip playback can refuse direct self-cycles even when CheckClips was not called beforehand. It returns p for chaining.
func (p *Player) WithClipPath(path string) *Player {
	if p != nil && path != "" {
		if p.ancestors == nil {
			p.ancestors = make(map[string]bool)
		}
		p.ancestors[path] = true
	}
	return p
}

// Clip returns the clip currently active on the player.
func (p *Player) Clip() *resource.Animation { return p.clip }

// Length returns the active clip's length.
func (p *Player) Length() time.Duration { return p.length }

// Time returns the playback position, from 0 to Length.
func (p *Player) Time() time.Duration { return p.tl.Time() }

// Playing reports whether the player is playing.
func (p *Player) Playing() bool { return p.tl.Playing() }

// Done reports whether a clip that does not loop has played to its end, no queued clips remain, and every nested clip it started that does not loop has finished too. A looping nested clip does not hold Done back.
func (p *Player) Done() bool {
	if !p.tl.Done() || len(p.queue) > 0 {
		return false
	}
	for _, sub := range p.activeSubs {
		if !sub.player.loop && !sub.player.Done() {
			return false
		}
	}
	return true
}

// Loop reports whether playback wraps to the start at the end: the clip's Loop unless SetLoop changed it.
func (p *Player) Loop() bool { return p.loop }

// SetLoop overrides the active clip's Loop for this player.
func (p *Player) SetLoop(loop bool) {
	p.loop = loop
	p.tl.SetLoop(loop)
}

// Speed returns the playback speed multiplier; negative values play backwards and 0 freezes advancement.
func (p *Player) Speed() float64 {
	if p == nil {
		return 1
	}
	return p.speed
}

// SetSpeed sets the playback speed multiplier. Negative values play backwards (crossing events in reverse order), 0 freezes playback without pausing, and NaN or infinite values are ignored.
func (p *Player) SetSpeed(speed float64) {
	if p == nil || math.IsNaN(speed) || math.IsInf(speed, 0) {
		return
	}
	p.speed = speed
	p.tl.Reverse(speed < 0)
}

// Queue validates and binds clip with the player's property set and binder, then appends it to the FIFO playback queue. When the current non-looping clip finishes, the player automatically starts the next queued clip, carrying forward callbacks, speed, mixer and nested clip configuration.
func (p *Player) Queue(clip *resource.Animation) error {
	if p == nil {
		return errors.New("animclip: nil player")
	}
	cc, err := p.compileClip(clip)
	if err != nil {
		return err
	}
	p.queue = append(p.queue, cc)
	return nil
}

// ClearQueue removes all pending queued clips without interrupting the currently playing clip.
func (p *Player) ClearQueue() {
	if p != nil {
		p.queue = nil
	}
}

// QueueLen returns the number of clips queued to play after the active clip.
func (p *Player) QueueLen() int {
	if p == nil {
		return 0
	}
	return len(p.queue)
}

// Play starts or resumes playback from the current position. If the current clip is finished and a queued clip is waiting, Play advances to the queued clip. Otherwise a clip that has played to its end stays there; use Restart.
func (p *Player) Play() {
	p.paused = false
	if p.tl.Done() && len(p.queue) > 0 {
		p.advanceQueue()
		return
	}
	if !p.captured && !p.tl.Done() {
		p.captureTracks()
	}
	p.tl.Play()
	for _, sub := range p.activeSubs {
		sub.player.Play()
	}
}

// Pause stops playback at the current position.
func (p *Player) Pause() {
	p.paused = true
	p.tl.Pause()
	for _, sub := range p.activeSubs {
		sub.player.Pause()
	}
}

// Restart writes the clip's start (0 when speed >= 0, Length when speed < 0) and plays from it. Capture tracks re-capture live runtime values before writing the start pose.
func (p *Player) Restart() {
	p.paused = false
	p.seekGen++
	p.dropSubs()
	p.captureTracks()
	p.tl.Restart()
	p.applyExtrapolated(p.tl.Time())
}

// Seek moves to at and writes every track's value there without calling OnEvent, OnEventArgs, OnSound, or starting nested clips. A looping clip wraps a time before 0 or past Length into [0, Length), and poses its end at exactly Length, so a playhead dragged to the end shows the last keys; one that does not loop clamps at to [0, Length]. On first Seek before Play, capture tracks capture live values before posing at.
func (p *Player) Seek(at time.Duration) {
	p.seekGen++
	p.dropSubs()
	if !p.captured {
		p.captureTracks()
	}
	if p.loop && (at < 0 || at > p.length) {
		at %= p.length
		if at < 0 {
			at += p.length
		}
	}
	p.tl.Seek(at)
	p.applyExtrapolated(p.tl.Time())
}

// applyExtrapolated writes the extrapolated tracks at clip time at, which the timeline has already clamped or wrapped to [0, Length].
func (p *Player) applyExtrapolated(at time.Duration) {
	for _, apply := range p.extrapolated {
		apply(at)
	}
}

// Update advances a playing clip by dt (scaled by Speed), writes every track's value at the new position, fires events, sounds and nested clip keys crossed during the step, and advances to queued clips as non-looping clips finish.
func (p *Player) Update(dt time.Duration) {
	if p == nil || dt <= 0 {
		return
	}
	if p.tl.Done() && !p.paused && len(p.queue) > 0 {
		p.advanceQueue()
	}
	if p.speed == 0 {
		return
	}
	rem := scaledDuration(dt, math.Abs(p.speed))
	if rem <= 0 {
		return
	}
	if p.tl.Done() && !p.paused {
		// The clip has ended, but nested clips it started may still be playing past its end.
		p.updateSubs(rem)
		return
	}
	if !p.tl.Playing() {
		return
	}
	for rem > 0 && p.tl.Playing() && p.speed != 0 {
		gen := p.seekGen
		rev := p.speed < 0
		var toEnd time.Duration
		if !rev {
			toEnd = p.length - p.tl.Time()
		} else {
			toEnd = p.tl.Time()
		}
		var step, consumed time.Duration
		if !p.loop && toEnd == 0 {
			step = 1
			consumed = 0
		} else {
			step = rem
			if p.loop {
				if toEnd > 0 && step > toEnd {
					step = toEnd
				} else if toEnd == 0 && step > p.length {
					step = p.length
				}
			} else if toEnd > 0 && step > toEnd {
				step = toEnd
			}
			consumed = step
		}

		prevActive := make([]*subPlayerEntry, len(p.activeSubs))
		copy(prevActive, p.activeSubs)
		p.pendingSubs = nil

		prevPos := p.tl.Time()
		startPos := prevPos
		if p.loop && toEnd == 0 {
			if !rev {
				startPos = 0
			} else {
				startPos = p.length
			}
		}
		var endPos time.Duration
		if !rev {
			endPos = min(startPos+consumed, p.length)
		} else {
			endPos = max(startPos-consumed, 0)
		}
		stepCC := p.active
		rmGen := p.rmGen

		p.tl.Update(step)
		p.applyExtrapolated(p.tl.Time())

		if p.seekGen != gen || p.paused {
			p.pendingSubs = nil
			return
		}

		if p.rootMotionEnabled && p.rmGen == rmGen && consumed > 0 {
			rmStart, rmEnd := startPos, endPos
			if (p.speed < 0) != rev && p.loop && toEnd == 0 && p.tl.Time() != endPos {
				rmStart, rmEnd = prevPos, p.tl.Time()
			}
			d := p.rootMotionSegment(stepCC, rmStart, rmEnd)
			p.rmDX += d.dx
			p.rmDY += d.dy
			p.rmDRot += d.dRot
			p.rmDriven |= d.driven
		}

		// Advance sub-players that were already active before this step.
		if consumed > 0 {
			for _, sub := range prevActive {
				sub.player.Update(consumed)
				if p.rootMotionEnabled && p.rmGen == rmGen {
					sd := sub.player.consumeRootMotionDelta()
					p.rmDX += sd.dx
					p.rmDY += sd.dy
					p.rmDRot += sd.dRot
					p.rmDriven |= sd.driven
				}
			}
		}

		// Start and align any sub-players triggered mid-step so their timing is step-size independent.
		if len(p.pendingSubs) > 0 {
			targetTime := endPos
			for _, sub := range p.pendingSubs {
				var over time.Duration
				if !rev {
					if targetTime > sub.triggerAt {
						over = targetTime - sub.triggerAt
					}
				} else {
					if sub.triggerAt > targetTime {
						over = sub.triggerAt - targetTime
					}
				}
				sub.player.Restart()
				if over > 0 {
					sub.player.Update(over)
					if p.rootMotionEnabled && p.rmGen == rmGen {
						sd := sub.player.consumeRootMotionDelta()
						p.rmDX += sd.dx
						p.rmDY += sd.dy
						p.rmDRot += sd.dRot
						p.rmDriven |= sd.driven
					}
				}
				p.activeSubs = slices.DeleteFunc(p.activeSubs, func(old *subPlayerEntry) bool {
					if old.key != sub.key {
						return false
					}
					old.player.Close()
					return true
				})
				p.activeSubs = append(p.activeSubs, sub)
			}
			p.pendingSubs = nil
		}

		p.pruneSubs()

		rem -= consumed
		if p.tl.Done() {
			if len(p.queue) > 0 {
				p.advanceQueue()
				continue
			}
			// Nested clips still playing take the rest of the step past the clip's end.
			p.updateSubs(rem)
			return
		}
		if consumed == 0 && p.tl.Time() == prevPos && (p.speed < 0) == rev && !p.loop {
			return
		}
		if !p.tl.Playing() || p.speed == 0 {
			return
		}
	}
}

// updateSubs advances the nested sub-players by dt and drops the ones that finished.
func (p *Player) updateSubs(dt time.Duration) {
	if dt > 0 {
		rmGen := p.rmGen
		for _, sub := range slices.Clone(p.activeSubs) {
			sub.player.Update(dt)
			if p.rootMotionEnabled && p.rmGen == rmGen {
				sd := sub.player.consumeRootMotionDelta()
				p.rmDX += sd.dx
				p.rmDY += sd.dy
				p.rmDRot += sd.dRot
				p.rmDriven |= sd.driven
			}
		}
	}
	p.pruneSubs()
}

// pruneSubs drops the nested sub-players that do not loop and have played to their end.
func (p *Player) pruneSubs() {
	p.activeSubs = slices.DeleteFunc(p.activeSubs, func(sub *subPlayerEntry) bool {
		if !sub.player.Done() {
			return false
		}
		sub.player.Close()
		return true
	})
}

func (p *Player) advanceQueue() {
	if len(p.queue) == 0 {
		return
	}
	next := p.queue[0]
	p.queue = p.queue[1:]
	p.installCompiled(next)
	p.captureTracks()
	if p.speed < 0 {
		p.tl.Seek(p.length)
	} else {
		p.tl.Seek(0)
	}
	p.applyExtrapolated(p.tl.Time())
	p.tl.Play()
}

func (p *Player) triggerNestedClip(key int, triggerAt time.Duration, target, clipPath string) {
	if p.clips == nil || clipPath == "" {
		return
	}
	if p.depth >= MaxNestedClipDepth || p.ancestors[clipPath] {
		return
	}
	subClip, err := p.clips.Animation(clipPath)
	if err != nil || subClip == nil {
		return
	}
	subBind := scopedBinder(p.bind, target)
	sub, err := newPlayer(subClip, p.reg, p.lookup, subBind)
	if err != nil {
		return
	}
	if p.getter != nil {
		sub.getter = scopedGetter(p.getter, target)
	}
	if p.rootMotionEnabled {
		p.propagateRootMotionToSub(sub, target)
	}
	if p.mixer != nil && p.soundCache == nil {
		// Make the cache before sharing it, so the sub-player's loads land where the root player's Close releases them.
		p.soundCache = make(map[string]*loadedSound)
	}
	sub.mixer = p.mixer
	sub.soundFS = p.soundFS
	sub.soundResolver = p.soundResolver
	sub.audioSource = p.audioSource
	sub.soundCache = p.soundCache
	sub.sharedSounds = true
	sub.clips = p.clips
	sub.OnSound = p.OnSound
	sub.depth = p.depth + 1
	sub.ancestors = make(map[string]bool, len(p.ancestors)+1)
	for k := range p.ancestors {
		sub.ancestors[k] = true
	}
	sub.ancestors[clipPath] = true
	p.pendingSubs = slices.DeleteFunc(p.pendingSubs, func(old *subPlayerEntry) bool { return old.key == key })
	p.pendingSubs = append(p.pendingSubs, &subPlayerEntry{
		player:    sub,
		triggerAt: triggerAt,
		target:    target,
		key:       key,
	})
}

func scopedBinder(parent Binder, nestedTarget string) Binder {
	if nestedTarget == "" {
		return parent
	}
	return func(target string, prop Property) (func(float64), error) {
		if target == "" {
			target = nestedTarget
		}
		set, err := parent(target, prop)
		if err == nil && prop.bindMeta != nil {
			prop.bindMeta.selfID = nestedTarget
		}
		return set, err
	}
}

func scopedGetter(parent Getter, nestedTarget string) Getter {
	if nestedTarget == "" || parent == nil {
		return parent
	}
	return func(target string, prop Property) (float64, bool) {
		if target == "" {
			target = nestedTarget
		}
		return parent(target, prop)
	}
}

func (p *Player) triggerSound(key resource.SoundKey) {
	soundPath := key.Sound
	if p.OnSound != nil {
		p.OnSound(soundPath)
	}
	if p.mixer == nil || soundPath == "" {
		return
	}
	if p.soundCache == nil {
		p.soundCache = make(map[string]*loadedSound)
	}
	entry := p.soundCache[soundPath]
	if entry == nil {
		entry = p.loadSoundEntry(soundPath)
		p.soundCache[soundPath] = entry
	}
	p.playSoundEntry(entry, key)
}

func (p *Player) loadSoundEntry(soundPath string) *loadedSound {
	var res *resource.Sound
	if p.soundResolver != nil {
		if s, err := p.soundResolver.Sound(soundPath); err == nil {
			res = s
		}
	} else if p.soundFS != nil {
		lower := strings.ToLower(soundPath)
		if strings.HasSuffix(lower, ".sound.yaml") || strings.HasSuffix(lower, ".sound.yml") {
			if data, err := fs.ReadFile(p.soundFS, soundPath); err == nil {
				if s, err := resource.ParseAs[*resource.Sound](data); err == nil {
					res = s
				}
			}
		}
	}
	if res == nil {
		return &loadedSound{
			bus:      "effects",
			sources:  []string{soundPath},
			effects:  make([]*sound.Effect, 1),
			rawBytes: make([][]byte, 1),
			loading:  make([]bool, 1),
			pending:  make([][]audio.Voice, 1),
		}
	}
	bus := res.Bus
	if bus == "" {
		bus = "effects"
	}
	n := len(res.Variants)
	sources := make([]string, n)
	clips := make([]sound.Clip, n)
	weights := make([]float64, n)
	hasWeight := false
	for i, v := range res.Variants {
		sources[i] = v.Source
		clips[i] = sound.Clip{Name: v.Source}
		if v.Weight > 0 {
			weights[i] = float64(v.Weight)
			hasWeight = true
		} else {
			weights[i] = 1
		}
	}
	opts := sound.CueOptions{
		Clips:       clips,
		PitchMin:    float64(res.Pitch[0]),
		PitchMax:    float64(res.Pitch[1]),
		VolumeMin:   float64(res.Volume[0]),
		VolumeMax:   float64(res.Volume[1]),
		AllowRepeat: res.Mode == "random",
		Caption:     res.Caption.SoundCaption(),
	}
	if hasWeight {
		opts.Weights = weights
	}
	return &loadedSound{
		res:      res,
		bus:      bus,
		limit:    res.Limit,
		seqMode:  res.Mode == "sequential",
		cue:      sound.NewCue(1, opts),
		effects:  make([]*sound.Effect, n),
		sources:  sources,
		rawBytes: make([][]byte, n),
		loading:  make([]bool, n),
		pending:  make([][]audio.Voice, n),
	}
}

func (p *Player) playSoundEntry(entry *loadedSound, key resource.SoundKey) {
	if entry == nil || len(entry.sources) == 0 || p.mixer == nil {
		return
	}
	idx := 0
	pitch := 1.0
	vol := float32(1)
	if entry.cue != nil {
		pick := entry.cue.Pick()
		if pick.Valid() {
			idx = pick.Index
			pitch = pick.Pitch
			vol = float32(pick.Volume)
		}
		if entry.seqMode {
			idx = entry.seqIdx % len(entry.sources)
			entry.seqIdx++
		}
	}
	muted := false
	if key.Volume != nil {
		kv := *key.Volume
		if !math.IsNaN(float64(kv)) && !math.IsInf(float64(kv), 0) {
			if kv <= 0 {
				vol = 0
				muted = true
			} else {
				vol *= kv
				if vol <= 0 {
					vol = 0
					muted = true
				} else if vol > 1 {
					vol = 1
				}
			}
		}
	}
	if key.Pitch != nil {
		kp := float64(*key.Pitch)
		if !math.IsNaN(kp) && !math.IsInf(kp, 0) && kp > 0 {
			pitch *= kp
		}
	}
	// The cue's pitch plays as the voice's rate, as sound.Cue's own plays do, so every pick reuses the variant's one loaded effect.
	voice := audio.Voice{Volume: vol, Rate: float32(pitch), Muted: muted}
	if muted {
		return
	}
	if key.Offset > 0 && !math.IsNaN(float64(key.Offset)) && !math.IsInf(float64(key.Offset), 0) {
		if p.playSoundOffset(entry, idx, key.Offset, voice) {
			return
		}
	}
	if ef := entry.effects[idx]; ef != nil {
		ef.Play(voice)
		return
	}
	entry.pending[idx] = append(entry.pending[idx], voice)
	if entry.loading[idx] {
		return
	}
	entry.loading[idx] = true
	slot := idx
	p.mixer.LoadEffect(p.resolveAudioSource(entry, idx), entry.bus, entry.limit, func(ef *sound.Effect, err error) {
		entry.loading[slot] = false
		voices := entry.pending[slot]
		entry.pending[slot] = nil
		if err != nil || ef == nil {
			return
		}
		if entry.closed {
			ef.Close()
			return
		}
		// The player owns this effect, so the sound resource's caption becomes its caption and every play of it reaches the mixer's caption handler.
		ef.Caption = entry.cue.Caption()
		entry.effects[slot] = ef
		for _, v := range voices {
			ef.Play(v)
		}
	})
}

// playSoundOffset plays variant idx starting offsetSec seconds into an in-memory 16-bit PCM WAV source, caching the trimmed effect per (variant, offset). Workaround for https://github.com/nsgo-dev/nsgo/issues/5249 (audio.Voice lacks an in-buffer start offset). Returns false when the source is not a trimmable WAV (or offset rounds to 0 frames), caching that fallback sentinel so repeated triggers avoid re-decoding.
func (p *Player) playSoundOffset(entry *loadedSound, idx int, offsetSec float32, voice audio.Voice) bool {
	ck := soundOffsetKey{slot: idx, offsetBits: math.Float32bits(offsetSec)}
	if entry.offsetSlots != nil {
		if os := entry.offsetSlots[ck]; os != nil {
			if os.fallback {
				return false
			}
			if os.skip {
				return true
			}
			if os.effect != nil {
				os.effect.Play(voice)
				return true
			}
			os.pending = append(os.pending, voice)
			return true
		}
	}
	src := p.resolveAudioSource(entry, idx)
	trimmed, empty, ok := trimWAVOffset(src.Data, offsetSec)
	if entry.offsetSlots == nil {
		entry.offsetSlots = make(map[soundOffsetKey]*loadedOffsetSound)
	}
	if !ok {
		entry.offsetSlots[ck] = &loadedOffsetSound{fallback: true}
		return false
	}
	if empty {
		entry.offsetSlots[ck] = &loadedOffsetSound{skip: true}
		return true
	}
	os := &loadedOffsetSound{
		loading: true,
		pending: []audio.Voice{voice},
	}
	entry.offsetSlots[ck] = os
	p.mixer.LoadEffect(audio.Source{Data: trimmed}, entry.bus, entry.limit, func(ef *sound.Effect, err error) {
		os.loading = false
		voices := os.pending
		os.pending = nil
		if err != nil || ef == nil {
			delete(entry.offsetSlots, ck)
			return
		}
		if entry.closed {
			ef.Close()
			return
		}
		// A trimmed offset play is the same sound, so it carries the resource's caption like the variant's full effect.
		ef.Caption = entry.cue.Caption()
		os.effect = ef
		for _, v := range voices {
			ef.Play(v)
		}
	})
	return true
}

// releaseSounds closes the effects the player loaded for sound keys and forgets them. A nested sub-player shares its root player's cache and leaves it to the root.
func (p *Player) releaseSounds() {
	if p.sharedSounds {
		p.soundCache = nil
		p.sharedSounds = false
		return
	}
	for _, entry := range p.soundCache {
		entry.closed = true
		for i, ef := range entry.effects {
			if ef != nil {
				ef.Close()
				entry.effects[i] = nil
			}
		}
		for k, os := range entry.offsetSlots {
			if os != nil && os.effect != nil {
				os.effect.Close()
				os.effect = nil
			}
			delete(entry.offsetSlots, k)
		}
	}
	p.soundCache = nil
}

// dropSubs closes and forgets every nested sub-player.
func (p *Player) dropSubs() {
	for _, sub := range p.activeSubs {
		sub.player.Close()
	}
	for _, sub := range p.pendingSubs {
		sub.player.Close()
	}
	p.activeSubs = nil
	p.pendingSubs = nil
}

// Close releases what the player holds outside itself: the sound effects it loaded through its Mixer for sound keys, and the nested clips it started. Sounds still playing stop as their effects close. Call it when the player is no longer used, such as before replacing it with a new Player; the player can still Seek afterwards, and a later sound key loads its sound again.
func (p *Player) Close() {
	if p == nil {
		return
	}
	p.dropSubs()
	p.releaseSounds()
}

func (p *Player) resolveAudioSource(entry *loadedSound, idx int) audio.Source {
	path := entry.sources[idx]
	if p.audioSource != nil {
		return p.audioSource(path)
	}
	if entry.rawBytes[idx] == nil && p.soundFS != nil {
		if data, err := fs.ReadFile(p.soundFS, path); err == nil {
			entry.rawBytes[idx] = data
		}
	}
	if len(entry.rawBytes[idx]) > 0 {
		return audio.Source{Data: entry.rawBytes[idx]}
	}
	return audio.Source{URI: path}
}

func scaledDuration(dt time.Duration, scale float64) time.Duration {
	if dt <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return 0
	}
	f := math.Round(float64(dt) * scale)
	if f >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	if f <= 0 {
		return 0
	}
	return time.Duration(f)
}

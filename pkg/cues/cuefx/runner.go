// Package cuefx is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package cuefx runs client-side presentation handlers for pkg/cues: subscribing to ability.Caster and stats.Sheet events, pooling 2D particles.Emitter and 3D particles.Emitter3D instances, tracking active looping sounds, camera shakes, target sprite flashes and animation states, and reconciling active cues across rollback without restarting loops.
//
// Keep cuefx out of headless server and simulation packages; dedicated servers import only pkg/cues (or neither) so no particle, sprite or audio code is linked.
package cuefx

import (
	"bytes"
	"cmp"
	"fmt"
	"hash/fnv"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultMaxPooledEmitters = 64

// ParticleSpec is one 2D emitter configuration and local offset produced by loading a particle emitter (.particles.yaml) or multi-emitter effect (.effect.yaml) file.
type ParticleSpec struct {
	Config  particles.Config
	OffsetX float32
	OffsetY float32
	// Duration is how long the emitter emits on a once cue whose particles.duration is unset (an effect emitter's duration); zero states none.
	Duration time.Duration
}

// ParticleSpec3D is one 3D emitter configuration and local offset produced by loading a 3D particle emitter (.particles3d.yaml) file or the emitters3d of an effect (.effect.yaml) file.
type ParticleSpec3D struct {
	Config particles.Emitter3DConfig
	// Offset moves the emitter from the cue's 3D attach point, in metres.
	Offset math3d.Vec3
	// Duration is how long the emitter emits on a once cue whose particles.duration is unset (an effect emitter's duration); zero states none.
	Duration time.Duration
}

// Config configures a client-side cue Runner. Every field is optional.
type Config struct {
	// FS loads 2D particle emitter (.particles.yaml), 3D particle emitter (.particles3d.yaml) and particle effect (.effect.yaml) files referenced by cue particles.file entries.
	FS fs.FS
	// Atlas is bound to pooled 2D particle emitters so particles.Emitter.Draw renders their frames.
	Atlas *sprite.Atlas
	// LoadParticles supplies the 2D emitters of a particles.file entry. When LoadParticles or LoadParticles3D is non-nil, FS is not read for particles and a nil loader supplies no emitters.
	LoadParticles func(file string) ([]ParticleSpec, error)
	// LoadParticles3D supplies the 3D emitters of a particles.file entry; see LoadParticles.
	LoadParticles3D func(file string) ([]ParticleSpec3D, error)
	// PlaySound plays a cue's sound and optionally returns a stop callback that Runner calls once when a whileActive cue stops.
	PlaySound func(s cues.Sound, ev cues.Event) (stop func())
	// ResolveAttach maps a target ID and attach point name to 2D world coordinates. Called on spawn and on every Update so active 2D emitters follow moving targets.
	ResolveAttach func(target, attach string) (x, y float32, ok bool)
	// ResolveAttach3D maps a target ID and attach point name to a 3D world position in metres. Called on spawn and on every Update so active 3D emitters follow moving targets; when nil or not ok, 3D emitters spawn at the world origin plus their offsets.
	ResolveAttach3D func(target, attach string) (pos math3d.Vec3, ok bool)
	// Camera, when non-nil, receives every shake cue as a camera impulse: a translation of up to Amplitude along each axis (points for a 2D Director, metres for a 3D one) that fades to zero over Duration, scaled by the Director's impulse gain and reduced-motion settings. ShakeOffset keeps tracking the same shakes, so position a camera from one of them, not both. Reset does not withdraw impulses already sent; call Director.ClearImpulses for that.
	Camera *camera.Director
	// OnShake is called whenever a shake cue fires, in addition to Runner's built-in deterministic ShakeOffset state.
	OnShake func(s cues.Shake, ev cues.Event)
	// OnFlash is called whenever a flash cue fires with the parsed color, in addition to Runner's built-in FlashState tracker.
	OnFlash func(f cues.Flash, color core.Color, ev cues.Event)
	// OnAnimation is called when an animation cue starts.
	OnAnimation func(state string, ev cues.Event)
	// OnAnimationStop is called once when a whileActive cue with an animation stops.
	OnAnimationStop func(state string, ev cues.Event)
	// OnError receives asset-loading errors (such as a missing particle file).
	OnError func(ev cues.Event, err error)
	// MaxPooledEmitters caps idle 2D and 3D emitters retained in the pool together (default 64 when <= 0).
	MaxPooledEmitters int
	// Quality optionally sets the quality level passed to EffectPlayer for effect files; nil defaults to quality.High.
	Quality *quality.Level
}

// PoolStats reports particle emitter pool utilization on a Runner; each count includes 2D and 3D emitters.
type PoolStats struct {
	// Active is the number of emitters currently running for whileActive cues.
	Active int
	// OneShots is the number of emitters currently running for once cues.
	OneShots int
	// Draining is the number of stopped emitters finishing their remaining live particles before returning to the pool.
	Draining int
	// Pooled is the number of idle emitters ready for reuse.
	Pooled int
	// Created is the total number of particles.Emitter instances allocated.
	Created int
	// Reused is the total number of times an emitter was acquired from the pool instead of allocated.
	Reused int
}

type activeKey struct {
	tag    string
	target string
}

// activeEmitter is one live 2D emitter, 3D emitter, or composite EffectPlayer.
type activeEmitter struct {
	emitter            *particles.Emitter
	emitter3D          *particles.Emitter3D
	player             *particles.EffectPlayer
	effect             *particles.Effect
	effectKey          effectPoolKey
	effectCount        int
	has2D              bool
	has3D              bool
	oneShotEffectBurst bool
	target             string
	attach             string
	offsetX            float32
	offsetY            float32
	offset3D           math3d.Vec3
	elapsed            time.Duration
	stopEmitAfter      time.Duration
	// window, when positive, is the stated emission duration of a one-shot: the emitter emits as authored until elapsed reaches window, then only ages its particles.
	window time.Duration
}

type effectPoolKey struct {
	file     string
	oneShot  bool
	duration time.Duration
}

type pooledEffect struct {
	key    effectPoolKey
	effect *particles.Effect
	player *particles.EffectPlayer
	count  int
}

func (ae *activeEmitter) emitterCount() int {
	if ae.player != nil {
		return ae.effectCount
	}
	return 1
}

func (ae *activeEmitter) update(dt time.Duration) {
	if ae.player != nil {
		ae.player.Update(dt)
		return
	}
	if ae.emitter != nil {
		ae.emitter.Update(dt)
	} else {
		ae.emitter3D.Update(dt)
	}
}

func (ae *activeEmitter) advance(dt time.Duration) {
	if ae.player != nil {
		ae.player.Update(dt)
		return
	}
	if ae.emitter != nil {
		ae.emitter.Advance(dt)
	} else {
		ae.emitter3D.Advance(dt)
	}
}

// stopEmitting turns off continuous emission and scheduled bursts so the emitter only ages its live particles.
func (ae *activeEmitter) stopEmitting() {
	if ae.player != nil {
		ae.player.Stop()
		return
	}
	if ae.emitter != nil {
		ae.emitter.Rate = 0
		ae.emitter.Bursts = nil
	} else {
		ae.emitter3D.Rate = 0
	}
}

// live reports whether the emitter still has particles (or, for 3D, fading trails) to show.
func (ae *activeEmitter) live() bool {
	if ae.player != nil {
		return !ae.player.Finished()
	}
	if ae.emitter != nil {
		return ae.emitter.Count() > 0
	}
	return ae.emitter3D.Active() || ae.emitter3D.TrailCount() > 0
}

// stepWindow advances a one-shot with a stated emission window: the part of dt inside the window emits, the rest only ages particles, so a rate r emits r * window particles whatever the step size.
func (ae *activeEmitter) stepWindow(dt time.Duration) {
	emit := dt
	if rem := ae.window - ae.elapsed; rem < dt {
		emit = max(rem, 0)
	}
	if emit > 0 {
		ae.update(emit)
	}
	if rest := dt - emit; rest > 0 {
		ae.advance(rest)
	}
	ae.elapsed = addDurationSat(ae.elapsed, dt)
}

type activeCueState struct {
	emitters  []*activeEmitter
	stopSound func()
	animation string
}

type activeShake struct {
	amplitude float64
	duration  time.Duration
	elapsed   time.Duration
	phaseX    float64
	phaseY    float64
}

type activeFlash struct {
	color    core.Color
	duration time.Duration
	elapsed  time.Duration
}

type watchedCaster struct {
	caster *ability.Caster
	target string
	active *bool
}

type watchedSheet struct {
	sheet  *stats.Sheet
	target string
	active *bool
}

// Runner executes client-side presentation handlers for a cues.Set: subscribing to ability.Caster and stats.Sheet events, pooling particle emitters, tracking looping sounds, camera shakes, target flashes and animations, and reconciling active cues across rollback.
type Runner struct {
	cfg       Config
	player    *cues.Player
	maxPooled int

	particleCache map[string]particleSpecs

	activeCues      map[activeKey]*activeCueState
	activeKeys      []activeKey
	activeKeysDirty bool
	oneShots        []*activeEmitter
	draining        []*activeEmitter
	pool            []*particles.Emitter
	pool3D          []*particles.Emitter3D
	poolEffects     []pooledEffect
	created         int
	reused          int

	shakes  []activeShake
	flashes map[string]activeFlash

	casters []watchedCaster
	sheets  []watchedSheet
}

// NewRunner validates set and constructs a client-side cue Runner.
func NewRunner(set *cues.Set, cfg Config) (*Runner, error) {
	maxPooled := cfg.MaxPooledEmitters
	if maxPooled <= 0 {
		maxPooled = defaultMaxPooledEmitters
	}
	r := &Runner{
		cfg:           cfg,
		maxPooled:     maxPooled,
		particleCache: make(map[string]particleSpecs),
		activeCues:    make(map[activeKey]*activeCueState),
		flashes:       make(map[string]activeFlash),
	}
	p, err := cues.NewPlayer(set, cues.Hooks{
		Particles: r.handleParticles,
		Sound:     r.handleSound,
		Shake:     r.handleShake,
		Flash:     r.handleFlash,
		Animation: r.handleAnimation,
		Stop:      r.handleStop,
	})
	if err != nil {
		return nil, err
	}
	r.player = p
	return r, nil
}

// Player returns the underlying deterministic cues.Player.
func (r *Runner) Player() *cues.Player {
	if r == nil {
		return nil
	}
	return r.player
}

// Dispatch delivers one cue event directly to the underlying player.
func (r *Runner) Dispatch(ev cues.Event) {
	if r == nil {
		return
	}
	r.player.Dispatch(ev)
}

// DispatchAll delivers each cue event in order to the underlying player.
func (r *Runner) DispatchAll(events []cues.Event) {
	if r == nil {
		return
	}
	r.player.DispatchAll(events)
}

// Forget drops one-shot deduplication records strictly older than before.
func (r *Runner) Forget(before uint64) {
	if r == nil {
		return
	}
	r.player.Forget(before)
}

// WatchCaster subscribes r to caster's ability events for target and registers caster for Reconcile.
// Any existing caster.OnEvent callback is preserved and called before cue dispatch.
// Call the returned function to stop watching caster.
func (r *Runner) WatchCaster(caster *ability.Caster, target string) func() {
	if r == nil || caster == nil {
		return func() {}
	}
	active := new(bool)
	*active = true
	runner := r
	prev := caster.OnEvent
	caster.OnEvent = func(ev ability.Event) {
		if prev != nil {
			prev(ev)
		}
		if *active && runner != nil {
			runner.player.DispatchAll(caster.CueEvents(ev, target))
		}
	}
	r.casters = append(r.casters, watchedCaster{caster: caster, target: target, active: active})
	return func() {
		if !*active {
			return
		}
		*active = false
		if runner != nil {
			runner.casters = slices.DeleteFunc(runner.casters, func(w watchedCaster) bool { return w.active == active })
			runner = nil
		}
	}
}

// WatchSheet subscribes r to sheet's effect lifecycle events for target and registers sheet for Reconcile.
// Any existing sheet.OnEffect callback is preserved and called before cue dispatch.
// Call the returned function to stop watching sheet.
func (r *Runner) WatchSheet(sheet *stats.Sheet, target string) func() {
	if r == nil || sheet == nil {
		return func() {}
	}
	active := new(bool)
	*active = true
	runner := r
	prev := sheet.OnEffect
	sheet.OnEffect = func(ev stats.EffectEvent) {
		if prev != nil {
			prev(ev)
		}
		if *active && runner != nil {
			runner.player.DispatchAll(ev.CueEvents(target))
		}
	}
	r.sheets = append(r.sheets, watchedSheet{sheet: sheet, target: target, active: active})
	return func() {
		if !*active {
			return
		}
		*active = false
		if runner != nil {
			runner.sheets = slices.DeleteFunc(runner.sheets, func(w watchedSheet) bool { return w.active == active })
			runner = nil
		}
	}
}

// Reconcile gathers the active while-active cues from every watched Caster and Sheet (plus any extra active cues) and reconciles the player at step without restarting cues that remain active.
func (r *Runner) Reconcile(step uint64, extra ...cues.Active) {
	if r == nil {
		return
	}
	var want []cues.Active
	for _, w := range r.casters {
		if *w.active {
			want = append(want, w.caster.ActiveCues(w.target)...)
		}
	}
	for _, w := range r.sheets {
		if *w.active {
			want = append(want, w.sheet.ActiveCues(w.target)...)
		}
	}
	want = append(want, extra...)
	r.player.Reconcile(want, step)
}

// Reset stops every active cue, releases all active/one-shot/draining emitters back to the pool, clears shakes and flashes, and clears one-shot records.
func (r *Runner) Reset(step uint64) {
	if r == nil {
		return
	}
	r.player.Reset(step)
	for _, ae := range r.oneShots {
		r.releaseEmitter(ae)
	}
	clear(r.oneShots)
	r.oneShots = r.oneShots[:0]
	for _, ae := range r.draining {
		r.releaseEmitter(ae)
	}
	clear(r.draining)
	r.draining = r.draining[:0]
	r.shakes = r.shakes[:0]
	clear(r.flashes)
}

// Update advances all active, one-shot and draining particle emitters, camera shakes, and sprite flashes by dt.
// Non-positive dt does nothing.
func (r *Runner) Update(dt time.Duration) {
	if r == nil || dt <= 0 {
		return
	}
	for _, k := range r.sortedActiveKeys() {
		st, ok := r.activeCues[k]
		if !ok {
			continue
		}
		for _, ae := range st.emitters {
			r.syncEmitterPos(ae)
			ae.update(dt)
		}
	}

	ow := 0
	for _, ae := range r.oneShots {
		r.syncEmitterPos(ae)
		if ae.player != nil {
			ae.player.Update(dt)
			if ae.oneShotEffectBurst {
				ae.player.Stop()
				ae.oneShotEffectBurst = false
			}
			if ae.player.Finished() {
				r.releaseEmitter(ae)
				continue
			}
		} else if ae.window > 0 {
			ae.stepWindow(dt)
			if ae.elapsed >= ae.window && !ae.live() {
				r.releaseEmitter(ae)
				continue
			}
		} else {
			ae.update(dt)
			ae.elapsed = addDurationSat(ae.elapsed, dt)
			if ae.elapsed > ae.stopEmitAfter {
				ae.stopEmitting()
				if !ae.live() {
					r.releaseEmitter(ae)
					continue
				}
			}
		}
		r.oneShots[ow] = ae
		ow++
	}
	clear(r.oneShots[ow:])
	r.oneShots = r.oneShots[:ow]

	dw := 0
	for _, ae := range r.draining {
		ae.update(dt)
		if !ae.live() {
			r.releaseEmitter(ae)
			continue
		}
		r.draining[dw] = ae
		dw++
	}
	clear(r.draining[dw:])
	r.draining = r.draining[:dw]

	sw := 0
	for _, sh := range r.shakes {
		sh.elapsed = addDurationSat(sh.elapsed, dt)
		if sh.elapsed < sh.duration {
			r.shakes[sw] = sh
			sw++
		}
	}
	r.shakes = r.shakes[:sw]

	for target, fl := range r.flashes {
		fl.elapsed = addDurationSat(fl.elapsed, dt)
		if fl.elapsed >= fl.duration {
			delete(r.flashes, target)
		} else {
			r.flashes[target] = fl
		}
	}
}

// Draw draws every active, one-shot and draining 2D particle emitter onto d in deterministic order.
func (r *Runner) Draw(d *core.Drawing) {
	if r == nil || d == nil {
		return
	}
	r.forEachActiveEmitter(func(ae *activeEmitter) {
		if ae.player != nil {
			ae.player.Draw(d)
			return
		}
		if ae.emitter != nil {
			ae.emitter.Draw(d)
		}
	})
}

// ForEachEmitter calls fn for every live 2D emitter (active while-active cues in tag/target order, then one-shots, then draining emitters).
func (r *Runner) ForEachEmitter(fn func(*particles.Emitter)) {
	if r == nil || fn == nil {
		return
	}
	r.forEachActiveEmitter(func(ae *activeEmitter) {
		if ae.player != nil {
			for _, em := range ae.player.Emitters() {
				if em != nil {
					fn(em)
				}
			}
			return
		}
		if ae.emitter != nil {
			fn(ae.emitter)
		}
	})
}

// ForEachEmitter3D calls fn for every live 3D emitter, in the order of ForEachEmitter, so a 3D scene can upload and draw them (for example with particles.GPUParticles3D).
func (r *Runner) ForEachEmitter3D(fn func(*particles.Emitter3D)) {
	if r == nil || fn == nil {
		return
	}
	r.forEachActiveEmitter(func(ae *activeEmitter) {
		if ae.player != nil {
			for _, em := range ae.player.Emitters3D() {
				if em != nil {
					fn(em)
				}
			}
			return
		}
		if ae.emitter3D != nil {
			fn(ae.emitter3D)
		}
	})
}

func (r *Runner) forEachActiveEmitter(fn func(*activeEmitter)) {
	for _, k := range r.sortedActiveKeys() {
		st, ok := r.activeCues[k]
		if !ok {
			continue
		}
		for _, ae := range st.emitters {
			fn(ae)
		}
	}
	for _, ae := range r.oneShots {
		fn(ae)
	}
	for _, ae := range r.draining {
		fn(ae)
	}
}

// ShakeOffset returns the combined deterministic 2D camera shake offset in points at the current time, or (0, 0) when no shake is active. Each shake moves the camera at most its Amplitude along each axis, fading linearly to zero over its Duration. For a camera.Director, 2D or 3D, set Config.Camera instead.
func (r *Runner) ShakeOffset() (x, y float32) {
	if r == nil {
		return 0, 0
	}
	var sx, sy float64
	for _, sh := range r.shakes {
		if sh.duration <= 0 || sh.elapsed < 0 || sh.elapsed >= sh.duration || !finiteFloat(sh.amplitude) || sh.amplitude <= 0 {
			continue
		}
		decay := 1 - float64(sh.elapsed)/float64(sh.duration)
		if decay <= 0 || decay > 1 {
			continue
		}
		t := sh.elapsed.Seconds() * 2 * math.Pi * 24
		sx += math.Sin(t+sh.phaseX) * sh.amplitude * decay
		sy += math.Cos(t*1.17+sh.phaseY) * sh.amplitude * decay
	}
	return float32(sx), float32(sy)
}

// FlashState reports whether target currently has an active sprite flash, returning its color and linear remaining alpha in (0, 1]. Composite it as FlashComposite does, or draw the sprite with SpriteFlash.
func (r *Runner) FlashState(target string) (color core.Color, alpha float32, ok bool) {
	if r == nil {
		return 0, 0, false
	}
	fl, exists := r.flashes[target]
	if !exists || fl.duration <= 0 || fl.elapsed < 0 || fl.elapsed >= fl.duration {
		return 0, 0, false
	}
	rem := 1 - float32(fl.elapsed)/float32(fl.duration)
	if rem <= 0 {
		return 0, 0, false
	}
	if rem > 1 {
		rem = 1
	}
	return fl.color, rem, true
}

// SpriteFlash returns target's active flash as a sprite.Flash, whose Strength is FlashState's alpha times the flash color's own alpha, so a sprite.Effect draws the composite cues.Flash defines. It returns the zero (inactive) Flash when target has no flash.
func (r *Runner) SpriteFlash(target string) sprite.Flash {
	col, alpha, ok := r.FlashState(target)
	if !ok {
		return sprite.Flash{}
	}
	return sprite.Flash{Color: col, Strength: flashStrength(col, alpha)}
}

// FlashComposite returns base drawn under a cue flash of color flash at FlashState alpha: each sRGB channel of base moves toward flash's by alpha times flash's own alpha, rounded to 8 bits, and base's alpha is kept. This is the composite cues.Flash defines and sprite.Flash draws.
func FlashComposite(base, flash core.Color, alpha float32) core.Color {
	k := float64(flashStrength(flash, alpha))
	if k <= 0 {
		return base
	}
	mix := func(shift uint) core.Color {
		b := float64(base >> shift & 0xff)
		f := float64(flash >> shift & 0xff)
		return core.Color(uint32(math.Round(b*(1-k)+f*k))) << shift
	}
	return mix(24) | mix(16) | mix(8) | base&0xff
}

// flashStrength is the blend weight of a flash: alpha clamped to [0, 1] (0 when NaN) times color's own alpha.
func flashStrength(color core.Color, alpha float32) float32 {
	if !(alpha > 0) {
		return 0
	}
	alpha = min(alpha, 1)
	return alpha * float32(color&0xff) / 255
}

// PoolStats returns current particle emitter counts and pool allocation statistics.
func (r *Runner) PoolStats() PoolStats {
	if r == nil {
		return PoolStats{}
	}
	active := 0
	for _, st := range r.activeCues {
		for _, ae := range st.emitters {
			active += ae.emitterCount()
		}
	}
	oneShots := 0
	for _, ae := range r.oneShots {
		oneShots += ae.emitterCount()
	}
	draining := 0
	for _, ae := range r.draining {
		draining += ae.emitterCount()
	}
	pooled := len(r.pool) + len(r.pool3D)
	for _, pe := range r.poolEffects {
		pooled += pe.count
	}
	return PoolStats{
		Active:   active,
		OneShots: oneShots,
		Draining: draining,
		Pooled:   pooled,
		Created:  r.created,
		Reused:   r.reused,
	}
}

func (r *Runner) sortedActiveKeys() []activeKey {
	if !r.activeKeysDirty {
		return r.activeKeys
	}
	if len(r.activeCues) == 0 {
		r.activeKeys = nil
		r.activeKeysDirty = false
		return nil
	}
	keys := make([]activeKey, 0, len(r.activeCues))
	for k := range r.activeCues {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b activeKey) int {
		return cmp.Or(cmp.Compare(a.tag, b.tag), cmp.Compare(a.target, b.target))
	})
	r.activeKeys = keys
	r.activeKeysDirty = false
	return keys
}

func (r *Runner) ensureActiveState(ev cues.Event) *activeCueState {
	k := activeKey{tag: ev.Tag, target: ev.Target}
	st, ok := r.activeCues[k]
	if !ok {
		st = &activeCueState{}
		r.activeCues[k] = st
		r.activeKeysDirty = true
	}
	return st
}

func (r *Runner) handleParticles(p cues.Particles, ev cues.Event) {
	specs, err := r.loadParticleSpecs(p.File)
	if err != nil {
		if r.cfg.OnError != nil {
			r.cfg.OnError(ev, err)
		}
		return
	}
	if specs.effect == nil && len(specs.d2) == 0 && len(specs.d3) == 0 {
		return
	}
	var cueOff math3d.Vec3
	if p.Offset != nil {
		if finiteFloat(p.Offset.X) {
			cueOff.X = float32(p.Offset.X)
		}
		if finiteFloat(p.Offset.Y) {
			cueOff.Y = float32(p.Offset.Y)
		}
		if finiteFloat(p.Offset.Z) {
			cueOff.Z = float32(p.Offset.Z)
		}
	}
	oneShot := ev.Kind == cues.EventExecuted
	add := func(ae *activeEmitter) {
		if oneShot {
			r.oneShots = append(r.oneShots, ae)
		} else {
			st := r.ensureActiveState(ev)
			st.emitters = append(st.emitters, ae)
		}
	}

	if specs.effect != nil {
		r.spawnEffect(specs.effect, p, ev, cueOff, oneShot, add)
		return
	}
	if len(p.Params) > 0 && r.cfg.OnError != nil {
		r.cfg.OnError(ev, fmt.Errorf("cuefx: particles %q sets params, which are only valid on effect (.effect.yaml) files", p.File))
	}

	// window is the stated emission duration of a one-shot: the cue's own, else the emitter's.
	window := func(spec time.Duration) time.Duration {
		if !oneShot {
			return 0
		}
		if p.Duration > 0 {
			return time.Duration(p.Duration)
		}
		return spec
	}

	if len(specs.d2) > 0 {
		var baseX, baseY float32
		if r.cfg.ResolveAttach != nil {
			if x, y, ok := r.cfg.ResolveAttach(ev.Target, p.Attach); ok {
				baseX, baseY = x, y
			}
		}
		for _, spec := range specs.d2 {
			offX := cueOff.X + spec.OffsetX
			offY := cueOff.Y + spec.OffsetY
			w := window(spec.Duration)
			em, stopAfter := r.acquireEmitter(spec.Config, baseX+offX, baseY+offY, oneShot, w > 0)
			add(&activeEmitter{
				emitter:       em,
				target:        ev.Target,
				attach:        p.Attach,
				offsetX:       offX,
				offsetY:       offY,
				stopEmitAfter: stopAfter,
				window:        w,
			})
		}
	}

	if len(specs.d3) > 0 {
		var base math3d.Vec3
		if r.cfg.ResolveAttach3D != nil {
			if pos, ok := r.cfg.ResolveAttach3D(ev.Target, p.Attach); ok {
				base = pos
			}
		}
		for _, spec := range specs.d3 {
			// The emitter's own configured position is an offset from the attach point, as in a particles.EffectPlayer.
			off := cueOff.Add(spec.Offset).Add(spec.Config.Position)
			w := window(spec.Duration)
			em := r.acquireEmitter3D(spec.Config, base.Add(off), oneShot, w > 0)
			add(&activeEmitter{
				emitter3D: em,
				target:    ev.Target,
				attach:    p.Attach,
				offset3D:  off,
				window:    w,
			})
		}
	}
}

func (r *Runner) handleSound(s cues.Sound, ev cues.Event) {
	if r.cfg.PlaySound == nil {
		return
	}
	stop := r.cfg.PlaySound(s, ev)
	if ev.Kind == cues.EventAdded && stop != nil {
		st := r.ensureActiveState(ev)
		st.stopSound = stop
	}
}

func (r *Runner) handleShake(s cues.Shake, ev cues.Event) {
	dur := time.Duration(s.Duration)
	if finiteFloat(s.Amplitude) && s.Amplitude > 0 && dur > 0 {
		h := fnv.New64a()
		_, _ = h.Write([]byte(ev.Tag))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(ev.Target))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(ev.Instance))
		var stepBuf [8]byte
		for i := range 8 {
			stepBuf[i] = byte(ev.Step >> (8 * i))
		}
		_, _ = h.Write(stepBuf[:])
		sum := h.Sum64()
		phaseX := float64(sum&0xffffffff) / float64(1<<32) * 2 * math.Pi
		phaseY := float64(sum>>32) / float64(1<<32) * 2 * math.Pi
		r.shakes = append(r.shakes, activeShake{
			amplitude: s.Amplitude,
			duration:  dur,
			phaseX:    phaseX,
			phaseY:    phaseY,
		})
		if r.cfg.Camera != nil {
			if src := shakeImpulse(s.Amplitude, dur, sum); src != nil {
				r.cfg.Camera.Impulse(src, 1)
			}
		}
	}
	if r.cfg.OnShake != nil {
		r.cfg.OnShake(s, ev)
	}
}

// shakeImpulse returns the camera impulse of a cue shake: a translation-only profile whose per-axis amplitude is the shake's at strength 1, decaying to zero strength over dur, seeded from the shake event so a replay shakes the same way. It returns nil when the amplitude rounds to zero as a float32, because camera.Director replaces an all-zero profile amplitude with its default shake.
func shakeImpulse(amplitude float64, dur time.Duration, seed uint64) *camera.ImpulseSource {
	a := float32(min(amplitude, math.MaxFloat32))
	if !(a > 0) {
		return nil
	}
	if seed == 0 {
		seed = 1
	}
	return &camera.ImpulseSource{
		Seed: seed,
		Profile: camera.ImpulseProfile{
			PositionAmplitude: math3d.Vec3{X: a, Y: a, Z: a},
			Decay:             float32(1 / dur.Seconds()),
		},
	}
}

func (r *Runner) handleFlash(f cues.Flash, ev cues.Event) {
	col, ok := ParseColor(f.Color)
	if !ok {
		col = core.RGB(0xffffff)
	}
	dur := time.Duration(f.Duration)
	if dur > 0 {
		r.flashes[ev.Target] = activeFlash{color: col, duration: dur}
	}
	if r.cfg.OnFlash != nil {
		r.cfg.OnFlash(f, col, ev)
	}
}

func (r *Runner) handleAnimation(state string, ev cues.Event) {
	if ev.Kind == cues.EventAdded {
		st := r.ensureActiveState(ev)
		st.animation = state
	}
	if r.cfg.OnAnimation != nil {
		r.cfg.OnAnimation(state, ev)
	}
}

func (r *Runner) handleStop(c cues.Cue, ev cues.Event) {
	k := activeKey{tag: c.Tag, target: ev.Target}
	var stopSound func()
	if st, ok := r.activeCues[k]; ok {
		delete(r.activeCues, k)
		r.activeKeysDirty = true
		stopSound = st.stopSound
		st.stopSound = nil
		emitters := st.emitters
		st.emitters = nil
		for _, ae := range emitters {
			ae.stopEmitting()
			if !ae.live() {
				r.releaseEmitter(ae)
			} else {
				r.draining = append(r.draining, ae)
			}
		}
	}
	if c.Animation != "" && r.cfg.OnAnimationStop != nil {
		defer r.cfg.OnAnimationStop(c.Animation, ev)
	}
	if stopSound != nil {
		stopSound()
	}
}

func (r *Runner) syncEmitterPos(ae *activeEmitter) {
	if ae.player != nil {
		if ae.has2D && r.cfg.ResolveAttach != nil {
			if x, y, ok := r.cfg.ResolveAttach(ae.target, ae.attach); ok {
				ae.player.SetTransform(x+ae.offsetX, y+ae.offsetY, 0)
			}
		}
		if ae.has3D && r.cfg.ResolveAttach3D != nil {
			if pos, ok := r.cfg.ResolveAttach3D(ae.target, ae.attach); ok {
				ae.player.SetTransform3D(pos.Add(ae.offset3D), math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1})
			}
		}
		return
	}
	if ae.emitter3D != nil {
		if r.cfg.ResolveAttach3D == nil {
			return
		}
		if pos, ok := r.cfg.ResolveAttach3D(ae.target, ae.attach); ok {
			ae.emitter3D.Position = pos.Add(ae.offset3D)
		}
		return
	}
	if r.cfg.ResolveAttach == nil {
		return
	}
	if x, y, ok := r.cfg.ResolveAttach(ae.target, ae.attach); ok {
		ae.emitter.X = x + ae.offsetX
		ae.emitter.Y = y + ae.offsetY
	}
}

// acquireEmitter takes a pooled or new 2D emitter configured as cfg at (x, y). A one-shot without a stated emission window plays its bursts only, or one burst of round(Rate * 0.15) particles when it has none, and returns when its last burst is due; a windowed one-shot keeps its rate and bursts for Update to stop at the window's end.
func (r *Runner) acquireEmitter(cfg particles.Config, x, y float32, oneShot, windowed bool) (*particles.Emitter, time.Duration) {
	var em *particles.Emitter
	if n := len(r.pool); n > 0 {
		em = r.pool[n-1]
		r.pool[n-1] = nil
		r.pool = r.pool[:n-1]
		r.reused++
	} else {
		em = &particles.Emitter{}
		r.created++
	}
	em.Atlas = r.cfg.Atlas
	em.Frames = nil
	em.ReloadConfig(cfg)
	em.Reset()
	em.X = x
	em.Y = y

	var stopAfter time.Duration
	if oneShot && !windowed {
		if len(em.Bursts) > 0 {
			em.Rate = 0
			for _, b := range em.Bursts {
				end := b.Time
				if b.Cycles > 1 && b.Interval > 0 {
					end = addDurationSat(end, mulDurationSat(b.Cycles-1, b.Interval))
				}
				if end > stopAfter {
					stopAfter = end
				}
			}
		} else if em.Rate > 0 {
			count := max(1, int(math.Round(float64(em.Rate)*0.15)))
			em.Rate = 0
			em.Burst(count)
		}
	}
	return em, stopAfter
}

// acquireEmitter3D takes a pooled or new 3D emitter configured as cfg at pos. A one-shot without a stated emission window emits one burst of round(Rate * 0.15) particles instead of its rate, as a 2D one does.
func (r *Runner) acquireEmitter3D(cfg particles.Emitter3DConfig, pos math3d.Vec3, oneShot, windowed bool) *particles.Emitter3D {
	var em *particles.Emitter3D
	if n := len(r.pool3D); n > 0 {
		em = r.pool3D[n-1]
		r.pool3D[n-1] = nil
		r.pool3D = r.pool3D[:n-1]
		r.reused++
	} else {
		em = &particles.Emitter3D{}
		r.created++
	}
	// Cues simulate on the CPU, so a "gpu" definition runs at its fallback cap.
	em.ReloadConfig(particles.CPUConfig3D(cfg))
	em.Reset()
	em.Position = pos
	if oneShot && !windowed && em.Rate > 0 {
		count := max(1, int(math.Round(float64(em.Rate)*0.15)))
		em.Rate = 0
		em.Burst(count)
	}
	return em
}

func (r *Runner) pooledCount() int {
	n := len(r.pool) + len(r.pool3D)
	for _, pe := range r.poolEffects {
		n += pe.count
	}
	return n
}

func (r *Runner) releaseEmitter(ae *activeEmitter) {
	if ae.player != nil {
		ae.player.Stop()
		ae.player.Clear()
		if r.pooledCount()+ae.effectCount <= r.maxPooled {
			r.poolEffects = append(r.poolEffects, pooledEffect{
				key:    ae.effectKey,
				effect: ae.effect,
				player: ae.player,
				count:  ae.effectCount,
			})
		}
		ae.player = nil
		ae.effect = nil
		return
	}
	if em := ae.emitter3D; em != nil {
		em.Reset()
		em.Rate = 0
		em.Position = math3d.Vec3{}
		if r.pooledCount() < r.maxPooled {
			r.pool3D = append(r.pool3D, em)
		}
		return
	}
	em := ae.emitter
	if em == nil {
		return
	}
	em.Reset()
	em.Atlas = nil
	em.Frames = nil
	em.Rate = 0
	em.Bursts = nil
	em.X = 0
	em.Y = 0
	if r.pooledCount() < r.maxPooled {
		r.pool = append(r.pool, em)
	}
}

// particleSpecs are the 2D and 3D emitters (or a composite Effect) one particles.file entry spawns.
type particleSpecs struct {
	effect *particles.Effect
	d2     []ParticleSpec
	d3     []ParticleSpec3D
}

func (r *Runner) loadParticleSpecs(file string) (particleSpecs, error) {
	clean := path.Clean(strings.TrimSpace(file))
	if !fs.ValidPath(clean) || clean == "." {
		return particleSpecs{}, fmt.Errorf("cuefx: invalid particles path %q", file)
	}
	if specs, ok := r.particleCache[clean]; ok {
		return specs, nil
	}
	var specs particleSpecs
	switch {
	case r.cfg.LoadParticles != nil || r.cfg.LoadParticles3D != nil:
		if r.cfg.LoadParticles != nil {
			d2, err := r.cfg.LoadParticles(clean)
			if err != nil {
				return particleSpecs{}, err
			}
			specs.d2 = d2
		}
		if r.cfg.LoadParticles3D != nil {
			d3, err := r.cfg.LoadParticles3D(clean)
			if err != nil {
				return particleSpecs{}, err
			}
			specs.d3 = d3
		}
	case r.cfg.FS == nil:
		return particleSpecs{}, nil
	default:
		var err error
		specs, err = loadParticleSpecsFS(r.cfg.FS, clean)
		if err != nil {
			return particleSpecs{}, err
		}
	}
	r.particleCache[clean] = specs
	return specs, nil
}

func finiteFloat(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func addDurationSat(a, b time.Duration) time.Duration {
	if b > 0 && a > math.MaxInt64-b {
		return math.MaxInt64
	}
	if b < 0 && a < math.MinInt64-b {
		return math.MinInt64
	}
	return a + b
}

func mulDurationSat(n int, d time.Duration) time.Duration {
	if n <= 0 || d <= 0 {
		return 0
	}
	if int64(n) > math.MaxInt64/int64(d) {
		return math.MaxInt64
	}
	return time.Duration(n) * d
}

func hasSuffixFold(name string, suffixes ...string) bool {
	lower := strings.ToLower(name)
	for _, suf := range suffixes {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

// loadParticleSpecsFS loads name by its suffix: .effect.yaml as an effect, .particles3d.yaml as a 3D emitter, and anything else as a 2D emitter, falling back to an effect and then to a 3D emitter when that fails.
func loadParticleSpecsFS(fsys fs.FS, name string) (particleSpecs, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return particleSpecs{}, fmt.Errorf("cuefx: read particles %q: %w", name, err)
	}
	if hasSuffixFold(name, ".effect.yaml", ".effect.yml") {
		return parseEffectSpecsFS(fsys, name, data)
	}
	opts3D := particles.Config3DOptions{ResolveMeshSurface: func(meshPath string) (*particles.MeshSurface3D, error) {
		doc, err := gltf.LoadModelFS(fsys, meshPath)
		if err != nil {
			return nil, err
		}
		return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
	}}
	if hasSuffixFold(name, ".particles3d.yaml", ".particles3d.yml") {
		cfg, err := particles.UnmarshalConfig3DYAMLWith(data, opts3D)
		if err != nil {
			return particleSpecs{}, fmt.Errorf("cuefx: parse 3D particles %q: %w", name, err)
		}
		if err := particles.LoadFieldFiles3D(fsys, &cfg); err != nil {
			return particleSpecs{}, fmt.Errorf("cuefx: parse 3D particles %q: %w", name, err)
		}
		return particleSpecs{d3: []ParticleSpec3D{{Config: cfg}}}, nil
	}
	cfg, err := particles.UnmarshalConfigYAML(data)
	if err == nil {
		return particleSpecs{d2: []ParticleSpec{{Config: cfg}}}, nil
	}
	if bytes.Contains(data, []byte("emitters")) {
		if specs, effErr := parseEffectSpecsFS(fsys, name, data); effErr == nil {
			return specs, nil
		}
	}
	if cfg3D, err3D := particles.UnmarshalConfig3DYAMLWith(data, opts3D); err3D == nil {
		if err := particles.LoadFieldFiles3D(fsys, &cfg3D); err != nil {
			return particleSpecs{}, fmt.Errorf("cuefx: parse 3D particles %q: %w", name, err)
		}
		return particleSpecs{d3: []ParticleSpec3D{{Config: cfg3D}}}, nil
	}
	return particleSpecs{}, fmt.Errorf("cuefx: parse particles %q: %w", name, err)
}

func parseEffectSpecsFS(fsys fs.FS, name string, data []byte) (particleSpecs, error) {
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		return particleSpecs{}, fmt.Errorf("cuefx: parse particle effect %q: %w", name, err)
	}
	return particleSpecs{effect: &eff}, nil
}

func (r *Runner) effectFiles() particles.EffectFiles {
	fsys := r.cfg.FS
	if fsys == nil {
		return particles.EffectFiles{}
	}
	return particles.EffectFiles{
		Particle2D: func(file string) (particles.Config, error) {
			return particles.LoadConfigFS(fsys, path.Clean(file))
		},
		Particle3D: func(file string) (particles.Emitter3DConfig, error) {
			cfg, err := particles.LoadConfig3DFSWith(fsys, path.Clean(file), particles.Config3DOptions{
				ResolveMeshSurface: func(meshPath string) (*particles.MeshSurface3D, error) {
					doc, err := gltf.LoadModelFS(fsys, meshPath)
					if err != nil {
						return nil, err
					}
					return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
				},
			})
			if err != nil {
				return particles.Emitter3DConfig{}, err
			}
			if err := particles.LoadFieldFiles3D(fsys, &cfg); err != nil {
				return particles.Emitter3DConfig{}, err
			}
			return cfg, nil
		},
		ReadFile: func(file string) ([]byte, error) {
			return fs.ReadFile(fsys, path.Clean(file))
		},
		MeshSurface3D: func(meshPath string) (*particles.MeshSurface3D, error) {
			doc, err := gltf.LoadModelFS(fsys, meshPath)
			if err != nil {
				return nil, err
			}
			return particles.NewMeshSurface3D(doc.DrawableTriangles()), nil
		},
	}
}

func (r *Runner) spawnEffect(src *particles.Effect, p cues.Particles, ev cues.Event, cueOff math3d.Vec3, oneShot bool, add func(*activeEmitter)) {
	eff := *src
	eff.Params = maps.Clone(src.Params)
	eff.Emitters = append([]particles.EffectEmitter(nil), src.Emitters...)
	eff.Emitters3D = append([]particles.EffectEmitter3D(nil), src.Emitters3D...)
	for _, name := range slices.Sorted(maps.Keys(p.Params)) {
		if err := eff.SetParamValue(name, p.Params[name]); err != nil {
			if r.cfg.OnError != nil {
				r.cfg.OnError(ev, fmt.Errorf("cuefx: particles params: %w", err))
			}
			return
		}
	}
	stopAfterOneBurst := false
	if oneShot {
		eff.Loop = false
		if p.Duration > 0 {
			dur := time.Duration(p.Duration)
			eff.Duration = dur
			for i := range eff.Emitters {
				eff.Emitters[i].Duration = dur
			}
			for i := range eff.Emitters3D {
				eff.Emitters3D[i].Duration = dur
			}
		} else if eff.Duration == 0 {
			hasWindow := false
			for _, em := range eff.Emitters {
				if em.Duration > 0 || em.Delay > 0 {
					hasWindow = true
					break
				}
			}
			if !hasWindow {
				for _, em := range eff.Emitters3D {
					if em.Duration > 0 || em.Delay > 0 {
						hasWindow = true
						break
					}
				}
			}
			if !hasWindow {
				stopAfterOneBurst = true
			}
		}
	}
	key := effectPoolKey{file: path.Clean(strings.TrimSpace(p.File)), oneShot: oneShot, duration: time.Duration(p.Duration)}
	var player *particles.EffectPlayer
	var activeEff *particles.Effect
	var emCount int
	for i := len(r.poolEffects) - 1; i >= 0; i-- {
		if r.poolEffects[i].key == key {
			pe := r.poolEffects[i]
			r.poolEffects = append(r.poolEffects[:i], r.poolEffects[i+1:]...)
			activeEff = pe.effect
			player = pe.player
			emCount = pe.count
			// Reset declared params to file defaults then apply p.Params via SetParamValue so Effect.Revision advances.
			for name, def := range src.Params {
				_ = activeEff.SetParam(name, def)
			}
			for _, name := range slices.Sorted(maps.Keys(p.Params)) {
				if err := activeEff.SetParamValue(name, p.Params[name]); err != nil {
					if r.cfg.OnError != nil {
						r.cfg.OnError(ev, fmt.Errorf("cuefx: particles params: %w", err))
					}
					return
				}
			}
			r.reused += emCount
			break
		}
	}
	if player == nil {
		var err error
		activeEff = &eff
		player, err = particles.NewEffectPlayer(activeEff, r.effectFiles())
		if err != nil {
			if r.cfg.OnError != nil {
				r.cfg.OnError(ev, fmt.Errorf("cuefx: effect %q: %w", p.File, err))
			}
			return
		}
		emCount = len(player.Emitters()) + len(player.Emitters3D())
		r.created += emCount
	}
	if r.cfg.Atlas != nil {
		if err := player.SetAtlas(r.cfg.Atlas); err != nil && r.cfg.OnError != nil {
			r.cfg.OnError(ev, err)
		}
	}
	if r.cfg.Quality != nil {
		player.SetQuality(*r.cfg.Quality)
	}
	has2D := len(eff.Emitters) > 0
	has3D := len(eff.Emitters3D) > 0
	var baseX, baseY float32
	if has2D && r.cfg.ResolveAttach != nil {
		if x, y, ok := r.cfg.ResolveAttach(ev.Target, p.Attach); ok {
			baseX, baseY = x, y
		}
	}
	var base3D math3d.Vec3
	if has3D && r.cfg.ResolveAttach3D != nil {
		if pos, ok := r.cfg.ResolveAttach3D(ev.Target, p.Attach); ok {
			base3D = pos
		}
	}
	player.Play(baseX+cueOff.X, baseY+cueOff.Y)
	if has3D {
		player.SetTransform3D(base3D.Add(cueOff), math3d.QuatIdentity(), math3d.Vec3{X: 1, Y: 1, Z: 1})
	}
	if stopAfterOneBurst {
		// Match acquireEmitter/acquireEmitter3D: a continuous rate-only one-shot with no duration or bursts emits one burst of round(rate * 0.15) particles so a small first dt never yields 0.
		for _, em := range player.Emitters() {
			if em != nil && len(em.Bursts) == 0 && em.Rate > 0 {
				count := max(1, int(math.Round(float64(em.Rate)*0.15)))
				em.Rate = 0
				em.Burst(count)
			}
		}
		for _, em := range player.Emitters3D() {
			if em != nil && len(em.Bursts) == 0 && em.Rate > 0 {
				count := max(1, int(math.Round(float64(em.Rate)*0.15)))
				em.Rate = 0
				em.Burst(count)
			}
		}
	}
	add(&activeEmitter{
		player:             player,
		effect:             activeEff,
		effectKey:          key,
		effectCount:        emCount,
		has2D:              has2D,
		has3D:              has3D,
		oneShotEffectBurst: stopAfterOneBurst,
		target:             ev.Target,
		attach:             p.Attach,
		offsetX:            cueOff.X,
		offsetY:            cueOff.Y,
		offset3D:           cueOff,
	})
}

var namedColors = map[string]uint32{
	"white":   0xffffff,
	"black":   0x000000,
	"red":     0xef4444,
	"orange":  0xf97316,
	"yellow":  0xeab308,
	"gold":    0xfacc15,
	"green":   0x22c55e,
	"cyan":    0x06b6d4,
	"blue":    0x3b82f6,
	"purple":  0xa855f7,
	"magenta": 0xd946ef,
	"gray":    0x94a3b8,
	"grey":    0x94a3b8,
}

// ParseColor parses a cue flash color string: #rgb, #rrggbb, #rrggbbaa, or a common color name.
func ParseColor(s string) (core.Color, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	if trimmed == "" {
		return 0, false
	}
	if hex, ok := namedColors[trimmed]; ok {
		return core.RGB(hex), true
	}
	if !strings.HasPrefix(trimmed, "#") {
		return 0, false
	}
	raw := trimmed[1:]
	switch len(raw) {
	case 3:
		v, err := strconv.ParseUint(raw, 16, 16)
		if err != nil {
			return 0, false
		}
		r := uint32((v>>8)&0xf) * 17
		g := uint32((v>>4)&0xf) * 17
		b := uint32(v&0xf) * 17
		return core.RGB((r << 16) | (g << 8) | b), true
	case 6:
		v, err := strconv.ParseUint(raw, 16, 32)
		if err != nil {
			return 0, false
		}
		return core.RGB(uint32(v)), true
	case 8:
		v, err := strconv.ParseUint(raw, 16, 32)
		if err != nil {
			return 0, false
		}
		rgb := uint32(v >> 8)
		a := float32(v&0xff) / 255.0
		return core.RGBA(rgb, a), true
	default:
		return 0, false
	}
}

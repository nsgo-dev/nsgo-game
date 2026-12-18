// Package cuefx is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package cuefx runs client-side presentation handlers for pkg/cues: subscribing to ability.Caster and stats.Sheet events, pooling particles.Emitter instances, tracking active looping sounds, camera shakes, target sprite flashes and animation states, and reconciling active cues across rollback without restarting loops.
//
// Keep cuefx out of headless server and simulation packages; dedicated servers import only pkg/cues (or neither) so no particle, sprite or audio code is linked.
package cuefx

import (
	"bytes"
	"cmp"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/cues"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo/core"
)

const defaultMaxPooledEmitters = 64

// ParticleSpec is one emitter configuration and local offset produced by loading a particle emitter (.particles.yaml) or multi-emitter effect (.effect.yaml) file.
type ParticleSpec struct {
	Config  particles.Config
	OffsetX float32
	OffsetY float32
}

// Config configures a client-side cue Runner. Every field is optional.
type Config struct {
	// FS loads particle emitter (.particles.yaml) and particle effect (.effect.yaml) files referenced by cue particles.file entries.
	FS fs.FS
	// Atlas is bound to pooled particle emitters so particles.Emitter.Draw renders their frames.
	Atlas *sprite.Atlas
	// LoadParticles overrides FS loading for particles.file entries when non-nil.
	LoadParticles func(file string) ([]ParticleSpec, error)
	// PlaySound plays a cue's sound and optionally returns a stop callback that Runner calls once when a whileActive cue stops.
	PlaySound func(s cues.Sound, ev cues.Event) (stop func())
	// ResolveAttach maps a target ID and attach point name to 2D world coordinates. Called on spawn and on every Update so active emitters follow moving targets.
	ResolveAttach func(target, attach string) (x, y float32, ok bool)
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
	// MaxPooledEmitters caps idle emitters retained in the pool (default 64 when <= 0).
	MaxPooledEmitters int
}

// PoolStats reports particle emitter pool utilization on a Runner.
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

type activeEmitter struct {
	emitter       *particles.Emitter
	target        string
	attach        string
	offsetX       float32
	offsetY       float32
	elapsed       time.Duration
	stopEmitAfter time.Duration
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

	particleCache map[string][]ParticleSpec

	activeCues      map[activeKey]*activeCueState
	activeKeys      []activeKey
	activeKeysDirty bool
	oneShots        []*activeEmitter
	draining        []*activeEmitter
	pool            []*particles.Emitter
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
		particleCache: make(map[string][]ParticleSpec),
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
		r.releaseEmitter(ae.emitter)
	}
	clear(r.oneShots)
	r.oneShots = r.oneShots[:0]
	for _, ae := range r.draining {
		r.releaseEmitter(ae.emitter)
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
			ae.emitter.Update(dt)
		}
	}

	ow := 0
	for _, ae := range r.oneShots {
		r.syncEmitterPos(ae)
		ae.emitter.Update(dt)
		ae.elapsed = addDurationSat(ae.elapsed, dt)
		if ae.elapsed > ae.stopEmitAfter {
			ae.emitter.Rate = 0
			ae.emitter.Bursts = nil
			if ae.emitter.Count() == 0 {
				r.releaseEmitter(ae.emitter)
				continue
			}
		}
		r.oneShots[ow] = ae
		ow++
	}
	clear(r.oneShots[ow:])
	r.oneShots = r.oneShots[:ow]

	dw := 0
	for _, ae := range r.draining {
		ae.emitter.Update(dt)
		if ae.emitter.Count() == 0 {
			r.releaseEmitter(ae.emitter)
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

// Draw draws every active, one-shot and draining particle emitter onto d in deterministic order.
func (r *Runner) Draw(d *core.Drawing) {
	if r == nil || d == nil {
		return
	}
	r.ForEachEmitter(func(e *particles.Emitter) {
		e.Draw(d)
	})
}

// ForEachEmitter calls fn for every live emitter (active while-active cues in tag/target order, then one-shots, then draining emitters).
func (r *Runner) ForEachEmitter(fn func(*particles.Emitter)) {
	if r == nil || fn == nil {
		return
	}
	for _, k := range r.sortedActiveKeys() {
		st, ok := r.activeCues[k]
		if !ok {
			continue
		}
		for _, ae := range st.emitters {
			fn(ae.emitter)
		}
	}
	for _, ae := range r.oneShots {
		fn(ae.emitter)
	}
	for _, ae := range r.draining {
		fn(ae.emitter)
	}
}

// ShakeOffset returns the combined deterministic 2D camera shake offset at the current time, or (0, 0) when no shake is active.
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

// FlashState reports whether target currently has an active sprite flash, returning its color and linear remaining alpha in (0, 1].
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

// PoolStats returns current particle emitter counts and pool allocation statistics.
func (r *Runner) PoolStats() PoolStats {
	if r == nil {
		return PoolStats{}
	}
	active := 0
	for _, st := range r.activeCues {
		active += len(st.emitters)
	}
	return PoolStats{
		Active:   active,
		OneShots: len(r.oneShots),
		Draining: len(r.draining),
		Pooled:   len(r.pool),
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
	if len(specs) == 0 {
		return
	}
	var baseX, baseY float32
	if r.cfg.ResolveAttach != nil {
		if x, y, ok := r.cfg.ResolveAttach(ev.Target, p.Attach); ok {
			baseX, baseY = x, y
		}
	}
	var cueOffX, cueOffY float32
	if p.Offset != nil {
		if finiteFloat(p.Offset.X) {
			cueOffX = float32(p.Offset.X)
		}
		if finiteFloat(p.Offset.Y) {
			cueOffY = float32(p.Offset.Y)
		}
	}
	oneShot := ev.Kind == cues.EventExecuted
	for _, spec := range specs {
		offX := cueOffX + spec.OffsetX
		offY := cueOffY + spec.OffsetY
		em, stopAfter := r.acquireEmitter(spec.Config, baseX+offX, baseY+offY, oneShot)
		ae := &activeEmitter{
			emitter:       em,
			target:        ev.Target,
			attach:        p.Attach,
			offsetX:       offX,
			offsetY:       offY,
			stopEmitAfter: stopAfter,
		}
		if oneShot {
			r.oneShots = append(r.oneShots, ae)
		} else {
			st := r.ensureActiveState(ev)
			st.emitters = append(st.emitters, ae)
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
	}
	if r.cfg.OnShake != nil {
		r.cfg.OnShake(s, ev)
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
			ae.emitter.Rate = 0
			ae.emitter.Bursts = nil
			if ae.emitter.Count() == 0 {
				r.releaseEmitter(ae.emitter)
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
	if r.cfg.ResolveAttach == nil {
		return
	}
	if x, y, ok := r.cfg.ResolveAttach(ae.target, ae.attach); ok {
		ae.emitter.X = x + ae.offsetX
		ae.emitter.Y = y + ae.offsetY
	}
}

func (r *Runner) acquireEmitter(cfg particles.Config, x, y float32, oneShot bool) (*particles.Emitter, time.Duration) {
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
	if oneShot {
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

func (r *Runner) releaseEmitter(em *particles.Emitter) {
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
	if len(r.pool) < r.maxPooled {
		r.pool = append(r.pool, em)
	}
}

func (r *Runner) loadParticleSpecs(file string) ([]ParticleSpec, error) {
	clean := path.Clean(strings.TrimSpace(file))
	if !fs.ValidPath(clean) || clean == "." {
		return nil, fmt.Errorf("cuefx: invalid particles path %q", file)
	}
	if specs, ok := r.particleCache[clean]; ok {
		return specs, nil
	}
	if r.cfg.LoadParticles != nil {
		specs, err := r.cfg.LoadParticles(clean)
		if err != nil {
			return nil, err
		}
		r.particleCache[clean] = specs
		return specs, nil
	}
	if r.cfg.FS == nil {
		return nil, nil
	}
	specs, err := loadParticleSpecsFS(r.cfg.FS, clean)
	if err != nil {
		return nil, err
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

func loadParticleSpecsFS(fsys fs.FS, name string) ([]ParticleSpec, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("cuefx: read particles %q: %w", name, err)
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ".effect.yaml") || strings.HasSuffix(lower, ".effect.yml") {
		return parseEffectSpecsFS(fsys, name, data)
	}
	cfg, err := particles.UnmarshalConfigYAML(data)
	if err == nil {
		return []ParticleSpec{{Config: cfg}}, nil
	}
	if bytes.Contains(data, []byte("emitters:")) {
		if specs, effErr := parseEffectSpecsFS(fsys, name, data); effErr == nil {
			return specs, nil
		}
	}
	return nil, fmt.Errorf("cuefx: parse particles %q: %w", name, err)
}

func parseEffectSpecsFS(fsys fs.FS, name string, data []byte) ([]ParticleSpec, error) {
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		return nil, fmt.Errorf("cuefx: parse particle effect %q: %w", name, err)
	}
	specs := make([]ParticleSpec, 0, len(eff.Emitters))
	for _, em := range eff.Emitters {
		var cfg particles.Config
		if em.Config != nil {
			cfg = *em.Config
		} else if em.File != "" {
			c, err := particles.LoadConfigFS(fsys, path.Clean(em.File))
			if err != nil {
				return nil, fmt.Errorf("cuefx: load effect emitter %q: %w", em.File, err)
			}
			cfg = c
		}
		specs = append(specs, ParticleSpec{
			Config:  cfg,
			OffsetX: em.OffsetX,
			OffsetY: em.OffsetY,
		})
	}
	return specs, nil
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

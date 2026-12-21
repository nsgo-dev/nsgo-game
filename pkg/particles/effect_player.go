package particles

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo-game/pkg/spatial"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// EffectFiles loads the emitter definitions an Effect's file-backed emitters name.
type EffectFiles struct {
	// Particle2D loads a 2D emitter definition, required when the effect has a file-backed 2D emitter.
	Particle2D func(path string) (Config, error)
	// Particle3D loads a 3D emitter definition, required when the effect has a file-backed 3D emitter.
	Particle3D func(path string) (Emitter3DConfig, error)
	// ReadFile reads an asset by its slash-separated path from the asset root, required when a 3D emitter's points shape names a point cache that Particle3D did not already load ([ResolvePointCaches3D]) or an inline 3D emitter config's vector field or SDF grid names a binary field file ([LoadFieldFiles3D]).
	ReadFile func(path string) ([]byte, error)
	// MeshSurface3D loads the surface of a mesh asset by its project-relative path, required when an inline 3D emitter config has a "mesh" shape that names a meshPath without a surface, as UnmarshalEffectYAML leaves it.
	MeshSurface3D func(path string) (*MeshSurface3D, error)
}

// EffectCull controls distance and off-screen culling of an EffectPlayer.
type EffectCull struct {
	// View is the world-space rectangle a camera shows; a zero width or height disables off-screen culling.
	View core.Bounds
	// Viewer is the point distances are measured from, such as the camera's center.
	Viewer core.Point
	// MaxDistance culls the effect when its bounds lie farther than this many points from Viewer; zero or less disables distance culling.
	MaxDistance float32
}

type effectSlot struct {
	emitter          *Emitter
	file             string
	cfg              Config
	resolved         Config
	bindings         []EffectBinding
	events           EffectEvents
	delay            time.Duration
	duration         time.Duration
	min              quality.Level
	hasMin           bool
	baseX, baseY     float32
	offsetX, offsetY float32
	boundX, boundY   bool
	eventBucket      int64
	eventCount       int
}

type effectSlot3D struct {
	emitter                   *Emitter3D
	cfg                       Emitter3DConfig
	resolved                  Emitter3DConfig
	bindings                  []EffectBinding
	delay                     time.Duration
	duration                  time.Duration
	min                       quality.Level
	hasMin                    bool
	baseX, baseY, baseZ       float32
	offsetX, offsetY, offsetZ float32
	boundX, boundY, boundZ    bool
}

// EffectPlayer plays an Effect in the world: it builds one live emitter per effect emitter, loads file-backed definitions, honours each emitter's delay, duration and minQuality, binds parameters to emitter fields, reports particle events, and culls the effect by distance and visibility.
//
// Call Play once to start it, Update from the game's fixed step and Draw from the canvas callback. SetParam on the Effect it was built from changes a bound field on the player's next Update. The zero value is not usable; use NewEffectPlayer.
type EffectPlayer struct {
	// Tint multiplies the sRGB and alpha channels of everything the player's 2D emitters draw, on top of each emitter's own Tint, as Emitter.Tint does. The zero value and opaque white leave the player untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color

	effect            *Effect
	slots             []*effectSlot
	slots3D           []*effectSlot3D
	quality           quality.Level
	x, y, rotation    float32
	hasTransform3D    bool
	pos3D             math3d.Vec3
	rot3D             math3d.Quat
	scale3D           math3d.Vec3
	elapsed           time.Duration
	cycleElapsed      time.Duration
	stepBefore        time.Duration
	playing           bool
	stopped           bool
	stoppedAt         time.Duration
	finished          bool
	finishedFired     bool
	paused            bool
	speedScale        float64
	speedScaleSet     bool
	suppressCallbacks bool
	playGen           uint64
	appliedRevision   uint64
	onEvent           func(Event)
	onFinished        func()
	pendingEvents     *[]Event
	cull              EffectCull
	zOverride         int
	hasZOverride      bool
	drawOrder         []int
	collider          Collider
	err               error
}

// NewEffectPlayer builds a player for e, loading each file-backed emitter through files. It fails when e is invalid, a file-backed emitter has no loader or its definition fails to load, or the mesh shape of an inline 3D emitter config cannot load its surface through files.MeshSurface3D, and leaves e unchanged. The player reports events only after OnEvent is called, and starts at the High quality level so every emitter plays until SetQuality says otherwise.
func NewEffectPlayer(e *Effect, files EffectFiles) (*EffectPlayer, error) {
	if e == nil {
		return nil, fmt.Errorf("particles: nil effect")
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	p := &EffectPlayer{effect: e, quality: quality.High, appliedRevision: e.Revision()}
	if e.SpeedScale > 0 {
		p.speedScale = e.SpeedScale
		p.speedScaleSet = true
	}
	p.slots = make([]*effectSlot, len(e.Emitters))
	for i := range e.Emitters {
		em := &e.Emitters[i]
		cfg := Config{}
		switch {
		case em.File != "":
			if files.Particle2D == nil {
				return nil, fmt.Errorf("particles: effect emitter %d names %q but no particle 2D loader is set", i, em.File)
			}
			var err error
			cfg, err = files.Particle2D(em.File)
			if err != nil {
				return nil, fmt.Errorf("particles: effect emitter %d: %w", i, err)
			}
		case em.Config != nil:
			cfg = em.Config.clone()
		}
		min, hasMin, err := probeMinQuality(em.MinQuality)
		if err != nil {
			return nil, fmt.Errorf("particles: effect emitter %d: %w", i, err)
		}
		s := &effectSlot{
			emitter:  &Emitter{},
			file:     em.File,
			cfg:      cfg,
			bindings: append([]EffectBinding(nil), em.Bindings...),
			events:   em.Events,
			delay:    em.Delay,
			duration: em.Duration,
			min:      min,
			hasMin:   hasMin,
			baseX:    em.OffsetX,
			baseY:    em.OffsetY,
			offsetX:  em.OffsetX,
			offsetY:  em.OffsetY,
		}
		idx := i
		s.emitter.OnParticleEvent = func(ev ParticleEvent) { p.handleEvent(idx, s, ev) }
		p.slots[i] = s
	}
	p.slots3D = make([]*effectSlot3D, len(e.Emitters3D))
	for i := range e.Emitters3D {
		em := &e.Emitters3D[i]
		cfg := Emitter3DConfig{}
		switch {
		case em.File != "":
			if files.Particle3D == nil {
				return nil, fmt.Errorf("particles: effect 3D emitter %d names %q but no particle 3D loader is set", i, em.File)
			}
			var err error
			cfg, err = files.Particle3D(em.File)
			if err != nil {
				return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
			}
		case em.Config != nil:
			cfg = em.Config.clone()
			if err := resolveMeshShapes3D(&cfg, files.MeshSurface3D, loaderr.Path("emitters3d", i, "config")); err != nil {
				return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
			}
			if hasFieldFiles3D(cfg) {
				if files.ReadFile == nil {
					return nil, fmt.Errorf("particles: effect 3D emitter %d names a binary field file but no ReadFile is set", i)
				}
				if err := loadFieldFilesRead3D(files.ReadFile, &cfg, loaderr.Path("emitters3d", i, "config")); err != nil {
					return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
				}
			}
		}
		if err := ResolvePointCaches3D(&cfg, files.ReadFile); err != nil {
			return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
		}
		min, hasMin, err := probeMinQuality(em.MinQuality)
		if err != nil {
			return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
		}
		p.slots3D[i] = &effectSlot3D{
			emitter:  &Emitter3D{},
			cfg:      cfg,
			bindings: append([]EffectBinding(nil), em.Bindings...),
			delay:    em.Delay,
			duration: em.Duration,
			min:      min,
			hasMin:   hasMin,
			baseX:    em.OffsetX,
			baseY:    em.OffsetY,
			baseZ:    em.OffsetZ,
			offsetX:  em.OffsetX,
			offsetY:  em.OffsetY,
			offsetZ:  em.OffsetZ,
		}
	}
	p.applyParams(true)
	return p, nil
}

func probeMinQuality(name string) (quality.Level, bool, error) {
	if name == "" {
		return 0, false, nil
	}
	l, err := quality.ParseLevel(name)
	if err != nil {
		return 0, false, err
	}
	return l, true, nil
}

// Play starts or restarts the effect at (x, y), re-seeding every emitter so the same seed replays identically. If the effect sets Prewarm > 0, Play simulates that duration in DefaultPrewarmStep increments with callbacks suppressed before returning.
func (p *EffectPlayer) Play(x, y float32) {
	p.startPlay(x, y, true)
}

func (p *EffectPlayer) startPlay(x, y float32, applyPrewarm bool) {
	if p == nil {
		return
	}
	if !finite32(x) {
		x = 0
	}
	if !finite32(y) {
		y = 0
	}
	p.x, p.y = x, y
	p.elapsed = 0
	p.cycleElapsed = 0
	p.stepBefore = 0
	p.playing = true
	p.stopped = false
	p.stoppedAt = 0
	p.finished = false
	p.finishedFired = false
	p.playGen++
	for _, s := range p.slots {
		s.emitter.Reset()
		s.eventBucket = 0
		s.eventCount = 0
	}
	for _, s := range p.slots3D {
		s.emitter.Reset()
	}
	p.applyParams(true)
	if applyPrewarm {
		if p.effect.Prewarm > 0 {
			p.simulateSilent(p.effect.Prewarm, DefaultPrewarmStep)
		} else if p.effect.Delay == 0 {
			for _, s := range p.slots {
				if p.allows(s.min, s.hasMin) && s.delay == 0 && s.resolved.Prewarm > 0 {
					s.emitter.simulateSilent(s.resolved.Prewarm, DefaultPrewarmStep)
				}
			}
			for _, s := range p.slots3D {
				if p.allows(s.min, s.hasMin) && s.delay == 0 && s.resolved.Prewarm > 0 {
					s.emitter.simulateSilent(s.resolved.Prewarm, DefaultPrewarmStep)
				}
			}
		}
	}
}

// Stop stops all emission. Emitters with no duration stop at the player's current time, and live particles age out through their lifetimes.
func (p *EffectPlayer) Stop() {
	if p == nil {
		return
	}
	if p.playing && !p.stopped {
		p.stopped = true
		p.stoppedAt = p.elapsed
	}
}

// Clear removes all live particles, sub-emitter particles, and trails from every 2D and 3D emitter in the player.
func (p *EffectPlayer) Clear() {
	if p == nil {
		return
	}
	for _, s := range p.slots {
		s.emitter.Clear()
	}
	for _, s := range p.slots3D {
		s.emitter.Clear()
	}
}

// StopAndClear stops emission and immediately clears all live 2D, 3D, sub-emitter, and trail state in the same frame.
func (p *EffectPlayer) StopAndClear() {
	if p == nil {
		return
	}
	p.stopped = true
	p.stoppedAt = p.elapsed
	p.playing = false
	p.finished = true
	p.finishedFired = true
	p.Clear()
}

// OnFinished sets the callback invoked once per Play from Update after the step that makes Finished() true. Passing nil clears the callback.
func (p *EffectPlayer) OnFinished(fn func()) {
	if p == nil {
		return
	}
	p.onFinished = fn
}

// SetPaused pauses or resumes simulation for the player. While paused, Update freezes particle positions and Elapsed.
func (p *EffectPlayer) SetPaused(paused bool) {
	if p == nil {
		return
	}
	p.paused = paused
}

// Paused reports whether the player is currently paused.
func (p *EffectPlayer) Paused() bool {
	return p != nil && p.paused
}

// SetSpeedScale scales the dt passed to Update. Values <= 0 or non-finite clamp to 0, freezing simulation time.
func (p *EffectPlayer) SetSpeedScale(scale float64) {
	if p == nil {
		return
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 {
		scale = 0
	}
	p.speedScale = scale
	p.speedScaleSet = true
}

// SpeedScale returns the player's current simulation speed scale (1 by default, or Effect.SpeedScale when configured).
func (p *EffectPlayer) SpeedScale() float64 {
	if p == nil || !p.speedScaleSet {
		return 1
	}
	return p.speedScale
}

// Seek resets the player to the start of the effect at its current transform and replays fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0) up to t, with OnEvent and OnFinished suppressed.
func (p *EffectPlayer) Seek(t, step time.Duration) {
	if p == nil || t < 0 {
		return
	}
	p.startPlay(p.x, p.y, false)
	if t > 0 {
		p.simulateSilent(t, step)
	}
}

// Simulate advances the player from its current state by d in fixed steps of size step (defaulting to DefaultPrewarmStep when step <= 0), with OnEvent and OnFinished suppressed.
func (p *EffectPlayer) Simulate(d, step time.Duration) {
	if p == nil || d <= 0 {
		return
	}
	p.simulateSilent(d, step)
}

func (p *EffectPlayer) simulateSilent(d, step time.Duration) {
	if d <= 0 {
		return
	}
	if step <= 0 {
		step = DefaultPrewarmStep
	}
	prevPaused := p.paused
	prevSuppress := p.suppressCallbacks
	prevScale := p.speedScale
	prevScaleSet := p.speedScaleSet
	p.paused = false
	p.suppressCallbacks = true
	p.speedScale = 1
	p.speedScaleSet = true
	defer func() {
		p.paused = prevPaused
		p.suppressCallbacks = prevSuppress
		p.speedScale = prevScale
		p.speedScaleSet = prevScaleSet
	}()
	for rem := d; rem > 0; {
		dt := step
		if rem < dt {
			dt = rem
		}
		p.Update(dt)
		rem -= dt
	}
}

// SetWorldGravity2D sets the external 2D world gravity acceleration (for example from game.yaml physics.gravity2D) on every 2D emitter in the effect.
func (p *EffectPlayer) SetWorldGravity2D(x, y float32) {
	if p == nil {
		return
	}
	for _, s := range p.slots {
		if s != nil && s.emitter != nil {
			s.emitter.WorldGravityX = x
			s.emitter.WorldGravityY = y
		}
	}
}

// SetWorldGravity3D sets the external 3D world gravity acceleration (for example from game.yaml physics.gravity3D) on every 3D emitter in the effect.
func (p *EffectPlayer) SetWorldGravity3D(g math3d.Vec3) {
	if p == nil {
		return
	}
	for _, s := range p.slots3D {
		if s != nil && s.emitter != nil {
			s.emitter.SetWorldGravity(g)
		}
	}
}

// SetTransform moves and rotates the effect, applying the emitter offsets rotated around the effect origin. Scenes call it when their object moves. Non-finite coordinates or rotations are ignored.
func (p *EffectPlayer) SetTransform(x, y, rotation float32) {
	if p == nil || !finite32(x) || !finite32(y) || !finite32(rotation) {
		return
	}
	p.x, p.y, p.rotation = x, y, rotation
	p.placeEmitters()
}

// SetTransform3D moves, rotates and scales the effect's 3D emitters in world space, scaling and rotating each slot's
// local position and offset around pos and composing rot with the slot's own rotation. Non-finite values are ignored.
func (p *EffectPlayer) SetTransform3D(pos math3d.Vec3, rot math3d.Quat, scale math3d.Vec3) {
	if p == nil || !pos.IsFinite() || !scale.IsFinite() ||
		!finite32(rot.X) || !finite32(rot.Y) || !finite32(rot.Z) || !finite32(rot.W) {
		return
	}
	if rot == (math3d.Quat{}) {
		rot = math3d.QuatIdentity()
	} else {
		rot = rot.Norm()
		if rot == (math3d.Quat{}) {
			rot = math3d.QuatIdentity()
		}
	}
	p.hasTransform3D = true
	p.pos3D = pos
	p.rot3D = rot
	p.scale3D = scale
	p.placeEmitters()
}

// SetQuality sets the quality level the player compares each emitter's minQuality against. The default is High, so every emitter plays. An emitter below the level stops emitting from the next step and keeps its live particles.
func (p *EffectPlayer) SetQuality(level quality.Level) {
	if p == nil {
		return
	}
	p.quality = level
}

// SetZ overrides the Z draw order of every 2D emitter, as a scene object's z does.
func (p *EffectPlayer) SetZ(z int) {
	if p == nil {
		return
	}
	p.zOverride, p.hasZOverride = z, true
	for _, s := range p.slots {
		s.emitter.Z = z
	}
}

// ClearZ drops a SetZ override, returning each emitter to its config's z.
func (p *EffectPlayer) ClearZ() {
	if p == nil {
		return
	}
	p.hasZOverride = false
	for _, s := range p.slots {
		s.emitter.Z = s.resolved.Z
	}
}

// SetCollider attaches a runtime 2D collider to every 2D emitter in the effect,
// combining it with any file-authored colliders on each emitter. Passing nil
// restores each emitter's file-authored colliders only.
func (p *EffectPlayer) SetCollider(c Collider) {
	if p == nil {
		return
	}
	p.collider = c
	for _, s := range p.slots {
		s.emitter.Collision.Collider = combineColliders(s.resolved.Collision.Collider, p.collider)
	}
}

// ReloadFile applies cfg, a fresh definition of the 2D emitter file path, to every emitter of the effect that names path, without clearing their live particles, and reapplies the effect's parameter bindings on top of it. It reports whether any emitter names path.
func (p *EffectPlayer) ReloadFile(path string, cfg Config) bool {
	if p == nil || path == "" {
		return false
	}
	found := false
	for _, s := range p.slots {
		if s.file == path {
			s.cfg = cfg.clone()
			found = true
		}
	}
	if found {
		p.applyParams(true)
	}
	return found
}

// Quality returns the level the player compares minQuality against.
func (p *EffectPlayer) Quality() quality.Level {
	if p == nil {
		return quality.High
	}
	return p.quality
}

// SetCull sets the distance and off-screen culling the player applies before stepping and drawing.
func (p *EffectPlayer) SetCull(c EffectCull) {
	if p == nil {
		return
	}
	p.cull = c
}

// OnEvent sets the callback that receives the death and collision events the effect's emitters opt in to. Passing nil stops reporting.
func (p *EffectPlayer) OnEvent(fn func(Event)) {
	if p == nil {
		return
	}
	p.onEvent = fn
}

// SetAtlas sets the atlas every 2D emitter resolves its frame names from. It refuses an atlas missing any emitter's (or sub-emitter's) frame names without modifying the player. Passing nil clears the atlas and resolved frames.
func (p *EffectPlayer) SetAtlas(a *sprite.Atlas) error {
	if p == nil {
		return fmt.Errorf("particles: nil effect player")
	}
	if a != nil {
		for i, s := range p.slots {
			if err := validateAtlasFramesForConfig(a, s.resolved, i); err != nil {
				return err
			}
		}
	}
	for _, s := range p.slots {
		applyAtlasToEmitter(s.emitter, a, s.resolved)
	}
	return nil
}

func validateAtlasFramesForConfig(a *sprite.Atlas, cfg Config, slotIndex int) error {
	for _, name := range cfg.FrameNames {
		if _, ok := a.Frames[name]; !ok {
			return fmt.Errorf("particles: effect emitter %d: atlas has no frame %q", slotIndex, name)
		}
	}
	for _, name := range cfg.Flipbook.FrameNames {
		if _, ok := a.Frames[name]; !ok {
			return fmt.Errorf("particles: effect emitter %d: atlas has no flipbook frame %q", slotIndex, name)
		}
	}
	for _, sub := range cfg.SubEmitters {
		if err := validateAtlasFramesForConfig(a, sub.Config, slotIndex); err != nil {
			return err
		}
	}
	return nil
}

func applyAtlasToEmitter(em *Emitter, a *sprite.Atlas, cfg Config) {
	em.Atlas = a
	if a == nil {
		em.Frames = nil
		em.Flipbook.Frames = nil
	} else {
		if len(cfg.FrameNames) > 0 {
			em.Frames = resolveAtlasFrames(a, cfg.FrameNames)
		}
		if len(cfg.Flipbook.FrameNames) > 0 {
			em.Flipbook.Frames = resolveAtlasFrames(a, cfg.Flipbook.FrameNames)
		}
	}
	for i, ch := range em.children {
		if ch != nil && i < len(cfg.SubEmitters) {
			applyAtlasToEmitter(ch, a, cfg.SubEmitters[i].Config)
		}
	}
}

// Emitters returns the player's live 2D emitters in effect order, for attaching colliders or reading particle counts.
func (p *EffectPlayer) Emitters() []*Emitter {
	if p == nil {
		return nil
	}
	out := make([]*Emitter, len(p.slots))
	for i, s := range p.slots {
		out[i] = s.emitter
	}
	return out
}

// Emitters3D returns the player's live 3D emitters in effect order, for packing and drawing instances.
func (p *EffectPlayer) Emitters3D() []*Emitter3D {
	if p == nil {
		return nil
	}
	out := make([]*Emitter3D, len(p.slots3D))
	for i, s := range p.slots3D {
		out[i] = s.emitter
	}
	return out
}

// Elapsed returns how long the current play has run.
func (p *EffectPlayer) Elapsed() time.Duration {
	if p == nil {
		return 0
	}
	return p.elapsed
}

// Playing reports whether the effect is currently playing (started, not stopped, and not yet finished).
func (p *EffectPlayer) Playing() bool {
	return p != nil && p.playing && !p.stopped
}

// Finished reports whether the current play has completed: every emitter window has ended (or Stop was called) and no 2D or 3D particle, sub-emitter child, or trail remains alive.
func (p *EffectPlayer) Finished() bool {
	return p != nil && p.finished
}

// Emitting reports whether the effect is playing, not stopped, and at least one allowed emitter still has an open emission window.
func (p *EffectPlayer) Emitting() bool {
	return p != nil && p.playing && !p.stopped && !p.allWindowsEnded()
}

// Err returns the last parameter-resolution error, or nil. A player reports one only when a param was removed or retyped after load, or when a scaled binding value overflows.
func (p *EffectPlayer) Err() error {
	if p == nil {
		return nil
	}
	return p.err
}

// TotalCount returns the live particles across every 2D and 3D emitter and their sub-emitters.
func (p *EffectPlayer) TotalCount() int {
	if p == nil {
		return 0
	}
	total := 0
	for _, s := range p.slots {
		total += s.emitter.TotalCount()
	}
	for _, s := range p.slots3D {
		total += s.emitter.TotalCount()
	}
	return total
}

// Culled reports whether the effect is currently culled by SetCull, so Update and Draw skip it.
func (p *EffectPlayer) Culled() bool {
	if p == nil {
		return false
	}
	c := p.cull
	view := c.View
	hasView := finiteBounds(view) && view.Size.Width > 0 && view.Size.Height > 0
	hasDist := finite32(c.MaxDistance) && c.MaxDistance > 0 && finitePoint(c.Viewer)
	if !hasView && !hasDist {
		return false
	}
	b := p.effectBounds()
	if hasView && !spatial.Intersects(view, b) {
		return true
	}
	if hasDist {
		if boundsDistance(b, c.Viewer) > float64(c.MaxDistance) {
			return true
		}
	}
	return false
}

func finitePoint(pt core.Point) bool {
	return finite32(float32(pt.X)) && finite32(float32(pt.Y))
}

func finiteBounds(b core.Bounds) bool {
	return finitePoint(b.Origin) && finite32(float32(b.Size.Width)) && finite32(float32(b.Size.Height))
}

// effectBounds returns the world-space XY bounds of what the effect draws: its emitters' origins, every live 2D particle padded by its drawn extent (size, velocity stretch, frame offset and any rotation) and every point of its 2D trails padded by the trail's half width, including sub-emitters, and every live 3D particle padded by its size and stretched length.
func (p *EffectPlayer) effectBounds() core.Bounds {
	var minX, minY, maxX, maxY float32
	set := false
	add := func(x0, y0, x1, y1 float32) {
		if !finite32(x0) || !finite32(y0) || !finite32(x1) || !finite32(y1) {
			return
		}
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		if !set {
			minX, minY, maxX, maxY = x0, y0, x1, y1
			set = true
			return
		}
		minX, minY = min(minX, x0), min(minY, y0)
		maxX, maxY = max(maxX, x1), max(maxY, y1)
	}
	var addEmitter func(em *Emitter, includeOrigin bool)
	addEmitter = func(em *Emitter, includeOrigin bool) {
		if includeOrigin {
			add(em.X-1, em.Y-1, em.X+1, em.Y+1)
		}
		for _, pt := range em.Particles() {
			px, py := em.ParticleWorldPos(pt)
			r := particleDrawRadius(pt)
			add(px-r, py-r, px+r, py+r)
		}
		for _, tr := range em.particleTrails {
			addTrailBounds(em, tr, add)
		}
		for _, tr := range em.fadingTrails {
			addTrailBounds(em, tr, add)
		}
		for _, ch := range em.children {
			if ch != nil {
				addEmitter(ch, false)
			}
		}
	}
	var addEmitter3D func(em *Emitter3D, includeOrigin bool)
	addEmitter3D = func(em *Emitter3D, includeOrigin bool) {
		if includeOrigin {
			pos := em.Position
			add(pos.X-1, pos.Y-1, pos.X+1, pos.Y+1)
		}
		n := min(em.count, len(em.pos), len(em.size), len(em.vel))
		if n > 0 {
			stretch := float32(0)
			if em.Billboard == BillboardStretched {
				stretch = em.StretchFactor
				if stretch <= 0 || isBadFloat(stretch) {
					stretch = defaultStretchFactor
				}
			}
			rotM, hasRot := quatRotationMatrix(em.Rotation)
			for i := range n {
				pos := em.particleWorldPosAt(i, rotM, hasRot)
				r := float32(math.Abs(float64(em.size[i])))
				if stretch > 0 {
					r += em.vel[i].Len() * stretch
				}
				r = max(r, 1)
				add(pos.X-r, pos.Y-r, pos.X+r, pos.Y+r)
			}
		}
		for _, ch := range em.children {
			if ch != nil {
				addEmitter3D(ch, false)
			}
		}
	}
	for _, s := range p.slots {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		addEmitter(s.emitter, true)
	}
	for _, s := range p.slots3D {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		addEmitter3D(s.emitter, true)
	}
	if !set {
		add(p.x-1, p.y-1, p.x+1, p.y+1)
	}
	if !set {
		return core.Bounds{}
	}
	return core.Bounds{Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)}, Size: core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)}}
}

// particleDrawRadius returns the distance from a 2D particle's position to the farthest corner of the quad Emitter.Draw gives it, so a box of that half-size holds the quad at any rotation. A particle without a drawable frame counts as one point.
func particleDrawRadius(pt Particle) float32 {
	f := pt.Frame
	if !(f.W > 0) || !(f.H > 0) {
		return 1
	}
	stretch := pt.Stretch
	if stretch == 0 {
		stretch = 1
	}
	fw, fh := f.Width, f.Height
	if fw == 0 {
		fw = f.W
	}
	if fh == 0 {
		fh = f.H
	}
	x0 := f.OffsetX - fw*0.5
	y0 := f.OffsetY - fh*0.5
	rx := float64(max(abs32(x0), abs32(x0+f.W)) * abs32(pt.Size*stretch))
	ry := float64(max(abs32(y0), abs32(y0+f.H)) * abs32(pt.Size))
	r := float32(math.Hypot(rx, ry))
	if !finite32(r) {
		return 1
	}
	return max(r, 1)
}

// addTrailBounds adds every point of tr, in world space, padded by the trail's widest half width.
func addTrailBounds(em *Emitter, tr *Trail, add func(x0, y0, x1, y1 float32)) {
	if tr == nil || len(tr.points) == 0 {
		return
	}
	widest := float32(1)
	for _, st := range tr.cfg.WidthCurve {
		widest = max(widest, abs32(st.Value))
	}
	half := max(tr.cfg.baseWidth()*widest*0.5, 1)
	local := em.Space == SpaceLocal
	ax, ay := em.X, em.Y
	if tr.anchored {
		ax, ay = tr.anchorX, tr.anchorY
	}
	sin, cos := math.Sincos(float64(em.Rotation))
	for _, pt := range tr.points {
		x, y := pt.X, pt.Y
		if local {
			x, y = ax+float32(cos)*pt.X-float32(sin)*pt.Y, ay+float32(sin)*pt.X+float32(cos)*pt.Y
		}
		add(x-half, y-half, x+half, y+half)
	}
}

func abs32(v float32) float32 {
	return float32(math.Abs(float64(v)))
}

func boundsDistance(b core.Bounds, viewer core.Point) float64 {
	dx := float64(0)
	if vx := float64(viewer.X); vx < float64(b.Origin.X) {
		dx = float64(b.Origin.X) - vx
	} else if vx > float64(b.Origin.X+b.Size.Width) {
		dx = vx - float64(b.Origin.X+b.Size.Width)
	}
	dy := float64(0)
	if vy := float64(viewer.Y); vy < float64(b.Origin.Y) {
		dy = float64(b.Origin.Y) - vy
	} else if vy > float64(b.Origin.Y+b.Size.Height) {
		dy = vy - float64(b.Origin.Y+b.Size.Height)
	}
	return math.Hypot(dx, dy)
}

func (p *EffectPlayer) allows(minLevel quality.Level, has bool) bool {
	return !has || p.quality >= minLevel
}

// Update advances the effect by dt, starting and stopping each emitter at its delay and duration, looping when configured, and applying any parameter change since the last step. A paused or culled effect does not step, so it resumes where it stopped.
func (p *EffectPlayer) Update(dt time.Duration) {
	if p == nil || dt <= 0 || !p.playing || p.paused {
		return
	}
	p.applyParams(false)
	if !p.suppressCallbacks && p.Culled() {
		return
	}
	if scale := p.SpeedScale(); scale == 0 {
		return
	} else if scale != 1 {
		dt = scaleDuration(dt, scale)
		if dt <= 0 {
			return
		}
	}

	gen := p.playGen
	var eventBuf [16]Event
	events := eventBuf[:0]
	prevPending := p.pendingEvents
	prevStepBefore := p.stepBefore
	if !p.suppressCallbacks {
		p.pendingEvents = &events
	}

	loopDur := p.loopDuration()
	if loopDur > 0 && !p.stopped {
		rem := dt
		if p.elapsed < p.effect.Delay {
			wait := min(rem, p.effect.Delay-p.elapsed)
			p.elapsed = addDurationClamped(p.elapsed, wait)
			rem -= wait
		}
		for rem > 0 {
			if p.cycleElapsed >= loopDur {
				p.restartCycle()
			}
			chunk := min(rem, loopDur-p.cycleElapsed)
			cBefore := p.cycleElapsed
			cAfter := cBefore + chunk
			p.stepBefore = p.elapsed
			for _, s := range p.slots {
				if !p.allows(s.min, s.hasMin) {
					continue
				}
				p.stepSlotWindow(s, cBefore, cAfter, p.slotWindowEnd(s.delay, s.duration, loopDur))
			}
			for _, s := range p.slots3D {
				if !p.allows(s.min, s.hasMin) {
					continue
				}
				p.stepSlot3DWindow(s, cBefore, cAfter, p.slotWindowEnd(s.delay, s.duration, loopDur))
			}
			p.cycleElapsed = cAfter
			p.elapsed = addDurationClamped(p.elapsed, chunk)
			rem -= chunk
		}
	} else {
		before := p.elapsed
		after := addDurationClamped(before, dt)
		p.stepBefore = before
		if p.stopped {
			for _, s := range p.slots {
				if !p.allows(s.min, s.hasMin) {
					continue
				}
				s.emitter.Advance(dt)
			}
			for _, s := range p.slots3D {
				if !p.allows(s.min, s.hasMin) {
					continue
				}
				s.emitter.Advance(dt)
			}
		} else {
			tlBefore := max(time.Duration(0), before-p.effect.Delay)
			tlAfter := max(time.Duration(0), after-p.effect.Delay)
			if tlAfter > tlBefore {
				capDur := p.effect.Duration
				for _, s := range p.slots {
					if !p.allows(s.min, s.hasMin) {
						continue
					}
					p.stepSlotWindow(s, tlBefore, tlAfter, p.slotWindowEnd(s.delay, s.duration, capDur))
				}
				for _, s := range p.slots3D {
					if !p.allows(s.min, s.hasMin) {
						continue
					}
					p.stepSlot3DWindow(s, tlBefore, tlAfter, p.slotWindowEnd(s.delay, s.duration, capDur))
				}
			}
		}
		p.elapsed = after
	}

	p.pendingEvents = prevPending
	p.stepBefore = prevStepBefore

	if !p.suppressCallbacks {
		for _, ev := range events {
			if p.playGen != gen || p.onEvent == nil {
				break
			}
			p.onEvent(ev)
		}
	}

	if p.playing && p.allWindowsEnded() && !p.hasLiveState() {
		p.playing = false
		p.finished = true
		if !p.finishedFired && !p.suppressCallbacks {
			p.finishedFired = true
			if p.onFinished != nil && p.playGen == gen {
				p.onFinished()
			}
		}
	}
}

func addDurationClamped(a, b time.Duration) time.Duration {
	if math.MaxInt64-a < b {
		return math.MaxInt64
	}
	return a + b
}

func (p *EffectPlayer) loopDuration() time.Duration {
	if !p.effect.Loop {
		return 0
	}
	if p.effect.Duration > 0 {
		return p.effect.Duration
	}
	var longest time.Duration
	for _, s := range p.slots {
		if s.duration > 0 {
			if end := addDurationClamped(s.delay, s.duration); end > longest {
				longest = end
			}
		}
	}
	for _, s := range p.slots3D {
		if s.duration > 0 {
			if end := addDurationClamped(s.delay, s.duration); end > longest {
				longest = end
			}
		}
	}
	return longest
}

func (p *EffectPlayer) restartCycle() {
	p.cycleElapsed = 0
	for _, s := range p.slots {
		s.emitter.restartCycle()
	}
	for _, s := range p.slots3D {
		s.emitter.restartCycle()
	}
}

func (p *EffectPlayer) slotWindowEnd(delay, duration, capDur time.Duration) time.Duration {
	end := time.Duration(math.MaxInt64)
	if duration > 0 {
		end = addDurationClamped(delay, duration)
	}
	if capDur > 0 && capDur < end {
		end = capDur
	}
	return end
}

func (p *EffectPlayer) allWindowsEnded() bool {
	if p.stopped {
		return true
	}
	if p.effect.Loop && p.loopDuration() > 0 {
		return false
	}
	if p.elapsed < p.effect.Delay {
		return false
	}
	tlElapsed := p.elapsed - p.effect.Delay
	capDur := p.effect.Duration
	for _, s := range p.slots {
		end := p.slotWindowEnd(s.delay, s.duration, capDur)
		if end == math.MaxInt64 || tlElapsed < end {
			return false
		}
	}
	for _, s := range p.slots3D {
		end := p.slotWindowEnd(s.delay, s.duration, capDur)
		if end == math.MaxInt64 || tlElapsed < end {
			return false
		}
	}
	return true
}

func (p *EffectPlayer) hasLiveState() bool {
	for _, s := range p.slots {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		if s.emitter.Active() {
			return true
		}
	}
	for _, s := range p.slots3D {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		if s.emitter.Active() {
			return true
		}
	}
	return false
}

func (p *EffectPlayer) stepSlotWindow(s *effectSlot, before, after, end time.Duration) {
	if after <= s.delay {
		if s.emitter.Active() {
			s.emitter.Advance(after - before)
		}
		return
	}
	if before < s.delay && s.emitter.Active() {
		s.emitter.Advance(s.delay - before)
	}
	emStart := max(before, s.delay)
	emEnd := min(after, end)
	if emEnd > emStart {
		s.emitter.Update(emEnd - emStart)
	}
	ageFrom := max(before, s.delay)
	if emEnd > ageFrom {
		ageFrom = emEnd
	}
	if after > ageFrom {
		s.emitter.Advance(after - ageFrom)
	}
}

func (p *EffectPlayer) stepSlot3DWindow(s *effectSlot3D, before, after, end time.Duration) {
	if after <= s.delay {
		if s.emitter.Active() {
			s.emitter.Advance(after - before)
		}
		return
	}
	if before < s.delay && s.emitter.Active() {
		s.emitter.Advance(s.delay - before)
	}
	emStart := max(before, s.delay)
	emEnd := min(after, end)
	if emEnd > emStart {
		s.emitter.Update(emEnd - emStart)
	}
	ageFrom := max(before, s.delay)
	if emEnd > ageFrom {
		ageFrom = emEnd
	}
	if after > ageFrom {
		s.emitter.Advance(after - ageFrom)
	}
}

// applyParams resolves bound fields from the effect's current parameter values and reloads the emitters when the values changed.
func (p *EffectPlayer) applyParams(force bool) {
	rev := p.effect.Revision()
	if !force && rev == p.appliedRevision {
		return
	}
	p.appliedRevision = rev
	p.err = nil
	params := p.effect.Params
	for _, s := range p.slots {
		cfg := s.cfg.clone()
		ox, oy := s.baseX, s.baseY
		for _, b := range s.bindings {
			param, ok := params[b.Param]
			if !ok {
				p.err = fmt.Errorf("particles: unknown param %q", b.Param)
				continue
			}
			switch b.Field {
			case "offsetX":
				v, err := scaleFloat32Param(b, param)
				if err != nil {
					p.err = err
					continue
				}
				ox = float32(v)
				s.boundX = true
				continue
			case "offsetY":
				v, err := scaleFloat32Param(b, param)
				if err != nil {
					p.err = err
					continue
				}
				oy = float32(v)
				s.boundY = true
				continue
			}
			if err := applyBindingValue(&cfg, b, param); err != nil {
				p.err = err
			}
		}
		s.offsetX, s.offsetY = ox, oy
		s.resolved = cfg
		s.emitter.ReloadConfig(cfg)
		if p.collider != nil {
			s.emitter.Collision.Collider = combineColliders(s.resolved.Collision.Collider, p.collider)
		}
	}
	for _, s := range p.slots3D {
		cfg := s.cfg.clone()
		ox, oy, oz := s.baseX, s.baseY, s.baseZ
		for _, b := range s.bindings {
			param, ok := params[b.Param]
			if !ok {
				p.err = fmt.Errorf("particles: unknown param %q", b.Param)
				continue
			}
			switch b.Field {
			case "offsetX":
				v, err := scaleFloat32Param(b, param)
				if err != nil {
					p.err = err
					continue
				}
				ox = float32(v)
				s.boundX = true
				continue
			case "offsetY":
				v, err := scaleFloat32Param(b, param)
				if err != nil {
					p.err = err
					continue
				}
				oy = float32(v)
				s.boundY = true
				continue
			case "offsetZ":
				v, err := scaleFloat32Param(b, param)
				if err != nil {
					p.err = err
					continue
				}
				oz = float32(v)
				s.boundZ = true
				continue
			}
			if err := applyBindingValue3D(&cfg, b, param); err != nil {
				p.err = err
			}
		}
		s.offsetX, s.offsetY, s.offsetZ = ox, oy, oz
		s.resolved = cfg
		// Effects simulate on the CPU, so a "gpu" definition runs at its fallback cap.
		s.emitter.ReloadConfig(CPUConfig3D(cfg))
	}
	p.placeEmitters()
}

// placeEmitters writes the effect's transform and each emitter's offsets onto its live emitter. A 3D emitter's config position and offsets turn about Z with the effect's rotation, as 2D offsets do, and the turn composes into its orientation.
func (p *EffectPlayer) placeEmitters() {
	sin, cos := math.Sincos(float64(p.rotation))
	var turn math3d.Quat
	if p.rotation != 0 {
		turn = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, p.rotation)
	}
	for _, s := range p.slots {
		if p.hasZOverride {
			s.emitter.Z = p.zOverride
		} else {
			s.emitter.Z = s.resolved.Z
		}
		ox := s.resolved.X + s.offsetX
		oy := s.resolved.Y + s.offsetY
		s.emitter.X = p.x + float32(cos)*ox - float32(sin)*oy
		s.emitter.Y = p.y + float32(sin)*ox + float32(cos)*oy
		s.emitter.Rotation = p.rotation + s.resolved.Rotation
	}
	for _, s := range p.slots3D {
		if p.hasTransform3D {
			local := math3d.Vec3{
				X: (s.resolved.Position.X + s.offsetX) * p.scale3D.X,
				Y: (s.resolved.Position.Y + s.offsetY) * p.scale3D.Y,
				Z: (s.resolved.Position.Z + s.offsetZ) * p.scale3D.Z,
			}
			s.emitter.Position = p.pos3D.Add(p.rot3D.RotateVec3(local))
			slotRot := s.resolved.Rotation
			if slotRot == (math3d.Quat{}) {
				slotRot = math3d.QuatIdentity()
			}
			s.emitter.Rotation = p.rot3D.Mul(slotRot)
			continue
		}
		ox := s.resolved.Position.X + s.offsetX
		oy := s.resolved.Position.Y + s.offsetY
		s.emitter.Position = math3d.Vec3{
			X: p.x + float32(cos)*ox - float32(sin)*oy,
			Y: p.y + float32(sin)*ox + float32(cos)*oy,
			Z: s.resolved.Position.Z + s.offsetZ,
		}
		if p.rotation == 0 {
			s.emitter.Rotation = s.resolved.Rotation
			continue
		}
		base := s.resolved.Rotation
		if base == (math3d.Quat{}) {
			base = math3d.QuatIdentity()
		}
		s.emitter.Rotation = turn.Mul(base)
	}
}

// SlotCount returns the number of 2D emitter slots in the effect.
func (p *EffectPlayer) SlotCount() int {
	if p == nil {
		return 0
	}
	return len(p.slots)
}

// SlotZ returns the current Z order of 2D emitter slot index (or 0 if out of range).
func (p *EffectPlayer) SlotZ(index int) int {
	if p == nil || index < 0 || index >= len(p.slots) {
		return 0
	}
	return p.slots[index].emitter.Z
}

// DrawSlot draws a single 2D emitter slot by index if it has started and is allowed at the current quality level, tinted by Tint.
// Scenes use DrawSlot so each emitter slot can sort and interleave with sprites at object Z + slot Z.
func (p *EffectPlayer) DrawSlot(index int, d *core.Drawing) {
	if p == nil || d == nil || !p.playing || p.Culled() || p.elapsed < p.effect.Delay {
		return
	}
	if index < 0 || index >= len(p.slots) {
		return
	}
	tinted, visible := p.drawTint()
	if !visible {
		return
	}
	p.drawSlot(p.slots[index], d, tinted)
}

// Draw draws every 2D emitter that has started and is allowed at the current quality level, tinted by Tint, in stable ascending Z order (file order for equal Z).
func (p *EffectPlayer) Draw(d *core.Drawing) {
	if p == nil || d == nil || !p.playing || p.Culled() || p.elapsed < p.effect.Delay {
		return
	}
	n := len(p.slots)
	if n == 0 {
		return
	}
	tinted, visible := p.drawTint()
	if !visible {
		return
	}
	sorted := true
	for i := 1; i < n; i++ {
		if p.slots[i].emitter.Z < p.slots[i-1].emitter.Z {
			sorted = false
			break
		}
	}
	if sorted {
		for _, s := range p.slots {
			p.drawSlot(s, d, tinted)
		}
		return
	}
	if cap(p.drawOrder) < n {
		p.drawOrder = make([]int, n)
	} else {
		p.drawOrder = p.drawOrder[:n]
	}
	for i := range n {
		p.drawOrder[i] = i
	}
	slices.SortStableFunc(p.drawOrder, func(a, b int) int {
		return cmp.Compare(p.slots[a].emitter.Z, p.slots[b].emitter.Z)
	})
	for _, idx := range p.drawOrder {
		p.drawSlot(p.slots[idx], d, tinted)
	}
}

// drawTint reports whether Tint changes the emitters' colors and whether anything stays visible under it; a fully transparent Tint hides the effect.
func (p *EffectPlayer) drawTint() (tinted, visible bool) {
	const opaqueWhite = core.Color(0xffffffff)
	tinted = p.Tint != 0 && p.Tint != opaqueWhite
	return tinted, !tinted || p.Tint&0xff != 0
}

// drawSlot draws one slot if it has started and is allowed at the current quality level, multiplying the emitter's own Tint by the player's for the duration of the draw.
func (p *EffectPlayer) drawSlot(s *effectSlot, d *core.Drawing, tinted bool) {
	if !p.allows(s.min, s.hasMin) || p.elapsed < addDurationClamped(p.effect.Delay, s.delay) {
		return
	}
	if !tinted {
		s.emitter.Draw(d)
		return
	}
	prev := s.emitter.Tint
	combined := p.Tint
	if prev != 0 {
		combined = multiplyColorRGBA(prev, p.Tint)
	}
	if combined&0xff == 0 {
		return
	}
	s.emitter.Tint = combined
	s.emitter.Draw(d)
	s.emitter.Tint = prev
}

// handleEvent filters one emitter's particle events by its opt-in flags and rate cap, then queues or reports it through OnEvent.
func (p *EffectPlayer) handleEvent(index int, s *effectSlot, ev ParticleEvent) {
	if p.suppressCallbacks || p.onEvent == nil || !s.events.reports(ev.Kind) {
		return
	}
	if s.events.MaxPerSecond > 0 {
		t := p.elapsed
		if p.pendingEvents != nil {
			t = p.stepBefore
		}
		bucket := int64(t / time.Second)
		if bucket != s.eventBucket {
			s.eventBucket = bucket
			s.eventCount = 0
		}
		if s.eventCount >= s.events.MaxPerSecond {
			return
		}
		s.eventCount++
	}
	out := Event{Kind: ev.Kind, Emitter: index, X: ev.X, Y: ev.Y, VX: ev.VX, VY: ev.VY}
	if p.pendingEvents != nil {
		*p.pendingEvents = append(*p.pendingEvents, out)
		return
	}
	p.onEvent(out)
}

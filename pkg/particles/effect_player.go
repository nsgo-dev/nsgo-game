package particles

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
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
	effect          *Effect
	slots           []*effectSlot
	slots3D         []*effectSlot3D
	quality         quality.Level
	x, y, rotation  float32
	elapsed         time.Duration
	stepBefore      time.Duration
	playing         bool
	stopped         bool
	stoppedAt       time.Duration
	playGen         uint64
	appliedRevision uint64
	onEvent         func(Event)
	pendingEvents   *[]Event
	cull            EffectCull
	zOverride       int
	hasZOverride    bool
	err             error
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
			emitter:  NewEmitter(cfg),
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
			emitter:  NewEmitter3D(cfg),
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

// Play starts or restarts the effect at (x, y), re-seeding every emitter so the same seed replays identically.
func (p *EffectPlayer) Play(x, y float32) {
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
	p.stepBefore = 0
	p.playing = true
	p.stopped = false
	p.stoppedAt = 0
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

// SetTransform moves and rotates the effect, applying the emitter offsets rotated around the effect origin. Scenes call it when their object moves. Non-finite coordinates or rotations are ignored.
func (p *EffectPlayer) SetTransform(x, y, rotation float32) {
	if p == nil || !finite32(x) || !finite32(y) || !finite32(rotation) {
		return
	}
	p.x, p.y, p.rotation = x, y, rotation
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

// Playing reports whether the effect has started and not been stopped.
func (p *EffectPlayer) Playing() bool {
	return p != nil && p.playing && !p.stopped
}

// Err returns the last parameter-resolution error, or nil. A player reports one only when a param was removed or retyped after load, or when a scaled binding value overflows.
func (p *EffectPlayer) Err() error {
	if p == nil {
		return nil
	}
	return p.err
}

// TotalCount returns the live particles across every 2D emitter and its sub-emitters.
func (p *EffectPlayer) TotalCount() int {
	if p == nil {
		return 0
	}
	total := 0
	for _, s := range p.slots {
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

// effectBounds returns the world-space bounds of the effect's live 2D particles (including sub-emitters), or of its emitters' origins when none are alive.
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
			hw, hh := float32(1), float32(1)
			if pt.Frame.W > 0 {
				if v := float32(math.Abs(float64(pt.Frame.W * pt.Size * 0.5))); v > hw {
					hw = v
				}
			}
			if pt.Frame.H > 0 {
				if v := float32(math.Abs(float64(pt.Frame.H * pt.Size * 0.5))); v > hh {
					hh = v
				}
			}
			add(px-hw, py-hh, px+hw, py+hh)
		}
		for _, ch := range em.children {
			if ch != nil {
				addEmitter(ch, false)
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
		pos := s.emitter.Position
		add(pos.X-1, pos.Y-1, pos.X+1, pos.Y+1)
	}
	if !set {
		add(p.x-1, p.y-1, p.x+1, p.y+1)
	}
	if !set {
		return core.Bounds{}
	}
	return core.Bounds{Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)}, Size: core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)}}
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

// Update advances the effect by dt, starting and stopping each emitter at its delay and duration, and applies any parameter change since the last step. A culled effect does not step, so it resumes where it stopped.
func (p *EffectPlayer) Update(dt time.Duration) {
	if p == nil || dt <= 0 || !p.playing {
		return
	}
	p.applyParams(false)
	if p.Culled() {
		return
	}
	before := p.elapsed
	after := before
	if math.MaxInt64-before < dt {
		after = math.MaxInt64
	} else {
		after = before + dt
	}
	gen := p.playGen
	var eventBuf [16]Event
	events := eventBuf[:0]
	prevPending := p.pendingEvents
	prevStepBefore := p.stepBefore
	p.pendingEvents = &events
	p.stepBefore = before

	for _, s := range p.slots {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		p.stepSlot(s, before, after)
	}
	for _, s := range p.slots3D {
		if !p.allows(s.min, s.hasMin) {
			continue
		}
		p.stepSlot3D(s, before, after)
	}

	p.pendingEvents = prevPending
	p.stepBefore = prevStepBefore
	p.elapsed = after

	for _, ev := range events {
		if p.playGen != gen || p.onEvent == nil {
			break
		}
		p.onEvent(ev)
	}
}

func windowEnd(delay, duration time.Duration, stopped bool, stoppedAt time.Duration) time.Duration {
	end := time.Duration(math.MaxInt64)
	if duration > 0 {
		if math.MaxInt64-delay < duration {
			end = math.MaxInt64
		} else {
			end = delay + duration
		}
	}
	if stopped && stoppedAt < end {
		end = stoppedAt
	}
	return end
}

func (p *EffectPlayer) stepSlot(s *effectSlot, before, after time.Duration) {
	if after <= s.delay {
		return
	}
	end := windowEnd(s.delay, s.duration, p.stopped, p.stoppedAt)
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

func (p *EffectPlayer) stepSlot3D(s *effectSlot3D, before, after time.Duration) {
	if after <= s.delay {
		return
	}
	end := windowEnd(s.delay, s.duration, p.stopped, p.stoppedAt)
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
		s.emitter.ReloadConfig(cfg)
	}
	p.placeEmitters()
}

// placeEmitters writes the effect's transform and each emitter's offsets onto its live emitter.
func (p *EffectPlayer) placeEmitters() {
	sin, cos := math.Sincos(float64(p.rotation))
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
		pos := s.resolved.Position
		pos.X += p.x + s.offsetX
		pos.Y += p.y + s.offsetY
		pos.Z += s.offsetZ
		s.emitter.Position = pos
	}
}

// Draw draws every 2D emitter that has started and is allowed at the current quality level.
func (p *EffectPlayer) Draw(d *core.Drawing) {
	if p == nil || d == nil || !p.playing || p.Culled() {
		return
	}
	for _, s := range p.slots {
		if !p.allows(s.min, s.hasMin) || p.elapsed < s.delay {
			continue
		}
		s.emitter.Draw(d)
	}
}

// handleEvent filters one emitter's particle events by its opt-in flags and rate cap, then queues or reports it through OnEvent.
func (p *EffectPlayer) handleEvent(index int, s *effectSlot, ev ParticleEvent) {
	if p.onEvent == nil || !s.events.reports(ev.Kind) {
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

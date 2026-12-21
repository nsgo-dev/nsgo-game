// Package perception3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package perception3d is ai's perception for agents in a 3D world: sight cones around a forward vector, hearing and per-stimulus memory on math3d.Vec3, with line of sight through physics3d raycasts or a game's own check.
//
// It shares ai's engine, so its sight, hearing, memory, events, teams, line-of-sight budget and determinism behave exactly as ai.PerceptionSystem's do, and it uses ai's StimulusID, Team, SightConfig, HearingConfig and event types.
package perception3d

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/internal/sense"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// LineOfSight reports whether nothing blocks the segment from an agent's eye at from to a target at to. It must be deterministic for perception to be.
type LineOfSight func(from, to math3d.Vec3) bool

// LOSQuery carries observer and target context for a single 3D line-of-sight probe.
type LOSQuery struct {
	// Observer is the observing agent's StimulusID.
	Observer ai.StimulusID
	// Target is the target's StimulusID.
	Target ai.StimulusID
	// ObserverBodyID is the observing agent's Perception.BodyID (0 if unset).
	ObserverBodyID int
	// TargetBodyID is the target's Target.BodyID (0 if unset).
	TargetBodyID int
	// From is the observer's eye position in world space.
	From math3d.Vec3
	// To is the target probe position in world space.
	To math3d.Vec3
}

// LineOfSightContext reports whether nothing blocks the line-of-sight probe described by q.
// It must be deterministic for perception to be.
type LineOfSightContext func(q LOSQuery) bool

// PhysicsLOSOptions configures physics-backed line-of-sight checks with optional
// multi-point target probes and body exclusions.
type PhysicsLOSOptions struct {
	// Layers selects which physics3d layers block sight; zero selects physics3d.LayerAll.
	Layers physics3d.LayerMask
	// SampleOffsets are optional world-space offsets probed relative to the target point inside
	// the LOS callback itself. Unlike Target.SampleOffsets / System.SampleOffsets, these offsets
	// do not expand FOV, range, or spatial-grid candidate checks, and they stack with
	// Target.SampleOffsets / System.SampleOffsets if both are configured. If any probe has a clear
	// line of sight, the check returns true. When empty, only the target point itself is probed.
	SampleOffsets []math3d.Vec3
	// ExcludeBodies lists physics3d body IDs ignored by every raycast; zero entries are ignored.
	ExcludeBodies []int
	// IgnoreTriggers ignores hits on trigger bodies (Body.IsTrigger == true) and trigger children
	// of compound shapes (CompoundChild.Trigger == true).
	IgnoreTriggers bool
}

// SoundOcclusion returns the transmission factor in [0, 1] for a sound traveling from the noise
// position from to the listener's eye at to. 1 means unobstructed, 0 means blocked, and values in
// between attenuate effective hearing reach. Non-finite or non-positive values are treated as 0;
// values above 1 are clamped to 1. It must be deterministic for perception to be.
type SoundOcclusion func(from, to math3d.Vec3) float32

// SoundOcclusionConfig configures PhysicsSoundOcclusionWithConfig.
type SoundOcclusionConfig struct {
	// Layers selects which physics3d layers attenuate sound; zero selects physics3d.LayerAll.
	Layers physics3d.LayerMask
	// PerHitTransmission is the multiplicative transmission factor in [0, 1] applied for each
	// occluding hit when HitTransmission is nil (for example, 0.4 per wall crossed, or 0 for opaque walls).
	// Non-finite or non-positive values become 0; values above 1 are clamped to 1.
	PerHitTransmission float32
	// HitTransmission optionally returns the transmission factor in [0, 1] for a specific raycast hit
	// (for example, based on hit.Body.Layer or material properties). When non-nil, it overrides
	// PerHitTransmission for each accepted hit.
	HitTransmission func(hit physics3d.RaycastHit) float32
	// ExcludeBodies lists physics3d body IDs ignored by acoustic occlusion raycasts; zero entries are ignored.
	ExcludeBodies []int
	// IgnoreTriggers ignores hits on trigger bodies (Body.IsTrigger == true) and trigger children
	// of compound shapes (CompoundChild.Trigger == true).
	IgnoreTriggers bool
}

// PhysicsLineOfSight returns a LineOfSight that is blocked by the first hit of w.RaycastFirstLayer with layers; zero selects every layer.
// If w is nil, it returns a LineOfSight that always reports clear sight for finite endpoints.
// Non-finite endpoints return false.
//
// A ray starting inside a body hits it, and a ray to a target hits the target's own body, so either keep agents' and targets' bodies off the layers that block sight or use PhysicsLineOfSightContext / PhysicsLineOfSightWithOptions to exclude observer and target bodies.
func PhysicsLineOfSight(w *physics3d.World, layers physics3d.LayerMask) LineOfSight {
	if w == nil {
		return func(from, to math3d.Vec3) bool { return isFiniteVec3(from) && isFiniteVec3(to) }
	}
	if layers == 0 {
		layers = physics3d.LayerAll
	}
	return func(from, to math3d.Vec3) bool {
		if !isFiniteVec3(from) || !isFiniteVec3(to) {
			return false
		}
		_, hit := w.RaycastFirstLayer(physics3d.Vec3{X: from.X, Y: from.Y, Z: from.Z}, physics3d.Vec3{X: to.X, Y: to.Y, Z: to.Z}, layers)
		return !hit
	}
}

// PhysicsLineOfSightWithOptions returns a LineOfSight backed by w.RaycastFirstLayerFilter using opts.
// If opts.SampleOffsets is non-empty, it tests from -> to + offset for each offset in order and
// returns true on the first unobstructed ray. If w is nil, every finite probe reports clear sight;
// non-finite endpoints return false.
func PhysicsLineOfSightWithOptions(w *physics3d.World, opts PhysicsLOSOptions) LineOfSight {
	if w == nil {
		return func(from, to math3d.Vec3) bool { return isFiniteVec3(from) && isFiniteVec3(to) }
	}
	layers := opts.Layers
	if layers == 0 {
		layers = physics3d.LayerAll
	}
	offsets := slices.Clone(opts.SampleOffsets)
	excluded := nonZeroInts(opts.ExcludeBodies)
	ignoreTriggers := opts.IgnoreTriggers
	accept := makeBodyAccept(excluded, ignoreTriggers, 0, 0)
	return func(from, to math3d.Vec3) bool {
		if !isFiniteVec3(from) || !isFiniteVec3(to) {
			return false
		}
		pFrom := physics3d.Vec3{X: from.X, Y: from.Y, Z: from.Z}
		if len(offsets) == 0 {
			_, hit := w.RaycastFirstLayerFilter(pFrom, physics3d.Vec3{X: to.X, Y: to.Y, Z: to.Z}, layers, accept)
			return !hit
		}
		for _, off := range offsets {
			pt := to.Add(off)
			if !isFiniteVec3(pt) {
				continue
			}
			_, hit := w.RaycastFirstLayerFilter(pFrom, physics3d.Vec3{X: pt.X, Y: pt.Y, Z: pt.Z}, layers, accept)
			if !hit {
				return true
			}
		}
		return false
	}
}

// PhysicsLineOfSightContext returns a LineOfSightContext backed by w.RaycastFirstLayerFilter that
// automatically excludes each query's ObserverBodyID and TargetBodyID (when non-zero) in addition
// to opts.ExcludeBodies and opts.IgnoreTriggers. If opts.SampleOffsets is non-empty, each probe
// tests q.To + offset and returns true on the first unobstructed ray. If w is nil, every finite probe
// reports clear sight; non-finite endpoints return false.
func PhysicsLineOfSightContext(w *physics3d.World, opts PhysicsLOSOptions) LineOfSightContext {
	if w == nil {
		return func(q LOSQuery) bool { return isFiniteVec3(q.From) && isFiniteVec3(q.To) }
	}
	layers := opts.Layers
	if layers == 0 {
		layers = physics3d.LayerAll
	}
	offsets := slices.Clone(opts.SampleOffsets)
	excluded := nonZeroInts(opts.ExcludeBodies)
	ignoreTriggers := opts.IgnoreTriggers
	return func(q LOSQuery) bool {
		if !isFiniteVec3(q.From) || !isFiniteVec3(q.To) {
			return false
		}
		pFrom := physics3d.Vec3{X: q.From.X, Y: q.From.Y, Z: q.From.Z}
		accept := makeBodyAccept(excluded, ignoreTriggers, q.ObserverBodyID, q.TargetBodyID)
		if len(offsets) == 0 {
			_, hit := w.RaycastFirstLayerFilter(pFrom, physics3d.Vec3{X: q.To.X, Y: q.To.Y, Z: q.To.Z}, layers, accept)
			return !hit
		}
		for _, off := range offsets {
			pt := q.To.Add(off)
			if !isFiniteVec3(pt) {
				continue
			}
			_, hit := w.RaycastFirstLayerFilter(pFrom, physics3d.Vec3{X: pt.X, Y: pt.Y, Z: pt.Z}, layers, accept)
			if !hit {
				return true
			}
		}
		return false
	}
}

// PhysicsSoundOcclusion returns a SoundOcclusion that casts a ray through w.RaycastLayer on layers
// (zero selects physics3d.LayerAll), ignores trigger bodies and trigger compound children, and
// multiplies transmission by perHitTransmission (clamped to [0, 1]) for each hit along the segment.
// RaycastLayer reports at most one closest hit per non-compound body or static collider (and one per
// matching compound child). When layers is zero (LayerAll), rays can also hit listener or source bodies
// unless kept off the queried layers or excluded via PhysicsSoundOcclusionWithConfig.ExcludeBodies.
// If w is nil, it returns 1 for finite endpoints; non-finite endpoints return 0.
func PhysicsSoundOcclusion(w *physics3d.World, layers physics3d.LayerMask, perHitTransmission float32) SoundOcclusion {
	return PhysicsSoundOcclusionWithConfig(w, SoundOcclusionConfig{
		Layers:             layers,
		PerHitTransmission: perHitTransmission,
		IgnoreTriggers:     true,
	})
}

// PhysicsSoundOcclusionWithConfig returns a SoundOcclusion configured by cfg using w.RaycastLayer
// (which reports at most one closest hit per non-compound body or static collider and one per matching
// compound child). When cfg.Layers is zero (LayerAll), listener or source bodies on matching layers
// also attenuate unless excluded via cfg.ExcludeBodies or separated onto non-occluding layers.
// If w is nil, it returns 1 for finite endpoints; non-finite endpoints return 0.
func PhysicsSoundOcclusionWithConfig(w *physics3d.World, cfg SoundOcclusionConfig) SoundOcclusion {
	if w == nil {
		return func(from, to math3d.Vec3) float32 {
			if !isFiniteVec3(from) || !isFiniteVec3(to) {
				return 0
			}
			return 1
		}
	}
	layers := cfg.Layers
	if layers == 0 {
		layers = physics3d.LayerAll
	}
	perHit := clampTransmission(cfg.PerHitTransmission)
	hitFn := cfg.HitTransmission
	excluded := nonZeroInts(cfg.ExcludeBodies)
	ignoreTriggers := cfg.IgnoreTriggers
	return func(from, to math3d.Vec3) float32 {
		if !isFiniteVec3(from) || !isFiniteVec3(to) {
			return 0
		}
		hits := w.RaycastLayer(physics3d.Vec3{X: from.X, Y: from.Y, Z: from.Z}, physics3d.Vec3{X: to.X, Y: to.Y, Z: to.Z}, layers)
		if len(hits) == 0 {
			return 1
		}
		trans := float64(1)
		for _, h := range hits {
			if h.Body != nil {
				if ignoreTriggers && isTriggerHit(h) {
					continue
				}
				if slices.Contains(excluded, h.Body.ID) {
					continue
				}
			}
			f := perHit
			if hitFn != nil {
				f = clampTransmission(hitFn(h))
			}
			if f <= 0 {
				return 0
			}
			trans *= float64(f)
			if trans <= 0 {
				return 0
			}
		}
		return float32(min(max(trans, 0), 1))
	}
}

func clampTransmission(v float32) float32 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func nonZeroInts(src []int) []int {
	if len(src) == 0 {
		return nil
	}
	out := make([]int, 0, len(src))
	for _, v := range src {
		if v != 0 && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func isTriggerHit(h physics3d.RaycastHit) bool {
	if h.Body == nil {
		return false
	}
	if h.Body.IsTrigger {
		return true
	}
	return h.Body.Shape.Kind == physics3d.ShapeCompound &&
		h.ChildIndex >= 0 && h.ChildIndex < len(h.Body.Shape.Children) &&
		h.Body.Shape.Children[h.ChildIndex].Trigger
}

func makeBodyAccept(excluded []int, ignoreTriggers bool, obsBodyID, tgtBodyID int) func(physics3d.RaycastHit) bool {
	if len(excluded) == 0 && !ignoreTriggers && obsBodyID == 0 && tgtBodyID == 0 {
		return nil
	}
	return func(h physics3d.RaycastHit) bool {
		if h.Body == nil {
			return true
		}
		if ignoreTriggers && isTriggerHit(h) {
			return false
		}
		id := h.Body.ID
		if obsBodyID != 0 && id == obsBodyID {
			return false
		}
		if tgtBodyID != 0 && id == tgtBodyID {
			return false
		}
		if len(excluded) > 0 && slices.Contains(excluded, id) {
			return false
		}
		return true
	}
}

// Target is a stimulus that agents can see during one step.
type Target struct {
	// ID identifies the target; a later target with the same ID in one step is ignored.
	ID ai.StimulusID
	// BodyID optionally identifies the target's physics3d.Body.ID so LineOfSightContext can ignore the target's own collider.
	BodyID int
	// Team is the target's team.
	Team ai.Team
	// Pos is the point agents look at.
	Pos math3d.Vec3
	// Vel is the target's velocity, remembered while it is seen.
	Vel math3d.Vec3
	// SampleOffsets are optional world-space offsets added to Pos for multi-point sight and line-of-sight probes
	// (for example, head, chest, and feet over half-cover). When empty, System.SampleOffsets is used if set, otherwise Pos alone.
	SampleOffsets []math3d.Vec3
}

// Noise is a sound posted to a System and heard on its next Step.
type Noise struct {
	// Source identifies what made the noise; the memory of it is kept under this ID.
	Source ai.StimulusID
	// Team is the source's team.
	Team ai.Team
	// Pos is where the noise was made.
	Pos math3d.Vec3
	// Loudness scales each listener's hearing range; zero or less is inaudible.
	Loudness float32
}

// Damage is an incoming damage stimulus posted to a System and sensed by Victim on its next Step.
type Damage struct {
	// Victim is the Self StimulusID of the agent that took damage; zero matches no agent.
	Victim ai.StimulusID
	// Attacker identifies what dealt the damage; the victim's memory is kept under this ID.
	Attacker ai.StimulusID
	// Team is the attacker's team.
	Team ai.Team
	// Pos is the known or estimated world position of the attacker (or hit origin).
	// When Pos is zero and Direction is non-zero, the memory is placed one unit along Direction from the victim's eye.
	Pos math3d.Vec3
	// Direction is the optional world-space direction from the victim toward the attacker, used when Pos is zero.
	Direction math3d.Vec3
	// Amount is the damage magnitude; zero, less, or NaN is ignored.
	Amount float32
}

// Touch is a physical contact or proximity stimulus posted to a System and sensed on its next Step.
type Touch struct {
	// Observer is the Self StimulusID of the agent that felt the contact.
	// When non-zero, only that agent senses the touch; when zero, every agent within TouchConfig.Range of Pos senses it.
	Observer ai.StimulusID
	// Source identifies what touched the agent; the memory is kept under this ID.
	Source ai.StimulusID
	// Team is the source's team.
	Team ai.Team
	// Pos is the contact or source position in world space.
	Pos math3d.Vec3
}

// Memory is what an agent remembers about one stimulus; its fields mean what ai.Memory's do.
type Memory struct {
	// ID is the stimulus's ID.
	ID ai.StimulusID
	// Team is the stimulus's team when it was last sensed.
	Team ai.Team
	// Attitude is how the agent regarded the stimulus when it was last sensed.
	Attitude ai.Attitude
	// Sense is the sense that last refreshed the memory.
	Sense ai.Sense
	// Pos is the last known position.
	Pos math3d.Vec3
	// Vel is the last known velocity: the target's velocity when seen (or preserved when shared), and zero when refreshed by hearing, damage, or touch.
	Vel math3d.Vec3
	// Age is the time since the stimulus was last sensed; zero while it is in sight.
	Age time.Duration
	// Strength is 1 when seen or touched, scaled by ReferenceAmount when damaged, raised to at least 1 - distance/reach when heard (1 for an infinite reach), and scaled by StrengthScale when shared; it falls linearly to 0 over ForgetAfter.
	Strength float32
	// Visible reports whether the stimulus is in sight now.
	Visible bool
}

// PredictedPos extrapolates the stimulus's position from Pos and Vel over Age + horizon
// (clamping negative Age or horizon to zero). When Vel is zero or non-finite, or extrapolation
// overflows, it returns Pos unchanged.
func (m Memory) PredictedPos(horizon time.Duration) math3d.Vec3 {
	if m.Vel == (math3d.Vec3{}) {
		return m.Pos
	}
	if !isFiniteVec3(m.Pos) || !isFiniteVec3(m.Vel) {
		return m.Pos
	}
	age := max(m.Age, 0)
	if horizon < 0 {
		horizon = 0
	}
	dt := age.Seconds() + horizon.Seconds()
	if dt <= 0 {
		return m.Pos
	}
	px := float32(float64(m.Pos.X) + float64(m.Vel.X)*dt)
	py := float32(float64(m.Pos.Y) + float64(m.Vel.Y)*dt)
	pz := float32(float64(m.Pos.Z) + float64(m.Vel.Z)*dt)
	res := math3d.Vec3{X: px, Y: py, Z: pz}
	if !isFiniteVec3(res) {
		return m.Pos
	}
	return res
}

// Event reports a change to one memory during the last step.
type Event struct {
	// Kind is what happened.
	Kind ai.EventKind
	// Memory is the memory as the event left it; for ai.EventForgotten it is the memory that was dropped.
	Memory Memory
}

// Perception is one 3D agent's senses and memory. Set its exported fields, add it to a System, and step the system on gameloop.Loop's fixed steps; the system reads the fields at the start of every Step.
type Perception struct {
	// Self is the agent's own StimulusID, so the agent never senses itself; zero means the agent is not a stimulus, so an agent that is one needs a non-zero ID.
	Self ai.StimulusID
	// BodyID optionally identifies the agent's physics3d.Body.ID so LineOfSightContext can ignore the agent's own collider.
	BodyID int
	// Team is the agent's team.
	Team ai.Team
	// Pos is the agent's position.
	Pos math3d.Vec3
	// Forward is the direction the sight cone points along; its length does not matter, and zero faces -Z.
	Forward math3d.Vec3
	// Up is the agent's local up axis used to separate horizontal and vertical sight bounds when Sight.VerticalHalfAngle > 0.
	// Its length does not matter; zero or non-finite defaults to +Y (0, 1, 0).
	Up math3d.Vec3
	// EyeOffset is added to Pos, in world space, to give the point both senses measure from and sight looks from, such as head height on +Y.
	EyeOffset math3d.Vec3
	// Sight is the agent's vision; its angles are measured in 3D around Forward (with optional separate VerticalHalfAngle around Up).
	Sight ai.SightConfig
	// Hearing is the agent's hearing.
	Hearing ai.HearingConfig
	// Damage configures how the agent responds to PostDamage stimuli.
	Damage ai.DamageConfig
	// Touch configures how the agent responds to PostTouch stimuli.
	Touch ai.TouchConfig
	// ForgetAfter is how long a stimulus is remembered after it was last sensed; zero or less forgets it on the step after.
	ForgetAfter time.Duration

	state  sense.State
	events []Event
}

// Memories returns a new slice of every memory, sorted by ID.
func (p *Perception) Memories() []Memory {
	return p.AppendMemories(nil)
}

// AppendMemories appends every memory, sorted by ID, to dst and returns the extended slice.
func (p *Perception) AppendMemories(dst []Memory) []Memory {
	for i := range p.state.Mems {
		dst = append(dst, p.memory(&p.state.Mems[i]))
	}
	return dst
}

// Memory returns the memory of the stimulus id, if any.
func (p *Perception) Memory(id ai.StimulusID) (Memory, bool) {
	i, ok := p.state.Find(uint64(id))
	if !ok {
		return Memory{}, false
	}
	return p.memory(&p.state.Mems[i]), true
}

// Sees reports whether the stimulus id is in sight now.
func (p *Perception) Sees(id ai.StimulusID) bool {
	i, ok := p.state.Find(uint64(id))
	return ok && p.state.Mems[i].Visible
}

// Events returns the events of the last Step; the slice is reused by the next Step.
func (p *Perception) Events() []Event {
	return p.events
}

// Forget drops the memory of id without an event and reports whether there was one.
func (p *Perception) Forget(id ai.StimulusID) bool {
	return p.state.Forget(uint64(id))
}

// Clear drops every memory and the last step's events.
func (p *Perception) Clear() {
	p.state.Clear()
	p.events = p.events[:0]
}

func (p *Perception) memory(m *sense.Memory) Memory {
	return Memory{
		ID: ai.StimulusID(m.ID), Team: ai.Team(m.Team), Attitude: ai.Attitude(m.Attitude), Sense: ai.Sense(m.Sense),
		Pos: toVec3(m.Pos), Vel: toVec3(m.Vel),
		Age: m.Age, Strength: m.Strength(p.ForgetAfter), Visible: m.Visible,
	}
}

func (p *Perception) input() sense.Agent {
	c := p.Sight
	pos := fromVec3(p.Pos)
	fwd := fromVec3(p.Forward).Norm(sense.Vec{Z: -1})
	right, up := sense.BuildBasis(fwd, fromVec3(p.Up))
	return sense.Agent{
		State:           &p.state,
		Self:            uint64(p.Self),
		HasSelf:         p.Self != 0,
		BodyID:          p.BodyID,
		Team:            uint8(p.Team),
		Pos:             pos,
		Eye:             pos.Add(fromVec3(p.EyeOffset)),
		Fwd:             fwd,
		Right:           right,
		Up:              up,
		Sight:           sense.NewSight3D(c.Range, c.HalfAngle, c.VerticalHalfAngle, c.PeripheralRange, c.PeripheralHalfAngle, uint8(c.Detect)),
		HearRange:       float64(p.Hearing.Range),
		HearDetect:      uint8(p.Hearing.Detect),
		DamageDisabled:  p.Damage.Disabled,
		DamageMinAmount: float64(p.Damage.MinAmount),
		DamageRefAmount: float64(p.Damage.ReferenceAmount),
		DamageDetect:    uint8(p.Damage.Detect),
		TouchDisabled:   p.Touch.Disabled,
		TouchRange:      float64(p.Touch.Range),
		TouchDetect:     uint8(p.Touch.Detect),
		Forget:          p.ForgetAfter,
	}
}

// System steps the Perceptions of many 3D agents together, so their line-of-sight checks share one per-step Budget, as ai.PerceptionSystem does in 2D. The zero System is ready to use, with every line of sight clear.
type System struct {
	// LineOfSight decides whether a target in view is seen; nil means nothing blocks sight (unless LineOfSightContext is set).
	LineOfSight LineOfSight
	// LineOfSightContext is an optional context-aware line-of-sight check that receives observer/target
	// IDs and physics body IDs (for self/target collider exclusion). When non-nil, it takes precedence over LineOfSight.
	LineOfSightContext LineOfSightContext
	// SoundOcclusion optionally attenuates noises between their source and a listener's eye; nil means unobstructed transmission (1).
	SoundOcclusion SoundOcclusion
	// SampleOffsets are optional default world-space offsets probed relative to Target.Pos when
	// Target.SampleOffsets is empty.
	SampleOffsets []math3d.Vec3
	// Attitude decides how agents regard targets and noises; nil means ai.DefaultAttitude.
	Attitude ai.AttitudeFunc
	// Budget caps the candidate line-of-sight checks of one step (one budget unit per agent-target pair, even when SampleOffsets probes multiple points); zero or less checks every pair in view, and when both LineOfSight and LineOfSightContext are nil no checks are made so every pair in view is seen at once. When the cap is reached, the remaining pairs are checked first on the next step, round-robin, and keep their previous result until then.
	Budget int

	agents     []*Perception
	eng        sense.Engine
	offScratch []sense.Vec
}

// Add adds p to the system, after the agents already in it. Adding p again does nothing; adding a Perception that belongs to another system panics. A copy of a Perception that was added, such as a configured prototype, is a separate agent: Add gives it its own copy of the memories and no events.
func (s *System) Add(p *Perception) {
	if s.eng.Register(&p.state, s) {
		p.events = nil
		s.agents = append(s.agents, p)
	}
}

// Remove removes p from the system and reports whether it was there. p keeps its memories, but none of them is visible any more and Events is empty, so Sees reports false until p is added and stepped again.
func (s *System) Remove(p *Perception) bool {
	i := slices.Index(s.agents, p)
	if i < 0 {
		return false
	}
	s.agents = slices.Delete(s.agents, i, i+1)
	s.eng.DropPending(&p.state)
	p.state.Release()
	p.events = p.events[:0]
	return true
}

// Len returns the number of agents in the system.
func (s *System) Len() int {
	return len(s.agents)
}

// PostNoise queues n to be heard on the next Step. Noises are heard in the order they were posted.
func (s *System) PostNoise(n Noise) {
	s.eng.PostNoise(sense.Noise{ID: uint64(n.Source), Team: uint8(n.Team), Pos: fromVec3(n.Pos), Loudness: float64(n.Loudness)})
}

// PostDamage queues d to be sensed by its Victim on the next Step, in the order posted.
func (s *System) PostDamage(d Damage) {
	s.eng.PostDamage(sense.Damage{
		Victim:   uint64(d.Victim),
		Attacker: uint64(d.Attacker),
		Team:     uint8(d.Team),
		Pos:      fromVec3(d.Pos),
		Dir:      fromVec3(d.Direction),
		Amount:   float64(d.Amount),
	})
}

// PostTouch queues tc to be sensed on the next Step, in the order posted.
func (s *System) PostTouch(tc Touch) {
	s.eng.PostTouch(sense.Touch{
		Observer: uint64(tc.Observer),
		Source:   uint64(tc.Source),
		Team:     uint8(tc.Team),
		Pos:      fromVec3(tc.Pos),
	})
}

// ShareStimuli propagates eligible memories between registered agents and their nearby allies
// (or members of cfg.Squad) in deterministic order. When cfg.Delay <= 0, memories and events are
// updated immediately; when cfg.Delay > 0, deliveries are queued and applied on the Step where
// remaining delay reaches zero. Returns the number of deliveries applied or queued.
func (s *System) ShareStimuli(cfg ai.ShareConfig) int {
	return s.shareStimuli(-1, cfg)
}

// ShareStimuliFrom propagates eligible memories from sender to nearby allies (or members of cfg.Squad).
// Returns 0 if sender is nil or not registered in s.
func (s *System) ShareStimuliFrom(sender *Perception, cfg ai.ShareConfig) int {
	if sender == nil {
		return 0
	}
	idx := slices.Index(s.agents, sender)
	if idx < 0 {
		return 0
	}
	return s.shareStimuli(idx, cfg)
}

func (s *System) shareStimuli(senderIdx int, cfg ai.ShareConfig) int {
	n := len(s.agents)
	if n < 2 {
		return 0
	}
	shareAgents := make([]sense.ShareAgent, n)
	prevEvents := make([]int, n)
	for i, p := range s.agents {
		shareAgents[i] = sense.ShareAgent{
			State:   &p.state,
			Self:    uint64(p.Self),
			HasSelf: p.Self != 0,
			Team:    uint8(p.Team),
			Pos:     fromVec3(p.Pos),
			Forget:  p.ForgetAfter,
		}
		prevEvents[i] = len(p.state.Events)
	}
	var allow func(si, ri int) bool
	if cfg.Squad != nil {
		sq := cfg.Squad
		allow = func(si, ri int) bool {
			a, b := s.agents[si], s.agents[ri]
			return a.Self != 0 && b.Self != 0 && sq.HasMember(uint64(a.Self)) && sq.HasMember(uint64(b.Self))
		}
	}
	attitude := s.Attitude
	if attitude == nil {
		attitude = ai.DefaultAttitude
	}
	opts := sense.ShareOptions{
		Radius:        float64(cfg.Radius),
		Delay:         cfg.Delay,
		StrengthScale: float64(cfg.StrengthScale),
		MinStrength:   float64(cfg.MinStrength),
		OnlyVisible:   cfg.OnlyVisible,
		Attitudes:     uint8(cfg.Attitudes),
		Allow:         allow,
	}
	count := s.eng.Share(shareAgents, senderIdx, opts, func(observer, other uint8) uint8 {
		return uint8(attitude(ai.Team(observer), ai.Team(other)))
	})
	if cfg.Delay <= 0 && count > 0 {
		for i, p := range s.agents {
			for j := prevEvents[i]; j < len(p.state.Events); j++ {
				ev := &p.state.Events[j]
				p.events = append(p.events, Event{Kind: ai.EventKind(ev.Kind), Memory: p.memory(&ev.Memory)})
			}
		}
	}
	return count
}

// Step advances every agent by dt: memories age, targets in view are checked for line of sight within the budget, posted noises, damage, touch, and due delayed shared stimuli are processed, and memories not sensed for ForgetAfter are forgotten. targets is read only during the call.
func (s *System) Step(dt time.Duration, targets []Target) {
	s.eng.Agents = s.eng.Agents[:0]
	for _, p := range s.agents {
		s.eng.Agents = append(s.eng.Agents, p.input())
	}
	s.eng.SetTargetsWithOffsets(len(targets), func(i int) (sense.Target, []sense.Vec) {
		t := &targets[i]
		srcOffs := t.SampleOffsets
		if len(srcOffs) == 0 {
			srcOffs = s.SampleOffsets
		}
		var offs []sense.Vec
		if len(srcOffs) > 0 {
			s.offScratch = s.offScratch[:0]
			for _, o := range srcOffs {
				s.offScratch = append(s.offScratch, fromVec3(o))
			}
			offs = s.offScratch
		}
		return sense.Target{
			ID:     uint64(t.ID),
			BodyID: t.BodyID,
			Team:   uint8(t.Team),
			Pos:    fromVec3(t.Pos),
			Vel:    fromVec3(t.Vel),
		}, offs
	})
	var los func(a *sense.Agent, t *sense.Target, from, to sense.Vec) bool
	if s.LineOfSightContext != nil {
		los = func(a *sense.Agent, t *sense.Target, from, to sense.Vec) bool {
			return s.LineOfSightContext(LOSQuery{
				Observer:       ai.StimulusID(a.Self),
				Target:         ai.StimulusID(t.ID),
				ObserverBodyID: a.BodyID,
				TargetBodyID:   t.BodyID,
				From:           toVec3(from),
				To:             toVec3(to),
			})
		}
	} else if s.LineOfSight != nil {
		los = func(_ *sense.Agent, _ *sense.Target, from, to sense.Vec) bool {
			return s.LineOfSight(toVec3(from), toVec3(to))
		}
	}
	var soundOcc func(from, to sense.Vec) float64
	if s.SoundOcclusion != nil {
		soundOcc = func(from, to sense.Vec) float64 {
			return float64(s.SoundOcclusion(toVec3(from), toVec3(to)))
		}
	}
	attitude := s.Attitude
	if attitude == nil {
		attitude = ai.DefaultAttitude
	}
	s.eng.Step(dt, s.Budget, func(observer, other uint8) uint8 { return uint8(attitude(ai.Team(observer), ai.Team(other))) }, los, soundOcc)
	for _, p := range s.agents {
		p.events = p.events[:0]
		for i := range p.state.Events {
			ev := &p.state.Events[i]
			p.events = append(p.events, Event{Kind: ai.EventKind(ev.Kind), Memory: p.memory(&ev.Memory)})
		}
	}
	clear(s.eng.Agents)
}

// Stats returns the line-of-sight work of the last Step.
func (s *System) Stats() ai.PerceptionStats {
	return ai.PerceptionStats(s.eng.Stats)
}

func fromVec3(v math3d.Vec3) sense.Vec {
	return sense.Vec{X: float64(v.X), Y: float64(v.Y), Z: float64(v.Z)}
}

func toVec3(v sense.Vec) math3d.Vec3 {
	return math3d.Vec3{X: float32(v.X), Y: float32(v.Y), Z: float32(v.Z)}
}

func isFiniteVec3(v math3d.Vec3) bool {
	s := float64(v.X) + float64(v.Y) + float64(v.Z)
	return !math.IsNaN(s) && !math.IsInf(s, 0)
}

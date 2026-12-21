package ai

import (
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/ai/internal/sense"
	"github.com/nsgo-dev/nsgo/core"
)

// LineOfSight reports whether nothing blocks the segment from an agent's eye at from to a target at to. PhysicsLineOfSight adapts a physics world and lights2d.LineOfSight adapts lighting occluders; a game may supply its own, and it must be deterministic for perception to be.
type LineOfSight func(from, to core.Point) bool

// SoundOcclusion returns the transmission factor in [0, 1] for a sound traveling from the noise
// position from to the listener's eye at to. 1 means unobstructed, 0 means blocked, and values in
// between scale the effective hearing reach. Non-finite or non-positive values are treated as 0;
// values above 1 are clamped to 1. It must be deterministic for perception to be.
type SoundOcclusion func(from, to core.Point) float32

// Target is a stimulus that agents can see during one step.
type Target struct {
	// ID identifies the target; a later target with the same ID in one step is ignored.
	ID StimulusID
	// Team is the target's team, compared with each agent's team by the system's AttitudeFunc.
	Team Team
	// Pos is the point agents look at.
	Pos core.Point
	// Vel is the target's velocity, remembered while it is seen.
	Vel core.Point
}

// Noise is a sound posted to a PerceptionSystem and heard on its next Step.
type Noise struct {
	// Source identifies what made the noise; the memory of it is kept under this ID.
	Source StimulusID
	// Team is the source's team.
	Team Team
	// Pos is where the noise was made.
	Pos core.Point
	// Loudness scales each listener's hearing range: a noise of loudness 2 is heard twice as far as one of loudness 1. Zero or less is inaudible.
	Loudness float32
}

// Damage is an incoming damage stimulus posted to a PerceptionSystem and sensed by Victim on its next Step.
type Damage struct {
	// Victim is the Self StimulusID of the agent that took damage; zero matches no agent.
	Victim StimulusID
	// Attacker identifies what dealt the damage; the victim's memory is kept under this ID.
	Attacker StimulusID
	// Team is the attacker's team.
	Team Team
	// Pos is the known or estimated world position of the attacker (or hit origin).
	// When Pos is zero and Direction is non-zero, the memory is placed one unit along Direction from the victim's eye.
	Pos core.Point
	// Direction is the optional direction from the victim toward the attacker, used when Pos is zero.
	Direction core.Point
	// Amount is the damage magnitude; zero, less, or NaN is ignored.
	Amount float32
}

// Touch is a physical contact or proximity stimulus posted to a PerceptionSystem and sensed on its next Step.
type Touch struct {
	// Observer is the Self StimulusID of the agent that felt the contact.
	// When non-zero, only that agent senses the touch; when zero, every agent within TouchConfig.Range of Pos senses it.
	Observer StimulusID
	// Source identifies what touched the agent; the memory is kept under this ID.
	Source StimulusID
	// Team is the source's team.
	Team Team
	// Pos is the contact or source position.
	Pos core.Point
}

// Memory is what an agent remembers about one stimulus.
type Memory struct {
	// ID is the stimulus's ID.
	ID StimulusID
	// Team is the stimulus's team when it was last sensed.
	Team Team
	// Attitude is how the agent regarded the stimulus when it was last sensed.
	Attitude Attitude
	// Sense is the sense that last refreshed the memory.
	Sense Sense
	// Pos is the last known position.
	Pos core.Point
	// Vel is the last known velocity: the target's velocity when seen (or preserved when shared), and zero when refreshed by hearing, damage, or touch.
	Vel core.Point
	// Age is the time since the stimulus was last sensed; zero while it is in sight.
	Age time.Duration
	// Strength is 1 when seen or touched, scaled by ReferenceAmount when damaged, raised to at least 1 - distance/reach when heard (1 for an infinite reach), and scaled by StrengthScale when shared; it falls linearly to 0 over ForgetAfter and ranks memories by how fresh and certain they are.
	Strength float32
	// Visible reports whether the stimulus is in sight now.
	Visible bool
}

// PredictedPos extrapolates the stimulus's position from Pos and Vel over Age + horizon
// (clamping negative Age or horizon to zero). When Vel is zero or non-finite, or extrapolation
// overflows, it returns Pos unchanged.
func (m Memory) PredictedPos(horizon time.Duration) core.Point {
	if m.Vel == (core.Point{}) {
		return m.Pos
	}
	if !isFinitePoints(m.Pos.X) || !isFinitePoints(m.Pos.Y) || !isFinitePoints(m.Vel.X) || !isFinitePoints(m.Vel.Y) {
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
	px := core.Points(float64(m.Pos.X) + float64(m.Vel.X)*dt)
	py := core.Points(float64(m.Pos.Y) + float64(m.Vel.Y)*dt)
	if !isFinitePoints(px) || !isFinitePoints(py) {
		return m.Pos
	}
	return core.Point{X: px, Y: py}
}

func isFinitePoints(v core.Points) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// Event reports a change to one memory during the last step.
type Event struct {
	// Kind is what happened.
	Kind EventKind
	// Memory is the memory as the event left it; for EventForgotten it is the memory that was dropped.
	Memory Memory
}

// Perception is one agent's senses and memory. Set its exported fields, add it to a PerceptionSystem, and step the system on gameloop.Loop's fixed steps; the system reads the fields at the start of every Step, so a game moves and turns the agent by changing Pos and Facing.
type Perception struct {
	// Self is the agent's own StimulusID, so the agent never senses itself; zero means the agent is not a stimulus, so an agent that is one needs a non-zero ID.
	Self StimulusID
	// Team is the agent's team.
	Team Team
	// Pos is the agent's position.
	Pos core.Point
	// Facing is the direction the sight cone points along; its length does not matter, and zero faces +X.
	Facing core.Point
	// EyeOffset is added to Pos, in world space, to give the point both senses measure from and sight looks from.
	EyeOffset core.Point
	// Sight is the agent's vision.
	Sight SightConfig
	// Hearing is the agent's hearing.
	Hearing HearingConfig
	// Damage configures how the agent responds to PostDamage stimuli.
	Damage DamageConfig
	// Touch configures how the agent responds to PostTouch stimuli.
	Touch TouchConfig
	// ForgetAfter is how long a stimulus is remembered after it was last sensed; zero or less forgets it on the step after.
	ForgetAfter time.Duration

	state  sense.State
	events []Event
}

// Memories returns a new slice of every memory, sorted by ID.
func (p *Perception) Memories() []Memory {
	return p.AppendMemories(nil)
}

// AppendMemories appends every memory, sorted by ID, to dst and returns the extended slice, so a caller can reuse one buffer every step.
func (p *Perception) AppendMemories(dst []Memory) []Memory {
	for i := range p.state.Mems {
		dst = append(dst, p.memory(&p.state.Mems[i]))
	}
	return dst
}

// Memory returns the memory of the stimulus id, if any.
func (p *Perception) Memory(id StimulusID) (Memory, bool) {
	i, ok := p.state.Find(uint64(id))
	if !ok {
		return Memory{}, false
	}
	return p.memory(&p.state.Mems[i]), true
}

// Sees reports whether the stimulus id is in sight now.
func (p *Perception) Sees(id StimulusID) bool {
	i, ok := p.state.Find(uint64(id))
	return ok && p.state.Mems[i].Visible
}

// Events returns the events of the last Step (plus any immediate ShareStimuli deliveries since then), in order: per memory as sight, hearing, damage, touch, delayed shares, and forgetting reached it. The slice is reused by the next Step.
func (p *Perception) Events() []Event {
	return p.events
}

// Forget drops the memory of id without an event and reports whether there was one.
func (p *Perception) Forget(id StimulusID) bool {
	return p.state.Forget(uint64(id))
}

// Clear drops every memory and the last step's events.
func (p *Perception) Clear() {
	p.state.Clear()
	p.events = p.events[:0]
}

func (p *Perception) memory(m *sense.Memory) Memory {
	return Memory{
		ID: StimulusID(m.ID), Team: Team(m.Team), Attitude: Attitude(m.Attitude), Sense: Sense(m.Sense),
		Pos: toPoint2(m.Pos), Vel: toPoint2(m.Vel),
		Age: m.Age, Strength: m.Strength(p.ForgetAfter), Visible: m.Visible,
	}
}

func (p *Perception) input() sense.Agent {
	pos := fromPoint2(p.Pos)
	return sense.Agent{
		State:           &p.state,
		Self:            uint64(p.Self),
		HasSelf:         p.Self != 0,
		Team:            uint8(p.Team),
		Pos:             pos,
		Eye:             pos.Add(fromPoint2(p.EyeOffset)),
		Fwd:             fromPoint2(p.Facing).Norm(sense.Vec{X: 1}),
		Sight:           p.Sight.resolve(),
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

// PerceptionSystem steps the Perceptions of many agents together, so the line-of-sight checks of all of them share one per-step Budget. The zero PerceptionSystem is ready to use, with every line of sight clear.
//
// Step it once per fixed step of gameloop.Loop. Agents are served in the order they were added and targets in ID order, so a run is identical every time given the same inputs.
type PerceptionSystem struct {
	// LineOfSight decides whether a target in view is seen; nil means nothing blocks sight.
	LineOfSight LineOfSight
	// SoundOcclusion optionally attenuates noises between their source and a listener's eye; nil means unobstructed transmission (1).
	SoundOcclusion SoundOcclusion
	// Attitude decides how agents regard targets and noises; nil means DefaultAttitude.
	Attitude AttitudeFunc
	// Budget caps the LineOfSight calls of one step; zero or less checks every pair in view, and a nil LineOfSight makes no calls, so the budget does not apply and every pair in view is seen at once. When the cap is reached, the remaining pairs are checked first on the next step, round-robin, and keep their previous result until then.
	Budget int

	agents []*Perception
	eng    sense.Engine
}

// Add adds p to the system, after the agents already in it. Adding p again does nothing; adding a Perception that belongs to another system panics. A copy of a Perception that was added, such as a configured prototype, is a separate agent: Add gives it its own copy of the memories and no events.
func (s *PerceptionSystem) Add(p *Perception) {
	if s.eng.Register(&p.state, s) {
		p.events = nil
		s.agents = append(s.agents, p)
	}
}

// Remove removes p from the system and reports whether it was there. p keeps its memories, but none of them is visible any more and Events is empty, so Sees reports false until p is added and stepped again.
func (s *PerceptionSystem) Remove(p *Perception) bool {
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
func (s *PerceptionSystem) Len() int {
	return len(s.agents)
}

// PostNoise queues n to be heard on the next Step. Noises are heard in the order they were posted.
func (s *PerceptionSystem) PostNoise(n Noise) {
	s.eng.PostNoise(sense.Noise{ID: uint64(n.Source), Team: uint8(n.Team), Pos: fromPoint2(n.Pos), Loudness: float64(n.Loudness)})
}

// PostDamage queues d to be sensed by its Victim on the next Step, in the order posted.
func (s *PerceptionSystem) PostDamage(d Damage) {
	s.eng.PostDamage(sense.Damage{
		Victim:   uint64(d.Victim),
		Attacker: uint64(d.Attacker),
		Team:     uint8(d.Team),
		Pos:      fromPoint2(d.Pos),
		Dir:      fromPoint2(d.Direction),
		Amount:   float64(d.Amount),
	})
}

// PostTouch queues tc to be sensed on the next Step, in the order posted.
func (s *PerceptionSystem) PostTouch(tc Touch) {
	s.eng.PostTouch(sense.Touch{
		Observer: uint64(tc.Observer),
		Source:   uint64(tc.Source),
		Team:     uint8(tc.Team),
		Pos:      fromPoint2(tc.Pos),
	})
}

// ShareStimuli propagates eligible memories between registered agents and their nearby allies
// (or members of cfg.Squad) in deterministic order. When cfg.Delay <= 0, memories and events are
// updated immediately; when cfg.Delay > 0, deliveries are queued and applied on the Step where
// remaining delay reaches zero. Returns the number of deliveries applied or queued.
func (s *PerceptionSystem) ShareStimuli(cfg ShareConfig) int {
	return s.shareStimuli(-1, cfg)
}

// ShareStimuliFrom propagates eligible memories from sender to nearby allies (or members of cfg.Squad).
// Returns 0 if sender is nil or not registered in s.
func (s *PerceptionSystem) ShareStimuliFrom(sender *Perception, cfg ShareConfig) int {
	if sender == nil {
		return 0
	}
	idx := slices.Index(s.agents, sender)
	if idx < 0 {
		return 0
	}
	return s.shareStimuli(idx, cfg)
}

func (s *PerceptionSystem) shareStimuli(senderIdx int, cfg ShareConfig) int {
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
			Pos:     fromPoint2(p.Pos),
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
	opts := sense.ShareOptions{
		Radius:        float64(cfg.Radius),
		Delay:         cfg.Delay,
		StrengthScale: float64(cfg.StrengthScale),
		MinStrength:   float64(cfg.MinStrength),
		OnlyVisible:   cfg.OnlyVisible,
		Attitudes:     uint8(cfg.Attitudes),
		Allow:         allow,
	}
	count := s.eng.Share(shareAgents, senderIdx, opts, s.Attitude.codes())
	if cfg.Delay <= 0 && count > 0 {
		for i, p := range s.agents {
			for j := prevEvents[i]; j < len(p.state.Events); j++ {
				ev := &p.state.Events[j]
				p.events = append(p.events, Event{Kind: EventKind(ev.Kind), Memory: p.memory(&ev.Memory)})
			}
		}
	}
	return count
}

// Step advances every agent by dt: memories age, targets in view are checked for line of sight within the budget, posted noises, damage, touch, and due delayed shared stimuli are processed, and memories not sensed for ForgetAfter are forgotten. Each agent's Events then report what changed. targets is read only during the call.
func (s *PerceptionSystem) Step(dt time.Duration, targets []Target) {
	s.eng.Agents = s.eng.Agents[:0]
	for _, p := range s.agents {
		s.eng.Agents = append(s.eng.Agents, p.input())
	}
	s.eng.SetTargets(len(targets), func(i int) sense.Target {
		t := &targets[i]
		return sense.Target{ID: uint64(t.ID), Team: uint8(t.Team), Pos: fromPoint2(t.Pos), Vel: fromPoint2(t.Vel)}
	})
	var los func(a *sense.Agent, t *sense.Target, from, to sense.Vec) bool
	if s.LineOfSight != nil {
		los = func(_ *sense.Agent, _ *sense.Target, from, to sense.Vec) bool {
			return s.LineOfSight(toPoint2(from), toPoint2(to))
		}
	}
	var soundOcc func(from, to sense.Vec) float64
	if s.SoundOcclusion != nil {
		soundOcc = func(from, to sense.Vec) float64 {
			return float64(s.SoundOcclusion(toPoint2(from), toPoint2(to)))
		}
	}
	s.eng.Step(dt, s.Budget, s.Attitude.codes(), los, soundOcc)
	for _, p := range s.agents {
		p.events = p.events[:0]
		for i := range p.state.Events {
			ev := &p.state.Events[i]
			p.events = append(p.events, Event{Kind: EventKind(ev.Kind), Memory: p.memory(&ev.Memory)})
		}
	}
	clear(s.eng.Agents)
}

// Stats returns the line-of-sight work of the last Step.
func (s *PerceptionSystem) Stats() PerceptionStats {
	return PerceptionStats(s.eng.Stats)
}

func fromPoint2(p core.Point) sense.Vec { return sense.Vec{X: float64(p.X), Y: float64(p.Y)} }

func toPoint2(v sense.Vec) core.Point { return core.Point{X: core.Points(v.X), Y: core.Points(v.Y)} }

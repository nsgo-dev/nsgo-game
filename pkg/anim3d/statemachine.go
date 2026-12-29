package anim3d

import (
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Pose holds local joint transforms, sparse node morph weights, and evaluated
// KHR_animation_pointer property values.
type Pose struct {
	Joints []math3d.Transform
	// Morphs is keyed by glTF node index. A missing entry leaves underlying layers untouched.
	Morphs map[int]MorphPose
	// Pointers is keyed by glTF JSON pointer (RFC 6901), such as
	// "/materials/0/emissiveFactor". A missing entry leaves underlying layers untouched.
	Pointers map[string]PointerPose
}

// NewPose returns a Pose with jointCount joints initialized to identity transforms.
func NewPose(jointCount int) Pose {
	if jointCount <= 0 {
		return Pose{}
	}
	joints := make([]math3d.Transform, jointCount)
	id := math3d.TransformIdentity()
	for i := range joints {
		joints[i] = id
	}
	return Pose{Joints: joints}
}

// Clone returns a deep copy of p.
func (p Pose) Clone() Pose {
	if len(p.Joints) == 0 && len(p.Morphs) == 0 && len(p.Pointers) == 0 {
		return Pose{}
	}
	var out []math3d.Transform
	if len(p.Joints) > 0 {
		out = make([]math3d.Transform, len(p.Joints))
		copy(out, p.Joints)
	}
	result := Pose{Joints: out}
	result.copyMorphs(p)
	result.copyPointers(p)
	return result
}

// BlendPoses interpolates between poses a (t=0) and b (t=1), clamping t to [0, 1].
// Translation and scale are linearly interpolated; rotations use shortest-path Slerp.
// If a and b have different joint counts, missing joints default to TransformIdentity.
func BlendPoses(a, b Pose, t float32) Pose {
	alpha := math3d.Clamp(t, 0, 1)
	n := max(len(a.Joints), len(b.Joints))
	hasMorphs := len(a.Morphs) > 0 || len(b.Morphs) > 0
	hasPointers := len(a.Pointers) > 0 || len(b.Pointers) > 0
	if n == 0 && !hasMorphs && !hasPointers {
		return Pose{}
	}
	var out []math3d.Transform
	if n > 0 {
		id := math3d.TransformIdentity()
		out = make([]math3d.Transform, n)
		aJoints := a.Joints
		bJoints := b.Joints
		common := min(len(aJoints), len(bJoints))
		if alpha <= 0 {
			copy(out, aJoints)
			for i := len(aJoints); i < n; i++ {
				out[i] = id
			}
		} else if alpha >= 1 {
			copy(out, bJoints)
			for i := len(bJoints); i < n; i++ {
				out[i] = id
			}
		} else {
			for i := range common {
				ja := &aJoints[i]
				jb := &bJoints[i]
				out[i] = math3d.Transform{
					Pos:   ja.Pos.Lerp(jb.Pos, alpha),
					Rot:   fastSlerp(ja.Rot, jb.Rot, alpha),
					Scale: ja.Scale.Lerp(jb.Scale, alpha),
				}
			}
			for i := common; i < n; i++ {
				ja := id
				if i < len(aJoints) {
					ja = aJoints[i]
				}
				jb := id
				if i < len(bJoints) {
					jb = bJoints[i]
				}
				out[i] = math3d.Transform{
					Pos:   ja.Pos.Lerp(jb.Pos, alpha),
					Rot:   fastSlerp(ja.Rot, jb.Rot, alpha),
					Scale: ja.Scale.Lerp(jb.Scale, alpha),
				}
			}
		}
	}
	if !hasMorphs && !hasPointers {
		return Pose{Joints: out}
	}
	poses := []Pose{a, b}
	weights := []float32{1 - alpha, alpha}
	var morphs map[int]MorphPose
	if hasMorphs {
		morphs = blendMorphs(poses, weights, 1)
	}
	var pointers map[string]PointerPose
	if hasPointers {
		pointers = blendPointers(poses, weights, 1)
	}
	return Pose{
		Joints:   out,
		Morphs:   morphs,
		Pointers: pointers,
	}
}

// Vec3Keyframe is a timed 3D vector sample for a translation or scale channel.
type Vec3Keyframe struct {
	Time  time.Duration
	Value math3d.Vec3
}

// QuatKeyframe is a timed rotation sample for a joint orientation channel.
type QuatKeyframe struct {
	Time  time.Duration
	Value math3d.Quat
}

// JointTrack stores keyframed local TRS channels for a single joint.
// Keyframes in each channel must be ordered by ascending Time. Any empty channel
// falls back to the corresponding identity component.
type JointTrack struct {
	JointIndex   int
	Translations []Vec3Keyframe
	Rotations    []QuatKeyframe
	Scales       []Vec3Keyframe
}

// Clip is a keyframed 3D skeletal and property animation clip.
//
// Pair is the clip's side of a paired two-character animation (see NewClipPair), or nil for an ordinary clip; ClipFromGLTF reads it from the animation's extras.nsgo_pair.
type Clip struct {
	Name        string
	Duration    time.Duration
	Loop        bool
	LoopMode    LoopMode
	JointCount  int
	Tracks      []JointTrack
	Events      []ClipEvent
	Pair        *ClipPairing
	Pointers    []gltf.PointerChannel
	morphs      []morphTrack
	curves      map[int][]gltf.AnimationChannel
	rest        []math3d.Transform
	pointerRest map[string][]float32
}

// AddEvent appends ev to the clip's Events slice and keeps Events sorted by Time.
func (c *Clip) AddEvent(ev ClipEvent) {
	if c == nil {
		return
	}
	c.Events = append(c.Events, ev)
	SortClipEvents(c.Events)
}

// jointCount returns the effective number of joints covered by the clip.
func (c *Clip) jointCount() int {
	if c == nil {
		return 0
	}
	n := c.JointCount
	for i := range c.Tracks {
		if ji := c.Tracks[i].JointIndex + 1; ji > n {
			n = ji
		}
	}
	return n
}

// NormalizeTime maps t into the clip's playable range according to its
// EffectiveLoopMode: wrapped into [0, Duration) for LoopRepeat, folded into
// [0, Duration] along a triangle wave for LoopPingPong, or clamped to
// [0, Duration] for LoopOnce.
func (c *Clip) NormalizeTime(t time.Duration) time.Duration {
	if c == nil || c.Duration <= 0 {
		return 0
	}
	switch c.EffectiveLoopMode() {
	case LoopRepeat:
		return modDuration(t, c.Duration)
	case LoopPingPong:
		return pingPongDuration(t, c.Duration)
	default:
		if t < 0 {
			return 0
		}
		if t > c.Duration {
			return c.Duration
		}
		return t
	}
}

// Sample evaluates the clip at time t and returns the resulting Pose.
// Translations and scales are linearly interpolated; rotations use Quat.Slerp.
func (c *Clip) Sample(t time.Duration) Pose {
	if c == nil {
		return Pose{}
	}
	return c.sampleClamped(c.NormalizeTime(t))
}

// sampleClamped evaluates the clip at t clamped to [0, Duration] without wrapping
// Duration back to 0.
func (c *Clip) sampleClamped(t time.Duration) Pose {
	if c == nil {
		return Pose{}
	}
	n := c.jointCount()
	var pose Pose
	if n > 0 {
		joints := make([]math3d.Transform, n)
		copied := copy(joints, c.rest)
		if copied < n {
			id := math3d.TransformIdentity()
			for i := copied; i < n; i++ {
				joints[i] = id
			}
		}
		pose.Joints = joints
	}
	if t < 0 {
		t = 0
	}
	if c.Duration > 0 && t > c.Duration {
		t = c.Duration
	}
	if n > 0 {
		for i := range c.Tracks {
			tr := &c.Tracks[i]
			if tr.JointIndex < 0 || tr.JointIndex >= n {
				continue
			}
			pose.Joints[tr.JointIndex] = c.sampleTrack(tr, t)
		}
	}
	c.sampleMorphs(&pose, float32(t.Seconds()))
	c.samplePointers(&pose, t.Seconds())
	return pose
}

// SampleJoint evaluates a single joint's local transform at time t (normalized
// according to the clip's Loop setting).
func (c *Clip) SampleJoint(jointIndex int, t time.Duration) math3d.Transform {
	if c == nil {
		return math3d.TransformIdentity()
	}
	return c.sampleJointClamped(jointIndex, c.NormalizeTime(t))
}

// sampleJointClamped evaluates jointIndex at t clamped to [0, Duration] without
// wrapping Duration back to 0. This is used by root motion extraction to read
// exact end-of-loop values.
func (c *Clip) sampleJointClamped(jointIndex int, t time.Duration) math3d.Transform {
	if c == nil {
		return math3d.TransformIdentity()
	}
	if t < 0 {
		t = 0
	}
	if c.Duration > 0 && t > c.Duration {
		t = c.Duration
	}
	for i := range c.Tracks {
		tr := &c.Tracks[i]
		if tr.JointIndex == jointIndex {
			return c.sampleTrack(tr, t)
		}
	}
	return math3d.TransformIdentity()
}

func (c *Clip) sampleTrack(tr *JointTrack, t time.Duration) math3d.Transform {
	out := math3d.TransformIdentity()
	if len(tr.Translations) > 0 {
		out.Pos = sampleVec3Track(tr.Translations, t)
	}
	if len(tr.Rotations) > 0 {
		out.Rot = sampleQuatTrack(tr.Rotations, t)
	}
	if len(tr.Scales) > 0 {
		out.Scale = sampleVec3Track(tr.Scales, t)
	}
	if c.curves != nil {
		curves := c.curves[tr.JointIndex]
		for i := range curves {
			cursor := 0
			applyChannelSample(&curves[i], t.Seconds(), &cursor, &out, nil, nil)
		}
	}
	return out
}

func sampleVec3Track(kfs []Vec3Keyframe, t time.Duration) math3d.Vec3 {
	n := len(kfs)
	t0 := kfs[0].Time
	if n == 1 || t <= t0 {
		return kfs[0].Value
	}
	tLast := kfs[n-1].Time
	if t >= tLast {
		return kfs[n-1].Value
	}
	lo, hi := 0, n
	// Read-only interpolation hint accelerates uniform/near-uniform tracks to O(1)
	// without mutating Clip (safe for concurrent sampling).
	if n >= 4 && tLast > t0 {
		g := int(float64(t-t0) / float64(tLast-t0) * float64(n-1))
		if g < 1 {
			g = 1
		} else if g >= n {
			g = n - 1
		}
		if kfs[g].Time >= t {
			if kfs[g-1].Time < t {
				lo = g
				hi = g
			} else if g >= 2 && kfs[g-1].Time >= t && kfs[g-2].Time < t {
				lo = g - 1
				hi = g - 1
			} else {
				hi = g
			}
		} else if g+1 < n && kfs[g+1].Time >= t {
			lo = g + 1
			hi = g + 1
		} else {
			lo = g + 1
		}
	}
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if kfs[mid].Time < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo
	if kfs[idx].Time == t {
		return kfs[idx].Value
	}
	prev := &kfs[idx-1]
	next := &kfs[idx]
	span := next.Time - prev.Time
	if span <= 0 {
		return next.Value
	}
	alpha := float32(t-prev.Time) / float32(span)
	return prev.Value.Lerp(next.Value, alpha)
}

func sampleQuatTrack(kfs []QuatKeyframe, t time.Duration) math3d.Quat {
	n := len(kfs)
	t0 := kfs[0].Time
	if n == 1 || t <= t0 {
		return fastNormQuat(kfs[0].Value)
	}
	tLast := kfs[n-1].Time
	if t >= tLast {
		return fastNormQuat(kfs[n-1].Value)
	}
	lo, hi := 0, n
	if n >= 4 && tLast > t0 {
		g := int(float64(t-t0) / float64(tLast-t0) * float64(n-1))
		if g < 1 {
			g = 1
		} else if g >= n {
			g = n - 1
		}
		if kfs[g].Time >= t {
			if kfs[g-1].Time < t {
				lo = g
				hi = g
			} else if g >= 2 && kfs[g-1].Time >= t && kfs[g-2].Time < t {
				lo = g - 1
				hi = g - 1
			} else {
				hi = g
			}
		} else if g+1 < n && kfs[g+1].Time >= t {
			lo = g + 1
			hi = g + 1
		} else {
			lo = g + 1
		}
	}
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if kfs[mid].Time < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	idx := lo
	if kfs[idx].Time == t {
		return fastNormQuat(kfs[idx].Value)
	}
	prev := &kfs[idx-1]
	next := &kfs[idx]
	span := next.Time - prev.Time
	if span <= 0 {
		return fastNormQuat(next.Value)
	}
	alpha := float32(t-prev.Time) / float32(span)
	return fastSlerp(prev.Value, next.Value, alpha)
}

func modDuration(d, period time.Duration) time.Duration {
	if period <= 0 {
		return 0
	}
	r := d % period
	if r < 0 {
		r += period
	}
	return r
}

func scaleDuration(dt time.Duration, speed float32) time.Duration {
	if speed == 0 {
		return dt
	}
	return time.Duration(float64(dt) * float64(speed))
}

// State binds a named state in a StateMachine to an animation Clip, a
// BlendSpace1D, a BlendSpace2D, or a custom PoseSampler.
//
// Resolution priority when more than one pose source is populated is:
// Blend1D > Blend2D > Sampler > Clip.
type State struct {
	Name       string
	Clip       *Clip
	Blend1D    *BlendSpace1D
	Blend2D    *BlendSpace2D
	Sampler    PoseSampler
	ParamName  string  // optional StateMachine parameter name for Blend1D
	ParamXName string  // optional StateMachine X parameter name for Blend2D
	ParamYName string  // optional StateMachine Y parameter name for Blend2D
	Speed      float32 // playback speed multiplier; 0 defaults to 1.0
}

// Transition defines a conditional crossfade between two states in a StateMachine.
// An empty From string matches any state other than To.
//
// Update follows a transition automatically when it has a When condition, an ExitTime, or both; one with neither is only followed by Travel. A positive ExitTime holds the transition back until the source state's NormalizedTime reaches it, so 0.9 leaves after 90% of the clip and 2.5 halfway through its third loop. With When also set both must hold, which opens a window from ExitTime onward in which When is checked every step. An ExitTime of 0 means none.
type Transition struct {
	From          string
	To            string
	BlendDuration time.Duration
	When          func() bool
	ExitTime      float32
}

type travelHop struct {
	to    string
	blend time.Duration
}

// StateMachine drives 3D skeletal clip and blend-space playback, event dispatch,
// and smooth crossfades between named animation states on fixed Update steps.
type StateMachine struct {
	states      map[string]State
	transitions []Transition
	params      map[string]float32

	current     string
	currentTime time.Duration
	// currentCycles is the current state's NormalizedTime: cycles of its pose source played since it was entered.
	currentCycles float64

	blending      bool
	blendElapsed  time.Duration
	blendDuration time.Duration
	prevState     string
	prevTime      time.Duration
	hasSnapshot   bool
	prevSnapshot  Pose

	travelQueue  []travelHop
	travelTarget string

	dispatcher     EventDispatcher
	eventMinWeight float32
	openRanges     []openRange
}

// eventSlot says which playback of a crossfade fired an event edge: the incoming (current) state or the outgoing (previous) one. It keeps a state that crossfades from itself (Restart) from mixing up the ranged notifies of its two playbacks.
type eventSlot uint8

const (
	slotCurrent eventSlot = iota
	slotPrev
)

// openRange is a ranged notify whose EventBegin the machine delivered and whose EventEnd it has not, keyed by playback slot, clip and event index.
type openRange struct {
	slot  eventSlot
	clip  *Clip
	index int
	begin FiredEvent
}

// stateEdges routes the event edges one state's playback crosses into its StateMachine.
type stateEdges struct {
	sm    *StateMachine
	slot  eventSlot
	state string
}

// wants reports whether clip's edges at weight need collecting: its instants and begins pass the event weight threshold, or one of its ranges is open and must still end.
func (e *stateEdges) wants(clip *Clip, weight float32) bool {
	return weightPassesThreshold(weight, e.sm.eventMinWeight) || e.sm.openRangeIndex(e.slot, clip, -1) >= 0
}

// emit delivers the edge pt of clip.Events. Instants and begins fire only at a weight that passes the event weight threshold; an end fires at any weight, and only when the machine delivered its begin, so every delivered begin gets exactly one end and no end arrives without its begin.
func (e *stateEdges) emit(clip *Clip, pt edgePoint, weight float32) {
	sm := e.sm
	fe := FiredEvent{Event: clip.Events[pt.event], Phase: pt.phase, State: e.state, Clip: clip.Name, Weight: weight}
	switch pt.phase {
	case EventEnd:
		i := sm.openRangeIndex(e.slot, clip, pt.event)
		if i < 0 {
			return
		}
		sm.openRanges = slices.Delete(sm.openRanges, i, i+1)
	case EventBegin:
		if !weightPassesThreshold(weight, sm.eventMinWeight) || sm.openRangeIndex(e.slot, clip, pt.event) >= 0 {
			return
		}
		sm.openRanges = append(sm.openRanges, openRange{slot: e.slot, clip: clip, index: pt.event, begin: fe})
	default:
		if !weightPassesThreshold(weight, sm.eventMinWeight) {
			return
		}
	}
	sm.dispatcher.Emit(fe)
}

// openRangeIndex returns the position in openRanges of the open range of clip.Events[index] in slot, or of any open range of clip in slot when index is negative, or -1.
func (sm *StateMachine) openRangeIndex(slot eventSlot, clip *Clip, index int) int {
	return slices.IndexFunc(sm.openRanges, func(r openRange) bool {
		return r.slot == slot && r.clip == clip && (index < 0 || r.index == index)
	})
}

// endOpenRanges fires EventEnd, at Weight 0, for every open range of the playback in slot, which has stopped: an instant transition replaced it, its crossfade out finished, or an interrupting crossfade froze it into a snapshot.
func (sm *StateMachine) endOpenRanges(slot eventSlot) {
	var ended []FiredEvent
	kept := sm.openRanges[:0]
	for _, r := range sm.openRanges {
		if r.slot != slot {
			kept = append(kept, r)
			continue
		}
		fe := r.begin
		fe.Phase = EventEnd
		fe.Weight = 0
		ended = append(ended, fe)
	}
	clear(sm.openRanges[len(kept):])
	sm.openRanges = kept
	// Emit after the bookkeeping so a listener that changes state sees no stale ranges.
	for _, fe := range ended {
		sm.dispatcher.Emit(fe)
	}
}

// NewStateMachine creates a StateMachine starting in initialState.
func NewStateMachine(initialState string) *StateMachine {
	return &StateMachine{
		states:  make(map[string]State),
		params:  make(map[string]float32),
		current: initialState,
	}
}

// AddState registers or replaces a named state. If the machine has no active
// state yet, state.Name becomes the current state. When registering the active
// state for the first time, playback starts at Duration for a non-looping clip
// with negative Speed and at 0 otherwise. When replacing the active state, if a
// non-looping clip's effective speed changes sign while parked at a clamped end,
// playback jumps to the opposite end so it plays instead of staying clamped.
func (sm *StateMachine) AddState(state State) {
	if sm.states == nil {
		sm.states = make(map[string]State)
	}
	prev, existed := sm.states[state.Name]
	sm.states[state.Name] = state
	if sm.current == "" {
		sm.current = state.Name
		sm.currentTime = initialStateTime(state)
		sm.currentCycles = 0
		return
	}
	if state.Name != sm.current {
		return
	}
	if !existed {
		sm.currentTime = initialStateTime(state)
		sm.currentCycles = 0
		return
	}
	if clip := stateNonLoopingClip(state); clip != nil {
		prevNeg := prev.Speed < 0
		nextNeg := state.Speed < 0
		if !prevNeg && nextNeg && sm.currentTime <= 0 {
			sm.currentTime = clip.Duration
		} else if prevNeg && !nextNeg && sm.currentTime >= clip.Duration {
			sm.currentTime = 0
		}
	}
}

// AddTransition appends a conditional transition evaluated in registration order.
func (sm *StateMachine) AddTransition(tr Transition) {
	sm.transitions = append(sm.transitions, tr)
}

// SetParam sets a named float32 parameter on the state machine. Blend-space
// states bound to that parameter name automatically read it during Update and Pose.
func (sm *StateMachine) SetParam(name string, value float32) {
	if sm.params == nil {
		sm.params = make(map[string]float32)
	}
	sm.params[name] = value
}

// Param returns the value of the named float32 parameter, or 0 if unset.
func (sm *StateMachine) Param(name string) float32 {
	if sm.params == nil {
		return 0
	}
	return sm.params[name]
}

// OnEvent registers a callback invoked synchronously whenever an animation event
// fires during Update.
func (sm *StateMachine) OnEvent(fn func(FiredEvent)) {
	sm.dispatcher.OnEvent(fn)
}

// DrainEvents returns all FiredEvents collected since the last DrainEvents call
// and clears the internal event buffer.
func (sm *StateMachine) DrainEvents() []FiredEvent {
	return sm.dispatcher.Drain()
}

// SetEventWeightThreshold configures the minimum active blend weight in [0, 1] required for a state (or blend-space clip) to fire events during crossfades. A threshold of 0 (the default) fires events for any clip with weight > 0. It filters instant events and the EventBegin of ranged ones; the EventEnd of a range whose EventBegin fired is delivered at any weight.
func (sm *StateMachine) SetEventWeightThreshold(minWeight float32) {
	sm.eventMinWeight = math3d.Clamp(minWeight, 0, 1)
}

// EventWeightThreshold returns the configured minimum blend weight threshold
// for event firing.
func (sm *StateMachine) EventWeightThreshold() float32 {
	return sm.eventMinWeight
}

// SetState transitions directly to name over blendDuration and cancels any active
// Travel path. It returns false if name is not a registered state.
func (sm *StateMachine) SetState(name string, blendDuration time.Duration) bool {
	if _, ok := sm.states[name]; !ok {
		return false
	}
	sm.CancelTravel()
	if name == sm.current {
		// Asking for the state that is already playing (or fading in) is a
		// no-op; a caller that wants to replay it calls Restart.
		return true
	}
	sm.beginTransition(name, blendDuration)
	return true
}

// Restart replays a state from its beginning, crossfading from itself when
// name is the current state and blendDuration is positive, and cancels any active
// Travel path.
func (sm *StateMachine) Restart(name string, blendDuration time.Duration) bool {
	if _, ok := sm.states[name]; !ok {
		return false
	}
	sm.CancelTravel()
	if name != sm.current {
		return sm.SetState(name, blendDuration)
	}
	sm.beginTransition(name, blendDuration)
	return true
}

// Travel follows the shortest path of registered transitions from the current
// state to target, crossfading along each transition's BlendDuration. Automatic
// conditional transitions are paused until the travel finishes or is cancelled by
// SetState, Restart, or CancelTravel.
//
// Travel returns false without changing state when target is not a registered
// state or no transition path leads from the current state to target. Asking to
// travel to the already-current state cancels any active travel and returns true.
func (sm *StateMachine) Travel(target string) bool {
	if sm == nil {
		return false
	}
	if _, ok := sm.states[target]; !ok {
		return false
	}
	if target == sm.current {
		sm.CancelTravel()
		return true
	}
	path := sm.shortestTravelPath(sm.current, target)
	if len(path) == 0 {
		return false
	}
	sm.travelQueue = nil
	sm.travelTarget = target
	sm.beginTransition(path[0].to, path[0].blend)
	if len(path) > 1 {
		sm.travelQueue = path[1:]
	} else if !sm.blending {
		sm.travelTarget = ""
	}
	return true
}

// TravelTarget returns the destination state of an in-progress Travel, or ""
// when no travel is active.
func (sm *StateMachine) TravelTarget() string {
	if sm == nil {
		return ""
	}
	if len(sm.travelQueue) > 0 || (sm.travelTarget != "" && sm.blending) {
		return sm.travelTarget
	}
	return ""
}

// CancelTravel stops advancing along any queued Travel path without interrupting
// the current state or active crossfade.
func (sm *StateMachine) CancelTravel() {
	if sm == nil {
		return
	}
	sm.travelQueue = nil
	sm.travelTarget = ""
}

func (sm *StateMachine) shortestTravelPath(from, target string) []travelHop {
	type bfsEdge struct {
		prev  string
		blend time.Duration
	}
	visited := map[string]bfsEdge{from: {}}
	queue := []string{from}
	found := false
	for len(queue) > 0 && !found {
		curr := queue[0]
		queue = queue[1:]
		for _, tr := range sm.transitions {
			if tr.From != "" && tr.From != curr {
				continue
			}
			if tr.To == curr {
				continue
			}
			if _, ok := sm.states[tr.To]; !ok {
				continue
			}
			if _, seen := visited[tr.To]; seen {
				continue
			}
			visited[tr.To] = bfsEdge{prev: curr, blend: tr.BlendDuration}
			if tr.To == target {
				found = true
				break
			}
			queue = append(queue, tr.To)
		}
	}
	if !found {
		return nil
	}
	var rev []travelHop
	for s := target; s != from; {
		e := visited[s]
		rev = append(rev, travelHop{to: s, blend: e.blend})
		s = e.prev
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// CurrentState returns the name of the active (or target, while blending) state.
func (sm *StateMachine) CurrentState() string { return sm.current }

// HasState reports whether name is a registered state, one SetState can switch to.
func (sm *StateMachine) HasState(name string) bool {
	_, ok := sm.states[name]
	return ok
}

// PreviousState returns the name of the state being blended out of, or "" when
// not blending.
func (sm *StateMachine) PreviousState() string {
	if !sm.blending {
		return ""
	}
	return sm.prevState
}

// CurrentTime returns the playback time of the current state's clip.
func (sm *StateMachine) CurrentTime() time.Duration { return sm.currentTime }

// NormalizedTime returns how many cycles of the current state's clip or blend space have played since the state was entered: 0.5 is halfway through the first play and 2.5 halfway through the third loop. It does not wrap for a looping state, keeps counting after a non-looping clip ends, counts backward playback as progress, and is the value Transition.ExitTime is compared with. A state whose length is unknown, one with a custom Sampler or a zero-length clip, stays at 0.
func (sm *StateMachine) NormalizedTime() float32 { return float32(sm.currentCycles) }

// IsBlending reports whether a crossfade transition is currently in progress.
func (sm *StateMachine) IsBlending() bool { return sm.blending }

// BlendProgress returns the normalized crossfade weight in [0, 1]. It returns 1
// when no crossfade is active.
func (sm *StateMachine) BlendProgress() float32 {
	if !sm.blending || sm.blendDuration <= 0 {
		return 1
	}
	return math3d.Clamp(float32(sm.blendElapsed)/float32(sm.blendDuration), 0, 1)
}

// Update evaluates conditional transitions, advances clip and blend-space playback
// and any active crossfade by dt, dispatches triggered animation events, and
// returns the resulting Pose.
//
// Update(0) is a paused step: it re-evaluates the pose but neither advances time nor starts conditional transitions, so a paused character does not change state.
//
// When no transition started at the beginning of a step and the current state reaches a transition's ExitTime during it, that transition is checked and can start at the end of the same step, so the returned pose is the first of its crossfade. At most one automatic transition starts per step.
//
// Ranged notifies fire in pairs: every EventBegin the machine delivers is followed by exactly one EventEnd, and an EventEnd whose EventBegin was not delivered (the state started inside the range, or its weight was below the event weight threshold when playback entered the range) is dropped. When a state stops playing inside a range, because an instant transition replaced it, an interrupting crossfade froze it into a snapshot, or its crossfade out finished, the machine fires the range's EventEnd at Weight 0 right away.
//
// During a crossfade both states fire events at their crossfade weights at the midpoint of the part of the step that lies inside the crossfade, so the step that completes a crossfade still fires the outgoing state's events. When both states of a crossfade are driven by the same blend space or sampler, it is advanced once per step, not twice.
func (sm *StateMachine) Update(dt time.Duration) Pose {
	if dt < 0 {
		dt = 0
	}
	if dt == 0 {
		return sm.Pose()
	}

	autoTransitions := sm.travelTarget == ""
	transitioned := false
	if autoTransitions {
		// Evaluate conditional transitions before advancing dt so a transition with
		// BlendDuration D completes after exactly D of Update steps.
		transitioned = sm.autoTransition(0, false)
	} else if !sm.blending && len(sm.travelQueue) > 0 {
		hop := sm.travelQueue[0]
		sm.travelQueue = sm.travelQueue[1:]
		sm.beginTransition(hop.to, hop.blend)
		if !sm.blending && len(sm.travelQueue) == 0 {
			sm.travelTarget = ""
		}
	}

	// Compute active weights for event threshold filtering across this step.
	// Event weights are the crossfade weights at the midpoint of the part of this step that lies inside the crossfade. Using the weight at the end of the step gave the outgoing state 0 on the step that completes the crossfade, which dropped that step's events (#546).
	currWeight := float32(1)
	prevWeight := float32(0)
	if sm.blending && sm.blendDuration > 0 {
		end := min(sm.blendElapsed+dt, sm.blendDuration)
		mid := (float64(sm.blendElapsed) + float64(end)) / 2
		currWeight = math3d.Clamp(float32(mid/float64(sm.blendDuration)), 0, 1)
		prevWeight = 1 - currWeight
	}

	st, hasCurr := sm.states[sm.current]
	cyclesBefore := sm.currentCycles
	if hasCurr {
		sm.currentTime = sm.advanceState(st, slotCurrent, sm.currentTime, dt, currWeight)
		sm.currentCycles += stateCycles(st, scaleDuration(dt, st.Speed))
	}

	if sm.blending {
		if !sm.hasSnapshot {
			if prev, ok := sm.states[sm.prevState]; ok {
				if hasCurr && sharesSource(prev, st) {
					// One blend space or sampler drives both states; advancing it again would play it at double speed (#546). The incoming state reset it, so the outgoing playback's ranges are over.
					sm.prevTime += scaleDuration(dt, prev.Speed)
					sm.endOpenRanges(slotPrev)
				} else {
					sm.prevTime = sm.advanceState(prev, slotPrev, sm.prevTime, dt, prevWeight)
				}
			}
		}
		sm.blendElapsed += dt
		if sm.blendElapsed >= sm.blendDuration {
			sm.endOpenRanges(slotPrev)
			sm.blending = false
			sm.blendElapsed = 0
			sm.blendDuration = 0
			sm.prevState = ""
			sm.hasSnapshot = false
			sm.prevSnapshot = Pose{}
			if len(sm.travelQueue) > 0 {
				hop := sm.travelQueue[0]
				sm.travelQueue = sm.travelQueue[1:]
				sm.beginTransition(hop.to, hop.blend)
				if !sm.blending && len(sm.travelQueue) == 0 {
					sm.travelTarget = ""
				}
			} else {
				sm.travelTarget = ""
			}
		}
	}

	if autoTransitions && !transitioned && hasCurr {
		// A state that reaches an exit time during this step leaves on this step instead of stalling until the next one.
		sm.autoTransition(cyclesBefore, true)
	}

	return sm.Pose()
}

// autoTransition starts the first transition, in registration order, that Update may follow from the current state now and reports whether it started one. With crossedOnly set it considers only the transitions whose ExitTime the current state reached during the step that began at cyclesBefore, as the others were already checked at the start of that step.
func (sm *StateMachine) autoTransition(cyclesBefore float64, crossedOnly bool) bool {
	for _, tr := range sm.transitions {
		if tr.When == nil && tr.ExitTime <= 0 {
			continue
		}
		if tr.From != "" && tr.From != sm.current {
			continue
		}
		if tr.To == sm.current {
			continue
		}
		if _, ok := sm.states[tr.To]; !ok {
			continue
		}
		if tr.ExitTime > 0 {
			if !exitTimeReached(sm.currentCycles, tr.ExitTime) {
				continue
			}
			if crossedOnly && exitTimeReached(cyclesBefore, tr.ExitTime) {
				continue
			}
		} else if crossedOnly {
			continue
		}
		if tr.When != nil && !tr.When() {
			continue
		}
		sm.beginTransition(tr.To, tr.BlendDuration)
		return true
	}
	return false
}

// exitTimeReached reports whether cycles has reached exitTime at exitTime's float32 precision, which absorbs the rounding that summing fixed steps leaves (nine 100ms steps of a 1s clip sum to 0.8999999999999999).
func exitTimeReached(cycles float64, exitTime float32) bool {
	return float32(cycles) >= exitTime
}

// stateCycles returns how many cycles of st's pose source a step of scaled playback advances, for NormalizedTime. A clip counts backward playback too; blend spaces and wrapped samplers stand still at a negative speed, as they do in advanceState.
func stateCycles(st State, scaled time.Duration) float64 {
	switch {
	case st.Blend1D != nil:
		return samplerCycles(st.Blend1D, scaled)
	case st.Blend2D != nil:
		return samplerCycles(st.Blend2D, scaled)
	case st.Sampler != nil:
		return samplerCycles(st.Sampler, scaled)
	case st.Clip != nil:
		if scaled < 0 {
			scaled = -scaled
		}
		return clipCycles(st.Clip, scaled)
	default:
		return 0
	}
}

// samplerCycles returns how many cycles s advances in an Update of dt, looking through the TimeScale and TimeSeek nodes a graph wraps clips and blend spaces in. It returns 0 for a sampler whose length is unknown.
func samplerCycles(s PoseSampler, dt time.Duration) float64 {
	if dt <= 0 {
		return 0
	}
	switch n := s.(type) {
	case *BlendSpace1D:
		if n == nil {
			return 0
		}
		return math.Abs(float64(n.CycleSpeed(n.param)) * scaleDuration(dt, n.Speed).Seconds())
	case *BlendSpace2D:
		if n == nil {
			return 0
		}
		return math.Abs(float64(n.CycleSpeed(n.x, n.y)) * scaleDuration(dt, n.Speed).Seconds())
	case *clipSampler:
		if n == nil {
			return 0
		}
		return clipCycles(n.clip, dt)
	case *TimeScale:
		if n == nil {
			return 0
		}
		return samplerCycles(n.Source, scaleNonNegDuration(dt, n.Scale, false))
	case *TimeSeek:
		if n == nil {
			return 0
		}
		if n.Clip != nil {
			return clipCycles(n.Clip, dt)
		}
		return samplerCycles(n.Source, dt)
	default:
		return 0
	}
}

// clipCycles returns d as a fraction of c's length, or 0 when c has no length.
func clipCycles(c *Clip, d time.Duration) float64 {
	if c == nil || c.Duration <= 0 {
		return 0
	}
	return float64(d) / float64(c.Duration)
}

// Pose evaluates the current state's pose (or blended pose during a crossfade)
// without advancing time.
func (sm *StateMachine) Pose() Pose {
	curr := sm.sampleState(sm.current, sm.currentTime)
	if !sm.blending {
		return curr
	}
	var prev Pose
	if sm.hasSnapshot {
		prev = sm.prevSnapshot
	} else {
		prev = sm.sampleState(sm.prevState, sm.prevTime)
	}
	return BlendPoses(prev, curr, sm.BlendProgress())
}

func (sm *StateMachine) beginTransition(to string, blendDuration time.Duration) {
	if blendDuration <= 0 || sm.blending {
		// Neither playback goes on: an instant transition drops both, and an interrupted crossfade freezes both into a snapshot.
		sm.endOpenRanges(slotPrev)
		sm.endOpenRanges(slotCurrent)
	} else {
		// The current playback fades out as the previous one.
		for i := range sm.openRanges {
			sm.openRanges[i].slot = slotPrev
		}
	}
	startTime := initialStateTime(sm.states[to])
	sm.currentCycles = 0
	if blendDuration <= 0 {
		sm.current = to
		sm.currentTime = startTime
		sm.blending = false
		sm.blendElapsed = 0
		sm.blendDuration = 0
		sm.prevState = ""
		sm.hasSnapshot = false
		sm.prevSnapshot = Pose{}
		sm.resetState(to)
		return
	}

	if sm.blending {
		// Snapshot the in-progress blended pose so interrupting a crossfade
		// never pops.
		sm.prevSnapshot = sm.Pose()
		sm.hasSnapshot = true
	} else {
		sm.hasSnapshot = false
		sm.prevSnapshot = Pose{}
	}
	sm.prevState = sm.current
	sm.prevTime = sm.currentTime
	sm.current = to
	sm.currentTime = startTime
	sm.blending = true
	sm.blendElapsed = 0
	sm.blendDuration = blendDuration
	sm.resetState(to)
}

// stateNonLoopingClip returns st's Clip when st resolves to a non-looping clip
// with positive Duration (respecting Blend1D > Blend2D > Sampler > Clip priority),
// or nil otherwise.
func stateNonLoopingClip(st State) *Clip {
	if st.Blend1D != nil || st.Blend2D != nil || st.Sampler != nil || st.Clip == nil {
		return nil
	}
	if st.Clip.EffectiveLoopMode() != LoopOnce || st.Clip.Duration <= 0 {
		return nil
	}
	return st.Clip
}

// initialStateTime returns the starting playback time when entering st:
// Duration for a non-looping clip state with negative Speed, and 0 otherwise.
func initialStateTime(st State) time.Duration {
	if clip := stateNonLoopingClip(st); clip != nil && st.Speed < 0 {
		return clip.Duration
	}
	return 0
}

func (sm *StateMachine) resetState(name string) {
	st, ok := sm.states[name]
	if !ok {
		return
	}
	switch {
	case st.Blend1D != nil:
		st.Blend1D.Reset()
	case st.Blend2D != nil:
		st.Blend2D.Reset()
	case st.Sampler != nil:
		if r, ok := st.Sampler.(interface{ Reset() }); ok {
			r.Reset()
		}
	}
}

func (sm *StateMachine) syncStateParams(st State) {
	if st.Blend1D != nil {
		sm.syncBlend1DParam(st.Blend1D, st.ParamName)
		return
	}
	if st.Blend2D != nil {
		sm.syncBlend2DParams(st.Blend2D, st.ParamXName, st.ParamYName)
		return
	}
	switch s := st.Sampler.(type) {
	case *BlendSpace1D:
		sm.syncBlend1DParam(s, st.ParamName)
	case *BlendSpace2D:
		sm.syncBlend2DParams(s, st.ParamXName, st.ParamYName)
	}
}

func (sm *StateMachine) syncBlend1DParam(bs *BlendSpace1D, stateParam string) {
	name := stateParam
	if name == "" {
		name = bs.ParamName
	}
	if name != "" {
		bs.SetParam(sm.Param(name))
	}
}

func (sm *StateMachine) syncBlend2DParams(bs *BlendSpace2D, stateParamX, stateParamY string) {
	nx := stateParamX
	if nx == "" {
		nx = bs.ParamXName
	}
	ny := stateParamY
	if ny == "" {
		ny = bs.ParamYName
	}
	if nx == "" && ny == "" {
		return
	}
	x, y := bs.Params()
	if nx != "" {
		x = sm.Param(nx)
	}
	if ny != "" {
		y = sm.Param(ny)
	}
	bs.SetParams(x, y)
}

func (sm *StateMachine) advanceState(st State, slot eventSlot, curr time.Duration, dt time.Duration, weight float32) time.Duration {
	sm.syncStateParams(st)
	scaled := scaleDuration(dt, st.Speed)
	edges := &stateEdges{sm: sm, slot: slot, state: st.Name}

	switch {
	case st.Blend1D != nil:
		st.Blend1D.updateWithEvents(scaled, weight, edges)
		return curr + scaled
	case st.Blend2D != nil:
		st.Blend2D.updateWithEvents(scaled, weight, edges)
		return curr + scaled
	case st.Sampler != nil:
		switch s := st.Sampler.(type) {
		case *BlendSpace1D:
			s.updateWithEvents(scaled, weight, edges)
		case *BlendSpace2D:
			s.updateWithEvents(scaled, weight, edges)
		default:
			st.Sampler.Update(scaled)
		}
		return curr + scaled
	case st.Clip != nil:
		next := advanceClipTime(st.Clip, curr, scaled)
		if scaled != 0 && st.Clip.Duration > 0 && len(st.Clip.Events) > 0 && edges.wants(st.Clip, weight) {
			// Negative speeds play backward and fire the events they cross in reverse order, like forward playback does (#546).
			for _, pt := range collectDirected(st.Clip.Events, curr.Seconds(), (curr + scaled).Seconds(), st.Clip.Duration.Seconds(), st.Clip.EffectiveLoopMode()) {
				edges.emit(st.Clip, pt, weight)
			}
		}
		return next
	default:
		return curr
	}
}

func (sm *StateMachine) sampleState(name string, t time.Duration) Pose {
	st, ok := sm.states[name]
	if !ok {
		return Pose{}
	}
	sm.syncStateParams(st)
	switch {
	case st.Blend1D != nil:
		return st.Blend1D.Pose()
	case st.Blend2D != nil:
		return st.Blend2D.Pose()
	case st.Sampler != nil:
		return st.Sampler.Pose()
	case st.Clip != nil:
		return st.Clip.Sample(t)
	default:
		return Pose{}
	}
}

// sharesSource reports whether two states are driven by the same blend space or pointer sampler, which must advance once per step.
func sharesSource(a, b State) bool {
	sa, sb := stateSource(a), stateSource(b)
	return sa != nil && sa == sb
}

// stateSource returns the stateful pose source that resolves for st (Blend1D > Blend2D > Sampler), or nil when it has none or its sampler is not a pointer and so cannot be shared.
func stateSource(st State) any {
	switch {
	case st.Blend1D != nil:
		return st.Blend1D
	case st.Blend2D != nil:
		return st.Blend2D
	case st.Sampler != nil:
		if reflect.ValueOf(st.Sampler).Kind() == reflect.Pointer {
			return st.Sampler
		}
	}
	return nil
}

func advanceClipTime(c *Clip, curr, delta time.Duration) time.Duration {
	if c == nil || c.Duration <= 0 {
		return 0
	}
	if c.EffectiveLoopMode() == LoopPingPong {
		return wrapPingPongPhase(curr+delta, c.Duration)
	}
	return c.NormalizeTime(curr + delta)
}

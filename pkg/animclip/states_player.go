package animclip

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ClipResolver loads an animation clip by the path or key written in a StateDoc.Clip field.
// *resource.Library implements ClipResolver.
type ClipResolver interface {
	Animation(path string) (*resource.Animation, error)
}

// ClipMap is an in-memory ClipResolver keyed by clip path or name, handy for tests and generated clips.
type ClipMap map[string]*resource.Animation

// Animation returns the clip registered under path or an error when absent.
func (m ClipMap) Animation(path string) (*resource.Animation, error) {
	c, ok := m[path]
	if !ok || c == nil {
		return nil, fmt.Errorf("animclip: clip %q not found", path)
	}
	return c, nil
}

// FSClips resolves animation clip YAML files from an fs.FS relative to its root.
type FSClips struct {
	FS fs.FS
}

// Animation reads and parses the animation resource at path from FS.
func (r FSClips) Animation(path string) (*resource.Animation, error) {
	if r.FS == nil {
		return nil, errors.New("animclip: nil file system for clips")
	}
	data, err := fs.ReadFile(r.FS, path)
	if err != nil {
		return nil, fmt.Errorf("animclip: read clip %q: %w", path, err)
	}
	return resource.ParseAs[*resource.Animation](data)
}

// StatesResolver loads a *.states.yaml StateMachineDoc by its project-relative path.
type StatesResolver interface {
	StateMachine(path string) (*StateMachineDoc, error)
}

// StatesMap is an in-memory StatesResolver keyed by path.
type StatesMap map[string]*StateMachineDoc

// StateMachine returns the document registered under path or an error when absent.
func (m StatesMap) StateMachine(path string) (*StateMachineDoc, error) {
	doc, ok := m[path]
	if !ok || doc == nil {
		return nil, fmt.Errorf("animclip: state machine %q not found", path)
	}
	return doc, nil
}

// FSStates resolves *.states.yaml files from an fs.FS relative to its root.
type FSStates struct {
	FS fs.FS
}

// StateMachine reads and parses the *.states.yaml file at path from FS.
func (r FSStates) StateMachine(path string) (*StateMachineDoc, error) {
	if r.FS == nil {
		return nil, errors.New("animclip: nil file system for state machines")
	}
	data, err := fs.ReadFile(r.FS, path)
	if err != nil {
		return nil, fmt.Errorf("animclip: read state machine %q: %w", path, err)
	}
	return ParseStateMachine(data)
}

// StateMachineOptions configures optional resolvers and metadata when building a StateMachine.
type StateMachineOptions struct {
	// States resolves nested *.states.yaml documents referenced by StateDoc.Nested.
	States StatesResolver
	// RootPath optionally records the root state machine's path so direct self-cycles are detected at build time.
	RootPath string
	// RootMotion, when true, enables 2D root-motion extraction for RootMotionTarget (empty string matches empty-target self tracks) before the initial entry pose is flushed so frame 0 does not overwrite x, y, or rotation. Setting RootMotionTarget to a non-empty string enables RootMotion automatically.
	RootMotion bool
	// RootMotionTarget names the target whose x, y, and rotation tracks are extracted as 2D root motion before the initial entry pose is flushed. Non-empty enables root motion automatically even when RootMotion is false.
	RootMotionTarget string
}

type stateKind uint8

const (
	stateKindClip stateKind = iota
	stateKindBlend1D
	stateKindBlend2D
	stateKindNested
)

type compiledState struct {
	kind   stateKind
	speed  float64
	player *Player
	pose   *poseBuffer
	blend  *blendSpaceRuntime
	nested *StateMachine
}

func (cs *compiledState) activePlayer() *Player {
	if cs == nil {
		return nil
	}
	switch cs.kind {
	case stateKindClip:
		return cs.player
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.activePlayer()
	case stateKindNested:
		return cs.nested.ActivePlayer()
	default:
		return nil
	}
}

func (cs *compiledState) stateTime() time.Duration {
	if cs == nil {
		return 0
	}
	switch cs.kind {
	case stateKindClip:
		return cs.player.Time()
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.stateTime()
	case stateKindNested:
		return cs.nested.StateTime()
	default:
		return 0
	}
}

func (cs *compiledState) stateLength() time.Duration {
	if cs == nil {
		return 0
	}
	switch cs.kind {
	case stateKindClip:
		return cs.player.Length()
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.stateLength()
	case stateKindNested:
		return cs.nested.StateLength()
	default:
		return 0
	}
}

func (cs *compiledState) normalizedPhase() float64 {
	if cs == nil {
		return 0
	}
	switch cs.kind {
	case stateKindClip:
		length := cs.player.Length()
		if length <= 0 {
			return 0
		}
		ph := float64(cs.player.Time()) / float64(length)
		if cs.player.Loop() {
			return wrapUnit(ph)
		}
		return clampUnit(ph)
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.normalizedPhase()
	case stateKindNested:
		return cs.nested.base.normalizedPhase()
	default:
		return 0
	}
}

func (cs *compiledState) done() bool {
	if cs == nil {
		return false
	}
	switch cs.kind {
	case stateKindClip:
		return cs.player.Done()
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.done()
	case stateKindNested:
		return cs.nested.StateDone()
	default:
		return false
	}
}

func (cs *compiledState) setPlaying(playing bool) {
	if cs == nil {
		return
	}
	switch cs.kind {
	case stateKindClip:
		if playing {
			cs.player.Play()
		} else {
			cs.player.Pause()
		}
	case stateKindBlend1D, stateKindBlend2D:
		cs.blend.setPlaying(playing)
	case stateKindNested:
		if playing {
			cs.nested.Play()
		} else {
			cs.nested.Pause()
		}
	}
}

func (cs *compiledState) currentPose() *poseBuffer {
	if cs == nil {
		return nil
	}
	switch cs.kind {
	case stateKindClip:
		return cs.pose
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.pose()
	case stateKindNested:
		return cs.nested.composedPose
	default:
		return nil
	}
}

func (cs *compiledState) enter(getFloat func(string) float64, parentFloats map[string]float64, parentBools map[string]bool, playing bool) {
	cs.enterSynced(0, getFloat, parentFloats, parentBools, playing)
}

func (cs *compiledState) enterSynced(phase float64, getFloat func(string) float64, parentFloats map[string]float64, parentBools map[string]bool, playing bool) {
	if cs == nil {
		return
	}
	switch cs.kind {
	case stateKindClip:
		if phase <= 0 {
			cs.player.Restart()
		} else {
			var ph float64
			if cs.player.Loop() {
				ph = wrapUnit(phase)
			} else {
				ph = clampUnit(phase)
			}
			t := time.Duration(math.Round(ph * float64(cs.player.Length())))
			cs.player.captureTracks()
			cs.player.Seek(t)
			cs.player.Play()
		}
		if !playing {
			cs.player.Pause()
		}
	case stateKindBlend1D, stateKindBlend2D:
		cs.blend.enterSynced(phase, getFloat, playing)
	case stateKindNested:
		cs.nested.resetToEntry(parentFloats, parentBools, phase, playing)
	}
}

func (cs *compiledState) setRootMotion(target string, enabled bool) {
	if cs == nil {
		return
	}
	switch cs.kind {
	case stateKindClip:
		if enabled {
			cs.player.WithRootMotion(target)
		} else {
			cs.player.ClearRootMotion()
		}
	case stateKindBlend1D, stateKindBlend2D:
		cs.blend.setRootMotion(target, enabled)
	case stateKindNested:
		if enabled {
			cs.nested.WithRootMotion(target)
		} else {
			cs.nested.ClearRootMotion()
		}
	}
}

func (cs *compiledState) update(dt time.Duration, getFloat func(string) float64) (loopWrapped bool, rm rootMotionDelta) {
	if cs == nil || dt <= 0 {
		return false, rootMotionDelta{}
	}
	switch cs.kind {
	case stateKindClip:
		prevTime := cs.player.Time()
		length := cs.player.Length()
		if cs.player.Loop() && length > 0 && dt >= length-prevTime {
			loopWrapped = true
		}
		cs.player.Update(dt)
		rm = cs.player.consumeRootMotionDelta()
		rm.driven |= cs.player.rootMotionMask(cs.player.active)
		return loopWrapped, rm
	case stateKindBlend1D, stateKindBlend2D:
		return cs.blend.update(dt, getFloat)
	case stateKindNested:
		return cs.nested.stepNested(dt)
	default:
		return false, rootMotionDelta{}
	}
}

type compiledTransition struct {
	doc  TransitionDoc
	cond *Condition
}

func (tr *compiledTransition) waitsForEnd() bool {
	return tr.doc.OnEnd || tr.doc.Switch == "atEnd"
}

type activeXFade struct {
	fromState  *compiledState
	frozenFrom *poseBuffer
	duration   time.Duration
	elapsed    time.Duration
}

type stateMachineRunner struct {
	states      map[string]*compiledState
	transitions []compiledTransition
	entry       string
	current     string
	previous    string
	xfade       *activeXFade
	outPose     *poseBuffer

	getFloat     func(string) float64
	getBool      func(string) bool
	parentFloats map[string]float64
	parentBools  map[string]bool
	onTransition func(from, to string)
}

func (r *stateMachineRunner) activeState() *compiledState {
	if r == nil {
		return nil
	}
	return r.states[r.current]
}

func (r *stateMachineRunner) normalizedPhase() float64 {
	if cs := r.activeState(); cs != nil {
		return cs.normalizedPhase()
	}
	return 0
}

func (r *stateMachineRunner) activeDone() bool {
	if cs := r.activeState(); cs != nil {
		return cs.done()
	}
	return false
}

func (r *stateMachineRunner) isBlending() bool {
	return r != nil && r.xfade != nil
}

func (r *stateMachineRunner) blendProgress() float64 {
	if r == nil || r.xfade == nil || r.xfade.duration <= 0 {
		return 1
	}
	return clampUnit(float64(r.xfade.elapsed) / float64(r.xfade.duration))
}

func (r *stateMachineRunner) setPlaying(playing bool) {
	if r == nil {
		return
	}
	if cs := r.activeState(); cs != nil {
		cs.setPlaying(playing)
	}
	if r.xfade != nil && r.xfade.fromState != nil && r.xfade.fromState != r.activeState() {
		r.xfade.fromState.setPlaying(playing)
	}
}

func (r *stateMachineRunner) reset(phase float64, playing bool) {
	if r == nil {
		return
	}
	r.previous = ""
	r.current = r.entry
	r.xfade = nil
	if cs := r.states[r.current]; cs != nil {
		cs.enterSynced(phase, r.getFloat, r.parentFloats, r.parentBools, playing)
		r.outPose.copyFrom(cs.currentPose())
	} else {
		r.outPose.clear()
	}
}

func (r *stateMachineRunner) setState(name string, playing bool) (prev string, changed, ok bool) {
	if r == nil {
		return "", false, false
	}
	cs, exists := r.states[name]
	if !exists {
		return "", false, false
	}
	prev = r.current
	changed = name != prev
	if changed {
		r.previous = prev
	}
	r.current = name
	r.xfade = nil
	cs.enter(r.getFloat, r.parentFloats, r.parentBools, playing)
	r.outPose.copyFrom(cs.currentPose())
	return prev, changed, true
}

func (r *stateMachineRunner) evalTransitions(onlyOnEnd, loopWrapped, playing bool) bool {
	cs := r.states[r.current]
	done := cs != nil && cs.done()
	for i := range r.transitions {
		tr := &r.transitions[i]
		if tr.doc.From != AnyState && tr.doc.From != r.current {
			continue
		}
		if tr.doc.To == r.current {
			continue
		}
		if onlyOnEnd && !tr.waitsForEnd() {
			continue
		}
		if tr.doc.Switch == "atEnd" {
			if !done && !loopWrapped {
				continue
			}
		} else if tr.doc.OnEnd {
			if !done {
				continue
			}
		}
		if tr.cond != nil && !tr.cond.Eval(r.getFloat, r.getBool) {
			continue
		}
		r.executeTransition(tr, playing)
		return true
	}
	return false
}

func (r *stateMachineRunner) executeTransition(tr *compiledTransition, playing bool) {
	from := r.current
	fromState := r.states[from]
	fromPhase := 0.0
	if fromState != nil {
		fromPhase = fromState.normalizedPhase()
	}

	xfadeDur := Seconds(tr.doc.XFade)
	if xfadeDur > 0 && fromState != nil {
		var xf *activeXFade
		if r.xfade != nil {
			// Freeze the current blended pose so an interrupted crossfade never pops.
			xf = &activeXFade{
				frozenFrom: r.outPose.clone(),
				duration:   xfadeDur,
				elapsed:    0,
			}
		} else {
			xf = &activeXFade{
				fromState: fromState,
				duration:  xfadeDur,
				elapsed:   0,
			}
		}
		r.xfade = xf
	} else {
		r.xfade = nil
	}

	r.previous = from
	r.current = tr.doc.To
	if next := r.states[r.current]; next != nil {
		if tr.doc.Switch == "sync" {
			next.enterSynced(fromPhase, r.getFloat, r.parentFloats, r.parentBools, playing)
		} else {
			next.enter(r.getFloat, r.parentFloats, r.parentBools, playing)
		}
		if r.xfade != nil {
			fromPose := r.xfade.frozenFrom
			if fromPose == nil && r.xfade.fromState != nil {
				fromPose = r.xfade.fromState.currentPose()
			}
			blendTwoPoses(r.outPose, fromPose, next.currentPose(), 0)
		} else {
			r.outPose.copyFrom(next.currentPose())
		}
	}
	if r.onTransition != nil {
		r.onTransition(from, r.current)
	}
}

func (r *stateMachineRunner) setRootMotion(target string, enabled bool) {
	if r == nil {
		return
	}
	for _, cs := range r.states {
		cs.setRootMotion(target, enabled)
	}
}

func (r *stateMachineRunner) updateXFadeSegment(cs *compiledState, xf *activeXFade, dt, stepElapsed time.Duration, speedMult float64) (loopWrapped bool, rm rootMotionDelta) {
	prevElapsed := xf.elapsed
	xf.elapsed += stepElapsed
	var fromRM, toRM rootMotionDelta
	if xf.frozenFrom == nil && xf.fromState != nil && xf.fromState != cs {
		if fromScaled := scaleStateDuration(dt, xf.fromState.speed*speedMult); fromScaled > 0 {
			_, fromRM = xf.fromState.update(fromScaled, r.getFloat)
		}
	}
	if r.states[r.current] == cs && r.xfade == xf {
		if curScaled := scaleStateDuration(dt, cs.speed*speedMult); curScaled > 0 {
			loopWrapped, toRM = cs.update(curScaled, r.getFloat)
		}
	}
	w := 1.0
	if xf.duration > 0 && stepElapsed > 0 {
		end := min(prevElapsed+stepElapsed, xf.duration)
		w = clampUnit(0.5 * float64(prevElapsed+end) / float64(xf.duration))
	}
	rm = blendRootMotion(fromRM, toRM, w)
	// If a cue callback switched state mid-step via SetState, r.states[r.current] changed and already posed.
	if r.states[r.current] == cs && r.xfade == xf {
		alpha := clampUnit(float64(xf.elapsed) / float64(xf.duration))
		fromPose := xf.frozenFrom
		if fromPose == nil && xf.fromState != nil {
			fromPose = xf.fromState.currentPose()
		}
		blendTwoPoses(r.outPose, fromPose, cs.currentPose(), alpha)
		if xf.elapsed >= xf.duration {
			r.xfade = nil
		}
	}
	return loopWrapped, rm
}

func (r *stateMachineRunner) update(dt time.Duration, speedMult float64, playing bool) (loopWrapped bool, rm rootMotionDelta) {
	cs := r.states[r.current]
	if cs == nil {
		return false, rootMotionDelta{}
	}

	transitioned := r.evalTransitions(false, false, playing)
	cs = r.states[r.current]
	if cs == nil {
		return false, rootMotionDelta{}
	}

	if r.xfade != nil {
		xf := r.xfade
		stepElapsed := scaleStateDuration(dt, speedMult)
		if xf.duration > 0 && xf.elapsed < xf.duration && xf.elapsed+stepElapsed > xf.duration && speedMult > 0 {
			// Split the step cleanly at crossfade end so fromState stops advancing at xf.duration and post-crossfade motion runs at full weight 1.
			remXFade := xf.duration - xf.elapsed
			dt1 := time.Duration(math.Round(float64(remXFade) / speedMult))
			if dt1 <= 0 {
				dt1 = 1
			}
			if dt1 < dt {
				dt2 := dt - dt1
				wrap1, rm1 := r.updateXFadeSegment(cs, xf, dt1, remXFade, speedMult)
				if r.states[r.current] == cs && r.xfade == nil {
					var wrap2 bool
					var rm2 rootMotionDelta
					if curScaled := scaleStateDuration(dt2, cs.speed*speedMult); curScaled > 0 {
						wrap2, rm2 = cs.update(curScaled, r.getFloat)
					}
					if r.states[r.current] == cs {
						r.outPose.copyFrom(cs.currentPose())
					}
					loopWrapped = wrap1 || wrap2
					rm1.add(rm2)
					rm = rm1
				} else {
					loopWrapped = wrap1
					rm = rm1
				}
			} else {
				loopWrapped, rm = r.updateXFadeSegment(cs, xf, dt, stepElapsed, speedMult)
			}
		} else {
			loopWrapped, rm = r.updateXFadeSegment(cs, xf, dt, stepElapsed, speedMult)
		}
	} else {
		if curScaled := scaleStateDuration(dt, cs.speed*speedMult); curScaled > 0 {
			loopWrapped, rm = cs.update(curScaled, r.getFloat)
		}
		if r.states[r.current] == cs {
			r.outPose.copyFrom(cs.currentPose())
		}
	}

	// If the active state finished (or wrapped a loop cycle for switch: atEnd) and no transition or cue handler already switched state, take a matching end transition on this step so there is no one-step stall.
	if !transitioned && r.states[r.current] == cs && (cs.done() || loopWrapped) {
		if r.evalTransitions(true, loopWrapped, playing) {
			loopWrapped = false
		}
	}
	return loopWrapped, rm
}

type compiledLayer struct {
	name            string
	baseWeight      float64
	weightParam     string
	manualWeight    float64
	hasManualWeight bool
	mode            LayerBlendMode
	propFilter      map[string]struct{}
	targetFilter    map[string]struct{}
	runner          *stateMachineRunner
}

func (l *compiledLayer) effectiveWeight(getFloat func(string) float64) float64 {
	if l.hasManualWeight {
		return clampUnit(l.manualWeight)
	}
	if l.weightParam != "" {
		return clampUnit(getFloat(l.weightParam))
	}
	return clampUnit(l.baseWeight)
}

var _ sceneformat.AnimatorController = (*StateMachine)(nil)

// StateMachine plays a *.states.yaml sprite animation graph on deterministic gameloop.Loop fixed steps.
// The game (or editor preview) sets named float, bool and trigger parameters and calls Update(dt).
type StateMachine struct {
	// OnTransition, when set, is called synchronously whenever the base machine switches states.
	OnTransition func(from, to string)
	// OnLayerTransition, when set, is called synchronously whenever an overlay layer switches states.
	OnLayerTransition func(layer, from, to string)
	// OnEvent, when set, is called synchronously whenever an active clip crosses a named cue event.
	OnEvent func(state, event string)

	doc          *StateMachineDoc
	base         *stateMachineRunner
	layers       []*compiledLayer
	layersByName map[string]*compiledLayer
	nestedList   []*StateMachine

	compositor   *poseCompositor
	composedPose *poseBuffer
	isChild      bool

	paramTypes map[string]ParamType
	floats     map[string]float64
	bools      map[string]bool
	triggers   map[string]bool

	playing   bool
	speedMult float64

	signals         *sceneformat.Signals
	objectID        string
	updating        bool
	pendingTriggers map[string]bool

	rmEnabled          bool
	rmTarget           string
	rmDX, rmDY, rmDRot float64
	rmDriven           rootPropMask
}

// NewStateMachine validates doc, resolves every state's clip (and blend1d/blend2d samples) through clips, builds players bound via bind, and starts at doc.Entry (playing and posed at time 0).
// If doc contains nested states (StateDoc.Nested), clips may also implement StatesResolver, or callers can pass a StatesResolver explicitly via NewStateMachineWithOptions.
func NewStateMachine(doc *StateMachineDoc, clips ClipResolver, reg *sceneformat.ComponentRegistry, bind Binder) (*StateMachine, error) {
	var opts StateMachineOptions
	if sr, ok := clips.(StatesResolver); ok {
		opts.States = sr
	}
	return NewStateMachineWithOptions(doc, clips, reg, bind, opts)
}

// NewStateMachineWithOptions validates doc, resolves clips, blend spaces, overlay layers, and any nested state machines via opts.States (refusing nested cycles and excessive nesting depth), and starts at doc.Entry posed at time 0.
func NewStateMachineWithOptions(doc *StateMachineDoc, clips ClipResolver, reg *sceneformat.ComponentRegistry, bind Binder, opts StateMachineOptions) (*StateMachine, error) {
	if err := ValidateStateMachine(doc); err != nil {
		return nil, err
	}
	if clips == nil {
		return nil, errors.New("animclip: nil clip resolver")
	}
	if bind == nil {
		return nil, errors.New("animclip: nil binder")
	}
	ancestors := make(map[string]bool)
	ancestorDocs := map[*StateMachineDoc]bool{doc: true}
	var stack []string
	if opts.RootPath != "" {
		ancestors[opts.RootPath] = true
		stack = append(stack, opts.RootPath)
	}
	comp := newPoseCompositor(bind)
	sm, err := buildStateMachine(doc, clips, reg, comp, opts.States, ancestors, ancestorDocs, stack, 0, false)
	if err != nil {
		return nil, err
	}
	if opts.RootMotion || opts.RootMotionTarget != "" {
		sm.WithRootMotion(opts.RootMotionTarget)
	}
	sm.Reset()
	return sm, nil
}

func buildStateMachine(
	doc *StateMachineDoc,
	clips ClipResolver,
	reg *sceneformat.ComponentRegistry,
	comp *poseCompositor,
	statesRes StatesResolver,
	ancestors map[string]bool,
	ancestorDocs map[*StateMachineDoc]bool,
	stack []string,
	depth int,
	isChild bool,
) (*StateMachine, error) {
	cloned := doc.Clone()
	paramTypes := cloned.paramTypeMap()

	sm := &StateMachine{
		doc:          cloned,
		compositor:   comp,
		composedPose: newPoseBuffer(),
		isChild:      isChild,
		paramTypes:   paramTypes,
		floats:       make(map[string]float64),
		bools:        make(map[string]bool),
		triggers:     make(map[string]bool),
		layersByName: make(map[string]*compiledLayer, len(cloned.Layers)),
		playing:      true,
		speedMult:    1,
	}

	baseRunner, baseNested, err := buildRunner(
		cloned.States,
		cloned.Entry,
		cloned.Transitions,
		paramTypes,
		clips,
		reg,
		comp,
		statesRes,
		ancestors,
		ancestorDocs,
		stack,
		depth,
		sm.getFloat,
		sm.getBool,
		sm.floats,
		sm.bools,
		func(from, to string) {
			sm.emitTransition(from, to)
		},
		func(stateName, ev string) {
			sm.emitClipEvent(stateName, ev)
		},
	)
	if err != nil {
		return nil, err
	}
	sm.base = baseRunner
	sm.nestedList = append(sm.nestedList, baseNested...)

	for _, layerDoc := range cloned.Layers {
		layerName := layerDoc.Name
		lr, layerNested, err := buildRunner(
			layerDoc.States,
			layerDoc.Entry,
			layerDoc.Transitions,
			paramTypes,
			clips,
			reg,
			comp,
			statesRes,
			ancestors,
			ancestorDocs,
			stack,
			depth,
			sm.getFloat,
			sm.getBool,
			sm.floats,
			sm.bools,
			func(from, to string) {
				if sm.OnLayerTransition != nil {
					sm.OnLayerTransition(layerName, from, to)
				}
			},
			func(stateName, ev string) {
				sm.emitClipEvent(layerName+":"+stateName, ev)
			},
		)
		if err != nil {
			return nil, fmt.Errorf("animclip: layer %q: %w", layerName, err)
		}
		sm.nestedList = append(sm.nestedList, layerNested...)

		baseWeight := 1.0
		if layerDoc.Weight != nil {
			baseWeight = clampUnit(float64(*layerDoc.Weight))
		}
		mode := layerDoc.Mode
		if mode == "" {
			mode = LayerBlendReplace
		}
		var propFilter map[string]struct{}
		if len(layerDoc.Properties) > 0 {
			propFilter = make(map[string]struct{}, len(layerDoc.Properties))
			for _, p := range layerDoc.Properties {
				propFilter[p] = struct{}{}
			}
		}
		var targetFilter map[string]struct{}
		if len(layerDoc.Targets) > 0 {
			targetFilter = make(map[string]struct{}, len(layerDoc.Targets))
			for _, t := range layerDoc.Targets {
				targetFilter[t] = struct{}{}
			}
		}
		cl := &compiledLayer{
			name:         layerName,
			baseWeight:   baseWeight,
			weightParam:  layerDoc.WeightParam,
			mode:         mode,
			propFilter:   propFilter,
			targetFilter: targetFilter,
			runner:       lr,
		}
		sm.layers = append(sm.layers, cl)
		sm.layersByName[layerName] = cl
	}

	return sm, nil
}

func buildRunner(
	stateDocs []StateDoc,
	entry string,
	transitionDocs []TransitionDoc,
	paramTypes map[string]ParamType,
	clips ClipResolver,
	reg *sceneformat.ComponentRegistry,
	comp *poseCompositor,
	statesRes StatesResolver,
	ancestors map[string]bool,
	ancestorDocs map[*StateMachineDoc]bool,
	stack []string,
	depth int,
	getFloat func(string) float64,
	getBool func(string) bool,
	parentFloats map[string]float64,
	parentBools map[string]bool,
	onTransition func(from, to string),
	onEvent func(state, event string),
) (*stateMachineRunner, []*StateMachine, error) {
	states := make(map[string]*compiledState, len(stateDocs))
	var nestedList []*StateMachine

	for _, st := range stateDocs {
		stateName := st.Name
		spd := float64(st.Speed)
		if spd <= 0 {
			spd = 1
		}
		switch {
		case st.Blend1D != nil:
			bs, err := newBlend1DRuntime(st.Blend1D, st.Loop, clips, reg, comp, func(ev string) {
				if onEvent != nil {
					onEvent(stateName, ev)
				}
			})
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q blend1d: %w", st.Name, err)
			}
			states[st.Name] = &compiledState{kind: stateKindBlend1D, speed: spd, blend: bs}

		case st.Blend2D != nil:
			bs, err := newBlend2DRuntime(st.Blend2D, st.Loop, clips, reg, comp, func(ev string) {
				if onEvent != nil {
					onEvent(stateName, ev)
				}
			})
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q blend2d: %w", st.Name, err)
			}
			states[st.Name] = &compiledState{kind: stateKindBlend2D, speed: spd, blend: bs}

		case st.Nested != "":
			if statesRes == nil {
				return nil, nil, fmt.Errorf("animclip: state %q references nested state machine %q, which requires a StatesResolver", st.Name, st.Nested)
			}
			if ancestors[st.Nested] {
				chain := append(slices.Clone(stack), st.Nested)
				return nil, nil, fmt.Errorf("animclip: state %q: nested state machine cycle detected (%s)", st.Name, strings.Join(chain, " -> "))
			}
			if depth+1 > MaxNestedStateMachineDepth {
				return nil, nil, fmt.Errorf("animclip: state %q (%q): nested state machine depth exceeds maximum %d", st.Name, st.Nested, MaxNestedStateMachineDepth)
			}
			subDoc, err := statesRes.StateMachine(st.Nested)
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q nested %q: %w", st.Name, st.Nested, err)
			}
			if ancestorDocs[subDoc] {
				chain := append(slices.Clone(stack), st.Nested)
				return nil, nil, fmt.Errorf("animclip: state %q: nested state machine cycle detected (%s)", st.Name, strings.Join(chain, " -> "))
			}
			if err := ValidateStateMachine(subDoc); err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q nested %q: %w", st.Name, st.Nested, err)
			}
			ancestors[st.Nested] = true
			ancestorDocs[subDoc] = true
			nextStack := append(slices.Clone(stack), st.Nested)
			subSM, err := buildStateMachine(subDoc, clips, reg, comp, statesRes, ancestors, ancestorDocs, nextStack, depth+1, true)
			delete(ancestors, st.Nested)
			delete(ancestorDocs, subDoc)
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q nested %q: %w", st.Name, st.Nested, err)
			}
			subSM.OnEvent = func(subState, ev string) {
				if onEvent != nil {
					onEvent(stateName+"/"+subState, ev)
				}
			}
			nestedList = append(nestedList, subSM)
			states[st.Name] = &compiledState{kind: stateKindNested, speed: spd, nested: subSM}

		default:
			clip, err := clips.Animation(st.Clip)
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q clip %q: %w", st.Name, st.Clip, err)
			}
			buf := newPoseBuffer()
			player, err := NewPlayer(clip, reg, comp.binderFor(buf))
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: state %q clip %q: %w", st.Name, st.Clip, err)
			}
			if st.Loop != nil {
				player.SetLoop(*st.Loop)
			}
			player.OnEvent = func(ev string) {
				if onEvent != nil {
					onEvent(stateName, ev)
				}
			}
			states[st.Name] = &compiledState{kind: stateKindClip, speed: spd, player: player, pose: buf}
		}
	}

	transitions := make([]compiledTransition, len(transitionDocs))
	for i, tr := range transitionDocs {
		var cond *Condition
		if when := strings.TrimSpace(tr.When); when != "" {
			var err error
			cond, err = CompileCondition(when, paramTypes)
			if err != nil {
				return nil, nil, fmt.Errorf("animclip: transition %d (%s -> %s): %w", i, tr.From, tr.To, err)
			}
		}
		transitions[i] = compiledTransition{doc: tr, cond: cond}
	}
	// Higher priority transitions take precedence over declaration order; ties preserve declaration order.
	slices.SortStableFunc(transitions, func(a, b compiledTransition) int {
		return cmp.Compare(b.doc.Priority, a.doc.Priority)
	})

	runner := &stateMachineRunner{
		states:       states,
		transitions:  transitions,
		entry:        entry,
		outPose:      newPoseBuffer(),
		getFloat:     getFloat,
		getBool:      getBool,
		parentFloats: parentFloats,
		parentBools:  parentBools,
		onTransition: onTransition,
	}
	return runner, nestedList, nil
}

// NewAnimator builds a StateMachine for objectID in built from its built-in "animator" component, resolving the states file (and any nested state machines) via states and each state's clip via clips.
func NewAnimator(built *sceneformat.BuiltScene, objectID string, states StatesResolver, clips ClipResolver, reg *sceneformat.ComponentRegistry) (*StateMachine, error) {
	if built == nil {
		return nil, errors.New("animclip: nil built scene")
	}
	if states == nil {
		return nil, errors.New("animclip: nil states resolver")
	}
	bo := built.Object(objectID)
	if bo == nil || bo.Doc == nil {
		return nil, fmt.Errorf("animclip: scene has no object %q", objectID)
	}
	cfg, ok, err := sceneformat.ResolveAnimatorComponent(bo.Doc)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("animclip: object %q has no animator component", objectID)
	}
	if cfg.States == "" {
		return nil, fmt.Errorf("animclip: object %q animator component has empty states path", objectID)
	}
	doc, err := states.StateMachine(cfg.States)
	if err != nil {
		return nil, fmt.Errorf("animclip: object %q animator states %q: %w", objectID, cfg.States, err)
	}
	sm, err := NewStateMachineWithOptions(doc, clips, reg, BindScene(built, objectID), StateMachineOptions{
		States:   states,
		RootPath: cfg.States,
	})
	if err != nil {
		return nil, err
	}
	if cfg.Speed >= 0 {
		sm.SetSpeed(cfg.Speed)
	}
	if cfg.StartClip != "" {
		if !sm.SetState(cfg.StartClip) {
			// Also allow StartClip to match a state's clip path.
			matched := false
			for _, st := range doc.States {
				if st.Clip == cfg.StartClip {
					sm.SetState(st.Name)
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("animclip: object %q animator startClip %q matches no state or clip in %q", objectID, cfg.StartClip, cfg.States)
			}
		}
	}
	if !cfg.AutoPlay {
		sm.Pause()
	}
	built.SetAnimator(objectID, sm)
	return sm, nil
}

// Connect wires sm to signals for objectID:
//   - registers sm on signals (signals.BindAnimator) so the built-in "animator" component's setState and trigger handlers drive sm;
//   - emits "animator.stateChanged" with sceneformat.AnimatorStateChangedEvent{ObjectID, From, To} on every state transition;
//   - emits "animator.clipEvent" with sceneformat.AnimatorClipEvent{ObjectID, State, Name} whenever the active clip crosses a named cue event.
//
// Connect does not overwrite sm.OnTransition or sm.OnEvent; both Go callbacks and scene signals fire together.
func Connect(sm *StateMachine, signals *sceneformat.Signals, objectID string) error {
	if sm == nil {
		return errors.New("animclip: nil state machine")
	}
	if signals == nil {
		return errors.New("animclip: nil signals")
	}
	if objectID == "" {
		return errors.New("animclip: empty object ID")
	}
	if err := signals.BindAnimator(objectID, sm); err != nil {
		return err
	}
	if sm.signals != nil && (sm.signals != signals || sm.objectID != objectID) {
		if sm.signals.Animator(sm.objectID) == sm {
			_ = sm.signals.BindAnimator(sm.objectID, nil)
		}
	}
	sm.signals = signals
	sm.objectID = objectID
	return nil
}

// Doc returns a copy of the StateMachineDoc this player runs.
func (sm *StateMachine) Doc() *StateMachineDoc { return sm.doc.Clone() }

// State returns the name of the currently active state on the base layer.
func (sm *StateMachine) State() string { return sm.base.current }

// PreviousState returns the name of the state active before the last transition on the base layer, or "" before any transition has fired.
func (sm *StateMachine) PreviousState() string { return sm.base.previous }

// IsBlending reports whether the base layer is currently executing a crossfade transition.
func (sm *StateMachine) IsBlending() bool { return sm.base.isBlending() }

// BlendProgress returns the base layer's normalized crossfade progress in [0, 1], or 1 when not crossfading.
func (sm *StateMachine) BlendProgress() float64 { return sm.base.blendProgress() }

// NestedMachine returns the active nested *StateMachine when the current base state is a nested state, or nil otherwise.
func (sm *StateMachine) NestedMachine() *StateMachine {
	if cs := sm.base.activeState(); cs != nil && cs.kind == stateKindNested {
		return cs.nested
	}
	return nil
}

// ActiveStatePath returns the active state path joined with "/" through any nested sub-machines (for example "combat/strike", or "idle" for a non-nested state).
func (sm *StateMachine) ActiveStatePath() string {
	cur := sm.State()
	if sub := sm.NestedMachine(); sub != nil {
		if subPath := sub.ActiveStatePath(); subPath != "" {
			return cur + "/" + subPath
		}
	}
	return cur
}

// LayerCount returns the number of overlay layers declared in the state machine.
func (sm *StateMachine) LayerCount() int { return len(sm.layers) }

// LayerNames returns the overlay layer names in declaration order.
func (sm *StateMachine) LayerNames() []string {
	if len(sm.layers) == 0 {
		return nil
	}
	out := make([]string, len(sm.layers))
	for i, l := range sm.layers {
		out[i] = l.name
	}
	return out
}

// LayerState returns the currently active state of the named overlay layer, or "" when no such layer exists.
func (sm *StateMachine) LayerState(layer string) string {
	if l := sm.layersByName[layer]; l != nil {
		return l.runner.current
	}
	return ""
}

// SetLayerState immediately switches the named overlay layer to state, re-composites, and flushes before emitting OnLayerTransition. Returns false when layer or state does not exist.
func (sm *StateMachine) SetLayerState(layer, state string) bool {
	l := sm.layersByName[layer]
	if l == nil {
		return false
	}
	prev, changed, ok := l.runner.setState(state, sm.playing)
	if !ok {
		return false
	}
	sm.composeAndFlush()
	if changed && sm.OnLayerTransition != nil {
		sm.OnLayerTransition(layer, prev, state)
	}
	return true
}

// LayerWeight returns the effective blend weight in [0, 1] of the named overlay layer, or 0 when absent.
func (sm *StateMachine) LayerWeight(layer string) float64 {
	if l := sm.layersByName[layer]; l != nil {
		return l.effectiveWeight(sm.getFloat)
	}
	return 0
}

// SetLayerWeight overrides the runtime blend weight (clamped to [0, 1]) of the named overlay layer and re-composites. Non-finite values and unknown layer names are ignored.
func (sm *StateMachine) SetLayerWeight(layer string, weight float64) {
	l := sm.layersByName[layer]
	if l == nil || math.IsNaN(weight) || math.IsInf(weight, 0) {
		return
	}
	l.manualWeight = clampUnit(weight)
	l.hasManualWeight = true
	sm.composeAndFlush()
}

// ActivePlayer returns the clip Player of the currently active state (or dominant sample / active nested clip), or nil.
func (sm *StateMachine) ActivePlayer() *Player {
	if cs := sm.base.activeState(); cs != nil {
		return cs.activePlayer()
	}
	return nil
}

// StateTime returns the active clip's current playback time.
func (sm *StateMachine) StateTime() time.Duration {
	if cs := sm.base.activeState(); cs != nil {
		return cs.stateTime()
	}
	return 0
}

// StateLength returns the active clip's total length.
func (sm *StateMachine) StateLength() time.Duration {
	if cs := sm.base.activeState(); cs != nil {
		return cs.stateLength()
	}
	return 0
}

// StateDone reports whether the active non-looping state (including a nested sub-machine that reached a terminal finished state) has played to its end.
func (sm *StateMachine) StateDone() bool {
	if sm.base.isBlending() {
		return false
	}
	return sm.base.activeDone()
}

// Playing reports whether playback advances on Update.
func (sm *StateMachine) Playing() bool { return sm.playing }

// Play resumes fixed-step playback on the base machine and all layers.
func (sm *StateMachine) Play() {
	sm.playing = true
	sm.base.setPlaying(true)
	for _, l := range sm.layers {
		l.runner.setPlaying(true)
	}
}

// Pause halts playback at the current state and time on the base machine and all layers.
func (sm *StateMachine) Pause() {
	sm.playing = false
	sm.base.setPlaying(false)
	for _, l := range sm.layers {
		l.runner.setPlaying(false)
	}
}

// SetSpeed sets the global playback speed multiplier (>= 0).
func (sm *StateMachine) SetSpeed(speed float64) {
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed < 0 {
		return
	}
	sm.speedMult = speed
}

// Speed returns the global playback speed multiplier.
func (sm *StateMachine) Speed() float64 { return sm.speedMult }

// WithRootMotion enables 2D root-motion delta extraction for target across all states, blend spaces, crossfades, overlay layers, and nested sub-machines. While enabled, direct writes to target's x, y, and rotation are suppressed during flush and Update accumulates step-size-independent deltas retrievable with ConsumeRootMotion. It resets any pending unconsumed delta and returns sm for chaining.
func (sm *StateMachine) WithRootMotion(target string) *StateMachine {
	if sm == nil {
		return nil
	}
	sm.rmEnabled = true
	sm.rmTarget = target
	sm.rmDX, sm.rmDY, sm.rmDRot = 0, 0, 0
	sm.rmDriven = 0
	if !sm.isChild && sm.compositor != nil {
		sm.compositor.setRootMotion(target, true)
	}
	sm.base.setRootMotion(target, true)
	for _, l := range sm.layers {
		l.runner.setRootMotion(target, true)
	}
	return sm
}

// ClearRootMotion disables 2D root-motion extraction on sm and resets any pending unconsumed delta.
func (sm *StateMachine) ClearRootMotion() {
	if sm == nil {
		return
	}
	sm.rmEnabled = false
	sm.rmTarget = ""
	sm.rmDX, sm.rmDY, sm.rmDRot = 0, 0, 0
	sm.rmDriven = 0
	if !sm.isChild && sm.compositor != nil {
		sm.compositor.setRootMotion("", false)
	}
	sm.base.setRootMotion("", false)
	for _, l := range sm.layers {
		l.runner.setRootMotion("", false)
	}
}

// RootMotionTarget reports the configured root-motion target and whether root-motion extraction is currently enabled on sm.
func (sm *StateMachine) RootMotionTarget() (target string, enabled bool) {
	if sm == nil || !sm.rmEnabled {
		return "", false
	}
	return sm.rmTarget, true
}

// ConsumeRootMotion returns the accumulated 2D root-motion delta (dx, dy, dRot) extracted since the last call and resets the accumulator to zero.
func (sm *StateMachine) ConsumeRootMotion() (dx, dy, dRot float64) {
	d := sm.consumeRootMotionDelta()
	return d.dx, d.dy, d.dRot
}

func (sm *StateMachine) consumeRootMotionDelta() rootMotionDelta {
	if sm == nil {
		return rootMotionDelta{}
	}
	d := rootMotionDelta{
		dx:     sm.rmDX,
		dy:     sm.rmDY,
		dRot:   sm.rmDRot,
		driven: sm.rmDriven,
	}
	sm.rmDX, sm.rmDY, sm.rmDRot = 0, 0, 0
	sm.rmDriven = 0
	return d
}

// PeekRootMotion returns the accumulated 2D root-motion delta (dx, dy, dRot) without clearing it.
func (sm *StateMachine) PeekRootMotion() (dx, dy, dRot float64) {
	if sm == nil {
		return 0, 0, 0
	}
	return sm.rmDX, sm.rmDY, sm.rmDRot
}

// Reset restores all parameters to their defaults, clears triggers, resets all overlay layers and nested machines, re-enters doc.Entry and poses frame 0.
func (sm *StateMachine) Reset() {
	sm.initDefaultParams()
	for _, l := range sm.layers {
		l.hasManualWeight = false
		l.manualWeight = 0
	}
	sm.base.reset(0, sm.playing)
	for _, l := range sm.layers {
		l.runner.reset(0, sm.playing)
	}
	sm.composeAndFlush()
}

func (sm *StateMachine) initDefaultParams() {
	clear(sm.floats)
	clear(sm.bools)
	clear(sm.triggers)
	clear(sm.pendingTriggers)
	for _, p := range sm.doc.Parameters {
		switch p.Type {
		case ParamFloat:
			if v, ok := toFloat64(p.Default); ok {
				sm.floats[p.Name] = v
			} else {
				sm.floats[p.Name] = 0
			}
		case ParamBool:
			if v, ok := p.Default.(bool); ok {
				sm.bools[p.Name] = v
			} else {
				sm.bools[p.Name] = false
			}
		case ParamTrigger:
			sm.triggers[p.Name] = false
		}
	}
}

func (sm *StateMachine) resetToEntry(parentFloats map[string]float64, parentBools map[string]bool, phase float64, playing bool) {
	sm.playing = playing
	sm.initDefaultParams()
	for k, v := range parentFloats {
		if sm.paramTypes[k] == ParamFloat {
			sm.floats[k] = v
		}
	}
	for k, v := range parentBools {
		if sm.paramTypes[k] == ParamBool {
			sm.bools[k] = v
		}
	}
	for _, l := range sm.layers {
		l.hasManualWeight = false
		l.manualWeight = 0
	}
	sm.base.reset(phase, playing)
	for _, l := range sm.layers {
		l.runner.reset(phase, playing)
	}
	sm.composePose()
}

// SetState switches immediately to state name on the base layer, cancelling any active crossfade, restarting its state from time 0 and posing frame 0 before emitting OnTransition and any connected "animator.stateChanged" signal.
// Returns false when name is not a state in the base machine.
func (sm *StateMachine) SetState(name string) bool {
	prev, changed, ok := sm.base.setState(name, sm.playing)
	if !ok {
		return false
	}
	sm.composeAndFlush()
	if changed {
		sm.emitTransition(prev, name)
	}
	return true
}

// SetFloat sets a declared float parameter to v (forwarding to nested sub-machines that declare the same parameter). Non-finite values and unknown/non-float names are ignored.
func (sm *StateMachine) SetFloat(name string, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	if sm.paramTypes[name] == ParamFloat {
		sm.floats[name] = v
	}
	for _, sub := range sm.nestedList {
		sub.SetFloat(name, v)
	}
}

// Float returns the current value of float parameter name, or 0 when unset.
func (sm *StateMachine) Float(name string) float64 { return sm.floats[name] }

// SetBool sets a declared bool parameter to v (forwarding to nested sub-machines that declare the same parameter). Unknown/non-bool names are ignored.
func (sm *StateMachine) SetBool(name string, v bool) {
	if sm.paramTypes[name] == ParamBool {
		sm.bools[name] = v
	}
	for _, sub := range sm.nestedList {
		sub.SetBool(name, v)
	}
}

// Bool returns the current value of bool or trigger parameter name.
func (sm *StateMachine) Bool(name string) bool {
	if sm.paramTypes[name] == ParamTrigger {
		return sm.triggers[name]
	}
	return sm.bools[name]
}

// Trigger pulses a declared trigger parameter for the next Update step (forwarding to nested sub-machines that declare the same trigger).
func (sm *StateMachine) Trigger(name string) {
	if sm.paramTypes[name] == ParamTrigger {
		sm.triggers[name] = true
		if sm.updating {
			if sm.pendingTriggers == nil {
				sm.pendingTriggers = make(map[string]bool)
			}
			sm.pendingTriggers[name] = true
		}
	}
	for _, sub := range sm.nestedList {
		sub.Trigger(name)
	}
}

// ResetTrigger clears a latched trigger parameter before Update consumes it.
func (sm *StateMachine) ResetTrigger(name string) {
	if sm.paramTypes[name] == ParamTrigger {
		sm.triggers[name] = false
		delete(sm.pendingTriggers, name)
	}
	for _, sub := range sm.nestedList {
		sub.ResetTrigger(name)
	}
}

// Params returns a snapshot map of all declared parameters and their current values.
func (sm *StateMachine) Params() map[string]any {
	out := make(map[string]any, len(sm.paramTypes))
	for name, pt := range sm.paramTypes {
		switch pt {
		case ParamFloat:
			out[name] = sm.floats[name]
		case ParamBool:
			out[name] = sm.bools[name]
		case ParamTrigger:
			out[name] = sm.triggers[name]
		}
	}
	return out
}

// Update advances the state machine by one fixed step dt: evaluates transitions ordered by descending priority, advances active clips, blend spaces, crossfades, nested sub-machines, and overlay layers, composites and flushes the final pose, checks end transitions, and resets trigger pulses at step end.
func (sm *StateMachine) Update(dt time.Duration) {
	if !sm.playing || dt <= 0 {
		return
	}
	sm.stepInternal(dt)
	sm.composeAndFlush()
}

func (sm *StateMachine) stepNested(dt time.Duration) (bool, rootMotionDelta) {
	if !sm.playing || dt <= 0 {
		return false, rootMotionDelta{}
	}
	wrapped := sm.stepInternal(dt)
	sm.composePose()
	return wrapped, sm.consumeRootMotionDelta()
}

func (sm *StateMachine) stepInternal(dt time.Duration) (baseLoopWrapped bool) {
	sm.updating = true
	defer func() {
		sm.updating = false
		sm.clearTriggers()
		for k := range sm.pendingTriggers {
			sm.triggers[k] = true
		}
		clear(sm.pendingTriggers)
		// Clear triggers on inactive nested sub-machines (across both base and overlay layers) so unused pulses do not linger across steps.
		if len(sm.nestedList) > 0 {
			activeNested := make(map[*StateMachine]bool, 1+len(sm.layers))
			markActiveNested(sm.base, activeNested)
			for _, l := range sm.layers {
				markActiveNested(l.runner, activeNested)
			}
			for _, sub := range sm.nestedList {
				if !activeNested[sub] {
					sub.clearTriggersRecursive()
				}
			}
		}
	}()

	var totalRM rootMotionDelta
	baseLoopWrapped, totalRM = sm.base.update(dt, sm.speedMult, sm.playing)
	for _, l := range sm.layers {
		_, layerRM := l.runner.update(dt, sm.speedMult, sm.playing)
		if !sm.rmEnabled {
			continue
		}
		w := l.effectiveWeight(sm.getFloat)
		if w <= 0 {
			continue
		}
		if len(l.targetFilter) > 0 {
			selfID := ""
			if sm.compositor != nil {
				selfID = sm.compositor.selfID
			}
			matched := false
			for t := range l.targetFilter {
				if matchRootMotionTarget(t, selfID, sm.rmTarget) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		applyAxis := func(base, layer float64, prop string, mask rootPropMask) float64 {
			if len(l.propFilter) > 0 {
				if _, ok := l.propFilter[prop]; !ok {
					return base
				}
			}
			if l.mode == LayerBlendAdditive {
				if layerRM.driven&mask != 0 {
					totalRM.driven |= mask
				}
				return base + layer*w
			}
			if layerRM.driven&mask == 0 {
				return base
			}
			totalRM.driven |= mask
			return base + (layer-base)*w
		}
		totalRM.dx = applyAxis(totalRM.dx, layerRM.dx, "x", rootPropX)
		totalRM.dy = applyAxis(totalRM.dy, layerRM.dy, "y", rootPropY)
		totalRM.dRot = applyAxis(totalRM.dRot, layerRM.dRot, "rotation", rootPropRot)
	}
	if sm.rmEnabled {
		sm.rmDX += totalRM.dx
		sm.rmDY += totalRM.dy
		sm.rmDRot += totalRM.dRot
		sm.rmDriven |= totalRM.driven
	}
	return baseLoopWrapped
}

func markActiveNested(r *stateMachineRunner, active map[*StateMachine]bool) {
	if r == nil {
		return
	}
	if cs := r.activeState(); cs != nil && cs.kind == stateKindNested && cs.nested != nil {
		active[cs.nested] = true
	}
	if r.xfade != nil && r.xfade.fromState != nil && r.xfade.fromState.kind == stateKindNested && r.xfade.fromState.nested != nil {
		active[r.xfade.fromState.nested] = true
	}
}

func (sm *StateMachine) clearTriggersRecursive() {
	sm.clearTriggers()
	clear(sm.pendingTriggers)
	for _, sub := range sm.nestedList {
		sub.clearTriggersRecursive()
	}
}

func (sm *StateMachine) composePose() {
	sm.composedPose.copyFrom(sm.base.outPose)
	for _, l := range sm.layers {
		w := l.effectiveWeight(sm.getFloat)
		if w <= 0 {
			continue
		}
		applyLayerPose(sm.composedPose, l.runner.outPose, w, l.mode, l.propFilter, l.targetFilter)
	}
}

func (sm *StateMachine) composeAndFlush() {
	sm.composePose()
	if !sm.isChild && sm.compositor != nil {
		sm.compositor.flush(sm.composedPose)
	}
}

func (sm *StateMachine) emitTransition(from, to string) {
	if sm.OnTransition != nil {
		sm.OnTransition(from, to)
	}
	if sm.signals != nil && sm.objectID != "" {
		_ = sm.signals.Emit(sm.objectID, sceneformat.AnimatorComponentName+"."+sceneformat.AnimatorEventStateChanged, sceneformat.AnimatorStateChangedEvent{
			ObjectID: sm.objectID,
			From:     from,
			To:       to,
		})
	}
}

func (sm *StateMachine) emitClipEvent(state, event string) {
	if sm.OnEvent != nil {
		sm.OnEvent(state, event)
	}
	if sm.signals != nil && sm.objectID != "" {
		_ = sm.signals.Emit(sm.objectID, sceneformat.AnimatorComponentName+"."+sceneformat.AnimatorEventClipEvent, sceneformat.AnimatorClipEvent{
			ObjectID: sm.objectID,
			State:    state,
			Name:     event,
		})
	}
}

func (sm *StateMachine) getFloat(name string) float64 { return sm.floats[name] }

func (sm *StateMachine) getBool(name string) bool {
	if sm.paramTypes[name] == ParamTrigger {
		return sm.triggers[name]
	}
	return sm.bools[name]
}

func (sm *StateMachine) clearTriggers() {
	for k := range maps.Keys(sm.triggers) {
		sm.triggers[k] = false
	}
}

func scaleStateDuration(dt time.Duration, factor float64) time.Duration {
	if dt <= 0 || math.IsNaN(factor) || math.IsInf(factor, 0) || factor <= 0 {
		return 0
	}
	scaledF := math.Round(float64(dt) * factor)
	if scaledF >= float64(math.MaxInt64) {
		return time.Duration(math.MaxInt64)
	}
	if scaledF <= 0 {
		return 0
	}
	return time.Duration(scaledF)
}

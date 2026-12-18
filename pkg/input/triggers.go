package input

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// TriggerKind names the step-based action trigger a binding may request.
type TriggerKind string

const (
	// TriggerHold fires once the binding has been held for TimeMillis.
	TriggerHold TriggerKind = "hold"
	// TriggerTap fires when the binding is released within TimeMillis of being pressed.
	TriggerTap TriggerKind = "tap"
	// TriggerDoubleTap fires on a second tap within IntervalMillis of the first.
	TriggerDoubleTap TriggerKind = "doubleTap"
	// TriggerChord fires while the binding is held together with the action named by With.
	TriggerChord TriggerKind = "chord"
	// TriggerRepeat fires on press and then every IntervalMillis while the binding is held.
	TriggerRepeat TriggerKind = "repeat"
)

const (
	// DefaultHoldTimeMillis is the hold duration in milliseconds used when TriggerHold leaves TimeMillis at 0.
	DefaultHoldTimeMillis = 500
	// DefaultTapTimeMillis is the maximum tap duration in milliseconds used when TriggerTap or TriggerDoubleTap leaves TimeMillis at 0.
	DefaultTapTimeMillis = 200
	// DefaultDoubleTapIntervalMillis is the window in milliseconds between the first and second tap used when TriggerDoubleTap leaves IntervalMillis at 0.
	DefaultDoubleTapIntervalMillis = 300
)

// TriggerSpec is the serializable trigger portion of a binding, evaluated on fixed steps by Actions.Step.
type TriggerSpec struct {
	// Kind is the trigger kind.
	Kind TriggerKind `yaml:"kind"`
	// TimeMillis is the hold duration, maximum tap duration, or optional repeat initial delay in milliseconds.
	TimeMillis int `yaml:"time,omitempty"`
	// IntervalMillis is the double-tap window or repeat interval in milliseconds.
	IntervalMillis int `yaml:"interval,omitempty"`
	// With names the other action a chord requires.
	With string `yaml:"with,omitempty"`
}

// Validate checks trigger vocabulary and duration fields.
func (t TriggerSpec) Validate() error {
	switch t.Kind {
	case TriggerHold, TriggerTap, TriggerDoubleTap, TriggerChord, TriggerRepeat:
	default:
		return fmt.Errorf("input: unknown trigger %q", t.Kind)
	}
	if t.TimeMillis < 0 || t.IntervalMillis < 0 {
		return fmt.Errorf("input: trigger durations cannot be negative")
	}
	if t.Kind == TriggerChord && t.With == "" {
		return fmt.Errorf("input: chord trigger requires with")
	}
	if t.Kind == TriggerRepeat && t.IntervalMillis <= 0 {
		return fmt.Errorf("input: repeat trigger requires a positive interval")
	}
	return nil
}

// ActionPhase reports the fixed-step trigger lifecycle phase of an action on the current step.
type ActionPhase uint8

const (
	// PhaseNone means the action is inactive and did not transition on this step.
	PhaseNone ActionPhase = iota
	// PhaseStarted means trigger evaluation started on this step (not yet triggered).
	PhaseStarted
	// PhaseOngoing means trigger evaluation is still in progress on this step.
	PhaseOngoing
	// PhaseTriggered means the action fired on this step.
	PhaseTriggered
	// PhaseCompleted means the action finished after triggering.
	PhaseCompleted
	// PhaseCanceled means trigger evaluation stopped before firing.
	PhaseCanceled
)

// String returns the canonical lowercase phase name ("none", "started", "ongoing", "triggered", "completed", "canceled").
func (p ActionPhase) String() string {
	switch p {
	case PhaseStarted:
		return "started"
	case PhaseOngoing:
		return "ongoing"
	case PhaseTriggered:
		return "triggered"
	case PhaseCompleted:
		return "completed"
	case PhaseCanceled:
		return "canceled"
	default:
		return "none"
	}
}

// ActionBinding pairs a physical Input with an optional fixed-step TriggerSpec and Modifiers.
type ActionBinding struct {
	// Input is the physical input that drives this binding.
	Input Input
	// Trigger, when non-nil, evaluates hold, tap, doubleTap, chord or repeat behavior on fixed steps.
	Trigger *TriggerSpec
	// Modifiers transform the binding's evaluated value in order.
	Modifiers []Modifier
}

func cloneActionBinding(b ActionBinding) ActionBinding {
	out := ActionBinding{Input: normalizeInput(b.Input)}
	if b.Trigger != nil {
		cp := *b.Trigger
		out.Trigger = &cp
	}
	if len(b.Modifiers) > 0 {
		out.Modifiers = slices.Clone(b.Modifiers)
	}
	return out
}

func cloneActionBindings(list []ActionBinding) []ActionBinding {
	if len(list) == 0 {
		return nil
	}
	out := make([]ActionBinding, len(list))
	for i, b := range list {
		out[i] = cloneActionBinding(b)
	}
	return out
}

func equalActionBinding(a, b ActionBinding) bool {
	if a.Input != b.Input {
		return false
	}
	if (a.Trigger == nil) != (b.Trigger == nil) {
		return false
	}
	if a.Trigger != nil && *a.Trigger != *b.Trigger {
		return false
	}
	return slices.Equal(a.Modifiers, b.Modifiers)
}

func actionBindingHasMeta(list []ActionBinding) bool {
	for _, b := range list {
		if b.Trigger != nil || len(b.Modifiers) > 0 {
			return true
		}
	}
	return false
}

// BindAction binds name to bindings with optional fixed-step triggers and value modifiers, replacing any previous base bindings for name. Calling BindAction with no bindings unbinds name.
func (a *Actions) BindAction(name string, bindings ...ActionBinding) {
	if a == nil {
		return
	}
	if len(bindings) == 0 {
		a.Unbind(name)
		return
	}
	if a.bindings == nil {
		a.bindings = make(map[string][]Input)
	}
	cloned := cloneActionBindings(bindings)
	inputs := make([]Input, len(cloned))
	for i, b := range cloned {
		inputs[i] = b.Input
	}
	a.bindings[name] = inputs
	if actionBindingHasMeta(cloned) {
		if a.bindingMeta == nil {
			a.bindingMeta = make(map[string][]ActionBinding)
		}
		a.bindingMeta[name] = cloned
	} else {
		delete(a.bindingMeta, name)
	}
	delete(a.unboundActions, name)
	a.rebuildLive()
	if a.rawActive == nil {
		a.rawActive = make(map[string]bool)
	}
	a.rawActive[name] = a.activeNow(name)
	delete(a.latched, name)
}

// ActionBindings returns a deep copy of the base bindings (including triggers and modifiers) bound to name with Bind or BindAction, or nil if name is unbound. Context bindings are not included; use ContextActionBindings for those.
func (a *Actions) ActionBindings(name string) []ActionBinding {
	if a == nil {
		return nil
	}
	if meta := a.bindingMeta[name]; len(meta) > 0 {
		return cloneActionBindings(meta)
	}
	in := a.bindings[name]
	if len(in) == 0 {
		return nil
	}
	out := make([]ActionBinding, len(in))
	for i, v := range in {
		out[i] = ActionBinding{Input: v}
	}
	return out
}

// Phase returns the trigger lifecycle phase of action name for the current step.
//
// For actions without triggers, Phase returns PhaseTriggered while Pressed, PhaseCompleted on JustReleased, and PhaseNone otherwise.
func (a *Actions) Phase(name string) ActionPhase {
	if a == nil || name == "" {
		return PhaseNone
	}
	if a.phases != nil {
		if p, ok := a.phases[name]; ok {
			return p
		}
	}
	if a.curr[name] {
		return PhaseTriggered
	}
	if a.prev[name] {
		return PhaseCompleted
	}
	return PhaseNone
}

const (
	dtIdle uint8 = iota
	dtFirstHold
	dtWaitSecond
	dtSecondHold
	dtCompleted
	dtCanceledHold
)

type bindingTriggerState struct {
	wasHeld        bool
	heldSteps      int
	waitSteps      int
	triggered      bool
	exceeded       bool
	tapFired       bool
	dtState        uint8
	repeatNext     int
	activeThisStep bool
}

func phasePriority(p ActionPhase) uint8 {
	switch p {
	case PhaseTriggered:
		return 5
	case PhaseStarted:
		return 4
	case PhaseOngoing:
		return 3
	case PhaseCompleted:
		return 2
	case PhaseCanceled:
		return 1
	default:
		return 0
	}
}

func mergePhase(a, b ActionPhase) ActionPhase {
	if phasePriority(b) > phasePriority(a) {
		return b
	}
	return a
}

func satAdd(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

func millisToSteps(ms, rate int) int {
	if ms <= 0 {
		return 0
	}
	maxMillis := int64(math.MaxInt64 / int64(time.Millisecond))
	if int64(ms) > maxMillis {
		return math.MaxInt
	}
	return durationToSteps(time.Duration(ms)*time.Millisecond, rate)
}

// rebuildTriggerState recomputes liveActionBindings, topological evaluation order, chord cycle detection, and preallocated trigger state buffers.
func (a *Actions) rebuildTriggerState(liveMeta map[string][]ActionBinding) {
	a.liveActionBindings = liveMeta
	a.hasTriggers = false
	a.hasModifiers = false
	for _, list := range liveMeta {
		for _, b := range list {
			if b.Trigger != nil {
				a.hasTriggers = true
			}
			if len(b.Modifiers) > 0 {
				a.hasModifiers = true
			}
		}
	}
	if !a.hasTriggers && !a.hasModifiers {
		a.triggerOrder = nil
		a.chordCycle = nil
		a.triggerState = nil
		a.bindingRaw = nil
		a.bindingLatched = nil
		return
	}

	// Build chord adjacency and detect cycles symmetrically so every participant in a cycle fails closed.
	names := slices.Sorted(maps.Keys(liveMeta))
	deps := make(map[string][]string, len(names))
	for _, name := range names {
		for _, b := range liveMeta[name] {
			if b.Trigger != nil && b.Trigger.Kind == TriggerChord && b.Trigger.With != "" {
				if !slices.Contains(deps[name], b.Trigger.With) {
					deps[name] = append(deps[name], b.Trigger.With)
				}
			}
		}
	}

	clear(a.chordCycle)
	for _, start := range names {
		if chordCanReach(start, start, deps) {
			if a.chordCycle == nil {
				a.chordCycle = make(map[string]bool)
			}
			a.chordCycle[start] = true
		}
	}

	// Deterministic topological order: chord targets evaluated before dependents.
	order := a.triggerOrder[:0]
	visited := make(map[string]uint8, len(names))
	var visit func(name string)
	visit = func(name string) {
		if visited[name] != 0 {
			return
		}
		visited[name] = 1
		for _, dep := range deps[name] {
			if _, exists := liveMeta[dep]; exists {
				visit(dep)
			}
		}
		visited[name] = 2
		order = append(order, name)
	}
	for _, name := range names {
		visit(name)
	}
	a.triggerOrder = order

	// Resize per-action binding state slices, resetting state when an action's binding list changed.
	if a.triggerState == nil {
		a.triggerState = make(map[string][]bindingTriggerState, len(names))
	}
	if a.bindingRaw == nil {
		a.bindingRaw = make(map[string][]bool, len(names))
	}
	if a.bindingLatched == nil {
		a.bindingLatched = make(map[string][]bool, len(names))
	}
	for name := range a.triggerState {
		if _, ok := liveMeta[name]; !ok {
			delete(a.triggerState, name)
			delete(a.bindingRaw, name)
			delete(a.bindingLatched, name)
		}
	}
	for _, name := range names {
		list := liveMeta[name]
		n := len(list)
		if len(a.triggerState[name]) != n {
			a.triggerState[name] = make([]bindingTriggerState, n)
		} else {
			clear(a.triggerState[name])
		}
		raw := make([]bool, n)
		for i, b := range list {
			raw[i] = a.inputActive(b.Input)
		}
		a.bindingRaw[name] = raw
		a.bindingLatched[name] = make([]bool, n)
	}
	if a.phases == nil {
		a.phases = make(map[string]ActionPhase, len(names))
	} else {
		clear(a.phases)
	}
}

func chordCanReach(from, target string, deps map[string][]string) bool {
	if len(deps[from]) == 0 {
		return false
	}
	seen := make(map[string]bool)
	stack := append([]string(nil), deps[from]...)
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == target {
			return true
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		stack = append(stack, deps[cur]...)
	}
	return false
}

func (a *Actions) resetTriggerState() {
	clear(a.phases)
	for _, states := range a.triggerState {
		clear(states)
	}
	for _, raw := range a.bindingRaw {
		clear(raw)
	}
	for _, latched := range a.bindingLatched {
		clear(latched)
	}
}

func (a *Actions) syncBindingRaw() bool {
	changed := false
	for name, list := range a.liveActionBindings {
		raw := a.bindingRaw[name]
		latched := a.bindingLatched[name]
		for i, b := range list {
			now := a.inputActive(b.Input)
			if i < len(raw) {
				was := raw[i]
				if now != was {
					changed = true
				}
				if now && !was && i < len(latched) {
					latched[i] = true
				}
				raw[i] = now
			}
		}
	}
	return changed
}

// stepTriggers evaluates all live actions with fixed-step trigger state machines, populating a.curr, a.stepLatched and a.phases without heap allocations on the steady-state path.
func (a *Actions) stepTriggers() {
	rate := a.StepRate()
	if a.curr == nil && (len(a.triggerOrder) > 0 || len(a.latched) > 0 || len(a.pads) > 0 || len(a.injectedHeld) > 0) {
		a.curr = make(map[string]bool, len(a.triggerOrder)+len(a.latched)+len(a.injectedHeld))
	}
	if a.phases == nil && (len(a.triggerOrder) > 0 || len(a.latched) > 0 || len(a.pads) > 0 || len(a.injectedHeld) > 0) {
		a.phases = make(map[string]ActionPhase, len(a.triggerOrder)+len(a.latched)+len(a.injectedHeld))
	}
	clear(a.phases)

	// Populate unbound virtual pad actions, injected holds and direct latches before Pass 1 so chord triggers targeting unbound actions see their state on the same step.
	for _, pad := range a.pads {
		pad.eachAction(func(name string) {
			if name == "" {
				return
			}
			if _, bound := a.liveActionBindings[name]; bound {
				return
			}
			now := a.padPressed(name)
			if a.rawActive != nil {
				a.rawActive[name] = now
			}
			if now || a.latched[name] {
				a.curr[name] = true
				a.phases[name] = PhaseTriggered
			} else if a.prev[name] {
				a.phases[name] = PhaseCompleted
			}
		})
		pad.eachAxis(a.recordPadAxis)
	}
	for name, held := range a.injectedHeld {
		if _, bound := a.liveActionBindings[name]; bound {
			continue
		}
		if held {
			a.curr[name] = true
			a.phases[name] = PhaseTriggered
		} else if a.prev[name] && a.phases[name] == PhaseNone {
			a.phases[name] = PhaseCompleted
		}
	}
	if len(a.latched) > 0 {
		for name, ok := range a.latched {
			if !ok {
				continue
			}
			if _, bound := a.liveActionBindings[name]; bound {
				continue
			}
			if a.stepLatched == nil {
				a.stepLatched = make(map[string]bool, len(a.latched))
			}
			a.curr[name] = true
			a.stepLatched[name] = true
			a.phases[name] = PhaseTriggered
		}
	}

	// Pass 1: evaluate actions in topological order so chord targets are resolved before dependents.
	for _, name := range a.triggerOrder {
		list := a.liveActionBindings[name]
		states := a.triggerState[name]
		raw := a.bindingRaw[name]
		latched := a.bindingLatched[name]

		actionPressed := false
		actionPhase := PhaseNone
		actionLatched := false
		anyRaw := false

		for i, b := range list {
			held := a.inputActive(b.Input)
			if held {
				anyRaw = true
			}
			var wasLatched bool
			if i < len(raw) {
				raw[i] = held
			}
			if i < len(latched) {
				wasLatched = latched[i]
				latched[i] = false
			}
			pressed, phase, pulsed := a.evaluateBindingTrigger(name, b.Trigger, &states[i], held, wasLatched, rate)
			states[i].activeThisStep = pressed
			if pressed {
				actionPressed = true
			}
			if pulsed {
				actionLatched = true
			}
			actionPhase = mergePhase(actionPhase, phase)
		}

		// Programmatic holds, latches and virtual pads trigger directly.
		if a.injectedHeld[name] || a.padPressed(name) {
			actionPressed = true
			actionPhase = mergePhase(actionPhase, PhaseTriggered)
			anyRaw = true
		}
		if a.latched[name] {
			// Only apply action-level latch if it came from Trigger()/Press()/pad (not from a triggered physical binding).
			hasTriggeredBinding := false
			for _, b := range list {
				if b.Trigger != nil {
					hasTriggeredBinding = true
					break
				}
			}
			if !hasTriggeredBinding || a.injectedHeld[name] || a.padPressed(name) || a.actionDirectLatched[name] {
				actionPressed = true
				actionLatched = true
				actionPhase = mergePhase(actionPhase, PhaseTriggered)
			}
		}

		if a.rawActive != nil {
			a.rawActive[name] = anyRaw
		}
		if actionPressed {
			a.curr[name] = true
			if actionLatched {
				if a.stepLatched == nil {
					a.stepLatched = make(map[string]bool)
				}
				a.stepLatched[name] = true
			}
		} else if actionPhase == PhaseNone && a.prev[name] {
			actionPhase = PhaseCompleted
		}
		a.phases[name] = actionPhase
	}

	for _, pad := range a.pads {
		pad.endStep()
	}
	if len(a.latched) > 0 {
		clear(a.latched)
	}
	clear(a.actionDirectLatched)
}

func (a *Actions) evaluateBindingTrigger(actionName string, spec *TriggerSpec, st *bindingTriggerState, held, latched bool, rate int) (pressed bool, phase ActionPhase, pulsed bool) {
	if spec == nil {
		active := held || latched
		was := st.wasHeld
		st.wasHeld = held
		if active {
			return true, PhaseTriggered, latched && !held
		}
		if was {
			return false, PhaseCompleted, false
		}
		return false, PhaseNone, false
	}

	switch spec.Kind {
	case TriggerHold:
		if spec.TimeMillis < 0 {
			st.wasHeld = held
			return false, PhaseNone, false
		}
		ms := spec.TimeMillis
		if ms == 0 {
			ms = DefaultHoldTimeMillis
		}
		holdSteps := millisToSteps(ms, rate)
		if held {
			if !st.wasHeld {
				st.wasHeld = true
				st.heldSteps = 1
				st.triggered = false
				if holdSteps <= 1 {
					st.triggered = true
					return true, PhaseTriggered, false
				}
				return false, PhaseStarted, false
			}
			st.heldSteps = satAdd(st.heldSteps, 1)
			if st.heldSteps >= holdSteps {
				st.triggered = true
				return true, PhaseTriggered, false
			}
			return false, PhaseOngoing, false
		}
		// Released or idle.
		if st.wasHeld {
			wasTriggered := st.triggered
			st.wasHeld = false
			st.heldSteps = 0
			st.triggered = false
			if wasTriggered {
				return false, PhaseCompleted, false
			}
			return false, PhaseCanceled, false
		}
		if latched {
			if holdSteps <= 1 {
				st.triggered = true
				return true, PhaseTriggered, true
			}
			return false, PhaseCanceled, false
		}
		if st.triggered {
			st.triggered = false
			return false, PhaseCompleted, false
		}
		return false, PhaseNone, false

	case TriggerTap:
		if spec.TimeMillis < 0 {
			st.wasHeld = held
			return false, PhaseNone, false
		}
		ms := spec.TimeMillis
		if ms == 0 {
			ms = DefaultTapTimeMillis
		}
		maxSteps := millisToSteps(ms, rate)
		if held {
			st.tapFired = false
			if !st.wasHeld {
				st.wasHeld = true
				st.heldSteps = 1
				st.exceeded = false
				if maxSteps < 1 {
					st.exceeded = true
					return false, PhaseCanceled, false
				}
				return false, PhaseStarted, false
			}
			st.heldSteps = satAdd(st.heldSteps, 1)
			if st.exceeded {
				return false, PhaseNone, false
			}
			if st.heldSteps > maxSteps {
				st.exceeded = true
				return false, PhaseCanceled, false
			}
			return false, PhaseOngoing, false
		}
		if st.wasHeld {
			exceeded := st.exceeded
			st.wasHeld = false
			st.heldSteps = 0
			st.exceeded = false
			if !exceeded {
				st.tapFired = true
				return true, PhaseTriggered, true
			}
			return false, PhaseNone, false
		}
		if latched {
			if maxSteps >= 1 {
				st.tapFired = true
				return true, PhaseTriggered, true
			}
			return false, PhaseCanceled, false
		}
		if st.tapFired {
			st.tapFired = false
			return false, PhaseCompleted, false
		}
		return false, PhaseNone, false

	case TriggerDoubleTap:
		if spec.TimeMillis < 0 || spec.IntervalMillis < 0 {
			st.wasHeld = held
			return false, PhaseNone, false
		}
		tapMs := spec.TimeMillis
		if tapMs == 0 {
			tapMs = DefaultTapTimeMillis
		}
		winMs := spec.IntervalMillis
		if winMs == 0 {
			winMs = DefaultDoubleTapIntervalMillis
		}
		maxTapSteps := millisToSteps(tapMs, rate)
		windowSteps := millisToSteps(winMs, rate)
		st.wasHeld = held

		switch st.dtState {
		case dtIdle:
			if held {
				st.dtState = dtFirstHold
				st.heldSteps = 1
				return false, PhaseStarted, false
			}
			if latched {
				st.dtState = dtWaitSecond
				st.waitSteps = 0
				return false, PhaseOngoing, false
			}
			return false, PhaseNone, false

		case dtFirstHold:
			if held {
				st.heldSteps = satAdd(st.heldSteps, 1)
				if st.heldSteps > maxTapSteps {
					st.dtState = dtCanceledHold
					st.heldSteps = 0
					return false, PhaseCanceled, false
				}
				return false, PhaseOngoing, false
			}
			st.dtState = dtWaitSecond
			st.heldSteps = 0
			st.waitSteps = 0
			return false, PhaseOngoing, false

		case dtWaitSecond:
			if held {
				st.dtState = dtSecondHold
				st.heldSteps = 1
				st.waitSteps = 0
				return false, PhaseOngoing, false
			}
			if latched {
				st.dtState = dtCompleted
				st.waitSteps = 0
				return true, PhaseTriggered, true
			}
			st.waitSteps = satAdd(st.waitSteps, 1)
			if st.waitSteps > windowSteps {
				st.dtState = dtIdle
				st.waitSteps = 0
				return false, PhaseCanceled, false
			}
			return false, PhaseOngoing, false

		case dtSecondHold:
			if held {
				st.heldSteps = satAdd(st.heldSteps, 1)
				if st.heldSteps > maxTapSteps {
					st.dtState = dtCanceledHold
					st.heldSteps = 0
					return false, PhaseCanceled, false
				}
				return false, PhaseOngoing, false
			}
			st.dtState = dtCompleted
			st.heldSteps = 0
			return true, PhaseTriggered, true

		case dtCompleted:
			if held {
				st.dtState = dtFirstHold
				st.heldSteps = 1
				return false, PhaseStarted, false
			}
			if latched {
				st.dtState = dtWaitSecond
				st.waitSteps = 0
				return false, PhaseOngoing, false
			}
			st.dtState = dtIdle
			return false, PhaseCompleted, false

		case dtCanceledHold:
			if !held {
				st.dtState = dtIdle
			}
			return false, PhaseNone, false
		}
		return false, PhaseNone, false

	case TriggerChord:
		if spec.With == "" || spec.With == actionName || a.chordCycle[actionName] {
			st.wasHeld = held
			st.triggered = false
			return false, PhaseNone, false
		}
		activeInput := held || latched
		withActive := a.curr[spec.With]
		if activeInput && withActive {
			st.wasHeld = held
			st.triggered = true
			return true, PhaseTriggered, latched && !held
		}
		if activeInput {
			wasHeld := st.wasHeld
			wasTriggered := st.triggered
			st.wasHeld = held
			st.triggered = false
			if wasTriggered {
				return false, PhaseCompleted, false
			}
			if !wasHeld {
				return false, PhaseStarted, false
			}
			return false, PhaseOngoing, false
		}
		wasHeld := st.wasHeld
		wasTriggered := st.triggered
		st.wasHeld = false
		st.triggered = false
		if wasTriggered {
			return false, PhaseCompleted, false
		}
		if wasHeld {
			return false, PhaseCanceled, false
		}
		return false, PhaseNone, false

	case TriggerRepeat:
		if spec.IntervalMillis <= 0 || spec.TimeMillis < 0 {
			st.wasHeld = held
			return false, PhaseNone, false
		}
		intervalSteps := millisToSteps(spec.IntervalMillis, rate)
		if intervalSteps < 2 {
			intervalSteps = 2
		}
		delaySteps := intervalSteps
		if spec.TimeMillis > 0 {
			delaySteps = millisToSteps(spec.TimeMillis, rate)
			if delaySteps < 2 {
				delaySteps = 2
			}
		}
		if held {
			if !st.wasHeld {
				st.wasHeld = true
				st.heldSteps = 1
				st.triggered = true
				st.repeatNext = satAdd(1, delaySteps)
				return true, PhaseTriggered, true
			}
			st.heldSteps = satAdd(st.heldSteps, 1)
			if st.heldSteps >= st.repeatNext {
				st.repeatNext = satAdd(st.heldSteps, intervalSteps)
				return true, PhaseTriggered, true
			}
			return false, PhaseOngoing, false
		}
		if st.wasHeld {
			wasTriggered := st.triggered
			st.wasHeld = false
			st.heldSteps = 0
			st.triggered = false
			st.repeatNext = 0
			if wasTriggered {
				return false, PhaseCompleted, false
			}
			return false, PhaseNone, false
		}
		if latched {
			st.triggered = true
			return true, PhaseTriggered, true
		}
		if st.triggered {
			st.triggered = false
			return false, PhaseCompleted, false
		}
		return false, PhaseNone, false

	default:
		st.wasHeld = held
		return false, PhaseNone, false
	}
}

// actionScalar returns the scalar contribution of action name for Axis and Vector, honoring any per-binding Modifiers (negate, swizzle, scale) on active bindings.
func (a *Actions) actionScalar(name string) float64 {
	if !a.Pressed(name) {
		return 0
	}
	if !a.hasModifiers {
		return 1
	}
	list := a.liveActionBindings[name]
	if len(list) == 0 {
		return 1
	}
	states := a.triggerState[name]
	var sum float64
	matched := false
	for i, b := range list {
		var active bool
		if i < len(states) && (a.hasTriggers || a.hasModifiers) {
			active = states[i].activeThisStep
		} else {
			active = a.inputActive(b.Input)
		}
		if !active {
			continue
		}
		matched = true
		v := ApplyModifiers(math2d.Vec2{X: 1, Y: 0}, b.Modifiers)
		sum += float64(v.X)
	}
	if !matched {
		// Driven by virtual pad, injected Press, or latched press without an active physical binding.
		return 1
	}
	return clampUnit(sum)
}

// actionModifierVector returns a normalized 2D vector assembled from active bindings of action name that carry Modifiers (such as swizzle/negate/scale).
func (a *Actions) actionModifierVector(name string) math2d.Vec2 {
	list := a.liveActionBindings[name]
	if len(list) == 0 {
		return math2d.Vec2{}
	}
	hasMod := false
	for _, b := range list {
		if len(b.Modifiers) > 0 {
			hasMod = true
			break
		}
	}
	if !hasMod {
		return math2d.Vec2{}
	}
	states := a.triggerState[name]
	var x, y float64
	for i, b := range list {
		var active bool
		if i < len(states) && (a.hasTriggers || a.hasModifiers) {
			active = states[i].activeThisStep
		} else {
			active = a.inputActive(b.Input)
		}
		if !active {
			continue
		}
		v := ApplyModifiers(math2d.Vec2{X: 1, Y: 0}, b.Modifiers)
		x += float64(v.X)
		y += float64(v.Y)
	}
	if l := math.Hypot(x, y); l > 1 {
		x /= l
		y /= l
	}
	if x == 0 {
		x = 0
	}
	if y == 0 {
		y = 0
	}
	return math2d.Vec2{X: float32(x), Y: float32(y)}
}

package ai

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// StateTreeSnapshotVersion is the [StateTreeSnapshot] schema version written and read by [StateTree.Snapshot] and [StateTree.Restore].
const StateTreeSnapshotVersion = 1

// ErrInvalidStateTreeSnapshot reports a [StateTreeSnapshot] that [StateTree.Restore] refuses because its version, tree structure, state IDs, or runtime values do not match the target state tree.
var ErrInvalidStateTreeSnapshot = errors.New("ai: invalid state tree snapshot")

// StateTree executes a compiled [StateTreeDoc] deterministically against a [Blackboard] and [BTBindings].
//
// StateTree implements [Node] so it can be stepped standalone or embedded inside a behavior tree.
// Once a transition targets [StateTargetSucceed] or [StateTargetFail] (or initial root selection finds no enterable state), the tree terminates and subsequent [StateTree.Tick] calls return that final [Status] until [StateTree.Reset] is called.
type StateTree struct {
	name       string
	bb         *Blackboard
	stream     *random.Stream
	states     []compiledState
	rootStates []int
	idToIndex  map[string]int
	clockState btClockState

	started  bool
	finished bool
	status   Status
	active   []activeState
	pending  []pendingTransition
	events   []string
}

type compiledState struct {
	index        int
	id           string
	path         string
	parent       int
	siblingIndex int
	depth        int
	children     []int
	enter        []compiledStateCondition
	selectMode   StateSelectMode
	tasks        []compiledStateTask
	completeWhen StateCompletion
	transitions  []compiledStateTransition
}

type compiledStateCondition struct {
	key string
	op  BlackboardOp
	val BlackboardValue
}

type compiledStateTask struct {
	action string
	node   Node
}

type stateTransitionTargetKind uint8

const (
	stateTargetState stateTransitionTargetKind = iota
	stateTargetNext
	stateTargetParent
	stateTargetSucceed
	stateTargetFail
)

type compiledStateTransition struct {
	owner        int
	ownerDepth   int
	indexInState int
	trigger      StateTransitionTrigger
	event        string
	conditions   []compiledStateCondition
	targetKind   stateTransitionTargetKind
	targetState  int
	priority     int
	delay        int
	restart      bool
}

type activeState struct {
	stateIdx     int
	completed    bool
	result       Status
	taskStatuses []Status
}

type pendingTransition struct {
	stateIdx   int
	transIndex int
	remaining  int
}

// StateTreeSnapshot holds the structural shape and mutable runtime state of a [StateTree] as plain data that marshals deterministically to YAML and JSON.
type StateTreeSnapshot struct {
	// Version is StateTreeSnapshotVersion.
	Version int `json:"version" yaml:"version"`
	// Started reports whether the tree has performed initial state selection.
	Started bool `json:"started,omitempty" yaml:"started,omitempty"`
	// Finished reports whether the tree has terminated in a final status.
	Finished bool `json:"finished,omitempty" yaml:"finished,omitempty"`
	// Status is the tree's current status ("running", "success", or "failure").
	Status Status `json:"status" yaml:"status"`
	// Active lists the currently active states from root to leaf.
	Active []ActiveStateSnapshot `json:"active,omitempty" yaml:"active,omitempty"`
	// Pending lists armed step-delayed transitions waiting to fire.
	Pending []PendingTransitionSnapshot `json:"pending,omitempty" yaml:"pending,omitempty"`
	// Events lists queued events sent via SendEvent awaiting the next Tick.
	Events []string `json:"events,omitempty" yaml:"events,omitempty"`
	// States lists every compiled state in deterministic pre-order with its task snapshots for shape verification and task-state preservation.
	States []StateNodeSnapshot `json:"states" yaml:"states"`
}

// ActiveStateSnapshot records one active state's completion and per-task statuses inside a [StateTreeSnapshot].
type ActiveStateSnapshot struct {
	// ID is the active state's unique identifier.
	ID string `json:"id" yaml:"id"`
	// Completed reports whether the state's tasks have completed.
	Completed bool `json:"completed,omitempty" yaml:"completed,omitempty"`
	// Result is the completion status when Completed is true ("success" or "failure").
	Result *Status `json:"result,omitempty" yaml:"result,omitempty"`
	// TaskStatuses records each task's status while the state is active.
	TaskStatuses []Status `json:"taskStatuses,omitempty" yaml:"taskStatuses,omitempty"`
}

// PendingTransitionSnapshot records one armed step-delayed transition inside a [StateTreeSnapshot].
type PendingTransitionSnapshot struct {
	// State is the owning state's identifier.
	State string `json:"state" yaml:"state"`
	// Transition is the zero-based index of the transition in State's transitions list.
	Transition int `json:"transition" yaml:"transition"`
	// Remaining is the number of steps remaining before the transition fires (> 0).
	Remaining int `json:"remaining" yaml:"remaining"`
}

// StateNodeSnapshot records one compiled state's structural identity and task snapshots inside a [StateTreeSnapshot].
type StateNodeSnapshot struct {
	// ID is the state's unique identifier.
	ID string `json:"id" yaml:"id"`
	// Path is the state's root-to-state path (such as "phase_one/attack").
	Path string `json:"path" yaml:"path"`
	// Tasks holds the action name and [BehaviorTreeSnapshot] for each task in the state.
	Tasks []StateTaskSnapshot `json:"tasks,omitempty" yaml:"tasks,omitempty"`
}

// StateTaskSnapshot records one task's registered action name and runtime [BehaviorTreeSnapshot].
type StateTaskSnapshot struct {
	// Action is the registered action name of the task.
	Action string `json:"action" yaml:"action"`
	// Node is the runtime snapshot of the task's behavior tree node.
	Node BehaviorTreeSnapshot `json:"node" yaml:"node"`
}

// BuildStateTreeFS loads the state tree at name in fsys and compiles it into a runnable [*StateTree].
func BuildStateTreeFS(fsys fs.FS, name string, bind BTBindings) (*StateTree, error) {
	doc, err := LoadStateTreeFS(fsys, name)
	if err != nil {
		return nil, err
	}
	if bind.FS == nil {
		bind.FS = fsys
	}
	return BuildStateTree(doc, bind)
}

// BuildStateTree validates doc, seeds any unset declared blackboard defaults, resolves "${param}" references and action bindings, and compiles a runnable [*StateTree].
func BuildStateTree(doc *StateTreeDoc, bind BTBindings) (*StateTree, error) {
	if err := ValidateStateTree(doc); err != nil {
		if doc != nil {
			return nil, loaderr.Locate(err, doc.sourceFile, doc.sourceData, fixStateTreeDoc)
		}
		return nil, loaderr.Locate(err, "", nil, fixStateTreeDoc)
	}
	bb := bind.Blackboard
	if bb == nil {
		bb = NewBlackboard()
	}

	b := &stateTreeBuilder{
		doc:          doc,
		bb:           bb,
		bind:         bind,
		declaredKeys: make(map[string]BlackboardKind, len(doc.Blackboard)),
		idToIndex:    make(map[string]int),
		pathToIndex:  make(map[string]int),
	}
	return b.build()
}

type stateTreeBuilder struct {
	doc          *StateTreeDoc
	bb           *Blackboard
	bind         BTBindings
	declaredKeys map[string]BlackboardKind
	states       []compiledState
	rootStates   []int
	idToIndex    map[string]int
	pathToIndex  map[string]int
	taskNodes    []Node
}

func (b *stateTreeBuilder) locate(err error) error {
	return loaderr.Locate(err, b.doc.sourceFile, b.doc.sourceData, fixStateTreeDoc)
}

func (b *stateTreeBuilder) build() (*StateTree, error) {
	for i := range b.doc.Blackboard {
		entry := &b.doc.Blackboard[i]
		kind, _ := entry.Type.Kind()
		b.declaredKeys[entry.Key] = kind
		if entry.Default != nil {
			val, err := decodeBlackboardValue(*entry.Default, kind)
			if err != nil {
				return nil, b.locate(&loaderr.Error{
					Field:   loaderr.Path("blackboard", i, "default"),
					Problem: fmt.Sprintf("ai: blackboard key %q default: %v", entry.Key, err),
					Fix:     fmt.Sprintf("provide a valid %s value", entry.Type),
				})
			}
			if entry.Shared {
				target := b.bb
				if target.parent != nil {
					target = target.parent
				}
				if !target.HasLocal(entry.Key) {
					target.Set(entry.Key, val)
				}
			} else if !b.bb.Has(entry.Key) {
				b.bb.Set(entry.Key, val)
			}
		}
	}

	// Pass 1: allocate state indices and build lookup maps so forward transition targets resolve in pass 2.
	rootIndices := make([]int, len(b.doc.States))
	for i := range b.doc.States {
		idx := b.indexState(&b.doc.States[i], -1, i, 0, "")
		rootIndices[i] = idx
	}
	b.rootStates = rootIndices

	// Pass 2: compile enter conditions, tasks, and transitions.
	for i := range b.doc.States {
		if err := b.compileState(&b.doc.States[i], loaderr.Path("states", i)); err != nil {
			return nil, err
		}
	}

	st := &StateTree{
		name:       b.doc.Name,
		bb:         b.bb,
		stream:     b.bind.Stream,
		states:     b.states,
		rootStates: b.rootStates,
		idToIndex:  b.idToIndex,
		status:     StatusRunning,
	}
	st.clockState.adopt(b.taskNodes...)
	return st, nil
}

func (b *stateTreeBuilder) indexState(s *StateDoc, parentIdx, siblingIdx, depth int, parentPath string) int {
	idx := len(b.states)
	path := s.ID
	if parentPath != "" {
		path = parentPath + "/" + s.ID
	}
	selectMode := s.Select
	if selectMode == "" && len(s.Children) > 0 {
		selectMode = StateSelectFirst
	}
	completeWhen := s.CompleteWhen
	if completeWhen == "" && len(s.Tasks) > 0 {
		completeWhen = StateCompleteAll
	}
	b.states = append(b.states, compiledState{
		index:        idx,
		id:           s.ID,
		path:         path,
		parent:       parentIdx,
		siblingIndex: siblingIdx,
		depth:        depth,
		selectMode:   selectMode,
		completeWhen: completeWhen,
	})
	b.idToIndex[s.ID] = idx
	b.pathToIndex[path] = idx

	if len(s.Children) > 0 {
		children := make([]int, len(s.Children))
		for i := range s.Children {
			children[i] = b.indexState(&s.Children[i], idx, i, depth+1, path)
		}
		b.states[idx].children = children
	}
	return idx
}

func (b *stateTreeBuilder) compileState(s *StateDoc, field string) error {
	idx := b.idToIndex[s.ID]

	if len(s.Enter) > 0 {
		enter := make([]compiledStateCondition, len(s.Enter))
		for i := range s.Enter {
			c, err := b.compileCondition(&s.Enter[i], loaderr.Join(field, "enter", i))
			if err != nil {
				return err
			}
			enter[i] = c
		}
		b.states[idx].enter = enter
	}

	if len(s.Tasks) > 0 {
		tasks := make([]compiledStateTask, len(s.Tasks))
		for i := range s.Tasks {
			td := &s.Tasks[i]
			tf := loaderr.Join(field, "tasks", i)
			factory := b.bind.Actions[td.Action]
			if factory == nil {
				return b.locate(&loaderr.Error{
					Field:   loaderr.Join(tf, "action"),
					Problem: fmt.Sprintf("ai: unbound action %q", td.Action),
					Fix:     fmt.Sprintf("register %q in BTBindings.Actions", td.Action),
				})
			}
			params, err := b.resolveTaskParams(td.Params, loaderr.Join(tf, "params"))
			if err != nil {
				return err
			}
			node, err := factory(BTNodeContext{
				Blackboard: b.bb,
				Stream:     b.bind.Stream,
				Params:     params,
			})
			if err != nil {
				return b.locate(&loaderr.Error{
					Field:   loaderr.Join(tf, "action"),
					Problem: fmt.Sprintf("ai: build action %q: %v", td.Action, err),
					Err:     err,
				})
			}
			if isNilNode(node) {
				return b.locate(&loaderr.Error{
					Field:   loaderr.Join(tf, "action"),
					Problem: fmt.Sprintf("ai: action factory %q returned nil", td.Action),
					Fix:     "return a non-nil ai.Node from the action factory",
				})
			}
			tasks[i] = compiledStateTask{
				action: td.Action,
				node:   node,
			}
			b.taskNodes = append(b.taskNodes, node)
		}
		b.states[idx].tasks = tasks
	}

	if len(s.Transitions) > 0 {
		transitions := make([]compiledStateTransition, len(s.Transitions))
		ownerDepth := b.states[idx].depth
		for i := range s.Transitions {
			td := &s.Transitions[i]
			tf := loaderr.Join(field, "transitions", i)
			ct := compiledStateTransition{
				owner:        idx,
				ownerDepth:   ownerDepth,
				indexInState: i,
				trigger:      td.Trigger,
				event:        td.Event,
				targetState:  -1,
				priority:     td.Priority,
				delay:        td.Delay,
				restart:      td.Restart,
			}
			if len(td.Conditions) > 0 {
				ct.conditions = make([]compiledStateCondition, len(td.Conditions))
				for j := range td.Conditions {
					c, err := b.compileCondition(&td.Conditions[j], loaderr.Join(tf, "conditions", j))
					if err != nil {
						return err
					}
					ct.conditions[j] = c
				}
			}
			switch td.To {
			case StateTargetNext:
				ct.targetKind = stateTargetNext
			case StateTargetParent:
				ct.targetKind = stateTargetParent
			case StateTargetSucceed:
				ct.targetKind = stateTargetSucceed
			case StateTargetFail:
				ct.targetKind = stateTargetFail
			default:
				ct.targetKind = stateTargetState
				if targetIdx, ok := b.idToIndex[td.To]; ok {
					ct.targetState = targetIdx
				} else if targetIdx, ok := b.pathToIndex[td.To]; ok {
					ct.targetState = targetIdx
				} else {
					return b.locate(&loaderr.Error{
						Field:   loaderr.Join(tf, "to"),
						Problem: fmt.Sprintf("ai: transition target %q names no state", td.To),
						Fix:     "set to to the id or root path of a state in this tree, or to next, parent, succeed or fail",
					})
				}
			}
			transitions[i] = ct
		}
		b.states[idx].transitions = transitions
	}

	for i := range s.Children {
		if err := b.compileState(&s.Children[i], loaderr.Join(field, "children", i)); err != nil {
			return err
		}
	}
	return nil
}

func (b *stateTreeBuilder) resolveParam(raw any, field string) (any, error) {
	if paramName, ok := parseParamPlaceholder(raw); ok {
		val, found := b.doc.Parameters[paramName]
		if !found {
			return nil, b.locate(&loaderr.Error{
				Field:   field,
				Problem: fmt.Sprintf("ai: unbound parameter %q", paramName),
				Fix:     fmt.Sprintf("declare %q in parameters", paramName),
			})
		}
		return cloneParamValue(val), nil
	}
	return cloneParamValue(raw), nil
}

func cloneParamValue(v any) any {
	if arr, ok := v.([]any); ok {
		return slices.Clone(arr)
	}
	return v
}

func (b *stateTreeBuilder) resolveTaskParams(taskParams map[string]any, field string) (BTParams, error) {
	if len(taskParams) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(taskParams))
	for k := range taskParams {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(BTParams, len(taskParams))
	for _, k := range keys {
		val, err := b.resolveParam(taskParams[k], loaderr.Join(field, k))
		if err != nil {
			return nil, err
		}
		out[k] = val
	}
	return out, nil
}

func (b *stateTreeBuilder) compileCondition(c *StateConditionDoc, field string) (compiledStateCondition, error) {
	out := compiledStateCondition{
		key: c.Key,
		op:  c.Op,
	}
	if !c.Op.NeedsValue() {
		return out, nil
	}
	resolved, err := b.resolveParam(*c.Value, loaderr.Join(field, "value"))
	if err != nil {
		return compiledStateCondition{}, err
	}
	var targetKind BlackboardKind
	if c.ValueType != "" {
		targetKind, _ = c.ValueType.Kind()
	} else {
		targetKind = b.declaredKeys[c.Key]
	}
	bbVal, err := decodeBlackboardValue(resolved, targetKind)
	if err != nil {
		return compiledStateCondition{}, b.locate(&loaderr.Error{
			Field:   loaderr.Join(field, "value"),
			Problem: fmt.Sprintf("ai: invalid condition value: %v", err),
			Fix:     "provide a value matching the blackboard key type",
		})
	}
	if err := checkOpKindCompatible(c.Op, bbVal.Kind, loaderr.Join(field, "op")); err != nil {
		return compiledStateCondition{}, b.locate(err)
	}
	out.val = bbVal
	return out, nil
}

func (st *StateTree) btClockRef() *btClockState { return &st.clockState }

// Name returns the optional human-readable name from the compiled [StateTreeDoc].
func (st *StateTree) Name() string {
	if st == nil {
		return ""
	}
	return st.name
}

// Blackboard returns the [Blackboard] bound to st, or nil if st is nil.
func (st *StateTree) Blackboard() *Blackboard {
	if st == nil {
		return nil
	}
	return st.bb
}

// Status returns the state tree's current [Status]: [StatusRunning] before termination, or [StatusSuccess]/[StatusFailure] once ended.
func (st *StateTree) Status() Status {
	if st == nil {
		return StatusFailure
	}
	return st.status
}

// ActiveStates returns the IDs of currently active states from root to leaf, or nil when no states are active.
func (st *StateTree) ActiveStates() []string {
	if st == nil || len(st.active) == 0 {
		return nil
	}
	out := make([]string, len(st.active))
	for i, a := range st.active {
		out[i] = st.states[a.stateIdx].id
	}
	return out
}

// SendEvent queues a named event to be evaluated during the transition phase of the next [StateTree.Tick] (or the current tick if invoked by a running task).
func (st *StateTree) SendEvent(name string) {
	if st == nil || st.finished || name == "" {
		return
	}
	st.events = append(st.events, name)
}

// Reset clears active states, pending delayed transitions, queued events, and task progress so the next [StateTree.Tick] starts fresh from root selection.
// Active [Cooldown] timers inside tasks are preserved; call [StateTree.ResetCooldowns] to clear them.
func (st *StateTree) Reset() {
	if st == nil {
		return
	}
	for i := range st.states {
		for j := range st.states[i].tasks {
			if n := st.states[i].tasks[j].node; n != nil {
				n.Reset()
			}
		}
	}
	st.started = false
	st.finished = false
	st.status = StatusRunning
	st.active = st.active[:0]
	st.pending = st.pending[:0]
	st.events = st.events[:0]
}

// ResetCooldowns clears every active [Cooldown] timer in st's tasks without interrupting active states.
func (st *StateTree) ResetCooldowns() {
	if st != nil {
		ResetCooldowns(st)
	}
}

// Tick advances the state tree by dt: enters initial states on first tick, ticks active states' tasks from root to leaf, updates multi-task completion, and resolves prioritized immediate and step-delayed transitions.
func (st *StateTree) Tick(dt time.Duration) Status {
	if st == nil {
		return StatusFailure
	}
	st.clockState.advanceIfRoot(dt)
	if st.finished {
		return st.status
	}

	if !st.started {
		st.started = true
		chain, ok := st.selectRootChain()
		if !ok {
			st.finished = true
			st.status = StatusFailure
			st.events = st.events[:0]
			return StatusFailure
		}
		st.enterStates(chain)
	}

	// Tick active states' tasks root-to-leaf and evaluate state completion.
	for i := range st.active {
		a := &st.active[i]
		s := &st.states[a.stateIdx]
		if len(s.tasks) == 0 || a.completed {
			continue
		}
		successes, failures := 0, 0
		for j, task := range s.tasks {
			if a.taskStatuses[j] == StatusRunning {
				a.taskStatuses[j] = task.node.Tick(dt)
			}
			switch a.taskStatuses[j] {
			case StatusSuccess:
				successes++
			case StatusFailure:
				failures++
			}
		}
		switch s.completeWhen {
		case StateCompleteAny:
			if failures > 0 {
				a.completed = true
				a.result = StatusFailure
				st.resetRunningTasks(s, a)
			} else if successes > 0 {
				a.completed = true
				a.result = StatusSuccess
				st.resetRunningTasks(s, a)
			}
		default: // StateCompleteAll
			if failures > 0 {
				a.completed = true
				a.result = StatusFailure
				st.resetRunningTasks(s, a)
			} else if successes == len(s.tasks) {
				a.completed = true
				a.result = StatusSuccess
			}
		}
	}

	// Step 1: advance pending delayed transitions and collect any that become due.
	var ready []*compiledStateTransition
	type pendingKey struct {
		stateIdx   int
		transIndex int
	}
	var dueThisTick map[pendingKey]bool

	if len(st.pending) > 0 {
		kept := st.pending[:0]
		for _, p := range st.pending {
			p.remaining--
			if p.remaining <= 0 {
				tr := &st.states[p.stateIdx].transitions[p.transIndex]
				ready = append(ready, tr)
				if dueThisTick == nil {
					dueThisTick = make(map[pendingKey]bool)
				}
				dueThisTick[pendingKey{p.stateIdx, p.transIndex}] = true
			} else {
				kept = append(kept, p)
			}
		}
		st.pending = kept
	}

	// Step 2: evaluate triggers on all active states.
	for i := range st.active {
		a := &st.active[i]
		s := &st.states[a.stateIdx]
		for j := range s.transitions {
			tr := &s.transitions[j]
			if !st.triggerMatches(a, tr) {
				continue
			}
			if tr.delay == 0 {
				ready = append(ready, tr)
			} else {
				pk := pendingKey{tr.owner, tr.indexInState}
				if dueThisTick[pk] || st.hasPending(tr.owner, tr.indexInState) {
					continue
				}
				st.pending = append(st.pending, pendingTransition{
					stateIdx:   tr.owner,
					transIndex: tr.indexInState,
					remaining:  tr.delay,
				})
			}
		}
	}

	// Step 3: rank ready transitions by highest priority, deepest owning state, then file order.
	if len(ready) > 1 {
		slices.SortFunc(ready, func(a, b *compiledStateTransition) int {
			if a.priority != b.priority {
				if a.priority > b.priority {
					return -1
				}
				return 1
			}
			if a.ownerDepth != b.ownerDepth {
				if a.ownerDepth > b.ownerDepth {
					return -1
				}
				return 1
			}
			if a.indexInState < b.indexInState {
				return -1
			}
			if a.indexInState > b.indexInState {
				return 1
			}
			return 0
		})
	}

	// Step 4: execute the highest-ranked ready transition whose target can be entered.
	for _, tr := range ready {
		if st.tryExecuteTransition(tr) {
			break
		}
	}

	// Step 5: clear events consumed in this step.
	st.events = st.events[:0]
	return st.status
}

func (st *StateTree) resetRunningTasks(s *compiledState, a *activeState) {
	for j, task := range s.tasks {
		if a.taskStatuses[j] == StatusRunning {
			task.node.Reset()
		}
	}
}

func (st *StateTree) hasPending(stateIdx, transIndex int) bool {
	for _, p := range st.pending {
		if p.stateIdx == stateIdx && p.transIndex == transIndex {
			return true
		}
	}
	return false
}

func (st *StateTree) triggerMatches(a *activeState, tr *compiledStateTransition) bool {
	switch tr.trigger {
	case StateTriggerCompleted:
		return a.completed
	case StateTriggerSucceeded:
		return a.completed && a.result == StatusSuccess
	case StateTriggerFailed:
		return a.completed && a.result == StatusFailure
	case StateTriggerCondition:
		return st.evalConditions(tr.conditions)
	case StateTriggerEvent:
		return slices.Contains(st.events, tr.event)
	default:
		return false
	}
}

func (st *StateTree) evalConditions(conds []compiledStateCondition) bool {
	for _, c := range conds {
		if !evalBlackboardOp(st.bb, c.key, c.op, c.val) {
			return false
		}
	}
	return true
}

// canEnterSubtree reports whether stateIdx can be entered (enter conditions pass, and if it selects a child automatically, at least one child can be entered) without consuming from st.stream.
func (st *StateTree) canEnterSubtree(stateIdx int) bool {
	s := &st.states[stateIdx]
	if !st.evalConditions(s.enter) {
		return false
	}
	return st.canEnterChildren(stateIdx)
}

func (st *StateTree) canEnterChildren(stateIdx int) bool {
	s := &st.states[stateIdx]
	if len(s.children) == 0 || s.selectMode == StateSelectNone {
		return true
	}
	for _, ch := range s.children {
		if st.canEnterSubtree(ch) {
			return true
		}
	}
	return false
}

func (st *StateTree) selectRootChain() ([]int, bool) {
	for _, r := range st.rootStates {
		if st.canEnterSubtree(r) {
			return st.buildSubtreeChain(r), true
		}
	}
	return nil, false
}

// buildSubtreeChain builds the active chain starting at stateIdx by descending through children according to each state's selectMode. Caller must have verified canEnterChildren(stateIdx).
func (st *StateTree) buildSubtreeChain(stateIdx int) []int {
	chain := []int{stateIdx}
	cur := stateIdx
	for {
		s := &st.states[cur]
		if len(s.children) == 0 || s.selectMode == StateSelectNone {
			return chain
		}
		var next int
		switch s.selectMode {
		case StateSelectRandom:
			var eligible []int
			for _, ch := range s.children {
				if st.canEnterSubtree(ch) {
					eligible = append(eligible, ch)
				}
			}
			if len(eligible) == 0 {
				return chain
			}
			if len(eligible) > 1 && st.stream != nil {
				next = eligible[st.stream.Intn(len(eligible))]
			} else {
				next = eligible[0]
			}
		default: // StateSelectFirst
			found := false
			for _, ch := range s.children {
				if st.canEnterSubtree(ch) {
					next = ch
					found = true
					break
				}
			}
			if !found {
				return chain
			}
		}
		chain = append(chain, next)
		cur = next
	}
}

func (st *StateTree) ancestorChain(stateIdx int) []int {
	s := &st.states[stateIdx]
	chain := make([]int, s.depth+1)
	cur := stateIdx
	for d := s.depth; d >= 0; d-- {
		chain[d] = cur
		cur = st.states[cur].parent
	}
	return chain
}

func (st *StateTree) tryExecuteTransition(tr *compiledStateTransition) bool {
	switch tr.targetKind {
	case stateTargetSucceed:
		st.exitStatesFrom(0)
		st.finished = true
		st.status = StatusSuccess
		return true
	case stateTargetFail:
		st.exitStatesFrom(0)
		st.finished = true
		st.status = StatusFailure
		return true
	}

	var targetIdx int
	isRootSelect := false
	switch tr.targetKind {
	case stateTargetState:
		targetIdx = tr.targetState
	case stateTargetNext:
		owner := &st.states[tr.owner]
		var siblings []int
		if owner.parent >= 0 {
			siblings = st.states[owner.parent].children
		} else {
			siblings = st.rootStates
		}
		if owner.siblingIndex+1 >= len(siblings) {
			return false
		}
		targetIdx = siblings[owner.siblingIndex+1]
	case stateTargetParent:
		owner := &st.states[tr.owner]
		if owner.parent >= 0 {
			targetIdx = owner.parent
		} else {
			isRootSelect = true
		}
	default:
		return false
	}

	if isRootSelect {
		// Validate that at least one root state can enter without consuming RNG.
		found := -1
		for _, r := range st.rootStates {
			if st.canEnterSubtree(r) {
				found = r
				break
			}
		}
		if found < 0 {
			return false
		}
		newChain := st.buildSubtreeChain(found)
		st.applyTransitionChain(newChain, 0, tr.restart)
		return true
	}

	ancestors := st.ancestorChain(targetIdx)
	targetDepth := len(ancestors) - 1

	// Determine how many ancestors will be retained without re-entry.
	ancLCP := 0
	for ancLCP < len(st.active) && ancLCP < len(ancestors) && st.active[ancLCP].stateIdx == ancestors[ancLCP] {
		ancLCP++
	}
	ancKeep := ancLCP
	if tr.restart && ancKeep > targetDepth {
		ancKeep = targetDepth
	}

	// Verify enter conditions on all non-retained ancestors (including target if not retained), and child enterability below target.
	for i := ancKeep; i < len(ancestors); i++ {
		if !st.evalConditions(st.states[ancestors[i]].enter) {
			return false
		}
	}
	if !st.canEnterChildren(targetIdx) {
		return false
	}

	// All checks passed; now perform child selection (which may draw from st.stream) and apply transition.
	desc := st.buildSubtreeChain(targetIdx)
	newChain := make([]int, 0, len(ancestors)+len(desc)-1)
	newChain = append(newChain, ancestors...)
	newChain = append(newChain, desc[1:]...)
	st.applyTransitionChain(newChain, targetDepth, tr.restart)
	return true
}

func (st *StateTree) applyTransitionChain(newChain []int, targetDepth int, restart bool) {
	lcp := 0
	for lcp < len(st.active) && lcp < len(newChain) && st.active[lcp].stateIdx == newChain[lcp] {
		lcp++
	}
	keepLen := lcp
	if restart && keepLen > targetDepth {
		keepLen = targetDepth
	}
	st.exitStatesFrom(keepLen)
	st.enterStates(newChain[keepLen:])
}

func (st *StateTree) exitStatesFrom(keepLen int) {
	if keepLen >= len(st.active) {
		return
	}
	// Exit from deepest state upward so tasks reset and pending delays cancel cleanly.
	for i := len(st.active) - 1; i >= keepLen; i-- {
		sIdx := st.active[i].stateIdx
		s := &st.states[sIdx]
		for j := range s.tasks {
			s.tasks[j].node.Reset()
		}
		st.cancelPendingForState(sIdx)
	}
	st.active = st.active[:keepLen]
}

func (st *StateTree) cancelPendingForState(stateIdx int) {
	if len(st.pending) == 0 {
		return
	}
	kept := st.pending[:0]
	for _, p := range st.pending {
		if p.stateIdx != stateIdx {
			kept = append(kept, p)
		}
	}
	st.pending = kept
}

func (st *StateTree) enterStates(chain []int) {
	for _, sIdx := range chain {
		s := &st.states[sIdx]
		var statuses []Status
		if len(s.tasks) > 0 {
			statuses = make([]Status, len(s.tasks))
			for j := range s.tasks {
				s.tasks[j].node.Reset()
				statuses[j] = StatusRunning
			}
		}
		st.active = append(st.active, activeState{
			stateIdx:     sIdx,
			taskStatuses: statuses,
		})
	}
}

// Snapshot captures st's structural shape and mutable runtime state as plain data suitable for deterministic YAML and JSON serialization.
func (st *StateTree) Snapshot() (StateTreeSnapshot, error) {
	if st == nil {
		return StateTreeSnapshot{}, fmt.Errorf("%w: nil state tree", ErrInvalidStateTreeSnapshot)
	}

	snap := StateTreeSnapshot{
		Version:  StateTreeSnapshotVersion,
		Started:  st.started,
		Finished: st.finished,
		Status:   st.status,
		States:   make([]StateNodeSnapshot, len(st.states)),
	}

	if len(st.active) > 0 {
		snap.Active = make([]ActiveStateSnapshot, len(st.active))
		for i, a := range st.active {
			rec := ActiveStateSnapshot{
				ID:           st.states[a.stateIdx].id,
				Completed:    a.completed,
				TaskStatuses: slices.Clone(a.taskStatuses),
			}
			if a.completed {
				res := a.result
				rec.Result = &res
			}
			snap.Active[i] = rec
		}
	}

	if len(st.pending) > 0 {
		sorted := slices.Clone(st.pending)
		slices.SortFunc(sorted, func(a, b pendingTransition) int {
			if a.stateIdx != b.stateIdx {
				return cmpInt(a.stateIdx, b.stateIdx)
			}
			return cmpInt(a.transIndex, b.transIndex)
		})
		snap.Pending = make([]PendingTransitionSnapshot, len(sorted))
		for i, p := range sorted {
			snap.Pending[i] = PendingTransitionSnapshot{
				State:      st.states[p.stateIdx].id,
				Transition: p.transIndex,
				Remaining:  p.remaining,
			}
		}
	}

	if len(st.events) > 0 {
		snap.Events = slices.Clone(st.events)
	}

	for i := range st.states {
		s := &st.states[i]
		sn := StateNodeSnapshot{
			ID:   s.id,
			Path: s.path,
		}
		if len(s.tasks) > 0 {
			sn.Tasks = make([]StateTaskSnapshot, len(s.tasks))
			for j, task := range s.tasks {
				btSnap, err := SnapshotBehaviorTree(task.node)
				if err != nil {
					return StateTreeSnapshot{}, fmt.Errorf("%w: state %q task %d (%q): %w", ErrInvalidStateTreeSnapshot, s.id, j, task.action, err)
				}
				sn.Tasks[j] = StateTaskSnapshot{
					Action: task.action,
					Node:   btSnap,
				}
			}
		}
		snap.States[i] = sn
	}

	return snap, nil
}

func isValidStatus(s Status) bool {
	return s == StatusSuccess || s == StatusFailure || s == StatusRunning
}

// Restore validates snap against st's compiled structure and restores its runtime state atomically without mutating st on error.
func (st *StateTree) Restore(snap StateTreeSnapshot) error {
	if st == nil {
		return fmt.Errorf("%w: nil state tree", ErrInvalidStateTreeSnapshot)
	}
	if snap.Version != StateTreeSnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d (want %d)", ErrInvalidStateTreeSnapshot, snap.Version, StateTreeSnapshotVersion)
	}
	if !isValidStatus(snap.Status) {
		return fmt.Errorf("%w: invalid tree status %d", ErrInvalidStateTreeSnapshot, snap.Status)
	}

	// Phase 1a: lifecycle invariants.
	if !snap.Started {
		if snap.Finished {
			return fmt.Errorf("%w: unstarted state tree cannot be finished", ErrInvalidStateTreeSnapshot)
		}
		if snap.Status != StatusRunning {
			return fmt.Errorf("%w: unstarted state tree must have status running, got %s", ErrInvalidStateTreeSnapshot, snap.Status)
		}
		if len(snap.Active) != 0 {
			return fmt.Errorf("%w: unstarted state tree cannot have active states", ErrInvalidStateTreeSnapshot)
		}
		if len(snap.Pending) != 0 {
			return fmt.Errorf("%w: unstarted state tree cannot have pending transitions", ErrInvalidStateTreeSnapshot)
		}
	} else if snap.Finished {
		if snap.Status == StatusRunning {
			return fmt.Errorf("%w: finished state tree cannot have status running", ErrInvalidStateTreeSnapshot)
		}
		if len(snap.Active) != 0 {
			return fmt.Errorf("%w: finished state tree cannot have active states", ErrInvalidStateTreeSnapshot)
		}
		if len(snap.Pending) != 0 {
			return fmt.Errorf("%w: finished state tree cannot have pending transitions", ErrInvalidStateTreeSnapshot)
		}
		if len(snap.Events) != 0 {
			return fmt.Errorf("%w: finished state tree cannot have queued events", ErrInvalidStateTreeSnapshot)
		}
	} else {
		if snap.Status != StatusRunning {
			return fmt.Errorf("%w: running state tree must have status running, got %s", ErrInvalidStateTreeSnapshot, snap.Status)
		}
		if len(snap.Active) == 0 {
			return fmt.Errorf("%w: running state tree must have at least one active state", ErrInvalidStateTreeSnapshot)
		}
	}
	for i, ev := range snap.Events {
		if ev == "" {
			return fmt.Errorf("%w: queued event %d is empty", ErrInvalidStateTreeSnapshot, i)
		}
	}

	// Phase 1b: strict structural shape check for every compiled state and task.
	if len(snap.States) != len(st.states) {
		return fmt.Errorf("%w: state count mismatch: snapshot has %d, tree has %d", ErrInvalidStateTreeSnapshot, len(snap.States), len(st.states))
	}
	for i := range st.states {
		want := &st.states[i]
		got := &snap.States[i]
		if got.ID != want.id || got.Path != want.path {
			return fmt.Errorf("%w: state %d mismatch: snapshot has %q (%q), tree has %q (%q)", ErrInvalidStateTreeSnapshot, i, got.ID, got.Path, want.id, want.path)
		}
		if len(got.Tasks) != len(want.tasks) {
			return fmt.Errorf("%w: state %q task count mismatch: snapshot has %d, tree has %d", ErrInvalidStateTreeSnapshot, want.id, len(got.Tasks), len(want.tasks))
		}
		for j := range want.tasks {
			if got.Tasks[j].Action != want.tasks[j].action {
				return fmt.Errorf("%w: state %q task %d action mismatch: snapshot has %q, tree has %q", ErrInvalidStateTreeSnapshot, want.id, j, got.Tasks[j].Action, want.tasks[j].action)
			}
		}
	}

	// Phase 1c: validate active state chain and per-task statuses.
	newActive := make([]activeState, len(snap.Active))
	activeSet := make(map[int]bool, len(snap.Active))
	for i, a := range snap.Active {
		idx, ok := st.idToIndex[a.ID]
		if !ok {
			return fmt.Errorf("%w: unknown active state %q", ErrInvalidStateTreeSnapshot, a.ID)
		}
		s := &st.states[idx]
		if i == 0 {
			if s.parent != -1 {
				return fmt.Errorf("%w: active state %q is not a root state", ErrInvalidStateTreeSnapshot, a.ID)
			}
		} else if s.parent != newActive[i-1].stateIdx {
			return fmt.Errorf("%w: active state %q is not a child of %q", ErrInvalidStateTreeSnapshot, a.ID, st.states[newActive[i-1].stateIdx].id)
		}
		if len(s.tasks) == 0 {
			if a.Completed || a.Result != nil || len(a.TaskStatuses) != 0 {
				return fmt.Errorf("%w: active state %q has no tasks and cannot carry completion or task statuses", ErrInvalidStateTreeSnapshot, a.ID)
			}
		} else {
			if len(a.TaskStatuses) != len(s.tasks) {
				return fmt.Errorf("%w: active state %q taskStatuses length %d, want %d", ErrInvalidStateTreeSnapshot, a.ID, len(a.TaskStatuses), len(s.tasks))
			}
			runningCount, successCount, failureCount := 0, 0, 0
			for j, ts := range a.TaskStatuses {
				switch ts {
				case StatusRunning:
					runningCount++
				case StatusSuccess:
					successCount++
				case StatusFailure:
					failureCount++
				default:
					return fmt.Errorf("%w: active state %q task %d has invalid status %d", ErrInvalidStateTreeSnapshot, a.ID, j, ts)
				}
			}
			if a.Completed {
				if a.Result == nil || (*a.Result != StatusSuccess && *a.Result != StatusFailure) {
					return fmt.Errorf("%w: completed active state %q must have result success or failure", ErrInvalidStateTreeSnapshot, a.ID)
				}
				if *a.Result == StatusFailure {
					if failureCount == 0 {
						return fmt.Errorf("%w: failed active state %q must have at least one failed task", ErrInvalidStateTreeSnapshot, a.ID)
					}
				} else {
					if failureCount > 0 {
						return fmt.Errorf("%w: succeeded active state %q cannot have failed tasks", ErrInvalidStateTreeSnapshot, a.ID)
					}
					if s.completeWhen == StateCompleteAny {
						if successCount == 0 {
							return fmt.Errorf("%w: succeeded completeWhen=any state %q must have at least one succeeded task", ErrInvalidStateTreeSnapshot, a.ID)
						}
					} else if successCount != len(s.tasks) {
						return fmt.Errorf("%w: succeeded completeWhen=all state %q must have all tasks succeeded", ErrInvalidStateTreeSnapshot, a.ID)
					}
				}
			} else {
				if a.Result != nil {
					return fmt.Errorf("%w: incomplete active state %q cannot carry completion result", ErrInvalidStateTreeSnapshot, a.ID)
				}
				if runningCount == 0 {
					return fmt.Errorf("%w: incomplete active state %q must have at least one running task", ErrInvalidStateTreeSnapshot, a.ID)
				}
				if failureCount > 0 {
					return fmt.Errorf("%w: incomplete active state %q cannot have a failed task", ErrInvalidStateTreeSnapshot, a.ID)
				}
				if s.completeWhen == StateCompleteAny && successCount > 0 {
					return fmt.Errorf("%w: incomplete completeWhen=any state %q cannot already have a succeeded task", ErrInvalidStateTreeSnapshot, a.ID)
				}
			}
		}
		var res Status
		if a.Result != nil {
			res = *a.Result
		}
		newActive[i] = activeState{
			stateIdx:     idx,
			completed:    a.Completed,
			result:       res,
			taskStatuses: slices.Clone(a.TaskStatuses),
		}
		activeSet[idx] = true
	}
	if len(newActive) > 0 {
		leaf := &st.states[newActive[len(newActive)-1].stateIdx]
		if len(leaf.children) > 0 && leaf.selectMode != StateSelectNone {
			return fmt.Errorf("%w: active chain ends at parent state %q with select %q and no active child", ErrInvalidStateTreeSnapshot, leaf.id, leaf.selectMode)
		}
	}

	// Phase 1d: validate pending delayed transitions.
	type pendingKey struct {
		stateIdx   int
		transIndex int
	}
	seenPending := make(map[pendingKey]bool, len(snap.Pending))
	newPending := make([]pendingTransition, len(snap.Pending))
	for i, p := range snap.Pending {
		idx, ok := st.idToIndex[p.State]
		if !ok {
			return fmt.Errorf("%w: pending transition references unknown state %q", ErrInvalidStateTreeSnapshot, p.State)
		}
		if !activeSet[idx] {
			return fmt.Errorf("%w: pending transition references inactive state %q", ErrInvalidStateTreeSnapshot, p.State)
		}
		s := &st.states[idx]
		if p.Transition < 0 || p.Transition >= len(s.transitions) {
			return fmt.Errorf("%w: pending transition index %d out of range for state %q", ErrInvalidStateTreeSnapshot, p.Transition, p.State)
		}
		tr := &s.transitions[p.Transition]
		if tr.delay <= 0 {
			return fmt.Errorf("%w: state %q transition %d has no delay", ErrInvalidStateTreeSnapshot, p.State, p.Transition)
		}
		if p.Remaining <= 0 || p.Remaining > tr.delay {
			return fmt.Errorf("%w: state %q transition %d remaining %d out of range [1, %d]", ErrInvalidStateTreeSnapshot, p.State, p.Transition, p.Remaining, tr.delay)
		}
		pk := pendingKey{idx, p.Transition}
		if seenPending[pk] {
			return fmt.Errorf("%w: duplicate pending transition (%q, %d)", ErrInvalidStateTreeSnapshot, p.State, p.Transition)
		}
		seenPending[pk] = true
		newPending[i] = pendingTransition{
			stateIdx:   idx,
			transIndex: p.Transition,
			remaining:  p.Remaining,
		}
	}

	// Phase 2: restore every task's BehaviorTreeSnapshot transactionally with rollback on error.
	type taskRef struct {
		stateID string
		taskIdx int
		action  string
		node    Node
		target  BehaviorTreeSnapshot
	}
	var refs []taskRef
	for i := range st.states {
		s := &st.states[i]
		for j, task := range s.tasks {
			refs = append(refs, taskRef{
				stateID: s.id,
				taskIdx: j,
				action:  task.action,
				node:    task.node,
				target:  snap.States[i].Tasks[j].Node,
			})
		}
	}
	if len(refs) > 0 {
		saved := make([]BehaviorTreeSnapshot, len(refs))
		for i, r := range refs {
			prev, err := SnapshotBehaviorTree(r.node)
			if err != nil {
				return fmt.Errorf("%w: state %q task %d (%q): capture rollback state: %w", ErrInvalidStateTreeSnapshot, r.stateID, r.taskIdx, r.action, err)
			}
			saved[i] = prev
		}
		for i, r := range refs {
			if err := RestoreBehaviorTree(r.node, r.target); err != nil {
				for j := i - 1; j >= 0; j-- {
					_ = RestoreBehaviorTree(refs[j].node, saved[j])
				}
				return fmt.Errorf("%w: state %q task %d (%q): %w", ErrInvalidStateTreeSnapshot, r.stateID, r.taskIdx, r.action, err)
			}
		}
	}

	// Phase 3: commit validated tree state (infallible).
	st.started = snap.Started
	st.finished = snap.Finished
	st.status = snap.Status
	st.active = newActive
	st.pending = newPending
	st.events = slices.Clone(snap.Events)
	return nil
}

package ai

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// StateTreeFormatVersion is the version of the YAML state tree format that [ParseStateTree] reads and [EncodeStateTree] writes.
const StateTreeFormatVersion = 1

// StateTreeSchemaURL is where the JSON Schema of version 1 state tree documents is published.
const StateTreeSchemaURL = "https://nsgo.games/schemas/statetree.v1.json"

// StateTreeSchemaComment is the first line [EncodeStateTree] writes so YAML language servers validate and complete state tree files automatically.
const StateTreeSchemaComment = "# yaml-language-server: $schema=" + StateTreeSchemaURL

const fixStateTreeDoc = "correct the state tree document to match its version 1 schema in https://nsgo.games/docs/ai/"

// StateSelectMode names how a state with children picks the child it enters.
type StateSelectMode string

const (
	// StateSelectFirst enters the first child, in file order, whose enter conditions pass; it is the default when select is omitted.
	StateSelectFirst StateSelectMode = "first"
	// StateSelectRandom enters a child drawn from the agent's deterministic random stream among those whose enter conditions pass.
	StateSelectRandom StateSelectMode = "random"
	// StateSelectNone enters no child on its own; its children are entered only by a transition that targets them.
	StateSelectNone StateSelectMode = "none"
)

// StateCompletion names when a state's tasks complete the state.
type StateCompletion string

const (
	// StateCompleteAll completes the state once every task has finished; it is the default when completeWhen is omitted.
	StateCompleteAll StateCompletion = "all"
	// StateCompleteAny completes the state as soon as one task finishes.
	StateCompleteAny StateCompletion = "any"
)

// StateTransitionTrigger names what fires a state transition.
type StateTransitionTrigger string

const (
	// StateTriggerCompleted fires when the state completes, whether it succeeded or failed.
	StateTriggerCompleted StateTransitionTrigger = "completed"
	// StateTriggerSucceeded fires when the state completes successfully.
	StateTriggerSucceeded StateTransitionTrigger = "succeeded"
	// StateTriggerFailed fires when the state completes because a task failed.
	StateTriggerFailed StateTransitionTrigger = "failed"
	// StateTriggerCondition fires while every condition of the transition holds.
	StateTriggerCondition StateTransitionTrigger = "condition"
	// StateTriggerEvent fires when the event the transition names is sent to the tree.
	StateTriggerEvent StateTransitionTrigger = "event"
)

// The control targets a transition may name instead of a state.
const (
	// StateTargetNext moves to the next sibling of the state that owns the transition.
	StateTargetNext = "next"
	// StateTargetParent moves to the parent of the state that owns the transition.
	StateTargetParent = "parent"
	// StateTargetSucceed ends the tree successfully.
	StateTargetSucceed = "succeed"
	// StateTargetFail ends the tree with a failure.
	StateTargetFail = "fail"
)

// StateTreeDoc is the root of a versioned YAML state tree document (*.statetree.yaml): designer-authored states such as idle, patrol and combat, selected by enter conditions over the behavior tree blackboard, each running behavior tree actions as tasks and leaving through prioritized transitions.
type StateTreeDoc struct {
	// Version is the schema version; must equal StateTreeFormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Name is an optional human-readable identifier for this state tree.
	Name string `yaml:"name,omitempty"`
	// Parameters declares default parameter values substituted for "${name}" references in condition values and task params, so one tree serves several characters.
	Parameters map[string]any `yaml:"parameters,omitempty"`
	// Blackboard declares typed blackboard keys and optional initial defaults, as in a behavior tree.
	Blackboard []BTBlackboardKeyDoc `yaml:"blackboard,omitempty"`
	// States are the root states, selected in file order.
	States []StateDoc `yaml:"states" schema:"required,minItems=1"`

	sourceFile string
	sourceData []byte
}

// StateDoc is one state of a [StateTreeDoc]. Children keep file order, which breaks ties in selection and transitions.
type StateDoc struct {
	// ID names the state; it is unique in the tree, has no "/", and is none of next, parent, succeed and fail.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Enter lists blackboard conditions that must all hold for the state to be entered.
	Enter []StateConditionDoc `yaml:"enter,omitempty"`
	// Select picks how a state with children enters one: first (default), random or none. It is refused on a state without children.
	Select StateSelectMode `yaml:"select,omitempty" schema:"enum=first|random|none"`
	// Tasks are behavior tree actions, by registered name, that all tick while the state is active.
	Tasks []StateTaskDoc `yaml:"tasks,omitempty"`
	// CompleteWhen decides when the tasks complete the state: all (default) or any. It is refused on a state without tasks.
	CompleteWhen StateCompletion `yaml:"completeWhen,omitempty" schema:"enum=any|all"`
	// Transitions leave the state; the highest priority wins, then the deepest state, then file order.
	Transitions []StateTransitionDoc `yaml:"transitions,omitempty"`
	// Children are the nested states, in file order.
	Children []StateDoc `yaml:"children,omitempty"`
}

// StateConditionDoc checks one blackboard key with the behavior tree condition vocabulary.
type StateConditionDoc struct {
	// Key is the blackboard key to check.
	Key string `yaml:"key" schema:"required,minLength=1"`
	// Op is the comparison operator: eq, ne, lt, lte, gt, gte, set, or unset.
	Op BlackboardOp `yaml:"op" schema:"required,enum=eq|ne|lt|lte|gt|gte|set|unset"`
	// Value is the comparison operand or a "${param}" reference (required for eq, ne, lt, lte, gt, gte; omitted for set and unset).
	Value *any `yaml:"value,omitempty"`
	// ValueType optionally specifies the blackboard type of Value (bool, int, float, string, vec2, vec3, or entity) when the key is not declared.
	ValueType BlackboardKindName `yaml:"valueType,omitempty" schema:"enum=bool|int|float|string|vec2|vec3|entity"`
}

// StateTaskDoc names a behavior tree action registered in BTBindings and its typed parameters.
type StateTaskDoc struct {
	// Action names the game-registered action factory, the same names behavior tree action nodes use.
	Action string `yaml:"action" schema:"required,minLength=1"`
	// Params supplies typed parameters to the action.
	Params map[string]any `yaml:"params,omitempty"`
}

// StateTransitionDoc moves the tree to another state when its trigger fires.
type StateTransitionDoc struct {
	// Trigger is what fires the transition: completed, succeeded, failed, condition, or event. The key is not "on", which YAML 1.1 readers take for the boolean true.
	Trigger StateTransitionTrigger `yaml:"trigger" schema:"required,enum=completed|succeeded|failed|condition|event"`
	// Event names the event that fires the transition; required for trigger: event and refused otherwise.
	Event string `yaml:"event,omitempty"`
	// Conditions are blackboard conditions that must all hold; required for trigger: condition and refused otherwise.
	Conditions []StateConditionDoc `yaml:"conditions,omitempty"`
	// To is the target: a state id, a state path from the root such as combat/attack, or one of next, parent, succeed, and fail.
	To string `yaml:"to" schema:"required,minLength=1"`
	// Priority orders transitions that fire in the same step; the highest wins.
	Priority int `yaml:"priority,omitempty"`
	// Delay is the number of steps between the trigger and the transition; the transition is cancelled if its state exits first.
	Delay int `yaml:"delay,omitempty" schema:"minimum=0"`
	// Restart re-enters a target state that is already active instead of keeping its running tasks; refused for succeed and fail.
	Restart bool `yaml:"restart,omitempty"`
}

// ParseStateTree decodes and validates one version 1 state tree document. Unknown fields, unsupported versions, invalid conditions, duplicate ids, unresolved transition targets and trailing YAML documents are refused with a [*loaderr.Error].
func ParseStateTree(data []byte) (*StateTreeDoc, error) {
	return ParseStateTreeWith(data, "")
}

// ParseStateTreeWith is [ParseStateTree] with a source file name attached to returned errors.
func ParseStateTreeWith(data []byte, file string) (*StateTreeDoc, error) {
	doc, err := parseStateTreeDoc(data)
	if err != nil {
		return nil, loaderr.Locate(err, file, data, fixStateTreeDoc)
	}
	doc.sourceFile = file
	doc.sourceData = bytes.Clone(data)
	return doc, nil
}

func parseStateTreeDoc(data []byte) (*StateTreeDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "ai: empty state tree document", Fix: fixStateTreeDoc}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc StateTreeDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("ai: decode state tree: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{
				Line:    btTrailingDocumentLine(data),
				Problem: "ai: unexpected trailing YAML document in state tree",
				Fix:     "keep one state tree per file; remove the --- and the document after it",
			}
		}
		return nil, fmt.Errorf("ai: decode state tree: %w", err)
	}
	if err := ValidateStateTree(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// LoadStateTreeFS reads name from fsys and parses it as a state tree.
func LoadStateTreeFS(fsys fs.FS, name string) (*StateTreeDoc, error) {
	if fsys == nil {
		return nil, &loaderr.Error{File: name, Problem: "ai: nil filesystem", Fix: "pass a non-nil fs.FS"}
	}
	cleanName := cleanBTPath(name)
	data, err := fs.ReadFile(fsys, cleanName)
	if err != nil {
		return nil, &loaderr.Error{
			File:    cleanName,
			Problem: fmt.Sprintf("ai: read state tree %q: %v", cleanName, err),
			Fix:     "ensure the state tree file exists in the filesystem",
			Err:     err,
		}
	}
	return ParseStateTreeWith(data, cleanName)
}

// EncodeStateTree validates doc and serializes it as deterministic 2-space YAML in fixed field order prefixed with [StateTreeSchemaComment].
func EncodeStateTree(doc *StateTreeDoc) ([]byte, error) {
	if err := ValidateStateTree(doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(StateTreeSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("ai: encode state tree: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("ai: encode state tree: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidateStateTree checks that doc conforms to the version 1 state tree schema, including that every transition target names a state of the tree or a control target.
func ValidateStateTree(doc *StateTreeDoc) error {
	if doc == nil {
		return &loaderr.Error{Problem: "ai: nil state tree document", Fix: fixStateTreeDoc}
	}
	if doc.Version != StateTreeFormatVersion {
		return &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("ai: unsupported state tree version %d", doc.Version),
			Expected: fmt.Sprint(StateTreeFormatVersion),
			Fix:      fmt.Sprintf("set version to %d", StateTreeFormatVersion),
		}
	}
	if err := validateBTParamsMap(doc.Parameters, "parameters"); err != nil {
		return err
	}
	declaredKeys, err := validateBTBlackboard(doc.Blackboard)
	if err != nil {
		return err
	}
	if len(doc.States) == 0 {
		return &loaderr.Error{Field: "states", Problem: "ai: state tree has no states", Fix: "add at least one root state"}
	}
	v := stateTreeValidator{doc: doc, keys: declaredKeys, ids: map[string]bool{}, paths: map[string]bool{}}
	if err := v.states(doc.States, "states", ""); err != nil {
		return err
	}
	return v.targets(doc.States, "states")
}

type stateTreeValidator struct {
	doc   *StateTreeDoc
	keys  map[string]BlackboardKind
	ids   map[string]bool
	paths map[string]bool
}

func isStateControlTarget(s string) bool {
	switch s {
	case StateTargetNext, StateTargetParent, StateTargetSucceed, StateTargetFail:
		return true
	}
	return false
}

func (v *stateTreeValidator) states(states []StateDoc, field, parentPath string) error {
	for i := range states {
		s := &states[i]
		sf := loaderr.Join(field, i)
		if strings.TrimSpace(s.ID) == "" {
			return &loaderr.Error{Field: loaderr.Join(sf, "id"), Problem: "ai: state id is empty", Fix: "set id to a non-empty state name"}
		}
		if strings.Contains(s.ID, "/") {
			return &loaderr.Error{Field: loaderr.Join(sf, "id"), Problem: fmt.Sprintf("ai: state id %q contains /", s.ID), Fix: "remove / from the id; / only separates ids in a transition's state path"}
		}
		if isStateControlTarget(s.ID) {
			return &loaderr.Error{Field: loaderr.Join(sf, "id"), Problem: fmt.Sprintf("ai: state id %q is a transition control target", s.ID), Fix: "rename the state; next, parent, succeed and fail are reserved"}
		}
		if v.ids[s.ID] {
			return &loaderr.Error{Field: loaderr.Join(sf, "id"), Problem: fmt.Sprintf("ai: duplicate state id %q", s.ID), Fix: "give every state in the tree a unique id"}
		}
		v.ids[s.ID] = true
		path := s.ID
		if parentPath != "" {
			path = parentPath + "/" + s.ID
		}
		v.paths[path] = true
		for j := range s.Enter {
			if err := v.condition(&s.Enter[j], loaderr.Join(sf, "enter", j)); err != nil {
				return err
			}
		}
		switch s.Select {
		case "", StateSelectFirst, StateSelectRandom, StateSelectNone:
		default:
			return &loaderr.Error{Field: loaderr.Join(sf, "select"), Problem: fmt.Sprintf("ai: state %q has unknown select %q", s.ID, s.Select), Expected: "one of first, random, none", Fix: "set select to first, random or none"}
		}
		if s.Select != "" && len(s.Children) == 0 {
			return &loaderr.Error{Field: loaderr.Join(sf, "select"), Problem: fmt.Sprintf("ai: state %q sets select but has no children", s.ID), Fix: "remove select or add children"}
		}
		for j := range s.Tasks {
			t := &s.Tasks[j]
			tf := loaderr.Join(sf, "tasks", j)
			if strings.TrimSpace(t.Action) == "" {
				return &loaderr.Error{Field: loaderr.Join(tf, "action"), Problem: "ai: state task action is empty", Fix: "set action to a registered behavior tree action name"}
			}
			if err := validateBTParamsMap(t.Params, loaderr.Join(tf, "params")); err != nil {
				return err
			}
		}
		switch s.CompleteWhen {
		case "", StateCompleteAll, StateCompleteAny:
		default:
			return &loaderr.Error{Field: loaderr.Join(sf, "completeWhen"), Problem: fmt.Sprintf("ai: state %q has unknown completeWhen %q", s.ID, s.CompleteWhen), Expected: "one of any, all", Fix: "set completeWhen to any or all"}
		}
		if s.CompleteWhen != "" && len(s.Tasks) == 0 {
			return &loaderr.Error{Field: loaderr.Join(sf, "completeWhen"), Problem: fmt.Sprintf("ai: state %q sets completeWhen but has no tasks", s.ID), Fix: "remove completeWhen or add tasks"}
		}
		for j := range s.Transitions {
			if err := v.transition(&s.Transitions[j], loaderr.Join(sf, "transitions", j)); err != nil {
				return err
			}
		}
		if err := v.states(s.Children, loaderr.Join(sf, "children"), path); err != nil {
			return err
		}
	}
	return nil
}

func (v *stateTreeValidator) transition(t *StateTransitionDoc, field string) error {
	switch t.Trigger {
	case StateTriggerCompleted, StateTriggerSucceeded, StateTriggerFailed, StateTriggerCondition, StateTriggerEvent:
	default:
		return &loaderr.Error{Field: loaderr.Join(field, "trigger"), Problem: fmt.Sprintf("ai: unknown transition trigger %q", t.Trigger), Expected: "one of completed, succeeded, failed, condition, event", Fix: "set trigger to a supported trigger"}
	}
	if t.Trigger == StateTriggerEvent && strings.TrimSpace(t.Event) == "" {
		return &loaderr.Error{Field: loaderr.Join(field, "event"), Problem: "ai: an event transition names no event", Fix: "set event to the name of the event that fires the transition"}
	}
	if t.Trigger != StateTriggerEvent && t.Event != "" {
		return &loaderr.Error{Field: loaderr.Join(field, "event"), Problem: fmt.Sprintf("ai: event is set on a transition triggered by %s", t.Trigger), Fix: "remove event or set trigger to event"}
	}
	if t.Trigger == StateTriggerCondition && len(t.Conditions) == 0 {
		return &loaderr.Error{Field: loaderr.Join(field, "conditions"), Problem: "ai: a condition transition has no conditions", Fix: "add the blackboard conditions that fire the transition"}
	}
	if t.Trigger != StateTriggerCondition && len(t.Conditions) > 0 {
		return &loaderr.Error{Field: loaderr.Join(field, "conditions"), Problem: fmt.Sprintf("ai: conditions are set on a transition triggered by %s", t.Trigger), Fix: "remove conditions or set trigger to condition"}
	}
	for i := range t.Conditions {
		if err := v.condition(&t.Conditions[i], loaderr.Join(field, "conditions", i)); err != nil {
			return err
		}
	}
	if strings.TrimSpace(t.To) == "" {
		return &loaderr.Error{Field: loaderr.Join(field, "to"), Problem: "ai: transition target is empty", Fix: "set to to a state id, a state path, or next, parent, succeed or fail"}
	}
	if t.Delay < 0 {
		return &loaderr.Error{Field: loaderr.Join(field, "delay"), Problem: fmt.Sprintf("ai: transition delay %d is negative", t.Delay), Fix: "use a non-negative number of steps"}
	}
	if t.Restart && (t.To == StateTargetSucceed || t.To == StateTargetFail) {
		return &loaderr.Error{Field: loaderr.Join(field, "restart"), Problem: fmt.Sprintf("ai: restart is set on a transition to %s", t.To), Fix: "remove restart; it only applies to a target state"}
	}
	return nil
}

// targets checks, once every state is known, that each transition's to names a state id, a state path from the root, or a control target.
func (v *stateTreeValidator) targets(states []StateDoc, field string) error {
	for i := range states {
		s := &states[i]
		sf := loaderr.Join(field, i)
		for j, t := range s.Transitions {
			if isStateControlTarget(t.To) || v.ids[t.To] || v.paths[t.To] {
				continue
			}
			return &loaderr.Error{
				Field:   loaderr.Join(sf, "transitions", j, "to"),
				Problem: fmt.Sprintf("ai: transition target %q names no state", t.To),
				Fix:     "set to to the id or root path of a state in this tree, or to next, parent, succeed or fail",
			}
		}
		if err := v.targets(s.Children, loaderr.Join(sf, "children")); err != nil {
			return err
		}
	}
	return nil
}

func (v *stateTreeValidator) condition(c *StateConditionDoc, field string) error {
	if strings.TrimSpace(c.Key) == "" {
		return &loaderr.Error{Field: loaderr.Join(field, "key"), Problem: "ai: condition key is empty", Expected: "non-empty blackboard key name", Fix: "set key to the blackboard key to check"}
	}
	if !c.Op.Valid() {
		return &loaderr.Error{Field: loaderr.Join(field, "op"), Problem: fmt.Sprintf("ai: unknown condition op %q", c.Op), Expected: "one of eq, ne, lt, lte, gt, gte, set, unset", Fix: "set op to a supported comparison operator"}
	}
	if !c.Op.NeedsValue() {
		if c.Value != nil {
			return &loaderr.Error{Field: loaderr.Join(field, "value"), Problem: fmt.Sprintf("ai: condition op %q takes no value", c.Op), Fix: "remove value when using set or unset"}
		}
		if c.ValueType != "" {
			return &loaderr.Error{Field: loaderr.Join(field, "valueType"), Problem: fmt.Sprintf("ai: valueType cannot be set for op %q", c.Op), Fix: "remove valueType when using set or unset"}
		}
		return nil
	}
	if c.Value == nil {
		return &loaderr.Error{Field: loaderr.Join(field, "value"), Problem: fmt.Sprintf("ai: condition op %q requires a value", c.Op), Expected: "comparison value", Fix: "add value for the comparison"}
	}
	kind := v.keys[c.Key]
	if c.ValueType != "" {
		k, ok := c.ValueType.Kind()
		if !ok {
			return &loaderr.Error{Field: loaderr.Join(field, "valueType"), Problem: fmt.Sprintf("ai: unknown valueType %q", c.ValueType), Expected: "one of bool, int, float, string, vec2, vec3, entity", Fix: "set valueType to a supported blackboard type"}
		}
		kind = k
	}
	raw := *c.Value
	if name, isParam := parseParamPlaceholder(raw); isParam {
		def, ok := v.doc.Parameters[name]
		if !ok {
			return nil
		}
		raw = def
	}
	val, err := decodeBlackboardValue(raw, kind)
	if err != nil {
		return &loaderr.Error{Field: loaderr.Join(field, "value"), Problem: fmt.Sprintf("ai: invalid condition value: %v", err), Fix: "provide a valid scalar or [x, y] / [x, y, z] vector value"}
	}
	return checkOpKindCompatible(c.Op, val.Kind, loaderr.Join(field, "op"))
}

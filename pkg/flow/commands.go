package flow

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// CommandsSnapshotVersion is the [CommandsSnapshot] schema version written by [Commands.Snapshot] and read by [Commands.Restore].
const CommandsSnapshotVersion = 1

const maxCallDepth = 64

var (
	// ErrUnknownCommand reports calling a command name not present in a [CommandRegistry].
	ErrUnknownCommand = errors.New("flow: unknown command")
	// ErrInvalidCommand reports a malformed command registration, argument, or runtime execution error.
	ErrInvalidCommand = errors.New("flow: invalid command")
	// ErrNoPendingWait reports calling Continue, Choose, or Complete* when the interpreter is not paused on that wait kind.
	ErrNoPendingWait = errors.New("flow: no pending wait")
	// ErrInvalidChoice reports an out-of-range index passed to [Commands.Choose].
	ErrInvalidChoice = errors.New("flow: invalid choice")
	// ErrCallDepthExceeded reports nested run/if/choose command frames exceeding maxCallDepth.
	ErrCallDepthExceeded = errors.New("flow: command call depth exceeded")
)

// CommandWaitKind identifies why a [Commands] interpreter is currently paused.
type CommandWaitKind string

const (
	WaitNone     CommandWaitKind = ""
	WaitTime     CommandWaitKind = "time"
	WaitSay      CommandWaitKind = "say"
	WaitChoice   CommandWaitKind = "choice"
	WaitMove     CommandWaitKind = "move"
	WaitDialogue CommandWaitKind = "dialogue"
	WaitCall     CommandWaitKind = "call"
)

// CommandParamKind is the value type of one parameter on a game-registered command.
type CommandParamKind string

const (
	ParamBool   CommandParamKind = "bool"
	ParamInt    CommandParamKind = "int"
	ParamFloat  CommandParamKind = "float"
	ParamString CommandParamKind = "string"
)

// Valid reports whether k is a supported [CommandParamKind].
func (k CommandParamKind) Valid() bool {
	switch k {
	case ParamBool, ParamInt, ParamFloat, ParamString:
		return true
	}
	return false
}

// CommandParam declares one typed parameter of a game-registered [CommandSpec].
type CommandParam struct {
	Name     string
	Kind     CommandParamKind
	Required bool
	Default  any
	Min      *float64
	Max      *float64
	Enum     []string
	Doc      string
}

// CommandContext passes runtime stores to a game-registered command handler.
type CommandContext struct {
	Vars     *Vars
	ObjectID string
	Self     map[string]bool
}

// CommandResult reports whether a game-registered command finished immediately or returned a [Step] to drive until done.
type CommandResult struct {
	// Step, if non-nil, pauses the interpreter until Step.Update returns done=true.
	Step Step
	// Wait, when true with Step == nil, pauses in WaitCall until [Commands.CompleteCall] is called.
	Wait bool
}

// CommandSpec defines a game-registered command callable via `call: {name, args}` and checked at load time.
type CommandSpec struct {
	Name   string
	Doc    string
	Params []CommandParam
	Run    func(ctx *CommandContext, args map[string]any) (CommandResult, error)
}

// CommandRegistry stores game-registered commands and validates `call` commands against their typed parameter schemas.
type CommandRegistry struct {
	specs map[string]CommandSpec
}

// NewCommandRegistry returns an empty [CommandRegistry].
func NewCommandRegistry() *CommandRegistry {
	return &CommandRegistry{specs: make(map[string]CommandSpec)}
}

// Register adds spec to r, validating parameter names, kinds, defaults, bounds, and enums.
func (r *CommandRegistry) Register(spec CommandSpec) error {
	if r == nil {
		return fmt.Errorf("%w: nil command registry", ErrInvalidCommand)
	}
	if strings.TrimSpace(spec.Name) == "" {
		return fmt.Errorf("%w: empty command name", ErrInvalidCommand)
	}
	if _, dup := r.specs[spec.Name]; dup {
		return fmt.Errorf("%w: duplicate command %q", ErrInvalidCommand, spec.Name)
	}
	seen := make(map[string]struct{}, len(spec.Params))
	params := make([]CommandParam, len(spec.Params))
	for i, p := range spec.Params {
		if strings.TrimSpace(p.Name) == "" {
			return fmt.Errorf("%w: command %q param %d has empty name", ErrInvalidCommand, spec.Name, i)
		}
		if _, dup := seen[p.Name]; dup {
			return fmt.Errorf("%w: command %q duplicate param %q", ErrInvalidCommand, spec.Name, p.Name)
		}
		seen[p.Name] = struct{}{}
		if !p.Kind.Valid() {
			return fmt.Errorf("%w: command %q param %q has unknown kind %q", ErrInvalidCommand, spec.Name, p.Name, p.Kind)
		}
		if p.Kind != ParamInt && p.Kind != ParamFloat {
			if p.Min != nil || p.Max != nil {
				return fmt.Errorf("%w: command %q param %q of kind %s cannot set min/max", ErrInvalidCommand, spec.Name, p.Name, p.Kind)
			}
		} else {
			if p.Min != nil {
				if err := validateParamBound(*p.Min, p.Kind); err != nil {
					return fmt.Errorf("%w: command %q param %q min: %w", ErrInvalidCommand, spec.Name, p.Name, err)
				}
			}
			if p.Max != nil {
				if err := validateParamBound(*p.Max, p.Kind); err != nil {
					return fmt.Errorf("%w: command %q param %q max: %w", ErrInvalidCommand, spec.Name, p.Name, err)
				}
			}
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				return fmt.Errorf("%w: command %q param %q min (%g) > max (%g)", ErrInvalidCommand, spec.Name, p.Name, *p.Min, *p.Max)
			}
		}
		if len(p.Enum) > 0 && p.Kind != ParamString {
			return fmt.Errorf("%w: command %q param %q enum is valid only for string params", ErrInvalidCommand, spec.Name, p.Name)
		}
		if p.Default != nil {
			norm, err := coerceCommandParam(p, p.Default)
			if err != nil {
				return fmt.Errorf("%w: command %q param %q default: %w", ErrInvalidCommand, spec.Name, p.Name, err)
			}
			p.Default = norm
		}
		if p.Min != nil {
			v := *p.Min
			p.Min = &v
		}
		if p.Max != nil {
			v := *p.Max
			p.Max = &v
		}
		if len(p.Enum) > 0 {
			p.Enum = slices.Clone(p.Enum)
		}
		params[i] = p
	}
	spec.Params = params
	if r.specs == nil {
		r.specs = make(map[string]CommandSpec)
	}
	r.specs[spec.Name] = spec
	return nil
}

// MustRegister calls Register and panics on error.
func (r *CommandRegistry) MustRegister(spec CommandSpec) {
	if err := r.Register(spec); err != nil {
		panic(err)
	}
}

// Lookup returns the registered command spec for name, if any.
func (r *CommandRegistry) Lookup(name string) (CommandSpec, bool) {
	if r == nil || r.specs == nil {
		return CommandSpec{}, false
	}
	s, ok := r.specs[name]
	return s, ok
}

// Names returns all registered command names in sorted order.
func (r *CommandRegistry) Names() []string {
	if r == nil || len(r.specs) == 0 {
		return nil
	}
	return sortedKeys(r.specs)
}

func (r *CommandRegistry) validateCall(field string, c CallCommand) error {
	spec, ok := r.Lookup(c.Name)
	if !ok {
		return loaderr.Errorf(loaderr.Join(field, "call", "name"), "register the command or use a registered command name", "%w: %w: %q", ErrInvalidMapEvent, ErrUnknownCommand, c.Name)
	}
	_, err := resolveCallArgs(field, spec, c.Args)
	return err
}

func resolveCallArgs(field string, spec CommandSpec, raw map[string]any) (map[string]any, error) {
	byName := make(map[string]CommandParam, len(spec.Params))
	for _, p := range spec.Params {
		byName[p.Name] = p
	}
	for _, k := range sortedKeys(raw) {
		if _, ok := byName[k]; !ok {
			return nil, loaderr.Errorf(loaderr.Join(field, "call", "args", k), fmt.Sprintf("remove unknown argument %q for command %q", k, spec.Name), "%w: command %q has unknown arg %q", ErrInvalidMapEvent, spec.Name, k)
		}
	}
	resolved := make(map[string]any, len(spec.Params))
	for _, p := range spec.Params {
		val, ok := raw[p.Name]
		if !ok {
			if p.Required {
				return nil, loaderr.Errorf(loaderr.Join(field, "call", "args"), fmt.Sprintf("provide required arg %q for command %q", p.Name, spec.Name), "%w: command %q missing required arg %q", ErrInvalidMapEvent, spec.Name, p.Name)
			}
			if p.Default != nil {
				resolved[p.Name] = p.Default
			} else {
				resolved[p.Name] = zeroCommandParam(p.Kind)
			}
			continue
		}
		norm, err := coerceCommandParam(p, val)
		if err != nil {
			return nil, loaderr.Errorf(loaderr.Join(field, "call", "args", p.Name), fmt.Sprintf("pass a valid %s value for %q", p.Kind, p.Name), "%w: command %q arg %q: %w", ErrInvalidMapEvent, spec.Name, p.Name, err)
		}
		resolved[p.Name] = norm
	}
	return resolved, nil
}

func zeroCommandParam(k CommandParamKind) any {
	switch k {
	case ParamBool:
		return false
	case ParamInt:
		return 0
	case ParamFloat:
		return 0.0
	default:
		return ""
	}
}

func validateParamBound(n float64, k CommandParamKind) error {
	if math.IsNaN(n) || math.IsInf(n, 0) {
		return errors.New("must be finite")
	}
	if k == ParamInt && math.Trunc(n) != n {
		return fmt.Errorf("int bound must be whole, got %g", n)
	}
	return nil
}

func coerceCommandParam(p CommandParam, val any) (any, error) {
	switch p.Kind {
	case ParamBool:
		b, ok := val.(bool)
		if !ok {
			return nil, fmt.Errorf("expects bool, got %T", val)
		}
		return b, nil
	case ParamString:
		s, ok := val.(string)
		if !ok {
			return nil, fmt.Errorf("expects string, got %T", val)
		}
		if len(p.Enum) > 0 && !slices.Contains(p.Enum, s) {
			return nil, fmt.Errorf("must be one of %s, got %q", strings.Join(p.Enum, ", "), s)
		}
		return s, nil
	case ParamInt:
		iv, ok := toExactInt(val)
		if !ok {
			return nil, fmt.Errorf("expects int, got %T", val)
		}
		if p.Min != nil && float64(iv) < *p.Min {
			return nil, fmt.Errorf("value %d < min %g", iv, *p.Min)
		}
		if p.Max != nil && float64(iv) > *p.Max {
			return nil, fmt.Errorf("value %d > max %g", iv, *p.Max)
		}
		return iv, nil
	case ParamFloat:
		fv, ok := toFiniteFloat(val)
		if !ok {
			return nil, fmt.Errorf("expects finite number, got %T", val)
		}
		if p.Min != nil && fv < *p.Min {
			return nil, fmt.Errorf("value %g < min %g", fv, *p.Min)
		}
		if p.Max != nil && fv > *p.Max {
			return nil, fmt.Errorf("value %g > max %g", fv, *p.Max)
		}
		return fv, nil
	default:
		return nil, fmt.Errorf("unknown kind %q", p.Kind)
	}
}

// EventPageContext supplies the state against which [EventConditions] and [MapEventDoc.ActivePageWith] evaluate.
type EventPageContext struct {
	Vars      *Vars
	ObjectID  string
	Self      map[string]bool
	Switches  map[string]bool
	Variables map[string]int
	Items     map[string]int
	ItemCount func(item string) int
	Funcs     map[string]expr.Func
}

func (c EventPageContext) selfVal(key string) bool {
	if c.Vars != nil && c.ObjectID != "" {
		sv := c.Vars.Self(c.ObjectID)
		if sv.Has(key) {
			return sv.Bool(key)
		}
	}
	return c.Self[key]
}

func (c EventPageContext) switchVal(key string) bool {
	if c.Vars != nil && c.Vars.Has(key) {
		if b, err := c.Vars.Bool(key); err == nil {
			return b
		}
	}
	return c.Switches[key]
}

func (c EventPageContext) varNumber(key string) float64 {
	if c.Vars != nil && c.Vars.Has(key) {
		if v, ok := c.Vars.Get(key); ok {
			if f, ok := toFiniteFloat(v); ok {
				return f
			}
		}
	}
	return float64(c.Variables[key])
}

func (c EventPageContext) itemCount(item string) int {
	if c.ItemCount != nil {
		return c.ItemCount(item)
	}
	return c.Items[item]
}

// EvaluateConditions evaluates cond against ctx. All specified self, switches, variables, items, and expr conditions must hold.
func EvaluateConditions(cond EventConditions, ctx EventPageContext) (bool, error) {
	for k, v := range cond.Self {
		if ctx.selfVal(k) != v {
			return false, nil
		}
	}
	for k, v := range cond.Switches {
		if ctx.switchVal(k) != v {
			return false, nil
		}
	}
	for k, v := range cond.Variables {
		if ctx.varNumber(k) < float64(v) {
			return false, nil
		}
	}
	for k, v := range cond.Items {
		if ctx.itemCount(k) < v {
			return false, nil
		}
	}
	if cond.Expr != "" {
		val, err := evalExprValue(cond.Expr, exprEvalEnv{
			vars:      ctx.Vars,
			objectID:  ctx.ObjectID,
			self:      ctx.Self,
			switches:  ctx.Switches,
			variables: ctx.Variables,
			itemCount: ctx.itemCount,
			funcs:     ctx.Funcs,
		})
		if err != nil {
			return false, err
		}
		b, ok := val.AsBool()
		if !ok {
			return false, fmt.Errorf("%w: condition %q returned %s, want bool", ErrInvalidMapEvent, cond.Expr, val.Kind)
		}
		return b, nil
	}
	return true, nil
}

// ChoiceInfo describes one available option presented by a paused `choose` command.
type ChoiceInfo struct {
	Index     int
	Text      string
	OrigIndex int
}

// ChoosePrompt holds the prompt and available options of a paused `choose` command.
type ChoosePrompt struct {
	Prompt  string
	Choices []ChoiceInfo
}

// CommandsOptions configures a [Commands] interpreter (or [NewEventRunnerWith]).
type CommandsOptions struct {
	Vars       *Vars
	ObjectID   string
	Self       map[string]bool
	Variables  map[string]int
	Registry   *CommandRegistry
	Lists      map[string][]EventCommand
	Funcs      map[string]expr.Func
	ItemCount  func(item string) int
	OnSay      func(SayCommand) bool
	OnChoose   func(ChoosePrompt)
	OnGive     func(ItemCommand) error
	OnTake     func(ItemCommand) error
	OnMove     func(MoveCommand) Step
	OnTransfer func(TransferCommand) error
	OnSound    func(SoundCommand)
	OnDialogue func(node string) Step
}

const (
	frameRoot   = "root"
	frameList   = "list"
	frameThen   = "then"
	frameElse   = "else"
	frameChoice = "choice"
)

// CommandFrameSnapshot saves one frame on a [Commands] execution stack.
type CommandFrameSnapshot struct {
	Kind        string `json:"kind" yaml:"kind"`
	List        string `json:"list,omitempty" yaml:"list,omitempty"`
	CmdIndex    int    `json:"cmdIndex,omitempty" yaml:"cmdIndex,omitempty"`
	ChoiceIndex int    `json:"choiceIndex,omitempty" yaml:"choiceIndex,omitempty"`
	Next        int    `json:"next" yaml:"next"`
}

// CommandsSnapshot is a deterministic YAML/JSON snapshot of a [Commands] interpreter.
type CommandsSnapshot struct {
	Version        int                    `json:"version" yaml:"version"`
	Frames         []CommandFrameSnapshot `json:"frames,omitempty" yaml:"frames,omitempty"`
	WaitKind       CommandWaitKind        `json:"waitKind,omitempty" yaml:"waitKind,omitempty"`
	Waiting        time.Duration          `json:"waiting,omitempty" yaml:"waiting,omitempty"`
	PendingChoices []int                  `json:"pendingChoices,omitempty" yaml:"pendingChoices,omitempty"`
	Self           map[string]bool        `json:"self,omitempty" yaml:"self,omitempty"`
	Variables      map[string]int         `json:"variables,omitempty" yaml:"variables,omitempty"`
	Locals         map[string]any         `json:"locals,omitempty" yaml:"locals,omitempty"`
}

type commandFrame struct {
	kind        string
	list        string
	cmdIndex    int
	choiceIndex int
	cmds        []EventCommand
	next        int
}

// Commands is a resumable, non-blocking interpreter of [EventCommand] lists.
// Commands that pause (wait, choose, interactive say, move with wait, dialogue, async call)
// return from Update and resume on later steps, and Snapshot captures the full call stack and wait state.
type Commands struct {
	opts           CommandsOptions
	root           []EventCommand
	frames         []commandFrame
	waitKind       CommandWaitKind
	waiting        time.Duration
	pendingSay     SayCommand
	pendingPrompt  ChoosePrompt
	pendingOrig    []int
	activeStep     Step
	bgSteps        []Step
	self           map[string]bool
	variables      map[string]int
	locals         map[string]any
	waitingChecked bool
}

// NewCommands returns an idle [Commands] interpreter configured with opts.
func NewCommands(opts CommandsOptions) *Commands {
	c := &Commands{}
	c.SetOptions(opts)
	return c
}

// SetOptions updates the interpreter's stores, registries, and callbacks.
func (c *Commands) SetOptions(opts CommandsOptions) {
	if c == nil {
		return
	}
	c.opts = opts
	if opts.Self != nil {
		c.self = opts.Self
	} else if c.self == nil {
		c.self = map[string]bool{}
	}
	if opts.Variables != nil {
		c.variables = opts.Variables
	} else if c.variables == nil {
		c.variables = map[string]int{}
	}
	if c.locals == nil {
		c.locals = map[string]any{}
	}
}

// Start begins executing cmds from index 0, replacing any running execution.
func (c *Commands) Start(cmds []EventCommand) error {
	if c == nil {
		return fmt.Errorf("%w: nil Commands", ErrInvalidCommand)
	}
	c.root = slices.Clone(cmds)
	c.frames = []commandFrame{{kind: frameRoot, cmds: c.root, next: 0}}
	c.waitKind = WaitNone
	c.waiting = 0
	c.pendingSay = SayCommand{}
	c.pendingPrompt = ChoosePrompt{}
	c.pendingOrig = nil
	c.cancelActiveStep()
	return nil
}

// StartList begins executing the named list from [CommandsOptions.Lists].
func (c *Commands) StartList(name string) error {
	if c == nil {
		return fmt.Errorf("%w: nil Commands", ErrInvalidCommand)
	}
	list, ok := c.opts.Lists[name]
	if !ok {
		return fmt.Errorf("%w: unknown command list %q", ErrInvalidCommand, name)
	}
	c.root = nil
	c.frames = []commandFrame{{kind: frameList, list: name, cmds: list, next: 0}}
	c.waitKind = WaitNone
	c.waiting = 0
	c.pendingSay = SayCommand{}
	c.pendingPrompt = ChoosePrompt{}
	c.pendingOrig = nil
	c.cancelActiveStep()
	return nil
}

// Running reports whether a command list is currently active (running or paused).
func (c *Commands) Running() bool {
	return c != nil && len(c.frames) > 0
}

// Waiting reports why the interpreter is currently paused, or [WaitNone].
func (c *Commands) Waiting() CommandWaitKind {
	if !c.Running() {
		return WaitNone
	}
	return c.waitKind
}

// PendingSay returns the say command awaiting [Commands.Continue], if any.
func (c *Commands) PendingSay() (SayCommand, bool) {
	if !c.Running() || c.waitKind != WaitSay {
		return SayCommand{}, false
	}
	return c.pendingSay, true
}

// Continue resumes execution after a paused `say` command.
func (c *Commands) Continue() error {
	if !c.Running() || c.waitKind != WaitSay {
		return ErrNoPendingWait
	}
	c.waitKind = WaitNone
	c.pendingSay = SayCommand{}
	return nil
}

// PendingChoices returns the prompt and available choices when paused on `choose`.
func (c *Commands) PendingChoices() (ChoosePrompt, bool) {
	if !c.Running() || c.waitKind != WaitChoice {
		return ChoosePrompt{}, false
	}
	return ChoosePrompt{
		Prompt:  c.pendingPrompt.Prompt,
		Choices: slices.Clone(c.pendingPrompt.Choices),
	}, true
}

// Choose selects an available option index from [Commands.PendingChoices] and pushes its commands.
func (c *Commands) Choose(index int) error {
	if !c.Running() || c.waitKind != WaitChoice {
		return ErrNoPendingWait
	}
	if index < 0 || index >= len(c.pendingPrompt.Choices) {
		return fmt.Errorf("%w: %d (count %d)", ErrInvalidChoice, index, len(c.pendingPrompt.Choices))
	}
	top := &c.frames[len(c.frames)-1]
	cmdIdx := top.next - 1
	if cmdIdx < 0 || cmdIdx >= len(top.cmds) || top.cmds[cmdIdx].Choose == nil {
		return fmt.Errorf("%w: frame does not point to choose", ErrInvalidCommand)
	}
	origIdx := c.pendingOrig[index]
	opt := top.cmds[cmdIdx].Choose.Choices[origIdx]
	if len(opt.Commands) > 0 && len(c.frames) >= maxCallDepth {
		return ErrCallDepthExceeded
	}
	c.waitKind = WaitNone
	c.pendingPrompt = ChoosePrompt{}
	c.pendingOrig = nil
	if len(opt.Commands) > 0 {
		c.frames = append(c.frames, commandFrame{
			kind:        frameChoice,
			cmdIndex:    cmdIdx,
			choiceIndex: origIdx,
			cmds:        opt.Commands,
			next:        0,
		})
	}
	return nil
}

// CompleteMove resumes execution when paused on an externally driven `move` command.
func (c *Commands) CompleteMove() error {
	if !c.Running() || c.waitKind != WaitMove {
		return ErrNoPendingWait
	}
	c.cancelActiveStep()
	c.waitKind = WaitNone
	return nil
}

// SetActiveStep attaches an externally restored [Step] to an active WaitMove, WaitDialogue, or WaitCall pause.
func (c *Commands) SetActiveStep(st Step) {
	if !c.Running() {
		return
	}
	switch c.waitKind {
	case WaitMove, WaitDialogue, WaitCall:
		c.activeStep = st
	}
}

// CompleteDialogue resumes execution when paused on a `run: {dialogue}` command.
func (c *Commands) CompleteDialogue() error {
	if !c.Running() || c.waitKind != WaitDialogue {
		return ErrNoPendingWait
	}
	c.cancelActiveStep()
	c.waitKind = WaitNone
	return nil
}

// CompleteCall resumes execution when paused on an async `call` command.
func (c *Commands) CompleteCall() error {
	if !c.Running() || c.waitKind != WaitCall {
		return ErrNoPendingWait
	}
	c.cancelActiveStep()
	c.waitKind = WaitNone
	return nil
}

func (c *Commands) cancelActiveStep() {
	if c.activeStep != nil {
		c.activeStep.Cancel()
		c.activeStep = nil
	}
	for _, st := range c.bgSteps {
		if st != nil {
			st.Cancel()
		}
	}
	c.bgSteps = nil
}

// Update advances active waits, movement routes, and subsequent commands by dt without blocking.
// It returns whether the interpreter is idle after the step alongside any runtime error.
func (c *Commands) Update(dt time.Duration) (bool, error) {
	if c == nil {
		return true, nil
	}
	if dt < 0 {
		dt = 0
	}
	c.stepBackground(dt)
	if !c.Running() {
		return true, nil
	}

	switch c.waitKind {
	case WaitSay, WaitChoice:
		return false, nil
	case WaitTime:
		if dt < c.waiting {
			c.waiting -= dt
			return false, nil
		}
		dt -= c.waiting
		c.waiting = 0
		c.waitKind = WaitNone
	case WaitMove, WaitDialogue, WaitCall:
		if c.activeStep == nil {
			return false, nil
		}
		rem, done := c.activeStep.Update(dt)
		if !done {
			return false, nil
		}
		c.activeStep = nil
		c.waitKind = WaitNone
		dt = rem
	}

	for len(c.frames) > 0 {
		top := &c.frames[len(c.frames)-1]
		if top.next >= len(top.cmds) {
			c.frames = c.frames[:len(c.frames)-1]
			continue
		}
		cmd := top.cmds[top.next]
		top.next++

		paused, rem, err := c.execCommand(cmd, top.next-1, dt)
		if err != nil {
			c.frames = nil
			c.waitKind = WaitNone
			c.waiting = 0
			c.cancelActiveStep()
			return true, err
		}
		dt = rem
		if paused {
			return false, nil
		}
	}
	return true, nil
}

func (c *Commands) stepBackground(dt time.Duration) {
	if len(c.bgSteps) == 0 || dt <= 0 {
		return
	}
	w := 0
	for _, st := range c.bgSteps {
		if st == nil {
			continue
		}
		if _, done := st.Update(dt); !done {
			c.bgSteps[w] = st
			w++
		}
	}
	clear(c.bgSteps[w:])
	c.bgSteps = c.bgSteps[:w]
}

func (c *Commands) execCommand(cmd EventCommand, cmdIndex int, dt time.Duration) (paused bool, rem time.Duration, err error) {
	rem = dt
	switch {
	case cmd.Say != nil:
		if c.opts.OnSay != nil {
			if !c.opts.OnSay(*cmd.Say) {
				c.waitKind = WaitSay
				c.pendingSay = *cmd.Say
				return true, 0, nil
			}
		}

	case cmd.Choose != nil:
		prompt, orig, err := c.buildChoicePrompt(*cmd.Choose)
		if err != nil {
			return false, 0, err
		}
		if len(prompt.Choices) == 0 {
			return false, rem, nil
		}
		c.waitKind = WaitChoice
		c.pendingPrompt = prompt
		c.pendingOrig = orig
		if c.opts.OnChoose != nil {
			c.opts.OnChoose(ChoosePrompt{Prompt: prompt.Prompt, Choices: slices.Clone(prompt.Choices)})
		}
		return true, 0, nil

	case cmd.If != nil:
		val, err := c.evalExpr(cmd.If.When)
		if err != nil {
			return false, 0, err
		}
		cond, ok := val.AsBool()
		if !ok {
			return false, 0, fmt.Errorf("%w: if condition %q returned %s, want bool", ErrInvalidCommand, cmd.If.When, val.Kind)
		}
		var branch []EventCommand
		kind := frameThen
		if cond {
			branch = cmd.If.Then
		} else {
			kind = frameElse
			branch = cmd.If.Else
		}
		if len(branch) > 0 {
			if len(c.frames) >= maxCallDepth {
				return false, 0, ErrCallDepthExceeded
			}
			c.frames = append(c.frames, commandFrame{
				kind:     kind,
				cmdIndex: cmdIndex,
				cmds:     branch,
				next:     0,
			})
		}

	case cmd.Wait != nil:
		var w time.Duration
		if f := cmd.Wait.Seconds * float64(time.Second); f >= float64(math.MaxInt64-1024) {
			w = time.Duration(math.MaxInt64 - 1024)
		} else if f > 0 {
			w = time.Duration(f)
		}
		if w > rem {
			c.waitKind = WaitTime
			c.waiting = w - rem
			return true, 0, nil
		}
		rem -= w

	case cmd.Set != nil:
		if err := c.execSet(*cmd.Set); err != nil {
			return false, 0, err
		}

	case cmd.Self != nil:
		c.execSelf(*cmd.Self)

	case cmd.Give != nil:
		if c.opts.OnGive != nil {
			if err := c.opts.OnGive(*cmd.Give); err != nil {
				return false, 0, err
			}
		}

	case cmd.Take != nil:
		if c.opts.OnTake != nil {
			if err := c.opts.OnTake(*cmd.Take); err != nil {
				return false, 0, err
			}
		}

	case cmd.Move != nil:
		if c.opts.OnMove != nil {
			st := c.opts.OnMove(*cmd.Move)
			if cmd.Move.Wait {
				if st == nil {
					return false, rem, nil
				}
				leftover, done := st.Update(rem)
				if !done {
					c.waitKind = WaitMove
					c.activeStep = st
					return true, 0, nil
				}
				rem = leftover
			} else if st != nil {
				if _, done := st.Update(0); !done {
					c.bgSteps = append(c.bgSteps, st)
				}
			}
		}

	case cmd.Transfer != nil:
		if c.opts.OnTransfer != nil {
			if err := c.opts.OnTransfer(*cmd.Transfer); err != nil {
				return false, 0, err
			}
		}

	case cmd.Sound != nil:
		if c.opts.OnSound != nil {
			c.opts.OnSound(*cmd.Sound)
		}

	case cmd.Run != nil:
		if cmd.Run.List != "" {
			sub, ok := c.opts.Lists[cmd.Run.List]
			if !ok {
				return false, 0, fmt.Errorf("%w: unknown command list %q", ErrInvalidCommand, cmd.Run.List)
			}
			if len(sub) > 0 {
				if len(c.frames) >= maxCallDepth {
					return false, 0, ErrCallDepthExceeded
				}
				c.frames = append(c.frames, commandFrame{
					kind: frameList,
					list: cmd.Run.List,
					cmds: sub,
					next: 0,
				})
			}
		} else if cmd.Run.Dialogue != "" && c.opts.OnDialogue != nil {
			st := c.opts.OnDialogue(cmd.Run.Dialogue)
			if st != nil {
				leftover, done := st.Update(rem)
				if !done {
					c.waitKind = WaitDialogue
					c.activeStep = st
					return true, 0, nil
				}
				rem = leftover
			}
		}

	case cmd.Call != nil:
		if c.opts.Registry == nil {
			return false, 0, fmt.Errorf("%w: %q (no CommandRegistry configured)", ErrUnknownCommand, cmd.Call.Name)
		}
		spec, ok := c.opts.Registry.Lookup(cmd.Call.Name)
		if !ok {
			return false, 0, fmt.Errorf("%w: %q", ErrUnknownCommand, cmd.Call.Name)
		}
		args, err := resolveCallArgs("call", spec, cmd.Call.Args)
		if err != nil {
			return false, 0, err
		}
		if spec.Run != nil {
			res, err := spec.Run(&CommandContext{
				Vars:     c.opts.Vars,
				ObjectID: c.opts.ObjectID,
				Self:     c.self,
			}, args)
			if err != nil {
				return false, 0, err
			}
			if res.Step != nil {
				leftover, done := res.Step.Update(rem)
				if !done {
					c.waitKind = WaitCall
					c.activeStep = res.Step
					return true, 0, nil
				}
				rem = leftover
			} else if res.Wait {
				c.waitKind = WaitCall
				return true, 0, nil
			}
		}
	}
	return false, rem, nil
}

func (c *Commands) buildChoicePrompt(cmd ChooseCommand) (ChoosePrompt, []int, error) {
	prompt := ChoosePrompt{Prompt: cmd.Prompt}
	var orig []int
	for i, opt := range cmd.Choices {
		if opt.When != "" {
			v, err := c.evalExpr(opt.When)
			if err != nil {
				return ChoosePrompt{}, nil, err
			}
			b, ok := v.AsBool()
			if !ok {
				return ChoosePrompt{}, nil, fmt.Errorf("%w: choice %d condition %q returned %s, want bool", ErrInvalidCommand, i, opt.When, v.Kind)
			}
			if !b {
				continue
			}
		}
		prompt.Choices = append(prompt.Choices, ChoiceInfo{
			Index:     len(prompt.Choices),
			Text:      opt.Text,
			OrigIndex: i,
		})
		orig = append(orig, i)
	}
	return prompt, orig, nil
}

func (c *Commands) execSet(cmd SetCommand) error {
	var val any
	if cmd.Expr != "" {
		ev, err := c.evalExpr(cmd.Expr)
		if err != nil {
			return err
		}
		val = exprValueToAny(ev)
	} else {
		val = cmd.LiteralValue()
	}

	if c.opts.Vars != nil {
		return c.opts.Vars.SetFromExpr(cmd.Name, val)
	}
	if iv, ok := toExactInt(val); ok {
		c.variables[cmd.Name] = iv
	}
	c.locals[cmd.Name] = val
	return nil
}

func (c *Commands) execSelf(cmd SelfCommand) {
	c.self[cmd.Name] = cmd.Value
	if c.opts.Vars != nil && c.opts.ObjectID != "" {
		c.opts.Vars.Self(c.opts.ObjectID).SetBool(cmd.Name, cmd.Value)
	}
}

func (c *Commands) evalExpr(src string) (expr.Value, error) {
	return evalExprValue(src, exprEvalEnv{
		vars:      c.opts.Vars,
		objectID:  c.opts.ObjectID,
		self:      c.self,
		variables: c.variables,
		locals:    c.locals,
		itemCount: c.opts.ItemCount,
		funcs:     c.opts.Funcs,
	})
}

func (c *Commands) topIndex() int {
	if len(c.frames) == 0 {
		return 0
	}
	return c.frames[0].next
}

// Snapshot returns a deterministic YAML/JSON snapshot of the interpreter state.
func (c *Commands) Snapshot() CommandsSnapshot {
	if c == nil {
		return CommandsSnapshot{Version: CommandsSnapshotVersion}
	}
	snap := CommandsSnapshot{
		Version:   CommandsSnapshotVersion,
		WaitKind:  c.waitKind,
		Waiting:   c.waiting,
		Self:      cloneBoolMap(c.self),
		Variables: cloneIntMap(c.variables),
	}
	if len(c.locals) > 0 {
		snap.Locals = make(map[string]any, len(c.locals))
		maps.Copy(snap.Locals, c.locals)
	}
	if len(c.frames) > 0 {
		snap.Frames = make([]CommandFrameSnapshot, len(c.frames))
		for i, f := range c.frames {
			snap.Frames[i] = CommandFrameSnapshot{
				Kind:        f.kind,
				List:        f.list,
				CmdIndex:    f.cmdIndex,
				ChoiceIndex: f.choiceIndex,
				Next:        f.next,
			}
		}
	}
	if c.waitKind == WaitChoice && len(c.pendingOrig) > 0 {
		snap.PendingChoices = slices.Clone(c.pendingOrig)
	}
	return snap
}

// Restore validates snap against rootCmds (and configured Lists) and atomically restores interpreter state.
func (c *Commands) Restore(snap CommandsSnapshot, rootCmds []EventCommand) error {
	if c == nil {
		return fmt.Errorf("%w: nil Commands", ErrInvalidEventSnapshot)
	}
	if err := c.validateRestore(snap, rootCmds); err != nil {
		return err
	}
	c.commitRestore(snap, rootCmds)
	return nil
}

func (c *Commands) validateRestore(snap CommandsSnapshot, rootCmds []EventCommand) error {
	if snap.Version != CommandsSnapshotVersion {
		return fmt.Errorf("%w: version %d (want %d)", ErrInvalidEventSnapshot, snap.Version, CommandsSnapshotVersion)
	}
	if snap.Waiting < 0 {
		return fmt.Errorf("%w: negative wait %v", ErrInvalidEventSnapshot, snap.Waiting)
	}
	if len(snap.Frames) == 0 {
		if snap.WaitKind != WaitNone || snap.Waiting != 0 || len(snap.PendingChoices) > 0 {
			return fmt.Errorf("%w: idle commands snapshot cannot hold wait or pending choices", ErrInvalidEventSnapshot)
		}
		return nil
	}
	frames, err := c.reconstructFrames(snap.Frames, rootCmds)
	if err != nil {
		return err
	}
	top := frames[len(frames)-1]
	switch snap.WaitKind {
	case WaitNone:
		if snap.Waiting != 0 {
			return fmt.Errorf("%w: wait duration %v with WaitNone", ErrInvalidEventSnapshot, snap.Waiting)
		}
	case WaitTime:
		if top.next == 0 || top.cmds[top.next-1].Wait == nil {
			return fmt.Errorf("%w: WaitTime requires previous command to be wait", ErrInvalidEventSnapshot)
		}
	case WaitSay:
		if top.next == 0 || top.cmds[top.next-1].Say == nil {
			return fmt.Errorf("%w: WaitSay requires previous command to be say", ErrInvalidEventSnapshot)
		}
	case WaitChoice:
		if top.next == 0 || top.cmds[top.next-1].Choose == nil {
			return fmt.Errorf("%w: WaitChoice requires previous command to be choose", ErrInvalidEventSnapshot)
		}
		choices := top.cmds[top.next-1].Choose.Choices
		if len(snap.PendingChoices) == 0 {
			return fmt.Errorf("%w: WaitChoice requires pendingChoices", ErrInvalidEventSnapshot)
		}
		for _, origIdx := range snap.PendingChoices {
			if origIdx < 0 || origIdx >= len(choices) {
				return fmt.Errorf("%w: choice index %d out of range", ErrInvalidEventSnapshot, origIdx)
			}
		}
	case WaitMove:
		if top.next == 0 || top.cmds[top.next-1].Move == nil {
			return fmt.Errorf("%w: WaitMove requires previous command to be move", ErrInvalidEventSnapshot)
		}
	case WaitDialogue:
		if top.next == 0 || top.cmds[top.next-1].Run == nil || top.cmds[top.next-1].Run.Dialogue == "" {
			return fmt.Errorf("%w: WaitDialogue requires previous command to be run.dialogue", ErrInvalidEventSnapshot)
		}
	case WaitCall:
		if top.next == 0 || top.cmds[top.next-1].Call == nil {
			return fmt.Errorf("%w: WaitCall requires previous command to be call", ErrInvalidEventSnapshot)
		}
	default:
		return fmt.Errorf("%w: unknown waitKind %q", ErrInvalidEventSnapshot, snap.WaitKind)
	}
	return nil
}

func (c *Commands) reconstructFrames(snaps []CommandFrameSnapshot, rootCmds []EventCommand) ([]commandFrame, error) {
	if len(snaps) > maxCallDepth {
		return nil, fmt.Errorf("%w: frame stack depth %d exceeds maximum %d", ErrInvalidEventSnapshot, len(snaps), maxCallDepth)
	}
	frames := make([]commandFrame, 0, len(snaps))
	for i, fs := range snaps {
		var cmds []EventCommand
		switch fs.Kind {
		case frameRoot:
			if i != 0 {
				return nil, fmt.Errorf("%w: root frame at non-zero depth %d", ErrInvalidEventSnapshot, i)
			}
			cmds = rootCmds
		case frameList:
			list, ok := c.opts.Lists[fs.List]
			if !ok {
				return nil, fmt.Errorf("%w: unknown command list %q", ErrInvalidEventSnapshot, fs.List)
			}
			cmds = list
		case frameThen, frameElse:
			if i == 0 {
				return nil, fmt.Errorf("%w: %s frame at depth 0", ErrInvalidEventSnapshot, fs.Kind)
			}
			parent := frames[i-1]
			if fs.CmdIndex < 0 || fs.CmdIndex >= len(parent.cmds) || parent.cmds[fs.CmdIndex].If == nil {
				return nil, fmt.Errorf("%w: %s frame parent cmdIndex %d is not an if command", ErrInvalidEventSnapshot, fs.Kind, fs.CmdIndex)
			}
			if fs.Kind == frameThen {
				cmds = parent.cmds[fs.CmdIndex].If.Then
			} else {
				cmds = parent.cmds[fs.CmdIndex].If.Else
			}
		case frameChoice:
			if i == 0 {
				return nil, fmt.Errorf("%w: choice frame at depth 0", ErrInvalidEventSnapshot)
			}
			parent := frames[i-1]
			if fs.CmdIndex < 0 || fs.CmdIndex >= len(parent.cmds) || parent.cmds[fs.CmdIndex].Choose == nil {
				return nil, fmt.Errorf("%w: choice frame parent cmdIndex %d is not a choose command", ErrInvalidEventSnapshot, fs.CmdIndex)
			}
			ch := parent.cmds[fs.CmdIndex].Choose
			if fs.ChoiceIndex < 0 || fs.ChoiceIndex >= len(ch.Choices) {
				return nil, fmt.Errorf("%w: choiceIndex %d out of range", ErrInvalidEventSnapshot, fs.ChoiceIndex)
			}
			cmds = ch.Choices[fs.ChoiceIndex].Commands
		default:
			return nil, fmt.Errorf("%w: unknown frame kind %q", ErrInvalidEventSnapshot, fs.Kind)
		}
		if fs.Next < 0 || fs.Next > len(cmds) {
			return nil, fmt.Errorf("%w: frame %d next %d out of [0, %d]", ErrInvalidEventSnapshot, i, fs.Next, len(cmds))
		}
		frames = append(frames, commandFrame{
			kind:        fs.Kind,
			list:        fs.List,
			cmdIndex:    fs.CmdIndex,
			choiceIndex: fs.ChoiceIndex,
			cmds:        cmds,
			next:        fs.Next,
		})
	}
	return frames, nil
}

func (c *Commands) commitRestore(snap CommandsSnapshot, rootCmds []EventCommand) {
	c.cancelActiveStep()
	c.root = slices.Clone(rootCmds)
	c.frames, _ = c.reconstructFrames(snap.Frames, rootCmds)
	c.waitKind = snap.WaitKind
	c.waiting = snap.Waiting
	c.pendingSay = SayCommand{}
	c.pendingPrompt = ChoosePrompt{}
	c.pendingOrig = nil
	if len(c.frames) > 0 {
		top := c.frames[len(c.frames)-1]
		switch snap.WaitKind {
		case WaitSay:
			c.pendingSay = *top.cmds[top.next-1].Say
		case WaitChoice:
			ch := top.cmds[top.next-1].Choose
			c.pendingPrompt.Prompt = ch.Prompt
			c.pendingOrig = slices.Clone(snap.PendingChoices)
			c.pendingPrompt.Choices = make([]ChoiceInfo, len(snap.PendingChoices))
			for i, origIdx := range snap.PendingChoices {
				c.pendingPrompt.Choices[i] = ChoiceInfo{
					Index:     i,
					Text:      ch.Choices[origIdx].Text,
					OrigIndex: origIdx,
				}
			}
		}
	}
	if c.self == nil {
		c.self = map[string]bool{}
	} else {
		clear(c.self)
	}
	maps.Copy(c.self, snap.Self)
	if c.variables == nil {
		c.variables = map[string]int{}
	} else {
		clear(c.variables)
	}
	maps.Copy(c.variables, snap.Variables)
	c.locals = make(map[string]any, len(snap.Locals))
	maps.Copy(c.locals, snap.Locals)
}

type exprEvalEnv struct {
	vars      *Vars
	objectID  string
	self      map[string]bool
	switches  map[string]bool
	variables map[string]int
	locals    map[string]any
	itemCount func(string) int
	funcs     map[string]expr.Func
}

func evalExprValue(src string, env exprEvalEnv) (expr.Value, error) {
	varKinds := make(map[string]expr.Kind)
	varVals := make(map[string]expr.Value)

	addVal := func(name string, raw any) {
		if ev, ok := anyToExprValue(raw); ok {
			varKinds[name] = ev.Kind
			varVals[name] = ev
		}
	}

	for k, v := range env.self {
		addVal(k, v)
	}
	for k, v := range env.variables {
		addVal(k, v)
	}
	for k, v := range env.switches {
		addVal(k, v)
	}
	for k, v := range env.locals {
		addVal(k, v)
	}
	if env.vars != nil {
		if env.objectID != "" {
			for _, k := range env.vars.Self(env.objectID).Keys() {
				if v, ok := env.vars.Self(env.objectID).Get(k); ok {
					addVal(k, v)
				}
			}
		}
		for _, d := range env.vars.Decls() {
			if v, ok := env.vars.Get(d.Name); ok {
				addVal(d.Name, v)
			}
		}
	}

	funcs := make(map[string]expr.Func, 3+len(env.funcs))
	funcs["self"] = expr.Func{
		Params: []expr.Kind{expr.KindString},
		Result: expr.KindBool,
		Call: func(args []expr.Value) (expr.Value, error) {
			key, _ := args[0].AsString()
			if env.vars != nil && env.objectID != "" && env.vars.Self(env.objectID).Has(key) {
				return expr.Bool(env.vars.Self(env.objectID).Bool(key)), nil
			}
			return expr.Bool(env.self[key]), nil
		},
	}
	funcs["item_count"] = expr.Func{
		Params: []expr.Kind{expr.KindString},
		Result: expr.KindNumber,
		Call: func(args []expr.Value) (expr.Value, error) {
			item, _ := args[0].AsString()
			if env.itemCount == nil {
				return expr.Number(0), nil
			}
			return expr.Number(float64(env.itemCount(item))), nil
		},
	}
	funcs["has_item"] = expr.Func{
		Params: []expr.Kind{expr.KindString},
		Result: expr.KindBool,
		Call: func(args []expr.Value) (expr.Value, error) {
			item, _ := args[0].AsString()
			if env.itemCount == nil {
				return expr.Bool(false), nil
			}
			return expr.Bool(env.itemCount(item) > 0), nil
		},
	}
	for name, fn := range env.funcs {
		funcs[name] = fn
	}

	compiled, err := expr.ParseVars(src, varKinds, funcs)
	if err != nil {
		return expr.Value{}, err
	}
	return compiled.Eval(&expr.Env{
		Vars: func(name string) (expr.Value, bool) {
			v, ok := varVals[name]
			return v, ok
		},
		Funcs: funcs,
	})
}

func anyToExprValue(v any) (expr.Value, bool) {
	switch x := v.(type) {
	case bool:
		return expr.Bool(x), true
	case string:
		return expr.String(x), true
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return expr.Value{}, false
		}
		return expr.Number(x), true
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return expr.Value{}, false
		}
		return expr.Number(f), true
	default:
		if iv, ok := toExactInt(v); ok {
			return expr.Number(float64(iv)), true
		}
		return expr.Value{}, false
	}
}

func exprValueToAny(v expr.Value) any {
	switch v.Kind {
	case expr.KindBool:
		b, _ := v.AsBool()
		return b
	case expr.KindString:
		s, _ := v.AsString()
		return s
	default:
		n, _ := v.AsNumber()
		return n
	}
}

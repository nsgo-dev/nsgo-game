package flow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// MapEventVersion is the map-event YAML schema version [ParseMapEvent] reads and [EncodeMapEvent] writes.
const MapEventVersion = 1

// MapEventSchemaURL is where the JSON Schema of version 1 map-event files is published.
const MapEventSchemaURL = "https://nsgo.games/schemas/mapevent.v1.json"

// EventSnapshotVersion is the [EventSnapshot] schema version written by [EventRunner.Snapshot] and read by [EventRunner.Restore].
const EventSnapshotVersion = 1

// ErrInvalidMapEvent is wrapped by every map-event validation error.
var ErrInvalidMapEvent = errors.New("flow: invalid map event")

// ErrInvalidEventSnapshot is wrapped by every error [EventRunner.Restore] returns.
var ErrInvalidEventSnapshot = errors.New("flow: invalid event snapshot")

// Map-event page triggers. The game decides when a trigger fires (the action button facing the event, the player stepping on it, every step for autorun and parallel) and then calls [EventRunner.Start] with the page [MapEventDoc.ActivePage] picks.
const (
	TriggerAction   = "action"
	TriggerTouch    = "touch"
	TriggerAutorun  = "autorun"
	TriggerParallel = "parallel"
)

const (
	fixMapEvent     = "write a map-event mapping with version: 1 and a pages list; see https://nsgo.games/docs/flow/"
	maxCommandDepth = 32
)

// MapEventDoc is a strict YAML map event: an ordered list of pages, of which the last whose conditions hold is active.
type MapEventDoc struct {
	// Version is the schema version; it must equal MapEventVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Pages are the ordered pages of the event; the last page whose when conditions hold is active.
	Pages []EventPage `yaml:"pages" schema:"required,minItems=1"`
}

// CommandListDoc is a standalone versioned YAML command list sharing the [MapEventVersion] command vocabulary.
type CommandListDoc struct {
	// Version is the schema version; it must equal MapEventVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Commands are the commands run sequentially by [Commands].
	Commands []EventCommand `yaml:"commands,omitempty"`
}

// EventPage is one page of a map event: the conditions that make it eligible, the trigger that starts it and the commands it runs. An empty trigger in a file reads as [TriggerAction].
type EventPage struct {
	// When holds the conditions that must all hold for this page to be active.
	When EventConditions `yaml:"when,omitempty"`
	// Trigger determines when the page activates: "action", "touch", "autorun", or "parallel".
	Trigger string `yaml:"trigger" schema:"enum=action|touch|autorun|parallel"`
	// Sprite optionally overrides the object's sprite frame while this page is active.
	Sprite string `yaml:"sprite,omitempty"`
	// Commands are the commands run when this page activates.
	Commands []EventCommand `yaml:"commands,omitempty"`
}

// ParseEvent is [ParseMapEvent] returning a pointer, for callers that keep the document by reference.
func ParseEvent(data []byte) (*MapEventDoc, error) {
	d, err := ParseMapEvent(data)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// EncodeEvent is [EncodeMapEvent] for a document held by pointer; a nil document is an error.
func EncodeEvent(d *MapEventDoc) ([]byte, error) {
	if d == nil {
		return nil, errors.New("flow: nil event")
	}
	return EncodeMapEvent(*d)
}

// SelectPage returns the page [MapEventDoc.ActivePage] picks from the event's self switches alone, with no game switches or variables set, and whether any page's conditions hold.
func (d *MapEventDoc) SelectPage(self map[string]bool) (EventPage, bool) {
	i := d.ActivePage(self, nil, nil)
	if i < 0 {
		return EventPage{}, false
	}
	return d.Pages[i], true
}

// EventConditions must all hold for a page to be eligible: each self switch and switch equals its value, each variable and item is at least its value, and any Expr evaluates to true. No conditions always hold.
type EventConditions struct {
	// Self requires each named per-object self switch to equal its boolean value.
	Self map[string]bool `yaml:"self,omitempty"`
	// Switches requires each named game switch to equal its boolean value.
	Switches map[string]bool `yaml:"switches,omitempty"`
	// Variables requires each named integer game variable to be at least its value.
	Variables map[string]int `yaml:"variables,omitempty"`
	// Items requires the player to hold at least the specified count of each named item.
	Items map[string]int `yaml:"items,omitempty"`
	// Expr is an optional boolean expression evaluated through pkg/expr against game variables and self/item helpers.
	Expr string `yaml:"expr,omitempty"`
}

// EventCommand is one command of a page or command list; exactly one field is set.
type EventCommand struct {
	Say      *SayCommand      `yaml:"say,omitempty"`
	Choose   *ChooseCommand   `yaml:"choose,omitempty"`
	If       *IfCommand       `yaml:"if,omitempty"`
	Wait     *WaitCommand     `yaml:"wait,omitempty"`
	Set      *SetCommand      `yaml:"set,omitempty"`
	Self     *SelfCommand     `yaml:"self,omitempty"`
	Give     *ItemCommand     `yaml:"give,omitempty"`
	Take     *ItemCommand     `yaml:"take,omitempty"`
	Move     *MoveCommand     `yaml:"move,omitempty"`
	Transfer *TransferCommand `yaml:"transfer,omitempty"`
	Sound    *SoundCommand    `yaml:"sound,omitempty"`
	Run      *RunCommand      `yaml:"run,omitempty"`
	Call     *CallCommand     `yaml:"call,omitempty"`
}

// SayCommand passes Text, usually a localization key, to [EventRunner.Say] or [CommandsOptions.OnSay].
type SayCommand struct {
	Text    string `yaml:"text" schema:"required,minLength=1"`
	Speaker string `yaml:"speaker,omitempty"`
}

// ChooseCommand presents player choices and executes the selected option's command list.
type ChooseCommand struct {
	Prompt  string         `yaml:"prompt,omitempty"`
	Choices []ChoiceOption `yaml:"choices" schema:"required,minItems=1"`
}

// ChoiceOption is one option in a [ChooseCommand].
type ChoiceOption struct {
	Text     string         `yaml:"text" schema:"required,minLength=1"`
	When     string         `yaml:"when,omitempty"`
	Commands []EventCommand `yaml:"commands,omitempty"`
}

// IfCommand branches on a pkg/expr boolean expression.
type IfCommand struct {
	When string         `yaml:"when" schema:"required,minLength=1"`
	Then []EventCommand `yaml:"then,omitempty"`
	Else []EventCommand `yaml:"else,omitempty"`
}

// WaitCommand pauses the page for Seconds of game time.
type WaitCommand struct {
	Seconds float64 `yaml:"seconds" schema:"minimum=0"`
}

// SetCommand sets variable Name to Value (int, bool, finite float64, or string) or to the result of Expr.
type SetCommand struct {
	Name  string `yaml:"name" schema:"required,minLength=1"`
	Value int    `yaml:"value,omitempty"`
	Expr  string `yaml:"expr,omitempty"`

	scalar    any
	hasScalar bool
	setBoth   bool
}

// NewSetCommand builds a [SetCommand] assigning a literal scalar value (bool, int, finite float64, or string) to name.
func NewSetCommand(name string, value any) (SetCommand, error) {
	c := SetCommand{Name: name}
	switch v := value.(type) {
	case bool:
		c.scalar = v
		c.hasScalar = true
	case int:
		c.Value = v
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return SetCommand{}, fmt.Errorf("%w: set %q value must be finite", ErrInvalidMapEvent, name)
		}
		if v == 0 {
			v = 0
		}
		c.scalar = v
		c.hasScalar = true
	case string:
		c.scalar = v
		c.hasScalar = true
	default:
		if iv, ok := toExactInt(value); ok {
			c.Value = iv
			return c, nil
		}
		return SetCommand{}, fmt.Errorf("%w: set %q expects bool, int, float64, or string, got %T", ErrInvalidMapEvent, name, value)
	}
	return c, nil
}

// LiteralValue returns the literal value configured on c when Expr is empty.
func (c SetCommand) LiteralValue() any {
	if c.hasScalar {
		return c.scalar
	}
	return c.Value
}

// UnmarshalYAML decodes a set command mapping, accepting bool/int/float/string literals under value or an expression under expr (never both) while refusing unknown or duplicate keys.
func (c *SetCommand) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return &yaml.TypeError{Errors: []string{fmt.Sprintf("line %d: cannot unmarshal %s into SetCommand", node.Line, node.Tag)}}
	}
	*c = SetCommand{}
	seen := make(map[string]struct{}, len(node.Content)/2)
	var hasValue, hasExpr bool
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]
		if _, dup := seen[k.Value]; dup {
			return fmt.Errorf("line %d: mapping key %q already defined", k.Line, k.Value)
		}
		seen[k.Value] = struct{}{}
		switch k.Value {
		case "name":
			if err := v.Decode(&c.Name); err != nil {
				return err
			}
		case "expr":
			hasExpr = true
			if err := v.Decode(&c.Expr); err != nil {
				return err
			}
		case "value":
			hasValue = true
			if v.Kind != yaml.ScalarNode {
				return fmt.Errorf("line %d: set value must be a scalar", v.Line)
			}
			switch v.Tag {
			case "!!bool":
				var b bool
				if err := v.Decode(&b); err != nil {
					return err
				}
				c.scalar = b
				c.hasScalar = true
			case "!!int":
				var n int
				if err := v.Decode(&n); err != nil {
					return err
				}
				c.Value = n
				c.hasScalar = false
			case "!!float":
				var f float64
				if err := v.Decode(&f); err != nil {
					return err
				}
				if math.IsNaN(f) || math.IsInf(f, 0) {
					return fmt.Errorf("line %d: set value must be a finite number", v.Line)
				}
				if f == 0 {
					f = 0
				}
				c.scalar = f
				c.hasScalar = true
			case "!!str":
				var s string
				if err := v.Decode(&s); err != nil {
					return err
				}
				c.scalar = s
				c.hasScalar = true
			case "!!null":
				return fmt.Errorf("line %d: set value cannot be null", v.Line)
			default:
				return fmt.Errorf("line %d: unsupported set value tag %s", v.Line, v.Tag)
			}
		default:
			return fmt.Errorf("line %d: field %s not found in type flow.SetCommand", k.Line, k.Value)
		}
	}
	if hasValue && hasExpr {
		c.setBoth = true
	}
	return nil
}

// MarshalYAML encodes SetCommand in canonical key order, omitting value when Expr is set.
func (c SetCommand) MarshalYAML() (any, error) {
	m := &yaml.Node{Kind: yaml.MappingNode}
	appendKey := func(k string, val any) error {
		kn := &yaml.Node{Kind: yaml.ScalarNode, Value: k}
		var vn yaml.Node
		if err := vn.Encode(val); err != nil {
			return err
		}
		m.Content = append(m.Content, kn, &vn)
		return nil
	}
	if err := appendKey("name", c.Name); err != nil {
		return nil, err
	}
	if c.Expr != "" {
		if err := appendKey("expr", c.Expr); err != nil {
			return nil, err
		}
		return m, nil
	}
	if err := appendKey("value", c.LiteralValue()); err != nil {
		return nil, err
	}
	return m, nil
}

// SelfCommand sets the runner's self switch Name to Value.
type SelfCommand struct {
	Name  string `yaml:"name" schema:"required,minLength=1"`
	Value bool   `yaml:"value"`
}

// ItemCommand adds or removes Count (0 means 1) of Item.
type ItemCommand struct {
	Item  string `yaml:"item" schema:"required,minLength=1"`
	Count int    `yaml:"count,omitempty" schema:"minimum=0"`
}

// Quantity returns Count, or 1 when Count is 0.
func (c ItemCommand) Quantity() int {
	if c.Count <= 0 {
		return 1
	}
	return c.Count
}

// MoveCommand executes a tile movement route on Target (defaulting to the event's own object).
type MoveCommand struct {
	Target string   `yaml:"target,omitempty"`
	Route  []string `yaml:"route" schema:"required,minItems=1"`
	Wait   bool     `yaml:"wait,omitempty"`
}

// TransferCommand moves the player to another map/scene and/or tile coordinates.
type TransferCommand struct {
	Map    string  `yaml:"map,omitempty"`
	Scene  string  `yaml:"scene,omitempty"`
	At     *[2]int `yaml:"at,omitempty,flow"`
	X      int     `yaml:"x,omitempty"`
	Y      int     `yaml:"y,omitempty"`
	Facing string  `yaml:"facing,omitempty" schema:"enum=up|down|left|right"`
}

// SoundCommand plays a sound cue or asset path at an optional volume multiplier in [0, 1].
type SoundCommand struct {
	Cue    string  `yaml:"cue,omitempty"`
	Path   string  `yaml:"path,omitempty"`
	Volume float64 `yaml:"volume,omitempty" schema:"minimum=0,maximum=1"`
}

// RunCommand runs another named command list or starts a Yarn dialogue node.
type RunCommand struct {
	List     string `yaml:"list,omitempty"`
	Dialogue string `yaml:"dialogue,omitempty"`
}

// CallCommand invokes a game-registered command with typed scalar arguments checked against a [CommandRegistry].
type CallCommand struct {
	Name string         `yaml:"name" schema:"required,minLength=1"`
	Args map[string]any `yaml:"args,omitempty"`
}

// maxWaitSeconds is the longest wait a time.Duration holds without int64 overflow in float64 conversion.
const maxWaitSeconds = float64(math.MaxInt64-1024) / float64(time.Second)

// ParseMapEvent decodes and validates a versioned map-event document. Unknown fields and commands, duplicate keys, missing or unsupported versions and trailing YAML documents are refused. Every error is a *loaderr.Error pointing to the offending field and line with a fix.
func ParseMapEvent(data []byte) (MapEventDoc, error) {
	return ParseMapEventWith(data, nil)
}

// ParseMapEventWith decodes and validates a map-event document, checking any call commands against reg when reg is non-nil.
func ParseMapEventWith(data []byte, reg *CommandRegistry) (MapEventDoc, error) {
	doc, err := parseMapEvent(data, reg)
	if err != nil {
		return MapEventDoc{}, loaderr.Locate(err, "", data, fixMapEvent)
	}
	return doc, nil
}

func parseMapEvent(data []byte, reg *CommandRegistry) (MapEventDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fmt.Sprintf("add version: %d and a pages list", MapEventVersion), "%w: empty document", ErrInvalidMapEvent)
		e.Line = 1
		return MapEventDoc{}, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc MapEventDoc
	if err := dec.Decode(&doc); err != nil {
		return MapEventDoc{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return MapEventDoc{}, loaderr.Errorf("", "keep a single YAML document in the file; remove the trailing --- document", "%w: unexpected trailing YAML document", ErrInvalidMapEvent)
		}
		return MapEventDoc{}, err
	}
	for i := range doc.Pages {
		if doc.Pages[i].Trigger == "" {
			doc.Pages[i].Trigger = TriggerAction
		}
	}
	if err := ValidateMapEventWith(doc, reg); err != nil {
		return MapEventDoc{}, err
	}
	return doc, nil
}

// ParseCommands decodes and validates a standalone versioned command list document.
func ParseCommands(data []byte) (CommandListDoc, error) {
	return ParseCommandsWith(data, nil)
}

// ParseCommandsWith decodes and validates a standalone command list document, checking call commands against reg when reg is non-nil.
func ParseCommandsWith(data []byte, reg *CommandRegistry) (CommandListDoc, error) {
	doc, err := parseCommandsDoc(data, reg)
	if err != nil {
		return CommandListDoc{}, loaderr.Locate(err, "", data, "write a command list mapping with version: 1 and a commands list; see https://nsgo.games/docs/flow/")
	}
	return doc, nil
}

func parseCommandsDoc(data []byte, reg *CommandRegistry) (CommandListDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fmt.Sprintf("add version: %d and a commands list", MapEventVersion), "%w: empty document", ErrInvalidMapEvent)
		e.Line = 1
		return CommandListDoc{}, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc CommandListDoc
	if err := dec.Decode(&doc); err != nil {
		return CommandListDoc{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return CommandListDoc{}, loaderr.Errorf("", "keep a single YAML document in the file; remove the trailing --- document", "%w: unexpected trailing YAML document", ErrInvalidMapEvent)
		}
		return CommandListDoc{}, err
	}
	if doc.Version != MapEventVersion {
		return CommandListDoc{}, loaderr.Errorf("version", fmt.Sprintf("set version: %d", MapEventVersion), "%w: unsupported version %d (want %d)", ErrInvalidMapEvent, doc.Version, MapEventVersion)
	}
	if err := validateCommandList("commands", doc.Commands, reg, 0); err != nil {
		return CommandListDoc{}, err
	}
	return doc, nil
}

// EncodeCommands validates doc and encodes it in canonical deterministic YAML form.
func EncodeCommands(doc CommandListDoc) ([]byte, error) {
	if doc.Version != MapEventVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version: %d", MapEventVersion), "%w: unsupported version %d (want %d)", ErrInvalidMapEvent, doc.Version, MapEventVersion)
	}
	if err := validateCommandList("commands", doc.Commands, nil, 0); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("flow: encode commands: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("flow: encode commands: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidateMapEvent checks doc against the map-event schema without requiring a [CommandRegistry]. Errors are *loaderr.Error values wrapping [ErrInvalidMapEvent].
func ValidateMapEvent(doc MapEventDoc) error {
	return ValidateMapEventWith(doc, nil)
}

// ValidateMapEventWith checks doc against the map-event schema, validating any call commands against reg when non-nil. Errors are *loaderr.Error values wrapping [ErrInvalidMapEvent].
func ValidateMapEventWith(doc MapEventDoc, reg *CommandRegistry) error {
	if doc.Version != MapEventVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", MapEventVersion), "%w: unsupported version %d (want %d)", ErrInvalidMapEvent, doc.Version, MapEventVersion)
	}
	if len(doc.Pages) == 0 {
		return loaderr.Errorf("pages", "add at least one page", "%w: no pages", ErrInvalidMapEvent)
	}
	for pi, page := range doc.Pages {
		base := loaderr.Path("pages", pi)
		if err := validateConditions(loaderr.Join(base, "when"), page.When); err != nil {
			return err
		}
		switch page.Trigger {
		case TriggerAction, TriggerTouch, TriggerAutorun, TriggerParallel:
		default:
			return loaderr.Errorf(loaderr.Join(base, "trigger"), "set trigger to action, touch, autorun or parallel", "%w: page %d has unknown trigger %q", ErrInvalidMapEvent, pi, page.Trigger)
		}
		if err := validateCommandList(loaderr.Join(base, "commands"), page.Commands, reg, 0); err != nil {
			return err
		}
	}
	return nil
}

// ValidateCommands checks a command list against the schema and optionally against reg.
func ValidateCommands(cmds []EventCommand, reg *CommandRegistry) error {
	return validateCommandList("commands", cmds, reg, 0)
}

func validateConditions(base string, cond EventConditions) error {
	for item, count := range cond.Items {
		if strings.TrimSpace(item) == "" {
			return loaderr.Errorf(loaderr.Join(base, "items"), "name each required item", "%w: empty item name in when.items", ErrInvalidMapEvent)
		}
		if count <= 0 {
			return loaderr.Errorf(loaderr.Join(base, "items", item), "require a positive item count (1 or more)", "%w: item %q condition count %d must be positive", ErrInvalidMapEvent, item, count)
		}
	}
	if cond.Expr != "" {
		if err := expr.CheckSyntax(cond.Expr); err != nil {
			return loaderr.Errorf(loaderr.Join(base, "expr"), "fix the pkg/expr condition syntax", "%w: invalid when.expr %q: %v", ErrInvalidMapEvent, cond.Expr, err)
		}
	}
	return nil
}

func validateCommandList(base string, cmds []EventCommand, reg *CommandRegistry, depth int) error {
	if depth > maxCommandDepth {
		return loaderr.Errorf(base, "reduce nested if/choose command depth", "%w: command nesting exceeds maximum depth %d", ErrInvalidMapEvent, maxCommandDepth)
	}
	for ci, c := range cmds {
		field := loaderr.Join(base, ci)
		if err := validateCommand(field, c, reg, depth); err != nil {
			return err
		}
	}
	return nil
}

func validateCommand(field string, c EventCommand, reg *CommandRegistry, depth int) error {
	n := countSetCommands(c)
	if n != 1 {
		return loaderr.Errorf(field, "give each list entry exactly one command (say, choose, if, wait, set, self, give, take, move, transfer, sound, run, or call)", "%w: command %s has %d commands", ErrInvalidMapEvent, field, n)
	}
	switch {
	case c.Say != nil:
		if strings.TrimSpace(c.Say.Text) == "" {
			return loaderr.Errorf(loaderr.Join(field, "say", "text"), "provide non-empty say text or localization key", "%w: say command has empty text", ErrInvalidMapEvent)
		}
	case c.Choose != nil:
		if len(c.Choose.Choices) == 0 {
			return loaderr.Errorf(loaderr.Join(field, "choose", "choices"), "add at least one choice option", "%w: choose command has no choices", ErrInvalidMapEvent)
		}
		for oi, opt := range c.Choose.Choices {
			optField := loaderr.Join(field, "choose", "choices", oi)
			if strings.TrimSpace(opt.Text) == "" {
				return loaderr.Errorf(loaderr.Join(optField, "text"), "provide non-empty choice text", "%w: choice %d has empty text", ErrInvalidMapEvent, oi)
			}
			if opt.When != "" {
				if err := expr.CheckSyntax(opt.When); err != nil {
					return loaderr.Errorf(loaderr.Join(optField, "when"), "fix the pkg/expr choice condition syntax", "%w: choice %d invalid when %q: %v", ErrInvalidMapEvent, oi, opt.When, err)
				}
			}
			if err := validateCommandList(loaderr.Join(optField, "commands"), opt.Commands, reg, depth+1); err != nil {
				return err
			}
		}
	case c.If != nil:
		if strings.TrimSpace(c.If.When) == "" {
			return loaderr.Errorf(loaderr.Join(field, "if", "when"), "provide a pkg/expr boolean condition in when", "%w: if command has empty when condition", ErrInvalidMapEvent)
		}
		if err := expr.CheckSyntax(c.If.When); err != nil {
			return loaderr.Errorf(loaderr.Join(field, "if", "when"), "fix the pkg/expr condition syntax", "%w: if command invalid when %q: %v", ErrInvalidMapEvent, c.If.When, err)
		}
		if err := validateCommandList(loaderr.Join(field, "if", "then"), c.If.Then, reg, depth+1); err != nil {
			return err
		}
		if err := validateCommandList(loaderr.Join(field, "if", "else"), c.If.Else, reg, depth+1); err != nil {
			return err
		}
	case c.Wait != nil:
		if s := c.Wait.Seconds; math.IsNaN(s) || math.IsInf(s, 0) || s < 0 || s > maxWaitSeconds {
			return loaderr.Errorf(loaderr.Join(field, "wait", "seconds"), "use a finite number of seconds, 0 or more", "%w: command %s waits %v seconds", ErrInvalidMapEvent, field, s)
		}
	case c.Set != nil:
		if c.Set.Name == "" {
			return loaderr.Errorf(loaderr.Join(field, "set", "name"), "name the variable to set", "%w: command %s sets an unnamed variable", ErrInvalidMapEvent, field)
		}
		if c.Set.setBoth {
			return loaderr.Errorf(loaderr.Join(field, "set", "expr"), "specify either value or expr on set, not both", "%w: set %q specifies both value and expr", ErrInvalidMapEvent, c.Set.Name)
		}
		if c.Set.Expr != "" {
			if c.Set.hasScalar || c.Set.Value != 0 {
				return loaderr.Errorf(loaderr.Join(field, "set", "expr"), "specify either value or expr on set, not both", "%w: set %q specifies both value and expr", ErrInvalidMapEvent, c.Set.Name)
			}
			if err := expr.CheckSyntax(c.Set.Expr); err != nil {
				return loaderr.Errorf(loaderr.Join(field, "set", "expr"), "fix the pkg/expr expression syntax", "%w: set %q invalid expr %q: %v", ErrInvalidMapEvent, c.Set.Name, c.Set.Expr, err)
			}
		} else if c.Set.hasScalar {
			if f, ok := c.Set.scalar.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
				return loaderr.Errorf(loaderr.Join(field, "set", "value"), "use a finite float value", "%w: set %q value must be finite", ErrInvalidMapEvent, c.Set.Name)
			}
		}
	case c.Self != nil:
		if c.Self.Name == "" {
			return loaderr.Errorf(loaderr.Join(field, "self", "name"), "name the self switch to set", "%w: command %s sets an unnamed self switch", ErrInvalidMapEvent, field)
		}
	case c.Give != nil:
		if err := validateItemCommand(loaderr.Join(field, "give"), *c.Give); err != nil {
			return err
		}
	case c.Take != nil:
		if err := validateItemCommand(loaderr.Join(field, "take"), *c.Take); err != nil {
			return err
		}
	case c.Move != nil:
		if len(c.Move.Route) == 0 {
			return loaderr.Errorf(loaderr.Join(field, "move", "route"), "add at least one route step (up, down, left, right, face_up, face_down, face_left, face_right, wait, or wait:<seconds>)", "%w: move command has empty route", ErrInvalidMapEvent)
		}
		for ri, step := range c.Move.Route {
			if err := validateMoveRouteStep(step); err != nil {
				return loaderr.Errorf(loaderr.Join(field, "move", "route", ri), "use up, down, left, right, face_up, face_down, face_left, face_right, wait, or wait:<seconds>", "%w: move route step %d: %s", ErrInvalidMapEvent, ri, err)
			}
		}
	case c.Transfer != nil:
		if c.Transfer.Map == "" && c.Transfer.Scene == "" && c.Transfer.At == nil {
			return loaderr.Errorf(loaderr.Join(field, "transfer"), "set map, scene, or at coordinates on transfer", "%w: transfer command has no destination", ErrInvalidMapEvent)
		}
		switch c.Transfer.Facing {
		case "", "up", "down", "left", "right":
		default:
			return loaderr.Errorf(loaderr.Join(field, "transfer", "facing"), "set facing to up, down, left, or right", "%w: transfer has unknown facing %q", ErrInvalidMapEvent, c.Transfer.Facing)
		}
	case c.Sound != nil:
		if c.Sound.Cue == "" && c.Sound.Path == "" {
			return loaderr.Errorf(loaderr.Join(field, "sound"), "set cue or path on sound command", "%w: sound command has no cue or path", ErrInvalidMapEvent)
		}
		if math.IsNaN(c.Sound.Volume) || math.IsInf(c.Sound.Volume, 0) || c.Sound.Volume < 0 || c.Sound.Volume > 1 {
			return loaderr.Errorf(loaderr.Join(field, "sound", "volume"), "set volume between 0 and 1", "%w: sound volume %v out of range [0, 1]", ErrInvalidMapEvent, c.Sound.Volume)
		}
	case c.Run != nil:
		hasList := strings.TrimSpace(c.Run.List) != ""
		hasDial := strings.TrimSpace(c.Run.Dialogue) != ""
		if hasList == hasDial {
			return loaderr.Errorf(loaderr.Join(field, "run"), "set exactly one of list or dialogue on run command", "%w: run command must set either list or dialogue", ErrInvalidMapEvent)
		}
	case c.Call != nil:
		if strings.TrimSpace(c.Call.Name) == "" {
			return loaderr.Errorf(loaderr.Join(field, "call", "name"), "name the registered command to call", "%w: call command has empty name", ErrInvalidMapEvent)
		}
		for _, k := range sortedKeys(c.Call.Args) {
			if err := validateCallScalar(c.Call.Args[k]); err != nil {
				return loaderr.Errorf(loaderr.Join(field, "call", "args", k), "use a bool, int, finite float, or string argument", "%w: call %q arg %q: %v", ErrInvalidMapEvent, c.Call.Name, k, err)
			}
		}
		if reg != nil {
			if err := reg.validateCall(field, *c.Call); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateItemCommand(field string, c ItemCommand) error {
	if strings.TrimSpace(c.Item) == "" {
		return loaderr.Errorf(loaderr.Join(field, "item"), "name the item ID", "%w: item command has empty item", ErrInvalidMapEvent)
	}
	if c.Count < 0 {
		return loaderr.Errorf(loaderr.Join(field, "count"), "use a non-negative count (0 means 1)", "%w: item %q count %d cannot be negative", ErrInvalidMapEvent, c.Item, c.Count)
	}
	return nil
}

func validateMoveRouteStep(step string) error {
	switch step {
	case "up", "down", "left", "right", "face_up", "face_down", "face_left", "face_right", "wait":
		return nil
	}
	if rest, ok := strings.CutPrefix(step, "wait:"); ok {
		sec, err := strconv.ParseFloat(rest, 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec > maxWaitSeconds {
			return fmt.Errorf("invalid wait duration %q", rest)
		}
		return nil
	}
	return fmt.Errorf("unknown step %q", step)
}

func validateCallScalar(v any) error {
	switch x := v.(type) {
	case bool, string:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return errors.New("float must be finite")
		}
		return nil
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return errors.New("float must be finite")
		}
		return nil
	default:
		if _, ok := toExactInt(v); ok {
			return nil
		}
		return fmt.Errorf("expected bool, int, float, or string, got %T", v)
	}
}

func countSetCommands(c EventCommand) int {
	n := 0
	for _, set := range []bool{
		c.Say != nil,
		c.Choose != nil,
		c.If != nil,
		c.Wait != nil,
		c.Set != nil,
		c.Self != nil,
		c.Give != nil,
		c.Take != nil,
		c.Move != nil,
		c.Transfer != nil,
		c.Sound != nil,
		c.Run != nil,
		c.Call != nil,
	} {
		if set {
			n++
		}
	}
	return n
}

func sortedKeys[V any](m map[string]V) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// EncodeMapEvent validates doc and writes it in canonical YAML form: 2-space indentation, fields in declaration order, map keys sorted and every page's trigger written.
func EncodeMapEvent(doc MapEventDoc) ([]byte, error) {
	if err := ValidateMapEvent(doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("flow: encode map event: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("flow: encode map event: %w", err)
	}
	return buf.Bytes(), nil
}

// ActivePage returns the index of the last page whose conditions hold against the event's self switches, the game's switches and variables, or -1 when none does. Missing names read as false and 0.
func (d MapEventDoc) ActivePage(self, switches map[string]bool, variables map[string]int) int {
	return d.ActivePageWith(EventPageContext{
		Self:      self,
		Switches:  switches,
		Variables: variables,
	})
}

// ActivePageWith returns the index of the last page whose conditions hold against ctx, or -1 when none does.
func (d MapEventDoc) ActivePageWith(ctx EventPageContext) int {
	for i := len(d.Pages) - 1; i >= 0; i-- {
		ok, err := EvaluateConditions(d.Pages[i].When, ctx)
		if err == nil && ok {
			return i
		}
	}
	return -1
}

// EventSnapshot is a text save point of an [EventRunner]: the running page (-1 when idle), the index of the next command, the time left on a wait, and the runner's self switches and variables.
type EventSnapshot struct {
	Version   int               `json:"version" yaml:"version"`
	Page      int               `json:"page" yaml:"page"`
	Command   int               `json:"command" yaml:"command"`
	Waiting   time.Duration     `json:"waiting,omitempty" yaml:"waiting,omitempty"`
	Self      map[string]bool   `json:"self,omitempty" yaml:"self,omitempty"`
	Variables map[string]int    `json:"variables,omitempty" yaml:"variables,omitempty"`
	Commands  *CommandsSnapshot `json:"commands,omitempty" yaml:"commands,omitempty"`
}

// EventRunner runs one page of a map event on the loop's fixed steps without blocking it: waiting commands return from [EventRunner.Update] and resume on a later step. Self and Variables hold what self and set commands write when no shared [Vars] store is attached; Say receives say commands.
type EventRunner struct {
	doc       MapEventDoc
	page      int
	Self      map[string]bool
	Variables map[string]int
	Say       func(string)

	cmds *Commands
	opts CommandsOptions
	err  error
}

// NewEventRunner returns an idle runner for doc; call [EventRunner.Start] to run a page.
func NewEventRunner(doc MapEventDoc) *EventRunner {
	return NewEventRunnerWith(doc, CommandsOptions{})
}

// NewEventRunnerWith returns an idle runner for doc configured with opts (such as Vars, ObjectID, Registry, Lists, OnSay, OnChoose, OnMove, OnTransfer, OnSound, OnDialogue).
func NewEventRunnerWith(doc MapEventDoc, opts CommandsOptions) *EventRunner {
	r := &EventRunner{
		doc:       doc,
		page:      -1,
		Self:      map[string]bool{},
		Variables: map[string]int{},
		opts:      opts,
	}
	r.cmds = NewCommands(r.effectiveOptions())
	return r
}

func (r *EventRunner) effectiveOptions() CommandsOptions {
	opts := r.opts
	if opts.Self == nil {
		opts.Self = r.Self
	} else {
		r.Self = opts.Self
	}
	if opts.Variables == nil {
		opts.Variables = r.Variables
	} else {
		r.Variables = opts.Variables
	}
	if opts.OnSay == nil && r.Say != nil {
		sayFn := r.Say
		opts.OnSay = func(c SayCommand) bool {
			sayFn(c.Text)
			return true
		}
	}
	return opts
}

// SetOptions updates the runner's callback and store options (preserving any active execution state unless Vars/Self maps changed).
func (r *EventRunner) SetOptions(opts CommandsOptions) {
	if r == nil {
		return
	}
	r.opts = opts
	if r.cmds == nil {
		r.cmds = NewCommands(r.effectiveOptions())
		return
	}
	r.cmds.SetOptions(r.effectiveOptions())
}

// ActivePage selects the active page of doc against the runner's Vars store, Self switches, and Variables (plus optional item count).
func (r *EventRunner) ActivePage(itemCount func(string) int) int {
	if r == nil {
		return -1
	}
	return r.doc.ActivePageWith(EventPageContext{
		Vars:      r.opts.Vars,
		ObjectID:  r.opts.ObjectID,
		Self:      r.Self,
		Variables: r.Variables,
		ItemCount: itemCount,
		Funcs:     r.opts.Funcs,
	})
}

// Start runs page from its first command, replacing any page in progress.
func (r *EventRunner) Start(page int) error {
	if page < 0 || page >= len(r.doc.Pages) {
		return fmt.Errorf("flow: map event has no page %d (it has %d)", page, len(r.doc.Pages))
	}
	if r.cmds == nil {
		r.cmds = NewCommands(r.effectiveOptions())
	} else {
		r.cmds.SetOptions(r.effectiveOptions())
	}
	r.err = nil
	r.page = page
	if err := r.cmds.Start(r.doc.Pages[page].Commands); err != nil {
		r.page = -1
		r.err = err
		return err
	}
	return nil
}

// Running reports whether a page is in progress.
func (r *EventRunner) Running() bool { return r != nil && r.page >= 0 }

// Waiting reports what the runner is currently paused on, if anything.
func (r *EventRunner) Waiting() CommandWaitKind {
	if !r.Running() || r.cmds == nil {
		return WaitNone
	}
	return r.cmds.Waiting()
}

// SetActiveStep attaches an externally restored [Step] to a restored WaitMove, WaitDialogue, or WaitCall state.
func (r *EventRunner) SetActiveStep(st Step) {
	if !r.Running() || r.cmds == nil {
		return
	}
	r.cmds.SetActiveStep(st)
}

// PendingSay returns the say command currently awaiting [EventRunner.Continue], if any.
func (r *EventRunner) PendingSay() (SayCommand, bool) {
	if !r.Running() || r.cmds == nil {
		return SayCommand{}, false
	}
	return r.cmds.PendingSay()
}

// Continue advances past a paused say command.
func (r *EventRunner) Continue() error {
	if !r.Running() || r.cmds == nil {
		return ErrNoPendingWait
	}
	return r.cmds.Continue()
}

// PendingChoices returns the choices currently awaiting [EventRunner.Choose], if any.
func (r *EventRunner) PendingChoices() (ChoosePrompt, bool) {
	if !r.Running() || r.cmds == nil {
		return ChoosePrompt{}, false
	}
	return r.cmds.PendingChoices()
}

// Choose picks option index from [EventRunner.PendingChoices] and pushes its command list.
func (r *EventRunner) Choose(index int) error {
	if !r.Running() || r.cmds == nil {
		return ErrNoPendingWait
	}
	return r.cmds.Choose(index)
}

// Err returns the last runtime error encountered during [EventRunner.Update], if any.
func (r *EventRunner) Err() error {
	if r == nil {
		return nil
	}
	return r.err
}

// Update advances the running page by dt, running commands until one waits or the page ends, and reports whether the runner is idle afterwards. Time left over when a wait ends carries into the commands after it.
func (r *EventRunner) Update(dt time.Duration) bool {
	if !r.Running() {
		if r != nil && r.cmds != nil {
			r.cmds.stepBackground(dt)
		}
		return true
	}
	if r.cmds == nil {
		r.cmds = NewCommands(r.effectiveOptions())
	} else {
		r.cmds.SetOptions(r.effectiveOptions())
	}
	idle, err := r.cmds.Update(dt)
	if err != nil {
		r.err = err
		r.page = -1
		return true
	}
	if idle {
		r.page = -1
		return true
	}
	return false
}

// Snapshot returns the runner's state for a save slot.
func (r *EventRunner) Snapshot() EventSnapshot {
	snap := EventSnapshot{
		Version:   EventSnapshotVersion,
		Page:      -1,
		Self:      cloneBoolMap(r.Self),
		Variables: cloneIntMap(r.Variables),
	}
	if !r.Running() || r.cmds == nil {
		return snap
	}
	cs := r.cmds.Snapshot()
	snap.Page = r.page
	if len(cs.Frames) > 0 {
		snap.Command = cs.Frames[0].Next
	}
	snap.Waiting = cs.Waiting
	if len(cs.Frames) > 1 || cs.WaitKind != WaitNone && cs.WaitKind != WaitTime || len(cs.Locals) > 0 {
		snap.Commands = &cs
	}
	return snap
}

// Restore replaces the runner's state with s, which must fit the runner's document; on error the runner is unchanged.
func (r *EventRunner) Restore(s EventSnapshot) error {
	if r == nil {
		return fmt.Errorf("%w: nil runner", ErrInvalidEventSnapshot)
	}
	switch {
	case s.Version != EventSnapshotVersion:
		return fmt.Errorf("%w: version %d (want %d)", ErrInvalidEventSnapshot, s.Version, EventSnapshotVersion)
	case s.Page < -1 || s.Page >= len(r.doc.Pages):
		return fmt.Errorf("%w: page %d of %d", ErrInvalidEventSnapshot, s.Page, len(r.doc.Pages))
	case s.Page == -1 && (s.Command != 0 || s.Waiting != 0 || s.Commands != nil):
		return fmt.Errorf("%w: an idle runner has no command or wait", ErrInvalidEventSnapshot)
	case s.Page >= 0 && (s.Command < 0 || s.Command > len(r.doc.Pages[s.Page].Commands)):
		return fmt.Errorf("%w: command %d of %d on page %d", ErrInvalidEventSnapshot, s.Command, len(r.doc.Pages[s.Page].Commands), s.Page)
	case s.Waiting < 0:
		return fmt.Errorf("%w: negative wait %v", ErrInvalidEventSnapshot, s.Waiting)
	}

	var cmdsSnap CommandsSnapshot
	if s.Page >= 0 {
		if s.Commands != nil {
			cmdsSnap = *s.Commands
			if len(cmdsSnap.Self) == 0 && len(s.Self) > 0 {
				cmdsSnap.Self = cloneBoolMap(s.Self)
			}
			if len(cmdsSnap.Variables) == 0 && len(s.Variables) > 0 {
				cmdsSnap.Variables = cloneIntMap(s.Variables)
			}
		} else {
			if s.Waiting > 0 && (s.Command == 0 || r.doc.Pages[s.Page].Commands[s.Command-1].Wait == nil) {
				return fmt.Errorf("%w: a wait is left but command %d is not a wait", ErrInvalidEventSnapshot, s.Command-1)
			}
			wk := WaitNone
			if s.Waiting > 0 {
				wk = WaitTime
			}
			cmdsSnap = CommandsSnapshot{
				Version:   CommandsSnapshotVersion,
				Frames:    []CommandFrameSnapshot{{Kind: frameRoot, Next: s.Command}},
				WaitKind:  wk,
				Waiting:   s.Waiting,
				Self:      cloneBoolMap(s.Self),
				Variables: cloneIntMap(s.Variables),
			}
		}
	} else {
		cmdsSnap = CommandsSnapshot{
			Version:   CommandsSnapshotVersion,
			Self:      cloneBoolMap(s.Self),
			Variables: cloneIntMap(s.Variables),
		}
	}

	if r.cmds == nil {
		r.cmds = NewCommands(r.effectiveOptions())
	}
	var rootCmds []EventCommand
	if s.Page >= 0 {
		rootCmds = r.doc.Pages[s.Page].Commands
	}
	if err := r.cmds.validateRestore(cmdsSnap, rootCmds); err != nil {
		return err
	}

	r.page = s.Page
	r.err = nil
	r.Self = cloneBoolMap(s.Self)
	r.Variables = cloneIntMap(s.Variables)
	r.cmds.SetOptions(r.effectiveOptions())
	r.cmds.commitRestore(cmdsSnap, rootCmds)
	return nil
}

func cloneBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneIntMap(m map[string]int) map[string]int {
	out := make(map[string]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

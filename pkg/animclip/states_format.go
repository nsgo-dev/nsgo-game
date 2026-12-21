package animclip

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"go.yaml.in/yaml/v3"
)

const fixStateMachine = "write the state machine as version: 1 YAML with entry, states and valid transitions"

// StateMachineVersion is the schema version of *.states.yaml files this package reads and writes.
const StateMachineVersion = 1

// MaxNestedStateMachineDepth caps nested state machine recursion depth to prevent runaway nesting chains.
const MaxNestedStateMachineDepth = 16

// AnyState is the special TransitionDoc.From value matching any active state other than TransitionDoc.To.
const AnyState = "*"

// StateMachineSchemaURL is where the JSON Schema of version 1 sprite state machine documents is published.
const StateMachineSchemaURL = "https://nsgo.games/schemas/states.v1.json"

// StateMachineSchemaComment is the first line EncodeStateMachine writes, pointing YAML language servers at StateMachineSchemaURL.
const StateMachineSchemaComment = "# yaml-language-server: $schema=" + StateMachineSchemaURL

// ParamType is the value kind of a state machine parameter.
type ParamType string

const (
	// ParamFloat holds a finite float64 value (default 0).
	ParamFloat ParamType = "float"
	// ParamBool holds a boolean value (default false).
	ParamBool ParamType = "bool"
	// ParamTrigger is a one-shot boolean pulse set via Trigger and cleared at the end of Update.
	ParamTrigger ParamType = "trigger"
)

// StateMachineDoc is the plain-text YAML schema of a *.states.yaml sprite animation state machine.
type StateMachineDoc struct {
	// Version is the schema version; it must equal StateMachineVersion (1).
	Version int `yaml:"version" schema:"required"`
	// UID is an optional stable file ID assigned by game index or the editor for safe renames.
	UID string `yaml:"uid,omitempty"`
	// Name is an optional human-readable display name for the state machine.
	Name string `yaml:"name,omitempty"`
	// Entry is the name of the state the machine enters when playback starts or resets.
	Entry string `yaml:"entry" schema:"required"`
	// Parameters are the named inputs that transition conditions read.
	Parameters []ParamDoc `yaml:"parameters,omitempty"`
	// States are the named animation states of the base layer.
	States []StateDoc `yaml:"states" schema:"required"`
	// Transitions are the directed edges evaluated on every fixed Update step, ordered by descending priority and declaration order.
	Transitions []TransitionDoc `yaml:"transitions,omitempty"`
	// Layers are optional additional concurrent state machine layers composited in declaration order on top of the base layer.
	Layers []StateMachineLayerDoc `yaml:"layers,omitempty"`
}

// LayerBlendMode selects how an overlay layer composes over lower layers.
type LayerBlendMode string

const (
	// LayerBlendReplace blends the layer over lower layers by weight (default when empty).
	LayerBlendReplace LayerBlendMode = "replace"
	// LayerBlendAdditive adds the layer's weighted numeric and color deltas onto lower layers.
	LayerBlendAdditive LayerBlendMode = "additive"
)

// StateMachineLayerDoc declares one concurrent overlay state machine layer composited over lower layers.
type StateMachineLayerDoc struct {
	// Name is the unique layer identifier within the state machine, such as "upper_body" or "hit_flash".
	Name string `yaml:"name" schema:"required"`
	// Weight is the optional layer influence in [0, 1]; nil defaults to 1.
	Weight *float32 `yaml:"weight,omitempty" schema:"minimum=0,maximum=1"`
	// WeightParam optionally names a declared float parameter (clamped to [0, 1]) that drives layer weight at runtime.
	WeightParam string `yaml:"weightParam,omitempty"`
	// Mode selects how this layer composes onto lower layers: "replace" (default) or "additive".
	Mode LayerBlendMode `yaml:"mode,omitempty" schema:"enum=replace|additive"`
	// Properties optionally restricts which track property names (such as "tint", "alpha", or "sprite.frame") this layer writes; empty allows all properties.
	Properties []string `yaml:"properties,omitempty"`
	// Targets optionally restricts which track target IDs (such as "" for self or a child object ID) this layer writes; empty allows all targets.
	Targets []string `yaml:"targets,omitempty"`
	// Entry is the name of the layer's initial state when playback starts or resets.
	Entry string `yaml:"entry" schema:"required"`
	// States are the named animation states of this layer.
	States []StateDoc `yaml:"states" schema:"required"`
	// Transitions are the directed edges evaluated on every fixed Update step for this layer.
	Transitions []TransitionDoc `yaml:"transitions,omitempty"`
}

// ParamDoc declares one named parameter of a StateMachineDoc.
type ParamDoc struct {
	// Name is the parameter identifier used in transition expressions, such as "move.x", "velocity.y", "on_floor" or "jump".
	Name string `yaml:"name" schema:"required"`
	// Type is the parameter kind: "float", "bool" or "trigger".
	Type ParamType `yaml:"type" schema:"required,enum=float|bool|trigger"`
	// Default is the optional starting value: a number for "float", a boolean for "bool", and omitted for "trigger".
	Default any `yaml:"default,omitempty"`
}

// StateDoc declares one state of a StateMachineDoc.
type StateDoc struct {
	// Name is the unique state name within the state machine, such as "idle" or "run".
	Name string `yaml:"name" schema:"required"`
	// Clip is the project-relative path or resolver key of the animation clip resource played while this state is active.
	Clip string `yaml:"clip,omitempty"`
	// Blend1D optionally makes this state a 1D blend space driven by one float parameter, instead of playing Clip. A state chooses exactly one of clip, blend1d, blend2d or states.
	Blend1D *Blend1DDoc `yaml:"blend1d,omitempty"`
	// Blend2D optionally makes this state a 2D blend space that picks or blends clip samples by two float parameters, instead of playing Clip. A state chooses exactly one of clip, blend1d, blend2d or states.
	Blend2D *Blend2DDoc `yaml:"blend2d,omitempty"`
	// Nested optionally names a nested state machine resource this state runs, instead of playing Clip. A state chooses exactly one of clip, blend1d, blend2d or states.
	Nested string `yaml:"states,omitempty"`
	// Speed is an optional playback speed multiplier (> 0); 0 or omitted plays at 1x speed.
	Speed float32 `yaml:"speed,omitempty" schema:"minimum=0"`
	// Loop optionally overrides the clip's own loop setting while played in this state.
	Loop *bool `yaml:"loop,omitempty"`
	// X is an optional horizontal coordinate of this state node in the editor graph.
	X *float32 `yaml:"x,omitempty"`
	// Y is an optional vertical coordinate of this state node in the editor graph.
	Y *float32 `yaml:"y,omitempty"`
}

// Blend1DDoc selects or blends clip samples along a single scalar float parameter.
type Blend1DDoc struct {
	// Param is the declared float parameter name driving the 1D blend space.
	Param string `yaml:"param" schema:"required"`
	// Mode selects "discrete" (nearest sample with phase sync, default when empty) or "blend" (linear numeric and color blending).
	Mode string `yaml:"mode,omitempty" schema:"enum=discrete|blend"`
	// Hysteresis is an optional non-negative dead-band distance preventing rapid oscillation between adjacent samples in "discrete" mode.
	Hysteresis float32 `yaml:"hysteresis,omitempty" schema:"minimum=0"`
	// Samples are the clips placed along Param.
	Samples []Blend1DSampleDoc `yaml:"samples" schema:"required"`
}

// Blend1DSampleDoc places one clip at Value on a Blend1DDoc's parameter axis.
type Blend1DSampleDoc struct {
	// Value is the sample coordinate along Param.
	Value float32 `yaml:"value"`
	// Clip is the project-relative path or resolver key of the animation clip resource.
	Clip string `yaml:"clip" schema:"required"`
}

// Blend2DDoc selects or blends clip samples from a two-dimensional parameter vector.
type Blend2DDoc struct {
	// X is the declared float parameter name for the horizontal axis.
	X string `yaml:"x" schema:"required"`
	// Y is the declared float parameter name for the vertical axis.
	Y string `yaml:"y" schema:"required"`
	// Mode selects "discrete" (nearest sample with phase sync, default when empty) or "blend" (barycentric numeric and color blending).
	Mode string `yaml:"mode,omitempty" schema:"enum=discrete|blend"`
	// Hysteresis is an optional non-negative dead-band distance preventing directional chatter in "discrete" mode.
	Hysteresis float32 `yaml:"hysteresis,omitempty" schema:"minimum=0"`
	// Samples are the clips placed in the 2D parameter space.
	Samples []BlendSampleDoc `yaml:"samples" schema:"required"`
}

// BlendSampleDoc places one clip at the point (X, Y) of a Blend2DDoc's parameter space.
type BlendSampleDoc struct {
	// X is the sample horizontal coordinate.
	X float32 `yaml:"x"`
	// Y is the sample vertical coordinate.
	Y float32 `yaml:"y"`
	// Clip is the project-relative path or resolver key of the animation clip resource.
	Clip string `yaml:"clip" schema:"required"`
}

// TransitionDoc declares one directed transition from From (or "*" for any state) to To.
type TransitionDoc struct {
	// From is the source state name, or "*" (AnyState) to match any state other than To.
	From string `yaml:"from" schema:"required"`
	// To is the target state name; it must name a state in States.
	To string `yaml:"to" schema:"required"`
	// Label is an optional human-readable summary shown on the editor graph edge and LEAVING list.
	Label string `yaml:"label,omitempty"`
	// When is an optional boolean expression over declared parameters, such as "|move.x| > 0.1" or "jump && on_floor".
	When string `yaml:"when,omitempty"`
	// OnEnd fires this transition when the source state finishes playing (and When, if set, is also true).
	OnEnd bool `yaml:"onEnd,omitempty"`
	// Switch selects when and how the transition takes effect: "immediate" (default), "sync" (preserves normalized clip phase), or "atEnd" (waits for the source state or loop cycle to finish).
	Switch string `yaml:"switch,omitempty" schema:"enum=immediate|sync|atEnd"`
	// XFade is the crossfade duration in seconds into the target state; numeric and color tracks blend linearly while discrete frames switch at midpoint.
	XFade float32 `yaml:"xfade,omitempty" schema:"minimum=0"`
	// Priority orders transitions that could fire on the same step; higher priority wins over declaration order.
	Priority int `yaml:"priority,omitempty"`
}

// StateMachineError reports a validation error in a StateMachineDoc together with the YAML field path that caused it, so callers such as assetcheck can locate the exact line.
type StateMachineError struct {
	// Path is the sequence of YAML mapping keys and decimal slice indices leading to the offending field, such as ["transitions", "2", "to"].
	Path []string
	// Message describes what is wrong and how to fix it.
	Message string
}

// Error implements error.
func (e *StateMachineError) Error() string {
	if len(e.Path) == 0 {
		return "animclip: " + e.Message
	}
	return fmt.Sprintf("animclip: %s: %s", strings.Join(e.Path, "."), e.Message)
}

func smErr(msg string, path ...string) error {
	se := &StateMachineError{Path: path, Message: msg}
	parts := make([]any, len(path))
	for i, p := range path {
		if n, err := strconv.Atoi(p); err == nil && n >= 0 {
			parts[i] = n
		} else {
			parts[i] = p
		}
	}
	return &loaderr.Error{
		Field:   loaderr.Path(parts...),
		Problem: se.Error(),
		Fix:     fixStateMachine,
		Err:     se,
	}
}

// ParseStateMachine decodes data as a *.states.yaml document, refusing unknown fields, trailing documents, unsupported versions and invalid states, parameters or transition expressions.
//
// Errors are *loaderr.Error values with line, field and fix; validation errors keep *StateMachineError in the chain.
func ParseStateMachine(data []byte) (*StateMachineDoc, error) {
	doc, err := parseStateMachine(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixStateMachine)
	}
	return doc, nil
}

func parseStateMachine(data []byte) (*StateMachineDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, smErr("empty state machine document")
	}
	var doc StateMachineDoc
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("animclip: decode states: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, smErr("unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("animclip: decode states: %w", err)
	}
	if err := ValidateStateMachine(&doc); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&doc)
	return &doc, nil
}

// ValidateStateMachine checks doc's version, header, parameters, states, entry state and every transition's endpoints and condition expression.
func ValidateStateMachine(doc *StateMachineDoc) error {
	if doc == nil {
		return smErr("nil state machine")
	}
	if doc.Version != StateMachineVersion {
		return smErr(fmt.Sprintf("unsupported version %d (want %d)", doc.Version, StateMachineVersion), "version")
	}
	if doc.UID != "" && !resource.ValidUID(doc.UID) {
		return smErr(fmt.Sprintf("uid %q must be %d characters of 0-9 and a-z without i, l, o and u", doc.UID, resource.UIDLength), "uid")
	}

	params := make(map[string]ParamType, len(doc.Parameters))
	for i := range doc.Parameters {
		p := &doc.Parameters[i]
		idx := strconv.Itoa(i)
		if !validParamIdent(p.Name) {
			return smErr(fmt.Sprintf("invalid parameter name %q (use letters, digits, '_' and '.', starting with a letter or '_')", p.Name), "parameters", idx, "name")
		}
		if _, dup := params[p.Name]; dup {
			return smErr(fmt.Sprintf("duplicate parameter %q", p.Name), "parameters", idx, "name")
		}
		switch p.Type {
		case ParamFloat:
			if p.Default != nil {
				v, ok := toFloat64(p.Default)
				if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
					return smErr(fmt.Sprintf("float parameter %q default must be a finite number", p.Name), "parameters", idx, "default")
				}
				p.Default = v
			}
		case ParamBool:
			if p.Default != nil {
				if _, ok := p.Default.(bool); !ok {
					return smErr(fmt.Sprintf("bool parameter %q default must be a boolean", p.Name), "parameters", idx, "default")
				}
			}
		case ParamTrigger:
			if p.Default != nil {
				return smErr(fmt.Sprintf("trigger parameter %q cannot have a default value", p.Name), "parameters", idx, "default")
			}
		default:
			return smErr(fmt.Sprintf("parameter %q has unknown type %q (want %q, %q or %q)", p.Name, p.Type, ParamFloat, ParamBool, ParamTrigger), "parameters", idx, "type")
		}
		params[p.Name] = p.Type
	}

	if err := validateMachineGraph(doc.States, doc.Entry, doc.Transitions, params, nil); err != nil {
		return err
	}

	layerNames := make(map[string]struct{}, len(doc.Layers))
	for i := range doc.Layers {
		layer := &doc.Layers[i]
		idx := strconv.Itoa(i)
		prefix := []string{"layers", idx}
		if strings.TrimSpace(layer.Name) == "" || layer.Name != strings.TrimSpace(layer.Name) {
			return smErr(fmt.Sprintf("invalid layer name %q", layer.Name), appendPath(prefix, "name")...)
		}
		if _, dup := layerNames[layer.Name]; dup {
			return smErr(fmt.Sprintf("duplicate layer %q", layer.Name), appendPath(prefix, "name")...)
		}
		layerNames[layer.Name] = struct{}{}
		if layer.Weight != nil {
			w := float64(*layer.Weight)
			if math.IsNaN(w) || math.IsInf(w, 0) || w < 0 || w > 1 {
				return smErr(fmt.Sprintf("layer %q weight %v must be finite and in [0, 1]", layer.Name, *layer.Weight), appendPath(prefix, "weight")...)
			}
		}
		if layer.WeightParam != "" {
			if typ, ok := params[layer.WeightParam]; !ok || typ != ParamFloat {
				return smErr(fmt.Sprintf("layer %q weightParam %q must be a declared float", layer.Name, layer.WeightParam), appendPath(prefix, "weightParam")...)
			}
		}
		if layer.Mode != "" && layer.Mode != LayerBlendReplace && layer.Mode != LayerBlendAdditive {
			return smErr(fmt.Sprintf("layer %q mode %q must be replace or additive", layer.Name, layer.Mode), appendPath(prefix, "mode")...)
		}
		for j, prop := range layer.Properties {
			if strings.TrimSpace(prop) == "" || prop != strings.TrimSpace(prop) {
				return smErr(fmt.Sprintf("layer %q property filter %q must be non-empty", layer.Name, prop), appendPath(prefix, "properties", strconv.Itoa(j))...)
			}
		}
		if err := validateMachineGraph(layer.States, layer.Entry, layer.Transitions, params, prefix); err != nil {
			return err
		}
	}
	return nil
}

func appendPath(prefix []string, more ...string) []string {
	out := make([]string, 0, len(prefix)+len(more))
	out = append(out, prefix...)
	out = append(out, more...)
	return out
}

func validateMachineGraph(stateDocs []StateDoc, entry string, transitions []TransitionDoc, params map[string]ParamType, prefix []string) error {
	if len(stateDocs) == 0 {
		return smErr("state machine must define at least one state", appendPath(prefix, "states")...)
	}
	states := make(map[string]struct{}, len(stateDocs))
	for i := range stateDocs {
		st := &stateDocs[i]
		idx := strconv.Itoa(i)
		if strings.TrimSpace(st.Name) == "" || st.Name != strings.TrimSpace(st.Name) || st.Name == AnyState {
			return smErr(fmt.Sprintf("invalid state name %q", st.Name), appendPath(prefix, "states", idx, "name")...)
		}
		if _, dup := states[st.Name]; dup {
			return smErr(fmt.Sprintf("duplicate state %q", st.Name), appendPath(prefix, "states", idx, "name")...)
		}
		variants := 0
		if strings.TrimSpace(st.Clip) != "" {
			variants++
		}
		if st.Blend1D != nil {
			variants++
		}
		if st.Blend2D != nil {
			variants++
		}
		if strings.TrimSpace(st.Nested) != "" {
			variants++
		}
		if variants == 0 {
			return smErr(fmt.Sprintf("state %q must name a clip", st.Name), appendPath(prefix, "states", idx, "clip")...)
		}
		if variants > 1 {
			return smErr(fmt.Sprintf("state %q must choose exactly one of clip, blend1d, blend2d or states", st.Name), appendPath(prefix, "states", idx)...)
		}
		if st.Blend1D != nil {
			b := st.Blend1D
			if b.Param == "" {
				return smErr(fmt.Sprintf("state %q blend1d must name param", st.Name), appendPath(prefix, "states", idx, "blend1d", "param")...)
			}
			if typ, ok := params[b.Param]; !ok || typ != ParamFloat {
				return smErr(fmt.Sprintf("state %q blend1d parameter %q must be a declared float", st.Name, b.Param), appendPath(prefix, "states", idx, "blend1d", "param")...)
			}
			if b.Mode != "" && b.Mode != "discrete" && b.Mode != "blend" {
				return smErr(fmt.Sprintf("state %q blend1d mode %q must be discrete or blend", st.Name, b.Mode), appendPath(prefix, "states", idx, "blend1d", "mode")...)
			}
			if math.IsNaN(float64(b.Hysteresis)) || math.IsInf(float64(b.Hysteresis), 0) || b.Hysteresis < 0 {
				return smErr(fmt.Sprintf("state %q blend1d hysteresis %v must be finite and non-negative", st.Name, b.Hysteresis), appendPath(prefix, "states", idx, "blend1d", "hysteresis")...)
			}
			if len(b.Samples) == 0 {
				return smErr(fmt.Sprintf("state %q blend1d must define samples", st.Name), appendPath(prefix, "states", idx, "blend1d", "samples")...)
			}
			for sample, s := range b.Samples {
				if strings.TrimSpace(s.Clip) == "" {
					return smErr("blend1d sample must name a clip", appendPath(prefix, "states", idx, "blend1d", "samples", strconv.Itoa(sample), "clip")...)
				}
				if math.IsNaN(float64(s.Value)) || math.IsInf(float64(s.Value), 0) {
					return smErr("blend1d sample value must be finite", appendPath(prefix, "states", idx, "blend1d", "samples", strconv.Itoa(sample), "value")...)
				}
			}
		}
		if st.Blend2D != nil {
			b := st.Blend2D
			if b.X == "" || b.Y == "" {
				return smErr(fmt.Sprintf("state %q blend2d must name x and y parameters", st.Name), appendPath(prefix, "states", idx, "blend2d")...)
			}
			for _, name := range []string{b.X, b.Y} {
				if typ, ok := params[name]; !ok || typ != ParamFloat {
					return smErr(fmt.Sprintf("state %q blend2d parameter %q must be a declared float", st.Name, name), appendPath(prefix, "states", idx, "blend2d")...)
				}
			}
			if b.Mode != "" && b.Mode != "discrete" && b.Mode != "blend" {
				return smErr(fmt.Sprintf("state %q blend2d mode %q must be discrete or blend", st.Name, b.Mode), appendPath(prefix, "states", idx, "blend2d", "mode")...)
			}
			if math.IsNaN(float64(b.Hysteresis)) || math.IsInf(float64(b.Hysteresis), 0) || b.Hysteresis < 0 {
				return smErr(fmt.Sprintf("state %q blend2d hysteresis %v must be finite and non-negative", st.Name, b.Hysteresis), appendPath(prefix, "states", idx, "blend2d", "hysteresis")...)
			}
			if len(b.Samples) == 0 {
				return smErr(fmt.Sprintf("state %q blend2d must define samples", st.Name), appendPath(prefix, "states", idx, "blend2d", "samples")...)
			}
			for sample, s := range b.Samples {
				if strings.TrimSpace(s.Clip) == "" {
					return smErr("blend2d sample must name a clip", appendPath(prefix, "states", idx, "blend2d", "samples", strconv.Itoa(sample), "clip")...)
				}
				if math.IsNaN(float64(s.X)) || math.IsInf(float64(s.X), 0) || math.IsNaN(float64(s.Y)) || math.IsInf(float64(s.Y), 0) {
					return smErr("blend2d sample coordinates must be finite", appendPath(prefix, "states", idx, "blend2d", "samples", strconv.Itoa(sample))...)
				}
			}
		}
		if math.IsNaN(float64(st.Speed)) || math.IsInf(float64(st.Speed), 0) || st.Speed < 0 {
			return smErr(fmt.Sprintf("state %q speed %v must be finite and non-negative", st.Name, st.Speed), appendPath(prefix, "states", idx, "speed")...)
		}
		if st.X != nil && (math.IsNaN(float64(*st.X)) || math.IsInf(float64(*st.X), 0)) {
			return smErr(fmt.Sprintf("state %q x must be finite", st.Name), appendPath(prefix, "states", idx, "x")...)
		}
		if st.Y != nil && (math.IsNaN(float64(*st.Y)) || math.IsInf(float64(*st.Y), 0)) {
			return smErr(fmt.Sprintf("state %q y must be finite", st.Name), appendPath(prefix, "states", idx, "y")...)
		}
		states[st.Name] = struct{}{}
	}

	if entry == "" {
		return smErr("missing entry state", appendPath(prefix, "entry")...)
	}
	if _, ok := states[entry]; !ok {
		return smErr(fmt.Sprintf("entry state %q is not defined", entry), appendPath(prefix, "entry")...)
	}

	for i := range transitions {
		tr := &transitions[i]
		idx := strconv.Itoa(i)
		if tr.From == "" {
			return smErr("transition is missing 'from' state", appendPath(prefix, "transitions", idx, "from")...)
		}
		if tr.From != AnyState {
			if _, ok := states[tr.From]; !ok {
				return smErr(fmt.Sprintf("transition from missing state %q", tr.From), appendPath(prefix, "transitions", idx, "from")...)
			}
		}
		if tr.To == "" {
			return smErr("transition is missing 'to' state", appendPath(prefix, "transitions", idx, "to")...)
		}
		if _, ok := states[tr.To]; !ok {
			return smErr(fmt.Sprintf("transition to missing state %q", tr.To), appendPath(prefix, "transitions", idx, "to")...)
		}
		if tr.From == tr.To {
			return smErr(fmt.Sprintf("transition from %q to itself is not allowed", tr.From), appendPath(prefix, "transitions", idx, "to")...)
		}
		if tr.Switch != "" && tr.Switch != "immediate" && tr.Switch != "sync" && tr.Switch != "atEnd" {
			return smErr(fmt.Sprintf("transition switch %q must be immediate, sync or atEnd", tr.Switch), appendPath(prefix, "transitions", idx, "switch")...)
		}
		if math.IsNaN(float64(tr.XFade)) || math.IsInf(float64(tr.XFade), 0) || tr.XFade < 0 {
			return smErr("transition xfade must be finite and non-negative", appendPath(prefix, "transitions", idx, "xfade")...)
		}
		when := strings.TrimSpace(tr.When)
		if tr.When != "" && when == "" {
			return smErr(fmt.Sprintf("transition %s -> %s condition must not be whitespace-only", tr.From, tr.To), appendPath(prefix, "transitions", idx, "when")...)
		}
		if when == "" && !tr.OnEnd && tr.Switch != "atEnd" {
			return smErr(fmt.Sprintf("transition %s -> %s must set 'when' or 'onEnd: true'", tr.From, tr.To), appendPath(prefix, "transitions", idx)...)
		}
		if when != "" {
			if _, err := CompileCondition(when, params); err != nil {
				return smErr(fmt.Sprintf("transition %s -> %s condition %q: %v", tr.From, tr.To, tr.When, err), appendPath(prefix, "transitions", idx, "when")...)
			}
		}
	}
	return nil
}

// EncodeStateMachine validates doc and writes deterministic 2-space YAML preceded by StateMachineSchemaComment.
func EncodeStateMachine(doc *StateMachineDoc) ([]byte, error) {
	if err := ValidateStateMachine(doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(StateMachineSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(doc)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("animclip: encode states: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("animclip: encode states: %w", err)
	}
	return buf.Bytes(), nil
}

// Clone returns a deep copy of doc.
func (doc *StateMachineDoc) Clone() *StateMachineDoc {
	if doc == nil {
		return nil
	}
	out := *doc
	out.Parameters = slices.Clone(doc.Parameters)
	out.States = cloneStates(doc.States)
	out.Transitions = slices.Clone(doc.Transitions)
	if doc.Layers != nil {
		out.Layers = make([]StateMachineLayerDoc, len(doc.Layers))
		for i, layer := range doc.Layers {
			out.Layers[i] = layer
			if layer.Weight != nil {
				w := *layer.Weight
				out.Layers[i].Weight = &w
			}
			out.Layers[i].Properties = slices.Clone(layer.Properties)
			out.Layers[i].Targets = slices.Clone(layer.Targets)
			out.Layers[i].States = cloneStates(layer.States)
			out.Layers[i].Transitions = slices.Clone(layer.Transitions)
		}
	}
	return &out
}

func cloneStates(src []StateDoc) []StateDoc {
	if src == nil {
		return nil
	}
	out := make([]StateDoc, len(src))
	for i, st := range src {
		out[i] = st
		if st.Blend1D != nil {
			b := *st.Blend1D
			b.Samples = slices.Clone(st.Blend1D.Samples)
			out[i].Blend1D = &b
		}
		if st.Blend2D != nil {
			b := *st.Blend2D
			b.Samples = slices.Clone(st.Blend2D.Samples)
			out[i].Blend2D = &b
		}
		if st.Loop != nil {
			v := *st.Loop
			out[i].Loop = &v
		}
		if st.X != nil {
			v := *st.X
			out[i].X = &v
		}
		if st.Y != nil {
			v := *st.Y
			out[i].Y = &v
		}
	}
	return out
}

// State returns a pointer to the named state in doc, or nil when absent.
func (doc *StateMachineDoc) State(name string) *StateDoc {
	if doc == nil {
		return nil
	}
	for i := range doc.States {
		if doc.States[i].Name == name {
			return &doc.States[i]
		}
	}
	return nil
}

// UsedParameters returns the set of parameter names referenced by any transition condition, blend space axis, or layer weightParam.
func (doc *StateMachineDoc) UsedParameters() map[string]bool {
	used := make(map[string]bool)
	if doc == nil {
		return used
	}
	params := doc.paramTypeMap()
	collectGraphParams(doc.States, doc.Transitions, params, used)
	for _, layer := range doc.Layers {
		if layer.WeightParam != "" {
			used[layer.WeightParam] = true
		}
		collectGraphParams(layer.States, layer.Transitions, params, used)
	}
	return used
}

func collectGraphParams(states []StateDoc, transitions []TransitionDoc, params map[string]ParamType, used map[string]bool) {
	for _, st := range states {
		if st.Blend1D != nil && st.Blend1D.Param != "" {
			used[st.Blend1D.Param] = true
		}
		if st.Blend2D != nil {
			if st.Blend2D.X != "" {
				used[st.Blend2D.X] = true
			}
			if st.Blend2D.Y != "" {
				used[st.Blend2D.Y] = true
			}
		}
	}
	for _, tr := range transitions {
		when := strings.TrimSpace(tr.When)
		if when == "" {
			continue
		}
		cond, err := CompileCondition(when, params)
		if err != nil {
			continue
		}
		for _, p := range cond.Params() {
			used[p] = true
		}
	}
}

// UnusedParameters returns the indices into doc.Parameters of parameters that no transition condition, blend space axis, or layer weightParam reads.
func (doc *StateMachineDoc) UnusedParameters() []int {
	if doc == nil {
		return nil
	}
	used := doc.UsedParameters()
	var unused []int
	for i, p := range doc.Parameters {
		if !used[p.Name] {
			unused = append(unused, i)
		}
	}
	return unused
}

func (doc *StateMachineDoc) paramTypeMap() map[string]ParamType {
	m := make(map[string]ParamType, len(doc.Parameters))
	for _, p := range doc.Parameters {
		m[p.Name] = p.Type
	}
	return m
}

func validParamIdent(s string) bool {
	if s == "" || s == "true" || s == "false" || s == "and" || s == "or" || s == "not" || s == "abs" {
		return false
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if i == 0 {
			if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_') {
				return false
			}
			continue
		}
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.') {
			return false
		}
		if b == '.' && (i == len(s)-1 || s[i-1] == '.') {
			return false
		}
	}
	return true
}

func toFloat64(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	default:
		return 0, false
	}
}

// Condition is a compiled boolean transition expression over named state machine parameters.
type Condition struct {
	root   condNode
	params []string
}

// Params returns the sorted unique parameter names referenced by c.
func (c *Condition) Params() []string {
	if c == nil {
		return nil
	}
	return slices.Clone(c.params)
}

// Eval evaluates c against the given float and bool/trigger parameter lookup functions.
func (c *Condition) Eval(getFloat func(string) float64, getBool func(string) bool) bool {
	if c == nil || c.root == nil {
		return true
	}
	return c.root.evalBool(getFloat, getBool)
}

// CompileCondition parses and type-checks expr against params (mapping parameter name to ParamType).
// Supported syntax:
//   - Logical: || (or), && (and), ! (not), ( ... )
//   - Comparisons: ==, !=, <, <=, >, >= (and Unicode ≤, ≥)
//   - Numeric atoms: float literals, float parameter names, |param|, abs(expr), unary -
//   - Boolean atoms: true, false, bool/trigger parameter names, bool == true/false
func CompileCondition(expr string, params map[string]ParamType) (*Condition, error) {
	tokens, err := lexCond(expr)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, errors.New("empty condition expression")
	}
	p := &condParser{
		tokens: tokens,
		params: params,
		used:   make(map[string]struct{}),
	}
	node, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.tokens) {
		return nil, fmt.Errorf("unexpected token %q", p.tokens[p.pos].text)
	}
	used := make([]string, 0, len(p.used))
	for name := range p.used {
		used = append(used, name)
	}
	slices.Sort(used)
	return &Condition{root: node, params: used}, nil
}

type condTokKind uint8

const (
	tokEOF condTokKind = iota
	tokIdent
	tokNumber
	tokAnd
	tokOr
	tokNot
	tokLParen
	tokRParen
	tokBar
	tokEQ
	tokNE
	tokLT
	tokLE
	tokGT
	tokGE
	tokMinus
)

type condTok struct {
	kind condTokKind
	text string
	num  float64
}

func lexCond(s string) ([]condTok, error) {
	var out []condTok
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if strings.HasPrefix(s[i:], "≤") {
			out = append(out, condTok{kind: tokLE, text: "<="})
			i += len("≤")
			continue
		}
		if strings.HasPrefix(s[i:], "≥") {
			out = append(out, condTok{kind: tokGE, text: ">="})
			i += len("≥")
			continue
		}
		switch c {
		case '(':
			out = append(out, condTok{kind: tokLParen, text: "("})
			i++
		case ')':
			out = append(out, condTok{kind: tokRParen, text: ")"})
			i++
		case '-':
			out = append(out, condTok{kind: tokMinus, text: "-"})
			i++
		case '&':
			if i+1 < len(s) && s[i+1] == '&' {
				out = append(out, condTok{kind: tokAnd, text: "&&"})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '&' (use '&&')")
			}
		case '|':
			if i+1 < len(s) && s[i+1] == '|' {
				out = append(out, condTok{kind: tokOr, text: "||"})
				i += 2
			} else {
				out = append(out, condTok{kind: tokBar, text: "|"})
				i++
			}
		case '!':
			if i+1 < len(s) && s[i+1] == '=' {
				out = append(out, condTok{kind: tokNE, text: "!="})
				i += 2
			} else {
				out = append(out, condTok{kind: tokNot, text: "!"})
				i++
			}
		case '=':
			if i+1 < len(s) && s[i+1] == '=' {
				out = append(out, condTok{kind: tokEQ, text: "=="})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '=' (use '==')")
			}
		case '<':
			if i+1 < len(s) && s[i+1] == '=' {
				out = append(out, condTok{kind: tokLE, text: "<="})
				i += 2
			} else {
				out = append(out, condTok{kind: tokLT, text: "<"})
				i++
			}
		case '>':
			if i+1 < len(s) && s[i+1] == '=' {
				out = append(out, condTok{kind: tokGE, text: ">="})
				i += 2
			} else {
				out = append(out, condTok{kind: tokGT, text: ">"})
				i++
			}
		default:
			if (c >= '0' && c <= '9') || (c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9') {
				start := i
				dot := false
				for i < len(s) {
					if s[i] >= '0' && s[i] <= '9' {
						i++
						continue
					}
					if s[i] == '.' && !dot {
						dot = true
						i++
						continue
					}
					break
				}
				txt := s[start:i]
				val, err := strconv.ParseFloat(txt, 64)
				if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
					return nil, fmt.Errorf("invalid number %q", txt)
				}
				out = append(out, condTok{kind: tokNumber, text: txt, num: val})
				continue
			}
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' {
				start := i
				for i < len(s) {
					b := s[i]
					if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '.' {
						i++
					} else {
						break
					}
				}
				txt := s[start:i]
				switch txt {
				case "and":
					out = append(out, condTok{kind: tokAnd, text: txt})
				case "or":
					out = append(out, condTok{kind: tokOr, text: txt})
				case "not":
					out = append(out, condTok{kind: tokNot, text: txt})
				default:
					out = append(out, condTok{kind: tokIdent, text: txt})
				}
				continue
			}
			return nil, fmt.Errorf("unexpected character %q", c)
		}
	}
	return out, nil
}

type condNode interface {
	evalBool(getFloat func(string) float64, getBool func(string) bool) bool
}

type numNode interface {
	evalNum(getFloat func(string) float64) float64
}

type condOrNode struct{ a, b condNode }

func (n condOrNode) evalBool(gf func(string) float64, gb func(string) bool) bool {
	return n.a.evalBool(gf, gb) || n.b.evalBool(gf, gb)
}

type condAndNode struct{ a, b condNode }

func (n condAndNode) evalBool(gf func(string) float64, gb func(string) bool) bool {
	return n.a.evalBool(gf, gb) && n.b.evalBool(gf, gb)
}

type condNotNode struct{ x condNode }

func (n condNotNode) evalBool(gf func(string) float64, gb func(string) bool) bool {
	return !n.x.evalBool(gf, gb)
}

type condLitBool struct{ v bool }

func (n condLitBool) evalBool(func(string) float64, func(string) bool) bool { return n.v }

type condParamBool struct{ name string }

func (n condParamBool) evalBool(_ func(string) float64, gb func(string) bool) bool {
	return gb(n.name)
}

type condBoolEq struct {
	a, b condNode
	neg  bool
}

func (n condBoolEq) evalBool(gf func(string) float64, gb func(string) bool) bool {
	eq := n.a.evalBool(gf, gb) == n.b.evalBool(gf, gb)
	if n.neg {
		return !eq
	}
	return eq
}

type condCmpNum struct {
	op   condTokKind
	a, b numNode
}

func (n condCmpNum) evalBool(gf func(string) float64, _ func(string) bool) bool {
	av, bv := n.a.evalNum(gf), n.b.evalNum(gf)
	switch n.op {
	case tokEQ:
		return av == bv
	case tokNE:
		return av != bv
	case tokLT:
		return av < bv
	case tokLE:
		return av <= bv
	case tokGT:
		return av > bv
	case tokGE:
		return av >= bv
	default:
		return false
	}
}

type numLit struct{ v float64 }

func (n numLit) evalNum(func(string) float64) float64 { return n.v }

type numParam struct{ name string }

func (n numParam) evalNum(gf func(string) float64) float64 { return gf(n.name) }

type numAbs struct{ x numNode }

func (n numAbs) evalNum(gf func(string) float64) float64 { return math.Abs(n.x.evalNum(gf)) }

type numNeg struct{ x numNode }

func (n numNeg) evalNum(gf func(string) float64) float64 { return -n.x.evalNum(gf) }

type condParser struct {
	tokens []condTok
	pos    int
	params map[string]ParamType
	used   map[string]struct{}
}

func (p *condParser) peek() condTok {
	if p.pos >= len(p.tokens) {
		return condTok{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *condParser) next() condTok {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *condParser) parseOr() (condNode, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		p.next()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = condOrNode{left, right}
	}
	return left, nil
}

func (p *condParser) parseAnd() (condNode, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = condAndNode{left, right}
	}
	return left, nil
}

func (p *condParser) parseUnary() (condNode, error) {
	if p.peek().kind == tokNot {
		p.next()
		x, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return condNotNode{x}, nil
	}
	return p.parsePrimary()
}

func (p *condParser) parsePrimary() (condNode, error) {
	t := p.peek()
	switch t.kind {
	case tokLParen:
		// Could be a grouped boolean expression "(a || b)" or a parenthesized numeric comparison "(x) > 0".
		saved := p.pos
		p.next()
		if sub, err := p.parseOr(); err == nil && p.peek().kind == tokRParen {
			p.next()
			if p.peek().kind == tokEQ || p.peek().kind == tokNE {
				op := p.next().kind
				rhs, err := p.parseBoolAtom()
				if err != nil {
					return nil, err
				}
				return condBoolEq{a: sub, b: rhs, neg: op == tokNE}, nil
			}
			return sub, nil
		}
		p.pos = saved
		return p.parseNumericCmp()
	case tokBar, tokNumber, tokMinus:
		return p.parseNumericCmp()
	case tokIdent:
		if t.text == "abs" {
			return p.parseNumericCmp()
		}
		if t.text == "true" || t.text == "false" {
			lhs := condLitBool{v: t.text == "true"}
			p.next()
			if p.peek().kind == tokEQ || p.peek().kind == tokNE {
				op := p.next().kind
				rhs, err := p.parseBoolAtom()
				if err != nil {
					return nil, err
				}
				return condBoolEq{a: lhs, b: rhs, neg: op == tokNE}, nil
			}
			return lhs, nil
		}
		pt, ok := p.params[t.text]
		if !ok {
			return nil, fmt.Errorf("unknown parameter %q", t.text)
		}
		if pt == ParamFloat {
			return p.parseNumericCmp()
		}
		p.used[t.text] = struct{}{}
		p.next()
		lhs := condNode(condParamBool{name: t.text})
		switch p.peek().kind {
		case tokEQ, tokNE:
			op := p.next().kind
			rhs, err := p.parseBoolAtom()
			if err != nil {
				return nil, err
			}
			return condBoolEq{a: lhs, b: rhs, neg: op == tokNE}, nil
		case tokLT, tokLE, tokGT, tokGE:
			return nil, fmt.Errorf("parameter %q is %s and cannot be compared with %q", t.text, pt, p.peek().text)
		}
		return lhs, nil
	default:
		return nil, fmt.Errorf("expected condition expression, got %q", t.text)
	}
}

func (p *condParser) parseBoolAtom() (condNode, error) {
	t := p.next()
	if t.kind != tokIdent {
		return nil, fmt.Errorf("expected boolean value, got %q", t.text)
	}
	if t.text == "true" {
		return condLitBool{v: true}, nil
	}
	if t.text == "false" {
		return condLitBool{v: false}, nil
	}
	pt, ok := p.params[t.text]
	if !ok {
		return nil, fmt.Errorf("unknown parameter %q", t.text)
	}
	if pt == ParamFloat {
		return nil, fmt.Errorf("float parameter %q cannot be compared to a boolean", t.text)
	}
	p.used[t.text] = struct{}{}
	return condParamBool{name: t.text}, nil
}

func (p *condParser) parseNumericCmp() (condNode, error) {
	lhs, err := p.parseNumExpr()
	if err != nil {
		return nil, err
	}
	op := p.peek()
	switch op.kind {
	case tokEQ, tokNE, tokLT, tokLE, tokGT, tokGE:
		p.next()
	default:
		return nil, fmt.Errorf("numeric expression requires a comparison operator (==, !=, <, <=, >, >=), got %q", op.text)
	}
	rhs, err := p.parseNumExpr()
	if err != nil {
		return nil, err
	}
	return condCmpNum{op: op.kind, a: lhs, b: rhs}, nil
}

func (p *condParser) parseNumExpr() (numNode, error) {
	t := p.peek()
	switch t.kind {
	case tokMinus:
		p.next()
		x, err := p.parseNumExpr()
		if err != nil {
			return nil, err
		}
		return numNeg{x}, nil
	case tokBar:
		p.next()
		x, err := p.parseNumExpr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokBar {
			return nil, fmt.Errorf("missing closing '|' in absolute value expression")
		}
		p.next()
		return numAbs{x}, nil
	case tokLParen:
		p.next()
		x, err := p.parseNumExpr()
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("missing closing ')'")
		}
		p.next()
		return x, nil
	case tokNumber:
		p.next()
		return numLit{v: t.num}, nil
	case tokIdent:
		if t.text == "abs" {
			p.next()
			if p.peek().kind != tokLParen {
				return nil, fmt.Errorf("expected '(' after abs")
			}
			p.next()
			x, err := p.parseNumExpr()
			if err != nil {
				return nil, err
			}
			if p.peek().kind != tokRParen {
				return nil, fmt.Errorf("missing closing ')' after abs(...)")
			}
			p.next()
			return numAbs{x}, nil
		}
		pt, ok := p.params[t.text]
		if !ok {
			return nil, fmt.Errorf("unknown parameter %q", t.text)
		}
		if pt != ParamFloat {
			return nil, fmt.Errorf("parameter %q is %s, want float in numeric expression", t.text, pt)
		}
		p.used[t.text] = struct{}{}
		p.next()
		return numParam{name: t.text}, nil
	default:
		return nil, fmt.Errorf("expected numeric value, got %q", t.text)
	}
}

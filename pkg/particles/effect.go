package particles

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/quality"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// EffectFormatVersion is the current schema version of an effect file, written by MarshalEffectYAML and required by UnmarshalEffectYAML.
const EffectFormatVersion = 1

const fixEffect = "correct the effect file as https://nsgo.games/docs/particles/ describes it"

// EffectParamType names the type of an effect parameter.
type EffectParamType string

// The effect parameter types.
const (
	EffectParamFloat EffectParamType = "float"
	EffectParamInt   EffectParamType = "int"
	EffectParamColor EffectParamType = "color"
	EffectParamVec2  EffectParamType = "vec2"
)

// Effect is an effect file: several emitters that play as one effect, and the typed parameters the game sets on it.
type Effect struct {
	// Loop restarts the effect's timeline when its duration (or longest emitter window) ends.
	Loop bool
	// Duration is the effect's timeline length: when Loop is true it is the cycle length (defaulting to the longest emitter window); when Loop is false and positive it caps every emitter's emission window.
	Duration time.Duration
	// Delay is how long after Play the effect waits before starting its emitters.
	Delay time.Duration
	// Prewarm is how long Play simulates in fixed steps before the first draw; zero disables prewarm.
	Prewarm time.Duration
	// SpeedScale scales the player's simulation dt; zero means 1 (normal speed).
	SpeedScale float64
	// OnFinished optionally names what a scene does when a finite effect finishes: "", "none", "disable", "hide" or "destroy".
	OnFinished string
	Emitters   []EffectEmitter
	// Emitters3D are the effect's 3D emitters, in the same file shape as Emitters.
	Emitters3D []EffectEmitter3D
	// Params maps a parameter's name to its type and current value; the file holds the defaults.
	Params map[string]EffectParam

	// revision counts successful parameter writes; see Revision.
	revision uint64
}

// EffectEmitter is one 2D emitter of an Effect: exactly one of File and Config is set.
type EffectEmitter struct {
	// File is the slash-separated path of a particle emitter definition, relative to the asset root.
	File string
	// Config is an inline emitter definition, in the schema of an emitter file without its version.
	Config *Config
	// OffsetX and OffsetY move the emitter from the effect's origin.
	OffsetX, OffsetY float32
	// Delay is how long after the effect starts the emitter starts.
	Delay time.Duration
	// Duration is how long the emitter emits once started; zero means until the effect stops.
	Duration time.Duration
	// MinQuality is the lowest quality level the emitter plays at ("low", "medium" or "high"); empty means every level.
	MinQuality string
	// Bindings bind fields of Config to parameters; they are only set on inline configs.
	Bindings []EffectBinding
	// Events selects which particle events this emitter reports to [EffectPlayer.OnEvent] and how many per second.
	Events EffectEvents
}

// EffectEmitter3D is one 3D emitter of an Effect: exactly one of File and Config is set.
type EffectEmitter3D struct {
	// File is the slash-separated path of a 3D particle emitter definition, relative to the asset root.
	File string
	// Config is an inline 3D emitter definition, in the schema of a 3D emitter file without its version. UnmarshalEffectYAML leaves a "mesh" shape in it with only its meshPath; NewEffectPlayer loads the surface through EffectFiles.MeshSurface3D.
	Config *Emitter3DConfig
	// OffsetX, OffsetY and OffsetZ move the emitter from the effect's origin.
	OffsetX, OffsetY, OffsetZ float32
	// Delay is how long after the effect starts the emitter starts.
	Delay time.Duration
	// Duration is how long the emitter emits once started; zero means until the effect stops.
	Duration time.Duration
	// MinQuality is the lowest quality level the emitter plays at ("low", "medium" or "high"); empty means every level.
	MinQuality string
	// Bindings bind fields of Config to parameters; they are only set on inline configs.
	Bindings []EffectBinding
}

// EffectParam is a typed effect parameter. Only the value field of its Type is set.
type EffectParam struct {
	Type  EffectParamType
	Float float64
	Int   int
	Color core.Color
	Vec2  [2]float32
}

type effectDoc struct {
	Version    docInt                    `yaml:"version"`
	Loop       bool                      `yaml:"loop,omitempty"`
	Duration   docDuration               `yaml:"duration,omitempty"`
	Delay      docDuration               `yaml:"delay,omitempty"`
	Prewarm    docDuration               `yaml:"prewarm,omitempty"`
	SpeedScale float64                   `yaml:"speedScale,omitempty"`
	OnFinished string                    `yaml:"onFinished,omitempty"`
	Emitters   []effectEmitterDoc        `yaml:"emitters,omitempty"`
	Emitters3D []effectEmitter3DDoc      `yaml:"emitters3d,omitempty"`
	Params     map[string]effectParamDoc `yaml:"params,omitempty"`
}

type effectEmitterDoc struct {
	File       string           `yaml:"file,omitempty"`
	Config     *configDoc       `yaml:"config,omitempty"`
	OffsetX    float32          `yaml:"offsetX,omitempty"`
	OffsetY    float32          `yaml:"offsetY,omitempty"`
	Delay      docDuration      `yaml:"delay,omitempty"`
	Duration   docDuration      `yaml:"duration,omitempty"`
	MinQuality string           `yaml:"minQuality,omitempty"`
	Events     *effectEventsDoc `yaml:"events,omitempty"`
}

// effectEmitter3DDoc mirrors effectEmitterDoc for a 3D emitter, whose config is a 3D emitter definition.
type effectEmitter3DDoc struct {
	File       string       `yaml:"file,omitempty"`
	Config     *config3DDoc `yaml:"config,omitempty"`
	OffsetX    float32      `yaml:"offsetX,omitempty"`
	OffsetY    float32      `yaml:"offsetY,omitempty"`
	OffsetZ    float32      `yaml:"offsetZ,omitempty"`
	Delay      docDuration  `yaml:"delay,omitempty"`
	Duration   docDuration  `yaml:"duration,omitempty"`
	MinQuality string       `yaml:"minQuality,omitempty"`
}

type effectEventsDoc struct {
	Death        bool   `yaml:"death,omitempty"`
	Collision    bool   `yaml:"collision,omitempty"`
	MaxPerSecond docInt `yaml:"maxPerSecond,omitempty"`
}

type effectParamDoc struct {
	Type  string     `yaml:"type"`
	Float *float64   `yaml:"float,omitempty"`
	Int   *docInt    `yaml:"int,omitempty"`
	Color *docColor  `yaml:"color,omitempty"`
	Vec2  *[]float32 `yaml:"vec2,omitempty,flow"`
}

// MarshalEffectYAML encodes e as a versioned YAML effect file (version: 1) with fixed key order (parameters sorted by name) and 2-space indentation, so saving the same Effect always yields the same bytes. It refuses an Effect that UnmarshalEffectYAML would refuse.
func MarshalEffectYAML(e Effect) ([]byte, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	doc := effectDoc{
		Version:    EffectFormatVersion,
		Loop:       e.Loop,
		Duration:   docDuration(e.Duration),
		Delay:      docDuration(e.Delay),
		Prewarm:    docDuration(e.Prewarm),
		SpeedScale: e.SpeedScale,
		OnFinished: e.OnFinished,
		Emitters:   make([]effectEmitterDoc, len(e.Emitters)),
		Emitters3D: make([]effectEmitter3DDoc, len(e.Emitters3D)),
	}
	for i, em := range e.Emitters {
		d := effectEmitterDoc{File: em.File, OffsetX: em.OffsetX, OffsetY: em.OffsetY, Delay: docDuration(em.Delay), Duration: docDuration(em.Duration), MinQuality: em.MinQuality}
		if em.Events != (EffectEvents{}) {
			d.Events = &effectEventsDoc{Death: em.Events.Death, Collision: em.Events.Collision, MaxPerSecond: docInt(em.Events.MaxPerSecond)}
		}
		if em.Config != nil {
			cfgDoc, err := configToDoc(*em.Config, false, 0, "")
			if err != nil {
				return nil, fmt.Errorf("particles: effect emitter %d: %w", i, err)
			}
			if err := placeholderDocBindings2D(cfgDoc, em.Config, em.Bindings); err != nil {
				return nil, fmt.Errorf("particles: effect emitter %d: %w", i, err)
			}
			d.Config = cfgDoc
		}
		d.OffsetX = placeholderOffset(d.OffsetX, "offsetX", em.Bindings)
		d.OffsetY = placeholderOffset(d.OffsetY, "offsetY", em.Bindings)
		doc.Emitters[i] = d
	}
	for i, em := range e.Emitters3D {
		d := effectEmitter3DDoc{File: em.File, OffsetX: em.OffsetX, OffsetY: em.OffsetY, OffsetZ: em.OffsetZ, Delay: docDuration(em.Delay), Duration: docDuration(em.Duration), MinQuality: em.MinQuality}
		if em.Config != nil {
			cfgDoc, err := config3DToDoc(*em.Config, 0, "")
			if err != nil {
				return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
			}
			cfgDoc.Version = 0
			if err := placeholderDocBindings3D(cfgDoc, em.Config, em.Bindings); err != nil {
				return nil, fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
			}
			d.Config = cfgDoc
		}
		d.OffsetX = placeholderOffset(d.OffsetX, "offsetX", em.Bindings)
		d.OffsetY = placeholderOffset(d.OffsetY, "offsetY", em.Bindings)
		d.OffsetZ = placeholderOffset(d.OffsetZ, "offsetZ", em.Bindings)
		doc.Emitters3D[i] = d
	}
	if len(e.Params) > 0 {
		doc.Params = make(map[string]effectParamDoc, len(e.Params))
		for name, p := range e.Params {
			d := effectParamDoc{Type: string(p.Type)}
			switch p.Type {
			case EffectParamFloat:
				d.Float = &p.Float
			case EffectParamInt:
				v := docInt(p.Int)
				d.Int = &v
			case EffectParamColor:
				v := docColor(p.Color)
				d.Color = &v
			case EffectParamVec2:
				v := []float32{p.Vec2[0], p.Vec2[1]}
				d.Vec2 = &v
			}
			doc.Params[name] = d
		}
	}
	var root yaml.Node
	if err := root.Encode(yamlzero.Clean(doc)); err != nil {
		return nil, fmt.Errorf("particles: encode effect YAML: %w", err)
	}
	plainYAMLKeys(&root)
	if err := writeEffectBindingNodes(&root, e); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("particles: encode effect YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("particles: encode effect YAML: %w", err)
	}
	return buf.Bytes(), nil
}

func placeholderOffset(v float32, field string, bindings []EffectBinding) float32 {
	if v == 0 {
		for _, b := range bindings {
			if b.Field == field {
				return 1
			}
		}
	}
	return v
}

// writeEffectBindingNodes replaces the scalar values of bound fields in the marshalled document with {param: name, scale: k} mappings.
func writeEffectBindingNodes(root *yaml.Node, e Effect) error {
	for i, em := range e.Emitters {
		for _, b := range em.Bindings {
			var path []any
			if isOffsetField(b.Field) {
				path = []any{"emitters", i, b.Field}
			} else {
				path = []any{"emitters", i, "config"}
				path = append(path, bindingPathSteps(b.Field)...)
			}
			if err := replaceNodeValue(root, path, bindingNode(b)); err != nil {
				return fmt.Errorf("particles: effect emitter %d: %w", i, err)
			}
		}
	}
	for i, em := range e.Emitters3D {
		for _, b := range em.Bindings {
			var path []any
			if isOffsetField(b.Field) {
				path = []any{"emitters3d", i, b.Field}
			} else {
				path = []any{"emitters3d", i, "config"}
				path = append(path, bindingPathSteps(b.Field)...)
			}
			if err := replaceNodeValue(root, path, bindingNode(b)); err != nil {
				return fmt.Errorf("particles: effect 3D emitter %d: %w", i, err)
			}
		}
	}
	return nil
}

// bindingPathSteps turns a binding field path into document path steps: "sizeCurve[2].value" becomes ["sizeCurve", 2, "value"].
func bindingPathSteps(field string) []any {
	var out []any
	for _, part := range strings.Split(field, ".") {
		name, index, hasIndex := cutIndex(part)
		out = append(out, name)
		if hasIndex {
			out = append(out, index)
		}
	}
	return out
}

// UnmarshalEffectYAML decodes a versioned YAML effect file. Besides what UnmarshalConfigYAML refuses in an inline config (and a version inside one), it refuses a version other than EffectFormatVersion, an effect with no emitters, an emitter with both or neither of file and config, a file path that is not a valid slash-separated relative path, a negative delay or duration, an unknown minQuality, a parameter of an unknown type, and a parameter whose value is missing, not finite, or written under another type's key.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it.
func UnmarshalEffectYAML(data []byte) (Effect, error) {
	e, err := unmarshalEffectYAML(data)
	if err != nil {
		return Effect{}, loaderr.Locate(err, "", data, fixEffect)
	}
	return e, nil
}

func unmarshalEffectYAML(data []byte) (Effect, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Effect{}, errors.New("particles: empty effect YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return Effect{}, errors.New("particles: empty effect YAML")
		}
		return Effect{}, fmt.Errorf("particles: decode effect YAML: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Effect{}, errors.New("particles: unexpected trailing YAML document in effect")
		}
		return Effect{}, fmt.Errorf("particles: decode effect YAML: %w", err)
	}
	if err := refuseYAMLNulls(&root); err != nil {
		return Effect{}, err
	}
	params, err := effectParamsFromRoot(&root)
	if err != nil {
		return Effect{}, err
	}
	bindings2D, bindings3D, err := substituteEffectBindings(&root, params)
	if err != nil {
		return Effect{}, err
	}
	normalized, err := yaml.Marshal(&root)
	if err != nil {
		return Effect{}, fmt.Errorf("particles: normalize effect YAML: %w", err)
	}
	strict := yaml.NewDecoder(bytes.NewReader(normalized))
	strict.KnownFields(true)
	var doc effectDoc
	if err := strict.Decode(&doc); err != nil {
		return Effect{}, fmt.Errorf("particles: decode effect YAML: %w", err)
	}
	if doc.Version != EffectFormatVersion {
		return Effect{}, &loaderr.Error{Field: "version", Problem: fmt.Sprintf("particles: unsupported effect version %d (want %d)", doc.Version, EffectFormatVersion), Fix: fmt.Sprintf("set version: %d", EffectFormatVersion)}
	}
	e := Effect{
		Loop:       doc.Loop,
		Duration:   time.Duration(doc.Duration),
		Delay:      time.Duration(doc.Delay),
		Prewarm:    time.Duration(doc.Prewarm),
		SpeedScale: doc.SpeedScale,
		OnFinished: doc.OnFinished,
		Emitters:   make([]EffectEmitter, len(doc.Emitters)),
		Emitters3D: make([]EffectEmitter3D, len(doc.Emitters3D)),
		Params:     params,
	}
	for i, d := range doc.Emitters {
		at := loaderr.Path("emitters", i)
		em := EffectEmitter{File: d.File, OffsetX: d.OffsetX, OffsetY: d.OffsetY, Delay: time.Duration(d.Delay), Duration: time.Duration(d.Duration), MinQuality: d.MinQuality}
		if d.Config != nil {
			if d.Config.Version != 0 {
				return Effect{}, loaderr.Errorf(loaderr.Join(at, "config", "version"), "remove version from the inline config; the effect's version covers it", "particles: version is not allowed in an effect's inline config")
			}
			cfg, err := configFromDoc(d.Config, 0, loaderr.Join(at, "config"))
			if err != nil {
				return Effect{}, err
			}
			em.Config = &cfg
		}
		if d.Events != nil {
			if d.Events.MaxPerSecond < 0 {
				return Effect{}, loaderr.Errorf(loaderr.Join(at, "events", "maxPerSecond"), "set maxPerSecond to zero or more; zero reports every event", "particles: effect emitter %d: negative events.maxPerSecond", i)
			}
			em.Events = EffectEvents{Death: d.Events.Death, Collision: d.Events.Collision, MaxPerSecond: int(d.Events.MaxPerSecond)}
		}
		if i < len(bindings2D) {
			em.Bindings = bindings2D[i]
		}
		e.Emitters[i] = em
	}
	for i, d := range doc.Emitters3D {
		at := loaderr.Path("emitters3d", i)
		em := EffectEmitter3D{File: d.File, OffsetX: d.OffsetX, OffsetY: d.OffsetY, OffsetZ: d.OffsetZ, Delay: time.Duration(d.Delay), Duration: time.Duration(d.Duration), MinQuality: d.MinQuality}
		if d.Config != nil {
			if d.Config.Version != 0 {
				return Effect{}, loaderr.Errorf(loaderr.Join(at, "config", "version"), "remove version from the inline config; the effect's version covers it", "particles: version is not allowed in an effect's inline config")
			}
			cfg, err := config3DFromDoc(d.Config, 0, loaderr.Join(at, "config"))
			if err != nil {
				return Effect{}, err
			}
			em.Config = &cfg
		}
		if i < len(bindings3D) {
			em.Bindings = bindings3D[i]
		}
		e.Emitters3D[i] = em
	}
	yamlzero.Normalize(&e)
	if err := e.Validate(); err != nil {
		return Effect{}, err
	}
	return e, nil
}

// effectParamsFromRoot decodes the effect's params mapping early, because its defaults replace the bindings before the emitter documents decode. The strict pass over the whole file still reports unknown keys.
func effectParamsFromRoot(root *yaml.Node) (map[string]EffectParam, error) {
	doc := root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, nil
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, nil
	}
	var out map[string]EffectParam
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value != "params" {
			continue
		}
		pm := doc.Content[i+1]
		if pm.Kind != yaml.MappingNode {
			return nil, nil
		}
		out = make(map[string]EffectParam, len(pm.Content)/2)
		for j := 0; j+1 < len(pm.Content); j += 2 {
			if pm.Content[j].Kind != yaml.ScalarNode || pm.Content[j].Tag == "!!null" || pm.Content[j].Value == "" {
				return nil, loaderr.Errorf("params", "give every parameter a non-empty name", "particles: parameter name must be a non-empty string")
			}
			name := pm.Content[j].Value
			var d effectParamDoc
			if err := pm.Content[j+1].Decode(&d); err != nil {
				return nil, loaderr.Errorf(loaderr.Join("params", name), "give the parameter one of the types float, int, color or vec2 and its value under the key of that type", "particles: param %q: %v", name, err)
			}
			p, err := paramFromDoc(d)
			if err != nil {
				return nil, loaderr.Errorf(loaderr.Join("params", name), "give the parameter one of the types float, int, color or vec2 and its value under the key of that type", "particles: param %q: %v", name, err)
			}
			if err := p.validate(); err != nil {
				return nil, loaderr.Errorf(loaderr.Join("params", name), "give the parameter a finite value of its type", "particles: param %q: %v", name, err)
			}
			out[name] = p
		}
	}
	return out, nil
}

func paramFromDoc(d effectParamDoc) (EffectParam, error) {
	p := EffectParam{Type: EffectParamType(d.Type)}
	set := 0
	if d.Float != nil {
		set++
	}
	if d.Int != nil {
		set++
	}
	if d.Color != nil {
		set++
	}
	if d.Vec2 != nil {
		set++
	}
	var ok bool
	switch p.Type {
	case EffectParamFloat:
		if ok = d.Float != nil; ok {
			p.Float = *d.Float
		}
	case EffectParamInt:
		if ok = d.Int != nil; ok {
			p.Int = int(*d.Int)
		}
	case EffectParamColor:
		if ok = d.Color != nil; ok {
			p.Color = core.Color(*d.Color)
		}
	case EffectParamVec2:
		if ok = d.Vec2 != nil && len(*d.Vec2) == 2; ok {
			p.Vec2 = [2]float32{(*d.Vec2)[0], (*d.Vec2)[1]}
		}
	default:
		return EffectParam{}, fmt.Errorf("unknown type %q", d.Type)
	}
	if !ok || set != 1 {
		return EffectParam{}, fmt.Errorf("type %s needs exactly one value, under %q (a vec2 is a list of two numbers)", d.Type, d.Type)
	}
	return p, nil
}

// Validate reports the first problem that would make e an invalid effect file.
func (e Effect) Validate() error {
	if e.Duration < 0 {
		return loaderr.Errorf("duration", "use a duration of zero or more", "particles: effect duration %v must not be negative", e.Duration)
	}
	if e.Delay < 0 {
		return loaderr.Errorf("delay", "use a delay of zero or more", "particles: effect delay %v must not be negative", e.Delay)
	}
	if e.Prewarm < 0 {
		return loaderr.Errorf("prewarm", "use a prewarm of zero or more", "particles: effect prewarm %v must not be negative", e.Prewarm)
	}
	if math.IsNaN(e.SpeedScale) || math.IsInf(e.SpeedScale, 0) || e.SpeedScale < 0 {
		return loaderr.Errorf("speedScale", "use a finite speedScale of zero or more", "particles: effect speedScale %v must be finite and non-negative", e.SpeedScale)
	}
	switch e.OnFinished {
	case "", "none", "disable", "hide", "destroy":
	default:
		return loaderr.Errorf("onFinished", "set onFinished to none, disable, hide or destroy", "particles: unknown effect onFinished %q", e.OnFinished)
	}
	if len(e.Emitters) == 0 && len(e.Emitters3D) == 0 {
		return loaderr.Errorf("emitters", "list at least one emitter", "particles: effect has no emitters")
	}
	for i, em := range e.Emitters {
		at := loaderr.Path("emitters", i)
		if err := validateEffectEmitter(at, "", em.File, em.Config != nil, []float32{em.OffsetX, em.OffsetY}, em.Delay, em.Duration, em.MinQuality, em.Bindings, i); err != nil {
			return err
		}
		if em.Events.MaxPerSecond < 0 {
			return loaderr.Errorf(loaderr.Join(at, "events", "maxPerSecond"), "set maxPerSecond to zero or more; zero reports every event", "particles: effect emitter %d: negative events.maxPerSecond", i)
		}
		if em.Config != nil {
			if err := validateShapeBindings2D(at, em.Bindings, em.Config); err != nil {
				return err
			}
		}
		if len(em.Bindings) > 0 {
			if err := validateEffectBindings(at, getConfigBindSpec(), em.Bindings, e.Params, false); err != nil {
				return err
			}
		}
	}
	for i, em := range e.Emitters3D {
		at := loaderr.Path("emitters3d", i)
		if err := validateEffectEmitter(at, "", em.File, em.Config != nil, []float32{em.OffsetX, em.OffsetY, em.OffsetZ}, em.Delay, em.Duration, em.MinQuality, em.Bindings, i); err != nil {
			return err
		}
		if len(em.Bindings) > 0 {
			if em.Config != nil {
				if err := validateShapeBindings3D(at, em.Bindings, em.Config); err != nil {
					return err
				}
			}
			if err := validateEffectBindings(at, getConfig3DBindSpec(), em.Bindings, e.Params, true); err != nil {
				return err
			}
		}
	}
	names := make([]string, 0, len(e.Params))
	for name := range e.Params {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if name == "" {
			return loaderr.Errorf("params", "give every parameter a non-empty name", "particles: parameter name must not be empty")
		}
		if err := e.Params[name].validate(); err != nil {
			return loaderr.Errorf(loaderr.Join("params", name), "give the parameter a finite value of its type", "particles: param %q: %v", name, err)
		}
	}
	return nil
}

// validateEffectEmitter checks one emitter of either dimensionality. index is its position in its list, for the problem text.
func validateEffectEmitter(at, _ string, file string, hasConfig bool, offsets []float32, delay, duration time.Duration, minQuality string, bindings []EffectBinding, index int) error {
	switch {
	case (file == "") == !hasConfig:
		return loaderr.Errorf(at, "give the emitter either file or config", "particles: effect emitter %d needs exactly one of file and config", index)
	case file != "" && (!fs.ValidPath(file) || file == "."):
		return loaderr.Errorf(loaderr.Join(at, "file"), "write a slash-separated path relative to the asset root, without . or .. elements", "particles: effect emitter %d: invalid file path %q", index, file)
	case delay < 0 || duration < 0:
		return loaderr.Errorf(at, "use a delay and duration of zero or more", "particles: effect emitter %d: negative delay or duration", index)
	}
	for _, off := range offsets {
		if !finite32(off) {
			return loaderr.Errorf(at, "use finite offsets", "particles: effect emitter %d: offset is not finite", index)
		}
	}
	if minQuality != "" {
		if l, err := quality.ParseLevel(minQuality); err != nil || l.String() != minQuality {
			return loaderr.Errorf(loaderr.Join(at, "minQuality"), "set minQuality to low, medium or high", "particles: effect emitter %d: unknown minQuality %q", index, minQuality)
		}
	}
	if !hasConfig && len(bindings) > 0 {
		return loaderr.Errorf(at, "bind params only in an inline config; a file-backed emitter's fields cannot bind", "particles: effect emitter %d binds params but has no inline config", index)
	}
	return nil
}

// validateEffectBindings checks the bindings recorded on one emitter against its config schema and the declared params.
func validateEffectBindings(at string, spec *bindSpec, bindings []EffectBinding, params map[string]EffectParam, threeD bool) error {
	for _, b := range bindings {
		bAt := loaderr.Join(at, bindingPathSteps(b.Field)...)
		if b.Field == "" {
			return loaderr.Errorf(bAt, "name the field the param drives", "particles: a binding has no field")
		}
		if !threeD && b.Field == "offsetZ" {
			return loaderr.Errorf(bAt, "2D emitters have offsetX and offsetY only", "particles: a 2D emitter has no offsetZ")
		}
		if b.Kind != EffectParamFloat && b.Kind != EffectParamInt && b.Kind != EffectParamColor && b.Kind != EffectParamVec2 {
			return loaderr.Errorf(bAt, "bind a float, int, vec2 or color field", "particles: binding kind %q is not float, int, vec2 or color", b.Kind)
		}
		if err := checkBindingField(spec, b.Field, b.Kind); err != nil {
			return loaderr.Errorf(bAt, "bind a numeric or color field of the inline config, such as rate or colorCurve[0].color", "%v", err)
		}
		p, ok := params[b.Param]
		if !ok {
			return loaderr.Errorf(bAt, fmt.Sprintf("declare %q under params or bind another name", b.Param), "particles: unknown param %q", b.Param)
		}
		if p.Type != b.Kind {
			return loaderr.Errorf(bAt, fmt.Sprintf("bind %q to a %s field or declare it as %s", b.Param, p.Type, b.Kind), "particles: param %q is %s and cannot drive a %s field", b.Param, p.Type, b.Kind)
		}
		if b.Kind == EffectParamColor {
			if b.Scale != 1 {
				return loaderr.Errorf(bAt, "a color binding takes no scale", "particles: color fields cannot be scaled")
			}
			continue
		}
		if math.IsNaN(b.Scale) || math.IsInf(b.Scale, 0) {
			return loaderr.Errorf(bAt, "use a finite scale", "particles: a binding's scale must be finite")
		}
	}
	return nil
}

func (p EffectParam) validate() error {
	switch p.Type {
	case EffectParamFloat:
		if math.IsNaN(p.Float) || math.IsInf(p.Float, 0) {
			return errors.New("value is not finite")
		}
	case EffectParamVec2:
		if !finite32(p.Vec2[0]) || !finite32(p.Vec2[1]) {
			return errors.New("value is not finite")
		}
	case EffectParamInt, EffectParamColor:
	default:
		return fmt.Errorf("unknown type %q", p.Type)
	}
	return nil
}

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

// SetParam sets the declared parameter name to value, which must be of the parameter's type: a float64 or float32 for float, an int for int, a core.Color for color, and a [2]float32 for vec2. It refuses an undeclared name, a value of another type, and a value that is not finite, leaving the parameter unchanged.
func (e *Effect) SetParam(name string, value any) error {
	if e == nil {
		return errors.New("particles: nil effect")
	}
	p, ok := e.Params[name]
	if !ok {
		return fmt.Errorf("particles: unknown param %q", name)
	}
	switch p.Type {
	case EffectParamFloat:
		switch v := value.(type) {
		case float64:
			p.Float = v
		case float32:
			p.Float = float64(v)
		default:
			return fmt.Errorf("particles: float param %q needs a float64, got %T", name, value)
		}
	case EffectParamInt:
		v, ok := value.(int)
		if !ok {
			return fmt.Errorf("particles: int param %q needs an int, got %T", name, value)
		}
		p.Int = v
	case EffectParamColor:
		v, ok := value.(core.Color)
		if !ok {
			return fmt.Errorf("particles: color param %q needs a core.Color, got %T", name, value)
		}
		p.Color = v
	case EffectParamVec2:
		v, ok := value.([2]float32)
		if !ok {
			return fmt.Errorf("particles: vec2 param %q needs a [2]float32, got %T", name, value)
		}
		p.Vec2 = v
	default:
		return fmt.Errorf("particles: param %q has unknown type %q", name, p.Type)
	}
	if err := p.validate(); err != nil {
		return fmt.Errorf("particles: param %q: %w", name, err)
	}
	if old := e.Params[name]; old == p {
		return nil
	}
	e.Params[name] = p
	e.revision++
	return nil
}

// Revision returns a counter that starts at 0 and increments on every successful SetParam or SetParamValue that changes a parameter. An EffectPlayer compares it to know when to resolve bindings again.
func (e *Effect) Revision() uint64 {
	if e == nil {
		return 0
	}
	return e.revision
}

// SetParamValue sets a declared parameter from a YAML-decoded value, as a scene's particles params mapping gives them: a whole number or float for float and int params, a quoted color string such as "#rrggbb" or "#rrggbbaa" for color params, and a list of two numbers for vec2 params. A float param also accepts whole numbers. It refuses an undeclared name, a value of another type, a fractional int, and a color it cannot parse, leaving the parameter unchanged.
func (e *Effect) SetParamValue(name string, value any) error {
	if e == nil {
		return errors.New("particles: nil effect")
	}
	p, ok := e.Params[name]
	if !ok {
		return fmt.Errorf("particles: unknown param %q", name)
	}
	switch p.Type {
	case EffectParamFloat:
		v, err := yamlNumber(value)
		if err != nil {
			return fmt.Errorf("particles: float param %q needs a number, got %v", name, value)
		}
		p.Float = v
	case EffectParamInt:
		switch n := value.(type) {
		case int:
			p.Int = n
		case int64:
			if n < math.MinInt || n > math.MaxInt {
				return fmt.Errorf("particles: int param %q overflows int: %d", name, n)
			}
			p.Int = int(n)
		case float64:
			if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n < float64(math.MinInt) || n >= -float64(math.MinInt) {
				return fmt.Errorf("particles: int param %q needs a whole number, got %v", name, value)
			}
			p.Int = int(n)
		case float32:
			f := float64(n)
			if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < float64(math.MinInt) || f >= -float64(math.MinInt) {
				return fmt.Errorf("particles: int param %q needs a whole number, got %v", name, value)
			}
			p.Int = int(f)
		default:
			return fmt.Errorf("particles: int param %q needs a whole number, got %T", name, value)
		}
	case EffectParamColor:
		switch c := value.(type) {
		case string:
			parsed, err := csscolor.Parse(c)
			if err != nil {
				return fmt.Errorf("particles: color param %q: %w", name, err)
			}
			p.Color = parsed
		case core.Color:
			p.Color = c
		default:
			return fmt.Errorf("particles: color param %q needs a quoted color string, got %T", name, value)
		}
	case EffectParamVec2:
		var out [2]float32
		switch v := value.(type) {
		case []any:
			if len(v) != 2 {
				return fmt.Errorf("particles: vec2 param %q needs a list of two numbers, got %v", name, value)
			}
			for i := range out {
				f, err := yamlNumber(v[i])
				if err != nil {
					return fmt.Errorf("particles: vec2 param %q: %w", name, err)
				}
				out[i] = float32(f)
			}
		case [2]float32:
			out = v
		case []float32:
			if len(v) != 2 {
				return fmt.Errorf("particles: vec2 param %q needs a list of two numbers, got %v", name, value)
			}
			out = [2]float32{v[0], v[1]}
		case []float64:
			if len(v) != 2 {
				return fmt.Errorf("particles: vec2 param %q needs a list of two numbers, got %v", name, value)
			}
			out = [2]float32{float32(v[0]), float32(v[1])}
		case []int:
			if len(v) != 2 {
				return fmt.Errorf("particles: vec2 param %q needs a list of two numbers, got %v", name, value)
			}
			out = [2]float32{float32(v[0]), float32(v[1])}
		default:
			return fmt.Errorf("particles: vec2 param %q needs a list of two numbers, got %v", name, value)
		}
		p.Vec2 = out
	default:
		return fmt.Errorf("particles: param %q has unknown type %q", name, p.Type)
	}
	if err := p.validate(); err != nil {
		return fmt.Errorf("particles: param %q: %w", name, err)
	}
	if old := e.Params[name]; old == p {
		return nil
	}
	e.Params[name] = p
	e.revision++
	return nil
}

func yamlNumber(value any) (float64, error) {
	switch v := value.(type) {
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	default:
		return 0, fmt.Errorf("not a number")
	}
}

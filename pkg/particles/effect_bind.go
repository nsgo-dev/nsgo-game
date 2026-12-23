package particles

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// EffectBinding writes an effect parameter into one field of an emitter, with an optional scale.
type EffectBinding struct {
	// Field is the field's path within the emitter's inline config, such as "rate" or "sizeCurve[1].value"; for the emitter's placement it is "offsetX", "offsetY" or "offsetZ".
	Field string
	// Param is the declared parameter that drives the field.
	Param string
	// Scale multiplies the parameter before it is written; 1 leaves it as it is. It applies to float and int fields; color fields take no scale.
	Scale float64
	// Kind is the field's type: EffectParamFloat, EffectParamInt or EffectParamColor; the parameter must have the same type.
	Kind EffectParamType
}

// bindSpec describes the fields of one mapping in an inline emitter config that may be bound to a parameter.
type bindSpec struct {
	// kind is the field's parameter type when this spec is a bindable leaf (float, int, color, or vec2), empty otherwise.
	kind EffectParamType
	// duration is true when a float parameter drives a duration field (YAML duration string, Go time.Duration).
	duration bool
	// fields are the mapping's bindable scalar fields and composite children.
	fields map[string]*bindSpec
	// items describes each element of a sequence field such as bursts or a curve.
	items *bindSpec
}

func bindScalar(kind EffectParamType) *bindSpec { return &bindSpec{kind: kind} }

func bindDuration() *bindSpec { return &bindSpec{kind: EffectParamFloat, duration: true} }

func bindGroup(children map[string]*bindSpec) *bindSpec { return &bindSpec{fields: children} }

func bindList(item *bindSpec) *bindSpec { return &bindSpec{items: item} }

// scalarSpec returns a spec whose fields are all scalar fields of kind.
func scalarSpec(kind EffectParamType, names ...string) *bindSpec {
	s := &bindSpec{fields: make(map[string]*bindSpec, len(names))}
	for _, name := range names {
		s.fields[name] = bindScalar(kind)
	}
	return s
}

func addScalars(s *bindSpec, kind EffectParamType, names ...string) {
	for _, name := range names {
		s.fields[name] = bindScalar(kind)
	}
}

const maxBindWalkDepth = 16

var (
	configBindOnce   sync.Once
	configBindSpecV  *bindSpec
	config3DBindOnce sync.Once
	config3DBindV    *bindSpec
)

func getConfigBindSpec() *bindSpec {
	configBindOnce.Do(func() { configBindSpecV = buildConfigBindSpec() })
	return configBindSpecV
}

func getConfig3DBindSpec() *bindSpec {
	config3DBindOnce.Do(func() { config3DBindV = buildConfig3DBindSpec() })
	return config3DBindV
}

func buildFloatCurveBindSpec() *bindSpec {
	return bindList(scalarSpec(EffectParamFloat, "t", "value"))
}

func buildColorCurveBindSpec() *bindSpec {
	return bindList(bindGroup(map[string]*bindSpec{
		"t":     bindScalar(EffectParamFloat),
		"color": bindScalar(EffectParamColor),
	}))
}

func buildConfigBindSpec() *bindSpec {
	floatCurve := buildFloatCurveBindSpec()
	colorCurve := buildColorCurveBindSpec()
	root := scalarSpec(EffectParamFloat,
		"x", "y", "rotation", "rate",
		"speedMin", "speedMax", "angleMin", "angleMax",
		"gravityX", "gravityY", "gravityScale",
		"dampingMin", "dampingMax",
		"radialAccelMin", "radialAccelMax", "tangentialAccelMin", "tangentialAccelMax",
		"orbitVelocityMin", "orbitVelocityMax",
		"dragQuadratic",
		"scaleMin", "scaleMax",
		"initialRotationMin", "initialRotationMax", "rotationSpeedMin", "rotationSpeedMax",
		"velocityStretch", "stretchMin", "stretchMax",
	)
	addScalars(root, EffectParamInt, "maxParticles", "z")
	sub := scalarSpec(EffectParamInt, "burstCount")
	addScalars(sub, EffectParamFloat, "inheritVelocity")
	sub.fields["config"] = root
	trail := scalarSpec(EffectParamFloat, "lifetime", "minDistance", "width")
	addScalars(trail, EffectParamInt, "maxPoints")
	trail.fields["color"] = bindScalar(EffectParamColor)
	trail.fields["widthCurve"] = floatCurve
	trail.fields["colorGradient"] = colorCurve
	burst := scalarSpec(EffectParamInt, "count", "countMax", "cycles")
	addScalars(burst, EffectParamFloat, "probability")
	collision := scalarSpec(EffectParamFloat, "bounce", "friction", "radius")
	flipbook := scalarSpec(EffectParamFloat, "fps", "offset")
	addScalars(flipbook, EffectParamInt, "columns", "rows")
	attractor := scalarSpec(EffectParamFloat,
		"x", "y", "rotation", "radius", "width", "height",
		"strength", "radialStrength", "attenuation",
		"directionX", "directionY", "directionality",
	)
	turbulence := scalarSpec(EffectParamFloat, "strength", "scale", "speed", "octaveScale", "octaveMultiplier")
	addScalars(turbulence, EffectParamInt, "octaves")
	vec2 := scalarSpec(EffectParamFloat, "x", "y")
	vec2.kind = EffectParamVec2
	turbulence.fields["scroll"] = vec2
	shape2D := scalarSpec(EffectParamFloat, "radius", "innerRadius", "width", "height", "length", "arc", "rotation")
	shape2D.fields["offset"] = vec2
	shape2D.fields["scale"] = vec2
	vol2D := bindGroup(map[string]*bindSpec{
		"x": floatCurve,
		"y": floatCurve,
	})
	limitVel := bindGroup(map[string]*bindSpec{
		"speed":  floatCurve,
		"dampen": bindScalar(EffectParamFloat),
	})
	root.fields["shape"] = shape2D
	root.fields["rateCurve"] = floatCurve
	root.fields["bursts"] = bindList(burst)
	root.fields["dampingCurve"] = floatCurve
	root.fields["radialAccelCurve"] = floatCurve
	root.fields["tangentialAccelCurve"] = floatCurve
	root.fields["orbitVelocityCurve"] = floatCurve
	root.fields["velocityOverLifetime"] = vol2D
	root.fields["speedCurve"] = floatCurve
	root.fields["limitVelocity"] = limitVel
	root.fields["flipbook"] = flipbook
	root.fields["attractors"] = bindList(attractor)
	root.fields["turbulence"] = turbulence
	root.fields["collision"] = collision
	root.fields["trail"] = trail
	root.fields["sizeCurve"] = floatCurve
	root.fields["sizeCurveMax"] = floatCurve
	root.fields["alphaCurve"] = floatCurve
	root.fields["alphaCurveMax"] = floatCurve
	root.fields["rotationCurve"] = floatCurve
	root.fields["rotationCurveMax"] = floatCurve
	root.fields["colorCurve"] = colorCurve
	root.fields["startColor"] = colorCurve
	root.fields["subEmitters"] = bindList(sub)
	return root
}

func buildConfig3DBindSpec() *bindSpec {
	floatCurve := buildFloatCurveBindSpec()
	colorCurve := buildColorCurveBindSpec()
	root := scalarSpec(EffectParamFloat,
		"rate", "speedMin", "speedMax", "spread", "spherize", "randomizeDirection",
		"drag", "dragQuadratic", "gravityScale", "stretchFactor",
		"sizeMin", "sizeMax", "initialRotationMin", "initialRotationMax",
		"rotationSpeedMin", "rotationSpeedMax", "collisionRadius",
	)
	addScalars(root, EffectParamInt, "maxParticles", "fallbackMaxParticles", "maxTotalParticles")
	root.fields["color"] = bindScalar(EffectParamColor)
	vec3 := scalarSpec(EffectParamFloat, "x", "y", "z")
	quat := scalarSpec(EffectParamFloat, "x", "y", "z", "w")
	root.fields["position"] = vec3
	root.fields["direction"] = vec3
	root.fields["up"] = vec3
	root.fields["axis"] = vec3
	root.fields["gravity"] = vec3
	root.fields["gravityScaleCurve"] = floatCurve
	root.fields["velocityOverLifetime"] = bindGroup(map[string]*bindSpec{
		"x": floatCurve,
		"y": floatCurve,
		"z": floatCurve,
	})
	root.fields["speedModifier"] = floatCurve
	root.fields["limitVelocity"] = bindGroup(map[string]*bindSpec{
		"speed":  floatCurve,
		"dampen": bindScalar(EffectParamFloat),
	})
	root.fields["sizeScaleMin"] = vec3
	root.fields["sizeScaleMax"] = vec3
	root.fields["rotation"] = quat
	shape3D := scalarSpec(EffectParamFloat, "radius", "innerRadius", "angle", "length", "width", "height", "depth", "thickness", "arc")
	shape3D.fields["offset"] = vec3
	shape3D.fields["rotation"] = quat
	shape3D.fields["scale"] = vec3
	root.fields["shape"] = shape3D
	burst := scalarSpec(EffectParamInt, "count", "countMax", "cycles")
	addScalars(burst, EffectParamFloat, "probability")
	root.fields["bursts"] = bindList(burst)
	flipbook := scalarSpec(EffectParamFloat, "fps", "offset")
	addScalars(flipbook, EffectParamInt, "columns", "rows")
	root.fields["flipbook"] = flipbook
	attractor := scalarSpec(EffectParamFloat, "radius", "strength", "attenuation", "directionality", "tightness")
	attractor.fields["position"] = vec3
	attractor.fields["rotation"] = quat
	attractor.fields["size"] = vec3
	attractor.fields["direction"] = vec3
	root.fields["attractors"] = bindList(attractor)
	turbulence := scalarSpec(EffectParamFloat, "strength", "scale", "speed")
	root.fields["turbulence"] = turbulence
	collider := scalarSpec(EffectParamFloat, "radius", "scale", "bounce", "friction", "lifetimeLoss", "minKillSpeed")
	collider.fields["position"] = vec3
	collider.fields["normal"] = vec3
	collider.fields["size"] = vec3
	collider.fields["rotation"] = quat
	root.fields["colliders"] = bindList(collider)
	trail := scalarSpec(EffectParamFloat, "minDistance", "width")
	trail.fields["lifetime"] = bindDuration()
	addScalars(trail, EffectParamInt, "maxPoints", "radialSegments")
	trail.fields["color"] = bindScalar(EffectParamColor)
	trail.fields["widthCurve"] = floatCurve
	trail.fields["colorCurve"] = colorCurve
	root.fields["trail"] = trail
	sub := scalarSpec(EffectParamInt, "amount")
	addScalars(sub, EffectParamFloat, "frequency", "inheritVelocity")
	sub.fields["config"] = root
	root.fields["subEmitters"] = bindList(sub)
	root.fields["rateCurve"] = floatCurve
	root.fields["orbitVelocity"] = floatCurve
	root.fields["radialAccel"] = floatCurve
	root.fields["tangentialAccel"] = floatCurve
	root.fields["damping"] = floatCurve
	root.fields["sizeCurve"] = floatCurve
	root.fields["sizeCurveMax"] = floatCurve
	root.fields["alphaCurve"] = floatCurve
	root.fields["alphaCurveMax"] = floatCurve
	root.fields["rotationCurve"] = floatCurve
	root.fields["rotationCurveMax"] = floatCurve
	root.fields["colorCurve"] = colorCurve
	root.fields["startColor"] = colorCurve
	return root
}

// substituteEffectBindings replaces every {param: ...} value in the effect's emitter mappings with the parameter's default and records the binding, so the emitter document types decode the resolved file. It reports the bindings of the 2D and 3D emitters by index.
func substituteEffectBindings(root *yaml.Node, params map[string]EffectParam) (twoD, threeD [][]EffectBinding, err error) {
	doc := root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, nil, nil
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, nil, nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		switch doc.Content[i].Value {
		case "emitters":
			twoD, err = substituteEmitterList(doc.Content[i+1], getConfigBindSpec(), params, "", "emitters")
		case "emitters3d":
			threeD, err = substituteEmitterList(doc.Content[i+1], getConfig3DBindSpec(), params, "3d", "emitters3d")
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return twoD, threeD, nil
}

// substituteEmitterList rewrites the bindings of one emitters sequence. offsets is "3d" for 3D emitters, whose placements also bind offsetZ; listKey names the sequence for error fields.
func substituteEmitterList(list *yaml.Node, spec *bindSpec, params map[string]EffectParam, offsets, listKey string) ([][]EffectBinding, error) {
	if list.Kind != yaml.SequenceNode {
		return nil, nil
	}
	out := make([][]EffectBinding, len(list.Content))
	for i, em := range list.Content {
		if em.Kind != yaml.MappingNode {
			continue
		}
		var bindings []EffectBinding
		var err error
		bindings, err = substituteEmitterMapping(em, spec, params, offsets, listKey+"["+strconv.Itoa(i)+"]")
		if err != nil {
			return nil, err
		}
		out[i] = bindings
	}
	return out, nil
}

func substituteEmitterMapping(em *yaml.Node, spec *bindSpec, params map[string]EffectParam, offsets, at string) ([]EffectBinding, error) {
	var bindings []EffectBinding
	for i := 0; i+1 < len(em.Content); i += 2 {
		key, val := em.Content[i].Value, em.Content[i+1]
		switch {
		case key == "config" && val.Kind == yaml.MappingNode:
			b, err := substituteMapping(val, spec, params, "", at+".config", 0)
			if err != nil {
				return nil, err
			}
			bindings = append(bindings, b...)
		case isOffsetKey(key, offsets) && val.Kind == yaml.MappingNode:
			b, err := bindingFromNode(val, params, key, EffectParamFloat, at+"."+key)
			if err != nil {
				return nil, err
			}
			def, err := bindingDefaultNode(b.Param, params, EffectParamFloat, false, val)
			if err != nil {
				return nil, err
			}
			*val = *def
			bindings = append(bindings, b)
		}
	}
	return bindings, nil
}

func isOffsetKey(key, offsets string) bool {
	switch key {
	case "offsetX", "offsetY":
		return true
	case "offsetZ":
		return offsets == "3d"
	}
	return false
}

// substituteMapping rewrites the bindings under one mapping whose spec is s and returns the bindings it recorded. field is the binding path assembled so far, and at is the mapping's path for error fields.
func substituteMapping(m *yaml.Node, s *bindSpec, params map[string]EffectParam, field, at string, depth int) ([]EffectBinding, error) {
	if depth > maxBindWalkDepth {
		return nil, loaderr.Errorf(at, "reduce sub-emitter nesting depth", "particles: nesting depth exceeds maximum %d", maxBindWalkDepth)
	}
	var out []EffectBinding
	for i := 0; i+1 < len(m.Content); i += 2 {
		key, val := m.Content[i].Value, m.Content[i+1]
		fs, ok := s.fields[key]
		if !ok {
			continue
		}
		childAt := at + "." + key
		childField := key
		if field != "" {
			childField = field + "." + key
		}
		if fs.kind != "" {
			if val.Kind != yaml.MappingNode {
				continue
			}
			// A composite bindable like vec2 (shape.offset, shape.scale) can either be bound as a whole via {param: name} or have individual child fields (x, y) bound.
			if len(fs.fields) > 0 && !mappingHasKey(val, "param") {
				b, err := substituteMapping(val, fs, params, childField, childAt, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, b...)
				continue
			}
			b, err := bindingFromNode(val, params, childField, fs.kind, childAt)
			if err != nil {
				return nil, err
			}
			def, err := bindingDefaultNode(b.Param, params, fs.kind, fs.duration, val)
			if err != nil {
				return nil, err
			}
			*val = *def
			out = append(out, b)
			continue
		}
		switch {
		case fs.items != nil && val.Kind == yaml.SequenceNode:
			for j, item := range val.Content {
				if item.Kind != yaml.MappingNode {
					continue
				}
				itemField := childField + "[" + strconv.Itoa(j) + "]"
				itemAt := childAt + "[" + strconv.Itoa(j) + "]"
				b, err := substituteMapping(item, fs.items, params, itemField, itemAt, depth+1)
				if err != nil {
					return nil, err
				}
				out = append(out, b...)
			}
		case fs.items == nil && val.Kind == yaml.MappingNode:
			b, err := substituteMapping(val, fs, params, childField, childAt, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, b...)
		}
	}
	return out, nil
}

// bindingFromNode reads one {param: name, scale: k} mapping bound to a field of kind, at the field path at.
func bindingFromNode(n *yaml.Node, params map[string]EffectParam, field string, kind EffectParamType, at string) (EffectBinding, error) {
	b := EffectBinding{Field: field, Kind: kind, Scale: 1}
	var haveParam, haveScale bool
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i].Value, n.Content[i+1]
		switch key {
		case "param":
			if haveParam {
				return EffectBinding{}, nodeError(val, "write param once", "particles: duplicate param in a binding")
			}
			haveParam = true
			if val.Kind != yaml.ScalarNode || val.Tag == "!!null" || val.Value == "" {
				return EffectBinding{}, nodeError(val, "write a declared parameter's name, such as {param: speed}", "particles: a binding's param must be a parameter name")
			}
			b.Param = val.Value
		case "scale":
			if haveScale {
				return EffectBinding{}, nodeError(val, "write scale once", "particles: duplicate scale in a binding")
			}
			haveScale = true
			if kind == EffectParamColor {
				return EffectBinding{}, nodeError(val, "a color binding takes no scale; remove it", "particles: color fields cannot be scaled")
			}
			if err := val.Decode(&b.Scale); err != nil || math.IsNaN(b.Scale) || math.IsInf(b.Scale, 0) {
				return EffectBinding{}, nodeError(val, "write a finite number such as 0.5", "particles: a binding's scale must be a finite number")
			}
		default:
			return EffectBinding{}, nodeError(val, "write {param: name} or {param: name, scale: k}", "particles: unknown binding key %q", key)
		}
	}
	if !haveParam {
		return EffectBinding{}, nodeError(n, "write {param: name} or {param: name, scale: k}", "particles: a binding needs a param")
	}
	p, ok := params[b.Param]
	if !ok {
		return EffectBinding{}, &loaderr.Error{Field: at, Problem: fmt.Sprintf("particles: unknown param %q", b.Param), Fix: fmt.Sprintf("declare %q under params or bind another name", b.Param)}
	}
	if p.Type != kind {
		return EffectBinding{}, &loaderr.Error{Field: at, Problem: fmt.Sprintf("particles: param %q is %s and cannot drive a %s field", b.Param, p.Type, kind), Fix: fmt.Sprintf("bind %q to a %s field or declare it as %s", b.Param, p.Type, kind)}
	}
	return b, nil
}

func cutIndex(part string) (name string, index int, ok bool) {
	if !strings.HasSuffix(part, "]") {
		return part, 0, false
	}
	open := strings.IndexByte(part, '[')
	if open < 0 {
		return part, 0, false
	}
	n, err := strconv.Atoi(part[open+1 : len(part)-1])
	if err != nil {
		return part, 0, false
	}
	return part[:open], n, true
}

func mappingHasKey(n *yaml.Node, key string) bool {
	if n == nil || n.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return true
		}
	}
	return false
}

const maxDurationSeconds = float64(math.MaxInt64/int64(time.Second) - 1)

func secondsToDurationClamped(sec float64) time.Duration {
	if math.IsNaN(sec) || sec <= 0 {
		return 0
	}
	if math.IsInf(sec, 1) || sec >= maxDurationSeconds {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(math.Round(sec * float64(time.Second)))
}

// bindingDefaultNode returns the YAML node that replaces a binding with the parameter's default, of the field's kind.
func bindingDefaultNode(name string, params map[string]EffectParam, kind EffectParamType, isDuration bool, at *yaml.Node) (*yaml.Node, error) {
	p := params[name]
	switch kind {
	case EffectParamFloat:
		if isDuration {
			d := secondsToDurationClamped(p.Float)
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: d.String(), Line: at.Line, Column: at.Column}, nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: formatFloat(p.Float), Line: at.Line, Column: at.Column}, nil
	case EffectParamInt:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(p.Int), Line: at.Line, Column: at.Column}, nil
	case EffectParamVec2:
		return &yaml.Node{
			Kind:   yaml.MappingNode,
			Line:   at.Line,
			Column: at.Column,
			Content: []*yaml.Node{
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "x", Line: at.Line, Column: at.Column},
				{Kind: yaml.ScalarNode, Tag: "!!float", Value: formatFloat(float64(p.Vec2[0])), Line: at.Line, Column: at.Column},
				{Kind: yaml.ScalarNode, Tag: "!!str", Value: "y", Line: at.Line, Column: at.Column},
				{Kind: yaml.ScalarNode, Tag: "!!float", Value: formatFloat(float64(p.Vec2[1])), Line: at.Line, Column: at.Column},
			},
		}, nil
	default:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: docColor(p.Color).hex(), Line: at.Line, Column: at.Column}, nil
	}
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

// bindingNode returns the flow mapping a binding is written as: {param: name} or {param: name, scale: k}.
func bindingNode(b EffectBinding) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode, Style: yaml.FlowStyle}
	n.Content = append(n.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "param"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: b.Param},
	)
	if b.Scale != 1 {
		scale := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: formatFloat(b.Scale)}
		if b.Scale == math.Trunc(b.Scale) && math.Abs(b.Scale) < 1e15 {
			scale.Tag = "!!int"
			scale.Value = strconv.FormatInt(int64(b.Scale), 10)
		}
		n.Content = append(n.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "scale"},
			scale,
		)
	}
	return n
}

// replaceNodeValue sets the value at path in the document tree to repl, creating no keys: the marshalled document must already carry the field.
func replaceNodeValue(n *yaml.Node, path []any, repl *yaml.Node) error {
	if n.Kind == yaml.DocumentNode {
		if len(n.Content) == 0 {
			return fmt.Errorf("particles: effect document is empty")
		}
		return replaceNodeValue(n.Content[0], path, repl)
	}
	if len(path) == 0 {
		return fmt.Errorf("particles: effect binding path is empty")
	}
	switch step := path[0].(type) {
	case string:
		if n.Kind != yaml.MappingNode {
			return fmt.Errorf("particles: effect binding path %v reaches a non-mapping", path)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == step {
				if len(path) == 1 {
					n.Content[i+1] = repl
					return nil
				}
				return replaceNodeValue(n.Content[i+1], path[1:], repl)
			}
		}
	case int:
		if n.Kind != yaml.SequenceNode || step < 0 || step >= len(n.Content) {
			return fmt.Errorf("particles: effect binding path %v reaches a missing sequence item", path)
		}
		if len(path) == 1 {
			n.Content[step] = repl
			return nil
		}
		return replaceNodeValue(n.Content[step], path[1:], repl)
	}
	return fmt.Errorf("particles: effect binding path %v names no field", path)
}

// isOffsetField reports whether a binding drives an emitter's placement rather than an inline config field.
func isOffsetField(field string) bool {
	return field == "offsetX" || field == "offsetY" || field == "offsetZ"
}

type fieldPathPart struct {
	name     string
	index    int
	hasIndex bool
}

func parseFieldPath(field string) ([]fieldPathPart, error) {
	parts := strings.Split(field, ".")
	if field == "" || len(parts) == 0 {
		return nil, fmt.Errorf("particles: empty binding field")
	}
	out := make([]fieldPathPart, len(parts))
	for i, part := range parts {
		name, index, ok := cutIndex(part)
		if name == "" || (ok && index < 0) {
			return nil, fmt.Errorf("particles: invalid binding field %q", field)
		}
		out[i] = fieldPathPart{name: name, index: index, hasIndex: ok}
	}
	return out, nil
}

// checkBindingField reports whether field is a bindable path of kind in the emitter's schema tree root.
func checkBindingField(root *bindSpec, field string, kind EffectParamType) error {
	if isOffsetField(field) {
		if kind != EffectParamFloat {
			return fmt.Errorf("particles: placement field %q needs a float param", field)
		}
		return nil
	}
	parts, err := parseFieldPath(field)
	if err != nil {
		return err
	}
	s := root
	for i, part := range parts {
		f, ok := s.fields[part.name]
		if !ok {
			return fmt.Errorf("particles: %q is not a numeric or color field that can bind a param", field)
		}
		if part.hasIndex {
			if f.items == nil {
				return fmt.Errorf("particles: %q is not a sequence", field)
			}
			s = f.items
			continue
		}
		if f.kind != "" && len(f.fields) == 0 && i != len(parts)-1 {
			return fmt.Errorf("particles: %q names a scalar with a field after it", field)
		}
		s = f
	}
	if s.kind == "" {
		return fmt.Errorf("particles: %q is not a numeric or color field that can bind a param", field)
	}
	if s.kind != kind {
		return fmt.Errorf("particles: %q is a %s field, not %s", field, s.kind, kind)
	}
	return nil
}

// clampBoundFloat clamps a scaled float value for fields with domain bounds (non-negative sizes/rates or [0, 1] fractions).
func clampBoundFloat(field string, v float64) float64 {
	if field == "collision.friction" || strings.HasSuffix(field, ".friction") ||
		strings.HasSuffix(field, ".lifetimeLoss") ||
		strings.HasSuffix(field, ".tightness") ||
		strings.HasSuffix(field, ".directionality") ||
		strings.HasSuffix(field, ".probability") ||
		field == "spherize" || strings.HasSuffix(field, ".spherize") ||
		field == "randomizeDirection" || strings.HasSuffix(field, ".randomizeDirection") ||
		field == "shape.thickness" || strings.HasSuffix(field, ".shape.thickness") {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	if strings.HasPrefix(field, "sizeScaleMin.") || strings.HasPrefix(field, "sizeScaleMax.") ||
		strings.Contains(field, ".sizeScaleMin.") || strings.Contains(field, ".sizeScaleMax.") {
		if v < 0 {
			return 0
		}
		return v
	}
	if field == "shape.arc" || strings.HasSuffix(field, ".shape.arc") {
		if v <= 0 {
			return 1e-4
		}
		if v > float64(maxArcRadians) {
			return float64(maxArcRadians)
		}
		return v
	}
	if field == "t" || strings.HasSuffix(field, ".t") {
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
		return v
	}
	last := field
	if dot := strings.LastIndexByte(field, '.'); dot >= 0 {
		last = field[dot+1:]
	}
	switch last {
	case "rate", "frequency":
		if v < 0 {
			return 0
		}
		if v > MaxRateLimit {
			return MaxRateLimit
		}
	case "dampingMin", "dampingMax", "drag", "dragQuadratic", "spread",
		"scaleMin", "scaleMax",
		"sizeMin", "sizeMax", "radius", "innerRadius", "width", "height", "depth", "length", "angle",
		"bounce", "lifetime", "minDistance", "collisionRadius", "minKillSpeed",
		"velocityStretch", "stretchMin", "stretchMax", "fps", "offset", "attenuation", "scale",
		"octaveScale", "octaveMultiplier":
		if v < 0 {
			return 0
		}
	case "dampen":
		if v < 0 {
			return 0
		}
		if v > 1 {
			return 1
		}
	}
	return v
}

// clampBoundInt clamps a scaled int value for bounded integer fields.
func clampBoundInt(field string, v, maxParticlesLimit int) int {
	last := field
	if dot := strings.LastIndexByte(field, '.'); dot >= 0 {
		last = field[dot+1:]
	}
	switch last {
	case "maxParticles":
		if v < 0 {
			return 0
		}
		if maxParticlesLimit > 0 && v > maxParticlesLimit {
			return maxParticlesLimit
		}
	case "fallbackMaxParticles", "maxTotalParticles", "count", "countMax", "burstCount", "amount":
		if v < 0 {
			return 0
		}
		if v > MaxParticlesLimit {
			return MaxParticlesLimit
		}
	case "maxPoints":
		if v < 0 {
			return 0
		}
		if v > MaxTrailPointsLimit {
			return MaxTrailPointsLimit
		}
	case "radialSegments":
		if v < 3 {
			return 3
		}
		if v > maxTrail3DRadialSegments {
			return maxTrail3DRadialSegments
		}
	case "columns", "rows":
		if v < 0 {
			return 0
		}
	case "octaves":
		if v < 0 {
			return 0
		}
		if v > 8 {
			return 8
		}
	}
	return v
}

func scaleFloat32Param(b EffectBinding, p EffectParam) (float64, error) {
	if p.Type != EffectParamFloat {
		return 0, fmt.Errorf("particles: param %q is %s and cannot drive a float field", b.Param, p.Type)
	}
	if err := p.validate(); err != nil {
		return 0, fmt.Errorf("particles: param %q: %w", b.Param, err)
	}
	scaled := p.Float * b.Scale
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || math.Abs(scaled) > math.MaxFloat32 {
		return 0, fmt.Errorf("particles: binding %q: scaled value is not a finite float32", b.Field)
	}
	return scaled, nil
}

func scaleIntParam(b EffectBinding, p EffectParam, maxParticlesLimit int) (int, error) {
	if p.Type != EffectParamInt {
		return 0, fmt.Errorf("particles: param %q is %s and cannot drive an int field", b.Param, p.Type)
	}
	scaled := math.Round(float64(p.Int) * b.Scale)
	if math.IsNaN(scaled) || math.IsInf(scaled, 0) || scaled < float64(math.MinInt) || scaled >= -float64(math.MinInt) {
		return 0, fmt.Errorf("particles: binding %q: scaled value overflows int", b.Field)
	}
	return clampBoundInt(b.Field, int(scaled), maxParticlesLimit), nil
}

// applyBindingValue writes one parameter value into cfg, the emitter's inline config (or the emitted document's resolved config).
func applyBindingValue(cfg *Config, b EffectBinding, p EffectParam) error {
	return applyBindingToRoot(reflect.ValueOf(cfg), b, p, MaxParticlesLimit)
}

// applyBindingValue3D writes one parameter value into a 3D emitter's inline config.
func applyBindingValue3D(cfg *Emitter3DConfig, b EffectBinding, p EffectParam) error {
	return applyBindingToRoot(reflect.ValueOf(cfg), b, p, maxParticlesLimit3D(cfg.Simulation))
}

func applyBindingToRoot(root reflect.Value, b EffectBinding, p EffectParam, maxParticlesLimit int) error {
	if p.Type != b.Kind {
		return fmt.Errorf("particles: param %q is %s and cannot drive a %s field", b.Param, p.Type, b.Kind)
	}
	if err := p.validate(); err != nil {
		return fmt.Errorf("particles: param %q: %w", b.Param, err)
	}
	switch b.Kind {
	case EffectParamFloat:
		scaled, err := scaleFloat32Param(b, p)
		if err != nil {
			return err
		}
		scaled = clampBoundFloat(b.Field, scaled)
		return setPathValue(root, b.Field, func(v reflect.Value) error {
			if v.Type() == reflect.TypeOf(time.Duration(0)) {
				v.SetInt(int64(secondsToDurationClamped(scaled)))
				return nil
			}
			switch v.Kind() {
			case reflect.Float32, reflect.Float64:
				v.SetFloat(scaled)
				return nil
			}
			return fmt.Errorf("particles: %q does not hold a float", b.Field)
		})
	case EffectParamVec2:
		sx := float64(p.Vec2[0]) * b.Scale
		sy := float64(p.Vec2[1]) * b.Scale
		if math.IsNaN(sx) || math.IsInf(sx, 0) || math.Abs(sx) > math.MaxFloat32 ||
			math.IsNaN(sy) || math.IsInf(sy, 0) || math.Abs(sy) > math.MaxFloat32 {
			return fmt.Errorf("particles: binding %q: scaled vec2 value is not a finite float32", b.Field)
		}
		return setPathValue(root, b.Field, func(v reflect.Value) error {
			if v.Kind() == reflect.Struct {
				fx, okX := structField(v, "x")
				fy, okY := structField(v, "y")
				if okX && okY && fx.Kind() == reflect.Float32 && fy.Kind() == reflect.Float32 {
					fx.SetFloat(sx)
					fy.SetFloat(sy)
					return nil
				}
			}
			return fmt.Errorf("particles: %q does not hold a vec2", b.Field)
		})
	case EffectParamInt:
		n, err := scaleIntParam(b, p, maxParticlesLimit)
		if err != nil {
			return err
		}
		return setPathValue(root, b.Field, func(v reflect.Value) error {
			if v.Kind() != reflect.Int {
				return fmt.Errorf("particles: %q does not hold an int", b.Field)
			}
			v.SetInt(int64(n))
			return nil
		})
	default:
		return setPathValue(root, b.Field, func(v reflect.Value) error {
			if v.Type() != reflect.TypeOf(core.Color(0)) {
				return fmt.Errorf("particles: %q does not hold a color", b.Field)
			}
			v.SetUint(uint64(p.Color))
			return nil
		})
	}
}

// setPathValue walks a Config or Emitter3DConfig value to the field path and calls set on it. Shapes are rewritten through their kind because their sizes are unexported.
func setPathValue(root reflect.Value, field string, set func(reflect.Value) error) error {
	parts, err := parseFieldPath(field)
	if err != nil {
		return err
	}
	if root.Kind() == reflect.Pointer {
		if root.IsNil() {
			return fmt.Errorf("particles: %q reaches a nil %s", field, root.Type().Elem())
		}
		root = root.Elem()
	}
	return setStructPathValue(root, parts, field, set)
}

func setStructPathValue(root reflect.Value, parts []fieldPathPart, field string, set func(reflect.Value) error) error {
	cur := root
	for i, part := range parts {
		if cur.Kind() == reflect.Pointer {
			if cur.IsNil() {
				return fmt.Errorf("particles: %q reaches a nil %s", field, cur.Type().Elem())
			}
			cur = cur.Elem()
		}
		if cur.Kind() != reflect.Struct {
			return fmt.Errorf("particles: %q reaches %s, not a struct", field, cur.Kind())
		}
		if cur.Type() == reflect.TypeOf(Shape{}) && i == len(parts)-1 && !part.hasIndex && part.name != "offset" && part.name != "scale" {
			sh, ok := cur.Addr().Interface().(*Shape)
			if !ok {
				return fmt.Errorf("particles: %q cannot address shape", field)
			}
			return setShapeField(sh, part.name, field, set)
		}
		if cur.Type() == reflect.TypeOf(Shape3D{}) && i == len(parts)-1 && !part.hasIndex {
			sh, ok := cur.Addr().Interface().(*Shape3D)
			if !ok {
				return fmt.Errorf("particles: %q cannot address 3D shape", field)
			}
			return setShape3DField(sh, part.name, field, set)
		}
		fv, ok := structField(cur, part.name)
		if !ok {
			return fmt.Errorf("particles: %q names no field %q", field, part.name)
		}
		if part.hasIndex {
			if fv.Kind() != reflect.Slice || part.index < 0 || part.index >= fv.Len() {
				return fmt.Errorf("particles: %q names no item %d of %q", field, part.index, part.name)
			}
			fv = fv.Index(part.index)
		}
		if i == len(parts)-1 {
			return set(fv)
		}
		cur = fv
	}
	return fmt.Errorf("particles: %q names no field", field)
}

func structField(v reflect.Value, name string) (reflect.Value, bool) {
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue
		}
		if strings.EqualFold(f.Name, name) {
			return v.Field(i), true
		}
	}
	return reflect.Value{}, false
}

func setShapeField(sh *Shape, name, field string, set func(reflect.Value) error) error {
	v := reflect.New(reflect.TypeOf(float32(0))).Elem()
	switch name {
	case "radius":
		if sh.kind != shapeCircle && sh.kind != shapeRing {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.radius))
		if err := set(v); err != nil {
			return err
		}
		sh.radius = float32(v.Float())
	case "innerRadius":
		if sh.kind != shapeCircle && sh.kind != shapeRing {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.innerRadius))
		if err := set(v); err != nil {
			return err
		}
		sh.innerRadius = float32(v.Float())
	case "width":
		if sh.kind != shapeRect {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.width))
		if err := set(v); err != nil {
			return err
		}
		sh.width = float32(v.Float())
	case "height":
		if sh.kind != shapeRect {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.height))
		if err := set(v); err != nil {
			return err
		}
		sh.height = float32(v.Float())
	case "length":
		if sh.kind != shapeLine {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.length))
		if err := set(v); err != nil {
			return err
		}
		sh.length = float32(v.Float())
	case "arc":
		if sh.kind != shapeCircle && sh.kind != shapeRing {
			return fmt.Errorf("particles: %q does not apply to shape kind %s", field, sh.Kind())
		}
		v.SetFloat(float64(sh.arc))
		if err := set(v); err != nil {
			return err
		}
		sh.arc = float32(v.Float())
	case "rotation":
		v.SetFloat(float64(sh.Rotation))
		if err := set(v); err != nil {
			return err
		}
		sh.Rotation = float32(v.Float())
	default:
		return fmt.Errorf("particles: %q names no shape field %q", field, name)
	}
	return nil
}

func setShape3DField(sh *Shape3D, name, field string, set func(reflect.Value) error) error {
	v := reflect.New(reflect.TypeOf(float32(0))).Elem()
	switch name {
	case "radius":
		v.SetFloat(float64(sh.radius))
	case "angle":
		v.SetFloat(float64(sh.angle))
	case "length":
		v.SetFloat(float64(sh.coneLength))
	case "width":
		v.SetFloat(float64(sh.width))
	case "height":
		v.SetFloat(float64(sh.height))
	case "depth":
		v.SetFloat(float64(sh.depth))
	case "thickness":
		v.SetFloat(float64(sh.thickness))
	case "arc":
		v.SetFloat(float64(sh.arc))
	default:
		return fmt.Errorf("particles: %q names no 3D shape field %q", field, name)
	}
	if err := set(v); err != nil {
		return err
	}
	switch name {
	case "radius":
		sh.radius = float32(v.Float())
	case "angle":
		sh.angle = float32(v.Float())
	case "length":
		sh.coneLength = float32(v.Float())
	case "width":
		sh.width = float32(v.Float())
	case "height":
		sh.height = float32(v.Float())
	case "depth":
		sh.depth = float32(v.Float())
	case "thickness":
		if sh.EmitFrom == EmitFromShell {
			return fmt.Errorf("particles: %q cannot be set when emitFrom is shell", field)
		}
		sh.thickness = float32(v.Float())
		sh.hasThickness = true
	case "arc":
		sh.arc = float32(v.Float())
	}
	return nil
}

// shapeAtBinding2D returns the shape a shape-size binding writes and the size's name. It understands "shape.radius" and its nested form "subEmitters[i].config.shape.radius", and reports false for any other binding.
func shapeAtBinding2D(cfg *Config, field string) (Shape, string, bool) {
	parts, err := parseFieldPath(field)
	if err != nil || len(parts) < 2 {
		return Shape{}, "", false
	}
	size, parent := parts[len(parts)-1], parts[len(parts)-2]
	if size.hasIndex || parent.name != "shape" || parent.hasIndex {
		return Shape{}, "", false
	}
	switch size.name {
	case "radius", "innerRadius", "width", "height", "length", "arc":
	default:
		return Shape{}, "", false
	}
	prefix := len(parts) - 2
	if prefix%2 != 0 {
		return Shape{}, "", false
	}
	cur := cfg
	for i := 0; i < prefix; i += 2 {
		if parts[i].name != "subEmitters" || !parts[i].hasIndex || parts[i+1].name != "config" || parts[i+1].hasIndex {
			return Shape{}, "", false
		}
		if parts[i].index < 0 || parts[i].index >= len(cur.SubEmitters) {
			return Shape{}, "", false
		}
		cur = &cur.SubEmitters[parts[i].index].Config
	}
	return cur.Shape, size.name, true
}

// shapeAtBinding3D returns the shape a shape-size binding writes and the size's name, for a 3D emitter's "shape.radius", "shape.angle", "shape.width", "shape.height" or "shape.depth".
func shapeAtBinding3D(cfg *Emitter3DConfig, field string) (Shape3D, string, bool) {
	parts, err := parseFieldPath(field)
	if err != nil || len(parts) != 2 || parts[0].name != "shape" || parts[0].hasIndex || parts[1].hasIndex {
		return Shape3D{}, "", false
	}
	switch parts[1].name {
	case "radius", "angle", "length", "width", "height", "depth", "thickness", "arc":
	default:
		return Shape3D{}, "", false
	}
	return cfg.Shape, parts[1].name, true
}

// shapeTakesSize2D reports whether a 2D shape kind takes size.
func shapeTakesSize2D(kind, size string) bool {
	switch size {
	case "radius", "innerRadius", "arc":
		return kind == "circle" || kind == "ring"
	case "length":
		return kind == "line"
	default:
		return kind == "rect"
	}
}

// shapeTakesSize3D reports whether a 3D shape kind takes size.
func shapeTakesSize3D(kind, size string) bool {
	switch size {
	case "radius", "arc":
		return kind == "sphere" || kind == "hemisphere" || kind == "cone" || kind == "ring"
	case "angle", "length":
		return kind == "cone"
	case "thickness":
		return kind == "sphere" || kind == "hemisphere"
	default:
		return kind == "box"
	}
}

// validateShapeBindings2D refuses a binding that writes a shape size the emitter's declared shape kind does not take, which would otherwise fail only when the effect is saved or played.
func validateShapeBindings2D(at string, bindings []EffectBinding, cfg *Config) error {
	for _, b := range bindings {
		sh, size, ok := shapeAtBinding2D(cfg, b.Field)
		if !ok || shapeTakesSize2D(sh.Kind(), size) {
			continue
		}
		bAt := loaderr.Join(at, bindingPathSteps(b.Field)...)
		return loaderr.Errorf(bAt, "bind a size the emitter's shape kind takes, or change the shape kind", "particles: a %s shape takes no %s", sh.Kind(), size)
	}
	return nil
}

// validateShapeBindings3D does for a 3D emitter config what validateShapeBindings2D does for a 2D one.
func validateShapeBindings3D(at string, bindings []EffectBinding, cfg *Emitter3DConfig) error {
	for _, b := range bindings {
		sh, size, ok := shapeAtBinding3D(cfg, b.Field)
		if !ok {
			continue
		}
		if !shapeTakesSize3D(sh.String(), size) {
			bAt := loaderr.Join(at, bindingPathSteps(b.Field)...)
			return loaderr.Errorf(bAt, "bind a size the emitter's shape kind takes, or change the shape kind", "particles: a %s shape takes no %s", sh.String(), size)
		}
		if size == "thickness" && sh.EmitFrom == EmitFromShell {
			bAt := loaderr.Join(at, bindingPathSteps(b.Field)...)
			return loaderr.Errorf(bAt, "omit emitFrom: shell when binding shape.thickness", "particles: shape.thickness cannot be bound when emitFrom is shell")
		}
	}
	return nil
}

// placeholderDocBindings2D ensures every bound config field of a 2D emitter is present and non-zero in doc so YAML marshaling emits a node for replaceNodeValue to swap, without mutating or invalidating the underlying Config.
func placeholderDocBindings2D(doc *configDoc, cfg *Config, bindings []EffectBinding) error {
	for _, b := range bindings {
		if isOffsetField(b.Field) {
			continue
		}
		if err := placeholderDocBinding2D(doc, cfg, b); err != nil {
			return err
		}
	}
	return nil
}

// placeholderDocBindings3D does for a 3D emitter document what placeholderDocBindings2D does for a 2D one.
func placeholderDocBindings3D(doc *config3DDoc, cfg *Emitter3DConfig, bindings []EffectBinding) error {
	for _, b := range bindings {
		if isOffsetField(b.Field) {
			continue
		}
		if err := placeholderDocBinding3D(doc, cfg, b); err != nil {
			return err
		}
	}
	return nil
}

func placeholderDocBinding2D(doc *configDoc, cfg *Config, b EffectBinding) error {
	parts, err := parseFieldPath(b.Field)
	if err != nil {
		return err
	}
	curDoc := reflect.ValueOf(doc)
	curCfg := cfg
	for i, part := range parts {
		if curDoc.Kind() == reflect.Pointer {
			if curDoc.IsNil() {
				return fmt.Errorf("particles: %q reaches a nil %s", b.Field, curDoc.Type().Elem())
			}
			curDoc = curDoc.Elem()
		}
		if curDoc.Kind() != reflect.Struct {
			return fmt.Errorf("particles: %q reaches %s, not a struct", b.Field, curDoc.Kind())
		}
		fv, ok := structField(curDoc, part.name)
		if !ok {
			return fmt.Errorf("particles: %q names no field %q", b.Field, part.name)
		}
		if part.hasIndex {
			if fv.Kind() != reflect.Slice || part.index < 0 || part.index >= fv.Len() {
				return fmt.Errorf("particles: %q names no item %d of %q", b.Field, part.index, part.name)
			}
			fv = fv.Index(part.index)
			if curCfg != nil && part.name == "subEmitters" && part.index < len(curCfg.SubEmitters) {
				curCfg = &curCfg.SubEmitters[part.index].Config
			} else {
				curCfg = nil
			}
		} else if i < len(parts)-1 && fv.Kind() == reflect.Pointer && fv.IsNil() {
			// Allocate omitted value-backed sections on doc so bound fields inside them marshal and replace cleanly.
			// Trail is pointer-backed in Config, so a nil Trail stays an error.
			switch fv.Type() {
			case reflect.TypeOf((*flipbook2DDoc)(nil)):
				fb := &flipbook2DDoc{}
				if curCfg != nil {
					fb = &flipbook2DDoc{
						Enabled:     curCfg.Flipbook.Enabled,
						Columns:     docInt(curCfg.Flipbook.Columns),
						Rows:        docInt(curCfg.Flipbook.Rows),
						FPS:         curCfg.Flipbook.FPS,
						Offset:      curCfg.Flipbook.Offset,
						Loop:        curCfg.Flipbook.Loop,
						RandomStart: curCfg.Flipbook.RandomStart,
						FrameNames:  append([]string(nil), curCfg.Flipbook.FrameNames...),
					}
				}
				fv.Set(reflect.ValueOf(fb))
			case reflect.TypeOf((*turbulence2DDoc)(nil)), reflect.TypeOf((*collisionDoc)(nil)), reflect.TypeOf((*vec2Doc)(nil)):
				fv.Set(reflect.New(fv.Type().Elem()))
			}
		}
		if i == len(parts)-1 {
			return setDocPlaceholderLeaf(fv, b)
		}
		curDoc = fv
	}
	return fmt.Errorf("particles: %q names no field", b.Field)
}

func placeholderDocBinding3D(doc *config3DDoc, cfg *Emitter3DConfig, b EffectBinding) error {
	parts, err := parseFieldPath(b.Field)
	if err != nil {
		return err
	}
	curDoc := reflect.ValueOf(doc)
	for i, part := range parts {
		if curDoc.Kind() == reflect.Pointer {
			if curDoc.IsNil() {
				return fmt.Errorf("particles: %q reaches a nil %s", b.Field, curDoc.Type().Elem())
			}
			curDoc = curDoc.Elem()
		}
		if curDoc.Kind() != reflect.Struct {
			return fmt.Errorf("particles: %q reaches %s, not a struct", b.Field, curDoc.Kind())
		}
		fv, ok := structField(curDoc, part.name)
		if !ok {
			return fmt.Errorf("particles: %q names no field %q", b.Field, part.name)
		}
		if part.hasIndex {
			if fv.Kind() != reflect.Slice || part.index < 0 || part.index >= fv.Len() {
				return fmt.Errorf("particles: %q names no item %d of %q", b.Field, part.index, part.name)
			}
			fv = fv.Index(part.index)
		} else if i < len(parts)-1 && fv.Kind() == reflect.Pointer && fv.IsNil() {
			switch fv.Type() {
			case reflect.TypeOf((*quatDoc)(nil)):
				qd := &quatDoc{}
				if cfg != nil {
					q := cfg.Rotation
					if parts[0].name == "shape" {
						q = cfg.Shape.Rotation
					}
					if q == math3d.QuatIdentity() {
						qd.W = 1
					}
				}
				fv.Set(reflect.ValueOf(qd))
			case reflect.TypeOf((*vec3Doc)(nil)), reflect.TypeOf((*turbulence3DDoc)(nil)), reflect.TypeOf((*flipbook3DDoc)(nil)):
				fv.Set(reflect.New(fv.Type().Elem()))
			}
		}
		if i == len(parts)-1 {
			return setDocPlaceholderLeaf(fv, b)
		}
		curDoc = fv
	}
	return fmt.Errorf("particles: %q names no field", b.Field)
}

func setDocPlaceholderLeaf(fv reflect.Value, b EffectBinding) error {
	switch b.Kind {
	case EffectParamFloat:
		if fv.Type() == reflect.TypeOf(docDuration(0)) {
			if fv.Int() == 0 {
				fv.SetInt(int64(time.Second))
			}
			return nil
		}
		if fv.Kind() == reflect.Pointer && fv.Type().Elem().Kind() == reflect.Float32 {
			if fv.IsNil() {
				one := float32(1)
				fv.Set(reflect.ValueOf(&one))
			} else if fv.Elem().Float() == 0 {
				fv.Elem().SetFloat(1)
			}
			return nil
		}
		if fv.Kind() != reflect.Float32 && fv.Kind() != reflect.Float64 {
			return fmt.Errorf("particles: %q does not hold a float", b.Field)
		}
		if fv.Float() == 0 {
			fv.SetFloat(1)
		}
		return nil
	case EffectParamVec2:
		if fv.Kind() == reflect.Pointer && fv.Type().Elem() == reflect.TypeOf(vec2Doc{}) {
			if fv.IsNil() {
				fv.Set(reflect.ValueOf(&vec2Doc{X: 1, Y: 1}))
			} else {
				v := fv.Elem()
				if v.FieldByName("X").Float() == 0 && v.FieldByName("Y").Float() == 0 {
					v.FieldByName("X").SetFloat(1)
					v.FieldByName("Y").SetFloat(1)
				}
			}
			return nil
		}
		return fmt.Errorf("particles: %q does not hold a vec2", b.Field)
	case EffectParamInt:
		if fv.Kind() != reflect.Int && fv.Kind() != reflect.Int64 {
			return fmt.Errorf("particles: %q does not hold an int", b.Field)
		}
		if fv.Int() == 0 {
			fv.SetInt(1)
		}
		return nil
	default:
		if fv.Kind() == reflect.Pointer && fv.Type().Elem() == reflect.TypeOf(docColor(0)) {
			if fv.IsNil() {
				c := docColor(0xffffffff)
				fv.Set(reflect.ValueOf(&c))
			} else if fv.Elem().Uint() == 0 {
				fv.Elem().SetUint(0xffffffff)
			}
			return nil
		}
		if fv.Type() == reflect.TypeOf(docColor(0)) {
			if fv.Uint() == 0 {
				fv.SetUint(0xffffffff)
			}
			return nil
		}
		return fmt.Errorf("particles: %q does not hold a color", b.Field)
	}
}

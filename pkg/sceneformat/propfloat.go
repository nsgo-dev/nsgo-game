package sceneformat

import (
	"math"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// floatKinds returns doc for encoding with every whole-number float in its custom properties (ObjectDoc.Properties and ObjectOverride.Properties, nested lists and maps included) marked to be written with a decimal point. The YAML encoder writes float64(2) as "2", which reads back as an int, and unlike a component's fields or a connection's args, which their registered kinds turn back into floats, a property has no schema to restore its kind from. doc is not changed: when nothing needs rewriting, doc is returned unchanged.
func floatKinds(doc *SceneDoc) *SceneDoc {
	ovs, ovsChanged := floatOverridesCOW(doc.Overrides)
	paramVals, paramValsChanged := floatMapCOW(doc.ParameterValues)
	var params []SceneParameter
	paramsChanged := false
	for i := range doc.Parameters {
		if v, ch := floatValueCOW(doc.Parameters[i].Default); ch {
			if params == nil {
				params = make([]SceneParameter, len(doc.Parameters))
				copy(params, doc.Parameters)
				paramsChanged = true
			}
			params[i].Default = v
		}
	}
	layers, layersChanged := floatLayersCOW(doc.Layers)
	if !ovsChanged && !paramValsChanged && !paramsChanged && !layersChanged {
		return doc
	}
	out := *doc
	out.Overrides = ovs
	out.ParameterValues = paramVals
	if paramsChanged {
		out.Parameters = params
	}
	out.Layers = layers
	return &out
}

func floatLayersCOW(layers []LayerDoc) ([]LayerDoc, bool) {
	if layers == nil {
		return nil, false
	}
	var out []LayerDoc
	for i := range layers {
		objs, ch := floatObjectsCOW(layers[i].Objects)
		if ch {
			if out == nil {
				out = make([]LayerDoc, len(layers))
				copy(out, layers)
			}
			out[i].Objects = objs
		}
	}
	if out == nil {
		return layers, false
	}
	return out, true
}

func floatObjectsCOW(objs []ObjectDoc) ([]ObjectDoc, bool) {
	if objs == nil {
		return nil, false
	}
	var out []ObjectDoc
	for i := range objs {
		o := &objs[i]
		var scriptProps map[string]any
		scriptChanged := false
		if o.Script != nil && len(o.Script.Props) > 0 {
			scriptProps, scriptChanged = floatMapCOW(o.Script.Props)
		}
		comps, compsChanged := floatScriptComponentCOW(o.Components)
		props, propsChanged := floatMapCOW(o.Properties)
		params, paramsChanged := floatMapCOW(o.Parameters)
		ovs, ovsChanged := floatOverridesCOW(o.Overrides)
		children, childrenChanged := floatObjectsCOW(o.Children)
		if scriptChanged || compsChanged || propsChanged || paramsChanged || ovsChanged || childrenChanged {
			if out == nil {
				out = make([]ObjectDoc, len(objs))
				copy(out, objs)
			}
			cp := *o
			if scriptChanged {
				sc := *o.Script
				sc.Props = scriptProps
				cp.Script = &sc
			}
			cp.Components = comps
			cp.Properties = props
			cp.Parameters = params
			cp.Overrides = ovs
			cp.Children = children
			out[i] = cp
		}
	}
	if out == nil {
		return objs, false
	}
	return out, true
}

func floatOverridesCOW(m map[string]ObjectOverride) (map[string]ObjectOverride, bool) {
	if len(m) == 0 {
		return m, false
	}
	var out map[string]ObjectOverride
	for k, ov := range m {
		var scriptProps map[string]any
		scriptChanged := false
		if ov.Script != nil && len(ov.Script.Props) > 0 {
			scriptProps, scriptChanged = floatMapCOW(ov.Script.Props)
		}
		comps, compsChanged := floatScriptComponentCOW(ov.Components)
		props, propsChanged := floatMapCOW(ov.Properties)
		params, paramsChanged := floatMapCOW(ov.Parameters)
		if scriptChanged || compsChanged || propsChanged || paramsChanged {
			if out == nil {
				out = make(map[string]ObjectOverride, len(m))
				for ek, ev := range m {
					out[ek] = ev
				}
			}
			if scriptChanged {
				sc := *ov.Script
				sc.Props = scriptProps
				ov.Script = &sc
			}
			ov.Components = comps
			ov.Properties = props
			ov.Parameters = params
			out[k] = ov
		}
	}
	if out == nil {
		return m, false
	}
	return out, true
}

func floatScriptComponentCOW(comps map[string]any) (map[string]any, bool) {
	if len(comps) == 0 {
		return comps, false
	}
	raw, ok := comps[ScriptComponentName]
	if !ok {
		return comps, false
	}
	cm, ok := raw.(map[string]any)
	if !ok {
		return comps, false
	}
	propsRaw, ok := cm["props"]
	if !ok {
		return comps, false
	}
	propsMap, ok := propsRaw.(map[string]any)
	if !ok || len(propsMap) == 0 {
		return comps, false
	}
	newProps, changed := floatMapCOW(propsMap)
	if !changed {
		return comps, false
	}
	outComps := make(map[string]any, len(comps))
	for k, v := range comps {
		outComps[k] = v
	}
	outScript := make(map[string]any, len(cm))
	for k, v := range cm {
		outScript[k] = v
	}
	outScript["props"] = newProps
	outComps[ScriptComponentName] = outScript
	return outComps, true
}

func floatMap(m map[string]any) map[string]any {
	out, _ := floatMapCOW(m)
	return out
}

func floatValue(v any) any {
	out, _ := floatValueCOW(v)
	return out
}

func floatMapCOW(m map[string]any) (map[string]any, bool) {
	if len(m) == 0 {
		return m, false
	}
	var out map[string]any
	for k, v := range m {
		nv, ch := floatValueCOW(v)
		if ch {
			if out == nil {
				out = make(map[string]any, len(m))
				for ek, ev := range m {
					out[ek] = ev
				}
			}
			out[k] = nv
		}
	}
	if out == nil {
		return m, false
	}
	return out, true
}

// floatValueCOW returns v with each whole-number float in it, at any depth of the maps and lists YAML decodes into, replaced by a wholeFloat, along with whether any value changed.
func floatValueCOW(v any) (any, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return v, false
		}
		if x == 0 {
			return wholeFloat("0.0"), true
		}
		if x >= -999999 && x <= 999999 {
			var buf [24]byte
			b := strconv.AppendInt(buf[:0], int64(x), 10)
			b = append(b, '.', '0')
			return wholeFloat(b), true
		}
		if s := strconv.FormatFloat(x, 'g', -1, 64); isWholeNumber(s) {
			return wholeFloat(s + ".0"), true
		}
		return v, false
	case float32:
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return v, false
		}
		if x == 0 {
			return wholeFloat("0.0"), true
		}
		if f >= -999999 && f <= 999999 {
			var buf [24]byte
			b := strconv.AppendInt(buf[:0], int64(f), 10)
			b = append(b, '.', '0')
			return wholeFloat(b), true
		}
		if s := strconv.FormatFloat(f, 'g', -1, 32); isWholeNumber(s) {
			return wholeFloat(s + ".0"), true
		}
		return v, false
	case map[string]any:
		return floatMapCOW(x)
	case map[any]any:
		if len(x) == 0 {
			return v, false
		}
		var out map[any]any
		for k, e := range x {
			ne, ch := floatValueCOW(e)
			if ch {
				if out == nil {
					out = make(map[any]any, len(x))
					for ek, ev := range x {
						out[ek] = ev
					}
				}
				out[k] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		if len(x) == 0 {
			return v, false
		}
		var out []any
		for i, e := range x {
			ne, ch := floatValueCOW(e)
			if ch {
				if out == nil {
					out = make([]any, len(x))
					copy(out, x)
				}
				out[i] = ne
			}
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []float64:
		if len(x) == 0 {
			return v, false
		}
		changed := false
		for _, e := range x {
			if !math.IsNaN(e) && !math.IsInf(e, 0) && math.Trunc(e) == e {
				if e == 0 {
					e = 0
				}
				if isWholeNumber(strconv.FormatFloat(e, 'g', -1, 64)) {
					changed = true
					break
				}
			}
		}
		if !changed {
			return v, false
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i], _ = floatValueCOW(e)
		}
		return out, true
	case []float32:
		if len(x) == 0 {
			return v, false
		}
		changed := false
		for _, e := range x {
			f := float64(e)
			if !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f {
				if e == 0 {
					e = 0
				}
				if isWholeNumber(strconv.FormatFloat(float64(e), 'g', -1, 32)) {
					changed = true
					break
				}
			}
		}
		if !changed {
			return v, false
		}
		out := make([]any, len(x))
		for i, e := range x {
			out[i], _ = floatValueCOW(e)
		}
		return out, true
	}
	return v, false
}

// isWholeNumber reports whether s, a float formatted by strconv, reads back as a YAML int: digits with an optional sign, and no point or exponent.
func isWholeNumber(s string) bool {
	if len(s) == 0 {
		return false
	}
	i := 0
	if s[0] == '-' {
		if len(s) == 1 {
			return false
		}
		i = 1
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// wholeFloat is a whole-number float formatted with ".0" already appended so that it reads back as a float.
type wholeFloat string

// MarshalYAML writes the number as a plain !!float scalar, such as 2.0.
func (f wholeFloat) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: string(f)}, nil
}

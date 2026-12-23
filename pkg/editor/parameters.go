package editor

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// ParameterBindingFor returns a copy of the declared SceneParameter in Editor.Doc
// that binds the specified local object field, or (nil, false) when unbound.
func (e *Editor) ParameterBindingFor(objectID, component, property, field string) (*sceneformat.SceneParameter, bool) {
	if e == nil || e.Doc == nil || objectID == "" || field == "" {
		return nil, false
	}
	for i := range e.Doc.Parameters {
		p := &e.Doc.Parameters[i]
		for _, b := range p.Bind {
			if b.Object == objectID && b.Component == component && b.Property == property && b.Field == field {
				cp := *p
				cp.Default = cloneAny(p.Default)
				cp.Bind = slices.Clone(p.Bind)
				return &cp, true
			}
		}
	}
	return nil, false
}

// SourceSceneParameters loads and resolves scenePath through Editor.Resolver and returns
// a copy of its declared typed parameters (including unshadowed inherited parameters).
func (e *Editor) SourceSceneParameters(scenePath string) ([]sceneformat.SceneParameter, error) {
	if e == nil || scenePath == "" {
		return nil, nil
	}
	src, err := e.resolveSourceScene(scenePath)
	if err != nil {
		return nil, err
	}
	if len(src.Parameters) == 0 {
		return nil, nil
	}
	out := make([]sceneformat.SceneParameter, len(src.Parameters))
	for i, p := range src.Parameters {
		p.Default = cloneAny(p.Default)
		p.Bind = slices.Clone(p.Bind)
		out[i] = p
	}
	return out, nil
}

// InstanceParameters returns the reused scene's declared parameters and the instance's
// currently set parameter values for a local scene-instancing object in Editor.Doc.
func (e *Editor) InstanceParameters(objectID string) ([]sceneformat.SceneParameter, map[string]any, error) {
	if e == nil || e.Doc == nil {
		return nil, nil, errors.New("editor: nil scene document")
	}
	obj, _, _ := e.FindObject(objectID)
	if obj == nil {
		return nil, nil, fmt.Errorf("editor: object %q not found", objectID)
	}
	if obj.Scene == "" {
		return nil, nil, fmt.Errorf("editor: object %q does not instance a scene", objectID)
	}
	declared, err := e.SourceSceneParameters(obj.Scene)
	if err != nil {
		return nil, nil, err
	}
	return declared, cloneMap(obj.Parameters), nil
}

// CanPromoteField reports whether binding targets an eligible field on a local object in
// Editor.Doc and returns the inferred ParameterType and current value.
func (e *Editor) CanPromoteField(binding sceneformat.ParameterBinding) (sceneformat.ParameterType, any, bool) {
	if e == nil || e.Doc == nil || strings.TrimSpace(binding.Object) == "" || strings.TrimSpace(binding.Field) == "" {
		return "", nil, false
	}
	if binding.Component != "" && binding.Property != "" {
		return "", nil, false
	}
	obj, _, _ := e.FindObject(binding.Object)
	if obj == nil {
		return "", nil, false
	}
	if _, already := e.ParameterBindingFor(binding.Object, binding.Component, binding.Property, binding.Field); already {
		return "", nil, false
	}

	switch {
	case binding.Component != "":
		rawComp, hasComp := obj.Components[binding.Component]
		if !hasComp {
			return "", nil, false
		}
		cm, ok := rawComp.(map[string]any)
		if !ok {
			return "", nil, false
		}
		if ct, registered := e.lookupComponentType(binding.Component); registered {
			var found *sceneformat.Field
			for i := range ct.Fields {
				if ct.Fields[i].Name == binding.Field {
					found = &ct.Fields[i]
					break
				}
			}
			if found == nil {
				return "", nil, false
			}
			val, hasVal := cm[binding.Field]
			if !hasVal {
				val = found.Default
			}
			pt, coerced, ok := inferRegisteredFieldParam(found.Kind, val)
			if !ok {
				return "", nil, false
			}
			return pt, coerced, true
		}
		val, hasVal := cm[binding.Field]
		if !hasVal {
			return "", nil, false
		}
		return inferRuntimeParam(val)

	case binding.Property != "":
		rawProp, hasProp := obj.Properties[binding.Property]
		if !hasProp {
			return "", nil, false
		}
		val := rawProp
		if binding.Field != binding.Property && binding.Field != "value" {
			pm, ok := rawProp.(map[string]any)
			if !ok {
				return "", nil, false
			}
			v, exists := pm[binding.Field]
			if !exists {
				return "", nil, false
			}
			val = v
		}
		return inferRuntimeParam(val)

	default:
		return inferObjectFieldParam(obj, binding.Field)
	}
}

func inferRegisteredFieldParam(kind sceneformat.FieldKind, val any) (sceneformat.ParameterType, any, bool) {
	switch kind {
	case sceneformat.FieldFloat:
		if val == nil {
			return sceneformat.ParameterFloat, float64(0), true
		}
		if f, ok := anyToFloat64(val); ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return sceneformat.ParameterFloat, f, true
		}
	case sceneformat.FieldInt:
		if val == nil {
			return sceneformat.ParameterInt, 0, true
		}
		if f, ok := anyToFloat64(val); ok && math.Trunc(f) == f {
			return sceneformat.ParameterInt, int(f), true
		}
	case sceneformat.FieldBool:
		if val == nil {
			return sceneformat.ParameterBool, false, true
		}
		if b, ok := val.(bool); ok {
			return sceneformat.ParameterBool, b, true
		}
	case sceneformat.FieldString:
		if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
			if strings.HasPrefix(strings.TrimSpace(s), "#") {
				if _, err := csscolor.Parse(s); err == nil {
					return sceneformat.ParameterColor, s, true
				}
			}
			return sceneformat.ParameterString, s, true
		}
	}
	return "", nil, false
}

func inferRuntimeParam(val any) (sceneformat.ParameterType, any, bool) {
	switch v := val.(type) {
	case float64:
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			return sceneformat.ParameterFloat, v, true
		}
	case float32:
		f := float64(v)
		if !math.IsNaN(f) && !math.IsInf(f, 0) {
			return sceneformat.ParameterFloat, f, true
		}
	case int:
		return sceneformat.ParameterInt, v, true
	case int32:
		return sceneformat.ParameterInt, int(v), true
	case int64:
		return sceneformat.ParameterInt, int(v), true
	case bool:
		return sceneformat.ParameterBool, v, true
	case string:
		if strings.TrimSpace(v) != "" {
			if strings.HasPrefix(strings.TrimSpace(v), "#") {
				if _, err := csscolor.Parse(v); err == nil {
					return sceneformat.ParameterColor, v, true
				}
			}
			return sceneformat.ParameterString, v, true
		}
	case []any:
		if len(v) == 2 || len(v) == 3 {
			nums := make([]any, len(v))
			for i, item := range v {
				f, ok := anyToFloat64(item)
				if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
					return "", nil, false
				}
				nums[i] = f
			}
			if len(v) == 2 {
				return sceneformat.ParameterVec2, nums, true
			}
			return sceneformat.ParameterVec3, nums, true
		}
	}
	return "", nil, false
}

func inferObjectFieldParam(obj *sceneformat.ObjectDoc, field string) (sceneformat.ParameterType, any, bool) {
	switch field {
	case "name":
		if strings.TrimSpace(obj.Name) != "" {
			return sceneformat.ParameterString, obj.Name, true
		}
	case "x":
		return sceneformat.ParameterFloat, float64(obj.X), true
	case "y":
		return sceneformat.ParameterFloat, float64(obj.Y), true
	case "posZ":
		return sceneformat.ParameterFloat, float64(obj.PosZ), true
	case "originX":
		return sceneformat.ParameterFloat, float64(obj.OriginX), true
	case "originY":
		return sceneformat.ParameterFloat, float64(obj.OriginY), true
	case "rotation":
		return sceneformat.ParameterFloat, float64(obj.Rotation), true
	case "rotX":
		return sceneformat.ParameterFloat, float64(obj.RotX), true
	case "rotY":
		return sceneformat.ParameterFloat, float64(obj.RotY), true
	case "rotZ":
		return sceneformat.ParameterFloat, float64(obj.RotZ), true
	case "scaleX":
		return sceneformat.ParameterFloat, float64(obj.EffectiveScaleX()), true
	case "scaleY":
		return sceneformat.ParameterFloat, float64(obj.EffectiveScaleY()), true
	case "scaleZ":
		return sceneformat.ParameterFloat, float64(obj.EffectiveScaleZ()), true
	case "depth":
		return sceneformat.ParameterFloat, float64(obj.Depth), true
	case "alpha":
		return sceneformat.ParameterFloat, float64(obj.EffectiveAlpha()), true
	case "z":
		return sceneformat.ParameterInt, obj.Z, true
	case "flipX":
		return sceneformat.ParameterBool, obj.FlipX, true
	case "flipY":
		return sceneformat.ParameterBool, obj.FlipY, true
	case "mesh":
		if obj.Mesh != "" {
			return sceneformat.ParameterString, obj.Mesh, true
		}
	case "model":
		if obj.Model != "" {
			return sceneformat.ParameterAsset, obj.Model, true
		}
	case "modelNode":
		if obj.ModelNode != "" {
			return sceneformat.ParameterString, obj.ModelNode, true
		}
	case "modelMesh":
		if obj.ModelMesh != "" {
			return sceneformat.ParameterString, obj.ModelMesh, true
		}
	case "gridMap":
		if obj.GridMap != "" {
			return sceneformat.ParameterAsset, obj.GridMap, true
		}
	case "terrain":
		if obj.Terrain != "" {
			return sceneformat.ParameterAsset, obj.Terrain, true
		}
	case "material":
		if obj.Material != "" {
			return sceneformat.ParameterAsset, obj.Material, true
		}
	case "sprite.atlas":
		if obj.Sprite != nil && obj.Sprite.Atlas != "" {
			return sceneformat.ParameterString, obj.Sprite.Atlas, true
		}
	case "sprite.frame":
		if obj.Sprite != nil && obj.Sprite.Frame != "" {
			return sceneformat.ParameterString, obj.Sprite.Frame, true
		}
	case "particles.file":
		if obj.Particles != nil && obj.Particles.File != "" {
			return sceneformat.ParameterAsset, obj.Particles.File, true
		}
	case "particles.atlas":
		if obj.Particles != nil && obj.Particles.Atlas != "" {
			return sceneformat.ParameterAsset, obj.Particles.Atlas, true
		}
	case "light.color":
		if obj.Light != nil {
			if obj.Light.Color != "" {
				if _, err := csscolor.ParseLinearRGB(obj.Light.Color); err == nil {
					return sceneformat.ParameterColor, obj.Light.Color, true
				}
			} else if obj.Light.ColorLinear != nil {
				c := obj.Light.ColorLinear
				s := fmt.Sprintf("color(srgb-linear %s %s %s)",
					strconv.FormatFloat(float64(c[0]), 'g', -1, 32),
					strconv.FormatFloat(float64(c[1]), 'g', -1, 32),
					strconv.FormatFloat(float64(c[2]), 'g', -1, 32))
				return sceneformat.ParameterColor, s, true
			}
		}
	case "light.intensity":
		if obj.Light != nil {
			return sceneformat.ParameterFloat, float64(obj.Light.EffectiveIntensity()), true
		}
	case "light.range":
		if obj.Light != nil {
			return sceneformat.ParameterFloat, float64(obj.Light.Range), true
		}
	case "sound.sound":
		if obj.Sound != nil && obj.Sound.Sound != "" {
			return sceneformat.ParameterAsset, obj.Sound.Sound, true
		}
	case "sound.autoplay":
		if obj.Sound != nil {
			return sceneformat.ParameterBool, obj.Sound.Autoplay, true
		}
	case "sound.loop":
		if obj.Sound != nil {
			return sceneformat.ParameterBool, obj.Sound.Loop, true
		}
	case "label3d.text":
		if obj.Label3D != nil && strings.TrimSpace(obj.Label3D.Text) != "" {
			return sceneformat.ParameterString, obj.Label3D.Text, true
		}
	case "label3d.outline":
		if obj.Label3D != nil && obj.Label3D.Outline != "" {
			if _, err := csscolor.Parse(obj.Label3D.Outline); err == nil {
				return sceneformat.ParameterColor, obj.Label3D.Outline, true
			}
		}
	case "label3d.size":
		if obj.Label3D != nil {
			return sceneformat.ParameterFloat, float64(obj.Label3D.Size), true
		}
	case "decal.texture":
		if obj.Decal != nil && obj.Decal.Texture != "" {
			return sceneformat.ParameterAsset, obj.Decal.Texture, true
		}
	case "sprite3d.texture":
		if obj.Sprite3D != nil && obj.Sprite3D.Texture != "" {
			return sceneformat.ParameterAsset, obj.Sprite3D.Texture, true
		}
	case "particles3d.file":
		if obj.Particles3D != nil && obj.Particles3D.File != "" {
			return sceneformat.ParameterAsset, obj.Particles3D.File, true
		}
	}
	return "", nil, false
}

// PromoteFieldToParameter declares a typed scene parameter on Editor.Doc with the field's
// current value as its default and binds binding to it in one undoable command, leaving the
// resolved scene unchanged. One Undo removes both the parameter declaration and the binding.
// If name is empty, a unique name is derived from binding.Field.
func (e *Editor) PromoteFieldToParameter(binding sceneformat.ParameterBinding, name, description string) (string, error) {
	if e == nil || e.Doc == nil {
		return "", errors.New("editor: nil scene document")
	}
	if e.playing {
		return "", ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return "", ErrHistoryPreview
	}
	if strings.TrimSpace(binding.Object) == "" {
		return "", errors.New("editor: promote parameter needs an object id")
	}
	if binding.Property != "" && binding.Field == "" {
		binding.Field = binding.Property
	}
	if strings.TrimSpace(binding.Field) == "" {
		return "", errors.New("editor: promote parameter needs a field name")
	}
	obj, _, _ := e.FindObject(binding.Object)
	if obj == nil {
		return "", fmt.Errorf("editor: object %q is not defined in the open scene", binding.Object)
	}
	if err := e.checkAgentTouchLock(binding.Object); err != nil {
		return "", err
	}
	if err := e.checkObjectNotPausedByPlan(binding.Object); err != nil {
		return "", err
	}
	if existing, bound := e.ParameterBindingFor(binding.Object, binding.Component, binding.Property, binding.Field); bound {
		return "", fmt.Errorf("editor: field is already bound to parameter %q", existing.Name)
	}
	paramType, currentVal, ok := e.CanPromoteField(binding)
	if !ok {
		return "", fmt.Errorf("editor: field %q on %q cannot be promoted to a parameter", binding.Field, binding.Object)
	}

	paramName := strings.TrimSpace(name)
	if paramName == "" {
		paramName = uniqueParameterName(e.Doc.Parameters, binding)
	} else {
		for _, p := range e.Doc.Parameters {
			if p.Name == paramName {
				return "", fmt.Errorf("editor: duplicate parameter name %q", paramName)
			}
		}
	}

	param := sceneformat.SceneParameter{
		Name:        paramName,
		Type:        paramType,
		Default:     cloneAny(currentVal),
		Description: strings.TrimSpace(description),
		Bind:        []sceneformat.ParameterBinding{binding},
	}

	// Materialize an omitted component field on unregistered/custom components so standalone sceneformat.Validate passes.
	materializeComp := false
	if binding.Component != "" {
		if cm, ok := obj.Components[binding.Component].(map[string]any); ok {
			if _, exists := cm[binding.Field]; !exists {
				materializeComp = true
			}
		}
	}

	candidate := e.Doc.Clone()
	candidate.Parameters = append(candidate.Parameters, param)
	if materializeComp {
		if loc := locateObject(candidate, binding.Object); loc.obj != nil {
			if cm, ok := loc.obj.Components[binding.Component].(map[string]any); ok {
				cm[binding.Field] = cloneAny(currentVal)
			}
		}
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return "", err
	}

	e.History.Execute(&promoteParameterCmd{
		ed:              e,
		param:           param,
		wasNilParams:    e.Doc.Parameters == nil,
		materializeComp: materializeComp,
		binding:         binding,
		materializedVal: cloneAny(currentVal),
	})
	return paramName, nil
}

func uniqueParameterName(existing []sceneformat.SceneParameter, binding sceneformat.ParameterBinding) string {
	used := make(map[string]bool, len(existing))
	for _, p := range existing {
		used[p.Name] = true
	}
	base := strings.ReplaceAll(binding.Field, ".", "_")
	if !used[base] {
		return base
	}
	prefixed := binding.Object + "_" + base
	if !used[prefixed] {
		return prefixed
	}
	for n := 2; ; n++ {
		cand := base + "_" + strconv.Itoa(n)
		if !used[cand] {
			return cand
		}
	}
}

type promoteParameterCmd struct {
	ed              *Editor
	param           sceneformat.SceneParameter
	wasNilParams    bool
	materializeComp bool
	binding         sceneformat.ParameterBinding
	materializedVal any
}

func (c *promoteParameterCmd) Label() string {
	return "Promote " + c.param.Name + " to parameter"
}

func (c *promoteParameterCmd) Do() {
	if c.ed.Doc == nil {
		return
	}
	p := c.param
	p.Default = cloneAny(p.Default)
	p.Bind = slices.Clone(p.Bind)
	c.ed.Doc.Parameters = append(c.ed.Doc.Parameters, p)
	if c.materializeComp {
		if loc := locateObject(c.ed.Doc, c.binding.Object); loc.obj != nil {
			if cm, ok := loc.obj.Components[c.binding.Component].(map[string]any); ok {
				cm[c.binding.Field] = cloneAny(c.materializedVal)
			}
		}
	}
	c.ed.Status = c.Label()
}

func (c *promoteParameterCmd) Undo() {
	if c.ed.Doc == nil {
		return
	}
	idx := slices.IndexFunc(c.ed.Doc.Parameters, func(p sceneformat.SceneParameter) bool {
		return p.Name == c.param.Name
	})
	if idx >= 0 {
		c.ed.Doc.Parameters = slices.Delete(c.ed.Doc.Parameters, idx, idx+1)
	}
	if len(c.ed.Doc.Parameters) == 0 && c.wasNilParams {
		c.ed.Doc.Parameters = nil
	}
	if c.materializeComp {
		if loc := locateObject(c.ed.Doc, c.binding.Object); loc.obj != nil {
			if cm, ok := loc.obj.Components[c.binding.Component].(map[string]any); ok {
				delete(cm, c.binding.Field)
			}
		}
	}
}

// SetSceneParameterDefault changes the default of declared parameter name on Editor.Doc and
// updates every bound field on local objects to match in one undoable command.
func (e *Editor) SetSceneParameterDefault(name string, value any) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	idx := slices.IndexFunc(e.Doc.Parameters, func(p sceneformat.SceneParameter) bool {
		return p.Name == name
	})
	if idx < 0 {
		return fmt.Errorf("editor: scene has no parameter %q", name)
	}
	p := e.Doc.Parameters[idx]
	if err := sceneformat.CheckParameterValue(p, value); err != nil {
		return fmt.Errorf("editor: parameter %q: %w", name, err)
	}
	coerced := coerceEditorParamValue(p.Type, value)
	if reflect.DeepEqual(p.Default, coerced) {
		return nil
	}

	candidate := e.Doc.Clone()
	candidate.Parameters[idx].Default = cloneAny(coerced)
	for _, b := range p.Bind {
		if loc := locateObject(candidate, b.Object); loc.obj != nil {
			if err := applyEditorParamToObject(loc.obj, p.Type, b, coerced); err != nil {
				return err
			}
		}
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}

	e.History.Execute(&sceneDocSwapCmd{
		ed:    e,
		label: "Set parameter " + name,
		old:   e.Doc.Clone(),
		next:  candidate,
	})
	return nil
}

// SetInstanceParameter sets parameter name on scene-instancing object objectID (or on
// Editor.Doc.ParameterValues when objectID is empty for an inheriting scene) as one undoable
// command. Passing value == nil clears the override so the parameter falls back to its default.
func (e *Editor) SetInstanceParameter(objectID, name string, value any) error {
	if e == nil || e.Doc == nil {
		return errors.New("editor: nil scene document")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("editor: parameter name must not be empty")
	}

	if objectID == "" {
		if e.Doc.Inherits == "" {
			return errors.New("editor: scene does not inherit a base scene")
		}
		declared, err := e.SourceSceneParameters(e.Doc.Inherits)
		if err != nil {
			return err
		}
		param, ok := findSceneParam(declared, name)
		if !ok {
			return fmt.Errorf("editor: base scene %q has no parameter %q", e.Doc.Inherits, name)
		}
		var coerced any
		if value != nil {
			if err := sceneformat.CheckParameterValue(param, value); err != nil {
				return fmt.Errorf("editor: parameter %q: %w", name, err)
			}
			coerced = coerceEditorParamValue(param.Type, value)
		}
		oldVal, hadOld := e.Doc.ParameterValues[name]
		if value == nil && !hadOld {
			return nil
		}
		if value != nil && hadOld && reflect.DeepEqual(oldVal, coerced) {
			return nil
		}
		candidate := e.Doc.Clone()
		if candidate.Version < 2 {
			candidate.Version = 2
		}
		if value == nil {
			delete(candidate.ParameterValues, name)
			if len(candidate.ParameterValues) == 0 {
				candidate.ParameterValues = nil
			}
		} else {
			if candidate.ParameterValues == nil {
				candidate.ParameterValues = make(map[string]any)
			}
			candidate.ParameterValues[name] = cloneAny(coerced)
		}
		if _, err := e.checkCandidateScene(candidate); err != nil {
			return err
		}
		e.History.Execute(&sceneDocSwapCmd{
			ed:    e,
			label: "Set base parameter " + name,
			old:   e.Doc.Clone(),
			next:  candidate,
		})
		return nil
	}

	if err := e.checkAgentTouchLock(objectID); err != nil {
		return err
	}
	if err := e.checkObjectNotPausedByPlan(objectID); err != nil {
		return err
	}
	obj, _, _ := e.FindObject(objectID)
	if obj == nil {
		return fmt.Errorf("editor: object %q not found", objectID)
	}
	if obj.Scene == "" {
		return fmt.Errorf("editor: object %q does not instance a scene", objectID)
	}
	declared, err := e.SourceSceneParameters(obj.Scene)
	if err != nil {
		return err
	}
	param, ok := findSceneParam(declared, name)
	if !ok {
		return fmt.Errorf("editor: scene %q has no parameter %q", obj.Scene, name)
	}
	var coerced any
	if value != nil {
		if err := sceneformat.CheckParameterValue(param, value); err != nil {
			return fmt.Errorf("editor: parameter %q: %w", name, err)
		}
		coerced = coerceEditorParamValue(param.Type, value)
	}
	oldVal, hadOld := obj.Parameters[name]
	if value == nil && !hadOld {
		return nil
	}
	if value != nil && hadOld && reflect.DeepEqual(oldVal, coerced) {
		return nil
	}
	candidate := e.Doc.Clone()
	if candidate.Version < 2 {
		candidate.Version = 2
	}
	loc := locateObject(candidate, objectID)
	if value == nil {
		delete(loc.obj.Parameters, name)
		if len(loc.obj.Parameters) == 0 {
			loc.obj.Parameters = nil
		}
	} else {
		if loc.obj.Parameters == nil {
			loc.obj.Parameters = make(map[string]any)
		}
		loc.obj.Parameters[name] = cloneAny(coerced)
	}
	if _, err := e.checkCandidateScene(candidate); err != nil {
		return err
	}
	e.History.Execute(&sceneDocSwapCmd{
		ed:    e,
		label: "Set parameter " + objectID + "." + name,
		old:   e.Doc.Clone(),
		next:  candidate,
	})
	return nil
}

func findSceneParam(params []sceneformat.SceneParameter, name string) (sceneformat.SceneParameter, bool) {
	for _, p := range params {
		if p.Name == name {
			return p, true
		}
	}
	return sceneformat.SceneParameter{}, false
}

func coerceEditorParamValue(t sceneformat.ParameterType, value any) any {
	switch t {
	case sceneformat.ParameterFloat:
		if f, ok := anyToFloat64(value); ok {
			return f
		}
	case sceneformat.ParameterInt:
		if f, ok := anyToFloat64(value); ok {
			return int(math.Round(f))
		}
	case sceneformat.ParameterBool:
		if b, ok := value.(bool); ok {
			return b
		}
	case sceneformat.ParameterString, sceneformat.ParameterColor, sceneformat.ParameterAsset:
		if s, ok := value.(string); ok {
			return s
		}
	case sceneformat.ParameterVec2, sceneformat.ParameterVec3:
		switch vec := value.(type) {
		case []any:
			out := make([]any, len(vec))
			for i, elem := range vec {
				if f, ok := anyToFloat64(elem); ok {
					out[i] = f
				}
			}
			return out
		case []float64:
			out := make([]any, len(vec))
			for i, f := range vec {
				out[i] = f
			}
			return out
		case []float32:
			out := make([]any, len(vec))
			for i, f := range vec {
				out[i] = float64(f)
			}
			return out
		case [2]float64:
			return []any{vec[0], vec[1]}
		case [3]float64:
			return []any{vec[0], vec[1], vec[2]}
		case [2]float32:
			return []any{float64(vec[0]), float64(vec[1])}
		case [3]float32:
			return []any{float64(vec[0]), float64(vec[1]), float64(vec[2])}
		}
	}
	return cloneAny(value)
}

func applyEditorParamToObject(obj *sceneformat.ObjectDoc, pt sceneformat.ParameterType, b sceneformat.ParameterBinding, val any) error {
	switch {
	case b.Component != "":
		if cm, ok := obj.Components[b.Component].(map[string]any); ok {
			cm[b.Field] = cloneAny(val)
		}
		return nil
	case b.Property != "":
		if b.Field == b.Property || b.Field == "value" {
			if obj.Properties != nil {
				obj.Properties[b.Property] = cloneAny(val)
			}
			return nil
		}
		if pm, ok := obj.Properties[b.Property].(map[string]any); ok {
			pm[b.Field] = cloneAny(val)
		}
		return nil
	default:
		switch b.Field {
		case "name":
			obj.Name = val.(string)
		case "prefab":
			obj.Prefab = val.(string)
		case "x":
			obj.X = float32(val.(float64))
		case "y":
			obj.Y = float32(val.(float64))
		case "posZ":
			obj.PosZ = float32(val.(float64))
		case "originX":
			obj.OriginX = float32(val.(float64))
		case "originY":
			obj.OriginY = float32(val.(float64))
		case "rotation":
			obj.Rotation = float32(val.(float64))
		case "rotX":
			obj.RotX = float32(val.(float64))
		case "rotY":
			obj.RotY = float32(val.(float64))
		case "rotZ":
			obj.RotZ = float32(val.(float64))
		case "scaleX":
			obj.ScaleX = sceneformat.Float32(float32(val.(float64)))
		case "scaleY":
			obj.ScaleY = sceneformat.Float32(float32(val.(float64)))
		case "scaleZ":
			obj.ScaleZ = sceneformat.Float32(float32(val.(float64)))
		case "depth":
			obj.Depth = float32(val.(float64))
		case "alpha":
			obj.Alpha = sceneformat.Float32(float32(val.(float64)))
		case "z":
			obj.Z = val.(int)
		case "flipX":
			obj.FlipX = val.(bool)
		case "flipY":
			obj.FlipY = val.(bool)
		case "mesh":
			obj.Mesh = val.(string)
		case "model":
			obj.Model = val.(string)
		case "modelNode":
			obj.ModelNode = val.(string)
		case "modelMesh":
			obj.ModelMesh = val.(string)
		case "gridMap":
			obj.GridMap = val.(string)
		case "terrain":
			obj.Terrain = val.(string)
		case "material":
			obj.Material = val.(string)
		case "position":
			vec := val.([]any)
			obj.X = float32(vec[0].(float64))
			obj.Y = float32(vec[1].(float64))
			if len(vec) == 3 {
				obj.PosZ = float32(vec[2].(float64))
			}
		case "scale":
			vec := val.([]any)
			obj.ScaleX = sceneformat.Float32(float32(vec[0].(float64)))
			obj.ScaleY = sceneformat.Float32(float32(vec[1].(float64)))
			if len(vec) == 3 {
				obj.ScaleZ = sceneformat.Float32(float32(vec[2].(float64)))
			}
		case "rotation3d":
			vec := val.([]any)
			obj.RotX = float32(vec[0].(float64))
			obj.RotY = float32(vec[1].(float64))
			obj.RotZ = float32(vec[2].(float64))
		case "sprite.atlas":
			if obj.Sprite != nil {
				obj.Sprite.Atlas = val.(string)
			}
		case "sprite.frame":
			if obj.Sprite != nil {
				obj.Sprite.Frame = val.(string)
			}
		case "particles.file":
			if obj.Particles != nil {
				obj.Particles.File = val.(string)
			}
		case "particles.atlas":
			if obj.Particles != nil {
				obj.Particles.Atlas = val.(string)
			}
		case "light.color":
			if obj.Light != nil {
				obj.Light.Color = val.(string)
				if obj.Light.Color != "" {
					obj.Light.ColorLinear = nil
				}
			}
		case "light.intensity":
			if obj.Light != nil {
				obj.Light.Intensity = sceneformat.Float32(float32(val.(float64)))
			}
		case "light.range":
			if obj.Light != nil {
				obj.Light.Range = float32(val.(float64))
			}
		case "sound.sound":
			if obj.Sound != nil {
				obj.Sound.Sound = val.(string)
			}
		case "sound.autoplay":
			if obj.Sound != nil {
				obj.Sound.Autoplay = val.(bool)
			}
		case "sound.loop":
			if obj.Sound != nil {
				obj.Sound.Loop = val.(bool)
			}
		case "label3d.text":
			if obj.Label3D != nil {
				obj.Label3D.Text = val.(string)
			}
		case "label3d.outline":
			if obj.Label3D != nil {
				obj.Label3D.Outline = val.(string)
			}
		case "label3d.size":
			if obj.Label3D != nil {
				obj.Label3D.Size = float32(val.(float64))
			}
		case "decal.texture":
			if obj.Decal != nil {
				obj.Decal.Texture = val.(string)
			}
		case "sprite3d.texture":
			if obj.Sprite3D != nil {
				obj.Sprite3D.Texture = val.(string)
			}
		case "particles3d.file":
			if obj.Particles3D != nil {
				obj.Particles3D.File = val.(string)
			}
		}
		return nil
	}
}

type sceneDocSwapCmd struct {
	ed    *Editor
	label string
	old   *sceneformat.SceneDoc
	next  *sceneformat.SceneDoc
}

func (c *sceneDocSwapCmd) Label() string { return c.label }

func (c *sceneDocSwapCmd) Do() {
	if c.ed == nil || c.next == nil {
		return
	}
	c.ed.Doc = c.next.Clone()
	c.ed.Status = c.label
}

func (c *sceneDocSwapCmd) Undo() {
	if c.ed == nil || c.old == nil {
		return
	}
	c.ed.Doc = c.old.Clone()
}

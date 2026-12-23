package sceneformat

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
)

// ParameterType is the declared type of a reusable scene parameter.
type ParameterType string

const (
	// ParameterFloat is a finite number.
	ParameterFloat ParameterType = "float"
	// ParameterInt is a whole number.
	ParameterInt ParameterType = "int"
	// ParameterBool is true or false.
	ParameterBool ParameterType = "bool"
	// ParameterString is a non-empty string.
	ParameterString ParameterType = "string"
	// ParameterColor is a CSS color string parsed with core.ParseColor.
	ParameterColor ParameterType = "color"
	// ParameterVec2 is a sequence of two numbers.
	ParameterVec2 ParameterType = "vec2"
	// ParameterVec3 is a sequence of three numbers.
	ParameterVec3 ParameterType = "vec3"
	// ParameterAsset is a slash-separated path from the project root to an asset file.
	ParameterAsset ParameterType = "asset"
)

// SceneParameter declares a value exposed by a reusable scene (SceneDoc.Parameters).
type SceneParameter struct {
	// Name identifies the parameter; unique within the scene and not blank.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Type is the parameter's type, one of the Parameter constants.
	Type ParameterType `yaml:"type" schema:"required,enum=float|int|bool|string|color|vec2|vec3|asset"`
	// Default is the value an instance gets when it supplies none; it must have Type.
	Default any `yaml:"default" schema:"required"`
	// Description tells an author what the parameter changes.
	Description string `yaml:"description,omitempty"`
	// Bind lists the fields the parameter supplies; at least one.
	Bind []ParameterBinding `yaml:"bind" schema:"required,minItems=1"`
}

// ParameterBinding identifies a field supplied by a scene parameter.
type ParameterBinding struct {
	// Object is the ID of an object in the same scene.
	Object string `yaml:"object" schema:"required,minLength=1"`
	// Component optionally names the object's component that holds Field.
	Component string `yaml:"component,omitempty"`
	// Property optionally names the object's property that holds Field.
	Property string `yaml:"property,omitempty"`
	// Field is the name of the field the parameter supplies.
	Field string `yaml:"field" schema:"required,minLength=1"`
}

var (
	builtinParamComponentsOnce sync.Once
	builtinParamComponentsReg  *ComponentRegistry
)

func builtinParamComponents() *ComponentRegistry {
	builtinParamComponentsOnce.Do(func() {
		reg := PhysicsComponentRegistry()
		_ = RegisterLights2DComponents(reg)
		_ = RegisterSkeletalComponent(reg)
		_ = RegisterSpriteComponents(reg)
		_ = RegisterNavRegion2DComponent(reg)
		_ = RegisterNavObstacle2DComponent(reg)
		_ = RegisterBehaviorComponents(reg)
		_ = RegisterInputBehaviorComponents(reg)
		_ = RegisterAnimatorComponent(reg)
		_ = RegisterTimerComponent(reg)
		_ = RegisterNavLink(reg)
		_ = RegisterCoverPoint(reg)
		_ = RegisterOnScreen(reg)
		_ = RegisterSoundComponent(reg)
		_ = RegisterAudioListener2DComponent(reg)
		_ = RegisterMapEventComponent(reg)
		_ = RegisterScriptComponent(reg)
		_ = RegisterGLTFAnimationComponent(reg)
		builtinParamComponentsReg = reg
	})
	return builtinParamComponentsReg
}

// ValidateParameterValue checks that value has the type t declares.
func ValidateParameterValue(t ParameterType, value any) error {
	return validateParameterValue(t, value, "value")
}

// CheckParameterValue checks that value matches p's declared type and any asset-kind constraints of p's bindings.
func CheckParameterValue(p SceneParameter, value any) error {
	if err := validateParameterValue(p.Type, value, "value"); err != nil {
		return err
	}
	if p.Type == ParameterAsset {
		s, _ := value.(string)
		for _, b := range p.Bind {
			if err := checkAssetKindForBinding(b, s); err != nil {
				return err
			}
		}
	}
	return nil
}

func cloneSceneParameters(params []SceneParameter) []SceneParameter {
	if params == nil {
		return nil
	}
	out := make([]SceneParameter, len(params))
	for i, p := range params {
		p.Default = cloneAny(p.Default)
		p.Bind = slices.Clone(p.Bind)
		out[i] = p
	}
	return out
}

func validateSceneParameters(doc *SceneDoc) error {
	return validateSceneParametersWithRegistry(doc, nil)
}

func validateSceneParametersWithRegistry(doc *SceneDoc, reg *ComponentRegistry) error {
	if len(doc.Parameters) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(doc.Parameters))
	objects := make(map[string]*ObjectDoc)
	instancePrefixes := make([]string, 0)
	for i := range doc.Layers {
		WalkObjects(doc.Layers[i].Objects, func(o, _ *ObjectDoc) bool {
			objects[o.ID] = o
			if o.Scene != "" {
				instancePrefixes = append(instancePrefixes, o.ID+"/")
			}
			return true
		})
	}
	mayExistAfterResolve := func(id string) bool {
		if doc.Inherits != "" {
			return true
		}
		for _, prefix := range instancePrefixes {
			if strings.HasPrefix(id, prefix) {
				return true
			}
		}
		return false
	}

	for i := range doc.Parameters {
		p := &doc.Parameters[i]
		base := []string{"parameters", strconv.Itoa(i)}
		if strings.TrimSpace(p.Name) == "" {
			return fieldErr(at(base, "name"), "sceneformat: parameter name is required")
		}
		if _, ok := seen[p.Name]; ok {
			return fieldErr(at(base, "name"), "sceneformat: duplicate parameter name %q", p.Name)
		}
		seen[p.Name] = struct{}{}
		if !p.Type.valid() {
			return fieldErr(at(base, "type"), "sceneformat: invalid parameter type %q", p.Type)
		}
		if err := validateParameterValue(p.Type, p.Default, "default"); err != nil {
			return fieldErr(at(base, "default"), "sceneformat: parameter %q: %w", p.Name, err)
		}
		if len(p.Bind) == 0 {
			return fieldErr(at(base, "bind"), "sceneformat: parameter %q must bind at least one field", p.Name)
		}
		for j, b := range p.Bind {
			bindBase := at(base, "bind", strconv.Itoa(j))
			if strings.TrimSpace(b.Object) == "" || strings.TrimSpace(b.Field) == "" {
				return fieldErr(bindBase, "sceneformat: parameter %q binding needs object and field", p.Name)
			}
			if b.Component != "" && b.Property != "" {
				return fieldErr(at(bindBase, "property"), "sceneformat: parameter %q binding cannot set both component %q and property %q", p.Name, b.Component, b.Property)
			}
			obj, ok := objects[b.Object]
			if !ok {
				if !mayExistAfterResolve(b.Object) {
					return fieldErr(at(bindBase, "object"), "sceneformat: parameter %q binds missing object %q", p.Name, b.Object)
				}
				if p.Type == ParameterAsset {
					if s, ok := p.Default.(string); ok {
						if err := checkAssetKindForBinding(b, s); err != nil {
							return fieldErr(at(base, "default"), "sceneformat: parameter %q: %w", p.Name, err)
						}
					}
				}
				continue
			}
			if err := validateBindingTarget(p, b, obj, reg, bindBase); err != nil {
				return err
			}
			if p.Type == ParameterAsset {
				if s, ok := p.Default.(string); ok {
					if err := checkAssetKindForBinding(b, s); err != nil {
						return fieldErr(at(base, "default"), "sceneformat: parameter %q: %w", p.Name, err)
					}
				}
			}
		}
	}
	return nil
}

func validateBindingTarget(p *SceneParameter, b ParameterBinding, obj *ObjectDoc, reg *ComponentRegistry, bindBase []string) error {
	switch {
	case b.Component != "":
		raw, ok := obj.Components[b.Component]
		if !ok {
			return fieldErr(at(bindBase, "component"), "sceneformat: parameter %q binds missing component %q on object %q", p.Name, b.Component, b.Object)
		}
		cm, ok := raw.(map[string]any)
		if !ok {
			return fieldErr(at(bindBase, "component"), "sceneformat: parameter %q binds non-map component %q on object %q", p.Name, b.Component, b.Object)
		}
		var ct ComponentType
		hasCT := false
		if reg != nil {
			ct, hasCT = reg.Lookup(b.Component)
		}
		if !hasCT {
			ct, hasCT = builtinParamComponents().Lookup(b.Component)
		}
		if hasCT {
			var foundField *Field
			for fi := range ct.Fields {
				if ct.Fields[fi].Name == b.Field {
					foundField = &ct.Fields[fi]
					break
				}
			}
			if foundField == nil {
				return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds unknown field %q on component %q of object %q", p.Name, b.Field, b.Component, b.Object)
			}
			if !paramTypeCompatibleWithFieldKind(p.Type, foundField.Kind) {
				return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind component %q field %q of kind %s", p.Name, p.Type, b.Component, b.Field, foundField.Kind)
			}
			return nil
		}
		if _, exists := cm[b.Field]; !exists {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds missing field %q on component %q of object %q", p.Name, b.Field, b.Component, b.Object)
		}
		return nil

	case b.Property != "":
		raw, ok := obj.Properties[b.Property]
		if !ok {
			return fieldErr(at(bindBase, "property"), "sceneformat: parameter %q binds missing property %q on object %q", p.Name, b.Property, b.Object)
		}
		if b.Field == b.Property || b.Field == "value" {
			return nil
		}
		pm, ok := raw.(map[string]any)
		if !ok {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds field %q on non-map property %q of object %q", p.Name, b.Field, b.Property, b.Object)
		}
		if _, exists := pm[b.Field]; !exists {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds missing field %q on property %q of object %q", p.Name, b.Field, b.Property, b.Object)
		}
		return nil

	default:
		return validateObjectFieldBinding(p.Name, p.Type, b.Field, obj, bindBase)
	}
}

func paramTypeCompatibleWithFieldKind(pt ParameterType, fk FieldKind) bool {
	switch fk {
	case FieldBool:
		return pt == ParameterBool
	case FieldInt:
		return pt == ParameterInt
	case FieldFloat:
		return pt == ParameterFloat || pt == ParameterInt
	case FieldString:
		return pt == ParameterString || pt == ParameterColor || pt == ParameterAsset
	case FieldColor:
		return pt == ParameterColor || pt == ParameterString
	case FieldResource, FieldScene:
		return pt == ParameterAsset || pt == ParameterString
	case FieldObject:
		return pt == ParameterString
	case FieldPoint:
		return pt == ParameterVec2
	case FieldVec3:
		return pt == ParameterVec3
	default:
		return true
	}
}

func validateObjectFieldBinding(paramName string, pt ParameterType, field string, obj *ObjectDoc, bindBase []string) error {
	switch field {
	case "name", "mesh", "modelNode", "modelMesh":
		if pt != ParameterString {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want string)", paramName, pt, field)
		}
	case "prefab":
		if pt != ParameterString && pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want string or asset)", paramName, pt, field)
		}
	case "x", "y", "posZ", "originX", "originY", "rotation", "skewX", "skewY", "rotX", "rotY", "rotZ", "scaleX", "scaleY", "scaleZ", "depth", "alpha":
		if pt != ParameterFloat {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want float)", paramName, pt, field)
		}
	case "z":
		if pt != ParameterInt {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want int)", paramName, pt, field)
		}
	case "flipX", "flipY":
		if pt != ParameterBool {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want bool)", paramName, pt, field)
		}
	case "model", "gridMap", "terrain", "material":
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	case "position", "scale":
		if pt != ParameterVec2 && pt != ParameterVec3 {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want vec2 or vec3)", paramName, pt, field)
		}
	case "rotation3d":
		if pt != ParameterVec3 {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want vec3)", paramName, pt, field)
		}
	case "sprite.atlas":
		if obj.Sprite == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no sprite", paramName, field, obj.ID)
		}
		if pt != ParameterString && pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want string or asset)", paramName, pt, field)
		}
	case "sprite.frame":
		if obj.Sprite == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no sprite", paramName, field, obj.ID)
		}
		if pt != ParameterString {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want string)", paramName, pt, field)
		}
	case "particles.file", "particles.atlas":
		if obj.Particles == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no particles", paramName, field, obj.ID)
		}
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	case "light.color":
		if obj.Light == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no light", paramName, field, obj.ID)
		}
		if pt != ParameterColor {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want color)", paramName, pt, field)
		}
	case "light.intensity", "light.range":
		if obj.Light == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no light", paramName, field, obj.ID)
		}
		if pt != ParameterFloat {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want float)", paramName, pt, field)
		}
	case "sound.sound":
		if obj.Sound == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no sound", paramName, field, obj.ID)
		}
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	case "sound.autoplay", "sound.loop":
		if obj.Sound == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no sound", paramName, field, obj.ID)
		}
		if pt != ParameterBool {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want bool)", paramName, pt, field)
		}
	case "label3d.text":
		if obj.Label3D == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no label3d", paramName, field, obj.ID)
		}
		if pt != ParameterString {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want string)", paramName, pt, field)
		}
	case "label3d.outline":
		if obj.Label3D == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no label3d", paramName, field, obj.ID)
		}
		if pt != ParameterColor {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want color)", paramName, pt, field)
		}
	case "label3d.size":
		if obj.Label3D == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no label3d", paramName, field, obj.ID)
		}
		if pt != ParameterFloat {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want float)", paramName, pt, field)
		}
	case "decal.texture":
		if obj.Decal == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no decal", paramName, field, obj.ID)
		}
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	case "sprite3d.texture":
		if obj.Sprite3D == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no sprite3d", paramName, field, obj.ID)
		}
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	case "particles3d.file":
		if obj.Particles3D == nil {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds %q on object %q, which has no particles3d", paramName, field, obj.ID)
		}
		if pt != ParameterAsset {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q of type %s cannot bind field %q (want asset)", paramName, pt, field)
		}
	default:
		return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds unknown object field %q on object %q", paramName, field, obj.ID)
	}
	return nil
}

func checkAssetKindForBinding(b ParameterBinding, assetPath string) error {
	if b.Component != "" || b.Property != "" {
		return nil
	}
	switch b.Field {
	case "model":
		if !IsModelPath(assetPath) {
			return fmt.Errorf("asset %q bound to model must be a model file ending in .gltf, .glb, .obj or .stl", assetPath)
		}
	case "gridMap":
		if !IsGridMapPath(assetPath) {
			return fmt.Errorf("asset %q bound to gridMap must be a grid map file ending in .gridmap.yaml or .gridmap.yml", assetPath)
		}
	case "terrain":
		if !IsTerrainPath(assetPath) {
			return fmt.Errorf("asset %q bound to terrain must be a terrain file ending in .terrain.yaml or .terrain.yml", assetPath)
		}
	}
	return nil
}

func applySceneParameters(params []SceneParameter, values map[string]any, valuesPath []string, targetScene string, objects map[string]*ObjectDoc, applyDefaults bool) error {
	byName := make(map[string]SceneParameter, len(params))
	for _, p := range params {
		byName[p.Name] = p
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p, ok := byName[name]
		if !ok {
			if targetScene != "" {
				return fieldErr(at(valuesPath, name), "sceneformat: unknown parameter %q on scene %q", name, targetScene)
			}
			return fieldErr(at(valuesPath, name), "sceneformat: unknown parameter %q", name)
		}
		if err := CheckParameterValue(p, values[name]); err != nil {
			if targetScene != "" {
				return fieldErr(at(valuesPath, name), "sceneformat: parameter %q on scene %q: %w", name, targetScene, err)
			}
			return fieldErr(at(valuesPath, name), "sceneformat: parameter %q: %w", name, err)
		}
	}
	for i, p := range params {
		val, supplied := values[p.Name]
		if !supplied {
			if !applyDefaults {
				continue
			}
			val = p.Default
		}
		coerced, err := coerceParameterValue(p.Type, val)
		if err != nil {
			return fieldErr(at(valuesPath, p.Name), "sceneformat: parameter %q: %w", p.Name, err)
		}
		for j, b := range p.Bind {
			obj, ok := objects[b.Object]
			if !ok {
				return fieldErr([]string{"parameters", strconv.Itoa(i), "bind", strconv.Itoa(j), "object"}, "sceneformat: parameter %q binds missing object %q", p.Name, b.Object)
			}
			if err := applyParameterBinding(p.Name, p.Type, b, obj, coerced, []string{"parameters", strconv.Itoa(i), "bind", strconv.Itoa(j)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyParameterBinding(paramName string, pt ParameterType, b ParameterBinding, obj *ObjectDoc, value any, bindBase []string) error {
	switch {
	case b.Component != "":
		if obj.Components == nil {
			return fieldErr(at(bindBase, "component"), "sceneformat: parameter %q binds missing component %q on object %q", paramName, b.Component, b.Object)
		}
		raw, ok := obj.Components[b.Component]
		if !ok {
			return fieldErr(at(bindBase, "component"), "sceneformat: parameter %q binds missing component %q on object %q", paramName, b.Component, b.Object)
		}
		cm, ok := raw.(map[string]any)
		if !ok {
			return fieldErr(at(bindBase, "component"), "sceneformat: parameter %q binds non-map component %q on object %q", paramName, b.Component, b.Object)
		}
		cm[b.Field] = cloneAny(value)
		return nil

	case b.Property != "":
		if obj.Properties == nil {
			return fieldErr(at(bindBase, "property"), "sceneformat: parameter %q binds missing property %q on object %q", paramName, b.Property, b.Object)
		}
		raw, ok := obj.Properties[b.Property]
		if !ok {
			return fieldErr(at(bindBase, "property"), "sceneformat: parameter %q binds missing property %q on object %q", paramName, b.Property, b.Object)
		}
		if b.Field == b.Property || b.Field == "value" {
			obj.Properties[b.Property] = cloneAny(value)
			return nil
		}
		pm, ok := raw.(map[string]any)
		if !ok {
			return fieldErr(at(bindBase, "field"), "sceneformat: parameter %q binds field %q on non-map property %q of object %q", paramName, b.Field, b.Property, b.Object)
		}
		pm[b.Field] = cloneAny(value)
		return nil

	default:
		return applyObjectFieldBinding(paramName, pt, b.Field, obj, value, bindBase)
	}
}

func applyObjectFieldBinding(paramName string, pt ParameterType, field string, obj *ObjectDoc, value any, bindBase []string) error {
	if err := validateObjectFieldBinding(paramName, pt, field, obj, bindBase); err != nil {
		return err
	}
	switch field {
	case "name":
		obj.Name = value.(string)
	case "prefab":
		obj.Prefab = value.(string)
	case "x":
		obj.X = float32(value.(float64))
	case "y":
		obj.Y = float32(value.(float64))
	case "posZ":
		obj.PosZ = float32(value.(float64))
	case "originX":
		obj.OriginX = float32(value.(float64))
	case "originY":
		obj.OriginY = float32(value.(float64))
	case "rotation":
		obj.Rotation = float32(value.(float64))
	case "skewX":
		obj.SkewX = float32(value.(float64))
	case "skewY":
		obj.SkewY = float32(value.(float64))
	case "rotX":
		obj.RotX = float32(value.(float64))
	case "rotY":
		obj.RotY = float32(value.(float64))
	case "rotZ":
		obj.RotZ = float32(value.(float64))
	case "scaleX":
		obj.ScaleX = Float32(float32(value.(float64)))
	case "scaleY":
		obj.ScaleY = Float32(float32(value.(float64)))
	case "scaleZ":
		obj.ScaleZ = Float32(float32(value.(float64)))
	case "depth":
		obj.Depth = float32(value.(float64))
	case "alpha":
		obj.Alpha = Float32(float32(value.(float64)))
	case "z":
		obj.Z = value.(int)
	case "flipX":
		obj.FlipX = value.(bool)
	case "flipY":
		obj.FlipY = value.(bool)
	case "mesh":
		obj.Mesh = value.(string)
	case "model":
		obj.Model = value.(string)
	case "modelNode":
		obj.ModelNode = value.(string)
	case "modelMesh":
		obj.ModelMesh = value.(string)
	case "gridMap":
		obj.GridMap = value.(string)
	case "terrain":
		obj.Terrain = value.(string)
	case "material":
		obj.Material = value.(string)
	case "position":
		vec := value.([]any)
		obj.X = float32(vec[0].(float64))
		obj.Y = float32(vec[1].(float64))
		if len(vec) == 3 {
			obj.PosZ = float32(vec[2].(float64))
		}
	case "scale":
		vec := value.([]any)
		obj.ScaleX = Float32(float32(vec[0].(float64)))
		obj.ScaleY = Float32(float32(vec[1].(float64)))
		if len(vec) == 3 {
			obj.ScaleZ = Float32(float32(vec[2].(float64)))
		}
	case "rotation3d":
		vec := value.([]any)
		obj.RotX = float32(vec[0].(float64))
		obj.RotY = float32(vec[1].(float64))
		obj.RotZ = float32(vec[2].(float64))
	case "sprite.atlas":
		obj.Sprite.Atlas = value.(string)
	case "sprite.frame":
		obj.Sprite.Frame = value.(string)
	case "particles.file":
		obj.Particles.File = value.(string)
	case "particles.atlas":
		obj.Particles.Atlas = value.(string)
	case "light.color":
		// A parameter color replaces ColorLinear: the two are mutually exclusive and ColorLinear would otherwise take precedence.
		obj.Light.Color = value.(string)
		obj.Light.ColorLinear = nil
	case "light.intensity":
		obj.Light.Intensity = Float32(float32(value.(float64)))
	case "light.range":
		obj.Light.Range = float32(value.(float64))
	case "sound.sound":
		obj.Sound.Sound = value.(string)
	case "sound.autoplay":
		obj.Sound.Autoplay = value.(bool)
	case "sound.loop":
		obj.Sound.Loop = value.(bool)
	case "label3d.text":
		obj.Label3D.Text = value.(string)
	case "label3d.outline":
		obj.Label3D.Outline = value.(string)
	case "label3d.size":
		obj.Label3D.Size = float32(value.(float64))
	case "decal.texture":
		obj.Decal.Texture = value.(string)
	case "sprite3d.texture":
		obj.Sprite3D.Texture = value.(string)
	case "particles3d.file":
		obj.Particles3D.File = value.(string)
	}
	return nil
}

func coerceParameterValue(t ParameterType, value any) (any, error) {
	if err := validateParameterValue(t, value, "value"); err != nil {
		return nil, err
	}
	switch t {
	case ParameterFloat:
		n, _ := number(value)
		return n, nil
	case ParameterInt:
		i, _ := wholeInt(value)
		return i, nil
	case ParameterBool:
		return value.(bool), nil
	case ParameterString, ParameterColor, ParameterAsset:
		return value.(string), nil
	case ParameterVec2:
		nums, _ := vectorNumbers(value, 2)
		return []any{nums[0], nums[1]}, nil
	case ParameterVec3:
		nums, _ := vectorNumbers(value, 3)
		return []any{nums[0], nums[1], nums[2]}, nil
	default:
		return nil, fmt.Errorf("invalid parameter type %q", t)
	}
}

func (t ParameterType) valid() bool {
	switch t {
	case ParameterFloat, ParameterInt, ParameterBool, ParameterString, ParameterColor, ParameterVec2, ParameterVec3, ParameterAsset:
		return true
	default:
		return false
	}
}

func validateParameterValue(t ParameterType, value any, label string) error {
	switch t {
	case ParameterFloat:
		if n, ok := number(value); ok && !math.IsNaN(n) && !math.IsInf(n, 0) {
			return nil
		}
	case ParameterInt:
		if _, ok := wholeInt(value); ok {
			return nil
		}
	case ParameterBool:
		if _, ok := value.(bool); ok {
			return nil
		}
	case ParameterString:
		if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
			return nil
		}
	case ParameterColor:
		if s, ok := value.(string); ok {
			if _, err := csscolor.Parse(s); err != nil {
				return fmt.Errorf("%s %q is not a color: %w", label, s, err)
			}
			return nil
		}
	case ParameterAsset:
		if s, ok := value.(string); ok {
			if !validFilePath(s) {
				return fmt.Errorf("%s %q must be a slash-separated path relative to the project root", label, s)
			}
			return nil
		}
	case ParameterVec2:
		if _, ok := vectorNumbers(value, 2); ok {
			return nil
		}
	case ParameterVec3:
		if _, ok := vectorNumbers(value, 3); ok {
			return nil
		}
	}
	return fmt.Errorf("%s has the wrong type for %s", label, t)
}

func number(value any) (float64, bool) {
	switch n := value.(type) {
	case int:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		f := float64(n)
		return f, !math.IsNaN(f) && !math.IsInf(f, 0)
	case float64:
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	default:
		return 0, false
	}
}

func wholeInt(value any) (int, bool) {
	switch n := value.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		if n < math.MinInt || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case uint:
		if n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case uint32:
		if uint64(n) > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case uint64:
		if n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, false
		}
		if f < float64(math.MinInt) || f >= -float64(math.MinInt) {
			return 0, false
		}
		return int(f), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		if n < float64(math.MinInt) || n >= -float64(math.MinInt) {
			return 0, false
		}
		return int(n), true
	default:
		return 0, false
	}
}

func vectorNumbers(value any, size int) ([]float64, bool) {
	switch v := value.(type) {
	case []any:
		if len(v) != size {
			return nil, false
		}
		out := make([]float64, size)
		for i, item := range v {
			n, ok := number(item)
			if !ok {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	case []float64:
		if len(v) != size {
			return nil, false
		}
		out := make([]float64, size)
		for i, n := range v {
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, false
			}
			out[i] = n
		}
		return out, true
	case []float32:
		if len(v) != size {
			return nil, false
		}
		out := make([]float64, size)
		for i, n := range v {
			f := float64(n)
			if math.IsNaN(f) || math.IsInf(f, 0) {
				return nil, false
			}
			out[i] = f
		}
		return out, true
	case [2]float32:
		if size != 2 {
			return nil, false
		}
		return vectorNumbers([]float32{v[0], v[1]}, 2)
	case [3]float32:
		if size != 3 {
			return nil, false
		}
		return vectorNumbers([]float32{v[0], v[1], v[2]}, 3)
	case [2]float64:
		if size != 2 {
			return nil, false
		}
		return vectorNumbers([]float64{v[0], v[1]}, 2)
	case [3]float64:
		if size != 3 {
			return nil, false
		}
		return vectorNumbers([]float64{v[0], v[1], v[2]}, 3)
	default:
		return nil, false
	}
}

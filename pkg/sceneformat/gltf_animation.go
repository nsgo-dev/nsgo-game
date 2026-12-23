package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

// GLTFAnimationComponentName is the built-in 3D glTF animation clip component name in scene and prefab YAML files.
const GLTFAnimationComponentName = "gltfAnimation"

// IsGLTFAnimationComponent reports whether name is the built-in "gltfAnimation" component type.
func IsGLTFAnimationComponent(name string) bool {
	return name == GLTFAnimationComponentName
}

// GLTFAnimationComponent returns the ComponentType schema for the built-in "gltfAnimation" component,
// which selects one or more glTF animation clips on a 3D model object to evaluate at build time
// (at startTime) and advance in play mode.
func GLTFAnimationComponent() ComponentType {
	return ComponentType{
		Name: GLTFAnimationComponentName,
		Doc:  "Default glTF animation clip(s) evaluated on a 3D model's skins, node transforms, morph weights, and animation pointers at build time and in play mode.",
		Fields: []Field{
			{Name: "clip", Kind: FieldStringList, Doc: "glTF animation clip name, or a list of clip names to play together (for example a skeleton clip and a face morph clip)."},
			{Name: "loop", Kind: FieldBool, Default: true, Doc: "When true, clips wrap cleanly back to the start after reaching their end."},
			{Name: "speed", Kind: FieldFloat, Default: 1.0, Step: 0.1, Doc: "Playback speed multiplier applied to the clips (finite; negative plays in reverse, 0 freezes at startTime)."},
			{Name: "autoPlay", Kind: FieldBool, Default: true, Doc: "When true, playback advances automatically in play mode; when false, the model stays posed at startTime until played."},
			{Name: "startTime", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Initial clip time in seconds (>= 0) evaluated when the scene is built."},
		},
	}
}

// RegisterGLTFAnimationComponent registers the built-in "gltfAnimation" component type on reg.
func RegisterGLTFAnimationComponent(reg *ComponentRegistry) error {
	return reg.Register(GLTFAnimationComponent())
}

// GLTFAnimationComponentRegistry returns a new ComponentRegistry containing the built-in "gltfAnimation" component.
func GLTFAnimationComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterGLTFAnimationComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinGLTFAnimOnce sync.Once
	builtinGLTFAnimReg  *ComponentRegistry
)

func getBuiltinGLTFAnimReg() *ComponentRegistry {
	builtinGLTFAnimOnce.Do(func() {
		builtinGLTFAnimReg = GLTFAnimationComponentRegistry()
	})
	return builtinGLTFAnimReg
}

// GLTFAnimationConfig holds the resolved fields of an object's built-in "gltfAnimation" component.
type GLTFAnimationConfig struct {
	// Clips lists the glTF animation clip names to play together, in declaration order.
	Clips []string
	// Loop reports whether clips wrap when they reach their end (default true).
	Loop bool
	// Speed is the finite playback speed multiplier (default 1).
	Speed float64
	// AutoPlay reports whether playback advances automatically in play mode (default true).
	AutoPlay bool
	// StartTime is the initial clip time in seconds (>= 0, default 0) evaluated when the scene is built.
	StartTime float64
	// HasStartTime reports whether startTime was explicitly set in the component mapping.
	// When false with Loop=false and Speed<0, playback starts at each clip's duration.
	HasStartTime bool
}

// ResolveGLTFAnimationComponent resolves the built-in "gltfAnimation" component on obj, returning
// (cfg, true, nil) when present, (zero, false, nil) when absent, or an error when its fields are invalid.
func ResolveGLTFAnimationComponent(obj *ObjectDoc) (GLTFAnimationConfig, bool, error) {
	if obj == nil || obj.Components == nil {
		return GLTFAnimationConfig{}, false, nil
	}
	raw, ok := obj.Components[GLTFAnimationComponentName]
	if !ok {
		return GLTFAnimationConfig{}, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return GLTFAnimationConfig{}, true, &ComponentError{
			Object:    obj.ID,
			Component: GLTFAnimationComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinGLTFAnimReg().Resolve(GLTFAnimationComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = obj.ID
		}
		return GLTFAnimationConfig{}, true, err
	}
	clips, _ := resolved["clip"].([]string)
	_, hasStartTime := m["startTime"]
	return GLTFAnimationConfig{
		Clips:        slices.Clone(clips),
		Loop:         resolved["loop"].(bool),
		Speed:        resolved["speed"].(float64),
		AutoPlay:     resolved["autoPlay"].(bool),
		StartTime:    resolved["startTime"].(float64),
		HasStartTime: hasStartTime,
	}, true, nil
}

// checkGLTFAnimationClip accepts either a single non-empty clip name string or a non-empty list of unique non-empty clip name strings.
func checkGLTFAnimationClip(v any) (any, string) {
	if v == nil {
		return nil, "want string or list of strings, got null"
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" {
			return nil, "clip name must be non-empty"
		}
		return []string{x}, ""
	case []string:
		if len(x) == 0 {
			return nil, "clip list must not be empty"
		}
		out := make([]string, len(x))
		seen := make(map[string]struct{}, len(x))
		for i, s := range x {
			if strings.TrimSpace(s) == "" {
				return nil, fmt.Sprintf("element %d: clip name must be non-empty", i)
			}
			if _, dup := seen[s]; dup {
				return nil, fmt.Sprintf("element %d: duplicate clip name %q", i, s)
			}
			seen[s] = struct{}{}
			out[i] = s
		}
		return out, ""
	case []any:
		if len(x) == 0 {
			return nil, "clip list must not be empty"
		}
		out := make([]string, len(x))
		seen := make(map[string]struct{}, len(x))
		for i, elem := range x {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Sprintf("element %d: want string, got %s", i, describeValue(elem))
			}
			if strings.TrimSpace(s) == "" {
				return nil, fmt.Sprintf("element %d: clip name must be non-empty", i)
			}
			if _, dup := seen[s]; dup {
				return nil, fmt.Sprintf("element %d: duplicate clip name %q", i, s)
			}
			seen[s] = struct{}{}
			out[i] = s
		}
		return out, ""
	default:
		return nil, "want string or list of strings, got " + describeValue(v)
	}
}

func validateGLTFAnimations(doc *SceneDoc) error {
	if doc == nil {
		return nil
	}
	var ct *ComponentType
	getCT := func() *ComponentType {
		if ct == nil {
			ct = getBuiltinGLTFAnimReg().lookup(GLTFAnimationComponentName)
		}
		return ct
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if _, has := comps[GLTFAnimationComponentName]; !has {
				continue
			}
			if err := validateGLTFAnimationMap(comps, []string{"overrides", id, "components"}, fmt.Sprintf("override %q", id), getCT(), false); err != nil {
				return err
			}
		}
	}
	var pathBuf [16]string
	for li := range doc.Layers {
		objs := doc.Layers[li].Objects
		if len(objs) == 0 {
			continue
		}
		path := append(pathBuf[:0], "layers", smallItoa(li), "objects")
		if err := validateGLTFAnimationObjects(objs, path, &ct); err != nil {
			return err
		}
	}
	return nil
}

func validateGLTFAnimationObjects(objs []ObjectDoc, base []string, ctPtr **ComponentType) error {
	for oi := range objs {
		o := &objs[oi]
		hasComp := false
		if len(o.Components) > 0 {
			_, hasComp = o.Components[GLTFAnimationComponentName]
		}
		if hasComp || len(o.Overrides) > 0 || len(o.Children) > 0 {
			op := append(base, smallItoa(oi))
			if hasComp {
				if *ctPtr == nil {
					*ctPtr = getBuiltinGLTFAnimReg().lookup(GLTFAnimationComponentName)
				}
				where := fmt.Sprintf("object %q", o.ID)
				if err := validateGLTFAnimationMap(o.Components, append(op, "components"), where, *ctPtr, true); err != nil {
					return err
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if _, has := comps[GLTFAnimationComponentName]; !has {
						continue
					}
					if *ctPtr == nil {
						*ctPtr = getBuiltinGLTFAnimReg().lookup(GLTFAnimationComponentName)
					}
					if err := validateGLTFAnimationMap(comps, at(op, "overrides", id, "components"), fmt.Sprintf("object %q override %q", o.ID, id), *ctPtr, false); err != nil {
						return err
					}
				}
			}
			if len(o.Children) > 0 {
				if err := validateGLTFAnimationObjects(o.Children, append(op, "children"), ctPtr); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func validateGLTFAnimationMap(comps map[string]any, base []string, where string, ct *ComponentType, requireClip bool) error {
	raw, has := comps[GLTFAnimationComponentName]
	if !has {
		return nil
	}
	cp := at(base, GLTFAnimationComponentName)
	m, ok := raw.(map[string]any)
	if !ok {
		return fieldErr(cp, "sceneformat: %s component %q must be a mapping of fields, got %s", where, GLTFAnimationComponentName, describeValue(raw))
	}
	for _, k := range sortedKeys(m) {
		f, found := ct.Field(k)
		if !found {
			return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, GLTFAnimationComponentName, k, unknownFieldMsg(ct, k))
		}
		if _, msg := checkComponentField(GLTFAnimationComponentName, f, m[k]); msg != "" {
			return fieldErr(at(cp, k), "sceneformat: %s component %q field %q: %s", where, GLTFAnimationComponentName, k, msg)
		}
	}
	if requireClip {
		if _, hasClip := m["clip"]; !hasClip {
			return fieldErr(at(cp, "clip"), "sceneformat: %s component %q requires a %q field", where, GLTFAnimationComponentName, "clip")
		}
	}
	return nil
}

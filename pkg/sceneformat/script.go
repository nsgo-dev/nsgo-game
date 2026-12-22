package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
)

// ScriptComponentName is the canonical scene YAML component key for hot-reloadable gameplay scripts attached to objects and prefabs.
const ScriptComponentName = "script"

// maxScriptPropDepth bounds recursive nesting inside ScriptDoc.Props to prevent adversarial stack overflows.
const maxScriptPropDepth = 32

// ScriptDoc attaches a hot-reloadable .ts, .tsx, or .js gameplay script and its inspector-editable properties to a scene object or prefab (ObjectDoc.Script).
type ScriptDoc struct {
	// Path is the slash-separated project-relative path to a .ts, .tsx, or .js gameplay script file (such as "scripts/patrol.tsx"). Required.
	Path string `yaml:"path" schema:"required,minLength=1"`
	// Enabled controls whether the script controller runs lifecycle hooks on spawn, step, and events; nil defaults to true.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Props holds typed YAML/JSON prop values passed to the script controller and checked against its declared prop schema at runtime.
	Props map[string]any `yaml:"props,omitempty"`
}

// EffectiveEnabled reports whether s is enabled, defaulting to true when s is nil or Enabled is omitted.
func (s *ScriptDoc) EffectiveEnabled() bool {
	if s == nil || s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

// Clone returns a deep copy of s, or nil when s is nil.
func (s *ScriptDoc) Clone() *ScriptDoc {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Enabled = clonePtr(s.Enabled)
	cp.Props = cloneAnyMap(s.Props)
	return &cp
}

// ScriptBinder attaches runtime gameplay script controllers to entities spawned from a scene or prefab.
// *modding.ScriptHost implements this interface directly without requiring sceneformat to import modding.
type ScriptBinder interface {
	// BindEntityScript binds the gameplay script at scriptPath with props to entity e in world w.
	BindEntityScript(w *entities.World, e entities.Entity, objectID, layer, scriptPath string, enabled bool, props map[string]any) error
	// UnbindEntityScript detaches any gameplay script controller previously bound to entity e (for example during spawn rollback).
	UnbindEntityScript(w *entities.World, e entities.Entity)
}

// ValidScriptPath reports whether p is a valid slash-separated project-relative path to a .ts, .tsx, or .js gameplay script file.
// It rejects empty paths, absolute paths, drive prefixes, URI schemes, backslashes, ".." segments, TypeScript declaration files (.d.ts), and unsupported extensions.
func ValidScriptPath(p string) bool {
	if !isValidResourcePath(p) {
		return false
	}
	lower := strings.ToLower(p)
	if strings.HasSuffix(lower, ".d.ts") {
		return false
	}
	ext := path.Ext(lower)
	switch ext {
	case ".ts", ".tsx", ".js":
	default:
		return false
	}
	base := path.Base(lower)
	return len(base) > len(ext)
}

// ValidateScriptProps checks that every value in props is a supported JSON/YAML scalar (nil, bool, integer, finite float, string), array, or string-keyed object within nesting bounds.
func ValidateScriptProps(props map[string]any) error {
	if len(props) == 0 {
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(props)) {
		if err := validateScriptPropValue([]string{k}, props[k], 0); err != nil {
			return err
		}
	}
	return nil
}

func validateScriptPropValue(keyPath []string, v any, depth int) error {
	if depth > maxScriptPropDepth {
		return fmt.Errorf("prop %q exceeds maximum nesting depth (%d)", strings.Join(keyPath, "."), maxScriptPropDepth)
	}
	switch x := v.(type) {
	case nil, bool, string,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Errorf("prop %q must be a finite number, got %v", strings.Join(keyPath, "."), x)
		}
		return nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return fmt.Errorf("prop %q must be a finite number, got %v", strings.Join(keyPath, "."), x)
		}
		return nil
	case []any:
		for i, elem := range x {
			if err := validateScriptPropValue(append(slices.Clip(keyPath), strconv.Itoa(i)), elem, depth+1); err != nil {
				return err
			}
		}
		return nil
	case []string, []bool, []int, []int64:
		return nil
	case []float64:
		for i, elem := range x {
			if math.IsNaN(elem) || math.IsInf(elem, 0) {
				return fmt.Errorf("prop %q[%d] must be a finite number, got %v", strings.Join(keyPath, "."), i, elem)
			}
		}
		return nil
	case []float32:
		for i, elem := range x {
			if math.IsNaN(float64(elem)) || math.IsInf(float64(elem), 0) {
				return fmt.Errorf("prop %q[%d] must be a finite number, got %v", strings.Join(keyPath, "."), i, elem)
			}
		}
		return nil
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if err := validateScriptPropValue(append(slices.Clip(keyPath), k), x[k], depth+1); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("prop %q has unsupported type %T (want bool, number, string, array, object, or null)", strings.Join(keyPath, "."), v)
	}
}

func checkAnyMap(v any) (map[string]any, string) {
	if v == nil {
		return nil, ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, "want mapping of values, got " + describeValue(v)
	}
	if err := ValidateScriptProps(m); err != nil {
		return nil, err.Error()
	}
	return cloneAnyMap(m), ""
}

// IsScriptComponent reports whether name is the built-in "script" component type.
func IsScriptComponent(name string) bool {
	return name == ScriptComponentName
}

// ScriptComponent returns the ComponentType schema for the built-in "script" component, which attaches
// a hot-reloadable .ts, .tsx, or .js gameplay script and typed inspector props to a scene object or prefab.
func ScriptComponent() ComponentType {
	return ComponentType{
		Name: ScriptComponentName,
		Doc:  "Hot-reloadable gameplay script controller (.ts, .tsx, or .js) attached to an object or prefab with typed props.",
		Fields: []Field{
			{Name: "path", Kind: FieldResource, ResourceKind: "script", Editor: "asset:.ts,.tsx,.js", Doc: "Project-relative path to a .ts, .tsx, or .js gameplay script."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Runs the gameplay script lifecycle hooks when true."},
			{Name: "props", Kind: FieldMap, Doc: "Typed key-value properties passed to the script controller and validated against its prop schema."},
		},
	}
}

// RegisterScriptComponent registers the built-in "script" component type on reg.
func RegisterScriptComponent(reg *ComponentRegistry) error {
	return reg.Register(ScriptComponent())
}

// ScriptComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "script" component.
func ScriptComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterScriptComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinScriptOnce sync.Once
	builtinScriptReg  *ComponentRegistry
)

func getBuiltinScriptReg() *ComponentRegistry {
	builtinScriptOnce.Do(func() {
		builtinScriptReg = ScriptComponentRegistry()
	})
	return builtinScriptReg
}

func checkScriptComponentCrossFields(objID string, raw any) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	resolved, err := getBuiltinScriptReg().Resolve(ScriptComponentName, m)
	if err != nil {
		return nil
	}
	p := resolved["path"].(string)
	if !ValidScriptPath(p) {
		return &ComponentError{
			Object:    objID,
			Component: ScriptComponentName,
			Field:     "path",
			Msg:       fmt.Sprintf("path %q must be a project-relative .ts, .tsx, or .js file", p),
		}
	}
	return nil
}

func resolveScriptComponent(objID string, raw any) (*ScriptDoc, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, &ComponentError{
			Object:    objID,
			Component: ScriptComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinScriptReg().Resolve(ScriptComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return nil, err
	}
	p := resolved["path"].(string)
	if !ValidScriptPath(p) {
		return nil, &ComponentError{
			Object:    objID,
			Component: ScriptComponentName,
			Field:     "path",
			Msg:       fmt.Sprintf("path %q must be a project-relative .ts, .tsx, or .js file", p),
		}
	}
	enabled := resolved["enabled"].(bool)
	var props map[string]any
	if rawProps, ok := resolved["props"].(map[string]any); ok && len(rawProps) > 0 {
		props = cloneAnyMap(rawProps)
	}
	return &ScriptDoc{
		Path:    p,
		Enabled: Bool(enabled),
		Props:   props,
	}, nil
}

// ExtractScript extracts and validates the gameplay script configured on o (either via
// ObjectDoc.Script or via o.Components["script"]). It returns ok=false when o has neither.
func ExtractScript(o *ObjectDoc) (*ScriptDoc, bool, error) {
	if o == nil {
		return nil, false, nil
	}
	raw, hasComp := o.Components[ScriptComponentName]
	if o.Script != nil && hasComp {
		return nil, false, fmt.Errorf("sceneformat: object %q sets both script and components.%s", o.ID, ScriptComponentName)
	}
	if hasComp {
		spec, err := resolveScriptComponent(o.ID, raw)
		if err != nil {
			return nil, false, err
		}
		return spec, true, nil
	}
	if o.Script == nil {
		return nil, false, nil
	}
	if !ValidScriptPath(o.Script.Path) {
		return nil, false, fmt.Errorf("sceneformat: object %q script path %q must be a project-relative .ts, .tsx, or .js file", o.ID, o.Script.Path)
	}
	if err := ValidateScriptProps(o.Script.Props); err != nil {
		return nil, false, fmt.Errorf("sceneformat: object %q script %w", o.ID, err)
	}
	return o.Script.Clone(), true, nil
}

func validateScript(p []string, where string, o *ObjectDoc) error {
	if s := o.Script; s != nil {
		if o.Components != nil {
			if _, hasComp := o.Components[ScriptComponentName]; hasComp {
				return fieldErr(at(p, "components", ScriptComponentName), "sceneformat: %s sets both script and components.%s", where, ScriptComponentName)
			}
		}
		if !ValidScriptPath(s.Path) {
			return fieldErr(at(p, "script", "path"), "sceneformat: %s script path %q must be a project-relative .ts, .tsx, or .js file", where, s.Path)
		}
		if err := ValidateScriptProps(s.Props); err != nil {
			return fieldErr(at(p, "script", "props"), "sceneformat: %s script %v", where, err)
		}
	}
	return nil
}

func validateScriptMap(objID string, raw any, p []string, where string) error {
	if _, err := resolveScriptComponent(objID, raw); err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			if ce.Field != "" {
				return fieldErr(at(p, ce.Field), "sceneformat: %s %s.%s: %s", where, ScriptComponentName, ce.Field, ce.Msg)
			}
			return fieldErr(p, "sceneformat: %s %s: %s", where, ScriptComponentName, ce.Msg)
		}
		return fieldErr(p, "sceneformat: %s %s: %v", where, ScriptComponentName, err)
	}
	return nil
}

func validateScriptComponents(doc *SceneDoc, skipObjectComponents bool) error {
	if doc == nil {
		return nil
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if raw, has := comps[ScriptComponentName]; has {
				if err := validateScriptMap(id, raw, []string{"overrides", id, "components", ScriptComponentName}, fmt.Sprintf("override %q", id)); err != nil {
					return err
				}
			}
		}
	}
	var visit func(layerName string, base []string, objs []ObjectDoc) error
	visit = func(layerName string, base []string, objs []ObjectDoc) error {
		for i := range objs {
			o := &objs[i]
			op := append(base, smallItoa(i))
			if !skipObjectComponents && o.Components != nil {
				if raw, has := o.Components[ScriptComponentName]; has {
					where := fmt.Sprintf("layer %q object %q", layerName, o.ID)
					if err := validateScriptMap(o.ID, raw, at(op, "components", ScriptComponentName), where); err != nil {
						return err
					}
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if raw, has := comps[ScriptComponentName]; has {
						where := fmt.Sprintf("layer %q object %q override %q", layerName, o.ID, id)
						if err := validateScriptMap(o.ID+"/"+id, raw, at(op, "overrides", id, "components", ScriptComponentName), where); err != nil {
							return err
						}
					}
				}
			}
			if len(o.Children) > 0 {
				if err := visit(layerName, append(op, "children"), o.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := visit(l.Name, []string{"layers", smallItoa(li), "objects"}, l.Objects); err != nil {
			return err
		}
	}
	return nil
}

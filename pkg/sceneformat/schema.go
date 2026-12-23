package sceneformat

import (
	"fmt"
	"reflect"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"
)

// ComponentTypeSchema returns a draft-07 JSON Schema for a single component mapping of type t. Every FieldKind is mapped to its JSON Schema representation, along with each field's description, default (when set), numeric bounds and string enum. Unknown field keys are refused.
func ComponentTypeSchema(t ComponentType) *jsonschema.Schema {
	props := make([]jsonschema.Property, 0, len(t.Fields))
	for _, f := range t.Fields {
		fs := fieldSchema(f)
		if t.Name == PathAgentComponentName && (f.Name == "areaCosts" || f.Name == "areaEnterCosts") {
			fs.AdditionalProperties = &jsonschema.Schema{
				Types:   []jsonschema.Type{jsonschema.TypeNumber},
				Minimum: Float64(0),
			}
		}
		if t.Name == GLTFAnimationComponentName && f.Name == "clip" {
			minLen := 1
			minItems := 1
			fs = &jsonschema.Schema{
				Description: f.Doc,
				OneOf: []*jsonschema.Schema{
					{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen},
					{
						Types:    []jsonschema.Type{jsonschema.TypeArray},
						MinItems: &minItems,
						Items:    &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen},
					},
				},
			}
		}
		props = append(props, jsonschema.Property{Name: f.Name, Schema: fs})
	}
	return &jsonschema.Schema{
		Description:          t.Doc,
		Types:                []jsonschema.Type{jsonschema.TypeObject},
		Properties:           props,
		AdditionalProperties: jsonschema.False(),
	}
}

// JSONSchema returns the schema of a scene's components map for r's types, in Names order. When r is non-nil, unregistered component names are refused; when r is nil, any component mapping is accepted.
func (r *ComponentRegistry) JSONSchema() *jsonschema.Schema {
	if r == nil {
		return &jsonschema.Schema{
			Types:                []jsonschema.Type{jsonschema.TypeObject},
			AdditionalProperties: &jsonschema.Schema{},
		}
	}
	names := r.Names()
	props := make([]jsonschema.Property, 0, len(names))
	for _, name := range names {
		props = append(props, jsonschema.Property{
			Name:   name,
			Schema: ComponentTypeSchema(*r.types[name]),
		})
	}
	return &jsonschema.Schema{
		Types:                []jsonschema.Type{jsonschema.TypeObject},
		Properties:           props,
		AdditionalProperties: jsonschema.False(),
	}
}

// SceneSchema returns a draft-07 JSON Schema for scene YAML files (versions MinVersion through CurrentVersion) whose objects' components are checked against reg. When reg is non-nil, ObjectDoc.components and ObjectOverride.components reference reg.JSONSchema(), refusing unregistered component names and validating every registered field. When reg is nil, built-in scene components are typed while any custom component mapping remains allowed.
func SceneSchema(reg *ComponentRegistry) (*jsonschema.Schema, error) {
	s, err := jsonschema.Reflect(reflect.TypeFor[SceneDoc](), jsonschema.Options{
		Title: "NSGo game scene",
		Docs:  schemadocs.Docs("sceneformat"),
		Types: map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[time.Duration](): {Types: []jsonschema.Type{jsonschema.TypeString, jsonschema.TypeInteger}},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("sceneformat: scene schema: %w", err)
	}
	if v := s.Property("version"); v != nil {
		v.Minimum = Float64(float64(MinVersion))
		v.Maximum = Float64(float64(CurrentVersion))
	}
	if conn := s.Definitions["ConnectionDoc"]; conn != nil {
		if args := conn.Property("args"); args != nil {
			args.AdditionalProperties = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
		}
	}
	if ssao := s.Definitions["SSAODoc"]; ssao != nil {
		if samples := ssao.Property("samples"); samples != nil {
			*samples = jsonschema.Schema{
				Description: samples.Description,
				OneOf: []*jsonschema.Schema{
					{Types: []jsonschema.Type{jsonschema.TypeInteger}, Const: 0},
					{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: Float64(4), Maximum: Float64(16)},
				},
			}
		}
	}
	var compSchema *jsonschema.Schema
	if reg != nil {
		compSchema = reg.JSONSchema()
	} else {
		compSchema = builtinComponentsSchema()
	}
	if s.Definitions == nil {
		s.Definitions = make(map[string]*jsonschema.Schema)
	}
	s.Definitions["Components"] = compSchema
	for _, defName := range []string{"ObjectDoc", "ObjectOverride"} {
		if def := s.Definitions[defName]; def != nil {
			if comps := def.Property("components"); comps != nil {
				ref := jsonschema.Schema{Ref: "#/definitions/Components"}
				if comps.Description != "" {
					// A $ref ignores its sibling keywords, so the field's description goes beside it in an allOf, as Reflect writes a described $ref.
					ref = jsonschema.Schema{Description: comps.Description, AllOf: []*jsonschema.Schema{{Ref: ref.Ref}}}
				}
				*comps = ref
			}
			if lims := def.Property("limits"); lims != nil {
				*lims = *TransformLimitsSchema(lims.Description, "#/definitions/TransformLimit")
			}
		}
	}
	return s, nil
}

// builtinComponentsSchema returns the components schema used by SceneSchema(nil): built-in physics, skeletal, 2D nav-region, 2D mesh sprite, smart-object, 2D motion behavior, sound, 2D path, and input-driven controller components are typed, and additionalProperties allows any project-defined component.
func builtinComponentsSchema() *jsonschema.Schema {
	reg := PhysicsComponentRegistry()
	_ = RegisterSkeletalComponent(reg)
	_ = RegisterNavRegion2DComponent(reg)
	_ = RegisterNavObstacle2DComponent(reg)
	_ = RegisterNavLink(reg)
	_ = RegisterMesh2DComponents(reg)
	_ = RegisterSpriteComponents(reg)
	_ = RegisterSmartObjectComponent(reg)
	_ = RegisterBehaviorComponents(reg)
	_ = RegisterSoundComponent(reg)
	_ = RegisterAudioListener2DComponent(reg)
	_ = RegisterPath2DComponents(reg)
	_ = RegisterInputBehaviorComponents(reg)
	_ = RegisterVCamComponents(reg)
	_ = RegisterMapEventComponent(reg)
	_ = RegisterScriptComponent(reg)
	_ = RegisterOnScreen(reg)
	_ = RegisterRemoteTransform2DComponent(reg)
	_ = RegisterGLTFAnimationComponent(reg)
	s := reg.JSONSchema()
	s.AdditionalProperties = &jsonschema.Schema{}
	return s
}

func fieldSchema(f Field) *jsonschema.Schema {
	fs := &jsonschema.Schema{
		Description: f.Doc,
		Default:     schemaDefault(f),
	}
	switch f.Kind {
	case FieldBool:
		fs.Types = []jsonschema.Type{jsonschema.TypeBoolean}
	case FieldInt:
		fs.Types = []jsonschema.Type{jsonschema.TypeInteger}
		fs.Minimum = cloneFloatPtr(f.Min)
		fs.Maximum = cloneFloatPtr(f.Max)
		fs.ExclusiveMinimum = cloneFloatPtr(f.ExclusiveMin)
	case FieldFloat:
		fs.Types = []jsonschema.Type{jsonschema.TypeNumber}
		fs.Minimum = cloneFloatPtr(f.Min)
		fs.Maximum = cloneFloatPtr(f.Max)
		fs.ExclusiveMinimum = cloneFloatPtr(f.ExclusiveMin)
	case FieldString:
		fs.Types = []jsonschema.Type{jsonschema.TypeString}
		if len(f.Enum) > 0 {
			fs.Enum = make([]any, len(f.Enum))
			for i, v := range f.Enum {
				fs.Enum[i] = v
			}
		}
	case FieldStringList:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		item := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}}
		if len(f.Enum) > 0 {
			item.Enum = make([]any, len(f.Enum))
			for i, v := range f.Enum {
				item.Enum[i] = v
			}
		}
		fs.Items = item
	case FieldPointList:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		two := 2
		fs.Items = &jsonschema.Schema{
			Types:    []jsonschema.Type{jsonschema.TypeArray},
			MinItems: &two,
			MaxItems: &two,
			Items:    &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}},
		}
	case FieldPoint:
		fs.Types = []jsonschema.Type{jsonschema.TypeObject}
		fs.Properties = pointProperties()
		fs.AdditionalProperties = jsonschema.False()
	case FieldRect:
		fs.Types = []jsonschema.Type{jsonschema.TypeObject}
		fs.Properties = rectProperties()
		fs.AdditionalProperties = jsonschema.False()
	case FieldCircle:
		fs.Types = []jsonschema.Type{jsonschema.TypeObject}
		fs.Properties = circleProperties()
		fs.AdditionalProperties = jsonschema.False()
	case FieldPolygon:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{
			Types:                []jsonschema.Type{jsonschema.TypeObject},
			Properties:           pointProperties(),
			AdditionalProperties: jsonschema.False(),
		}
	case FieldSmartSlots:
		two := 2
		minLen := 1
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeObject},
			Properties: []jsonschema.Property{
				{Name: "id", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen, Description: "Slot identifier unique within this smart object."}},
				{Name: "offset", Schema: &jsonschema.Schema{
					Types:       []jsonschema.Type{jsonschema.TypeArray},
					MinItems:    &two,
					MaxItems:    &two,
					Items:       &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}},
					Description: "Local [x, y] slot offset from the object origin.",
				}},
				{Name: "offsetZ", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}, Description: "Optional local Z offset for 3D smart objects."}},
				{Name: "facing", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}, Description: "Local facing angle in radians (0 = +X, pi/2 = +Y), added to object rotation."}},
				{Name: "tags", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}}, Description: "Optional slot-level gameplay activity tags."}},
				{Name: "behavior", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, Description: "Behavior name interpreted by the game or behavior-tree action."}},
				{Name: "params", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: &jsonschema.Schema{}, Description: "Optional behavior parameters passed to the game or behavior-tree action."}},
			},
			Required:             []string{"id"},
			AdditionalProperties: jsonschema.False(),
		}
	case FieldBezierPoints:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{
			Types:                []jsonschema.Type{jsonschema.TypeObject},
			Properties:           pathPoint2DProperties(),
			AdditionalProperties: jsonschema.False(),
		}
	case FieldEventPages:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = eventPageSchema()
	case FieldColor:
		fs.Types = []jsonschema.Type{jsonschema.TypeString}
		fs.Description = appendFormatNote(f.Doc, "CSS color, such as #rrggbb, #rrggbbaa or rgba(r, g, b, a).")
	case FieldObject:
		fs.Types = []jsonschema.Type{jsonschema.TypeString}
		fs.Description = appendFormatNote(f.Doc, "Object ID in the same scene (relative ID inside an instanced scene).")
	case FieldScene:
		fs.Types = []jsonschema.Type{jsonschema.TypeString}
		fs.Description = appendFormatNote(f.Doc, "Project-relative path to a .scene.yaml file.")
	case FieldResource:
		fs.Types = []jsonschema.Type{jsonschema.TypeString}
		note := "Project-relative path to a resource file."
		if f.ResourceKind != "" {
			note = fmt.Sprintf("Project-relative path to a %s resource file.", f.ResourceKind)
		}
		fs.Description = appendFormatNote(f.Doc, note)
	case FieldJointAxes:
		three := 3
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.MinItems = &three
		fs.MaxItems = &three
		fs.Items = jointAxisSchema()
	case FieldVec3:
		three := 3
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.MinItems = &three
		fs.MaxItems = &three
		fs.Items = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}}
	case FieldColliderShapes3D:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = ComponentTypeSchema(colliderShape3DType())
	case FieldVec3List:
		three := 3
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{
			Types:    []jsonschema.Type{jsonschema.TypeArray},
			MinItems: &three,
			MaxItems: &three,
			Items:    &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}},
		}
	case FieldFloatList:
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}}
	case FieldPointRings:
		two := 2
		fs.Types = []jsonschema.Type{jsonschema.TypeArray}
		fs.Items = &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeArray},
			Items: &jsonschema.Schema{
				Types:    []jsonschema.Type{jsonschema.TypeArray},
				MinItems: &two,
				MaxItems: &two,
				Items:    &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}},
			},
		}
	case FieldMap:
		fs.Types = []jsonschema.Type{jsonschema.TypeObject}
		fs.AdditionalProperties = &jsonschema.Schema{}
	}
	return fs
}

func appendFormatNote(doc, note string) string {
	if doc == "" {
		return note
	}
	return doc + " (" + note + ")"
}

func pointProperties() []jsonschema.Property {
	return []jsonschema.Property{
		{Name: "x", Schema: &jsonschema.Schema{Description: "Horizontal coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "y", Schema: &jsonschema.Schema{Description: "Vertical coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
	}
}

func rectProperties() []jsonschema.Property {
	return []jsonschema.Property{
		{Name: "x", Schema: &jsonschema.Schema{Description: "Left edge coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "y", Schema: &jsonschema.Schema{Description: "Top edge coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "width", Schema: &jsonschema.Schema{Description: "Horizontal extent in object-local space (non-negative).", Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: Float64(0)}},
		{Name: "height", Schema: &jsonschema.Schema{Description: "Vertical extent in object-local space (non-negative).", Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: Float64(0)}},
	}
}

func circleProperties() []jsonschema.Property {
	return []jsonschema.Property{
		{Name: "x", Schema: &jsonschema.Schema{Description: "Horizontal center coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "y", Schema: &jsonschema.Schema{Description: "Vertical center coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "radius", Schema: &jsonschema.Schema{Description: "Circle radius in object-local space (non-negative).", Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: Float64(0)}},
	}
}

func cloneFloatPtr(p *float64) *float64 {
	if p == nil {
		return nil
	}
	return Float64(*p)
}

func schemaDefault(f Field) any {
	if f.Default == nil {
		return nil
	}
	norm, msg := f.check(f.Default)
	if msg != "" {
		return nil
	}
	switch v := norm.(type) {
	case string:
		if v == "" && (f.Kind == FieldObject || f.Kind == FieldScene || f.Kind == FieldResource) {
			return nil
		}
		return v
	case float64:
		return normZero64(v)
	case []string:
		if len(v) == 0 {
			return nil
		}
		return v
	case [][2]float64:
		if len(v) == 0 {
			return nil
		}
		out := make([][2]float64, len(v))
		for i, pt := range v {
			out[i] = [2]float64{normZero64(pt[0]), normZero64(pt[1])}
		}
		return out
	case []Point:
		if len(v) == 0 {
			return nil
		}
		return v
	case []SmartSlotDoc:
		if len(v) == 0 {
			return nil
		}
		return v
	case []PathPoint2D:
		if len(v) == 0 {
			return nil
		}
		return v
	case []JointAxisDoc:
		if len(v) == 0 {
			return nil
		}
		return v
	case []map[string]any:
		if len(v) == 0 {
			return nil
		}
		return v
	case [3]float64:
		return [3]float64{normZero64(v[0]), normZero64(v[1]), normZero64(v[2])}
	case [][3]float64:
		if len(v) == 0 {
			return nil
		}
		out := make([][3]float64, len(v))
		for i, pt := range v {
			out[i] = [3]float64{normZero64(pt[0]), normZero64(pt[1]), normZero64(pt[2])}
		}
		return out
	case []float64:
		if len(v) == 0 {
			return nil
		}
		out := make([]float64, len(v))
		for i, n := range v {
			out[i] = normZero64(n)
		}
		return out
	case [][][2]float64:
		if len(v) == 0 {
			return nil
		}
		out := make([][][2]float64, len(v))
		for i, ring := range v {
			r := make([][2]float64, len(ring))
			for j, pt := range ring {
				r[j] = [2]float64{normZero64(pt[0]), normZero64(pt[1])}
			}
			out[i] = r
		}
		return out
	case map[string]any:
		if len(v) == 0 {
			return nil
		}
		return v
	default:
		return norm
	}
}

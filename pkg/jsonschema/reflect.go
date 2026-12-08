package jsonschema

import (
	"encoding"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// Field says how a loader reads one Go struct field: the key it is written under, whether it is skipped, and whether its fields are read as if they were the parent's.
type Field struct {
	// Name is the key the field is written under.
	Name string
	// Skip leaves the field out of the schema, as a `yaml:"-"` tag does.
	Skip bool
	// Inline merges the fields of a struct-typed field into its parent, as a `yaml:",inline"` tag does.
	Inline bool
}

// Options configures Reflect.
type Options struct {
	// ID is the $id URI the schema is published at; empty omits it.
	ID string
	// Title is the root schema's title; empty omits it.
	Title string
	// Description is the root schema's description; empty uses Docs for the root type.
	Description string
	// FieldName maps a struct field to the key its loader reads; nil uses YAMLField.
	FieldName func(reflect.StructField) Field
	// Docs maps a Go type's name ("SceneDoc") or a type's field ("SceneDoc.Name") to the description written for it, as pkg/jsonschema/sourcedocs.PackageDocs reads them from a package's doc comments.
	Docs map[string]string
	// Types overrides the schema of a Go type wherever it appears, for types a loader reads in a form their kind does not say, such as a time.Duration written "1.5s". Each use gets its own copy.
	Types map[reflect.Type]*Schema
	// AllowUnknown leaves additionalProperties unset on struct schemas, for loaders that ignore keys they do not know; by default unknown keys are refused, as a decoder with KnownFields(true) does.
	AllowUnknown bool
	// FirstFieldWins keeps the first field written under a key and leaves out later ones, for loaders that bind each key to the first field claiming it, such as datatable's CSV and JSON loaders; by default two fields under one key are an error.
	FirstFieldWins bool
}

// YAMLField maps a struct field the way go.yaml.in/yaml/v3 does: the first part of its `yaml` tag names it, "-" skips it, ",inline" merges it, and an untagged field is named by its Go name in lower case.
func YAMLField(f reflect.StructField) Field {
	tag, ok := f.Tag.Lookup("yaml")
	if !ok {
		return Field{Name: strings.ToLower(f.Name)}
	}
	if tag == "-" {
		return Field{Skip: true}
	}
	name, opts, _ := strings.Cut(tag, ",")
	inline := false
	for opt := range strings.SplitSeq(opts, ",") {
		if opt == "inline" {
			inline = true
		}
	}
	if name == "" {
		name = strings.ToLower(f.Name)
	}
	return Field{Name: name, Inline: inline}
}

// Reflect builds the schema of values of type t as a loader with opts reads them:
//
//   - a struct is an object whose properties are its exported fields, named by opts.FieldName, with unknown keys refused unless opts.AllowUnknown; a struct other than the root is written once under definitions and referenced by $ref;
//   - a pointer is the schema of what it points to;
//   - a type implementing encoding.TextMarshaler or encoding.TextUnmarshaler is a string;
//   - a slice or array is an array of its elements' schema;
//   - a map with string keys is an object whose values all have the map's element schema;
//   - strings, booleans, integers and floats map to their JSON types, integers and float32 bounded by the range their Go type holds, and an interface accepts any value.
//
// A field's `schema` struct tag adds what its Go type cannot say, as comma-separated entries parsed by ParseTag: required, const=V, enum=A|B|C, minimum=N, maximum=N, exclusiveMinimum=N, exclusiveMaximum=N, minLength=N, minItems=N and maxItems=N, where const and enum values are read as the field's type. Channels, functions, complex numbers and maps with keys other than strings are refused.
func Reflect(t reflect.Type, opts Options) (*Schema, error) {
	if t == nil {
		return nil, fmt.Errorf("jsonschema: nil type")
	}
	if opts.FieldName == nil {
		opts.FieldName = YAMLField
	}
	r := &reflector{opts: opts, root: deref(t), defs: map[string]*Schema{}, names: map[string]reflect.Type{}}
	var root *Schema
	var err error
	if r.root.Kind() == reflect.Struct && r.override(r.root) == nil && !isTextType(r.root) {
		root, err = r.structSchema(r.root)
	} else {
		root, err = r.schema(t)
	}
	if err != nil {
		return nil, err
	}
	root.Schema = Draft07
	root.ID = opts.ID
	root.Title = opts.Title
	if opts.Description != "" {
		root.Description = opts.Description
	}
	if len(r.defs) > 0 {
		root.Definitions = r.defs
	}
	return root, nil
}

type reflector struct {
	opts  Options
	root  reflect.Type
	defs  map[string]*Schema
	names map[string]reflect.Type
}

func deref(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

var (
	textMarshalerType   = reflect.TypeFor[encoding.TextMarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

func isTextType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if t.Implements(textMarshalerType) || t.Implements(textUnmarshalerType) {
		return true
	}
	if t.Kind() != reflect.Pointer {
		pt := reflect.PointerTo(t)
		if pt.Implements(textMarshalerType) || pt.Implements(textUnmarshalerType) {
			return true
		}
	}
	return false
}

func (r *reflector) override(t reflect.Type) *Schema {
	s, ok := r.opts.Types[t]
	if !ok {
		return nil
	}
	return s.clone()
}

func (r *reflector) schema(t reflect.Type) (*Schema, error) {
	if s := r.override(t); s != nil {
		return s, nil
	}
	if t.Kind() == reflect.Pointer {
		return r.schema(t.Elem())
	}
	if isTextType(t) {
		return &Schema{Types: []Type{TypeString}}, nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Types: []Type{TypeBoolean}}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		lo, hi := intRange(t.Kind())
		return &Schema{Types: []Type{TypeInteger}, Minimum: &lo, Maximum: &hi}, nil
	case reflect.Float32:
		// yaml.v3 stores a value beyond float32's range as an infinity, which a loader checking for finite numbers then refuses.
		lo, hi := -float64(math.MaxFloat32), float64(math.MaxFloat32)
		return &Schema{Types: []Type{TypeNumber}, Minimum: &lo, Maximum: &hi}, nil
	case reflect.Float64:
		return &Schema{Types: []Type{TypeNumber}}, nil
	case reflect.String:
		return &Schema{Types: []Type{TypeString}}, nil
	case reflect.Interface:
		return &Schema{}, nil
	case reflect.Slice, reflect.Array:
		items, err := r.schema(t.Elem())
		if err != nil {
			return nil, err
		}
		return &Schema{Types: []Type{TypeArray}, Items: items}, nil
	case reflect.Map:
		if t.Key().Kind() != reflect.String && !t.Key().Implements(textMarshalerType) {
			return nil, fmt.Errorf("jsonschema: map %v has keys that are not strings", t)
		}
		values, err := r.schema(t.Elem())
		if err != nil {
			return nil, err
		}
		return &Schema{Types: []Type{TypeObject}, AdditionalProperties: values}, nil
	case reflect.Struct:
		return r.structRef(t)
	default:
		return nil, fmt.Errorf("jsonschema: type %v (%v) has no JSON form", t, t.Kind())
	}
}

// intRange returns the bounds of an integer kind, so a schema refuses a value its loader cannot store. int, uint and uintptr take their 64-bit bounds, so a schema is the same whichever platform generates it. The bounds are float64, so the 64-bit ones round to 2^63 and 2^64, written 9223372036854776000 and 18446744073709552000.
func intRange(k reflect.Kind) (lo, hi float64) {
	switch k {
	case reflect.Int8:
		return math.MinInt8, math.MaxInt8
	case reflect.Int16:
		return math.MinInt16, math.MaxInt16
	case reflect.Int32:
		return math.MinInt32, math.MaxInt32
	case reflect.Int, reflect.Int64:
		return math.MinInt64, math.MaxInt64
	case reflect.Uint8:
		return 0, math.MaxUint8
	case reflect.Uint16:
		return 0, math.MaxUint16
	case reflect.Uint32:
		return 0, math.MaxUint32
	default:
		return 0, math.MaxUint64
	}
}

// structRef returns a $ref to t's definition, building the definition the first time t is seen.
func (r *reflector) structRef(t reflect.Type) (*Schema, error) {
	if t == r.root {
		return &Schema{Ref: "#"}, nil
	}
	name := t.Name()
	if name == "" {
		return r.structSchema(t)
	}
	if prev, ok := r.names[name]; ok {
		if prev != t {
			return nil, fmt.Errorf("jsonschema: types %v and %v share the definition name %q", prev, t, name)
		}
		return &Schema{Ref: "#/definitions/" + name}, nil
	}
	r.names[name] = t
	// Reserve the name before building, so a type that refers to itself gets a $ref instead of recursing.
	r.defs[name] = nil
	s, err := r.structSchema(t)
	if err != nil {
		return nil, err
	}
	r.defs[name] = s
	return &Schema{Ref: "#/definitions/" + name}, nil
}

func (r *reflector) structSchema(t reflect.Type) (*Schema, error) {
	s := &Schema{Types: []Type{TypeObject}}
	if t.Name() != "" {
		s.Description = r.opts.Docs[t.Name()]
	}
	if err := r.addFields(s, t, map[string]bool{}); err != nil {
		return nil, err
	}
	if !r.opts.AllowUnknown {
		s.AdditionalProperties = False()
	}
	return s, nil
}

func (r *reflector) addFields(s *Schema, t reflect.Type, seen map[string]bool) error {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() && !(f.Anonymous && deref(f.Type).Kind() == reflect.Struct) {
			continue
		}
		info := r.opts.FieldName(f)
		if info.Skip {
			continue
		}
		if info.Inline {
			inner := deref(f.Type)
			if inner.Kind() != reflect.Struct {
				return fmt.Errorf("jsonschema: %v.%s is inline but is not a struct", t, f.Name)
			}
			if err := r.addFields(s, inner, seen); err != nil {
				return err
			}
			continue
		}
		if !f.IsExported() {
			continue
		}
		if seen[info.Name] {
			if r.opts.FirstFieldWins {
				continue
			}
			return fmt.Errorf("jsonschema: %v has two fields named %q", t, info.Name)
		}
		seen[info.Name] = true
		fs, err := r.schema(f.Type)
		if err != nil {
			return fmt.Errorf("jsonschema: %v.%s: %w", t, f.Name, err)
		}
		required, err := applyTag(fs, f)
		if err != nil {
			return fmt.Errorf("jsonschema: %v.%s: %w", t, f.Name, err)
		}
		if doc := r.opts.Docs[t.Name()+"."+f.Name]; doc != "" && t.Name() != "" {
			if fs.Ref != "" {
				// draft-07 ignores keywords beside $ref, so the field's description wraps the reference.
				fs = &Schema{Description: doc, AllOf: []*Schema{fs}}
			} else {
				fs.Description = doc
			}
		}
		s.Properties = append(s.Properties, Property{Name: info.Name, Schema: fs})
		if required {
			s.Required = append(s.Required, info.Name)
		}
	}
	return nil
}

// Tag holds the constraints parsed from a struct field's `schema` tag.
type Tag struct {
	// Required reports whether the tag marks the field required.
	Required bool
	// Const, when non-nil, is the only allowed value, parsed as the field's type.
	Const any
	// Enum, when non-empty, lists the allowed values, parsed as the field's type.
	Enum []any
	// Minimum and Maximum bound a number inclusively.
	Minimum, Maximum *float64
	// ExclusiveMinimum and ExclusiveMaximum bound a number exclusively.
	ExclusiveMinimum, ExclusiveMaximum *float64
	// MinLength is the fewest characters (Unicode code points) a string may have.
	MinLength *int
	// MinItems is the fewest elements an array or slice may have.
	MinItems *int
	// MaxItems is the most elements an array or slice may have.
	MaxItems *int
}

// ParseTag parses the constraints in f's `schema` struct tag:
// required, const=V, enum=A|B|C, minimum=N, maximum=N, exclusiveMinimum=N,
// exclusiveMaximum=N, minLength=N, minItems=N and maxItems=N.
// Const and enum values are parsed as f's dereferenced type (or as strings for
// types implementing encoding.TextMarshaler or encoding.TextUnmarshaler).
// A field with no `schema` tag returns the zero Tag and a nil error.
func ParseTag(f reflect.StructField) (Tag, error) {
	raw, ok := f.Tag.Lookup("schema")
	if !ok || raw == "" {
		return Tag{}, nil
	}
	base := deref(f.Type)
	var out Tag
	for entry := range strings.SplitSeq(raw, ",") {
		key, value, hasValue := strings.Cut(strings.TrimSpace(entry), "=")
		switch key {
		case "required":
			if hasValue {
				return Tag{}, fmt.Errorf("schema tag %q takes no value", key)
			}
			out.Required = true
		case "const":
			if !hasValue {
				return Tag{}, fmt.Errorf("schema tag %q requires a value", key)
			}
			v, err := parseTagValue(base, value)
			if err != nil {
				return Tag{}, fmt.Errorf("schema tag const: %w", err)
			}
			out.Const = v
		case "enum":
			if !hasValue {
				return Tag{}, fmt.Errorf("schema tag %q requires a value", key)
			}
			for item := range strings.SplitSeq(value, "|") {
				v, err := parseTagValue(base, item)
				if err != nil {
					return Tag{}, fmt.Errorf("schema tag enum: %w", err)
				}
				out.Enum = append(out.Enum, v)
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum":
			if !hasValue {
				return Tag{}, fmt.Errorf("schema tag %q requires a value", key)
			}
			n, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return Tag{}, fmt.Errorf("schema tag %s: %w", key, err)
			}
			if math.IsNaN(n) || math.IsInf(n, 0) {
				return Tag{}, fmt.Errorf("schema tag %s=%q must be a finite number", key, value)
			}
			switch key {
			case "minimum":
				out.Minimum = &n
			case "maximum":
				out.Maximum = &n
			case "exclusiveMinimum":
				out.ExclusiveMinimum = &n
			default:
				out.ExclusiveMaximum = &n
			}
		case "minLength", "minItems", "maxItems":
			if !hasValue {
				return Tag{}, fmt.Errorf("schema tag %q requires a value", key)
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return Tag{}, fmt.Errorf("schema tag %s=%q is not a non-negative integer", key, value)
			}
			switch key {
			case "minLength":
				out.MinLength = &n
			case "minItems":
				out.MinItems = &n
			default:
				out.MaxItems = &n
			}
		default:
			return Tag{}, fmt.Errorf("unknown schema tag entry %q", entry)
		}
	}
	return out, nil
}

// applyTag adds the constraints of f's `schema` tag to s and reports whether the tag marks f required.
func applyTag(s *Schema, f reflect.StructField) (required bool, err error) {
	tag, err := ParseTag(f)
	if err != nil {
		return false, err
	}
	if tag.Const != nil {
		s.Const = tag.Const
	}
	if len(tag.Enum) > 0 {
		s.Enum = append(s.Enum, tag.Enum...)
	}
	bounded := false
	if tag.Minimum != nil {
		s.Minimum = tag.Minimum
		bounded = true
	}
	if tag.Maximum != nil {
		s.Maximum = tag.Maximum
		bounded = true
	}
	if tag.ExclusiveMinimum != nil {
		s.ExclusiveMinimum = tag.ExclusiveMinimum
		bounded = true
	}
	if tag.ExclusiveMaximum != nil {
		s.ExclusiveMaximum = tag.ExclusiveMaximum
		bounded = true
	}
	if tag.MinLength != nil {
		s.MinLength = tag.MinLength
	}
	if tag.MinItems != nil {
		s.MinItems = tag.MinItems
	}
	if tag.MaxItems != nil {
		s.MaxItems = tag.MaxItems
	}
	if (s.Const != nil || len(s.Enum) > 0) && !bounded {
		// The allowed values already lie within the Go type's range, so its bounds would only repeat them.
		s.Minimum, s.Maximum = nil, nil
	}
	return tag.Required, nil
}

// parseTagValue reads a const or enum value from a schema tag as a value of type t.
func parseTagValue(t reflect.Type, raw string) (any, error) {
	if t == nil {
		return nil, fmt.Errorf("nil field type takes no const or enum value")
	}
	if isTextType(t) {
		return raw, nil
	}
	switch t.Kind() {
	case reflect.String:
		return raw, nil
	case reflect.Bool:
		return strconv.ParseBool(raw)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.ParseInt(raw, 10, 64)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return strconv.ParseUint(raw, 10, 64)
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("non-finite float %q", raw)
		}
		return n, nil
	default:
		return nil, fmt.Errorf("type %v takes no const or enum value", t)
	}
}

// clone returns a deep copy of s, so an override in Options.Types can be given a description per use without changing the others.
func (s *Schema) clone() *Schema {
	if s == nil {
		return nil
	}
	c := *s
	c.cache = nil
	c.Types = append([]Type(nil), s.Types...)
	c.Enum = append([]any(nil), s.Enum...)
	c.Items = s.Items.clone()
	c.AdditionalProperties = s.AdditionalProperties.clone()
	c.Required = append([]string(nil), s.Required...)
	if s.Properties != nil {
		c.Properties = make([]Property, len(s.Properties))
		for i, p := range s.Properties {
			c.Properties[i] = Property{Name: p.Name, Schema: p.Schema.clone()}
		}
	}
	if s.AllOf != nil {
		c.AllOf = make([]*Schema, len(s.AllOf))
		for i, sub := range s.AllOf {
			c.AllOf[i] = sub.clone()
		}
	}
	if s.Definitions != nil {
		c.Definitions = make(map[string]*Schema, len(s.Definitions))
		for k, v := range s.Definitions {
			c.Definitions[k] = v.clone()
		}
	}
	return &c
}

package cutscene

import (
	"fmt"
	"reflect"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"
)

// schemaV2Fields names the Go fields of Cutscene that version 2 added; the version 1 schema leaves them out, since Validate refuses them in a version 1 document.
var schemaV2Fields = map[string]bool{"Kind": true, "Scene": true, "Length": true, "BlendOut": true, "Tracks": true}

// scalarSchema allows the scalar values Validate takes in a map[string]any, which Reflect alone allows any value in.
func scalarSchema() *jsonschema.Schema {
	return &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean, jsonschema.TypeNumber, jsonschema.TypeString}}
}

// Schema returns the draft-07 JSON Schema of cutscene files of version (MinVersion or CurrentVersion), the schema published at SchemaURL or SchemaURLV2, for a tool to validate or describe a cutscene before it is played. It adds to the Go types the rules Validate enforces that they cannot say: a version 1 file requires source and refuses the timeline fields of version 2, and in version 2 a marker's args are scalars, a copy clip's location, rotation and scale masks are distinct x, y and z letters, and an ik clip sets pole or poleTarget, not both.
//
// An empty opts.ID or opts.Title, a nil opts.Docs and a nil opts.Types take the published schema's: the version's URL and title, this package's doc comments from schemadocs, and durations written as Go duration strings, so Schema(version, jsonschema.Options{}) is the published schema, field descriptions included, in a program built without the source tree. In a version 1 schema, opts.FieldName maps only the fields that version keeps.
func Schema(version int, opts jsonschema.Options) (*jsonschema.Schema, error) {
	var url, title string
	switch version {
	case MinVersion:
		url, title = SchemaURL, "NSGo game cutscene (version 1)"
	case CurrentVersion:
		url, title = SchemaURLV2, "NSGo game cutscene (version 2)"
	default:
		return nil, fmt.Errorf("cutscene: no schema for version %d; versions %d through %d have one", version, MinVersion, CurrentVersion)
	}
	if opts.ID == "" {
		opts.ID = url
	}
	if opts.Title == "" {
		opts.Title = title
	}
	if opts.Docs == nil {
		opts.Docs = schemadocs.Docs("cutscene")
	}
	if opts.Types == nil {
		opts.Types = map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[time.Duration](): {Types: []jsonschema.Type{jsonschema.TypeString, jsonschema.TypeInteger}},
			reflect.TypeFor[Duration]():      {Types: []jsonschema.Type{jsonschema.TypeString}},
		}
	}
	if version == MinVersion {
		fieldName := opts.FieldName
		if fieldName == nil {
			fieldName = jsonschema.YAMLField
		}
		opts.FieldName = func(f reflect.StructField) jsonschema.Field {
			if schemaV2Fields[f.Name] {
				return jsonschema.Field{Skip: true}
			}
			return fieldName(f)
		}
	}
	s, err := jsonschema.Reflect(reflect.TypeFor[Cutscene](), opts)
	if err != nil {
		return nil, fmt.Errorf("cutscene: version %d schema: %w", version, err)
	}
	v := s.Property("version")
	if v == nil {
		return nil, fmt.Errorf("cutscene: version %d schema has no version property", version)
	}
	// The one allowed value lies within the Go type's range, so the type's bounds would only repeat it.
	v.Const = int64(version)
	v.Minimum, v.Maximum = nil, nil
	if version == MinVersion {
		if !slices.Contains(s.Required, "source") {
			s.Required = append(s.Required, "source")
		}
		return s, nil
	}
	if marker := s.Definitions["Marker"]; marker != nil {
		if args := marker.Property("args"); args != nil {
			args.AdditionalProperties = scalarSchema()
		}
	}
	if clip := s.Definitions["Clip"]; clip != nil {
		// Copy clip axis masks accept empty or any combination of distinct lowercase x, y, z letters.
		const copyAxesPattern = "^(|x|y|z|xy|xz|yx|yz|zx|zy|xyz|xzy|yxz|yzx|zxy|zyx)$"
		for _, name := range []string{"location", "rotation", "scale"} {
			if prop := clip.Property(name); prop != nil {
				prop.Pattern = copyAxesPattern
			}
		}
		// An ik clip takes pole or poleTarget, never both. The schema has no "not", so the rule is written as exactly one of an empty schema, which every clip matches, and one requiring both fields, which only a clip with both also matches.
		clip.OneOf = []*jsonschema.Schema{{}, {Required: []string{"pole", "poleTarget"}}}
	}
	return s, nil
}

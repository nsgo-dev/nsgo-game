package inventory

import (
	"fmt"
	"maps"
	"reflect"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// SchemaURLV1 is where the JSON Schema of version 1 item catalogs (items only) is published. Catalog.Encode names it in a yaml-language-server comment on a version 1 catalog's first line.
const SchemaURLV1 = "https://nsgo.games/schemas/inventory.v1.json"

// SchemaURLV2 is where the JSON Schema of version 2 item catalogs, which add renamed and retired sections, is published. Catalog.Encode names it in a yaml-language-server comment on a version 2 catalog's first line.
const SchemaURLV2 = "https://nsgo.games/schemas/inventory.v2.json"

// SchemaURL returns the schema URL of a catalog of the given version, SchemaURLV1 for version 1 and SchemaURLV2 otherwise.
func SchemaURL(version int) string {
	if version == MinVersion {
		return SchemaURLV1
	}
	return SchemaURLV2
}

// SchemaComment returns the first line Catalog.Encode writes for a catalog of the given version: a YAML comment that points a YAML language server at SchemaURL. Parse ignores it like any other comment.
func SchemaComment(version int) string {
	return "# yaml-language-server: $schema=" + SchemaURL(version)
}

func reflectItemType() reflect.Type { return reflect.TypeOf(ItemDef{}) }

func schemaTypeOverrides(existing map[reflect.Type]*jsonschema.Schema) map[reflect.Type]*jsonschema.Schema {
	out := make(map[reflect.Type]*jsonschema.Schema, len(existing)+3)
	maps.Copy(out, existing)
	if _, ok := out[reflect.TypeFor[DataValue]()]; !ok {
		out[reflect.TypeFor[DataValue]()] = &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeNumber, jsonschema.TypeString},
		}
	}
	if _, ok := out[reflect.TypeFor[DataKind]()]; !ok {
		out[reflect.TypeFor[DataKind]()] = &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeString},
			Enum:  []any{string(DataNumber), string(DataString)},
		}
	}
	if _, ok := out[reflect.TypeFor[time.Duration]()]; !ok {
		out[reflect.TypeFor[time.Duration]()] = &jsonschema.Schema{
			Types: []jsonschema.Type{jsonschema.TypeString},
		}
	}
	return out
}

// Schema returns the draft-07 JSON Schema for an item catalog. The schema
// requires version 1 or 2 and rejects unknown top-level, item, data field, retired and refund fields.
func Schema(opts jsonschema.Options) (*jsonschema.Schema, error) {
	return catalogSchema(opts, &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Enum: []any{MinVersion, CurrentVersion}}, true, reflectItemType())
}

// SchemaForVersion returns the draft-07 JSON Schema for an item catalog of the given version, the format Catalog.Encode writes and Parse reads. A version 1 schema has no renamed or retired sections, which Parse refuses in a version 1 catalog, and each version is the only value the schema allows.
func SchemaForVersion(version int, opts jsonschema.Options) (*jsonschema.Schema, error) {
	if version != MinVersion && version != CurrentVersion {
		return nil, fmt.Errorf("inventory: no schema for item catalog version %d (want %d or %d)", version, MinVersion, CurrentVersion)
	}
	return catalogSchema(opts, &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Const: int64(version)}, version >= CurrentVersion, reflectItemType())
}

// catalogSchema builds a catalog schema whose version property is versionSchema, with the renamed and retired sections when updates is set.
func catalogSchema(opts jsonschema.Options, versionSchema *jsonschema.Schema, updates bool, itemType reflect.Type) (*jsonschema.Schema, error) {
	itemOpts := opts
	itemOpts.Types = schemaTypeOverrides(opts.Types)
	items, err := jsonschema.Reflect(itemType, itemOpts)
	if err != nil {
		return nil, err
	}
	stringSchema := func() *jsonschema.Schema { return &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}} }
	one := 1.0
	refund := &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "item", Schema: stringSchema()},
			{Name: "count", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &one}},
		},
		Required: []string{"item"}, AdditionalProperties: jsonschema.False(),
	}
	retirement := &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "id", Schema: stringSchema()},
			{Name: "replacement", Schema: stringSchema()},
			{Name: "refund", Schema: refund},
		},
		Required: []string{"id"}, AdditionalProperties: jsonschema.False(),
	}
	renamed := &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}, AdditionalProperties: stringSchema()}
	props := []jsonschema.Property{{Name: "version", Schema: versionSchema}}
	if updates {
		props = append(props,
			jsonschema.Property{Name: "renamed", Schema: renamed},
			jsonschema.Property{Name: "retired", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray, jsonschema.TypeNull}, Items: retirement}},
		)
	}
	props = append(props, jsonschema.Property{Name: "items", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray, jsonschema.TypeNull}, Items: items}})
	return &jsonschema.Schema{
		Schema:     jsonschema.Draft07,
		ID:         opts.ID,
		Title:      opts.Title,
		Types:      []jsonschema.Type{jsonschema.TypeObject},
		Properties: props,
		Required:   []string{"version"}, AdditionalProperties: jsonschema.False(), Definitions: items.Definitions,
	}, nil
}

// RecipeSchema returns the draft-07 JSON Schema for a version 1 crafting recipe book (RecipeBookDoc).
// The schema requires version 1 and rejects unknown top-level, recipe, input and output fields.
func RecipeSchema(opts jsonschema.Options) (*jsonschema.Schema, error) {
	recipeOpts := opts
	recipeOpts.Types = schemaTypeOverrides(opts.Types)
	s, err := jsonschema.Reflect(reflect.TypeFor[RecipeBookDoc](), recipeOpts)
	if err != nil {
		return nil, err
	}
	if s.Definitions != nil {
		if in := s.Definitions["Ingredient"]; in != nil {
			one := 1.0
			if countProp := in.Property("count"); countProp != nil {
				countProp.Minimum = &one
			}
		}
	}
	return s, nil
}

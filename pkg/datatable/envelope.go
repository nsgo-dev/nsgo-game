package datatable

import (
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// SchemaURL is where the JSON Schema of the YAML data table envelope is published. MarshalYAML names it in a yaml-language-server comment on a table's first line, so editors and AI tools validate and complete the document as it is written.
const SchemaURL = "https://nsgo.games/schemas/datatable.v1.json"

// SchemaComment is the first line MarshalYAML writes: a YAML comment that points a YAML language server at SchemaURL. LoadYAML ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// EnvelopeSchema returns the draft-07 JSON Schema of the YAML data table envelope, which MarshalYAML writes and LoadYAML reads: a mapping with a required version, which must equal FormatVersion, and rows, a list of mappings whose keys are a row type's columns, or null for a table with no rows; any other top-level key is refused.
//
// A table's columns come from the game's row type, which the envelope cannot know, so each row is an object with any keys. Schema[T] builds a schema that also checks and describes the columns of T's rows; a game writes one per table and names it in the file's first line in place of SchemaURL.
func EnvelopeSchema(opts jsonschema.Options) (*jsonschema.Schema, error) {
	return &jsonschema.Schema{
		Schema:      jsonschema.Draft07,
		ID:          opts.ID,
		Title:       opts.Title,
		Description: opts.Description,
		Types:       []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: yamlVersionKey, Schema: &jsonschema.Schema{
				Description: "The data table format version.",
				Types:       []jsonschema.Type{jsonschema.TypeInteger},
				Const:       int64(FormatVersion),
			}},
			{Name: yamlRowsKey, Schema: &jsonschema.Schema{
				Description: "The table's rows, each a mapping of column names to values.",
				Types:       []jsonschema.Type{jsonschema.TypeArray, jsonschema.TypeNull},
				Items:       &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeObject}},
			}},
		},
		Required:             []string{yamlVersionKey},
		AdditionalProperties: jsonschema.False(),
	}, nil
}

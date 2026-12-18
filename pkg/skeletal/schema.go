package skeletal

import (
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// SchemaURL is where the JSON Schema of version 1 skeletal rigs is published. Encode names it in a yaml-language-server comment on a rig's first line, so editors and AI tools validate and complete the file as it is written.
const SchemaURL = "https://nsgo.games/schemas/skeletal.v1.json"

// SchemaComment is the first line Encode writes: a YAML comment that points a YAML language server at SchemaURL. Load ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// Schema returns the draft-07 JSON Schema of version 1 skeletal rigs, the format Load reads and Encode writes, for an editor or AI tool to validate and complete a rig while it is written.
//
// The schema is reflected from the wire document Load decodes, whose fields and defaults the loader and encoder share, so its keys, types and descriptions match the format that is read and written. A rig written as JSON, which Load also accepts when it is valid YAML, validates against the same schema.
func Schema(opts jsonschema.Options) (*jsonschema.Schema, error) {
	return jsonschema.Reflect(reflect.TypeFor[rawSkeleton](), opts)
}

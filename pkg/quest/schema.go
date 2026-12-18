package quest

import (
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// SchemaURL is where the JSON Schema of version 1 quest books, with quests only, is published.
const SchemaURL = "https://nsgo.games/schemas/quest.v1.json"

// SchemaURLV2 is where the JSON Schema of version 2 quest books, with the renamed and retired sections, is published.
const SchemaURLV2 = "https://nsgo.games/schemas/quest.v2.json"

// SchemaURLFor returns the schema URL of a quest book of the given version, SchemaURLV2 for version 2 and SchemaURL for version 1.
func SchemaURLFor(version int) string {
	if version >= FormatVersion {
		return SchemaURLV2
	}
	return SchemaURL
}

// SchemaComment returns the first line Encode writes for a book of the given version: a YAML comment that points a YAML language server at its schema. Parse ignores it like any other comment.
func SchemaComment(version int) string {
	return "# yaml-language-server: $schema=" + SchemaURLFor(version)
}

// v1Field maps a Book field as jsonschema.YAMLField does, skipping the renamed and retired sections version 2 added, which Validate refuses in a version 1 book.
func v1Field(f reflect.StructField) jsonschema.Field {
	if f.Name == "Renamed" || f.Name == "Retired" {
		return jsonschema.Field{Skip: true}
	}
	return jsonschema.YAMLField(f)
}

// Schema returns the draft-07 JSON Schema of a quest book of the given version, the format Parse reads and Encode writes. A version 1 schema has no renamed or retired sections, which Parse refuses in a version 1 book, and both schemas restrict an objective's kind to the four kinds objectives accept.
func Schema(version int, opts jsonschema.Options) (*jsonschema.Schema, error) {
	if version == MinVersion {
		opts.FieldName = v1Field
	} else {
		opts.FieldName = nil
	}
	s, err := jsonschema.Reflect(reflect.TypeFor[Book](), opts)
	if err != nil {
		return nil, err
	}
	if obj := s.Definitions["Objective"]; obj != nil {
		if kind := obj.Property("kind"); kind != nil {
			kind.Enum = []any{string(KindCollect), string(KindReach), string(KindDefeat), string(KindTalk)}
		}
	}
	return s, nil
}

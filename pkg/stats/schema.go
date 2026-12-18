package stats

import (
	"fmt"
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

// SchemaURLV1 is where the JSON Schema of version 1 stats files is published. Encode names it in a yaml-language-server comment on a version 1 file's first line, so editors and AI tools validate and complete the file as it is written.
const SchemaURLV1 = "https://nsgo.games/schemas/stats.v1.json"

// SchemaURLV2 is where the JSON Schema of version 2 stats files, which add gameplay effect fields such as tags, requirement queries and stacking, is published. Encode names it in a yaml-language-server comment on a version 2 file's first line.
const SchemaURLV2 = "https://nsgo.games/schemas/stats.v2.json"

// SchemaURL returns the schema URL of a stats file of the given version, SchemaURLV1 for version 1 and SchemaURLV2 for version 2.
func SchemaURL(version int) string {
	if version == MinVersion {
		return SchemaURLV1
	}
	return SchemaURLV2
}

// SchemaComment returns the first line Encode writes for a file of the given version: a YAML comment that points a YAML language server at SchemaURL. Parse ignores it like any other comment.
func SchemaComment(version int) string {
	return "# yaml-language-server: $schema=" + SchemaURL(version)
}

// SchemaForVersion returns the draft-07 JSON Schema of a stats file of the given version, the format Encode writes and Parse reads for that version. Version 1 reflects the package's version 1 wire type, whose immuneTo is a flat tag list and which has none of the version 2 effect fields; version 2 reflects File.
func SchemaForVersion(version int, opts jsonschema.Options) (*jsonschema.Schema, error) {
	switch version {
	case MinVersion:
		return jsonschema.Reflect(reflect.TypeFor[v1File](), opts)
	case CurrentVersion:
		return jsonschema.Reflect(reflect.TypeFor[File](), opts)
	default:
		return nil, fmt.Errorf("stats: no schema for stats file version %d (want %d or %d)", version, MinVersion, CurrentVersion)
	}
}

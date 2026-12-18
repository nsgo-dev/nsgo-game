// Package schemadocs is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package schemadocs holds the doc comments of the packages whose YAML formats have published JSON Schemas, in the form jsonschema.Options.Docs takes, so a program built without the source tree, such as a shipped game or tool, builds those schemas with the same field descriptions as the published ones. tools/gameschema generates docs.json from the sources with sourcedocs.PackageDocs and fails its -check when the file is stale; reading the embedded copy keeps go/parser out of runtime builds (#2915).
package schemadocs

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// docsJSON is only read inside Docs and Packages, with no package-level initializer touching it, so the linker drops it from a program that never calls them, such as a game that links a format package only to load its files.
//
//go:embed docs.json
var docsJSON []byte

var (
	decodeOnce sync.Once
	// decoded holds each package's doc map from docsJSON, still encoded, once decodeOnce has run.
	decoded map[string]json.RawMessage
)

// packages returns docsJSON decoded into each package's still-encoded doc map.
func packages() map[string]json.RawMessage {
	decodeOnce.Do(func() {
		if err := json.Unmarshal(docsJSON, &decoded); err != nil {
			panic(fmt.Sprintf("schemadocs: embedded docs.json: %v", err))
		}
	})
	return decoded
}

// Docs returns the doc comments of the package pkg, named by its import path relative to github.com/nsgo-dev/nsgo-game/pkg (such as "cutscene", "sceneformat" or "tooling/playtest"), as sourcedocs.PackageDocs reads them: each type's comment under its name and each struct field's under "Type.Field". It returns nil for a package without a published schema. Each call returns a new map the caller may change.
func Docs(pkg string) map[string]string {
	raw, ok := packages()[pkg]
	if !ok {
		return nil
	}
	var docs map[string]string
	if err := json.Unmarshal(raw, &docs); err != nil {
		panic(fmt.Sprintf("schemadocs: embedded docs for %s: %v", pkg, err))
	}
	return docs
}

// Packages returns the packages Docs has doc comments for, sorted.
func Packages() []string {
	return slices.Sorted(maps.Keys(packages()))
}

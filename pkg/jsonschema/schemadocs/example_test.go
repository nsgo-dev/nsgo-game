package schemadocs_test

import (
	"fmt"
	"reflect"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// A program built without the source tree describes a schema's fields as the published schemas do.
func ExampleDocs() {
	s, err := jsonschema.Reflect(reflect.TypeFor[sceneformat.LayerDoc](), jsonschema.Options{Docs: schemadocs.Docs("sceneformat")})
	if err != nil {
		panic(err)
	}
	fmt.Println(s.Property("name").Description != "")
	// Output: true
}

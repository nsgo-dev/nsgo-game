package sourcedocs_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs"
)

func ExamplePackageDocs() {
	docs, err := sourcedocs.PackageDocs("testdata/docpkg")
	if err != nil {
		panic(err)
	}
	fmt.Println(docs["Point.Label"])
	// Output: Label names it.
}

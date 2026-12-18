package sourcedocs_test

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/sourcedocs"
)

func TestPackageDocs(t *testing.T) {
	docs, err := sourcedocs.PackageDocs("testdata/docpkg")
	if err != nil {
		t.Fatalf("PackageDocs: %v", err)
	}
	want := map[string]string{
		"Point":       "Point is a place.\n\nIt has two paragraphs.",
		"Point.X":     "X and Y are the coordinates, written on two lines.",
		"Point.Y":     "X and Y are the coordinates, written on two lines.",
		"Point.Label": "Label names it.",
		"Grouped":     "Grouped is declared in a group.",
	}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("PackageDocs =\n%q\nwant\n%q", docs, want)
	}
	if _, err := sourcedocs.PackageDocs("testdata/missing"); err == nil {
		t.Fatal("PackageDocs of a missing directory succeeded")
	}
}

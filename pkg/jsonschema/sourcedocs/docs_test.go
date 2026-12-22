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
	const channels = "R, G, and B are the channels; Alpha is the opacity, and Min/Max its range."
	want := map[string]string{
		"Point":       "Point is a place.\n\nIt has two paragraphs.",
		"Point.X":     "X and Y are the coordinates, written on two lines.",
		"Point.Y":     "X and Y are the coordinates, written on two lines.",
		"Point.Label": "Label names it.",
		"Grouped":     "Grouped is declared in a group.",
		// A name mentioned elsewhere than at the start of a clause, as Cap is, does not take the comment.
		"Limits":          "Limits pairs a cap with its fallback.",
		"Limits.Fallback": "Fallback, when positive, replaces Cap on the fallback path.",
		"Limits.R":        channels,
		"Limits.G":        channels,
		"Limits.B":        channels,
		"Limits.Alpha":    channels,
		"Limits.Min":      channels,
		"Limits.Max":      channels,
		"Limits.U":        "U, V, W hold the axes.",
		"Limits.V":        "U, V, W hold the axes.",
		"Limits.W":        "U, V, W hold the axes.",
	}
	if !reflect.DeepEqual(docs, want) {
		t.Fatalf("PackageDocs =\n%q\nwant\n%q", docs, want)
	}
	if _, err := sourcedocs.PackageDocs("testdata/missing"); err == nil {
		t.Fatal("PackageDocs of a missing directory succeeded")
	}
}

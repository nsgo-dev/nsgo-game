package sceneformat_test

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

const csgWasherScene = `version: 4
layers:
  - name: world
    objects:
      - id: washer
        csg:
          shape: polygon
          depth: 1
          points: [[-2, -2], [2, -2], [2, 2], [-2, 2]]
          holes:
            - [[-1, -1], [-1, 1], [1, 1], [1, -1]]
            - [[1.2, 1.2], [1.8, 1.2], [1.5, 1.8]]
`

// TestCSGPolygonHolesRoundTrip pins that holes survive Parse and Encode unchanged.
func TestCSGPolygonHolesRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(csgWasherScene))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Layers[0].Objects[0].CSG.Holes; len(got) != 2 || len(got[0]) != 4 || got[1][2] != [2]float32{1.5, 1.8} {
		t.Fatalf("Holes = %v", got)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	out2, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, out2) {
		t.Fatalf("Encode(Parse(Encode(doc))) differs:\n%s\nvs\n%s", out, out2)
	}
}

// TestCSGPolygonHoleRules pins that Parse refuses holes pkg/world3d/csg cannot build, at the hole point, the hole or the holes field at fault.
func TestCSGPolygonHoleRules(t *testing.T) {
	scene := func(csg string) string {
		return "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: x\n        csg: " + csg + "\n"
	}
	polygon := func(holes string) string {
		return scene("{shape: polygon, depth: 1, points: [[-2, -2], [2, -2], [2, 2], [-2, 2]], holes: " + holes + "}")
	}
	base := []string{"layers", "0", "objects", "0", "csg"}
	path := func(steps ...string) []string { return append(slices.Clone(base), steps...) }
	big := make([]string, 2045)
	for i := range big {
		big[i] = fmt.Sprintf("[%g, %g]", float64(i)/4000, float64(i%2)/4000)
	}
	for _, tc := range []struct {
		name    string
		yaml    string
		path    []string // nil: valid
		message string
	}{
		{"valid", polygon("[[[-1, -1], [-1, 1], [1, 1], [1, -1]]]"), nil, ""},
		{"point outside", polygon("[[[0, 0], [3, 0], [0, 1]]]"), path("holes", "0", "1"), "strictly inside"},
		{"point on the outline", polygon("[[[-2, 0], [0, -1], [0, 1]]]"), path("holes", "0", "0"), "strictly inside"},
		{"hole edge crosses a concave outline", scene("{shape: polygon, depth: 1, points: [[0, 0], [4, 0], [4, 4], [3, 4], [3, 1], [1, 1], [1, 4], [0, 4]], holes: [[[0.5, 2], [3.5, 2], [2, 3]]]}"), path("holes", "0", "2"), "strictly inside"},
		{"hole edge crosses the outline between inside points", scene("{shape: polygon, depth: 1, points: [[0, 0], [4, 0], [4, 4], [3, 4], [3, 1], [1, 1], [1, 4], [0, 4]], holes: [[[0.5, 2], [3.5, 2], [3.5, 3], [0.5, 3]]]}"), path("holes", "0"), "crosses or touches the outline"},
		{"self-intersecting", polygon("[[[-1.5, -1.5], [1.5, 0.5], [1.5, -1.5], [-1.5, -0.5]]]"), path("holes", "0"), "self-intersecting"},
		{"zero area", polygon("[[[-1, 0], [0, 0], [1, 0]]]"), path("holes", "0"), "zero area"},
		{"not finite", polygon("[[[-1, 0], [.nan, 0], [0, 1]]]"), path("holes", "0", "1"), "not finite"},
		{"holes overlap", polygon("[[[-1, -1], [0.5, -1], [0.5, 1], [-1, 1]], [[-0.5, -0.5], [1, -0.5], [1, 0.5], [-0.5, 0.5]]]"), path("holes", "1"), "hole 0"},
		{"holes touch", polygon("[[[-1, -1], [0, -1], [0, 1], [-1, 1]], [[0, -1], [1, -1], [1, 1], [0, 1]]]"), path("holes", "1"), "hole 0"},
		{"hole inside a hole", polygon("[[[-0.2, -0.2], [0.2, -0.2], [0.2, 0.2], [-0.2, 0.2]], [[-1, -1], [1, -1], [1, 1], [-1, 1]]]"), path("holes", "1"), "contains hole 0"},
		{"too many points", polygon("[[" + strings.Join(big, ", ") + "]]"), path("holes"), "max 2048"},
		{"broken outline is reported at points", scene("{shape: polygon, depth: 1, points: [[0, 0], [3, 2], [3, 0], [0, 1]], holes: [[[1, 0.5], [2, 0.5], [2, 1]]]}"), path("points"), "self-intersecting"},
		{"holes on a box", scene("{shape: box, size: [1, 1, 1], holes: [[[0, 0], [0.1, 0], [0, 0.1]]]}"), path("holes"), "only valid for polygon"},
		{"holes on a combiner", scene("{op: union, holes: [[[0, 0], [0.1, 0], [0, 0.1]]]}"), path("holes"), "only valid for polygon"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if tc.path == nil {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Parse = %v, want a *FieldError", err)
			}
			if !slices.Equal(fe.Path, tc.path) {
				t.Errorf("FieldError.Path = %q, want %q", fe.Path, tc.path)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("Parse = %v, want it to mention %q", err, tc.message)
			}
		})
	}
}

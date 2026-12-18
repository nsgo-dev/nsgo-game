package sceneformat_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestCSGTextRules pins that Parse refuses a text primitive pkg/world3d/csg cannot build, at the field at fault, and accepts every documented form of one.
func TestCSGTextRules(t *testing.T) {
	scene := func(csg string) string {
		return "version: 4\nlayers:\n  - name: world\n    objects:\n      - {id: t, csg: " + csg + "}\n"
	}
	csgPath := func(field string) []string { return []string{"layers", "0", "objects", "0", "csg", field} }
	for _, tc := range []struct {
		name    string
		csg     string
		path    []string // nil: valid
		message string
	}{
		{"minimal", "{shape: text, text: NSGO, fontSize: 1, depth: 0.25}", nil, ""},
		{"every field", `{shape: text, text: "4\n2", font: fonts/Title.OTF, fontSize: 0.5, depth: 0.1, align: right, lineSpacing: 0.8, segments: 8}`, nil, ""},
		{"empty text", "{shape: text, fontSize: 1, depth: 1}", csgPath("text"), "non-empty text"},
		{"no fontSize", "{shape: text, text: A, depth: 1}", csgPath("fontSize"), "positive fontSize"},
		{"negative fontSize", "{shape: text, text: A, fontSize: -1, depth: 1}", csgPath("fontSize"), "finite and non-negative"},
		{"NaN fontSize", "{shape: text, text: A, fontSize: .nan, depth: 1}", csgPath("fontSize"), "finite and non-negative"},
		{"infinite fontSize", "{shape: text, text: A, fontSize: .inf, depth: 1}", csgPath("fontSize"), "finite and non-negative"},
		{"no depth", "{shape: text, text: A, fontSize: 1}", csgPath("depth"), "positive depth"},
		{"negative lineSpacing", "{shape: text, text: A, fontSize: 1, depth: 1, lineSpacing: -1}", csgPath("lineSpacing"), "finite and non-negative"},
		{"NaN lineSpacing", "{shape: text, text: A, fontSize: 1, depth: 1, lineSpacing: .nan}", csgPath("lineSpacing"), "finite and non-negative"},
		{"unknown align", "{shape: text, text: A, fontSize: 1, depth: 1, align: justify}", csgPath("align"), "left, center or right"},
		{"font outside the project", "{shape: text, text: A, fontSize: 1, depth: 1, font: ../Title.ttf}", csgPath("font"), ".ttf or .otf"},
		{"font of another type", "{shape: text, text: A, fontSize: 1, depth: 1, font: fonts/Title.woff2}", csgPath("font"), ".ttf or .otf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(scene(tc.csg)))
			if tc.path == nil {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				// A round trip through Encode changes nothing.
				out, err := sceneformat.Encode(doc)
				if err != nil {
					t.Fatalf("Encode: %v", err)
				}
				doc2, err := sceneformat.Parse(out)
				if err != nil {
					t.Fatalf("re-Parse: %v", err)
				}
				if !reflect.DeepEqual(doc2.Layers[0].Objects[0].CSG, doc.Layers[0].Objects[0].CSG) {
					t.Errorf("round trip changed the CSG node: %+v, then %+v", doc.Layers[0].Objects[0].CSG, doc2.Layers[0].Objects[0].CSG)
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

// TestCSGTextLightmapHash makes a baked lightmap stale when any field of a static CSG text node changes.
func TestCSGTextLightmapHash(t *testing.T) {
	hash := func(csg string) string {
		src := "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: title\n        lightmap: {static: true}\n        csg: " + csg + "\n"
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse(%s): %v", csg, err)
		}
		return sceneformat.LightmapSceneHash(doc)
	}
	base := hash("{shape: text, text: NSGO, fontSize: 1, depth: 0.25}")
	for name, csg := range map[string]string{
		"text":        "{shape: text, text: NSGP, fontSize: 1, depth: 0.25}",
		"font":        "{shape: text, text: NSGO, font: fonts/Title.ttf, fontSize: 1, depth: 0.25}",
		"fontSize":    "{shape: text, text: NSGO, fontSize: 1.5, depth: 0.25}",
		"align":       "{shape: text, text: NSGO, fontSize: 1, depth: 0.25, align: center}",
		"lineSpacing": "{shape: text, text: NSGO, fontSize: 1, depth: 0.25, lineSpacing: 1.5}",
	} {
		if got := hash(csg); got == base {
			t.Errorf("LightmapSceneHash did not change when %s changed", name)
		}
	}
}

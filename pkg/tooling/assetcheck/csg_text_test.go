package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/goregular"
)

// TestCSGTextChecks pins that game check reports, at the text object, a font file that is missing or not a font and a rune the text's font cannot draw, which scenemodel.Build would refuse, and accepts text in Go Regular or in a project font.
func TestCSGTextChecks(t *testing.T) {
	scene := func(csg string) string {
		return "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: title\n        csg: " + csg + "\n"
	}
	for _, tc := range []struct {
		name    string
		csg     string
		want    string // empty: no problem
		inScene bool   // the problem is reported in the scene, not in the font file
	}{
		{"default font", "{shape: text, text: NSGO, fontSize: 1, depth: 0.25}", "", false},
		{"project font", "{shape: text, text: NSGO, font: fonts/Title.ttf, fontSize: 1, depth: 0.25}", "", false},
		{"missing font", "{shape: text, text: NSGO, font: fonts/Missing.ttf, fontSize: 1, depth: 0.25}", `CSG text font "fonts/Missing.ttf"`, true},
		{"not a font", "{shape: text, text: NSGO, font: fonts/Broken.ttf, fontSize: 1, depth: 0.25}", "sfnt", false},
		{"rune the default font cannot draw", `{shape: text, text: "A中", fontSize: 1, depth: 0.25}`, `no glyph for '中' (U+4E2D)`, true},
		{"rune the project font cannot draw", `{shape: text, text: "中", font: fonts/Title.ttf, fontSize: 1, depth: 0.25}`, `no glyph for '中' (U+4E2D)`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := project(t)
			fsys["fonts/Title.ttf"] = &fstest.MapFile{Data: goregular.TTF}
			fsys["fonts/Broken.ttf"] = &fstest.MapFile{Data: []byte("not a font")}
			fsys["scenes/title.scene.yaml"] = &fstest.MapFile{Data: []byte(scene(tc.csg))}
			r := mustCheck(t, fsys)
			if tc.want == "" {
				if !r.OK() {
					t.Fatalf("valid CSG text reported problems:\n%s", problems(r))
				}
				return
			}
			for _, p := range r.Problems {
				if strings.Contains(p.Message, tc.want) && (!tc.inScene || (p.File == "scenes/title.scene.yaml" && p.Line == 6)) {
					return
				}
			}
			t.Fatalf("want a problem mentioning %q, got:\n%s", tc.want, problems(r))
		})
	}
}

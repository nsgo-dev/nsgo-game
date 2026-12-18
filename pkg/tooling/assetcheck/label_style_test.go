package assetcheck_test

import (
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// TestCheckLabelStyleFonts checks that game check warns about a label style whose font names a font file, which LabelStyle cannot load (its font is a family name), and reports a label style file that does not parse (#3739).
func TestCheckLabelStyleFonts(t *testing.T) {
	style := func(font string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte("type: labelStyle\nversion: 1\nname: HUD\nfont: " + font + "\nsize: 20\n")}
	}
	fsys := fstest.MapFS{
		"ui/family.labelstyle.yaml":    style("Inter"),
		"ui/mono.labelstyle.yml":       style("Menlo"),
		"ui/path.labelstyle.yaml":      style("fonts/Inter-Bold.ttf"),
		"ui/file.labelstyle.yml":       style("Inter.OTF"),
		"ui/backslash.labelstyle.yaml": style(`'fonts\Inter.woff2'`),
		"ui/broken.labelstyle.yaml":    {Data: []byte("type: labelStyle\nversion: 1\nweight: heavy\n")},
	}
	report, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 || report.Problems[0].File != "ui/broken.labelstyle.yaml" || report.Problems[0].Line != 3 || !strings.Contains(report.Problems[0].Message, `weight "heavy"`) {
		t.Fatalf("Problems = %+v, want one at ui/broken.labelstyle.yaml:3 about its weight", report.Problems)
	}
	want := map[string]string{
		"ui/backslash.labelstyle.yaml": `fonts\Inter.woff2`,
		"ui/file.labelstyle.yml":       "Inter.OTF",
		"ui/path.labelstyle.yaml":      "fonts/Inter-Bold.ttf",
	}
	if len(report.Warnings) != len(want) {
		t.Fatalf("Warnings = %+v, want one for each of %v", report.Warnings, want)
	}
	for _, w := range report.Warnings {
		font, ok := want[w.File]
		if !ok || w.Line != 4 || !strings.Contains(w.Message, "label style font "+strconv.Quote(font)+" looks like a font file path") {
			t.Errorf("warning %+v, want one at line 4 of a file in %v naming its font", w, want)
		}
	}
}

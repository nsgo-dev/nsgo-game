package assetcheck_test

import (
	"strings"
	"testing"
	"testing/fstest"
)

// TestSDFFontPagesChecked pins that game check reports a missing page of a label3d's BMFont SDF font at the font's page line, and a missing implied page of an msdf-atlas-gen font at the font file.
func TestSDFFontPagesChecked(t *testing.T) {
	fsys := project(t)
	fsys["scenes/street.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: sign\n        label3d: {text: OPEN, font: fonts/Sign.fnt}\n      - id: logo\n        label3d: {text: LOGO, font: fonts/Logo.json}\n")}
	fsys["fonts/Sign.fnt"] = &fstest.MapFile{Data: []byte("info face=\"Sign\" size=32\ncommon lineHeight=32 base=26 scaleW=64 scaleH=64 pages=1\npage id=0 file=\"Sign_0.png\"\n")}
	fsys["fonts/Logo.json"] = &fstest.MapFile{Data: []byte(`{"atlas": {"type": "msdf", "distanceRange": 4, "size": 32, "width": 64, "height": 64}, "glyphs": []}`)}
	fsys["fonts/Sign_0.png"] = &fstest.MapFile{Data: pngBytes(t, 8, 8)}
	fsys["fonts/Logo.png"] = &fstest.MapFile{Data: pngBytes(t, 8, 8)}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("fonts with their pages reported problems:\n%s", problems(r))
	}
	delete(fsys, "fonts/Sign_0.png")
	delete(fsys, "fonts/Logo.png")
	r := mustCheck(t, fsys)
	for _, want := range []struct {
		file string
		line int
		msg  string
	}{
		{"fonts/Sign.fnt", 3, `font page "Sign_0.png"`},
		{"fonts/Logo.json", 0, `font page "Logo.png"`},
	} {
		found := false
		for _, p := range r.Problems {
			if p.File == want.file && p.Line == want.line && strings.Contains(p.Message, want.msg) {
				found = true
			}
		}
		if !found {
			t.Errorf("want a problem at %s:%d mentioning %q, got:\n%s", want.file, want.line, want.msg, problems(r))
		}
	}
}

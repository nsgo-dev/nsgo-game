package refs_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/refs"
)

const (
	textFont = "info face=\"Sign\" size=32\ncommon lineHeight=32 base=26 scaleW=64 scaleH=64 pages=2\npage id=0 file=\"Sign_0.png\"\npage id=1 file=Sign_1.png\ndistanceField fieldType=sdf distanceRange=4\nchars count=0\n"
	xmlFont  = "<?xml version=\"1.0\"?>\n<font>\n  <common lineHeight=\"32\" base=\"26\" scaleW=\"64\" scaleH=\"64\" pages=\"1\"/>\n  <pages>\n    <page id=\"0\" file='Menu &amp; HUD.png'/>\n  </pages>\n  <distanceField fieldType=\"sdf\" distanceRange=\"4\"/>\n</font>\n"
	jsonFont = "{\n  \"pages\": [\n    \"Title.png\"\n  ],\n  \"chars\": [],\n  \"common\": {\"lineHeight\": 32, \"base\": 26, \"scaleW\": 64, \"scaleH\": 64, \"pages\": 1},\n  \"distanceField\": {\"fieldType\": \"sdf\", \"distanceRange\": 4}\n}\n"
	msdfFont = "{\n  \"atlas\": {\"type\": \"msdf\", \"distanceRange\": 4, \"size\": 32, \"width\": 64, \"height\": 64, \"yOrigin\": \"bottom\"},\n  \"metrics\": {\"lineHeight\": 1.2},\n  \"glyphs\": []\n}\n"
)

// sdfFontProject has a scene whose label3d objects name an SDF font in each form text.LoadSDFFont reads, with its pages next to it, and an atlas-like .json no label3d names.
func sdfFontProject() fstest.MapFS {
	return fstest.MapFS{
		"scenes/street.scene.yaml": {Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: sign
        label3d: {text: OPEN, font: fonts/Sign.fnt}
      - id: menu
        label3d: {text: MENU, font: fonts/Menu.fnt}
      - id: title
        label3d: {text: TITLE, font: fonts/Title.json}
      - id: logo
        label3d: {text: LOGO, font: fonts/Logo.json}
      - id: plain
        label3d: {text: PLAIN, font: fonts/Plain.ttf}
`)},
		"fonts/Sign.fnt":       {Data: []byte(textFont)},
		"fonts/Sign_0.png":     {Data: []byte("png")},
		"fonts/Sign_1.png":     {Data: []byte("png")},
		"fonts/Menu.fnt":       {Data: []byte(xmlFont)},
		"fonts/Menu & HUD.png": {Data: []byte("png")},
		"fonts/Title.json":     {Data: []byte(jsonFont)},
		"fonts/Title.png":      {Data: []byte("png")},
		"fonts/Logo.json":      {Data: []byte(msdfFont)},
		"fonts/Logo.png":       {Data: []byte("png")},
		"fonts/Plain.ttf":      {Data: []byte("ttf")},
		"data/other.json":      {Data: []byte(`{"pages": ["nothing.png"]}`)},
	}
}

// TestSDFFontPagesScanned pins that the page images of each SDF font form a label3d names are references at their lines, and an implied msdf-atlas-gen page one at the font, while a .json no label3d names is not read as a font.
func TestSDFFontPagesScanned(t *testing.T) {
	p, err := refs.Scan(sdfFontProject())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	if probs := p.Check(); len(probs) != 0 {
		t.Fatalf("Check problems = %v, want none", probs)
	}
	want := map[string]string{
		"fonts/Sign.fnt:3":   "fonts/Sign_0.png",
		"fonts/Sign.fnt:4":   "fonts/Sign_1.png",
		"fonts/Menu.fnt:5":   "fonts/Menu & HUD.png",
		"fonts/Title.json:3": "fonts/Title.png",
		"fonts/Logo.json:0":  "fonts/Logo.png",
	}
	for _, r := range p.Refs {
		if r.Field != refs.FieldFontPage {
			continue
		}
		k := r.File + ":" + strconv.Itoa(r.Line)
		if want[k] != r.Target {
			t.Errorf("unexpected font page ref %+v", r)
		}
		delete(want, k)
	}
	if len(want) != 0 {
		t.Errorf("Scan missed font pages %v", want)
	}
	kinds := map[string]refs.FileKind{}
	for _, f := range p.Files {
		kinds[f.Path] = f.Kind
	}
	for _, f := range []string{"fonts/Sign.fnt", "fonts/Menu.fnt", "fonts/Title.json", "fonts/Logo.json"} {
		if kinds[f] != refs.KindSDFFont {
			t.Errorf("%s read as %q, want %q", f, kinds[f], refs.KindSDFFont)
		}
	}
	if k, ok := kinds["data/other.json"]; ok {
		t.Errorf("data/other.json read as %q, want unread", k)
	}
}

// TestSDFFontPagesMissing pins that Check reports a missing page at the line of the font that names it, and a missing implied page at the font file.
func TestSDFFontPagesMissing(t *testing.T) {
	fsys := sdfFontProject()
	for _, f := range []string{"fonts/Sign_1.png", "fonts/Menu & HUD.png", "fonts/Title.png", "fonts/Logo.png"} {
		delete(fsys, f)
	}
	p, err := refs.Scan(fsys)
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	got := map[string]bool{}
	for _, pr := range p.Check() {
		got[pr.File+":"+strconv.Itoa(pr.Line)+": "+pr.Message] = true
	}
	for _, w := range []string{
		`fonts/Sign.fnt:4: font page "Sign_1.png": not found`,
		`fonts/Menu.fnt:5: font page "Menu & HUD.png": not found`,
		`fonts/Title.json:3: font page "Title.png": not found`,
		`fonts/Logo.json:0: font page "Logo.png": not found`,
	} {
		if !got[w] {
			t.Errorf("Check misses %q; got %v", w, got)
		}
	}
	if len(got) != 4 {
		t.Errorf("Check reported %d problems, want 4: %v", len(got), got)
	}
}

// TestSDFFontPagesMove pins that moving a BMFont SDF font rewrites its page files relative to its new folder, in place and in each form's syntax, that moving a page rewrites the font, and that an msdf-atlas-gen font and its implied page move only together.
func TestSDFFontPagesMove(t *testing.T) {
	dir := dirFS(t, sdfFontProject())
	move(t, dir, "fonts/Sign.fnt", "fonts/sdf/Sign.fnt")
	move(t, dir, "fonts/Menu.fnt", "ui/Menu.fnt")
	move(t, dir, "fonts/Title.png", "fonts/pages/Title.png")
	if got, want := read(t, dir, "fonts/sdf/Sign.fnt"), strings.NewReplacer(`file="Sign_0.png"`, `file="../Sign_0.png"`, `file=Sign_1.png`, `file="../Sign_1.png"`).Replace(textFont); got != want {
		t.Errorf("moved text font:\n%s\nwant:\n%s", got, want)
	}
	if got, want := read(t, dir, "ui/Menu.fnt"), strings.Replace(xmlFont, `file='Menu &amp; HUD.png'`, `file="../fonts/Menu &amp; HUD.png"`, 1); got != want {
		t.Errorf("moved XML font:\n%s\nwant:\n%s", got, want)
	}
	if got, want := read(t, dir, "fonts/Title.json"), strings.Replace(jsonFont, `"Title.png"`, `"pages/Title.png"`, 1); got != want {
		t.Errorf("JSON font after moving its page:\n%s\nwant:\n%s", got, want)
	}
	if got := read(t, dir, "scenes/street.scene.yaml"); !strings.Contains(got, "font: fonts/sdf/Sign.fnt") || !strings.Contains(got, "font: ui/Menu.fnt") {
		t.Errorf("scene does not name the moved fonts:\n%s", got)
	}

	for _, mv := range [][2]string{{"fonts/Logo.json", "ui/Logo.json"}, {"fonts/Logo.png", "ui/Logo.png"}, {"fonts/Logo.json", "fonts/Brand.json"}} {
		if _, err := refs.PlanMove(os.DirFS(dir), mv[0], mv[1]); err == nil || !strings.Contains(err.Error(), "must move together") {
			t.Errorf("PlanMove(%s, %s) = %v, want a refusal to separate the font and its implied page", mv[0], mv[1], err)
		}
	}
	move(t, dir, "fonts", "type")
	if _, err := os.Stat(filepath.Join(dir, "type", "Logo.png")); err != nil {
		t.Errorf("moving the folder left the implied page behind: %v", err)
	}
	clean(t, dir)
}

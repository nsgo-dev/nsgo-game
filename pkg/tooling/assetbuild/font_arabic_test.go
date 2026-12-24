package assetbuild_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetbuild"
)

// testdata/arabic/NotoSansArabic-subset.ttf is Noto Sans Arabic Regular (SIL Open Font License, OFL.txt beside it) cut down with fontTools to the space, alef, beh, seen, lam, meem and fatha, keeping its OpenType layout, and to beh's presentation forms: beh's forms bake from the cmap, and the other letters', which the subset leaves out of the cmap, from the font's substitutions.
//
//	pyftsubset NotoSansArabic-Regular.ttf --unicodes=U+0020,U+0627,U+0628,U+0633,U+0644,U+0645,U+064E,U+FE8F-FE92 --layout-features='*' --no-hinting --name-IDs='*'
func TestFontBakesArabicPresentationForms(t *testing.T) {
	ttf, err := os.ReadFile("testdata/arabic/NotoSansArabic-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "fonts/arabic.ttf"), ttf)
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(fontCharsProjectHead+`assets:
  fonts:
    - in: fonts/arabic.ttf
      out: assets/fonts/dialogue.fnt
      size: 32
      chars: " بسلامَ"
`))
	r := build(t, root, assetbuild.Builder{})
	if w := r.Targets[0].Warnings; len(w) != 0 {
		t.Fatalf("warnings = %v", w)
	}
	f := loadFont(t, root, "assets/fonts/dialogue.fnt")
	forms := text.ArabicPresentationForms(" بسلامَ")
	if len(forms) != 20 {
		t.Fatalf("%d presentation forms, want 20 (beh, seen, lam, meem: 4 each; alef: 2; lam-alef: 2)", len(forms))
	}
	for _, form := range forms {
		g, ok := f.Glyphs[form.Rune]
		if !ok {
			t.Errorf("no glyph for %U (%+v)", form.Rune, form)
			continue
		}
		if !(g.XAdvance > 0) || !(g.Frame.W > 0) || !(g.Frame.H > 0) {
			t.Errorf("glyph for %U = %+v, want ink and an advance", form.Rune, g)
		}
	}
	// Joined forms are not the isolated letter: seen's initial form drops its final bowl, and the lam-alef ligature is one glyph narrower than lam and alef apart.
	if iso, ini := f.Glyphs[0xFEB1], f.Glyphs[0xFEB3]; !(ini.XAdvance < iso.XAdvance) {
		t.Errorf("seen: initial advance %v, isolated %v; want the initial narrower", ini.XAdvance, iso.XAdvance)
	}
	if lig, lam, alef := f.Glyphs[0xFEFB], f.Glyphs['ل'], f.Glyphs['ا']; !(lig.XAdvance < lam.XAdvance+alef.XAdvance) {
		t.Errorf("lam-alef advance %v, lam %v + alef %v; want the ligature narrower", lig.XAdvance, lam.XAdvance, alef.XAdvance)
	}
	var got []rune
	for _, p := range f.Layout("سلام", 0, 0, text.Options{}) {
		got = append(got, p.Rune)
	}
	if want := []rune{0xFEE1, 0xFEFC, 0xFEB3}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Layout(سلام) = %U, want %U", got, want)
	}

	// The forms come from the characters, so a second build changes nothing.
	again := build(t, root, assetbuild.Builder{})
	wantStatuses(t, again, map[string]assetbuild.Status{"font assets/fonts/dialogue.fnt": assetbuild.UpToDate})
}

// A font without substitutions shapes every form to its letter's own glyph; those forms are reported, not baked as joined forms that do not join.
func TestFontWithoutSubstitutionsWarnsAboutArabicForms(t *testing.T) {
	ttf, err := os.ReadFile("testdata/arabic/NotoSansArabic-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	// Rename the GSUB table in the table directory, which keeps the directory sorted, so neither parser finds it.
	i := bytes.Index(ttf[:12+16*int(binary.BigEndian.Uint16(ttf[4:6]))], []byte("GSUB"))
	if i < 12 {
		t.Fatal("the test font has no GSUB table")
	}
	copy(ttf[i:], "GSUX")
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "fonts/arabic.ttf"), ttf)
	writeFile(t, filepath.Join(root, "game.yaml"), []byte(fontCharsProjectHead+`assets:
  fonts:
    - in: fonts/arabic.ttf
      out: assets/fonts/dialogue.fnt
      size: 32
      chars: " بسلام"
`))
	r := build(t, root, assetbuild.Builder{})
	w := r.Targets[0].Warnings
	if len(w) != 1 || !strings.Contains(w[0], "Arabic presentation form") {
		t.Fatalf("warnings = %q, want one about unjoined Arabic forms", w)
	}
	f := loadFont(t, root, "assets/fonts/dialogue.fnt")
	for _, form := range text.ArabicPresentationForms(" بسلام") {
		_, baked := f.Glyphs[form.Rune]
		// beh's forms are in the cmap; of the others only the isolated forms, which are the letters' own glyphs, bake.
		want := strings.HasPrefix(form.Letters, "ب") || (len([]rune(form.Letters)) == 1 && !form.JoinsBefore && !form.JoinsAfter)
		if baked != want {
			t.Errorf("%U (%+v) baked = %v, want %v", form.Rune, form, baked, want)
		}
		if reported := strings.Contains(w[0], fmt.Sprintf("U+%04X", form.Rune)); reported == want {
			t.Errorf("%U (%+v) reported = %v, want %v", form.Rune, form, reported, !want)
		}
	}
	var got []rune
	for _, p := range f.Layout("سلام", 0, 0, text.Options{}) {
		got = append(got, p.Rune)
	}
	if want := []rune("مالس"); !reflect.DeepEqual(got, want) {
		t.Fatalf("Layout(سلام) = %U, want the letters unjoined %U", got, want)
	}
}

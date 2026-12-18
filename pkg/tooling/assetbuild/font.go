package assetbuild

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/atlaspack"
	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// fontSettings is what a font target's key covers: the settings it bakes with, after its font's import settings are applied.
type fontSettings struct {
	Size    int
	Chars   string
	Padding int
}

// glyphFontSettings is what a glyph-image font target's key covers: the settings it bakes with, after the folder's import settings sidecar is applied. JSON orders a map's keys, so the key takes Glyphs in a fixed order.
type glyphFontSettings struct {
	Spacing int
	Align   string
	Padding int
	Glyphs  map[string]string
}

// maxFontPage bounds each page of a baked font, as game pack bounds an atlas page by default; a font's size is bounded by it too.
const maxFontPage = project.MaxFontSize

func (b *Builder) font(t project.FontTarget) (prepared, error) {
	if t.GlyphFolder() {
		return b.glyphFont(t)
	}
	settings, sc, err := b.sidecar(t.In)
	if err != nil {
		return prepared{}, err
	}
	if err := onlySection(settings, "font", t.In, "a font target bakes it as a font"); err != nil {
		return prepared{}, err
	}
	var scFont *importsettings.Font
	if settings != nil && settings.Font != nil {
		scFont = settings.Font
		if scFont.Size != 0 {
			t.Size = scFont.Size
		}
		if scFont.Padding != nil {
			t.Padding = scFont.Padding
		}
	}
	collectedChars, err := CollectFontChars(os.DirFS(b.Root), t, scFont)
	if err != nil {
		return prepared{}, err
	}
	fs := fontSettings{Size: t.Size, Chars: collectedChars, Padding: 1}
	if fs.Size == 0 {
		fs.Size = project.DefaultFontSize
	}
	if t.Padding != nil {
		fs.Padding = *t.Padding
	}
	// The key takes the resulting sorted character set (never the raw source table bytes), so reordering chars or editing strings without changing the character set rebuilds nothing.
	runes := []rune(fs.Chars)
	k, err := newKeyer(b, KindFont, fs)
	if err != nil {
		return prepared{}, err
	}
	data, err := os.ReadFile(b.abs(t.In))
	if err != nil {
		return prepared{}, err
	}
	if err := lfs.ContentError(data); err != nil {
		return prepared{}, fmt.Errorf("%s: %w", t.In, err)
	}
	k.input(t.In, data)
	if sc != nil {
		k.input(importsettings.Path(t.In), sc)
	}
	return prepared{key: k.key(), build: func(root string) ([]string, []string, error) {
		_, name := t.FontPages()
		baked, err := bakeFont(data, name, runes, fs)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", t.In, err)
		}
		outs, err := writeBakedFont(root, t, baked)
		if err != nil {
			return nil, nil, err
		}
		var warnings []string
		if len(baked.missing) > 0 {
			warnings = append(warnings, fmt.Sprintf("font %s has no glyph for %d character(s): %s", t.In, len(baked.missing), FormatMissingRunes(baked.missing)))
		}
		if len(baked.unjoined) > 0 {
			warnings = append(warnings, fmt.Sprintf("font %s has no glyph for %d Arabic presentation form(s), so their letters draw unjoined: %s", t.In, len(baked.unjoined), FormatMissingRunes(baked.unjoined)))
		}
		return outs, warnings, nil
	}}, nil
}

// glyphImage is one PNG image of a glyph-image font target: the character it draws, its slash-separated path relative to the target's folder and its content.
type glyphImage struct {
	r    rune
	name string
	data []byte
}

// glyphFont prepares a font target that bakes a folder of PNG glyph images, as font bakes a TTF or OTF target: each image is one glyph, a file whose base name's stem is one character draws it and glyphs maps every other name to its character.
func (b *Builder) glyphFont(t project.FontTarget) (prepared, error) {
	settings, sc, err := b.sidecar(t.In)
	if err != nil {
		return prepared{}, err
	}
	if err := onlySection(settings, "font", t.In, "a font target bakes it as a font"); err != nil {
		return prepared{}, err
	}
	if settings != nil && settings.Font != nil {
		s := settings.Font
		if s.Size != 0 || s.Chars != "" || len(s.CharsFrom) > 0 || s.CharsFile != "" {
			return prepared{}, fmt.Errorf("%s: size, chars, charsFrom and charsFile pick the glyphs of a TTF or OTF font, and %s is a folder of glyph images, whose files pick them; only padding applies", importsettings.Path(t.In), t.In)
		}
		if s.Padding != nil {
			t.Padding = s.Padding
		}
	}
	gs := glyphFontSettings{Spacing: t.Spacing, Align: t.Align, Padding: 1, Glyphs: t.Glyphs}
	if gs.Align == "" {
		gs.Align = "bottom"
	}
	if t.Padding != nil {
		gs.Padding = *t.Padding
	}
	k, err := newKeyer(b, KindFont, gs)
	if err != nil {
		return prepared{}, err
	}
	names, err := glyphImages(b.abs(t.In))
	if err != nil {
		return prepared{}, err
	}
	glyphs := make([]glyphImage, len(names))
	byChar := make(map[rune]string, len(names))
	for i, name := range names {
		r, err := glyphRune(name, gs.Glyphs)
		if err != nil {
			return prepared{}, fmt.Errorf("%s: %w", t.In, err)
		}
		if prev, dup := byChar[r]; dup {
			return prepared{}, fmt.Errorf("%s: %s and %s are both glyphs of %q; remove one of them", t.In, prev, name, string(r))
		}
		data, err := os.ReadFile(b.abs(path.Join(t.In, name)))
		if err != nil {
			return prepared{}, err
		}
		if err := lfs.ContentError(data); err != nil {
			return prepared{}, fmt.Errorf("%s: %w", path.Join(t.In, name), err)
		}
		k.input(path.Join(t.In, name), data)
		byChar[r] = name
		glyphs[i] = glyphImage{r: r, name: name, data: data}
	}
	for name := range gs.Glyphs {
		if !slices.Contains(names, name) {
			return prepared{}, fmt.Errorf("%s: glyphs maps %s, which is not in the folder; remove the entry or add the image", t.In, name)
		}
	}
	if sc != nil {
		k.input(importsettings.Path(t.In), sc)
	}
	return prepared{key: k.key(), build: func(root string) ([]string, []string, error) {
		_, name := t.FontPages()
		baked, err := bakeGlyphFont(glyphs, name, gs)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", t.In, err)
		}
		outs, err := writeBakedFont(root, t, baked)
		return outs, nil, err
	}}, nil
}

// writeBakedFont writes a baked font's .fnt file and its pages under root, as the target's Out and FontPages say, and returns the files it wrote.
func writeBakedFont(root string, t project.FontTarget, baked *bakedFont) ([]string, error) {
	dir, _ := t.FontPages()
	dest := under(root, t.Out)
	if err := writeFile(dest, baked.fnt); err != nil {
		return nil, err
	}
	outs := []string{dest}
	for i, page := range baked.pages {
		p := under(root, path.Join(dir, baked.pageNames[i]))
		if err := writeFile(p, page); err != nil {
			return nil, err
		}
		outs = append(outs, p)
	}
	return outs, nil
}

// glyphImages returns the slash-separated paths relative to dir of the PNG glyph images in it, sorted, skipping files and folders whose names start with a dot and import settings sidecars, as pack.ScanDir does, and refusing any other file, such as an editor export left beside the images. It fails when dir is not a directory or holds no PNG image.
func glyphImages(dir string) ([]string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("glyph folder: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("glyph folder: %q is not a directory", dir)
	}
	var names []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || importsettings.IsSidecar(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !strings.EqualFold(filepath.Ext(d.Name()), ".png") {
			return fmt.Errorf("glyph folder: %s is not a PNG image; only PNG glyph images and their sidecars go in the folder", rel)
		}
		names = append(names, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(names)
	if len(names) == 0 {
		return nil, fmt.Errorf("glyph folder: no PNG images found in %q", dir)
	}
	return names, nil
}

// glyphRune returns the character the glyph image at name draws: its glyphs entry, or its base name's stem when that is one character. An unmapped name that is not one character and a control character are refused.
func glyphRune(name string, glyphs map[string]string) (rune, error) {
	if chars, ok := glyphs[name]; ok {
		// validateFontGlyphs checked each entry maps to one character.
		return []rune(chars)[0], nil
	}
	base := path.Base(name)
	stem := strings.TrimSuffix(base, path.Ext(base))
	rs := []rune(stem)
	if len(rs) == 1 && !unicode.IsControl(rs[0]) {
		return rs[0], nil
	}
	if len(rs) == 1 {
		return 0, fmt.Errorf("%s maps to a control character; rename it or map it with glyphs", name)
	}
	return 0, fmt.Errorf("%s is not one character and no glyphs entry maps it; add one, such as glyphs: {%q: \"+\"}", name, name)
}

// onlySection refuses a sidecar of the asset at rel that holds an import section other than want, saying why with what, such as "a font target bakes it as a font". A nil f or one holding only a credit passes.
func onlySection(f *importsettings.File, want, rel, what string) error {
	if f == nil {
		return nil
	}
	for _, s := range f.Sections() {
		if s != want {
			return fmt.Errorf("%s holds %s settings, but %s", importsettings.Path(rel), s, what)
		}
	}
	return nil
}

// bakedFont is a font baked into AngelCode BMFont text and its PNG pages.
type bakedFont struct {
	fnt       []byte
	pages     [][]byte
	pageNames []string
	missing   []rune
	// unjoined holds the presentation forms of baked Arabic letters that the font draws neither through its cmap nor through shaping, so those letters draw unjoined.
	unjoined []rune
}

// fontGlyph is one character's glyph as baked: its image, nil for one with no ink such as the space, and its metrics in pixels.
type fontGlyph struct {
	r        rune
	index    sfnt.GlyphIndex
	img      *image.NRGBA
	xoffset  int
	yoffset  int
	xadvance int
}

// bakeFont draws each of runes the font in data has a glyph for at s.Size pixels, and the presentation forms of the Arabic letters among them (font_arabic.go), packs the glyphs onto pages named after name, and writes the BMFont text that text.LoadBMFont reads, with the font's kerning between the baked characters.
func bakeFont(data []byte, name string, runes []rune, s fontSettings) (*bakedFont, error) {
	f, err := opentype.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse font: %w", err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(s.Size), DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, err
	}
	defer func() { _ = face.Close() }()
	var buf sfnt.Buffer
	family, err := f.Name(&buf, sfnt.NameIDFamily)
	if err != nil {
		family = strings.TrimSuffix(name, path.Ext(name))
	}
	family = bmfontFaceName(family)
	m := face.Metrics()
	ascent := m.Ascent.Ceil()
	lineHeight := m.Height.Ceil()
	if lineHeight <= 0 {
		lineHeight = (m.Ascent + m.Descent).Ceil()
	}
	if lineHeight <= 0 {
		return nil, fmt.Errorf("font reports no line height at size %d", s.Size)
	}

	var glyphs []fontGlyph
	var inputs []atlaspack.Input
	var missing []rune
	// cmapGlyph draws r as the font's cmap maps it; ok is false when the font has no glyph for r.
	cmapGlyph := func(r rune) (fontGlyph, bool) {
		gi, err := f.GlyphIndex(&buf, r)
		if err != nil || gi == 0 {
			return fontGlyph{}, false
		}
		dr, mask, maskp, adv, ok := face.Glyph(fixed.P(0, ascent), r)
		if !ok {
			return fontGlyph{}, false
		}
		g := fontGlyph{r: r, index: gi, xoffset: dr.Min.X, yoffset: dr.Min.Y, xadvance: adv.Round()}
		if !dr.Empty() {
			// The mask is valid only until the next Glyph call, so copy it now, as white ink with the mask as alpha.
			w, h := dr.Dx(), dr.Dy()
			img := image.NewNRGBA(image.Rect(0, 0, w, h))
			if alpha, ok := mask.(*image.Alpha); ok {
				for y := range h {
					srcOff := alpha.PixOffset(maskp.X, maskp.Y+y)
					dstOff := y * img.Stride
					srcRow := alpha.Pix[srcOff : srcOff+w]
					dstRow := img.Pix[dstOff : dstOff+w*4]
					for x, a := range srcRow {
						p := x * 4
						dstRow[p] = 0xff
						dstRow[p+1] = 0xff
						dstRow[p+2] = 0xff
						dstRow[p+3] = a
					}
				}
			} else {
				for y := range h {
					for x := range w {
						_, _, _, a := mask.At(maskp.X+x, maskp.Y+y).RGBA()
						img.SetNRGBA(x, y, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: uint8(a >> 8)})
					}
				}
			}
			g.img = img
		}
		return g, true
	}
	add := func(g fontGlyph) {
		if g.img != nil {
			inputs = append(inputs, atlaspack.Input{Name: frameName(g.r), Image: g.img})
		}
		glyphs = append(glyphs, g)
	}
	baked := map[rune]bool{}
	for _, r := range runes {
		g, ok := cmapGlyph(r)
		if !ok {
			missing = append(missing, r)
			continue // the font has no glyph for r
		}
		add(g)
		baked[r] = true
	}
	// Arabic letters also bake their presentation forms, which bitmap text draws joined letters with.
	var shaper *arabicShaper
	var unjoined []rune
	for _, form := range text.ArabicPresentationForms(string(runes)) {
		if baked[form.Rune] || !allBaked(baked, form.Letters) {
			continue // asked for in chars, or a form of a letter the font lacks, which is reported missing
		}
		g, ok := cmapGlyph(form.Rune)
		if !ok {
			if shaper == nil {
				if shaper, err = newArabicShaper(data, f, &buf, s.Size, ascent); err != nil {
					return nil, err
				}
			}
			g, ok = shaper.glyph(form)
		}
		if !ok {
			unjoined = append(unjoined, form.Rune)
			continue
		}
		add(g)
		baked[form.Rune] = true
	}
	slices.SortFunc(glyphs, func(a, b fontGlyph) int { return int(a.r - b.r) })
	if len(glyphs) == 0 {
		return nil, fmt.Errorf("the font has a glyph for none of the %d characters to bake", len(runes))
	}

	frames := map[string]atlaspack.Frame{}
	var pageImages []*image.NRGBA
	var pageNames []string
	if len(inputs) == 0 {
		// Every glyph is blank, such as when only the space is baked, so the one page holds nothing.
		pageImages = []*image.NRGBA{image.NewNRGBA(image.Rect(0, 0, 1, 1))}
		pageNames = []string{name + ".png"}
	} else {
		res, err := atlaspack.PackImages(inputs, atlaspack.Options{Name: name, Padding: s.Padding, MaxWidth: maxFontPage, MaxHeight: maxFontPage, Scale: 1})
		if err != nil {
			return nil, err
		}
		for _, p := range res.Pages {
			pageImages = append(pageImages, p.Image)
			pageNames = append(pageNames, p.ImageName)
			for _, fr := range p.Frames {
				frames[fr.Name] = fr
			}
		}
	}

	var scaleW, scaleH int
	for _, img := range pageImages {
		scaleW = max(scaleW, img.Bounds().Dx())
		scaleH = max(scaleH, img.Bounds().Dy())
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "info face=\"%s\" size=%d bold=0 italic=0 charset=\"\" unicode=1 stretchH=100 smooth=1 aa=1 padding=0,0,0,0 spacing=%d,%d\n", family, s.Size, s.Padding, s.Padding)
	fmt.Fprintf(&out, "common lineHeight=%d base=%d scaleW=%d scaleH=%d pages=%d packed=0\n", lineHeight, ascent, scaleW, scaleH, len(pageImages))
	for i, n := range pageNames {
		fmt.Fprintf(&out, "page id=%d file=\"%s\"\n", i, n)
	}
	fmt.Fprintf(&out, "chars count=%d\n", len(glyphs))
	for _, g := range glyphs {
		var r image.Rectangle
		page := 0
		if g.img != nil {
			fr := frames[frameName(g.r)]
			r, page = fr.Frame, fr.Page
		}
		fmt.Fprintf(&out, "char id=%d x=%d y=%d width=%d height=%d xoffset=%d yoffset=%d xadvance=%d page=%d chnl=15\n", g.r, r.Min.X, r.Min.Y, r.Dx(), r.Dy(), g.xoffset, g.yoffset, g.xadvance, page)
	}
	type kerning struct {
		first, second rune
		amount        int
	}
	var kernings []kerning
	// opentype's Face.Kern scales by the font's units per em rather than the face's size (golang.org/x/image v0.48.0 font/opentype/opentype.go:145), so the font is asked directly, at the baked size, with each glyph's index looked up once.
	// Fast path: inspect the raw OpenType 'kern' table so we only query f.Kern for pairs that exist in the table (O(K) instead of O(N^2)), falling back to the full N*N loop when the font uses a non-format-0 kern subtable.
	ppem := fixed.I(s.Size)
	if fastPairs, handled := extractFormat0KernPairs(data, glyphs); handled {
		if len(fastPairs) > 0 {
			kernings = make([]kerning, 0, len(fastPairs))
			for _, p := range fastPairs {
				k, err := f.Kern(&buf, p.leftIdx, p.rightIdx, ppem, font.HintingFull)
				if errors.Is(err, sfnt.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("kerning of %q and %q: %w", p.first, p.second, err)
				}
				if k := k.Round(); k != 0 {
					kernings = append(kernings, kerning{p.first, p.second, k})
				}
			}
		}
	} else {
		for _, a := range glyphs {
			for _, c := range glyphs {
				if a.index == 0 || c.index == 0 {
					continue // a presentation form drawn from several glyphs
				}
				k, err := f.Kern(&buf, a.index, c.index, ppem, font.HintingFull)
				if errors.Is(err, sfnt.ErrNotFound) {
					continue
				}
				if err != nil {
					return nil, fmt.Errorf("kerning of %q and %q: %w", a.r, c.r, err)
				}
				if k := k.Round(); k != 0 {
					kernings = append(kernings, kerning{a.r, c.r, k})
				}
			}
		}
	}
	if len(kernings) > 0 {
		kbuf := make([]byte, 0, 32+len(kernings)*40)
		kbuf = append(kbuf, "kernings count="...)
		kbuf = strconv.AppendInt(kbuf, int64(len(kernings)), 10)
		kbuf = append(kbuf, '\n')
		for _, k := range kernings {
			kbuf = append(kbuf, "kerning first="...)
			kbuf = strconv.AppendInt(kbuf, int64(k.first), 10)
			kbuf = append(kbuf, " second="...)
			kbuf = strconv.AppendInt(kbuf, int64(k.second), 10)
			kbuf = append(kbuf, " amount="...)
			kbuf = strconv.AppendInt(kbuf, int64(k.amount), 10)
			kbuf = append(kbuf, '\n')
		}
		out.Write(kbuf)
	}

	result := &bakedFont{fnt: out.Bytes(), pageNames: pageNames, missing: missing, unjoined: unjoined}
	for _, img := range pageImages {
		var pb bytes.Buffer
		if err := png.Encode(&pb, img); err != nil {
			return nil, err
		}
		result.pages = append(result.pages, pb.Bytes())
	}
	return result, nil
}

// sortedChars returns the characters of chars sorted by code point, each once.
func sortedChars(chars string) string {
	runes := []rune(chars)
	slices.Sort(runes)
	return string(slices.Compact(runes))
}

// bmfontFaceName cleans a face name for the BMFont text form, which has no escape for a quote inside a quoted value and writes each record on one line.
func bmfontFaceName(family string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '"':
			return '\''
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, family)
}

// bakeGlyphFont packs the glyph images named after name and writes the BMFont text that text.LoadBMFont reads. Each glyph is its image at its own pixels: the line height and baseline are the tallest image's height, the advance is the image's width plus s.Spacing and the vertical offset places it in the line as s.Align says. Hand-drawn glyph images carry no kerning, so the .fnt has none.
func bakeGlyphFont(glyphs []glyphImage, name string, s glyphFontSettings) (*bakedFont, error) {
	// The characters come out sorted by code point, as bakeFont writes them.
	slices.SortFunc(glyphs, func(a, b glyphImage) int { return cmp.Compare(a.r, b.r) })
	inputs := make([]atlaspack.Input, 0, len(glyphs))
	sizes := make([]image.Point, len(glyphs))
	for i, g := range glyphs {
		img, err := png.Decode(bytes.NewReader(g.data))
		if err != nil {
			return nil, fmt.Errorf("decode %s: %w", g.name, err)
		}
		b := img.Bounds()
		if b.Empty() {
			return nil, fmt.Errorf("%s is empty, a glyph image needs pixels to draw", g.name)
		}
		sizes[i] = b.Size()
		inputs = append(inputs, atlaspack.Input{Name: frameName(g.r), Image: img})
	}
	res, err := atlaspack.PackImages(inputs, atlaspack.Options{Name: name, Padding: s.Padding, MaxWidth: maxFontPage, MaxHeight: maxFontPage, Scale: 1})
	if err != nil {
		return nil, err
	}
	frames := map[string]atlaspack.Frame{}
	var pageImages []*image.NRGBA
	var pageNames []string
	for _, p := range res.Pages {
		pageImages = append(pageImages, p.Image)
		pageNames = append(pageNames, p.ImageName)
		for _, fr := range p.Frames {
			frames[fr.Name] = fr
		}
	}
	lineHeight := 0
	for _, size := range sizes {
		lineHeight = max(lineHeight, size.Y)
	}
	var scaleW, scaleH int
	for _, img := range pageImages {
		scaleW = max(scaleW, img.Bounds().Dx())
		scaleH = max(scaleH, img.Bounds().Dy())
	}
	var out bytes.Buffer
	fmt.Fprintf(&out, "info face=\"%s\" size=%d bold=0 italic=0 charset=\"\" unicode=1 stretchH=100 smooth=1 aa=1 padding=0,0,0,0 spacing=0,0\n", bmfontFaceName(name), lineHeight)
	fmt.Fprintf(&out, "common lineHeight=%d base=%d scaleW=%d scaleH=%d pages=%d packed=0\n", lineHeight, lineHeight, scaleW, scaleH, len(pageImages))
	for i, n := range pageNames {
		fmt.Fprintf(&out, "page id=%d file=\"%s\"\n", i, n)
	}
	fmt.Fprintf(&out, "chars count=%d\n", len(glyphs))
	for i, g := range glyphs {
		fr := frames[frameName(g.r)]
		var yoffset int
		switch s.Align {
		case "top":
			yoffset = 0
		case "center":
			yoffset = (lineHeight - sizes[i].Y) / 2
		default:
			yoffset = lineHeight - sizes[i].Y
		}
		fmt.Fprintf(&out, "char id=%d x=%d y=%d width=%d height=%d xoffset=0 yoffset=%d xadvance=%d page=%d chnl=15\n", g.r, fr.Frame.Min.X, fr.Frame.Min.Y, fr.Frame.Dx(), fr.Frame.Dy(), yoffset, sizes[i].X+s.Spacing, fr.Page)
	}
	baked := &bakedFont{fnt: out.Bytes(), pageNames: pageNames}
	for _, img := range pageImages {
		var pb bytes.Buffer
		if err := png.Encode(&pb, img); err != nil {
			return nil, err
		}
		baked.pages = append(baked.pages, pb.Bytes())
	}
	return baked, nil
}

// frameName names the packed frame of the glyph of r, unique per character.
func frameName(r rune) string {
	return fmt.Sprintf("U+%04X", r)
}

// allBaked reports whether every character of letters is in baked.
func allBaked(baked map[rune]bool, letters string) bool {
	for _, r := range letters {
		if !baked[r] {
			return false
		}
	}
	return true
}

type kernPairCandidate struct {
	aPos, cPos    int32
	leftIdx       sfnt.GlyphIndex
	rightIdx      sfnt.GlyphIndex
	first, second rune
}

// extractFormat0KernPairs scans a raw OpenType/TrueType SFNT font's format-0
// horizontal 'kern' subtable (matching golang.org/x/image/font/sfnt's parseKern
// rules) to enumerate only the kerning pairs whose glyphs are in glyphs, in
// exact (aPos, cPos) order. It returns handled=false whenever the font carries
// a GPOS table or a kern layout sfnt might handle differently, so callers fall
// back to the full N*N f.Kern scan.
func extractFormat0KernPairs(data []byte, glyphs []fontGlyph) ([]kernPairCandidate, bool) {
	if len(data) < 12 {
		return nil, false
	}
	// SFNT offset table: 4-byte sfntVersion, 2-byte numTables. Reject TTC collections.
	if data[0] == 't' && data[1] == 't' && data[2] == 'c' && data[3] == 'f' {
		return nil, false
	}
	numTables := int(binary.BigEndian.Uint16(data[4:6]))
	if len(data) < 12+numTables*16 {
		return nil, false
	}
	var kernOff, kernLen uint32
	hasKern := false
	for i := range numTables {
		rec := data[12+i*16 : 12+(i+1)*16]
		tag := binary.BigEndian.Uint32(rec[0:4])
		switch tag {
		case 0x47504F53: // "GPOS" — sfnt prefers GPOS kerning when present
			return nil, false
		case 0x6B65726E: // "kern"
			kernOff = binary.BigEndian.Uint32(rec[8:12])
			kernLen = binary.BigEndian.Uint32(rec[12:16])
			hasKern = true
		}
	}
	if !hasKern || kernLen == 0 {
		return nil, true
	}
	if uint64(kernOff)+uint64(kernLen) > uint64(len(data)) {
		return nil, false
	}
	kern := data[kernOff : kernOff+kernLen]
	if len(kern) < 4 {
		return nil, false
	}
	version := binary.BigEndian.Uint16(kern[0:2])
	switch version {
	case 0:
		if binary.BigEndian.Uint16(kern[2:4]) == 0 {
			return nil, true
		}
	case 1:
		// Matches sfnt.parseKern: Apple version 1 kern tables with 0,0 are ignored.
		if kern[2] == 0 && kern[3] == 0 {
			return nil, true
		}
		return nil, false
	default:
		return nil, false
	}
	// OpenType kern version 0 subtable header (6 bytes) + format 0 header (8 bytes).
	// sfnt uses only the first subtable and requires subtable version==0, format==0, coverage==0x01.
	if len(kern) < 4+6+8 {
		return nil, false
	}
	sub := kern[4:]
	if binary.BigEndian.Uint16(sub[0:2]) != 0 {
		return nil, false
	}
	subLenU16 := binary.BigEndian.Uint16(sub[2:4])
	if int(subLenU16) < 6 || len(sub) < int(subLenU16) {
		return nil, false
	}
	if sub[4] != 0 || sub[5] != 0x01 {
		return nil, false
	}
	fmt0 := sub[6:]
	nPairs := int(binary.BigEndian.Uint16(fmt0[0:2]))
	need := 8 + 6*nPairs
	if len(fmt0) < need || subLenU16-6 != uint16(need) {
		return nil, false
	}
	if nPairs == 0 {
		return nil, true
	}

	// Build a compact glyph-index -> glyph-positions lookup table.
	// Using a flat intrusive list handles the rare case where multiple runes
	// map to the same glyph index without allocating per-entry slices.
	var maxGI sfnt.GlyphIndex
	for _, g := range glyphs {
		if g.index > maxGI {
			maxGI = g.index
		}
	}
	if maxGI == 0 {
		return nil, true
	}
	// Guard against pathological glyph index values (e.g. > 65535 is impossible for uint16).
	firstPos := make([]int32, int(maxGI)+1)
	for i := range firstPos {
		firstPos[i] = -1
	}
	nextPos := make([]int32, len(glyphs))
	// Walk backwards so linked lists are naturally ordered in ascending glyph index.
	for i := len(glyphs) - 1; i >= 0; i-- {
		gi := glyphs[i].index
		if gi == 0 {
			continue
		}
		nextPos[i] = firstPos[gi]
		firstPos[gi] = int32(i)
	}

	entries := fmt0[8 : 8+6*nPairs]
	var pairs []kernPairCandidate
	var prevKey uint32
	hasPrev := false
	for i := range nPairs {
		off := i * 6
		left := sfnt.GlyphIndex(binary.BigEndian.Uint16(entries[off : off+2]))
		right := sfnt.GlyphIndex(binary.BigEndian.Uint16(entries[off+2 : off+4]))
		val := int16(binary.BigEndian.Uint16(entries[off+4 : off+6]))
		if val == 0 || left == 0 || right == 0 || left > maxGI || right > maxGI {
			continue
		}
		aHead := firstPos[left]
		if aHead < 0 {
			continue
		}
		cHead := firstPos[right]
		if cHead < 0 {
			continue
		}
		key := uint32(left)<<16 | uint32(right)
		if hasPrev && key == prevKey {
			continue
		}
		prevKey = key
		hasPrev = true
		for a := aHead; a >= 0; a = nextPos[a] {
			ga := glyphs[a]
			for c := cHead; c >= 0; c = nextPos[c] {
				gc := glyphs[c]
				pairs = append(pairs, kernPairCandidate{
					aPos:     a,
					cPos:     c,
					leftIdx:  left,
					rightIdx: right,
					first:    ga.r,
					second:   gc.r,
				})
			}
		}
	}
	if len(pairs) > 1 {
		slices.SortFunc(pairs, func(x, y kernPairCandidate) int {
			if x.aPos != y.aPos {
				return cmp.Compare(x.aPos, y.aPos)
			}
			return cmp.Compare(x.cPos, y.cPos)
		})
	}
	return pairs, true
}

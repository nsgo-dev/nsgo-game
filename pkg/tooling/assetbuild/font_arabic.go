package assetbuild

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"

	"github.com/go-text/typesetting/di"
	gtfont "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/shaping"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/vector"
)

// A bitmap font draws Arabic joined only through the presentation forms of its letters (text.ArabicPresentationForms), so a font baked with Arabic letters also bakes their forms. A form the font maps in its cmap bakes as any other character; many fonts reach their joined forms only through OpenType substitution, so for those the form is the glyphs that shaping its letters in the form's context gives: a zero width joiner on each side the form joins.

// arabicShaper draws presentation forms the way a font's own shaping does.
type arabicShaper struct {
	face   *gtfont.Face
	sf     *sfnt.Font
	buf    *sfnt.Buffer
	size   int
	ascent int
	// skip holds the glyphs that the joiners around a form shape to: the font's space and zero width joiner, which draw nothing.
	skip   map[gtfont.GID]bool
	shaper shaping.HarfbuzzShaper
}

func newArabicShaper(data []byte, sf *sfnt.Font, buf *sfnt.Buffer, size, ascent int) (*arabicShaper, error) {
	face, err := gtfont.ParseTTF(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse font for Arabic shaping: %w", err)
	}
	s := &arabicShaper{face: face, sf: sf, buf: buf, size: size, ascent: ascent, skip: map[gtfont.GID]bool{}}
	for _, r := range []rune{' ', '\u200D'} {
		if gid, ok := face.NominalGlyph(r); ok {
			s.skip[gid] = true
		}
	}
	return s, nil
}

// glyph shapes form's letters with a zero width joiner on each side the form joins and draws the glyphs they give as one, positioned as shaping places them. It reports false when shaping gives no glyph for them, such as for a font without the letters, or gives a joined form or a ligature only the letters' own glyphs (unshaped).
func (s *arabicShaper) glyph(form text.ArabicForm) (fontGlyph, bool) {
	var in []rune
	start := 0
	if form.JoinsBefore {
		in = append(in, '\u200D')
		start = 1
	}
	in = append(in, []rune(form.Letters)...)
	end := len(in)
	if form.JoinsAfter {
		in = append(in, '\u200D')
	}
	out := s.shaper.Shape(shaping.Input{
		Text:      in,
		RunStart:  0,
		RunEnd:    len(in),
		Direction: di.DirectionRTL,
		Face:      s.face,
		Size:      fixed.I(s.size),
		Script:    language.Arabic,
		Language:  language.NewLanguage("ar"),
	})
	// Shaped right-to-left text comes in visual order, so the pen moves right; y in the font's glyphs grows down, the shaper's offsets up.
	var segs sfnt.Segments
	var pen, origin, advance fixed.Int26_6
	var gids []gtfont.GID
	for _, g := range out.Glyphs {
		ours := g.TextIndex() < end && g.TextIndex()+g.RunesCount() > start && !s.skip[g.GlyphID]
		if ours {
			if g.GlyphID == 0 {
				return fontGlyph{}, false
			}
			if len(gids) == 0 {
				origin = pen
			}
			gids = append(gids, g.GlyphID)
			glyphSegs, err := s.sf.LoadGlyph(s.buf, sfnt.GlyphIndex(g.GlyphID), fixed.I(s.size), nil)
			if err != nil {
				return fontGlyph{}, false
			}
			d := fixed.Point26_6{X: pen + g.XOffset, Y: -g.YOffset}
			for _, seg := range glyphSegs {
				for i := range seg.Args {
					seg.Args[i] = seg.Args[i].Add(d)
				}
				segs = append(segs, seg)
			}
			advance += g.Advance
		}
		pen += g.Advance
	}
	if len(gids) == 0 || s.unshaped(form, gids) {
		return fontGlyph{}, false
	}
	for i := range segs {
		for j := range segs[i].Args {
			segs[i].Args[j].X -= origin
		}
	}
	g := fontGlyph{r: form.Rune, xadvance: advance.Round()}
	if len(gids) == 1 {
		g.index = sfnt.GlyphIndex(gids[0])
	}
	if len(segs) == 0 {
		return g, true
	}
	dr, img := rasterizeSegments(segs, fixed.P(0, s.ascent))
	g.xoffset, g.yoffset, g.img = dr.Min.X, dr.Min.Y, img
	return g, true
}

// unshaped reports whether gids, the glyphs shaping gave form, are only the font's own glyphs for form's letters although form joins a neighbor or is a ligature: a font without substitutions for those letters, such as one with no GSUB, shapes every form to the isolated letter, and baking that as a joined form would have its neighbors connect toward a letter that does not connect back.
func (s *arabicShaper) unshaped(form text.ArabicForm, gids []gtfont.GID) bool {
	letters := []rune(form.Letters)
	if !form.JoinsBefore && !form.JoinsAfter && len(letters) == 1 {
		return false // an isolated form is the letter's own glyph
	}
	nominal := map[gtfont.GID]bool{}
	for _, r := range letters {
		if gid, ok := s.face.NominalGlyph(r); ok {
			nominal[gid] = true
		}
	}
	for _, gid := range gids {
		if !nominal[gid] {
			return false
		}
	}
	return true
}

// rasterizeSegments draws segs with their origin at dot as golang.org/x/image/font/opentype's Face.Glyph draws one glyph (v0.48.0 font/opentype/opentype.go:153), as white ink with the coverage as alpha, and returns the pixel rectangle it covers relative to dot's pixel grid.
func rasterizeSegments(segs sfnt.Segments, dot fixed.Point26_6) (image.Rectangle, *image.NRGBA) {
	b := segs.Bounds().Add(dot)
	dr := image.Rect(b.Min.X.Floor(), b.Min.Y.Floor(), b.Max.X.Ceil(), b.Max.Y.Ceil())
	biasX := dot.X - fixed.Int26_6(dr.Min.X<<6)
	biasY := dot.Y - fixed.Int26_6(dr.Min.Y<<6)
	pt := func(p fixed.Point26_6) (float32, float32) {
		return float32(p.X+biasX) / 64, float32(p.Y+biasY) / 64
	}
	var r vector.Rasterizer
	r.Reset(dr.Dx(), dr.Dy())
	r.DrawOp = draw.Src
	for _, seg := range segs {
		switch seg.Op {
		case sfnt.SegmentOpMoveTo:
			r.MoveTo(pt(seg.Args[0]))
		case sfnt.SegmentOpLineTo:
			r.LineTo(pt(seg.Args[0]))
		case sfnt.SegmentOpQuadTo:
			x1, y1 := pt(seg.Args[0])
			x2, y2 := pt(seg.Args[1])
			r.QuadTo(x1, y1, x2, y2)
		case sfnt.SegmentOpCubeTo:
			x1, y1 := pt(seg.Args[0])
			x2, y2 := pt(seg.Args[1])
			x3, y3 := pt(seg.Args[2])
			r.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	mask := image.NewAlpha(image.Rect(0, 0, dr.Dx(), dr.Dy()))
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	img := image.NewNRGBA(mask.Bounds())
	for i, a := range mask.Pix {
		img.SetNRGBA(i%dr.Dx(), i/dr.Dx(), color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: a})
	}
	return dr, img
}

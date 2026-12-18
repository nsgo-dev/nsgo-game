package text

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// SDFOptions configures how an SDFFont lays out and draws text.
//
// Its zero value draws opaque white, left-aligned, at the font's own size, with no outline or wrapping.
type SDFOptions struct {
	// Effects configures outline (in points, used when Outline and OutlineColor below are both 0), drop shadow, underline, and strikethrough.
	Effects TextEffects
	// Size is the em size the text is drawn at, in points; 0 means the font's Size. DrawWorld ignores it and takes the size from WorldText.
	Size float32
	// MaxWidth wraps lines to fit within MaxWidth when > 0 and defines the alignment box [x, x+MaxWidth] for centered, right, start, and end alignment, as Options.MaxWidth does. It is in points for Draw and in world units for DrawWorld.
	MaxWidth float32
	// Wrap selects how lines break when MaxWidth > 0 (WrapDefault uses WrapWordSmart).
	Wrap Wrap
	// LineBreak controls CJK prohibited-character (kinsoku) strictness (LineBreakStrict or LineBreakNormal).
	LineBreak LineBreakStyle
	// Overrun controls how text exceeding MaxWidth or MaxLines is clipped or ellipsized.
	Overrun Overrun
	// MaxLines caps the number of laid-out lines when > 0.
	MaxLines int
	// Direction controls bidirectional visual ordering and logical alignment (AlignStart, AlignEnd) for laid-out paragraphs (DirectionAuto detects each paragraph's base direction from its first strong character).
	Direction RichDirection
	// Align is the horizontal alignment of each line.
	Align Align
	// LineSpacing is extra vertical space between lines, in ems.
	LineSpacing float32
	// Color is the text's fill color; 0 means opaque white.
	Color core.Color
	// Alpha is the text's opacity from 0 to 1; 0 means 1, and a negative alpha draws nothing. Changing it, as a fading damage number does, reuses the glyphs already resolved.
	Alpha float32
	// Outline is the width of an outline around each glyph, in ems; 0 draws none. It cannot reach past the font's distance field, DistanceRange/2 - DistanceRangeMiddle atlas pixels outside the outline, and stops there.
	Outline float32
	// OutlineColor is the outline's color; 0 draws no outline.
	OutlineColor core.Color
	// PixelScale is the device pixels a point covers, so glyphs are resolved at the screen's density; 0 means 1.
	PixelScale float32
}

func (o SDFOptions) style() sdfStyle {
	return o.styleForEm(0)
}

func (o SDFOptions) styleForEm(emSize float32) sdfStyle {
	outline, outlineColor := o.Outline, o.OutlineColor
	if outline == 0 && outlineColor == 0 && o.Effects.hasOutline() {
		outlineColor = o.Effects.OutlineColor
		if emSize > 0 && finite32(emSize) {
			outline = o.Effects.Outline / emSize
		} else {
			outline = o.Effects.Outline
		}
	}
	st := sdfStyle{color: o.Color, outlineColor: outlineColor}
	if st.color == 0 {
		st.color = 0xffffffff
	}
	if outline > 0 && outlineColor&0xff != 0 && finite32(outline) {
		st.outline = outline
	} else {
		st.outlineColor = 0
	}
	return st
}

func (o SDFOptions) pixelScale() float32 {
	if o.PixelScale > 0 && finite32(o.PixelScale) {
		return o.PixelScale
	}
	return 1
}

// emScale returns the points (or world units) per atlas pixel for an em of size, the font's Size when size is 0.
func (f *SDFFont) emScale(size float32) float32 {
	if size == 0 {
		return 1
	}
	return size / f.Size
}

// layoutOptions returns the Options that lay out text at scale points per atlas pixel: MaxWidth stays in the caller's units, and LineSpacing turns from ems into them.
func (f *SDFFont) layoutOptions(o SDFOptions, scale float32) Options {
	return Options{
		MaxWidth:    o.MaxWidth,
		Wrap:        o.Wrap,
		LineBreak:   o.LineBreak,
		Overrun:     o.Overrun,
		MaxLines:    o.MaxLines,
		Direction:   o.Direction,
		Align:       o.Align,
		Scale:       scale,
		LineSpacing: o.LineSpacing * f.Size * scale,
	}
}

// MissingRunes returns the sorted, deduplicated non-control runes in s that f
// has no glyph for. Control characters (such as newlines and tabs) are ignored.
func (f *SDFFont) MissingRunes(s string) []rune {
	if f == nil {
		return (*Font)(nil).MissingRunes(s)
	}
	return f.layoutFont().MissingRunes(s)
}

// Measure returns the bounding width and height, in points, of s laid out with opts.
func (f *SDFFont) Measure(s string, opts SDFOptions) core.Size {
	if f == nil || opts.Size < 0 {
		return core.Size{}
	}
	return f.layoutFont().Measure(s, f.layoutOptions(opts, f.emScale(opts.Size)))
}

// Layout computes the placements, in points, of all visible glyphs in s starting at (x, y), the top left of its first line.
func (f *SDFFont) Layout(s string, x, y float32, opts SDFOptions) []GlyphPlacement {
	if f == nil || opts.Size < 0 {
		return nil
	}
	return f.layoutFont().Layout(s, x, y, f.layoutOptions(opts, f.emScale(opts.Size)))
}

// Draw draws s at (x, y), the top left of its first line, into d, each glyph resolved from the distance field at the size it is drawn at, so it stays sharp at any Size and PixelScale.
//
// The current transform of d is not known to Draw: under a scaling transform, set PixelScale to the device pixels a point then covers.
func (f *SDFFont) Draw(d *core.Drawing, s string, x, y float32, opts SDFOptions) {
	if f == nil || d == nil || s == "" || opts.Size < 0 || opts.Alpha < 0 {
		return
	}
	scale := f.emScale(opts.Size)
	emSize := opts.Size
	if emSize <= 0 {
		emSize = f.Size
	}
	lf := f.layoutFont()
	lo := f.layoutOptions(opts, scale)
	placements := lf.Layout(s, x, y, lo)
	fx := opts.Effects
	hasLines := fx.Underline || fx.Strike
	var spans []bitmapLineSpan
	if hasLines {
		res := LayoutLines(s, lf.lineLayoutOptions(lo), func(line string) float32 {
			return lf.measureLogicalLine(line, scale)
		})
		lineStep := f.LineHeight*scale + lo.LineSpacing
		for i, rawLine := range res.Lines {
			baseDir := resolveBaseDirection(lo.Direction, res.lineDir(i))
			line := lf.visualLineDir(rawLine, baseDir)
			w := lf.measureLine(line, scale)
			if w > 0 {
				spans = append(spans, bitmapLineSpan{
					startX: alignedX(x, w, lo.MaxWidth, resolveAlign(lo.Align, baseDir)),
					width:  w,
					topY:   y + float32(i)*lineStep,
				})
			}
		}
	}
	if len(placements) == 0 && len(spans) == 0 {
		return
	}
	st, ps := opts.styleForEm(emSize), opts.pixelScale()
	outlinePts := st.outline * emSize

	f.beginAlpha(d, opts.Alpha)

	if fx.hasShadow() {
		sdx, sdy := float32(fx.Shadow.X), float32(fx.Shadow.Y)
		shadowStyle := sdfStyle{color: fx.ShadowColor}
		if st.outline > 0 {
			shadowStyle.outline = st.outline
			shadowStyle.outlineColor = fx.ShadowColor
		}
		for _, p := range placements {
			f.drawGlyph(d, p.Glyph, math2d.Affine{A: scale, D: scale, Tx: p.X + sdx, Ty: p.Y + sdy}, ps, shadowStyle)
		}
		if len(spans) > 0 {
			f.drawSDFDecorations(d, spans, scale, sdx, sdy, outlinePts, fx.ShadowColor, fx.Underline, fx.Strike)
		}
	}

	if st.outline > 0 && len(spans) > 0 {
		f.drawSDFDecorations(d, spans, scale, 0, 0, outlinePts, st.outlineColor, fx.Underline, fx.Strike)
	}

	for _, p := range placements {
		f.drawGlyph(d, p.Glyph, math2d.Affine{A: scale, D: scale, Tx: p.X, Ty: p.Y}, ps, st)
	}

	if len(spans) > 0 {
		f.drawSDFDecorations(d, spans, scale, 0, 0, 0, st.color, fx.Underline, fx.Strike)
	}

	f.endAlpha(d, opts.Alpha)
}

func (f *SDFFont) drawSDFDecorations(d *core.Drawing, spans []bitmapLineSpan, scale, dx, dy, pad float32, col core.Color, underline, strike bool) {
	if len(spans) == 0 || (!underline && !strike) || col&0xff == 0 {
		return
	}
	d.Save()
	d.SetFillColor(col)
	for _, sp := range spans {
		m := bitmapDecorationMetrics(sp.topY, f.LineHeight, f.Base, scale)
		if underline {
			d.FillRect(sp.startX+dx-pad, m.underlineY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
		}
		if strike {
			d.FillRect(sp.startX+dx-pad, m.strikeY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
		}
	}
	d.Restore()
}

func (f *SDFFont) beginAlpha(d *core.Drawing, alpha float32) {
	if alpha > 0 && alpha < 1 {
		d.Save()
		d.SetAlpha(alpha)
	}
}

func (f *SDFFont) endAlpha(d *core.Drawing, alpha float32) {
	if alpha > 0 && alpha < 1 {
		d.Restore()
	}
}

// drawGlyph draws g with m mapping the glyph's atlas rectangle, from (0, 0) at its top left in atlas pixels, into d. The glyph is resolved at the scale m has on average (the square root of its determinant), times pixelScale.
func (f *SDFFont) drawGlyph(d *core.Drawing, g Glyph, m math2d.Affine, pixelScale float32, st sdfStyle) {
	det := m.A*m.D - m.B*m.C
	scale := float32(math.Sqrt(math.Abs(float64(det)))) * pixelScale
	e, ok := f.glyphImage(g, scale, st)
	if !ok {
		return
	}
	iw := float32(e.img.Pixels.Rect.Dx())
	ih := float32(e.img.Pixels.Rect.Dy())
	// The image's pixel (i, j) is the glyph's atlas point (i/q, j/q).
	inv := 1 / e.scale
	if m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 {
		d.DrawImageFrom(e.img, 0, 0, iw, ih, m.Tx, m.Ty, iw*inv*m.A, ih*inv*m.D)
		return
	}
	d.Save()
	d.Transform(m.A*inv, m.B*inv, m.C*inv, m.D*inv, m.Tx, m.Ty)
	d.DrawImageFrom(e.img, 0, 0, iw, ih, 0, 0, iw, ih)
	d.Restore()
}

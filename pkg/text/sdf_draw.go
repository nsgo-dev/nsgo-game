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
	// Gradient applies a multi-stop linear gradient fill to rendered text when active.
	Gradient *TextGradient
	// Size is the em size the text is drawn at, in points; 0 means the font's Size. DrawWorld ignores it and takes the size from WorldText.
	Size float32
	// MaxWidth wraps lines to fit within MaxWidth when > 0 and defines the alignment box [x, x+MaxWidth] for centered, right, start, end, and justified alignment, as Options.MaxWidth does. It is in points for Draw and in world units for DrawWorld.
	MaxWidth float32
	// MaxHeight constrains the text box height in points when > 0. Used by FitToBox auto-shrink, height-based overrun capping, and column wrapping in WritingVerticalRL.
	MaxHeight float32
	// FitToBox deterministically scales overflowing text down within [MinScale, 1] of Size to fit (MaxWidth, MaxHeight), falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale factor bound for FitToBox relative to Size (in (0, 1]); when <= 0 it defaults to 0.1, and values above 1 clamp to 1.
	MinScale float32
	// Wrap selects how lines break when MaxWidth > 0 (or MaxHeight > 0 in WritingVerticalRL). WrapDefault uses WrapWordSmart.
	Wrap Wrap
	// LineBreak controls CJK prohibited-character (kinsoku) strictness (LineBreakStrict or LineBreakNormal).
	LineBreak LineBreakStyle
	// Overrun controls how text exceeding MaxWidth, MaxHeight, or MaxLines is clipped or ellipsized.
	Overrun Overrun
	// MaxLines caps the number of laid-out lines (or columns in WritingVerticalRL) when > 0.
	MaxLines int
	// Direction controls bidirectional visual ordering and logical alignment (AlignStart, AlignEnd, AlignJustify) for laid-out paragraphs (DirectionAuto detects each paragraph's base direction from its first strong character).
	Direction RichDirection
	// Align is the alignment of each line (or column in WritingVerticalRL).
	Align Align
	// WritingMode selects horizontal line layout (WritingHorizontal) or vertical CJK top-to-bottom, right-to-left column layout (WritingVerticalRL).
	WritingMode WritingMode
	// TabWidth sets a repeating tab stop interval in points when > 0. When 0 and TabStops is empty, '\t' advances to the next multiple of four space advances.
	TabWidth float32
	// TabStops sets explicit tab stop positions in points from the start of a line (or top of a column in WritingVerticalRL).
	TabStops []float32
	// LineSpacing is extra vertical space between lines (or horizontal space between columns in WritingVerticalRL), in ems.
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

// layoutOptions returns the Options that lay out text at scale points per atlas pixel: MaxWidth/MaxHeight stay in the caller's units, and LineSpacing turns from ems into them.
func (f *SDFFont) layoutOptions(o SDFOptions, scale float32) Options {
	var minScale float32
	if finite32(o.MinScale) && o.MinScale > 0 {
		minScale = scale * o.MinScale
	}
	return Options{
		Gradient:    o.Gradient,
		MaxWidth:    o.MaxWidth,
		MaxHeight:   o.MaxHeight,
		FitToBox:    o.FitToBox,
		MinScale:    minScale,
		Wrap:        o.Wrap,
		LineBreak:   o.LineBreak,
		Overrun:     o.Overrun,
		MaxLines:    o.MaxLines,
		Direction:   o.Direction,
		Align:       o.Align,
		WritingMode: o.WritingMode,
		TabWidth:    o.TabWidth,
		TabStops:    o.TabStops,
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
	if f.dyn != nil {
		return f.dyn.MissingRunes(s)
	}
	return f.layoutFont().MissingRunes(s)
}

// Measure returns the bounding width and height, in points, of s laid out with opts.
func (f *SDFFont) Measure(s string, opts SDFOptions) core.Size {
	if f == nil {
		return core.Size{}
	}
	if f.dyn != nil {
		return f.dyn.Measure(s, opts)
	}
	return f.measureUnlocked(s, opts)
}

func (f *SDFFont) measureUnlocked(s string, opts SDFOptions) core.Size {
	if f == nil || !finite32(opts.Size) || opts.Size < 0 {
		return core.Size{}
	}
	return f.layoutFont().Measure(s, f.layoutOptions(opts, f.emScale(opts.Size)))
}

// Layout computes the placements, in points, of all visible glyphs in s starting at (x, y), the top left of its first line.
func (f *SDFFont) Layout(s string, x, y float32, opts SDFOptions) []GlyphPlacement {
	if f == nil {
		return nil
	}
	if f.dyn != nil {
		return f.dyn.Layout(s, x, y, opts)
	}
	return f.layoutUnlocked(s, x, y, opts)
}

func (f *SDFFont) layoutUnlocked(s string, x, y float32, opts SDFOptions) []GlyphPlacement {
	if f == nil || !finite32(opts.Size) || opts.Size < 0 {
		return nil
	}
	return f.layoutFont().Layout(s, x, y, f.layoutOptions(opts, f.emScale(opts.Size)))
}

func sdfPlacementAffine(p GlyphPlacement, scale, dx, dy float32) math2d.Affine {
	if !p.Rotated {
		return math2d.Affine{A: scale, D: scale, Tx: p.X + dx, Ty: p.Y + dy}
	}
	cx := p.X + dx + p.W*0.5
	cy := p.Y + dy + p.H*0.5
	return math2d.Affine{
		A:  0,
		B:  scale,
		C:  -scale,
		D:  0,
		Tx: cx + p.H*0.5,
		Ty: cy - p.W*0.5,
	}
}

// Draw draws s at (x, y), the top left of its first line, into d, each glyph resolved from the distance field at the size it is drawn at, so it stays sharp at any Size and PixelScale.
//
// The current transform of d is not known to Draw: under a scaling transform, set PixelScale to the device pixels a point then covers.
func (f *SDFFont) Draw(d *core.Drawing, s string, x, y float32, opts SDFOptions) {
	if f == nil {
		return
	}
	if f.dyn != nil {
		f.dyn.Draw(d, s, x, y, opts)
		return
	}
	f.drawUnlocked(d, s, x, y, opts)
}

func (f *SDFFont) drawUnlocked(d *core.Drawing, s string, x, y float32, opts SDFOptions) {
	if f == nil || d == nil || s == "" || !finite32(opts.Size) || !finite32(opts.Alpha) || opts.Size < 0 || opts.Alpha < 0 {
		return
	}
	baseScale := f.emScale(opts.Size)
	sc, ownedScratch := f.acquireDrawScratch()
	defer f.releaseDrawScratch(ownedScratch)
	lf := f.layoutFontInto(&sc.lf)
	lo := f.layoutOptions(opts, baseScale)
	effScale, effSpacing, effTC, maxW, maxH := lf.resolveFontLayoutOptions(s, lo)
	emSize := effScale * f.Size
	if emSize <= 0 {
		emSize = f.Size
	}
	c := &sc.bitmap
	lf.layoutIntoCacheResolved(c, s, x, y, lo, effScale, effSpacing, effTC, maxW, maxH)
	placements := c.placements
	fx := opts.Effects
	hasLines := fx.Underline || fx.Strike
	var spans []bitmapLineSpan
	if hasLines {
		spans = c.lineSpans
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
			f.drawGlyph(d, p.Glyph, sdfPlacementAffine(p, effScale, sdx, sdy), ps, shadowStyle)
		}
		if len(spans) > 0 {
			f.drawSDFDecorations(d, spans, effScale, sdx, sdy, outlinePts, fx.ShadowColor, nil, fx.Underline, fx.Strike)
		}
	}

	if st.outline > 0 && len(spans) > 0 {
		f.drawSDFDecorations(d, spans, effScale, 0, 0, outlinePts, st.outlineColor, nil, fx.Underline, fx.Strike)
	}

	if opts.Gradient.Active() {
		ng := normalizeGradient(opts.Gradient)
		globalBox, lineBoxes := placementsGradientBoxes(placements, opts.Gradient.PerLine)
		for _, p := range placements {
			box := globalBox
			if opts.Gradient.PerLine {
				if lb, ok := lineBoxes[p.Line]; ok && lb.valid() {
					box = lb
				}
			}
			f.drawGlyphGradient(d, p.Glyph, sdfPlacementAffine(p, effScale, 0, 0), ps, st, ng, box)
		}
	} else {
		for _, p := range placements {
			f.drawGlyph(d, p.Glyph, sdfPlacementAffine(p, effScale, 0, 0), ps, st)
		}
	}

	if len(spans) > 0 {
		f.drawSDFDecorations(d, spans, effScale, 0, 0, 0, st.color, opts.Gradient, fx.Underline, fx.Strike)
	}

	f.endAlpha(d, opts.Alpha)
}

func (f *SDFFont) drawSDFDecorations(d *core.Drawing, spans []bitmapLineSpan, scale, dx, dy, pad float32, col core.Color, grad *TextGradient, underline, strike bool) {
	useGrad := grad.Active()
	if len(spans) == 0 || (!underline && !strike) || (!useGrad && col&0xff == 0) {
		return
	}
	d.Save()
	var ng normalizedGradient
	if useGrad {
		ng = normalizeGradient(grad)
		if !grad.PerLine {
			minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
			maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
			for _, sp := range spans {
				h := f.LineHeight * scale
				if sp.vertical {
					h = sp.height
				}
				minX = min(minX, sp.startX)
				minY = min(minY, sp.topY)
				maxX = max(maxX, sp.startX+sp.width)
				maxY = max(maxY, sp.topY+h)
			}
			d.SetFillGradient((gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}).toCanvasLinear(ng))
		}
	} else {
		d.SetFillColor(col)
	}
	for _, sp := range spans {
		if useGrad && grad.PerLine {
			h := f.LineHeight * scale
			if sp.vertical {
				h = sp.height
			}
			d.SetFillGradient((gradientBox{x: sp.startX, y: sp.topY, w: sp.width, h: h}).toCanvasLinear(ng))
		}
		m := bitmapDecorationMetrics(sp.topY, f.LineHeight, f.Base, scale)
		if sp.vertical {
			if underline {
				d.FillRect(sp.startX+sp.width+dx-pad, sp.topY+dy-pad, m.thickness+2*pad, sp.height+2*pad)
			}
			if strike {
				d.FillRect(sp.startX+sp.width*0.5-m.thickness*0.5+dx-pad, sp.topY+dy-pad, m.thickness+2*pad, sp.height+2*pad)
			}
			continue
		}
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

// resolveLiveGlyph returns the live atlas glyph for g. For dynamic fonts it ensures
// g.ID is currently resident in an atlas page (re-rasterizing on demand if evicted) and
// returns false if the glyph cannot be resolved, preventing stale/corrupted draws.
func (f *SDFFont) resolveLiveGlyph(g Glyph) (Glyph, bool) {
	if f.dyn == nil {
		return g, true
	}
	if cur, ok := f.Glyphs[g.ID]; ok {
		if cur.Frame.W > 0 && cur.Frame.H > 0 {
			f.dyn.touchPageRLocked(cur.Page)
		}
		return cur, true
	}
	if f.dyn.ensureRuneLocked(g.ID) {
		if cur, ok := f.Glyphs[g.ID]; ok {
			return cur, true
		}
	}
	return Glyph{}, false
}

// drawGlyph draws g with m mapping the glyph's atlas rectangle, from (0, 0) at its top left in atlas pixels, into d. The glyph is resolved at the scale m has on average (the square root of its determinant), times pixelScale.
func (f *SDFFont) drawGlyph(d *core.Drawing, g Glyph, m math2d.Affine, pixelScale float32, st sdfStyle) {
	live, ok := f.resolveLiveGlyph(g)
	if !ok {
		return
	}
	g = live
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

func (f *SDFFont) drawGlyphGradient(d *core.Drawing, g Glyph, m math2d.Affine, pixelScale float32, st sdfStyle, ng normalizedGradient, box gradientBox) {
	live, ok := f.resolveLiveGlyph(g)
	if !ok {
		return
	}
	g = live
	det := m.A*m.D - m.B*m.C
	scale := float32(math.Sqrt(math.Abs(float64(det)))) * pixelScale
	if !(scale > 0) || math.IsInf(float64(scale), 0) {
		return
	}
	halfLen := (math.Abs(ng.dx)*float64(box.w) + math.Abs(ng.dy)*float64(box.h)) * 0.5
	var t0, dtX, dtY float64
	if halfLen > 1e-6 {
		bcx := float64(box.x) + float64(box.w)*0.5
		bcy := float64(box.y) + float64(box.h)*0.5
		inv2L := 1.0 / (2.0 * halfLen)
		invScale := 1.0 / float64(scale)
		// World point for pixel (i, j) at center (i+0.5, j+0.5):
		// ax = (i+0.5)*invScale, ay = (j+0.5)*invScale
		// wx = m.A*ax + m.C*ay + m.Tx, wy = m.B*ax + m.D*ay + m.Ty
		t0 = 0.5 + ((float64(m.Tx)-bcx)*ng.dx+(float64(m.Ty)-bcy)*ng.dy)*inv2L
		dtX = (float64(m.A)*ng.dx + float64(m.B)*ng.dy) * invScale * inv2L
		dtY = (float64(m.C)*ng.dx + float64(m.D)*ng.dy) * invScale * inv2L
	}
	e, ok := f.glyphImageGradient(g, scale, st, t0, dtX, dtY, ng)
	if !ok {
		return
	}
	iw := float32(e.img.Pixels.Rect.Dx())
	ih := float32(e.img.Pixels.Rect.Dy())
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

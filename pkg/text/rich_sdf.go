package text

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

// LayoutRichSDF lays out rt using signed-distance-field font metrics and opts.
//
// Scale defaults to 1 (drawing at font.Size); set opts.Scale to size / font.Size
// to target a specific em size in points. The returned RichLayout can be drawn
// with DrawRichLayout and queried with LinkBounds, LinkAt, GlyphAt, CaretAt,
// and SelectionBounds.
func LayoutRichSDF(font *SDFFont, rt RichText, opts RichOptions) RichLayout {
	if font == nil || len(rt.Tokens) == 0 || opts.Scale < 0 {
		return RichLayout{}
	}
	opts.BoldFont = nil
	opts.ItalicFont = nil
	opts.BoldItalicFont = nil
	layout := LayoutRich(font.layoutFont(), rt, opts)
	layout.sdfFont = font
	layout.sdfPixelScale = 1
	return layout
}

// DrawRichSDF lays out and draws rt at pos into d using a signed-distance-field font.
func DrawRichSDF(d *core.Drawing, font *SDFFont, rt RichText, pos core.Point, opts RichOptions) {
	if d == nil || font == nil || len(rt.Tokens) == 0 || opts.Scale < 0 || opts.Alpha < 0 {
		return
	}
	layout := LayoutRichSDF(font, rt, opts)
	DrawRichLayout(d, layout, pos, opts)
}

func drawSDFRichLayout(d *core.Drawing, layout RichLayout, pos core.Point, opts RichOptions, visibleLimit int) {
	f := layout.sdfFont
	if f == nil || d == nil {
		return
	}
	ox, oy := float32(pos.X), float32(pos.Y)
	baseAlpha := resolveAlpha(opts.Alpha)
	if baseAlpha <= 0 {
		return
	}
	ps := layout.sdfPixelScale
	if ps <= 0 {
		ps = 1
	}

	drawRichBgRects(d, layout.bgRects, ox, oy, baseAlpha, visibleLimit)

	f.beginAlpha(d, baseAlpha)

	sdfStyleFor := func(p RichPlacement, effColor core.Color, fx TextEffects) sdfStyle {
		emSize := f.Size * p.Scale
		if emSize <= 0 {
			emSize = f.Size
		}
		st := sdfStyle{color: effColor}
		if st.color == 0 {
			st.color = 0xffffffff
		}
		if fx.hasOutline() && emSize > 0 {
			st.outline = fx.Outline / emSize
			st.outlineColor = fx.OutlineColor
		}
		return st
	}

	drawGlyphAffine := func(p RichPlacement, dx, dy float32, st sdfStyle, useGrad bool, ng normalizedGradient, box gradientBox) {
		var m math2d.Affine
		if p.Rotated {
			cx := ox + p.X + dx + p.W*0.5
			cy := oy + p.Y + dy + p.H*0.5
			m = math2d.Affine{
				A:  0,
				B:  p.Scale,
				C:  -p.Scale,
				D:  0,
				Tx: cx + p.H*0.5,
				Ty: cy - p.W*0.5,
			}
		} else {
			m = math2d.Affine{A: p.Scale, D: p.Scale, Tx: ox + p.X + dx, Ty: oy + p.Y + dy}
			if p.FauxItalic {
				m.C = -fauxItalicShear * p.Scale
				m.Tx += fauxItalicShear * (p.BaselineY - p.Y)
			}
		}
		if useGrad {
			f.drawGlyphGradient(d, p.Glyph, m, ps, st, ng, box)
			if p.FauxBold {
				mBold := m
				mBold.Tx += p.Scale
				f.drawGlyphGradient(d, p.Glyph, mBold, ps, st, ng, box)
			}
			return
		}
		f.drawGlyph(d, p.Glyph, m, ps, st)
		if p.FauxBold {
			mBold := m
			mBold.Tx += p.Scale
			f.drawGlyph(d, p.Glyph, mBold, ps, st)
		}
	}

	useGrad := opts.Gradient.Active()
	var ng normalizedGradient
	var globalGradBox gradientBox
	var lineGradBoxes map[int]gradientBox
	if useGrad {
		ng = normalizeGradient(opts.Gradient)
		globalGradBox, lineGradBoxes = richPlacementsGradientBoxes(layout.Placements, ox, oy, opts.Gradient.PerLine)
	}

	drawSDFDecorationPass := func(mode uint8) {
		// mode 0 = shadow, 1 = outline, 2 = fill
		for _, p := range layout.Placements {
			if visibleLimit >= 0 && p.Index >= visibleLimit {
				continue
			}
			if p.Kind != TokenGlyph {
				continue
			}
			fx := mergeTextEffects(opts.Effects, p.Style.Effects)
			if !fx.Underline && !fx.Strike {
				continue
			}
			dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
			effColor := resolvePlacementColor(p, opts.Color, colOverride)
			st := sdfStyleFor(p, effColor, fx)
			emSize := f.Size * p.Scale
			if emSize <= 0 {
				emSize = f.Size
			}
			outlinePts := st.outline * emSize

			var col core.Color
			var offX, offY, pad float32
			applyGrad := false
			switch mode {
			case 0:
				if !fx.hasShadow() {
					continue
				}
				col = fx.ShadowColor
				offX, offY = float32(fx.Shadow.X), float32(fx.Shadow.Y)
				pad = outlinePts
			case 1:
				if outlinePts <= 0 {
					continue
				}
				col = st.outlineColor
				pad = outlinePts
			default:
				if useGrad && p.Style.Color == 0 && colOverride == nil {
					applyGrad = true
				} else {
					col = st.color
				}
			}
			if !applyGrad && (col == 0 || col == core.Transparent || col&0xff == 0) {
				continue
			}
			d.Save()
			if applyGrad {
				box := globalGradBox
				if opts.Gradient.PerLine {
					if lb, ok := lineGradBoxes[p.Line]; ok && lb.valid() {
						box = lb
					}
				}
				if box.valid() {
					d.SetFillGradient(box.toCanvasLinear(ng))
				} else {
					d.SetFillColor(st.color)
				}
			} else {
				d.SetFillColor(col)
			}
			if layout.vertical {
				dm := bitmapDecorationMetrics(oy+p.Y+dy, f.LineHeight, f.Base, p.Scale)
				colX, colW := ox+p.X+dx, p.W
				if p.Line >= 0 && p.Line < len(layout.Lines) {
					colX = ox + layout.Lines[p.Line].X + dx
					colW = layout.Lines[p.Line].Width
				}
				slotH := max(p.H, f.LineHeight*p.Scale)
				slotY := oy + p.BaselineY - slotH*0.5 + dy
				if fx.Underline {
					d.FillRect(colX+colW+offX-pad, slotY+offY-pad, dm.thickness+2*pad, slotH+2*pad)
				}
				if fx.Strike {
					d.FillRect(colX+colW*0.5-dm.thickness*0.5+offX-pad, slotY+offY-pad, dm.thickness+2*pad, slotH+2*pad)
				}
				d.Restore()
				continue
			}
			lineTop := oy + p.BaselineY - f.Base*p.Scale + dy
			if f.Base <= 0 {
				lineTop = oy + p.Y + dy
			}
			dm := bitmapDecorationMetrics(lineTop, f.LineHeight, f.Base, p.Scale)
			spanW := p.Glyph.XAdvance * p.Scale
			if spanW <= 0 {
				spanW = p.W
			}
			spanX := ox + p.X - p.Glyph.XOffset*p.Scale + dx
			if fx.Underline {
				d.FillRect(spanX+offX-pad, dm.underlineY+offY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
			if fx.Strike {
				d.FillRect(spanX+offX-pad, dm.strikeY+offY-pad, spanW+2*pad, dm.thickness+2*pad)
			}
			d.Restore()
		}
	}

	// Pass 1: Shadows (glyphs + decorations).
	for _, p := range layout.Placements {
		if visibleLimit >= 0 && p.Index >= visibleLimit {
			continue
		}
		if p.Kind != TokenGlyph {
			continue
		}
		fx := mergeTextEffects(opts.Effects, p.Style.Effects)
		if !fx.hasShadow() {
			continue
		}
		dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)
		st := sdfStyleFor(p, effColor, fx)
		shadowSt := sdfStyle{color: fx.ShadowColor}
		if st.outline > 0 {
			shadowSt.outline = st.outline
			shadowSt.outlineColor = fx.ShadowColor
		}
		drawGlyphAffine(p, dx+float32(fx.Shadow.X), dy+float32(fx.Shadow.Y), shadowSt, false, ng, globalGradBox)
	}
	drawSDFDecorationPass(0)

	// Pass 2: Decoration outlines behind main glyphs.
	drawSDFDecorationPass(1)

	// Pass 3: Main glyphs and inline icons.
	for _, p := range layout.Placements {
		if visibleLimit >= 0 && p.Index >= visibleLimit {
			continue
		}
		dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
		if p.Kind == TokenIcon {
			drawInlineIconDirect(d, p.Icon, ox+p.X+dx, oy+p.Y+dy, p.W, p.H)
			continue
		}
		if p.Kind != TokenGlyph {
			continue
		}
		fx := mergeTextEffects(opts.Effects, p.Style.Effects)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)
		st := sdfStyleFor(p, effColor, fx)
		applyGrad := useGrad && p.Style.Color == 0 && colOverride == nil
		box := globalGradBox
		if applyGrad && opts.Gradient.PerLine {
			if lb, ok := lineGradBoxes[p.Line]; ok && lb.valid() {
				box = lb
			}
		}
		drawGlyphAffine(p, dx, dy, st, applyGrad, ng, box)
	}

	// Pass 4: Decoration fills.
	drawSDFDecorationPass(2)

	f.endAlpha(d, baseAlpha)
}

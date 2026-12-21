package text

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
)

func resolveSDFStyleFont(base *SDFFont, style RichStyle, opts RichOptions) *SDFFont {
	if style.Bold && style.Italic {
		if opts.SDFBoldItalicFont != nil {
			return opts.SDFBoldItalicFont
		}
		if opts.SDFBoldFont != nil {
			return opts.SDFBoldFont
		}
		if opts.SDFItalicFont != nil {
			return opts.SDFItalicFont
		}
		return base
	}
	if style.Bold {
		if opts.SDFBoldFont != nil {
			return opts.SDFBoldFont
		}
		return base
	}
	if style.Italic {
		if opts.SDFItalicFont != nil {
			return opts.SDFItalicFont
		}
		return base
	}
	return base
}

func collectDynamicSDFFonts(fonts ...*SDFFont) []*DynamicSDFFont {
	var dyns []*DynamicSDFFont
	for _, f := range fonts {
		if f == nil || f.dyn == nil {
			continue
		}
		if !slices.Contains(dyns, f.dyn) {
			dyns = append(dyns, f.dyn)
		}
	}
	if len(dyns) > 1 {
		slices.SortFunc(dyns, func(a, b *DynamicSDFFont) int {
			return cmp.Compare(a.id, b.id)
		})
	}
	return dyns
}

func lockDynamicSDFFonts(dyns []*DynamicSDFFont) func() {
	for _, d := range dyns {
		d.mu.Lock()
	}
	return func() {
		for i := len(dyns) - 1; i >= 0; i-- {
			dyns[i].mu.Unlock()
		}
	}
}

func ensureDynamicSDFRichTokensLocked(base *SDFFont, rt RichText, opts RichOptions) {
	buffers := make(map[*DynamicSDFFont]*strings.Builder)
	lastDyn := (*DynamicSDFFont)(nil)
	hasTab := false
	for _, tok := range rt.Tokens {
		if tok.Kind != TokenGlyph {
			if lastDyn != nil {
				if sb := buffers[lastDyn]; sb != nil {
					sb.WriteByte('\n')
				}
				lastDyn = nil
			}
			continue
		}
		if tok.Rune == '\t' {
			hasTab = true
		}
		sf := resolveSDFStyleFont(base, tok.Style, opts)
		if sf == nil || sf.dyn == nil {
			if lastDyn != nil {
				if sb := buffers[lastDyn]; sb != nil {
					sb.WriteByte('\n')
				}
				lastDyn = nil
			}
			continue
		}
		if lastDyn != nil && lastDyn != sf.dyn {
			if sb := buffers[lastDyn]; sb != nil {
				sb.WriteByte('\n')
			}
		}
		sb := buffers[sf.dyn]
		if sb == nil {
			sb = &strings.Builder{}
			buffers[sf.dyn] = sb
		}
		sb.WriteRune(tok.Rune)
		lastDyn = sf.dyn
	}

	vertical := opts.WritingMode == WritingVerticalRL
	dir := opts.Direction
	if dir == DirectionAuto && opts.Options.Direction != DirectionAuto {
		dir = opts.Options.Direction
	}
	for dyn, sb := range buffers {
		dyn.ensureStringLocked(sb.String(), vertical, opts.Overrun, dir)
	}
	// Ensure space/ellipsis on base dynamic font when tabs are present or when only icons/styled runs exist.
	if base != nil && base.dyn != nil {
		if _, done := buffers[base.dyn]; !done || hasTab {
			base.dyn.ensureStringLocked(" ", vertical, opts.Overrun, dir)
		}
	}
}

// LayoutRichSDF lays out rt using signed-distance-field font metrics and opts.
//
// When font is nil, opts.SDFFont is used. Set opts.SDFSize to target a specific
// em size in points (combining with opts.Scale), opts.SDFPixelScale for display
// density, and opts.SDFBoldFont / opts.SDFItalicFont / opts.SDFBoldItalicFont
// for dedicated SDF style variants (falling back to faux-bold / faux-italic when
// nil). The returned RichLayout can be drawn with DrawRichLayout and queried with
// LinkBounds, LinkAt, GlyphAt, CaretAt, and SelectionBounds.
func LayoutRichSDF(font *SDFFont, rt RichText, opts RichOptions) RichLayout {
	if font == nil {
		font = opts.SDFFont
	}
	if font == nil || len(rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(opts.SDFSize) || opts.SDFSize < 0 {
		return RichLayout{}
	}
	if opts.SDFSize > 0 {
		if !(font.Size > 0) || !finite32(font.Size) {
			return RichLayout{}
		}
		emScale := opts.SDFSize / font.Size
		opts.Scale = resolveScale(opts.Scale) * emScale
		if finite32(opts.MinScale) && opts.MinScale > 0 {
			opts.MinScale *= emScale
		}
	}

	dyns := collectDynamicSDFFonts(font, opts.SDFBoldFont, opts.SDFItalicFont, opts.SDFBoldItalicFont)
	if len(dyns) > 0 {
		unlock := lockDynamicSDFFonts(dyns)
		defer unlock()
		ensureDynamicSDFRichTokensLocked(font, rt, opts)
	}

	baseLF := font.layoutFont()
	lfToSDF := map[*Font]*SDFFont{baseLF: font}
	opts.BoldFont = nil
	opts.ItalicFont = nil
	opts.BoldItalicFont = nil
	if opts.SDFBoldFont != nil {
		lf := opts.SDFBoldFont.layoutFont()
		opts.BoldFont = lf
		lfToSDF[lf] = opts.SDFBoldFont
	}
	if opts.SDFItalicFont != nil {
		lf := opts.SDFItalicFont.layoutFont()
		opts.ItalicFont = lf
		lfToSDF[lf] = opts.SDFItalicFont
	}
	if opts.SDFBoldItalicFont != nil {
		lf := opts.SDFBoldItalicFont.layoutFont()
		opts.BoldItalicFont = lf
		lfToSDF[lf] = opts.SDFBoldItalicFont
	}

	layout := LayoutRich(baseLF, rt, opts)
	layout.sdfFont = font
	ps := float32(1)
	if opts.SDFPixelScale > 0 && finite32(opts.SDFPixelScale) {
		ps = opts.SDFPixelScale
	}
	layout.sdfPixelScale = ps
	for i := range layout.Placements {
		if layout.Placements[i].Kind != TokenGlyph {
			continue
		}
		if sf, ok := lfToSDF[layout.Placements[i].Font]; ok {
			layout.Placements[i].SDFFont = sf
		} else {
			layout.Placements[i].SDFFont = font
		}
	}
	return layout
}

// DrawRichSDF lays out and draws rt at pos into d using a signed-distance-field font.
// When font is nil, opts.SDFFont is used.
func DrawRichSDF(d *core.Drawing, font *SDFFont, rt RichText, pos core.Point, opts RichOptions) {
	if font == nil {
		font = opts.SDFFont
	}
	if d == nil || font == nil || len(rt.Tokens) == 0 || !finite32(opts.Scale) || opts.Scale < 0 || !finite32(opts.Alpha) || opts.Alpha < 0 || !finite32(opts.SDFSize) || opts.SDFSize < 0 {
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
	if opts.SDFPixelScale > 0 && finite32(opts.SDFPixelScale) {
		ps = opts.SDFPixelScale
	}
	if ps <= 0 || !finite32(ps) {
		ps = 1
	}

	// Lock all dynamic SDF fonts referenced by this layout in deterministic ID order.
	var dynFonts []*SDFFont
	if f.dyn != nil {
		dynFonts = append(dynFonts, f)
	}
	for i := range layout.Placements {
		if sf := layout.Placements[i].SDFFont; sf != nil && sf.dyn != nil {
			dynFonts = append(dynFonts, sf)
		}
	}
	dyns := collectDynamicSDFFonts(dynFonts...)
	if len(dyns) > 0 {
		unlock := lockDynamicSDFFonts(dyns)
		defer unlock()
	}

	placementFont := func(p RichPlacement) *SDFFont {
		if p.SDFFont != nil {
			return p.SDFFont
		}
		return f
	}

	placementGlyph := func(pf *SDFFont, p RichPlacement) (Glyph, bool) {
		g := p.Glyph
		if pf.dyn == nil {
			return g, true
		}
		if cur, ok := pf.Glyphs[g.ID]; ok {
			if cur.Frame.W > 0 && cur.Frame.H > 0 {
				pf.dyn.touchPageRLocked(cur.Page)
			}
			return cur, true
		}
		if pf.dyn.ensureRuneLocked(g.ID) {
			if cur, ok := pf.Glyphs[g.ID]; ok {
				return cur, true
			}
		}
		return Glyph{}, false
	}

	drawRichBgRects(d, layout.bgRects, ox, oy, baseAlpha, visibleLimit)

	f.beginAlpha(d, baseAlpha)

	sdfStyleFor := func(pf *SDFFont, p RichPlacement, effColor core.Color, fx TextEffects) sdfStyle {
		emSize := pf.Size * p.Scale
		if emSize <= 0 {
			emSize = pf.Size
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
		pf := placementFont(p)
		g, ok := placementGlyph(pf, p)
		if !ok {
			return
		}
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
			pf.drawGlyphGradient(d, g, m, ps, st, ng, box)
			if p.FauxBold {
				mBold := m
				mBold.Tx += p.Scale
				pf.drawGlyphGradient(d, g, mBold, ps, st, ng, box)
			}
			return
		}
		pf.drawGlyph(d, g, m, ps, st)
		if p.FauxBold {
			mBold := m
			mBold.Tx += p.Scale
			pf.drawGlyph(d, g, mBold, ps, st)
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
			pf := placementFont(p)
			dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
			effColor := resolvePlacementColor(p, opts.Color, colOverride)
			st := sdfStyleFor(pf, p, effColor, fx)
			emSize := pf.Size * p.Scale
			if emSize <= 0 {
				emSize = pf.Size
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
				dm := bitmapDecorationMetrics(oy+p.Y+dy, pf.LineHeight, pf.Base, p.Scale)
				colX, colW := ox+p.X+dx, p.W
				if p.Line >= 0 && p.Line < len(layout.Lines) {
					colX = ox + layout.Lines[p.Line].X + dx
					colW = layout.Lines[p.Line].Width
				}
				slotH := max(p.H, pf.LineHeight*p.Scale)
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
			lineTop := oy + p.BaselineY - pf.Base*p.Scale + dy
			if pf.Base <= 0 {
				lineTop = oy + p.Y + dy
			}
			dm := bitmapDecorationMetrics(lineTop, pf.LineHeight, pf.Base, p.Scale)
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
		pf := placementFont(p)
		dx, dy, colOverride := evalPlacementEffect(p, opts.Elapsed)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)
		st := sdfStyleFor(pf, p, effColor, fx)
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
		pf := placementFont(p)
		fx := mergeTextEffects(opts.Effects, p.Style.Effects)
		effColor := resolvePlacementColor(p, opts.Color, colOverride)
		st := sdfStyleFor(pf, p, effColor, fx)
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

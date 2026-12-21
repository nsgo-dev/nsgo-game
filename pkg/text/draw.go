package text

import (
	"math"
	"slices"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Align controls horizontal alignment of laid-out text lines (or vertical
// alignment along a column when WritingMode is WritingVerticalRL).
type Align uint8

const (
	// AlignLeft aligns lines to the left edge (x). This is the zero value.
	AlignLeft Align = iota
	// AlignCenter centers each line horizontally.
	AlignCenter
	// AlignRight aligns lines to the right edge.
	AlignRight
	// AlignStart aligns each line to the start edge of its paragraph's base direction: left in left-to-right paragraphs, right in right-to-left paragraphs.
	AlignStart
	// AlignEnd aligns each line to the end edge of its paragraph's base direction: right in left-to-right paragraphs, left in right-to-left paragraphs.
	AlignEnd
	// AlignJustify distributes leftover width on non-final soft-wrapped lines across interior spaces (or inter-character CJK gaps when spaceless) to flush both margins, keeping final paragraph lines and single-line text aligned to AlignStart.
	AlignJustify
)

// Options configures how a Font measures, lays out, and draws text.
//
// Its zero value draws left-aligned at scale 1 and full opacity with no wrapping.
type Options struct {
	// Effects configures outline, drop shadow, underline, and strikethrough for drawn text.
	Effects TextEffects
	// Gradient applies a multi-stop linear gradient fill to rendered text when active.
	Gradient *TextGradient
	// MaxWidth wraps lines to fit within MaxWidth points when > 0, and defines the alignment box [x, x+MaxWidth] for centered, right, start, end, and justified alignment. When MaxWidth <= 0, lines do not wrap and non-left alignments align relative to x directly.
	MaxWidth float32
	// MaxHeight constrains the text box height in points when > 0. Used by FitToBox auto-shrink, height-based overrun capping, and column wrapping in WritingVerticalRL.
	MaxHeight float32
	// FitToBox deterministically scales overflowing text down within [MinScale, Scale] to fit (MaxWidth, MaxHeight), falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale bound for FitToBox; when <= 0 it defaults to 10% of Scale, and values above Scale clamp to Scale.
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
	// TabStops sets explicit tab stop positions in points from the start of a line (or top of a column in WritingVerticalRL). Beyond the last explicit stop, TabWidth (or four space advances) is used.
	TabStops []float32
	// Scale multiplies glyph positions and sizes; 0 means 1.
	// A negative or non-finite scale measures and draws nothing.
	Scale float32
	// Alpha is the text opacity from 0 to 1; 0 means 1 (fully opaque).
	// A negative or non-finite alpha draws nothing.
	Alpha float32
	// LineSpacing is extra vertical space added between lines (or horizontal space between columns in WritingVerticalRL), in points.
	LineSpacing float32
	// Z is passed to each sprite in the underlying sprite.Batch.
	Z int
}

// GlyphPlacement is one visible glyph positioned by Font.Layout.
type GlyphPlacement struct {
	// Rune is the character this placement draws: the character from the text, or for an Arabic letter the presentation form for how it joins its neighbors, or a lam-alef ligature, or a vertical presentation form, when the font has it.
	Rune rune
	// Glyph is the font's glyph metrics and atlas frame.
	Glyph Glyph
	// X and Y are the top-left position of the drawn glyph rectangle, in points.
	X, Y float32
	// W and H are the drawn width and height of the glyph rectangle, in points.
	W, H float32
	// Line is the zero-based line index (or column index in WritingVerticalRL) containing this glyph.
	Line int
	// Rotated is true when WritingVerticalRL rotates this glyph 90 degrees clockwise around its center (for horizontal brackets/dashes without an upright vertical presentation form).
	Rotated bool
}

func (f *Font) tabSpaceAdvance(scale float32) float32 {
	if g, ok := f.Glyphs[' ']; ok && g.XAdvance > 0 {
		return g.XAdvance * scale
	}
	if f.Size > 0 {
		return f.Size * 0.5 * scale
	}
	if f.LineHeight > 0 {
		return f.LineHeight * 0.4 * scale
	}
	return 4 * scale
}

func (f *Font) verticalColumnWidth(scale float32) float32 {
	if f.LineHeight > 0 {
		return f.LineHeight * scale
	}
	if f.Size > 0 {
		return f.Size * scale
	}
	return 16 * scale
}

func (f *Font) verticalGlyph(r rune) (rune, Glyph, bool, bool) {
	if vf, ok := verticalPresentationForm(r); ok {
		if g, has := f.Glyphs[vf]; has {
			return vf, g, false, true
		}
	}
	g, ok := f.Glyphs[r]
	if !ok {
		return r, Glyph{}, false, false
	}
	return r, g, shouldRotateInVertical(r), true
}

func (f *Font) verticalGlyphAdvance(r rune, g Glyph, rotated bool, scale float32) float32 {
	colW := f.verticalColumnWidth(scale)
	if r == ' ' {
		if g.XAdvance > 0 {
			return g.XAdvance * scale
		}
		return colW * 0.5
	}
	if rotated && g.XAdvance > 0 && g.XAdvance*scale < colW {
		return g.XAdvance * scale
	}
	return colW
}

func (f *Font) measureVerticalColumn(col string, scale float32, tc tabConfig) float32 {
	var penY float32
	spaceAdv := f.tabSpaceAdvance(scale)
	for _, r := range col {
		if r == '\t' {
			penY = nextTabStop(penY, tc, spaceAdv)
			continue
		}
		_, g, rotated, ok := f.verticalGlyph(r)
		if !ok {
			f.logMissingGlyph(r)
			continue
		}
		penY += f.verticalGlyphAdvance(r, g, rotated, scale)
	}
	return penY
}

// resolveFontLayoutOptions resolves FitToBox scaling and returns the effective
// scale, line spacing, tab configuration, and sanitized box constraints.
func (f *Font) resolveFontLayoutOptions(s string, opts Options) (scale, lineSpacing float32, tc tabConfig, maxW, maxH float32) {
	baseScale := resolveScale(opts.Scale)
	baseSpacing := opts.LineSpacing
	if !finite32(baseSpacing) {
		baseSpacing = 0
	}
	maxW = sanitizeNonNegFinite32(opts.MaxWidth)
	maxH = sanitizeNonNegFinite32(opts.MaxHeight)
	baseTC := tabConfig{tabWidth: opts.TabWidth, tabStops: opts.TabStops}

	if !opts.FitToBox || (maxW <= 0 && maxH <= 0) {
		return baseScale, baseSpacing, baseTC, maxW, maxH
	}

	bestScale := fitBoxScale(baseScale, opts.MinScale, func(candScale float32) bool {
		ratio := candScale / baseScale
		candSpacing := baseSpacing * ratio
		candTC := baseTC.scaled(ratio)
		w, h, overflow := f.measureUnfitted(s, opts, candScale, candSpacing, candTC, maxW, maxH, true)
		if overflow {
			return false
		}
		if maxW > 0 && w > maxW+1e-3 {
			return false
		}
		if maxH > 0 && h > maxH+1e-3 {
			return false
		}
		return true
	})

	ratio := bestScale / baseScale
	return bestScale, baseSpacing * ratio, baseTC.scaled(ratio), maxW, maxH
}

func (f *Font) measureUnfitted(s string, opts Options, scale, lineSpacing float32, tc tabConfig, maxW, maxH float32, probeFit bool) (width, height float32, overflow bool) {
	if opts.WritingMode == WritingVerticalRL {
		lo := LineLayoutOptions{
			MaxWidth:  maxH,
			Wrap:      opts.Wrap,
			LineBreak: opts.LineBreak,
			Overrun:   opts.Overrun,
			MaxLines:  opts.MaxLines,
			Ellipsis:  f.ellipsisString(),
		}
		if probeFit {
			lo.Overrun = OverrunNone
		} else {
			colW := f.verticalColumnWidth(scale)
			lo.MaxLines = effectiveCapLines(opts.MaxLines, maxW, colW, lineSpacing, opts.Overrun)
		}
		res := LayoutLines(s, lo, func(col string) float32 {
			return f.measureVerticalColumn(col, scale, tc)
		})
		if len(res.Lines) == 0 {
			return 0, 0, res.Overflow
		}
		colW := f.verticalColumnWidth(scale)
		totalW := verticalTotalWidth(len(res.Lines), colW, lineSpacing)
		var maxColH float32
		for i, col := range res.Lines {
			ch := f.measureVerticalColumn(col, scale, tc)
			if !probeFit && opts.Align == AlignJustify && maxH > 0 && res.lineCanJustify(i) && ch < maxH {
				if plan := buildRuneJustifyPlan([]rune(col), ch, maxH); plan.active {
					ch = maxH
				}
			}
			if ch > maxColH {
				maxColH = ch
			}
		}
		return totalW, maxColH, res.Overflow
	}

	lo := f.lineLayoutOptions(opts)
	lo.MaxWidth = maxW
	if probeFit {
		lo.Overrun = OverrunNone
	} else {
		lo.MaxLines = effectiveCapLines(opts.MaxLines, maxH, f.LineHeight*scale, lineSpacing, opts.Overrun)
	}
	res := LayoutLines(s, lo, func(line string) float32 {
		return f.measureLogicalLineTabs(line, scale, tc)
	})
	if len(res.Lines) == 0 {
		return 0, 0, res.Overflow
	}
	var widest float32
	for i, line := range res.Lines {
		baseDir := resolveBaseDirection(opts.Direction, res.lineDir(i))
		vis := f.visualLineDir(line, baseDir)
		w := f.measureLineTabs(vis, scale, tc)
		if !probeFit && opts.Align == AlignJustify && maxW > 0 && res.lineCanJustify(i) && w < maxW {
			if plan := buildRuneJustifyPlan([]rune(vis), w, maxW); plan.active {
				w = maxW
			}
		}
		if w > widest {
			widest = w
		}
	}
	h := float32(len(res.Lines))*f.LineHeight*scale + float32(len(res.Lines)-1)*lineSpacing
	return widest, h, res.Overflow
}

// Measure returns the bounding width and height of s laid out with opts.
func (f *Font) Measure(s string, opts Options) core.Size {
	if f == nil || s == "" || !finite32(opts.Scale) || opts.Scale < 0 {
		return core.Size{}
	}
	scale, lineSpacing, tc, maxW, maxH := f.resolveFontLayoutOptions(s, opts)
	w, h, _ := f.measureUnfitted(s, opts, scale, lineSpacing, tc, maxW, maxH, false)
	return core.Size{Width: core.Points(w), Height: core.Points(h)}
}

// Layout computes the screen placements of all visible glyphs in s starting at (x, y).
func (f *Font) Layout(s string, x, y float32, opts Options) []GlyphPlacement {
	if f == nil || s == "" || !finite32(opts.Scale) || opts.Scale < 0 {
		return nil
	}
	scale, lineSpacing, tc, maxW, maxH := f.resolveFontLayoutOptions(s, opts)
	sc := &bitmapDrawScratch{}
	f.layoutIntoCacheResolved(sc, s, x, y, opts, scale, lineSpacing, tc, maxW, maxH)
	if len(sc.placements) == 0 {
		return nil
	}
	return sc.placements
}

// Draw draws s at (x, y) into d through sprite.Batch (one batch per texture
// page used, preserving order; single-page fonts use one sprite.Batch).
//
// When opts.Effects sets an outline, drop shadow, underline, or strikethrough,
// outline and shadow glyph silhouettes are cached per glyph and size so
// unchanged text draws without per-frame allocations.
func (f *Font) Draw(d *core.Drawing, s string, x, y float32, opts Options) {
	if f == nil || d == nil || s == "" || !finite32(opts.Scale) || !finite32(opts.Alpha) || opts.Scale < 0 || opts.Alpha < 0 {
		return
	}
	scale, lineSpacing, tc, maxW, maxH := f.resolveFontLayoutOptions(s, opts)
	alpha := resolveAlpha(opts.Alpha)

	cache := f.ensureDrawCache()
	c, ownedScratch := cache.acquireScratch()
	defer cache.releaseScratch(ownedScratch)
	f.layoutIntoCacheResolved(c, s, x, y, opts, scale, lineSpacing, tc, maxW, maxH)
	placements := c.placements
	fx := opts.Effects
	hasLines := (fx.Underline || fx.Strike) && len(c.lineSpans) > 0
	if len(placements) == 0 && !hasLines {
		return
	}

	hasOutline := fx.hasOutline()
	hasShadow := fx.hasShadow()
	var outlineRadius int
	if hasOutline {
		outlineRadius = bitmapOutlineRadius(fx.Outline, scale)
	}

	if hasShadow {
		sdx, sdy := float32(fx.Shadow.X), float32(fx.Shadow.Y)
		f.drawBitmapEffectPass(d, placements, scale, alpha, sdx, sdy, outlineRadius, fx.ShadowColor, fx.Outline, hasOutline)
		if hasLines {
			pad := float32(0)
			if hasOutline {
				pad = fx.Outline
			}
			f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, sdx, sdy, pad, fx.ShadowColor, nil, fx.Underline, fx.Strike)
		}
	}

	if hasOutline {
		f.drawBitmapEffectPass(d, placements, scale, alpha, 0, 0, outlineRadius, fx.OutlineColor, fx.Outline, true)
		if hasLines {
			f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, 0, 0, fx.Outline, fx.OutlineColor, nil, fx.Underline, fx.Strike)
		}
	}

	if len(placements) > 0 {
		if opts.Gradient.Active() {
			f.drawBitmapGradientPass(d, placements, scale, alpha, opts.Gradient)
		} else {
			hasRotated := false
			for _, p := range placements {
				if p.Rotated {
					hasRotated = true
					break
				}
			}
			if !hasRotated {
				c.sprites = c.sprites[:0]
				firstPage := placements[0].Glyph.Page
				singlePage := true
				for _, p := range placements {
					sp := sprite.NewSprite(p.Glyph.Frame)
					sp.X = p.X
					sp.Y = p.Y
					sp.ScaleX = scale
					sp.ScaleY = scale
					sp.Alpha = alpha
					sp.Z = opts.Z
					c.sprites = append(c.sprites, sp)
					if p.Glyph.Page != firstPage {
						singlePage = false
					}
				}

				if singlePage {
					atlas := f.Pages[firstPage]
					if atlas != nil {
						c.ptrs = c.ptrs[:0]
						for i := range c.sprites {
							c.ptrs = append(c.ptrs, &c.sprites[i])
						}
						c.batch.Atlas = atlas
						c.batch.Sprites = c.ptrs
						c.batch.Draw(d)
					}
				} else {
					c.pageOrder = c.pageOrder[:0]
					if c.batches == nil {
						c.batches = make(map[int]*sprite.Batch, len(f.Pages))
					}
					for _, b := range c.batches {
						b.Sprites = b.Sprites[:0]
					}
					for i, p := range placements {
						page := p.Glyph.Page
						atlas := f.Pages[page]
						if atlas == nil {
							continue
						}
						b, ok := c.batches[page]
						if !ok {
							b = &sprite.Batch{Atlas: atlas}
							c.batches[page] = b
						} else {
							b.Atlas = atlas
						}
						if len(b.Sprites) == 0 {
							c.pageOrder = append(c.pageOrder, page)
						}
						b.Sprites = append(b.Sprites, &c.sprites[i])
					}
					for _, page := range c.pageOrder {
						c.batches[page].Draw(d)
					}
				}
			} else {
				if alpha < 1 {
					d.Save()
					d.SetAlpha(alpha)
				}
				for _, p := range placements {
					atlas := f.Pages[p.Glyph.Page]
					if atlas == nil {
						continue
					}
					drawBitmapPlacementImage(d, atlas.Image, p.Glyph.Frame, p.X, p.Y, p.W, p.H, p.Rotated)
				}
				if alpha < 1 {
					d.Restore()
				}
			}
		}
	}

	if hasLines {
		f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, 0, 0, 0, core.RGB(0xffffff), opts.Gradient, fx.Underline, fx.Strike)
	}
}

func drawBitmapPlacementImage(d *core.Drawing, img core.ImageSource, frame sprite.Frame, x, y, w, h float32, rotated bool) {
	if !rotated {
		d.DrawImageFrom(img, frame.X, frame.Y, frame.W, frame.H, x, y, w, h)
		return
	}
	cx := x + w*0.5
	cy := y + h*0.5
	d.Save().Translate(cx, cy).Rotate(math.Pi/2).
		DrawImageFrom(img, frame.X, frame.Y, frame.W, frame.H, -w*0.5, -h*0.5, w, h).
		Restore()
}

func (f *Font) drawBitmapGradientPass(d *core.Drawing, placements []GlyphPlacement, scale, alpha float32, grad *TextGradient) {
	ng := normalizeGradient(grad)
	if len(ng.stops) == 0 {
		return
	}
	globalBox, lineBoxes := placementsGradientBoxes(placements, grad.PerLine)
	if alpha < 1 {
		d.Save()
		d.SetAlpha(alpha)
	}
	for _, p := range placements {
		atlas := f.Pages[p.Glyph.Page]
		if atlas == nil {
			continue
		}
		box := globalBox
		if grad.PerLine {
			if lb, ok := lineBoxes[p.Line]; ok && lb.valid() {
				box = lb
			}
		}
		if img, iw, ih, ok := f.cachedGradientGlyph(atlas, p.Glyph, p.X, p.Y, scale, p.Rotated, ng, box); ok {
			frame := sprite.Frame{X: 0, Y: 0, W: iw, H: ih}
			drawBitmapPlacementImage(d, img, frame, p.X, p.Y, iw*scale, ih*scale, p.Rotated)
			continue
		}
		// Fallback for URI-only page images without in-memory pixels: tint by gradient at glyph center.
		cx := float64(p.X) + float64(p.W)*0.5
		cy := float64(p.Y) + float64(p.H)*0.5
		col := ng.sampleColor(box.projectT(ng, cx, cy))
		frame := p.Glyph.Frame
		if !p.Rotated {
			d.DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, p.X, p.Y, p.W, p.H)
		} else {
			d.Save().Translate(float32(cx), float32(cy)).Rotate(math.Pi/2).
				DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
				Restore()
		}
	}
	if alpha < 1 {
		d.Restore()
	}
}

func (f *Font) layoutIntoCacheResolved(c *bitmapDrawScratch, s string, x, y float32, opts Options, scale, lineSpacing float32, tc tabConfig, maxW, maxH float32) {
	c.lines = c.lines[:0]
	c.lineDirs = c.lineDirs[:0]
	c.lineSoftBreaks = c.lineSoftBreaks[:0]
	c.lineSpans = c.lineSpans[:0]
	c.placements = c.placements[:0]

	if opts.WritingMode == WritingVerticalRL {
		f.layoutVerticalIntoCache(c, s, x, y, opts, scale, lineSpacing, tc, maxW, maxH)
		return
	}

	effMaxLines := effectiveCapLines(opts.MaxLines, maxH, f.LineHeight*scale, lineSpacing, opts.Overrun)
	if maxW <= 0 && effMaxLines <= 0 && opts.Overrun == OverrunNone && opts.Direction != DirectionRTL && isPureASCII(s) {
		// Split on '\n' (trimming trailing '\r') without heap allocations.
		start := 0
		for i := 0; i <= len(s); i++ {
			if i == len(s) || s[i] == '\n' {
				end := i
				if end > start && s[end-1] == '\r' {
					end--
				}
				c.lines = append(c.lines, s[start:end])
				c.lineDirs = append(c.lineDirs, l10n.DirLTR)
				c.lineSoftBreaks = append(c.lineSoftBreaks, false)
				start = i + 1
			}
		}
	} else {
		lo := f.lineLayoutOptions(opts)
		lo.MaxWidth = maxW
		lo.MaxLines = effMaxLines
		res := LayoutLines(s, lo, func(line string) float32 {
			return f.measureLogicalLineTabs(line, scale, tc)
		})
		for i, line := range res.Lines {
			baseDir := resolveBaseDirection(opts.Direction, res.lineDir(i))
			c.lines = append(c.lines, f.visualLineDir(line, baseDir))
			c.lineDirs = append(c.lineDirs, baseDir)
			c.lineSoftBreaks = append(c.lineSoftBreaks, res.lineCanJustify(i))
		}
	}

	lineStep := f.LineHeight*scale + lineSpacing
	spaceAdv := f.tabSpaceAdvance(scale)
	for lineIdx, line := range c.lines {
		lineW := f.measureLineTabs(line, scale, tc)
		var plan justifyPlan
		align := resolveAlign(opts.Align, c.lineDirs[lineIdx])
		if align == AlignJustify {
			if maxW > 0 && c.lineSoftBreaks[lineIdx] && lineW < maxW {
				plan = buildRuneJustifyPlan([]rune(line), lineW, maxW)
			}
			if plan.active {
				align = AlignLeft
			} else {
				align = resolveAlign(AlignStart, c.lineDirs[lineIdx])
			}
		}
		spanW := lineW
		if plan.active {
			spanW = maxW
		}
		startX := alignedX(x, spanW, maxW, align)
		lineY := y + float32(lineIdx)*lineStep
		if spanW > 0 {
			c.lineSpans = append(c.lineSpans, bitmapLineSpan{
				startX:  startX,
				width:   spanW,
				topY:    lineY,
				lineIdx: lineIdx,
			})
		}

		var penX float32
		var prev rune
		hasPrev := false
		runeIdx := 0
		for _, r := range line {
			if r == '\t' {
				penX = nextTabStop(penX, tc, spaceAdv)
				hasPrev = false
				runeIdx++
				continue
			}
			g, ok := f.Glyphs[r]
			if !ok {
				f.logMissingGlyph(r)
				hasPrev = false
				runeIdx++
				continue
			}
			if hasPrev {
				penX += f.Kerning(prev, r) * scale
			}
			if g.Frame.W > 0 && g.Frame.H > 0 {
				c.placements = append(c.placements, GlyphPlacement{
					Rune:  r,
					Glyph: g,
					X:     startX + penX + g.XOffset*scale,
					Y:     lineY + g.YOffset*scale,
					W:     g.Frame.W * scale,
					H:     g.Frame.H * scale,
					Line:  lineIdx,
				})
			}
			penX += g.XAdvance * scale
			if plan.active && runeIdx < len(plan.gapMask) && plan.gapMask[runeIdx] {
				penX += plan.perGap
				hasPrev = false
			} else {
				prev = r
				hasPrev = true
			}
			runeIdx++
		}
	}
}

func (f *Font) layoutVerticalIntoCache(c *bitmapDrawScratch, s string, x, y float32, opts Options, scale, lineSpacing float32, tc tabConfig, maxW, maxH float32) {
	colW := f.verticalColumnWidth(scale)
	lo := LineLayoutOptions{
		MaxWidth:  maxH,
		Wrap:      opts.Wrap,
		LineBreak: opts.LineBreak,
		Overrun:   opts.Overrun,
		MaxLines:  effectiveCapLines(opts.MaxLines, maxW, colW, lineSpacing, opts.Overrun),
		Ellipsis:  f.ellipsisString(),
	}
	res := LayoutLines(s, lo, func(col string) float32 {
		return f.measureVerticalColumn(col, scale, tc)
	})
	if len(res.Lines) == 0 {
		return
	}

	numCols := len(res.Lines)
	spaceAdv := f.tabSpaceAdvance(scale)
	for colIdx, col := range res.Lines {
		colH := f.measureVerticalColumn(col, scale, tc)
		var plan justifyPlan
		align := resolveAlign(opts.Align, l10n.DirLTR)
		if align == AlignJustify {
			if maxH > 0 && res.lineCanJustify(colIdx) && colH < maxH {
				plan = buildRuneJustifyPlan([]rune(col), colH, maxH)
			}
			align = AlignLeft
		}
		spanH := colH
		if plan.active {
			spanH = maxH
		}
		colX := verticalColumnX(x, colIdx, numCols, colW, lineSpacing, maxW)
		startY := alignedX(y, spanH, maxH, align)
		if spanH > 0 {
			c.lineSpans = append(c.lineSpans, bitmapLineSpan{
				startX:   colX,
				width:    colW,
				topY:     startY,
				vertical: true,
				height:   spanH,
				lineIdx:  colIdx,
			})
		}

		var penY float32
		runeIdx := 0
		for _, r := range col {
			if r == '\t' {
				penY = nextTabStop(penY, tc, spaceAdv)
				runeIdx++
				continue
			}
			drawnRune, g, rotated, ok := f.verticalGlyph(r)
			if !ok {
				f.logMissingGlyph(r)
				runeIdx++
				continue
			}
			adv := f.verticalGlyphAdvance(r, g, rotated, scale)
			if g.Frame.W > 0 && g.Frame.H > 0 {
				gw := g.Frame.W * scale
				gh := g.Frame.H * scale
				c.placements = append(c.placements, GlyphPlacement{
					Rune:    drawnRune,
					Glyph:   g,
					X:       colX + (colW-gw)*0.5,
					Y:       startY + penY + (adv-gh)*0.5,
					W:       gw,
					H:       gh,
					Line:    colIdx,
					Rotated: rotated,
				})
			}
			penY += adv
			if plan.active && runeIdx < len(plan.gapMask) && plan.gapMask[runeIdx] {
				penY += plan.perGap
			}
			runeIdx++
		}
	}
}

func (f *Font) drawBitmapEffectPass(d *core.Drawing, placements []GlyphPlacement, scale, alpha, dx, dy float32, radius int, col core.Color, outlinePts float32, stampFallback bool) {
	if len(placements) == 0 || col&0xff == 0 {
		return
	}
	if alpha < 1 {
		d.Save()
		d.SetAlpha(alpha)
	}
	for _, p := range placements {
		atlas := f.Pages[p.Glyph.Page]
		if atlas == nil {
			continue
		}
		if entry, ok := f.cachedGlyphSilhouette(atlas, p.Glyph, radius, col); ok {
			padPts := float32(entry.pad) * scale
			frame := sprite.Frame{X: 0, Y: 0, W: entry.w, H: entry.h}
			drawBitmapPlacementImage(d, entry.img, frame, p.X+dx-padPts, p.Y+dy-padPts, entry.w*scale, entry.h*scale, p.Rotated)
			continue
		}
		// Fallback for URI-only page images without in-memory pixels: tint and stamp.
		frame := p.Glyph.Frame
		if stampFallback && outlinePts > 0 {
			for _, dir := range bitmapOutlineFallbackDirs {
				if !p.Rotated {
					d.DrawTintedImageFrom(
						atlas.Image, col,
						frame.X, frame.Y, frame.W, frame.H,
						p.X+dx+dir[0]*outlinePts, p.Y+dy+dir[1]*outlinePts,
						p.W, p.H,
					)
				} else {
					cx := p.X + dx + dir[0]*outlinePts + p.W*0.5
					cy := p.Y + dy + dir[1]*outlinePts + p.H*0.5
					d.Save().Translate(cx, cy).Rotate(math.Pi/2).
						DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
						Restore()
				}
			}
		} else {
			if !p.Rotated {
				d.DrawTintedImageFrom(
					atlas.Image, col,
					frame.X, frame.Y, frame.W, frame.H,
					p.X+dx, p.Y+dy,
					p.W, p.H,
				)
			} else {
				cx := p.X + dx + p.W*0.5
				cy := p.Y + dy + p.H*0.5
				d.Save().Translate(cx, cy).Rotate(math.Pi/2).
					DrawTintedImageFrom(atlas.Image, col, frame.X, frame.Y, frame.W, frame.H, -p.W*0.5, -p.H*0.5, p.W, p.H).
					Restore()
			}
		}
	}
	if alpha < 1 {
		d.Restore()
	}
}

var unitRectPath = new(core.Path).Rect(0, 0, 1, 1)

func fillRectNoAlloc(d *core.Drawing, x, y, w, h float32) {
	if w <= 0 || h <= 0 {
		return
	}
	d.Save().Translate(x, y).Scale(w, h).FillPath(unitRectPath, core.NonZero).Restore()
}

func (f *Font) drawBitmapDecorations(d *core.Drawing, spans []bitmapLineSpan, scale, alpha, dx, dy, pad float32, col core.Color, grad *TextGradient, underline, strike bool) {
	useGrad := grad.Active()
	if len(spans) == 0 || (!underline && !strike) || (!useGrad && col&0xff == 0) {
		return
	}
	d.Save()
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	var ng normalizedGradient
	var globalBox gradientBox
	if useGrad {
		ng = normalizeGradient(grad)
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
		globalBox = gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}
		if !grad.PerLine {
			d.SetFillGradient(globalBox.toCanvasLinear(ng))
		}
	} else {
		d.SetFillColor(col)
	}
	fillDeco := func(rx, ry, rw, rh float32) {
		if useGrad {
			if rw > 0 && rh > 0 {
				d.FillRect(rx, ry, rw, rh)
			}
			return
		}
		fillRectNoAlloc(d, rx, ry, rw, rh)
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
				fillDeco(sp.startX+sp.width+dx-pad, sp.topY+dy-pad, m.thickness+2*pad, sp.height+2*pad)
			}
			if strike {
				fillDeco(sp.startX+sp.width*0.5-m.thickness*0.5+dx-pad, sp.topY+dy-pad, m.thickness+2*pad, sp.height+2*pad)
			}
			continue
		}
		if underline {
			fillDeco(sp.startX+dx-pad, m.underlineY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
		}
		if strike {
			fillDeco(sp.startX+dx-pad, m.strikeY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
		}
	}
	d.Restore()
}

// MissingRunes returns the sorted, deduplicated non-control runes in s that f
// has no glyph for. Control characters (such as newlines and tabs) are ignored.
func (f *Font) MissingRunes(s string) []rune {
	if s == "" {
		return nil
	}
	var seen map[rune]struct{}
	for _, r := range s {
		if unicode.IsControl(r) {
			continue
		}
		if f != nil {
			if _, ok := f.Glyphs[r]; ok {
				continue
			}
		}
		if seen == nil {
			seen = make(map[rune]struct{})
		}
		seen[r] = struct{}{}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]rune, 0, len(seen))
	for r := range seen {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

func (f *Font) measureLine(line string, scale float32) float32 {
	return f.measureLineTabs(line, scale, tabConfig{})
}

func (f *Font) measureLineTabs(line string, scale float32, tc tabConfig) float32 {
	var penX float32
	var prev rune
	hasPrev := false
	var spaceAdv float32
	hasSpaceAdv := false
	for _, r := range line {
		if r == '\t' {
			if !hasSpaceAdv {
				spaceAdv = f.tabSpaceAdvance(scale)
				hasSpaceAdv = true
			}
			penX = nextTabStop(penX, tc, spaceAdv)
			hasPrev = false
			continue
		}
		g, ok := f.Glyphs[r]
		if !ok {
			f.logMissingGlyph(r)
			hasPrev = false
			continue
		}
		if hasPrev {
			penX += f.Kerning(prev, r) * scale
		}
		penX += g.XAdvance * scale
		prev = r
		hasPrev = true
	}
	return penX
}

func resolveScale(scale float32) float32 {
	if scale == 0 {
		return 1
	}
	return scale
}

func resolveAlpha(alpha float32) float32 {
	if alpha == 0 {
		return 1
	}
	if alpha > 1 {
		return 1
	}
	return alpha
}

func resolveBaseDirection(dir RichDirection, autoDir l10n.Direction) l10n.Direction {
	switch dir {
	case DirectionRTL:
		return l10n.DirRTL
	case DirectionLTR:
		return l10n.DirLTR
	default:
		return autoDir
	}
}

func resolveAlign(align Align, baseDir l10n.Direction) Align {
	switch align {
	case AlignStart:
		if baseDir == l10n.DirRTL {
			return AlignRight
		}
		return AlignLeft
	case AlignEnd:
		if baseDir == l10n.DirRTL {
			return AlignLeft
		}
		return AlignRight
	default:
		return align
	}
}

func alignedX(x, lineWidth, maxWidth float32, align Align) float32 {
	if !finite32(maxWidth) || maxWidth < 0 {
		maxWidth = 0
	}
	switch align {
	case AlignCenter:
		if maxWidth > 0 {
			return x + (maxWidth-lineWidth)/2
		}
		return x - lineWidth/2
	case AlignRight:
		if maxWidth > 0 {
			return x + maxWidth - lineWidth
		}
		return x - lineWidth
	default:
		return x
	}
}

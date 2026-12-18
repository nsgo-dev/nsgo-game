package text

import (
	"slices"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// Align controls horizontal alignment of laid-out text lines.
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
)

// Options configures how a Font measures, lays out, and draws text.
//
// Its zero value draws left-aligned at scale 1 and full opacity with no wrapping.
type Options struct {
	// Effects configures outline, drop shadow, underline, and strikethrough for drawn text.
	Effects TextEffects
	// MaxWidth wraps lines to fit within MaxWidth points when > 0, and defines the alignment box [x, x+MaxWidth] for centered, right, start, and end alignment. When MaxWidth <= 0, lines do not wrap and non-left alignments align relative to x directly.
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
	// Scale multiplies glyph positions and sizes; 0 means 1.
	// A negative scale measures and draws nothing.
	Scale float32
	// Alpha is the text opacity from 0 to 1; 0 means 1 (fully opaque).
	// A negative alpha draws nothing.
	Alpha float32
	// LineSpacing is extra vertical space added between lines, in points.
	LineSpacing float32
	// Z is passed to each sprite in the underlying sprite.Batch.
	Z int
}

// GlyphPlacement is one visible glyph positioned by Font.Layout.
type GlyphPlacement struct {
	// Rune is the character this placement draws: the character from the text, or for an Arabic letter the presentation form for how it joins its neighbors, or a lam-alef ligature, when the font has it.
	Rune rune
	// Glyph is the font's glyph metrics and atlas frame.
	Glyph Glyph
	// X and Y are the top-left position of the drawn glyph rectangle, in points.
	X, Y float32
	// W and H are the drawn width and height of the glyph rectangle, in points.
	W, H float32
	// Line is the zero-based line index containing this glyph.
	Line int
}

// Measure returns the bounding width and height of s laid out with opts.
func (f *Font) Measure(s string, opts Options) core.Size {
	if f == nil || s == "" || opts.Scale < 0 {
		return core.Size{}
	}
	scale := resolveScale(opts.Scale)
	res := LayoutLines(s, f.lineLayoutOptions(opts), func(line string) float32 {
		return f.measureLogicalLine(line, scale)
	})
	if len(res.Lines) == 0 {
		return core.Size{}
	}
	var maxW float32
	for i, line := range res.Lines {
		baseDir := resolveBaseDirection(opts.Direction, res.lineDir(i))
		vis := f.visualLineDir(line, baseDir)
		if w := f.measureLine(vis, scale); w > maxW {
			maxW = w
		}
	}
	height := float32(len(res.Lines))*f.LineHeight*scale + float32(len(res.Lines)-1)*opts.LineSpacing
	return core.Size{Width: core.Points(maxW), Height: core.Points(height)}
}

// Layout computes the screen placements of all visible glyphs in s starting at (x, y).
func (f *Font) Layout(s string, x, y float32, opts Options) []GlyphPlacement {
	if f == nil || s == "" || opts.Scale < 0 {
		return nil
	}
	scale := resolveScale(opts.Scale)
	res := LayoutLines(s, f.lineLayoutOptions(opts), func(line string) float32 {
		return f.measureLogicalLine(line, scale)
	})
	if len(res.Lines) == 0 {
		return nil
	}
	lineStep := f.LineHeight*scale + opts.LineSpacing
	var placements []GlyphPlacement
	for lineIdx, rawLine := range res.Lines {
		baseDir := resolveBaseDirection(opts.Direction, res.lineDir(lineIdx))
		line := f.visualLineDir(rawLine, baseDir)
		lineW := f.measureLine(line, scale)
		startX := alignedX(x, lineW, opts.MaxWidth, resolveAlign(opts.Align, baseDir))
		lineY := y + float32(lineIdx)*lineStep

		var penX float32
		var prev rune
		hasPrev := false
		for _, r := range line {
			g, ok := f.Glyphs[r]
			if !ok {
				f.logMissingGlyph(r)
				hasPrev = false
				continue
			}
			if hasPrev {
				penX += f.Kerning(prev, r) * scale
			}
			if g.Frame.W > 0 && g.Frame.H > 0 {
				placements = append(placements, GlyphPlacement{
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
			prev = r
			hasPrev = true
		}
	}
	return placements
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
	scale := resolveScale(opts.Scale)
	alpha := resolveAlpha(opts.Alpha)

	c := f.ensureDrawCache()
	f.layoutIntoCache(c, s, x, y, opts, scale)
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
			f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, sdx, sdy, pad, fx.ShadowColor, fx.Underline, fx.Strike)
		}
	}

	if hasOutline {
		f.drawBitmapEffectPass(d, placements, scale, alpha, 0, 0, outlineRadius, fx.OutlineColor, fx.Outline, true)
		if hasLines {
			f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, 0, 0, fx.Outline, fx.OutlineColor, fx.Underline, fx.Strike)
		}
	}

	if len(placements) > 0 {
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
	}

	if hasLines {
		f.drawBitmapDecorations(d, c.lineSpans, scale, alpha, 0, 0, 0, core.RGB(0xffffff), fx.Underline, fx.Strike)
	}
}

func (f *Font) layoutIntoCache(c *bitmapDrawCache, s string, x, y float32, opts Options, scale float32) {
	c.lines = c.lines[:0]
	c.lineDirs = c.lineDirs[:0]
	c.lineSpans = c.lineSpans[:0]
	c.placements = c.placements[:0]

	if opts.MaxWidth <= 0 && opts.MaxLines <= 0 && opts.Overrun == OverrunNone && opts.Direction != DirectionRTL && isPureASCII(s) {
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
				start = i + 1
			}
		}
	} else {
		res := LayoutLines(s, f.lineLayoutOptions(opts), func(line string) float32 {
			return f.measureLogicalLine(line, scale)
		})
		for i, line := range res.Lines {
			baseDir := resolveBaseDirection(opts.Direction, res.lineDir(i))
			c.lines = append(c.lines, f.visualLineDir(line, baseDir))
			c.lineDirs = append(c.lineDirs, baseDir)
		}
	}

	lineStep := f.LineHeight*scale + opts.LineSpacing
	for lineIdx, line := range c.lines {
		lineW := f.measureLine(line, scale)
		startX := alignedX(x, lineW, opts.MaxWidth, resolveAlign(opts.Align, c.lineDirs[lineIdx]))
		lineY := y + float32(lineIdx)*lineStep
		if lineW > 0 {
			c.lineSpans = append(c.lineSpans, bitmapLineSpan{
				startX: startX,
				width:  lineW,
				topY:   lineY,
			})
		}

		var penX float32
		var prev rune
		hasPrev := false
		for _, r := range line {
			g, ok := f.Glyphs[r]
			if !ok {
				f.logMissingGlyph(r)
				hasPrev = false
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
			prev = r
			hasPrev = true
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
			d.DrawImageFrom(
				entry.img,
				0, 0, entry.w, entry.h,
				p.X+dx-padPts, p.Y+dy-padPts,
				entry.w*scale, entry.h*scale,
			)
			continue
		}
		// Fallback for URI-only page images without in-memory pixels: tint and stamp.
		frame := p.Glyph.Frame
		if stampFallback && outlinePts > 0 {
			for _, dir := range bitmapOutlineFallbackDirs {
				d.DrawTintedImageFrom(
					atlas.Image, col,
					frame.X, frame.Y, frame.W, frame.H,
					p.X+dx+dir[0]*outlinePts, p.Y+dy+dir[1]*outlinePts,
					p.W, p.H,
				)
			}
		} else {
			d.DrawTintedImageFrom(
				atlas.Image, col,
				frame.X, frame.Y, frame.W, frame.H,
				p.X+dx, p.Y+dy,
				p.W, p.H,
			)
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

func (f *Font) drawBitmapDecorations(d *core.Drawing, spans []bitmapLineSpan, scale, alpha, dx, dy, pad float32, col core.Color, underline, strike bool) {
	if len(spans) == 0 || (!underline && !strike) || col&0xff == 0 {
		return
	}
	d.Save()
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	d.SetFillColor(col)
	for _, sp := range spans {
		m := bitmapDecorationMetrics(sp.topY, f.LineHeight, f.Base, scale)
		if underline {
			fillRectNoAlloc(d, sp.startX+dx-pad, m.underlineY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
		}
		if strike {
			fillRectNoAlloc(d, sp.startX+dx-pad, m.strikeY+dy-pad, sp.width+2*pad, m.thickness+2*pad)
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
	var penX float32
	var prev rune
	hasPrev := false
	for _, r := range line {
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

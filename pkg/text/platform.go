package text

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// PlatformStyle configures platform-rendered text drawn with DrawPlatform.
//
// Its zero value draws in core.DefaultFontSize at full opacity, left-aligned,
// on the alphabetic baseline, keeping the drawing's current fill color, with no
// wrapping.
type PlatformStyle struct {
	// Effects configures outline, drop shadow (including blur), underline, and strikethrough.
	Effects TextEffects
	// Gradient applies a multi-stop linear gradient fill to rendered text when active.
	Gradient *TextGradient
	// Font selects the platform font family, size, weight, italic, and language.
	// When Font.Size <= 0, core.DefaultFontSize is used.
	Font core.Font
	// Color sets the text fill color when non-zero; when 0, the drawing's
	// current fill color is kept.
	Color core.Color
	// Alpha sets the text opacity from 0 to 1; 0 means 1 (keep full opacity).
	// A negative value draws nothing.
	Alpha float32
	// Align aligns each line horizontally (AlignLeft, AlignCenter, AlignRight, AlignStart, AlignEnd, or AlignJustify), or vertically along a column in WritingVerticalRL.
	Align Align
	// Baseline sets which line of text sits at y (zero value is core.BaselineAlphabetic).
	Baseline core.TextBaseline
	// MaxWidth wraps lines to fit within MaxWidth points when > 0, and defines the alignment box [x, x+MaxWidth] for centered, right, start, end, and justified alignment. When MaxWidth <= 0, lines do not wrap and non-left alignments align relative to x directly.
	MaxWidth float32
	// MaxHeight constrains the text box height in points when > 0. Used by FitToBox auto-shrink, height-based overrun capping, and column wrapping in WritingVerticalRL.
	MaxHeight float32
	// FitToBox deterministically scales overflowing text down within [MinScale, 1] of Font.Size to fit (MaxWidth, MaxHeight), falling back to Overrun at MinScale.
	FitToBox bool
	// MinScale sets the lower scale factor bound for FitToBox relative to Font.Size (in (0, 1]); when <= 0 it defaults to 0.1, and values above 1 clamp to 1.
	MinScale float32
	// Wrap selects how lines break when MaxWidth > 0 (or MaxHeight > 0 in WritingVerticalRL). WrapDefault uses WrapWordSmart.
	Wrap Wrap
	// LineBreak controls CJK prohibited-character (kinsoku) strictness (LineBreakStrict or LineBreakNormal).
	LineBreak LineBreakStyle
	// Overrun controls how text exceeding MaxWidth, MaxHeight, or MaxLines is clipped or ellipsized.
	Overrun Overrun
	// MaxLines caps the number of laid-out lines (or columns in WritingVerticalRL) when > 0.
	MaxLines int
	// Direction optionally declares the base text direction for bidi ordering and AlignStart/AlignEnd/AlignJustify (DirectionAuto detects each paragraph's base direction from its first strong character).
	Direction RichDirection
	// WritingMode selects horizontal line layout (WritingHorizontal) or vertical CJK top-to-bottom, right-to-left column layout (WritingVerticalRL).
	WritingMode WritingMode
	// TabWidth sets a repeating tab stop interval in points when > 0. When 0 and TabStops is empty, '\t' advances to the next multiple of four space widths.
	TabWidth float32
	// TabStops sets explicit tab stop positions in points from the start of a line (or top of a column in WritingVerticalRL).
	TabStops []float32
	// LineHeight overrides the distance between consecutive lines (or column width in WritingVerticalRL) in points when > 0.
	// When <= 0, it uses the font's measured line height from d.TextMetrics.
	LineHeight float32
	// LineSpacing adds extra vertical space between lines (or horizontal space between columns in WritingVerticalRL), in points.
	LineSpacing float32
	// LineHeightScale multiplies the line height (LineHeight, or the font's measured line height) when > 0, such as 1.5 for lines 1.5 times as far apart. With BaselineTop, half of the added height goes above each line, so a line's text stays centered in its taller line box.
	LineHeightScale float32
	// LetterSpacing adds this many points between adjacent grapheme clusters on a line (or down a column in WritingVerticalRL); negative values tighten. It scales with FitToBox, leaves tab stops and joined letters of cursive scripts such as Arabic alone, and draws each spaced cluster separately, so justification and bidi ordering place clusters rather than whole runs.
	LetterSpacing float32
}

type resolvedPlatformConfig struct {
	font        core.Font
	lineHeight  float32
	lineSpacing float32
	tc          tabConfig
	maxW        float32
	maxH        float32
	scaleFactor float32

	// halfLeading is half the height LineHeightScale adds to each line, which BaselineTop puts above the text.
	halfLeading   float32
	letterSpacing float32
}

func resolvePlatformConfig(d *core.Drawing, text string, style PlatformStyle) resolvedPlatformConfig {
	baseFont := resolvePlatformFont(style.Font)
	baseSpacing := style.LineSpacing
	if !finite32(baseSpacing) {
		baseSpacing = 0
	}
	baseLineHOverride := sanitizeNonNegFinite32(style.LineHeight)
	lineHScale := style.LineHeightScale
	if !finite32(lineHScale) || lineHScale <= 0 {
		lineHScale = 1
	}
	baseLetterSpacing := style.LetterSpacing
	if !finite32(baseLetterSpacing) {
		baseLetterSpacing = 0
	}
	maxW := sanitizeNonNegFinite32(style.MaxWidth)
	maxH := sanitizeNonNegFinite32(style.MaxHeight)
	baseTC := tabConfig{tabWidth: style.TabWidth, tabStops: style.TabStops}

	makeCfg := func(s float32) resolvedPlatformConfig {
		f := baseFont
		f.Size = core.Points(float32(baseFont.Size) * s)
		if f.Size <= 0 {
			f.Size = 0.5
		}
		lhOverride := baseLineHOverride * s
		lineH := resolvePlatformLineHeight(d, f, lhOverride)
		return resolvedPlatformConfig{
			font:          f,
			lineHeight:    lineH * lineHScale,
			lineSpacing:   baseSpacing * s,
			halfLeading:   lineH * (lineHScale - 1) / 2,
			letterSpacing: baseLetterSpacing * s,
			tc:            baseTC.scaled(s),
			maxW:          maxW,
			maxH:          maxH,
			scaleFactor:   s,
		}
	}

	if !style.FitToBox || (maxW <= 0 && maxH <= 0) {
		return makeCfg(1)
	}

	bestS := fitBoxScale(1, style.MinScale, func(s float32) bool {
		cfg := makeCfg(s)
		w, h, overflow := measurePlatformWithConfig(d, text, style, cfg, true)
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
	return makeCfg(bestS)
}

func platformSpaceAdvance(d *core.Drawing, font core.Font) float32 {
	if w := d.MeasureText(" ", font); finite32(w) && w > 0 {
		return w
	}
	return float32(font.Size) * 0.35
}

func measurePlatformLineTabs(d *core.Drawing, line string, font core.Font, tc tabConfig, letterSpacing float32) float32 {
	if !strings.ContainsRune(line, '\t') {
		return measureSpacedRun(d, line, font, letterSpacing)
	}
	spaceAdv := platformSpaceAdvance(d, font)
	var penX float32
	for {
		idx := strings.IndexByte(line, '\t')
		if idx < 0 {
			if line != "" {
				penX += measureSpacedRun(d, line, font, letterSpacing)
			}
			break
		}
		if idx > 0 {
			penX += measureSpacedRun(d, line[:idx], font, letterSpacing)
		}
		penX = nextTabStop(penX, tc, spaceAdv)
		line = line[idx+1:]
	}
	return penX
}

func platformVerticalClusterAdvance(d *core.Drawing, cl string, font core.Font, colW, spaceAdv float32) float32 {
	if cl == " " {
		return spaceAdv
	}
	r, _ := utf8.DecodeRuneInString(cl)
	if shouldRotateInVertical(r) {
		if w := d.MeasureText(cl, font); w > 0 && w < colW {
			return w
		}
	}
	return colW
}

func measurePlatformVerticalColumn(d *core.Drawing, col string, font core.Font, colW float32, tc tabConfig, letterSpacing float32) float32 {
	if col == "" {
		return 0
	}
	spaceAdv := platformSpaceAdvance(d, font)
	var penY float32
	spaced := false
	for _, cl := range GraphemeClusters(col) {
		if cl == "\t" {
			penY = nextTabStop(penY, tc, spaceAdv)
			spaced = false
			continue
		}
		if spaced {
			penY += letterSpacing
		}
		penY += platformVerticalClusterAdvance(d, cl, font, colW, spaceAdv)
		spaced = true
	}
	return penY
}

func measurePlatformWithConfig(d *core.Drawing, text string, style PlatformStyle, cfg resolvedPlatformConfig, probeFit bool) (width, height float32, overflow bool) {
	if style.WritingMode == WritingVerticalRL {
		colW := cfg.lineHeight
		lo := LineLayoutOptions{
			MaxWidth:  cfg.maxH,
			Wrap:      style.Wrap,
			LineBreak: style.LineBreak,
			Overrun:   style.Overrun,
			MaxLines:  style.MaxLines,
			Ellipsis:  "…",
		}
		if probeFit {
			lo.Overrun = OverrunNone
		} else {
			lo.MaxLines = effectiveCapLines(style.MaxLines, cfg.maxW, colW, cfg.lineSpacing, style.Overrun)
		}
		res := LayoutLines(text, lo, func(col string) float32 {
			return measurePlatformVerticalColumn(d, col, cfg.font, colW, cfg.tc, cfg.letterSpacing)
		})
		if len(res.Lines) == 0 {
			return 0, 0, res.Overflow
		}
		totalW := verticalTotalWidth(len(res.Lines), colW, cfg.lineSpacing)
		var maxColH float32
		for i, col := range res.Lines {
			ch := measurePlatformVerticalColumn(d, col, cfg.font, colW, cfg.tc, cfg.letterSpacing)
			if !probeFit && style.Align == AlignJustify && cfg.maxH > 0 && res.lineCanJustify(i) && ch < cfg.maxH {
				if plan := buildRuneJustifyPlan([]rune(col), ch, cfg.maxH); plan.active {
					ch = cfg.maxH
				}
			}
			if ch > maxColH {
				maxColH = ch
			}
		}
		return totalW, maxColH, res.Overflow
	}

	lo := style.lineLayoutOptions()
	lo.MaxWidth = cfg.maxW
	if probeFit {
		lo.Overrun = OverrunNone
	} else {
		lo.MaxLines = effectiveCapLines(style.MaxLines, cfg.maxH, cfg.lineHeight, cfg.lineSpacing, style.Overrun)
	}
	res := LayoutLines(text, lo, func(line string) float32 {
		return measurePlatformLineTabs(d, line, cfg.font, cfg.tc, cfg.letterSpacing)
	})
	if len(res.Lines) == 0 {
		return 0, 0, res.Overflow
	}
	var widest float32
	for i, line := range res.Lines {
		w := measurePlatformLineTabs(d, line, cfg.font, cfg.tc, cfg.letterSpacing)
		if !probeFit && style.Align == AlignJustify && cfg.maxW > 0 && res.lineCanJustify(i) && w < cfg.maxW {
			if plan := buildRuneJustifyPlan([]rune(line), w, cfg.maxW); plan.active {
				w = cfg.maxW
			}
		}
		if w > widest {
			widest = w
		}
	}
	h := float32(len(res.Lines))*cfg.lineHeight + float32(len(res.Lines)-1)*cfg.lineSpacing
	return widest, h, res.Overflow
}

// platformDrawSegment is one text segment placed at an explicit horizontal X
// offset from a line's left edge (used for tab stops and AlignJustify).
type platformDrawSegment struct {
	text string
	x    float32
}

// buildPlatformJustifiedSegments splits line into left-aligned segments
// distributed across [0, targetW] when justified. Returns nil if line cannot
// be justified (falls back to normal drawing).
func buildPlatformJustifiedSegments(d *core.Drawing, line string, font core.Font, baseDir l10n.Direction, tc tabConfig, letterSpacing, lineW, targetW float32) ([]platformDrawSegment, bool) {
	extra := targetW - lineW
	if !finite32(extra) || extra <= 1e-4 || line == "" {
		return nil, false
	}

	// If the line contains tabs, emit the prefix up to the last tab at its tab stops
	// and justify only the suffix after the last tab.
	var prefixSegs []platformDrawSegment
	startPenX := float32(0)
	tail := line
	if lastTab := strings.LastIndexByte(line, '\t'); lastTab >= 0 {
		prefix := line[:lastTab+1]
		spaceAdv := platformSpaceAdvance(d, font)
		rem := prefix
		for {
			idx := strings.IndexByte(rem, '\t')
			if idx < 0 {
				break
			}
			if idx > 0 {
				prefixSegs, startPenX = appendSpacedSegments(prefixSegs, d, rem[:idx], font, baseDir, letterSpacing, startPenX)
			}
			startPenX = nextTabStop(startPenX, tc, spaceAdv)
			rem = rem[idx+1:]
		}
		tail = line[lastTab+1:]
	}
	tailTargetW := targetW - startPenX
	if tailTargetW <= 0 {
		return nil, false
	}
	tailW := measureSpacedRun(d, tail, font, letterSpacing)
	if tailW >= tailTargetW-1e-4 {
		return nil, false
	}

	// Build logical-order segments annotated with UAX #9 BiDi levels so platform
	// shapers shape each word once in logical order (never double-reversing RTL
	// words or breaking Arabic cursive joining), while visual left-to-right order
	// comes from l10n.ReorderLevels.
	trimmedTail := strings.Trim(tail, " ")
	if trimmedTail == "" {
		return nil, false
	}
	levels := l10n.BidiLevels(trimmedTail, baseDir)
	mixed := false
	for _, lvl := range levels {
		if lvl != 0 {
			mixed = true
			break
		}
	}
	wrapDirMark := func(s string, lvl uint8) string {
		if !mixed {
			return s
		}
		if lvl%2 == 1 {
			return rightToLeftMark + s + rightToLeftMark
		}
		return leftToRightMark + s + leftToRightMark
	}

	type bidiCluster struct {
		text  string
		level uint8
	}
	rawClusters := GraphemeClusters(trimmedTail)
	clusters := make([]bidiCluster, 0, len(rawClusters))
	runePos := 0
	hasInteriorSpace := false
	for _, cl := range rawClusters {
		lvl := uint8(0)
		if runePos < len(levels) {
			lvl = levels[runePos]
		}
		clusters = append(clusters, bidiCluster{text: cl, level: lvl})
		if cl == " " {
			hasInteriorSpace = true
		}
		runePos += utf8.RuneCountInString(cl)
	}

	// Primary: split on interior spaces while keeping each logical run intact.
	if hasInteriorSpace {
		type wordItem struct {
			text    string
			level   uint8
			isSpace bool
		}
		var items []wordItem
		var buf strings.Builder
		var curLvl uint8
		inWord := false
		flushWord := func() {
			if !inWord {
				return
			}
			items = append(items, wordItem{text: buf.String(), level: curLvl})
			buf.Reset()
			inWord = false
		}
		for _, cl := range clusters {
			if cl.text == " " {
				flushWord()
				items = append(items, wordItem{text: " ", level: cl.level, isSpace: true})
				continue
			}
			if inWord && cl.level != curLvl {
				flushWord()
			}
			if !inWord {
				curLvl = cl.level
				inWord = true
			}
			buf.WriteString(cl.text)
		}
		flushWord()

		itemLevels := make([]uint8, len(items))
		for i, it := range items {
			itemLevels[i] = it.level
		}
		order := l10n.ReorderLevels(itemLevels)
		visual := make([]wordItem, len(items))
		for p, idx := range order {
			visual[p] = items[idx]
		}
		// Count visual interior spaces between non-space items.
		firstNS, lastNS := -1, -1
		for i, it := range visual {
			if !it.isSpace {
				if firstNS < 0 {
					firstNS = i
				}
				lastNS = i
			}
		}
		spaceCount := 0
		if firstNS >= 0 && lastNS > firstNS {
			for i := firstNS + 1; i < lastNS; i++ {
				if visual[i].isSpace {
					spaceCount++
				}
			}
		}
		if spaceCount > 0 {
			widths := make([]float32, len(visual))
			var sumW float32
			for i, it := range visual {
				if it.isSpace {
					continue
				}
				widths[i] = measureSpacedRun(d, it.text, font, letterSpacing)
				sumW += widths[i]
			}
			if sumW < tailTargetW {
				gap := (tailTargetW - sumW) / float32(spaceCount)
				segs := make([]platformDrawSegment, 0, len(prefixSegs)+len(visual))
				segs = append(segs, prefixSegs...)
				penX := startPenX
				for i, it := range visual {
					if it.isSpace {
						if i > firstNS && i < lastNS {
							penX += gap
						}
						continue
					}
					if letterSpacing != 0 {
						wordDir := l10n.DirLTR
						if it.level%2 == 1 {
							wordDir = l10n.DirRTL
						}
						segs, _ = appendSpacedSegments(segs, d, it.text, font, wordDir, letterSpacing, penX)
					} else {
						segs = append(segs, platformDrawSegment{text: wrapDirMark(it.text, it.level), x: penX})
					}
					penX += widths[i]
				}
				return segs, true
			}
		}
	}

	// Secondary: spaceless CJK inter-character justification in visual order.
	if len(clusters) < 2 {
		return nil, false
	}
	clLevels := make([]uint8, len(clusters))
	for i, cl := range clusters {
		clLevels[i] = cl.level
	}
	order := l10n.ReorderLevels(clLevels)
	visClusters := make([]bidiCluster, len(clusters))
	for p, idx := range order {
		visClusters[p] = clusters[idx]
	}
	gapAfter := make([]bool, len(visClusters))
	cjkGaps := 0
	for i := 0; i < len(visClusters)-1; i++ {
		r0, _ := utf8.DecodeRuneInString(visClusters[i].text)
		r1, _ := utf8.DecodeRuneInString(visClusters[i+1].text)
		if isCJKJustifyRune(r0) || isCJKJustifyRune(r1) {
			gapAfter[i] = true
			cjkGaps++
		}
	}
	if cjkGaps == 0 {
		return nil, false
	}
	widths := make([]float32, len(visClusters))
	var sumW float32
	for i, cl := range visClusters {
		widths[i] = d.MeasureText(cl.text, font)
		sumW += widths[i]
	}
	sumW += letterSpacing * float32(len(visClusters)-1)
	if sumW >= tailTargetW {
		return nil, false
	}
	perGap := (tailTargetW - sumW) / float32(cjkGaps)
	segs := make([]platformDrawSegment, 0, len(prefixSegs)+len(visClusters))
	segs = append(segs, prefixSegs...)
	penX := startPenX
	for i, cl := range visClusters {
		segs = append(segs, platformDrawSegment{text: wrapDirMark(cl.text, cl.level), x: penX})
		penX += widths[i] + letterSpacing
		if gapAfter[i] {
			penX += perGap
		}
	}
	return segs, true
}

// buildPlatformLineSegments splits a line at its tabs into segments placed at their tab stops, with each tab-free run spaced by letterSpacing.
func buildPlatformLineSegments(d *core.Drawing, line string, font core.Font, baseDir l10n.Direction, tc tabConfig, letterSpacing float32) []platformDrawSegment {
	spaceAdv := platformSpaceAdvance(d, font)
	var segs []platformDrawSegment
	var penX float32
	for {
		idx := strings.IndexByte(line, '\t')
		if idx < 0 {
			segs, _ = appendSpacedSegments(segs, d, line, font, baseDir, letterSpacing, penX)
			break
		}
		if idx > 0 {
			segs, penX = appendSpacedSegments(segs, d, line[:idx], font, baseDir, letterSpacing, penX)
		}
		penX = nextTabStop(penX, tc, spaceAdv)
		line = line[idx+1:]
	}
	return segs
}

// DrawPlatform draws text at (x, y) into d using core.Drawing.FillText.
//
// It draws inside the drawing's active transform stack so text scales
// automatically with a game view's virtual resolution transform, and wraps its
// style changes in Save/Restore so fill color, alpha, alignment, and baseline
// never leak to subsequent draw calls.
func DrawPlatform(d *core.Drawing, text string, x, y float32, style PlatformStyle) {
	if d == nil || text == "" || !finite32(style.Alpha) || style.Alpha < 0 {
		return
	}
	cfg := resolvePlatformConfig(d, text, style)
	if style.WritingMode == WritingVerticalRL {
		drawPlatformVertical(d, text, x, y, style, cfg)
		return
	}

	font := cfg.font
	alpha := resolveAlpha(style.Alpha)
	lo := style.lineLayoutOptions()
	lo.MaxWidth = cfg.maxW
	lo.MaxLines = effectiveCapLines(style.MaxLines, cfg.maxH, cfg.lineHeight, cfg.lineSpacing, style.Overrun)
	res := LayoutLines(text, lo, func(line string) float32 {
		return measurePlatformLineTabs(d, line, font, cfg.tc, cfg.letterSpacing)
	})
	lines := res.Lines
	if len(lines) == 0 {
		return
	}

	var lineStep float32
	if len(lines) > 1 {
		lineStep = cfg.lineHeight + cfg.lineSpacing
	}

	maxW := cfg.maxW

	type preparedLine struct {
		text      string
		align     Align
		textAlign core.TextAlign
		drawX     float32
		leftX     float32
		spanW     float32
		lineY     float32
		segments  []platformDrawSegment
	}

	lineTextAlign := func(a Align) (core.TextAlign, float32) {
		switch a {
		case AlignCenter:
			if maxW > 0 {
				return core.TextAlignCenter, x + maxW/2
			}
			return core.TextAlignCenter, x
		case AlignRight:
			if maxW > 0 {
				return core.TextAlignRight, x + maxW
			}
			return core.TextAlignRight, x
		default:
			return core.TextAlignLeft, x
		}
	}
	lineLeftFor := func(a Align, drawX, lineW float32) float32 {
		switch a {
		case AlignCenter:
			return drawX - lineW/2
		case AlignRight:
			return drawX - lineW
		default:
			return drawX
		}
	}

	prepared := make([]preparedLine, len(lines))
	for i, line := range lines {
		baseDir := resolveBaseDirection(style.Direction, res.lineDir(i))
		a := resolveAlign(style.Align, baseDir)
		lineW := measurePlatformLineTabs(d, line, font, cfg.tc, cfg.letterSpacing)
		lineY := y + float32(i)*lineStep
		if style.Baseline == core.BaselineTop {
			lineY += cfg.halfLeading
		}
		var segs []platformDrawSegment
		spanW := lineW
		if a == AlignJustify {
			if maxW > 0 && res.lineCanJustify(i) && lineW < maxW {
				if jsegs, ok := buildPlatformJustifiedSegments(d, line, font, baseDir, cfg.tc, cfg.letterSpacing, lineW, maxW); ok {
					segs = jsegs
					spanW = maxW
					a = AlignLeft
				}
			}
			if segs == nil {
				a = resolveAlign(AlignStart, baseDir)
			}
		}
		ta, drawX := lineTextAlign(a)
		lx := lineLeftFor(a, drawX, spanW)
		if segs == nil && (strings.ContainsRune(line, '\t') || cfg.letterSpacing != 0) {
			segs = buildPlatformLineSegments(d, line, font, baseDir, cfg.tc, cfg.letterSpacing)
		}
		if segs != nil {
			ta = core.TextAlignLeft
			drawX = lx
		}
		prepared[i] = preparedLine{
			text:      line,
			align:     a,
			textAlign: ta,
			drawX:     drawX,
			leftX:     lx,
			spanW:     spanW,
			lineY:     lineY,
			segments:  segs,
		}
	}

	fx := style.Effects
	hasOutline := fx.hasOutline()
	hasShadow := fx.hasShadow()
	hasLines := fx.Underline || fx.Strike
	useGrad := style.Gradient.Active()

	var metrics core.TextMetrics
	var baseOffset float32
	if hasLines || useGrad {
		metrics = d.TextMetrics("Mg", font)
		baseOffset = platformBaselineOffset(style.Baseline, metrics)
	}

	var ng normalizedGradient
	var globalGradBox gradientBox
	var lineGradBoxes []gradientBox
	if useGrad {
		ng = normalizeGradient(style.Gradient)
		ascent := metrics.Ascent
		descent := metrics.Descent
		if ascent <= 0 {
			ascent = float32(font.Size) * 0.8
		}
		if descent <= 0 {
			descent = float32(font.Size) * 0.2
		}
		boxH := ascent + descent
		minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
		maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
		lineGradBoxes = make([]gradientBox, len(prepared))
		for i, pl := range prepared {
			topY := pl.lineY + baseOffset - ascent
			lb := gradientBox{x: pl.leftX, y: topY, w: pl.spanW, h: boxH}
			lineGradBoxes[i] = lb
			if pl.spanW > 0 {
				minX = min(minX, lb.x)
				minY = min(minY, lb.y)
				maxX = max(maxX, lb.x+lb.w)
				maxY = max(maxY, lb.y+lb.h)
			}
		}
		if finite32(minX) && finite32(maxX) {
			globalGradBox = gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}
		}
	}

	drawDecorations := func(pad float32, overrideColor core.Color, applyGrad bool) {
		if !hasLines {
			return
		}
		if overrideColor != 0 {
			d.Save()
			d.SetFillColor(overrideColor)
		} else if applyGrad && useGrad && !style.Gradient.PerLine && globalGradBox.valid() {
			d.Save()
			d.SetFillGradient(globalGradBox.toCanvasLinear(ng))
		}
		for i, pl := range prepared {
			if pl.text == "" || pl.spanW <= 0 {
				continue
			}
			if applyGrad && useGrad && style.Gradient.PerLine && lineGradBoxes[i].valid() {
				d.SetFillGradient(lineGradBoxes[i].toCanvasLinear(ng))
			}
			lineBaseY := pl.lineY + baseOffset
			dm := platformDecorationMetrics(lineBaseY, metrics.Ascent, metrics.Descent, float32(font.Size))
			if fx.Underline {
				d.FillRect(pl.leftX-pad, dm.underlineY-pad, pl.spanW+2*pad, dm.thickness+2*pad)
			}
			if fx.Strike {
				d.FillRect(pl.leftX-pad, dm.strikeY-pad, pl.spanW+2*pad, dm.thickness+2*pad)
			}
		}
		if overrideColor != 0 || (applyGrad && useGrad && !style.Gradient.PerLine && globalGradBox.valid()) {
			d.Restore()
		}
	}

	d.Save()
	if style.Color != 0 && !useGrad {
		d.SetFillColor(style.Color)
	}
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	curTA := prepared[0].textAlign
	d.SetTextAlign(curTA)
	d.SetTextBaseline(style.Baseline)

	if hasShadow {
		blur := fx.ShadowBlur
		if !finite32(blur) || blur < 0 {
			blur = 0
		}
		d.SetShadow(fx.ShadowColor, float32(fx.Shadow.X), float32(fx.Shadow.Y), blur)
	}

	drawPrepared := func(pl preparedLine, stroke bool) {
		if pl.text == "" {
			return
		}
		if pl.textAlign != curTA {
			d.SetTextAlign(pl.textAlign)
			curTA = pl.textAlign
		}
		if pl.segments != nil {
			for _, seg := range pl.segments {
				if stroke {
					d.StrokeText(seg.text, pl.leftX+seg.x, pl.lineY, font)
				} else {
					d.FillText(seg.text, pl.leftX+seg.x, pl.lineY, font)
				}
			}
			return
		}
		if stroke {
			d.StrokeText(pl.text, pl.drawX, pl.lineY, font)
		} else {
			d.FillText(pl.text, pl.drawX, pl.lineY, font)
		}
	}

	if hasOutline {
		d.SetStrokeColor(fx.OutlineColor).
			SetLineWidth(fx.Outline * 2).
			SetLineJoin(core.JoinRound)
		for _, pl := range prepared {
			drawPrepared(pl, true)
		}
		if hasLines {
			drawDecorations(fx.Outline, fx.OutlineColor, false)
		}
		if hasShadow {
			// Clear shadow before filling so the fill does not double-shadow over the outline.
			d.SetShadow(core.Transparent, 0, 0, 0)
		}
	}

	if useGrad && !style.Gradient.PerLine && globalGradBox.valid() {
		d.SetFillGradient(globalGradBox.toCanvasLinear(ng))
	}
	for i, pl := range prepared {
		if useGrad && style.Gradient.PerLine && lineGradBoxes[i].valid() {
			d.SetFillGradient(lineGradBoxes[i].toCanvasLinear(ng))
		}
		drawPrepared(pl, false)
	}
	if hasLines {
		drawDecorations(0, 0, true)
	}
	d.Restore()
}

func drawPlatformVertical(d *core.Drawing, text string, x, y float32, style PlatformStyle, cfg resolvedPlatformConfig) {
	font := cfg.font
	colW := cfg.lineHeight
	alpha := resolveAlpha(style.Alpha)
	lo := LineLayoutOptions{
		MaxWidth:  cfg.maxH,
		Wrap:      style.Wrap,
		LineBreak: style.LineBreak,
		Overrun:   style.Overrun,
		MaxLines:  effectiveCapLines(style.MaxLines, cfg.maxW, colW, cfg.lineSpacing, style.Overrun),
		Ellipsis:  "…",
	}
	res := LayoutLines(text, lo, func(col string) float32 {
		return measurePlatformVerticalColumn(d, col, font, colW, cfg.tc, cfg.letterSpacing)
	})
	if len(res.Lines) == 0 {
		return
	}

	numCols := len(res.Lines)
	spaceAdv := platformSpaceAdvance(d, font)

	type vertGlyph struct {
		text    string
		cx, cy  float32
		rotated bool
		colIdx  int
	}
	type vertColSpan struct {
		x, y, w, h float32
	}

	var glyphs []vertGlyph
	colSpans := make([]vertColSpan, numCols)
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))

	for colIdx, col := range res.Lines {
		colH := measurePlatformVerticalColumn(d, col, font, colW, cfg.tc, cfg.letterSpacing)
		clusters := GraphemeClusters(col)
		var plan justifyPlan
		align := resolveAlign(style.Align, l10n.DirLTR)
		if align == AlignJustify {
			if cfg.maxH > 0 && res.lineCanJustify(colIdx) && colH < cfg.maxH {
				plan = buildClusterJustifyPlan(clusters, colH, cfg.maxH)
			}
			align = AlignLeft
		}
		spanH := colH
		if plan.active {
			spanH = cfg.maxH
		}
		colX := verticalColumnX(x, colIdx, numCols, colW, cfg.lineSpacing, cfg.maxW)
		startY := alignedX(y, spanH, cfg.maxH, align)
		colSpans[colIdx] = vertColSpan{x: colX, y: startY, w: colW, h: spanH}
		if spanH > 0 {
			minX = min(minX, colX)
			minY = min(minY, startY)
			maxX = max(maxX, colX+colW)
			maxY = max(maxY, startY+spanH)
		}

		var penY float32
		spaced := false
		for clIdx, cl := range clusters {
			if cl == "\t" {
				penY = nextTabStop(penY, cfg.tc, spaceAdv)
				spaced = false
				continue
			}
			if spaced {
				penY += cfg.letterSpacing
			}
			spaced = true
			adv := platformVerticalClusterAdvance(d, cl, font, colW, spaceAdv)
			if cl != " " {
				r, _ := utf8.DecodeRuneInString(cl)
				glyphs = append(glyphs, vertGlyph{
					text:    cl,
					cx:      colX + colW*0.5,
					cy:      startY + penY + adv*0.5,
					rotated: shouldRotateInVertical(r),
					colIdx:  colIdx,
				})
			}
			penY += adv
			if plan.active && clIdx < len(plan.gapMask) && plan.gapMask[clIdx] {
				penY += plan.perGap
			}
		}
	}

	fx := style.Effects
	hasOutline := fx.hasOutline()
	hasShadow := fx.hasShadow()
	hasLines := fx.Underline || fx.Strike
	useGrad := style.Gradient.Active()

	var ng normalizedGradient
	var globalBox gradientBox
	if useGrad {
		ng = normalizeGradient(style.Gradient)
		if finite32(minX) && finite32(maxX) {
			globalBox = gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}
		}
	}

	thick := max(1, float32(math.Round(float64(float32(font.Size)*0.07))))
	drawVertDecorations := func(pad float32, overrideColor core.Color, applyGrad bool) {
		if !hasLines {
			return
		}
		if overrideColor != 0 {
			d.Save()
			d.SetFillColor(overrideColor)
		} else if applyGrad && useGrad && !style.Gradient.PerLine && globalBox.valid() {
			d.Save()
			d.SetFillGradient(globalBox.toCanvasLinear(ng))
		}
		for _, sp := range colSpans {
			if sp.h <= 0 {
				continue
			}
			if applyGrad && useGrad && style.Gradient.PerLine {
				d.SetFillGradient(gradientBox(sp).toCanvasLinear(ng))
			}
			if fx.Underline {
				d.FillRect(sp.x+sp.w-pad, sp.y-pad, thick+2*pad, sp.h+2*pad)
			}
			if fx.Strike {
				d.FillRect(sp.x+sp.w*0.5-thick*0.5-pad, sp.y-pad, thick+2*pad, sp.h+2*pad)
			}
		}
		if overrideColor != 0 || (applyGrad && useGrad && !style.Gradient.PerLine && globalBox.valid()) {
			d.Restore()
		}
	}

	d.Save()
	if style.Color != 0 && !useGrad {
		d.SetFillColor(style.Color)
	}
	if alpha < 1 {
		d.SetAlpha(alpha)
	}
	d.SetTextAlign(core.TextAlignCenter)
	d.SetTextBaseline(core.BaselineMiddle)

	if hasShadow {
		blur := fx.ShadowBlur
		if !finite32(blur) || blur < 0 {
			blur = 0
		}
		d.SetShadow(fx.ShadowColor, float32(fx.Shadow.X), float32(fx.Shadow.Y), blur)
	}

	drawVertGlyph := func(g vertGlyph, stroke bool, gradBox gradientBox, applyGrad bool) {
		if g.rotated {
			d.Save().Translate(g.cx, g.cy).Rotate(math.Pi / 2)
			if applyGrad && gradBox.valid() {
				d.SetFillGradient(gradBox.toCanvasLinearRotated(ng, g.cx, g.cy))
			}
			if stroke {
				d.StrokeText(g.text, 0, 0, font)
			} else {
				d.FillText(g.text, 0, 0, font)
			}
			d.Restore()
			return
		}
		if stroke {
			d.StrokeText(g.text, g.cx, g.cy, font)
		} else {
			d.FillText(g.text, g.cx, g.cy, font)
		}
	}

	if hasOutline {
		d.SetStrokeColor(fx.OutlineColor).
			SetLineWidth(fx.Outline * 2).
			SetLineJoin(core.JoinRound)
		for _, g := range glyphs {
			drawVertGlyph(g, true, gradientBox{}, false)
		}
		if hasLines {
			drawVertDecorations(fx.Outline, fx.OutlineColor, false)
		}
		if hasShadow {
			d.SetShadow(core.Transparent, 0, 0, 0)
		}
	}

	if useGrad && !style.Gradient.PerLine && globalBox.valid() {
		d.SetFillGradient(globalBox.toCanvasLinear(ng))
	}
	lastCol := -1
	for _, g := range glyphs {
		activeBox := globalBox
		if useGrad && style.Gradient.PerLine {
			sp := colSpans[g.colIdx]
			activeBox = gradientBox(sp)
			if g.colIdx != lastCol && sp.h > 0 {
				d.SetFillGradient(activeBox.toCanvasLinear(ng))
			}
			lastCol = g.colIdx
		}
		drawVertGlyph(g, false, activeBox, useGrad)
	}
	if hasLines {
		drawVertDecorations(0, 0, true)
	}
	d.Restore()
}

// MeasurePlatform returns the bounding width and height of text laid out with
// style on d.
func MeasurePlatform(d *core.Drawing, text string, style PlatformStyle) core.Size {
	if d == nil || text == "" {
		return core.Size{}
	}
	cfg := resolvePlatformConfig(d, text, style)
	w, h, _ := measurePlatformWithConfig(d, text, style, cfg, false)
	return core.Size{Width: core.Points(w), Height: core.Points(h)}
}

func (style PlatformStyle) lineLayoutOptions() LineLayoutOptions {
	return LineLayoutOptions{
		MaxWidth:  style.MaxWidth,
		Wrap:      style.Wrap,
		LineBreak: style.LineBreak,
		Overrun:   style.Overrun,
		MaxLines:  style.MaxLines,
		Ellipsis:  "…",
	}
}

func resolvePlatformFont(font core.Font) core.Font {
	if font.Size <= 0 {
		font.Size = core.DefaultFontSize
	}
	return font
}

func resolvePlatformLineHeight(d *core.Drawing, font core.Font, override float32) float32 {
	if override > 0 {
		return override
	}
	m := d.TextMetrics("Mg", font)
	if m.LineHeight > 0 {
		return m.LineHeight
	}
	if sum := m.Ascent + m.Descent; sum > 0 {
		return sum
	}
	return float32(font.Size) * 1.2
}

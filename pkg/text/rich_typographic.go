package text

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo/core"
)

// buildRichClusterJustifyPlan computes extra spacing gaps across rich grapheme
// clusters on a soft-wrapped line for AlignJustify. Clusters before the last
// '\t' are never stretched so tab stops stay aligned.
func buildRichClusterJustifyPlan(clusters [][]indexedRichToken, lineW, targetWidth float32) justifyPlan {
	extra := targetWidth - lineW
	if !finite32(extra) || extra <= 1e-4 || len(clusters) < 2 {
		return justifyPlan{}
	}
	startIdx := 0
	for i, cl := range clusters {
		if len(cl) == 1 && cl[0].token.Kind == TokenGlyph && cl[0].token.Rune == '\t' {
			startIdx = i + 1
		}
	}
	if startIdx >= len(clusters)-1 {
		return justifyPlan{}
	}

	isSpaceCl := func(cl []indexedRichToken) bool {
		return len(cl) == 1 && cl[0].token.Kind == TokenGlyph && cl[0].token.Rune == ' '
	}
	firstNonSpace, lastNonSpace := -1, -1
	for i := startIdx; i < len(clusters); i++ {
		if !isSpaceCl(clusters[i]) {
			if firstNonSpace < 0 {
				firstNonSpace = i
			}
			lastNonSpace = i
		}
	}
	if firstNonSpace < 0 || lastNonSpace <= firstNonSpace {
		return justifyPlan{}
	}

	spaceCount := 0
	for i := firstNonSpace + 1; i < lastNonSpace; i++ {
		if isSpaceCl(clusters[i]) {
			spaceCount++
		}
	}
	if spaceCount > 0 {
		mask := make([]bool, len(clusters))
		for i := firstNonSpace + 1; i < lastNonSpace; i++ {
			if isSpaceCl(clusters[i]) {
				mask[i] = true
			}
		}
		return justifyPlan{
			active:   true,
			perGap:   extra / float32(spaceCount),
			useSpace: true,
			gapMask:  mask,
		}
	}

	clusterCJK := func(cl []indexedRichToken) bool {
		if len(cl) == 0 || cl[0].token.Kind != TokenGlyph {
			return false
		}
		return isCJKJustifyRune(cl[0].token.Rune)
	}
	cjkGaps := 0
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if clusterCJK(clusters[i]) || clusterCJK(clusters[i+1]) {
			cjkGaps++
		}
	}
	if cjkGaps == 0 {
		return justifyPlan{}
	}
	mask := make([]bool, len(clusters))
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if clusterCJK(clusters[i]) || clusterCJK(clusters[i+1]) {
			mask[i] = true
		}
	}
	return justifyPlan{
		active:   true,
		perGap:   extra / float32(cjkGaps),
		useSpace: false,
		gapMask:  mask,
	}
}

func richPlacementsGradientBoxes(placements []RichPlacement, ox, oy float32, perLine bool) (globalBox gradientBox, lineBoxes map[int]gradientBox) {
	if len(placements) == 0 {
		return gradientBox{}, nil
	}
	minX, minY := float32(math.Inf(1)), float32(math.Inf(1))
	maxX, maxY := float32(math.Inf(-1)), float32(math.Inf(-1))
	if perLine {
		lineBoxes = make(map[int]gradientBox)
	}
	found := false
	for _, p := range placements {
		if p.Kind != TokenGlyph {
			continue
		}
		px0, py0 := ox+p.X, oy+p.Y
		px1, py1 := px0+p.W, py0+p.H
		if p.Rotated {
			cx := px0 + p.W*0.5
			cy := py0 + p.H*0.5
			px0, py0 = cx-p.H*0.5, cy-p.W*0.5
			px1, py1 = cx+p.H*0.5, cy+p.W*0.5
		}
		found = true
		minX = min(minX, px0)
		minY = min(minY, py0)
		maxX = max(maxX, px1)
		maxY = max(maxY, py1)
		if perLine {
			if lb, ok := lineBoxes[p.Line]; ok {
				lx0, ly0 := min(lb.x, px0), min(lb.y, py0)
				lx1, ly1 := max(lb.x+lb.w, px1), max(lb.y+lb.h, py1)
				lineBoxes[p.Line] = gradientBox{x: lx0, y: ly0, w: lx1 - lx0, h: ly1 - ly0}
			} else {
				lineBoxes[p.Line] = gradientBox{x: px0, y: py0, w: px1 - px0, h: py1 - py0}
			}
		}
	}
	if !found {
		return gradientBox{}, lineBoxes
	}
	return gradientBox{x: minX, y: minY, w: maxX - minX, h: maxY - minY}, lineBoxes
}

func layoutRichItemsBitmapVertical(font *Font, items []indexedRichToken, opts RichOptions, baseScale float32, tc tabConfig) RichLayout {
	if len(items) == 0 {
		return RichLayout{vertical: true}
	}
	maxW := sanitizeNonNegFinite32(opts.MaxWidth)
	maxH := sanitizeNonNegFinite32(opts.MaxHeight)
	lineSpacing := opts.LineSpacing
	if !finite32(lineSpacing) {
		lineSpacing = 0
	}
	baseColW := font.verticalColumnWidth(baseScale)
	spaceAdv := font.tabSpaceAdvance(baseScale)

	measureCol := func(seq []indexedRichToken) float32 {
		var penY float32
		for _, it := range seq {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				if tok.Rune == '\t' {
					penY = nextTabStop(penY, tc, spaceAdv)
					continue
				}
				af, _, _ := resolveBitmapStyleFont(font, tok.Style, opts)
				_, g, rotated, ok := af.verticalGlyph(tok.Rune)
				if !ok {
					af.logMissingGlyph(tok.Rune)
					continue
				}
				penY += af.verticalGlyphAdvance(tok.Rune, g, rotated, itemScale)
			case TokenIcon:
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, ih, adv, _ := resolveIconMetrics(icon, tok, itemScale)
				if ih > 0 {
					penY += ih
				} else {
					penY += adv
				}
			}
		}
		return penY
	}

	lo := LineLayoutOptions{
		MaxWidth:  maxH,
		Wrap:      opts.Wrap,
		LineBreak: opts.LineBreak,
		Overrun:   opts.Overrun,
		MaxLines:  effectiveCapLines(opts.MaxLines, maxW, baseColW, lineSpacing, opts.Overrun),
		Ellipsis:  font.ellipsisString(),
	}
	wrapped, overflow := layoutRichLines(items, lo, 0, measureCol)
	if len(wrapped) == 0 {
		return RichLayout{vertical: true, overflow: overflow}
	}

	numCols := len(wrapped)
	colWidths := make([]float32, numCols)
	for ci, wl := range wrapped {
		cw := baseColW
		for _, it := range wl.tokens {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				af, _, _ := resolveBitmapStyleFont(font, tok.Style, opts)
				if w := af.verticalColumnWidth(itemScale); w > cw {
					cw = w
				}
			case TokenIcon:
				if opts.Icons != nil {
					if icon, ok := opts.Icons(tok.IconName); ok {
						iw, _, _, _ := resolveIconMetrics(icon, tok, itemScale)
						if iw > cw {
							cw = iw
						}
					}
				}
			}
		}
		colWidths[ci] = cw
	}

	var totalW float32
	for ci, cw := range colWidths {
		totalW += cw
		if ci+1 < numCols {
			totalW += lineSpacing
		}
	}
	rightEdge := totalW
	if maxW > 0 {
		rightEdge = maxW
	}

	layout := RichLayout{
		Lines:    make([]RichLine, 0, numCols),
		vertical: true,
		overflow: overflow,
	}

	curRight := rightEdge
	var maxColH float32
	for colIdx, wl := range wrapped {
		colW := colWidths[colIdx]
		colX := curRight - colW
		curRight = colX - lineSpacing

		colH := measureCol(wl.tokens)
		clusters := groupRichClusters(wl.tokens)
		lineAlign := opts.Align
		if wl.hasAlign {
			lineAlign = wl.align
		}
		resolvedAlign := resolveAlign(lineAlign, l10n.DirLTR)
		var plan justifyPlan
		if resolvedAlign == AlignJustify {
			if maxH > 0 && wl.softBreak && colH < maxH {
				plan = buildRichClusterJustifyPlan(clusters, colH, maxH)
			}
			resolvedAlign = AlignLeft
		}
		spanH := colH
		if plan.active {
			spanH = maxH
		}
		if spanH > maxColH {
			maxColH = spanH
		}
		startY := alignedX(0, spanH, maxH, resolvedAlign)

		layout.Lines = append(layout.Lines, RichLine{
			Index:    colIdx,
			X:        colX,
			Y:        startY,
			Width:    colW,
			Height:   spanH,
			Baseline: colW * 0.5,
		})

		var penY float32
		for clIdx, cl := range clusters {
			clStartY := startY + penY
			clRuneStart, clRuneEnd := -1, -1
			clLink := -1
			clIsEllipsis := cl[0].isEllipsis

			for _, it := range cl {
				tok := it.token
				itemScale := baseScale * tok.Style.effectiveScale()
				if it.linkIndex >= 0 && clLink < 0 {
					clLink = it.linkIndex
				}
				if tok.Kind == TokenGlyph && !it.isEllipsis && it.runeStart >= 0 {
					if clRuneStart < 0 || it.runeStart < clRuneStart {
						clRuneStart = it.runeStart
					}
					if it.runeStart+1 > clRuneEnd {
						clRuneEnd = it.runeStart + 1
					}
				}
				switch tok.Kind {
				case TokenGlyph:
					if tok.Rune == '\t' {
						nextY := nextTabStop(penY, tc, spaceAdv)
						adv := nextY - penY
						appendRichBgRect(&layout.bgRects, colX, startY+penY, colW, adv, tok.Style.BgColor, it.index)
						penY = nextY
						continue
					}
					af, fauxB, fauxI := resolveBitmapStyleFont(font, tok.Style, opts)
					drawnRune, g, rotated, ok := af.verticalGlyph(tok.Rune)
					if !ok {
						af.logMissingGlyph(tok.Rune)
						continue
					}
					adv := af.verticalGlyphAdvance(tok.Rune, g, rotated, itemScale)
					tokY := startY + penY
					if g.Frame.W > 0 && g.Frame.H > 0 {
						gw := g.Frame.W * itemScale
						gh := g.Frame.H * itemScale
						rStart, rEnd := it.runeStart, it.runeStart+1
						if it.isEllipsis || it.runeStart < 0 {
							rStart, rEnd = -1, -1
						}
						layout.Placements = append(layout.Placements, RichPlacement{
							Index:      it.index,
							Kind:       TokenGlyph,
							Rune:       drawnRune,
							Text:       string(drawnRune),
							Glyph:      g,
							Font:       af,
							Style:      tok.Style,
							Scale:      itemScale,
							X:          colX + (colW-gw)*0.5,
							Y:          tokY + (adv-gh)*0.5,
							W:          gw,
							H:          gh,
							BaselineY:  tokY + adv*0.5,
							Line:       colIdx,
							RuneStart:  rStart,
							RuneEnd:    rEnd,
							FauxBold:   fauxB,
							FauxItalic: fauxI,
							Rotated:    rotated,
						})
					}
					appendRichBgRect(&layout.bgRects, colX, tokY, colW, adv, tok.Style.BgColor, it.index)
					penY += adv
				case TokenIcon:
					if opts.Icons == nil {
						continue
					}
					icon, ok := opts.Icons(tok.IconName)
					if !ok {
						continue
					}
					iw, ih, adv, _ := resolveIconMetrics(icon, tok, itemScale)
					slotH := ih
					if slotH <= 0 {
						slotH = adv
					}
					tokY := startY + penY
					if iw > 0 && ih > 0 {
						layout.Placements = append(layout.Placements, RichPlacement{
							Index:     it.index,
							Kind:      TokenIcon,
							Icon:      icon,
							Style:     tok.Style,
							Scale:     itemScale,
							X:         colX + (colW-iw)*0.5,
							Y:         tokY + (slotH-ih)*0.5,
							W:         iw,
							H:         ih,
							BaselineY: tokY + slotH,
							Line:      colIdx,
							RuneStart: -1,
							RuneEnd:   -1,
						})
					}
					appendRichBgRect(&layout.bgRects, colX, tokY, colW, slotH, tok.Style.BgColor, it.index)
					penY += slotH
				}
			}

			if plan.active && clIdx < len(plan.gapMask) && plan.gapMask[clIdx] {
				penY += plan.perGap
			}
			clH := (startY + penY) - clStartY
			if clH > 0 {
				if clLink >= 0 {
					appendRichLinkRect(&layout.linkRects, clLink, colIdx, true, colX, clStartY, colW, clH)
				}
				if !clIsEllipsis && clRuneStart >= 0 {
					layout.glyphCells = append(layout.glyphCells, richGlyphCell{
						runeStart: clRuneStart,
						runeEnd:   clRuneEnd,
						line:      colIdx,
						bounds: core.Bounds{
							Origin: core.Point{X: core.Points(colX), Y: core.Points(clStartY)},
							Size:   core.Size{Width: core.Points(colW), Height: core.Points(clH)},
						},
					})
				}
			}
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(totalW),
		Height: core.Points(maxColH),
	}
	return layout
}

func layoutRichItemsPlatformVertical(
	d *core.Drawing,
	items []indexedRichToken,
	style PlatformStyle,
	opts RichOptions,
	baseFont core.Font,
	baseScale, maxW, maxH, lineSpacing float32,
	align Align,
	baseLineH float32,
	wrapMode Wrap,
	lineBreak LineBreakStyle,
	overrun Overrun,
	maxLines int,
	tc tabConfig,
) RichLayout {
	if len(items) == 0 {
		return RichLayout{isPlatform: true, vertical: true}
	}
	baseScaledFont := resolveRichPlatformFont(baseFont, RichStyle{Scale: 1}, baseScale)
	spaceAdv := platformSpaceAdvance(d, baseScaledFont)

	measureCol := func(seq []indexedRichToken) float32 {
		var penY float32
		for _, cl := range groupRichClusters(seq) {
			tok := cl[0].token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				if tok.Rune == '\t' && len(cl) == 1 {
					penY = nextTabStop(penY, tc, spaceAdv)
					continue
				}
				pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
				lh, _, _ := platformFontMetrics(d, pf, style.LineHeight*itemScale)
				var b strings.Builder
				for _, it := range cl {
					b.WriteRune(it.token.Rune)
				}
				penY += platformVerticalClusterAdvance(d, b.String(), pf, lh, platformSpaceAdvance(d, pf))
			case TokenIcon:
				if opts.Icons == nil {
					continue
				}
				icon, ok := opts.Icons(tok.IconName)
				if !ok {
					continue
				}
				_, ih, adv, _ := resolveIconMetrics(icon, tok, itemScale)
				if ih > 0 {
					penY += ih
				} else {
					penY += adv
				}
			}
		}
		return penY
	}

	lo := LineLayoutOptions{
		MaxWidth:  maxH,
		Wrap:      wrapMode,
		LineBreak: lineBreak,
		Overrun:   overrun,
		MaxLines:  effectiveCapLines(maxLines, maxW, baseLineH, lineSpacing, overrun),
		Ellipsis:  "…",
	}
	wrapped, overflow := layoutRichLines(items, lo, 0, measureCol)
	if len(wrapped) == 0 {
		return RichLayout{isPlatform: true, vertical: true, overflow: overflow}
	}

	numCols := len(wrapped)
	colWidths := make([]float32, numCols)
	for ci, wl := range wrapped {
		cw := baseLineH
		for _, it := range wl.tokens {
			tok := it.token
			itemScale := baseScale * tok.Style.effectiveScale()
			switch tok.Kind {
			case TokenGlyph:
				pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
				lh, _, _ := platformFontMetrics(d, pf, style.LineHeight*itemScale)
				if lh > cw {
					cw = lh
				}
			case TokenIcon:
				if opts.Icons != nil {
					if icon, ok := opts.Icons(tok.IconName); ok {
						iw, _, _, _ := resolveIconMetrics(icon, tok, itemScale)
						if iw > cw {
							cw = iw
						}
					}
				}
			}
		}
		colWidths[ci] = cw
	}

	var totalW float32
	for ci, cw := range colWidths {
		totalW += cw
		if ci+1 < numCols {
			totalW += lineSpacing
		}
	}
	rightEdge := totalW
	if maxW > 0 {
		rightEdge = maxW
	}

	layout := RichLayout{
		Lines:      make([]RichLine, 0, numCols),
		isPlatform: true,
		vertical:   true,
		overflow:   overflow,
	}

	curRight := rightEdge
	var maxColH float32
	for colIdx, wl := range wrapped {
		colW := colWidths[colIdx]
		colX := curRight - colW
		curRight = colX - lineSpacing

		colH := measureCol(wl.tokens)
		clusters := groupRichClusters(wl.tokens)
		lineAlign := align
		if wl.hasAlign {
			lineAlign = wl.align
		}
		resolvedAlign := resolveAlign(lineAlign, l10n.DirLTR)
		var plan justifyPlan
		if resolvedAlign == AlignJustify {
			if maxH > 0 && wl.softBreak && colH < maxH {
				plan = buildRichClusterJustifyPlan(clusters, colH, maxH)
			}
			resolvedAlign = AlignLeft
		}
		spanH := colH
		if plan.active {
			spanH = maxH
		}
		if spanH > maxColH {
			maxColH = spanH
		}
		startY := alignedX(0, spanH, maxH, resolvedAlign)

		layout.Lines = append(layout.Lines, RichLine{
			Index:    colIdx,
			X:        colX,
			Y:        startY,
			Width:    colW,
			Height:   spanH,
			Baseline: colW * 0.5,
		})

		var penY float32
		for clIdx, cl := range clusters {
			tok := cl[0].token
			itemScale := baseScale * tok.Style.effectiveScale()
			clStartY := startY + penY
			clLink := cl[0].linkIndex
			clIsEllipsis := cl[0].isEllipsis
			clRuneStart := cl[0].runeStart
			clRuneEnd := clRuneStart
			if clRuneStart >= 0 {
				clRuneEnd = clRuneStart + len(cl)
			}

			switch tok.Kind {
			case TokenGlyph:
				if tok.Rune == '\t' && len(cl) == 1 {
					nextY := nextTabStop(penY, tc, spaceAdv)
					adv := nextY - penY
					appendRichBgRect(&layout.bgRects, colX, clStartY, colW, adv, tok.Style.BgColor, cl[0].index)
					penY = nextY
				} else {
					var b strings.Builder
					for _, it := range cl {
						b.WriteRune(it.token.Rune)
					}
					clText := b.String()
					pf := resolveRichPlatformFont(baseFont, tok.Style, baseScale)
					lh, gAsc, gDesc := platformFontMetrics(d, pf, style.LineHeight*itemScale)
					adv := platformVerticalClusterAdvance(d, clText, pf, lh, platformSpaceAdvance(d, pf))
					gw := d.MeasureText(clText, pf)
					appendRichBgRect(&layout.bgRects, colX, clStartY, colW, adv, tok.Style.BgColor, cl[0].index)
					if clText != " " {
						r, _ := utf8.DecodeRuneInString(clText)
						rot := shouldRotateInVertical(r)
						gx := colX + (colW-gw)*0.5
						gy := clStartY + (adv-(gAsc+gDesc))*0.5
						baseY := gy + gAsc
						rStart, rEnd := clRuneStart, clRuneEnd
						if clIsEllipsis || clRuneStart < 0 {
							rStart, rEnd = -1, -1
						}
						plIdx := len(layout.Placements)
						layout.Placements = append(layout.Placements, RichPlacement{
							Index:        cl[0].index,
							Kind:         TokenGlyph,
							Rune:         r,
							Text:         clText,
							Style:        tok.Style,
							Scale:        itemScale,
							X:            gx,
							Y:            gy,
							W:            gw,
							H:            gAsc + gDesc,
							BaselineY:    baseY,
							Line:         colIdx,
							RuneStart:    rStart,
							RuneEnd:      rEnd,
							Rotated:      rot,
							PlatformFont: pf,
							isPlatform:   true,
						})
						runX := gx
						runBaseY := baseY
						if rot {
							runX = colX + colW*0.5
							runBaseY = clStartY + adv*0.5
						}
						run := &platformRun{
							x:         runX,
							baselineY: runBaseY,
							width:     gw,
							font:      pf,
							rotated:   rot,
							clusters: []platformCluster{{
								text:       clText,
								index:      cl[0].index,
								runeStart:  clRuneStart,
								runeEnd:    clRuneEnd,
								linkIndex:  clLink,
								isEllipsis: clIsEllipsis,
								style:      tok.Style,
								start:      0,
								end:        gw,
								placement:  plIdx,
							}},
						}
						layout.platformRuns = append(layout.platformRuns, run)
					}
					penY += adv
				}
			case TokenIcon:
				if opts.Icons != nil {
					if icon, ok := opts.Icons(tok.IconName); ok {
						iw, ih, adv, _ := resolveIconMetrics(icon, tok, itemScale)
						slotH := ih
						if slotH <= 0 {
							slotH = adv
						}
						appendRichBgRect(&layout.bgRects, colX, clStartY, colW, slotH, tok.Style.BgColor, cl[0].index)
						if iw > 0 && ih > 0 {
							layout.Placements = append(layout.Placements, RichPlacement{
								Index:      cl[0].index,
								Kind:       TokenIcon,
								Icon:       icon,
								Style:      tok.Style,
								Scale:      itemScale,
								X:          colX + (colW-iw)*0.5,
								Y:          clStartY + (slotH-ih)*0.5,
								W:          iw,
								H:          ih,
								BaselineY:  clStartY + slotH,
								Line:       colIdx,
								RuneStart:  -1,
								RuneEnd:    -1,
								isPlatform: true,
							})
						}
						penY += slotH
					}
				}
			}

			if plan.active && clIdx < len(plan.gapMask) && plan.gapMask[clIdx] {
				penY += plan.perGap
			}
			clH := (startY + penY) - clStartY
			if clH > 0 {
				if clLink >= 0 {
					appendRichLinkRect(&layout.linkRects, clLink, colIdx, true, colX, clStartY, colW, clH)
				}
				if !clIsEllipsis && clRuneStart >= 0 {
					layout.glyphCells = append(layout.glyphCells, richGlyphCell{
						runeStart: clRuneStart,
						runeEnd:   clRuneEnd,
						line:      colIdx,
						bounds: core.Bounds{
							Origin: core.Point{X: core.Points(colX), Y: core.Points(clStartY)},
							Size:   core.Size{Width: core.Points(colW), Height: core.Points(clH)},
						},
					})
				}
			}
		}
	}

	layout.Size = core.Size{
		Width:  core.Points(totalW),
		Height: core.Points(maxColH),
	}
	return layout
}

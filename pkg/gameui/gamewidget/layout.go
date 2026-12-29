package gamewidget

import (
	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

func measureText(s string, font core.Font, theme *Theme) (w, h float32) {
	m := measureTextBox(s, font, 0, text.WrapNone, text.OverrunNone, 0, theme)
	return m.width, m.height
}

type widthMeasurable interface {
	measureForWidth(maxW float32, theme *Theme) core.Size
}

func measureWidgetForWidth(w Widget, maxW float32, theme *Theme) core.Size {
	if maxW > 0 {
		if wm, ok := w.(widthMeasurable); ok {
			return wm.measureForWidth(maxW, theme)
		}
	}
	return w.measure(theme)
}

func sanitizeBounds(bounds core.Bounds) (x, y, w, h float32) {
	x = float32(bounds.Origin.X)
	if !isFinite32(x) {
		x = 0
	}
	y = float32(bounds.Origin.Y)
	if !isFinite32(y) {
		y = 0
	}
	w = nonNegFinite32(float32(bounds.Size.Width))
	h = nonNegFinite32(float32(bounds.Size.Height))
	return x, y, w, h
}

func applySizeConstraints(prefW, prefH float32, sp layoutSpec) core.Size {
	w, h := nonNegFinite32(prefW), nonNegFinite32(prefH)
	if isPositiveFinite32(sp.Width) {
		w = sp.Width
	}
	if isPositiveFinite32(sp.Height) {
		h = sp.Height
	}
	if isPositiveFinite32(sp.MinWidth) && w < sp.MinWidth {
		w = sp.MinWidth
	}
	if isPositiveFinite32(sp.MinHeight) && h < sp.MinHeight {
		h = sp.MinHeight
	}
	return core.Size{Width: core.Points(max(0, w)), Height: core.Points(max(0, h))}
}

func effectiveAlign(childAlign, containerAlign Align) Align {
	if childAlign != AlignDefault {
		return childAlign
	}
	if containerAlign != AlignDefault {
		return containerAlign
	}
	return AlignStretch
}

func zeroTreeBounds(w Widget) {
	if w == nil {
		return
	}
	w.setBounds(core.Bounds{})
	for _, c := range w.childWidgets() {
		zeroTreeBounds(c)
	}
}

type heightForWidthWidget interface {
	heightForWidth(width float32, theme *Theme) float32
}

type widthForHeightWidget interface {
	widthForHeight(height float32, theme *Theme) float32
}

func measureHeightForWidth(w Widget, width float32, theme *Theme) float32 {
	if w == nil || w.spec().Hidden {
		return 0
	}
	if hw, ok := w.(heightForWidthWidget); ok {
		return hw.heightForWidth(width, theme)
	}
	return float32(measureWidgetForWidth(w, width, theme).Height)
}

func measureWidthForHeight(w Widget, height float32, theme *Theme) float32 {
	if w == nil || w.spec().Hidden {
		return 0
	}
	if wh, ok := w.(widthForHeightWidget); ok {
		return wh.widthForHeight(height, theme)
	}
	return float32(w.measure(theme).Width)
}

// --- Measure implementations ---

func (p *Panel) measure(theme *Theme) core.Size {
	return p.measureForWidth(p.Width, theme)
}

func (p *Panel) measureForWidth(maxW float32, theme *Theme) core.Size {
	theme = scopeTheme(p.Theme, theme)
	padX := float32(p.Padding.Left + p.Padding.Right)
	padY := float32(p.Padding.Top + p.Padding.Bottom)
	availOuterW := p.Width
	if availOuterW <= 0 {
		availOuterW = maxW
	}
	innerMaxW := max(0, availOuterW-padX)
	var cw, ch float32
	if p.Child != nil && !p.Child.spec().Hidden {
		if availOuterW > 0 && p.Height <= 0 {
			if hw, ok := p.Child.(heightForWidthWidget); ok {
				cw = innerMaxW
				ch = hw.heightForWidth(cw, theme)
				return applySizeConstraints(cw+padX, ch+padY, p.spec())
			}
		}
		if p.Height > 0 && p.Width <= 0 {
			if wh, ok := p.Child.(widthForHeightWidget); ok {
				ch = max(0, p.Height-padY)
				cw = wh.widthForHeight(ch, theme)
				return applySizeConstraints(cw+padX, ch+padY, p.spec())
			}
		}
		cs := measureWidgetForWidth(p.Child, innerMaxW, theme)
		cw, ch = float32(cs.Width), float32(cs.Height)
	}
	return applySizeConstraints(cw+padX, ch+padY, p.spec())
}

func (p *Panel) heightForWidth(width float32, theme *Theme) float32 {
	theme = scopeTheme(p.Theme, theme)
	padX := float32(p.Padding.Left + p.Padding.Right)
	padY := float32(p.Padding.Top + p.Padding.Bottom)
	var ch float32
	if p.Child != nil && !p.Child.spec().Hidden {
		ch = measureHeightForWidth(p.Child, max(0, width-padX), theme)
	}
	return float32(applySizeConstraints(width, ch+padY, p.spec()).Height)
}

func (p *Panel) widthForHeight(height float32, theme *Theme) float32 {
	theme = scopeTheme(p.Theme, theme)
	padX := float32(p.Padding.Left + p.Padding.Right)
	padY := float32(p.Padding.Top + p.Padding.Bottom)
	var cw float32
	if p.Child != nil && !p.Child.spec().Hidden {
		cw = measureWidthForHeight(p.Child, max(0, height-padY), theme)
	}
	return float32(applySizeConstraints(cw+padX, height, p.spec()).Width)
}

func (b *VBox) measure(theme *Theme) core.Size {
	return b.measureForWidth(b.Width, theme)
}

func (b *VBox) measureForWidth(maxW float32, theme *Theme) core.Size {
	padX := float32(b.Padding.Left + b.Padding.Right)
	padY := float32(b.Padding.Top + b.Padding.Bottom)
	availOuterW := b.Width
	if availOuterW <= 0 {
		availOuterW = maxW
	}
	innerMaxW := max(0, availOuterW-padX)
	var maxChildW, sumH float32
	visible := 0
	for _, c := range b.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		cs := measureWidgetForWidth(c, innerMaxW, theme)
		cw, ch := float32(cs.Width), float32(cs.Height)
		if availOuterW > 0 && c.spec().Height <= 0 {
			if hw, ok := c.(heightForWidthWidget); ok {
				targetW := innerMaxW
				if a := effectiveAlign(c.spec().Align, b.Align); a != AlignStretch {
					targetW = min(cw, targetW)
				} else if c.spec().Width > 0 {
					targetW = min(c.spec().Width, targetW)
				}
				ch = hw.heightForWidth(targetW, theme)
			}
		}
		if cw > maxChildW {
			maxChildW = cw
		}
		sumH += ch
		visible++
	}
	if visible > 1 && b.Spacing > 0 {
		sumH += float32(b.Spacing * float32(visible-1))
	}
	return applySizeConstraints(maxChildW+padX, sumH+padY, b.spec())
}

func (b *VBox) heightForWidth(width float32, theme *Theme) float32 {
	if b.Height > 0 {
		return float32(applySizeConstraints(width, b.Height, b.spec()).Height)
	}
	padX := float32(b.Padding.Left + b.Padding.Right)
	padY := float32(b.Padding.Top + b.Padding.Bottom)
	innerW := max(0, width-padX)
	var sumH float32
	visible := 0
	for _, c := range b.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		sp := c.spec()
		targetW := innerW
		if a := effectiveAlign(sp.Align, b.Align); a != AlignStretch {
			targetW = min(float32(c.measure(theme).Width), innerW)
		} else if sp.Width > 0 {
			targetW = min(sp.Width, innerW)
		}
		sumH += measureHeightForWidth(c, targetW, theme)
		visible++
	}
	if visible > 1 && b.Spacing > 0 {
		sumH += float32(b.Spacing * float32(visible-1))
	}
	return float32(applySizeConstraints(width, sumH+padY, b.spec()).Height)
}

func (b *HBox) measure(theme *Theme) core.Size {
	padX := float32(b.Padding.Left + b.Padding.Right)
	padY := float32(b.Padding.Top + b.Padding.Bottom)
	var sumW, maxH float32
	visible := 0
	for _, c := range b.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		cs := c.measure(theme)
		cw, ch := float32(cs.Width), float32(cs.Height)
		if b.Height > 0 && c.spec().Width <= 0 {
			if wh, ok := c.(widthForHeightWidget); ok {
				targetH := max(0, b.Height-padY)
				if a := effectiveAlign(c.spec().Align, b.Align); a != AlignStretch {
					targetH = min(ch, targetH)
				} else if c.spec().Height > 0 {
					targetH = min(c.spec().Height, targetH)
				}
				cw = wh.widthForHeight(targetH, theme)
			}
		}
		sumW += cw
		if ch > maxH {
			maxH = ch
		}
		visible++
	}
	if visible > 1 && b.Spacing > 0 {
		sumW += float32(b.Spacing * float32(visible-1))
	}
	return applySizeConstraints(sumW+padX, maxH+padY, b.spec())
}

func (b *HBox) widthForHeight(height float32, theme *Theme) float32 {
	if b.Width > 0 {
		return float32(applySizeConstraints(b.Width, height, b.spec()).Width)
	}
	padX := float32(b.Padding.Left + b.Padding.Right)
	padY := float32(b.Padding.Top + b.Padding.Bottom)
	innerH := max(0, height-padY)
	var sumW float32
	visible := 0
	for _, c := range b.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		sp := c.spec()
		targetH := innerH
		if a := effectiveAlign(sp.Align, b.Align); a != AlignStretch {
			targetH = min(float32(c.measure(theme).Height), innerH)
		} else if sp.Height > 0 {
			targetH = min(sp.Height, innerH)
		}
		sumW += measureWidthForHeight(c, targetH, theme)
		visible++
	}
	if visible > 1 && b.Spacing > 0 {
		sumW += float32(b.Spacing * float32(visible-1))
	}
	return float32(applySizeConstraints(sumW+padX, height, b.spec()).Width)
}

// textSpacing returns the label's letter spacing, scaled by the theme's TextScale as its font size is, and its line height scale.
func (l *Label) textSpacing(theme *Theme) textSpacing {
	sp := textSpacing{letter: l.LetterSpacing, lineHeight: l.LineHeightScale}
	if theme != nil && theme.TextScale > 0 {
		sp.letter *= theme.TextScale
	}
	return sp
}

func (l *Label) measure(theme *Theme) core.Size {
	return l.measureForWidth(l.Width, theme)
}

func (l *Label) measureForWidth(maxW float32, theme *Theme) core.Size {
	font := resolveFont(l.Font, theme.styleFont(StyleTypeLabel, l.Variation), theme.TextScale)
	padX := float32(l.Padding.Left + l.Padding.Right)
	padY := float32(l.Padding.Top + l.Padding.Bottom)
	availOuterW := l.Width
	if availOuterW <= 0 {
		availOuterW = maxW
	}
	innerW := max(0, availOuterW-padX)
	innerH := l.MaxHeight
	if l.FitToBox && l.Height > 0 {
		boxH := max(0, l.Height-padY)
		if boxH > 0 && (innerH <= 0 || boxH < innerH) {
			innerH = boxH
		}
	}
	m := measureTextBoxFit(l.Text, font, innerW, innerH, l.Wrap, l.Overrun, l.MaxLines, l.FitToBox, l.MinScale, l.textSpacing(theme), theme)
	return applySizeConstraints(m.width+padX, m.height+padY, l.spec())
}

func (b *Button) measure(theme *Theme) core.Size {
	return b.measureForWidth(b.Width, theme)
}

func (b *Button) measureForWidth(maxW float32, theme *Theme) core.Size {
	font := resolveFont(b.Font, theme.styleFont(StyleTypeButton, b.Variation), theme.TextScale)
	var padX, padY float32
	hasCustomPad := b.Padding != (core.Edges{})
	if hasCustomPad {
		padX = float32(b.Padding.Left + b.Padding.Right)
		padY = float32(b.Padding.Top + b.Padding.Bottom)
	} else {
		pad := max(theme.Padding, 4)
		padX = 2 * pad
		padY = pad
	}
	availOuterW := b.Width
	if availOuterW <= 0 {
		availOuterW = maxW
	}
	innerW := max(0, availOuterW-padX)
	innerH := b.MaxHeight
	if b.FitToBox && b.Height > 0 {
		boxH := max(0, b.Height-padY)
		if boxH > 0 && (innerH <= 0 || boxH < innerH) {
			innerH = boxH
		}
	}
	m := measureTextBoxFit(b.Text, font, innerW, innerH, b.Wrap, b.Overrun, b.MaxLines, b.FitToBox, b.MinScale, textSpacing{}, theme)
	if hasCustomPad {
		prefW := m.width + padX
		prefH := max(m.height+padY, 24)
		return applySizeConstraints(prefW, prefH, b.spec())
	}
	prefW := m.width + padX
	prefH := max(m.height+padY, 32)
	return applySizeConstraints(prefW, prefH, b.spec())
}

func (t *Toggle) measure(theme *Theme) core.Size {
	font := resolveFont(t.Font, theme.styleFont(StyleTypeToggle, t.Variation), theme.TextScale)
	tw, th := measureText(t.Label, font, theme)
	boxSize := max(float32(font.Size)*1.15, 18)
	indicatorW := boxSize
	if t.Style == ToggleSwitch {
		indicatorW = boxSize * 1.8
	}
	pad := max(theme.Padding*0.5, 4)
	prefW := indicatorW + 2*pad
	if t.Label != "" {
		prefW += max(theme.Padding*0.75, 8) + tw
	}
	prefH := max(max(boxSize, th)+pad*2, 28)
	return applySizeConstraints(prefW, prefH, t.spec())
}

func (s *Slider) measure(theme *Theme) core.Size {
	font := resolveFont(s.Font, theme.styleFont(StyleTypeSlider, s.Variation), theme.TextScale)
	prefW := float32(160)
	if s.ValueText != nil {
		minV, maxV := s.boundsRange()
		minText, maxText := s.ValueText(minV), s.ValueText(maxV)
		minW, _ := measureText(minText, font, theme)
		maxW, _ := measureText(maxText, font, theme)
		prefW += max(minW, maxW) + max(theme.Padding*0.75, 8)
	}
	if s.Label != "" {
		lw, _ := measureText(s.Label, font, theme)
		prefW += lw + max(theme.Padding*0.75, 8)
	}
	prefH := max(float32(font.Size)+theme.Padding, 28)
	return applySizeConstraints(prefW, prefH, s.spec())
}

func (p *ProgressBar) measure(theme *Theme) core.Size {
	font := resolveFont(p.Font, theme.styleFont(StyleTypeProgressBar, p.Variation), theme.TextScale)
	prefH := float32(16)
	if p.Label != "" {
		_, th := measureText(p.Label, font, theme)
		prefH = max(th+6, 22)
	}
	return applySizeConstraints(160, prefH, p.spec())
}

func (p *ImageProgress) measure(_ *Theme) core.Size {
	prefW, prefH := float32(64), float32(16)
	for _, ns := range []*NineSlice{p.Under, p.Progress, p.Over} {
		if ns == nil {
			continue
		}
		w, h := ns.prefSize()
		prefW = max(prefW, w)
		prefH = max(prefH, h)
	}
	return applySizeConstraints(prefW, prefH, p.spec())
}

func (s *Spacer) measure(_ *Theme) core.Size {
	return applySizeConstraints(0, 0, s.spec())
}

func (l *List) measure(theme *Theme) core.Size {
	font := resolveFont(l.Font, theme.styleFont(StyleTypeList, l.Variation), theme.TextScale)
	pad := max(theme.Padding*0.5, 4)
	itemH := l.effectiveItemHeight(theme)
	spacing := max(0, l.Spacing)
	maxW := float32(140)
	for _, item := range l.Items {
		tw, _ := measureText(item, font, theme)
		if tw+2*pad > maxW {
			maxW = tw + 2*pad
		}
	}
	prefH := itemH + 2*pad
	if len(l.Items) > 0 {
		prefH = float32(float32(len(l.Items))*itemH) + float32(float32(len(l.Items)-1)*spacing) + float32(2*pad)
	}
	return applySizeConstraints(maxW, prefH, l.spec())
}

// --- Layout implementations ---

func (p *Panel) layout(bounds core.Bounds, theme *Theme) {
	theme = scopeTheme(p.Theme, theme)
	p.bounds = bounds
	if theme != nil {
		p.themeCornerRadius = theme.CornerRadius
	} else {
		p.themeCornerRadius = 0
	}
	if p.Child == nil {
		return
	}
	sp := p.Child.spec()
	if sp.Hidden {
		zeroTreeBounds(p.Child)
		return
	}
	innerX := float32(bounds.Origin.X) + float32(p.Padding.Left)
	innerY := float32(bounds.Origin.Y) + float32(p.Padding.Top)
	innerW := max(0, float32(bounds.Size.Width)-float32(p.Padding.Left+p.Padding.Right))
	innerH := max(0, float32(bounds.Size.Height)-float32(p.Padding.Top+p.Padding.Bottom))

	align := effectiveAlign(sp.Align, p.Align)
	pref := measureWidgetForWidth(p.Child, innerW, theme)

	var cw, ch, cx, cy float32
	if align == AlignStretch {
		if sp.Width > 0 {
			cw = min(sp.Width, innerW)
		} else {
			cw = innerW
		}
		if sp.Height > 0 {
			ch = min(sp.Height, innerH)
		} else {
			ch = innerH
		}
		cx, cy = innerX, innerY
	} else {
		cw = min(float32(pref.Width), innerW)
		ch = min(float32(pref.Height), innerH)
		if sp.Flex > 0 {
			cw, ch = innerW, innerH
		}
		switch align {
		case AlignCenter:
			cx = innerX + float32((innerW-cw)/2)
			cy = innerY + float32((innerH-ch)/2)
		case AlignEnd:
			cx = innerX + innerW - cw
			cy = innerY + innerH - ch
		default: // AlignStart
			cx = innerX
			cy = innerY
		}
	}

	p.Child.layout(core.Bounds{
		Origin: core.Point{X: core.Points(cx), Y: core.Points(cy)},
		Size:   core.Size{Width: core.Points(cw), Height: core.Points(ch)},
	}, theme)
}

func (b *VBox) layout(bounds core.Bounds, theme *Theme) {
	b.bounds = bounds
	layoutLinear(true, bounds, b.Padding, b.Spacing, b.Align, b.Justify, b.Children, theme)
}

func (b *HBox) layout(bounds core.Bounds, theme *Theme) {
	b.bounds = bounds
	layoutLinear(false, bounds, b.Padding, b.Spacing, b.Align, b.Justify, b.Children, theme)
}

func layoutLinear(vertical bool, bounds core.Bounds, padding core.Edges, spacing float32, align Align, justify Justify, children []Widget, theme *Theme) {
	innerX := float32(bounds.Origin.X) + float32(padding.Left)
	innerY := float32(bounds.Origin.Y) + float32(padding.Top)
	innerW := max(0, float32(bounds.Size.Width)-float32(padding.Left+padding.Right))
	innerH := max(0, float32(bounds.Size.Height)-float32(padding.Top+padding.Bottom))

	const stackLinearCap = 4
	var visBuf [stackLinearCap]Widget
	var visible []Widget
	if len(children) <= stackLinearCap {
		visible = visBuf[:0]
	} else {
		visible = make([]Widget, 0, len(children))
	}
	for _, c := range children {
		if c == nil {
			continue
		}
		if c.spec().Hidden {
			zeroTreeBounds(c)
			continue
		}
		visible = append(visible, c)
	}
	n := len(visible)
	if n == 0 {
		return
	}

	if spacing < 0 {
		spacing = 0
	}
	totalSpacing := float32(spacing * float32(n-1))

	var innerMain, innerCross, mainStart, crossStart float32
	if vertical {
		innerMain, innerCross = innerH, innerW
		mainStart, crossStart = innerY, innerX
	} else {
		innerMain, innerCross = innerW, innerH
		mainStart, crossStart = innerX, innerY
	}

	var (
		specsBuf     [stackLinearCap]layoutSpec
		prefsBuf     [stackLinearCap]core.Size
		mainSizesBuf [stackLinearCap]float32
		specs        []layoutSpec
		prefs        []core.Size
		mainSizes    []float32
	)
	if n <= stackLinearCap {
		specs = specsBuf[:n]
		prefs = prefsBuf[:n]
		mainSizes = mainSizesBuf[:n]
	} else {
		specs = make([]layoutSpec, n)
		prefs = make([]core.Size, n)
		mainSizes = make([]float32, n)
	}

	var fixedSum, totalFlex float32
	flexCount := 0
	for i, c := range visible {
		sp := c.spec()
		var pr core.Size
		if vertical {
			childMaxW := innerCross
			if sp.Width > 0 && sp.Width < childMaxW {
				childMaxW = sp.Width
			}
			pr = measureWidgetForWidth(c, childMaxW, theme)
		} else {
			pr = c.measure(theme)
		}
		specs[i] = sp
		prefs[i] = pr
		if sp.Flex > 0 {
			totalFlex += sp.Flex
			flexCount++
		} else {
			if vertical {
				if sp.Height <= 0 {
					if hw, ok := c.(heightForWidthWidget); ok {
						targetW := innerCross
						if a := effectiveAlign(sp.Align, align); a != AlignStretch {
							targetW = min(float32(pr.Width), innerCross)
						} else if sp.Width > 0 {
							targetW = min(sp.Width, innerCross)
						}
						mainSizes[i] = hw.heightForWidth(targetW, theme)
						pr.Height = core.Points(mainSizes[i])
						prefs[i] = pr
					} else {
						mainSizes[i] = float32(pr.Height)
					}
				} else {
					mainSizes[i] = float32(pr.Height)
				}
			} else {
				if sp.Width <= 0 {
					if wh, ok := c.(widthForHeightWidget); ok {
						targetH := innerCross
						if a := effectiveAlign(sp.Align, align); a != AlignStretch {
							targetH = min(float32(pr.Height), innerCross)
						} else if sp.Height > 0 {
							targetH = min(sp.Height, innerCross)
						}
						mainSizes[i] = wh.widthForHeight(targetH, theme)
						pr.Width = core.Points(mainSizes[i])
						prefs[i] = pr
					} else {
						mainSizes[i] = float32(pr.Width)
					}
				} else {
					mainSizes[i] = float32(pr.Width)
				}
			}
			fixedSum += mainSizes[i]
		}
	}

	avail := max(0, innerMain-totalSpacing)
	var leftover float32
	if fixedSum > avail && fixedSum > 0 {
		// The fixed children alone overflow: give every flex child its minimum
		// (its measured size when it declares none), then scale the whole row
		// into the available run so nothing is laid out at zero size.
		var flexMinSum float32
		for i := range visible {
			if specs[i].Flex > 0 {
				var minMain float32
				if vertical {
					minMain = specs[i].MinHeight
					if minMain <= 0 {
						minMain = float32(prefs[i].Height)
					}
				} else {
					minMain = specs[i].MinWidth
					if minMain <= 0 {
						minMain = float32(prefs[i].Width)
					}
				}
				mainSizes[i] = minMain
				flexMinSum += minMain
			}
		}
		if total := fixedSum + flexMinSum; total > 0 {
			scale := avail / total
			for i := range visible {
				mainSizes[i] *= scale
			}
		}
	} else {
		rem := avail - fixedSum
		if totalFlex > 0 {
			if flexCount == 1 {
				for i := range visible {
					if specs[i].Flex > 0 {
						mainSizes[i] = max(0, rem)
						break
					}
				}
			} else {
				var flexesBuf, flexMinsBuf [stackLinearCap]float32
				var flexes, flexMins []float32
				if n <= stackLinearCap {
					flexes = flexesBuf[:n]
					flexMins = flexMinsBuf[:n]
				} else {
					flexes = make([]float32, n)
					flexMins = make([]float32, n)
				}
				for i := range visible {
					if specs[i].Flex > 0 {
						flexes[i] = specs[i].Flex
						if vertical {
							flexMins[i] = specs[i].MinHeight
						} else {
							flexMins[i] = specs[i].MinWidth
						}
					}
				}
				distributeFlexInto(mainSizes, rem, flexes, flexMins)
			}
		} else {
			leftover = rem
		}
	}

	cursor := mainStart
	gap := spacing
	if leftover > 0 {
		switch justify {
		case JustifyCenter:
			cursor += float32(leftover / 2)
		case JustifyEnd:
			cursor += leftover
		case JustifySpaceBetween:
			if len(visible) > 1 {
				gap = spacing + leftover/float32(len(visible)-1)
			} else {
				cursor += float32(leftover / 2)
			}
		}
	}

	for i, c := range visible {
		sp := specs[i]
		pr := prefs[i]
		a := effectiveAlign(sp.Align, align)

		var fixedCross, prefCross float32
		if vertical {
			fixedCross, prefCross = sp.Width, float32(pr.Width)
		} else {
			fixedCross, prefCross = sp.Height, float32(pr.Height)
		}

		var crossSize, crossPos float32
		if a == AlignStretch {
			if fixedCross > 0 {
				crossSize = min(fixedCross, innerCross)
			} else {
				crossSize = innerCross
			}
			crossPos = crossStart
		} else {
			crossSize = min(prefCross, innerCross)
			switch a {
			case AlignCenter:
				crossPos = crossStart + float32((innerCross-crossSize)/2)
			case AlignEnd:
				crossPos = crossStart + innerCross - crossSize
			default: // AlignStart
				crossPos = crossStart
			}
		}

		var cb core.Bounds
		if vertical {
			cb = core.Bounds{
				Origin: core.Point{X: core.Points(crossPos), Y: core.Points(cursor)},
				Size:   core.Size{Width: core.Points(crossSize), Height: core.Points(mainSizes[i])},
			}
		} else {
			cb = core.Bounds{
				Origin: core.Point{X: core.Points(cursor), Y: core.Points(crossPos)},
				Size:   core.Size{Width: core.Points(mainSizes[i]), Height: core.Points(crossSize)},
			}
		}
		c.layout(cb, theme)
		cursor += mainSizes[i] + gap
	}
}

func distributeFlex(avail float32, flexes, mins []float32) []float32 {
	sizes := make([]float32, len(flexes))
	distributeFlexInto(sizes, avail, flexes, mins)
	return sizes
}

func distributeFlexInto(sizes []float32, avail float32, flexes, mins []float32) {
	if avail <= 0 {
		for i, f := range flexes {
			if f > 0 {
				sizes[i] = 0
			}
		}
		return
	}
	const stackCap = 8
	var lockedBuf [stackCap]bool
	var locked []bool
	if len(flexes) <= stackCap {
		locked = lockedBuf[:len(flexes)]
	} else {
		locked = make([]bool, len(flexes))
	}
	rem := avail
	for {
		var sumFlex float32
		for i, f := range flexes {
			if f > 0 && !locked[i] {
				sumFlex += f
			}
		}
		if sumFlex <= 0 {
			break
		}
		clampedAny := false
		for i, f := range flexes {
			if f <= 0 || locked[i] {
				continue
			}
			share := rem * (f / sumFlex)
			if mins[i] > 0 && share < mins[i] {
				sizes[i] = min(mins[i], rem)
				rem -= sizes[i]
				if rem < 0 {
					rem = 0
				}
				locked[i] = true
				clampedAny = true
			}
		}
		if !clampedAny {
			for i, f := range flexes {
				if f > 0 && !locked[i] {
					sizes[i] = rem * (f / sumFlex)
				}
			}
			break
		}
	}
}

func (l *Label) layout(bounds core.Bounds, _ *Theme)       { l.bounds = bounds }
func (b *Button) layout(bounds core.Bounds, _ *Theme)      { b.bounds = bounds }
func (t *Toggle) layout(bounds core.Bounds, _ *Theme)      { t.bounds = bounds }
func (p *ProgressBar) layout(bounds core.Bounds, _ *Theme) { p.bounds = bounds }
func (s *Spacer) layout(bounds core.Bounds, _ *Theme)      { s.bounds = bounds }
func (p *ImageProgress) layout(bounds core.Bounds, _ *Theme) {
	p.bounds = bounds
}

func (s *Slider) layout(bounds core.Bounds, theme *Theme) {
	s.bounds = bounds
	x := float32(bounds.Origin.X)
	y := float32(bounds.Origin.Y)
	w := float32(bounds.Size.Width)
	h := float32(bounds.Size.Height)

	knobR := clampf(h*0.36, 6, 12)
	borderPad := max(theme.BorderWidth, 0)
	pad := max(knobR, 6) + borderPad
	tx := x + pad
	end := x + w - knobR - borderPad
	tw := max(0, end-tx)

	if s.Label != "" {
		font := resolveFont(s.Font, theme.styleFont(StyleTypeSlider, s.Variation), theme.TextScale)
		lw, _ := measureText(s.Label, font, theme)
		gap := max(theme.Padding*0.75, 8)
		labelReserve := min(lw+gap, w*0.45)
		tx = x + labelReserve + float32(pad*0.5)
		end = x + w - knobR - borderPad
		if s.ValueText != nil {
			minV, maxV := s.boundsRange()
			minText, maxText := s.ValueText(minV), s.ValueText(maxV)
			minW, _ := measureText(minText, font, theme)
			maxW, _ := measureText(maxText, font, theme)
			valueReserve := max(minW, maxW) + gap
			end = max(x, end-valueReserve)
		}
		tw = max(0, end-tx)
	} else if s.ValueText != nil {
		font := resolveFont(s.Font, theme.styleFont(StyleTypeSlider, s.Variation), theme.TextScale)
		minV, maxV := s.boundsRange()
		minText, maxText := s.ValueText(minV), s.ValueText(maxV)
		minW, _ := measureText(minText, font, theme)
		maxW, _ := measureText(maxText, font, theme)
		valueReserve := max(minW, maxW) + max(theme.Padding*0.75, 8)
		end = max(x, end-valueReserve)
		tw = max(0, end-tx)
	}

	s.trackRect = core.Bounds{
		Origin: core.Point{X: core.Points(tx), Y: core.Points(y)},
		Size:   core.Size{Width: core.Points(tw), Height: core.Points(h)},
	}
}

func (l *List) layout(bounds core.Bounds, theme *Theme) {
	l.bounds = bounds
	if len(l.Items) == 0 {
		l.itemRects = l.itemRects[:0]
		return
	}
	pad := min(max(theme.Padding*0.25, 2), min(float32(bounds.Size.Width), float32(bounds.Size.Height))*0.2)
	innerX := float32(bounds.Origin.X) + pad
	innerY := float32(bounds.Origin.Y) + pad
	innerW := max(0, float32(bounds.Size.Width)-2*pad)
	innerH := max(0, float32(bounds.Size.Height)-2*pad)
	spacing := max(0, l.Spacing)
	totalSpacing := float32(spacing * float32(len(l.Items)-1))
	itemH := l.effectiveItemHeight(theme)
	if avail := max(0, innerH-totalSpacing); float32(len(l.Items))*itemH > avail && len(l.Items) > 0 {
		itemH = avail / float32(len(l.Items))
	}

	if cap(l.itemRects) < len(l.Items) {
		l.itemRects = make([]core.Bounds, len(l.Items))
	} else {
		l.itemRects = l.itemRects[:len(l.Items)]
	}
	cy := innerY
	for i := range l.Items {
		l.itemRects[i] = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(cy)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(itemH)},
		}
		cy += itemH + spacing
	}
}

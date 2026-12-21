package gamewidget

import "github.com/nsgo-dev/nsgo/core"

// GridRects returns deterministic cell rectangles for count children in a fixed-column grid. Columns below one become one, negative spacing becomes zero, and a cell never gets a negative size when the spacing does not fit.
func GridRects(count, columns int, bounds core.Bounds, spacing float32) []core.Bounds {
	if count <= 0 {
		return nil
	}
	if columns <= 0 {
		columns = 1
	}
	spacing = nonNegFinite32(spacing)
	bx, by, bw, bh := sanitizeBounds(bounds)
	cellW := max(0, (bw-float32(spacing*float32(columns-1)))/float32(columns))
	rows := (count + columns - 1) / columns
	cellH := max(0, (bh-float32(spacing*float32(rows-1)))/float32(rows))
	out := make([]core.Bounds, count)
	for i := range count {
		col, row := i%columns, i/columns
		out[i] = core.Bounds{
			Origin: core.Point{
				X: core.Points(bx + float32(float32(col)*(cellW+spacing))),
				Y: core.Points(by + float32(float32(row)*(cellH+spacing))),
			},
			Size: core.Size{Width: core.Points(cellW), Height: core.Points(cellH)},
		}
	}
	return out
}

// Grid arranges visible Children into a fixed-column, row-major grid.
// When no visible child sets Flex > 0, all cells share equal widths and heights (matching GridRects);
// when any visible child sets Flex > 0, columns and rows with Flex distribute remaining space proportionally.
type Grid struct {
	Children  []Widget
	Columns   int
	Spacing   float32
	HSpacing  float32
	VSpacing  float32
	Padding   core.Edges
	Width     float32
	Height    float32
	MinWidth  float32
	MinHeight float32
	Flex      float32
	Align     Align
	Hidden    bool
	// ClipContents clips child drawing and pointer hit-testing to the grid's bounds.
	ClipContents bool
	Background   core.Color
	Border       core.Color
	CornerRadius float32
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation      string
	Transform      Transform
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this grid.
	Backdrop      *BackdropEffect
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds            core.Bounds
	themeCornerRadius float32
}

func (g *Grid) childClipBounds() (core.Bounds, float32, bool) {
	if !g.ClipContents {
		return core.Bounds{}, 0, false
	}
	if g.bounds.Size.Width <= 0 || g.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	var r float32
	if g.CornerRadius > 0 {
		r = g.CornerRadius
	} else if g.CornerRadius == 0 && (g.Background != 0 || g.Border != 0 || g.Backdrop.Active()) {
		r = max(0, g.themeCornerRadius)
	}
	return g.bounds, r, true
}

// Bounds returns the grid's laid-out rectangle.
func (g *Grid) Bounds() core.Bounds               { return g.bounds }
func (g *Grid) widgetTransform() *Transform       { return &g.Transform }
func (g *Grid) widgetBackdrop() *BackdropEffect   { return g.Backdrop }
func (g *Grid) contextMenuFunc() func(core.Point) { return g.OnContextMenu }

// ChildWidgets returns the grid's direct children.
func (g *Grid) ChildWidgets() []Widget { return g.Children }

func (g *Grid) spec() layoutSpec {
	return layoutSpec{
		Width:     g.Width,
		Height:    g.Height,
		MinWidth:  g.MinWidth,
		MinHeight: g.MinHeight,
		Flex:      g.Flex,
		Align:     g.Align,
		Hidden:    g.Hidden,
	}
}

func (g *Grid) focusable() bool         { return false }
func (g *Grid) childWidgets() []Widget  { return g.Children }
func (g *Grid) setBounds(r core.Bounds) { g.bounds = r }

func (g *Grid) effectiveHSpacing() float32 {
	if isPositiveFinite32(g.HSpacing) {
		return g.HSpacing
	}
	return nonNegFinite32(g.Spacing)
}

func (g *Grid) effectiveVSpacing() float32 {
	if isPositiveFinite32(g.VSpacing) {
		return g.VSpacing
	}
	return nonNegFinite32(g.Spacing)
}

func (g *Grid) measure(theme *Theme) core.Size {
	padX := nonNegFinite32(float32(g.Padding.Left)) + nonNegFinite32(float32(g.Padding.Right))
	padY := nonNegFinite32(float32(g.Padding.Top)) + nonNegFinite32(float32(g.Padding.Bottom))
	cols := max(1, g.Columns)
	hGap := g.effectiveHSpacing()
	vGap := g.effectiveVSpacing()

	visibleCount := 0
	anyFlex := false
	for _, c := range g.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		visibleCount++
		if c.spec().Flex > 0 {
			anyFlex = true
		}
	}
	if visibleCount == 0 {
		return applySizeConstraints(padX, padY, g.spec())
	}

	rows := (visibleCount + cols - 1) / cols
	if !anyFlex {
		var maxW, maxH float32
		for _, c := range g.Children {
			if c == nil || c.spec().Hidden {
				continue
			}
			cs := c.measure(theme)
			cw := nonNegFinite32(float32(cs.Width))
			ch := nonNegFinite32(float32(cs.Height))
			if cw > maxW {
				maxW = cw
			}
			if ch > maxH {
				maxH = ch
			}
		}
		prefW := float32(float32(cols)*maxW) + float32(float32(cols-1)*hGap) + padX
		prefH := float32(float32(rows)*maxH) + float32(float32(rows-1)*vGap) + padY
		return applySizeConstraints(prefW, prefH, g.spec())
	}

	colW := make([]float32, cols)
	rowH := make([]float32, rows)
	idx := 0
	for _, c := range g.Children {
		if c == nil || c.spec().Hidden {
			continue
		}
		cs := c.measure(theme)
		col, row := idx%cols, idx/cols
		colW[col] = max(colW[col], nonNegFinite32(float32(cs.Width)))
		rowH[row] = max(rowH[row], nonNegFinite32(float32(cs.Height)))
		idx++
	}
	var sumW, sumH float32
	for _, w := range colW {
		sumW += w
	}
	for _, h := range rowH {
		sumH += h
	}
	prefW := sumW + float32(float32(cols-1)*hGap) + padX
	prefH := sumH + float32(float32(rows-1)*vGap) + padY
	return applySizeConstraints(prefW, prefH, g.spec())
}

func resolveGridTracks(count int, avail, spacing float32, prefs, flexes, mins []float32) []float32 {
	out := make([]float32, count)
	if count <= 0 {
		return out
	}
	net := max(0, avail-float32(spacing*float32(count-1)))
	var fixedSum, totalFlex float32
	for i := range count {
		if flexes[i] > 0 {
			totalFlex += flexes[i]
		} else {
			out[i] = prefs[i]
			fixedSum += prefs[i]
		}
	}
	if totalFlex <= 0 {
		cell := net / float32(count)
		for i := range count {
			out[i] = cell
		}
		return out
	}
	if fixedSum > net && fixedSum > 0 {
		var flexMinSum float32
		effMins := make([]float32, count)
		for i := range count {
			if flexes[i] > 0 {
				m := mins[i]
				if m <= 0 {
					m = prefs[i]
				}
				effMins[i] = m
				flexMinSum += m
			}
		}
		if total := fixedSum + flexMinSum; total > 0 {
			scale := net / total
			for i := range count {
				if flexes[i] > 0 {
					out[i] = effMins[i] * scale
				} else {
					out[i] = prefs[i] * scale
				}
			}
		}
		return out
	}
	rem := net - fixedSum
	flexSizes := distributeFlex(rem, flexes, mins)
	for i := range count {
		if flexes[i] > 0 {
			out[i] = flexSizes[i]
		}
	}
	return out
}

func (g *Grid) layout(bounds core.Bounds, theme *Theme) {
	g.bounds = bounds
	if theme != nil {
		g.themeCornerRadius = theme.CornerRadius
	} else {
		g.themeCornerRadius = 0
	}
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL := nonNegFinite32(float32(g.Padding.Left))
	padR := nonNegFinite32(float32(g.Padding.Right))
	padT := nonNegFinite32(float32(g.Padding.Top))
	padB := nonNegFinite32(float32(g.Padding.Bottom))
	innerX := bx + padL
	innerY := by + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)

	visible := make([]Widget, 0, len(g.Children))
	anyFlex := false
	for _, c := range g.Children {
		if c == nil {
			continue
		}
		if c.spec().Hidden {
			zeroTreeBounds(c)
			continue
		}
		if isPositiveFinite32(c.spec().Flex) {
			anyFlex = true
		}
		visible = append(visible, c)
	}
	if len(visible) == 0 {
		return
	}

	cols := max(1, g.Columns)
	rows := (len(visible) + cols - 1) / cols
	hGap := g.effectiveHSpacing()
	vGap := g.effectiveVSpacing()

	var colWidths, rowHeights []float32
	var specs []layoutSpec
	var prefs []core.Size

	if !anyFlex {
		cellW := max(0, (innerW-float32(hGap*float32(cols-1)))/float32(cols))
		cellH := max(0, (innerH-float32(vGap*float32(rows-1)))/float32(rows))
		colWidths = make([]float32, cols)
		rowHeights = make([]float32, rows)
		for i := range cols {
			colWidths[i] = cellW
		}
		for i := range rows {
			rowHeights[i] = cellH
		}
		if g.Align != AlignDefault && g.Align != AlignStretch {
			specs = make([]layoutSpec, len(visible))
			prefs = make([]core.Size, len(visible))
			for i, c := range visible {
				specs[i] = c.spec()
				prefs[i] = c.measure(theme)
			}
		} else {
			for _, c := range visible {
				if c.spec().Align != AlignDefault && c.spec().Align != AlignStretch {
					specs = make([]layoutSpec, len(visible))
					prefs = make([]core.Size, len(visible))
					for i, ch := range visible {
						specs[i] = ch.spec()
						prefs[i] = ch.measure(theme)
					}
					break
				}
			}
		}
	} else {
		specs = make([]layoutSpec, len(visible))
		prefs = make([]core.Size, len(visible))
		colPrefs := make([]float32, cols)
		colFlex := make([]float32, cols)
		colMins := make([]float32, cols)
		rowPrefs := make([]float32, rows)
		rowFlex := make([]float32, rows)
		rowMins := make([]float32, rows)

		for i, c := range visible {
			sp := c.spec()
			pr := c.measure(theme)
			specs[i] = sp
			prefs[i] = pr
			col, row := i%cols, i/cols
			colPrefs[col] = max(colPrefs[col], nonNegFinite32(float32(pr.Width)))
			rowPrefs[row] = max(rowPrefs[row], nonNegFinite32(float32(pr.Height)))
			if isPositiveFinite32(sp.Flex) {
				colFlex[col] = max(colFlex[col], sp.Flex)
				colMins[col] = max(colMins[col], nonNegFinite32(sp.MinWidth))
				rowFlex[row] = max(rowFlex[row], sp.Flex)
				rowMins[row] = max(rowMins[row], nonNegFinite32(sp.MinHeight))
			}
		}
		colWidths = resolveGridTracks(cols, innerW, hGap, colPrefs, colFlex, colMins)
		rowHeights = resolveGridTracks(rows, innerH, vGap, rowPrefs, rowFlex, rowMins)
	}

	colX := make([]float32, cols)
	cx := innerX
	for c := range cols {
		colX[c] = cx
		cx += colWidths[c] + hGap
	}
	rowY := make([]float32, rows)
	ry := innerY
	for r := range rows {
		rowY[r] = ry
		ry += rowHeights[r] + vGap
	}

	for i, c := range visible {
		col, row := i%cols, i/cols
		cellX, cellY := colX[col], rowY[row]
		cellW, cellH := colWidths[col], rowHeights[row]
		cb := core.Bounds{
			Origin: core.Point{X: core.Points(cellX), Y: core.Points(cellY)},
			Size:   core.Size{Width: core.Points(cellW), Height: core.Points(cellH)},
		}
		if specs != nil {
			sp := specs[i]
			pr := prefs[i]
			a := effectiveAlign(sp.Align, g.Align)
			if a != AlignStretch && sp.Flex <= 0 {
				cw := min(float32(pr.Width), cellW)
				ch := min(float32(pr.Height), cellH)
				var ox, oy float32
				switch a {
				case AlignCenter:
					ox = cellX + float32((cellW-cw)/2)
					oy = cellY + float32((cellH-ch)/2)
				case AlignEnd:
					ox = cellX + cellW - cw
					oy = cellY + cellH - ch
				default:
					ox = cellX
					oy = cellY
				}
				cb = core.Bounds{
					Origin: core.Point{X: core.Points(ox), Y: core.Points(oy)},
					Size:   core.Size{Width: core.Points(cw), Height: core.Points(ch)},
				}
			}
		}
		c.layout(cb, theme)
	}
}

func (g *Grid) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := g.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, g.DrawBackground, g.FrameDrawer, g.NineSlice, nil, nil) {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(g.CornerRadius, baseRadius)
	if g.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), g.Backdrop, 1)
	}
	if g.Background == 0 && g.Border == 0 {
		if !g.Backdrop.Active() && g.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, g.Variation, state).box; box != nil {
				box.drawWithState(d, b, state, theme)
			}
		}
		return
	}
	if (g.Background == 0 || g.Background == core.Transparent) && (g.Border == 0 || g.Border == core.Transparent) {
		return
	}
	shape := rectPath(float32(b.Origin.X), float32(b.Origin.Y), w, h, radius)
	if g.Background != 0 && g.Background != core.Transparent {
		d.SetFillColor(g.Background).FillPath(shape, core.NonZero)
	}
	if g.Border != 0 && g.Border != core.Transparent && theme != nil && theme.BorderWidth > 0 {
		d.SetStrokeColor(g.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

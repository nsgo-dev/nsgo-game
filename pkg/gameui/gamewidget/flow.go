package gamewidget

import "github.com/nsgo-dev/nsgo/core"

// String returns the screen-file name of j ("start", "center", "end", or "space_between").
func (j Justify) String() string {
	switch j {
	case JustifyCenter:
		return "center"
	case JustifyEnd:
		return "end"
	case JustifySpaceBetween:
		return "space_between"
	default:
		return "start"
	}
}

// ParseJustify maps a screen-file justify name ("start", "center", "end", or "space_between") to Justify.
func ParseJustify(s string) (Justify, bool) {
	switch s {
	case "start":
		return JustifyStart, true
	case "center":
		return JustifyCenter, true
	case "end":
		return JustifyEnd, true
	case "space_between":
		return JustifySpaceBetween, true
	default:
		return JustifyStart, false
	}
}

// Flow arranges visible Children sequentially along Direction (Horizontal wraps into rows;
// Vertical wraps into columns), breaking onto a new line whenever the next child would exceed
// the available main-axis space.
type Flow struct {
	Children    []Widget
	Direction   ScrollDirection
	Spacing     float32
	LineSpacing float32
	Justify     Justify
	Align       Align
	Padding     core.Edges
	Width       float32
	Height      float32
	MinWidth    float32
	MinHeight   float32
	Flex        float32
	Hidden      bool
	// ClipContents clips child drawing and pointer hit-testing to the flow container's bounds.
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
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this flow container.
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

func (f *Flow) childClipBounds() (core.Bounds, float32, bool) {
	if !f.ClipContents {
		return core.Bounds{}, 0, false
	}
	if f.bounds.Size.Width <= 0 || f.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	var r float32
	if f.CornerRadius > 0 {
		r = f.CornerRadius
	} else if f.CornerRadius == 0 && (f.Background != 0 || f.Border != 0 || f.Backdrop.Active()) {
		r = max(0, f.themeCornerRadius)
	}
	return f.bounds, r, true
}

// Bounds returns the flow container's laid-out rectangle.
func (f *Flow) Bounds() core.Bounds               { return f.bounds }
func (f *Flow) widgetTransform() *Transform       { return &f.Transform }
func (f *Flow) widgetBackdrop() *BackdropEffect   { return f.Backdrop }
func (f *Flow) contextMenuFunc() func(core.Point) { return f.OnContextMenu }

// ChildWidgets returns the flow container's direct children.
func (f *Flow) ChildWidgets() []Widget { return f.Children }

func (f *Flow) spec() layoutSpec {
	return layoutSpec{
		Width:     f.Width,
		Height:    f.Height,
		MinWidth:  f.MinWidth,
		MinHeight: f.MinHeight,
		Flex:      f.Flex,
		Align:     f.Align,
		Hidden:    f.Hidden,
	}
}

func (f *Flow) focusable() bool         { return false }
func (f *Flow) childWidgets() []Widget  { return f.Children }
func (f *Flow) setBounds(r core.Bounds) { f.bounds = r }

type flowItem struct {
	widget    Widget
	spec      layoutSpec
	pref      core.Size
	mainSize  float32
	crossSize float32
}

type flowLine struct {
	start    int
	end      int
	usedMain float32
	maxCross float32
}

func (f *Flow) computeLines(availMain float32, wrap bool, theme *Theme, zeroHidden bool) ([]flowItem, []flowLine, float32) {
	mainGap := nonNegFinite32(f.Spacing)
	lineGap := nonNegFinite32(f.LineSpacing)
	availMain = nonNegFinite32(availMain)
	horizontal := f.Direction == Horizontal

	items := make([]flowItem, 0, len(f.Children))
	for _, c := range f.Children {
		if c == nil {
			continue
		}
		sp := c.spec()
		if sp.Hidden {
			if zeroHidden {
				zeroTreeBounds(c)
			}
			continue
		}
		pr := c.measure(theme)
		pw := nonNegFinite32(float32(pr.Width))
		ph := nonNegFinite32(float32(pr.Height))
		var m, cr float32
		if horizontal {
			m, cr = pw, ph
		} else {
			m, cr = ph, pw
		}
		items = append(items, flowItem{
			widget:    c,
			spec:      sp,
			pref:      pr,
			mainSize:  m,
			crossSize: cr,
		})
	}
	if len(items) == 0 {
		return nil, nil, 0
	}

	var lines []flowLine
	curStart := 0
	curMain := items[0].mainSize
	curCross := items[0].crossSize
	for i := 1; i < len(items); i++ {
		it := items[i]
		nextMain := curMain + mainGap + it.mainSize
		if wrap && nextMain > availMain+0.01 {
			lines = append(lines, flowLine{
				start:    curStart,
				end:      i,
				usedMain: curMain,
				maxCross: curCross,
			})
			curStart = i
			curMain = it.mainSize
			curCross = it.crossSize
			continue
		}
		curMain = nextMain
		if it.crossSize > curCross {
			curCross = it.crossSize
		}
	}
	lines = append(lines, flowLine{
		start:    curStart,
		end:      len(items),
		usedMain: curMain,
		maxCross: curCross,
	})

	var totalCross float32
	for i, ln := range lines {
		totalCross += ln.maxCross
		if i > 0 {
			totalCross += lineGap
		}
	}
	return items, lines, totalCross
}

func (f *Flow) measure(theme *Theme) core.Size {
	padX := nonNegFinite32(float32(f.Padding.Left)) + nonNegFinite32(float32(f.Padding.Right))
	padY := nonNegFinite32(float32(f.Padding.Top)) + nonNegFinite32(float32(f.Padding.Bottom))

	if f.Direction == Horizontal {
		if isPositiveFinite32(f.Width) {
			innerW := max(0, f.Width-padX)
			_, _, totalH := f.computeLines(innerW, true, theme, false)
			return applySizeConstraints(f.Width, totalH+padY, f.spec())
		}
		items, lines, totalH := f.computeLines(0, false, theme, false)
		var totalW float32
		if len(lines) > 0 && len(items) > 0 {
			totalW = lines[0].usedMain
		}
		return applySizeConstraints(totalW+padX, totalH+padY, f.spec())
	}

	if isPositiveFinite32(f.Height) {
		innerH := max(0, f.Height-padY)
		_, _, totalW := f.computeLines(innerH, true, theme, false)
		return applySizeConstraints(totalW+padX, f.Height, f.spec())
	}
	items, lines, totalW := f.computeLines(0, false, theme, false)
	var totalH float32
	if len(lines) > 0 && len(items) > 0 {
		totalH = lines[0].usedMain
	}
	return applySizeConstraints(totalW+padX, totalH+padY, f.spec())
}

func (f *Flow) heightForWidth(width float32, theme *Theme) float32 {
	width = nonNegFinite32(width)
	if isPositiveFinite32(f.Height) {
		return float32(applySizeConstraints(width, f.Height, f.spec()).Height)
	}
	if f.Direction != Horizontal {
		return float32(f.measure(theme).Height)
	}
	padX := nonNegFinite32(float32(f.Padding.Left)) + nonNegFinite32(float32(f.Padding.Right))
	padY := nonNegFinite32(float32(f.Padding.Top)) + nonNegFinite32(float32(f.Padding.Bottom))
	innerW := max(0, width-padX)
	_, _, totalH := f.computeLines(innerW, true, theme, false)
	return float32(applySizeConstraints(width, totalH+padY, f.spec()).Height)
}

func (f *Flow) widthForHeight(height float32, theme *Theme) float32 {
	height = nonNegFinite32(height)
	if isPositiveFinite32(f.Width) {
		return float32(applySizeConstraints(f.Width, height, f.spec()).Width)
	}
	if f.Direction != Vertical {
		return float32(f.measure(theme).Width)
	}
	padX := nonNegFinite32(float32(f.Padding.Left)) + nonNegFinite32(float32(f.Padding.Right))
	padY := nonNegFinite32(float32(f.Padding.Top)) + nonNegFinite32(float32(f.Padding.Bottom))
	innerH := max(0, height-padY)
	_, _, totalW := f.computeLines(innerH, true, theme, false)
	return float32(applySizeConstraints(totalW+padX, height, f.spec()).Width)
}

func (f *Flow) layout(bounds core.Bounds, theme *Theme) {
	f.bounds = bounds
	if theme != nil {
		f.themeCornerRadius = theme.CornerRadius
	} else {
		f.themeCornerRadius = 0
	}
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL := nonNegFinite32(float32(f.Padding.Left))
	padR := nonNegFinite32(float32(f.Padding.Right))
	padT := nonNegFinite32(float32(f.Padding.Top))
	padB := nonNegFinite32(float32(f.Padding.Bottom))
	innerX := bx + padL
	innerY := by + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)

	horizontal := f.Direction == Horizontal
	var mainStart, crossStart, availMain float32
	if horizontal {
		mainStart, crossStart, availMain = innerX, innerY, innerW
	} else {
		mainStart, crossStart, availMain = innerY, innerX, innerH
	}

	items, lines, _ := f.computeLines(availMain, true, theme, true)
	if len(items) == 0 {
		return
	}

	mainGap := nonNegFinite32(f.Spacing)
	lineGap := nonNegFinite32(f.LineSpacing)
	crossCursor := crossStart

	for _, ln := range lines {
		count := ln.end - ln.start
		leftover := max(0, availMain-ln.usedMain)
		cursor := mainStart
		gap := mainGap
		if leftover > 0 {
			switch f.Justify {
			case JustifyCenter:
				cursor += float32(leftover / 2)
			case JustifyEnd:
				cursor += leftover
			case JustifySpaceBetween:
				if count > 1 {
					gap = mainGap + leftover/float32(count-1)
				} else {
					cursor += float32(leftover / 2)
				}
			}
		}

		for i := ln.start; i < ln.end; i++ {
			it := items[i]
			a := effectiveAlign(it.spec.Align, f.Align)

			var fixedCross float32
			if horizontal {
				fixedCross = it.spec.Height
			} else {
				fixedCross = it.spec.Width
			}
			var crossSize, crossPos float32
			if a == AlignStretch {
				if isPositiveFinite32(fixedCross) {
					crossSize = min(fixedCross, ln.maxCross)
				} else {
					crossSize = ln.maxCross
				}
				crossPos = crossCursor
			} else {
				crossSize = min(it.crossSize, ln.maxCross)
				switch a {
				case AlignCenter:
					crossPos = crossCursor + float32((ln.maxCross-crossSize)/2)
				case AlignEnd:
					crossPos = crossCursor + ln.maxCross - crossSize
				default:
					crossPos = crossCursor
				}
			}

			var cb core.Bounds
			if horizontal {
				cb = core.Bounds{
					Origin: core.Point{X: core.Points(cursor), Y: core.Points(crossPos)},
					Size:   core.Size{Width: core.Points(it.mainSize), Height: core.Points(crossSize)},
				}
			} else {
				cb = core.Bounds{
					Origin: core.Point{X: core.Points(crossPos), Y: core.Points(cursor)},
					Size:   core.Size{Width: core.Points(crossSize), Height: core.Points(it.mainSize)},
				}
			}
			it.widget.layout(cb, theme)
			cursor += it.mainSize + gap
		}
		crossCursor += ln.maxCross + lineGap
	}
}

func (f *Flow) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := f.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, f.DrawBackground, f.FrameDrawer, f.NineSlice, nil, nil) {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(f.CornerRadius, baseRadius)
	if f.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), f.Backdrop, 1)
	}
	if f.Background == 0 && f.Border == 0 {
		if !f.Backdrop.Active() && f.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, f.Variation, state).box; box != nil {
				box.drawWithState(d, b, state, theme)
			}
		}
		return
	}
	if (f.Background == 0 || f.Background == core.Transparent) && (f.Border == 0 || f.Border == core.Transparent) {
		return
	}
	shape := rectPath(float32(b.Origin.X), float32(b.Origin.Y), w, h, radius)
	if f.Background != 0 && f.Background != core.Transparent {
		d.SetFillColor(f.Background).FillPath(shape, core.NonZero)
	}
	if f.Border != 0 && f.Border != core.Transparent && theme != nil && theme.BorderWidth > 0 {
		d.SetStrokeColor(f.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

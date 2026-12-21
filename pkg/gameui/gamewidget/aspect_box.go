package gamewidget

import "github.com/nsgo-dev/nsgo/core"

// AspectStretch controls how AspectBox sizes its Child relative to its own inner bounds.
type AspectStretch uint8

const (
	// AspectFit fits the largest rectangle matching Ratio inside the AspectBox bounds (default).
	AspectFit AspectStretch = iota
	// AspectCover scales to cover the entire AspectBox bounds while matching Ratio, clipping any overflow.
	AspectCover
	// AspectWidthControlsHeight uses the available width and derives height as width / Ratio.
	AspectWidthControlsHeight
	// AspectHeightControlsWidth uses the available height and derives width as height * Ratio.
	AspectHeightControlsWidth
)

// String returns the screen-file name of s ("fit", "cover", "width_controls_height", or "height_controls_width").
func (s AspectStretch) String() string {
	switch s {
	case AspectCover:
		return "cover"
	case AspectWidthControlsHeight:
		return "width_controls_height"
	case AspectHeightControlsWidth:
		return "height_controls_width"
	default:
		return "fit"
	}
}

// ParseAspectStretch maps a screen-file stretch mode name to AspectStretch.
func ParseAspectStretch(s string) (AspectStretch, bool) {
	switch s {
	case "fit":
		return AspectFit, true
	case "cover":
		return AspectCover, true
	case "width_controls_height":
		return AspectWidthControlsHeight, true
	case "height_controls_width":
		return AspectHeightControlsWidth, true
	default:
		return AspectFit, false
	}
}

// AspectBox lays out a single Child preserving a fixed width/height Ratio (<= 0 defaults to 1).
type AspectBox struct {
	Child        Widget
	Ratio        float32
	Stretch      AspectStretch
	Align        Align
	Padding      core.Edges
	Width        float32
	Height       float32
	MinWidth     float32
	MinHeight    float32
	Flex         float32
	Hidden       bool
	Background   core.Color
	Border       core.Color
	CornerRadius float32
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation      string
	Transform      Transform
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this aspect box.
	Backdrop      *BackdropEffect
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds      core.Bounds
	innerBounds core.Bounds
	theme       Theme
	hasTheme    bool
}

// Bounds returns the aspect-ratio box's laid-out rectangle.
func (a *AspectBox) Bounds() core.Bounds               { return a.bounds }
func (a *AspectBox) widgetTransform() *Transform       { return &a.Transform }
func (a *AspectBox) widgetBackdrop() *BackdropEffect   { return a.Backdrop }
func (a *AspectBox) contextMenuFunc() func(core.Point) { return a.OnContextMenu }

// ChildWidgets returns the aspect-ratio box's child if non-nil.
func (a *AspectBox) ChildWidgets() []Widget {
	if a.Child == nil {
		return nil
	}
	return []Widget{a.Child}
}

func (a *AspectBox) spec() layoutSpec {
	return layoutSpec{
		Width:     a.Width,
		Height:    a.Height,
		MinWidth:  a.MinWidth,
		MinHeight: a.MinHeight,
		Flex:      a.Flex,
		Align:     a.Align,
		Hidden:    a.Hidden,
	}
}

func (a *AspectBox) focusable() bool         { return false }
func (a *AspectBox) childWidgets() []Widget  { return a.ChildWidgets() }
func (a *AspectBox) setBounds(r core.Bounds) { a.bounds = r }

func (a *AspectBox) effectiveRatio() float32 {
	if isPositiveFinite32(a.Ratio) {
		return a.Ratio
	}
	return 1
}

func (a *AspectBox) childClipBounds() (core.Bounds, float32, bool) {
	if a.Stretch != AspectCover || a.innerBounds.Size.Width <= 0 || a.innerBounds.Size.Height <= 0 {
		return core.Bounds{}, 0, false
	}
	var baseRadius float32
	if a.hasTheme {
		baseRadius = a.theme.CornerRadius
	}
	r := resolveRadius(a.CornerRadius, baseRadius)
	if a.Padding != (core.Edges{}) {
		r = max(0, r-2)
	}
	return a.innerBounds, r, true
}

func (a *AspectBox) measure(theme *Theme) core.Size {
	padX := nonNegFinite32(float32(a.Padding.Left)) + nonNegFinite32(float32(a.Padding.Right))
	padY := nonNegFinite32(float32(a.Padding.Top)) + nonNegFinite32(float32(a.Padding.Bottom))
	ratio := a.effectiveRatio()

	var cw, ch float32
	if a.Child != nil && !a.Child.spec().Hidden {
		cs := a.Child.measure(theme)
		cw, ch = nonNegFinite32(float32(cs.Width)), nonNegFinite32(float32(cs.Height))
	}

	var prefW, prefH float32
	switch {
	case isPositiveFinite32(a.Width) && !isPositiveFinite32(a.Height):
		innerW := max(0, a.Width-padX)
		prefW = a.Width
		prefH = innerW/ratio + padY
	case isPositiveFinite32(a.Height) && !isPositiveFinite32(a.Width):
		innerH := max(0, a.Height-padY)
		prefW = float32(innerH*ratio) + padX
		prefH = a.Height
	default:
		switch a.Stretch {
		case AspectWidthControlsHeight:
			prefW = cw + padX
			prefH = cw/ratio + padY
		case AspectHeightControlsWidth:
			prefW = float32(ch*ratio) + padX
			prefH = ch + padY
		default:
			if cw > 0 && ch > 0 {
				if cw/ch < ratio {
					prefW = float32(ch*ratio) + padX
					prefH = ch + padY
				} else {
					prefW = cw + padX
					prefH = cw/ratio + padY
				}
			} else if cw > 0 {
				prefW = cw + padX
				prefH = cw/ratio + padY
			} else if ch > 0 {
				prefW = float32(ch*ratio) + padX
				prefH = ch + padY
			} else {
				prefW = padX
				prefH = padY
			}
		}
	}
	return applySizeConstraints(prefW, prefH, a.spec())
}

func (a *AspectBox) heightForWidth(width float32, theme *Theme) float32 {
	width = nonNegFinite32(width)
	if isPositiveFinite32(a.Height) {
		return float32(applySizeConstraints(width, a.Height, a.spec()).Height)
	}
	if a.Stretch == AspectHeightControlsWidth {
		return float32(a.measure(theme).Height)
	}
	padX := nonNegFinite32(float32(a.Padding.Left)) + nonNegFinite32(float32(a.Padding.Right))
	padY := nonNegFinite32(float32(a.Padding.Top)) + nonNegFinite32(float32(a.Padding.Bottom))
	innerW := max(0, width-padX)
	return float32(applySizeConstraints(width, innerW/a.effectiveRatio()+padY, a.spec()).Height)
}

func (a *AspectBox) widthForHeight(height float32, theme *Theme) float32 {
	height = nonNegFinite32(height)
	if isPositiveFinite32(a.Width) {
		return float32(applySizeConstraints(a.Width, height, a.spec()).Width)
	}
	if a.Stretch == AspectWidthControlsHeight {
		return float32(a.measure(theme).Width)
	}
	padX := nonNegFinite32(float32(a.Padding.Left)) + nonNegFinite32(float32(a.Padding.Right))
	padY := nonNegFinite32(float32(a.Padding.Top)) + nonNegFinite32(float32(a.Padding.Bottom))
	innerH := max(0, height-padY)
	return float32(applySizeConstraints(float32(innerH*a.effectiveRatio())+padX, height, a.spec()).Width)
}

func (a *AspectBox) layout(bounds core.Bounds, theme *Theme) {
	a.bounds = bounds
	if theme != nil {
		a.theme = *theme
		a.hasTheme = true
	}
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL := nonNegFinite32(float32(a.Padding.Left))
	padR := nonNegFinite32(float32(a.Padding.Right))
	padT := nonNegFinite32(float32(a.Padding.Top))
	padB := nonNegFinite32(float32(a.Padding.Bottom))
	innerX := bx + padL
	innerY := by + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)
	a.innerBounds = core.Bounds{
		Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY)},
		Size:   core.Size{Width: core.Points(innerW), Height: core.Points(innerH)},
	}

	if a.Child == nil {
		return
	}
	sp := a.Child.spec()
	if sp.Hidden {
		zeroTreeBounds(a.Child)
		return
	}

	ratio := a.effectiveRatio()
	var cw, ch float32
	switch a.Stretch {
	case AspectCover:
		if innerW > 0 && innerH > 0 {
			if innerW/innerH < ratio {
				ch = innerH
				cw = ch * ratio
			} else {
				cw = innerW
				ch = cw / ratio
			}
		} else if innerW > 0 {
			cw = innerW
			ch = cw / ratio
		} else if innerH > 0 {
			ch = innerH
			cw = ch * ratio
		}
	case AspectWidthControlsHeight:
		cw = innerW
		ch = cw / ratio
	case AspectHeightControlsWidth:
		ch = innerH
		cw = ch * ratio
	default: // AspectFit
		if innerW > 0 && innerH > 0 {
			if innerW/innerH > ratio {
				ch = innerH
				cw = ch * ratio
			} else {
				cw = innerW
				ch = cw / ratio
			}
		}
	}

	align := a.Align
	if sp.Align != AlignDefault {
		align = sp.Align
	}
	var cx, cy float32
	switch align {
	case AlignStart:
		cx, cy = innerX, innerY
	case AlignEnd:
		cx = innerX + innerW - cw
		cy = innerY + innerH - ch
	default: // AlignDefault, AlignCenter, AlignStretch: center inside AspectBox while preserving Ratio
		cx = innerX + float32((innerW-cw)/2)
		cy = innerY + float32((innerH-ch)/2)
	}

	a.Child.layout(core.Bounds{
		Origin: core.Point{X: core.Points(cx), Y: core.Points(cy)},
		Size:   core.Size{Width: core.Points(max(0, cw)), Height: core.Points(max(0, ch))},
	}, theme)
}

func (a *AspectBox) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := a.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, a.DrawBackground, a.FrameDrawer, a.NineSlice, nil, nil) {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(a.CornerRadius, baseRadius)
	if a.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), a.Backdrop, 1)
	}
	if a.Background == 0 && a.Border == 0 {
		if !a.Backdrop.Active() && a.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, a.Variation, state).box; box != nil {
				box.drawWithState(d, b, state, theme)
			}
		}
		return
	}
	if (a.Background == 0 || a.Background == core.Transparent) && (a.Border == 0 || a.Border == core.Transparent) {
		return
	}
	shape := rectPath(float32(b.Origin.X), float32(b.Origin.Y), w, h, radius)
	if a.Background != 0 && a.Background != core.Transparent {
		d.SetFillColor(a.Background).FillPath(shape, core.NonZero)
	}
	if a.Border != 0 && a.Border != core.Transparent && theme != nil && theme.BorderWidth > 0 {
		d.SetStrokeColor(a.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

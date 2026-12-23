package gamewidget

import (
	"math"

	"github.com/nsgo-dev/nsgo/core"
)

// SplitOrientation selects whether a SplitContainer splits its panes side-by-side or top-to-bottom.
type SplitOrientation uint8

const (
	// SplitHorizontal arranges First on the left and Second on the right, separated by a vertical grabber (default).
	SplitHorizontal SplitOrientation = iota
	// SplitVertical arranges First on top and Second on the bottom, separated by a horizontal grabber.
	SplitVertical
)

// String returns the screen-file name of o ("horizontal" or "vertical").
func (o SplitOrientation) String() string {
	if o == SplitVertical {
		return "vertical"
	}
	return "horizontal"
}

// ParseSplitOrientation maps a screen-file orientation name ("horizontal" or "vertical") to SplitOrientation.
func ParseSplitOrientation(s string) (SplitOrientation, bool) {
	switch s {
	case "horizontal":
		return SplitHorizontal, true
	case "vertical":
		return SplitVertical, true
	default:
		return SplitHorizontal, false
	}
}

const (
	defaultSplitGrabberWidth float32 = 8
	defaultSplitRatio        float32 = 0.5
	defaultSplitKeyStep      float32 = 0.05
)

// SplitContainer arranges two child panes (First and Second) separated by a draggable, focusable divider grabber.
// It implements Container and Widget.
type SplitContainer struct {
	First       Widget
	Second      Widget
	Orientation SplitOrientation
	// SplitRatio sets First's fraction of available space in [0, 1]. When both SplitRatio and SplitOffset are 0
	// and SetSplitRatio has not been called, it defaults to 0.5.
	SplitRatio float32
	// SplitOffset, when positive and finite, sizes First in virtual points instead of using SplitRatio.
	SplitOffset float32
	MinFirst    float32
	MinSecond   float32
	// GrabberWidth sets the divider thickness in points (<= 0 defaults to 8).
	GrabberWidth float32
	// Draggable enables pointer and keyboard/gamepad divider adjustment; nil defaults to true.
	Draggable *bool
	// Collapsed hides the divider and gives the primary visible pane the full inner bounds.
	Collapsed bool
	// ClipContents clips child drawing and pointer hit-testing to the split container's bounds.
	ClipContents   bool
	OnSplitChanged func(ratio float32)
	Padding        core.Edges
	Disabled       bool
	FocusOrder     int
	Nav            NavOverrides
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Background     core.Color
	Border         core.Color
	GrabberColor   core.Color
	CornerRadius   float32
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation      string
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	Backdrop       *BackdropEffect
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds            core.Bounds
	innerBounds       core.Bounds
	firstBounds       core.Bounds
	secondBounds      core.Bounds
	grabberBounds     core.Bounds
	ratioSet          bool
	offsetSet         bool
	dragging          bool
	dragGrabOffset    float32
	theme             Theme
	hasTheme          bool
	themeCornerRadius float32
}

// NewSplitContainer returns a draggable SplitContainer initialized at a 50/50 split.
func NewSplitContainer(orientation SplitOrientation, first, second Widget) *SplitContainer {
	return &SplitContainer{
		First:       first,
		Second:      second,
		Orientation: orientation,
		SplitRatio:  defaultSplitRatio,
		Draggable:   Bool(true),
		ratioSet:    true,
	}
}

// Bounds returns the split container's laid-out rectangle.
func (s *SplitContainer) Bounds() core.Bounds { return s.bounds }

// FirstBounds returns the laid-out rectangle of the first pane.
func (s *SplitContainer) FirstBounds() core.Bounds { return s.firstBounds }

// SecondBounds returns the laid-out rectangle of the second pane.
func (s *SplitContainer) SecondBounds() core.Bounds { return s.secondBounds }

// GrabberBounds returns the laid-out rectangle of the grabber between the panes.
func (s *SplitContainer) GrabberBounds() core.Bounds        { return s.grabberBounds }
func (s *SplitContainer) widgetTransform() *Transform       { return &s.Transform }
func (s *SplitContainer) widgetBackdrop() *BackdropEffect   { return s.Backdrop }
func (s *SplitContainer) contextMenuFunc() func(core.Point) { return s.OnContextMenu }
func (s *SplitContainer) focusOrder() int                   { return s.FocusOrder }

// ChildWidgets returns the visible child panes in layout order.
func (s *SplitContainer) ChildWidgets() []Widget {
	if s.Collapsed {
		if s.First != nil && !s.First.spec().Hidden {
			return []Widget{s.First}
		}
		if s.Second != nil && !s.Second.spec().Hidden {
			return []Widget{s.Second}
		}
		return nil
	}
	var out []Widget
	if s.First != nil {
		out = append(out, s.First)
	}
	if s.Second != nil {
		out = append(out, s.Second)
	}
	return out
}

func (s *SplitContainer) spec() layoutSpec {
	return layoutSpec{
		Width:     s.Width,
		Height:    s.Height,
		MinWidth:  s.MinWidth,
		MinHeight: s.MinHeight,
		Flex:      s.Flex,
		Align:     s.Align,
		Hidden:    s.Hidden,
	}
}

func (s *SplitContainer) childWidgets() []Widget  { return s.ChildWidgets() }
func (s *SplitContainer) setBounds(r core.Bounds) { s.bounds = r }

func (s *SplitContainer) hasBothVisiblePanes() bool {
	return s.First != nil && !s.First.spec().Hidden && s.Second != nil && !s.Second.spec().Hidden
}

// IsDraggable reports whether the divider grabber can currently be dragged or adjusted.
func (s *SplitContainer) IsDraggable() bool {
	if s == nil || s.Disabled || s.Hidden || s.Collapsed || !s.hasBothVisiblePanes() {
		return false
	}
	if s.Draggable != nil && !*s.Draggable {
		return false
	}
	return true
}

func (s *SplitContainer) focusable() bool {
	return s.IsDraggable()
}

func (s *SplitContainer) effectiveGrabberWidth() float32 {
	if isPositiveFinite32(s.GrabberWidth) {
		return s.GrabberWidth
	}
	return defaultSplitGrabberWidth
}

func (s *SplitContainer) rawRatio() float32 {
	if isFinite32(s.SplitRatio) {
		if s.SplitRatio < 0 {
			return 0
		}
		if s.SplitRatio > 0 || s.ratioSet {
			return clampf(s.SplitRatio, 0, 1)
		}
	} else if !math.IsNaN(float64(s.SplitRatio)) {
		if s.SplitRatio > 0 {
			return 1
		}
		return 0
	}
	return defaultSplitRatio
}

func (s *SplitContainer) mainAvail() (avail, minFirst, minSecond, grabW float32) {
	var mainSpan float32
	if s.Orientation == SplitVertical {
		mainSpan = float32(s.innerBounds.Size.Height)
	} else {
		mainSpan = float32(s.innerBounds.Size.Width)
	}
	if mainSpan <= 0 {
		return 0, 0, 0, 0
	}
	grabW = min(s.effectiveGrabberWidth(), mainSpan)
	avail = max(0, mainSpan-grabW)
	minFirst = nonNegFinite32(s.MinFirst)
	minSecond = nonNegFinite32(s.MinSecond)
	if sum := minFirst + minSecond; sum > avail && sum > 0 {
		scale := avail / sum
		minFirst *= scale
		minSecond *= scale
	}
	return avail, minFirst, minSecond, grabW
}

// EffectiveRatio returns the normalized First pane ratio in [0, 1] after MinFirst/MinSecond clamping.
func (s *SplitContainer) EffectiveRatio() float32 {
	if s == nil {
		return defaultSplitRatio
	}
	avail, minFirst, minSecond, _ := s.mainAvail()
	if avail <= 0 {
		return s.rawRatio()
	}
	var firstSize float32
	if s.offsetSet || isPositiveFinite32(s.SplitOffset) {
		firstSize = nonNegFinite32(s.SplitOffset)
	} else {
		firstSize = s.rawRatio() * avail
	}
	firstSize = clampf(firstSize, minFirst, max(minFirst, avail-minSecond))
	return clampf(firstSize/avail, 0, 1)
}

// SetSplitRatio updates SplitRatio (clamped to [0, 1] and pane minimums), re-lays out children when bounds are known,
// and invokes OnSplitChanged if the effective ratio changed.
func (s *SplitContainer) SetSplitRatio(ratio float32) bool {
	if s == nil || !isFinite32(ratio) {
		return false
	}
	ratio = clampf(ratio, 0, 1)
	prev := s.EffectiveRatio()
	avail, minFirst, minSecond, _ := s.mainAvail()
	if avail > 0 {
		px := clampf(ratio*avail, minFirst, max(minFirst, avail-minSecond))
		ratio = clampf(px/avail, 0, 1)
	}
	changed := math.Abs(float64(ratio-prev)) > 1e-5 || !s.ratioSet || s.offsetSet || s.SplitOffset != 0
	s.SplitRatio = ratio
	s.SplitOffset = 0
	s.ratioSet = true
	s.offsetSet = false
	if s.bounds.Size.Width > 0 && s.bounds.Size.Height > 0 {
		th := s.resolvedTheme()
		s.layout(s.bounds, &th)
	}
	if changed && s.OnSplitChanged != nil {
		s.OnSplitChanged(s.EffectiveRatio())
	}
	return changed
}

// SetSplitOffset updates SplitOffset in virtual points (clamped to pane minimums), updates SplitRatio when bounds
// are known, re-lays out children, and invokes OnSplitChanged if the split position changed.
func (s *SplitContainer) SetSplitOffset(offset float32) bool {
	if s == nil || !isFinite32(offset) {
		return false
	}
	if offset < 0 {
		offset = 0
	}
	prevRatio := s.EffectiveRatio()
	prevOffset := s.SplitOffset
	wasOffset := s.offsetSet
	avail, minFirst, minSecond, _ := s.mainAvail()
	if avail > 0 {
		offset = clampf(offset, minFirst, max(minFirst, avail-minSecond))
		s.SplitRatio = clampf(offset/avail, 0, 1)
		s.ratioSet = true
	}
	s.SplitOffset = offset
	s.offsetSet = true
	if s.bounds.Size.Width > 0 && s.bounds.Size.Height > 0 {
		th := s.resolvedTheme()
		s.layout(s.bounds, &th)
	}
	nextRatio := s.EffectiveRatio()
	changed := math.Abs(float64(nextRatio-prevRatio)) > 1e-5 || math.Abs(float64(offset-prevOffset)) > 1e-4 || !wasOffset
	if changed && s.OnSplitChanged != nil {
		s.OnSplitChanged(nextRatio)
	}
	return changed
}

// StepSplit adjusts the split divider by delta steps (each step is 5% of the available span).
func (s *SplitContainer) StepSplit(delta float32) bool {
	if !s.IsDraggable() || !isFinite32(delta) || delta == 0 {
		return false
	}
	cur := s.EffectiveRatio()
	next := clampf(cur+float32(delta*defaultSplitKeyStep), 0, 1)
	if s.offsetSet || isPositiveFinite32(s.SplitOffset) {
		avail, _, _, _ := s.mainAvail()
		if avail > 0 {
			return s.SetSplitOffset(next * avail)
		}
	}
	return s.SetSplitRatio(next)
}

func (s *SplitContainer) resolvedTheme() Theme {
	if s.hasTheme {
		return s.theme
	}
	return DefaultTheme()
}

func (s *SplitContainer) childClipBounds() (core.Bounds, float32, bool) {
	if !s.ClipContents {
		return core.Bounds{}, 0, false
	}
	if s.bounds.Size.Width <= 0 || s.bounds.Size.Height <= 0 {
		return core.Bounds{}, 0, true
	}
	var r float32
	if s.CornerRadius > 0 {
		r = s.CornerRadius
	} else if s.CornerRadius == 0 && (s.Background != 0 || s.Border != 0 || s.Backdrop.Active()) {
		r = max(0, s.themeCornerRadius)
	}
	return s.bounds, r, true
}

func (s *SplitContainer) hitTestPoint(p core.Point) bool {
	if s.IsDraggable() && s.grabberBounds.Size.Width > 0 && s.grabberBounds.Size.Height > 0 && s.grabberBounds.Contains(p) {
		return true
	}
	if s.PointerFilter == PointerStop || s.PointerFilter == PointerPass {
		return s.bounds.Size.Width > 0 && s.bounds.Size.Height > 0 && s.bounds.Contains(p)
	}
	return false
}

func (s *SplitContainer) beginDrag(local core.Point) bool {
	if !s.IsDraggable() || !s.grabberBounds.Contains(local) {
		return false
	}
	s.dragging = true
	if s.Orientation == SplitVertical {
		s.dragGrabOffset = float32(local.Y) - float32(s.grabberBounds.Origin.Y)
	} else {
		s.dragGrabOffset = float32(local.X) - float32(s.grabberBounds.Origin.X)
	}
	return true
}

func (s *SplitContainer) updateDrag(local core.Point) bool {
	if !s.dragging || !s.IsDraggable() {
		s.dragging = false
		return false
	}
	avail, minFirst, minSecond, _ := s.mainAvail()
	if avail <= 0 {
		return false
	}
	var pos float32
	if s.Orientation == SplitVertical {
		pos = float32(local.Y) - float32(s.innerBounds.Origin.Y) - s.dragGrabOffset
	} else {
		pos = float32(local.X) - float32(s.innerBounds.Origin.X) - s.dragGrabOffset
	}
	clamped := clampf(pos, minFirst, max(minFirst, avail-minSecond))
	if s.offsetSet || isPositiveFinite32(s.SplitOffset) {
		return s.SetSplitOffset(clamped)
	}
	return s.SetSplitRatio(clamped / avail)
}

func (s *SplitContainer) cancelDrag() {
	s.dragging = false
	s.dragGrabOffset = 0
}

func (s *SplitContainer) measure(theme *Theme) core.Size {
	padX := nonNegFinite32(float32(s.Padding.Left)) + nonNegFinite32(float32(s.Padding.Right))
	padY := nonNegFinite32(float32(s.Padding.Top)) + nonNegFinite32(float32(s.Padding.Bottom))

	firstVis := s.First != nil && !s.First.spec().Hidden
	secondVis := s.Second != nil && !s.Second.spec().Hidden && !s.Collapsed
	if s.Collapsed && !firstVis && s.Second != nil && !s.Second.spec().Hidden {
		secondVis = true
	}

	var w1, h1, w2, h2 float32
	if firstVis {
		sz := s.First.measure(theme)
		w1, h1 = nonNegFinite32(float32(sz.Width)), nonNegFinite32(float32(sz.Height))
	}
	if secondVis {
		sz := s.Second.measure(theme)
		w2, h2 = nonNegFinite32(float32(sz.Width)), nonNegFinite32(float32(sz.Height))
	}

	var prefW, prefH float32
	if firstVis && secondVis {
		grabW := s.effectiveGrabberWidth()
		if s.Orientation == SplitVertical {
			prefW = max(w1, w2)
			prefH = max(h1, nonNegFinite32(s.MinFirst)) + grabW + max(h2, nonNegFinite32(s.MinSecond))
		} else {
			prefW = max(w1, nonNegFinite32(s.MinFirst)) + grabW + max(w2, nonNegFinite32(s.MinSecond))
			prefH = max(h1, h2)
		}
	} else if firstVis {
		prefW, prefH = w1, h1
	} else if secondVis {
		prefW, prefH = w2, h2
	}
	return applySizeConstraints(prefW+padX, prefH+padY, s.spec())
}

func (s *SplitContainer) layout(bounds core.Bounds, theme *Theme) {
	s.bounds = bounds
	if theme != nil {
		s.theme = *theme
		s.hasTheme = true
		s.themeCornerRadius = theme.CornerRadius
	} else {
		s.themeCornerRadius = 0
	}
	bx, by, bw, bh := sanitizeBounds(bounds)
	padL := nonNegFinite32(float32(s.Padding.Left))
	padR := nonNegFinite32(float32(s.Padding.Right))
	padT := nonNegFinite32(float32(s.Padding.Top))
	padB := nonNegFinite32(float32(s.Padding.Bottom))
	innerX := bx + padL
	innerY := by + padT
	innerW := max(0, bw-padL-padR)
	innerH := max(0, bh-padT-padB)
	s.innerBounds = core.Bounds{
		Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY)},
		Size:   core.Size{Width: core.Points(innerW), Height: core.Points(innerH)},
	}
	s.firstBounds = core.Bounds{}
	s.secondBounds = core.Bounds{}
	s.grabberBounds = core.Bounds{}

	firstVis := s.First != nil && !s.First.spec().Hidden
	secondVis := s.Second != nil && !s.Second.spec().Hidden
	if s.First != nil && !firstVis {
		zeroTreeBounds(s.First)
	}
	if s.Second != nil && !secondVis {
		zeroTreeBounds(s.Second)
	}
	if !firstVis && !secondVis {
		return
	}
	if s.Collapsed {
		if firstVis {
			s.firstBounds = s.innerBounds
			s.First.layout(s.firstBounds, theme)
			if s.Second != nil {
				zeroTreeBounds(s.Second)
			}
		} else {
			s.secondBounds = s.innerBounds
			s.Second.layout(s.secondBounds, theme)
		}
		return
	}
	if firstVis && !secondVis {
		s.firstBounds = s.innerBounds
		s.First.layout(s.firstBounds, theme)
		return
	}
	if !firstVis && secondVis {
		s.secondBounds = s.innerBounds
		s.Second.layout(s.secondBounds, theme)
		return
	}

	avail, minFirst, minSecond, grabW := s.mainAvail()
	var firstSize float32
	if s.offsetSet || isPositiveFinite32(s.SplitOffset) {
		firstSize = nonNegFinite32(s.SplitOffset)
	} else {
		firstSize = s.rawRatio() * avail
	}
	firstSize = clampf(firstSize, minFirst, max(minFirst, avail-minSecond))
	secondSize := max(0, avail-firstSize)

	if s.Orientation == SplitVertical {
		s.firstBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(firstSize)},
		}
		s.grabberBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY + firstSize)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(grabW)},
		}
		s.secondBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY + firstSize + grabW)},
			Size:   core.Size{Width: core.Points(innerW), Height: core.Points(secondSize)},
		}
	} else {
		s.firstBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX), Y: core.Points(innerY)},
			Size:   core.Size{Width: core.Points(firstSize), Height: core.Points(innerH)},
		}
		s.grabberBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX + firstSize), Y: core.Points(innerY)},
			Size:   core.Size{Width: core.Points(grabW), Height: core.Points(innerH)},
		}
		s.secondBounds = core.Bounds{
			Origin: core.Point{X: core.Points(innerX + firstSize + grabW), Y: core.Points(innerY)},
			Size:   core.Size{Width: core.Points(secondSize), Height: core.Points(innerH)},
		}
	}

	s.First.layout(s.firstBounds, theme)
	s.Second.layout(s.secondBounds, theme)
}

func (s *SplitContainer) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := s.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(s.CornerRadius, baseRadius)
	if !drawCustomFrame(d, b, state, s.DrawBackground, s.FrameDrawer, s.NineSlice, nil, nil) {
		if s.Backdrop.Active() {
			drawBackdropSurface(d, theme, b, UniformCorners(radius), s.Backdrop, 1)
		}
		if s.Background == 0 && s.Border == 0 {
			if !s.Backdrop.Active() && s.Variation != "" && theme != nil {
				if box := theme.widgetStyle(StyleTypePanel, s.Variation, state).box; box != nil {
					box.drawWithState(d, b, state, theme)
				}
			}
		} else {
			shape := rectPath(float32(b.Origin.X), float32(b.Origin.Y), w, h, radius)
			if visibleColor(s.Background) {
				d.SetFillColor(s.Background).FillPath(shape, core.NonZero)
			}
			if visibleColor(s.Border) && theme != nil && theme.BorderWidth > 0 {
				d.SetStrokeColor(s.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
			}
		}
	}

	gb := s.grabberBounds
	gw, gh := float32(gb.Size.Width), float32(gb.Size.Height)
	if gw <= 0 || gh <= 0 {
		return
	}
	gx, gy := float32(gb.Origin.X), float32(gb.Origin.Y)
	col := s.GrabberColor
	if col == 0 && theme != nil {
		col = theme.Border
	}
	if theme != nil {
		switch {
		case state.Disabled || !s.IsDraggable():
			col = theme.Disabled
		case s.dragging || state.Pressed:
			col = theme.AccentActive
		case state.Hovered:
			col = theme.AccentHover
		case state.Focused:
			col = theme.Accent
		}
	}
	if visibleColor(col) {
		d.SetFillColor(col).FillPath(rectPath(gx, gy, gw, gh, min(gw, gh)*0.25), core.NonZero)
	}
	// Draw centered grip indicator bar inside grabber.
	if s.IsDraggable() && theme != nil {
		gripCol := theme.MutedText
		if s.dragging || state.Pressed || state.Hovered || state.Focused {
			gripCol = theme.Text
		}
		if visibleColor(gripCol) {
			if s.Orientation == SplitVertical {
				barW := min(gw, min(28, max(8, gw*0.25)))
				barH := min(gh, min(2, max(1, gh*0.25)))
				d.SetFillColor(gripCol).FillPath(rectPath(gx+float32((gw-barW)/2), gy+float32((gh-barH)/2), barW, barH, barH/2), core.NonZero)
			} else {
				barW := min(gw, min(2, max(1, gw*0.25)))
				barH := min(gh, min(28, max(8, gh*0.25)))
				d.SetFillColor(gripCol).FillPath(rectPath(gx+float32((gw-barW)/2), gy+float32((gh-barH)/2), barW, barH, barW/2), core.NonZero)
			}
		}
	}
	if state.Focused && !state.Disabled {
		drawFocusRing(d, gb, min(gw, gh)*0.25, theme)
	}
}

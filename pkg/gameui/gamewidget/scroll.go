package gamewidget

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ScrollbarVisibility controls when Scroll renders its scrollbar indicators.
type ScrollbarVisibility uint8

const (
	// ScrollbarAuto displays a scrollbar only when content overflows along that axis (default).
	ScrollbarAuto ScrollbarVisibility = iota
	// ScrollbarAlways always displays scrollbars along enabled axes when the viewport is non-empty.
	ScrollbarAlways
	// ScrollbarNever hides scrollbars even when content overflows.
	ScrollbarNever
)

// String returns the screen-file name of v ("auto", "always", or "never").
func (v ScrollbarVisibility) String() string {
	switch v {
	case ScrollbarAlways:
		return "always"
	case ScrollbarNever:
		return "never"
	default:
		return "auto"
	}
}

// ParseScrollbarVisibility maps a screen-file scrollbar visibility name ("auto", "always", or "never")
// to ScrollbarVisibility.
func ParseScrollbarVisibility(s string) (ScrollbarVisibility, bool) {
	switch s {
	case "auto":
		return ScrollbarAuto, true
	case "always":
		return ScrollbarAlways, true
	case "never":
		return ScrollbarNever, true
	default:
		return ScrollbarAuto, false
	}
}

const (
	defaultScrollPrefWidth  float32 = 200
	defaultScrollPrefHeight float32 = 160
	maxAutoScrollPrefHeight float32 = 240
	maxAutoScrollPrefWidth  float32 = 320
	scrollKeyStep           float32 = 40
	scrollbarThickness      float32 = 6
	scrollbarInset          float32 = 2
	scrollbarMinThumb       float32 = 18
)

// Scroll clips and scrolls an arbitrary single Child widget vertically, horizontally, or both,
// supporting pointer/touch drag with optional inertia and edge bounce, mouse wheel / touchpad
// events, ScrollTo(widget), and keeping focused descendants visible during SpatialNavigator traversal.
type Scroll struct {
	Child            Widget
	Vertical         bool
	Horizontal       bool
	Inertia          bool
	ScrollbarVisible ScrollbarVisibility
	Padding          core.Edges
	Disabled         bool
	FocusOrder       int
	Width            float32
	Height           float32
	MinWidth         float32
	MinHeight        float32
	Flex             float32
	Align            Align
	Hidden           bool
	Nav              NavOverrides
	Background       core.Color
	Border           core.Color
	CornerRadius     float32
	// Variation names a panel variation in Theme.Styles drawn as this container's frame; empty leaves it transparent.
	Variation string
	// ScrollbarVariation names a Theme.Styles entry that styles this container's scrollbars in place of the StyleTypeScrollbar style.
	ScrollbarVariation string
	DrawBackground     func(*core.Drawing, core.Bounds)
	FrameDrawer        FrameDrawer
	NineSlice          *NineSlice
	// Backdrop optionally applies real-time backdrop blur and frosted-glass styling behind this scroll container.
	Backdrop      *BackdropEffect
	Transform     Transform
	OnContextMenu func(core.Point)
	PointerFilter PointerFilter
	Tooltip       *Tooltip
	TooltipText   string
	Drag          *DragSource
	Drop          *DropTarget

	bounds      core.Bounds
	viewport    core.Bounds
	contentSize core.Size
	theme       Theme
	hasTheme    bool

	axisX scrollAxisPhysics
	axisY scrollAxisPhysics

	dragging     bool
	dragMoved    bool
	dragStartPos core.Point
	dragLastPos  core.Point
	dragDtAccum  float32

	pendingTarget Widget
}

// Bounds returns the scroll container's laid-out rectangle.
func (s *Scroll) Bounds() core.Bounds               { return s.bounds }
func (s *Scroll) widgetTransform() *Transform       { return &s.Transform }
func (s *Scroll) widgetBackdrop() *BackdropEffect   { return s.Backdrop }
func (s *Scroll) contextMenuFunc() func(core.Point) { return s.OnContextMenu }
func (s *Scroll) focusOrder() int                   { return s.FocusOrder }

// ChildWidgets returns the scroll container's Child if non-nil.
func (s *Scroll) ChildWidgets() []Widget {
	if s.Child == nil {
		return nil
	}
	return []Widget{s.Child}
}

func (s *Scroll) spec() layoutSpec {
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

func (s *Scroll) effectiveAxes() (vert, horiz bool) {
	if !s.Vertical && !s.Horizontal {
		return true, false
	}
	return s.Vertical, s.Horizontal
}

func (s *Scroll) focusable() bool {
	if s.Disabled || s.Hidden || s.Child == nil || s.Child.spec().Hidden {
		return false
	}
	if widgetSubtreeHasFocusable(s.Child) {
		return false
	}
	return s.MaxScrollX() > 0 || s.MaxScrollY() > 0
}

func (s *Scroll) childWidgets() []Widget  { return s.ChildWidgets() }
func (s *Scroll) setBounds(r core.Bounds) { s.bounds = r }

func (s *Scroll) childClipBounds() (core.Bounds, float32, bool) {
	if s.viewport.Size.Width <= 0 || s.viewport.Size.Height <= 0 {
		return core.Bounds{}, 0, false
	}
	var baseRadius float32
	if s.hasTheme {
		baseRadius = s.theme.CornerRadius
	}
	r := resolveRadius(s.CornerRadius, baseRadius)
	if s.Padding != (core.Edges{}) {
		r = max(0, r-2)
	}
	return s.viewport, r, true
}

// ViewportBounds returns the padded inner clipping rectangle in canvas points.
func (s *Scroll) ViewportBounds() core.Bounds { return s.viewport }

// ContentSize returns the laid-out size of Child from the most recent Layout.
func (s *Scroll) ContentSize() core.Size { return s.contentSize }

// MaxScrollX returns the maximum horizontal scroll offset in virtual points.
func (s *Scroll) MaxScrollX() float32 {
	_, horiz := s.effectiveAxes()
	if !horiz {
		return 0
	}
	return max(0, float32(s.contentSize.Width)-float32(s.viewport.Size.Width))
}

// MaxScrollY returns the maximum vertical scroll offset in virtual points.
func (s *Scroll) MaxScrollY() float32 {
	vert, _ := s.effectiveAxes()
	if !vert {
		return 0
	}
	return max(0, float32(s.contentSize.Height)-float32(s.viewport.Size.Height))
}

// ScrollOffsetX returns the current horizontal scroll offset in virtual points.
func (s *Scroll) ScrollOffsetX() float32 { return s.axisX.offset }

// ScrollOffsetY returns the current vertical scroll offset in virtual points.
func (s *Scroll) ScrollOffsetY() float32 { return s.axisY.offset }

// ScrollOffset returns the primary scroll offset (vertical when vertical scrolling is enabled,
// otherwise horizontal).
func (s *Scroll) ScrollOffset() float32 {
	vert, _ := s.effectiveAxes()
	if vert {
		return s.axisY.offset
	}
	return s.axisX.offset
}

// VelocityX returns the current horizontal inertial scroll velocity in virtual points per second.
func (s *Scroll) VelocityX() float32 { return s.axisX.velocity }

// VelocityY returns the current vertical inertial scroll velocity in virtual points per second.
func (s *Scroll) VelocityY() float32 { return s.axisY.velocity }

// SetScrollOffset jumps directly to (x, y) in virtual points, clamping each enabled axis to
// [0, MaxScroll] and canceling active inertia. Non-finite coordinates leave that axis unchanged.
func (s *Scroll) SetScrollOffset(x, y float32) {
	vert, horiz := s.effectiveAxes()
	s.pendingTarget = nil
	if horiz && isFinite32(x) {
		s.axisX.velocity = 0
		s.axisX.offset = clampf(x, 0, s.MaxScrollX())
	} else if !horiz {
		s.axisX = scrollAxisPhysics{}
	}
	if vert && isFinite32(y) {
		s.axisY.velocity = 0
		s.axisY.offset = clampf(y, 0, s.MaxScrollY())
	} else if !vert {
		s.axisY = scrollAxisPhysics{}
	}
	s.layoutChild()
}

// ScrollBy shifts the scroll offsets by (dx, dy) virtual points. Non-finite deltas are ignored.
func (s *Scroll) ScrollBy(dx, dy float32) {
	nx := s.axisX.offset
	ny := s.axisY.offset
	if isFinite32(dx) {
		nx += dx
	}
	if isFinite32(dy) {
		ny += dy
	}
	s.SetScrollOffset(nx, ny)
}

// ScrollTo scrolls the minimum distance along enabled axes so w (Child or a descendant of Child)
// becomes visible inside the viewport. Calling ScrollTo before Layout queues the scroll until
// bounds are known. Returns false if w is nil or not inside Child.
func (s *Scroll) ScrollTo(w Widget) bool {
	if w == nil || s.Child == nil || !widgetContainsTarget(s.Child, w) {
		return false
	}
	if s.viewport.Size.Width <= 0 || s.viewport.Size.Height <= 0 {
		s.pendingTarget = w
		return true
	}
	s.pendingTarget = nil
	return s.scrollWidgetIntoView(w)
}

func (s *Scroll) scrollWidgetIntoView(w Widget) bool {
	if w == nil || s.Child == nil || !widgetContainsTarget(s.Child, w) {
		return false
	}
	wb := w.Bounds()
	if wb.Size.Width <= 0 && wb.Size.Height <= 0 {
		return false
	}
	vb := s.viewport
	vert, horiz := s.effectiveAxes()
	var dx, dy float32
	if horiz {
		wx0 := float32(wb.Origin.X)
		wx1 := wx0 + float32(wb.Size.Width)
		vx0 := float32(vb.Origin.X)
		vx1 := vx0 + float32(vb.Size.Width)
		if float32(wb.Size.Width) > float32(vb.Size.Width) || wx0 < vx0 {
			dx = wx0 - vx0
		} else if wx1 > vx1 {
			dx = wx1 - vx1
		}
	}
	if vert {
		wy0 := float32(wb.Origin.Y)
		wy1 := wy0 + float32(wb.Size.Height)
		vy0 := float32(vb.Origin.Y)
		vy1 := vy0 + float32(vb.Size.Height)
		if float32(wb.Size.Height) > float32(vb.Size.Height) || wy0 < vy0 {
			dy = wy0 - vy0
		} else if wy1 > vy1 {
			dy = wy1 - vy1
		}
	}
	if !isFinite32(dx) {
		dx = 0
	}
	if !isFinite32(dy) {
		dy = 0
	}
	if dx == 0 && dy == 0 {
		return false
	}
	s.axisX.velocity = 0
	s.axisY.velocity = 0
	if horiz {
		s.axisX.offset = clampf(s.axisX.offset+dx, 0, s.MaxScrollX())
	}
	if vert {
		s.axisY.offset = clampf(s.axisY.offset+dy, 0, s.MaxScrollY())
	}
	s.layoutChild()
	return true
}

// OnWheel applies a mouse wheel or touchpad scroll event to enabled scroll axes.
// Following core.WheelEvent's convention, negative Delta moves content up/left and increases offset.
// Returns false if no enabled scrollable axis changed or could consume the event.
func (s *Scroll) OnWheel(ev core.WheelEvent) bool {
	if s.Disabled || s.Hidden || s.Child == nil || s.Child.spec().Hidden {
		return false
	}
	vert, horiz := s.effectiveAxes()
	maxX, maxY := s.MaxScrollX(), s.MaxScrollY()

	var dx, dy float32
	if horiz && maxX > 0 {
		dx = float32(ev.Delta.X)
		if !vert && dx == 0 {
			dx = float32(ev.Delta.Y)
		}
	}
	if vert && maxY > 0 {
		dy = float32(ev.Delta.Y)
	}
	if !isFinite32(dx) {
		dx = 0
	}
	if !isFinite32(dy) {
		dy = 0
	}

	var vx, vy float32
	if s.Inertia && ev.Phase == core.GestureEnded {
		if horiz && maxX > 0 {
			vx = float32(ev.Velocity.X)
			if !vert && vx == 0 {
				vx = float32(ev.Velocity.Y)
			}
			if !isFinite32(vx) {
				vx = 0
			}
		}
		if vert && maxY > 0 {
			vy = float32(ev.Velocity.Y)
			if !isFinite32(vy) {
				vy = 0
			}
		}
	}

	if dx == 0 && dy == 0 && vx == 0 && vy == 0 {
		return false
	}

	s.pendingTarget = nil
	prevX, prevY := s.axisX.offset, s.axisY.offset
	if dx != 0 {
		s.axisX.velocity = 0
		s.axisX.offset = clampf(s.axisX.offset-dx, 0, maxX)
	}
	if dy != 0 {
		s.axisY.velocity = 0
		s.axisY.offset = clampf(s.axisY.offset-dy, 0, maxY)
	}
	if vx != 0 {
		s.axisX.velocity = clampf(-vx, -scrollMaxVelocity, scrollMaxVelocity)
	}
	if vy != 0 {
		s.axisY.velocity = clampf(-vy, -scrollMaxVelocity, scrollMaxVelocity)
	}
	if s.axisX.offset != prevX || s.axisY.offset != prevY {
		s.layoutChild()
		return true
	}
	return vx != 0 || vy != 0
}

// Update advances drag inertia decay and edge-bounce physics by dt.
// Returns true if either scroll offset changed.
func (s *Scroll) Update(dt time.Duration) bool {
	if dt <= 0 {
		return false
	}
	dtSec := float32(dt.Seconds())
	if !isFinite32(dtSec) || dtSec <= 0 {
		return false
	}
	if dtSec > scrollMaxFrameSec {
		dtSec = scrollMaxFrameSec
	}
	if s.dragging {
		s.dragDtAccum += dtSec
		return false
	}
	if s.Child == nil || s.Child.spec().Hidden {
		changed := s.axisX.offset != 0 || s.axisY.offset != 0
		s.axisX = scrollAxisPhysics{}
		s.axisY = scrollAxisPhysics{}
		return changed
	}

	vert, horiz := s.effectiveAxes()
	changed := false
	if horiz {
		if s.axisX.step(dtSec, s.MaxScrollX(), false, nil) {
			changed = true
		}
	} else {
		s.axisX = scrollAxisPhysics{}
	}
	if vert {
		if s.axisY.step(dtSec, s.MaxScrollY(), false, nil) {
			changed = true
		}
	} else {
		s.axisY = scrollAxisPhysics{}
	}
	if changed {
		s.layoutChild()
	}
	return changed
}

func (s *Scroll) beginDrag(localPt core.Point) {
	if !isFinitePoint(localPt) {
		s.cancelDrag()
		return
	}
	s.dragging = true
	s.dragMoved = false
	s.dragStartPos = localPt
	s.dragLastPos = localPt
	s.dragDtAccum = 0
	s.axisX.velocity = 0
	s.axisY.velocity = 0
}

func (s *Scroll) updateDrag(localPt core.Point) bool {
	if !s.dragging || s.Disabled || s.Child == nil || s.Child.spec().Hidden {
		return false
	}
	if !isFinitePoint(localPt) {
		return false
	}
	if !s.dragMoved {
		dx := float32(localPt.X - s.dragStartPos.X)
		dy := float32(localPt.Y - s.dragStartPos.Y)
		if float32(math.Hypot(float64(dx), float64(dy))) < scrollDragSlop {
			return false
		}
		s.dragMoved = true
		s.dragLastPos = s.dragStartPos
	}

	deltaX := float32(s.dragLastPos.X - localPt.X)
	deltaY := float32(s.dragLastPos.Y - localPt.Y)
	s.dragLastPos = localPt

	dt := s.dragDtAccum
	s.dragDtAccum = 0
	s.pendingTarget = nil

	vert, horiz := s.effectiveAxes()
	if horiz && isFinite32(deltaX) && deltaX != 0 {
		s.axisX.applyDragDelta(deltaX, dt, s.MaxScrollX(), false, s.Inertia)
	}
	if vert && isFinite32(deltaY) && deltaY != 0 {
		s.axisY.applyDragDelta(deltaY, dt, s.MaxScrollY(), false, s.Inertia)
	}
	s.layoutChild()
	return true
}

func (s *Scroll) endDrag(_ core.Point) bool {
	if !s.dragging {
		return false
	}
	wasDragged := s.dragMoved
	s.dragging = false
	s.dragMoved = false
	if wasDragged {
		if !s.Inertia || s.dragDtAccum > scrollHoldResetSec {
			s.axisX.velocity = 0
			s.axisY.velocity = 0
		}
		return true
	}
	s.axisX.velocity = 0
	s.axisY.velocity = 0
	return false
}

func (s *Scroll) cancelDrag() {
	s.dragging = false
	s.dragMoved = false
	s.dragDtAccum = 0
}

func (s *Scroll) stepFocus(dx, dy int) bool {
	if s.Disabled || s.Hidden || s.Child == nil || s.Child.spec().Hidden {
		return false
	}
	vert, horiz := s.effectiveAxes()
	moved := false
	if horiz && dx != 0 {
		maxX := s.MaxScrollX()
		stepX := min(scrollKeyStep, max(12, float32(s.viewport.Size.Width)*0.5))
		next := clampf(s.axisX.offset+float32(float32(dx)*stepX), 0, maxX)
		if next != s.axisX.offset {
			s.axisX.offset = next
			s.axisX.velocity = 0
			moved = true
		}
	}
	if vert && dy != 0 {
		maxY := s.MaxScrollY()
		stepY := min(scrollKeyStep, max(12, float32(s.viewport.Size.Height)*0.5))
		next := clampf(s.axisY.offset+float32(float32(dy)*stepY), 0, maxY)
		if next != s.axisY.offset {
			s.axisY.offset = next
			s.axisY.velocity = 0
			moved = true
		}
	}
	if moved {
		s.pendingTarget = nil
		s.layoutChild()
	}
	return moved
}

func (s *Scroll) measure(theme *Theme) core.Size {
	padX := nonNegFinite32(float32(s.Padding.Left)) + nonNegFinite32(float32(s.Padding.Right))
	padY := nonNegFinite32(float32(s.Padding.Top)) + nonNegFinite32(float32(s.Padding.Bottom))
	vert, horiz := s.effectiveAxes()

	var cw, ch float32
	if s.Child != nil && !s.Child.spec().Hidden {
		cs := s.Child.measure(theme)
		cw, ch = nonNegFinite32(float32(cs.Width)), nonNegFinite32(float32(cs.Height))
		if isPositiveFinite32(s.Width) && vert && !horiz {
			ch = nonNegFinite32(measureHeightForWidth(s.Child, max(0, s.Width-padX), theme))
		} else if isPositiveFinite32(s.Height) && horiz && !vert {
			cw = nonNegFinite32(measureWidthForHeight(s.Child, max(0, s.Height-padY), theme))
		}
	}

	var prefW, prefH float32
	if horiz {
		if cw > 0 {
			prefW = min(cw, maxAutoScrollPrefWidth) + padX
		} else {
			prefW = defaultScrollPrefWidth + padX
		}
	} else {
		if cw > 0 {
			prefW = cw + padX
		} else {
			prefW = defaultScrollPrefWidth + padX
		}
	}
	if vert {
		if ch > 0 {
			prefH = min(ch, maxAutoScrollPrefHeight) + padY
		} else {
			prefH = defaultScrollPrefHeight + padY
		}
	} else {
		if ch > 0 {
			prefH = ch + padY
		} else {
			prefH = defaultScrollPrefHeight + padY
		}
	}
	return applySizeConstraints(prefW, prefH, s.spec())
}

func (s *Scroll) layout(bounds core.Bounds, theme *Theme) {
	s.bounds = bounds
	if theme != nil {
		s.theme = *theme
		s.hasTheme = true
	}
	padL := nonNegFinite32(float32(s.Padding.Left))
	padR := nonNegFinite32(float32(s.Padding.Right))
	padT := nonNegFinite32(float32(s.Padding.Top))
	padB := nonNegFinite32(float32(s.Padding.Bottom))
	bx, by, bw, bh := sanitizeBounds(bounds)
	s.viewport = core.Bounds{
		Origin: core.Point{X: core.Points(bx + padL), Y: core.Points(by + padT)},
		Size: core.Size{
			Width:  core.Points(max(0, bw-padL-padR)),
			Height: core.Points(max(0, bh-padT-padB)),
		},
	}

	if s.Child == nil {
		s.contentSize = core.Size{}
		s.axisX = scrollAxisPhysics{}
		s.axisY = scrollAxisPhysics{}
		s.pendingTarget = nil
		return
	}
	if s.Child.spec().Hidden {
		zeroTreeBounds(s.Child)
		s.contentSize = core.Size{}
		s.axisX = scrollAxisPhysics{}
		s.axisY = scrollAxisPhysics{}
		s.pendingTarget = nil
		return
	}

	th := s.theme
	if !s.hasTheme {
		th = DefaultTheme()
	}
	vw := float32(s.viewport.Size.Width)
	vh := float32(s.viewport.Size.Height)
	vert, horiz := s.effectiveAxes()

	cs := s.Child.measure(&th)
	cw, ch := nonNegFinite32(float32(cs.Width)), nonNegFinite32(float32(cs.Height))
	if vert && !horiz && vw > 0 && !isPositiveFinite32(s.Child.spec().Height) {
		ch = max(ch, nonNegFinite32(measureHeightForWidth(s.Child, vw, &th)))
	} else if horiz && !vert && vh > 0 && !isPositiveFinite32(s.Child.spec().Width) {
		cw = max(cw, nonNegFinite32(measureWidthForHeight(s.Child, vh, &th)))
	}

	if horiz {
		cw = max(vw, cw)
	} else {
		cw = vw
	}
	if vert {
		ch = max(vh, ch)
	} else {
		ch = vh
	}
	s.contentSize = core.Size{Width: core.Points(cw), Height: core.Points(ch)}

	if !s.dragging {
		if horiz && s.axisX.velocity == 0 {
			s.axisX.offset = clampf(s.axisX.offset, 0, s.MaxScrollX())
		} else if !horiz {
			s.axisX = scrollAxisPhysics{}
		}
		if vert && s.axisY.velocity == 0 {
			s.axisY.offset = clampf(s.axisY.offset, 0, s.MaxScrollY())
		} else if !vert {
			s.axisY = scrollAxisPhysics{}
		}
	}

	s.layoutChild()
	if s.pendingTarget != nil && s.viewport.Size.Width > 0 && s.viewport.Size.Height > 0 {
		target := s.pendingTarget
		s.pendingTarget = nil
		s.scrollWidgetIntoView(target)
	}
}

func (s *Scroll) layoutChild() {
	if s.Child == nil || s.Child.spec().Hidden {
		return
	}
	th := s.theme
	if !s.hasTheme {
		th = DefaultTheme()
	}
	cb := core.Bounds{
		Origin: core.Point{
			X: core.Points(float32(s.viewport.Origin.X) - s.axisX.offset),
			Y: core.Points(float32(s.viewport.Origin.Y) - s.axisY.offset),
		},
		Size: s.contentSize,
	}
	s.Child.layout(cb, &th)
}

func (s *Scroll) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	b := s.bounds
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, b, state, s.DrawBackground, s.FrameDrawer, s.NineSlice, nil, nil) {
		return
	}
	var baseRadius float32
	if theme != nil {
		baseRadius = theme.CornerRadius
	}
	radius := resolveRadius(s.CornerRadius, baseRadius)
	if s.Backdrop.Active() {
		drawBackdropSurface(d, theme, b, UniformCorners(radius), s.Backdrop, 1)
	}
	if s.Background == 0 && s.Border == 0 {
		if !s.Backdrop.Active() && s.Variation != "" && theme != nil {
			if box := theme.widgetStyle(StyleTypePanel, s.Variation, state).box; box != nil {
				box.drawWithState(d, b, state, theme)
			}
		}
		return
	}
	if (s.Background == 0 || s.Background == core.Transparent) && (s.Border == 0 || s.Border == core.Transparent) {
		return
	}
	shape := rectPath(float32(b.Origin.X), float32(b.Origin.Y), w, h, radius)
	if s.Background != 0 && s.Background != core.Transparent {
		d.SetFillColor(s.Background).FillPath(shape, core.NonZero)
	}
	if s.Border != 0 && s.Border != core.Transparent && theme != nil && theme.BorderWidth > 0 {
		d.SetStrokeColor(s.Border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

func (s *Scroll) drawOverlay(d *core.Drawing, theme *Theme, state WidgetState) {
	if s.ScrollbarVisible != ScrollbarNever && s.viewport.Size.Width > 0 && s.viewport.Size.Height > 0 {
		vert, horiz := s.effectiveAxes()
		maxX, maxY := s.MaxScrollX(), s.MaxScrollY()
		showV := vert && (s.ScrollbarVisible == ScrollbarAlways || maxY > 0)
		showH := horiz && (s.ScrollbarVisible == ScrollbarAlways || maxX > 0)

		vx := float32(s.viewport.Origin.X)
		vy := float32(s.viewport.Origin.Y)
		vw := float32(s.viewport.Size.Width)
		vh := float32(s.viewport.Size.Height)
		cw := float32(s.contentSize.Width)
		ch := float32(s.contentSize.Height)

		cornerReserve := float32(0)
		if showV && showH {
			cornerReserve = scrollbarThickness + scrollbarInset
		}
		trackCol := rgbaColor(0xffffff, 0.08)
		thumbCol := rgbaColor(0xffffff, 0.32)
		if theme != nil && theme.Border != 0 && theme.Border != core.Transparent {
			thumbCol = theme.Border
		}
		if s.dragging {
			if theme != nil && theme.Accent != 0 {
				thumbCol = theme.Accent
			}
		}
		// The scrollbar is pressed while the content is dragged, matching the accent thumb color above.
		barState := WidgetState{Hovered: state.Hovered, Pressed: s.dragging, Disabled: state.Disabled}
		trackBox := theme.partBox(StyleTypeScrollbar, s.ScrollbarVariation, StylePartTrack, barState)
		thumbBox := theme.partBox(StyleTypeScrollbar, s.ScrollbarVariation, StylePartThumb, barState)

		if showV && vh > 2*scrollbarInset+cornerReserve {
			trackX := vx + vw - scrollbarThickness - scrollbarInset
			trackY := vy + scrollbarInset
			trackH := vh - 2*scrollbarInset - cornerReserve
			if !drawPart(d, trackBox, trackX, trackY, scrollbarThickness, trackH, barState, theme) {
				d.SetFillColor(trackCol).FillPath(rectPath(trackX, trackY, scrollbarThickness, trackH, scrollbarThickness/2), core.NonZero)
			}

			thumbH := trackH
			thumbY := trackY
			if maxY > 0 && ch > 0 {
				thumbH = clampf(trackH*(vh/ch), min(scrollbarMinThumb, trackH), trackH)
				progress := clampf(s.axisY.offset/maxY, 0, 1)
				thumbY = trackY + float32(progress*(trackH-thumbH))
			}
			if !drawPart(d, thumbBox, trackX, thumbY, scrollbarThickness, thumbH, barState, theme) {
				d.SetFillColor(thumbCol).FillPath(rectPath(trackX, thumbY, scrollbarThickness, thumbH, scrollbarThickness/2), core.NonZero)
			}
		}

		if showH && vw > 2*scrollbarInset+cornerReserve {
			trackX := vx + scrollbarInset
			trackY := vy + vh - scrollbarThickness - scrollbarInset
			trackW := vw - 2*scrollbarInset - cornerReserve
			if !drawPart(d, trackBox, trackX, trackY, trackW, scrollbarThickness, barState, theme) {
				d.SetFillColor(trackCol).FillPath(rectPath(trackX, trackY, trackW, scrollbarThickness, scrollbarThickness/2), core.NonZero)
			}

			thumbW := trackW
			thumbX := trackX
			if maxX > 0 && cw > 0 {
				thumbW = clampf(trackW*(vw/cw), min(scrollbarMinThumb, trackW), trackW)
				progress := clampf(s.axisX.offset/maxX, 0, 1)
				thumbX = trackX + float32(progress*(trackW-thumbW))
			}
			if !drawPart(d, thumbBox, thumbX, trackY, thumbW, scrollbarThickness, barState, theme) {
				d.SetFillColor(thumbCol).FillPath(rectPath(thumbX, trackY, thumbW, scrollbarThickness, scrollbarThickness/2), core.NonZero)
			}
		}
	}

	if state.Focused && !state.Disabled {
		var baseRadius float32
		if theme != nil {
			baseRadius = theme.CornerRadius
		}
		radius := resolveRadius(s.CornerRadius, baseRadius)
		drawFocusRing(d, s.bounds, radius, theme)
	}
}

func scrollAt(w Widget, p core.Point) (*Scroll, core.Point) {
	if w == nil || w.spec().Hidden {
		return nil, core.Point{}
	}
	local := p
	if tr := WidgetTransform(w); tr != nil && tr.HasSpatialTransform() {
		inv, ok := tr.InvertPoint(w.Bounds(), p)
		if !ok {
			return nil, core.Point{}
		}
		local = inv
	}
	if cl, ok := w.(childClipper); ok {
		if cb, cr, want := cl.childClipBounds(); want && !pointInClipBounds(cb, cr, local) {
			if sc, isSC := w.(*Scroll); isSC && !sc.Disabled && sc.PointerFilter != PointerIgnore && sc.bounds.Contains(local) {
				return sc, local
			}
			return nil, core.Point{}
		}
	}
	children := w.childWidgets()
	for i := len(children) - 1; i >= 0; i-- {
		if sc, pt := scrollAt(children[i], local); sc != nil {
			return sc, pt
		}
	}
	if sc, ok := w.(*Scroll); ok && !sc.Disabled && sc.PointerFilter != PointerIgnore && sc.bounds.Contains(local) {
		return sc, local
	}
	return nil, core.Point{}
}

func updateScrolls(w Widget, dt time.Duration) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	changed := false
	if sc, ok := w.(*Scroll); ok {
		if sc.Update(dt) {
			changed = true
		}
	}
	for _, c := range w.childWidgets() {
		if updateScrolls(c, dt) {
			changed = true
		}
	}
	return changed
}

func scrollVisibleFor(root, target Widget) {
	if root == nil || target == nil || root.spec().Hidden {
		return
	}
	for _, c := range root.childWidgets() {
		if widgetContainsTarget(c, target) {
			scrollVisibleFor(c, target)
			break
		}
	}
	if sc, ok := root.(*Scroll); ok && sc.Child != nil && widgetContainsTarget(sc.Child, target) {
		sc.ScrollTo(target)
	}
}

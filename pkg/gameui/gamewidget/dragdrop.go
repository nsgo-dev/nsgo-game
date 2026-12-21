package gamewidget

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultTooltipDelay is the hover/focus wait before a tooltip opens.
	DefaultTooltipDelay = 500 * time.Millisecond
	// DefaultTooltipOffsetX and DefaultTooltipOffsetY shift pointer-following tooltips away from the cursor.
	DefaultTooltipOffsetX float32 = 12
	DefaultTooltipOffsetY float32 = 18
	// DefaultTooltipGap separates widget-anchored tooltips from the widget bounds.
	DefaultTooltipGap float32 = 6
	// DefaultDragSlop is the minimum pointer travel in points before a press starts a drag.
	DefaultDragSlop float32 = 6
	// DefaultDragReturnDuration is the duration of the cancel return animation.
	DefaultDragReturnDuration = 180 * time.Millisecond
)

// DragSource describes data that a widget can pick up after the pointer moves
// beyond Slop or on gamepad NavConfirm. Preview is optional and is evaluated only when a drag starts.
type DragSource struct {
	Data     any
	DataFunc func() any
	Slop     float32
	Preview  func() Widget
	// OnDragStart is invoked once when a drag activates (after crossing Slop or on gamepad pick-up).
	OnDragStart func(data any)
	// OnDragCancel is invoked when an active drag is cancelled (Back/Escape, release outside, or rejected target).
	OnDragCancel func(data any)
	// OnDragComplete is invoked after a drop target accepts the drag.
	OnDragComplete func(data any)
	// ReturnDuration overrides DefaultDragReturnDuration (180ms) for the cancel return animation.
	ReturnDuration time.Duration
}

func (s *DragSource) resolveData() any {
	if s == nil {
		return nil
	}
	if s.Data != nil {
		return s.Data
	}
	if s.DataFunc != nil {
		return s.DataFunc()
	}
	return nil
}

func (s *DragSource) hasData() bool {
	if s == nil {
		return false
	}
	if s.Data != nil {
		return true
	}
	if s.DataFunc != nil {
		return s.DataFunc() != nil
	}
	return false
}

func (s *DragSource) effectiveSlop() float32 {
	if s != nil && isPositiveFinite32(s.Slop) {
		return s.Slop
	}
	return DefaultDragSlop
}

func (s *DragSource) effectiveReturnDuration() time.Duration {
	if s != nil && s.ReturnDuration > 0 {
		return s.ReturnDuration
	}
	return DefaultDragReturnDuration
}

// DropTarget describes a widget that can accept a drag. Accept is called while
// hovering and OnDrop is called once for an accepted release.
type DropTarget struct {
	Accept  func(data any) bool
	OnDrop  func(data any)
	Preview func() Widget
}

// DragState is a deterministic drag-and-drop state machine. Roots and
// custom widgets share it for mouse, touch, and gamepad pick-up-and-place.
type DragState struct {
	source   *DragSource
	data     any
	start    core.Point
	position core.Point
	preview  Widget
	target   *DropTarget
	active   bool
}

// Begin records a press. The drag remains pending until Move crosses Slop.
func (d *DragState) Begin(source *DragSource, position core.Point) {
	if d == nil {
		return
	}
	if source == nil || !isFinitePoint(position) {
		*d = DragState{}
		return
	}
	*d = DragState{
		source:   source,
		data:     source.resolveData(),
		start:    position,
		position: position,
	}
}

// BeginActive starts an active drag immediately without waiting for pointer slop
// (used by gamepad pick-up-and-place mode).
func (d *DragState) BeginActive(source *DragSource, position core.Point) bool {
	if d == nil || source == nil || !isFinitePoint(position) {
		if d != nil {
			*d = DragState{}
		}
		return false
	}
	data := source.resolveData()
	var preview Widget
	if source.Preview != nil {
		preview = source.Preview()
	}
	*d = DragState{
		source:   source,
		data:     data,
		start:    position,
		position: position,
		preview:  preview,
		active:   true,
	}
	return true
}

// Active reports whether a drag is currently active (past slop or picked up with a gamepad).
func (d *DragState) Active() bool { return d != nil && d.active && d.source != nil }

// Pending reports whether a press has been recorded on a DragSource that has not yet crossed Slop.
func (d *DragState) Pending() bool { return d != nil && !d.active && d.source != nil }

// Source returns the active or pending DragSource, or nil.
func (d *DragState) Source() *DragSource {
	if d == nil {
		return nil
	}
	return d.source
}

// Data returns the payload captured when the drag started, or nil.
func (d *DragState) Data() any {
	if d == nil || d.source == nil {
		return nil
	}
	return d.data
}

// Position returns the current drag pointer or target position.
func (d *DragState) Position() core.Point {
	if d == nil {
		return core.Point{}
	}
	return d.position
}

// StartPosition returns the origin where the drag began.
func (d *DragState) StartPosition() core.Point {
	if d == nil {
		return core.Point{}
	}
	return d.start
}

// Move updates the pointer and reports whether a drag is active.
func (d *DragState) Move(position core.Point) bool {
	if d == nil || d.source == nil {
		return false
	}
	if !isFinitePoint(position) {
		return d.active
	}
	d.position = position
	slop := d.source.effectiveSlop()
	if !d.active && math.Hypot(float64(position.X-d.start.X), float64(position.Y-d.start.Y)) >= float64(slop) {
		d.active = true
		if d.source.Preview != nil {
			d.preview = d.source.Preview()
		}
	}
	return d.active
}

// SetTarget updates the hovered drop target and returns whether it accepts the data.
func (d *DragState) SetTarget(target *DropTarget) bool {
	if d == nil || !d.active || d.source == nil {
		return false
	}
	d.target = target
	return target != nil && (target.Accept == nil || target.Accept(d.data))
}

// Preview returns the current drag preview, if one was provided.
func (d *DragState) Preview() Widget {
	if d == nil || !d.active {
		return nil
	}
	return d.preview
}

// End drops the data on the current target when accepted and clears the state.
func (d *DragState) End() bool {
	if d == nil || !d.active || d.source == nil || d.target == nil {
		if d != nil {
			*d = DragState{}
		}
		return false
	}
	ok := d.target.Accept == nil || d.target.Accept(d.data)
	if ok && d.target.OnDrop != nil {
		d.target.OnDrop(d.data)
	}
	*d = DragState{}
	return ok
}

// Cancel abandons a pending or active drag.
func (d *DragState) Cancel() {
	if d != nil {
		*d = DragState{}
	}
}

// TooltipPlacement selects how a tooltip popup is positioned relative to its pointer or widget.
type TooltipPlacement uint8

const (
	// TooltipFollowPointer positions the tooltip near the pointer on desktop hover
	// and anchors to the widget on touch long press or gamepad focus.
	TooltipFollowPointer TooltipPlacement = iota
	// TooltipAnchorWidget anchors the tooltip beside the widget's bounds.
	TooltipAnchorWidget
)

// Tooltip describes delayed content shown while a widget is hovered, long-pressed, or focused.
type Tooltip struct {
	// Text renders inside a themed tooltip box when Content is nil.
	Text string
	// Content optionally builds a custom tooltip widget in place of the default themed text box.
	Content func() Widget
	// Delay overrides DefaultTooltipDelay (500ms) when positive.
	Delay time.Duration
	// Placement selects pointer-following or widget-anchored placement.
	Placement TooltipPlacement
	// Offset shifts the tooltip origin away from the pointer or anchor when non-zero.
	Offset core.Point
}

func (t *Tooltip) buildWidget() Widget {
	if t == nil {
		return nil
	}
	if t.Content != nil {
		return t.Content()
	}
	if t.Text != "" {
		return defaultTooltipWidget(t.Text)
	}
	return nil
}

func (t *Tooltip) effectiveDelay() time.Duration {
	if t != nil && t.Delay > 0 {
		return t.Delay
	}
	return DefaultTooltipDelay
}

func defaultTooltipWidget(txt string) Widget {
	return &Panel{
		Padding:       core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10},
		PointerFilter: PointerIgnore,
		Child: &Label{
			Text:          txt,
			Wrap:          text.WrapWord,
			PointerFilter: PointerIgnore,
		},
	}
}

// TooltipState tracks hover or focus time before opening a tooltip widget.
// Tick returns the tooltip content once Delay has elapsed and keeps it visible until Reset.
type TooltipState struct {
	tip     *Tooltip
	elapsed time.Duration
	visible Widget
}

// Set starts tracking a tooltip. A nil tooltip clears the state.
func (s *TooltipState) Set(tip *Tooltip) {
	if s == nil {
		return
	}
	s.Reset()
	s.tip = tip
}

// Tick advances the hover or focus timer and returns the visible content, if any.
func (s *TooltipState) Tick(dt time.Duration) Widget {
	if s == nil || s.tip == nil || s.visible != nil || dt <= 0 {
		if s != nil {
			return s.visible
		}
		return nil
	}
	s.elapsed += dt
	if s.elapsed >= s.tip.effectiveDelay() {
		s.visible = s.tip.buildWidget()
	}
	return s.visible
}

// ShowNow materializes the tooltip immediately without waiting for Delay (for example after a touch long press).
func (s *TooltipState) ShowNow() Widget {
	if s == nil || s.tip == nil {
		return nil
	}
	if s.visible == nil {
		s.elapsed = s.tip.effectiveDelay()
		s.visible = s.tip.buildWidget()
	}
	return s.visible
}

// Visible reports the currently shown tooltip content.
func (s *TooltipState) Visible() Widget {
	if s == nil {
		return nil
	}
	return s.visible
}

// Elapsed returns the accumulated hover or focus duration for the active tooltip target.
func (s *TooltipState) Elapsed() time.Duration {
	if s == nil {
		return 0
	}
	return s.elapsed
}

// Reset hides the tooltip and clears elapsed hover time.
func (s *TooltipState) Reset() {
	if s != nil {
		s.elapsed, s.visible = 0, nil
	}
}

// TooltipPlacementResult describes a tooltip's laid-out bounds after edge flipping and safe-area clamping.
type TooltipPlacementResult struct {
	Bounds   core.Bounds
	FlippedX bool
	FlippedY bool
}

// PlaceTooltip positions a tooltip of size within safe bounds using either pointer-following
// or widget-anchored placement, flipping to the opposite side when overflowing and clamping inside safe.
func PlaceTooltip(size core.Size, anchor core.Bounds, pointer core.Point, placement TooltipPlacement, offset core.Point, safe core.Bounds) TooltipPlacementResult {
	w := sanitizeNonNeg32(float32(size.Width))
	h := sanitizeNonNeg32(float32(size.Height))
	sx, sy, sw, sh := sanitizeBounds(safe)
	if sw > 0 && w > sw {
		w = sw
	}
	if sh > 0 && h > sh {
		h = sh
	}
	maxX := sx + sw
	maxY := sy + sh

	var x, y float32
	var flippedX, flippedY bool

	offX := float32(offset.X)
	offY := float32(offset.Y)
	if math.IsNaN(float64(offX)) || math.IsInf(float64(offX), 0) {
		offX = 0
	}
	if math.IsNaN(float64(offY)) || math.IsInf(float64(offY), 0) {
		offY = 0
	}

	if placement == TooltipFollowPointer && isFinitePoint(pointer) {
		if offX == 0 && offY == 0 {
			offX = DefaultTooltipOffsetX
			offY = DefaultTooltipOffsetY
		}
		px, py := float32(pointer.X), float32(pointer.Y)
		x = px + offX
		if sw > 0 && x+w > maxX {
			alt := px - offX - w
			if alt >= sx {
				x = alt
				flippedX = true
			}
		}
		y = py + offY
		if sh > 0 && y+h > maxY {
			alt := py - offY - h
			if alt >= sy {
				y = alt
				flippedY = true
			}
		}
	} else {
		ax, ay, aw, ah := sanitizeBounds(anchor)
		gap := DefaultTooltipGap
		x = ax + float32((aw-w)/2) + offX
		y = ay + ah + gap + offY
		if sh > 0 && y+h > maxY {
			alt := ay - gap - h - offY
			if alt >= sy || alt > sy-(y+h-maxY) {
				y = alt
				flippedY = true
			}
		}
	}

	if sw > 0 {
		if x+w > maxX {
			x = maxX - w
		}
		if x < sx {
			x = sx
		}
	}
	if sh > 0 {
		if y+h > maxY {
			y = maxY - h
		}
		if y < sy {
			y = sy
		}
	}

	return TooltipPlacementResult{
		Bounds: core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
		FlippedX: flippedX,
		FlippedY: flippedY,
	}
}

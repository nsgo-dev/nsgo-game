package gamewidget

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// ScrollDirection selects the primary scrolling axis of a ScrollList.
type ScrollDirection uint8

const (
	// Vertical scrolls items top-to-bottom (the default).
	Vertical ScrollDirection = iota
	// Horizontal scrolls items left-to-right.
	Horizontal
)

// String returns the screen-file name of d ("vertical" or "horizontal").
func (d ScrollDirection) String() string {
	if d == Horizontal {
		return "horizontal"
	}
	return "vertical"
}

// ParseScrollDirection maps a screen-file direction name ("vertical" or "horizontal") to its ScrollDirection.
func ParseScrollDirection(s string) (ScrollDirection, bool) {
	switch s {
	case "vertical":
		return Vertical, true
	case "horizontal":
		return Horizontal, true
	default:
		return Vertical, false
	}
}

// ScrollAlign controls where ScrollList.ScrollTo places the target item inside the viewport.
type ScrollAlign uint8

const (
	// ScrollNearest scrolls by the smallest distance needed to bring the item fully into view.
	ScrollNearest ScrollAlign = iota
	// ScrollStart aligns the item's leading edge with the start of the viewport.
	ScrollStart
	// ScrollCenter centers the item along the scroll axis of the viewport.
	ScrollCenter
	// ScrollEnd aligns the item's trailing edge with the end of the viewport.
	ScrollEnd
)

const (
	defaultScrollItemHeight float32 = 40
	defaultScrollItemWidth  float32 = 120
	defaultScrollOverscan           = 1
)

type scrollSlot struct {
	virtIdx    int
	logicalIdx int
	widget     Widget
	bounds     core.Bounds
}

// ScrollList is a virtualized scrolling list or grid with a recycling widget pool.
// Only items currently inside the viewport plus a small overscan margin are constructed
// via NewItem and bound via BindItem; as the list scrolls, off-screen item widgets are
// recycled and rebound to newly visible indices.
//
// ScrollList supports vertical and horizontal scrolling, multi-column grids (Columns),
// seamless looping carousels (Loop), pointer/touch dragging with inertia and edge bounce,
// mouse wheel / touchpad scrolling, strict viewport clipping, and keyboard/gamepad focus
// navigation through SpatialNavigator.
type ScrollList struct {
	// Direction selects vertical (default) or horizontal scrolling.
	Direction ScrollDirection
	// Columns is the number of items per cross-axis lane (<= 0 defaults to 1).
	// In Vertical mode, Columns is the number of columns per row; in Horizontal mode,
	// Columns is the number of rows per column.
	Columns int
	// ItemCount is the total number of logical items in the virtualized list.
	ItemCount int
	// ItemHeight is the height of each item in virtual points.
	// In Vertical mode, <= 0 defaults to 40. In Horizontal mode with Columns <= 1, <= 0 stretches to viewport height.
	ItemHeight float32
	// ItemWidth is the width of each item in virtual points.
	// In Horizontal mode, <= 0 defaults to ItemHeight (when > 0) or 120. In Vertical mode with Columns <= 1, <= 0 stretches to viewport width.
	ItemWidth float32
	// Spacing is the gap in virtual points between adjacent items along both main and cross axes.
	Spacing float32
	// Padding insets the clipped item viewport inside the list's bounds.
	Padding core.Edges
	// Overscan is the number of extra lines kept materialized before and after the visible viewport (<= 0 defaults to 1).
	Overscan int
	// Loop repeats items seamlessly around both ends for carousels.
	Loop bool
	// NewItem constructs one reusable item widget when the recycling pool needs another slot.
	NewItem func() Widget
	// BindItem populates recycled widget w with data for logical item index (0 <= index < ItemCount).
	BindItem func(w Widget, index int)
	// OnSelect is invoked when an item is clicked, tapped, or activated via keyboard/gamepad confirm.
	OnSelect func(index int)
	// Selected is the currently selected logical item index (-1 for none).
	Selected int
	// Disabled prevents pointer, wheel, and keyboard/gamepad interaction.
	Disabled bool
	// Variation names a Theme.Styles entry that styles this list in place of the theme's list style.
	Variation string
	// FocusOrder sets explicit focus traversal order (1-based; 0 uses document order).
	FocusOrder int
	// Width, Height, MinWidth, MinHeight, Flex, Align, and Hidden configure layout sizing and visibility.
	Width          float32
	Height         float32
	MinWidth       float32
	MinHeight      float32
	Flex           float32
	Align          Align
	Hidden         bool
	Nav            NavOverrides
	Background     core.Color
	Border         core.Color
	CornerRadius   float32 // 0 uses Theme.CornerRadius; < 0 uses square corners.
	DrawBackground func(*core.Drawing, core.Bounds)
	FrameDrawer    FrameDrawer
	NineSlice      *NineSlice
	Transform      Transform
	OnContextMenu  func(core.Point)
	PointerFilter  PointerFilter
	Tooltip        *Tooltip
	TooltipText    string
	Drag           *DragSource
	Drop           *DropTarget

	bounds   core.Bounds
	viewport core.Bounds
	theme    Theme
	hasTheme bool

	scrollOffset float32
	velocity     float32

	dragging       bool
	dragMoved      bool
	dragStartPos   core.Point
	dragLastPos    core.Point
	dragDtAccum    float32
	dragPressedIdx int

	focusedIndex  int
	hasFocusedIdx bool
	focusedChild  Widget
	attachedRoot  *Root
	steppingFocus bool

	hasPendingScroll bool
	pendingIndex     int
	pendingAlign     ScrollAlign
	dirty            bool

	active     []scrollSlot
	nextActive []scrollSlot
	pool       []Widget
	children   []Widget
}

// Bounds returns the list's laid-out rectangle.
func (s *ScrollList) Bounds() core.Bounds               { return s.bounds }
func (s *ScrollList) widgetTransform() *Transform       { return &s.Transform }
func (s *ScrollList) contextMenuFunc() func(core.Point) { return s.OnContextMenu }
func (s *ScrollList) focusOrder() int                   { return s.FocusOrder }

// ChildWidgets returns the currently materialized item widgets in visual order.
func (s *ScrollList) ChildWidgets() []Widget { return s.children }

func (s *ScrollList) spec() layoutSpec {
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

func (s *ScrollList) focusable() bool {
	if s.Disabled || s.Hidden {
		return false
	}
	return !s.hasFocusableChildren()
}

func (s *ScrollList) childWidgets() []Widget  { return s.children }
func (s *ScrollList) setBounds(r core.Bounds) { s.bounds = r }

func (s *ScrollList) childClipBounds() (core.Bounds, float32, bool) {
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

func (s *ScrollList) effectiveColumns() int {
	if s.Columns > 1 {
		return s.Columns
	}
	return 1
}

func (s *ScrollList) effectiveSpacing() float32 {
	if !isNonNegFinite32(s.Spacing) {
		return 0
	}
	return s.Spacing
}

func nonNegFinite32(v float32) float32 {
	if !isNonNegFinite32(v) {
		return 0
	}
	return v
}

func gcdInt(a, b int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	for b != 0 {
		a, b = b, a%b
	}
	if a == 0 {
		return 1
	}
	return a
}

func (s *ScrollList) effectiveOverscan() int {
	if s.Overscan > 0 {
		if s.Overscan > 64 {
			return 64
		}
		return s.Overscan
	}
	return defaultScrollOverscan
}

func (s *ScrollList) totalLines() int {
	if s.ItemCount <= 0 {
		return 0
	}
	cols := s.effectiveColumns()
	return (s.ItemCount-1)/cols + 1
}

// loopLines returns the number of lines in one seamless loop cycle so that
// loopLines * effectiveColumns() is an exact multiple of ItemCount (lcm(ItemCount, cols) / cols).
func (s *ScrollList) loopLines() int {
	if s.ItemCount <= 0 {
		return 0
	}
	cols := s.effectiveColumns()
	if cols <= 1 {
		return s.ItemCount
	}
	return s.ItemCount / gcdInt(s.ItemCount, cols)
}

func (s *ScrollList) viewportMain() float32 {
	if s.Direction == Horizontal {
		return float32(s.viewport.Size.Width)
	}
	return float32(s.viewport.Size.Height)
}

func (s *ScrollList) viewportCross() float32 {
	if s.Direction == Horizontal {
		return float32(s.viewport.Size.Height)
	}
	return float32(s.viewport.Size.Width)
}

func (s *ScrollList) itemSize() (itemW, itemH float32) {
	cols := s.effectiveColumns()
	spacing := s.effectiveSpacing()
	if s.Direction == Horizontal {
		if isPositiveFinite32(s.ItemWidth) {
			itemW = s.ItemWidth
		} else if isPositiveFinite32(s.ItemHeight) {
			itemW = s.ItemHeight
		} else {
			itemW = defaultScrollItemWidth
		}
		if isPositiveFinite32(s.ItemHeight) {
			itemH = s.ItemHeight
		} else {
			avail := max(0, float32(s.viewport.Size.Height)-float32(spacing*float32(cols-1)))
			itemH = avail / float32(cols)
		}
		return itemW, itemH
	}
	if isPositiveFinite32(s.ItemHeight) {
		itemH = s.ItemHeight
	} else {
		itemH = defaultScrollItemHeight
	}
	if isPositiveFinite32(s.ItemWidth) {
		itemW = s.ItemWidth
	} else {
		avail := max(0, float32(s.viewport.Size.Width)-float32(spacing*float32(cols-1)))
		itemW = avail / float32(cols)
	}
	return itemW, itemH
}

func (s *ScrollList) mainMetrics() (itemMain, stride float32) {
	iw, ih := s.itemSize()
	spacing := s.effectiveSpacing()
	if s.Direction == Horizontal {
		itemMain = iw
	} else {
		itemMain = ih
	}
	if !isPositiveFinite32(itemMain) || itemMain < 0.5 {
		itemMain = 1
	}
	stride = itemMain + spacing
	if !isPositiveFinite32(stride) {
		stride = itemMain
	}
	return itemMain, stride
}

func (s *ScrollList) loopSpan() float32 {
	lines := s.loopLines()
	if lines <= 0 {
		return 0
	}
	_, stride := s.mainMetrics()
	span := float32(lines) * stride
	if !isPositiveFinite32(span) {
		return 0
	}
	return span
}

// MaxScroll returns the maximum scroll offset in virtual points for a non-looping list (0 when content fits inside the viewport or when ItemCount <= 0).
func (s *ScrollList) MaxScroll() float32 {
	lines := s.totalLines()
	if lines <= 0 {
		return 0
	}
	itemMain, _ := s.mainMetrics()
	spacing := s.effectiveSpacing()
	contentMain := float64(float64(lines)*float64(itemMain)) + float64(float64(max(0, lines-1))*float64(spacing))
	maxS := contentMain - float64(s.viewportMain())
	if maxS <= 0 || math.IsNaN(maxS) {
		return 0
	}
	if maxS > math.MaxFloat32 {
		return math.MaxFloat32
	}
	return float32(maxS)
}

// ScrollOffset returns the current main-axis scroll offset in virtual points.
func (s *ScrollList) ScrollOffset() float32 { return s.scrollOffset }

// Velocity returns the current inertial scroll velocity in virtual points per second.
func (s *ScrollList) Velocity() float32 { return s.velocity }

// SetScrollOffset jumps directly to offset in virtual points, canceling any active inertia.
// Non-looping lists clamp to [0, MaxScroll()]; looping lists wrap modulo the total loop span.
// Non-finite values are ignored.
func (s *ScrollList) SetScrollOffset(offset float32) {
	if !isFinite32(offset) {
		return
	}
	s.velocity = 0
	s.hasPendingScroll = false
	if s.ItemCount <= 0 {
		s.scrollOffset = 0
		s.syncSlots()
		return
	}
	if s.Loop {
		s.scrollOffset = offset
		s.normalizeLoopOffset()
	} else {
		s.scrollOffset = clampf(offset, 0, s.MaxScroll())
	}
	s.syncSlots()
}

// ScrollBy shifts the scroll offset by delta virtual points (positive moves toward later items).
// Non-finite deltas are ignored.
func (s *ScrollList) ScrollBy(delta float32) {
	if !isFinite32(delta) || delta == 0 || s.ItemCount <= 0 {
		return
	}
	s.SetScrollOffset(s.scrollOffset + delta)
}

// ScrollTo scrolls so that logical item index is positioned according to align.
// Out-of-range indices clamp to [0, ItemCount-1] for non-looping lists and wrap modulo ItemCount for looping lists.
// Calling ScrollTo before the first Layout queues the jump to run as soon as bounds are known.
func (s *ScrollList) ScrollTo(index int, align ScrollAlign) {
	if s.ItemCount <= 0 {
		s.hasPendingScroll = false
		return
	}
	if s.Loop {
		index = modInt(index, s.ItemCount)
	} else {
		if index < 0 {
			index = 0
		}
		if index >= s.ItemCount {
			index = s.ItemCount - 1
		}
	}
	s.velocity = 0
	if s.viewportMain() <= 0 {
		s.hasPendingScroll = true
		s.pendingIndex = index
		s.pendingAlign = align
		return
	}
	s.hasPendingScroll = false
	s.applyScrollTo(index, align)
	s.syncSlots()
}

func (s *ScrollList) applyScrollTo(index int, align ScrollAlign) {
	cols := s.effectiveColumns()
	itemMain, stride := s.mainMetrics()
	viewMain := s.viewportMain()
	line := index / cols
	itemStart := float32(float32(line) * stride)
	itemEnd := itemStart + itemMain

	if s.Loop {
		span := s.loopSpan()
		if span <= 0 {
			s.scrollOffset = 0
			return
		}
		loopLines := s.loopLines()
		var target float32
		switch align {
		case ScrollStart:
			target = itemStart
		case ScrollCenter:
			target = itemStart + float32((itemMain-viewMain)/2)
		case ScrollEnd:
			target = itemEnd - viewMain
		default: // ScrollNearest
			// Pick the virtual copy of line closest to the current viewport center.
			viewCenter := float64(s.scrollOffset) + float64(float64(viewMain)/2)
			itemCenter := float64(itemStart) + float64(float64(itemMain)/2)
			k64 := math.Round((viewCenter - itemCenter) / float64(span))
			if math.IsNaN(k64) || math.IsInf(k64, 0) || math.Abs(k64) > 1e6 {
				target = itemStart
			} else {
				vLine := float64(line) + float64(k64*float64(loopLines))
				vStart := float32(vLine * float64(stride))
				vEnd := vStart + itemMain
				switch {
				case vStart < s.scrollOffset:
					target = vStart
				case vEnd > s.scrollOffset+viewMain:
					target = vEnd - viewMain
				default:
					return
				}
			}
		}
		s.scrollOffset = target
		s.normalizeLoopOffset()
		return
	}

	var target float32
	switch align {
	case ScrollStart:
		target = itemStart
	case ScrollCenter:
		target = itemStart + float32((itemMain-viewMain)/2)
	case ScrollEnd:
		target = itemEnd - viewMain
	default: // ScrollNearest
		switch {
		case itemStart < s.scrollOffset:
			target = itemStart
		case itemEnd > s.scrollOffset+viewMain:
			target = itemEnd - viewMain
		default:
			target = s.scrollOffset
		}
	}
	s.scrollOffset = clampf(target, 0, s.MaxScroll())
}

// Refresh marks all materialized item widgets dirty so BindItem is invoked again for every visible item.
// If the list has already been laid out, scroll bounds are reconciled and visible items are rebound immediately.
func (s *ScrollList) Refresh() {
	s.dirty = true
	if s.ItemCount <= 0 {
		s.resetEmptyState()
	} else if !s.dragging && s.viewportMain() > 0 {
		if s.Loop {
			s.normalizeLoopOffset()
		} else if s.velocity == 0 {
			s.scrollOffset = clampf(s.scrollOffset, 0, s.MaxScroll())
		}
	}
	if s.viewport.Size.Width > 0 && s.viewport.Size.Height > 0 {
		s.syncSlots()
	} else if s.ItemCount <= 0 {
		s.syncSlots()
	}
}

func (s *ScrollList) resetEmptyState() {
	s.scrollOffset = 0
	s.velocity = 0
	s.hasPendingScroll = false
	s.focusedIndex = -1
	s.hasFocusedIdx = false
	s.cancelDrag()
}

// Invalidate marks the list's items dirty so visible rows are rebound and laid out again.
func (s *ScrollList) Invalidate() {
	s.Refresh()
}

// Select sets Selected to index (clamped or wrapped when Loop is enabled) and invokes OnSelect.
// Returns false when the list is disabled or empty.
func (s *ScrollList) Select(index int) bool {
	if s.Disabled || s.ItemCount <= 0 {
		return false
	}
	if s.Loop {
		index = modInt(index, s.ItemCount)
	} else {
		if index < 0 {
			index = 0
		}
		if index >= s.ItemCount {
			index = s.ItemCount - 1
		}
	}
	s.Selected = index
	if s.OnSelect != nil {
		s.OnSelect(index)
	}
	return true
}

// FocusedIndex returns the logical index of the currently focused item, or -1 if none is focused.
func (s *ScrollList) FocusedIndex() int {
	if !s.hasFocusedIdx || s.ItemCount <= 0 || s.focusedIndex < 0 || s.focusedIndex >= s.ItemCount {
		return -1
	}
	return s.focusedIndex
}

// SetFocusedIndex sets the focused logical item index and scrolls it into view.
// Passing a negative index clears the focused item. Returns false when the list is disabled or empty.
func (s *ScrollList) SetFocusedIndex(index int) bool {
	if index < 0 {
		s.focusedIndex = -1
		s.hasFocusedIdx = false
		return true
	}
	if s.Disabled || s.ItemCount <= 0 {
		return false
	}
	if s.Loop {
		index = modInt(index, s.ItemCount)
	} else if index >= s.ItemCount {
		index = s.ItemCount - 1
	}
	s.focusedIndex = index
	s.hasFocusedIdx = true
	s.ScrollTo(index, ScrollNearest)
	return true
}

// VisibleRange returns the first and last logical indices of items currently intersecting the viewport,
// or (-1, -1) when empty or not laid out.
func (s *ScrollList) VisibleRange() (first, last int) {
	if s.ItemCount <= 0 || len(s.active) == 0 || s.viewport.Size.Width <= 0 || s.viewport.Size.Height <= 0 {
		return -1, -1
	}
	first, last = -1, -1
	for i := range s.active {
		if !boundsOverlap(s.active[i].bounds, s.viewport) {
			continue
		}
		idx := s.active[i].logicalIdx
		if first < 0 {
			first = idx
		}
		last = idx
	}
	return first, last
}

// ItemBounds returns the laid-out bounds of logical item index if currently materialized, or zero Bounds otherwise.
func (s *ScrollList) ItemBounds(index int) core.Bounds {
	if index < 0 || index >= s.ItemCount {
		return core.Bounds{}
	}
	// Prefer a slot intersecting the viewport (matters in Loop mode when the same item appears twice).
	var fallback core.Bounds
	for i := range s.active {
		if s.active[i].logicalIdx == index {
			if boundsOverlap(s.active[i].bounds, s.viewport) {
				return s.active[i].bounds
			}
			fallback = s.active[i].bounds
		}
	}
	return fallback
}

// ItemAt returns the logical index of the visible item containing p inside the clipped viewport, or -1 if none.
func (s *ScrollList) ItemAt(p core.Point) int {
	if s.ItemCount <= 0 || !s.viewport.Contains(p) {
		return -1
	}
	for i := len(s.active) - 1; i >= 0; i-- {
		if s.active[i].bounds.Contains(p) {
			return s.active[i].logicalIdx
		}
	}
	return -1
}

// ActiveCount returns the number of currently materialized item widgets (visible rows plus overscan).
func (s *ScrollList) ActiveCount() int { return len(s.active) }

// PoolCount returns the number of recycled item widgets waiting in the pool.
func (s *ScrollList) PoolCount() int { return len(s.pool) }

// OnWheel applies a mouse wheel or touchpad scroll event to the list.
// Following core.WheelEvent's convention, Delta moves the content (negative Delta.Y moves content up
// and increases vertical scroll offset; negative Delta.X moves content left and increases horizontal
// scroll offset). In Horizontal mode, Delta.Y is used as a fallback when Delta.X is zero.
func (s *ScrollList) OnWheel(ev core.WheelEvent) bool {
	if s.Disabled || s.Hidden || s.ItemCount <= 0 {
		return false
	}
	var delta float32
	if s.Direction == Horizontal {
		delta = float32(ev.Delta.X)
		if delta == 0 {
			delta = float32(ev.Delta.Y)
		}
	} else {
		delta = float32(ev.Delta.Y)
	}
	if !isFinite32(delta) {
		return false
	}

	var vel float32
	if ev.Phase == core.GestureEnded {
		if s.Direction == Horizontal {
			vel = float32(ev.Velocity.X)
			if vel == 0 {
				vel = float32(ev.Velocity.Y)
			}
		} else {
			vel = float32(ev.Velocity.Y)
		}
		if !isFinite32(vel) {
			vel = 0
		}
	}
	if delta == 0 && vel == 0 {
		return false
	}

	s.hasPendingScroll = false
	if delta != 0 {
		s.velocity = 0
		next := s.scrollOffset - delta
		if s.Loop {
			s.scrollOffset = next
			s.normalizeLoopOffset()
		} else {
			s.scrollOffset = clampf(next, 0, s.MaxScroll())
		}
		s.syncSlots()
	}
	if vel != 0 {
		s.velocity = clampf(-vel, -scrollMaxVelocity, scrollMaxVelocity)
	}
	return true
}

// Update advances drag inertia decay and edge-bounce physics by dt.
// Returns true if the scroll offset changed. Non-positive or non-finite durations are ignored.
func (s *ScrollList) Update(dt time.Duration) bool {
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
	if s.ItemCount <= 0 {
		s.velocity = 0
		if s.scrollOffset != 0 {
			s.scrollOffset = 0
			s.syncSlots()
			return true
		}
		return false
	}

	axis := scrollAxisPhysics{offset: s.scrollOffset, velocity: s.velocity}
	var wrapFn func()
	if s.Loop {
		wrapFn = func() {
			s.scrollOffset = axis.offset
			s.normalizeLoopOffset()
			axis.offset = s.scrollOffset
		}
	}
	changed := axis.step(dtSec, s.MaxScroll(), s.Loop, wrapFn)
	s.scrollOffset = axis.offset
	s.velocity = axis.velocity
	if changed {
		s.syncSlots()
		return true
	}
	return false
}

func (s *ScrollList) mainAxisCoord(p core.Point) float32 {
	if s.Direction == Horizontal {
		return float32(p.X)
	}
	return float32(p.Y)
}

func (s *ScrollList) beginDrag(localPt core.Point) {
	if !isFinite32(float32(localPt.X)) || !isFinite32(float32(localPt.Y)) {
		s.cancelDrag()
		return
	}
	s.dragging = true
	s.dragMoved = false
	s.dragStartPos = localPt
	s.dragLastPos = localPt
	s.dragDtAccum = 0
	s.velocity = 0
	s.dragPressedIdx = s.ItemAt(localPt)
}

func (s *ScrollList) updateDrag(localPt core.Point) bool {
	if !s.dragging || s.Disabled || s.ItemCount <= 0 {
		return false
	}
	if !isFinite32(float32(localPt.X)) || !isFinite32(float32(localPt.Y)) {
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

	deltaMain := s.mainAxisCoord(s.dragLastPos) - s.mainAxisCoord(localPt)
	s.dragLastPos = localPt
	if !isFinite32(deltaMain) || deltaMain == 0 {
		return true
	}

	dt := s.dragDtAccum
	s.dragDtAccum = 0
	s.hasPendingScroll = false
	axis := scrollAxisPhysics{offset: s.scrollOffset, velocity: s.velocity}
	axis.applyDragDelta(deltaMain, dt, s.MaxScroll(), s.Loop, true)
	s.scrollOffset = axis.offset
	s.velocity = axis.velocity
	if s.Loop {
		s.normalizeLoopOffset()
	}
	s.syncSlots()
	return true
}

func (s *ScrollList) endDrag(localPt core.Point) (wasDragged bool, tappedIdx int) {
	if !s.dragging {
		return false, -1
	}
	wasDragged = s.dragMoved
	pressedIdx := s.dragPressedIdx
	s.dragging = false
	s.dragMoved = false
	s.dragPressedIdx = -1

	if wasDragged {
		if s.dragDtAccum > scrollHoldResetSec {
			s.velocity = 0
		}
		return true, -1
	}
	s.velocity = 0
	idx := s.ItemAt(localPt)
	if idx >= 0 && (pressedIdx < 0 || pressedIdx == idx) {
		return false, idx
	}
	return false, -1
}

func (s *ScrollList) cancelDrag() {
	s.dragging = false
	s.dragMoved = false
	s.dragPressedIdx = -1
	s.dragDtAccum = 0
}

func (s *ScrollList) normalizeLoopOffset() {
	span := s.loopSpan()
	if !isPositiveFinite32(span) || !isFinite32(s.scrollOffset) {
		s.scrollOffset = 0
		return
	}
	span64 := float64(span)
	off64 := float64(s.scrollOffset)
	wraps64 := math.Floor(off64 / span64)
	if wraps64 == 0 {
		return
	}
	rem := math.Mod(off64, span64)
	if rem < 0 {
		rem += span64
	}
	if rem >= span64 || math.IsNaN(rem) || math.IsInf(rem, 0) {
		rem = 0
	}
	s.scrollOffset = float32(rem)
	if !isFinite32(s.scrollOffset) || s.scrollOffset < 0 || s.scrollOffset >= span {
		s.scrollOffset = 0
	}
	if len(s.active) == 0 {
		return
	}
	// Shift active slot virtual indices in lockstep when wraps fits safely without overflow;
	// for huge multi-million-revolution jumps, recycle all slots cleanly.
	cols := int64(s.effectiveColumns())
	cycleSlots := int64(s.loopLines()) * cols
	if math.Abs(wraps64) > 1e6 || cycleSlots <= 0 || cycleSlots > 1e9 {
		s.recycleAll()
		return
	}
	shift64 := int64(wraps64) * cycleSlots
	shift := int(shift64)
	if int64(shift) != shift64 {
		s.recycleAll()
		return
	}
	for i := range s.active {
		s.active[i].virtIdx -= shift
	}
}

func (s *ScrollList) measure(_ *Theme) core.Size {
	padX := nonNegFinite32(float32(s.Padding.Left)) + nonNegFinite32(float32(s.Padding.Right))
	padY := nonNegFinite32(float32(s.Padding.Top)) + nonNegFinite32(float32(s.Padding.Bottom))
	cols := s.effectiveColumns()
	spacing := s.effectiveSpacing()

	var prefW, prefH float32
	if s.Direction == Horizontal {
		itemW := s.ItemWidth
		if !isPositiveFinite32(itemW) {
			if isPositiveFinite32(s.ItemHeight) {
				itemW = s.ItemHeight
			} else {
				itemW = defaultScrollItemWidth
			}
		}
		itemH := s.ItemHeight
		if !isPositiveFinite32(itemH) {
			itemH = 64
		}
		prefW = max(float32(itemW*3)+float32(spacing*2), 240) + padX
		prefH = float32(float32(cols)*itemH) + float32(float32(max(0, cols-1))*spacing) + padY
	} else {
		itemH := s.ItemHeight
		if !isPositiveFinite32(itemH) {
			itemH = defaultScrollItemHeight
		}
		itemW := s.ItemWidth
		if !isPositiveFinite32(itemW) {
			itemW = 200
		}
		prefW = float32(float32(cols)*itemW) + float32(float32(max(0, cols-1))*spacing) + padX
		prefH = max(float32(itemH*4)+float32(spacing*3), 160) + padY
	}
	return applySizeConstraints(prefW, prefH, s.spec())
}

func (s *ScrollList) layout(bounds core.Bounds, theme *Theme) {
	s.bounds = bounds
	if theme != nil {
		s.theme = *theme
		s.hasTheme = true
	}
	padL := nonNegFinite32(float32(s.Padding.Left))
	padR := nonNegFinite32(float32(s.Padding.Right))
	padT := nonNegFinite32(float32(s.Padding.Top))
	padB := nonNegFinite32(float32(s.Padding.Bottom))
	bw := nonNegFinite32(float32(bounds.Size.Width))
	bh := nonNegFinite32(float32(bounds.Size.Height))
	bx := float32(bounds.Origin.X)
	by := float32(bounds.Origin.Y)
	if !isFinite32(bx) {
		bx = 0
	}
	if !isFinite32(by) {
		by = 0
	}
	s.viewport = core.Bounds{
		Origin: core.Point{
			X: core.Points(bx + padL),
			Y: core.Points(by + padT),
		},
		Size: core.Size{
			Width:  core.Points(max(0, bw-padL-padR)),
			Height: core.Points(max(0, bh-padT-padB)),
		},
	}

	if s.ItemCount <= 0 {
		s.resetEmptyState()
	} else if s.hasPendingScroll && s.viewportMain() > 0 {
		idx := s.pendingIndex
		align := s.pendingAlign
		s.hasPendingScroll = false
		if s.Loop {
			idx = modInt(idx, s.ItemCount)
		} else {
			if idx < 0 {
				idx = 0
			}
			if idx >= s.ItemCount {
				idx = s.ItemCount - 1
			}
		}
		s.applyScrollTo(idx, align)
	} else if !s.dragging {
		if s.Loop {
			s.normalizeLoopOffset()
		} else if s.velocity == 0 {
			s.scrollOffset = clampf(s.scrollOffset, 0, s.MaxScroll())
		}
	}
	s.syncSlots()
}

func (s *ScrollList) noteRecycledWidget(w Widget, staleFocus *bool) {
	if w == nil || s.steppingFocus {
		return
	}
	if s.focusedChild != nil && widgetContainsTarget(w, s.focusedChild) {
		*staleFocus = true
	}
	if r := s.attachedRoot; r != nil {
		if r.hovered != nil && widgetContainsTarget(w, r.hovered) {
			clearListHover(r.hovered)
			r.hovered = nil
		}
		if r.pressed != nil && widgetContainsTarget(w, r.pressed) {
			clearListPress(r.pressed)
			r.pressed = nil
		}
	}
}

func (s *ScrollList) flushRecycledFocus(staleFocus bool) {
	if staleFocus && !s.steppingFocus {
		old := s.focusedChild
		s.focusedChild = nil
		s.focusedIndex = -1
		s.hasFocusedIdx = false
		if r := s.attachedRoot; r != nil && old != nil && r.focused == old {
			r.ClearFocus()
		}
	}
	if s.hasFocusedIdx && (s.ItemCount <= 0 || s.focusedIndex < 0 || s.focusedIndex >= s.ItemCount) {
		s.focusedIndex = -1
		s.hasFocusedIdx = false
	}
}

func (s *ScrollList) recycleAll() {
	staleFocus := false
	for i := range s.active {
		if s.active[i].widget != nil {
			s.noteRecycledWidget(s.active[i].widget, &staleFocus)
			s.pool = append(s.pool, s.active[i].widget)
		}
	}
	s.active = s.active[:0]
	s.children = s.children[:0]
	s.flushRecycledFocus(staleFocus)
}

func (s *ScrollList) syncSlots() {
	if s.ItemCount <= 0 || s.NewItem == nil || s.viewport.Size.Width <= 0 || s.viewport.Size.Height <= 0 {
		s.recycleAll()
		s.dirty = false
		return
	}

	cols := s.effectiveColumns()
	spacing := s.effectiveSpacing()
	itemW, itemH := s.itemSize()
	_, stride := s.mainMetrics()
	viewMain := s.viewportMain()
	overscan := s.effectiveOverscan()
	totalLines := s.totalLines()

	firstLine := int(math.Floor(float64(s.scrollOffset)/float64(stride))) - overscan
	lastLine := int(math.Floor((float64(s.scrollOffset)+float64(viewMain))/float64(stride))) + overscan

	var firstVirt, lastVirt int
	if s.Loop {
		firstVirt = firstLine * cols
		lastVirt = (lastLine+1)*cols - 1
	} else {
		if firstLine < 0 {
			firstLine = 0
		}
		if lastLine >= totalLines {
			lastLine = totalLines - 1
		}
		if firstLine > lastLine {
			s.recycleAll()
			s.dirty = false
			return
		}
		firstVirt = firstLine * cols
		lastVirt = min(s.ItemCount-1, (lastLine+1)*cols-1)
	}

	staleFocus := false

	// Pass 1: recycle out-of-range slots into s.pool while compacting surviving slots in place.
	kept := 0
	for i := range s.active {
		sl := s.active[i]
		if sl.virtIdx < firstVirt || sl.virtIdx > lastVirt || sl.widget == nil {
			if sl.widget != nil {
				s.noteRecycledWidget(sl.widget, &staleFocus)
				s.pool = append(s.pool, sl.widget)
			}
			continue
		}
		s.active[kept] = sl
		kept++
	}
	s.active = s.active[:kept]

	// Pass 2: merge surviving sorted slots with [firstVirt, lastVirt] using a two-pointer scan (0 allocs).
	s.nextActive = s.nextActive[:0]
	ai := 0
	for v := firstVirt; v <= lastVirt; v++ {
		for ai < len(s.active) && s.active[ai].virtIdx < v {
			if s.active[ai].widget != nil {
				s.noteRecycledWidget(s.active[ai].widget, &staleFocus)
				s.pool = append(s.pool, s.active[ai].widget)
			}
			ai++
		}
		logical := v
		if s.Loop {
			logical = modInt(v, s.ItemCount)
		}
		if ai < len(s.active) && s.active[ai].virtIdx == v {
			slot := s.active[ai]
			ai++
			if slot.logicalIdx != logical {
				s.noteRecycledWidget(slot.widget, &staleFocus)
			}
			if s.dirty || slot.logicalIdx != logical {
				slot.logicalIdx = logical
				if s.BindItem != nil {
					s.BindItem(slot.widget, logical)
				}
			}
			s.nextActive = append(s.nextActive, slot)
			continue
		}

		var w Widget
		if n := len(s.pool); n > 0 {
			w = s.pool[n-1]
			s.pool[n-1] = nil
			s.pool = s.pool[:n-1]
		} else {
			w = s.NewItem()
		}
		if w == nil {
			continue
		}
		if s.BindItem != nil {
			s.BindItem(w, logical)
		}
		s.nextActive = append(s.nextActive, scrollSlot{
			virtIdx:    v,
			logicalIdx: logical,
			widget:     w,
		})
	}
	for ; ai < len(s.active); ai++ {
		if s.active[ai].widget != nil {
			s.noteRecycledWidget(s.active[ai].widget, &staleFocus)
			s.pool = append(s.pool, s.active[ai].widget)
		}
	}
	s.active, s.nextActive = s.nextActive, s.active
	s.dirty = false

	// Pass 3: compute each active slot's cell bounds and lay out its widget.
	thPtr := &s.theme
	if !s.hasTheme {
		th := DefaultTheme()
		thPtr = &th
	}
	vx := float32(s.viewport.Origin.X)
	vy := float32(s.viewport.Origin.Y)
	s.children = s.children[:0]
	for i := range s.active {
		v := s.active[i].virtIdx
		line := floorDiv(v, cols)
		lane := v - line*cols

		var x, y float32
		if s.Direction == Horizontal {
			x = vx + float32(float32(line)*stride) - s.scrollOffset
			y = vy + float32(float32(lane)*(itemH+spacing))
		} else {
			x = vx + float32(float32(lane)*(itemW+spacing))
			y = vy + float32(float32(line)*stride) - s.scrollOffset
		}
		cb := core.Bounds{
			Origin: core.Point{X: core.Points(x), Y: core.Points(y)},
			Size:   core.Size{Width: core.Points(max(0, itemW)), Height: core.Points(max(0, itemH))},
		}
		s.active[i].bounds = cb
		s.active[i].widget.layout(cb, thPtr)
		s.children = append(s.children, s.active[i].widget)
	}
	s.flushRecycledFocus(staleFocus)
}

func (s *ScrollList) draw(d *core.Drawing, theme *Theme, state WidgetState) {
	rect := s.bounds
	w, h := float32(rect.Size.Width), float32(rect.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	if drawCustomFrame(d, rect, state, s.DrawBackground, s.FrameDrawer, s.NineSlice, nil, nil) {
		return
	}
	if s.Background == 0 && s.Border == 0 {
		if box := theme.widgetStyle(StyleTypeList, s.Variation, state).box; box != nil {
			box.drawWithState(d, rect, state, theme)
			return
		}
	}
	x, y := float32(rect.Origin.X), float32(rect.Origin.Y)
	radius := resolveRadius(s.CornerRadius, theme.CornerRadius)
	shape := rectPath(x, y, w, h, radius)

	bg := s.Background
	if bg == 0 {
		bg = theme.PanelBackground
	}
	if bg != 0 && bg != core.Transparent {
		d.SetFillColor(bg).FillPath(shape, core.NonZero)
	}
	border := s.Border
	if border == 0 {
		border = theme.PanelBorder
	}
	if border != 0 && border != core.Transparent && theme.BorderWidth > 0 {
		d.SetStrokeColor(border).SetLineWidth(theme.BorderWidth).StrokePath(shape)
	}
}

func (s *ScrollList) drawClippedOverlay(d *core.Drawing, theme *Theme, state WidgetState) {
	if !state.Focused || state.Disabled {
		return
	}
	if s.ItemCount <= 0 {
		return
	}
	idx := s.FocusedIndex()
	if idx < 0 {
		return
	}
	rb := s.ItemBounds(idx)
	if rb.Size.Width <= 0 || rb.Size.Height <= 0 {
		return
	}
	if focusBox := theme.widgetStyle(StyleTypeList, s.Variation, state).focusBox; focusBox != nil {
		focusBox.drawWithState(d, rb, state, theme)
		return
	}
	radius := resolveRadius(0, theme.CornerRadius)
	drawFocusRing(d, rb, radius, theme)
}

func (s *ScrollList) drawOverlay(d *core.Drawing, theme *Theme, state WidgetState) {
	if state.Focused && !state.Disabled && (s.ItemCount <= 0 || s.FocusedIndex() < 0) {
		if focusBox := theme.widgetStyle(StyleTypeList, s.Variation, state).focusBox; focusBox != nil {
			focusBox.drawWithState(d, s.bounds, state, theme)
			return
		}
		radius := resolveRadius(s.CornerRadius, theme.CornerRadius)
		drawFocusRing(d, s.bounds, radius, theme)
	}
}

// --- Focus navigation helpers for Root and SpatialNavigator ---

func (s *ScrollList) hasFocusableChildren() bool {
	for i := range s.active {
		if widgetSubtreeHasFocusable(s.active[i].widget) {
			return true
		}
	}
	return false
}

func widgetSubtreeHasFocusable(w Widget) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	if w.focusable() {
		return true
	}
	for _, c := range w.childWidgets() {
		if widgetSubtreeHasFocusable(c) {
			return true
		}
	}
	return false
}

func widgetContainsTarget(root, target Widget) bool {
	if root == nil || target == nil {
		return false
	}
	if root == target {
		return true
	}
	for _, c := range root.childWidgets() {
		if widgetContainsTarget(c, target) {
			return true
		}
	}
	return false
}

func (s *ScrollList) slotForWidget(target Widget) (int, bool) {
	if target == nil {
		return -1, false
	}
	for i := range s.active {
		if widgetContainsTarget(s.active[i].widget, target) {
			return i, true
		}
	}
	return -1, false
}

func (s *ScrollList) collectVisibleFocusables(out *[]Widget) {
	if s.Disabled || s.Hidden {
		return
	}
	if !s.hasFocusableChildren() {
		*out = append(*out, s)
		return
	}
	startLen := len(*out)
	for i := range s.active {
		if !boundsOverlap(s.active[i].bounds, s.viewport) {
			continue
		}
		collectFocusables(s.active[i].widget, out)
	}
	// If all active slots were briefly scrolled out of view while still non-empty, fall back to collecting active slots.
	if len(*out) == startLen {
		for i := range s.active {
			collectFocusables(s.active[i].widget, out)
		}
	}
}

func (s *ScrollList) onReceiveFocus(fromEnd bool) {
	if s.ItemCount <= 0 {
		s.focusedIndex = -1
		s.hasFocusedIdx = false
		return
	}
	if s.hasFocusedIdx && s.focusedIndex >= 0 && s.focusedIndex < s.ItemCount {
		s.ScrollTo(s.focusedIndex, ScrollNearest)
		return
	}
	first, last := s.VisibleRange()
	idx := 0
	if fromEnd {
		if last >= 0 {
			idx = last
		} else {
			idx = s.ItemCount - 1
		}
	} else if first >= 0 {
		idx = first
	}
	s.focusedIndex = idx
	s.hasFocusedIdx = true
	s.ScrollTo(idx, ScrollNearest)
}

// nextLogicalIndex computes the target logical index when stepping from cur in direction (dx, dy).
// Returns (nextIdx, true) if navigation stays inside the ScrollList, or (-1, false) if it exits the list.
func (s *ScrollList) nextLogicalIndex(cur, dx, dy int) (int, bool) {
	if s.ItemCount <= 0 {
		return -1, false
	}
	cols := s.effectiveColumns()
	var mainStep, crossStep int
	if s.Direction == Horizontal {
		mainStep, crossStep = dx, dy
	} else {
		mainStep, crossStep = dy, dx
	}

	if crossStep != 0 {
		if cols <= 1 {
			return -1, false
		}
		line := cur / cols
		lane := cur % cols
		nextLane := lane + crossStep
		if nextLane < 0 || nextLane >= cols {
			return -1, false
		}
		next := line*cols + nextLane
		if next < 0 || next >= s.ItemCount {
			return -1, false
		}
		return next, true
	}

	if mainStep == 0 {
		return -1, false
	}
	next := cur + mainStep*cols
	if s.Loop {
		return modInt(next, s.ItemCount), true
	}
	if next < 0 {
		return -1, false
	}
	if next >= s.ItemCount {
		// In a multi-column grid, moving down from a column past the ragged final row lands on the last item if on an earlier row.
		if cols > 1 && mainStep > 0 && cur/cols < (s.ItemCount-1)/cols {
			return s.ItemCount - 1, true
		}
		return -1, false
	}
	return next, true
}

func (s *ScrollList) slotFocusableAt(logicalIdx, childOrdinal int) Widget {
	// Prefer a slot intersecting the viewport.
	var targetSlot *scrollSlot
	for i := range s.active {
		if s.active[i].logicalIdx == logicalIdx {
			targetSlot = &s.active[i]
			if boundsOverlap(s.active[i].bounds, s.viewport) {
				break
			}
		}
	}
	if targetSlot == nil {
		return nil
	}
	var list []Widget
	collectFocusables(targetSlot.widget, &list)
	if len(list) == 0 {
		return nil
	}
	if childOrdinal < 0 {
		childOrdinal = 0
	}
	if childOrdinal >= len(list) {
		childOrdinal = len(list) - 1
	}
	return list[childOrdinal]
}

// stepFocus advances focus inside s for direction (dx, dy) from currently focused widget cur.
// It returns (nextWidget, handled). When handled is true, s has already scrolled the target item into view.
func (s *ScrollList) stepFocus(cur Widget, dx, dy int) (Widget, bool) {
	if s.Disabled || s.Hidden || s.ItemCount <= 0 {
		return nil, false
	}

	// Case 1: cur is inside one of s's materialized item slots.
	if cur != s {
		slotIdx, ok := s.slotForWidget(cur)
		if !ok {
			return nil, false
		}
		slot := s.active[slotIdx]

		// First check for another focusable widget within the same item row in direction (dx, dy).
		var rowFocusables []Widget
		collectFocusables(slot.widget, &rowFocusables)
		curOrd := 0
		for i, fw := range rowFocusables {
			if fw == cur {
				curOrd = i
				break
			}
		}
		if len(rowFocusables) > 1 {
			if inRow := spatialFindNext(rowFocusables, curOrd, dx, dy, false); inRow >= 0 {
				nextTarget := rowFocusables[inRow]
				s.steppingFocus = true
				s.focusedIndex = slot.logicalIdx
				s.hasFocusedIdx = true
				s.ScrollTo(slot.logicalIdx, ScrollNearest)
				s.steppingFocus = false
				s.focusedChild = nextTarget
				return nextTarget, true
			}
		}

		nextIdx, inside := s.nextLogicalIndex(slot.logicalIdx, dx, dy)
		if !inside {
			return nil, false
		}
		s.steppingFocus = true
		s.focusedIndex = nextIdx
		s.hasFocusedIdx = true
		s.ScrollTo(nextIdx, ScrollNearest)
		s.steppingFocus = false
		target := s.slotFocusableAt(nextIdx, curOrd)
		if target == nil {
			s.focusedChild = nil
			return s, true
		}
		s.focusedChild = target
		return target, true
	}

	// Case 2: s itself holds focus (non-focusable item templates).
	curIdx := s.FocusedIndex()
	if curIdx < 0 {
		s.onReceiveFocus(dy < 0 || (dy == 0 && dx < 0))
		return s, s.FocusedIndex() >= 0
	}
	nextIdx, inside := s.nextLogicalIndex(curIdx, dx, dy)
	if !inside {
		return nil, false
	}
	s.focusedIndex = nextIdx
	s.hasFocusedIdx = true
	s.ScrollTo(nextIdx, ScrollNearest)
	return s, true
}

func modInt(a, m int) int {
	if m <= 0 {
		return 0
	}
	r := a % m
	if r < 0 {
		r += m
	}
	return r
}

func floorDiv(a, b int) int {
	q := a / b
	if a < 0 && a%b != 0 {
		q--
	}
	return q
}

func findScrollListFor(root, target Widget) *ScrollList {
	if root == nil || target == nil {
		return nil
	}
	if sl, ok := root.(*ScrollList); ok {
		if target == sl {
			return sl
		}
		if _, found := sl.slotForWidget(target); found {
			return sl
		}
	}
	for _, c := range root.childWidgets() {
		if sl := findScrollListFor(c, target); sl != nil {
			return sl
		}
	}
	return nil
}

func scrollListAt(w Widget, p core.Point) (*ScrollList, core.Point) {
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
			// Outside clipped children; still check self below if bounds contain local.
			if sl, isSL := w.(*ScrollList); isSL && !sl.Disabled && sl.PointerFilter != PointerIgnore && sl.bounds.Contains(local) {
				return sl, local
			}
			return nil, core.Point{}
		}
	}
	children := w.childWidgets()
	for i := len(children) - 1; i >= 0; i-- {
		if sl, pt := scrollListAt(children[i], local); sl != nil {
			return sl, pt
		}
	}
	if sl, ok := w.(*ScrollList); ok && !sl.Disabled && sl.PointerFilter != PointerIgnore && sl.bounds.Contains(local) {
		return sl, local
	}
	return nil, core.Point{}
}

func updateScrollLists(w Widget, dt time.Duration) bool {
	if w == nil || w.spec().Hidden {
		return false
	}
	changed := false
	if sl, ok := w.(*ScrollList); ok {
		if sl.Update(dt) {
			changed = true
		}
	}
	for _, c := range w.childWidgets() {
		if updateScrollLists(c, dt) {
			changed = true
		}
	}
	return changed
}

func clearFocusedChildInScrollLists(w, prev Widget) {
	if w == nil || prev == nil {
		return
	}
	if sl, ok := w.(*ScrollList); ok {
		if sl.focusedChild == prev {
			sl.focusedChild = nil
		}
	}
	for _, c := range w.childWidgets() {
		clearFocusedChildInScrollLists(c, prev)
	}
}

package gamewidget_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestScrollListVirtualization10000Items(t *testing.T) {
	const (
		totalItems = 10000
		itemH      = float32(64)
		viewW      = float32(380)
		viewH      = float32(473)
	)
	newCalls := 0
	bindCalls := 0
	boundByWidget := make(map[*gamewidget.Label]int)

	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  totalItems,
		ItemHeight: itemH,
		Width:      viewW,
		Height:     viewH,
		NewItem: func() gamewidget.Widget {
			newCalls++
			return &gamewidget.Label{}
		},
		BindItem: func(w gamewidget.Widget, index int) {
			bindCalls++
			lbl := w.(*gamewidget.Label)
			lbl.Text = fmt.Sprintf("Mail #%d", index)
			boundByWidget[lbl] = index
		},
	}
	root := gamewidget.NewRoot(list)
	bounds := core.Bounds{Size: core.Size{Width: core.Points(viewW), Height: core.Points(viewH)}}
	root.Layout(bounds)

	// 473 / 64 = 7.39 -> rows 0..7 visible (8 rows) + 1 overscan below = 9 materialized.
	if newCalls < 8 || newCalls > 12 {
		t.Fatalf("expected ~9-11 initial NewItem calls for 10,000 items, got %d", newCalls)
	}
	if bindCalls != newCalls {
		t.Fatalf("expected initial BindItem (%d) == NewItem (%d)", bindCalls, newCalls)
	}
	first, last := list.VisibleRange()
	if first != 0 || last != 7 {
		t.Fatalf("initial VisibleRange = (%d, %d), want (0, 7)", first, last)
	}

	// Scroll down by 10 pixels (same visible rows; overscan already covers row 8 -> 0 new widgets, 0 rebinds!).
	prevNew, prevBind := newCalls, bindCalls
	list.SetScrollOffset(10)
	if newCalls != prevNew {
		t.Fatalf("small scroll allocated new widgets: %d -> %d", prevNew, newCalls)
	}
	if bindCalls != prevBind {
		t.Fatalf("small scroll rebound already-materialized rows: %d -> %d", prevBind, bindCalls)
	}

	// Scroll steadily through 200 rows: widgets must be recycled, never growing with distance scrolled.
	for step := range 200 {
		list.SetScrollOffset(float32(step+1) * itemH)
	}
	if newCalls > 14 {
		t.Fatalf("scrolling 200 rows constructed %d widgets; expected bounded recycling pool <= 14", newCalls)
	}
	if bindCalls > 250 {
		t.Fatalf("scrolling 200 rows called BindItem %d times; expected ~1 bind per newly revealed row", bindCalls)
	}

	// Jump far down the list to item 499 centered.
	list.ScrollTo(499, gamewidget.ScrollCenter)
	if newCalls > 16 {
		t.Fatalf("ScrollTo(499) grew pool too much: newCalls=%d", newCalls)
	}
	b499 := list.ItemBounds(499)
	if b499.Size.Height != core.Points(itemH) {
		t.Fatalf("ItemBounds(499) height = %v, want %v", b499.Size.Height, itemH)
	}
	centerY := float32(b499.Origin.Y) + float32(b499.Size.Height)/2
	if !(math.Abs(float64(centerY-viewH/2)) <= 1.0) {
		t.Fatalf("ScrollTo(499, ScrollCenter) placed row center at %.2f, want ~%.2f", centerY, viewH/2)
	}

	// Jump to the very last item (9999).
	list.ScrollTo(totalItems-1, gamewidget.ScrollEnd)
	first, last = list.VisibleRange()
	if last != totalItems-1 {
		t.Fatalf("after ScrollTo(last, ScrollEnd), VisibleRange = (%d, %d), want last=%d", first, last, totalItems-1)
	}
	if list.ActiveCount() > 12 {
		t.Fatalf("ActiveCount at end = %d, want <= 12", list.ActiveCount())
	}
	if newCalls > 16 {
		t.Fatalf("total NewItem across 10,000-item jumps = %d, want <= 16", newCalls)
	}
}

func TestScrollListDragInertiaAndEdgeBounce(t *testing.T) {
	clickedButtons := []int{}
	selectedRows := []int{}

	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  100,
		ItemHeight: 50,
		Width:      300,
		Height:     250,
		NewItem: func() gamewidget.Widget {
			return &gamewidget.Button{}
		},
		BindItem: func(w gamewidget.Widget, index int) {
			btn := w.(*gamewidget.Button)
			btn.Text = fmt.Sprintf("Row %d", index)
			idx := index
			btn.OnClick = func() { clickedButtons = append(clickedButtons, idx) }
		},
		OnSelect: func(index int) {
			selectedRows = append(selectedRows, index)
		},
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 250}})

	// 1. Tap row 1 without dragging -> activates row 1 button and OnSelect(1).
	if !root.OnPointerDown(core.Point{X: 150, Y: 75}) {
		t.Fatal("OnPointerDown inside row 1 returned false")
	}
	if !root.OnPointerUp(core.Point{X: 150, Y: 76}) {
		t.Fatal("OnPointerUp inside row 1 returned false")
	}
	if len(clickedButtons) != 1 || clickedButtons[0] != 1 {
		t.Fatalf("expected button click on row 1, got %v", clickedButtons)
	}
	if len(selectedRows) != 1 || selectedRows[0] != 1 {
		t.Fatalf("expected OnSelect(1), got %v", selectedRows)
	}

	// 2. Drag upward (scroll down) past drag slop -> scrolls list, cancels button click, and leaves fling velocity.
	clickedButtons = nil
	selectedRows = nil
	root.OnPointerDown(core.Point{X: 150, Y: 200})
	root.Update(16 * time.Millisecond)
	root.OnPointerMove(core.Point{X: 150, Y: 160})
	root.Update(16 * time.Millisecond)
	root.OnPointerMove(core.Point{X: 150, Y: 100})
	root.OnPointerUp(core.Point{X: 150, Y: 100})

	if len(clickedButtons) != 0 || len(selectedRows) != 0 {
		t.Fatalf("drag must not trigger click/select: clicks=%v selects=%v", clickedButtons, selectedRows)
	}
	afterDrag := list.ScrollOffset()
	if !(afterDrag >= 90) {
		t.Fatalf("expected scroll offset >= 90 after upward drag, got %.2f", afterDrag)
	}
	if !(list.Velocity() > 0) {
		t.Fatalf("expected positive inertia velocity after upward fling, got %.2f", list.Velocity())
	}

	// Advance physics: inertia must carry scroll offset further and eventually come to rest.
	movedSteps := 0
	for range 120 {
		if root.Update(16 * time.Millisecond) {
			movedSteps++
		}
	}
	if movedSteps < 5 {
		t.Fatalf("expected smooth multi-frame inertia, got only %d moving steps", movedSteps)
	}
	if !(list.ScrollOffset() > afterDrag+20) {
		t.Fatalf("expected inertia to carry offset past %.2f, got %.2f", afterDrag+20, list.ScrollOffset())
	}
	if list.Velocity() != 0 {
		t.Fatalf("expected inertia to settle to velocity 0, got %.2f", list.Velocity())
	}

	// 3. Edge bounce at top: pull down past 0, then release -> springs cleanly back to 0.
	list.SetScrollOffset(0)
	root.OnPointerDown(core.Point{X: 150, Y: 40})
	root.Update(16 * time.Millisecond)
	root.OnPointerMove(core.Point{X: 150, Y: 140})
	if !(list.ScrollOffset() < 0) {
		t.Fatalf("expected negative rubber-band overscroll when pulling past top, got %.2f", list.ScrollOffset())
	}
	// Rubber-band resistance must keep overscroll strictly smaller than drag distance (100 pt).
	if !(list.ScrollOffset() >= -80) {
		t.Fatalf("expected rubber-band resistance, got overscroll %.2f", list.ScrollOffset())
	}
	root.OnPointerUp(core.Point{X: 150, Y: 140})
	for range 90 {
		root.Update(16 * time.Millisecond)
	}
	if list.ScrollOffset() != 0 || list.Velocity() != 0 {
		t.Fatalf("expected top edge bounce to settle at 0, got offset=%.3f vel=%.3f", list.ScrollOffset(), list.Velocity())
	}

	// 4. Edge bounce at bottom: pull up past MaxScroll, then release -> springs cleanly back to MaxScroll.
	maxS := list.MaxScroll()
	list.SetScrollOffset(maxS)
	root.OnPointerDown(core.Point{X: 150, Y: 220})
	root.Update(16 * time.Millisecond)
	root.OnPointerMove(core.Point{X: 150, Y: 100})
	if !(list.ScrollOffset() > maxS) {
		t.Fatalf("expected positive overscroll past MaxScroll (%.2f), got %.2f", maxS, list.ScrollOffset())
	}
	root.OnPointerUp(core.Point{X: 150, Y: 100})
	for range 90 {
		root.Update(16 * time.Millisecond)
	}
	if !(math.Abs(float64(list.ScrollOffset()-maxS)) <= 0.01) || list.Velocity() != 0 {
		t.Fatalf("expected bottom edge bounce to settle at %.2f, got offset=%.3f vel=%.3f", maxS, list.ScrollOffset(), list.Velocity())
	}
}

func TestScrollListWheelAndClipping(t *testing.T) {
	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  50,
		ItemHeight: 40,
		Width:      240,
		Height:     160,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem: func(w gamewidget.Widget, i int) {
			w.(*gamewidget.Label).Text = fmt.Sprintf("Item %d", i)
		},
	}
	root := gamewidget.NewRoot(list)
	bounds := core.Bounds{Origin: core.Point{X: 20, Y: 30}, Size: core.Size{Width: 240, Height: 160}}
	root.Layout(bounds)

	// Negative Delta.Y moves content up -> scrolls down (increases ScrollOffset).
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 100, Y: 100}, Delta: core.Point{Y: -80}}) {
		t.Fatal("OnWheel inside ScrollList returned false")
	}
	if list.ScrollOffset() != 80 {
		t.Fatalf("after wheel -80, ScrollOffset = %.2f, want 80", list.ScrollOffset())
	}
	// Wheel outside list bounds must not scroll.
	if root.OnWheel(core.WheelEvent{Position: core.Point{X: 5, Y: 5}, Delta: core.Point{Y: -80}}) {
		t.Fatal("OnWheel outside ScrollList should return false")
	}
	if list.ScrollOffset() != 80 {
		t.Fatalf("ScrollOffset changed after outside wheel: %.2f", list.ScrollOffset())
	}
	// Wheel up clamps at 0.
	root.OnWheel(core.WheelEvent{Position: core.Point{X: 100, Y: 100}, Delta: core.Point{Y: 500}})
	if list.ScrollOffset() != 0 {
		t.Fatalf("wheel up should clamp at 0, got %.2f", list.ScrollOffset())
	}

	// Verify Draw clips child rows inside a Save / ClipPath / Restore pair.
	d := core.NewDrawing(nil)
	root.Draw(d, bounds)
	ops := d.Ops
	clipSeen := false
	restoreAfterClip := false
	for _, op := range ops {
		switch op.Kind {
		case core.DrawClip:
			clipSeen = true
		case core.DrawRestore:
			if clipSeen {
				restoreAfterClip = true
			}
		}
	}
	if !clipSeen || !restoreAfterClip {
		t.Fatalf("ScrollList Draw must bracket children with Clip/Restore: clip=%v restore=%v", clipSeen, restoreAfterClip)
	}

	// Verify overscan rows outside clipped viewport are not hit-tested.
	list.SetScrollOffset(20)
	if idx := list.ItemAt(core.Point{X: 100, Y: 25}); idx != -1 {
		t.Fatalf("ItemAt above viewport returned %d, want -1", idx)
	}
	if idx := list.ItemAt(core.Point{X: 100, Y: 195}); idx != -1 {
		t.Fatalf("ItemAt below viewport returned %d, want -1", idx)
	}
}

func TestScrollListScrollToAlignmentsAndGuards(t *testing.T) {
	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  40,
		ItemHeight: 50,
		Spacing:    10,
		Width:      200,
		Height:     200,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("%d", i) },
	}
	// ScrollTo called BEFORE initial Layout must take effect once laid out.
	list.ScrollTo(10, gamewidget.ScrollStart)

	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	// Stride = 60, item 10 starts at 600.
	if list.ScrollOffset() != 600 {
		t.Fatalf("pending ScrollTo(10, ScrollStart) = %.2f, want 600", list.ScrollOffset())
	}

	// ScrollCenter: item 10 [600..650] centered in 200pt viewport -> offset 600 + (50-200)/2 = 525.
	list.ScrollTo(10, gamewidget.ScrollCenter)
	if list.ScrollOffset() != 525 {
		t.Fatalf("ScrollTo(10, ScrollCenter) = %.2f, want 525", list.ScrollOffset())
	}

	// ScrollEnd: item 10 [600..650] aligned to bottom -> offset 650 - 200 = 450.
	list.ScrollTo(10, gamewidget.ScrollEnd)
	if list.ScrollOffset() != 450 {
		t.Fatalf("ScrollTo(10, ScrollEnd) = %.2f, want 450", list.ScrollOffset())
	}

	// ScrollNearest when already fully visible -> does not change offset.
	list.ScrollTo(10, gamewidget.ScrollNearest)
	if list.ScrollOffset() != 450 {
		t.Fatalf("ScrollNearest on visible item changed offset to %.2f, want 450", list.ScrollOffset())
	}
	// ScrollNearest on item below viewport -> aligns trailing edge.
	list.ScrollTo(12, gamewidget.ScrollNearest)
	// Item 12 ends at 12*60 + 50 = 770 -> offset 770 - 200 = 570.
	if list.ScrollOffset() != 570 {
		t.Fatalf("ScrollNearest on below item = %.2f, want 570", list.ScrollOffset())
	}
	// ScrollNearest on item above viewport -> aligns leading edge.
	list.ScrollTo(5, gamewidget.ScrollNearest)
	if list.ScrollOffset() != 300 {
		t.Fatalf("ScrollNearest on above item = %.2f, want 300", list.ScrollOffset())
	}

	// Out-of-bounds ScrollTo clamps cleanly.
	list.ScrollTo(-99, gamewidget.ScrollStart)
	if list.ScrollOffset() != 0 {
		t.Fatalf("ScrollTo(-99) = %.2f, want 0", list.ScrollOffset())
	}
	list.ScrollTo(9999, gamewidget.ScrollEnd)
	if list.ScrollOffset() != list.MaxScroll() {
		t.Fatalf("ScrollTo(9999) = %.2f, want MaxScroll %.2f", list.ScrollOffset(), list.MaxScroll())
	}

	// NaN / Inf guards.
	before := list.ScrollOffset()
	list.SetScrollOffset(float32(math.NaN()))
	list.SetScrollOffset(float32(math.Inf(1)))
	list.ScrollBy(float32(math.NaN()))
	list.ScrollBy(float32(math.Inf(-1)))
	list.OnWheel(core.WheelEvent{Delta: core.Point{Y: core.Points(math.NaN())}})
	list.Update(-5 * time.Millisecond)
	if list.ScrollOffset() != before || math.IsNaN(float64(list.ScrollOffset())) {
		t.Fatalf("non-finite inputs corrupted ScrollOffset: %.2f (want %.2f)", list.ScrollOffset(), before)
	}

	// ItemCount == 0 safety.
	empty := &gamewidget.ScrollList{
		ItemCount:  0,
		ItemHeight: 40,
		Width:      200,
		Height:     200,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
	}
	emptyRoot := gamewidget.NewRoot(empty)
	emptyRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	empty.ScrollTo(0, gamewidget.ScrollCenter)
	empty.SetScrollOffset(100)
	empty.ScrollBy(50)
	if empty.Select(0) {
		t.Fatal("Select on empty list should return false")
	}
	if empty.OnWheel(core.WheelEvent{Delta: core.Point{Y: -40}}) {
		t.Fatal("OnWheel on empty list should return false")
	}
	if empty.Update(16 * time.Millisecond) {
		t.Fatal("Update on empty list should return false")
	}
	if f, l := empty.VisibleRange(); f != -1 || l != -1 {
		t.Fatalf("empty VisibleRange = (%d, %d), want (-1, -1)", f, l)
	}
}

func TestScrollListLoopCarouselHorizontalAndVertical(t *testing.T) {
	newCalls := 0
	carousel := &gamewidget.ScrollList{
		Direction: gamewidget.Horizontal,
		ItemCount: 5,
		ItemWidth: 100,
		Spacing:   10,
		Loop:      true,
		Width:     320,
		Height:    120,
		NewItem: func() gamewidget.Widget {
			newCalls++
			return &gamewidget.Label{}
		},
		BindItem: func(w gamewidget.Widget, i int) {
			w.(*gamewidget.Label).Text = fmt.Sprintf("Card %d", i)
		},
	}
	root := gamewidget.NewRoot(carousel)
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 120}})

	// Stride = 110, 5 items -> loopSpan = 550.
	// Scroll across the wrap seam (offset = 440 -> item 4 at x=0, item 0 at x=110, item 1 at x=220).
	carousel.SetScrollOffset(440)
	b4 := carousel.ItemBounds(4)
	b0 := carousel.ItemBounds(0)
	b1 := carousel.ItemBounds(1)
	if float32(b4.Origin.X) != 0 || float32(b0.Origin.X) != 110 || float32(b1.Origin.X) != 220 {
		t.Fatalf("wrap seam positions: item4=%.1f item0=%.1f item1=%.1f, want 0, 110, 220",
			b4.Origin.X, b0.Origin.X, b1.Origin.X)
	}

	// Scroll forward past loopSpan (440 + 165 = 605 -> wraps cleanly to 55).
	carousel.ScrollBy(165)
	if !(math.Abs(float64(carousel.ScrollOffset()-55)) <= 0.01) {
		t.Fatalf("expected wrapped offset 55, got %.2f", carousel.ScrollOffset())
	}

	// Scroll backward past 0 (55 - 110 = -55 -> wraps cleanly to 495).
	carousel.ScrollBy(-110)
	if !(math.Abs(float64(carousel.ScrollOffset()-495)) <= 0.01) {
		t.Fatalf("expected backward-wrapped offset 495, got %.2f", carousel.ScrollOffset())
	}

	// Wheel fallback on horizontal carousel (Delta.Y when Delta.X == 0).
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 100, Y: 60}, Delta: core.Point{Y: -55}}) {
		t.Fatal("horizontal carousel should handle vertical wheel fallback")
	}
	if !(math.Abs(float64(carousel.ScrollOffset()-0)) <= 0.01) {
		t.Fatalf("expected wheel wrap to 0, got %.2f", carousel.ScrollOffset())
	}

	// Spin 50 full revolutions: recycling pool stays bounded.
	for range 250 {
		carousel.ScrollBy(110)
	}
	if newCalls > 10 {
		t.Fatalf("loop carousel constructed %d widgets over 50 revolutions, want <= 10", newCalls)
	}
}

func TestScrollListGridColumnsAndSpatialNavigation(t *testing.T) {
	selected := -1
	grid := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		Columns:    3,
		ItemCount:  30,
		ItemHeight: 60,
		Spacing:    10,
		Width:      320, // 3 cols -> (320 - 20) / 3 = 100 per col
		Height:     130, // 2 rows visible (60 + 10 + 60 = 130)
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("Cell %d", i) },
		OnSelect:   func(i int) { selected = i },
	}
	topBtn := &gamewidget.Button{Text: "Filter", Height: 30}
	bottomBtn := &gamewidget.Button{Text: "Close", Height: 30}
	vbox := &gamewidget.VBox{
		Spacing:  8,
		Children: []gamewidget.Widget{topBtn, grid, bottomBtn},
	}
	root := gamewidget.NewRoot(vbox)
	root.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 240}})
	nav := gamewidget.NewSpatialNavigator(root)
	nav.WrapAround = false

	// Check 3-column cell layout on row 0.
	c0, c1, c2 := grid.ItemBounds(0), grid.ItemBounds(1), grid.ItemBounds(2)
	if !(math.Abs(float64(c0.Size.Width-100)) <= 0.1) || !(math.Abs(float64(c1.Origin.X-110)) <= 0.1) || !(math.Abs(float64(c2.Origin.X-220)) <= 0.1) {
		t.Fatalf("grid row 0 layout unexpected: c0=%+v c1=%+v c2=%+v", c0, c1, c2)
	}

	// Start focus on topBtn, move down into ScrollList -> item 0 focused.
	nav.SetFocus(topBtn)
	if !nav.HandleAction(gamewidget.NavDown) || root.Focused() != grid || grid.FocusedIndex() != 0 {
		t.Fatalf("NavDown from topBtn should focus grid item 0, got focused=%T idx=%d", root.Focused(), grid.FocusedIndex())
	}

	// NavRight moves across columns: 0 -> 1 -> 2.
	nav.HandleAction(gamewidget.NavRight)
	if grid.FocusedIndex() != 1 {
		t.Fatalf("NavRight expected index 1, got %d", grid.FocusedIndex())
	}
	nav.HandleAction(gamewidget.NavRight)
	if grid.FocusedIndex() != 2 {
		t.Fatalf("NavRight expected index 2, got %d", grid.FocusedIndex())
	}

	// NavDown moves row by row in col 2: 2 -> 5 -> 8 -> 11 -> scrolls newly focused rows into view!
	for _, wantIdx := range []int{5, 8, 11, 14} {
		if !nav.HandleAction(gamewidget.NavDown) {
			t.Fatalf("NavDown to %d returned false", wantIdx)
		}
		if grid.FocusedIndex() != wantIdx {
			t.Fatalf("expected FocusedIndex %d, got %d", wantIdx, grid.FocusedIndex())
		}
		rb := grid.ItemBounds(wantIdx)
		if !(rb.Size.Height > 0) || !(rb.Origin.Y >= grid.Bounds().Origin.Y) || !(rb.Origin.Y+rb.Size.Height <= grid.Bounds().Origin.Y+grid.Bounds().Size.Height+0.5) {
			t.Fatalf("focused item %d (%+v) was not scrolled into grid bounds (%+v)", wantIdx, rb, grid.Bounds())
		}
	}
	if !(grid.ScrollOffset() > 0) {
		t.Fatalf("expected grid to scroll when moving focus to row 4, offset=%.2f", grid.ScrollOffset())
	}

	// Confirm triggers OnSelect(14).
	if !nav.HandleAction(gamewidget.NavConfirm) || selected != 14 || grid.Selected != 14 {
		t.Fatalf("NavConfirm expected selected=14, got selected=%d grid.Selected=%d", selected, grid.Selected)
	}

	// Move to last row (index 29) and press NavDown -> focus leaves grid to bottomBtn.
	grid.SetFocusedIndex(29)
	if !nav.HandleAction(gamewidget.NavDown) || root.Focused() != bottomBtn {
		t.Fatalf("NavDown at last row should move focus to bottomBtn, got %T", root.Focused())
	}

	// Move back up to topBtn from item 0.
	nav.SetFocus(grid)
	grid.SetFocusedIndex(0)
	if !nav.HandleAction(gamewidget.NavUp) || root.Focused() != topBtn {
		t.Fatalf("NavUp at row 0 should move focus to topBtn, got %T", root.Focused())
	}
}

func TestScrollListSpatialNavigationWithFocusableRowWidgetsAndLoop(t *testing.T) {
	selected := -1
	clicked := -1
	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  20,
		ItemHeight: 40,
		Width:      260,
		Height:     120, // 3 rows visible
		NewItem:    func() gamewidget.Widget { return &gamewidget.Button{} },
		BindItem: func(w gamewidget.Widget, i int) {
			btn := w.(*gamewidget.Button)
			btn.Text = fmt.Sprintf("Action %d", i)
			idx := i
			btn.OnClick = func() { clicked = idx }
		},
		OnSelect: func(i int) { selected = i },
	}
	topBtn := &gamewidget.Button{Text: "Header", Height: 30}
	bottomBtn := &gamewidget.Button{Text: "Footer", Height: 30}
	root := gamewidget.NewRoot(&gamewidget.VBox{Spacing: 8, Children: []gamewidget.Widget{topBtn, list, bottomBtn}})
	root.Layout(core.Bounds{Size: core.Size{Width: 260, Height: 220}})
	nav := gamewidget.NewSpatialNavigator(root)
	nav.WrapAround = false

	// Enter list from topBtn -> focuses row 0's Button.
	nav.SetFocus(topBtn)
	if !nav.HandleAction(gamewidget.NavDown) {
		t.Fatal("NavDown into focusable-row ScrollList failed")
	}
	if list.FocusedIndex() != 0 {
		t.Fatalf("expected FocusedIndex 0, got %d", list.FocusedIndex())
	}

	// Step down 6 times (past visible 3 rows) -> scrolls and focuses row 6's recycled Button!
	for i := 1; i <= 6; i++ {
		if !nav.HandleAction(gamewidget.NavDown) {
			t.Fatalf("NavDown step %d failed", i)
		}
		if list.FocusedIndex() != i {
			t.Fatalf("step %d: FocusedIndex = %d, want %d", i, list.FocusedIndex(), i)
		}
	}
	if !(list.ScrollOffset() >= 160-0.5) {
		t.Fatalf("expected list to scroll row 6 into view (offset >= 160), got %.2f", list.ScrollOffset())
	}
	if !nav.HandleAction(gamewidget.NavConfirm) {
		t.Fatal("NavConfirm on focused row button returned false")
	}
	if clicked != 6 || selected != 6 {
		t.Fatalf("expected clicked=6 and selected=6, got clicked=%d selected=%d", clicked, selected)
	}

	// Test Loop: true wraps focus seamlessly from last item to item 0.
	loopList := &gamewidget.ScrollList{
		Direction: gamewidget.Horizontal,
		ItemCount: 4,
		ItemWidth: 80,
		Loop:      true,
		Width:     240,
		Height:    80,
		NewItem:   func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:  func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("H%d", i) },
	}
	loopRoot := gamewidget.NewRoot(loopList)
	loopRoot.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 80}})
	loopNav := gamewidget.NewSpatialNavigator(loopRoot)
	loopNav.SetFocus(loopList)
	loopList.SetFocusedIndex(3)
	if !loopNav.HandleAction(gamewidget.NavRight) || loopList.FocusedIndex() != 0 {
		t.Fatalf("loop NavRight from last item should wrap to 0, got %d", loopList.FocusedIndex())
	}
	if !loopNav.HandleAction(gamewidget.NavLeft) || loopList.FocusedIndex() != 3 {
		t.Fatalf("loop NavLeft from 0 should wrap to 3, got %d", loopList.FocusedIndex())
	}
}

func TestScrollListRefreshAndInvalidate(t *testing.T) {
	items := []string{"Alpha", "Beta", "Gamma", "Delta"}
	newCalls := 0
	list := &gamewidget.ScrollList{
		ItemCount:  len(items),
		ItemHeight: 40,
		Width:      200,
		Height:     120,
		NewItem: func() gamewidget.Widget {
			newCalls++
			return &gamewidget.Label{}
		},
		BindItem: func(w gamewidget.Widget, i int) {
			w.(*gamewidget.Label).Text = items[i]
		},
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})

	beforeNew := newCalls
	items[0] = "Alpha (Edited)"
	list.Refresh()
	if newCalls != beforeNew {
		t.Fatalf("Refresh should reuse existing widgets without calling NewItem (%d -> %d)", beforeNew, newCalls)
	}
	if lbl := list.ChildWidgets()[0].(*gamewidget.Label); lbl.Text != "Alpha (Edited)" {
		t.Fatalf("Refresh did not rebind visible row 0: got %q", lbl.Text)
	}

	items[0] = "Alpha (Invalidated)"
	list.Invalidate()
	if lbl := list.ChildWidgets()[0].(*gamewidget.Label); lbl.Text != "Alpha (Invalidated)" {
		t.Fatalf("Invalidate did not rebind visible row 0: got %q", lbl.Text)
	}
}

func TestScreenListNodeFormatResolveBuildAndRoundTrip(t *testing.T) {
	mailItemYAML := `version: 1
name: mail_item
designWidth: 380
designHeight: 64
nodes:
  - id: row_bg
    type: color_rect
    anchor: fill
    background: '#1e293b'
    cornerRadius: 6
  - id: row
    type: hbox
    anchor: fill
    padding:
      top: 8
      right: 12
      bottom: 8
      left: 12
    spacing: 10
    children:
      - id: sender
        type: label
        textKey: mail.sender
        width: 110
        fontSize: 13
        textColor: '#93c5fd'
      - id: subject
        type: label
        textKey: mail.subject
        fontSize: 13
        textColor: '#f8fafc'
`
	screenYAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/screen.v2.json
version: 2
name: mailbox
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    anchor: center
    width: 380
    height: 473
    padding:
      top: 4
      right: 4
      bottom: 4
      left: 4
    spacing: 6
    focusOrder: 1
    direction: vertical
    columns: 1
    item: screens/parts/mail_item.screen.yaml
    itemHeight: 64
    background: '#0f172a'
    cornerRadius: 8
  - id: carousel
    type: list
    anchor: bottom_center
    width: 320
    height: 80
    direction: horizontal
    item: screens/parts/mail_item.screen.yaml
    itemWidth: 100
    loop: true
`
	doc, err := gamewidget.ParseScreen([]byte(screenYAML))
	if err != nil {
		t.Fatalf("ParseScreen(list): %v", err)
	}
	encoded1, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen(1): %v", err)
	}
	doc2, err := gamewidget.ParseScreen(encoded1)
	if err != nil {
		t.Fatalf("ParseScreen(round-trip): %v", err)
	}
	encoded2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen(2): %v", err)
	}
	if string(encoded1) != string(encoded2) {
		t.Fatalf("YAML round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded1, encoded2)
	}

	// BuildScreen must refuse unresolved list node.
	if !doc.RefersToScreens() {
		t.Fatal("expected doc with list item fragment to report RefersToScreens() == true")
	}
	if _, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{}); err == nil {
		t.Fatal("BuildScreen must refuse unresolved screen with list item fragment")
	}

	fsys := fstest.MapFS{
		"screens/parts/mail_item.screen.yaml": &fstest.MapFile{Data: []byte(mailItemYAML)},
	}
	resolved, err := gamewidget.ResolveScreen(doc, fsys)
	if err != nil {
		t.Fatalf("ResolveScreen: %v", err)
	}
	if resolved.RefersToScreens() {
		t.Fatal("resolved screen should report RefersToScreens() == false")
	}

	built, err := gamewidget.BuildScreen(resolved, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	mailWidget, ok := built.Widget("mail").(*gamewidget.ScrollList)
	if !ok {
		t.Fatalf("Widget(mail) = %T, want *gamewidget.ScrollList", built.Widget("mail"))
	}
	if mailWidget.Direction != gamewidget.Vertical || mailWidget.ItemHeight != 64 || mailWidget.Spacing != 6 || mailWidget.Columns != 1 || mailWidget.Loop {
		t.Fatalf("unexpected mail ScrollList config: %+v", mailWidget)
	}
	if mailWidget.NewItem == nil {
		t.Fatal("BuildScreen should pre-wire NewItem from list node's item fragment")
	}
	carouselWidget, ok := built.Widget("carousel").(*gamewidget.ScrollList)
	if !ok || carouselWidget.Direction != gamewidget.Horizontal || carouselWidget.ItemWidth != 100 || !carouselWidget.Loop {
		t.Fatalf("unexpected carousel ScrollList config: %+v", carouselWidget)
	}

	// Bind items using the pre-wired fragment template and verify child lookup by ID.
	mailWidget.ItemCount = 50
	mailWidget.BindItem = func(w gamewidget.Widget, i int) {
		row := w.(*gamewidget.ScreenCanvas)
		row.Widget("sender").(*gamewidget.Label).Text = fmt.Sprintf("Sender %d", i)
		row.Widget("subject").(*gamewidget.Label).Text = fmt.Sprintf("Subject %d", i)
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 480}})
	if mailWidget.ActiveCount() < 6 || mailWidget.ActiveCount() > 12 {
		t.Fatalf("unexpected ActiveCount from screen list: %d", mailWidget.ActiveCount())
	}
	firstRow := mailWidget.ChildWidgets()[0].(*gamewidget.ScreenCanvas)
	if got := firstRow.Widget("subject").(*gamewidget.Label).Text; got != "Subject 0" {
		t.Fatalf("first row subject = %q, want %q", got, "Subject 0")
	}

	// Verify BuiltScreen.Instance works by fragment stem, list ID, and path.
	for _, key := range []string{"mail_item", "mail", "screens/parts/mail_item.screen.yaml"} {
		inst := built.Instance(key)
		sc, ok := inst.(*gamewidget.ScreenCanvas)
		if !ok || sc.Widget("subject") == nil {
			t.Fatalf("built.Instance(%q) = %T, expected *ScreenCanvas with subject child", key, inst)
		}
	}
}

func TestScreenListNodeValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantField string
		wantSub   string
	}{
		{
			name: "missing item",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    itemHeight: 64
`,
			wantField: "nodes[0].item",
			wantSub:   "requires an item fragment path",
		},
		{
			name: "path traversal in item",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    item: ../secret.screen.yaml
`,
			wantField: "nodes[0].item",
			wantSub:   "invalid item path",
		},
		{
			name: "invalid direction",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    direction: diagonal
    item: screens/parts/row.screen.yaml
`,
			wantField: "nodes[0].direction",
			wantSub:   "unknown direction",
		},
		{
			name: "zero columns",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    columns: 0
    item: screens/parts/row.screen.yaml
`,
			wantField: "nodes[0].columns",
			wantSub:   "at least 1",
		},
		{
			name: "zero itemHeight",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    itemHeight: 0
    item: screens/parts/row.screen.yaml
`,
			wantField: "nodes[0].itemHeight",
			wantSub:   "must be positive",
		},
		{
			name: "negative itemWidth",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    itemWidth: -12
    item: screens/parts/row.screen.yaml
`,
			wantField: "nodes[0].itemWidth",
			wantSub:   "must be positive",
		},
		{
			name: "item on non-list node",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: title
    type: label
    item: screens/parts/row.screen.yaml
`,
			wantField: "nodes[0].item",
			wantSub:   "does not support item",
		},
		{
			name: "direction on non-list node",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: box
    type: vbox
    direction: vertical
`,
			wantField: "nodes[0].direction",
			wantSub:   "does not support direction",
		},
		{
			name: "loop on button node",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: ok
    type: button
    loop: true
`,
			wantField: "nodes[0].loop",
			wantSub:   "does not support loop",
		},
		{
			name: "children on list node",
			yaml: `version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    item: screens/parts/row.screen.yaml
    children:
      - id: child
        type: label
`,
			wantField: "nodes[0].children",
			wantSub:   "cannot have children",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := gamewidget.ParseScreen(data)
			if err == nil {
				t.Fatalf("ParseScreen(%s) unexpectedly succeeded", tc.name)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Line <= 0 {
				t.Fatalf("expected positive YAML line, got %d (%v)", le.Line, err)
			}
			if le.Fix == "" {
				t.Fatalf("expected non-empty Fix hint (%v)", err)
			}
			if !strings.Contains(le.Problem, tc.wantSub) {
				t.Fatalf("problem %q does not contain %q", le.Problem, tc.wantSub)
			}
			if le.Field != tc.wantField {
				t.Fatalf("field = %q, want %q", le.Field, tc.wantField)
			}
		})
	}

	// Cycle check through list item fragment.
	cycleFS := fstest.MapFS{
		"screens/a.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: list_a
    type: list
    item: screens/b.screen.yaml
`)},
		"screens/b.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
designWidth: 640
designHeight: 64
nodes:
  - id: list_b
    type: list
    item: screens/a.screen.yaml
`)},
	}
	docA, err := gamewidget.LoadScreenFS(cycleFS, "screens/a.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS: %v", err)
	}
	if _, err := gamewidget.ResolveScreen(docA, cycleFS); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error resolving mutually recursive list items, got %v", err)
	}

	// Direct self-cycle: a.screen.yaml -> list item: a.screen.yaml.
	selfCycleFS := fstest.MapFS{
		"screens/self.screen.yaml": &fstest.MapFile{Data: []byte(`version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: self_list
    type: list
    item: screens/self.screen.yaml
`)},
	}
	docSelf, err := gamewidget.LoadScreenFS(selfCycleFS, "screens/self.screen.yaml")
	if err != nil {
		t.Fatalf("LoadScreenFS(self): %v", err)
	}
	if _, err := gamewidget.ResolveScreen(docSelf, selfCycleFS); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error resolving self-referential list item, got %v", err)
	}

	// Missing item fragment reported by ResolveScreen with loaderr field path that locates to the exact YAML line.
	missingYAML := []byte(`version: 2
designWidth: 640
designHeight: 480
nodes:
  - id: mail
    type: list
    item: screens/parts/missing.screen.yaml
`)
	missingDoc, err := gamewidget.ParseScreen(missingYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	_, err = gamewidget.ResolveScreen(missingDoc, fstest.MapFS{})
	loaderrtest.ExpectField(t, loaderr.Locate(err, "", missingYAML, ""), "", missingYAML, "nodes[0].item")
}

func TestScrollListRecycledRowClearsStaleFocus(t *testing.T) {
	clicked := []int{}
	selected := []int{}
	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  100,
		ItemHeight: 40,
		Width:      240,
		Height:     120, // 3 visible rows + 1 overscan
		NewItem:    func() gamewidget.Widget { return &gamewidget.Button{} },
		BindItem: func(w gamewidget.Widget, i int) {
			btn := w.(*gamewidget.Button)
			btn.Text = fmt.Sprintf("Row %d", i)
			idx := i
			btn.OnClick = func() { clicked = append(clicked, idx) }
		},
		OnSelect: func(i int) { selected = append(selected, i) },
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 120}})

	// Focus row 0's Button widget.
	row0Btn := list.ChildWidgets()[0].(*gamewidget.Button)
	if !root.SetFocus(row0Btn) || root.Focused() != row0Btn || list.FocusedIndex() != 0 {
		t.Fatalf("expected row0Btn focused at index 0, got focused=%T idx=%d", root.Focused(), list.FocusedIndex())
	}

	// Scroll far away externally so row0Btn is recycled and reused for a new visible row around index 50.
	list.ScrollTo(50, gamewidget.ScrollStart)
	if root.StateOf(row0Btn).Focused {
		t.Fatal("recycled row widget must not retain focused state after scrolling away")
	}
	if root.Focused() != nil {
		t.Fatalf("expected stale focus on recycled row to be cleared, got %T", root.Focused())
	}
	if list.FocusedIndex() != -1 {
		t.Fatalf("expected FocusedIndex == -1 after focused row recycled, got %d", list.FocusedIndex())
	}
	// Activating must NOT trigger the recycled button's new item callback.
	if root.Activate() || len(clicked) != 0 || len(selected) != 0 {
		t.Fatalf("Activate after stale row recycle must be a no-op: clicks=%v selects=%v", clicked, selected)
	}
}

func TestScrollListExtremeLoopOffsetsSingleItemAndMultiColumnLoop(t *testing.T) {
	// 1. Extreme offsets in Loop mode must normalize cleanly without NaN or int overflow.
	carousel := &gamewidget.ScrollList{
		Direction: gamewidget.Horizontal,
		ItemCount: 5,
		ItemWidth: 80,
		Spacing:   10,
		Loop:      true,
		Width:     260,
		Height:    80,
		NewItem:   func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:  func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("%d", i) },
	}
	root := gamewidget.NewRoot(carousel)
	root.Layout(core.Bounds{Size: core.Size{Width: 260, Height: 80}})
	span := float32(5 * 90) // 450

	for _, extreme := range []float32{1e30, -1e30, math.MaxFloat32, -math.MaxFloat32, 1e12, -1e12} {
		carousel.SetScrollOffset(extreme)
		off := carousel.ScrollOffset()
		if math.IsNaN(float64(off)) || math.IsInf(float64(off), 0) || !(off >= 0) || !(off < span) {
			t.Fatalf("SetScrollOffset(%v) produced invalid loop offset %v (want [0, %v))", extreme, off, span)
		}
		if carousel.ActiveCount() == 0 || carousel.ActiveCount() > 10 {
			t.Fatalf("SetScrollOffset(%v) produced unexpected ActiveCount=%d", extreme, carousel.ActiveCount())
		}
	}

	// 2. ItemCount == 0 and ItemCount == 1 with Loop: true.
	for _, count := range []int{0, 1} {
		single := &gamewidget.ScrollList{
			ItemCount:  count,
			ItemHeight: 40,
			Loop:       true,
			Width:      200,
			Height:     120,
			NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
			BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("S%d", i) },
		}
		r := gamewidget.NewRoot(single)
		r.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})
		single.ScrollTo(3, gamewidget.ScrollCenter)
		single.ScrollBy(-75)
		single.OnWheel(core.WheelEvent{Delta: core.Point{Y: -30}})
		r.Update(16 * time.Millisecond)
		if count == 0 && single.ActiveCount() != 0 {
			t.Fatalf("empty loop list ActiveCount=%d, want 0", single.ActiveCount())
		}
		if count == 1 && single.ActiveCount() < 3 {
			t.Fatalf("1-item loop list should fill viewport, got ActiveCount=%d", single.ActiveCount())
		}
	}

	// 3. Multi-column Loop with ItemCount not divisible by Columns (Columns=3, ItemCount=5):
	// full loop period is lcm(5, 3)/3 = 5 lines = 250 pt so wrap seam never shifts item alignment.
	gridLoop := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		Columns:    3,
		ItemCount:  5,
		ItemHeight: 50,
		Loop:       true,
		Width:      300,
		Height:     100,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("G%d", i) },
	}
	gr := gamewidget.NewRoot(gridLoop)
	gr.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 100}})
	before0 := gridLoop.ChildWidgets()[0].(*gamewidget.Label).Text
	// Advance across 5 lines (250 pt) -> wraps back to 0 with exact same alignment!
	gridLoop.ScrollBy(250)
	if !(math.Abs(float64(gridLoop.ScrollOffset())) <= 0.01) {
		t.Fatalf("multi-column loop offset after full period = %.2f, want 0", gridLoop.ScrollOffset())
	}
	after0 := gridLoop.ChildWidgets()[0].(*gamewidget.Label).Text
	if after0 != before0 {
		t.Fatalf("multi-column loop wrap shifted slot 0 from %q to %q", before0, after0)
	}
}

func TestScrollListEdgeCasesShrinkNegativeNonFiniteAndClipBalance(t *testing.T) {
	// 1. Shrinking ItemCount from 1000 -> 5 -> 0 -> -5 with Refresh/Layout.
	list := &gamewidget.ScrollList{
		ItemCount:  1000,
		ItemHeight: 40,
		Width:      200,
		Height:     120,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("I%d", i) },
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})
	list.SetScrollOffset(20000)

	list.ItemCount = 5
	list.Refresh()
	if !(list.ScrollOffset() <= list.MaxScroll()+0.01) {
		t.Fatalf("Refresh after shrinking ItemCount did not clamp offset: %.2f > %.2f", list.ScrollOffset(), list.MaxScroll())
	}
	if list.ActiveCount() == 0 {
		t.Fatal("Refresh after shrinking ItemCount rendered blank list")
	}

	list.ItemCount = 0
	list.Refresh()
	if list.ScrollOffset() != 0 || list.ActiveCount() != 0 || list.FocusedIndex() != -1 {
		t.Fatalf("expected clean reset on ItemCount=0, got off=%.2f active=%d focus=%d",
			list.ScrollOffset(), list.ActiveCount(), list.FocusedIndex())
	}

	list.ItemCount = -10
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 120}})
	if list.ActiveCount() != 0 || list.ScrollOffset() != 0 {
		t.Fatalf("negative ItemCount should stay empty: active=%d off=%.2f", list.ActiveCount(), list.ScrollOffset())
	}

	// 2. Non-finite/non-positive metrics, nil NewItem, nil BindItem, and zero-size viewport Save/Restore balance.
	weird := &gamewidget.ScrollList{
		ItemCount:  10,
		Columns:    -2,
		ItemHeight: float32(math.NaN()),
		ItemWidth:  float32(math.Inf(-1)),
		Spacing:    float32(math.NaN()),
		Padding:    core.Edges{Left: core.Points(math.NaN()), Top: core.Points(math.Inf(1))},
		NewItem:    nil,
		BindItem:   nil,
	}
	wr := gamewidget.NewRoot(weird)
	d := core.NewDrawing(nil)
	wr.Draw(d, core.Bounds{Size: core.Size{Width: 0, Height: 0}})
	saves, restores := 0, 0
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawSave:
			saves++
		case core.DrawRestore:
			restores++
		}
	}
	if saves != restores {
		t.Fatalf("imbalanced Save/Restore on zero-size viewport: saves=%d restores=%d", saves, restores)
	}
}

func TestScrollListReentrantOnSelectOverlayHitAndAdjust(t *testing.T) {
	// 1. Re-entrant OnClick shrinking ItemCount / scrolling must not fire OnSelect with a recycled wrong index.
	var list *gamewidget.ScrollList
	selected := []int{}
	list = &gamewidget.ScrollList{
		ItemCount:  50,
		ItemHeight: 40,
		Width:      240,
		Height:     120,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Button{} },
		BindItem: func(w gamewidget.Widget, i int) {
			btn := w.(*gamewidget.Button)
			btn.Text = fmt.Sprintf("B%d", i)
			idx := i
			btn.OnClick = func() {
				if idx == 0 {
					// Re-entrantly scroll far away so btn gets recycled!
					list.ScrollTo(40, gamewidget.ScrollStart)
				} else if idx == 40 {
					// Re-entrantly shrink list to empty!
					list.ItemCount = 0
					list.Refresh()
				}
			}
		},
		OnSelect: func(i int) { selected = append(selected, i) },
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 120}})
	btn0 := list.ChildWidgets()[0].(*gamewidget.Button)
	root.SetFocus(btn0)
	root.Activate()
	if len(selected) != 1 || selected[0] != 0 {
		t.Fatalf("re-entrant OnClick+ScrollTo fired wrong OnSelect indices: %v (want [0])", selected)
	}

	// 2. Overlay button drawn above ScrollList in ScreenCanvas must NOT scroll the list or trigger list.OnSelect.
	listSelects := 0
	overlayClicks := 0
	underList := &gamewidget.ScrollList{
		ItemCount:  20,
		ItemHeight: 40,
		Width:      240,
		Height:     200,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("U%d", i) },
		OnSelect:   func(int) { listSelects++ },
	}
	overlayBtn := &gamewidget.Button{
		Text:    "Floating",
		Width:   100,
		Height:  40,
		OnClick: func() { overlayClicks++ },
	}
	canvas := &gamewidget.ScreenCanvas{
		Width:  240,
		Height: 200,
		Items: []gamewidget.AnchoredItem{
			{ID: "list", Anchor: gamewidget.AnchorFill, Widget: underList},
			{ID: "fab", Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 10, Y: 10}, Widget: overlayBtn},
		},
	}
	cr := gamewidget.NewRoot(canvas)
	cr.Layout(core.Bounds{Size: core.Size{Width: 240, Height: 200}})
	cr.OnPointerDown(core.Point{X: 50, Y: 25})
	cr.OnPointerUp(core.Point{X: 50, Y: 25})
	if overlayClicks != 1 || listSelects != 0 {
		t.Fatalf("overlay button click leaked to underlying ScrollList: overlayClicks=%d listSelects=%d", overlayClicks, listSelects)
	}

	// 3. Overscan row Button extending outside clipped viewport must be rejected by HitTest & OnContextMenu.
	ctxFired := 0
	clipList := &gamewidget.ScrollList{
		ItemCount:  20,
		ItemHeight: 50,
		Padding:    core.Edges{Top: 10, Bottom: 10},
		Width:      200,
		Height:     120, // viewport height = 100, y in [30..130] when origin=(0,20)
		NewItem: func() gamewidget.Widget {
			return &gamewidget.Button{OnContextMenu: func(core.Point) { ctxFired++ }}
		},
		BindItem: func(w gamewidget.Widget, i int) { w.(*gamewidget.Button).Text = fmt.Sprintf("C%d", i) },
	}
	clipRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Padding: core.Edges{Top: 20},
		Child:   clipList,
	})
	clipRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 200}})
	clipList.SetScrollOffset(25) // Row 0 extends above viewport into y=[5..30]
	if hit := clipRoot.HitTest(core.Point{X: 100, Y: 22}); hit != nil {
		t.Fatalf("HitTest outside ScrollList viewport hit overscan child: %T", hit)
	}
	if clipRoot.OnContextMenu(core.Point{X: 100, Y: 22}) || ctxFired != 0 {
		t.Fatalf("OnContextMenu outside ScrollList viewport fired overscan child handler: ctxFired=%d", ctxFired)
	}

	// 4. Root.Adjust(-1) at index 0 clamps to 0 (non-loop) and wraps to ItemCount-1 (loop) without clearing focus.
	adjList := &gamewidget.ScrollList{
		ItemCount:  4,
		ItemHeight: 40,
		Width:      200,
		Height:     160,
		NewItem:    func() gamewidget.Widget { return &gamewidget.Label{} },
		BindItem:   func(w gamewidget.Widget, i int) { w.(*gamewidget.Label).Text = fmt.Sprintf("A%d", i) },
	}
	ar := gamewidget.NewRoot(adjList)
	ar.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 160}})
	ar.SetFocus(adjList)
	adjList.SetFocusedIndex(0)
	ar.Adjust(-1)
	if adjList.FocusedIndex() != 0 || adjList.Selected != 0 {
		t.Fatalf("non-loop Adjust(-1) at 0 gave focus=%d sel=%d, want 0, 0", adjList.FocusedIndex(), adjList.Selected)
	}
	adjList.Loop = true
	ar.Adjust(-1)
	if adjList.FocusedIndex() != 3 || adjList.Selected != 3 {
		t.Fatalf("loop Adjust(-1) at 0 gave focus=%d sel=%d, want 3, 3", adjList.FocusedIndex(), adjList.Selected)
	}
}

func BenchmarkScrollList10000(b *testing.B) {
	list := &gamewidget.ScrollList{
		Direction:  gamewidget.Vertical,
		ItemCount:  10000,
		ItemHeight: 64,
		Spacing:    4,
		Width:      380,
		Height:     473,
		NewItem: func() gamewidget.Widget {
			return &gamewidget.HBox{
				Spacing: 8,
				Children: []gamewidget.Widget{
					&gamewidget.Label{Width: 90},
					&gamewidget.Label{Flex: 1},
				},
			}
		},
		BindItem: func(w gamewidget.Widget, i int) {
			row := w.(*gamewidget.HBox)
			row.Children[0].(*gamewidget.Label).Text = "Sender"
			row.Children[1].(*gamewidget.Label).Text = "Mail subject"
		},
	}
	root := gamewidget.NewRoot(list)
	root.Layout(core.Bounds{Size: core.Size{Width: 380, Height: 473}})

	maxScroll := list.MaxScroll()
	var offset float32
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		offset += 17.5
		if offset > maxScroll {
			offset = 0
		}
		list.SetScrollOffset(offset)
	}
}

func TestScrollListScreenshots(t *testing.T) {
	type mailEntry struct {
		sender  string
		subject string
		reward  string
		unread  bool
	}
	mails := make([]mailEntry, 60)
	senders := []string{"Guild Master", "Quartermaster", "Arena Herald", "Blacksmith", "Courier"}
	subjects := []string{
		"Weekly raid rewards ready to claim",
		"Season rank bonus delivered",
		"Crafted blade waiting at the forge",
		"Expedition report from Ashfall",
		"Co-op invite from Squad Delta",
	}
	rewards := []string{"500 Gold", "3x Elixir", "Iron Key", "120 Gems", "XP Scroll"}
	for i := range mails {
		mails[i] = mailEntry{
			sender:  fmt.Sprintf("%s #%02d", senders[i%len(senders)], i+1),
			subject: subjects[i%len(subjects)],
			reward:  rewards[i%len(rewards)],
			unread:  i%3 == 0,
		}
	}

	// BEFORE: legacy gamewidget.List with 60 items squashed into the same 310pt height -> unreadable shrunken rows.
	legacyItems := make([]string, len(mails))
	for i, m := range mails {
		legacyItems[i] = fmt.Sprintf("%s — %s (%s)", m.sender, m.subject, m.reward)
	}
	legacyList := &gamewidget.List{
		Items:      legacyItems,
		Selected:   12,
		ItemHeight: 46,
		Spacing:    2,
		Width:      560,
		Height:     270,
	}
	beforeRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0f172a),
		Padding:    core.Edges{Top: 18, Right: 24, Bottom: 18, Left: 24},
		Child: &gamewidget.VBox{
			Spacing: 10,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "Before: gamewidget.List with 60 items (rows shrink to ~4 pt to fit)", Color: core.RGB(0xfef08a), Font: core.Font{Size: 16}},
				legacyList,
			},
		},
	})

	// AFTER: virtualized ScrollList with rich multi-column item templates scrolled to item #14.
	scrollList := &gamewidget.ScrollList{
		Direction:    gamewidget.Vertical,
		ItemCount:    len(mails),
		ItemHeight:   52,
		Spacing:      6,
		Padding:      core.Edges{Top: 6, Right: 8, Bottom: 6, Left: 8},
		Width:        560,
		Height:       270,
		Background:   core.RGB(0x111827),
		Border:       core.RGB(0x334155),
		CornerRadius: 8,
		Selected:     14,
		NewItem: func() gamewidget.Widget {
			badge := &gamewidget.Label{
				Width:        82,
				Height:       24,
				Background:   core.RGB(0x1d4ed8),
				Color:        core.RGB(0xf8fafc),
				CornerRadius: 4,
				TextAlign:    core.TextAlignCenter,
				Font:         core.Font{Size: 11},
			}
			sender := &gamewidget.Label{Color: core.RGB(0x93c5fd), Font: core.Font{Size: 12}, Height: 18}
			subject := &gamewidget.Label{Color: core.RGB(0xf1f5f9), Font: core.Font{Size: 13}, Height: 18}
			textCol := &gamewidget.VBox{Flex: 1, Spacing: 2, Children: []gamewidget.Widget{sender, subject}}
			return &gamewidget.Panel{
				Background:   core.RGB(0x1e293b),
				Border:       core.RGB(0x334155),
				CornerRadius: 6,
				Padding:      core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10},
				Child: &gamewidget.HBox{
					Spacing:  12,
					Align:    gamewidget.AlignCenter,
					Children: []gamewidget.Widget{textCol, badge},
				},
			}
		},
		BindItem: func(w gamewidget.Widget, i int) {
			m := mails[i]
			p := w.(*gamewidget.Panel)
			row := p.Child.(*gamewidget.HBox)
			textCol := row.Children[0].(*gamewidget.VBox)
			badge := row.Children[1].(*gamewidget.Label)
			if i == 14 {
				p.Background = core.RGB(0x1e3a5f)
				p.Border = core.RGB(0x60a5fa)
			} else if m.unread {
				p.Background = core.RGB(0x1e293b)
				p.Border = core.RGB(0x475569)
			} else {
				p.Background = core.RGB(0x162032)
				p.Border = core.RGB(0x283548)
			}
			textCol.Children[0].(*gamewidget.Label).Text = m.sender
			textCol.Children[1].(*gamewidget.Label).Text = m.subject
			badge.Text = m.reward
		},
	}
	scrollList.ScrollTo(14, gamewidget.ScrollCenter)
	afterRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0f172a),
		Padding:    core.Edges{Top: 18, Right: 24, Bottom: 18, Left: 24},
		Child: &gamewidget.VBox{
			Spacing: 10,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "After: gamewidget.ScrollList (60 items, 7 pooled rows, clipped & scrolled)", Color: core.RGB(0x86efac), Font: core.Font{Size: 16}},
				scrollList,
			},
		},
	})

	active := beforeRoot
	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "scroll-list-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				active.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("scroll-list/before")

	app.Post(func() {
		active = afterRoot
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("scroll-list/after")
}

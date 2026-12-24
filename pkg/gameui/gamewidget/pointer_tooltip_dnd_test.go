package gamewidget_test

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type testInvItem struct {
	Name   string
	Kind   string // "weapon", "armor", "potion"
	Stats  string
	Accent core.Color
}

type testSlotWidget struct {
	label     string
	item      **testInvItem
	acceptAll bool
	accept    string
	lastState gamewidget.WidgetState
	drawCount int
}

func (s *testSlotWidget) Measure(gamewidget.MeasureContext) core.Size {
	return core.Size{Width: 68, Height: 68}
}

func (s *testSlotWidget) Focusable() bool { return true }

func (s *testSlotWidget) Draw(d *core.Drawing, b core.Bounds, st gamewidget.WidgetState, th *gamewidget.Theme) {
	s.lastState = st
	s.drawCount++
	x, y := float32(b.Origin.X), float32(b.Origin.Y)
	w, h := float32(b.Size.Width), float32(b.Size.Height)
	if w <= 0 || h <= 0 {
		return
	}
	fill := core.RGB(0x1e293b)
	border := core.RGB(0x475569)
	borderW := float32(1.5)
	if st.Hovered {
		fill = core.RGB(0x283548)
	}
	if st.DropHover {
		fill = core.RGB(0x1e3a5f)
		border = core.RGB(0x38bdf8)
		borderW = 3
	} else if st.Focused {
		border = core.RGB(0xfbbf24)
		borderW = 2.5
	}
	p := new(core.Path).RoundRect(x, y, w, h, 8)
	d.SetFillColor(fill).FillPath(p, core.NonZero)
	d.SetStrokeColor(border).SetLineWidth(borderW).StrokePath(p)

	if s.item != nil && *s.item != nil {
		it := *s.item
		badge := new(core.Path).RoundRect(x+10, y+10, w-20, h-28, 6)
		d.SetFillColor(it.Accent).FillPath(badge, core.NonZero)
		d.SetFillColor(core.RGB(0xf8fafc)).
			SetTextAlign(core.TextAlignCenter).
			SetTextBaseline(core.BaselineMiddle).
			FillText(it.Name, x+w/2, y+h-11, core.Font{Size: 11, Weight: core.FontWeightMedium})
	} else if s.label != "" {
		d.SetFillColor(core.RGB(0x94a3b8)).
			SetTextAlign(core.TextAlignCenter).
			SetTextBaseline(core.BaselineMiddle).
			FillText(s.label, x+w/2, y+h/2, core.Font{Size: 11})
	}
}

func makeItemPreview(it *testInvItem) gamewidget.Widget {
	return &gamewidget.Panel{
		Width:         64,
		Height:        64,
		Background:    it.Accent,
		Border:        core.RGB(0xf8fafc),
		CornerRadius:  10,
		Padding:       core.All(6),
		Align:         gamewidget.AlignCenter,
		PointerFilter: gamewidget.PointerIgnore,
		Child: &gamewidget.Label{
			Text:          it.Name,
			Color:         core.RGB(0xf8fafc),
			Font:          core.Font{Size: 12, Weight: core.FontWeightBold},
			TextAlign:     core.TextAlignCenter,
			PointerFilter: gamewidget.PointerIgnore,
		},
	}
}

func makeItemTooltipCard(it *testInvItem) gamewidget.Widget {
	return &gamewidget.Panel{
		Width:         190,
		Background:    core.RGBA(0x0f172a, 0.96),
		Border:        it.Accent,
		CornerRadius:  8,
		Padding:       core.Edges{Top: 8, Right: 10, Bottom: 8, Left: 10},
		PointerFilter: gamewidget.PointerIgnore,
		Child: &gamewidget.VBox{
			Spacing:       4,
			PointerFilter: gamewidget.PointerIgnore,
			Children: []gamewidget.Widget{
				&gamewidget.Label{
					Text:          it.Name,
					Color:         core.RGB(0xfbbf24),
					Font:          core.Font{Size: 14, Weight: core.FontWeightBold},
					PointerFilter: gamewidget.PointerIgnore,
				},
				&gamewidget.Label{
					Text:          it.Stats,
					Color:         core.RGB(0xe2e8f0),
					Font:          core.Font{Size: 12},
					PointerFilter: gamewidget.PointerIgnore,
				},
			},
		},
	}
}

func TestPointerFilterStopPassIgnoreWorldHandler(t *testing.T) {
	worldClicks := 0
	dispatchClick := func(r *gamewidget.Root, p core.Point) {
		if !r.OnPointerDown(p) {
			worldClicks++
		}
		r.OnPointerUp(p)
	}

	// 1. Explicit PointerStop panel blocks the world handler.
	stopPanel := &gamewidget.Panel{Width: 100, Height: 60, PointerFilter: gamewidget.PointerStop}
	// 2. Panel with an explicit background defaults to PointerStop.
	bgPanel := &gamewidget.Panel{Width: 100, Height: 60, Background: core.RGB(0x1e293b)}
	// 3. Panel with explicit background + PointerIgnore lets taps reach the world, while its child button still works.
	childClicks := 0
	ignorePanelBtn := &gamewidget.Button{Text: "OK", Width: 40, Height: 24, OnClick: func() { childClicks++ }}
	ignorePanel := &gamewidget.Panel{
		Width:         100,
		Height:        60,
		Background:    core.RGB(0x1e293b),
		PointerFilter: gamewidget.PointerIgnore,
		Align:         gamewidget.AlignStart,
		Child:         ignorePanelBtn,
	}
	// 4. PointerPass panel reports HitTest and continues to world handler.
	passPanel := &gamewidget.Panel{Width: 100, Height: 60, PointerFilter: gamewidget.PointerPass}
	// 5. Decorative Label & ColorRect with explicit Stop block the world; Button with Ignore lets through.
	stopLabel := &gamewidget.Label{Text: "HUD", Width: 80, Height: 30, PointerFilter: gamewidget.PointerStop}
	stopRect := &gamewidget.ColorRect{Color: core.RGB(0x334155), Width: 80, Height: 30, PointerFilter: gamewidget.PointerStop}
	ignoredBtnClicks := 0
	ignoredBtn := &gamewidget.Button{Text: "Ghost", Width: 80, Height: 30, PointerFilter: gamewidget.PointerIgnore, OnClick: func() { ignoredBtnClicks++ }}

	canvas := &gamewidget.ScreenCanvas{
		Width:  400,
		Height: 200,
		Items: []gamewidget.AnchoredItem{
			{ID: "stop", Widget: stopPanel, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 0, Y: 0}},
			{ID: "bg", Widget: bgPanel, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 110, Y: 0}},
			{ID: "ignore", Widget: ignorePanel, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 220, Y: 0}},
			{ID: "pass", Widget: passPanel, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 0, Y: 80}},
			{ID: "label", Widget: stopLabel, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 110, Y: 80}},
			{ID: "rect", Widget: stopRect, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 200, Y: 80}},
			{ID: "ibtn", Widget: ignoredBtn, Anchor: gamewidget.AnchorTopLeft, Offset: gamewidget.ScreenOffsetDoc{X: 290, Y: 80}},
		},
	}
	root := gamewidget.NewRoot(canvas)
	root.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 200}})

	// Stop panel consumes pointer and blocks world.
	dispatchClick(root, core.Point{X: 20, Y: 20})
	if worldClicks != 0 {
		t.Fatalf("Stop panel leaked click to world: worldClicks=%d", worldClicks)
	}
	if !root.OnPress(core.PressEvent{Position: core.Point{X: 20, Y: 20}}) {
		t.Fatal("OnPress on Stop panel must return true")
	}

	// Panel with background defaults to Stop and blocks world.
	dispatchClick(root, core.Point{X: 130, Y: 20})
	if worldClicks != 0 {
		t.Fatalf("Panel with background leaked click to world: worldClicks=%d", worldClicks)
	}

	// Ignore panel lets empty area click reach world.
	dispatchClick(root, core.Point{X: 300, Y: 45})
	if worldClicks != 1 {
		t.Fatalf("Ignore panel should let empty area click reach world, got worldClicks=%d", worldClicks)
	}
	// Child button inside Ignore panel still receives clicks and blocks world.
	dispatchClick(root, centerOf(ignorePanelBtn.Bounds()))
	if childClicks != 1 || worldClicks != 1 {
		t.Fatalf("child button inside Ignore panel: childClicks=%d worldClicks=%d, want 1, 1", childClicks, worldClicks)
	}

	// Pass panel reports HitTest hit, sets hover, and lets click reach world.
	passPt := core.Point{X: 20, Y: 100}
	if root.HitTest(passPt) != passPanel {
		t.Fatalf("HitTest on Pass panel = %v, want passPanel", root.HitTest(passPt))
	}
	dispatchClick(root, passPt)
	if worldClicks != 2 {
		t.Fatalf("Pass panel should let click continue to world, got worldClicks=%d", worldClicks)
	}

	// Label and ColorRect with explicit Stop block world.
	dispatchClick(root, core.Point{X: 130, Y: 95})
	dispatchClick(root, core.Point{X: 220, Y: 95})
	if worldClicks != 2 {
		t.Fatalf("Stop label/rect leaked click to world, got worldClicks=%d", worldClicks)
	}

	// Button with PointerIgnore is skipped and lets click reach world.
	dispatchClick(root, centerOf(ignoredBtn.Bounds()))
	if ignoredBtnClicks != 0 || worldClicks != 3 {
		t.Fatalf("Ignore button: clicks=%d worldClicks=%d, want 0, 3", ignoredBtnClicks, worldClicks)
	}
}

func TestAllWidgetsSupportPointerFilterTooltipAndDragDrop(t *testing.T) {
	widgets := []gamewidget.Widget{
		&gamewidget.Panel{PointerFilter: gamewidget.PointerStop},
		&gamewidget.VBox{PointerFilter: gamewidget.PointerStop},
		&gamewidget.HBox{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Label{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Button{PointerFilter: gamewidget.PointerPass},
		&gamewidget.Toggle{PointerFilter: gamewidget.PointerPass},
		&gamewidget.Slider{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.ProgressBar{PointerFilter: gamewidget.PointerStop},
		&gamewidget.ImageProgress{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Spacer{PointerFilter: gamewidget.PointerStop},
		&gamewidget.List{PointerFilter: gamewidget.PointerPass},
		&gamewidget.Custom{PointerFilter: gamewidget.PointerStop},
		&gamewidget.CustomContainer{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Grid{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Flow{PointerFilter: gamewidget.PointerStop},
		&gamewidget.AspectBox{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Scroll{PointerFilter: gamewidget.PointerPass},
		&gamewidget.ScrollList{PointerFilter: gamewidget.PointerPass},
		&gamewidget.Tabs{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Dropdown{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.MenuButton{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.TextField{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.TextArea{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.RichLabel{PointerFilter: gamewidget.PointerStop},
		&gamewidget.ColorRect{PointerFilter: gamewidget.PointerStop},
		&gamewidget.SpriteRow{PointerFilter: gamewidget.PointerStop},
		&gamewidget.Image{PointerFilter: gamewidget.PointerStop},
		&gamewidget.TouchStick{PointerFilter: gamewidget.PointerStop},
		&gamewidget.TouchButton{PointerFilter: gamewidget.PointerIgnore},
		&gamewidget.ScreenCanvas{PointerFilter: gamewidget.PointerStop},
		&gamewidget.LevelSelect{PointerFilter: gamewidget.PointerPass},
	}
	for _, w := range widgets {
		got := gamewidget.EffectivePointerFilter(w)
		if got == gamewidget.PointerDefault {
			t.Fatalf("%T resolved to PointerDefault", w)
		}
	}
}

func TestTooltipDelayPlacementSafeAreaAndNonModalLayer(t *testing.T) {
	// 1. PlaceTooltip flipping and safe-area clamping.
	safe := core.Bounds{Origin: core.Point{X: 16, Y: 24}, Size: core.Size{Width: 200, Height: 120}}
	tipSize := core.Size{Width: 80, Height: 30}

	// Follow pointer near bottom-right corner flips both X and Y and stays inside safe.
	res := gamewidget.PlaceTooltip(tipSize, core.Bounds{}, core.Point{X: 205, Y: 135}, gamewidget.TooltipFollowPointer, core.Point{}, safe)
	if !res.FlippedX || !res.FlippedY {
		t.Fatalf("expected X and Y flip near bottom-right corner, got %+v", res)
	}
	if !(res.Bounds.Origin.X >= safe.Origin.X) || !(res.Bounds.Origin.Y >= safe.Origin.Y) ||
		!(res.Bounds.Origin.X+res.Bounds.Size.Width <= safe.Origin.X+safe.Size.Width) ||
		!(res.Bounds.Origin.Y+res.Bounds.Size.Height <= safe.Origin.Y+safe.Size.Height) {
		t.Fatalf("tooltip %+v escaped safe area %+v", res.Bounds, safe)
	}

	// Anchor widget near bottom edge flips above the widget.
	bottomAnchor := core.Bounds{Origin: core.Point{X: 80, Y: 118}, Size: core.Size{Width: 60, Height: 22}}
	anc := gamewidget.PlaceTooltip(tipSize, bottomAnchor, core.Point{}, gamewidget.TooltipAnchorWidget, core.Point{}, safe)
	if !anc.FlippedY || !(anc.Bounds.Origin.Y+anc.Bounds.Size.Height <= bottomAnchor.Origin.Y) {
		t.Fatalf("expected anchored tooltip to flip above bottom widget, got %+v", anc)
	}

	// Non-finite pointer falls back safely inside safe area.
	nanRes := gamewidget.PlaceTooltip(tipSize, bottomAnchor, core.Point{X: core.Points(math.NaN()), Y: core.Points(math.Inf(1))}, gamewidget.TooltipFollowPointer, core.Point{X: core.Points(math.NaN())}, safe)
	if !(nanRes.Bounds.Origin.X >= safe.Origin.X) || !(nanRes.Bounds.Origin.Y >= safe.Origin.Y) {
		t.Fatalf("non-finite PlaceTooltip escaped safe area: %+v", nanRes.Bounds)
	}

	// 2. End-to-end delay, safe-area clamping, and non-modal layer drawing in Layers.
	swordClicks := 0
	swordBtn := &gamewidget.Button{
		Text:        "Sword",
		Width:       100,
		Height:      36,
		TooltipText: "Iron Sword (+5 ATK)",
		OnClick:     func() { swordClicks++ },
	}
	customTipBuilt := 0
	shieldBtn := &gamewidget.Button{
		Text:   "Shield",
		Width:  100,
		Height: 36,
		Tooltip: &gamewidget.Tooltip{
			Delay:     200 * time.Millisecond,
			Placement: gamewidget.TooltipAnchorWidget,
			Content: func() gamewidget.Widget {
				customTipBuilt++
				return &gamewidget.Panel{
					Width:         140,
					Height:        44,
					PointerFilter: gamewidget.PointerIgnore,
					Child:         &gamewidget.Label{Text: "Oak Shield (+4 DEF)", PointerFilter: gamewidget.PointerIgnore},
				}
			},
		},
	}

	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.Edges{Top: 20, Left: 20, Right: 20, Bottom: 20},
		Align:      gamewidget.AlignStart,
		Child: &gamewidget.HBox{
			Spacing:  20,
			Children: []gamewidget.Widget{swordBtn, shieldBtn},
		},
	})
	root.SafeInsets = core.Edges{Top: 16, Left: 12, Right: 12, Bottom: 16}
	layers := gamewidget.NewLayers(root)
	winBounds := core.Bounds{Size: core.Size{Width: 320, Height: 160}}
	layers.Layout(winBounds)
	root.SetFocus(swordBtn)

	// Hover swordBtn: default delay is 500ms.
	swordCenter := centerOf(swordBtn.Bounds())
	layers.OnPointerMove(swordCenter)
	layers.Update(499 * time.Millisecond)
	if root.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("tooltip opened before DefaultTooltipDelay")
	}
	if !layers.Update(2 * time.Millisecond) {
		t.Fatal("Layers.Update should report change when tooltip opens")
	}
	if root.TooltipWidget() == nil || root.TooltipOwner() != swordBtn {
		t.Fatalf("expected sword tooltip visible, widget=%v owner=%v", root.TooltipWidget(), root.TooltipOwner())
	}
	tl := layers.TooltipLayer()
	if tl == nil || tl.Options().Modal {
		t.Fatalf("expected non-modal TooltipLayer, got %+v", tl)
	}
	// Tooltip layer must not steal focus or block pointer input to base layer.
	if root.Focused() != swordBtn {
		t.Fatalf("tooltip layer stole focus: got %v", root.Focused())
	}
	tb := root.TooltipBounds()
	if !(tb.Origin.X >= 12) || !(tb.Origin.Y >= 16) || !(tb.Origin.X+tb.Size.Width <= 320-12) || !(tb.Origin.Y+tb.Size.Height <= 160-16) {
		t.Fatalf("tooltip bounds %+v escaped SafeInsets", tb)
	}
	// Clicking through the non-modal tooltip layer still activates swordBtn and dismisses the tooltip.
	if !layers.OnPointerDown(swordCenter) || !layers.OnPointerUp(swordCenter) || swordClicks != 1 {
		t.Fatalf("click through non-modal tooltip failed: swordClicks=%d", swordClicks)
	}
	if root.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("pointer press should dismiss hover tooltip and remove TooltipLayer")
	}

	// Custom tooltip with 200ms delay & widget anchoring.
	layers.OnPointerMove(centerOf(shieldBtn.Bounds()))
	layers.Update(199 * time.Millisecond)
	if customTipBuilt != 0 || root.TooltipWidget() != nil {
		t.Fatal("custom tooltip built before 200ms delay")
	}
	layers.Update(2 * time.Millisecond)
	if customTipBuilt != 1 || root.TooltipWidget() == nil {
		t.Fatalf("custom tooltip did not open at 200ms: built=%d", customTipBuilt)
	}
	// Moving pointer onto empty space hides tooltip and removes TooltipLayer.
	layers.OnPointerMove(core.Point{X: 300, Y: 140})
	if root.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("moving pointer away did not dismiss tooltip")
	}
}

func TestTooltipTouchLongPressAndGamepadFocus(t *testing.T) {
	btnClicks := 0
	btnA := &gamewidget.Button{
		Text:        "Fireball",
		Width:       110,
		Height:      40,
		TooltipText: "Deals 25 fire damage",
		OnClick:     func() { btnClicks++ },
	}
	btnB := &gamewidget.Button{
		Text:   "Pass",
		Width:  110,
		Height: 40,
	}
	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(24),
		Align:      gamewidget.AlignStart,
		Child: &gamewidget.HBox{
			Spacing:  16,
			Children: []gamewidget.Widget{btnA, btnB},
		},
	})
	root.LongPressDuration = 350 * time.Millisecond
	layers := gamewidget.NewLayers(root)
	layers.LongPressDuration = 350 * time.Millisecond
	layers.Layout(core.Bounds{Size: core.Size{Width: 360, Height: 180}})

	// 1. Touch long press opens tooltip on non-modal layer and suppresses click on TouchEnd.
	ptA := centerOf(btnA.Bounds())
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Time:    100 * time.Millisecond,
		Touches: []core.Touch{{ID: 1, Position: ptA, Changed: true}},
	})
	layers.Update(300 * time.Millisecond)
	if root.TooltipWidget() != nil {
		t.Fatal("touch tooltip opened before LongPressDuration")
	}
	if !layers.Update(60 * time.Millisecond) {
		t.Fatal("Layers.Update did not trigger touch long-press tooltip")
	}
	if root.TooltipWidget() == nil || root.TooltipOwner() != btnA || layers.TooltipLayer() == nil {
		t.Fatal("touch long press did not open tooltip on non-modal layer")
	}
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchEnd,
		Time:    500 * time.Millisecond,
		Touches: []core.Touch{{ID: 1, Position: ptA, Changed: true}},
	})
	if btnClicks != 0 {
		t.Fatalf("touch long press should suppress button click, got %d", btnClicks)
	}
	root.DismissTooltip()

	// TouchCancel also dismisses tooltip cleanly.
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Time:    600 * time.Millisecond,
		Touches: []core.Touch{{ID: 2, Position: ptA, Changed: true}},
	})
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchMove,
		Time:    960 * time.Millisecond,
		Touches: []core.Touch{{ID: 2, Position: ptA, Changed: true}},
	})
	if root.TooltipWidget() == nil {
		t.Fatal("TouchMove timestamp long press did not open tooltip")
	}
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchCancel,
		Time:    980 * time.Millisecond,
		Touches: []core.Touch{{ID: 2, Position: ptA, Changed: true}},
	})
	if root.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("TouchCancel did not dismiss tooltip")
	}

	// 2. Gamepad focus opens tooltip after DefaultTooltipDelay (500ms) and hides when moving to widget without tooltip.
	root.ClearFocus()
	layers.OnGamepadButton(gamepad.ButtonDPadRight)
	if root.Focused() != btnA {
		t.Fatalf("expected btnA focused on gamepad nav, got %v", root.Focused())
	}
	layers.Update(499 * time.Millisecond)
	if root.TooltipWidget() != nil {
		t.Fatal("gamepad focus tooltip opened before delay")
	}
	layers.Update(2 * time.Millisecond)
	if root.TooltipWidget() == nil || root.TooltipOwner() != btnA || layers.TooltipLayer() == nil {
		t.Fatal("gamepad focus tooltip did not open after delay")
	}
	// Moving focus to btnB (which has no tooltip) hides the tooltip.
	layers.OnGamepadButton(gamepad.ButtonDPadRight)
	if root.Focused() != btnB {
		t.Fatalf("expected btnB focused, got %v", root.Focused())
	}
	if root.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("moving gamepad focus away from tooltip widget did not hide tooltip")
	}
}

func TestDragAndDropBetweenTwoGridsPointerTouchAndGamepad(t *testing.T) {
	sword := &testInvItem{Name: "Sword", Kind: "weapon", Stats: "+12 ATK", Accent: core.RGB(0x2563eb)}
	potion := &testInvItem{Name: "Potion", Kind: "potion", Stats: "+50 HP", Accent: core.RGB(0x16a34a)}

	bagItems := [2]*testInvItem{sword, potion}
	equipItems := [2]*testInvItem{nil, nil} // slot 0: weapon-only, slot 1: any item

	var started, completed, cancelled int
	makeSlot := func(label string, ptr **testInvItem, acceptKind string) (*gamewidget.Custom, *testSlotWidget) {
		impl := &testSlotWidget{label: label, item: ptr, acceptAll: acceptKind == "", accept: acceptKind}
		slot := &gamewidget.Custom{
			Impl:   impl,
			Width:  68,
			Height: 68,
			Drag: &gamewidget.DragSource{
				DataFunc: func() any {
					if *ptr == nil {
						return nil
					}
					return ptr
				},
				Slop:           6,
				ReturnDuration: 120 * time.Millisecond,
				Preview: func() gamewidget.Widget {
					if *ptr == nil {
						return nil
					}
					return makeItemPreview(*ptr)
				},
				OnDragStart:    func(any) { started++ },
				OnDragComplete: func(any) { completed++ },
				OnDragCancel:   func(any) { cancelled++ },
			},
			Drop: &gamewidget.DropTarget{
				Accept: func(data any) bool {
					srcPtr, ok := data.(**testInvItem)
					if !ok || srcPtr == ptr || *srcPtr == nil {
						return false
					}
					if acceptKind != "" && (*srcPtr).Kind != acceptKind {
						return false
					}
					return true
				},
				OnDrop: func(data any) {
					srcPtr := data.(**testInvItem)
					*ptr, *srcPtr = *srcPtr, *ptr
				},
			},
		}
		return slot, impl
	}

	bag0, _ := makeSlot("Bag 1", &bagItems[0], "")
	bag1, _ := makeSlot("Bag 2", &bagItems[1], "")
	eqWeapon, eqWeaponImpl := makeSlot("Weapon", &equipItems[0], "weapon")
	eqQuick, _ := makeSlot("Quick", &equipItems[1], "")

	bagGrid := &gamewidget.Grid{Columns: 2, Spacing: 8, Children: []gamewidget.Widget{bag0, bag1}}
	equipGrid := &gamewidget.Grid{Columns: 2, Spacing: 8, Children: []gamewidget.Widget{eqWeapon, eqQuick}}

	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0f172a),
		Padding:    core.All(20),
		Align:      gamewidget.AlignStart,
		Child: &gamewidget.HBox{
			Spacing:  32,
			Children: []gamewidget.Widget{bagGrid, equipGrid},
		},
	})
	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{Background: core.Transparent, Border: core.Transparent})
	layers := gamewidget.NewLayers(baseRoot)
	// Push the inventory modal with CloseOnBack to ensure Back cancels drag first without closing the layer.
	invLayer := layers.Push(root, gamewidget.LayerOptions{Modal: true, CloseOnBack: true})
	bounds := core.Bounds{Size: core.Size{Width: 420, Height: 160}}
	layers.Layout(bounds)

	// --- 1. Pointer drag: slop, DropHover feedback, accepted drop ---
	pBag0 := centerOf(bag0.Bounds())
	pEqWeapon := centerOf(eqWeapon.Bounds())
	if !layers.OnPointerDown(pBag0) {
		t.Fatal("OnPointerDown on draggable bag slot returned false")
	}
	// Inside slop (3pt < 6pt): not dragging yet.
	layers.OnPointerMove(core.Point{X: pBag0.X + 3, Y: pBag0.Y})
	if root.Dragging() || started != 0 {
		t.Fatal("drag started inside slop")
	}
	// Cross slop and hover eqWeapon: Dragging == true, DropHover == true.
	layers.OnPointerMove(pEqWeapon)
	if !root.Dragging() || started != 1 || root.DragPreview() == nil {
		t.Fatalf("drag did not start after slop: dragging=%v started=%d preview=%v", root.Dragging(), started, root.DragPreview())
	}
	if !root.StateOf(eqWeapon).DropHover {
		t.Fatal("accepting target should have WidgetState.DropHover == true")
	}
	layers.Draw(&core.Drawing{}, bounds)
	if !eqWeaponImpl.lastState.DropHover {
		t.Fatal("CustomWidget.Draw did not receive WidgetState.DropHover == true")
	}
	// Release over eqWeapon moves Sword into Weapon slot.
	if !layers.OnPointerUp(pEqWeapon) {
		t.Fatal("OnPointerUp did not complete drag")
	}
	if equipItems[0] != sword || bagItems[0] != nil || completed != 1 {
		t.Fatalf("pointer drop failed: equip0=%v bag0=%v completed=%d", equipItems[0], bagItems[0], completed)
	}
	if root.Dragging() || root.StateOf(eqWeapon).DropHover {
		t.Fatal("drag state or DropHover remained active after drop")
	}

	// --- 2. Pointer cancel: drop potion on weapon-only slot rejects & plays return animation ---
	pBag1 := centerOf(bag1.Bounds())
	layers.OnPointerDown(pBag1)
	layers.OnPointerMove(pEqWeapon)
	if root.StateOf(eqWeapon).DropHover {
		t.Fatal("weapon-only slot must not show DropHover for potion")
	}
	layers.OnPointerUp(pEqWeapon)
	if equipItems[0] != sword || bagItems[1] != potion || cancelled != 1 {
		t.Fatalf("rejected drop should cancel: equip0=%v bag1=%v cancelled=%d", equipItems[0], bagItems[1], cancelled)
	}
	if !root.DragReturning() {
		t.Fatal("cancelled drag should start return animation")
	}
	midBounds := root.DragPreviewBounds()
	layers.Update(60 * time.Millisecond)
	afterHalf := root.DragPreviewBounds()
	if !root.DragReturning() {
		t.Fatal("return animation finished too early at 60ms/120ms")
	}
	if !(float32(afterHalf.Origin.X) < float32(midBounds.Origin.X)) {
		t.Fatalf("return animation should move preview back toward bag1: startX=%v midX=%v", midBounds.Origin.X, afterHalf.Origin.X)
	}
	layers.Update(70 * time.Millisecond)
	if root.DragReturning() {
		t.Fatal("return animation did not finish after ReturnDuration")
	}

	// --- 3. Touch drag: move Potion from Bag 2 to Quick slot in Grid 2 ---
	pEqQuick := centerOf(eqQuick.Bounds())
	layers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 7, Position: pBag1, Changed: true}}})
	layers.OnTouch(core.TouchEvent{Phase: core.TouchMove, Touches: []core.Touch{{ID: 7, Position: pEqQuick, Changed: true}}})
	if !root.Dragging() || !root.StateOf(eqQuick).DropHover {
		t.Fatal("touch drag did not activate or set DropHover on quick slot")
	}
	layers.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 7, Position: pEqQuick, Changed: true}}})
	if equipItems[1] != potion || bagItems[1] != nil || completed != 2 {
		t.Fatalf("touch drop failed: equip1=%v bag1=%v completed=%d", equipItems[1], bagItems[1], completed)
	}

	// TouchCancel cancels mid-drag with return animation.
	layers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 8, Position: pEqQuick, Changed: true}}})
	layers.OnTouch(core.TouchEvent{Phase: core.TouchMove, Touches: []core.Touch{{ID: 8, Position: pBag1, Changed: true}}})
	layers.OnTouch(core.TouchEvent{Phase: core.TouchCancel, Touches: []core.Touch{{ID: 8, Position: pBag1, Changed: true}}})
	if root.Dragging() || !root.DragReturning() || equipItems[1] != potion {
		t.Fatal("TouchCancel did not cancel drag with return animation")
	}
	layers.Update(130 * time.Millisecond)

	// --- 4. Gamepad pick-up-and-place between Grid 2 and Grid 1, including Back cancel ---
	root.SetFocus(eqWeapon)
	// Pick up Sword with NavConfirm / ButtonSouth.
	if !layers.OnGamepadButton(gamepad.ButtonSouth) || !root.Dragging() {
		t.Fatal("gamepad ButtonSouth did not pick up Sword")
	}
	// Navigate left twice from eqWeapon -> bag1 -> bag0.
	layers.OnGamepadButton(gamepad.ButtonDPadLeft)
	layers.OnGamepadButton(gamepad.ButtonDPadLeft)
	if root.Focused() != bag0 {
		t.Fatalf("expected focus on bag0 after moving left, got %v", root.Focused())
	}
	if !root.StateOf(bag0).DropHover {
		t.Fatal("gamepad target bag0 should have DropHover == true")
	}
	// Place Sword with ButtonSouth.
	if !layers.OnGamepadButton(gamepad.ButtonSouth) {
		t.Fatal("gamepad ButtonSouth did not place Sword")
	}
	if bagItems[0] != sword || equipItems[0] != nil || completed != 3 {
		t.Fatalf("gamepad drop failed: bag0=%v equip0=%v completed=%d", bagItems[0], equipItems[0], completed)
	}

	// Pick up Sword again and cancel with ButtonEast (NavBack): must NOT close CloseOnBack layer!
	if !layers.OnGamepadButton(gamepad.ButtonSouth) || !root.Dragging() {
		t.Fatal("gamepad second pick-up failed")
	}
	layers.OnGamepadButton(gamepad.ButtonDPadRight)
	if !layers.OnGamepadButton(gamepad.ButtonEast) {
		t.Fatal("gamepad ButtonEast did not cancel drag")
	}
	if root.Dragging() || !root.DragReturning() || invLayer.Closed() || bagItems[0] != sword {
		t.Fatalf("gamepad cancel failed: dragging=%v returning=%v layerClosed=%v bag0=%v", root.Dragging(), root.DragReturning(), invLayer.Closed(), bagItems[0])
	}
}

func TestScreenFormatPointerFilterAndTooltipKeyEveryNodeRoundTrip(t *testing.T) {
	raw := []byte(`version: 1
name: inventory_hud
designWidth: 640
designHeight: 360
nodes:
  - id: hud_panel
    type: container
    anchor: top_left
    width: 300
    height: 180
    pointerFilter: stop
    tooltipKey: tip.hud
    children:
      - id: stats_box
        type: vbox
        width: 240
        height: 140
        pointerFilter: pass
        tooltipKey: tip.stats
        children:
          - id: hp_label
            type: label
            textKey: hud.hp
            pointerFilter: stop
            tooltipKey: tip.hp
          - id: equip_btn
            type: button
            textKey: hud.equip
            pointerFilter: stop
            tooltipKey: tip.equip
          - id: badge
            type: color_rect
            width: 32
            height: 12
            background: "#22c55e"
            pointerFilter: ignore
            tooltipKey: tip.badge
          - id: hp_bar
            type: progress_bar
            textKey: hud.hp
            value: 0.75
            pointerFilter: pass
            tooltipKey: tip.hp_bar
          - id: slot_custom
            type: custom
            kind: inv_slot
            width: 48
            height: 48
            pointerFilter: stop
            tooltipKey: tip.slot
`)
	doc, err := gamewidget.ParseScreen(raw)
	if err != nil {
		t.Fatalf("ParseScreen failed: %v", err)
	}
	marshaled, err := gamewidget.EncodeScreen(doc)
	if err != nil {
		t.Fatalf("EncodeScreen failed: %v", err)
	}
	doc2, err := gamewidget.ParseScreen(marshaled)
	if err != nil {
		t.Fatalf("ParseScreen round-trip failed: %v", err)
	}
	marshaled2, err := gamewidget.EncodeScreen(doc2)
	if err != nil {
		t.Fatalf("EncodeScreen second pass failed: %v", err)
	}
	if !bytes.Equal(marshaled, marshaled2) {
		t.Fatalf("screen round-trip not deterministic:\n--- 1 ---\n%s\n--- 2 ---\n%s", marshaled, marshaled2)
	}

	en := map[string]string{
		"hud.hp":     "HP 75/100",
		"hud.equip":  "Equip",
		"tip.hud":    "HUD Panel",
		"tip.stats":  "Character Stats",
		"tip.hp":     "Current health points",
		"tip.equip":  "Equip selected weapon",
		"tip.badge":  "Online badge",
		"tip.hp_bar": "Health bar",
		"tip.slot":   "Weapon slot",
	}
	fr := map[string]string{
		"hud.hp":    "PV 75/100",
		"hud.equip": "Équiper",
		"tip.equip": "Équiper l'arme sélectionnée",
	}

	built, err := gamewidget.BuildScreen(doc2, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return en[k] },
		Custom: map[string]func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget{
			"inv_slot": func(gamewidget.ScreenNodeDoc) gamewidget.CustomWidget {
				return &testSlotWidget{label: "Slot"}
			},
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen failed: %v", err)
	}
	built.Root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	if got := built.Widget("hp_label").(*gamewidget.Label).PointerFilter; got != gamewidget.PointerStop {
		t.Fatalf("hp_label PointerFilter = %v, want PointerStop", got)
	}
	if got := built.Widget("badge").(*gamewidget.ColorRect).PointerFilter; got != gamewidget.PointerIgnore {
		t.Fatalf("badge PointerFilter = %v, want PointerIgnore", got)
	}
	if got := built.Widget("equip_btn").(*gamewidget.Button).TooltipText; got != "Equip selected weapon" {
		t.Fatalf("equip_btn TooltipText = %q, want %q", got, "Equip selected weapon")
	}

	// Hovering equip_btn opens the localized tooltip after DefaultTooltipDelay.
	btnPt := centerOf(built.Widget("equip_btn").Bounds())
	built.Root.OnPointerMove(btnPt)
	built.Root.Update(gamewidget.DefaultTooltipDelay)
	if built.Root.TooltipWidget() == nil || built.Root.TooltipOwner() != built.Widget("equip_btn") {
		t.Fatal("hovering built screen node with tooltipKey did not open tooltip")
	}

	// SetTextLookup re-localizes TooltipText on locale switch.
	built.SetTextLookup(func(k string) string { return fr[k] })
	if got := built.Widget("equip_btn").(*gamewidget.Button).TooltipText; got != "Équiper l'arme sélectionnée" {
		t.Fatalf("relocalized TooltipText = %q", got)
	}

	// CheckScreen reports missing tooltipKey translations as IssueMissingTextKey.
	issues := gamewidget.CheckScreen(doc2, gamewidget.ScreenCheckOptions{
		Locales: map[string]map[string]string{
			"en": {"hud.hp": "HP", "hud.equip": "Equip"},
		},
	})
	foundMissingTip := false
	for _, iss := range issues {
		if iss.Code == gamewidget.IssueMissingTextKey && len(iss.NodePath) > 0 && iss.NodePath[len(iss.NodePath)-1] == "tooltipKey" {
			foundMissingTip = true
			break
		}
	}
	if !foundMissingTip {
		t.Fatalf("expected CheckScreen to report IssueMissingTextKey for missing tooltipKey, got %+v", issues)
	}

	// Invalid pointerFilter on any node type is rejected at parse time.
	badFilter := []byte(`version: 1
name: bad
designWidth: 320
designHeight: 200
nodes:
  - id: lbl
    type: label
    textKey: k
    pointerFilter: bubble
`)
	if _, err := gamewidget.ParseScreen(badFilter); err == nil {
		t.Fatal("ParseScreen accepted unknown pointerFilter on label node")
	}
	badTip := []byte(`version: 1
name: bad_tip
designWidth: 320
designHeight: 200
nodes:
  - id: lbl
    type: label
    textKey: k
    tooltipKey: " leading.space"
`)
	if _, err := gamewidget.ParseScreen(badTip); err == nil {
		t.Fatal("ParseScreen accepted invalid tooltipKey with leading space")
	}
}

func TestInventoryTooltipAndDragPreviewScreenshots(t *testing.T) {
	sword := &testInvItem{Name: "Sunblade", Kind: "weapon", Stats: "ATK +18 • +10% Crit\nForged in solar fire.", Accent: core.RGB(0x2563eb)}
	shield := &testInvItem{Name: "Aegis", Kind: "armor", Stats: "DEF +14 • Block +20%", Accent: core.RGB(0x7c3aed)}
	potion := &testInvItem{Name: "Elixir", Kind: "potion", Stats: "Restores 100 HP", Accent: core.RGB(0x16a34a)}
	ring := &testInvItem{Name: "Ruby Ring", Kind: "ring", Stats: "MAG +8 • Mana +25", Accent: core.RGB(0xdc2626)}

	bagItems := [6]*testInvItem{sword, shield, potion, ring, nil, nil}
	equipItems := [4]*testInvItem{nil, nil, nil, nil}

	makeInvSlot := func(label string, ptr **testInvItem, acceptKind string) *gamewidget.Custom {
		impl := &testSlotWidget{label: label, item: ptr, acceptAll: acceptKind == "", accept: acceptKind}
		slot := &gamewidget.Custom{
			Impl:   impl,
			Width:  72,
			Height: 72,
			Tooltip: &gamewidget.Tooltip{
				Delay:     250 * time.Millisecond,
				Placement: gamewidget.TooltipAnchorWidget,
				Content: func() gamewidget.Widget {
					if *ptr == nil {
						return nil
					}
					return makeItemTooltipCard(*ptr)
				},
			},
			Drag: &gamewidget.DragSource{
				DataFunc: func() any {
					if *ptr == nil {
						return nil
					}
					return ptr
				},
				Preview: func() gamewidget.Widget {
					if *ptr == nil {
						return nil
					}
					return makeItemPreview(*ptr)
				},
			},
			Drop: &gamewidget.DropTarget{
				Accept: func(data any) bool {
					srcPtr, ok := data.(**testInvItem)
					if !ok || srcPtr == ptr || *srcPtr == nil {
						return false
					}
					return acceptKind == "" || (*srcPtr).Kind == acceptKind
				},
				OnDrop: func(data any) {
					srcPtr := data.(**testInvItem)
					*ptr, *srcPtr = *srcPtr, *ptr
				},
			},
		}
		return slot
	}

	bagSlots := make([]gamewidget.Widget, 6)
	for i := range 6 {
		bagSlots[i] = makeInvSlot("", &bagItems[i], "")
	}
	eqWeapon := makeInvSlot("Weapon", &equipItems[0], "weapon")
	eqArmor := makeInvSlot("Armor", &equipItems[1], "armor")
	eqRing := makeInvSlot("Ring", &equipItems[2], "ring")
	eqQuick := makeInvSlot("Quick", &equipItems[3], "")

	bagPanel := &gamewidget.Panel{
		Background:   core.RGB(0x131c2e),
		Border:       core.RGB(0x334155),
		CornerRadius: 10,
		Padding:      core.All(14),
		Child: &gamewidget.VBox{
			Spacing: 10,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "BACKPACK", Color: core.RGB(0x94a3b8), Font: core.Font{Size: 13, Weight: core.FontWeightBold}},
				&gamewidget.Grid{Columns: 3, Spacing: 10, Children: bagSlots},
			},
		},
	}
	equipPanel := &gamewidget.Panel{
		Background:   core.RGB(0x131c2e),
		Border:       core.RGB(0x334155),
		CornerRadius: 10,
		Padding:      core.All(14),
		Child: &gamewidget.VBox{
			Spacing: 10,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "EQUIPMENT", Color: core.RGB(0x94a3b8), Font: core.Font{Size: 13, Weight: core.FontWeightBold}},
				&gamewidget.Grid{Columns: 2, Spacing: 10, Children: []gamewidget.Widget{eqWeapon, eqArmor, eqRing, eqQuick}},
			},
		},
	}

	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0b1220),
		Border:     core.Transparent,
		Padding:    core.Edges{Top: 22, Right: 24, Bottom: 22, Left: 24},
		Child: &gamewidget.VBox{
			Spacing: 14,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "Hero Inventory — Hover for tooltip, drag to equip", Color: core.RGB(0xf8fafc), Font: core.Font{Size: 18, Weight: core.FontWeightBold}},
				&gamewidget.HBox{Spacing: 24, Children: []gamewidget.Widget{bagPanel, equipPanel}},
			},
		},
	})
	layers := gamewidget.NewLayers(root)

	const w, h = 640, 360
	sz := core.Size{Width: core.Points(w), Height: core.Points(h)}
	bounds := core.Bounds{Size: sz}
	layers.Layout(bounds)

	renderFrame := func() *image.RGBA {
		d := &core.Drawing{}
		layers.Draw(d, bounds)
		img, err := nsgotest.Render(d, sz, 2)
		if err != nil {
			t.Fatalf("nsgotest.Render: %v", err)
		}
		return img
	}

	// Before: resting inventory with no tooltip or drag active.
	beforeImg := renderFrame()

	// Tooltip: hover Aegis slot for 300ms to show themed item card on non-modal layer.
	layers.OnPointerMove(centerOf(bagSlots[1].Bounds()))
	layers.Update(300 * time.Millisecond)
	if root.TooltipWidget() == nil || layers.TooltipLayer() == nil {
		t.Fatal("tooltip did not open for screenshot")
	}
	tooltipImg := renderFrame()

	// After: pick up Sunblade and drag it over the accepting Weapon slot (DropHover highlight + floating preview).
	swordPt := centerOf(bagSlots[0].Bounds())
	weaponPt := centerOf(eqWeapon.Bounds())
	layers.OnPointerDown(swordPt)
	layers.OnPointerMove(core.Point{X: weaponPt.X - 6, Y: weaponPt.Y + 6})
	if !root.Dragging() || !root.StateOf(eqWeapon).DropHover {
		t.Fatal("drag preview or DropHover did not activate for screenshot")
	}
	afterImg := renderFrame()

	diffPixels := func(a, b *image.RGBA) int {
		n := 0
		for i := 0; i < len(a.Pix) && i < len(b.Pix); i += 4 {
			if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
				n++
			}
		}
		return n
	}
	if n := diffPixels(beforeImg, tooltipImg); n < 500 {
		t.Fatalf("before vs tooltip differed by only %d pixels", n)
	}
	if n := diffPixels(beforeImg, afterImg); n < 500 {
		t.Fatalf("before vs drag preview differed by only %d pixels", n)
	}
	if n := diffPixels(tooltipImg, afterImg); n < 500 {
		t.Fatalf("tooltip vs drag preview differed by only %d pixels", n)
	}

	if outDir := os.Getenv("NSGO_SCREENSHOT_OUT_DIR"); outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatal(err)
		}
		save := func(name string, img *image.RGBA) {
			f, err := os.Create(filepath.Join(outDir, name))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		save("before.png", beforeImg)
		save("tooltip.png", tooltipImg)
		save("after.png", afterImg)
	}
}

func TestPointerFilterTooltipDragLayerEdgeCases(t *testing.T) {
	// 1. Scroll and ScrollList with PointerIgnore let presses reach the world handler.
	sc := &gamewidget.Scroll{
		Width:         120,
		Height:        80,
		PointerFilter: gamewidget.PointerIgnore,
		Child:         &gamewidget.Panel{Width: 120, Height: 200},
	}
	sl := &gamewidget.ScrollList{
		Width:         120,
		Height:        80,
		ItemCount:     5,
		ItemHeight:    24,
		PointerFilter: gamewidget.PointerIgnore,
		NewItem: func() gamewidget.Widget {
			return &gamewidget.Label{Text: "Item", PointerFilter: gamewidget.PointerIgnore}
		},
	}
	scrollRoot := gamewidget.NewRoot(&gamewidget.HBox{Spacing: 16, Children: []gamewidget.Widget{sc, sl}})
	scrollRoot.Layout(core.Bounds{Size: core.Size{Width: 320, Height: 120}})
	if scrollRoot.OnPointerDown(centerOf(sc.Bounds())) {
		t.Fatal("Scroll with PointerIgnore should not consume OnPointerDown")
	}
	if scrollRoot.OnPointerDown(centerOf(sl.Bounds())) {
		t.Fatal("ScrollList with PointerIgnore should not consume OnPointerDown")
	}
	if scrollRoot.OnPress(core.PressEvent{Position: centerOf(sl.Bounds())}) {
		t.Fatal("ScrollList with PointerIgnore should not consume OnPress")
	}

	// 2. Hovering an overlay above a base tooltip widget clears the base hover tooltip.
	baseBtn := &gamewidget.Button{Text: "Base", Width: 100, Height: 40, TooltipText: "Base tip"}
	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignStart,
		Child:      baseBtn,
	})
	overlayBtn := &gamewidget.Button{Text: "Over", Width: 100, Height: 40}
	overlayRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.Edges{Left: 120},
		Align:      gamewidget.AlignStart,
		Child:      overlayBtn,
	})
	layers := gamewidget.NewLayers(baseRoot)
	layers.Push(overlayRoot, gamewidget.LayerOptions{Modal: false})
	winBounds := core.Bounds{Size: core.Size{Width: 320, Height: 120}}
	layers.Layout(winBounds)

	layers.OnPointerMove(centerOf(baseBtn.Bounds()))
	layers.Update(gamewidget.DefaultTooltipDelay)
	if baseRoot.TooltipWidget() == nil || layers.TooltipLayer() == nil {
		t.Fatal("base hover tooltip did not open")
	}
	layers.OnPointerMove(centerOf(overlayBtn.Bounds()))
	if baseRoot.TooltipWidget() != nil || layers.TooltipLayer() != nil {
		t.Fatal("moving pointer onto overlay layer did not dismiss base hover tooltip")
	}

	// 3. Non-modal CloseOnBack layer cancels active drag on Back before closing, and pushing a modal cancels gamepad drag underneath.
	item := &testInvItem{Name: "Key", Kind: "key", Accent: core.RGB(0xeab308)}
	slotPtr := item
	ctxMenuCount := 0
	dragBtn := &gamewidget.Button{
		Text:   "Key",
		Width:  80,
		Height: 40,
		OnContextMenu: func(core.Point) {
			ctxMenuCount++
		},
		Drag: &gamewidget.DragSource{
			Data:    &slotPtr,
			Slop:    6,
			Preview: func() gamewidget.Widget { return makeItemPreview(item) },
		},
	}
	nonModalRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignStart,
		Child:      dragBtn,
	})
	nonModalLayer := layers.Push(nonModalRoot, gamewidget.LayerOptions{Modal: false, CloseOnBack: true})
	layers.Layout(winBounds)

	// Touch drag past DragSlop (8pt > 6pt) but inside LongPressMoveSlop (12pt) must not trigger context menu mid-drag.
	pDrag := centerOf(dragBtn.Bounds())
	layers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Time: 100 * time.Millisecond, Touches: []core.Touch{{ID: 1, Position: pDrag, Changed: true}}})
	layers.OnTouch(core.TouchEvent{Phase: core.TouchMove, Time: 200 * time.Millisecond, Touches: []core.Touch{{ID: 1, Position: core.Point{X: pDrag.X + 8, Y: pDrag.Y}, Changed: true}}})
	if !nonModalRoot.Dragging() {
		t.Fatal("touch move past DragSlop did not start drag")
	}
	layers.Update(gamewidget.DefaultLongPressDuration + 50*time.Millisecond)
	if ctxMenuCount != 0 || !nonModalRoot.Dragging() {
		t.Fatalf("long press fired mid-drag: ctxMenuCount=%d dragging=%v", ctxMenuCount, nonModalRoot.Dragging())
	}
	// Back cancels active drag on non-modal CloseOnBack layer without closing the layer.
	if !layers.OnGamepadButton(gamepad.ButtonEast) {
		t.Fatal("ButtonEast did not handle Back during non-modal drag")
	}
	if nonModalRoot.Dragging() || nonModalLayer.Closed() {
		t.Fatalf("Back on non-modal layer: dragging=%v closed=%v, want false, false", nonModalRoot.Dragging(), nonModalLayer.Closed())
	}
	layers.OnTouch(core.TouchEvent{Phase: core.TouchCancel, Touches: []core.Touch{{ID: 1, Position: pDrag, Changed: true}}})

	// Pushing a modal layer cancels an active gamepad drag underneath.
	nonModalRoot.SetFocus(dragBtn)
	if !layers.OnGamepadButton(gamepad.ButtonSouth) || !nonModalRoot.Dragging() {
		t.Fatal("gamepad drag did not start on non-modal layer")
	}
	modalRoot := gamewidget.NewRoot(&gamewidget.Button{Text: "OK", Width: 60, Height: 30})
	layers.Push(modalRoot, gamewidget.LayerOptions{Modal: true})
	if nonModalRoot.Dragging() {
		t.Fatal("pushing modal layer did not cancel active gamepad drag underneath")
	}
}

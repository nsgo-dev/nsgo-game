package gamewidget_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestGridSpacingFlexAndAlignAcrossReferenceDevices(t *testing.T) {
	c1 := &gamewidget.Button{Text: "One", Flex: 1, Height: 40}
	c2 := &gamewidget.Button{Text: "Two", Flex: 2, Height: 40}
	c3 := &gamewidget.Button{Text: "Three", Width: 60, Height: 30, Align: gamewidget.AlignCenter}
	c4 := &gamewidget.Button{Text: "Four", Flex: 1, Height: 40}
	g := &gamewidget.Grid{
		Columns:  2,
		HSpacing: 12,
		VSpacing: 20,
		Padding:  core.Edges{Top: 10, Right: 10, Bottom: 10, Left: 10},
		Children: []gamewidget.Widget{c1, c2, c3, c4},
	}

	root := &gamewidget.Root{Child: g}
	for _, dev := range gamewidget.ReferenceDevices() {
		t.Run(dev.Name, func(t *testing.T) {
			root.Layout(core.Bounds{
				Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
			})

			b1, b2, b3, b4 := c1.Bounds(), c2.Bounds(), c3.Bounds(), c4.Bounds()
			if got := float32(b2.Origin.X) - float32(b1.Origin.X+b1.Size.Width); !(math.Abs(float64(got-12)) <= 0.5) {
				t.Fatalf("column gap = %v, want 12", got)
			}
			// Row 0 has Flex=0 (c1/c2 height 40), row 1 gets flex remainder (H - 20 - 20 - 40).
			wantCol0 := (dev.Width - 20 - 12) / 3
			wantCol1 := wantCol0 * 2
			if !(math.Abs(float64(float32(b1.Size.Width)-wantCol0)) <= 1.0) {
				t.Fatalf("col 0 width = %v, want ~%v", b1.Size.Width, wantCol0)
			}
			if !(math.Abs(float64(float32(b2.Size.Width)-wantCol1)) <= 1.0) {
				t.Fatalf("col 1 width = %v, want ~%v", b2.Size.Width, wantCol1)
			}
			if got := float32(b4.Origin.Y) - float32(b1.Origin.Y+b1.Size.Height); !(math.Abs(float64(got-20)) <= 0.5) {
				t.Fatalf("row gap = %v, want 20", got)
			}
			// c3 uses AlignCenter + fixed Width 60 / Height 30 inside flex cell.
			if float32(b3.Size.Width) != 60 || float32(b3.Size.Height) != 30 {
				t.Fatalf("c3 size = %v, want 60x30", b3.Size)
			}
			if !(float32(b3.Origin.X) > float32(b1.Origin.X)) {
				t.Fatalf("c3 should be centered inside column 0: b3.X=%v b1.X=%v", b3.Origin.X, b1.Origin.X)
			}
		})
	}
}

func TestFlowWrappingJustifyAndInsideVBoxAcrossReferenceDevices(t *testing.T) {
	items := []*gamewidget.Button{
		{Text: "Fire", Width: 110, Height: 34},
		{Text: "Ice", Width: 110, Height: 34},
		{Text: "Shield", Width: 110, Height: 34},
		{Text: "Dash", Width: 110, Height: 34},
	}
	children := make([]gamewidget.Widget, len(items))
	for i, b := range items {
		children[i] = b
	}
	flow := &gamewidget.Flow{
		Direction:   gamewidget.Horizontal,
		Spacing:     8,
		LineSpacing: 12,
		Justify:     gamewidget.JustifyCenter,
		Children:    children,
	}
	footer := &gamewidget.Label{Text: "Footer"}
	vbox := &gamewidget.VBox{
		Spacing:  10,
		Padding:  core.Edges{Top: 16, Right: 16, Bottom: 16, Left: 16},
		Children: []gamewidget.Widget{flow, footer},
	}
	root := &gamewidget.Root{Child: vbox}

	var heights []float32
	for _, dev := range gamewidget.ReferenceDevices() {
		root.Layout(core.Bounds{
			Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
		})
		fb := flow.Bounds()
		if !(fb.Size.Height > 0) {
			t.Fatalf("%s: flow height = %v, want > 0", dev.Name, fb.Size.Height)
		}
		// Footer must sit immediately below Flow + 10 spacing.
		if gap := float32(footer.Bounds().Origin.Y) - float32(fb.Origin.Y+fb.Size.Height); !(math.Abs(float64(gap-10)) <= 0.5) {
			t.Fatalf("%s: vbox gap below flow = %v, want 10", dev.Name, gap)
		}
		heights = append(heights, float32(fb.Size.Height))
	}

	// Narrow test width wraps 4 items of 110 into 2 lines (780/844 fit more items per line than 260).
	root.Layout(core.Bounds{Size: core.Size{Width: 280, Height: 500}})
	if !(float32(items[2].Bounds().Origin.Y) > float32(items[0].Bounds().Origin.Y)) {
		t.Fatalf("expected item 2 to wrap to second row at narrow width 280: y0=%v y2=%v", items[0].Bounds().Origin.Y, items[2].Bounds().Origin.Y)
	}
	if gap := float32(items[2].Bounds().Origin.Y) - float32(items[0].Bounds().Origin.Y+items[0].Bounds().Size.Height); !(math.Abs(float64(gap-12)) <= 0.5) {
		t.Fatalf("lineSpacing = %v, want 12", gap)
	}
	_ = heights

	// Test Vertical flow + JustifySpaceBetween + ParseJustify round-trip.
	vChildren := []gamewidget.Widget{
		&gamewidget.ColorRect{Width: 40, Height: 60},
		&gamewidget.ColorRect{Width: 40, Height: 60},
		&gamewidget.ColorRect{Width: 40, Height: 60},
	}
	vFlow := &gamewidget.Flow{
		Direction:   gamewidget.Vertical,
		Spacing:     10,
		LineSpacing: 16,
		Justify:     gamewidget.JustifySpaceBetween,
		Width:       200,
		Height:      150,
		Children:    vChildren,
	}
	(&gamewidget.Root{Child: vFlow}).Layout(core.Bounds{Size: core.Size{Width: 200, Height: 150}})
	b0, b1, b2 := vChildren[0].Bounds(), vChildren[1].Bounds(), vChildren[2].Bounds()
	if float32(b1.Origin.Y)+float32(b1.Size.Height) != 150 {
		t.Fatalf("vertical space_between item 1 bottom = %v, want 150", float32(b1.Origin.Y)+float32(b1.Size.Height))
	}
	if !(float32(b2.Origin.X) > float32(b0.Origin.X)) {
		t.Fatalf("vertical flow item 2 should wrap to second column: x0=%v x2=%v", b0.Origin.X, b2.Origin.X)
	}
	for _, name := range []string{"start", "center", "end", "space_between"} {
		j, ok := gamewidget.ParseJustify(name)
		if !ok || j.String() != name {
			t.Fatalf("ParseJustify(%q) = (%v, %v), String()=%q", name, j, ok, j.String())
		}
	}
}

func TestAspectBoxModesAndClipping(t *testing.T) {
	for _, dev := range gamewidget.ReferenceDevices() {
		child := &gamewidget.ColorRect{}
		fit := &gamewidget.AspectBox{
			Ratio:   16.0 / 9.0,
			Stretch: gamewidget.AspectFit,
			Child:   child,
		}
		(&gamewidget.Root{Child: fit}).Layout(core.Bounds{
			Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
		})
		cb := child.Bounds()
		if !(cb.Size.Width > 0) || !(cb.Size.Height > 0) {
			t.Fatalf("%s: fit child bounds = %v", dev.Name, cb)
		}
		gotRatio := float32(cb.Size.Width) / float32(cb.Size.Height)
		if !(math.Abs(float64(gotRatio-16.0/9.0)) <= 0.02) {
			t.Fatalf("%s: fit child ratio = %v, want ~1.777", dev.Name, gotRatio)
		}
	}

	// AspectCover sizes child larger than viewport on wider axis and clips hit testing.
	innerBtn := &gamewidget.Button{Text: "Cover"}
	cover := &gamewidget.AspectBox{
		Ratio:   2.0,
		Stretch: gamewidget.AspectCover,
		Width:   100,
		Height:  100,
		Child:   innerBtn,
	}
	coverRoot := &gamewidget.Root{Child: cover}
	coverRoot.Layout(core.Bounds{Size: core.Size{Width: 100, Height: 100}})
	if float32(innerBtn.Bounds().Size.Width) != 200 || float32(innerBtn.Bounds().Size.Height) != 100 {
		t.Fatalf("cover child bounds = %v, want width 200 height 100", innerBtn.Bounds())
	}
	// Hit at x=120 (inside child rect [-50..150], outside AspectBox [0..100]) must be clipped!
	if hit := coverRoot.HitTest(core.Point{X: 120, Y: 50}); hit != nil {
		t.Fatalf("expected HitTest outside AspectCover bounds to be clipped, got %T", hit)
	}
	if hit := coverRoot.HitTest(core.Point{X: 50, Y: 50}); hit != innerBtn {
		t.Fatalf("expected HitTest inside AspectCover bounds to hit child button, got %T", hit)
	}

	// AspectWidthControlsHeight inside VBox computes height = width / ratio.
	wchChild := &gamewidget.ColorRect{}
	wch := &gamewidget.AspectBox{
		Ratio:   2.0,
		Stretch: gamewidget.AspectWidthControlsHeight,
		Child:   wchChild,
	}
	(&gamewidget.Root{Child: &gamewidget.VBox{Children: []gamewidget.Widget{wch}}}).Layout(core.Bounds{
		Size: core.Size{Width: 300, Height: 400},
	})
	if float32(wch.Bounds().Size.Width) != 300 || float32(wch.Bounds().Size.Height) != 150 {
		t.Fatalf("width_controls_height bounds = %v, want 300x150", wch.Bounds())
	}

	// AspectHeightControlsWidth inside HBox computes width = height * ratio.
	hcwChild := &gamewidget.ColorRect{}
	hcw := &gamewidget.AspectBox{
		Ratio:   2.0,
		Stretch: gamewidget.AspectHeightControlsWidth,
		Child:   hcwChild,
	}
	(&gamewidget.Root{Child: &gamewidget.HBox{Children: []gamewidget.Widget{hcw}}}).Layout(core.Bounds{
		Size: core.Size{Width: 400, Height: 120},
	})
	if float32(hcw.Bounds().Size.Width) != 240 || float32(hcw.Bounds().Size.Height) != 120 {
		t.Fatalf("height_controls_width bounds = %v, want 240x120", hcw.Bounds())
	}

	for _, name := range []string{"fit", "cover", "width_controls_height", "height_controls_width"} {
		st, ok := gamewidget.ParseAspectStretch(name)
		if !ok || st.String() != name {
			t.Fatalf("ParseAspectStretch(%q) = (%v, %v), String()=%q", name, st, ok, st.String())
		}
	}
}

func TestScrollClipDragInertiaWheelScrollToAndSpatialNav(t *testing.T) {
	var clicked int
	buttons := make([]*gamewidget.Button, 8)
	col := &gamewidget.VBox{Spacing: 10}
	for i := range buttons {
		idx := i
		buttons[i] = &gamewidget.Button{
			Text:       "Row",
			Height:     50,
			FocusOrder: i + 1,
			OnClick:    func() { clicked = idx + 1 },
		}
		col.Children = append(col.Children, buttons[i])
	}
	scroll := &gamewidget.Scroll{
		Vertical: true,
		Inertia:  true,
		Width:    220,
		Height:   140,
		Child:    col,
	}
	root := &gamewidget.Root{Child: scroll}
	root.Layout(core.Bounds{Size: core.Size{Width: 220, Height: 140}})

	if !(scroll.MaxScrollY() > 0) {
		t.Fatalf("expected positive MaxScrollY, got %v", scroll.MaxScrollY())
	}

	// 1. Clipping hides out-of-viewport child buttons from hit testing & click.
	if hit := root.HitTest(core.Point{X: 50, Y: 200}); hit != nil {
		t.Fatalf("expected clipped hit test below scroll viewport to return nil, got %T", hit)
	}
	// Clicking off-screen button 7 coordinates does nothing.
	root.OnPointerDown(core.Point{X: 50, Y: 180})
	root.OnPointerUp(core.Point{X: 50, Y: 180})
	if clicked != 0 {
		t.Fatalf("clipped button received click: clicked=%d", clicked)
	}

	// 2. ScrollTo brings descendant into view cleanly.
	scroll.ScrollTo(buttons[6])
	if !(scroll.ScrollOffsetY() > 0) {
		t.Fatalf("ScrollTo(buttons[6]) did not scroll: offsetY=%v", scroll.ScrollOffsetY())
	}
	if b := buttons[6].Bounds(); !(float32(b.Origin.Y)+float32(b.Size.Height) <= 140.5) || !(float32(b.Origin.Y) >= -0.5) {
		t.Fatalf("buttons[6] not within scroll viewport [0..140]: %v", b)
	}

	// 3. Wheel scrolls smoothly.
	scroll.SetScrollOffset(0, 100)
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 80, Y: 60}, Delta: core.Point{Y: -40}}) {
		t.Fatal("expected Root.OnWheel over Scroll to be handled")
	}
	if !(scroll.ScrollOffsetY() > 100) {
		t.Fatalf("wheel down did not increase offset: %v", scroll.ScrollOffsetY())
	}

	// 4. Drag + inertia + edge bounce.
	scroll.SetScrollOffset(0, 80)
	root.OnPointerDown(core.Point{X: 100, Y: 100})
	root.Update(16 * time.Millisecond)
	root.OnPointerMove(core.Point{X: 100, Y: 60})
	root.Update(16 * time.Millisecond)
	root.OnPointerUp(core.Point{X: 100, Y: 60})
	beforeInertia := scroll.ScrollOffsetY()
	if !(beforeInertia > 80) {
		t.Fatalf("drag up did not advance scroll offset: %v", beforeInertia)
	}
	for range 10 {
		root.Update(16 * time.Millisecond)
	}
	if !(scroll.ScrollOffsetY() > beforeInertia) {
		t.Fatalf("inertia did not advance offset after release: before=%v after=%v", beforeInertia, scroll.ScrollOffsetY())
	}

	// Pull past bottom bounce limit and ensure Update settles back inside [0, MaxScrollY].
	scroll.SetScrollOffset(0, scroll.MaxScrollY())
	root.OnPointerDown(core.Point{X: 100, Y: 100})
	root.OnPointerMove(core.Point{X: 100, Y: 10})
	root.OnPointerUp(core.Point{X: 100, Y: 10})
	for range 120 {
		root.Update(16 * time.Millisecond)
	}
	if !(scroll.ScrollOffsetY() <= scroll.MaxScrollY()+0.5) {
		t.Fatalf("bounce did not settle within MaxScrollY=%v: got %v", scroll.MaxScrollY(), scroll.ScrollOffsetY())
	}

	// 5. SpatialNavigator keeps newly focused descendant visible!
	scroll.SetScrollOffset(0, 0)
	root.SetFocus(buttons[0])
	for i := range 6 {
		if !root.MoveFocus(0, 1) {
			t.Fatalf("MoveFocus(0, 1) step %d failed", i)
		}
	}
	if root.Focused() != buttons[6] {
		t.Fatalf("focused = %v, want buttons[6]", root.Focused())
	}
	if !(scroll.ScrollOffsetY() > 0) {
		t.Fatalf("SpatialNavigator MoveFocus did not scroll buttons[6] into view: offsetY=%v", scroll.ScrollOffsetY())
	}
	if b := buttons[6].Bounds(); !(float32(b.Origin.Y)+float32(b.Size.Height) <= 140.5) {
		t.Fatalf("buttons[6] bottom %v exceeds viewport 140 after MoveFocus", b.Origin.Y+b.Size.Height)
	}

	// 6. Self-focusable Scroll (credits screen with no focusable children) scrolls via arrow keys.
	credits := &gamewidget.Scroll{
		Vertical:   true,
		FocusOrder: 1,
		Width:      200,
		Height:     80,
		Child:      &gamewidget.Label{Text: "Credits", Height: 200},
	}
	creditsRoot := &gamewidget.Root{Child: credits}
	creditsRoot.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 80}})
	creditsRoot.SetFocus(credits)
	if creditsRoot.Focused() != credits {
		t.Fatalf("expected non-interactive long Scroll to be self-focusable")
	}
	if !creditsRoot.MoveFocus(0, 1) || !(credits.ScrollOffsetY() > 0) {
		t.Fatalf("expected MoveFocus(0, 1) on focused self-scroll to scroll down: offset=%v", credits.ScrollOffsetY())
	}
}

func TestScrollNestedWheelBubblingAndDrawClip(t *testing.T) {
	inner := &gamewidget.Scroll{
		Vertical: true,
		Width:    160,
		Height:   100,
		Child:    &gamewidget.ColorRect{Width: 160, Height: 220},
	}
	outer := &gamewidget.Scroll{
		Vertical: true,
		Width:    200,
		Height:   140,
		Child: &gamewidget.VBox{
			Children: []gamewidget.Widget{
				inner,
				&gamewidget.ColorRect{Width: 180, Height: 200},
			},
		},
	}
	root := &gamewidget.Root{Child: outer}
	root.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 140}})

	// At outer scrollY=60, inner spans y=[-60..40]; wheel at y=20 hits inner first.
	outer.SetScrollOffset(0, 60)
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 80, Y: 20}, Delta: core.Point{Y: -40}}) {
		t.Fatal("expected inner scroll down to handle wheel")
	}
	if !(inner.ScrollOffsetY() > 0) {
		t.Fatalf("expected inner to scroll down first, got %v", inner.ScrollOffsetY())
	}
	// Wheel back up to inner top (0), then remaining should bubble to outer.
	inner.SetScrollOffset(0, 0)
	outerBefore := outer.ScrollOffsetY()
	if !root.OnWheel(core.WheelEvent{Position: core.Point{X: 80, Y: 20}, Delta: core.Point{Y: 40}}) {
		t.Fatal("expected outer scroll to catch bubbled wheel up at inner top limit")
	}
	if !(outer.ScrollOffsetY() < outerBefore) {
		t.Fatalf("expected outer to scroll up via wheel bubbling: before=%v after=%v", outerBefore, outer.ScrollOffsetY())
	}
}

func TestTabsSwitchByPointerGamepadKeyboardAndLayOutInactivePages(t *testing.T) {
	btnA := &gamewidget.Button{Text: "Play Audio", Height: 44, FocusOrder: 10}
	btnB := &gamewidget.Button{Text: "Resolution", Height: 44, FocusOrder: 11}
	btnC := &gamewidget.Button{Text: "Disabled Page", Height: 44}

	var changes []int
	tabs := &gamewidget.Tabs{
		FocusOrder: 1,
		OnChange:   func(idx int) { changes = append(changes, idx) },
		Tabs: []gamewidget.Tab{
			{Text: "Audio", Child: &gamewidget.VBox{Children: []gamewidget.Widget{btnA}}},
			{Text: "Video", Child: &gamewidget.VBox{Children: []gamewidget.Widget{btnB}}},
			{Text: "Locked", Disabled: true, Child: &gamewidget.VBox{Children: []gamewidget.Widget{btnC}}},
		},
	}

	root := &gamewidget.Root{Child: tabs}
	for _, dev := range gamewidget.ReferenceDevices() {
		root.Layout(core.Bounds{
			Size: core.Size{Width: core.Points(dev.Width), Height: core.Points(dev.Height)},
		})
		// Inactive non-hidden tab page (btnB) MUST also be laid out for screen checks.
		if !(btnB.Bounds().Size.Width > 0) || !(btnB.Bounds().Size.Height > 0) {
			t.Fatalf("%s: inactive tab child btnB bounds = %v, want positive", dev.Name, btnB.Bounds())
		}
	}

	root.Layout(core.Bounds{Size: core.Size{Width: 480, Height: 300}})

	// Only active tab content appears in ChildWidgets / HitTest.
	if hit := root.HitTest(core.Point{X: btnB.Bounds().Origin.X + 10, Y: btnB.Bounds().Origin.Y + 10}); hit != btnA {
		t.Fatalf("HitTest in content area = %v, want active btnA", hit)
	}

	// Tab bar is focusable.
	tab1Btn := tabs.TabButton(1)
	if tab1Btn == nil {
		t.Fatal("TabButton(1) is nil")
	}
	root.SetFocus(tabs.TabButton(0))
	if !root.MoveFocus(1, 0) || root.Focused() != tab1Btn {
		t.Fatalf("expected MoveFocus(1, 0) on tab bar to focus TabButton(1), got %v", root.Focused())
	}

	// Switch by clicking tab 1 button.
	center := core.Point{
		X: tab1Btn.Bounds().Origin.X + tab1Btn.Bounds().Size.Width/2,
		Y: tab1Btn.Bounds().Origin.Y + tab1Btn.Bounds().Size.Height/2,
	}
	root.OnPointerDown(center)
	root.OnPointerUp(center)
	if tabs.Selected != 1 {
		t.Fatalf("Selected after click = %d, want 1", tabs.Selected)
	}

	// Switch back via RB/LB gamepad buttons & '[' / ']' keys.
	if !root.HandleGamepadButton(gamepad.ButtonRB) || tabs.Selected != 0 {
		// Tab 2 is disabled, so NextTab wraps cleanly past disabled tab back to 0!
		t.Fatalf("RB should wrap past disabled tab to 0: Selected=%d", tabs.Selected)
	}
	if !root.HandleGamepadButton(gamepad.ButtonLB) || tabs.Selected != 1 {
		t.Fatalf("LB should wrap past disabled tab to 1: Selected=%d", tabs.Selected)
	}
	if !root.OnKeyDown(core.KeyEvent{Key: "["}) || tabs.Selected != 0 {
		t.Fatalf("'[' should trigger NavPrevTab to 0: Selected=%d", tabs.Selected)
	}
	if !root.OnKeyDown(core.KeyEvent{Key: "]"}) || tabs.Selected != 1 {
		t.Fatalf("']' should trigger NavNextTab to 1: Selected=%d", tabs.Selected)
	}

	// Switching preserves focus on the tab bar or moves focus into the new page when content was focused.
	root.SetFocus(btnB)
	tabs.PrevTab()
	if tabs.Selected != 0 || root.Focused() != btnA {
		t.Fatalf("expected focus inside page to move to btnA on tab switch, got %v (selected=%d)", root.Focused(), tabs.Selected)
	}

	// Test through modal Layers too!
	layers := &gamewidget.Layers{}
	layers.Push(root, gamewidget.LayerOptions{})
	if !layers.OnGamepadButton(gamepad.ButtonRB) || tabs.Selected != 1 {
		t.Fatalf("Layers LB/RB failed: Selected=%d", tabs.Selected)
	}
	if !layers.OnKeyDown(core.KeyEvent{Key: "["}) || tabs.Selected != 0 {
		t.Fatalf("Layers '[' failed: Selected=%d", tabs.Selected)
	}
	if len(changes) == 0 {
		t.Fatal("expected OnChange callbacks on tab switches")
	}
}

func TestContainersBeforeAfterScreenshots(t *testing.T) {
	screenYAML := []byte(`version: 1
name: inventory_screen
designWidth: 640
designHeight: 360
nodes:
  - id: bg
    type: color_rect
    anchor: fill
    background: '#161b26'
  - id: root_tabs
    type: tabs
    anchor: top_left
    offset: { x: 24, y: 20 }
    width: 592
    height: 320
    tabHeight: 34
    tabSpacing: 8
    spacing: 12
    padding: { top: 12, right: 12, bottom: 12, left: 12 }
    background: '#1e2536'
    cornerRadius: 8
    focusOrder: 1
    tabs:
      - textKey: tab.gear
        child:
          id: gear_split
          type: hbox
          spacing: 14
          children:
            - id: preview_frame
              type: aspect_box
              ratio: 1
              stretch: fit
              width: 150
              height: 150
              padding: { top: 10, right: 10, bottom: 10, left: 10 }
              background: '#273147'
              cornerRadius: 8
              child:
                id: preview_art
                type: color_rect
                background: '#4b7bec'
                cornerRadius: 6
            - id: gear_scroll
              type: scroll
              vertical: true
              width: 404
              height: 250
              padding: { top: 8, right: 8, bottom: 8, left: 8 }
              background: '#151a24'
              cornerRadius: 6
              child:
                id: gear_grid
                type: grid
                columns: 2
                hSpacing: 10
                vSpacing: 10
                children:
                  - id: slot_sword
                    type: button
                    textKey: item.sword
                    height: 52
                    focusOrder: 2
                  - id: slot_shield
                    type: button
                    textKey: item.shield
                    height: 52
                    focusOrder: 3
                  - id: slot_helm
                    type: button
                    textKey: item.helm
                    height: 52
                    focusOrder: 4
                  - id: slot_boots
                    type: button
                    textKey: item.boots
                    height: 52
                    focusOrder: 5
                  - id: slot_ring
                    type: button
                    textKey: item.ring
                    height: 52
                    focusOrder: 6
                  - id: slot_cape
                    type: button
                    textKey: item.cape
                    height: 52
                    focusOrder: 7
      - textKey: tab.tags
        child:
          id: tags_flow
          type: flow
          direction: horizontal
          spacing: 8
          lineSpacing: 10
          justify: start
          padding: { top: 10, right: 10, bottom: 10, left: 10 }
          children:
            - id: tag_fire
              type: button
              textKey: tag.fire
              sizeMode: fit_text
              height: 34
            - id: tag_frost
              type: button
              textKey: tag.frost
              sizeMode: fit_text
              height: 34
            - id: tag_arcane
              type: button
              textKey: tag.arcane
              sizeMode: fit_text
              height: 34
            - id: tag_stealth
              type: button
              textKey: tag.stealth
              sizeMode: fit_text
              height: 34
            - id: tag_guardian
              type: button
              textKey: tag.guardian
              sizeMode: fit_text
              height: 34
`)
	doc, err := gamewidget.ParseScreen(screenYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	texts := map[string]string{
		"tab.gear":     "Equipment",
		"tab.tags":     "Build Tags",
		"item.sword":   "Iron Blade",
		"item.shield":  "Oak Shield",
		"item.helm":    "Knight Helm",
		"item.boots":   "Swift Boots",
		"item.ring":    "Ember Ring",
		"item.cape":    "Night Cloak",
		"tag.fire":     "Fire Mastery",
		"tag.frost":    "Frost Nova",
		"tag.arcane":   "Arcane Surge",
		"tag.stealth":  "Shadow Step",
		"tag.guardian": "Stone Ward",
	}
	screen, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{
		Text: func(k string) string { return texts[k] },
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	screen.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	screen.Root.SetFocus(screen.Widget("slot_sword"))

	var redrawSig *core.Signal[int]
	const w, h = 640, 360
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "containers-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				screen.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("gameui-containers/before")

	app.Post(func() {
		tabs := screen.Widget("root_tabs").(*gamewidget.Tabs)
		tabs.Select(1)
		screen.Root.SetFocus(tabs.TabButton(1))
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("gameui-containers/after")
}

func assertFiniteNonNegBounds(t *testing.T, name string, b core.Bounds) {
	t.Helper()
	vals := []float32{
		float32(b.Origin.X),
		float32(b.Origin.Y),
		float32(b.Size.Width),
		float32(b.Size.Height),
	}
	for _, v := range vals {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("%s bounds has non-finite value: %+v", name, b)
		}
	}
	if !(b.Size.Width >= 0) || !(b.Size.Height >= 0) {
		t.Fatalf("%s bounds has negative size: %+v", name, b)
	}
}

func TestContainersGuardNonFiniteAndZeroNegativeBounds(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))

	gridChild := &gamewidget.ColorRect{Width: 40, Height: 20, Flex: inf, MinWidth: nan}
	grid := &gamewidget.Grid{
		Columns:  0,
		Spacing:  nan,
		HSpacing: -5,
		VSpacing: inf,
		Children: []gamewidget.Widget{gridChild},
	}
	flowChild := &gamewidget.ColorRect{Width: 50, Height: 20}
	flowChild2 := &gamewidget.ColorRect{Width: 50, Height: 20}
	flow := &gamewidget.Flow{
		Spacing:     nan,
		LineSpacing: -4,
		Width:       inf,
		Children:    []gamewidget.Widget{flowChild, flowChild2},
	}
	aspectChild := &gamewidget.ColorRect{}
	aspect := &gamewidget.AspectBox{
		Ratio:   nan,
		Width:   inf,
		Child:   aspectChild,
		Padding: core.All(-3),
	}
	scrollChild := &gamewidget.ColorRect{Width: 100, Height: 300}
	scroll := &gamewidget.Scroll{
		Vertical: true,
		Width:    inf,
		Child:    scrollChild,
	}
	tabChild := &gamewidget.ColorRect{Width: 60, Height: 40}
	tabs := &gamewidget.Tabs{
		TabHeight:  nan,
		TabSpacing: -2,
		Tabs:       []gamewidget.Tab{{Text: "One", Child: tabChild}},
	}

	badBounds := []core.Bounds{
		{Origin: core.Point{X: core.Points(nan), Y: core.Points(inf)}, Size: core.Size{Width: core.Points(nan), Height: core.Points(-20)}},
		{Origin: core.Point{X: core.Points(ninf), Y: 0}, Size: core.Size{Width: core.Points(inf), Height: 0}},
		{Size: core.Size{Width: 0, Height: 0}},
	}
	widgets := []struct {
		name  string
		w     gamewidget.Widget
		child gamewidget.Widget
	}{
		{"grid", grid, gridChild},
		{"flow", flow, flowChild},
		{"aspect", aspect, aspectChild},
		{"scroll", scroll, scrollChild},
		{"tabs", tabs, tabChild},
	}

	for _, item := range widgets {
		root := &gamewidget.Root{Child: item.w}
		for _, bb := range badBounds {
			root.Layout(bb)
			assertFiniteNonNegBounds(t, item.name+"-child", item.child.Bounds())
		}
	}

	// Zero inner width in Flow (Width equals horizontal padding) must wrap items onto separate lines.
	z1 := &gamewidget.ColorRect{Width: 30, Height: 20}
	z2 := &gamewidget.ColorRect{Width: 30, Height: 20}
	zeroInnerFlow := &gamewidget.Flow{
		Direction:   gamewidget.Horizontal,
		LineSpacing: 8,
		Padding:     core.Edges{Left: 10, Right: 10},
		Width:       20,
		Children:    []gamewidget.Widget{z1, z2},
	}
	(&gamewidget.Root{Child: zeroInnerFlow}).Layout(core.Bounds{Size: core.Size{Width: 20, Height: 200}})
	if !(float32(z2.Bounds().Origin.Y) > float32(z1.Bounds().Origin.Y)) {
		t.Fatalf("expected zero-inner-width Flow to wrap z2 below z1: z1=%v z2=%v", z1.Bounds(), z2.Bounds())
	}

	// Root.OnPress on a self-focusable Scroll focuses it.
	credits := &gamewidget.Scroll{
		Vertical: true,
		Width:    160,
		Height:   80,
		Child:    &gamewidget.Label{Text: "Credits", Height: 240},
	}
	creditsRoot := &gamewidget.Root{Child: credits}
	creditsRoot.Layout(core.Bounds{Size: core.Size{Width: 160, Height: 80}})
	if !creditsRoot.OnPress(core.PressEvent{Position: core.Point{X: 40, Y: 40}}) || creditsRoot.Focused() != credits {
		t.Fatalf("expected OnPress to focus self-focusable Scroll, focused=%v", creditsRoot.Focused())
	}
}

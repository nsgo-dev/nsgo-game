package gamewidget_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeIconPNG(t *testing.T, fill, border color.RGBA) core.ImageSource {
	t.Helper()
	const sz = 16
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			if x == 0 || y == 0 || x == sz-1 || y == sz-1 {
				img.SetRGBA(x, y, border)
			} else {
				img.SetRGBA(x, y, fill)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return core.ImageSource{
		Data: buf.Bytes(),
		Size: core.Size{Width: sz, Height: sz},
	}
}

func makeMenuPad(id int, axes [gamepad.AxisCount]float32, pressed ...gamepad.Button) gamepad.Pad {
	p := gamepad.Pad{ID: id, Name: "Xbox Wireless Controller", Family: gamepad.FamilyXbox, Axes: axes}
	for _, b := range pressed {
		p.Buttons[b] = 1
	}
	return p
}

func menuBoundsCenter(b core.Bounds) core.Point {
	return core.Point{
		X: b.Origin.X + b.Size.Width/2,
		Y: b.Origin.Y + b.Size.Height/2,
	}
}

func TestMenuTypeAheadAndTranslation(t *testing.T) {
	loc := map[string]string{
		"item.use":   "Use",
		"item.equip": "Equip",
		"item.drop":  "Drop",
		"item.drink": "Drink",
		"item.give":  "Give to Ally",
	}
	m := gamewidget.Menu{
		Translate: func(key string) string { return loc[key] },
		Items: []gamewidget.MenuItem{
			{Separator: true},
			{ID: "use", TextKey: "item.use"},
			{ID: "equip", TextKey: "item.equip"},
			{ID: "drop", TextKey: "item.drop", Disabled: true},
			{ID: "drink", TextKey: "item.drink"},
			{ID: "give", TextKey: "item.give"},
			{ID: "describe", Text: "Describe"},
		},
	}
	if got := m.DisplayText(1); got != "Use" {
		t.Fatalf("DisplayText(1) = %q, want Use", got)
	}
	if got := m.DisplayText(6); got != "Describe" {
		t.Fatalf("DisplayText(6) = %q, want Describe", got)
	}
	// Type-ahead skips disabled "Drop" and lands on "Drink" (index 4).
	if got := m.TypeAhead(1, 'd'); got != 4 {
		t.Fatalf("TypeAhead(1, 'd') = %d, want 4 (Drink)", got)
	}
	// Pressing 'D' again cycles to "Describe" (index 6), then wraps back to "Drink" (4).
	if got := m.TypeAhead(4, 'D'); got != 6 {
		t.Fatalf("TypeAhead(4, 'D') = %d, want 6 (Describe)", got)
	}
	if got := m.TypeAhead(6, 'd'); got != 4 {
		t.Fatalf("TypeAhead(6, 'd') = %d, want 4 (Drink)", got)
	}
	if got := m.TypeAhead(1, 'z'); got != -1 {
		t.Fatalf("TypeAhead(1, 'z') = %d, want -1", got)
	}
	if got := m.TypeAhead(1, ' '); got != -1 {
		t.Fatalf("TypeAhead(1, ' ') = %d, want -1", got)
	}
}

func TestMenuPlacementFlipClampSafeAreaAndSheet(t *testing.T) {
	safe := core.Bounds{
		Origin: core.Point{X: 20, Y: 40},
		Size:   core.Size{Width: 360, Height: 260},
	}

	// 1. Places below owner when room exists.
	topOwner := core.Bounds{Origin: core.Point{X: 60, Y: 60}, Size: core.Size{Width: 120, Height: 32}}
	below := gamewidget.PlaceMenu(topOwner, safe, 160, 100)
	if below.Sheet || below.Bounds.Origin.Y != 92 {
		t.Fatalf("below placement = %+v, want Y=92 Sheet=false", below)
	}

	// 2. Flips above owner near bottom edge and stays inside safe area.
	bottomOwner := core.Bounds{Origin: core.Point{X: 300, Y: 250}, Size: core.Size{Width: 70, Height: 32}}
	above := gamewidget.PlaceMenu(bottomOwner, safe, 160, 110)
	if above.Sheet {
		t.Fatalf("expected flip above, not sheet: %+v", above)
	}
	if !(above.Bounds.Origin.Y+above.Bounds.Size.Height <= bottomOwner.Origin.Y+0.5) {
		t.Fatalf("did not flip above owner: menu=%+v owner=%+v", above.Bounds, bottomOwner)
	}
	if !(above.Bounds.Origin.X >= safe.Origin.X) || !(above.Bounds.Origin.X+above.Bounds.Size.Width <= safe.Origin.X+safe.Size.Width) {
		t.Fatalf("horizontal clamp escaped safe area: menu=%+v safe=%+v", above.Bounds, safe)
	}
	if !(above.Bounds.Origin.Y >= safe.Origin.Y) || !(above.Bounds.Origin.Y+above.Bounds.Size.Height <= safe.Origin.Y+safe.Size.Height) {
		t.Fatalf("vertical clamp escaped safe area: menu=%+v safe=%+v", above.Bounds, safe)
	}

	// 3. MenuSheet anchors along bottom edge of safe area.
	sheet := gamewidget.PlaceMenuSheet(safe, 120)
	if !sheet.Sheet {
		t.Fatal("PlaceMenuSheet should set Sheet=true")
	}
	if sheet.Bounds.Origin.X != safe.Origin.X || sheet.Bounds.Size.Width != safe.Size.Width {
		t.Fatalf("sheet horizontal bounds = %+v, want X=%v W=%v", sheet.Bounds, safe.Origin.X, safe.Size.Width)
	}
	if sheet.Bounds.Origin.Y+sheet.Bounds.Size.Height != safe.Origin.Y+safe.Size.Height {
		t.Fatalf("sheet did not anchor to safe bottom: %+v vs safe=%+v", sheet.Bounds, safe)
	}

	// 4. PlaceSubmenu opens right when room exists, flips left near right edge, and clamps inside safe.
	leftParent := core.Bounds{Origin: core.Point{X: 40, Y: 80}, Size: core.Size{Width: 120, Height: 32}}
	subRight := gamewidget.PlaceSubmenu(leftParent, safe, 140, 100)
	if subRight.Bounds.Origin.X != 160 {
		t.Fatalf("submenu right X = %v, want 160", subRight.Bounds.Origin.X)
	}
	rightParent := core.Bounds{Origin: core.Point{X: 260, Y: 220}, Size: core.Size{Width: 110, Height: 32}}
	subLeft := gamewidget.PlaceSubmenu(rightParent, safe, 140, 120)
	if !(subLeft.Bounds.Origin.X+subLeft.Bounds.Size.Width <= rightParent.Origin.X+0.5) {
		t.Fatalf("submenu did not flip left: %+v vs parent=%+v", subLeft.Bounds, rightParent)
	}
	if !(subLeft.Bounds.Origin.Y+subLeft.Bounds.Size.Height <= safe.Origin.Y+safe.Size.Height) {
		t.Fatalf("submenu bottom escaped safe area: %+v vs safe=%+v", subLeft.Bounds, safe)
	}

	// 5. Layers.OpenMenu respects SafeInsets and MenuSheet().
	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{Width: 400, Height: 320})
	layers := gamewidget.NewLayers(baseRoot)
	canvasBounds := core.Bounds{Size: core.Size{Width: 400, Height: 320}}
	layers.Layout(canvasBounds)

	menu := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "a", Text: "Alpha"},
		{ID: "b", Text: "Beta"},
		{ID: "c", Text: "Gamma"},
	}}
	opts := gamewidget.MenuAt(core.Bounds{Origin: core.Point{X: 330, Y: 250}, Size: core.Size{Width: 60, Height: 30}})
	opts.SafeInsets = core.Edges{Left: 16, Top: 32, Right: 16, Bottom: 24}
	layer := layers.OpenMenu(menu, opts, nil)
	mb := layer.MenuBounds()
	safeFromInsets := core.Bounds{Origin: core.Point{X: 16, Y: 32}, Size: core.Size{Width: 368, Height: 264}}
	if !(mb.Origin.X >= safeFromInsets.Origin.X) || !(mb.Origin.Y >= safeFromInsets.Origin.Y) ||
		!(mb.Origin.X+mb.Size.Width <= safeFromInsets.Origin.X+safeFromInsets.Size.Width) ||
		!(mb.Origin.Y+mb.Size.Height <= safeFromInsets.Origin.Y+safeFromInsets.Size.Height) {
		t.Fatalf("OpenMenu bounds %+v escaped safe insets %+v", mb, safeFromInsets)
	}
	if !(mb.Origin.Y+mb.Size.Height <= 250.5) {
		t.Fatalf("OpenMenu near bottom should flip above owner Y=250, got %+v", mb)
	}
	layer.Close()

	sheetOpts := gamewidget.MenuSheet()
	sheetOpts.SafeInsets = core.Edges{Left: 12, Top: 44, Right: 12, Bottom: 34}
	sheetLayer := layers.OpenMenu(menu, sheetOpts, nil)
	sb := sheetLayer.MenuBounds()
	if !sheetLayer.MenuSheet() {
		t.Fatal("MenuSheet layer should report MenuSheet() == true")
	}
	if sb.Origin.X != 12 || sb.Size.Width != 376 {
		t.Fatalf("MenuSheet X/W = %+v, want X=12 W=376", sb)
	}
	if sb.Origin.Y+sb.Size.Height != 320-34 {
		t.Fatalf("MenuSheet bottom = %v, want %v", sb.Origin.Y+sb.Size.Height, 320-34)
	}
	sheetLayer.Close()
}

func TestPopupMenuKeyboardSubmenuAndFocusRestore(t *testing.T) {
	slotA := &gamewidget.Button{Text: "Iron Sword", Width: 140, Height: 36}
	slotB := &gamewidget.Button{Text: "Potion", Width: 140, Height: 36}
	root := gamewidget.NewRoot(&gamewidget.VBox{
		Padding:  core.All(20),
		Spacing:  12,
		Children: []gamewidget.Widget{slotA, slotB},
	})
	layers := gamewidget.NewLayers(root)
	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.SetFocus(slotA)

	giveMenu := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "give_aria", Text: "Aria"},
		{ID: "give_disabled", Text: "Locked", Disabled: true},
		{ID: "give_bram", Text: "Bram"},
	}}
	menu := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "use", Text: "Use"},
		{ID: "equip", Text: "Equip", Check: gamewidget.CheckBox, Checked: true},
		{Separator: true},
		{ID: "drop", Text: "Drop", Disabled: true},
		{ID: "give", Text: "Give", Submenu: &giveMenu},
	}}

	var picked string
	closed := 0
	opts := gamewidget.MenuAt(slotA.Bounds())
	opts.OnClose = func() { closed++ }
	layer := layers.OpenMenu(menu, opts, func(id string) { picked = id })

	// Focus left base root and moved into popup (index 0 = "Use").
	if root.Focused() != nil {
		t.Fatalf("base root should clear focus while popup is open, got %v", root.Focused())
	}
	if layer.MenuSelectedIndex() != 0 {
		t.Fatalf("initial selected = %d, want 0", layer.MenuSelectedIndex())
	}

	// Down -> 1 (Equip); Down again skips separator (2) and disabled Drop (3) -> 4 (Give).
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
	if layer.MenuSelectedIndex() != 1 {
		t.Fatalf("after 1st Down = %d, want 1", layer.MenuSelectedIndex())
	}
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
	if layer.MenuSelectedIndex() != 4 {
		t.Fatalf("after 2nd Down = %d, want 4 (skipping separator & disabled)", layer.MenuSelectedIndex())
	}

	// Right opens Give submenu and selects its first enabled item (0 = Aria).
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowRight"})
	if layer.MenuDepth() != 2 || layer.MenuSelectedIndex() != 0 {
		t.Fatalf("after Right: depth=%d sel=%d, want depth=2 sel=0", layer.MenuDepth(), layer.MenuSelectedIndex())
	}
	// Type-ahead 'b' jumps over disabled "Locked" to "Bram" (index 2).
	layers.OnKeyDown(core.KeyEvent{Key: "b"})
	if layer.MenuSelectedIndex() != 2 {
		t.Fatalf("type-ahead 'b' sel = %d, want 2 (Bram)", layer.MenuSelectedIndex())
	}

	// Left closes ONLY the submenu and returns selection to parent "Give" (index 4).
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"})
	if layer.MenuDepth() != 1 || layer.MenuSelectedIndex() != 4 || layer.Closed() {
		t.Fatalf("after Left: depth=%d sel=%d closed=%v, want 1/4/false", layer.MenuDepth(), layer.MenuSelectedIndex(), layer.Closed())
	}

	// Re-open submenu with Enter, then close submenu with Escape, then close root popup with second Escape.
	layers.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if layer.MenuDepth() != 2 {
		t.Fatalf("Enter on submenu item should open submenu, depth=%d", layer.MenuDepth())
	}
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if layer.MenuDepth() != 1 || layer.Closed() {
		t.Fatalf("first Escape should close submenu only: depth=%d closed=%v", layer.MenuDepth(), layer.Closed())
	}
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if !layer.Closed() || closed != 1 || picked != "" {
		t.Fatalf("second Escape should close menu without selecting: closed=%v onClose=%d picked=%q", layer.Closed(), closed, picked)
	}
	if root.Focused() != slotA {
		t.Fatalf("focus not restored to slotA after Escape, got %v", root.Focused())
	}

	// Re-open, type-ahead 'g' -> Right -> Down (skips disabled Locked -> Bram) -> Enter selects "give_bram" and restores focus.
	layer2 := layers.OpenMenu(menu, gamewidget.MenuAt(slotA.Bounds()), func(id string) { picked = id })
	layers.OnKeyDown(core.KeyEvent{Key: "g"})
	if layer2.MenuSelectedIndex() != 4 {
		t.Fatalf("type-ahead 'g' = %d, want 4", layer2.MenuSelectedIndex())
	}
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowRight"})
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
	if layer2.MenuSelectedIndex() != 2 {
		t.Fatalf("Down in submenu = %d, want 2 (Bram)", layer2.MenuSelectedIndex())
	}
	layers.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if !layer2.Closed() || picked != "give_bram" {
		t.Fatalf("submenu confirm: closed=%v picked=%q, want true/give_bram", layer2.Closed(), picked)
	}
	if root.Focused() != slotA {
		t.Fatalf("focus not restored to slotA after selection, got %v", root.Focused())
	}
}

func TestPopupMenuGamepadSelectionSubmenuAndBack(t *testing.T) {
	sub := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "preset_ultra", Text: "Ultra"},
		{ID: "preset_extreme", Text: "Extreme"},
	}}
	var selected string
	dd := &gamewidget.Dropdown{
		Label: "Quality",
		Items: []gamewidget.MenuItem{
			{ID: "low", Text: "Low"},
			{ID: "medium", Text: "Medium"},
			{ID: "high", Text: "High", Disabled: true},
			{ID: "custom", Text: "Custom", Submenu: &sub},
		},
		Selected: 1,
		Width:    240,
		Height:   36,
		OnSelect: func(id string) { selected = id },
	}
	other := &gamewidget.Button{Text: "Back", Width: 240, Height: 36}
	root := gamewidget.NewRoot(&gamewidget.VBox{
		Padding:  core.All(24),
		Spacing:  12,
		Children: []gamewidget.Widget{dd, other},
	})
	layers := gamewidget.NewLayers(root)
	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.SetFocus(dd)
	layers.SyncGamepad(nil)

	step := func(axes [gamepad.AxisCount]float32, btns ...gamepad.Button) {
		layers.StepGamepad([]gamepad.Pad{makeMenuPad(1, axes, btns...)})
		layers.StepGamepad([]gamepad.Pad{makeMenuPad(1, [gamepad.AxisCount]float32{})})
	}

	// Press South on focused Dropdown -> opens popup layer starting on Selected=1 ("Medium").
	step([gamepad.AxisCount]float32{}, gamepad.ButtonSouth)
	if !dd.IsOpen() || layers.Len() != 2 {
		t.Fatalf("South should open Dropdown popup: open=%v layers=%d", dd.IsOpen(), layers.Len())
	}
	if layers.Top().MenuSelectedIndex() != 1 {
		t.Fatalf("dropdown popup should pre-select index 1, got %d", layers.Top().MenuSelectedIndex())
	}

	// Left stick down skips disabled "High" (2) and lands on "Custom" (3).
	var stickDown [gamepad.AxisCount]float32
	stickDown[gamepad.AxisLeftY] = 0.9
	step(stickDown)
	if layers.Top().MenuSelectedIndex() != 3 {
		t.Fatalf("stick down = %d, want 3 (Custom)", layers.Top().MenuSelectedIndex())
	}

	// D-pad Right opens Custom submenu.
	step([gamepad.AxisCount]float32{}, gamepad.ButtonDPadRight)
	if layers.Top().MenuDepth() != 2 {
		t.Fatalf("DPadRight should open submenu, depth=%d", layers.Top().MenuDepth())
	}

	// East closes submenu only, keeping dropdown open.
	step([gamepad.AxisCount]float32{}, gamepad.ButtonEast)
	if !dd.IsOpen() || layers.Top().MenuDepth() != 1 {
		t.Fatalf("East inside submenu should close submenu only: open=%v depth=%d", dd.IsOpen(), layers.Top().MenuDepth())
	}

	// D-pad Up -> Medium (1) -> Low (0), South selects "low" and restores focus to dd.
	step([gamepad.AxisCount]float32{}, gamepad.ButtonDPadUp)
	step([gamepad.AxisCount]float32{}, gamepad.ButtonDPadUp)
	step([gamepad.AxisCount]float32{}, gamepad.ButtonSouth)
	if dd.IsOpen() || selected != "low" || dd.Selected != 0 || dd.SelectedID() != "low" {
		t.Fatalf("after South select: open=%v selected=%q idx=%d", dd.IsOpen(), selected, dd.Selected)
	}
	if root.Focused() != dd {
		t.Fatalf("focus not restored to Dropdown after gamepad selection, got %v", root.Focused())
	}
}

func TestPopupMenuPointerTouchAndNonModalFallthrough(t *testing.T) {
	underClicks := 0
	underBtn := &gamewidget.Button{
		Text:    "Underneath",
		Width:   160,
		Height:  40,
		OnClick: func() { underClicks++ },
	}
	root := gamewidget.NewRoot(&gamewidget.Panel{
		Padding: core.Edges{Left: 420, Top: 40},
		Align:   gamewidget.AlignStart,
		Child:   underBtn,
	})
	layers := gamewidget.NewLayers(root)
	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.SetFocus(underBtn)

	sub := gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "sub_ok", Text: "Confirm Sub"}}}
	menu := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "a", Text: "Action A"},
		{Separator: true},
		{ID: "dis", Text: "Disabled", Disabled: true},
		{ID: "more", Text: "More", Submenu: &sub},
	}}

	// 1. Pointer hover opens submenu; clicking disabled/separator stays open; clicking submenu leaf selects.
	var picked string
	layer := layers.OpenMenu(menu, gamewidget.MenuAt(core.Bounds{Origin: core.Point{X: 40, Y: 40}, Size: core.Size{Width: 120, Height: 32}}), func(id string) {
		picked = id
	})
	// Click disabled item -> stays open.
	disPt := menuBoundsCenter(layer.MenuItemBounds(2))
	layers.OnPointerDown(disPt)
	layers.OnPointerUp(disPt)
	if layer.Closed() || picked != "" {
		t.Fatalf("clicking disabled item should keep menu open: closed=%v picked=%q", layer.Closed(), picked)
	}
	// Hover over "More" (index 3) -> opens submenu.
	morePt := menuBoundsCenter(layer.MenuItemBounds(3))
	layers.OnPointerMove(morePt)
	if layer.MenuDepth() != 2 {
		t.Fatalf("hovering submenu item should open submenu, depth=%d", layer.MenuDepth())
	}
	// Touch tap on submenu leaf selects "sub_ok".
	subItemPt := menuBoundsCenter(layer.MenuItemBounds(0))
	layers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 1, Position: subItemPt, Changed: true}}})
	layers.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 1, Position: subItemPt, Changed: true}}})
	if !layer.Closed() || picked != "sub_ok" {
		t.Fatalf("touch tap on submenu item: closed=%v picked=%q", layer.Closed(), picked)
	}
	if root.Focused() != underBtn {
		t.Fatalf("focus should restore to underBtn, got %v", root.Focused())
	}

	// 2. Non-modal popup focuses menu, closes on tap outside, restores focus, and lets tap reach underneath button.
	nonModalOpts := gamewidget.MenuAt(core.Bounds{Origin: core.Point{X: 40, Y: 40}, Size: core.Size{Width: 120, Height: 32}})
	nonModalOpts.Modal = false
	nmLayer := layers.OpenMenu(menu, nonModalOpts, func(id string) { picked = id })
	if root.Focused() != nil {
		t.Fatal("non-modal popup should move focus out of base root while open")
	}
	underPt := menuBoundsCenter(underBtn.Bounds())
	layers.OnPointerDown(underPt)
	layers.OnPointerUp(underPt)
	if !nmLayer.Closed() || underClicks != 1 {
		t.Fatalf("non-modal tap outside should close menu and pass click through: closed=%v underClicks=%d", nmLayer.Closed(), underClicks)
	}
	if root.Focused() != underBtn {
		t.Fatalf("focus should restore to underBtn after non-modal close, got %v", root.Focused())
	}

	// 3. Sheet-mode submenu back header closes submenu on tap.
	sheetLayer := layers.OpenMenu(menu, gamewidget.MenuSheet(), func(id string) { picked = id })
	sheetMorePt := menuBoundsCenter(sheetLayer.MenuItemBounds(3))
	layers.OnPress(core.PressEvent{Position: sheetMorePt})
	if sheetLayer.MenuDepth() != 2 {
		t.Fatalf("tapping submenu row in MenuSheet should push submenu, depth=%d", sheetLayer.MenuDepth())
	}
	sb := sheetLayer.SubmenuBounds()
	backPt := core.Point{X: sb.Origin.X + 40, Y: sb.Origin.Y + 20}
	layers.OnPress(core.PressEvent{Position: backPt})
	if sheetLayer.MenuDepth() != 1 || sheetLayer.Closed() {
		t.Fatalf("tapping sheet back header should return to root sheet: depth=%d closed=%v", sheetLayer.MenuDepth(), sheetLayer.Closed())
	}
	sheetLayer.Close()
}

func TestContextMenuDesktopRightClickAndTouchLongPress(t *testing.T) {
	var ctxEvents []string
	btnClicks := 0
	slotBtn := &gamewidget.Button{
		Text:    "Sword",
		Width:   120,
		Height:  44,
		OnClick: func() { btnClicks++ },
	}
	labelChild := &gamewidget.Label{Text: "Shield", Width: 120, Height: 44}
	slotPanel := &gamewidget.Panel{
		Width:   120,
		Height:  44,
		Child:   labelChild,
		Padding: core.All(4),
	}
	plainLabel := &gamewidget.Label{Text: "Amulet", Width: 120, Height: 44}

	root := gamewidget.NewRoot(&gamewidget.HBox{
		Padding:  core.All(20),
		Spacing:  16,
		Children: []gamewidget.Widget{slotBtn, slotPanel, plainLabel},
	})
	layers := gamewidget.NewLayers(root)
	layers.LongPressDuration = 400 * time.Millisecond

	slotBtn.OnContextMenu = func(p core.Point) {
		ctxEvents = append(ctxEvents, "sword")
		layers.OpenMenu(gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "equip_sword", Text: "Equip Sword"}}}, gamewidget.MenuAt(slotBtn.Bounds()), nil)
	}
	// Bubbling: right-clicking labelChild inside slotPanel hits slotPanel.OnContextMenu.
	slotPanel.OnContextMenu = func(p core.Point) {
		ctxEvents = append(ctxEvents, "shield")
		layers.OpenMenu(gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "equip_shield", Text: "Equip Shield"}}}, gamewidget.MenuAtPoint(p), nil)
	}
	// Root.SetContextMenu works on any widget without setting a struct field.
	root.SetContextMenu(plainLabel, func(p core.Point) {
		ctxEvents = append(ctxEvents, "amulet")
	})

	layers.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})

	// 1. Desktop right-click on slotBtn opens its context menu.
	swordPt := menuBoundsCenter(slotBtn.Bounds())
	if !layers.OnMouseDown(core.MouseButtonEvent{Button: core.MouseButtonRight, Position: swordPt}) {
		t.Fatal("right-click on slotBtn should be handled")
	}
	if len(ctxEvents) != 1 || ctxEvents[0] != "sword" || layers.Len() != 2 {
		t.Fatalf("after sword right-click: events=%v layers=%d", ctxEvents, layers.Len())
	}

	// 2. Right-clicking slotPanel while sword's menu is open closes sword's menu and opens shield's menu immediately.
	shieldPt := menuBoundsCenter(labelChild.Bounds())
	if !layers.OnMouseDown(core.MouseButtonEvent{Button: core.MouseButtonRight, Position: shieldPt}) {
		t.Fatal("right-click on shield child should bubble to slotPanel and switch menu")
	}
	if len(ctxEvents) != 2 || ctxEvents[1] != "shield" || layers.Len() != 2 {
		t.Fatalf("after shield right-click: events=%v layers=%d", ctxEvents, layers.Len())
	}
	layers.Pop()

	// 3. Root.SetContextMenu works on plainLabel.
	amuletPt := menuBoundsCenter(plainLabel.Bounds())
	if !layers.OnContextMenu(amuletPt) || len(ctxEvents) != 3 || ctxEvents[2] != "amulet" {
		t.Fatalf("SetContextMenu on plainLabel failed: events=%v", ctxEvents)
	}

	// 4. Touch long-press raises OnContextMenu and suppresses Button.OnClick on release.
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Time:    100 * time.Millisecond,
		Touches: []core.Touch{{ID: 7, Position: swordPt, Changed: true}},
	})
	if layers.Update(200 * time.Millisecond) {
		t.Fatal("200ms hold should not trigger 400ms long-press yet")
	}
	if !layers.Update(250 * time.Millisecond) {
		t.Fatal("450ms hold should trigger long-press OnContextMenu")
	}
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchEnd,
		Time:    550 * time.Millisecond,
		Touches: []core.Touch{{ID: 7, Position: swordPt, Changed: true}},
	})
	if len(ctxEvents) != 4 || ctxEvents[3] != "sword" {
		t.Fatalf("long-press events = %v, want 4th entry sword", ctxEvents)
	}
	if btnClicks != 0 {
		t.Fatalf("long-press should suppress Button.OnClick, got %d clicks", btnClicks)
	}
	layers.Pop()

	// 5. Moving finger beyond slop cancels long-press.
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Time:    1 * time.Second,
		Touches: []core.Touch{{ID: 8, Position: swordPt, Changed: true}},
	})
	layers.OnTouch(core.TouchEvent{
		Phase: core.TouchMove,
		Time:  1100 * time.Millisecond,
		Touches: []core.Touch{{
			ID:       8,
			Position: core.Point{X: swordPt.X + 30, Y: swordPt.Y},
			Changed:  true,
		}},
	})
	if layers.Update(600 * time.Millisecond) {
		t.Fatal("drag beyond move slop must cancel long-press")
	}
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchEnd,
		Time:    1700 * time.Millisecond,
		Touches: []core.Touch{{ID: 8, Position: core.Point{X: swordPt.X + 30, Y: swordPt.Y}, Changed: true}},
	})
	if len(ctxEvents) != 4 {
		t.Fatalf("canceled long-press should not emit context menu: %v", ctxEvents)
	}

	// 6. Keyboard Shift+F10 raises context menu on focused widget.
	root.SetFocus(slotBtn)
	if !layers.OnKeyDown(core.KeyEvent{Key: "F10", Modifiers: core.Modifiers{Shift: true}}) {
		t.Fatal("Shift+F10 should trigger context menu on focused widget")
	}
	if len(ctxEvents) != 5 || ctxEvents[4] != "sword" {
		t.Fatalf("Shift+F10 events = %v", ctxEvents)
	}
}

func TestDropdownAndMenuButtonStandaloneAndViewport(t *testing.T) {
	icon := makeIconPNG(t, color.RGBA{R: 56, G: 189, B: 248, A: 255}, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	var ddPicked, mbPicked string
	dd := &gamewidget.Dropdown{
		Items: []gamewidget.MenuItem{
			{ID: "720p", Text: "1280 x 720", Icon: icon},
			{ID: "1080p", Text: "1920 x 1080", Icon: icon},
		},
		Selected: 1,
		Width:    220,
		Height:   36,
		OnSelect: func(id string) { ddPicked = id },
	}
	mb := &gamewidget.MenuButton{
		Text: "Actions",
		Icon: icon,
		Menu: gamewidget.Menu{Items: []gamewidget.MenuItem{
			{ID: "save", Text: "Save", Check: gamewidget.CheckRadio, Checked: true},
			{ID: "load", Text: "Load", Check: gamewidget.CheckRadio},
		}},
		Width:    160,
		Height:   36,
		OnSelect: func(id string) { mbPicked = id },
	}
	// Standalone Root without Layers still opens and drives popups cleanly.
	vp := gamewidget.NewViewport(640, 360, gamewidget.ScaleFit)
	root := gamewidget.NewRoot(&gamewidget.VBox{
		Padding:  core.All(24),
		Spacing:  12,
		Children: []gamewidget.Widget{dd, mb},
	})
	root.Viewport = &vp
	root.Layout(core.Bounds{Size: core.Size{Width: 960, Height: 540}})

	if dd.SelectedID() != "1080p" || dd.SelectedText() != "1920 x 1080" {
		t.Fatalf("initial dropdown state: id=%q text=%q", dd.SelectedID(), dd.SelectedText())
	}
	root.SetFocus(dd)
	root.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if !dd.IsOpen() {
		t.Fatal("standalone Dropdown should open on Enter")
	}
	root.OnKeyDown(core.KeyEvent{Key: "ArrowUp"})
	root.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if dd.IsOpen() || ddPicked != "720p" || dd.Selected != 0 {
		t.Fatalf("standalone Dropdown pick: open=%v picked=%q sel=%d", dd.IsOpen(), ddPicked, dd.Selected)
	}
	if root.Focused() != dd {
		t.Fatalf("standalone Dropdown should restore focus, got %v", root.Focused())
	}

	root.SetFocus(mb)
	root.OnKeyDown(core.KeyEvent{Key: "Space"})
	if !mb.IsOpen() {
		t.Fatal("standalone MenuButton should open on Space")
	}
	root.OnKeyDown(core.KeyEvent{Key: "ArrowDown"})
	root.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if mb.IsOpen() || mbPicked != "load" {
		t.Fatalf("standalone MenuButton pick: open=%v picked=%q", mb.IsOpen(), mbPicked)
	}
}

func TestSettingsMenuDesktopUseDropdowns(t *testing.T) {
	var resChanged gamewidget.SettingsResolution
	sm := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{
		UseDropdowns: true,
		OnResolutionChange: func(r gamewidget.SettingsResolution) {
			resChanged = r
		},
	})
	sm.SetTab(gamewidget.SettingsTabVideo)
	layers := gamewidget.NewLayers(gamewidget.NewRoot(&gamewidget.Panel{Width: 800, Height: 600}))
	layers.Layout(core.Bounds{Size: core.Size{Width: 800, Height: 600}})
	layers.PushSettings(sm, gamewidget.LayerOptions{Modal: true, CloseOnBack: true})

	// Video tab option rows should be *gamewidget.Dropdown when UseDropdowns is enabled on desktop.
	var resDD *gamewidget.Dropdown
	var walk func(w gamewidget.Widget)
	walk = func(w gamewidget.Widget) {
		if w == nil {
			return
		}
		if dd, ok := w.(*gamewidget.Dropdown); ok && dd.Label == "Resolution" {
			resDD = dd
			return
		}
		if c, ok := w.(gamewidget.Container); ok {
			for _, ch := range c.ChildWidgets() {
				walk(ch)
			}
		}
	}
	walk(sm.Root().Child)
	if resDD == nil {
		t.Fatal("expected Resolution row to be a *gamewidget.Dropdown when UseDropdowns is true on desktop")
	}

	// Open Resolution dropdown via NavConfirm, move down twice (Native -> 960x540 -> 1280x720), confirm.
	sm.Root().SetFocus(resDD)
	layers.HandleAction(gamewidget.NavConfirm)
	if !resDD.IsOpen() || layers.Len() != 3 {
		t.Fatalf("expected SettingsMenu dropdown to open popup on Layers: open=%v layers=%d", resDD.IsOpen(), layers.Len())
	}
	layers.HandleAction(gamewidget.NavDown)
	layers.HandleAction(gamewidget.NavDown)
	layers.HandleAction(gamewidget.NavConfirm)
	if resDD.IsOpen() || resChanged.ID != "1280x720" || gamewidget.SettingsResolutionFrom(sm.Settings()) != "1280x720" {
		t.Fatalf("after dropdown pick: open=%v resChanged=%+v setting=%q", resDD.IsOpen(), resChanged, gamewidget.SettingsResolutionFrom(sm.Settings()))
	}

	// Left/Right still step the focused dropdown directly when closed.
	layers.HandleAction(gamewidget.NavRight)
	if gamewidget.SettingsResolutionFrom(sm.Settings()) != "1920x1080" {
		t.Fatalf("NavRight should still cycle resolution, got %q", gamewidget.SettingsResolutionFrom(sm.Settings()))
	}

	// Non-desktop Env keeps cycle Buttons even if UseDropdowns is true.
	var phoneSM *gamewidget.SettingsMenu
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneSM = gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{
			Env:          cx.Env(),
			UseDropdowns: true,
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone}))
	phoneSM.SetTab(gamewidget.SettingsTabVideo)
	foundDD := false
	var walkPhone func(w gamewidget.Widget)
	walkPhone = func(w gamewidget.Widget) {
		if w == nil {
			return
		}
		if _, ok := w.(*gamewidget.Dropdown); ok {
			foundDD = true
			return
		}
		if c, ok := w.(gamewidget.Container); ok {
			for _, ch := range c.ChildWidgets() {
				walkPhone(ch)
			}
		}
	}
	walkPhone(phoneSM.Root().Child)
	if foundDD {
		t.Fatal("non-desktop SettingsMenu should keep cycle buttons rather than desktop dropdowns")
	}
}

func TestDropdownAndContextMenuScreenshots(t *testing.T) {
	const w, h = 640, 360

	iconDisplay := makeIconPNG(t, color.RGBA{R: 56, G: 189, B: 248, A: 255}, color.RGBA{R: 224, G: 242, B: 254, A: 255})
	iconQuality := makeIconPNG(t, color.RGBA{R: 251, G: 191, B: 36, A: 255}, color.RGBA{R: 254, G: 243, B: 199, A: 255})
	iconUse := makeIconPNG(t, color.RGBA{R: 52, G: 211, B: 153, A: 255}, color.RGBA{R: 209, G: 250, B: 229, A: 255})
	iconEquip := makeIconPNG(t, color.RGBA{R: 96, G: 165, B: 250, A: 255}, color.RGBA{R: 219, G: 234, B: 254, A: 255})
	iconDrop := makeIconPNG(t, color.RGBA{R: 248, G: 113, B: 113, A: 255}, color.RGBA{R: 254, G: 226, B: 226, A: 255})
	iconGive := makeIconPNG(t, color.RGBA{R: 192, G: 132, B: 252, A: 255}, color.RGBA{R: 243, G: 232, B: 255, A: 255})

	// --- Scene 1: Options screen with closed vs open Dropdown ---
	resDD := &gamewidget.Dropdown{
		Label: "Resolution",
		Items: []gamewidget.MenuItem{
			{ID: "1280x720", Text: "1280 × 720", Icon: iconDisplay},
			{ID: "1920x1080", Text: "1920 × 1080", Icon: iconDisplay},
			{ID: "2560x1440", Text: "2560 × 1440", Icon: iconDisplay},
			{ID: "3840x2160", Text: "3840 × 2160 (4K)", Icon: iconDisplay, Disabled: true},
		},
		Selected: 1,
		Height:   38,
	}
	qualityDD := &gamewidget.Dropdown{
		Label: "Graphics Preset",
		Items: []gamewidget.MenuItem{
			{ID: "low", Text: "Low", Icon: iconQuality},
			{ID: "medium", Text: "Medium", Icon: iconQuality},
			{ID: "high", Text: "High", Icon: iconQuality},
			{ID: "ultra", Text: "Ultra", Icon: iconQuality},
		},
		Selected: 2,
		Height:   38,
	}
	modeDD := &gamewidget.Dropdown{
		Label: "Window Mode",
		Items: []gamewidget.MenuItem{
			{ID: "windowed", Text: "Windowed"},
			{ID: "borderless", Text: "Borderless Fullscreen"},
			{ID: "fullscreen", Text: "Fullscreen"},
		},
		Selected: 1,
		Height:   38,
	}
	optionsRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0b1120),
		Border:     core.Transparent,
		Align:      gamewidget.AlignCenter,
		Child: &gamewidget.Panel{
			Width:   460,
			Padding: core.All(20),
			Child: &gamewidget.VBox{
				Spacing: 12,
				Align:   gamewidget.AlignStretch,
				Children: []gamewidget.Widget{
					&gamewidget.Label{
						Text:      "Display Options",
						Font:      core.Font{Size: 20, Weight: core.FontWeightBold},
						TextAlign: core.TextAlignCenter,
						Height:    28,
					},
					resDD,
					qualityDD,
					modeDD,
					&gamewidget.HBox{
						Spacing: 12,
						Justify: gamewidget.JustifyEnd,
						Children: []gamewidget.Widget{
							&gamewidget.Button{Text: "Reset", Width: 110, Height: 34},
							&gamewidget.Button{Text: "Apply", Width: 110, Height: 34},
						},
					},
				},
			},
		},
	})
	optionsLayers := gamewidget.NewLayers(optionsRoot)
	optionsLayers.Layout(core.Bounds{Size: core.Size{Width: w, Height: h}})
	optionsRoot.SetFocus(resDD)

	// --- Scene 2: RPG inventory grid with item context menu & submenu ---
	slotNames := []string{
		"Sunblade", "Iron Shield", "Health Potion", "Antidote",
		"Rune Ring", "Traveler Cloak", "Lantern", "Old Key",
	}
	slots := make([]gamewidget.Widget, len(slotNames))
	for i, name := range slotNames {
		slots[i] = &gamewidget.Button{Text: name, Height: 54}
	}
	swordSlot := slots[0].(*gamewidget.Button)
	invRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0f172a),
		Border:     core.Transparent,
		Padding:    core.All(24),
		Child: &gamewidget.VBox{
			Spacing: 14,
			Align:   gamewidget.AlignStretch,
			Children: []gamewidget.Widget{
				&gamewidget.Label{
					Text:   "Inventory  (Right-click or long-press an item)",
					Font:   core.Font{Size: 18, Weight: core.FontWeightBold},
					Height: 26,
				},
				&gamewidget.Grid{
					Columns:  4,
					Spacing:  12,
					Children: slots,
				},
			},
		},
	})
	invLayers := gamewidget.NewLayers(invRoot)
	giveMenu := gamewidget.Menu{Items: []gamewidget.MenuItem{
		{ID: "give_aria", Text: "Aria (Ranger)", Check: gamewidget.CheckRadio, Checked: true},
		{ID: "give_bram", Text: "Bram (Knight)", Check: gamewidget.CheckRadio},
		{ID: "give_lyra", Text: "Lyra (Mage)", Check: gamewidget.CheckRadio},
	}}
	swordSlot.OnContextMenu = func(_ core.Point) {
		invLayers.OpenMenu(gamewidget.Menu{Items: []gamewidget.MenuItem{
			{ID: "use", Text: "Inspect", Icon: iconUse},
			{ID: "equip", Text: "Equipped", Icon: iconEquip, Check: gamewidget.CheckBox, Checked: true},
			{Separator: true},
			{ID: "drop", Text: "Drop (Quest Item)", Icon: iconDrop, Disabled: true},
			{ID: "give", Text: "Give to Ally", Icon: iconGive, Submenu: &giveMenu},
		}}, gamewidget.MenuAt(swordSlot.Bounds()), nil)
	}
	invLayers.Layout(core.Bounds{Size: core.Size{Width: w, Height: h}})
	invRoot.SetFocus(swordSlot)

	activeLayers := optionsLayers
	var redrawSig *core.Signal[int]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "dropdown-menu-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = redrawSig.Get()
				activeLayers.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("dropdown-menus/options-before")

	app.Post(func() {
		optionsLayers.HandleAction(gamewidget.NavConfirm) // open Resolution dropdown
		optionsLayers.HandleAction(gamewidget.NavDown)    // highlight 2560 x 1440
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("dropdown-menus/options-after")

	app.Post(func() {
		activeLayers = invLayers
		redrawSig.Set(2)
	})
	app.Settle()
	app.Screenshot("dropdown-menus/context-menu-before")

	app.Post(func() {
		invLayers.OnMouseDown(core.MouseButtonEvent{
			Button:   core.MouseButtonRight,
			Position: menuBoundsCenter(swordSlot.Bounds()),
		})
		invLayers.HandleAction(gamewidget.NavDown)  // Equipped
		invLayers.HandleAction(gamewidget.NavDown)  // skips separator & disabled Drop -> Give to Ally
		invLayers.HandleAction(gamewidget.NavRight) // open Give to Ally submenu
		redrawSig.Set(3)
	})
	app.Settle()
	app.Screenshot("dropdown-menus/context-menu-after")
}

func TestMenuEdgeCasesCyclesClampingReentrancyAndLongPress(t *testing.T) {
	// 1. Empty items, all-disabled/all-separator items, negative/out-of-range Selected.
	emptyDD := &gamewidget.Dropdown{Placeholder: "None", Selected: -5, Width: 160, Height: 32}
	emptyMB := &gamewidget.MenuButton{Text: "Empty", Width: 120, Height: 32}
	allDisDD := &gamewidget.Dropdown{
		Items: []gamewidget.MenuItem{
			{Separator: true},
			{ID: "x", Text: "Disabled", Disabled: true},
		},
		Selected:    99,
		Placeholder: "Pick",
		Width:       160,
		Height:      32,
	}
	root := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{emptyDD, emptyMB, allDisDD}})
	layers := gamewidget.NewLayers(root)
	layers.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})

	if emptyDD.SelectedID() != "" || emptyDD.SelectedText() != "None" {
		t.Fatalf("negative Selected: id=%q text=%q", emptyDD.SelectedID(), emptyDD.SelectedText())
	}
	if emptyDD.Open() != nil || emptyDD.IsOpen() {
		t.Fatal("empty Dropdown should not open")
	}
	if emptyMB.Open() != nil || emptyMB.IsOpen() {
		t.Fatal("empty MenuButton should not open")
	}
	if layers.OpenMenu(gamewidget.Menu{}, gamewidget.MenuAt(core.Bounds{}), nil) != nil {
		t.Fatal("empty OpenMenu should return nil")
	}
	if allDisDD.SelectedID() != "" || allDisDD.SelectedText() != "Pick" {
		t.Fatalf("out-of-range Selected: id=%q text=%q", allDisDD.SelectedID(), allDisDD.SelectedText())
	}
	disLayer := allDisDD.Open()
	if disLayer == nil || disLayer.MenuSelectedIndex() != -1 {
		t.Fatalf("all-disabled dropdown should open with selected=-1, got layer=%v sel=%d", disLayer, disLayer.MenuSelectedIndex())
	}
	layers.HandleAction(gamewidget.NavDown)
	layers.HandleAction(gamewidget.NavConfirm)
	if disLayer.Closed() {
		t.Fatal("confirming with no selectable items should not crash or select")
	}
	layers.HandleAction(gamewidget.NavBack)
	if !disLayer.Closed() {
		t.Fatal("NavBack should close all-disabled menu")
	}

	// 2. Cyclic submenu graphs (self-cycle and 2-cycle) and deep chain cap.
	var selfMenu gamewidget.Menu
	selfMenu.Items = []gamewidget.MenuItem{{ID: "loop", Text: "Loop", Submenu: &selfMenu}}
	selfLayer := layers.OpenMenu(selfMenu, gamewidget.MenuAt(core.Bounds{Size: core.Size{Width: 100, Height: 30}}), nil)
	layers.HandleAction(gamewidget.NavRight)
	if selfLayer.MenuDepth() != 1 {
		t.Fatalf("self-cyclic submenu should be refused, depth=%d", selfLayer.MenuDepth())
	}
	selfLayer.Close()

	var cycA, cycB gamewidget.Menu
	cycA.Items = []gamewidget.MenuItem{{ID: "to_b", Text: "To B", Submenu: &cycB}}
	cycB.Items = []gamewidget.MenuItem{{ID: "to_a", Text: "To A", Submenu: &cycA}}
	cycLayer := layers.OpenMenu(cycA, gamewidget.MenuAt(core.Bounds{Size: core.Size{Width: 100, Height: 30}}), nil)
	layers.HandleAction(gamewidget.NavRight) // depth 2 (B)
	layers.HandleAction(gamewidget.NavRight) // back to A -> refused
	if cycLayer.MenuDepth() != 2 {
		t.Fatalf("2-cycle submenu should stop at depth 2, got %d", cycLayer.MenuDepth())
	}
	cycLayer.Close()

	// Deep acyclic chain of 25 levels should stop at max depth (16).
	deep := &gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "leaf", Text: "Leaf"}}}
	for range 25 {
		deep = &gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "next", Text: "Next", Submenu: deep}}}
	}
	deepLayer := layers.OpenMenu(*deep, gamewidget.MenuAt(core.Bounds{Size: core.Size{Width: 100, Height: 30}}), nil)
	for range 30 {
		layers.HandleAction(gamewidget.NavRight)
	}
	if deepLayer.MenuDepth() > 16 {
		t.Fatalf("deep submenu chain should be capped, depth=%d", deepLayer.MenuDepth())
	}
	deepLayer.Close()

	// 3. Placement NaN / Inf / negative / 0x0 / owner-below-safe clamping.
	nan := core.Points(math.NaN())
	posInf := core.Points(math.Inf(1))
	negInf := core.Points(math.Inf(-1))
	checkFiniteBounds := func(name string, b core.Bounds) {
		t.Helper()
		vals := []float64{float64(b.Origin.X), float64(b.Origin.Y), float64(b.Size.Width), float64(b.Size.Height)}
		for _, v := range vals {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("%s returned non-finite bounds: %+v", name, b)
			}
		}
		if !(b.Size.Width >= 0) || !(b.Size.Height >= 0) {
			t.Fatalf("%s returned negative size: %+v", name, b)
		}
	}
	checkFiniteBounds("PlaceMenu zero safe", gamewidget.PlaceMenu(core.Bounds{Origin: core.Point{X: 10, Y: 10}}, core.Bounds{}, 120, 80).Bounds)
	checkFiniteBounds("PlaceMenu NaN/Inf", gamewidget.PlaceMenu(
		core.Bounds{Origin: core.Point{X: nan, Y: posInf}, Size: core.Size{Width: negInf, Height: nan}},
		core.Bounds{Origin: core.Point{X: nan, Y: 0}, Size: core.Size{Width: 200, Height: posInf}},
		nan, -50,
	).Bounds)
	checkFiniteBounds("PlaceMenuSheet NaN", gamewidget.PlaceMenuSheet(core.Bounds{Size: core.Size{Width: nan, Height: -10}}, posInf).Bounds)
	checkFiniteBounds("PlaceSubmenu NaN", gamewidget.PlaceSubmenu(core.Bounds{Origin: core.Point{X: nan, Y: negInf}}, core.Bounds{Size: core.Size{Width: 100, Height: 100}}, posInf, nan).Bounds)
	belowSafe := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 300, Height: 200}}
	farOwner := core.Bounds{Origin: core.Point{X: 50, Y: 900}, Size: core.Size{Width: 100, Height: 30}}
	clamped := gamewidget.PlaceMenu(farOwner, belowSafe, 120, 80)
	if !(clamped.Bounds.Origin.Y+clamped.Bounds.Size.Height <= belowSafe.Origin.Y+belowSafe.Size.Height) {
		t.Fatalf("PlaceMenu with owner far below safe escaped bottom: %+v", clamped.Bounds)
	}

	// 4. Focus restoration when anchor widget is unmounted (standalone Root and Layers).
	anchorA := &gamewidget.Dropdown{
		Items:  []gamewidget.MenuItem{{ID: "a", Text: "A"}},
		Width:  120,
		Height: 32,
	}
	survivor := &gamewidget.Button{Text: "Survivor", Width: 120, Height: 32}
	box := &gamewidget.VBox{Children: []gamewidget.Widget{anchorA, survivor}}
	standalone := gamewidget.NewRoot(box)
	standalone.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	standalone.SetFocus(anchorA)
	anchorA.Open()
	if !anchorA.IsOpen() {
		t.Fatal("standalone dropdown should be open")
	}
	// Unmount anchorA before closing popup.
	box.Children = []gamewidget.Widget{survivor}
	standalone.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	anchorA.Close()
	if standalone.Focused() != survivor {
		t.Fatalf("closing standalone popup after unmounting anchor should fall back to survivor, got %v", standalone.Focused())
	}

	// 5. Re-entrancy: reopening dropdown from inside OnSelect.
	var reentrantDD *gamewidget.Dropdown
	reopenCount := 0
	reentrantDD = &gamewidget.Dropdown{
		Items: []gamewidget.MenuItem{
			{ID: "first", Text: "First"},
			{ID: "second", Text: "Second"},
		},
		Width:  160,
		Height: 32,
		OnSelect: func(id string) {
			if id == "first" && reopenCount == 0 {
				reopenCount++
				reentrantDD.Open()
			}
		},
	}
	reRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{reentrantDD}})
	reLayers := gamewidget.NewLayers(reRoot)
	reLayers.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	reentrantDD.Open()
	reLayers.HandleAction(gamewidget.NavConfirm) // picks "first" -> re-opens inside OnSelect
	if reopenCount != 1 || !reentrantDD.IsOpen() {
		t.Fatalf("re-entrant Open inside OnSelect failed: reopenCount=%d isOpen=%v", reopenCount, reentrantDD.IsOpen())
	}
	reentrantDD.Close()

	// 6. MenuSheet back header row tap closes submenu and returns to root sheet.
	sheetSub := gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "s1", Text: "Sub Item"}}}
	sheetMenu := gamewidget.Menu{Items: []gamewidget.MenuItem{{ID: "parent", Text: "More", Submenu: &sheetSub}}}
	sheetLayer := reLayers.OpenMenu(sheetMenu, gamewidget.MenuSheet(), nil)
	reLayers.HandleAction(gamewidget.NavRight)
	if sheetLayer.MenuDepth() != 2 || !sheetLayer.MenuSheet() {
		t.Fatalf("expected sheet submenu depth=2, got depth=%d sheet=%v", sheetLayer.MenuDepth(), sheetLayer.MenuSheet())
	}
	// Back header sits at top of the sheet panel above item 0.
	sb := sheetLayer.SubmenuBounds()
	backTap := core.Point{X: sb.Origin.X + sb.Size.Width/2, Y: sb.Origin.Y + 20}
	reLayers.OnPointerDown(backTap)
	reLayers.OnPointerUp(backTap)
	if sheetLayer.MenuDepth() != 1 || sheetLayer.Closed() {
		t.Fatalf("tapping sheet back header should return to root sheet: depth=%d closed=%v", sheetLayer.MenuDepth(), sheetLayer.Closed())
	}
	sheetLayer.Close()

	// 7. Touch long-press: cancel on move, cancel on touch up, cancel on unmount, AND no interference on normal Button.
	plainClicks := 0
	plainBtn := &gamewidget.Button{Text: "Plain", Width: 120, Height: 40, OnClick: func() { plainClicks++ }}
	ctxCalls := 0
	ctxBtn := &gamewidget.Button{Text: "WithCtx", Width: 120, Height: 40, OnContextMenu: func(core.Point) { ctxCalls++ }}
	touchBox := &gamewidget.VBox{Spacing: 8, Children: []gamewidget.Widget{plainBtn, ctxBtn}}
	touchRoot := gamewidget.NewRoot(touchBox)
	touchLayers := gamewidget.NewLayers(touchRoot)
	touchLayers.LongPressDuration = 200 * time.Millisecond
	touchLayers.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})

	// Holding plain button > 200ms with no OnContextMenu should still click on release.
	plainPt := menuBoundsCenter(plainBtn.Bounds())
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 1, Position: plainPt, Changed: true}}})
	touchLayers.Update(300 * time.Millisecond)
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 1, Position: plainPt, Changed: true}}})
	if plainClicks != 1 {
		t.Fatalf("holding button without OnContextMenu should still click on TouchEnd, got clicks=%d", plainClicks)
	}

	// Touch up before threshold does not fire OnContextMenu.
	ctxPt := menuBoundsCenter(ctxBtn.Bounds())
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 2, Position: ctxPt, Changed: true}}})
	touchLayers.Update(100 * time.Millisecond)
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 2, Position: ctxPt, Changed: true}}})
	if ctxCalls != 0 {
		t.Fatalf("releasing touch before threshold should not trigger OnContextMenu, got %d", ctxCalls)
	}

	// Unmounting widget while touch is held prevents OnContextMenu from firing.
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchStart, Touches: []core.Touch{{ID: 3, Position: ctxPt, Changed: true}}})
	touchBox.Children = []gamewidget.Widget{plainBtn}
	touchLayers.Layout(core.Bounds{Size: core.Size{Width: 400, Height: 300}})
	touchLayers.Update(300 * time.Millisecond)
	touchLayers.OnTouch(core.TouchEvent{Phase: core.TouchEnd, Touches: []core.Touch{{ID: 3, Position: ctxPt, Changed: true}}})
	if ctxCalls != 0 {
		t.Fatalf("unmounted widget should not receive OnContextMenu, got %d", ctxCalls)
	}

	// 8. Non-zero Root.bounds.Origin without Viewport does not double-offset Dropdown anchor.
	offDD := &gamewidget.Dropdown{
		Items:  []gamewidget.MenuItem{{ID: "x", Text: "Option X"}},
		Width:  140,
		Height: 32,
	}
	offRoot := gamewidget.NewRoot(&gamewidget.Panel{Align: gamewidget.AlignStart, Child: offDD})
	offLayers := gamewidget.NewLayers(offRoot)
	offLayers.Layout(core.Bounds{Origin: core.Point{X: 100, Y: 50}, Size: core.Size{Width: 400, Height: 300}})
	offLayer := offDD.Open()
	mb := offLayer.MenuBounds()
	if mb.Origin.X != offDD.Bounds().Origin.X {
		t.Fatalf("non-zero origin root double-offset popup: popup.X=%v dropdown.X=%v", mb.Origin.X, offDD.Bounds().Origin.X)
	}
	offLayer.Close()
}

package gamewidget_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"

	// Link NSGo's native test host so `go tool nsgo test -target macos ./pkg/gameui` captures real screenshots.
	_ "github.com/nsgo-dev/nsgo"
)

func TestOnScreenKeyboardGamepadOnlyFlowAndFocusRestore(t *testing.T) {
	tracker := input.NewDeviceTracker(nil, input.DeviceGamepadXbox)

	nameField := &gamewidget.TextField{
		Placeholder: "Hero name",
		MaxLength:   16,
		Keyboard:    gamewidget.KeyboardText,
		Filter:      gamewidget.FilterPrintable,
		Height:      40,
	}
	startClicks := 0
	startBtn := &gamewidget.Button{
		Text:    "Start Adventure",
		Height:  42,
		OnClick: func() { startClicks++ },
	}
	panel := &gamewidget.Panel{
		Width:   340,
		Padding: core.All(20),
		Child: &gamewidget.VBox{
			Spacing: 12,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "New Game", Height: 28},
				nameField,
				startBtn,
			},
		},
	}
	root := gamewidget.NewRoot(&gamewidget.Panel{
		Align: gamewidget.AlignCenter,
		Child: panel,
	})
	root.DeviceTracker = tracker
	root.HasHardwareKeyboard = func() bool { return false }

	nav := gamewidget.NewSpatialNavigator(root)
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	root.Layout(bounds)

	// 1. Navigate to TextField using gamepad D-pad only.
	if !nav.HandleAction(gamewidget.NavDown) {
		t.Fatalf("expected NavDown to focus first widget")
	}
	if root.Focused() != nameField {
		t.Fatalf("focused = %T, want nameField", root.Focused())
	}

	// 2. Confirm on TextField opens OnScreenKeyboard on the modal layer.
	if !nav.HandleAction(gamewidget.NavConfirm) {
		t.Fatalf("expected NavConfirm on TextField to open OnScreenKeyboard")
	}
	osk := root.OnScreenKeyboard
	if osk == nil || !osk.IsOpen() {
		t.Fatalf("expected OnScreenKeyboard to be open after gamepad NavConfirm")
	}
	if osk.ActiveLayout() != gamewidget.OSKLayoutQWERTY {
		t.Fatalf("active layout = %v, want qwerty", osk.ActiveLayout())
	}

	// 3. While OSK is open, clicking Start button behind the overlay is blocked.
	sb := startBtn.Bounds()
	root.OnPress(core.PressEvent{
		Position: core.Point{X: sb.Origin.X + sb.Size.Width/2, Y: sb.Origin.Y + sb.Size.Height/2},
	})
	if startClicks != 0 {
		t.Fatalf("Start button behind modal OSK was clicked %d times, want 0", startClicks)
	}

	// 4. Enter text using only gamepad buttons:
	// Initial key focus is 'q'. Toggle Shift (LB) -> 'Q', press South -> "Q".
	if !root.HandleGamepadButton(gamepad.ButtonLB) {
		t.Fatalf("ButtonLB (Shift) not handled")
	}
	if !osk.Shifted() {
		t.Fatalf("expected Shifted() == true")
	}
	if !root.HandleGamepadButton(gamepad.ButtonSouth) {
		t.Fatalf("ButtonSouth (Confirm 'Q') not handled")
	}
	// Shift off, move right twice ('w' -> 'e'), confirm 'e'.
	root.HandleGamepadButton(gamepad.ButtonLB)
	root.HandleGamepadButton(gamepad.ButtonDPadRight)
	root.HandleGamepadButton(gamepad.ButtonDPadRight)
	root.HandleGamepadButton(gamepad.ButtonSouth)
	// Insert space (North), type 'e' again, delete it with Backspace (West), type 'x' (down to 'd', down to 'c', left to 'x').
	root.HandleGamepadButton(gamepad.ButtonNorth) // "Qe "
	root.HandleGamepadButton(gamepad.ButtonSouth) // "Qe e"
	root.HandleGamepadButton(gamepad.ButtonWest)  // "Qe "
	root.HandleGamepadButton(gamepad.ButtonWest)  // "Qe"
	// Move down to 'd' and confirm -> "Qed".
	root.HandleGamepadButton(gamepad.ButtonDPadDown)
	root.HandleGamepadButton(gamepad.ButtonSouth)

	if got := nameField.Value(); got != "Qed" {
		t.Fatalf("entered text = %q, want %q", got, "Qed")
	}

	// Render with OSK open to verify full drawing pipeline.
	root.Draw(new(core.Drawing), bounds)

	// 5. Close with Done (Start button) and verify focus is restored to nameField.
	doneCalled := ""
	osk.OnDone = func(s string) { doneCalled = s }
	if !root.HandleGamepadButton(gamepad.ButtonStart) {
		t.Fatalf("ButtonStart (Done) not handled")
	}
	if osk.IsOpen() {
		t.Fatalf("expected OnScreenKeyboard to be closed after Done")
	}
	if doneCalled != "Qed" {
		t.Fatalf("OnDone got %q, want %q", doneCalled, "Qed")
	}
	if root.Focused() != nameField {
		t.Fatalf("focus after OSK close = %T, want nameField restored", root.Focused())
	}

	// 6. After OSK closes, gamepad D-pad navigates normally to Start button and activates it.
	nav.HandleAction(gamewidget.NavDown)
	if root.Focused() != startBtn {
		t.Fatalf("after NavDown focused = %T, want startBtn", root.Focused())
	}
	nav.HandleAction(gamewidget.NavConfirm)
	if startClicks != 1 {
		t.Fatalf("startClicks = %d, want 1", startClicks)
	}
}

func TestOnScreenKeyboardLocaleLayouts(t *testing.T) {
	if got := gamewidget.OSKLayoutForLocale("en-US", gamewidget.KeyboardText); got != gamewidget.OSKLayoutQWERTY {
		t.Fatalf("en-US text = %v, want qwerty", got)
	}
	if got := gamewidget.OSKLayoutForLocale("fr-FR", gamewidget.KeyboardText); got != gamewidget.OSKLayoutAZERTY {
		t.Fatalf("fr-FR text = %v, want azerty", got)
	}
	if got := gamewidget.OSKLayoutForLocale("fr", gamewidget.KeyboardNumber); got != gamewidget.OSKLayoutNumeric {
		t.Fatalf("fr number = %v, want numeric", got)
	}

	// French locale opens AZERTY with 'a' focused first; moving right reaches 'z'.
	frField := &gamewidget.TextField{Placeholder: "Nom", Height: 36}
	root := gamewidget.NewRoot(&gamewidget.Panel{Child: frField})
	root.Locale = "fr-FR"
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.OpenOnScreenKeyboard(frField)

	if root.OnScreenKeyboard.ActiveLayout() != gamewidget.OSKLayoutAZERTY {
		t.Fatalf("fr-FR layout = %v, want azerty", root.OnScreenKeyboard.ActiveLayout())
	}
	if got := root.OnScreenKeyboard.FocusedKey(); got != "a" {
		t.Fatalf("AZERTY initial focused key = %q, want %q", got, "a")
	}
	root.HandleGamepadButton(gamepad.ButtonSouth)     // "a"
	root.HandleGamepadButton(gamepad.ButtonDPadRight) // focus 'z'
	root.HandleGamepadButton(gamepad.ButtonSouth)     // "az"
	root.HandleGamepadButton(gamepad.ButtonEast)      // Cancel closes and restores focus
	if frField.Value() != "az" {
		t.Fatalf("AZERTY entered = %q, want %q", frField.Value(), "az")
	}
	if root.OnScreenKeyboard.IsOpen() {
		t.Fatalf("expected OSK closed after Cancel")
	}
	if root.Focused() != frField {
		t.Fatalf("expected focus restored to frField after Cancel")
	}

	// Numeric keyboard hint opens Numeric keypad.
	numField := &gamewidget.TextField{Placeholder: "Seed", Keyboard: gamewidget.KeyboardNumber, Filter: gamewidget.FilterDigits, Height: 36}
	numRoot := gamewidget.NewRoot(&gamewidget.Panel{Child: numField})
	numRoot.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	numRoot.OpenOnScreenKeyboard(numField)
	if numRoot.OnScreenKeyboard.ActiveLayout() != gamewidget.OSKLayoutNumeric {
		t.Fatalf("numeric layout = %v, want numeric", numRoot.OnScreenKeyboard.ActiveLayout())
	}
	if got := numRoot.OnScreenKeyboard.FocusedKey(); got != "1" {
		t.Fatalf("numeric initial key = %q, want %q", got, "1")
	}
	numRoot.HandleGamepadButton(gamepad.ButtonSouth)    // "1"
	numRoot.HandleGamepadButton(gamepad.ButtonDPadDown) // focus "4"
	numRoot.HandleGamepadButton(gamepad.ButtonSouth)    // "14"
	numRoot.HandleGamepadButton(gamepad.ButtonStart)    // Done
	if numField.Value() != "14" {
		t.Fatalf("numeric entered = %q, want %q", numField.Value(), "14")
	}
}

func TestGridWidgetLayoutAndSpatialNavigation(t *testing.T) {
	buttons := make([]*gamewidget.Button, 6)
	children := make([]gamewidget.Widget, 6)
	for i := range 6 {
		buttons[i] = &gamewidget.Button{Text: string(rune('A' + i))}
		children[i] = buttons[i]
	}
	grid := &gamewidget.Grid{
		Columns:  3,
		Spacing:  8,
		Padding:  core.All(10),
		Width:    300,
		Height:   120,
		Children: children,
	}
	root := gamewidget.NewRoot(grid)
	nav := gamewidget.NewSpatialNavigator(root)
	root.Layout(core.Bounds{Size: core.Size{Width: 300, Height: 120}})

	// Verify deterministic 2-row x 3-col geometry.
	if buttons[0].Bounds().Origin.Y != buttons[1].Bounds().Origin.Y {
		t.Fatalf("row 0 Y mismatch: %v vs %v", buttons[0].Bounds(), buttons[1].Bounds())
	}
	if !(buttons[3].Bounds().Origin.Y > buttons[0].Bounds().Origin.Y) {
		t.Fatalf("row 1 should be below row 0: %v vs %v", buttons[3].Bounds(), buttons[0].Bounds())
	}

	root.SetFocus(buttons[0])
	nav.HandleAction(gamewidget.NavRight)
	if root.Focused() != buttons[1] {
		t.Fatalf("after NavRight focused = %v, want buttons[1]", root.Focused())
	}
	nav.HandleAction(gamewidget.NavDown)
	if root.Focused() != buttons[4] {
		t.Fatalf("after NavDown focused = %v, want buttons[4]", root.Focused())
	}
}

func TestNameEntryScreenWithAndWithoutOSK(t *testing.T) {
	const w, h = 800, 520
	var root *gamewidget.Root
	var field *gamewidget.TextField
	var redrawSig *core.Signal[int]

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		field = &gamewidget.TextField{
			TestID:      "hero_name",
			Text:        "Kira",
			Placeholder: "Enter hero name...",
			MaxLength:   16,
			Keyboard:    gamewidget.KeyboardText,
			Filter:      gamewidget.FilterPrintable,
			Height:      42,
		}
		card := &gamewidget.Panel{
			Width:        380,
			Padding:      core.All(24),
			CornerRadius: 12,
			Child: &gamewidget.VBox{
				Spacing: 14,
				Children: []gamewidget.Widget{
					&gamewidget.Label{
						Text:      "New Adventure",
						Font:      core.Font{Size: 22, Weight: core.FontWeightBold},
						TextAlign: core.TextAlignCenter,
						Height:    30,
					},
					&gamewidget.Label{
						Text:   "Choose your traveler's name",
						Color:  core.RGB(0x94a3b8),
						Font:   core.Font{Size: 13},
						Height: 20,
					},
					field,
					&gamewidget.HBox{
						Spacing: 10,
						Height:  42,
						Children: []gamewidget.Widget{
							&gamewidget.Button{Text: "Back", Flex: 1, Height: 42},
							&gamewidget.Button{
								Text:       "Start Quest",
								Flex:       1.5,
								Height:     42,
								Background: core.RGB(0x0284c7),
								TextColor:  core.RGB(0xffffff),
							},
						},
					},
				},
			},
		}
		scene := &gamewidget.Panel{
			Background:   core.RGB(0x0b1220),
			Border:       core.Transparent,
			CornerRadius: -1,
			Align:        gamewidget.AlignStretch,
			Child: &gamewidget.VBox{
				Justify:  gamewidget.JustifyStart,
				Align:    gamewidget.AlignCenter,
				Padding:  core.Edges{Top: 32},
				Children: []gamewidget.Widget{card},
			},
		}
		root = gamewidget.NewRoot(scene)
		root.DeviceTracker = input.NewDeviceTracker(nil, input.DeviceGamepadXbox)
		root.HasHardwareKeyboard = func() bool { return false }

		return core.View{
			Style: core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Children: []core.Node{
				core.Canvas{
					TestID: "name-entry-canvas",
					Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					Draw: func(d *core.Drawing, size core.Size) {
						_ = redrawSig.Get()
						root.Draw(d, core.Bounds{Size: size})
					},
				},
				root.AttachInput(cx),
			},
		}
	}, nsgotest.Size(w, h))

	app.Post(func() {
		root.Layout(core.Bounds{Size: core.Size{Width: w, Height: h}})
		root.SetFocus(field)
		redrawSig.Set(1)
	})
	app.Settle()

	// Capture before (name entry screen without OSK).
	app.Screenshot("text-field/without-osk")

	// Open OSK via gamepad confirm and capture after.
	app.Post(func() {
		root.Activate()
		redrawSig.Set(2)
	})
	app.Settle()
	if root.OnScreenKeyboard == nil || !root.OnScreenKeyboard.IsOpen() {
		t.Fatalf("expected OnScreenKeyboard open")
	}
	app.Screenshot("text-field/with-osk")
}

func TestTextFieldAndOSKInsideModalLayers(t *testing.T) {
	baseBtn := &gamewidget.Button{Text: "Play", Height: 40}
	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{Padding: core.All(16), Child: baseBtn})
	layers := gamewidget.NewLayers(baseRoot)

	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	layers.Layout(bounds)
	baseRoot.SetFocus(baseBtn)

	var submitted string
	field := &gamewidget.TextField{
		Placeholder: "Name",
		MaxLength:   16,
		Height:      40,
		OnSubmit:    func(s string) { submitted = s },
	}
	okBtn := &gamewidget.Button{Text: "OK", Height: 40}
	dlgRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Width:   320,
		Padding: core.All(16),
		Child: &gamewidget.VBox{
			Spacing:  10,
			Children: []gamewidget.Widget{field, okBtn},
		},
	})
	tracker := input.NewDeviceTracker(nil, input.DeviceKeyboard)
	dlgRoot.DeviceTracker = tracker
	dlgRoot.HasHardwareKeyboard = func() bool { return false }

	dlg := layers.Push(dlgRoot, gamewidget.LayerOptions{
		Modal:        true,
		CloseOnBack:  true,
		InitialFocus: field,
	})
	if dlg == nil {
		t.Fatalf("expected modal dialog layer to be pushed")
	}

	// 1. Hardware keyboard entry inside Layers routes Space, Left, and Enter to TextField instead of NavConfirm/NavLeft.
	layers.OnKeyDown(core.KeyEvent{Key: "a"})
	layers.OnKeyDown(core.KeyEvent{Key: " "})
	layers.OnKeyDown(core.KeyEvent{Key: "b"})
	layers.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"})
	layers.OnKeyDown(core.KeyEvent{Key: "c"})
	if got := field.Value(); got != "a cb" {
		t.Fatalf("Layers TextField key entry = %q, want %q", got, "a cb")
	}
	layers.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if submitted != "a cb" {
		t.Fatalf("Layers TextField submit = %q, want %q", submitted, "a cb")
	}

	// 2. Switch to gamepad via StepGamepad and open OSK on Confirm; OSK shortcuts work through Layers.
	pad := gamepad.Pad{ID: 1, Name: "Xbox Controller"}
	layers.SyncGamepad([]gamepad.Pad{pad})

	pressPad := func(btn gamepad.Button) {
		p := pad
		p.Buttons[btn] = 1
		layers.StepGamepad([]gamepad.Pad{p})
		layers.StepGamepad([]gamepad.Pad{pad})
	}

	// Confirm on focused TextField opens OSK.
	pressPad(gamepad.ButtonSouth)
	if dlgRoot.OnScreenKeyboard == nil || !dlgRoot.OnScreenKeyboard.IsOpen() {
		t.Fatalf("expected OnScreenKeyboard to open via Layers.StepGamepad")
	}

	// Caret is at index 3 (between 'c' and 'b'): Backspace (West) deletes 'c', then Space (North), then 'q' (South).
	pressPad(gamepad.ButtonWest)
	pressPad(gamepad.ButtonNorth)
	pressPad(gamepad.ButtonSouth)
	if got := field.Value(); got != "a  qb" {
		t.Fatalf("after Layers OSK gamepad input got %q, want %q", got, "a  qb")
	}

	// 3. Escape / Back while OSK is open closes ONLY the OSK, NOT the modal dialog layer.
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if dlgRoot.OnScreenKeyboard.IsOpen() {
		t.Fatalf("expected Escape to close OSK")
	}
	if dlg.Closed() {
		t.Fatalf("Escape while OSK was open should not close the modal dialog layer")
	}
	if dlgRoot.Focused() != field {
		t.Fatalf("expected focus restored to field after OSK Escape, got %T", dlgRoot.Focused())
	}

	// 4. Pushing another modal over an open OSK closes OSK cleanly and restores field focus when popped.
	pressPad(gamepad.ButtonSouth) // reopen OSK
	if !dlgRoot.OnScreenKeyboard.IsOpen() {
		t.Fatalf("expected OSK reopened")
	}
	alertRoot := gamewidget.NewRoot(&gamewidget.Button{Text: "Dismiss", Height: 40})
	alert := layers.Push(alertRoot, gamewidget.LayerOptions{Modal: true, CloseOnBack: true})
	if dlgRoot.OnScreenKeyboard.IsOpen() {
		t.Fatalf("pushing modal over open OSK should close OSK")
	}
	alert.Close()
	if dlgRoot.Focused() != field {
		t.Fatalf("closing upper modal should restore focus to field, got %T", dlgRoot.Focused())
	}

	// 5. Escape with OSK closed pops the modal dialog and restores base focus.
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if !dlg.Closed() {
		t.Fatalf("expected second Escape to close modal dialog layer")
	}
	if baseRoot.Focused() != baseBtn {
		t.Fatalf("expected base layer focus restored to baseBtn, got %T", baseRoot.Focused())
	}
}

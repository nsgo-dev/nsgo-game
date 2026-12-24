package gamewidget_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeCenteredDialogRoot(width, height float32, children ...gamewidget.Widget) (*gamewidget.Root, *gamewidget.Panel) {
	dialog := &gamewidget.Panel{
		Width:   width,
		Height:  height,
		Padding: core.All(16),
		Child: &gamewidget.VBox{
			Spacing:  10,
			Align:    gamewidget.AlignStretch,
			Children: children,
		},
	}
	wrapper := &gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignCenter,
		Child:      dialog,
	}
	return gamewidget.NewRoot(wrapper), dialog
}

func makeLayerPad(id int, axes [gamepad.AxisCount]float32, buttons ...gamepad.Button) gamepad.Pad {
	p := gamepad.Pad{
		ID:     id,
		Name:   "Test Gamepad",
		Family: gamepad.FamilyXbox,
		Axes:   axes,
	}
	for _, b := range buttons {
		p.Buttons[b] = 1
	}
	return p
}

func TestLayersModalBlocksPointerAndNavigationBelow(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	hudClicks := 0
	hudBtn := &gamewidget.Button{Text: "HUD Action", Width: 140, Height: 40, OnClick: func() { hudClicks++ }}
	hudRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(16),
		Align:      gamewidget.AlignStart,
		Child:      hudBtn,
	})

	pauseClicks := 0
	pauseBtn := &gamewidget.Button{Text: "Resume", Height: 36, OnClick: func() { pauseClicks++ }}
	pauseRoot, _ := makeCenteredDialogRoot(300, 180,
		&gamewidget.Label{Text: "Paused", Height: 24},
		pauseBtn,
	)

	confirmClicks := 0
	confirmBtn := &gamewidget.Button{Text: "OK", Height: 36, OnClick: func() { confirmClicks++ }}
	confirmRoot, _ := makeCenteredDialogRoot(220, 120,
		&gamewidget.Label{Text: "Confirm?", Height: 24},
		confirmBtn,
	)

	layers := gamewidget.NewLayers(hudRoot)
	pauseClosed := 0
	layers.Push(pauseRoot, gamewidget.LayerOptions{
		Modal:       true,
		Dim:         core.RGBA(0x000000, 0.5),
		CloseOnBack: true,
		OnClose:     func() { pauseClosed++ },
	})
	layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:       true,
		Dim:         core.RGBA(0x000000, 0.6),
		CloseOnBack: false, // Mandatory confirm: Back must NOT close it or leak to pause.
	})
	layers.Layout(bounds)

	// Hover and click directly over the HUD button coordinates — blocked by modal.
	hudCenter := centerOf(hudBtn.Bounds())
	if !layers.OnPointerMove(hudCenter) {
		t.Fatal("OnPointerMove should be consumed by modal layer")
	}
	if hudRoot.Hovered() != nil {
		t.Fatalf("HUD button should not be hovered under modal, got %v", hudRoot.Hovered())
	}
	if !layers.OnPointerDown(hudCenter) {
		t.Fatal("OnPointerDown should be consumed by modal layer")
	}
	if !layers.OnPointerUp(hudCenter) {
		t.Fatal("OnPointerUp should be consumed by modal layer")
	}
	if !layers.OnPress(core.PressEvent{Position: hudCenter}) {
		t.Fatal("OnPress should be consumed by modal layer")
	}
	if hudClicks != 0 {
		t.Fatalf("HUD button clicked %d times under modal, want 0", hudClicks)
	}

	// Click over Pause button area outside Confirm — blocked by Confirm modal.
	pauseCenter := centerOf(pauseBtn.Bounds())
	layers.OnPointerDown(pauseCenter)
	layers.OnPointerUp(pauseCenter)
	if pauseClicks != 0 {
		t.Fatalf("Pause button clicked %d times under confirm modal, want 0", pauseClicks)
	}

	// Touch over HUD button — blocked by modal.
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: hudCenter, Changed: true}},
	})
	layers.OnTouch(core.TouchEvent{
		Phase:   core.TouchEnd,
		Touches: []core.Touch{{ID: 1, Position: hudCenter, Changed: true}},
	})
	if hudClicks != 0 {
		t.Fatalf("HUD button touched %d times under modal, want 0", hudClicks)
	}

	// Navigation Back and Escape must NOT close Confirm (CloseOnBack: false) and must NOT reach Pause.
	if !layers.HandleAction(gamewidget.NavBack) {
		t.Fatal("HandleAction(NavBack) should be blocked/consumed by modal")
	}
	if !layers.OnKeyDown(core.KeyEvent{Key: "Escape"}) {
		t.Fatal("OnKeyDown(Escape) should be blocked/consumed by modal")
	}
	if layers.Len() != 3 || pauseClosed != 0 {
		t.Fatalf("Back leaked past CloseOnBack=false modal: len=%d pauseClosed=%d", layers.Len(), pauseClosed)
	}

	// Navigation Confirm activates ONLY the top Confirm modal button.
	if !layers.HandleAction(gamewidget.NavConfirm) {
		t.Fatal("HandleAction(NavConfirm) should activate top modal button")
	}
	if confirmClicks != 1 || pauseClicks != 0 || hudClicks != 0 {
		t.Fatalf("unexpected clicks confirm=%d pause=%d hud=%d", confirmClicks, pauseClicks, hudClicks)
	}
}

func TestLayersTapOutsideAndBackCloseTopLayerOnly(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	baseBackCount := 0
	hudBtn := &gamewidget.Button{Text: "HUD", Width: 120, Height: 36}
	hudRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignStart,
		Child:      hudBtn,
	})

	pauseClicks := 0
	pauseBtn := &gamewidget.Button{Text: "Pause Action", Height: 36, OnClick: func() { pauseClicks++ }}
	pauseRoot, pauseDialog := makeCenteredDialogRoot(420, 260,
		&gamewidget.Label{Text: "Pause Menu", Height: 24},
		pauseBtn,
	)

	disabledBtn := &gamewidget.Button{Text: "Disabled", Height: 32, Disabled: true}
	confirmTitle := &gamewidget.Label{Text: "Confirm", Height: 24}
	confirmRoot, confirmDialog := makeCenteredDialogRoot(220, 140,
		confirmTitle,
		disabledBtn,
		&gamewidget.Button{Text: "Cancel", Height: 32},
	)

	layers := gamewidget.NewLayers(hudRoot)
	layers.Base().Navigator().OnBack = func() { baseBackCount++ }

	pauseClosed := 0
	pauseLayer := layers.Push(pauseRoot, gamewidget.LayerOptions{
		Modal:             true,
		Dim:               core.RGBA(0x000000, 0.5),
		CloseOnBack:       true,
		CloseOnTapOutside: true,
		OnClose:           func() { pauseClosed++ },
	})

	confirmClosed := 0
	confirmLayer := layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:             true,
		Dim:               core.RGBA(0x000000, 0.5),
		CloseOnBack:       true,
		CloseOnTapOutside: true,
		OnClose:           func() { confirmClosed++ },
	})
	layers.Layout(bounds)

	// Tapping inside Confirm's title or disabled button does NOT close Confirm.
	layers.OnPointerDown(centerOf(confirmTitle.Bounds()))
	layers.OnPointerUp(centerOf(confirmTitle.Bounds()))
	layers.OnPointerDown(centerOf(disabledBtn.Bounds()))
	layers.OnPointerUp(centerOf(disabledBtn.Bounds()))
	if confirmLayer.Closed() || layers.Len() != 3 {
		t.Fatalf("tapping inside dialog closed it prematurely: closed=%v len=%d", confirmLayer.Closed(), layers.Len())
	}

	// Tapping outside Confirm (inside Pause's outer area) closes ONLY Confirm and does NOT click Pause.
	outsideConfirm := core.Point{
		X: pauseDialog.Bounds().Origin.X + 8,
		Y: pauseDialog.Bounds().Origin.Y + 8,
	}
	if confirmDialog.Bounds().Contains(outsideConfirm) {
		t.Fatalf("test setup error: point %+v unexpectedly inside confirmDialog %+v", outsideConfirm, confirmDialog.Bounds())
	}
	if !layers.OnPointerDown(outsideConfirm) {
		t.Fatal("tap outside modal should be consumed")
	}
	layers.OnPointerUp(outsideConfirm)
	if !confirmLayer.Closed() || confirmClosed != 1 {
		t.Fatalf("confirm should close on tap outside: closed=%v onClose=%d", confirmLayer.Closed(), confirmClosed)
	}
	if pauseLayer.Closed() || pauseClosed != 0 || pauseClicks != 0 || layers.Len() != 2 {
		t.Fatalf("pause layer should stay open and unclicked: closed=%v onClose=%d clicks=%d len=%d", pauseLayer.Closed(), pauseClosed, pauseClicks, layers.Len())
	}

	// Re-push Confirm and verify OnPress tap-outside closes only Confirm.
	confirm2 := layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:             true,
		CloseOnBack:       true,
		CloseOnTapOutside: true,
	})
	if !layers.OnPress(core.PressEvent{Position: outsideConfirm}) {
		t.Fatal("OnPress outside modal should be consumed")
	}
	if !confirm2.Closed() || layers.Len() != 2 {
		t.Fatalf("OnPress outside should close top layer only: closed=%v len=%d", confirm2.Closed(), layers.Len())
	}

	// Re-push Confirm and verify Back (Escape / NavBack) closes only Confirm.
	confirm3 := layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:       true,
		CloseOnBack: true,
	})
	if !layers.OnKeyDown(core.KeyEvent{Key: "Escape"}) {
		t.Fatal("Escape should close top layer")
	}
	if !confirm3.Closed() || pauseLayer.Closed() || layers.Len() != 2 {
		t.Fatalf("Escape should close confirm only: confirmClosed=%v pauseClosed=%v len=%d", confirm3.Closed(), pauseLayer.Closed(), layers.Len())
	}

	// Next NavBack closes Pause only.
	if !layers.HandleAction(gamewidget.NavBack) {
		t.Fatal("NavBack should close pause layer")
	}
	if !pauseLayer.Closed() || pauseClosed != 1 || layers.Len() != 1 {
		t.Fatalf("NavBack should close pause: closed=%v onClose=%d len=%d", pauseLayer.Closed(), pauseClosed, layers.Len())
	}

	// Base layer cannot be closed or popped, and receives NavBack via its Navigator.OnBack.
	if layers.Pop() != nil || layers.Base().Close() {
		t.Fatal("base layer must not be closable or poppable")
	}
	if !layers.HandleAction(gamewidget.NavBack) || baseBackCount != 1 {
		t.Fatalf("base layer Navigator.OnBack should fire on NavBack: count=%d", baseBackCount)
	}

	// Custom ContentBounds override works for CloseOnTapOutside.
	customBox := core.Bounds{Origin: core.Point{X: 100, Y: 100}, Size: core.Size{Width: 100, Height: 100}}
	customLayer := layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:             true,
		CloseOnTapOutside: true,
		ContentBounds:     func() core.Bounds { return customBox },
	})
	layers.OnPointerDown(core.Point{X: 150, Y: 150})
	if customLayer.Closed() {
		t.Fatal("tap inside custom ContentBounds should not close layer")
	}
	layers.OnPointerDown(core.Point{X: 10, Y: 10})
	if !customLayer.Closed() {
		t.Fatal("tap outside custom ContentBounds should close layer")
	}
}

func TestLayersFocusSaveAndRestore(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	hudBtn1 := &gamewidget.Button{Text: "Play", Height: 36}
	hudBtn2 := &gamewidget.Button{Text: "Pause", Height: 36}
	hudRoot := gamewidget.NewRoot(&gamewidget.VBox{
		Spacing:  8,
		Children: []gamewidget.Widget{hudBtn1, hudBtn2},
	})

	resumeBtn := &gamewidget.Button{Text: "Resume", Height: 36}
	settingsBtn := &gamewidget.Button{Text: "Settings", Height: 36}
	quitBtn := &gamewidget.Button{Text: "Quit", Height: 36}
	pauseRoot, _ := makeCenteredDialogRoot(300, 200, resumeBtn, settingsBtn, quitBtn)

	okBtn := &gamewidget.Button{Text: "OK", Height: 36}
	cancelBtn := &gamewidget.Button{Text: "Cancel", Height: 36}
	confirmRoot, _ := makeCenteredDialogRoot(260, 160, okBtn, cancelBtn)

	layers := gamewidget.NewLayers(hudRoot)
	layers.Layout(bounds)

	// Focus second HUD button.
	hudRoot.SetFocus(hudBtn2)
	if hudRoot.Focused() != hudBtn2 {
		t.Fatal("expected hudBtn2 focused")
	}

	// Push Pause: saves hudBtn2, clears HUD focus, auto-focuses resumeBtn.
	pauseLayer := layers.Push(pauseRoot, gamewidget.LayerOptions{Modal: true, CloseOnBack: true})
	if hudRoot.Focused() != nil {
		t.Fatalf("HUD focus should be cleared while modal is open, got %v", hudRoot.Focused())
	}
	if pauseRoot.Focused() != resumeBtn {
		t.Fatalf("Pause should auto-focus resumeBtn, got %v", pauseRoot.Focused())
	}

	// Move Pause focus to settingsBtn.
	layers.HandleAction(gamewidget.NavDown)
	if pauseRoot.Focused() != settingsBtn {
		t.Fatalf("expected settingsBtn focused, got %v", pauseRoot.Focused())
	}

	// Push Confirm with explicit InitialFocus: cancelBtn.
	confirmLayer := layers.Push(confirmRoot, gamewidget.LayerOptions{
		Modal:        true,
		CloseOnBack:  true,
		InitialFocus: cancelBtn,
	})
	if pauseRoot.Focused() != nil {
		t.Fatalf("Pause focus should be cleared while confirm is open, got %v", pauseRoot.Focused())
	}
	if confirmRoot.Focused() != cancelBtn {
		t.Fatalf("Confirm should focus InitialFocus cancelBtn, got %v", confirmRoot.Focused())
	}

	// Pop Confirm -> restores settingsBtn on Pause.
	confirmLayer.Close()
	if pauseRoot.Focused() != settingsBtn {
		t.Fatalf("Pause focus should restore to settingsBtn, got %v", pauseRoot.Focused())
	}

	// Pop Pause -> restores hudBtn2 on HUD.
	pauseLayer.Close()
	if hudRoot.Focused() != hudBtn2 {
		t.Fatalf("HUD focus should restore to hudBtn2, got %v", hudRoot.Focused())
	}

	// Out-of-order Close on middle modal transfers focus restore target to the upper modal.
	pauseLayer2 := layers.Push(pauseRoot, gamewidget.LayerOptions{Modal: true})
	pauseRoot.SetFocus(quitBtn)
	confirmLayer2 := layers.Push(confirmRoot, gamewidget.LayerOptions{Modal: true, InitialFocus: cancelBtn})
	pauseLayer2.Close()
	if hudRoot.Focused() != nil {
		t.Fatalf("HUD focus must not restore while confirm is still open, got %v", hudRoot.Focused())
	}
	confirmLayer2.Close()
	if hudRoot.Focused() != hudBtn2 {
		t.Fatalf("closing confirm after middle pause closed should still restore hudBtn2, got %v", hudRoot.Focused())
	}

	// If the saved widget was disabled while the modal was open, restore falls back to the first focusable widget.
	layers.Push(pauseRoot, gamewidget.LayerOptions{Modal: true})
	hudBtn2.Disabled = true
	layers.Pop()
	if hudRoot.Focused() != hudBtn1 {
		t.Fatalf("disabled saved focus should fall back to hudBtn1, got %v", hudRoot.Focused())
	}
}

func TestLayersNonModalToastLetsInputFallThrough(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	hudClicks := 0
	hudBtn := &gamewidget.Button{Text: "Play", Width: 140, Height: 40, OnClick: func() { hudClicks++ }}
	hudBtn2 := &gamewidget.Button{Text: "Shop", Width: 140, Height: 40}
	hudRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(20),
		Align:      gamewidget.AlignStart,
		Child: &gamewidget.VBox{
			Spacing:  10,
			Children: []gamewidget.Widget{hudBtn, hudBtn2},
		},
	})

	toastRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(12),
		Align:      gamewidget.AlignEnd,
		Child: &gamewidget.Panel{
			Width:  200,
			Height: 40,
			Child:  &gamewidget.Label{Text: "Game Saved"},
		},
	})

	layers := gamewidget.NewLayers(hudRoot)
	layers.Layout(bounds)
	hudRoot.SetFocus(hudBtn)

	// Pushing a non-modal toast must NOT clear or steal focus from the base layer.
	toast := layers.Push(toastRoot, gamewidget.LayerOptions{Modal: false})
	if hudRoot.Focused() != hudBtn {
		t.Fatalf("non-modal toast must not steal focus, got %v", hudRoot.Focused())
	}
	if layers.HasModal() {
		t.Fatal("HasModal should be false with only non-modal toast")
	}

	// Pointer clicks fall through the toast to the HUD button underneath.
	hudCenter := centerOf(hudBtn.Bounds())
	if !layers.OnPointerDown(hudCenter) || !layers.OnPointerUp(hudCenter) {
		t.Fatal("pointer click should reach HUD button beneath non-modal toast")
	}
	if hudClicks != 1 {
		t.Fatalf("hudClicks = %d, want 1", hudClicks)
	}

	// Clicking empty space outside both HUD buttons and toast returns false so gameplay can handle it.
	if layers.OnPointerDown(core.Point{X: 320, Y: 180}) {
		t.Fatal("empty click under non-modal toast should return false")
	}

	// Navigation actions fall through to HUD underneath.
	if !layers.HandleAction(gamewidget.NavDown) || hudRoot.Focused() != hudBtn2 {
		t.Fatalf("NavDown should move HUD focus to hudBtn2 beneath toast, got %v", hudRoot.Focused())
	}

	// A non-modal layer with CloseOnBack closes itself on Back without disturbing layers below.
	dismissible := layers.Push(toastRoot, gamewidget.LayerOptions{Modal: false, CloseOnBack: true})
	if !layers.HandleAction(gamewidget.NavBack) || !dismissible.Closed() {
		t.Fatal("NavBack should close dismissible non-modal layer")
	}
	if toast.Closed() || hudRoot.Focused() != hudBtn2 {
		t.Fatalf("closing dismissible toast should leave prior toast and HUD focus intact")
	}

	// Non-modal layer with its own interactive button handles clicks on its button while passing other clicks through.
	undoClicks := 0
	undoBtn := &gamewidget.Button{Text: "Undo", Width: 90, Height: 34, OnClick: func() { undoClicks++ }}
	actionToastRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(12),
		Align:      gamewidget.AlignEnd,
		Child:      undoBtn,
	})
	layers.Push(actionToastRoot, gamewidget.LayerOptions{Modal: false})
	layers.Layout(bounds)

	undoCenter := centerOf(undoBtn.Bounds())
	layers.OnPointerDown(undoCenter)
	layers.OnPointerUp(undoCenter)
	if undoClicks != 1 {
		t.Fatalf("undoClicks = %d, want 1", undoClicks)
	}
	layers.OnPointerDown(hudCenter)
	layers.OnPointerUp(hudCenter)
	if hudClicks != 2 {
		t.Fatalf("hudClicks = %d, want 2", hudClicks)
	}
}

func TestLayersPushScreenUsesBuiltNavigatorAndTapOutside(t *testing.T) {
	hudYAML := `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: hud_pause
    type: button
    anchor: top_right
    offset: { x: 12, y: 12 }
    width: 90
    height: 32
    textKey: hud.pause
    focusOrder: 1
`
	confirmYAML := `version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: dialog_box
    type: vbox
    anchor: center
    width: 260
    height: 140
    padding: { top: 12, right: 12, bottom: 12, left: 12 }
    spacing: 8
    background: "#1e293b"
    cornerRadius: 8
    children:
      - id: title
        type: label
        textKey: confirm.title
        height: 24
      - id: btn_cancel
        type: button
        textKey: confirm.cancel
        height: 36
        focusOrder: 1
      - id: btn_confirm
        type: button
        textKey: confirm.ok
        height: 36
        focusOrder: 2
`
	hudDoc, err := gamewidget.ParseScreen([]byte(hudYAML))
	if err != nil {
		t.Fatalf("ParseScreen hud: %v", err)
	}
	confirmDoc, err := gamewidget.ParseScreen([]byte(confirmYAML))
	if err != nil {
		t.Fatalf("ParseScreen confirm: %v", err)
	}

	confirmed := 0
	hudBuilt, err := gamewidget.BuildScreen(hudDoc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		t.Fatalf("BuildScreen hud: %v", err)
	}
	confirmBuilt, err := gamewidget.BuildScreen(confirmDoc, gamewidget.ScreenBuildOptions{
		OnClick: map[string]func(){
			"btn_confirm": func() { confirmed++ },
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen confirm: %v", err)
	}

	// Render at 2x scale (1280x720) to confirm viewport mapping works with CloseOnTapOutside.
	winBounds := core.Bounds{Size: core.Size{Width: 1280, Height: 720}}

	layers := gamewidget.NewLayers(hudBuilt.Root)
	layers.Layout(winBounds)
	hudPauseBtn := hudBuilt.Widget("hud_pause")
	hudBuilt.Root.SetFocus(hudPauseBtn)

	dlg := layers.PushScreen(confirmBuilt, gamewidget.LayerOptions{
		Modal:             true,
		Dim:               core.RGBA(0x000000, 0.55),
		CloseOnBack:       true,
		CloseOnTapOutside: true,
	})
	if dlg == nil || dlg.Navigator() != confirmBuilt.Navigator {
		t.Fatal("PushScreen should reuse BuiltScreen.Navigator")
	}
	if confirmBuilt.Root.Focused() != confirmBuilt.Widget("btn_cancel") {
		t.Fatalf("expected btn_cancel focused, got %v", confirmBuilt.Root.Focused())
	}

	// Screen focusOrder overrides work through Layers.HandleAction.
	layers.HandleAction(gamewidget.NavDown)
	if confirmBuilt.Root.Focused() != confirmBuilt.Widget("btn_confirm") {
		t.Fatalf("expected btn_confirm focused after NavDown, got %v", confirmBuilt.Root.Focused())
	}
	layers.HandleAction(gamewidget.NavConfirm)
	if confirmed != 1 {
		t.Fatalf("confirmed = %d, want 1", confirmed)
	}

	// Tapping inside dialog_box (window center 640,360) must NOT close the screen dialog.
	layers.OnPointerDown(core.Point{X: 640, Y: 360})
	if dlg.Closed() {
		t.Fatal("tap inside ScreenCanvas dialog_box should not close layer")
	}

	// Tapping outside dialog_box (window corner 20,20) closes it and restores HUD focus.
	layers.OnPointerDown(core.Point{X: 20, Y: 20})
	if !dlg.Closed() {
		t.Fatal("tap outside ScreenCanvas dialog_box should close layer")
	}
	if hudBuilt.Root.Focused() != hudPauseBtn {
		t.Fatalf("HUD focus should restore to hud_pause, got %v", hudBuilt.Root.Focused())
	}
}

func TestLayersSettingsMenuWithoutChangingAPI(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 960, Height: 600}}

	baseBtn := &gamewidget.Button{Text: "Settings", Height: 36}
	baseRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{baseBtn}})

	store := save.NewFileSettingsStore(t.TempDir())
	var layers *gamewidget.Layers
	settings := gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{
		Store: store,
		Actions: []gamewidget.SettingsAction{
			{Name: "jump", Label: "Jump", Defaults: []string{"key:space", "gamepad:south"}},
		},
		OnBack: func() { layers.Pop() },
	})

	layers = gamewidget.NewLayers(baseRoot)
	layers.Layout(bounds)
	baseRoot.SetFocus(baseBtn)

	closedCount := 0
	settingsLayer := layers.PushSettings(settings, gamewidget.LayerOptions{
		Modal:       true,
		Dim:         core.RGBA(0x000000, 0.5),
		CloseOnBack: true,
		OnClose:     func() { closedCount++ },
	})
	if settingsLayer == nil {
		t.Fatal("PushSettings returned nil")
	}
	if baseRoot.Focused() != nil {
		t.Fatal("base focus should be cleared while settings modal is open")
	}

	// Switch tabs using keyboard ] and gamepad RB.
	if !layers.OnKeyDown(core.KeyEvent{Key: "]"}) || settings.Tab() != gamewidget.SettingsTabVideo {
		t.Fatalf("expected Video tab after ']', got %v", settings.Tab())
	}
	if !layers.OnGamepadButton(gamepad.ButtonRB) || settings.Tab() != gamewidget.SettingsTabControls {
		t.Fatalf("expected Controls tab after RB, got %v", settings.Tab())
	}

	// Start control-rebinding capture; Escape must cancel capture without closing Settings layer!
	if !settings.BeginCapture("jump") {
		t.Fatal("BeginCapture(jump) failed")
	}
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if settings.CapturingAction() != "" {
		t.Fatal("Escape should cancel control capture")
	}
	if settingsLayer.Closed() || closedCount != 0 {
		t.Fatal("Escape during capture must not close settings layer")
	}

	// Start capture again and bind a key through Layers.OnKeyDown.
	settings.BeginCapture("jump")
	layers.OnKeyDown(core.KeyEvent{Key: "k"})
	if settings.CapturingAction() != "" {
		t.Fatal("key press should finish capture")
	}
	if settingsLayer.Closed() {
		t.Fatal("capturing key must not close settings layer")
	}

	// NavBack during capture cancels capture without closing Settings; gamepad East binds gamepad:east without closing Settings.
	if !settings.BeginCapture("jump") {
		t.Fatal("BeginCapture(jump) failed")
	}
	layers.HandleAction(gamewidget.NavBack)
	if settings.CapturingAction() != "" || settingsLayer.Closed() || closedCount != 0 {
		t.Fatalf("NavBack during capture should cancel capture only: capturing=%q closed=%v count=%d", settings.CapturingAction(), settingsLayer.Closed(), closedCount)
	}
	if !settings.BeginCapture("jump") {
		t.Fatal("BeginCapture(jump) failed")
	}
	layers.OnGamepadButton(gamepad.ButtonEast)
	if settings.CapturingAction() != "" || settingsLayer.Closed() || closedCount != 0 {
		t.Fatalf("gamepad East during capture should bind instead of closing settings: capturing=%q closed=%v count=%d", settings.CapturingAction(), settingsLayer.Closed(), closedCount)
	}

	// Now Escape closes the settings layer once and restores base focus.
	layers.OnKeyDown(core.KeyEvent{Key: "Escape"})
	if !settingsLayer.Closed() || closedCount != 1 {
		t.Fatalf("Escape should close settings layer once: closed=%v count=%d", settingsLayer.Closed(), closedCount)
	}
	if baseRoot.Focused() != baseBtn {
		t.Fatalf("base focus should restore to baseBtn, got %v", baseRoot.Focused())
	}

	// Pushing settings.Root() directly with Push also works without changing SettingsMenu's API.
	rawLayer := layers.Push(settings.Root(), gamewidget.LayerOptions{
		Modal:       true,
		CloseOnBack: true,
		Navigator:   settings.Navigator(),
	})
	if rawLayer == nil || layers.Len() != 2 {
		t.Fatal("Push(settings.Root(), ...) should work")
	}
	layers.HandleAction(gamewidget.NavBack)
	if !rawLayer.Closed() || baseRoot.Focused() != baseBtn {
		t.Fatal("Pop after raw settings Push should restore focus")
	}
}

func TestLayersOpenAndCloseClips(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	baseBtn := &gamewidget.Button{Text: "Open", Height: 36}
	baseRoot := gamewidget.NewRoot(&gamewidget.VBox{Children: []gamewidget.Widget{baseBtn}})

	dlgBtn := &gamewidget.Button{Text: "Action", Height: 36}
	dlgRoot, _ := makeCenteredDialogRoot(240, 140, dlgBtn)

	// OpenClip using *tween.Timeline
	var openProgress float64
	openTL := tween.NewTimeline()
	openTL.Add(0, tween.Float64(0, 1, 100*time.Millisecond, core.Linear, func(v float64) {
		openProgress = v
	}))

	// CloseClip using *animclip.Player (the same type #1342 produces for screen clips)
	var closeProgress float64
	closeRes := &resource.Animation{
		Version: 1,
		Type:    "animation",
		Length:  0.1,
		Tracks: []resource.Track{
			{
				Target:   "dialog",
				Property: "alpha",
				Keys: []resource.Key{
					{Time: 0, Value: 1},
					{Time: 0.1, Value: 0},
				},
			},
		},
	}
	closePlayer, err := animclip.NewPlayer(closeRes, nil, func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { closeProgress = v }, nil
	})
	if err != nil {
		t.Fatalf("animclip.NewPlayer: %v", err)
	}

	layers := gamewidget.NewLayers(baseRoot)
	layers.Layout(bounds)
	baseRoot.SetFocus(baseBtn)

	closedCalls := 0
	dlg := layers.Push(dlgRoot, gamewidget.LayerOptions{
		Modal:       true,
		CloseOnBack: true,
		OpenClip:    openTL,
		CloseClip:   closePlayer,
		OnClose:     func() { closedCalls++ },
	})
	if openProgress != 0 {
		t.Fatalf("openProgress after Push = %v, want 0", openProgress)
	}
	layers.Update(50 * time.Millisecond)
	if !(openProgress >= 0.49) || !(openProgress <= 0.51) {
		t.Fatalf("openProgress at 50ms = %v, want ~0.5", openProgress)
	}
	layers.Update(60 * time.Millisecond)
	if openProgress != 1 {
		t.Fatalf("openProgress at finish = %v, want 1", openProgress)
	}

	// Trigger close via Back: layer begins closing, stays in stack until CloseClip finishes.
	layers.HandleAction(gamewidget.NavBack)
	if !dlg.Closing() || dlg.Closed() || layers.Len() != 2 || closedCalls != 0 {
		t.Fatalf("layer should be closing while CloseClip plays: closing=%v closed=%v len=%d onClose=%d", dlg.Closing(), dlg.Closed(), layers.Len(), closedCalls)
	}
	if closeProgress != 1 {
		t.Fatalf("closeProgress at start of close = %v, want 1", closeProgress)
	}
	// Duplicate Close / Pop while closing must be no-ops and input remains blocked.
	if dlg.Close() || layers.Pop() != nil {
		t.Fatal("duplicate Close/Pop while closing should be no-op")
	}
	if !layers.OnPointerDown(centerOf(baseBtn.Bounds())) {
		t.Fatal("closing modal should continue blocking pointer input below")
	}
	if baseRoot.Focused() != nil {
		t.Fatal("base focus must not restore until CloseClip finishes")
	}

	// Mid-close update.
	layers.Update(50 * time.Millisecond)
	if !dlg.Closing() || dlg.Closed() || !(closeProgress >= 0.45) || !(closeProgress <= 0.55) {
		t.Fatalf("mid-close state unexpected: closing=%v closed=%v progress=%v", dlg.Closing(), dlg.Closed(), closeProgress)
	}

	// Finish close animation -> removed, focus restored, OnClose called once.
	if !layers.Update(60 * time.Millisecond) {
		t.Fatal("Update finishing CloseClip should report changed=true")
	}
	if dlg.Closing() || !dlg.Closed() || layers.Len() != 1 || closedCalls != 1 {
		t.Fatalf("finished close state unexpected: closing=%v closed=%v len=%d onClose=%d", dlg.Closing(), dlg.Closed(), layers.Len(), closedCalls)
	}
	if closeProgress != 0 {
		t.Fatalf("closeProgress at finish = %v, want 0", closeProgress)
	}
	if baseRoot.Focused() != baseBtn {
		t.Fatalf("base focus should restore after CloseClip finishes, got %v", baseRoot.Focused())
	}
}

// TestLayersNestedPauseSettingsAndConfirmWithGamepad exercises a nested HUD -> Pause -> Settings -> Confirm
// flow driven solely with a gamepad (D-pad, left stick, LB/RB tabs, South confirm, East back).
func TestLayersNestedPauseSettingsAndConfirmWithGamepad(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 960, Height: 600}}
	zeroAxes := [gamepad.AxisCount]float32{}

	var layers *gamewidget.Layers
	var settingsLayer *gamewidget.Layer
	var pauseLayer *gamewidget.Layer
	quitToTitle := false

	// 1. Base HUD layer
	hudPauseBtn := &gamewidget.Button{Text: "Pause", Width: 110, Height: 36}
	hudRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Padding:    core.All(16),
		Align:      gamewidget.AlignStart,
		Child:      hudPauseBtn,
	})

	// 4. Confirm dialog (pushed over Settings or Pause)
	openConfirm := func(onConfirm func()) {
		var confirmLayer *gamewidget.Layer
		cancelBtn := &gamewidget.Button{
			Text:    "Cancel",
			Height:  38,
			OnClick: func() { confirmLayer.Close() },
		}
		confirmBtn := &gamewidget.Button{
			Text:   "Confirm",
			Height: 38,
			OnClick: func() {
				confirmLayer.Close()
				if onConfirm != nil {
					onConfirm()
				}
			},
		}
		confirmRoot, _ := makeCenteredDialogRoot(300, 180,
			&gamewidget.Label{Text: "Discard & return?", Height: 26},
			cancelBtn,
			confirmBtn,
		)
		confirmLayer = layers.Push(confirmRoot, gamewidget.LayerOptions{
			Modal:             true,
			Dim:               core.RGBA(0x000000, 0.55),
			CloseOnBack:       true,
			CloseOnTapOutside: true,
			InitialFocus:      cancelBtn,
		})
	}

	// 3. SettingsMenu layer (pushed over Pause)
	store := save.NewFileSettingsStore(t.TempDir())
	var settings *gamewidget.SettingsMenu
	settings = gamewidget.NewSettingsMenu(gamewidget.SettingsMenuConfig{
		Store: store,
		OnBack: func() {
			if settings.Dirty() {
				openConfirm(func() {
					settings.Reset()
					settingsLayer.Close()
				})
				return
			}
			settingsLayer.Close()
		},
	})

	// 2. Pause menu layer (pushed over HUD)
	resumeBtn := &gamewidget.Button{Text: "Resume", Height: 40, OnClick: func() { pauseLayer.Close() }}
	settingsBtn := &gamewidget.Button{
		Text:   "Settings",
		Height: 40,
		OnClick: func() {
			settingsLayer = layers.PushSettings(settings, gamewidget.LayerOptions{
				Modal:       true,
				Dim:         core.RGBA(0x000000, 0.5),
				CloseOnBack: false, // Let SettingsMenu.OnBack check Dirty() and open Confirm!
			})
		},
	}
	quitBtn := &gamewidget.Button{
		Text:   "Quit to Title",
		Height: 40,
		OnClick: func() {
			openConfirm(func() {
				quitToTitle = true
				layers.PopAll()
			})
		},
	}
	pauseRoot, _ := makeCenteredDialogRoot(320, 240,
		&gamewidget.Label{Text: "Paused", Height: 28},
		resumeBtn,
		settingsBtn,
		quitBtn,
	)

	hudPauseBtn.OnClick = func() {
		pauseLayer = layers.Push(pauseRoot, gamewidget.LayerOptions{
			Modal:             true,
			Dim:               core.RGBA(0x000000, 0.45),
			CloseOnBack:       true,
			CloseOnTapOutside: true,
		})
	}

	layers = gamewidget.NewLayers(hudRoot)
	layers.Layout(bounds)
	hudRoot.SetFocus(hudPauseBtn)

	step := func(axes [gamepad.AxisCount]float32, buttons ...gamepad.Button) {
		layers.StepGamepad([]gamepad.Pad{makeLayerPad(1, axes, buttons...)})
	}
	release := func() {
		step(zeroAxes)
	}

	// Press South on HUD to open Pause.
	step(zeroAxes, gamepad.ButtonSouth)
	if layers.Len() != 2 || pauseRoot.Focused() != resumeBtn {
		t.Fatalf("expected Pause open with resumeBtn focused: len=%d focused=%v", layers.Len(), pauseRoot.Focused())
	}

	// Keeping South held on the next frame must NOT click Resume!
	step(zeroAxes, gamepad.ButtonSouth)
	if layers.Len() != 2 {
		t.Fatalf("held South button double-triggered Resume: len=%d", layers.Len())
	}
	release()

	// Move down with left stick to Settings, press South to push SettingsMenu.
	var stickDown [gamepad.AxisCount]float32
	stickDown[gamepad.AxisLeftY] = 0.85
	step(stickDown)
	if pauseRoot.Focused() != settingsBtn {
		t.Fatalf("stick down should focus settingsBtn, got %v", pauseRoot.Focused())
	}
	release()

	step(zeroAxes, gamepad.ButtonSouth)
	release()
	if layers.Len() != 3 || layers.Active() != settingsLayer {
		t.Fatalf("expected Settings pushed over Pause: len=%d", layers.Len())
	}

	// Switch Settings tab with RB -> Video, then LB -> Audio, toggle Mute All Audio so Settings is Dirty.
	step(zeroAxes, gamepad.ButtonRB)
	release()
	if settings.Tab() != gamewidget.SettingsTabVideo {
		t.Fatalf("expected Video tab after RB, got %v", settings.Tab())
	}
	step(zeroAxes, gamepad.ButtonLB)
	release()
	if settings.Tab() != gamewidget.SettingsTabAudio {
		t.Fatalf("expected Audio tab after LB, got %v", settings.Tab())
	}
	// Audio tab already focuses its first control (Mute All toggle); South toggles it,
	// then DPadDown + DPadLeft adjusts Master Volume.
	step(zeroAxes, gamepad.ButtonSouth)
	release()
	step(zeroAxes, gamepad.ButtonDPadDown)
	release()
	step(zeroAxes, gamepad.ButtonDPadLeft)
	release()
	if !settings.Dirty() {
		t.Fatal("expected SettingsMenu to be dirty after toggling Mute All and adjusting volume")
	}
	focusedBeforeConfirm := settings.Root().Focused()

	// Press East (Back) in dirty Settings -> opens Confirm modal as layer #4!
	step(zeroAxes, gamepad.ButtonEast)
	release()
	if layers.Len() != 4 {
		t.Fatalf("expected Confirm dialog pushed over Settings: len=%d", layers.Len())
	}

	// Pressing East on Confirm closes ONLY Confirm and restores focus inside Settings.
	step(zeroAxes, gamepad.ButtonEast)
	release()
	if layers.Len() != 3 || layers.Active() != settingsLayer {
		t.Fatalf("expected Back on Confirm to return to Settings: len=%d", layers.Len())
	}
	if settings.Root().Focused() != focusedBeforeConfirm {
		t.Fatalf("Settings focus should restore after Confirm closes: got %v, want %v", settings.Root().Focused(), focusedBeforeConfirm)
	}

	// Press East again -> Confirm reopens; D-pad down to "Confirm" and press South -> closes Confirm & Settings!
	step(zeroAxes, gamepad.ButtonEast)
	release()
	if layers.Len() != 4 {
		t.Fatalf("expected Confirm dialog reopened: len=%d", layers.Len())
	}
	step(zeroAxes, gamepad.ButtonDPadDown)
	release()
	step(zeroAxes, gamepad.ButtonSouth)
	release()
	if layers.Len() != 2 || layers.Active() != pauseLayer {
		t.Fatalf("confirming discard should return to Pause: len=%d", layers.Len())
	}
	if pauseRoot.Focused() != settingsBtn {
		t.Fatalf("Pause focus should restore to settingsBtn, got %v", pauseRoot.Focused())
	}

	// Navigate down to "Quit to Title" on Pause, press South -> Confirm, navigate to Confirm -> Quit!
	step(zeroAxes, gamepad.ButtonDPadDown)
	release()
	if pauseRoot.Focused() != quitBtn {
		t.Fatalf("expected quitBtn focused, got %v", pauseRoot.Focused())
	}
	step(zeroAxes, gamepad.ButtonSouth)
	release()
	if layers.Len() != 3 {
		t.Fatalf("expected Quit Confirm pushed: len=%d", layers.Len())
	}
	step(zeroAxes, gamepad.ButtonDPadDown)
	release()
	step(zeroAxes, gamepad.ButtonSouth)
	release()
	if !quitToTitle || layers.Len() != 1 || hudRoot.Focused() != hudPauseBtn {
		t.Fatalf("expected quitToTitle=true and HUD focus restored: quit=%v len=%d focused=%v", quitToTitle, layers.Len(), hudRoot.Focused())
	}
}

func TestLayersDrawOrderAndDimBackdrop(t *testing.T) {
	baseColor := core.RGB(0x114488)
	dimColor := core.RGBA(0x000000, 0.5)
	dialogColor := core.RGB(0x223344)

	baseRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: baseColor,
		Child:      &gamewidget.Label{Text: "Menu"},
	})
	dialogRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignCenter,
		Child: &gamewidget.Panel{
			Width:      200,
			Height:     120,
			Background: dialogColor,
			Child:      &gamewidget.Button{Text: "OK", Height: 36},
		},
	})

	layers := gamewidget.NewLayers(baseRoot)
	layers.Push(dialogRoot, gamewidget.LayerOptions{
		Modal: true,
		Dim:   dimColor,
	})

	callerFill := core.RGB(0xff00aa)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "layered-ui",
			Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
			Draw: func(d *core.Drawing, size core.Size) {
				d.SetFillColor(callerFill)
				layers.Draw(d, core.Bounds{Size: size})
				// Verify caller fill state was restored by issuing a FillRect.
				d.FillRect(0, 0, 1, 1)
			},
		}
	})

	ops := app.Find("layered-ui").Ops
	baseIdx, dimIdx, dialogIdx := -1, -1, -1
	for i, op := range ops {
		if op.Kind != core.DrawFillColor {
			continue
		}
		switch op.Color {
		case baseColor:
			if baseIdx < 0 {
				baseIdx = i
			}
		case dimColor:
			if dimIdx < 0 {
				dimIdx = i
			}
		case dialogColor:
			if dialogIdx < 0 {
				dialogIdx = i
			}
		}
	}
	if baseIdx < 0 || dimIdx < 0 || dialogIdx < 0 {
		t.Fatalf("missing expected fill ops: baseIdx=%d dimIdx=%d dialogIdx=%d", baseIdx, dimIdx, dialogIdx)
	}
	if !(baseIdx < dimIdx && dimIdx < dialogIdx) {
		t.Fatalf("draw order wrong: baseIdx=%d dimIdx=%d dialogIdx=%d (want base < dim < dialog)", baseIdx, dimIdx, dialogIdx)
	}
}

func TestLayersEdgeCases(t *testing.T) {
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}

	// 1. Nil and zero-value Layers are safe to query and feed input.
	var nilLayers *gamewidget.Layers
	if nilLayers.Base() != nil || nilLayers.Top() != nil || nilLayers.Active() != nil || nilLayers.Len() != 0 || nilLayers.HasModal() {
		t.Fatal("nil Layers should report empty state")
	}
	if nilLayers.Pop() != nil || nilLayers.PopAll() != 0 || nilLayers.Update(16*time.Millisecond) {
		t.Fatal("nil Layers mutations should be no-ops")
	}
	if nilLayers.OnPointerDown(core.Point{}) || nilLayers.OnKeyDown(core.KeyEvent{Key: "Escape"}) || nilLayers.HandleAction(gamewidget.NavBack) {
		t.Fatal("nil Layers input should return false")
	}

	var zeroLayers gamewidget.Layers
	zeroBtn := &gamewidget.Button{Text: "Zero", Width: 100, Height: 36}
	zeroRoot := gamewidget.NewRoot(zeroBtn)
	zeroLayer := zeroLayers.Push(zeroRoot, gamewidget.LayerOptions{Modal: true, CloseOnBack: true})
	if zeroLayer == nil || zeroLayers.Len() != 1 || zeroLayers.Base() != nil {
		t.Fatalf("zero-value Layers Push failed: layer=%v len=%d base=%v", zeroLayer, zeroLayers.Len(), zeroLayers.Base())
	}
	zeroLayers.Layout(bounds)
	zeroLayers.SyncGamepad(nil)
	zeroLayers.StepGamepad([]gamepad.Pad{makeLayerPad(1, [gamepad.AxisCount]float32{}, gamepad.ButtonEast)})
	if !zeroLayer.Closed() || zeroLayers.Len() != 0 {
		t.Fatalf("zero-value Layers should close layer via gamepad East: closed=%v len=%d", zeroLayer.Closed(), zeroLayers.Len())
	}

	// 2. Pushing a new modal while a previous modal is playing its CloseClip preserves focus restore to Base.
	baseBtn1 := &gamewidget.Button{Text: "First", Height: 36}
	baseBtn2 := &gamewidget.Button{Text: "Second", Height: 36}
	baseRoot := gamewidget.NewRoot(&gamewidget.VBox{Spacing: 8, Children: []gamewidget.Widget{baseBtn1, baseBtn2}})

	modalARoot, _ := makeCenteredDialogRoot(240, 140, &gamewidget.Button{Text: "A", Height: 36})
	modalBRoot, _ := makeCenteredDialogRoot(240, 140, &gamewidget.Button{Text: "B", Height: 36})

	closeTL := tween.NewTimeline()
	closeTL.Add(0, tween.Float64(1, 0, 100*time.Millisecond, core.Linear, func(float64) {}))

	layers := gamewidget.NewLayers(baseRoot)
	layers.Layout(bounds)
	baseRoot.SetFocus(baseBtn2)

	modalA := layers.Push(modalARoot, gamewidget.LayerOptions{Modal: true, CloseClip: closeTL})
	modalA.Close()
	if !modalA.Closing() || modalA.Closed() {
		t.Fatal("modalA should be closing")
	}
	// Push modalB while modalA is still animating closed.
	modalB := layers.Push(modalBRoot, gamewidget.LayerOptions{Modal: true})
	// Finish modalA's CloseClip while modalB is still open -> focus must NOT restore yet, and must transfer to modalB.
	layers.Update(120 * time.Millisecond)
	if !modalA.Closed() || baseRoot.Focused() != nil {
		t.Fatalf("modalA should be removed while base focus stays cleared under modalB: closed=%v focused=%v", modalA.Closed(), baseRoot.Focused())
	}
	modalB.Close()
	if baseRoot.Focused() != baseBtn2 {
		t.Fatalf("base focus should restore to baseBtn2 after modalB closes, got %v", baseRoot.Focused())
	}

	// 3. VBox styled via FrameDrawer counts as visible content for CloseOnTapOutside.
	frameBox := &gamewidget.VBox{
		Width:       200,
		Height:      120,
		Padding:     core.All(16),
		FrameDrawer: func(*core.Drawing, core.Bounds, gamewidget.WidgetState) {},
		Children:    []gamewidget.Widget{&gamewidget.Button{Text: "Inside", Height: 32}},
	}
	frameRoot := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.Transparent,
		Border:     core.Transparent,
		Align:      gamewidget.AlignCenter,
		Child:      frameBox,
	})
	frameLayer := layers.Push(frameRoot, gamewidget.LayerOptions{Modal: true, CloseOnTapOutside: true})
	// Tap on padded frame margin inside VBox (outside the Button) -> must NOT close.
	marginPt := core.Point{X: frameBox.Bounds().Origin.X + 4, Y: frameBox.Bounds().Origin.Y + 4}
	layers.OnPointerDown(marginPt)
	if frameLayer.Closed() {
		t.Fatal("tap inside FrameDrawer-styled VBox should not trigger CloseOnTapOutside")
	}
	frameLayer.Close()

	// 4. Non-modal CloseOnTapOutside above a modal CloseOnTapOutside closes only the top layer per tap.
	modalLayer := layers.Push(modalARoot, gamewidget.LayerOptions{Modal: true, CloseOnTapOutside: true})
	popoverRoot, _ := makeCenteredDialogRoot(120, 60, &gamewidget.Label{Text: "Hint", Height: 24})
	popoverLayer := layers.Push(popoverRoot, gamewidget.LayerOptions{Modal: false, CloseOnTapOutside: true})
	outsideAll := core.Point{X: 10, Y: 10}
	if !layers.OnPointerDown(outsideAll) {
		t.Fatal("tap outside popover over modal should still be blocked by modal")
	}
	if !popoverLayer.Closed() || modalLayer.Closed() {
		t.Fatalf("single tap outside should close only top popover: popoverClosed=%v modalClosed=%v", popoverLayer.Closed(), modalLayer.Closed())
	}
	if !layers.OnPointerDown(outsideAll) || !modalLayer.Closed() {
		t.Fatal("second tap outside should close modal layer")
	}
}

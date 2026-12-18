package steamworks

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestSimulatedDeckTextFieldOpensSteamKeyboard wires a Deck the way the input and gameui docs describe: RunningOnSteamDeck sets the tracker's gamepad override, and Root.SystemKeyboard opens Steam's keyboard through ShowTextInput.
func TestSimulatedDeckTextFieldOpensSteamKeyboard(t *testing.T) {
	r := newTestRoot(t)
	drv := NewFakeDriver()
	drv.SteamDeck = true
	steam := openFake(t, r.root, drv)

	tracker := input.NewDeviceTracker(nil, input.DeviceUnknown)
	if steam.RunningOnSteamDeck() {
		tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)
	}
	// Steam Input presents the built-in controls as a virtual Xbox pad.
	tracker.OnGamepadActivity("Steam Virtual Gamepad (Xbox 360)")
	if got := tracker.LastDevice(); got != input.DeviceGamepadSteamDeck {
		t.Fatalf("device on a Deck = %v, want steam_deck", got)
	}

	field := &gameui.TextField{Placeholder: "Hero name", MaxLength: 16, Height: 40}
	root := gameui.NewRoot(&gameui.VBox{Children: []gameui.Widget{field}})
	root.DeviceTracker = tracker
	root.SystemKeyboard = func(req gameui.SystemKeyboardRequest, done func(string, bool)) bool {
		return steam.ShowTextInput(req.Prompt, req.Text, uint32(req.MaxLength), req.Multiline, req.Secret, done)
	}
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.SetFocus(field)

	if !root.Activate() {
		t.Fatal("Activate returned false")
	}
	if root.OnScreenKeyboard != nil && root.OnScreenKeyboard.IsOpen() {
		t.Fatal("the in-game keyboard opened on a Deck with Steam's keyboard available")
	}
	reqs := drv.GamepadTextInputs()
	if len(reqs) != 1 || reqs[0] != (FakeGamepadTextInput{Description: "Hero name", MaxChars: 16}) {
		t.Fatalf("Steam keyboard requests = %+v", reqs)
	}

	drv.EmitGamepadTextInput(true, "Ada", 480)
	r.frame()
	if field.Text != "Ada" {
		t.Fatalf("field text = %q, want Ada", field.Text)
	}
	if root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen still true after Steam's keyboard closed")
	}
}

// TestSimulatedDeckFloatingKeyboardAndDefaultWindow exercises the floating Steam
// keyboard with gameui.SystemKeyboardRequest.Bounds and the 1280x800 fullscreen
// project.File.ApplyWindow default on a simulated Steam Deck.
func TestSimulatedDeckFloatingKeyboardAndDefaultWindow(t *testing.T) {
	drv := NewFakeDriver()
	drv.SteamDeck = true
	proj := project.MustParse([]byte("version: 2\nname: Starter\nid: dev.example.starter\nappVersion: 1.0.0\nwindow: {width: 480, height: 640}\n"))

	var steam *Client
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		steam, err = Open(cx, Options{AppID: 480, Driver: drv, Args: []string{}})
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		proj.ApplyWindow(cx, steam.RunningOnSteamDeck())
		return core.View{}
	})

	reqs := app.Window
	if len(reqs) != 2 ||
		reqs[0].Action != nsgotest.WindowSetFrame || reqs[0].Frame.Width != 1280 || reqs[0].Frame.Height != 800 ||
		reqs[1].Action != nsgotest.WindowSetFullScreen || !reqs[1].On {
		t.Fatalf("simulated Deck WindowRequests = %+v, want [setFrame(1280x800), setFullScreen(true)]", reqs)
	}

	tracker := input.NewDeviceTracker(nil, input.DeviceUnknown)
	if steam.RunningOnSteamDeck() {
		tracker.SetGamepadOverride(input.DeviceGamepadSteamDeck)
	}
	tracker.OnGamepadActivity("Steam Virtual Gamepad (Xbox 360)")

	field := &gameui.TextField{Placeholder: "Email", Keyboard: gameui.KeyboardEmail, Height: 40}
	root := gameui.NewRoot(&gameui.Panel{Width: 320, Padding: core.All(16), Child: &gameui.VBox{Children: []gameui.Widget{field}}})
	root.DeviceTracker = tracker
	root.SystemKeyboard = func(req gameui.SystemKeyboardRequest, done func(string, bool)) bool {
		mode := FloatingTextInputSingleLine
		switch {
		case req.Multiline:
			mode = FloatingTextInputMultipleLines
		case req.Keyboard == gameui.KeyboardEmail:
			mode = FloatingTextInputEmail
		case req.Keyboard == gameui.KeyboardNumber:
			mode = FloatingTextInputNumeric
		}
		b := req.Bounds
		return steam.ShowFloatingTextInput(mode, int32(b.Origin.X), int32(b.Origin.Y), int32(b.Size.Width), int32(b.Size.Height), func() {
			done("", false)
		})
	}
	root.Layout(core.Bounds{Size: core.Size{Width: 1280, Height: 800}})
	root.SetFocus(field)

	if !root.Activate() {
		t.Fatal("Activate returned false")
	}
	if !root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen false after floating keyboard opened")
	}
	wantBounds := root.FieldWindowBounds(field)
	floats := drv.FloatingTextInputs()
	wantFloat := FakeFloatingGamepadTextInput{
		Mode:   FloatingTextInputEmail,
		X:      int32(wantBounds.Origin.X),
		Y:      int32(wantBounds.Origin.Y),
		Width:  int32(wantBounds.Size.Width),
		Height: int32(wantBounds.Size.Height),
	}
	if len(floats) != 1 || floats[0] != wantFloat {
		t.Fatalf("floating requests = %+v, want [%+v]", floats, wantFloat)
	}

	root.OnKeyDown(core.KeyEvent{Key: "a"})
	root.OnKeyDown(core.KeyEvent{Key: "@"})
	root.OnKeyDown(core.KeyEvent{Key: "b"})
	drv.EmitFloatingGamepadTextInputDismissed()
	app.Advance(time.Second / 60)
	if field.Text != "a@b" {
		t.Fatalf("field text = %q, want a@b", field.Text)
	}
	if root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen still true after floating keyboard dismissed")
	}
}

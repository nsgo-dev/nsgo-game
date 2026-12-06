package gameui_test

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

type fakeSystemKeyboard struct {
	available bool
	requests  []gameui.SystemKeyboardRequest
	done      func(text string, submitted bool)
}

func (k *fakeSystemKeyboard) open(req gameui.SystemKeyboardRequest, done func(string, bool)) bool {
	if !k.available {
		return false
	}
	k.requests = append(k.requests, req)
	k.done = done
	return true
}

func newSystemKeyboardRoot(field gameui.Widget, kb *fakeSystemKeyboard) *gameui.Root {
	root := gameui.NewRoot(&gameui.Panel{Width: 320, Padding: core.All(16), Child: &gameui.VBox{Children: []gameui.Widget{field}}})
	root.DeviceTracker = input.NewDeviceTracker(nil, input.DeviceGamepadSteamDeck)
	root.SystemKeyboard = kb.open
	root.Layout(core.Bounds{Size: core.Size{Width: 640, Height: 360}})
	root.SetFocus(field)
	return root
}

func TestSystemKeyboardReplacesOnScreenKeyboardOnSteamDeck(t *testing.T) {
	var changes, submits []string
	field := &gameui.TextField{
		Placeholder: "Hero name",
		Text:        "Ada",
		MaxLength:   8,
		Filter:      gameui.FilterPrintable,
		Height:      40,
		OnChange:    func(s string) { changes = append(changes, s) },
		OnSubmit:    func(s string) { submits = append(submits, s) },
	}
	kb := &fakeSystemKeyboard{available: true}
	root := newSystemKeyboardRoot(field, kb)

	if !root.Activate() {
		t.Fatal("Activate on a focused TextField returned false")
	}
	if root.OnScreenKeyboard != nil && root.OnScreenKeyboard.IsOpen() {
		t.Fatal("OnScreenKeyboard opened although SystemKeyboard took the request")
	}
	if !root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen false while waiting for the result")
	}
	want := gameui.SystemKeyboardRequest{
		Prompt:    "Hero name",
		Text:      "Ada",
		MaxLength: 8,
		Keyboard:  gameui.KeyboardText,
		Bounds:    root.FieldWindowBounds(field),
	}
	if len(kb.requests) != 1 || kb.requests[0] != want {
		t.Fatalf("requests = %+v, want %+v", kb.requests, want)
	}
	if kb.requests[0].Bounds.Size.Width <= 0 || kb.requests[0].Bounds.Size.Height != 40 {
		t.Fatalf("Bounds = %+v, want positive width and height 40", kb.requests[0].Bounds)
	}

	// A second confirm while Steam's keyboard is up waits for the first result.
	if !root.Activate() || len(kb.requests) != 1 {
		t.Fatalf("second Activate opened another keyboard: %d requests", len(kb.requests))
	}

	// The result passes through the field's length limit and filter like typed text.
	kb.done("Ada Lovelace\x07", true)
	if root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen true after the result arrived")
	}
	if field.Text != "Ada Love" {
		t.Fatalf("field text = %q, want %q", field.Text, "Ada Love")
	}
	if len(changes) != 1 || changes[0] != "Ada Love" || len(submits) != 0 {
		t.Fatalf("changes = %q, submits = %q", changes, submits)
	}
	if root.Focused() != field {
		t.Fatalf("focus moved to %T", root.Focused())
	}

	// A stale second call of done is ignored.
	kb.done("ignored", true)
	if field.Text != "Ada Love" {
		t.Fatalf("stale result changed text to %q", field.Text)
	}

	// Canceling leaves the text alone; SubmitOnDone makes a submitted result fire OnSubmit.
	root.OnScreenKeyboard = gameui.NewOnScreenKeyboard(gameui.OSKLayoutAuto, nil)
	root.OnScreenKeyboard.SubmitOnDone = true
	root.Activate()
	kb.done("Grace", false)
	if field.Text != "Ada Love" || len(submits) != 0 {
		t.Fatalf("cancel changed text to %q or submitted %q", field.Text, submits)
	}
	root.Activate()
	kb.done("Grace", true)
	if field.Text != "Grace" || len(submits) != 1 || submits[0] != "Grace" {
		t.Fatalf("text = %q, submits = %q", field.Text, submits)
	}
}

func TestSystemKeyboardDescribesTextAreaAndSecretFields(t *testing.T) {
	area := &gameui.TextArea{Placeholder: "Message", Height: 80}
	kb := &fakeSystemKeyboard{available: true}
	root := newSystemKeyboardRoot(area, kb)
	root.Activate()
	if len(kb.requests) != 1 || !kb.requests[0].Multiline || kb.requests[0].Prompt != "Message" {
		t.Fatalf("text area request = %+v", kb.requests)
	}
	kb.done("line one\nline two", true)
	if area.Text != "line one\nline two" {
		t.Fatalf("text area text = %q", area.Text)
	}

	secret := &gameui.TextField{Secret: true, Keyboard: gameui.KeyboardNumber, Height: 40}
	kb = &fakeSystemKeyboard{available: true}
	newSystemKeyboardRoot(secret, kb).Activate()
	if len(kb.requests) != 1 || !kb.requests[0].Secret || kb.requests[0].Keyboard != gameui.KeyboardNumber {
		t.Fatalf("secret field request = %+v", kb.requests)
	}
}

func TestSystemKeyboardFallsBackToOnScreenKeyboard(t *testing.T) {
	field := &gameui.TextField{Placeholder: "Name", Height: 40}
	kb := &fakeSystemKeyboard{available: false}
	root := newSystemKeyboardRoot(field, kb)
	if !root.Activate() {
		t.Fatal("Activate returned false")
	}
	if root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen true after SystemKeyboard refused")
	}
	if root.OnScreenKeyboard == nil || !root.OnScreenKeyboard.IsOpen() {
		t.Fatal("OnScreenKeyboard did not open when SystemKeyboard refused")
	}
}

func TestSystemKeyboardSkippedForMouseAndReadonly(t *testing.T) {
	field := &gameui.TextField{Placeholder: "Name", Height: 40}
	kb := &fakeSystemKeyboard{available: true}
	root := newSystemKeyboardRoot(field, kb)
	root.DeviceTracker.SetDevice(input.DeviceMouse)
	root.Activate()
	if len(kb.requests) != 0 {
		t.Fatalf("SystemKeyboard opened for mouse activation: %+v", kb.requests)
	}

	readonly := &gameui.TextField{Readonly: true, Height: 40}
	kb = &fakeSystemKeyboard{available: true}
	newSystemKeyboardRoot(readonly, kb).Activate()
	if len(kb.requests) != 0 {
		t.Fatalf("SystemKeyboard opened for a readonly field: %+v", kb.requests)
	}
}

func TestSystemKeyboardFloatingBoundsAndDirectKeyEntry(t *testing.T) {
	field := &gameui.TextField{Placeholder: "Callsign", Height: 40}
	kb := &fakeSystemKeyboard{available: true}
	root := gameui.NewRoot(&gameui.Panel{Width: 320, Padding: core.All(16), Child: &gameui.VBox{Children: []gameui.Widget{field}}})
	root.DeviceTracker = input.NewDeviceTracker(nil, input.DeviceGamepadSteamDeck)
	root.SystemKeyboard = kb.open
	vp := gameui.NewViewport(640, 400, gameui.ScaleFit).WithWindowSize(1280, 800)
	root.Viewport = &vp
	root.Layout(core.Bounds{Size: core.Size{Width: 1280, Height: 800}})
	root.SetFocus(field)

	if !root.Activate() {
		t.Fatal("Activate returned false")
	}
	if len(kb.requests) != 1 {
		t.Fatalf("requests = %d, want 1", len(kb.requests))
	}
	// Viewport doubles 640x400 to 1280x800, so Bounds carries window coordinates for floating keyboards.
	wantBounds := root.FieldWindowBounds(field)
	if kb.requests[0].Bounds != wantBounds || wantBounds.Size.Height != 80 {
		t.Fatalf("Bounds = %+v, want %+v with window height 80", kb.requests[0].Bounds, wantBounds)
	}

	// A floating keyboard types ordinary key events into the focused field, then dismisses with submitted=false.
	root.OnKeyDown(core.KeyEvent{Key: "A"})
	root.OnKeyDown(core.KeyEvent{Key: "d"})
	root.OnKeyDown(core.KeyEvent{Key: "a"})
	kb.done("", false)
	if root.SystemKeyboardOpen() {
		t.Fatal("SystemKeyboardOpen true after floating keyboard dismissed")
	}
	if field.Text != "Ada" {
		t.Fatalf("field text = %q, want Ada", field.Text)
	}
}

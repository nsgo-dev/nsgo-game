package steamworks

import (
	"slices"
	"testing"
)

type textResult struct {
	text      string
	submitted bool
}

func TestShowTextInputDeliversOneResult(t *testing.T) {
	r := newTestRoot(t)
	drv := NewFakeDriver()
	c := openFake(t, r.root, drv)

	var got []textResult
	if !c.ShowTextInput("Hero name", "Ada", 0, false, false, func(text string, submitted bool) {
		got = append(got, textResult{text, submitted})
	}) {
		t.Fatal("ShowTextInput returned false with the keyboard available")
	}
	want := []FakeGamepadTextInput{{Description: "Hero name", Existing: "Ada", MaxChars: defaultTextInputMax}}
	if reqs := drv.GamepadTextInputs(); !slices.Equal(reqs, want) {
		t.Fatalf("requests = %+v, want %+v", reqs, want)
	}
	if c.ShowTextInput("Second", "", 8, true, true, func(string, bool) { t.Error("second keyboard result delivered") }) {
		t.Fatal("ShowTextInput opened a second keyboard while the first was open")
	}

	drv.EmitGamepadTextInput(true, "Ada Lovelace", 480)
	r.frame()
	if !slices.Equal(got, []textResult{{"Ada Lovelace", true}}) {
		t.Fatalf("results = %+v", got)
	}

	// A later dismissal belongs to no request and must not reach done again.
	drv.EmitGamepadTextInput(false, "", 480)
	r.frame()
	if len(got) != 1 {
		t.Fatalf("done ran %d times, want once", len(got))
	}

	if !c.ShowTextInput("Password", "", 12, true, true, func(text string, submitted bool) {
		got = append(got, textResult{text, submitted})
	}) {
		t.Fatal("ShowTextInput refused after the first keyboard closed")
	}
	if reqs := drv.GamepadTextInputs(); len(reqs) != 2 || reqs[1] != (FakeGamepadTextInput{Description: "Password", MaxChars: 12, MultiLine: true, Password: true}) {
		t.Fatalf("requests = %+v", reqs)
	}
	drv.EmitGamepadTextInput(false, "", 480)
	r.frame()
	if !slices.Equal(got, []textResult{{"Ada Lovelace", true}, {"", false}}) {
		t.Fatalf("results after cancel = %+v", got)
	}
}

func TestShowTextInputUnavailable(t *testing.T) {
	r := newTestRoot(t)
	drv := NewFakeDriver()
	drv.GamepadKeyboardUnavailable = true
	c := openFake(t, r.root, drv)

	if c.ShowTextInput("Name", "", 0, false, false, func(string, bool) { t.Error("done ran for a keyboard that never opened") }) {
		t.Fatal("ShowTextInput returned true without a keyboard")
	}
	drv.EmitGamepadTextInput(true, "stray", 480)
	r.frame()

	drv.GamepadKeyboardUnavailable = false
	opened := false
	if !c.ShowTextInput("Name", "", 0, false, false, func(string, bool) { opened = true }) {
		t.Fatal("a failed ShowTextInput left the keyboard marked open")
	}
	drv.EmitGamepadTextInput(true, "ok", 480)
	r.frame()
	if !opened {
		t.Fatal("done did not run after the keyboard became available")
	}

	var nilClient *Client
	if nilClient.ShowTextInput("Name", "", 0, false, false, func(string, bool) {}) {
		t.Fatal("nil client opened a keyboard")
	}
	if c.ShowTextInput("Name", "", 0, false, false, nil) {
		t.Fatal("ShowTextInput opened a keyboard without done")
	}
}

func TestShowFloatingTextInputDeliversOneDismissal(t *testing.T) {
	r := newTestRoot(t)
	drv := NewFakeDriver()
	c := openFake(t, r.root, drv)

	dismissed := 0
	if !c.ShowFloatingTextInput(FloatingTextInputEmail, 100, 200, 320, 48, func() { dismissed++ }) {
		t.Fatal("ShowFloatingTextInput returned false with the floating keyboard available")
	}
	want := []FakeFloatingGamepadTextInput{{Mode: FloatingTextInputEmail, X: 100, Y: 200, Width: 320, Height: 48}}
	if reqs := drv.FloatingTextInputs(); !slices.Equal(reqs, want) {
		t.Fatalf("floating requests = %+v, want %+v", reqs, want)
	}
	// Duplicate open while active is refused.
	if c.ShowFloatingTextInput(FloatingTextInputNumeric, 0, 0, 100, 40, func() { t.Error("second floating dismissal delivered") }) {
		t.Fatal("ShowFloatingTextInput opened a second floating keyboard while the first was open")
	}

	if !c.DismissFloatingGamepadTextInput() || drv.FloatingTextDismissals() != 1 {
		t.Fatalf("DismissFloatingGamepadTextInput failed: dismissals=%d", drv.FloatingTextDismissals())
	}
	drv.EmitFloatingGamepadTextInputDismissed()
	r.frame()
	if dismissed != 1 {
		t.Fatalf("dismissed = %d, want 1", dismissed)
	}

	// A stray dismissal callback does not invoke dismissed again.
	drv.EmitFloatingGamepadTextInputDismissed()
	r.frame()
	if dismissed != 1 {
		t.Fatalf("stray dismissal incremented count to %d", dismissed)
	}

	// Negative width/height are clamped to 0, and nil dismissed callback is allowed.
	if !c.ShowFloatingTextInput(FloatingTextInputMultipleLines, 10, 20, -5, -12, nil) {
		t.Fatal("ShowFloatingTextInput refused after the first floating keyboard closed")
	}
	reqs := drv.FloatingTextInputs()
	if len(reqs) != 2 || reqs[1] != (FakeFloatingGamepadTextInput{Mode: FloatingTextInputMultipleLines, X: 10, Y: 20, Width: 0, Height: 0}) {
		t.Fatalf("floating requests = %+v", reqs)
	}
	drv.EmitFloatingGamepadTextInputDismissed()
	r.frame()
}

func TestShowFloatingTextInputUnavailableAndNil(t *testing.T) {
	r := newTestRoot(t)
	drv := NewFakeDriver()
	drv.FloatingKeyboardUnavailable = true
	c := openFake(t, r.root, drv)

	if c.ShowFloatingTextInput(FloatingTextInputSingleLine, 0, 0, 200, 40, func() { t.Error("dismissed ran for an unavailable keyboard") }) {
		t.Fatal("ShowFloatingTextInput returned true when unavailable")
	}
	if c.DismissFloatingGamepadTextInput() {
		t.Fatal("DismissFloatingGamepadTextInput returned true when unavailable")
	}

	// Recover once available.
	drv.FloatingKeyboardUnavailable = false
	called := false
	if !c.ShowFloatingTextInput(FloatingTextInputNumeric, 5, 10, 80, 30, func() { called = true }) {
		t.Fatal("a failed ShowFloatingTextInput left floating keyboard marked open")
	}
	drv.EmitFloatingGamepadTextInputDismissed()
	r.frame()
	if !called {
		t.Fatal("dismissed did not run after floating keyboard became available")
	}

	var nilClient *Client
	if nilClient.ShowFloatingGamepadTextInput(FloatingTextInputSingleLine, 0, 0, 100, 30) {
		t.Fatal("nil client opened a floating keyboard")
	}
	if nilClient.DismissFloatingGamepadTextInput() {
		t.Fatal("nil client dismissed a floating keyboard")
	}
	if nilClient.ShowFloatingTextInput(FloatingTextInputSingleLine, 0, 0, 100, 30, func() {}) {
		t.Fatal("nil client opened a floating keyboard via ShowFloatingTextInput")
	}
	stop := nilClient.OnFloatingGamepadTextInputDismissed(func() {})
	stop()
}

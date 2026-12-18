package input_test

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestDeviceTrackerWatchKeysUnfocusedAndAutoRepeat(t *testing.T) {
	prompts := input.DefaultPromptTable()
	var tracker *input.DeviceTracker
	var stop func()
	var onChanges []input.DeviceKind
	var signalChanges []input.DeviceKind

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		tracker = input.NewDeviceTracker(cx, input.DeviceKeyboard)
		tracker.OnChange(func(d input.DeviceKind) {
			onChanges = append(onChanges, d)
		})
		cx.Effect(func() {
			signalChanges = append(signalChanges, tracker.LastDevice())
		})
		stop = tracker.WatchKeys(cx)

		v := core.View{
			TestID: "game",
			Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
			Children: []core.Node{
				core.Text{
					TestID: "jump-prompt",
					ContentFunc: func() string {
						return prompts.PromptFor("jump", tracker).Label
					},
				},
			},
		}
		tracker.Attach(&v)
		return v
	}, nsgotest.Size(400, 300), desktop)

	// Switch to gamepad while no view holds keyboard focus.
	app.Post(func() { tracker.OnGamepad(input.DeviceGamepadXbox) })
	app.Settle()
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("after gamepad: LastDevice = %v, want %v", got, input.DeviceGamepadXbox)
	}
	if got := app.Find("jump-prompt").Text; got != "[A]" {
		t.Fatalf("after gamepad: HUD prompt = %q, want %q", got, "[A]")
	}

	// Pressing a key with nothing focused switches to keyboard and notifies OnChange and the signal once.
	app.KeyDown("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("after unfocused key press: LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}
	if got := app.Find("jump-prompt").Text; got != "[Space]" {
		t.Fatalf("after unfocused key press: HUD prompt = %q, want %q", got, "[Space]")
	}
	wantOnChanges := []input.DeviceKind{input.DeviceGamepadXbox, input.DeviceKeyboard}
	if !slices.Equal(onChanges, wantOnChanges) {
		t.Fatalf("OnChange = %v, want %v", onChanges, wantOnChanges)
	}
	wantSignalChanges := []input.DeviceKind{input.DeviceKeyboard, input.DeviceGamepadXbox, input.DeviceKeyboard}
	if !slices.Equal(signalChanges, wantSignalChanges) {
		t.Fatalf("signal notifications = %v, want %v", signalChanges, wantSignalChanges)
	}

	// Auto-repeat while held causes no extra changes.
	for range 3 {
		app.KeyDown("space")
	}
	if !slices.Equal(onChanges, wantOnChanges) {
		t.Fatalf("after auto-repeat: OnChange = %v, want %v", onChanges, wantOnChanges)
	}
	if !slices.Equal(signalChanges, wantSignalChanges) {
		t.Fatalf("after auto-repeat: signal notifications = %v, want %v", signalChanges, wantSignalChanges)
	}

	// Switching to gamepad while a key is already held: auto-repeat and releasing that key do not switch back to keyboard.
	app.Post(func() { tracker.OnGamepad(input.DeviceGamepadXbox) })
	app.Settle()
	app.KeyDown("space") // repeat of already-held key
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("repeat of held key switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
	app.KeyUp("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("key release switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}

	// Holding two keys, switching to gamepad, and releasing one keeps gamepad until a new key goes down.
	app.KeyDown("a")
	app.KeyDown("b")
	app.Post(func() { tracker.OnGamepad(input.DeviceGamepadPlayStation) })
	app.Settle()
	app.KeyUp("a")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadPlayStation {
		t.Fatalf("releasing one of two held keys switched device to %v, want %v", got, input.DeviceGamepadPlayStation)
	}
	app.KeyDown("c")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("new key while another held: LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}
	app.KeyUp("b")
	app.KeyUp("c")

	// stop detaches cleanly and is idempotent.
	app.Post(func() {
		stop()
		stop()
		tracker.OnGamepad(input.DeviceGamepadXbox)
	})
	app.Settle()
	app.Key("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("after stop: key press switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
}

func TestDeviceTrackerWatchKeysPhysicalCodes(t *testing.T) {
	var tracker *input.DeviceTracker

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		tracker = input.NewDeviceTracker(cx, input.DeviceGamepadXbox)
		tracker.WatchKeys(cx)
		return core.View{TestID: "game", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}}
	}, desktop)

	// Physical key code switches device when unfocused.
	app.KeyCodeDown("ShiftLeft")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("after KeyCodeDown(ShiftLeft): LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}

	// Pressing ShiftRight while ShiftLeft is held introduces a new physical code even though logical "shift" stays held.
	app.Post(func() { tracker.OnGamepad(input.DeviceGamepadXbox) })
	app.Settle()
	app.KeyCodeDown("ShiftRight")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("after KeyCodeDown(ShiftRight) with ShiftLeft held: LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}
	app.KeyCodeUp("ShiftRight")
	app.KeyCodeUp("ShiftLeft")
}

func TestDeviceTrackerWatchKeysIgnoresTextInputAndIME(t *testing.T) {
	var tracker *input.DeviceTracker

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		text := core.NewSignal(cx, "")
		tracker = input.NewDeviceTracker(cx, input.DeviceGamepadXbox)
		tracker.WatchKeys(cx)
		return core.View{
			Children: []core.Node{
				core.Input{TestID: "field", Value: text.Get, OnChange: text.Set},
			},
		}
	}, desktop)

	app.Focus("id:field")
	app.KeyDown("a")
	app.KeyUp("a")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("typing into text input switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
	app.Compose("id:field", "ni")
	app.Commit("id:field", "日")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("IME composition switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
	if got := app.Find("id:field").Text; got != "a日" {
		t.Fatalf("field text = %q, want %q", got, "a日")
	}
}

func TestDeviceTrackerWatchKeysLifecycleAndEdgeCases(t *testing.T) {
	var (
		actions   = input.NewActions()
		tracker   *input.DeviceTracker
		watching  *core.Signal[bool]
		rootScope *core.Scope
		onChanges []input.DeviceKind
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		actions.WatchKeys(cx)
		watching = core.NewSignal(cx, true)
		tracker = input.NewDeviceTracker(cx, input.DeviceGamepadXbox)
		tracker.OnChange(func(d input.DeviceKind) {
			onChanges = append(onChanges, d)
		})
		return core.View{
			Children: []core.Node{
				core.Show{
					When: watching.Get,
					Then: func(child *core.Scope) core.Node {
						tracker.WatchKeys(child)
						return core.View{TestID: "child"}
					},
				},
			},
		}
	}, desktop)

	// Nil receiver and nil scope are safe no-ops.
	var nilTracker *input.DeviceTracker
	nilTracker.WatchKeys(rootScope)()

	// Disposing the child scope detaches the key watch.
	app.Post(func() { watching.Set(false) })
	app.Settle()
	app.Key("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("after scope disposal: key switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}

	// Starting WatchKeys while a key is already held does not spuriously switch to keyboard.
	app.KeyDown("w")
	app.Post(func() { watching.Set(true) })
	app.Settle()
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("already-held key switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
	// Calling WatchKeys again replaces the prior watch cleanly; a new key press fires OnChange once.
	app.Post(func() { tracker.WatchKeys(rootScope) })
	app.Settle()
	app.KeyDown("d")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("new key after re-watch: LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}
	if !slices.Equal(onChanges, []input.DeviceKind{input.DeviceKeyboard}) {
		t.Fatalf("OnChange = %v, want [%v]", onChanges, input.DeviceKeyboard)
	}
	app.KeyUp("d")
	app.KeyUp("w")

	// Calling WatchKeys(nil) detaches the active watch.
	app.Post(func() {
		tracker.WatchKeys(nil)()
		tracker.OnGamepad(input.DeviceGamepadXbox)
	})
	app.Settle()
	app.Key("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceGamepadXbox {
		t.Fatalf("after WatchKeys(nil): key switched device to %v, want %v", got, input.DeviceGamepadXbox)
	}
}

func TestDeviceTrackerAttachAndWatchKeysFocusedNoDuplicate(t *testing.T) {
	var tracker *input.DeviceTracker
	var onChanges []input.DeviceKind

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		tracker = input.NewDeviceTracker(cx, input.DeviceGamepadXbox)
		tracker.OnChange(func(d input.DeviceKind) {
			onChanges = append(onChanges, d)
		})
		tracker.WatchKeys(cx)
		v := core.View{
			TestID:    "game",
			Focusable: func() bool { return true },
			Style:     core.Style{Width: core.Pt(100), Height: core.Pt(100)},
		}
		tracker.Attach(&v)
		return v
	}, desktop)

	app.Focus("id:game")
	app.Key("space")
	if got := tracker.LastDeviceUntracked(); got != input.DeviceKeyboard {
		t.Fatalf("LastDevice = %v, want %v", got, input.DeviceKeyboard)
	}
	if !slices.Equal(onChanges, []input.DeviceKind{input.DeviceKeyboard}) {
		t.Fatalf("OnChange = %v, want single [%v]", onChanges, input.DeviceKeyboard)
	}
}

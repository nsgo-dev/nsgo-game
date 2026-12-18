package input_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestActionsControllerLossWatchesLiveInputWhileGameplayWaits(t *testing.T) {
	a := input.NewActions()
	a.Bind("jump", input.GamepadButton(gamepad.ButtonSouth), input.Key("space"))
	a.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true, AcceptOtherController: true, AcceptKeyboard: true})
	var show *core.Signal[bool]
	steps := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.WatchGamepads(cx)
		a.WatchKeys(cx)
		show = core.NewSignal(cx, false)
		return core.View{Children: []core.Node{
			core.Show{When: show.Get, Then: func(*core.Scope) core.Node {
				return core.Text{TestID: "reconnect-prompt", Content: "Controller disconnected"}
			}},
		}}
	}, nsgotest.Environment(core.Environment{Gamepads: true}))
	step := func(waiting bool) {
		t.Helper()
		before := steps
		app.Post(func() {
			a.Step()
			paused := a.PausedByControllerLoss()
			show.Set(paused)
			if !paused {
				steps++
			}
		})
		app.Settle()
		if paused := steps == before; paused != waiting || app.Exists("id:reconnect-prompt") != waiting {
			t.Fatalf("gameplay paused = %v, prompt visible = %v, want %v", paused, app.Exists("id:reconnect-prompt"), waiting)
		}
	}
	usePad := func(id int) {
		t.Helper()
		app.ConnectGamepad(id, "Pad")
		step(false)
		app.SetGamepadButton(id, gamepad.ButtonSouth, 1)
		step(false)
		app.SetGamepadButton(id, gamepad.ButtonSouth, 0)
		step(false)
	}

	usePad(1)
	app.KeyDown("space")
	app.KeyUp("space")
	app.DisconnectGamepad(1)
	step(false)

	usePad(1)
	app.DisconnectGamepad(1)
	step(true)
	step(true)
	app.ConnectGamepad(1, "Pad")
	step(false)

	app.DisconnectGamepad(1)
	step(true)
	app.ConnectGamepad(2, "Replacement")
	step(true)
	app.SetGamepadButton(2, gamepad.ButtonSouth, 1)
	step(false)
	app.DisconnectGamepad(2)
	step(true)
	app.KeyDown("space")
	step(false)
	app.KeyUp("space")
}

func TestActionsControllerLossIgnoresIdlePadsAndKeepsPolicyDuringReset(t *testing.T) {
	a := input.NewActions()
	a.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true})
	a.BindGamepadAxis("move", gamepad.AxisLeftX, input.GamepadAxisOptions{})
	active, idle := gamepad.Pad{ID: 1}, gamepad.Pad{ID: 2}
	a.OnGamepads([]gamepad.Pad{idle})
	a.OnGamepads(nil)
	if a.PausedByControllerLoss() {
		t.Fatal("an unused controller paused gameplay")
	}
	active.Axes[gamepad.AxisLeftX] = 1
	a.OnGamepads([]gamepad.Pad{active, idle})
	a.OnGamepads([]gamepad.Pad{idle})
	if a.PausedByControllerLoss() {
		t.Fatal("losing the active pad paused gameplay while another was connected")
	}
	a.OnGamepads([]gamepad.Pad{active})
	a.Reset()
	a.OnGamepads(nil)
	if !a.PausedByControllerLoss() {
		t.Fatal("reset lost the controller identity before disconnect")
	}
	a.OnKeyDown(core.KeyEvent{Key: "space"})
	idle.Buttons[gamepad.ButtonSouth] = 1
	a.OnGamepads([]gamepad.Pad{idle})
	if !a.PausedByControllerLoss() {
		t.Fatal("a disallowed recovery input resumed gameplay")
	}
	a.WatchGamepads(nil)
	if a.PausedByControllerLoss() {
		t.Fatal("explicitly stopping the watch left gameplay paused")
	}
}

func TestActionsControllerLossWakesForIdleControllerConnectionChanges(t *testing.T) {
	a := input.NewActions()
	a.Bind("jump", input.GamepadButton(gamepad.ButtonSouth))
	a.SetControllerLossPolicy(input.ControllerLossPolicy{Pause: true})
	draws := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.WatchGamepads(cx)
		loop := &gameloop.Loop{
			Rate:     60,
			OnDemand: true,
			Idle:     func() bool { return true },
			Update:   func(time.Duration) { a.Step() },
			Draw:     func(float64) { draws++ },
		}
		a.Wake = loop.MarkDirty
		loop.Run(cx)
		return core.View{}
	}, nsgotest.Environment(core.Environment{Gamepads: true}))
	app.ConnectGamepad(1, "Pad")
	app.SetGamepadButton(1, gamepad.ButtonSouth, 1)
	app.Advance(2 * frameStep)
	if !a.Pressed("jump") {
		t.Fatal("the loop did not sample the gamepad press")
	}
	app.SetGamepadButton(1, gamepad.ButtonSouth, 0)
	app.Advance(2 * frameStep)
	before := draws
	app.DisconnectGamepad(1)
	app.Advance(2 * frameStep)
	if draws <= before || !a.PausedByControllerLoss() {
		t.Fatalf("idle disconnect draw count = %d (was %d), paused = %v", draws, before, a.PausedByControllerLoss())
	}
	before = draws
	app.ConnectGamepad(1, "Pad")
	app.Advance(2 * frameStep)
	if draws <= before || a.PausedByControllerLoss() {
		t.Fatalf("idle reconnect draw count = %d (was %d), paused = %v", draws, before, a.PausedByControllerLoss())
	}
}

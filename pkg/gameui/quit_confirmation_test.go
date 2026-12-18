package gameui_test

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestQuitConfirmationKeyboard(t *testing.T) {
	var answer func(bool)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		open := core.NewSignal(cx, false)
		gameui.GuardQuit(cx, gameui.QuitGuardOptions{
			Guard: save.QuitGuard{Unsaved: func() bool { return true }},
			Ask:   func(reply func(bool)) { answer = reply },
			Pause: open.Set,
		})
		return gameui.QuitConfirmation{Open: open.Get, OnAnswer: func(proceed bool) { answer(proceed) }}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	for _, key := range []string{"Return", "Escape"} {
		app.RequestQuit(false)
		alert := app.Find("role:alertdialog")
		if alert.Props.Label != "Quit without saving?" || alert.Props.Description != "Progress since your last save will be lost." {
			t.Fatalf("alert accessibility: label=%q description=%q", alert.Props.Label, alert.Props.Description)
		}
		if !app.Find("id:quit-confirmation-cancel").Focused {
			t.Fatal("Cancel did not receive initial focus")
		}
		if app.Exists("id:quit-confirmation-save") {
			t.Fatal("Save and quit was available without a save callback")
		}
		app.Key(key)
		app.WaitForGone("id:quit-confirmation", time.Second)
		if app.Quits != 0 {
			t.Fatalf("%s let the application quit", key)
		}
	}
	app.RequestQuit(false)
	app.Key("Tab")
	if !app.Find("id:quit-confirmation-quit").Focused {
		t.Fatal("Tab did not focus Quit")
	}
	app.Key("Return")
	app.Settle()
	if app.Quits != 1 {
		t.Fatalf("confirmed quits = %d, want 1", app.Quits)
	}
}

func TestQuitConfirmationControllerSave(t *testing.T) {
	saveError := errors.New("storage full")
	var open, eligible *core.Signal[bool]
	var reported error
	var answers, saves int
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gamepad.EnableFocusNavigation(cx)
		open = core.NewSignal(cx, true)
		eligible = core.NewSignal(cx, false)
		return gameui.QuitConfirmation{
			Open: open.Get,
			OnAnswer: func(proceed bool) {
				if proceed {
					answers++
				}
				open.Set(false)
			},
			CanSave: eligible.Get,
			Save: func() error {
				saves++
				if saves == 1 {
					return saveError
				}
				return nil
			},
			Report: func(err error) { reported = err },
		}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Gamepads: true}), nsgotest.ManualFrames())

	if app.Exists("id:quit-confirmation-save") {
		t.Fatal("Save and quit was available while saving was disabled")
	}
	app.Post(func() { eligible.Set(true) })
	app.Settle()
	app.ConnectGamepad(0, "Controller")
	app.Advance(16 * time.Millisecond)
	press := func(button gamepad.Button) {
		app.SetGamepadButton(0, button, 1)
		app.Advance(16 * time.Millisecond)
		app.SetGamepadButton(0, button, 0)
		app.Advance(16 * time.Millisecond)
	}
	press(gamepad.ButtonEast)
	app.Advance(250 * time.Millisecond)
	app.WaitForGone("id:quit-confirmation", time.Second)
	if saves != 0 || answers != 0 {
		t.Fatalf("controller cancel saved or quit: saves=%d answers=%d", saves, answers)
	}

	app.Post(func() { open.Set(true) })
	app.WaitFor("id:quit-confirmation-cancel", time.Second)
	press(gamepad.ButtonDPadRight)
	press(gamepad.ButtonDPadRight)
	if !app.Find("id:quit-confirmation-save").Focused {
		t.Fatalf("controller did not focus Save and quit\n%s", app.Dump())
	}
	press(gamepad.ButtonSouth)
	app.Find("id:quit-confirmation-save-error")
	if saves != 1 || answers != 0 || !errors.Is(reported, saveError) {
		t.Fatalf("failed save: saves=%d answers=%d error=%v", saves, answers, reported)
	}
	press(gamepad.ButtonSouth)
	app.Advance(250 * time.Millisecond)
	app.WaitForGone("id:quit-confirmation", time.Second)
	if saves != 2 || answers != 1 {
		t.Fatalf("save retry: saves=%d answers=%d", saves, answers)
	}
}

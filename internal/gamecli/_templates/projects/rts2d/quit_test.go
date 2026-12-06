package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestQuitPausesAnUnfinishedSkirmish(t *testing.T) {
	var game *rootSkirmish
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return rootWith(cx, func(g *rootSkirmish) { game = g })
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Gamepads: true}))
	app.ConnectGamepad(0, "Controller")
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	app.Advance(250 * time.Millisecond)
	steps := game.w.steps
	if app.CloseWindow() {
		t.Fatal("the window closed with an unfinished skirmish")
	}
	app.Find("id:quit-confirmation-quit")
	app.Advance(time.Second)
	if game.w.steps != steps || app.Exists("id:quit-confirmation-save") {
		t.Fatal("the skirmish continued or offered a save while asking to quit")
	}
	app.SetGamepadButton(0, gamepad.ButtonEast, 1)
	app.Advance(100 * time.Millisecond)
	app.SetGamepadButton(0, gamepad.ButtonEast, 0)
	app.WaitForGone("id:quit-confirmation", time.Second)
	app.Advance(250 * time.Millisecond)
	if game.w.steps <= steps {
		t.Fatal("cancel did not resume the skirmish")
	}
	app.Post(func() { game.w.over = true })
	app.Settle()
	app.RequestQuit(false)
	app.Settle()
	if app.Quits != 1 || app.Exists("id:quit-confirmation") {
		t.Fatalf("after the skirmish finished: quits=%d over=%t\n%s", app.Quits, game.w.over, app.Dump())
	}
}

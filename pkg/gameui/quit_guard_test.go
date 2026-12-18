package gameui_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestGuardQuitWaitsForConfirmationAndSavesOnForcedQuit(t *testing.T) {
	unsaved := true
	failed := errors.New("save failed")
	var answer func(bool)
	var pauses []bool
	var problems []error
	saves, asks := 0, 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gameui.GuardQuit(cx, gameui.QuitGuardOptions{
			Guard: save.QuitGuard{
				Unsaved: func() bool { return unsaved },
				Save:    func() error { saves++; return failed },
			},
			Ask: func(reply func(bool)) { answer = reply; asks++ },
			Pause: func(paused bool) {
				pauses = append(pauses, paused)
			},
			Report: func(err error) { problems = append(problems, err) },
		})
		return core.Text{TestID: "game", Content: "Game"}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	app.RequestQuit(false)
	app.Settle()
	if asks != 1 || app.Quits != 0 || !slices.Equal(pauses, []bool{true}) {
		t.Fatalf("first quit: asks=%d quits=%d pauses=%v", asks, app.Quits, pauses)
	}
	if app.CloseWindow() {
		t.Fatal("duplicate window close bypassed the pending quit confirmation")
	}
	app.Post(func() { answer(false) })
	app.Settle()
	if asks != 1 || app.Quits != 0 || !slices.Equal(pauses, []bool{true, false}) {
		t.Fatalf("cancel: asks=%d quits=%d pauses=%v", asks, app.Quits, pauses)
	}
	app.RequestQuit(true)
	app.Settle()
	if asks != 1 || app.Quits != 1 || saves != 1 || len(problems) != 1 || !errors.Is(problems[0], failed) {
		t.Fatalf("forced quit: asks=%d quits=%d saves=%d errors=%v", asks, app.Quits, saves, problems)
	}
	app.Post(func() { unsaved = false })
	app.Settle()
	app.RequestQuit(false)
	app.Settle()
	if asks != 1 || app.Quits != 2 || saves != 1 {
		t.Fatalf("clean quit: asks=%d quits=%d saves=%d", asks, app.Quits, saves)
	}
}

func TestGuardQuitWindowCloseAfterConfirmation(t *testing.T) {
	asks := 0
	var answer func(bool)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gameui.GuardQuit(cx, gameui.QuitGuardOptions{
			Guard: save.QuitGuard{Unsaved: func() bool { return true }},
			Ask:   func(reply func(bool)) { answer = reply; asks++ },
		})
		return core.Text{TestID: "game", Content: "Game"}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	if app.CloseWindow() || asks != 1 {
		t.Fatalf("initial close: asks=%d, want one confirmation", asks)
	}
	app.Post(func() { answer(false) })
	app.Settle()
	if !app.Exists("id:game") {
		t.Fatal("cancel closed the window")
	}
	if app.CloseWindow() || asks != 2 {
		t.Fatalf("second close: asks=%d, want another confirmation", asks)
	}
	app.Post(func() { answer(true) })
	app.Settle()
	if app.Exists("id:game") || asks != 2 {
		t.Fatalf("approved close: game present=%t asks=%d", app.Exists("id:game"), asks)
	}
}

func TestGuardQuitAsksWhenOrdinarySaveFails(t *testing.T) {
	failed := errors.New("save failed")
	shouldFail := true
	asked := 0
	var answer func(bool)
	var reported error
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		gameui.GuardQuit(cx, gameui.QuitGuardOptions{
			Guard: save.QuitGuard{
				Unsaved: func() bool { return true },
				CanSave: func() bool { return true },
				Save: func() error {
					if shouldFail {
						return failed
					}
					return nil
				},
			},
			Ask:    func(reply func(bool)) { answer = reply; asked++ },
			Report: func(err error) { reported = err },
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))
	app.RequestQuit(false)
	app.Settle()
	if asked != 1 || app.Quits != 0 || !errors.Is(reported, failed) {
		t.Fatalf("failed auto-save: asks=%d quits=%d error=%v", asked, app.Quits, reported)
	}
	app.Post(func() {
		answer(false)
		shouldFail = false
	})
	app.Settle()
	app.RequestQuit(false)
	app.Settle()
	if asked != 1 || app.Quits != 1 {
		t.Fatalf("successful auto-save: asks=%d quits=%d", asked, app.Quits)
	}
}

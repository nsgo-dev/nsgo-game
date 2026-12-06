package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestFirstLaunchPromptComesBeforeHome(t *testing.T) {
	h := launch(t)
	if !h.app.Exists("id:first-launch-accessibility") {
		t.Fatal("a first launch did not open on the accessibility prompt")
	}
	if h.s.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}
	h.app.Key("enter")
	h.app.Advance(2 * step)
	if h.app.Exists("id:first-launch-accessibility") || !h.app.Exists("id:home") {
		t.Fatal("Return did not close the first-launch prompt onto Home")
	}
	if !h.s.assist.CaptionsEnabled() || !h.s.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	h := launch(t)
	h.app.ConnectGamepad(1, "Xbox Wireless Controller")
	h.app.Advance(2 * step)
	h.pressPad(gamepad.ButtonStart)
	if h.app.Exists("id:first-launch-accessibility") || !h.s.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt with captions on")
	}

	h = launch(t)
	h.app.Press("id:first-launch-continue")
	h.app.Advance(2 * step)
	if h.app.Exists("id:first-launch-accessibility") || !h.s.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibilityTab(t *testing.T) {
	h := launch(t)
	h.app.ConnectGamepad(1, "Xbox Wireless Controller")
	h.app.Advance(2 * step)
	h.pressPad(gamepad.ButtonBack)
	h.expectTop(pageSettings, "Back on first-launch prompt")
	if !h.app.Exists("id:reduce-motion") {
		t.Fatal("Back on the first-launch prompt did not open the Accessibility tab")
	}

	h = launch(t)
	h.app.Press("id:first-launch-more-options")
	h.expectTop(pageSettings, "tapping More options")
	if !h.app.Exists("id:reduce-motion") {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

func TestHomeAndPlayOpenSettingsByKeyboardControllerAndTouch(t *testing.T) {
	h := start(t, onDesktop)
	h.app.Key("o")
	h.expectTop(pageSettings, "O on Home")
	h.s.nav.Pop(1)
	h.expectTop(pageHome, "leaving Settings")

	h.app.ConnectGamepad(1, "Xbox Wireless Controller")
	h.app.Advance(2 * step)
	h.pressPad(gamepad.ButtonBack)
	h.expectTop(pageSettings, "Back on Home")
	h.s.nav.Pop(1)
	h.expectTop(pageHome, "leaving Settings")

	h.app.Press("id:open-settings")
	h.expectTop(pageSettings, "Settings button on Home")
	h.s.nav.Pop(1)
	h.expectTop(pageHome, "leaving Settings")

	h.app.Press("id:play")
	h.expectTop(pagePlay, "entering Play")
	h.app.Key("o")
	h.expectTop(pageSettings, "O during Play")
	if !h.game().loop.Paused {
		t.Fatal("opening Settings from Play did not pause the game loop")
	}
	h.s.nav.Pop(1)
	h.expectTop(pagePlay, "returning to Play")

	h.pressPad(gamepad.ButtonBack)
	h.expectTop(pageSettings, "Back during Play")
	h.s.nav.Pop(1)
	h.expectTop(pagePlay, "returning to Play")

	h.app.Press("id:game-settings")
	h.expectTop(pageSettings, "Settings button during Play")
}

func TestFirstLaunchPromptDoesNotReturnAfterRelaunch(t *testing.T) {
	h := start(t)
	h = launch(t, nsgotest.Storage(keep(h.app)))
	if h.app.Exists("id:first-launch-accessibility") || !h.app.Exists("id:home") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
}

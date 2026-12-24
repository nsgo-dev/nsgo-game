package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func settingsShown(app *nsgotest.App, g *hearthGame) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

func TestFirstLaunchPromptComesBeforePlay(t *testing.T) {
	app, g := launchGame(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("a first launch did not open on the accessibility prompt")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	key(app, "enter")
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Return did not close the first-launch prompt")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pad(app, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt with captions on")
	}

	app, g = launchGame(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	pad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") {
		t.Fatal("closing the settings opened from More options did not return to the game")
	}

	app, g = launchGame(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * frame)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

func TestHUDOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	key(app, "o")
	if !settingsShown(app, g) {
		t.Fatal("O did not open the settings")
	}
	key(app, "escape")
	if settingsShown(app, g) {
		t.Fatal("Escape did not close the settings")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back did not open the settings")
	}
	pad(app, gamepad.ButtonEast)
	if settingsShown(app, g) {
		t.Fatal("East did not close the settings")
	}

	app.Press("id:title-settings")
	app.Advance(2 * frame)
	if !settingsShown(app, g) || len(app.Find("id:settings-canvas").Ops) == 0 {
		t.Fatal("the HUD Settings button did not open and draw the settings")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	key(app, "p")
	if !app.Exists("id:pause-menu") {
		t.Fatal("P did not pause the game")
	}
	key(app, "o")
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	played := g.h.played
	app.Advance(300 * time.Millisecond)
	key(app, "escape")
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.h.played != played {
		t.Fatal("Escape did not close the settings back onto the paused game")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the pause menu did not open the settings")
	}
	pad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") {
		t.Fatal("East did not close the settings back onto the paused game")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * frame)
	if !settingsShown(app, g) {
		t.Fatal("the pause menu's Settings button did not open the settings")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pad(app, gamepad.ButtonBack)
	pad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pad(app, gamepad.ButtonDPadLeft)
	}
	pad(app, gamepad.ButtonEast)
	if err := g.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, g = launchGame(t, nsgotest.Storage(kept))
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := g.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestEventsAreCaptionedAndReduceMotionApplies(t *testing.T) {
	app, g := startGame(t)
	key(app, "space")
	if !app.Exists("text:Fire stoked") {
		t.Fatal("stoking the fire was not captioned")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + frame)
	key(app, "space")
	if app.Exists("text:Fire stoked") {
		t.Fatal("stoking the fire was captioned with captions off")
	}

	if err := g.assist.SetReduceMotion(true); err != nil {
		t.Fatal(err)
	}
	steps := g.steps
	app.Advance(10 * frame)
	if g.steps != steps {
		t.Fatalf("flame steps advanced from %d to %d with Reduce Motion on", steps, g.steps)
	}
}

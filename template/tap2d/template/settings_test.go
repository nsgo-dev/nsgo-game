package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressPad(app *nsgotest.App, b gamepad.Button) {
	app.SetGamepadButton(1, b, 1)
	app.Advance(2 * step)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * step)
}

func settingsShown(app *nsgotest.App, g *tapGame) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

func TestFirstLaunchPromptComesBeforePlay(t *testing.T) {
	app, g := launchTapApp(t)
	app.Advance(2 * step)
	if !app.Exists("id:first-launch-accessibility") || app.Exists("id:title-settings") {
		t.Fatal("a first launch did not open on the accessibility prompt alone")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	app.Key("enter")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-settings") {
		t.Fatal("Return did not close the first-launch prompt")
	}
	if g.run.Score != 0 {
		t.Fatal("the Return that closed the prompt also scored a tap")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchTapApp(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt with captions on")
	}

	app, g = launchTapApp(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchTapApp(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") {
		t.Fatal("closing the settings opened from More options did not return to the game")
	}

	app, g = launchTapApp(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * step)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

func TestHUDOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := launchTapApp(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)

	app.Key("o")
	app.Advance(2 * step)
	if !settingsShown(app, g) {
		t.Fatal("O did not open the settings")
	}
	app.Key("escape")
	app.Advance(2 * step)
	if settingsShown(app, g) {
		t.Fatal("Escape did not close the settings")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) {
		t.Fatal("East did not close the settings")
	}

	app.Press("id:title-settings")
	app.Advance(2 * step)
	if !settingsShown(app, g) || len(app.Find("id:settings-canvas").Ops) == 0 {
		t.Fatal("the HUD Settings button did not open and draw the settings")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := launchTapApp(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)

	app.Key("escape")
	app.Advance(2 * step)
	if !app.Exists("id:pause-menu") {
		t.Fatal("Escape did not pause the game")
	}
	app.Key("o")
	app.Advance(2 * step)
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	obsX := g.run.Obstacles[0].X
	app.Advance(300 * time.Millisecond)
	app.Key("escape")
	app.Advance(2 * step)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.run.Obstacles[0].X != obsX {
		t.Fatal("Escape did not close the settings back onto the paused run")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the pause menu did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") {
		t.Fatal("East did not close the settings back onto the paused run")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * step)
	if !settingsShown(app, g) {
		t.Fatal("the pause menu's Settings button did not open the settings")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := launchTapApp(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	pressPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressPad(app, gamepad.ButtonDPadLeft)
	}
	pressPad(app, gamepad.ButtonEast)
	if err := g.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, g = launchTapApp(t, nsgotest.Storage(kept))
	app.Advance(2 * step)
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

func TestEventsAreCaptioned(t *testing.T) {
	app, g := launchTapApp(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	app.Press("game-canvas")
	app.Advance(2 * step)
	if !app.Exists("text:Dash chime") {
		t.Fatal("tapping was not captioned")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + step)
	app.Press("game-canvas")
	app.Advance(2 * step)
	if app.Exists("text:Dash chime") {
		t.Fatal("tapping was captioned with captions off")
	}
}

package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressPad(app *nsgotest.App, b gamepad.Button) {
	app.SetGamepadButton(1, b, 1)
	app.Advance(2 * stepTime)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * stepTime)
}

func settingsShown(app *nsgotest.App, g *sparkGame) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

func TestFirstLaunchPromptComesBeforeLevels(t *testing.T) {
	app, g := launchGame(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("a first launch did not open on the accessibility prompt")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	app.Key("enter")
	app.Advance(2 * stepTime)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Return did not close the first-launch prompt")
	}
	if g.screen.Get() != screenLevels {
		t.Fatal("the Return that closed the prompt also started a level")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * stepTime)
	pressPad(app, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt with captions on")
	}

	app, g = launchGame(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * stepTime)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * stepTime)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") {
		t.Fatal("closing the settings opened from More options did not return to level select")
	}

	app, g = launchGame(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * stepTime)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

func TestTitleOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	app.Key("o")
	app.Advance(2 * stepTime)
	if !settingsShown(app, g) {
		t.Fatal("O on level select did not open the settings")
	}
	app.Key("escape")
	app.Advance(2 * stepTime)
	if settingsShown(app, g) || g.screen.Get() != screenLevels {
		t.Fatal("Escape did not close the settings back onto level select")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * stepTime)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on level select did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) {
		t.Fatal("East did not close the settings")
	}

	app.Press("id:title-settings")
	app.Advance(2 * stepTime)
	if !settingsShown(app, g) || len(app.Find("id:settings-canvas").Ops) == 0 {
		t.Fatal("the level select Settings button did not open and draw the settings")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	key(app, "enter")
	app.Key("p")
	app.Advance(2 * stepTime)
	if !app.Exists("id:pause-menu") {
		t.Fatal("P did not open the pause menu")
	}
	app.Key("o")
	app.Advance(2 * stepTime)
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	app.Key("escape")
	app.Advance(2 * stepTime)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") {
		t.Fatal("Escape did not close the settings back onto the pause menu")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * stepTime)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the pause menu did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") {
		t.Fatal("East did not close the settings back onto the pause menu")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * stepTime)
	if !settingsShown(app, g) {
		t.Fatal("the pause menu Settings button did not open the settings")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * stepTime)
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

func TestCaptionsAndReduceMotionApply(t *testing.T) {
	app, g := startGame(t)
	key(app, "enter")
	g.bump(DirLeft)
	app.Advance(2 * stepTime)
	if !app.Exists("text:Wall bump") {
		t.Fatal("wall bump was not captioned")
	}
	if err := g.assist.SetReduceMotion(true); err != nil {
		t.Fatal(err)
	}
	g.tweens.Clear()
	g.bumpX, g.bumpY = 0, 0
	g.bump(DirLeft)
	app.Advance(2 * stepTime)
	if g.bumpX != 0 || g.bumpY != 0 {
		t.Fatalf("bump shook to (%v, %v) with Reduce Motion on", g.bumpX, g.bumpY)
	}
}

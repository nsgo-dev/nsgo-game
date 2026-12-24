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
	app.Advance(2 * frame)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * frame)
}

func settingsShown(app *nsgotest.App, g *leagueGame) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

func TestFirstLaunchPromptComesBeforePlay(t *testing.T) {
	app, g := launchGame(t, defaultServer)
	app.Advance(2 * frame)
	if !app.Exists("id:first-launch-accessibility") || app.Exists("id:title-settings") {
		t.Fatal("a first launch did not open on the accessibility prompt alone")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	app.Key("enter")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-settings") {
		t.Fatal("Return did not close the first-launch prompt")
	}
	if g.started.GetUntracked() {
		t.Fatal("the Return that closed the prompt also started a round")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchGame(t, defaultServer)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pressPad(app, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt with captions on")
	}

	app, g = launchGame(t, defaultServer)
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchGame(t, defaultServer)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") {
		t.Fatal("closing the settings opened from More options did not return to the game")
	}

	app, g = launchGame(t, defaultServer)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * frame)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

func TestTitleOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t, defaultServer)
	app.Key("o")
	app.Advance(2 * frame)
	if !settingsShown(app, g) {
		t.Fatal("O did not open the settings")
	}
	app.Key("escape")
	app.Advance(2 * frame)
	if settingsShown(app, g) {
		t.Fatal("Escape did not close the settings")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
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
	app, g := startGame(t, defaultServer)
	app.Press("game-canvas")
	app.Advance(2 * frame)
	app.Key("escape")
	app.Advance(2 * frame)
	if !app.Exists("id:pause-menu") {
		t.Fatal("Escape did not pause the round")
	}
	app.Key("o")
	app.Advance(2 * frame)
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	rem := g.round.Remaining()
	app.Advance(300 * time.Millisecond)
	app.Key("escape")
	app.Advance(2 * frame)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.round.Remaining() != rem {
		t.Fatal("Escape did not close the settings back onto the paused round")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the pause menu did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") {
		t.Fatal("East did not close the settings back onto the paused round")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * frame)
	if !settingsShown(app, g) {
		t.Fatal("the pause menu's Settings button did not open the settings")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t, defaultServer)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	pressPad(app, gamepad.ButtonBack)
	pressPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressPad(app, gamepad.ButtonDPadLeft)
	}
	pressPad(app, gamepad.ButtonEast)
	if err := g.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}
	if got := g.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after four steps down, want 0.8", got)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, g = launchGame(t, defaultServer, nsgotest.Storage(kept))
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := g.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("the relaunched mixer plays at master %v, want 0.8", got)
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestSoundsAreCaptioned(t *testing.T) {
	app, g := startGame(t, defaultServer)
	app.Press("game-canvas")
	g.round.Marker = g.round.ZoneCenter
	app.Press("game-canvas")
	app.Advance(2 * frame)
	if !app.Exists("text:Zone hit chime") {
		t.Fatal("a hit was not captioned")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + frame)
	g.round.Marker = g.round.ZoneCenter
	app.Press("game-canvas")
	app.Advance(2 * frame)
	if app.Exists("text:Zone hit chime") {
		t.Fatal("a hit was captioned with captions off")
	}
}

package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// settingsShown reports whether the settings menu is open and on screen.
func settingsShown(app *nsgotest.App, g *shooter) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

// TestFirstLaunchPromptComesBeforeTheTitle checks that a first launch opens on the accessibility prompt, not the title screen, that it waits for the player before anything plays, as the game's first sound is the music a run starts, that the key that closes it starts no run, and that Return closes it, turns captions on and shows the title screen.
func TestFirstLaunchPromptComesBeforeTheTitle(t *testing.T) {
	app, g := launch(t)
	app.Advance(2 * step)
	if !app.Exists("id:first-launch-accessibility") || app.Exists("id:title-menu") {
		t.Fatal("a first launch did not open on the accessibility prompt alone")
	}
	app.Advance(time.Second)
	if g.phase.GetUntracked() != phaseTitle || !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt did not wait for the player")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	app.Key("enter")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("Return did not close the first-launch prompt onto the title screen")
	}
	if g.phase.GetUntracked() != phaseTitle {
		t.Fatal("the Return that closed the prompt also started a run")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

// TestFirstLaunchPromptClosesByControllerAndTouch closes the prompt with a controller's Start, and with a tap on Continue.
func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launch(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || g.phase.GetUntracked() != phaseTitle || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt onto the title screen with captions on")
	}

	app, g = launch(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

// TestFirstLaunchMoreOptionsOpensAccessibility opens the settings menu's Accessibility tab from the prompt, with the controller's Back button and with a tap on More options.
func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launch(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("closing the settings opened from More options did not return to the title screen")
	}

	app, g = launch(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * step)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

// TestTitleOpensSettingsByKeyboardControllerAndTouch opens the settings from the title screen with O, the controller's Back button and the Settings button, and closes them with Escape and East, back on the title screen.
func TestTitleOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	app.Key("o")
	app.Advance(2 * step)
	if !settingsShown(app, g) {
		t.Fatal("O on the title screen did not open the settings")
	}
	app.Key("escape")
	app.Advance(2 * step)
	if settingsShown(app, g) || !app.Exists("id:title-menu") || g.phase.GetUntracked() != phaseTitle {
		t.Fatal("Escape did not close the settings back onto the title screen")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the title screen did not open the settings")
	}
	pressPad(app, gamepad.ButtonEast)
	if settingsShown(app, g) || g.phase.GetUntracked() != phaseTitle {
		t.Fatal("East did not close the settings back onto the title screen")
	}

	app.Press("id:title-settings")
	app.Advance(2 * step)
	if !settingsShown(app, g) || len(app.Find("id:settings-canvas").Ops) == 0 {
		t.Fatal("the title screen's Settings button did not open and draw the settings")
	}
}

// TestPauseOpensSettingsByKeyboardControllerAndTouch opens the settings from the pause menu with O, the controller's Back button and the Settings button; closing them leaves the run paused.
func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startPlaying(t)
	app.Key("escape")
	app.Advance(2 * step)
	app.Key("o")
	app.Advance(2 * step)
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	elapsed := g.run.elapsed
	app.Advance(300 * time.Millisecond)
	app.Key("escape")
	app.Advance(2 * step)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.run.elapsed != elapsed {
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

// TestSettingsSaveAndSurviveARelaunch turns the master volume down with a controller, which the menu saves as it changes, and relaunches the game on the storage the first session kept: the volume holds, captions stay on, and the first-launch prompt does not return.
func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAudio {
		t.Fatalf("Back did not open the settings on the Audio tab: tab %v", g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonDPadDown) // Master volume
	for range 4 {
		pressPad(app, gamepad.ButtonDPadLeft)
	}
	pressPad(app, gamepad.ButtonEast)
	if err := g.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}
	if got := g.sounds.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after four steps down, want 0.8", got)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, g = launch(t, nsgotest.Storage(kept))
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := g.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if got := g.sounds.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("the relaunched mixer plays at master %v, want 0.8", got)
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

// TestSoundsAreCaptioned checks that a bomb's blast shows its caption while captions are on, and nothing while they are off.
func TestSoundsAreCaptioned(t *testing.T) {
	app, g := startPlaying(t)
	app.Key("x")
	app.Advance(2 * step)
	if !app.Exists("text:Bomb blast") {
		t.Fatal("the bomb's blast was not captioned")
	}

	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + step)
	app.Key("x")
	app.Advance(2 * step)
	if app.Exists("text:Bomb blast") {
		t.Fatal("the bomb's blast was captioned with captions off")
	}
}

// TestCaptionsRunOutOnTheEndScreen checks that a caption shown as a run ends, such as a power-up caught in its last moments, runs out on the end screen instead of staying there.
func TestCaptionsRunOutOnTheEndScreen(t *testing.T) {
	app, g := startPlaying(t)
	g.captions.ShowSFX("Power-up chimes", captionTime)
	g.end()
	app.Advance(2 * step)
	if !app.Exists("id:end-menu") || !app.Exists("text:Power-up chimes") {
		t.Fatal("the run did not end with its last caption on screen")
	}
	app.Advance(captionTime + step)
	if app.Exists("text:Power-up chimes") {
		t.Fatal("a caption shown as the run ended stayed on the end screen")
	}
}

// TestReduceFlashesDimsTheBombFlash checks that the bomb's white-out stays a faint tint with Reduce Flashes on.
func TestReduceFlashesDimsTheBombFlash(t *testing.T) {
	app, g := startPlaying(t)
	if err := g.assist.SetReduceFlashes(true); err != nil {
		t.Fatal(err)
	}
	app.Key("x")
	app.Advance(2 * step)
	if g.run.bombFlash == 0 || !g.run.reduceFlashes {
		t.Fatalf("a bomb with Reduce Flashes on: flash %v, reduce %v", g.run.bombFlash, g.run.reduceFlashes)
	}
}

package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func settingsShown(app *nsgotest.App, g *survivors) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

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

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * step)
	pressPad(app, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAudio {
		t.Fatalf("Back did not open the settings on the Audio tab: tab %v", g.settingsMenu.Tab())
	}
	pressPad(app, gamepad.ButtonDPadDown)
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

func TestSoundsAreCaptionedAndReduceFlashesApplies(t *testing.T) {
	app, g := startPlaying(t)
	g.sounds.play(1 << eventBoss)
	app.Advance(2 * step)
	if !app.Exists("text:Boss arrives") {
		t.Fatal("the boss arrival sound was not captioned")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + step)
	g.sounds.play(1 << eventBoss)
	app.Advance(2 * step)
	if app.Exists("text:Boss arrives") {
		t.Fatal("the boss arrival sound was captioned with captions off")
	}

	if err := g.assist.SetReduceFlashes(true); err != nil {
		t.Fatal(err)
	}
	app.Advance(2 * step)
	if !g.run.reduceFlashes {
		t.Fatal("Reduce Flashes did not reach the run")
	}
}

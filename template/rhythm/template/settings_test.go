package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressSettingsPad(app *nsgotest.App, b gamepad.Button) {
	app.ConnectGamepad(1, "Controller")
	app.SetGamepadButton(1, b, 1)
	app.Advance(2 * stepTime)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * stepTime)
}

func TestFirstLaunchPromptComesBeforeTheMenu(t *testing.T) {
	app, g := launchGame(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	app.Press("id:first-launch-continue")
	app.Advance(2 * stepTime)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Continue did not dismiss the first-launch prompt")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !g.settingsStore.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchGame(t)
	pressSettingsPad(app, gamepad.ButtonSouth)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("gamepad South did not dismiss the first-launch prompt")
	}
	if !g.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	app, _ = launchGame(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * stepTime)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("pressing Continue did not dismiss the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchGame(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * stepTime)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := g.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("More options opened tab %v, want Accessibility", got)
	}
}

func TestMenuOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, _ := startGame(t)

	key(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O on the menu did not open the settings menu")
	}
	key(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close the settings menu")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back on the menu did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") {
		t.Fatal("controller East did not close the settings menu")
	}

	app.Press("id:title-settings")
	app.Advance(2 * stepTime)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing Settings did not open the settings menu")
	}
	key(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	key(app, "enter")
	if g.screen.GetUntracked() != screenPlay {
		t.Fatal("Enter did not start the chart")
	}
	key(app, "escape")
	if !g.paused.GetUntracked() {
		t.Fatal("Escape did not pause the chart")
	}

	key(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O from pause did not open the settings menu")
	}
	key(app, "escape")
	if app.Exists("id:settings-menu") || !g.paused.GetUntracked() {
		t.Fatal("Escape did not return to the paused chart")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back from pause did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") || !g.paused.GetUntracked() {
		t.Fatal("controller East did not return to the paused chart")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * stepTime)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing pause Settings did not open the settings menu")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	key(app, "o")
	g.settingsMenu.SetTab(gameui.SettingsTabAudio)
	g.bumpSettings()
	app.Advance(2 * stepTime)
	pressSettingsPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressSettingsPad(app, gamepad.ButtonDPadLeft)
	}
	if got := g.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after D-pad Left, want 0.8", got)
	}
	pressSettingsPad(app, gamepad.ButtonEast)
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

func TestHitsAreCaptionedAndReduceFlashesApplies(t *testing.T) {
	app, g := startGame(t)
	g.captions.ShowSFX("Hit click", captionTime)
	app.Advance(2 * stepTime)
	if !app.Exists("text:Hit click") {
		t.Fatal("hit sound was not captioned")
	}
	if err := g.assist.SetReduceFlashes(true); err != nil {
		t.Fatal(err)
	}
	if !g.assist.ReduceFlashes() {
		t.Fatal("Reduce Flashes did not apply")
	}
}

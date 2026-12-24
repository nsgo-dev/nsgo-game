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
	app.Advance(2 * frame)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * frame)
}

func TestFirstLaunchPromptComesBeforeTheTitle(t *testing.T) {
	app, n := launchNovel(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Continue did not dismiss the first-launch prompt")
	}
	if !n.assist.CaptionsEnabled() || !n.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !n.settings.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, n := launchNovel(t)
	pressSettingsPad(app, gamepad.ButtonSouth)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("gamepad South did not dismiss the first-launch prompt")
	}
	if !n.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	app, _ = launchNovel(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("pressing Continue did not dismiss the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, n := launchNovel(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := n.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("More options opened tab %v, want Accessibility", got)
	}
}

func TestTitleOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, _ := startNovel(t)

	key(app, "o")()
	if !app.Exists("id:settings-menu") {
		t.Fatal("O on the title did not open the settings menu")
	}
	key(app, "escape")()
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close the settings menu")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back on the title did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") {
		t.Fatal("controller East did not close the settings menu")
	}

	app.Press("id:menu-settings")
	app.Advance(2 * frame)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing title Settings did not open the settings menu")
	}
	key(app, "escape")()
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, n := startNovel(t)
	app.Press("menu-new")
	app.Advance(2 * frame)
	key(app, "escape")()
	if n.panel.Get() != panelPause {
		t.Fatal("Escape did not open the pause menu")
	}

	key(app, "o")()
	if !app.Exists("id:settings-menu") {
		t.Fatal("O from pause did not open the settings menu")
	}
	key(app, "escape")()
	if app.Exists("id:settings-menu") || n.panel.Get() != panelPause {
		t.Fatal("Escape did not return to the pause menu")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back from pause did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") || n.panel.Get() != panelPause {
		t.Fatal("controller East did not return to the pause menu")
	}

	app.Press("id:menu-settings")
	app.Advance(2 * frame)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing pause Settings did not open the settings menu")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, n := startNovel(t)
	key(app, "o")()
	n.settingsMenu.SetTab(gameui.SettingsTabAudio)
	n.bumpSettings()
	app.Advance(2 * frame)
	pressSettingsPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressSettingsPad(app, gamepad.ButtonDPadLeft)
	}
	if got := n.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after D-pad Left, want 0.8", got)
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if err := n.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, n = launchNovel(t, nsgotest.Storage(kept))
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := n.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if !n.assist.CaptionsEnabled() || !n.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestSceneChangesAreCaptionedAndReduceMotionSkipsFade(t *testing.T) {
	app, n := startNovel(t)
	if err := n.assist.SetReduceMotion(true); err != nil {
		t.Fatal(err)
	}
	app.Press("menu-new")
	app.Advance(2 * frame)
	if !app.Exists("text:Scene change") {
		t.Fatal("scene change was not captioned")
	}
	if n.run.fade != 0 {
		t.Fatalf("fade = %v with Reduce Motion on, want 0", n.run.fade)
	}
}

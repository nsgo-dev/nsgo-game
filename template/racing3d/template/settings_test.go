package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressSettingsKey(app *nsgotest.App, key string) {
	app.KeyDown(key)
	app.Advance(2 * stepDur)
	app.KeyUp(key)
	app.Advance(2 * stepDur)
}

func pressSettingsPad(app *nsgotest.App, btn gamepad.Button) {
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.SetGamepadButton(1, btn, 1)
	app.Advance(2 * stepDur)
	app.SetGamepadButton(1, btn, 0)
	app.Advance(2 * stepDur)
}

func TestFirstLaunchPromptComesBeforeTheRace(t *testing.T) {
	app, g := launchGame(t, nsgotest.NoGPU())
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	steps := g.race.steps
	app.Advance(500 * time.Millisecond)
	if g.race.steps != steps {
		t.Fatal("the race advanced while the first-launch accessibility prompt was open")
	}
	pressSettingsKey(app, "enter")
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Enter did not close the first-launch prompt")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !g.settingsStore.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
	app.Advance(2 * stepDur)
	if g.race.steps <= steps {
		t.Fatal("the race did not start after closing the first-launch prompt")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launchGame(t, nsgotest.NoGPU())
	pressSettingsPad(app, gamepad.ButtonSouth)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("controller South did not close the first-launch prompt")
	}
	if !g.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	app, _ = launchGame(t, nsgotest.NoGPU())
	app.Press("id:first-launch-continue")
	app.Advance(2 * stepDur)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("pressing Continue did not close the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launchGame(t, nsgotest.NoGPU())
	app.Press("id:first-launch-more-options")
	app.Advance(2 * stepDur)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := g.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("settings tab = %v, want Accessibility", got)
	}
}

func TestHUDOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, _ := startGame(t, nsgotest.NoGPU())

	pressSettingsKey(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") {
		t.Fatal("controller East did not close settings")
	}

	app.Press("id:title-settings")
	app.Advance(2 * stepDur)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing Settings did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings opened by button")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t, nsgotest.NoGPU())
	pressSettingsKey(app, "escape")
	if !g.paused.GetUntracked() {
		t.Fatal("Escape did not pause the race")
	}

	pressSettingsKey(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O from pause did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") || !g.paused.GetUntracked() {
		t.Fatal("Escape did not return to the paused race")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back from pause did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") || !g.paused.GetUntracked() {
		t.Fatal("controller East did not return to the paused race")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * stepDur)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing pause Settings did not open the settings menu")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t, nsgotest.NoGPU())
	pressSettingsKey(app, "o")
	g.settingsMenu.SetTab(gameui.SettingsTabAudio)
	g.bumpSettings()
	app.Advance(2 * stepDur)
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
	app, g = launchGame(t, nsgotest.NoGPU(), nsgotest.Storage(kept))
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := g.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("reloaded master volume = %v, want 0.8", got)
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestRaceEventsAreCaptionedAndReduceMotionApplies(t *testing.T) {
	app, g := startGame(t, nsgotest.NoGPU())
	if got := g.cameraSmooth(); got != 0.12 {
		t.Fatalf("cameraSmooth = %v with ReduceMotion off, want 0.12", got)
	}
	if err := g.assist.SetReduceMotion(true); err != nil {
		t.Fatal(err)
	}
	if got := g.cameraSmooth(); got != 1 {
		t.Fatalf("cameraSmooth = %v with ReduceMotion on, want 1", got)
	}

	app.Advance(countdownSteps*stepDur + 2*stepDur)
	if !app.Exists("text:Race start horn") {
		t.Fatal("race start was not captioned")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + stepDur)
	app.KeyCodeDown("KeyR")
	app.Advance(2 * stepDur)
	app.KeyCodeUp("KeyR")
	app.Advance(2 * stepDur)
	if app.Exists("text:Track reset") {
		t.Fatal("track reset was captioned with captions off")
	}
}

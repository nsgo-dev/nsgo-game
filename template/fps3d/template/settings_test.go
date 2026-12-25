package main

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressSettingsKey(app *nsgotest.App, key string) {
	app.KeyDown(key)
	app.Advance(2 * step)
	app.KeyUp(key)
	app.Advance(2 * step)
}

func pressSettingsPad(app *nsgotest.App, btn gamepad.Button) {
	app.ConnectGamepad(1, "Standard Gamepad")
	app.SetGamepadButton(1, btn, 1)
	app.Advance(2 * step)
	app.SetGamepadButton(1, btn, 0)
	app.Advance(2 * step)
}

func TestFirstLaunchPromptComesBeforeTheMatch(t *testing.T) {
	app, s := launch(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	clock := s.match.clock
	app.Advance(500 * time.Millisecond)
	if s.match.clock != clock {
		t.Fatal("the match advanced while the first-launch accessibility prompt was open")
	}
	pressSettingsKey(app, "space")
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Space did not close the first-launch prompt")
	}
	if !s.assist.CaptionsEnabled() || !s.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !s.settingsStore.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
	app.Advance(2 * step)
	if !(s.match.clock > clock) {
		t.Fatal("the match did not start after closing the first-launch prompt")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, s := launch(t)
	pressSettingsPad(app, gamepad.ButtonSouth)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("controller South did not close the first-launch prompt")
	}
	if !s.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	app, _ = launch(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("pressing Continue did not close the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, s := launch(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * step)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := s.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("settings tab = %v, want Accessibility", got)
	}
}

func TestHUDOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, s := start(t, nsgotest.Environment(desktopEnv))
	click(app, core.Point{X: 480, Y: 270})
	if !s.actions.PointerLockRequested() {
		t.Fatal("arena press did not request pointer lock")
	}

	pressSettingsKey(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O did not open the settings menu")
	}
	if s.actions.PointerLockRequested() {
		t.Fatal("pointer stayed locked while Settings was open")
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
	app.Advance(2 * step)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing Settings did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings opened by button")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, s := start(t)
	app.KeyCode("KeyP")
	app.Advance(2 * step)
	if !s.paused {
		t.Fatal("P did not pause the match")
	}

	pressSettingsKey(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O from pause did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") || !s.paused {
		t.Fatal("Escape did not return to the paused match")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back from pause did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") || !s.paused {
		t.Fatal("controller East did not return to the paused match")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * step)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing pause Settings did not open the settings menu")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, s := start(t)
	pressSettingsKey(app, "o")
	s.settingsMenu.SetTab(gameui.SettingsTabAudio)
	s.bumpSettings()
	app.Advance(2 * step)
	pressSettingsPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressSettingsPad(app, gamepad.ButtonDPadLeft)
	}
	if got := s.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after D-pad Left, want 0.8", got)
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if err := s.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, s = launch(t, nsgotest.Storage(kept))
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := s.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("reloaded master volume = %v, want 0.8", got)
	}
	if !s.assist.CaptionsEnabled() || !s.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestFireIsCaptionedAndReduceFlashesApplies(t *testing.T) {
	app, s := start(t)
	if !s.showFlash() {
		t.Fatal("showFlash was false with ReduceFlashes off")
	}
	if err := s.assist.SetReduceFlashes(true); err != nil {
		t.Fatal(err)
	}
	if s.showFlash() {
		t.Fatal("showFlash stayed true while ReduceFlashes was enabled")
	}

	app.KeyCodeDown("KeyF")
	app.Advance(3 * step)
	app.KeyCodeUp("KeyF")
	app.Advance(2 * step)
	if !app.Exists("text:Weapon fired") {
		t.Fatal("firing was not captioned")
	}
	if err := s.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := s.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + step)
	app.KeyCodeDown("KeyF")
	app.Advance(3 * step)
	app.KeyCodeUp("KeyF")
	app.Advance(2 * step)
	if app.Exists("text:Weapon fired") {
		t.Fatal("firing was captioned with captions off")
	}
}

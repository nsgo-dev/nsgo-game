package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func pressSettingsKey(p *player, name string) {
	p.app.KeyDown(name)
	p.step()
	p.step()
	p.app.KeyUp(name)
	p.step()
	p.step()
}

func pressSettingsPad(p *player, b gamepad.Button) {
	p.app.ConnectGamepad(1, "Controller")
	p.app.SetGamepadButton(1, b, 1)
	p.step()
	p.step()
	p.app.SetGamepadButton(1, b, 0)
	p.step()
	p.step()
}

func TestFirstLaunchPromptComesBeforePlay(t *testing.T) {
	p := launchApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	if !p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	p.app.Press("id:first-launch-continue")
	p.step()
	p.step()
	if p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("Continue did not dismiss the first-launch prompt")
	}
	if !p.a.assist.CaptionsEnabled() || !p.a.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !p.a.settingsStore.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	p := launchApp(t, func(app *nsgotest.App, _ *app) controls { return &pad{app: app} }, nsgotest.Size(960, 540))
	pressSettingsPad(p, gamepad.ButtonSouth)
	if p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("gamepad South did not dismiss the first-launch prompt")
	}
	if !p.a.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	p = launchApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	p.app.Press("id:first-launch-continue")
	p.step()
	p.step()
	if p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("tapping Continue did not dismiss the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	p := launchApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	p.app.Press("id:first-launch-more-options")
	p.step()
	p.step()
	if p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := p.a.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("More options opened tab %v, want Accessibility", got)
	}
}

func TestHUDOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))

	pressSettingsKey(p, "o")
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("O did not open the settings menu")
	}
	pressSettingsKey(p, "escape")
	if p.app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close the settings menu")
	}

	pressSettingsPad(p, gamepad.ButtonBack)
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("controller Back did not open the settings menu")
	}
	pressSettingsPad(p, gamepad.ButtonEast)
	if p.app.Exists("id:settings-menu") {
		t.Fatal("controller East did not close the settings menu")
	}

	p.app.Press("id:title-settings")
	p.step()
	p.step()
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("tapping Settings did not open the settings menu")
	}
	pressSettingsKey(p, "escape")
	if p.app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings opened by touch")
	}
}

func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	pressSettingsKey(p, "p")
	if !p.a.paused.GetUntracked() {
		t.Fatal("P did not pause the farm")
	}

	pressSettingsKey(p, "o")
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("O from pause did not open the settings menu")
	}
	pressSettingsKey(p, "escape")
	if p.app.Exists("id:settings-menu") || !p.a.paused.GetUntracked() {
		t.Fatal("Escape did not return to the paused farm")
	}

	pressSettingsPad(p, gamepad.ButtonBack)
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("controller Back from pause did not open the settings menu")
	}
	pressSettingsPad(p, gamepad.ButtonEast)
	if p.app.Exists("id:settings-menu") || !p.a.paused.GetUntracked() {
		t.Fatal("controller East did not return to the paused farm")
	}

	p.app.Press("id:pause-settings")
	p.step()
	p.step()
	if !p.app.Exists("id:settings-menu") {
		t.Fatal("tapping pause Settings did not open the settings menu")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	pressSettingsKey(p, "o")
	p.a.settingsMenu.SetTab(gameui.SettingsTabAudio)
	p.a.bumpSettings()
	p.step()
	p.step()
	pressSettingsPad(p, gamepad.ButtonDPadDown)
	for range 4 {
		pressSettingsPad(p, gamepad.ButtonDPadLeft)
	}
	if got := p.a.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after D-pad Left, want 0.8", got)
	}
	pressSettingsPad(p, gamepad.ButtonEast)
	if err := p.a.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range p.app.Storage().Keys() {
		kept[k], _ = p.app.Storage().GetItem(k)
	}
	p = launchApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540), nsgotest.Storage(kept))
	if p.app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := p.a.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if !p.a.assist.CaptionsEnabled() || !p.a.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestEventsAreCaptioned(t *testing.T) {
	p := startApp(t, func(app *nsgotest.App, _ *app) controls { return &keyboard{app: app} }, nsgotest.Size(960, 540))
	p.app.Post(func() { p.g.say("Tilled the soil.") })
	p.app.Settle()
	p.step()
	p.step()
	if !p.app.Exists("text:Tilled the soil.") {
		t.Fatal("farm event was not captioned")
	}
}

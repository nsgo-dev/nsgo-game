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

const settingsTick = time.Second / 20

func launchCoop(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *roomClient) {
	t.Helper()
	var c *roomClient
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return roomScreenWithHook(cx, Launch{Server: defaultServer}, func(rc *roomClient) { c = rc })
	}, append([]nsgotest.Option{nsgotest.Size(960, 540)}, opts...)...)
	app.Advance(2 * settingsTick)
	if c == nil {
		t.Fatal("roomScreen did not start")
	}
	return app, c
}

func startCoop(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *roomClient) {
	t.Helper()
	app, c := launchCoop(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * settingsTick)
	}
	return app, c
}

func pressSettingsKey(app *nsgotest.App, name string) {
	app.KeyDown(name)
	app.Advance(2 * settingsTick)
	app.KeyUp(name)
	app.Advance(2 * settingsTick)
}

func pressSettingsPad(app *nsgotest.App, b gamepad.Button) {
	app.ConnectGamepad(1, "Controller")
	app.SetGamepadButton(1, b, 1)
	app.Advance(2 * settingsTick)
	app.SetGamepadButton(1, b, 0)
	app.Advance(2 * settingsTick)
}

func TestFirstLaunchPromptComesBeforeTheLobby(t *testing.T) {
	app, c := launchCoop(t)
	if !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch accessibility prompt did not show on a fresh launch")
	}
	app.Press("id:first-launch-continue")
	app.Advance(2 * settingsTick)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("Continue did not dismiss the first-launch prompt")
	}
	if !c.assist.CaptionsEnabled() || !c.assist.SFXCaptionsEnabled() {
		t.Fatal("captions were not on after the first-launch prompt")
	}
	if !c.settingsStore.Exists() {
		t.Fatal("dismissing the first-launch prompt did not write the settings")
	}
}

func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, c := launchCoop(t)
	pressSettingsPad(app, gamepad.ButtonSouth)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("gamepad South did not dismiss the first-launch prompt")
	}
	if !c.assist.CaptionsEnabled() {
		t.Fatal("captions were not on after dismissing with a controller")
	}

	app, _ = launchCoop(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * settingsTick)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("pressing Continue did not dismiss the first-launch prompt")
	}
}

func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, c := launchCoop(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * settingsTick)
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("More options left the first-launch prompt open")
	}
	if !app.Exists("id:settings-menu") {
		t.Fatal("More options did not open the settings menu")
	}
	if got := c.settingsMenu.Tab(); got != gameui.SettingsTabAccessibility {
		t.Fatalf("More options opened tab %v, want Accessibility", got)
	}
}

func TestLobbyOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, _ := startCoop(t)

	pressSettingsKey(app, "o")
	if !app.Exists("id:settings-menu") {
		t.Fatal("O on the lobby did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close the settings menu")
	}

	pressSettingsPad(app, gamepad.ButtonBack)
	if !app.Exists("id:settings-menu") {
		t.Fatal("controller Back on the lobby did not open the settings menu")
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if app.Exists("id:settings-menu") {
		t.Fatal("controller East did not close the settings menu")
	}

	app.Press("id:title-settings")
	app.Advance(2 * settingsTick)
	if !app.Exists("id:settings-menu") {
		t.Fatal("pressing Settings did not open the settings menu")
	}
	pressSettingsKey(app, "escape")
	if app.Exists("id:settings-menu") {
		t.Fatal("Escape did not close settings")
	}
}

func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, c := startCoop(t)
	pressSettingsKey(app, "o")
	c.settingsMenu.SetTab(gameui.SettingsTabAudio)
	c.bumpSettings()
	app.Advance(2 * settingsTick)
	pressSettingsPad(app, gamepad.ButtonDPadDown)
	for range 4 {
		pressSettingsPad(app, gamepad.ButtonDPadLeft)
	}
	if got := c.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after D-pad Left, want 0.8", got)
	}
	pressSettingsPad(app, gamepad.ButtonEast)
	if err := c.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}

	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	app, c = launchCoop(t, nsgotest.Storage(kept))
	if app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := c.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if !c.assist.CaptionsEnabled() || !c.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

func TestEventsAreCaptioned(t *testing.T) {
	app, c := startCoop(t)
	c.captions.ShowSFX("Goal chime", captionTime)
	app.Advance(2 * settingsTick)
	if !app.Exists("text:Goal chime") {
		t.Fatal("co-op event was not captioned")
	}
	if err := c.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := c.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	app.Advance(captionTime + settingsTick)
	c.captions.ShowSFX("Goal chime", captionTime)
	app.Advance(2 * settingsTick)
	if app.Exists("text:Goal chime") {
		t.Fatal("co-op event was captioned with captions off")
	}
}

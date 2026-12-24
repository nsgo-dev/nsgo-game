package main

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// settingsShown reports whether the settings menu is open and on screen.
func settingsShown(app *nsgotest.App, g *fightingGame) bool {
	return g.settingsOpen.GetUntracked() && app.Exists("id:settings-menu")
}

// relaunch starts the game again on the storage app's session kept, as a player reopening it would.
func relaunch(t *testing.T, app *nsgotest.App) (*nsgotest.App, *fightingGame) {
	t.Helper()
	kept := map[string]string{}
	for _, k := range app.Storage().Keys() {
		kept[k], _ = app.Storage().GetItem(k)
	}
	return launch(t, nsgotest.Storage(kept))
}

// startFight starts a fight against the CPU from the title screen, with a controller connected there for player 1, and waits out the round's announcement.
func startFight(t *testing.T) (*nsgotest.App, *fightingGame) {
	t.Helper()
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	tap(app, "enter")
	untilFight(t, app, g)
	return app, g
}

// TestFirstLaunchPromptComesBeforeTheTitle checks that a first launch opens on the accessibility prompt, not the title screen, that it waits for the player with captions off, that the Return that closes it starts no fight, and that closing it turns captions and sound captions on.
func TestFirstLaunchPromptComesBeforeTheTitle(t *testing.T) {
	app, g := launch(t)
	if !app.Exists("id:first-launch-accessibility") || app.Exists("id:title-menu") {
		t.Fatal("a first launch did not open on the accessibility prompt alone")
	}
	app.Advance(stepRate * frame)
	if g.scr != screenTitle || !app.Exists("id:first-launch-accessibility") {
		t.Fatal("the first-launch prompt did not wait for the player")
	}
	if g.assist.CaptionsEnabled() {
		t.Fatal("captions were on before the player chose")
	}

	tap(app, "enter")
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("Return did not close the first-launch prompt onto the title screen")
	}
	if g.scr != screenTitle {
		t.Fatal("the Return that closed the prompt also started a fight")
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("continuing past the first-launch prompt did not turn captions and sound captions on")
	}
}

// TestFirstLaunchPromptClosesByControllerAndTouch closes the prompt with a controller's Start, and with a tap on Continue.
func TestFirstLaunchPromptClosesByControllerAndTouch(t *testing.T) {
	app, g := launch(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	tapPad(app, 1, gamepad.ButtonStart)
	if app.Exists("id:first-launch-accessibility") || g.scr != screenTitle || !g.assist.CaptionsEnabled() {
		t.Fatal("Start did not close the first-launch prompt onto the title screen with captions on")
	}

	app, g = launch(t)
	app.Press("id:first-launch-continue")
	app.Advance(2 * frame)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") || !g.assist.CaptionsEnabled() {
		t.Fatal("tapping Continue did not close the first-launch prompt with captions on")
	}
}

// TestFirstLaunchMoreOptionsOpensAccessibility opens the settings menu's Accessibility tab from the prompt, with the controller's Back button and with a tap on More options; leaving it lands on the title screen.
func TestFirstLaunchMoreOptionsOpensAccessibility(t *testing.T) {
	app, g := launch(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	tapPad(app, 1, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatalf("Back on the first-launch prompt did not open the Accessibility tab: open %v, tab %v", g.settingsOpen.GetUntracked(), g.settingsMenu.Tab())
	}
	tapPad(app, 1, gamepad.ButtonEast)
	if settingsShown(app, g) || app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("closing the settings opened from More options did not return to the title screen")
	}

	app, g = launch(t)
	app.Press("id:first-launch-more-options")
	app.Advance(2 * frame)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAccessibility {
		t.Fatal("tapping More options did not open the Accessibility tab")
	}
}

// TestTitleOpensSettingsByKeyboardControllerAndTouch opens the settings from the title screen with O, the controller's Back button and the Settings button, and closes them with Escape and East, back on the title screen with no fight started.
func TestTitleOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startGame(t)
	tap(app, "o")
	if !settingsShown(app, g) {
		t.Fatal("O on the title screen did not open the settings")
	}
	tap(app, "escape")
	if settingsShown(app, g) || !app.Exists("id:title-menu") || g.scr != screenTitle {
		t.Fatal("Escape did not close the settings back onto the title screen")
	}

	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	tapPad(app, 1, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the title screen did not open the settings")
	}
	tapPad(app, 1, gamepad.ButtonEast)
	if settingsShown(app, g) || g.scr != screenTitle {
		t.Fatal("East did not close the settings back onto the title screen")
	}

	app.Press("id:title-settings")
	app.Advance(2 * frame)
	if !settingsShown(app, g) || len(app.Find("id:settings-canvas").Ops) == 0 {
		t.Fatal("the title screen's Settings button did not open and draw the settings")
	}
}

// TestPauseOpensSettingsByKeyboardControllerAndTouch opens the settings from the pause menu with O, player 1's controller's Back button and the Settings button; the fight stays paused under them and closing them returns to the pause menu.
func TestPauseOpensSettingsByKeyboardControllerAndTouch(t *testing.T) {
	app, g := startFight(t)
	tap(app, "escape")
	if g.scr != screenPaused {
		t.Fatalf("Escape in the fight: screen %v, want paused", g.scr)
	}
	tap(app, "o")
	if !settingsShown(app, g) {
		t.Fatal("O on the pause menu did not open the settings")
	}
	steps := g.m.steps
	app.Advance(stepRate * frame / 2)
	tap(app, "escape")
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.scr != screenPaused || g.m.steps != steps {
		t.Fatal("Escape did not close the settings back onto the paused fight")
	}

	tapPad(app, 1, gamepad.ButtonBack)
	if !settingsShown(app, g) {
		t.Fatal("Back on the pause menu did not open the settings")
	}
	tapPad(app, 1, gamepad.ButtonEast)
	if settingsShown(app, g) || !app.Exists("id:pause-menu") || g.scr != screenPaused {
		t.Fatal("East did not close the settings back onto the paused fight")
	}

	app.Press("id:pause-settings")
	app.Advance(2 * frame)
	if !settingsShown(app, g) {
		t.Fatal("the pause menu's Settings button did not open the settings")
	}
}

// TestSettingsSaveAndSurviveARelaunch turns the master volume down with a controller, which the menu saves as it changes, and relaunches the game on the storage the first session kept: the volume holds, captions stay on, and the first-launch prompt does not return.
func TestSettingsSaveAndSurviveARelaunch(t *testing.T) {
	app, g := startGame(t)
	app.ConnectGamepad(1, "Xbox Wireless Controller")
	app.Advance(2 * frame)
	tapPad(app, 1, gamepad.ButtonBack)
	if !settingsShown(app, g) || g.settingsMenu.Tab() != gameui.SettingsTabAudio {
		t.Fatalf("Back did not open the settings on the Audio tab: tab %v", g.settingsMenu.Tab())
	}
	tapPad(app, 1, gamepad.ButtonDPadDown) // Master volume
	for range 4 {
		tapPad(app, 1, gamepad.ButtonDPadLeft)
	}
	tapPad(app, 1, gamepad.ButtonEast)
	if err := g.settingsMenu.Err(); err != nil {
		t.Fatalf("saving the settings: %v", err)
	}
	if got := g.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("master volume = %v after four steps down, want 0.8", got)
	}

	app, g = relaunch(t, app)
	if app.Exists("id:first-launch-accessibility") || !app.Exists("id:title-menu") {
		t.Fatal("the first-launch prompt came back after a relaunch")
	}
	if got := g.settingsMenu.Settings().Audio.Master; !(math.Abs(got-0.8) <= 1e-3) {
		t.Fatalf("the relaunched settings hold master %v, want 0.8", got)
	}
	if got := g.mixer.Master(); !(math.Abs(float64(got)-0.8) <= 1e-3) {
		t.Fatalf("the relaunched mixer plays at master %v, want 0.8", got)
	}
	if !g.assist.CaptionsEnabled() || !g.assist.SFXCaptionsEnabled() {
		t.Fatal("captions did not stay on after a relaunch")
	}
}

// TestSavedBindingsApplyToBothPlayers saves the settings action on U and player 2's light attack on L, relaunches, and checks that U opens the settings in place of O and that both players' actions hear the new keys.
func TestSavedBindingsApplyToBothPlayers(t *testing.T) {
	app, g := startGame(t)
	s := g.settingsMenu.Settings()
	s.Bindings[actionSettings] = []string{"key:u", "gamepad:back"}
	s.Bindings["p2_light"] = []string{"key:l", "gamepad:west", "gamepad:south"}
	if err := g.settingsStore.Save(s); err != nil {
		t.Fatal(err)
	}

	app, g = relaunch(t, app)
	tap(app, "o")
	if settingsShown(app, g) {
		t.Fatal("O still opened the settings after they were rebound to U")
	}
	tap(app, "u")
	if !settingsShown(app, g) {
		t.Fatal("U did not open the settings after they were rebound to it")
	}
	for i := range 2 {
		got := g.controls.players.Player(i).Actions().Bindings("p2_light")
		if len(got) == 0 || gameui.FormatBindingToken(got[0]) != "key:l" {
			t.Fatalf("player %d's p2_light is bound to %v, want L first", i+1, got)
		}
	}
}

// TestSoundsAreCaptioned checks that the round's bell is captioned as a fight starts while captions are on, and not once they are off.
func TestSoundsAreCaptioned(t *testing.T) {
	app, g := startGame(t)
	tap(app, "enter")
	if !app.Exists("text:Round bell") {
		t.Fatal("the round's bell was not captioned")
	}

	tap(app, "escape")
	app.Press("id:quit-btn")
	app.Advance(2 * frame)
	if g.scr != screenTitle {
		t.Fatalf("pausing and quitting: screen %v, want the title screen", g.scr)
	}
	if app.Exists("text:Round bell") {
		t.Fatal("quitting the fight left its caption on the title screen")
	}
	if err := g.assist.SetCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := g.assist.SetSFXCaptionsEnabled(false); err != nil {
		t.Fatal(err)
	}
	tap(app, "enter")
	if app.Exists("text:Round bell") {
		t.Fatal("the round's bell was captioned with captions off")
	}
}

// TestCaptionsRunOutOnTheResultScreen checks that the knockout's caption, shown as the match ends, runs out on the result screen instead of staying there.
func TestCaptionsRunOutOnTheResultScreen(t *testing.T) {
	app, g := startFight(t)
	g.handle([]event{{kind: evKO, player: 0}, {kind: evMatchOver, player: 0}})
	app.Advance(2 * frame)
	if !app.Exists("id:result-menu") || !app.Exists("text:Knockout crash") {
		t.Fatal("the match did not end with the knockout's caption on screen")
	}
	app.Advance(captionTime + 2*frame)
	if app.Exists("text:Knockout crash") {
		t.Fatal("the knockout's caption stayed on the result screen")
	}
}

// TestCaptionsWaitWhileTheFightIsPaused checks that a caption shown in the fight stays on screen while the fight is paused, however long, and runs out once it resumes.
func TestCaptionsWaitWhileTheFightIsPaused(t *testing.T) {
	app, g := startFight(t)
	g.showCaption(evRound)
	tap(app, "escape")
	if g.scr != screenPaused || !app.Exists("text:Round bell") {
		t.Fatalf("pausing with the round bell's caption up: screen %v, caption shown %v", g.scr, app.Exists("text:Round bell"))
	}
	app.Advance(2 * captionTime)
	if !app.Exists("text:Round bell") {
		t.Fatal("the round bell's caption ran out while the fight was paused")
	}
	tap(app, "escape")
	app.Advance(captionTime + 2*frame)
	if g.scr != screenFight || app.Exists("text:Round bell") {
		t.Fatalf("resuming: screen %v, the round bell's caption still shown %v", g.scr, app.Exists("text:Round bell"))
	}
}

package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
)

func TestCreditsAndAboutScreens(t *testing.T) {
	app, g := startGame(t)

	app.Press("open-about")
	app.Find("about-overlay")
	app.Find("about-title")
	app.Find("about-version")
	app.Find("about-build")
	app.Find("about-platform")

	app.Press("about-copy")
	app.Find("text:Copied")

	app.Press("about-credits")
	app.Find("credits-overlay")
	app.Find("credits-title")
	app.Find("credits-no-notices")

	app.Press("credits-back")
	app.Find("about-overlay")
	app.Press("about-back")
	if app.Query("about-overlay") != nil {
		t.Fatal("expected about overlay to close")
	}

	// Verify the Settings menu also exposes the About tab.
	g.openSettingsTab(gameui.SettingsTabAbout)
	if g.settingsMenu.Tab() != gameui.SettingsTabAbout {
		t.Fatalf("settings tab = %v, want SettingsTabAbout", g.settingsMenu.Tab())
	}
}

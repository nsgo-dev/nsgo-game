package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestCreditsAndAboutScreens(t *testing.T) {
	app := nsgotest.Start(t, Root)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}

	app.Press("pause-button")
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
}

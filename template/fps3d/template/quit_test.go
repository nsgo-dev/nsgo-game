package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestQuitPausesAnUnfinishedMatch(t *testing.T) {
	app, game := start(t, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.RequestQuit(false)
	app.Find("id:quit-confirmation-cancel")
	timer := game.match.timer
	app.Advance(time.Second)
	if game.match.timer != timer || app.Exists("id:quit-confirmation-save") {
		t.Fatal("the match advanced or offered a save while asking to quit")
	}
	app.Key("Escape")
	app.WaitForGone("id:quit-confirmation", time.Second)
	app.Advance(250 * time.Millisecond)
	if !(game.match.timer < timer) || app.Quits != 0 {
		t.Fatal("cancel did not resume the match")
	}
	app.RequestQuit(false)
	app.Press("id:quit-confirmation-quit")
	if app.Quits != 1 {
		t.Fatal("the player approved quitting but the request did not proceed")
	}
}

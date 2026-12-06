package main

import (
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestScreenshots takes a starting garden and one mid-play after merging, tapping generators and stashing an item, for store pages and reviews. It runs only on a target that has pixels, such as go tool nsgo test -target web -run '^TestScreenshots$' ., which saves the shots under .nsgo/test/screenshots/<target>.
func TestScreenshots(t *testing.T) {
	if nsgotest.Target() == "" {
		t.Skip("headless runs have no pixels; run under nsgo test -target")
	}
	app, g := startGame(t)
	app.Screenshot("merge2d-start")

	touchDrag(app, g, seedA, seedB)
	touchTap(app, g, basket)
	touchTap(app, g, mill)
	touchTap(app, g, seedB)
	app.Press("id:hold")
	app.Advance(stepTime)
	app.Screenshot("merge2d-playing")
}

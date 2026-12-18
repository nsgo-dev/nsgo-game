package editor_test

import (
	"image/color"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // link the test host so -target macos runs windowed and Screenshot captures pixels
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestPlayBarMovieScreenshots captures before/after screenshots of the Play bar
// Movie action (idle button and active recording state) for #1438.
func TestPlayBarMovieScreenshots(t *testing.T) {
	dir := debugShotFixture(t)
	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()
	ed.PlayMovieDir = t.TempDir()
	ed.PlayMovieFPS = 30
	// Two frames, then the capture blocks until Stop cancels it, so the recording state stays on screen while headless Settle quiesces.
	ed.PlayMovieCapture = gatedMovieCapture(2, 64, 36, color.RGBA{R: 28, G: 44, B: 68, A: 255})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Settle()

	app.Post(func() {
		if err := ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
		}
	})
	app.Settle()
	app.Screenshot("movie-1438/play-bar-idle")

	app.Press("id:play-movie-btn")
	waitForCondition(t, 5*time.Second, "movie recording frames visible", func() bool {
		app.Settle()
		return ed.PlayMovieRecording() && ed.PlayMovieFrames() >= 2
	})
	app.Settle()
	app.Screenshot("movie-1438/play-bar-recording")

	app.Press("id:play-movie-btn")
	waitForCondition(t, 5*time.Second, "movie recording stopped", func() bool {
		app.Settle()
		return !ed.PlayMovieRecording()
	})
	app.Post(func() {
		_ = ed.Stop()
	})
	app.Settle()
}

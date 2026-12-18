package main

import (
	"bytes"
	_ "embed"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

//go:embed nsgo.yaml
var nsgoYAML []byte

// TestProjectFileIsValidAndCanonical checks that game.yaml is in the form project.Encode writes and that nsgo.yaml agrees with it.
func TestProjectFileIsValidAndCanonical(t *testing.T) {
	fsys := fstest.MapFS{
		project.FileName:     {Data: gameYAML},
		project.NSGoFileName: {Data: nsgoYAML},
	}
	if _, err := project.Check(fsys); err != nil {
		t.Fatal(err)
	}
	canonical, err := project.Encode(gameProject)
	if err != nil || !bytes.Equal(canonical, gameYAML) {
		t.Fatalf("game.yaml is not canonical (%v):\n%s", err, canonical)
	}
}

// TestTouchLayoutIsCanonical checks that controls.touch.yaml is in the form input.EncodeTouchLayout writes.
func TestTouchLayoutIsCanonical(t *testing.T) {
	canonical, err := input.EncodeTouchLayout(touchLayout)
	if err != nil || !bytes.Equal(canonical, touchLayoutYAML) {
		t.Fatalf("controls.touch.yaml is not canonical (%v); write it as input.EncodeTouchLayout does:\n%s", err, canonical)
	}
}

func TestRootTitlesTheWindowFromTheProject(t *testing.T) {
	app := nsgotest.Start(t, Root, nsgotest.Size(320, 180), nsgotest.ManualFrames())
	if app.Title != gameProject.Title() {
		t.Fatalf("window title = %q, want %q", app.Title, gameProject.Title())
	}
	app.Find("hud-clock")
}

func TestParseWindowSize(t *testing.T) {
	for _, c := range []struct {
		in   string
		w, h int
		ok   bool
	}{
		{"1920x1080", 1920, 1080, true},
		{" 1280X720 ", 1280, 720, true},
		{"", 0, 0, false},
		{"1920", 0, 0, false},
		{"100x100", 0, 0, false},
		{"axb", 0, 0, false},
	} {
		w, h, ok := parseWindowSize(c.in)
		if w != c.w || h != c.h || ok != c.ok {
			t.Errorf("parseWindowSize(%q) = %d, %d, %v; want %d, %d, %v", c.in, w, h, ok, c.w, c.h, c.ok)
		}
	}
}

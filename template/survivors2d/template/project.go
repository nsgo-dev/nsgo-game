package main

import (
	_ "embed"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// gameYAML is the game's project file, which holds its settings: its name, id and version, its window and virtual resolution, its input map, its audio buses and its export presets. nsgo.yaml repeats some of them; after editing game.yaml, run go run github.com/nsgo-dev/nsgo-game/cmd/game project sync to update it.
//
//go:embed game.yaml
var gameYAML []byte

// Project is the game's parsed project file.
var Project = project.MustParse(gameYAML)

// viewport maps the window onto the arena. game.yaml's display sets a 360 by 360 square in expand mode, so a phone held upright sees more of the arena above and below the hero and one held sideways sees more to either side.
var viewport, _ = Project.Viewport()

// touchLayoutYAML is the game's on-screen touch control: one floating stick that follows the thumb wherever it lands on the screen.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// TouchLayout is the parsed controls.touch.yaml.
var TouchLayout = mustParseTouchLayout(touchLayoutYAML)

func mustParseTouchLayout(data []byte) input.TouchLayout {
	l, err := input.ParseTouchLayout(data)
	if err != nil {
		panic(fmt.Sprintf("survivors2d: controls.touch.yaml: %v", err))
	}
	return l
}

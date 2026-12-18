package main

import (
	_ "embed"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// gameYAML is the game's project file, which holds its settings: its name, id and version, its window and virtual resolution, its input map and its export presets, with audio buses and autoloads to add as the game grows. nsgo.yaml repeats some of them; after editing game.yaml, run go run github.com/nsgo-dev/nsgo-game/cmd/game project sync to update it.
//
//go:embed game.yaml
var gameYAML []byte

// Project is the game's parsed project file.
var Project = project.MustParse(gameYAML)

// touchLayoutYAML is player 1's on-screen controls on the left half of the screen: a floating stick and the light and heavy buttons. In local versus, player 2 plays a mirrored copy on the right half.
//
//go:embed controls.touch.yaml
var touchLayoutYAML []byte

// touchLayout is the parsed touch layout.
var touchLayout = mustParseTouchLayout(touchLayoutYAML)

func mustParseTouchLayout(data []byte) input.TouchLayout {
	l, err := input.ParseTouchLayout(data)
	if err != nil {
		panic(fmt.Sprintf("versus2d: controls.touch.yaml: %v", err))
	}
	return l
}

package main

import "github.com/nsgo-dev/nsgo-game/pkg/input"

// Action and axis names, as game.yaml's input map declares them. controls.touch.yaml's floating stick drives the same two axes.
const (
	actionLeft    = "left"
	actionRight   = "right"
	actionUp      = "up"
	actionDown    = "down"
	actionPause   = "pause"
	actionConfirm = "confirm"
	// actionSettings opens the settings from the title and pause screens.
	actionSettings = "settings"
	axisMoveX      = "moveX"
	axisMoveY      = "moveY"
)

// choiceActions pick a level-up's first, second and third upgrade directly, from the number keys.
var choiceActions = [offerSize]string{"choice1", "choice2", "choice3"}

// sample reads one step's controls from the actions: the moveX and moveY axes add the arrow keys and WASD, the D-pad, the left stick and the touch stick, each up-positive.
func sample(a *input.Actions) controls {
	return controls{MoveX: float32(a.Axis(axisMoveX)), MoveY: float32(a.Axis(axisMoveY))}
}

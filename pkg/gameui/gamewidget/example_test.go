package gamewidget_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo/core"
)

// A program without a window, such as a command-line tool that checks or previews screens, parses a screen file, builds it and lays it out with gamewidget alone.
func ExampleBuildScreen() {
	doc, err := gamewidget.ParseScreen([]byte("version: 1\ndesignWidth: 200\ndesignHeight: 40\nnodes:\n  - id: title\n    type: label\n    textKey: Paused\n    width: 120\n    height: 20\n"))
	if err != nil {
		fmt.Println(err)
		return
	}
	built, err := gamewidget.BuildScreen(doc, gamewidget.ScreenBuildOptions{})
	if err != nil {
		fmt.Println(err)
		return
	}
	built.Layout(core.Bounds{Size: core.Size{Width: 200, Height: 40}})
	label := built.Widget("title").(*gamewidget.Label)
	fmt.Println(label.Text, label.Bounds().Size)
	// Output:
	// Paused {120 20}
}

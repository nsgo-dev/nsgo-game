package scriptplugin_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/scriptplugin"
)

func ExampleCapabilities() {
	for _, capability := range scriptplugin.Capabilities() {
		fmt.Println(capability.Name)
	}
	// Output:
	// editor.panel
	// editor.command
	// editor.contextAction
	// scene.read
	// scene.edit
}

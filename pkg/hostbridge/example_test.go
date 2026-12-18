package hostbridge_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/hostbridge"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
)

// Attach connects the game loop and mixer to an embedding page's pause and mute events. WatchGroup reports the first asset group's loading, and the bridge reports gameplay changes back. The example is compiled but not run: it needs a running NSGo app scope with a loop and a mixer.
func ExampleAttach() {
	var (
		cx    *core.Scope
		loop  *gameloop.Loop
		mixer *sound.Mixer
		first *assets.Group
	)
	bridge := hostbridge.Attach(cx, loop, mixer)
	bridge.WatchGroup(first)
	bridge.GameplayStarted()
	bridge.GameplayStopped()
	fmt.Println(bridge != nil)
}

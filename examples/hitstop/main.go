// Command hitstop demonstrates gameloop.Loop process modes (PausedUpdate and RealUpdate), entities.Scheduler modes and SetEnabled, and dual-clock flow.Timers with a hit-stop freeze and an animated pause overlay drawn over the live scene.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	nsgo.Run(
		Root,
		nsgo.WindowSize(VirtualWidth, VirtualHeight),
		nsgo.Appearance(core.AppearanceDark),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: VirtualWidth / 2, MinHeight: VirtualHeight / 2}),
	)
}

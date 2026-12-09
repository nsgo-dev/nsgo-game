// Command showcase3d is a small 3D town square at golden hour built from CC0 Kenney art with the NSGo game layer: skinned glTF characters (anim3d), a scene file of glTF models (scenemodel), a time-of-day physical sky, cascaded sun shadows, distance fog, bloom, lantern point lights and GPU-simulated particles (particles), with a deterministic attract mode for recording.
package main

import (
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
)

func main() {
	width, height := gameProject.WindowSize()
	if w, h, ok := recordWindowSize(); ok {
		width, height = core.Points(w), core.Points(h)
	}
	nsgo.Run(Root,
		nsgo.WindowSize(width, height),
		nsgo.WindowConstraints(gameProject.WindowConstraints()),
		nsgo.Appearance(gameProject.Appearance()),
	)
}

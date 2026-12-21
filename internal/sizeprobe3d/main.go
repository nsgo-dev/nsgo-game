// Command sizeprobe3d is a minimal entry point referencing the 3D engine packages (render3d, scenemodel, gltf, physics3d) so the WebAssembly size budget checks can build it and measure their combined footprint.
package main

import (
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func main() {
	doc, _ := gltf.Load(nil, nil)
	_ = doc

	grid, _ := render3d.NewClusterGrid(render3d.DefaultClusterConfig())
	if grid != nil {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
		grid.AssignLights(cam.ViewMatrix(), cam.ProjMatrix(), 0.1, 100, nil)
	}
	_ = render3d.NewMaterialPipeline

	built, _ := scenemodel.Build(nil, nil, nil)
	_ = built
	_ = scenemodel.NewRenderer
	_ = (*scenemodel.Renderer).PrepareScene

	world := physics3d.NewWorld()
	body := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{Y: 2},
		1,
	)
	world.AddBody(body)
	world.Step(time.Second / 60)
}

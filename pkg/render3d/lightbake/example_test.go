package lightbake_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
)

func ExampleBake() {
	floor := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: 0, Z: 1},
			{X: 1, Y: 0, Z: 1},
			{X: 1, Y: 0, Z: -1},
			{X: -1, Y: 0, Z: -1},
		},
		Normals: []math3d.Vec3{
			{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	scene := &lightbake.Scene{
		Meshes: []lightbake.StaticMesh{{
			Object:   "floor",
			Mesh:     floor,
			World:    math3d.Mat4Identity(),
			Material: lightbake.Material{BaseColor: math3d.Vec3{X: 0.8, Y: 0.8, Z: 0.8}, Roughness: 1},
		}},
		Lights: []lightbake.StaticLight{{
			Kind:      lightbake.LightDirectional,
			Direction: math3d.Vec3{X: 0, Y: -1, Z: 0},
			Color:     math3d.Vec3One(),
			Intensity: 3,
		}},
	}

	opts := lightbake.DefaultOptions()
	opts.Resolution = 32
	opts.Samples = 8
	opts.Bounces = 1
	opts.Denoise = lightbake.DenoiseNone

	res, err := lightbake.Bake(scene, opts)
	if err != nil {
		panic(err)
	}
	fmt.Printf("atlases=%d objects=%d\n", len(res.Atlases), len(res.Objects))
	// Output:
	// atlases=1 objects=1
}

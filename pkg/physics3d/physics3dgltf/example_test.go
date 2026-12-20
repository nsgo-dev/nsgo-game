package physics3dgltf_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3dgltf"
)

func Example() {
	// A level whose floor slab is a collision-only box node, as gltf.Load returns it for a Blender export.
	doc := &gltf.Document{
		Meshes: []gltf.Mesh{{Primitives: []gltf.Primitive{{
			Mode:      gltf.ModeTriangles,
			Positions: []math3d.Vec3{{X: -5, Y: -0.5, Z: -5}, {X: 5, Y: 0.5, Z: 5}},
		}}}},
		Nodes: []gltf.Node{{Name: "Floor-boxcolonly", Mesh: 0, WorldMatrix: math3d.Mat4Identity()}},
	}

	world := physics3d.NewWorld()
	cols, err := physics3dgltf.AddColliders(world, doc, physics3dgltf.ColliderOptions{})
	if err != nil {
		fmt.Println(err)
		return
	}
	hit, ok := world.RaycastFirst(physics3d.Vec3{Y: 5}, physics3d.Vec3{Y: -5})
	fmt.Printf("bodies=%d tag=%s hit=%v y=%.1f\n", len(cols.Bodies), cols.Bodies[0].Tag, ok, hit.Point.Y)
	// Output: bodies=1 tag=Floor hit=true y=0.5
}

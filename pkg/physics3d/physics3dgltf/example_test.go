package physics3dgltf_test

import (
	"fmt"
	"time"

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

// AddPhysics builds the bodies a model's KHR_physics_rigid_bodies extension declares: here a 2 kg ball (a motion with a KHR_implicit_shapes sphere) above a static ground plane.
func ExampleAddPhysics() {
	doc, err := gltf.Load([]byte(`{
		"asset": {"version": "2.0"},
		"extensions": {"KHR_implicit_shapes": {"shapes": [{"type": "sphere", "sphere": {"radius": 0.5}}, {"type": "plane"}]}},
		"scenes": [{"nodes": [0, 1]}],
		"nodes": [
			{"name": "Ball", "translation": [0, 3, 0], "extensions": {"KHR_physics_rigid_bodies": {
				"motion": {"mass": 2}, "collider": {"geometry": {"shape": 0}}}}},
			{"name": "Ground", "extensions": {"KHR_physics_rigid_bodies": {"collider": {"geometry": {"shape": 1}}}}}
		]
	}`), nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	w := physics3d.NewWorld()
	p, err := physics3dgltf.AddPhysics(w, doc, physics3dgltf.PhysicsOptions{})
	if err != nil {
		fmt.Println(err)
		return
	}
	for range 180 {
		w.Step(time.Second / 60)
	}
	ball := p.Body(0)
	fmt.Printf("%s: mass=%.0f resting at y=%.1f\n", ball.Tag, ball.Mass, ball.Pos.Y)
	// Output:
	// Ball: mass=2 resting at y=0.5
}

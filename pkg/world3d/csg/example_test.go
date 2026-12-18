package csg_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d/csg"
)

func ExampleBox() {
	outer, err := csg.Box(math3d.Vec3{X: 4, Y: 4, Z: 4})
	if err != nil {
		panic(err)
	}
	cut, err := csg.Box(math3d.Vec3{X: 2, Y: 2, Z: 6})
	if err != nil {
		panic(err)
	}
	result, err := outer.Subtract(cut.WithMaterial(1))
	if err != nil {
		panic(err)
	}
	mesh := result.ToMesh()
	fmt.Printf("volume=%.0f materials=%d\n", mesh.Volume(), len(mesh.SubMeshes()))
	// Output:
	// volume=48 materials=2
}

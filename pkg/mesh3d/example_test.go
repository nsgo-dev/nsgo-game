package mesh3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mesh3d"
)

func ExampleMesh_GenerateNormals() {
	quad := mesh3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {X: 1, Z: -1}, {Z: -1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	if err := quad.GenerateNormals(true, 0); err != nil {
		panic(err)
	}
	fmt.Println(len(quad.Positions), quad.Normals[0])
	fmt.Println(quad.Uses32BitIndices(), quad.IndexDataSize())
	// Output:
	// 4 {0 1 0}
	// false 12
}

func ExampleIcosahedronMesh() {
	m, err := mesh3d.IcosahedronMesh(1, 1)
	if err != nil {
		panic(err)
	}
	fmt.Println(len(m.Indices)/3, m.Validate() == nil)
	// Output:
	// 80 true
}

func ExampleMarchingCubes() {
	bounds := math3d.AABB{
		Min: math3d.Vec3{X: -1.5, Y: -1.5, Z: -1.5},
		Max: math3d.Vec3{X: 1.5, Y: 1.5, Z: 1.5},
	}
	var field mesh3d.MetaballField
	field.AddBall(math3d.Vec3{X: -0.35}, 0.4, 1)
	field.AddBall(math3d.Vec3{X: 0.35}, 0.4, 1)
	vals, err := field.Evaluate(16, 16, 16, bounds, nil)
	if err != nil {
		panic(err)
	}
	var mc mesh3d.MarchingCubes
	m, err := mc.Extract(16, 16, 16, vals, bounds, mesh3d.MarchingCubesOptions{
		IsoLevel:      1,
		InsideGreater: true,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(m.Validate() == nil, m.Indexed(), len(m.Indices) > 0)
	// Output:
	// true true true
}

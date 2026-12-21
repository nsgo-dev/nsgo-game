package csg_test

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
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

func ExamplePolygonFromShape() {
	washer := math2d.NewShape2D().
		Arc(0, 0, 2, 0, float32(2*math.Pi), false).
		AddHole(math2d.NewPath2D().Arc(0, 0, 1, 0, float32(2*math.Pi), true))
	poly := csg.PolygonFromShape(washer, 24)
	poly.Mode = csg.PolygonDepth
	poly.Depth = 1
	solid, err := poly.Build()
	if err != nil {
		panic(err)
	}
	fmt.Printf("volume=%.1f\n", solid.ToMesh().Volume())
	// Output:
	// volume=9.3
}

func ExampleLoadSVGBytes() {
	const icon = `<svg xmlns="http://www.w3.org/2000/svg">
		<path fill="#ff6600" fill-rule="evenodd" d="M 0 0 H 4 V 4 H 0 Z M 1 1 H 3 V 3 H 1 Z"/>
	</svg>`
	shapes, err := csg.LoadSVGBytes([]byte(icon), csg.SVGOptions{})
	if err != nil {
		panic(err)
	}
	solid, err := shapes[0].Extrude(1)
	if err != nil {
		panic(err)
	}
	fmt.Printf("contours=%d holes=%d volume=%.0f\n", len(shapes[0].Contours), len(shapes[0].Contours[0].Holes), solid.ToMesh().Volume())
	// Output:
	// contours=1 holes=1 volume=12
}

package fluid3d_test

import (
	"fmt"

	"github.com/nsgo-dev/game/pkg/fluid3d"
)

func ExampleNewDomain() {
	dom, err := fluid3d.NewDomain(fluid3d.Config{
		NX:           12,
		NY:           16,
		NZ:           12,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         7,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.0,
		Vorticity:    0.3,
		Dissipation:  0.2,
		Cooling:      1.5,
	})
	if err != nil {
		panic(err)
	}
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.4, 0},
		[3]float32{0.3, 0.15, 0.3},
		2.0,
		1.0,
		[3]float32{0, 0.5, 0},
	)
	for range 12 {
		dom.Step(src)
	}
	nx, ny, nz := dom.Dims()
	fmt.Printf("grid=%dx%dx%d steps=%d hasSmoke=%v\n", nx, ny, nz, dom.StepCount(), dom.TotalDensity() > 0)
	// Output:
	// grid=12x16x12 steps=12 hasSmoke=true
}

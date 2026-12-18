package fluid3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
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

func ExampleNewLiquidDomain() {
	dom, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution: 16,
		Size:       [3]float32{1, 1, 0.5},
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
		Obstacles:  []fluid3d.Obstacle{fluid3d.ObstacleSphere{Center: [3]float32{0.2, -0.35, 0}, Radius: 0.1}},
	})
	if err != nil {
		panic(err)
	}
	n, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.35, -0.25, 0},
		HalfExtents: [3]float32{0.15, 0.25, 0.25},
	})
	if err != nil {
		panic(err)
	}
	for range 12 {
		dom.Step()
	}
	sdf := dom.SurfaceSDF(nil, 0)
	fmt.Printf("particles=%d kept=%v liquid=%v\n", n, dom.ParticleCount() == n, dom.SurfaceVolume(sdf) > 0)
	// Output:
	// particles=2480 kept=true liquid=true
}

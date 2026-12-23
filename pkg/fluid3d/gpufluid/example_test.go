package gpufluid_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d/gpufluid"
)

// A nil device, like one without compute shaders or 3D textures, runs the CPU fluid3d solver, so the same code steps smoke on every target; Step takes a nil encoder on that path.
func ExampleNewGPUDomain() {
	dom, err := gpufluid.NewGPUDomain(nil, nil, fluid3d.Config{
		NX:           12,
		NY:           16,
		NZ:           12,
		Size:         [3]float32{2, 3, 2},
		StepRate:     24,
		Seed:         7,
		Boundary:     fluid3d.BoundaryOpen,
		Buoyancy:     1.0,
		HeatBuoyancy: 2.0,
	}, gpufluid.GPUDomainOptions{Label: "campfire smoke"})
	if err != nil {
		panic(err)
	}
	defer dom.Close()
	src := fluid3d.SourceFromLocalBounds(
		fluid3d.SourceSphere,
		[3]float32{0, -0.4, 0},
		[3]float32{0.3, 0.15, 0.3},
		2.0,
		1.0,
		[3]float32{0, 0.5, 0},
	)
	for range 12 {
		if err := dom.Step(nil, src); err != nil {
			panic(err)
		}
	}
	fmt.Printf("gpu=%v steps=%d hasSmoke=%v\n", dom.UsesGPU(), dom.StepCount(), dom.CPUDomain().TotalDensity() > 0)
	// Output:
	// gpu=false steps=12 hasSmoke=true
}

// GPULiquidDomain seeds particles with Fill and steps them; without a compute-capable device it runs fluid3d.LiquidDomain.
func ExampleNewGPULiquidDomain() {
	dom, err := gpufluid.NewGPULiquidDomain(nil, nil, fluid3d.LiquidConfig{
		Resolution: 16,
		Size:       [3]float32{1, 1, 0.5},
		Gravity:    [3]float32{0, -9.81, 0},
		PICBlend:   0.05,
	}, gpufluid.GPULiquidOptions{Label: "water tank"})
	if err != nil {
		panic(err)
	}
	defer dom.Close()
	n, err := dom.Fill(fluid3d.LiquidSource{
		Shape:       fluid3d.SourceBox,
		Center:      [3]float32{-0.35, -0.25, 0},
		HalfExtents: [3]float32{0.15, 0.25, 0.25},
	})
	if err != nil {
		panic(err)
	}
	for range 12 {
		if err := dom.Step(nil); err != nil {
			panic(err)
		}
	}
	fmt.Printf("gpu=%v steps=%d kept=%v\n", dom.UsesGPU(), dom.StepCount(), n > 0 && dom.ParticleCount() == n)
	// Output:
	// gpu=false steps=12 kept=true
}

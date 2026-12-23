package gpuxpbd_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/gpuxpbd"
)

// A flat sheet pinned at two corners droops under gravity onto a floor plane. With a nil device, like one without compute shaders, the simulation runs on the CPU and Step takes a nil encoder; CPUVertices holds the packed vertices a renderer would read from VertexBuffer on the GPU path.
func ExampleNewGPUSoftSim() {
	sw := physics3d.NewSoftWorld()
	sw.Substeps = 4
	sw.Iterations = 4
	grid := sw.AddCloth(physics3d.ClothConfig{
		Origin:            physics3d.Vec3{X: -1, Y: 2, Z: -1},
		Width:             2,
		Height:            2,
		Cols:              4,
		Rows:              4,
		StretchCompliance: 1e-5,
		PinTopLeft:        true,
		PinTopRight:       true,
	})
	sim, err := gpuxpbd.NewGPUSoftSim(nil, nil, sw, gpuxpbd.Options{
		Label:          "sheet",
		Triangles:      grid.Triangles(),
		PlaneColliders: []gpuxpbd.PlaneCollider{{Normal: physics3d.Vec3{Y: 1}}},
	})
	if err != nil {
		panic(err)
	}
	defer sim.Close()
	for range 60 {
		if err := sim.Step(nil, time.Second/60); err != nil {
			panic(err)
		}
	}
	particles := sim.CPUWorld().Particles
	fmt.Printf("gpu=%v particles=%d vertexBytes=%d\n", sim.UsesGPU(), sim.ParticleCount(), len(sim.CPUVertices()))
	fmt.Printf("corner pinned=%v, far edge drooped=%v\n", particles[grid.Index(0, 0)].Pos == (physics3d.Vec3{X: -1, Y: 2, Z: -1}), particles[grid.Index(2, 4)].Pos.Y < 2)
	// Output:
	// gpu=false particles=25 vertexBytes=800
	// corner pinned=true, far edge drooped=true
}

package acoustics3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sound/acoustics3d"
)

// NewPhysics3DOccluder connects a physics3d.World to sound.AcousticEngine so wall colliders
// occlude 3D sounds and open AcousticPortals shift behind-wall emitters toward doorways.
func ExampleNewPhysics3DOccluder() {
	world := physics3d.NewWorld()
	world.AddBody(physics3d.Body{
		Tag:    "wall",
		Pos:    physics3d.Vec3{X: 0, Y: 0, Z: -5},
		Static: true,
		Shape:  physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 4, Z: 0.25}}),
	})

	occ := acoustics3d.NewPhysics3DOccluder(world, physics3d.LayerAll, func(physics3d.RaycastHit) sound.AcousticMaterial {
		return sound.AcousticMaterialConcrete
	})
	eng := sound.NewAcousticEngine(sound.AcousticConfig{Occluder: occ})
	eng.SetZones(
		sound.Zone{Name: "roomA", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -5), Max: sound.V3(10, 4, 5)}},
		sound.Zone{Name: "roomB", Shape: sound.BoxZone{Min: sound.V3(-10, -4, -15), Max: sound.V3(10, 4, -5)}},
	)
	eng.AddPortal(sound.AcousticPortal{
		ID:       "door",
		ZoneA:    "roomA",
		ZoneB:    "roomB",
		Position: sound.V3(4, 0, -5),
		Width:    2,
		Height:   3,
		Openness: 0,
	})

	listener := sound.Listener3D{Position: sound.V3(0, 0, 0), Forward: sound.V3(0, 0, -1), Up: sound.V3(0, 1, 0)}
	emitter := sound.V3(-4, 0, -8)

	closed := eng.Evaluate(listener, emitter, sound.Spatial3DOptions{})
	eng.SetPortalOpenness("door", 1.0)
	open := eng.Evaluate(listener, emitter, sound.Spatial3DOptions{})

	fmt.Printf("closed: gain=%.2f cutoff=%.0f pan=%.2f\n", closed.DirectGain, closed.CutoffHz, listener.Pan(closed.ApparentPosition))
	fmt.Printf("open: viaPortal=%v gain=%.2f pan=%.2f\n", open.ViaPortal, open.DirectGain, listener.Pan(open.ApparentPosition))
	// Output:
	// closed: gain=0.08 cutoff=495 pan=-0.45
	// open: viaPortal=true gain=0.57 pan=0.42
}

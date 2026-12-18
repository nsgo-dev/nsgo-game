package cover3d_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/ai/cover3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// FromWorld projects the vertical faces of a physics3d world's colliders onto the XZ ground plane; a waist-high crate becomes half cover beside each face.
func ExampleFromWorld() {
	w := physics3d.NewWorld()
	crate := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 0.5, Z: 0},
	)
	crate.Tag = "crate"
	w.AddBody(crate)

	pts := cover3d.FromWorld(w, cover3d.Options{Spacing: 1, Standoff: 0.5})
	fmt.Println(len(pts) > 0, pts[0].Height, pts[0].HasTag("crate"))
	// Output: true half true
}

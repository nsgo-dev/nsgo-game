package physics3ddebug_test

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3ddebug"
	"github.com/nsgo-dev/nsgo/core"
)

func Example() {
	style := physics3ddebug.DefaultDebugStyle()
	vp := core.Bounds{Size: core.Size{Width: 800, Height: 600}}
	pt, _, ok := physics3ddebug.Project(math3d.Mat4Identity(), vp, physics3d.Vec3{})
	fmt.Printf("ok=%v center=(%.0f,%.0f) width=%.1f\n", ok, pt.X, pt.Y, style.LineWidth)
	// Output: ok=true center=(400,300) width=1.5
}

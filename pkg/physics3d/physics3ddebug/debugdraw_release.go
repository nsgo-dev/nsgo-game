//go:build release

package physics3ddebug

import (
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

// DrawLine3D is a zero-cost no-op in release builds.
func DrawLine3D(*core.Drawing, physics3d.Mat4, core.Bounds, physics3d.Vec3, physics3d.Vec3, core.Color, float32) {
}

// DrawLine3DZO is a zero-cost no-op in release builds.
func DrawLine3DZO(*core.Drawing, physics3d.Mat4, core.Bounds, physics3d.Vec3, physics3d.Vec3, core.Color, float32) {
}

// DrawShape is a zero-cost no-op in release builds.
func DrawShape(*core.Drawing, physics3d.Mat4, core.Bounds, physics3d.Shape, DebugStyle) {}

// DrawBody is a zero-cost no-op in release builds.
func DrawBody(*core.Drawing, physics3d.Mat4, core.Bounds, *physics3d.Body, DebugStyle) {}

// DrawCharacter is a zero-cost no-op in release builds.
func DrawCharacter(*core.Drawing, physics3d.Mat4, core.Bounds, *physics3d.CharacterController, DebugStyle) {
}

// DrawContact is a zero-cost no-op in release builds.
func DrawContact(*core.Drawing, physics3d.Mat4, core.Bounds, physics3d.Contact, DebugStyle) {}

// DrawWorld is a zero-cost no-op in release builds.
func DrawWorld(*core.Drawing, physics3d.Mat4, core.Bounds, *physics3d.World, DebugStyle) {}

// DrawRaycast is a zero-cost no-op in release builds.
func DrawRaycast(*core.Drawing, physics3d.Mat4, core.Bounds, physics3d.Ray, physics3d.RaycastHit, bool, DebugStyle) {
}

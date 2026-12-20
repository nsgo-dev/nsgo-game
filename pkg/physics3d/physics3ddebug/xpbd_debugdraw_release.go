//go:build release

package physics3ddebug

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

// DrawSoftWorld is a zero-cost no-op in release builds.
func DrawSoftWorld(*core.Drawing, math3d.Mat4, core.Bounds, *physics3d.SoftWorld, DebugStyle) {}

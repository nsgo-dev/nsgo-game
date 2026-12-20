// Package daynight3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package daynight3d applies a [gametime.DayNightSample] to [render3d] lights. It is kept apart from [gametime] so that a 2D game, a headless simulation or a server that uses only the calendar, schedules or day-night gradient does not link the 3D renderer.
package daynight3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// minSunDirLenSq matches the shortest sun direction gametime accepts; anything shorter falls back to straight down.
const minSunDirLenSq = 1e-8

// ApplyDirectional writes s.SunDirection, s.SunColor, and s.Intensity to light, ensuring finite non-zero direction and finite non-negative color and intensity. Passing a nil light is a no-op.
func ApplyDirectional(s gametime.DayNightSample, light *render3d.DirectionalLight) {
	if light == nil {
		return
	}
	light.Direction = safeNormVec3(s.SunDirection)
	light.Color = math3d.Vec3{
		X: float32(safeNonNeg(s.SunColor.X)),
		Y: float32(safeNonNeg(s.SunColor.Y)),
		Z: float32(safeNonNeg(s.SunColor.Z)),
	}
	light.Intensity = float32(safeNonNeg(s.Intensity))
}

// ApplyLightRig updates rig's primary directional light (appending one if rig.Directional is empty) through [ApplyDirectional] and sets rig.Ambient from s.AmbientLinear and s.AmbientIntensity. Passing a nil rig is a no-op.
func ApplyLightRig(s gametime.DayNightSample, rig *render3d.LightRig) {
	if rig == nil {
		return
	}
	if len(rig.Directional) == 0 {
		rig.Directional = make([]render3d.DirectionalLight, 1)
	}
	ApplyDirectional(s, &rig.Directional[0])
	rig.Ambient = render3d.AmbientLight{
		Color: math3d.Vec3{
			X: float32(safeNonNeg(s.AmbientLinear.X)),
			Y: float32(safeNonNeg(s.AmbientLinear.Y)),
			Z: float32(safeNonNeg(s.AmbientLinear.Z)),
		},
		Intensity: float32(safeNonNeg(s.AmbientIntensity)),
	}
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func safeNonNeg(v float32) float64 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

func safeNormVec3(v math3d.Vec3) math3d.Vec3 {
	if !isFinite32(v.X) || !isFinite32(v.Y) || !isFinite32(v.Z) {
		return math3d.Vec3{X: 0, Y: -1, Z: 0}
	}
	x, y, z := float64(v.X), float64(v.Y), float64(v.Z)
	lenSq := x*x + y*y + z*z
	if lenSq <= minSunDirLenSq || math.IsNaN(lenSq) || math.IsInf(lenSq, 0) {
		return math3d.Vec3{X: 0, Y: -1, Z: 0}
	}
	inv := 1.0 / math.Sqrt(lenSq)
	return math3d.Vec3{
		X: float32(x * inv),
		Y: float32(y * inv),
		Z: float32(z * inv),
	}
}

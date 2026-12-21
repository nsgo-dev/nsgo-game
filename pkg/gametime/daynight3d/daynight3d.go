// Package daynight3d is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package daynight3d applies a [gametime.DayNightSample] to [render3d] lights, fog, exposure and gradient sky colors. It is kept apart from [gametime] so that a 2D game, a headless simulation or a server that uses only the calendar, schedules or day-night gradient does not link the 3D renderer.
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

// ApplyMoon writes s.MoonDirection, s.MoonColor, and s.MoonIntensity to light and reports true when s.HasMoon, ensuring finite non-zero direction and finite non-negative color and intensity. When the gradient keys no moon, or light is nil, it leaves light unchanged and reports false.
func ApplyMoon(s gametime.DayNightSample, light *render3d.DirectionalLight) bool {
	if light == nil || !s.HasMoon {
		return false
	}
	light.Direction = safeNormVec3(s.MoonDirection)
	light.Color = safeColor(s.MoonColor)
	light.Intensity = float32(safeNonNeg(s.MoonIntensity))
	return true
}

// ApplyLightRig updates rig's primary directional light (appending one if rig.Directional is empty) through [ApplyDirectional] and sets rig.Ambient from s.AmbientLinear and s.AmbientIntensity. When s.HasMoon, it also writes the moon to rig.Directional[1] through [ApplyMoon], appending that light when the rig holds only the sun. Passing a nil rig is a no-op.
func ApplyLightRig(s gametime.DayNightSample, rig *render3d.LightRig) {
	if rig == nil {
		return
	}
	if len(rig.Directional) == 0 {
		rig.Directional = make([]render3d.DirectionalLight, 1)
	}
	ApplyDirectional(s, &rig.Directional[0])
	if s.HasMoon {
		if len(rig.Directional) == 1 {
			rig.Directional = append(rig.Directional, render3d.DirectionalLight{})
		}
		ApplyMoon(s, &rig.Directional[1])
	}
	rig.Ambient = render3d.AmbientLight{
		Color: math3d.Vec3{
			X: float32(safeNonNeg(s.AmbientLinear.X)),
			Y: float32(safeNonNeg(s.AmbientLinear.Y)),
			Z: float32(safeNonNeg(s.AmbientLinear.Z)),
		},
		Intensity: float32(safeNonNeg(s.AmbientIntensity)),
	}
}

// ApplyFog writes s.FogColor to fog.Color when s.HasFogColor and s.FogDensity to fog.Density when s.HasFogDensity, clamping non-finite and negative values to 0. It keeps fog's mode, distances, opacity cap and height fog, so a scene whose fog is off stays off. Passing a nil fog is a no-op.
func ApplyFog(s gametime.DayNightSample, fog *render3d.Fog) {
	if fog == nil {
		return
	}
	if s.HasFogColor {
		fog.Color = safeColor(s.FogColor)
	}
	if s.HasFogDensity {
		fog.Density = float32(safeNonNeg(s.FogDensity))
	}
}

// ApplyExposure writes s.Exposure to tm.Exposure when s.HasExposure, clamping non-finite and negative values to 0. Auto exposure, when tm has it, still multiplies the result. Passing a nil tm is a no-op.
func ApplyExposure(s gametime.DayNightSample, tm *render3d.ToneMapOptions) {
	if tm == nil || !s.HasExposure {
		return
	}
	tm.Exposure = float32(safeNonNeg(s.Exposure))
}

// ApplySkyGradient writes s.SkyZenith to zenith when s.HasSkyZenith and s.SkyHorizon to horizon when s.HasSkyHorizon, as linear RGB with non-finite and negative channels clamped to 0, leaving a color the gradient does not key unchanged. Pass the colors to scenemodel's Environment.SetGradientSky to animate a scene's gradient sky, or to render3d.GradientSkyHDRCubemap. Nil pointers are skipped.
func ApplySkyGradient(s gametime.DayNightSample, zenith, horizon *math3d.Vec3) {
	if zenith != nil && s.HasSkyZenith {
		*zenith = safeColor(s.SkyZenith)
	}
	if horizon != nil && s.HasSkyHorizon {
		*horizon = safeColor(s.SkyHorizon)
	}
}

func safeColor(c math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: float32(safeNonNeg(c.X)),
		Y: float32(safeNonNeg(c.Y)),
		Z: float32(safeNonNeg(c.Z)),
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

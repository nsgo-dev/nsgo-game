package main

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// The sun's path over the square. The sun rises in the east-southeast, peaks at noonElevation over the south and sets in the west-northwest, behind the houses' left shoulder, so the attract mode's camera, which mostly looks north, sees the sunset beside the houses.
var (
	// sunEast is the horizontal direction toward the sun at 06:00; the sun sets at 18:00 in the opposite direction.
	sunEast = math3d.Vec3{X: 0.9, Z: 0.42}.Norm()
	// sunSouth is the horizontal direction toward the sun at noon.
	sunSouth = math3d.Vec3{X: -sunEast.Z, Z: sunEast.X}
)

const (
	// noonElevation is the sun's height above the horizon at noon, in radians.
	noonElevation = 55 * math.Pi / 180
	// sunriseHour and sunsetHour are when the sun crosses the horizon.
	sunriseHour = 6.0
	sunsetHour  = 18.0
)

// moonDirection is the direction toward the moon, high in the south-east, which lights the square once the sun has set.
var moonDirection = math3d.Vec3{X: 0.35, Y: 0.78, Z: 0.52}.Norm()

// daylight is the lighting of the square at one hour of the day: where the sun is, how bright and warm it and the sky are, and how much the lanterns and fireflies show.
type daylight struct {
	// Hour is the hour of the day in [0, 24).
	Hour float64
	// ToSun is the unit direction toward the sun; its Y is below 0 at night.
	ToSun math3d.Vec3
	// Elevation is the sine of the sun's height above the horizon.
	Elevation float32
	// KeyDirection is the direction the shadow-casting directional light shines along: away from the sun by day and from the moon at night.
	KeyDirection math3d.Vec3
	// KeyColor and KeyIntensity are that light's linear color and intensity.
	KeyColor     math3d.Vec3
	KeyIntensity float32
	// Ambient is the linear ambient fill light.
	Ambient render3d.AmbientLight
	// IBL scales the image-based light baked from the scene's sky.
	IBL float32
	// Night is 0 in daylight and 1 once the sun is well below the horizon: it turns the lanterns, the stars and the fireflies on.
	Night float32
}

// sunDirection returns the unit direction toward the sun at hour.
func sunDirection(hour float64) math3d.Vec3 {
	a := (hour - sunriseHour) / (sunsetHour - sunriseHour) * math.Pi
	up := float32(math.Sin(a))
	dir := sunEast.Scale(float32(math.Cos(a))).
		Add(sunSouth.Scale(up * float32(math.Cos(noonElevation)))).
		Add(math3d.Vec3{Y: up * float32(math.Sin(noonElevation))})
	return dir.Norm()
}

// smoothstep is the cubic Hermite step from 0 at e0 to 1 at e1.
func smoothstep(e0, e1, x float32) float32 {
	t := min(max((x-e0)/(e1-e0), 0), 1)
	return t * t * (3 - 2*t)
}

func lerp(a, b, t float32) float32 { return a + (b-a)*t }

func lerpVec(a, b math3d.Vec3, t float32) math3d.Vec3 {
	return math3d.Vec3{X: lerp(a.X, b.X, t), Y: lerp(a.Y, b.Y, t), Z: lerp(a.Z, b.Z, t)}
}

// The palette the light moves through, in linear light.
var (
	moonColor      = math3d.Vec3{X: 0.42, Y: 0.55, Z: 1.0}
	nightAmbient   = math3d.Vec3{X: 0.20, Y: 0.27, Z: 0.55}
	duskAmbient    = math3d.Vec3{X: 0.55, Y: 0.45, Z: 0.62}
	dayAmbient     = math3d.Vec3{X: 0.62, Y: 0.72, Z: 0.95}
	sunsetSunColor = render3d.BlackbodyColor(2300)
	daySunColor    = render3d.BlackbodyColor(5600)
)

// daylightAt returns the lighting of the square at hour.
func daylightAt(hour float64) daylight {
	hour = math.Mod(hour, 24)
	if hour < 0 {
		hour += 24
	}
	toSun := sunDirection(hour)
	elev := toSun.Y
	d := daylight{Hour: hour, ToSun: toSun, Elevation: elev}

	// day is 1 with the sun well up and 0 once it has set; golden is 1 near the horizon.
	day := smoothstep(-0.04, 0.10, elev)
	golden := 1 - smoothstep(0.05, 0.45, elev)
	d.Night = 1 - smoothstep(-0.12, 0.02, elev)

	if day > 0 {
		d.KeyDirection = toSun.Scale(-1)
		d.KeyColor = lerpVec(daySunColor, sunsetSunColor, golden)
		d.KeyIntensity = 3.4 * day * lerp(1, 0.8, golden)
	} else {
		d.KeyDirection = moonDirection.Scale(-1)
		d.KeyColor = moonColor
		d.KeyIntensity = 0.55 * d.Night
	}

	ambient := lerpVec(nightAmbient, duskAmbient, smoothstep(-0.12, 0.05, elev))
	ambient = lerpVec(ambient, dayAmbient, smoothstep(0.15, 0.6, elev))
	d.Ambient = render3d.AmbientLight{Color: ambient, Intensity: lerp(0.10, 0.30, smoothstep(-0.12, 0.3, elev))}
	d.IBL = lerp(0.04, 0.7, smoothstep(-0.10, 0.35, elev))

	return d
}

// formatClock writes hour as a 24-hour "HH:MM" clock.
func formatClock(hour float64) string {
	hour = math.Mod(hour, 24)
	if hour < 0 {
		hour += 24
	}
	m := int(hour*60) % (24 * 60)
	return string([]byte{byte('0' + m/600), byte('0' + m/60%10), ':', byte('0' + m%60/10), byte('0' + m%10)})
}

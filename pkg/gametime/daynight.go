package gametime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

const (
	// DayNightFormatVersion is the schema version of day-night lighting YAML files read by [ParseDayNight] and written by [EncodeDayNight].
	DayNightFormatVersion = 1

	// DayNightSchemaURL is where the JSON Schema of version 1 day-night lighting files is published.
	DayNightSchemaURL = "https://nsgo.games/schemas/daynight.v1.json"

	fixDayNight     = "write the day-night gradient as version: 1 YAML with ascending hour stops holding ambient color, sunDirection, and intensity"
	fixReadDayNight = "check that the day-night lighting file exists and is readable"

	minSunDirLenSq = 1e-8
)

// ErrInvalidDayNight reports that a day-night lighting gradient breaks the schema: a wrong version, non-positive hoursPerDay, empty or unsorted stops, invalid colors, non-finite values, zero sunDirection, or negative intensity.
var ErrInvalidDayNight = errors.New("gametime: invalid day-night gradient")

// DayNightStop defines the 2D and 3D lighting state at one keyframe hour of the day.
type DayNightStop struct {
	// Hour is the keyframe hour in [0, HoursPerDay) (for example 6.0 for dawn, 12.0 for noon, 18.5 for dusk).
	Hour float64 `yaml:"hour" schema:"required,minimum=0"`
	// Ambient is the 2D ambient darkness/tint color parsed by core.ParseColor (for example "#0d1633b8" at night or "#ffffff00" at noon).
	Ambient string `yaml:"ambient" schema:"required"`
	// SunColor is the optional 3D directional sun light sRGB color parsed by core.ParseColor (defaults to "#ffffff"); converted to linear RGB when sampled for render3d.DirectionalLight.
	SunColor string `yaml:"sunColor,omitempty"`
	// SunDirection is the world-space travel direction [x, y, z] of directional sunlight rays (for example [0, -1, 0] shining straight down). Must be finite and non-zero.
	SunDirection [3]float32 `yaml:"sunDirection,flow" schema:"required"`
	// Intensity scales the 3D directional sunlight; must be finite and non-negative.
	Intensity float32 `yaml:"intensity" schema:"minimum=0"`
	// AmbientIntensity optionally sets the 3D isotropic ambient fill intensity; must be finite and non-negative.
	AmbientIntensity float32 `yaml:"ambientIntensity,omitempty" schema:"minimum=0"`
}

// DayNight is a cyclic day-night lighting gradient keyed by hour of day.
type DayNight struct {
	// Version is the schema version; it must equal DayNightFormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// HoursPerDay is the cycle length in hours; 0 defaults to 24.
	HoursPerDay float64 `yaml:"hoursPerDay,omitempty" schema:"exclusiveMinimum=0"`
	// Stops lists at least one lighting keyframe in strictly ascending Hour order within [0, HoursPerDay).
	Stops []DayNightStop `yaml:"stops" schema:"required"`
}

// DayNightSample is the interpolated lighting state at one moment in the day cycle, ready to apply to [lights2d.Scene.Ambient], [render3d.DirectionalLight], or [render3d.LightRig].
type DayNightSample struct {
	// Hour is the sampled hour wrapped into [0, HoursPerDay).
	Hour float64
	// Ambient is the interpolated 2D ambient darkness/tint color for lights2d.Scene.Ambient.
	Ambient core.Color
	// AmbientLinear is the linear RGB color derived from Ambient for 3D ambient fill.
	AmbientLinear math3d.Vec3
	// AmbientIntensity is the interpolated 3D ambient fill intensity.
	AmbientIntensity float32
	// SunColor is the interpolated linear RGB directional light tint for render3d.DirectionalLight.Color.
	SunColor math3d.Vec3
	// SunDirection is the interpolated unit travel direction of directional sunlight for render3d.DirectionalLight.Direction.
	SunDirection math3d.Vec3
	// Intensity is the interpolated directional light intensity for render3d.DirectionalLight.Intensity.
	Intensity float32
}

// DefaultDayNight returns a validated 24-hour day-night gradient with midnight, pre-dawn, dawn, noon, sunset, and twilight keyframes tuned for both 2D ambient overlays and 3D directional sunlight.
func DefaultDayNight() *DayNight {
	return &DayNight{
		Version:     DayNightFormatVersion,
		HoursPerDay: defaultHoursPerDay,
		Stops: []DayNightStop{
			{
				Hour:             0,
				Ambient:          "#0d1633b8",
				SunColor:         "#6b88cc",
				SunDirection:     [3]float32{0.25, -0.94, 0.22},
				Intensity:        0.15,
				AmbientIntensity: 0.12,
			},
			{
				Hour:             5.5,
				Ambient:          "#1a224899",
				SunColor:         "#8fa4d8",
				SunDirection:     [3]float32{0.86, -0.45, 0.22},
				Intensity:        0.25,
				AmbientIntensity: 0.18,
			},
			{
				Hour:             7,
				Ambient:          "#ff9e5e38",
				SunColor:         "#ffb37a",
				SunDirection:     [3]float32{0.92, -0.34, 0.19},
				Intensity:        0.75,
				AmbientIntensity: 0.3,
			},
			{
				Hour:             12,
				Ambient:          "#ffffff00",
				SunColor:         "#fff8eb",
				SunDirection:     [3]float32{0.08, -0.98, 0.18},
				Intensity:        1.35,
				AmbientIntensity: 0.45,
			},
			{
				Hour:             17.5,
				Ambient:          "#e86a3848",
				SunColor:         "#ff8c4a",
				SunDirection:     [3]float32{-0.9, -0.38, 0.21},
				Intensity:        0.8,
				AmbientIntensity: 0.28,
			},
			{
				Hour:             20.5,
				Ambient:          "#141d42a6",
				SunColor:         "#5e79bd",
				SunDirection:     [3]float32{-0.55, -0.8, 0.24},
				Intensity:        0.2,
				AmbientIntensity: 0.14,
			},
		},
	}
}

// ParseDayNight decodes and validates a versioned YAML day-night lighting file. Unknown fields and trailing YAML documents are refused. Errors are *loaderr.Error values wrapping [ErrInvalidDayNight].
func ParseDayNight(data []byte) (*DayNight, error) {
	dn, err := parseDayNight(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixDayNight)
	}
	return dn, nil
}

func parseDayNight(data []byte) (*DayNight, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fixDayNight, "%w: empty document", ErrInvalidDayNight)
		e.Line = 1
		return nil, e
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var dn DayNight
	if err := dec.Decode(&dn); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidDayNight, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the day-night file; remove the trailing --- document", "%w: unexpected trailing YAML document", ErrInvalidDayNight)
		}
		return nil, fmt.Errorf("%w: decode: %w", ErrInvalidDayNight, err)
	}
	if err := ValidateDayNight(&dn); err != nil {
		return nil, err
	}
	return &dn, nil
}

// LoadDayNightFS reads and parses the YAML day-night gradient at name in fsys. Errors are *loaderr.Error values naming name.
func LoadDayNightFS(fsys fs.FS, name string) (*DayNight, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("gametime: read %s: %w", name, err), name, nil, fixReadDayNight)
	}
	dn, err := ParseDayNight(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return dn, nil
}

// EncodeDayNight validates dn and writes it in canonical deterministic YAML (2-space indentation, fixed field order, flow-style sunDirection).
func EncodeDayNight(dn *DayNight) ([]byte, error) {
	if err := ValidateDayNight(dn); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(dn); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("gametime: encode day-night: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("gametime: encode day-night: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidateDayNight checks dn against the version 1 day-night gradient schema. Errors are *loaderr.Error values wrapping [ErrInvalidDayNight].
func ValidateDayNight(dn *DayNight) error {
	if dn == nil {
		return loaderr.Errorf("", fixDayNight, "%w: nil day-night gradient", ErrInvalidDayNight)
	}
	if dn.Version != DayNightFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", DayNightFormatVersion), "%w: unsupported version %d (want %d)", ErrInvalidDayNight, dn.Version, DayNightFormatVersion)
	}
	if math.IsNaN(dn.HoursPerDay) || math.IsInf(dn.HoursPerDay, 0) || dn.HoursPerDay < 0 {
		return loaderr.Errorf("hoursPerDay", "set hoursPerDay to a positive finite number, or omit it for 24", "%w: invalid hoursPerDay %v", ErrInvalidDayNight, dn.HoursPerDay)
	}
	period := dn.effectiveHoursPerDay()
	if len(dn.Stops) == 0 {
		return loaderr.Errorf("stops", "add at least one lighting stop", "%w: stops must not be empty", ErrInvalidDayNight)
	}
	prevHour := -1.0
	for i, st := range dn.Stops {
		base := loaderr.Path("stops", i)
		if math.IsNaN(st.Hour) || math.IsInf(st.Hour, 0) || st.Hour < 0 || st.Hour >= period {
			return loaderr.Errorf(loaderr.Join(base, "hour"), fmt.Sprintf("set hour in [0, %g)", period), "%w: stop %d hour %v is outside [0, %g)", ErrInvalidDayNight, i, st.Hour, period)
		}
		if i > 0 && st.Hour <= prevHour {
			return loaderr.Errorf(loaderr.Join(base, "hour"), "order stops by strictly ascending hour", "%w: stop %d hour %g must be greater than previous stop %g", ErrInvalidDayNight, i, st.Hour, prevHour)
		}
		prevHour = st.Hour
		if st.Ambient == "" {
			return loaderr.Errorf(loaderr.Join(base, "ambient"), `set ambient to a CSS color string such as "#0d1633b8" or "#ffffff00"`, "%w: stop %d ambient is empty", ErrInvalidDayNight, i)
		}
		if _, err := core.ParseColor(st.Ambient); err != nil {
			return loaderr.Errorf(loaderr.Join(base, "ambient"), `use a valid CSS color string such as "#0d1633b8"`, "%w: stop %d ambient %q: %v", ErrInvalidDayNight, i, st.Ambient, err)
		}
		if st.SunColor != "" {
			if _, err := core.ParseColor(st.SunColor); err != nil {
				return loaderr.Errorf(loaderr.Join(base, "sunColor"), `use a valid CSS color string such as "#fff8eb"`, "%w: stop %d sunColor %q: %v", ErrInvalidDayNight, i, st.SunColor, err)
			}
		}
		if !isFiniteVec3(st.SunDirection) {
			return loaderr.Errorf(loaderr.Join(base, "sunDirection"), "set sunDirection to three finite numbers", "%w: stop %d sunDirection must be finite", ErrInvalidDayNight, i)
		}
		lenSq := float64(st.SunDirection[0])*float64(st.SunDirection[0]) +
			float64(st.SunDirection[1])*float64(st.SunDirection[1]) +
			float64(st.SunDirection[2])*float64(st.SunDirection[2])
		if lenSq <= minSunDirLenSq {
			return loaderr.Errorf(loaderr.Join(base, "sunDirection"), "set sunDirection to a non-zero 3D vector such as [0, -1, 0]", "%w: stop %d sunDirection must be non-zero", ErrInvalidDayNight, i)
		}
		if !isFinite32(st.Intensity) || st.Intensity < 0 {
			return loaderr.Errorf(loaderr.Join(base, "intensity"), "set intensity to a finite non-negative number", "%w: stop %d intensity must be finite and >= 0, got %v", ErrInvalidDayNight, i, st.Intensity)
		}
		if !isFinite32(st.AmbientIntensity) || st.AmbientIntensity < 0 {
			return loaderr.Errorf(loaderr.Join(base, "ambientIntensity"), "set ambientIntensity to a finite non-negative number", "%w: stop %d ambientIntensity must be finite and >= 0, got %v", ErrInvalidDayNight, i, st.AmbientIntensity)
		}
	}
	return nil
}

func (dn *DayNight) effectiveHoursPerDay() float64 {
	if dn == nil || dn.HoursPerDay <= 0 || math.IsNaN(dn.HoursPerDay) || math.IsInf(dn.HoursPerDay, 0) {
		return defaultHoursPerDay
	}
	return dn.HoursPerDay
}

// SampleClock samples dn at c.TimeOfDay() (smooth continuous fractional hour including sub-minute progress). When the clock's calendar day and the gradient's HoursPerDay differ, the clock hour is rescaled so the same fraction of the day maps to the same point on the gradient. If c is nil, it samples at hour 0.
func (dn *DayNight) SampleClock(c *Clock) DayNightSample {
	if c == nil {
		return dn.Sample(0)
	}
	hour := c.TimeOfDay()
	if clockHours, gradientHours := float64(c.hoursPerDay()), dn.effectiveHoursPerDay(); clockHours != gradientHours {
		hour = hour / clockHours * gradientHours
	}
	return dn.Sample(hour)
}

// Sample evaluates the cyclic day-night gradient at hour (wrapped modulo HoursPerDay). Non-finite inputs (NaN or Inf) are treated as 0 so Sample always returns finite colors and a unit SunDirection. If dn is nil or has no stops, Sample returns a safe neutral daylight sample.
func (dn *DayNight) Sample(hour float64) DayNightSample {
	if dn == nil || len(dn.Stops) == 0 {
		return DayNightSample{
			Hour:         0,
			Ambient:      core.RGBA(0xffffff, 0),
			SunColor:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			SunDirection: math3d.Vec3{X: 0, Y: -1, Z: 0},
			Intensity:    1,
		}
	}
	period := dn.effectiveHoursPerDay()
	if math.IsNaN(hour) || math.IsInf(hour, 0) {
		hour = 0
	}
	h := math.Mod(hour, period)
	if h < 0 {
		h += period
	}
	if h >= period || h == 0 {
		h = 0
	}

	if len(dn.Stops) == 1 {
		return sampleSingleStop(h, dn.Stops[0])
	}

	// Find bracketing stops (a, b) with wrap-around across midnight.
	n := len(dn.Stops)
	var a, b DayNightStop
	var span, dist float64
	if h < dn.Stops[0].Hour {
		a = dn.Stops[n-1]
		b = dn.Stops[0]
		span = (period - a.Hour) + b.Hour
		dist = (period - a.Hour) + h
	} else if h >= dn.Stops[n-1].Hour {
		a = dn.Stops[n-1]
		b = dn.Stops[0]
		span = (period - a.Hour) + b.Hour
		dist = h - a.Hour
	} else {
		for i := 0; i < n-1; i++ {
			if h >= dn.Stops[i].Hour && h < dn.Stops[i+1].Hour {
				a = dn.Stops[i]
				b = dn.Stops[i+1]
				span = b.Hour - a.Hour
				dist = h - a.Hour
				break
			}
		}
	}

	t := 0.0
	if span > 0 && !math.IsNaN(span) && !math.IsInf(span, 0) {
		t = clamp01(dist / span)
	}
	return lerpStops(h, a, b, t)
}

func sampleSingleStop(h float64, st DayNightStop) DayNightSample {
	return lerpStops(h, st, st, 0)
}

func lerpStops(h float64, a, b DayNightStop, t float64) DayNightSample {
	ambA := parseColorFallback(a.Ambient, core.RGBA(0xffffff, 0))
	ambB := parseColorFallback(b.Ambient, core.RGBA(0xffffff, 0))
	ar1, ag1, ab1, aa1 := ambA.Components()
	ar2, ag2, ab2, aa2 := ambB.Components()
	ar := lerp64(ar1, ar2, t)
	ag := lerp64(ag1, ag2, t)
	ab := lerp64(ab1, ab2, t)
	aa := lerp64(aa1, aa2, t)

	sunColA := parseColorFallback(a.SunColor, core.RGB(0xffffff))
	sunColB := parseColorFallback(b.SunColor, core.RGB(0xffffff))
	sr1, sg1, sb1, _ := sunColA.Components()
	sr2, sg2, sb2, _ := sunColB.Components()
	sunLin := math3d.Vec3{
		X: float32(lerp64(srgbToLinear(sr1), srgbToLinear(sr2), t)),
		Y: float32(lerp64(srgbToLinear(sg1), srgbToLinear(sg2), t)),
		Z: float32(lerp64(srgbToLinear(sb1), srgbToLinear(sb2), t)),
	}
	ambLin := math3d.Vec3{
		X: float32(srgbToLinear(ar)),
		Y: float32(srgbToLinear(ag)),
		Z: float32(srgbToLinear(ab)),
	}

	dirA := safeNorm3(a.SunDirection)
	dirB := safeNorm3(b.SunDirection)
	dir := math3d.Vec3{
		X: float32(lerp64(float64(dirA.X), float64(dirB.X), t)),
		Y: float32(lerp64(float64(dirA.Y), float64(dirB.Y), t)),
		Z: float32(lerp64(float64(dirA.Z), float64(dirB.Z), t)),
	}
	dir = safeNormVec3(dir)

	intensity := float32(math.Max(0, lerp64(safeNonNeg(a.Intensity), safeNonNeg(b.Intensity), t)))
	ambIntensity := float32(math.Max(0, lerp64(safeNonNeg(a.AmbientIntensity), safeNonNeg(b.AmbientIntensity), t)))

	return DayNightSample{
		Hour:             h,
		Ambient:          packRGBA(ar, ag, ab, aa),
		AmbientLinear:    ambLin,
		AmbientIntensity: ambIntensity,
		SunColor:         sunLin,
		SunDirection:     dir,
		Intensity:        intensity,
	}
}

// Apply2D writes s.Ambient to scene.Ambient. Passing a nil scene is a no-op.
func (s DayNightSample) Apply2D(scene *lights2d.Scene) {
	if scene == nil {
		return
	}
	scene.Ambient = s.Ambient
}

// Apply3D writes s.SunDirection, s.SunColor, and s.Intensity to light, ensuring finite non-zero direction and finite non-negative color and intensity. Passing a nil light is a no-op.
func (s DayNightSample) Apply3D(light *render3d.DirectionalLight) {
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

// ApplyLightRig updates rig's primary directional light (appending one if rig.Directional is empty) and sets rig.Ambient from s.AmbientLinear and s.AmbientIntensity. Passing a nil rig is a no-op.
func (s DayNightSample) ApplyLightRig(rig *render3d.LightRig) {
	if rig == nil {
		return
	}
	if len(rig.Directional) == 0 {
		rig.Directional = make([]render3d.DirectionalLight, 1)
	}
	s.Apply3D(&rig.Directional[0])
	rig.Ambient = render3d.AmbientLight{
		Color: math3d.Vec3{
			X: float32(safeNonNeg(s.AmbientLinear.X)),
			Y: float32(safeNonNeg(s.AmbientLinear.Y)),
			Z: float32(safeNonNeg(s.AmbientLinear.Z)),
		},
		Intensity: float32(safeNonNeg(s.AmbientIntensity)),
	}
}

func parseColorFallback(raw string, fallback core.Color) core.Color {
	if raw == "" {
		return fallback
	}
	c, err := core.ParseColor(raw)
	if err != nil {
		return fallback
	}
	return c
}

func packRGBA(r, g, b, a float64) core.Color {
	r8 := uint32(math.Round(clamp01(r) * 255))
	g8 := uint32(math.Round(clamp01(g) * 255))
	b8 := uint32(math.Round(clamp01(b) * 255))
	return core.RGBA((r8<<16)|(g8<<8)|b8, float32(clamp01(a)))
}

func srgbToLinear(c float64) float64 {
	c = clamp01(c)
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func lerp64(a, b, t float64) float64 {
	return a + (b-a)*t
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFiniteVec3(v [3]float32) bool {
	return isFinite32(v[0]) && isFinite32(v[1]) && isFinite32(v[2])
}

func safeNonNeg(v float32) float64 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0
	}
	return f
}

func safeNorm3(v [3]float32) math3d.Vec3 {
	return safeNormVec3(math3d.Vec3{X: v[0], Y: v[1], Z: v[2]})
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

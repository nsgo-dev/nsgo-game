package gametime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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

// ErrInvalidDayNight reports that a day-night lighting gradient breaks the schema: a wrong version, non-positive hoursPerDay, empty or unsorted stops, invalid colors, non-finite values, zero sunDirection or moonDirection, negative intensity, density or exposure, or a moon keyed with only one of moonDirection and moonIntensity.
var ErrInvalidDayNight = errors.New("gametime: invalid day-night gradient")

// DayNightStop defines the 2D and 3D lighting state at one keyframe hour of the day.
type DayNightStop struct {
	// Hour is the keyframe hour in [0, HoursPerDay) (for example 6.0 for dawn, 12.0 for noon, 18.5 for dusk).
	Hour float64 `yaml:"hour" schema:"required,minimum=0"`
	// Ambient is the 2D ambient darkness/tint color parsed by core.ParseColor (for example "#0d1633b8" at night or "#ffffff00" at noon).
	Ambient string `yaml:"ambient" schema:"required"`
	// SunColor is the optional 3D directional sun light sRGB color parsed by core.ParseColor (defaults to "#ffffff"); converted to linear RGB when sampled.
	SunColor string `yaml:"sunColor,omitempty"`
	// SunDirection is the world-space travel direction [x, y, z] of directional sunlight rays (for example [0, -1, 0] shining straight down). Must be finite and non-zero.
	SunDirection [3]float32 `yaml:"sunDirection,flow" schema:"required"`
	// Intensity scales the 3D directional sunlight; must be finite and non-negative.
	Intensity float32 `yaml:"intensity" schema:"minimum=0"`
	// AmbientIntensity optionally sets the 3D isotropic ambient fill intensity; must be finite and non-negative.
	AmbientIntensity float32 `yaml:"ambientIntensity,omitempty" schema:"minimum=0"`

	// The fields below are optional tracks: a stop that omits one does not key it, and Sample interpolates each track between the nearest stops that set it, wrapping across midnight. A track no stop sets leaves its Has flag on DayNightSample false.

	// FogColor optionally keys the 3D fog sRGB color parsed by core.ParseColor (for example "#9fb4cc" at noon); converted to linear RGB when sampled.
	FogColor string `yaml:"fogColor,omitempty"`
	// FogDensity optionally keys the 3D exponential fog density (render3d.Fog.Density); must be finite and non-negative.
	FogDensity *float32 `yaml:"fogDensity,omitempty" schema:"minimum=0"`
	// SkyZenith optionally keys the sRGB zenith color of a gradient sky, parsed by core.ParseColor; converted to linear RGB when sampled.
	SkyZenith string `yaml:"skyZenith,omitempty"`
	// SkyHorizon optionally keys the sRGB horizon color of a gradient sky, parsed by core.ParseColor; converted to linear RGB when sampled.
	SkyHorizon string `yaml:"skyHorizon,omitempty"`
	// Exposure optionally keys the linear tone-mapping exposure multiplier (render3d.ToneMapOptions.Exposure, 1 for 0 EV); must be finite and non-negative.
	Exposure *float32 `yaml:"exposure,omitempty" schema:"minimum=0"`
	// MoonColor optionally keys the sRGB color of the second directional light, parsed by core.ParseColor (defaults to "#ffffff" when the gradient has a moon); converted to linear RGB when sampled.
	MoonColor string `yaml:"moonColor,omitempty"`
	// MoonDirection optionally keys the world-space travel direction [x, y, z] of the second directional light's rays. Must be finite and non-zero. A gradient that sets it on any stop must set moonIntensity on some stop, and the other way round.
	MoonDirection *[3]float32 `yaml:"moonDirection,omitempty,flow"`
	// MoonIntensity optionally keys the intensity of the second directional light; must be finite and non-negative.
	MoonIntensity *float32 `yaml:"moonIntensity,omitempty" schema:"minimum=0"`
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

// DayNightSample is the interpolated lighting state at one moment in the day cycle. [DayNightSample.Apply2D] applies it to a [lights2d.Scene]; package daynight3d applies it to 3D directional and ambient lights, fog, exposure and a gradient sky.
type DayNightSample struct {
	// Hour is the sampled hour wrapped into [0, HoursPerDay).
	Hour float64
	// Ambient is the interpolated 2D ambient darkness/tint color for lights2d.Scene.Ambient.
	Ambient core.Color
	// AmbientLinear is the linear RGB color derived from Ambient for 3D ambient fill.
	AmbientLinear math3d.Vec3
	// AmbientIntensity is the interpolated 3D ambient fill intensity.
	AmbientIntensity float32
	// SunColor is the interpolated linear RGB directional sunlight tint.
	SunColor math3d.Vec3
	// SunDirection is the interpolated unit world-space travel direction of directional sunlight.
	SunDirection math3d.Vec3
	// Intensity is the interpolated directional sunlight intensity.
	Intensity float32

	// FogColor is the interpolated linear RGB fog color when HasFogColor is true.
	FogColor math3d.Vec3
	// HasFogColor reports whether any stop keys fogColor.
	HasFogColor bool
	// FogDensity is the interpolated fog density when HasFogDensity is true.
	FogDensity float32
	// HasFogDensity reports whether any stop keys fogDensity.
	HasFogDensity bool
	// SkyZenith is the interpolated linear RGB gradient sky zenith color when HasSkyZenith is true.
	SkyZenith math3d.Vec3
	// HasSkyZenith reports whether any stop keys skyZenith.
	HasSkyZenith bool
	// SkyHorizon is the interpolated linear RGB gradient sky horizon color when HasSkyHorizon is true.
	SkyHorizon math3d.Vec3
	// HasSkyHorizon reports whether any stop keys skyHorizon.
	HasSkyHorizon bool
	// Exposure is the interpolated linear tone-mapping exposure multiplier when HasExposure is true.
	Exposure float32
	// HasExposure reports whether any stop keys exposure.
	HasExposure bool
	// MoonColor is the interpolated linear RGB tint of the second directional light when HasMoon is true (white when no stop keys moonColor).
	MoonColor math3d.Vec3
	// MoonDirection is the interpolated unit world-space travel direction of the second directional light when HasMoon is true.
	MoonDirection math3d.Vec3
	// MoonIntensity is the interpolated intensity of the second directional light when HasMoon is true.
	MoonIntensity float32
	// HasMoon reports whether the gradient keys a second directional light (moonDirection and moonIntensity).
	HasMoon bool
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
		if _, err := csscolor.Parse(st.Ambient); err != nil {
			return loaderr.Errorf(loaderr.Join(base, "ambient"), `use a valid CSS color string such as "#0d1633b8"`, "%w: stop %d ambient %q: %v", ErrInvalidDayNight, i, st.Ambient, err)
		}
		if st.SunColor != "" {
			if _, err := csscolor.Parse(st.SunColor); err != nil {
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
		if err := validateOptionalStopFields(base, i, &st); err != nil {
			return err
		}
	}
	return validateMoonTracks(dn.Stops)
}

func validateOptionalStopFields(base string, i int, st *DayNightStop) error {
	for _, c := range []struct{ key, value, example string }{
		{"fogColor", st.FogColor, "#9fb4cc"},
		{"skyZenith", st.SkyZenith, "#3a6fd8"},
		{"skyHorizon", st.SkyHorizon, "#bcd6f2"},
		{"moonColor", st.MoonColor, "#9fb2e0"},
	} {
		if c.value == "" {
			continue
		}
		if _, err := core.ParseColor(c.value); err != nil {
			return loaderr.Errorf(loaderr.Join(base, c.key), fmt.Sprintf("use a valid CSS color string such as %q", c.example), "%w: stop %d %s %q: %v", ErrInvalidDayNight, i, c.key, c.value, err)
		}
	}
	for _, c := range []struct {
		key   string
		value *float32
	}{
		{"fogDensity", st.FogDensity},
		{"exposure", st.Exposure},
		{"moonIntensity", st.MoonIntensity},
	} {
		if c.value != nil && (!isFinite32(*c.value) || *c.value < 0) {
			return loaderr.Errorf(loaderr.Join(base, c.key), fmt.Sprintf("set %s to a finite non-negative number, or omit it", c.key), "%w: stop %d %s must be finite and >= 0, got %v", ErrInvalidDayNight, i, c.key, *c.value)
		}
	}
	if d := st.MoonDirection; d != nil {
		if !isFiniteVec3(*d) {
			return loaderr.Errorf(loaderr.Join(base, "moonDirection"), "set moonDirection to three finite numbers", "%w: stop %d moonDirection must be finite", ErrInvalidDayNight, i)
		}
		if lenSq := float64(d[0])*float64(d[0]) + float64(d[1])*float64(d[1]) + float64(d[2])*float64(d[2]); lenSq <= minSunDirLenSq {
			return loaderr.Errorf(loaderr.Join(base, "moonDirection"), "set moonDirection to a non-zero 3D vector such as [0.3, -0.9, -0.2]", "%w: stop %d moonDirection must be non-zero", ErrInvalidDayNight, i)
		}
	}
	return nil
}

// validateMoonTracks checks that a gradient keying any moon field keys both moonDirection and moonIntensity, since a second directional light needs a direction and a brightness.
func validateMoonTracks(stops []DayNightStop) error {
	dirAt, intensityAt, colorAt := -1, -1, -1
	for i := range stops {
		st := &stops[i]
		if dirAt < 0 && st.MoonDirection != nil {
			dirAt = i
		}
		if intensityAt < 0 && st.MoonIntensity != nil {
			intensityAt = i
		}
		if colorAt < 0 && st.MoonColor != "" {
			colorAt = i
		}
	}
	if dirAt < 0 {
		for _, c := range []struct {
			at  int
			key string
		}{{intensityAt, "moonIntensity"}, {colorAt, "moonColor"}} {
			if c.at >= 0 {
				return loaderr.Errorf(loaderr.Join(loaderr.Path("stops", c.at), c.key), "add moonDirection to at least one stop, or remove the moon fields", "%w: stop %d sets %s but no stop sets moonDirection", ErrInvalidDayNight, c.at, c.key)
			}
		}
		return nil
	}
	if intensityAt < 0 {
		return loaderr.Errorf(loaderr.Join(loaderr.Path("stops", dirAt), "moonDirection"), "add moonIntensity to at least one stop, or remove moonDirection", "%w: stop %d sets moonDirection but no stop sets moonIntensity", ErrInvalidDayNight, dirAt)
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

// Sample evaluates the cyclic day-night gradient at hour (wrapped modulo HoursPerDay). Non-finite inputs (NaN or Inf) are treated as 0 so Sample always returns finite colors and a unit SunDirection. Colors are interpolated in linear RGB except Ambient, which stays in sRGB for 2D. Each optional track (fog, sky, exposure, moon) is interpolated between the nearest stops that key it and sets its Has flag. If dn is nil or has no stops, Sample returns a safe neutral daylight sample with no optional tracks.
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
		s := sampleSingleStop(h, dn.Stops[0])
		sampleTracks(&s, dn.Stops, h, period)
		return s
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
	s := lerpStops(h, a, b, t)
	sampleTracks(&s, dn.Stops, h, period)
	return s
}

// sampleTracks fills the optional tracks of s, each interpolated between the nearest stops that key it.
func sampleTracks(s *DayNightSample, stops []DayNightStop, h, period float64) {
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.FogColor != "" }); ok {
		s.FogColor, s.HasFogColor = lerpLinearColor(stops[a].FogColor, stops[b].FogColor, t), true
	}
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.FogDensity != nil }); ok {
		s.FogDensity, s.HasFogDensity = lerpNonNeg(*stops[a].FogDensity, *stops[b].FogDensity, t), true
	}
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.SkyZenith != "" }); ok {
		s.SkyZenith, s.HasSkyZenith = lerpLinearColor(stops[a].SkyZenith, stops[b].SkyZenith, t), true
	}
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.SkyHorizon != "" }); ok {
		s.SkyHorizon, s.HasSkyHorizon = lerpLinearColor(stops[a].SkyHorizon, stops[b].SkyHorizon, t), true
	}
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.Exposure != nil }); ok {
		s.Exposure, s.HasExposure = lerpNonNeg(*stops[a].Exposure, *stops[b].Exposure, t), true
	}
	da, db, dt, hasDir := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.MoonDirection != nil })
	ia, ib, it, hasIntensity := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.MoonIntensity != nil })
	if !hasDir || !hasIntensity {
		return
	}
	s.HasMoon = true
	s.MoonDirection = lerpDirection(safeNorm3(*stops[da].MoonDirection), safeNorm3(*stops[db].MoonDirection), dt)
	s.MoonIntensity = lerpNonNeg(*stops[ia].MoonIntensity, *stops[ib].MoonIntensity, it)
	s.MoonColor = math3d.Vec3{X: 1, Y: 1, Z: 1}
	if a, b, t, ok := trackSpan(stops, h, period, func(st *DayNightStop) bool { return st.MoonColor != "" }); ok {
		s.MoonColor = lerpLinearColor(stops[a].MoonColor, stops[b].MoonColor, t)
	}
}

// trackSpan returns the indexes of the stops keying a track (those for which has is true) on either side of hour h, and the blend factor t from stop a to stop b, wrapping across midnight. A track keyed by one stop returns that stop twice with t = 0, and ok is false when no stop keys it.
func trackSpan(stops []DayNightStop, h, period float64, has func(*DayNightStop) bool) (a, b int, t float64, ok bool) {
	a, b = -1, -1
	first, last := -1, -1
	for i := range stops {
		if !has(&stops[i]) {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
		if stops[i].Hour <= h {
			a = i
		} else if b < 0 {
			b = i
		}
	}
	if first < 0 {
		return 0, 0, 0, false
	}
	if a < 0 {
		a = last
	}
	if b < 0 {
		b = first
	}
	if a == b {
		return a, b, 0, true
	}
	span := stops[b].Hour - stops[a].Hour
	if span <= 0 {
		span += period
	}
	dist := h - stops[a].Hour
	if dist < 0 {
		dist += period
	}
	if span > 0 && !math.IsNaN(span) && !math.IsInf(span, 0) {
		t = clamp01(dist / span)
	}
	return a, b, t, true
}

// lerpLinearColor interpolates two sRGB CSS colors in linear RGB, as Sample does for sunColor. An unparsable color reads as black.
func lerpLinearColor(a, b string, t float64) math3d.Vec3 {
	ca := parseColorFallback(a, core.RGB(0x000000))
	cb := parseColorFallback(b, core.RGB(0x000000))
	r1, g1, b1, _ := ca.Components()
	r2, g2, b2, _ := cb.Components()
	return math3d.Vec3{
		X: float32(lerp64(srgbToLinear(r1), srgbToLinear(r2), t)),
		Y: float32(lerp64(srgbToLinear(g1), srgbToLinear(g2), t)),
		Z: float32(lerp64(srgbToLinear(b1), srgbToLinear(b2), t)),
	}
}

func lerpNonNeg(a, b float32, t float64) float32 {
	return float32(math.Max(0, lerp64(safeNonNeg(a), safeNonNeg(b), t)))
}

// lerpDirection interpolates two unit directions component-wise and renormalizes, as Sample does for sunDirection.
func lerpDirection(a, b math3d.Vec3, t float64) math3d.Vec3 {
	return safeNormVec3(math3d.Vec3{
		X: float32(lerp64(float64(a.X), float64(b.X), t)),
		Y: float32(lerp64(float64(a.Y), float64(b.Y), t)),
		Z: float32(lerp64(float64(a.Z), float64(b.Z), t)),
	})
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

func parseColorFallback(raw string, fallback core.Color) core.Color {
	if raw == "" {
		return fallback
	}
	c, err := csscolor.Parse(raw)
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

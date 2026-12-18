// Package quality is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package quality picks a game's low, medium or high quality preset (resolution scale, particle budget, effects and shadows) from the device it runs on and the frame times it measures, and lets the player override the choice in settings.
//
// A Config, written in YAML, holds the three presets, rules that place known device models, and how frame times move the level. A Selector starts at the level the Config gives the Device, steps down when frames run slower than the target and up when they keep well inside it, and holds whatever level the player picks instead of "auto".
//
// Headless packages that only need the quality tier enum without linking NSGo import github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel, which this package re-exports as Level and its helpers.
package quality

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/quality/qualitylevel"
	"github.com/nsgo-dev/nsgo/core"
)

// Level is a quality tier, from Low to High.
type Level = qualitylevel.Level

const (
	// Low is the tier for low-end phones and anything that cannot hold its frame rate higher.
	Low = qualitylevel.Low
	// Medium is the tier for mid-range devices and for hardware the Selector cannot place.
	Medium = qualitylevel.Medium
	// High is the tier for capable desktops, recent phones and tablets.
	High = qualitylevel.High
)

// levelCount is how many levels there are.
const levelCount = int(High) + 1

// Levels returns every level from Low to High.
func Levels() []Level { return qualitylevel.Levels() }

// ParseLevel returns the level named s ("low", "medium" or "high"), ignoring case and surrounding space.
func ParseLevel(s string) (Level, error) { return qualitylevel.ParseLevel(s) }

// SettingAuto is the setting that lets the Selector choose the level from the device and its frame times.
const SettingAuto = qualitylevel.SettingAuto

// NormalizeSetting returns the canonical form of a player's quality setting: "auto" for s empty or "auto", or the name of the level s names, ignoring case and surrounding space. It returns an error for anything else.
func NormalizeSetting(s string) (string, error) { return qualitylevel.NormalizeSetting(s) }

// Preset is what one quality level turns on and how far it scales the game's costs.
type Preset struct {
	// ResolutionScale is the preset's render scale in (0, 1]. Use Scale or ScaleSize for game-owned buffers and Selector.CanvasScale for an NSGo canvas.
	ResolutionScale float32 `yaml:"resolution_scale"`
	// ParticleScale scales particle budgets and burst counts, in (0, 1]. Read it through Particles.
	ParticleScale float32 `yaml:"particle_scale"`
	// AtlasScale is the sprite atlas scale in (0, 1] requested when loading atlases (such as through assets.WithAtlasScale); 0 defaults to 1 (full resolution) when omitted from YAML.
	AtlasScale float32 `yaml:"atlas_scale,omitempty"`
	// Effects turns on effects that only decorate the frame, such as screen flashes, parallax backdrops, post effects and trails.
	Effects bool `yaml:"effects"`
	// Shadows turns on shadow casting, such as lights2d's occluder clipping (lights2d.Scene.DisableShadows is its inverse).
	Shadows bool `yaml:"shadows"`
	// Sampling is how a reduced-resolution canvas is enlarged. It is "smooth" (also the default when omitted) or "nearest" for pixel art.
	Sampling string `yaml:"sampling,omitempty"`
	// SSR optionally overrides whether 3D screen-space reflections are allowed at this tier; when nil, AllowSSR follows Effects (disabled on Low, enabled on Medium and High).
	SSR *bool `yaml:"ssr,omitempty"`
	// AutoExposure optionally overrides whether 3D auto exposure is allowed at this tier; when nil, AllowAutoExposure follows Effects (disabled on Low, enabled on Medium and High).
	AutoExposure *bool `yaml:"auto_exposure,omitempty"`
	// Bloom optionally overrides whether 3D bloom/glow is allowed at this tier; when nil, AllowBloom follows Effects (disabled on Low, enabled on Medium and High).
	Bloom *bool `yaml:"bloom,omitempty"`
}

// AllowSSR reports whether 3D screen-space reflections are allowed under p: *p.SSR when explicitly configured, otherwise p.Effects (false for DefaultPreset(Low), true for Medium and High).
func (p Preset) AllowSSR() bool {
	if p.SSR != nil {
		return *p.SSR
	}
	return p.Effects
}

// AllowAutoExposure reports whether 3D auto exposure is allowed under p: *p.AutoExposure when explicitly configured, otherwise p.Effects (false for DefaultPreset(Low), true for Medium and High).
func (p Preset) AllowAutoExposure() bool {
	if p.AutoExposure != nil {
		return *p.AutoExposure
	}
	return p.Effects
}

// AllowBloom reports whether 3D bloom/glow is allowed under p: *p.Bloom when explicitly configured, otherwise p.Effects (false for DefaultPreset(Low), true for Medium and High).
func (p Preset) AllowBloom() bool {
	if p.Bloom != nil {
		return *p.Bloom
	}
	return p.Effects
}

// DefaultPreset returns the built-in preset for l: Low renders at half resolution with a quarter of the particles, half-scale atlases and no effects or shadows, Medium at three quarters with 60% of the particles, full-scale atlases and effects, and High at full resolution with everything on. It returns the Medium preset for an invalid level.
func DefaultPreset(l Level) Preset {
	switch l {
	case Low:
		return Preset{ResolutionScale: 0.5, ParticleScale: 0.25, AtlasScale: 0.5}
	case High:
		return Preset{ResolutionScale: 1, ParticleScale: 1, AtlasScale: 1, Effects: true, Shadows: true}
	default:
		return Preset{ResolutionScale: 0.75, ParticleScale: 0.6, AtlasScale: 1, Effects: true}
	}
}

// Validate reports an error when a scale is not finite or lies outside (0, 1].
func (p Preset) Validate() error {
	return p.validateAt("")
}

func (p Preset) validateAt(prefix string) error {
	field := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + "." + name
	}
	if !unitScale(p.ResolutionScale) {
		return loaderr.Errorf(field("resolution_scale"), "set resolution_scale to a number in (0, 1] such as 0.75 or 1", "quality: %s %v outside (0, 1]", field("resolution_scale"), p.ResolutionScale)
	}
	if !unitScale(p.ParticleScale) {
		return loaderr.Errorf(field("particle_scale"), "set particle_scale to a number in (0, 1] such as 0.6 or 1", "quality: %s %v outside (0, 1]", field("particle_scale"), p.ParticleScale)
	}
	if p.AtlasScale != 0 && !unitScale(p.AtlasScale) {
		return loaderr.Errorf(field("atlas_scale"), "set atlas_scale to a number in (0, 1] such as 0.5 or 1", "quality: %s %v outside (0, 1]", field("atlas_scale"), p.AtlasScale)
	}
	switch p.Sampling {
	case "", "smooth", "nearest":
	default:
		return loaderr.Errorf(field("sampling"), "set sampling to smooth or nearest", "quality: %s %q is not smooth or nearest", field("sampling"), p.Sampling)
	}
	return nil
}

// Particles returns n scaled by ParticleScale and rounded, at least 1 when n is positive, so it can set a particles.Emitter's MaxParticles (where 0 means the default of 256) or a Burst's count. It returns n unchanged when ParticleScale is not a valid scale, and 0 when n is not positive.
func (p Preset) Particles(n int) int { return scaleCount(n, p.ParticleScale) }

// Scale returns n, a pixel count, scaled by ResolutionScale and rounded, at least 1 when n is positive. It returns n unchanged when ResolutionScale is not a valid scale, and 0 when n is not positive.
func (p Preset) Scale(n int) int { return scaleCount(n, p.ResolutionScale) }

// ScaleSize returns size scaled by ResolutionScale, or size unchanged when ResolutionScale is not a valid scale.
func (p Preset) ScaleSize(size core.Size) core.Size {
	if !unitScale(p.ResolutionScale) {
		return size
	}
	return core.Size{Width: size.Width * core.Points(p.ResolutionScale), Height: size.Height * core.Points(p.ResolutionScale)}
}

func unitScale(v float32) bool {
	return v > 0 && v <= 1
}

func scaleCount(n int, scale float32) int {
	if n <= 0 {
		return 0
	}
	if !unitScale(scale) {
		return n
	}
	return max(1, int(math.Round(float64(n)*float64(scale))))
}

package sound

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

const (
	// DefaultSpeedOfSound is the default speed of sound in world units per second (343 m/s in dry air at 20°C),
	// used when a listener's SpeedOfSound is <= 0 or non-finite.
	DefaultSpeedOfSound float32 = 343

	// MinDopplerRatio is the lower clamp on Doppler pitch scaling (-1 octave).
	// The final voice playback rate (base rate multiplied by the Doppler ratio) is clamped
	// separately to audio.Voice.Rate's [0.25, 4.0] bounds.
	MinDopplerRatio float32 = 0.5

	// MaxDopplerRatio is the upper clamp on Doppler pitch scaling (+1 octave).
	// The final voice playback rate (base rate multiplied by the Doppler ratio) is clamped
	// separately to audio.Voice.Rate's [0.25, 4.0] bounds.
	MaxDopplerRatio float32 = 2.0

	// minVoiceRate and maxVoiceRate mirror NSGo's audio.Voice.Rate bounds
	// (internal/driver.MinSoundRate and internal/driver.MaxSoundRate in github.com/nsgo-dev/nsgo,
	// which are not exported by package audio; tracked in https://github.com/nsgo-dev/nsgo/issues/5516).
	minVoiceRate float32 = 0.25
	maxVoiceRate float32 = 4.0

	// fullBandwidthHz is the upper frequency threshold for distance low-pass interpolation (20 kHz).
	fullBandwidthHz = 20000.0
)

// DopplerFactor3D computes the clamped Doppler pitch ratio in [MinDopplerRatio, MaxDopplerRatio]
// for a 3D source at sourcePos moving at sourceVel relative to a listener at listenerPos moving
// at listenerVel. A speedOfSound <= 0 or non-finite uses DefaultSpeedOfSound; a scale <= 0 or
// non-finite defaults to 1. Non-finite coordinates, zero distance, or supersonic approaching speeds
// are guarded so the returned ratio is always finite and clamped.
func DopplerFactor3D(listenerPos, listenerVel, sourcePos, sourceVel Vec3, speedOfSound, scale float32) float32 {
	dx := float64(sourcePos.X) - float64(listenerPos.X)
	dy := float64(sourcePos.Y) - float64(listenerPos.Y)
	dz := float64(sourcePos.Z) - float64(listenerPos.Z)
	lvx, lvy, lvz := sanitizeVec3(listenerVel)
	svx, svy, svz := sanitizeVec3(sourceVel)
	return dopplerRatio(dx, dy, dz, lvx, lvy, lvz, svx, svy, svz, float64(speedOfSound), float64(scale))
}

// DopplerFactor2D computes the clamped Doppler pitch ratio in [MinDopplerRatio, MaxDopplerRatio]
// for a 2D source at sourcePos moving at sourceVel relative to a listener at listenerPos moving
// at listenerVel. A speedOfSound <= 0 or non-finite uses DefaultSpeedOfSound; a scale <= 0 or
// non-finite defaults to 1.
func DopplerFactor2D(listenerPos, listenerVel, sourcePos, sourceVel math2d.Vec2, speedOfSound, scale float32) float32 {
	dx := float64(sourcePos.X) - float64(listenerPos.X)
	dy := float64(sourcePos.Y) - float64(listenerPos.Y)
	lvx, lvy := sanitizeVec2(listenerVel)
	svx, svy := sanitizeVec2(sourceVel)
	return dopplerRatio(dx, dy, 0, lvx, lvy, 0, svx, svy, 0, float64(speedOfSound), float64(scale))
}

func sanitizeVec3(v Vec3) (x, y, z float64) {
	x, y, z = float64(v.X), float64(v.Y), float64(v.Z)
	if math.IsNaN(x) || math.IsInf(x, 0) ||
		math.IsNaN(y) || math.IsInf(y, 0) ||
		math.IsNaN(z) || math.IsInf(z, 0) {
		return 0, 0, 0
	}
	return x, y, z
}

func sanitizeVec2(v math2d.Vec2) (x, y float64) {
	x, y = float64(v.X), float64(v.Y)
	if math.IsNaN(x) || math.IsInf(x, 0) ||
		math.IsNaN(y) || math.IsInf(y, 0) {
		return 0, 0
	}
	return x, y
}

func dopplerRatio(dx, dy, dz, lvx, lvy, lvz, svx, svy, svz, c, scale float64) float32 {
	if math.IsNaN(dx) || math.IsNaN(dy) || math.IsNaN(dz) ||
		math.IsInf(dx, 0) || math.IsInf(dy, 0) || math.IsInf(dz, 0) {
		return 1
	}
	dir, ok := norm3(dx, dy, dz)
	if !ok {
		return 1
	}
	if !(c > 0) || math.IsNaN(c) || math.IsInf(c, 0) {
		c = float64(DefaultSpeedOfSound)
	}
	if !(scale > 0) || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	// Unit vector dir points from listener to source.
	// vL > 0 when listener moves toward source; vS > 0 when source moves away from listener.
	vL := (lvx*dir.x + lvy*dir.y + lvz*dir.z) * scale
	vS := (svx*dir.x + svy*dir.y + svz*dir.z) * scale
	if math.IsNaN(vL) || math.IsInf(vL, 0) || math.IsNaN(vS) || math.IsInf(vS, 0) {
		return 1
	}
	if vL == vS {
		return 1
	}
	num := c + vL
	den := c + vS
	switch {
	case den <= 0 && num > 0:
		return MaxDopplerRatio
	case num <= 0 && den > 0:
		return MinDopplerRatio
	case num <= 0 && den <= 0:
		if vL > vS {
			return MaxDopplerRatio
		}
		return MinDopplerRatio
	}
	ratio := num / den
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) {
		return 1
	}
	return float32(min(max(ratio, float64(MinDopplerRatio)), float64(MaxDopplerRatio)))
}

// voiceRate normalizes a voice's playback rate to [0.25, 4.0], matching NSGo audio.Voice.Rate,
// with <= 0 or non-finite defaulting to 1.
func voiceRate(r float32) float32 {
	if !(r > 0) || r != r || math.IsInf(float64(r), 0) {
		return 1
	}
	return min(max(r, minVoiceRate), maxVoiceRate)
}

// effectiveDopplerScale resolves an optional per-source override against the listener's DopplerScale.
func effectiveDopplerScale(listenerScale, sourceScale float32) float32 {
	if sourceScale > 0 && !math.IsNaN(float64(sourceScale)) && !math.IsInf(float64(sourceScale), 0) {
		return sourceScale
	}
	if listenerScale > 0 && !math.IsNaN(float64(listenerScale)) && !math.IsInf(float64(listenerScale), 0) {
		return listenerScale
	}
	return 1
}

// DistanceCutoffHz returns the distance low-pass filter cutoff frequency in hertz for a source at
// distance between near and far, interpolating logarithmically from 20 kHz at near down to
// farCutoffHz at far and beyond. It returns 0 (filter bypassed) when farCutoffHz <= 0 or non-finite,
// when farCutoffHz >= 20000, when distance attenuation is off (far <= near), or when distance <= near.
func DistanceCutoffHz(distance, near, far, farCutoffHz float32) float32 {
	fc := float64(farCutoffHz)
	if !(fc > 0) || math.IsNaN(fc) || math.IsInf(fc, 0) || fc >= fullBandwidthHz {
		return 0
	}
	n := float64(near)
	if !(n > 0) || math.IsNaN(n) {
		n = 0
	}
	f := float64(far)
	if !(f > n) || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	d := float64(distance)
	if math.IsNaN(d) {
		return float32(fc)
	}
	if d <= n {
		return 0
	}
	if d >= f || math.IsInf(d, 1) {
		return float32(fc)
	}
	t := (d - n) / (f - n)
	cutoff := fullBandwidthHz * math.Pow(fc/fullBandwidthHz, t)
	if math.IsNaN(cutoff) || math.IsInf(cutoff, 0) {
		return float32(fc)
	}
	return float32(min(max(cutoff, fc), fullBandwidthHz))
}

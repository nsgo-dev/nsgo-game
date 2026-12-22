package particles

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
)

// CurveEase selects how a curve interpolates across the segment starting at a stop.
type CurveEase uint8

const (
	// EaseLinear interpolates linearly between this stop and the next (default).
	EaseLinear CurveEase = iota
	// EaseStep holds this stop's value until the next stop's T is reached.
	EaseStep
	// EaseSmooth applies cubic Hermite smoothstep (3u² - 2u³) across the segment.
	EaseSmooth
	// EaseIn applies quadratic ease-in (u²) across the segment.
	EaseIn
	// EaseOut applies quadratic ease-out (1 - (1-u)²) across the segment.
	EaseOut
)

// String returns the canonical string name of the curve easing mode.
func (e CurveEase) String() string {
	switch e {
	case EaseStep:
		return "step"
	case EaseSmooth:
		return "smooth"
	case EaseIn:
		return "easeIn"
	case EaseOut:
		return "easeOut"
	default:
		return "linear"
	}
}

func parseCurveEase(s string) (CurveEase, error) {
	switch s {
	case "", "linear":
		return EaseLinear, nil
	case "step":
		return EaseStep, nil
	case "smooth":
		return EaseSmooth, nil
	case "easeIn":
		return EaseIn, nil
	case "easeOut":
		return EaseOut, nil
	default:
		return EaseLinear, fmt.Errorf("particles: unknown curve ease %q", s)
	}
}

func curveEaseDocName(e CurveEase) (string, error) {
	switch e {
	case EaseLinear:
		return "", nil
	case EaseStep:
		return "step", nil
	case EaseSmooth:
		return "smooth", nil
	case EaseIn:
		return "easeIn", nil
	case EaseOut:
		return "easeOut", nil
	default:
		return "", fmt.Errorf("particles: unknown curve ease %d", e)
	}
}

func applyCurveEase(e CurveEase, u float32) float32 {
	switch e {
	case EaseStep:
		if u >= 1 {
			return 1
		}
		return 0
	case EaseSmooth:
		return u * u * (3 - 2*u)
	case EaseIn:
		return u * u
	case EaseOut:
		inv := 1 - u
		return 1 - inv*inv
	default:
		return u
	}
}

// FloatStop is one control point on a FloatCurve at normalized particle age T in [0, 1].
type FloatStop struct {
	T     float32
	Value float32
	// Ease selects how the segment starting at this stop interpolates toward the next stop (EaseLinear by default).
	Ease CurveEase
}

// FloatCurve maps a particle's normalized age in [0, 1] to a float32 by interpolation between stops ordered by T.
// An empty curve returns 1 at any age.
type FloatCurve []FloatStop

// Curve is an alias for FloatCurve.
type Curve = FloatCurve

// At returns the curve's value at normalized age t, clamped to [0, 1].
func (c FloatCurve) At(t float32) float32 {
	if len(c) == 0 {
		return 1
	}
	t = clamp01(t)
	if len(c) == 1 || t <= c[0].T {
		return c[0].Value
	}
	last := c[len(c)-1]
	if t >= last.T {
		return last.Value
	}
	for i := 1; i < len(c); i++ {
		if t <= c[i].T {
			a, b := c[i-1], c[i]
			span := b.T - a.T
			if span <= 0 {
				return b.Value
			}
			u := (t - a.T) / span
			if a.Ease != EaseLinear {
				u = applyCurveEase(a.Ease, u)
			}
			return a.Value + (b.Value-a.Value)*u
		}
	}
	return last.Value
}

// ColorStop is one control point on a ColorCurve at normalized particle age T in [0, 1].
type ColorStop struct {
	T     float32
	Color core.Color
	// Ease selects how the segment starting at this stop interpolates toward the next stop (EaseLinear by default).
	Ease CurveEase
}

// ColorCurve maps a particle's normalized age in [0, 1] to a core.Color by RGBA interpolation between stops ordered by T.
// An empty curve returns opaque white (0xffffffff).
type ColorCurve []ColorStop

// At returns the curve's color at normalized age t, clamped to [0, 1].
func (c ColorCurve) At(t float32) core.Color {
	if len(c) == 0 {
		return core.RGB(0xffffff)
	}
	t = clamp01(t)
	if len(c) == 1 || t <= c[0].T {
		return c[0].Color
	}
	last := c[len(c)-1]
	if t >= last.T {
		return last.Color
	}
	for i := 1; i < len(c); i++ {
		if t <= c[i].T {
			a, b := c[i-1], c[i]
			span := b.T - a.T
			if span <= 0 {
				return b.Color
			}
			u := (t - a.T) / span
			if a.Ease != EaseLinear {
				u = applyCurveEase(a.Ease, u)
			}
			return lerpColor(a.Color, b.Color, u)
		}
	}
	return last.Color
}

func lerpColor(a, b core.Color, t float32) core.Color {
	ar, ag, ab, aa := unpackColor(a)
	br, bg, bb, ba := unpackColor(b)
	r := clampByte(ar + (br-ar)*t)
	g := clampByte(ag + (bg-ag)*t)
	bl := clampByte(ab + (bb-ab)*t)
	al := clampByte(aa + (ba-aa)*t)
	return core.Color(r<<24 | g<<16 | bl<<8 | al)
}

func unpackColor(c core.Color) (r, g, b, a float32) {
	return float32(c >> 24 & 0xff),
		float32(c >> 16 & 0xff),
		float32(c >> 8 & 0xff),
		float32(c & 0xff)
}

func clampByte(v float32) uint32 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint32(v + 0.5)
}

func clamp01(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

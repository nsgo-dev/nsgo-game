package camera

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource/interp"
)

// BlendStyle selects the easing curve used when transitioning between virtual cameras.
type BlendStyle uint8

const (
	// BlendCut cuts immediately in zero time; it is the zero value of BlendStyle (use DefaultBlend or set Style explicitly for timed blends).
	BlendCut BlendStyle = iota
	// BlendLinear interpolates at a constant rate.
	BlendLinear
	// BlendSmooth eases in and out with a cubic Hermite smoothstep.
	BlendSmooth
	// BlendEaseIn starts slowly and accelerates into the target camera.
	BlendEaseIn
	// BlendEaseOut starts quickly and decelerates onto the target camera.
	BlendEaseOut
	// BlendEaseInOut accelerates for the first half and decelerates for the second half.
	BlendEaseInOut
)

// String returns the canonical name of s.
func (s BlendStyle) String() string {
	switch s {
	case BlendCut:
		return "cut"
	case BlendLinear:
		return "linear"
	case BlendSmooth:
		return "smooth"
	case BlendEaseIn:
		return "ease_in"
	case BlendEaseOut:
		return "ease_out"
	case BlendEaseInOut:
		return "ease_in_out"
	default:
		return "unknown"
	}
}

// BlendCurve is a keyed easing curve a BlendDef samples across its key span, such as a *resource.Curve.
type BlendCurve interface {
	// Eval returns the curve's value at time t.
	Eval(t float32) float32
	// KeySpan returns the times of the first and last keys; ok is false when the curve has no keys.
	KeySpan() (start, end float32, ok bool)
}

// BlendDef defines how the Director transitions from one virtual camera to another.
//
// Evaluation precedence for a positive Duration:
//  1. Curve, if it has keys (sampled across its key time span for progress u in [0, 1]).
//  2. Interp, if non-empty (using interp.Interp.Eval; resource.Interp is the same type).
//  3. Style (BlendLinear, BlendSmooth, BlendEaseIn, BlendEaseOut, BlendEaseInOut; BlendCut cuts immediately).
//
// A nil Curve, including a nil *resource.Curve, or one without keys counts as absent. When Duration <= 0 or Style == BlendCut (with no Curve and empty Interp), the transition is an instant cut.
type BlendDef struct {
	Duration time.Duration
	Style    BlendStyle
	Interp   interp.Interp
	Curve    BlendCurve
}

// DefaultBlend returns a smooth 300ms ease-in-out blend definition.
func DefaultBlend() BlendDef {
	return BlendDef{
		Duration: 300 * time.Millisecond,
		Style:    BlendEaseInOut,
	}
}

// IsCut reports whether b transitions immediately in zero time.
func (b BlendDef) IsCut() bool {
	if b.Duration <= 0 {
		return true
	}
	if b.Style != BlendCut || b.Interp != "" {
		return false
	}
	_, _, ok := b.curveSpan()
	return !ok
}

// curveSpan returns the Curve's key span; ok is false when Curve is nil, holds a nil pointer, or has no keys.
func (b BlendDef) curveSpan() (t0, t1 float32, ok bool) {
	if b.Curve == nil {
		return 0, 0, false
	}
	return b.Curve.KeySpan()
}

// Eval evaluates b at normalized linear progress t in [0, 1].
func (b BlendDef) Eval(t float64) float64 {
	if math.IsNaN(t) || t <= 0 {
		return 0
	}
	if t >= 1 || b.IsCut() {
		return 1
	}
	if start, end, ok := b.curveSpan(); ok {
		t0, t1 := float64(start), float64(end)
		sampleT := t
		if t1 > t0 {
			sampleT = t0 + (t1-t0)*t
		}
		v := float64(b.Curve.Eval(float32(sampleT)))
		if !isFinite64(v) {
			return t
		}
		return v
	}
	if b.Interp != "" {
		v := b.Interp.Eval(t)
		if !isFinite64(v) {
			return t
		}
		return v
	}
	switch b.Style {
	case BlendLinear:
		return t
	case BlendSmooth:
		return t * t * (3 - 2*t)
	case BlendEaseIn:
		return interp.CubicIn.Eval(t)
	case BlendEaseOut:
		return interp.CubicOut.Eval(t)
	case BlendEaseInOut:
		return interp.CubicInOut.Eval(t)
	default:
		return t
	}
}

// BlendOverride overrides the blend used when transitioning between a specific pair of virtual cameras.
//
// Both From/To pointers and FromName/ToName strings are supported; leaving one side nil/empty matches any source or destination camera.
type BlendOverride struct {
	From     *VirtualCamera
	To       *VirtualCamera
	FromName string
	ToName   string
	Blend    BlendDef
}

package camera

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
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

// BlendDef defines how the Director transitions from one virtual camera to another.
//
// Evaluation precedence for a positive Duration:
//  1. Curve, if non-nil (sampled across its key time span for progress u in [0, 1]).
//  2. Interp, if non-empty (using resource.Interp.Eval).
//  3. Style (BlendLinear, BlendSmooth, BlendEaseIn, BlendEaseOut, BlendEaseInOut; BlendCut cuts immediately).
//
// When Duration <= 0 or Style == BlendCut (with nil Curve and empty Interp), the transition is an instant cut.
type BlendDef struct {
	Duration time.Duration
	Style    BlendStyle
	Interp   resource.Interp
	Curve    *resource.Curve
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
	return b.Style == BlendCut && b.Interp == "" && b.Curve == nil
}

// Eval evaluates b at normalized linear progress t in [0, 1].
func (b BlendDef) Eval(t float64) float64 {
	if math.IsNaN(t) || t <= 0 {
		return 0
	}
	if t >= 1 || b.IsCut() {
		return 1
	}
	if b.Curve != nil && len(b.Curve.Keys) > 0 {
		keys := b.Curve.Keys
		t0 := float64(keys[0].Time)
		t1 := float64(keys[len(keys)-1].Time)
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
		return resource.InterpCubicIn.Eval(t)
	case BlendEaseOut:
		return resource.InterpCubicOut.Eval(t)
	case BlendEaseInOut:
		return resource.InterpCubicInOut.Eval(t)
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

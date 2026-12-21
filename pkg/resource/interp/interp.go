// Package interp is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package interp defines the engine's named easings: the interpolation modes a resource key uses to move to the next key, and their evaluation on [0, 1]. It imports only the standard library, so runtime packages such as pkg/camera can name an easing without linking the resource hub. Package github.com/nsgo-dev/nsgo-game/pkg/resource re-exports Interp as an alias and every mode as an InterpXxx constant.
package interp

import (
	"math"
	"slices"
)

// Interp is how a key's value moves to the next key's.
type Interp string

const (
	// Linear moves in a straight line; it is the default when a key leaves interp empty.
	Linear Interp = "linear"
	// Step holds the key's value until the next key.
	Step Interp = "step"
	// Smooth eases in and out with a smoothstep.
	Smooth Interp = "smooth"
	// Bezier moves along a cubic Bezier segment shaped by this key's Out handle and the next key's In handle.
	Bezier Interp = "bezier"

	// SineIn starts slowly and accelerates along a quarter sine wave.
	SineIn Interp = "sine_in"
	// SineOut decelerates smoothly along a quarter sine wave.
	SineOut Interp = "sine_out"
	// SineInOut eases in and out along a half sine wave.
	SineInOut Interp = "sine_in_out"

	// QuadIn accelerates quadratically from zero velocity.
	QuadIn Interp = "quad_in"
	// QuadOut decelerates quadratically to zero velocity.
	QuadOut Interp = "quad_out"
	// QuadInOut accelerates quadratically for the first half and decelerates for the second.
	QuadInOut Interp = "quad_in_out"

	// CubicIn accelerates cubically from zero velocity.
	CubicIn Interp = "cubic_in"
	// CubicOut decelerates cubically to zero velocity.
	CubicOut Interp = "cubic_out"
	// CubicInOut accelerates cubically for the first half and decelerates for the second.
	CubicInOut Interp = "cubic_in_out"

	// QuartIn accelerates with the fourth power from zero velocity.
	QuartIn Interp = "quart_in"
	// QuartOut decelerates with the fourth power to zero velocity.
	QuartOut Interp = "quart_out"
	// QuartInOut accelerates with the fourth power for the first half and decelerates for the second.
	QuartInOut Interp = "quart_in_out"

	// QuintIn accelerates with the fifth power from zero velocity.
	QuintIn Interp = "quint_in"
	// QuintOut decelerates with the fifth power to zero velocity.
	QuintOut Interp = "quint_out"
	// QuintInOut accelerates with the fifth power for the first half and decelerates for the second.
	QuintInOut Interp = "quint_in_out"

	// ExpoIn stays near the start and accelerates sharply near the end.
	ExpoIn Interp = "expo_in"
	// ExpoOut shoots out quickly and settles exponentially at the target.
	ExpoOut Interp = "expo_out"
	// ExpoInOut accelerates and decelerates exponentially around the midpoint.
	ExpoInOut Interp = "expo_in_out"

	// CircIn starts slowly along a quarter circle and accelerates steeply into the target.
	CircIn Interp = "circ_in"
	// CircOut leaves steeply along a quarter circle and flattens onto the target.
	CircOut Interp = "circ_out"
	// CircInOut follows a quarter circle in for the first half and out for the second.
	CircInOut Interp = "circ_in_out"

	// BackIn pulls slightly past the start before accelerating toward the target.
	BackIn Interp = "back_in"
	// BackOut overshoots the target slightly and settles back onto it.
	BackOut Interp = "back_out"
	// BackInOut pulls back at the start and overshoots at the end.
	BackInOut Interp = "back_in_out"

	// BounceIn bounces away from the start before accelerating into the target.
	BounceIn Interp = "bounce_in"
	// BounceOut bounces off the target until settling onto it.
	BounceOut Interp = "bounce_out"
	// BounceInOut bounces at both the start and the end.
	BounceInOut Interp = "bounce_in_out"

	// ElasticIn oscillates with growing amplitude before snapping toward the target.
	ElasticIn Interp = "elastic_in"
	// ElasticOut overshoots the target and oscillates with decaying amplitude onto it.
	ElasticOut Interp = "elastic_out"
	// ElasticInOut oscillates elastically at both the start and the end.
	ElasticInOut Interp = "elastic_in_out"
)

var allInterps = []Interp{
	Linear,
	Smooth,
	Step,
	Bezier,
	SineIn,
	SineOut,
	SineInOut,
	QuadIn,
	QuadOut,
	QuadInOut,
	CubicIn,
	CubicOut,
	CubicInOut,
	QuartIn,
	QuartOut,
	QuartInOut,
	QuintIn,
	QuintOut,
	QuintInOut,
	ExpoIn,
	ExpoOut,
	ExpoInOut,
	CircIn,
	CircOut,
	CircInOut,
	BackIn,
	BackOut,
	BackInOut,
	BounceIn,
	BounceOut,
	BounceInOut,
	ElasticIn,
	ElasticOut,
	ElasticInOut,
}

// Interps returns every supported key interpolation mode in canonical display order.
func Interps() []Interp {
	return slices.Clone(allInterps)
}

// Valid reports whether i is one of the recognized interpolation modes (not empty).
func (i Interp) Valid() bool {
	switch i {
	case Linear, Step, Smooth, Bezier,
		SineIn, SineOut, SineInOut,
		QuadIn, QuadOut, QuadInOut,
		CubicIn, CubicOut, CubicInOut,
		QuartIn, QuartOut, QuartInOut,
		QuintIn, QuintOut, QuintInOut,
		ExpoIn, ExpoOut, ExpoInOut,
		CircIn, CircOut, CircInOut,
		BackIn, BackOut, BackInOut,
		BounceIn, BounceOut, BounceInOut,
		ElasticIn, ElasticOut, ElasticInOut:
		return true
	default:
		return false
	}
}

// Eases reports whether i is a recognized mode that Eval evaluates on its own: every Valid mode but Bezier, whose shape comes from a key pair's handles. A curve named without keys, such as a camera blend's, takes only these.
func (i Interp) Eases() bool {
	return i != Bezier && i.Valid()
}

const (
	backS     = 1.70158
	elasticC4 = 2 * math.Pi / 3
)

// Eval evaluates i at normalized segment progress t in [0, 1], pinning endpoints exactly so Eval(0) == 0 and Eval(1) == 1 (including for Step, which holds 0 for t < 1 and steps to 1 at t >= 1). An empty or unrecognized i evaluates as Linear.
func (i Interp) Eval(t float64) float64 {
	if t <= 0 || math.IsNaN(t) {
		return 0
	}
	if t >= 1 {
		return 1
	}
	switch i {
	case Step:
		return 0
	case Smooth:
		return t * t * (3 - 2*t)
	case SineIn:
		return evalSineIn(t)
	case SineOut:
		return 1 - evalSineIn(1-t)
	case SineInOut:
		return evalInOut(t, evalSineIn, func(u float64) float64 { return 1 - evalSineIn(1-u) })
	case QuadIn:
		return evalQuadIn(t)
	case QuadOut:
		return 1 - evalQuadIn(1-t)
	case QuadInOut:
		return evalInOut(t, evalQuadIn, func(u float64) float64 { return 1 - evalQuadIn(1-u) })
	case CubicIn:
		return evalCubicIn(t)
	case CubicOut:
		return 1 - evalCubicIn(1-t)
	case CubicInOut:
		return evalInOut(t, evalCubicIn, func(u float64) float64 { return 1 - evalCubicIn(1-u) })
	case QuartIn:
		return evalQuartIn(t)
	case QuartOut:
		return 1 - evalQuartIn(1-t)
	case QuartInOut:
		return evalInOut(t, evalQuartIn, func(u float64) float64 { return 1 - evalQuartIn(1-u) })
	case QuintIn:
		return evalQuintIn(t)
	case QuintOut:
		return 1 - evalQuintIn(1-t)
	case QuintInOut:
		return evalInOut(t, evalQuintIn, func(u float64) float64 { return 1 - evalQuintIn(1-u) })
	case ExpoIn:
		return evalExpoIn(t)
	case ExpoOut:
		return evalExpoOut(t)
	case ExpoInOut:
		return evalInOut(t, evalExpoIn, evalExpoOut)
	case CircIn:
		return evalCircIn(t)
	case CircOut:
		return 1 - evalCircIn(1-t)
	case CircInOut:
		return evalInOut(t, evalCircIn, func(u float64) float64 { return 1 - evalCircIn(1-u) })
	case BackIn:
		return t * t * ((backS+1)*t - backS)
	case BackOut:
		u := t - 1
		return 1 + u*u*((backS+1)*u+backS)
	case BackInOut:
		const c2 = backS * 1.525
		if t < 0.5 {
			x := 2 * t
			return 0.5 * x * x * ((c2+1)*x - c2)
		}
		x := 2*t - 2
		return 0.5*x*x*((c2+1)*x+c2) + 1
	case BounceIn:
		return evalBounceIn(t)
	case BounceOut:
		return evalBounceOut(t)
	case BounceInOut:
		return evalInOut(t, evalBounceIn, evalBounceOut)
	case ElasticIn:
		return evalElasticIn(t)
	case ElasticOut:
		return evalElasticOut(t)
	case ElasticInOut:
		return evalInOut(t, evalElasticIn, evalElasticOut)
	default:
		return t
	}
}

func evalInOut(t float64, in, out func(float64) float64) float64 {
	if t < 0.5 {
		return 0.5 * in(2*t)
	}
	return 0.5 + 0.5*out(2*t-1)
}

func evalSineIn(t float64) float64  { return 1 - math.Cos(t*math.Pi/2) }
func evalQuadIn(t float64) float64  { return t * t }
func evalCubicIn(t float64) float64 { return t * t * t }
func evalQuartIn(t float64) float64 { return t * t * t * t }
func evalQuintIn(t float64) float64 { return t * t * t * t * t }
func evalCircIn(t float64) float64  { return 1 - math.Sqrt(max(0, 1-t*t)) }
func evalExpoIn(t float64) float64 {
	if t <= 0 {
		return 0
	}
	return math.Pow(2, 10*(t-1))
}
func evalExpoOut(t float64) float64 {
	if t >= 1 {
		return 1
	}
	return 1 - math.Pow(2, -10*t)
}
func evalBounceOut(t float64) float64 {
	const n1 = 7.5625
	const d1 = 2.75
	switch {
	case t < 1/d1:
		return n1 * t * t
	case t < 2/d1:
		t -= 1.5 / d1
		return n1*t*t + 0.75
	case t < 2.5/d1:
		t -= 2.25 / d1
		return n1*t*t + 0.9375
	default:
		t -= 2.625 / d1
		return n1*t*t + 0.984375
	}
}
func evalBounceIn(t float64) float64 { return 1 - evalBounceOut(1-t) }
func evalElasticIn(t float64) float64 {
	if t <= 0 || t >= 1 {
		return t
	}
	return -math.Pow(2, 10*(t-1)) * math.Sin((10*t-10.75)*elasticC4)
}
func evalElasticOut(t float64) float64 {
	if t <= 0 || t >= 1 {
		return t
	}
	return math.Pow(2, -10*t)*math.Sin((10*t-0.75)*elasticC4) + 1
}

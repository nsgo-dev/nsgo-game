package scenemodel

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// glbAnimationExtras returns the extras of animation ai: its Extras with its Events sorted by time set as "nsgo_events", or nil when it has neither; an event with a non-finite or negative time or duration or an empty name is an error.
func glbAnimationExtras(ai int, anim *GLBAnimation) (json.RawMessage, error) {
	if len(anim.Events) == 0 {
		if !writesExtras(anim.Extras) {
			return nil, nil
		}
		return exportExtras(fmt.Sprintf("animation %d (%q)", ai, anim.Name), anim.Extras, nil)
	}
	events := slices.Clone(anim.Events)
	for i, ev := range events {
		if err := encodeFiniteFloat32("event time", ev.Time); err != nil {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q): %w", ai, anim.Name, i, ev.Name, err)
		}
		if ev.Time < 0 {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q) time %g must be non-negative", ai, anim.Name, i, ev.Name, ev.Time)
		}
		if err := encodeFiniteFloat32("event duration", ev.Duration); err != nil {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q): %w", ai, anim.Name, i, ev.Name, err)
		}
		if ev.Duration < 0 {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d (%q) duration %g must be non-negative", ai, anim.Name, i, ev.Name, ev.Duration)
		}
		if ev.Name == "" {
			return nil, fmt.Errorf("scenemodel: animation %d (%q) event %d has no name", ai, anim.Name, i)
		}
	}
	anim3d.SortClipEvents(events)
	generated := struct {
		Events []anim3d.ClipEvent `json:"nsgo_events"`
	}{events}
	if writesExtras(anim.Extras) {
		return exportExtras(fmt.Sprintf("animation %d (%q)", ai, anim.Name), anim.Extras, generated)
	}
	data, err := json.Marshal(generated)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: animation %d (%q) events: %w", ai, anim.Name, err)
	}
	return data, nil
}

// validateGLBAnimationTimes checks that every channel and pointer of animation ai has key times, its own or the clip's, and that the clip's are finite, non-negative and strictly increasing.
func validateGLBAnimationTimes(ai int, anim *GLBAnimation) error {
	if len(anim.Times) == 0 {
		if slices.ContainsFunc(anim.Channels, func(ch GLBChannel) bool { return len(ch.Times) == 0 }) ||
			slices.ContainsFunc(anim.Pointers, func(p GLBPointerChannel) bool { return len(p.Times) == 0 }) {
			return fmt.Errorf("scenemodel: animation %d (%q) has channels but no sample times", ai, anim.Name)
		}
		return nil
	}
	if err := validateGLBTimes(anim.Times); err != nil {
		return fmt.Errorf("scenemodel: animation %d (%q) %w", ai, anim.Name, err)
	}
	return nil
}

// validateGLBTimes checks that times are finite, non-negative and strictly increasing.
func validateGLBTimes(times []float32) error {
	for k, ts := range times {
		if err := encodeFiniteFloat32("animation time", ts); err != nil {
			return fmt.Errorf("time %d: %w", k, err)
		}
		if ts < 0 {
			return fmt.Errorf("time %d (%g) must be non-negative", k, ts)
		}
		if k > 0 && ts <= times[k-1] {
			return fmt.Errorf("times must be strictly increasing at index %d (%g <= %g)", k, ts, times[k-1])
		}
	}
	return nil
}

// glbKeyTimes returns the key times of a channel or pointer track of anim: own when it is non-empty, else the clip's.
func glbKeyTimes(anim *GLBAnimation, own []float32) []float32 {
	if len(own) > 0 {
		return own
	}
	return anim.Times
}

// glbValuesPerKey returns how many output elements a sampler with interp holds per key time: an in-tangent, a value and an out-tangent for CUBICSPLINE, one value otherwise.
func glbValuesPerKey(interp gltf.Interpolation) int {
	if interp == gltf.InterpolationCubicSpline {
		return 3
	}
	return 1
}

// glbSamplerInterpolation returns the glTF sampler interpolation ExportGLB writes for interp, LINEAR when it is empty.
func glbSamplerInterpolation(interp gltf.Interpolation) string {
	if interp == "" {
		return string(gltf.InterpolationLinear)
	}
	return string(interp)
}

// validateGLBTrackKeys checks the own times of a channel or pointer track, when set, and that interp is empty, LINEAR, STEP or CUBICSPLINE, the last with at least two of the keys times the track uses.
func validateGLBTrackKeys(own, times []float32, interp gltf.Interpolation) error {
	if len(own) > 0 {
		if err := validateGLBTimes(own); err != nil {
			return err
		}
	}
	switch interp {
	case "", gltf.InterpolationLinear, gltf.InterpolationStep:
	case gltf.InterpolationCubicSpline:
		if len(times) < 2 {
			return fmt.Errorf("interpolation CUBICSPLINE needs at least two key times, got %d", len(times))
		}
	default:
		return fmt.Errorf("unsupported interpolation %q, want LINEAR, STEP or CUBICSPLINE", interp)
	}
	return nil
}

// glbKeyCountError reports a channel whose kind samples number got instead of one per key time, three per key time with CUBICSPLINE.
func glbKeyCountError(ai int, anim *GLBAnimation, ci int, kind string, got, times int, interp gltf.Interpolation) error {
	if n := glbValuesPerKey(interp); n > 1 {
		return fmt.Errorf("scenemodel: animation %d (%q) channel %d %s count %d != %d (%d per each of %d times with %s)", ai, anim.Name, ci, kind, got, n*times, n, times, interp)
	}
	return fmt.Errorf("scenemodel: animation %d (%q) channel %d %s count %d != %d times", ai, anim.Name, ci, kind, got, times)
}

// validateGLBChannel checks that channel ci of animation ai has a supported path and interpolation, valid own times when set, and one finite sample per key time on that path (three with CUBICSPLINE), and no zero-length rotation value.
func validateGLBChannel(ai int, anim *GLBAnimation, ci int, ch *GLBChannel) error {
	times := glbKeyTimes(anim, ch.Times)
	if err := validateGLBTrackKeys(ch.Times, times, ch.Interpolation); err != nil {
		return fmt.Errorf("scenemodel: animation %d (%q) channel %d %w", ai, anim.Name, ci, err)
	}
	perKey := glbValuesPerKey(ch.Interpolation)
	keys := perKey * len(times)
	switch ch.Path {
	case GLBPathTranslation:
		if len(ch.Translations) != keys {
			return glbKeyCountError(ai, anim, ci, "translation", len(ch.Translations), len(times), ch.Interpolation)
		}
		for k, v := range ch.Translations {
			if err := encodeFiniteVec3("translation", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathRotation:
		if len(ch.Rotations) != keys {
			return glbKeyCountError(ai, anim, ci, "rotation", len(ch.Rotations), len(times), ch.Interpolation)
		}
		for k, q := range ch.Rotations {
			if err := encodeFiniteQuat("rotation", q); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
			// A CUBICSPLINE key's tangents, before and after its value, may be zero.
			if (perKey == 1 || k%perKey == 1) && q.LenSq() < 1e-12 {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: zero-length rotation quaternion", ai, anim.Name, ci, k)
			}
		}
	case GLBPathScale:
		if len(ch.Scales) != keys {
			return glbKeyCountError(ai, anim, ci, "scale", len(ch.Scales), len(times), ch.Interpolation)
		}
		for k, v := range ch.Scales {
			if err := encodeFiniteVec3("scale", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathWeights:
		if len(ch.Weights) != keys {
			return glbKeyCountError(ai, anim, ci, "weights", len(ch.Weights), len(times), ch.Interpolation)
		}
		for k, ws := range ch.Weights {
			if len(ws) == 0 || len(ws) != len(ch.Weights[0]) {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d has %d weights, want the same non-zero count at every key", ai, anim.Name, ci, k, len(ws))
			}
			for wi, w := range ws {
				if err := encodeFiniteFloat32("weight", w); err != nil {
					return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d weight %d: %w", ai, anim.Name, ci, k, wi, err)
				}
			}
		}
	default:
		return fmt.Errorf("scenemodel: animation %d (%q) channel %d has unsupported path %q", ai, anim.Name, ci, ch.Path)
	}
	return nil
}

func unitQuatPreserveSign(q math3d.Quat) math3d.Quat {
	lenSq := q.LenSq()
	if lenSq < 1e-12 {
		return math3d.QuatIdentity()
	}
	inv := float32(1.0 / math.Sqrt(float64(lenSq)))
	return math3d.Quat{
		X: canonFloat32(q.X * inv),
		Y: canonFloat32(q.Y * inv),
		Z: canonFloat32(q.Z * inv),
		W: canonFloat32(q.W * inv),
	}
}

func canonFloat32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func encodeFiniteFloat32(label string, v float32) error {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return fmt.Errorf("%s is not finite (%v)", label, v)
	}
	return nil
}

func encodeFiniteVec3(label string, v math3d.Vec3) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", v.X),
		encodeFiniteFloat32(label+".y", v.Y),
		encodeFiniteFloat32(label+".z", v.Z),
	)
}

func encodeFiniteQuat(label string, q math3d.Quat) error {
	return cmp.Or(
		encodeFiniteFloat32(label+".x", q.X),
		encodeFiniteFloat32(label+".y", q.Y),
		encodeFiniteFloat32(label+".z", q.Z),
		encodeFiniteFloat32(label+".w", q.W),
	)
}

package scenemodel

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// glbAnimationExtras returns the extras of animation ai, its Events sorted by time as "nsgo_events", or nil when it has no events; an event with a non-finite or negative time or duration or an empty name is an error.
func glbAnimationExtras(ai int, anim *GLBAnimation) (json.RawMessage, error) {
	if len(anim.Events) == 0 {
		return nil, nil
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
	data, err := json.Marshal(struct {
		Events []anim3d.ClipEvent `json:"nsgo_events"`
	}{events})
	if err != nil {
		return nil, fmt.Errorf("scenemodel: animation %d (%q) events: %w", ai, anim.Name, err)
	}
	return data, nil
}

// validateGLBAnimationTimes checks that animation ai has sample times and that they are finite, non-negative and strictly increasing.
func validateGLBAnimationTimes(ai int, anim *GLBAnimation) error {
	if len(anim.Times) == 0 {
		return fmt.Errorf("scenemodel: animation %d (%q) has channels but no sample times", ai, anim.Name)
	}
	for k, ts := range anim.Times {
		if err := encodeFiniteFloat32("animation time", ts); err != nil {
			return fmt.Errorf("scenemodel: animation %d (%q) time %d: %w", ai, anim.Name, k, err)
		}
		if ts < 0 {
			return fmt.Errorf("scenemodel: animation %d (%q) time %d (%g) must be non-negative", ai, anim.Name, k, ts)
		}
		if k > 0 && ts <= anim.Times[k-1] {
			return fmt.Errorf("scenemodel: animation %d (%q) times must be strictly increasing at index %d (%g <= %g)", ai, anim.Name, k, ts, anim.Times[k-1])
		}
	}
	return nil
}

// validateGLBChannel checks that channel ci of animation ai has a supported path and one finite sample per time on that path, and no zero-length rotation.
func validateGLBChannel(ai int, anim *GLBAnimation, ci int, ch *GLBChannel) error {
	switch ch.Path {
	case GLBPathTranslation:
		if len(ch.Translations) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d translation count %d != %d times", ai, anim.Name, ci, len(ch.Translations), len(anim.Times))
		}
		for k, v := range ch.Translations {
			if err := encodeFiniteVec3("translation", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathRotation:
		if len(ch.Rotations) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d rotation count %d != %d times", ai, anim.Name, ci, len(ch.Rotations), len(anim.Times))
		}
		for k, q := range ch.Rotations {
			if err := encodeFiniteQuat("rotation", q); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
			if q.LenSq() < 1e-12 {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: zero-length rotation quaternion", ai, anim.Name, ci, k)
			}
		}
	case GLBPathScale:
		if len(ch.Scales) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d scale count %d != %d times", ai, anim.Name, ci, len(ch.Scales), len(anim.Times))
		}
		for k, v := range ch.Scales {
			if err := encodeFiniteVec3("scale", v); err != nil {
				return fmt.Errorf("scenemodel: animation %d (%q) channel %d sample %d: %w", ai, anim.Name, ci, k, err)
			}
		}
	case GLBPathWeights:
		if len(ch.Weights) != len(anim.Times) {
			return fmt.Errorf("scenemodel: animation %d (%q) channel %d weights count %d != %d times", ai, anim.Name, ci, len(ch.Weights), len(anim.Times))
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

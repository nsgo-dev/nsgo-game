package gltf

import (
	"fmt"
	"math"
)

// unitQuaternionTolerance is how far a rotation output's length may stray from 1. It absorbs float32 rounding in sampled or slerped quaternions and stays inside the Khronos glTF validator's ANIMATION_SAMPLER_OUTPUT_NON_NORMALIZED_QUATERNION threshold.
const unitQuaternionTolerance = 1e-3

// ValidateForExport checks the invariants a glTF 2.0 writer needs before it encodes a sampled animation: at least one channel, a non-negative target node, a supported path and interpolation, the stride the path requires, at least one keyframe, finite, non-negative and strictly increasing times, finite values, a value count of keyframes times stride (times 3 for CUBICSPLINE), and unit quaternions for rotation values (CUBICSPLINE tangents are not checked). The name is optional, as in glTF. It does not mutate the animation or reorder channels. A weights channel's stride is not checked against the target mesh's morph target count, which the animation alone does not know.
func (a *Animation) ValidateForExport() error {
	if a == nil {
		return fmt.Errorf("animation is nil")
	}
	if len(a.Channels) == 0 {
		return fmt.Errorf("animation %q has no channels", a.Name)
	}
	for i, ch := range a.Channels {
		if ch.TargetNode < 0 {
			return fmt.Errorf("channels[%d].targetNode: must be non-negative", i)
		}
		if ch.Path != PathTranslation && ch.Path != PathRotation && ch.Path != PathScale && ch.Path != PathWeights {
			return fmt.Errorf("channels[%d].path: unsupported path %q", i, ch.Path)
		}
		if ch.Interpolation != InterpolationLinear && ch.Interpolation != InterpolationStep && ch.Interpolation != InterpolationCubicSpline {
			return fmt.Errorf("channels[%d].interpolation: unsupported mode %q", i, ch.Interpolation)
		}
		stride := ch.Stride
		if stride <= 0 {
			return fmt.Errorf("channels[%d].stride: must be positive", i)
		}
		if (ch.Path == PathTranslation || ch.Path == PathScale) && stride != 3 {
			return fmt.Errorf("channels[%d].stride: %s requires 3", i, ch.Path)
		}
		if ch.Path == PathRotation && stride != 4 {
			return fmt.Errorf("channels[%d].stride: rotation requires 4", i)
		}
		if len(ch.Times) == 0 {
			return fmt.Errorf("channels[%d].times: must hold at least one keyframe", i)
		}
		for j, t := range ch.Times {
			if math.IsNaN(float64(t)) || math.IsInf(float64(t), 0) || t < 0 {
				return fmt.Errorf("channels[%d].times[%d]: must be finite and non-negative", i, j)
			}
			if j > 0 && t <= ch.Times[j-1] {
				return fmt.Errorf("channels[%d].times: must be strictly increasing", i)
			}
		}
		mult := 1
		if ch.Interpolation == InterpolationCubicSpline {
			mult = 3
		}
		if len(ch.Values) != len(ch.Times)*stride*mult {
			return fmt.Errorf("channels[%d].values: length %d does not match times %d and stride %d", i, len(ch.Values), len(ch.Times), stride)
		}
		for j, v := range ch.Values {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fmt.Errorf("channels[%d].values[%d]: must be finite", i, j)
			}
		}
		if ch.Path == PathRotation {
			// For CUBICSPLINE each keyframe is [inTangent, value, outTangent]; only the value must be a unit quaternion.
			offset := 0
			if mult == 3 {
				offset = 4
			}
			for k := range ch.Times {
				q := ch.Values[k*4*mult+offset : k*4*mult+offset+4]
				length := math.Sqrt(float64(q[0])*float64(q[0]) + float64(q[1])*float64(q[1]) + float64(q[2])*float64(q[2]) + float64(q[3])*float64(q[3]))
				if math.Abs(length-1) > unitQuaternionTolerance {
					return fmt.Errorf("channels[%d].values: rotation keyframe %d is not a unit quaternion (length %g)", i, k, length)
				}
			}
		}
	}
	return nil
}

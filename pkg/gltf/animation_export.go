package gltf

import (
	"fmt"
	"math"
)

// ValidateForExport checks the invariants required by deterministic glTF
// animation writers. It does not mutate the animation or reorder channels.
// Callers should sample transforms at a fixed rate before exporting.
func (a *Animation) ValidateForExport() error {
	if a == nil {
		return fmt.Errorf("animation is nil")
	}
	if a.Name == "" {
		return fmt.Errorf("animation name is empty")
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
		if ch.Path == PathTranslation || ch.Path == PathScale {
			if stride != 3 {
				return fmt.Errorf("channels[%d].stride: %s requires 3", i, ch.Path)
			}
		}
		if ch.Path == PathRotation && stride != 4 {
			return fmt.Errorf("channels[%d].stride: rotation requires 4", i)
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
	}
	return nil
}

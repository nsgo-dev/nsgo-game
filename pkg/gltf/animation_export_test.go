package gltf

import (
	"math"
	"strings"
	"testing"
)

func TestAnimationValidateForExport(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	rotation := func() AnimationChannel {
		return AnimationChannel{TargetNode: 0, Path: PathRotation, Interpolation: InterpolationLinear, Stride: 4, Times: []float32{0, 1}, Values: []float32{0, 0, 0, 1, 0, 0, 0, 1}}
	}
	withChannel := func(edit func(*AnimationChannel)) *Animation {
		ch := rotation()
		edit(&ch)
		return &Animation{Name: "walk", Channels: []AnimationChannel{ch}}
	}

	valid := []struct {
		name string
		anim *Animation
	}{
		{"rotation linear", withChannel(func(*AnimationChannel) {})},
		{"translation step single key", withChannel(func(ch *AnimationChannel) {
			ch.Path, ch.Interpolation, ch.Stride, ch.Times, ch.Values = PathTranslation, InterpolationStep, 3, []float32{0.5}, []float32{1, 2, 3}
		})},
		{"scale cubic spline", withChannel(func(ch *AnimationChannel) {
			ch.Path, ch.Interpolation, ch.Stride, ch.Values = PathScale, InterpolationCubicSpline, 3, make([]float32, 2*3*3)
		})},
		{"unnamed", &Animation{Channels: []AnimationChannel{rotation()}}},
		{"rotation cubic spline with non-unit tangents", withChannel(func(ch *AnimationChannel) {
			ch.Interpolation, ch.Values = InterpolationCubicSpline, []float32{2, 0, 0, 0, 0, 0, 0, 1, 0, 3, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 5, 0}
		})},
		{"weights linear", withChannel(func(ch *AnimationChannel) {
			ch.Path, ch.Stride, ch.Values = PathWeights, 2, []float32{0, 1, 1, 0}
		})},
	}
	for _, tc := range valid {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := tc.anim.ValidateForExport(); err != nil {
				t.Fatalf("ValidateForExport() = %v, want nil", err)
			}
		})
	}

	invalid := []struct {
		name string
		anim *Animation
		want string
	}{
		{"nil", nil, "animation is nil"},
		{"no channels", &Animation{Name: "walk"}, "has no channels"},
		{"negative target", withChannel(func(ch *AnimationChannel) { ch.TargetNode = -1 }), "targetNode"},
		{"unsupported path", withChannel(func(ch *AnimationChannel) { ch.Path = "pointer" }), "unsupported path"},
		{"unsupported interpolation", withChannel(func(ch *AnimationChannel) { ch.Interpolation = "SMOOTH" }), "unsupported mode"},
		{"zero stride", withChannel(func(ch *AnimationChannel) { ch.Path, ch.Stride = PathWeights, 0 }), "must be positive"},
		{"translation stride", withChannel(func(ch *AnimationChannel) { ch.Path = PathTranslation }), "translation requires 3"},
		{"scale stride", withChannel(func(ch *AnimationChannel) { ch.Path = PathScale }), "scale requires 3"},
		{"rotation stride", withChannel(func(ch *AnimationChannel) { ch.Stride, ch.Values = 3, make([]float32, 6) }), "rotation requires 4"},
		{"no keyframes", withChannel(func(ch *AnimationChannel) { ch.Times, ch.Values = nil, nil }), "at least one keyframe"},
		{"nan time", withChannel(func(ch *AnimationChannel) { ch.Times[0] = nan }), "times[0]: must be finite"},
		{"inf time", withChannel(func(ch *AnimationChannel) { ch.Times[1] = inf }), "times[1]: must be finite"},
		{"negative time", withChannel(func(ch *AnimationChannel) { ch.Times[0] = -1 }), "non-negative"},
		{"equal times", withChannel(func(ch *AnimationChannel) { ch.Times[1] = 0 }), "strictly increasing"},
		{"short values", withChannel(func(ch *AnimationChannel) { ch.Values = ch.Values[:4] }), "length 4"},
		{"cubic spline needs 3x values", withChannel(func(ch *AnimationChannel) { ch.Interpolation = InterpolationCubicSpline }), "length 8"},
		{"nan value", withChannel(func(ch *AnimationChannel) { ch.Values[2] = nan }), "values[2]: must be finite"},
		{"non-unit rotation", withChannel(func(ch *AnimationChannel) { ch.Values[7] = 2 }), "rotation keyframe 1 is not a unit quaternion"},
		{"zero rotation", withChannel(func(ch *AnimationChannel) { ch.Values[3] = 0 }), "rotation keyframe 0 is not a unit quaternion"},
		{"non-unit cubic spline rotation value", withChannel(func(ch *AnimationChannel) {
			ch.Interpolation, ch.Values = InterpolationCubicSpline, []float32{0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0}
		}), "rotation keyframe 1 is not a unit quaternion"},
		{"inf value", withChannel(func(ch *AnimationChannel) { ch.Values[7] = -inf }), "values[7]: must be finite"},
	}
	for _, tc := range invalid {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			err := tc.anim.ValidateForExport()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateForExport() = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

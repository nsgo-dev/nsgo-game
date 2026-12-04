package resource_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/resource"
)

func TestExtrapolateModes(t *testing.T) {
	keys := []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}
	cases := []struct {
		mode    resource.Extrapolate
		t, want float32
	}{
		{resource.ExtrapolateConstant, -0.5, 0}, {resource.ExtrapolateConstant, 1.5, 1},
		{resource.ExtrapolateLinear, -0.5, -0.5}, {resource.ExtrapolateLinear, 1.5, 1.5},
		{resource.ExtrapolateCycle, -0.5, 0.5}, {resource.ExtrapolateCycle, 1.5, 0.5},
		{resource.ExtrapolateCycleOffset, -0.5, -0.5}, {resource.ExtrapolateCycleOffset, 2.5, 2.5},
		{resource.ExtrapolatePingPong, -0.25, 0.25}, {resource.ExtrapolatePingPong, 1.25, 0.75},
	}
	for _, tc := range cases {
		tr := resource.Track{Keys: keys, Extrapolate: tc.mode}
		if got := tr.Eval(tc.t); math.Abs(float64(got-tc.want)) > 1e-5 {
			t.Errorf("%s Eval(%v) = %v, want %v", tc.mode, tc.t, got, tc.want)
		}
	}
}

func TestExtrapolateValidation(t *testing.T) {
	a := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "x", Extrapolate: "wat", Keys: []resource.Key{{Time: 0, Value: 0}}}}}
	if err := a.Validate(); err == nil {
		t.Fatal("unknown extrapolate accepted")
	}
	a.Tracks[0].Extrapolate = resource.ExtrapolateCycle
	a.Tracks[0].Frames = []resource.FrameKey{{Time: 0, Frame: "a"}}
	a.Tracks[0].Keys = nil
	if err := a.Validate(); err == nil {
		t.Fatal("frame extrapolate accepted")
	}
}

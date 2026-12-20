package camera_test

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/resource/interp"
)

func TestBlendDefNilOrKeylessCurveCountsAsAbsent(t *testing.T) {
	for name, curve := range map[string]camera.BlendCurve{
		"nil interface":       nil,
		"nil *resource.Curve": (*resource.Curve)(nil),
		"keyless curve":       &resource.Curve{},
	} {
		t.Run(name, func(t *testing.T) {
			cut := camera.BlendDef{Duration: time.Second, Style: camera.BlendCut, Curve: curve}
			if !cut.IsCut() {
				t.Fatal("BlendCut with an absent curve must cut")
			}
			if got := cut.Eval(0.5); got != 1 {
				t.Fatalf("cut Eval(0.5) = %v, want 1", got)
			}
			linear := camera.BlendDef{Duration: time.Second, Style: camera.BlendLinear, Curve: curve}
			if linear.IsCut() {
				t.Fatal("BlendLinear with an absent curve must not cut")
			}
			if got := linear.Eval(0.25); got != 0.25 {
				t.Fatalf("linear Eval(0.25) = %v, want 0.25", got)
			}
		})
	}
}

func TestBlendDefResourceCurveSampledAcrossKeySpan(t *testing.T) {
	curve := &resource.Curve{Keys: []resource.Key{
		{Time: 2, Value: 0, Interp: resource.InterpQuadIn},
		{Time: 4, Value: 1},
	}}
	b := camera.BlendDef{Duration: time.Second, Style: camera.BlendCut, Curve: curve}
	if b.IsCut() {
		t.Fatal("a keyed curve must not cut")
	}
	if got := b.Eval(0.5); !approxEq32(float32(got), 0.25, 1e-6) {
		t.Fatalf("Eval(0.5) = %v, want 0.25", got)
	}
}

func TestBlendDefInterpAcceptsResourceInterp(t *testing.T) {
	b := camera.BlendDef{Duration: time.Second, Interp: resource.InterpCubicIn}
	if b.Interp != interp.CubicIn {
		t.Fatalf("Interp = %q, want %q", b.Interp, interp.CubicIn)
	}
	if got, want := b.Eval(0.5), interp.CubicIn.Eval(0.5); got != want {
		t.Fatalf("Eval(0.5) = %v, want %v", got, want)
	}
}

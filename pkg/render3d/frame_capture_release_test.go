//go:build release

package render3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func TestFrameCaptureReleaseNoOp(t *testing.T) {
	if render3d.FrameCaptureEnabled() {
		t.Fatal("FrameCaptureEnabled() = true in release build, want false")
	}
	fc := render3d.NewFrameCapture()
	fc.Arm(render3d.FrameCaptureOptions{MaxDraws: 1})
	if fc.Armed() || fc.Active() {
		t.Fatal("FrameCapture must stay unarmed/inactive in release build")
	}
	fc.BeginFrame(64, 64)
	if idx := fc.BeginPass("opaque", "opaque", render3d.CapturedTarget{}, nil, false); idx != -1 {
		t.Fatalf("BeginPass = %d in release build, want -1", idx)
	}
	if !fc.RecordDraw(render3d.CapturedDraw{ObjectName: "box"}) {
		t.Fatal("RecordDraw must always return true in release build")
	}
	fc.EndPass()
	fc.FinishFrame(nil)
	if fc.Last() != nil {
		t.Fatal("Last() must return nil in release build")
	}
	data, err := fc.JSON()
	if err != nil || data != nil {
		t.Fatalf("JSON() = (%v, %v), want (nil, nil)", data, err)
	}
}

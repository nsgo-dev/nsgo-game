package scene3d_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

func TestFlyControllerLookAtAndMaxLookDelta(t *testing.T) {
	pos := math3d.Vec3{X: 5, Y: 30, Z: 420}
	target := math3d.Vec3{X: -2, Y: 23, Z: 350}
	ctrl := scene3d.NewFlyController(pos, target)

	wantDir := target.Sub(pos).Norm()
	gotDir := ctrl.Forward()
	if dot := wantDir.Dot(gotDir); !(dot >= 0.9999) {
		t.Fatalf("Forward() = %v, want direction %v (dot=%v)", gotDir, wantDir, dot)
	}

	// Normal look delta applies cleanly.
	yawBefore, pitchBefore := ctrl.Yaw, ctrl.Pitch
	ctrl.Look(0.1, -0.05)
	if !(math.Abs(float64(ctrl.Yaw-(yawBefore+0.1))) <= 1e-5) || !(math.Abs(float64(ctrl.Pitch-(pitchBefore-0.05))) <= 1e-5) {
		t.Fatalf("normal Look did not apply: got (%v, %v)", ctrl.Yaw, ctrl.Pitch)
	}

	// Oversized spike exceeding MaxLookDelta is dropped.
	yawBefore, pitchBefore = ctrl.Yaw, ctrl.Pitch
	ctrl.Look(2.5, 0)
	ctrl.Look(0, -1.8)
	if ctrl.Yaw != yawBefore || ctrl.Pitch != pitchBefore {
		t.Fatalf("spike Look was not ignored: got (%v, %v), want (%v, %v)", ctrl.Yaw, ctrl.Pitch, yawBefore, pitchBefore)
	}

	// Non-finite Look deltas are always ignored (with and without MaxLookDelta).
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, maxDelta := range []float32{0.6, 0} {
		ctrl.MaxLookDelta = maxDelta
		yawBefore, pitchBefore = ctrl.Yaw, ctrl.Pitch
		for _, pair := range [][2]float32{{nan, 0}, {0, nan}, {inf, 0}, {0, -inf}} {
			ctrl.Look(pair[0], pair[1])
			if ctrl.Yaw != yawBefore || ctrl.Pitch != pitchBefore {
				t.Fatalf("non-finite Look(%v, %v) with MaxLookDelta=%v changed orientation to (%v, %v)", pair[0], pair[1], maxDelta, ctrl.Yaw, ctrl.Pitch)
			}
		}
	}

	// Degenerate and non-finite LookAt targets are ignored.
	yawBefore, pitchBefore = ctrl.Yaw, ctrl.Pitch
	for _, bad := range []math3d.Vec3{
		ctrl.Pos,
		{X: nan, Y: 0, Z: 0},
		{X: 0, Y: inf, Z: 0},
		{X: 0, Y: 0, Z: -inf},
	} {
		ctrl.LookAt(bad)
		if ctrl.Yaw != yawBefore || ctrl.Pitch != pitchBefore {
			t.Fatalf("LookAt(%v) changed orientation to (%v, %v)", bad, ctrl.Yaw, ctrl.Pitch)
		}
	}

	// Straight-up LookAt clamps Pitch without snapping Yaw.
	yawBefore = ctrl.Yaw
	ctrl.LookAt(ctrl.Pos.Add(math3d.Vec3{Y: 10}))
	if ctrl.Yaw != yawBefore {
		t.Fatalf("straight-up LookAt snapped Yaw from %v to %v", yawBefore, ctrl.Yaw)
	}
	if !(ctrl.Pitch > 0) {
		t.Fatalf("straight-up LookAt Pitch = %v, want positive", ctrl.Pitch)
	}

	// Nil receiver is a no-op.
	var nilCtrl *scene3d.FPSController
	nilCtrl.LookAt(target)
	nilCtrl.Look(0.1, 0.1)
}

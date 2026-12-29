package anim3d

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

func TestPass2_FastSlerpAndTRSMat4Parity(t *testing.T) {
	rng := rand.New(rand.NewPCG(55, 66))
	randQuat := func() math3d.Quat {
		axis := math3d.Vec3{X: rng.Float32()*2 - 1, Y: rng.Float32()*2 - 1, Z: rng.Float32()*2 - 1}
		if axis.LenSq() < 1e-4 {
			axis = math3d.Vec3Up()
		}
		return math3d.QuatFromAxisAngle(axis.Norm(), rng.Float32()*6.2831853)
	}

	// Random unit, scaled (non-unit), antipodal, and near-identical pairs.
	for i := range 2000 {
		a := randQuat()
		b := randQuat()
		switch i % 5 {
		case 1:
			// Antipodal hemisphere.
			b = math3d.Quat{X: -a.X, Y: -a.Y, Z: -a.Z, W: -a.W}
		case 2:
			// Very close (dot > 0.9995).
			b = a.Mul(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.01))
		case 3:
			// Non-unit inputs.
			a = math3d.Quat{X: a.X * 2.5, Y: a.Y * 2.5, Z: a.Z * 2.5, W: a.W * 2.5}
			b = math3d.Quat{X: b.X * 0.4, Y: b.Y * 0.4, Z: b.Z * 0.4, W: b.W * 0.4}
		case 4:
			// Zero quaternion edge case.
			if i%10 == 4 {
				a = math3d.Quat{}
			} else {
				b = math3d.Quat{}
			}
		}
		for _, alpha := range []float32{0, 0.25, 0.5, 0.73, 1} {
			got := fastSlerp(a, b, alpha)
			want := a.Slerp(b, alpha)
			if !got.ApproxEqual(want, 1e-5) {
				t.Fatalf("fastSlerp mismatch i=%d alpha=%v: got %+v want %+v", i, alpha, got, want)
			}
		}
	}

	// Verify trsToMat4Fast vs Transform.ToMat4().
	for i := range 500 {
		tr := math3d.Transform{
			Pos:   math3d.Vec3{X: rng.Float32()*10 - 5, Y: rng.Float32()*10 - 5, Z: rng.Float32()*10 - 5},
			Rot:   randQuat(),
			Scale: math3d.Vec3One(),
		}
		if i%2 == 1 {
			tr.Scale = math3d.Vec3{X: 0.5 + rng.Float32()*2, Y: 0.5 + rng.Float32()*2, Z: 0.5 + rng.Float32()*2}
		}
		if i%7 == 0 {
			tr.Rot = math3d.Quat{X: tr.Rot.X * 3, Y: tr.Rot.Y * 3, Z: tr.Rot.Z * 3, W: tr.Rot.W * 3}
		}
		if i%11 == 0 {
			tr.Rot = math3d.Quat{}
		}
		got := trsToMat4Fast(tr)
		want := tr.ToMat4()
		if !got.ApproxEqual(want, 1e-5) {
			t.Fatalf("trsToMat4Fast mismatch i=%d:\ngot  %v\nwant %v", i, got, want)
		}
	}
}

func TestPass2_InlineBinarySearchAndTrackedJointsParity(t *testing.T) {
	vKfs := []Vec3Keyframe{
		{Time: 0, Value: math3d.Vec3{X: 0}},
		{Time: 100 * time.Millisecond, Value: math3d.Vec3{X: 1}},
		{Time: 100 * time.Millisecond, Value: math3d.Vec3{X: 2}},
		{Time: 300 * time.Millisecond, Value: math3d.Vec3{X: 4}},
	}
	for _, probe := range []time.Duration{-10 * time.Millisecond, 0, 50 * time.Millisecond, 100 * time.Millisecond, 200 * time.Millisecond, 300 * time.Millisecond, 400 * time.Millisecond} {
		v := sampleVec3Track(vKfs, probe)
		if !v.IsFinite() {
			t.Fatalf("non-finite Vec3 at %v: %v", probe, v)
		}
	}
	if got := sampleVec3Track(vKfs, 200*time.Millisecond); !got.ApproxEqual(math3d.Vec3{X: 3}, 1e-6) {
		t.Fatalf("sampleVec3Track(200ms) = %v, want (3,0,0)", got)
	}

	// Non-uniformly spaced keyframes exercise interpolation hint miss -> narrowed binary search.
	nonUniformV := []Vec3Keyframe{
		{Time: 0, Value: math3d.Vec3{X: 0}},
		{Time: 10 * time.Millisecond, Value: math3d.Vec3{X: 1}},
		{Time: 20 * time.Millisecond, Value: math3d.Vec3{X: 2}},
		{Time: 30 * time.Millisecond, Value: math3d.Vec3{X: 3}},
		{Time: 900 * time.Millisecond, Value: math3d.Vec3{X: 9}},
		{Time: 1000 * time.Millisecond, Value: math3d.Vec3{X: 10}},
	}
	for ms := -5; ms <= 1005; ms += 5 {
		probe := time.Duration(ms) * time.Millisecond
		got := sampleVec3Track(nonUniformV, probe)
		if !got.IsFinite() {
			t.Fatalf("non-uniform sampleVec3Track(%v) not finite: %v", probe, got)
		}
	}
	if got := sampleVec3Track(nonUniformV, 15*time.Millisecond); !got.ApproxEqual(math3d.Vec3{X: 1.5}, 1e-5) {
		t.Fatalf("non-uniform sampleVec3Track(15ms) = %v, want (1.5,0,0)", got)
	}
	if got := sampleVec3Track(nonUniformV, 950*time.Millisecond); !got.ApproxEqual(math3d.Vec3{X: 9.5}, 1e-5) {
		t.Fatalf("non-uniform sampleVec3Track(950ms) = %v, want (9.5,0,0)", got)
	}

	// Verify trackedJoints for both <= 128 and > 128 joints.
	clip := &Clip{
		JointCount: 200,
		Tracks: []JointTrack{
			{JointIndex: 0, Translations: vKfs},
			{JointIndex: 63, Translations: vKfs},
			{JointIndex: 199, Translations: vKfs},
			{JointIndex: 10}, // empty track -> must be false
		},
	}
	var stack [128]bool
	mSmall := clip.trackedJoints(64, stack[:])
	if !mSmall[0] || !mSmall[63] || mSmall[10] || mSmall[1] {
		t.Fatalf("trackedJoints(64) unexpected: 0=%v 1=%v 10=%v 63=%v", mSmall[0], mSmall[1], mSmall[10], mSmall[63])
	}
	mLarge := clip.trackedJoints(200, stack[:])
	if !mLarge[0] || !mLarge[63] || !mLarge[199] || mLarge[10] || mLarge[150] {
		t.Fatalf("trackedJoints(200) unexpected: 0=%v 10=%v 63=%v 150=%v 199=%v", mLarge[0], mLarge[10], mLarge[63], mLarge[150], mLarge[199])
	}
}

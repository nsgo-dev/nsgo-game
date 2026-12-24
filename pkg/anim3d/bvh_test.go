package anim3d_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// rotMat3Axis returns the exact right-handed 3x3 rotation matrix around axis
// ('X', 'Y', or 'Z') by deg degrees, computed in float64.
func rotMat3Axis(axis byte, deg float64) [9]float64 {
	s, c := math.Sincos(deg * math.Pi / 180.0)
	// Column-major: m[col*3 + row]
	switch axis {
	case 'X':
		return [9]float64{
			1, 0, 0,
			0, c, s,
			0, -s, c,
		}
	case 'Y':
		return [9]float64{
			c, 0, -s,
			0, 1, 0,
			s, 0, c,
		}
	case 'Z':
		return [9]float64{
			c, s, 0,
			-s, c, 0,
			0, 0, 1,
		}
	default:
		panic("bad axis")
	}
}

func mulMat3f64(a, b [9]float64) [9]float64 {
	var out [9]float64
	for col := range 3 {
		for row := range 3 {
			out[col*3+row] = a[0*3+row]*b[col*3+0] + a[1*3+row]*b[col*3+1] + a[2*3+row]*b[col*3+2]
		}
	}
	return out
}

func mulMat3Vec3f64(m [9]float64, v math3d.Vec3) math3d.Vec3 {
	vx, vy, vz := float64(v.X), float64(v.Y), float64(v.Z)
	return math3d.Vec3{
		X: float32(m[0]*vx + m[3]*vy + m[6]*vz),
		Y: float32(m[1]*vx + m[4]*vy + m[7]*vz),
		Z: float32(m[2]*vx + m[5]*vy + m[8]*vz),
	}
}

func TestLoadBVHEulerOrdersAndExactTransforms(t *testing.T) {
	orders := []struct {
		name  string
		axes  [3]byte
		chans [3]string
	}{
		{"ZXY", [3]byte{'Z', 'X', 'Y'}, [3]string{"Zrotation", "Xrotation", "Yrotation"}},
		{"ZYX", [3]byte{'Z', 'Y', 'X'}, [3]string{"Zrotation", "Yrotation", "Xrotation"}},
		{"XYZ", [3]byte{'X', 'Y', 'Z'}, [3]string{"Xrotation", "Yrotation", "Zrotation"}},
		{"YXZ", [3]byte{'Y', 'X', 'Z'}, [3]string{"Yrotation", "Xrotation", "Zrotation"}},
		{"YZX", [3]byte{'Y', 'Z', 'X'}, [3]string{"Yrotation", "Zrotation", "Xrotation"}},
		{"XZY", [3]byte{'X', 'Z', 'Y'}, [3]string{"Xrotation", "Zrotation", "Yrotation"}},
	}

	testVecs := []math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 0.3, Y: -0.7, Z: 0.5},
	}

	for _, tc := range orders {
		t.Run(tc.name, func(t *testing.T) {
			bvh := fmt.Sprintf(`HIERARCHY
ROOT Hips
{
	OFFSET 0.0 1.0 0.0
	CHANNELS 6 Xposition Yposition Zposition %s %s %s
	JOINT Spine
	{
		OFFSET 0.0 0.25 0.0
		CHANNELS 6 Xposition Yposition Zposition %s %s %s
		End Site
		{
			OFFSET 0.0 0.15 0.0
		}
	}
}
MOTION
Frames: 3
Frame Time: 0.04
0.0 0.0 0.0 10.0 20.0 30.0 0.0 0.0 0.0 -15.0 40.0 25.0
1.5 -0.25 2.0 35.0 -50.0 75.0 0.1 0.2 -0.3 60.0 -20.0 110.0
3.0 0.5 -1.0 -80.0 120.0 -45.0 0.0 -0.1 0.2 15.0 90.0 -35.0
`, tc.chans[0], tc.chans[1], tc.chans[2], tc.chans[0], tc.chans[1], tc.chans[2])

			rig, clip, err := anim3d.LoadBVH(strings.NewReader(bvh))
			if err != nil {
				t.Fatalf("LoadBVH(%s) error: %v", tc.name, err)
			}
			// End Site must not appear in Rig or Clip.
			if rig.JointCount() != 2 || clip.JointCount != 2 {
				t.Fatalf("JointCount = rig %d clip %d, want 2", rig.JointCount(), clip.JointCount)
			}
			if rig.BoneName(0) != "Hips" || rig.Parent(0) != -1 {
				t.Fatalf("joint 0 = %q parent %d", rig.BoneName(0), rig.Parent(0))
			}
			if rig.BoneName(1) != "Spine" || rig.Parent(1) != 0 {
				t.Fatalf("joint 1 = %q parent %d", rig.BoneName(1), rig.Parent(1))
			}
			if got := rig.RestTransform(0).Pos; got != (math3d.Vec3{X: 0, Y: 1, Z: 0}) {
				t.Fatalf("Hips rest offset = %v, want (0, 1, 0)", got)
			}
			if got := rig.RestTransform(1).Pos; got != (math3d.Vec3{X: 0, Y: 0.25, Z: 0}) {
				t.Fatalf("Spine rest offset = %v, want (0, 0.25, 0)", got)
			}
			if wantDur := 80 * time.Millisecond; clip.Duration != wantDur {
				t.Fatalf("Duration = %v, want %v", clip.Duration, wantDur)
			}

			type frameExpect struct {
				time     time.Duration
				hipsPos  math3d.Vec3
				hipsAng  [3]float64
				spinePos math3d.Vec3
				spineAng [3]float64
			}
			expect := []frameExpect{
				{0, v3(0, 1, 0), [3]float64{10, 20, 30}, v3(0, 0.25, 0), [3]float64{-15, 40, 25}},
				{40 * time.Millisecond, v3(1.5, 0.75, 2.0), [3]float64{35, -50, 75}, v3(0.1, 0.45, -0.3), [3]float64{60, -20, 110}},
				{80 * time.Millisecond, v3(3.0, 1.5, -1.0), [3]float64{-80, 120, -45}, v3(0.0, 0.15, 0.2), [3]float64{15, 90, -35}},
			}

			for fi, ex := range expect {
				pose := clip.Sample(ex.time)
				if d := pose.Joints[0].Pos.Sub(ex.hipsPos).Len(); !(d <= 1e-5) {
					t.Errorf("frame %d Hips pos = %v, want %v", fi, pose.Joints[0].Pos, ex.hipsPos)
				}
				if d := pose.Joints[1].Pos.Sub(ex.spinePos).Len(); !(d <= 1e-5) {
					t.Errorf("frame %d Spine pos = %v, want %v", fi, pose.Joints[1].Pos, ex.spinePos)
				}

				for ji, ang := range [2][3]float64{ex.hipsAng, ex.spineAng} {
					// Direct intrinsic matrix composition: R(a0) * R(a1) * R(a2).
					m := mulMat3f64(
						mulMat3f64(rotMat3Axis(tc.axes[0], ang[0]), rotMat3Axis(tc.axes[1], ang[1])),
						rotMat3Axis(tc.axes[2], ang[2]),
					)
					q := pose.Joints[ji].Rot
					for _, tv := range testVecs {
						got := q.RotateVec3(tv)
						want := mulMat3Vec3f64(m, tv)
						if d := got.Sub(want).Len(); !(d <= 1e-5) {
							t.Errorf("frame %d joint %d rotate(%v) = %v, want %v (diff %v)", fi, ji, tv, got, want, d)
						}
					}
				}
			}
		})
	}
}

func TestLoadBVHPlaybackAndHemisphereContinuity(t *testing.T) {
	// Sweep Y rotation continuously from 0° to 400° in 100° steps so naive
	// quaternion conversion flips sign across 180° and 360°.
	const bvh = `HIERARCHY
ROOT Spinner
{
	OFFSET 0 0 0
	CHANNELS 3 Yrotation Xrotation Zrotation
	End Site
	{
		OFFSET 0 1 0
	}
}
MOTION
Frames: 5
Frame Time: 0.1
0 0 0
100 0 0
200 0 0
300 0 0
400 0 0
`
	_, clip, err := anim3d.LoadBVH(strings.NewReader(bvh))
	if err != nil {
		t.Fatalf("LoadBVH: %v", err)
	}
	if len(clip.Tracks) != 1 || len(clip.Tracks[0].Rotations) != 5 {
		t.Fatalf("tracks = %d, rot keys = %d", len(clip.Tracks), len(clip.Tracks[0].Rotations))
	}
	rots := clip.Tracks[0].Rotations
	for i := 1; i < len(rots); i++ {
		if dot := rots[i-1].Value.Dot(rots[i].Value); !(dot >= 0) {
			t.Errorf("hemisphere discontinuity between frames %d and %d: dot=%v", i-1, i, dot)
		}
	}

	// Drive playback via StateMachine at 25ms steps and verify smooth monotonic
	// forward yaw around +Y (no 360° spin-back between 100° and 200°).
	sm := anim3d.NewStateMachine("spin")
	sm.AddState(anim3d.State{Name: "spin", Clip: clip})

	forward := math3d.Vec3{X: 0, Y: 0, Z: 1}
	prevDeg := 0.0
	for step := 1; step <= 16; step++ {
		pose := sm.Update(25 * time.Millisecond)
		dir := pose.Joints[0].Rot.RotateVec3(forward)
		// Expected angle: 1000 deg/s * (step * 0.025s) = step * 25 deg.
		wantDeg := float64(step) * 25.0
		wantRad := wantDeg * math.Pi / 180.0
		wantDir := math3d.Vec3{X: float32(math.Sin(wantRad)), Y: 0, Z: float32(math.Cos(wantRad))}
		if d := dir.Sub(wantDir).Len(); !(d <= 1e-4) {
			t.Errorf("step %d (%.0f deg): dir = %v, want %v (diff %v)", step, wantDeg, dir, wantDir, d)
		}
		if !(wantDeg > prevDeg) {
			t.Fatalf("non-monotonic angle")
		}
		prevDeg = wantDeg
	}
}

func TestLoadBVHSyntaxFeaturesAndOptions(t *testing.T) {
	// Tests UTF-8 BOM, CRLF, tabs, comments, spaces in joint names, inline '{',
	// multiple roots, partial channels, 0-channel static joint, and Scale option.
	bvh := "\xEF\xBB\xBF# Motion capture header comment\r\n" +
		"HIERARCHY\r\n" +
		"ROOT Actor Root {\r\n" +
		"\tOFFSET\t0\t100\t0\r\n" +
		"\tCHANNELS 4 Yposition Zrotation Xrotation Yrotation\r\n" +
		"\tJOINT Static Mount\r\n" +
		"\t{\r\n" +
		"\t\tOFFSET 10 20 30\r\n" +
		"\t\tCHANNELS 0\r\n" +
		"\t\tJOINT Left Arm {\r\n" +
		"\t\t\tOFFSET 25 0 0\r\n" +
		"\t\t\tCHANNELS 1 Zrotation\r\n" +
		"\t\t\tEnd Site {\r\n" +
		"\t\t\t\tOFFSET 30 0 0\r\n" +
		"\t\t\t}\r\n" +
		"\t\t}\r\n" +
		"\t}\r\n" +
		"}\r\n" +
		"ROOT Prop Root\r\n" +
		"{\r\n" +
		"\tOFFSET 50 0 0\r\n" +
		"\tCHANNELS 3 Xposition Yposition Zposition\r\n" +
		"}\r\n" +
		"MOTION\r\n" +
		"# Frame metadata\r\n" +
		"Frames:\t2\r\n" +
		"Frame Time:0.05\r\n" +
		"0\t0\t0\t0\t0\t10\t20\t30\r\n" +
		"10\t0\t0\t90\t-90\t40\t50\t60\r\n" +
		"\r\n" +
		"# trailing comment\r\n"

	rig, clip, err := anim3d.LoadBVHWithOptions(strings.NewReader(bvh), anim3d.BVHOptions{
		Scale:    0.01,
		ClipName: "cm_walk",
	})
	if err != nil {
		t.Fatalf("LoadBVHWithOptions: %v", err)
	}
	if clip.Name != "cm_walk" {
		t.Fatalf("clip.Name = %q, want cm_walk", clip.Name)
	}
	if rig.JointCount() != 4 {
		t.Fatalf("JointCount = %d, want 4", rig.JointCount())
	}
	if idx, ok := rig.BoneIndex("Actor Root"); !ok || idx != 0 {
		t.Fatalf("Actor Root = (%d, %v)", idx, ok)
	}
	if idx, ok := rig.BoneIndex("Static Mount"); !ok || idx != 1 {
		t.Fatalf("Static Mount = (%d, %v)", idx, ok)
	}
	if idx, ok := rig.BoneIndex("Left Arm"); !ok || idx != 2 {
		t.Fatalf("Left Arm = (%d, %v)", idx, ok)
	}
	if idx, ok := rig.BoneIndex("Prop Root"); !ok || idx != 3 || rig.Parent(3) != -1 {
		t.Fatalf("Prop Root = (%d, %v, parent %d)", idx, ok, rig.Parent(3))
	}
	// Static Mount has CHANNELS 0 so it has no track, but Sample preserves its rest offset.
	if len(clip.Tracks) != 3 {
		t.Fatalf("len(Tracks) = %d, want 3 (omitting 0-channel Static Mount)", len(clip.Tracks))
	}
	pose1 := clip.Sample(50 * time.Millisecond)
	if d := pose1.Joints[0].Pos.Sub(v3(0, 1.1, 0)).Len(); !(d <= 1e-5) {
		t.Errorf("Actor Root pos = %v, want (0, 1.1, 0)", pose1.Joints[0].Pos)
	}
	if d := pose1.Joints[1].Pos.Sub(v3(0.1, 0.2, 0.3)).Len(); !(d <= 1e-5) {
		t.Errorf("Static Mount rest pos = %v, want (0.1, 0.2, 0.3)", pose1.Joints[1].Pos)
	}
	if d := pose1.Joints[2].Pos.Sub(v3(0.25, 0, 0)).Len(); !(d <= 1e-5) {
		t.Errorf("Left Arm pos = %v, want (0.25, 0, 0)", pose1.Joints[2].Pos)
	}
	if d := pose1.Joints[3].Pos.Sub(v3(0.9, 0.5, 0.6)).Len(); !(d <= 1e-5) {
		t.Errorf("Prop Root pos = %v, want (0.9, 0.5, 0.6)", pose1.Joints[3].Pos)
	}
}

func TestLoadBVHZeroAndSingleFrame(t *testing.T) {
	const zeroFrames = `HIERARCHY
ROOT Hips
{
	OFFSET 0 1 0
	CHANNELS 6 Xposition Yposition Zposition Zrotation Xrotation Yrotation
}
MOTION
Frames: 0
Frame Time: 0.0333333
`
	rig, clip, err := anim3d.LoadBVH(strings.NewReader(zeroFrames))
	if err != nil {
		t.Fatalf("Frames: 0 error: %v", err)
	}
	if clip.Duration != 0 || len(clip.Tracks) != 0 || clip.JointCount != 1 {
		t.Fatalf("Frames: 0 clip = dur %v tracks %d joints %d", clip.Duration, len(clip.Tracks), clip.JointCount)
	}
	if got := clip.Sample(0).Joints[0].Pos; got != v3(0, 1, 0) {
		t.Fatalf("Frames: 0 Sample(0) pos = %v, want rest (0, 1, 0)", got)
	}
	if rig.RestTransform(0).Pos != v3(0, 1, 0) {
		t.Fatalf("rest transform = %v", rig.RestTransform(0))
	}

	const oneFrame = `HIERARCHY
ROOT Hips
{
	OFFSET 0 0 0
	CHANNELS 6 Xposition Yposition Zposition Zrotation Xrotation Yrotation
}
MOTION
Frames: 1
Frame Time: 0.0333333
1 2 3 0 0 0
`
	_, clip1, err := anim3d.LoadBVH(strings.NewReader(oneFrame))
	if err != nil {
		t.Fatalf("Frames: 1 error: %v", err)
	}
	if clip1.Duration != 0 || len(clip1.Tracks) != 1 || len(clip1.Tracks[0].Translations) != 1 {
		t.Fatalf("Frames: 1 clip = dur %v tracks %d", clip1.Duration, len(clip1.Tracks))
	}
	if got := clip1.Sample(0).Joints[0].Pos; got != v3(1, 2, 3) {
		t.Fatalf("Frames: 1 Sample(0) = %v, want (1, 2, 3)", got)
	}
}

func TestLoadBVHFS(t *testing.T) {
	const bvh = `HIERARCHY
ROOT Hips
{
	OFFSET 0 1 0
	CHANNELS 6 Xposition Yposition Zposition Zrotation Xrotation Yrotation
}
MOTION
Frames: 2
Frame Time: 0.1
0 0 0 0 0 0
1 0 0 0 90 0
`
	fsys := fstest.MapFS{
		"mocap/walk_cycle.bvh": &fstest.MapFile{Data: []byte(bvh)},
		"mocap/broken.bvh":     &fstest.MapFile{Data: []byte("HIERARCHY\nROOT Hips\n{\n\tOFFSET 0 1 0\n\tCHANNELS 1 BadChan\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n")},
	}

	rig, clip, err := anim3d.LoadBVHFS(fsys, "mocap/walk_cycle.bvh")
	if err != nil {
		t.Fatalf("LoadBVHFS: %v", err)
	}
	if clip.Name != "walk_cycle" || rig.JointCount() != 1 || clip.Duration != 100*time.Millisecond {
		t.Fatalf("LoadBVHFS got name=%q joints=%d dur=%v", clip.Name, rig.JointCount(), clip.Duration)
	}

	_, named, err := anim3d.LoadBVHFSWithOptions(fsys, "mocap/walk_cycle.bvh", anim3d.BVHOptions{ClipName: "custom", Scale: 2})
	if err != nil {
		t.Fatalf("LoadBVHFSWithOptions: %v", err)
	}
	if named.Name != "custom" || named.Sample(100 * time.Millisecond).Joints[0].Pos != v3(2, 2, 0) {
		t.Fatalf("custom clip = name %q pos %v", named.Name, named.Sample(100 * time.Millisecond).Joints[0].Pos)
	}

	// Missing file wraps ErrBVH and fs.ErrNotExist and names the file in loaderr.Error.
	_, _, err = anim3d.LoadBVHFS(fsys, "mocap/missing.bvh")
	if !errors.Is(err, anim3d.ErrBVH) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file err = %v, want ErrBVH and fs.ErrNotExist", err)
	}
	if le, ok := loaderr.As(err); !ok || le.File != "mocap/missing.bvh" {
		t.Fatalf("missing file loaderr = %+v, ok=%v", le, ok)
	}

	// Malformed file reports path and exact 1-based line number.
	_, _, err = anim3d.LoadBVHFS(fsys, "mocap/broken.bvh")
	if !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("broken file err = %v, want ErrBVH", err)
	}
	if le, ok := loaderr.As(err); !ok || le.File != "mocap/broken.bvh" || le.Line != 5 {
		t.Fatalf("broken file loaderr = %+v, ok=%v, want file mocap/broken.bvh line 5", le, ok)
	}

	// Nil fs.FS and empty path.
	if _, _, err := anim3d.LoadBVHFS(nil, "a.bvh"); !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("nil fs err = %v, want ErrBVH", err)
	}
	if _, _, err := anim3d.LoadBVHFS(fsys, ""); !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("empty path err = %v, want ErrBVH", err)
	} else if _, ok := loaderr.As(err); !ok {
		t.Fatalf("empty path err %T is not *loaderr.Error", err)
	}
}

// buildHumanoidBVH constructs a centimeter-authored Mixamo/CMU-style humanoid
// T-pose BVH with 9 keyframes (1 second at 8 fps) exercising hip travel, spine
// twist, head nod, arm swing, and leg stride. When zeroRootOffset is true,
// ROOT Hips uses OFFSET 0 0 0 and MOTION stores absolute floor-space hip Y
// (the standard CMU, Mixamo, and Blender BVH convention).
func buildHumanoidBVH(zeroRootOffset bool) string {
	var b strings.Builder
	rootOffsetY := "100"
	if zeroRootOffset {
		rootOffsetY = "0"
	}
	fmt.Fprintf(&b, `HIERARCHY
ROOT Hips
{
	OFFSET 0 %s 0
	CHANNELS 6 Xposition Yposition Zposition Zrotation Xrotation Yrotation
	JOINT Spine
	{
		OFFSET 0 15 0
		CHANNELS 3 Zrotation Xrotation Yrotation
		JOINT Spine1
		{
			OFFSET 0 15 0
			CHANNELS 3 Zrotation Xrotation Yrotation
			JOINT Neck
			{
				OFFSET 0 20 0
				CHANNELS 3 Zrotation Xrotation Yrotation
				JOINT Head
				{
					OFFSET 0 10 0
					CHANNELS 3 Zrotation Xrotation Yrotation
					End Site
					{
						OFFSET 0 15 0
					}
				}
			}
			JOINT LeftArm
			{
				OFFSET 20 15 0
				CHANNELS 3 Zrotation Xrotation Yrotation
				JOINT LeftForeArm
				{
					OFFSET 30 0 0
					CHANNELS 3 Zrotation Xrotation Yrotation
					JOINT LeftHand
					{
						OFFSET 25 0 0
						CHANNELS 3 Zrotation Xrotation Yrotation
						End Site
						{
							OFFSET 10 0 0
						}
					}
				}
			}
			JOINT RightArm
			{
				OFFSET -20 15 0
				CHANNELS 3 Zrotation Xrotation Yrotation
				JOINT RightForeArm
				{
					OFFSET -30 0 0
					CHANNELS 3 Zrotation Xrotation Yrotation
					JOINT RightHand
					{
						OFFSET -25 0 0
						CHANNELS 3 Zrotation Xrotation Yrotation
						End Site
						{
							OFFSET -10 0 0
						}
					}
				}
			}
		}
	}
	JOINT LeftUpLeg
	{
		OFFSET 10 -5 0
		CHANNELS 3 Zrotation Xrotation Yrotation
		JOINT LeftLeg
		{
			OFFSET 0 -45 0
			CHANNELS 3 Zrotation Xrotation Yrotation
			JOINT LeftFoot
			{
				OFFSET 0 -45 0
				CHANNELS 3 Zrotation Xrotation Yrotation
				End Site
				{
					OFFSET 0 -5 12
				}
			}
		}
	}
	JOINT RightUpLeg
	{
		OFFSET -10 -5 0
		CHANNELS 3 Zrotation Xrotation Yrotation
		JOINT RightLeg
		{
			OFFSET 0 -45 0
			CHANNELS 3 Zrotation Xrotation Yrotation
			JOINT RightFoot
			{
				OFFSET 0 -45 0
				CHANNELS 3 Zrotation Xrotation Yrotation
				End Site
				{
					OFFSET 0 -5 12
				}
			}
		}
	}
}
MOTION
Frames: 9
Frame Time: 0.125
`, rootOffsetY)
	// 17 joints: Hips (6) + 16 child joints (3 each) = 54 channels.
	for i := 0; i <= 8; i++ {
		ph := float64(i) / 8.0 * 2.0 * math.Pi
		hx := 2.0 * math.Sin(ph)
		hy := -4.0 * math.Cos(2*ph)
		if zeroRootOffset {
			hy += 100.0
		}
		hz := 60.0 * float64(i) / 8.0
		hipsYaw := 10.0 * math.Sin(ph)
		spineYaw := -12.0 * math.Sin(ph)
		spinePitch := 6.0
		headPitch := 8.0 * math.Cos(ph)
		lArmZ, lArmX := -55.0, 22.0*math.Sin(ph)
		lForeY := 20.0 + 15.0*math.Sin(ph)
		lHandX := 15.0 * math.Cos(ph)
		rArmZ, rArmX := 55.0, -22.0*math.Sin(ph)
		rForeY := -20.0 - 15.0*math.Sin(ph)
		lUpLegX := -28.0 * math.Sin(ph)
		lLegX := 25.0 + 20.0*math.Cos(ph)
		lFootX := -12.0 * math.Sin(ph)
		rUpLegX := 28.0 * math.Sin(ph)
		rLegX := 25.0 - 20.0*math.Cos(ph)
		fmt.Fprintf(&b,
			"%.4f %.4f %.4f 0 0 %.4f "+ // Hips
				"0 %.4f %.4f "+ // Spine
				"0 0 0 "+ // Spine1
				"0 0 0 "+ // Neck
				"0 %.4f 0 "+ // Head
				"%.4f %.4f 0 "+ // LeftArm
				"0 0 %.4f "+ // LeftForeArm
				"0 %.4f 0 "+ // LeftHand
				"%.4f %.4f 0 "+ // RightArm
				"0 0 %.4f "+ // RightForeArm
				"0 0 0 "+ // RightHand
				"0 %.4f 0 "+ // LeftUpLeg
				"0 %.4f 0 "+ // LeftLeg
				"0 %.4f 0 "+ // LeftFoot
				"0 %.4f 0 "+ // RightUpLeg
				"0 %.4f 0 "+ // RightLeg
				"0 0 0\n", // RightFoot
			hx, hy, hz, hipsYaw,
			spinePitch, spineYaw,
			headPitch,
			lArmZ, lArmX,
			lForeY,
			lHandX,
			rArmZ, rArmX,
			rForeY,
			lUpLegX,
			lLegX,
			lFootX,
			rUpLegX,
			rLegX,
		)
	}
	return b.String()
}

func TestLoadBVHRetargetToHumanoidGLTF(t *testing.T) {
	const k = 1.25

	for _, tc := range []struct {
		name           string
		zeroRootOffset bool
	}{
		{"rest-relative non-zero root offset", false},
		{"standard CMU Mixamo zero root offset with floor-space motion", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bvhRig, bvhClip, err := anim3d.LoadBVHWithOptions(strings.NewReader(buildHumanoidBVH(tc.zeroRootOffset)), anim3d.BVHOptions{
				Scale:    0.01,
				ClipName: "mocap_walk",
			})
			if err != nil {
				t.Fatalf("LoadBVHWithOptions: %v", err)
			}
			if bvhRig.JointCount() != 17 {
				t.Fatalf("bvhRig.JointCount = %d, want 17", bvhRig.JointCount())
			}
			if gotY := bvhRig.RestTransform(0).Pos.Y; !(math.Abs(float64(gotY-1.0)) <= 1e-5) {
				t.Fatalf("Hips rest Y = %v, want grounded 1.0", gotY)
			}

			bvhMap, bvhMissing := anim3d.GuessBoneMap(bvhRig.BoneNames())
			if len(bvhMissing) != 0 {
				t.Fatalf("GuessBoneMap(BVH) missing roles: %v", bvhMissing)
			}

			// Build a distinct humanoid glTF target document (A-pose, rolled bones, extra
			// root/clavicles, renamed bones, 1.25x taller) and construct its Rig via NewRig.
			gltfDoc := docFromModelSpace(t, mannequinBones(k))
			dstRig, err := anim3d.NewRig(gltfDoc, 0)
			if err != nil {
				t.Fatalf("NewRig(gltfDoc): %v", err)
			}
			dstMap, dstMissing := anim3d.GuessBoneMap(dstRig.BoneNames())
			if len(dstMissing) != 0 {
				t.Fatalf("GuessBoneMap(glTF) missing roles: %v", dstMissing)
			}

			retargeted, rep, err := anim3d.RetargetWithReport(bvhClip, bvhRig, dstRig, &bvhMap, &dstMap, anim3d.RetargetOptions{})
			if err != nil {
				t.Fatalf("RetargetWithReport: %v", err)
			}
			if len(rep.Roles) != 17 || !rep.RootMotion || !(math.Abs(float64(rep.RootScale-k)) <= 1e-4) {
				t.Fatalf("report = %+v, want 17 roles, RootMotion=true, RootScale=%.2f", rep, k)
			}
			if retargeted.Name != "mocap_walk" || retargeted.Duration != time.Second || retargeted.JointCount != dstRig.JointCount() {
				t.Fatalf("retargeted = name %q dur %v joints %d", retargeted.Name, retargeted.Duration, retargeted.JointCount)
			}

			// Verify hips and end effectors match the scaled BVH positions (grounded, no double height).
			ends := []string{"Hips", "LeftHand", "RightHand", "LeftFoot", "RightFoot", "Head", "LeftLowerArm", "RightLowerLeg"}
			for i := 0; i <= 16; i++ {
				at := time.Duration(i) * 62500 * time.Microsecond
				sp := modelSpacePositions(bvhRig, bvhClip, at)
				dp := modelSpacePositions(dstRig, retargeted, at)
				for _, role := range ends {
					sj, _ := bvhRig.BoneIndex(bvhMap.Bones[role])
					dj, _ := dstRig.BoneIndex(dstMap.Bones[role])
					want := sp[sj].Scale(k)
					if d := dp[dj].Sub(want).Len(); !(d <= 2e-3) {
						t.Errorf("%v: %s at %v, want %v (off by %v)", at, role, dp[dj], want, d)
					}
				}
			}

			// Verify the retargeted clip works cleanly inside anim3d.Library and StateMachine.
			var lib anim3d.Library
			if err := lib.Add(retargeted); err != nil {
				t.Fatalf("Library.Add: %v", err)
			}
			gotClip, ok := lib.Clip("mocap_walk")
			if !ok || gotClip != retargeted {
				t.Fatalf("Library.Clip(%q) = (%v, %v)", "mocap_walk", gotClip, ok)
			}
			sm := anim3d.NewStateMachine("walk")
			sm.AddState(anim3d.State{Name: "walk", Clip: gotClip})
			pose := sm.Update(250 * time.Millisecond)
			if len(pose.Joints) != dstRig.JointCount() {
				t.Fatalf("StateMachine pose joints = %d, want %d", len(pose.Joints), dstRig.JointCount())
			}
		})
	}

	// Grounded root without a Yposition channel (XZ-only or rotation-only) keeps
	// its grounded rest Y during sampling instead of dropping to 0.
	const xzOnly = `HIERARCHY
ROOT Hips
{
	OFFSET 0 0 0
	CHANNELS 5 Xposition Zposition Zrotation Xrotation Yrotation
	JOINT LeftLeg
	{
		OFFSET 0 -100 0
		CHANNELS 3 Zrotation Xrotation Yrotation
	}
}
MOTION
Frames: 2
Frame Time: 0.1
0 0 0 0 0 0 0 0
50 25 0 0 0 0 0 0
`
	xzRig, xzClip, err := anim3d.LoadBVHWithOptions(strings.NewReader(xzOnly), anim3d.BVHOptions{Scale: 0.01})
	if err != nil {
		t.Fatalf("xz-only LoadBVH: %v", err)
	}
	if got := xzRig.RestTransform(0).Pos; got != v3(0, 1, 0) {
		t.Fatalf("xz-only rest pos = %v, want (0, 1, 0)", got)
	}
	if got := xzClip.Sample(100 * time.Millisecond).Joints[0].Pos; got != v3(0.5, 1, 0.25) {
		t.Fatalf("xz-only frame 1 pos = %v, want (0.5, 1, 0.25)", got)
	}
}

func TestRigBoneNamesFiltersNonSkinUnnamedAndDuplicates(t *testing.T) {
	// (a) Skinned glTF with a non-skin mesh node named "Head" at index 0 and an
	// unnamed node alongside skin joints "Hips" and "Head_Bone".
	doc := &gltf.Document{
		Scene: -1,
		Nodes: []gltf.Node{
			{Name: "Head", Mesh: 0, Skin: 0, Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Camera: -1, Light: -1},
			{Name: "", Mesh: -1, Skin: -1, Parent: -1, Children: []int{2}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Camera: -1, Light: -1},
			{Name: "Hips", Mesh: -1, Skin: -1, Parent: 1, Children: []int{3}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Camera: -1, Light: -1},
			{Name: "Head_Bone", Mesh: -1, Skin: -1, Parent: 2, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Camera: -1, Light: -1},
		},
		Skins: []gltf.Skin{{Joints: []int{2, 3}, Skeleton: -1}},
	}
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatalf("NewRig: %v", err)
	}
	wantSkinNames := []string{"Hips", "Head_Bone"}
	if got := rig.BoneNames(); !slices.Equal(got, wantSkinNames) {
		t.Fatalf("skinned Rig.BoneNames() = %v, want %v", got, wantSkinNames)
	}
	if _, ok := rig.BoneIndex("Head"); ok {
		t.Fatalf("non-skin mesh node Head must not be addressable in Rig")
	}

	// (b) Multi-root BVH with duplicate joint names ("Spine1" on both actors).
	const multiRootDup = `HIERARCHY
ROOT ActorA
{
	OFFSET 0 0 0
	CHANNELS 3 Zrotation Xrotation Yrotation
	JOINT Spine1
	{
		OFFSET 0 1 0
		CHANNELS 3 Zrotation Xrotation Yrotation
	}
}
ROOT ActorB
{
	OFFSET 2 0 0
	CHANNELS 3 Zrotation Xrotation Yrotation
	JOINT Spine1
	{
		OFFSET 0 1 0
		CHANNELS 3 Zrotation Xrotation Yrotation
	}
}
MOTION
Frames: 1
Frame Time: 0.04
0 0 0 10 0 0 0 0 0 20 0 0
`
	bvhRig, bvhClip, err := anim3d.LoadBVH(strings.NewReader(multiRootDup))
	if err != nil {
		t.Fatalf("LoadBVH(multiRootDup): %v", err)
	}
	wantBVHNames := []string{"ActorA", "Spine1", "ActorB"}
	if got := bvhRig.BoneNames(); !slices.Equal(got, wantBVHNames) {
		t.Fatalf("multi-root Rig.BoneNames() = %v, want %v", got, wantBVHNames)
	}
	// Both Spine1 tracks are still driven independently by JointIndex 1 and 3.
	if len(bvhClip.Tracks) != 4 {
		t.Fatalf("len(Tracks) = %d, want 4", len(bvhClip.Tracks))
	}
	p := bvhClip.Sample(0)
	if p.Joints[1].Rot == p.Joints[3].Rot {
		t.Fatalf("duplicate-named joints 1 and 3 should have distinct rotations")
	}
}

func TestLoadBVHDegreeReductionPartialPosAndEdgeSyntax(t *testing.T) {
	// Tests: colon-namespaced joint names, partial position channel preserving
	// non-zero unkeyed OFFSET axes, space before ':' in "Frame Time :",
	// missing trailing newline on last frame row, and extreme degree reduction.
	const bvh = "HIERARCHY\n" +
		"ROOT mixamorig:Hips\n" +
		"{\n" +
		"\tOFFSET 10 20 30\n" +
		"\tCHANNELS 2 Yposition Yrotation\n" +
		"}\n" +
		"MOTION\n" +
		"Frames : 2\n" +
		"Frame Time : 0.033\n" +
		"5 3600000000000\n" +
		"-2.5 3600000000090"

	rig, clip, err := anim3d.LoadBVH(strings.NewReader(bvh))
	if err != nil {
		t.Fatalf("LoadBVH: %v", err)
	}
	if idx, ok := rig.BoneIndex("mixamorig:Hips"); !ok || idx != 0 {
		t.Fatalf("mixamorig:Hips = (%d, %v)", idx, ok)
	}
	// Frame 0: Yposition=5 adds to OFFSET (10,20,30) -> (10,25,30); 3.6e12° == 0° (identity).
	p0 := clip.Sample(0)
	if d := p0.Joints[0].Pos.Sub(v3(10, 25, 30)).Len(); !(d <= 1e-5) {
		t.Errorf("frame 0 pos = %v, want (10, 25, 30)", p0.Joints[0].Pos)
	}
	if d := p0.Joints[0].Rot.RotateVec3(v3(1, 0, 0)).Sub(v3(1, 0, 0)).Len(); !(d <= 1e-5) {
		t.Errorf("frame 0 extreme 3.6e12° rot moved +X to %v, want (1, 0, 0)", p0.Joints[0].Rot.RotateVec3(v3(1, 0, 0)))
	}
	// Frame 1: Yposition=-2.5 -> (10, 17.5, 30); 3.6e12+90° == +90° around +Y (+X -> -Z).
	p1 := clip.Sample(clip.Duration)
	if d := p1.Joints[0].Pos.Sub(v3(10, 17.5, 30)).Len(); !(d <= 1e-5) {
		t.Errorf("frame 1 pos = %v, want (10, 17.5, 30)", p1.Joints[0].Pos)
	}
	if d := p1.Joints[0].Rot.RotateVec3(v3(1, 0, 0)).Sub(v3(0, 0, -1)).Len(); !(d <= 1e-5) {
		t.Errorf("frame 1 extreme 3.6e12+90° rot moved +X to %v, want (0, 0, -1)", p1.Joints[0].Rot.RotateVec3(v3(1, 0, 0)))
	}
}

func TestLoadBVHLineNumbersOnTruncatedMotionAndMissingFrameTime(t *testing.T) {
	// Missing Frame Time: reports the Frames: line (line 8).
	const missingFT = "HIERARCHY\nROOT Hips\n{\n\tOFFSET 0 0 0\n\tCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 2\n"
	_, _, err := anim3d.LoadBVH(strings.NewReader(missingFT))
	le, ok := loaderr.As(err)
	if !ok || !errors.Is(err, anim3d.ErrBVH) || le.Line != 8 {
		t.Fatalf("missing Frame Time err = %v (loaderr %+v), want Line 8", err, le)
	}

	// Truncated motion at frame 0 (0 frame lines): reports Frame Time: line (line 9), never 0.
	const frame0EOF = "HIERARCHY\nROOT Hips\n{\n\tOFFSET 0 0 0\n\tCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 2\nFrame Time: 0.04\n"
	_, _, err = anim3d.LoadBVH(strings.NewReader(frame0EOF))
	le, ok = loaderr.As(err)
	if !ok || !errors.Is(err, anim3d.ErrBVH) || le.Line != 9 {
		t.Fatalf("frame-0 EOF err = %v (loaderr %+v), want Line 9", err, le)
	}

	// Truncated motion after frame 0 (line 10): reports line 10.
	const frame1EOF = frame0EOF + "15.0\n"
	_, _, err = anim3d.LoadBVH(strings.NewReader(frame1EOF))
	le, ok = loaderr.As(err)
	if !ok || !errors.Is(err, anim3d.ErrBVH) || le.Line != 10 {
		t.Fatalf("frame-1 EOF err = %v (loaderr %+v), want Line 10", err, le)
	}
}

func TestGuessBoneMapBVHAliases(t *testing.T) {
	// BVH skeleton using LowerBack/UpperBack, LeftHip/LeftKnee/LeftAnkle, LeftWrist.
	bvhBones := []string{
		"Hips", "LowerBack", "UpperBack", "Neck", "Head",
		"LeftHumerus", "LeftRadius", "LeftWrist",
		"RightHumerus", "RightRadius", "RightWrist",
		"LeftHip", "LeftKnee", "LeftAnkle",
		"RightHip", "RightKnee", "RightAnkle",
	}
	m, missing := anim3d.GuessBoneMap(bvhBones)
	if len(missing) != 0 {
		t.Fatalf("GuessBoneMap(BVH aliases) missing: %v", missing)
	}
	want := map[string]string{
		"Hips":          "Hips",
		"Spine":         "LowerBack",
		"Chest":         "UpperBack",
		"Neck":          "Neck",
		"Head":          "Head",
		"LeftUpperArm":  "LeftHumerus",
		"LeftLowerArm":  "LeftRadius",
		"LeftHand":      "LeftWrist",
		"RightUpperArm": "RightHumerus",
		"RightLowerArm": "RightRadius",
		"RightHand":     "RightWrist",
		"LeftUpperLeg":  "LeftHip",
		"LeftLowerLeg":  "LeftKnee",
		"LeftFoot":      "LeftAnkle",
		"RightUpperLeg": "RightHip",
		"RightLowerLeg": "RightKnee",
		"RightFoot":     "RightAnkle",
	}
	for role, bone := range want {
		if m.Bones[role] != bone {
			t.Errorf("Bones[%s] = %q, want %q", role, m.Bones[role], bone)
		}
	}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Side isolation: "Hip" never fills LeftUpperLeg, "LeftHip" never fills Hips,
	// and LeftUpLeg / LeftThigh take priority over LeftHip.
	if m, _ := anim3d.GuessBoneMap([]string{"Hip"}); m.Bones["Hips"] != "Hip" || m.Bones["LeftUpperLeg"] != "" {
		t.Fatalf("Hip isolation = %v", m.Bones)
	}
	if m, _ := anim3d.GuessBoneMap([]string{"LeftHip"}); m.Bones["Hips"] != "" || m.Bones["LeftUpperLeg"] != "LeftHip" {
		t.Fatalf("LeftHip isolation = %v", m.Bones)
	}
	if m, _ := anim3d.GuessBoneMap([]string{"Hips", "LeftHip", "LeftUpLeg"}); m.Bones["Hips"] != "Hips" || m.Bones["LeftUpperLeg"] != "LeftUpLeg" {
		t.Fatalf("LeftUpLeg priority over LeftHip = %v", m.Bones)
	}
	if m, _ := anim3d.GuessBoneMap([]string{"Hips", "LeftHip", "LeftThigh"}); m.Bones["Hips"] != "Hips" || m.Bones["LeftUpperLeg"] != "LeftThigh" {
		t.Fatalf("LeftThigh priority over LeftHip = %v", m.Bones)
	}
}

type repeatByteReader struct {
	b   byte
	rem int
}

func (r *repeatByteReader) Read(p []byte) (int, error) {
	if r.rem <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.rem)
	for i := range n {
		p[i] = r.b
	}
	r.rem -= n
	return n, nil
}

func TestLoadBVHMalformedInputs(t *testing.T) {
	// Build a deeply nested BVH exceeding maxBVHDepth (128).
	var deep strings.Builder
	deep.WriteString("HIERARCHY\nROOT J0\n{\nOFFSET 0 0 0\nCHANNELS 0\n")
	for i := 1; i <= 140; i++ {
		fmt.Fprintf(&deep, "JOINT J%d\n{\nOFFSET 0 1 0\nCHANNELS 0\n", i)
	}
	for range 141 {
		deep.WriteString("}\n")
	}
	deep.WriteString("MOTION\nFrames: 0\nFrame Time: 0.033\n")

	// Build a flat BVH exceeding maxBVHJoints (4096).
	var tooManyJoints strings.Builder
	tooManyJoints.WriteString("HIERARCHY\nROOT R0\n{\nOFFSET 0 0 0\nCHANNELS 0\n")
	for i := 1; i <= 4100; i++ {
		fmt.Fprintf(&tooManyJoints, "JOINT J%d\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\n", i)
	}
	tooManyJoints.WriteString("}\nMOTION\nFrames: 0\nFrame Time: 0.033\n")

	cases := []struct {
		name  string
		input string
	}{
		{"empty", ""},
		{"comments only", "# just a comment\n\n"},
		{"missing hierarchy", "ROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"no root", "HIERARCHY\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"missing motion", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\n"},
		{"missing root name", "HIERARCHY\nROOT\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"missing opening brace", "HIERARCHY\nROOT Hips\nOFFSET 0 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"unclosed brace", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"extra closing brace", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"deep nesting DoS", deep.String()},
		{"too many joints DoS", tooManyJoints.String()},
		{"missing offset", "HIERARCHY\nROOT Hips\n{\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"duplicate offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nOFFSET 0 1 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"short offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 1\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"nan offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 NaN 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"inf offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 Inf 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"float32 overflow offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 1e40 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"missing channels", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"duplicate channels line", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"negative channel count", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS -1\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"too many channels", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 7 Xposition Yposition Zposition Xrotation Yrotation Zrotation Xscale\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"channel count mismatch", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Xrotation Yrotation\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"unknown channel", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xscale\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"duplicate channel", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 2 Xrotation Xrotation\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"end site missing offset", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nEnd Site\n{\n}\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"end site with channels", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nEnd Site\n{\nOFFSET 0 1 0\nCHANNELS 0\n}\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"nested joint inside end site", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nEnd Site\n{\nOFFSET 0 1 0\nJOINT Bad\n{\nOFFSET 0 1 0\nCHANNELS 0\n}\n}\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"nested end site inside end site", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\nEnd Site\n{\nOFFSET 0 1 0\nEnd Site\n{\nOFFSET 0 1 0\n}\n}\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"offset after child", "HIERARCHY\nROOT Hips\n{\nCHANNELS 0\nEnd Site\n{\nOFFSET 0 1 0\n}\nOFFSET 0 0 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"},
		{"negative frames", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: -5\nFrame Time: 0.03\n"},
		{"huge frames DoS", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 2000000\nFrame Time: 0.03\n"},
		{"zero frame time", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0\n0\n"},
		{"negative frame time", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: -0.01\n0\n"},
		{"nan frame time", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: NaN\n0\n"},
		{"inf frame time", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: +Inf\n0\n"},
		{"overflow frame time", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 2\nFrame Time: 1e300\n0\n1\n"},
		{"truncated frames", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Zrotation Xrotation Yrotation\n}\nMOTION\nFrames: 3\nFrame Time: 0.03\n0 0 0\n1 2 3\n"},
		{"truncated frame row", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Zrotation Xrotation Yrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n0 0\n"},
		{"extra column in frame row", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Zrotation Xrotation Yrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n0 0 0 4\n"},
		{"extra trailing frame row", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n0\n1\n"},
		{"nan sample", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\nNaN\n"},
		{"inf sample", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n-Inf\n"},
		{"non-numeric sample", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xrotation\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\nabc\n"},
		{"float32 overflow sample", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 1 Xposition\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n1e40\n"},
		{"float32 overflow offset plus channel", "HIERARCHY\nROOT Hips\n{\nOFFSET 3e38 0 0\nCHANNELS 1 Xposition\n}\nMOTION\nFrames: 1\nFrame Time: 0.03\n3e38\n"},
		{"allocation bomb huge frames no data", "HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Zrotation Xrotation Yrotation\n}\nMOTION\nFrames: 999999\nFrame Time: 0.01\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig, clip, err := anim3d.LoadBVH(strings.NewReader(tc.input))
			if err == nil {
				t.Fatalf("LoadBVH(%s) succeeded (rig=%v clip=%v), want error", tc.name, rig, clip)
			}
			if !errors.Is(err, anim3d.ErrBVH) {
				t.Fatalf("LoadBVH(%s) err = %v, want wrapping ErrBVH", tc.name, err)
			}
			if _, ok := loaderr.As(err); !ok {
				t.Fatalf("LoadBVH(%s) err %T is not a *loaderr.Error", tc.name, err)
			}
		})
	}

	// Scaled OFFSET float32 overflow (1e30 * Scale 1e10).
	const scaledOverflow = "HIERARCHY\nROOT Hips\n{\nOFFSET 1e30 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.03\n"
	if _, _, err := anim3d.LoadBVHWithOptions(strings.NewReader(scaledOverflow), anim3d.BVHOptions{Scale: 1e10}); !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("scaled offset overflow err = %v, want ErrBVH", err)
	}

	// Over-limit stream (>64 MiB) rejected cleanly without silent truncation.
	oversize := &repeatByteReader{b: ' ', rem: (64 << 20) + 1}
	if _, _, err := anim3d.LoadBVH(oversize); !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("oversize stream err = %v, want ErrBVH", err)
	} else if !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize stream err = %q, want size-limit error", err.Error())
	}

	// Nil reader and invalid Scale options.
	if _, _, err := anim3d.LoadBVH(nil); !errors.Is(err, anim3d.ErrBVH) {
		t.Fatalf("nil reader err = %v, want ErrBVH", err)
	}
	for _, badScale := range []float32{-1, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		_, _, err := anim3d.LoadBVHWithOptions(strings.NewReader("HIERARCHY\n"), anim3d.BVHOptions{Scale: badScale})
		if !errors.Is(err, anim3d.ErrBVH) {
			t.Fatalf("Scale=%v err = %v, want ErrBVH", badScale, err)
		}
	}
}

func FuzzLoadBVH(f *testing.F) {
	f.Add([]byte(buildHumanoidBVH(false)))
	f.Add([]byte(buildHumanoidBVH(true)))
	f.Add([]byte("HIERARCHY\nROOT Hips\n{\nOFFSET 0 1 0\nCHANNELS 6 Xposition Yposition Zposition Zrotation Xrotation Yrotation\nEnd Site\n{\nOFFSET 0 1 0\n}\n}\nMOTION\nFrames: 2\nFrame Time: 0.033\n0 0 0 0 0 0\n1 2 3 45 90 180\n"))
	f.Add([]byte("HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 0\n}\nMOTION\nFrames: 0\nFrame Time: 0.01\n"))
	f.Add([]byte("HIERARCHY\nROOT Hips\n{\nOFFSET 0 0 0\nCHANNELS 3 Xrotation Yrotation Zrotation\n}\nMOTION\nFrames: 999999\nFrame Time: 0.01\n"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			rig  *anim3d.Rig
			clip *anim3d.Clip
			err  error
		)
		fuzztest.CheckAlloc(t, "LoadBVH", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
			rig, clip, err = anim3d.LoadBVH(bytes.NewReader(data))
		})
		if err != nil {
			if !errors.Is(err, anim3d.ErrBVH) {
				t.Fatalf("error %v does not wrap ErrBVH", err)
			}
			return
		}
		if rig == nil || clip == nil {
			t.Fatalf("nil rig or clip without error")
		}
		if rig.JointCount() <= 0 || clip.JointCount != rig.JointCount() {
			t.Fatalf("invalid joint counts rig=%d clip=%d", rig.JointCount(), clip.JointCount)
		}
		for _, tr := range clip.Tracks {
			for i, rk := range tr.Rotations {
				if i > 0 && !(tr.Rotations[i-1].Value.Dot(rk.Value) >= -1e-4) {
					t.Fatalf("rotation hemisphere discontinuity at track %d frame %d", tr.JointIndex, i)
				}
			}
		}
		_ = clip.Sample(0)
		_ = clip.Sample(clip.Duration)
	})
}

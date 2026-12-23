package anim3d_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// retargetBone is one joint of a test rig given in model space: its name, parent name ("" for a root), rest position and rest rotation.
type retargetBone struct {
	name, parent string
	pos          math3d.Vec3
	rot          math3d.Quat
}

// rigFromModelSpace builds a Rig whose rest pose puts each bone at its model-space position and rotation.
func rigFromModelSpace(t *testing.T, bones []retargetBone) *anim3d.Rig {
	t.Helper()
	index := map[string]int{}
	for i, b := range bones {
		index[b.name] = i
	}
	descs := make([]anim3d.BoneDesc, len(bones))
	for i, b := range bones {
		rot := b.rot
		if rot == (math3d.Quat{}) {
			rot = math3d.QuatIdentity()
		}
		world := math3d.Transform{Pos: b.pos, Rot: rot, Scale: math3d.Vec3One()}
		parent := -1
		local := world
		if b.parent != "" {
			parent = index[b.parent]
			p := bones[parent]
			prot := p.rot
			if prot == (math3d.Quat{}) {
				prot = math3d.QuatIdentity()
			}
			local = math3d.Transform{Pos: p.pos, Rot: prot, Scale: math3d.Vec3One()}.Inverse().Mul(world)
		}
		descs[i] = anim3d.BoneDesc{Name: b.name, Parent: parent, Rest: local}
	}
	rig, err := anim3d.NewRigFromBones(descs)
	if err != nil {
		t.Fatal(err)
	}
	return rig
}

func v3(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z} }

// mixamoTPose is a source rig in a T-pose with Mixamo's names, every rest rotation the identity, 1.8 tall with the hips at 1.
func mixamoTPose(t *testing.T) *anim3d.Rig {
	return rigFromModelSpace(t, []retargetBone{
		{name: "mixamorig:Hips", pos: v3(0, 1, 0)},
		{name: "mixamorig:Spine", parent: "mixamorig:Hips", pos: v3(0, 1.15, 0)},
		{name: "mixamorig:Spine1", parent: "mixamorig:Spine", pos: v3(0, 1.3, 0)},
		{name: "mixamorig:Neck", parent: "mixamorig:Spine1", pos: v3(0, 1.5, 0)},
		{name: "mixamorig:Head", parent: "mixamorig:Neck", pos: v3(0, 1.6, 0)},
		{name: "mixamorig:LeftArm", parent: "mixamorig:Spine1", pos: v3(0.2, 1.45, 0)},
		{name: "mixamorig:LeftForeArm", parent: "mixamorig:LeftArm", pos: v3(0.5, 1.45, 0)},
		{name: "mixamorig:LeftHand", parent: "mixamorig:LeftForeArm", pos: v3(0.75, 1.45, 0)},
		{name: "mixamorig:RightArm", parent: "mixamorig:Spine1", pos: v3(-0.2, 1.45, 0)},
		{name: "mixamorig:RightForeArm", parent: "mixamorig:RightArm", pos: v3(-0.5, 1.45, 0)},
		{name: "mixamorig:RightHand", parent: "mixamorig:RightForeArm", pos: v3(-0.75, 1.45, 0)},
		{name: "mixamorig:LeftUpLeg", parent: "mixamorig:Hips", pos: v3(0.1, 0.95, 0)},
		{name: "mixamorig:LeftLeg", parent: "mixamorig:LeftUpLeg", pos: v3(0.1, 0.5, 0)},
		{name: "mixamorig:LeftFoot", parent: "mixamorig:LeftLeg", pos: v3(0.1, 0.05, 0)},
		{name: "mixamorig:LeftToeBase", parent: "mixamorig:LeftFoot", pos: v3(0.1, 0, 0.12)},
		{name: "mixamorig:RightUpLeg", parent: "mixamorig:Hips", pos: v3(-0.1, 0.95, 0)},
		{name: "mixamorig:RightLeg", parent: "mixamorig:RightUpLeg", pos: v3(-0.1, 0.5, 0)},
		{name: "mixamorig:RightFoot", parent: "mixamorig:RightLeg", pos: v3(-0.1, 0.05, 0)},
		{name: "mixamorig:RightToeBase", parent: "mixamorig:RightFoot", pos: v3(-0.1, 0, 0.12)},
	})
}

// mannequinAPose is the source rig scaled by k, under an extra root, with clavicles the source does not have, the arms in an A-pose 45 degrees down, other names, another bone order and a rest rotation (roll) on every bone.
func mannequinAPose(t *testing.T, k float32) *anim3d.Rig {
	// rigFromModelSpace needs parents before children only for its index; it takes them in any order.
	return rigFromModelSpace(t, mannequinBones(k))
}

// mannequinBones lists mannequinAPose's bones.
func mannequinBones(k float32) []retargetBone {
	down := float32(math.Sqrt2 / 2)
	arm := func(side float32, along float32) math3d.Vec3 {
		return v3(side*(0.2+along*down), 1.45-along*down, 0).Scale(k)
	}
	roll := func(i int) math3d.Quat {
		return math3d.QuatFromAxisAngle(v3(float32(i%3), 1, float32(i%2)).Norm(), 0.4+0.3*float32(i))
	}
	bones := []retargetBone{
		{name: "root"},
		{name: "thigh_r", parent: "pelvis", pos: v3(-0.1, 0.95, 0).Scale(k)},
		{name: "calf_r", parent: "thigh_r", pos: v3(-0.1, 0.5, 0).Scale(k)},
		{name: "foot_r", parent: "calf_r", pos: v3(-0.1, 0.05, 0).Scale(k)},
		{name: "pelvis", parent: "root", pos: v3(0, 1, 0).Scale(k)},
		{name: "thigh_l", parent: "pelvis", pos: v3(0.1, 0.95, 0).Scale(k)},
		{name: "calf_l", parent: "thigh_l", pos: v3(0.1, 0.5, 0).Scale(k)},
		{name: "foot_l", parent: "calf_l", pos: v3(0.1, 0.05, 0).Scale(k)},
		{name: "spine_01", parent: "pelvis", pos: v3(0, 1.15, 0).Scale(k)},
		{name: "spine_02", parent: "spine_01", pos: v3(0, 1.3, 0).Scale(k)},
		{name: "clavicle_r", parent: "spine_02", pos: v3(-0.08, 1.43, 0).Scale(k)},
		{name: "upperarm_r", parent: "clavicle_r", pos: arm(-1, 0)},
		{name: "lowerarm_r", parent: "upperarm_r", pos: arm(-1, 0.3)},
		{name: "hand_r", parent: "lowerarm_r", pos: arm(-1, 0.55)},
		{name: "clavicle_l", parent: "spine_02", pos: v3(0.08, 1.43, 0).Scale(k)},
		{name: "upperarm_l", parent: "clavicle_l", pos: arm(1, 0)},
		{name: "lowerarm_l", parent: "upperarm_l", pos: arm(1, 0.3)},
		{name: "hand_l", parent: "lowerarm_l", pos: arm(1, 0.55)},
		{name: "neck_01", parent: "spine_02", pos: v3(0, 1.5, 0).Scale(k)},
		{name: "head", parent: "neck_01", pos: v3(0, 1.6, 0).Scale(k)},
	}
	for i := range bones {
		bones[i].rot = roll(i)
	}
	return bones
}

var (
	mixamoMap = anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{
		"Hips": "mixamorig:Hips", "Spine": "mixamorig:Spine", "Chest": "mixamorig:Spine1", "Neck": "mixamorig:Neck", "Head": "mixamorig:Head",
		"LeftUpperArm": "mixamorig:LeftArm", "LeftLowerArm": "mixamorig:LeftForeArm", "LeftHand": "mixamorig:LeftHand",
		"RightUpperArm": "mixamorig:RightArm", "RightLowerArm": "mixamorig:RightForeArm", "RightHand": "mixamorig:RightHand",
		"LeftUpperLeg": "mixamorig:LeftUpLeg", "LeftLowerLeg": "mixamorig:LeftLeg", "LeftFoot": "mixamorig:LeftFoot",
		"RightUpperLeg": "mixamorig:RightUpLeg", "RightLowerLeg": "mixamorig:RightLeg", "RightFoot": "mixamorig:RightFoot",
	}}
	mannequinMap = anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{
		"Hips": "pelvis", "Spine": "spine_01", "Chest": "spine_02", "Neck": "neck_01", "Head": "head",
		"LeftUpperArm": "upperarm_l", "LeftLowerArm": "lowerarm_l", "LeftHand": "hand_l",
		"RightUpperArm": "upperarm_r", "RightLowerArm": "lowerarm_r", "RightHand": "hand_r",
		"LeftUpperLeg": "thigh_l", "LeftLowerLeg": "calf_l", "LeftFoot": "foot_l",
		"RightUpperLeg": "thigh_r", "RightLowerLeg": "calf_r", "RightFoot": "foot_r",
	}}
)

// walkClip is a one-second walk on mixamoTPose: the hips move forward and bob, the legs swing and bend, the spine twists, and the arms drop from the T-pose and swing.
func walkClip(t *testing.T, rig *anim3d.Rig) *anim3d.Clip {
	t.Helper()
	joint := func(name string) int {
		j, ok := rig.BoneIndex(name)
		if !ok {
			t.Fatalf("no bone %q", name)
		}
		return j
	}
	keys := func(f func(phase float64) math3d.Quat) []anim3d.QuatKeyframe {
		var out []anim3d.QuatKeyframe
		for i := 0; i <= 8; i++ {
			out = append(out, anim3d.QuatKeyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: f(float64(i) / 8 * 2 * math.Pi)})
		}
		return out
	}
	about := func(axis math3d.Vec3, rad float64) math3d.Quat { return math3d.QuatFromAxisAngle(axis, float32(rad)) }
	x, y, z := v3(1, 0, 0), v3(0, 1, 0), v3(0, 0, 1)
	var hips []anim3d.Vec3Keyframe
	for i := 0; i <= 8; i++ {
		ph := float64(i) / 8 * 2 * math.Pi
		hips = append(hips, anim3d.Vec3Keyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: v3(0.02*float32(math.Sin(ph)), 1-0.04*float32(math.Cos(2*ph)), 0.6*float32(i)/8)})
	}
	clip := &anim3d.Clip{Name: "walk", Duration: time.Second, Loop: true, JointCount: rig.JointCount(), Tracks: []anim3d.JointTrack{
		{JointIndex: joint("mixamorig:Hips"), Translations: hips, Rotations: keys(func(p float64) math3d.Quat { return about(y, 0.15*math.Sin(p)) })},
		{JointIndex: joint("mixamorig:Spine"), Rotations: keys(func(p float64) math3d.Quat { return about(y, -0.2*math.Sin(p)).Mul(about(x, 0.1)) })},
		{JointIndex: joint("mixamorig:Head"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.1*math.Cos(p)) })},
		{JointIndex: joint("mixamorig:LeftUpLeg"), Rotations: keys(func(p float64) math3d.Quat { return about(x, -0.5*math.Sin(p)) })},
		{JointIndex: joint("mixamorig:LeftLeg"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.4+0.4*math.Cos(p)) })},
		{JointIndex: joint("mixamorig:LeftFoot"), Rotations: keys(func(p float64) math3d.Quat { return about(x, -0.2*math.Sin(p)) })},
		{JointIndex: joint("mixamorig:RightUpLeg"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.5*math.Sin(p)) })},
		{JointIndex: joint("mixamorig:RightLeg"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.4-0.4*math.Cos(p)) })},
		{JointIndex: joint("mixamorig:LeftArm"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.4*math.Sin(p)).Mul(about(z, -1.2)) })},
		{JointIndex: joint("mixamorig:LeftForeArm"), Rotations: keys(func(p float64) math3d.Quat { return about(y, 0.3+0.2*math.Sin(p)) })},
		{JointIndex: joint("mixamorig:LeftHand"), Rotations: keys(func(p float64) math3d.Quat { return about(x, 0.3*math.Cos(p)) })},
		{JointIndex: joint("mixamorig:RightArm"), Rotations: keys(func(p float64) math3d.Quat { return about(x, -0.4*math.Sin(p)).Mul(about(z, 1.2)) })},
		{JointIndex: joint("mixamorig:RightForeArm"), Rotations: keys(func(p float64) math3d.Quat { return about(y, -0.3-0.2*math.Sin(p)) })},
	}}
	// Seed the channels a track leaves empty from the rest pose, as ClipFromGLTF does.
	for i := range clip.Tracks {
		tr := &clip.Tracks[i]
		rest := rig.RestTransform(tr.JointIndex)
		if len(tr.Translations) == 0 {
			tr.Translations = []anim3d.Vec3Keyframe{{Value: rest.Pos}}
		}
		tr.Scales = []anim3d.Vec3Keyframe{{Value: rest.Scale}}
	}
	return clip
}

// modelSpacePositions returns every joint's model-space position for pose, starting from the rig's rest pose for joints the pose leaves at identity.
func modelSpacePositions(rig *anim3d.Rig, clip *anim3d.Clip, at time.Duration) []math3d.Vec3 {
	local := rig.RestPose().Joints
	for _, tr := range clip.Tracks {
		local[tr.JointIndex] = clip.SampleJoint(tr.JointIndex, at)
	}
	world := make([]math3d.Transform, len(local))
	done := make([]bool, len(local))
	var resolve func(j int) math3d.Transform
	resolve = func(j int) math3d.Transform {
		if done[j] {
			return world[j]
		}
		w := local[j]
		if p := rig.Parent(j); p >= 0 {
			w = resolve(p).Mul(w)
		}
		world[j], done[j] = w, true
		return w
	}
	out := make([]math3d.Vec3, len(local))
	for j := range local {
		out[j] = resolve(j).Pos
	}
	return out
}

// TestRetargetMatchesEndEffectorsAcrossRigs is #1408's acceptance test: a walk authored on one rig plays on a second rig with renamed and reordered bones, extra bones, rolled bone axes, an A-pose instead of a T-pose and 1.25 times the size, and the hands, feet and head land where the source's do, scaled by 1.25.
func TestRetargetMatchesEndEffectorsAcrossRigs(t *testing.T) {
	const k = 1.25
	src := mixamoTPose(t)
	dst := mannequinAPose(t, k)
	walk := walkClip(t, src)
	out, err := anim3d.Retarget(walk, src, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if out.Name != "walk" || out.Duration != time.Second || !out.Loop || out.JointCount != dst.JointCount() {
		t.Fatalf("retargeted clip = %q %v loop %v joints %d", out.Name, out.Duration, out.Loop, out.JointCount)
	}
	if n := len(out.Tracks); n != 17 {
		t.Fatalf("%d tracks, want one per mapped role (17)", n)
	}
	ends := []string{"LeftHand", "RightHand", "LeftFoot", "RightFoot", "Head", "LeftLowerArm", "RightLowerLeg"}
	for i := 0; i <= 8; i++ {
		at := time.Duration(i) * 125 * time.Millisecond
		sp := modelSpacePositions(src, walk, at)
		dp := modelSpacePositions(dst, out, at)
		for _, role := range ends {
			sj, _ := src.BoneIndex(mixamoMap.Bones[role])
			dj, _ := dst.BoneIndex(mannequinMap.Bones[role])
			want := sp[sj].Scale(k)
			if d := dp[dj].Sub(want).Len(); !(d <= 1e-4) {
				t.Errorf("%v: %s at %v, want %v (off by %v)", at, role, dp[dj], want, d)
			}
		}
	}
	// The source's rest pose is a T-pose, so its rest maps to a T-pose on the A-pose rig: arms level, not hanging.
	still := &anim3d.Clip{Name: "rest", Duration: time.Second, JointCount: src.JointCount()}
	rest, err := anim3d.Retarget(still, src, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dp := modelSpacePositions(dst, rest, 0)
	hand, _ := dst.BoneIndex("hand_l")
	if want := v3(0.75, 1.45, 0).Scale(k); !(dp[hand].Sub(want).Len() <= 1e-4) {
		t.Fatalf("left hand at the source rest = %v, want the T-pose's %v", dp[hand], want)
	}
}

func TestRetargetFrameRateAndUnmappedBones(t *testing.T) {
	src := mixamoTPose(t)
	dst := mannequinAPose(t, 1)
	partial := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{"Hips": "pelvis", "LeftUpperLeg": "thigh_l"}}
	out, err := anim3d.Retarget(walkClip(t, src), src, dst, &mixamoMap, &partial, anim3d.RetargetOptions{FrameRate: 30})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Tracks) != 2 {
		t.Fatalf("%d tracks, want Hips and LeftUpperLeg only", len(out.Tracks))
	}
	for _, tr := range out.Tracks {
		if n := len(tr.Rotations); n != 31 {
			t.Fatalf("joint %d has %d rotation keys, want 31 at 30 fps over 1s", tr.JointIndex, n)
		}
	}
	// A bone with no role keeps its rest local transform.
	calf, _ := dst.BoneIndex("calf_l")
	if got := out.SampleJoint(calf, 500*time.Millisecond); got != math3d.TransformIdentity() {
		t.Fatalf("calf_l has a track: %v", got)
	}
}

func TestRetargetRefusesBadMaps(t *testing.T) {
	src := mixamoTPose(t)
	dst := mannequinAPose(t, 1)
	walk := walkClip(t, src)
	with := func(edit func(m *anim3d.BoneMap)) *anim3d.BoneMap {
		m := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{}}
		for k, v := range mannequinMap.Bones {
			m.Bones[k] = v
		}
		edit(&m)
		return &m
	}
	for _, tc := range []struct {
		name string
		m    *anim3d.BoneMap
		want string
	}{
		{"unknown bone", with(func(m *anim3d.BoneMap) { m.Bones["LeftHand"] = "hand_left" }), `maps LeftHand to bone "hand_left", which the destination rig does not have`},
		{"unknown role", with(func(m *anim3d.BoneMap) { m.Bones["Tail"] = "root" }), `role "Tail" is not a humanoid role`},
		{"other profile's roles", with(func(m *anim3d.BoneMap) { m.Profile = "quadruped" }), `role "LeftFoot" is not a quadruped role`},
		{"unknown profile", with(func(m *anim3d.BoneMap) { m.Profile = "spider" }), `profile "spider" is not built in`},
		{"two roles on one bone", with(func(m *anim3d.BoneMap) { m.Bones["RightHand"] = "hand_l" }), `maps both LeftHand and RightHand to bone "hand_l"`},
		{"invalid", with(func(m *anim3d.BoneMap) { m.Version = 2 }), "destination bone map"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := anim3d.Retarget(walk, src, dst, &mixamoMap, tc.m, anim3d.RetargetOptions{})
			if !errors.Is(err, anim3d.ErrRetarget) || !errors.Is(err, anim3d.ErrTargetBoneMap) || errors.Is(err, anim3d.ErrSourceBoneMap) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Retarget error = %v, want ErrRetarget and ErrTargetBoneMap containing %q", err, tc.want)
			}
		})
	}
	if _, err := anim3d.Retarget(walk, src, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{FrameRate: -1}); !errors.Is(err, anim3d.ErrRetarget) {
		t.Fatalf("negative frame rate: %v", err)
	}
	if _, err := anim3d.Retarget(walk, dst, src, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{}); !errors.Is(err, anim3d.ErrRetarget) || !errors.Is(err, anim3d.ErrSourceBoneMap) {
		t.Fatalf("swapped rigs: %v, want ErrRetarget and ErrSourceBoneMap", err)
	}
}

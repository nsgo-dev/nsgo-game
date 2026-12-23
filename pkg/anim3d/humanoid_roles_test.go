package anim3d_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// shoulderRig is an upper body whose left clavicle rests raised by lift radians above level, scaled by k and with a rest roll on every bone, and whose arm then runs level along +X.
func shoulderRig(t *testing.T, lift, k float32, roll bool) *anim3d.Rig {
	clav := v3(0.03, 1.42, 0)
	upper := clav.Add(v3(float32(math.Cos(float64(lift))), float32(math.Sin(float64(lift))), 0).Scale(0.15))
	bones := []retargetBone{
		{name: "hips", pos: v3(0, 1, 0)},
		{name: "spine", parent: "hips", pos: v3(0, 1.15, 0)},
		{name: "chest", parent: "spine", pos: v3(0, 1.3, 0)},
		{name: "clavicle_l", parent: "chest", pos: clav},
		{name: "upperarm_l", parent: "clavicle_l", pos: upper},
		{name: "lowerarm_l", parent: "upperarm_l", pos: upper.Add(v3(0.3, 0, 0))},
		{name: "hand_l", parent: "lowerarm_l", pos: upper.Add(v3(0.55, 0, 0))},
	}
	for i := range bones {
		bones[i].pos = bones[i].pos.Scale(k)
		if roll {
			bones[i].rot = math3d.QuatFromAxisAngle(v3(float32(i%2), 1, float32(i%3)).Norm(), 0.3+0.4*float32(i))
		}
	}
	return rigFromModelSpace(t, bones)
}

// angleBetween returns the angle in radians between a and b.
func angleBetween(a, b math3d.Vec3) float64 {
	return math.Acos(math.Max(-1, math.Min(1, float64(a.Norm().Dot(b.Norm())))))
}

// TestRetargetShoulderRestsApart is #4236's second acceptance test: a clip raising the clavicle plays between two rigs whose clavicles rest 20 degrees apart, mapped as the LeftShoulder role or as a one-bone chain, and the destination clavicle lifts to where the source's does, its angle from the source's rest within 1e-3 rad of the source's own lift, with the arm below it still following.
func TestRetargetShoulderRestsApart(t *testing.T) {
	const k = 1.2
	src := shoulderRig(t, 0, 1, false)
	dst := shoulderRig(t, 20*math.Pi/180, k, true)
	clav, _ := src.BoneIndex("clavicle_l")
	chest, _ := src.BoneIndex("chest")
	lift := func(rad float64) math3d.Quat { return math3d.QuatFromAxisAngle(v3(0, 0, 1), float32(rad)) }
	clip := &anim3d.Clip{Name: "shrug", Duration: time.Second, JointCount: src.JointCount(), Tracks: []anim3d.JointTrack{
		{JointIndex: clav, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(clav).Pos}}, Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}, Rotations: []anim3d.QuatKeyframe{
			{Time: 0, Value: lift(0)}, {Time: 500 * time.Millisecond, Value: lift(0.5)}, {Time: time.Second, Value: lift(0.2).Mul(math3d.QuatFromAxisAngle(v3(0, 1, 0), 0.3))},
		}},
		{JointIndex: chest, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(chest).Pos}}, Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}, Rotations: []anim3d.QuatKeyframe{
			{Time: 0, Value: math3d.QuatIdentity()}, {Time: time.Second, Value: math3d.QuatFromAxisAngle(v3(0, 1, 0), 0.4)},
		}},
	}}
	body := map[string]string{"Hips": "hips", "Spine": "spine", "Chest": "chest", "LeftUpperArm": "upperarm_l", "LeftLowerArm": "lowerarm_l", "LeftHand": "hand_l"}
	newMap := func(asRole bool) *anim3d.BoneMap {
		m := &anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: anim3d.ProfileHumanoid, Bones: map[string]string{}}
		for role, bone := range body {
			m.Bones[role] = bone
		}
		if asRole {
			m.Bones["LeftShoulder"] = "clavicle_l"
		} else {
			m.Chains = map[string][]string{"LeftClavicle": {"clavicle_l"}}
		}
		return m
	}
	idx := func(rig *anim3d.Rig, name string) int {
		j, _ := rig.BoneIndex(name)
		return j
	}
	for _, tc := range []struct {
		name   string
		asRole bool
	}{{"role", true}, {"one-bone chain", false}} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := anim3d.Retarget(clip, src, dst, newMap(tc.asRole), newMap(tc.asRole), anim3d.RetargetOptions{FrameRate: 20})
			if err != nil {
				t.Fatal(err)
			}
			srcRest := modelSpacePositions(src, &anim3d.Clip{JointCount: src.JointCount()}, 0)
			restDir := srcRest[idx(src, "upperarm_l")].Sub(srcRest[idx(src, "clavicle_l")])
			for f := 0; f <= 20; f++ {
				at := time.Duration(f) * 50 * time.Millisecond
				sp := modelSpacePositions(src, clip, at)
				dp := modelSpacePositions(dst, out, at)
				sDir := sp[idx(src, "upperarm_l")].Sub(sp[idx(src, "clavicle_l")])
				dDir := dp[idx(dst, "upperarm_l")].Sub(dp[idx(dst, "clavicle_l")])
				if d := math.Abs(angleBetween(dDir, restDir) - angleBetween(sDir, restDir)); !(d <= 1e-3) {
					t.Errorf("%v: clavicle lifted %.4f rad from the source's rest, want the source's %.4f", at, angleBetween(dDir, restDir), angleBetween(sDir, restDir))
				}
				if a := angleBetween(dDir, sDir); !(a <= 1e-3) {
					t.Errorf("%v: clavicle points %v, want %v (%.4f rad off)", at, dDir.Norm(), sDir.Norm(), a)
				}
				sArm := sp[idx(src, "hand_l")].Sub(sp[idx(src, "upperarm_l")])
				dArm := dp[idx(dst, "hand_l")].Sub(dp[idx(dst, "upperarm_l")])
				if a := angleBetween(dArm, sArm); !(a <= 1e-3) {
					t.Errorf("%v: arm points %v, want %v (%.4f rad off)", at, dArm.Norm(), sArm.Norm(), a)
				}
			}
		})
	}
}

// headAndHandRig is a body with a jaw, an eye, a thumb and a middle finger: the jaw and eye sit face away from where they would, and the thumb's two bones run along thumb from the hand.
func headAndHandRig(t *testing.T, face, thumb math3d.Vec3) *anim3d.Rig {
	return rigFromModelSpace(t, []retargetBone{
		{name: "hips", pos: v3(0, 1, 0)},
		{name: "spine", parent: "hips", pos: v3(0, 1.15, 0)},
		{name: "chest", parent: "spine", pos: v3(0, 1.3, 0)},
		{name: "neck", parent: "chest", pos: v3(0, 1.5, 0)},
		{name: "head", parent: "neck", pos: v3(0, 1.6, 0)},
		{name: "jaw", parent: "head", pos: v3(0, 1.6, 0).Add(face)},
		{name: "eye_l", parent: "head", pos: v3(0.03, 1.65, 0).Add(face)},
		{name: "upperarm_l", parent: "chest", pos: v3(0.2, 1.45, 0)},
		{name: "lowerarm_l", parent: "upperarm_l", pos: v3(0.5, 1.45, 0)},
		{name: "hand_l", parent: "lowerarm_l", pos: v3(0.75, 1.45, 0)},
		{name: "thumb_01_l", parent: "hand_l", pos: v3(0.75, 1.45, 0).Add(thumb)},
		{name: "thumb_02_l", parent: "thumb_01_l", pos: v3(0.75, 1.45, 0).Add(thumb.Scale(2))},
		{name: "middle_01_l", parent: "hand_l", pos: v3(0.85, 1.45, 0)},
		{name: "middle_02_l", parent: "middle_01_l", pos: v3(0.9, 1.45, 0)},
	})
}

// modelSpaceRotations returns every joint's model-space rotation for clip at the time at, on top of the rig's rest pose.
func modelSpaceRotations(rig *anim3d.Rig, clip *anim3d.Clip, at time.Duration) []math3d.Quat {
	local := rig.RestPose().Joints
	for _, tr := range clip.Tracks {
		local[tr.JointIndex] = clip.SampleJoint(tr.JointIndex, at)
	}
	out := make([]math3d.Quat, len(local))
	for j := range local {
		q := local[j].Rot
		for p := rig.Parent(j); p >= 0; p = rig.Parent(p) {
			q = local[p].Rot.Mul(q)
		}
		out[j] = q
	}
	return out
}

// TestRetargetHumanoidBranchRolesDoNotAim checks that the head never aims at the jaw or an eye and the hand aims along the middle finger, not the thumb: on two rigs alike but for where their jaw, eye and thumb sit, the head, jaw and hand take the source's model-space rotations, while the thumb, which aims at its next bone, points where the source's does.
func TestRetargetHumanoidBranchRolesDoNotAim(t *testing.T) {
	src := headAndHandRig(t, v3(0, -0.05, 0.08), v3(0.02, 0, 0.04))
	dst := headAndHandRig(t, v3(0, 0.04, 0.1), v3(-0.01, -0.03, 0.05))
	m := &anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: anim3d.ProfileHumanoid, Bones: map[string]string{
		"Hips": "hips", "Spine": "spine", "Chest": "chest", "Neck": "neck", "Head": "head", "Jaw": "jaw", "LeftEye": "eye_l",
		"LeftUpperArm": "upperarm_l", "LeftLowerArm": "lowerarm_l", "LeftHand": "hand_l",
		"LeftThumbProximal": "thumb_01_l", "LeftThumbIntermediate": "thumb_02_l", "LeftMiddleProximal": "middle_01_l", "LeftMiddleIntermediate": "middle_02_l",
	}}
	idx := func(rig *anim3d.Rig, name string) int {
		j, _ := rig.BoneIndex(name)
		return j
	}
	var tracks []anim3d.JointTrack
	for _, b := range []struct {
		name string
		axis math3d.Vec3
	}{{"neck", v3(0, 1, 0)}, {"head", v3(1, 0, 0)}, {"jaw", v3(1, 0, 0)}, {"hand_l", v3(0, 0, 1)}, {"thumb_01_l", v3(0, 1, 0)}} {
		j := idx(src, b.name)
		tracks = append(tracks, anim3d.JointTrack{JointIndex: j, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(j).Pos}}, Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}, Rotations: []anim3d.QuatKeyframe{
			{Time: 0, Value: math3d.QuatIdentity()}, {Time: time.Second, Value: math3d.QuatFromAxisAngle(b.axis, 0.6)},
		}})
	}
	clip := &anim3d.Clip{Name: "gesture", Duration: time.Second, JointCount: src.JointCount(), Tracks: tracks}
	out, err := anim3d.Retarget(clip, src, dst, m, m, anim3d.RetargetOptions{FrameRate: 4})
	if err != nil {
		t.Fatal(err)
	}
	for f := 0; f <= 4; f++ {
		at := time.Duration(f) * 250 * time.Millisecond
		sr, dr := modelSpaceRotations(src, clip, at), modelSpaceRotations(dst, out, at)
		for _, name := range []string{"head", "jaw", "eye_l", "hand_l", "middle_01_l"} {
			if a := 2 * math.Acos(math.Min(1, math.Abs(float64(sr[idx(src, name)].Dot(dr[idx(dst, name)]))))); !(a <= 1e-3) {
				t.Errorf("%v: %s is %.4f rad from the source's rotation", at, name, a)
			}
		}
		sp, dp := modelSpacePositions(src, clip, at), modelSpacePositions(dst, out, at)
		sDir := sp[idx(src, "thumb_02_l")].Sub(sp[idx(src, "thumb_01_l")])
		dDir := dp[idx(dst, "thumb_02_l")].Sub(dp[idx(dst, "thumb_01_l")])
		if a := angleBetween(dDir, sDir); !(a <= 1e-3) {
			t.Errorf("%v: thumb points %v, want %v (%.4f rad off)", at, dDir.Norm(), sDir.Norm(), a)
		}
	}
}

// propClavicleRig is a skinned glTF rig whose clavicle rests raised by lift radians and carries, besides the upper arm bone, a shoulder pad node that is not a skin joint and sits farther from it than the upper arm.
func propClavicleRig(t *testing.T, lift float64) *anim3d.Rig {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"nodes": []map[string]any{
			{"name": "hips", "translation": []float32{0, 1, 0}, "children": []int{1}},
			{"name": "chest", "translation": []float32{0, 0.3, 0}, "children": []int{2}},
			{"name": "clavicle_l", "translation": []float32{0.03, 0.12, 0}, "children": []int{3, 4}},
			{"name": "upperarm_l", "translation": []float32{float32(0.15 * math.Cos(lift)), float32(0.15 * math.Sin(lift)), 0}},
			{"name": "shoulder_pad_l", "translation": []float32{0, 0.05, -0.4}},
		},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
		"skins":  []map[string]any{{"joints": []int{0, 1, 2, 3}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rig
}

// TestRetargetOneBoneChainAimsAtBonesOnly checks that a one-bone chain takes its rest direction from its child bone, not from a farther prop node parented to it: with clavicles resting 20 degrees apart and the same shoulder pad on both rigs, the destination clavicle still points where the source's does.
func TestRetargetOneBoneChainAimsAtBonesOnly(t *testing.T) {
	src, dst := propClavicleRig(t, 0), propClavicleRig(t, 20*math.Pi/180)
	clav, _ := src.BoneIndex("clavicle_l")
	clip := &anim3d.Clip{Name: "shrug", Duration: time.Second, JointCount: src.JointCount(), Tracks: []anim3d.JointTrack{
		{JointIndex: clav, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(clav).Pos}}, Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}, Rotations: []anim3d.QuatKeyframe{
			{Time: 0, Value: math3d.QuatIdentity()}, {Time: time.Second, Value: math3d.QuatFromAxisAngle(v3(0, 0, 1), 0.5)},
		}},
	}}
	m := &anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: anim3d.ProfileHumanoid, Bones: map[string]string{"Hips": "hips", "Chest": "chest"}, Chains: map[string][]string{"LeftClavicle": {"clavicle_l"}}}
	out, err := anim3d.Retarget(clip, src, dst, m, m, anim3d.RetargetOptions{FrameRate: 4})
	if err != nil {
		t.Fatal(err)
	}
	upper, _ := src.BoneIndex("upperarm_l")
	for f := 0; f <= 4; f++ {
		at := time.Duration(f) * 250 * time.Millisecond
		sp, dp := modelSpacePositions(src, clip, at), modelSpacePositions(dst, out, at)
		sDir, dDir := sp[upper].Sub(sp[clav]), dp[upper].Sub(dp[clav])
		if a := angleBetween(dDir, sDir); !(a <= 1e-3) {
			t.Errorf("%v: clavicle points %v, want %v (%.4f rad off)", at, dDir.Norm(), sDir.Norm(), a)
		}
	}
}

package anim3d_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// dogBones is a quadruped rig named after the quadruped profile's roles, its head toward +Z, its spine level, its toes on Y = 0 and a three-bone tail.
func dogBones() []retargetBone {
	bones := []retargetBone{
		{name: "Hips", pos: v3(0, 0.6, -0.4)},
		{name: "Spine", parent: "Hips", pos: v3(0, 0.6, -0.15)},
		{name: "Chest", parent: "Spine", pos: v3(0, 0.6, 0.15)},
		{name: "Neck", parent: "Chest", pos: v3(0, 0.6, 0.3)},
		{name: "Head", parent: "Neck", pos: v3(0, 0.75, 0.4)},
		{name: "Tail1", parent: "Hips", pos: v3(0, 0.62, -0.5)},
		{name: "Tail2", parent: "Tail1", pos: v3(0, 0.6, -0.65)},
		{name: "Tail3", parent: "Tail2", pos: v3(0, 0.56, -0.8)},
	}
	for _, side := range []struct {
		name string
		x    float32
	}{{"Left", 0.1}, {"Right", -0.1}} {
		f, h := "Front"+side.name, "Hind"+side.name
		bones = append(bones,
			retargetBone{name: f + "Shoulder", parent: "Chest", pos: v3(side.x, 0.6, 0.18)},
			retargetBone{name: f + "UpperLeg", parent: f + "Shoulder", pos: v3(side.x, 0.55, 0.2)},
			retargetBone{name: f + "LowerLeg", parent: f + "UpperLeg", pos: v3(side.x, 0.3, 0.17)},
			retargetBone{name: f + "Foot", parent: f + "LowerLeg", pos: v3(side.x, 0.05, 0.2)},
			retargetBone{name: f + "Toe", parent: f + "Foot", pos: v3(side.x, 0, 0.26)},
			retargetBone{name: h + "UpperLeg", parent: "Hips", pos: v3(side.x, 0.58, -0.4)},
			retargetBone{name: h + "LowerLeg", parent: h + "UpperLeg", pos: v3(side.x, 0.3, -0.45)},
			retargetBone{name: h + "Foot", parent: h + "LowerLeg", pos: v3(side.x, 0.08, -0.4)},
			retargetBone{name: h + "Toe", parent: h + "Foot", pos: v3(side.x, 0, -0.35)},
		)
	}
	return bones
}

// houndBones is dogBones k times the size with a body stretched another 1.3 times front to back, game-style names, a four-bone tail and a roll on every bone. The level spine keeps its direction when stretched, and each leg below its top keeps the dog's shape scaled by k, so its toes stand k times as high as the dog's do.
func houndBones(k float32) []retargetBone {
	names := map[string]string{
		"Hips": "pelvis", "Spine": "spine_01", "Chest": "spine_02", "Neck": "neck_01", "Head": "head",
		"FrontLeftShoulder": "scapula_l", "FrontLeftUpperLeg": "upperarm_l", "FrontLeftLowerLeg": "forearm_l", "FrontLeftFoot": "hand_l", "FrontLeftToe": "finger_l",
		"FrontRightShoulder": "scapula_r", "FrontRightUpperLeg": "upperarm_r", "FrontRightLowerLeg": "forearm_r", "FrontRightFoot": "hand_r", "FrontRightToe": "finger_r",
		"HindLeftUpperLeg": "thigh_l", "HindLeftLowerLeg": "calf_l", "HindLeftFoot": "foot_l", "HindLeftToe": "toe_l",
		"HindRightUpperLeg": "thigh_r", "HindRightLowerLeg": "calf_r", "HindRightFoot": "foot_r", "HindRightToe": "toe_r",
	}
	body := func(p math3d.Vec3) math3d.Vec3 { return v3(p.X*k, p.Y*k, p.Z*k*1.3) }
	dog := dogBones()
	at := map[string]math3d.Vec3{}
	for _, b := range dog {
		at[b.name] = b.pos
	}
	var out []retargetBone
	for i, b := range dog {
		if strings.HasPrefix(b.name, "Tail") {
			continue
		}
		p := body(b.pos)
		for _, top := range []string{"FrontLeftShoulder", "FrontRightShoulder", "HindLeftUpperLeg", "HindRightUpperLeg"} {
			if b.name != top && strings.HasPrefix(b.name, strings.TrimSuffix(strings.TrimSuffix(top, "Shoulder"), "UpperLeg")) {
				p = body(at[top]).Add(b.pos.Sub(at[top]).Scale(k))
			}
		}
		parent := names[b.parent]
		out = append(out, retargetBone{name: names[b.name], parent: parent, pos: p, rot: math3d.QuatFromAxisAngle(v3(float32(i%3), 1, float32(i%2)).Norm(), 0.3+0.2*float32(i))})
	}
	tail := []math3d.Vec3{v3(0, 0.62, -0.5), v3(0, 0.61, -0.6), v3(0, 0.59, -0.7), v3(0, 0.56, -0.8)}
	for i, p := range tail {
		parent := "pelvis"
		if i > 0 {
			parent = "tail_0" + string(rune('0'+i))
		}
		out = append(out, retargetBone{name: "tail_0" + string(rune('1'+i)), parent: parent, pos: body(p)})
	}
	return out
}

func boneNames(bones []retargetBone) []string {
	var out []string
	for _, b := range bones {
		out = append(out, b.name)
	}
	return out
}

// trotClip is a one-second trot on rig, whose bones are named as dogBones': the hips travel forward, bob and sway, diagonal legs swing together and bend, and the tail wags.
func trotClip(t *testing.T, rig *anim3d.Rig) *anim3d.Clip {
	t.Helper()
	keys := func(f func(phase float64) math3d.Quat) []anim3d.QuatKeyframe {
		var out []anim3d.QuatKeyframe
		for i := 0; i <= 8; i++ {
			out = append(out, anim3d.QuatKeyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: f(float64(i) / 8 * 2 * math.Pi)})
		}
		return out
	}
	about := func(axis math3d.Vec3, rad float64) math3d.Quat { return math3d.QuatFromAxisAngle(axis, float32(rad)) }
	x, y := v3(1, 0, 0), v3(0, 1, 0)
	var hips []anim3d.Vec3Keyframe
	for i := 0; i <= 8; i++ {
		ph := float64(i) / 8 * 2 * math.Pi
		hips = append(hips, anim3d.Vec3Keyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: v3(0, 0.6+0.02*float32(math.Cos(2*ph)), -0.4+0.8*float32(i)/8)})
	}
	tracks := []anim3d.JointTrack{{JointIndex: 0, Translations: hips, Rotations: keys(func(p float64) math3d.Quat { return about(y, 0.1*math.Sin(p)) })}}
	add := func(name string, f func(p float64) math3d.Quat) {
		j, ok := rig.BoneIndex(name)
		if !ok {
			t.Fatalf("no bone %q", name)
		}
		tracks = append(tracks, anim3d.JointTrack{JointIndex: j, Rotations: keys(f)})
	}
	for _, leg := range []struct {
		name string
		sign float64
	}{{"FrontLeft", 1}, {"HindRight", 1}, {"FrontRight", -1}, {"HindLeft", -1}} {
		s := leg.sign
		add(leg.name+"UpperLeg", func(p float64) math3d.Quat { return about(x, -0.4*s*math.Sin(p)) })
		add(leg.name+"LowerLeg", func(p float64) math3d.Quat { return about(x, 0.3+0.3*s*math.Cos(p)) })
		add(leg.name+"Foot", func(p float64) math3d.Quat { return about(x, -0.2*s*math.Sin(p)) })
	}
	add("Tail1", func(p float64) math3d.Quat { return about(y, 0.4*math.Sin(p)) })
	add("Tail2", func(p float64) math3d.Quat { return about(y, 0.3*math.Sin(p)).Mul(about(x, -0.2)) })
	add("Tail3", func(p float64) math3d.Quat { return about(y, 0.2*math.Sin(p)) })
	for i := range tracks {
		tr := &tracks[i]
		rest := rig.RestTransform(tr.JointIndex)
		if tr.JointIndex != 0 {
			tr.Rotations = slices.Clone(tr.Rotations)
			for k := range tr.Rotations {
				tr.Rotations[k].Value = rest.Rot.Mul(tr.Rotations[k].Value)
			}
			tr.Translations = []anim3d.Vec3Keyframe{{Value: rest.Pos}}
		}
		tr.Scales = []anim3d.Vec3Keyframe{{Value: rest.Scale}}
	}
	return &anim3d.Clip{Name: "trot", Duration: time.Second, Loop: true, JointCount: rig.JointCount(), Tracks: tracks}
}

// TestRetargetQuadrupedAcrossRigs is #3875's first acceptance test: a trot on one quadruped plays on a second with other bone names, 1.4 times the size and a longer body, and its toes stay on the ground, each 1.4 times as high as the source's at every frame.
func TestRetargetQuadrupedAcrossRigs(t *testing.T) {
	const k = 1.4
	src := rigFromModelSpace(t, dogBones())
	dst := rigFromModelSpace(t, houndBones(k))
	quad, ok := anim3d.BuiltinBoneProfile(anim3d.ProfileQuadruped)
	if !ok {
		t.Fatal("no quadruped profile")
	}
	srcMap, missing := anim3d.GuessProfileBoneMap(quad, boneNames(dogBones()))
	if len(missing) > 0 || !slices.Equal(srcMap.Chains["Tail"], []string{"Tail1", "Tail2", "Tail3"}) {
		t.Fatalf("dog map misses %v, tail %v", missing, srcMap.Chains["Tail"])
	}
	dstMap, missing := anim3d.GuessProfileBoneMap(quad, boneNames(houndBones(k)))
	if len(missing) > 0 || dstMap.Bones["FrontLeftFoot"] != "hand_l" || dstMap.Bones["HindRightToe"] != "toe_r" || dstMap.Bones["Chest"] != "spine_02" || len(dstMap.Chains["Tail"]) != 4 {
		t.Fatalf("hound map misses %v: %v", missing, dstMap)
	}
	trot := trotClip(t, src)
	out, rep, err := anim3d.RetargetWithReport(trot, src, dst, &srcMap, &dstMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Roles) != len(anim3d.QuadrupedBones) || !slices.Equal(rep.Chains, []string{"Tail"}) || !rep.RootMotion || !(math.Abs(float64(rep.RootScale-k)) <= 1e-5) {
		t.Fatalf("report = %+v", rep)
	}
	toes := []string{"FrontLeftToe", "FrontRightToe", "HindLeftToe", "HindRightToe"}
	for i := 0; i <= 8; i++ {
		at := time.Duration(i) * 125 * time.Millisecond
		sp := modelSpacePositions(src, trot, at)
		dp := modelSpacePositions(dst, out, at)
		for _, role := range toes {
			sj, _ := src.BoneIndex(srcMap.Bones[role])
			dj, _ := dst.BoneIndex(dstMap.Bones[role])
			if d := math.Abs(float64(dp[dj].Y - k*sp[sj].Y)); !(d <= 1e-4) {
				t.Errorf("%v: %s at height %v, want %v", at, role, dp[dj].Y, k*sp[sj].Y)
			}
		}
	}
	still := &anim3d.Clip{Name: "rest", Duration: time.Second, JointCount: src.JointCount()}
	rest, err := anim3d.Retarget(still, src, dst, &srcMap, &dstMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dp := modelSpacePositions(dst, rest, 0)
	for _, role := range toes {
		if dj, _ := dst.BoneIndex(dstMap.Bones[role]); !(math.Abs(float64(dp[dj].Y)) <= 1e-4) {
			t.Errorf("%s floats at %v at the source's rest", role, dp[dj].Y)
		}
	}
}

// TestRetargetTailChainAcrossBoneCounts is #3875's second acceptance test: a humanoid's three-bone tail drives another humanoid's tail of five bones and another length, pointing the same way from base to tip at every frame, while the humanoid roles move as without a tail.
func TestRetargetTailChainAcrossBoneCounts(t *testing.T) {
	const k = 1.25
	srcBones := append(mixamoBonesForTail(), tailBones("mixamorig:Hips", "mixamorig:Tail", v3(0, 0.95, -0.1), v3(0, -0.3, -0.6), 3)...)
	src := rigFromModelSpace(t, srcBones)
	walk := walkClip(t, src)
	for i, name := range []string{"mixamorig:Tail1", "mixamorig:Tail2", "mixamorig:Tail3"} {
		j, _ := src.BoneIndex(name)
		var rot []anim3d.QuatKeyframe
		for f := 0; f <= 8; f++ {
			ph := float64(f) / 8 * 2 * math.Pi
			rot = append(rot, anim3d.QuatKeyframe{Time: time.Duration(f) * 125 * time.Millisecond, Value: math3d.QuatFromAxisAngle(v3(1, 0, 0), float32(-0.3*math.Sin(ph))).Mul(math3d.QuatFromAxisAngle(v3(0, 1, 0), float32(0.1*float64(i+1)*math.Cos(ph))))})
		}
		walk.Tracks = append(walk.Tracks, anim3d.JointTrack{JointIndex: j, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(j).Pos}}, Rotations: rot, Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}})
	}
	srcMap := mixamoMap
	srcMap.Chains = map[string][]string{"Tail": {"mixamorig:Tail1", "mixamorig:Tail2", "mixamorig:Tail3"}}

	// srcBones and dstMapped are how many of the source's three tail bones and of the destination's count the maps list (all when zero); the unlisted ones follow rigidly. The destination tail, base to tip, is to point as the source runs from Tail1 to srcTip, within tol radians.
	for _, tc := range []struct {
		name      string
		count     int
		reach     math3d.Vec3
		exact     bool
		srcBones  int
		dstMapped int
		srcTip    string
		tol       float64
	}{
		{name: "five bones, another length", count: 5, reach: v3(0, -0.2, -0.9)},
		{name: "same bones, scaled", count: 3, reach: v3(0, -0.3, -0.6), exact: true},
		{name: "fewer bones", count: 2, reach: v3(0, -0.2, -0.9), tol: 0.05},
		{name: "one destination bone", count: 2, reach: v3(0, -0.2, -0.4), dstMapped: 1, srcTip: "mixamorig:Tail2"},
		{name: "one source bone", count: 4, reach: v3(0, -0.2, -0.4), srcBones: 1, srcTip: "mixamorig:Tail2"},
		{name: "one destination bone at another angle", count: 2, reach: v3(0, -0.5, -0.3), dstMapped: 1, srcTip: "mixamorig:Tail2", tol: 1e-3},
		{name: "one source bone at another angle", count: 4, reach: v3(0.1, -0.5, -0.3), srcBones: 1, srcTip: "mixamorig:Tail2", tol: 1e-3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dstBones := append(mannequinBones(k), tailBones("pelvis", "tail_", v3(0, 0.95, -0.1).Scale(k), tc.reach.Scale(k), tc.count)...)
			dst := rigFromModelSpace(t, dstBones)
			dstMap := mannequinMap
			dstMap.Chains = map[string][]string{"Tail": {}}
			mapped := tc.count
			if tc.dstMapped > 0 {
				mapped = tc.dstMapped
			}
			for i := 1; i <= mapped; i++ {
				dstMap.Chains["Tail"] = append(dstMap.Chains["Tail"], "tail_"+string(rune('0'+i)))
			}
			srcMap := srcMap
			if tc.srcBones > 0 {
				srcMap.Chains = map[string][]string{"Tail": srcMap.Chains["Tail"][:tc.srcBones]}
			}
			out, rep, err := anim3d.RetargetWithReport(walk, src, dst, &srcMap, &dstMap, anim3d.RetargetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(rep.Chains, []string{"Tail"}) || len(out.Tracks) != 17+mapped {
				t.Fatalf("chains %v, %d tracks", rep.Chains, len(out.Tracks))
			}
			srcTip, tol := tc.srcTip, tc.tol
			if srcTip == "" {
				srcTip = "mixamorig:Tail3"
			}
			if tol == 0 {
				tol = 0.02
			}
			sBase, _ := src.BoneIndex("mixamorig:Tail1")
			sTip, _ := src.BoneIndex(srcTip)
			dBase, _ := dst.BoneIndex("tail_1")
			dTip, _ := dst.BoneIndex("tail_" + string(rune('0'+tc.count)))
			for f := 0; f <= 8; f++ {
				at := time.Duration(f) * 125 * time.Millisecond
				sp := modelSpacePositions(src, walk, at)
				dp := modelSpacePositions(dst, out, at)
				if tc.exact {
					if d := dp[dTip].Sub(sp[sTip].Scale(k)).Len(); !(d <= 1e-4) {
						t.Errorf("%v: tail tip at %v, want %v", at, dp[dTip], sp[sTip].Scale(k))
					}
					continue
				}
				sDir := sp[sTip].Sub(sp[sBase]).Norm()
				dDir := dp[dTip].Sub(dp[dBase]).Norm()
				if a := math.Acos(math.Min(1, float64(sDir.Dot(dDir)))); !(a <= tol) {
					t.Errorf("%v: tail points %v, want %v (%.4f rad off)", at, dDir, sDir, a)
				}
				lh, _ := dst.BoneIndex("hand_l")
				sh, _ := src.BoneIndex("mixamorig:LeftHand")
				if d := dp[lh].Sub(sp[sh].Scale(k)).Len(); !(d <= 1e-4) {
					t.Errorf("%v: left hand off by %v", at, d)
				}
			}
		})
	}
}

// mixamoBonesForTail lists mixamoTPose's bones.
func mixamoBonesForTail() []retargetBone {
	return []retargetBone{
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
		{name: "mixamorig:RightUpLeg", parent: "mixamorig:Hips", pos: v3(-0.1, 0.95, 0)},
		{name: "mixamorig:RightLeg", parent: "mixamorig:RightUpLeg", pos: v3(-0.1, 0.5, 0)},
		{name: "mixamorig:RightFoot", parent: "mixamorig:RightLeg", pos: v3(-0.1, 0.05, 0)},
	}
}

// tailBones is a straight chain of count bones named prefix1 to prefixN under parent, from base reaching reach further.
func tailBones(parent, prefix string, base, reach math3d.Vec3, count int) []retargetBone {
	var out []retargetBone
	for i := range count {
		name := prefix + string(rune('1'+i))
		out = append(out, retargetBone{name: name, parent: parent, pos: base.Add(reach.Scale(float32(i) / float32(count-1)))})
		parent = name
	}
	return out
}

func TestBoneMapProfilesAndChains(t *testing.T) {
	bird := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "bird",
		Roles:  []anim3d.BoneRole{{Name: "Body"}, {Name: "Neck", Parent: "Body"}, {Name: "Head", Parent: "Neck"}},
		Bones:  map[string]string{"Body": "body", "Head": "head"},
		Chains: map[string][]string{"LeftWing": {"wing1.L", "wing2.L"}},
	}
	if err := bird.Validate(); err != nil {
		t.Fatal(err)
	}
	p, err := bird.ResolveProfile()
	if err != nil || p.Name != "bird" || len(p.Roles) != 3 || !slices.Equal(p.Chains, []string{"LeftWing"}) {
		t.Fatalf("ResolveProfile = %+v, %v", p, err)
	}
	if g, missing := anim3d.GuessProfileBoneMap(p, []string{"body", "neck", "head", "wing1.L", "wing2.L", "wing1.R"}); len(missing) > 0 || !slices.Equal(g.Roles, bird.Roles) || !slices.Equal(g.Chains["LeftWing"], []string{"wing1.L", "wing2.L"}) || g.Bones["Neck"] != "neck" {
		t.Fatalf("GuessProfileBoneMap = %+v, missing %v", g, missing)
	}
	for _, tc := range []struct {
		name string
		edit func(m *anim3d.BoneMap)
		want string
	}{
		{"built-in name with roles", func(m *anim3d.BoneMap) { m.Profile = anim3d.ProfileQuadruped }, "empty or built in"},
		{"parent after child", func(m *anim3d.BoneMap) { m.Roles[0].Parent = "Head" }, "which no earlier role names"},
		{"duplicate role", func(m *anim3d.BoneMap) { m.Roles[2].Name = "Neck" }, "lists role Neck twice"},
		{"unlisted role", func(m *anim3d.BoneMap) { m.Bones["Tail"] = "tail" }, "which profile bird does not list"},
		{"empty chain", func(m *anim3d.BoneMap) { m.Chains["Tail"] = nil }, "has no bones"},
		{"bone in a role and a chain", func(m *anim3d.BoneMap) { m.Chains["LeftWing"] = []string{"body"} }, "maps both Body and chain LeftWing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := bird
			m.Roles = slices.Clone(bird.Roles)
			m.Bones = map[string]string{"Body": "body", "Head": "head"}
			m.Chains = map[string][]string{"LeftWing": {"wing1.L", "wing2.L"}}
			tc.edit(&m)
			if err := m.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want %q", err, tc.want)
			}
		})
	}

	// Retarget refuses maps of different profiles, and an unknown profile without roles.
	src := mixamoTPose(t)
	dst := mannequinAPose(t, 1)
	walk := walkClip(t, src)
	quad := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: anim3d.ProfileQuadruped, Bones: map[string]string{"Hips": "pelvis"}}
	if _, err := anim3d.Retarget(walk, src, dst, &mixamoMap, &quad, anim3d.RetargetOptions{}); !errors.Is(err, anim3d.ErrTargetBoneMap) || !strings.Contains(err.Error(), `profile "quadruped" does not match the source's profile "humanoid"`) {
		t.Fatalf("mixed profiles: %v", err)
	}
	spider := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "spider", Bones: map[string]string{"Hips": "pelvis"}}
	if _, err := anim3d.Retarget(walk, src, dst, &mixamoMap, &spider, anim3d.RetargetOptions{}); !errors.Is(err, anim3d.ErrTargetBoneMap) || !strings.Contains(err.Error(), `profile "spider" is not built in`) {
		t.Fatalf("unknown profile: %v", err)
	}
}

func TestBuiltinBoneProfiles(t *testing.T) {
	h, ok := anim3d.BuiltinBoneProfile(anim3d.ProfileHumanoid)
	if !ok || len(h.Roles) != len(anim3d.HumanoidBones) || h.Roles[0] != (anim3d.BoneRole{Name: "Hips"}) || len(h.Chains) != 0 {
		t.Fatalf("humanoid = %+v", h)
	}
	q, ok := anim3d.BuiltinBoneProfile(anim3d.ProfileQuadruped)
	if !ok || len(q.Roles) != len(anim3d.QuadrupedBones) || !slices.Equal(q.Chains, []string{"Tail"}) {
		t.Fatalf("quadruped = %+v", q)
	}
	for _, p := range []anim3d.BoneProfile{h, q} {
		seen := map[string]bool{}
		for i, r := range p.Roles {
			if (r.Parent == "") != (i == 0) || (r.Parent != "" && !seen[r.Parent]) {
				t.Fatalf("%s role %s has parent %q", p.Name, r.Name, r.Parent)
			}
			seen[r.Name] = true
		}
	}
	q.Roles[0].Name = "changed"
	if again, _ := anim3d.BuiltinBoneProfile(anim3d.ProfileQuadruped); again.Roles[0].Name != "Hips" {
		t.Fatal("BuiltinBoneProfile shares its roles")
	}
	if _, ok := anim3d.BuiltinBoneProfile("spider"); ok {
		t.Fatal("spider is built in")
	}
}

// TestRetargetCustomProfile retargets a flap between two birds whose maps list the same custom profile: the root motion rides on the profile's first role (Body), the neck aims at its first child role (Head) though the destination's neck is bent another way at rest, and a three-bone wing drives a two-bone one. Two maps of one profile name whose roles differ are refused.
func TestRetargetCustomProfile(t *testing.T) {
	const k = 1.5
	roles := []anim3d.BoneRole{{Name: "Body"}, {Name: "Neck", Parent: "Body"}, {Name: "Head", Parent: "Neck"}}
	src := rigFromModelSpace(t, []retargetBone{
		{name: "body", pos: v3(0, 1, 0)},
		{name: "neck", parent: "body", pos: v3(0, 1.2, 0.2)},
		{name: "head", parent: "neck", pos: v3(0, 1.35, 0.35)},
		{name: "wing1.L", parent: "body", pos: v3(0.1, 1.05, 0)},
		{name: "wing2.L", parent: "wing1.L", pos: v3(0.4, 1.05, 0)},
		{name: "wing3.L", parent: "wing2.L", pos: v3(0.7, 1.05, 0)},
	})
	roll := func(i int) math3d.Quat {
		return math3d.QuatFromAxisAngle(v3(float32(i%2), 1, float32(i%3)).Norm(), 0.3+0.4*float32(i))
	}
	dst := rigFromModelSpace(t, []retargetBone{
		{name: "pelvis", pos: v3(0, 1, 0).Scale(k), rot: roll(0)},
		{name: "neck_01", parent: "pelvis", pos: v3(0, 1.2, 0.2).Scale(k), rot: roll(1)},
		{name: "skull", parent: "neck_01", pos: v3(0, 1.3, 0.45).Scale(k), rot: roll(2)},
		{name: "wing_a", parent: "pelvis", pos: v3(0.1, 1.05, 0).Scale(k), rot: roll(3)},
		{name: "wing_b", parent: "wing_a", pos: v3(0.7, 1.05, 0).Scale(k), rot: roll(4)},
	})
	srcMap := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "bird", Roles: roles,
		Bones:  map[string]string{"Body": "body", "Neck": "neck", "Head": "head"},
		Chains: map[string][]string{"LeftWing": {"wing1.L", "wing2.L", "wing3.L"}},
	}
	dstMap := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "bird", Roles: slices.Clone(roles),
		Bones:  map[string]string{"Body": "pelvis", "Neck": "neck_01", "Head": "skull"},
		Chains: map[string][]string{"LeftWing": {"wing_a", "wing_b"}},
	}

	keys := func(f func(ph float64) math3d.Quat) []anim3d.QuatKeyframe {
		var out []anim3d.QuatKeyframe
		for i := 0; i <= 8; i++ {
			out = append(out, anim3d.QuatKeyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: f(float64(i) / 8 * 2 * math.Pi)})
		}
		return out
	}
	about := func(axis math3d.Vec3, rad float64) math3d.Quat { return math3d.QuatFromAxisAngle(axis, float32(rad)) }
	var body []anim3d.Vec3Keyframe
	for i := 0; i <= 8; i++ {
		ph := float64(i) / 8 * 2 * math.Pi
		body = append(body, anim3d.Vec3Keyframe{Time: time.Duration(i) * 125 * time.Millisecond, Value: v3(0.1*float32(math.Sin(ph)), 1+0.2*float32(math.Sin(ph)), 0.5*float32(i)/8)})
	}
	track := func(name string, f func(ph float64) math3d.Quat) anim3d.JointTrack {
		j, _ := src.BoneIndex(name)
		return anim3d.JointTrack{JointIndex: j, Translations: []anim3d.Vec3Keyframe{{Value: src.RestTransform(j).Pos}}, Rotations: keys(f), Scales: []anim3d.Vec3Keyframe{{Value: math3d.Vec3One()}}}
	}
	bodyTrack := track("body", func(ph float64) math3d.Quat { return about(v3(0, 1, 0), 0.3*math.Sin(ph)) })
	bodyTrack.Translations = body
	flap := &anim3d.Clip{Name: "flap", Duration: time.Second, Loop: true, JointCount: src.JointCount(), Tracks: []anim3d.JointTrack{
		bodyTrack,
		track("neck", func(ph float64) math3d.Quat { return about(v3(1, 0, 0), 0.4*math.Cos(ph)) }),
		track("wing1.L", func(ph float64) math3d.Quat { return about(v3(0, 0, 1), 0.6*math.Sin(ph)) }),
		track("wing2.L", func(ph float64) math3d.Quat { return about(v3(0, 0, 1), 0.2*math.Sin(ph)) }),
	}}

	out, rep, err := anim3d.RetargetWithReport(flap, src, dst, &srcMap, &dstMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rep.Roles, []string{"Body", "Neck", "Head"}) || !slices.Equal(rep.Chains, []string{"LeftWing"}) || !rep.RootMotion || !(math.Abs(float64(rep.RootScale-k)) <= 1e-5) {
		t.Fatalf("report = %+v", rep)
	}
	angle := func(a, b math3d.Vec3) float64 { return math.Acos(math.Min(1, float64(a.Norm().Dot(b.Norm())))) }
	idx := func(r *anim3d.Rig, name string) int { j, _ := r.BoneIndex(name); return j }
	for f := 0; f <= 8; f++ {
		at := time.Duration(f) * 125 * time.Millisecond
		sp := modelSpacePositions(src, flap, at)
		dp := modelSpacePositions(dst, out, at)
		if d := dp[idx(dst, "pelvis")].Sub(sp[idx(src, "body")].Scale(k)).Len(); !(d <= 1e-4) {
			t.Errorf("%v: body at %v, want %v", at, dp[idx(dst, "pelvis")], sp[idx(src, "body")].Scale(k))
		}
		if a := angle(dp[idx(dst, "skull")].Sub(dp[idx(dst, "neck_01")]), sp[idx(src, "head")].Sub(sp[idx(src, "neck")])); !(a <= 1e-3) {
			t.Errorf("%v: neck aims %.4f rad off the source's", at, a)
		}
		if a := angle(dp[idx(dst, "wing_b")].Sub(dp[idx(dst, "wing_a")]), sp[idx(src, "wing3.L")].Sub(sp[idx(src, "wing1.L")])); !(a <= 0.05) {
			t.Errorf("%v: wing points %.4f rad off the source's", at, a)
		}
	}

	other := dstMap
	other.Roles = []anim3d.BoneRole{{Name: "Body"}, {Name: "Neck", Parent: "Body"}, {Name: "Head", Parent: "Body"}}
	if _, err := anim3d.Retarget(flap, src, dst, &srcMap, &other, anim3d.RetargetOptions{}); !errors.Is(err, anim3d.ErrRetarget) || !errors.Is(err, anim3d.ErrTargetBoneMap) || !strings.Contains(err.Error(), `profile "bird" does not match the source's profile "bird"`) {
		t.Fatalf("bird maps with different roles: %v", err)
	}
}

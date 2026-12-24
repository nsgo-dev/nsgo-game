package anim3d_test

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// docFromModelSpace builds a glTF document whose nodes are bones at their model-space rest positions and rotations, in the order given.
func docFromModelSpace(t *testing.T, bones []retargetBone) *gltf.Document {
	t.Helper()
	rig := rigFromModelSpace(t, bones)
	doc := &gltf.Document{Scene: -1}
	for i, b := range bones {
		rest := rig.RestTransform(i)
		doc.Nodes = append(doc.Nodes, gltf.Node{Name: b.name, Parent: rig.Parent(i), Translation: rest.Pos, Rotation: rest.Rot, Scale: rest.Scale, Mesh: -1, Skin: -1, Camera: -1, Light: -1})
	}
	for i := range doc.Nodes {
		if p := doc.Nodes[i].Parent; p >= 0 {
			doc.Nodes[p].Children = append(doc.Nodes[p].Children, i)
		}
	}
	return doc
}

// mixamoBones lists mixamoTPose's bones.
func mixamoBones(t *testing.T) []retargetBone {
	rig := mixamoTPose(t)
	var bones []retargetBone
	pos := modelSpacePositions(rig, &anim3d.Clip{JointCount: rig.JointCount()}, 0)
	for i := range rig.JointCount() {
		b := retargetBone{name: rig.BoneName(i), pos: pos[i]}
		if p := rig.Parent(i); p >= 0 {
			b.parent = rig.BoneName(p)
		}
		bones = append(bones, b)
	}
	return bones
}

// TestRetargetWithoutHips is #3828's first acceptance test: a destination map without Hips retargets the arms and head of a T-pose walk onto an A-pose upper-body rig, each landing where the source's does relative to the spine, and the report says root motion was skipped.
func TestRetargetWithoutHips(t *testing.T) {
	const k = 1.25
	src := mixamoTPose(t)
	var upper []retargetBone
	for _, b := range mannequinBones(k) {
		switch b.name {
		case "pelvis", "thigh_l", "calf_l", "foot_l", "thigh_r", "calf_r", "foot_r":
			continue
		case "spine_01":
			b.parent = "root"
		}
		upper = append(upper, b)
	}
	dst := rigFromModelSpace(t, upper)
	dstMap := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{}}
	for role, bone := range mannequinMap.Bones {
		if _, ok := dst.BoneIndex(bone); ok {
			dstMap.Bones[role] = bone
		}
	}
	walk := walkClip(t, src)
	out, rep, err := anim3d.RetargetWithReport(walk, src, dst, &mixamoMap, &dstMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wantRoles := []string{"Spine", "Chest", "Neck", "Head", "LeftUpperArm", "LeftLowerArm", "LeftHand", "RightUpperArm", "RightLowerArm", "RightHand"}
	if rep.RootMotion || rep.RootScale != 1 || !slices.Equal(rep.Roles, wantRoles) {
		t.Fatalf("report = %+v, want no root motion, scale 1 and roles %v", rep, wantRoles)
	}
	if len(out.Tracks) != len(wantRoles) {
		t.Fatalf("%d tracks, want %d", len(out.Tracks), len(wantRoles))
	}
	for _, tr := range out.Tracks {
		if len(tr.Translations) != 1 {
			t.Fatalf("joint %s has %d translation keys, want its rest only", dst.BoneName(tr.JointIndex), len(tr.Translations))
		}
	}
	srcSpine, _ := src.BoneIndex(mixamoMap.Bones["Spine"])
	dstSpine, _ := dst.BoneIndex(dstMap.Bones["Spine"])
	for i := 0; i <= 8; i++ {
		at := time.Duration(i) * 125 * time.Millisecond
		sp := modelSpacePositions(src, walk, at)
		dp := modelSpacePositions(dst, out, at)
		for _, role := range []string{"LeftHand", "RightHand", "Head", "LeftLowerArm", "RightLowerArm"} {
			sj, _ := src.BoneIndex(mixamoMap.Bones[role])
			dj, _ := dst.BoneIndex(dstMap.Bones[role])
			want := sp[sj].Sub(sp[srcSpine]).Scale(k)
			if got := dp[dj].Sub(dp[dstSpine]); !(got.Sub(want).Len() <= 1e-4) {
				t.Errorf("%v: %s at %v from the spine, want %v", at, role, got, want)
			}
		}
	}
	// A source map without Hips is accepted the same way.
	srcMap := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{}}
	for role, bone := range mixamoMap.Bones {
		if role != "Hips" {
			srcMap.Bones[role] = bone
		}
	}
	if _, rep, err := anim3d.RetargetWithReport(walk, src, mannequinAPose(t, k), &srcMap, &mannequinMap, anim3d.RetargetOptions{}); err != nil || rep.RootMotion || len(rep.Roles) != 16 {
		t.Fatalf("source map without Hips: report %+v, error %v; want 16 roles and no root motion", rep, err)
	}
}

// TestNewRigAllSkins is #3828's second acceptance test: a body skin and a jacket skin share the chest, so neither alone holds every joint, and one rig built from both skins lets a retargeted walk drive the jacket's arms and the body's head and legs.
func TestNewRigAllSkins(t *testing.T) {
	bones := mixamoBones(t)
	doc := docFromModelSpace(t, bones)
	idx := func(name string) int {
		i := slices.IndexFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == name })
		if i < 0 {
			t.Fatalf("no node %q", name)
		}
		return i
	}
	var body, jacket []int
	for i, n := range doc.Nodes {
		switch {
		case n.Name == "mixamorig:Spine1":
			body, jacket = append(body, i), append(jacket, i)
		case slices.Contains([]string{"Arm", "ForeArm", "Hand"}, trimSide(n.Name)):
			jacket = append(jacket, i)
		default:
			body = append(body, i)
		}
	}
	doc.Skins = []gltf.Skin{{Name: "body", Joints: body, Skeleton: idx("mixamorig:Hips")}, {Name: "jacket", Joints: jacket, Skeleton: -1}}

	one, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := one.BoneIndex("mixamorig:LeftHand"); ok {
		t.Fatal("NewRig(doc, 0) holds the jacket's hand; the test needs a joint only the second skin has")
	}
	rig, err := anim3d.NewRigAllSkins(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bones {
		if j, ok := rig.BoneIndex(b.name); !ok || j != idx(b.name) {
			t.Fatalf("NewRigAllSkins: bone %q = %d, %v; want node %d", b.name, j, ok, idx(b.name))
		}
	}

	src := mixamoTPose(t)
	walk := walkClip(t, src)
	out, err := anim3d.Retarget(walk, src, rig, &mixamoMap, &mixamoMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	driven := map[int]bool{}
	for _, tr := range out.Tracks {
		driven[tr.JointIndex] = true
	}
	for s, joints := range [][]int{body, jacket} {
		n := 0
		for _, j := range joints {
			if driven[j] {
				n++
			}
		}
		if n < 3 {
			t.Errorf("skin %s: %d joints driven, want its mapped joints", doc.Skins[s].Name, n)
		}
	}
	for i := 0; i <= 8; i++ {
		at := time.Duration(i) * 125 * time.Millisecond
		sp := modelSpacePositions(src, walk, at)
		dp := modelSpacePositions(rig, out, at)
		for _, name := range []string{"mixamorig:LeftHand", "mixamorig:RightForeArm", "mixamorig:Head", "mixamorig:LeftFoot"} {
			sj, _ := src.BoneIndex(name)
			if d := dp[idx(name)].Sub(sp[sj]).Len(); !(d <= 1e-4) {
				t.Errorf("%v: %s off by %v", at, name, d)
			}
		}
	}

	// A second skin naming another node with a bone name the first skin uses is ambiguous.
	doc.Nodes = append(doc.Nodes, gltf.Node{Name: "mixamorig:Spine1", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One(), Mesh: -1, Skin: -1, Camera: -1, Light: -1})
	doc.Skins[1].Joints = append(doc.Skins[1].Joints[1:], len(doc.Nodes)-1)
	if _, err := anim3d.NewRigAllSkins(doc); !errors.Is(err, anim3d.ErrSkinBoneConflict) || errors.Is(err, anim3d.ErrInvalidSkin) || strings.Contains(err.Error(), "out of range") {
		t.Fatalf("two skins naming different Spine1 nodes: %v, want ErrSkinBoneConflict alone", err)
	}
}

// trimSide strips Mixamo's prefix and side from a bone name: "mixamorig:LeftForeArm" is "ForeArm".
func trimSide(name string) string {
	name = name[len("mixamorig:"):]
	for _, side := range []string{"Left", "Right"} {
		if len(name) > len(side) && name[:len(side)] == side {
			return name[len(side):]
		}
	}
	return name
}

// TestRetargetSampleExactInterpolation is #3828's third acceptance test: retargeting a glTF clip through RetargetOptions.Sampler and a Player matches the Player's own samples of the source, mapped through the same transfer, at times between the keys, where the clip's keyframes alone would not; a STEP channel holds its keys.
func TestRetargetSampleExactInterpolation(t *testing.T) {
	doc := docFromModelSpace(t, mixamoBones(t))
	node := func(name string) int {
		return slices.IndexFunc(doc.Nodes, func(n gltf.Node) bool { return n.Name == name })
	}
	rest := func(name string) math3d.Quat { return doc.Nodes[node(name)].Rotation }
	arm := func(rad float32) math3d.Quat {
		return rest("mixamorig:LeftArm").Mul(math3d.QuatFromAxisAngle(v3(0, 0, 1), rad))
	}
	q0, q1 := arm(0), arm(-1.2)
	head := func(rad float32) math3d.Quat {
		return rest("mixamorig:Head").Mul(math3d.QuatFromAxisAngle(v3(1, 0, 0), rad))
	}
	h0, h1, h2 := head(0), head(0.4), head(-0.3)
	doc.Animations = []gltf.Animation{{Name: "wave", Duration: 1, Channels: []gltf.AnimationChannel{
		// The arm leaves the T-pose fast and eases in: its out-tangent is large and its in-tangent zero.
		{TargetNode: node("mixamorig:LeftArm"), Path: gltf.PathRotation, Interpolation: gltf.InterpolationCubicSpline, Times: []float32{0, 1}, Stride: 4, Values: []float32{
			0, 0, 0, 0, q0.X, q0.Y, q0.Z, q0.W, 0, 0, -1.5, 0,
			0, 0, 0, 0, q1.X, q1.Y, q1.Z, q1.W, 0, 0, 0, 0,
		}},
		{TargetNode: node("mixamorig:Head"), Path: gltf.PathRotation, Interpolation: gltf.InterpolationStep, Times: []float32{0, 0.25, 0.75}, Stride: 4, Values: []float32{
			h0.X, h0.Y, h0.Z, h0.W, h1.X, h1.Y, h1.Z, h1.W, h2.X, h2.Y, h2.Z, h2.W,
		}},
		{TargetNode: node("mixamorig:Hips"), Path: gltf.PathTranslation, Interpolation: gltf.InterpolationCubicSpline, Times: []float32{0, 1}, Stride: 3, Values: []float32{
			0, 0, 0, 0, 1, 0, 0, 0, 2,
			0, 0, 0, 0, 1, 0.5, 0, 0, 0,
		}},
	}}}
	srcRig, err := anim3d.NewRigAllSkins(doc)
	if err != nil {
		t.Fatal(err)
	}
	clip, err := anim3d.ClipFromGLTF(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatal(err)
	}
	player.SetLoop(false)
	if err := player.Play(0); err != nil {
		t.Fatal(err)
	}
	sample := anim3d.RetargetSamplerFunc(func(at time.Duration, local []math3d.Transform) {
		player.Seek(at)
		for i := range local {
			local[i] = player.LocalTransform(i)
		}
	})
	dst := mannequinAPose(t, 1.25)
	const fps = 20
	out, err := anim3d.Retarget(clip, srcRig, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{FrameRate: fps, Sampler: sample})
	if err != nil {
		t.Fatal(err)
	}

	// The reference: the Player's pose at every frame, keyed exactly there, through the clip path.
	ref := &anim3d.Clip{Name: clip.Name, Duration: clip.Duration, JointCount: clip.JointCount}
	var times []time.Duration
	for _, k := range out.Tracks[0].Rotations {
		times = append(times, k.Time)
	}
	for _, tr := range clip.Tracks {
		rt := anim3d.JointTrack{JointIndex: tr.JointIndex}
		for _, at := range times {
			player.Seek(at)
			l := player.LocalTransform(tr.JointIndex)
			rt.Translations = append(rt.Translations, anim3d.Vec3Keyframe{Time: at, Value: l.Pos})
			rt.Rotations = append(rt.Rotations, anim3d.QuatKeyframe{Time: at, Value: l.Rot})
			rt.Scales = append(rt.Scales, anim3d.Vec3Keyframe{Time: at, Value: l.Scale})
		}
		ref.Tracks = append(ref.Tracks, rt)
	}
	want, err := anim3d.Retarget(ref, srcRig, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{FrameRate: fps})
	if err != nil {
		t.Fatal(err)
	}
	keyed, err := anim3d.Retarget(clip, srcRig, dst, &mixamoMap, &mannequinMap, anim3d.RetargetOptions{FrameRate: fps})
	if err != nil {
		t.Fatal(err)
	}
	quatOff := func(a, b math3d.Quat) float64 { return 1 - math.Abs(float64(a.Norm().Dot(b.Norm()))) }
	upperArm, _ := dst.BoneIndex("upperarm_l")
	var worstKeyed float64
	for ti, tr := range out.Tracks {
		wt := want.Tracks[ti]
		if tr.JointIndex != wt.JointIndex || len(tr.Rotations) != len(wt.Rotations) || len(tr.Translations) != len(wt.Translations) {
			t.Fatalf("track %d: joint %d with %d keys, reference joint %d with %d", ti, tr.JointIndex, len(tr.Rotations), wt.JointIndex, len(wt.Rotations))
		}
		for k := range tr.Rotations {
			if d := quatOff(tr.Rotations[k].Value, wt.Rotations[k].Value); !(d <= 1e-4) {
				t.Errorf("%s at %v: rotation %v, the Player's %v", dst.BoneName(tr.JointIndex), tr.Rotations[k].Time, tr.Rotations[k].Value, wt.Rotations[k].Value)
			}
			if tr.JointIndex == upperArm {
				worstKeyed = max(worstKeyed, quatOff(keyed.Tracks[ti].Rotations[k].Value, wt.Rotations[k].Value))
			}
		}
		for k := range tr.Translations {
			if d := tr.Translations[k].Value.Sub(wt.Translations[k].Value).Len(); !(d <= 1e-4) {
				t.Errorf("%s at %v: translation %v, the Player's %v", dst.BoneName(tr.JointIndex), tr.Translations[k].Time, tr.Translations[k].Value, wt.Translations[k].Value)
			}
		}
	}
	if !(worstKeyed >= 1e-3) {
		t.Errorf("the keyframe-only clip path matches the cubic spline within %v; the test needs a curve it misses", worstKeyed)
	}

	// The STEP head holds each key until the next.
	headJoint, _ := dst.BoneIndex("head")
	ht := out.Tracks[slices.IndexFunc(out.Tracks, func(tr anim3d.JointTrack) bool { return tr.JointIndex == headJoint })]
	held := func(at time.Duration) math3d.Quat {
		switch {
		case at < 250*time.Millisecond:
			return ht.Rotations[0].Value
		case at < 750*time.Millisecond:
			return ht.Rotations[5].Value
		}
		return ht.Rotations[15].Value
	}
	if ht.Rotations[5].Time != 250*time.Millisecond || ht.Rotations[15].Time != 750*time.Millisecond {
		t.Fatalf("frames 5 and 15 at %v and %v, want 250ms and 750ms", ht.Rotations[5].Time, ht.Rotations[15].Time)
	}
	for _, k := range ht.Rotations {
		if d := quatOff(k.Value, held(k.Time)); !(d <= 1e-6) {
			t.Errorf("head at %v = %v, want the held key %v", k.Time, k.Value, held(k.Time))
		}
	}
	if !(quatOff(ht.Rotations[0].Value, ht.Rotations[5].Value) >= 1e-3) {
		t.Error("the STEP keys retarget to the same rotation; the test needs them apart")
	}
}

// TestBoneMapRejectsDuplicateBones is #3828's fourth acceptance test: two roles naming one bone fail validation at the second role, in Validate and with a line in DecodeBoneMap, and the maps in use still validate.
func TestBoneMapRejectsDuplicateBones(t *testing.T) {
	m := anim3d.BoneMap{Type: "boneMap", Version: 1, Profile: "humanoid", Bones: map[string]string{"Spine": "spine", "Chest": "spine", "Hips": "hips"}}
	var le *loaderr.Error
	if err := m.Validate(); !errors.As(err, &le) || le.Field != "bones.Spine" {
		t.Fatalf("Validate = %v, want a loaderr.Error at bones.Spine", err)
	}
	_, err := anim3d.DecodeBoneMap([]byte("type: boneMap\nversion: 1\nprofile: humanoid\nbones:\n  Hips: hips\n  Chest: spine\n  Spine: spine\n"))
	if !errors.As(err, &le) || le.Line != 7 || le.Field != "bones.Spine" {
		t.Fatalf("DecodeBoneMap = %v, want line 7 at bones.Spine", err)
	}
	for _, ok := range []anim3d.BoneMap{mixamoMap, mannequinMap} {
		if err := ok.Validate(); err != nil {
			t.Errorf("%v", err)
		}
	}
}

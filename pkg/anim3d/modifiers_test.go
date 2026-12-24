package anim3d_test

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// buildHumanoidTestDoc constructs a skinned glTF 2.0 character rig suitable for
// LookAt, TwoBoneIK, ChainIK (with limits), and FootPlacement tests:
//
//	0: MeshNode (non-skin mesh node)
//	1: Hips        at (0, 1.0, 0)
//	2: Spine       parent Hips       at (0, 0.2, 0)
//	3: Chest       parent Spine      at (0, 0.3, 0)
//	4: Head        parent Chest      at (0, 0.25, 0)
//	5: UpperArm.R  parent Chest      at (0.2, 0.15, 0)
//	6: Forearm.R   parent UpperArm.R at (0.35, 0, 0)
//	7: Hand.R      parent Forearm.R  at (0.35, 0, 0)
//	8: UpperLeg.L  parent Hips       at (-0.15, 0, 0)
//	9: LowerLeg.L  parent UpperLeg.L at (0, -0.5, 0)
//	10: Foot.L     parent LowerLeg.L at (0, -0.5, 0)
//	11: Knee.L     parent Hips       at (-0.15, -0.5, -0.6)  (pole bone in front of knee, -Z forward)
//	12: UpperLeg.R parent Hips       at (0.15, 0, 0)
//	13: LowerLeg.R parent UpperLeg.R at (0, -0.5, 0)
//	14: Foot.R     parent LowerLeg.R at (0, -0.5, 0)
//	15: Knee.R     parent Hips       at (0.15, -0.5, -0.6)
func buildHumanoidTestDoc() *gltf.Document {
	id := math3d.QuatIdentity()
	one := math3d.Vec3One()
	nodes := []gltf.Node{
		{Name: "MeshNode", Parent: -1, Mesh: 0, Skin: 0, Rotation: id, Scale: one},
		{Name: "Hips", Parent: -1, Children: []int{2, 8, 11, 12, 15}, Translation: math3d.Vec3{Y: 1.0}, Rotation: id, Scale: one},
		{Name: "Spine", Parent: 1, Children: []int{3}, Translation: math3d.Vec3{Y: 0.2}, Rotation: id, Scale: one},
		{Name: "Chest", Parent: 2, Children: []int{4, 5}, Translation: math3d.Vec3{Y: 0.3}, Rotation: id, Scale: one},
		{Name: "Head", Parent: 3, Translation: math3d.Vec3{Y: 0.25}, Rotation: id, Scale: one},
		{Name: "UpperArm.R", Parent: 3, Children: []int{6}, Translation: math3d.Vec3{X: 0.2, Y: 0.15}, Rotation: id, Scale: one},
		{Name: "Forearm.R", Parent: 5, Children: []int{7}, Translation: math3d.Vec3{X: 0.35}, Rotation: id, Scale: one},
		{Name: "Hand.R", Parent: 6, Translation: math3d.Vec3{X: 0.35}, Rotation: id, Scale: one},
		{Name: "UpperLeg.L", Parent: 1, Children: []int{9}, Translation: math3d.Vec3{X: -0.15}, Rotation: id, Scale: one},
		{Name: "LowerLeg.L", Parent: 8, Children: []int{10}, Translation: math3d.Vec3{Y: -0.5}, Rotation: id, Scale: one},
		{Name: "Foot.L", Parent: 9, Translation: math3d.Vec3{Y: -0.5}, Rotation: id, Scale: one},
		{Name: "Knee.L", Parent: 1, Translation: math3d.Vec3{X: -0.15, Y: -0.5, Z: -0.6}, Rotation: id, Scale: one},
		{Name: "UpperLeg.R", Parent: 1, Children: []int{13}, Translation: math3d.Vec3{X: 0.15}, Rotation: id, Scale: one},
		{Name: "LowerLeg.R", Parent: 12, Children: []int{14}, Translation: math3d.Vec3{Y: -0.5}, Rotation: id, Scale: one},
		{Name: "Foot.R", Parent: 13, Translation: math3d.Vec3{Y: -0.5}, Rotation: id, Scale: one},
		{Name: "Knee.R", Parent: 1, Translation: math3d.Vec3{X: 0.15, Y: -0.5, Z: -0.6}, Rotation: id, Scale: one},
	}
	return &gltf.Document{
		Nodes: nodes,
		Skins: []gltf.Skin{
			{
				Name:     "CharacterSkin",
				Skeleton: 1,
				Joints:   []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15},
			},
		},
	}
}

// evalWorldTransforms computes exact world Mat4 and Quat per joint in rig order
// so tests independently verify solver output.
func evalWorldTransforms(rig *anim3d.Rig, pose anim3d.Pose, modelWorld math3d.Mat4) ([]math3d.Mat4, []math3d.Quat) {
	n := rig.JointCount()
	mats := make([]math3d.Mat4, n)
	rots := make([]math3d.Quat, n)
	done := make([]bool, n)

	var modelRot math3d.Quat
	if _, r, _, ok := modelWorld.Decompose(); ok {
		modelRot = r.Norm()
	} else {
		modelRot = math3d.QuatIdentity()
	}

	var eval func(int)
	eval = func(i int) {
		if done[i] {
			return
		}
		tr := rig.RestTransform(i)
		if i < len(pose.Joints) {
			tr = pose.Joints[i]
		}
		p := rig.Parent(i)
		if p < 0 {
			mats[i] = modelWorld.Mul(tr.ToMat4())
			rots[i] = modelRot.Mul(tr.Rot.Norm()).Norm()
		} else {
			eval(p)
			mats[i] = mats[p].Mul(tr.ToMat4())
			rots[i] = rots[p].Mul(tr.Rot.Norm()).Norm()
		}
		done[i] = true
	}
	for i := range n {
		eval(i)
	}
	return mats, rots
}

func worldPosOf(mats []math3d.Mat4, idx int) math3d.Vec3 {
	m := mats[idx]
	return math3d.Vec3{X: m[12], Y: m[13], Z: m[14]}
}

func quatAngleBetween(a, b math3d.Quat) float32 {
	rel := a.Inverse().Mul(b).Norm()
	if rel.W < 0 {
		rel = math3d.Quat{X: -rel.X, Y: -rel.Y, Z: -rel.Z, W: -rel.W}
	}
	v := math3d.Vec3{X: rel.X, Y: rel.Y, Z: rel.Z}
	return 2 * float32(math.Atan2(float64(v.Len()), float64(rel.W)))
}

func TestRigValidation(t *testing.T) {
	if _, err := anim3d.NewRig(nil, 0); err == nil {
		t.Fatal("NewRig(nil, 0) succeeded, want error")
	}
	doc := buildHumanoidTestDoc()
	if _, err := anim3d.NewRig(doc, -1); err == nil {
		t.Fatal("NewRig(doc, -1) succeeded, want error")
	}
	if _, err := anim3d.NewRig(doc, 1); err == nil {
		t.Fatal("NewRig(doc, 1) succeeded, want error")
	}

	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatalf("NewRig: %v", err)
	}
	if rig.JointCount() != len(doc.Nodes) {
		t.Fatalf("JointCount = %d, want %d", rig.JointCount(), len(doc.Nodes))
	}
	if _, ok := rig.BoneIndex("MeshNode"); ok {
		t.Fatal("non-skin MeshNode should not be registered in skinned Rig")
	}
	headIdx, ok := rig.BoneIndex("Head")
	if !ok || headIdx != 4 {
		t.Fatalf("BoneIndex(Head) = (%d, %v), want (4, true)", headIdx, ok)
	}
	chain, ok := rig.Chain("Spine", "Hand.R")
	if !ok || len(chain) != 5 {
		t.Fatalf("Chain(Spine, Hand.R) = (%v, %v), want len 5", chain, ok)
	}
	if _, ok := rig.Chain("Hand.R", "Spine"); ok {
		t.Fatal("reversed chain should fail")
	}

	// NewRigFromBones validation.
	if _, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{{Name: "A", Parent: 0}}); err == nil {
		t.Fatal("self-parent cycle succeeded, want error")
	}
	if _, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{{Name: "A", Parent: 1}, {Name: "B", Parent: 0}}); err == nil {
		t.Fatal("two-node cycle succeeded, want error")
	}
	if _, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{{Name: "A", Parent: 5}}); err == nil {
		t.Fatal("out-of-range parent succeeded, want error")
	}

	// Disconnected multi-root skeleton with child listed before parent, non-unit
	// rest rotation, zero scale, and duplicate bone names.
	multiRig, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{
		{Name: "ChildA", Parent: 1, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 1}, Rot: math3d.Quat{W: 3}, Scale: math3d.Vec3{}}},
		{Name: "RootA", Parent: -1, Rest: math3d.Transform{Pos: math3d.Vec3{X: 2}}},
		{Name: "RootB", Parent: -1, Rest: math3d.Transform{Pos: math3d.Vec3{X: -2}}},
		{Name: "RootA", Parent: 2, Rest: math3d.Transform{Pos: math3d.Vec3{Y: 0.5}}}, // duplicate name
	})
	if err != nil {
		t.Fatalf("multi-root NewRigFromBones: %v", err)
	}
	if idx, ok := multiRig.BoneIndex("RootA"); !ok || idx != 1 {
		t.Fatalf("duplicate BoneIndex(RootA) = (%d, %v), want (1, true)", idx, ok)
	}
	childRest := multiRig.RestTransform(0)
	if !math3d.ApproxEqual(childRest.Rot.Len(), 1, 1e-5) || childRest.Scale != math3d.Vec3One() {
		t.Fatalf("RestTransform not sanitized: %+v", childRest)
	}
	// Verify topological evaluation order via FK in ModifierContext: ChildA must
	// land at RootA + (0, 1, 0) = (2, 1, 0) even though ChildA has index 0 < 1.
	var childWorld math3d.Vec3
	checkStack := anim3d.NewModifierStack(multiRig, anim3d.PoseModifierFunc(func(p *anim3d.Pose, ctx *anim3d.ModifierContext) {
		childWorld = ctx.WorldPosition(p, 0)
	}))
	_ = checkStack.Apply(multiRig.RestPose(), math3d.Mat4Identity())
	if !childWorld.ApproxEqual(math3d.Vec3{X: 2, Y: 1, Z: 0}, 1e-5) {
		t.Fatalf("child-before-parent FK WorldPosition = %v, want (2, 1, 0)", childWorld)
	}
}

func TestModifierStackInfluence(t *testing.T) {
	rig, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{
		{Name: "Root", Parent: -1, Rest: math3d.TransformIdentity()},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := anim3d.NewPose(1)
	s := anim3d.NewModifierStack(rig, anim3d.PoseModifierFunc(func(p *anim3d.Pose, _ *anim3d.ModifierContext) {
		p.Joints[0].Pos.X = 4
	}))

	s.SetInfluence(0, 0)
	if got := s.Apply(p, math3d.Mat4Identity()).Joints[0].Pos.X; got != 0 {
		t.Fatalf("zero influence applied: got X = %v, want 0", got)
	}
	s.SetInfluence(0, float32(math.NaN()))
	if got := s.Apply(p, math3d.Mat4Identity()).Joints[0].Pos.X; got != 0 {
		t.Fatalf("NaN influence applied: got X = %v, want 0", got)
	}
	s.SetInfluence(0, 1)
	if got := s.Apply(p, math3d.Mat4Identity()).Joints[0].Pos.X; got != 4 {
		t.Fatalf("full influence gave X = %v, want 4", got)
	}
	s.SetInfluence(0, 0.25)
	if got := s.Apply(p, math3d.Mat4Identity()).Joints[0].Pos.X; got != 1 {
		t.Fatalf("influence 0.25 gave X = %v, want 1", got)
	}
	if p.Joints[0].Pos.X != 0 {
		t.Fatal("Apply mutated its input pose")
	}

	// Influence 0 across a full humanoid modifier stack returns exact input pose.
	doc := buildHumanoidTestDoc()
	hRig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	base := hRig.RestPose()
	full := anim3d.NewModifierStack(hRig,
		&anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6},
		&anim3d.TwoBoneIK{Root: "UpperLeg.L", Mid: "LowerLeg.L", Tip: "Foot.L", PoleBone: "Knee.L"},
		&anim3d.ChainIK{Root: "Spine", Tip: "Hand.R", Solver: anim3d.CCD},
	)
	full.SetTarget("Head", math3d.Vec3{X: 3, Y: 2, Z: -2})
	full.SetTarget("Foot.L", math3d.Vec3{X: -0.15, Y: 0.2, Z: -0.2})
	full.SetTarget("Hand.R", math3d.Vec3{X: 0.5, Y: 1.8, Z: -0.4})
	for i := range 3 {
		full.SetInfluence(i, 0)
	}
	got := full.Apply(base, math3d.Mat4Identity())
	for i := range base.Joints {
		if got.Joints[i] != base.Joints[i] {
			t.Fatalf("joint %d changed at influence 0: got %+v, want %+v", i, got.Joints[i], base.Joints[i])
		}
	}
}

func TestLookAtLimitsClampYawAndPitch(t *testing.T) {
	doc := buildHumanoidTestDoc()
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	headIdx, _ := rig.BoneIndex("Head")

	const maxYaw = 0.7
	const maxPitch = 0.4

	stack := anim3d.NewModifierStack(rig, &anim3d.LookAt{
		Bone:     "Head",
		Forward:  math3d.Vec3Forward(),
		MaxYaw:   maxYaw,
		MaxPitch: maxPitch,
	})
	base := rig.RestPose()
	model := math3d.Mat4Identity()
	baseMats, _ := evalWorldTransforms(rig, base, model)
	headPos := worldPosOf(baseMats, headIdx)

	cases := []struct {
		name      string
		offset    math3d.Vec3
		wantYaw   float32
		wantPitch float32
	}{
		{"inside limits", math3d.Vec3{X: 0.3, Y: 0.2, Z: -1.0}, float32(math.Atan2(0.3, 1.0)), float32(math.Atan2(0.2, math.Hypot(0.3, 1.0)))},
		{"clamp +yaw", math3d.Vec3{X: 5.0, Y: 0, Z: 0.5}, maxYaw, 0},
		{"clamp -yaw", math3d.Vec3{X: -5.0, Y: 0, Z: 0.5}, -maxYaw, 0},
		{"clamp +pitch", math3d.Vec3{X: 0, Y: 5.0, Z: -0.2}, 0, maxPitch},
		{"clamp -pitch", math3d.Vec3{X: 0, Y: -5.0, Z: -0.2}, 0, -maxPitch},
		{"clamp both", math3d.Vec3{X: 4.0, Y: 4.0, Z: 1.0}, maxYaw, maxPitch},
		{"directly behind", math3d.Vec3{X: 0, Y: 0, Z: 5.0}, maxYaw, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stack.SetTarget("Head", headPos.Add(tc.offset))
			pose := stack.Apply(base, model)
			_, rots := evalWorldTransforms(rig, pose, model)
			fwd := rots[headIdx].RotateVec3(math3d.Vec3Forward()).Norm()

			gotYaw := float32(math.Atan2(float64(fwd.X), float64(-fwd.Z)))
			gotPitch := float32(math.Atan2(float64(fwd.Y), math.Hypot(float64(fwd.X), float64(-fwd.Z))))

			if !(math.Abs(float64(gotYaw)) <= maxYaw+1e-4) {
				t.Errorf("yaw = %v exceeds MaxYaw %v", gotYaw, maxYaw)
			}
			if !(math.Abs(float64(gotPitch)) <= maxPitch+1e-4) {
				t.Errorf("pitch = %v exceeds MaxPitch %v", gotPitch, maxPitch)
			}
			if !math3d.ApproxEqual(gotYaw, tc.wantYaw, 1e-3) {
				t.Errorf("yaw = %v, want %v", gotYaw, tc.wantYaw)
			}
			if !math3d.ApproxEqual(gotPitch, tc.wantPitch, 1e-3) {
				t.Errorf("pitch = %v, want %v", gotPitch, tc.wantPitch)
			}

			// Verify zero roll/twist introduced: local right axis stays horizontal (Y == 0).
			right := rots[headIdx].RotateVec3(math3d.Vec3Right()).Norm()
			if !(math.Abs(float64(right.Y)) <= 1e-4) {
				t.Errorf("spurious roll introduced: world right.Y = %v, want 0", right.Y)
			}
		})
	}

	// Smoothing determinism and convergence across fixed steps.
	s1 := anim3d.NewModifierStack(rig, &anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 8})
	s2 := anim3d.NewModifierStack(rig, &anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 8})
	target := headPos.Add(math3d.Vec3{X: 1, Y: 0.2, Z: -1})
	s1.SetTarget("Head", target)
	s2.SetTarget("Head", target)
	s1.SetStepDuration(time.Second / 60)
	s2.SetStepDuration(time.Second / 60)

	var p1, p2 anim3d.Pose
	first := s1.Apply(base, model).Clone()
	_ = s2.Apply(base, model)
	for range 120 {
		p1 = s1.Apply(base, model)
		p2 = s2.Apply(base, model)
	}
	if p1.Joints[headIdx] != p2.Joints[headIdx] {
		t.Fatalf("non-deterministic smoothed LookAt: %+v vs %+v", p1.Joints[headIdx], p2.Joints[headIdx])
	}
	if first.Joints[headIdx].Rot.ApproxEqual(p1.Joints[headIdx].Rot, 1e-2) {
		t.Fatal("smoothed LookAt did not advance over time")
	}
	_, rots := evalWorldTransforms(rig, p1, model)
	gotFwd := rots[headIdx].RotateVec3(math3d.Vec3Forward()).Norm()
	wantFwd := target.Sub(headPos).Norm()
	if !gotFwd.ApproxEqual(wantFwd, 1e-3) {
		t.Fatalf("smoothed LookAt failed to converge: got %v, want %v", gotFwd, wantFwd)
	}

	// Frame-rate independence: one 1/30s step matches two 1/60s steps, and Reset
	// restarts smoothing cleanly.
	sBig := anim3d.NewModifierStack(rig, &anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 6})
	sSmall := anim3d.NewModifierStack(rig, &anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 6})
	sBig.SetTarget("Head", target)
	sSmall.SetTarget("Head", target)
	pBig := sBig.ApplyStep(base, model, 1.0/30.0).Clone()
	_ = sSmall.ApplyStep(base, model, 1.0/60.0)
	pSmall := sSmall.ApplyStep(base, model, 1.0/60.0).Clone()
	if !pBig.Joints[headIdx].Rot.ApproxEqual(pSmall.Joints[headIdx].Rot, 1e-4) {
		t.Fatalf("smoothed LookAt not frame-rate independent: 1x(1/30)=%+v vs 2x(1/60)=%+v", pBig.Joints[headIdx].Rot, pSmall.Joints[headIdx].Rot)
	}
	sBig.Reset()
	pAfterReset := sBig.ApplyStep(base, model, 1.0/30.0).Clone()
	if !pAfterReset.Joints[headIdx].Rot.ApproxEqual(pBig.Joints[headIdx].Rot, 1e-5) {
		t.Fatalf("Reset did not restore initial smoothing state: %+v vs %+v", pAfterReset.Joints[headIdx].Rot, pBig.Joints[headIdx].Rot)
	}

	// Non-identity modelWorld + rotated parent + degenerate/NaN inputs never yield NaN.
	rotModel := math3d.Translate(math3d.Vec3{X: 2, Y: 1, Z: -3}).Mul(math3d.RotateY(0.8)).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}))
	chestIdx, _ := rig.BoneIndex("Chest")
	twistedBase := rig.RestPose()
	twistedBase.Joints[chestIdx].Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), -0.5)
	rmMats, _ := evalWorldTransforms(rig, twistedBase, rotModel)
	rotHeadPos := worldPosOf(rmMats, headIdx)
	rotTarget := rotHeadPos.Add(math3d.Vec3{X: 0.5, Y: 0.3, Z: -1.5})
	rotStack := anim3d.NewModifierStack(rig, &anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.5, MaxPitch: 1.0})
	rotStack.SetTarget("Head", rotTarget)
	rotSolved := rotStack.Apply(twistedBase, rotModel)
	_, rotRots := evalWorldTransforms(rig, rotSolved, rotModel)
	gotRotFwd := rotRots[headIdx].RotateVec3(math3d.Vec3Forward()).Norm()
	wantRotFwd := rotTarget.Sub(rotHeadPos).Norm()
	if !gotRotFwd.ApproxEqual(wantRotFwd, 1e-3) {
		t.Fatalf("LookAt under rotated modelWorld+parent: got fwd=%v, want %v", gotRotFwd, wantRotFwd)
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	degenStack := anim3d.NewModifierStack(rig, &anim3d.LookAt{
		Bone:     "Head",
		Forward:  math3d.Vec3{},
		Up:       math3d.Vec3Forward(), // colinear with defaulted Forward
		MaxYaw:   nan,
		MaxPitch: inf,
		Smooth:   nan,
	})
	degenStack.SetTarget("Head", headPos) // target == bonePos
	for _, m := range []math3d.Mat4{math3d.Mat4Identity(), math3d.Scale(math3d.Vec3{X: 1, Y: 0, Z: 1})} {
		for _, dt := range []float32{-1, nan, inf, 0} {
			out := degenStack.ApplyStep(base, m, dt)
			r := out.Joints[headIdx].Rot
			if math.IsNaN(float64(r.X)) || math.IsNaN(float64(r.Y)) || math.IsNaN(float64(r.Z)) || math.IsNaN(float64(r.W)) {
				t.Fatalf("degenerate LookAt produced NaN rotation: %+v", r)
			}
		}
	}
}

func TestTwoBoneIKOnGLTFTestRig(t *testing.T) {
	doc := buildHumanoidTestDoc()
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	upperIdx, _ := rig.BoneIndex("UpperLeg.L")
	lowerIdx, _ := rig.BoneIndex("LowerLeg.L")
	footIdx, _ := rig.BoneIndex("Foot.L")

	stack := anim3d.NewModifierStack(rig, &anim3d.TwoBoneIK{
		Root:     "UpperLeg.L",
		Mid:      "LowerLeg.L",
		Tip:      "Foot.L",
		PoleBone: "Knee.L",
	})

	// Test under a translated and Y-rotated modelWorld to prove local/world conversion works.
	model := math3d.Translate(math3d.Vec3{X: 3, Y: 0.5, Z: -2}).Mul(math3d.RotateY(0.6))
	base := rig.RestPose()

	// Add initial axial twist around UpperLeg.L's bone axis (+Y/-Y) to verify twist preservation.
	base.Joints[upperIdx].Rot = math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.35)

	baseMats, _ := evalWorldTransforms(rig, base, model)
	hipPos := worldPosOf(baseMats, upperIdx)
	// Place a reachable foot target slightly raised and forward in character space.
	localTarget := math3d.Vec3{X: -0.15, Y: 0.25, Z: -0.25}
	targetWorld := model.TransformPoint(localTarget)
	if !(hipPos.Dist(targetWorld) < 1.0) {
		t.Fatalf("test setup error: target %v not strictly inside reach from hip %v", targetWorld, hipPos)
	}

	stack.SetTarget("Foot.L", targetWorld)
	solved := stack.Apply(base, model).Clone()

	mats, _ := evalWorldTransforms(rig, solved, model)
	gotHip := worldPosOf(mats, upperIdx)
	gotKnee := worldPosOf(mats, lowerIdx)
	gotFoot := worldPosOf(mats, footIdx)

	if dist := gotFoot.Dist(targetWorld); !(dist <= 1e-3) {
		t.Fatalf("Foot.L missed target: got %v, want %v (err=%v)", gotFoot, targetWorld, dist)
	}
	if !math3d.ApproxEqual(gotHip.Dist(gotKnee), 0.5, 1e-4) {
		t.Fatalf("upper leg length changed: %v", gotHip.Dist(gotKnee))
	}
	if !math3d.ApproxEqual(gotKnee.Dist(gotFoot), 0.5, 1e-4) {
		t.Fatalf("lower leg length changed: %v", gotKnee.Dist(gotFoot))
	}

	// Verify axial twist on UpperLeg.L is preserved compared to an untwisted solve.
	untwistedBase := rig.RestPose()
	untwistedSolved := stack.Apply(untwistedBase, model).Clone()
	_, rotsTwisted := evalWorldTransforms(rig, solved, model)
	_, rotsUntwisted := evalWorldTransforms(rig, untwistedSolved, model)
	relTwist := rotsUntwisted[upperIdx].Inverse().Mul(rotsTwisted[upperIdx]).Norm()
	wantTwist := math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.35)
	if !relTwist.ApproxEqual(wantTwist, 1e-4) {
		t.Fatalf("TwoBoneIK did not preserve axial twist: got rel=%+v, want %+v", relTwist, wantTwist)
	}

	// Knee should bend toward Knee.L (character -Z forward direction).
	charFwd := model.TransformDir(math3d.Vec3Forward()).Norm()
	midChord := gotHip.Add(gotFoot).Scale(0.5)
	if !(gotKnee.Sub(midChord).Dot(charFwd) > 0) {
		t.Fatalf("knee bent away from PoleBone Knee.L: knee=%v midChord=%v fwd=%v", gotKnee, midChord, charFwd)
	}

	// Collinear pole target and target == hip produce finite bone-length-preserving pose.
	stack.SetPoleTarget("Foot.L", targetWorld)
	colPole := stack.Apply(base, model).Clone()
	cpMats, _ := evalWorldTransforms(rig, colPole, model)
	if d := worldPosOf(cpMats, footIdx).Dist(targetWorld); !(d <= 1e-3) {
		t.Fatalf("collinear pole TwoBoneIK missed target: dist=%v", d)
	}
	stack.ClearPoleTarget("Foot.L")
	stack.SetTarget("Foot.L", hipPos)
	folded := stack.Apply(base, model).Clone()
	fMats, _ := evalWorldTransforms(rig, folded, model)
	if !math3d.ApproxEqual(worldPosOf(fMats, upperIdx).Dist(worldPosOf(fMats, lowerIdx)), 0.5, 1e-4) ||
		!math3d.ApproxEqual(worldPosOf(fMats, lowerIdx).Dist(worldPosOf(fMats, footIdx)), 0.5, 1e-4) {
		t.Fatalf("target==hip changed bone lengths")
	}

	// Direct SolveTwoBoneIK with NaN target/pole stays finite.
	nanV := math3d.Vec3{X: float32(math.NaN())}
	nm, ne, rr, mr := anim3d.SolveTwoBoneIK(math3d.Vec3{}, math3d.Vec3{Y: -1}, math3d.Vec3{Y: -2}, nanV, nanV)
	if !nm.IsFinite() || !ne.IsFinite() || math.IsNaN(float64(rr.W)) || math.IsNaN(float64(mr.W)) {
		t.Fatalf("SolveTwoBoneIK produced NaN on non-finite input")
	}

	// Unreachable target clamps cleanly without NaN and stretches along hip->target.
	farTarget := hipPos.Add(math3d.Vec3{X: 0, Y: -5, Z: -5})
	stack.SetTarget("Foot.L", farTarget)
	stretched := stack.Apply(base, model)
	for i, j := range stretched.Joints {
		if !j.Pos.IsFinite() || !j.Scale.IsFinite() {
			t.Fatalf("joint %d non-finite on unreachable target: %+v", i, j)
		}
	}
	farMats, _ := evalWorldTransforms(rig, stretched, model)
	gotFarFoot := worldPosOf(farMats, footIdx)
	wantDir := farTarget.Sub(hipPos).Norm()
	gotDir := gotFarFoot.Sub(hipPos).Norm()
	if !gotDir.ApproxEqual(wantDir, 1e-3) {
		t.Fatalf("unreachable target dir = %v, want %v", gotDir, wantDir)
	}
}

func TestSolveCCD(t *testing.T) {
	joints := []math3d.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 2, Y: 0, Z: 0},
		{X: 3, Y: 0, Z: 0},
	}
	target := math3d.Vec3{X: 1.2, Y: 1.5, Z: 0.4}
	solved := anim3d.SolveCCD(joints, target, 60, 1e-4)
	if len(solved) != len(joints) {
		t.Fatalf("len = %d, want %d", len(solved), len(joints))
	}
	if !solved[0].ApproxEqual(joints[0], 1e-5) {
		t.Fatalf("root moved: %v", solved[0])
	}
	if d := solved[len(solved)-1].Dist(target); !(d <= 1e-3) {
		t.Fatalf("CCD missed target: dist=%v, end=%v, target=%v", d, solved[len(solved)-1], target)
	}
	for i := range len(solved) - 1 {
		if l := solved[i+1].Dist(solved[i]); !math3d.ApproxEqual(l, 1.0, 1e-4) {
			t.Fatalf("segment %d length = %v, want 1", i, l)
		}
	}

	// Collinear target inside reach still converges.
	collinear := anim3d.SolveCCD(joints, math3d.Vec3{X: 1.0, Y: 0, Z: 0}, 30, 1e-3)
	if d := collinear[len(collinear)-1].Dist(math3d.Vec3{X: 1, Y: 0, Z: 0}); !(d <= 1e-2) {
		t.Fatalf("collinear CCD missed target: dist=%v", d)
	}

	// Edge cases: empty, single, NaN.
	if got := anim3d.SolveCCD(nil, target, 10, 1e-4); got != nil {
		t.Fatalf("empty SolveCCD = %v, want nil", got)
	}
	nanTarget := math3d.Vec3{X: float32(math.NaN())}
	gotNaN := anim3d.SolveCCD(joints, nanTarget, 10, 1e-4)
	for i := range joints {
		if gotNaN[i] != joints[i] {
			t.Fatalf("NaN target mutated joint %d", i)
		}
	}
}

func TestChainIKCCDWithJointLimits(t *testing.T) {
	doc := buildHumanoidTestDoc()
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	forearmIdx, _ := rig.BoneIndex("Forearm.R")
	upperArmIdx, _ := rig.BoneIndex("UpperArm.R")
	handIdx, _ := rig.BoneIndex("Hand.R")

	// 1. Cone/swing angle limit without explicit Axis (matches issue #1406 proposal).
	const minA = 0.0
	const maxA = 0.8
	stack := anim3d.NewModifierStack(rig, &anim3d.ChainIK{
		Root:       "Spine",
		Tip:        "Hand.R",
		Solver:     anim3d.CCD,
		Iterations: 20,
		Tolerance:  1e-4,
		Limits: []anim3d.JointLimit{
			{Bone: "Forearm.R", MinAngle: minA, MaxAngle: maxA},
			{Bone: "UpperArm.R", MinAngle: 0, MaxAngle: 1.0},
		},
	})

	base := rig.RestPose()
	model := math3d.Mat4Identity()
	targets := []math3d.Vec3{
		{X: 0.4, Y: 1.9, Z: -0.3},
		{X: -0.6, Y: 1.0, Z: 0.6},
		{X: 0.2, Y: 0.3, Z: -0.8},
		{X: 0.0, Y: 2.5, Z: 0.0},
		{X: 1.5, Y: 1.6, Z: 0.5},
	}

	for _, target := range targets {
		stack.SetTarget("Hand.R", target)
		solved := stack.Apply(base, model)

		forearmAngle := quatAngleBetween(rig.RestTransform(forearmIdx).Rot, solved.Joints[forearmIdx].Rot)
		if !(forearmAngle <= maxA+1e-4) {
			t.Errorf("target %v: Forearm.R angle = %v exceeds MaxAngle %v", target, forearmAngle, maxA)
		}
		upperAngle := quatAngleBetween(rig.RestTransform(upperArmIdx).Rot, solved.Joints[upperArmIdx].Rot)
		if !(upperAngle <= 1.0+1e-4) {
			t.Errorf("target %v: UpperArm.R angle = %v exceeds MaxAngle 1.0", target, upperAngle)
		}
	}

	// 2. Explicit hinge-axis limit: Forearm.R bends only around +Z in [0, 1.2].
	hingeStack := anim3d.NewModifierStack(rig, &anim3d.ChainIK{
		Root:       "UpperArm.R",
		Tip:        "Hand.R",
		Solver:     anim3d.CCD,
		Iterations: 25,
		Tolerance:  1e-4,
		Limits: []anim3d.JointLimit{
			{Bone: "Forearm.R", Axis: math3d.Vec3{Z: 1}, MinAngle: 0, MaxAngle: 1.2},
		},
	})
	for _, target := range targets {
		hingeStack.SetTarget("Hand.R", target)
		solved := hingeStack.Apply(base, model)
		rel := rig.RestTransform(forearmIdx).Rot.Inverse().Mul(solved.Joints[forearmIdx].Rot).Norm()
		if rel.W < 0 {
			rel = math3d.Quat{X: -rel.X, Y: -rel.Y, Z: -rel.Z, W: -rel.W}
		}
		// Must be a pure Z rotation (X and Y imaginary parts ~ 0) with signed angle in [0, 1.2].
		if !(math.Abs(float64(rel.X)) <= 1e-4) || !(math.Abs(float64(rel.Y)) <= 1e-4) {
			t.Errorf("hinge limit leaked off-axis rotation: rel=%+v", rel)
		}
		signedAngle := 2 * float32(math.Atan2(float64(rel.Z), float64(rel.W)))
		if !(signedAngle >= -1e-4) || !(signedAngle <= 1.2+1e-4) {
			t.Errorf("target %v: hinge angle = %v outside [0, 1.2]", target, signedAngle)
		}
	}

	// 2b. Hinge wrap-around across ±pi: Forearm.R with hinge [0, 2.6] bent to 2.4 rad
	// and pulled past pi must clamp at 2.6 rad instead of snapping to 0.
	wrapStack := anim3d.NewModifierStack(rig, &anim3d.ChainIK{
		Root:       "UpperArm.R",
		Tip:        "Hand.R",
		Solver:     anim3d.CCD,
		Iterations: 1,
		Tolerance:  1e-4,
		Limits: []anim3d.JointLimit{
			{Bone: "Forearm.R", Axis: math3d.Vec3{Z: 1}, MinAngle: 0, MaxAngle: 2.6},
			{Bone: "UpperArm.R", Axis: math3d.Vec3{Z: 1}, MinAngle: 0, MaxAngle: 0}, // lock upper arm
		},
	})
	bentBase := rig.RestPose()
	bentBase.Joints[forearmIdx].Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 2.4)
	bentMats, _ := evalWorldTransforms(rig, bentBase, model)
	forearmPos := worldPosOf(bentMats, forearmIdx)
	// Place target at angle +3.3 rad (-2.98 rad wrapped) from +X around +Z.
	wrapTarget := forearmPos.Add(math3d.Vec3{X: float32(math.Cos(3.3)) * 0.35, Y: float32(math.Sin(3.3)) * 0.35})
	wrapStack.SetTarget("Hand.R", wrapTarget)
	wrapSolved := wrapStack.Apply(bentBase, model)
	relWrap := rig.RestTransform(forearmIdx).Rot.Inverse().Mul(wrapSolved.Joints[forearmIdx].Rot).Norm()
	if relWrap.W < 0 {
		relWrap = math3d.Quat{X: -relWrap.X, Y: -relWrap.Y, Z: -relWrap.Z, W: -relWrap.W}
	}
	wrapAngle := 2 * float32(math.Atan2(float64(relWrap.Z), float64(relWrap.W)))
	if !math3d.ApproxEqual(wrapAngle, 2.6, 1e-3) {
		t.Fatalf("hinge wrap-around across pi snapped to %v, want clamped at 2.6", wrapAngle)
	}

	// 2c. Blended influence (0.5) never exceeds cone or hinge JointLimits from rest.
	stack.SetInfluence(0, 0.5)
	hingeStack.SetInfluence(0, 0.5)
	for _, target := range targets {
		stack.SetTarget("Hand.R", target)
		blended := stack.Apply(base, model)
		if a := quatAngleBetween(rig.RestTransform(forearmIdx).Rot, blended.Joints[forearmIdx].Rot); !(a <= maxA+1e-4) {
			t.Errorf("blended cone limit exceeded: %v > %v", a, maxA)
		}
		hingeStack.SetTarget("Hand.R", target)
		blendedH := hingeStack.Apply(base, model)
		relH := rig.RestTransform(forearmIdx).Rot.Inverse().Mul(blendedH.Joints[forearmIdx].Rot).Norm()
		if relH.W < 0 {
			relH = math3d.Quat{X: -relH.X, Y: -relH.Y, Z: -relH.Z, W: -relH.W}
		}
		if !(math.Abs(float64(relH.X)) <= 1e-4) || !(math.Abs(float64(relH.Y)) <= 1e-4) {
			t.Errorf("blended hinge limit leaked off-axis rotation: %+v", relH)
		}
		sa := 2 * float32(math.Atan2(float64(relH.Z), float64(relH.W)))
		if !(sa >= -1e-4) || !(sa <= 1.2+1e-4) {
			t.Errorf("blended hinge angle %v outside [0, 1.2]", sa)
		}
	}
	stack.SetInfluence(0, 1)
	hingeStack.SetInfluence(0, 1)

	// 3. FABRIK solver mode reaches a reachable target accurately and respects limits.
	fabrikStack := anim3d.NewModifierStack(rig, &anim3d.ChainIK{
		Root:       "Spine",
		Tip:        "Hand.R",
		Solver:     anim3d.FABRIK,
		Iterations: 20,
		Tolerance:  1e-4,
	})
	reachTarget := math3d.Vec3{X: 0.65, Y: 1.85, Z: -0.25}
	fabrikStack.SetTarget("Hand.R", reachTarget)
	fabPose := fabrikStack.Apply(base, model)
	fabMats, _ := evalWorldTransforms(rig, fabPose, model)
	if d := worldPosOf(fabMats, handIdx).Dist(reachTarget); !(d <= 1e-2) {
		t.Fatalf("ChainIK FABRIK missed reachable target: dist=%v", d)
	}

	fabLimStack := anim3d.NewModifierStack(rig, &anim3d.ChainIK{
		Root:       "Spine",
		Tip:        "Hand.R",
		Solver:     anim3d.FABRIK,
		Iterations: 15,
		Limits: []anim3d.JointLimit{
			{Bone: "Forearm.R", MinAngle: 0.9, MaxAngle: 0.4}, // intentionally reversed
		},
	})
	overBent := rig.RestPose()
	overBent.Joints[forearmIdx].Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 2.0)
	fabLimStack.SetTarget("Hand.R", reachTarget)
	fabLimPose := fabLimStack.Apply(overBent, model)
	if a := quatAngleBetween(rig.RestTransform(forearmIdx).Rot, fabLimPose.Joints[forearmIdx].Rot); !(a >= 0.4-1e-3) || !(a <= 0.9+1e-3) {
		t.Fatalf("FABRIK limit angle = %v, want in [0.4, 0.9]", a)
	}
}

func TestFootPlacement(t *testing.T) {
	doc := buildHumanoidTestDoc()
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	hipsIdx, _ := rig.BoneIndex("Hips")
	footLIdx, _ := rig.BoneIndex("Foot.L")
	footRIdx, _ := rig.BoneIndex("Foot.R")

	// Case 1: Stairs — left foot on a +0.25 step, right foot on a -0.20 drop.
	// Pelvis should lower by -0.20 so Foot.R reaches without stretching, while
	// Foot.L bends its knee to sit on the +0.25 step and both feet stay level.
	stairRay := func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
		if from.X < 0 {
			return math3d.Vec3{X: from.X, Y: 0.25, Z: from.Z}, math3d.Vec3Up(), true
		}
		return math3d.Vec3{X: from.X, Y: -0.20, Z: from.Z}, math3d.Vec3Up(), true
	}

	fp := &anim3d.FootPlacement{
		Pelvis: "Hips",
		Feet: []anim3d.FootConfig{
			{Foot: "Foot.L", PoleBone: "Knee.L"},
			{Foot: "Foot.R", PoleBone: "Knee.R"},
		},
		Ray:             stairRay,
		RayUp:           0.6,
		RayDown:         0.6,
		MaxPelvisOffset: 0.5,
	}
	stack := anim3d.NewModifierStack(rig, fp)
	base := rig.RestPose()
	solved := stack.Apply(base, math3d.Mat4Identity())

	mats, rots := evalWorldTransforms(rig, solved, math3d.Mat4Identity())
	if !math3d.ApproxEqual(worldPosOf(mats, hipsIdx).Y, 0.80, 1e-3) {
		t.Fatalf("pelvis Y = %v, want 0.80 (lowered by -0.20)", worldPosOf(mats, hipsIdx).Y)
	}
	if !math3d.ApproxEqual(worldPosOf(mats, footLIdx).Y, 0.25, 1e-2) {
		t.Fatalf("Foot.L Y = %v, want 0.25", worldPosOf(mats, footLIdx).Y)
	}
	if !math3d.ApproxEqual(worldPosOf(mats, footRIdx).Y, -0.20, 1e-2) {
		t.Fatalf("Foot.R Y = %v, want -0.20", worldPosOf(mats, footRIdx).Y)
	}
	// Both feet stay level with flat stair surfaces even though Foot.L's knee bent.
	if upL := rots[footLIdx].RotateVec3(math3d.Vec3Up()).Norm(); !upL.ApproxEqual(math3d.Vec3Up(), 1e-3) {
		t.Fatalf("Foot.L world up = %v, want (0,1,0)", upL)
	}

	// Case 2: Single-foot proposal form on a 25-degree sloped surface raised by +0.15.
	slopeNormal := math3d.Vec3{X: 0, Y: float32(math.Cos(0.4)), Z: float32(math.Sin(0.4))}.Norm()
	single := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{
		Foot: "Foot.L",
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return math3d.Vec3{X: from.X, Y: 0.15, Z: from.Z}, slopeNormal, true
		},
	})
	sloped := single.Apply(base, math3d.Mat4Identity())
	sMats, sRots := evalWorldTransforms(rig, sloped, math3d.Mat4Identity())
	if !math3d.ApproxEqual(worldPosOf(sMats, hipsIdx).Y, 1.15, 1e-3) {
		t.Fatalf("raised pelvis Y = %v, want 1.15", worldPosOf(sMats, hipsIdx).Y)
	}
	if gotUp := sRots[footLIdx].RotateVec3(math3d.Vec3Up()).Norm(); !gotUp.ApproxEqual(slopeNormal, 1e-3) {
		t.Fatalf("sloped Foot.L up = %v, want %v", gotUp, slopeNormal)
	}

	// Case 3: Ray miss leaves pose unchanged.
	missStack := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{
		Foot: "Foot.L",
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return math3d.Vec3{}, math3d.Vec3{}, false
		},
	})
	missed := missStack.Apply(base, math3d.Mat4Identity())
	for i := range base.Joints {
		if missed.Joints[i] != base.Joints[i] {
			t.Fatalf("ray miss changed joint %d", i)
		}
	}

	// Case 4: Partial hit (left hits with non-unit/downward normal, right misses),
	// plus nil RayFunc, zero normal, and over-extended leg clamp.
	partialStack := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{
		Pelvis: "Hips",
		Feet: []anim3d.FootConfig{
			{Foot: "Foot.L", PoleBone: "Knee.L"},
			{Foot: "Foot.R", PoleBone: "Knee.R"},
		},
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			if from.X < 0 {
				// Non-unit inverted normal (0, -5, 0) should flip to (0, 1, 0).
				return math3d.Vec3{X: from.X, Y: 0.15, Z: from.Z}, math3d.Vec3{Y: -5}, true
			}
			return math3d.Vec3{}, math3d.Vec3{}, false
		},
	})
	partial := partialStack.Apply(base, math3d.Mat4Identity()).Clone()
	pMats, _ := evalWorldTransforms(rig, partial, math3d.Mat4Identity())
	if !math3d.ApproxEqual(worldPosOf(pMats, hipsIdx).Y, 1.15, 1e-3) {
		t.Fatalf("partial hit pelvis Y = %v, want 1.15", worldPosOf(pMats, hipsIdx).Y)
	}
	upperRIdx, _ := rig.BoneIndex("UpperLeg.R")
	lowerRIdx, _ := rig.BoneIndex("LowerLeg.R")
	if partial.Joints[upperRIdx].Rot != base.Joints[upperRIdx].Rot || partial.Joints[lowerRIdx].Rot != base.Joints[lowerRIdx].Rot {
		t.Fatal("missing foot's leg rotations were modified on partial hit")
	}

	// Nil Ray and zero normal leave pose untouched.
	nilRayStack := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{Foot: "Foot.L"})
	if got := nilRayStack.Apply(base, math3d.Mat4Identity()); got.Joints[hipsIdx] != base.Joints[hipsIdx] {
		t.Fatal("nil Ray modified pose")
	}
	zeroNormStack := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{
		Foot: "Foot.L",
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return math3d.Vec3{X: from.X, Y: 0.2, Z: from.Z}, math3d.Vec3{}, true
		},
	})
	if got := zeroNormStack.Apply(base, math3d.Mat4Identity()); got.Joints[hipsIdx] != base.Joints[hipsIdx] {
		t.Fatal("zero normal modified pose")
	}

	// Over-extended drop: pelvis clamps to -MaxPelvisOffset and leg preserves exact bone lengths.
	dropStack := anim3d.NewModifierStack(rig, &anim3d.FootPlacement{
		Pelvis:          "Hips",
		Foot:            "Foot.L",
		PoleBone:        "Knee.L",
		RayDown:         2.0,
		MaxPelvisOffset: 0.3,
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return math3d.Vec3{X: from.X, Y: -1.5, Z: from.Z}, math3d.Vec3Up(), true
		},
	})
	dropped := dropStack.Apply(base, math3d.Mat4Identity()).Clone()
	dMats, _ := evalWorldTransforms(rig, dropped, math3d.Mat4Identity())
	if !math3d.ApproxEqual(worldPosOf(dMats, hipsIdx).Y, 0.7, 1e-3) {
		t.Fatalf("over-extended pelvis Y = %v, want 0.7 (clamped by MaxPelvisOffset=0.3)", worldPosOf(dMats, hipsIdx).Y)
	}
	upperLIdx, _ := rig.BoneIndex("UpperLeg.L")
	lowerLIdx, _ := rig.BoneIndex("LowerLeg.L")
	if !math3d.ApproxEqual(worldPosOf(dMats, upperLIdx).Dist(worldPosOf(dMats, lowerLIdx)), 0.5, 1e-4) ||
		!math3d.ApproxEqual(worldPosOf(dMats, lowerLIdx).Dist(worldPosOf(dMats, footLIdx)), 0.5, 1e-4) {
		t.Fatal("over-extended foot placement stretched leg bones")
	}

	// Disconnected multi-root legs without explicit Pelvis do not shift only leg 0.
	disconnRig, err := anim3d.NewRigFromBones([]anim3d.BoneDesc{
		{Name: "Upper.L", Parent: -1, Rest: math3d.Transform{Pos: math3d.Vec3{X: -0.2, Y: 1.0}}},
		{Name: "Lower.L", Parent: 0, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -0.5}}},
		{Name: "Foot.L", Parent: 1, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -0.5}}},
		{Name: "Upper.R", Parent: -1, Rest: math3d.Transform{Pos: math3d.Vec3{X: 0.2, Y: 1.0}}},
		{Name: "Lower.R", Parent: 3, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -0.5}}},
		{Name: "Foot.R", Parent: 4, Rest: math3d.Transform{Pos: math3d.Vec3{Y: -0.5}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	disconnStack := anim3d.NewModifierStack(disconnRig, &anim3d.FootPlacement{
		Feet: []anim3d.FootConfig{{Foot: "Foot.L"}, {Foot: "Foot.R"}},
		Ray: func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
			return math3d.Vec3{X: from.X, Y: 0.2, Z: from.Z}, math3d.Vec3Up(), true
		},
	})
	disconnPose := disconnStack.Apply(disconnRig.RestPose(), math3d.Mat4Identity())
	if disconnPose.Joints[0].Pos.Y != 1.0 || disconnPose.Joints[3].Pos.Y != 1.0 {
		t.Fatalf("disconnected multi-root legs shifted asymmetric hip: L=%v R=%v", disconnPose.Joints[0].Pos.Y, disconnPose.Joints[3].Pos.Y)
	}
}

// build60BoneBenchRig builds a 60-bone humanoid + finger/tail rig for the
// zero-allocation test and benchmark.
func build60BoneBenchRig(tb testing.TB) *anim3d.Rig {
	tb.Helper()
	id := math3d.QuatIdentity()
	one := math3d.Vec3One()
	mk := func(name string, parent int, pos math3d.Vec3) anim3d.BoneDesc {
		return anim3d.BoneDesc{
			Name:   name,
			Parent: parent,
			Rest:   math3d.Transform{Pos: pos, Rot: id, Scale: one},
		}
	}
	bones := []anim3d.BoneDesc{
		mk("Hips", -1, math3d.Vec3{Y: 1.0}),
		mk("Spine", 0, math3d.Vec3{Y: 0.2}),
		mk("Chest", 1, math3d.Vec3{Y: 0.3}),
		mk("Neck", 2, math3d.Vec3{Y: 0.15}),
		mk("Head", 3, math3d.Vec3{Y: 0.15}),
		mk("UpperArm.R", 2, math3d.Vec3{X: 0.2, Y: 0.1}),
		mk("Forearm.R", 5, math3d.Vec3{X: 0.35}),
		mk("Hand.R", 6, math3d.Vec3{X: 0.35}),
		mk("UpperLeg.L", 0, math3d.Vec3{X: -0.15}),
		mk("LowerLeg.L", 8, math3d.Vec3{Y: -0.5}),
		mk("Foot.L", 9, math3d.Vec3{Y: -0.5}),
		mk("Knee.L", 0, math3d.Vec3{X: -0.15, Y: -0.5, Z: -0.6}),
		mk("UpperLeg.R", 0, math3d.Vec3{X: 0.15}),
		mk("LowerLeg.R", 12, math3d.Vec3{Y: -0.5}),
		mk("Foot.R", 13, math3d.Vec3{Y: -0.5}),
		mk("Knee.R", 0, math3d.Vec3{X: 0.15, Y: -0.5, Z: -0.6}),
	}
	// Pad to 60 bones with fingers, left arm, and cape/tail chains.
	parent := 2
	for len(bones) < 60 {
		idx := len(bones)
		bones = append(bones, mk(fmt.Sprintf("Extra_%02d", idx), parent, math3d.Vec3{Y: 0.05}))
		if idx%4 == 0 {
			parent = 2
		} else {
			parent = idx
		}
	}
	rig, err := anim3d.NewRigFromBones(bones)
	if err != nil {
		tb.Fatalf("NewRigFromBones: %v", err)
	}
	return rig
}

func new4ModifierBenchStack(tb testing.TB) (*anim3d.Rig, *anim3d.ModifierStack, anim3d.Pose) {
	tb.Helper()
	rig := build60BoneBenchRig(tb)
	flatRay := func(from, to math3d.Vec3) (math3d.Vec3, math3d.Vec3, bool) {
		return math3d.Vec3{X: from.X, Y: 0.05, Z: from.Z}, math3d.Vec3Up(), true
	}
	stack := anim3d.NewModifierStack(rig,
		&anim3d.FootPlacement{
			Pelvis: "Hips",
			Feet: []anim3d.FootConfig{
				{Foot: "Foot.L", PoleBone: "Knee.L"},
				{Foot: "Foot.R", PoleBone: "Knee.R"},
			},
			Ray: flatRay,
		},
		&anim3d.LookAt{Bone: "Head", Forward: math3d.Vec3Forward(), MaxYaw: 1.2, MaxPitch: 0.6, Smooth: 8},
		&anim3d.TwoBoneIK{Root: "UpperLeg.L", Mid: "LowerLeg.L", Tip: "Foot.L", PoleBone: "Knee.L"},
		&anim3d.ChainIK{
			Root:       "Spine",
			Tip:        "Hand.R",
			Solver:     anim3d.CCD,
			Iterations: 8,
			Tolerance:  1e-3,
			Limits:     []anim3d.JointLimit{{Bone: "Forearm.R", MinAngle: 0, MaxAngle: 2.6}},
		},
	)
	stack.SetTarget("Head", math3d.Vec3{X: 1.2, Y: 1.8, Z: -2.0})
	stack.SetTarget("Foot.L", math3d.Vec3{X: -0.15, Y: 0.1, Z: -0.1})
	stack.SetTarget("Hand.R", math3d.Vec3{X: 0.6, Y: 1.7, Z: -0.3})
	stack.SetInfluence(2, 0.5)
	return rig, stack, rig.RestPose()
}

func TestModifierStackZeroAllocs(t *testing.T) {
	_, stack, pose := new4ModifierBenchStack(t)
	model := math3d.Mat4Identity()
	// Warm up once before measuring.
	_ = stack.Apply(pose, model)

	allocs := testing.AllocsPerRun(50, func() {
		_ = stack.Apply(pose, model)
	})
	if allocs != 0 {
		t.Fatalf("ModifierStack.Apply allocated %v times/run, want 0", allocs)
	}
}

func TestClampJointLimit(t *testing.T) {
	rest := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5).Norm()
	xAxis := math3d.Vec3{X: 1}

	t.Run("hinge strips off-axis and clamps signed angle", func(t *testing.T) {
		offAxis := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.7)
		spin := math3d.QuatFromAxisAngle(xAxis, -0.8)
		local := rest.Mul(spin).Mul(offAxis).Norm()

		got := anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{
			Axis:     math3d.Vec3{X: 3}, // non-unit axis
			MinAngle: 0,
			MaxAngle: 2.0,
		})
		rel := rest.Inverse().Mul(got).Norm()
		if rel.W < 0 {
			rel = math3d.Quat{X: -rel.X, Y: -rel.Y, Z: -rel.Z, W: -rel.W}
		}
		if !(math.Abs(float64(rel.Y)) <= 1e-4) || !(math.Abs(float64(rel.Z)) <= 1e-4) {
			t.Fatalf("off-axis leaked: rel=%+v", rel)
		}
		angle := 2 * float32(math.Atan2(float64(rel.X), float64(rel.W)))
		if !math3d.ApproxEqual(angle, 0, 1e-4) {
			t.Fatalf("angle = %v, want 0", angle)
		}
	})

	t.Run("hinge wrap-around across pi picks nearer bound", func(t *testing.T) {
		local := rest.Mul(math3d.QuatFromAxisAngle(xAxis, -2.9)).Norm()
		got := anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{
			Axis:     xAxis,
			MinAngle: 0,
			MaxAngle: 2.6,
		})
		rel := rest.Inverse().Mul(got).Norm()
		if rel.W < 0 {
			rel = math3d.Quat{X: -rel.X, Y: -rel.Y, Z: -rel.Z, W: -rel.W}
		}
		angle := 2 * float32(math.Atan2(float64(rel.X), float64(rel.W)))
		if !math3d.ApproxEqual(angle, 2.6, 1e-3) {
			t.Fatalf("wrapped angle = %v, want 2.6", angle)
		}
	})

	t.Run("swing cone clamps total angle and swaps reversed bounds", func(t *testing.T) {
		local := rest.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1, Z: 1}.Norm(), 1.5)).Norm()
		got := anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{
			MinAngle: 0.9,
			MaxAngle: 0.4,
		})
		if a := quatAngleBetween(rest, got); !math3d.ApproxEqual(a, 0.9, 1e-3) {
			t.Fatalf("cone angle = %v, want 0.9", a)
		}
	})

	t.Run("non-finite bounds resolve safely", func(t *testing.T) {
		local := rest.Mul(math3d.QuatFromAxisAngle(xAxis, 1.0)).Norm()
		got := anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{
			Axis:     xAxis,
			MinAngle: float32(math.NaN()),
			MaxAngle: float32(math.Inf(1)),
		})
		if a := quatAngleBetween(rest, got); !math3d.ApproxEqual(a, 1.0, 1e-3) {
			t.Fatalf("angle with NaN/Inf bounds = %v, want 1.0", a)
		}
	})

	t.Run("large finite hinge axis avoids float32 overflow", func(t *testing.T) {
		local := rest.Mul(math3d.QuatFromAxisAngle(xAxis, 1.2)).Norm()
		got := anim3d.ClampJointLimit(local, rest, anim3d.JointLimit{
			Axis:     math3d.Vec3{X: 1e20},
			MinAngle: 0,
			MaxAngle: 0.5,
		})
		if a := quatAngleBetween(rest, got); !math3d.ApproxEqual(a, 0.5, 1e-3) {
			t.Fatalf("angle with large axis = %v, want 0.5", a)
		}
	})
}

func BenchmarkModifierStack4Modifiers60Bones(b *testing.B) {
	_, stack, pose := new4ModifierBenchStack(b)
	model := math3d.Mat4Identity()
	_ = stack.Apply(pose, model)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = stack.Apply(pose, model)
	}
}

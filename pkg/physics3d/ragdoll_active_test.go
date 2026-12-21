package physics3d_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

func testActiveRagdollSkeleton() []physics3d.SkeletonJoint {
	return []physics3d.SkeletonJoint{
		{Name: "pelvis", Parent: -1, LocalPos: physics3d.Vec3{}, Radius: 0.14, Length: 0.25, Mass: 10, Group: "root"},
		{Name: "torso", Parent: 0, LocalPos: physics3d.Vec3{Y: 0.25}, Radius: 0.14, Length: 0.40, Mass: 12, SwingLimit: 0.8, Group: "upper_body", DriveStiffness: 180, DriveDamping: 20},
		{Name: "head", Parent: 1, LocalPos: physics3d.Vec3{Y: 0.42}, Radius: 0.11, Length: 0.22, Mass: 4, SwingLimit: 0.6, Group: "upper_body"},
		{Name: "upperArmL", Parent: 1, LocalPos: physics3d.Vec3{X: -0.22, Y: 0.32}, Radius: 0.06, Length: 0.30, Mass: 2.5, SwingLimit: 1.4, Group: "left_arm", DriveStiffness: 140, DriveDamping: 14, DriveMaxTorque: 80},
		{Name: "elbowL", Parent: 3, LocalPos: physics3d.Vec3{X: -0.30}, Radius: 0.05, Length: 0.28, Mass: 2.0, SwingLimit: 1.3, HingeAxis: physics3d.Vec3{Y: 1}, Group: "left_arm", DriveStiffness: 120, DriveDamping: 12, DriveMaxTorque: 60},
		{Name: "thighL", Parent: 0, LocalPos: physics3d.Vec3{X: -0.10, Y: -0.05}, Radius: 0.08, Length: 0.42, Mass: 5.0, SwingLimit: 1.1, Group: "legs"},
		{Name: "kneeL", Parent: 5, LocalPos: physics3d.Vec3{Y: -0.42}, Radius: 0.07, Length: 0.40, Mass: 4.0, SwingLimit: 1.3, HingeAxis: physics3d.Vec3{X: 1}, Group: "legs"},
		{Name: "upperArmR", Parent: 1, LocalPos: physics3d.Vec3{X: 0.22, Y: 0.32}, Radius: 0.06, Length: 0.30, Mass: 2.5, SwingLimit: 1.4, Group: "right_arm"},
		{Name: "elbowR", Parent: 7, LocalPos: physics3d.Vec3{X: 0.30}, Radius: 0.05, Length: 0.28, Mass: 2.0, SwingLimit: 1.3, HingeAxis: physics3d.Vec3{Y: 1}, Group: "right_arm"},
		{Name: "thighR", Parent: 0, LocalPos: physics3d.Vec3{X: 0.10, Y: -0.05}, Radius: 0.08, Length: 0.42, Mass: 5.0, SwingLimit: 1.1, Group: "legs"},
		{Name: "kneeR", Parent: 9, LocalPos: physics3d.Vec3{Y: -0.42}, Radius: 0.07, Length: 0.40, Mass: 4.0, SwingLimit: 1.3, HingeAxis: physics3d.Vec3{X: 1}, Group: "legs"},
	}
}

// buildAnimatedPose evaluates FK for skeleton using optional per-bone extra local rotations.
func buildAnimatedPose(skel []physics3d.SkeletonJoint, rootPos physics3d.Vec3, rootRot physics3d.Quat, extraLocalRot map[int]physics3d.Quat) ([]physics3d.Vec3, []physics3d.Quat) {
	n := len(skel)
	pos := make([]physics3d.Vec3, n)
	rot := make([]physics3d.Quat, n)
	rRot := rootRot.Norm()
	for i, sj := range skel {
		lRot := sj.LocalRot
		if lRot.LenSq() == 0 {
			lRot = physics3d.QuatIdentity()
		}
		if ex, ok := extraLocalRot[i]; ok {
			lRot = lRot.Mul(ex).Norm()
		}
		if sj.Parent < 0 {
			rot[i] = rRot.Mul(lRot).Norm()
			pos[i] = rootPos.Add(rRot.RotateVec(sj.LocalPos))
		} else {
			p := sj.Parent
			rot[i] = rot[p].Mul(lRot).Norm()
			pos[i] = pos[p].Add(rot[p].RotateVec(sj.LocalPos))
		}
	}
	return pos, rot
}

func TestRagdollActiveTracksAnimationAndRecoversFromHit(t *testing.T) {
	skel := testActiveRagdollSkeleton()
	w := physics3d.NewWorld()
	w.SolverIterations = 12
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
		physics3d.Vec3{Y: -1},
	))

	rootPos := physics3d.Vec3{Y: 1.4}
	rd := physics3d.BuildRagdoll(w, skel, rootPos, physics3d.QuatIdentity())
	rd.SetMode(physics3d.RagdollActive)

	dt := time.Second / 60

	// 1. Track a walking/idle pose with animated shoulder (SwingTwistJoint),
	// elbow (HingeJoint), thigh (SwingTwistJoint), and knee (HingeJoint).
	const targetElbowAngle = float32(0.75)
	const targetKneeAngle = float32(0.55)
	const targetArmSwing = float32(0.50)

	var animPos []physics3d.Vec3
	var animRot []physics3d.Quat
	for step := range 90 {
		phase := float32(step) * float32(dt.Seconds())
		walkPos := physics3d.Vec3{X: 0.4 * phase, Y: 1.4, Z: 0}
		extras := map[int]physics3d.Quat{
			3: physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, targetArmSwing),
			4: physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, targetElbowAngle),
			5: physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, -0.35),
			6: physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, targetKneeAngle),
		}
		animPos, animRot = buildAnimatedPose(skel, walkPos, physics3d.QuatIdentity(), extras)
		rd.SyncFromPose(animPos, animRot)
		w.Step(dt)
	}

	curPos, curRot := rd.WritePose()
	if curPos[0].Y < 1.15 {
		t.Fatalf("active ragdoll pelvis sagged under gravity: Y=%v, want >= 1.15", curPos[0].Y)
	}
	if err := curPos[0].Dist(animPos[0]); err > 0.15 {
		t.Fatalf("active ragdoll pelvis did not follow walking root: dist=%v (got %v, want %v)", err, curPos[0], animPos[0])
	}
	// Verify SwingTwistJoint (upperArmL) and HingeJoint (elbowL, kneeL) tracked their target orientations.
	for _, idx := range []int{1, 3, 4, 5, 6} {
		angErr := curRot[idx].AngleTo(animRot[idx])
		if angErr > 0.18 {
			t.Fatalf("active ragdoll bone %d (%s) angle err = %v rad, want <= 0.18", idx, skel[idx].Name, angErr)
		}
	}

	// Verify per-bone drive profile overrides reached the underlying joints.
	var foundElbow, foundArm bool
	for _, j := range rd.Joints {
		_, b := j.Bodies()
		if b == rd.BodyByName("elbowL") {
			hj, ok := j.(*physics3d.HingeJoint)
			if !ok {
				t.Fatalf("expected *HingeJoint for elbowL, got %T", j)
			}
			if hj.DriveStiffness != 120 || hj.DriveDamping != 12 || hj.DriveMaxTorque != 60 {
				t.Fatalf("elbowL drive = (%v, %v, %v), want (120, 12, 60)", hj.DriveStiffness, hj.DriveDamping, hj.DriveMaxTorque)
			}
			foundElbow = true
		}
		if b == rd.BodyByName("upperArmL") {
			st, ok := j.(*physics3d.SwingTwistJoint)
			if !ok {
				t.Fatalf("expected *SwingTwistJoint for upperArmL, got %T", j)
			}
			if st.DriveStiffness != 140 || st.DriveDamping != 14 || st.DriveMaxTorque != 80 {
				t.Fatalf("upperArmL drive = (%v, %v, %v), want (140, 14, 80)", st.DriveStiffness, st.DriveDamping, st.DriveMaxTorque)
			}
			foundArm = true
		}
	}
	if !foundElbow || !foundArm {
		t.Fatalf("missing expected ragdoll joints: foundElbow=%v foundArm=%v", foundElbow, foundArm)
	}

	// 2. Strike upperArmL via ApplyBoneImpulseByName and verify physical recoil followed by recovery.
	armBody := rd.BodyByName("upperArmL")
	hitPoint := armBody.Pos.Add(physics3d.Vec3{X: -0.10})
	if !rd.ApplyBoneImpulseByName("upperArmL", physics3d.Vec3{Z: 14.0}, hitPoint) {
		t.Fatal("ApplyBoneImpulseByName(upperArmL) returned false")
	}
	var peakDeflection float32
	for range 12 {
		rd.SyncFromPose(animPos, animRot)
		w.Step(dt)
		_, rPose := rd.WritePose()
		if d := rPose[3].AngleTo(animRot[3]); d > peakDeflection {
			peakDeflection = d
		}
	}
	if peakDeflection < 0.25 {
		t.Fatalf("active ragdoll arm did not recoil physically on hit: peakDeflection=%v rad, want >= 0.25", peakDeflection)
	}

	// Hold animated pose and step until active PD drives pull the struck arm back.
	for range 90 {
		rd.SyncFromPose(animPos, animRot)
		w.Step(dt)
	}
	_, recoveredRot := rd.WritePose()
	if err := recoveredRot[3].AngleTo(animRot[3]); err > 0.15 {
		t.Fatalf("active ragdoll arm failed to recover after hit: err=%v rad (peak was %v)", err, peakDeflection)
	}

	// 3. Switching to RagdollDynamic automatically disables all joint angular drives
	// and removes the root PD drive joint so the ragdoll collapses onto the floor.
	rd.SetMode(physics3d.RagdollDynamic)
	if len(w.Joints()) != len(rd.Joints) {
		t.Fatalf("world joints after RagdollDynamic = %d, want %d (root drive should be removed)", len(w.Joints()), len(rd.Joints))
	}
	for i, j := range rd.Joints {
		switch jt := j.(type) {
		case *physics3d.HingeJoint:
			if jt.DriveStiffness != 0 || jt.DriveDamping != 0 || jt.DriveMaxTorque != 0 {
				t.Fatalf("joint %d (HingeJoint) drive not disabled on RagdollDynamic: (%v,%v,%v)", i, jt.DriveStiffness, jt.DriveDamping, jt.DriveMaxTorque)
			}
		case *physics3d.SwingTwistJoint:
			if jt.DriveStiffness != 0 || jt.DriveDamping != 0 || jt.DriveMaxTorque != 0 {
				t.Fatalf("joint %d (SwingTwistJoint) drive not disabled on RagdollDynamic: (%v,%v,%v)", i, jt.DriveStiffness, jt.DriveDamping, jt.DriveMaxTorque)
			}
		}
	}
	startY := rd.Bodies[0].Pos.Y
	for range 120 {
		w.Step(dt)
	}
	if rd.Bodies[0].Pos.Y >= startY-0.6 {
		t.Fatalf("ragdoll did not collapse after switching to RagdollDynamic: startY=%v endY=%v", startY, rd.Bodies[0].Pos.Y)
	}

	// 4. Setting root drive parameters to 0 leaves the root unpinned (free-falling)
	// while limb angular drives still remain active.
	rd.SetMode(physics3d.RagdollActive)
	rd.RootLinearStiffness = 0
	rd.RootLinearDamping = 0
	rd.RootAngularStiffness = 0
	rd.RootAngularDamping = 0
	rd.SyncFromPose(animPos, animRot)
	if len(w.Joints()) != len(rd.Joints) {
		t.Fatalf("world joints with zero root drive = %d, want %d", len(w.Joints()), len(rd.Joints))
	}

	// 5. Destroy removes all ragdoll joints and active root drives cleanly.
	rd.RootLinearStiffness = 5000
	rd.SyncFromPose(animPos, animRot)
	rd.Destroy()
	if len(w.Joints()) != 0 {
		t.Fatalf("world joints after Destroy = %d, want 0", len(w.Joints()))
	}
}

func TestRagdollPartialBodySubtreeAndGroupModes(t *testing.T) {
	skel := testActiveRagdollSkeleton()
	w := physics3d.NewWorld()
	w.SolverIterations = 12
	w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
		physics3d.Vec3{Y: -1},
	))

	rootPos := physics3d.Vec3{Y: 1.5}
	rd := physics3d.BuildRagdoll(w, skel, rootPos, physics3d.QuatIdentity())
	rd.SetMode(physics3d.RagdollKinematic)

	// Make the left arm subtree dynamic while pelvis, torso, head, and legs stay kinematic.
	armIdx := rd.BoneIndex("upperArmL")
	elbowIdx := rd.BoneIndex("elbowL")
	if updated := rd.SetSubtreeMode(armIdx, physics3d.RagdollDynamic); updated != 2 {
		t.Fatalf("SetSubtreeMode(upperArmL) updated = %d, want 2", updated)
	}
	if rd.BoneMode(0) != physics3d.RagdollKinematic || rd.BoneMode(1) != physics3d.RagdollKinematic {
		t.Fatalf("pelvis/torso modes = (%v, %v), want Kinematic", rd.BoneMode(0), rd.BoneMode(1))
	}
	if rd.BoneMode(armIdx) != physics3d.RagdollDynamic || rd.BoneMode(elbowIdx) != physics3d.RagdollDynamic {
		t.Fatalf("arm subtree modes = (%v, %v), want Dynamic", rd.BoneMode(armIdx), rd.BoneMode(elbowIdx))
	}

	dt := time.Second / 60
	var animPos []physics3d.Vec3
	var animRot []physics3d.Quat
	for step := range 45 {
		walkPos := physics3d.Vec3{X: float32(step) * 0.015, Y: 1.5}
		animPos, animRot = buildAnimatedPose(skel, walkPos, physics3d.QuatIdentity(), nil)
		rd.SyncFromPose(animPos, animRot)
		w.Step(dt)
	}

	gotPos, gotRot := rd.WritePose()
	// Kinematic bones must match locomotion animation exactly.
	for _, idx := range []int{0, 1, 2, 5, 6} {
		if gotPos[idx].Dist(animPos[idx]) > 1e-4 {
			t.Fatalf("kinematic bone %d (%s) drifted: got %v want %v", idx, skel[idx].Name, gotPos[idx], animPos[idx])
		}
		if gotRot[idx].AngleTo(animRot[idx]) > 1e-4 {
			t.Fatalf("kinematic bone %d (%s) rot drifted: err=%v", idx, skel[idx].Name, gotRot[idx].AngleTo(animRot[idx]))
		}
	}
	// Dynamic arm subtree must have dropped under gravity while staying attached to the moving shoulder.
	if gotPos[elbowIdx].Y >= animPos[elbowIdx].Y-0.08 {
		t.Fatalf("dynamic arm did not droop under gravity: elbowY=%v animY=%v", gotPos[elbowIdx].Y, animPos[elbowIdx].Y)
	}
	if gotPos[armIdx].Dist(animPos[armIdx]) > 0.05 {
		t.Fatalf("dynamic shoulder detached from kinematic torso: dist=%v", gotPos[armIdx].Dist(animPos[armIdx]))
	}

	// Switch the "upper_body" group (torso + head) to RagdollActive via SetGroupMode.
	if updated := rd.SetGroupMode("upper_body", physics3d.RagdollActive); updated != 2 {
		t.Fatalf("SetGroupMode(upper_body) updated = %d, want 2", updated)
	}
	if rd.BoneMode(1) != physics3d.RagdollActive || rd.BoneMode(2) != physics3d.RagdollActive {
		t.Fatalf("upper_body modes = (%v, %v), want Active", rd.BoneMode(1), rd.BoneMode(2))
	}
	if rd.BoneMode(0) != physics3d.RagdollKinematic || rd.BoneMode(5) != physics3d.RagdollKinematic {
		t.Fatal("SetGroupMode(upper_body) unexpectedly altered pelvis/legs")
	}

	// Hit the now-active torso and verify it recoils physically while pelvis remains kinematic.
	torsoBody := rd.BodyByName("torso")
	if !rd.ApplyBoneImpulse(1, physics3d.Vec3{Z: 30}, torsoBody.Pos.Add(physics3d.Vec3{Y: 0.15})) {
		t.Fatal("ApplyBoneImpulse on active torso returned false")
	}
	for range 6 {
		rd.SyncFromPose(animPos, animRot)
		w.Step(dt)
	}
	hitPos, hitRot := rd.WritePose()
	if hitPos[0].Dist(animPos[0]) > 1e-4 {
		t.Fatalf("kinematic pelvis moved on torso hit: dist=%v", hitPos[0].Dist(animPos[0]))
	}
	if hitRot[1].AngleTo(animRot[1]) < 0.08 {
		t.Fatalf("active torso did not recoil on hit: err=%v rad", hitRot[1].AngleTo(animRot[1]))
	}

	// Bounds and nil guards.
	if rd.SetBoneMode(-1, physics3d.RagdollDynamic) || rd.SetBoneMode(99, physics3d.RagdollDynamic) {
		t.Fatal("SetBoneMode accepted out-of-range index")
	}
	if rd.SetSubtreeMode(-1, physics3d.RagdollDynamic) != 0 || rd.SetSubtreeMode(99, physics3d.RagdollDynamic) != 0 {
		t.Fatal("SetSubtreeMode accepted out-of-range index")
	}
	if rd.SetGroupMode("nonexistent", physics3d.RagdollDynamic) != 0 || rd.SetGroupMode("", physics3d.RagdollDynamic) != 0 {
		t.Fatal("SetGroupMode updated bones for unknown/empty group")
	}
}

func TestRagdollBoneLookupAndImpulseGuards(t *testing.T) {
	var nilRd *physics3d.Ragdoll
	if nilRd.BoneIndex("pelvis") != -1 || nilRd.BodyByName("pelvis") != nil {
		t.Fatal("nil ragdoll lookup failed")
	}
	if nilRd.ApplyBoneImpulse(0, physics3d.Vec3{X: 1}, physics3d.Vec3{}) {
		t.Fatal("nil ragdoll ApplyBoneImpulse returned true")
	}

	skel := testActiveRagdollSkeleton()
	w := physics3d.NewWorld()
	rd := physics3d.BuildRagdoll(w, skel, physics3d.Vec3{Y: 2}, physics3d.QuatIdentity())

	if idx := rd.BoneIndex("elbowL"); idx != 4 {
		t.Fatalf("BoneIndex(elbowL) = %d, want 4", idx)
	}
	if rd.BoneIndex("missing") != -1 || rd.BoneIndex("") != -1 {
		t.Fatal("BoneIndex should return -1 for missing or empty names")
	}
	if rd.BodyByName("elbowL") != rd.Bodies[4] || rd.BodyByName("missing") != nil {
		t.Fatal("BodyByName mismatch")
	}

	// Reject NaN/Inf, out-of-range, and kinematic targets cleanly.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	if rd.ApplyBoneImpulse(-1, physics3d.Vec3{X: 1}, physics3d.Vec3{}) ||
		rd.ApplyBoneImpulse(99, physics3d.Vec3{X: 1}, physics3d.Vec3{}) ||
		rd.ApplyBoneImpulseByName("missing", physics3d.Vec3{X: 1}, physics3d.Vec3{}) ||
		rd.ApplyBoneImpulse(1, physics3d.Vec3{X: nan}, physics3d.Vec3{}) ||
		rd.ApplyBoneImpulse(1, physics3d.Vec3{X: 1}, physics3d.Vec3{Y: inf}) {
		t.Fatal("ApplyBoneImpulse accepted invalid argument")
	}
	if !isFiniteVec(rd.Bodies[1].Vel) || !isFiniteVec(rd.Bodies[1].AngVel) {
		t.Fatal("rejected impulse corrupted bone velocity")
	}

	rd.SetBoneMode(1, physics3d.RagdollKinematic)
	if rd.ApplyBoneImpulse(1, physics3d.Vec3{X: 10}, rd.Bodies[1].Pos) {
		t.Fatal("ApplyBoneImpulse should reject kinematic bone")
	}

	// Wakes sleeping dynamic bone and its connected island.
	rd.SetMode(physics3d.RagdollDynamic)
	for _, b := range rd.Bodies {
		b.Sleeping = true
	}
	if !rd.ApplyBoneImpulseByName("head", physics3d.Vec3{X: 4}, rd.BodyByName("head").Pos) {
		t.Fatal("ApplyBoneImpulseByName on sleeping dynamic head returned false")
	}
	if rd.BodyByName("head").Sleeping || rd.BodyByName("torso").Sleeping {
		t.Fatal("ApplyBoneImpulse did not wake sleeping bone and its connected ragdoll island")
	}
}

func TestRagdollIsSettledAndRecoveryRootPoseFaceUpVsFaceDown(t *testing.T) {
	skel := testActiveRagdollSkeleton()

	t.Run("IsSettled", func(t *testing.T) {
		var nilRd *physics3d.Ragdoll
		if nilRd.IsSettled(0.1, 0.1) {
			t.Fatal("nil ragdoll should not report settled")
		}
		w := physics3d.NewWorld()
		w.SolverIterations = 12
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
			physics3d.Vec3{Y: -1},
		))
		rd := physics3d.BuildRagdoll(w, skel, physics3d.Vec3{Y: 2.0}, physics3d.QuatIdentity())
		if rd.IsSettled(-0.1, 0.1) || rd.IsSettled(0.1, float32(math.NaN())) {
			t.Fatal("IsSettled accepted negative or NaN threshold")
		}
		rd.ApplyBoneImpulseByName("head", physics3d.Vec3{X: 6}, rd.BodyByName("head").Pos)
		if rd.IsSettled(0.1, 0.1) {
			t.Fatal("ragdoll should not be settled immediately after hit impulse")
		}

		dt := time.Second / 60
		settled := false
		for range 360 {
			w.Step(dt)
			if rd.IsSettled(0.15, 0.25) {
				settled = true
				break
			}
		}
		if !settled {
			t.Fatal("ragdoll did not settle on floor within 6 seconds")
		}
	})

	t.Run("FaceUpAndFaceDownDetectionAndGroundRaycast", func(t *testing.T) {
		w := physics3d.NewWorld()
		// Static floor top surface at Y = 0.25.
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.25, Z: 20}}),
			physics3d.Vec3{Y: 0},
		))
		rd := physics3d.BuildRagdoll(w, skel, physics3d.Vec3{Y: 1.0}, physics3d.QuatIdentity())

		// Test FaceUp (character stood at yaw=+60deg facing -Z, fell backward onto back: pitch +90deg around local X).
		const yawUp = float32(math.Pi / 3)
		qYawUp := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, yawUp)
		qBack := qYawUp.Mul(physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, float32(math.Pi/2))).Norm()
		posBack, rotBack := buildAnimatedPose(skel, physics3d.Vec3{X: 2.0, Y: 0.42, Z: -1.5}, qBack, nil)
		rd.SetMode(physics3d.RagdollKinematic)
		rd.SyncFromPose(posBack, rotBack)
		rd.SetMode(physics3d.RagdollDynamic)

		recUp := rd.RecoveryRootPose(physics3d.RagdollRecoveryOptions{
			FacingBone: "torso",
			HeadBone:   "head",
		})
		if !recUp.FaceUp || recUp.Facing != physics3d.RagdollFacingUp {
			t.Fatalf("back-lying ragdoll detected FaceUp=%v Facing=%v, want FaceUp", recUp.FaceUp, recUp.Facing)
		}
		if !recUp.Grounded {
			t.Fatal("expected downward raycast to hit floor (ignoring ragdoll bodies)")
		}
		if !approxVec(recUp.RootPos, physics3d.Vec3{X: 2.0, Y: 0.25, Z: -1.5}, 1e-3) {
			t.Fatalf("FaceUp RootPos = %v, want (2, 0.25, -1.5)", recUp.RootPos)
		}
		wantFwdUp := qYawUp.RotateVec(physics3d.Vec3{Z: -1})
		gotFwdUp := recUp.RootRot.RotateVec(physics3d.Vec3{Z: -1})
		if gotFwdUp.Dot(wantFwdUp) < 0.999 {
			t.Fatalf("FaceUp RootRot forward = %v, want %v (yaw=%v)", gotFwdUp, wantFwdUp, recUp.Yaw)
		}
		if recUp.RootRot.RotateVec(physics3d.Vec3{Y: 1}).Dot(physics3d.Vec3{Y: 1}) < 0.9999 {
			t.Fatalf("FaceUp RootRot is not upright: up=%v", recUp.RootRot.RotateVec(physics3d.Vec3{Y: 1}))
		}

		// Test FaceDown (character stood at yaw=-45deg facing -Z, fell forward onto belly: pitch -90deg around local X).
		const yawDown = float32(-math.Pi / 4)
		qYawDown := physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, yawDown)
		qBelly := qYawDown.Mul(physics3d.QuatFromAxisAngle(physics3d.Vec3{X: 1}, float32(-math.Pi/2))).Norm()
		posBelly, rotBelly := buildAnimatedPose(skel, physics3d.Vec3{X: -1.2, Y: 0.42, Z: 3.4}, qBelly, nil)
		rd.SetMode(physics3d.RagdollKinematic)
		rd.SyncFromPose(posBelly, rotBelly)
		rd.SetMode(physics3d.RagdollDynamic)

		explicitGround := float32(0.5)
		recDown := rd.RecoveryRootPose(physics3d.RagdollRecoveryOptions{
			FacingBone:       "torso",
			HeadBone:         "head",
			GroundHeight:     &explicitGround,
			RootHeightOffset: 0.05,
		})
		if recDown.FaceUp || recDown.Facing != physics3d.RagdollFacingDown {
			t.Fatalf("belly-lying ragdoll detected FaceUp=%v Facing=%v, want FaceDown", recDown.FaceUp, recDown.Facing)
		}
		if !recDown.Grounded {
			t.Fatal("explicit GroundHeight should report Grounded=true")
		}
		if !approxVec(recDown.RootPos, physics3d.Vec3{X: -1.2, Y: 0.55, Z: 3.4}, 1e-3) {
			t.Fatalf("FaceDown RootPos = %v, want (-1.2, 0.55, 3.4)", recDown.RootPos)
		}
		wantFwdDown := qYawDown.RotateVec(physics3d.Vec3{Z: -1})
		gotFwdDown := recDown.RootRot.RotateVec(physics3d.Vec3{Z: -1})
		if gotFwdDown.Dot(wantFwdDown) < 0.999 {
			t.Fatalf("FaceDown RootRot forward = %v, want %v (yaw=%v)", gotFwdDown, wantFwdDown, recDown.Yaw)
		}
	})

	t.Run("SmoothCrossfadeIntoAnim3DPoseWithoutRootPop", func(t *testing.T) {
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
			physics3d.Vec3{Y: -1},
		))
		rd := physics3d.BuildRagdoll(w, skel, physics3d.Vec3{Y: 1.5}, physics3d.QuatIdentity())
		// Knock ragdoll down onto the floor so it has a realistic slumped pose.
		rd.ApplyBoneImpulseByName("torso", physics3d.Vec3{Z: 18}, rd.BodyByName("torso").Pos)
		dt := time.Second / 60
		for range 120 {
			w.Step(dt)
		}

		// Compute ground recovery root pose and capture resting ragdoll world pose.
		rec := rd.RecoveryRootPose(physics3d.RagdollRecoveryOptions{FacingBone: "torso", HeadBone: "head"})
		ragWorldPos, ragWorldRot := rd.WritePose()

		// Build a matching anim3d.Rig and target get-up anim3d.Pose.
		bones := make([]anim3d.BoneDesc, len(skel))
		targetPose := anim3d.NewPose(len(skel))
		for i, sj := range skel {
			restRot := sj.LocalRot
			if restRot.LenSq() == 0 {
				restRot = physics3d.QuatIdentity()
			}
			tr := math3d.Transform{
				Pos:   math3d.Vec3{X: sj.LocalPos.X, Y: sj.LocalPos.Y, Z: sj.LocalPos.Z},
				Rot:   math3d.Quat{X: restRot.X, Y: restRot.Y, Z: restRot.Z, W: restRot.W},
				Scale: math3d.Vec3{X: 1, Y: 1, Z: 1},
			}
			bones[i] = anim3d.BoneDesc{Name: sj.Name, Parent: sj.Parent, Rest: tr}
			targetPose.Joints[i] = tr
		}
		targetPose.Joints[0].Pos = math3d.Vec3{Y: 0.9} // standing pelvis height above ground root
		rig, err := anim3d.NewRigFromBones(bones)
		if err != nil {
			t.Fatalf("NewRigFromBones: %v", err)
		}

		// At alpha = 0, FK of BlendIntoLocalPose rooted at rec.RootTransform() MUST match
		// the resting ragdoll world pose with zero root or limb pop.
		rootXform := rec.RootTransform()
		localAt0 := rd.BlendIntoLocalPose(targetPose.Joints, rec.RootPos, rec.RootRot, 0)
		worldFromAnim0 := make([]math3d.Transform, len(skel))
		for idx := range rig.JointCount() {
			p := rig.Parent(idx)
			if p < 0 {
				worldFromAnim0[idx] = rootXform.Mul(localAt0[idx])
			} else {
				worldFromAnim0[idx] = worldFromAnim0[p].Mul(localAt0[idx])
			}
		}
		for i := range skel {
			gotP := physics3d.Vec3{X: worldFromAnim0[i].Pos.X, Y: worldFromAnim0[i].Pos.Y, Z: worldFromAnim0[i].Pos.Z}
			gotQ := physics3d.Quat{X: worldFromAnim0[i].Rot.X, Y: worldFromAnim0[i].Rot.Y, Z: worldFromAnim0[i].Rot.Z, W: worldFromAnim0[i].Rot.W}
			if gotP.Dist(ragWorldPos[i]) > 1e-3 {
				t.Fatalf("alpha=0 bone %d (%s) pos popped by %v (got %v, ragdoll %v)", i, skel[i].Name, gotP.Dist(ragWorldPos[i]), gotP, ragWorldPos[i])
			}
			if gotQ.AngleTo(ragWorldRot[i]) > 1e-3 {
				t.Fatalf("alpha=0 bone %d (%s) rot popped by %v rad", i, skel[i].Name, gotQ.AngleTo(ragWorldRot[i]))
			}
		}

		// Verify monotonic smooth transition from alpha=0 -> 0.5 -> 1.0 using both
		// BlendIntoLocalPose and anim3d.BlendPoses(WriteLocalPose, targetPose, alpha).
		localAtHalf := rd.BlendIntoLocalPose(targetPose.Joints, rec.RootPos, rec.RootRot, 0.5)
		localAtOne := rd.BlendIntoLocalPose(targetPose.Joints, rec.RootPos, rec.RootRot, 1.0)
		animBlended := anim3d.BlendPoses(anim3d.Pose{Joints: rd.WriteLocalPose(rec.RootPos, rec.RootRot)}, targetPose, 0.5)
		for i := range skel {
			if localAtHalf[i].Pos.Sub(animBlended.Joints[i].Pos).Len() > 1e-4 {
				t.Fatalf("bone %d BlendIntoLocalPose(0.5) diverged from anim3d.BlendPoses", i)
			}
			if localAtOne[i].Pos.Sub(targetPose.Joints[i].Pos).Len() > 1e-5 {
				t.Fatalf("bone %d BlendIntoLocalPose(1.0) did not match targetPose", i)
			}
		}

		// Also verify world-space BlendIntoPose at alpha = 0, 0.5, 1, and NaN.
		targetWPos, targetWRot := buildAnimatedPose(skel, rec.RootPos.Add(physics3d.Vec3{Y: 0.9}), rec.RootRot, nil)
		bp0, br0 := rd.BlendIntoPose(targetWPos, targetWRot, float32(math.NaN()))
		bpHalf, brHalf := rd.BlendIntoPose(targetWPos, targetWRot, 0.5)
		bp1, br1 := rd.BlendIntoPose(targetWPos, targetWRot, 1.0)
		for i := range skel {
			if bp0[i].Dist(ragWorldPos[i]) > 1e-4 || br0[i].AngleTo(ragWorldRot[i]) > 1e-3 {
				t.Fatalf("BlendIntoPose(NaN) bone %d did not keep ragdoll pose: dPos=%v dRot=%v", i, bp0[i].Dist(ragWorldPos[i]), br0[i].AngleTo(ragWorldRot[i]))
			}
			wantMid := ragWorldPos[i].Add(targetWPos[i]).Scale(0.5)
			wantRotMid := ragWorldRot[i].Slerp(targetWRot[i], 0.5)
			if bpHalf[i].Dist(wantMid) > 1e-4 || brHalf[i].AngleTo(wantRotMid) > 1e-3 {
				t.Fatalf("BlendIntoPose(0.5) bone %d mismatch: dPos=%v dRot=%v", i, bpHalf[i].Dist(wantMid), brHalf[i].AngleTo(wantRotMid))
			}
			if bp1[i].Dist(targetWPos[i]) > 1e-4 || br1[i].AngleTo(targetWRot[i]) > 1e-3 {
				t.Fatalf("BlendIntoPose(1.0) bone %d did not match target: dPos=%v dRot=%v", i, bp1[i].Dist(targetWPos[i]), br1[i].AngleTo(targetWRot[i]))
			}
		}
	})
}

func TestRagdollActiveDeterminism(t *testing.T) {
	run := func() (uint64, physics3d.RagdollRecoveryPose) {
		skel := testActiveRagdollSkeleton()
		w := physics3d.NewWorld()
		w.SolverIterations = 10
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 1, Z: 20}}),
			physics3d.Vec3{Y: -1},
		))
		rd := physics3d.BuildRagdoll(w, skel, physics3d.Vec3{Y: 1.4}, physics3d.QuatIdentity())
		rd.SetMode(physics3d.RagdollActive)
		dt := time.Second / 60
		for step := range 60 {
			if step == 15 {
				rd.ApplyBoneImpulseByName("upperArmL", physics3d.Vec3{Z: 12}, rd.BodyByName("upperArmL").Pos)
			}
			if step == 35 {
				rd.SetGroupMode("left_arm", physics3d.RagdollDynamic)
			}
			extras := map[int]physics3d.Quat{
				3: physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, 0.4),
				4: physics3d.QuatFromAxisAngle(physics3d.Vec3{Y: 1}, 0.6),
			}
			ap, ar := buildAnimatedPose(skel, physics3d.Vec3{X: float32(step) * 0.01, Y: 1.4}, physics3d.QuatIdentity(), extras)
			rd.SyncFromPose(ap, ar)
			w.Step(dt)
		}
		return w.Checksum(), rd.RecoveryRootPose(physics3d.RagdollRecoveryOptions{FacingBone: "torso", HeadBone: "head"})
	}

	h1, r1 := run()
	h2, r2 := run()
	if h1 != h2 {
		t.Fatalf("active ragdoll determinism mismatch: checksum %#x != %#x", h1, h2)
	}
	if r1 != r2 {
		t.Fatalf("recovery root pose mismatch: %+v != %+v", r1, r2)
	}
}
